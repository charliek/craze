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
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/hostspawn"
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
