package tui

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/atomicfile"
)

// ErrConfigShape is a config.toml that says [skills.overrides] in a way a line
// of text cannot be changed in — an inline table, dotted keys — so changing it
// is left to its owner.
var ErrConfigShape = errors.New("[skills.overrides] is not written as a table of its own, so craze will not edit it")

// errConfigChanged is somebody else's write between the reading and the
// rename.
var errConfigChanged = errors.New("config.toml changed while craze was editing it; run this again")

// skillOverridesHeader is the line the table starts with.
const skillOverridesHeader = "[skills.overrides]"

// SkillOverrideChange is what SetSkillOverride did, or would do.
type SkillOverrideChange struct {
	// Path is the config.toml, as craze names it.
	Path string
	// Previous is the state the name's own line held, "" for no line.
	Previous agent.SkillState
	// Changed is whether the file differs for it.
	Changed bool
}

// SetSkillOverride gives one name a state in [skills.overrides] and leaves
// every other byte of config.toml as it was: the file is the user's, comments
// and order included, and it may be a link into a dotfiles checkout, which
// stays one. (Saving the theme or the provider encodes the whole file again:
// saveSetting.) Setting auto removes the name's line, unless a bare name's
// line would then decide for it; then auto is written out.
//
// The edit is one of lines and is checked as one of values: the new text must
// parse to the old one's settings with exactly this change, or nothing is
// written. With dryRun nothing is written either way.
func SetSkillOverride(name string, state agent.SkillState, dryRun bool) (SkillOverrideChange, error) {
	path := configPath()
	ch := SkillOverrideChange{Path: path}
	if path == "" {
		return ch, errors.New("no home directory to save the setting in")
	}
	if !dryRun {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return ch, err
		}
		unlock, err := lockConfig(path)
		if err != nil {
			return ch, err
		}
		defer unlock()
	}
	target, perm := path, os.FileMode(0o600)
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if target, err = filepath.EvalSymlinks(path); err != nil {
			return ch, err
		}
	}
	old, err := os.ReadFile(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return ch, err
	default:
		info, err := os.Stat(target)
		if err != nil {
			return ch, err
		}
		perm = info.Mode().Perm()
	}
	text, previous, err := editSkillOverride(string(old), name, state)
	if err != nil {
		return ch, fmt.Errorf("%s: %w", path, err)
	}
	ch.Previous, ch.Changed = previous, text != string(old)
	if !ch.Changed || dryRun {
		return ch, nil
	}
	return ch, atomicfile.WriteChecked(target, []byte(text), perm, func() error {
		now, err := os.ReadFile(target)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !bytes.Equal(now, old) {
			return errConfigChanged
		}
		return nil
	})
}

// editSkillOverride is SetSkillOverride over the file's text: the new text,
// and the state the name's line held.
func editSkillOverride(text, name string, state agent.SkillState) (string, agent.SkillState, error) {
	before, err := parseTOML(text)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrConfigMalformed, err)
	}
	table, err := skillOverrideTable(before)
	if err != nil {
		return "", "", err
	}
	// The name's own lines: one, or several that differ only in case, of which
	// the first is the one craze reads (ConfigSkillOverrides).
	key := agent.SkillOverrideKey(name)
	var spelled []string
	states := agent.SkillOverrides{}
	for _, k := range slices.Sorted(maps.Keys(table)) {
		fold := agent.SkillOverrideKey(k)
		if fold == key {
			spelled = append(spelled, k)
		}
		s, _ := table[k].(string)
		if st, ok := agent.ParseSkillState(s); ok {
			if _, dup := states[fold]; !dup {
				states[fold] = st
			}
		}
	}
	previous := states[key]
	if state == agent.SkillAuto && !bareNameDecides(states, key) {
		state = ""
	}
	out := text
	switch {
	case state == "":
		for _, k := range spelled {
			if out, err = editTableLine(out, k, ""); err != nil {
				return "", "", err
			}
		}
	case len(spelled) == 0:
		if out, err = editTableLine(out, name, state); err != nil {
			return "", "", err
		}
	case previous != state || len(spelled) > 1:
		for i, k := range spelled {
			st := state
			if i > 0 {
				st = ""
			}
			if out, err = editTableLine(out, k, st); err != nil {
				return "", "", err
			}
		}
	}
	return out, previous, nil
}

// bareNameDecides reports that key is this project's or the user's full name
// for a skill whose bare name has a line that turns it down, so that taking
// key's own line out would not leave it on.
func bareNameDecides(states agent.SkillOverrides, key string) bool {
	source, bare, full := strings.Cut(key, ":")
	if !full || (source != "project" && source != "user") {
		return false
	}
	st, ok := states[bare]
	return ok && st != agent.SkillAuto
}

// skillOverrideTable is cfg's [skills.overrides], nil when it has none.
func skillOverrideTable(cfg map[string]any) (map[string]any, error) {
	skills, ok := cfg["skills"]
	if !ok {
		return nil, nil
	}
	skillsTable, ok := skills.(map[string]any)
	if !ok {
		return nil, ErrConfigShape
	}
	raw, ok := skillsTable["overrides"]
	if !ok {
		return nil, nil
	}
	table, ok := raw.(map[string]any)
	if !ok {
		return nil, ErrConfigShape
	}
	return table, nil
}

func parseTOML(text string) (map[string]any, error) {
	cfg := map[string]any{}
	err := toml.Unmarshal([]byte(text), &cfg)
	return cfg, err
}

// editTableLine sets name, spelled exactly so, to state in text's
// [skills.overrides], or takes its line out for "". What it returns means what
// text did but for that, or it is an error.
func editTableLine(text, name string, state agent.SkillState) (string, error) {
	want, err := parseTOML(text)
	if err != nil {
		return "", ErrConfigShape
	}
	table, err := skillOverrideTable(want)
	if err != nil {
		return "", err
	}
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	entry := tomlKey(name) + " = " + strconv.Quote(string(state))

	lines := strings.SplitAfter(text, "\n")
	header := slices.IndexFunc(lines, func(l string) bool {
		code, _ := splitTOMLComment(l)
		return code == skillOverridesHeader
	})
	// A skills table with no header of its own is an inline one or dotted keys,
	// which TOML lets nobody add a table under. The parser here would.
	_, hasSkills := want["skills"]
	headed := slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "[skills") })
	switch {
	case header < 0 && (table != nil || (hasSkills && !headed)):
		return "", ErrConfigShape
	case header < 0 && state == "":
		return text, nil
	case header < 0:
		if text != "" {
			if !strings.HasSuffix(text, "\n") {
				text += eol
			}
			text += eol
		}
		lines = []string{text, skillOverridesHeader + eol, entry + eol}
	default:
		at, last := -1, header
		for i := header + 1; i < len(lines); i++ {
			code, _ := splitTOMLComment(lines[i])
			if strings.HasPrefix(code, "[") {
				break
			}
			if code == "" {
				continue
			}
			last = i
			if one, err := parseTOML(code); err == nil && len(one) == 1 {
				if _, ok := one[name]; ok {
					at = i
				}
			}
		}
		switch {
		case at >= 0 && state == "":
			lines[at] = ""
		case at >= 0:
			line := strings.TrimRight(lines[at], "\r\n")
			end := lines[at][len(line):]
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			if _, comment := splitTOMLComment(line); comment != "" {
				entry += "  " + comment
			}
			lines[at] = indent + entry + end
		case state != "":
			if !strings.HasSuffix(lines[last], "\n") {
				lines[last] += eol
			}
			lines[last] += entry + eol
		}
	}
	out := strings.Join(lines, "")

	// The proof. An empty table and none are one thing to everything that
	// reads the file.
	got, err := parseTOML(out)
	if err != nil {
		return "", ErrConfigShape
	}
	if table == nil {
		skills, _ := want["skills"].(map[string]any)
		if skills == nil {
			skills = map[string]any{}
			want["skills"] = skills
		}
		table = map[string]any{}
		skills["overrides"] = table
	}
	if state == "" {
		delete(table, name)
	} else {
		table[name] = string(state)
	}
	if !reflect.DeepEqual(got, want) {
		return "", ErrConfigShape
	}
	return out, nil
}

// splitTOMLComment is one line's code, trimmed, and the comment after it, with
// its #. A # inside a string starts no comment, and what tells the two apart is
// that the code before a comment parses by itself.
func splitTOMLComment(line string) (code, comment string) {
	line = strings.TrimSpace(line)
	for i := 0; i < len(line); i++ {
		if line[i] != '#' {
			continue
		}
		before := strings.TrimSpace(line[:i])
		if _, err := parseTOML(before); err == nil {
			return before, line[i:]
		}
	}
	return line, ""
}

// tomlKey is name as a key: bare where TOML allows it, quoted where a plugin's
// full name has its colon.
func tomlKey(name string) string {
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return strconv.Quote(name)
		}
	}
	return name
}
