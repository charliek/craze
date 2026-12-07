package tui

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/charliek/craze/internal/agent"
)

// TestGrokFastFollowsTheModel is plan 060 B-1 at the client, over the fake's
// unified grok (cmd/craze-fake-agent/grok.go): the session starts on
// muse-spark-1.3, which has no fast, so neither the chip nor a fast tab
// shows; on gpt-6.2-sol the dialog's fast tab appears, and turning it on
// sends set_config_option fast=true and puts fast on the chip; composer-2.5
// keeps fast and drops the effort; muse drops fast again. The negative
// control is the start model: the same dialog draws no fast tab there.
//
// fast is grok's session's, not the model's (live grok 2.0.13, plan 060
// smoke-1): composer-2.5 arrives with the fast set on gpt-6.2-sol, and back on
// gpt-6.2-sol it is still on, so the dialog's effort max applies with fast
// already where it wants it: no second fast is written.
func TestGrokFastFollowsTheModel(t *testing.T) {
	isolateSkillsHome(t)
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("GROK_CODE_XAI_API_KEY", "")
	callsFile := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CRAZE_FAKE_DUMP_CALLS", callsFile)
	bin := buildFakeAgent(t)
	ws := t.TempDir()
	grok := agent.GrokProvider()
	sess := agent.New(agent.Options{Binary: bin, ExtraArgs: []string{"-script=grok-echo"}, Workspace: ws, Force: true, Provider: &grok, Stderr: io.Discard})
	if err := sess.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	m := New(Config{Session: sess, Workspace: ws, Yolo: true})
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = tm.(Model)
	tm, _ = m.Update(startedMsg{})
	m = applyPending(t, tm.(Model))
	if got := m.modelLabel(); got != "Muse Spark 1.3 (high)" {
		t.Fatalf("the session started as %q", got)
	}
	if !m.caps().FastToggle {
		t.Fatal("grok's provider has the fast bit")
	}
	m = pumpEnter(t, m, "/model")
	if tabs := tabLabels(m.modelDialogTabs()); tabs != "effort" {
		t.Fatalf("on muse the dialog's tabs are %q, want effort alone", tabs)
	}
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})

	m = pumpEnter(t, m, "/model gpt-6.2-sol")
	m = pumpSettled(t, m)
	if got := m.modelLabel(); got != "GPT-6.2 Sol (high)" {
		t.Fatalf("on gpt-6.2-sol the status row reads %q", got)
	}
	m = pumpEnter(t, m, "/model")
	if tabs := tabLabels(m.modelDialogTabs()); tabs != "effort fast" {
		t.Fatalf("on gpt-6.2-sol the dialog's tabs are %q", tabs)
	}
	if view := plainView(m); !strings.Contains(view, "fast  [off]  on") {
		t.Fatalf("the fast tab is not drawn:\n%s", view)
	}
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = pumpSettled(t, m)
	if got := m.modelLabel(); got != "GPT-6.2 Sol (high · fast)" {
		t.Fatalf("after fast on the status row reads %q", got)
	}
	if !agent.FastOn(sess.Snapshot()) {
		t.Fatalf("the session's fast is off: %+v", sess.Snapshot().Config)
	}

	m = pumpEnter(t, m, "/model composer-2.5")
	m = pumpSettled(t, m)
	if agent.EffortOption(m.snap) != nil || agent.FastOption(m.snap) == nil {
		t.Fatalf("composer-2.5 keeps fast and drops effort: %+v", m.snap.Config)
	}
	if got := m.modelLabel(); got != "Composer 2.5 (fast)" {
		t.Fatalf("on composer-2.5 (fast carried there) the status row reads %q", got)
	}
	m = pumpEnter(t, m, "/model gpt-6.2-sol")
	m = pumpSettled(t, m)
	if got := m.modelLabel(); got != "GPT-6.2 Sol (high · fast)" {
		t.Fatalf("back on gpt-6.2-sol (fast carried) the status row reads %q", got)
	}
	m = pumpEnter(t, m, "/model")
	if view := plainView(m); !strings.Contains(view, "fast  off  [on]") {
		t.Fatalf("the fast tab does not show the carried fast:\n%s", view)
	}
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = pumpKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = pumpSettled(t, m)
	if got := m.modelLabel(); got != "GPT-6.2 Sol (max · fast)" {
		t.Fatalf("after effort max the status row reads %q", got)
	}
	m = pumpEnter(t, m, "/model muse-spark-1.3")
	m = pumpSettled(t, m)
	if agent.FastOption(m.snap) != nil {
		t.Fatalf("muse drops fast: %+v", m.snap.Config)
	}
	if got := m.modelLabel(); got != "Muse Spark 1.3 (high)" {
		t.Fatalf("back on muse the status row reads %q", got)
	}

	raw, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	var sets []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if v, ok := strings.CutPrefix(line, "session/set_config_option "); ok {
			sets = append(sets, v)
		}
	}
	want := []string{"model=gpt-6.2-sol", "fast=true", "model=composer-2.5", "model=gpt-6.2-sol", "reasoning_effort=max", "model=muse-spark-1.3"}
	if !slices.Equal(sets, want) {
		t.Fatalf("the sets %q, want %q", sets, want)
	}
}
