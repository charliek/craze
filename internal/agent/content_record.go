package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The values of SkillFolder's fields, and the reasons a file was passed over
// (SkippedSkill.Reason). They are what `craze skill list --json` prints, so a
// reader may depend on them: one is only ever added.
const (
	FolderKindSkills   = "skills"
	FolderKindCommands = "commands"
	FolderKindPlugin   = "plugin"

	FolderStoreCraze  = "craze"
	FolderStoreAgents = "agents"
	FolderStoreClaude = "claude"

	FolderRead     = "read"
	FolderMissing  = "missing"
	FolderSymlink  = "symlink"
	FolderUnusable = "unusable"
	FolderNoAccess = "no-access"

	SkipShadowed   = "shadowed"
	SkipSameFile   = "same-file"
	SkipUnusable   = "unusable"
	SkipUnreadable = "unreadable"
	SkipSymlink    = "symlink"
	SkipFileLimit  = "file-limit"
	SkipPlugin     = "plugin-id"
)

// SkillFolder is one place a scan looks for skills or commands, whether or not
// anything is there.
type SkillFolder struct {
	// Path is the folder as it is spelled, not where a link in it leads.
	Path string `json:"path"`
	// Kind is what one holds: skills/<name>/SKILL.md, commands/<name>.md, or a
	// plugin, which has both under it.
	Kind string `json:"kind"`
	// Source is whose it is, in the word its entries are qualified by:
	// "project", "user", or the plugin's id.
	Source string `json:"source"`
	// Store is who else reads it: "craze" for craze alone, "agents" for the
	// cross-agent folder, "claude" for Claude Code's.
	Store string `json:"store"`
	// Status is "read", "missing", "symlink" for a project's folder that is a
	// link, which craze does not follow, "unusable" for what is no folder (a
	// file, or the user's own link that leads nowhere), or "no-access" for one
	// craze may not look at.
	Status string `json:"status"`
}

// SkippedSkill is a file a scan found and did not use.
type SkippedSkill struct {
	Path   string `json:"path"`
	Folder string `json:"folder"`
	Reason string `json:"reason"`
	// By is the file used in its place, for "shadowed" and "same-file".
	By string `json:"by,omitempty"`
}

// contentRecord is what a scan writes down when somebody asked what it did
// (NativeSkillReport). A session's scan has none, and every method is a no-op
// on a nil one, so the two scans are the same scan.
type contentRecord struct {
	folders []SkillFolder
	// folder is where the scan is now, folderOf and pathOf where each entry
	// kept came from, by its lowercased qualified name.
	folder   string
	folderOf map[string]string
	pathOf   map[string]string
	// files is the path of each file read, in pluginDiscovery.files' order.
	files   []string
	skipped []SkippedSkill
}

func newContentRecord() *contentRecord {
	return &contentRecord{folderOf: map[string]string{}, pathOf: map[string]string{}}
}

// enter says the scan is now in dir, whatever is there. usable is whether the
// scan will read it.
func (r *contentRecord) enter(dir, kind, source, store string, usable bool) {
	if r == nil {
		return
	}
	status := FolderRead
	if !usable {
		status = FolderMissing
		info, err := os.Lstat(dir)
		switch {
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			status = FolderNoAccess
		case err != nil:
		case info.Mode()&os.ModeSymlink != 0 && source == nativeProjectID:
			status = FolderSymlink
		default:
			status = FolderUnusable
		}
	} else if f, err := os.Open(dir); err != nil {
		// There, and read as if it were empty.
		status = FolderNoAccess
	} else {
		_ = f.Close()
	}
	r.folder = dir
	r.folders = append(r.folders, SkillFolder{Path: dir, Kind: kind, Source: source, Store: store, Status: status})
}

func (r *contentRecord) skip(path, reason, by string) {
	if r == nil {
		return
	}
	r.skipped = append(r.skipped, SkippedSkill{Path: path, Folder: r.folder, Reason: reason, By: by})
}

// plugin is a plugin passed over whole, for an id no name could be qualified by.
func (r *contentRecord) plugin(root string) {
	if r != nil {
		r.skipped = append(r.skipped, SkippedSkill{Path: root, Folder: root, Reason: SkipPlugin})
	}
}

// unread is a file the reader refused: one that is there, since most skill
// directories a scan looks into without finding a SKILL.md are no one's
// mistake.
func (r *contentRecord) unread(path string) {
	if r == nil {
		return
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		r.skip(path, SkipUnreadable, "")
	}
}

func (r *contentRecord) read(path string) {
	if r != nil {
		r.files = append(r.files, path)
	}
}

// same is a file already read, by its place among them.
func (r *contentRecord) same(path string, i int) {
	if r == nil || i >= len(r.files) || r.files[i] == path {
		return
	}
	r.skip(path, SkipSameFile, r.files[i])
}

func (r *contentRecord) kept(e PluginEntry) {
	if r == nil {
		return
	}
	key := strings.ToLower(e.Plugin + ":" + e.Name)
	r.folderOf[key], r.pathOf[key] = r.folder, e.Path
}

func (r *contentRecord) shadowed(e PluginEntry) {
	if r != nil {
		r.skip(e.Path, SkipShadowed, r.pathOf[strings.ToLower(e.Plugin+":"+e.Name)])
	}
}

// links is the skills in a project's folder that are links, which the scan
// passes over without a word (childDirs): the one thing about a project's
// folder that works in the user's own and not there.
func (r *contentRecord) links(dir string) {
	if r == nil {
		return
	}
	for _, e := range readDirCapped(dir) {
		if e.Type()&os.ModeSymlink == 0 {
			continue
		}
		path := filepath.Join(dir, e.Name(), "SKILL.md")
		if _, err := os.Stat(path); err == nil {
			r.skip(path, SkipSymlink, "")
		}
	}
}
