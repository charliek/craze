package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/charliek/craze/internal/acp"
)

// Helpers for the tests of a session's catalog over the wire (grok's unified
// per-model catalog, the start settings): its model and options as strings,
// the status row's chips, the agent's own catalog, and a gate on the agent's
// config_option_update pushes.

// cfgString is a catalog as "id=value" pairs, in order: everything a control
// is drawn from, in one comparable string.
func cfgString(cfg []ConfigOption) string {
	out := make([]string, 0, len(cfg))
	for _, o := range cfg {
		out = append(out, o.ID+"="+o.Current)
	}
	return strings.Join(out, " ")
}

// wantOnModel asserts the snapshot's model and its whole catalog.
func wantOnModel(t *testing.T, snap Snapshot, model, cfg string) {
	t.Helper()
	if snap.CurrentModel != model {
		t.Fatalf("the session is on %q, want %q", snap.CurrentModel, model)
	}
	if got := cfgString(snap.Config); got != cfg {
		t.Fatalf("the catalog is\n  %s\nwant\n  %s", got, cfg)
	}
}

// chipText is the effort and fast chips of the status row over snap, from the
// two functions the TUI's modelLabel draws them with (internal/tui/status.go):
// the effort select's value, and "fast" when the toggle is on.
func chipText(snap Snapshot) string {
	var bits []string
	if opt := EffortOption(snap); opt != nil && opt.Current != "" {
		bits = append(bits, opt.Current)
	}
	if FastOn(snap) {
		bits = append(bits, "fast")
	}
	return strings.Join(bits, " · ")
}

// ownDeltas are the deltas the command cause published, in order.
func ownDeltas(evs []Event, cause string) []Event {
	var out []Event
	for _, ev := range evs {
		if ev.Type == EventMeta && ev.State != nil && ev.Cause == cause {
			out = append(out, ev)
		}
	}
	return out
}

// flushAll commits everything enqueued and reads the primary dry.
func flushAll(s *session) []Event {
	_ = s.log.Flush(context.Background(), s.done)
	return drainBuffered(s)
}

// pushGate stands in the session's update handler, on the read loop, for the
// agent's config_option_update pushes alone: with hold set a push waits there,
// holding the read loop exactly where the wire has it, until the test lets it
// go; and every push that has been applied says so on applied. It is the read
// loop's own call into onUpdate, delayed — nothing else about the path changes.
type pushGate struct {
	hold    chan struct{}
	applied chan struct{}
}

func gatePushes(t *testing.T, s *session, held bool) *pushGate {
	t.Helper()
	g := &pushGate{applied: make(chan struct{}, 16)}
	if held {
		g.hold = make(chan struct{})
		// A push still held when the test ends would hold the read loop, and
		// with it the session's close.
		t.Cleanup(g.release)
	}
	s.client.SetUpdateHandler(func(n acp.SessionNotification) {
		var u struct {
			SessionUpdate string `json:"sessionUpdate"`
		}
		_ = json.Unmarshal(n.Update, &u)
		if u.SessionUpdate != acp.UpdateConfigOption {
			s.onUpdate(n)
			return
		}
		if g.hold != nil {
			<-g.hold
		}
		s.onUpdate(n)
		g.applied <- struct{}{}
	})
	return g
}

func (g *pushGate) release() {
	select {
	case <-g.hold:
	default:
		close(g.hold)
	}
}

func (g *pushGate) awaitApplied(t *testing.T) {
	t.Helper()
	select {
	case <-g.applied:
	case <-time.After(10 * time.Second):
		t.Fatal("the agent's push was never applied")
	}
}
