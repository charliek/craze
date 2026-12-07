package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTree lays out a fixture: root is created even when files is empty, and
// each key is a slash-separated path under it.
func writeTree(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// commandFile is the shape of a plugin command: a description in the
// frontmatter and a body underneath.
func commandFile(desc, body string) string {
	return "---\ndescription: " + desc + "\n---\n" + body + "\n"
}

// qualifiedNames is what a discovery run found, as the plugin:name keys that
// decide dedupe, in source order.
func qualifiedNames(entries []PluginEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Plugin+":"+e.Name)
	}
	return out
}

// wantNames pins a discovery run's entries, in order, as their qualified
// keys. No wants at all is the assertion that the run found nothing.
func wantNames(t *testing.T, got []PluginEntry, want ...string) {
	t.Helper()
	if names := qualifiedNames(got); strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("entries %v, want %v", names, want)
	}
}

// claudeFixture writes Claude Code's install database and the three settings
// files the enablement rule (resolveClaudePlugin) reads. installs is keyed by
// the full "<id>@<marketplace>" spelling, exactly as the real file is.
type claudeFixture struct {
	installs  map[string][]claudeInstall
	user      map[string]bool
	workspace map[string]bool
	local     map[string]bool
	rawDB     string
}

func (f claudeFixture) write(t *testing.T, home, workspace string) {
	t.Helper()
	dbPath := filepath.Join(home, ".claude", "plugins", "installed_plugins.json")
	if f.rawDB != "" {
		writeTree(t, filepath.Dir(dbPath), map[string]string{"installed_plugins.json": f.rawDB})
	} else if f.installs != nil {
		writeJSON(t, dbPath, map[string]any{"version": 2, "plugins": f.installs})
	}
	if f.user != nil {
		writeJSON(t, filepath.Join(home, ".claude", "settings.json"), map[string]any{"enabledPlugins": f.user})
	}
	if f.workspace != nil {
		writeJSON(t, filepath.Join(workspace, ".claude", "settings.json"), map[string]any{"enabledPlugins": f.workspace})
	}
	if f.local != nil {
		writeJSON(t, filepath.Join(workspace, ".claude", "settings.local.json"), map[string]any{"enabledPlugins": f.local})
	}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, filepath.Dir(path), map[string]string{filepath.Base(path): string(data)})
}

// installedPlugin lays out one install directory shipping a single command
// named after the scope, so the table below can say which entry was taken.
func installedPlugin(t *testing.T, dir, command string) string {
	t.Helper()
	return writeTree(t, dir, map[string]string{
		"commands/" + command + ".md": commandFile("from "+command, "body"),
	})
}

// TestClaudePluginEnablement is the enablement rule as a table: the workspace
// settings decide first and only silence there falls through to the user
// settings, an absent key is never enabled, and the install has to match the
// scope the settings spoke for.
func TestClaudePluginEnablement(t *testing.T) {
	const key = "alpha@mkt"

	cases := []struct {
		name string
		fix  func(t *testing.T, home, workspace string) claudeFixture
		want []string
	}{
		{
			name: "user true takes the user entry",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "user", InstallPath: installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")},
					}},
					user: map[string]bool{key: true},
				}
			},
			want: []string{"alpha:user-cmd"},
		},
		{
			name: "a key no settings file mentions is not enabled",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "user", InstallPath: installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")},
					}},
					user: map[string]bool{"other@mkt": true},
				}
			},
		},
		{
			name: "workspace false beats user true",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "user", InstallPath: installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")},
					}},
					user:      map[string]bool{key: true},
					workspace: map[string]bool{key: false},
				}
			},
		},
		{
			name: "workspace true takes the matching project entry over user false",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "user", InstallPath: installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")},
						{Scope: "project", ProjectPath: workspace, InstallPath: installedPlugin(t, filepath.Join(home, "project-install"), "project-cmd")},
					}},
					user:      map[string]bool{key: false},
					workspace: map[string]bool{key: true},
				}
			},
			want: []string{"alpha:project-cmd"},
		},
		{
			name: "workspace true takes a local entry too",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "local", ProjectPath: workspace, InstallPath: installedPlugin(t, filepath.Join(home, "local-install"), "local-cmd")},
					}},
					workspace: map[string]bool{key: true},
				}
			},
			want: []string{"alpha:local-cmd"},
		},
		{
			name: "workspace true with a project entry for another workspace is nothing",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "project", ProjectPath: filepath.Join(home, "elsewhere"), InstallPath: installedPlugin(t, filepath.Join(home, "project-install"), "project-cmd")},
					}},
					workspace: map[string]bool{key: true},
				}
			},
		},
		{
			name: "workspace true with only a user entry is nothing",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "user", InstallPath: installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")},
					}},
					user:      map[string]bool{key: true},
					workspace: map[string]bool{key: true},
				}
			},
		},
		{
			name: "settings.local.json overrides settings.json per key",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "project", ProjectPath: workspace, InstallPath: installedPlugin(t, filepath.Join(home, "project-install"), "project-cmd")},
					}},
					workspace: map[string]bool{key: false},
					local:     map[string]bool{key: true},
				}
			},
			want: []string{"alpha:project-cmd"},
		},
		{
			name: "a relative installPath is skipped",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {{Scope: "user", InstallPath: "user-install"}}},
					user:     map[string]bool{key: true},
				}
			},
		},
		{
			name: "an installPath that is not there is skipped",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {{Scope: "user", InstallPath: filepath.Join(home, "gone")}}},
					user:     map[string]bool{key: true},
				}
			},
		},
		{
			name: "a malformed database contributes nothing",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")
				return claudeFixture{
					rawDB: `{"plugins": [not json`,
					user:  map[string]bool{key: true},
				}
			},
		},
		{
			name: "malformed settings enable nothing",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				writeTree(t, filepath.Join(home, ".claude"), map[string]string{"settings.json": "{not json"})
				return claudeFixture{
					installs: map[string][]claudeInstall{key: {
						{Scope: "user", InstallPath: installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")},
					}},
				}
			},
		},
		{
			name: "ids come out in lexical order, not map order",
			fix: func(t *testing.T, home, workspace string) claudeFixture {
				installs := map[string][]claudeInstall{}
				enabled := map[string]bool{}
				for _, id := range []string{"charlie", "alpha", "bravo"} {
					k := id + "@mkt"
					installs[k] = []claudeInstall{{
						Scope:       "user",
						InstallPath: installedPlugin(t, filepath.Join(home, id), id+"-cmd"),
					}}
					enabled[k] = true
				}
				return claudeFixture{installs: installs, user: enabled}
			},
			want: []string{"alpha:alpha-cmd", "bravo:bravo-cmd", "charlie:charlie-cmd"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, workspace := t.TempDir(), t.TempDir()
			tc.fix(t, home, workspace).write(t, home, workspace)
			wantNames(t, discoverClaude(workspace, home), tc.want...)
		})
	}
}

// TestPluginDatabaseWithoutTheVersionWrapper reads the flat shape: the file is
// the map itself rather than {"version": 2, "plugins": {…}}.
func TestPluginDatabaseWithoutTheVersionWrapper(t *testing.T) {
	home, workspace := t.TempDir(), t.TempDir()
	install := installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")
	writeJSON(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), map[string]any{
		"alpha@mkt": []map[string]string{{"scope": "user", "installPath": install}},
	})
	writeJSON(t, filepath.Join(home, ".claude", "settings.json"), map[string]any{
		"enabledPlugins": map[string]bool{"alpha@mkt": true},
	})
	wantNames(t, discoverClaude(workspace, home), "alpha:user-cmd")
}

// TestPluginConfigFilesAreCapped pins that the two JSON files craze does not
// own are refused past the per-file ceiling rather than allocated first. They
// live in a cache anything may write to, and the old os.ReadFile sized its
// buffer from the file before there was anything to reject.
func TestPluginConfigFilesAreCapped(t *testing.T) {
	pad := strings.Repeat("x", maxPluginBytes)

	t.Run("an oversized install database contributes nothing", func(t *testing.T) {
		home, workspace := t.TempDir(), t.TempDir()
		install := installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")
		claudeFixture{
			rawDB: `{"pad": "` + pad + `", "plugins": {"alpha@mkt": [{"scope": "user", "installPath": "` + install + `"}]}}`,
			user:  map[string]bool{"alpha@mkt": true},
		}.write(t, home, workspace)
		wantNames(t, discoverClaude(workspace, home))
	})

	t.Run("oversized settings enable nothing", func(t *testing.T) {
		home, workspace := t.TempDir(), t.TempDir()
		install := installedPlugin(t, filepath.Join(home, "user-install"), "user-cmd")
		writeJSON(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), map[string]any{
			"plugins": map[string]any{"alpha@mkt": []map[string]string{{"scope": "user", "installPath": install}}},
		})
		writeTree(t, filepath.Join(home, ".claude"), map[string]string{
			"settings.json": `{"pad": "` + pad + `", "enabledPlugins": {"alpha@mkt": true}}`,
		})
		wantNames(t, discoverClaude(workspace, home))
	})
}

// discoverClaude is the Claude-plugins scan native runs (PluginScan
// {ClaudePlugins: true}), over home and workspace.
func discoverClaude(workspace, home string) []PluginEntry {
	d := newPluginDiscovery(workspace, home, nil)
	d.scanSources(PluginScan{ClaudePlugins: true})
	return d.out
}

// discoverRoots reads each plugin root under its id, in order, as a source
// that found them would (addPlugin).
func discoverRoots(roots ...[2]string) []PluginEntry {
	d := newPluginDiscovery("", "", nil)
	for _, r := range roots {
		d.addPlugin(r[0], r[1])
	}
	return d.out
}

// discoverDir lays the files out as the one plugin "p" under a fresh
// directory and reads that root, which is the shortest route from a fixture
// to a set of entries.
func discoverDir(t *testing.T, files map[string]string) []PluginEntry {
	t.Helper()
	root := filepath.Join(t.TempDir(), "p")
	writeTree(t, root, files)
	return discoverRoots([2]string{"p", root})
}

// TestPluginEntryParsing is the naming, description and body table for both
// kinds, including the rules that drop an entry outright.
func TestPluginEntryParsing(t *testing.T) {

	t.Run("a command is named by its frontmatter, else its stem", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"commands/stem-name.md": commandFile("by stem", "stem body"),
			"commands/zz.md":        "---\nname: from-frontmatter\ndescription: by frontmatter\n---\nfm body\n",
		})
		wantNames(t, got, "p:stem-name", "p:from-frontmatter")
		if got[0].Body != "stem body" || got[1].Body != "fm body" {
			t.Fatalf("bodies %q %q", got[0].Body, got[1].Body)
		}
		if got[0].Kind != PluginKindCommand {
			t.Fatalf("kind %q", got[0].Kind)
		}
	})

	t.Run("a skill is named by its frontmatter, else its directory", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"skills/dir-name/SKILL.md": "---\ndescription: by directory\n---\nbody\n",
			"skills/zz/SKILL.md":       "---\nname: Skill  From Frontmatter\ndescription: normalised\n---\nbody\n",
		})
		wantNames(t, got, "p:dir-name", "p:skill-from-frontmatter")
		if got[0].Kind != PluginKindSkill {
			t.Fatalf("kind %q", got[0].Kind)
		}
	})

	t.Run("a skill body is the whole file, frontmatter included", func(t *testing.T) {
		const file = "---\nname: whole\ndescription: d\n---\nthe body\n"
		got := discoverDir(t, map[string]string{"skills/whole/SKILL.md": file})
		wantNames(t, got, "p:whole")
		if got[0].Body != strings.TrimSpace(file) {
			t.Fatalf("body %q", got[0].Body)
		}
	})

	t.Run("user-invocable false hides a skill", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"skills/hidden/SKILL.md": "---\nname: hidden\ndescription: d\nuser-invocable: false\n---\nbody\n",
			"skills/shown/SKILL.md":  "---\nname: shown\ndescription: d\n---\nbody\n",
		})
		wantNames(t, got, "p:shown")
	})

	// The heading wins wherever it is in the body, and the first non-empty
	// line is the fallback only when the body has no heading at all.
	t.Run("a skill description falls back to the heading, then the first line", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"skills/heading/SKILL.md": "---\nname: heading\n---\n\nprose before it\n\n## Heading Wins\n\nrest\n",
			"skills/first/SKILL.md":   "---\nname: first\n---\n\nthe first line\n\nmore prose\n",
		})
		wantNames(t, got, "p:first", "p:heading")
		if got[0].Description != "the first line" {
			t.Fatalf("first %q", got[0].Description)
		}
		if got[1].Description != "Heading Wins" {
			t.Fatalf("heading %q", got[1].Description)
		}
	})

	t.Run("a command beats a skill of the same name in one plugin", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"commands/dup.md":     commandFile("the command", "command body"),
			"skills/dup/SKILL.md": "---\nname: dup\ndescription: the skill\n---\nbody\n",
		})
		wantNames(t, got, "p:dup")
		if got[0].Kind != PluginKindCommand {
			t.Fatalf("kind %q", got[0].Kind)
		}
	})

	t.Run("an empty body is dropped", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"commands/empty.md": "---\ndescription: nothing follows\n---\n\n   \n",
			"commands/kept.md":  commandFile("kept", "body"),
		})
		wantNames(t, got, "p:kept")
	})

	t.Run("a name outside the identifier class is dropped", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"commands/colon.md": "---\nname: has:colon\ndescription: d\n---\nbody\n",
			"commands/dot.md":   "---\nname: has.dot\ndescription: d\n---\nbody\n",
			"commands/space.md": "---\nname: \"has space\"\ndescription: d\n---\nbody\n",
			"commands/ok.md":    commandFile("ok", "body"),
		})
		wantNames(t, got, "p:ok")
	})

	t.Run("a plugin id outside the identifier class skips the whole plugin", func(t *testing.T) {
		workspace := t.TempDir()
		for _, id := range []string{"has:colon", "has.dot", "has space"} {
			writeTree(t, filepath.Join(workspace, "roots", id), map[string]string{
				"commands/cmd.md": commandFile("d", "body"),
			})
		}
		writeTree(t, filepath.Join(workspace, "roots", "ok-id"), map[string]string{
			"commands/cmd.md": commandFile("d", "body"),
		})
		var roots [][2]string
		for _, id := range []string{"has:colon", "has.dot", "has space", "ok-id"} {
			roots = append(roots, [2]string{id, filepath.Join(workspace, "roots", id)})
		}
		wantNames(t, discoverRoots(roots...), "ok-id:cmd")
	})

	t.Run("only top-level .md files under commands are read", func(t *testing.T) {
		got := discoverDir(t, map[string]string{
			"commands/top.md":        commandFile("top", "body"),
			"commands/nested/sub.md": commandFile("nested", "body"),
			"commands/other.txt":     commandFile("other", "body"),
			"skills/deep/one/two.md": "---\nname: deep\n---\nbody\n",
		})
		wantNames(t, got, "p:top")
	})
}

// TestPluginBudgets pins the two ceilings: how many files one scan reads and
// how big one of them may be.
func TestPluginBudgets(t *testing.T) {
	t.Run("the file budget stops the scan", func(t *testing.T) {
		files := make(map[string]string, maxPluginFiles+10)
		for i := 0; i < maxPluginFiles+10; i++ {
			files[fmt.Sprintf("commands/cmd-%04d.md", i)] = commandFile("d", "body")
		}
		if got := discoverDir(t, files); len(got) != maxPluginFiles {
			t.Fatalf("read %d entries, want the budget %d", len(got), maxPluginFiles)
		}
	})

	t.Run("an oversized file is skipped", func(t *testing.T) {
		wantNames(t, discoverDir(t, map[string]string{
			"commands/huge.md": commandFile("huge", strings.Repeat("x", maxPluginBytes+1)),
			"commands/kept.md": commandFile("kept", "body"),
		}), "p:kept")
	})
}

// TestSkillDescriptionFoldedScalar covers the folded and literal description
// scalars for both callers: a plugin skill and a disk skill. Six of the plugin
// entries cached on a real machine are written this way, and without the rule
// their rows would read ">-".
func TestSkillDescriptionFoldedScalar(t *testing.T) {
	cases := []struct {
		name string
		fm   string
		want string
	}{
		{
			name: "folded",
			fm:   "description: >-\n  first half\n  second half\n",
			want: "first half second half",
		},
		{
			name: "folded without the chomp",
			fm:   "description: >\n  first half\n  second half\n",
			want: "first half second half",
		},
		{
			name: "literal",
			fm:   "description: |\n  first line\n  second line\n",
			want: "first line\nsecond line",
		},
		{
			name: "literal with the chomp",
			fm:   "description: |-\n  only line\n",
			want: "only line",
		},
		{
			name: "a following top-level key ends the block",
			fm:   "description: >-\n  folded text\nuser-invocable: true\n",
			want: "folded text",
		},
		{
			name: "a blank line inside the block is not the end of it",
			fm:   "description: >-\n  before\n\n  after\n",
			want: "before after",
		},
		{
			name: "a plain scalar is untouched",
			fm:   "description: plain text\n",
			want: "plain text",
		},
		{
			// A quoted marker is a one-character description, not a block:
			// reading it as one would eat the indented line under it.
			name: "a quoted marker is not a block",
			fm:   "description: \">\"\n  not part of it\n",
			want: ">",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := "---\nname: folded-skill\n" + tc.fm + "---\nbody\n"

			got := discoverDir(t, map[string]string{"skills/folded-skill/SKILL.md": file})
			if len(got) != 1 || got[0].Description != tc.want {
				t.Fatalf("plugin skill description %q, want %q", qualifiedNames(got), tc.want)
			}

			disk := t.TempDir()
			writeSkill(t, filepath.Join(disk, ".grok", "skills", "folded-skill", "SKILL.md"), file)
			skills := DiscoverSkills(GrokProvider(), disk, "")
			if len(skills) != 1 || skills[0].Description != tc.want {
				t.Fatalf("disk skill description %+v, want %q", skills, tc.want)
			}
		})
	}
}

func displayNames(cmds []PluginCommand) []string {
	out := make([]string, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, c.Display)
	}
	return out
}

// TestResolvePluginNames is grok's naming rule: bare when it is unambiguous and
// unclaimed, qualified otherwise, nothing when both spellings are spoken for,
// and everything qualified while the agent's catalog is still unknown.
func TestResolvePluginNames(t *testing.T) {
	entry := func(plugin, name string) PluginEntry {
		return PluginEntry{Plugin: plugin, Name: name, Kind: PluginKindCommand}
	}

	cases := []struct {
		name        string
		entries     []PluginEntry
		taken       []string
		provisional bool
		want        []string
	}{
		{
			name:    "a unique name goes bare",
			entries: []PluginEntry{entry("git-commands", "watch-pr")},
			want:    []string{"watch-pr"},
		},
		{
			name:    "two plugins claiming one name both go qualified",
			entries: []PluginEntry{entry("forge", "gauntlet"), entry("flows", "gauntlet")},
			want:    []string{"forge:gauntlet", "flows:gauntlet"},
		},
		{
			name:    "a name the agent advertises goes qualified",
			entries: []PluginEntry{entry("forge", "simplify")},
			taken:   []string{"simplify"},
			want:    []string{"forge:simplify"},
		},
		{
			name:    "a name a builtin already means goes qualified",
			entries: []PluginEntry{entry("some-plugin", "help")},
			want:    []string{"some-plugin:help"},
		},
		{
			name:    "an entry whose qualified spelling is taken too is dropped",
			entries: []PluginEntry{entry("codex", "review")},
			taken:   []string{"review", "codex:review"},
			want:    nil,
		},
		{
			name:        "provisional makes every row qualified",
			entries:     []PluginEntry{entry("git-commands", "watch-pr"), entry("forge", "gauntlet")},
			provisional: true,
			want:        []string{"git-commands:watch-pr", "forge:gauntlet"},
		},
		{
			name:    "the comparison is case-insensitive",
			entries: []PluginEntry{entry("forge", "Simplify"), entry("flows", "SIMPLIFY")},
			taken:   []string{"HELP"},
			want:    []string{"forge:Simplify", "flows:SIMPLIFY"},
		},
		{
			name:    "a taken name differing only in case still qualifies",
			entries: []PluginEntry{entry("forge", "simplify")},
			taken:   []string{"SIMPLIFY"},
			want:    []string{"forge:simplify"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolvePluginNames(tc.entries, tc.taken, tc.provisional)
			if strings.Join(displayNames(got), ",") != strings.Join(tc.want, ",") {
				t.Fatalf("display %v, want %v", displayNames(got), tc.want)
			}
			for _, c := range got {
				if c.Qualified != c.Plugin+":"+c.Bare {
					t.Fatalf("qualified %q for %+v", c.Qualified, c)
				}
			}
		})
	}
}

// TestBuiltinNamesJoinTaken pins that the builtin list is folded in by
// ResolvePluginNames itself, so no caller can forget it.
func TestBuiltinNamesJoinTaken(t *testing.T) {
	for _, name := range BuiltinSlashNames() {
		got := ResolvePluginNames([]PluginEntry{{Plugin: "p", Name: name}}, nil, false)
		if len(got) != 1 || got[0].Display != "p:"+name {
			t.Fatalf("%q resolved to %v", name, displayNames(got))
		}
	}
}
