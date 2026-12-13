package harness

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/fantasy"
	"github.com/charliek/craze/internal/harness/llm"
	"github.com/charliek/craze/internal/harness/modeltable"
	"github.com/charliek/craze/internal/harness/redact"
	"github.com/charliek/craze/internal/harness/store"
)

// The stop reasons a turn ends with. They are ACP's words for the same
// outcomes, so the adapter passes them through.
const (
	// StopEndTurn is a turn the model finished.
	StopEndTurn = "end_turn"
	// StopCancelled is a turn cut short by Run's context or by Close.
	StopCancelled = "cancelled"
	// StopMaxTokens is an answer cut off by the output ceiling ("length").
	StopMaxTokens = "max_tokens"
	// StopRefusal is an answer the provider's content filter stopped
	// ("content-filter"). It is not end_turn, so `craze prompt`, which exits
	// 1 on any stop reason but end_turn, does not pass a filtered answer off
	// as a clean one.
	StopRefusal = "refusal"
	// StopMaxTurnRequests is a turn the harness stopped while the model
	// still had tool results to read: at the step limit (maxSteps). `craze
	// prompt` exits 1 for it, as for any stop but end_turn.
	StopMaxTurnRequests = "max_turn_requests"
	// StopToolUse is the stop reason a step whose tool calls ran records in
	// the transcript: the model is not done, the next step reads the
	// results. A turn never ends with it; a turn stopped after such a step
	// ends cancelled or max_turn_requests.
	StopToolUse = "tool_use"
)

// DefaultProviderRetries is a step's retry budget when Options.ProviderRetries
// is unset: Fantasy's retries of one model request, before output and after it
// alike (the wrapper's rule 3 says which failures). Each is reported (Retrying)
// and what its attempt streamed is taken back, so one retry bounds the worst
// silent stall to one backoff.
const DefaultProviderRetries = 1

// MaxProviderRetries is the most Options.ProviderRetries may ask for; Fantasy's
// backoff doubles from 5 s, so three waits 35 s in all.
const MaxProviderRetries = 3

// maxSteps bounds the model requests one turn makes: a model that keeps
// calling tools is stopped after this many steps, with max_turn_requests
// (plan 019 §3.5).
const maxSteps = 200

// Result is how a turn ended. StopReason and Usage — the turn's token counts,
// every step's summed, zero for a cancelled turn — are filled in for a turn
// that did not fail; Unanswered is filled in whatever the turn did.
type Result struct {
	StopReason string
	Usage      Usage
	// Unanswered is the text of every steer Steer accepted that no step
	// persisted, in the order it was accepted: one the turn ended before a
	// step could take it up, and one taken into a step whose append never
	// happened. It is returned alongside an error too — a turn that failed
	// still owes the user whatever they typed into it (plan 019 §3.10). A
	// steer a step did persist is not here: the model read it, and the
	// transcript holds it.
	Unanswered []string
	// RefusalCategory is, for a turn that ended StopRefusal, the category the
	// provider gave the refusal ("cyber", …) — Anthropic's driver reports one
	// (llm.AnthropicFinish), already cut to a short identifier — and "" for
	// one it gave none, and for every other ending (plan 044 §3.4, P6). The
	// adapter says it in the note it shows for a refusal; it is the session's
	// to say, never the transcript's or the model's.
	RefusalCategory string
}

// Run sends text as the next user turn and blocks until the turn ends. What
// the turn does streams to sink as it happens (see Event): the answer's text
// and thinking, the tool calls the model makes — which the session runs, a
// step at a time, until the model answers without one — and each step's
// end. A nil sink discards events.
//
// The turn's own events reach sink only while the turn holds its own lock, so
// two of them never arrive at once, though tool events come from Fantasy's
// tool goroutines; the lifecycle of a sub-agent — SubagentStarted and
// SubagentFinished — is the turn's own and arrives the same way. A
// sub-agent's own events do not (plan 026 §3.9): each child's turn hands them,
// wrapped in SubagentEvent, straight to this sink while it holds the child's
// lock and never this turn's, so that nothing on the parent's side ever waits
// on a child. While children run, sink is therefore entered concurrently — by
// this turn under its lock, and by each child under its own — and a consumer
// whose state both touch must guard it. The events of any one child still
// arrive one at a time and in its order. Nothing reaches sink after Run
// returns: a child is joined before its agent call returns, and the turn
// before its calls. It must not block for long, and it must never block on a
// ToolProgress, a child's included: progress is lossy by contract, and a
// snapshot the turn cannot hand over at once (its lock is busy) is dropped,
// never queued — a consumer that may block delivers ToolProgress without
// blocking, or drops it. A consumer that blocks on one child's event holds up
// that child, and neither the parent nor another child. sink may call the
// session's other methods, but not Close, which waits for this Run.
//
// It returns a Result when the model finished (end_turn, max_tokens,
// refusal), when the harness stopped it (max_turn_requests), or when the
// turn was cancelled — by ctx, or by Close — and an error, with a Result
// carrying nothing but Unanswered, when it failed (see errors.go). A second
// Run while one is live is ErrInTurn; a Run after Close is ErrClosed.
//
// Steer merges text into the turn while it runs; Result.Unanswered is
// whatever it accepted that no step wrote down (steer.go).
//
// The turn is persisted from Fantasy's callbacks, a step at a time (plan
// 019 §3.5, §3.6):
//
//   - The user entry is handed to the store at the start; the store holds it
//     and writes it together with the first step that has output, so a turn
//     that produced nothing leaves nothing in the file, and the next turn's
//     prompt replaces it.
//   - A finished step appends its assistant message (text, reasoning and
//     tool calls, as Fantasy recorded them) with its usage and stop reason,
//     and, when it called tools, the tool message holding their results, in
//     one append (store.AppendStepLed), led by what its request carried that
//     no append has written yet: the mode reminder, as its variant (plan 028
//     §3.15), the steers and background results. A step whose calls Fantasy
//     did not run — an abnormal finish — gets a not_executed result per call
//     first. When the step's messages lack text the user saw stream —
//     Fantasy commits a text block only on its end part, which a provider
//     can omit — the answer's text is the streamed deltas, with the step's
//     tool calls.
//   - A step that cannot be saved stops the turn before another request,
//     and Run returns the error. A step whose calls have an empty or repeated
//     provider id runs none of them, is not saved, and fails the turn with
//     ErrBadToolCalls.
//   - A cancel or failure mid-step appends what streamed, marked
//     interrupted and led by no mode reminder (reminders.go), once Fantasy
//     has returned; the append uses no context, so
//     the cancel that ended the turn cannot abort it. With no text streamed
//     (thinking alone counts as none) nothing is written. Tools honour the
//     cancel and report "Tool execution aborted"; their step then finishes
//     and is saved as usual, and the turn stops there, cancelled.
//   - A cancel that lands after the model's final step was persisted writes
//     nothing more, and the turn keeps that step's stop reason, with every
//     step's usage summed as for any completed turn; a cancel after a tool
//     step is a cancelled turn, whatever Fantasy reports.
//   - A request the provider refuses as longer than the window is not saved
//     at all, once per turn: what it streamed is dropped, its calls settled
//     as not run, the context compacted, and the turn goes on with a request
//     that replaces it (overflow recovery, plan 028 §3.12). A second one, or
//     one the compaction cannot help, fails the turn with ErrContextTooLarge.
//
// A model or effort switch made since the last turn (SetModel, SetEffort) is
// handed to the store first, so it is written just ahead of this turn's
// prompt.
//
// In a session with background sub-agents (Options.Background, plan 026
// §3.11), every result waiting to be delivered — and every one a failed wake
// set aside — is taken up at the turn's first step, after the prompt, and one
// that becomes ready while the turn runs at its next step boundary: as a user
// part of their own, written with the step as an entry of results, never a
// steer. A result a step took up and did not write is given back when the
// turn ends, before Run returns; Options.OnPending is then called if one went
// back to waiting.
//
// Run is RunWith with no images.
func (s *Session) Run(ctx context.Context, text string, sink func(Event)) (Result, error) {
	return s.RunWith(ctx, text, nil, sink)
}

// Image is one image a person attached to a prompt (plan 033 §3.5): the
// absolute path of the processed copy it was read from, its media type, and
// its bytes. RunWith sends each as a fantasy.FilePart — Filename the path,
// MediaType the type, Data the bytes — and the transcript keeps the bytes
// inline (P4), so a resume, a fork or a replay never depends on the
// attachments directory still holding the file. It is the harness's own type
// rather than Fantasy's so that the adapter reading the attachments
// (internal/agent, where no file imports Fantasy) gains no Fantasy coupling of
// its own (owner decision 14).
type Image struct {
	Path      string
	MediaType string
	Data      []byte
}

// fileParts is images as the user message's file parts, in order; none is
// nil.
func fileParts(images []Image) []fantasy.FilePart {
	if len(images) == 0 {
		return nil
	}
	out := make([]fantasy.FilePart, len(images))
	for i, im := range images {
		out[i] = fantasy.FilePart{Filename: im.Path, MediaType: im.MediaType, Data: im.Data}
	}
	return out
}

// RunWith is Run with images attached to the prompt (plan 033 §3.5). The
// turn's user message is text followed by one file part per image, in order —
// fantasy.NewUserMessage(text, files...), the message Fantasy itself builds
// from a Prompt and its Files — and that is what the transcript keeps,
// whatever the model.
//
// What a request sends of it is the vision strip's (stripImages): the message
// as it is to a model that accepts images (modeltable.Resolved.Vision), and to
// one that does not, the text followed by a placeholder part per image naming
// its file — on this turn and on every later one, replayed from the
// transcript. The message as this turn sends it is therefore byte for byte
// the message the next request on the same model replays, so a provider's
// prefix cache stays aligned across the two (cache equality, CR R5); and since
// the transcript keeps the images, a later switch to a model that accepts
// them sends them after all.
//
// The text must not be blank, images or not (ErrEmptyPrompt): Fantasy refuses
// files with an empty prompt (agent.go:1260-1265), and a person's message
// always carries its chips, [Image #N], in its text (P28).
func (s *Session) RunWith(ctx context.Context, text string, images []Image, sink func(Event)) (Result, error) {
	if strings.TrimSpace(text) == "" {
		return Result{}, ErrEmptyPrompt
	}
	return s.run(ctx, text, fileParts(images), false, sink)
}

// Wake runs a turn of the session's own (plan 026 §3.11): Run with no prompt
// of the caller's, whose user message is the background sub-agents' results
// waiting to be delivered as it begins — each in its wrapper, in the order
// they finished — so the model reacts to its children without the user
// typing. It takes every pending result (never a suspended one), persists
// them as the turn's user entry — marked as results and carrying their usage
// — and is otherwise Run: the same history, reminders, tools, steers and
// ending, and a result that becomes ready while it runs is taken up at its
// next step boundary. A result it takes and does not write is set aside
// (suspended), whatever ended it — an error, a cancel, or a clean stop that
// persisted nothing — so a wake that keeps failing cannot wake again: the next
// turn a person starts delivers it, or agent_output.
//
// It returns ErrNothingPending, having written and emitted nothing, when no
// result was waiting as it began; ErrInTurn while a turn runs, and ErrClosed
// after Close, as Run does. The caller owns when to call it: typically when
// Options.OnPending has said a result is waiting and no turn of its own is
// running or about to start.
func (s *Session) Wake(ctx context.Context, sink func(Event)) (Result, error) {
	return s.run(ctx, "", nil, true, sink)
}

// run is RunWith and Wake, one implementation (see both). For a wake text is
// empty until the results it takes are known, and it has no files.
func (s *Session) run(ctx context.Context, text string, files []fantasy.FilePart, wake bool, sink func(Event)) (Result, error) {
	if sink == nil {
		sink = func(Event) {}
	}
	m, changes, turnCtx, number, err := s.begin(ctx, wake)
	if err != nil {
		return Result{}, err
	}
	// A turn a person started — Run, which the engine admits for a submit, a
	// queue's drain or a send-now — starts the wake chain again (plan 033
	// P14, jobs.go): before anything of the turn, so a job result that
	// becomes ready while it runs is pending, for its next step boundary, and
	// not suspended. A wake never does.
	if !wake {
		s.subs.resetWakeChain()
	}
	// The turn's reservations of background results are settled once it has
	// ended, on every path — after the interrupted answer is saved (finish),
	// and on a return before the model was asked or a panic too — and before
	// the session is released; whoever is told a result is waiting again is
	// told once it has been, holding no lock.
	gave := false
	defer func() {
		if gave {
			s.subs.notifyPending(false)
		}
	}()
	defer s.end()
	defer func() { gave = s.subs.restoreTurn(number) }()

	// The entry the turn opens with records the turn's number (plan 028 §3.2,
	// P10): it is how a replay tells a prompt from a steer, and where a
	// resumed session's numbering continues from. A wake's is its results.
	user := store.MessageEntry{Model: m.id(), Effort: m.effort, Turn: number}
	var held []string
	var heldNames map[string]usageNames
	if wake {
		// Taken under the runner's lock now the session is claimed, owned by
		// the wake's first step (P47) before anything is sent; a prompt that
		// holds a job's result is one more wake in the chain (P14).
		b := s.subs.reserveWake(owner{turn: number, step: 1, wake: true})
		s.mu.Lock()
		if b == nil {
			// Nothing was waiting: no turn was, its number is not spent, and a
			// Replay is still in time. The session is still claimed, so no
			// other turn has begun.
			s.turns--
		} else {
			s.begun = true // a turn from here, as a Run's is from begin
		}
		s.mu.Unlock()
		if b == nil {
			return Result{}, ErrNothingPending
		}
		text, held, heldNames = b.text, b.ids, b.names
		user.SubagentUsage, user.SubagentResults = b.rows, true
	}

	if err := s.record(m, changes); err != nil {
		return Result{}, err
	}
	// The history the request replays, redacted: an entry written before the
	// session knew a key can hold one — a switch resolves keys mid-session,
	// and this turn may be the one that adopted them — and the replay would
	// send it to the model, the newly switched one included. The same places
	// are redacted as when a step is persisted (redactCalls, redactResults): a
	// tool call's arguments and a tool result's text, never the model's own
	// text or reasoning — and the text of an entry of background results,
	// which a child wrote (plan 026 §3.11), and of a compaction's summary
	// message, which the summarizer wrote from tool output among the rest
	// (plan 028 P30), never a person's prompt.
	//
	// The replacer is the session's live union, the keys Session.Redact
	// covers — the parent's, every registered child's, and every background
	// child's whose result is not yet delivered — not the turn's own (astra
	// r15, finding 1): a result committed before anyone knew a key, which a
	// background child learned since and the parent never did, would
	// otherwise go out whole while that child runs or its result waits. It is
	// a superset of the turn's redactor, and redacting more is never a leak.
	//
	// It leaves the transcript on disk as it was written; and with no key in
	// the history — every other turn of every other session — it changes
	// nothing at all, however many keys it covers, so the request's bytes,
	// and the provider's prefix cache, are what they would have been.
	//
	// Then the vision strip (plan 033 §3.5, P8): to a model that does not
	// accept images, every image the history holds — a person's attached one,
	// a tool's image result — goes as a placeholder, the same bytes on every
	// request to it; to one that does, the history is as it was.
	msgs, results := s.store.ContextWithResults(m.id())
	history := requestHistory(s.redactor(), msgs, results, m.r)
	// A prompt still held is an earlier turn's that produced nothing. It is
	// not in history, so this turn's request never sent it; written ahead of
	// this turn's answer, it would put in the transcript what the model never
	// saw.
	s.store.DiscardHeldUsers()
	// Byte for byte the message Fantasy builds from a Prompt and its Files;
	// the files are kept whatever the model, and the strip decides what is
	// sent of them (RunWith, call).
	user.Message = fantasy.NewUserMessage(text, files...)
	if err := s.store.AppendUser(user); err != nil {
		return Result{}, fmt.Errorf("harness: %w", s.tools.redactErr(err))
	}

	t := &turn{
		ctx:        turnCtx,
		store:      s.store,
		model:      m,
		sink:       sink,
		number:     number,
		maxRetries: s.providerRetries,
		calls:      calls{tools: s.tools},
		steers:     &s.steers,
		modes:      s.modes,
		logMode:    s.recordMode,
		subs:       s.subs,
		wake:       wake,
		held:       held,
		heldNames:  heldNames,

		turnFirstRequest:    true,
		segmentFirstRequest: true,
	}
	t.resetCalls(true) // Fantasy opens every step with OnStepStart; this is a defence
	if s.autoCompacts(m) {
		t.compactCheck = func() bool { return s.midTurnDue(m) }
	}
	// Every finished step is followed by what the session has spent (plan 028
	// §3.14) — in a session that is not a sub-agent (P33).
	if !s.child {
		t.spent = func(d StepDone) (Spent, []Diag) { return s.stepSpent(number, m, d) }
	}
	// The session's todo store reaches this turn's sink only through here
	// (todos.go, plan 023 §3.4): attach for the turn's whole life, detached
	// once Run returns, the same way modes and the steer box are handed a
	// fixed reference at the start rather than looked up each time. A
	// sub-agent has no todo list (plan 026 §3.2).
	if s.tools.todos != nil {
		defer s.tools.todos.attach(t.emitLocked)()
	}
	// And the session's asker tells this turn, and no other, of a plan the
	// person approved (asker.go).
	if s.tools.asker != nil {
		defer s.tools.asker.attach(t.planWasApproved)()
	}
	// And the session's sub-agent runner reports to this turn, and resolves a
	// child's model against this turn's, for as long as it runs (plan 026
	// §3.6, §3.9): a call's children report their lifecycle through the
	// turn's lock and their own events straight to its sink, and one made
	// after a SetModel mid-turn still starts from the model the turn — and
	// so the call — runs on, not the session's current one (panel CodeRabbit
	// 12). Detached once Run returns, by which time every call, and so every
	// child, has.
	if s.subs != nil {
		defer s.subs.attach(t)()
	}
	// From here Steer is accepted, and only from here: a prompt the store
	// refused above never became a turn, so there was nothing to steer into.
	t.steers.begin()
	// The pre-turn check (plan 028 §3.6) runs with the box open (P36): a
	// compaction can take a while, and what the person types meanwhile is
	// the turn's to take up — in its first request, once one ran, to a
	// summary or to a summarizer failure (compactedBeforeFirst, which
	// preTurnCompaction sets). The compaction is written ahead of the held
	// prompt, which goes out with the first step after it, and after a
	// summary the history is the store's again, from the summary on. The
	// prompt is weighed as it will be sent: its images estimated by their
	// size (messageTokens, P9), or their placeholders on a model that does
	// not accept them.
	compacted, err := s.preTurnCompaction(t, stripImages([]fantasy.Message{user.Message}, m.r.Vision, m.r.Name)[0])
	if err != nil {
		return t.stopBeforeRequest(err)
	}
	if compacted {
		history = s.rebuildHistory(t)
	}
	// The agent holds the turn's model behind the refusal gate (refusalGate,
	// plan 034 C4r2): every request Fantasy sends — a retry's included — asks
	// the refusal state first.
	agent := s.newAgent(refusalGate{LanguageModel: m.lm, t: t}, s.system, t.agentTools())

	// The segmented turn (plan 028 §3.11, owner decision 2): one turn is a
	// loop over segments, each one agent.Stream. A segment ends at a step
	// boundary when the step that just finished — persisted, and stopped
	// tool_use — left the context at the threshold (compactionDue, the
	// turn's third stop condition, beside the step limit and halted); the
	// loop, not finish, decides whether the turn goes on: it compacts, then
	// starts the next segment from the store, in the same turn, with an
	// empty prompt — the rebuilt history ends in the last step's tool
	// message, or in the summary message when there is no tail, both of
	// which Fantasy allows a prompt of "" after (agent.go:1247-1275).
	// Nothing is restarted after a segment that also ended by a save
	// failure, unusable call ids, the doom-loop guard, an approved plan, a
	// cancel or the step allowance (restartDue): those end the turn as they
	// always have.
	//
	// Overflow recovery (§3.12, D-08, P2) is decided here too, on the error a
	// segment returns, before finish ever sees it — finish would persist the
	// failed request's partial answer and write the held prompt with it. A
	// request the provider refused as too large for the window, once per
	// turn and never suppressed (overflowRecovers): the failed request is
	// settled and discarded (failedRequest, §3.11 item 5), the context is
	// compacted in the text form (reason overflow, §3.8 item 5, P17), and
	// the next segment starts from the summary, with the turn's prompt sent
	// again iff no append of the turn has written it yet — a first request
	// that overflowed; after a step the prompt is in the summary — and the
	// steers, reminder and results the failed request carried, uncommitted,
	// re-placed after it (§3.11 item 6). A second overflow, a compaction
	// that failed, or a context with nothing stored to compact — a new
	// session's first request, whose prompt alone is too large — fails the
	// turn with ErrContextTooLarge; a cancel during the compaction ends it
	// cancelled, and one that cannot be written stops it (P5), as between
	// any two segments.
	//
	// The prompt's images (plan 033 §3.5) go wherever its text goes: sent
	// again with it after an overflow, and after a restart — whose prompt is
	// "" — never, since the stored history holds the message, files and all,
	// and the strip sends it as the first request did.
	prompt, promptFiles := text, files
	recovered := false
	for {
		res, err := agent.Stream(turnCtx, t.call(prompt, promptFiles, history))
		switch {
		case t.refusedRequest(err):
			// A key learned since the last boundary is in every request the
			// turn would send (refusingNow): the request was not sent.
			return t.stopBeforeRequest(err)
		case t.restartDue(err):
			// Between requests: the completed step's call state is retired and
			// nothing is outstanding, so a cancel here — during the summarizer —
			// persists nothing more (P1), and a compaction that cannot be
			// written stops the turn as a failed step save does (P5).
			if err := s.midTurnCompaction(t); err != nil {
				return t.stopBeforeRequest(err)
			}
			prompt, promptFiles = "", nil
		case !recovered && s.overflowRecovers(t, err):
			recovered = true
			held, sent := t.failedRequest()
			if cerr := s.overflowCompaction(t, sent); cerr != nil {
				var saveErr *errCompactionSaveFailed
				// A summarizer that found the session refusing (compactRefused)
				// stops the turn as the refusal, between requests.
				if errors.As(cerr, &saveErr) || turnCtx.Err() != nil || errors.Is(cerr, ErrStoredKeyFrozen) {
					return t.stopBeforeRequest(cerr)
				}
				// The summarizer failed (its failure entry is written): the
				// turn fails with the overflow, between requests — the failed
				// request is settled already, and nothing of it is
				// persisted.
				return t.finish(res, err)
			}
			prompt, promptFiles = "", nil
			if held {
				prompt, promptFiles = text, files
			}
		default:
			return t.finish(res, err)
		}
		history = s.rebuildHistory(t)
		t.newSegment()
	}
}

// overflowRecovers reports whether err, the error a segment's agent.Stream
// returned, is an overflow run recovers from by compacting (plan 028 §3.12):
// the provider refused the request as too large for the model's window
// (overflowed), and the context holds something stored to compact — a new
// session whose first request overflowed has nothing, and fails at once, as
// it always has (§3.8 item 5, R2-9). It is asked once per turn at most: run
// recovers once. It holds no lock of the turn's.
func (s *Session) overflowRecovers(t *turn, err error) bool {
	if !t.overflowed(err) {
		return false
	}
	msgs, _ := s.store.ContextWithResults(t.model.id())
	return len(msgs) > 0
}

// overflowCompaction is overflow recovery's compaction (plan 028 §3.12): reason
// overflow — so the text form (§3.8 item 5, P17), the aligned request being
// the one that just overflowed — recorded as the turn it is in, on the
// turn's own model, run with no lock of the turn's held, as the mid-turn
// one is (midTurnCompaction). An unknown window's text form is budgeted by
// sent, the estimate of the turn's request that overflowed (failedRequest,
// review r1-c12), not by the aligned summarizer request, which never went
// out and holds neither the prompt nor what the request carried. It is never
// suppressed, and a summary switches automatic compaction on or off by what
// it left, as any compaction's does (compacted). Once it has run — anything
// but nothing to compact — the turn's overflow error says it compacted
// (overflowCompacted). The error is compact's: a summarizer failure, whose
// failure entry is written, a cancel, or *errCompactionSaveFailed (P5); run
// triages it.
func (s *Session) overflowCompaction(t *turn, sent int64) error {
	res, err := s.compactOn(t.ctx, t.model, t.model.r, true, sent, t.number, store.CompactionOverflow, "", "", t.emitLocked)
	if !errors.Is(err, store.ErrNothingToCompact) {
		t.mu.Lock()
		t.overflowCompacted = true
		t.mu.Unlock()
	}
	if err == nil {
		s.compacted(t.model, res)
	}
	return err
}

// rebuildHistory is the history the next request replays, rebuilt from the
// store — after a compaction, from its summary on — redacted and stripped of
// images for the turn's model as run's first build is (see there): a prompt's
// images come back from the store here after a restart, and go out as the
// first request sent them. It also fixes, for the segment about to start, what
// the retained history says the model was last reminded of (retainedReminder,
// plan 028 §3.11 table): the variant of the last reminder entry among the
// context's steps, which a restart's first request decides its own reminder
// by. It holds no lock of the turn's; the turn is between requests.
func (s *Session) rebuildHistory(t *turn) []fantasy.Message {
	msgs, results := s.store.ContextWithResults(t.model.id())
	history := requestHistory(s.redactor(), msgs, results, t.model.r)
	retained := lastReminderVariant(s.store.Steps(t.model.id()))
	t.mu.Lock()
	t.retainedReminder = retained
	t.mu.Unlock()
	return history
}

// begin claims the session for one turn: it refuses when closed or busy, or
// in the refusal state a stored key inside the frozen prompt put it in
// (ErrStoredKeyFrozen), fixes the model the turn runs on — and the redactor,
// taking up one a switch resolved or LearnKeys prepared while the turn before
// it ran (toolset.adopt), so a turn redacts everything it reports and persists
// with the same one — works out which switches the transcript has not been
// told about, numbers the turn (its tool calls' ids start with it), and
// registers the turn's cancel func before the lock is released, so a Close
// from then on finds it (crush's order). A Run's turn has begun from here, so a Replay is too late; a
// wake's only once it has found results to take (run).
func (s *Session) begin(ctx context.Context, wake bool) (model, []func(*store.Store) error, context.Context, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return model{}, nil, nil, 0, ErrClosed
	case s.running:
		return model{}, nil, nil, 0, ErrInTurn
	}
	// No turn is running here, so this is the one point at which changing the
	// session's redactor cannot cut across a step. It is also where a session
	// that learned a stored key inside its frozen prompt refuses (plan 031
	// §3.8, r2-2): before the turn is numbered or claimed, so a refused Run,
	// Compact or Wake sends, writes and emits nothing.
	if err := s.tools.adopt(); err != nil {
		return model{}, nil, nil, 0, err
	}
	m := s.cur
	// The turn's tools are told whether its model accepts images, and its
	// name (tool.Env.Vision, plan 033 §3.5) — here, with no call running, as
	// the redactor is adopted: so every call of the turn sees the one model
	// it runs on, a /model switch during it is taken up by the next turn's
	// calls, and a sub-agent, whose turns begin here on its own session,
	// tells its calls of its own model, never its parent's. Read returns an
	// image only when the model accepts one, and nothing strips one from the
	// turn's own steps (stripImages).
	s.tools.d.SetVision(m.r.Vision, m.r.Name)
	// A switch and a switch back before this turn leave nothing to record;
	// several switches record only the last. A change held for a turn that
	// then produced nothing stays held in the store, and a later change of
	// the same kind replaces it there.
	var changes []func(*store.Store) error
	if id := m.id(); id != s.logged.model {
		changes = append(changes, func(st *store.Store) error { return st.AppendModelChange(id) })
	}
	if effort := m.effort; effort != s.logged.effort {
		changes = append(changes, func(st *store.Store) error { return st.AppendEffortChange(effort) })
	}

	// A cancel cause, so Close can tell a tool the session is closing
	// (tool.ErrClosing) rather than that the user stopped the turn.
	turnCtx, cancel := context.WithCancelCause(ctx)
	s.turns++
	s.running, s.cancel, s.done = true, cancel, make(chan struct{})
	if !wake {
		s.begun = true
	}
	return m, changes, turnCtx, s.turns, nil
}

// record hands the turn's switches to the store and, only once all of them
// are there, marks m — the turn's model and effort, not whatever a SetModel
// since begin made current — as what the transcript was last told. A switch
// the store refused stays unlogged, so the next turn hands it over again.
func (s *Session) record(m model, changes []func(*store.Store) error) error {
	for _, c := range changes {
		if err := c(s.store); err != nil {
			return fmt.Errorf("harness: %w", s.tools.redactErr(err))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// The mode is left alone: it is recorded at the step boundary that tells
	// the model about it, which is not this one (recordMode).
	s.logged.model, s.logged.effort = m.id(), m.effort
	return nil
}

// recordMode hands the store a mode_change when mode is not what the
// transcript was last told, and marks it held once the store has taken it —
// held or written, which is what logged means for the model and the effort
// too. The turn calls it as it appends the step whose request announced the
// mode, so the entry is held with that step's output and lands where the
// change became visible in the conversation (plan 023 §3.1). A store that
// refuses it stays untold, as a refused model change does.
func (s *Session) recordMode(mode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logged.mode == mode {
		return nil
	}
	if err := s.store.AppendModeChange(mode); err != nil {
		return fmt.Errorf("harness: %w", s.tools.redactErr(err))
	}
	s.logged.mode = mode
	return nil
}

// end releases the session after a turn and wakes a Close waiting on it. The
// steer box is shut here too: the turn shuts it as it finishes (settleSteers),
// and this catches a Run that returned before it ever opened one.
func (s *Session) end() {
	s.steers.close()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel(nil) // releases the turn context's resources
	close(s.done)
	s.running, s.cancel, s.done = false, nil, nil
}

// turn is one Run's state.
//
// Fantasy calls the stream callbacks, OnToolCall and OnStepFinish on the
// goroutine that called Stream, but it runs tools — and calls OnToolResult —
// on goroutines of its own, up to five at once, and a tool's progress
// arrives on the dispatcher's (plan 019 §2.4). So everything a callback
// touches is guarded by mu, and the sink is called only while mu is held:
// the sink keeps H1's single-caller contract. Steps do not overlap: Fantasy
// waits for every tool before it finishes a step.
type turn struct {
	ctx    context.Context // the turn's: its cancel is the turn's
	store  *store.Store
	model  model
	sink   func(Event)
	number int // the turn's number in the session, from 1

	mu sync.Mutex
	// ended is set as Run returns: nothing reaches the sink after it, not
	// even a progress snapshot a tool goroutine delivers late.
	ended bool

	// The deltas streamed since the step began: what the user has seen of an
	// answer that may never finish.
	text, reasoning strings.Builder
	// streamed is the step's stream once it has finished (OnStreamFinish):
	// its finish, usage and metadata, nil before. The request is billed
	// then, before Fantasy dispatches the step's tools, so a step a cancel
	// cuts short during a tool still carries what it spent (synthesizeStep).
	// It goes with the deltas.
	streamed *fantasy.Response

	step       int           // the step streaming or last finished, from 1
	stepStart  time.Time     // when its request went out (a retry's, after the backoff)
	firstToken time.Duration // from stepStart to its first text, thinking or tool call; 0 before
	retries    int           // the step's retries so far
	// totalRetries is every retry the turn has made, and maxRetries the budget
	// of each of its steps (Options.ProviderRetries).
	totalRetries int
	maxRetries   int

	stepped bool   // a step finished
	stop    string // that step's stop reason
	refusal string // that step's refusal category, when stop is StopRefusal (refusalOf)
	usage   Usage  // that step's usage
	saveErr error  // the first failed append of a finished step
	badIDs  bool   // a step's tool calls had an unusable provider id (ErrBadToolCalls)
	// refused says a step boundary found the session in its refusal state
	// (ErrStoredKeyFrozen, plan 031 §3.8): a key learned while the turn ran,
	// by whatever path, is inside what every request of it sends, so the turn
	// sends no request after that boundary and ends with the refusal (plan
	// 034 C4r, r9 #7a; refusingNow).
	refused bool

	calls // this step's tool calls (toolbridge.go)

	loop doomLoop // the doom-loop guard's count, across the turn's steps (doomloop.go)

	// planApproved is set when the person approved the plan exit_plan_mode
	// presented (planWasApproved): the turn ends with that step, as end_turn,
	// and every call the model placed after the asking one in the step is refused
	// (plan 023 §3.4, D-51).
	planApproved bool
	approvedAt   int // the asking call's place in its step (toolCall.order)

	// compactedBeforeFirst says a pre-turn compaction ran (plan 028 §3.6,
	// R2-2) — to a summary or to a summarizer failure, the turn going on
	// either way (preTurnCompaction): the steers accepted while it did are
	// taken up at the turn's first request, which otherwise takes none
	// (prepareStep).
	compactedBeforeFirst bool

	// The segmented turn's state (plan 028 §3.11; run's loop). Fantasy numbers
	// the steps of one Agent.Stream from 0, and a turn may run several
	// (segments), so what each consumer of that number uses is spelled out in
	// §3.11's table: step is global — stepBase + n + 1, stepBase being the
	// requests started in earlier segments, finished or not (R2-1), so no tool
	// id, StepDone or reservation owner repeats across a restart;
	// turnFirstRequest is true until the turn's first request goes out
	// (stepStarted) — a pre-turn compaction does not clear it — and
	// segmentFirstRequest at each segment's first; between says the turn is
	// between requests — the completed step's call state retired, nothing
	// outstanding — so an ending there persists nothing more (P1).
	//
	// compactCheck is the mid-turn check (midTurnDue), asked under mu at the
	// end of a saved tool_use step; nil when the session never compacts on
	// its own. compactDue is its answer for the step just finished, which the
	// stop condition compactionDue reports; stepStarted clears it. spent is
	// what a finished step reports after its StepDone (Session.stepSpent,
	// spend.go): the step noted when no append wrote it, and the Spent it
	// leaves, with the diags it reports after it; nil for a sub-agent, which
	// reports none (plan 028 P33). total is
	// every StepDone's usage summed over every segment, what a completed or
	// limited turn returns (R3-3) — never one call's TotalUsage.
	// retainedReminder is the variant of the last reminder entry in the
	// history a restart replays (rebuildHistory), "" for none, which its
	// first request's reminder is decided by (reminders.go, restartReminder)
	// — apart from a reminder carried uncommitted, which decides differently
	// (carriedReminder, R4-1).
	//
	// userWritten says an append of the turn has written its own user entry,
	// which the store holds from run's AppendUser until the first append,
	// whichever it is (wrote): the overflow restart sends the prompt again
	// only while it has not (§3.12).
	//
	// request is the input of the request prepareStep last prepared, as it
	// went out, which an overflow's compaction is budgeted by (requestTokens,
	// review r1-c12); overflowCompacted says the turn compacted for an
	// overflow (§3.12) — the compaction ran, to a summary or to a failure —
	// so the ErrContextTooLarge it may still end with says "even after
	// compacting" (classify, C9c item 4).
	compactCheck        func() bool
	spent               func(StepDone) (Spent, []Diag)
	compactDue          bool
	stepBase            int
	turnFirstRequest    bool
	segmentFirstRequest bool
	between             bool
	total               Usage
	retainedReminder    string
	userWritten         bool
	request             []fantasy.Message
	overflowCompacted   bool

	// Interject's steers, spliced into every step's messages from the one that
	// first saw them (steer.go, plan 019 §3.10). steers is the session's box,
	// which has its own lock; spliced and written are this turn's, under mu.
	steers  *steerbox
	spliced []splice // the steers taken up, in order, each at a fixed index
	written int      // how many of spliced an append has written

	// The background sub-agents' results this turn delivers (delivery.go,
	// plan 026 §3.11): subs is the session's runner, nil for a sub-agent's;
	// wake says the turn is a wake, whose prompt is results; internal are the
	// parts of results its steps took up, a collection of their own and never
	// the steer box's; held are the results a wake was started with, which
	// its user entry carries, heldNames the names its rows give their usage
	// (batch.names), and heldWritten says an append has written it. Under
	// mu, but for the fixed ones.
	subs        *subagents
	wake        bool
	internal    []internalPart
	held        []string
	heldNames   map[string]usageNames
	heldWritten bool

	// The mode's reminders (reminders.go, plan 023 §3.3): modes is the
	// session's box, which has its own lock; the rest is this turn's, under
	// mu. reminders is a collection of its own — never spliced, never
	// emitted — and pending is the one composed for the step about to go out.
	// Each is written, as its variant, with the first finished step's append
	// after it (plan 028 §3.15) — never with an interrupted save
	// (reminders.go); remWritten counts those an append has written.
	//
	// carried and sent are the two halves of announcing a mode. carried is the
	// mode this turn's reminders already speak for, from the moment one is
	// composed: every later request of the turn carries it, so the turn never
	// composes it twice. sent is that mode once a request carrying it has
	// really gone out, and it is what the step that persists output records —
	// in the transcript (modeChangeHeld) and as what the model has been told
	// (modeHeard).
	modes      *modes
	logMode    func(mode string) error
	reminders  []reminder
	remWritten int
	pending    pendingReminder
	hasPending bool
	carried    string
	sent       string
}

// redactor is the session's, as it is now — fixed for the whole turn, since
// only a turn's start adopts a new one (toolset.adopt): everything the turn
// reports and writes down is redacted with the same one. The history it
// replays is redacted with a superset of it, the session's live union (run).
func (t *turn) redactor() *redact.Replacer { return t.tools.redactor() }

// emit hands ev to the sink unless the turn has ended. mu is held.
func (t *turn) emit(ev Event) {
	if !t.ended {
		t.sink(ev)
	}
}

// emitLocked is emit for a caller outside toolbridge.go's callbacks that
// does not already hold mu: the session's todo store (todos.go), whose own
// lock wraps a call to this one so that a mutation and its event are one
// critical section from the store's side too (plan 023 §3.4). It takes and
// releases mu itself, so a caller must not already hold it.
func (t *turn) emitLocked(ev Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.emit(ev)
}

// call is the turn's request. MaxOutputTokens, effort, headers
// (requestHeaders) and retries are per call; the system prompt and the tools
// are the agent's.
//
// A prompt with files (RunWith, plan 033 §3.5) is not handed over as Prompt
// and Files: its message — the one the transcript keeps — goes at the end of
// Messages as the vision strip leaves it for the turn's model, with Prompt ""
// (Fantasy then appends nothing, and allows that after a user message,
// agent.go:1247-1275). To a model that does not accept images the message
// sent is its text and a placeholder part per image, which Prompt and Files
// cannot express; and one path for every model keeps what goes out the strip
// of what is stored, byte for byte, so the next request's replay of it is the
// same bytes (cache equality). The list Fantasy builds — system, history,
// prompt — and so every index prepareStep places a steer, a reminder or a
// result at, is the same either way.
func (t *turn) call(text string, files []fantasy.FilePart, history []fantasy.Message) fantasy.AgentStreamCall {
	if len(files) > 0 {
		user := stripImages([]fantasy.Message{fantasy.NewUserMessage(text, files...)}, t.model.r.Vision, t.model.r.Name)[0]
		text, history = "", append(slices.Clip(history), user)
	}
	c := fantasy.AgentStreamCall{
		Prompt:          text,
		Messages:        history,
		ProviderOptions: requestOptions(t.model, t.store.ID()),
		Headers:         requestHeaders(t.model.r, t.store.ID()),
		MaxRetries:      &t.maxRetries,
		// The step allowance is the turn's, not the segment's (plan 028
		// §3.11 item 8): a segment may make what earlier ones left of it.
		StopWhen: []fantasy.StopCondition{fantasy.StepCountIs(maxSteps - t.stepBase), t.halted, t.compactionDue},

		PrepareStep: t.prepareStep,
		OnStepStart: t.stepStarted,
		OnTextDelta: func(_, delta string) error {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.firstOutput()
			t.text.WriteString(delta)
			t.emit(TextDelta{Text: delta})
			return nil
		},
		// A reasoning block's first part may already carry text.
		OnReasoningStart: func(_ string, r fantasy.ReasoningContent) error {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.firstOutput()
			if r.Text != "" {
				t.reasoning.WriteString(r.Text)
				t.emit(ThoughtDelta{Text: r.Text})
			}
			return nil
		},
		OnReasoningDelta: func(_, delta string) error {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.firstOutput()
			t.reasoning.WriteString(delta)
			t.emit(ThoughtDelta{Text: delta})
			return nil
		},
		// Every callback returns nil: each is only a report, and an error
		// from one fails the step (from OnToolCall, the step's tools are
		// never run).
		OnStreamFinish:   t.streamFinished,
		OnToolInputStart: t.toolInputStart,
		OnToolCall:       t.toolCall,
		OnToolResult:     t.toolResult,
		OnRetry:          t.retry,
		OnStepFinish:     t.stepFinished,
	}
	if n := t.model.r.MaxOutputTokens; n > 0 {
		ceiling := int64(n)
		c.MaxOutputTokens = &ceiling
	}
	return c
}

// requestHeaders are the HTTP headers every request on r's model carries
// beyond its driver's own (fantasy.AgentStreamCall.Headers, which Fantasy
// hands to each step's call): for the ChatGPT plan's driver, session-id, the
// session's id (plan 033 §3.9, P18). The route derives its prompt-cache
// affinity from that header — the spike saw 0 of 3,054 tokens cached on a
// repeat without it and 2,816 with it — and replaces a prompt_cache_key, so
// the header is how a session's turns, its steps and its summaries share a
// cache. A sub-agent child sends its own id: its prompt's prefix is not its
// parent's.
//
// Every other driver gets none (nil): Fantasy's OpenAI-compatible client sends
// whatever headers a call carries, and a session's id is nothing another
// provider asked for — and a request change there is the eval's to measure
// first (D-69). The openai-responses driver gets the session's id in its body
// instead, as prompt_cache_key (requestOptions).
func requestHeaders(r modeltable.Resolved, sessionID string) map[string]string {
	if r.Driver != modeltable.DriverChatGPT || sessionID == "" {
		return nil
	}
	return map[string]string{"session-id": sessionID}
}

// requestOptions are the provider options every request on m carries, set
// wherever requestHeaders are: m's effort options and, for the
// openai-responses driver, the session's id as the request's prompt cache
// key — that route caches nothing without one (plan 047 D12, P20, MR-6) —
// in a fresh copy for each call (llm.WithCacheKey), built for a model with no
// effort too, so m's own options, which a turn, its summaries, its side
// questions and its sub-agents' models are built from, are never changed. A
// sub-agent child sends its own id, as it does session-id. Every other driver
// gets m's options as they are.
func requestOptions(m model, sessionID string) fantasy.ProviderOptions {
	return llm.WithCacheKey(m.r, m.effortOpts, sessionID)
}

// halted is the turn's own stop condition, checked after every step
// alongside the step limit: a save failed (Fantasy ignores OnStepFinish's
// error, so without it the turn would go on paying for steps, and a tool
// changing files, that the transcript cannot hold), a step's call ids were
// unusable, the doom-loop guard refused a fifth identical call (plan 019
// §3.7), or the turn was cancelled — a cancel during tools lets their step
// finish, and no request may follow it.
//
// The guard's step ends with tool results the model never gets to read, so
// finish turns its tool_use into max_turn_requests, as it does for the step
// limit.
//
// An approved plan stops the turn here too (plan 023 §3.4): Fantasy joins
// every tool of the step, builds the step and runs OnStepFinish before it
// asks this, so by now the approval is recorded, the step — exit_plan_mode's
// call and its result — is persisted, and the only thing left to prevent is
// the next request. It is not done through a result's StopTurn, which the
// dispatcher clears on anything a tool returns and which would leave the
// step's tool_use to be read as a turn that ran out of requests.
func (t *turn) halted([]fantasy.StepResult) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.refusingNow() || t.saveErr != nil || t.badIDs || t.loop.stopped || t.planApproved || t.ctx.Err() != nil
}

// refusingNow is the refusal state checked at a step boundary — after a step
// (halted), before a request (prepareStep), before a segment's or an
// overflow's compaction (restartDue, overflowed) — and before every request
// Fantasy sends, a retry's included (refusalGate, retry; plan 034 C4r2), and
// remembered for the turn (refused). begin refuses a turn in that state before
// anything is sent; this is the defence in depth for a key learned while the
// turn runs (plan 034 C4r, r9 #7a): the native adapter learns a reload's keys
// only when no turn holds the session, but a key learned mid-turn by any path
// — a stored key, a sign-in's token — that is inside the frozen prompt, the
// tools or the plan path is in every request the turn would still send, so
// none is sent after the boundary that sees it, and the turn ends with the
// refusal (finish, stopBeforeRequest). A turn a test built with no toolset is
// never refusing. mu is held.
func (t *turn) refusingNow() bool {
	if !t.refused && t.tools != nil && t.tools.refusing.Load() {
		t.refused = true
	}
	return t.refused
}

// compactionDue is the segmented turn's stop condition (plan 028 §3.11 item
// 1), checked after every step beside halted: the step just finished was
// persisted, stopped tool_use, and left the context at the threshold
// (stepFinished, midTurnDue). It ends the segment, not the turn: run's loop
// compacts and starts the next one (restartDue).
func (t *turn) compactionDue([]fantasy.StepResult) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.compactDue
}

// restartDue decides, once a segment's agent.Stream has returned err,
// whether run starts another segment (plan 028 §3.11 items 2, 3): only when
// the segment ended by compactionDue and by nothing else — not a failure of
// the stream, a save failure, unusable call ids, the doom-loop guard, an
// approved plan, a cancel, or the step allowance, each of which ends the turn
// as it always has (finish). When it does, it retires the completed step's
// call state — the step is persisted, and every call of it settled
// (stepResults) — marks the turn between requests, and counts the segment's
// requests into stepBase, so the next segment's numbering carries on from
// the last request started (the consumer table's global step; R2-1 counts a
// request that started and never finished the same way, failedRequest).
func (t *turn) restartDue(err error) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil || !t.compactDue {
		return false
	}
	// refusingNow first: the compaction's summarizer request sends the frozen
	// prompt too.
	if t.refusingNow() || t.saveErr != nil || t.badIDs || t.loop.stopped || t.planApproved || t.ctx.Err() != nil || t.step >= maxSteps {
		return false
	}
	t.resetCalls(true)
	t.resetDeltas()
	t.between = true
	t.stepBase = t.step
	return true
}

// overflowed reports whether err, the error a segment's agent.Stream
// returned, is the provider refusing the request as longer than the model's
// context window — classified as finish classifies it (classify), so a
// retried step's last error, a *fantasy.ProviderError and the wrapper's
// *llm.MidStreamError, an overflow after output began, are judged alike
// (IsContextTooLarge) — and nothing else ended the turn: not a cancel, which
// is a cancel whatever error it surfaced as, and none of the conditions that
// forbid a restart (restartDue; they end a segment before a request fails,
// so this is a defence), the step allowance included — the request that
// failed was a request, and one past the allowance is never sent.
func (t *turn) overflowed(err error) bool {
	if err == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.refusingNow() || t.ctx.Err() != nil || t.saveErr != nil || t.badIDs || t.loop.stopped || t.planApproved || t.step >= maxSteps {
		return false
	}
	return errors.Is(classify(err, t.model.r), ErrContextTooLarge)
}

// classify is the turn's failure as the session returns it: classify on the
// turn's model, and an overflow marked Compacted when the turn compacted for
// one (overflowCompacted, §3.12) — then it failed even after compacting;
// otherwise nothing was compacted for it and the request alone is too large
// (C9c item 4). mu is held.
func (t *turn) classify(err error) error {
	cerr := classify(err, t.model.r)
	var pe *ProviderError
	if t.overflowCompacted && errors.As(cerr, &pe) && pe.kind == ErrContextTooLarge {
		pe.Compacted = true
	}
	return cerr
}

// failedRequest is the failed-request transition (plan 028 §3.11 item 5,
// R2-1, R3-1): what run does, before the overflow's compaction, with a
// request that ended without OnStepFinish. Its announced calls are settled
// as not run, so every ToolStarted has its ToolFinished and the dispatcher
// holds nothing of them; its partial text and reasoning are dropped from the
// deltas — the user saw them stream, and the compaction that follows closes
// that stream (a child's observer drops them there too, childObserver) — so a
// later interrupted save holds the replacement's own alone; it counts toward
// stepBase, as a request started, so no id or StepDone number of it is ever
// used again; and nothing of it is persisted. The turn is between requests
// from here, as at a mid-turn boundary: a cancel during the compaction
// persists nothing, and the steers it drained, the reminder it carried and
// the background results it reserved — none written by an append — are
// carried into the next segment by newSegment, their reservations kept.
//
// held reports whether the turn's own user entry is still held by the store:
// no append of the turn has written it (wrote), so the failed request was
// the turn's first to carry it, and the next segment sends the prompt again.
// sent is the failed request's own estimate (requestTokens): what the
// provider refused, held prompt and carried splices included, which the
// compaction's text form is budgeted by when the window is unknown (§3.8
// item 5, review r1-c12).
func (t *turn) failedRequest() (held bool, sent int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	sent = t.requestTokens()
	t.settleCalls(incomplete)
	t.resetCalls(true)
	t.resetDeltas()
	t.between = true
	t.stepBase = t.step
	return !t.userWritten, sent
}

// newSegment opens the next segment, once the compaction — or its failure —
// is recorded and the history rebuilt (plan 028 §3.11 items 4, 6): the
// turn is no longer between requests, the segment's first request is next,
// and the splices are what the rebuilt history does not hold. A steer, a
// reminder or a part of results is committed once a step's append wrote it,
// and a committed one is in the history now, so it is dropped from the
// lists; an uncommitted one — drained or reserved for a request that never
// completed, C12's overflow case — is kept, its reservation with it, to be
// re-placed at the new base's end by the segment's first prepareStep, and
// its Steered is never emitted again (it was, when it was taken up). The mode
// the segment's requests already announce is what the kept reminders say,
// or nothing: everything else is told for good, in the transcript (heard).
func (t *turn) newSegment() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.between = false
	t.segmentFirstRequest = true
	t.spliced, t.written = slices.Clone(t.spliced[t.written:]), 0
	t.reminders, t.remWritten = slices.Clone(t.reminders[t.remWritten:]), 0
	t.internal = slices.DeleteFunc(slices.Clone(t.internal), func(p internalPart) bool { return p.written })
	t.carried = ""
	for _, r := range t.reminders {
		t.carried = reminderVariants[r.variant].mode
	}
}

// replaceSplices puts every splice the segment carries over at the end of
// the segment's first base, at, keeping their order among themselves
// (spliceInto's, at a shared index). mu is held.
func (t *turn) replaceSplices(at int) {
	for i := range t.spliced {
		t.spliced[i].at = at
	}
	for i := range t.reminders {
		t.reminders[i].at = at
	}
	for i := range t.internal {
		t.internal[i].at = at
	}
}

// planWasApproved records that the person approved the plan. The session's
// asker calls it, on the tool goroutine that asked, before exit_plan_mode has
// its answer (asker.go).
//
// It also fixes which call asked, as a place in the step: the last of the
// calls running now. The asking call is one of them, and it is not Parallel,
// so Fantasy dispatches nothing after it until it returns — whatever else is
// running was placed before it. Every call placed after it is refused
// (runTool).
func (t *turn) planWasApproved() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.planApproved {
		return
	}
	t.planApproved = true
	for _, c := range t.list {
		if c.running && c.order > t.approvedAt {
			t.approvedAt = c.order
		}
	}
}

// stepStarted opens step n (from 0, the segment's own numbering): its
// number in the turn — global across segments (plan 028 §3.11 table) — its
// clock, and an empty set of tool calls. The step's request goes out next,
// so this is also where the reminder prepareStep composed for it becomes one
// the model will read (reminderSent) — for a turn whose context is still
// live, since Fantasy opens a step whether or not the request can be sent —
// and where the turn's, and the segment's, first request has gone out.
func (t *turn) stepStarted(n int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.step = t.stepBase + n + 1
	t.stepStart, t.firstToken, t.retries = time.Now(), 0, 0
	if t.sink != nil {
		t.emit(StepStarted{Turn: t.number, Step: t.step})
	}
	t.compactDue = false
	t.turnFirstRequest, t.segmentFirstRequest = false, false
	t.resetCalls(true)
	t.reminderSent()
	return nil
}

// firstOutput stamps the step's time to first token. mu is held.
func (t *turn) firstOutput() {
	if t.firstToken == 0 && !t.stepStart.IsZero() {
		t.firstToken = max(time.Since(t.stepStart), time.Nanosecond)
	}
}

// retry is OnRetry. A retry replays the step from the start and every
// callback fires again (plan 018 §2.4): what the failed attempt streamed is
// not part of the answer, and a call it began never arrives. Fantasy calls this
// on the goroutine that ran every callback of the attempt, and it starts no tool
// before a stream has ended, so nothing of the attempt can follow the Retrying,
// and none of its calls ran.
//
// A session found refusing here (refusingNow, plan 034 C4r2, r11 #2a) gets no
// retry: Fantasy would re-send the step's request as PrepareStep prepared it —
// its retry loop wraps the model's Stream alone, outside PrepareStep — and a
// key learned while the failed attempt was outstanding is inside it. The hook
// cannot stop Fantasy's loop (it returns nothing), so the refusal gate does:
// the retry's Stream is refused with ErrStoredKeyFrozen, sending nothing, once
// Fantasy's backoff has run out, and run ends the turn with it
// (refusedRequest). The failed attempt is settled as any retried one is, and
// no Retrying is announced: no retry follows.
func (t *turn) retry(err *fantasy.ProviderError, delay time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	discarded := t.text.Len() > 0 || t.reasoning.Len() > 0 || len(t.list) > 0
	var abandoned []string
	for _, c := range t.list {
		abandoned = append(abandoned, c.id)
	}
	t.resetDeltas()
	t.settleCalls(incomplete)
	t.resetCalls(false)
	if t.refusingNow() {
		return
	}
	t.retries++
	t.totalRetries++
	t.stepStart, t.firstToken = time.Now().Add(delay), 0
	t.emit(Retrying{
		Delay:     delay,
		Turn:      t.number,
		Step:      t.step,
		Attempt:   t.retries,
		Total:     t.totalRetries,
		Reason:    t.redactor().String(retryReason(err)),
		Discarded: discarded,
		Abandoned: abandoned,
	})
}

// refusalGate is the turn's model as its agent holds it (plan 034 C4r2, r11
// #2a): m.lm, whose Stream first asks the refusal state (refusingNow) and,
// with the session refusing, sends nothing and fails with ErrStoredKeyFrozen.
// prepareStep asks the same before each step's request; the gate asks it
// before every request Fantasy sends, which a step's retry is too (retry): a
// key learned while a request is outstanding that is inside what every
// request sends is in the retry's as well. Every other method is m.lm's.
//
// ErrStoredKeyFrozen is not one Fantasy retries — not a provider error, not a
// transport one — so the step ends with it, wrapped in Fantasy's RetryError,
// whose Unwrap is the last attempt's error, and run ends the turn with the
// refusal (refusedRequest, stopBeforeRequest). It holds no lock of its own:
// it takes the turn's for the one reading, and Fantasy calls Stream with none
// of the turn's held. A thin adapter over Fantasy's LanguageModel, nothing
// more (the harness's Fantasy coupling stays at its edges).
type refusalGate struct {
	fantasy.LanguageModel
	t *turn
}

func (g refusalGate) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	g.t.mu.Lock()
	refusing := g.t.refusingNow()
	g.t.mu.Unlock()
	if refusing {
		return nil, ErrStoredKeyFrozen
	}
	// The turn takes back what a failed attempt streamed (retry), so a failure
	// after output may be sent again.
	return g.LanguageModel.Stream(llm.WithRetraction(ctx), call)
}

// retryReason is a retried failure on one line.
func retryReason(err *fantasy.ProviderError) string {
	if err == nil {
		return "the request failed before the provider answered"
	}
	msg := err.Message
	if msg == "" {
		msg = err.Title
	}
	msg = oneLine(msg, maxMessageBytes)
	switch {
	case err.StatusCode == 0:
		return msg
	case msg == "":
		return "HTTP " + strconv.Itoa(err.StatusCode)
	}
	return "HTTP " + strconv.Itoa(err.StatusCode) + ": " + msg
}

// streamFinished keeps the step's finished stream (turn.streamed) for a step
// cut short before it finishes: a finished one reports its own.
func (t *turn) streamFinished(usage fantasy.Usage, finish fantasy.FinishReason, meta fantasy.ProviderMetadata) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.streamed = &fantasy.Response{FinishReason: finish, Usage: usage, ProviderMetadata: meta}
	return nil
}

// stepFinished persists a finished step (the store writes the held user
// entries with the first) and forgets the deltas, which the step now holds;
// see Run. Fantasy ignores a callback's error here, so a failed append is
// kept for halted and Run.
func (t *turn) stepFinished(step fantasy.StepResult) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	text, reasoning := t.text.String(), t.reasoning.String()
	t.resetDeltas()
	t.stepped = true

	assistant, ok := assistantOf(step.Messages)
	if (!ok || !hasText(assistant)) && text != "" {
		assistant, ok = withStreamed(assistant, reasoning, text), true
	}
	open := openCalls(assistant)
	t.stop = stepStop(step.FinishReason, len(open))
	t.refusal = refusalOf(t.stop, step)
	t.usage = *store.UsageOf(step.Usage)
	t.total = addUsage(t.total, t.usage)
	done := t.stepDone(step)
	// What the step's sub-agents spent, a row per model (plan 026 §3.7): on
	// the step's tool entry below, and on its StepDone whatever becomes of the
	// append — a step refused for its ids or whose save fails is persisted
	// nowhere, and the report is then the only record (panel P40). A
	// background result an agent_output call read is not among them: it is
	// given back unless this append writes the call's result, and would then
	// be counted again by whatever delivers it (§3.11).
	done.SubagentUsage = subagentUsage(t.list, nil)

	results, bad, answered := t.stepResults(step, open)
	if bad {
		t.badIDs = true
		t.emit(Diag{Kind: DiagBadToolCalls, Fields: map[string]string{
			"step": strconv.Itoa(t.step), "calls": strconv.Itoa(len(open)),
		}})
		t.stepReport(done)
		return nil
	}
	if ok {
		entry := store.MessageEntry{
			Message:    redactCalls(t.redactor(), assistant),
			Model:      t.model.id(),
			Effort:     t.model.effort,
			Usage:      store.UsageOf(step.Usage),
			StopReason: t.stop,
		}
		var toolEntry *store.MessageEntry
		var todos todoMark
		if results != nil {
			// The children's usage rides on the entry that holds their results,
			// each row priced by its own model; the entry itself is stamped with
			// the parent's model and carries no plain usage, which that model's
			// rate would price (plan 026 §3.7). A background result's rides on
			// it when an agent_output call's own result here delivers it
			// (§3.11).
			writes := func(c *toolCall) bool { return slices.Contains(answered, c) }
			toolEntry = &store.MessageEntry{Message: redactResults(t.redactor(), *results), Model: t.model.id(), Effort: t.model.effort,
				SubagentUsage: subagentUsage(t.list, writes)}
			todos = t.todosOn(toolEntry)
		}
		// The mode this step's request announced is handed over first, so the
		// store writes the mode_change ahead of this step's own entries
		// (reminders.go), and it is only ever handed over for a step there is
		// something to append with.
		t.modeChangeHeld()
		// The steers no step has written yet lead the append: this is the
		// first step that could write them, and the transcript then holds
		// them exactly where this step's request had them — and so do the
		// background results the step's requests carried (§3.11), and the
		// reminders, as their variants (plan 028 §3.15).
		leading, lead := t.leadingEntries()
		ids, err := t.store.AppendStepLed(leading, entry, toolEntry)
		switch {
		case err == nil:
			t.written, t.remWritten = len(t.spliced), len(t.reminders)
			t.wrote(ids, lead, toolEntry != nil, answered)
			t.todosWritten(todos)
			done.Saved, done.Entries = true, ids
			// The conversation now holds the step the model read the notice
			// in, so the mode is told for good (plan 023 §3.3).
			t.modeHeard()
			// The mid-turn check (plan 028 §3.6, §3.11 item 1), once the step
			// is persisted and only for one the model is not done with: a
			// final step never compacts mid-turn. Fantasy asks the stop
			// conditions right after this callback, and compactionDue answers
			// with this.
			if t.stop == StopToolUse && t.compactCheck != nil {
				t.compactDue = t.compactCheck()
			}
		case errors.Is(err, store.ErrNoOutput): // thinking alone: nothing to persist
		default:
			if t.saveErr == nil {
				t.saveErr = err
			}
			done.SaveError = t.redactor().String(err.Error())
			t.emit(Diag{Kind: DiagSaveFailed, Fields: map[string]string{"step": strconv.Itoa(t.step), "error": done.SaveError}})
		}
	}
	t.stepReport(done)
	return nil
}

// stepReport emits a finished step's StepDone and, in a session that is not
// a sub-agent, the Spent it leaves right after it (plan 028 §3.14): a step no
// append wrote — a failed save, ids refused, nothing to write — is noted as
// observed and unsaved first, so the session's spend still counts it — and
// the diags that Spent reports, after it (DiagLongContextMalformed). mu is
// held; spent takes the session's and the store's locks under it, as the
// mid-turn check does (midTurnDue).
func (t *turn) stepReport(done StepDone) {
	t.emit(done)
	if t.spent != nil {
		sp, diags := t.spent(done)
		t.emit(sp)
		for _, d := range diags {
			t.emit(d)
		}
	}
}

// stepDone is the StepDone for step, with its persistence outcome still to
// fill in. mu is held.
func (t *turn) stepDone(step fantasy.StepResult) StepDone {
	id := t.model.id()
	raw, ok := llm.RawFinish(step.ProviderMetadata)
	if !ok {
		raw = step.FinishReason // nothing normalized it
	}
	return StepDone{
		Step:             t.step,
		Provider:         id.Provider,
		Model:            id.Alias,
		WireModel:        id.WireModel,
		Finish:           string(step.FinishReason),
		FinishRaw:        string(raw),
		StopReason:       t.stop,
		TimeToFirstToken: t.firstToken,
		Usage:            t.usage,
	}
}

// todosOn puts on e, a step's tool entry about to be appended, the session's
// todo list when it is not the list a written tool entry last carried — the
// list after the step: Fantasy has joined every call of the step, the
// parallel todo_write calls among them, before the step finishes (plan 028
// §3.2, P7). It is redacted with the turn's redactor, as the step's calls
// and results are (redactCalls, redactResults), so the transcript never
// holds a key the session knows in plaintext. It returns the mark
// todosWritten records once e is written: none when nothing was put on it,
// and for a sub-agent, which has no list. mu is held; the list's record has
// a leaf lock of its own (todos.go).
func (t *turn) todosOn(e *store.MessageEntry) todoMark {
	if t.tools.todos == nil {
		return todoMark{}
	}
	list, ok := t.tools.todos.unrecorded()
	if !ok {
		return todoMark{}
	}
	stored := storeTodos(redactTodos(t.redactor(), list))
	e.Todos = &stored
	return todoMark{list: list, set: true}
}

// todosWritten records that the tool entry todosOn put mark's list on has
// been written. mu is held.
func (t *turn) todosWritten(mark todoMark) {
	if mark.set {
		t.tools.todos.recordedAt(mark.list)
	}
}

// finish is how Run ends once Fantasy has returned: the turn's steers are
// settled, the step a cancel or a failure cut short is persisted as far as it
// streamed, every tool call still open is settled, and the result is worked
// out (see Run).
func (t *turn) finish(res *fantasy.AgentResult, err error) (out Result, ferr error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer func() { t.ended = true }()
	// The steers are settled before anything else, and their text is put on
	// the Result by a defer rather than by each return below: a path that
	// forgot it would drop text the user typed. settleSteers shuts the box, so
	// from here no accept can land in a turn that has already reported; which
	// steers went unanswered is read in the defer, after the save of a cut
	// step that may write them (interruptedLeads).
	unanswered := t.settleSteers()
	defer func() { out.Unanswered = unanswered() }()
	cancelled := t.ctx.Err() != nil

	if err == nil {
		// Fantasy finishes every step it starts, so there is nothing to
		// settle; this is a defence, not a path.
		t.settleCalls(incomplete)
		switch {
		case t.saveErr != nil:
			return Result{}, fmt.Errorf("harness: saving the answer: %w", t.tools.redactErr(t.saveErr))
		case t.badIDs:
			return Result{}, badToolCalls(t.model.id())
		case t.refused:
			// A step boundary found the session refusing (refusingNow): the
			// steps so far are persisted, and no request followed.
			return Result{}, ErrStoredKeyFrozen
		}
		stop := StopEndTurn
		if t.stepped {
			stop = t.stop
		}
		if stop == StopToolUse || t.loop.stopped {
			// The model had results to read and the turn stopped anyway: the
			// user did, the step limit did, or the doom-loop guard did. The
			// guard is asked separately because a call it refused can arrive
			// under a finish that leaves its step's own stop reason end_turn
			// — Fantasy announces a call on any finish but the abnormal four,
			// and dispatches it only on "tool-calls" (plan 019 §3.7).
			if cancelled {
				return Result{StopReason: StopCancelled}, nil
			}
			stop = StopMaxTurnRequests
			// Unless what stopped it was the person approving the plan: that
			// turn is finished, not cut off, and `craze prompt` exits non-zero
			// on anything but end_turn. The transcript's step keeps its own
			// tool_use. A cancel (above), a save failure and unusable ids
			// (earlier) and the doom-loop guard all outrank it (plan 023 §3.4).
			if t.planApproved && !t.loop.stopped {
				stop = StopEndTurn
			}
		}
		// The turn's own sum over every segment's steps (plan 028 §3.11 item
		// 7): res.TotalUsage covers the last segment's call alone, and a
		// compaction's usage is on its entry, never here.
		return t.completed(stop), nil
	}

	// Fantasy discards everything on a cancel or a failure (plan 018 §2.4);
	// only what this runner kept says what the user saw. A context
	// cancelled for any reason is a cancel, whatever error it surfaced as.
	// Between requests (plan 028 §3.11 item 3) nothing is outstanding — the
	// completed step is persisted and its call state retired, or the request
	// that failed is settled and discarded (failedRequest) — so nothing is
	// saved: an ending there is cancelled, or the error, with the steers
	// alone. run ends a turn here between requests only for an overflow whose
	// compaction produced no summary (§3.12): the turn fails with the
	// overflow, and the steers the failed request drained come back
	// unanswered.
	partial := !t.between && (t.text.Len() > 0 || t.reasoning.Len() > 0 || t.announced() > 0)
	var saveErr error
	if !t.between {
		saveErr = t.saveInterrupted(cancelled)
	}
	why := incomplete
	if cancelled {
		why = aborted
	}
	t.settleCalls(why)
	switch {
	case cancelled && saveErr != nil:
		return Result{}, fmt.Errorf("harness: saving the interrupted answer: %w", t.tools.redactErr(saveErr))
	case cancelled && t.stepped && !partial && t.stop != StopToolUse:
		// The model's last step was final and is persisted: the cancel came
		// too late to stop anything. The turn completed, so it carries what
		// every segment's steps spent (plan 028 §3.11 item 7, R3-3) — the
		// last step's alone would drop the steps before a compaction (astra
		// r1-c11, finding 1).
		return t.completed(t.stop), nil
	case cancelled:
		return Result{StopReason: StopCancelled}, nil
	case t.refused:
		// The failure was an overflow the turn would have compacted for, and
		// the summarizer's request sends the frozen prompt too (overflowed):
		// the turn ends with the refusal instead.
		if saveErr != nil {
			return Result{}, errors.Join(ErrStoredKeyFrozen,
				fmt.Errorf("harness: saving the interrupted answer: %w", t.tools.redactErr(saveErr)))
		}
		return Result{}, ErrStoredKeyFrozen
	case saveErr != nil:
		return Result{}, errors.Join(t.classify(err),
			fmt.Errorf("harness: saving the interrupted answer: %w", t.tools.redactErr(saveErr)))
	default:
		return Result{}, t.classify(err)
	}
}

// stopBeforeRequest is how run ends a turn that stopped before its next
// request: before its first (plan 028 §3.6), or between two segments' (§3.11
// item 3), when the compaction there was cancelled or could not be written
// (P5). Nothing is outstanding — no request streamed, or the last step is
// persisted and its calls settled — so there is nothing to persist or settle
// but the steers: the box is shut and every steer it accepted — while the
// compaction ran, say — comes back unanswered, as on any ending
// (settleSteers). Before the first request the prompt stays held, like the
// prompt of a turn that produced nothing, and the next turn's replaces it;
// between requests the steps so far are in the transcript and stay there,
// written once. A save failure fails the turn; a cancel is a cancelled turn,
// with no usage, as a cancel after a tool step has always been (R3-3).
//
// It also ends a turn whose next request prepareStep refused because the
// session is refusing (refusingNow, plan 034 C4r): before any request of the
// segment, or after a finished step, which is persisted and its calls
// answered — settled again here, a no-op for every call that ran, as finish's
// defence is — so the turn fails with ErrStoredKeyFrozen, and persists
// nothing more. So does a retry the refusal gate refused (refusalGate, plan
// 034 C4r2), whose failed attempt retry settled, and a compaction whose
// summarizer found the session refusing before an attempt (compactRefused):
// the pre-turn, the mid-turn and the overflow one alike. The refusal is read
// here (refusingNow), not only remembered: a summarizer's refusal is the
// session's, which no boundary of the turn has seen yet.
func (t *turn) stopBeforeRequest(err error) (Result, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer func() { t.ended = true }()
	unanswered := t.settleSteers()()
	if errors.As(err, new(*errCompactionSaveFailed)) {
		return Result{Unanswered: unanswered}, fmt.Errorf("harness: saving the compaction: %w", t.tools.redactErr(err))
	}
	if errors.Is(err, ErrStoredKeyFrozen) && t.refusingNow() {
		t.settleCalls(incomplete)
		return Result{Unanswered: unanswered}, ErrStoredKeyFrozen
	}
	return Result{StopReason: StopCancelled, Unanswered: unanswered}, nil
}

// refusedRequest reports whether err, the error a segment's agent.Stream
// returned, is prepareStep's refusal of the request it was preparing, or the
// refusal gate's of a request Fantasy was about to send — a retry's
// (refusalGate, plan 034 C4r2) — (refusingNow): nothing of that request went
// out. A retried step's earlier attempt did, and failed: retry settled it, and
// nothing of it is kept.
func (t *turn) refusedRequest(err error) bool {
	if !errors.Is(err, ErrStoredKeyFrozen) {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.refused
}

// saveInterrupted appends the step a cancel or a failure cut short, marked
// interrupted, with the stop reason "cancelled" for a cancel and none for a
// failure: the tool calls it announced with their results, when there were
// any (synthesizeStep), otherwise the answer the deltas hold. Thinking with
// no text and no call is not persisted (the store's ErrNoOutput), and
// neither is nothing. mu is held.
func (t *turn) saveInterrupted(cancelled bool) error {
	stop := ""
	if cancelled {
		stop = StopCancelled
	}
	if done, err := t.synthesizeStep(stop); done {
		return err
	}
	if t.text.Len() == 0 && t.reasoning.Len() == 0 {
		t.reportInterrupted(stop, nil, nil)
		return nil
	}
	// The background results the cut step's request carried lead the answer,
	// as they would a finished step's, and commit when it is written (plan 026
	// §3.11). Its steers and its reminder lead it only when its stream had
	// finished (interruptedLeads); otherwise the steers go back to the user,
	// and the reminder was not told for good (reminders.go).
	leading, lead, whole := t.interruptedLeads()
	entry := store.MessageEntry{
		Message:     streamed(t.reasoning.String(), t.text.String()),
		Model:       t.model.id(),
		Effort:      t.model.effort,
		StopReason:  stop,
		Interrupted: true,
	}
	if t.streamed != nil {
		entry.Usage = store.UsageOf(t.streamed.Usage)
	}
	ids, err := t.store.AppendAnswerLed(leading, entry)
	if err == nil {
		t.wrote(ids, lead, false, nil)
		t.heardWhole(whole)
	}
	t.reportInterrupted(stop, ids, err)
	if errors.Is(err, store.ErrNoOutput) {
		return nil
	}
	return err
}

// interruptedLeads are the leading entries of the save of a step a cancel or
// a failure cut short. A step whose stream had finished (turn.streamed) was
// answered whole: the model read its request — its steers, its reminders, the
// mode it announced — and its tools may have acted on them, so they lead it
// as they would a finished step's (leadingEntries), the mode change handed
// over first, and whole is true for heardWhole. Fantasy returns without
// finishing such a step on a cancel (since v0.45.3), where before it finished
// it. A step cut off as it streamed carries none of them (internalEntries).
// mu is held.
func (t *turn) interruptedLeads() (leading []store.Lead, lead []*internalPart, whole bool) {
	if t.streamed == nil {
		leading, lead = t.internalEntries()
		return leading, lead, false
	}
	t.modeChangeHeld()
	leading, lead = t.leadingEntries()
	return leading, lead, true
}

// heardWhole marks, once a whole step's save has written them
// (interruptedLeads), its steers and reminders written and its mode told for
// good, as a finished step's append does. mu is held.
func (t *turn) heardWhole(whole bool) {
	if !whole {
		return
	}
	t.written, t.remWritten = len(t.spliced), len(t.reminders)
	t.modeHeard()
}

// reportInterrupted reports a step cut short after its stream finished
// (turn.streamed) as stepFinished reports a finished one: the request was
// billed then, so its usage counts in the turn's total and it gets a StepDone
// (and Spent) — saved with the entries ids the save wrote, or unsaved, its
// spend noted, when nothing was written (a save that failed, thinking alone,
// nothing at all). A step whose stream never finished has no usage to tell,
// and is not reported. mu is held.
func (t *turn) reportInterrupted(stop string, ids []string, err error) {
	if t.streamed == nil {
		return
	}
	r := *t.streamed
	t.streamed = nil
	t.usage = *store.UsageOf(r.Usage)
	t.total = addUsage(t.total, t.usage)
	done := t.stepDone(fantasy.StepResult{Response: r})
	done.StopReason = stop
	done.SubagentUsage = subagentUsage(t.list, nil)
	switch {
	case err == nil && len(ids) > 0:
		done.Saved, done.Entries = true, ids
	case err != nil && !errors.Is(err, store.ErrNoOutput):
		done.SaveError = t.redactor().String(err.Error())
	}
	t.stepReport(done)
}

func (t *turn) resetDeltas() {
	t.text.Reset()
	t.reasoning.Reset()
	t.streamed = nil
}

// stepStop is a finished step's stop reason: "length" is max_tokens and
// "content-filter" is refusal; a "tool-calls" finish with calls to answer is
// tool_use, the turn going on; every other finish, "error" and "unknown"
// included, is a turn the model ended.
func stepStop(r fantasy.FinishReason, calls int) string {
	switch {
	case r == fantasy.FinishReasonLength:
		return StopMaxTokens
	case r == fantasy.FinishReasonContentFilter:
		return StopRefusal
	case r == fantasy.FinishReasonToolCalls && calls > 0:
		return StopToolUse
	}
	return StopEndTurn
}

// refusalOf is a finished step's refusal category (Result.RefusalCategory,
// plan 044 §3.4): read beside its raw finish, from the finish metadata
// Anthropic's driver leaves on the step (llm.AnthropicFinishOf), which has
// already cut it to a short identifier or dropped it; "" when stop is not a
// refusal, or the step's driver names no category.
func refusalOf(stop string, step fantasy.StepResult) string {
	if stop != StopRefusal {
		return ""
	}
	f, _ := llm.AnthropicFinishOf(step.ProviderMetadata)
	return f.RefusalCategory
}

// completed is the Result of a turn that completed with stop: what every
// segment's steps spent (plan 028 §3.11 item 7), and, for a refusal, its last
// step's category.
func (t *turn) completed(stop string) Result {
	res := Result{StopReason: stop, Usage: t.total}
	if stop == StopRefusal {
		res.RefusalCategory = t.refusal
	}
	return res
}

// streamed is an assistant message built from streamed deltas: the
// reasoning, when there was any, then the text.
func streamed(reasoning, text string) fantasy.Message {
	var parts []fantasy.MessagePart
	if reasoning != "" {
		parts = append(parts, fantasy.ReasoningPart{Text: reasoning})
	}
	parts = append(parts, fantasy.TextPart{Text: text})
	return fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: parts}
}

// withStreamed is m, the step's assistant message (or the zero Message), with
// its text and reasoning replaced by the streamed deltas' — text the user
// saw that Fantasy never committed — and its other parts, the tool calls
// among them, kept after them in order.
func withStreamed(m fantasy.Message, reasoning, text string) fantasy.Message {
	out := streamed(reasoning, text)
	for _, p := range m.Content {
		switch p.GetType() {
		case fantasy.ContentTypeText, fantasy.ContentTypeReasoning:
		default:
			out.Content = append(out.Content, p)
		}
	}
	return out
}

// hasText reports whether m has a text part with something besides
// whitespace in it: the store's test for an answer worth persisting.
func hasText(m fantasy.Message) bool {
	for _, p := range m.Content {
		if t, ok := fantasy.AsMessagePart[fantasy.TextPart](p); ok && strings.TrimSpace(t.Text) != "" {
			return true
		}
	}
	return false
}

// assistantOf is the assistant message of a step's messages, whole: its
// text, reasoning and tool calls, as Fantasy recorded them.
func assistantOf(msgs []fantasy.Message) (fantasy.Message, bool) {
	for _, m := range msgs {
		if m.Role == fantasy.MessageRoleAssistant {
			return m, true
		}
	}
	return fantasy.Message{}, false
}

// toolMessageOf is the tool message of a step's messages, holding the
// results of the calls Fantasy ran, or nil.
func toolMessageOf(msgs []fantasy.Message) *fantasy.Message {
	for i := range msgs {
		if msgs[i].Role == fantasy.MessageRoleTool {
			return &msgs[i]
		}
	}
	return nil
}

// openCalls are the tool calls in m the next message must answer: all but
// the ones the provider executed itself, which carry their own results.
func openCalls(m fantasy.Message) []fantasy.ToolCallPart {
	var calls []fantasy.ToolCallPart
	for _, p := range m.Content {
		if c, ok := fantasy.AsMessagePart[fantasy.ToolCallPart](p); ok && !c.ProviderExecuted {
			calls = append(calls, c)
		}
	}
	return calls
}

// redactCalls is m with every provider key redacted from its tool calls'
// arguments: the model's own output, but what the transcript keeps must not
// hold a key verbatim (plan 019 §3.8). A message holding none is returned as
// it is, so its bytes do not change.
//
// Only the stored copy is redacted. Fantasy keeps the step's own messages
// and sends them again at the turn's next step (agent.go:943-944,
// 1072-1074), so an argument the model wrote goes back to the model as the
// model wrote it, and a later turn, replaying the transcript, sends the
// marker in its place. That is deliberate: what returns within the turn is
// what the model itself sent, so no key can be learned from it, while
// nothing craze keeps holds one. (The canary test checks what the model is
// sent: every tool-role message of every request.)
func redactCalls(red *redact.Replacer, m fantasy.Message) fantasy.Message {
	return mapParts(m, func(p fantasy.MessagePart) (fantasy.MessagePart, bool) {
		if c, ok := fantasy.AsMessagePart[fantasy.ToolCallPart](p); ok {
			if in := red.String(c.Input); in != c.Input {
				c.Input = in
				return c, true
			}
		}
		return p, false
	})
}

// redactResults is m with every provider key redacted from its results'
// text. The results a tool produced are redacted already; the ones Fantasy
// wrote itself — its refusal of an invalid call — are not. A message holding
// none is returned as it is.
func redactResults(red *redact.Replacer, m fantasy.Message) fantasy.Message {
	return mapParts(m, func(p fantasy.MessagePart) (fantasy.MessagePart, bool) {
		r, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](p)
		if !ok {
			return p, false
		}
		if o, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](r.Output); ok {
			if s := red.String(o.Text); s != o.Text {
				r.Output = fantasy.ToolResultOutputContentText{Text: s}
				return r, true
			}
		}
		if o, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentError](r.Output); ok && o.Error != nil {
			if s := red.String(o.Error.Error()); s != o.Error.Error() {
				r.Output = fantasy.ToolResultOutputContentError{Error: errors.New(s)}
				return r, true
			}
		}
		// An image result's text (plan 033 §3.5): a tool wrote it, as it
		// wrote any result's; its image is left as it is.
		if o, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentMedia](r.Output); ok {
			if s := red.String(o.Text); s != o.Text {
				o.Text = s
				r.Output = o
				return r, true
			}
		}
		return p, false
	})
}

// redactHistory is msgs with every provider key gone from the tool calls'
// arguments and the tool results' text (see Run), and from the text of every
// message results marks: an entry of background sub-agents' results (plan
// 026 §3.11, astra r14), or a compaction's summary message (plan 028 P30). A
// child wrote the one and the summarizer the other, as a tool wrote a
// result, so a key the session learned after it was committed must not go
// out in a later request. results is msgs' marks, message for message
// (store.ContextWithResults). A message holding none is carried over as it
// is, parts and all, so the bytes a provider sees do not change — a person's
// prompt among them, which is never marked; msgs itself, which the store
// owns, is never written to.
func redactHistory(red *redact.Replacer, msgs []fantasy.Message, results []bool) []fantasy.Message {
	out := slices.Clone(msgs)
	for i, m := range out {
		m = redactResults(red, redactCalls(red, m))
		if i < len(results) && results[i] {
			m = redactText(red, m)
		}
		out[i] = m
	}
	return out
}

// stripImages is msgs as a request to a model sends them (plan 033 §3.5, P8):
// msgs itself when the model accepts images (vision, modeltable.Resolved's),
// and otherwise msgs with every image left out (omitImages), the placeholder
// saying "<model> does not accept images" — model is the executing model's
// name as the person sees it (Resolved.Name: its display name, or its alias
// when it has none), the name the composer's note gives it too. The
// transcript keeps the images (P4); this is the one place a request's history,
// its prompt and the context's estimate are cut down for a model, so a
// provider that refuses images anywhere (GLM, 09-references.md:103) is never
// sent one, and every request to such a model replays the same placeholder
// bytes for the same image.
//
// It applies to the turn's own prompt (call, and preTurnCompaction's
// weighing) and, through requestHistory, to the turn's history (run,
// rebuildHistory), the context's estimate (contextTokensOn) and the aligned
// summarizer's history (compactRun), which summarizeAligned then strips of
// whatever is left, whatever the model.
// Nothing else sends a message the store holds: a steer, background results
// and a reminder are text, and a step's own tool results reach only the model
// that ran them, whose tools return images only when it accepts them (the
// per-turn tool.Env.Vision, plan 033 §3.5).
func stripImages(msgs []fantasy.Message, vision bool, model string) []fantasy.Message {
	if vision {
		return msgs
	}
	return omitImages(msgs, noVision(model))
}

// requestHistory is a stored history as a request to the model r sends it:
// redacted (redactHistory, marks being msgs' marks), then cut down to what r
// accepts (stripImages, by r's vision flag and name). It is the one form every
// history leaves the store in — a turn's (run, rebuildHistory), the
// context's estimate (contextTokensOn) and the aligned summarizer's
// (compactRun) — so the same history goes to the same model in the same
// bytes however it is reached (plan 033 X36), and a history cannot be sent
// redacted but not stripped.
func requestHistory(red *redact.Replacer, msgs []fantasy.Message, marks []bool, r modeltable.Resolved) []fantasy.Message {
	return stripImages(redactHistory(red, msgs, marks), r.Vision, r.Name)
}

// summarizerOmits is why the summarizer's request carries no image (plan 033
// §3.5): it is sent none, whatever the model it runs on — a summary is text,
// and pixels would only cost.
const summarizerOmits = "images are not sent to the summarizer"

// omitImages is msgs with every image replaced by text saying it was left
// out and why (imageOmitted, the placeholder's one spelling):
//
//   - an attached image, a fantasy.FilePart of an image/* type, becomes the
//     text part [Image omitted: <why>. File: <path>], the path being the part's
//     Filename (the attachment's), so the model can still say where it was;
//   - an image a tool returned, a fantasy.ToolResultOutputContentMedia of an
//     image/* type, becomes a text result — still a result of the same call,
//     which every provider takes — of its text, if any, then a line
//     [Image omitted: <why>] (resultImageOmitted, which the tool dispatcher
//     gives a result on a non-vision turn too).
//
// Every other part, and every message holding no image, is carried over as it
// is; msgs itself, which the caller may share with the store, is never
// written to, and comes back as it is when nothing was left out.
func omitImages(msgs []fantasy.Message, why string) []fantasy.Message {
	var out []fantasy.Message
	for i, m := range msgs {
		changed := false
		n := mapParts(m, func(p fantasy.MessagePart) (fantasy.MessagePart, bool) {
			q, omitted := omitImage(p, why)
			changed = changed || omitted
			return q, omitted
		})
		if !changed {
			continue
		}
		if out == nil {
			out = slices.Clone(msgs)
		}
		out[i] = n
	}
	if out == nil {
		return msgs
	}
	return out
}

// omitImage is omitImages for one part: its replacement, and whether p was an
// image.
func omitImage(p fantasy.MessagePart, why string) (fantasy.MessagePart, bool) {
	if f, ok := imageFile(p); ok {
		return fantasy.TextPart{Text: imageOmitted(why, f.Filename)}, true
	}
	if r, o, ok := imageResult(p); ok {
		r.Output = fantasy.ToolResultOutputContentText{Text: resultImageOmitted(o.Text, why)}
		return r, true
	}
	return p, false
}

// imageFile is p as an attached image: a fantasy.FilePart of an image/* type.
// It and imageResult are the two shapes an image takes in a history, which
// the vision strip (omitImage) and the estimate (messageTokens) both find
// through them, so the two never disagree on what an image is.
func imageFile(p fantasy.MessagePart) (fantasy.FilePart, bool) {
	f, ok := fantasy.AsMessagePart[fantasy.FilePart](p)
	return f, ok && isImage(f.MediaType)
}

// imageResult is p as an image a tool returned: a fantasy.ToolResultPart
// whose output is a fantasy.ToolResultOutputContentMedia of an image/* type,
// and that output.
func imageResult(p fantasy.MessagePart) (fantasy.ToolResultPart, fantasy.ToolResultOutputContentMedia, bool) {
	r, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](p)
	if !ok {
		return r, fantasy.ToolResultOutputContentMedia{}, false
	}
	o, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentMedia](r.Output)
	return r, o, ok && isImage(o.MediaType)
}

// isImage reports whether a part's media type is an image's: the test
// openaicompat itself makes before it sends a file part as an image_url
// (language_model_hooks.go:293).
func isImage(mediaType string) bool { return strings.HasPrefix(mediaType, "image/") }

// redactText is m with every provider key redacted from its text parts; m
// itself when they hold none.
func redactText(red *redact.Replacer, m fantasy.Message) fantasy.Message {
	return mapParts(m, func(p fantasy.MessagePart) (fantasy.MessagePart, bool) {
		if tp, ok := fantasy.AsMessagePart[fantasy.TextPart](p); ok {
			if s := red.String(tp.Text); s != tp.Text {
				tp.Text = s
				return tp, true
			}
		}
		return p, false
	})
}

// liveRedact is m with every provider key gone from its calls, its results
// and its own text, unconditionally — segment.go's own rule for a step past
// the frontier, which has no per-message "results" mark to consult the way
// redactHistory does: text-redacting every message is harmless where none is
// present (a no-op), and needed for the two kinds a step's stored form does
// not otherwise cover, a reminder and a compaction's own summary message
// (P30). compact.go's text form reuses it for the same reason (review r1-c9
// finding 2).
func liveRedact(red *redact.Replacer, m fantasy.Message) fantasy.Message {
	return redactText(red, redactResults(red, redactCalls(red, m)))
}

// mapParts is m with f applied to each part, f reporting whether it changed
// one; m itself, its parts untouched, when f changes none. (Parts are not
// compared: some hold maps, and an interface holding one panics on ==.)
func mapParts(m fantasy.Message, f func(fantasy.MessagePart) (fantasy.MessagePart, bool)) fantasy.Message {
	var out []fantasy.MessagePart
	for i, p := range m.Content {
		q, changed := f(p)
		if out == nil && !changed {
			continue
		}
		if out == nil {
			out = append(make([]fantasy.MessagePart, 0, len(m.Content)), m.Content[:i]...)
		}
		out = append(out, q)
	}
	if out == nil {
		return m
	}
	m.Content = out
	return m
}
