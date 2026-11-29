package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/charliek/craze"
)

func runCLIWithStreams(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := NewRootCmd()
	var outBuf, errBuf bytes.Buffer
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	ranCmd, err := cmd.ExecuteC()
	if err == nil {
		return outBuf.String(), errBuf.String(), 0
	}
	code = report(&outBuf, &errBuf, ranCmd, args, err)
	return outBuf.String(), errBuf.String(), code
}

func TestSkillInstallUserDefaultIdempotentAndUpdate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 1. Fresh user install via CLI (--json).
	stdout, stderr, code := runCLIWithStreams(t, "skill", "install", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("fresh install code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var res skillInstallResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("json decode %q: %v", stdout, err)
	}
	if res.Skill != "craze" || res.Scope != "user" || res.Status != "installed" {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantDir := filepath.Join(home, ".agents", "skills", "craze")
	wantLink := filepath.Join(home, ".claude", "skills", "craze")
	if res.Dir != wantDir || res.Link != wantLink {
		t.Fatalf("dir=%q link=%q, want %q / %q", res.Dir, res.Link, wantDir, wantLink)
	}
	if res.Target != filepath.Join("..", "..", ".agents", "skills", "craze") {
		t.Fatalf("target=%q, want relative ../../.agents/skills/craze", res.Target)
	}
	if !sameResolvedDir(wantLink, wantDir) {
		t.Fatalf("link %s does not resolve to %s", wantLink, wantDir)
	}
	for _, rel := range []string{"SKILL.md", filepath.Join("references", "commands.md"), skillManagedMarker} {
		if _, err := os.Stat(filepath.Join(wantDir, rel)); err != nil {
			t.Fatalf("missing installed file %s: %v", rel, err)
		}
	}

	// 2. Idempotent re-run reports unchanged.
	stdout2, stderr2, code2 := runCLIWithStreams(t, "skill", "install", "--json")
	if code2 != 0 || stderr2 != "" {
		t.Fatalf("re-run code=%d stderr=%q", code2, stderr2)
	}
	var res2 skillInstallResult
	if err := json.Unmarshal([]byte(stdout2), &res2); err != nil {
		t.Fatalf("json decode: %v", err)
	}
	if res2.Status != "unchanged" || res2.Target != res.Target {
		t.Fatalf("re-run result = %+v, want status=unchanged", res2)
	}

	// 3. Simulated upgrade with updated embedded payload reports updated.
	updatedFS := fstest.MapFS{
		"skills/craze/SKILL.md":               {Data: []byte("---\nname: craze\n---\nupdated body\n")},
		"skills/craze/references/commands.md": {Data: []byte("updated commands\n")},
	}
	res3, err := installSkill(skillInstallOpts{
		Home:    home,
		FS:      updatedFS,
		Version: "0.6.2",
	})
	if err != nil {
		t.Fatalf("upgrade install: %v", err)
	}
	if res3.Status != "updated" {
		t.Fatalf("upgrade status = %q, want updated", res3.Status)
	}
	gotBody, err := os.ReadFile(filepath.Join(wantDir, "SKILL.md"))
	if err != nil || !strings.Contains(string(gotBody), "updated body") {
		t.Fatalf("upgraded SKILL.md = %q, err=%v", string(gotBody), err)
	}
}

func TestSkillInstallNoClaudeAndProjectScopes(t *testing.T) {
	t.Run("--no-claude skips ~/.claude/skills/craze", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		stdout, stderr, code := runCLIWithStreams(t, "skill", "install", "--no-claude", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		var res skillInstallResult
		if err := json.Unmarshal([]byte(stdout), &res); err != nil {
			t.Fatal(err)
		}
		if res.Link != "" || res.Target != "" {
			t.Fatalf("expected no link in JSON, got %+v", res)
		}
		if _, err := os.Lstat(filepath.Join(home, ".claude", "skills", "craze")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected no claude symlink, lstat err=%v", err)
		}
	})

	t.Run("--project writes ./.agents/skills/craze only by default (Q3) and supports --claude", func(t *testing.T) {
		proj := t.TempDir()
		res, err := installSkill(skillInstallOpts{
			Cwd:     proj,
			FS:      craze.CrazeSkillFS,
			Project: true,
		})
		if err != nil {
			t.Fatalf("project install: %v", err)
		}
		if res.Scope != "project" || res.Link != "" {
			t.Fatalf("project default should omit link: %+v", res)
		}
		if _, err := os.Lstat(filepath.Join(proj, ".claude", "skills", "craze")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("project default must not create .claude/skills/craze, err=%v", err)
		}

		res2, err := installSkill(skillInstallOpts{
			Cwd:     proj,
			FS:      craze.CrazeSkillFS,
			Project: true,
			Claude:  true,
		})
		if err != nil {
			t.Fatalf("project --claude install: %v", err)
		}
		if res2.Link != filepath.Join(proj, ".claude", "skills", "craze") || !sameResolvedDir(res2.Link, res2.Dir) {
			t.Fatalf("project --claude link invalid: %+v", res2)
		}
	})
}

func TestSkillInstallSafetyGuards(t *testing.T) {
	t.Run("refuses unmanaged ~/.claude/skills/craze dir without --force (Q1) and replaces with --force", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		existing := filepath.Join(home, ".claude", "skills", "craze")
		if err := os.MkdirAll(existing, 0o755); err != nil {
			t.Fatal(err)
		}
		localNote := filepath.Join(existing, "local.md")
		if err := os.WriteFile(localNote, []byte("hand-edited"), 0o644); err != nil {
			t.Fatal(err)
		}

		stdout, stderr, code := runCLIWithStreams(t, "skill", "install", "--json")
		if code != 1 {
			t.Fatalf("code=%d, want 1; stdout=%q stderr=%q", code, stdout, stderr)
		}
		if !strings.Contains(stderr, "--force") {
			t.Fatalf("stderr should suggest --force: %q", stderr)
		}
		var fb failureBody
		if err := json.Unmarshal([]byte(stdout), &fb); err != nil || fb.Error.Kind == "" {
			t.Fatalf("expected JSON failureBody on exit 1, got %q (%v)", stdout, err)
		}
		// Unmanaged directory must still be untouched, and canonical dir must not have been written.
		if _, err := os.Stat(localNote); err != nil {
			t.Fatalf("unmanaged file was touched: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(home, ".agents", "skills", "craze")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("pre-flight failure must not create canonDir, err=%v", err)
		}

		// With --force, replaces directory with symlink cleanly (no EISDIR).
		stdout2, stderr2, code2 := runCLIWithStreams(t, "skill", "install", "--force", "--json")
		if code2 != 0 || stderr2 != "" {
			t.Fatalf("--force code=%d stderr=%q stdout=%q", code2, stderr2, stdout2)
		}
		li, err := os.Lstat(existing)
		if err != nil || li.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected symlink after --force, lstat=%v err=%v", li, err)
		}
		if !sameResolvedDir(existing, filepath.Join(home, ".agents", "skills", "craze")) {
			t.Fatalf("forced symlink does not resolve to canonical dir")
		}
	})

	t.Run("refuses unmanaged extra file in ~/.agents/skills/craze without --force", func(t *testing.T) {
		home := t.TempDir()
		canon := filepath.Join(home, ".agents", "skills", "craze")
		if err := os.MkdirAll(canon, 0o755); err != nil {
			t.Fatal(err)
		}
		extra := filepath.Join(canon, "my-notes.md")
		if err := os.WriteFile(extra, []byte("keep me"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS})
		if err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("expected unmanaged canonDir refusal, got %v", err)
		}
		if _, err := os.Stat(extra); err != nil {
			t.Fatalf("extra file removed without --force: %v", err)
		}
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Force: true}); err != nil {
			t.Fatalf("forced replace failed: %v", err)
		}
		if _, err := os.Stat(extra); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("extra file should be gone after --force, err=%v", err)
		}
	})

	t.Run("refuses foreign and dangling symlinks without --force", func(t *testing.T) {
		home := t.TempDir()
		other := filepath.Join(home, "other")
		if err := os.MkdirAll(other, 0o755); err != nil {
			t.Fatal(err)
		}
		claudeSkills := filepath.Join(home, ".claude", "skills")
		if err := os.MkdirAll(claudeSkills, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(claudeSkills, "craze")
		if err := os.Symlink(other, link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS}); err == nil {
			t.Fatal("expected foreign symlink refusal")
		}
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Force: true}); err != nil {
			t.Fatalf("forced foreign symlink replace failed: %v", err)
		}
		if !sameResolvedDir(link, filepath.Join(home, ".agents", "skills", "craze")) {
			t.Fatal("symlink not updated to canonical dir")
		}
	})

	t.Run("dotfiles-symlinked ~/.claude gets a valid non-dangling relative symlink", func(t *testing.T) {
		home := t.TempDir()
		dotfilesClaude := filepath.Join(home, "dotfiles", "deep", "claude")
		if err := os.MkdirAll(dotfilesClaude, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dotfilesClaude, filepath.Join(home, ".claude")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		res, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS})
		if err != nil {
			t.Fatalf("dotfiles install failed: %v", err)
		}
		if !sameResolvedDir(res.Link, res.Dir) {
			t.Fatalf("symlink %s (-> %q) does not resolve to %s", res.Link, res.Target, res.Dir)
		}
		// Re-run must be idempotent and report unchanged.
		res2, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS})
		if err != nil || res2.Status != "unchanged" {
			t.Fatalf("dotfiles re-run = %+v, err=%v", res2, err)
		}
	})

	t.Run("parent-aliased ~/.claude/skills -> ~/.agents/skills refuses even under --force", func(t *testing.T) {
		home := t.TempDir()
		agentsSkills := filepath.Join(home, ".agents", "skills")
		if err := os.MkdirAll(agentsSkills, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(agentsSkills, filepath.Join(home, ".claude", "skills")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		for _, force := range []bool{false, true} {
			_, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Force: force})
			if err == nil || !strings.Contains(err.Error(), "--no-claude") {
				t.Fatalf("force=%v: expected parent-alias refusal suggesting --no-claude, got %v", force, err)
			}
		}
		// With --no-claude it succeeds cleanly.
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, NoClaude: true}); err != nil {
			t.Fatalf("aliased parent with --no-claude failed: %v", err)
		}
	})

	t.Run("--project rejects symlinked .agents parent pointing outside project", func(t *testing.T) {
		base := t.TempDir()
		proj := filepath.Join(base, "proj")
		outside := filepath.Join(base, "outside-agents")
		if err := os.MkdirAll(proj, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(proj, ".agents")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		_, err := installSkill(skillInstallOpts{Cwd: proj, FS: craze.CrazeSkillFS, Project: true, Force: true})
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected project symlink parent refusal, got %v", err)
		}
		if _, err := os.Lstat(filepath.Join(outside, "skills", "craze")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("wrote outside project: err=%v", err)
		}
	})

	t.Run("Step 4 failure rolls back canonDir cleanly on both fresh install and upgrade", func(t *testing.T) {
		home := t.TempDir()
		boom := errors.New("injected link failure")

		// Fresh install failure leaves no canonDir behind.
		_, err := installSkill(skillInstallOpts{
			Home:               home,
			FS:                 craze.CrazeSkillFS,
			testHookBeforeLink: func() error { return boom },
		})
		if !errors.Is(err, boom) {
			t.Fatalf("expected boom, got %v", err)
		}
		canon := filepath.Join(home, ".agents", "skills", "craze")
		if _, err := os.Lstat(canon); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fresh rollback left canonDir behind: err=%v", err)
		}

		// Upgrade failure restores previous canonDir contents.
		v1FS := fstest.MapFS{"skills/craze/SKILL.md": {Data: []byte("v1-content")}}
		if _, err := installSkill(skillInstallOpts{Home: home, FS: v1FS, Version: "0.6.0"}); err != nil {
			t.Fatalf("v1 install: %v", err)
		}
		v2FS := fstest.MapFS{"skills/craze/SKILL.md": {Data: []byte("v2-content")}}
		_, err = installSkill(skillInstallOpts{
			Home:               home,
			FS:                 v2FS,
			Version:            "0.6.1",
			testHookBeforeLink: func() error { return boom },
		})
		if !errors.Is(err, boom) {
			t.Fatalf("expected boom on upgrade, got %v", err)
		}
		got, rerr := os.ReadFile(filepath.Join(canon, "SKILL.md"))
		if rerr != nil || string(got) != "v1-content" {
			t.Fatalf("upgrade rollback SKILL.md = %q (err=%v), want v1-content", string(got), rerr)
		}
	})

	t.Run("refuses unmarked hand-edited SKILL.md in canonDir without --force", func(t *testing.T) {
		home := t.TempDir()
		canon := filepath.Join(home, ".agents", "skills", "craze")
		if err := os.MkdirAll(canon, 0o755); err != nil {
			t.Fatal(err)
		}
		custom := "---\nname: craze\ndescription: hand-edited\n---\ncustom body\n"
		if err := os.WriteFile(filepath.Join(canon, "SKILL.md"), []byte(custom), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS}); err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("expected refusal for unmarked canonDir, got %v", err)
		}
		got, err := os.ReadFile(filepath.Join(canon, "SKILL.md"))
		if err != nil || string(got) != custom {
			t.Fatalf("refused install clobbered unmarked SKILL.md: %q (err=%v)", string(got), err)
		}

		res, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Force: true})
		if err != nil {
			t.Fatalf("--force over unmarked canonDir: %v", err)
		}
		if res.Status != "updated" {
			t.Fatalf("status = %q, want updated", res.Status)
		}
		if _, err := os.Stat(filepath.Join(canon, skillManagedMarker)); err != nil {
			t.Fatalf("expected %s after --force: %v", skillManagedMarker, err)
		}
	})

	t.Run("refuses nested destination overlap when claude skills aliases canonDir", func(t *testing.T) {
		home := t.TempDir()
		canon := filepath.Join(home, ".agents", "skills", "craze")
		if err := os.MkdirAll(canon, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(canon, "SKILL.md"), []byte("keep-me"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(canon, filepath.Join(home, ".claude", "skills")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		_, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Force: true})
		if err == nil || !strings.Contains(err.Error(), "overlap") {
			t.Fatalf("expected overlap refusal, got %v", err)
		}
		got, rerr := os.ReadFile(filepath.Join(canon, "SKILL.md"))
		if rerr != nil || string(got) != "keep-me" {
			t.Fatalf("overlap refusal modified canonDir: %q (err=%v)", string(got), rerr)
		}
	})

	t.Run("emits note when Craze Claude Code plugin is enabled (Q1), including symlinked settings.json", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		dotfiles := t.TempDir()
		settingsTarget := filepath.Join(dotfiles, "settings.json")
		settings := `{"enabledPlugins":{"craze@craze":true}}`
		if err := os.WriteFile(settingsTarget, []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(settingsTarget, filepath.Join(home, ".claude", "settings.json")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		stdout, stderr, code := runCLIWithStreams(t, "skill", "install")
		if code != 0 {
			t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
		if !strings.Contains(stderr, "--no-claude") {
			t.Fatalf("expected stderr plugin overlap note, got %q", stderr)
		}
		stdoutJ, _, codeJ := runCLIWithStreams(t, "skill", "install", "--json")
		if codeJ != 0 {
			t.Fatalf("json re-run code=%d", codeJ)
		}
		var res skillInstallResult
		if err := json.Unmarshal([]byte(stdoutJ), &res); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.Note, "--no-claude") {
			t.Fatalf("expected JSON note mentioning --no-claude, got %+v", res)
		}
	})

	t.Run("recovers dangling managed symlink without --force, --force replaces oversized unmanaged SKILL.md, and leaves no temp leftovers", func(t *testing.T) {
		home := t.TempDir()
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Version: "0.6.1"}); err != nil {
			t.Fatalf("initial install: %v", err)
		}
		canon := filepath.Join(home, ".agents", "skills", "craze")
		if err := os.RemoveAll(canon); err != nil {
			t.Fatal(err)
		}
		// Plain re-run recovers the dangling managed link without --force.
		res, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Version: "0.6.1"})
		if err != nil {
			t.Fatalf("dangling managed link recovery failed: %v", err)
		}
		if res.Status != "updated" {
			t.Fatalf("status = %q, want updated", res.Status)
		}

		// Oversized (>4 MiB) unmanaged SKILL.md is refused without --force and replaced with --force.
		if err := os.Remove(filepath.Join(canon, skillManagedMarker)); err != nil {
			t.Fatal(err)
		}
		big := make([]byte, (4<<20)+1024)
		if err := os.WriteFile(filepath.Join(canon, "SKILL.md"), big, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS}); err == nil {
			t.Fatal("expected oversized unmanaged SKILL.md to fail without --force")
		}
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS, Force: true, Version: "0.6.1"}); err != nil {
			t.Fatalf("--force over oversized unmanaged dir: %v", err)
		}

		// No temporary staging or backup leftovers under ~/.agents or ~/.claude.
		for _, parent := range []string{filepath.Join(home, ".agents"), filepath.Join(home, ".claude")} {
			entries, rerr := os.ReadDir(parent)
			if rerr != nil {
				t.Fatal(rerr)
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".craze-") {
					t.Fatalf("leftover temp entry %s under %s", e.Name(), parent)
				}
			}
		}
	})

	t.Run("refuses unmarked dir with empty subdir and non-canonical dangling link without --force", func(t *testing.T) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".agents", "skills", "craze", "local-notes"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := installSkill(skillInstallOpts{Home: home, FS: craze.CrazeSkillFS}); err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("expected refusal for unmarked dir with empty subdir, got %v", err)
		}

		home2 := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home2, ".claude", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../../.agents/skills/missing/../craze", filepath.Join(home2, ".claude", "skills", "craze")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if _, err := installSkill(skillInstallOpts{Home: home2, FS: craze.CrazeSkillFS}); err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("expected refusal for non-canonical dangling link, got %v", err)
		}
	})
}

func TestSkillCLIUsageAndArgsContract(t *testing.T) {
	t.Run("bare craze skill prints help and exits 0", func(t *testing.T) {
		stdout, stderr, code := runCLIWithStreams(t, "skill")
		if code != 0 || stderr != "" || !strings.Contains(stdout, "install") {
			t.Fatalf("bare skill code=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
	})

	t.Run("unknown subcommand exits 2 and never echoes secret token", func(t *testing.T) {
		secret := "sk-secret-subcmd-token"
		_, stderr, code := runCLIWithStreams(t, "skill", secret)
		if code != 2 || strings.Contains(stderr, secret) {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
	})

	t.Run("surplus arg and malformed flag exit 2 without echoing token", func(t *testing.T) {
		secret := "sk-secret-operand"
		_, stderr, code := runCLIWithStreams(t, "skill", "install", secret)
		if code != 2 || strings.Contains(stderr, secret) || !strings.Contains(stderr, "--help") {
			t.Fatalf("surplus arg code=%d stderr=%q", code, stderr)
		}
		_, stderr2, code2 := runCLIWithStreams(t, "skill", "install", "--"+secret)
		if code2 != 2 || strings.Contains(stderr2, secret) {
			t.Fatalf("bad flag code=%d stderr=%q", code2, stderr2)
		}
	})

	t.Run("--claude and --no-claude together exit 2 with JSON error", func(t *testing.T) {
		stdout, stderr, code := runCLIWithStreams(t, "skill", "install", "--claude", "--no-claude", "--json")
		if code != 2 || !strings.Contains(stderr, "cannot be combined") {
			t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
		var fb failureBody
		if err := json.Unmarshal([]byte(stdout), &fb); err != nil || fb.Error.Message == "" {
			t.Fatalf("expected JSON error body, got %q (%v)", stdout, err)
		}
	})
}
