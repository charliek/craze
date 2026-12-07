package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/backend"
	"github.com/charliek/craze/internal/hub"
	"github.com/charliek/craze/internal/modelcache"
	"github.com/charliek/craze/internal/roster"
	"github.com/charliek/craze/internal/rundir"
	"github.com/charliek/craze/internal/sessions"
	"github.com/charliek/craze/internal/tui"
)

// sessionList is tui.Config.Sessions on the launch path (plan 030 §3.9): the
// list's roster over this user's registry and this CRAZE_HOME's index; a
// running session opened over its host's socket; a saved one loaded by a
// host spawned for it (openSaved, as the resume picker's choice is loaded); a
// new one spawned; and a stop sent over a connection of its own. Only a launch
// has one: under the opt-out the TUI hosts its session in process, and
// closing a backend there would close its engine, so there is no list.
//
// It lives as long as its launcher: nothing starts after finish, whatever is
// in flight then is cancelled, and a backend it answered whose session never
// came up in the TUI is closed there (finish) — a running one's host, never
// this launch's, is left alone. A host it spawned is this launch's to stop
// (listHost): finish stops it unless a session opened on it came up in the
// TUI or the list left it running (LeaveRunning), as it stops a launch's
// spawn nobody adopted (sol r17-c9 1); whose it is is decided per host, under
// the launcher's lock, never by whichever caller got there first (sol r20-c9r
// 1–2).
type sessionList struct{ l *launcher }

// It starts new sessions from the list (plan 030 §3.13): the list's input is
// drawn under the rows. It says which providers those sessions could run, so
// the input's /provider dims and refuses one that cannot start (plan 036
// §3.3).
var (
	_ tui.SessionStarter             = sessionList{}
	_ tui.ProviderAvailabilitySource = sessionList{}
)

// Roster opens the list's roster through the hub (hub.Roster, plan 032
// §3.13): it returns at once, its running rows the hub's roster
// subscription's — the hub of this HOME and CRAZE_HOME (the launcher's env,
// the process's), started on demand — or, when the hub cannot be had, the
// list's own poller's over this user's registry; its saved rows the index of
// this CRAZE_HOME's, read whole — roster.SavedSessions offers only the
// providers this build can resume, after it has taken each craze id's newest
// title from every row, as the hub's sessions.saved does (savedSessions). A
// row the hub lists carries no socket: Open, Stop and Cancel resolve it from
// the registry when they act (entryOf).
func (s sessionList) Roster() tui.SessionRoster {
	return hub.Roster(s.l.env, &sessions.Store{})
}

// errNotReachable is a running row acted on whose host the registry no longer
// lists: a row the hub listed names its host by id alone, and a host gone
// from the registry has no socket to reach it by.
var errNotReachable = errors.New("session not reachable")

// entryOf is the registry entry ref's running session is reached by: its
// host as its row names it, with the socket the registry lists for that host
// id now when the row carries none — a row the hub listed (§3.13: no socket
// crosses the wire) — and errNotReachable when the registry lists no such
// host. The session it names is the row's, never whatever the host serves
// by now.
func (s sessionList) entryOf(ref roster.Ref) (rundir.Entry, error) {
	h := ref.Host
	if h.Socket == "" {
		e, ok := hostEntry(s.l.env, h.ID)
		if !ok || e.Socket == "" {
			return rundir.Entry{}, errNotReachable
		}
		h.Socket = e.Socket
	}
	return h.Entry(), nil
}

// ProviderAvailability is the providers /provider offers, with their states
// (plan 036 §3.3): the availability check's TUI column as a session the list
// starts resolves its binary — the launch's own provider's --agent-bin and
// CRAZE_AGENT_BIN, any other's [agents] or PATH (spawnFor) — over the
// picker's rows, the launch's resolved provider their configured default
// (pickerAvailability). Nothing is cached: each opening of /provider asks
// again, so a binary installed since, or gone, shows.
func (s sessionList) ProviderAvailability() []tui.ProviderAvail {
	return pickerAvailability(s.l.launchProvider(), s.l.flags.agentBin, s.l.resolved.Provider)
}

// RecentDirs is the `@` picker's recent directories (plan 030 §3.15): up to
// n workspaces of this CRAZE_HOME's index, newest first, that are still
// directories (sessions.Store.RecentDirs).
func (s sessionList) RecentDirs(n int) ([]sessions.RecentDir, error) {
	return (&sessions.Store{KnownProvider: knownProvider}).RecentDirs(n)
}

// ModelCatalog is the list's /model for an ACP provider (plan 030 §3.14): the
// catalog a detached host of provider last recorded in this user's cache tree
// (catalogRecorder, internal/modelcache) — HOME's, whatever CRAZE_HOME says,
// as the registry is — and false with none: no cache yet, a tree that fails
// validation, a file craze did not write. A model with no name of its own is
// named by its id.
func (s sessionList) ModelCatalog(provider string) (tui.ModelCatalog, bool) {
	dir, err := rundir.CatalogDir(s.l.env, false)
	if err != nil {
		return tui.ModelCatalog{}, false
	}
	c, err := modelcache.Read(dir, provider)
	if err != nil {
		return tui.ModelCatalog{}, false
	}
	out := tui.ModelCatalog{ObservedAt: c.ObservedAt, Models: make([]agent.ModelInfo, 0, len(c.Models))}
	for _, m := range c.Models {
		name := m.Name
		if name == "" {
			name = m.ID
		}
		out.Models = append(out.Models, agent.ModelInfo{ID: m.ID, Name: name})
	}
	return out, true
}

// Open is ref's session as a backend the TUI adopts: a running one's host
// dialled and attached (open) — a host Spawn started stays this launch's to
// decide (listHost) — a saved one's row loaded (openSaved: the host serving
// it already if there is one, else a spawn with --load in the row's own
// workspace).
func (s sessionList) Open(ref roster.Ref) (backend.Backend, error) {
	if ref.Saved != nil {
		return s.l.openSaved(*ref.Saved)
	}
	e, err := s.entryOf(ref)
	if err != nil {
		return nil, &launchError{msg: "craze: " + err.Error(), err: err}
	}
	return s.l.open(e)
}

// Spawn starts a host for spec's new session and answers its ref, for Open
// (spawnFor): the host is recorded as this launch's to stop (listHost).
func (s sessionList) Spawn(spec tui.SpawnSpec) (roster.Ref, error) { return s.l.spawnFor(spec) }

// LeaveRunning keeps the host ref names, which Spawn started, running at
// quit: finish no longer stops it (leaveRunning). Its error says it cannot —
// craze is exiting and finish has decided, or the host was stopped because
// it could not be reached.
func (s sessionList) LeaveRunning(ref roster.Ref) error {
	if ref.Saved != nil {
		return nil
	}
	return s.l.leaveRunning(ref.Host.ID)
}

// errStopSaved is Stop of a saved session: nothing runs to stop.
var errStopSaved = errors.New("craze: that session is not running")

// Stop sends session.stop to ref's host over a connection of its own and
// answers once the host has taken it (stopHost): the host's own stop
// sequence ends the session. A host that cannot stop — an older craze — is
// the protocol's refusal, stop_unsupported.
func (s sessionList) Stop(ref roster.Ref) error {
	if ref.Saved != nil {
		return errStopSaved
	}
	e, err := s.entryOf(ref)
	if err != nil {
		return err
	}
	return stopHost(e)
}

// Cancel clears ref's queue and cancels its running turn on its host, over a
// connection of its own (cancelHost): the list's ctrl+x on a working or
// asking row (plan 030 §3.10).
func (s sessionList) Cancel(ref roster.Ref) error {
	if ref.Saved != nil {
		return errStopSaved
	}
	e, err := s.entryOf(ref)
	if err != nil {
		return err
	}
	return cancelHost(e)
}

// open dials the host e names as the TUI's client and attaches — as the
// direct reattach does, so a host that is stopping (it answers hello and
// refuses every attach closing) is an error here and never the TUI's failed
// start (X55) — within dialTimeout, and records it for finish: closed if its
// session never comes up in the TUI. A host this launch's Spawn started
// stays the launch's to decide (listHost): stopped at finish unless a session
// opened on it came up in the TUI or the list left it running, and stopped at
// once if it cannot be opened — nobody else would ever stop it (dialHost's
// rule) — but only when no other open of it is in flight or holds it open
// still, and no session on it came up in the TUI, so a caller that failed
// never stops a session another opened (sol r20-c9r 1). A backend it answered
// tells the launcher when it is closed (launchedBackend.release), so one the
// TUI has let go of holds nothing (sol r21-c10r 1). Any other host is never
// this launch's to stop.
func (l *launcher) open(e rundir.Entry) (backend.Backend, error) {
	done, err := l.begin()
	if err != nil {
		return nil, err
	}
	defer done()
	lh, err := l.openStart(e.HostID)
	if err != nil {
		return nil, &launchError{msg: "craze: that session cannot be reached: " + err.Error(), err: err}
	}
	ref := hostRef{entry: e, held: true}
	if lh != nil {
		ref = lh.ref
	}
	ctx, cancel := context.WithTimeout(l.ctx, dialTimeout)
	defer cancel()
	s, err := spawnDial(ctx, ref.entry.Socket, l.sessionOptions(ref))
	if err == nil {
		if err = s.Attach(ctx); err != nil {
			_ = s.Close()
		}
	}
	if err != nil {
		l.openEnd(lh, nil)
		return nil, &launchError{msg: "craze: that session cannot be reached: " + sanitizeLine(err.Error()), err: err}
	}
	b := &launchedBackend{Session: s, ref: ref}
	if lh != nil {
		b.released = func() { l.openClosed(lh) }
	}
	l.openEnd(lh, b)
	return b, nil
}

// openSaved resumes the saved session row names, the list's enter on a saved
// row (plan 030 §3.12): the session is loaded by the host serving it already
// — a row the list showed saved that has started running since is the
// holder's: attached to directly, or through the held answer's rendezvous
// (spawn) — or else by a host spawned for it with --load: the row's craze id,
// or for a legacy row <provider>:<sessionId> (loadArg, R2-6; its host gives it
// its craze id under its own claim, so two resumes of one legacy row end as
// one host, the other attached to it held). Either way the backend is this
// launch's as any launch's is (take): kept at quit once its session came up
// in the TUI, its host stopped otherwise — a holder's never.
//
// The row decides where and as what the session runs (X13): its workspace,
// its provider. The command line's session flags were for its own session,
// not for every session the list resumes, so a resume passes only what any
// spawn of this launch takes — the permission mode, the host-status switch,
// and --agent-bin, the launch's agent binary, when
// the row's provider is the launch's own (hostOptions, plan 032 §3.11, P7:
// any other's host takes neither it nor CRAZE_AGENT_BIN, and finds its own in
// `[agents]` or on PATH) — and never --provider (a filter on a load, which
// would refuse a row of another provider), --workspace, --model, --effort,
// --fast/--no-fast, --ask or --plan; a held session attached to leaves no
// note of flags ignored.
//
// A row this craze cannot run is refused before anything is spawned
// (savedRunnable), a *tui.Refusal as the host's own refusal of it would be.
func (l *launcher) openSaved(row sessions.Row) (backend.Backend, error) {
	p, err := savedRunnable(row)
	if err != nil {
		return nil, err
	}
	f := l.flags
	f.cont, f.resume = false, false
	f.workspace, f.provider, f.model = "", "", ""
	f.effort = ""
	f.setFast(nil)
	f.ask, f.plan = false, false
	return l.spawn(l.hostOptions(f, p, loadArg(row)), row.CrazeID, false)
}

// savedRunnable is the provider of a saved row this craze can resume, or the
// refusal of one it cannot, in the host's own words for it (loadID,
// loadWorkspace) — the list shows them on its hint line: a provider this
// build does not know, or cannot load (the index is read with the resume
// picker's filter, so the list offers none, but a row is held to it here
// again), and a workspace that is no longer a directory, where the session's
// agent could not load it again. A retired provider's row is explained with
// its note (plan 060 A2). An empty provider is the default's, as ever.
func savedRunnable(row sessions.Row) (agent.Provider, error) {
	p, err := agent.ProviderByName(row.Provider)
	if err != nil || !p.Resumable() {
		return agent.Provider{}, &tui.Refusal{Err: fmt.Errorf("craze: that session's provider %q is not one this craze can resume%s", row.Provider, retiredSuffix(row.Provider))}
	}
	if st, err := os.Stat(row.CWD); err != nil || !st.IsDir() {
		return agent.Provider{}, &tui.Refusal{Err: fmt.Errorf("craze: that session ran in %s, which is no longer a directory", row.CWD)}
	}
	return p, nil
}

// listHost is a host the session list's Spawn started, by host id in
// launcher.spawned for the launcher's life: the launch's to stop, decided per
// host and never per caller — the TUI may open it more than once, at the same
// time too, leave it running, and quit while it does (sol r20-c9r 1–2). Every
// field is read and written under the launcher's lock.
//
//   - An open that cannot reach it stops it at once, since nobody else would
//     (openEnd) — only when no other open of it is in flight, none that
//     attached is still open (a backend the TUI closed — a switch away from
//     it, a dial it no longer wanted — holds nothing: openClosed), no session
//     on it came up in the TUI, and it was not left running.
//   - finish stops it unless it was left running, or a session opened on it
//     came up in the TUI (acknowledged): the launch's own rule, by host.
//   - LeaveRunning keeps it, unless finish has decided or it was stopped.
type listHost struct {
	ref hostRef
	// opening counts the opens of it in flight, opened the ones that
	// attached whose backends are not closed yet (their backends are the
	// launch's launched; each tells openClosed when it is closed).
	opening, opened int
	// left: LeaveRunning kept it. stopped: an open that could not reach it
	// stopped it (openEnd), and nothing opens it again.
	left, stopped bool
}

// errSpawnStopped is an open or a LeaveRunning of a host Spawn started that
// an earlier open could not reach, and so stopped.
var errSpawnStopped = errors.New("its host did not answer, and was stopped")

// openStart counts an open of the host hostID names in flight, answering its
// listHost when Spawn started it (nil for any other host): from here to
// openEnd no other caller can stop it.
func (l *launcher) openStart(hostID string) (*listHost, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lh := l.spawned[hostID]
	switch {
	case lh == nil:
		return nil, nil
	case lh.stopped:
		return nil, errSpawnStopped
	}
	lh.opening++
	return lh, nil
}

// openEnd is an open's outcome: b the backend it attached, nil when it
// could not. The backend is recorded for finish; a host Spawn started that
// this open could not reach is stopped — decided under the lock, done outside
// it — when nothing else holds it: no open of it in flight, none that
// attached still open, no session on it come up in the TUI, not left running.
func (l *launcher) openEnd(lh *listHost, b *launchedBackend) {
	l.mu.Lock()
	if b != nil {
		l.launched = append(l.launched, b)
	}
	stop := false
	if lh != nil {
		lh.opening--
		switch {
		case b != nil:
			lh.opened++
		case lh.opening == 0 && lh.opened == 0 && !lh.left && !l.cameUpLocked(lh.ref.entry.HostID):
			lh.stopped, stop = true, true
		}
	}
	l.mu.Unlock()
	if stop {
		lh.ref.abandon()
	}
}

// openClosed is a backend open answered for lh's host being closed (sol
// r21-c10r 1): it holds the host no more. Nothing is stopped here — a host
// the TUI let go of is finish's to decide, or a later open's that cannot
// reach it (openEnd).
func (l *launcher) openClosed(lh *listHost) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lh.opened--
}

// cameUpLocked says a session came up in the TUI on the host hostID names —
// on any backend of it the launch answered (finish's rule): such a host is
// the user's, and no failed open stops it. l.mu is held.
func (l *launcher) cameUpLocked(hostID string) bool {
	for _, b := range l.launched {
		if b.ref.entry.HostID == hostID && b.acked.Load() {
			return true
		}
	}
	return false
}

// spawnFor spawns a host for spec's new session (plan 030 §3.13): spec's
// workspace, provider and model, and its permission mode where it has one —
// the session the list was opened from's (Claude Code's rule), else the
// launch's --force/--no-force. It answers the host's ref as the roster names
// it, which Open dials; a spawn that failed is a start failure or a refusal
// as a launch's is (launchFailure).
//
// Of the command line's own session flags a new session from the list takes
// only what every spawn of this launch takes, as a resume from the list does
// (openSaved, X111): the host-status switch, and --agent-bin, the launch's
// agent binary, when spec's provider is the
// launch's own — a host of any other provider takes neither it nor
// CRAZE_AGENT_BIN, which is left out of its environment, and finds its binary
// in `[agents]` or on PATH (hostOptions, plan 032 §3.11, P7). Never --ask or
// --plan: they were the command line's own session's mode, not every session
// the list starts (plan 030 C15; per-dispatch modes are not built). Its
// effort and fast setting are spec's own (plan 032 §3.11), never the
// command line's.
//
// Its provider reaches the host as --provider — which the host persists as
// the next plain craze's default after a start that succeeded — except, as
// newBackend's rule is, when it is the launch's resolved default that was
// only a fallback (a retired or unknown id in the environment or the config)
// and the user did not pick it (spec.ProviderPicked): a new session that
// inherited it from the session the list came from leaves the host to
// resolve the same fallback, which writes nothing, and config.toml is left
// as it is (plan 060 A2).
func (l *launcher) spawnFor(spec tui.SpawnSpec) (roster.Ref, error) {
	done, err := l.begin()
	if err != nil {
		return roster.Ref{}, err
	}
	defer done()
	f := l.flags
	f.cont, f.resume = false, false
	f.workspace, f.provider, f.model = spec.Workspace, spec.Provider.Name(), spec.Model
	if !spec.ProviderPicked && l.resolved.Fallback && f.provider == l.resolved.Provider.Name() {
		f.provider = ""
	}
	f.effort = spec.Effort
	f.setFast(spec.Fast)
	f.ask, f.plan = false, false
	switch spec.PermissionMode {
	case backend.PermissionBypass:
		f.force, f.noForce = true, false
	case backend.PermissionPrompt:
		f.force, f.noForce = false, true
	}
	ref, err := spawnHost(l.ctx, l.hostOptions(f, spec.Provider, ""))
	if err != nil {
		return roster.Ref{}, launchFailure(err)
	}
	if !ref.held {
		// Recorded before the call is done, so finish — which waits for it
		// — finds it.
		l.mu.Lock()
		l.spawned[ref.entry.HostID] = &listHost{ref: ref}
		l.mu.Unlock()
	}
	return roster.Ref{Host: roster.HostOf(ref.entry)}, nil
}

// leaveRunning keeps the host hostID names, which Spawn started, running
// at quit: one decision under the launcher's lock, the lock finish takes to
// decide, so either finish finds it left or this finds finish has begun and
// says so (errLaunchOver) — never a nil answer for a host finish then stops
// (sol r20-c9r 2). A host an open could not reach was stopped then
// (errSpawnStopped). Nothing for a host Spawn did not start: it is not the
// launch's to stop.
func (l *launcher) leaveRunning(hostID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	lh := l.spawned[hostID]
	switch {
	case lh == nil, lh.left:
		return nil
	case lh.stopped:
		return errSpawnStopped
	case l.closed:
		return errLaunchOver
	}
	lh.left = true
	return nil
}

// begin counts one call of the launcher's in flight, which finish waits for,
// and refuses one after finish.
func (l *launcher) begin() (done func(), err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, errLaunchOver
	}
	l.inflight.Add(1)
	return l.inflight.Done, nil
}
