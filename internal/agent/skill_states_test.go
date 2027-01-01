package agent

import (
	"context"
	"fmt"
	"os"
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

// TestNativeSkillReport holds the report to the session it describes: the same
// names, the same model's list, and a reason for every file that is in neither.
func TestNativeSkillReport(t *testing.T) {
	home := map[string]string{
		".agents/skills/review/SKILL.md":  skillDoc("review", "shared"),
		".craze/skills/review/SKILL.md":   skillDoc("review", "craze's own"),
		".agents/skills/long/SKILL.md":    skillDoc("long", strings.Repeat("word ", 100)),
		".claude/skills/only/SKILL.md":    skillDoc("only", "Claude's alone"),
		".agents/skills/a b:c/SKILL.md":   skillDoc("a b:c", "no one could type it"),
		".agents/skills/noheart/SKILL.md": "---\nname: noheart\n---\n",
	}
	ws := map[string]string{
		".agents/skills/quiet/SKILL.md":  skillDoc("quiet", "the model's", "user-invocable: false"),
		".agents/skills/never/SKILL.md":  skillDoc("never", "no one's", "user-invocable: false", "disable-model-invocation: true"),
		".agents/skills/review/SKILL.md": skillDoc("review", "the project's"),
	}
	o := SkillOverrides{"review": SkillOff, "project:review": SkillAuto, "quiet": SkillManual, "typo": SkillOff}
	f := contentTree(t, ws, home)
	link(t, f.home+"/.agents/skills/review", f.home+"/.claude/skills/linked")
	load := loadNativeContent(f.src, ClaudeCompat{}, o, nil, nil)
	rep := NativeSkillReport(f.workspace, f.home, ClaudeCompat{}, o)

	var menu, model, all []string
	for _, r := range visibleNativeRows(load.entries, load.rows) {
		menu = append(menu, "/"+r.Display)
	}
	byID := map[string]ReportedSkill{}
	var repMenu, repModel []string
	for _, s := range rep.Skills {
		byID[s.ID] = s
		all = append(all, s.ID)
		if s.Command != "" {
			repMenu = append(repMenu, s.Command)
		}
		if s.Listed {
			repModel = append(repModel, s.Path)
		}
	}
	for _, r := range load.extras.Catalog {
		model = append(model, r.Path)
	}
	wantStates(t, "the report's menu", repMenu, menu...)
	wantStates(t, "the report's model list", repModel, model...)
	wantStates(t, "the report", all, "project:quiet", "project:never", "project:review", "user:review", "user:long", "user:noheart")

	for id, want := range map[string]struct {
		state SkillState
		by    string
	}{
		"project:review": {SkillAuto, "config project:review"},
		"user:review":    {SkillOff, "config review"},
		"project:quiet":  {SkillOff, "config quiet"},
		"project:never":  {SkillOff, "skill disable-model-invocation"},
		"user:long":      {SkillAuto, ""},
	} {
		got, by := byID[id], ""
		if got.DecidedBy != nil {
			by = got.DecidedBy.By + " " + got.DecidedBy.Key
		}
		if got.State != want.state || by != want.by {
			t.Errorf("%s is %q by %q, want %q by %q", id, got.State, by, want.state, want.by)
		}
	}
	if l := byID["user:long"]; !l.Listed || l.Described {
		t.Errorf("a description over the prompt's size is listed=%t described=%t, want listed without it", l.Listed, l.Described)
	}
	reasons := map[string]string{}
	for _, s := range rep.Skipped {
		reasons[strings.TrimPrefix(s.Path, f.home+"/")] = s.Reason
	}
	if len(reasons) != 2 || reasons[".agents/skills/review/SKILL.md"] != SkipShadowed || reasons[".agents/skills/a b:c/SKILL.md"] != SkipUnusable {
		t.Errorf("skipped is %v", reasons)
	}
	wantStates(t, "what only Claude's folders hold", rep.NotRead, f.home+"/.claude/skills/only/SKILL.md")
	wantStates(t, "the names that match nothing", rep.Unmatched, "typo")
	for _, folder := range rep.Folders {
		if folder.Store == FolderStoreClaude && folder.Kind == FolderKindSkills {
			t.Errorf("the report says craze reads %s", folder.Path)
		}
	}

	if off := NativeSkillReport(f.workspace, f.home, ClaudeCompat{NoSkills: true, NoCommands: true, NoPlugins: true}, nil); len(off.Folders)+len(off.Skills)+len(off.NotRead) != 0 {
		t.Errorf("with every class off the report still has %+v", off)
	}
}

// TestNativeSkillReportPassesOverProjectLinks: a link works in the user's own
// folder and not in a project's, which is worth a word.
func TestNativeSkillReportPassesOverProjectLinks(t *testing.T) {
	f := contentTree(t, map[string]string{"elsewhere/one/SKILL.md": skillDoc("one", "d"), ".agents/skills/keep": "", ".craze/keep": ""}, nil)
	link(t, f.workspace+"/elsewhere/one", f.workspace+"/.agents/skills/one")
	link(t, f.workspace+"/elsewhere", f.workspace+"/.craze/skills")
	rep := NativeSkillReport(f.workspace, f.home, ClaudeCompat{}, nil)
	if len(rep.Skills) != 0 || len(rep.Skipped) != 1 || rep.Skipped[0].Reason != SkipSymlink {
		t.Fatalf("skills %v, skipped %+v, want the one link passed over", rep.Skills, rep.Skipped)
	}
	for _, folder := range rep.Folders {
		if folder.Store == FolderStoreCraze && folder.Source == nativeProjectID && folder.Status != FolderSymlink {
			t.Errorf("a linked folder is reported as %q", folder.Status)
		}
	}
}

func link(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Skipf("symlink: %v", err)
	}
}

// TestNativeSkillReportAtHome: a home directory asked about as a project finds
// its linked skills as the user's own, so they are not passed over as well.
func TestNativeSkillReportAtHome(t *testing.T) {
	f := contentTree(t, nil, map[string]string{"dotfiles/one/SKILL.md": skillDoc("one", "d"), ".agents/skills/keep": "", ".craze/keep": ""})
	link(t, f.home+"/dotfiles/one", f.home+"/.agents/skills/one")
	link(t, f.home+"/moved-away", f.home+"/.craze/skills")
	rep := NativeSkillReport(f.home, f.home, ClaudeCompat{}, nil)
	if len(rep.Skills) != 1 || rep.Skills[0].ID != "user:one" || len(rep.Skipped) != 0 {
		t.Fatalf("skills %+v, skipped %+v", rep.Skills, rep.Skipped)
	}
	for _, folder := range rep.Folders {
		if folder.Store == FolderStoreCraze && folder.Source == nativeUserID && folder.Status != FolderUnusable {
			t.Errorf("the user's link that leads nowhere is %q", folder.Status)
		}
	}
}

func TestSkillOverridesFor(t *testing.T) {
	o := SkillOverrides{"deploy": SkillManual, "user:deploy": SkillOff, "pack:x": SkillOff, "x": SkillManual}
	for name, want := range map[string]SkillState{
		"deploy": SkillManual, "Deploy": SkillManual, "user:deploy": SkillOff, "project:deploy": SkillManual,
		"pack:x": SkillOff, "other:x": SkillAuto, "nope": SkillAuto,
	} {
		if got := o.For(name); got != want {
			t.Errorf("For(%q) is %q, want %q", name, got, want)
		}
	}
}

// TestNativeSkillReportHoldsNoKey: a provider key in the directory's own path
// is in nothing the report says.
func TestNativeSkillReportHoldsNoKey(t *testing.T) {
	key := "sk-ant-api03-0123456789abcdef0123456789abcdef"
	t.Setenv("ANTHROPIC_API_KEY", key)
	f := contentTree(t, nil, nil)
	ws := writeTree(t, f.home+"/"+key, map[string]string{
		".agents/skills/one/SKILL.md": skillDoc("one", "d"),
		".agents/skills/a:b/SKILL.md": skillDoc("a:b", "d"),
		".claude/skills/two/SKILL.md": skillDoc("two", "d"),
	})
	rep := NativeSkillReport(ws, f.home, ClaudeCompat{}, nil)
	if said := fmt.Sprintf("%+v", rep); strings.Contains(said, key) {
		t.Fatalf("the report says the key: %s", said)
	}
	if len(rep.Folders) == 0 || len(rep.Notes) != 1 {
		t.Fatalf("folders %+v, notes %q", rep.Folders, rep.Notes)
	}
}

// TestNativeSkillReportNoAccess: what craze may not look at is there, and said
// to be. A test run as root may look at everything.
func TestNativeSkillReportNoAccess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	f := contentTree(t, nil, map[string]string{
		".agents/skills/one/SKILL.md": skillDoc("one", "d"),
		".craze/skills/two/SKILL.md":  skillDoc("two", "d"),
	})
	for _, dir := range []string{f.home + "/.agents/skills/one", f.home + "/.craze"} {
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}
	rep := NativeSkillReport(f.workspace, f.home, ClaudeCompat{}, nil)
	if len(rep.Skipped) != 1 || rep.Skipped[0].Reason != SkipUnreadable {
		t.Errorf("skipped is %+v, want the skill in the closed directory", rep.Skipped)
	}
	for _, folder := range rep.Folders {
		if folder.Source == nativeUserID && folder.Store == FolderStoreCraze && folder.Status != FolderNoAccess {
			t.Errorf("a folder craze may not look at is %q", folder.Status)
		}
	}
}
