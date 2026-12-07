package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/charliek/craze/internal/agent"
)

// awaitStubEvent reads the Stub's primary until an event of typ arrives. It is
// how a card test joins the Stub's own turn goroutine without polling: the Stub
// publishes its terminal event only after it has ended the turn for the
// registry (Stub.endAskTurn), so receiving one is proof that it has.
func awaitStubEvent(t *testing.T, stub *Stub, typ agent.EventType) agent.Event {
	t.Helper()
	evs := stubEventsUntil(t, stub, typ)
	return evs[len(evs)-1]
}

// stubEventsUntil is awaitStubEvent keeping everything it read, in order: what
// a test asserting on the ORDER the log committed things in needs, and what it
// then feeds the model.
func stubEventsUntil(t *testing.T, stub *Stub, typ agent.EventType) []agent.Event {
	t.Helper()
	var out []agent.Event
	deadline := time.After(stubEventWait)
	for {
		select {
		case ev := <-stub.Events():
			out = append(out, ev)
			if ev.Type == typ {
				return out
			}
		case <-deadline:
			t.Fatalf("the Stub published no %s within %v (got %d events)", typ, stubEventWait, len(out))
		}
	}
}

// sizedCards is sized(t) with the stub kept, so a test can read back every
// answer the UI sent.
func sizedCards(t *testing.T) (Model, *Stub) {
	t.Helper()
	isolateSkillsHome(t)
	stub := NewStub()
	return startStub(t, stub, t.TempDir(), 80, 24), stub
}

// cardEvent opens the blocking request in the session's ask registry — which
// is what Stub.Emit does with a card event, adopting the test's own id — and
// then delivers that event to the model, which is the order the live session
// does it in. These tests do not pump the primary into the model, so the
// opening the registry publishes goes into the log and the model is fed here.
func cardEvent(t *testing.T, m Model, stub *Stub, ev agent.Event) Model {
	t.Helper()
	stub.Emit(ev)
	tm, _ := m.Update(eventMsg{ev: ev})
	return tm.(Model)
}

func stubQuestion() *agent.QuestionEvent {
	return &agent.QuestionEvent{
		ID:    "ask-1",
		Title: "Question",
		Questions: []agent.Question{
			{
				ID:      "q1",
				Prompt:  "Pick one",
				Options: []agent.Option{{ID: "opt-a", Label: "A"}, {ID: "opt-b", Label: "B"}},
			},
			{
				ID:            "q2",
				Prompt:        "Pick any",
				AllowMultiple: true,
				Options: []agent.Option{
					{ID: "opt-x", Label: "X"},
					{ID: "opt-y", Label: "Y"},
					{ID: "opt-z", Label: "Z"},
				},
			},
		},
	}
}

func stubPlanEvent() *agent.PlanEvent {
	return &agent.PlanEvent{
		ID:       "plan-1",
		Name:     "Fake Plan",
		Overview: "Two steps, then stop.",
		Plan:     "## Steps\n\n- read main.go\n- edit main.go\n",
		Todos: []agent.Todo{
			{ID: "1", Content: "Read main.go", Status: "pending"},
			{ID: "2", Content: "Edit main.go", Status: "pending"},
		},
	}
}

func stubPermissionEvent(always bool) *agent.PermissionEvent {
	opts := []agent.PermissionOption{
		{OptionID: "opt-once", Name: "Allow once", Kind: kindAllowOnce},
		{OptionID: "opt-reject", Name: "Reject once", Kind: kindRejectOnce},
	}
	if always {
		opts = append([]agent.PermissionOption{
			{OptionID: "opt-always", Name: "Allow always", Kind: kindAllowAlways},
		}, opts...)
	}
	return &agent.PermissionEvent{ID: "perm-1", Tool: "Shell", Options: opts}
}

func questionCard(t *testing.T) (Model, *Stub) {
	t.Helper()
	m, stub := sizedCards(t)
	return cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()}), stub
}

func planCard(t *testing.T) (Model, *Stub) {
	t.Helper()
	m, stub := sizedCards(t)
	return cardEvent(t, m, stub, agent.Event{Type: agent.EventPlan, Plan: stubPlanEvent()}), stub
}

func press(m Model, msg tea.Msg) (Model, tea.Cmd) {
	tm, cmd := m.Update(msg)
	return tm.(Model), cmd
}

// endingDelivered delivers the ending of the ask the model just answered — the
// Stub's registry published it into the log when it took the answer — which is
// what draws the answer's note: the fold's, not the card's (plan 032 C4).
func endingDelivered(t *testing.T, m Model, stub *Stub) Model {
	t.Helper()
	return feed(t, m, awaitStubEvent(t, stub, agent.EventAsk))
}

func TestQuestionCardWalksTheQuestionsAndAnswersOnce(t *testing.T) {
	m, stub := questionCard(t)
	view := plainView(m)
	for _, want := range []string{"question 1/2  Pick one", "> 1 A", "  2 B", "esc skip"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Pick any") {
		t.Fatalf("questions come one at a time:\n%s", view)
	}

	// A single-select picks and advances on the number.
	m, _ = press(m, runeKey('1'))
	if calls := stub.Calls(); len(calls) != 0 {
		t.Fatalf("the answer is only sent after the last question, got %+v", calls)
	}
	view = plainView(m)
	if !strings.Contains(view, "question 2/2  Pick any") {
		t.Fatalf("the card should be on the second question:\n%s", view)
	}
	if !strings.Contains(view, "> 1 [ ] X") {
		t.Fatalf("a multi-select shows its toggles:\n%s", view)
	}

	// Numbers toggle a multi-select; the arrows move the cursor.
	m, _ = press(m, runeKey('1'))
	m, _ = press(m, runeKey('3'))
	view = plainView(m)
	if !strings.Contains(view, "[x] X") || !strings.Contains(view, "[x] Z") || !strings.Contains(view, "[ ] Y") {
		t.Fatalf("toggles did not take:\n%s", view)
	}
	m, _ = press(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if !strings.Contains(plainView(m), "> 2 [ ] Y") {
		t.Fatalf("↑ should move the cursor:\n%s", plainView(m))
	}

	m, _ = press(m, enter())
	if m.cardOpen() {
		t.Fatal("the card should be gone once it is answered")
	}
	calls := stub.Calls()
	if len(calls) != 1 {
		t.Fatalf("every card answers exactly once, got %+v", calls)
	}
	c := calls[0]
	if c.Method != "question" || c.ID != "ask-1" || c.Skip {
		t.Fatalf("answer %+v", c)
	}
	if got := strings.Join(c.Answers["q1"], ","); got != "opt-a" {
		t.Fatalf("q1 = %q", got)
	}
	if got := strings.Join(c.Answers["q2"], ","); got != "opt-x,opt-z" {
		t.Fatalf("q2 = %q", got)
	}
	// One note per question, naming what was picked, drawn by the ending.
	m = endingDelivered(t, m, stub)
	transcript := plainView(m)
	for _, want := range []string{"? Pick one → A", "? Pick any → X, Z"} {
		if !strings.Contains(transcript, want) {
			t.Fatalf("missing note %q:\n%s", want, transcript)
		}
	}
}

// TestQuestionCardFitsAShortTerminal holds the height contract with the
// tallest card craze draws, and degradation step 7: a band too short for the
// box gives the border up and keeps the question itself.
func TestQuestionCardFitsAShortTerminal(t *testing.T) {
	for _, tc := range []struct{ cols, rows int }{{100, 30}, {80, 24}, {40, 12}} {
		t.Run(fmt.Sprintf("%dx%d", tc.cols, tc.rows), func(t *testing.T) {
			m, stub := sizedCards(t)
			tm, _ := m.Update(tea.WindowSizeMsg{Width: tc.cols, Height: tc.rows})
			m = cardEvent(t, tm.(Model), stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})

			view := plainView(m)
			if h := lipgloss.Height(view); h != tc.rows {
				t.Fatalf("frame is %d rows, want %d:\n%s", h, tc.rows, view)
			}
			for _, ln := range strings.Split(view, "\n") {
				if w := lipgloss.Width(ln); w != tc.cols {
					t.Fatalf("line is %d wide, want %d: %q", w, tc.cols, ln)
				}
			}
			if got := m.lay.Region(regionTranscript).Height(); got < minTranscriptRows {
				t.Fatalf("transcript kept %d rows, want at least %d", got, minTranscriptRows)
			}
			// However few rows the band was left, the question is in them: at
			// the minimum size that is the whole card.
			band := m.lay.Region(regionModal)
			if band.Empty() {
				t.Fatalf("the card must be drawn: %+v", m.lay)
			}
			lines := strings.Split(view, "\n")
			found := false
			for y := band.Top; y < band.Bottom && y < len(lines); y++ {
				if strings.Contains(lines[y], "question 1/2") {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("the cropped card lost the question itself:\n%s", strings.Join(lines[band.Top:band.Bottom], "\n"))
			}
		})
	}
}

func TestQuestionCardEscSkipsTheWholeRequest(t *testing.T) {
	m, stub := questionCard(t)
	// Halfway through is still a skip of the request, not of one question.
	m, _ = press(m, runeKey('1'))
	m, _ = press(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.cardOpen() {
		t.Fatal("esc should close the card")
	}
	if m.status == statusWorking {
		t.Fatal("the fixture is idle; esc must not have cancelled a turn")
	}
	calls := stub.Calls()
	if len(calls) != 1 || !calls[0].Skip || calls[0].ID != "ask-1" {
		t.Fatalf("esc should skip once, got %+v", calls)
	}
	m = endingDelivered(t, m, stub)
	if !strings.Contains(plainView(m), "? Question → skipped") {
		t.Fatalf("missing the skipped note:\n%s", plainView(m))
	}
}

func TestPlanCardWritesTheBlockAndAnswers(t *testing.T) {
	for _, tc := range []struct {
		key    tea.KeyPressMsg
		accept bool
		note   string
	}{
		{runeKey('a'), true, "plan Fake Plan → accepted"},
		{runeKey('r'), false, "plan Fake Plan → rejected"},
	} {
		t.Run(tc.note, func(t *testing.T) {
			m, stub := planCard(t)
			view := plainView(m)
			// The plan itself is transcript material…
			for _, want := range []string{"PLAN Fake Plan", "Two steps, then stop.", "• read main.go", "○ Read main.go"} {
				if !strings.Contains(view, want) {
					t.Fatalf("missing %q from the transcript block:\n%s", want, view)
				}
			}
			// …and the card is the two lines that answer it.
			if !strings.Contains(view, "plan Fake Plan") || !strings.Contains(view, "[a]ccept  [r]eject  esc cancel") {
				t.Fatalf("missing the plan card:\n%s", view)
			}
			if got := m.lay.Region(regionModal).Height(); got != 2 {
				t.Fatalf("the plan card is %d rows, want 2", got)
			}

			m, _ = press(m, tc.key)
			if m.cardOpen() {
				t.Fatal("the card should be gone")
			}
			calls := stub.Calls()
			if len(calls) != 1 || calls[0].Method != "plan" || calls[0].ID != "plan-1" || calls[0].Accept != tc.accept {
				t.Fatalf("plan answered %+v", calls)
			}
			m = endingDelivered(t, m, stub)
			if !strings.Contains(plainView(m), tc.note) {
				t.Fatalf("missing note %q:\n%s", tc.note, plainView(m))
			}
		})
	}
}

func TestPlanCardEscCancels(t *testing.T) {
	m, stub := planCard(t)
	m, cmd := press(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.cardOpen() {
		t.Fatal("esc should close the card")
	}
	if msg := runCmd(cmd); msg != nil {
		t.Fatalf("cancel failed: %v", msg)
	}
	calls := stub.Calls()
	if len(calls) != 1 || calls[0].ID != "plan-1" || !calls[0].Cancelled {
		t.Fatalf("esc should cancel the plan exactly once, got %+v", calls)
	}
}

func TestPermissionAlwaysOnlyWhenOffered(t *testing.T) {
	t.Run("offered", func(t *testing.T) {
		m, stub := sizedCards(t)
		m.yolo = false
		m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPermission, Permission: stubPermissionEvent(true)})
		view := plainView(m)
		if !strings.Contains(view, "permission Shell  [a]llow once  [A]lways  [n] reject") {
			t.Fatalf("missing the permission line:\n%s", view)
		}
		m, _ = press(m, runeKey('A'))
		if m.cardOpen() {
			t.Fatal("A should answer the request")
		}
		calls := stub.Calls()
		// The pick is by kind, carrying the request's own optionId.
		if len(calls) != 1 || calls[0].Option != "opt-always" {
			t.Fatalf("A picked %+v", calls)
		}
	})

	// A request that offers only allow_always must not advertise — or accept —
	// the other two: pressing them would pop the card, find no option and send
	// an empty id, which the session turns into `cancelled`.
	t.Run("only always", func(t *testing.T) {
		m, stub := sizedCards(t)
		m.yolo = false
		perm := &agent.PermissionEvent{
			ID:      "perm-1",
			Tool:    "Shell",
			Options: []agent.PermissionOption{{OptionID: "opt-always", Kind: kindAllowAlways}},
		}
		m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPermission, Permission: perm})
		view := plainView(m)
		if !strings.Contains(view, "permission Shell  [A]lways") {
			t.Fatalf("only the offered action is drawn:\n%s", view)
		}
		if strings.Contains(view, "[a]llow once") || strings.Contains(view, "[n] reject") {
			t.Fatalf("an action the request never offered is drawn:\n%s", view)
		}
		for _, k := range []rune{'a', 'n', 'r', 'y', '1', '2'} {
			var cmd tea.Cmd
			m, cmd = press(m, runeKey(k))
			if !m.cardOpen() || cmd != nil {
				t.Fatalf("%q answered a request that does not offer it", k)
			}
		}
		if calls := stub.Calls(); len(calls) != 0 {
			t.Fatalf("an unavailable action reached the session: %+v", calls)
		}
		m, _ = press(m, runeKey('A'))
		if calls := stub.Calls(); len(calls) != 1 || calls[0].Option != "opt-always" {
			t.Fatalf("the offered action should still work: %+v", calls)
		}
	})

	// Nothing craze knows how to bind: the card says so rather than offering
	// keys that cannot work.
	t.Run("nothing offered", func(t *testing.T) {
		m, stub := sizedCards(t)
		m.yolo = false
		perm := &agent.PermissionEvent{
			ID:      "perm-1",
			Tool:    "Shell",
			Options: []agent.PermissionOption{{OptionID: "opt-never", Kind: "reject_always"}},
		}
		m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPermission, Permission: perm})
		if got := plainView(m); !strings.Contains(got, "permission Shell  esc cancel") {
			t.Fatalf("a card with no bound action should say so:\n%s", got)
		}
	})

	t.Run("not offered", func(t *testing.T) {
		m, stub := sizedCards(t)
		m.yolo = false
		m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPermission, Permission: stubPermissionEvent(false)})
		if strings.Contains(plainView(m), "[A]lways") {
			t.Fatalf("allow_always was not offered:\n%s", plainView(m))
		}
		m, cmd := press(m, runeKey('A'))
		if !m.cardOpen() || cmd != nil {
			t.Fatal("A must do nothing when the request does not offer allow_always")
		}
		m, _ = press(m, runeKey('a'))
		if m.cardOpen() {
			t.Fatal("a should still allow once")
		}
		if calls := stub.Calls(); len(calls) != 1 || calls[0].Option != "opt-once" {
			t.Fatalf("a picked %+v", calls)
		}
	})
}

func TestQueuedCardsAnsweredInOrder(t *testing.T) {
	m, stub := sizedCards(t)
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPlan, Plan: stubPlanEvent()})
	if len(m.cards) != 2 {
		t.Fatalf("both requests should queue, got %d", len(m.cards))
	}
	// Only the head is drawn: the plan card's own line is not on screen while
	// the question is up (its transcript block is, which is a different row).
	band := m.lay.Region(regionModal)
	lines := strings.Split(plainView(m), "\n")
	for y := band.Top; y < band.Bottom && y < len(lines); y++ {
		if strings.Contains(lines[y], "[a]ccept") {
			t.Fatalf("the queued plan card is drawn under the question card:\n%s", strings.Join(lines, "\n"))
		}
	}

	// Answer the question; the plan takes its place.
	m, _ = press(m, runeKey('1'))
	m, _ = press(m, enter())
	if len(m.cards) != 1 || m.cards[0].kind != cardPlan {
		t.Fatalf("the plan card should be next, got %+v", m.cards)
	}
	if !strings.Contains(plainView(m), "[a]ccept") {
		t.Fatalf("the plan card should be drawn now:\n%s", plainView(m))
	}
	m, _ = press(m, runeKey('a'))
	if m.cardOpen() {
		t.Fatal("the queue should be empty")
	}
	calls := stub.Calls()
	if len(calls) != 2 || calls[0].Method != "question" || calls[1].Method != "plan" {
		t.Fatalf("cards answered out of order or more than once: %+v", calls)
	}
}

func TestCtrlCAnswersEveryQueuedCardOnce(t *testing.T) {
	m, stub := sizedCards(t)
	stub.HangNext()
	m.input.SetValue("go")
	tm, _ := m.Update(enter())
	m = tm.(Model)
	if m.status != statusWorking {
		t.Fatalf("fixture is %s, want working", m.status)
	}
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPlan, Plan: stubPlanEvent()})

	m, cmd := press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.quitting {
		t.Fatal("ctrl+c with a card up should cancel, not quit")
	}
	if m.cardOpen() {
		t.Fatal("cancelling drops the whole queue")
	}
	if msg := runCmd(cmd); msg != nil {
		t.Fatalf("cancel failed: %v", msg)
	}
	calls := stub.Calls()
	if len(calls) != 2 {
		t.Fatalf("each queued card is answered exactly once, got %+v", calls)
	}
	for _, c := range calls {
		if !c.Cancelled {
			t.Fatalf("a cancelled turn answers every card cancelled, got %+v", c)
		}
	}

	// Nothing is left to answer a second time.
	m, cmd = press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !m.quitting {
		t.Fatal("the second ctrl+c inside the window quits")
	}
	runCmd(cmd)
	if got := len(stub.Calls()); got != 2 {
		t.Fatalf("quitting answered a card twice: %+v", stub.Calls())
	}
}

// TestAnswerReachesTheSessionBeforeACancelCan is the card-UI half of the
// waiting-map seam: the request must leave the session in the same Update that
// pops the card. If the answer were a command that ran later, a cancel pressed
// in between would claim the request and send the agent `cancelled` for a
// question the user had already answered — and the transcript would already
// say otherwise.
func TestAnswerReachesTheSessionBeforeACancelCanClaimIt(t *testing.T) {
	m, stub := sizedCards(t)
	stub.HangNext()
	m.input.SetValue("go")
	tm, _ := m.Update(enter())
	m = tm.(Model)
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPlan, Plan: stubPlanEvent()})

	m, _ = press(m, runeKey('1'))
	m, _ = press(m, enter())
	// No command carries the answer: it is already in the session, so the
	// cancel below cannot take the request back.
	calls := stub.Calls()
	if len(calls) != 1 || calls[0].Method != "question" || calls[0].Cancelled || calls[0].Skip {
		t.Fatalf("the answer must reach the session in the same update: %+v", calls)
	}
	m = endingDelivered(t, m, stub)
	if !strings.Contains(plainView(m), "? Pick one → A") {
		t.Fatalf("the note follows the answer the session took:\n%s", plainView(m))
	}

	// Cancelling now can only claim what is still queued.
	_, cmd := press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if msg := runCmd(cmd); msg != nil {
		t.Fatalf("cancel failed: %v", msg)
	}
	calls = stub.Calls()
	if len(calls) != 2 {
		t.Fatalf("one answer and one cancel, got %+v", calls)
	}
	if calls[0].Cancelled {
		t.Fatalf("the cancel claimed the answered question: %+v", calls[0])
	}
	if calls[1].Method != "plan" || !calls[1].Cancelled {
		t.Fatalf("the queued plan should be the cancelled one: %+v", calls[1])
	}
}

// TestCardEventAfterACancelIsDropped is the other half: a card event already
// on its way when the turn was cancelled must not raise a card, because the
// cancel answered that request on the way out.
//
// "Already on its way" is the whole schedule, and it is spelled out rather than
// implied: each opening is routed through the registry BEFORE the cancel — so
// the cancel resolves it, and its ending is behind the opening in the log's FIFO
// — and delivered to the model afterwards. That is what the mask is for and what
// it may drop (maskDrops); an ask that is still OPEN when its opening arrives is
// a live card and has a test of its own
// (TestALiveNoTurnCardIsRaisedThroughTheCancelMask).
func TestCardEventAfterACancelIsDropped(t *testing.T) {
	m, stub := sizedCards(t)
	stub.HangNext()
	m.input.SetValue("go")
	tm, _ := m.Update(enter())
	m = cardEvent(t, tm.(Model), stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})

	// Three more openings of the running turn, in flight: opened in the
	// registry, not yet applied to the model.
	inFlight := make([]agent.Event, 3)
	for i := range inFlight {
		q := stubQuestion()
		q.ID = fmt.Sprintf("ask-%d", i+2)
		inFlight[i] = agent.Event{Type: agent.EventQuestion, Question: q}
		stub.Emit(inFlight[i])
	}

	m, cmd := press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	runCmd(cmd)
	// The cancel answered every one of them where it lay — CancelTurn runs
	// inside Stub.Cancel, so this is settled by the time the command returns —
	// and they are what the mask is about.
	if open := stub.Asks().Asks(); len(open) != 0 {
		t.Fatalf("the cancel left %+v open: the schedule needs every opening answered", open)
	}

	tm, _ = m.Update(eventMsg{ev: inFlight[0]})
	m = tm.(Model)
	if m.cardOpen() {
		t.Fatalf("an event from a cancelled turn raised a card: %+v", m.cards)
	}
	if strings.Contains(plainView(m), "question 1/2") {
		t.Fatalf("a ghost card is on screen:\n%s", plainView(m))
	}

	// The mask is keyed to the turn that was cancelled and is NOT taken down by
	// the session's own ending (panel: astra 10). That event is published
	// directly and can overtake an opening of the cancelled turn still in the
	// outbox, so a card arriving after it is still one nobody could answer.
	cancelled := m.turnID
	tm, _ = m.Update(eventMsg{ev: agent.Event{Type: agent.EventDone, StopReason: "cancelled"}})
	tm, _ = tm.(Model).Update(eventMsg{ev: inFlight[1]})
	m = tm.(Model)
	if m.cardOpen() {
		t.Fatalf("a done took the mask down: %+v", m.cards)
	}

	// The engine's ending for that turn does take it down: the session ends the
	// turn for the registry and waits for the outbox before it publishes its
	// own ending, and this event is enqueued after that, so everything the
	// cancelled turn could still raise has been delivered by now.
	tm, _ = m.Update(endedEvent(cancelled, func(*agent.TurnInfo) {}))
	m = tm.(Model)
	if m.cardMask != "" || m.cardMasking {
		t.Fatalf("the turn's ending should clear its own mask, got %q (up: %v)", m.cardMask, m.cardMasking)
	}
	third := stubQuestion()
	third.ID = "ask-5"
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: third})
	if !m.cardOpen() {
		t.Fatal("a card after the cancelled turn has ended is a real card again")
	}
}

// Finding 4 of review r17: the mask must never swallow a LIVE ask. A request
// that arrives after the cancel but before the TUI has applied the turn's
// ending belongs to no turn of craze's own — the session parks it on the no-turn
// token, the registry holds it and the agent is waiting on it — so its card has
// to go up, mask or no mask. The old rule dropped it for good: nothing publishes
// a second opening, so the agent waited for ever on a card nobody would ever
// see.
func TestALiveNoTurnCardIsRaisedThroughTheCancelMask(t *testing.T) {
	m, stub := sizedCards(t)
	hung := stub.HangNext()
	m.input.SetValue("go")
	tm, _ := m.Update(enter())
	m = tm.(Model)
	cancelled := m.turnID

	// The turn has to be OPEN before the cancel, because this test goes on to
	// wait for its cancelled ending: a cancel that beats the opening withdraws
	// the prompt instead, and a withdrawn prompt publishes no done at all.
	select {
	case <-hung:
	case <-time.After(stubEventWait):
		t.Fatalf("the hung turn did not open within %v", stubEventWait)
	}

	m, cmd := press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	runCmd(cmd)
	if !m.cardMasking || m.cardMask != cancelled {
		t.Fatalf("the mask is up and keyed to %q, got %q (up: %v)", cancelled, m.cardMask, m.cardMasking)
	}

	// The Stub's own terminal event is the barrier: it publishes one only after
	// it has ended the turn for the registry (endAskTurn), so seeing it is
	// seeing that a request arriving now belongs to no turn of craze's own. The
	// engine's ending for the turn has still not reached the model.
	awaitStubEvent(t, stub, agent.EventDone)
	live := stubQuestion()
	live.ID = "ask-2"
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: live})
	if open := stub.Asks().Asks(); len(open) != 1 || open[0].ID != "ask-2" {
		t.Fatalf("the fixture needs one live ask, got %+v", open)
	}
	if !m.cardOpen() {
		t.Fatal("the mask swallowed a live ask: nothing would ever raise it again")
	}
	if !strings.Contains(plainView(m), "question 1/2") {
		t.Fatalf("the live card is not on screen:\n%s", plainView(m))
	}
}

// The no-turn flash the reviewer noted under "Untested schedules" (r17): a
// cancel with no turn of craze's own answers every open ask, and an opening
// already in flight at that Esc used to put its card up for one Update before
// its own cancelled ending took it away again — long enough for the host's
// publications and a <wait:card> to see it. The mask covers that cancel now,
// keyed to the empty turn id, and because it can no longer swallow a live ask
// it can stay up until the next turn begins.
func TestANoTurnCancelMasksTheOpeningItAnswered(t *testing.T) {
	m, stub := sizedCards(t)
	// A plan card that belongs to no turn of craze's own: nothing is working.
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPlan, Plan: stubPlanEvent()})
	// A second opening behind it, in flight: through the registry now,
	// delivered to the model after the cancel.
	inFlight := stubQuestion()
	inFlight.ID = "ask-1"
	opening := agent.Event{Type: agent.EventQuestion, Question: inFlight}
	stub.Emit(opening)

	// Esc on the plan card cancels: with no turn of craze's own the engine
	// accepts it because an ask is pending (X9), and it answers every one.
	m, cmd := press(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	runCmd(cmd)
	if m.status == statusWorking {
		t.Fatal("the fixture needs a cancel with no turn of craze's own")
	}
	if !m.cardMasking || m.cardMask != "" {
		t.Fatalf("a no-turn cancel masks, keyed to no turn: %q (up: %v)", m.cardMask, m.cardMasking)
	}
	if open := stub.Asks().Asks(); len(open) != 0 {
		t.Fatalf("the cancel left %+v open", open)
	}

	tm, _ := m.Update(eventMsg{ev: opening})
	m = tm.(Model)
	if m.cardOpen() {
		t.Fatalf("an opening the cancel had already answered flashed a card up: %+v", m.cards)
	}

	// The mask stays up — nothing but a new turn clears this one — and a LIVE
	// request that arrives under it is still raised.
	live := stubQuestion()
	live.ID = "ask-2"
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: live})
	if !m.cardMasking {
		t.Fatal("a no-turn mask has no turn ending to clear it")
	}
	if !m.cardOpen() {
		t.Fatal("a live ask under a never-cleared mask must still be raised")
	}
}

// The other half of astra 10: a mask can neither leak onto the next turn nor
// outlive it. A successor start clears it, so an opening of the NEW turn raises
// its card even though the ending of the cancelled one never arrived.
func TestTheCancelMaskDoesNotLeakOntoTheNextTurn(t *testing.T) {
	m, stub := sizedCards(t)
	stub.HangNext()
	m.input.SetValue("one")
	tm, _ := m.Update(enter())
	m = tm.(Model)
	cancelled := m.turnID

	m, cmd := press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	runCmd(cmd)
	if m.cardMask != cancelled {
		t.Fatalf("the mask is keyed to the cancelled turn, got %q want %q", m.cardMask, cancelled)
	}

	// A successor starts — a drained row, another client's prompt — and with it
	// the mask goes: its openings are nobody's cancel.
	tm, _ = m.Update(eventMsg{ev: agent.Event{Type: agent.EventTurn, Turn: &agent.TurnInfo{
		ID: "turn-99", Phase: agent.TurnStarted, Text: "two", Origin: agent.TurnOriginDrain,
	}}})
	m = tm.(Model)
	if m.cardMask != "" {
		t.Fatalf("the mask leaked onto the next turn: %q", m.cardMask)
	}
	next := stubQuestion()
	next.ID = "ask-9"
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: next})
	if !m.cardOpen() {
		t.Fatal("the next turn's card is a real card")
	}
}

func TestQuitAnswersQueuedCards(t *testing.T) {
	m, stub := sizedCards(t)
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})
	m, cmd := press(m, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if !m.quitting {
		t.Fatal("ctrl+d always quits")
	}
	runCmd(cmd)
	calls := stub.Calls()
	if len(calls) != 1 || !calls[0].Cancelled || calls[0].ID != "ask-1" {
		t.Fatalf("closing the session answers the queue cancelled: %+v", calls)
	}
}

// TestCardsOwnTheKeyboard holds §3.10: the global keys are ignored while a
// card is up, and the draft is never touched.
func TestCardsOwnTheKeyboard(t *testing.T) {
	m, stub := sizedCards(t)
	m.input.SetValue("half a thought")
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})

	for _, k := range []tea.KeyPressMsg{
		{Code: 't', Mod: tea.ModCtrl},
		{Code: 'g', Mod: tea.ModCtrl},
		{Code: 'o', Mod: tea.ModCtrl},
		{Code: tea.KeyTab, Mod: tea.ModShift},
	} {
		var cmd tea.Cmd
		m, cmd = press(m, k)
		if cmd != nil {
			t.Fatalf("%v should be ignored while a card is up", k)
		}
	}
	if m.tasksState != tasksCompact {
		t.Fatalf("ctrl+t cycled the panel behind the card: %v", m.tasksState)
	}
	if m.dialog == dialogTheme {
		t.Fatal("ctrl+g opened the theme picker behind the card")
	}
	if m.expanded {
		t.Fatal("ctrl+o toggled the transcript behind the card")
	}
	if m.snap.CurrentMode != "agent" {
		t.Fatalf("shift+tab cycled the mode behind the card: %q", m.snap.CurrentMode)
	}
	if !m.cardOpen() {
		t.Fatal("none of those keys answers the card")
	}
	if m.input.Value() != "half a thought" {
		t.Fatalf("the card touched the draft: %q", m.input.Value())
	}
}

// TestCardSuspendsTheLowerOverlays is §3.11's stack: the picker closes with its
// preview reverted, and the slash menu the draft opened is not drawn.
func TestCardSuspendsTheLowerOverlays(t *testing.T) {
	m, stub := sizedCards(t)
	m.input.SetValue("/")
	if !m.slashMenuOpen() {
		t.Fatal("fixture: the slash menu should be open")
	}
	m = m.openThemePicker()
	m, _ = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	preview := m.theme.Name
	if preview == "tokyo-night" {
		t.Fatal("the picker should have previewed another theme")
	}
	// A dialog is a layer over the transcript, so it suppresses the band too
	// (§3.4); the draft that opened it is still there underneath.
	if m.slashMenuOpen() || !m.lay.Region(regionOverlay).Empty() {
		t.Fatal("a dialog should suppress the slash band")
	}

	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventQuestion, Question: stubQuestion()})
	if m.dialog == dialogTheme {
		t.Fatal("a card closes the theme picker")
	}
	if m.theme.Name != "tokyo-night" {
		t.Fatalf("the live preview survived the card: theme is %q", m.theme.Name)
	}
	if !m.lay.Region(regionOverlay).Empty() || m.overlayView(m.lay) != "" {
		t.Fatalf("the overlay band should be suspended while a card is up: %+v", m.lay)
	}
	if m.input.Value() != "/" {
		t.Fatalf("the draft is kept: %q", m.input.Value())
	}
}

// TestCardArrivalClosesTheHelpAndThePeek covers the rest of the stack.
func TestCardArrivalClosesTheHelpAndThePeek(t *testing.T) {
	m, stub := sizedCards(t)
	m = applyInFlight(t, m, []agent.ToolEvent{taskTool("task-1", "count lines", "in_progress")})
	m = openView(t, m)
	m = m.openHelp()
	m = cardEvent(t, m, stub, agent.Event{Type: agent.EventPermission, Permission: stubPermissionEvent(true)})
	if m.dialog == dialogHelp {
		t.Fatalf("a card closes help: dialog=%v", m.dialog)
	}
	if m.viewing == "" {
		t.Fatal("a card must not close the sub-agent view")
	}
}
