package agent

import (
	"maps"
	"strings"
)

// SkillState is what craze's [skills.overrides] table says about one skill or
// command: whether the model may pick it, and whether it is there at all.
type SkillState string

const (
	// SkillAuto leaves an entry as its own file wrote it, which is what an
	// entry the table does not name gets. It is a value of its own so that one
	// source can be kept on when its bare name is off.
	SkillAuto SkillState = "auto"
	// SkillManual keeps an entry in the menu and out of the model's list: it
	// runs when its name is typed and only then.
	SkillManual SkillState = "manual"
	// SkillOff removes an entry from both.
	SkillOff SkillState = "off"
)

// SkillStates are the three, in the order they are listed to a user.
func SkillStates() []SkillState { return []SkillState{SkillAuto, SkillManual, SkillOff} }

// ParseSkillState is s as a state, exactly as the table spells it.
func ParseSkillState(s string) (SkillState, bool) {
	for _, st := range SkillStates() {
		if s == string(st) {
			return st, true
		}
	}
	return "", false
}

// SkillOverrides is the [skills.overrides] table as a session carries it: a
// name to a state, the names folded by SkillOverrideKey. A bare name covers
// this project's entry and the user's own; plugin:name, project:name and
// user:name cover one source's. A plugin's entry answers to its full name
// alone, so a bare name never reaches into a plugin.
//
// The table only takes away. There is no state that puts an entry its own file
// keeps from the model (disable-model-invocation) in front of it, nor one the
// file hides from the menu (user-invocable: false) into it.
type SkillOverrides map[string]SkillState

// SkillOverrideKey is how a name is compared: as the menu compares it, without
// case.
func SkillOverrideKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// With is the table with name set to state, in a table of its own: what o would
// be once the setting is saved. Auto is written out, which for a name with no
// other line comes to the same as no line.
func (o SkillOverrides) With(name string, state SkillState) SkillOverrides {
	out := make(SkillOverrides, len(o)+1)
	maps.Copy(out, o)
	out[SkillOverrideKey(name)] = state
	return out
}

// For is the state the table gives name where nothing else does: its own line's,
// or for this project's and the user's full names the bare name's.
func (o SkillOverrides) For(name string) SkillState {
	source, bare, full := strings.Cut(name, ":")
	if !full {
		source, bare = nativeUserID, name
	}
	st, _ := o.state(PluginEntry{Plugin: source, Name: bare})
	if st == "" {
		return SkillAuto
	}
	return st
}

// state is what the table says about e, and the key that said it: "" and "" for
// an entry it does not name. The full name is asked first, so a bare name's
// state can be undone for one source.
func (o SkillOverrides) state(e PluginEntry) (SkillState, string) {
	full := SkillOverrideKey(e.Plugin + ":" + e.Name)
	if st, ok := o[full]; ok {
		return st, full
	}
	if nativePseudoID(e.Plugin) {
		bare := SkillOverrideKey(e.Name)
		if st, ok := o[bare]; ok {
			return st, bare
		}
	}
	return "", ""
}

// offSkill is an entry the table turned off, kept so a session can say why a
// name the user knows does nothing: the entry and its row are what the
// reference would have resolved to, and key is the line of the table that
// turned it off.
type offSkill struct {
	entry PluginEntry
	row   PluginCommand
	key   string
}

// apply is the resolved list with the table over it: an entry that is off
// leaves both projections, and one that is manual leaves the model's
// (nativeCatalog reads NoModel).
//
// It runs over names already resolved, never before: naming an entry looks at
// every other, so removing one first would rename the rest. A project's
// /deploy turned off would leave the bare name to another source's, and
// typing it would quietly run something else.
func (o SkillOverrides) apply(entries []PluginEntry, rows []PluginCommand) ([]PluginEntry, []PluginCommand, []offSkill) {
	if len(o) == 0 || len(entries) == 0 {
		return entries, rows, nil
	}
	rowFor := make(map[string]PluginCommand, len(rows))
	for _, r := range rows {
		rowFor[strings.ToLower(r.Qualified)] = r
	}
	var (
		kept   []PluginEntry
		off    []offSkill
		offKey = map[string]bool{}
	)
	for _, e := range entries {
		switch st, key := o.state(e); st {
		case SkillOff:
			q := strings.ToLower(e.Plugin + ":" + e.Name)
			offKey[q] = true
			off = append(off, offSkill{entry: e, row: rowFor[q], key: key})
			continue
		case SkillManual:
			e.NoModel = true
		}
		kept = append(kept, e)
	}
	if len(off) == 0 {
		return kept, rows, nil
	}
	var keptRows []PluginCommand
	for _, r := range rows {
		if !offKey[strings.ToLower(r.Qualified)] {
			keptRows = append(keptRows, r)
		}
	}
	return kept, keptRows, off
}

// offSkillsTyped is the turned-off entries a draft names, in the draft's own
// order: the references it would have made had the table said nothing. An
// entry the menu never offered (Hidden) could not have been one.
func offSkillsTyped(text string, off []offSkill) []offSkill {
	if len(off) == 0 {
		return nil
	}
	var (
		entries []PluginEntry
		rows    []PluginCommand
		byKey   = make(map[string]offSkill, len(off))
	)
	for _, o := range off {
		if o.entry.Hidden || o.row.Qualified == "" {
			continue
		}
		entries, rows = append(entries, o.entry), append(rows, o.row)
		byKey[o.row.Qualified] = o
	}
	var typed []offSkill
	for _, ref := range nativeRefs(text, buildPluginLookup(entries, rows)) {
		typed = append(typed, byKey[ref.target.cmd.Qualified])
	}
	return typed
}

// notice is what a session says about one of them.
func (o offSkill) notice() NoticeInfo {
	return NoticeInfo{
		Severity: "info",
		Title:    "/" + o.row.Display + " is turned off",
		Description: "your message went to the model as plain text. To turn it on in new sessions: " +
			"craze skill set " + o.key + " auto",
	}
}
