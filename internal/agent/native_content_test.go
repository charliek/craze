package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skillDoc is the shape of a skill file: a frontmatter name and description,
// and a body underneath. extra is dropped into the frontmatter verbatim, so a
// case can write a block scalar over several lines.
func skillDoc(name, desc string, extra ...string) string {
	fm := "---\nname: " + name + "\ndescription: " + desc + "\n"
	for _, line := range extra {
		fm += line
		if !strings.HasSuffix(line, "\n") {
			fm += "\n"
		}
	}
	return fm + "---\nbody of " + name + "\n"
}

// contentFixture is a native session's world: a workspace that is its own
// repository, a home beside it, and the sources a session would resolve for
// them. The workspace holds a .git so the chain stops there — every fixture
// below means "this project", not whatever directory the test binary happens
// to be run from.
type contentFixture struct {
	src contentSources
	// workspace is the physical spelling, which is what the chain holds and
	// therefore what an entry's Root is compared against.
	workspace string
	home      string
}

func contentTree(t *testing.T, ws, home map[string]string) contentFixture {
	t.Helper()
	base := t.TempDir()
	workspace := writeTree(t, filepath.Join(base, "ws"), ws)
	gitDir(t, workspace)
	homeDir := writeTree(t, filepath.Join(base, "home"), home)
	return contentFixture{
		src:       resolveNativeSources(workspace, homeDir),
		workspace: physical(t, workspace),
		home:      homeDir,
	}
}

// discover runs the scan and hands back both halves of its contract: the
// entries, and every line it wrote about what it refused.
func (f contentFixture) discover() ([]PluginEntry, []string) {
	var lines []string
	got := discoverNative(f.src, func(msg string) { lines = append(lines, msg) })
	return got, lines
}

// wantNoLines is the assertion that a scan had nothing to say, which most of
// them should: a line is for a file craze could not offer, not for one it
// chose not to.
func wantNoLines(t *testing.T, lines []string) {
	t.Helper()
	if len(lines) != 0 {
		t.Fatalf("unexpected diagnostics %q", lines)
	}
}

// TestNativeSourceOrder is §3.2's order: workspace, then user root, then
// plugins, first winning the plugin:name key, and commands before skills
// inside each of them.
func TestNativeSourceOrder(t *testing.T) {
	t.Run("the workspace wins over the user root and a plugin", func(t *testing.T) {
		f := contentTree(t,
			map[string]string{".claude/commands/dup.md": commandFile("from the project", "body")},
			map[string]string{".claude/commands/dup.md": commandFile("from the user", "body")},
		)
		claudeFixture{
			installs: map[string][]claudeInstall{"pack@mkt": {{
				Scope: "user",
				InstallPath: writeTree(t, filepath.Join(f.home, "install"), map[string]string{
					"commands/dup.md": commandFile("from the plugin", "body"),
				}),
			}}},
			user: map[string]bool{"pack@mkt": true},
		}.write(t, f.home, f.workspace)

		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "project:dup", "user:dup", "pack:dup")
		if got[0].Description != "from the project" {
			t.Fatalf("description %q", got[0].Description)
		}
		// Root is what ${CLAUDE_PLUGIN_ROOT} will have to mean for each of
		// them: the chain directory, the user root, the plugin's install.
		if got[0].Root != f.workspace {
			t.Fatalf("project root %q, want %q", got[0].Root, f.workspace)
		}
		if got[1].Root != f.src.UserRoot {
			t.Fatalf("user root %q, want %q", got[1].Root, f.src.UserRoot)
		}
	})

	t.Run("a command beats a skill of one name in every source", func(t *testing.T) {
		f := contentTree(t,
			map[string]string{
				".agents/skills/both/SKILL.md": skillDoc("both", "the project skill"),
				".claude/commands/both.md":     commandFile("the project command", "body"),
			},
			map[string]string{
				".agents/skills/mine/SKILL.md": skillDoc("mine", "the user skill"),
				".claude/commands/mine.md":     commandFile("the user command", "body"),
			},
		)
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "project:both", "user:mine")
		for _, e := range got {
			if e.Kind != PluginKindCommand {
				t.Fatalf("%s:%s is a %s", e.Plugin, e.Name, e.Kind)
			}
		}
	})

	t.Run("a deeper chain directory wins over the repository root", func(t *testing.T) {
		base := t.TempDir()
		repo := writeTree(t, filepath.Join(base, "repo"), map[string]string{
			".claude/commands/dup.md":  commandFile("from the root", "body"),
			".claude/commands/root.md": commandFile("only at the root", "body"),
		})
		gitDir(t, repo)
		sub := writeTree(t, filepath.Join(repo, "service"), map[string]string{
			".claude/commands/dup.md": commandFile("from the subdirectory", "body"),
		})
		got := discoverNative(resolveNativeSources(sub, ""), nil)
		wantNames(t, got, "project:dup", "project:root")
		if got[0].Description != "from the subdirectory" {
			t.Fatalf("description %q", got[0].Description)
		}
		if got[0].Root != physical(t, sub) || got[1].Root != physical(t, repo) {
			t.Fatalf("roots %q %q", got[0].Root, got[1].Root)
		}
	})

	t.Run("a command at the repository root beats a deeper skill", func(t *testing.T) {
		// The chain is one source, so §3.2's "commands before skills within
		// every source" runs across the whole of it: every command directory
		// first, innermost first, and only then the skill roots. Read a
		// directory at a time instead and this subdirectory's skill would take
		// the name, so what /shared meant would depend on where in the
		// checkout craze happened to be started.
		base := t.TempDir()
		repo := writeTree(t, filepath.Join(base, "repo"), map[string]string{
			".claude/commands/shared.md": commandFile("the root's command", "body"),
		})
		gitDir(t, repo)
		sub := writeTree(t, filepath.Join(repo, "service"), map[string]string{
			".agents/skills/shared/SKILL.md": skillDoc("shared", "the subdirectory's skill"),
			".claude/commands/own.md":        commandFile("the subdirectory's command", "body"),
		})
		got := discoverNative(resolveNativeSources(sub, ""), nil)
		wantNames(t, got, "project:own", "project:shared")
		if got[1].Kind != PluginKindCommand || got[1].Description != "the root's command" {
			t.Fatalf("shared is %+v, want the repository root's command", got[1])
		}
	})

	t.Run(".craze/skills is read before .agents/skills", func(t *testing.T) {
		f := contentTree(t, map[string]string{
			".craze/skills/dup/SKILL.md":  skillDoc("dup", "from .craze"),
			".agents/skills/dup/SKILL.md": skillDoc("dup", "from .agents"),
			".agents/skills/own/SKILL.md": skillDoc("own", "only in .agents"),
		}, nil)
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "project:dup", "project:own")
		if got[0].Description != "from .craze" {
			t.Fatalf("description %q", got[0].Description)
		}
	})
}

// TestNativeReservedPluginIDs: "project" and "user" are craze's own words for
// its two pseudo sources, so a real plugin claiming either is skipped whole
// rather than allowed to take entries under a spelling that already means
// something else. Both directions, because each id is reserved by a different
// source.
func TestNativeReservedPluginIDs(t *testing.T) {
	for _, id := range []string{nativeProjectID, nativeUserID} {
		t.Run(id, func(t *testing.T) {
			f := contentTree(t,
				map[string]string{".claude/commands/mine.md": commandFile("the project's own", "body")},
				map[string]string{".claude/commands/yours.md": commandFile("the user's own", "body")},
			)
			key := id + "@mkt"
			claudeFixture{
				installs: map[string][]claudeInstall{key: {{
					Scope: "user",
					InstallPath: writeTree(t, filepath.Join(f.home, "install"), map[string]string{
						"commands/impostor.md": commandFile("from the plugin", "body"),
					}),
				}}},
				user: map[string]bool{key: true},
			}.write(t, f.home, f.workspace)

			got, lines := f.discover()
			// The pseudo sources are untouched and the plugin contributed
			// nothing at all, not even under another name.
			wantNames(t, got, "project:mine", "user:yours")
			if len(lines) != 1 || !strings.Contains(lines[0], `"`+id+`"`) {
				t.Fatalf("diagnostics %q, want one line naming %q", lines, id)
			}
		})
	}
}

// TestNativeSameFileDeduplication: os.SameFile, not the plugin:name key and not
// a string compare. The two cases are the ones that actually happen — a home
// directory that is also a chain directory, and one file under two names.
func TestNativeSameFileDeduplication(t *testing.T) {
	t.Run("a home that is also the workspace lists each entry once", func(t *testing.T) {
		// A dotfiles repository, or craze started in ~: the chain's
		// .agents/skills and the user's own store are the same directory,
		// and project:name and user:name are two different dedupe keys.
		dir := writeTree(t, filepath.Join(t.TempDir(), "dotfiles"), map[string]string{
			".claude/commands/deploy.md":     commandFile("a command", "body"),
			".agents/skills/review/SKILL.md": skillDoc("review", "a skill"),
		})
		gitDir(t, dir)
		got := discoverNative(resolveNativeSources(dir, dir), nil)
		wantNames(t, got, "project:deploy", "project:review")
	})

	t.Run("one file under two names is read once", func(t *testing.T) {
		f := contentTree(t, map[string]string{
			".claude/commands/first.md": commandFile("the only body", "body"),
		}, nil)
		commands := filepath.Join(f.workspace, ".claude", "commands")
		if err := os.Link(filepath.Join(commands, "first.md"), filepath.Join(commands, "second.md")); err != nil {
			t.Skipf("hard link: %v", err)
		}
		got, lines := f.discover()
		wantNoLines(t, lines)
		// Both names are valid and the bodies are identical; what stops the
		// second is that it is the same file, which a path compare would miss
		// here and a case-insensitive volume would miss elsewhere.
		wantNames(t, got, "project:first")
	})

	t.Run("a plugin file hard-linked to a project one is read once", func(t *testing.T) {
		// The de-duplication belongs to the shared discovery, not to native's
		// own two sources: a plugin reaching the same inode by another route —
		// a hard link, or two plugin roots exposing one file — would otherwise
		// list it a second time under a qualified name of its own and spend a
		// second file of the budget on it.
		f := contentTree(t, map[string]string{
			".claude/commands/shipit.md": commandFile("the project's", "body"),
		}, nil)
		install := writeTree(t, filepath.Join(f.home, ".claude", "plugins", "pack"), map[string]string{
			"commands/other.md": commandFile("the plugin's own", "body"),
		})
		linked := filepath.Join(install, "commands", "shipit.md")
		if err := os.Link(filepath.Join(f.workspace, ".claude", "commands", "shipit.md"), linked); err != nil {
			t.Skipf("hard link: %v", err)
		}
		claudeFixture{
			installs: map[string][]claudeInstall{"pack@mkt": {{Scope: "user", InstallPath: install}}},
			user:     map[string]bool{"pack@mkt": true},
		}.write(t, f.home, f.workspace)

		n := newNativeScan(f.src, nil)
		got := n.run()
		// The project reached it first, so it keeps the project's id; the
		// plugin's own file is still found.
		wantNames(t, got, "project:shipit", "pack:other")
		// Three entry files are named by the walks and two are read: the
		// link is refused before the budget is spent on it.
		if n.d.nFiles != 2 {
			t.Fatalf("the scan spent %d files, want 2: one per inode", n.d.nFiles)
		}
	})
}

// TestNativeReadsNoClaudeSkills: Claude Code's own skill folders are Claude
// Code's. Native reads neither the project's nor the user's, whatever is in
// them, while the commands beside them are still read — and a skill linked
// from there into the shared store is found in the store.
func TestNativeReadsNoClaudeSkills(t *testing.T) {
	f := contentTree(t,
		map[string]string{
			".claude/skills/project-only/SKILL.md": skillDoc("project-only", "Claude's alone"),
			".claude/commands/ship.md":             commandFile("the project's", "body"),
		},
		map[string]string{
			".claude/skills/user-only/SKILL.md":   skillDoc("user-only", "Claude's alone"),
			".claude/skills/shared/SKILL.md":      skillDoc("shared", "kept in Claude's folder"),
			".claude/skills/topic/deep/SKILL.md":  skillDoc("deep", "filed by topic"),
			".claude/skills/synced/v1/x/SKILL.md": skillDoc("x", "Claude's snapshot"),
			".claude/commands/mine.md":            commandFile("the user's", "body"),
			".agents/skills/.keep":                "",
		})
	if err := os.Symlink(filepath.Join(f.home, ".claude", "skills", "shared"), filepath.Join(f.home, ".agents", "skills", "shared")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	got, lines := f.discover()
	wantNoLines(t, lines)
	wantNames(t, got, "project:ship", "user:mine", "user:shared")
}

// TestNativeBadNameIsOneLine: the shared parsers' plain reading drops a name it
// cannot offer in silence. Native says so once per file —
// a name with a dot or a colon in it is a typo, not a decision, and a menu that
// is quietly short is no way to find that out.
func TestNativeBadNameIsOneLine(t *testing.T) {
	f := contentTree(t, map[string]string{
		".claude/commands/bad.md":     "---\nname: has:colon\ndescription: d\n---\nbody\n",
		".agents/skills/bad/SKILL.md": skillDoc("has.dot", "d"),
		".claude/commands/ok.md":      commandFile("kept", "body"),
	}, nil)
	got, lines := f.discover()
	wantNames(t, got, "project:ok")
	if len(lines) != 2 {
		t.Fatalf("diagnostics %q, want one per refused file", lines)
	}
	for _, want := range []string{
		filepath.Join(f.workspace, ".claude", "commands", "bad.md"),
		filepath.Join(f.workspace, ".agents", "skills", "bad", "SKILL.md"),
	} {
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Fatalf("diagnostics %q, want one naming %s", lines, want)
		}
	}
}

// TestNativeFrontmatterFields is the native parse option: the three fields
// §3.2 added, for a command and for a skill, and the keys that are read by
// nothing.
func TestNativeFrontmatterFields(t *testing.T) {
	cases := []struct {
		name      string
		fm        string
		whenToUse string
		hidden    bool
		noModel   bool
	}{
		{name: "nothing said", fm: ""},
		{name: "a plain when-to-use", fm: "when-to-use: after a release\n", whenToUse: "after a release"},
		{name: "the underscore spelling", fm: "when_to_use: after a release\n", whenToUse: "after a release"},
		{
			name:      "a folded when-to-use",
			fm:        "when-to-use: >-\n  the first half\n  the second half\n",
			whenToUse: "the first half the second half",
		},
		{
			name:      "a folded when-to-use without the chomp",
			fm:        "when-to-use: >\n  the first half\n  the second half\n",
			whenToUse: "the first half the second half",
		},
		{
			name:      "a literal when-to-use",
			fm:        "when-to-use: |\n  the first line\n  the second line\n",
			whenToUse: "the first line\nthe second line",
		},
		{
			name:      "a literal when-to-use with the chomp",
			fm:        "when-to-use: |-\n  the only line\n",
			whenToUse: "the only line",
		},
		{
			// The block ends at the next top-level key, so the two fields do
			// not run into each other.
			name:      "a following key ends the block",
			fm:        "when-to-use: >-\n  folded text\ndisable-model-invocation: true\n",
			whenToUse: "folded text",
			noModel:   true,
		},
		{name: "user-invocable false is hidden", fm: "user-invocable: false\n", hidden: true},
		{name: "the grok spelling hides it too", fm: "user_invocable: no\n", hidden: true},
		{name: "user-invocable true is not", fm: "user-invocable: true\n"},
		{name: "disable-model-invocation true", fm: "disable-model-invocation: true\n", noModel: true},
		{name: "disable-model-invocation yes", fm: "disable-model-invocation: yes\n", noModel: true},
		{name: "the case does not matter", fm: "disable-model-invocation: TRUE\n", noModel: true},
		{name: "the underscore spelling of it", fm: "disable_model_invocation: Yes\n", noModel: true},
		{
			// isFalsyScalar's rule, the other way up: YAML ends a plain scalar
			// at an unquoted " #", so a comment cannot turn the bit on.
			name:    "a trailing comment does not flip it",
			fm:      "disable-model-invocation: true # kept from the model\n",
			noModel: true,
		},
		{name: "disable-model-invocation false", fm: "disable-model-invocation: false\n"},
		{name: "a value that is neither is not truthy", fm: "disable-model-invocation: maybe\n"},
		{
			// A nested key belongs to its block, not to the document, which is
			// the rule the description and user-invocable readers already hold.
			name: "a nested key is not the document's own",
			fm:   "metadata:\n  disable-model-invocation: true\n  when-to-use: never\n",
		},
		{
			name: "the keys nothing reads are ignored",
			fm: "argument-hint: <pr number>\nallowed-tools: Bash, Read\nmodel: opus\n" +
				"effort: high\ncontext: fresh\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := contentTree(t, map[string]string{
				".claude/commands/probe-command.md": "---\nname: probe-command\ndescription: the description\n" +
					tc.fm + "---\nthe body\n",
				".agents/skills/probe-skill/SKILL.md": "---\nname: probe-skill\ndescription: the description\n" +
					tc.fm + "---\nthe body\n",
			}, nil)
			got, lines := f.discover()
			wantNoLines(t, lines)
			wantNames(t, got, "project:probe-command", "project:probe-skill")
			for _, e := range got {
				if e.Description != "the description" {
					t.Fatalf("%s description %q", e.Name, e.Description)
				}
				if e.WhenToUse != tc.whenToUse {
					t.Fatalf("%s when-to-use %q, want %q", e.Name, e.WhenToUse, tc.whenToUse)
				}
				if e.Hidden != tc.hidden || e.NoModel != tc.noModel {
					t.Fatalf("%s hidden=%v noModel=%v, want %v %v", e.Name, e.Hidden, e.NoModel, tc.hidden, tc.noModel)
				}
			}
		})
	}
}

// TestNativeKeepsAHiddenSkill: native's list keeps a skill its frontmatter
// hides, so that naming is stable and the model still sees it.
func TestNativeKeepsAHiddenSkill(t *testing.T) {
	files := map[string]string{
		"skills/hidden/SKILL.md": skillDoc("hidden", "a hidden skill", "user-invocable: false"),
		"skills/shown/SKILL.md":  skillDoc("shown", "a visible skill"),
	}
	f := contentTree(t, map[string]string{
		".agents/skills/hidden/SKILL.md": files["skills/hidden/SKILL.md"],
		".agents/skills/shown/SKILL.md":  files["skills/shown/SKILL.md"],
	}, nil)
	got, _ := f.discover()
	wantNames(t, got, "project:hidden", "project:shown")
	if !got[0].Hidden || got[1].Hidden {
		t.Fatalf("hidden bits %v %v", got[0].Hidden, got[1].Hidden)
	}
}

// TestNativePluginsAreParsedNatively: the parse option is the scan's, not each
// source's. An installed plugin is the bulk of the owner's content, so a plugin
// read with the plain reading (the zero pluginParseOpts) inside a native scan
// would drop every hidden skill, leave WhenToUse and NoModel empty for the
// catalog C6 builds out of exactly these rows, and say nothing about a file
// whose name craze could never offer.
func TestNativePluginsAreParsedNatively(t *testing.T) {
	files := map[string]string{
		"skills/quiet/SKILL.md": skillDoc("quiet", "not for the menu", "user-invocable: false"),
		"skills/timed/SKILL.md": skillDoc("timed", "a listed skill", "when-to-use: after a release"),
		"skills/mine/SKILL.md":  skillDoc("mine", "the user's alone", "disable-model-invocation: true"),
		"commands/ok.md":        commandFile("a plain command", "body"),
		"commands/bad name.md":  commandFile("a name craze could never offer", "body"),
	}
	f := contentTree(t, nil, nil)
	install := writeTree(t, filepath.Join(f.home, ".claude", "plugins", "pack"), files)
	claudeFixture{
		installs: map[string][]claudeInstall{"pack@mkt": {{Scope: "user", InstallPath: install}}},
		user:     map[string]bool{"pack@mkt": true},
	}.write(t, f.home, f.workspace)

	got, lines := f.discover()
	// The hidden skill is kept, so it takes part in naming and reaches the
	// catalog; the badly named command is the one entry that goes.
	wantNames(t, got, "pack:ok", "pack:mine", "pack:quiet", "pack:timed")
	byName := map[string]PluginEntry{}
	for _, e := range got {
		byName[e.Name] = e
	}
	if !byName["quiet"].Hidden {
		t.Fatalf("quiet is %+v, want a Hidden entry rather than a dropped one", byName["quiet"])
	}
	if got := byName["timed"].WhenToUse; got != "after a release" {
		t.Fatalf("timed when-to-use %q", got)
	}
	if !byName["mine"].NoModel {
		t.Fatalf("mine is %+v, want NoModel", byName["mine"])
	}
	if byName["ok"].Hidden || byName["ok"].NoModel || byName["ok"].WhenToUse != "" {
		t.Fatalf("ok is %+v, want the three fields at their zero values", byName["ok"])
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "bad name") {
		t.Fatalf("diagnostics %q, want one naming the file craze refused", lines)
	}
}

// TestNativeLayoutDepth: a project's commands and skills are read at the depth
// the convention puts them and no deeper, the user's own included.
func TestNativeLayoutDepth(t *testing.T) {
	f := contentTree(t,
		map[string]string{
			".claude/commands/top.md":          commandFile("read", "body"),
			".claude/commands/nested/deep.md":  commandFile("not read", "body"),
			".claude/commands/other.txt":       commandFile("not markdown", "body"),
			".agents/skills/one/SKILL.md":      skillDoc("one", "read"),
			".agents/skills/one/two/SKILL.md":  skillDoc("two", "not read"),
			".agents/skills/README.md":         "not a skill\n",
			".agents/skills/three/SKILL.md":    skillDoc("three", "read"),
			".agents/skills/four/OTHER.md":     skillDoc("four", "not a SKILL.md"),
			".agents/skills/five/SKILL.md.bak": skillDoc("five", "not a SKILL.md"),
		},
		map[string]string{
			".agents/skills/flat/SKILL.md":           skillDoc("flat", "read"),
			".agents/skills/topic/nested/SKILL.md":   skillDoc("nested", "not read"),
			".craze/skills/own/SKILL.md":             skillDoc("own", "read"),
			".craze/skills/own/deeper/SKILL.md":      skillDoc("deeper", "not read"),
			".claude/commands/user-top.md":           commandFile("read", "body"),
			".claude/commands/nested/user-deep.md":   commandFile("not read", "body"),
			".claude/rules/not-content.md":           "rules are the instruction loader's\n",
			".claude/plugins/installed_plugins.json": "{}",
			".agents/skills/topic/notes.md":          "not a skill\n",
			".craze/config.toml":                     "theme = \"nord\"\n",
		},
	)
	got, lines := f.discover()
	wantNoLines(t, lines)
	wantNames(t, got,
		"project:top", "project:one", "project:three",
		"user:user-top", "user:own", "user:flat",
	)
}

// TestNativeBudgetIsOneAcrossTheSources: the file budget is the scan's, not
// each source's, so a workspace that exhausts it leaves nothing for the user
// root or the plugins behind it. The plugin source is installed and enabled
// here on purpose: without one the case would pass just as well against a
// plugin phase that started its own count.
func TestNativeBudgetIsOneAcrossTheSources(t *testing.T) {
	ws := make(map[string]string, maxPluginFiles)
	for i := 0; i < maxPluginFiles; i++ {
		ws[fmt.Sprintf(".claude/commands/cmd-%04d.md", i)] = commandFile("d", "body")
	}
	f := contentTree(t, ws, map[string]string{
		".claude/commands/user-cmd.md":    commandFile("d", "body"),
		".agents/skills/user-sk/SKILL.md": skillDoc("user-sk", "d"),
	})
	install := writeTree(t, filepath.Join(f.home, ".claude", "plugins", "pack"), map[string]string{
		"commands/plugin-cmd.md":    commandFile("d", "body"),
		"skills/plugin-sk/SKILL.md": skillDoc("plugin-sk", "d"),
	})
	claudeFixture{
		installs: map[string][]claudeInstall{"pack@mkt": {{Scope: "user", InstallPath: install}}},
		user:     map[string]bool{"pack@mkt": true},
	}.write(t, f.home, f.workspace)

	got, _ := f.discover()
	if len(got) != maxPluginFiles {
		t.Fatalf("read %d entries, want the budget %d", len(got), maxPluginFiles)
	}
	for _, e := range got {
		if e.Plugin != nativeProjectID {
			t.Fatalf("%s:%s was read past the budget", e.Plugin, e.Name)
		}
	}
	// The control: the same plugin is found when there is budget left for it,
	// so its absence above is the budget and not a misconfigured fixture.
	bare := contentTree(t, nil, nil)
	claudeFixture{
		installs: map[string][]claudeInstall{"pack@mkt": {{Scope: "user", InstallPath: install}}},
		user:     map[string]bool{"pack@mkt": true},
	}.write(t, bare.home, bare.workspace)
	spare, _ := bare.discover()
	wantNames(t, spare, "pack:plugin-cmd", "pack:plugin-sk")
}

// TestNativeSymlinksAndGitignore: a link where content should be is not
// followed, whichever end of the layout it is at, and .gitignore is not
// consulted at all — grok-build honours it, craze deliberately does not (§4).
func TestNativeSymlinksAndGitignore(t *testing.T) {
	t.Run("a symlinked commands or skills root is skipped", func(t *testing.T) {
		f := contentTree(t, map[string]string{
			"outside/secret.md":             commandFile("secret", "body"),
			"outside/secret-skill/SKILL.md": skillDoc("secret-skill", "secret"),
			".claude/keep":                  "",
			".craze/keep":                   "",
			".agents/keep":                  "",
		}, nil)
		for _, rel := range []string{".claude/commands", ".craze/skills", ".agents/skills"} {
			if err := os.Symlink(filepath.Join(f.workspace, "outside"), filepath.Join(f.workspace, filepath.FromSlash(rel))); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got)
	})

	t.Run("a symlinked entry file is skipped", func(t *testing.T) {
		f := contentTree(t, map[string]string{
			"outside/linked.md":             commandFile("linked", "body"),
			"outside/linked-skill/SKILL.md": skillDoc("linked-skill", "linked"),
			".claude/commands/kept.md":      commandFile("kept", "body"),
			".agents/skills/kept/SKILL.md":  skillDoc("kept-skill", "kept"),
			".agents/skills/linked/keep":    "",
		}, nil)
		links := map[string]string{
			filepath.Join(f.workspace, ".claude", "commands", "linked.md"):        filepath.Join(f.workspace, "outside", "linked.md"),
			filepath.Join(f.workspace, ".agents", "skills", "linked", "SKILL.md"): filepath.Join(f.workspace, "outside", "linked-skill", "SKILL.md"),
		}
		for link, target := range links {
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "project:kept", "project:kept-skill")
	})

	t.Run("a top-level symlinked user skill directory is followed while nested, file and loop links are skipped", func(t *testing.T) {
		f := contentTree(t, nil, map[string]string{
			"outside/linked/SKILL.md":                  skillDoc("linked", "from top-level symlink"),
			"outside/no-skill/README.md":               "not a skill",
			"outside/file.txt":                         "not a directory",
			"outside/nested-target/SKILL.md":           skillDoc("nested-linked", "nested symlink must skip"),
			".agents/skills/kept/SKILL.md":             skillDoc("kept", "kept"),
			".agents/skills/topic/keep":                "",
			".agents/skills/symlinked-file/sibling.md": skillDoc("sibling-link", "intra-root symlinked SKILL.md must skip"),
		})
		mustSymlink := func(target, link string) {
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}
		mustSymlink(filepath.Join(f.home, "outside", "linked"), filepath.Join(f.home, ".agents", "skills", "linked"))
		mustSymlink(filepath.Join(f.home, "outside", "no-skill"), filepath.Join(f.home, ".agents", "skills", "no-skill"))
		mustSymlink(filepath.Join(f.home, "outside", "file.txt"), filepath.Join(f.home, ".agents", "skills", "not-a-dir"))
		mustSymlink(filepath.Join(f.home, "outside", "missing"), filepath.Join(f.home, ".agents", "skills", "dangling"))
		loop := filepath.Join(f.home, ".agents", "skills", "loop")
		mustSymlink(loop, loop)
		mustSymlink(filepath.Join(f.home, "outside", "nested-target"), filepath.Join(f.home, ".agents", "skills", "topic", "nested-linked"))
		// Relative intra-root symlink (SKILL.md -> sibling.md) must also be rejected.
		mustSymlink("sibling.md", filepath.Join(f.home, ".agents", "skills", "symlinked-file", "SKILL.md"))

		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "user:kept", "user:linked")
		wantPath := physical(t, filepath.Join(f.home, "outside", "linked", "SKILL.md"))
		if got[1].Path != wantPath {
			t.Fatalf("linked Path = %q, want resolved %q", got[1].Path, wantPath)
		}
		if got[1].Root != f.src.UserAgentsRoot {
			t.Fatalf("linked Root = %q, want %q", got[1].Root, f.src.UserAgentsRoot)
		}
	})

	t.Run("a symlinked user root is followed", func(t *testing.T) {
		// The root is configuration, not content: a ~/.claude that links into
		// a dotfiles checkout is the ordinary arrangement, and it is the user
		// pointing at their own files — the distinction plugin discovery draws
		// between an install root that is a link (followed) and a link inside a
		// plugin (refused). Only what is under the root is filtered.
		f := contentTree(t, nil, map[string]string{
			"dotfiles/agents/skills/kept/SKILL.md": skillDoc("kept", "through the link"),
			"dotfiles/claude/commands/also.md":     commandFile("through the link", "body"),
		})
		for name, root := range map[string]string{"claude": f.src.UserRoot, "agents": f.src.UserAgentsRoot} {
			if err := os.Symlink(filepath.Join(f.home, "dotfiles", name), root); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "user:also", "user:kept")
	})

	t.Run("a .gitignore changes nothing", func(t *testing.T) {
		f := contentTree(t, map[string]string{
			".gitignore":                    ".claude/\n.agents/\n",
			".claude/commands/ignored.md":   commandFile("still read", "body"),
			".agents/skills/one/SKILL.md":   skillDoc("one", "still read"),
			".agents/skills/one/.gitignore": "*\n",
		}, nil)
		got, _ := f.discover()
		wantNames(t, got, "project:ignored", "project:one")
	})
}

// TestNativeNameIdentityAsymmetry pins a difference native inherits rather
// than chooses: a skill's name goes through the plugin normalisation
// (lowercased, whitespace runs folded to "-") before the identifier class is
// applied, and a command's does not. So `name: Foo` is a skill called foo and
// a command still called Foo, and `name: My Skill` is my-skill while
// `name: My Command` is refused with a line.
//
// Both halves are deliberate. The normalisation is the shared parser's own
// tested behaviour (parsePluginSkill), and changing it for native would fork a
// parser; keeping it means the owner's skills survive a name nobody
// kebab-cased. The command side stays strict because a command's name
// is the file's stem as often as the frontmatter's, and folding it would
// invent a spelling the author never wrote.
func TestNativeNameIdentityAsymmetry(t *testing.T) {
	f := contentTree(t, map[string]string{
		".claude/commands/kept.md":        "---\nname: Ship\ndescription: d\n---\nbody\n",
		".claude/commands/spaced.md":      "---\nname: My Command\ndescription: d\n---\nbody\n",
		".agents/skills/a-upper/SKILL.md": skillDoc("Foo", "d"),
		".agents/skills/b-space/SKILL.md": skillDoc("My Skill", "d"),
	}, nil)
	got, lines := f.discover()
	wantNames(t, got, "project:Ship", "project:foo", "project:my-skill")
	if len(lines) != 1 || !strings.Contains(lines[0], "spaced.md") {
		t.Fatalf("diagnostics %q, want one about the command craze could not offer", lines)
	}
}

// TestNativeRelocatedUserRoot is A2, the seam's whole point: the loaders are
// told where content is and go nowhere else. The user root here has another
// name in another place, there is no home at all, and no plugin source.
//
// The process's own HOME is pointed at a decoy holding content of exactly the
// shape a reader would look for, because an empty home proves nothing: the
// assertion has to be that a loader reaching for HomeDir() *finds* something,
// and that none of it is here. t.Setenv, not a real home, so the case says the
// same thing on any machine.
// TestNativeUserSkillStores pins the user's two skill stores, ~/.craze/skills
// and ~/.agents/skills: direct reads, a flat walk, craze's own store winning a
// name both hold, one file for a link between them (os.SameFile, file budget
// included), links into a dotfiles checkout, and [compat.claude] skills=false.
func TestNativeUserSkillStores(t *testing.T) {
	t.Run("discovers ~/.agents/skills directly and keeps the flat layout", func(t *testing.T) {
		f := contentTree(t, nil, map[string]string{
			".agents/skills/shared/SKILL.md":        skillDoc("shared", "from canonical store"),
			".agents/skills/shared/nested/SKILL.md": skillDoc("nested-child", "must not surface"),
			".agents/skills/pdf/SKILL.md":           skillDoc("pdf", "a name Claude ships too"),
		})
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "user:pdf", "user:shared")
		for _, e := range got {
			if e.Root != f.src.UserAgentsRoot {
				t.Fatalf("%s Root = %q, want %q", e.Name, e.Root, f.src.UserAgentsRoot)
			}
		}
	})

	t.Run("symlink ~/.craze/skills/<name> -> ~/.agents/skills/<name> dedupes via os.SameFile in one budget slot", func(t *testing.T) {
		f := contentTree(t, nil, map[string]string{
			".agents/skills/craze/SKILL.md": skillDoc("craze", "canonical craze skill"),
			".craze/skills/.keep":           "",
		})
		if err := os.Symlink(
			filepath.Join(f.home, ".agents", "skills", "craze"),
			filepath.Join(f.home, ".craze", "skills", "craze"),
		); err != nil {
			t.Skipf("symlink: %v", err)
		}
		n := newNativeScan(f.src, nil)
		got := n.run()
		wantNames(t, got, "user:craze")
		if n.d.nFiles != 1 {
			t.Fatalf("nFiles = %d, want 1 (symlinked skill must spend one inode budget slot)", n.d.nFiles)
		}
		wantPath := physical(t, filepath.Join(f.home, ".agents", "skills", "craze", "SKILL.md"))
		if got[0].Path != wantPath {
			t.Fatalf("Path = %q, want %q", got[0].Path, wantPath)
		}
	})

	t.Run("a distinct ~/.craze/skills directory overrides ~/.agents/skills on collision", func(t *testing.T) {
		f := contentTree(t, nil, map[string]string{
			".craze/skills/dup/SKILL.md":  skillDoc("dup", "from craze"),
			".agents/skills/dup/SKILL.md": skillDoc("dup", "from agents"),
		})
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "user:dup")
		if got[0].Description != "from craze" {
			t.Fatalf("Description = %q, want %q", got[0].Description, "from craze")
		}
	})

	t.Run("NoSkills disables both stores and the project's", func(t *testing.T) {
		f := contentTree(t, map[string]string{
			".craze/skills/p/SKILL.md":  skillDoc("p", "project"),
			".agents/skills/q/SKILL.md": skillDoc("q", "project"),
		}, map[string]string{
			".craze/skills/a/SKILL.md":  skillDoc("a", "craze"),
			".agents/skills/b/SKILL.md": skillDoc("b", "agents"),
		})
		f.src = ClaudeCompat{NoSkills: true}.sources(f.src)
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got)
	})

	t.Run("follows symlinked user ~/.agents/skills root (dotfiles)", func(t *testing.T) {
		base := t.TempDir()
		dotfilesSkills := filepath.Join(base, "dotfiles", "agents-skills")
		writeTree(t, dotfilesSkills, map[string]string{
			"craze/SKILL.md": skillDoc("craze", "from dotfiles"),
		})
		f := contentTree(t, nil, nil)
		if err := os.MkdirAll(filepath.Join(f.home, ".agents"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dotfilesSkills, filepath.Join(f.home, ".agents", "skills")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		got, lines := f.discover()
		wantNoLines(t, lines)
		wantNames(t, got, "user:craze")
	})

	t.Run("CRAZE_HOME moves craze's store, and only for a session reading the real home", func(t *testing.T) {
		base := physical(t, t.TempDir())
		home := writeTree(t, filepath.Join(base, "home"), map[string]string{
			".craze/skills/stale/SKILL.md":   skillDoc("stale", "not where craze lives now"),
			".agents/skills/shared/SKILL.md": skillDoc("shared", "follows HOME"),
		})
		moved := writeTree(t, filepath.Join(base, "moved"), map[string]string{
			"skills/own/SKILL.md": skillDoc("own", "craze's own"),
		})
		ws := writeTree(t, filepath.Join(base, "ws"), nil)
		gitDir(t, ws)
		t.Setenv("HOME", home)
		t.Setenv("CRAZE_HOME", moved)
		wantNames(t, discoverNative(nativeSources(ws, ""), nil), "user:own", "user:shared")
		// ContentHome is a test's isolation: nothing of the environment's.
		wantNames(t, discoverNative(nativeSources(ws, home), nil), "user:stale", "user:shared")
	})
}

func TestNativeRelocatedUserRoot(t *testing.T) {
	base := t.TempDir()
	decoy := writeTree(t, filepath.Join(base, "decoy-home"), map[string]string{
		".claude/commands/decoy-cmd.md":        commandFile("nobody asked for this", "body"),
		".craze/skills/decoy-skill/SKILL.md":   skillDoc("decoy-skill", "nobody asked for this"),
		".agents/skills/decoy-agents/SKILL.md": skillDoc("decoy-agents", "nobody asked for this"),
	})
	t.Setenv("HOME", decoy)
	// The control: the decoy really is where a reader with no sources would
	// go, so its absence below is the seam and not an empty directory.
	if got := HomeDir(); got != decoy {
		t.Fatalf("HomeDir() = %q, want the decoy %q", got, decoy)
	}
	if found := discoverNative(contentSources{
		UserRoot:       filepath.Join(HomeDir(), ".claude"),
		UserCrazeRoot:  filepath.Join(HomeDir(), ".craze"),
		UserAgentsRoot: filepath.Join(HomeDir(), ".agents"),
		Layout:         claudeLayout(),
	}, nil); len(found) != 3 {
		t.Fatalf("the decoy holds %v, want the three entries it was written with", qualifiedNames(found))
	}

	workspace := writeTree(t, filepath.Join(base, "ws"), map[string]string{
		".claude/commands/project-cmd.md": commandFile("the project's", "body"),
	})
	gitDir(t, workspace)
	imported := writeTree(t, filepath.Join(base, "elsewhere", "imported-claude-content"), map[string]string{
		"commands/imported-cmd.md":       commandFile("the user's", "body"),
		"skills/imported-skill/SKILL.md": skillDoc("imported-skill", "a Claude root's skills are not read"),
	})

	src := contentSources{
		Chain:    []string{physical(t, workspace)},
		UserRoot: imported,
		Layout:   claudeLayout(),
		Plugins:  PluginScan{},
		Home:     "",
	}
	var lines []string
	got := discoverNative(src, func(msg string) { lines = append(lines, msg) })
	wantNoLines(t, lines)
	wantNames(t, got, "project:project-cmd", "user:imported-cmd")
	for _, e := range got[1:] {
		if e.Root != imported {
			t.Fatalf("user root %q, want %q", e.Root, imported)
		}
		if !strings.HasPrefix(e.Path, imported+string(os.PathSeparator)) {
			t.Fatalf("path %q is not under the relocated root", e.Path)
		}
	}
}

// TestNativeDiscoveryNeverFails: the shapes a half-written or hostile tree
// comes in each contribute nothing, and none of them stops the scan.
func TestNativeDiscoveryNeverFails(t *testing.T) {
	f := contentTree(t, map[string]string{
		".claude/commands/unclosed.md": "---\nname: unclosed\n\nno closing delimiter\n",
		".claude/commands/empty.md":    "---\ndescription: nothing follows\n---\n\n   \n",
		".claude/commands/huge.md":     commandFile("huge", strings.Repeat("x", maxPluginBytes+1)),
		".claude/commands/kept.md":     commandFile("kept", "body"),
		".agents/skills/nofile/keep":   "",
	}, map[string]string{
		".claude/settings.json":                  "{not json",
		".claude/plugins/installed_plugins.json": "[[[",
		".claude/commands/user-kept.md":          commandFile("kept", "body"),
	})
	got, lines := f.discover()
	wantNoLines(t, lines)
	wantNames(t, got, "project:kept", "user:user-kept")

	// Nothing at all: no chain, no user root, no plugins.
	if got := discoverNative(contentSources{Layout: claudeLayout()}, nil); len(got) != 0 {
		t.Fatalf("empty sources found %v", qualifiedNames(got))
	}

	// A sources value with no layout names nowhere to look, which must not
	// resolve to the chain directory itself and read every markdown file
	// beside the workspace.
	bare := discoverNative(contentSources{Chain: []string{f.workspace}, UserRoot: f.src.UserRoot}, nil)
	if len(bare) != 0 {
		t.Fatalf("a layout-less scan found %v", qualifiedNames(bare))
	}
}
