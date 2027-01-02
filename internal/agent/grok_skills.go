package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// grokSkillsOff is what grok's own config.toml turns off under [skills]: names
// the user disabled, and paths it does not load skills from. craze's disk walk
// for grok supplements the catalog grok sends, and grok leaves these out of
// that, so a walk that did not read them would offer the user a skill grok
// will not run.
type grokSkillsOff struct {
	disabled []string
	ignore   []string
}

// readGrokSkillsOff reads it from grok's directory, GROK_HOME or ~/.grok under
// home. No file, and one that does not parse, turn nothing off: grok says so
// itself.
func readGrokSkillsOff(cwd, home string) grokSkillsOff {
	dir := grokHome(func(name string) string {
		if name == "HOME" {
			return home
		}
		return os.Getenv(name)
	}, cwd)
	if dir == "" || (home == "" && os.Getenv("GROK_HOME") == "") {
		// No home asked about is none: grokHome would fall back to the
		// process's own.
		return grokSkillsOff{}
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		return grokSkillsOff{}
	}
	var cfg struct {
		Skills struct {
			Disabled []string `toml:"disabled"`
			Ignore   []string `toml:"ignore"`
		} `toml:"skills"`
	}
	if toml.Unmarshal(b, &cfg) != nil {
		return grokSkillsOff{}
	}
	off := grokSkillsOff{disabled: cfg.Skills.Disabled}
	for _, p := range cfg.Skills.Ignore {
		if p == "~" || strings.HasPrefix(p, "~/") {
			if home == "" {
				continue
			}
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
		if !filepath.IsAbs(p) {
			// From the agent's working directory, as grok resolves it.
			p = filepath.Join(cwd, p)
		}
		off.ignore = append(off.ignore, canonicalPath(p))
	}
	return off
}

// ignores is grok's test: a file at or under an ignored path, both of them with
// their links resolved.
func (o grokSkillsOff) ignores(path string) bool {
	if len(o.ignore) == 0 {
		return false
	}
	path = canonicalPath(path)
	return slices.ContainsFunc(o.ignore, func(dir string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && filepath.IsLocal(rel)
	})
}

// grokSkillName is the name grok gives a skill, which is the one its disabled
// list is held against: lowercase, every run of anything but a letter, a digit
// or a hyphen one hyphen, and none at either end.
func grokSkillName(name string) string {
	parts := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	return strings.Join(parts, "-")
}

func canonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
