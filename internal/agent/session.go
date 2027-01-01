package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/charliek/craze/internal/acp"
	"github.com/charliek/craze/internal/agentproc"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/harness"
)

// HomeDir is the home directory craze reads the user-level skills and the
// plugin caches out of. HOME wins over the account database so a test (and the
// frame runner) can isolate them with one variable. CRAZE_HOME never moves
// them: it relocates only craze's own directory (internal/paths).
func HomeDir() string {
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		return home
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(home)
}

var ErrPromptInFlight = acp.ErrPromptInFlight

// ErrUnsupported is a feature this provider does not have; nothing was
// written to the wire.
var ErrUnsupported = acp.ErrUnsupported

// ErrNoSuchSubagent is SubagentCanceller's refusal: the session has no
// sub-agent by that id whose turn is still running — the id never existed, or
// the child has already finished (plan 026 §3.10). Nothing was changed. After a
// stop the caller itself sent, it means the child's own end won the race: its
// finished roster row says how it ended, and there is nothing to report.
var ErrNoSuchSubagent = errors.New("agent: no such sub-agent")

// ErrForeignTurn refuses a prompt while the agent runs a turn of its own.
var ErrForeignTurn = acp.ErrForeignTurn

// ErrForeignTurnRequeue is ErrForeignTurn from a session whose refused text
// is to wait in the queue whatever its source (review C4b item 3): claude's,
// whose turns of its own open without warning — between the engine's look and
// the prompt's gate — so a message typed straight into an idle session must
// not be lost to one. The engine puts text the client held itself at the head
// of the queue, as it puts back a refused row. It is ErrForeignTurn to
// errors.Is.
var ErrForeignTurnRequeue = fmt.Errorf("%w; the message waits for it in the queue", ErrForeignTurn)

// ErrAgentExited is session.Close's answer when the agent's own exit had
// been reaped before craze's first Close on it sampled the child's wait
// channel — not that Close failed. Match it with errors.Is; internal/tui
// imports this package rather than internal/acp directly, which make lint
// forbids (Makefile's acp-import rule).
var ErrAgentExited = agentproc.ErrAgentExited

// ErrBadCatalog answers a settings change whose reply could not be read: its
// configOptions is not a list, or holds a member that is not an option (plan
// 025 design 1, "malformed is an error"). Nothing of the reply was installed,
// so the snapshot is exactly as it was before the call — but the call RAN: the
// agent has answered, and may well have made the change. It is not a refusal,
// and a client must not treat it as one: no fallback write for a model change
// (a second write craze did not mean), and no "the model is still X" — only
// that craze could not read what the agent now holds. It is acp.ErrBadCatalog,
// re-exported so internal/tui can match it without importing internal/acp
// (Makefile's acp-import rule), exactly as ErrAgentExited is.
var ErrBadCatalog = acp.ErrBadCatalog

// ErrPromptCancelled is a prompt Cancel stopped before its turn opened: claimed
// by Begin, and cancelled before its continuation opened the turn. No turn was
// opened and nothing reached the wire. Like the two refusals above it has no
// ending of its own — no EventDone, no EventError — so a consumer that draws a
// turn has to settle it on this.
var ErrPromptCancelled = errors.New("agent: prompt cancelled before it was sent")

// ErrSetUnavailable refuses a settings change before it mutates anything
// because the event log's outbox has no room for the delta it would publish —
// the rejectable-admission rule of plan 021 §3.3, which the engine spells
// engine.ErrUnavailable and maps to the code "unavailable". internal/agent
// cannot see that sentinel (the engine imports this package, never the
// reverse), so this is its own, beside ErrAskUnavailable, and engine.Code
// answers "unavailable" for it.
//
// Only SetTitle returns it. The verbs that ask a provider are refused for room
// by their caller, before the provider is asked at all: after the agent has
// taken a change, refusing it here would say something untrue.
var ErrSetUnavailable = errors.New("agent: the event log is backed up")

// ErrOptionGone answers a SetConfig the agent TOOK whose answer no longer has
// the option it set: the reply carried the agent's catalog, and that catalog
// — the one now installed — lists no option by that id (plan 025 design 1).
// Grok's options are per model, so a change of model between the choice and
// the call is the ordinary way to get here.
//
// It is not a refusal, and nothing is undone: what the reply installed is
// installed, and its delta is enqueued like any other setter's, so
// SetOutcome.Ticket is set beside the error. Only the value this caller asked
// about is not there to confirm.
var ErrOptionGone = errors.New("agent: the agent's catalog no longer has that option")

// ErrStaleModel refuses a SetConfig bound to a model (its forModel) when the
// session is on another one by the time the call is about to be made: the
// option was chosen from that model's catalog, and is not a choice anyone made
// for this one (plan 025 design 3). Nothing was sent. The engine's settings
// worker refuses the same thing before it claims a Set, and answers with this
// very value (engine.ErrStaleModel), so a client matches one error whichever
// of the two checks caught it.
var ErrStaleModel = errors.New("agent: the model that option was chosen for is no longer the session's")

type EventType string

const (
	EventText       EventType = "text"
	EventThought    EventType = "thought"
	EventTool       EventType = "tool"
	EventTodos      EventType = "todos"
	EventPermission EventType = "permission"
	EventQuestion   EventType = "question"
	EventPlan       EventType = "plan"
	EventDone       EventType = "done"
	EventError      EventType = "error"
	EventMeta       EventType = "meta"
	EventUser       EventType = "user"
	EventSubagent   EventType = "subagent"
	// EventQueue is one change to craze's own message queue.
	EventQueue EventType = "queue"
	// EventCommand is one plugin command or skill craze expanded into the
	// prompt it is about to send. It is emitted before the request reaches the
	// wire, so it always precedes the turn's first agent event, and never at
	// all for a prompt the client refused.
	EventCommand EventType = "command"
	// EventForeignTurn brackets a turn the agent started without a craze
	// prompt — grok's interject fallback. Nothing drains while one runs.
	EventForeignTurn EventType = "foreign_turn"
	// EventReplay brackets a session/load replay: Phase start before the
	// first replayed event, Phase end once the restored snapshot is
	// installed. Every event between the two carries Event.Replayed; the
	// brackets themselves do not.
	EventReplay EventType = "replay"
	// EventTurn is one end of a turn the engine drove (plan 021 §3.4): started
	// is "prompt accepted, with its text", and ended is the turn's one ordered
	// ending, including the endings the wire never reports — a prompt
	// withdrawn before it was sent, and a prompt the session refused. No
	// session emits it: the engine, above this seam, is its one author.
	EventTurn EventType = "turn"
	// EventAsk is one ask's ending (plan 021 §3.6): a permission, question or
	// plan answered, cancelled, ended with its turn, closed, or decided by
	// craze's own approval policy. The openings keep the three kinds they
	// always had (EventPermission, EventQuestion, EventPlan); this is the
	// ending every one of them now gets, from the ask registry
	// (AskRegistry, asks.go), which is its one author.
	EventAsk EventType = "ask"
	// EventCompaction is one end of a compaction of a session's context (plan
	// 028 §3.13): the native harness summarizing the conversation so far to
	// free context — on its own at the threshold, on request (/compact), or
	// after a request the model's window refused. Event.Compaction carries
	// it, and Event.Agent names the sub-agent whose context it was, "" for
	// the session's own. Every started is followed by its ended; a load's
	// replay has only the ended of each stored compaction. Of the ACP
	// providers only claude emits it (plan 052 § B2), from its
	// compaction_update: reason auto, and no sizes.
	EventCompaction EventType = "compaction"
	// EventStepRetry says a step's model request failed and will be sent again
	// from the same input (StepRetryInfo): what its failed attempt streamed is
	// not part of the answer, and no tool of it ran. Event.Agent names the
	// sub-agent whose step it was, "" for the session's own. No ACP provider
	// emits it.
	EventStepRetry EventType = "step_retry"
	// EventNotice is a notice the agent sent the user (plan 052 § B2):
	// Event.Notice carries it — a severity, a title and a description — and a
	// client draws it as a note. claude sends Claude Code's (a hook's message,
	// a background task stopped, a model fallback), codex a few of its own, and
	// a native session one for a turned-off skill that was typed.
	EventNotice EventType = "notice"
)

// NoticeInfo is Event.Notice: one of the agent's notices. Severity is the
// agent's word for it ("info", "warning", "error"), an open string; Title its
// headline and Description the rest, either possibly empty but not both.
type NoticeInfo struct {
	Severity    string
	Title       string
	Description string
}

// A native step's retry budget, `provider_retries`: the harness's own.
const (
	DefaultProviderRetries = harness.DefaultProviderRetries
	MaxProviderRetries     = harness.MaxProviderRetries
)

// StepRetryInfo is Event.StepRetry: one retry of one step. Turn and Step are the
// native harness's numbers for them, as a tool call's id spells them; Attempt
// counts this step's retries, from 1, and Total the turn's, over all its steps.
// Reason is the failure, on one line, and DelayMs the wait before the next
// attempt.
//
// From is the Seq the failed attempt's events start at: of the events its
// Agent's stream carries, every text, thought and tool since From is retracted,
// and a consumer that holds them drops them. Discarded says there was something
// to retract; a request that failed before its first output has nothing, and
// its retry changes nothing but the count.
type StepRetryInfo struct {
	Turn      int
	Step      int
	Attempt   int
	Total     int
	Reason    string
	DelayMs   int64
	From      uint64
	Discarded bool
}

// CompactionInfo is Event.Compaction: one end of one compaction (plan 028
// §3.13). Phase is CompactionStarted or CompactionEnded. Reason is
// CompactionAuto, CompactionManual or CompactionOverflow — an open string,
// so a reason a later craze adds is still a compaction to a client that does
// not know it. An ended one carries TokensBefore, the context's estimated
// size before it, and either TokensAfter, its estimated size after, or Err,
// why no summary was written: one line, redacted.
type CompactionInfo struct {
	Phase        string
	Reason       string
	TokensBefore int64
	TokensAfter  int64
	Err          string
}

// A CompactionInfo's phases and reasons.
const (
	CompactionStarted  = "started"
	CompactionEnded    = "ended"
	CompactionAuto     = "auto"
	CompactionManual   = "manual"
	CompactionOverflow = "overflow"
)

// ReplayInfo is one end of the session/load replay bracket.
type ReplayInfo struct{ Phase string }

// The two phases of a replay. Which phase an event fell between is what marks
// it replayed: a replay need carry no _meta at all (plan 013 §2.1), so a
// wire tag cannot be the answer for every provider.
const (
	ReplayStart = "start"
	ReplayEnd   = "end"
)

// TurnInfo is Event.Turn: one phase of one engine-driven turn (plan 021
// §3.4). A turn's id is "turn-N" and is scoped to the log's incarnation, as
// sequence numbers are: the counter restarts with the process. Phase started
// carries what admitted the turn; phase ended carries how it finished,
// synthetic or not, and what the settlement decided to run next.
type TurnInfo struct {
	// ID is this turn's id, "turn-N".
	ID string
	// Phase is TurnStarted or TurnEnded.
	Phase string
	// Text is the prompt's text, set on TurnStarted.
	Text string
	// Origin is TurnOriginSubmit, TurnOriginDrain or TurnOriginSendNow, set
	// on TurnStarted: what admitted this turn, which a client that draws a
	// drained or armed row differently from a typed one reads instead of
	// guessing from other state.
	Origin string
	// StopReason is set on TurnEnded: the wire's own stop reason on a real
	// ending, or the synthetic reason Synthetic marks.
	StopReason string
	// ErrClass is set on TurnEnded when the turn failed or was refused
	// synthetically: the same EventErrClass vocabulary Event.Err's codec
	// uses (eventcodec.go), extended with the three endings the wire never
	// reports on its own — ErrPromptCancelled, ErrPromptInFlight,
	// ErrForeignTurn — which ClassifyEventErr answers for too.
	ErrClass EventErrClass
	// Err is the failure as text, set on TurnEnded alongside ErrClass. It is
	// text and never an error value: an event enqueued through the log's
	// outbox (eventlog.go's Enqueue) is immutable once accepted, and the
	// engine has no live error value for a synthetic ending in the first
	// place — only what ClassifyEventErr made of one.
	Err string
	// Info is what the failure said of itself (ErrorInfo) while its type was
	// still known, set on TurnEnded alongside ErrClass: all the waiting commands
	// have to tell one failure from another by. An ending from a host that
	// predates it has none, which a reader takes for errkind.Unknown.
	errkind.Info
	// Synthetic marks a TurnEnded the wire never produced: a withdrawn
	// prompt (ErrPromptCancelled), or a refusal turned into an ending
	// (ErrPromptInFlight, ErrForeignTurn).
	Synthetic bool
	// Next is the id of the successor turn this same settlement started, ""
	// if none. It is set exactly when a successor was reserved, so a client
	// never sees an ended with an empty Next that a moment later turns out
	// to have had one after all (plan 021 §3.4).
	Next string
	// Pending is how many rows were still queued after this settlement.
	Pending int
	// Cause is why the session closed, on the synthetic ending Close authors
	// (stop reason closing): one of the StopCause values, set by the code that
	// began the stop. "" on every other ending, from a host that predates it,
	// and from a session its own terminal closed.
	Cause string
}

// The causes of a session's close (TurnInfo.Cause): what began the stop.
const (
	// StopCauseStop: a client asked, session.stop or craze stop.
	StopCauseStop = "stop"
	// StopCauseSignal: SIGTERM or SIGINT reached the host.
	StopCauseSignal = "signal"
	// StopCauseIdle: the host's idle exit.
	StopCauseIdle = "idle"
	// StopCauseExitAfterTurn: --exit-after-turn's stop, once its turn has ended.
	StopCauseExitAfterTurn = "exit_after_turn"
	// StopCauseLostOwner: what the host answered to went away: the launcher
	// that was waiting for its ready line, or its socket or registry entry.
	StopCauseLostOwner = "lost_owner"
	// StopCauseOverage: a claude session's overage guard stopped it (plan
	// 052 § D3): Claude said a request was, or would be, billed as extra
	// usage.
	StopCauseOverage = "overage"
)

// StopCauses is every cause, for the docs' drift test.
func StopCauses() []string {
	return []string{StopCauseStop, StopCauseSignal, StopCauseIdle, StopCauseExitAfterTurn, StopCauseLostOwner, StopCauseOverage}
}

// The two phases a TurnInfo carries.
const (
	TurnStarted = "started"
	TurnEnded   = "ended"
)

// The three origins a TurnStarted carries: what admitted the turn.
const (
	TurnOriginSubmit  = "submit"
	TurnOriginDrain   = "drain"
	TurnOriginSendNow = "send_now"
)

// StateDelta is Event.State: the sections of the session's shared state that
// one event changed, each carried in full (plan 021 §3.8). It is how a client
// that folds the stream learns a change it did not make, and why an EventMeta
// need never again mean nothing but "call Snapshot()".
//
// Every section is a pointer, and nil means "this event did not touch that
// section" — not "that section is now empty". A section that has become empty
// is a non-nil value saying so, which is the only way one event can say
// "cleared" and another "unchanged" in the same field.
//
// **A delta is enqueued by the session under s.mu, in the section that mutates
// the snapshot** — or by the engine under e.mu, for the send-now section it
// owns — so the order of the deltas is the order of the state they describe,
// whoever changed it: the agent on the read loop, a client through
// engine.Control.Set, or craze's own /rename (plan 021 §3.8, panel astra 14 /
// CodeRabbit 7). **The revision of a settings change is the delta's Seq**, and
// because one author writes each section under one lock, a client that folds
// the stream and a client that reads Snapshot can never disagree about which
// change was last.
//
// A craze-initiated change carries its payload here and nowhere else:
// Event.Mode and Event.Text stay empty on it, because they are what an
// *agent*-initiated update fills and a client reads them as exactly that — one
// retires a plan offer, the other writes the index and prints a title line
// (plan 021 correction 20).
type StateDelta struct {
	// Title is the session's name, as Snapshot.Title now stands: an agent's
	// session_info_update, craze's own /rename, or the name a native session
	// takes from its first prompt. A non-nil empty string is a title that has
	// been cleared.
	//
	// A craze-initiated title (SetTitle) carries it here and leaves Event.Text
	// empty, so `/rename` prints no title line and writes no agent title to the
	// index; an agent-initiated one fills Event.Text as well, exactly as it
	// always did.
	Title *string
	// Mode is Snapshot.CurrentMode, and Model is Snapshot.CurrentModel, as they
	// now stand. As with Title, Event.Mode is filled beside Mode only for an
	// agent-initiated update, because a client reads that field as "the agent
	// changed mode" and retires a plan offer on it.
	Mode  *string
	Model *string
	// Config is every option the session advertises, in full — not the one that
	// changed. The section is the list, because that is what the provider's own
	// config_option_update carries and what a client mirrors; a delta that
	// named one option would leave a client unable to tell an option that went
	// away from one this event did not mention.
	Config *ConfigState
	// Commands is the agent's command catalog and Plugins the on-disk entries
	// resolved against it, both in full and for the same reason Config is. They
	// change together, on the one update that brings a new catalog.
	Commands *CommandsState
	Plugins  *PluginsState
	// Slash is the session's slash catalog, as Snapshot.Slash now stands
	// (plan 043 D3): every row, whole, as Commands and Plugins are carried. It
	// is derived from them, from the modes and from the disk skills the host
	// scanned, so it travels in the same delta as whichever of those changed
	// (P3) — and only when the catalog itself differs from the one last said;
	// a scan that found nothing new says nothing. Every install restates it.
	//
	// On the wire it is the state's "slash" section (plan 043 C2,
	// eventcodec.go's wireSlash), {"items":[…]}: absent untouched, present a
	// whole replacement, present and empty a catalog cleared (P6). A client
	// that predates it skips the key, so to it a delta carrying nothing else
	// is a meta with an empty state, which it folds as no change.
	Slash *SlashCatalog
	// SendNow is the engine's armed send-now, in full: nil when this event did
	// not touch it, Armed true for a send just armed, and a value with Armed
	// false for one that is gone, with Reason saying why.
	SendNow *SendNowState
	// Usage is what the session has spent and how full its context is, as
	// Snapshot.Usage now stands (plan 028 §3.14): a native session's, authored
	// under its lock from the harness's report after every step, every
	// compaction and a load's replay; and a claude session's (plan 052 § D1),
	// from the adapter's usage reports, its prompt results and its plan's
	// limit. It is never cleared — a session that has spent something has
	// spent it — so a non-nil Usage is always the whole of it. No grok
	// session ever sends one.
	Usage *UsageState
	// Catalog is the models the session offers, as Snapshot.Models now
	// stands, and the list's revision (plan 034 §3.4, Q17): a native session's
	// reload of its model table while it runs — a key saved, a plan signed in
	// to or out of, a provider's model list fetched again — authored under its
	// lock in the section that swapped the list. It is never inside a load's
	// replay bracket: a reload that lands there waits for the end bracket. It
	// carries the whole list, and its Revision only ever grows within one
	// incarnation. The one ACP session that sends one is antigravity's, whose
	// list is its model option's values (plan 053 § C2): a catalog that
	// changes them carries the new list (configModelsLocked). A session that
	// has not changed its list has sent none (its list is the one it started
	// with, revision 0).
	Catalog *CatalogState
	// WebSearch is the open turn's web tally (plan 051 F.4.3): the native
	// session's count of the web service's calls whose reports reached it
	// while the turn's window was open, cumulative — each delta carries the
	// whole tally so far, and REPLACES what a fold holds; it never adds. It
	// names no turn: a fold stamps it with the turn running in the log as it
	// arrives (a running foreign bracket's id first, else the engine turn's).
	// Only a native session sends one, and only inside a turn's window; no
	// ACP session ever does. The delta's own copy, never written after.
	WebSearch *WebSearchState
	// WebStatus is the session's web search as it stands now (issues #137,
	// #141): the provider, where the key it sends came from, where its
	// consent stands, and its call totals over the incarnation, sub-agents'
	// included. Session-wide, like Usage, never a turn's: a native session
	// that offered the web tools sends one after every call its web service
	// handled, when a key stored mid-session is taken up, and at its first
	// turn; each is the whole of it and REPLACES what a fold holds. No ACP
	// session ever sends one. The delta's own copy, never written after.
	WebStatus *WebStatusState
	// Reason names what happened, from the SendNow* constants below. It usually
	// stands beside the section it is about — a send-now that was lost — but it
	// may stand alone, with every section nil: that is a delta whose news is the
	// event itself and not a change to any state a client mirrors. The one such
	// delta today is a cancel the engine made for an armed send-now that failed
	// after the client had already taken that send back: nothing about the
	// send-now changed (it was gone), and the failure is still the client's to
	// hear. A client reads each section it knows, and the reason and its detail,
	// independently.
	Reason string
	// Detail is the failure behind a Reason that has one, as text, and "" for
	// every Reason that does not. Today that is SendNowCancelFailed alone, and
	// only for the cancel the ENGINE made: a cancel a client asked for answers
	// that client with its error directly, so a detail here too would be the same
	// failure reported twice. The engine's own has no caller to answer.
	//
	// It is text and never an error value, for the reason TurnInfo.Err is: an
	// event enqueued through the log's outbox is immutable once accepted and is
	// encoded without calling anything on it (eventlog.go's Enqueue).
	Detail string
	// IndexErr is a session-index write that failed, as text: craze could not
	// remember this session in ~/.craze/sessions.jsonl, which is a note to the
	// user and never a reason to stop running (plan 021 §3.8, §2.4's "local
	// config and index write errors").
	//
	// It is a plain string and not a pointer, because it is a REPORT and not a
	// section of mirrored state: there is nothing for a client to hold, and so
	// nothing that could be "cleared" as against "untouched" — the same shape,
	// and for the same reason, as Reason and Detail beside it. "" means this
	// delta is not about a failed write.
	//
	// It exists because the engine writes the index on behalf of a command
	// whose answer has already gone back: Submit's first-prompt seed runs after
	// the turn has been handed to the caller, and the event-driven writes (the
	// agent's title, a turn's end) have no caller at all. Event.Cause names the
	// command where there was one. SetTitle is the one index write whose
	// failure is RETURNED instead, because its caller is still there
	// (engine.ErrIndexWrite).
	IndexErr string
}

// The three list sections of a StateDelta. Each is a struct around one slice
// rather than the slice itself, because a section has to be a pointer: nil
// means "untouched" and a non-nil empty value means "there are none", and a
// bare slice cannot say both. Each carries what the session's own snapshot
// holds, cloned, so the event shares no memory with it (plan 021 §3.8).
type (
	ConfigState   struct{ Options []ConfigOption }
	CommandsState struct{ Commands []CommandInfo }
	PluginsState  struct{ Plugins []PluginCommand }
)

// CatalogState is the catalog section of a StateDelta (plan 034 §3.4, Q17):
// every model the session offers now, in the picker's order, and the
// revision of that list — Snapshot.CatalogRevision's. A section of its own
// rather than a bare list, as the other list sections are: nil means
// untouched, and the revision rides with the list it numbers.
type CatalogState struct {
	Models   []ModelInfo
	Revision uint64
}

// SendNowState is the send-now section of a StateDelta: what the engine has
// armed, or — with Armed false — that it has nothing armed any more. The text
// is carried because an armed send is text the client has not consumed
// anywhere else: nothing leaves a queue or a composer until it fires, so this
// is the only record that it was ever waiting.
type SendNowState struct {
	// Armed says a send-now is waiting for the turn it cancelled to settle.
	Armed bool
	// Text is what will be sent, and FromRow the queued row it will be
	// re-taken from, "" for text a client is holding itself.
	Text    string
	FromRow string
	// Turn is the turn it was armed against: the one whose settlement fires
	// it.
	Turn string
}

// UsageState is a session's usage section (plan 028 §3.14), on
// StateDelta.Usage and Snapshot.Usage alike: the context the next request
// sends and the window it goes to, and what the session has spent — in its
// current turn and in all. A native session reports it, and so does claude
// (plan 052 § D1, § D2): its tokens unpriced, and its plan's limit.
//
// ContextTokens is the estimated size, in tokens, of what the session's next
// request sends; ContextWindow is the context the model it goes to works
// within — on a native model with a default_context below its window, that
// default (plan 050 C1), else the context window — 0 when craze does not
// know it. Turn is the spend of the turn the report
// followed — after a load, the last turn the stored session recorded — and
// Session the whole session's: its own requests, its compactions' and the
// sub-agents its turns ran (a child's own transcript is never added in).
//
// Plan, Window, WindowUtilization and ResetsAt are a plan's limit (claude's
// alone, plan 052 § D2; empty, 0 and the zero time for every other session):
// the subscription ("max"), the window the latest limit report named
// ("five_hour", "seven_day", ...), its use from 0 to 1 — 0 when the report
// carried none — and when it resets. Model is the model the agent's last usage
// report said it ran (claude's `_claude/model`), "" when none did: plan mode
// runs on Sonnet whatever model is picked.
type UsageState struct {
	ContextTokens     int64
	ContextWindow     int64
	Turn              Spend
	Session           Spend
	Plan              string
	Window            string
	WindowUtilization float64
	ResetsAt          time.Time
	Model             string
}

// WebStatusState is a native session's web search, session-wide (issues
// #137, #141; StateDelta.WebStatus): what the TUI's /websearch shows.
//
//   - Provider is the provider's id ("exa").
//   - Key is where the key the session sends now came from: "keyless",
//     "env" (EXA_API_KEY) or "stored" (craze auth login websearch/exa).
//   - Consent is "allowed", "allowed for this session", "disabled",
//     "declined" or "undecided".
//   - Searches and Fetches are the calls its web service handled, Failed
//     those that returned an error, RateLimited those of them that were a
//     rate limit after every retry, and Retries the attempts made again
//     after a rate limit — totals over the incarnation, incarnation-local as
//     the turn tally is: a reload starts from zero.
type WebStatusState struct {
	Provider    string
	Key         string
	Consent     string
	Searches    int
	Fetches     int
	Failed      int
	RateLimited int
	Retries     int
}

// WebSearchState is a turn's web tally (plan 051 F.4.1): completion-window
// activity accounting, not provenance of an answer. Searches and Fetches are
// the calls the web service handled whatever their outcome, and Failed those
// that returned an error. URLs are the URLs of successful results, with the
// provider key scrubbed and, as this value was published, every key the
// session's redactor had held at any report or publication of the session
// so far redacted (native_webtally.go) — each cut to at
// most 500 bytes at a UTF-8 boundary, listed once each, first seen first, at
// most 100; URLsTruncated says a URL was cut or left out, or two were folded
// into one that a later key could tell apart.
type WebSearchState struct {
	Searches, Fetches, Failed int
	URLs                      []string
	URLsTruncated             bool
}

// Empty says the tally counts nothing.
func (w WebSearchState) Empty() bool {
	return w.Searches == 0 && w.Fetches == 0 && w.Failed == 0 && len(w.URLs) == 0 && !w.URLsTruncated
}

// Clone is a copy of w that shares nothing with it: its own URL list.
func (w *WebSearchState) Clone() *WebSearchState {
	if w == nil {
		return nil
	}
	c := *w
	c.URLs = slices.Clone(w.URLs)
	return &c
}

// Spend is a sum of token usage and what it cost: the token counts, as the
// provider billed them — Input is the uncached input, Reasoning is part of
// Output and never counted twice — and CostPicoUSD, the priced part's cost in
// picodollars (10⁻¹² US dollars, so $1 is 1e12), exact. Unpriced says some
// usage in the sum had no price in craze's model table: its tokens are counted
// and it added no cost, so CostPicoUSD is less than what was billed.
//
// It has harness.Spend's fields in the same order, and the native adapter
// converts one to the other directly, so a field added to either stops the
// adapter compiling until both have it.
type Spend struct {
	Input, Output, Reasoning, CacheRead, CacheCreation int64
	CostPicoUSD                                        int64
	Unpriced                                           bool
}

// Why an armed send-now was lost, on StateDelta.Reason. Each is a distinct
// path, because a client turns them into distinct words for the user: today's
// TUI notes for a withdrawn send, a cancel that failed and a row that had
// already gone are three different sentences.
const (
	// SendNowWithdrawn: a client took it back (engine.Control.Disarm).
	SendNowWithdrawn = "withdrawn"
	// SendNowCancelFailed: the cancel that was to make room for it never
	// reached the agent, so the turn it would have replaced is still running.
	SendNowCancelFailed = "cancel_failed"
	// SendNowTurnFailed: the turn it was armed against ended in an error.
	// Nothing runs from an error state, and the queue is cleared with it.
	SendNowTurnFailed = "turn_failed"
	// SendNowOtherTurn: the turn that settled was not the one it was armed
	// against, so it is no longer that turn's business.
	SendNowOtherTurn = "other_turn"
	// SendNowRowGone: the queued row it named had already left the queue when
	// it came to fire, so there was nothing left to send.
	SendNowRowGone = "row_gone"
	// SendNowStopped: the engine was stopped, which refuses every later
	// admission.
	SendNowStopped = "stopped"
	// SendNowClosing: the session is closing.
	SendNowClosing = "closing"
)

const (
	SubagentChangeSpawned  = "spawned"
	SubagentChangeProgress = "progress"
	SubagentChangeFinished = "finished"
	// SubagentChangeRemoved is a Retained row the session has dropped: a
	// client drops it, and its child transcript, too.
	SubagentChangeRemoved = "removed"
)

type SubagentStatus string

const (
	SubagentRunning   SubagentStatus = "running"
	SubagentCompleted SubagentStatus = "completed"
	SubagentFailed    SubagentStatus = "failed"
	SubagentCancelled SubagentStatus = "cancelled"
)

type ModelInfo struct {
	ID   string
	Name string
	// Recent is the model's rank in native's model memory (plan 031 §3.6,
	// P9): 1 for the most recently picked model the session offers, 2 for
	// the one before, and so on; 0 for a model not remembered — and for
	// every model of an ACP provider, which has no memory. OrderModels puts
	// the remembered models after the current one, by rank. On the wire it is
	// the catalog model's "recent", absent for 0.
	Recent int
	// Efforts, DefaultEffort and SwitchEffort are the model's effort facts
	// (plan 047 D2), which a native session states for every model it offers
	// (EffortFactser; the session capability effortFacts): the levels it
	// offers, in the table's order — none for a model with no effort control
	// — its default effort, and the effort a switch to it would land on (the
	// session's own last choice on it, else the model memory's, else the
	// default: modeltable.Table.SwitchEffort). An ACP provider's models carry
	// none: its levels exist only for its current model, in its config
	// option. A client reads the current model's effort from the session's
	// effort option, never from its row. At most 8 levels of at most 32
	// bytes each (modeltable.MaxEfforts, MaxEffortLen), held where the list
	// is built (boundCatalog). On the wire they are the catalog model's
	// "efforts", "defaultEffort" and "switchEffort", each absent when empty.
	//
	// Efforts is a slice, so a ModelInfo is not a value to copy whole:
	// CloneModelInfo and CloneModels are how a list is handed on.
	Efforts       []string
	DefaultEffort string
	SwitchEffort  string
}

// CloneModelInfo is m with its own Efforts, so a holder of the copy cannot
// reach the original's levels.
func CloneModelInfo(m ModelInfo) ModelInfo {
	m.Efforts = slices.Clone(m.Efforts)
	return m
}

// CloneModels is models deep-copied (plan 047 P5): a new list, each model's
// Efforts its own — what every snapshot, delta, info document and fold hands
// out, so a consumer that sorts a list or edits a row's levels changes
// nothing of the session's. An empty list is nil, as append(nil, …) makes it.
func CloneModels(models []ModelInfo) []ModelInfo {
	if len(models) == 0 {
		return nil
	}
	out := make([]ModelInfo, len(models))
	for i, m := range models {
		out[i] = CloneModelInfo(m)
	}
	return out
}

// EqualModels reports whether a and b are the same list: the same models in
// the same order, each with the same facts.
func EqualModels(a, b []ModelInfo) bool {
	return slices.EqualFunc(a, b, func(x, y ModelInfo) bool {
		return x.ID == y.ID && x.Name == y.Name && x.Recent == y.Recent && slices.Equal(x.Efforts, y.Efforts) &&
			x.DefaultEffort == y.DefaultEffort && x.SwitchEffort == y.SwitchEffort
	})
}

type ModeInfo struct {
	ID          string
	Name        string
	Description string
}

type CommandInfo struct {
	Name        string
	Description string
}

type Snapshot struct {
	// Models are the models the session offers. A native session's change
	// while it runs (plan 034 §3.4): each change is a StateDelta.Catalog
	// carrying the whole list and its revision, CatalogRevision.
	Models         []ModelInfo
	Modes          []ModeInfo
	Commands       []CommandInfo
	Config         []ConfigOption
	Tools          []ToolEvent
	Subagents      []SubagentInfo
	Todos          []Todo
	TodosUpdatedAt time.Time
	Title          string
	// SessionID is the agent's own id for this session, learned from
	// session/new or session/load. "" until Start has one.
	SessionID    string
	CurrentModel string
	CurrentMode  string
	// Provider is a value copy of the session's provider, so the UI can read
	// what a mode id means and what the agent is called without a session.
	Provider ProviderInfo
	// ForeignTurn reports that the agent is running a turn of its own. The
	// drain waits it out: a prompt sent now would be queued behind it.
	ForeignTurn bool
	// Plugins are the plugin commands and skills craze found on disk for this
	// provider, already resolved to the names the menu and the wire both use,
	// in discovery order. Cloned by Snapshot.
	Plugins []PluginCommand
	// Slash is the session's slash catalog (plan 043 D1): every `/` row it
	// offers, built by SlashCatalogFor from the sections above and the disk
	// skills its host scanned, and rebuilt in the locked section that changes
	// any of them. nil until the session's first install (or a catalog update
	// before it) builds one. Its own copy, cloned by Snapshot.
	Slash []SlashItem
	// Usage is the session's usage section (plan 028 §3.14): what it has
	// spent and how full its context is, as the last StateDelta.Usage left
	// it. nil until a native session's first step — or its load's replay —
	// a claude session's first report (plan 052 § D1), or a codex session's
	// first token-usage or rate-limit report (plan 054 § D4) sets one, and
	// always nil for a grok or antigravity session. Its own copy,
	// cloned by Snapshot.
	Usage *UsageState
	// WebStatus is the session's web search as the last StateDelta.WebStatus
	// left it (issues #137, #141): nil until a native session that offered
	// the web tools publishes one, and always nil for every other provider.
	// Its own copy, cloned by Snapshot.
	WebStatus *WebStatusState
	// CatalogRevision is the revision of Models (plan 034 §3.4, Q17): 0 for
	// the list a session started with, and the Revision of the last
	// StateDelta.Catalog after it, read with Models in one locked section, so
	// the two always describe one list. A native session moves it, an
	// antigravity one whose model option's values change (plan 053 § C2), and
	// a codex one when effort changes refresh SwitchEffort (plan 054 § C4).
	CatalogRevision uint64
}

// SubagentInfo is one sub-agent row, in spawn order on Snapshot.
// The per-child tool map stays private; consumers see tools only as EventTool.
type SubagentInfo struct {
	ID           string
	AttemptID    string
	ParentID     string
	ToolCallID   string
	Description  string
	SubagentType string
	Model        string
	Status       SubagentStatus
	Error        string
	Prompt       string
	Output       string
	Activity     string
	StartedAt    time.Time
	EndedAt      time.Time
	DurationMs   int
	ToolCalls    int
	Turns        int
	TokensUsed   int
	ToolsUsed    []string
	Transcript   bool
	Background   bool
	// NoCancel says this child cannot be stopped on its own even though the
	// session has the verb (Capabilities.SubagentCancel): a claude child whose
	// capabilities grant no cancel (plan 052 § E3), so its row offers no stop.
	NoCancel bool
	// Retained says the session alone decides when this row goes, and says so
	// with a SubagentChangeRemoved event: a client keeps it until then rather
	// than evicting it by its own finished-row cap. claude's rows, whose
	// retention follows the ACP registry (plan 052 review C4c item 5).
	Retained bool
}

// Todo is one entry of the agent's todo list. Status is normalised to
// pending | in_progress | completed | cancelled.
type Todo struct {
	ID      string
	Content string
	Status  string
}

type ConfigOption struct {
	ID           string
	Name         string
	Category     string
	Type         string
	Current      string
	SelectValues []SelectValue
}

type SelectValue struct {
	Value string
	Name  string
}

type Event struct {
	Type EventType
	Text string
	// Mode is the mode an EventMeta reports, set only for a current-mode
	// update. The snapshot alone cannot say a mode changed — one that went
	// plan → ask → plan leaves it exactly as it was — so the event has to
	// carry the fact that it changed at all.
	Mode string
	// Agent is the child session id for EventText/Thought/Tool/User/
	// Compaction/StepRetry that belong to a sub-agent. "" is the main session.
	Agent          string
	Tool           *ToolEvent
	Todos          []Todo
	Permission     *PermissionEvent
	Question       *QuestionEvent
	Plan           *PlanEvent
	Subagent       *SubagentInfo
	SubagentChange string
	// Queue, QueueChange and QueuePos describe one EventQueue: the row, what
	// happened to it, and the position it held when it happened.
	Queue       *QueuedPrompt
	QueueChange QueueChange
	QueuePos    int
	// Command is the expansion an EventCommand reports.
	Command *ExpandedCommand
	// Interjection marks an EventUser that came from a grok interjection
	// broadcast rather than from a prompt craze sent.
	Interjection bool
	// ForeignTurn is set on EventForeignTurn.
	ForeignTurn *ForeignTurnInfo
	// Replay is set on EventReplay and names which end of the bracket this
	// is.
	Replay *ReplayInfo
	// Replayed marks an event the agent replayed out of its own history
	// rather than produced now. It is stamped on every event emitted between
	// the two EventReplay phases.
	Replayed bool
	// Notice is set on EventNotice: the agent's notice.
	Notice *NoticeInfo
	// Compaction is set on EventCompaction: one end of one compaction.
	Compaction *CompactionInfo
	// Turn is set on EventTurn: one phase of one engine-driven turn.
	Turn *TurnInfo
	// StepRetry is set on EventStepRetry: one retry of one step.
	StepRetry *StepRetryInfo
	// Ask is set on EventAsk: how one ask ended (plan 021 §3.6). It carries
	// the opening itself when no opening was ever published — a permission
	// craze's policy allowed, a request the provider had already answered, one
	// the log had no room to raise — so such an ending is self-contained.
	Ask *AskUpdate
	// State is set on an EventMeta the engine or the session authored to say
	// which sections of the shared state changed, each in full (plan 021
	// §3.8). It is what makes a meta event carry its news rather than mean
	// "re-read the snapshot".
	State *StateDelta
	// Cause is the Command (client/id, plan 021 §3.2) that caused an
	// engine-authored event, "" when none: an EventTurn, an EventAsk ending,
	// a settings delta the engine itself enqueued. It lets a client that
	// already applied its own command's effect from that command's own
	// return value skip only that one event's echo, without matching on
	// anything the payload carries (§3.4, §3.8) — the same contract a
	// socket client will use once the return and the event no longer arrive
	// together. A session's own event never sets it: every event this plan
	// found before it (§2) is still the session's alone.
	Cause      string
	Err        error
	StopReason string
	// KeptPlanning marks an EventDone whose cancelled stop is a plan's
	// rejection, not a cancel: claude ends its turn cancelled when its plan is
	// answered "keep planning" (plan 052 § B5), and nobody cancelled it since.
	// The plan's own `→ rejected` row says what happened, so a client draws no
	// cancelled note for it. Only claude sets it.
	KeptPlanning bool
	At           time.Time
	// Seq is assigned by the session's event log; 0 on an event that never
	// passed through one. It is the log's record envelope's, not the event's
	// own: the codec does not carry it (eventcodec.go), and Record.Event
	// sets it back from the envelope.
	Seq uint64
}

// ExpandedCommand is one plugin entry craze expanded into a prompt: the row the
// menu offered it as, embedded rather than transcribed so a name the resolver
// learns to spell differently reaches the event without a second edit, plus
// where the content came from and Text — the whole block as it went on the
// wire, so a headless caller can read exactly what the agent was given. The
// transcript shows only the provenance, never the body.
type ExpandedCommand struct {
	PluginCommand
	Path string
	Text string
}

// ForeignTurnInfo is a turn the agent is running on craze's session without a
// craze prompt. Running is true when it starts and false when it ends.
//
// Reason says why the agent started it, for a client that folds the stream to
// word its note by (internal/transcript's foldForeignTurn): "" is grok's
// interjection fallback, today's wording; ReasonSubagentWake is the native
// session delivering a background sub-agent's result (plan 026 §3.11), and
// ReasonJobWake one delivering background bash jobs' results alone (plan 033
// §3.8). An open string, not an enum: a reason this build does not know
// renders as "" does, so a newer session's reason never breaks an older
// client's fold.
type ForeignTurnInfo struct {
	ID      string
	Text    string
	Reason  string
	Running bool
	// The ending's (Running false), each absent at its zero value. Cancelled
	// says a user cancel ended it. Err says it failed (plan 052 § E2): the
	// engine settles it as a failed turn, and a waiter reports the failure.
	Cancelled bool
	Err       *TurnError
}

// Clone is f with its own copy of Err, so a holder of one can change nothing
// of another's.
func (f ForeignTurnInfo) Clone() *ForeignTurnInfo {
	if f.Err != nil {
		e := *f.Err
		f.Err = &e
	}
	return &f
}

// TurnError is a failure a turn's bracket carries as plain data: what kind of
// failure it was, in the CLI reference's words (errkind), and its message. It
// travels in the event codec as {kind, message}.
type TurnError struct {
	Kind    errkind.Kind `json:"kind,omitempty"`
	Message string       `json:"message,omitempty"`
}

// Error is the failure's message, or a plain one when it carries none.
func (e *TurnError) Error() string {
	if e.Message == "" {
		return "the agent's turn failed"
	}
	return e.Message
}

// ErrorInfo is its kind, with the kind's default retryable.
func (e *TurnError) ErrorInfo() errkind.Info { return errkind.New(e.Kind) }

// ReasonBackground is ForeignTurnInfo.Reason for a claude turn the agent ran
// on its own: a background command's or a sub-agent's wake, or a steer that
// started a turn (plan 052 § E1). ReasonCompaction is idle compaction, a model
// call the agent makes while nothing runs.
const (
	ReasonBackground = acp.ForeignReasonBackground
	ReasonCompaction = acp.ForeignReasonCompaction
)

// ReasonSubagentWake is ForeignTurnInfo.Reason for the native session's wake:
// a turn of its own, bracketed as foreign, that delivers a finished background
// sub-agent's result to the model (plan 026 §3.11). Both brackets carry it.
const ReasonSubagentWake = "subagent_wake"

// ReasonJobWake is ForeignTurnInfo.Reason for a native wake whose pending
// results, when it claimed, were all background bash jobs' (plan 033 §3.8): a
// command finished — or was stopped — while nothing ran. A wake with a
// sub-agent's result pending as well keeps ReasonSubagentWake. Both brackets
// carry it.
const ReasonJobWake = "job_wake"

type ToolEvent struct {
	ID          string
	Name        string
	Status      string
	Kind        string
	Title       string
	ToolName    string // the agent's own name for the tool, as its provider reports it
	RawInput    string
	ContentText string
	Locations   []string
	Output      *ToolOutput
	Diffs       []ToolDiff
	Task        *TaskInfo
	// Edited is what the call changed, as its host judged it once it completed
	// (edited.go); nil for every other call, and on every other status.
	Edited *ToolEdited
	At     time.Time
}

// ToolEdited is the paths an edit call that completed reported changing: Files
// inside the workspace, spelled from it; OutsideFiles elsewhere, absolute;
// PlanFile the session's plan file, in neither. Truncated says the call named
// more than editedPathsCap paths and these are the first of them.
type ToolEdited struct {
	Files        []string
	OutsideFiles []string
	PlanFile     string
	Truncated    bool
}

// ToolOutput is a tool_call rawOutput. Stdout/Stderr/Content are the 8 KiB
// tail, the *Head fields the first 512 B; Truncated is set if any cap hit.
type ToolOutput struct {
	ExitCode   *int
	Stdout     string
	Stderr     string
	Content    string
	StdoutHead string
	StderrHead string
	Truncated  bool
}

// ToolDiff is one diff content item. Added/Removed are counted on the
// uncapped text; Truncated means the stored text was capped (or the diff was
// too large to compute), so callers must not diff OldText/NewText themselves.
type ToolDiff struct {
	Path      string
	OldText   string
	NewText   string
	Added     int
	Removed   int
	Truncated bool
}

// TaskInfo describes a sub-agent tool call. Receipt is set once the child's
// result (its model, its duration) has been joined in. Status is the joined child's
// lifecycle, so the spawn tool's transcript row can follow the child.
type TaskInfo struct {
	Description  string
	Prompt       string
	Model        string
	AgentID      string
	SubagentType string
	DurationMs   int
	Receipt      bool
	Status       SubagentStatus
	Background   bool
}

type PermissionOption struct {
	OptionID string
	Name     string
	Kind     string
}

// OptionIDForKind picks the option that answers a permission kind, the way
// yolo does on the wire: an option whose id spells the kind wins over the
// first of that kind, so grok's prepended "enable-always-approve" (kind
// allow_once) is never chosen for a plain allow-once.
func OptionIDForKind(opts []PermissionOption, kind string) (string, bool) {
	wire := make([]acp.PermissionOption, 0, len(opts))
	for _, o := range opts {
		wire = append(wire, acp.PermissionOption{OptionID: o.OptionID, Kind: o.Kind})
	}
	return acp.PickKind(wire, kind)
}

type PermissionEvent struct {
	ID      string
	Tool    string
	Options []PermissionOption
}

// Option is one answer choice of a question. Description is what picking it
// means, when the request said (plan 023 §3.4): the native harness's
// ask_user_question offers one per option, as do claude's form options and
// codex's questions; grok's carry none.
type Option struct {
	ID          string
	Label       string
	Description string
}

type Question struct {
	ID            string
	Prompt        string
	Options       []Option
	AllowMultiple bool
	// AllowText says the question also takes a free-text answer of the
	// user's own (AskAnswer.Text): claude's per-question "Other" box (plan
	// 052 § B4). No other provider sets it.
	AllowText bool
	// Required says the question must be answered — a pick or free text —
	// whenever the ask is answered: a claude form's `required`. Such an ask
	// cannot be skipped (it can be cancelled).
	Required bool
}

// QuestionEvent carries an agent's question request (grok's
// ask_user_question, an elicitation form, native's ask tool). Auto is set when craze
// answered it without a user (headless); Answers is then what it sent.
type QuestionEvent struct {
	ID        string
	Title     string
	Questions []Question
	Auto      bool
	Answers   map[string][]string
}

// PlanEvent carries an agent's plan for approval (grok's exit_plan_mode,
// native's plan exit). Auto/Accepted mirror
// QuestionEvent for the headless path.
type PlanEvent struct {
	ID       string
	Name     string
	Overview string
	Plan     string
	Todos    []Todo
	Auto     bool
	Accepted bool
}

// AskLabel is one ask as a status line names it: `permission <tool>`,
// `question`, `plan <name>`. It is the header the TUI's own card draws
// (internal/tui's permissionView and planCardView), and therefore what a host
// publishes as the reason a session is blocked (host.Derive's CardLabel).
//
// It lives here because both readers need it and neither may import the other:
// the engine merges it into State.HeadAsk so a session with no TUI publishes
// the same label, and the TUI derives it from the card it is drawing. A
// question's own `1/2` counter is deliberately left out — a host shows one
// reason, not the card's progress through it — and nothing here sanitises,
// because both callers sanitise what they render.
func AskLabel(kind AskKind, body AskBody) string {
	switch kind {
	case AskQuestion:
		return "question"
	case AskPlan:
		name := ""
		if body.Plan != nil {
			name = body.Plan.Name
		}
		if strings.TrimSpace(name) == "" {
			name = "plan"
		}
		return "plan " + name
	default:
		tool := ""
		if body.Permission != nil {
			tool = body.Permission.Tool
		}
		return "permission " + tool
	}
}

// Label is this ask's AskLabel.
func (r AskRecord) Label() string { return AskLabel(r.Kind, r.Body) }

type Result struct {
	StopReason string
	// Unanswered is text the turn accepted mid-run and could not answer, in
	// the order it arrived — an interjection the harness had no step left to
	// take up before its turn ended. The engine requeues each one, last
	// first, ahead of whatever it decides to run next, before that decision
	// is made (plan 021 §3.5): the steered text must be ahead of a queued
	// row, never behind it. Only the native session can have any.
	Unanswered []string
}

type Options struct {
	// Binary is the agent binary to spawn. "" is $CRAZE_AGENT_BIN, then the
	// provider's own PATH candidates (Provider.Bins) — the variable left out
	// under NoBinaryEnv.
	Binary string
	// NoBinaryEnv leaves $CRAZE_AGENT_BIN out of the agent binary's lookup:
	// Binary, else the provider's PATH candidates. The CLI sets it once it has
	// decided whose the variable is (plan 032 §3.11, P7): the launch's own
	// provider's alone, so a session of another provider never spawns the
	// binary a launch named for its own.
	NoBinaryEnv bool
	ExtraArgs   []string
	Workspace   string
	Force       bool
	Model       string
	Mode        string
	// Effort and Fast are --effort and --fast/--no-fast (plan 032 §3.11, P6):
	// the session's effort and its fast toggle, set by Start after --model and
	// before Start returns — after session/new, or after a load's replay — so
	// before any prompt can be admitted. Effort is matched against the
	// session's effort select (EffortOption): the value whose id is Effort
	// exactly, else whose id is Effort in any case, else whose name is; Fast
	// goes through FastOnOff. Nothing matching, more than one value matching,
	// or a session that offers no such control skips it, journalled
	// (effort_unmatched, fast_unmatched) and said on Diag; a set the provider
	// refuses is journalled and said the same way (start_setting_refused), and
	// the session starts all the same. "" and nil leave the provider's own
	// default.
	Effort string
	Fast   *bool
	// StartErrAgentStderr puts a failed start in the agent's own words (plan
	// 035 C7, SF-125): when an ACP session's start fails because its agent
	// exited — an *acp.ExitError in the error's chain — the error Start
	// returns, and journals, gains the agent's last non-blank stderr lines,
	// sanitized and folded onto one line, at most 512 bytes
	// (decorateStartErr). Only craze serve sets it: a detached host's start
	// failure travels as one line of text to whoever attached or created it.
	// craze prompt and the in-process TUI leave it off, and their start
	// failures read exactly as before (P4).
	StartErrAgentStderr bool
	// StartErrExitHint is said after that, on the same line, for the same
	// failures and under the same option: text the host builds for its own
	// situation (craze serve's macOS login-session hint, plan 035 P3). ""
	// says nothing; it must be one line.
	StartErrExitHint string
	// Stderr is the agent child's own stderr sink. Diag is where craze's own
	// notes about this session go — diagWriter's first choice — and
	// falls back to Stderr when nil, so headless craze prompt and craze
	// frame, which never set it, keep printing those notes on the same
	// stream as the agent's own diagnostics (§3.7.1). A TUI splits the two:
	// the agent's stderr is deferred and gated on the run having failed,
	// craze's own notes are not.
	Stderr io.Writer
	Diag   io.Writer
	Env    []string
	// Provider is the agent behind the session; nil is the default provider,
	// grok (DefaultProvider).
	Provider *Provider
	// Interactive makes question and plan requests block on the session so a
	// UI can answer them; headless callers leave it false and craze
	// auto-answers.
	Interactive bool
	// Approval is what the session does with each kind of ask (plan 021 §3.6,
	// SD-26): park it for whoever is attached, or answer it itself. nil — what
	// every caller that has not been given one passes — derives exactly
	// today's behaviour from Force and Interactive, so approval policy and
	// frontend presence stop being the same fact without any caller changing
	// what it does (EffectiveApproval, asks.go).
	Approval *ApprovalPolicy
	// LoadSessionID resumes an existing agent session by id — session/load
	// instead of session/new. The agent replays the whole transcript before
	// the call returns, bracketed by EventReplay; a load that fails fails
	// Start, and craze never falls back to session/new.
	LoadSessionID string
	// LoadModel is the model the loaded session's index row recorded
	// (sessions.Row.Model), which a provider that records one (claude, plan 052
	// § C4) sends back in its session/load unless Model names one. Other
	// providers ignore it.
	LoadModel string
	// LoadEffort is the effort the row recorded (sessions.Row.Effort), sent
	// back the same way unless Effort names one (plan 052 L5 F1).
	LoadEffort string
	// Unattended marks a session nobody attends (craze new --wait's host,
	// cli's unattendedPolicy): claude's is started without the tools that
	// schedule work for after its host has exited (plan 052 § E3).
	Unattended bool
	// Review host policies, fixed before the first turn.
	ReadOnlyTools    bool
	SubscriptionOnly bool
	// ReviewBilling publishes the charge class from the active Codex host before any review turn.
	ReviewBilling func(string) error
	// Title and TitlePinned seed the session's title and its /rename pin
	// before the replay. No agent replays a title (plan 013 §2.1), so the
	// index row craze loaded the id from is the only place a resumed
	// session's title can come from.
	//
	// A NEW session (no LoadSessionID) takes them too (plan 043 D8, P8): a
	// session created with a title — session.create's, craze serve --title —
	// is named from the moment it is built, so the very first snapshot,
	// state and roster row a host serves carry it, before Start has run; its
	// session/new install keeps a pinned title where it would otherwise
	// install the reply's none, and the install delta carries it. Pinned,
	// neither an agent's session_info_update nor native's first-prompt title
	// replaces it, exactly as after a /rename. Its first event says it too
	// (SeedAnnouncer: engine.New announces it), so a client's fold and every
	// attach snapshot hold it from the session's first event.
	Title       string
	TitlePinned bool
	// NoPrimary builds the session's event log with no primary send
	// (EventLogOptions.NoPrimary): nothing is ever put on Events(), so no
	// publisher — the read loop, a handler, the log's own outbox — can be held
	// by a reader that is not there. A caller that sets it reads the session
	// through a subscription instead. S1b uses it in tests; from S4 on a
	// detached host is its user (SD-33).
	NoPrimary bool
	// KeepLogOnFailedStart keeps the session's event log open when its start
	// fails, until Close (plan 030 C5). A failed start tears the session down
	// — the agent, its transport, its asks — and by default closes its log
	// with it, which ends every subscription: a client attached while the
	// session started (attach "now") would read the stream's end before any
	// word that the start failed, and a sessions.list could vouch for no seq.
	// A detached host sets it: its failed session stays listable and
	// attachable, each attach answered start_failed and each earlier one sent
	// its failed ready, until the host's own stop closes the session. A
	// native session never closes on a failed start and ignores it.
	KeepLogOnFailedStart bool
	// AgentGroup, when set, is told the process group of each agent child
	// the session spawns, the moment it is spawned — before the session
	// knows whether it will keep it. A detached host records it (plan 030
	// §3.4): the agent leads a group of its own, which a host killed
	// outright cannot take down with it, and the spawner's last-resort kill
	// reaches it only through that record. An error is a group that could
	// not be recorded, and fails the start: the agent is ended there and
	// then, never left running where nothing could end it after its host
	// (astra r5-c3 2). It runs on Start's goroutine and must not block. A
	// native session spawns no agent and never calls it.
	AgentGroup func(pgid int) error
	// Stopped, when set, is told that the session has stopped itself for
	// good — a claude session's overage guard, once the agent is gone (plan
	// 052 § D3, review C5 item 8) — with the stop's cause and why: the host
	// it runs in stops, so a later load starts a fresh agent. It must not
	// block. nil (craze prompt, the in-process TUI) leaves the session as it
	// is, refusing every prompt with the error it stopped with.
	Stopped func(cause, why string)
	// ShellGroups, when set, is told of every process group a native session's
	// tools start, a shell command's or ripgrep's: a host writes them down beside
	// AgentGroup's, so that the commands of a host killed outright can be ended
	// after it. Unlike AgentGroup's it cannot fail a thing: a command runs whether
	// or not it could be written down. An ACP session never calls it.
	ShellGroups harness.GroupRecorder
	// ShellMark is an environment entry every process those tools start carries,
	// which recognises it as this host's once the leader of its group has gone.
	ShellMark string
	// ContentHome is the home directory a native session reads the user's own
	// Claude content under — commands, skills and the installed plugins
	// (§3.1). "" is HomeDir(), which is what production wants; a test sets it
	// to a directory of its own, because from plan 022 C3 a native session
	// started with an empty Options reads whatever the developer happens to
	// have installed and its result would depend on the machine it ran on.
	ContentHome string
	// Compat is craze's [compat.claude] table: which classes of that content
	// this session reads at all (§3.5). The zero value reads everything,
	// which is what an absent table means and what every caller that does not
	// care gets; the CLI fills it from config.toml. Only a native session
	// reads it — no other provider's content is craze's to turn off.
	Compat ClaudeCompat
	// SkillOverrides is craze's [skills.overrides] table: which skills and
	// commands are off, or run only when typed. The zero value changes
	// nothing. Only a native session reads it: every other provider's agent
	// finds its own skills and has a switch of its own.
	SkillOverrides SkillOverrides
	// ProviderRetries is `provider_retries`, a native step's retry budget
	// (harness.Options.ProviderRetries): nil is the harness's default. Only a
	// native session reads it; an ACP agent keeps its own retries.
	ProviderRetries *int
	// OpenAITransport is config.toml's openai_transport. Native sessions
	// resolve the CRAZE_OPENAI_TRANSPORT override when they open.
	OpenAITransport string
	// WebSearch is config.toml's `websearch` (plan 051 §C.1), which the CLI
	// reads (tui.ConfigWebSearch): half of whether a native session is
	// offered the web tools (DecideWeb). The zero value is no key, which
	// defers to the remembered choice. Only a native session reads it, and
	// says the reading's line (an invalid or unreadable value) when it opens:
	// the CLI says nothing about it.
	WebSearch WebConfig
	// WebFlag is --web-search (on) or --no-web-search (off), or neither
	// (plan 051 F.1), and WebFlagOrigin where it came from (F.3): given on the
	// command line that starts this session, or recorded on the row of the
	// session it loads (sessions.Row.WebSearch). A native session decides
	// its web tools from them at Open (DecideWeb), with Interactive as the
	// final word on whether a person is opening it: a flag that cannot be
	// honoured fails the start, except a recorded on that a person resumes,
	// which opens without web tools and says why. Every other provider
	// ignores them; the CLI refuses --web-search for one before it starts.
	WebFlag       WebFlag
	WebFlagOrigin WebFlagOrigin
	// JournalDir is the session journal's directory (plan 020 §3.4), which
	// the CLI resolves once per run (paths.JournalDir, less the opt-outs).
	// "" means no journal, and is what every caller that does not ask for
	// one gets: nothing is written to disk. When set it must be absolute; a
	// journal that cannot be built is one line on Diag (else Stderr) and the
	// session runs without one. The file itself appears only once there is
	// something to write, so a session that is built and closed without
	// starting leaves nothing behind.
	JournalDir string
}

// CancelOutcome is what one Session.Cancel call is known to have done, from
// exactly what that call itself observed — never inferred from the schedule
// that led to it (plan 021 §3.7). It exists because a bare error cannot say
// whether the agent ever heard about the cancel, and the driver above this
// seam has to answer a client honestly: requested, settled, or — when the call
// gave up after a write may have happened — unknown.
//
//   - Wrote is true when this call is the one that put a cancel where the
//     turn could see it: live, session/cancel actually went out on the wire
//     — on the "no prompt of craze's own claimed" path as much as on the
//     "a claimed prompt reached the wire" path, since both write; native, a
//     running turn's context was cancelled by this call; the Stub, its
//     cancelsSent counter was incremented for it.
//   - Withdrew is true when a prompt claimed and not yet on the wire (live)
//     or not yet running (native, the Stub) found itself cancelled by this
//     call and will return ErrPromptCancelled with nothing ever sent. Wrote
//     and Withdrew are never both true: a withdrawal is exactly the case in
//     which nothing was written.
//   - Settled is true when the turn this call was for — or the fact that
//     there was none — is known to be over by the time Cancel returned:
//     nothing of craze's own was running or claimed at all, a withdrawal
//     that leaves nothing to wait for, or a wait for the turn's own ending
//     that the ending itself won. It is false when Cancel gave up not
//     knowing: its context ended, or the session closed, before the turn's
//     ending did. False is not "still running" — only "this call cannot
//     say" — which is why a caller that needs to know for certain waits for
//     the turn's own ending event rather than trusting a false here.
//
// Every implementation's own Cancel documents its exact mapping onto these
// three fields; this type is the contract they all answer to.
type CancelOutcome struct {
	Wrote, Withdrew, Settled bool
}

type Session interface {
	// Start spawns or opens the session and installs its first snapshot.
	//
	// # What it asks of its caller
	//
	// Starting a NEW session enqueues its install delta and flushes nothing, so
	// nothing Start does of its own waits for the primary's reader: a caller
	// may call it and begin reading only afterwards, which is exactly what
	// `craze prompt` does (r25 finding 1).
	//
	// One window in a new session's start is not Start's own and is older than
	// this plan: an update the agent sends BEFORE its session/new reply is
	// buffered by the ACP client and dispatched inside NewSession, on Start's
	// goroutine (acp's flushSessionUpdates), and an update that moves a setting
	// waits for the primary there exactly as it does on the read loop. An agent
	// that fills the primary's 256 slots that way, with nobody reading, wedges
	// a start until the session closes. Nothing here narrows that; it is
	// recorded so the requirement below reads as the sharpest one rather than
	// the only one.
	//
	// A LOAD (Options.LoadSessionID) is different, and always has been: the
	// replayed transcript is published from the client's read loop **during**
	// Start, so a replay longer than the primary's buffer blocks that read loop,
	// the session/load result is never read, and Start never returns. **A caller
	// that loads must therefore be reading the primary while Start runs** — the
	// TUI arms its reader in the same batch as the start command (tui.Model.Init)
	// and is the only caller that loads. The two flushes inside a load, which
	// order the seeded title before EventReplay{start} and the restored snapshot
	// before EventReplay{end}, rest on that same requirement and add nothing to
	// it.
	Start(ctx context.Context) error
	// Prompt is Begin(text)(ctx): the claim and the prompt back to back.
	Prompt(ctx context.Context, text string) (Result, error)
	// Begin claims the prompt slot now and returns the prompt to run, so a
	// caller that answers Esc on the goroutine it prompts from can claim the
	// turn in the same step that shows it working. A Cancel after Begin has
	// returned is for this prompt even before the continuation runs: the
	// prompt then withdraws, returning ErrPromptCancelled with nothing sent,
	// and the cancel writes nothing. A cancel asked before Begin is not for
	// it. A Begin while another prompt holds the slot claims nothing, and its
	// continuation returns ErrPromptInFlight. The continuation must be run
	// exactly once; the slot stays claimed until it returns.
	Begin(text string) func(ctx context.Context) (Result, error)
	Events() <-chan Event
	// Cancel stops whatever prompt of craze's own is running or claimed, and
	// reports what this call is known to have done. Every implementation's
	// exact mapping is in its own Cancel; CancelOutcome documents the
	// contract they all answer to (plan 021 §3.7).
	Cancel(ctx context.Context) (CancelOutcome, error)
	// ForeignTurn is Snapshot().ForeignTurn, as a leaf: it takes the
	// session's own mutex briefly and waits on nothing else — no provider
	// call, no other lock, no clone of anything (plan 021 §3.3). It exists so
	// a component above the seam — the engine — can read this one flag from
	// inside its own admission check, under its own lock (e.mu), without
	// paying for a whole Snapshot's clones (Models, Modes, Commands, Config,
	// Todos, Tools, Subagents) just to read one bool. It is one of the three
	// things the engine calls under e.mu — this, Begin, and the admission
	// fence's FenceUp/FenceDown on a session that has one (AdmissionFence) —
	// each taking s.mu briefly and waiting on nothing: the order is e.mu →
	// s.mu, and it cannot cycle, because the session never calls back into
	// the engine. The live session answers true while grok runs its
	// interjection fallback; the native session answers true while it runs a
	// wake, the turn of its own that delivers a background sub-agent's
	// result (plan 026 §3.11), and false at every other time.
	ForeignTurn() bool
	// Interject merges text into the running turn without cancelling it.
	// Supported by grok, claude, codex (turn/steer), and native; everything
	// else returns ErrUnsupported before the wire. Returns ErrPromptRequired
	// when no steerable turn is currently active so the engine can queue it.
	Interject(ctx context.Context, text string) error
	// The three settings verbs. Each asks the provider first, **outside the
	// session's lock**, and only a change the provider took mutates anything:
	// a refusal returns its error and publishes nothing at all. A change that
	// took is then mutated into the snapshot and its StateDelta enqueued in
	// **one** locked section, so the order of the deltas is the order of the
	// state — against each other, and against the agent's own updates on the
	// read loop, which enqueue theirs in the section that mutates too (plan 021
	// §3.8).
	//
	// Where the provider's REPLY says what it now holds — the live session's
	// set_config_option answers with the whole catalog — that part of the
	// mutation is the read loop's, made as the reply is read, so it is ordered
	// against the agent's own updates by the wire; the setter's section then
	// announces the snapshot as it finds it (plan 025 design 1). The one error
	// that still publishes is ErrOptionGone: the change took, and what it
	// installed is announced, but the option asked about is no longer there.
	//
	// cause is the command that asked, as Event.Cause spells it ("client/id",
	// engine.Command.Cause), and "" for a change nobody can claim. The
	// SetOutcome is what the change came to: the value the session is now at,
	// and the delta's receipt.
	//
	// They block on the provider and belong on a goroutine that is not the
	// primary's reader, exactly as they always have. They never refuse for want
	// of room in the log: the caller checks that *before* the provider is asked,
	// because a refusal after the agent has taken the change would be a lie.
	//
	// SetConfig's forModel binds the change to the model it was chosen for
	// (engine.Setting.ForModel, plan 025 design 3): when it is set and the
	// session is on any other model, the call is ErrStaleModel and nothing is
	// asked of the provider. The check is the session's own current model, read
	// under the session's lock at the last moment before the provider is asked,
	// so a model the agent moved on its own and the session has already heard
	// about is seen. "" binds it to nothing.
	SetModel(ctx context.Context, cause, modelID string) (SetOutcome, error)
	SetMode(ctx context.Context, cause, modeID string) (SetOutcome, error)
	SetConfig(ctx context.Context, cause, id, value, forModel string) (SetOutcome, error)
	// SetTitle renames the session in craze alone: ACP v1 has no rename verb.
	// It pins the title, so a later agent session_info_update no longer
	// replaces it, and it publishes the Title section of a StateDelta —
	// enqueued under the session's lock with the pin, never published — so it
	// still **waits on nothing** and may be called from a UI's own update
	// goroutine, as it always has been.
	//
	// It is the one settings verb that asks no provider, so its check for room
	// in the log is atomic with its mutation and it can honestly refuse:
	// ErrSetUnavailable, with nothing changed and nothing pinned.
	SetTitle(cause, title string) error
	Snapshot() Snapshot
	Close() error
}

// SetOutcome is what one settings verb came to: the value the session is now
// at, and the receipt of the delta that said so.
//
// Value is the **confirmed** value, captured in the very section that
// announced the change — never asked for afterwards with a second read, which
// could observe somebody else's change and answer this caller about it. It is not
// always the value that was asked for: the native session resolves an empty
// effort to the model's own default and a model alias to its canonical id, and
// a provider is free to do the same. A caller that echoes what it requested
// would then contradict the very delta this outcome carries the revision of
// (plan 021 §3.8, r23 finding 4).
//
// Ticket is the delta's receipt: after a Flush its Seq is the change's
// **revision**, what a client compares a delayed reply against. It is nil when
// nothing was published (a session that publishes no deltas, a log that is
// closing), and a nil Ticket answers Seq 0 — "no revision".
type SetOutcome struct {
	Value  string
	Ticket *Ticket
}

// Clocked is a session that will say what time it is. It exists so that a
// component above the seam stamps Event.At from the *session's* clock rather
// than from one of its own (plan 021 §3.9): the Stub's clock is injected by the
// tests that pin craze's frames, so an engine reading time.Now directly would
// make a golden depend on the wall clock. The live and native sessions answer
// with time.Now, the one source their own emits stamp from, so there is exactly
// one clock per session either way.
//
// Like LogOwner and EventSource it is optional and found by a type assertion; a
// session without it is read as time.Now.
type Clocked interface {
	Now() time.Time
}

// StopErrer is a session that can stop itself for good — a claude session's
// overage guard (plan 052 § D3) — and says with what: the engine's close
// ends the turn it finds running with that failure rather than with its
// synthetic closing ending, so a waiter reads the quota failure D3 requires
// (review C5b item 7).
type StopErrer interface {
	// StoppedErr is the error the session stopped itself with, nil while it
	// has not.
	StoppedErr() error
}

// SeedAnnouncer is a session built with state its stream has to say before
// anything else happens (plan 043 D8, branch review B9): a new session created
// with a title (Options.Title, seedNewTitle), whose snapshot — so every state
// and roster row — holds the title from its construction, while a client
// folding the stream, and the engine's model every attach snapshot is cut
// from, learn the session only from its events. Like Clocked it is optional
// and found by a type assertion.
//
// AnnounceSeed enqueues that state as ONE state delta — a title-only delta,
// craze's own shape (Event.Text empty: no `title` line, never an agent title
// in the index), no cause — and reports whether it enqueued one. It is the
// engine's call (engine.New), once the log has its observer — an event
// committed before that would reach no model — and before the session's
// Start, so the delta is the stream's first event and is there whatever the
// start comes to. It says it once: a second call, a session with no created
// title, and a load (whose title its replay seeds) enqueue nothing, so an
// untitled session's stream is exactly what it was. The install delta still
// restates the title, as every install restates every section.
type SeedAnnouncer interface {
	AnnounceSeed() bool
}

// SubagentCanceller is a session that can stop one of its sub-agents — the
// row whose SubagentInfo.ID is id — and nothing else of the turn (plan 026
// §3.10): the parent's turn goes on, and its model reads that the user stopped
// that child. Like Clocked it is optional and found by a type assertion, so
// Session itself does not change; Capabilities.SubagentCancel is what a client
// reads to offer the stop at all. The native session implements it.
//
// The contract:
//
//   - It waits on nothing: no turn, no provider call, no Publish or Flush. A
//     client may call it from the primary's own reader.
//   - Its outcome is event-only. nil says the stop was delivered, not what it
//     came to: the child's finished roster row does — cancelled, its Error
//     "stopped by the user" — unless the child had already ended its turn on
//     its own (it keeps that outcome) or the parent's own cancel or close
//     outranked the stop (cancelled with no such Error).
//   - It is idempotent: a second stop of a child still running returns nil and
//     changes nothing.
//   - ErrNoSuchSubagent, with nothing changed, for an id that never existed or
//     a child whose turn has ended. After a stop the caller itself sent, that
//     is the race with the child's own end: a client shows nothing for it (at
//     most "already finished"), never an error row.
type SubagentCanceller interface {
	CancelSubagent(id string) error
}

// ModelsRefresher is a session that can take up models funded while it runs
// (plan 034 §3.4, Q14, Q17): a native session reloads its model table — the
// providers.toml and models.toml of the directory it opened, and the ChatGPT
// plan's registration, model list and sign-in beside them — and offers what
// is funded now. Like SubagentCanceller it is optional and found by a type
// assertion; the native session implements it, an ACP session does not (its
// caller answers ModelsUnsupported for one).
//
// The contract:
//
//   - RefreshModels runs the reload now and answers with what it came to,
//     the list's revision after it, and — when nativeDir is not "" — whether
//     that is the directory the session reads (the home mismatch a client in
//     another CRAZE_HOME would otherwise not see). A reload that changes the
//     list publishes it as a StateDelta.Catalog before it returns.
//   - It also starts the age- and version-aware fetch of the ChatGPT plan's
//     list for an account signed in with plan usage: in the background, one
//     at a time (a call while one is in flight joins it), bounded by the
//     fetch's own timeout and by Close. A list it fetches is taken up by a
//     reload of its own, published the same way; the answer does not wait for
//     it.
//   - It waits on nothing but the local reload: the files' stat and, when
//     they changed, their reading — no network, no turn. It is idempotent:
//     a second call with nothing changed answers ModelsCurrent.
//   - A turn running when the files changed makes the answer ModelsPending:
//     the reload is taken up as the turn ends, before the next turn begins.
//   - It errors only for a session not started or closed.
type ModelsRefresher interface {
	RefreshModels(ctx context.Context, nativeDir string) (ModelsRefresh, error)
}

// ModelsRefresh is what one RefreshModels came to.
type ModelsRefresh struct {
	// Status is one of the Models* statuses.
	Status ModelsStatus
	// Revision is the revision of the list the session offers after the call
	// (Snapshot.CatalogRevision): a pending reload's is the list still
	// offered.
	Revision uint64
	// SameDir says whether the call's nativeDir is the directory the session
	// reads its models from (SameNativeDir: absolute and cleaned, and one
	// directory by the file system's identity where both exist); nil when the
	// call named none.
	SameDir *bool
}

// ModelsStatus is what a refresh of a session's models came to.
type ModelsStatus string

const (
	// ModelsApplied: the files had changed and the session offers what they
	// fund now, published as a StateDelta.Catalog.
	ModelsApplied ModelsStatus = "applied"
	// ModelsCurrent: nothing the session reads its models from had changed.
	ModelsCurrent ModelsStatus = "current"
	// ModelsPending: they had changed while a turn ran, or while a load
	// replayed; the session takes them up as that ends.
	ModelsPending ModelsStatus = "pending"
	// ModelsUnsupported: the session cannot take up models while it runs —
	// an ACP session — which the caller answers without asking it.
	ModelsUnsupported ModelsStatus = "unsupported"
	// ModelsFailed: the files could not be read as a model table; the list is
	// as it was, and the reason is journaled (value-free).
	ModelsFailed ModelsStatus = "failed"
)

// AsideTurn is one earlier question of a side conversation and the answer it
// got (plan 040 §3.3).
type AsideTurn struct{ Question, Answer string }

// AsideRequest is one side question (/btw, plan 040): Question, asked after
// the side conversation's earlier pairs in Prior, oldest first.
type AsideRequest struct {
	Question string
	Prior    []AsideTurn
}

// AsideUsage is what one side question spent, in tokens.
type AsideUsage struct{ Input, Output, CacheRead int64 }

// AsideResult is a side question's answer.
type AsideResult struct {
	// Text is the whole answer.
	Text string
	// Model is the display name of the model that answered; may be "".
	Model string
	// Usage is nil when the provider reports none (grok).
	Usage *AsideUsage
}

// Asider is the optional verb behind /btw (plan 040). Asides reports whether
// this session serves it now (the provider's bit: grok through x.ai/btw,
// native always); Aside answers one side question from the session's context,
// calling onDelta with each piece of a streamed answer (never for a provider
// that answers in one piece). onDelta must not block. Nothing is journaled,
// appended to history, or published on the session's event stream.
type Asider interface {
	Asides() bool
	Aside(ctx context.Context, req AsideRequest, onDelta func(string)) (AsideResult, error)
}

// SkillRescanner is a session that keeps its slash catalog's disk skills by a
// scan of its own (plan 043 P5): the live session, whose provider's skills are
// SKILL.md trees craze finds on disk. RescanSkills asks for a scan and returns
// at once: it takes one leaf mutex and waits on nothing else — no scan, no
// lock of the session's, no publish — so a caller may make it from anywhere,
// the engine's Attach included. What the scan finds is applied later, off the
// caller's goroutine, and published as a StateDelta.Slash only when the catalog
// changed. Like Asider it is optional and found by a type assertion; the native
// session has no disk skills of this kind (its skills are plugin rows) and does
// not implement it.
type SkillRescanner interface {
	RescanSkills()
}

// SlashCataloger is a session that publishes the slash catalog section (plan
// 043 P2, D5): Snapshot.Slash built at its install and StateDelta.Slash on
// every change of it — the live session and the native session, each true
// from the moment it is built, since each installs a catalog at Start. Its
// host says so as the session capability slashCatalog, which a client reads
// before it offers a `/` menu from the stream (the server's info document,
// internal/control). It is a fact of the session, not of its provider
// (agent.Capabilities, which TestEveryCapabilityIsOnTheWire forces onto every
// host's document): a session that is not one of craze's own publishes none.
// Like Asider it is optional and found by a type assertion, and
// PublishesSlashCatalog is asked rather than the assertion trusted alone, so
// a session whose catalog is a choice — the TUI's Stub, which publishes one
// only when a test or the fake host opts it in — answers for itself.
type SlashCataloger interface {
	PublishesSlashCatalog() bool
}

// EffortFactser is a session whose model list states every model's effort
// facts (plan 047 D2, P3): ModelInfo.Efforts, DefaultEffort and SwitchEffort
// on every row of Snapshot.Models and of every StateDelta.Catalog, a model
// with no effort control listing none — the native session, true from the
// moment it is built. Its host says so as the session capability
// effortFacts, and a client that reads it can show a model's levels before
// it is chosen; without it a row's empty facts mean nothing, and a client
// falls back to the current model's effort option alone. Like
// SlashCataloger it is a fact of the session, not of its provider: the TUI's
// Stub, which can name the native provider, states facts only when a test or
// the fake host opts it in, and PublishesEffortFacts is asked rather than
// the assertion trusted alone.
type EffortFactser interface {
	PublishesEffortFacts() bool
}

// WebSearcher is a session that may offer the web tools (plan 051 F.4.3):
// the native session. WebSearch answers whether websearch and webfetch were
// in this incarnation's tool list at Open — offered, whatever a consent card
// answered since — and known, false until Open has decided. Like
// EffortFactser it is optional and found by a type assertion: an ACP session
// does not implement it, and its info document carries no webSearch.
type WebSearcher interface {
	WebSearch() (offered, known bool)
}

// WebTallyFreezer is a session that keeps a turn's web tally (plan 051
// F.4.2): the native session. The engine's Close calls FreezeWebTally once,
// under its own lock, after it raised the admission fence and before it
// enqueues the synthetic closing ending of the turn it finds running —
// turnCurrent says it found one. The session publishes the tally a waiter on
// that turn must hold (the open window's, or the released prompt's while
// turnCurrent) through the log's outbox, ahead of the ending in the same
// FIFO, then counts nothing more: the close's cutoff.
//
// The engine's settlement calls RestateWebTally the same way, under its own
// lock and before it enqueues the turn's ended: the session publishes the
// released prompt window's tally once more, through the same outbox, so a
// waiter whose cursor fell after the release's restatement — in the gap
// before the settlement — still meets the count ahead of the ending. It
// freezes nothing.
//
// Both take only the session's own lock and the outbox's leaf, and never
// block or flush. Optional, found by a type assertion as ModelsRefresher is:
// a session without it is settled and closed as before.
type WebTallyFreezer interface {
	FreezeWebTally(turnCurrent bool)
	RestateWebTally()
}

// ErrAsideUnsupported is a side question to a session that has none: one
// whose agent turns out not to serve it (an older grok answering -32601).
var ErrAsideUnsupported = errors.New("agent: this session has no side questions")

// ErrAsideEmpty is a side question the model answered nothing to — no text,
// or a tool call instead of an answer.
var ErrAsideEmpty = errors.New("agent: the side question got no answer")

// ErrAsideNotReady is a side question to a session that cannot answer one
// now: not started, loading, or closed before the call began — a refusal, and
// nothing was asked. The engine answers it not_accepting.
var ErrAsideNotReady = errors.New("agent: the session cannot take a side question now")

// ErrAsideInterrupted is a side question the session had taken and its own
// shutdown then cut short: Close ran while it was being answered, whoever
// called it. It is context.Canceled (errors.Is holds), so the engine answers
// it aborted, reason context — the call was stopped, not refused — whatever
// the caller's own context says.
var ErrAsideInterrupted = fmt.Errorf("agent: the session closed while the side question was being answered: %w", context.Canceled)
