package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/engine"
	"github.com/charliek/craze/internal/hostspawn"
	"github.com/charliek/craze/internal/journal"
	"github.com/charliek/craze/internal/protocol"
	"github.com/charliek/craze/internal/retired"
	"github.com/charliek/craze/internal/rundir"
	"github.com/charliek/craze/internal/sessions"
	"github.com/charliek/craze/internal/version"
)

// craze serve (plan 030 §3.3) is the headless host: one session, built exactly
// as the TUI builds its own, served over the control socket with no terminal
// and no client of its own. From C4 on the ordinary craze spawns one per
// session — setsid, stdio on /dev/null (C3) — and runs the TUI as its client,
// so a session outlives the terminal that started it (SD-33). Run by hand it is
// the same host in the foreground, its log on stderr.
//
// What it does, in order, and why:
//
//  1. The session flags are settled and refused by the functions the root
//     command uses (sessionflags.go), so a refusal reads as the root's does;
//     --load is parsed; a control socket switched off is a usage error, since a
//     headless host is reachable through nothing else.
//  2. The host's id is --host-id's, which a spawner minted (spawn.go), or a
//     new one; a --log in the host logs' directory must be named for it
//     (hostLogNamed). The host logs of hosts gone a week are swept, then the
//     log opens (--log, else stderr: hostlog.go) — in that order, so the sweep
//     can never take the log it is about to write.
//  3. The provider resolves as the root's does. A new session's is held to the
//     spawn flags, and its craze id is minted here and claimed; a load's row
//     is found — --continue's the newest in the workspace, --load's the one
//     its id names — and claimed (claimLoad), a legacy row given its craze id
//     under this host's own claim. Either is claimed before anything is built,
//     so a refusal leaves no socket, no session and no journal. A session
//     another craze holds is exit 1 naming its holder, carrying the
//     *rundir.HeldError, which a spawned host's ready line answers held
//     (ready.go); every other refusal of the session asked for — no such
//     row, one that cannot run where it ran, a spawn flag its provider
//     cannot take, a claim to try again — is marked the choice's
//     (refusedChoice), which the ready line says, and anything else that
//     stops the host before it is ready is a host that could not come up.
//  4. The control socket binds — fatally: a failure leaves nothing behind —
//     served with the lifecycle coordinator (hostLifecycle) as its stop seam.
//  5. The session is built as the TUI builds one, sessionOptions and
//     engine.HostOptions, with agent.Options.NoPrimary: nothing reads a
//     primary on a host with no client, and with one the 257th unread event
//     would block the agent. A new session's engine takes the id claimed in
//     step 3 (engine.Options.MintedCrazeSessionID), and a new session given
//     --title — a session.create's, craze new --wait's — is named by it and
//     pinned as it is built (plan 043 D8, P8); then the engine goes to the
//     socket and the registry entry is rewritten for it (runHost.publish), so
//     the first row any client reads carries the title.
//  6. Start runs on a goroutine of its own, so a remote client's Start only
//     observes it. A start that failed leaves the host up, its session listed
//     and its log open (agent.Options.KeepLogOnFailedStart), its failure
//     travelling the socket as start_failed — until no client is attached,
//     once the startup grace is over (idle.go); one that succeeded writes the
//     provider as the next plain craze's default, as the TUI's does.
//  7. The host waits for its stop: session.stop, SIGINT or SIGTERM, or its
//     idle watcher's (idle.go): no client attached and nothing in flight for
//     host_idle_exit (for an unattended host, host_idle_exit_unattended), or its
//     socket or registry entry gone. SIGHUP is caught
//     and dropped — signal.Notify, never signal.Ignore, whose SIG_IGN an agent
//     child would inherit across exec. The stop sequence runs once
//     (serveHost.stop) and craze serve returns: exit 0.
//
// A host a launcher spawned (spawnHost) has a ready pipe (ready.go), taken
// before anything else runs: once the registry entry carries the session's
// identity it answers ok on it, and a host that returns before that answers
// why; it also records its agents' process groups for its spawner's last
// resort. A host run by hand has neither.
//
// Every claim is a condition of running (sessionClaims.required): where the
// root warns and runs unclaimed on a lock tree it cannot use (X30), craze
// serve is exit 1 and leaves nothing behind (astra r3-c2 1). A headless host
// is what a launcher spawns for a session — two of them loading one session
// unclaimed would each drive the same provider session, and there is no
// terminal for a warning to reach anyway.

// serveFlags is craze serve's command line: the session flags the root takes
// too (tuiFlags, whose TUI-only members serve never registers and leaves
// zero), and serve's own.
type serveFlags struct {
	tuiFlags
	// load is --load: a craze session id, or <provider>:<providerSessionId>
	// for an index row with none (parseLoadID).
	load string
	// log is --log: the file the host's diagnostics and its agent's stderr go
	// to, "" for stderr.
	log string
	// hostID is --host-id (hidden): the host id the spawner minted, which
	// names this host's registry entry, lock and socket, its ready line, and
	// its files in the host logs' directory (plan 030 §3.4). "" mints one.
	hostID string
	// requestID and requestHash are --request-id and --request-hash
	// (hidden): the hub's session.create that spawned this host (plan 032
	// §3.10), written into its registry entry; "" for any other host.
	requestID, requestHash string
	// hubPID is --hub-pid (hidden): the pid of the hub that created this
	// host (plan 035 P3), named by the macOS login-session hint
	// (loginSessionHint); 0 for any other host.
	hubPID int
	// unattended is --unattended (hidden): a host nobody attends, spawned by
	// craze new --wait or craze send (plan 041 §3.2, P2) — craze prompt's
	// approval policy and no background work (unattendedPolicy), and its
	// start settings on the session's index row (unattendedRecord).
	unattended bool
	// outliveSpawner is --outlive-spawner (hidden): a host craze send spawned
	// to reload a session (plan 041 C3 review r2, 1), which serves on when its
	// spawner went before taking its ready line (announce) — by then another
	// sender may have found it in the registry and prompted it.
	outliveSpawner bool
	// title is --title (hidden): a new session's name from its start (plan
	// 043 D8) — the hub's session.create's title, or craze new --wait
	// --title's — normalized here as the spawner normalized it
	// (createTitle), seeded and pinned in the session before its engine is
	// published, and written to the index as the user's once the session has
	// its id. "" for none.
	title string
	// ready is the spawner's ready pipe (CRAZE_READY_FD, ready.go), taken
	// before anything else runs; nil for a host run by hand. Not a flag.
	ready *readyPipe
}

// serveStartJoin bounds how long a stopping host waits for its Start to
// return, once the engine's close has closed the session under it. Past it the
// host kills the agents it recorded itself (serveHost.killOwnAgents) and the
// process exits, which ends the start with it (serveHost.stop). A variable
// only so a test can shorten it (never in parallel).
var serveStartJoin = 5 * time.Second

// serveAgentTermGrace is how long a host whose start did not join gives the
// agents it recorded between SIGTERM and SIGKILL (serveHost.killOwnAgents): an
// agent's own close is given as long (acp's SIGTERM, 2 s, SIGKILL). A variable
// only so a test can shorten it.
var serveAgentTermGrace = 2 * time.Second

// serveBuilt is told the agent.Options each session craze serve builds is
// built with: a seam for the option-parity tests, a no-op in production.
var serveBuilt = func(agent.Options) {}

// serveRowRead is told each load's row once it is read, before it is claimed:
// a seam for the test that holds two loaders of one legacy row there, so that
// both race its id's assignment and its claim; a no-op in production.
var serveRowRead = func(sessions.Row) {}

// serveServing is called on craze serve's own goroutine once the host serves
// its session, before the session starts: a seam for the crash-output test,
// whose child panics there; a no-op in production.
var serveServing = func() {}

// serveClaimed is called on craze serve's own goroutine once a load's session
// is claimed, before the socket binds: a seam for the held rendezvous's tests,
// whose holder is held there — claimed, and not yet in the registry; a no-op
// in production.
var serveClaimed = func() {}

// serveBound is told the control host craze serve has just bound, before any
// engine is served on it: a seam for the test that stalls the registry's
// rewrites (controlHost.update); a no-op in production.
var serveBound = func(*controlHost) {}

// serveAgentGroup is told each agent process group a spawned host records,
// and what its record came to, on the session's start goroutine — after the
// agent's spawn and before the session adopts it (agent.Options.AgentGroup):
// a seam for the tests that hold a start there while the host stops, and that
// see a record fail; a no-op in production.
var serveAgentGroup = func(pgid int, err error) {}

// serveAnnouncing is called on craze serve's own goroutine when its identity
// has landed and the ready line is due, with the pipe; true means it has dealt
// with the pipe itself and the line is not written. A seam for the
// handshake's tests — a host that never answers, blocks, or answers garbage —
// false in production.
var serveAnnouncing = func(*readyPipe) bool { return false }

// serveAnnounced is told how the ready line's write went (announce): nil
// once it went out whole. A seam for the test of a spawner that gives up
// after the line went out (plan 041 C6 r1, 1); a no-op in production.
var serveAnnounced = func(error) {}

func newServeCmd() *cobra.Command {
	f := &serveFlags{tuiFlags: tuiFlags{force: true}}
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Host a session with no terminal, for craze to attach to",
		Long: "craze serve hosts one session with no terminal of its own: built as " +
			"the TUI builds it, and served over its control socket until a client ends it or the " +
			"process is sent SIGTERM or SIGINT. craze attach joins it. It takes the session flags " +
			"the TUI takes, and --load to load a session by its id.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// First: the ready pipe is close-on-exec before anything could
			// start a process, and the spawner's marks leave the environment
			// before processHostEnv reads it for the agent.
			ready, err := takeReadyPipe()
			if err != nil {
				return err
			}
			f.ready = ready
			sigs, stop := serveSignals()
			defer stop()
			return runServe(cmd, f, processHostEnv(), sigs)
		},
	}
	registerServeFlags(cmd, f)
	return cmd
}

// registerServeFlags declares craze serve's flags: the session flags
// (registerSessionFlags), then serve's own.
func registerServeFlags(cmd *cobra.Command, f *serveFlags) {
	registerSessionFlags(cmd, &f.tuiFlags)
	cmd.Flags().BoolVar(&f.readOnlyTools, "read-only-tools", false, "disable Claude mutation and shell tools")
	cmd.Flags().BoolVar(&f.subscriptionOnly, "subscription-only", false, "require subscription credentials before starting a review")
	_ = cmd.Flags().MarkHidden("read-only-tools")
	_ = cmd.Flags().MarkHidden("subscription-only")
	// serve's alone of the session's (plan 051 F.1): a new session's web
	// search choice, which the root never takes — a person's session asks.
	registerWebSearchFlags(cmd, &f.webSearch, &f.noWebSearch, "")
	cmd.Flags().StringVar(&f.load, "load", "",
		"load this session: its craze session id, or <provider>:<session id> for one craze has given none")
	cmd.Flags().StringVar(&f.log, "log", "",
		"write the host's diagnostics and the agent's stderr to this file, rotated at 4 MiB (default: stderr)")
	// Hidden: the spawner's (spawnHost), not a user's. --host-id is the id it
	// minted for the host; --no-host-status is the launching TUI's own flag,
	// passed through because the agent's environment is settled here
	// (agentEnv): a TUI that reports to no multiplexer must get a host that
	// leaves the agent's hook gates whole, as its in-process session would.
	cmd.Flags().StringVar(&f.hostID, "host-id", "", "the host's id, twelve lowercase hex digits (set by the spawner)")
	cmd.Flags().BoolVar(&f.noHostStatus, "no-host-status", false,
		"the launching TUI reports no session status: leave the agent's host hook gates in its environment (set by the spawner)")
	// The hub's (plan 032 §3.10): the session.create that spawned the host,
	// written into its registry entry so that a restarted hub still knows a
	// retried create's session.
	cmd.Flags().StringVar(&f.requestID, "request-id", "", "the hub's create request id (set by the hub)")
	cmd.Flags().StringVar(&f.requestHash, "request-hash", "", "the hub's create request's params hash (set by the hub)")
	// The hub's too (plan 035 P3): its own pid, for a start failure that
	// tells the user which hub to stop.
	cmd.Flags().IntVar(&f.hubPID, "hub-pid", 0, "the pid of the hub that created this host (set by the hub)")
	// craze new --wait's and craze send's (plan 041 §3.2): a host nobody
	// attends answers its own questions and plans, and runs no background
	// work, so each turn is whole when it ends.
	cmd.Flags().BoolVar(&f.unattended, "unattended", false,
		"host a session nobody attends: questions answered with their first option, a plan returned and its turn ended, no background work (set by the spawner)")
	_ = cmd.Flags().MarkHidden("host-id")
	_ = cmd.Flags().MarkHidden("no-host-status")
	_ = cmd.Flags().MarkHidden("request-id")
	_ = cmd.Flags().MarkHidden("request-hash")
	_ = cmd.Flags().MarkHidden("hub-pid")
	cmd.Flags().BoolVar(&f.outliveSpawner, "outlive-spawner", false,
		"serve on when the spawner goes before taking the ready line (set by the spawner)")
	// The hub's and craze new --wait's (plan 043 D8): a new session's title
	// from its start, as session.create's title or craze new --title gave it.
	cmd.Flags().StringVar(&f.title, "title", "",
		"name the new session this, from its start, pinned as /rename pins a title (set by the spawner)")
	_ = cmd.Flags().MarkHidden("unattended")
	_ = cmd.Flags().MarkHidden("outlive-spawner")
	_ = cmd.Flags().MarkHidden("title")
}

// serveSignals is craze serve's signal set, registered for the command's
// life: SIGHUP is caught — and dropped by the host (serveHost.wait) — rather
// than ignored, because an ignored signal stays ignored across exec and every
// agent child would inherit it; SIGINT and SIGTERM stop the host.
func serveSignals() (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 8)
	signal.Notify(ch, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	return ch, func() { signal.Stop(ch) }
}

// runServe is craze serve (the file's doc comment). env is the environment
// the agent child's is derived from (agentEnv): processHostEnv() for the real
// command, and an injected one for a test, as runTUI's is. sigs is the
// process's signals as serveSignals delivers them, or a test's own channel.
// It returns once the host has stopped, nil for a stop however it was asked
// for; an error is a host that never served, and a spawned host's ready line
// says so (readyPipe.fail) — unless it was ready already, when the line was
// ok and nothing more is written. A host that stopped before it was ready
// closes the pipe unwritten.
func runServe(cmd *cobra.Command, f *serveFlags, env hostEnv, sigs <-chan os.Signal) error {
	err := serveBody(cmd, f, env, sigs)
	f.ready.fail(cmd, err)
	f.ready.close()
	return err
}

// serveBody is runServe less the ready pipe's last word.
//
// The log is closed only here, on a clean return, and never deferred: a
// panic on this goroutine runs every deferred call before the runtime prints
// it, and a deferred close would hand the crash output back to stderr —
// /dev/null for a spawned host — just before the one report its log must
// keep (astra r3-c2 4). A panic leaves the log open and the crash output on
// it, and the process ends.
func serveBody(cmd *cobra.Command, f *serveFlags, env hostEnv, sigs <-chan os.Signal) error {
	if err := f.settle(); err != nil {
		return err
	}
	load, err := f.loadID(cmd)
	if err != nil {
		return err
	}
	if f.cont && load != nil {
		return usagef("craze serve: --continue and --load are mutually exclusive")
	}
	if w := f.webSearchSetting(); w != agent.WebFlagAbsent && (f.cont || load != nil) {
		// The choice is the session's, made when it was created and recorded
		// on its row (plan 051 F.3): a load applies the row's, and a command
		// line cannot change it.
		return usagef("craze serve: --%s is a new session's: a loaded session keeps the web search choice it was created with", webFlagName(w))
	}
	hostID, err := f.hostIdentity()
	if err != nil {
		return err
	}
	req, err := f.request()
	if err != nil {
		return err
	}
	title, err := f.createTitle(cmd)
	if err != nil {
		return err
	}
	var why bytes.Buffer
	if !controlSocketOn(&why) {
		return controlSocketRefusal(why.String())
	}

	runEnv := rundir.ProcessEnv()
	if err := hostLogNamed(runEnv, f.log, hostID); err != nil {
		return err
	}
	out, closeLog, err := openServeLog(runEnv, f.log, errWriter(cmd))
	if err != nil {
		return err
	}
	err = serveSession(cmd, f, env, sigs, runEnv, hostID, req, load, title, out)
	// A host that never served says why in its log too: a spawned host's
	// stderr is /dev/null.
	if err != nil && f.log != "" {
		line, _ := diagnose(cmd, err)
		fmt.Fprintln(out, line)
	}
	closeLog()
	return err
}

// hostIdentity is the host's id: --host-id's, which the spawner minted and
// names the host's log after, or a new one for a host run without it. One
// that is not a host id is a usage error.
func (f *serveFlags) hostIdentity() (string, error) {
	if f.hostID == "" {
		return rundir.NewHostID(), nil
	}
	if !rundir.ValidHostID(f.hostID) {
		return "", usagef("craze serve: --host-id %q is not twelve lowercase hex digits", f.hostID)
	}
	return f.hostID, nil
}

// request is the hub's create that spawned this host (--request-id,
// --request-hash; plan 032 §3.10): both or neither, the id a requestId's form
// (protocol.ValidRequestID) and the hash a token of at most 128 of
// [A-Za-z0-9:._-] — the hub's to choose, and opaque here. Anything else is a
// usage error, before anything is created.
func (f *serveFlags) request() (hostRequest, error) {
	switch {
	case f.requestID == "" && f.requestHash == "":
		return hostRequest{}, nil
	case f.requestID == "" || f.requestHash == "":
		return hostRequest{}, usagef("craze serve: --request-id and --request-hash go together")
	case !protocol.ValidRequestID(f.requestID):
		return hostRequest{}, usagef("craze serve: --request-id %q is not 1-%d of [A-Za-z0-9._-]", f.requestID, protocol.RequestIDMax)
	case !validRequestHash(f.requestHash):
		return hostRequest{}, usagef("craze serve: --request-hash %q is not 1-128 of [A-Za-z0-9:._-]", f.requestHash)
	}
	return hostRequest{id: f.requestID, hash: f.requestHash}, nil
}

// createTitle is --title (plan 043 D8, P9): "" when it was not given;
// otherwise engine.NormalizeTitle's — the hub's own normalization of
// session.create's title, which it passes on already normalized, so a hub's
// title comes out the same here (the function is idempotent). One that
// normalizes to nothing, and one given beside --continue or --load — a title
// is a new session's; a loaded one keeps its row's — are usage errors,
// before anything is created.
func (f *serveFlags) createTitle(cmd *cobra.Command) (string, error) {
	if f.title == "" && (cmd == nil || !cmd.Flags().Changed("title")) {
		return "", nil
	}
	title := engine.NormalizeTitle(f.title)
	switch {
	case title == "":
		return "", usagef("craze serve: --title is blank once normalized")
	case f.cont || f.load != "":
		return "", usagef("craze serve: --title names a new session, not one --continue or --load loads")
	}
	return title, nil
}

// validRequestHash reports whether h is a request hash's form: 1 to 128 of
// [A-Za-z0-9:._-].
func validRequestHash(h string) bool {
	if h == "" || len(h) > 128 {
		return false
	}
	for i := range len(h) {
		if c := h[i]; (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != ':' && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// hostLogNamed refuses a --log in the host logs' directory that is not named
// for this host, <hostId>.log — a usage error, before anything is created.
// The start-up sweep keeps a live host's files there only by that host's own
// lock (rundir.SweepHostLogs), and finds the lock by the file's name: a log
// named for any other id — a gone host's, reused — would be a live host's log
// that another host's sweep could take from under it once it is a week old.
// Named for its writer, a quiet host's log is kept however old it grows.
// A --log anywhere else is the user's own file and is not swept.
func hostLogNamed(env rundir.Env, path, hostID string) error {
	name := activeHostLog(env, path)
	if name == "" || name == hostID+".log" {
		return nil
	}
	return usagef("craze serve: --log %s: a log in the host logs' directory is named for the host that writes it, %s.log", path, hostID)
}

// serveSession is serveBody once its log is open, out: the session claimed,
// bound, built, served and — once asked — stopped. title is --title's,
// normalized, "" for none (createTitle).
func serveSession(cmd *cobra.Command, f *serveFlags, env hostEnv, sigs <-chan os.Signal, runEnv rundir.Env, hostID string, req hostRequest, load *loadID, title string, out io.Writer) error {
	// The host id first, as runTUI's: the session claims write it into their
	// lock files. The teardown is deferred from here, so every return after it
	// releases what was claimed — and, once the socket is bound, closes and
	// unlinks it; the stop sequence runs it itself, and this is then a no-op.
	claims := newSessionClaims(runEnv, hostID, out)
	claims.required = true
	rh := &runHost{claims: claims}
	defer rh.close()

	loading := f.cont || load != nil
	// A loaded session takes its provider from its row, so whatever the
	// environment or the config file resolved is only the explicit-flag
	// filter, and an unknown id's fallback line would be about a choice the
	// row overrides (runTUI's rule).
	provDiag := out
	if loading {
		provDiag = io.Discard
	}
	resolved, err := resolveProvider(cmd, f.provider, provDiag, false)
	if err != nil {
		return err
	}
	var (
		ws  string
		row sessions.Row
		p   = resolved.Provider
		// minted is a new session's craze id, minted and claimed here
		// before anything is built; "" for a load, whose id is its row's.
		minted string
	)
	if loading {
		resolved.Fallback = false
		filter := ""
		if providerFlagExplicit(cmd, f.provider) {
			filter = resolved.Provider.Name()
		}
		if f.cont {
			if ws, err = resolveWorkspace(f.workspace); err != nil {
				return err
			}
			row, err = continueRow(absDir(ws), filter)
		} else if row, err = loadRow(*load, filter); err == nil {
			ws, err = loadWorkspace(cmd, f.workspace, row)
		}
		if err != nil {
			return refusedChoice(err)
		}
		serveRowRead(row)
		p, row, err = claimLoad(row, f.refuse, rh.claims)
		if held := heldBy(err); held != nil {
			return &exitError{code: 1, msg: "craze serve: " + rh.claims.pickerRefusal(held), cause: err}
		}
		if unclaimed := unclaimedBy(err); unclaimed != nil {
			return unclaimed.exit()
		}
		if err != nil {
			// The row's provider held to the spawn flags, or a claim to try
			// again: claimLoad's every other refusal is about this row.
			return refusedChoice(err)
		}
		serveClaimed()
	} else {
		if err := f.refuse(p); err != nil {
			return refusedChoice(err)
		}
		if ws, err = resolveWorkspace(f.workspace); err != nil {
			return err
		}
		// A new session's id is minted here and claimed as a load's is,
		// before anything is built, and handed to the engine as minted
		// (engine.Options.MintedCrazeSessionID). Claimed after engine.New
		// minted it, a refusal would come with the engine's craze_session
		// note already owed to the journal, and its close would write the
		// journal of a session that never ran (astra r4-fix12 3). A fresh
		// UUIDv7 held elsewhere is no session to attach to: require makes
		// every failure a refusal.
		minted = engine.NewCrazeSessionID()
		if err := rh.claims.require(minted); err != nil {
			return err.exit()
		}
	}
	indexCWD := absDir(ws)
	// Settled before anything is built, as runTUI settles them: the agent's
	// environment less the hook gates of the hosts the launching TUI reports
	// to, and the journal.
	_, childEnv := agentEnv(&f.tuiFlags, env)
	journalAt := journalDir(out)

	lc := newHostLifecycle()
	ctl, err := bindControl(runEnv, hostID, indexCWD, f.force, req, lc.stopFunc, lc.stopBeginning, false, out)
	if err != nil {
		return exitf(1, "craze serve: the control socket: %v", err)
	}
	rh.ctl = ctl
	serveBound(ctl)

	// Built as the TUI builds its sessions (runTUI's build closure), less the
	// primary: nothing reads one on a host with no client of its own, and
	// with one the 257th unread event would block the agent — a turn or a
	// replay run with nobody attached must never wait for a reader (SD-33).
	// Clients read through their budgeted subscriptions.
	// The host's session is its launch's own: --agent-bin and CRAZE_AGENT_BIN,
	// when its spawner left them to it, are its provider's (plan 032 §3.11).
	opts := sessionOptions(&f.tuiFlags, ws, f.mode(), out, out, childEnv, p, p, row)
	opts.JournalDir = journalAt
	opts.NoPrimary = true
	if title != "" {
		// A new session created with a title (plan 043 D8, P8): named and
		// pinned by agent.New, below — before the engine is built over it and
		// published (rh.publish), so the first state and roster row a client
		// reads have it — and kept by the session/new install, which says it.
		opts.Title, opts.TitlePinned = title, true
	}
	if f.unattended {
		unattendedPolicy(&opts)
	}
	// The web search decision's refusals (plan 051 F.2, S3), now that the
	// unattended policy has said whether anybody attends the session: a
	// new session's flag, asked already before its id was minted (refuse),
	// and a load's recorded one (sessionOptions, from the row claimLoad
	// took) — refused for a reload nobody attends, and let through for a
	// person's resume, which opens without web tools and says why. A refusal
	// is the session asked for refused, so the ready line carries it.
	if err := webStartCheck("craze serve", opts.WebFlag, opts.WebFlagOrigin, opts.Interactive, p); err != nil {
		return refusedChoice(err)
	}
	// A start that fails leaves the session listable and attachable until
	// the host stops (plan 030 C5): its log stays open, so a client attached
	// while it started is sent the failure (the ready notification's failed
	// form) rather than the stream's end, and one that attaches afterwards is
	// refused start_failed.
	opts.KeepLogOnFailedStart = true
	// Its start failure travels as one line of text to whoever attached or
	// created it, so a start that failed because the agent exited says the
	// agent's own last words, and on macOS what its login session may have to
	// do with it (plan 035 C7, P3, P4). craze prompt and the in-process TUI
	// do neither.
	opts.StartErrAgentStderr = true
	// A session that stops itself for good (a claude overage trip, plan 052 §
	// D3) stops its host, as any other stop does (review C5 item 8).
	opts.Stopped = lc.request
	opts.StartErrExitHint = loginSessionHint(f.hubPID)
	// Every host records its native shell commands' process groups, for whoever
	// finds it dead (hostspawn.SweepDeadHosts). A spawned host also records its
	// agents' for its spawner's last resort (plan 030 §3.4, X22), and an agent it
	// cannot record does not run; one run by hand has no spawner to read them.
	groups := newAgentGroups(runEnv, hostID, out)
	opts.ShellGroups = groups.recordShell
	opts.ShellMark = hostspawn.CommandMark(hostID)
	if opts.ReadOnlyTools {
		if opts.Env == nil {
			opts.Env = os.Environ()
		}
		opts.Env = append(opts.Env, hostspawn.ReviewMark(hostID))
		if p.Name() == "codex" {
			opts.ReviewBilling = func(class string) error { return ctl.host.Update(func(e *rundir.Entry) { e.ReviewBilling = class }) }
		}
	}
	if f.ready != nil {
		opts.AgentGroup = func(pgid int) error {
			err := groups.record(pgid)
			serveAgentGroup(pgid, err)
			return err
		}
	}
	serveBuilt(opts)
	sess := agent.New(opts)
	engOpts := engine.HostOptions(row.CrazeID, &sessions.Store{KnownProvider: knownProvider}, indexCWD, p.Name())
	engOpts.MintedCrazeSessionID = minted
	if f.unattended {
		engOpts.Index.Unattended = f.unattendedRecord()
		engOpts.AsksDoNotPin = true
	}
	// The session's web search choice goes on every row it writes (plan 051
	// F.3), attended or not — so not in the unattended record above, whose
	// presence marks a session unattended — and every load applies it
	// (sessionOptions). It is the effective one sessionOptions settled: a new
	// session's flag, or a load's recorded choice, which no command line
	// carries again (serveBody refuses the flags). A load's host writes it
	// too, so a row the index's cap evicted while the session ran, or before
	// its first write, is recreated with it rather than without (C6 review
	// F2).
	engOpts.Index.WebSearch = opts.WebFlag.String()
	// The index writes the same title as the user's once the session has its
	// id (plan 043 P10): the row is pinned to it, as after a /rename.
	engOpts.Index.Title = title
	// The model catalog cache (plan 030 §3.14): each catalog the agent
	// installs is recorded for the session list's /model, off the engine's
	// locks (catalogRecorder). Closed when this returns, after the stop
	// sequence, so a catalog installed just before it is still recorded.
	catalogs := newCatalogRecorder(runEnv, p, sess.Snapshot, out)
	defer catalogs.close()
	if catalogs != nil {
		engOpts.CatalogChanged = catalogs.changed
	}
	eng, err := engine.New(sess, engOpts)
	if err != nil {
		_ = sess.Close()
		return exitf(1, "craze serve: %v", err)
	}
	// The idle watcher hears the server's attachments from before the engine
	// is served, so no attach can come ahead of its count (plan 030 §3.6).
	ticks, now, stopTicks := idleTicks()
	defer stopTicks()
	idle := newIdleWatcher(ctl.server, eng, ctl.host.Lost, now, f.unattended, out)
	// Before the engine is served: no stop reaches the host ahead of this. An
	// identity that cannot be read leaves a record with no owner: no evidence.
	self, _ := rundir.ProcessIdentity(os.Getpid())
	lc.setRecord(func(cause string) {
		r := rundir.StopRecord{Cause: cause, Turn: eng.State().Turn, At: time.Now().UTC(), PID: os.Getpid(), PIDStart: self.Start}
		if err := rundir.WriteStopRecord(runEnv, hostID, r); err != nil {
			fmt.Fprintf(out, "craze serve: the stop's record: %v\n", err)
		}
	})
	published := rh.publish(eng)
	fmt.Fprintf(out, "craze serve: host %s serving session %s (%s) in %s\n",
		hostID, eng.State().CrazeSessionID, p.Name(), indexCWD)
	serveServing()

	h := &serveHost{rh: rh, eng: eng, lc: lc, log: out, ready: f.ready, groups: groups, started: make(chan struct{}), outliveSpawner: f.outliveSpawner}
	go func() {
		defer close(h.started)
		// An unattended host never does (plan 041 X17): a delegation is not a
		// decision about the next plain craze's provider.
		h.start(persistsProvider(cmd, &f.tuiFlags, loading) && !f.unattended, resolvedProvider{Provider: p, Fallback: resolved.Fallback})
	}()
	go idle.run(ticks, lc.stopping, lc.request)
	if f.ready == nil {
		published = nil
	}
	h.wait(sigs, published)
	h.stop()
	return nil
}

// choiceRefusal is craze serve refusing the session it was asked to run, as
// opposed to failing to come up (plan 030 X24, astra r7-c4 2): no such row,
// one that cannot run where it ran, a spawn flag the row's provider cannot
// take, a claim to try again. It carries the refusal whole — its exit code
// and its words (diagnose finds the *exitError through it) — and marks it
// for the ready line (hostspawn.ReadyLine.Refused), so the launcher shows a
// picker's choice refused as that picker's error row, and a host that could
// not bind its socket as the start failure it is.
type choiceRefusal struct{ err error }

func (r *choiceRefusal) Error() string { return r.err.Error() }
func (r *choiceRefusal) Unwrap() error { return r.err }

// refusedChoice marks err a refusal of the session asked for (choiceRefusal);
// nil stays nil.
func refusedChoice(err error) error {
	if err == nil {
		return nil
	}
	return &choiceRefusal{err: err}
}

// controlSocketRefusal is craze serve's answer to a control socket switched
// off (plan 030 §3.3's last bullet): a usage error, exit 2, since a headless
// host would be reachable through nothing at all. why is controlSocketOn's
// line for a switch it could not read, "" for an explicit false.
func controlSocketRefusal(why string) error {
	why = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(why), "craze: control socket off: "))
	if why == "" {
		why = "control_socket = false in config.toml, or " + controlSocketEnv + " is false"
	}
	return usagef("craze serve: the control socket is off (%s), and a headless host is reachable only through it", why)
}

// absDir is dir made absolute, or dir as it is when it cannot be: the index
// keys rows by the absolute workspace (runTUI's indexCWD).
func absDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// loadID is craze serve's --load, parsed (plan 030 §3.3, §3.12): a craze
// session id, or for an index row that has none — a legacy row — its provider
// and the provider's session id, the index's own key.
type loadID struct {
	crazeID   string
	provider  string
	sessionID string
}

func (id loadID) String() string {
	if id.crazeID != "" {
		return id.crazeID
	}
	return id.provider + ":" + id.sessionID
}

// loadID parses --load: nil when it was not given. A craze id is a token
// (rundir.ValidToken: it names a lock file); <provider>:<sessionId> names a
// provider this build knows and a session id that is not blank. Anything else
// is a usage error, before anything is read.
func (f *serveFlags) loadID(cmd *cobra.Command) (*loadID, error) {
	if f.load == "" && (cmd == nil || !cmd.Flags().Changed("load")) {
		return nil, nil
	}
	if prov, sid, ok := strings.Cut(f.load, ":"); ok {
		if _, err := agent.ProviderByName(prov); err != nil {
			// A retired provider's session is named on purpose and cannot be
			// loaded by its successor: explained, exit 1 (plan 060 A2).
			if note := retired.Note(prov); note != "" {
				return nil, exitf(1, "craze serve: --load %q: that session's provider %q is not one this craze can resume; %s", f.load, prov, note)
			}
			return nil, usagef("craze serve: --load %q: unknown provider %q (want %s)", f.load, prov, providerIDs)
		}
		if strings.TrimSpace(sid) == "" {
			return nil, usagef("craze serve: --load %q names no session id", f.load)
		}
		return &loadID{provider: prov, sessionID: sid}, nil
	}
	if !rundir.ValidToken(f.load) {
		return nil, usagef("craze serve: --load %q is neither a craze session id nor <provider>:<session id>", f.load)
	}
	return &loadID{crazeID: f.load}, nil
}

// loadRow is the index row --load names: for a craze id, the newest of the
// rows that carry it (one thread of work loaded into another agent session
// keeps its id, SD-22); for <provider>:<sessionId>, the row of that key. A row
// of a provider this build cannot load, one another provider's than an explicit
// --provider's (filter, the root's --continue rule), and none at all are exit
// 1; so is an index craze cannot read.
func loadRow(id loadID, filter string) (sessions.Row, error) {
	index := &sessions.Store{KnownProvider: knownProvider}
	var (
		row sessions.Row
		ok  bool
		err error
	)
	if id.crazeID != "" {
		var rows map[string]sessions.Row
		if rows, err = index.ByCrazeID(); err == nil {
			row, ok = rows[id.crazeID]
			// ByCrazeID reads every row, known or not: a retired provider's
			// is explained rather than missing (plan 060 A2).
			if note := retired.Note(row.Provider); ok && note != "" {
				return sessions.Row{}, exitf(1, "craze serve: --load %q: that session's provider %q is not one this craze can resume; %s", id.crazeID, row.Provider, note)
			}
			ok = ok && knownProvider(row.Provider)
		}
	} else {
		row, ok, err = index.Find(id.provider, id.sessionID)
	}
	msg := "craze serve: no session " + id.String()
	if filter != "" {
		msg += " for provider " + filter
	}
	switch {
	case err != nil:
		return sessions.Row{}, exitf(1, "%s: %v", msg, err)
	case !ok, filter != "" && row.Provider != filter:
		return sessions.Row{}, exitf(1, "%s", msg)
	}
	return row, nil
}

// loadWorkspace is the workspace a --load runs in: its row's own, where the
// session ran and where its agent can load it again (a grok session is bound
// to its workspace), and the directory its index row is keyed by. The spawner
// passes --workspace too; one that names another directory is a usage error
// rather than a session loaded somewhere it never ran. A row whose workspace
// is no longer a directory is exit 1.
func loadWorkspace(cmd *cobra.Command, flag string, row sessions.Row) (string, error) {
	if flag != "" || (cmd != nil && cmd.Flags().Changed("workspace")) {
		ws, err := resolveWorkspace(flag)
		if err != nil {
			return "", err
		}
		if !sameDir(absDir(ws), row.CWD) {
			return "", usagef("craze serve: --load names a session that ran in %s, not in --workspace %s", row.CWD, absDir(ws))
		}
	}
	if st, err := os.Stat(row.CWD); err != nil || !st.IsDir() {
		return "", exitf(1, "craze serve: that session ran in %s, which is no longer a directory", row.CWD)
	}
	return row.CWD, nil
}

// serveHost is a running craze serve: its socket and claims (runHost), its
// engine, its lifecycle coordinator and its log; for a spawned host, its
// ready pipe; its process-group record; and started, closed once
// the session's start (serveHost.start, on a goroutine of its own) has
// returned.
type serveHost struct {
	rh      *runHost
	eng     *engine.Engine
	lc      *hostLifecycle
	log     io.Writer
	ready   *readyPipe
	groups  *agentGroups
	started chan struct{}
	// outliveSpawner is --outlive-spawner: a ready line its spawner did not
	// take is said on the log, and the host serves on (announce).
	outliveSpawner bool
}

// start starts the session, on a goroutine of its own. A failure is said once
// on the log; the engine keeps it (StartFailed), and every client that
// attaches is told so. A start that succeeded writes the provider as the next
// plain craze's default when persist says the run may (persistsProvider), with
// persistProvider's own rules — a fallback and a hidden provider are never
// written — exactly as the TUI's startedMsg does.
//
// It is the TUI's startCmd: context.Background, since what ends a start in
// flight is the engine's close, which closes the session under it — and a
// start that returns after the close finds a closed engine, whose Started is
// a no-op.
func (h *serveHost) start(persist bool, p resolvedProvider) {
	if err := h.eng.Start(context.Background()); err != nil {
		select {
		case <-h.lc.stopping:
			// The stop closed it; that is not a start that failed.
		default:
			fmt.Fprintf(h.log, "craze serve: the session did not start: %v\n", err)
		}
		return
	}
	if persist {
		if err := persistProvider(p); err != nil {
			fmt.Fprintf(h.log, "craze: not saving the provider: %v\n", err)
		}
	}
}

// loginSessionHint is what a host on macOS adds to a start that failed
// because its agent exited (agent.Options.StartErrExitHint; plan 035 P3,
// SF-126), when its audit session lacks the GUI login's graphic access
// (rundir.GUISession): "" otherwise, and on every other OS. A host inherits
// its login session from whoever spawned it — craze moves no process into
// another — so a host the hub created runs in the hub's, and one a TUI
// launched in that terminal's. A login keychain is unlocked only in
// the GUI login session; whether it is what failed this start, the flag
// cannot say (a keychain can be locked in the GUI session too, or unlocked by
// hand over ssh), so the hint says "if". hubPID, the hub that created the
// host (--hub-pid), is the one to stop; a host with none was launched from a
// terminal, which is what has to change. One line, craze's own words.
func loginSessionHint(hubPID int) string {
	if _, gui, known := rundir.GUISession(); !known || gui {
		return ""
	}
	hint := "; this session runs outside your macOS login session (its launcher was started over ssh): " +
		"if the agent needs the login keychain,"
	if hubPID > 0 {
		return hint + fmt.Sprintf(" stop the hub with kill %d (no session ends) and run this again "+
			"from a terminal in your Mac's login session (a Roost tab, Terminal.app)", hubPID)
	}
	return hint + " start this session from a terminal in your Mac's login session (a Roost tab, Terminal.app)"
}

// wait parks craze serve's goroutine until the host is asked to stop: a
// session.stop the server took (hostLifecycle.stopFunc), or SIGINT or SIGTERM
// on sigs, which it asks for itself. A SIGHUP is a line on the log and nothing
// else: the terminal that started a foreground host has gone, and the session
// runs on. published is closed once the registry entry carries the session's
// identity, when a spawned host announces itself (announce); nil for a host
// run by hand, which has no one to tell.
func (h *serveHost) wait(sigs <-chan os.Signal, published <-chan struct{}) {
	for {
		select {
		case <-h.lc.stopping:
			return
		case <-published:
			published = nil
			h.announce()
		case sig := <-sigs:
			if sig == syscall.SIGHUP {
				fmt.Fprintln(h.log, "craze serve: hangup ignored; the session runs on")
				continue
			}
			h.lc.request(agent.StopCauseSignal, signalName(sig))
		}
	}
}

// announce writes the ready line (plan 030 §3.4): the host, its socket, its
// session and the craze serving it, now that a resolver can find the session
// by its craze id in the registry. A launcher that did not take it — gone, or
// done waiting — has left a host nobody knows it spawned, which stops rather
// than live on unattended.
func (h *serveHost) announce() {
	if serveAnnouncing(h.ready) {
		return
	}
	err := h.ready.send(hostspawn.ReadyLine{
		OK:             true,
		HostID:         h.rh.ctl.host.ID(),
		Socket:         h.rh.ctl.host.Socket(),
		CrazeSessionID: h.eng.State().CrazeSessionID,
		CrazeVersion:   version.Version,
	})
	serveAnnounced(err)
	if err != nil {
		fmt.Fprintf(h.log, "craze serve: the launcher did not take the ready line: %v\n", err)
		if h.outliveSpawner {
			// A reload's host (craze send): registered and serving, maybe
			// prompted by another sender already — it serves on, and idles
			// out as any host does.
			fmt.Fprintln(h.log, "craze serve: serving on: this host outlives its spawner")
			return
		}
		h.lc.request(agent.StopCauseLostOwner, "its launcher went before it was ready")
	}
}

// signalName is how the log names a stop signal.
func signalName(sig os.Signal) string {
	switch sig {
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGTERM:
		return "SIGTERM"
	}
	return sig.String()
}

// stop is the stop sequence (plan 030 §3.6a), run once, on craze serve's own
// goroutine, after the first stop request, whose cause is latched and whose stop
// record is written already (hostLifecycle.latch):
//
//  0. the registry entry is marked stopping (plan 046 B4), before anything
//     else of the stop can be observed, so no roster lists the host from
//     here: a signal's, the idle exit's and a lost socket's mark — a
//     session.stop's was written before its receipt was queued
//     (control.Options.StopAccepted), and this is then a no-op;
//  1. the stop's cause is noted in the session's journal (a host_stop diag,
//     its words under cause and what began it under stopCause): a
//     session.stop's, a signal's, the idle exit's, a lost socket's — the one
//     record of why a host ended that is not a connection's;
//  2. attaches are refused closing from here: the stop's own attach fence,
//     never lowered (a session.stop raised the server's own already, and the
//     idle exit its close fence; this is one more that is never lowered, and
//     the one a signal's stop has);
//  3. the engine's own close — today's quit: it authors a running turn's
//     ending, carrying what began the stop, and every parked ask's, closes the
//     agent, and ends every attachment's stream with reset{session_closed}
//     once what each admitted is written;
//  4. S2's close order (controlHost.close): the flush wait, Server.Close, the
//     registry entry, the socket, the host lock;
//  5. the session's start joined (joinStart), bounded by serveStartJoin;
//  6. the session claims released — only once the start has returned
//     (astra r6-fix3): a start still running may hold what the claim stands
//     for, a native load's transcript lock inside harness.Open among them,
//     and a claim released ahead of it would let a second host claim the
//     session and fail on that lock;
//  7. last, the host's record of its process groups removed: its agents and its
//     shell commands, background jobs among them, have ended by now.
//
// A start that has not joined within the bound: this host kills the agents it
// recorded itself (killOwnAgents: SIGTERM, a grace, SIGKILL, each group only
// while it is provably the agent's) and removes the record — a launcher that
// could have acted on it may be long gone — and leaves the claims to the
// process's exit, which ends the stalled start and everything it holds at
// the same moment.
//
// Every request after the first has joined this one; runServe returns once it
// is done, and the process exits 0.
func (h *serveHost) stop() {
	teardownStep("stopping")
	h.rh.markStopping()
	cause, why := h.lc.cause()
	fmt.Fprintf(h.log, "craze serve: stopping: %s\n", why)
	h.eng.Note(journal.DiagNote{Kind: journal.DiagHostStop, Fields: map[string]any{"cause": why, "stopCause": cause}})
	_, _ = h.rh.ctl.server.FenceAttaches()
	teardownStep("fenced")
	_ = h.eng.CloseFor(cause)
	teardownStep("engine closed")
	h.rh.closeSocket()
	teardownStep("joining")
	if !h.joinStart() {
		teardownStep("join timed out")
		h.killOwnAgents()
		h.rh.keepClaims()
		return
	}
	teardownStep("joined")
	h.rh.releaseClaims()
	h.groups.close()
}

// joinStart waits for the session's start to return, bounded by
// serveStartJoin, and reports whether it did (astra r5-c3 3). The engine's
// close ends every agent the session has adopted, but a start can be caught
// between spawning an agent — recorded already — and adopting it
// (agent.Options.AgentGroup runs in that window): the close finds no agent to
// end, and the start, finding the session closed, ends that one itself before
// it returns. Until then the record is the one thing that still names that
// agent, so it stays, and stays open: a spawn finishing meanwhile is recorded
// too.
func (h *serveHost) joinStart() bool {
	select {
	case <-h.started:
		return true
	case <-time.After(serveStartJoin):
		fmt.Fprintln(h.log, "craze serve: the session's start had not returned when the host stopped")
		return false
	}
}

// killOwnAgents is a stopping host's own last resort for a start that did not
// join (astra r6-fix3): every agent process group it recorded that is still
// provably the agent's is sent SIGTERM, given serveAgentTermGrace, and sent
// SIGKILL if it is still there, and the record is removed. It is the
// spawner's KillAgents, run by the host itself before it exits — a record
// left for a launcher that has gone is an agent nobody ends. A host run by
// hand has no agents in its record, only the shell commands its close has ended.
func (h *serveHost) killOwnAgents() {
	// Nothing is recorded from here: a spawn the stalled start finishes now
	// is refused its record, which fails that start and ends its agent.
	h.groups.seal()
	hostspawn.KillRecordedAgents(h.groups.path, os.Getpid(), h.groups.owner.Start, serveAgentTermGrace, func(format string, args ...any) {
		fmt.Fprintf(h.log, "craze serve: "+format+"\n", args...)
	})
}
