package tui

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/atomicfile"
	"github.com/charliek/craze/internal/harness/websearch"
	"github.com/charliek/craze/internal/paths"
)

const (
	// configDir / configName make up ~/.craze/config.toml; kept here (in
	// addition to internal/paths, the actual source of truth for configPath)
	// because theme_test.go asserts against the literal path.
	configDir  = ".craze"
	configName = "config.toml"
	// configLockSuffix names the sibling file SaveTheme flocks. It is never
	// renamed, so every writer locks the same inode.
	configLockSuffix = ".lock"
)

// ErrConfigMalformed is a config file craze could not parse. It is never
// rewritten: the keys craze cannot read are still the user's.
var ErrConfigMalformed = errors.New("malformed config")

// configPath is where the persisted settings live, or "" when there is no home
// directory to put them in. It defers to internal/paths, which config.go and
// internal/sessions both call so neither package depends on the other.
func configPath() string {
	return paths.ConfigPath()
}

// readConfig decodes the file into a plain map so keys craze knows nothing
// about survive a write. A missing file is an empty config, not an error.
func readConfig() (map[string]any, error) {
	path := configPath()
	if path == "" {
		return map[string]any{}, nil
	}
	return readConfigAt(path)
}

func readConfigAt(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{}
	if err := toml.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %w: %v", path, ErrConfigMalformed, err)
	}
	return cfg, nil
}

// ConfigTheme is the persisted theme name, or "" when there is none. A config
// craze cannot read is not worth refusing to start over, so it reads as empty
// and the caller falls back to the default.
func ConfigTheme() string {
	cfg, err := readConfig()
	if err != nil {
		return ""
	}
	name, _ := cfg["theme"].(string)
	return strings.TrimSpace(name)
}

// SaveTheme persists the theme name, keeping every other key in the file. The
// write lands in a temp file in the same directory and is renamed over the
// target, so an interrupted write cannot truncate a config.
//
// Read, modify and rename all happen under an exclusive lock on a sibling lock
// file, so two crazes cannot each read the file and then rename their own stale
// copy over the other's keys. The lock is on a file that is never renamed,
// because a lock on the config itself would be a lock on an inode the next
// rename replaces.
func SaveTheme(name string) error {
	path := configPath()
	if path == "" {
		return errors.New("craze: no home directory to save the theme in")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := lockConfig(path)
	if err != nil {
		return err
	}
	defer unlock()

	cfg, err := readConfigAt(path)
	if err != nil {
		return fmt.Errorf("craze: not saving the theme: %w", err)
	}
	return saveSetting(path, cfg, "theme", name)
}

// ConfigTerminalTitle is whether craze may set the terminal tab title
// (§3.10), defaulting to true: only an explicit `terminal_title = false`
// turns it off. A config craze cannot read defaults true rather than false —
// a broken config file is not a reason to also lose the tab title.
func ConfigTerminalTitle() bool { return configSwitch("terminal_title") }

// ConfigBackground is whether craze may set the terminal's own default
// background and text colours from the theme (§3.3), defaulting to true: only
// an explicit `background = false` turns it off. A config craze cannot read
// defaults true rather than false, exactly as the tab title does — a broken
// config file is not a reason to also lose the themed background.
func ConfigBackground() bool { return configSwitch("background") }

// ConfigHostStatus is whether craze may report its status to the terminal
// multiplexer it runs in (plan 015 §3.5), defaulting to true: only an explicit
// `host_status = false` turns it off. A config craze cannot read defaults true
// rather than false, exactly as the tab title and the themed background do.
// The host's own environment is still the gate: this only ever turns reporting
// off.
func ConfigHostStatus() bool { return configSwitch("host_status") }

// ConfigJournal is whether craze may journal its sessions (plan 020 §3.5),
// and why not when it may not. It defaults to on, like the switches above,
// but it is a privacy switch — a journal holds prompts and tool output — so
// it fails closed where they fail open: on only when the config parsed and
// the `journal` key is absent or exactly `true` (a missing file parses as an
// empty config). An explicit `journal = false` is off with no reason given,
// since that is the user's own choice; anything else off is a mistake the
// user should hear about, so why says what it was, in a few words for a
// one-line diagnostic: a file that could not be read or parsed, or a value
// that is not a bool (`journal = "false"` is a string, and is off).
func ConfigJournal() (on bool, why string) {
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return false, "config.toml could not be parsed"
	case err != nil:
		return false, "config.toml could not be read"
	}
	v, ok := cfg["journal"]
	if !ok {
		return true, ""
	}
	on, ok = v.(bool)
	if !ok {
		return false, "config.toml journal is not a bool"
	}
	return on, ""
}

// ConfigControlSocket is whether craze may serve its session over the control
// socket (plan 027 §4 item 6), and why not when it may not. It is
// ConfigJournal's rule for `control_socket`: default on, and fail closed,
// because it is an access switch — a control surface the user meant to close
// must not open because of a typo. On only when the config parsed and the key
// is absent or exactly `true`; an explicit `control_socket = false` is off with
// no reason given, and anything else off is a mistake why names, in a few
// words for a one-line diagnostic.
func ConfigControlSocket() (on bool, why string) {
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return false, "config.toml could not be parsed"
	case err != nil:
		return false, "config.toml could not be read"
	}
	v, ok := cfg["control_socket"]
	if !ok {
		return true, ""
	}
	on, ok = v.(bool)
	if !ok {
		return false, "config.toml control_socket is not a bool"
	}
	return on, ""
}

// ConfigDetach is whether craze may run its sessions in detached hosts (plan
// 030 §3.5, SD-33) — `detach` — and why not when it may not. It is
// ConfigControlSocket's rule: default on, and off, with a reason, for a
// config.toml that cannot be read or parsed or a `detach` that is not a bool.
// Off here means today's in-process path — the session runs inside the TUI,
// as it did before detached hosts — which is the safe side for a switch whose
// value craze cannot read: a detached host outlives its terminal, and a user
// who meant to keep sessions tied to theirs must not get one from a typo. An
// explicit `detach = false` is off with no reason given.
func ConfigDetach() (on bool, why string) {
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return false, "config.toml could not be parsed"
	case err != nil:
		return false, "config.toml could not be read"
	}
	v, ok := cfg["detach"]
	if !ok {
		return true, ""
	}
	on, ok = v.(bool)
	if !ok {
		return false, "config.toml detach is not a bool"
	}
	return on, ""
}

// DefaultHostIdleExit is host_idle_exit's default (plan 030 §3.6, the owner's
// decision 12): an hour, like Claude Code's.
const DefaultHostIdleExit = time.Hour

// HostIdleExit is `host_idle_exit`: how long a detached host whose session has
// no client attached and nothing in flight waits before it exits (plan 030
// §3.6), or Never.
type HostIdleExit struct {
	// Never says the host never exits for being idle ("never").
	Never bool
	// After is the wait: a Go duration, 0 exiting as soon as the host is
	// eligible. Unset (Never) it is 0.
	After time.Duration
}

// ConfigHostIdleExit reads `host_idle_exit` (plan 030 §3.6): a string holding
// a Go duration ("1h", "90m", "2s"), "0" to exit as soon as the host is
// eligible, or "never" — trimmed, "never" in any case. It fails safe: a
// config.toml that cannot be read or parsed, a value that is not a string, a
// duration Go cannot read or one below zero are the default, an hour, with a
// line saying why for the host's log; an absent key is the default and
// silent. The host is what reads it, once, as it starts.
func ConfigHostIdleExit() (HostIdleExit, string) {
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return HostIdleExit{After: DefaultHostIdleExit}, "config.toml could not be parsed"
	case err != nil:
		return HostIdleExit{After: DefaultHostIdleExit}, "config.toml could not be read"
	}
	v, ok := cfg["host_idle_exit"]
	return hostIdleExitValue("host_idle_exit", v, ok, DefaultHostIdleExit)
}

// DefaultHostIdleExitUnattended is host_idle_exit_unattended's default: a host
// nobody attends has less reason to wait for anyone than one a person left.
const DefaultHostIdleExitUnattended = 10 * time.Minute

// ConfigHostIdleExitUnattended reads `host_idle_exit_unattended`, the limit of a
// host started --unattended: the same forms and the same fail-safe as
// ConfigHostIdleExit's, its own default ten minutes.
func ConfigHostIdleExitUnattended() (HostIdleExit, string) {
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return HostIdleExit{After: DefaultHostIdleExitUnattended}, "config.toml could not be parsed"
	case err != nil:
		return HostIdleExit{After: DefaultHostIdleExitUnattended}, "config.toml could not be read"
	}
	v, ok := cfg["host_idle_exit_unattended"]
	return hostIdleExitValue("host_idle_exit_unattended", v, ok, DefaultHostIdleExitUnattended)
}

// hostIdleExitValue reads key's value (ok: present), def for anything else.
func hostIdleExitValue(key string, v any, ok bool, after time.Duration) (HostIdleExit, string) {
	def := HostIdleExit{After: after}
	if !ok {
		return def, ""
	}
	raw, ok := v.(string)
	if !ok {
		return def, "config.toml " + key + " is not a string"
	}
	raw = strings.TrimSpace(raw)
	if strings.EqualFold(raw, "never") {
		return HostIdleExit{Never: true}, ""
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return def, fmt.Sprintf("config.toml %s %q is neither a duration nor \"never\"", key, raw)
	}
	return HostIdleExit{After: d}, ""
}

// ConfigProviderRetries reads `provider_retries`: how many times a native step's
// model request is sent again after failing, 0 to 3. It fails safe as
// ConfigHostIdleExit does: a config.toml that cannot be read or parsed, a value
// that is not an integer, or one out of range is the default, 1, with a line
// saying why; an absent key is the default and silent.
func ConfigProviderRetries() (int, string) {
	const def, most = agent.DefaultProviderRetries, agent.MaxProviderRetries
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return def, "config.toml could not be parsed"
	case err != nil:
		return def, "config.toml could not be read"
	}
	v, ok := cfg["provider_retries"]
	if !ok {
		return def, ""
	}
	n, ok := v.(int64)
	if !ok {
		return def, "config.toml provider_retries is not an integer"
	}
	if n < 0 || n > most {
		return def, fmt.Sprintf("config.toml provider_retries %d is not between 0 and %d", n, most)
	}
	return int(n), ""
}

// ConfigOpenAITransport reads the native OpenAI transport from config.toml.
// An empty mode leaves the choice to the session's default.
func ConfigOpenAITransport() (mode string, why string) {
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return "", "config.toml could not be parsed"
	case err != nil:
		return "", "config.toml could not be read"
	}
	v, ok := cfg["openai_transport"]
	if !ok {
		return "", ""
	}
	s, _ := v.(string)
	switch mode := strings.ToLower(strings.TrimSpace(s)); mode {
	case "auto", "websocket", "sse":
		return mode, ""
	default:
		return "", "config.toml openai_transport must be auto, websocket, or sse"
	}
}

// ConfigWebSearch reads `websearch` (plan 051 §C.1): whether a native
// session is offered the web tools, websearch and webfetch. Two forms are
// valid: `websearch = false`, off, and a [websearch] table whose only key is
// `provider`, naming a provider craze has ("exa"), on. No key is absent,
// which defers to the remembered choice (websearch.json). Anything else —
// `websearch = true`, a string, an empty table, a table with another key, a
// provider that is not a string or that craze does not have — and a
// config.toml that cannot be read or parsed are invalid: off, never absent,
// so a remembered allow cannot outvote an off the user mistyped, with a line
// naming the two valid forms. It is a privacy switch, so it fails closed, as
// ConfigJournal does. The line never quotes the file.
func ConfigWebSearch() agent.WebConfig {
	cfg, err := readConfig()
	switch {
	case errors.Is(err, ErrConfigMalformed):
		return invalidWebSearch("config.toml could not be parsed")
	case err != nil:
		return invalidWebSearch("config.toml could not be read")
	}
	v, ok := cfg["websearch"]
	if !ok {
		return agent.WebConfig{}
	}
	switch x := v.(type) {
	case bool:
		if !x {
			return agent.WebConfig{Setting: agent.WebSettingOff}
		}
	case map[string]any:
		if p, ok := x["provider"].(string); ok && len(x) == 1 && slices.Contains(websearch.Providers(), p) {
			return agent.WebConfig{Setting: agent.WebSettingOn, Provider: p}
		}
	}
	return invalidWebSearch("config.toml websearch is not one of its two forms")
}

// invalidWebSearch is an invalid `websearch` reading, the line saying why,
// the two valid forms and that web search is off.
func invalidWebSearch(why string) agent.WebConfig {
	var quoted []string
	for _, p := range websearch.Providers() {
		quoted = append(quoted, fmt.Sprintf("%q", p))
	}
	return agent.WebConfig{Setting: agent.WebSettingInvalid, Why: fmt.Sprintf(
		"%s, so web search is off (websearch takes one of two forms: `websearch = false`, or a [websearch] table with provider = %s)",
		why, strings.Join(quoted, " or "))}
}

// ConfigCompatClaude is the [compat.claude] table — which classes of Claude's
// own content a native session reads (plan 022 §3.5) — and the lines to say
// about it. Every key defaults to true, so an absent table, a partial one and
// a config craze cannot read all mean "read everything", and what comes back
// is the set the user turned off (agent.ClaudeCompat).
//
// A value that is not a bool is the default *and* a line, which is where this
// parts company with configSwitch above: those keys govern a decoration — a
// tab title, a themed background — and a typo in one is not worth a word. A
// typo here silently strips the user's own instructions or half their slash
// menu out of a session, which looks like craze having lost them rather than
// like a config file having a string where a bool goes. It is not a privacy
// switch either, so unlike ConfigJournal it fails open: a config file craze
// cannot parse must not also mean a model that no longer knows how this
// repository builds.
func ConfigCompatClaude() (agent.ClaudeCompat, []string) {
	var c agent.ClaudeCompat
	cfg, err := readConfig()
	if err != nil {
		return c, nil
	}
	table, ok := cfg["compat"].(map[string]any)
	if !ok {
		return c, nil
	}
	claude, ok := table["claude"].(map[string]any)
	if !ok {
		return c, nil
	}
	// Read in the order the table's own documentation lists them, so two
	// mistakes are always reported in the same order.
	off := []struct {
		key string
		to  *bool
	}{
		{"instructions", &c.NoInstructions},
		{"rules", &c.NoRules},
		{"skills", &c.NoSkills},
		{"commands", &c.NoCommands},
		{"plugins", &c.NoPlugins},
		// Personas, the sub-agent types (plan 026 §3.4): off removes them from
		// all three of their sources, a plugin's included.
		{"agents", &c.NoAgents},
	}
	var why []string
	for _, k := range off {
		v, present := claude[k.key]
		if !present {
			continue
		}
		on, isBool := v.(bool)
		if !isBool {
			why = append(why, fmt.Sprintf("config.toml compat.claude.%s is not a bool; leaving it on", k.key))
			continue
		}
		*k.to = !on
	}
	return c, why
}

// ConfigProblem is why craze cannot read config.toml at all, nil when it can or
// when there is none. Every setting reads as its default over such a file, so a
// command that reports what the settings come to says this beside them.
func ConfigProblem() error {
	_, err := readConfig()
	return err
}

// ConfigSkillOverrides is the [skills.overrides] table — one skill or command
// name to "auto", "manual" or "off" (agent.SkillState) — and the lines to say
// about it. An absent table and a config craze cannot read change nothing.
//
// A value that is none of the three leaves that name as it was and is said
// out loud, as ConfigCompatClaude's is: a mistyped "off" must not read as a
// switch that does not work. Names are compared without case, so two keys that
// differ only in it are one name twice; the first, in the table's sorted
// order, is the one used.
func ConfigSkillOverrides() (agent.SkillOverrides, []string) {
	cfg, err := readConfig()
	if err != nil {
		return nil, nil
	}
	skills, ok := cfg["skills"]
	if !ok {
		return nil, nil
	}
	skillsTable, ok := skills.(map[string]any)
	if !ok {
		return nil, []string{"config.toml skills is not a table; ignoring it"}
	}
	raw, ok := skillsTable["overrides"]
	if !ok {
		return nil, nil
	}
	table, ok := raw.(map[string]any)
	if !ok {
		return nil, []string{"config.toml skills.overrides is not a table; ignoring it"}
	}
	var (
		out = make(agent.SkillOverrides, len(table))
		why []string
	)
	for _, name := range slices.Sorted(maps.Keys(table)) {
		key := agent.SkillOverrideKey(name)
		s, _ := table[name].(string)
		state, ok := agent.ParseSkillState(s)
		if !ok {
			why = append(why, fmt.Sprintf("config.toml skills.overrides.%q is not \"auto\", \"manual\" or \"off\"; ignoring it", name))
			continue
		}
		if _, dup := out[key]; dup {
			why = append(why, fmt.Sprintf("config.toml skills.overrides.%q names a skill the table already names; ignoring it", name))
			continue
		}
		out[key] = state
	}
	return out, why
}

// configSwitch reads a default-on bool key: only a literal `key = false` turns
// it off, and a missing file, an unparseable one, a missing key or a value
// that is not a bool all read as true.
func configSwitch(key string) bool {
	cfg, err := readConfig()
	if err != nil {
		return true
	}
	on, ok := cfg[key].(bool)
	if !ok {
		return true
	}
	return on
}

// AgentBinKeys are the [agents] table's keys: the providers craze spawns an
// agent binary for (plan 032 §3.11, P7; plan 054 § E2). native runs inside
// craze and has none.
// cursor is not among them: its provider is retired (plan 060 A2), and a
// stale [agents].cursor is ignored without a word.
var AgentBinKeys = []string{"grok", "claude", "antigravity", "codex"}

// ConfigAgentBin is `[agents].<provider>`: the agent binary a session of that
// provider is spawned with when neither the launch's --agent-bin nor
// $CRAZE_AGENT_BIN is its own (plan 032 §3.11, P7), "" for none — the
// provider's PATH candidates. The path must be absolute; anything else (a
// relative path, a "~", a value that is not a string) is ignored, with a line
// naming it for the caller's diagnostics. A provider that is not one of
// AgentBinKeys has no key. A config craze cannot read or parse has no table,
// silently, as the provider and the theme read it: a broken file is reported
// where it is written.
func ConfigAgentBin(provider string) (path, why string) {
	if !slices.Contains(AgentBinKeys, provider) {
		return "", ""
	}
	cfg, err := readConfig()
	if err != nil {
		return "", ""
	}
	v, ok := cfg["agents"]
	if !ok {
		return "", ""
	}
	table, ok := v.(map[string]any)
	if !ok {
		return "", "config.toml agents is not a table; ignoring it"
	}
	raw, ok := table[provider]
	if !ok {
		return "", ""
	}
	s, ok := raw.(string)
	if !ok {
		return "", fmt.Sprintf("config.toml agents.%s is not a string; ignoring it", provider)
	}
	s = strings.TrimSpace(s)
	if !filepath.IsAbs(s) {
		return "", fmt.Sprintf("config.toml agents.%s %q is not an absolute path; ignoring it", provider, s)
	}
	return filepath.Clean(s), ""
}

// ConfigProvider is the persisted provider id, or "" when there is none. An
// unreadable config reads as empty, like the theme.
func ConfigProvider() string {
	cfg, err := readConfig()
	if err != nil {
		return ""
	}
	name, _ := cfg["provider"].(string)
	return strings.TrimSpace(name)
}

// SaveProvider persists the provider id with the same lock and atomic write
// as the theme, and like it writes nothing when the file already holds it
// (saveSetting). The TUI writes it on startedMsg and craze prompt writes it
// after Start; the session itself never persists.
func SaveProvider(name string) error {
	path := configPath()
	if path == "" {
		return errors.New("craze: no home directory to save the provider in")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := lockConfig(path)
	if err != nil {
		return err
	}
	defer unlock()

	cfg, err := readConfigAt(path)
	if err != nil {
		return fmt.Errorf("craze: not saving the provider: %w", err)
	}
	return saveSetting(path, cfg, "provider", name)
}

// saveSetting sets key to value in cfg — the map just parsed from path,
// under the lock that covers this read-modify-write — and writes the file,
// unless key already holds exactly value: then nothing is written (plan 037
// LC-5). Re-encoding the whole file is what loses the user's comments and
// layout, so a start that saves the provider it started on, unchanged, must
// leave the file exactly as it was — its bytes and its inode. A file that does
// not exist yet has no value, so the first save still creates it.
func saveSetting(path string, cfg map[string]any, key, value string) error {
	if stored, ok := cfg[key].(string); ok && stored == value {
		return nil
	}
	cfg[key] = value
	return writeConfig(path, cfg)
}

// lockConfig takes the exclusive lock that covers one read-modify-write. A
// lock craze cannot take (a read-only directory, say) is not a reason to
// refuse to save: the write itself still reports that, so the open/flock
// error atomicfile.Lock now returns is swallowed here, exactly as it always
// was before Lock moved into its own package.
func lockConfig(path string) (func(), error) {
	unlock, err := atomicfile.Lock(path + configLockSuffix)
	if err != nil {
		return unlock, nil //nolint:nilerr // never block a save on the lock; the write below reports the real problem
	}
	return unlock, nil
}

func writeConfig(path string, cfg map[string]any) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return err
	}
	return atomicfile.Write(path, buf.Bytes(), 0o600)
}
