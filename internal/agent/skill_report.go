package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charliek/craze/internal/harness"
	"github.com/charliek/craze/internal/harness/redact"
)

// SkillModelOnly is the fourth thing an entry can come to, which no setting
// asks for: its file keeps it from the menu (user-invocable: false) and leaves
// it to the model.
const SkillModelOnly SkillState = "model-only"

// SkillReport is what a native session started now would do with the skills
// and commands on disk: where it looks, what it finds, what state each is in
// and what decided it. It is what `craze skill list` prints.
type SkillReport struct {
	// Workspace is the directory reported on. A provider key in it, or in a
	// folder's path, is redacted.
	Workspace string
	// Folders is every place looked, in the order read: where two hold one
	// name for the same source, the earlier wins.
	Folders []SkillFolder
	Skills  []ReportedSkill
	Skipped []SkippedSkill
	// NotRead is the SKILL.md files in Claude Code's own skill folders that are
	// reached by none of Folders: what somebody who keeps a skill there alone
	// would look for in Skills.
	NotRead []string
	// Notes is what the scan had to say about an entry it cannot show at all,
	// one line each: a name or a path that holds a provider key.
	Notes []string
	// Unmatched is the [skills.overrides] names that are nobody's here, which
	// is a typo or a skill of another project's.
	Unmatched []string
}

// ReportedSkill is one skill or command.
type ReportedSkill struct {
	// ID is its full name, source:name, which names it alone in
	// [skills.overrides].
	ID string `json:"id"`
	// Command is what a user types for it, with its slash: "" for one its file
	// hides, one turned off, and one whose every spelling means something else.
	Command     string `json:"command,omitempty"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Source      string `json:"source"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
	Folder      string `json:"folder"`
	// State is "auto", "manual", "off" or "model-only": the setting and the
	// file's own frontmatter together.
	State SkillState `json:"state"`
	// DecidedBy is what made the state so, absent for a skill nothing says
	// anything about.
	DecidedBy *SkillDecision `json:"decidedBy,omitempty"`
	// Listed is whether the model is told of it at all, and Described whether
	// with its description: a skill that is on can still miss either, for
	// having no description, or one over the size the prompt allows.
	Listed    bool `json:"listed"`
	Described bool `json:"described"`
}

// SkillDecision is what put a skill in its state.
type SkillDecision struct {
	// By is "config", for [skills.overrides], or "skill", for the file's own
	// frontmatter.
	By string `json:"by"`
	// Key is the line: the table's name, or the frontmatter's key.
	Key string `json:"key"`
}

// NativeSkillReport is that report for one workspace. It is a session's own
// scan, naming and projections, run without a session: contentHome, c and o
// are Options' fields of those names.
func NativeSkillReport(workspace, contentHome string, c ClaudeCompat, o SkillOverrides) SkillReport {
	keys := knownProviderKeys()
	red := redact.New(keys...)
	src := c.sources(nativeSources(workspace, contentHome))
	// The personas are no part of this, and their files would only be read.
	src.Personas = false
	scan := newNativeScan(src, nil)
	scan.d.rec = newContentRecord()
	entries := redactNativeEntries(scan.run(), red.String)
	rows := ResolvePluginNames(entries, nativeCommandNames(), false)
	var notes []string
	entries, rows = dropKeyBearing(entries, rows, keys, func(msg string) {
		notes = append(notes, nativeSafe{red: red.String}.line(msg))
	})

	onEntries, onRows, _ := o.apply(entries, rows)
	command := make(map[string]string, len(onRows))
	for _, r := range visibleNativeRows(onEntries, onRows) {
		command[strings.ToLower(r.Qualified)] = "/" + r.Display
	}
	// The catalog's rows are in onRows' order with some left out, each under
	// its menu name, which no two rows share.
	catalog := nativeCatalog(onEntries, onRows)
	fits := make(map[string]harness.CatalogFit, len(catalog))
	for i, fit := range harness.FitCatalog(catalog) {
		fits[strings.ToLower(catalog[i].Name)] = fit
	}
	display := make(map[string]string, len(rows))
	for _, r := range rows {
		display[strings.ToLower(r.Qualified)] = strings.ToLower(r.Display)
	}

	rep := SkillReport{Workspace: red.String(workspace), Notes: notes}
	for _, f := range scan.d.rec.folders {
		// The place is worth naming whatever it is called; what is in it under
		// such a path is not shown (dropKeyBearing).
		f.Path = red.String(f.Path)
		rep.Folders = append(rep.Folders, f)
	}
	matched := map[string]bool{}
	for _, e := range entries {
		q := strings.ToLower(e.Plugin + ":" + e.Name)
		state, decided := o.decide(e)
		// A name that a full one beats is still a name that is somebody's.
		matched[q] = true
		if nativePseudoID(e.Plugin) {
			matched[SkillOverrideKey(e.Name)] = true
		}
		s := ReportedSkill{
			ID: e.Plugin + ":" + e.Name, Command: command[q], Name: e.Name, Kind: e.Kind, Source: e.Plugin,
			Description: e.Description, Path: e.Path, Folder: scan.d.rec.folderOf[q],
			State: state, DecidedBy: decided,
		}
		if shown, ok := display[q]; ok && state != SkillOff {
			s.Listed, s.Described = fits[shown].Listed, fits[shown].Described
		}
		rep.Skills = append(rep.Skills, s)
	}
	if !c.NoSkills {
		for _, path := range claudeOnlySkills(src, scan.d.files) {
			if !holdsNativeKey(path, keys) {
				rep.NotRead = append(rep.NotRead, path)
			}
		}
	}
	for name := range o {
		if !matched[name] {
			rep.Unmatched = append(rep.Unmatched, name)
		}
	}
	slices.Sort(rep.Unmatched)
	for _, s := range scan.d.rec.skipped {
		// A home directory listed as a project passes its links over once and
		// then follows them as the user's own.
		if s.Reason == SkipSymlink && readAlready(s.Path, scan.d.files) {
			continue
		}
		if !holdsNativeKey(s.Path+s.By+s.Folder, keys) {
			rep.Skipped = append(rep.Skipped, s)
		}
	}
	return rep
}

// claudeOnlySkills is the skills in the workspace chain's .claude/skills and
// the user's own, one level deep, whose file is none of read: a skill linked
// into a folder craze does read is there already.
func claudeOnlySkills(src contentSources, read []os.FileInfo) []string {
	var dirs []string
	for i := len(src.Chain) - 1; i >= 0; i-- {
		dirs = append(dirs, filepath.Join(src.Chain[i], ".claude", "skills"))
	}
	if src.UserRoot != "" {
		dirs = append(dirs, filepath.Join(src.UserRoot, "skills"))
	}
	var out []string
	// Grown as it goes: a home directory that is also a chain directory names
	// one folder twice.
	read = slices.Clone(read)
	for _, dir := range dirs {
		for _, e := range readDirCapped(dir) {
			path := filepath.Join(dir, e.Name(), "SKILL.md")
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() || readAlready(path, read) {
				continue
			}
			read = append(read, info)
			out = append(out, path)
		}
	}
	return out
}

// readAlready reports that path is one of the files in read.
func readAlready(path string, read []os.FileInfo) bool {
	info, err := os.Stat(path)
	return err == nil && slices.ContainsFunc(read, func(r os.FileInfo) bool { return os.SameFile(r, info) })
}

// decide is an entry's state with the table and its own file taken together,
// and which of the two made it so. The file's word is the one reported where
// both say the same, since it is the one that changing the table does not
// undo.
func (o SkillOverrides) decide(e PluginEntry) (SkillState, *SkillDecision) {
	set, key := o.state(e)
	config := &SkillDecision{By: "config", Key: key}
	noModel := &SkillDecision{By: "skill", Key: "disable-model-invocation"}
	hidden := &SkillDecision{By: "skill", Key: "user-invocable"}
	switch {
	case e.Hidden && e.NoModel:
		return SkillOff, noModel
	case set == SkillOff:
		return SkillOff, config
	case e.Hidden && set == SkillManual:
		return SkillOff, config
	case e.Hidden:
		return SkillModelOnly, hidden
	case e.NoModel:
		return SkillManual, noModel
	case set == SkillManual:
		return SkillManual, config
	case set == SkillAuto:
		return SkillAuto, config
	}
	return SkillAuto, nil
}
