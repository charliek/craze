package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/charliek/craze/internal/agent"
)

// Stub is an in-process Session used by TUI chrome tests. It echoes each
// prompt as assistant text and spawns no agent.
type Stub struct {
	mu sync.Mutex
	// log is the live session's event log, the same code: emit publishes
	// into it and Events is its primary, so the goldens run on numbered
	// events exactly as a real session produces them.
	log *agent.EventLog
	// asks is the Stub's ask registry — the same component the live session
	// parks its blocking requests in, so a card a test emits is opened,
	// answered and ended by the code every golden runs on (plan 021 §3.6).
	asks   *agent.AskRegistry
	closed chan struct{}
	cancel chan struct{}
	// hang makes the next prompt a turn that stays open until cancelled; hung is
	// the barrier that turn closes once it is open (HangNext).
	hang bool
	hung chan struct{}
	// park is the live session's catalog wait (§3.3): a prompt held back
	// before any of the turn's bookkeeping, which a Cancel ends by handing it
	// agent.ErrPromptCancelled. parked is the barrier that prompt closes on
	// its way into the wait, so a test can be sure the Cancel it sends next
	// lands on a parked prompt and not ahead of one.
	park       bool
	parked     chan struct{}
	startDelay time.Duration
	n          int
	failMode   bool
	// failModel is what the next SetModel answers with instead of switching,
	// nil for none (FailNextSetModel, FailNextSetModelWith).
	failModel error
	// failConfigAt is the SetConfig call that fails, counted from the next
	// one, or -1 for none. The dialog's apply chain sends more than one, so a
	// test has to be able to fail the second and not the first. failConfig is
	// what it answers with, nil for the Stub's own refusal
	// (FailNextSetConfigWith).
	failConfigAt int
	failConfig   error
	configCalls  int
	snap         agent.Snapshot
	// modelCatalogs is the per-model catalog SetModelCatalogs installs: every
	// option each model advertises. nil — every Stub until a test installs one
	// — is today's Stub, whose one static catalog outlives a model change.
	modelCatalogs map[string][]agent.ConfigOption
	// moveOnRead, moveAfterSet and moveInSet are the model-change barriers
	// (MoveModelOnRead, MoveModelAfterNextSetModel,
	// MoveModelBeforeNextSetModelAnswers): another client's switch, or the
	// agent's, landing at an exact point in a settings chain. dropOnSet is the
	// option the next SetConfig of it takes and answers without
	// (DropOptionOnSet), and dropOnSetOf the other option the next SetConfig
	// of one answers without (DropOptionOnSetOf); installAs is the value
	// SetConfig installs for what it was asked (InstallConfigAs). All six are
	// set-up, read under mu.
	moveOnRead   *stubModelMove
	moveAfterSet string
	moveInSet    string
	dropOnSet    string
	dropOnSetOf  stubOptionDrop
	installAs    func(id, value string) string
	// hold is the armed HoldNextSet: the next SetModel or SetConfig parks on it
	// before it installs anything. setOnRead is the armed SetOptionOnRead. Both
	// are set-up too, taken under mu.
	hold      *stubHold
	setOnRead *stubOptionSet
	// token is the running turn's registry token, the no-turn token between
	// turns: what a card the test emits now is parked against, and therefore
	// what a cancel or that turn's end takes away.
	token agent.TurnToken
	// Clock stamps Event.At; tests inject one to drive lingers and elapsed
	// times without sleeping. It is also what the Stub answers agent.Clocked
	// with, so a component above the seam that stamps its own events reads this
	// clock and not the wall one (plan 021 §3.9).
	//
	// It is read unlocked, by emit and by Now, from whatever goroutine publishes
	// or asks the time — so it must be set before the Stub is used concurrently,
	// and never while a turn, a component above the seam or another goroutine is
	// running. The closure it holds must itself be safe to call from several
	// goroutines.
	Clock func() time.Time
	// NoPrimary reports that this Stub's log was built with
	// agent.EventLogOptions.NoPrimary — NewStubNoPrimary — so nothing is ever
	// put on Events() and no publisher can be held by a reader that is not
	// there. It is fixed at construction, because that is where the log is
	// built; assigning it afterwards changes nothing.
	NoPrimary bool

	// InstallOnStart makes Start publish one install delta carrying every
	// section of the snapshot — title, mode, model, config, commands, plugins
	// — exactly as the live session's installDeltaLocked does (live.go:798-808).
	// Off, an ordinary Stub's Start is byte-for-byte what it always was: a new
	// session emits nothing, and a load's replay bracket carries no install.
	// On, it mirrors where the live session enqueues it relative to a load's
	// replay bracket: enqueued (not flushed, live.go:723) before Start returns
	// for a new session, or after every replayed event but before
	// EventReplay{end} for a load (live.go:927), flushed first so the install
	// is committed ahead of that bracket's own emit (live.go's flushDelta
	// before its EventReplay{end}). Set before Start, like Replay.
	//
	// A new Stub takes it from stubInstallOnStartDefault: off in production
	// (the TUI's fallback session) and in every other package's tests, on for
	// every Stub internal/tui's own tests build (its TestMain, plan 027 §3.13),
	// so the fold those tests read has the facts a live session's Start
	// publishes. internal/fakehost's fake host sets it on itself, so its wire
	// fixtures carry the install every real client would see.
	InstallOnStart bool

	// PublishSlash makes the Stub a session that publishes the slash catalog
	// (plan 043 C2; stub_slash.go): agent.SlashCataloger says so — so a host
	// over it says capabilities.slashCatalog — its install delta carries the
	// catalog agent.SlashCatalogFor builds over its snapshot and the disk
	// skills SetSkills gave it, and SetCommands, SetPlugins and SetSkills
	// publish what the live session would: one delta per change, the slash
	// section restated beside commands or plugins, alone for a skills
	// change, and nothing for a change that changed nothing. Off — every
	// Stub, unless a test or the fake host opts in — the Stub publishes no
	// catalog and its deltas are byte-for-byte what they always were, so no
	// golden and no wire fixture from before it moves. Set before Start, with
	// InstallOnStart.
	PublishSlash bool

	// PublishEffortFacts makes the Stub a session that states every model's
	// effort facts (plan 047 D2): agent.EffortFactser says so — so a host
	// over it says capabilities.effortFacts — and the models SetModels and
	// StageModels give it carry whatever facts they are given. Off — every
	// Stub, unless a test or the fake host opts in, whatever provider it
	// names — it says no such thing, so no golden and no wire fixture from
	// before it moves. Set before Start.
	PublishEffortFacts bool

	// Replay is the transcript Start hands back before the session is up, as
	// a loaded session's replay does. Start emits agent.EventReplay{start},
	// then each of these with Replayed set, then agent.EventReplay{end} —
	// the same bracket the live session's session/load path emits, so a test
	// can drive replay rendering without an agent.
	Replay []agent.Event
	// titlePinned is /rename's pin, as on the live session: once set, a
	// title the agent produces no longer replaces the user's.
	titlePinned bool
	// seedOwed says SeedTitle named the Stub and its stream has not said so
	// (AnnounceSeed), as on the live session.
	seedOwed bool

	// inPrompt, doneEmitted and cancelling mirror the live session's turn
	// state, which is what Interject is decided from.
	// claimed is the live session's claim: Begin takes the prompt slot before
	// the prompt's own goroutine opens the turn, and a Cancel in between
	// withdraws the prompt instead of reaching the agent.
	inPrompt     bool
	claimed      bool
	doneEmitted  bool
	cancelling   bool
	foreign      bool
	interjectErr error
	// prompts is every prompt handed to Begin, in order, and a withdrawn one
	// stays recorded, as its row stays in the transcript. cancelsSent counts
	// the cancels the live session would have written to the agent: every
	// Cancel but one that a claimed, unopened prompt withdraws for.
	prompts []string
	// interjections is every text handed to Interject, in order; see
	// Interjections in stub_queue.go.
	interjections []string
	cancelsSent   int
	// models is what RefreshingStub's refresh reads and writes (plan 034
	// §3.4; stub_models.go): set-up and state, under mu.
	models stubModels
	// asides is what AsidingStub's side questions read and write (plan 040
	// §3.8; stub_aside.go): set-up and state, under mu.
	asides stubAsides
	// skills are the disk skills a PublishSlash Stub's catalog lists, as the
	// live session's last scan found them (SetSkills; stub_slash.go), under
	// mu.
	skills []agent.Skill
}

// stubCall is one answer the UI sent, or the cancelled outcome Cancel/Close
// produced for a request nobody answered. It is a projection of the registry's
// own terminal records (Calls), kept in this shape because it is what every
// card test reads.
type stubCall struct {
	Method    string // permission | question | plan
	ID        string
	Option    string
	Answers   map[string][]string
	Text      map[string]string
	Skip      bool
	Accept    bool
	Cancelled bool
}

// stubInstallOnStartDefault is InstallOnStart's value in a new Stub. Production
// leaves it false, and so does every package whose tests build a Stub but
// internal/tui (internal/engine's, internal/fakehost's, internal/control's…):
// their Stubs start exactly as they always have. internal/tui's TestMain sets
// it, so every Stub the package's tests build publishes the install at Start
// that the live session publishes (plan 027 §3.13, "The Stub publishes what
// the live session would"); a tui test that needs the old Start says so by
// setting the field false on its Stub. It is never a Config field or a
// constructor argument: no production caller can choose it.
var stubInstallOnStartDefault bool

// NewStub is the Stub every test and the TUI's own fallback session use.
func NewStub() *Stub { return newStub(false) }

// NewStubNoPrimary is NewStub with an event log that has no primary send
// (agent.EventLogOptions.NoPrimary): nothing is ever put on Events(), so a test
// can drive a session nobody reads without a publisher ever blocking. It is a
// constructor rather than a field on the Stub because the log is built here, and
// what a caller passes after construction would be read too late.
func NewStubNoPrimary() *Stub { return newStub(true) }

func newStub(noPrimary bool) *Stub {
	s := &Stub{
		failConfigAt:   -1,
		NoPrimary:      noPrimary,
		InstallOnStart: stubInstallOnStartDefault,
		log:            agent.NewEventLog(agent.EventLogOptions{NoPrimary: noPrimary}),
		closed:         make(chan struct{}),
		cancel:         make(chan struct{}, 1),
		snap: agent.Snapshot{
			// A session id, as a started live session has: the index writes
			// are guarded by one, so a stub without it could never exercise
			// them.
			SessionID:    "stub-session-1",
			CurrentModel: "grok",
			CurrentMode:  "agent",
			Models: []agent.ModelInfo{
				{ID: "grok", Name: "Grok"},
				{ID: "fast", Name: "Fast"},
			},
			// Modes with descriptions, as an ACP agent may advertise them, so the
			// note a mode change writes is exercised the way a live session
			// writes it.
			Modes: []agent.ModeInfo{
				{ID: "agent", Name: "Agent", Description: "Full agent capabilities with tool access"},
				{ID: "plan", Name: "Plan", Description: "Read-only mode for planning and designing before implementation"},
				{ID: "ask", Name: "Ask", Description: "Q&A mode - no edits or command execution"},
			},
			Commands: []agent.CommandInfo{
				{Name: "research", Description: "Agent-advertised command"},
			},
			Config: []agent.ConfigOption{
				{
					ID:       "effort",
					Name:     "Effort",
					Category: "thought_level",
					Type:     "select",
					Current:  "medium",
					SelectValues: []agent.SelectValue{
						{Value: "low", Name: "Low"},
						{Value: "medium", Name: "Medium"},
						{Value: "high", Name: "High"},
					},
				},
				{
					// A fast toggle in the model_config category, with the
					// string values false and true: off by default, so the
					// status row says nothing about it until it is switched on.
					ID:       "fast",
					Name:     "Fast",
					Category: "model_config",
					Type:     "select",
					Current:  "false",
					SelectValues: []agent.SelectValue{
						{Value: "false", Name: "Off"},
						{Value: "true", Name: "Fast"},
					},
				},
			},
		},
	}
	// Beside the log, stamped from the Stub's own clock, so an ask's record
	// carries the time a test injected and not the wall's.
	s.asks = agent.NewAskRegistry(s.log, s.now)
	return s
}

// HangNext makes the next prompt a turn that stays open until it is cancelled
// or the session closes.
//
// The channel it returns closes once that turn is OPEN. A cancel that lands
// between the claim and the opening withdraws the prompt instead — no turn, no
// event, agent.ErrPromptCancelled, as the live session has it — so a test that
// goes on to wait for the hung turn's own cancelled ending has to receive from
// it before it cancels, or it is waiting for an event a withdrawn prompt never
// publishes whenever the cancel wins that race. A test that cancels without
// caring which of the two it gets may ignore it.
func (s *Stub) HangNext() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Armed already: the same next prompt, so the same barrier. A second channel
	// would strand whoever holds the first.
	if !s.hang {
		s.hang = true
		s.hung = make(chan struct{})
	}
	return s.hung
}

// ParkNext makes the next prompt behave as one the live session holds back for
// the agent's first command catalog: it opens no turn, emits no event of any
// kind, and a Cancel while it is parked hands it agent.ErrPromptCancelled.
// HangNext cannot stand in for it — a hung prompt is a turn on the wire, and
// what a cancelled wait leaves the UI is an error and nothing else.
//
// The channel it returns closes as that prompt goes into the wait. A test that
// cancels without receiving from it is not testing a cancelled wait at all: the
// Cancel would find the prompt claimed and not yet parked, and the prompt would
// withdraw without parking, which passes whether or not Cancel can reach a
// prompt that is already parked.
func (s *Stub) ParkNext() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.park = true
	s.parked = make(chan struct{})
	return s.parked
}

// SetTools replaces Snapshot.Tools (copy-on-write). It is a fixture-only
// snapshot writer and publishes nothing (plan 027 §3.13): it replaces the
// whole list, which no event can say. A test that starts from a list sets it
// here; a test that moves one — a tool settling — sends what a live session
// sends, the tool's EventTool with its new status, beside the list that status
// leaves (applyInFlight does both).
func (s *Stub) SetTools(tools []agent.ToolEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Tools = cloneStubTools(tools)
}

// SetSubagents replaces Snapshot.Subagents (copy-on-write). Like SetTools it
// is a fixture-only snapshot writer and publishes nothing: a child's spawn or
// finish is an EventSubagent the test sends beside the roster it leaves, and a
// child leaves the roster only as the live session's does — past the finished
// rows the roster keeps (subview_test.go's evictFinishedChild).
func (s *Stub) SetSubagents(subs []agent.SubagentInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Subagents = cloneStubSubagents(subs)
}

// SetModels replaces Snapshot.Models, ranks and all (agent.ModelInfo.Recent,
// plan 031 §3.6), so a test outside this package — the fake host's fixtures,
// a remote client's — can advertise the catalog a native session does. Like
// SetTools it is a fixture-only snapshot writer and publishes nothing: it is
// the list the session starts with, which the info document reads off the
// snapshot. A list that changes while the session runs is staged and taken up
// by a refresh (StageModels, RefreshingStub; plan 034 §3.4), which publishes
// the catalog delta a native session's reload does.
func (s *Stub) SetModels(models []agent.ModelInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Models = agent.CloneModels(models)
}

// SetTodos replaces Snapshot.Todos. It publishes nothing (plan 027 §3.13):
// every test that sets a list sends the EventTodos carrying it afterwards
// (sendTodos), and a second event of its own would note the list twice.
func (s *Stub) SetTodos(todos []agent.Todo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Todos = append([]agent.Todo(nil), todos...)
	s.snap.TodosUpdatedAt = s.now()
}

// SetCommands replaces Snapshot.Commands and publishes the Commands delta that
// says so, as the live session's available_commands_update does (live.go's
// onUpdate: enqueued under the lock that changed the snapshot, then flushed).
// A delta is what a watching client folds; the snapshot is what today's
// mirror reads. The flush makes it a test-side call only (flushSetter): past
// the primary's buffer with nobody reading it, it blocks, and it must never
// be called from the primary's reader.
//
// A PublishSlash Stub publishes what the live session's update does instead
// (catalogDeltaLocked): the commands with the slash catalog restated beside
// them, and nothing at all for a list it already had.
func (s *Stub) SetCommands(cmds []agent.CommandInfo) {
	s.mu.Lock()
	before := s.snap.Commands
	s.snap.Commands = append([]agent.CommandInfo(nil), cmds...)
	st := &agent.StateDelta{Commands: &agent.CommandsState{Commands: append([]agent.CommandInfo(nil), cmds...)}}
	if st = s.catalogDeltaLocked(st, slices.Equal(before, s.snap.Commands)); st != nil {
		s.enqueueDeltaLocked("", st)
	}
	s.mu.Unlock()
	s.flushSetter()
}

// SetPlugins replaces Snapshot.Plugins with an already-resolved list, as the
// live session does at Start and again on every available_commands_update, and
// publishes the Plugins delta that says so, as SetCommands does — under the
// same test-side constraint (flushSetter). Tests build it through
// agent.ResolvePluginNames so the naming rule under test is the one the
// session applies.
//
// A PublishSlash Stub restates the slash catalog beside them, as SetCommands
// does.
func (s *Stub) SetPlugins(plugins []agent.PluginCommand) {
	s.mu.Lock()
	before := s.snap.Plugins
	s.snap.Plugins = append([]agent.PluginCommand(nil), plugins...)
	st := &agent.StateDelta{Plugins: &agent.PluginsState{Plugins: append([]agent.PluginCommand(nil), plugins...)}}
	if st = s.catalogDeltaLocked(st, slices.Equal(before, s.snap.Plugins)); st != nil {
		s.enqueueDeltaLocked("", st)
	}
	s.mu.Unlock()
	s.flushSetter()
}

// flushSetter is the live session's flushDelta after a catalog delta: the
// delta a setter enqueued is committed before the setter returns, so "set"
// means buffered as "emitted" does (Emit) and an event the test publishes next
// is numbered after it. It is bounded by the Stub's own close, like every
// other flush here.
//
// The flush waits for the primary's delivery (agent.EventLog.Flush), which is
// a constraint on the test that calls a setter — one no suite test reaches:
// on a Stub with a primary, a setter called while nobody reads that primary
// and its buffer (256 events) is full blocks until someone does, and one
// called from the primary's reader — a model's Update — would wait on itself.
// The setters are test set-up, called from a test's goroutine.
func (s *Stub) flushSetter() { _ = s.log.Flush(context.Background(), s.closed) }

// SetTitle is /rename, with the live session's semantics: it replaces
// Snapshot.Title, pins it against a later agent one, and says so in a Title
// delta with no Event.Text — so a rename still prints no title line. It waits
// on nothing (it is called from a UI's Update), and it is the one setter that
// can refuse for want of room in the log, because its check is atomic with its
// mutation.
func (s *Stub) SetTitle(cause, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.log.OutboxRoom() {
		return agent.ErrSetUnavailable
	}
	s.snap.Title = title
	s.titlePinned = true
	s.enqueueDeltaLocked(cause, &agent.StateDelta{Title: &title})
	return nil
}

// SeedTitle is a session created with a title (plan 043 D8; agent.Options'
// Title and TitlePinned on a new session): Snapshot.Title, pinned as SetTitle
// pins it, from before Start — so the first state and roster row an engine
// over it serves carry it — and owed to the stream, which says it when the
// engine announces it (AnnounceSeed), as the live session's does; an
// InstallOnStart Stub's install restates it. Set before the engine is built,
// like InstallOnStart: it publishes nothing itself. The fake host's
// Options.Title is its user (a hub-created host's --title).
func (s *Stub) SeedTitle(title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Title = title
	s.titlePinned = true
	s.seedOwed = title != ""
}

// KeepTitle is a later incarnation of a session SeedTitle named (review c6 4):
// the same title and pin, said by the Stub's install (InstallOnStart) as a
// load's install restates its row's title — and owed by no announce, since
// this is the session coming up again and not its creation. Test set-up, like
// SeedTitle: it publishes nothing.
func (s *Stub) KeepTitle(title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Title = title
	s.titlePinned = true
	s.seedOwed = false
}

// AnnounceSeed is the Stub's agent.SeedAnnouncer (branch review B9), the live
// session's exactly: the title SeedTitle gave it as one title-only delta,
// once, and nothing for a Stub SeedTitle never named — every Stub but a
// titled fake host's, so no golden moves.
func (s *Stub) AnnounceSeed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.seedOwed {
		return false
	}
	s.seedOwed = false
	title := s.snap.Title
	s.enqueueDeltaLocked("", &agent.StateDelta{Title: &title})
	return true
}

// AgentTitle is a session_info_update: the agent's own title, which a pin from
// SetTitle refuses. It is how a test reaches the live session's rule without
// an agent.
//
// Like SetTools, SetSubagents and SetTodos it publishes nothing: it is test
// set-up — how a test builds the session it wants before the model looks at it
// — and not a change a session made while a client was watching. The live
// session's own equivalent is the read loop's session_info_update, which does
// publish a delta (live.go's onUpdate); SetTitle, the seam method, publishes
// one, and so do the catalog setters, SetCommands and SetPlugins (plan 027
// §3.13).
func (s *Stub) AgentTitle(title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.titlePinned {
		return
	}
	s.snap.Title = title
}

// Emit publishes an event as the live session would, stamped with Clock.
//
// An event that opens a blocking request — a permission, or a question or plan
// that is not already auto-answered — is routed through the ask registry
// instead of published directly, exactly as the live session's handlers route
// one: the registry publishes the opening, and the ask can then be answered,
// cancelled or ended with its turn like any other (plan 021 §3.6). The test's
// own id is **adopted**, because some forty test sites choose their ids and
// read them back, and the flush before this returns keeps "emitted means
// buffered" true for a test that emits and then looks.
//
// It is called from test goroutines and from a turn's own continuation, never
// from the primary's reader, which is what makes the flush safe.
func (s *Stub) Emit(ev agent.Event) {
	req, ok := stubAskRequest(ev)
	if !ok {
		s.emit(ev)
		return
	}
	s.mu.Lock()
	token := s.token
	s.mu.Unlock()
	// A refused open — the turn ended or was cancelled, the session closed —
	// still writes its one self-contained ending, which is the answer to "what
	// became of this card"; there is nothing here to hand it to.
	if _, err := s.asks.Open(context.Background(), token, req); err != nil {
		return
	}
	// Bounded by the Stub's own close, like every other flush a session makes on
	// its own goroutines (agent.EventLog.Flush): a test that emits while another
	// goroutine closes the Stub gets the flush's semantics it had, and cannot be
	// left waiting for a barrier the close is on its way to freeing.
	_ = s.log.Flush(context.Background(), s.closed)
}

// stubAskRequest is the ask an event opens, and whether it opens one at all. An
// Auto question or plan is a request craze has already answered: it carries no
// card and opens nothing, exactly as the live session's automatic path does not
// park one.
func stubAskRequest(ev agent.Event) (agent.AskRequest, bool) {
	switch {
	case ev.Permission != nil:
		return agent.AskRequest{
			ID:   ev.Permission.ID,
			Kind: agent.AskPermission,
			Body: agent.AskBody{Permission: ev.Permission},
		}, true
	case ev.Question != nil && !ev.Question.Auto:
		return agent.AskRequest{
			ID:   ev.Question.ID,
			Kind: agent.AskQuestion,
			Body: agent.AskBody{Question: ev.Question},
		}, true
	case ev.Plan != nil && !ev.Plan.Auto:
		return agent.AskRequest{
			ID:   ev.Plan.ID,
			Kind: agent.AskPlan,
			Body: agent.AskBody{Plan: ev.Plan},
		}, true
	default:
		return agent.AskRequest{}, false
	}
}

func (s *Stub) FailNextSetMode() {
	s.mu.Lock()
	s.failMode = true
	s.mu.Unlock()
}

func (s *Stub) FailNextSetModel() { s.FailNextSetModelWith(errors.New("stub: set model failed")) }

// FailNextSetModelWith makes the next SetModel answer err, and change and
// publish nothing: the kind of failure is the test's to choose —
// agent.ErrBadCatalog, the live session's answer when the agent's reply to a
// model change could not be read, among them.
func (s *Stub) FailNextSetModelWith(err error) {
	s.mu.Lock()
	s.failModel = err
	s.mu.Unlock()
}

func (s *Stub) FailNextSetConfig() { s.FailNextSetConfigAfter(0) }

// FailNextSetConfigAfter makes the nth SetConfig from now fail, counting from
// zero.
func (s *Stub) FailNextSetConfigAfter(n int) {
	s.mu.Lock()
	s.failConfigAt = s.configCalls + n
	s.failConfig = nil
	s.mu.Unlock()
}

// FailNextSetConfigWith makes the next SetConfig answer err, and change and
// publish nothing, as FailNextSetModelWith does for SetModel —
// agent.ErrBadCatalog, an answer the session could not read, among them.
func (s *Stub) FailNextSetConfigWith(err error) {
	s.mu.Lock()
	s.failConfigAt = s.configCalls
	s.failConfig = err
	s.mu.Unlock()
}

// DelayStart makes Start take d, so tests can prove callers wait for it.
func (s *Stub) DelayStart(d time.Duration) {
	s.mu.Lock()
	s.startDelay = d
	s.mu.Unlock()
}

func (s *Stub) Start(context.Context) error {
	s.mu.Lock()
	d := s.startDelay
	install := s.InstallOnStart
	// nil Replay is "this is a new session"; a non-nil Replay is "this is a
	// load", empty or not. append flattens both to nil, so the distinction has
	// to be taken before it: the live session brackets a session/load whose
	// transcript turned out to be empty just the same, and a model built with
	// Config.Loading would otherwise sit in the restoring state forever.
	loaded := s.Replay != nil
	replay := append([]agent.Event(nil), s.Replay...)
	if !loaded && install {
		// live.go:723: enqueued under the same lock that finished the
		// snapshot, and NOT flushed — a new session's Start may not wait on
		// the primary's reader.
		s.enqueueDeltaLocked("", s.installStateLocked())
	}
	s.mu.Unlock()
	if d > 0 {
		time.Sleep(d)
	}
	if !loaded {
		return nil
	}
	// Bracketed exactly as the live session brackets a session/load: the end
	// phase goes out only once everything the replay carried has, so a
	// consumer that treats it as "the restored session is ready" is right.
	s.emit(agent.Event{Type: agent.EventReplay, Replay: &agent.ReplayInfo{Phase: agent.ReplayStart}})
	for _, ev := range replay {
		ev.Replayed = true
		s.emit(ev)
	}
	if install {
		// live.go:927: after every replayed event, before EventReplay{end} —
		// the load's install is unconditional and overrules whatever the
		// replay itself said.
		s.mu.Lock()
		s.enqueueDeltaLocked("", s.installStateLocked())
		s.mu.Unlock()
		// live.go's flushDelta, called for the same reason: EventReplay{end}
		// means "the restored snapshot is installed", so the delta that says
		// what was installed has to be committed ahead of it. Bounded by the
		// Stub's own close, like every other flush here.
		_ = s.log.Flush(context.Background(), s.closed)
	}
	s.emit(agent.Event{Type: agent.EventReplay, Replay: &agent.ReplayInfo{Phase: agent.ReplayEnd}})
	return nil
}

// installStateLocked is the StateDelta InstallOnStart publishes: every
// section of the current snapshot, mirroring live.go's installDeltaLocked
// (live.go:798-808). s.mu is held.
func (s *Stub) installStateLocked() *agent.StateDelta {
	title, mode, model := s.snap.Title, s.snap.CurrentMode, s.snap.CurrentModel
	return &agent.StateDelta{
		Title:    &title,
		Mode:     &mode,
		Model:    &model,
		Config:   &agent.ConfigState{Options: cloneStubConfig(s.snap.Config)},
		Commands: &agent.CommandsState{Commands: append([]agent.CommandInfo(nil), s.snap.Commands...)},
		Plugins:  &agent.PluginsState{Plugins: append([]agent.PluginCommand(nil), s.snap.Plugins...)},
		// A PublishSlash Stub's install restates its catalog, as every install
		// of the live session does (plan 043 P3); nil otherwise.
		Slash: s.installSlashLocked(),
	}
}

func (s *Stub) Events() <-chan agent.Event { return s.log.Primary() }

// Subscribe and Incarnation are the Stub's agent.EventSource: its log's.
func (s *Stub) Subscribe(o agent.SubscribeOptions) (*agent.Subscription, error) {
	return s.log.Subscribe(o)
}
func (s *Stub) Incarnation() string { return s.log.Incarnation() }

// EventLog is the Stub's agent.LogOwner (plan 021 §3.3): the log a component
// above the seam publishes into, the same one the Stub's own emit uses, so a
// test sees one sequence whoever produced an event.
func (s *Stub) EventLog() *agent.EventLog { return s.log }

// Now is the Stub's agent.Clocked (plan 021 §3.9): the injected Clock, falling
// back to time.Now exactly as emit does, so a component that stamps its own
// events stamps them from the clock the test set and the goldens stay put. Like
// emit it reads Clock unlocked, so Clock must be configured before the Stub is
// used concurrently (Clock).
func (s *Stub) Now() time.Time { return s.now() }

// Prompt is Begin and its continuation back to back, as on the live session.
func (s *Stub) Prompt(ctx context.Context, text string) (agent.Result, error) {
	return s.Begin(text)(ctx)
}

// Begin is the live session's claim, taken on the caller's goroutine. It
// clears the cancel mark and any cancellation token a Cancel left buffered:
// a cancel asked before the claim is not for this prompt. A Begin while the
// slot is claimed or a turn is open claims nothing and is refused.
func (s *Stub) Begin(text string) func(context.Context) (agent.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompts = append(s.prompts, text)
	if s.claimed || s.inPrompt {
		return func(context.Context) (agent.Result, error) { return agent.Result{}, agent.ErrPromptInFlight }
	}
	s.claimed = true
	s.cancelling = false
	select {
	case <-s.cancel:
	default:
	}
	return func(ctx context.Context) (agent.Result, error) { return s.run(ctx, text) }
}

// Prompts is every prompt handed to Begin, in order.
func (s *Stub) Prompts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.prompts...)
}

// CancelsSent is how many cancels would have reached the agent.
func (s *Stub) CancelsSent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelsSent
}

// InTurn reports that a claimed prompt has opened its turn — run's own
// bookkeeping, which happens on the driver's goroutine some moment after Begin
// returned the continuation.
//
// It is the barrier a test needs before it asks what a cancel did: a cancel
// that lands on a claim whose turn is not open yet withdraws the prompt and
// writes nothing to the agent, and one that lands a moment later writes
// (Cancel). Which of the two a test gets is otherwise a coin toss.
func (s *Stub) InTurn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inPrompt
}

// run is Begin's continuation. Like the live session's, it withdraws — no
// turn, no event, agent.ErrPromptCancelled — when it finds itself cancelled
// before its turn is open: it does not park, and the opening withdraws it.
func (s *Stub) run(ctx context.Context, text string) (agent.Result, error) {
	opened := false
	defer func() {
		s.mu.Lock()
		s.claimed = false
		s.cancelling = false
		if opened {
			s.inPrompt = false
			s.token = agent.TurnToken{}
		}
		// A refresh this turn held back is taken up at its end (plan 034
		// §3.4; RefreshingStub's pending), after its EventDone; a withdrawn
		// prompt's claim releases one too.
		s.adoptPendingModelsLocked()
		s.mu.Unlock()
	}()
	s.mu.Lock()
	// Cancelled since the claim: a prompt the live session would have held
	// for the catalog does not park once it is cancelled, and goes straight
	// on to the opening, which withdraws it.
	park, parked := s.park && !s.cancelling, s.parked
	s.park, s.parked = false, nil
	s.mu.Unlock()
	if park {
		// Before the bookkeeping, where the live session's wait also sits: no
		// turn is open, so the cancelled ending is the whole of what this
		// prompt leaves behind.
		if parked != nil {
			// The barrier goes down one statement short of the select, which
			// is as close as Go gets. The gap is not observable: s.cancel is
			// buffered, so a Cancel that lands in it is taken by this select
			// the moment it runs — and it is this prompt that takes it, which
			// is the whole of what the barrier promises.
			close(parked)
		}
		select {
		case <-s.cancel:
		case <-s.closed:
		case <-ctx.Done():
		}
		return agent.Result{}, agent.ErrPromptCancelled
	}
	// The registry's name for this turn, minted before the section that opens
	// it — the registry is never called with s.mu held — and ended on every
	// return path, the withdrawals included (endAskTurn is idempotent).
	token := s.beginAskTurn()
	defer s.asks.EndTurn(token)
	s.mu.Lock()
	// The hang belongs to the prompt it was armed for and is consumed by it
	// whatever becomes of that prompt, which is why it is taken here rather than
	// past the checks below: a cancel that reached the claim before this opening
	// withdraws the prompt, and a flag left armed would hang the *next* one
	// instead — a test that cancelled a hung turn and then sent again would hang
	// or not depending on which won, which is a coin toss and not a test (plan
	// 021 amendment X12). park is taken the same way, above.
	hang, hung := s.hang, s.hung
	s.hang, s.hung = false, nil
	if s.cancelling {
		// Cancelled since the claim, and the turn is not open: withdraw.
		s.mu.Unlock()
		return agent.Result{}, agent.ErrPromptCancelled
	}
	// One prompt at a time, as the live session has it: without the guard a
	// second prompt's deferred clear would report the first one's turn over
	// while it is still running, and the queue would drain into it.
	if s.inPrompt {
		s.mu.Unlock()
		return agent.Result{}, agent.ErrPromptInFlight
	}
	s.n++
	n := s.n
	s.inPrompt = true
	s.token = token
	opened = true
	s.doneEmitted = false
	s.mu.Unlock()

	if hang {
		if hung != nil {
			// The turn is open: from here a Cancel finds a turn to end, and this
			// prompt is the one that takes it (s.cancel is buffered).
			close(hung)
		}
		select {
		case <-s.cancel:
		case <-s.closed:
		case <-ctx.Done():
		}
		s.markDone()
		s.endAskTurn(token)
		s.emit(agent.Event{Type: agent.EventDone, StopReason: "cancelled"})
		return agent.Result{StopReason: "cancelled"}, nil
	}

	reply := "echo: " + text
	if n >= 2 {
		reply = "follow-up: " + text
	}
	s.emit(agent.Event{Type: agent.EventText, Text: reply})
	s.markDone()
	s.endAskTurn(token)
	s.emit(agent.Event{Type: agent.EventDone, StopReason: "end_turn"})
	return agent.Result{StopReason: "end_turn"}, nil
}

// markDone records that this turn's EventDone has gone out: inPrompt is still
// true until the deferred clear, so it alone cannot say a turn is still open.
func (s *Stub) markDone() {
	s.mu.Lock()
	s.doneEmitted = true
	s.mu.Unlock()
}

// beginAskTurn mints the registry token this turn's asks park against. It is
// called with s.mu released, before the section that opens the turn, and the
// Stub's own run and the scripted decorator both go through it.
func (s *Stub) beginAskTurn() agent.TurnToken { return s.asks.BeginTurn() }

// endAskTurn ends the turn for the registry and then waits for the outbox, so
// every ask that turn still held has ended — and every opening still in flight
// has been delivered — before the caller publishes the turn's terminal event
// (plan 021 §3.6). It is idempotent, and safe on a closing log, where the flush
// returns at once; the flush is bounded by the Stub's close as the live
// session's is bounded by its done.
//
// It takes the turn's token down with it, so a card emitted after the ending
// belongs to no turn of craze's own and is raised like any other between-turns
// request — which is what the live session does with one, since a request that
// reaches it then carries no turn membership (acp.Arrival).
func (s *Stub) endAskTurn(token agent.TurnToken) {
	s.mu.Lock()
	if s.token == token {
		s.token = agent.TurnToken{}
	}
	s.mu.Unlock()
	s.asks.EndTurn(token)
	_ = s.log.Flush(context.Background(), s.closed)
}

// Cancel mirrors the live session's CancelOutcome (plan 021 §3.7), fired and
// forgotten rather than waited on: the Stub's Cancel never blocks, so it can
// only ever report what is already known at the moment it is called. Wrote is
// exactly the condition that already drove cancelsSent — nothing claimed (a
// foreign turn or idle), or a turn genuinely open — and Withdrew its
// complement, a claim not yet open. Settled is true only when nothing is
// claimed or open: an open or about-to-withdraw turn is still going, by
// definition, the instant this returns.
func (s *Stub) Cancel(context.Context) (agent.CancelOutcome, error) {
	s.mu.Lock()
	s.cancelling = true
	// A prompt claimed and not yet open finds the mark and withdraws, or is
	// parked where the live session aborts its wait: either way nothing
	// reaches the agent for it. Every other cancel would.
	wrote := !s.claimed || s.inPrompt
	withdrew := s.claimed && !s.inPrompt
	settled := !s.claimed
	if wrote {
		s.cancelsSent++
	}
	token := s.token
	s.mu.Unlock()
	// Every open ask is answered cancelled and the running turn is marked, as
	// the live session's Cancel does: with s.mu released, because s.mu and the
	// registry's are never nested.
	s.asks.CancelTurn(token)
	select {
	case s.cancel <- struct{}{}:
	default:
	}
	return agent.CancelOutcome{Wrote: wrote, Withdrew: withdrew, Settled: settled}, nil
}

// Asks is the Stub's agent.AskSource (plan 021 §3.6): the registry a client
// above the seam lists and answers through engine.Control, the same one the
// live session has.
func (s *Stub) Asks() *agent.AskRegistry { return s.asks }

// Calls is every answer the stub has taken, in the order the asks were
// resolved: each of the registry's terminal records as the answer that produced
// it, plus the cancelled outcome a Cancel or a Close produced for a request
// nobody answered. It is rebuilt from the registry rather than kept beside it,
// so there is exactly one account of what became of a card.
func (s *Stub) Calls() []stubCall {
	resolved := s.asks.Resolved()
	out := make([]stubCall, 0, len(resolved))
	for _, rec := range resolved {
		out = append(out, stubCallOf(rec))
	}
	return out
}

// stubCallOf is one terminal record as a stubCall. Anything but an answer —
// cancelled, ended with its turn, closing, and the permission the policy could
// not answer — is Cancelled, which is what the agent was told in each case.
func stubCallOf(rec agent.AskRecord) stubCall {
	c := stubCall{ID: rec.ID, Method: string(rec.Kind)}
	if rec.Outcome != agent.AskAnswered {
		c.Cancelled = true
		return c
	}
	c.Option = rec.Answer.OptionID
	c.Answers = rec.Answer.Answers
	c.Text = rec.Answer.Text
	c.Skip = rec.Answer.Skip
	c.Accept = rec.Answer.Accept
	return c
}

// The three settings verbs, with the live session's shape (agent.Session): a
// refusal changes nothing and says nothing, and a change that took is mutated
// into the snapshot and its delta enqueued in one locked section, so state
// order is event order here as it is on a real session (plan 021 §3.8). The
// ticket is the delta's receipt: its Seq, once the log has committed it, is the
// change's revision.
//
// SetModel is the live session's model change (plan 025 design 2): a catalog
// that advertises the model option — the PRIMARY one, the first of category
// "model" (agent.ModelConfigOptionIn, X16) — is switched through it, as the
// live session's one-call path sets it with set_config_option; a catalog with
// none is switched as by session/set_model, as it always was. Either way it is
// one change in one section: the model moved, the model option moved with it,
// and one delta carrying the Model section and, whenever the catalog moved
// too, the Config section (installModelLocked, announceModelLocked). A
// refusal (FailNextSetModel) is the change refused on the path the session
// chose; nothing above the session tries another (applyModelStep).
func (s *Stub) SetModel(_ context.Context, cause, id string) (agent.SetOutcome, error) {
	s.parkIfHeld()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failModel; err != nil {
		s.failModel = nil
		return agent.SetOutcome{}, err
	}
	if to := s.moveInSet; to != "" {
		// The live session's order (live.go's SetModel): the reply installs
		// id, which publishes nothing of its own, the agent's push installs to
		// with its own delta, and only then does the setter's section read the
		// session to answer and announce — so both say to.
		s.moveInSet = ""
		s.installModelLocked(id)
		s.setModelLocked(stubAgentPush, to)
		return s.announceModelLocked(cause), nil
	}
	out := s.setModelLocked(cause, id)
	if to := s.moveAfterSet; to != "" {
		s.moveAfterSet = ""
		s.setModelLocked(stubOtherClient, to)
	}
	return out, nil
}

// setModelLocked is a model change that took: the model moved and its delta
// enqueued, in the caller's locked section.
func (s *Stub) setModelLocked(cause, id string) agent.SetOutcome {
	s.installModelLocked(id)
	return s.announceModelLocked(cause)
}

// installModelLocked moves the model, and under a per-model catalog installs
// the destination's: the live session's one-call switch (plan 025 design 2)
// answers with that catalog, so it arrives with the model. A model the table
// does not name advertises nothing. The model option, when the catalog that
// stands has one, then names the model — the switch was made on it, and a
// catalog the agent pushes with a move names its own model — while a second
// model-category option keeps its value, as the live session's install keeps
// it (internal/agent's withoutModelOptions).
func (s *Stub) installModelLocked(id string) {
	s.snap.CurrentModel = id
	if s.modelCatalogs != nil {
		s.snap.Config = cloneStubConfig(s.modelCatalogs[id])
	}
	if i := stubModelOptionIndex(s.snap.Config); i >= 0 {
		s.snap.Config[i].Current = id
	}
}

// stubModelOptionIndex is where cfg's model option is — the PRIMARY one, the
// first of category "model" (agent.ModelConfigOptionIn) — or -1 for none.
func stubModelOptionIndex(cfg []agent.ConfigOption) int {
	for i := range cfg {
		if agent.IsModelConfigOption(cfg[i]) {
			return i
		}
	}
	return -1
}

// announceModelLocked is the model change's one delta and its outcome, both
// read from the snapshot as this section finds it: the Model section, and the
// Config section with it whenever the catalog moved with the model — under a
// per-model catalog, or through the model option — as the live session's
// modelDeltaLocked builds them.
func (s *Stub) announceModelLocked(cause string) agent.SetOutcome {
	model := s.snap.CurrentModel
	st := &agent.StateDelta{Model: &model}
	if s.modelCatalogs != nil || stubModelOptionIndex(s.snap.Config) >= 0 {
		st.Config = &agent.ConfigState{Options: cloneStubConfig(s.snap.Config)}
	}
	return agent.SetOutcome{
		Value:  model,
		Ticket: s.enqueueDeltaLocked(cause, st),
	}
}

// stubOtherClient is the cause MoveModelOnRead and MoveModelAfterNextSetModel
// publish under: another client's command, as the revision tests spell one.
// stubAgentPush is MoveModelBeforeNextSetModelAnswers's: the agent's own
// update, which no command caused — the cause the live session's read loop
// publishes a push under.
const (
	stubOtherClient = "c-9/1"
	stubAgentPush   = ""
)

// stubModelMove is one armed MoveModelOnRead.
type stubModelMove struct{ on, to string }

// MoveModelOnRead is another client's model change landing at an exact point
// in a settings chain, with no clock involved (plan 025 X3, panel astra 4): the
// first Snapshot that finds the session on model on answers with it, and then,
// in the same locked section so nothing can read the session in between, the
// Stub switches to model to exactly as SetModel does — to's catalog installed
// under a per-model table, one delta — caused by another client. Whatever reads
// the session next sees to.
//
// Over the dialog's chain that is the read that re-resolves the option steps
// once the model step has landed: the steps are judged against the model the
// user picked, and the engine's ForModel check, which reads the session again
// before the provider is asked, finds the other one.
func (s *Stub) MoveModelOnRead(on, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moveOnRead = &stubModelMove{on: on, to: to}
}

// MoveModelAfterNextSetModel is the earlier point: the next SetModel that
// succeeds answers for its own model, and in the same section the Stub then
// switches to model to, caused by another client — so whatever reads the
// session after that answer already finds to. The agent moving its model on
// its own lands there too; the FIFO orders neither.
func (s *Stub) MoveModelAfterNextSetModel(to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moveAfterSet = to
}

// MoveModelBeforeNextSetModelAnswers is the point inside the setter itself
// (plan 025 X13, astra r4 item 1): the next SetModel that succeeds installs its
// own model, as the live session's reply does, and then the agent's push moves
// the session to model to BEFORE the setter's section reads the session to
// answer — so the outcome, and the delta that announces it, say to, not the
// model that was asked for. MoveModelAfterNextSetModel moves after that
// capture, so its outcome still names the model asked for; this one is the
// schedule where the outcome itself is the other model's.
func (s *Stub) MoveModelBeforeNextSetModelAnswers(to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moveInSet = to
}

// stubOptionSet is one armed SetOptionOnRead.
type stubOptionSet struct{ id, value string }

// SetOptionOnRead is MoveModelOnRead for an option: the next Snapshot answers,
// and then, in the same locked section, another client sets option id to value
// on the current model — its delta enqueued, the model's table entry kept in
// step, as SetConfig keeps it. Over a dialog chain armed after Enter, that
// read is the chain's own, just before its step is sent: the step was judged
// on a value the session no longer holds when the step reaches it (astra r6).
func (s *Stub) SetOptionOnRead(id, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setOnRead = &stubOptionSet{id: id, value: value}
}

// setOptionLocked is an option change that took, another client's: the value
// installed and its delta enqueued in the caller's locked section.
func (s *Stub) setOptionLocked(cause, id, value string) {
	for i := range s.snap.Config {
		if s.snap.Config[i].ID == id {
			s.snap.Config[i].Current = value
			break
		}
	}
	if s.modelCatalogs != nil {
		s.modelCatalogs[s.snap.CurrentModel] = cloneStubConfig(s.snap.Config)
	}
	s.enqueueDeltaLocked(cause, &agent.StateDelta{Config: &agent.ConfigState{Options: cloneStubConfig(s.snap.Config)}})
}

// stubHold is one armed HoldNextSet or HoldNextAside.
type stubHold struct {
	held    chan struct{}
	release chan struct{}
}

// armHold arms a fresh hold in *slot, a field under mu: held closes once its
// call is parked, and release, which may be called more than once, frees it.
func (s *Stub) armHold(slot **stubHold) (held <-chan struct{}, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &stubHold{held: make(chan struct{}), release: make(chan struct{})}
	*slot = h
	var once sync.Once
	return h.held, func() { once.Do(func() { close(h.release) }) }
}

// HoldNextSet is a change still waiting for the agent's answer, held open for
// as long as a test needs (astra r6): the next SetModel or SetConfig parks
// before its section runs at all — on the engine's worker, the request
// claimed — so nothing it would install has been, and the session reads as it
// did before the change until release is called. held closes once the setter
// is parked, which is the moment a test runs its second command. Nothing is
// held under mu while it waits, so a Snapshot — the second command's read —
// answers with the session as it stands; closing the Stub frees it too, so a
// test that fails before its release cannot hang the engine's Close. release
// may be called more than once.
func (s *Stub) HoldNextSet() (held <-chan struct{}, release func()) { return s.armHold(&s.hold) }

// parkIfHeld is where an armed HoldNextSet parks its setter, and disarms it.
func (s *Stub) parkIfHeld() {
	s.mu.Lock()
	h := s.hold
	s.hold = nil
	s.mu.Unlock()
	if h == nil {
		return
	}
	close(h.held)
	select {
	case <-h.release:
	case <-s.closed:
	}
}

// DropOptionOnSet makes the next SetConfig of option id the live session's
// ErrOptionGone (plan 025 design 1): the agent takes the change, and the
// catalog its answer carries — installed, and announced in the call's delta —
// no longer lists the option, so there is no value to confirm.
func (s *Stub) DropOptionOnSet(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropOnSet = id
}

// stubOptionDrop is one armed DropOptionOnSetOf.
type stubOptionDrop struct{ on, drop string }

// DropOptionOnSetOf makes the next SetConfig of option on take, and answer
// with a catalog that no longer lists option drop (plan 025 X13, astra r4
// item 2): the change is confirmed as usual, and the catalog the answer
// carries — installed, and announced in the call's delta — has lost another
// option, so a later step for that one is judged against a catalog without it.
func (s *Stub) DropOptionOnSetOf(on, drop string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropOnSetOf = stubOptionDrop{on: on, drop: drop}
}

// InstallConfigAs makes SetConfig install f(id, value) where it was asked for
// value — an agent that resolves what it is sent, whose answer, and so
// SetOutcome.Value, holds the value it installed and not the request (plan 025
// design 1, panel astra 5). nil installs what was asked, as always.
func (s *Stub) InstallConfigAs(f func(id, value string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installAs = f
}

func (s *Stub) SetMode(_ context.Context, cause, id string) (agent.SetOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := s.failMode
	s.failMode = false
	if fail {
		return agent.SetOutcome{}, fmt.Errorf("stub: set mode failed")
	}
	s.snap.CurrentMode = id
	// Event.Mode stays empty, as on the live session: it is an agent-initiated
	// update's field, and a client retires a plan offer on it.
	return agent.SetOutcome{
		Value:  s.snap.CurrentMode,
		Ticket: s.enqueueDeltaLocked(cause, &agent.StateDelta{Mode: &id}),
	}, nil
}

// SetConfig is the live session's, including its model rule: setting the model
// option — the PRIMARY one, the first of category "model" in the catalog as the
// call finds it (agent.ModelConfigOptionIn, plan 025 X16) — moves CurrentModel
// too and says both sections in the one delta, so a model set as a config
// option reaches the model section's revision and the status row exactly as a
// session/set_model would (plan 021 §3.8, r23 finding 3). Any other option of
// category "model" is an ordinary option, as on the live session: a second
// selector, whose write moves nothing but itself (astra r5 item 1, r7 item 2).
// A test builds such options with ModelConfigOption below; the Stub's own
// default config has none, though the live claude, antigravity and unified
// grok catalogs each have one.
//
// forModel is the live session's binding too (agent.Session): a change chosen
// for another model than the one the Stub is on is agent.ErrStaleModel, and
// nothing — the failure counter included — is touched, because nothing was
// asked of the "agent".
func (s *Stub) SetConfig(_ context.Context, cause, id, value, forModel string) (agent.SetOutcome, error) {
	s.parkIfHeld()
	s.mu.Lock()
	defer s.mu.Unlock()
	if forModel != "" && s.snap.CurrentModel != forModel {
		return agent.SetOutcome{}, agent.ErrStaleModel
	}
	n := s.configCalls
	s.configCalls++
	if s.failConfigAt == n {
		s.failConfigAt = -1
		err := s.failConfig
		s.failConfig = nil
		if err == nil {
			err = fmt.Errorf("stub: set config failed")
		}
		return agent.SetOutcome{}, err
	}
	if id != "" && id == s.dropOnSet {
		s.dropOnSet = ""
		return s.dropOptionLocked(cause, id), agent.ErrOptionGone
	}
	if s.installAs != nil {
		value = s.installAs(id, value)
	}
	primary := stubModelOptionIndex(s.snap.Config)
	model := id != "" && primary >= 0 && s.snap.Config[primary].ID == id
	for i := range s.snap.Config {
		if s.snap.Config[i].ID == id {
			s.snap.Config[i].Current = value
			break
		}
	}
	if d := s.dropOnSetOf; id != "" && id == d.on {
		s.dropOnSetOf = stubOptionDrop{}
		s.snap.Config = withoutStubOption(s.snap.Config, d.drop)
	}
	st := &agent.StateDelta{Config: &agent.ConfigState{Options: cloneStubConfig(s.snap.Config)}}
	if model {
		s.snap.CurrentModel = value
		st.Model = &value
	} else if s.modelCatalogs != nil {
		// The value is the current model's to keep, so a switch away and back
		// finds it, as an agent with a per-model catalog keeps each model's
		// settings. A model option's write is today's rule, table or not: a
		// test switches with SetModel.
		s.modelCatalogs[s.snap.CurrentModel] = cloneStubConfig(s.snap.Config)
	}
	return agent.SetOutcome{Value: value, Ticket: s.enqueueDeltaLocked(cause, st)}, nil
}

// dropOptionLocked is DropOptionOnSet's answer: the option gone from the
// current model's catalog, and from its table entry when there is one, and the
// catalog the agent answered with announced — the change took, so its delta is
// published and its ticket returned beside ErrOptionGone, as the live
// session's are.
func (s *Stub) dropOptionLocked(cause, id string) agent.SetOutcome {
	kept := withoutStubOption(s.snap.Config, id)
	s.snap.Config = kept
	if s.modelCatalogs != nil {
		s.modelCatalogs[s.snap.CurrentModel] = cloneStubConfig(kept)
	}
	st := &agent.StateDelta{Config: &agent.ConfigState{Options: cloneStubConfig(kept)}}
	return agent.SetOutcome{Ticket: s.enqueueDeltaLocked(cause, st)}
}

// withoutStubOption is cfg without option id, on a fresh slice.
func withoutStubOption(cfg []agent.ConfigOption, id string) []agent.ConfigOption {
	kept := make([]agent.ConfigOption, 0, len(cfg))
	for _, opt := range cfg {
		if opt.ID != id {
			kept = append(kept, opt)
		}
	}
	return kept
}

// SetModelCatalogs gives this Stub a per-model catalog (plan 025), as the
// unified grok build has one: table[m] is every option model m advertises, and
// from here the Stub's catalog is always the current model's —
// table[CurrentModel] now, and on SetModel the destination's, installed with
// the model in one delta. With no table SetModel moves the model alone and the
// static catalog stays, which is what every `model-dialog-*` golden is drawn
// from.
//
// It is set-up, so it publishes nothing, like every other Set* helper here.
func (s *Stub) SetModelCatalogs(table map[string][]agent.ConfigOption) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modelCatalogs = make(map[string][]agent.ConfigOption, len(table))
	for m, cfg := range table {
		s.modelCatalogs[m] = cloneStubConfig(cfg)
	}
	s.snap.Config = cloneStubConfig(s.modelCatalogs[s.snap.CurrentModel])
}

// stubFourSelectCatalog is a catalog with four selects for the model dialog —
// effort, fast, context and thinking — in the shapes of a per-model
// claude-opus-5 catalog captured live 2026-09-21 from an agent craze no longer
// ships (not the claude provider's own, which has neither context nor
// thinking): its ids, names, categories and values, on the capture's defaults
// (its currentValues are the account's persisted choices, so context starts on
// the smaller window and effort on high). The order is not the capture's (it
// answers thinking, context, effort, fast): effort and fast come first, where
// the static catalog has them, so a four-tab frame is today's two tabs with two
// more after them. `thinking` shares effort's category and `context` shares
// fast's; only the ids and names tell them apart.
func stubFourSelectCatalog() []agent.ConfigOption {
	offOn := func(on string) []agent.SelectValue {
		return []agent.SelectValue{{Value: "false", Name: "Off"}, {Value: "true", Name: on}}
	}
	return []agent.ConfigOption{
		{
			ID: "effort", Name: "Effort", Category: "thought_level", Type: "select", Current: "high",
			SelectValues: []agent.SelectValue{
				{Value: "low", Name: "Low"},
				{Value: "medium", Name: "Medium"},
				{Value: "high", Name: "High"},
				{Value: "xhigh", Name: "Extra High"},
				{Value: "max", Name: "Max"},
			},
		},
		{ID: "fast", Name: "Fast", Category: "model_config", Type: "select", Current: "false", SelectValues: offOn("Fast")},
		{
			ID: "context", Name: "Context", Category: "model_config", Type: "select", Current: "300k",
			SelectValues: []agent.SelectValue{{Value: "300k", Name: "300K"}, {Value: "1m", Name: "1M"}},
		},
		{ID: "thinking", Name: "Thinking", Category: "thought_level", Type: "select", Current: "true", SelectValues: offOn("On")},
	}
}

// ModelConfigOption gives this Stub the config-backed model the live claude,
// antigravity and unified grok catalogs have: an option of category "model"
// whose values are the models it already advertises, currently on
// CurrentModel. The first such option is the model's
// — SetModel switches through it, and SetConfig of it is a model change — and
// a second one a test adds is a selector of its own. It is set-up, so it
// publishes nothing — like every other Set* helper here, it is how a test
// builds the session it wants **before the model looks at it**, and not a
// change made while a client was watching.
func (s *Stub) ModelConfigOption(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := make([]agent.SelectValue, 0, len(s.snap.Models))
	for _, m := range s.snap.Models {
		values = append(values, agent.SelectValue{Value: m.ID, Name: m.Name})
	}
	s.snap.Config = append(cloneStubConfig(s.snap.Config), agent.ConfigOption{
		ID:           id,
		Name:         "Model",
		Category:     "model",
		Type:         "select",
		Current:      s.snap.CurrentModel,
		SelectValues: values,
	})
}

// enqueueDeltaLocked is the live session's own helper (live.go): one EventMeta
// carrying st, stamped from the Stub's injected clock, enqueued under mu in the
// section that changed the snapshot. mu is held, and the outbox's mutex is a
// leaf, so nothing blocks here.
func (s *Stub) enqueueDeltaLocked(cause string, st *agent.StateDelta) *agent.Ticket {
	return s.log.EnqueueTicket(agent.Event{
		Type: agent.EventMeta, State: st, Cause: cause, At: s.now(),
	})
}

func (s *Stub) SetProvider(p agent.Provider) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Provider = p.Info()
	// As the live session's registry is: a question cancel is claude's.
	s.asks.AllowQuestionCancel(p.Info().QuestionDismissCancels())
}

func (s *Stub) Snapshot() agent.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.snap
	out.Models = agent.CloneModels(s.snap.Models)
	out.Modes = append([]agent.ModeInfo(nil), s.snap.Modes...)
	out.Commands = append([]agent.CommandInfo(nil), s.snap.Commands...)
	out.Plugins = append([]agent.PluginCommand(nil), s.snap.Plugins...)
	out.Slash = slices.Clone(s.snap.Slash)
	out.Config = cloneStubConfig(s.snap.Config)
	out.Todos = append([]agent.Todo(nil), s.snap.Todos...)
	out.Tools = cloneStubTools(s.snap.Tools)
	out.Subagents = cloneStubSubagents(s.snap.Subagents)
	out.ForeignTurn = s.foreign
	if mv := s.moveOnRead; mv != nil && s.snap.CurrentModel == mv.on {
		// The barrier: this read has its answer, and the model moves before
		// anything else can take the lock (MoveModelOnRead).
		s.moveOnRead = nil
		s.setModelLocked(stubOtherClient, mv.to)
	}
	if o := s.setOnRead; o != nil {
		// The same barrier for an option (SetOptionOnRead).
		s.setOnRead = nil
		s.setOptionLocked(stubOtherClient, o.id, o.value)
	}
	return out
}

// ForeignTurn is the Session leaf accessor (plan 021 §3.3): s.foreign under
// s.mu alone, the same field Snapshot reports.
func (s *Stub) ForeignTurn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.foreign
}

func cloneStubSubagents(in []agent.SubagentInfo) []agent.SubagentInfo {
	if in == nil {
		return nil
	}
	out := make([]agent.SubagentInfo, len(in))
	for i, s := range in {
		out[i] = s
		if s.ToolsUsed != nil {
			out[i].ToolsUsed = append([]string(nil), s.ToolsUsed...)
		}
	}
	return out
}

func cloneStubConfig(in []agent.ConfigOption) []agent.ConfigOption {
	if in == nil {
		return nil
	}
	out := make([]agent.ConfigOption, len(in))
	for i, c := range in {
		out[i] = c
		if c.SelectValues != nil {
			out[i].SelectValues = append([]agent.SelectValue(nil), c.SelectValues...)
		}
	}
	return out
}

func cloneStubTools(in []agent.ToolEvent) []agent.ToolEvent {
	if in == nil {
		return nil
	}
	out := make([]agent.ToolEvent, len(in))
	for i, t := range in {
		out[i] = t
		if t.Locations != nil {
			out[i].Locations = append([]string(nil), t.Locations...)
		}
	}
	return out
}

// Close answers what is still open, closes the signal every emit and wait
// selects on, and then closes the event log, as the live session's Close
// does: the log last, and with mu released, because its boundary is never
// taken under mu. It is idempotent; the log's Close is too.
func (s *Stub) Close() error {
	// Every parked ask ends as closing, before the log's own close, so those
	// endings are in the record (plan 021 §3.3's close phases).
	s.asks.Close()
	s.mu.Lock()
	select {
	case <-s.closed:
	default:
		close(s.closed)
	}
	s.mu.Unlock()
	s.log.Close(context.Background())
	return nil
}

// now reads Clock through an indirection so tests can inject one.
func (s *Stub) now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now()
}

// emit publishes ev through the log, as the live session's emit does: on
// this goroutine, so an emit that returned has its event in Events()'s
// buffer, and never with mu held.
func (s *Stub) emit(ev agent.Event) {
	if ev.At.IsZero() {
		ev.At = s.now()
	}
	select {
	case <-s.closed:
		s.log.Abandoned()
		return
	default:
	}
	s.log.Publish(context.Background(), s.closed, ev)
}

var (
	_ agent.Session     = (*Stub)(nil)
	_ agent.EventSource = (*Stub)(nil)
	_ agent.LogOwner    = (*Stub)(nil)
	_ agent.Clocked     = (*Stub)(nil)
	_ agent.AskSource   = (*Stub)(nil)
)
