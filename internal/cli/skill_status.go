package cli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// `craze skill status` and `craze skill uninstall`. Their JSON and the
// fingerprint follow the convention that every CLI with a skill shares
// (charliek/agent-skills, skills/cli-skills, section 3), which other programs
// read, so neither changes here alone.

// What is at the skill's place. These names are part of the JSON output.
const (
	skillManaged   = "managed"   // a directory with craze's marker
	skillMissing   = "missing"   // nothing
	skillUnmanaged = "unmanaged" // something craze didn't write
)

type skillStatusResult struct {
	CLI     string             `json:"cli"`
	Version string             `json:"version"`
	Scope   string             `json:"scope"`
	Skills  []skillStatusEntry `json:"skills"`
	Update  []string           `json:"update"`
	Remove  []string           `json:"remove"`
}

// skillStatusEntry is one skill. skillCopy is set when craze manages it.
type skillStatusEntry struct {
	Skill string `json:"skill"`
	State string `json:"state"`
	Dir   string `json:"dir"`
	Link  string `json:"link,omitempty"`
	*skillCopy
}

// skillCopy compares a managed copy with its marker and with this binary.
type skillCopy struct {
	InstalledVersion string `json:"installed_version"`
	// Edited is nil, and null in JSON, when nothing shows what was written.
	Edited *bool `json:"edited"`
	// Outdated says that this binary ships other files than it last wrote.
	Outdated bool `json:"outdated"`
}

type skillUninstallResult struct {
	CLI     string             `json:"cli"`
	Version string             `json:"version"`
	Scope   string             `json:"scope"`
	Skills  []skillUninstalled `json:"skills"`
	Note    string             `json:"note,omitempty"`
}

type skillUninstalled struct {
	Skill  string `json:"skill"`
	Status string `json:"status"`
	Dir    string `json:"dir"`
	Link   string `json:"link,omitempty"`
}

// skillStatus reads what is installed and changes nothing.
func skillStatus(opts skillInstallOpts) (skillStatusResult, error) {
	at, files, err := lookForSkill(opts)
	if err != nil {
		return skillStatusResult{}, err
	}
	entry := skillStatusEntry{Skill: opts.SkillName, Dir: at.canonDir}
	entry.State, entry.skillCopy, err = inspectSkillCopy(at.canonDir, files)
	if err != nil {
		return skillStatusResult{}, err
	}
	if entry.State != skillMissing && at.linked(opts.Project) {
		entry.Link = at.linkPath
	}
	res := skillStatusResult{
		CLI: "craze", Version: opts.Version, Scope: at.scope, Skills: []skillStatusEntry{entry},
		Update: []string{"craze", "skill", "install"},
		Remove: []string{"craze", "skill", "uninstall"},
	}
	if opts.Project {
		res.Update = append(res.Update, "--project")
		res.Remove = append(res.Remove, "--project")
	}
	// Installing again should leave the link as it is, made or not.
	switch linked := entry.Link != ""; {
	case opts.Project && linked:
		res.Update = append(res.Update, "--claude")
	case !opts.Project && !linked && entry.State != skillMissing:
		res.Update = append(res.Update, "--no-claude")
	}
	return res, nil
}

// uninstallSkill removes craze's copy and the Claude link to it. It looks at
// both before it changes either, moves both out of the folders agents read,
// looks again, and only then deletes what that last look found. It never
// removes what craze didn't write.
func uninstallSkill(opts skillInstallOpts) (skillUninstallResult, error) {
	at, files, err := lookForSkill(opts)
	if err != nil {
		return skillUninstallResult{}, err
	}
	state, _, err := readSkillMarker(at.canonDir)
	if err != nil {
		return skillUninstallResult{}, err
	}
	gone := skillUninstalled{Skill: opts.SkillName, Status: "absent", Dir: at.canonDir}
	res := skillUninstallResult{CLI: "craze", Version: opts.Version, Scope: at.scope}
	var target string
	if at.linked(opts.Project) {
		gone.Link, gone.Status = at.linkPath, "removed"
		if target, err = os.Readlink(at.linkPath); err != nil {
			return res, fmt.Errorf("read %s: %w", at.linkPath, err)
		}
	}
	if state != skillMissing {
		gone.Status = "removed"
		if _, err := checkSkillRemovable(at.canonDir, at.canonDir, files, opts.Force); err != nil {
			return res, err
		}
	}

	type moved struct {
		from, to string
		checked  []string // all that may be deleted there; nil means everything
	}
	var aside []moved
	move := func(from, skills, prefix string) (string, error) {
		real, err := filepath.EvalSymlinks(skills)
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", skills, err)
		}
		to, err := reserveSiblingPath(filepath.Dir(real), prefix)
		if err != nil {
			return "", fmt.Errorf("prepare to move %s: %w", from, err)
		}
		if err := os.Rename(from, to); err != nil {
			return "", fmt.Errorf("move %s aside: %w", from, err)
		}
		aside = append(aside, moved{from: from, to: to})
		if opts.testHookAfterMove != nil {
			return to, opts.testHookAfterMove(from, to)
		}
		return to, nil
	}
	take := func() error {
		if state != skillMissing {
			to, err := move(at.canonDir, at.agentsSkills, ".craze-old-")
			if err != nil {
				return err
			}
			// An edit can land between the first look and the move.
			aside[0].checked, err = checkSkillRemovable(to, at.canonDir, files, opts.Force)
			if err != nil {
				return err
			}
		}
		if gone.Link != "" {
			to, err := move(at.linkPath, at.claudeSkills, ".craze-oldlink-")
			if err != nil {
				return err
			}
			if now, err := os.Readlink(to); err != nil || now != target {
				return fmt.Errorf("%s changed while craze was removing it; run it again", at.linkPath)
			}
		}
		return nil
	}
	if err := take(); err != nil {
		var failed []error
		for _, m := range slices.Backward(aside) {
			// A rename would replace a file or a link there without a word.
			rerr := fmt.Errorf("something new is at %s", m.from)
			if _, lerr := os.Lstat(m.from); errors.Is(lerr, fs.ErrNotExist) {
				rerr = os.Rename(m.to, m.from)
			}
			if rerr != nil {
				failed = append(failed, fmt.Errorf("%w; what was there is at %s", rerr, m.to))
			}
		}
		if len(failed) > 0 {
			return res, fmt.Errorf("%w (rollback failed: %v)", err, errors.Join(failed...))
		}
		return res, err
	}

	var notes []string
	for _, m := range aside {
		if err := removeAside(m.to, m.checked); err != nil {
			notes = append(notes, fmt.Sprintf("what was at %s remains at %s (%v)", m.from, m.to, err))
		}
	}
	res.Skills, res.Note = []skillUninstalled{gone}, strings.Join(notes, "; ")
	return res, nil
}

// removeAside deletes what was moved to path. A program that still has the
// copy open can add a file to it after the last look. Deleting only checked,
// which is what that look found, then leaves the file, because its directory
// isn't empty.
func removeAside(path string, checked []string) error {
	if checked == nil {
		return os.RemoveAll(path)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, name := range slices.Backward(checked) {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.Remove(path)
}

// lookForSkill resolves where a skill would be and what this binary ships.
func lookForSkill(opts skillInstallOpts) (skillPlaces, []embeddedSkillFile, error) {
	at, err := resolveSkillPlaces(opts)
	if err != nil {
		return at, nil, err
	}
	if err := checkInstallParents(at.agentsRoot, at.agentsSkills, opts.Project); err != nil {
		return at, nil, err
	}
	files, err := loadEmbeddedSkillFiles(opts.FS, opts.SkillRoot)
	return at, files, err
}

// linked reports whether the Claude link leads to the skill, or to where it
// would be. An install without the link never looks at .claude, so a layout
// there that craze can't use must not stand in the way of its own copy.
func (at skillPlaces) linked(project bool) bool {
	if checkInstallParents(at.claudeRoot, at.claudeSkills, project) != nil {
		return false
	}
	info, err := os.Lstat(at.linkPath)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	if _, err := os.Lstat(at.canonDir); err != nil {
		return symlinkTargetsSlot(at.linkPath, at.canonDir)
	}
	return sameResolvedDir(at.linkPath, at.canonDir)
}

// checkSkillRemovable returns an error unless the copy at dir may be removed.
// shown is where it was installed. Without force it returns what is in the
// copy, so that nothing more than that goes. With force the marker alone
// decides and everything goes, files that can't be read too.
func checkSkillRemovable(dir, shown string, files []embeddedSkillFile, force bool) ([]string, error) {
	state, mark, err := readSkillMarker(dir)
	if err != nil {
		return nil, err
	}
	if state != skillManaged {
		return nil, fmt.Errorf("%s was not written by craze, so it stays", shown)
	}
	if force {
		return nil, nil
	}
	now, paths, err := readSkillTree(dir)
	if err != nil {
		return nil, err
	}
	switch found := compareSkillCopy(mark, now, files); {
	case found.Edited == nil:
		return nil, fmt.Errorf("%s may have been edited since craze wrote it; re-run with --force to remove it", shown)
	case *found.Edited:
		return nil, fmt.Errorf("%s was edited since craze wrote it; re-run with --force to remove it", shown)
	}
	return paths, nil
}

// inspectSkillCopy says what is at dir, and how it compares with its marker
// and with files, which this binary would write.
func inspectSkillCopy(dir string, files []embeddedSkillFile) (string, *skillCopy, error) {
	state, mark, err := readSkillMarker(dir)
	if err != nil || state != skillManaged {
		return state, nil, err
	}
	now, _, err := readSkillTree(dir)
	if err != nil {
		return "", nil, err
	}
	return state, compareSkillCopy(mark, now, files), nil
}

// readSkillMarker says what is at dir, and returns its marker when craze
// manages it.
func readSkillMarker(dir string) (state string, mark []byte, err error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return skillMissing, nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("inspect %s: %w", dir, err)
	}
	if !info.IsDir() {
		return skillUnmanaged, nil, nil
	}
	mark, err = readRegularCapped(filepath.Join(dir, skillManagedMarker), 1<<20)
	if errors.Is(err, fs.ErrPermission) {
		return "", nil, err
	}
	if err != nil || !skillMarkerRE.Match(mark) {
		return skillUnmanaged, nil, nil
	}
	return skillManaged, mark, nil
}

// compareSkillCopy compares a copy, which has the fingerprint now, with its
// marker and with files.
func compareSkillCopy(mark []byte, now string, files []embeddedSkillFile) *skillCopy {
	ours := embeddedFingerprint(files)
	found := &skillCopy{InstalledVersion: string(skillMarkerRE.FindSubmatch(mark)[1])}
	wrote := skillFingerprintRE.FindSubmatch(mark)
	switch {
	case wrote != nil:
		edited := now != string(wrote[1])
		found.Edited, found.Outdated = &edited, string(wrote[1]) != ours
	case now == ours:
		found.Edited = new(bool)
	default:
		found.Outdated = true
	}
	return found
}

var (
	skillMarkerRE      = regexp.MustCompile(`^managed by craze skill install \((.+)\)\n`)
	skillFingerprintRE = regexp.MustCompile(`(?m)^files sha256 \(([0-9a-f]{64})\)$`)
)

// skillMarkerText is the marker that an install writes: who wrote the copy,
// and the fingerprint of the files beside it.
func skillMarkerText(version string, files []embeddedSkillFile) string {
	return fmt.Sprintf("managed by craze skill install (%s)\nfiles sha256 (%s)\n",
		version, embeddedFingerprint(files))
}

func embeddedFingerprint(files []embeddedSkillFile) string {
	sums := make(map[string][sha256.Size]byte, len(files))
	for _, f := range files {
		sums[f.Rel] = sha256.Sum256(f.Data)
	}
	return skillFingerprint(sums)
}

// skillFingerprint is the SHA-256 of what sha256sum prints for the files, in
// the order of their paths.
func skillFingerprint(sums map[string][sha256.Size]byte) string {
	var lines strings.Builder
	for _, name := range slices.Sorted(maps.Keys(sums)) {
		fmt.Fprintf(&lines, "%x  %s\n", sums[name], name)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(lines.String())))
}

// readSkillTree returns the fingerprint of the files under root, or "" when
// something there is not a plain file that craze could have written. paths is
// everything it found under root, each directory before what it holds.
func readSkillTree(root string) (sum string, paths []string, err error) {
	sums := make(map[string][sha256.Size]byte)
	foreign := errors.New("not a plain file")
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		name, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		paths = append(paths, name)
		if d.IsDir() || name == skillManagedMarker || (d.Name() == ".DS_Store" && d.Type().IsRegular()) {
			return nil
		}
		data, err := readRegularCapped(p, 4<<20)
		if errors.Is(err, fs.ErrPermission) {
			return err
		}
		if err != nil {
			return foreign
		}
		sums[filepath.ToSlash(name)] = sha256.Sum256(data)
		return nil
	})
	if errors.Is(err, foreign) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("read %s: %w", root, err)
	}
	return skillFingerprint(sums), paths, nil
}
