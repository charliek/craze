// Package plugin_test checks the inline Claude Code plugin the repository
// ships at its root (plan 041 §3.6): .claude-plugin/, agents/ and skills/.
// There is no package code — the plugin is markdown and JSON — so the checks
// are tests, and they run under make test and CI.
package plugin_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/version"
	"github.com/goccy/go-yaml"
)

// wrapperMinCraze is the first release with the commands the legacy wrappers run
// (new --wait, send, wait, cancel). Every place that states a minimum
// spells it this way.
const wrapperMinCraze = "0.2.0"

// The review and resolve commands first ship in the next minor release.
const minCraze = "0.6.0"

// wantAgents are the agents plan 041 §3.6 lists. There is no claude preset
// (plan 052 R2-9): only Claude Code loads these, and it must not target claude.
// The cursor preset went with the cursor provider (plan 060 C1, O1: no
// replacement): Cursor's models run on grok, through craze:delegate.
var wantAgents = []string{"astra", "delegate", "grok", "muse", "neon", "sol", "wonder"}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd() // go test sets it to this package's directory
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test's directory")
		}
		dir = parent
	}
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// frontmatter splits a markdown file into its `---` fenced header and its
// body. The header is parsed as real YAML, so a value a strict host would
// refuse (an unquoted `: ` inside a plain scalar) fails here too.
func frontmatter(text string) (map[string]string, string, error) {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return nil, "", fmt.Errorf("does not start with a --- line")
	}
	head, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return nil, "", fmt.Errorf("frontmatter is not closed by a --- line")
	}
	fm := map[string]string{}
	if err := yaml.Unmarshal([]byte(head), &fm); err != nil {
		return nil, "", fmt.Errorf("frontmatter is not valid YAML: %w", err)
	}
	return fm, body, nil
}

// noSelfRule is how every preset's body opens (plan 052 § J4): the no-self
// rule, ahead of its forwarding mandate, so a preset added later inherits it.
const noSelfRule = "## Don't call yourself\n\nNever use craze to reach the provider you already run on: " +
	"Claude Code runs on `claude`, Cursor and Grok on `grok`, Antigravity (agy) on `antigravity`, Codex on `codex` and a craze native session on `native`. " +
	"For your own provider use your own sub-agent tool (Claude Code's is the Agent tool), not craze."

// forwardMandate is the start of every preset's forwarding mandate.
const forwardMandate = "You forward a task to a craze session"

// checkNoSelfRule returns what is wrong with a preset's opening: its body
// must start with noSelfRule, which must come before the forwarding mandate,
// and say what to do with craze's refusal.
func checkNoSelfRule(text string) []string {
	_, body, err := frontmatter(text)
	if err != nil {
		return []string{err.Error()}
	}
	body = strings.TrimLeft(body, "\n")
	var bad []string
	if !strings.HasPrefix(body, noSelfRule) {
		bad = append(bad, "body does not open with the no-self rule")
	}
	if rule, mandate := strings.Index(body, noSelfRule), strings.Index(body, forwardMandate); rule < 0 || mandate < 0 || rule > mandate {
		bad = append(bad, "the no-self rule does not come before the forwarding mandate")
	}
	if !strings.Contains(body, "Exit 2 and stderr says `this agent already runs on`: reply with the stderr text exactly, and stop.") {
		bad = append(bad, "body does not relay craze's self-delegation refusal")
	}
	return bad
}

// checkAgent returns what is wrong with one agent file, or nil.
func checkAgent(text string) []string {
	fm, body, err := frontmatter(text)
	if err != nil {
		return []string{err.Error()}
	}
	var bad []string
	for _, key := range []string{"name", "description", "effort", "tools"} {
		if fm[key] == "" {
			bad = append(bad, "frontmatter has no "+key)
		}
	}
	if fm["model"] != "haiku" {
		bad = append(bad, fmt.Sprintf("model is %q, want haiku", fm["model"]))
	}
	if !strings.Contains(body, "timeout: 600000") {
		bad = append(bad, "body does not name timeout: 600000")
	}
	// The temp file's name: 12 hex digits made up fresh, never an example's
	// (a live run copied the example verbatim, and once wrote a space).
	for _, want := range []string{"exactly 12 characters", "<12 hex digits>"} {
		if !strings.Contains(body, want) {
			bad = append(bad, "body does not contain "+want)
		}
	}
	// Every message is forwarded (a live wrapper answered a recap from its own
	// transcript, so the message never reached craze).
	for _, want := range []string{"EVERY message you receive is forwarded to craze", "Never reply from what you already know"} {
		if !strings.Contains(body, want) {
			bad = append(bad, "body does not contain "+want)
		}
	}
	if !strings.Contains(body, "## Follow-ups\n\nEVERY message after the first is forwarded too") {
		bad = append(bad, "Follow-ups section does not repeat that every message is forwarded")
	}
	for _, banned := range []string{"3fa91c07be42", "<random hex>"} {
		if strings.Contains(body, banned) {
			bad = append(bad, "body still contains "+banned)
		}
	}
	for _, want := range []string{"--max-message 20000", "--remove-prompt-file", "craze ≥ " + wrapperMinCraze} {
		if !strings.Contains(body, want) {
			bad = append(bad, "body does not contain "+want)
		}
	}
	return bad
}

// claudeNote is the phrase every place that states a minimum for the claude
// target spells; the release that ships it replaces it, as webNote's.
const claudeNote = "a craze newer than 0.3.0"

// agyNote is the phrase every place that states a minimum for the
// antigravity target spells (plan 053); the release that ships it replaces
// it, as webNote's.
const agyNote = "a craze newer than 0.4.1"

// agyUnknown is what a craze that predates the antigravity provider says to
// --provider antigravity (exit 2): what the agents' too-old rule for it reads.
const agyUnknown = "unknown provider \"antigravity\""

// codexNote is the phrase every place that states a minimum for the codex
// target spells (plan 054); the release that ships it replaces it, as
// webNote's.
const codexNote = "a craze newer than 0.5.0"

// codexUnknown is what a craze that predates the codex provider says to
// --provider codex (exit 2): what the delegate agent's too-old rule reads.
const codexUnknown = "unknown provider \"codex\""

// webNote is the phrase every place that states a minimum for web= spells;
// RELEASING.md's release step replaces it with the version that ships the
// feature.
const webNote = "a craze newer than 0.2.0"

// grokNote is the phrase every place that states a minimum for what craze
// does once the cursor provider is gone spells (plan 060): GROK_AGENT=1 as
// grok's marker, the cursor target's refusal and --fast on grok. The
// marketplace plugin tracks main, not the craze on PATH; the release that
// ships plan 060 replaces it, as webNote's.
const grokNote = "a craze newer than 0.6.1"

// nativeAgents accept web=; delegate does too, with its own grammar.
var nativeAgents = []string{"astra", "muse", "sol", "wonder"}

// checkWebAgent returns what is wrong with an agent that accepts web=. It is
// separate from checkAgent, which a body without web= still passes.
func checkWebAgent(name, text string) []string {
	fm, body, err := frontmatter(text)
	if err != nil {
		return []string{err.Error()}
	}
	var bad []string
	if !strings.Contains(fm["description"], "web=on") {
		bad = append(bad, "description does not say it accepts web=on")
	}
	if !strings.Contains(fm["description"], webNote) {
		bad = append(bad, "description does not say "+webNote)
	}
	for _, want := range []string{"`--web-search` for `web=on`, or `--no-web-search` for `web=off`", webNote,
		"this craze does not support web search; update craze, or run again without web=",
		"fixed when the session is created"} {
		if !strings.Contains(body, want) {
			bad = append(bad, "body does not contain "+want)
		}
	}
	// An example labelled with web=on or web=off runs the command it says:
	// the first craze line after the label carries the matching flag.
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "Example") {
			continue
		}
		flag := ""
		switch {
		case strings.Contains(line, "`web=on`"):
			flag = "--web-search"
		case strings.Contains(line, "`web=off`"):
			flag = "--no-web-search"
		default:
			continue
		}
		for _, next := range lines[i+1:] {
			if strings.HasPrefix(next, "craze ") {
				if !slices.Contains(strings.Fields(next), flag) {
					bad = append(bad, "the example after "+strconv.Quote(line)+" does not pass "+flag)
				}
				break
			}
		}
	}
	// The web exit-2 rule comes before the general one.
	web := strings.Index(body, "update craze, or run again without web=")
	general := strings.Index(body, "this craze is too old")
	if web < 0 || general < 0 || web > general {
		bad = append(bad, "the web exit-2 rule does not come before the general one")
	}
	if name == "delegate" {
		if !strings.Contains(body, "delegate: invalid target line: web= applies to the native provider") {
			bad = append(bad, "body does not refuse web= on another provider")
		}
	} else {
		for _, want := range []string{"mode=", "either order", name + ": invalid options line: <what is wrong>", "at most once"} {
			if !strings.Contains(body, want) {
				bad = append(bad, "body does not contain "+want)
			}
		}
	}
	return bad
}

// checkNoWebAgent returns what is wrong with an agent that must not accept
// web= (grok, neon): no web flag, and an error for a web= line.
func checkNoWebAgent(name, text string) []string {
	var bad []string
	if strings.Contains(text, "--web-search") || strings.Contains(text, "--no-web-search") {
		bad = append(bad, "mentions a web flag")
	}
	if !strings.Contains(text, name+": web= applies to the native provider") {
		bad = append(bad, "does not refuse a web= first line")
	}
	return bad
}

// checkSkill returns what is wrong with one skill file, or nil.
func checkSkill(text string) []string {
	fm, _, err := frontmatter(text)
	if err != nil {
		return []string{err.Error()}
	}
	var bad []string
	for _, key := range []string{"name", "description"} {
		if fm[key] == "" {
			bad = append(bad, "frontmatter has no "+key)
		}
	}
	return bad
}

func TestManifestsParse(t *testing.T) {
	root := repoRoot(t)
	for _, rel := range []string{".claude-plugin/plugin.json", ".claude-plugin/marketplace.json"} {
		var v map[string]any
		if err := json.Unmarshal([]byte(readFile(t, root, rel)), &v); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
}

func TestPluginVersionIsTheBinarysVersion(t *testing.T) {
	root := repoRoot(t)
	var p struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(readFile(t, root, ".claude-plugin/plugin.json")), &p); err != nil {
		t.Fatal(err)
	}
	if p.Name != "craze" {
		t.Errorf("plugin name = %q, want craze", p.Name)
	}
	if p.Version != version.Version {
		t.Errorf("plugin.json version = %q, internal/version.Version = %q; scripts/release/update-version.sh bumps both", p.Version, version.Version)
	}
}

func TestMarketplaceListsThePluginAtTheRoot(t *testing.T) {
	root := repoRoot(t)
	var m struct {
		Plugins []struct {
			Name   string `json:"name"`
			Source string `json:"source"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(readFile(t, root, ".claude-plugin/marketplace.json")), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Plugins) != 1 || m.Plugins[0].Name != "craze" || m.Plugins[0].Source != "./" {
		t.Errorf("marketplace plugins = %+v, want one craze entry with source ./", m.Plugins)
	}
}

func TestAgents(t *testing.T) {
	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "agents", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".md")
		got = append(got, name)
		text := readFile(t, root, filepath.Join("agents", name+".md"))
		for _, bad := range checkAgent(text) {
			t.Errorf("agents/%s.md: %s", name, bad)
		}
		for _, bad := range checkNoSelfRule(text) {
			t.Errorf("agents/%s.md: %s", name, bad)
		}
		if fm, _, err := frontmatter(text); err == nil && fm["name"] != name {
			t.Errorf("agents/%s.md: name is %q, want %q", name, fm["name"], name)
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(wantAgents, ",") {
		t.Errorf("agents = %v, want %v", got, wantAgents)
	}
}

func TestWebAgents(t *testing.T) {
	root := repoRoot(t)
	for _, name := range append([]string{"delegate"}, nativeAgents...) {
		for _, bad := range checkWebAgent(name, readFile(t, root, "agents/"+name+".md")) {
			t.Errorf("agents/%s.md: %s", name, bad)
		}
	}
	for _, name := range []string{"grok", "neon"} {
		for _, bad := range checkNoWebAgent(name, readFile(t, root, "agents/"+name+".md")) {
			t.Errorf("agents/%s.md: %s", name, bad)
		}
	}
	for rel, wants := range map[string][]string{
		"skills/craze/SKILL.md":               {webNote, "web=off", "webSearch"},
		"skills/craze/references/commands.md": {webNote, "webSearch"},
		"docs/getting-started/claude-code.md": {"web=on", "cli.md#web-search-flags"},
	} {
		text := readFile(t, root, rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not contain %s", rel, want)
			}
		}
	}
}

func TestSkills(t *testing.T) {
	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "skills", "*", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no skills/*/SKILL.md")
	}
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		for _, bad := range checkSkill(readFile(t, root, rel)) {
			t.Errorf("%s: %s", rel, bad)
		}
	}
	skill := readFile(t, root, "skills/craze/SKILL.md")
	if !strings.Contains(skill, minCraze) {
		t.Errorf("skills/craze/SKILL.md does not state the minimum craze %s", minCraze)
	}
}

// TestAllowListUsesEditRule pins the permission rule for the task file
// (plan 041 X31): Claude Code checks its Write tool's paths against Edit
// rules only, and `//` marks an absolute path, so Write(...) and a
// single-slash path are accepted and never consulted.
func TestAllowListUsesEditRule(t *testing.T) {
	root := repoRoot(t)
	for _, rel := range []string{"skills/craze/SKILL.md", "skills/craze/references/commands.md", "docs/getting-started/claude-code.md", "README.md"} {
		for _, bad := range checkAllowList(readFile(t, root, rel), rel != "README.md") {
			t.Errorf("%s: %s", rel, bad)
		}
	}
}

// checkAllowList returns what is wrong with a file's mention of the task
// file's permission rule; a file that must list the rule has it.
func checkAllowList(text string, mustList bool) []string {
	var bad []string
	if strings.Contains(text, "Write(/") {
		bad = append(bad, "has a Write(/…) rule, which Claude Code never consults")
	}
	if mustList && !strings.Contains(text, "Edit(//tmp/craze-delegate-*)") {
		bad = append(bad, "does not list Edit(//tmp/craze-delegate-*)")
	}
	return bad
}

// TestClaudeTarget (plan 052 § J3–J5, AC25): craze:delegate accepts claude and
// refuses mode=ask and web= with it; the "rules do not apply" line is per
// target; the skill is provider-neutral, names claude (with its direct
// command and its minimum), web search and each agent's own sub-agent tool,
// and states the no-self rule; the plugin page has claude's cost row.
func TestClaudeTarget(t *testing.T) {
	root := repoRoot(t)
	delegate := readFile(t, root, "agents/delegate.md")
	for _, want := range []string{
		"the provider: `native`, `grok`, `claude`, `antigravity` or `codex`",
		"`delegate: invalid target line: mode=ask is not available on antigravity`",
		"a session on antigravity (agy) runs the Antigravity agent with its own tools",
		"`delegate: invalid target line: mode=ask is not available on claude`",
		"delegate: invalid target line: web= applies to the native provider",
		"a claude session runs under the user's own Claude Code settings, hooks and permission rules",
	} {
		if !strings.Contains(delegate, want) {
			t.Errorf("agents/delegate.md does not contain %s", want)
		}
	}
	for _, name := range wantAgents {
		if strings.Contains(readFile(t, root, "agents/"+name+".md"), "do not apply inside craze") {
			t.Errorf("agents/%s.md: the rules-and-hooks line is not per target", name)
		}
	}
	fm, _, err := frontmatter(readFile(t, root, "skills/craze/SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"from your agent (Claude Code, Cursor, Grok or a craze session)", "Claude", "your own sub-agent tool"} {
		if !strings.Contains(fm["description"], want) {
			t.Errorf("skills/craze/SKILL.md: description does not contain %s", want)
		}
	}
	for rel, wants := range map[string][]string{
		"skills/craze/SKILL.md": {"## Don't call yourself", "the Agent tool", "Cursor's own sub-agents", "Grok's own sub-agents",
			"the `agent` tool", "use `agent`, not `craze:sol`", "| `claude` |", "--provider claude", claudeNote, webNote,
			"this agent already runs on", "unpriced", "`run_in_background`) is **not**", "There is no `craze:claude`"},
		"skills/craze/references/commands.md": {"`claude`", claudeNote, "--allow-same-provider", "this agent already runs on"},
		"docs/getting-started/claude-code.md": {"Don't call yourself", "--provider claude", "this agent already runs on",
			"claude: unpriced, on your Claude plan", claudeNote},
	} {
		text := readFile(t, root, rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not contain %s", rel, want)
			}
		}
	}
}

// TestAntigravityTarget (plan 053): every place that states the antigravity
// target's minimum says agyNote; craze:neon and craze:delegate answer an old
// craze's unknown-provider refusal with their own too-old line, ahead of the
// general one; and the plan-mode and unattended caveats are stated.
func TestAntigravityTarget(t *testing.T) {
	root := repoRoot(t)
	for _, tc := range []struct{ name, line string }{
		{"neon", "`this craze is too old; craze:neon needs " + agyNote + "`"},
		{"delegate", "`this craze is too old; the antigravity target needs " + agyNote + "`"},
	} {
		fm, body, err := frontmatter(readFile(t, root, "agents/"+tc.name+".md"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(fm["description"], agyNote) {
			t.Errorf("agents/%s.md: description does not say %s", tc.name, agyNote)
		}
		rule := strings.Index(body, tc.line)
		general := strings.Index(body, "this craze is too old; the plugin needs")
		if rule < 0 || general < 0 || rule > general || !strings.Contains(body, agyUnknown) {
			t.Errorf("agents/%s.md: no %s rule on %s ahead of the general one", tc.name, tc.line, agyUnknown)
		}
	}
	fm, _, err := frontmatter(readFile(t, root, "skills/craze/SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fm["description"], agyNote) {
		t.Errorf("skills/craze/SKILL.md: description does not say %s", agyNote)
	}
	for rel, wants := range map[string][]string{
		"agents/delegate.md":                  {"on antigravity craze does not stop agy from editing in plan mode"},
		"skills/craze/SKILL.md":               {agyNote, agyUnknown, "On antigravity the plan mode is agy's own", "On antigravity, a sub-agent agy launched"},
		"skills/craze/references/commands.md": {agyNote, agyUnknown, "On `antigravity` it is agy's own plan mode"},
	} {
		text := readFile(t, root, rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not contain %s", rel, want)
			}
		}
	}
}

// TestCodexTarget (plan 054): every place that states the codex target's
// minimum says codexNote; craze:delegate answers an old craze's unknown-provider
// refusal with its own too-old line, ahead of the general one; and the
// read-only sandbox and self-delegation details are stated.
func TestCodexTarget(t *testing.T) {
	root := repoRoot(t)
	delegateLine := "`this craze is too old; the codex target needs " + codexNote + "`"
	fm, body, err := frontmatter(readFile(t, root, "agents/delegate.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fm["description"], codexNote) {
		t.Errorf("agents/delegate.md: description does not say %s", codexNote)
	}
	rule := strings.Index(body, delegateLine)
	general := strings.Index(body, "this craze is too old; the plugin needs")
	if rule < 0 || general < 0 || rule > general || !strings.Contains(body, codexUnknown) {
		t.Errorf("agents/delegate.md: no %s rule on %s ahead of the general one", delegateLine, codexUnknown)
	}
	skillFM, _, err := frontmatter(readFile(t, root, "skills/craze/SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(skillFM["description"], codexNote) {
		t.Errorf("skills/craze/SKILL.md: description does not say %s", codexNote)
	}
	for rel, wants := range map[string][]string{
		"agents/delegate.md":                  {"`ultra`", "a codex session runs under the user's own Codex settings"},
		"skills/craze/SKILL.md":               {codexNote, codexUnknown, "CODEX_THREAD_ID", "Codex's own sub-agents", "| `codex` |"},
		"skills/craze/references/commands.md": {codexNote, codexUnknown, "`codex`"},
		"docs/getting-started/claude-code.md": {codexNote, "codex: unpriced, on your ChatGPT or OpenAI account"},
	} {
		text := readFile(t, root, rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not contain %s", rel, want)
			}
		}
	}
}

// presetRef is a craze:<name> reference in prose.
var presetRef = regexp.MustCompile(`craze:([a-z][a-z0-9-]*)`)

// notPresets are craze:<name> spellings that name no preset on purpose:
// craze:claude is named only to say there is none, and craze:craze is the
// skill's own name in Claude Code (/craze:craze).
var notPresets = map[string]bool{"claude": true, "craze": true}

// checkPresetRefs returns what is wrong with a file's craze:<name>
// references: each must name one of agents, so a preset that is removed
// cannot linger in another's prose (neon's mode=ask refusal once pointed at
// craze:cursor).
func checkPresetRefs(text string, agents []string) []string {
	var bad []string
	for _, m := range presetRef.FindAllStringSubmatch(text, -1) {
		if !notPresets[m[1]] && !slices.Contains(agents, m[1]) {
			bad = append(bad, "names craze:"+m[1]+", which is not an agent")
		}
	}
	return bad
}

// pluginTexts are the files that describe the plugin's agents and targets,
// by path: every agent, the skill and its reference, the manifests and the
// plugin page.
func pluginTexts(t *testing.T, root string) map[string]string {
	t.Helper()
	texts := map[string]string{}
	for _, name := range wantAgents {
		rel := "agents/" + name + ".md"
		texts[rel] = readFile(t, root, rel)
	}
	for _, rel := range []string{"skills/craze/SKILL.md", "skills/craze/references/commands.md",
		".claude-plugin/plugin.json", ".claude-plugin/marketplace.json", "docs/getting-started/claude-code.md"} {
		texts[rel] = readFile(t, root, rel)
	}
	return texts
}

// TestCursorRetired (plan 060 C1, A2, A7, B1, B3): the cursor provider is
// gone, so no plugin file offers it as a target, runs cursor-agent or names a
// preset for it, and every craze:<name> names an agent that exists;
// craze:delegate answers a cursor target with the pointer to grok; the
// effort lists carry none and minimal; Cursor as a caller is grok's
// everywhere (the skill's description and host table, the plugin page's, and
// every agent's no-self rule, which TestAgents pins as noSelfRule); and the
// skill and the plugin page say grok is told by GROK_AGENT=1 (grok used to
// set no marker craze trusted) while Cursor's editor, whose CURSOR_AGENT
// craze does not read, keeps the rule as text. Every claim that holds only
// for the craze that ships plan 060 states grokNote beside it. The README's
// and the docs index's plugin lines no longer list Cursor beside Grok.
func TestCursorRetired(t *testing.T) {
	root := repoRoot(t)
	for rel, text := range pluginTexts(t, root) {
		for _, banned := range []string{"craze:cursor", "--provider cursor", "cursor-agent", "Cursor on `cursor`",
			"`native`, `cursor`", "native, cursor", "sets no marker"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s still contains %s", rel, banned)
			}
		}
		for _, bad := range checkPresetRefs(text, wantAgents) {
			t.Errorf("%s: %s", rel, bad)
		}
	}
	fm, _, err := frontmatter(readFile(t, root, "agents/delegate.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fm["description"], "effort=<none|minimal|low|medium|high|xhigh|max|ultra>") {
		t.Error("agents/delegate.md: description's effort list does not start none|minimal")
	}
	skillFM, _, err := frontmatter(readFile(t, root, "skills/craze/SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(skillFM["description"], "Cursor and Grok are grok") {
		t.Error("skills/craze/SKILL.md: description does not say Cursor and Grok are grok")
	}
	for rel, wants := range map[string][]string{
		"agents/delegate.md": {"`<e>` is `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` or `ultra`",
			"`delegate: invalid target line: cursor is retired; Cursor's models run on grok: target: grok composer-2.5`"},
		"skills/craze/SKILL.md": {"effort=<none|minimal|low|medium|high|xhigh|max|ultra>", "| Cursor | `grok`",
			"a standalone grok by `GROK_AGENT=1` (" + grokNote, "A craze 0.6.1 or older does not read `GROK_AGENT`",
			"craze does not read `CURSOR_AGENT`", "target: grok composer-2.5",
			"There is no `cursor` target in " + grokNote, "`--fast` on grok needs " + grokNote,
			"Cursor's models now run on grok: --provider grok --model composer-2.5"},
		"skills/craze/references/commands.md": {"`none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` and `ultra`",
			"`cursor` is retired in " + grokNote, "`unknown provider \"cursor\"` (" + grokNote + ")",
			"`--fast` on grok needs " + grokNote,
			"craze: unknown provider \"cursor\" (want grok, claude, antigravity, codex, or native); Cursor's models now run on grok: --provider grok --model composer-2.5"},
		"docs/getting-started/claude-code.md": {"(`none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, `ultra`)",
			"| Cursor | `grok`", "a standalone `grok` by `GROK_AGENT=1` (" + grokNote,
			"from Grok on a craze 0.6.1 or older", "craze does not read `CURSOR_AGENT`",
			"target: grok composer-2.5", "the seven agents"},
	} {
		text := readFile(t, root, rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not contain %s", rel, want)
			}
		}
	}
	var manifest struct {
		Keywords []string `json:"keywords"`
	}
	if err := json.Unmarshal([]byte(readFile(t, root, ".claude-plugin/plugin.json")), &manifest); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(manifest.Keywords, "cursor") {
		t.Errorf("plugin.json keywords %v still list cursor", manifest.Keywords)
	}
	// The overview pages' plugin lines list the targets too; "Grok, Cursor"
	// is how they listed cursor as one.
	for _, rel := range []string{"README.md", "docs/index.md"} {
		if strings.Contains(oneLine(readFile(t, root, rel)), "Grok, Cursor") {
			t.Errorf("%s still lists Cursor as a target beside Grok", rel)
		}
	}
}

// oneLine is text with every run of white space made one space, so a phrase
// matches across a markdown line wrap.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// cursorWord is cursor as a word, in any case: `cursor`, Cursor's,
// "cursor" — not CURSOR_AGENT, whose underscore joins the word.
var cursorWord = regexp.MustCompile(`(?i)\bcursor\b`)

// cursorAllowed are the only phrases in which the plugin's own files may still
// say cursor (plan 060): Cursor as a caller, which runs on grok; Cursor's
// models, sign-in, CLI and editor beside the unified grok build; and the
// retirement notes. A cursor anywhere else — a target list, a provider-table
// row, a manifest's description — is the retired provider come back.
// TestNoStrayCursor holds every entry to a cursor and to a file that still
// uses it, so the list stays the minimum.
var cursorAllowed = []string{
	// Cursor as a caller: the no-self rule, the host table, callers by name.
	"Cursor and Grok on `grok`",
	"Cursor and Grok are grok",
	"| Cursor | `grok`",
	"Cursor's own sub-agents",
	"Claude Code, Cursor, Grok",
	"(Cursor, Grok,",
	// The unified grok build: Cursor's models, its sign-in, CLI and editor.
	"Cursor's models",
	"signed in through Cursor",
	"Cursor's CLI",
	"Cursor's unified build",
	"Cursor's editor",
	// The retirement notes.
	"`cursor` is not a provider any more",
	"for `cursor`, reply with exactly",
	"invalid target line: cursor is retired",
	"There is no `cursor` target",
	"still accepts `cursor`",
	"`cursor` is retired in",
	"unknown provider \"cursor\"",
	"the cursor target is gone",
}

// strayCursors returns each cursor in text outside cursorAllowed, with the
// words around it.
func strayCursors(text string) []string {
	rest := oneLine(text)
	for _, phrase := range cursorAllowed {
		rest = strings.ReplaceAll(rest, phrase, "\x00")
	}
	var bad []string
	for _, loc := range cursorWord.FindAllStringIndex(rest, -1) {
		from, to := max(0, loc[0]-40), min(len(rest), loc[1]+40)
		bad = append(bad, strconv.Quote(strings.ReplaceAll(rest[from:to], "\x00", "…")))
	}
	return bad
}

// TestNoStrayCursor (plan 060): the plugin's own files — every agent, the
// skill and its references, both manifests — say cursor only in the phrases
// cursorAllowed lists.
func TestNoStrayCursor(t *testing.T) {
	root := repoRoot(t)
	var rels []string
	for _, pattern := range []string{"agents/*.md", "skills/craze/*.md", "skills/craze/references/*.md", ".claude-plugin/*.json"} {
		files, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			rel, _ := filepath.Rel(root, f)
			rels = append(rels, rel)
		}
	}
	all := ""
	for _, rel := range rels {
		text := readFile(t, root, rel)
		all += oneLine(text) + "\n"
		for _, bad := range strayCursors(text) {
			t.Errorf("%s says cursor outside the allowed phrases: %s", rel, bad)
		}
	}
	for _, phrase := range cursorAllowed {
		if !cursorWord.MatchString(phrase) {
			t.Errorf("allowed phrase %q holds no cursor", phrase)
		}
		if !strings.Contains(all, phrase) {
			t.Errorf("allowed phrase %q is in no plugin file: drop it", phrase)
		}
	}
}

// presetFlagsLine is a preset's own flags, stated once.
var presetFlagsLine = regexp.MustCompile("(?m)^Flags for this agent: `([^`]*)`$")

// providerFlag is a --provider with a concrete value (not a <placeholder>).
var providerFlag = regexp.MustCompile(`--provider ([a-z][a-z0-9-]*)`)

// checkPresetFlags returns what is wrong with a preset's own flags (every
// agent but delegate): one `Flags for this agent:` line, whose --provider is
// one of providers and whose --model is given and named in the description,
// and every craze new line carrying exactly those flags.
func checkPresetFlags(text string, providers []string) []string {
	fm, body, err := frontmatter(text)
	if err != nil {
		return []string{err.Error()}
	}
	lines := presetFlagsLine.FindAllStringSubmatch(body, -1)
	if len(lines) != 1 {
		return []string{fmt.Sprintf("has %d `Flags for this agent:` lines, want 1", len(lines))}
	}
	flags := lines[0][1]
	words := strings.Fields(flags)
	value := func(name string) string {
		i := slices.Index(words, name)
		if i < 0 || i+1 >= len(words) || strings.HasPrefix(words[i+1], "-") {
			return ""
		}
		return words[i+1]
	}
	var bad []string
	if p := value("--provider"); !slices.Contains(providers, p) {
		bad = append(bad, fmt.Sprintf("--provider %q is not one craze registers %v", p, providers))
	}
	if model := value("--model"); model == "" {
		bad = append(bad, "the flags give no --model")
	} else if !strings.Contains(fm["description"], model) {
		bad = append(bad, "description does not name the model "+model)
	}
	runs := 0
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "craze new ") {
			runs++
			if !strings.Contains(line, " "+flags+" ") {
				bad = append(bad, "a craze new line does not carry "+flags+": "+line)
			}
		}
	}
	if runs == 0 {
		bad = append(bad, "has no craze new line")
	}
	return bad
}

// TestPresetFlags: each preset runs a provider craze registers, on a model it
// names, the same flags on every craze new line; and every --provider any
// plugin file spells out is a registered provider.
func TestPresetFlags(t *testing.T) {
	root := repoRoot(t)
	providers := agent.ProviderNames()
	for _, name := range wantAgents {
		if name == "delegate" {
			continue
		}
		for _, bad := range checkPresetFlags(readFile(t, root, "agents/"+name+".md"), providers) {
			t.Errorf("agents/%s.md: %s", name, bad)
		}
	}
	for rel, text := range pluginTexts(t, root) {
		for _, m := range providerFlag.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(providers, m[1]) {
				t.Errorf("%s: --provider %s is not one craze registers %v", rel, m[1], providers)
			}
		}
	}
}

// TestManifestPathsExist: a manifest that lists the plugin's components by
// path — plugin.json, or a marketplace entry, whose paths are against the
// plugin's source ./ — lists only paths that exist, so a removed preset (the
// cursor preset, plan 060) cannot stay listed.
func TestManifestPathsExist(t *testing.T) {
	root := repoRoot(t)
	var plugin map[string]any
	if err := json.Unmarshal([]byte(readFile(t, root, ".claude-plugin/plugin.json")), &plugin); err != nil {
		t.Fatal(err)
	}
	var market struct {
		Plugins []map[string]any `json:"plugins"`
	}
	if err := json.Unmarshal([]byte(readFile(t, root, ".claude-plugin/marketplace.json")), &market); err != nil {
		t.Fatal(err)
	}
	entries := map[string]map[string]any{"plugin.json": plugin}
	for i, p := range market.Plugins {
		entries[fmt.Sprintf("marketplace.json plugins[%d]", i)] = p
	}
	for where, entry := range entries {
		for _, key := range []string{"agents", "skills", "commands"} {
			var paths []string
			switch v := entry[key].(type) {
			case nil:
			case string:
				paths = []string{v}
			case []any:
				for _, p := range v {
					s, ok := p.(string)
					if !ok {
						t.Errorf("%s: %s lists %v, not a path", where, key, p)
						continue
					}
					paths = append(paths, s)
				}
			default:
				t.Errorf("%s: %s is %v, not a path or a list of paths", where, key, v)
			}
			for _, p := range paths {
				if _, err := os.Stat(filepath.Join(root, p)); err != nil {
					t.Errorf("%s: %s lists %s, which does not exist", where, key, p)
				}
			}
		}
	}
}

// TestCheckersRefuse proves the checkers above can fail: each broken input
// is reported, so a passing TestAgents is not vacuous.
func TestCheckersRefuse(t *testing.T) {
	good := "---\nname: x\ndescription: \"d\"\ntools: Bash, Write\nmodel: haiku\neffort: high\n---\n" +
		"EVERY message you receive is forwarded to craze Never reply from what you already know ## Follow-ups\n\nEVERY message after the first is forwarded too exactly 12 characters <12 hex digits> timeout: 600000 --max-message 20000 --remove-prompt-file craze ≥ " + wrapperMinCraze + "\n"
	if bad := checkAgent(good); len(bad) != 0 {
		t.Fatalf("good agent refused: %v", bad)
	}
	cases := map[string]string{
		"no timeout":     strings.Replace(good, "timeout: 600000", "", 1),
		"wrong model":    strings.Replace(good, "model: haiku", "model: opus", 1),
		"no effort":      strings.Replace(good, "effort: high\n", "", 1),
		"no tools":       strings.Replace(good, "tools: Bash, Write\n", "", 1),
		"no description": strings.Replace(good, "description: \"d\"\n", "", 1),
		"no frontmatter": "just text",
		"unquoted colon": strings.Replace(good, "description: \"d\"\n", "description: a native (x): use it\n", 1),
	}
	for name, text := range cases {
		if len(checkAgent(text)) == 0 {
			t.Errorf("%s: checkAgent accepted it", name)
		}
	}
	if len(checkAgent(strings.Replace(good, "Never reply from what you already know", "", 1))) == 0 {
		t.Error("checkAgent accepted a body without the forward-everything rule")
	}
	if len(checkAllowList("Write(/tmp/craze-delegate-*)", true)) != 2 {
		t.Error("checkAllowList accepted the Write rule")
	}
	if len(checkAllowList("no rule here", false)) != 0 {
		t.Error("checkAllowList refused a file that need not list the rule")
	}
	if len(checkAgent(strings.Replace(good, "<12 hex digits>", "3fa91c07be42", 1))) == 0 {
		t.Error("checkAgent accepted a body with no placeholder")
	}
	agent := "---\nname: x\n---\n" + noSelfRule + "\n\n" + forwardMandate + "\nExit 2 and stderr says `this agent already runs on`: reply with the stderr text exactly, and stop.\n"
	if bad := checkNoSelfRule(agent); len(bad) != 0 {
		t.Errorf("checkNoSelfRule refused a good opening: %v", bad)
	}
	if len(checkNoSelfRule(strings.Replace(agent, noSelfRule+"\n\n", "", 1))) == 0 {
		t.Error("checkNoSelfRule accepted a body without the rule")
	}
	if len(checkNoSelfRule("---\nname: x\n---\n"+forwardMandate+"\n\n"+noSelfRule)) == 0 {
		t.Error("checkNoSelfRule accepted the rule after the forwarding mandate")
	}
	if len(checkSkill("---\nname: x\n---\nbody")) == 0 {
		t.Error("checkSkill accepted a skill with no description")
	}
	// The minimal body stays a good agent, and is not a web agent.
	if len(checkWebAgent("sol", good)) == 0 {
		t.Error("checkWebAgent accepted a body with no web= support")
	}
	if len(checkNoWebAgent("grok", "x --web-search")) != 2 {
		t.Error("checkNoWebAgent accepted a web flag and no refusal")
	}
	if len(checkNoWebAgent("grok", "grok: web= applies to the native provider")) != 0 {
		t.Error("checkNoWebAgent refused a good agent")
	}
	refs := "use craze:grok or craze:delegate; there is no craze:claude, and /craze:craze is the skill; craze: not a ref"
	if bad := checkPresetRefs(refs, wantAgents); len(bad) != 0 {
		t.Errorf("checkPresetRefs refused good references: %v", bad)
	}
	if len(checkPresetRefs("use craze:grok, craze:cursor or craze:sol", wantAgents)) != 1 {
		t.Error("checkPresetRefs accepted a reference to an agent that does not exist")
	}
	if bad := strayCursors("Claude Code runs on `claude`, Cursor\nand Grok on `grok`; CURSOR_AGENT"); len(bad) != 0 {
		t.Errorf("strayCursors refused allowed phrases, one across a line wrap: %v", bad)
	}
	if len(strayCursors("the provider: `native`, `grok`, `cursor` or `claude`; Grok, Cursor's models")) != 1 {
		t.Error("strayCursors accepted cursor in a target list")
	}
	preset := "---\nname: x\ndescription: \"on m-1\"\n---\nFlags for this agent: `--provider grok --model m-1`\n\n" +
		"craze new --wait --provider grok --model m-1 --prompt-file p\n"
	providers := []string{"grok", "native"}
	if bad := checkPresetFlags(preset, providers); len(bad) != 0 {
		t.Errorf("checkPresetFlags refused a good preset: %v", bad)
	}
	for name, text := range map[string]string{
		"unregistered provider": strings.ReplaceAll(preset, "--provider grok", "--provider xai"),
		"no model":              strings.ReplaceAll(preset, " --model m-1", ""),
		"empty model":           strings.Replace(preset, "--model m-1`", "--model `", 1),
		"model not described":   strings.Replace(preset, "on m-1", "on a model", 1),
		"a run without flags":   strings.Replace(preset, "--provider grok --model m-1 --prompt-file", "--prompt-file", 1),
	} {
		if len(checkPresetFlags(text, providers)) == 0 {
			t.Errorf("%s: checkPresetFlags accepted it", name)
		}
	}
}
