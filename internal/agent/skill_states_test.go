package agent

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// statesOf is a load under an overrides table: the menu's spellings and the
// model's names, which are the two things a state decides.
func statesOf(t *testing.T, ws, home map[string]string, o SkillOverrides) (menu, model []string, load nativeLoad) {
	t.Helper()
	f := contentTree(t, ws, home)
	load = loadNativeContent(f.src, ClaudeCompat{}, o, nil, func(m string) { t.Errorf("unexpected diagnostic %q", m) })
	for _, r := range visibleNativeRows(load.entries, load.rows) {
		menu = append(menu, r.Display)
	}
	return menu, catalogNames(load.extras.Catalog), load
}

func wantStates(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	got, want = slices.Clone(got), slices.Clone(want)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s is %v, want %v", what, got, want)
	}
}

func TestSkillOverrideStates(t *testing.T) {
	ws := map[string]string{
		".agents/skills/deploy/SKILL.md": skillDoc("deploy", "the project's"),
		".agents/skills/lint/SKILL.md":   skillDoc("lint", "the project's alone"),
		".claude/commands/ship.md":       commandFile("a command", "body"),
		".agents/skills/shy/SKILL.md":    skillDoc("shy", "typed only", "disable-model-invocation: true"),
		".agents/skills/quiet/SKILL.md":  skillDoc("quiet", "the model's alone", "user-invocable: false"),
	}
	home := map[string]string{
		".agents/skills/deploy/SKILL.md": skillDoc("deploy", "the user's"),
		".agents/skills/review/SKILL.md": skillDoc("review", "shared"),
		".craze/skills/review/SKILL.md":  skillDoc("review", "craze's own"),
	}
	allMenu := []string{"project:deploy", "user:deploy", "lint", "ship", "shy", "review"}
	allModel := []string{"project:deploy", "user:deploy", "lint", "ship", "quiet", "review"}
	without := func(list []string, gone ...string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return slices.Contains(gone, s) })
	}
	for _, tc := range []struct {
		name        string
		o           SkillOverrides
		menu, model []string
	}{
		{"no table", nil, allMenu, allModel},
		{"a name that matches nothing", SkillOverrides{"nope": SkillOff}, allMenu, allModel},
		{"manual leaves the menu alone", SkillOverrides{"lint": SkillManual}, allMenu, without(allModel, "lint")},
		{"off", SkillOverrides{"lint": SkillOff}, without(allMenu, "lint"), without(allModel, "lint")},
		{"a command", SkillOverrides{"ship": SkillOff}, without(allMenu, "ship"), without(allModel, "ship")},
		{"a bare name covers the project's and the user's", SkillOverrides{"deploy": SkillOff},
			without(allMenu, "project:deploy", "user:deploy"), without(allModel, "project:deploy", "user:deploy")},
		{"one source, and the other keeps its name", SkillOverrides{"project:deploy": SkillOff},
			without(allMenu, "project:deploy"), without(allModel, "project:deploy")},
		{"a full name beats the bare one", SkillOverrides{"deploy": SkillOff, "project:deploy": SkillAuto},
			without(allMenu, "user:deploy"), without(allModel, "user:deploy")},
		{"a shadowed copy does not come back", SkillOverrides{"review": SkillOff},
			without(allMenu, "review"), without(allModel, "review")},
		{"auto lifts nothing a file says", SkillOverrides{"shy": SkillAuto, "quiet": SkillAuto}, allMenu, allModel},
		{"manual on an entry the menu never had leaves it nowhere", SkillOverrides{"quiet": SkillManual}, allMenu, without(allModel, "quiet")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			menu, model, _ := statesOf(t, ws, home, tc.o)
			wantStates(t, "the menu", menu, tc.menu...)
			wantStates(t, "the model's list", model, tc.model...)
		})
	}
}

// TestSkillOverridesPlugins: a plugin's entry answers to its full name only,
// and turning the user's own of the same name off leaves it qualified, so the
// bare name never comes to mean the plugin's.
func TestSkillOverridesPlugins(t *testing.T) {
	entries := []PluginEntry{
		{Plugin: nativeUserID, Name: "craze", Kind: PluginKindSkill, Description: "mine", Path: "/u/SKILL.md"},
		{Plugin: "craze", Name: "craze", Kind: PluginKindSkill, Description: "the plugin's", Path: "/p/SKILL.md"},
		{Plugin: "pack", Name: "pdf", Kind: PluginKindSkill, Description: "the plugin's", Path: "/q/SKILL.md"},
	}
	rows := ResolvePluginNames(entries, nil, false)
	displays := func(rows []PluginCommand) (out []string) {
		for _, r := range rows {
			out = append(out, r.Display)
		}
		return out
	}
	for _, tc := range []struct {
		name string
		o    SkillOverrides
		want []string
	}{
		{"bare name of the user's own", SkillOverrides{"craze": SkillOff}, []string{"craze:craze", "pdf"}},
		{"bare name of a plugin's", SkillOverrides{"pdf": SkillOff}, []string{"user:craze", "craze:craze", "pdf"}},
		{"full name", SkillOverrides{"craze:craze": SkillOff, "pack:pdf": SkillOff}, []string{"user:craze"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, kept, _ := tc.o.apply(entries, rows)
			wantStates(t, "the rows", displays(kept), tc.want...)
		})
	}
	if entries[0].NoModel {
		t.Fatal("apply changed the caller's entries")
	}
	SkillOverrides{"craze": SkillManual}.apply(entries, rows)
	if entries[0].NoModel {
		t.Fatal("apply wrote manual into the caller's entries")
	}
}

// TestNativeOffSkillTyped is the whole of what typing a turned-off name does:
// the text goes to the model untouched, nothing expands, and one notice says
// why and how to turn it back on.
func TestNativeOffSkillTyped(t *testing.T) {
	f := newNativeFixture(t)
	f.models["test/a"].push(answer("done"))
	s := startContent(t, f, Options{SkillOverrides: SkillOverrides{"ship": SkillOff, "quiet": SkillOff}},
		map[string]string{
			".claude/commands/ship.md":      commandFile("ship it", "THE BODY"),
			".agents/skills/go/SKILL.md":    skillDoc("go", "still on"),
			".agents/skills/quiet/SKILL.md": skillDoc("quiet", "never typed", "user-invocable: false"),
		}, nil)
	wantDisplays(t, s.Snapshot().Plugins, "go")

	draft := "/ship v2\n/project:ship\n/quiet\n/unknown"
	if _, err := s.Prompt(context.Background(), draft); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	evs := drained(s)
	if n := len(ofType(evs, EventCommand)); n != 0 {
		t.Fatalf("%d expansions of a skill that is off", n)
	}
	notices := ofType(evs, EventNotice)
	if len(notices) != 1 || notices[0].Notice == nil {
		t.Fatalf("%d notices, want the one for /ship: %+v", len(notices), notices)
	}
	n := notices[0].Notice
	if n.Title != "/ship is turned off" || !strings.HasSuffix(n.Description, "craze skill set ship auto") {
		t.Fatalf("the notice says %q: %q", n.Title, n.Description)
	}
	if got := firstUserText(t, f.models["test/a"].requests()[0]); got != draft {
		t.Fatalf("the model was sent %q, want the draft as typed", got)
	}
}
