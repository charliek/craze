package cli

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/protocol"
	"github.com/charliek/craze/internal/remote"
	"github.com/charliek/craze/internal/rundir"
	"github.com/charliek/craze/internal/sessions"
	"github.com/charliek/craze/internal/version"
)

// Session ids on the command line (plan 041 §3.1 "Ids"): any form craze ps
// prints — the last eight characters of a craze id, a prefix, the whole id,
// a provider session id or a host id — resolved over the live hosts first, by
// matchSession's tiers (bridge.go), and the full craze id is what goes on the
// wire (G9). An id that names no live host is the session index's to place:
// a session it has a row for has ended (and `craze wait` says how to reload
// it), one it has none for is no session at all. The index's own resolution
// for a reload is `craze send`'s (§3.4), not this file's.

// sessionArg is the argument check of a command that takes one session id
// (wait, cancel, stop): more than one is a usage error here, before the
// root's hook runs; none is RunE's (sessionID), so the removed config
// variable's refusal, which the hook makes, still answers a bare `craze wait`
// (root.go: arguments are validated before the hook).
func sessionArg(cmd *cobra.Command, args []string) error {
	if len(args) <= 1 {
		return nil
	}
	return usagef("%s: takes one session id; see %s --help", cmd.CommandPath(), cmd.CommandPath())
}

// sessionID is the one session id args holds, or the usage error for none.
func sessionID(cmd *cobra.Command, args []string) (string, error) {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return "", usagef("%s: needs a session id (craze ps lists them); see %s --help", cmd.CommandPath(), cmd.CommandPath())
	}
	return args[0], nil
}

// resolveLive is the one live host serving the session id names (the file's
// comment), or why there is none: an id that is no valid token is a usage
// error; several live sessions matching is exit 1, naming them; none is
// liveGone's answer. what is the command, "craze wait", as its errors start;
// reload says whether the refusal of an ended session names `craze send`.
func resolveLive(env rundir.Env, what, id string, reload bool) (rundir.Entry, error) {
	if !rundir.ValidToken(id) {
		// Refused before a registry read builds a path (the bridge's rule).
		return rundir.Entry{}, usagef("%s: that is not a session id (craze ps lists them)", what)
	}
	entries, err := rundir.Hosts(env)
	if err != nil {
		return rundir.Entry{}, exitf(1, "%s: %s", what, sanitizeLine(err.Error()))
	}
	matches := matchSession(entries, id)
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return rundir.Entry{}, liveGone(what, id, reload)
	}
	return rundir.Entry{}, kindf(errkind.Usage, "%s: %d sessions match %s: %s", what, len(matches), id, sanitizeLine(formatEntries(matches)))
}

// liveGone is the refusal of an id no live host serves (§3.1): `the session
// has ended` when the session index has a row for it — with, when reload and
// its provider is one craze can load again, `craze send <short> <prompt>`,
// which reloads it (§3.4; reloadHint) — and `no session <id>` when it has
// none. An index that cannot be read places nothing: the id is no session.
func liveGone(what, id string, reload bool) error {
	rows := indexRows()
	matches := matchCrazeID(slices.Collect(maps.Keys(rows)), id)
	switch {
	case len(matches) == 0:
		return kindf(errkind.Config, "%s: no session %s", what, id)
	case len(matches) > 1:
		return kindf(errkind.Usage, "%s: the session has ended: %d ended sessions match %s", what, len(matches), id)
	case reload:
		return kindf(errkind.Stopped, "%s: the session has ended%s", what, reloadHint(rows, matches))
	}
	return kindf(errkind.Stopped, "%s: the session has ended", what)
}

// reloadHint is how an ended session is loaded again — ` (craze send <short>
// <prompt> reloads it)` (§3.4) — when the session index's craze ids matching
// it are exactly one, and the newest row of that one (rows, indexRows) is of
// a provider craze can load again (knownProvider); "" otherwise. A session
// of a retired provider (plan 060 A2), or of one this craze does not list,
// is offered no reload craze send would refuse.
func reloadHint(rows map[string]sessions.Row, matches []string) string {
	if len(matches) != 1 || !knownProvider(rows[matches[0]].Provider) {
		return ""
	}
	return " (craze send " + psShort(matches[0]) + " <prompt> reloads it)"
}

// endedHint is reloadHint for the session id names, over the session index
// read once.
func endedHint(id string) string {
	rows := indexRows()
	return reloadHint(rows, matchCrazeID(slices.Collect(maps.Keys(rows)), id))
}

// sessionLive reports whether a live host still serves session id, or may: a scan
// that missed a live host's entry cannot say none does.
func sessionLive(id string) bool {
	entries, unreadable, err := rundir.HostsScan(rundir.ProcessEnv())
	if err != nil || len(unreadable) > 0 {
		// Cannot tell: say the connection was lost, which sends the user to
		// the handle, not to a reload.
		return true
	}
	return slices.ContainsFunc(entries, func(e rundir.Entry) bool { return e.CrazeSessionID == id })
}

// hostState is a host's process as its record's identity reads it.
type hostState int

const (
	// hostUnnamed: the process cannot be told from another, or its identity
	// not read — an older host's record has no start time, some OSes no reader.
	hostUnnamed hostState = iota
	// hostRunning: the very process the record names is running.
	hostRunning
	// hostExited: no such process, its pid another's since, or a zombie.
	hostExited
)

// readHost reads e's process by its identity (rundir.ProcessIdentity): a pid
// alone may be a later process's, and a registry row alone says nothing of a host
// that was killed, or one that exited and removed it.
func readHost(e rundir.Entry) hostState {
	id, err := rundir.ProcessIdentity(e.PID)
	switch {
	case errors.Is(err, rundir.ErrNoProcess):
		return hostExited
	case err != nil:
		return hostUnnamed
	case id.Zombie:
		return hostExited
	case e.PIDStart == 0:
		return hostUnnamed
	case id.Start != e.PIDStart:
		return hostExited
	}
	return hostRunning
}

// hostScanned sees the registry read hostMarkedStopping makes, once it is made: a
// no-op, and the barrier a test kills a host at.
var hostScanned = func() {}

// hostMarkedStopping reports whether e's registry entry says its host has begun
// to stop (rundir.Entry.Stopping). An entry that is missing, or that cannot be
// read, says nothing: a killed host's is swept, by this very scan. Nor does one of
// another process at this host id, or either with no identity: the mark is the word
// of the very host e names, as its stop record is (rundir.StopRecord.OwnedBy).
func hostMarkedStopping(e rundir.Entry) bool {
	entries, err := rundir.Hosts(rundir.ProcessEnv())
	hostScanned()
	if err != nil {
		return false
	}
	i := slices.IndexFunc(entries, func(r rundir.Entry) bool { return r.HostID == e.HostID })
	if i < 0 || !entries[i].Stopping {
		return false
	}
	r := entries[i]
	return e.PID > 0 && e.PIDStart != 0 && r.PID == e.PID && r.PIDStart == e.PIDStart
}

// indexRows is every craze id the session index holds a row for, and its
// newest row (sessions.Store.ByCrazeID), whatever its provider; none for an
// index that cannot be read.
func indexRows() map[string]sessions.Row {
	rows, err := (&sessions.Store{}).ByCrazeID()
	if err != nil {
		return nil
	}
	return rows
}

// matchCrazeID is every craze id among ids that id names, by matchSession's
// tiers for a craze id (matchTiers): exactly, else as a suffix, else as a
// prefix.
func matchCrazeID(ids []string, id string) []string {
	return matchTiers(ids, id,
		func(c string) bool { return c == id },
		func(c string) bool { return strings.HasSuffix(c, id) },
		func(c string) bool { return strings.HasPrefix(c, id) },
	)
}

// entrySession is the craze session id a resolved entry serves, for the
// wire: its registry entry's, which a host writes once its engine has one —
// an entry without one serves a session not yet started, and names nothing a
// session-scoped method could take.
func entrySession(what string, e rundir.Entry) (string, error) {
	if e.CrazeSessionID == "" {
		return "", kindf(errkind.StartFailed, "%s: session %s has not started yet; try again in a moment", what, sanitizeLine(entryID(e)))
	}
	return e.CrazeSessionID, nil
}

// dialCLI dials the host e names as client what ("craze wait"), its peer
// checked, within dialTimeout: wait's, cancel's and stop's one connection.
func dialCLI(ctx context.Context, e rundir.Entry, what string) (*remote.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	return remote.Dial(ctx, e.Socket, remote.Options{
		Client:    protocol.ClientInfo{Kind: "cli", Name: what, Version: version.Version},
		PeerCheck: rundir.DialCheck(os.Geteuid()),
	})
}

// unreachable is a resolved session whose socket did not answer, or whose
// attach was refused: exit 1, carrying err (exitError.cause), which craze
// send reads a host closing its session from (plan 041 §3.4).
func unreachable(what string, e rundir.Entry, err error) error {
	return &exitError{code: 1, msg: what + ": session " + psShort(entryID(e)) + " is unreachable: " + sanitizeLine(err.Error()), cause: err, kind: errkind.ConnectionLost}
}
