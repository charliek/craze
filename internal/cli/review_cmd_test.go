package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/chatgptauth"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/harness/modeltable"
	"github.com/charliek/craze/internal/hostspawn"
	"github.com/charliek/craze/internal/routing"
	"github.com/charliek/craze/internal/rundir"
)

func initReviewRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "init", "--quiet")
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s, %v", raw, err)
	}
}
func TestReviewCommandRemovesInputsBeforeCheck(t *testing.T) {
	env, ws, _ := unattendedHome(t)
	initReviewRepo(t, ws)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	t.Setenv("CRAZE_SESSION_PROVIDER", "")
	files := []string{filepath.Join(ws, "brief"), filepath.Join(ws, "focus")}
	for i, p := range files {
		if e := os.WriteFile(p, []byte([]string{"first", "last"}[i]), 0600); e != nil {
			t.Fatal(e)
		}
	}
	path := filepath.Join(ws, "reports", "review.md")
	args := []string{"review", "--provider", "grok", "--allow-same-provider", "-C", ws, "--prompt-file", files[0], "--prompt-file", "-", "--prompt-file", files[1], "--prompt-file", files[0], "--remove-prompt-file", "--max-message", "4", "--out", path}
	out, stderr, code := executeIn(args, strings.NewReader("middle"))
	text, err := os.ReadFile(path)
	if err != nil || code != 0 || out != "echo\n" || !strings.Contains(string(text), "first\n\nmiddle\n\nlast\n\nfirst") || strings.Contains(string(text), "\n---\n") {
		t.Fatalf("exit %d out %q file %q %v stderr %q", code, out, text, err, stderr)
	}
	for _, p := range files {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			t.Fatalf("input survived: %v", e)
		}
	}
	hosts, e := rundir.Hosts(env)
	if e != nil || len(hosts) > 0 {
		t.Fatalf("%+v %v", hosts, e)
	}
}

func TestReviewCommandJoinsInlineWordsBeforePromptFiles(t *testing.T) {
	_, ws, _ := unattendedHome(t)
	initReviewRepo(t, ws)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	t.Setenv("CRAZE_SESSION_PROVIDER", "")
	files := []string{filepath.Join(ws, "plan.md"), filepath.Join(ws, "evidence.md")}
	for i, p := range files {
		if e := os.WriteFile(p, []byte([]string{"plan body", "spike body"}[i]), 0600); e != nil {
			t.Fatal(e)
		}
	}
	path := filepath.Join(ws, "reports", "review.md")
	args := []string{"review", "--provider", "grok", "--allow-same-provider", "-C", ws, "--prompt-file", files[0], "--prompt-file", files[1], "--remove-prompt-file", "--out", path, "Audit", "concurrency"}
	_, stderr, code := executeIn(args, strings.NewReader(""))
	text, err := os.ReadFile(path)
	if err != nil || code != 0 || !strings.Contains(string(text), "Audit concurrency\n\nplan body\n\nspike body") {
		t.Fatalf("exit %d file %q %v stderr %q", code, text, err, stderr)
	}
	for _, p := range files {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			t.Fatalf("input survived: %v", e)
		}
	}
}

func TestReviewCombinedPromptOverflowPreservesRemovePromptFile(t *testing.T) {
	_, ws, _ := unattendedHome(t)
	initReviewRepo(t, ws)
	big := filepath.Join(ws, "big.md")
	if err := os.WriteFile(big, bytes.Repeat([]byte("a"), promptTextMax-4), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"review", "--json", "--provider", "grok", "--allow-same-provider", "-C", ws, "--prompt-file", big, "--remove-prompt-file", "extra words"}
	out, _, code := executeIn(args, bytes.NewReader(nil))
	if code != 2 || !json.Valid([]byte(out)) {
		t.Fatalf("exit %d out %s", code, out)
	}
	if _, err := os.Lstat(big); err != nil {
		t.Fatalf("oversized input should not be deleted: %v", err)
	}
}
func TestReviewTerminalStatuses(t *testing.T) {
	for _, tc := range []struct {
		script, mode, status, kind string
		code                       int
	}{
		{"empty", "fail", "failed", "empty", 3}, {"dirty_tree", "fail", "failed", "dirty_tree", 3}, {"dirty_tree", "warn", "completed", "", 0}, {"dirty_tree", "off", "completed", "", 0},
		{"stall", "fail", "failed", "stalled", 3},
	} {
		t.Run(tc.script+tc.mode, func(t *testing.T) {
			_, ws, _ := unattendedHome(t)
			initReviewRepo(t, ws)
			t.Setenv("CRAZE_FAKE_SCRIPT", tc.script)
			path := filepath.Join(ws, "out.md")
			args := []string{"review", "--json", "--provider", "grok", "--allow-same-provider", "-C", ws, "--dirty-check", tc.mode, "--out", path, "--criteria", "correctness"}
			if tc.script == "stall" {
				args = append(args, "--stall-timeout", "100ms")
			}
			out, stderr, code := executeIn(args, strings.NewReader(""))
			var r reviewResultJSON
			if code != tc.code || json.Unmarshal([]byte(out), &r) != nil || r.Status != tc.status || len(r.Attempts) != 1 || tc.kind != "" && (r.Error == nil || string(r.Error.Kind) != tc.kind) {
				t.Fatalf("exit %d %q %q", code, out, stderr)
			}
			if tc.script == "dirty_tree" {
				file, e := os.ReadFile(path)
				if e != nil || !strings.Contains(string(file), "review retained") || (tc.mode != "off") != (len(r.DirtyFiles) > 0) {
					t.Fatal(string(file), e, r)
				}
			}
		})
	}
}

func TestIncompleteReviewPreservesPriorFileAndDirtyEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.md")
	if err := os.WriteFile(path, []byte("previous review"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cut := range []bool{false, true} {
		r := reviewResultJSON{Status: statusFailed, Error: kindError("empty review", errkind.Empty)}
		if cut {
			r.MessageCut, r.Message, r.DirtyFiles, r.Error = true, "tail", []string{"changed"}, kindError("workspace changed", errkind.DirtyTree)
		}
		var out, diag bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		cmd.SetErr(&diag)
		err := (reviewFlags{out: path, json: true}).render(t.Context(), cmd, r)
		var result reviewResultJSON
		if err == nil || json.Unmarshal(out.Bytes(), &result) != nil || result.OutPath != "" || result.MessageCut != cut || result.Message != r.Message || result.Error.Kind != r.Error.Kind || len(result.DirtyFiles) != len(r.DirtyFiles) {
			t.Fatal(err, out.String())
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "previous review" {
			t.Fatal(string(data), err)
		}
	}
}

type closedReviewOutput struct{}

func (closedReviewOutput) Write([]byte) (int, error) { return 0, syscall.EPIPE }
func TestReviewWritesCompleteFileBeforeBrokenPipe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "full.md")
	cmd := &cobra.Command{}
	cmd.SetOut(closedReviewOutput{})
	f := reviewFlags{out: path, maxMessage: 2}
	err := f.render(t.Context(), cmd, reviewResultJSON{Attempts: []reviewAttemptJSON{{Status: statusCompleted}}, Status: statusCompleted, Message: "complete review"})
	out, e := os.ReadFile(path)
	if failureKind(err) != errkind.Internal || e != nil || string(out) != "complete review" {
		t.Fatal(string(out), err, e)
	}
}
func TestReviewBundleAndInvalidInputs(t *testing.T) {
	ws := t.TempDir()
	initReviewRepo(t, ws)
	for _, args := range [][]string{{"--role", "panel"}, {"--bundle-only"}, {"--bundle-only", "--changes-since", "--bad"}, {"--prompt-file", "-", "--prompt-file", "-"}, {"--remove-prompt-file", "words"}, {"--model", "x"}, {"--target", "sol", "--role", "review"}} {
		out, _, code := executeIn(append([]string{"review", "--json", "-C", ws}, args...), bytes.NewReader(nil))
		if code != 2 || !json.Valid([]byte(out)) {
			t.Fatalf("%q exit %d, %s", args, code, out)
		}
	}
	out, stderr, code := executeIn([]string{"review", "--bundle-only", "--changes-since", "HEAD", "-C", ws}, bytes.NewReader(nil))
	if code != 0 || !strings.Contains(out, "No changes since HEAD.") || stderr != "" {
		t.Fatal(code, out, stderr)
	}
}
func TestReviewRetryPolicy(t *testing.T) {
	for _, tc := range []struct {
		k            errkind.Kind
		start, retry bool
	}{
		{errkind.Config, true, true}, {errkind.Config, false, false}, {errkind.Quota, false, true}, {errkind.ModelNotFound, false, true}, {errkind.Stalled, false, false}, {errkind.ContextTooLarge, false, false}, {errkind.StartFailed, true, true}, {errkind.Empty, false, false},
	} {
		a := attemptFailure(tc.k, "failure", tc.start)
		if mayRetry(a) != tc.retry {
			t.Fatal(tc)
		}
		a.cleanupErr = errors.New("live child")
		if mayRetry(a) {
			t.Fatal("fallback on unverified shutdown")
		}
	}
}

func TestReviewOverloadFallbackRequiresSubmittedTurn(t *testing.T) {
	a := attemptFailure(errkind.Provider, "overloaded", true)
	a.turn.Error.Retryable = true
	if mayRetry(a) {
		t.Fatal("retried an unclassified provider startup failure")
	}
	a.startFailure = false
	if !mayRetry(a) {
		t.Fatal("missed retryable mid-turn overload")
	}
}

func TestReviewOutputKeepsMoreThanTheOrdinaryWaiterTail(t *testing.T) {
	chunk := strings.Repeat("x", 64<<10)
	events := []agent.Event{textEv("head-of-review\n")}
	for range 33 {
		events = append(events, textEv(chunk))
	}
	events = append(events, textEv("\nend-of-review"))
	rig := newWaitRig(t, 0, answerTurn(events...))
	conn := rig.dial(nil)
	res, failure := goWait(conn, waitStart{submit: submitPrompt(conn, "review")}, waitOptions{fullMessage: true}).result(t)
	wantResult(t, res, failure, statusCompleted)
	want := "head-of-review\n" + strings.Repeat(chunk, 33) + "\nend-of-review"
	if res.MessageCut || res.message() != want {
		t.Fatalf("full result was cut: bytes %d", len(res.message()))
	}
	path := filepath.Join(t.TempDir(), "full.md")
	var stdout bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&stdout)
	f := reviewFlags{out: path, maxMessage: 4}
	if err := f.render(t.Context(), cmd, reviewResultJSON{Attempts: []reviewAttemptJSON{{Status: statusCompleted}}, Status: statusCompleted, Message: res.message()}); err != nil {
		t.Fatal(err)
	}
	data, e := os.ReadFile(path)
	if e != nil || string(data) != want || stdout.String() != "head\n" {
		t.Fatalf("file bytes %d, stdout %q, %v", len(data), stdout.String(), e)
	}
}

func TestReviewCommandDeadlineDuringFallbackStartup(t *testing.T) {
	_, ws, _ := unattendedHome(t)
	shorten(t, &reviewFallbackFloor, 10*time.Millisecond)
	dir := t.TempDir()
	marker := filepath.Join(dir, "second-started")
	delayed := filepath.Join(dir, "slow-grok")
	if err := os.WriteFile(delayed, []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\nexec sleep 30\n", marker)), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRAZE_FAKE_SCRIPT", "codex-quota")
	t.Setenv("CODEX_API_KEY", "")
	writeCrazeConfig(t, fmt.Sprintf("[agents]\ncodex=%q\ngrok=%q\n[[targets.sol.routes]]\nprovider='codex'\nmodel='gpt-6.2-sol'\nbilling='subscription'\n[[targets.sol.routes]]\nprovider='grok'\nmodel='gpt-6.2-sol'\nbilling='subscription'\n", fakeAgentPath(t), delayed))
	out, diag, code := executeIn([]string{"review", "--target", "sol", "--allow-same-provider", "--effort", "low", "--timeout", "3s", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
	var doc reviewResultJSON
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(marker); err != nil || code != 5 || !doc.Stopping || doc.Status != reviewTimedOut || len(doc.Attempts) != 2 {
		t.Fatalf("exit %d: %+v, %s, %v", code, doc, diag, err)
	}
}

func TestReviewConfiguredDefaultPanel(t *testing.T) {
	_, ws, kids := unattendedHome(t)
	writeCrazeConfig(t, "[roles.review]\nseats=['opus']\n")
	for _, flags := range [][]string{nil, {"--role", "review"}} {
		out, stderr, code := executeIn(append([]string{"review", "--json", "-C", ws, "--criteria", "correctness"}, flags...), strings.NewReader(""))
		if code != 2 || !strings.Contains(out+stderr, "craze resolve --role review") || kids.count() != 0 {
			t.Fatal(code, out, stderr)
		}
	}
}
func TestReviewSpillSurvivesUnconfirmedStop(t *testing.T) {
	_, ws, _ := unattendedHome(t)
	initReviewRepo(t, ws)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	if err := os.WriteFile(filepath.Join(ws, "long"), []byte(strings.Repeat("line\n", 980)), 0600); err != nil {
		t.Fatal(err)
	}
	original := stopReviewHost
	stopReviewHost = func(h reviewHost, env rundir.Env) error {
		if err := original(h, env); err != nil {
			return err
		}
		return errors.New("could not verify exit")
	}
	t.Cleanup(func() { stopReviewHost = original })
	out, diag, code := executeIn([]string{"review", "--json", "--provider", "grok", "--allow-same-provider", "-C", ws, "--changes-since", "HEAD"}, strings.NewReader(""))
	_, part, ok := strings.Cut(diag, "retained spill after unconfirmed shutdown: ")
	spill, _, _ := strings.Cut(part, "\n")
	if code != 1 || !ok || !strings.HasSuffix(spill, "/changes.diff") {
		t.Fatal(code, out, diag)
	}
	data, err := os.ReadFile(spill)
	if err != nil || !bytes.Contains(data, []byte("line\nline")) {
		t.Fatal(err, spill)
	}
	if err = os.RemoveAll(filepath.Dir(spill)); err != nil {
		t.Fatal(err)
	}
}

func TestReviewRefusesReservedPanelWithCandidates(t *testing.T) {
	_, ws, kids := unattendedHome(t)
	writeCrazeConfig(t, "[roles.panel]\ncandidates=['sol']\n")
	out, diag, code := executeIn([]string{"review", "--json", "-C", ws, "--role", "panel", "inspect"}, strings.NewReader(""))
	if code != 2 || !strings.Contains(out+diag, "craze resolve --role panel") || kids.count() != 0 {
		t.Fatal(code, out, diag)
	}
}

func TestReviewProcessInspectionFailureIsInfrastructure(t *testing.T) {
	_, ws, kids := unattendedHome(t)
	original := newReviewScope
	newReviewScope = func(context.Context, bool) (*hostspawn.ReviewScope, error) {
		return nil, errors.New("process table unavailable")
	}
	t.Cleanup(func() { newReviewScope = original })
	out, diag, code := executeIn([]string{"review", "--json", "-C", ws, "--provider", "grok", "--allow-same-provider", "inspect"}, strings.NewReader(""))
	var doc failureBody
	if code != 1 || json.Unmarshal([]byte(out), &doc) != nil || doc.Error == nil || doc.Error.Kind != errkind.Internal || kids.count() != 0 {
		t.Fatal(code, out, diag)
	}
}

func TestReviewRendersCommandEndAfterCompletedAttempt(t *testing.T) {
	for _, expired := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if expired {
			cancel()
			ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		}
		r := reviewResultJSON{Status: statusCompleted, Message: "complete findings", Attempts: []reviewAttemptJSON{{Status: statusCompleted}}}
		// End the command after the waiter delivered a complete attempt,
		// before any command-level result has been chosen.
		cancel()
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		path := filepath.Join(t.TempDir(), "review.md")
		err := (reviewFlags{json: true, out: path}).render(ctx, cmd, r)
		var doc reviewResultJSON
		var exit *exitError
		wantCode, wantStatus := 3, statusCancelled
		if expired {
			wantCode, wantStatus = 5, reviewTimedOut
		}
		if !errors.As(err, &exit) || exit.code != wantCode || json.Unmarshal(out.Bytes(), &doc) != nil || doc.Status != wantStatus || !doc.Stopping || len(doc.Attempts) != 1 || doc.Attempts[0].Status != statusCompleted || doc.OutPath != path {
			t.Fatal(expired, err, out.String())
		}
		b, err := os.ReadFile(path)
		if err != nil || string(b) != r.Message {
			t.Fatal(string(b), err)
		}
	}
}

func TestReviewJSONFlagsDisplayLimitAfterSavingFullText(t *testing.T) {
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	path := filepath.Join(t.TempDir(), "review.md")
	r := reviewResultJSON{Status: statusCompleted, Message: "one two", Attempts: []reviewAttemptJSON{{Status: statusCompleted}}}
	if err := (reviewFlags{json: true, out: path, maxMessage: 3}).render(t.Context(), cmd, r); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	var doc reviewResultJSON
	if json.Unmarshal(out.Bytes(), &doc) != nil || !doc.MessageCut || doc.Message != "one" || doc.OutPath != path || string(b) != r.Message || err != nil {
		t.Fatal(out.String(), string(b), err)
	}
}

// Keep the writer at its first backpressure check until the reader resumes.
// The first call returns the cancellation state observed before the barrier.
type reviewPipeBarrier struct {
	context.Context
	blocked, resume chan struct{}
	once            sync.Once
}

func (c *reviewPipeBarrier) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.blocked); <-c.resume })
	return err
}
func TestReviewPipeReopeningAfterCommandEnd(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { reader.Close(); writer.Close() })
		fd := int(writer.Fd())
		if err := unix.SetNonblock(fd, true); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4096)
		for {
			_, err = unix.Write(fd, buf)
			if errors.Is(err, unix.EAGAIN) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		if timeout {
			cancel()
			ctx, cancel = context.WithTimeout(t.Context(), 200*time.Millisecond)
		}
		barrier := &reviewPipeBarrier{Context: ctx, blocked: make(chan struct{}), resume: make(chan struct{})}
		done := make(chan error, 1)
		go func() { _, err := (&reviewOutput{ctx: barrier, dst: writer}).Write([]byte("late")); done <- err }()
		select {
		case <-barrier.blocked:
		case <-time.After(serveStep):
			cancel()
			close(barrier.resume)
			t.Fatal("writer never saw the full pipe")
		}
		if timeout {
			<-ctx.Done()
		} else {
			cancel()
		}
		if _, err := reader.Read(buf); err != nil {
			close(barrier.resume)
			cancel()
			t.Fatal(err)
		}
		close(barrier.resume)
		select {
		case got := <-done:
			if !errors.Is(got, ctx.Err()) {
				t.Fatal(timeout, got, ctx.Err())
			}
		case <-time.After(serveStep):
			t.Fatal("writer did not exit")
		}
		cancel()
	}
}

func TestReviewRoleCrossCandidateFallback(t *testing.T) {
	_, ws, _ := unattendedHome(t)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	t.Setenv("CODEX_API_KEY", "")
	for _, k := range []string{"CRAZE_SESSION_PROVIDER", "CLAUDECODE", "ANTIGRAVITY_AGENT", "GROK_AGENT", "CURSOR_AGENT", "CODEX_THREAD_ID"} {
		t.Setenv(k, "")
	}
	fake := fakeAgentPath(t)
	codexWrap := filepath.Join(t.TempDir(), "fake-codex")
	if err := os.WriteFile(codexWrap, []byte(fmt.Sprintf("#!/bin/sh\nexec %q -script codex-quota \"$@\"\n", fake)), 0700); err != nil {
		t.Fatal(err)
	}
	writeCrazeConfig(t, fmt.Sprintf(`[agents]
codex=%q
grok=%q
[targets.sol]
routes=[{provider='codex', model='gpt-6.2-sol', billing='subscription'}]
[targets.astra]
routes=[]
[targets.opus]
routes=[{provider='grok', model='gpt-6.2-sol', billing='subscription'}]
[targets.neon]
routes=[]
`, codexWrap, fake))
	out, diag, code := executeIn([]string{"review", "--role", "review", "--allow-same-provider", "--effort", "low", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
	var doc reviewResultJSON
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(out, diag, err)
	}
	if code != 0 || doc.Status != statusCompleted || doc.Route == nil || doc.Route.Target != "opus" || doc.Route.Provider != "grok" || len(doc.Attempts) != 2 || doc.Attempts[0].Target != "sol" || doc.Attempts[0].Kind != errkind.Quota || doc.Attempts[1].Target != "opus" {
		t.Fatalf("exit %d: %+v, %s", code, doc, diag)
	}
}

func TestIsPoolExhaustedQuota(t *testing.T) {
	verifiedCodex := routing.Choice{Target: "sol", Provider: "codex", Model: "gpt-6.2-sol", Billing: routing.Subscription, Provisional: false}
	provisionalCodex := routing.Choice{Target: "sol", Provider: "codex", Model: "gpt-6.2-sol", Billing: routing.Subscription, Provisional: true}
	nativeRoute := routing.Choice{Target: "sol", Provider: "native", Model: "chatgpt/gpt-6.2-sol", Billing: routing.Subscription}

	makeQuota := func(status int, code string) attemptResult {
		return attemptResult{
			turn: &turnResult{
				Status: statusFailed,
				Error:  newResultError("quota failure", errkind.Info{Kind: errkind.Quota, Status: status, ProviderCode: code}),
			},
		}
	}

	for _, code := range []string{
		"usagelimitexceeded",
		"insufficient_quota",
		"credit_balance_exhausted",
		"project_spend_limit_exceeded",
		"organization_spend_limit_exceeded",
		"organization_usage_limit_exceeded",
		"apikeyspendlimitexceeded",
		"billing_error",
		"subscription_sharing_usage_limit_exceeded",
	} {
		if !isPoolExhaustedQuota(makeQuota(429, code), verifiedCodex) {
			t.Errorf("code %q: want true", code)
		}
	}
	// Case-insensitive match even if a caller constructs Detail directly.
	upper := attemptResult{turn: &turnResult{Status: statusFailed, Error: &resultError{Kind: errkind.Quota, Detail: &errorDetail{ProviderCode: "UsageLimitExceeded"}}}}
	if !isPoolExhaustedQuota(upper, verifiedCodex) {
		t.Error("mixed-case UsageLimitExceeded: want true")
	}
	// HTTP 402 without a provider code.
	if !isPoolExhaustedQuota(makeQuota(402, ""), nativeRoute) {
		t.Error("HTTP 402: want true")
	}
	// chatgptauth.ErrUsageLimited carries ProviderCode subscription_sharing_usage_limit_exceeded through agent.ErrorInfo.
	errInfo := agent.ErrorInfo(chatgptauth.ErrUsageLimited)
	usageLimitAttempt := attemptResult{turn: &turnResult{Status: statusFailed, Error: newResultError("plan limit", errInfo)}}
	if !isPoolExhaustedQuota(usageLimitAttempt, nativeRoute) {
		t.Errorf("chatgptauth.ErrUsageLimited (info=%+v): want true", errInfo)
	}
	// Claude adapter billing_error preserves ProviderCode "billing_error" for pool exhaustion.
	claudeInfo, ok := agent.ClaudeErrorInfo(-32603, []byte(`{"errorKind":"billing_error"}`), "credit exhausted")
	claudeRoute := routing.Choice{Target: "fable", Provider: "claude", Model: "fable", Billing: routing.Subscription}
	claudeBillingAttempt := attemptResult{turn: &turnResult{Status: statusFailed, Error: newResultError("billing error", claudeInfo)}}
	if !ok || !isPoolExhaustedQuota(claudeBillingAttempt, claudeRoute) {
		t.Errorf("ClaudeErrorInfo billing_error (ok=%v info=%+v): want true", ok, claudeInfo)
	}

	// Non-account / excluded failures must NOT poison pools.
	for _, tc := range []struct {
		name    string
		attempt attemptResult
		route   routing.Choice
	}{
		{"sessionBudgetExceeded", makeQuota(0, "sessionbudgetexceeded"), verifiedCodex},
		{"rateLimitExceeded", makeQuota(429, "ratelimitexceeded"), verifiedCodex},
		{"unstructured 429", makeQuota(429, ""), verifiedCodex},
		{"nil detail", attemptFailure(errkind.Quota, "rate limited", false), verifiedCodex},
		{"auth failure", attemptFailure(errkind.Auth, "not signed in", true), verifiedCodex},
		{"provisional codex startup quota", makeQuota(0, "usagelimitexceeded"), provisionalCodex},
		{"message cut", func() attemptResult { a := makeQuota(0, "usagelimitexceeded"); a.turn.MessageCut = true; return a }(), verifiedCodex},
		{"cleanup error", func() attemptResult {
			a := makeQuota(0, "usagelimitexceeded")
			a.cleanupErr = errors.New("orphan")
			return a
		}(), verifiedCodex},
	} {
		if isPoolExhaustedQuota(tc.attempt, tc.route) {
			t.Errorf("%s: want false", tc.name)
		}
	}
}

func TestQuotaPool(t *testing.T) {
	stubLookup := func(model string) (driver, provider string, customEndpoint bool) {
		switch model {
		case "chatgpt/gpt-6.2-sol", "my-chatgpt-alias":
			return modeltable.DriverChatGPT, modeltable.ChatGPTProvider, false
		case "openai/gpt-6.2-sol":
			return modeltable.DriverOpenAIResponses, modeltable.OpenAIProvider, false
		case "openai/compat-model":
			return modeltable.DriverOpenAICompat, modeltable.OpenAIProvider, false
		case "anthropic/claude-opus-5-5":
			return modeltable.DriverAnthropic, modeltable.AnthropicProvider, false
		case "openrouter/gpt-sol-latest":
			return modeltable.DriverOpenRouter, "openrouter", false
		case "proxy/gpt-6.2-sol":
			return modeltable.DriverOpenAIResponses, modeltable.OpenAIProvider, true
		default:
			return "", "", true
		}
	}
	lookupFn := func() nativePoolLookup { return stubLookup }

	for _, tc := range []struct {
		choice routing.Choice
		want   string
	}{
		{routing.Choice{Provider: "codex", Model: "gpt-6.2-sol", Billing: routing.Subscription}, "chatgpt_subscription"},
		{routing.Choice{Provider: "codex", Model: "gpt-6.2-astra", Billing: routing.Subscription}, "chatgpt_subscription"},
		{routing.Choice{Provider: "native", Model: "chatgpt/gpt-6.2-sol", Billing: routing.Subscription}, "chatgpt_subscription"},
		{routing.Choice{Provider: "native", Model: "my-chatgpt-alias", Billing: routing.Subscription}, "chatgpt_subscription"},
		{routing.Choice{Provider: "codex", Model: "gpt-6.2-sol", Billing: routing.APIKey}, "codex_api_key"},
		{routing.Choice{Provider: "native", Model: "openai/gpt-6.2-sol", Billing: routing.APIKey}, "native_openai_api_key"},
		{routing.Choice{Provider: "native", Model: "openai/compat-model", Billing: routing.APIKey}, "native_openai_api_key"},
		{routing.Choice{Provider: "claude", Model: "opus", Billing: routing.Subscription}, "anthropic_subscription"},
		{routing.Choice{Provider: "native", Model: "anthropic/claude-opus-5-5", Billing: routing.APIKey}, "anthropic_api_key"},
		{routing.Choice{Provider: "antigravity", Model: "gemini-4-neon", Billing: routing.Subscription}, "google_subscription"},
		{routing.Choice{Provider: "grok", Model: "grok-4.7", Billing: routing.Subscription}, "grok_subscription"},
		{routing.Choice{Provider: "native", Model: "openrouter/gpt-sol-latest", Billing: routing.Metered}, "openrouter_metered"},
		// Unpooled fail-open cases:
		{routing.Choice{Provider: "native", Model: "proxy/gpt-6.2-sol", Billing: routing.APIKey}, ""},
		{routing.Choice{Provider: "native", Model: "unknown/model", Billing: routing.APIKey}, ""},
		{routing.Choice{Provider: "grok", Model: "grok-4.7", Billing: routing.APIKey}, ""},
		{routing.Choice{Provider: "codex", Model: "gpt-6.2-sol", Billing: routing.Metered}, ""},
		{routing.Choice{Provider: "codex", Model: "gpt-6.2-sol", Billing: "unknown"}, ""},
		{routing.Choice{Provider: "claude", Model: "opus", Billing: routing.APIKey}, ""},
	} {
		if got := quotaPool(tc.choice, lookupFn); got != tc.want {
			t.Errorf("quotaPool(%+v) = %q, want %q", tc.choice, got, tc.want)
		}
	}
	if got := quotaPool(routing.Choice{Provider: "native", Model: "chatgpt/gpt-6.2-sol", Billing: routing.Subscription}, nil); got != "" {
		t.Errorf("nil lookup = %q, want empty", got)
	}

	// Verify real loadNativePoolLookup detects custom aliases by driver/provider
	// and treats overridden OpenAI base_url as a custom endpoint (unpooled "").
	home := t.TempDir()
	t.Setenv("CRAZE_HOME", home)
	nativeDir := filepath.Join(home, "native")
	if err := os.MkdirAll(nativeDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nativeDir, modeltable.ProvidersFile), []byte(`version = 1
[providers.openai]
base_url = "https://proxy.example.test/v1"
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nativeDir, modeltable.ModelsFile), []byte(`version = 1
[models."my-sol"]
provider = "chatgpt"
wire_model = "gpt-6.2-sol"
`), 0600); err != nil {
		t.Fatal(err)
	}
	realLookup := loadNativePoolLookup()
	if realLookup == nil {
		t.Fatal("loadNativePoolLookup returned nil")
	}
	if got := quotaPool(routing.Choice{Provider: "native", Model: "my-sol", Billing: routing.Subscription}, func() nativePoolLookup { return realLookup }); got != "chatgpt_subscription" {
		t.Fatalf("custom chatgpt alias pool = %q, want chatgpt_subscription", got)
	}
	if got := quotaPool(routing.Choice{Provider: "native", Model: "openai/gpt-6.2-sol", Billing: routing.APIKey}, func() nativePoolLookup { return realLookup }); got != "" {
		t.Fatalf("overridden openai base_url pool = %q, want empty", got)
	}
	if got := quotaPool(routing.Choice{Provider: "native", Model: "anthropic/claude-opus-5-5", Billing: routing.APIKey}, func() nativePoolLookup { return realLookup }); got != "anthropic_api_key" {
		t.Fatalf("shipped anthropic pool = %q, want anthropic_api_key", got)
	}
	// Equivalent normalized OpenAI endpoint (explicit :443 port) remains pooled.
	if err := os.WriteFile(filepath.Join(nativeDir, modeltable.ProvidersFile), []byte(`version = 1
[providers.openai]
base_url = "https://API.OPENAI.COM:443/v1/"
`), 0600); err != nil {
		t.Fatal(err)
	}
	normLookup := loadNativePoolLookup()
	if got := quotaPool(routing.Choice{Provider: "native", Model: "openai/gpt-6.2-sol", Billing: routing.APIKey}, func() nativePoolLookup { return normLookup }); got != "native_openai_api_key" {
		t.Fatalf("equivalent normalized openai base_url pool = %q, want native_openai_api_key", got)
	}
}

func TestReviewQuotaPoolSkippingLoop(t *testing.T) {
	setupSeams := func(t *testing.T, probe routing.Probe, attemptFn func(context.Context, string, string, routing.Choice, bool, time.Duration) attemptResult) string {
		t.Helper()
		home := t.TempDir()
		ws := t.TempDir()
		initReviewRepo(t, ws)
		t.Setenv("CRAZE_HOME", home)
		t.Setenv("HOME", home)
		for _, k := range []string{"CRAZE_SESSION_PROVIDER", "CLAUDECODE", "ANTIGRAVITY_AGENT", "GROK_AGENT", "CURSOR_AGENT", "CODEX_THREAD_ID", "CODEX_API_KEY"} {
			t.Setenv(k, "")
		}
		origAttempt, origProbe, origLookup := reviewAttempt, reviewRouteProbe, reviewNativePoolLookup
		reviewAttempt = attemptFn
		reviewRouteProbe = func(string) routing.Probe { return probe }
		reviewNativePoolLookup = func() nativePoolLookup {
			return func(model string) (string, string, bool) {
				switch {
				case strings.HasPrefix(model, "chatgpt/"):
					return modeltable.DriverChatGPT, modeltable.ChatGPTProvider, false
				case strings.HasPrefix(model, "openai/"):
					return modeltable.DriverOpenAIResponses, modeltable.OpenAIProvider, false
				case strings.HasPrefix(model, "anthropic/"):
					return modeltable.DriverAnthropic, modeltable.AnthropicProvider, false
				case strings.HasPrefix(model, "openrouter/"):
					return modeltable.DriverOpenRouter, "openrouter", false
				default:
					return "", "", true
				}
			}
		}
		t.Cleanup(func() {
			reviewAttempt = origAttempt
			reviewRouteProbe = origProbe
			reviewNativePoolLookup = origLookup
		})
		return ws
	}

	allReady := func(provider, _ string) routing.Facts {
		if provider == "codex" {
			return routing.Facts{Provisional: true, Note: "verified at start via account/read"}
		}
		return routing.Facts{}
	}
	quotaErr := func(billing, code string) attemptResult {
		return attemptResult{
			billing: billing,
			turn: &turnResult{
				Status: statusFailed,
				Error:  newResultError("account quota", errkind.Info{Kind: errkind.Quota, ProviderCode: code}),
			},
		}
	}
	okAttempt := func(msg, billing string) attemptResult {
		return attemptResult{
			billing: billing,
			turn:    &turnResult{Status: statusCompleted, Message: &msg},
		}
	}

	t.Run("target sol skips native chatgpt and exits 3", func(t *testing.T) {
		var launched []string
		ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Provider+"/"+route.Model)
			return quotaErr(routing.Subscription, "usagelimitexceeded")
		})
		out, diag, code := executeIn([]string{"review", "--target", "sol", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		var doc reviewResultJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 3 || !slices.Equal(launched, []string{"codex/gpt-6.2-sol"}) || len(doc.Attempts) != 1 ||
			len(doc.Skipped) != 1 || doc.Skipped[0] != (routing.Skip{Target: "sol", Provider: "native", Model: "chatgpt/gpt-6.2-sol", Reason: routing.QuotaPoolExhausted}) ||
			doc.Error == nil || doc.Error.Kind != errkind.Quota ||
			!strings.Contains(diag, "craze review: skipped sol native quota_pool_exhausted") {
			t.Fatalf("code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}
	})

	t.Run("role review skips shared chatgpt pool across sol and astra and lands on opus attempt 2", func(t *testing.T) {
		var launched []string
		ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Target+":"+route.Provider+"/"+route.Model)
			if route.Provider == "codex" {
				return quotaErr(routing.Subscription, "usagelimitexceeded")
			}
			return okAttempt("opus review ok", "")
		})
		out, diag, code := executeIn([]string{"review", "--role", "review", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		var doc reviewResultJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		wantLaunched := []string{"sol:codex/gpt-6.2-sol", "opus:claude/opus"}
		wantSkipped := []routing.Skip{
			{Target: "sol", Provider: "native", Model: "chatgpt/gpt-6.2-sol", Reason: routing.QuotaPoolExhausted},
			{Target: "astra", Provider: "codex", Model: "gpt-6.2-astra", Reason: routing.QuotaPoolExhausted},
			{Target: "astra", Provider: "native", Model: "chatgpt/gpt-6.2-astra", Reason: routing.QuotaPoolExhausted},
		}
		if code != 0 || !slices.Equal(launched, wantLaunched) || !slices.Equal(doc.Skipped, wantSkipped) ||
			len(doc.Attempts) != 2 || !strings.Contains(diag, "craze review: attempt 2 claude/opus") {
			t.Fatalf("code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}
	})

	t.Run("sessionBudgetExceeded, rateLimitExceeded, and Auth do not poison pool", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			fail attemptResult
		}{
			{"sessionBudgetExceeded", quotaErr(routing.Subscription, "sessionbudgetexceeded")},
			{"rateLimitExceeded", quotaErr(routing.Subscription, "ratelimitexceeded")},
			{"auth", attemptFailure(errkind.Auth, "codex not signed in", true)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var launched []string
				ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
					launched = append(launched, route.Provider)
					if route.Provider == "codex" {
						return tc.fail
					}
					return okAttempt("native ok", "")
				})
				out, diag, code := executeIn([]string{"review", "--target", "sol", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
				var doc reviewResultJSON
				if err := json.Unmarshal([]byte(out), &doc); err != nil {
					t.Fatal(out, diag, err)
				}
				if code != 0 || !slices.Equal(launched, []string{"codex", "native"}) || len(doc.Skipped) != 0 || strings.Contains(out, `"skipped"`) {
					t.Fatalf("code=%d launched=%v out=%s diag=%s", code, launched, out, diag)
				}
			})
		}
	})

	t.Run("separate API-key pools never cross-suppress", func(t *testing.T) {
		// Case 1: codex runtime api_key quota does not suppress native/chatgpt or native/openai.
		var launched []string
		ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Provider+"/"+route.Model)
			if route.Provider == "codex" {
				return quotaErr(routing.APIKey, "usagelimitexceeded")
			}
			if route.Model == "chatgpt/gpt-6.2-sol" {
				return quotaErr("", "ratelimitexceeded")
			}
			return okAttempt("openai api ok", "")
		})
		out, diag, code := executeIn([]string{"review", "--target", "sol", "--allow-paid-fallback", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		var doc reviewResultJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 0 || !slices.Equal(launched, []string{"codex/gpt-6.2-sol", "native/chatgpt/gpt-6.2-sol", "native/openai/gpt-6.2-sol"}) || len(doc.Skipped) != 0 {
			t.Fatalf("apikey codex: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}

		// Case 2: codex subscription quota under --allow-paid-fallback skips native/chatgpt but runs native/openai.
		launched = nil
		ws = setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Provider+"/"+route.Model)
			if route.Provider == "codex" {
				return quotaErr(routing.Subscription, "usagelimitexceeded")
			}
			return okAttempt("openai paid ok", "")
		})
		out, diag, code = executeIn([]string{"review", "--target", "sol", "--allow-paid-fallback", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		doc = reviewResultJSON{}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 0 || !slices.Equal(launched, []string{"codex/gpt-6.2-sol", "native/openai/gpt-6.2-sol"}) ||
			len(doc.Skipped) != 1 || doc.Skipped[0].Model != "chatgpt/gpt-6.2-sol" ||
			!strings.Contains(diag, "craze review: attempt 2 native/openai/gpt-6.2-sol") {
			t.Fatalf("sub codex paid fallback: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}
	})

	t.Run("provisional startup quota, dirty workspace, and fallback floor ordering", func(t *testing.T) {
		// Provisional codex startup quota (a.billing == "") does NOT poison chatgpt_subscription.
		var launched []string
		ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Provider)
			if route.Provider == "codex" {
				return quotaErr("", "usagelimitexceeded")
			}
			return okAttempt("native ok", "")
		})
		out, diag, code := executeIn([]string{"review", "--target", "sol", "--allow-paid-fallback", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		var doc reviewResultJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 0 || !slices.Equal(launched, []string{"codex", "native"}) || len(doc.Skipped) != 0 {
			t.Fatalf("provisional startup quota: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}

		// Dirty workspace mutation during quota failure emits no skipped entries.
		launched = nil
		ws = setupSeams(t, allReady, func(_ context.Context, dir, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Provider)
			if err := os.WriteFile(filepath.Join(dir, "mutated.txt"), []byte("dirty"), 0600); err != nil {
				t.Fatal(err)
			}
			return quotaErr(routing.Subscription, "usagelimitexceeded")
		})
		out, diag, code = executeIn([]string{"review", "--target", "sol", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		doc = reviewResultJSON{}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 3 || !slices.Equal(launched, []string{"codex"}) || len(doc.Skipped) != 0 || doc.Error == nil || doc.Error.Kind != errkind.DirtyTree {
			t.Fatalf("dirty quota: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}

		// <45s fallback floor still records skipped ChatGPT siblings before stopping ahead of opus.
		launched = nil
		ws = setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Target+":"+route.Provider)
			return quotaErr(routing.Subscription, "usagelimitexceeded")
		})
		shorten(t, &reviewFallbackFloor, time.Hour)
		out, diag, code = executeIn([]string{"review", "--role", "review", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		doc = reviewResultJSON{}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 3 || !slices.Equal(launched, []string{"sol:codex"}) || len(doc.Attempts) != 1 || len(doc.Skipped) != 3 || doc.Error == nil || doc.Error.Kind != errkind.Quota {
			t.Fatalf("floor ordering: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}
	})

	t.Run("non-ChatGPT pool anthropic_subscription skips sibling on billing_error", func(t *testing.T) {
		var launched []string
		ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Target+":"+route.Provider)
			if route.Provider == "claude" {
				return quotaErr("", "billing_error")
			}
			return okAttempt("neon ok", "")
		})
		writeCrazeConfig(t, "[roles.custom]\ncandidates = ['fable', 'opus', 'neon']\n")
		out, diag, code := executeIn([]string{"review", "--role", "custom", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		var doc reviewResultJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 0 || !slices.Equal(launched, []string{"fable:claude", "neon:antigravity"}) ||
			len(doc.Skipped) != 1 || doc.Skipped[0] != (routing.Skip{Target: "opus", Provider: "claude", Model: "opus", Reason: routing.QuotaPoolExhausted}) ||
			!strings.Contains(diag, "craze review: attempt 2 antigravity/gemini-4-neon") {
			t.Fatalf("anthropic pool: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}
	})

	t.Run("provisional codex skip uses verified runtime billing and fails open before verification under paid fallback", func(t *testing.T) {
		// Case 1: native/chatgpt exhausts chatgpt_subscription first under --allow-paid-fallback;
		// an unverified provisional codex route (which may use a saved API key) is NOT skipped.
		var launched []string
		ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Target+":"+route.Provider)
			if route.Provider == "native" {
				return quotaErr("", "subscription_sharing_usage_limit_exceeded")
			}
			return okAttempt("codex api key ok", routing.APIKey)
		})
		writeCrazeConfig(t, `
[targets.first]
maker = "openai"
[[targets.first.routes]]
provider = "native"
model = "chatgpt/gpt-6.2-sol"
billing = "subscription"
[[targets.first.routes]]
provider = "codex"
model = "gpt-6.2-sol"
billing = "subscription"
`)
		out, diag, code := executeIn([]string{"review", "--target", "first", "--allow-paid-fallback", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		var doc reviewResultJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 0 || !slices.Equal(launched, []string{"first:native", "first:codex"}) || len(doc.Skipped) != 0 {
			t.Fatalf("unverified codex after native quota: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}

		// Case 2: codex/sol fails with verified api_key quota under --allow-paid-fallback;
		// later provisional codex/astra inherits verified api_key billing and IS skipped.
		launched = nil
		ws = setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			launched = append(launched, route.Target+":"+route.Provider)
			if route.Provider == "codex" {
				return quotaErr(routing.APIKey, "usagelimitexceeded")
			}
			return okAttempt("opus ok", "")
		})
		writeCrazeConfig(t, `
[targets.sol]
[[targets.sol.routes]]
provider = "codex"
model = "gpt-6.2-sol"
billing = "subscription"
[targets.astra]
[[targets.astra.routes]]
provider = "codex"
model = "gpt-6.2-astra"
billing = "subscription"
[roles.custom]
candidates = ["sol", "astra", "opus"]
`)
		out, diag, code = executeIn([]string{"review", "--role", "custom", "--allow-paid-fallback", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		doc = reviewResultJSON{}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(out, diag, err)
		}
		if code != 0 || !slices.Equal(launched, []string{"sol:codex", "opus:claude"}) ||
			len(doc.Skipped) != 1 || doc.Skipped[0] != (routing.Skip{Target: "astra", Provider: "codex", Model: "gpt-6.2-astra", Reason: routing.QuotaPoolExhausted}) {
			t.Fatalf("verified codex api_key sibling skip: code=%d launched=%v doc=%+v diag=%s", code, launched, doc, diag)
		}
	})

	t.Run("avoids native pool lookup on last attempt and when no exhausted pool matches native", func(t *testing.T) {
		// Case 1: single native route fails with quota; no remaining route, so loader is never called.
		var loads int
		ws := setupSeams(t, allReady, func(_ context.Context, _, _ string, _ routing.Choice, _ bool, _ time.Duration) attemptResult {
			return quotaErr("", "subscription_sharing_usage_limit_exceeded")
		})
		reviewNativePoolLookup = func() nativePoolLookup {
			loads++
			return nil
		}
		writeCrazeConfig(t, `
[targets.only]
maker = "openai"
[[targets.only.routes]]
provider = "native"
model = "chatgpt/gpt-6.2-sol"
billing = "subscription"
`)
		_, diag, code := executeIn([]string{"review", "--target", "only", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		if code != 3 || loads != 0 {
			t.Fatalf("last-attempt native quota: code=%d loads=%d diag=%s", code, loads, diag)
		}

		// Case 2: claude fails with billing_error (anthropic_subscription), next route is native/openai;
		// no exhausted pool can match a native route, so loader is never called.
		loads = 0
		ws = setupSeams(t, allReady, func(_ context.Context, _, _ string, route routing.Choice, _ bool, _ time.Duration) attemptResult {
			if route.Provider == "claude" {
				return quotaErr("", "billing_error")
			}
			return okAttempt("native ok", "")
		})
		reviewNativePoolLookup = func() nativePoolLookup {
			loads++
			return nil
		}
		writeCrazeConfig(t, `
[targets.mix]
maker = "anthropic"
[[targets.mix.routes]]
provider = "claude"
model = "opus"
billing = "subscription"
[[targets.mix.routes]]
provider = "native"
model = "openai/gpt-6.2-sol"
billing = "api_key"
`)
		_, diag, code = executeIn([]string{"review", "--target", "mix", "--allow-paid-fallback", "--json", "-C", ws, "inspect"}, strings.NewReader(""))
		if code != 0 || loads != 0 {
			t.Fatalf("non-matching native pool skip: code=%d loads=%d diag=%s", code, loads, diag)
		}
	})
}
