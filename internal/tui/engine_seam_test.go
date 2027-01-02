package tui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/backend"
	"github.com/charliek/craze/internal/engine"
	"github.com/charliek/craze/internal/host"
	"github.com/charliek/craze/internal/sessions"
)

// The seam between the model and the engine it drives its session through (plan
// 021 §3.1, §3.4): who owns the engine and closes it, and the echo rule — which
// EventTurn{started} the model skips and which it draws.

// stubOf is the one way a test reaches the *Stub a model's engine wraps: the
// model itself keeps no session of its own (plan 024 §3.9 SF-03) — the engine's
// Session(), reached through the model's backend (engineOf), is the only session
// left to ask for, and it fails the test rather than the caller's next line when
// there is no engine, or the engine wraps something other than a Stub.
func stubOf(t *testing.T, m Model) *Stub {
	t.Helper()
	if m.eng == nil {
		t.Fatal("the model has no engine")
	}
	eng := engineOf(t, m)
	stub, ok := stubBehind(eng.Session())
	if !ok {
		t.Fatalf("the engine wraps %T, want *Stub", eng.Session())
	}
	return stub
}

// stubBehind is the Stub sess is, directly or as one of its opt-in wrappers
// (RefreshingStub, AsidingStub, RefreshingAsidingStub), which keep the
// optional interfaces the engine looks for.
func stubBehind(sess agent.Session) (*Stub, bool) {
	switch s := sess.(type) {
	case *Stub:
		return s, true
	case RefreshingStub:
		return s.Stub, s.Stub != nil
	case AsidingStub:
		return s.Stub, s.Stub != nil
	case RefreshingAsidingStub:
		return s.Stub, s.Stub != nil
	}
	return nil, false
}

// closeCounter is a session that counts the Closes it was given, so a test can say
// that closing the engine closed the session, and exactly once from each caller.
type closeCounter struct {
	*Stub
	closes atomic.Int32
}

func newCloseCounter() *closeCounter { return &closeCounter{Stub: NewStub()} }

func (s *closeCounter) Close() error {
	s.closes.Add(1)
	return s.Stub.Close()
}

// ------------------------------------------------------------------ ownership

// TestClosingTheOwnerClosesTheEngineAndTheSession is A18's first clause. The owner
// every copy of the model shares holds the ENGINE, so the exit tail closes that —
// which stops the driver and then closes the session. Closing only the session
// would leave the engine's goroutine running and whatever its outbox still held
// unpublished.
func TestClosingTheOwnerClosesTheEngineAndTheSession(t *testing.T) {
	isolateSkillsHome(t)
	sess := newCloseCounter()
	m := New(Config{Session: sess, Theme: "tokyo-night", Workspace: t.TempDir(), Yolo: true})
	if m.owner.current() == nil {
		t.Fatal("the owner holds no engine")
	}
	if m.owner.current() != m.eng {
		t.Fatal("the owner and the model name different engines")
	}
	if engineOf(t, m).Session() != agent.Session(sess) {
		t.Fatalf("the engine wraps %T, want the session it was given", engineOf(t, m).Session())
	}

	eng := m.owner.current()
	if err := eng.Close(); err != nil {
		t.Fatalf("closing the owner's engine: %v", err)
	}
	if got := sess.closes.Load(); got != 1 {
		t.Fatalf("the session was closed %d times, want once", got)
	}
	// Close joined the engine's goroutines before it returned, and the engine
	// admits nothing afterwards: there is no driver left to admit it to.
	if _, err := eng.Submit(context.Background(), engine.Command{}, "after the close", engine.SubmitQueue, ""); err == nil {
		t.Fatal("a closed engine accepted a prompt")
	}
	// Idempotent, as the exit tail relies on: requestQuit closes it and finishRun
	// closes the owner's again.
	if err := eng.Close(); err != nil {
		t.Fatalf("the second close: %v", err)
	}
	if got := sess.closes.Load(); got != 1 {
		t.Fatalf("the second close reached the session: %d closes", got)
	}
}

// TestSwappingTheSessionClosesTheOldEngine is A18's second clause for both dialogs:
// the provider picker and the resume picker each close the engine they are
// replacing, not just its session, so nothing of the old one is left running. The
// proof is the old engine itself: its Close returned — which joins its driver — and
// its session is closed, so no goroutine of its own can still be reading state that
// no longer exists.
func TestSwappingTheSessionClosesTheOldEngine(t *testing.T) {
	for _, tc := range []struct {
		name string
		swap func(t *testing.T, m Model, built func(agent.Provider) agent.Session) Model
	}{
		{
			name: "provider picker",
			swap: func(t *testing.T, m Model, built func(agent.Provider) agent.Session) Model {
				t.Helper()
				tm, _ := m.confirmProvider(agent.GrokProvider(), true)
				return tm.(Model)
			},
		},
		{
			name: "resume picker",
			swap: func(t *testing.T, m Model, built func(agent.Provider) agent.Session) Model {
				t.Helper()
				tm, _ := m.confirmResume(resumeRow("s-1", "grok", "yesterday", time.Hour))
				return tm.(Model)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateSkillsHome(t)
			first := newCloseCounter()
			second := newCloseCounter()
			build := func(agent.Provider) agent.Session { return second }
			m := New(Config{
				Session:     first,
				Theme:       "tokyo-night",
				Workspace:   t.TempDir(),
				Yolo:        true,
				Provider:    agent.GrokProvider(),
				NewSession:  build,
				LoadSession: func(agent.Provider, sessions.Row) agent.Session { return second },
			})
			old := m.eng
			if old == nil {
				t.Fatal("setup: no engine to replace")
			}

			m = tc.swap(t, m, build)
			t.Cleanup(func() { _ = m.eng.Close() })

			if m.eng == old {
				t.Fatal("the swap kept the old engine")
			}
			if m.owner.current() != m.eng {
				t.Fatal("the owner was not moved to the new engine")
			}
			if got := first.closes.Load(); got != 1 {
				t.Fatalf("the old session was closed %d times, want once", got)
			}
			// The old engine is closed, which is what says its driver was joined.
			if _, err := old.Submit(context.Background(), engine.Command{}, "after the swap", engine.SubmitQueue, ""); err == nil {
				t.Fatal("the old engine still admits prompts")
			}
			if got := second.closes.Load(); got != 0 {
				t.Fatalf("the new session was closed %d times before anything asked", got)
			}
		})
	}
}

// TestASecondEngineOnOneSessionIsRefused is A18's last clause, and the reason no
// path may wrap twice: the engine installs the log's single observer, so a second
// one on the same session would be a second driver — two of them deciding what runs
// next. The model handles the refusal as a start failure rather than panicking.
func TestASecondEngineOnOneSessionIsRefused(t *testing.T) {
	isolateSkillsHome(t)
	sess := NewStub()
	t.Cleanup(func() { _ = sess.Close() })
	first, err := engine.New(sess, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if _, err := engine.New(sess, engine.Options{}); err == nil {
		t.Fatal("a second engine on one session was accepted")
	}

	// And through the model: the failure rides out as the start failure it is.
	m := New(Config{Session: sess, Theme: "tokyo-night", Workspace: t.TempDir(), Yolo: true})
	if m.eng != nil || m.engErr == nil {
		t.Fatalf("the model wrapped an already-wrapped session: eng=%v err=%v", m.eng != nil, m.engErr)
	}
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = tm.(Model)
	msg := runCmd(m.startCmd())
	em, ok := msg.(errMsg)
	if !ok {
		t.Fatalf("startCmd answered %T, want the start failure", msg)
	}
	m = deliver(t, m, em)
	if m.status != statusError || m.startErr == nil {
		t.Fatalf("status %s startErr %v, want the error state", m.status, m.startErr)
	}
}

// TestAStaleStartMessageLeavesTheNewEnginesGateShut is the hole naming the engine
// on the start messages closes. A start command outlives the model copy that made
// it: a picker's choice closes one engine and builds another in the same Update,
// and the old command then reports into a model that holds the new one. Neither of
// its two answers may speak for that engine — a startedMsg would open a gate whose
// own Start has not returned, and an errMsg would fail a session that is starting
// perfectly well.
//
// It is not reachable from internal/cli today, and the test says why by building
// the shape that is: a Config with both a Session and a NewSession leaves the
// picker up over an engine that has been started, where internal/cli only ever
// fills Session when the provider is locked and no picker shows (cli/tui.go's
// `cfg.Session == nil && cfg.Resume == nil && resolved.Locked`) and Init returns no
// command at all while picking. One field away from reachable is close enough to
// guard, and to pin.
func TestAStaleStartMessageLeavesTheNewEnginesGateShut(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stale func(eng backend.Backend) tea.Msg
	}{
		{"a stale startedMsg", func(eng backend.Backend) tea.Msg { return startedMsg{eng: eng} }},
		{"a stale errMsg", func(eng backend.Backend) tea.Msg {
			return errMsg{err: errors.New("the old session never came up"), eng: eng}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateSkillsHome(t)
			second := NewStub()
			m := New(Config{
				Session:    NewStub(),
				Theme:      "tokyo-night",
				Workspace:  t.TempDir(),
				Yolo:       true,
				Provider:   agent.GrokProvider(),
				NewSession: func(agent.Provider) agent.Session { return second },
			})
			old := m.eng
			if old == nil {
				t.Fatal("setup: no engine to leave behind")
			}
			tm, _ := m.confirmProvider(agent.GrokProvider(), true)
			m = tm.(Model)
			t.Cleanup(func() { _ = m.eng.Close() })
			if m.eng == old {
				t.Fatal("setup: the swap kept the old engine")
			}

			m = deliver(t, m, tc.stale(old))
			if m.started {
				t.Fatal("a message about the engine that went made the model started")
			}
			if m.status == statusError || m.startErr != nil {
				t.Fatalf("a stale message failed the new session: status %s startErr %v", m.status, m.startErr)
			}
			if got := engineOf(t, m).State().Activity; got != engine.ActivityStarting {
				t.Fatalf("the new engine's activity is %q, want it still starting", got)
			}
			if _, err := m.eng.Submit(context.Background(), engine.Command{}, "too early", engine.SubmitQueue, ""); !errors.Is(err, engine.ErrNotAccepting) {
				t.Fatalf("the new engine's gate opened: Submit = %v", err)
			}

			// The control: the message for the engine the model does hold opens it.
			m = deliver(t, m, startedMsg{eng: m.eng})
			if !m.started {
				t.Fatal("the current engine's own startedMsg was ignored too")
			}
			if got := engineOf(t, m).State().Activity; got != engine.ActivityIdle {
				t.Fatalf("the new engine's activity is %q, want idle", got)
			}
		})
	}
}

// ----------------------------------------------------- endings and their turn

// endedEvent is one EventTurn{ended}, built by hand. Hand-built is right for the
// cases below: their subject is the model's reducer — which turn an ending settles
// — and the engine cannot be made to publish an ending for a turn that is not its
// current one, because it only ever ends the turn it is running.
func endedEvent(turn string, fill func(*agent.TurnInfo)) tea.Msg {
	t := &agent.TurnInfo{ID: turn, Phase: agent.TurnEnded}
	fill(t)
	return eventMsg{ev: agent.Event{Type: agent.EventTurn, Turn: t}}
}

// twoTurnsDeep is a model on its second turn, with the first turn's id: the state
// every stale-ending case below starts from. The second turn is held, so "still
// working on turn two" is a state and not a moment.
func twoTurnsDeep(t *testing.T) (Model, *scriptedSession, *recHost, string) {
	t.Helper()
	m, sess, rec := startedScriptedHostModel(t)
	first, second := scriptHeld(), scriptHeld()
	m = startScripted(t, m, sess, "one", first)
	stale := m.turnID
	if stale == "" {
		t.Fatal("setup: the model is not displaying a turn")
	}
	first.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)

	sess.Script(second)
	m = pumpEnter(t, m, "two")
	if m.status != statusWorking {
		t.Fatalf("setup: the second turn did not start: %s", m.status)
	}
	if m.turnID == stale {
		t.Fatalf("setup: both turns have the id %q", stale)
	}
	awaitBarrier(t, second.opened, "the second turn opening")
	// From here on, what a host hears is this test's subject.
	rec.statuses = nil
	return m, sess, rec, stale
}

// TestAStaleEndingSettlesNothing is the race an engine event's trailing makes
// reachable: a turn's ending arrives after the model has started another one. It
// is reachable for real — a turn that fails puts the model in its error state from
// the session's own EventError, and a direct Submit is admitted from an error
// state, so Enter in that window starts the next turn with the old ending still in
// the outbox (TestALateEndingDoesNotErrorTheTurnThatFollowedIt drives exactly
// that). Nothing it carries may settle the turn on screen: no error and no idle
// under work in flight, m.err untouched, the confirm still up, and not one status
// published to the host.
//
// What it does still write is the rows it owes its own turn, because the
// transcript is a record and a late fact is still a fact — which is also what the
// baseline did, drawing both unconditionally from a promptDoneMsg that carried no
// turn at all.
func TestAStaleEndingSettlesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		fill func(*agent.TurnInfo)
		// notes and rows are what the ending owes its own turn, however late.
		notes, rows int
	}{
		{"a turn that failed", func(t *agent.TurnInfo) {
			t.Err, t.ErrClass = "boom", agent.EventErrOther
		}, 0, 0},
		{"a clean ending with no successor", func(t *agent.TurnInfo) {
			t.StopReason = "end_turn"
		}, 0, 0},
		{"a cancelled ending", func(t *agent.TurnInfo) {
			t.Synthetic, t.StopReason = true, stopCancelled
		}, 1, 0},
		{"a refused prompt", func(t *agent.TurnInfo) {
			t.Synthetic, t.Err, t.ErrClass = true, "agent: a prompt is already in flight", agent.EventErrPromptInFlight
		}, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sess, rec, stale := twoTurnsDeep(t)
			m = sendNowOn(t, m, sess.Stub)
			// A confirm is up, so "the turn ended first" has something to clear
			// if it wrongly settles.
			m.input.SetValue("PINEAPPLE")
			m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
			if m.confirm == nil {
				t.Fatalf("setup: no confirm:\n%s", plainView(m))
			}
			notes, rows := len(texts(m, entryNote)), len(texts(m, entryError))

			m = deliver(t, m, endedEvent(stale, tc.fill))

			if m.status != statusWorking {
				t.Fatalf("a stale ending settled the turn on screen: status %s", m.status)
			}
			if m.err != "" {
				t.Fatalf("a stale ending set m.err to %q", m.err)
			}
			if m.confirm == nil {
				t.Fatal("a stale ending answered the confirm the running turn owns")
			}
			if m.cancelled {
				t.Fatal("a stale ending said the turn on screen was cancelled")
			}
			assertStatuses(t, rec)
			// And the record: exactly the rows that ending owes its own turn.
			if got := len(texts(m, entryNote)) - notes; got != tc.notes {
				t.Fatalf("the ending wrote %d notes, want %d: %q", got, tc.notes, texts(m, entryNote))
			}
			if got := len(texts(m, entryError)) - rows; got != tc.rows {
				t.Fatalf("the ending wrote %d error rows, want %d: %q", got, tc.rows, texts(m, entryError))
			}
		})
	}
}

// TestTheCurrentTurnsEndingStillSettles is the other half, and what stops the
// check above from being a way to settle nothing at all: the ending of the turn the
// model IS displaying does everything it always did, and the host hears it.
func TestTheCurrentTurnsEndingStillSettles(t *testing.T) {
	t.Run("a clean ending idles it", func(t *testing.T) {
		m, _, rec, _ := twoTurnsDeep(t)
		m = deliver(t, m, endedEvent(m.turnID, func(t *agent.TurnInfo) { t.StopReason = "end_turn" }))
		if m.status != statusIdle {
			t.Fatalf("status %s, want idle", m.status)
		}
		assertStatuses(t, rec, idleStatus(host.DetailStop))
	})

	t.Run("a cancelled ending idles it and says so", func(t *testing.T) {
		m, _, rec, _ := twoTurnsDeep(t)
		m = deliver(t, m, endedEvent(m.turnID, func(t *agent.TurnInfo) {
			t.Synthetic, t.StopReason = true, stopCancelled
		}))
		if m.status != statusIdle || !m.cancelled {
			t.Fatalf("status %s cancelled %v, want an idle that followed a cancel", m.status, m.cancelled)
		}
		assertStatuses(t, rec, idleStatus(host.DetailCancelled))
	})

	// The engine's Close authors an ending for the turn that was running, so the
	// stream stays a complete record (r31 finding 5). It is synthetic and it did
	// not fail, which until now meant exactly one thing to the model — a cancel —
	// and the model reads the stop reason rather than draw "cancelled" under the
	// last thing on the screen for a session that simply went away. It reaches
	// Update at all only because requestQuit closes the engine on a command's
	// goroutine while the reader is still pumping.
	t.Run("the ending a close authors idles it without calling it a cancel", func(t *testing.T) {
		m, _, rec, _ := twoTurnsDeep(t)
		notes := len(texts(m, entryNote))
		m = deliver(t, m, endedEvent(m.turnID, func(t *agent.TurnInfo) {
			t.Synthetic, t.StopReason = true, "closing"
		}))
		if m.status != statusIdle || m.cancelled {
			t.Fatalf("status %s cancelled %v, want an idle that did not follow a cancel", m.status, m.cancelled)
		}
		if got := len(texts(m, entryNote)) - notes; got != 0 {
			t.Fatalf("the close's ending wrote %d notes: %q", got, texts(m, entryNote))
		}
		assertStatuses(t, rec, idleStatus(host.DetailStop))
	})

	t.Run("a failed ending errors it", func(t *testing.T) {
		m, _, rec, _ := twoTurnsDeep(t)
		m = deliver(t, m, endedEvent(m.turnID, func(t *agent.TurnInfo) {
			t.Err, t.ErrClass = "boom", agent.EventErrOther
		}))
		if m.status != statusError || m.err != "boom" {
			t.Fatalf("status %s err %q, want the error state", m.status, m.err)
		}
		if m.confirm != nil {
			t.Fatal("a failed turn takes the confirm with it")
		}
		assertStatuses(t, rec, hostStatus(host.Failed, host.DetailError, "boom"))
	})

	t.Run("an ending with a successor keeps it working", func(t *testing.T) {
		m, _, rec, _ := twoTurnsDeep(t)
		m = deliver(t, m, endedEvent(m.turnID, func(t *agent.TurnInfo) {
			t.StopReason, t.Next, t.Pending = stopCancelled, "turn-99", 0
		}))
		if m.status != statusWorking {
			t.Fatalf("status %s: an ending with a successor never idles (A7)", m.status)
		}
		assertStatuses(t, rec)
	})
}

// TestALateEndingDoesNotErrorTheTurnThatFollowedIt is the same hole driven through
// the engine rather than fed to the reducer, which is possible for exactly one of
// the shapes: a turn that FAILS reaches the model as the session's own EventError
// before the engine has settled it, and a direct Submit is admitted from an error
// state — so the next turn can be started, synchronously, with the failed turn's
// ending still queued behind it.
//
// The pump is what makes it deterministic: pumpEnter calls Update with the key and
// drains nothing, so the ending that is already waiting in the queue is applied
// only by the pumpUntil after it. The clean-ending shape has no such window — a
// clean turn's settlement is the only thing that could make the model idle, and
// until it is applied Enter queues rather than sends — so that half is
// TestAStaleEndingSettlesNothing's.
func TestALateEndingDoesNotErrorTheTurnThatFollowedIt(t *testing.T) {
	m, sess := scriptedModel(t)
	failing, second := scriptFailed(errors.New("boom")).held(), scriptHeld()
	m = startScripted(t, m, sess, "one", failing)
	sess.Script(second)
	settled := pumpAwaitEvent(t, m, turnEnded(m.turnID))

	failing.Release()
	// Stops on the EventError, which is published before the continuation
	// returns: the engine cannot have settled the turn yet, and its ending is
	// therefore still to come.
	m = pumpUntil(t, m, allOf(isErrored, errorRows(1)))
	stale := m.turnID

	// Enter from the error state, before the ending is applied: the engine has
	// settled — the reader has its ending, which is what freed the prompt slot —
	// but the model has not heard, so this is precisely the window.
	awaitBarrier(t, settled, "the engine settling the failed turn")
	m = pumpEnter(t, m, "two")
	if m.status != statusWorking {
		t.Fatalf("the second turn did not start from the error state: %s", m.status)
	}
	if m.turnID == stale {
		t.Fatalf("both turns have the id %q", stale)
	}
	awaitBarrier(t, second.opened, "the second turn opening")

	// Now the late ending lands, along with everything else the settlement made.
	// pumpDrained and not pumpSettled: turn two is deliberately held open, so the
	// chain is not over and the claim is only that everything in flight has been
	// applied.
	m = pumpDrained(t, m)
	if m.status != statusWorking {
		t.Fatalf("the failed turn's late ending errored the turn after it: status %s err %q", m.status, m.err)
	}
	if m.err != "" {
		t.Fatalf("m.err is %q under a running turn", m.err)
	}
	if got := len(texts(m, entryError)); got != 1 {
		t.Fatalf("one failure, one error row, got %d: %q", got, texts(m, entryError))
	}
	// And the turn that is running ends normally.
	second.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)
	if m.err != "" {
		t.Fatalf("m.err %q after a clean second turn", m.err)
	}
	assertPrompts(t, sess, "one", "two")
}

// --------------------------------------------- the successor the model must wait for

// finishedInTheEngine is the window every case below stands in: the engine has
// finished the turn on screen and published its ending, and the model has applied
// none of it — it is still working on that turn, with its whole stream still in the
// pump's queue. It is the window an engine event's trailing opens, and the one the
// model's own view cannot see.
//
// It answers with the model, the session, the host recorder, and the script of the
// turn that comes next.
func finishedInTheEngine(t *testing.T) (Model, *scriptedSession, *recHost, *scriptedTurn) {
	t.Helper()
	m, sess, rec := startedScriptedHostModel(t)
	a, b := scriptHeld(), scriptHeld()
	m = startScripted(t, m, sess, "A", a)
	sess.Script(b)
	// Armed before A is released: the barrier is the reader taking A's ending off
	// the stream, which happens only once the engine has settled A.
	ended := pumpAwaitEvent(t, m, turnEnded(m.turnID))
	a.Release()
	awaitBarrier(t, ended, "the engine settling A")
	// Nothing has been applied: the model is still showing A.
	if m.status != statusWorking {
		t.Fatalf("setup: the model should still be displaying A as working: %s", m.status)
	}
	if got := texts(m, entryUser); len(got) != 1 || got[0] != "A" {
		t.Fatalf("setup: user entries %q", got)
	}
	return m, sess, rec, b
}

// TestASuccessorStartedBehindTheDisplayedTurnIsNotAppliedEarly is the review's
// findings 1 and 2, which are one defect: a turn Submit starts while the model is
// still displaying another one as working must not be applied in that Update.
// Applying it drew its row ahead of everything the turn before it still owed, and
// then drew that turn's row a second time when its own started arrived — and left
// the model idle with `ownTurn` naming the wrong turn, so the running turn's ending
// could settle nothing at all.
//
// Both ways in are covered, because the fix is one rule for both: a send-now
// confirmed in the window (the engine is idle, so Submit starts at once instead of
// arming), and plain Enter — which used to call Queue from here, on an engine that
// had already gone idle, so nothing started it and nothing ever would.
func TestASuccessorStartedBehindTheDisplayedTurnIsNotAppliedEarly(t *testing.T) {
	for _, tc := range []struct {
		name string
		// start submits B in the window, however the user got there.
		start func(t *testing.T, m Model) Model
	}{
		{
			name: "a confirmed send-now",
			start: func(t *testing.T, m Model) Model {
				t.Helper()
				m.input.SetValue("B")
				m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
				if m.confirm == nil {
					t.Fatalf("send now asks first:\n%s", plainView(m))
				}
				return pumpKey(t, m, enter())
			},
		},
		{
			name: "plain Enter",
			start: func(t *testing.T, m Model) Model {
				t.Helper()
				return pumpEnter(t, m, "B")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sess, rec, b := finishedInTheEngine(t)
			m = sendNowOn(t, m, sess.Stub)

			m = tc.start(t, m)
			// In this Update: B was accepted — the draft has gone — and nothing
			// about it is on screen. The model is still A's.
			if m.input.Value() != "" {
				t.Fatalf("the accepted text left the composer: %q", m.input.Value())
			}
			if got := texts(m, entryUser); len(got) != 1 {
				t.Fatalf("B's row was drawn ahead of A's events: %q", got)
			}
			if m.status != statusWorking {
				t.Fatalf("status %s, want the displayed turn still working", m.status)
			}
			// And it really started, rather than being queued where nothing would
			// ever drain it: the engine was idle, so Submit's queue mode started it.
			if !queueEmpty(m) {
				t.Fatalf("B was left in the band, where nothing will drain it: %q", queueTexts(m))
			}
			awaitBarrier(t, b.opened, "B's turn opening")

			// Now everything is delivered, in order. A's row is not drawn twice,
			// B's is drawn once, and the model never leaves working.
			m = pumpUntil(t, m, turnsDrawn(2))
			if got := texts(m, entryUser); got[0] != "A" || got[1] != "B" {
				t.Fatalf("user entries %q, want one each in order", got)
			}
			if m.status != statusWorking {
				t.Fatalf("status %s while B runs", m.status)
			}
			b.Release()
			m = pumpUntil(t, m, isIdle)
			m = pumpSettled(t, m)
			if got := texts(m, entryUser); len(got) != 2 {
				t.Fatalf("one row per turn: %q", got)
			}
			// The host heard one Working across both turns and one Idle at the end:
			// never an idle with work in flight.
			assertStatuses(t, rec, workingStatus(), idleStatus(host.DetailStop))
			assertPrompts(t, sess, "A", "B")

			// The control, and the ordinary case frame captures depend on: from an
			// idle model, Enter draws its row in its own Update.
			m = pumpEnter(t, m, "C")
			if got := texts(m, entryUser); len(got) != 3 || got[2] != "C" {
				t.Fatalf("an idle Enter draws its row in its own Update: %q", got)
			}
			if m.status != statusWorking {
				t.Fatalf("an idle Enter goes working in its own Update: %s", m.status)
			}
		})
	}
}

// ---------------------------------------------------- one owner per failed cancel

// TestAnEnginesFailedCancelIsReportedWithNoArmLeft is the review's finding 4(a).
// The cancel an arm asks for is the engine's own, so nobody is waiting on its
// error; if the client takes the send back before that cancel comes back, there is
// no send-now section left for the failure to ride on — and the failure still
// happened, and the turn it did not stop is still running. The engine reports it as
// a delta with no section at all, and the model draws the row it has always drawn.
func TestAnEnginesFailedCancelIsReportedWithNoArmLeft(t *testing.T) {
	m, sess := sendNowScriptedModel(t)
	held := scriptHeld()
	m = startScripted(t, m, sess, "go", held)
	m.input.SetValue("PINEAPPLE")
	m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	release := sess.HoldNextCancel()
	sess.FailNextCancel(errors.New("nope"))
	m = pumpKey(t, m, enter())
	awaitBarrier(t, sess.Cancels(), "the arm's cancel reaching the session")
	if !sendNowArmed(m) {
		t.Fatalf("setup: nothing armed:\n%s", plainView(m))
	}

	// Esc takes the send back while its cancel is still on its way.
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if sendNowArmed(m) {
		t.Fatal("Esc did not take the send back")
	}
	release()

	m = pumpUntil(t, m, errorRows(1))
	if got := texts(m, entryError); got[0] != "nope" {
		t.Fatalf("error rows %q, want the cancel's own failure", got)
	}
	// The turn the cancel failed to stop is still running, which is the other half
	// of why the failure had to be reported at all.
	if m.status != statusWorking {
		t.Fatalf("status %s: a cancel that reached nothing leaves the turn running", m.status)
	}
	held.Release()
	m = pumpUntil(t, m, isIdle)
	_ = pumpSettled(t, m)
}

// TestAFailedClientCancelDrawsItsRowExactlyOnce is finding 4(b), the other side,
// and the order the whole arrangement exists for. A cancel the model asked for
// fails while it disarms a send: the failure rides on that disarm, so the note and
// the row arrive on ONE event and in the order the message this replaced wrote them
// — what was lost, then why. The cancel's own error still comes back to the
// command, and the command draws nothing for it, because CancelResult.Reported says
// it has been published; drawing it there too would put the two in whichever order
// bubbletea delivered them, with the row sometimes first and no note at all.
func TestAFailedClientCancelDrawsItsRowExactlyOnce(t *testing.T) {
	m, sess := sendNowScriptedModel(t)
	held := scriptHeld()
	m = startScripted(t, m, sess, "go", held)
	// Esc's own cancel, held on arrival and armed to fail.
	release := sess.HoldNextCancel()
	sess.FailNextCancel(errors.New("nope"))
	m = pumpEsc(t, m)
	awaitBarrier(t, sess.Cancels(), "Esc's cancel reaching the session")

	// A send-now armed against the same turn, so the failed cancel has a send to
	// disarm as well as a caller to answer.
	m.input.SetValue("PINEAPPLE")
	m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m = pumpKey(t, m, enter())
	if !sendNowArmed(m) {
		t.Fatalf("setup: nothing armed:\n%s", plainView(m))
	}

	release()
	// One Update carries both, so the first sight of the row is a sight of the
	// note: the note cannot arrive after the row, and there is no window in which
	// the row stands alone. With the failure returned to the command as well, the
	// row could be drawn a whole Update before the note.
	m = pumpUntil(t, m, errorRows(1))
	if !strings.Contains(plainView(m), "cancel failed") {
		t.Fatalf("the row was drawn before its note:\n%s", plainView(m))
	}
	if sendNowArmed(m) {
		t.Fatal("the failed cancel left the send armed")
	}
	if m.input.Value() != "PINEAPPLE" {
		t.Fatalf("the send's text stays where it was: %q", m.input.Value())
	}
	held.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)
	if got := texts(m, entryError); len(got) != 1 || got[0] != "nope" {
		t.Fatalf("one failed cancel, one error row: %q", got)
	}
}

// TestEveryFailedCancelDrawsExactlyOneRow walks the combinations the two tests
// above are the interesting corners of: whose cancel it was, and whether an arm was
// there to disarm. Exactly one error row, every time, and never two.
func TestEveryFailedCancelDrawsExactlyOneRow(t *testing.T) {
	for _, tc := range []struct {
		name string
		// arrange runs with the turn open and the next cancel held and failing; it
		// arranges the arm (or does not) and answers the release.
		arrange func(t *testing.T, m Model, sess *scriptedSession) (Model, func())
	}{
		{
			name: "a client's cancel with no arm at all",
			arrange: func(t *testing.T, m Model, sess *scriptedSession) (Model, func()) {
				t.Helper()
				release := sess.HoldNextCancel()
				sess.FailNextCancel(errors.New("nope"))
				return pumpEsc(t, m), release
			},
		},
		{
			name: "a client's cancel with an arm to disarm",
			arrange: func(t *testing.T, m Model, sess *scriptedSession) (Model, func()) {
				t.Helper()
				release := sess.HoldNextCancel()
				sess.FailNextCancel(errors.New("nope"))
				m = pumpEsc(t, m)
				awaitBarrier(t, sess.Cancels(), "the client's cancel reaching the session")
				m.input.SetValue("PINEAPPLE")
				m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
				return pumpKey(t, m, enter()), release
			},
		},
		{
			name: "the engine's own cancel with its arm still standing",
			arrange: func(t *testing.T, m Model, sess *scriptedSession) (Model, func()) {
				t.Helper()
				m.input.SetValue("PINEAPPLE")
				m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
				release := sess.HoldNextCancel()
				sess.FailNextCancel(errors.New("nope"))
				return pumpKey(t, m, enter()), release
			},
		},
		{
			name: "the engine's own cancel with the arm taken back first",
			arrange: func(t *testing.T, m Model, sess *scriptedSession) (Model, func()) {
				t.Helper()
				m.input.SetValue("PINEAPPLE")
				m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
				release := sess.HoldNextCancel()
				sess.FailNextCancel(errors.New("nope"))
				m = pumpKey(t, m, enter())
				awaitBarrier(t, sess.Cancels(), "the arm's cancel reaching the session")
				return pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyEsc}), release
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sess := sendNowScriptedModel(t)
			held := scriptHeld()
			m = startScripted(t, m, sess, "go", held)
			m, release := tc.arrange(t, m, sess)
			release()

			m = pumpUntil(t, m, errorRows(1))
			m = pumpDrained(t, m)
			if got := texts(m, entryError); len(got) != 1 || got[0] != "nope" {
				t.Fatalf("one failed cancel, want one error row: %q", got)
			}
			if sendNowArmed(m) {
				t.Fatal("a failed cancel left a send armed")
			}
			held.Release()
			m = pumpUntil(t, m, isIdle)
			m = pumpSettled(t, m)
			if got := texts(m, entryError); len(got) != 1 {
				t.Fatalf("a second row arrived once the turn ended: %q", got)
			}
		})
	}
}

// TestALateSendNowStartedDoesNotTakeANewerDraft is the review's finding 1. A
// send-now armed from the composer is identified by the command that armed it, not
// by a flag, because two of them can be in flight as far as the model is concerned:
// the first fires and its started is still undelivered when the second is armed from
// a newer draft. A flag would be consumed by that late event — which keeps the newer
// draft, because the texts differ — and the newer send would then fire with nothing
// left to say the composer was its, leaving the text to be sent a second time.
//
// The other-client variant is the same schedule with somebody else's arm, and it is
// covered by the same match: a cause this model never issued is not this model's
// composer's business.
func TestALateSendNowStartedDoesNotTakeANewerDraft(t *testing.T) {
	m, sess, _, first := finishedInTheEngine(t)
	m = sendNowOn(t, m, sess.Stub)
	second := sess.Script(scriptHeld())

	// B is confirmed as a send-now in the window where the engine is already idle,
	// so it starts at once: the pending successor, with its started still to come.
	m.input.SetValue("B")
	m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m = pumpKey(t, m, enter())
	if m.input.Value() != "" {
		t.Fatalf("setup: B was accepted, so the draft went: %q", m.input.Value())
	}
	awaitBarrier(t, first.opened, "B's turn opening")

	// C, armed against B while B's own started is still undelivered. It is a real
	// arm — B is running — so the model holds a second draft-arm marker. The cancel
	// that arm asks for is held, which is what keeps B running while the schedule
	// is set up: released, it would end B and fire C at once.
	m.input.SetValue("C")
	m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if m.confirm == nil {
		t.Fatalf("setup: no confirm for C:\n%s", plainView(m))
	}
	release := sess.HoldNextCancel()
	m = pumpKey(t, m, enter())
	awaitBarrier(t, sess.Cancels(), "C's arm asking for its cancel")
	if !sendNowArmed(m) {
		t.Fatalf("setup: C was not armed:\n%s", plainView(m))
	}
	if m.input.Value() != "C" {
		t.Fatalf("setup: arming takes nothing from the composer: %q", m.input.Value())
	}

	// Now B's late started is delivered. It draws B and leaves C alone — the texts
	// differ — and it must not consume C's marker either.
	m = pumpUntil(t, m, turnsDrawn(2))
	if got := texts(m, entryUser); got[1] != "B" {
		t.Fatalf("user entries %q", got)
	}
	if m.input.Value() != "C" {
		t.Fatalf("B's started took C's draft: %q", m.input.Value())
	}

	// C fires when B settles, and takes its own draft with it: the composer is
	// empty, so there is nothing left to send twice.
	release()
	awaitBarrier(t, second.opened, "C's turn opening")
	m = pumpUntil(t, m, turnsDrawn(3))
	if got := texts(m, entryUser); got[2] != "C" {
		t.Fatalf("user entries %q", got)
	}
	if m.input.Value() != "" {
		t.Fatalf("C fired and left its own draft in the composer: %q", m.input.Value())
	}
	second.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)
	assertPrompts(t, sess, "A", "B", "C")
}

// TestAnotherClientsSendNowLeavesThisComposerAlone is the same rule from the other
// side, and the one text equality alone can never get right: a send-now this model
// did not arm fires with exactly the text this model is holding as a draft, and the
// draft stays. Only the command that armed it says whose composer a send came from.
func TestAnotherClientsSendNowLeavesThisComposerAlone(t *testing.T) {
	m, sess := scriptedModel(t)
	first, sent := scriptHeld(), scriptHeld()
	m = startScripted(t, m, sess, "go", first)
	sess.Script(sent)
	// A second client on the same engine, arming a send-now of its own — which the
	// model's composer happens to be holding the text of.
	other := engineOf(t, m).NewClientID()
	m.input.SetValue("PINEAPPLE")
	if _, err := engineOf(t, m).Submit(engine.Command{Client: other, ID: "1"}, "PINEAPPLE", engine.SubmitSendNow, ""); err != nil {
		t.Fatalf("the other client's send-now: %v", err)
	}

	awaitBarrier(t, sent.opened, "the other client's send firing")
	m = pumpUntil(t, m, turnsDrawn(2))
	if got := texts(m, entryUser); got[1] != "PINEAPPLE" {
		t.Fatalf("user entries %q", got)
	}
	if m.input.Value() != "PINEAPPLE" {
		t.Fatalf("another client's send-now took this composer's draft: %q", m.input.Value())
	}
	sent.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)
}

// TestSendingAQueuedRowKeepsAnIdenticalDraft is finding 5: a send-now that came
// from a queued row never held the composer, so it must not take a draft that
// happens to read the same. Text equality and a send_now origin do not make a
// started event this composer's business — another client's would match too.
func TestSendingAQueuedRowKeepsAnIdenticalDraft(t *testing.T) {
	m, sess := scriptedModel(t)
	first, sent := scriptHeld(), scriptHeld()
	m = startScripted(t, m, sess, "go", first)
	sess.Script(sent)
	m = pumpEnter(t, m, "PINEAPPLE")
	if got := queueTexts(m); len(got) != 1 {
		t.Fatalf("setup: the row should be queued: %q", got)
	}
	// An independent draft that reads exactly like the queued row.
	m.input.SetValue("PINEAPPLE")
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyUp})
	if !m.queueFocus {
		t.Fatalf("setup: ↑ did not reach the band:\n%s", plainView(m))
	}
	m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m = pumpKey(t, m, enter())

	awaitBarrier(t, sent.opened, "the row's turn opening")
	m = pumpUntil(t, m, turnsDrawn(2))
	if m.input.Value() != "PINEAPPLE" {
		t.Fatalf("a row-sourced send took an unrelated draft: %q", m.input.Value())
	}
	sent.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)
	assertPrompts(t, sess, "go", "PINEAPPLE")
}

// ------------------------------------------------------------- the echo rule

// TestEchoRuleTheSynchronousStartIsSkipped is the one started the model skips: the
// turn Submit handed back in the Update that pressed Enter. That Update has already
// drawn the user row, gone working and stamped the turn, so drawing the event too
// would draw the row twice — and drawing neither would leave Enter with nothing on
// screen until an event came back, which a frame capture right after Enter would
// see.
func TestEchoRuleTheSynchronousStartIsSkipped(t *testing.T) {
	m, sess := scriptedModel(t)
	sc := scriptHeld()
	m = startScripted(t, m, sess, "typed it", sc)
	// In this very Update, before any event has been delivered.
	if got := texts(m, entryUser); len(got) != 1 || got[0] != "typed it" {
		t.Fatalf("Enter draws its own row in its own Update: %q", got)
	}
	if m.status != statusWorking || m.turnStart.IsZero() {
		t.Fatalf("Enter goes working and stamps the turn: status %s stamped %v", m.status, !m.turnStart.IsZero())
	}
	// Now the started event arrives, and is skipped.
	sc.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)
	if got := texts(m, entryUser); len(got) != 1 {
		t.Fatalf("the started event drew the row a second time: %q", got)
	}
	assertPrompts(t, sess, "typed it")
}

// TestEchoRuleADrainedRowDrawsItsOwnRow is every other started: the model applied
// nothing for it, so it draws its row, enters working and stamps the turn from the
// event. A rule that skipped every event sharing the original Submit's command id
// would lose this row entirely — nothing was drawn when the text was queued.
func TestEchoRuleADrainedRowDrawsItsOwnRow(t *testing.T) {
	m, sess := scriptedModel(t)
	first, drained := scriptHeld(), scriptHeld()
	m = startScripted(t, m, sess, "go", first)
	sess.Script(drained)
	m = pumpEnter(t, m, "PINEAPPLE")
	// Queued, and nothing drawn for it.
	if got := texts(m, entryUser); len(got) != 1 {
		t.Fatalf("a queued row draws no user entry: %q", got)
	}
	first.Release()
	awaitBarrier(t, drained.opened, "the drained turn opening")
	m = pumpUntil(t, m, turnsDrawn(2))
	if got := texts(m, entryUser); got[1] != "PINEAPPLE" {
		t.Fatalf("the drained row draws its own entry: %q", got)
	}
	if m.status != statusWorking {
		t.Fatalf("the drained start enters working: %s", m.status)
	}
	drained.Release()
	m = pumpUntil(t, m, isIdle)
	m = pumpSettled(t, m)
	if got := texts(m, entryUser); len(got) != 2 {
		t.Fatalf("one entry per turn: %q", got)
	}
	assertPrompts(t, sess, "go", "PINEAPPLE")
}

// TestEchoRuleAnArmedSendDrawsItsRowWhenItFires is the third case, and the one a
// blanket "skip your own command" rule gets wrong: arming draws nothing — nothing
// leaves the queue or the composer — so the started that fires it is the only chance
// the row has. The draft goes with it only if the composer still holds the text that
// was armed; a draft the user has changed since is theirs to keep.
func TestEchoRuleAnArmedSendDrawsItsRowWhenItFires(t *testing.T) {
	for _, tc := range []struct {
		name string
		// after is what the composer holds by the time the send fires.
		after string
		// wantDraft is what must be left in it afterwards.
		wantDraft string
	}{
		{name: "the draft still matches", after: "", wantDraft: ""},
		{name: "the draft changed since", after: "something else", wantDraft: "something else"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sess := sendNowScriptedModel(t)
			first, sent := scriptHeld(), scriptHeld()
			m = startScripted(t, m, sess, "go", first)
			sess.Script(sent)
			m.input.SetValue("PINEAPPLE")
			m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
			release := sess.HoldNextCancel()
			m = pumpKey(t, m, enter())
			awaitBarrier(t, sess.Cancels(), "the arm's cancel reaching the session")
			// Nothing drawn for the arm, and the draft still where it was.
			if got := texts(m, entryUser); len(got) != 1 {
				t.Fatalf("arming draws no row: %q", got)
			}
			if m.input.Value() != "PINEAPPLE" {
				t.Fatalf("arming takes nothing from the composer: %q", m.input.Value())
			}
			if tc.after != "" {
				m.input.SetValue(tc.after)
			}

			release()
			awaitBarrier(t, sent.opened, "the armed send's turn opening")
			m = pumpUntil(t, m, turnsDrawn(2))
			if got := texts(m, entryUser); got[1] != "PINEAPPLE" {
				t.Fatalf("the fired send draws its own row: %q", got)
			}
			if m.input.Value() != tc.wantDraft {
				t.Fatalf("the composer holds %q, want %q", m.input.Value(), tc.wantDraft)
			}
			sent.Release()
			m = pumpUntil(t, m, isIdle)
			m = pumpSettled(t, m)
			assertPrompts(t, sess, "go", "PINEAPPLE")
		})
	}
}

// TestSendNowDeltasBecomeTheNotesTheyAlwaysWere walks the disarm reasons a user can
// reach and checks each says what it always said: a withdrawal the model asked for
// says so in the Update that asked (and the delta for that same command is its own
// echo, so it is not said twice), and a row that had already gone says that instead.
func TestSendNowDeltasBecomeTheNotesTheyAlwaysWere(t *testing.T) {
	t.Run("withdrawn says it once", func(t *testing.T) {
		m, _ := armedSendNow(t, "PINEAPPLE")
		m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
		if !strings.Contains(plainView(m), "send now dropped") {
			t.Fatalf("Esc says it in its own Update:\n%s", plainView(m))
		}
		// The delta for that same Disarm is this model's own echo: it changes
		// nothing, and the note simply lingers as it always did. pumpDrained and
		// not pumpSettled: the turn the send was armed against is deliberately
		// still running — its cancel is held — so the chain is not over and the
		// claim here is only that the delta has landed.
		m = pumpDrained(t, m)
		if sendNowArmed(m) {
			t.Fatal("the send is still armed")
		}
	})

	t.Run("a row that had already gone", func(t *testing.T) {
		m, sess := sendNowScriptedModel(t)
		first, sent := scriptHeld(), scriptHeld()
		m = startScripted(t, m, sess, "go", first)
		sess.Script(sent)
		m = pumpEnter(t, m, "PINEAPPLE")
		m = pumpEnter(t, m, "MANGO")
		// Arm the first row, then take it away underneath the arm.
		m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyUp})
		m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyUp})
		m = pumpKey(t, m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
		release := sess.HoldNextCancel()
		m = pumpKey(t, m, enter())
		awaitBarrier(t, sess.Cancels(), "the arm's cancel reaching the session")
		unqueueRow(t, m, queueIDs(m)[0])

		release()
		m = pumpUntil(t, m, viewHas("that message has already gone"))
		if sendNowArmed(m) {
			t.Fatal("a send whose row had gone is disarmed")
		}
		// And the head of the queue took its place, as the drain always did.
		awaitBarrier(t, sent.opened, "the row behind it opening")
		sent.Release()
		m = pumpUntil(t, m, allOf(isIdle, turnsReached(sess, 2)))
		_ = pumpSettled(t, m)
		assertPrompts(t, sess, "go", "MANGO")
	})
}

// ------------------------------------------------- the durable craze session id

// TestTheCrazeSessionIDTravelsEveryConstructionPath is A15's first clause from
// the client's side (session control SD-22). The TUI builds its engine in
// exactly one place, setSession, and three paths reach it: the session
// internal/cli hands in for --continue, whose row's id arrives through Config;
// the resume picker, which has the row itself; and the provider picker, which
// builds a NEW session and therefore a new identity.
func TestTheCrazeSessionIDTravelsEveryConstructionPath(t *testing.T) {
	isolateSkillsHome(t)
	loaded := NewStub()
	t.Cleanup(func() { _ = loaded.Close() })
	m := New(Config{
		Session:        loaded,
		CrazeSessionID: "018f-the-thread",
		Theme:          "tokyo-night",
		Workspace:      t.TempDir(),
		Yolo:           true,
		Loading:        true,
		Provider:       agent.GrokProvider(),
		NewSession:     func(agent.Provider) agent.Session { return NewStub() },
		LoadSession:    func(agent.Provider, sessions.Row) agent.Session { return NewStub() },
	})
	if m.eng == nil {
		t.Fatal("setup: no engine")
	}
	if got := engineOf(t, m).State().CrazeSessionID; got != "018f-the-thread" {
		t.Fatalf("--continue's engine holds %q, want the row's own id", got)
	}

	// The resume picker: the row it chose carries the id.
	row := resumeRow("s-1", "grok", "yesterday", time.Hour)
	row.CrazeID = "018f-another-thread"
	tm, _ := m.confirmResume(row)
	m = tm.(Model)
	t.Cleanup(func() { _ = m.eng.Close() })
	if got := engineOf(t, m).State().CrazeSessionID; got != "018f-another-thread" {
		t.Fatalf("the resume picker's engine holds %q, want the chosen row's id", got)
	}

	// A row written before crazeId existed: nothing to carry, so the engine
	// mints one and the row gains it on its next write.
	old := resumeRow("s-2", "grok", "older", 2*time.Hour)
	tm, _ = m.confirmResume(old)
	m = tm.(Model)
	t.Cleanup(func() { _ = m.eng.Close() })
	minted := engineOf(t, m).State().CrazeSessionID
	if minted == "" || minted == "018f-another-thread" {
		t.Fatalf("a row with no durable id left the engine holding %q", minted)
	}

	// The provider picker builds a NEW session, so it starts a new thread of
	// work with an identity of its own.
	tm, _ = m.confirmProvider(agent.GrokProvider(), true)
	m = tm.(Model)
	t.Cleanup(func() { _ = m.eng.Close() })
	fresh := engineOf(t, m).State().CrazeSessionID
	if fresh == "" || fresh == minted || fresh == "018f-another-thread" {
		t.Fatalf("a new session took an old identity: %q", fresh)
	}
}

// TestTheRecordedWebSearchTravelsEveryLoadPath: the in-process TUI's engine
// writes a loaded session's recorded web search choice (sessions.Row.WebSearch,
// plan 051 F.3) on every row it writes, as craze serve --load's does —
// --continue's through Config.WebSearch, the resume picker's from the row it
// chose — so a row the index's cap evicted while the session ran is recreated
// with it, not without (C6 review F2). A new session, which the in-process TUI
// starts with no web flag, writes none.
func TestTheRecordedWebSearchTravelsEveryLoadPath(t *testing.T) {
	isolateSkillsHome(t)
	// titled is the row s's engine writes once its agent titles it.
	titled := func(t *testing.T, idx *fakeIndex, s *Stub) sessions.Row {
		t.Helper()
		n := idx.count()
		s.Emit(agent.Event{Type: agent.EventMeta, Text: "a title after the eviction"})
		waitRows(t, idx, n+1)
		return idx.last()
	}
	for _, rec := range []string{"off", "on"} {
		t.Run(rec, func(t *testing.T) {
			idx := &fakeIndex{}
			continued, loaded, fresh := NewStub(), NewStub(), NewStub()
			for _, s := range []*Stub{continued, loaded, fresh} {
				t.Cleanup(func() { _ = s.Close() })
			}
			m := New(Config{
				Session:        continued,
				CrazeSessionID: "018f-the-continued-thread",
				WebSearch:      rec,
				Loading:        true,
				Theme:          "tokyo-night",
				Workspace:      t.TempDir(),
				Yolo:           true,
				Provider:       agent.GrokProvider(),
				SessionIndex:   idx,
				NewSession:     func(agent.Provider) agent.Session { return fresh },
				LoadSession:    func(agent.Provider, sessions.Row) agent.Session { return loaded },
			})
			if got := titled(t, idx, continued); got.CrazeID != "018f-the-continued-thread" || got.WebSearch != rec {
				t.Fatalf("--continue's row: crazeId %q webSearch %q, want %q", got.CrazeID, got.WebSearch, rec)
			}

			row := resumeRow("s-1", "claude", "yesterday", time.Hour)
			row.CrazeID = "018f-the-web-thread"
			row.WebSearch = rec
			tm, _ := m.confirmResume(row)
			m = tm.(Model)
			if got := titled(t, idx, loaded); got.CrazeID != "018f-the-web-thread" || got.WebSearch != rec {
				t.Fatalf("the resume picker's row: crazeId %q webSearch %q, want %q", got.CrazeID, got.WebSearch, rec)
			}

			tm, _ = m.confirmProvider(agent.GrokProvider(), true)
			m = tm.(Model)
			t.Cleanup(func() { _ = m.eng.Close() })
			if got := titled(t, idx, fresh); got.WebSearch != "" {
				t.Fatalf("a new session's row carries webSearch %q", got.WebSearch)
			}
		})
	}
}
