package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// Plugin content is budgeted like the skill walk: the same file count and the
// same per-file ceiling, so a cache nobody pruned cannot stall a session start.
const (
	maxPluginFiles = maxSkillFiles
	maxPluginBytes = maxSkillBytes
	// maxPluginDirEntries bounds one directory listing. The file budget above
	// only limits what is read, not what is enumerated: a cache holding a
	// million plugin directories would still be walked, and every entry of it
	// allocated, before the first file was opened.
	maxPluginDirEntries = 4096
)

// PluginKindCommand and PluginKindSkill are the two shapes a plugin ships. They
// differ in how they are named, described and — from C2 on — expanded, so the
// kind travels with the entry rather than being inferred from its path.
//
// PluginKindAgent is a third shape, a persona (plan 026 §3.4), and it is never
// a PluginEntry: native reads it into a list of its own (agentEntry,
// native_personas.go), because a persona is a type the agent tool can start,
// not a row of the slash menu or of the prompt's catalog.
const (
	PluginKindCommand = "command"
	PluginKindSkill   = "skill"
	PluginKindAgent   = "agent"
)

// PluginEntry is one command or skill found on disk by native's discovery.
// Plugin is the plugin id (the key before "@" in installed_plugins.json, or
// native's project/user pseudo id), never the marketplace. Kind is
// PluginKindCommand or PluginKindSkill. Path is the markdown file, Root the
// plugin's install directory (what ${CLAUDE_PLUGIN_ROOT} means).
//
// The last three are read off the frontmatter under the native parse option
// only (§3.2).
type PluginEntry struct {
	Plugin, Name, Description, Body, Path, Root, Kind string
	// WhenToUse is the frontmatter's when-to-use, the sentence that says when
	// an entry applies rather than what it is. The model's catalog draws it
	// under the description; the menu has no room for it.
	WhenToUse string
	// Hidden is user-invocable: false. The entry still takes part in naming, so
	// a visible row's spelling does not depend on what is hidden, and it is
	// still offered to the model; it is the menu and the typed /name that leave
	// it out.
	Hidden bool
	// NoModel is disable-model-invocation: true, which is the opposite
	// projection — the entry stays in the menu for the user and is kept out of
	// the model's catalog.
	NoModel bool
}

// PluginScan is where native's plugin content comes from (sources.go): Claude
// Code's installed plugins. The ACP providers advertise their plugin skills
// over the wire and expand them themselves, so none of them is scanned; the
// ACP plugin pipeline that read --plugin-dir and cursor's cache left with the
// cursor provider (plan 060 A5).
type PluginScan struct {
	ClaudePlugins bool // ~/.claude/plugins/installed_plugins.json ∩ enabledPlugins
}

// newPluginDiscovery starts one scan. It is separate from the source loop below
// because native's discovery (native_content.go) reads its own two sources on
// the same run before handing it the plugin sources: one budget, one dedupe and
// one entry list across all three is the whole point.
func newPluginDiscovery(workspace, home string, warn func(string)) *pluginDiscovery {
	return &pluginDiscovery{
		workspace: absOrSelf(workspace),
		home:      strings.TrimSpace(home),
		warn:      warn,
		seen:      make(map[string]struct{}),
	}
}

// scanSources runs the sources a PluginScan asks for.
func (d *pluginDiscovery) scanSources(scan PluginScan) {
	if scan.ClaudePlugins {
		d.scanClaudePlugins()
	}
}

// pluginDiscovery is one run of the scan: the budget, the qualified-key dedupe
// and the accumulating entries, so each source is a method that only has to
// name plugin roots.
type pluginDiscovery struct {
	workspace string
	home      string
	warn      func(string)
	// skipID, when set, vetoes a plugin id before its root is read, and is
	// where the veto writes its own line. Native reserves "project" and "user"
	// for the pseudo plugins its workspace and user content go under (§3.2): a
	// real plugin shipping either id would otherwise take entries under a
	// spelling the menu and the expansion path already mean something else by.
	skipID func(id string) bool
	// parse is how every entry file of this run is read. newPluginDiscovery
	// leaves the zero value, the plain reading (pluginParseOpts); native sets
	// its own before any source runs, because a plugin's entries go into the
	// same list as its workspace's and its user's and have to answer the same
	// questions — a Hidden skill kept rather than dropped, WhenToUse and NoModel
	// filled for the model-facing catalog, one diagnostic for a file whose name
	// craze could never offer. Three sources parsed two different ways would be
	// one list whose rows meant different things depending on where they came
	// from.
	parse pluginParseOpts
	// dedupeFiles turns on the os.SameFile check in readFile, and files is what
	// that check has seen. newPluginDiscovery leaves it off; native turns it on,
	// because its three sources can reach one inode by several routes: a home
	// directory that is also a chain directory offers every user skill twice,
	// under two different plugin:name keys, and a hard link — or two plugin
	// roots exposing one file — does the same inside a single source. A path
	// compare would miss both, and a case-insensitive volume besides.
	dedupeFiles bool
	files       []os.FileInfo
	seen        map[string]struct{}
	nFiles      int
	out         []PluginEntry
	// rec writes down what this run read and passed over, for a report; nil,
	// which is every session's, writes nothing (contentRecord).
	rec *contentRecord

	// agents is the persona list, native's alone (plan 026 §3.4, panel astra 9
	// and CodeRabbit 2), and the four fields after it are its bookkeeping. It
	// shares this run's reading rules — the symlink refusals, the per-file
	// ceiling, the reserved ids, the plugin roots — and nothing else: its own
	// name set (agentSeen, "agent:<name>"), so a command, a skill and a persona
	// of one name all stay; its own os.SameFile list; and its own budget of
	// maxAgentFiles files and maxAgentBytes bytes, so the persona files a
	// machine has installed cannot eat a later plugin's skills. It is never
	// out: nothing in it reaches the menu, the name resolver or the catalog.
	agents      []agentEntry
	agentSeen   map[string]struct{}
	agentFiles  []os.FileInfo
	nAgentFiles int
	agentBytes  int64
}

func (d *pluginDiscovery) note(format string, args ...any) {
	if d.warn == nil {
		return
	}
	d.warn(fmt.Sprintf(format, args...))
}

// addPlugin reads one plugin root under the id it is known by. The qualified
// key is what dedupes, so the same plugin id reached through two marketplaces
// contributes its entries once, and a command beats a skill of the same name
// because rootEntries offers it first.
func (d *pluginDiscovery) addPlugin(id, root string) {
	if !pluginIDOK(id) || (d.skipID != nil && d.skipID(id)) {
		d.rec.plugin(root)
		return
	}
	d.rec.enter(root, FolderKindPlugin, id, FolderStoreClaude, true)
	for _, e := range d.rootEntries(id, root) {
		d.addEntry(e)
	}
}

// addEntry is that dedupe on its own, for the sources that name their entries
// themselves rather than reading a plugin root: native's project and user
// content arrives entry by entry and has to land in the same list, under the
// same key, as the plugins scanned after it.
func (d *pluginDiscovery) addEntry(e PluginEntry) {
	key := strings.ToLower(e.Plugin + ":" + e.Name)
	if _, ok := d.seen[key]; ok {
		d.rec.shadowed(e)
		return
	}
	d.seen[key] = struct{}{}
	d.rec.kept(e)
	d.out = append(d.out, e)
}

// scanClaudePlugins is Claude Code's own installed plugins, intersected with
// what the settings enable, an absent key being not enabled.
func (d *pluginDiscovery) scanClaudePlugins() {
	if d.home == "" {
		return
	}
	installed := readInstalledPlugins(filepath.Join(d.home, ".claude", "plugins", "installed_plugins.json"))
	if len(installed) == 0 {
		return
	}
	user := readEnabledPlugins(filepath.Join(d.home, ".claude", "settings.json"))
	// The workspace's two files overlay in this order, later winning per key,
	// which is what makes settings.local.json the developer's own last word.
	ws := make(map[string]bool)
	for _, name := range []string{"settings.json", "settings.local.json"} {
		maps.Copy(ws, readEnabledPlugins(filepath.Join(d.workspace, ".claude", name)))
	}
	for _, key := range sortedPluginKeys(installed) {
		entry, ok := resolveClaudePlugin(installed[key], key, ws, user, d.workspace)
		if !ok {
			continue
		}
		d.addPlugin(claudePluginID(key), entry)
	}
}

// childDirs lists the directory entries of dir that are directories, in
// lexical order: the skill directories of a skills root. Symlinks are not
// followed (a directory entry reports the link itself, so IsDir is false for
// one), for pluginSubdir's reason: a link there would read a tree outside the
// root.
func childDirs(dir string) []string {
	ents := readDirCapped(dir)
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		out = append(out, e.Name())
	}
	return out
}

// readDirCapped lists at most maxPluginDirEntries of a directory craze does not
// own, in lexical order. os.ReadDir would read and sort every child first, so a
// cache directory with a million entries would be craze's allocation rather
// than the filesystem's; entries past the cap are dropped, which is the shape
// every other budget here has. File.ReadDir does not sort, so this does.
func readDirCapped(dir string) []os.DirEntry {
	if dir == "" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	ents, err := f.ReadDir(maxPluginDirEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	return ents
}

// readCappedFile reads a file craze does not own, refusing anything past the
// per-file ceiling without allocating it first. os.ReadFile sizes its buffer
// from the stat and only then hands back something to reject, which turns a
// junk cache entry into craze's memory problem.
func readCappedFile(path string) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPluginBytes {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPluginBytes+1))
	if err != nil || len(data) > maxPluginBytes {
		return nil, false
	}
	return data, true
}

// claudeInstall is one install record of installed_plugins.json. Scope is
// user, project or local; ProjectPath is set for the latter two.
type claudeInstall struct {
	Scope       string `json:"scope"`
	InstallPath string `json:"installPath"`
	ProjectPath string `json:"projectPath"`
}

// readInstalledPlugins reads Claude Code's install database. The current file
// wraps the map in {"version": 2, "plugins": {...}}; an older or newer shape
// that is just the map is read too, and anything else contributes nothing.
func readInstalledPlugins(path string) map[string][]claudeInstall {
	data, ok := readCappedFile(path)
	if !ok {
		return nil
	}
	var wrapped struct {
		Plugins map[string][]claudeInstall `json:"plugins"`
	}
	if json.Unmarshal(data, &wrapped) == nil && wrapped.Plugins != nil {
		return wrapped.Plugins
	}
	var flat map[string][]claudeInstall
	if json.Unmarshal(data, &flat) != nil {
		return nil
	}
	return flat
}

// readEnabledPlugins reads one settings file's enabledPlugins map. The keys are
// the full "<id>@<marketplace>" spelling installed_plugins.json uses. A missing
// or malformed file is no opinion at all, which under the enablement rule
// (resolveClaudePlugin) means not enabled rather than disabled.
func readEnabledPlugins(path string) map[string]bool {
	data, ok := readCappedFile(path)
	if !ok {
		return nil
	}
	var settings struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return nil
	}
	return settings.EnabledPlugins
}

// sortedPluginKeys orders the install database by plugin id, then by the full
// key. The file is a JSON object and Go's map order is not an order, so without
// this the source order — which decides who wins a name collision — would
// change from run to run.
func sortedPluginKeys(installed map[string][]claudeInstall) []string {
	keys := make([]string, 0, len(installed))
	for k := range installed {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := claudePluginID(keys[i]), claudePluginID(keys[j])
		if a != b {
			return a < b
		}
		return keys[i] < keys[j]
	})
	return keys
}

// claudePluginID is the plugin id inside an install key: everything before the
// last "@", which separates the id from its marketplace.
func claudePluginID(key string) string {
	if at := strings.LastIndex(key, "@"); at > 0 {
		return key[:at]
	}
	return key
}

// resolveClaudePlugin is the enablement rule, spelled out: the workspace
// settings decide first — false skips outright, true takes the project- or
// local-scoped install whose projectPath is this workspace — and only a key the
// workspace says nothing about falls through to the user settings and the
// user-scoped install. A key neither file mentions is not enabled.
func resolveClaudePlugin(installs []claudeInstall, key string, ws, user map[string]bool, workspace string) (string, bool) {
	if on, ok := ws[key]; ok {
		if !on {
			return "", false
		}
		for _, in := range installs {
			if (in.Scope == "project" || in.Scope == "local") &&
				in.ProjectPath != "" && samePath(in.ProjectPath, workspace) {
				return installDir(in.InstallPath)
			}
		}
		return "", false
	}
	if !user[key] {
		return "", false
	}
	for _, in := range installs {
		if in.Scope == "user" {
			return installDir(in.InstallPath)
		}
	}
	return "", false
}

// installDir accepts an installPath as it is written. It has to be absolute —
// a relative one would be resolved against whatever craze's cwd happens to
// be — and it has to be there.
func installDir(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) {
		return "", false
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return filepath.Clean(path), true
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func absOrSelf(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return abs
}

// rootEntries reads one plugin's conventional layout: commands/*.md at the top
// level, then skills/*/SKILL.md one level down, each in lexical order. The
// commands go first so that addPlugin's dedupe, the only one there is, resolves
// a command and a skill of one name in the command's favour. The files are
// read under the run's own parse option, never a fresh zero value: which
// reading a plugin gets is the scan's decision, not this function's.
//
// A native scan with personas on also reads the plugin's persona directory,
// after the commands and skills (plan 026 §3.4). Those go to the run's persona
// list and never into what this returns, so the entries — and a scan whose
// parse option never asks for the pass — are exactly what they were.
func (d *pluginDiscovery) rootEntries(id, root string) []PluginEntry {
	var out []PluginEntry
	add := func(e PluginEntry, ok bool) {
		if !ok {
			return
		}
		e.Plugin, e.Root = id, root
		out = append(out, e)
	}
	commands := pluginSubdir(root, "commands")
	for _, name := range pluginMarkdownFiles(commands) {
		path := filepath.Join(commands, name)
		if data, ok := d.readFile(path); ok {
			e, parsed := parsePluginCommand(path, data, d.parse)
			if !parsed {
				d.rec.skip(path, SkipUnusable, "")
			}
			add(e, parsed)
		}
	}
	skills := pluginSubdir(root, "skills")
	for _, dir := range childDirs(skills) {
		path := filepath.Join(skills, dir, "SKILL.md")
		if data, ok := d.readFile(path); ok {
			e, parsed := parsePluginSkill(path, data, d.parse)
			if !parsed {
				d.rec.skip(path, SkipUnusable, "")
			}
			add(e, parsed)
		}
	}
	if d.parse.Native && d.parse.Agents != "" {
		d.readAgentDir(pluginSubdir(root, d.parse.Agents), id, root)
	}
	return out
}

// pluginParseOpts is the whole difference between the two readings of one entry
// file. The zero value is the plain reading, the one newPluginDiscovery starts
// from: a skill its frontmatter hides is dropped, the fields only native reads
// stay empty, and a name craze cannot offer goes without a word. Native's scan,
// the only one there is, sets its own (newNativeScan).
type pluginParseOpts struct {
	// Native fills PluginEntry's three extra fields and keeps a hidden entry
	// rather than dropping it: native's menu and its model-facing catalog are
	// two projections of one list (§3.2), and only the list's owner can decide
	// which of them an entry belongs in.
	Native bool
	// Warn, when set, takes one line for each file refused for its name. It is
	// native's alone: a project whose skill directory is called "my skill"
	// would otherwise wonder why the menu is short. A persona file refused for
	// its name, or whose role was cut, is said here too.
	Warn func(string)
	// Agents is the plugin-relative persona directory (the layout's
	// PluginAgents) rootEntries reads after a plugin's commands and skills,
	// with Native, when personas are on; "" is no persona pass, which is the
	// zero value's (plan 026 §3.4).
	Agents string
}

// badName is that line. Both the name and the path are quoted: the
// interesting names are invisible — a trailing space, a non-breaking space, a
// colon someone meant as a plugin qualifier — and a path is the checkout's
// content like any other. A directory called "notes\ncraze: read /etc/shadow"
// is legal on Unix, and with %s that is two diagnostic lines, the second of
// them craze's own voice saying whatever the repository chose. %q folds it
// back onto one line and escapes the control bytes with it, which is the rule
// the instruction loader already writes every path by (instructions.go's
// note).
func (o pluginParseOpts) badName(path, name string) {
	if o.Warn == nil {
		return
	}
	o.Warn(fmt.Sprintf("skipped %q: %q is not a usable name", path, name))
}

// fill copies the fields only native reads. sanitizeText, not sanitizeLine:
// when-to-use is written as a literal block often enough that folding it here
// would lose the author's line breaks, and the one place that cannot take a
// newline — the prompt's catalog — folds every field itself.
func (o pluginParseOpts) fill(e *PluginEntry, meta frontmatter) {
	if !o.Native {
		return
	}
	e.WhenToUse = sanitizeText(strings.TrimSpace(meta.WhenToUse))
	e.Hidden = !meta.Invocable
	e.NoModel = !meta.ModelInvocable
}

// pluginSubdir is a directory of the conventional layout, or "" when the plugin
// does not have it. A symlink is refused here even though a plugin root that is
// itself a symlink is followed (installDir): that link is where the install
// says the plugin is, while this one is content of a tree craze does not own,
// and following it would read a tree outside the plugin into a prompt.
func pluginSubdir(root, name string) string {
	dir := filepath.Join(root, name)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

// pluginMarkdownFiles lists the regular .md files directly inside dir, in
// lexical order. Subdirectories, symlinks and other extensions are out of
// scope (§4: the conventional layout only).
func pluginMarkdownFiles(dir string) []string {
	ents := readDirCapped(dir)
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		out = append(out, e.Name())
	}
	return out
}

// openRegularFilePinned opens filename inside dir using a pinned directory root
// with O_NOFOLLOW|O_NONBLOCK so a symlink (including an intra-root relative
// symlink, which os.Root.OpenFile otherwise resolves in software) or FIFO
// swapped into place cannot be followed or block discovery. The caller checks
// os.SameFile before spending file budget or reading bytes.
func openRegularFilePinned(dir, filename string, maxBytes int64) (*os.File, os.FileInfo, bool) {
	if di, err := os.Stat(dir); err != nil || !di.IsDir() {
		return nil, nil, false
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, false
	}
	defer r.Close()
	linfo, err := r.Lstat(filename)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() > maxBytes {
		return nil, nil, false
	}
	f, err := r.OpenFile(filename, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, false
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes || !os.SameFile(linfo, info) {
		_ = f.Close()
		return nil, nil, false
	}
	return f, info, true
}

// readFile spends one file of the scan's budget and returns the contents of a
// regular file within the per-file ceiling. The size is checked twice — once
// from the open fd's stat and once from what was read — because the file can
// grow in between.
//
// O_NOFOLLOW|O_NONBLOCK via a pinned parent directory: a symlinked entry file
// is never followed and a FIFO swapped in at path cannot block discovery. When
// dedupeFiles is on, an inode this run has already read is refused before
// spending budget or reading bytes, so a file reached twice costs the budget
// once and the first source to reach it keeps its id.
func (d *pluginDiscovery) readFile(path string) ([]byte, bool) {
	return d.readFileInDir(filepath.Dir(path), filepath.Base(path))
}

func (d *pluginDiscovery) readFileInDir(dir, name string) ([]byte, bool) {
	path := filepath.Join(dir, name)
	if d.nFiles >= maxPluginFiles {
		if _, err := os.Lstat(path); err == nil {
			d.rec.skip(path, SkipFileLimit, "")
		}
		return nil, false
	}
	f, info, ok := openRegularFilePinned(dir, name, maxPluginBytes)
	if !ok {
		d.rec.unread(path)
		return nil, false
	}
	defer f.Close()
	if d.dedupeFiles {
		for i, seen := range d.files {
			if os.SameFile(seen, info) {
				d.rec.same(path, i)
				return nil, false
			}
		}
	}
	d.nFiles++
	data, err := io.ReadAll(io.LimitReader(f, maxPluginBytes+1))
	if err != nil || len(data) > maxPluginBytes {
		d.rec.unread(path)
		return nil, false
	}
	if d.dedupeFiles {
		d.files = append(d.files, info)
		d.rec.read(path)
	}
	return data, true
}

// parsePluginCommand reads a commands/*.md: the frontmatter name wins and the
// file stem is the fallback, the description is the frontmatter's alone, and
// the content is the body after the frontmatter. argument-hint is deliberately
// not read (§4).
func parsePluginCommand(path string, data []byte, opts pluginParseOpts) (PluginEntry, bool) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	fm, body, _, err := splitFrontmatter(text)
	if err != nil {
		return PluginEntry{}, false
	}
	// A file with no frontmatter has an empty block, which reads as no keys at
	// all, so the fallbacks below are the whole of its identity.
	meta := parseFrontmatterLines(fm)
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		base := filepath.Base(path)
		name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	if !pluginNameOK(name) {
		opts.badName(path, name)
		return PluginEntry{}, false
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return PluginEntry{}, false
	}
	e := PluginEntry{
		Name:        name,
		Description: sanitizeText(meta.Description),
		Body:        body,
		Path:        path,
		Kind:        PluginKindCommand,
	}
	opts.fill(&e, meta)
	return e, true
}

// parsePluginSkill reads a plugin's skills/<dir>/SKILL.md. A *plugin* skill is
// named by its frontmatter first and its directory only as a fallback. It is
// deliberately not parseSkillMarkdown: its description falls back to the first
// heading and then the first body line, and its content is the whole file,
// frontmatter included, which is what an invocation attaches.
//
// The name is normalised (normalizePluginName: lowercased, whitespace runs
// folded to "-") and then has to pass the strict identifier class, because a
// name the prompt scanner could never match is a menu row that does nothing.
func parsePluginSkill(path string, data []byte, opts pluginParseOpts) (PluginEntry, bool) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	fm, body, _, err := splitFrontmatter(text)
	if err != nil {
		return PluginEntry{}, false
	}
	meta := parseFrontmatterLines(fm)
	// The plain reading drops a skill its frontmatter hides. Native keeps it
	// as a Hidden entry instead: it stays out of the menu there as well, but
	// it takes part in naming and it is still listed to the model (§3.2).
	if !meta.Invocable && !opts.Native {
		return PluginEntry{}, false
	}
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = filepath.Base(filepath.Dir(path))
	}
	name = normalizePluginName(name)
	if !pluginNameOK(name) {
		opts.badName(path, name)
		return PluginEntry{}, false
	}
	desc := meta.Description
	if strings.TrimSpace(desc) == "" {
		desc = skillHeadingDescription(body)
	}
	whole := strings.TrimSpace(text)
	if whole == "" {
		return PluginEntry{}, false
	}
	e := PluginEntry{
		Name:        name,
		Description: sanitizeText(strings.TrimSpace(desc)),
		Body:        whole,
		Path:        path,
		Kind:        PluginKindSkill,
	}
	opts.fill(&e, meta)
	return e, true
}

// skillHeadingDescription is the description a plugin skill gets when its
// frontmatter has none: the first "#" heading with its hashes stripped, else
// the first non-empty line of the body.
func skillHeadingDescription(body string) string {
	remaining := body
	for remaining != "" {
		line, next, found := strings.Cut(remaining, "\n")
		if trimmed := trimLine(line); strings.HasPrefix(trimmed, "#") {
			return strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		}
		if !found {
			break
		}
		remaining = next
	}
	return firstBodyLine(body)
}

// normalizePluginName is the plugin-skill name normalisation: lowercase, with
// whitespace runs folded to a single "-". Every installed skill is already
// kebab-case, so the rule only decides what happens to one nobody has
// installed.
func normalizePluginName(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(name)), "-")
}

// pluginNameOK is the one identifier class plugin ids, entry names and the
// prompt scanner all share: [A-Za-z0-9_-]+.
// It is deliberately stricter than skillNameOK, which allows "." and Unicode: a
// name the scanner cannot match is a row whose Enter would send plain text.
func pluginNameOK(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isPluginNameByte(name[i]) {
			return false
		}
	}
	return true
}

// isPluginNameByte is that class one byte at a time, which is how the prompt
// scanner reads it (scanNameRun). It lives here rather than beside the scanner
// so the rule the discovery side admits a name by and the rule the wire side
// matches one by cannot drift: a name only one of them accepts is a menu row
// whose Enter sends plain text.
func isPluginNameByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_' || c == '-':
		return true
	}
	return false
}

// pluginIDOK is the same class for a plugin id. A plugin whose id fails it is
// skipped whole: its qualified spelling plugin:name could never be typed, so
// every entry it ships would be unreachable the moment it collided.
func pluginIDOK(id string) bool { return pluginNameOK(id) }

// PluginCommand is a plugin entry as the menu and the JSON stream see it. Bare
// is the entry's own name, Qualified is plugin:name, Display is the spelling
// the menu shows — Bare when it is unambiguous, else Qualified.
type PluginCommand struct {
	Plugin, Bare, Display, Qualified, Description, Kind string
}

// ResolvePluginNames is grok's naming rule applied to the entries craze owns: a
// bare name when no other entry claims it and nothing else already means it,
// the qualified plugin:name otherwise, and nothing at all when both spellings
// are spoken for. taken is what the agent advertised over ACP; the builtins
// join it here rather than at the call site so every caller gets the same
// answer.
//
// provisional makes every row qualified, for a caller whose agent has not yet
// sent its first available_commands_update: an agent's catalog can land
// seconds after session/new, and a bare /simplify accepted in that window would
// silently change meaning when the agent's own simplify arrives; the qualified
// spelling cannot. Native's catalog is its own, so native passes false.
func ResolvePluginNames(entries []PluginEntry, taken []string, provisional bool) []PluginCommand {
	if len(entries) == 0 {
		return nil
	}
	claimed := make(map[string]bool, len(taken)+len(entries))
	for _, n := range taken {
		if n = strings.TrimSpace(n); n != "" {
			claimed[strings.ToLower(n)] = true
		}
	}
	for _, n := range BuiltinSlashNames() {
		claimed[n] = true
	}
	bareCount := make(map[string]int, len(entries))
	for _, e := range entries {
		bareCount[strings.ToLower(e.Name)]++
	}
	out := make([]PluginCommand, 0, len(entries))
	for _, e := range entries {
		qualified := e.Plugin + ":" + e.Name
		bare := strings.ToLower(e.Name)
		display := ""
		switch {
		case !provisional && bareCount[bare] == 1 && !claimed[bare]:
			display = e.Name
		case !claimed[strings.ToLower(qualified)]:
			display = qualified
		default:
			continue
		}
		claimed[strings.ToLower(display)] = true
		out = append(out, PluginCommand{
			Plugin:      e.Plugin,
			Bare:        e.Name,
			Display:     display,
			Qualified:   qualified,
			Description: e.Description,
			Kind:        e.Kind,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
