package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charliek/craze/internal/backend"
	"github.com/charliek/craze/internal/engine"
	"github.com/charliek/craze/internal/hostspawn"
	"github.com/charliek/craze/internal/protocol"
	"github.com/charliek/craze/internal/remote"
	"github.com/charliek/craze/internal/retired"
	"github.com/charliek/craze/internal/roster"
	"github.com/charliek/craze/internal/rundir"
	"github.com/charliek/craze/internal/version"
)

// session.create (plan 032 §3.10, P5): a new session in a directory, started
// in a host the hub spawns, and answered once it has started.
//
// # Params
//
// cwd (absolute, an existing directory), and optionally prompt, provider,
// model, effort, fast, permissionMode, requestId and — on a hub whose hosts
// take one (Creates.Title) — title. They are checked in two steps (C15r, r32
// 3b): their form first (creator.parse — the shape, an absolute cwd, cleaned,
// the requestId's syntax, the enums, the prompt's and the title's rules),
// which is all a repeat of a create needs before it is answered; and
// the world as it is now (creator.check — the cwd an existing directory, the
// provider known, the configured default read) only for a create that will
// spawn. The provider is the configured default when absent
// (Creates.DefaultProvider, read at this create), and none is bad_request.
// A retired default (plan 060 A2) is its successor, which the host is left to
// resolve from the same config file (createReq.hostDefault), so the session
// never saves it as the default and the file is never rewritten.
// The permission mode is a plain launch's: bypass, `--force`'s default —
// config.toml has no permission setting. Never an agent binary (SD-16): the
// host finds its own — CRAZE_AGENT_BIN is not in its environment (ChildEnv),
// so it is `[agents]` or PATH.
//
// The title (plan 043 D8, P9) is the session's name from its start: parse
// folds it through engine.NormalizeTitle — the one normalization craze serve
// --title and craze new --title run too, which makes it exactly the title the
// session will store and its index row hold — and refuses one that comes to
// nothing (empty, blank, nothing but runes the session's scrub drops)
// bad_request, so a client with no title omits it.
// The host is handed the normalized title (--title), seeds and pins it in its
// session before its engine is published — its first roster row has it — and
// writes it to the session index as the user's title once the session's id is
// known (engine's IndexOptions.Title). A hub whose hosts take none
// (Creates.Title false — a test's) serves none: its hello omits createTitle,
// and a create naming one is refused unknown_field, as a hub from before it
// refuses one.
//
// # A create, in order (hub.create)
//
//  1. A host is spawned through internal/hostspawn (StartCmd): `craze serve`
//     with --workspace, --provider and the settings asked for, --no-host-status,
//     and --request-id and --request-hash when the create has an id, which the
//     host writes into its registry entry; the environment contract's
//     environment (ChildEnv); its working directory the session's. Its ready
//     line is read (hostspawn.ReadReady). A host that does not start, or does
//     not answer ok, is unavailable, reason spawn_failed — the host
//     terminated (Settle, Terminate) and reaped once it exits; one stuck in
//     an uninterruptible wait through both graces is left as it is. A host
//     that cannot be started because this hub's own craze is gone from its
//     path — an upgrade removed it — is the same refusal in words that say
//     so and name this hub's pid to stop, and the hub serves on
//     (launchRefusal, plan 046 U1).
//  2. The hub dials it as a client of its own and attaches with when: ready
//     (remote.Session.Start), waiting for the session's start at most
//     createStartWait: a start that fails, or that takes longer, is
//     not_accepting, reason start_failed, data.cause the host's first error
//     line, and the hub stops that host — session.stop, then, its own child,
//     terminated (abandonHost). A host that cannot be dialled, or that goes
//     before its session is up, is spawn_failed, and stopped the same way.
//  3. A prompt, when there is one, is sent as the list's dispatch sends one
//     (internal/tui's runDispatch, over the same remote.Session): queued,
//     with the connection's first command id, waited for at most
//     createPromptWait. Taken is accepted; no answer — the deadline, or the
//     connection lost after it was sent — is unknown; anything else is the
//     session's refusal, refused, and the session runs on, idle.
//  4. The hub lets go of the connection — a detach, bounded, after a prompt
//     the session answered; closed at once after one whose answer was lost
//     or whose deadline passed (C15r, r32 2: a resend blocked behind a host
//     that stopped reading holds that connection's writer, which nothing
//     else must wait behind). Then the session's row is read from its host
//     on a connection of its own (freshRow), bounded by closing it, and the
//     result's roster row is judged fresh at that read — approximate only as
//     any roster row is (cut or dropped to its bounds).
//     A row that cannot be read leaves the result a success all the same,
//     its row built from the registry and approximate (X49): the session
//     exists, and its id must reach the client. The created host runs on, as
//     any detached host does: its own idle exit is its end. It persists its
//     provider as the next plain launch's default itself, just after its
//     start, as every new session's host does (owner decision 1, craze
//     serve's start) — so a create's answer can precede it (SF-117).
//
// A host the hub spawned is the hub's to clean up after (P11): its recorded
// agents are ended once it has gone (ownedHost), whether the create gave up
// on it or it died after the create answered — exactly once, for as long as
// the hub runs. A host a restarted hub joins is not its child, and gets no
// such watch.
//
// # Idempotency
//
// A requestId is kept with a hash of the create's normalized params
// (createHash; its title the normalized one, and an untitled create's hash
// exactly what it was before titles existed, so a create retried across the
// upgrade of its hub joins its session — plan 043 P1) — in memory
// (createTable: a create in flight never evicted, one done for createKeep, at
// most createKeepMax of them) and in the new host's registry entry. A request with the id of one in memory and the same
// hash joins it — its answer, whether it is done or not; another hash is
// bad_request, reason request_conflict. One the memory does not hold — this
// hub restarted since, or forgot it — is looked for in the registry
// (creator.registered), among the hosts of this hub's own namespace alone (a
// socket directly in its runtime directory: another CRAZE_HOME's hub's
// creates are its own, C15r, r32 3c): a live host whose entry carries the id
// and has a session is joined under the same contract (hub.join) — its start
// waited for at most createStartWait from the join, which answers at once
// for a session already started (R3-2): its row, its prompt unknown (this hub
// never saw the answer); a start that failed, or that does not end in time,
// is start_failed, and the hub stops that host. Another hash there is
// request_conflict too. The lookup must prove the absence it acts on (r32
// 3a): a registry that cannot be read, or a live host whose entry cannot be,
// refuses the create unavailable, reason host_unreachable, rather than spawn
// a second session. A retry after the created session has ended finds
// nothing, and creates another.
//
// A create runs on a goroutine of its own (creator.run): a waiter that goes
// away does not cancel it. A create in flight keeps the hub from its idle
// exit (lifecycle.creates); more than createsMax at once is unavailable,
// reason busy. The teardown gives the creates in flight its own bound
// (teardownBound) and then cuts them (creator.cut): their waiters see the
// connection close, and a host already started runs on, its requestId
// intact.

// Creates is what session.create needs (Options.Creates): the CLI's view of
// the config file and the providers, so the hub imports neither. nil is a
// hub that creates nothing — its hello says sessionCreate false, and
// session.create is refused unsupported.
type Creates struct {
	// DefaultProvider is the provider a create that names none starts: the
	// config file's, read at each create; "" for none, which refuses it.
	DefaultProvider func() string
	// KnownProvider says a provider id names one this build can start.
	KnownProvider func(string) bool
	// Options is sessions.createOptions' answer (options.go; plan 036 §3.4):
	// the providers with their availability, the default provider and the
	// recent directories, computed afresh at each call, its trouble said
	// through logf — the hub's own log. nil is a hub that does not serve the
	// method: its hello omits createOptions, and the method is refused
	// unsupported.
	Options func(logf func(string, ...any)) protocol.CreateOptionsResult
	// Saved is sessions.saved's answer (saved.go; plan 046 B2): the saved
	// sessions of this hub's own session index that no running host serves,
	// as q keeps them — q held to the method's form already (its workspace
	// absolute and cleaned, its limit in range, the default filled in) —
	// computed afresh at each call, its trouble said through logf, the hub's
	// own log; or the refusal that answers the call instead. nil is a hub
	// that does not serve the method: it refuses it unsupported, reason
	// unsupported.
	Saved func(q protocol.SavedParams, logf func(string, ...any)) (protocol.SavedResult, *protocol.Error)
	// Reopen resolves session.reopen's id (reopen.go; plan 046 B3) against
	// this hub's own session index, read afresh at each call: the session to
	// ensure is running (Reopening), or the refusal that answers the reopen
	// instead — unknown_session for an id no row has — its trouble said
	// through logf, the hub's own log. It stats nothing: the spawn path
	// checks the world (Reopening.Runnable), a join does not. nil is a hub
	// that does not serve the method: it refuses it unsupported, reason
	// unsupported, and its hello omits reopen, which a hub says only when it
	// serves sessions.saved too (Saved).
	Reopen func(id string, logf func(string, ...any)) (Reopening, *protocol.Error)
	// Title says the hosts this hub spawns take a title (craze serve --title,
	// hostspawn.Spec.Title; plan 043 D8): its hello says createTitle, and a
	// create may name one. Every craze hub's are (internal/cli's hubCreates);
	// false is a test's hub whose hosts may not — its hello omits createTitle
	// and a create naming a title is refused unknown_field, exactly as a hub
	// from before titles refuses one, so a client's older-hub path can be
	// driven against the real hub.
	Title bool
	// WebSearch says the hosts this hub spawns apply the web search choice a
	// session's row records (sessions.Row.WebSearch) when they load it — the
	// craze serve --load of a craze with plan 051 F.3: its hello says
	// reopenWebSearch beside reopen, and a client reopening a session that
	// records one needs it (ReopenNeed; C6 review F1). Every craze hub's are
	// (internal/cli's hubCreates); false is a hub whose hosts may not — a
	// test's, standing for a hub from before the record, which a client
	// reports rather than reopening the session without its choice.
	WebSearch bool
}

// HostCommand builds a created session's host command, `craze serve …`, from
// argv (its first word "serve"). nil — production — is hostspawn.Command
// (os.Executable() re-executed); in a test binary nil is no host at all (the
// create is refused spawn_failed), and a test that creates installs its own:
// a test binary never runs itself as a host by accident. The create sets the
// rest: its environment (from cmd.Env, or this process's own, through
// ChildEnv), its working directory, its session, stdio and ready pipe.
var HostCommand func(argv []string) (*exec.Cmd, error)

// errNoHostCommand is a create in a test binary that has not installed
// HostCommand.
var errNoHostCommand = errors.New("hub: no session host in a test binary unless the test installs hub.HostCommand")

// session.create's bounds: variables only so a test can change them (never in
// parallel).
var (
	// createStartWait bounds a session's start, from its attach — the list's
	// dispatch bound — and a joined create's wait, from the join.
	createStartWait = 60 * time.Second
	// createPromptWait bounds the first prompt's answer: the command gate's
	// deadline (internal/tui's gateDeadline).
	createPromptWait = 15 * time.Second
	// createDialWait bounds the dial and hello of a created host.
	createDialWait = 5 * time.Second
	// createStopWait bounds the session.stop sent to a host the hub gives
	// up on, its dial included.
	createStopWait = 2 * time.Second
	// createReadWait bounds the read of a created session's row.
	createReadWait = 2 * time.Second
	// createDetachWait bounds the detach once a create is done.
	createDetachWait = 3 * time.Second
	// createJoinWait bounds the wait for one of a create's own goroutines
	// once its connection is closed (the prompt's, the stream's drain).
	createJoinWait = time.Second
	// createsMax is how many creates may be in flight at once.
	createsMax = 16
	// createCutGrace is the grace a host this hub spawned is given, once the
	// hub is closing, between SIGTERM and SIGKILL (and again for its reap):
	// the teardown waits for that ending (createCleanupWait), which must fit.
	createCutGrace = time.Second
	// createCleanupWait bounds the teardown's wait, after its cut, for the
	// creates whose host was launched to be done with it (creator.launches).
	createCleanupWait = 3 * time.Second
	// createKeep is how long a done create's answer is kept for its
	// requestId; createKeepMax how many are.
	createKeep    = 10 * time.Minute
	createKeepMax = 256
)

// createClient is who the hub says it is to a host it created.
var createClient = protocol.ClientInfo{Kind: "hub", Name: "craze hub create", Version: version.Version}

// createCommandID is the command id the first prompt goes with: the first of
// the hub's own connection to the host.
const createCommandID = "1"

// creator is the hub's session.create: its options, its table of creates by
// requestId, and the teardown's cut.
type creator struct {
	h *hub
	o Creates

	// ctx is every create's, cancelled at the teardown's cut; cut is closed
	// with it, for the waiters.
	ctx    context.Context
	cancel context.CancelFunc
	cut    chan struct{}
	once   sync.Once
	// cutting is set as the cut begins, before ctx is cancelled: an answer
	// published from then on is the cut's own doing, never delivered (wait).
	// pubMu orders it with each publication (run), so an answer is either
	// published before the cut began or marked as after it — never sampled
	// before and published after (X80, r53). It is held only for that, never
	// across I/O, unlike mu.
	pubMu   sync.Mutex
	cutting bool

	mu    sync.Mutex
	calls map[string]*createCall

	// retiredOnce is the retired default provider's log line: said once per
	// hub start, at the first create that resolves it (check).
	retiredOnce sync.Once

	// launches counts the creates whose launch is reserved (launch) and that
	// are not yet done with its host — the start still running, or the host
	// still to be ended, settled or handed on by its create — each Added
	// under the lifecycle lock, so never once the hub is closing: what the
	// teardown waits for after its cut, within its cleanup wait, so that a
	// host it cut, or one whose start returned after the closing, is ended
	// and reaped before Run returns when that completes within the wait (r43
	// 5, r45 F2; bounded cleanup, X66).
	launches sync.WaitGroup
}

func newCreator(h *hub, o Creates) *creator {
	ctx, cancel := context.WithCancel(context.Background())
	return &creator{h: h, o: o, ctx: ctx, cancel: cancel, cut: make(chan struct{}), calls: map[string]*createCall{}}
}

// stop is the teardown's cut: every create still in flight stops waiting —
// a host already started is left as it is, one launched but not yet ready is
// ended (notReady), and none is launched any more (stopping) — and every
// waiter stops waiting for it.
func (cr *creator) stop() {
	cr.once.Do(func() {
		cr.pubMu.Lock()
		cr.cutting = true
		cr.pubMu.Unlock()
		cr.cancel()
		close(cr.cut)
	})
}

// createCall is one create: in flight until done is closed, then its answer.
// Every request carrying its requestId with the same params joins it.
type createCall struct {
	id, hash string
	done     chan struct{}
	// ans is the answer, written before done is closed; at, finished under
	// the creator's lock, when it was.
	ans      createAnswer
	at       time.Time
	finished bool
	// afterCut says ans was published once the teardown's cut had begun:
	// written before done is closed, like ans.
	afterCut bool
}

// createAnswer is a create's answer: its result, or its refusal.
type createAnswer struct {
	res *protocol.CreateResult
	// reopened is a reopen's result (reopen.go), which runs through the same
	// call machinery; nil for a create's.
	reopened *protocol.ReopenResult
	err      *protocol.Error
}

// wait is a waiter's wait for c: its answer, or false once the teardown has
// cut it — the waiter's connection closes unanswered. An answer published
// after the cut began is the cut's (a create it cancelled answering
// closing), so it is not delivered either, whichever the waiter sees first:
// the cut cancels the creates before it closes cut, and a create cancelled
// on a slow machine can publish before either is seen (X80).
func (c *createCall) wait(cut <-chan struct{}) (createAnswer, bool) {
	select {
	case <-c.done:
	case <-cut:
		select {
		case <-c.done:
		default:
			return createAnswer{}, false
		}
	}
	if c.afterCut {
		return createAnswer{}, false
	}
	return c.ans, true
}

// create answers session.create (the file's comment) on the connection's own
// goroutine, which waits for the create's answer — the create itself runs on
// its own (creator.run), so a waiter that goes does not cancel it.
func (c *conn) create(req *request) bool {
	cr := c.s.h.cr
	if cr == nil {
		return c.replyErr(req.id, refused(protocol.CodeUnsupported, protocol.ReasonUnsupported,
			"%s is not served by this hub: it has no way to start a session's host", req.method))
	}
	p, perr := cr.parse(req.params)
	if perr != nil {
		return c.replyErr(req.id, perr)
	}
	call, perr := cr.admit(p)
	if perr != nil {
		return c.replyErr(req.id, perr)
	}
	ans, ok := call.wait(cr.cut)
	if !ok {
		return false
	}
	if ans.err != nil {
		return c.replyErr(req.id, ans.err)
	}
	return c.reply(req.id, ans.res)
}

// ------------------------------------------------------------------ params

// createReq is one create's params, normalized: the cwd cleaned, the
// permission mode settled (bypass when absent), the provider as the client
// sent it ("" for none) beside the one it resolves to, and their hash.
//
// hostDefault says the host resolves that provider itself, given none on its
// command line: a create that named none, on a configured default that is a
// retired id, whose successor provider is (check; plan 060 A2). Named on the
// host's command line, the successor would be a choice, which a new session
// saves as the next plain craze's default — rewriting config.toml from the
// retired id. Left to the host, it reads the same config file (CRAZE_PROVIDER
// is not in its environment: ChildEnv) and resolves the retired id to the same
// successor, as the fallback it is, which is never saved. A file edited
// between this check and the host's start is read as it is then.
type createReq struct {
	p           protocol.CreateParams
	provider    string
	hostDefault bool
	hash        string
}

// createMembers is every member session.create's params may carry; and
// createTitleMember, the one only a hub whose hosts take a title knows
// (Creates.Title).
var createMembers = []string{"cwd", "prompt", "provider", "model", "effort", "fast", "permissionMode", "requestId"}

const createTitleMember = "title"

// parse holds raw to session.create's params' form — the schema's rules, and
// the hub's own: a prompt that is not blank, no control character in a value
// that becomes an argument — and normalizes them (the cwd cleaned, the
// permission mode settled) and hashes them: bad_request otherwise, reason
// unknown_field for a member it does not define. It reads nothing of the
// world: check does, for a create that will spawn.
func (cr *creator) parse(raw json.RawMessage) (createReq, *protocol.Error) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || string(b) == "null" {
		return createReq{}, badParams("params.cwd is required: the session's directory")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return createReq{}, badParams("params must be an object")
	}
	var unknown []string
	for k := range m {
		if !slices.Contains(createMembers, k) && (k != createTitleMember || !cr.o.Title) {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return createReq{}, &protocol.Error{Code: protocol.RPCInvalidParams, Message: "unknown field params." + unknown[0],
			Data: protocol.ErrorData{Code: protocol.CodeBadRequest, Reason: protocol.ReasonUnknownField}}
	}
	var q protocol.CreateParams
	str := func(key string, dst *string, maxChars int, required bool) *protocol.Error {
		v, ok := m[key]
		if !ok {
			if required {
				return badParams("params.%s is required", key)
			}
			return nil
		}
		if string(bytes.TrimSpace(v)) == "null" || json.Unmarshal(v, dst) != nil {
			return badParams("params.%s must be a string", key)
		}
		switch {
		case *dst == "":
			return badParams("params.%s must not be empty", key)
		case maxChars > 0 && utf8.RuneCountInString(*dst) > maxChars:
			return badParams("params.%s is longer than %d characters", key, maxChars)
		}
		return nil
	}
	for _, f := range []struct {
		key      string
		dst      *string
		max      int
		required bool
	}{
		{"cwd", &q.Cwd, 4096, true},
		{"prompt", &q.Prompt, 0, false},
		{"provider", &q.Provider, 64, false},
		{"model", &q.Model, 256, false},
		{"effort", &q.Effort, 64, false},
		{"requestId", &q.RequestID, 0, false},
		// No cap of its own: NormalizeTitle cuts it to 120 runes below, as
		// /rename does, rather than refuse a long one; the line limit bounds
		// what arrives.
		{createTitleMember, &q.Title, 0, false},
	} {
		if perr := str(f.key, f.dst, f.max, f.required); perr != nil {
			return createReq{}, perr
		}
	}
	if v, ok := m["fast"]; ok {
		var fast bool
		if string(bytes.TrimSpace(v)) == "null" || json.Unmarshal(v, &fast) != nil {
			return createReq{}, badParams("params.fast must be true or false")
		}
		q.Fast = &fast
	}
	if v, ok := m["permissionMode"]; ok {
		var mode string
		if json.Unmarshal(v, &mode) != nil || !slices.Contains(protocol.PermissionModes(), protocol.PermissionMode(mode)) {
			return createReq{}, badParams("params.permissionMode must be bypass or prompt")
		}
		q.PermissionMode = protocol.PermissionMode(mode)
	}
	if q.PermissionMode == "" {
		q.PermissionMode = protocol.PermissionBypass
	}
	if q.RequestID != "" && !protocol.ValidRequestID(q.RequestID) {
		return createReq{}, badParams("params.requestId must be 1-%d of [A-Za-z0-9._-]", protocol.RequestIDMax)
	}
	if !filepath.IsAbs(q.Cwd) {
		return createReq{}, badParams("params.cwd %q is not an absolute path", q.Cwd)
	}
	q.Cwd = filepath.Clean(q.Cwd)
	if strings.TrimSpace(q.Prompt) == "" && q.Prompt != "" {
		return createReq{}, badParams("params.prompt is blank: send none instead")
	}
	if q.Title != "" {
		// The one normalization (plan 043 P9), before the hash: two creates
		// whose titles normalize the same are the same create. A title that
		// normalizes to nothing was sent and asks for nothing craze can give —
		// refused, never taken as none ("" itself is refused above).
		if q.Title = engine.NormalizeTitle(q.Title); q.Title == "" {
			return createReq{}, badParams("params.title is blank once normalized: send none instead")
		}
	}
	for _, f := range []struct{ key, v string }{{"cwd", q.Cwd}, {"provider", q.Provider}, {"model", q.Model}, {"effort", q.Effort}} {
		if strings.ContainsFunc(f.v, unicode.IsControl) {
			return createReq{}, badParams("params.%s holds a control character", f.key)
		}
	}
	return createReq{p: q, hash: createHash(q)}, nil
}

// check holds a create that will spawn to the world as it is now (the file's
// comment, "Params"): its cwd an existing directory, its provider one this
// build can start — the configured default, read now, when it names none —
// which it resolves into p. bad_request otherwise.
func (cr *creator) check(p *createReq) *protocol.Error {
	q := p.p
	if st, err := os.Stat(q.Cwd); err != nil || !st.IsDir() {
		why := "is not a directory"
		if errors.Is(err, fs.ErrNotExist) {
			why = "does not exist"
		}
		return badParams("params.cwd %s %s", q.Cwd, why)
	}
	provider := q.Provider
	if provider == "" {
		provider = strings.TrimSpace(cr.o.DefaultProvider())
		if provider == "" {
			return badParams("params.provider is required: this hub has no default provider (config.toml's provider)")
		}
		if r, ok := retired.Lookup(provider); ok && cr.o.KnownProvider(r.Successor) {
			// A retired default resolves to its successor (plan 060 A2),
			// said once in the hub's log per start, the config file left as
			// it is: the host resolves it too (hostDefault), and saves
			// nothing.
			cr.retiredOnce.Do(func() {
				cr.h.logf("craze: %s", retired.Warning(provider, "config.toml"))
			})
			provider = r.Successor
			p.hostDefault = true
		} else if !cr.o.KnownProvider(provider) {
			return badParams("the default provider %q (config.toml's provider) is not one this craze can start", provider)
		}
	} else if !cr.o.KnownProvider(provider) {
		// A retired id is refused like any other, with its note after (plan
		// 060 A2): a create that names one asked for it on purpose.
		if note := retired.Note(provider); note != "" {
			return badParams("params.provider %q is not a provider this craze can start; %s", provider, note)
		}
		return badParams("params.provider %q is not a provider this craze can start", provider)
	}
	p.provider = provider
	return nil
}

// createHash is a create's identity for its requestId: a hash of its
// normalized params — what the client asked for, so the provider as it was
// sent ("" for the default, whatever the config says by the time it is
// retried) — as "sha256:<hex>".
//
// The title (plan 043 P1) is its normalized form, the LAST member and omitted
// when there is none, so an untitled create's key is byte for byte the key
// every hub before titles hashed: a create a hub of that build started — its
// host's registry entry carrying that hash (--request-hash) — and retried
// under the same requestId through this hub, after an upgrade, is joined, not
// refused request_conflict. TestCreateHashOfAnUntitledCreateIsTheLegacyHash
// pins hashes computed by the code before it.
func createHash(q protocol.CreateParams) string {
	key := struct {
		Cwd            string                  `json:"cwd"`
		Prompt         string                  `json:"prompt"`
		Provider       string                  `json:"provider"`
		Model          string                  `json:"model"`
		Effort         string                  `json:"effort"`
		Fast           *bool                   `json:"fast"`
		PermissionMode protocol.PermissionMode `json:"permissionMode"`
		Title          string                  `json:"title,omitempty"`
	}{q.Cwd, q.Prompt, q.Provider, q.Model, q.Effort, q.Fast, q.PermissionMode, q.Title}
	b, _ := json.Marshal(key) // nothing in it fails to encode
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// --------------------------------------------------------------- the table

// admit finds p's create or starts it (the file's comment, "Idempotency"):
// the call to wait on, or the refusal — request_conflict, busy, closing, or a
// registry that cannot prove the id unused. The id is looked up first — the
// memory, then the registry — so a repeat is answered whatever the world has
// become since (r32 3b). A new create — or a join of a host a previous hub
// created — is reserved under the table's lock: counted in flight
// (lifecycle.beginCreate) and kept under its id, so a concurrent repeat joins
// this one execution; then it runs on a goroutine of its own, where a new
// create's check of the world comes first (createCheck), outside the lock
// (r38 4): a workspace whose stat stalls — a network mount — holds its own
// create alone, never the table, a cached answer or another create. Its
// failure is the create's answer, kept like any other and freeing its slot as
// any other does. A check that never returns keeps its create in flight until
// it does; its waiter is answered by its own deadline (craze new's). A
// teardown cuts it as it cuts any create — its waiter's connection closes —
// but a stalled stat cannot be interrupted and outlives the teardown's
// goroutine; what it can no longer do is launch anything (r41 4): a check
// that returns once the hub is closing, or once the teardown has cut its
// create, answers closing and spawns nothing (stopping).
func (cr *creator) admit(p createReq) (*createCall, *protocol.Error) {
	cr.mu.Lock()
	defer cr.mu.Unlock()
	cr.evictLocked(time.Now())
	id := p.p.RequestID
	if id != "" {
		if c := cr.calls[id]; c != nil {
			if c.hash != p.hash {
				return nil, conflict(id)
			}
			cr.h.logf("session.create %s: joined the create in flight or done", id)
			return c, nil
		}
		e, ok, perr := cr.registered(id)
		if perr != nil {
			return nil, perr
		}
		if ok {
			if e.RequestHash != p.hash {
				return nil, conflict(id)
			}
			if perr := cr.h.life.beginCreate(); perr != nil {
				return nil, perr
			}
			c := cr.newCallLocked(id, p.hash)
			cr.h.logf("session.create %s: joining host %s (pid %d), which a create of that id started", id, e.HostID, e.PID)
			go cr.run(c, func(ctx context.Context) createAnswer { return cr.h.join(ctx, id, e) })
			return c, nil
		}
	}
	if perr := cr.h.life.beginCreate(); perr != nil {
		return nil, perr
	}
	c := cr.newCallLocked(id, p.hash)
	go cr.run(c, func(ctx context.Context) createAnswer {
		if perr := createCheck(cr, &p); perr != nil {
			return createRefusal(perr)
		}
		if cr.stopping() {
			return createRefusal(closingErr())
		}
		createLaunching(cr.h)
		return cr.h.create(ctx, p)
	})
	return c, nil
}

// createLaunching runs between a create's last stopping check and its launch
// (launch, which decides again under the lifecycle lock): a no-op, and a
// test's seam to close the hub in that instant (never in parallel).
var createLaunching = func(*hub) {}

// stopping reports whether no create may launch a host any more: the hub has
// decided to close (its lifecycle's closing), or its teardown has cut the
// creates in flight (stop, which cancels ctx).
func (cr *creator) stopping() bool {
	return cr.ctx.Err() != nil || cr.h.life.isClosing()
}

// createCheck is a new create's check of the world (creator.check): a seam a
// test gates to hold one create's check while others go on (never in
// parallel).
var createCheck = (*creator).check

// conflict is a requestId reused with other params.
func conflict(id string) *protocol.Error {
	return refused(protocol.CodeBadRequest, protocol.ReasonRequestConflict,
		"requestId %s was used already for a create with other params", id)
}

// registered is the live host a create of requestId id started, from the
// registry (hostsScan: rundir.HostsScan, which sweeps the dead and names the
// live hosts whose entries it cannot read): one of this hub's own namespace —
// its socket directly in the hub's runtime directory, where every host of
// this CRAZE_HOME binds (r32 3c) — whose entry carries the id and names its
// session; a host that names none yet is between its bind and its identity,
// and its spawner gone (this hub's memory has no create of that id), it stops
// itself at its ready line. The newest when, against every spawner's rule,
// there are several. Its absence must be proven (r32 3a): a registry that
// cannot be read, or a live host whose entry cannot be — which may be the
// one — refuses the create unavailable, reason host_unreachable.
func (cr *creator) registered(id string) (rundir.Entry, bool, *protocol.Error) {
	entries, perr := cr.h.liveHosts("session.create "+id, "a create of requestId "+id+" started a session already")
	if perr != nil {
		return rundir.Entry{}, false, perr
	}
	own := filepath.Dir(cr.h.sock)
	var found rundir.Entry
	ok := false
	for _, e := range entries {
		if e.RequestID != id || e.CrazeSessionID == "" || filepath.Dir(e.Socket) != own {
			continue
		}
		if !ok || e.StartedAt.After(found.StartedAt) {
			found, ok = e, true
		}
	}
	return found, ok, nil
}

// liveHosts is the registry's live hosts (hostsScan), read by a search whose
// miss must be proven — a create's requestId (registered), a reopen's holder
// (reopening.scan): a registry that cannot be read, or a live host's entry in
// it (which may be the one sought), is unavailable, reason host_unreachable,
// since whether sought cannot be known; tag names the search in the log.
func (h *hub) liveHosts(tag, sought string) ([]rundir.Entry, *protocol.Error) {
	entries, unreadable, err := hostsScan(h.o.Env)
	if err != nil {
		h.logf("%s: the registry cannot be read (%v): refused", tag, err)
		return nil, refused(protocol.CodeUnavailable, protocol.ReasonHostUnreachable,
			"the registry of session hosts cannot be read, so whether %s cannot be known: try again", sought)
	}
	if len(unreadable) > 0 {
		h.logf("%s: the registry entries of live hosts %v cannot be read: refused", tag, unreadable)
		return nil, refused(protocol.CodeUnavailable, protocol.ReasonHostUnreachable,
			"the registry entry of a live session host cannot be read, so whether %s cannot be known: try again", sought)
	}
	return entries, nil
}

// newCallLocked is a create in flight, kept under its requestId when it has
// one.
func (cr *creator) newCallLocked(id, hash string) *createCall {
	c := &createCall{id: id, hash: hash, done: make(chan struct{})}
	if id != "" {
		cr.calls[id] = c
	}
	return c
}

// evictLocked forgets the done creates kept past createKeep, then the oldest
// of those past createKeepMax. A create in flight is never forgotten.
func (cr *creator) evictLocked(now time.Time) {
	var done []*createCall
	for id, c := range cr.calls {
		switch {
		case !c.finished:
		case now.Sub(c.at) > createKeep:
			delete(cr.calls, id)
		default:
			done = append(done, c)
		}
	}
	if len(done) <= createKeepMax {
		return
	}
	slices.SortFunc(done, func(a, b *createCall) int { return a.at.Compare(b.at) })
	for _, c := range done[:len(done)-createKeepMax] {
		delete(cr.calls, c.id)
	}
}

// run runs one create (fn) as in flight, and answers its waiters — once it
// is no longer counted in flight, so a waiter that has its answer can be
// sure the create's slot is free again (busy).
func (cr *creator) run(c *createCall, fn func(context.Context) createAnswer) {
	c.ans = fn(cr.ctx)
	cr.mu.Lock()
	c.at, c.finished = time.Now(), true
	// The cap holds as each answer is kept, not only at the next admission
	// (r32 5): sixteen finishing together never leave more than it.
	cr.evictLocked(c.at)
	cr.mu.Unlock()
	cr.h.life.endCreate()
	cr.publish(c)
}

// publish closes c.done, marking the answer as after the cut when the cut
// began first (wait): under pubMu, so the mark is the one true when done
// closes (X80, r53).
func (cr *creator) publish(c *createCall) {
	cr.pubMu.Lock()
	defer cr.pubMu.Unlock()
	c.afterCut = cr.cutting
	close(c.done)
}

// ------------------------------------------------------------- the create

// create is one create, from the spawn to the answer (the file's comment).
func (h *hub) create(ctx context.Context, p createReq) createAnswer {
	q := p.p
	tag := "session.create"
	if q.RequestID != "" {
		tag += " " + q.RequestID
	}
	dir, err := rundir.HostLogDir(h.o.Env)
	if err != nil {
		h.logf("%s: the host logs' directory: %v", tag, err)
		return createRefusal(spawnFailed("the session host cannot be started: the host logs' directory cannot be used"))
	}
	hostID := rundir.NewHostID()
	logPath := filepath.Join(dir, hostID+".log")
	// HubPID: the host inherits this hub's login session, so a start it words
	// for macOS's login session names this hub as the one to stop (plan 035
	// P3).
	// Title: the normalized one parse settled (plan 043 D8), which the host
	// normalizes again to the same title (engine.NormalizeTitle is
	// idempotent) and seeds before its engine is published.
	// Provider: none for a retired default, which the host resolves from the
	// same config file as the fallback it is (createReq.hostDefault).
	provider := p.provider
	if p.hostDefault {
		provider = ""
	}
	spec := hostspawn.Spec{HostID: hostID, Log: logPath, Workspace: q.Cwd, Provider: provider, Model: q.Model,
		Effort: q.Effort, Fast: q.Fast, NoForce: q.PermissionMode == protocol.PermissionPrompt, NoHostStatus: true,
		HubPID: h.pid, Title: q.Title}
	if q.RequestID != "" {
		spec.RequestID, spec.RequestHash = q.RequestID, p.hash
	}
	host, line, refusal := h.launchReady(ctx, tag, spec, q.Cwd, "a "+p.provider+" session")
	if refusal != nil {
		return createRefusal(refusal)
	}
	defer h.cr.launches.Done()
	if !line.OK {
		// The host said why itself and is exiting: the grace to, and ended if
		// it takes longer. A new session is never another host's (held).
		host.settle()
		why := strings.TrimPrefix(strings.TrimPrefix(line.Error, "craze serve: "), "craze: ")
		h.logf("%s: host %s could not start: %s", tag, hostID, line.Error)
		return createRefusal(spawnFailed("the session host could not start: %s", firstLine(why)))
	}
	if line.HostID != hostID {
		host.terminate()
		h.logf("%s: host %s's ready line names host %q", tag, hostID, line.HostID)
		return createRefusal(spawnFailed("the session host answered for another host"))
	}
	at, refusal := h.startSpawned(ctx, tag, host, line, q.Prompt, createStartWait, time.Time{})
	if refusal != nil {
		return createRefusal(refusal)
	}
	row := h.createdRow(ctx, tag, hostID, line, host.child.PID(), at.version)
	h.logf("%s: host %s serving session %s, started; prompt %s", tag, hostID, line.CrazeSessionID, at.prompt)
	return createAnswer{res: &protocol.CreateResult{Session: row, Prompt: at.prompt, PromptError: at.promptErr}}
}

// startSpawned is the start of host, which this hub spawned and whose ready
// line (line) is ok and names it: its session dialled and attended (attend)
// within bound from the dial's end — cut to until when that comes first, the
// dial bounded by it too (startWindow; zero for none) — prompt sent once it is
// up, when there is one — and what that came to; or the refusal that answers
// instead: closing for a start the teardown cut, and on any other failure the
// host stopped (abandonHost), as a spawner stops its own. A create's start
// (bound createStartWait, no until) and a reopen's spawn's (reopenStartWait,
// until the reopen's own deadline) alike.
func (h *hub) startSpawned(ctx context.Context, tag string, host *ownedHost, line hostspawn.ReadyLine, prompt string, bound time.Duration, until time.Time) (attendance, *protocol.Error) {
	dctx, cancel := ctxUntil(ctx, until)
	sess, err := createDial(dctx, line.Socket, line.CrazeSessionID)
	cancel()
	if err != nil {
		h.logf("%s: host %s cannot be dialled: %v", tag, line.HostID, err)
		if ctx.Err() != nil {
			return attendance{}, closingErr()
		}
		h.abandonHost(host, line.Socket, line.CrazeSessionID)
		return attendance{}, spawnFailed("the session host cannot be reached")
	}
	deadline, within := startWindow(bound, until)
	at := h.attend(ctx, sess, prompt, deadline, within)
	switch at.kind {
	case attendCut:
		return at, closingErr()
	case attendStartFailed, attendStartTimeout:
		h.logf("%s: host %s: the session did not start: %s; stopping it", tag, line.HostID, at.cause)
		h.abandonHost(host, line.Socket, line.CrazeSessionID)
		return at, startFailed(at)
	case attendLost, attendClosing:
		h.logf("%s: host %s went before its session started: %v; stopping it", tag, line.HostID, at.err)
		h.abandonHost(host, line.Socket, line.CrazeSessionID)
		return at, spawnFailed("the session host went before its session started")
	}
	return at, nil
}

// ctxUntil is ctx bounded by until too, when until is set: a start's dial
// within a reopen's deadline (startSpawned, reopening.join).
func ctxUntil(ctx context.Context, until time.Time) (context.Context, context.CancelFunc) {
	if until.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, until)
}

// startWindow is a start's deadline from now — bound, or until when that
// comes first (zero: none) — and the bound a start past it is said not to
// have started within: bound itself, or what was left of until, to the
// second (to the millisecond under a second), 0 once until has passed.
func startWindow(bound time.Duration, until time.Time) (time.Time, time.Duration) {
	deadline := time.Now().Add(bound)
	if until.IsZero() || !until.Before(deadline) {
		return deadline, bound
	}
	left := max(0, time.Until(until))
	if left >= time.Second {
		left = left.Round(time.Second)
	} else {
		left = left.Round(time.Millisecond)
	}
	return until, left
}

// join is a create of requestId id that a previous hub started (the file's
// comment, "Idempotency"), its host e, from the registry: its start waited
// for at most createStartWait from now — at once for a session that has
// started already — and answered as the create would have, its prompt
// unknown. A start that failed, or that does not end in time, stops the
// host: session.stop — it is not this hub's child, so nothing more.
func (h *hub) join(ctx context.Context, id string, e rundir.Entry) createAnswer {
	tag := "session.create " + id
	sess, err := createDial(ctx, e.Socket, e.CrazeSessionID)
	if err != nil {
		h.logf("%s: host %s cannot be dialled: %v", tag, e.HostID, err)
		if ctx.Err() != nil {
			return createRefusal(closingErr())
		}
		return createRefusal(refused(protocol.CodeUnavailable, protocol.ReasonHostUnreachable,
			"the session a create of requestId %s started cannot be reached", id))
	}
	at := h.attend(ctx, sess, "", time.Now().Add(createStartWait), createStartWait)
	switch at.kind {
	case attendCut:
		return createRefusal(closingErr())
	case attendStartFailed, attendStartTimeout:
		h.logf("%s: host %s: the session did not start: %s; stopping it", tag, e.HostID, at.cause)
		if err := stopCreated(e.Socket, e.CrazeSessionID); err != nil {
			h.logf("%s: host %s: session.stop: %v", tag, e.HostID, err)
		}
		return createRefusal(startFailed(at))
	case attendLost, attendClosing:
		h.logf("%s: host %s went before its session started: %v", tag, e.HostID, at.err)
		return createRefusal(refused(protocol.CodeUnavailable, protocol.ReasonHostUnreachable,
			"the session a create of requestId %s started went before it started", id))
	}
	line := hostspawn.ReadyLine{OK: true, HostID: e.HostID, Socket: e.Socket, CrazeSessionID: e.CrazeSessionID}
	row := h.createdRow(ctx, tag, e.HostID, line, e.PID, at.version)
	h.logf("%s: host %s serving session %s, started; joined", tag, e.HostID, e.CrazeSessionID)
	return createAnswer{res: &protocol.CreateResult{Session: row, Prompt: protocol.CreatePromptUnknown,
		PromptError: "the create was answered by another hub, which this one never heard from"}}
}

// launchReady launches spec's host (craze serve, hostspawn.Args) in dir, its
// working directory — in the environment contract's environment (ChildEnv),
// through the launch's reservation (creator.launch) — and reads its ready
// line (hostspawn.ReadReady): the host and its line, for a caller that drops
// the reservation (h.cr.launches.Done) once it is done with the host; or the
// refusal that answers the launch, the reservation already dropped — a
// command that cannot be built or started (launchRefusal: the hub's craze
// gone from its path among them), a hub closing, and a host that gave no
// usable line (notReady: ended and reaped). what says what the host is for,
// in the hub's log.
func (h *hub) launchReady(ctx context.Context, tag string, spec hostspawn.Spec, dir, what string) (*ownedHost, hostspawn.ReadyLine, *protocol.Error) {
	cmd, err := hostCommand(hostspawn.Args(spec))
	if err != nil {
		h.logf("%s: %v", tag, err)
		return nil, hostspawn.ReadyLine{}, spawnFailed("the session host cannot be started: %v", err)
	}
	environ := cmd.Env
	if environ == nil {
		environ = os.Environ()
	}
	wd, _ := os.Getwd()
	cmd.Env = ChildEnv(environ, wd)
	cmd.Dir = dir
	host, r, err := h.cr.launch(cmd, filepath.Join(filepath.Dir(spec.Log), hostspawn.AgentGroupsName(spec.HostID)), spec.Log)
	if errors.Is(err, errLaunchClosing) {
		h.logf("%s: %v", tag, err)
		return nil, hostspawn.ReadyLine{}, closingErr()
	}
	if err != nil {
		return nil, hostspawn.ReadyLine{}, h.launchRefusal(tag, err)
	}
	h.logf("%s: host %s (pid %d) started for %s in %s; its log: %s", tag, spec.HostID, host.child.PID(), what, dir, spec.Log)
	line, failure, why := hostspawn.ReadReady(ctx, r)
	_ = r.Close()
	if failure != 0 {
		ans := h.notReady(tag, host, failure, why)
		h.cr.launches.Done()
		return nil, hostspawn.ReadyLine{}, ans.err
	}
	return host, line, nil
}

// notReady is a spawned host that gave no usable ready line (failure, why):
// ended — and reaped once it exits; its agents' record read once (ownedHost)
// — and a
// refusal: closing for a create the teardown cut.
func (h *hub) notReady(tag string, host *ownedHost, failure hostspawn.Failure, why string) createAnswer {
	var msg string
	child := host.child
	switch failure {
	case hostspawn.Cancelled:
		// Launched as the teardown cut it — or, a reopen's, as its deadline
		// passed: ended and reaped here, its agents' record with it, rather
		// than left to find its ready pipe gone (r41 4).
		h.logf("%s: host pid %d: given up on before it was ready (the teardown's cut, or its reopen's deadline); ending it", tag, child.PID())
		host.terminate()
		return createRefusal(closingErr())
	case hostspawn.Exited:
		host.settle()
		msg = "the session host exited before it was ready"
		if err := child.Err(); err != nil {
			msg += " (" + err.Error() + ")"
		}
	case hostspawn.TimedOut:
		host.terminate()
		msg = "the session host was not ready within " + hostspawn.ReadyWait.String()
	case hostspawn.Oversized:
		host.terminate()
		msg = fmt.Sprintf("the session host's ready line is longer than %d bytes", hostspawn.ReadyLineMax)
	default:
		host.terminate()
		msg = "the session host's ready line cannot be read: " + why
	}
	h.logf("%s: host pid %d: %s", tag, child.PID(), msg)
	return createRefusal(spawnFailed("%s", msg))
}

// ownedHost is a host this hub spawned (P11: the hub ends only agents of
// hosts it spawned): once it has gone, the agents it recorded are the hub's
// to end (hostspawn.Child.KillAgents) — an ACP agent can outlive its host's
// pipes closing — exactly once, whichever gets there first: the watch on its
// exit that own starts for the hub's life (r32 1), or the create's own giving
// up on it (abandonHost, settle, terminate). A host a restarted hub joins is
// not its child and is never owned.
type ownedHost struct {
	child *hostspawn.Child
	cr    *creator
	once  sync.Once
}

// launch is a create's launch of cmd, its host, by a reservation (r43 1, r45
// F2). Under the lifecycle lock — the lock quiesce and the idle decision set
// closing under — a hub that is closing launches nothing, and otherwise the
// launch is counted among those the teardown waits for (launches). The start
// (hostspawn.StartCmd: cmd.Start) runs outside the lock: it can block — Go's
// fork waits for the child to exec, and the child's chdir into the create's
// directory can stall on a hung filesystem — and the teardown's quiesce must
// never wait on it. Then, under the lock again, the host is owned; if the hub
// began closing meanwhile, the host — which never got to its ready line and
// owes nothing — is killed at once, with no grace, and reaped before the
// launch goes on (kill: r46 1), its agents' cleanup run, and the answer is
// errLaunchClosing. Either way the count is the create's to drop: here on a
// failure or a closing — once the host is gone — at its end otherwise. So a
// launch is whole before the hub closes — a host the teardown's cut handles
// as any create's mid-start — or refused, or killed by the launch itself;
// the teardown waits for each within its cleanup wait, and the host is gone
// before Run returns when its ending completes within that wait. That is
// bounded cleanup, not a guarantee (X66): a start that returns only once the
// wait has passed, or never, or a kill whose goroutine has not run when it
// expires, leaves the host as it is (lifecycle.go's teardown) — owned by
// nobody once the hub has exited (SF-117 (e), which says what ends it then,
// and the fix: a start gate the hub holds, whose EOF aborts the child, and a
// shutdown that coordinates the children whose start returned and that
// nobody has committed). groups and log are the host's agents' record and
// its log.
// The lock order is the table's lock, then this one: launch holds the table's
// lock never.
func (cr *creator) launch(cmd *exec.Cmd, groups, log string) (*ownedHost, *os.File, error) {
	l := &cr.h.life
	l.mu.Lock()
	if l.closing {
		l.mu.Unlock()
		return nil, nil, fmt.Errorf("%w: no host launched", errLaunchClosing)
	}
	cr.launches.Add(1)
	l.mu.Unlock()
	child, r, err := createStart(cmd, hostspawn.HostChildEnv, groups, log)
	if err != nil {
		cr.launches.Done()
		return nil, nil, err
	}
	createLaunched(child.PID())
	l.mu.Lock()
	host := cr.own(child)
	closing := l.closing
	l.mu.Unlock()
	if closing {
		_ = r.Close()
		host.kill()
		cr.launches.Done()
		return nil, nil, fmt.Errorf("%w: its host (pid %d) started meanwhile, and was killed", errLaunchClosing, child.PID())
	}
	return host, r, nil
}

// errLaunchClosing is a launch the hub's closing refused (launch).
var errLaunchClosing = errors.New("the hub is closing")

// createStart is a launch's start (hostspawn.StartCmd): a test's seam to
// stall one (never in parallel).
var createStart = hostspawn.StartCmd

// createLaunched is told each host a create launched, by its pid, as its
// start returns: a no-op, and a test's seam (never in parallel).
var createLaunched = func(int) {}

// grace is how long the host is given between SIGTERM and SIGKILL, and to
// exit of its own accord: hostspawn.TermGrace, or createCutGrace once the hub
// is closing, whose teardown waits for its ending (createCleanupWait).
func (o *ownedHost) grace() time.Duration {
	if o.cr.stopping() {
		return createCutGrace
	}
	return hostspawn.TermGrace
}

// own starts watching child, a host this hub just spawned: when it exits —
// whenever, the create answered or not — its recorded agents are ended
// (killAgents). The watch ends with the hub (the teardown's cut): a hub that
// has gone leaves its started hosts running, and one of them that dies later
// is the orphan's lot (SF-80's reaper, C19).
func (cr *creator) own(child *hostspawn.Child) *ownedHost {
	o := &ownedHost{child: child, cr: cr}
	go func() {
		select {
		case <-child.Done():
			o.killAgents()
		case <-cr.ctx.Done():
		}
	}()
	return o
}

// killAgents ends the host's recorded agents, once.
func (o *ownedHost) killAgents() { o.once.Do(o.child.KillAgents) }

// kill is hostspawn.Child.Kill — SIGKILL at once, no grace, and the reap
// waited for — its agents' cleanup run once: a host launched as the hub
// closed, before its ready line (launch).
func (o *ownedHost) kill() {
	o.child.Kill()
	o.killAgents()
}

// terminate is hostspawn.Child.Terminate, its agents' cleanup run once.
func (o *ownedHost) terminate() {
	o.child.End(o.grace())
	o.killAgents()
}

// settle is hostspawn.Child.Settle, its agents' cleanup run once: a host
// exiting of its own accord is given the grace to, and terminated past it.
func (o *ownedHost) settle() {
	if !o.child.WaitExit(o.grace()) {
		o.terminate()
		return
	}
	o.killAgents()
}

// hostCommand is a created host's command (HostCommand's rule).
func hostCommand(argv []string) (*exec.Cmd, error) {
	if c := HostCommand; c != nil {
		return c(argv)
	}
	if testing.Testing() {
		return nil, errNoHostCommand
	}
	return hostspawn.Command(argv)
}

// createdSession is what a create uses of its connection to a created host
// (attend): remote.Session's methods, and its hello's version — behind an
// interface only so that attend's every outcome can be driven over a session
// a test holds.
type createdSession interface {
	Start(context.Context) error
	Read(context.Context) (backend.Item, error)
	Submit(context.Context, engine.Command, string, engine.SubmitMode, string) (engine.SubmitResult, error)
	ClientID() string
	CloseWithin(context.Context) error
	// hostVersion is the host's craze version, from its hello.
	hostVersion() string
}

// remoteCreated is a created host's connection: a remote.Session.
type remoteCreated struct{ *remote.Session }

func (r remoteCreated) hostVersion() string { return r.Client().Hello().Endpoint.CrazeVersion }

// The create's seams over its connections, each its real function in
// production: a test replaces one (never in parallel) to force a schedule —
// a connection that stops being usable, a row that cannot be read.
var (
	createDial    = dialCreated
	createRowRead = freshRow
)

// dialCreated dials the host at socket as the hub's own client of session
// sid, its first attach with when: ready, within createDialWait.
func dialCreated(ctx context.Context, socket, sid string) (createdSession, error) {
	dctx, cancel := context.WithTimeout(ctx, createDialWait)
	defer cancel()
	s, err := remote.DialSession(dctx, socket, remote.SessionOptions{
		Client:    remote.Options{Client: createClient, PeerCheck: rundir.DialCheck(os.Geteuid())},
		SessionID: sid,
		When:      protocol.WhenReady,
	})
	if err != nil {
		return nil, err
	}
	return remoteCreated{s}, nil
}

// abandonHost stops a host this hub spawned that it gives up on (plan 030
// §3.4's rule, internal/cli's hostRef.abandon): session.stop over a
// connection of its own, bounded by createStopWait, then
// hostspawn.TermGrace for the host's stop sequence; a stop that cannot be
// sent, or a host still there after the grace, is terminated. It returns once
// the host is gone and reaped, or once the termination's own graces have
// passed with it still there (an uninterruptible wait), which is left as it
// is.
func (h *hub) abandonHost(host *ownedHost, socket, sid string) {
	if host.child.Exited() {
		host.killAgents()
		return
	}
	if stopCreated(socket, sid) == nil && host.child.WaitExit(host.grace()) {
		host.killAgents()
		return
	}
	host.terminate()
}

// stopCreated sends session.stop for session sid to the host at socket, over
// a connection of its own, within createStopWait: nil once the host has
// taken it.
func stopCreated(socket, sid string) error {
	ctx, cancel := context.WithTimeout(context.Background(), createStopWait)
	defer cancel()
	c, err := remote.Dial(ctx, socket, remote.Options{Client: createClient, PeerCheck: rundir.DialCheck(os.Geteuid())})
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	_, err = c.Command(ctx, protocol.MethodSessionStop, protocol.StopParams{SessionID: sid}, nil, remote.CommandOptions{})
	return err
}

// ---------------------------------------------------------- the attending

// attendKind is what attending a created session came to.
type attendKind int

const (
	// attendStarted: the session started; the prompt's outcome and its row
	// are in the attendance.
	attendStarted attendKind = iota + 1
	// attendStartFailed: the session's start failed (cause).
	attendStartFailed
	// attendStartTimeout: the start did not end by its deadline (cause).
	attendStartTimeout
	// attendLost: the connection went, or could not attach, before the
	// session was up (err).
	attendLost
	// attendCut: the teardown cut the create.
	attendCut
	// attendClosing: the attach was refused closing — the host is stopping
	// its session (a session.stop accepted, or its idle exit deciding) — before
	// the session was up (err). A create takes it as attendLost; a reopen as
	// a holder on its way out, to wait for (reopen.go).
	attendClosing
)

// attendance is what attend came to.
type attendance struct {
	kind attendKind
	// cause is a start that failed's first error line, and startKind what it
	// said of itself.
	cause     string
	startKind string
	err       error
	// prompt and promptErr are the first prompt's outcome.
	prompt    protocol.CreatePrompt
	promptErr string
	// version is the host's craze, from its hello.
	version string
}

// attend is a create's life on its host, over sess — the hub's own
// connection, which it closes before it returns — once the host is up (the
// file's comment, steps 2–4): the start waited for until deadline; then the
// prompt, when there is one; then the connection let go of: detached,
// bounded, after a prompt the session answered (accepted, refused) or none;
// closed at once after any other outcome — a deadline, a cancellation, an
// answer lost — whether or not the Submit call itself has returned (r32 2):
// its connection may hold a resend blocked behind a host that stopped
// reading, and a close is the one thing that ends that, where a detach, or
// any other call, would queue behind it. The stream is drained throughout, as
// the list's dispatch drains it: a start that publishes more than the
// stream's queue holds before its ready would otherwise wait for a reader.
// The session's row is not read here: on a connection of its own, after this
// (freshRow). bound is what a start past deadline says it did not start
// within: a create's createStartWait, a reopen's start budget (plan 046 B3).
func (h *hub) attend(ctx context.Context, sess createdSession, prompt string, deadline time.Time, bound time.Duration) attendance {
	dctx, stopDrain := context.WithCancel(context.Background())
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for {
			if _, err := sess.Read(dctx); err != nil {
				return
			}
		}
	}()
	// closeNow closes the connection at once — no detach — and joins the
	// drain; closeView detaches first, bounded.
	closeWith := func(cctx context.Context) {
		_ = sess.CloseWithin(cctx)
		stopDrain()
		joinWithin(drained, createJoinWait)
	}
	closeNow := func() {
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		closeWith(cctx)
	}
	sctx, cancel := context.WithDeadline(ctx, deadline)
	err := sess.Start(sctx)
	timedOut := errors.Is(sctx.Err(), context.DeadlineExceeded)
	cancel()
	if err != nil {
		closeNow()
		var se *remote.StartError
		switch {
		case errors.As(err, &se):
			return attendance{kind: attendStartFailed, cause: firstLine(se.Text), startKind: se.Kind}
		case ctx.Err() != nil:
			return attendance{kind: attendCut}
		case timedOut:
			return attendance{kind: attendStartTimeout,
				cause: fmt.Sprintf("the session did not start within %s", bound)}
		}
		var re *remote.Error
		if errors.As(err, &re) && re.Reason == protocol.ReasonClosing {
			return attendance{kind: attendClosing, err: err}
		}
		return attendance{kind: attendLost, err: err}
	}
	at := attendance{kind: attendStarted, prompt: protocol.CreatePromptNone, version: sess.hostVersion()}
	if prompt != "" {
		at.prompt, at.promptErr = sendPrompt(ctx, sess, prompt)
	}
	if at.prompt == protocol.CreatePromptUnknown {
		closeNow()
		return at
	}
	cctx, ccancel := context.WithTimeout(ctx, createDetachWait)
	closeWith(cctx)
	ccancel()
	return at
}

// sendPrompt sends prompt as the list's dispatch does (internal/tui's
// runDispatch): queued, with the connection's first command id, its answer
// waited for at most createPromptWait whether or not the call itself can see
// that deadline (X54: its write does not). No answer in time — the call still
// out — and an answer that is the deadline's, a cancellation's or a lost
// connection's are all unknown, which attend closes the connection on.
func sendPrompt(ctx context.Context, sess createdSession, prompt string) (protocol.CreatePrompt, string) {
	pctx, cancel := context.WithTimeout(ctx, createPromptWait)
	defer cancel()
	submitted := make(chan error, 1)
	go func() {
		_, err := sess.Submit(pctx, engine.Command{Client: sess.ClientID(), ID: createCommandID}, prompt, engine.SubmitQueue, "")
		submitted <- err
	}()
	var err error
	select {
	case err = <-submitted:
	case <-pctx.Done():
		select {
		case err = <-submitted:
		default:
			return protocol.CreatePromptUnknown, fmt.Sprintf("no answer to the prompt within %s", createPromptWait)
		}
	}
	switch {
	case err == nil:
		return protocol.CreatePromptAccepted, ""
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, backend.ErrOutcomeUnknown):
		return protocol.CreatePromptUnknown, firstLine(err.Error())
	}
	return protocol.CreatePromptRefused, firstLine(err.Error())
}

// freshRow reads session sid's own sessions.list row from the host at socket
// on a connection of its own (r32 2, 6a): dialled, peer-checked, said hello
// to, asked — every step within createReadWait, a bound enforced by closing
// the connection when it passes (a timer, beside the connection's own
// deadline), so no blocked write or read, and no lock behind one, outlives
// it. It answers the row as the host wrote it, compacted (its one row when
// none names the session), the host's craze version from that hello, and
// when it was read; or why it could not be.
func freshRow(ctx context.Context, socket, sid string) (json.RawMessage, string, time.Time, error) {
	deadline := time.Now().Add(createReadWait)
	dctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var d net.Dialer
	nc, err := d.DialContext(dctx, "unix", socket)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer nc.Close()
	closer := time.AfterFunc(time.Until(deadline), func() { _ = nc.Close() })
	defer closer.Stop()
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	_ = nc.SetDeadline(deadline)
	uc, ok := nc.(*net.UnixConn)
	if !ok {
		return nil, "", time.Time{}, errors.New("not a unix socket connection")
	}
	if err := rundir.DialCheck(os.Geteuid())(uc); err != nil {
		return nil, "", time.Time{}, err
	}
	lr := protocol.NewLineReader(nc, protocol.OutboundLineMax)
	call := func(id, method string, params, result any) error {
		raw, err := json.Marshal(params)
		if err != nil {
			return err
		}
		if err := protocol.WriteLine(nc, protocol.Request{JSONRPC: protocol.JSONRPCVersion, ID: json.RawMessage(id),
			Method: method, Params: raw}); err != nil {
			return err
		}
		line, err := lr.ReadLine()
		if err != nil {
			return err
		}
		var resp protocol.Response
		if err := json.Unmarshal(line, &resp); err != nil {
			return err
		}
		if string(resp.ID) != id {
			return fmt.Errorf("%s was answered by a line that is not its reply", method)
		}
		if resp.Error != nil {
			return resp.Error
		}
		return json.Unmarshal(resp.Result, result)
	}
	var hello protocol.HelloResult
	if err := call("1", protocol.MethodHello, protocol.HelloParams{Protocols: protocol.SupportedProtocols(), Client: createClient}, &hello); err != nil {
		return nil, "", time.Time{}, err
	}
	if hello.Endpoint.Kind != protocol.EndpointHost {
		return nil, "", time.Time{}, fmt.Errorf("an endpoint of kind %q answered at the host's socket", hello.Endpoint.Kind)
	}
	var list struct {
		Sessions []json.RawMessage `json:"sessions"`
	}
	if err := call("2", protocol.MethodSessionsList, protocol.SessionsListParams{}, &list); err != nil {
		return nil, "", time.Time{}, err
	}
	at := time.Now()
	var pick json.RawMessage
	for _, raw := range list.Sessions {
		var probe struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.SessionID == sid {
			pick = raw
			break
		}
	}
	if pick == nil && len(list.Sessions) == 1 {
		pick = list.Sessions[0]
	}
	if pick == nil {
		return nil, "", time.Time{}, fmt.Errorf("the host lists no row of session %s", sid)
	}
	var out bytes.Buffer
	if err := json.Compact(&out, pick); err != nil {
		return nil, "", time.Time{}, err
	}
	return out.Bytes(), hello.Endpoint.CrazeVersion, at, nil
}

// createdRow is a created session's roster row (RosterRow), its session's
// own row read now on a connection of its own (createRowRead: freshRow) —
// after the create has let go of its connection — and judged fresh at that
// read, so nothing after it can age it: approximate only as any roster row
// is (cut or dropped to its bounds, RosterRow). Its host is as the
// registry names it — or, not listed (yet), as its ready line did — ready,
// since its session has started; reachable. A row that cannot be read leaves
// the answer a success all the same (X49): the session exists, and its id must
// reach the client; its roster row is then the registry's alone, approximate.
// version is the host's craze from the create's own hello, the read's when it
// has one.
func (h *hub) createdRow(ctx context.Context, tag, hostID string, line hostspawn.ReadyLine, pid int, version string) protocol.RosterRow {
	row, _ := h.sessionRow(ctx, tag, hostID, line, pid, version, false)
	return row
}

// sessionRow is createdRow's row; with exact, a reopen's (plan 046 B3), the
// row of session line.CrazeSessionID or none: a fresh row of another session
// — the host's one row, which createdRow takes when none names the session —
// or a registry entry of the host's naming another session (or none yet)
// makes it false, the host no longer serving the session the start was
// waited for: a TUI-hosted session's engine can change between the start and
// the reads, and a reopen answers the session it was asked for or none. The
// approximate row built when the fresh read fails names the session too, or
// is false the same way.
func (h *hub) sessionRow(ctx context.Context, tag, hostID string, line hostspawn.ReadyLine, pid int, version string, exact bool) (protocol.RosterRow, bool) {
	raw, v, readAt, err := createRowRead(ctx, line.Socket, line.CrazeSessionID)
	if err != nil {
		h.logf("%s: host %s: its row cannot be read (%v): answered approximate", tag, hostID, err)
	} else if v != "" {
		version = v
	}
	if exact && err == nil {
		var probe struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(raw, &probe) != nil || probe.SessionID != line.CrazeSessionID {
			h.logf("%s: host %s serves session %q now, not %s", tag, hostID, probe.SessionID, line.CrazeSessionID)
			return protocol.RosterRow{}, false
		}
	}
	e := rundir.Entry{Protocol: protocol.ProtocolVersion, HostID: hostID, PID: pid, Socket: line.Socket,
		CrazeSessionID: line.CrazeSessionID}
	if entries, err := hostsRead(h.o.Env); err == nil {
		for _, x := range entries {
			if x.HostID == hostID {
				if exact && x.CrazeSessionID != line.CrazeSessionID {
					h.logf("%s: host %s's entry names session %q now, not %s", tag, hostID, x.CrazeSessionID, line.CrazeSessionID)
					return protocol.RosterRow{}, false
				}
				e = x
				break
			}
		}
	}
	host := roster.HostOf(e)
	host.Ready = true
	if host.CrazeSessionID == "" {
		host.CrazeSessionID = line.CrazeSessionID
	}
	in := roster.Row{Host: host, Status: roster.Reachable, Version: version, Raw: raw, ReadAt: readAt, Polled: true}
	judged := readAt
	if err != nil {
		judged = time.Now()
	}
	row, ok := RosterRow(in, judged)
	if !ok {
		// A host listed in a form the roster omits (its ids out of shape):
		// its ids as they stand, nothing more.
		row = protocol.RosterRow{HostID: hostID, SessionID: line.CrazeSessionID, Status: protocol.RosterReachable, Approximate: true,
			Host: protocol.RosterHost{PID: pid, Protocol: protocol.ProtocolVersion, Ready: true}}
	}
	return row, true
}

// ---------------------------------------------------------------- answers

func createRefusal(e *protocol.Error) createAnswer { return createAnswer{err: e} }

// spawnFailed is a host that failed to spawn or to become ready.
func spawnFailed(format string, args ...any) *protocol.Error {
	return refused(protocol.CodeUnavailable, protocol.ReasonSpawnFailed, format, args...)
}

// startFailed is a session whose start failed, or took too long: its cause is
// the host's first error line, data.cause, and data.kind what it said of itself.
func startFailed(at attendance) *protocol.Error {
	e := refused(protocol.CodeNotAccepting, protocol.ReasonStartFailed, "the session did not start: %s", at.cause)
	e.Data.Cause, e.Data.Kind = at.cause, at.startKind
	return e
}

// closingErr is a create the teardown cut, or refused.
func closingErr() *protocol.Error {
	return refused(protocol.CodeUnavailable, protocol.ReasonClosing, "the hub is closing")
}

// firstLine is s's first non-blank line, trimmed.
func firstLine(s string) string {
	for l := range strings.SplitSeq(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return strings.TrimSpace(s)
}

// joinWithin waits for done to close, or d to pass.
func joinWithin(done <-chan struct{}, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

// ------------------------------------------------------------ the client

// ErrUnanswered is a hub request whose connection ended before its answer
// (hubConn.call): the request may have been taken. A create (Create) retried
// under the same requestId answers the session it started, if it did.
var ErrUnanswered = errors.New("hub: the connection ended before the answer")

// Create asks the hub at socket for a new session — hello as who, then
// session.create with p — and answers the result as the hub wrote it, not
// re-encoded (a protocol.CreateResult), within ctx, as List does. A refusal
// is an error wrapping the hub's *protocol.Error; a connection that ends
// before the answer, one wrapping ErrUnanswered; a hub whose hello says it
// creates no session, or — for p with a title — that its create takes none
// (createTitle, plan 043 P11), a *LacksError, nothing asked: a title is never
// sent where it would be refused unknown_field, nor dropped.
func Create(ctx context.Context, socket string, who protocol.ClientInfo, p protocol.CreateParams) (json.RawMessage, error) {
	res, _, err := CreateHello(ctx, socket, who, p)
	return res, err
}

// CreateHello is Create, answering also the hello of the hub that took the
// create's connection (plan 046 U2): the hub whose refusal a client explains,
// which may not be the one an earlier Ensure met — a hub can end and another
// bind the same socket in between. The hello is the zero value when the
// connection never got one.
func CreateHello(ctx context.Context, socket string, who protocol.ClientInfo, p protocol.CreateParams) (json.RawMessage, protocol.HubHelloResult, error) {
	hc, hello, err := openHub(ctx, socket, who)
	if err != nil {
		return nil, protocol.HubHelloResult{}, err
	}
	defer hc.close()
	if missing := missing(hello.Capabilities, CreateNeed(p)); len(missing) > 0 {
		return nil, hello, lacking(hello.Endpoint, missing)
	}
	res, err := hc.call(protocol.MethodSessionCreate, p)
	if err != nil {
		return nil, hello, err
	}
	var check protocol.CreateResult
	if err := json.Unmarshal(res, &check); err != nil {
		return nil, hello, fmt.Errorf("hub: %s's result: %w", protocol.MethodSessionCreate, err)
	}
	return res, hello, nil
}

// CreateNeed is what a hub must say in its hello to take p (Ensure's need,
// and Create's own check): session creation, and — for a create with a
// title — that its create takes one (createTitle, plan 043 P11).
func CreateNeed(p protocol.CreateParams) protocol.ConnectionCapabilities {
	return protocol.ConnectionCapabilities{SessionCreate: true, CreateTitle: p.Title != ""}
}
