package agent

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/charliek/craze/internal/harness"
	"github.com/charliek/craze/internal/harness/modeltable"
)

// What a native session reads off disk before its harness opens, and what it
// hands the harness to freeze into the system prompt (plan 022 §3.4). The scan
// itself is native_content.go's and the instruction loader is instructions.go's;
// this file is the wiring — the catalog projection, the toggles that decide
// which sources are read at all, and the provenance note that says afterwards
// what was read.

// maxNativePromptBytes is the size of frozen prompt above which a session says
// so on its diagnostics lane (§3.4, R1). It is not a cap: the renderer's own
// budgets are the cap, and they sum to more than this. It is the point at
// which the owner should know, because the prompt goes out with *every*
// request of the session and there is no compaction until H7 — 64 KiB of it is
// roughly 16k tokens on every turn.
const maxNativePromptBytes = 64 << 10

// nativeCompactName is the one command a native session advertises (plan 028
// §3.12, PD15): /compact [focus], which summarizes the conversation so far to
// free context. It is the harness's own and never a model turn: the prompt
// path intercepts it (nativeCompact) and runs harness.Session.Compact.
const nativeCompactName = "compact"

// nativeCommands is the command catalog a native session advertises, in
// Snapshot.Commands and in both install deltas (P21): a fresh slice per call,
// because a snapshot hands its commands out.
func nativeCommands() []CommandInfo {
	return []CommandInfo{{
		Name:        nativeCompactName,
		Description: "Summarize the conversation so far to free context; /compact <what to keep>",
	}}
}

// nativeCommandNames is nativeCommands' names: what ResolvePluginNames treats
// as taken, so a plugin's own compact is offered qualified and never shadows
// it.
func nativeCommandNames() []string {
	cmds := nativeCommands()
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = c.Name
	}
	return names
}

// nativeCompact reads a prompt as /compact: exactly `/compact`, or `/compact`
// then whitespace and the focus — what the person asks the summary to keep
// (plan 028 §3.12). command is the line as typed, trimmed, which the
// compaction entry records so a replay shows the row (P10). A shell-context
// block in front of it is not part of it (SplitShellContext): the command's
// output it carries was for a question to the model, and a /compact asks the
// model nothing. Anything else — /compactor, /Compact, text before it — is
// not the command, and goes to the model as any prompt does.
func nativeCompact(text string) (focus, command string, ok bool) {
	_, text = SplitShellContext(text)
	line := strings.TrimSpace(text)
	rest, found := strings.CutPrefix(line, "/"+nativeCompactName)
	if !found {
		return "", "", false
	}
	if rest != "" && !strings.ContainsAny(rest[:1], " \t\r\n") {
		return "", "", false
	}
	return strings.TrimSpace(rest), line, true
}

// ClaudeCompat is craze's [compat.claude] table as a session carries it: which
// classes of Claude's content this session reads at all.
//
// Every key of that table defaults to true and only a literal `false` removes
// anything (§3.5), so what a session needs to carry is the set the user turned
// *off* — which makes the zero value, and therefore an absent table, a missing
// key and every construction site that does not mention it, craze's default:
// everything on. A struct of positive fields would make the zero value "read
// nothing", and the next caller to build an Options without thinking about it
// would silently drop the user's own instructions out of the prompt.
type ClaudeCompat struct {
	// NoInstructions removes every instruction document, rules included: it is
	// the whole of the prompt's first section. NoRules removes only the rule
	// files, at the user root and at every chain directory, and leaves
	// CLAUDE.md and its companions in place.
	NoInstructions bool
	NoRules        bool
	// NoSkills and NoCommands remove this project's and this user's own
	// entries of that kind — from the menu and from the model's catalog alike,
	// because the two are projections of one discovered list. A plugin's
	// skills and commands are not theirs to remove: NoPlugins governs those,
	// whichever kind they are, since enabling a plugin was one decision about
	// everything it ships.
	NoSkills   bool
	NoCommands bool
	NoPlugins  bool
	// NoAgents removes every persona, from all three of their sources — the
	// workspace chain's, the user's and every plugin's (plan 026 §3.4). Unlike
	// NoSkills and NoCommands it reaches into the plugins: the owner's switch
	// for personas is one switch over sub-agent types wherever they come from.
	// NoPlugins removes a plugin's personas as well, with everything else a
	// plugin ships. Neither changes the menu or the prompt, which personas
	// never reach; they change the types the agent tool offers.
	NoAgents bool
}

// sources is src with the classes this table turns off taken out of it, which
// is the whole of how five of the six toggles are implemented: contentSources
// already carries "where content lives" as data (§3.1), so removing a class is
// removing its name from the layout rather than threading a flag down into
// every loop that reads one. A loader asked for a directory called "" finds
// nothing (nativeSubdir, readRules), so each of these is exactly one class
// less and nothing else. NoAgents clears the sources' one persona flag instead
// of three names, because it has to reach the plugin pass as well (plan 026
// §3.4).
//
// NoInstructions is not here: it removes the loader's whole output rather than
// one of its inputs, and loadNativeContent simply does not call it.
func (c ClaudeCompat) sources(src contentSources) contentSources {
	if c.NoRules {
		src.Layout.Rules, src.Layout.UserRules = "", ""
	}
	if c.NoSkills {
		src.Layout.SkillRoots, src.Layout.UserSkills = nil, ""
	}
	if c.NoCommands {
		src.Layout.Commands, src.Layout.UserCommands = "", ""
	}
	if c.NoPlugins {
		// The zero scan reads no plugin source (PluginScan). It takes the
		// plugins' personas with it: their pass runs inside the plugin scan
		// (rootEntries).
		src.Plugins = PluginScan{}
	}
	if c.NoAgents {
		// The one flag over all three persona sources (contentSources.Personas),
		// the plugin pass included — not the layout's names, which would leave
		// the plugin pass to NoPlugins.
		src.Personas = false
	}
	return src
}

// nativeLoad is everything one session resolved from disk: the entries
// discovery found, hidden ones included; the name each of them resolved to;
// and the extras the harness freezes into the system prompt.
//
// It exists because of an ordering the prompt imposes. The prompt is frozen
// inside harness.Open and can never be added to afterwards (D-30), so every
// file that goes into it has to have been read *before* Open — while the menu,
// the expansion lookup and the redaction of what they carry all need the
// session Open returns. So the reading happens first, in one place, and what
// comes back is assigned to the session afterwards.
type nativeLoad struct {
	entries []PluginEntry
	// rows is ResolvePluginNames over entries, and there is deliberately only
	// one call to it: the catalog's Name is the menu's Display because it is
	// the same row, not because two runs of the resolver agree.
	rows   []PluginCommand
	extras harness.PromptExtras
	// off is what the overrides table turned off (SkillOverrides.apply): in
	// neither list above, and kept only so a turn that names one can say so.
	off []offSkill
	// personas are the sub-agent types the scan found, mapped for the harness
	// (nativePersonas, plan 026 §3.4). They are a list of their own, read by the
	// same run and never part of entries, rows or extras: the menu and the
	// frozen prompt do not change with them.
	personas []harness.Persona
}

// loadNativeContent is that reading: the scan, the names, the instruction
// documents and the catalog, under the toggles and then the per-entry states
// of o ([skills.overrides]). keys are the provider keys a
// catalog row's path may not hold; warn is craze's own diagnostics lane.
//
// Like everything it calls it is a pure function of src, the toggles and what
// is on disk: no lock, no session state, no failure. A caller runs it before
// the session exists.
func loadNativeContent(src contentSources, c ClaudeCompat, o SkillOverrides, keys []string, warn func(string)) nativeLoad {
	src = c.sources(src)
	content := nativeLoad{}
	entries, agents := discoverNativeContent(src, warn)
	content.entries = entries
	// taken is the one command native advertises, /compact (plan 028 §3.12;
	// ResolvePluginNames adds craze's builtins itself), and provisional is
	// false because there is no catalog still to arrive that could rename a
	// row (§3.2).
	content.rows = ResolvePluginNames(content.entries, nativeCommandNames(), false)
	// The table's states, over the names just resolved and never before them
	// (SkillOverrides.apply).
	content.entries, content.rows, content.off = o.apply(content.entries, content.rows)
	// The key gate, once, over the resolved list and before either projection
	// is taken from it.
	content.entries, content.rows = dropKeyBearing(content.entries, content.rows, keys, warn)
	// The personas the same run read, mapped and gated apart from the entries:
	// nothing below reads them, so the catalog is what it would be without them.
	content.personas = nativePersonas(agents, keys, warn)
	if !c.NoInstructions {
		content.extras.Instructions = loadInstructions(src, warn)
	}
	content.extras.Catalog = nativeCatalog(content.entries, content.rows)
	return content
}

// dropKeyBearing is the one gate a provider key in an *identity* gets: the
// entry goes, whole, from both projections of the list (§3.4, A8).
//
// Redaction is the answer everywhere a key sits in text craze is quoting — a
// description, a when-to-use, a body, a document. It is no answer at all when
// the key is what names the thing or says where it lives. X13 pins that a
// row's Name is never redacted, because it has to keep matching what the user
// types and what the lookup is keyed by; this is the complement of that rule
// rather than an exception to it. A name redacted to a marker answers to
// nothing anybody could type, a path redacted to a marker opens no file, and a
// plugin id redacted to a marker qualifies nothing — so an entry whose
// identity or location holds a key cannot be shown at all, in either
// projection, and cannot be left half-shown in one of them.
//
// Half-shown is what made this a bug rather than a theory. The catalog dropped
// a row whose *path* held a key and Snapshot.Plugins kept it; a plugin whose
// *id* is a key put that id in the EventCommand of a /name the user typed
// without ever seeing it, losslessly journaled and printed by --json; and an
// entry whose frontmatter name is a key was redacted to a marker in the
// catalog while the menu drew it raw — so the two projections disagreed about
// what a row is called, which is the one thing "one resolved list" exists to
// prevent.
//
// Every field either projection draws an identity or a location from is
// tested: the entry's Plugin, Name, Path and Root, and the row's Plugin, Bare,
// Display and Qualified. The row's three spellings are tested although they
// are built out of the entry's two, because the join makes bytes neither of
// them had: a key of "k:d" is in neither plugin "pack" nor name "deploy" and
// is in the "pack:deploy" they qualify to.
//
// Naming is not run again over what is left. A suppressed entry may have been
// what forced another row to its qualified spelling, and re-resolving would
// make a visible row's name depend on the presence of a row nobody can see —
// the same reason §3.2 runs naming over the hidden entries too.
//
// One line per suppressed entry, through warn, which redacts (contentWarn):
// the name in that line usually contains the key, which is the whole point of
// the entry going.
func dropKeyBearing(entries []PluginEntry, rows []PluginCommand, keys []string, warn func(string)) ([]PluginEntry, []PluginCommand) {
	if len(keys) == 0 {
		return entries, rows
	}
	if warn == nil {
		warn = func(string) {}
	}
	holds := func(fields ...string) bool {
		for _, f := range fields {
			if holdsNativeKey(f, keys) {
				return true
			}
		}
		return false
	}
	// Keyed by the qualified spelling, which is the one name an entry and its
	// row always share, lowercased as every other lookup over these is.
	drop := make(map[string]bool)
	for _, e := range entries {
		if holds(e.Plugin, e.Name, e.Path, e.Root, e.Plugin+":"+e.Name) {
			drop[strings.ToLower(e.Plugin+":"+e.Name)] = true
		}
	}
	for _, r := range rows {
		if holds(r.Plugin, r.Bare, r.Display, r.Qualified) {
			drop[strings.ToLower(r.Qualified)] = true
		}
	}
	if len(drop) == 0 {
		return entries, rows
	}
	keptRows := make([]PluginCommand, 0, len(rows))
	// The name a suppressed entry is announced by: the menu's spelling where
	// it had a row, since that is what the user would have typed, and the
	// qualified one where it had none.
	named := make(map[string]string, len(rows))
	for _, r := range rows {
		if key := strings.ToLower(r.Qualified); drop[key] {
			named[key] = r.Display
			continue
		}
		keptRows = append(keptRows, r)
	}
	keptEntries := make([]PluginEntry, 0, len(entries))
	for _, e := range entries {
		key := strings.ToLower(e.Plugin + ":" + e.Name)
		if !drop[key] {
			keptEntries = append(keptEntries, e)
			continue
		}
		name := e.Plugin + ":" + e.Name
		if shown, ok := named[key]; ok {
			name = shown
		}
		warn(fmt.Sprintf("%q not offered: its name, its plugin id, its path or its root contains a configured provider key", name))
	}
	if len(keptEntries) == 0 {
		keptEntries = nil
	}
	if len(keptRows) == 0 {
		keptRows = nil
	}
	return keptEntries, keptRows
}

// nativeCatalog is the model's projection of that one resolved list, in the
// menu's order: what the model is told exists and where to read it.
//
// It is the second of §3.2's two projections, and it is not the menu's. A
// Hidden entry — user-invocable: false — is out of the menu and unexpandable
// and is *in* here: its author said the user does not invoke it, not that the
// model may not use it. A NoModel entry — disable-model-invocation — is the
// exact opposite and is in the menu only. An entry with no description is left
// out, because a row's whole value to the model is a name it can resolve to a
// file, and a name with nothing said about it is one the model cannot choose
// between. §3.4 words that rule as "a frontmatter description": the test here
// is a description at all, because a skill without one is given one from its
// own first heading (parsePluginSkill) and nothing on a PluginEntry records
// which of the two it was. Telling them apart would mean a new PluginEntry
// field just to drop a row that does say what it is for.
//
// Root is filled for a plugin's entries alone: it is what a plugin's own file
// expands ${CLAUDE_PLUGIN_ROOT} to, and the pseudo ids' roots — this
// project's chain directory, the user's own root — are not that. The renderer
// drops a Root that is not an absolute clean path anyway, so this is about not
// telling the model something that is true of another kind of entry.
//
// A row whose path or name holds a provider key never reaches here: the gate
// over the resolved list (dropKeyBearing) has already taken the whole entry
// out of both projections, which is why this walk has nothing to say about
// keys.
func nativeCatalog(entries []PluginEntry, rows []PluginCommand) []harness.CatalogRow {
	if len(rows) == 0 {
		return nil
	}
	byKey := make(map[string]PluginEntry, len(entries))
	for _, e := range entries {
		byKey[strings.ToLower(e.Plugin+":"+e.Name)] = e
	}
	out := make([]harness.CatalogRow, 0, len(rows))
	for _, r := range rows {
		e, ok := byKey[strings.ToLower(r.Qualified)]
		// Unreachable: every row was resolved from one of these entries. The
		// guard is here because the alternative to skipping is a row whose
		// path came from nowhere.
		if !ok || e.NoModel || strings.TrimSpace(e.Description) == "" {
			continue
		}
		row := harness.CatalogRow{
			Name:        r.Display,
			Kind:        e.Kind,
			Description: e.Description,
			WhenToUse:   e.WhenToUse,
			Path:        e.Path,
		}
		if !nativePseudoID(e.Plugin) {
			row.Root = e.Root
		}
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// nativePseudoID reports that an entry came from one of native's own two
// sources rather than from a plugin.
func nativePseudoID(id string) bool {
	switch strings.ToLower(id) {
	case nativeProjectID, nativeUserID:
		return true
	}
	return false
}

// redactNativeRows runs the session's redactor over the one field of a menu row
// that is text rather than a name: the description, which a skill with no
// frontmatter description takes from its own body (X13). The names are left
// alone for redactNativeEntries' reason — a redacted name is a row that answers
// to nothing the user could type — and a row whose name does hold a key is not
// here to be redacted at all: it was dropped with its entry (dropKeyBearing).
//
// It exists because the rows are resolved before Open, which is where the
// redactor comes from: the catalog has to carry the menu's names into the
// prompt, and the prompt is frozen inside Open. The harness redacts the
// catalog's own copy of these strings as it freezes them; this is the copy the
// menu, the snapshot and the journal see.
func redactNativeRows(rows []PluginCommand, redact func(string) string) []PluginCommand {
	if redact == nil {
		return rows
	}
	for i := range rows {
		rows[i].Description = redact(rows[i].Description)
	}
	return rows
}

// nativeTableKeys is every provider key the model table knows of, which is the
// set harness.Open will build this session's redactor from (openTools). The
// adapter needs them one step earlier than the session exists: a catalog row
// whose path holds one has to be dropped before the prompt is frozen, and
// after Open the prompt cannot be changed.
//
// A table whose keys Open will refuse (an inline one too short to redact, in a
// table built in memory) comes back
// empty rather than as an error: Open is called within a few lines and reports
// it properly, and a second phrasing of the same refusal here would be one
// more place for it to be phrased differently.
func nativeTableKeys(table *modeltable.Table, getenv func(string) string) []string {
	if table == nil {
		return nil
	}
	secrets, err := table.Keys(getenv)
	if err != nil {
		return nil
	}
	keys := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if v := s.Reveal(); v != "" {
			keys = append(keys, v)
		}
	}
	return keys
}

// holdsNativeKey reports whether text contains any of keys (harness's
// holdsAKey, which craze may not import from here).
func holdsNativeKey(text string, keys []string) bool {
	for _, k := range keys {
		if strings.Contains(text, k) {
			return true
		}
	}
	return false
}

// promptSourceLine is one element of a prompt_sources class: the SHA-256 of
// what that source put into the prompt, how many bytes of it there were, and
// the file it came from. Three fields on one line rather than three fields of
// their own, because DiagNote takes scalars and []string and collapses a note
// past 64 fields (internal/journal's format.go) — a session with thirty
// commands would otherwise lose the whole note to that rule.
//
// The digest is of what craze contributed, not of the file: an instruction
// document arrives with its imports already inlined, and a catalog row is a
// few fields out of a file the model has not been sent. A reader comparing two
// sessions wants to know whether what went into the prompt changed, which is
// the same question either way.
func promptSourceLine(text, path string) string {
	return fmt.Sprintf("%x %d %s", sha256.Sum256([]byte(text)), len(text), path)
}

// promptSources is the two classes of the prompt_sources note, each element
// through redact. The catalog's digest is over the row's own fields in a fixed
// order, which is everything of it that reaches the model; the separator is a
// newline so no two fields can run together into one digest.
//
// Both slices are allocated even when empty, so the note says "craze looked
// and found nothing" as [] rather than as null.
func promptSources(x harness.PromptExtras, redact func(string) string) (instructions, catalog []string) {
	if redact == nil {
		redact = func(s string) string { return s }
	}
	instructions = make([]string, 0, len(x.Instructions))
	for _, d := range x.Instructions {
		instructions = append(instructions, redact(promptSourceLine(d.Text, d.Path)))
	}
	catalog = make([]string, 0, len(x.Catalog))
	for _, r := range x.Catalog {
		fields := strings.Join([]string{r.Name, r.Kind, r.Description, r.WhenToUse, r.Root}, "\n")
		catalog = append(catalog, redact(promptSourceLine(fields, r.Path)))
	}
	return instructions, catalog
}
