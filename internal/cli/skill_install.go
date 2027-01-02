package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const skillManagedMarker = ".craze-managed"

type skillInstallOpts struct {
	Home        string
	Cwd         string
	FS          fs.FS
	SkillRoot   string // slash-separated root inside FS, e.g. "skills/craze"
	SkillName   string // installed directory name, e.g. "craze"
	Version     string
	Project     bool
	Claude      bool
	NoClaude    bool
	Force       bool
	CheckPlugin bool
	// testHookBeforeLink runs after canonDir has been swapped into place and
	// before linkPath is committed, so tests can verify two-destination rollback.
	testHookBeforeLink func() error
	// testHookAfterMove runs after an uninstall has moved from to to.
	testHookAfterMove func(from, to string) error
}

type skillInstallResult struct {
	Skill   string   `json:"skill"`
	Version string   `json:"version"`
	Scope   string   `json:"scope"`
	Status  string   `json:"status"`
	Dir     string   `json:"dir"`
	Link    string   `json:"link,omitempty"`
	Target  string   `json:"target,omitempty"`
	Files   []string `json:"files"`
	Note    string   `json:"note,omitempty"`
}

type embeddedSkillFile struct {
	Rel  string // slash-separated relative path under skill dir
	Data []byte
}

func loadEmbeddedSkillFiles(fsys fs.FS, root string) ([]embeddedSkillFile, error) {
	var files []embeddedSkillFile
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(p, root+"/")
		if rel == p || rel == "" || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") {
			return nil
		}
		data, rerr := fs.ReadFile(fsys, p)
		if rerr != nil {
			return rerr
		}
		files = append(files, embeddedSkillFile{Rel: rel, Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("embedded skill %q contains no files", root)
	}
	slices.SortFunc(files, func(a, b embeddedSkillFile) int {
		return strings.Compare(a.Rel, b.Rel)
	})
	return files, nil
}

// skillPlaces is where one scope keeps a skill and the Claude link to it.
type skillPlaces struct {
	base, scope                        string
	agentsRoot, agentsSkills, canonDir string
	claudeRoot, claudeSkills, linkPath string
}

func resolveSkillPlaces(opts skillInstallOpts) (skillPlaces, error) {
	scope, base := "user", strings.TrimSpace(opts.Home)
	if opts.Project {
		scope, base = "project", opts.Cwd
	}
	if !filepath.IsAbs(base) {
		if opts.Project {
			return skillPlaces{}, errors.New("cannot determine an absolute working directory for --project")
		}
		return skillPlaces{}, errors.New("HOME is not set to an absolute path")
	}
	base = filepath.Clean(base)
	agentsRoot, claudeRoot := filepath.Join(base, ".agents"), filepath.Join(base, ".claude")
	agentsSkills, claudeSkills := filepath.Join(agentsRoot, "skills"), filepath.Join(claudeRoot, "skills")
	return skillPlaces{
		base: base, scope: scope,
		agentsRoot: agentsRoot, agentsSkills: agentsSkills, canonDir: filepath.Join(agentsSkills, opts.SkillName),
		claudeRoot: claudeRoot, claudeSkills: claudeSkills, linkPath: filepath.Join(claudeSkills, opts.SkillName),
	}, nil
}

func installSkill(opts skillInstallOpts) (skillInstallResult, error) {
	skillName := opts.SkillName
	if skillName == "" {
		skillName = "craze"
	}
	skillRoot := opts.SkillRoot
	if skillRoot == "" {
		skillRoot = "skills/craze"
	}
	if opts.Claude && opts.NoClaude {
		return skillInstallResult{}, errors.New("--claude and --no-claude cannot be combined")
	}

	opts.SkillName = skillName
	at, err := resolveSkillPlaces(opts)
	if err != nil {
		return skillInstallResult{}, err
	}
	base, scope := at.base, at.scope
	wantClaude := !opts.NoClaude
	if opts.Project {
		wantClaude = opts.Claude
	}

	files, err := loadEmbeddedSkillFiles(opts.FS, skillRoot)
	if err != nil {
		return skillInstallResult{}, err
	}
	fileNames := make([]string, len(files))
	for i, f := range files {
		fileNames[i] = f.Rel
	}

	agentsRoot, agentsSkills, canonDir := at.agentsRoot, at.agentsSkills, at.canonDir
	claudeRoot, claudeSkills, linkPath := at.claudeRoot, at.claudeSkills, at.linkPath

	// 1. Pre-flight parent checks (all-or-nothing before any write).
	if err := checkInstallParents(agentsRoot, agentsSkills, opts.Project); err != nil {
		return skillInstallResult{}, err
	}
	if wantClaude {
		if err := checkInstallParents(claudeRoot, claudeSkills, opts.Project); err != nil {
			return skillInstallResult{}, err
		}
		aliased, err := destinationsOverlap(canonDir, linkPath)
		if err != nil {
			return skillInstallResult{}, err
		}
		if aliased {
			return skillInstallResult{}, fmt.Errorf(
				"%s and %s resolve to overlapping paths; re-run with --no-claude",
				linkPath, canonDir,
			)
		}
	}

	// 2. Destination pre-flight.
	type canonStateKind int
	const (
		canonMissing canonStateKind = iota
		canonManaged
		canonReplaceable
	)
	var canonState canonStateKind
	canonUnchanged := false

	ci, err := os.Lstat(canonDir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		canonState = canonMissing
	case err != nil:
		return skillInstallResult{}, fmt.Errorf("inspect %s: %w", canonDir, err)
	case ci.Mode()&os.ModeSymlink != 0:
		if !opts.Force {
			return skillInstallResult{}, fmt.Errorf("%s is a symlink; re-run with --force to replace", canonDir)
		}
		canonState = canonReplaceable
	case !ci.IsDir():
		if !opts.Force {
			return skillInstallResult{}, fmt.Errorf("%s exists and is not a directory; re-run with --force to replace", canonDir)
		}
		canonState = canonReplaceable
	default:
		managed, unchanged, merr := inspectExistingCanonDir(canonDir, files, skillMarkerText(opts.Version, files))
		if merr != nil {
			if !opts.Force {
				return skillInstallResult{}, fmt.Errorf("inspect %s: %w", canonDir, merr)
			}
			canonState = canonReplaceable
		} else if !managed && !opts.Force {
			return skillInstallResult{}, fmt.Errorf("%s already exists with unmanaged files; re-run with --force to replace", canonDir)
		} else if managed {
			canonState = canonManaged
			canonUnchanged = unchanged
		} else {
			canonState = canonReplaceable
		}
	}

	type linkStateKind int
	const (
		linkMissing linkStateKind = iota
		linkValidExisting
		linkReplaceable
	)
	linkState := linkMissing
	existingTarget := ""

	if wantClaude {
		li, lerr := os.Lstat(linkPath)
		switch {
		case errors.Is(lerr, os.ErrNotExist):
			linkState = linkMissing
		case lerr != nil:
			return skillInstallResult{}, fmt.Errorf("inspect %s: %w", linkPath, lerr)
		case li.Mode()&os.ModeSymlink != 0:
			if canonState == canonManaged && sameResolvedDir(linkPath, canonDir) {
				linkState = linkValidExisting
				existingTarget, _ = os.Readlink(linkPath)
			} else if canonState == canonMissing && symlinkTargetsSlot(linkPath, canonDir) {
				// Dangling managed link left behind when canonDir was removed:
				// allow a plain re-run to recreate canonDir and refresh the link.
				linkState = linkReplaceable
			} else {
				if !opts.Force {
					target, _ := os.Readlink(linkPath)
					return skillInstallResult{}, fmt.Errorf("%s is a symlink to %q; re-run with --force to replace", linkPath, target)
				}
				linkState = linkReplaceable
			}
		case li.IsDir():
			if !opts.Force {
				return skillInstallResult{}, fmt.Errorf("%s already exists as a directory (not a symlink); re-run with --force to replace", linkPath)
			}
			linkState = linkReplaceable
		default:
			if !opts.Force {
				return skillInstallResult{}, fmt.Errorf("%s already exists as a file (not a symlink); re-run with --force to replace", linkPath)
			}
			linkState = linkReplaceable
		}
	}

	var pluginNote string
	if opts.CheckPlugin && !opts.Project && wantClaude {
		if hasEnabledCrazeClaudePlugin(base) {
			pluginNote = fmt.Sprintf(
				"Claude Code plugin craze is also enabled; remove %s (and pass --no-claude on future installs) or uninstall the plugin to avoid duplicate /craze entries",
				linkPath,
			)
		}
	}

	// Fast idempotent exit when nothing on disk needs changing.
	if canonUnchanged && (!wantClaude || linkState == linkValidExisting) {
		res := skillInstallResult{
			Skill:   skillName,
			Version: opts.Version,
			Scope:   scope,
			Status:  "unchanged",
			Dir:     canonDir,
			Files:   fileNames,
			Note:    pluginNote,
		}
		if wantClaude {
			res.Link = linkPath
			res.Target = existingTarget
		}
		return res, nil
	}

	// 3. Commit with staging outside skills/ (on the physical parent's filesystem)
	// and two-destination rollback.
	if err := os.MkdirAll(agentsSkills, 0o755); err != nil {
		return skillInstallResult{}, fmt.Errorf("create %s: %w", agentsSkills, err)
	}
	if wantClaude {
		if err := os.MkdirAll(claudeSkills, 0o755); err != nil {
			return skillInstallResult{}, fmt.Errorf("create %s: %w", claudeSkills, err)
		}
	}
	realAgentsSkills, err := filepath.EvalSymlinks(agentsSkills)
	if err != nil {
		return skillInstallResult{}, fmt.Errorf("resolve %s: %w", agentsSkills, err)
	}
	agentsStageParent := filepath.Dir(realAgentsSkills)

	var oldCanon string
	canonMoved := false
	canonCreatedNew := false
	if !canonUnchanged {
		stage, serr := stageSkillDir(agentsStageParent, files, opts.Version)
		if serr != nil {
			return skillInstallResult{}, serr
		}
		stageCommitted := false
		defer func() {
			if !stageCommitted {
				_ = os.RemoveAll(stage)
			}
		}()

		if _, lerr := os.Lstat(canonDir); lerr == nil {
			if canonState == canonMissing {
				return skillInstallResult{}, fmt.Errorf("%s appeared during install; re-run to inspect", canonDir)
			}
			var berr error
			oldCanon, berr = reserveSiblingPath(agentsStageParent, ".craze-old-")
			if berr != nil {
				return skillInstallResult{}, fmt.Errorf("prepare backup under %s: %w", agentsStageParent, berr)
			}
			if rerr := os.Rename(canonDir, oldCanon); rerr != nil {
				return skillInstallResult{}, fmt.Errorf("move previous %s aside: %w", canonDir, rerr)
			}
			canonMoved = true
		}

		if rerr := os.Rename(stage, canonDir); rerr != nil {
			if canonMoved {
				if rberr := os.Rename(oldCanon, canonDir); rberr != nil {
					return skillInstallResult{}, fmt.Errorf("install %s: %w (rollback failed: %v; backup preserved at %s)", canonDir, rerr, rberr, oldCanon)
				}
			}
			return skillInstallResult{}, fmt.Errorf("install %s: %w", canonDir, rerr)
		}
		stageCommitted = true
		canonCreatedNew = true
	}

	rollbackCanon := func() error {
		if !canonCreatedNew {
			return nil
		}
		if rmErr := os.RemoveAll(canonDir); rmErr != nil {
			return fmt.Errorf("remove %s: %w (backup at %s)", canonDir, rmErr, oldCanon)
		}
		if canonMoved {
			if rnErr := os.Rename(oldCanon, canonDir); rnErr != nil {
				return fmt.Errorf("restore %s from %s: %w", canonDir, oldCanon, rnErr)
			}
		}
		return nil
	}

	var oldLink string
	wrapWithRollback := func(opErr error, linkRestoreErr error) error {
		var rbErrs []error
		if linkRestoreErr != nil {
			rbErrs = append(rbErrs, fmt.Errorf("restore %s from %s: %w", linkPath, oldLink, linkRestoreErr))
		}
		if crb := rollbackCanon(); crb != nil {
			rbErrs = append(rbErrs, crb)
		}
		if len(rbErrs) > 0 {
			return fmt.Errorf("%w (rollback failed: %v)", opErr, errors.Join(rbErrs...))
		}
		return opErr
	}

	if opts.testHookBeforeLink != nil {
		if herr := opts.testHookBeforeLink(); herr != nil {
			return skillInstallResult{}, wrapWithRollback(herr, nil)
		}
	}

	linkMoved := false
	finalTarget := ""
	if wantClaude {
		// Re-check linkPath after canonical swap; retain if still valid.
		if linkState == linkValidExisting && sameResolvedDir(linkPath, canonDir) {
			finalTarget, _ = os.Readlink(linkPath)
		} else {
			realLinkParent, rerr := filepath.EvalSymlinks(claudeSkills)
			if rerr != nil {
				return skillInstallResult{}, wrapWithRollback(fmt.Errorf("resolve %s: %w", claudeSkills, rerr), nil)
			}
			realCanon, rerr := filepath.EvalSymlinks(canonDir)
			if rerr != nil {
				return skillInstallResult{}, wrapWithRollback(fmt.Errorf("resolve %s: %w", canonDir, rerr), nil)
			}
			target, rerr := filepath.Rel(realLinkParent, realCanon)
			if rerr != nil {
				target = realCanon
			}

			claudeStageParent := filepath.Dir(realLinkParent)
			tmpLink, terr := reserveSiblingPath(claudeStageParent, ".craze-link-")
			if terr != nil {
				return skillInstallResult{}, wrapWithRollback(fmt.Errorf("prepare symlink under %s: %w", claudeStageParent, terr), nil)
			}
			if serr := os.Symlink(target, tmpLink); serr != nil {
				return skillInstallResult{}, wrapWithRollback(fmt.Errorf("create symlink: %w", serr), nil)
			}
			tmpCommitted := false
			defer func() {
				if !tmpCommitted {
					_ = os.Remove(tmpLink)
				}
			}()

			if _, lerr := os.Lstat(linkPath); lerr == nil {
				if linkState == linkMissing {
					return skillInstallResult{}, wrapWithRollback(fmt.Errorf("%s appeared during install; re-run to inspect", linkPath), nil)
				}
				var berr error
				oldLink, berr = reserveSiblingPath(claudeStageParent, ".craze-oldlink-")
				if berr != nil {
					return skillInstallResult{}, wrapWithRollback(fmt.Errorf("prepare backup under %s: %w", claudeStageParent, berr), nil)
				}
				if rerr := os.Rename(linkPath, oldLink); rerr != nil {
					return skillInstallResult{}, wrapWithRollback(fmt.Errorf("move previous %s aside: %w", linkPath, rerr), nil)
				}
				linkMoved = true
			}

			if rerr := os.Rename(tmpLink, linkPath); rerr != nil {
				var lrb error
				if linkMoved {
					lrb = os.Rename(oldLink, linkPath)
				}
				return skillInstallResult{}, wrapWithRollback(fmt.Errorf("install symlink %s: %w", linkPath, rerr), lrb)
			}
			tmpCommitted = true

			if !sameResolvedDir(linkPath, canonDir) {
				_ = os.Remove(linkPath)
				var lrb error
				if linkMoved {
					lrb = os.Rename(oldLink, linkPath)
				}
				return skillInstallResult{}, wrapWithRollback(fmt.Errorf("verify symlink %s: does not resolve to %s", linkPath, canonDir), lrb)
			}
			finalTarget = target
		}
	}

	// 4. Finalize: remove backups only after both destinations succeeded.
	var cleanupNotes []string
	if canonMoved {
		if err := os.RemoveAll(oldCanon); err != nil {
			cleanupNotes = append(cleanupNotes, fmt.Sprintf("previous backup remains at %s (%v)", oldCanon, err))
		}
	}
	if linkMoved {
		if err := os.RemoveAll(oldLink); err != nil {
			cleanupNotes = append(cleanupNotes, fmt.Sprintf("previous link backup remains at %s (%v)", oldLink, err))
		}
	}
	if len(cleanupNotes) > 0 {
		msg := strings.Join(cleanupNotes, "; ")
		if pluginNote != "" {
			pluginNote = pluginNote + "; " + msg
		} else {
			pluginNote = msg
		}
	}

	status := "updated"
	if canonState == canonMissing && (!wantClaude || linkState == linkMissing) {
		status = "installed"
	}
	res := skillInstallResult{
		Skill:   skillName,
		Version: opts.Version,
		Scope:   scope,
		Status:  status,
		Dir:     canonDir,
		Files:   fileNames,
		Note:    pluginNote,
	}
	if wantClaude {
		res.Link = linkPath
		res.Target = finalTarget
	}
	return res, nil
}

func checkInstallParents(rootDir, skillsDir string, rejectSymlinks bool) error {
	for _, p := range []string{rootDir, skillsDir} {
		li, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect %s: %w", p, err)
		}
		if li.Mode()&os.ModeSymlink != 0 {
			if rejectSymlinks {
				return fmt.Errorf("%s is a symlink; refusing to write outside project", p)
			}
			si, serr := os.Stat(p)
			if serr != nil || !si.IsDir() {
				return fmt.Errorf("%s is a symlink that does not resolve to a directory", p)
			}
			continue
		}
		if !li.IsDir() {
			return fmt.Errorf("%s exists and is not a directory", p)
		}
	}
	return nil
}

// resolveVirtualPhysical resolves the deepest existing ancestor of p via
// EvalSymlinks and appends any not-yet-created suffix segments so parent
// aliasing can be detected even before directories are created.
func resolveVirtualPhysical(p string) (string, error) {
	cur := filepath.Clean(p)
	var suffix []string
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			parts := append([]string{real}, suffix...)
			return filepath.Join(parts...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
}

// resolveSlotPhysical resolves the physical directory of p's parent without
// following a symlink at the final leaf p itself (so an existing managed
// symlink at linkPath pointing to canonDir does not look like a path overlap).
func resolveSlotPhysical(p string) (string, error) {
	parent, err := resolveVirtualPhysical(filepath.Dir(p))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(p)), nil
}

func destinationsOverlap(canonDir, linkPath string) (bool, error) {
	aParent, bParent := filepath.Dir(canonDir), filepath.Dir(linkPath)
	if sa, ea := os.Stat(aParent); ea == nil {
		if sb, eb := os.Stat(bParent); eb == nil && os.SameFile(sa, sb) {
			return true, nil
		}
	}
	pa, err := resolveSlotPhysical(canonDir)
	if err != nil {
		return false, fmt.Errorf("resolve %s: %w", canonDir, err)
	}
	pb, err := resolveSlotPhysical(linkPath)
	if err != nil {
		return false, fmt.Errorf("resolve %s: %w", linkPath, err)
	}
	return pathWithinVirtual(pa, pb) || pathWithinVirtual(pb, pa), nil
}

func pathWithinVirtual(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

func sameResolvedDir(a, b string) bool {
	sa, ea := os.Stat(a)
	sb, eb := os.Stat(b)
	return ea == nil && eb == nil && sa.IsDir() && sb.IsDir() && os.SameFile(sa, sb)
}

func inspectExistingCanonDir(dir string, files []embeddedSkillFile, marker string) (managed bool, unchanged bool, err error) {
	expected := make(map[string][]byte, len(files))
	for _, f := range files {
		expected[f.Rel] = f.Data
	}
	hasMarker, markerCurrent := false, false
	hasExtra := false
	hasAnyEntry := false
	seen := make(map[string][]byte, len(files))

	werr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		hasAnyEntry = true
		if d.Type()&os.ModeSymlink != 0 {
			hasExtra = true
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if rel == skillManagedMarker {
			if !d.Type().IsRegular() {
				hasExtra = true
				return nil
			}
			hasMarker = true
			mark, rerr := readRegularCapped(p, 1<<20)
			markerCurrent = rerr == nil && string(mark) == marker
			return nil
		}
		if _, ok := expected[rel]; !ok {
			hasExtra = true
			return nil
		}
		if !d.Type().IsRegular() {
			hasExtra = true
			return nil
		}
		data, rerr := readRegularCapped(p, 4<<20)
		if rerr != nil {
			return rerr
		}
		seen[rel] = data
		return nil
	})
	if werr != nil {
		return false, false, werr
	}
	if hasExtra {
		return false, false, nil
	}
	if !hasMarker {
		// Unmarked directory (even if filenames match or only empty subdirs
		// exist) may be hand-maintained; require --force unless genuinely empty.
		if !hasAnyEntry {
			return true, false, nil
		}
		return false, false, nil
	}
	if !markerCurrent || len(seen) != len(expected) {
		return true, false, nil
	}
	for rel, want := range expected {
		if !bytes.Equal(seen[rel], want) {
			return true, false, nil
		}
	}
	return true, true, nil
}

func stageSkillDir(parentDir string, files []embeddedSkillFile, ver string) (string, error) {
	stage, err := os.MkdirTemp(parentDir, ".craze-install-*")
	if err != nil {
		return "", fmt.Errorf("create staging dir under %s: %w", parentDir, err)
	}
	if err := os.Chmod(stage, 0o755); err != nil {
		_ = os.RemoveAll(stage)
		return "", fmt.Errorf("chmod staging dir: %w", err)
	}
	for _, f := range files {
		dst := filepath.Join(stage, filepath.FromSlash(path.Clean(f.Rel)))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			_ = os.RemoveAll(stage)
			return "", fmt.Errorf("create dir for %s: %w", f.Rel, err)
		}
		if err := os.WriteFile(dst, f.Data, 0o644); err != nil {
			_ = os.RemoveAll(stage)
			return "", fmt.Errorf("write %s: %w", f.Rel, err)
		}
	}
	marker := []byte(skillMarkerText(ver, files))
	if err := os.WriteFile(filepath.Join(stage, skillManagedMarker), marker, 0o644); err != nil {
		_ = os.RemoveAll(stage)
		return "", fmt.Errorf("write marker: %w", err)
	}
	return stage, nil
}

func reserveSiblingPath(parentDir, prefix string) (string, error) {
	f, err := os.CreateTemp(parentDir, prefix+"*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return name, nil
}

func symlinkTargetsSlot(linkPath, canonDir string) bool {
	target, err := os.Readlink(linkPath)
	if err != nil || target == "" {
		return false
	}
	// Reject non-canonical targets containing ".." after a regular segment
	// (e.g. "../../.agents/skills/missing/../craze") so filepath.Join cannot
	// normalize away a nonexistent intermediate directory into our slot.
	seenNonDotDot := false
	for _, seg := range strings.Split(filepath.ToSlash(target), "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if seenNonDotDot {
				return false
			}
			continue
		}
		seenNonDotDot = true
	}
	expectedSlot, err := resolveSlotPhysical(canonDir)
	if err != nil {
		return false
	}
	var resolvedTarget string
	if filepath.IsAbs(target) {
		resolvedTarget, err = resolveSlotPhysical(target)
	} else {
		realParent, perr := filepath.EvalSymlinks(filepath.Dir(linkPath))
		if perr != nil {
			return false
		}
		resolvedTarget, err = resolveSlotPhysical(filepath.Join(realParent, target))
	}
	if err != nil {
		return false
	}
	return filepath.Clean(resolvedTarget) == filepath.Clean(expectedSlot)
}

func readCappedFile(p string, maxBytes int64, followSymlinks bool) ([]byte, error) {
	flags := os.O_RDONLY | syscall.O_NONBLOCK
	if !followSymlinks {
		flags |= syscall.O_NOFOLLOW
	}
	f, err := os.OpenFile(p, flags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", p, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", p, maxBytes)
	}
	return data, nil
}

func readRegularCapped(p string, maxBytes int64) ([]byte, error) {
	return readCappedFile(p, maxBytes, false)
}

// hasEnabledCrazeClaudePlugin reports whether ~/.claude/settings.json enables a
// Claude Code plugin whose id is "craze" (e.g. "craze@craze"). Follows symlinks
// (dotfiles-managed settings.json) while still enforcing regular-file and size
// checks; missing, non-regular, oversized, or malformed settings never fail.
func hasEnabledCrazeClaudePlugin(home string) bool {
	data, err := readCappedFile(filepath.Join(home, ".claude", "settings.json"), 1<<20, true)
	if err != nil {
		return false
	}
	var cfg struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return false
	}
	for k, on := range cfg.EnabledPlugins {
		if !on {
			continue
		}
		id, _, _ := strings.Cut(k, "@")
		if strings.EqualFold(id, "craze") {
			return true
		}
	}
	return false
}
