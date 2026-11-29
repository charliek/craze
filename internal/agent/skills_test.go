package agent

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestDiscoverSkillsCursorSkipsPlugins(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".cursor", "skills", "ok", "SKILL.md"), `---
name: ok
description: keep
---
`)
	writeSkill(t, filepath.Join(cwd, ".cursor", "plugins", "p", "skills", "plug", "SKILL.md"), `---
name: plug
description: skip
---
`)
	got := DiscoverSkills(CursorProvider(), cwd, "")
	if len(got) != 1 || got[0].Name != "ok" {
		t.Fatalf("cursor skills %v", got)
	}
}

func TestDiscoverSkillsSkipsNonRegular(t *testing.T) {
	cwd := t.TempDir()
	path := filepath.Join(cwd, ".cursor", "skills", "fifo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	got := DiscoverSkills(CursorProvider(), cwd, "")
	for _, sk := range got {
		if sk.Name == "fifo" {
			t.Fatal("fifo SKILL.md must be skipped")
		}
	}
}

// TestCursorNameFromDirIgnoresFrontmatterName pins cursor-agent's verified
// rule (plan 009 §3.6): the directory basename is the identity outright, the
// frontmatter name is not even a fallback.
func TestCursorNameFromDirIgnoresFrontmatterName(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".cursor", "skills", "dir-alpha", "SKILL.md"), `---
name: fm-alpha
description: alpha
---
`)
	got := DiscoverSkills(CursorProvider(), cwd, "")
	if len(got) != 1 || got[0].Name != "dir-alpha" {
		t.Fatalf("cursor should name by directory: %v", got)
	}
}

// TestGrokFrontmatterNameWins pins the opposite rule for grok: the
// frontmatter name is the identity, the directory is only the fallback.
func TestGrokFrontmatterNameWins(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".grok", "skills", "dir-alpha", "SKILL.md"), `---
name: fm-alpha
description: alpha
---
`)
	got := DiscoverSkills(GrokProvider(), cwd, "")
	if len(got) != 1 || got[0].Name != "fm-alpha" {
		t.Fatalf("grok should keep the frontmatter name: %v", got)
	}
}

// TestUserInvocableExcludesOnBothProviders covers both field spellings
// (cursor's user-invocable, grok's user_invocable), both falsy values (false,
// no), a quoted value, and a case-insensitive key, on both providers.
func TestUserInvocableExcludesOnBothProviders(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{"bare false", "user-invocable: false"},
		{"quoted false", `user-invocable: "false"`},
		{"no", "user-invocable: no"},
		{"grok spelling", "user_invocable: false"},
		{"key case-insensitive", "User-Invocable: false"},
		// codex review: a trailing YAML comment ends the plain scalar, so the
		// value is still false and the skill is still hidden.
		{"trailing comment", "user-invocable: false # hidden from the picker"},
		// codex review: a quoted key is the same key.
		{"quoted key", `"user-invocable": false`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cwd := t.TempDir()
			body := "---\nname: hidden\ndescription: hidden skill\n" + tc.line + "\n---\n"
			writeSkill(t, filepath.Join(cwd, ".cursor", "skills", "hidden", "SKILL.md"), body)
			writeSkill(t, filepath.Join(cwd, ".grok", "skills", "hidden", "SKILL.md"), body)
			if got := DiscoverSkills(CursorProvider(), cwd, ""); len(got) != 0 {
				t.Fatalf("cursor: hidden skill must be excluded: %v", got)
			}
			if got := DiscoverSkills(GrokProvider(), cwd, ""); len(got) != 0 {
				t.Fatalf("grok: hidden skill must be excluded: %v", got)
			}
		})
	}
}

// TestNestedUserInvocableIsNotTheDocumentsOwn: cursor's frontmatter nests keys
// under `metadata:`, and the agents read only the top-level user-invocable. A
// nested one belongs to the block, so the skill stays visible — the parser must
// not flatten the indentation away and hide a skill the agent shows.
func TestNestedUserInvocableIsNotTheDocumentsOwn(t *testing.T) {
	cwd := t.TempDir()
	body := "---\nname: nested\ndescription: still visible\nmetadata:\n  user-invocable: false\n---\n"
	writeSkill(t, filepath.Join(cwd, ".cursor", "skills", "nested", "SKILL.md"), body)
	writeSkill(t, filepath.Join(cwd, ".grok", "skills", "nested", "SKILL.md"), body)
	for _, p := range []Provider{CursorProvider(), GrokProvider()} {
		got := DiscoverSkills(p, cwd, "")
		if len(got) != 1 || got[0].Name != "nested" {
			t.Fatalf("%s: a nested user-invocable must not hide the skill: %v", p.Name(), got)
		}
	}
}

// TestDirNameWhitespaceIsNotTrimmedAway: the token check runs on the directory
// basename as it is. A trailing space would survive a trim as a perfectly good
// name, and a non-breaking space is whitespace the old ContainsAny never saw.
func TestDirNameWhitespaceIsNotTrimmedAway(t *testing.T) {
	for _, dir := range []string{"trailing ", "non\u00a0breaking"} {
		t.Run(dir, func(t *testing.T) {
			cwd := t.TempDir()
			writeSkill(t, filepath.Join(cwd, ".cursor", "skills", dir, "SKILL.md"), "---\nname: fm-name\n---\n")
			if got := DiscoverSkills(CursorProvider(), cwd, ""); len(got) != 0 {
				t.Fatalf("a directory name with whitespace must be dropped: %#v", got)
			}
		})
	}
}

// TestFrontmatterPresentNoDescriptionEmpty: a frontmatter block with no
// description key leaves the description empty (today's "(skill)" label
// downstream), rather than falling back to the body.
func TestFrontmatterPresentNoDescriptionEmpty(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".cursor", "skills", "nodesc", "SKILL.md"), `---
name: nodesc
---

this body line must not leak into the description
`)
	got := DiscoverSkills(CursorProvider(), cwd, "")
	if len(got) != 1 || got[0].Description != "" {
		t.Fatalf("frontmatter without description must be empty: %v", got)
	}
}

// TestNoFrontmatterFirstBodyLineLiteral: a SKILL.md with no frontmatter block
// at all takes its description from the first non-empty body line, verbatim
// — a "# Heading" keeps its "#" rather than being read as markdown.
func TestNoFrontmatterFirstBodyLineLiteral(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".cursor", "skills", "nofm", "SKILL.md"),
		"\n\n# Heading kept literally\n\nmore body\n")
	got := DiscoverSkills(CursorProvider(), cwd, "")
	if len(got) != 1 || got[0].Description != "# Heading kept literally" {
		t.Fatalf("no-frontmatter description must be the literal first body line: %v", got)
	}
}

// TestDirNameWithSpaceDroppedUnderNameFromDir: cursor names a skill by its
// directory, and a directory name containing whitespace fails the existing
// single-token check, so the skill is dropped rather than offered malformed.
func TestDirNameWithSpaceDroppedUnderNameFromDir(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".cursor", "skills", "dir alpha", "SKILL.md"), `---
description: has a space in its directory name
---
`)
	got := DiscoverSkills(CursorProvider(), cwd, "")
	if len(got) != 0 {
		t.Fatalf("a directory name with a space must be dropped: %v", got)
	}
}

// TestGrokWalksAgentsSkills pins grok's second root: grok-build always scans
// .agents/skills alongside .grok/skills.
func TestGrokWalksAgentsSkills(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".agents", "skills", "agentskill", "SKILL.md"), `---
name: agentskill
description: from .agents
---
`)
	got := DiscoverSkills(GrokProvider(), cwd, "")
	if len(got) != 1 || got[0].Name != "agentskill" {
		t.Fatalf("grok should walk .agents/skills: %v", got)
	}
}

// TestGrokSkillsRootPrecedence: .grok/skills is scanned before .agents/skills,
// so a name in both keeps the .grok/skills.
func TestGrokSkillsRootPrecedence(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".grok", "skills", "dup", "SKILL.md"), `---
name: dup
description: from .grok
---
`)
	writeSkill(t, filepath.Join(cwd, ".agents", "skills", "dup", "SKILL.md"), `---
name: dup
description: from .agents
---
`)
	got := DiscoverSkills(GrokProvider(), cwd, "")
	if len(got) != 1 || got[0].Description != "from .grok" {
		t.Fatalf(".grok/skills should win over .agents/skills: %v", got)
	}
}

func TestDiscoverSkillsUserSymlinks(t *testing.T) {
	t.Run("follows top-level user skill symlinks and skips workspace, nested, file, loop and cursor-plugins links", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		home := filepath.Join(base, "home")
		writeSkill(t, filepath.Join(base, "ext", "real-skill", "SKILL.md"), "---\nname: fm-real\ndescription: real\n---\n")
		writeSkill(t, filepath.Join(base, "ext", "ws-secret", "SKILL.md"), "---\nname: ws-secret\ndescription: secret\n---\n")
		writeSkill(t, filepath.Join(base, "ext", "nested-target", "SKILL.md"), "---\nname: nested-target\ndescription: nested\n---\n")
		writeSkill(t, filepath.Join(home, ".cursor", "plugins", "p", "skills", "plug", "SKILL.md"), "---\nname: plug\ndescription: plugin\n---\n")
		if err := os.MkdirAll(filepath.Join(ws, ".cursor", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".claude", "skills", "topic"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".cursor", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".grok", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		mustLink := func(target, link string) {
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}
		// User-scope top-level symlink with alias name: Cursor uses link basename ("my-alias"), Grok uses frontmatter ("fm-real").
		mustLink(filepath.Join(base, "ext", "real-skill"), filepath.Join(home, ".claude", "skills", "my-alias"))
		mustLink(filepath.Join(base, "ext", "real-skill"), filepath.Join(home, ".grok", "skills", "grok-alias"))
		// Workspace symlink must NOT be followed.
		mustLink(filepath.Join(base, "ext", "ws-secret"), filepath.Join(ws, ".cursor", "skills", "ws-secret"))
		// Nested symlink under user root must NOT be followed.
		mustLink(filepath.Join(base, "ext", "nested-target"), filepath.Join(home, ".claude", "skills", "topic", "nested-target"))
		// Symlink into .cursor/plugins must NOT bypass SkipCursorPlugins.
		mustLink(filepath.Join(home, ".cursor", "plugins", "p", "skills", "plug"), filepath.Join(home, ".cursor", "skills", "plug-escape"))
		// Self-loop must not hang or fail.
		loop := filepath.Join(home, ".claude", "skills", "loop")
		mustLink(loop, loop)

		cursorGot := DiscoverSkills(CursorProvider(), ws, home)
		if len(cursorGot) != 1 || cursorGot[0].Name != "my-alias" {
			t.Fatalf("cursor skills = %v, want [my-alias]", cursorGot)
		}
		grokGot := DiscoverSkills(GrokProvider(), ws, home)
		if len(grokGot) != 1 || grokGot[0].Name != "fm-real" {
			t.Fatalf("grok skills = %v, want [fm-real]", grokGot)
		}

		// When workspace == home, user-scope symlinks are still followed.
		sameGot := DiscoverSkills(CursorProvider(), home, home)
		if len(sameGot) != 1 || sameGot[0].Name != "my-alias" {
			t.Fatalf("workspace==home cursor skills = %v, want [my-alias]", sameGot)
		}
	})

	t.Run("dedupes symlinked skill across .agents/skills and .claude/skills without shadowing valid names", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		home := filepath.Join(base, "home")
		// Workspace owns "foo"; home .cursor/skills/foo aliases .agents/skills/bar.
		// Discarding the colliding "foo" alias must NOT suppress the valid "bar" skill.
		writeSkill(t, filepath.Join(ws, ".cursor", "skills", "foo", "SKILL.md"), "---\nname: foo\ndescription: ws foo\n---\n")
		writeSkill(t, filepath.Join(home, ".agents", "skills", "bar", "SKILL.md"), "---\nname: bar\ndescription: home bar\n---\n")
		if err := os.MkdirAll(filepath.Join(home, ".cursor", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(home, ".agents", "skills", "bar"), filepath.Join(home, ".cursor", "skills", "foo")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := os.Symlink(filepath.Join(home, ".agents", "skills", "bar"), filepath.Join(home, ".claude", "skills", "bar-alias")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		got := DiscoverSkills(CursorProvider(), ws, home)
		if len(got) != 2 || got[0].Name != "foo" || got[1].Name != "bar" {
			t.Fatalf("cursor skills = %v, want [foo bar]", got)
		}
	})

	t.Run("follows symlinked user root, excludes symlinked cursor plugin cache, and aligns nameless Grok alias fallback", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		home := filepath.Join(base, "home")
		dotfilesAgents := filepath.Join(base, "dotfiles", "agents-skills")
		dotfilesCursorPlugins := filepath.Join(base, "dotfiles", "cursor-cache")
		writeSkill(t, filepath.Join(dotfilesAgents, "real-target", "SKILL.md"), "---\ndescription: nameless\n---\n")
		writeSkill(t, filepath.Join(dotfilesCursorPlugins, "p", "skills", "plug", "SKILL.md"), "---\nname: plug\ndescription: plugin\n---\n")
		if err := os.MkdirAll(filepath.Join(home, ".agents"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".cursor", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".grok", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		mustLink := func(target, link string) {
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}
		mustLink(dotfilesAgents, filepath.Join(home, ".agents", "skills"))
		mustLink(dotfilesCursorPlugins, filepath.Join(home, ".cursor", "plugins"))
		mustLink(filepath.Join(dotfilesCursorPlugins, "p", "skills", "plug"), filepath.Join(home, ".cursor", "skills", "plug-escape"))
		mustLink(filepath.Join(dotfilesAgents, "real-target"), filepath.Join(home, ".grok", "skills", "alias-name"))

		cursorGot := DiscoverSkills(CursorProvider(), ws, home)
		if len(cursorGot) != 1 || cursorGot[0].Name != "real-target" {
			t.Fatalf("cursor skills = %v, want [real-target] (symlinked plugin cache must be excluded)", cursorGot)
		}
		grokGot := DiscoverSkills(GrokProvider(), ws, home)
		if len(grokGot) != 1 || grokGot[0].Name != "real-target" {
			t.Fatalf("grok skills = %v, want [real-target] (nameless fallback uses resolved dir)", grokGot)
		}
	})
}

func writeSkill(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
