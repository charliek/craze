package agent

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestDiscoverSkillsSkipsNonRegular(t *testing.T) {
	cwd := t.TempDir()
	path := filepath.Join(cwd, ".grok", "skills", "fifo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	got := DiscoverSkills(GrokProvider(), cwd, "")
	for _, sk := range got {
		if sk.Name == "fifo" {
			t.Fatal("fifo SKILL.md must be skipped")
		}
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

// TestUserInvocableExcludes covers both field spellings (user-invocable and
// grok's user_invocable), both falsy values (false, no), a quoted value, and a
// case-insensitive key.
func TestUserInvocableExcludes(t *testing.T) {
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
			writeSkill(t, filepath.Join(cwd, ".grok", "skills", "hidden", "SKILL.md"), body)
			if got := DiscoverSkills(GrokProvider(), cwd, ""); len(got) != 0 {
				t.Fatalf("grok: hidden skill must be excluded: %v", got)
			}
		})
	}
}

// TestNestedUserInvocableIsNotTheDocumentsOwn: a frontmatter may nest keys
// under `metadata:`, and the agents read only the top-level user-invocable. A
// nested one belongs to the block, so the skill stays visible — the parser must
// not flatten the indentation away and hide a skill the agent shows.
func TestNestedUserInvocableIsNotTheDocumentsOwn(t *testing.T) {
	cwd := t.TempDir()
	body := "---\nname: nested\ndescription: still visible\nmetadata:\n  user-invocable: false\n---\n"
	writeSkill(t, filepath.Join(cwd, ".grok", "skills", "nested", "SKILL.md"), body)
	got := DiscoverSkills(GrokProvider(), cwd, "")
	if len(got) != 1 || got[0].Name != "nested" {
		t.Fatalf("a nested user-invocable must not hide the skill: %v", got)
	}
}

// TestDirNameWhitespaceIsNotTrimmedAway: the token check runs on the directory
// basename, the name of a skill whose frontmatter gives none, as it is. A
// trailing space would survive a trim as a perfectly good name, and a
// non-breaking space is whitespace the old ContainsAny never saw.
func TestDirNameWhitespaceIsNotTrimmedAway(t *testing.T) {
	for _, dir := range []string{"trailing ", "non\u00a0breaking"} {
		t.Run(dir, func(t *testing.T) {
			cwd := t.TempDir()
			writeSkill(t, filepath.Join(cwd, ".grok", "skills", dir, "SKILL.md"), "---\ndescription: nameless\n---\n")
			if got := DiscoverSkills(GrokProvider(), cwd, ""); len(got) != 0 {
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
	writeSkill(t, filepath.Join(cwd, ".grok", "skills", "nodesc", "SKILL.md"), `---
name: nodesc
---

this body line must not leak into the description
`)
	got := DiscoverSkills(GrokProvider(), cwd, "")
	if len(got) != 1 || got[0].Description != "" {
		t.Fatalf("frontmatter without description must be empty: %v", got)
	}
}

// TestNoFrontmatterFirstBodyLineLiteral: a SKILL.md with no frontmatter block
// at all takes its description from the first non-empty body line, verbatim
// — a "# Heading" keeps its "#" rather than being read as markdown.
func TestNoFrontmatterFirstBodyLineLiteral(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".grok", "skills", "nofm", "SKILL.md"),
		"\n\n# Heading kept literally\n\nmore body\n")
	got := DiscoverSkills(GrokProvider(), cwd, "")
	if len(got) != 1 || got[0].Description != "# Heading kept literally" {
		t.Fatalf("no-frontmatter description must be the literal first body line: %v", got)
	}
}

// TestDirNameWithSpaceDroppedAsTheFallbackName: a skill whose frontmatter
// gives no name is named by its directory, and a directory name containing
// whitespace fails the single-token check, so the skill is dropped rather than
// offered malformed.
func TestDirNameWithSpaceDroppedAsTheFallbackName(t *testing.T) {
	cwd := t.TempDir()
	writeSkill(t, filepath.Join(cwd, ".grok", "skills", "dir alpha", "SKILL.md"), `---
description: has a space in its directory name
---
`)
	got := DiscoverSkills(GrokProvider(), cwd, "")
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
	t.Run("follows top-level user skill symlinks and skips workspace, nested, file and loop links", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		home := filepath.Join(base, "home")
		writeSkill(t, filepath.Join(base, "ext", "real-skill", "SKILL.md"), "---\nname: fm-real\ndescription: real\n---\n")
		writeSkill(t, filepath.Join(base, "ext", "ws-secret", "SKILL.md"), "---\nname: ws-secret\ndescription: secret\n---\n")
		writeSkill(t, filepath.Join(base, "ext", "nested-target", "SKILL.md"), "---\nname: nested-target\ndescription: nested\n---\n")
		if err := os.MkdirAll(filepath.Join(ws, ".grok", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".grok", "skills", "topic"), 0o755); err != nil {
			t.Fatal(err)
		}
		mustLink := func(target, link string) {
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink: %v", err)
			}
		}
		// User-scope top-level symlink under an alias: grok names it by its
		// frontmatter ("fm-real").
		mustLink(filepath.Join(base, "ext", "real-skill"), filepath.Join(home, ".grok", "skills", "grok-alias"))
		// Workspace symlink must NOT be followed.
		mustLink(filepath.Join(base, "ext", "ws-secret"), filepath.Join(ws, ".grok", "skills", "ws-secret"))
		// Nested symlink under user root must NOT be followed.
		mustLink(filepath.Join(base, "ext", "nested-target"), filepath.Join(home, ".grok", "skills", "topic", "nested-target"))
		// Self-loop must not hang or fail.
		loop := filepath.Join(home, ".grok", "skills", "loop")
		mustLink(loop, loop)

		grokGot := DiscoverSkills(GrokProvider(), ws, home)
		if len(grokGot) != 1 || grokGot[0].Name != "fm-real" {
			t.Fatalf("grok skills = %v, want [fm-real]", grokGot)
		}

		// When workspace == home, user-scope symlinks are still followed.
		sameGot := DiscoverSkills(GrokProvider(), home, home)
		if len(sameGot) != 1 || sameGot[0].Name != "fm-real" {
			t.Fatalf("workspace==home grok skills = %v, want [fm-real]", sameGot)
		}
	})

	t.Run("dedupes a symlinked skill across .grok/skills and .agents/skills without shadowing valid names", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		home := filepath.Join(base, "home")
		// Workspace owns "foo"; home .grok/skills/foo aliases .agents/skills/bar.
		// Discarding the colliding alias must NOT suppress the valid "bar" skill.
		writeSkill(t, filepath.Join(ws, ".grok", "skills", "foo", "SKILL.md"), "---\nname: foo\ndescription: ws foo\n---\n")
		writeSkill(t, filepath.Join(home, ".agents", "skills", "bar", "SKILL.md"), "---\ndescription: home bar\n---\n")
		if err := os.MkdirAll(filepath.Join(home, ".grok", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(home, ".agents", "skills", "bar"), filepath.Join(home, ".grok", "skills", "foo")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		got := DiscoverSkills(GrokProvider(), ws, home)
		if len(got) != 2 || got[0].Name != "foo" || got[1].Name != "bar" {
			t.Fatalf("grok skills = %v, want [foo bar]", got)
		}
	})

	t.Run("follows a symlinked user root and aligns the nameless alias fallback", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		home := filepath.Join(base, "home")
		dotfilesAgents := filepath.Join(base, "dotfiles", "agents-skills")
		writeSkill(t, filepath.Join(dotfilesAgents, "real-target", "SKILL.md"), "---\ndescription: nameless\n---\n")
		if err := os.MkdirAll(filepath.Join(home, ".agents"), 0o755); err != nil {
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
		mustLink(filepath.Join(dotfilesAgents, "real-target"), filepath.Join(home, ".grok", "skills", "alias-name"))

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

// TestGrokSkillsTurnedOff: the walk for grok leaves out what grok's own config
// turns off, by name and by path, and reads nothing of it for anyone else.
func TestGrokSkillsTurnedOff(t *testing.T) {
	base := physical(t, t.TempDir())
	home := writeTree(t, filepath.Join(base, "home"), map[string]string{
		".agents/skills/off/SKILL.md":       skillDoc("off", "the user's"),
		".agents/skills/Off-Case/SKILL.md":  skillDoc("Off-Case", "off under the name grok gives it"),
		".agents/skills/kept/SKILL.md":      skillDoc("kept", "stays"),
		".agents/skills/vendored/SKILL.md":  skillDoc("vendored", "under an ignored path"),
		".agents/skills/vendored2/SKILL.md": skillDoc("vendored2", "beside one"),
		".agents/skills/both/SKILL.md":      skillDoc("both", "the user's"),
	})
	ws := writeTree(t, filepath.Join(base, "ws"), map[string]string{
		".agents/skills/off/SKILL.md": skillDoc("off", "the project's"),
		".grok/skills/mine/SKILL.md":  skillDoc("mine", "an ignored directory's"),
		".grok/skills/both/SKILL.md":  skillDoc("both", "an ignored copy, which hides nothing"),
		".agents/skills/rel/SKILL.md": skillDoc("rel", "ignored by a relative path"),
	})
	t.Setenv("GROK_HOME", "")
	names := func() []string {
		var out []string
		for _, s := range DiscoverSkills(GrokProvider(), ws, home) {
			out = append(out, s.Name)
		}
		return out
	}
	all := []string{"mine", "off", "Off-Case", "kept", "vendored", "vendored2", "both", "rel"}
	wantStates(t, "the walk with no config", names(), all...)

	config := "[skills]\ndisabled = [\"off\", \"off-case\"]\nignore = [\"~/.agents/skills/vendored\", \"" + filepath.Join(ws, ".grok") + "\", \".agents/skills/rel\"]\n"
	writeTree(t, home, map[string]string{".grok/config.toml": config})
	wantStates(t, "the walk", names(), "kept", "vendored2", "both")

	writeTree(t, home, map[string]string{".grok/config.toml": "not [ toml"})
	wantStates(t, "the walk over a broken config", names(), all...)

	moved := writeTree(t, filepath.Join(base, "moved"), map[string]string{"config.toml": config})
	t.Setenv("GROK_HOME", moved)
	wantStates(t, "the walk with GROK_HOME", names(), "kept", "vendored2", "both")

	// No home at all: GROK_HOME still says where grok's config is, and a ~ in
	// it stands for nothing.
	home = ""
	wantStates(t, "the walk with GROK_HOME and no home", names())
}
