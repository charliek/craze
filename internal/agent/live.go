package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charliek/craze/internal/acp"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/journal"
	"github.com/charliek/craze/internal/paths"
)

// session is the ACP-backed provider session.
//
// # Locks
//
// s.mu guards the fields below it and is never held across anything that
// blocks: a provider call, a publish, a flush, a wait. Two components below the
// seam have locks of their own and the order between them is fixed (plan 021
// §3.3):
//
//   - s.mu → the client's own mutex, for the one leaf read turnActiveLocked
//     makes. The client never calls back into the session under its own lock.
//   - registry.mu → the log's outbox mutex, which is a strict leaf. Every ask
//     event is enqueued in the registry section that changed the ask, so the
//     order of the registry's events is the order of its state.
//   - **s.mu → the log's outbox mutex**, for the same reason and by the same
//     rule (plan 021 §3.8): every settings delta is enqueued in the section
//     that mutates the snapshot — the setters here, and the four meta sites in
//     onUpdate — so the order of this session's state deltas is the order of
//     its state, for the agent's own updates and a client's Set alike. s.mu is
//     never held across a Flush: the read loop enqueues under it, releases it,
//     and only then waits (flushDelta).
//   - **s.mu and registry.mu are never nested, in either direction.** The
//     session calls BeginTurn, CancelTurn, EndTurn, Open, Automatic,
//     AnsweredEarly and Report with s.mu released — each takes a value read
//     under s.mu a moment earlier — and the registry calls nothing but its log
//     and its clock, so it can never reach back.
//   - **s.mu and the skill scanner's mutex are never nested either** (plan 043
//     P5, slash_scan.go). The session asks for a scan, arms and closes the
//     scanner with s.mu released, and the scanner holds its own only to read
//     and write its flags — never across the walk or the apply, which takes
//     s.mu on the scan's goroutine with the scanner's mutex released.
type session struct {
	opts   Options
	client *acp.Client
	// hooks are this session's test seams, nil in production (sessionHooks).
	hooks sessionHooks
	// log is where every event goes (eventlog.go): emitCtx publishes into it
	// and Events is its primary. events is the same channel as Primary, kept
	// receive-only so that nothing can send on it past the log's numbering;
	// a few tests read it by name.
	log    *EventLog
	events <-chan Event
	// asks is every blocking request this session parks, answers and ends
	// (asks.go). It is built beside the log, because every ending it writes is
	// an event in this session's one sequence.
	asks *AskRegistry
	// askCtx is the context every ask this session opens is watched on: it ends
	// when the session closes, which is the only cancellation an ACP handler has
	// of its own. Closing resolves every parked ask as closing before this fires
	// (Close), so it is the backstop and not the mechanism; a harness Gate's Ask
	// will bring a real per-call context.
	askCtx  context.Context
	askStop context.CancelFunc
	// tee is the agent child's stderr on its way to opts.Stderr, copied into
	// the journal a line at a time (stderr.go). nil without a journal, and
	// then the child writes straight to opts.Stderr as it always did.
	tee  *stderrTee
	done chan struct{}

	closeOnce sync.Once
	closeDone chan struct{}
	// logOnce closes the event log, once, after the teardown closeOnce runs:
	// the last step of Close, and never of a failed start's teardown when
	// the session was built with Options.KeepLogOnFailedStart.
	logOnce sync.Once
	// closeErr is client.Close()'s stored result: the sentinel wrapping
	// agent.ErrAgentExited when the agent's exit had been reaped before this
	// Close sampled it, nil otherwise. Every Close call after the first
	// returns this rather than nil, so a second caller sees the same answer
	// the first did (§3.7.3).
	closeErr error

	mu       sync.Mutex
	started  bool
	closed   bool
	inPrompt bool
	// claimed holds from Begin until the prompt it claimed has returned. It is
	// wider than inPrompt, which is the turn itself: a claimed prompt may not
	// have opened its turn yet, and a Cancel in that gap is still for it.
	claimed    bool
	promptDone chan struct{}
	// wire is the claimed prompt's wire outcome, set by Begin with the claim
	// and cleared when the claim ends: what Cancel waits on so that its
	// session/cancel can never reach the agent ahead of the prompt it stops.
	wire *turnWire
	// turn counts prompts, and token is the registry's name for the one that is
	// open: every ask this turn raises is parked against it, and the turn's end
	// — or a cancel — resolves exactly those. It is the no-turn token whenever
	// no prompt of craze's own has an open turn, which is what a request that
	// arrived between turns or during a turn the agent started itself parks
	// against. Both are written in the section that opens the turn and cleared
	// in the one that releases the claim.
	turn      int
	token     TurnToken
	snap      Snapshot
	sessionID string
	tools     map[string]ToolEvent
	toolOrder []string
	// namedPaths is the paths each main-session call has named, for its stamp
	// (edited.go); under mu.
	namedPaths callPaths
	// feedbackCalls is, per main-session call of agy's, whether its rawInput
	// asked for feedback on what it wrote: its plan file (plan 053 § D3).
	feedbackCalls callFlags
	// stampedFeedback is, per such call, the flag its stamp was last worked
	// out with (stampEditedLive).
	stampedFeedback callFlags
	// toolPub keeps an update's merge, stamp and publish together
	// (publishToolDelta). Never taken with mu held.
	toolPub sync.Mutex
	// taskReceipts holds cursor/task receipts whose tool_call has not landed
	// yet; it is bounded and cleared at turn end so an unmatched receipt can
	// never leak or attach itself to a later tool with a reused id.
	taskReceipts     map[string]TaskInfo
	taskReceiptOrder []string
	subagents        map[string]*subagentRec
	subagentOrder    []string
	// subagentFinishSeq stamps records in the order they finished, which is
	// not spawn order; the finished-record cap evicts by it.
	subagentFinishSeq uint64
	// doneEmitted marks that the turn is over — Prompt has returned, either
	// way. inPrompt is still true until Prompt's defer runs, so it alone
	// cannot say whether there is still a turn to interject into.
	doneEmitted bool
	// cancelling holds from Cancel until the claim it was for is released,
	// and Begin clears it, so a cancel asked before a claim is never that
	// prompt's. An interjection sent in that window is exactly what grok
	// strands.
	cancelling bool
	// planHold is a returned plan's session/cancel still to be written for
	// the turn in flight (returnPlan, plan 041 X28), closed once that write
	// has returned — written or failed — or the session is done, and never
	// on a timer; nil when none is owed. The prompt's release waits for it
	// before it gives the claim back, so the next prompt cannot be claimed,
	// and cannot reach the wire, ahead of a cancel meant for this turn.
	// releasing says the release has begun: a returnPlan that finds it set
	// finds the turn over, and owes no cancel.
	planHold  chan struct{}
	releasing bool
	// foreign mirrors the client's foreign-turn state for Snapshot.
	// foreignEnded is the id of the last foreign turn that ended: a start
	// for it delivered late — a close that could not wait for the read loop
	// (acp closeForeign) — is not a turn running (review C4 item 2).
	foreign      bool
	foreignEnded string
	// foreignMu makes a foreign bracket's state change and its event one
	// step (onForeignTurn). Taken before s.mu, never under it.
	foreignMu sync.Mutex
	// transportEnded: the claude agent's read loop has ended and its running
	// children were retired (retireChildrenAtEnd), under s.mu.
	transportEnded bool
	// toolOwner is the turn of craze's own that opened each claude root tool
	// call, by id: 0 for one a turn of the agent's own, or nothing, opened
	// (closeInFlightTools; C8 K7). It grows as the tool map does.
	toolOwner map[string]int
	// rowsSettled is the last turn whose tool-backed sub-agent rows were
	// settled (settleToolRowsLocked): a row created for it after that is
	// created settled, as one outside a turn is. Under s.mu.
	rowsSettled int
	// retiredRows are the tool-backed rows retention evicted once settled
	// (evictFinishedLocked), never created again. Under s.mu.
	retiredRows idTombstones
	// textRun is the messageId of the claude root text the transcript's open
	// run holds, "" when none is open: a chunk of another message starts a
	// paragraph of its own (review C4 item 11).
	textRun string
	// gate is claude's effective-login gate (live_claude.go), under s.mu;
	// fastFix is claude's fast mode being set back off (keepFastOffLocked,
	// fixFast): non-nil while a reset runs, closed when it has ended — fast
	// confirmed off, or the session stopped.
	gate claudeGate
	// usage is claude's usage section and its plan limits (claude_usage.go),
	// under s.mu; overage is the overage guard's stop once it has begun
	// (claude_overage.go): the error the session stopped with, nil until then.
	usage   claudeUsage
	overage error
	// tripUntil is the hold a reset-less trip of this session computed, so
	// one handled again keeps it (review C5b item 11); recordLineBusy says a
	// line about the record's whereabouts is being written (fallbackLine).
	tripUntil      time.Time
	recordLineBusy atomic.Bool
	// recordAt is where the session's trip record is, resolved once
	// (recordPaths); recordPending holds a channel per record write in
	// flight, closed as it ends, and overageKilled closes once the overage
	// stop's kill is done — the close waits for both, bounded, by the
	// deadlines in overageJoin, set once as it begins (joinOverage).
	recordAt       overagePaths
	recordResolved bool
	recordPending  []chan struct{}
	overageKilled  chan struct{}
	overageJoin    *overageJoinState
	// stalledReader is set once the outbox's hard bound has stopped the
	// session (readerStalled).
	stalledReader atomic.Bool
	// compacting is the claude compaction open now ("-" for one with no id),
	// "" for none; compactedLast the id of the last that ended (claude_notes.go).
	compacting, compactedLast string
	// fastTimer is the deadline of the fast reset in flight, if any (fixFast):
	// teardown stops it, under s.mu.
	fastTimer *time.Timer
	// planKept is the turn whose claude plan exit was answered keep planning,
	// under s.mu (notePlanKept); the zero token when none.
	planKept TurnToken
	// cancels counts the Cancels asked of this session, under s.mu: a plan's
	// keep planning noted after a cancel it did not see is not noted
	// (notePlanKept).
	cancels uint64
	// cancelsActive counts the Cancels still running, under s.mu.
	cancelsActive int
	fastFix       chan struct{}
	interjectSeq  int
	// plugins are the on-disk plugin entries discovered once, in Start,
	// before session/new; they never change again. commandsSeen records that
	// the agent's first available_commands_update has been applied, which is
	// what takes the resolved names out of their provisional all-qualified
	// spelling. Both are read under s.mu, because a Prompt can run against
	// them while an update is rewriting the resolution. commandsApplied is
	// commandsSeen as something to block on: it closes in the same locked
	// section that sets the flag, so a prompt that read the flag as false is
	// guaranteed to see the close — and it closes at the END of that section,
	// after the catalog's own delta is enqueued, so a waiter that flushes on
	// waking covers that delta too.
	plugins         []PluginEntry
	commandsSeen    bool
	commandsApplied chan struct{}
	// skills are the provider's disk skills as the last scan applied found
	// them, and skillsGen that scan's generation (plan 043 P5, live_slash.go):
	// what every rebuild of Snapshot.Slash reads, so a commands delta made
	// while a scan is pending carries the catalog with the skills last known.
	// skillDir and skillHome are where the scans walk — the session's own
	// directory and the host's $HOME, both read once by Start. All four are
	// guarded by s.mu. scanner runs the scans (slash_scan.go); it is built
	// with the session, armed by Start once the install has published a
	// catalog, and closed by teardown. skillWalk is the walk itself, nil for
	// discoverSkills: a test's seam, set before Start and never written again.
	skills              []Skill
	skillsGen           uint64
	skillDir, skillHome string
	scanner             *skillScanner
	skillWalk           func(ctx context.Context, p Provider, cwd, home string) []Skill
	// promptImage is what initialize said of image blocks
	// (acp.InitializeResult.PromptImage), kept for every prompt's choice
	// between image blocks and path text (plan 033 §3.4). Written once by
	// Start, beside plugins, and read under s.mu.
	promptImage bool
	// catalogAbort is the abort channel of the one prompt parked in that wait,
	// nil when none is. It lives on the session because the prompt holding it
	// has opened no turn yet, so Cancel has nothing else to find it by.
	catalogAbort chan struct{}
	// titlePinned is /rename's pin: once set, an agent session_info_update no
	// longer replaces the title. Options.TitlePinned seeds it on a load, so
	// the pin survives any number of --continues, and on a new session
	// created with a title (newSession, plan 043 P8). Guarded by s.mu.
	titlePinned bool
	// seedOwed says the session was created with a title its stream has not
	// said yet (AnnounceSeed, branch review B9). Guarded by s.mu.
	seedOwed bool
	// replayUser coalesces a replayed main-session user_message_chunk. The
	// agents split a prompt over several chunks and craze has to draw exactly
	// one user block, so the chunks accumulate here and go out as one
	// EventUser at the next non-user update or at replay end. Guarded by
	// s.mu.
	replayUser strings.Builder
	// replaying is true between the two EventReplay phases. It is written on
	// Start's goroutine and read on the client's read loop, and emitCtx —
	// which stamps Event.Replayed from it — is deliberately lock-free, so it
	// is an atomic rather than a field under s.mu.
	replaying atomic.Bool
	// agentWrote is which snapshot sections the AGENT's own updates have
	// written while the session/new install is still pending, and
	// installPending is that window. The install takes the response snapshot
	// for every section not marked here and KEEPS the session's own value for
	// every one that is (start, r27 finding 1). Both are guarded by s.mu, and
	// both are dead once the install has run.
	agentWrote     agentSections
	installPending bool
	// modelBeforeSet records, for every direct session/set_model that has
	// succeeded since the model option last appeared (or since the session
	// started), the value CurrentModel held immediately BEFORE that set: the
	// set of values a stale first report could honestly be carrying. nil/empty
	// means no set_model is waiting on the option to appear.
	//
	// The option's FIRST appearance then consumes the whole marker — nil is
	// assigned back whatever it decides — and does not derive CurrentModel
	// from that report when the report's value is IN this set: a first report
	// can carry the value the option had before any one of the set_models made
	// while it did not exist, and adopting it would roll the model back to
	// whichever of those it happened to remember (the first-appearance rule's
	// own version of the stale re-list, onUpdate's config arm, r27 finding 2 /
	// r28 finding 2). A value that equals the CURRENT model is already a
	// no-op by the surrounding "only a change speaks" rule, and any other
	// value is a real change: two set_models racing the option's appearance
	// leave a stale report free to name EITHER earlier value, never a third
	// one, which is what makes the set — not the single latest value — the
	// right thing to suppress against. Guarded by s.mu.
	//
	// It is BOUNDED at modelBeforeSetCap. An agent that never advertises a
	// model option would otherwise keep one entry per successful direct set for
	// the whole of a session, and one that changes the model over and over
	// would grow it without limit (r30 finding 6). Past the cap the set is
	// dropped for modelBeforeAny, the conservative answer: suppress the
	// option's first appearance WHATEVER it carries, which is what the marker
	// did for every value before r28 finding 2 narrowed it. Both are consumed
	// by that first appearance, like the set alone always was.
	modelBeforeSet map[string]bool
	modelBeforeAny bool
	// modelUnannounced is true while CurrentModel holds a value no delta has
	// said yet: a settings reply's install moved it (onSettingsReply), and that
	// install announces nothing of its own — its setter's section does. Any
	// delta that carries the Model section at the current value clears it
	// (enqueueDeltaLocked), and every delta craze enqueues itself carries that
	// section while it is set (owedModelLocked) — so does an agent's own
	// config_option_update, whose options are the installed model's and must
	// not reach a client without it (onUpdate). Guarded by s.mu.
	//
	// It is the session's and not the call's because what is owed is a fact
	// about the stream, not about any one reply: a client folding the deltas
	// holds the model the LAST Model section said, and the question a setter's
	// section has to answer is whether that is still CurrentModel — which
	// comparing the model before and after its own call cannot tell. The agent
	// can move the model away and a reply bring it back (A, then B announced,
	// then A unannounced) and the call's before and after then agree while the
	// fold is on B (astra r2 item 1).
	modelUnannounced bool
	// catalogUnannounced is true while Snapshot.Models holds a list rebuilt
	// from the catalog (configModelsLocked) that no delta has carried yet:
	// the next delta enqueued carries it as its catalog section
	// (enqueueDeltaLocked). Guarded by s.mu.
	catalogUnannounced bool
	// beforeSetSection is a test barrier, nil in every build but a test's: it
	// runs on a setter's own goroutine after the provider has taken the change
	// and before the locked section that mutates the snapshot and enqueues its
	// delta. That gap is the only window in which another author — the agent's
	// own update on the read loop — could interleave, and a test that parks a
	// setter in it forces the schedule the sampling loops in settings_test.go
	// can only hope for. Set before the session is driven and never written
	// again, so it needs no lock.
	beforeSetSection func()
	// beforeInstall is the same kind of barrier for Start's own goroutine: it
	// runs after session/new has replied — so the client is already dispatching
	// live updates to onUpdate — and before the locked section that installs
	// the response snapshot. A test that parks Start there and drives an update
	// through it forces the window r27 finding 1 is about. Set at construction,
	// before the session is driven, and never written again.
	beforeInstall func()
}

// agentSections is one flag per snapshot section the agent's own updates can
// write while the session/new install is still pending. Commands are not among
// them: the install has always carried those over on its own (start), and the
// resolved plugins are derived from them rather than written.
type agentSections struct{ mode, title, config, model bool }

// taskReceiptCap bounds the parked receipts of a single turn.
const taskReceiptCap = 32

// wireOutcome is what became of one turn's session/prompt: still on its way
// out, written, refused before the wire, or failed without reaching it.
type wireOutcome int

const (
	wirePending wireOutcome = iota
	// wireSent: the prompt's bytes were written. A write whose reply then
	// failed still counts: the agent has the prompt.
	wireSent
	// wireRefused: the client refused the prompt before the wire. The one
	// refusal Prompt can reach is ErrForeignTurn, and then a turn of the
	// agent's own is running — which is what a cancel would stop.
	wireRefused
	// wireFailed: nothing reached the agent — the write failed, the
	// connection was already closed, or the claimed prompt returned before
	// its turn opened without withdrawing.
	wireFailed
	// wireWithdrawn: the claimed prompt found itself cancelled before its
	// turn opened, and withdrew. Nothing was sent, and nothing will be.
	wireWithdrawn
)

// turnWire carries one prompt's wire outcome from the prompt, which learns it,
// to Cancel, which has to wait for it. Begin creates it with the claim, and the
// same value then carries the prompt through its turn's opening to the write.
// Each prompt gets its own: grok's writer can report a write after the turn it
// belongs to has ended, and a report into the old turn's value can then no
// longer speak for the next one.
type turnWire struct {
	outcome wireOutcome // written under s.mu, before done is closed
	done    chan struct{}
}

// publishWire settles a turn's wire outcome. The first outcome wins and later
// ones change nothing, so every path that learns something may say it: the
// written bytes, the client's return, and the claim's release. It takes only
// s.mu, sets one field and closes one channel: as the prompt's sent hook it
// runs inside acp's write path, where anything that blocked would hold the
// prompt's reply wait with it.
func (s *session) publishWire(w *turnWire, o wireOutcome) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.publishLocked(o)
}

func (w *turnWire) publishLocked(o wireOutcome) {
	if w.outcome != wirePending {
		return
	}
	w.outcome = o
	close(w.done)
}

// outcomeOf reads a settled outcome. The close of done already orders the
// read after the write; the lock is for uniformity with every other field.
func (s *session) outcomeOf(w *turnWire) wireOutcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	return w.outcome
}

// testAfterBinaryResolved runs, when set, between Start resolving the agent
// binary and the spawn that runs it: the one point where a test can change
// what that name resolves to next and see that nothing after it looks again.
// It is a var only so the tests can set it; nothing in craze writes it.
var testAfterBinaryResolved func()

// testBeforeWire runs, when set, right before Prompt hands its request to the
// client: the one point where a turn is open and its prompt is not yet on the
// wire, which a test can only hold still from here. It is a var only so the
// tests can set it; nothing in craze writes it.
var testBeforeWire func(s *session)

func New(opts Options) Session {
	if opts.Provider != nil && opts.Provider.InProcess() {
		return newNative(opts, nil)
	}
	if opts.Provider != nil && opts.Provider.isCodex() {
		return newCodexSession(opts)
	}
	return newSession(opts)
}

func newSession(opts Options) *session {
	s := &session{
		opts:      opts,
		done:      make(chan struct{}),
		closeDone: make(chan struct{}),
		tools:     make(map[string]ToolEvent),

		commandsApplied: make(chan struct{}),
		taskReceipts:    make(map[string]TaskInfo),
		subagents:       make(map[string]*subagentRec),
		gate:            claudeGate{first: make(chan struct{})},
	}
	// The marks of r27 finding 1 are for the session/new install alone. A LOAD
	// records none: its replayed updates arrive BEFORE the load's reply by
	// design and the reply is the authority over every one of them (r23 finding
	// 2), so a mark taken during a replay would invert that rule. Deciding it
	// here, from the option that decides which path Start takes, is what makes
	// "a load records nothing" a property of the session rather than of each
	// arm's own bookkeeping.
	s.installPending = opts.LoadSessionID == ""
	if opts.Provider != nil {
		p := *opts.Provider
		s.opts.Provider = &p
	}
	s.opts.PluginDirs = append([]string(nil), opts.PluginDirs...)
	// The log is built once the provider is settled, because a journal's
	// header names it, with the binary as it was asked for: which file that
	// name resolves to is Start's to settle (the session note).
	s.log = newSessionLog(s.opts, journalHeader{provider: s.provider().Name(), binary: s.opts.Binary})
	s.events = s.log.Primary()
	// Beside the log, and stamped from the same clock its own emits use.
	s.asks = NewAskRegistry(s.log, s.Now)
	s.asks.AllowQuestionCancel(s.provider().Info().QuestionDismissCancels())
	s.askCtx, s.askStop = context.WithCancel(context.Background())
	// The tee is the child's lane alone. Options.Stderr stays what it was, so
	// craze's own notes about the session — which fall back to it when Diag is
	// unset — are still craze's and are never journaled as the agent's words.
	s.tee = newStderrTee(s.opts.Stderr, s.log)
	// The provider is decided once, here, so every snapshot — including one
	// taken before Start — names it.
	s.snap.Provider = s.provider().Info()
	// A new session created with a title (plan 043 D8, P8) is named from
	// here, and pinned: before Start, so before the engine over this session
	// is published — the first state and roster row a host serves have it —
	// and the session/new install keeps it (the install's title rule below).
	// No delta here: none can be committed ahead of the engine's observer, so
	// the stream's says it once the engine has one (AnnounceSeed, branch
	// review B9), and the install delta restates it. A load seeds its row's
	// title in loadSession instead, ahead of its replay bracket.
	s.seedOwed = seedNewTitle(&s.snap, &s.titlePinned, opts)
	s.scanner = newSkillScanner(s.scanSkills, s.applySkills)
	return s
}

// seedNewTitle is a NEW session's title seed (plan 043 P8; Options.Title):
// its title as the ingestion scrub leaves it — the one SetTitle stores — and
// its pin, when it was built with one; nothing for a load (LoadSessionID),
// whose seed is its replay's, nor for a session given no title. It reports
// whether it seeded one, which the session's first event then owes
// (AnnounceSeed). Both sessions, live and native, call it from their
// constructors, holding no lock: nothing can reach the session yet.
func seedNewTitle(snap *Snapshot, pinned *bool, opts Options) bool {
	if opts.LoadSessionID != "" {
		return false
	}
	title := sanitizeText(opts.Title)
	if title == "" {
		return false
	}
	snap.Title = title
	*pinned = opts.TitlePinned
	return true
}

// AnnounceSeed is the session's SeedAnnouncer (branch review B9): the title it
// was created with, as one title-only delta — enqueued with the snapshot's
// title read in the same section, craze's own shape, no cause — once, and
// nothing for a session with none. The engine calls it once its observer is
// on the log, before Start; enqueued and not flushed here, as every delta
// this session makes before its install is (the engine waits for it).
func (s *session) AnnounceSeed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.seedOwed {
		return false
	}
	s.seedOwed = false
	title := s.snap.Title
	s.enqueueDeltaLocked("", Event{}, &StateDelta{Title: &title})
	return true
}

// provider is the agent behind this session; nil Options.Provider is cursor.
// binaryNotFound is acp's lookup failure with what to do about it (plan 037
// LC-3), added here because only here are the provider and the config file
// known: "…; install it, or set [agents].<id> in <config file>". acp's own
// words — the "agent binary not found: " prefix, what it looked for — are
// kept as they are.
func binaryNotFound(err error, id string) error {
	config := paths.ConfigPath()
	if config == "" {
		config = "config.toml"
	}
	return fmt.Errorf("%w; install it, or set [agents].%s in %s", err, id, config)
}

func (s *session) provider() Provider {
	if s.opts.Provider != nil {
		return *s.opts.Provider
	}
	return CursorProvider()
}

// clientRef reads the spawned client under the lock; it is nil before Start
// assigns it and after a concurrent Close.
func (s *session) clientRef() *acp.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

func (s *session) Events() <-chan Event {
	return s.log.Primary()
}

// Subscribe and Incarnation are the session's EventSource: its log's.
func (s *session) Subscribe(o SubscribeOptions) (*Subscription, error) { return s.log.Subscribe(o) }
func (s *session) Incarnation() string                                 { return s.log.Incarnation() }

// EventLog is the session's LogOwner (plan 021 §3.3): the log a component above
// the seam publishes into, so that what it records lands in this session's one
// sequence, ahead of or behind the session's own events by nothing but order.
func (s *session) EventLog() *EventLog { return s.log }

// Now is the session's Clocked (plan 021 §3.9): the clock emitCtx stamps At
// from, so a caller above the seam stamps from the same one.
func (s *session) Now() time.Time { return time.Now() }

// Asks is the session's AskSource (plan 021 §3.6): the registry a client above
// the seam lists and answers through engine.Control.
func (s *session) Asks() *AskRegistry { return s.asks }

var (
	_ EventSource   = (*session)(nil)
	_ LogOwner      = (*session)(nil)
	_ Clocked       = (*session)(nil)
	_ AskSource     = (*session)(nil)
	_ SeedAnnouncer = (*session)(nil)
	_ SeedAnnouncer = (*nativeSession)(nil)
)

// Start spawns the agent and sets the session up. Its body is start; what is
// here is the journal's half (plan 020 §3.5): a failure is noted before the
// session tears down what it built, because Close is the log's admission
// cutoff and a note written after it would be counted and dropped. teardown
// says the failure is one of those the body used to answer with an inner
// Close; the paths that only give the start back (unstart) keep doing that.
// A Close racing this start can cut that admission first, which
// noteStartFailed accepts and counts. A failure is put in the agent's own
// words (decorateStartErr) before it is noted, so the note and the error
// returned say the same.
func (s *session) Start(ctx context.Context) error {
	teardown, err := s.start(ctx)
	if f := s.fatalErr(); f != nil {
		// A login the gate refused while the start ran (a push after the
		// first) stops the session: the start fails with it, whatever call it
		// cut short, and tears down what a successful start built.
		if err == nil {
			teardown = true
		}
		err = f
	}
	if err == nil {
		return nil
	}
	err = s.decorateStartErr(err)
	s.log.noteStartFailed(err)
	if teardown {
		if s.opts.KeepLogOnFailedStart {
			// Everything the start built is torn down — the agent, its
			// transport, the asks — and the log stays open for its host
			// (Options.KeepLogOnFailedStart): the session's Close closes it.
			s.teardown()
		} else {
			_ = s.Close()
		}
	}
	return err
}

func (s *session) start(ctx context.Context) (teardown bool, _ error) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return false, fmt.Errorf("agent: session already started")
	}
	if s.closed {
		s.mu.Unlock()
		return false, fmt.Errorf("agent: session closed")
	}
	s.started = true
	s.mu.Unlock()

	p := s.provider()
	args := p.Args(s.opts.ExtraArgs, s.opts.Force)
	// What a provider refuses outright — a mode its static table has none of
	// (claude's and agy's ask), claude's --fast — is refused before anything
	// is spawned.
	if err := s.startRefusal(); err != nil {
		s.unstart()
		return false, err
	}

	cwd := s.opts.Workspace
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			s.unstart()
			return false, err
		}
	}
	cwd, err := filepath.Abs(cwd)
	if err != nil {
		s.unstart()
		return false, err
	}

	// The agent binary is resolved exactly once, here, and that one path is
	// both what is spawned and what the session note records (plan 020 §3.5).
	// Asking twice — once inside the spawn, once again for the note — was
	// enough for a PATH change, a changed CRAZE_AGENT_BIN or a candidate
	// swapped on disk between the two lookups to put a binary in the note that
	// the session never ran, or to leave the note empty when the second lookup
	// found nothing.
	//
	// Handing the answer back to Spawn as its Binary changes nothing about the
	// spawn: resolving is the first thing Spawn does, an explicit Binary is
	// what it resolves (so CRAZE_AGENT_BIN's precedence is applied here, in
	// the same call, and the candidates below it are unreachable either way),
	// and a resolved path resolves to itself — exec.LookPath returns an
	// executable it is handed by path unchanged, and an absolute path it
	// refuses still passes Spawn's own os.Stat fallback, which is where such a
	// path came from. Candidates are left out for that reason: with a resolved
	// Binary they can never be reached.
	//
	// Under NoBinaryEnv the lookup leaves CRAZE_AGENT_BIN out (plan 032
	// §3.11, P7): the caller has decided the variable is not this session's.
	resolve := acp.ResolveBinaryCandidates
	if s.opts.NoBinaryEnv {
		resolve = acp.LookupBinary
	}
	binary, err := resolve(s.opts.Binary, s.provider().Bins())
	if err != nil {
		s.unstart()
		return false, binaryNotFound(err, s.provider().Name())
	}
	if testAfterBinaryResolved != nil {
		testAfterBinaryResolved()
	}
	// The companion binary (claude's `claude`, plan 052 § A2), resolved from
	// the environment the agent will see, and that environment itself
	// (spawnEnv, § A3): on every spawn path — the TUI's, a host's, the hub's,
	// craze prompt's — since every one of them starts here.
	companion, err := p.ResolveCompanion(s.childEnv())
	if err != nil {
		s.unstart()
		return false, fmt.Errorf("agent: %w", err)
	}
	env := p.spawnEnv(s.opts.Env, companion, cwd)
	// claude's preflight (§ A4), at the very paths the spawn uses, under the
	// environment it spawns with, before anything is spawned.
	if p.isClaude() {
		// The overage guard's trip record first (plan 052 § D3), at the paths
		// the session resolves once, here (review C5c item 3): while it holds,
		// no claude session starts on this machine.
		if err := overageRefusalAt(s.recordPaths()); err != nil {
			s.unstart()
			return false, err
		}
	}
	info, err := p.preflight(ctx, binary, companion, env, cwd)
	if err != nil {
		s.unstart()
		return false, err
	}
	if p.isClaude() {
		// The plan the status row names (§ D2).
		s.mu.Lock()
		s.usage.plan = sanitizeLine(info.SubscriptionType)
		s.mu.Unlock()
	}
	client, err := acp.Spawn(acp.SpawnOptions{
		Binary: binary,
		Args:   args,
		// The session's own directory: the adapter's auth probe reads that
		// project's settings (§ A4, R2-1), as every agent reads its project.
		Dir:     cwd,
		Env:     env,
		Stderr:  s.stderrSink(),
		Dialect: p.Dialect(),
	})
	if err != nil {
		s.unstart()
		return false, err
	}
	// Told before anything else can happen to the child — a Close that ran
	// while it spawned shuts it down just below — so a host that records it
	// never misses a group that existed. A group that cannot be recorded
	// ends the agent here, exactly as a Close racing the spawn ends it, and
	// fails the start as a spawn that failed does: an agent its host never
	// wrote down is one the host's spawner could never end after the host.
	// The one agent a record cannot cover is one whose host is killed
	// outright (SIGKILL) between the fork above and this call — accepted
	// (plan 030 X22): a spawner kills its host outright only after its
	// SIGTERM has gone unanswered for a whole grace.
	if g := s.opts.AgentGroup; g != nil {
		if err := g(client.ProcessGroup()); err != nil {
			_ = client.Close()
			s.unstart()
			return false, fmt.Errorf("agent: the agent's process group could not be recorded: %w", err)
		}
	}
	// Close may have run while we were spawning; adopt the child only if the
	// session is still open, otherwise reap it here so it cannot be orphaned.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = client.Close()
		return false, fmt.Errorf("agent: session closed")
	}
	s.client = client
	s.mu.Unlock()
	client.SetUpdateHandler(s.onUpdate)
	client.SetSettingsHandler(s.onSettingsReply)
	client.SetSubagentHandler(s.onSubagent)
	client.SetPermissionHandler(s.onPermission)
	client.SetRefusedRequestHandler(s.onRefusedRequest)
	client.SetAskHandler(s.onAskQuestion)
	client.SetPlanHandler(s.onCreatePlan)
	client.SetTodosHandler(s.onUpdateTodos)
	client.SetTaskHandler(s.onTaskReceipt)
	client.SetEarlyAnswerHandler(s.onEarlyAnswer)
	client.SetInterjectionHandler(func(n acp.InterjectionNotification) {
		s.onInterjection(interjectionText{Text: n.Text})
	})
	client.SetForeignTurnHandler(s.onACPForeignTurn)
	if p.isClaude() {
		// The foreign-turn state machine's limits (plan 052 § E1): the
		// defaults, unless a test shortened them.
		if claudeForeignTiming != nil {
			client.SetForeignTiming(*claudeForeignTiming)
		}
	}
	client.SetAuthStatusHandler(s.onAuthStatus)
	if p.isClaude() {
		// The plan's limit and the overage guard (plan 052 § D2, § D3).
		client.SetRateLimitHandler(s.onClaudeRateLimit)
	}
	// The last check before a prompt's bytes go out (review C2b 2): held
	// while claude's fast mode is being reset, refused once the session has
	// stopped or while the overage guard's trip record holds. Cursor and grok
	// never have any of these.
	client.SetPromptGate(s.promptGate)
	if p.isClaude() {
		// A child whose agent is gone never reports again: its row ends
		// with the transport (review C4 item 3).
		go s.retireChildrenAtEnd(client)
	}
	if p.rowsOutliveCall() {
		// So does a tool-backed row no turn settles (plan 053 § D4).
		go s.retireToolRowsAtEnd(client)
	}

	initRes, err := client.Initialize(ctx)
	if err != nil {
		return true, err
	}
	if p.isClaude() {
		// The effective-login gate (§ A4): the adapter's own word on which
		// login pays, before anything that could spend it.
		if err := s.awaitLogin(ctx); err != nil {
			return true, err
		}
	}
	if methodID, meta, ok := s.authMethod(initRes, cwd); ok {
		if err := client.Authenticate(ctx, methodID, meta); err != nil {
			return true, fmt.Errorf("%w (run `%s`)", err, s.provider().LoginHint())
		}
	} else if len(initRes.AuthMethods) > 0 && len(s.provider().AuthMethodIDs()) > 0 {
		// The daemon offered only methods craze will not start (interactive
		// browser login); say how to fix it instead of hanging later.
		return true, fmt.Errorf("agent: no supported auth method (run `%s`)", s.provider().LoginHint())
	}
	// The disk scan runs before session/new so the first snapshot the session
	// ever publishes already carries its plugins; a catalog update that beats
	// session/new home then has entries to resolve against.
	plugins := s.discoverPlugins(cwd)
	// The disk skills, for the same reason and at the same point (plan 043
	// P5's install trigger): the install's catalog already lists them, so a
	// client attaching once the session is up sees them in its first snapshot
	// rather than in a delta a scan sends a moment later. On Start's goroutine
	// and under no lock, as the plugin scan is; the scanner is not armed yet,
	// so no other scan can be running. Every later scan is the scanner's.
	//
	// The walk is bounded by Start's own context as well as the scanner's
	// (Close): a tree of ordinary files can take a while to walk — the 256
	// bound counts SKILL.md candidates only — and a start that was given up
	// on must end as promptly here as it would in session/new (astra C1).
	home := HomeDir()
	skills, err := s.installWalk(ctx, cwd, home)
	if err != nil {
		return true, err
	}
	s.mu.Lock()
	s.plugins = plugins
	s.skills = skills
	s.skillDir, s.skillHome = cwd, home
	// An agent that did not say takes none: ACP's baseline is text.
	s.promptImage, _ = initRes.PromptImage()
	s.mu.Unlock()
	// A load replaces session/new entirely: there is no fallback, because a
	// silent new session is the one outcome a user who typed --continue must
	// never get (plan 013 §3.8).
	loading := s.opts.LoadSessionID != ""
	var snap Snapshot
	if loading {
		if err := s.loadSession(ctx, client, initRes, cwd, binary); err != nil {
			return true, err
		}
	} else {
		sess, err := client.NewSession(ctx, cwd, s.sessionParams(false))
		if err != nil {
			// A logged-out agy's -32000 is an auth error naming its login
			// (plan 053 § A3); every other provider's is as it was.
			return true, s.provider().classifyAuth(err)
		}
		snap = snapshotFromNewProvider(sess, s.provider(), initRes)
		snap.Provider = s.provider().Info()
		snap.SessionID = sess.SessionID
		s.mu.Lock()
		s.sessionID = sess.SessionID
		s.mu.Unlock()
		// Noted with s.mu released, as every note is (plan 020 §3.5); a
		// Close in that window drops it, which noteSession accepts and counts.
		s.log.noteSession(journal.SessionNote{ProviderSessionID: sess.SessionID, AgentBinary: binary})
	}
	// The --ask/--plan/--model tail: it runs after session setup either way. On
	// a load that means after the restored snapshot has been installed and the
	// replay bracket closed, so it writes through s.mu instead of into a
	// snapshot that has not been published yet.
	if p.isClaude() {
		// The start mode, fast off and a load's recorded model went in the
		// setup request; what the adapter applied is read back (§ B3).
		if err := s.claudeSettle(ctx, client, loading, &snap); err != nil {
			return true, err
		}
	} else if s.opts.Mode != "" {
		modes := snap.Modes
		if loading {
			modes = s.Snapshot().Modes
		}
		modeID, ok := ResolveMode(s.opts.Mode, modeIDs(modes))
		if !ok {
			return true, fmt.Errorf("agent: session did not advertise mode %q", s.opts.Mode)
		}
		if err := client.SetMode(ctx, modeID); err != nil {
			return true, err
		}
		s.settleMode(loading, &snap, modeID)
	}
	if loading && p.restoresAfterLoad() {
		// The model and effort the index row recorded, which agy's load
		// forgot (plan 053 § C4): before --model, which outranks them, and
		// --effort, which is set against the restored model's catalog.
		if err := s.restoreRecorded(ctx, client); err != nil {
			return true, err
		}
	}
	if s.opts.Model != "" {
		// --model is a model change like SetModel's, by the same path (plan 025
		// design 2, panel astra 6): one set_config_option on the model's option
		// when the catalog has one, whose reply carries the new model's catalog,
		// and set_model otherwise. Either way the reply is installed by the read
		// loop (onSettingsReply) — into s.snap, in arrival order — which is also
		// where the change's marker is armed or cleared (r27 finding 2: a first
		// model option carrying the model the agent had BEFORE --model must not
		// roll it back). What announces it carries the Model section at the
		// model the read loop left — the load's delta below, or the new
		// session's install — so the model the install moved is never owed past
		// it (modelUnannounced).
		if !loading {
			// On a new session the snapshot session/new answered has not been
			// installed yet: it is Start's local snap. The reply's install works
			// on s.snap, so s.snap is given the catalog and model that answer
			// brought — unless an update of the agent's own has already written
			// them since, which is newer and is kept exactly as the install
			// would keep it (agentWrote). The path is chosen against the same
			// catalog, and the previous model's options a set_model drops are
			// the ones session/new advertised.
			s.mu.Lock()
			if !s.agentWrote.config {
				s.snap.Config = cloneConfig(snap.Config)
			}
			if !s.agentWrote.model {
				s.snap.CurrentModel = snap.CurrentModel
			}
			s.mu.Unlock()
		}
		if err := s.changeModel(ctx, client, s.opts.Model); err != nil {
			return true, startModelRefusal(s.opts.Model, err)
		}
		s.mu.Lock()
		if loading {
			// On a load the snapshot has already been published, so the change
			// is announced here, in one delta carrying both sections as the read
			// loop left them — the Model section it always carried, and the
			// catalog the new model came with (or the previous model's options
			// dropped: grok answers a load with no catalog at all, which
			// leaves nothing to drop).
			s.enqueueDeltaLocked("", Event{}, s.modelDeltaLocked())
		} else {
			// On a new session the install below publishes it: the override's
			// result goes into the snapshot that install carries, with no delta
			// of its own. An update that lands after this and before the install
			// is newer still, and the install keeps it by the same marks as any
			// other (agentWrote), except that --model outranks a mark for the
			// model section, as it always has.
			snap.Config = cloneConfig(s.snap.Config)
			snap.CurrentModel = s.snap.CurrentModel
		}
		// claude's model in use belongs to the options it was reported under
		// (L3 F1), and --model just changed them (review C5b item 9).
		s.inUseCheckLocked()
		s.mu.Unlock()
	}
	// The --effort/--fast tail (plan 032 §3.11, P6): after --model, so against
	// the catalog of the model the session starts on, and still inside Start,
	// so before anything can admit a prompt.
	if err := s.startSettings(ctx, client, loading, &snap); err != nil {
		return true, err
	}
	if loading {
		// Fast mode on in the published catalog is set off before the start
		// returns, or the start fails (review F1).
		if err := s.ensureFastOff(ctx); err != nil {
			return true, err
		}
		// The load's install has published the catalog (loadSession), and the
		// end bracket is out: scans may run from here.
		s.scanner.arm()
		return false, nil
	}
	if s.beforeInstall != nil {
		s.beforeInstall()
	}
	s.mu.Lock()
	// The agent can have moved a section BEFORE this install runs, and such an
	// update is NEWER than the response snapshot: the client starts dispatching
	// live updates to onUpdate the moment session/new's reply installs the
	// session id (acp's NewSession), and one the agent sent BEFORE that reply is
	// dispatched inside NewSession on this very goroutine (flushSessionUpdates).
	// Assigning the response snapshot over such a section would roll the session
	// back, and — worse — publish an install delta contradicting the delta that
	// update has already enqueued, so a client folding the stream would end on
	// the older value for good (r27 finding 1).
	//
	// So each section the agent has written is KEPT and every other one takes
	// the response snapshot, all under the one lock the marks are set under, and
	// the single install delta below carries the MERGED state in full. State
	// order is then event order: the update's delta first, this one behind it
	// and agreeing with it.
	//
	// craze's own --mode/--model tail outranks a mark for its section: it is the
	// LAST thing craze told the agent, whereas an update that arrived in this
	// window may be the agent announcing the value it held before.
	//
	// A PINNED title is kept the same way (plan 043 P8): the title a create
	// seeded (newSession) — session/new's reply names no session, and
	// installing its "" over the user's name would drop it from the snapshot
	// and the install delta alike. (A SetTitle made on the session itself
	// ahead of the install is kept by the same rule; none comes through the
	// engine, which refuses a rename while the session starts.) An agent's
	// title in this window never got past the pin (onUpdate), so what is kept
	// is the user's.
	if s.agentWrote.title || s.titlePinned {
		snap.Title = s.snap.Title
	}
	if s.agentWrote.mode && s.opts.Mode == "" {
		snap.CurrentMode = s.snap.CurrentMode
	}
	if s.agentWrote.config {
		snap.Config = s.snap.Config
	}
	if s.agentWrote.model && s.opts.Model == "" {
		snap.CurrentModel = s.snap.CurrentModel
	}
	commands := s.snap.Commands
	s.snap = snap
	if len(s.snap.Commands) == 0 {
		s.snap.Commands = commands
	}
	// The window is over: nothing after this install has an older snapshot to be
	// protected from, and the marks are cleared with it.
	s.installPending = false
	s.agentWrote = agentSections{}
	// The model list the merged catalog offers, for a provider whose list is
	// its model option (configModels): the response's list is session/new's,
	// and an update kept above — or a --model/--effort reply copied into snap
	// — may have changed the option since (review branch item 5). A list that
	// changed rides the install delta below.
	s.configModelsLocked()
	// Same locked section as the carry-over on purpose: the names resolve
	// against whatever commands survived it, so an update that arrived early
	// is honoured and one that arrives next redoes the work.
	s.snap.Plugins = s.resolvePluginsLocked()
	// And the catalog built from all of it — the modes session/new brought,
	// the commands and plugin rows just settled, the skills Start scanned —
	// in the same section, so the install delta restates it (plan 043 P3).
	s.snap.Slash = SlashCatalogFor(s.snap, s.skills).Items
	// The install is a change like any other, and it is the first one a client
	// folding the stream ever sees: without it, everything session/new brought
	// — the mode, the model, the options, the catalog, the resolved plugins,
	// and the --mode/--model tail written into `snap` above — would be in
	// Snapshot() and in no delta at all, and a folding client would be
	// permanently behind (r23 finding 2). One delta, carrying every section the
	// install wrote, in the section that wrote them; Event.Mode and Event.Text
	// stay empty, because initialisation is nobody's agent update.
	//
	// Enqueued and NOT flushed: a new session's Start may not wait on the
	// primary's reader, because a caller is allowed not to be one until Start
	// has returned — `craze prompt` is exactly such a caller (r25 finding 1).
	// What the flush bought is not lost. Every settings delta there will ever
	// be goes through this same outbox, in the order its section took s.mu, so
	// this one stays ahead of all of them and a client that folds them is
	// never behind; and the engine flushes the outbox before it runs a turn, so
	// a turn's own output cannot be numbered ahead of it either. What may now
	// precede it is an event the read loop publishes directly — a foreign turn
	// the agent was already running — which carries no settings and so moves
	// nothing.
	s.enqueueDeltaLocked("", Event{}, s.installDeltaLocked())
	s.mu.Unlock()
	// An update of the agent's own that turned fast mode on while the install
	// was pending was kept by it and checked by nothing (keepFastOffLocked
	// waits for the install): it is set off here, before the start returns,
	// or the start fails (review F1).
	if err := s.ensureFastOff(ctx); err != nil {
		return true, err
	}
	// The catalog is published, so a scan's result has something to be
	// compared against: requests run from here, and one made during Start —
	// an attach to a host whose session was still starting — runs now.
	s.scanner.arm()
	return false, nil
}

// startSettings is Start's last tail (plan 032 §3.11, P6; startsettings.go):
// --effort, then --fast/--no-fast, each chosen against the catalog the
// --ask/--plan/--model tail left — the model's own, once --model has moved it
// — and set by the one call a setting is (session/set_config_option), whose
// reply the read loop installs (onSettingsReply) before the call returns. A
// value the option already holds is not sent.
//
// On a new session nothing is announced here, as the --model tail announces
// nothing: the install that follows publishes the catalog this left, in its
// one delta. On a load, whose snapshot is published already, the set is
// SetConfig's own, delta and all, as the load's --model is (r23 finding 2).
//
// A setting that matches nothing, or that the session has no control for, is
// skipped and noted; one the agent refuses — it answered the call with an
// error — is noted and the start goes on. Any other failure (the context
// ended, the agent went away, a reply that could not be read) fails the start,
// as the --mode/--model tails' do — and so does a set the agent leaves
// unanswered for startSettingWait (startSet).
func (s *session) startSettings(ctx context.Context, client *acp.Client, loading bool, snap *Snapshot) error {
	effort := strings.TrimSpace(s.opts.Effort)
	if effort == "" && s.opts.Fast == nil {
		return nil
	}
	notes := startNotes{log: s.log, say: func(line string) {
		if w := diagWriter(s.opts); w != nil {
			fmt.Fprintln(w, "craze: "+line)
		}
	}}
	if effort != "" {
		opt := s.startOption(loading, snap, EffortOption)
		value, why := effortValue(opt, effort)
		if why != "" {
			notes.effortUnmatched(effort, why, opt)
		} else if err := s.startSet(ctx, client, loading, snap, opt, value, "--effort "+effort); err != nil {
			if !refusedByAgent(err) {
				return err
			}
			notes.refused("effort", "--effort "+effort, opt.ID, value, err)
		}
	}
	if s.opts.Fast != nil {
		on := *s.opts.Fast
		opt := s.startOption(loading, snap, FastOption)
		if value, ok := fastValue(opt, on); !ok {
			notes.fastUnmatched(on)
		} else if err := s.startSet(ctx, client, loading, snap, opt, value, fastFlag(on)); err != nil {
			if !refusedByAgent(err) {
				return err
			}
			notes.refused("fast", fastFlag(on), opt.ID, value, err)
		}
	}
	return nil
}

// restoreRecorded is a load's restore of the model and effort its session
// index row recorded (plan 053 § C4), for a provider whose load answers on its
// own default whatever the request carried (restoresAfterLoad: agy resets to
// neon/high). It runs on the load path only, after the restored snapshot is
// installed and published, and before the --model and --effort tails:
//
//   - --model given: nothing recorded applies — the user chose a model, and
//     its effort is the agent's default for it unless --effort says one (a
//     suffixed --model, gemini-4-neon-high, says both).
//   - otherwise the recorded model, then — unless --effort says one, which
//     startSettings then sets against the same catalog — the recorded effort.
//
// The model goes first, by the path any model change takes (changeModel), and
// the effort is chosen against the catalog the model's reply left: agy resets
// or drops thought_level on a switch. A step whose value the session already
// holds is skipped; a model with no effort option skips the effort and says
// so. A refusal of a recorded value (-32602, -32601) is not fatal: the session
// keeps the agent's and says which two (noteRecordedRefused). An auth error,
// a transport failure, or a set unanswered past startSettingWait fails the
// start, as any start setting's does. What the replies installed is announced
// in one delta carrying the Model and Config sections, as the load's --model
// is.
func (s *session) restoreRecorded(ctx context.Context, client *acp.Client) error {
	if s.opts.Model != "" {
		return nil
	}
	moved := false
	if want := strings.TrimSpace(s.opts.LoadModel); want != "" && s.currentModel() != want {
		set, err := s.restoreSet(ctx, "the recorded model "+want, func(c context.Context) error {
			return s.changeModel(c, client, want)
		}, func() { s.noteRecordedRefused("model", "on", want, s.currentModel()) })
		if err != nil {
			return err
		}
		moved = moved || set
	}
	if want := strings.TrimSpace(s.opts.LoadEffort); want != "" && strings.TrimSpace(s.opts.Effort) == "" {
		s.mu.Lock()
		opt := EffortOption(Snapshot{Provider: s.provider().Info(), Config: s.snap.Config})
		model := s.snap.CurrentModel
		s.mu.Unlock()
		value, why := effortValue(opt, want)
		refused := func() { s.noteRecordedRefused("effort", "at", want, opt.Current) }
		switch {
		case opt == nil:
			s.noteRecordedUnoffered(want, model)
		case opt.Current == want:
		case why != "":
			refused()
		default:
			set, err := s.restoreSet(ctx, "the recorded effort "+want, func(c context.Context) error {
				_, err := client.SetConfig(c, opt.ID, value)
				return err
			}, refused)
			if err != nil {
				return err
			}
			moved = moved || set
		}
	}
	if moved {
		s.mu.Lock()
		s.enqueueDeltaLocked("", Event{}, s.modelDeltaLocked())
		s.inUseCheckLocked()
		s.mu.Unlock()
	}
	return nil
}

// restoreSet runs one of restoreRecorded's sets, bounded as a start setting's
// set is (startSettingWait), and reports whether it was set. The agent's
// refusal of the recorded value (recordedRefused) is not fatal: refused notes
// it. Any other failure is said as the start would say it: an auth error in
// the provider's words (classifyAuth), the bound naming what, anything else
// as it is.
func (s *session) restoreSet(ctx context.Context, what string, set func(context.Context) error, refused func()) (bool, error) {
	setCtx, cancel := context.WithTimeoutCause(ctx, startSettingWait, errStartSettingWait)
	defer cancel()
	err := s.provider().classifyAuth(startSetFailure(setCtx, set(setCtx), what))
	switch {
	case err == nil:
		return true, nil
	case recordedRefused(err):
		refused()
		return false, nil
	}
	return false, err
}

// recordedRefused reports whether err is the agent refusing a recorded value
// itself — -32602, a value it does not offer, or -32601, a call it does not
// have — which leaves the session on its own value. Any other error is not.
func recordedRefused(err error) bool {
	var rpc *acp.RPCError
	return errors.As(err, &rpc) && rpc != nil && (rpc.Code == acp.CodeInvalidParams || rpc.Code == acp.CodeMethodNotFound)
}

// currentModel is the session's current model.
func (s *session) currentModel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snap.CurrentModel
}

// startOption is the option find picks out of the catalog a start setting is
// chosen from: s.snap's. On a new session — whose snapshot session/new
// answered is still Start's local snap — s.snap is first given that
// snapshot's catalog and model, unless an update of the agent's own has
// written them since: the --model tail's own priming, which a start without
// --model has not done, and which repeats as a no-op after it. It is also what
// the set's reply is installed against (applyConfigLocked), so the model
// option it holds is never read as a first appearance.
func (s *session) startOption(loading bool, snap *Snapshot, find func(Snapshot) *ConfigOption) *ConfigOption {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !loading {
		if !s.agentWrote.config {
			s.snap.Config = cloneConfig(snap.Config)
		}
		if !s.agentWrote.model {
			s.snap.CurrentModel = snap.CurrentModel
		}
	}
	return find(Snapshot{Provider: s.provider().Info(), Config: s.snap.Config})
}

// startSet sets opt to value for startSettings; flag is the setting as the
// user asked for it. A new session's result is copied back into Start's local
// snap, which the install publishes — the catalog and the model as the read
// loop left them, the --model tail's own copy-back. A load's goes through
// SetConfig, whose delta announces it; an option the answered catalog no
// longer lists (ErrOptionGone) was still set.
//
// The set is bounded by startSettingWait (plan 032 X47): an agent that has
// not answered it by then fails the start, naming flag. A refusal is an
// answer, and the caller's own context ending is returned as it is.
func (s *session) startSet(ctx context.Context, client *acp.Client, loading bool, snap *Snapshot, opt *ConfigOption, value, flag string) error {
	if opt.Current == value {
		return nil
	}
	setCtx, cancel := context.WithTimeoutCause(ctx, startSettingWait, errStartSettingWait)
	defer cancel()
	var err error
	if loading {
		if _, err = s.SetConfig(setCtx, "", opt.ID, value, ""); errors.Is(err, ErrOptionGone) {
			err = nil
		}
	} else if _, err = client.SetConfig(setCtx, opt.ID, value); err == nil {
		s.mu.Lock()
		snap.Config = cloneConfig(s.snap.Config)
		snap.CurrentModel = s.snap.CurrentModel
		s.mu.Unlock()
	}
	return startSetFailure(setCtx, err, flag)
}

// errStartSettingWait is the cause startSet's own bound ends its set with.
var errStartSettingWait = errors.New("agent: a start setting's set went unanswered")

// startSetFailure is what startSet returns for err, its set's outcome under
// setCtx: the bound's own failure, naming flag, when it was startSettingWait
// that ended the set — told by setCtx's cause, which the bound records when it
// fires and which a caller's cancellation after it does not overwrite — and
// err as it is otherwise.
func startSetFailure(setCtx context.Context, err error, flag string) error {
	if err != nil && errors.Is(err, context.DeadlineExceeded) && errors.Is(context.Cause(setCtx), errStartSettingWait) {
		return fmt.Errorf("agent: %s: the agent did not answer its set within %s", flag, startSettingWait)
	}
	return err
}

// refusedByAgent reports whether err is the agent's own answer refusing a
// call — a JSON-RPC error response — rather than the call failing to be
// answered at all.
func refusedByAgent(err error) bool {
	var rpcErr *acp.RPCError
	return errors.As(err, &rpcErr)
}

// markAgentWroteLocked records that one of the AGENT's own updates has written
// a snapshot section while the session/new install is still pending, so that
// install keeps the section rather than the older response snapshot (start, r27
// finding 1). It is a no-op once the install has run — there is nothing left to
// protect the section from — and on the load path, which records nothing at
// all, because a load's result is the authority over everything its replay said
// (r23 finding 2). s.mu is held.
func (s *session) markAgentWroteLocked(set *bool) {
	if s.installPending {
		*set = true
	}
}

// noteDirectModelSetLocked records that a model change of craze's own has just
// succeeded — a session/set_model, or since plan 025 the set_config_option on
// the model's option that replaces it wherever the catalog has one — made
// while CurrentModel held before (its value immediately before this set), by
// adding before to modelBeforeSet — UNLESS cfg, the catalog the change left
// installed, already advertises a model-category option, in which case no
// marker is needed or wanted: the stale re-list rule already covers a report
// from an option that exists (applyConfigLocked, "or the previous option's
// value differs"), and any marker armed by an EARLIER set_model, made before
// the option existed, is cleared rather than left to outlive an appearance it
// was never for. s.mu is held.
func (s *session) noteDirectModelSetLocked(cfg []ConfigOption, before string) {
	if ModelConfigOptionIn(cfg) != nil {
		s.modelBeforeSet, s.modelBeforeAny = nil, false
		return
	}
	if s.modelBeforeAny {
		// Already conservative: there is nothing a further value could add.
		return
	}
	if s.modelBeforeSet[before] {
		return
	}
	if len(s.modelBeforeSet) >= modelBeforeSetCap {
		// The bound (r30 finding 6). Keeping the values themselves is what lets
		// the first appearance tell a stale report from a real change, and it
		// is worth a small set and no more: a session that has made this many
		// direct sets with no model option in sight gives that up and suppresses
		// the first appearance whatever it says, rather than remembering an
		// unbounded history of values it may never be asked about.
		s.modelBeforeSet, s.modelBeforeAny = nil, true
		return
	}
	if s.modelBeforeSet == nil {
		s.modelBeforeSet = map[string]bool{}
	}
	s.modelBeforeSet[before] = true
}

// modelBeforeSetCap bounds modelBeforeSet. Eight distinct pre-set values is
// far past anything a real session reaches before its agent advertises a model
// option at all — cursor advertises one from session/new, and grok
// advertises one as soon as they list anything — and the overflow answer
// suppresses rather than adopts, so the bound can be small.
const modelBeforeSetCap = 8

// installDeltaLocked is one delta carrying every section of the snapshot, in
// full, as it now stands: what a snapshot INSTALL leaves behind. s.mu is held.
//
// Both installs — session/new's and session/load's — write whole sections at
// once, and ONE delta per install carrying all of them is what keeps a client
// that folds the stream level with Snapshot() (plan 021 §3.8, r23 finding 2). A
// section the install happened not to move is restated rather than left out:
// restating a fact that is already true costs a client nothing, and leaving a
// section out on the strength of "it did not change this time" is the omission
// the finding is about. Title included — a session/new snapshot has none, and
// "there is no title" is a fact the stream has to be able to say.
func (s *session) installDeltaLocked() *StateDelta {
	title, mode, model := s.snap.Title, s.snap.CurrentMode, s.snap.CurrentModel
	return &StateDelta{
		Title:    &title,
		Mode:     &mode,
		Model:    &model,
		Config:   &ConfigState{Options: cloneConfig(s.snap.Config)},
		Commands: &CommandsState{Commands: append([]CommandInfo(nil), s.snap.Commands...)},
		Plugins:  &PluginsState{Plugins: append([]PluginCommand(nil), s.snap.Plugins...)},
		Slash:    &SlashCatalog{Items: cloneSlash(s.snap.Slash)},
	}
}

// stderrSink is where the agent child's stderr goes: the journal's tee when
// this session has one, and Options.Stderr itself otherwise.
func (s *session) stderrSink() io.Writer {
	if s.tee == nil {
		return s.opts.Stderr
	}
	return s.tee
}

// loadSession is Start's session/load path: the replay, bracketed.
//
// The bracket is a phase, not a wire tag — cursor replays with no _meta at all
// (plan 013 §2.1) — and it closes only once the restored snapshot is in place,
// so EventReplay{end} means "the session is ready to read", not merely "the
// wire went quiet". Everything the replay accumulated on the way through — tool
// rows, sub-agent rows, todos, commands, the seeded title — is kept: the load
// result is merged into the snapshot rather than assigned over it, which is the
// whole difference from the session/new path above.
//
// binary is the agent binary Start resolved and spawned, for the session note,
// which is written here because this is where Start learns the id: after the
// replay, and before the end bracket.
//
// Unlike the session/new path, this one DOES flush — twice, each behind a
// replay boundary. It may: a load already requires its caller to be reading the
// primary while Start runs, because the replay is published from the read loop
// and a transcript longer than the primary's buffer would otherwise wedge it
// (Session.Start). The TUI, which is the only caller that loads, arms its reader
// in the same batch as the start command. These flushes ask for nothing the
// replay did not already ask for (r25 finding 1).
func (s *session) loadSession(ctx context.Context, client *acp.Client, initRes *acp.InitializeResult, cwd, binary string) error {
	if !initRes.LoadSession() {
		// Nothing has reached the wire: an agent without the capability is
		// told so before the RPC rather than by its own error.
		return fmt.Errorf("agent: %s does not support session/load", s.provider().Name())
	}
	// The stored title and its pin are seeded *before* the replay. No agent
	// replays a session_info_update (plan 013 §2.1), so the index row craze
	// resolved the id from is the only place a resumed title can come from,
	// and the composer rule reads it from the first frame on.
	s.mu.Lock()
	seeded := false
	if title := sanitizeText(s.opts.Title); title != "" {
		s.snap.Title = title
		// In the section that seeds it, like every other title author: the
		// stored name is state a client mirrors, and without a delta a folding
		// client would never learn the resumed session's name at all (r23
		// finding 2). Event.Text stays empty — this is craze's own row from the
		// index, not the agent naming the session, so it prints no `title` line
		// and is never written back as an agent title.
		s.enqueueDeltaLocked("", Event{}, &StateDelta{Title: &title})
		seeded = true
	}
	if s.opts.TitlePinned {
		s.titlePinned = true
	}
	s.mu.Unlock()
	if seeded {
		// Outside the lock, and before the bracket opens: the seed is state the
		// session had BEFORE the replay, so it belongs ahead of ReplayStart
		// rather than somewhere inside a bracket it has nothing to do with.
		s.flushDelta()
	}

	s.emit(Event{Type: EventReplay, Replay: &ReplayInfo{Phase: ReplayStart}})
	s.replaying.Store(true)
	res, err := client.LoadSession(ctx, s.opts.LoadSessionID, cwd, s.sessionParams(true))
	if err != nil {
		// No end bracket: the load failed, so Start returns and closes the
		// client. Clearing the flag keeps a late notification from being
		// stamped replayed on its way into a channel nobody will read.
		s.replaying.Store(false)
		return s.provider().classifyAuth(err)
	}
	// Everything from here to ReplayDone waits on hctx, not on the
	// background or s.done alone: on claude it ends when the hold behind the
	// load's reply fails or the client closes (review C4c item 1), so a
	// stalled replay completion fails the load instead of hanging Start.
	hctx := client.LoadContext()
	if s.hooks.loadStall != nil {
		// A test's stalled replay completion: a wait that ends only with hctx.
		s.hooks.loadStall(hctx)
	}
	// The last chunks of a replayed prompt have no update behind them to push
	// them out, so replay end is their flush.
	s.flushReplayUserCtx(hctx)
	restored := snapshotFromNewProvider(res, s.provider(), initRes)
	s.mu.Lock()
	s.sessionID = res.SessionID
	// The merge. Models come from the result (else initialize's modelState),
	// modes from the result else the provider's fallback — grok returns
	// neither modes nor configOptions on a load — so the config chips are
	// simply absent after a resume, which plan 013 §4 documents. Tools,
	// Subagents, Todos, Commands, Plugins and Title keep whatever the replay
	// left behind.
	s.installModelsLocked(restored.Models)
	s.snap.Modes = restored.Modes
	s.snap.Config = restored.Config
	s.snap.CurrentModel = restored.CurrentModel
	s.snap.CurrentMode = restored.CurrentMode
	s.snap.SessionID = res.SessionID
	s.snap.Provider = s.provider().Info()
	s.snap.Plugins = s.resolvePluginsLocked()
	// The catalog over the restored modes and whatever commands the replay
	// left, with the skills Start scanned (plan 043 P3), restated below.
	s.snap.Slash = SlashCatalogFor(s.snap, s.skills).Items
	// This install is UNCONDITIONAL, which is the one place the load path and
	// the session/new path differ (r27 finding 1). The new-session install keeps
	// every section the agent wrote before it, because such an update is newer
	// than the response; here the opposite holds — the replayed updates arrive
	// BEFORE the reply by design and the reply overrules every one of them, so
	// nothing on this path records a mark at all (newSession's installPending).
	// The window in which the read loop could deliver a genuinely LIVE update —
	// after the reply, before this lock — does exist, but nothing here can tell
	// such an update from a replayed one: replaying stays true until the end
	// bracket, precisely because EventReplay{end} means "the restored snapshot
	// is installed". Protecting it would mean protecting the replay too, which
	// is the rule this install exists to enforce. The delta below still keeps
	// state order and event order the same, so a client that folds the stream
	// ends exactly where Snapshot() does.
	//
	// The restored sections, in the section that installed them. The replay
	// itself can have produced deltas of its own — an agent that replays a
	// current_mode_update or a config_option_update — and this result
	// CONTRADICTS them: it restores another mode, another config, or none at
	// all. Without a delta here a client that folds the stream would keep the
	// replayed values for ever while Snapshot() answered the restored ones
	// (r23 finding 2). Mode and Model are carried even when they are empty,
	// because "the load cleared it" is exactly what such a client has to learn.
	s.enqueueDeltaLocked("", Event{}, s.installDeltaLocked())
	s.mu.Unlock()
	// Before the end bracket, and outside the lock: EventReplay{end} means "the
	// restored snapshot is installed", so the delta that says what was
	// installed has to be committed ahead of it (§3.8's ordering rule for a
	// flush behind a boundary).
	_ = s.log.Flush(hctx, s.done)
	// Noted with s.mu released, as every note is (plan 020 §3.5); a Close in
	// that window drops it, which noteSession accepts and counts.
	s.log.noteSession(journal.SessionNote{ProviderSessionID: res.SessionID, LoadedFrom: s.opts.LoadSessionID, AgentBinary: binary})
	s.replaying.Store(false)
	s.emitCtx(hctx, Event{Type: EventReplay, Replay: &ReplayInfo{Phase: ReplayEnd}})
	if hctx.Err() != nil {
		return context.Cause(hctx)
	}
	// The one boundary (review C4 item 5): what claude sent after the load's
	// reply was held until here, and is routed now as live, foreign turns
	// and all, behind the end bracket. A hold that failed — past its bounds,
	// or its load's context over — fails the load (review C4b item 6).
	return client.ReplayDone()
}

// flushReplayUser emits the coalesced replayed prompt as exactly one EventUser.
// The builder is drained under the lock, so the read loop and Start racing to
// flush it cannot emit the same text twice.
func (s *session) flushReplayUser() { s.flushReplayUserCtx(context.Background()) }

// sessionHooks are one session's test seams, nil in production. They are the
// session's own, not package globals, because they run on goroutines a
// session starts — its retirement, its client's dispatch — which can outlive
// the test that made it: a global one test set while another test's leftover
// goroutine read it was a data race (CI run 44171562439). A test sets them
// before the goroutine that reads them starts.
type sessionHooks struct {
	// loadStall runs in a claude load right after the reply, with the context
	// the load's own waits use.
	loadStall func(context.Context)
	// subagentPublish runs between a roster change and its events'
	// publication.
	subagentPublish func(acp.SubagentNotification)
	// retireJoining runs in the retirement once the read loop has ended,
	// before it joins the claude dispatch.
	retireJoining func()
	// toolPublish runs in publishToolDelta between a main-session update's
	// merge and its publication.
	toolPublish func()
}

// flushReplayUserCtx is flushReplayUser whose publication gives up with ctx.
func (s *session) flushReplayUserCtx(ctx context.Context) {
	s.mu.Lock()
	text := s.replayUser.String()
	s.replayUser.Reset()
	s.mu.Unlock()
	if text == "" {
		return
	}
	s.emitCtx(ctx, Event{Type: EventUser, Text: text})
}

// discoverPlugins runs the provider's plugin scan for this workspace. It never
// fails: a --plugin-dir that is not there, and one handed to a provider that
// reads its plugins off the wire instead, are each one line on the session's
// stderr. Plugins are an extra, and a session that refused to start over one
// would be strictly worse than a session without them.
func (s *session) discoverPlugins(workspace string) []PluginEntry {
	scan := s.provider().PluginScan()
	// Both of this closure's lines are craze's own — "plugin dirs ignored for
	// …" below and "plugin dir skipped: …" from the package function — so
	// both go to Diag, not the agent's own Stderr lane (§3.7.1).
	diag := s.opts.Diag
	if diag == nil {
		diag = s.opts.Stderr
	}
	warn := func(msg string) {
		if diag == nil {
			return
		}
		fmt.Fprintln(diag, msg)
	}
	if !scan.Dirs && len(s.opts.PluginDirs) > 0 {
		warn("plugin dirs ignored for " + s.provider().Name())
	}
	return discoverPlugins(scan, workspace, HomeDir(), s.opts.PluginDirs, warn)
}

// resolvePluginsLocked names the discovered entries against what the agent has
// advertised so far. s.mu must be held: the snapshot's plugin list and the
// commands it was resolved against have to change together, or a prompt reading
// one and the menu drawing the other would disagree about what a name means.
func (s *session) resolvePluginsLocked() []PluginCommand {
	if len(s.plugins) == 0 {
		return nil
	}
	taken := make([]string, 0, len(s.snap.Commands))
	for _, c := range s.snap.Commands {
		taken = append(taken, c.Name)
	}
	return ResolvePluginNames(s.plugins, taken, !s.commandsSeen)
}

// pluginLookupLocked is every spelling the resolved rows can be typed by. It is
// derived rather than kept, so there is no third thing to rewrite in step with
// the other two: the menu's rows and the wire's lookup are the same list read
// twice under the same lock.
func (s *session) pluginLookupLocked() map[string]pluginTarget {
	return buildPluginLookup(s.plugins, s.snap.Plugins)
}

// authMethod is the provider's pick against what initialize advertised: the
// first of its preferred methods, for an agent running in cwd, that is offered
// and, when it needs an env key, backed by one. No advertised methods means no
// login.
func (s *session) authMethod(initRes *acp.InitializeResult, cwd string) (string, map[string]any, bool) {
	return s.provider().authFor(initRes, s.childEnv(), cwd)
}

// childEnv is the lookup for what the spawned agent will see: Options.Env
// replaces the parent environment when set, exactly as acp.Spawn applies
// it, and inherits it otherwise.
func (s *session) childEnv() func(string) string {
	if s.opts.Env == nil {
		return os.Getenv
	}
	return envLookup(s.opts.Env)
}

// envLookup is a lookup over env, KEY=value entries, the last entry of a key
// winning.
func envLookup(env []string) func(string) string {
	return func(key string) string {
		prefix := key + "="
		for i := len(env) - 1; i >= 0; i-- {
			if strings.HasPrefix(env[i], prefix) {
				return env[i][len(prefix):]
			}
		}
		return ""
	}
}

func (s *session) unstart() {
	s.mu.Lock()
	s.started = false
	s.mu.Unlock()
}

// catalogWait bounds the one wait of §3.3. Five seconds is longer than any
// catalog observed live and short enough that a prompt which will never be
// expanded is not held hostage to one. It is a var only so the tests can
// shorten it; nothing in craze writes it.
var catalogWait = 5 * time.Second

// startSettingWait bounds each start setting's set (startSet; plan 032 X47).
// The TUI's start and a detached host's both run Start under
// context.Background(), so without it an agent that advertises effort or fast
// and never answers the set would hold the start for ever: the engine never
// admits, and the host's idle cleanup waits on its readiness. It is a var only
// so the tests can shorten it; nothing in craze writes it.
var startSettingWait = 15 * time.Second

// awaitCatalog holds a prompt back, once and briefly, for the agent's first
// available_commands_update. Until that update is applied every plugin row
// shows its qualified spelling (§3.2), so a bare /probe-echo resolves to
// nothing — and a one-shot `craze prompt` sends before the update lands, which
// is how a live run put the draft on the wire verbatim and left the model to
// guess what /probe-echo meant.
//
// It waits only where waiting can change the answer: the first update has not
// been applied, the session has plugins at all, and the draft names something
// the lookup cannot answer yet. So a qualified spelling never waits, a draft
// with no slash in it never waits, grok — which has no plugins — never waits,
// and nothing waits again once the catalog has landed. Falling through the
// timeout is exactly the behaviour without this: resolve against whatever is
// known and send, which is safe, because an unexpanded /name reaches the agent
// as the text the user typed.
//
// The alternative — resolving bare names against the provisional catalog — is
// precisely the wrong-meaning window §3.2 exists to close, and is not done.
//
// A waiting prompt is cancellable: it registers an abort channel that Cancel
// closes, because the turn it would open does not exist yet and s.inPrompt —
// the only thing Cancel used to look at — is still false. The channel it
// registered comes back to Prompt, which clears it under the lock that opens
// the turn; nil means nothing waited.
//
// A registered wait reserves the prompt slot: a second Prompt arriving while
// one is parked is refused here with ErrPromptInFlight, the same answer
// s.inPrompt would give it a step later. The registration is a prompt that has
// not opened its turn yet, so without the reservation the second caller would
// overwrite s.catalogAbort — leaving Cancel able to close only the later
// channel while the first waiter woke on the timeout and went on to open a turn
// and reach the wire, which is the prompt Esc was pressed to stop. A second
// caller that would not have waited at all (a qualified name, plain text) is
// refused for the same reason: starting its turn while a waiter is parked
// leaves two prompts racing for one slot. Nothing has been spent at this point,
// so the refusal costs the refused caller nothing to roll back. Begin's claim
// now refuses such a caller a step earlier; this stays the wait's own guard.
//
// A prompt that has been cancelled since its claim does not park at all. The
// Cancel that marked it looked for a wait to abort in the same locked section
// and found none, so it is waiting on the wire instead, and a parked prompt
// would hold it there for the whole window. Registering nothing sends the
// prompt straight on to its opening, which withdraws it.
func (s *session) awaitCatalog(ctx context.Context, text string) (chan struct{}, error) {
	s.mu.Lock()
	if s.catalogAbort != nil {
		s.mu.Unlock()
		return nil, acp.ErrPromptInFlight
	}
	applied := s.commandsApplied
	var abort chan struct{}
	if !s.cancelling && !s.commandsSeen && len(s.plugins) > 0 && hasUnresolvedSlash(text, s.pluginLookupLocked()) {
		abort = make(chan struct{})
		s.catalogAbort = abort
	}
	s.mu.Unlock()
	if abort == nil {
		return nil, nil
	}
	timer := time.NewTimer(catalogWait)
	defer timer.Stop()
	select {
	case <-applied:
	case <-timer.C:
	case <-ctx.Done():
	case <-s.done:
	case <-abort:
	}
	return abort, nil
}

// clearCatalogWaitLocked takes the wait's registration back and reports whether
// Cancel closed it. It runs in the same locked section that marks the turn
// started, so an Esc can never land between the end of the wait and the
// bookkeeping: a Cancel either finds the registration — and this returns true,
// before the turn has been opened — or finds no wait and marks the prompt,
// which the same section then withdraws, or finds the turn and cancels that.
func (s *session) clearCatalogWaitLocked(abort chan struct{}) bool {
	if abort == nil {
		return false
	}
	if s.catalogAbort == abort {
		s.catalogAbort = nil
	}
	select {
	case <-abort:
		return true
	default:
		return false
	}
}

// abortCatalogWaitLocked ends a pending catalog wait, at most once, and reports
// whether it ended one: the registration is dropped under the same lock that
// closes it, so a second Cancel finds nothing to close and answers false. A
// prompt already on the wire is not this — that turn is the agent's to cancel —
// which is why a registration is only honoured while there is no turn in
// flight. The caller holds s.mu: Cancel, which has to look for the wait and
// mark the prompt cancelling in one locked section.
func (s *session) abortCatalogWaitLocked() bool {
	if s.inPrompt || s.catalogAbort == nil {
		return false
	}
	close(s.catalogAbort)
	s.catalogAbort = nil
	return true
}

// Prompt is Begin and its continuation back to back, on the caller's own
// goroutine. It claims nothing earlier than the prompt itself starts, so a
// Cancel from another goroutine can still land before the claim: headless
// `craze prompt`'s signal handler is such a caller, and keeps that narrower
// window. Only a caller that can claim in the step that shows the turn
// working — the TUI's Update — closes it, with Begin.
func (s *session) Prompt(ctx context.Context, text string) (Result, error) {
	return s.Begin(text)(ctx)
}

// Begin is the claim and the journal's record of it: the prompt note is
// written here, after the claim and with s.mu released, and the continuation
// that comes back writes the prompt_end its own (Result, error) says (plan 020
// §3.5). Wrapping the continuation rather than the prompt's body is what makes
// every ending a record: a claim that was refused, a prompt withdrawn before
// the wire and one cancelled in the catalog wait all return from here, and
// none of them reaches the body at all.
func (s *session) Begin(text string) func(context.Context) (Result, error) {
	run := s.claim(text)
	return s.log.wrapPrompt(journal.PromptKindPrompt, text, run)
}

// claim claims the prompt slot for text now, on the caller's goroutine, and
// returns the rest of the prompt to run. The TUI claims inside Update, in the
// same step that shows the turn working, and runs the continuation on a Cmd
// goroutine. Without the claim, an Esc that Update handled before that
// goroutine opened the turn found no turn at all and wrote its cancel at once,
// and the prompt followed it onto the wire — to an agent that drops a cancel
// for a turn it has not seen.
//
// The claim clears cancelling, because a cancel asked before it was for
// whatever ran then and not for this prompt, and it opens the prompt's wire
// outcome, still pending. A Cancel from here on waits on that outcome. If the
// continuation finds the prompt cancelling before its turn is open, it
// withdraws: it publishes wireWithdrawn and returns ErrPromptCancelled, and
// the Cancel writes nothing, because nothing reached the agent.
//
// A Begin while the slot is already claimed, or a turn is open, claims nothing
// and changes nothing: its continuation returns ErrPromptInFlight, the answer
// the session's gate has always given a second prompt, only given earlier. A
// claim that went ahead would replace the running prompt's wire and clear its
// cancel, and a Cancel for that prompt would then decide on the wrong one.
// Nothing in craze begins a prompt over a running one — the TUI queues while
// a turn is working and sends only once it has settled, by which time the
// claim has been released — so the refusal is the gate's, not a new one.
//
// The continuation must be run, once: the slot stays claimed until it returns.
func (s *session) claim(text string) func(context.Context) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimed || s.inPrompt {
		return func(context.Context) (Result, error) { return Result{}, acp.ErrPromptInFlight }
	}
	if f := s.gate.fatal; f != nil {
		// The login gate stopped this session: no prompt goes anywhere.
		return func(context.Context) (Result, error) { return Result{}, f }
	}
	s.claimed = true
	s.cancelling = false
	wire := &turnWire{done: make(chan struct{})}
	s.wire = wire
	return func(ctx context.Context) (Result, error) { return s.prompt(ctx, text, wire) }
}

// prompt is the claim's continuation: the claimed prompt from its catalog wait to
// the end of its turn.
func (s *session) prompt(ctx context.Context, text string, wire *turnWire) (Result, error) {
	// One release for the whole claim, whichever way it ends. done is set once
	// the turn has opened; until then there is no turn to close, only the claim
	// to give back. For an opened turn the client's return has settled the
	// wire by now, and the publish here is the backstop for a prompt that ends
	// any other way — every return before the opening included — so that no
	// Cancel can outlive the claim waiting on its wire.
	var done chan struct{}
	defer func() {
		// A returned plan's cancel still owed this turn is written before the
		// claim is given back (planHold): the claim is what the next prompt's
		// admission meets, so it cannot overtake that cancel onto the wire.
		// The wait is the write's own, unbounded but for the session's end
		// (s.done): a writer that stalls the cancel would stall the next
		// prompt's write behind it anyway, and Close ends both.
		s.mu.Lock()
		s.releasing = true
		hold := s.planHold
		s.mu.Unlock()
		if hold != nil {
			<-hold
		}
		s.mu.Lock()
		s.releasing = false
		wire.publishLocked(wireFailed)
		if s.wire == wire {
			s.wire = nil
		}
		s.claimed = false
		s.cancelling = false
		if done != nil {
			s.inPrompt = false
			// The turn is no longer the one an ask can be parked against: a
			// request that arrives now belongs to no turn of craze's own.
			s.token = TurnToken{}
			s.clearTaskReceiptsLocked()
			close(done)
		}
		s.mu.Unlock()
	}()
	// Before any of the turn's bookkeeping: this waits, and a turn that has
	// been opened must not be left open across a wait — no turn is open yet,
	// so a caller that gives up here gives up only its claim. Its refusal comes
	// back the same way: the slot was already another prompt's, and returning
	// here spends no turn number and rolls nothing back.
	// A reset of claude's fast mode still in flight is waited for, and a
	// session it stopped refuses the prompt (review F1): no turn goes out
	// while fast mode may be on.
	if err := s.awaitFastFix(ctx); err != nil {
		return Result{}, err
	}
	abort, err := s.awaitCatalog(ctx, text)
	if err != nil {
		return Result{}, err
	}
	// The registry's name for this turn, minted before the section that opens
	// it — the registry is never called with s.mu held — and ended on every
	// return path, this prompt's refusals and withdrawals included. A token
	// nothing was ever parked against costs one number and resolves nothing;
	// leaving one open would leave an ask that arrives late parked against a
	// turn that is over. EndTurn is idempotent, so the paths below that end it
	// before their terminal event (endAskTurn) leave this a no-op.
	//
	// It is minted before s.mu and installed under it, in one section with the
	// cancel check, so a Cancel in between marks the turn *this prompt is
	// withdrawing from* — never this one, which no ask can have reached yet
	// because nothing knows its token.
	token := s.asks.BeginTurn()
	defer s.asks.EndTurn(token)
	s.mu.Lock()
	if s.clearCatalogWaitLocked(abort) {
		// Cancelled while waiting. Nothing was opened, nothing was sent and
		// nothing will be emitted, so saying so to the caller is the whole of
		// it — the turn it drew is its own to settle.
		s.mu.Unlock()
		return Result{}, ErrPromptCancelled
	}
	if s.cancelling {
		// Cancelled since the claim, and the turn is not open: withdraw. The
		// Cancel that marked it is waiting on this wire, and withdrawn tells it
		// nothing reached the agent. The mark is read here and not cleared,
		// which is why the opening below no longer clears it: Begin does, before
		// any cancel could be this prompt's.
		wire.publishLocked(wireWithdrawn)
		s.mu.Unlock()
		return Result{}, ErrPromptCancelled
	}
	client := s.client
	if client == nil {
		s.mu.Unlock()
		return Result{}, fmt.Errorf("agent: session not started")
	}
	if s.inPrompt {
		s.mu.Unlock()
		return Result{}, acp.ErrPromptInFlight
	}
	// The turn bookkeeping is rolled back below if the client refuses the
	// prompt before the wire: nothing was attempted, so nothing happened.
	prevTurn, prevDone := s.turn, s.doneEmitted
	s.inPrompt = true
	s.turn++
	myTurn := s.turn
	// A turn of craze's own starts a run of its own (review C4 item 11).
	s.textRun = ""
	s.token = token
	// A new turn: it has not ended, so an interjection is live again. No
	// cancel has been asked for it either — the withdraw above says so.
	s.doneEmitted = false
	done = make(chan struct{})
	s.promptDone = done
	// The references are read in the same locked section as everything else
	// the turn depends on: an available_commands_update landing now either
	// renamed the entries before this prompt resolved them or after, never
	// halfway through.
	refs := pluginRefs(text, s.pluginLookupLocked())
	images := s.promptImage
	s.mu.Unlock()
	images = images || s.provider().imagesDespiteCapability

	// The attachment envelope comes off here, and the images it names are read
	// from the host's own directory (plan 033 §3.4, live_images.go); what the
	// host refused is journaled, never shown. The references above were read
	// from the same text: the envelope is invisible to them (SplitShellContext).
	body, ims := s.readImages(text, images)
	// Block 1 is the draft; what craze expanded follows it, then the images.
	// The events go out from the hook, which runs only once the client has
	// accepted the prompt: a refused one expanded nothing, because nothing was
	// sent.
	blocks, expanded := promptBlocks(body, refs, ims)
	ims.dropData()
	var accepted func()
	if len(expanded) > 0 {
		accepted = func() {
			for _, cmd := range expanded {
				// Its own copy, not a pointer into the shared slice: the event
				// outlives this loop. And emitted under the prompt's own
				// context, because this hook runs before the request is
				// written: a consumer that has stopped draining would
				// otherwise hold the prompt back from the wire entirely,
				// where every other event of a turn only holds back the turn.
				if !s.emitCtx(ctx, Event{Type: EventCommand, Command: &cmd}) {
					return
				}
			}
		}
	}
	// sent reports the bytes leaving, and it reports them into this attempt's
	// own wire, never s.wire: on grok it can run after PromptBlocks has
	// returned, and by then s.wire may be the next turn's — or this turn's
	// image resend's (below) — whose prompt is not out yet.
	first := wire
	sent := func() { s.publishWire(first, wireSent) }
	if testBeforeWire != nil {
		testBeforeWire(s)
	}
	res, err := client.PromptBlocks(ctx, blocks, accepted, sent)
	// The outcome is settled the moment the client returns — before the
	// rollback below and before the deferred release — so a Cancel landing
	// anywhere after this finds it decided. The first outcome wins: a prompt
	// whose bytes went out and whose reply then failed stays sent.
	switch {
	case refusedBeforeWire(err):
		s.publishWire(wire, wireRefused)
	case err != nil:
		s.publishWire(wire, wireFailed)
	default:
		// A clean return is taken as sent: grok's writer may not have
		// reported yet, and short of Close ending the turn from this side,
		// the agent only ends a turn it was given.
		s.publishWire(wire, wireSent)
	}
	if refusedBeforeWire(err) {
		// The prompt never left craze: no turn ran, so this turn number was
		// never spent and there is nothing for the stream to report. Telling
		// the caller is the whole of it — an error event here would show up on
		// a run that goes on to succeed.
		s.mu.Lock()
		s.turn = prevTurn
		// No turn of craze's own opened, so nothing may be parked against this
		// token from here; the deferred EndTurn retires it.
		s.token = TurnToken{}
		s.doneEmitted = prevDone
		s.mu.Unlock()
		if s.provider().isClaude() && errors.Is(err, acp.ErrForeignTurn) {
			// The text waits for the agent's turn, wherever it came from.
			return Result{}, ErrForeignTurnRequeue
		}
		return Result{}, err
	}
	// An agent that refused the image blocks (-32602) before doing anything
	// with the prompt gets it once more, each image as path text (plan 033
	// §3.4, imageResendWire): same turn, same block 1, no second announcement
	// of the expansions. The resend reports into a wire of its own, which
	// becomes the claim's, so a Cancel from here lands behind it.
	if next := s.imageResendWire(err, ims, client); next != nil {
		wire = next
		again, _ := promptBlocks(body, refs, ims.asPathText())
		res, err = s.resendAsPathText(ctx, client, wire, again, err, len(ims.atts))
	}
	// The turn is over the moment Prompt returns, whichever way it went.
	// Marking it here and not beside the EventDone below is what closes the
	// window an interjection could otherwise slip through on the error path,
	// where there is no EventDone at all — and an interjection that lands
	// after a turn is exactly what makes grok mint one of its own.
	s.mu.Lock()
	s.doneEmitted = true
	s.mu.Unlock()
	if err != nil {
		// A claude prompt error is classified by its errorKind (§ D4), and
		// its rate limit read by the overage guard (§ D3), whose trip stops
		// the session and is what the turn ends with.
		err = s.classifyPromptErr(err)
	} else {
		s.claudeTurnUsage(res)
	}
	if f := s.fatalErr(); f != nil {
		// The login gate, or the overage guard, stopped the session under
		// this turn (live_claude.go, claude_overage.go): the turn ends with
		// why, whatever the closed connection said.
		err = f
	}
	if err == nil {
		// A claude turn that stopped short of its end is an agent error
		// naming why (plan 052 § B8).
		if stop := refusedStopReason(s.provider(), res.StopReason); stop != nil {
			err = stop
		}
	}
	// Before the terminal event, whichever it is: every ask this turn still
	// holds ends now, and the outbox is drained, so a late opening and every
	// turn_ended ending are in the record ahead of the ending that says the turn
	// is over (plan 021 §3.6).
	s.endAskTurn(token)
	// The sub-agent rows this turn launched end with it, ahead of its
	// terminal event (plan 053 § D4): agy's children report nothing of their
	// own, so the turn's outcome is theirs.
	s.settleToolRows(myTurn, turnRowStatus(res, err))
	if err != nil {
		// A tool the failed turn left running ends with it (plan 052 § B9):
		// no agent sends a terminal update for a call its own failure — or
		// its exit — cut short, and a row left in progress would spin for
		// ever. Every dialect alike. Ported from t3code's 47f90ee2e9 and
		// 623047ccfd, which close open tool calls when the prompt fails or
		// the process dies.
		s.closeInFlightTools(toolFailed, myTurn)
		// The error goes out first, so a consumer already in its error state
		// by the time the engine's chain policy clears its own queue at
		// settlement (plan 021 §3.5) — this session has none of its own any
		// more.
		s.emit(Event{Type: EventError, Err: err})
		// A failed turn may have written a skill before it failed (plan 043
		// P5): the same trigger as a turn that ended, after its terminal event.
		s.scanner.request()
		return Result{}, err
	}
	kept := false
	if res.StopReason == acp.StopCancelled {
		s.closeInFlightTools(acp.StopCancelled, myTurn)
		kept = s.keptPlanning(token)
	}
	s.emit(Event{Type: EventDone, StopReason: res.StopReason, KeptPlanning: kept})
	// Every turn of craze's own that ran — done or cancelled here, failed
	// above — is a trigger for the disk skills (plan 043 P5): a turn is what
	// writes a SKILL.md. After the terminal event, and asking only: the walk
	// runs on the scanner's goroutine, so EventDone never waits on it, and
	// what it finds follows as a delta of its own. A replayed turn never
	// reaches this function, nor does one the agent ran on its own.
	s.scanner.request()
	return Result{StopReason: res.StopReason}, nil
}

// turnRowStatus is a turn's outcome as its tool-backed sub-agent rows take it
// (plan 053 § D4), a tool status their settling reads as their call's: failed
// for a prompt error — an agent that died under the turn included — cancelled
// for a cancelled turn, and completed for any other stop reason (end_turn,
// max_tokens, max_turn_requests, refusal).
func turnRowStatus(res *acp.PromptResult, err error) string {
	switch {
	case err != nil:
		return toolFailed
	case res != nil && res.StopReason == acp.StopCancelled:
		return toolCancelled
	}
	return toolCompleted
}

// endAskTurn ends token for the registry and then waits for the outbox, so
// everything that ending produced — and any opening still in flight behind it —
// is delivered before the caller publishes the turn's own terminal event. The
// flush is an ordering nicety and never a condition: a log that is closing has
// nothing left to order and returns at once, and a session that is closing
// abandons the wait (flushAsks).
//
// It waits for the outbox, not for handler goroutines: one that has not reached
// the registry yet writes its ending after this turn's terminal event, which is
// known and recorded rather than fixed (decideAsk).
func (s *session) endAskTurn(token TurnToken) {
	s.asks.EndTurn(token)
	s.flushAsks()
}

// refusedBeforeWire reports an error that means the prompt never reached the
// agent: a turn craze did not start is running, or one of craze's own still
// is. Nothing was attempted and no queued message was lost, so the refusal is
// the caller's to retry — it is not a turn that failed.
func refusedBeforeWire(err error) bool {
	return errors.Is(err, acp.ErrForeignTurn) || errors.Is(err, acp.ErrPromptInFlight)
}

// closeInFlightTools settles every tool the turn left running. Grok answers
// a cancel with the turn's end and nothing more: the interrupted tool never
// gets a terminal tool_call_update, so without this its row spins forever and
// the status row keeps counting it. Cursor closes its own tools, so this
// finds nothing there.
//
// turn is the ending turn's number: on claude only the tools that turn opened
// are closed (C8 K7), never one a turn of the agent's own opened after the
// reply — its own ending closes those. turn 0 closes every open tool (the
// agent gone). Other providers close every open tool, as they always have.
func (s *session) closeInFlightTools(status string, turn int) {
	s.mu.Lock()
	var ids []string
	for _, id := range s.toolOrder {
		if turn == 0 || !s.provider().isClaude() || s.toolOwner[id] == turn {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	for _, id := range ids {
		// The in-flight check happens under the merge lock: a terminal
		// update that lands between the scan and the merge wins.
		st := status
		s.publishToolDelta(toolDelta{id: id, status: &st, onlyIfInFlight: true})
	}
}

// The three settings verbs, each the seam's shape (Session): the agent is asked
// first, with no lock held, and a change it took is announced by its delta,
// enqueued in one locked section — so what a client folding the events sees
// last is what a client reading Snapshot sees, whether the change came from
// here or from the agent's own update on the read loop (plan 021 §3.8). A
// refusal mutates nothing and publishes nothing.
//
// A reply that says what the agent now holds — set_config_option's catalog,
// set_model's model — is NOT written by the setter. The read loop installs it
// (onSettingsReply) before the call returns, so it is ordered against the
// agent's pushes by the wire, and the setter's section only announces: its one
// delta is built from the snapshot as that section finds it, which is the
// reply's install plus whatever the agent pushed after it, and its SetOutcome
// is the value read in the same place (plan 025 design 1).

// SetModel is a model change by the one call the catalog allows (changeModel):
// set_config_option on the model's option, whose reply carries the new model's
// catalog, or set_model where there is no such option or the agent refuses
// that path. Either way it is announced by one delta carrying the Model and the
// Config section together (plan 025 design 2), because the catalog is per model
// and moves with it.
func (s *session) SetModel(ctx context.Context, cause, modelID string) (SetOutcome, error) {
	client := s.clientRef()
	if client == nil {
		return SetOutcome{}, fmt.Errorf("agent: session not started")
	}
	if err := s.changeModel(ctx, client, modelID); err != nil {
		return SetOutcome{}, err
	}
	s.setBarrier()
	s.mu.Lock()
	defer s.mu.Unlock()
	// claude's model in use belongs to the options it was reported under (L3
	// F1): checked after the set's own delta (deferred, so it follows the
	// return's).
	defer s.inUseCheckLocked()
	// Steps (1) to (3) of design 2's order — CurrentModel from the installed
	// catalog, the marker against it, no mark — were the reply's install's,
	// on the read loop (adoptModelLocked); this is (4), the one delta.
	//
	// The confirmed value is read out of this section, the one that announces
	// it, and it is CurrentModel as the read loop has left it: the installed
	// catalog's model option — or the model asked for, when the catalog has
	// none — unless the agent has moved the model again since, in which case
	// the later word is the one the session is at and the one this delta
	// carries (panel astra 2, astra 5). It is never read back from the model
	// option directly: an option whose first appearance was a stale report the
	// marker suppressed names a model the session is not on (r27 finding 2).
	return SetOutcome{
		Value:  s.snap.CurrentModel,
		Ticket: s.enqueueDeltaLocked(cause, Event{}, s.modelDeltaLocked()),
	}, nil
}

// modelDeltaLocked is the delta a model change of craze's own is announced by:
// the Model section and the Config section, both as the snapshot now holds
// them. s.mu is held.
func (s *session) modelDeltaLocked() *StateDelta {
	model := s.snap.CurrentModel
	return &StateDelta{Model: &model, Config: &ConfigState{Options: cloneConfig(s.snap.Config)}}
}

// changeModel asks the agent to move to modelID, by one call when the catalog
// allows it (plan 025 design 2, §1.2): set_config_option on the model's option,
// which cursor answers with modelID's whole catalog and grok with the same
// catalog and a push. With no model option advertised it is set_model, as it
// always was, and it falls back to set_model too when the agent refuses the
// config path itself — -32601, the method it lacks, or -32602 whose data says
// the option is unknown (X1.3). Every other refusal is the change refused:
// cursor's "Invalid model value" and grok's "unknown model id" (X2) are both
// -32602, and both say the model, not the path, is wrong — nothing changed, and
// the error is the caller's.
//
// Nothing is written here. What the answering reply says is installed by the
// read loop before the call returns (onSettingsReply); the caller announces it.
// The option is read under s.mu and the lock released before the call, so no
// lock is held across the wire. Both calls are sent as the model change they
// are (acp.Client.SetModelOption, SetModel), so the reply is installed as one
// whatever the agent's own updates do to the catalog while it is in flight.
func (s *session) changeModel(ctx context.Context, client *acp.Client, modelID string) error {
	s.mu.Lock()
	opt := ModelConfigOptionIn(s.snap.Config)
	s.mu.Unlock()
	if opt != nil {
		_, err := client.SetModelOption(ctx, opt.ID, modelID)
		if !configPathRefused(err) {
			return err
		}
	}
	_, err := client.SetModel(ctx, modelID)
	return err
}

// startModelRefusal is a --model the agent would not move to at the session's
// start. changeModel has already sent a refused path on to set_model, so a
// -32602 it returns says the model is wrong (cursor's "Invalid model value",
// grok's "unknown model id"): said so, naming the model craze asked for and the
// reply's own Message, as RPCError.Error always has, and classified as what
// another attempt would meet again. Never the reply's Data, which is the agent's
// own diagnostic, free to quote a request or a credential, and which goes on from
// here to whoever reads the failure. Any other failure is as it was.
func startModelRefusal(model string, err error) error {
	var rpc *acp.RPCError
	if !errors.As(err, &rpc) || rpc.Code != acp.CodeInvalidParams {
		return err
	}
	return &modelRefusedError{model: model, why: sanitizeLine(rpc.Message), err: err}
}

// modelRefusedError is startModelRefusal's: the agent's -32602 underneath, so
// the codec's class and code are still the RPC error's.
type modelRefusedError struct {
	model, why string
	err        error
}

func (e *modelRefusedError) Error() string {
	return fmt.Sprintf("the agent refused model %q: %s", e.model, e.why)
}
func (e *modelRefusedError) Unwrap() error { return e.err }
func (e *modelRefusedError) ErrorInfo() errkind.Info {
	return errkind.New(errkind.ModelNotFound)
}

// unknownConfigOption is how cursor's -32602 for an option id the current
// model does not have begins its data.message ("Unknown model config option:
// model"); its other -32602, "Invalid model value: X", is a model refused.
const unknownConfigOption = "Unknown model config option"

// configPathRefused reports whether err is the agent refusing the config path
// for a model change, rather than refusing the model: what sends changeModel
// on to set_model.
func configPathRefused(err error) bool {
	var rpcErr *acp.RPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	switch rpcErr.Code {
	case acp.CodeMethodNotFound:
		return true
	case acp.CodeInvalidParams:
		return strings.HasPrefix(rpcErr.DataMessage(), unknownConfigOption)
	}
	return false
}

func (s *session) SetMode(ctx context.Context, cause, modeID string) (SetOutcome, error) {
	client := s.clientRef()
	if client == nil {
		return SetOutcome{}, fmt.Errorf("agent: session not started")
	}
	if err := client.SetMode(ctx, modeID); err != nil {
		return SetOutcome{}, err
	}
	s.setBarrier()
	s.mu.Lock()
	defer s.mu.Unlock()
	// After the mode's own delta (deferred, so it follows the return's).
	defer s.inUseCheckLocked()
	s.snap.CurrentMode = modeID
	// Event.Mode stays empty: it is what an *agent*-initiated update fills, and
	// a client retires a plan offer on it (plan 021 correction 20).
	return SetOutcome{
		Value:  s.snap.CurrentMode,
		Ticket: s.enqueueDeltaLocked(cause, Event{}, s.owedModelLocked(&StateDelta{Mode: &modeID})),
	}, nil
}

// SetConfig sets one advertised option. When that option is the one a provider
// keeps its MODEL in — the model option, the first of category "model"
// (ModelConfigOptionIn, isModelOptionID) — setting it IS a model change, by
// SetModel's rules: it is sent as one (acp.Client.SetModelOption), so the
// reply's install moves CurrentModel with it (onSettingsReply) whatever the
// catalog holds by then, and the delta carries the Model section beside the
// Config one. Without that, `/model`'s fallback — SetModel refused, the model
// set as a config option instead — left CurrentModel on the old model for
// `craze prompt` and the status row, and left the model section's revision
// standing still while the display had already moved (plan 021 §3.8, r23
// finding 3).
//
// Which of the two a call is, is decided here, against the catalog the session
// holds as the call is made — the one the option was chosen from. An id that
// catalog does not list as the model's is an ordinary option's call even if
// the agent keeps its model there: craze does not refuse an id it has not been
// shown (the agent is the judge of its own ids, and refuses one it lacks), and
// nothing about the call said it was a model change. If its answer shows the
// id to be the model's option, the reply is installed as the model change it
// turned out to be (onSettingsReply) — adopted as the agent's answer to this
// write, never judged by the rule for the agent's own reports, whose stale
// marker would keep the model this call moved away from — and the delta carries
// the Model section because the answered option is the model's.
//
// Any other option of category "model" is an ordinary option here, sent,
// installed and confirmed as one: a second selector that names a model for
// something other than the session's turns. "The model option" is one option
// wherever a model change is recognised or applied — this call's decision, the
// reply's install (installReplyLocked), the adoption that reads the model back
// (adoptModelLocked) and the catalog a change with no catalog of its own
// leaves (withoutModelOptions) — because any one of them that took a second
// selector for the model's would move the model to that selector's value
// while the agent's own model option still named another (astra r5 item 1).
//
// The Model section rides along for any other option too whenever the model
// is owed one (owedModelLocked): a reply's catalog names the model it belongs
// to, and one that moved it must not leave the model section's value and
// revision behind the config section's (panel astra 5) — including when the
// model it moved to is the one it was on before the call, and the agent's own
// update had announced another in between (astra r2 item 1).
//
// forModel binds the change to the model it was chosen for (Session): the
// check is made under s.mu in the section that decides the call, the last
// moment before the request is written, so a model the agent has moved on its
// own and the read loop has applied — after the engine's worker checked, or
// with no engine at all — refuses it with ErrStaleModel and nothing is sent.
// What no check can see is a move the agent makes while the request is on its
// way, or one the read loop applies in the instant between this section and
// the write: set_config_option carries no precondition in ACP, so the agent
// applies what it is sent to whatever model it is on when it arrives. The
// lock is not held across the write, for the reason no lock is: the read loop
// would wait on it while the agent waited on the read loop.
//
// The confirmed value is the option's as the installed catalog has it — what
// the agent answered, not what was asked — and an option that catalog no longer
// lists is ErrOptionGone, with the delta for what was installed enqueued all
// the same, because an install is never left unannounced.
func (s *session) SetConfig(ctx context.Context, cause, id, value, forModel string) (SetOutcome, error) {
	client := s.clientRef()
	if client == nil {
		return SetOutcome{}, fmt.Errorf("agent: session not started")
	}
	s.mu.Lock()
	if forModel != "" && s.snap.CurrentModel != forModel {
		s.mu.Unlock()
		return SetOutcome{}, ErrStaleModel
	}
	isModel := isModelOptionID(id, s.snap.Config)
	if s.provider().RefusesFast() {
		// Claude's fast mode bills as extra usage (plan 052 § D3): no client
		// turns it on.
		if fast := FastOption(Snapshot{Provider: s.provider().Info(), Config: s.snap.Config}); fast != nil && fast.ID == id {
			if _, on, ok := FastOnOff(fast); ok && value == on {
				s.mu.Unlock()
				return SetOutcome{}, claudeErr(errkind.Config, "%s", FastBillsExtra)
			}
		}
	}
	s.mu.Unlock()
	var err error
	if isModel {
		_, err = client.SetModelOption(ctx, id, value)
	} else {
		_, err = client.SetConfig(ctx, id, value)
	}
	if err != nil {
		return SetOutcome{}, err
	}
	s.setBarrier()
	s.mu.Lock()
	defer s.mu.Unlock()
	var opt *ConfigOption
	for i := range s.snap.Config {
		if s.snap.Config[i].ID == id {
			opt = &s.snap.Config[i]
			break
		}
	}
	model := isModel || isModelOptionID(id, s.snap.Config)
	st := &StateDelta{Config: &ConfigState{Options: cloneConfig(s.snap.Config)}}
	if model {
		cur := s.snap.CurrentModel
		st.Model = &cur
	}
	t := s.enqueueDeltaLocked(cause, Event{}, s.owedModelLocked(st))
	// claude's model in use belongs to the options it was reported under
	// (L3 F1): after the set's own delta.
	s.inUseCheckLocked()
	switch {
	case model:
		// A model change answers with the model, as SetModel does — even when
		// the answered catalog has no model option left to read it from.
		return SetOutcome{Value: s.snap.CurrentModel, Ticket: t}, nil
	case opt == nil:
		return SetOutcome{Ticket: t}, ErrOptionGone
	default:
		return SetOutcome{Value: opt.Current, Ticket: t}, nil
	}
}

// isModelOptionID reports whether id names cfg's model option: the FIRST
// option of category "model" (ModelConfigOptionIn), which is the one
// CurrentModel is read from (adoptModelLocked, applyConfigLocked) and the one a
// change with no catalog of its own moves (withoutModelOptions). A second
// model-category option is not the model's, and a write to it is not a model
// change. s.mu is held when cfg is the session's.
func isModelOptionID(id string, cfg []ConfigOption) bool {
	opt := ModelConfigOptionIn(cfg)
	return id != "" && opt != nil && opt.ID == id
}

// setBarrier runs the test barrier between a setter's provider call and its
// locked section, when a test has installed one (session.beforeSetSection).
func (s *session) setBarrier() {
	if s.beforeSetSection != nil {
		s.beforeSetSection()
	}
}

// SetTitle is /rename: craze's own name for this session, since ACP v1 has no
// rename verb. It pins the title, so a session_info_update the agent sends
// later is ignored, and it says so in a Title delta — enqueued with the pin,
// under the same lock, and never published, so it still waits on nothing and
// may be called from a UI's update goroutine as it always has been.
//
// Event.Text stays empty on that delta, which is what keeps `/rename` out of
// `craze prompt --json`'s title line and out of the index as an agent title
// (plan 021 correction 20). Like every delta craze enqueues, it carries the
// Model section too while a settings reply's install has left the model
// unannounced (owedModelLocked).
//
// It is the one settings verb with no provider behind it, so the room in the
// log is checked here, in the section that would mutate: refused, nothing is
// renamed and nothing is pinned.
func (s *session) SetTitle(cause, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.log.OutboxRoom() {
		return ErrSetUnavailable
	}
	clean := sanitizeText(title)
	s.snap.Title = clean
	s.titlePinned = true
	s.enqueueDeltaLocked(cause, Event{}, s.owedModelLocked(&StateDelta{Title: &clean}))
	return nil
}

// enqueueDeltaLocked enqueues one EventMeta carrying st, stamped exactly as
// emit stamps what it publishes — the session's clock, and Replayed while a
// session/load replay is running — with the cause the command that asked for
// it. base is the rest of the event: the Mode or Text an *agent*-initiated
// update fills, and the zero Event for a craze-initiated one.
//
// s.mu is held, and that is the point: the outbox's mutex is a strict leaf
// (eventlog.go's Enqueue), so the delta is admitted in the very section that
// changed the snapshot and no lock is held across a blocking send.
//
// A delta whose Model section carries CurrentModel has said the model, and it
// clears the debt a reply's install left (modelUnannounced), whoever enqueued
// it — the agent's own update included.
func (s *session) enqueueDeltaLocked(cause string, base Event, st *StateDelta) *Ticket {
	base.Type = EventMeta
	base.State = st
	base.Cause = cause
	if base.At.IsZero() {
		base.At = time.Now()
	}
	if s.replaying.Load() {
		base.Replayed = true
	}
	if st != nil && st.Model != nil && *st.Model == s.snap.CurrentModel {
		s.modelUnannounced = false
	}
	if st != nil && s.catalogUnannounced {
		// A model list rebuilt from the catalog (configModelsLocked) rides on
		// the next delta, the one that carries the catalog it came from: an
		// update's, a setter's, an install's.
		if st.Catalog == nil {
			st.Catalog = &CatalogState{Models: CloneModels(s.snap.Models), Revision: s.snap.CatalogRevision}
		}
		s.catalogUnannounced = false
	}
	t := s.log.EnqueueTicket(base)
	if s.provider().isClaude() && s.log.OutboxPastHardBound() {
		// A state delta is kept — it is the session's state — but the
		// outbox past its hard bound stops the session all the same.
		s.readerStalled()
	}
	return t
}

// readerStalled stops a claude session whose events nobody has read for the
// outbox's hard bound (review C5d item 3): through stopFor — the agent is
// halted and closed, the turn running ends with the error — once, and off the
// caller's goroutine, which may hold s.mu or be the read loop.
func (s *session) readerStalled() {
	if !s.stalledReader.CompareAndSwap(false, true) {
		return
	}
	go func() {
		s.log.Note(journal.DiagNote{Kind: "event_reader_stalled", Fields: map[string]any{"refused": s.log.outboxRefused.Load()}})
		s.stopFor(errReaderStalled())
	}()
}

// errReaderStalled is the error of a session stopped by readerStalled.
func errReaderStalled() error {
	return claudeErr(errkind.Internal, "craze's event reader stalled; the session was stopped")
}

// owedModelLocked is st with the Model section added, at CurrentModel, when a
// reply's install has moved the model and no delta has said so yet
// (modelUnannounced). Every delta craze enqueues itself goes through it — a
// setter's section, and Start's tails on a load — so the first of them after
// such an install says the model, whichever setter's reply it was: in the
// engine that is always that reply's own setter, whose section follows the
// reply (acp.Conn.callReply); a caller driving two setters at once gets it from
// whichever section runs first. A section that already carries the model is
// returned as it is. Restating a model a client already holds costs it nothing
// (installDeltaLocked); leaving one out that it does not is the omission. s.mu
// is held.
func (s *session) owedModelLocked(st *StateDelta) *StateDelta {
	if st.Model == nil && s.modelUnannounced {
		model := s.snap.CurrentModel
		st.Model = &model
	}
	return st
}

func (s *session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.snap
	out.Models = CloneModels(s.snap.Models)
	out.Modes = append([]ModeInfo(nil), s.snap.Modes...)
	out.Commands = append([]CommandInfo(nil), s.snap.Commands...)
	out.Plugins = append([]PluginCommand(nil), s.snap.Plugins...)
	out.Slash = cloneSlash(s.snap.Slash)
	out.Config = cloneConfig(s.snap.Config)
	out.Todos = append([]Todo(nil), s.snap.Todos...)
	out.Tools = snapshotTools(s.toolOrder, s.tools)
	out.Subagents = snapshotSubagents(s.subagentOrder, s.subagents)
	out.ForeignTurn = s.foreign
	if s.snap.Usage != nil {
		// claude's usage section (plan 052 § D1): its own copy.
		c := *s.snap.Usage
		out.Usage = &c
	}
	return out
}

// ForeignTurn is the Session leaf accessor (plan 021 §3.3): s.foreign under
// s.mu alone, the same field Snapshot reports, with none of Snapshot's clones.
func (s *session) ForeignTurn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.foreign
}

// Cancel maps onto CancelOutcome as follows (plan 021 §3.7): with no client at
// all, or with nothing of craze's own claimed or running (a foreign turn or
// idle), Settled is true and Wrote is whether the write below succeeded — the
// no-claim path and the wireSent/wireRefused path are the two writing paths,
// and both set Wrote from client.Cancel's own return. A catalog-wait abort, or
// a wire that settles wireWithdrawn, is a Withdrew with nothing written and
// nothing left to wait for, so Settled is true too. Waiting on the wire's
// outcome or the turn's own ending can be cut short by ctx or by the session
// closing: Settled is then false, because this call does not know what
// finished the wait — only what it already knew before giving up, which is
// exactly what is reported alongside the error.
func (s *session) Cancel(ctx context.Context) (CancelOutcome, error) {
	// A cancel asked for after a plan was kept planning is a cancel: the turn's
	// cancelled ending is no longer the plan's alone (keptPlanning).
	s.mu.Lock()
	s.planKept = TurnToken{}
	s.cancels++
	// In progress from here until it returns, before anything else can look
	// (review C3c 6): a plan handler that snapshots meanwhile cannot note
	// keep planning (notePlanKept).
	s.cancelsActive++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.cancelsActive--
		s.mu.Unlock()
	}()
	client := s.clientRef()
	if client == nil {
		return CancelOutcome{Settled: true}, nil
	}
	// A prompt still waiting for the catalog has opened no turn, so nothing
	// below would reach it: without this, Esc would return having cancelled
	// nothing and the wait would go on to send the very prompt it was pressed
	// to stop.
	//
	// Aborting one is the whole of this cancel, and everything below is
	// skipped. The abort happened under s.mu with !s.inPrompt, so there was no
	// turn of craze's own to cancel; the rest of the path — marking the turn
	// cancelling, answering blocked requests against s.turn, waiting for its
	// prompt to be written, session/cancel, waiting on s.promptDone — is
	// written for a turn that is on the wire, and from here it can only land
	// on one that starts later. The aborted prompt returns ErrPromptCancelled,
	// its consumer settles the turn and drains whatever it had queued, and the
	// tail running on would cancel that next prompt instead: Esc for the one
	// the user stopped would stop the one they did not.
	//
	// So an Esc that lands here does not answer a foreign turn's blocked
	// request. Nothing is lost by that: no wait is registered any more, so a
	// second Esc falls straight through to the normal path and answers it
	// exactly as it always did.
	//
	// The abort and the mark below are one locked section. A claimed prompt
	// decides whether to park by reading that mark in the section that
	// registers its wait, so it either registered before this — and is
	// aborted here — or finds the mark and does not park. Two sections would
	// leave a prompt free to park between them, unaborted and unmarked, and
	// this Cancel waiting on its wire for the whole window.
	s.mu.Lock()
	if s.abortCatalogWaitLocked() {
		s.mu.Unlock()
		return CancelOutcome{Withdrew: true, Settled: true}, nil
	}
	// From here until the turn ends an interjection would be stranded, which
	// is what makes grok mint a turn of its own. The claim, the turn and the
	// wire are read in the same section that marks it, so the wire is the
	// marked prompt's own: Begin sets the claim and the wire together, the
	// opening sets the turn, and the claim's release clears all three.
	s.cancelling = true
	in, claimed, wire := s.inPrompt, s.claimed, s.wire
	token := s.token
	s.mu.Unlock()
	// Every ask the session is holding is answered cancelled, of whatever turn,
	// and the turn this cancel is for is marked so that a request arriving while
	// it is in flight is refused rather than parked — the baseline's drain and
	// its cancelled-turn mark, in one atomic registry call. With no turn of
	// craze's own the token is the no-turn one: every open ask is still
	// answered, and nothing is marked, because there is no turn to mark.
	s.asks.CancelTurn(token)
	if (!in && !claimed) || wire == nil {
		// No prompt of craze's own is claimed: nothing is running, or the
		// agent is running a turn it started itself. Either way there is no
		// prompt of ours for the cancel to overtake, so it goes now. Settled
		// is true regardless of whether the write itself succeeded: craze had
		// no turn of its own in flight either way, so there is nothing here
		// for a later wait to resolve. Wrote is not merely "no error": the
		// client answers nil without writing while it has no session id, which
		// is the whole of Start before session/new returns, and a cancel then
		// reached nobody.
		known := client.SessionID() != ""
		returned, err := s.writeCancel(ctx, client)
		return CancelOutcome{Wrote: known && returned && err == nil, Settled: true}, err
	}
	// The prompt is claimed before its turn opens and its turn opens before
	// its request is written, so the cancel waits for the wire to say what
	// became of it: written first, a cancel can only land behind it. Without
	// the wait it could reach the agent first, be dropped as belonging to no
	// turn, and leave the prompt running as if Esc had never been pressed. A
	// prompt claimed and not yet open cannot get as far as the wire any more
	// — it finds the mark just set and withdraws — so for it the wait is only
	// for the withdraw, and nothing is written. The wait is bounded by the
	// caller's context, the same one the wait on promptDone below has always
	// used; it is one marshal and one pipe write unless the agent has stopped
	// reading, and then saying the cancel failed is the honest answer.
	select {
	case <-wire.done:
	case <-ctx.Done():
		// The write outcome is still unknown, so nothing is known: no write,
		// no withdrawal, no settlement.
		return CancelOutcome{}, ctx.Err()
	case <-s.done:
		// The session closed before the wire said anything. The outcome is
		// exactly as unknown as the ctx.Done case above; "as today" is the nil
		// error only.
		return CancelOutcome{}, nil
	}
	var wrote, withdrew bool
	switch s.outcomeOf(wire) {
	case wireSent, wireRefused:
		// Each Cancel writes once at most: here, or on the no-turn path above.
		// Two racing Cancels can each write one, which the agent tolerates.
		// A refused prompt is cancelled too: the refusal that reaches here
		// is a foreign turn, and that turn is still running.
		returned, err := s.writeCancel(ctx, client)
		switch {
		case err != nil:
			return CancelOutcome{}, err
		case !returned:
			// The session closed with the write still in the pipe. Nothing about
			// it is known, which is the same answer the wire wait above gives for
			// a close: no write, no withdrawal, no settlement, and no error.
			return CancelOutcome{}, nil
		}
		wrote = true
	default:
		// wireFailed or wireWithdrawn: the prompt never reached the agent, so
		// there is no turn there to stop and nothing is written. Only the
		// latter is a withdrawal this cancel caused; wireFailed is a prompt
		// that ended some other way before this cancel could reach it.
		withdrew = s.outcomeOf(wire) == wireWithdrawn
	}
	// The wait is for the turn this cancel was for, and only that one: the
	// release clears s.wire together with inPrompt, so a wire that is no
	// longer s.wire means that turn is over and whatever runs now started
	// after this cancel. Both are read again rather than trusted from the
	// section above, so a claimed prompt whose turn opened after that read is
	// waited for like any other.
	s.mu.Lock()
	done := s.promptDone
	in = s.inPrompt && s.wire == wire
	s.mu.Unlock()
	if !in || done == nil {
		// Nothing left to wait for: either this wire's outcome already says
		// there is no turn of ours running (withdrawn, failed), or the turn
		// it did open has already ended by this read.
		return CancelOutcome{Wrote: wrote, Withdrew: withdrew, Settled: true}, nil
	}
	select {
	case <-done:
		return CancelOutcome{Wrote: wrote, Withdrew: withdrew, Settled: true}, nil
	case <-ctx.Done():
		return CancelOutcome{Wrote: wrote, Withdrew: withdrew}, ctx.Err()
	}
}

// writeCancel writes the one session/cancel a Cancel owes, and makes the
// caller's context mean what this session has always promised it means: a bound
// on the whole call. returned says the write itself came back, so its error is
// the wire's own answer; false says this call gave the write up while it was
// still in flight, and then nothing about it is known.
//
// The bound has to be here because it is nowhere below: Conn.Notify checks the
// context once, *before* a synchronous write (internal/acp/conn.go), and
// Encoder.WriteMessage then marshals, takes the encoder's mutex and writes. With
// the agent's stdin full — an agent that has stopped reading, which is exactly
// the state a user presses Esc in — that write blocks for as long as the pipe
// does, past any deadline. Before the engine such a cancel stranded one
// goroutine; now the engine holds every admission path while a cancel is in
// flight, so a cancel that never returns is a session that never settles another
// turn and never admits another prompt. Giving the write up is the lesser
// failure, and the seam already promised it.
//
// Abandoning a write is not free, and this is exactly what it costs. The write
// is in one of two places. Either it is inside the encoder, holding its mutex,
// in which case every later write — a prompt's included — takes that same mutex
// afterwards and so reaches the agent *behind* this cancel, which an agent
// answers by dropping a cancel that names no running turn: that is the same
// tolerance the no-turn path above has always relied on. Or it is still waiting
// for the encoder's mutex behind some other write, and then a prompt admitted
// after this call returns can overtake it and be the turn the cancel lands on.
// That window is not closed here, and is not claimed to be: plan 017's rule is
// kept by the wire wait above for the turn this cancel *was* for, while this
// residual case is a cancel the caller was told nothing is known about — the
// engine reports it as `unknown`, which is precisely that — and the honest
// remedy is a second cancel, not a longer wait that wedges the session.
//
// The goroutine outlives the call and ends when the pipe takes the bytes or the
// transport is closed under it, which fails the parked write. Nothing is
// published from it and its result is dropped. The client's own completion of the
// requests it was holding rides in it too, so on an abandoned write that can land
// after this returns — but only for the requests held when this cancel was made
// (acp.Client.Held, taken below before the goroutine exists), never for one a
// later turn registered. Nothing a client can see waits on it either, because
// the session answered its *own* parked asks before getting here (Cancel's
// CancelTurn, above).
func (s *session) writeCancel(ctx context.Context, client *acp.Client) (returned bool, err error) {
	// What this cancel is a cancel of is fixed here, on the caller's goroutine,
	// before anything is handed over. The client answers the requests it holds
	// cancelled as the first step of its Cancel; left to gather them on the
	// goroutine below, a write given up on its context could run late — after
	// the caller had returned, the engine had released its hold, and a new
	// prompt had been admitted and asked for a permission — and answer *that*
	// request cancelled, for a turn nobody cancelled.
	held := client.Held()
	res := make(chan error, 1)
	go func() { res <- client.CancelHeld(ctx, held) }()
	select {
	case err := <-res:
		return true, err
	case <-ctx.Done():
		return false, ctx.Err()
	case <-s.done:
		return false, nil
	}
}

// Close reaps the child exactly once; later callers block until that reap has
// finished rather than returning while the child is still alive. It stores
// client.Close()'s result and returns the same value on every call, so
// requestQuit's own close and finishRun's later one — the same session,
// closed twice — agree: errors.Is(err, ErrAgentExited) holds on both when the
// agent's exit was reaped first, on neither when craze closed it.
//
// The event log closes last (plan 020 §3.5), once the teardown above has run:
// done is closed first, so every publisher blocked on the primary gives up,
// and client.Close is where the agent's last words are written. Closing the
// log is the admission cutoff: a handler goroutine that emits after this —
// Close does not join the prompt goroutine or the client's handlers — is
// refused by the log and reaches no subscriber. It is called with s.mu
// released, as every publish is.
func (s *session) Close() error {
	s.teardown()
	s.logOnce.Do(func() { s.log.Close(context.Background()) })
	return s.closeErr
}

// teardown is Close less the event log's own close, once: everything that can
// still emit is ended, and a later caller waits for the first to finish. A
// failed start runs it alone for a session that keeps its log open for its
// host (Options.KeepLogOnFailedStart); Close runs it, and then closes the log.
func (s *session) teardown() {
	s.closeOnce.Do(func() {
		defer close(s.closeDone)
		if s.provider().isClaude() {
			// The overage guard's kill and record write in flight finish
			// first, bounded (review C5c items 1, 2): a close that ends the
			// process must not abandon either.
			s.joinOverage()
		}
		s.mu.Lock()
		s.closed = true
		close(s.done)
		if s.fastTimer != nil {
			// A fast reset's deadline outlives nothing (review C2c 3).
			s.fastTimer.Stop()
		}
		client := s.client
		s.mu.Unlock()
		// The skill scan in flight is cancelled and every later request
		// refused; a result already on its way is dropped by applySkills,
		// which finds s.closed (plan 043 P5).
		s.scanner.close()
		// Before the client is torn down and well before the log is closed:
		// every parked ask ends as closing, and those endings are committed by
		// the log's own close phases rather than dropped (plan 021 §3.3, X4).
		// The handlers they wake then reply to the agent, exactly as falling
		// through on s.done used to.
		//
		// It is also what keeps the outcome "closing" rather than "cancelled by
		// call" now that each parked ask watches its own request's context
		// (decideAsk): those contexts are ended by the client's own close
		// below, which is strictly after this.
		s.asks.Close()
		s.askStop()
		if client != nil {
			s.closeErr = client.Close()
			if n := client.StderrDropped(); n > 0 {
				// claude's stderr sink was behind, and its queue dropped
				// what it could not hold (review C5d item 8): said once.
				s.log.Note(journal.DiagNote{Kind: "stderr_dropped", Fields: map[string]any{"chunks": n}})
				s.diagLine(fmt.Sprintf("craze: %d chunks of the agent's stderr were dropped: its sink was behind", n))
			}
		}
		if s.provider().isClaude() {
			// Again, within what is left of the same bounds (review C5d item
			// 2): a trip the read loop handled while the close was under way
			// — its write, its stop — is joined too. The client is closed: no
			// trip comes after this.
			s.joinOverage()
		}
		// The child's stderr copy has finished by now (Client.Close waits for
		// it), so this is where its last unterminated line can be noted — and
		// it has to be before the log, which is the note cutoff (Close closes
		// it once this has returned).
		s.tee.Flush()
	})
	<-s.closeDone
}

// The three blocking requests an agent can make all take the same path (plan
// 021 §3.6), on the handler goroutine ACP gave them, which may block:
//
//  1. craze's approval policy (ApprovalPolicy). A resolution it can make itself
//     is written as one Automatic record — the Auto opening a question or a plan
//     has always published, plus its ending — and answered without ever parking.
//  2. the turn the request belongs to (askToken). A request from a turn that is
//     over raises no card at all: it is one self-contained ending with the body,
//     so the record says what was asked without anyone being shown a question
//     nobody could answer.
//  3. the registry: open, flush, wait, flush, answer (decideAsk).
//
// The flushes are the causal barriers. The one after an opening delivers the
// card before the handler blocks; the one before the decision goes back to the
// agent keeps the ask's ending ahead of whatever the agent writes once it has
// its answer — which is what makes an automatic question's line still precede
// the text that follows it. A flush that fails
// is an ordering nicety lost, never a reason to change the decision.
func (s *session) onPermission(a acp.Arrival, req acp.PermissionRequest) acp.PermissionDecision {
	ask := AskRequest{Kind: AskPermission, Body: AskBody{Permission: permissionBody(req)}}
	if label := s.childLabel(a); label != "" {
		ask.Body.Permission.Tool = strings.TrimSpace(ask.Body.Permission.Tool + " · " + label)
	}
	token, live := s.askToken(a)
	if EffectiveApproval(s.opts).Permission == ApprovalAllow {
		// Force. An option that allows it, or — when the request offers none —
		// the cancel today's PickYoloAllow miss produced, now with a record
		// saying policy did it (§2.3's "none at all" row).
		ans := AskAnswer{Cancel: true}
		id, ok := s.provider().ForceOption(req.Options)
		if ok {
			ans = AskAnswer{OptionID: id}
		}
		if ok || !s.provider().forceMissShowsCard() {
			rec := s.automaticAsk(token, ask, ans)
			dec := permissionDecision(rec)
			dec.Replied = s.reportedBy(rec.ID)
			return dec
		}
		// Claude with no allow_once: force answers nothing, and the card
		// shows (plan 052 § B6).
	}
	if !live {
		return permissionDecision(s.staleAsk(ask))
	}
	rec, replied := s.decideAsk(a, token, ask)
	dec := permissionDecision(rec)
	dec.Replied = replied
	return dec
}

// onAskQuestion parks a question under policy ask, and otherwise answers it
// with each question's first option and reports what it sent.
func (s *session) onAskQuestion(a acp.Arrival, req acp.AskQuestionRequest) acp.AskDecision {
	ask := AskRequest{Kind: AskQuestion, Body: AskBody{Question: questionBody(req)}}
	if label := s.childLabel(a); label != "" {
		ask.Body.Question.Title = strings.TrimSpace(label + " · " + ask.Body.Question.Title)
	}
	token, live := s.askToken(a)
	if EffectiveApproval(s.opts).Question == ApprovalFirstOption {
		rec := s.automaticAsk(token, ask, AskAnswer{Answers: acp.AskAutoAnswers(req)})
		dec := askDecision(rec)
		dec.Replied = s.reportedBy(rec.ID)
		return dec
	}
	if !live {
		return askDecision(s.staleAsk(ask))
	}
	rec, replied := s.decideAsk(a, token, ask)
	dec := askDecision(rec)
	dec.Replied = replied
	return dec
}

func questionsFromRequest(req acp.AskQuestionRequest) []Question {
	out := make([]Question, 0, len(req.Questions))
	for _, q := range req.Questions {
		opts := make([]Option, 0, len(q.Options))
		for _, o := range q.Options {
			opts = append(opts, Option{ID: o.ID, Label: sanitizeText(o.Label), Description: sanitizeText(o.Description)})
		}
		if len(opts) == 0 {
			// A question with no options still needs something to press; the
			// empty id is dropped when the reply is built, so craze never
			// invents an option id.
			opts = append(opts, Option{Label: "OK"})
		}
		out = append(out, Question{
			ID:            q.ID,
			Prompt:        sanitizeText(q.Prompt),
			Options:       opts,
			AllowMultiple: q.AllowMultiple,
			AllowText:     q.AllowText,
			Required:      q.Required,
		})
	}
	return out
}

// onCreatePlan mirrors onAskQuestion: park under policy ask, accept and report
// under accept — and, under return (plan 041 X28), record the plan as an
// automatic answer that did not accept, end the turn it belongs to, and answer
// the request cancelled: the agent is told to stop before it hears that its
// plan went unaccepted, so it never acts on it.
func (s *session) onCreatePlan(a acp.Arrival, req acp.CreatePlanRequest) acp.PlanDecision {
	ask := AskRequest{Kind: AskPlan, Body: AskBody{Plan: planBody(req)}}
	token, live := s.askToken(a)
	switch EffectiveApproval(s.opts).Plan {
	case ApprovalAccept:
		rec := s.automaticAsk(token, ask, AskAnswer{Accept: true})
		dec := planDecision(rec)
		dec.Replied = s.reportedBy(rec.ID)
		return dec
	case ApprovalReturn:
		if s.provider().isClaude() {
			return s.claudeReturnPlan(token, live, ask)
		}
		return s.returnPlan(a, token, live, ask)
	}
	if !live {
		return planDecision(s.staleAsk(ask))
	}
	gen, calm := s.cancelGen()
	rec, replied := s.decideAsk(a, token, ask)
	if rec.Outcome == AskAnswered && rec.Answer.Reject && calm {
		s.notePlanKept(token, gen)
	}
	dec := planDecision(rec)
	dec.Replied = replied
	return dec
}

// returnPlanCancelWait bounds how long a returned plan's handler waits for
// its session/cancel to be written before it gives the request its answer
// (returnPlan): one notification, unless the agent has stopped reading. It
// bounds the handler alone, never the turn's hold (planHold), which lasts
// until the write has returned. A variable only so a test can pass it.
var returnPlanCancelWait = 5 * time.Second

// returnPlanSeam sees returnPlan reach a stage — "handler", as it starts;
// "decided", with the plan recorded as returned and the turn's cancel not yet
// written; "writing", on the write's own goroutine, the cancel about to be
// written and the handler's bounded wait for it begun — a no-op, and the
// barrier a test places another cancel, a turn's end, a next prompt or a
// stalled writer at.
var returnPlanSeam = func(stage string) {}

// returnPlan is ApprovalReturn's whole answer to a plan request (plan 041 X28):
// the plan is handed back — recorded as an automatic answer that did not
// accept — the turn it belongs to is ended (session/cancel), and the request
// is answered cancelled, so the agent never acts on a plan nobody read. Each
// step only when it is this handler's to take:
//
//   - A request whose turn is over (live false, askToken) is recorded as any
//     stale request is (staleAsk), and nothing is cancelled.
//   - The answer is claimed for this handler first (acp.Arrival.Claim). One
//     that a person's cancel or a close answered already is recorded as such
//     an answer is when no handler gives it (onEarlyAnswer's cancelled
//     ending), and nothing is cancelled: a cancel won the race, and the turn
//     ends as that cancel's.
//   - Claimed, the turn must still be craze's own turn in flight, not being
//     released, with no other return's cancel owed (s.mu); and from that same
//     section a cancel is owed for it (planHold), which the prompt's release
//     waits for — so the turn's claim, the fence the next prompt's admission
//     meets, is held until the cancel is on the wire, and the cancel can reach
//     no other turn. A request from the agent's own turn (no turn of craze's)
//     has no such fence and is answered cancelled, policy's, with no
//     session/cancel: the agent hears its plan unaccepted.
//
// Only then is the plan recorded as returned — the one record of an automatic
// answer that did not accept, which a waiter reads as this policy having ended
// the turn — the plan turn's own asks cancelled (never another turn's), and
// session/cancel written: before the answer, while the agent still waits on
// it, the cancel answering no held request (the request's answer is this
// handler's, as its decision). Nothing waits for the prompt to return, which
// would wait on the very answer this goroutine has yet to give.
//
// The write runs on its own goroutine, and the hold is given back on its
// account alone: when the write has returned, written or failed, or the
// session is done (Close fails a write still blocked). A write abandoned on
// a timer could still land after the next prompt's — Notify reads its
// context only before the encoder, and the encoder's lock promises no order
// — so the handler's wait is bounded (returnPlanCancelWait) and the hold is
// not: a handler that stops waiting answers the request, and the turn's
// claim stays held until the cancel is on the wire.
func (s *session) returnPlan(a acp.Arrival, token TurnToken, live bool, ask AskRequest) acp.PlanDecision {
	returnPlanSeam("handler")
	cancelled := acp.PlanDecision{Cancelled: true}
	if !live {
		s.staleAsk(ask)
		return cancelled
	}
	if !a.Claim() {
		s.asks.AnsweredEarly(token, ask, AskCancelled, AskByProvider)
		s.flushAsks()
		return cancelled
	}
	client := s.clientRef()
	s.mu.Lock()
	ours := client != nil && a.InTurn && s.inPrompt && !s.releasing && s.planHold == nil && s.turnActiveLocked(a.Turn)
	var hold chan struct{}
	if ours {
		s.cancelling = true
		hold = make(chan struct{})
		s.planHold = hold
	}
	s.mu.Unlock()
	switch {
	case !ours && a.InTurn:
		s.staleAsk(ask)
		return cancelled
	case !ours:
		s.asks.AnsweredEarly(token, ask, AskCancelled, AskByPolicy)
		s.flushAsks()
		return cancelled
	}
	rec := s.automaticAsk(token, ask, AskAnswer{Reject: true})
	s.asks.CancelOwnTurn(token)
	returnPlanSeam("decided")
	written := make(chan struct{})
	go func() {
		defer close(written)
		returnPlanSeam("writing")
		_ = client.CancelHeld(context.Background(), acp.HeldRequests{})
	}()
	go func() {
		select {
		case <-written:
		case <-s.done:
		}
		s.mu.Lock()
		if s.planHold == hold {
			s.planHold = nil
		}
		s.mu.Unlock()
		close(hold)
	}()
	wait := time.NewTimer(returnPlanCancelWait)
	defer wait.Stop()
	select {
	case <-written:
	case <-wait.C:
	case <-s.done:
	}
	cancelled.Replied = s.reportedBy(rec.ID)
	return cancelled
}

// onEarlyAnswer is ACP reporting a blocking request it answered before any
// handler of craze's ever ran: a cancel or a close that got there first, or a
// turn that had gone stale (plan 021 §3.6). No handler runs
// for it, so nothing parks and — without this — the agent's question would
// leave no trace at all (§2.3's last-but-two row). It becomes one
// self-contained ending, with the body and no opening, so the record says what
// was asked without a card ever being raised for a request nobody can answer.
//
// NOT CLOSED, deliberately: this runs on the request's
// own handler goroutine, and Close joins no such goroutine. One that has not
// run by the time the session answers its request and closes the log writes
// nothing at all — the enqueue below is refused at the cut — so that request
// leaves ZERO published endings. Closing it needs requests accounted for at
// registration and their recording completed before the log's cutoff, which
// would mean joining goroutines that may be parked on a decision: the deadlock
// the close phases exist to avoid.
func (s *session) onEarlyAnswer(e acp.EarlyAnswer) {
	req, ok := earlyAskRequest(e.Params)
	if !ok {
		return
	}
	outcome, by := AskCancelled, AskByProvider
	switch e.Reason {
	case acp.EarlyStaleTurn:
		outcome = AskTurnEnded
	case acp.EarlyClosed:
		outcome = AskClosing
	case acp.EarlyWithdrawn:
		by = AskByWithdrawn
	}
	// The token is only the record's: the ask is resolved as it is minted, so
	// no turn's lifecycle can reach it. A request that belonged to no turn of
	// craze's own says so.
	token, _ := s.askToken(e.Arrival())
	s.asks.AnsweredEarly(token, req, outcome, by)
}

// earlyAskRequest is one early-answered request as the registry takes it. The
// bodies are built by the same three functions the handlers use, so what an
// early ending records is exactly what the card would have shown.
func earlyAskRequest(p acp.RequestParams) (AskRequest, bool) {
	switch {
	case p.Permission != nil:
		return AskRequest{Kind: AskPermission, Body: AskBody{Permission: permissionBody(*p.Permission)}}, true
	case p.Ask != nil:
		return AskRequest{Kind: AskQuestion, Body: AskBody{Question: questionBody(*p.Ask)}}, true
	case p.Plan != nil:
		return AskRequest{Kind: AskPlan, Body: AskBody{Plan: planBody(*p.Plan)}}, true
	default:
		return AskRequest{}, false
	}
}

// askToken is the registry token a blocking request parks against, and whether
// it may be parked at all. It is the whole of "which turn does this belong to",
// and it needs both halves of the request's Arrival (acp.Arrival): ACP's
// counter alone cannot tell a retired turn's request from one that belongs to
// no turn, because a prompt returning clears inTurn without moving the counter.
func (s *session) askToken(a acp.Arrival) (TurnToken, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !a.InTurn {
		// It arrived between craze's turns, or during a turn the agent started
		// itself. It belongs to no turn of craze's own, so no turn's end may
		// take it away: it parks on the no-turn token and ends by an answer, a
		// cancel, or the close.
		return TurnToken{}, true
	}
	if s.inPrompt && s.turnActiveLocked(a.Turn) {
		// The client says this exact turn is the one it is running and that its
		// prompt is still in flight, so s.token — installed before that prompt
		// entered the client and cleared only after it came back — is that
		// turn's own and not its successor's (turnActiveLocked).
		return s.token, true
	}
	// It belonged to a turn of craze's own and that turn is over: either a
	// later prompt has been accepted (the counter moved on), or this one has
	// returned (no prompt is in flight), or the next one is installed and not
	// yet on the wire (the counter still says this turn, but the prompt that
	// held it has ended). A card for it would be answered into whatever is
	// running now, so there is no card — only the record.
	return TurnToken{}, false
}

// decideAsk is the whole of a handler's parked path: open, flush, wait, flush.
// It answers with the record the handler replies from and the Replied hook that
// records what became of that reply.
//
// **The ask is opened against the request's own context** (acp.Arrival.Call),
// not against something session-wide: the client ends it the moment anything
// else answers the request — a Cancel, a CancelHeld, a Close — so an ask whose
// request has already been answered resolves as cancelled by the call at once,
// rather than sitting on screen with the agent no longer listening. A handler
// called directly, by a test or by anything else with no
// context of its own, falls back to the session's, which is the backstop it
// always was.
//
// A signal already up **before** the open raises no card at all: the request is
// gone, so there is nothing to show anyone, and what it is owed is the same
// self-contained record an early answer gets — cancelled, by the call, with the
// body. That keeps the two sides of the window saying the same thing: the
// ending is "cancelled by call" whether the signal arrived a moment before the
// insert or a moment after it, and only the card differs.
//
// The only error Open has is an adopted id already in use, and nothing here
// adopts one, so the zero record it falls back to is unreachable — and reads as
// the cancelled decision anyway (permissionDecision and its two siblings answer
// an outcome they do not know with a cancel). A lifecycle refusal — the turn
// ended or was cancelled between the
// token being read and the insert, the session closed, the outbox full — comes
// back as an ask that is already resolved, and Wait answers with that ending
// like any other. That check is the registry's own, atomic with the insert,
// which is what closes the window the baseline's two-step park-then-publish
// left open.
//
// NOT CLOSED, deliberately: a handler that captured
// this turn's token and lost the race to EndTurn has its refused Open's
// self-contained ending enqueued AFTER the turn's EventDone, so a consumer sees
// one ending for a request it was never shown arrive past the end of the turn.
// The ending is in the record and nothing is lost; only its position is odd.
// Closing it needs the terminal flush to join handler goroutines that may be
// parked on a decision, which is the deadlock the close phases exist to avoid.
func (s *session) decideAsk(a acp.Arrival, token TurnToken, req AskRequest) (AskRecord, func(acp.ReplyDisposition)) {
	ctx := s.askCall(a)
	if ctx.Err() != nil {
		rec := s.asks.AnsweredEarly(token, req, AskCancelled, callEndedBy(ctx))
		s.flushAsks()
		return rec, s.reportedBy(rec.ID)
	}
	parked, err := s.asks.Open(ctx, token, req)
	if err != nil {
		return AskRecord{}, nil
	}
	s.flushAsks()
	rec := parked.Wait()
	s.flushAsks()
	return rec, askReported(parked)
}

// askCall is the context an ask opened for a is watched on: the request's own,
// and the session's when the arrival carries none (decideAsk). The session's is
// the backstop it has always been — Close resolves every parked ask before it
// fires — and a future harness Gate's Ask brings a real per-call context of its
// own through the same argument.
func (s *session) askCall(a acp.Arrival) context.Context {
	if a.Call != nil {
		return a.Call
	}
	return s.askCtx
}

// automaticAsk records a resolution craze's own policy made and waits for the
// outbox, so the opening and its ending are both in the record before the text
// the agent writes once it has been answered.
func (s *session) automaticAsk(token TurnToken, req AskRequest, a AskAnswer) AskRecord {
	rec := s.asks.Automatic(token, req, a)
	s.flushAsks()
	return rec
}

// staleAsk records a request whose own turn is over, as one self-contained
// ending with no opening, and waits for the outbox for the same reason every
// other handler path does.
func (s *session) staleAsk(req AskRequest) AskRecord {
	rec := s.asks.AnsweredEarly(TurnToken{}, req, AskTurnEnded, AskByTurn)
	s.flushAsks()
	return rec
}

// flushAsks waits for everything the registry has enqueued so far. It runs on a
// provider handler goroutine or on the prompt's, never the primary's reader, and
// blocks exactly as an emit from the same goroutine blocks today — **the
// session's own done is what ends it**, as it ends an emit (emitCtx), so a
// Close that waits for one of those goroutines can never be waiting for a
// barrier only its own last phase could free.
func (s *session) flushAsks() { _ = s.log.Flush(context.Background(), s.done) }

// flushDelta is the read loop's barrier behind a settings delta it enqueued
// (onUpdate). The delta has to be admitted under s.mu, in the section that
// mutated the snapshot, or its order against a client's own Set would be the
// order two goroutines happened to reach the log in (plan 021 §3.8); what this
// gives back is the one thing publishing directly used to give for free —
// "emitted means buffered". The read loop waits here exactly as it waited
// inside emit, so the agent's next update is behind this one on the primary and
// `craze prompt --json`'s title line keeps its position.
//
// It is bounded by the session's own done, as every flush a session makes on
// its own goroutines is (EventLog.Flush): a Close that waits for this goroutine
// before it closes the log would otherwise be waiting for itself.
func (s *session) flushDelta() { _ = s.log.Flush(context.Background(), s.done) }

// askReported is the Replied hook for a parked ask: what became of the reply
// carrying its decision, recorded against THIS ask and not against its id,
// because a reply that comes back late must not land on whatever holds that id
// now (Ask.Report).
func askReported(a *Ask) func(acp.ReplyDisposition) {
	return func(d acp.ReplyDisposition) { a.Report(askReport(d)) }
}

// reportedBy is askReported for a record with no handle: an automatic
// resolution, whose id was minted and is never reused.
func (s *session) reportedBy(id string) func(acp.ReplyDisposition) {
	return func(d acp.ReplyDisposition) { s.asks.Report(id, askReport(d)) }
}

// askReport is one ACP disposition as the registry records it. Both hooks read
// it the same way, so what a reply's fate means is said once.
func askReport(d acp.ReplyDisposition) AskReport {
	return AskReport{Delivered: d.Delivered, Lost: d.Lost}
}

// permissionBody, questionBody and planBody are the three openings, built once
// and shared by the handlers and by the early-answer path, so a request that
// never raised a card is recorded exactly as one that did. The id is the
// registry's to fill in.
func permissionBody(req acp.PermissionRequest) *PermissionEvent {
	opts := make([]PermissionOption, 0, len(req.Options))
	for _, o := range req.Options {
		opts = append(opts, PermissionOption{
			OptionID: o.OptionID,
			Name:     sanitizeText(o.Name),
			Kind:     o.Kind,
		})
	}
	return &PermissionEvent{Tool: sanitizeText(req.ToolCall.Title), Options: opts}
}

func questionBody(req acp.AskQuestionRequest) *QuestionEvent {
	return &QuestionEvent{Title: sanitizeText(req.Title), Questions: questionsFromRequest(req)}
}

func planBody(req acp.CreatePlanRequest) *PlanEvent {
	return &PlanEvent{
		Name:     sanitizeText(req.DisplayName()),
		Overview: sanitizeText(req.Overview),
		Plan:     sanitizeText(req.PlanText()),
		Todos:    todosFromWire(req.Todos),
	}
}

// permissionDecision, askDecision and planDecision are one ask's record as the
// decision the agent is waiting for. Only an answer and an automatic
// resolution decide anything; every other ending — cancelled, its turn's end,
// the close — is the cancelled outcome, which is what the agent was always told
// then.
func permissionDecision(rec AskRecord) acp.PermissionDecision {
	switch rec.Outcome {
	case AskAnswered, AskAutomatic:
		return acp.PermissionDecision{OptionID: rec.Answer.OptionID}
	default:
		return acp.PermissionDecision{Cancelled: true}
	}
}

func askDecision(rec AskRecord) acp.AskDecision {
	switch rec.Outcome {
	case AskAnswered, AskAutomatic:
		switch {
		case rec.Answer.Cancel:
			return acp.AskDecision{Cancelled: true}
		case rec.Answer.Skip:
			return acp.AskDecision{Skip: true}
		}
		return acp.AskDecision{Answers: rec.Answer.Answers, Text: rec.Answer.Text}
	default:
		return acp.AskDecision{Cancelled: true}
	}
}

func planDecision(rec AskRecord) acp.PlanDecision {
	switch rec.Outcome {
	case AskAnswered, AskAutomatic:
		return acp.PlanDecision{Accept: rec.Answer.Accept}
	default:
		return acp.PlanDecision{Cancelled: true}
	}
}

// turnActiveLocked reports whether the turn a request arrived in is the one the
// client is running *with a prompt of craze's own still in flight for it*;
// callers hold s.mu. With no client — before Start, and in the unit tests —
// there is one turn and it is turn 0. The lock order is session then client:
// the client answers this without taking any lock the session holds, and it
// never calls back into the session under its own.
//
// It is one atomic ACP check and not a counter comparison, because counter
// equality alone cannot say whose token s.token is (acp.Client.TurnActive):
// between one prompt returning and the next entering
// PromptBlocks the counter still names the old turn while the session already
// holds the new one's.
func (s *session) turnActiveLocked(turn int) bool {
	if s.client == nil {
		return turn == 0
	}
	return s.client.TurnActive(turn)
}

// onUpdateTodos merges the request into Snapshot.Todos and returns the merged
// list, which the client echoes back to cursor.
func (s *session) onUpdateTodos(req acp.UpdateTodosRequest) []acp.TodoItem {
	s.mu.Lock()
	s.snap.Todos = mergeTodos(s.snap.Todos, todosFromWire(req.Todos), req.Merge)
	s.snap.TodosUpdatedAt = time.Now()
	todos := append([]Todo(nil), s.snap.Todos...)
	s.mu.Unlock()
	s.emit(Event{Type: EventTodos, Todos: todos})
	return todosToWire(todos)
}

// onTaskReceipt joins the sub-agent receipt onto its tool call, in either
// arrival order: the receipt is parked when the tool_call has not landed yet.
func (s *session) onTaskReceipt(req acp.TaskRequest) {
	if req.ToolCallID == "" {
		return
	}
	s.toolPub.Lock()
	defer s.toolPub.Unlock()
	info := TaskInfo{
		Description:  sanitizeText(req.Description),
		Prompt:       truncateUTF8(sanitizeText(req.Prompt), taskPromptCap),
		Model:        sanitizeText(req.Model),
		AgentID:      sanitizeText(req.AgentID),
		SubagentType: subagentTypeName(req.SubagentType),
		DurationMs:   req.DurationMs,
		Receipt:      true,
	}
	s.mu.Lock()
	tool, ok := s.tools[req.ToolCallID]
	if !ok {
		s.parkTaskReceiptLocked(req.ToolCallID, info)
		s.mu.Unlock()
		return
	}
	tool.Task = mergeTaskInfo(tool.Task, info)
	s.tools[req.ToolCallID] = tool
	extras := s.syncToolRowLocked(tool)
	out := cloneTool(s.tools[req.ToolCallID])
	s.mu.Unlock()
	s.emit(Event{Type: EventTool, Tool: &out})
	s.emitAll(extras)
}

type sessionUpdateWire struct {
	SessionUpdate     string                 `json:"sessionUpdate"`
	Content           json.RawMessage        `json:"content,omitempty"`
	ToolCallID        string                 `json:"toolCallId,omitempty"`
	Title             *string                `json:"title,omitempty"`
	Kind              *string                `json:"kind,omitempty"`
	Status            *string                `json:"status,omitempty"`
	RawInput          json.RawMessage        `json:"rawInput,omitempty"`
	RawOutput         json.RawMessage        `json:"rawOutput,omitempty"`
	Locations         json.RawMessage        `json:"locations,omitempty"`
	AvailableCommands []acp.AvailableCommand `json:"availableCommands,omitempty"`
	CurrentModeID     string                 `json:"currentModeId,omitempty"`
	ConfigOptions     json.RawMessage        `json:"configOptions,omitempty"`
	// MessageID is claude's message id on a text or thought chunk.
	MessageID string          `json:"messageId,omitempty"`
	Entries   json.RawMessage `json:"entries,omitempty"`
}

func (s *session) onUpdate(n acp.SessionNotification) {
	var u sessionUpdateWire
	if err := json.Unmarshal(n.Update, &u); err != nil {
		return
	}
	if n.Child != "" {
		s.onChildUpdate(n.Child, n.ToolName, u, n.Update)
		return
	}
	if s.replaying.Load() {
		// A replayed prompt arrives in chunks and has to draw one user block,
		// so the chunks are coalesced and pushed out by the next update of
		// any other kind (or by replay end). Outside a replay the case is
		// deliberately absent: grok echoes the user's own prompt live,
		// and emitting that would double every user block in the TUI and add
		// user lines to `craze prompt --json`.
		if u.SessionUpdate == updateUserMessage {
			text := messageText(u.Content)
			s.mu.Lock()
			s.replayUser.WriteString(text)
			s.mu.Unlock()
			return
		}
		s.flushReplayUser()
	}
	switch u.SessionUpdate {
	case acp.UpdateSessionMessage:
		// claude: the root's copy of a prompt it sent a child (§ E3).
		s.claudeSessionMessage(n.Update)
	case acp.UpdateUsage:
		// claude: the context meter and the model in use (§ D1).
		s.onClaudeUsage(n.Update)
	case acp.UpdateCompaction:
		// claude: a compaction, as a transcript note (§ B2).
		s.onClaudeCompaction(n.Update)
	case acp.UpdateNotice:
		// claude: one of Claude Code's notices, as a transcript note (§ B2).
		s.onClaudeNotice(n.Update)
	case acp.UpdateAgentMessage:
		s.emit(Event{Type: EventText, Text: s.rootText(u)})
	case acp.UpdateAgentThought:
		s.endTextRun()
		s.emit(Event{Type: EventThought, Text: messageText(u.Content)})
	case acp.UpdateToolCall, acp.UpdateToolCallUpd:
		delta, ok := toolDeltaFromWire(u)
		if !ok {
			return
		}
		s.endTextRun()
		s.noteToolOwner(delta.id)
		delta.wireName = n.ToolName
		s.publishToolDelta(delta)
	case acp.UpdateAvailableCommands:
		commands := commandsFromUpdate(u.AvailableCommands)
		s.mu.Lock()
		before, beforePlugins := s.snap.Commands, s.snap.Plugins
		s.snap.Commands = commands
		// The first update of the session ends the provisional spelling, and
		// every update re-resolves: a name the agent has taken over must stop
		// being offered bare the moment it does.
		first := !s.commandsSeen
		s.commandsSeen = true
		s.snap.Plugins = s.resolvePluginsLocked()
		// ONE delta for whatever this update changed (plan 043 P3): the
		// catalog and the on-disk entries resolved against it — both, when
		// either moved, as they have always travelled — and the slash catalog
		// built from them, with the skills the last scan found. A delta that
		// carries the commands always restates the slash section too, as an
		// install does, even when the catalog came out the same: an agent's
		// own /help whose description changed moves the commands and not the
		// catalog, which the builtin shadows, and a client must still read the
		// two as one change (astra C1 H6). An update that changed nothing —
		// cursor re-sends the catalog it already sent — says nothing at all
		// (D3).
		st := &StateDelta{Slash: s.slashChangedLocked()}
		if !slices.Equal(before, s.snap.Commands) || !slices.Equal(beforePlugins, s.snap.Plugins) {
			st.Commands = &CommandsState{Commands: append([]CommandInfo(nil), s.snap.Commands...)}
			st.Plugins = &PluginsState{Plugins: append([]PluginCommand(nil), s.snap.Plugins...)}
			if st.Slash == nil {
				st.Slash = &SlashCatalog{Items: cloneSlash(s.snap.Slash)}
			}
		}
		if st.Commands != nil || st.Slash != nil {
			s.enqueueDeltaLocked("", Event{}, st)
		}
		if first {
			// Closed after the rows are resolved AND after the delta that says
			// so is enqueued, and still before s.mu is released: a prompt
			// waiting on it cannot wake into the old resolution — it has to
			// take this very lock to read one — and anything else waiting on it
			// may flush and be sure the catalog's delta is in the outbox.
			// Enqueuing takes only the outbox's leaf mutex and cannot block, so
			// there is nothing between the two lines for the close to be late
			// for.
			close(s.commandsApplied)
		}
		s.mu.Unlock()
		s.flushReadLoopDelta()
		// A new catalog is a trigger for the skills too (plan 043 P5): grok
		// advertises the skills it has loaded, and one created since the last
		// scan is as likely to be on disk. Asked for with s.mu released, and
		// it waits on nothing, so the read loop is never held by a walk.
		s.scanner.request()
	case acp.UpdateCurrentMode:
		if u.CurrentModeID != "" {
			mode := sanitizeText(u.CurrentModeID)
			s.mu.Lock()
			s.snap.CurrentMode = mode
			s.markAgentWroteLocked(&s.agentWrote.mode)
			// The mode rides on the event: a mode that changed and changed
			// back is invisible in the snapshot, and the UI has to see it.
			// Event.Mode as well as the section, because this is the agent's
			// own change and a client retires a plan offer on that field.
			s.enqueueDeltaLocked("", Event{Mode: mode}, &StateDelta{Mode: &mode})
			s.inUseCheckLocked()
			s.mu.Unlock()
			s.flushReadLoopDelta()
		}
	case acp.UpdateSessionInfo:
		// session_info_update reuses the tool title field on the wire.
		title := ""
		if u.Title != nil {
			title = sanitizeText(*u.Title)
		}
		if title == "" {
			return
		}
		s.mu.Lock()
		if s.titlePinned {
			// /rename won: the user's name for the session outlives every
			// title the agent invents, including one produced by a live turn
			// after a --continue. Nothing changed, so nothing is said.
			s.mu.Unlock()
			return
		}
		s.snap.Title = title
		s.markAgentWroteLocked(&s.agentWrote.title)
		// Event.Text carries the new title so `prompt --json` can emit a title
		// line and the TUI can write it to the index as an agent title, exactly
		// as it always has; the section carries the same fact for a client that
		// folds state.
		s.enqueueDeltaLocked("", Event{Text: title}, &StateDelta{Title: &title})
		s.mu.Unlock()
		s.flushReadLoopDelta()
	case acp.UpdateConfigOption:
		cfg := parseConfigOptions(u.ConfigOptions)
		s.mu.Lock()
		// The model section too, when the provider keeps its model in a config
		// option and this update is a model CHANGE (applyConfigLocked): for such
		// a provider, that is how a model change is announced, and a client left
		// to read it off the config section alone would never see CurrentModel
		// or the model revision move (r23 finding 3).
		moved := s.applyConfigLocked(cfg)
		s.markAgentWroteLocked(&s.agentWrote.config)
		// Claude's fast mode turned on is turned off again (plan 052 § D3).
		s.keepFastOffLocked(cfg)
		st := &StateDelta{Config: &ConfigState{Options: cloneConfig(cfg)}}
		if moved {
			model := s.snap.CurrentModel
			st.Model = &model
			s.markAgentWroteLocked(&s.agentWrote.model)
		}
		// A model a settings reply installed and no delta has said yet
		// (modelUnannounced) is said here, ahead of its setter's section: grok
		// pushes the new model's catalog right behind its reply, and a config
		// section published without the model would pair the model a client
		// folded last with the new model's options until the setter's delta
		// (review of plan 060 C2, item 3). Not the agent's write: the reply's.
		s.enqueueDeltaLocked("", Event{}, s.owedModelLocked(st))
		// claude's model in use belongs to the options it was reported
		// under (L3 F1).
		s.inUseCheckLocked()
		s.mu.Unlock()
		s.flushReadLoopDelta()
	case acp.UpdatePlan:
		if !s.provider().planUpdatesAreTodos {
			return
		}
		todos, ok := planEntriesToTodos(u.Entries)
		if !ok {
			return
		}
		s.mu.Lock()
		s.snap.Todos = todos
		s.snap.TodosUpdatedAt = time.Now()
		out := append([]Todo(nil), todos...)
		s.mu.Unlock()
		s.emit(Event{Type: EventTodos, Todos: out})
	}
}

// applyConfigLocked installs cfg as the session's catalog, and moves
// CurrentModel with it when the provider keeps its model in a config option and
// cfg says the model CHANGED — reporting whether it moved it. It is the one
// derivation both authors of a catalog go through: the agent's own
// config_option_update (onUpdate), which then marks the sections and enqueues
// its delta, and a settings reply to an ordinary option (onSettingsReply) — the
// catalog it carries, or the held one with the option at the value sent —
// which does neither, because its setter announces it (plan 025 design 1). s.mu
// is held.
//
// Three conditions, and each closes a different way of being wrong:
//
//   - the option's value is non-empty and DIFFERS from CurrentModel, or there
//     is nothing to announce;
//   - and either there was no such option before — its FIRST appearance is how
//     a session that started without one learns its model, and treating that
//     as "no previous value, so say nothing" left CurrentModel permanently
//     wrong, with every later identical update now having a previous value
//     equal to it and so repairing nothing (r25 finding 3) —
//   - or the previous option's value differs from this one. An update that
//     merely RE-LISTS the value the option already had says nothing about the
//     model: every one of cursor's carries every option, and a stale re-list
//     must not write its value over a CurrentModel that session/set_model has
//     since moved.
//
// A FIRST appearance has no previous value to be judged stale against, and that
// is the hole r27 finding 2 names: session/set_model moves the model, the agent
// then introduces its model option carrying the value it held BEFORE the
// set_model, and "no previous option" alone would adopt it and roll the model
// back. The marker a direct set_model leaves (noteDirectModelSetLocked) closes
// it — the first appearance consumes the marker and derives nothing from a
// report whose value is one the agent could honestly have held before one of
// craze's own sets, while a value that is NEITHER a pre-set value nor the
// current model is a real change like any other and moves the model again (r28
// finding 2: the marker is value-blind no longer — it used to suppress EVERY
// value on the option's first appearance, not merely a stale one, which left
// CurrentModel stuck on a value the agent had since moved past).
func (s *session) applyConfigLocked(cfg []ConfigOption) bool {
	was := ModelConfigOptionIn(s.snap.Config)
	now := ModelConfigOptionIn(cfg)
	s.snap.Config = cfg
	s.configModelsLocked()
	stale := was == nil && now != nil && (s.modelBeforeAny || s.modelBeforeSet[now.Current])
	if now != nil {
		// The marker's whole life is "until the option appears", whether or not
		// this appearance had anything to say about the model: it is consumed in
		// full, not merely the one value it happened to match — the bounded set
		// and the overflow bit alike (r30 finding 6).
		s.modelBeforeSet, s.modelBeforeAny = nil, false
	}
	if now != nil && now.Current != "" && !stale &&
		now.Current != s.snap.CurrentModel && (was == nil || was.Current != now.Current) {
		s.snap.CurrentModel = now.Current
		return true
	}
	return false
}

// onSettingsReply installs what a successful settings reply says, on the read
// goroutine and before the reply is delivered to the call that sent it
// (acp.Client.SetSettingsHandler). It is the ONE place a reply's catalog is
// written, so that catalog and every catalog the agent pushes are applied in
// the order they reached the wire (plan 025 design 1, panel astra 2): a push
// that arrived ahead of the reply is overwritten by it, and one that arrives
// behind it overwrites it. A setter that wrote the reply from its own
// goroutine, as they all did, could land an older reply on top of a newer push
// — and give it the newer revision, so no revision guard could tell.
//
// It writes the snapshot and nothing else: it enqueues no delta and marks no
// section (markAgentWroteLocked). A reply is craze's own change coming back,
// announced by exactly one delta — its setter's, from the locked section that
// follows the call (SetModel, SetConfig, Start's --model tail) — and built from
// the snapshot as that section finds it, so a push applied in between is what
// that delta carries too. The section always runs once this has: a call whose
// reply was handed here returns that reply, whatever its context or the
// connection did meanwhile (acp.Conn.callReply).
//
// What is installed depends on what the call was, and there are two ways of
// knowing it was a model change:
//
//   - the call said so when it was made (acp.SettingsReply.ModelChange), and
//     then it is installed as one whatever the catalogs found here hold. The
//     agent's own updates can have changed them while it was in flight: one
//     that took the model option away would otherwise turn a model change into
//     an ordinary option's reply and leave the model where it was, the change
//     answered as a success on the old model (astra r2 item 4).
//   - the catalog the reply leaves standing — the one it carries, or the
//     session's when it carries none — has the option the call set as its
//     model option (isModelOptionID: the first of category "model", never a
//     second selector — a write of one installed as a model change moved the
//     model to that selector's value while the agent's model option still
//     named the old one, astra r5 item 1). The caller did not know the id was
//     the model's (SetConfig of an id the catalog it held did not list as
//     one) and the answer shows it. That answer is the agent's reply to a
//     write of craze's own, not a report of the agent's to be judged stale:
//     through the push's rule
//     (applyConfigLocked) a marker a direct set had armed for the very value
//     this call asked for would suppress it as a stale first appearance, and
//     the setter would confirm the model it had left while the agent held the
//     one it was asked for — for good, since every later identical update is a
//     re-list the same rule ignores (astra r3 P1). "Not known to be the model's
//     when it was sent" is not evidence of anything.
//
// So:
//
//   - set_model, and set_config_option on the model's own option, are a MODEL
//     change (adoptModelLocked). The reply's catalog is the new model's when
//     it carries one, and is installed whole — `[]` included, which clears.
//     When it carries none, the catalog the session has is the previous
//     model's, and every option in it but the mode and those of category
//     "model" is dropped — the model option moved to the new model, and a
//     second model-category selector kept at its own value, since its values
//     are models and not the previous model's settings (withoutModelOptions,
//     panel astra 3, astra r5 item 1) — unless it is already the new
//     model's (catalogOnModelLocked): an update of the agent's own that got
//     there first, or a change to the model the session was already on, and
//     then it is kept.
//   - set_config_option on any other option goes through the same derivation
//     as an agent's own update (applyConfigLocked), with the reply's catalog —
//     or, when it carries none, the catalog the session holds with the option
//     at the value it was sent, which is what the setter has always written for
//     a reply that says nothing.
//
// A catalog whose array holds a member that is not an option is refused whole
// (parseReplyConfigOptions): the error is the call's answer, and nothing of
// the reply is installed — the model, the catalog and the markers are exactly
// as they were, and the setter, told the error, announces nothing (plan 025
// design 1, "malformed is an error"; astra r2 item 7). What the agent itself
// now holds is then not known here; its next catalog says. The agent's own
// updates keep their tolerant parse.
//
// An install that moves CurrentModel leaves the Model section owed
// (modelUnannounced), which the next delta craze enqueues — the setter's —
// pays whether or not that setter's own call was a model change.
func (s *session) onSettingsReply(r acp.SettingsReply) error {
	var cfg []ConfigOption
	if r.Catalog.Present {
		var err error
		if cfg, err = parseReplyConfigOptions(r.Catalog.Options); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.snap.CurrentModel
	s.installReplyLocked(r, cfg)
	if s.snap.CurrentModel != before {
		s.modelUnannounced = true
	}
	if s.provider().isClaude() {
		// A reply's catalog is enforced as an update's is (C8 K4): a model
		// switch back that returns fast on starts a reset, whatever an
		// earlier reset concluded while the option was hidden.
		s.keepFastOffLocked(s.snap.Config)
	}
	return nil
}

// installReplyLocked is onSettingsReply's install, by what the call was: a
// model change when it said so as it was made (acp.SettingsReply.ModelChange),
// or when the catalog the reply leaves standing — its own when it carries one,
// the session's when it carries none — has the option it set as its model
// option (isModelOptionID; onSettingsReply). cfg is the reply's parsed catalog
// when it carried one. s.mu is held.
func (s *session) installReplyLocked(r acp.SettingsReply, cfg []ConfigOption) {
	standing := s.snap.Config
	if r.Catalog.Present {
		standing = cfg
	}
	if r.ModelChange || isModelOptionID(r.ConfigID, standing) {
		switch {
		case r.Catalog.Present:
			s.snap.Config = cfg
		case !s.catalogOnModelLocked(r.Value):
			s.snap.Config = withoutModelOptions(s.snap.Config, r.Value)
		}
		s.configModelsLocked()
		s.adoptModelLocked(r.Value)
		return
	}
	if !r.Catalog.Present {
		// A copy, so that applyConfigLocked compares the option as it was with
		// the option as it is now, and sees the change if it is the model's.
		cfg = cloneConfig(s.snap.Config)
		for i := range cfg {
			if cfg[i].ID == r.ConfigID {
				cfg[i].Current = r.Value
				break
			}
		}
	}
	s.applyConfigLocked(cfg)
}

// installModelsLocked installs a load's model list. For a provider whose list
// is its model option (configModels), a list that differs from one a delta
// already carried — a replayed catalog update's (configModelsLocked) — is a
// change like that one: the revision moves past it and the list is owed to
// the stream, so a client that folded the replayed list does not keep it at
// the same revision. A list nothing has published yet is the session's
// first, revision 0. s.mu is held.
func (s *session) installModelsLocked(models []ModelInfo) {
	moved := s.provider().configModels && s.snap.CatalogRevision > 0 && !EqualModels(models, s.snap.Models)
	s.snap.Models = models
	if moved {
		s.snap.CatalogRevision++
		s.catalogUnannounced = true
	}
}

// configModelsLocked rebuilds Snapshot.Models from the model option of the
// catalog just installed, for a provider whose models are that option's
// values (Provider.configModels, plan 053 § C2): a catalog that adds, drops or
// renames a model changes the list every reader of Snapshot.Models sees, as
// the install's did. A catalog with no model option leaves the list as it
// was. A list that changed moves CatalogRevision and is owed to the stream
// (catalogUnannounced): the next delta enqueued carries it as the catalog
// section, which is how an attached client's picker learns a model list
// changed (review branch item 5). Before a new session's install nothing is
// published and the install rebuilds from the final catalog, so the window
// does nothing here. s.mu is held.
func (s *session) configModelsLocked() {
	if !s.provider().configModels || s.installPending {
		return
	}
	opt := ModelConfigOptionIn(s.snap.Config)
	if opt == nil {
		return
	}
	models := configOptionModels(*opt)
	if EqualModels(models, s.snap.Models) {
		return
	}
	s.snap.Models = models
	s.snap.CatalogRevision++
	s.catalogUnannounced = true
}

// catalogOnModelLocked reports whether the catalog the session holds is
// already model's: by its model option when it has one — the first of
// category "model", the one every model change is recognised by
// (isModelOptionID), which only the agent's own update, or an earlier reply,
// can have moved there — and by CurrentModel when it has none, so that a
// set_model to the model the session is already on drops nothing. s.mu is
// held.
func (s *session) catalogOnModelLocked(model string) bool {
	if opt := ModelConfigOptionIn(s.snap.Config); opt != nil {
		return opt.Current == model
	}
	return s.snap.CurrentModel == model
}

// adoptModelLocked is a model change the agent has just accepted, written into
// the snapshot once the catalog it brought is installed, in the order plan 025
// design 2 pins for it:
//
//  1. CurrentModel is the installed catalog's model option when it has one —
//     the first of category "model" (ModelConfigOptionIn), never a second
//     selector's value — the agent's own word for the model it is now on,
//     which may be the canonical id of an alias it was sent — and the model
//     that was asked for when it has none;
//  2. noteDirectModelSetLocked, against that NEW catalog: a model option in it
//     clears every marker, and a catalog without one arms the marker with the
//     model this change moved away from (r27 finding 2);
//  3. no markAgentWroteLocked: this is craze's change coming back, not the
//     agent writing on its own, and on a new session's --model it is Start's
//     own tail that carries it into the install;
//  4. and the one delta is the caller's.
//
// It runs on the read loop, at the reply, rather than in the setter's section,
// because the model is part of what the reply says: a model option arriving
// behind the reply is then judged against a model that has already moved and a
// marker that is already armed, where the setter's section might not have run
// yet. s.mu is held.
func (s *session) adoptModelLocked(requested string) {
	before := s.snap.CurrentModel
	model := requested
	if opt := ModelConfigOptionIn(s.snap.Config); opt != nil && opt.Current != "" {
		model = opt.Current
	}
	s.snap.CurrentModel = model
	s.noteDirectModelSetLocked(s.snap.Config, before)
}

func planEntriesToTodos(raw json.RawMessage) ([]Todo, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var entries []struct {
		ID      string `json:"id"`
		Content string `json:"content"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, false
	}
	out := make([]Todo, 0, len(entries))
	for i, e := range entries {
		content := sanitizeText(e.Content)
		if strings.TrimSpace(content) == "" {
			continue
		}
		id := sanitizeText(e.ID)
		if id == "" {
			id = fmt.Sprintf("plan-%d", i)
		}
		out = append(out, Todo{
			ID:      id,
			Content: content,
			Status:  normalizeTodoStatus(e.Status),
		})
	}
	if len(out) == 0 {
		return nil, true
	}
	return out, true
}

func toolDeltaFromWire(u sessionUpdateWire) (toolDelta, bool) {
	if u.ToolCallID == "" {
		return toolDelta{}, false
	}
	d := toolDelta{
		id:     u.ToolCallID,
		title:  u.Title,
		kind:   u.Kind,
		status: u.Status,
	}
	if raw, ok := presentJSON(u.RawInput); ok {
		d.rawInput = raw
		d.hasRawInput = true
	}
	if raw, ok := presentJSON(u.RawOutput); ok {
		d.rawOutput = raw
		d.hasRawOutput = true
	}
	if raw, ok := presentJSON(u.Content); ok && raw[0] == '[' {
		d.content = raw
		d.hasContent = true
	}
	if raw, ok := presentJSON(u.Locations); ok {
		d.locations = raw
		d.hasLocations = true
	}
	return d, true
}

func messageText(raw json.RawMessage) string {
	raw, ok := presentJSON(raw)
	if !ok || raw[0] != '{' {
		return ""
	}
	var b acp.ContentBlock
	if err := json.Unmarshal(raw, &b); err != nil {
		return ""
	}
	return sanitizeText(b.Text)
}

func (s *session) emit(ev Event) { s.emitCtx(context.Background(), ev) }

// emitCtx is emit with a caller's cancellation as a third way out, and reports
// whether the event was delivered. A session that is closing drops it either
// way; ctx is for a caller that must not be held by a consumer's backlog.
//
// Delivery is the event log's Publish, which numbers the event and hands it
// to the primary on this goroutine, so a true return still means the event is
// in Events()'s buffer. Publish encodes ev before it waits for anything,
// which is why every caller hands emit a payload of its own (cloneTool,
// cloneSubagent, a copied slice): nothing may change it while it is read.
// No caller holds s.mu here; the log's boundary is never taken under it.
// flushReadLoopDelta is flushDelta for a delta the read loop enqueued: on
// claude it is not waited for (review C5c item 5) — the dispatch is held, and a
// stalled reader must never keep the read loop from a tripping usage behind it;
// the queue keeps the delta's order (emitCtx).
func (s *session) flushReadLoopDelta() {
	if s.provider().isClaude() {
		return
	}
	s.flushDelta()
}

func (s *session) emitCtx(ctx context.Context, ev Event) bool {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	if s.replaying.Load() {
		ev.Replayed = true
	}
	select {
	case <-s.done:
		s.log.Abandoned()
		return false
	default:
	}
	if s.provider().isClaude() {
		// claude's publication never waits for a reader (review C5c items 5,
		// 10): the read loop that emits must always reach a tripping usage
		// behind what it emits, so every event is queued — in the one order,
		// beside the state deltas queued the same way. An event that carries
		// an error, which the queue does not keep, is published directly,
		// once the queue ahead of it is through.
		if ev.Err == nil {
			if !s.log.EnqueueBounded(ev) {
				// Past the hard bound: nobody has read for that long, and
				// the session is stopped rather than hold more (review C5d
				// item 3).
				s.readerStalled()
				return false
			}
			return true
		}
		if s.log.Pending() {
			_ = s.log.Flush(ctx, s.done)
		}
	}
	return s.log.Publish(ctx, s.done, ev)
}

func (s *session) promptInFlight() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inPrompt
}

// mergeTodos applies one cursor/update_todos request. merge=false replaces the
// list in request order; merge=true upserts by id, keeping the existing order
// and appending ids it has not seen. Duplicate ids inside one request: last
// wins, at the position of the first occurrence.
func mergeTodos(prev, in []Todo, merge bool) []Todo {
	if !merge {
		return dedupeTodos(in)
	}
	out := append([]Todo(nil), prev...)
	index := make(map[string]int, len(out))
	for i, t := range out {
		index[t.ID] = i
	}
	for _, t := range in {
		if i, ok := index[t.ID]; ok {
			out[i] = t
			continue
		}
		index[t.ID] = len(out)
		out = append(out, t)
	}
	return out
}

func dedupeTodos(in []Todo) []Todo {
	out := make([]Todo, 0, len(in))
	index := make(map[string]int, len(in))
	for _, t := range in {
		if i, ok := index[t.ID]; ok {
			out[i] = t
			continue
		}
		index[t.ID] = len(out)
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func todosFromWire(in []acp.TodoItem) []Todo {
	if len(in) == 0 {
		return nil
	}
	out := make([]Todo, 0, len(in))
	for _, t := range in {
		out = append(out, Todo{
			ID:      sanitizeText(t.ID),
			Content: sanitizeText(t.Content),
			Status:  normalizeTodoStatus(t.Status),
		})
	}
	return out
}

func todosToWire(in []Todo) []acp.TodoItem {
	out := make([]acp.TodoItem, 0, len(in))
	for _, t := range in {
		out = append(out, acp.TodoItem{ID: t.ID, Content: t.Content, Status: t.Status})
	}
	return out
}

// normalizeTodoStatus accepts the documented lowercase values, cursor's
// TODO_STATUS_* enum names and the camelCase inProgress spelling.
func normalizeTodoStatus(s string) string {
	v := strings.ToLower(strings.TrimSpace(sanitizeText(s)))
	v = strings.TrimPrefix(v, "todo_status_")
	v = strings.ReplaceAll(v, "-", "_")
	switch v {
	case "in_progress", "inprogress":
		return "in_progress"
	case "completed", "complete", "done":
		return "completed"
	case "cancelled", "canceled":
		return "cancelled"
	default:
		return "pending"
	}
}

// parkTaskReceiptLocked stores a receipt whose tool_call has not arrived,
// dropping the oldest once the turn's cap is reached.
func (s *session) parkTaskReceiptLocked(id string, info TaskInfo) {
	if _, dup := s.taskReceipts[id]; !dup {
		s.taskReceiptOrder = append(s.taskReceiptOrder, id)
	}
	s.taskReceipts[id] = info
	for len(s.taskReceiptOrder) > taskReceiptCap {
		oldest := s.taskReceiptOrder[0]
		s.taskReceiptOrder = s.taskReceiptOrder[1:]
		delete(s.taskReceipts, oldest)
	}
}

func (s *session) dropTaskReceiptLocked(id string) {
	delete(s.taskReceipts, id)
	for i, x := range s.taskReceiptOrder {
		if x == id {
			s.taskReceiptOrder = append(s.taskReceiptOrder[:i], s.taskReceiptOrder[i+1:]...)
			return
		}
	}
}

func (s *session) clearTaskReceiptsLocked() {
	if len(s.taskReceiptOrder) == 0 {
		return
	}
	s.taskReceipts = make(map[string]TaskInfo)
	s.taskReceiptOrder = nil
}
