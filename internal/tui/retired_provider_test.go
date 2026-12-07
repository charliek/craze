package tui

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/charliek/craze/internal/agent"
)

// Plan 060 retired the cursor provider and made grok the default. These pin
// the TUI's half of that: what an unset provider resolves to, what the picker
// lists first, and what a session whose provider this binary no longer knows
// (cursor's, served by a host still running an older craze) is given — no
// capabilities and no skills, never grok's in its place.

// TestConfigProviderUnsetIsGrok: a Config that names no provider starts from
// grok, the picker preselects and tags it, and a named one is kept as named.
func TestConfigProviderUnsetIsGrok(t *testing.T) {
	if got := configProvider(agent.Provider{}).Name(); got != "grok" {
		t.Fatalf("configProvider of the zero Provider is %q, want grok", got)
	}
	if got := configProvider(agent.ClaudeProvider()).Name(); got != "claude" {
		t.Fatalf("configProvider of claude is %q, want it kept", got)
	}
	isolateSkillsHome(t)
	t.Setenv("CRAZE_AGENT_BIN", "")
	t.Setenv("PATH", t.TempDir())
	m := New(Config{Theme: "tokyo-night", Workspace: t.TempDir(), NewSession: pickerFactory(t)})
	if m.providerDefault.Name() != "grok" {
		t.Fatalf("the resolved default is %q, want grok", m.providerDefault.Name())
	}
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = tm.(Model)
	if got := m.providers[m.providerCursor].Name(); got != "grok" {
		t.Fatalf("the picker preselects %q, want grok", got)
	}
	if row := pickerRowLine(t, m, "grok"); !strings.Contains(row, "default") {
		t.Fatalf("the grok row is not tagged default: %q", row)
	}
}

// TestProviderPickerListsGrokFirst: the picker's rows are the registry's, grok
// first and no cursor among them, and the box draws grok on its first row.
func TestProviderPickerListsGrokFirst(t *testing.T) {
	isolateSkillsHome(t)
	m := goldenPicker(t, agent.NativeProvider(), nil, 80, 24)
	want := []string{"grok", "claude", "antigravity", "codex", "native"}
	if got := providerRowNames(m.providers); !reflect.DeepEqual(got, want) {
		t.Fatalf("the picker's rows are %v, want %v", got, want)
	}
	body := m.providerDialogBody(m.lay.Dialog.W-dialogBorder, m.lay.Dialog.H-dialogBorder)
	first := strings.Fields(strings.TrimPrefix(plain(body[1]), dialogNoMark))
	if len(first) == 0 || first[0] != "grok" {
		t.Fatalf("the box's first row is %q, want grok", plain(body[1]))
	}
	if strings.Contains(plainView(m), "cursor") {
		t.Fatalf("the picker draws cursor:\n%s", plainView(m))
	}
}

// TestRetiredProviderGetsNoCapabilities (plan 060 A3): a session whose
// provider name this binary does not know — "cursor", from a host still
// running — keeps its name and has no vocabulary, no capabilities and no
// skill scan of its own. Falling back to the default provider would give it
// grok's cards and grok's skills, which it never had.
func TestRetiredProviderGetsNoCapabilities(t *testing.T) {
	info := providerNamed("cursor")
	if info.Name != "cursor" {
		t.Fatalf("the mirror named the session's provider %q, want cursor kept", info.Name)
	}
	grokCaps := agent.GrokProvider().Capabilities()
	if reflect.DeepEqual(grokCaps, agent.Capabilities{}) {
		t.Fatal("fixture: grok has no capabilities, so this test cannot tell them apart")
	}
	if got := info.Capabilities(); !reflect.DeepEqual(got, agent.Capabilities{}) {
		t.Fatalf("cursor's capabilities %+v, want none", got)
	}

	// The mirror's own table, as a model with no backend reads it.
	var m Model
	m.snap.Provider = info
	if got := m.caps(); !reflect.DeepEqual(got, agent.Capabilities{}) {
		t.Fatalf("the model reads cursor's capabilities as %+v, want none", got)
	}
	if p := m.providerValue(); p.Name() != "" || !reflect.DeepEqual(p.SkillScan(), agent.SkillScan{}) {
		t.Fatalf("providerValue for cursor is %q with scan %+v, want the zero Provider", p.Name(), p.SkillScan())
	}

	// Skills grok would find in the workspace are not cursor's.
	ws := t.TempDir()
	writeSkillMD(t, filepath.Join(ws, ".grok", "skills", "mine", "SKILL.md"), "---\nname: mine\ndescription: grok's\n---\n")
	writeSkillMD(t, filepath.Join(ws, ".agents", "skills", "shared", "SKILL.md"), "---\nname: shared\ndescription: everyone's\n---\n")
	if got := agent.DiscoverSkills(agent.GrokProvider(), ws, ""); len(got) != 2 {
		t.Fatalf("fixture: grok finds %d skills, want 2", len(got))
	}
	if got := agent.DiscoverSkills(m.providerValue(), ws, ""); len(got) != 0 {
		t.Fatalf("cursor's session scanned %d skills, want none: %+v", len(got), got)
	}

	// An unset name is the default's, as before: grok's capabilities.
	m.snap.Provider = providerNamed("")
	if got := m.caps(); !reflect.DeepEqual(got, grokCaps) {
		t.Fatalf("an unset provider reads %+v, want grok's", got)
	}
}

// TestAgentBinKeysHaveNoCursor: [agents] has no cursor key, and a stale
// [agents].cursor in config.toml is ignored without a word.
func TestAgentBinKeysHaveNoCursor(t *testing.T) {
	if slices.Contains(AgentBinKeys, "cursor") {
		t.Fatalf("AgentBinKeys %v still has cursor", AgentBinKeys)
	}
	if want := []string{"grok", "claude", "antigravity", "codex"}; !slices.Equal(AgentBinKeys, want) {
		t.Fatalf("AgentBinKeys %v, want %v", AgentBinKeys, want)
	}
	writeConfigFile(t, "[agents]\ncursor = \"/opt/cursor/agent\"\ngrok = \"/opt/grok/grok\"\n")
	if path, why := ConfigAgentBin("cursor"); path != "" || why != "" {
		t.Fatalf("[agents].cursor read as %q (%q), want it ignored", path, why)
	}
	if path, _ := ConfigAgentBin("grok"); path != "/opt/grok/grok" {
		t.Fatalf("fixture: [agents].grok read as %q", path)
	}
}

// TestANewSessionOverACursorHostIsRefusedWithTheNote (plan 060 A2): the
// session list opened over a session whose host still runs cursor (an older
// craze's) starts no new session of it with no /provider pick — sessNewSpec
// refuses it, the retirement's note after, what to run instead; a provider
// never known keeps the plain words. Negative control: errNoProvider without
// its note fails the cursor case.
func TestANewSessionOverACursorHostIsRefusedWithTheNote(t *testing.T) {
	m, _ := cmdList(t, 100, 30, nil)
	for _, tc := range []struct{ name, want string }{
		{"cursor", `a new session cannot run provider "cursor"; Cursor's models now run on grok: --provider grok --model composer-2.5`},
		{"nosuch", `a new session cannot run provider "nosuch"`},
	} {
		m.snap.Provider = providerNamed(tc.name)
		if spec, err := m.sessNewSpec("/x"); err == nil || err.Error() != tc.want {
			t.Fatalf("a new session over a %s host: %+v, %v; want %q", tc.name, spec, err, tc.want)
		}
	}
}
