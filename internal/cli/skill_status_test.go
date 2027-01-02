package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const oldSkillMarker = "managed by craze skill install (0.0.1)\n"

// The vector in the shared convention, so every CLI computes the same one.
const (
	vectorSkill       = "hello\n"
	vectorReference   = "world\n"
	vectorFingerprint = "fbd45a481ea0fd73ae4a10f6ad7ecec299c21f96c1cd2a0f27bdb5cf9bfaa297"
)

func vectorSkillOpts(home string) skillInstallOpts {
	return skillInstallOpts{
		Home: home, SkillRoot: "skills/craze", SkillName: "craze", Version: "9.9.9",
		FS: fstest.MapFS{
			"skills/craze/SKILL.md":        {Data: []byte(vectorSkill)},
			"skills/craze/references/a.md": {Data: []byte(vectorReference)},
		},
	}
}

func mustNot(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeTestFile(t *testing.T, path, text string) {
	t.Helper()
	mustNot(t, os.MkdirAll(filepath.Dir(path), 0o755))
	mustNot(t, os.WriteFile(path, []byte(text), 0o644))
}

// skillJSON runs `craze skill <args> --json` and returns the result and its one skill.
func skillJSON(t *testing.T, args ...string) (res, entry map[string]any) {
	t.Helper()
	stdout, stderr, code := runCLIWithStreams(t, append(append([]string{"skill"}, args...), "--json")...)
	if code != 0 || stderr != "" {
		t.Fatalf("skill %v: code=%d stderr=%q stdout=%q", args, code, stderr, stdout)
	}
	mustNot(t, json.Unmarshal([]byte(stdout), &res))
	skills, _ := res["skills"].([]any)
	if res["cli"] != "craze" || len(skills) != 1 {
		t.Fatalf("skill %v = %s", args, stdout)
	}
	entry, _ = skills[0].(map[string]any)
	if entry["skill"] != "craze" {
		t.Fatalf("skill %v = %s", args, stdout)
	}
	return res, entry
}

func wantCommand(t *testing.T, got any, want ...string) {
	t.Helper()
	var words []string
	list, _ := got.([]any)
	for _, w := range list {
		words = append(words, w.(string))
	}
	if !slices.Equal(words, want) {
		t.Fatalf("command = %q, want %q", words, want)
	}
}

// onlySkillsIn fails when anything but skills is left in .agents or .claude.
func onlySkillsIn(t *testing.T, base string) {
	t.Helper()
	for _, root := range []string{".agents", ".claude"} {
		entries, _ := os.ReadDir(filepath.Join(base, root))
		for _, e := range entries {
			if e.Name() != "skills" {
				t.Fatalf("left behind: %s/%s", root, e.Name())
			}
		}
	}
}

func TestSkillFingerprintVector(t *testing.T) {
	opts := vectorSkillOpts(t.TempDir())
	res, err := installSkill(opts)
	mustNot(t, err)
	mark, err := os.ReadFile(filepath.Join(res.Dir, skillManagedMarker))
	mustNot(t, err)
	want := "managed by craze skill install (9.9.9)\nfiles sha256 (" + vectorFingerprint + ")\n"
	if string(mark) != want {
		t.Fatalf("marker = %q, want %q", mark, want)
	}
	writeTestFile(t, filepath.Join(res.Dir, "references", ".DS_Store"), "")
	got, _, err := readSkillTree(res.Dir)
	if err != nil || got != vectorFingerprint {
		t.Fatalf("fingerprint = %q, %v", got, err)
	}
	mustNot(t, os.Symlink("SKILL.md", filepath.Join(res.Dir, "link")))
	if got, _, err = readSkillTree(res.Dir); err != nil || got != "" {
		t.Fatalf("fingerprint with a link = %q, %v", got, err)
	}
}

// A copy whose files are current but whose marker is an older version's gets
// the new marker, so `skill status` can answer for it from then on.
func TestSkillInstallRefreshesAnOlderMarker(t *testing.T) {
	opts := vectorSkillOpts(t.TempDir())
	res, err := installSkill(opts)
	mustNot(t, err)
	mark := filepath.Join(res.Dir, skillManagedMarker)
	writeTestFile(t, mark, oldSkillMarker)
	for _, want := range []string{"updated", "unchanged"} {
		res, err = installSkill(opts)
		if err != nil || res.Status != want {
			t.Fatalf("install = %+v, %v, want %s", res, err, want)
		}
	}
	text, err := os.ReadFile(mark)
	if err != nil || !strings.Contains(string(text), vectorFingerprint) {
		t.Fatalf("marker = %q, %v", text, err)
	}
}

func TestSkillStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	states := func(edited any, outdated bool) map[string]any {
		t.Helper()
		_, entry := skillJSON(t, "status")
		got, known := entry["edited"]
		if entry["state"] != "managed" || !known || got != edited || entry["outdated"] != outdated {
			t.Fatalf("status = %v, want edited=%v outdated=%v", entry, edited, outdated)
		}
		return entry
	}

	res, entry := skillJSON(t, "status")
	if _, known := entry["edited"]; entry["state"] != "missing" || known || res["scope"] != "user" {
		t.Fatalf("status of nothing = %v", res)
	}
	wantCommand(t, res["update"], "craze", "skill", "install")
	wantCommand(t, res["remove"], "craze", "skill", "uninstall")
	if _, err := os.Lstat(filepath.Join(home, ".agents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status wrote something: %v", err)
	}

	if _, stderr, code := runCLIWithStreams(t, "skill", "install"); code != 0 {
		t.Fatalf("install: %s", stderr)
	}
	dir := filepath.Join(home, ".agents", "skills", "craze")
	link := filepath.Join(home, ".claude", "skills", "craze")
	entry = states(false, false)
	if entry["dir"] != dir || entry["link"] != link || entry["installed_version"] != res["version"] {
		t.Fatalf("status = %v", entry)
	}

	file, mark := filepath.Join(dir, "SKILL.md"), filepath.Join(dir, skillManagedMarker)
	original, err := os.ReadFile(file)
	mustNot(t, err)
	writeTestFile(t, file, "mine")
	states(true, false)
	stdout, _, code := runCLIWithStreams(t, "skill", "status")
	if code != 0 || !strings.Contains(stdout, ", edited\n") {
		t.Fatalf("status text = %q, code %d", stdout, code)
	}
	mustNot(t, os.Remove(file))
	states(true, false)
	writeTestFile(t, file, string(original))
	extra := filepath.Join(dir, "mine")
	writeTestFile(t, extra, "")
	states(true, false)
	mustNot(t, os.Remove(extra))
	states(false, false)

	// A marker from before the fingerprint.
	writeTestFile(t, mark, oldSkillMarker)
	if entry = states(false, false); entry["installed_version"] != "0.0.1" {
		t.Fatalf("status = %v", entry)
	}
	writeTestFile(t, file, "another version's, or an edit")
	states(nil, true)

	// Another version's files, as it wrote them.
	mustNot(t, os.RemoveAll(dir))
	writeTestFile(t, file, vectorSkill)
	writeTestFile(t, filepath.Join(dir, "references", "a.md"), vectorReference)
	writeTestFile(t, mark, oldSkillMarker+"files sha256 ("+vectorFingerprint+")\n")
	states(false, true)

	mustNot(t, os.Remove(link))
	res, entry = skillJSON(t, "status")
	if entry["link"] != nil {
		t.Fatalf("status = %v", entry)
	}
	wantCommand(t, res["update"], "craze", "skill", "install", "--no-claude")
	mustNot(t, os.Remove(mark))
	_, entry = skillJSON(t, "status")
	if _, known := entry["edited"]; entry["state"] != "unmanaged" || known {
		t.Fatalf("status = %v", entry)
	}
}

func TestSkillStatusAndUninstallStayInTheProject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	project := t.TempDir()
	t.Chdir(project)
	dir := filepath.Join(project, ".agents", "skills", "craze")
	install := func(flags ...string) {
		t.Helper()
		if _, stderr, code := runCLIWithStreams(t, append([]string{"skill", "install", "--project"}, flags...)...); code != 0 {
			t.Fatal(stderr)
		}
	}
	install("--claude")
	res, _ := skillJSON(t, "status", "--project")
	if res["scope"] != "project" {
		t.Fatalf("status = %v", res)
	}
	wantCommand(t, res["update"], "craze", "skill", "install", "--project", "--claude")
	wantCommand(t, res["remove"], "craze", "skill", "uninstall", "--project")
	_, gone := skillJSON(t, "uninstall", "--project")
	if gone["status"] != "removed" || gone["link"] == nil {
		t.Fatalf("uninstall = %v", gone)
	}

	// Without the link, install never looks at .claude. Neither may these fail
	// on it, nor follow it out of the project.
	mustNot(t, os.RemoveAll(filepath.Join(project, ".claude")))
	outside := t.TempDir()
	theirs := filepath.Join(outside, "skills", "craze")
	mustNot(t, os.MkdirAll(filepath.Dir(theirs), 0o755))
	mustNot(t, os.Symlink(dir, theirs))
	mustNot(t, os.Symlink(outside, filepath.Join(project, ".claude")))
	install()
	if _, entry := skillJSON(t, "status", "--project"); entry["state"] != "managed" || entry["link"] != nil {
		t.Fatalf("status = %v", entry)
	}
	skillJSON(t, "uninstall", "--project")
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("still there: %v", err)
	}
	if _, err := os.Lstat(theirs); err != nil {
		t.Fatalf("their link is gone: %v", err)
	}
}

func TestSkillUninstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".agents", "skills", "craze")
	link := filepath.Join(home, ".claude", "skills", "craze")
	install := func(flags ...string) {
		t.Helper()
		if _, stderr, code := runCLIWithStreams(t, append([]string{"skill", "install"}, flags...)...); code != 0 {
			t.Fatal(stderr)
		}
	}
	gone := func(status string, wantLink any, flags ...string) {
		t.Helper()
		_, entry := skillJSON(t, append([]string{"uninstall"}, flags...)...)
		if entry["status"] != status || entry["link"] != wantLink {
			t.Fatalf("uninstall = %v, want %s with link %v", entry, status, wantLink)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("still there: %v", err)
		}
		onlySkillsIn(t, home)
	}
	refuses := func(why string, flags ...string) {
		t.Helper()
		stdout, _, code := runCLIWithStreams(t, append([]string{"skill", "uninstall", "--json"}, flags...)...)
		var body failureBody
		mustNot(t, json.Unmarshal([]byte(stdout), &body))
		if code != 1 || !strings.Contains(body.Error.Message, why) {
			t.Fatalf("code=%d stdout=%s, want %q", code, stdout, why)
		}
		onlySkillsIn(t, home)
	}

	gone("absent", nil)
	if _, err := os.Lstat(filepath.Join(home, ".agents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uninstall wrote something: %v", err)
	}
	install()
	gone("removed", link)
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the link is still there: %v", err)
	}

	// A link to where the copy was is still craze's. One that leads elsewhere isn't.
	install()
	mustNot(t, os.RemoveAll(dir))
	gone("removed", link)
	install("--no-claude")
	mustNot(t, os.Symlink(home, link))
	gone("removed", nil)
	if to, err := os.Readlink(link); err != nil || to != home {
		t.Fatalf("their link = %q, %v", to, err)
	}
	mustNot(t, os.Remove(link))

	install()
	file := filepath.Join(dir, "SKILL.md")
	writeTestFile(t, file, "mine")
	refuses("was edited")
	if text, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(text) != "mine" {
		t.Fatalf("the edit = %q, %v", text, err)
	}
	writeTestFile(t, filepath.Join(dir, skillManagedMarker), oldSkillMarker)
	refuses("may have been edited")
	gone("removed", link, "--force")

	// With --force, a file that can't be read is no reason to keep the copy.
	install()
	mustNot(t, os.WriteFile(filepath.Join(dir, "locked"), nil, 0))
	refuses("")
	gone("removed", link, "--force")

	writeTestFile(t, file, "theirs")
	refuses("not written by craze")
	refuses("not written by craze", "--force")
	if text, err := os.ReadFile(file); err != nil || string(text) != "theirs" {
		t.Fatalf("their skill = %q, %v", text, err)
	}
}

func TestSkillUninstallRollsBack(t *testing.T) {
	home := t.TempDir()
	opts := vectorSkillOpts(home)
	res, err := installSkill(opts)
	mustNot(t, err)
	for _, stop := range []string{res.Dir, res.Link} {
		opts.testHookAfterMove = func(from, _ string) error {
			if from == stop {
				return errors.New("injected")
			}
			return nil
		}
		if _, err := uninstallSkill(opts); err == nil || err.Error() != "injected" {
			t.Fatalf("uninstall = %v", err)
		}
		if !sameResolvedDir(res.Link, res.Dir) {
			t.Fatal("not both put back")
		}
		onlySkillsIn(t, home)
	}

	// An edit between the first look and the move is seen in the second.
	opts.testHookAfterMove = func(from, to string) error {
		if from != res.Dir {
			return nil
		}
		return os.WriteFile(filepath.Join(to, "SKILL.md"), []byte("mine"), 0o644)
	}
	if _, err := uninstallSkill(opts); err == nil || !strings.Contains(err.Error(), "was edited") {
		t.Fatalf("uninstall = %v", err)
	}
	if text, err := os.ReadFile(filepath.Join(res.Link, "SKILL.md")); err != nil || string(text) != "mine" {
		t.Fatalf("the edit = %q, %v", text, err)
	}

	// Something new in the slot is not replaced on the way back.
	opts.Force = true
	opts.testHookAfterMove = func(from, _ string) error {
		return errors.Join(os.WriteFile(from, []byte("new"), 0o644), errors.New("injected"))
	}
	if _, err := uninstallSkill(opts); err == nil || !strings.Contains(err.Error(), "something new") {
		t.Fatalf("uninstall = %v", err)
	}
	if text, err := os.ReadFile(res.Dir); err != nil || string(text) != "new" {
		t.Fatalf("the new file = %q, %v", text, err)
	}
}

// A program with the folder open can add a file after the last look at it.
func TestSkillUninstallKeepsWhatCameLate(t *testing.T) {
	for _, late := range []bool{false, true} {
		home := t.TempDir()
		opts := vectorSkillOpts(home)
		res, err := installSkill(opts)
		mustNot(t, err)
		// Neither counts as an edit, so both go with the copy.
		writeTestFile(t, filepath.Join(res.Dir, "references", ".DS_Store"), "")
		mustNot(t, os.Mkdir(filepath.Join(res.Dir, "empty"), 0o755))
		var aside, notes string
		opts.testHookAfterMove = func(from, to string) error {
			if from == res.Dir {
				aside, notes = to, filepath.Join(to, "references", "notes")
			} else if late { // the link moves after the last look at the copy
				return os.WriteFile(notes, []byte("keep"), 0o644)
			}
			return nil
		}
		gone, err := uninstallSkill(opts)
		mustNot(t, err)
		if !late {
			if gone.Note != "" {
				t.Fatalf("note = %q", gone.Note)
			}
			onlySkillsIn(t, home)
			continue
		}
		if text, err := os.ReadFile(notes); err != nil || string(text) != "keep" {
			t.Fatalf("the late file = %q, %v", text, err)
		}
		if !strings.Contains(gone.Note, aside) {
			t.Fatalf("note = %q, want it to name %s", gone.Note, aside)
		}
	}
}
