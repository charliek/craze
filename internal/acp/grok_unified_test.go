package acp

// The grok 2.0.13 [unified] wire, from plan 060's live smoke (§ 8 step 3,
// smoke-3, 2026-12-06), pinned beside the older captures in testdata/grok-queue
// and testdata/grok-subagent. Its two fixtures:
//
//   - grok-queue/unified-interject.jsonl: a craze turn (PROMPT-1) with a merged
//     interjection, then the follow-up craze had queued behind it (PROMPT-2).
//   - grok-subagent/unified.jsonl: a craze turn (PROMPT-1) that spawns one
//     sub-agent (CHILD) and waits for it.
//
// The queue/changed, interjection, subagent_spawned and subagent_finished
// lines, the child session's queue/changed among them, are the smoke's
// wire-tap excerpts with the ids replaced: the session by SESSION or PARENT,
// the sub-agent by CHILD (subagent_id, child_session_id and agentAddress were
// one uuid on the wire), the running prompt by PROMPT-n; PROMPT-2's lines repeat
// PROMPT-1's shape. No excerpt of turn_completed or prompt_complete was kept, so
// those lines carry exactly the keys the smoke's key-set diff gives the real
// ones — prompt_complete without the cancellation keys, turn_completed without
// any _meta and with its modelUsage keyed composer-2.5 — and placeholder values:
// agentResult null as in the older captures, the usage the smoke's rounded
// paid-turn figures and 0 where it has none (craze reads no usage there). The
// spawn_subagent tool_call is left out (only part of it was kept), as is the
// child's own stream.
//
// What the unified build changed:
//
//   - queue/changed never carries runningText and never lists craze's prompt in
//     entries[], so learnPromptIDLocked never learns the prompt's id and every
//     turn ends on settlesLocked's id-unknown path.
//   - a sub-agent's child session sends a queue/changed of its own, with
//     parentSessionId; it is not the active session, so it is dropped.
//   - subagent_spawned and subagent_finished carry no attempt_id, role or
//     capability_mode and no notification _meta eventId or agentTimestampMs;
//     spawned's _meta has x.ai/subagentModelName and x.ai/childQueueActions. No
//     subagent_progress came (the child ran 4.8 s).

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// The smoke's prompts. grok never echoes a prompt's text on the unified build,
// so only the interjection's text reaches the wire back.
const (
	unifiedSleepPrompt   = "Run the shell command \"sleep 50 && echo step2\" in the foreground and wait for it to finish, then reply with the word DONE followed by anything else you were asked to include."
	unifiedQueuedPrompt  = "Use your ask_user_question tool to ask me exactly one multiple-choice question: which fruit should I name, apple or cherry?"
	unifiedSpawnPrompt   = "Do these steps in order. Step 1: use the spawn_subagent tool to start exactly one explore sub-agent that lists the files in the current directory and reports them in one line; wait for its result."
	unifiedInterjectText = "Also include the word BANANA in your final reply."
)

// notSettled fails the test when the prompt returns within a short window.
func notSettled(t *testing.T, done <-chan struct {
	res *PromptResult
	err error
}, what string) {
	t.Helper()
	select {
	case out := <-done:
		t.Fatalf("%s: %+v %v", what, out.res, out.err)
	case <-time.After(150 * time.Millisecond):
	}
}

// childRegistered reports whether the client routes id as a sub-agent.
func childRegistered(c *Client, id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kids.has(id)
}

// TestUnifiedInterjectFixtureReplay is the smoke's sleep turn with Ctrl+L
// mid-turn and a follow-up queued: the interject request has the shape the
// unified build took, the turn's id is never learned, the echo is rendered
// once, and the turn ends on its own prompt_complete (the id-unknown path)
// before grok's RPC reply. The follow-up, sent the moment the turn ended (13 µs
// later in the smoke's journal), is not ended by that late reply and ends on its
// own prompt_complete the same way. No foreign turn is seen and nothing is
// dropped.
func TestUnifiedInterjectFixtureReplay(t *testing.T) {
	p := newRawPipeDialect(t, DialectGrok)
	p.setSession("SESSION")
	foreign := make(chan ForeignTurn, 8)
	p.client.SetForeignTurnHandler(func(f ForeignTurn) { foreign <- f })
	interjections := make(chan InterjectionNotification, 4)
	p.client.SetInterjectionHandler(func(n InterjectionNotification) { interjections <- n })
	lines := queueFixtureLines(t, "unified-interject.jsonl")
	if len(lines) != 9 {
		t.Fatalf("unified-interject.jsonl has %d lines, want 9", len(lines))
	}

	done, req := startGrokPrompt(t, p, unifiedSleepPrompt)
	// The turn starts: the broadcast names it running, with no text to know
	// it by.
	p.writeLine(t, lines[0])
	p.roundTrip(t)
	if id := p.client.PromptID(); id != "" {
		t.Fatalf("learned %q from a broadcast with no runningText", id)
	}
	if p.client.ForeignTurnRunning() {
		t.Fatal("craze's own running turn was taken for a foreign one")
	}

	// Ctrl+L: the request carries exactly the keys the unified build took.
	errCh := make(chan error, 1)
	go func() { errCh <- p.client.Interject(t.Context(), unifiedInterjectText, "craze-1") }()
	ij := p.readWithin(t, 3*time.Second, "interject")
	if ij.Method != MethodGrokInterjectWrapped {
		t.Fatalf("interject method %q", ij.Method)
	}
	var params map[string]string
	if err := json.Unmarshal(ij.Params, &params); err != nil {
		t.Fatal(err)
	}
	if keys := slices.Sorted(maps.Keys(params)); !slices.Equal(keys, []string{"interjectionId", "sessionId", "text"}) {
		t.Fatalf("interject params keys %v", keys)
	}
	if params["sessionId"] != "SESSION" || params["text"] != unifiedInterjectText || params["interjectionId"] != "craze-1" {
		t.Fatalf("interject params %v", params)
	}
	answerInterject(t, p, ij.ID, InterjectStatusQueued)
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("interject: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("interject never returned")
	}

	// The echo, the drained queue and the turn's own turn_completed: the echo
	// is the interjection's user block, and none of them ends the turn.
	for _, l := range lines[1:4] {
		p.writeLine(t, l)
	}
	select {
	case n := <-interjections:
		if n.SessionID != "SESSION" || n.Text != unifiedInterjectText || n.InterjectionID != "craze-1" {
			t.Fatalf("interjection %+v", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no interjection echo")
	}
	p.roundTrip(t)
	notSettled(t, done, "the turn ended before its prompt_complete")
	if id := p.client.PromptID(); id != "" {
		t.Fatalf("learned %q during the turn", id)
	}

	// prompt_complete ends it, on the id-unknown path: grok's RPC reply has
	// not been written.
	p.writeLine(t, lines[4])
	if res := waitPrompt(t, done); res.StopReason != StopEndTurn {
		t.Fatalf("stop %q", res.StopReason)
	}

	// The queued follow-up goes out at once; the first turn's reply only
	// arrives behind it, and must not end it.
	done2, req2 := startGrokPrompt(t, p, unifiedQueuedPrompt)
	replyPrompt(t, p, req.ID, StopEndTurn)
	for _, l := range lines[5:8] {
		p.writeLine(t, l)
	}
	p.roundTrip(t)
	notSettled(t, done2, "the follow-up ended before its prompt_complete")
	if id := p.client.PromptID(); id != "" {
		t.Fatalf("the follow-up learned %q", id)
	}
	p.writeLine(t, lines[8])
	if res := waitPrompt(t, done2); res.StopReason != StopEndTurn {
		t.Fatalf("follow-up stop %q", res.StopReason)
	}
	replyPrompt(t, p, req2.ID, StopEndTurn)

	p.roundTrip(t)
	select {
	case f := <-foreign:
		t.Fatalf("a foreign turn on the unified wire: %+v", f)
	case n := <-interjections:
		t.Fatalf("the interjection was echoed twice: %+v", n)
	default:
	}
	if got := p.client.DroppedUpdates(); got != 0 {
		t.Fatalf("dropped %d, want 0", got)
	}
}

// TestUnifiedSubagentFixtureReplay is the smoke's sub-agent turn: with no
// attempt_id, role, capability_mode or eventId the sub-agent still gets its row
// lifecycle — spawned with its description, type and model, the child routed,
// then finished completed with its output and the child deregistered — and the
// child session's own queue/changed (parentSessionId) is dropped, counted once,
// leaving the parent's turn untouched: no id learned, no foreign turn, not
// settled. The turn then ends on its prompt_complete.
func TestUnifiedSubagentFixtureReplay(t *testing.T) {
	p := newRawPipeDialect(t, DialectGrok)
	p.setSession(fixtureParent)
	cap := &notifyCapture{}
	p.client.SetUpdateHandler(cap.addUpdate)
	p.client.SetSubagentHandler(cap.addSubagent)
	foreign := make(chan ForeignTurn, 4)
	p.client.SetForeignTurnHandler(func(f ForeignTurn) { foreign <- f })
	lines := fixtureLines(t, "unified.jsonl")
	if len(lines) != 7 || !strings.Contains(lines[2], `"parentSessionId"`) {
		t.Fatalf("unified.jsonl is not the 7-line capture with the child's queue/changed third: %d lines", len(lines))
	}

	done, _ := startGrokPrompt(t, p, unifiedSpawnPrompt)
	p.writeLine(t, lines[0])
	p.writeLine(t, lines[1])
	cap.waitFor(t, 0, 1)
	if !childRegistered(p.client, fixtureChild) {
		t.Fatal("the spawned child is not routed")
	}

	before := p.client.DroppedUpdates()
	p.writeLine(t, lines[2])
	p.roundTrip(t)
	if got := p.client.DroppedUpdates(); got != before+1 {
		t.Fatalf("the child's queue/changed: dropped %d, want %d", got, before+1)
	}
	if id := p.client.PromptID(); id != "" {
		t.Fatalf("the parent learned %q", id)
	}
	if p.client.ForeignTurnRunning() {
		t.Fatal("the child's queue/changed opened a foreign turn on the parent")
	}
	notSettled(t, done, "the child's queue/changed ended the parent's turn")

	p.writeLine(t, lines[3])
	cap.waitFor(t, 0, 2)
	if childRegistered(p.client, fixtureChild) {
		t.Fatal("the finished child is still routed")
	}

	for _, l := range lines[4:] {
		p.writeLine(t, l)
	}
	if res := waitPrompt(t, done); res.StopReason != StopEndTurn {
		t.Fatalf("stop %q", res.StopReason)
	}

	updates, subs := cap.snapshot()
	if len(subs) != 2 {
		t.Fatalf("lifecycle %+v, want spawned and finished", subs)
	}
	sp, fin := subs[0], subs[1]
	if sp.Kind != SubagentSpawned || sp.SessionID != fixtureParent || sp.SubagentID != fixtureChild ||
		sp.ChildSessionID != fixtureChild || sp.ParentSessionID != fixtureParent ||
		sp.SubagentType != "general-purpose" || sp.Description != "List cwd files one line" ||
		sp.Model != "composer-2.5-fast" || sp.Status != "" {
		t.Fatalf("spawned %+v", sp)
	}
	if fin.Kind != SubagentFinished || fin.SessionID != fixtureParent || fin.SubagentID != fixtureChild ||
		fin.ChildSessionID != fixtureChild || fin.Status != "completed" || fin.Error != "" ||
		fin.Output != ".git, greet.txt, notes.txt" || fin.ToolCalls != 2 || fin.Turns != 1 ||
		fin.DurationMs != 4825 || fin.TokensUsed != 0 || fin.WillWake {
		t.Fatalf("finished %+v", fin)
	}
	// The unified shape itself: what the older captures carried is absent.
	for _, n := range subs {
		if n.AttemptID != "" || n.Role != "" || n.CapabilityMode != "" {
			t.Fatalf("%s carries a field the unified wire has not: %+v", n.Kind, n)
		}
	}
	if len(updates) != 0 {
		t.Fatalf("updates %+v, want none", updates)
	}
	select {
	case f := <-foreign:
		t.Fatalf("a foreign turn: %+v", f)
	default:
	}
	if got := p.client.DroppedUpdates(); got != 1 {
		t.Fatalf("dropped %d, want 1 (the child's queue/changed)", got)
	}
}

// TestUnifiedChildQueueChangedLeavesTheParentsForeignTurn is where the child's
// queue/changed would do harm if it were read as the parent's: it names nothing
// running, which ends whatever turn the agent is running on its own, so it
// would end the parent's interject fallback early and let a craze prompt into
// it. The smoke's interjection merged, so no unified fallback was captured: its
// start here is the unified turn-start shape with grok's fallback id.
func TestUnifiedChildQueueChangedLeavesTheParentsForeignTurn(t *testing.T) {
	p := newRawPipeDialect(t, DialectGrok)
	p.setSession(fixtureParent)
	foreign := make(chan ForeignTurn, 4)
	p.client.SetForeignTurnHandler(func(f ForeignTurn) { foreign <- f })
	lines := fixtureLines(t, "unified.jsonl")
	if len(lines) != 7 || !strings.Contains(lines[2], `"parentSessionId"`) {
		t.Fatalf("unified.jsonl is not the 7-line capture with the child's queue/changed third: %d lines", len(lines))
	}

	p.send(t, nil, MethodGrokQueueChangedWrapped,
		`{"sessionId":"PARENT","entries":[],"runningPromptId":"interject-fallback-1","runningKind":"prompt"}`)
	select {
	case f := <-foreign:
		if !f.Running || f.ID != "interject-fallback-1" {
			t.Fatalf("start %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no foreign start")
	}
	// The fallback spawns the sub-agent, whose session then broadcasts its
	// own queue.
	p.writeLine(t, lines[1])
	p.writeLine(t, lines[2])
	p.roundTrip(t)
	if !p.client.ForeignTurnRunning() {
		t.Fatal("the child's queue/changed ended the parent's own turn")
	}
	select {
	case f := <-foreign:
		t.Fatalf("the child's queue/changed moved the parent's foreign turn: %+v", f)
	default:
	}
	if _, err := p.client.Prompt(t.Context(), "hi"); !errors.Is(err, ErrForeignTurn) {
		t.Fatalf("prompt during the parent's foreign turn: %v", err)
	}

	// turn_completed, the fallback's only ending, still ends it.
	p.send(t, nil, MethodGrokSessionNotificationWrapped,
		`{"sessionId":"PARENT","update":{"sessionUpdate":"turn_completed","prompt_id":"interject-fallback-1","stop_reason":"end_turn"}}`)
	select {
	case f := <-foreign:
		if f.Running || f.ID != "interject-fallback-1" {
			t.Fatalf("end %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no foreign end")
	}
}
