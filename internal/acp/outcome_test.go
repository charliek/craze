package acp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"
)

// unsupportedDialects are dialects no outcome builder has a reply shape for:
// the retired cursor dialect's id, and one nobody ever spoke.
var unsupportedDialects = []DialectID{"cursor", "bogus"}

// TestOutcomeBuildersRefuseAnUnsupportedDialect (plan 060): an ask, a plan or
// the cancelled answer to either, built for a dialect with no shape for it, is
// errUnsupportedDialect naming the dialect — never another dialect's envelope.
// A permission request's cancelled answer is ACP's own on every dialect.
func TestOutcomeBuildersRefuseAnUnsupportedDialect(t *testing.T) {
	ask := AskQuestionRequest{Questions: []AskQuestion{{ID: "q1", Prompt: "?", Options: []AskOption{{ID: "a", Label: "A"}}}}}
	for _, d := range unsupportedDialects {
		want := errUnsupportedDialect(d).Error()
		check := func(what string, raw json.RawMessage, err error) {
			t.Helper()
			if err == nil || err.Error() != want || raw != nil {
				t.Errorf("%s on %q = %s, %v; want no body and %q", what, d, raw, err, want)
			}
		}
		raw, err := askOutcome(d, ask, AskDecision{Answers: map[string][]string{"q1": {"a"}}})
		check("askOutcome", raw, err)
		raw, err = planOutcome(d, PlanDecision{Accept: true})
		check("planOutcome", raw, err)
		for _, m := range []string{MethodGrokAskUserQuestion, MethodGrokAskUserQuestionWrapped, MethodGrokExitPlanMode, MethodGrokExitPlanModeWrapped} {
			raw, err = cancelledResult(d, m)
			check("cancelledResult "+m, raw, err)
		}
		if raw, err := cancelledResult(d, MethodRequestPermission); err != nil || string(raw) != `{"outcome":{"outcome":"cancelled"}}` {
			t.Errorf("a permission's cancelled answer on %q = %s, %v", d, raw, err)
		}
	}
	// The control: the dialects that own the shapes still build them.
	if raw, err := planOutcome(DialectGrok, PlanDecision{Accept: true}); err != nil || string(raw) != `{"outcome":"approved"}` {
		t.Fatalf("grok plan = %s, %v", raw, err)
	}
	if raw, err := cancelledResult(DialectGrok, MethodGrokAskUserQuestion); err != nil || string(raw) != `{"outcome":"cancelled"}` {
		t.Fatalf("grok cancelled ask = %s, %v", raw, err)
	}
	if _, err := askOutcome(DialectClaude, ask, AskDecision{Cancelled: true}); err != nil {
		t.Fatalf("claude ask: %v", err)
	}
}

// TestAnUnsupportedOutcomeIsAnInternalErrorOnTheWire: when a request reaches
// an outcome builder on a dialect it has no shape for, the agent is still
// answered — with -32603 naming the dialect — rather than left waiting or
// handed another dialect's envelope. Production never registers such a
// request (dialectHandles refuses it first), so the test registers a grok
// plan on an antigravity client by hand and lets its stale turn answer it.
func TestAnUnsupportedOutcomeIsAnInternalErrorOnTheWire(t *testing.T) {
	p := newRawPipeDialect(t, DialectAntigravity)
	in := p.client.register(&Message{
		JSONRPC: jsonrpcVersion,
		ID:      json.RawMessage(`21`),
		Method:  MethodGrokExitPlanMode,
		Params:  json.RawMessage(grokPlanParams),
	}, RequestParams{})
	p.client.mu.Lock()
	p.client.turn++
	p.client.mu.Unlock()
	go p.client.runIncoming(in, func(*pendingReq) { t.Error("the handler ran for a stale request") })
	msg := p.readWithin(t, 3*time.Second, "the stale request's reply")
	if msg.Error == nil || msg.Error.Code != CodeInternalError || msg.Result != nil {
		t.Fatalf("reply %+v, want a -32603 error", msg)
	}
	if want := errUnsupportedDialect(DialectAntigravity).Error(); msg.Error.Message != want {
		t.Fatalf("error message %q, want %q", msg.Error.Message, want)
	}
	if CodeInternalError != -32603 {
		t.Fatalf("CodeInternalError = %d, want JSON-RPC's -32603", CodeInternalError)
	}
}

// TestSpawnRefusesAnEmptyDialect: there is no default dialect (plan 060), so a
// spawn that names none is refused before any process starts.
func TestSpawnRefusesAnEmptyDialect(t *testing.T) {
	marker := t.TempDir() + "/ran"
	c, err := Spawn(SpawnOptions{Binary: "/bin/sh", Args: []string{"-c", "touch '" + marker + "'"}})
	if err == nil {
		_ = c.Close()
		t.Fatal("a spawn with no dialect started")
	}
	if !strings.Contains(err.Error(), "names no dialect") {
		t.Fatalf("error %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("the refused spawn ran its binary")
	}
	// The control: the same spawn naming a dialect runs.
	c, err = Spawn(SpawnOptions{Binary: "/bin/sh", Args: []string{"-c", "touch '" + marker + "'"}, Dialect: DialectGrok})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, statErr := os.Stat(marker); statErr == nil {
			break
		} else if !errors.Is(statErr, fs.ErrNotExist) || time.Now().After(deadline) {
			t.Fatalf("the spawn naming a dialect never ran: %v", statErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
