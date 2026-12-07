package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/backend"
	"github.com/charliek/craze/internal/hostspawn"
	"github.com/charliek/craze/internal/protocol"
	"github.com/charliek/craze/internal/retired"
	"github.com/charliek/craze/internal/rundir"
	"github.com/charliek/craze/internal/sessions"
	"github.com/charliek/craze/internal/tui"
)

// The retired cursor provider at the command line (plan 060 A2–A7): what a
// person who still says cursor meets, and what craze no longer offers.

// cursorNote is the retirement's note, the words every refusal naming cursor
// appends.
const cursorNote = "Cursor's models now run on grok: --provider grok --model composer-2.5"

// cursorRefusal is every command's refusal of --provider cursor.
const cursorRefusal = `craze: unknown provider "cursor" (want grok, claude, antigravity, codex, or native); ` + cursorNote

// cursorWarning is the default path's warning for a retired id from source.
func cursorWarning(source string) string {
	return `craze: provider "cursor" (` + source + `) is retired — Cursor's models now run on grok; using grok. ` +
		`Set provider = "grok" or pick one with /provider.` + "\n"
}

// TestProviderCursorIsRefusedWithTheNote (A-2): --provider cursor is the
// unknown-provider usage error, exit 2, with the note after it — on the TUI,
// prompt, frame, new, new --wait and serve — and an id never known keeps the
// plain words. Negative control: retiredSuffix answering "" fails every case.
func TestProviderCursorIsRefusedWithTheNote(t *testing.T) {
	_, ws := serveHome(t)
	isolateRunEnv(t)
	cmd, f := parseTUIFlags(t, "--provider", "cursor", "--workspace", ws)
	if code, msg := exitCode(t, runTUI(cmd, f, hostEnv{})); code != 2 || msg != cursorRefusal {
		t.Fatalf("craze --provider cursor: exit %d %q, want 2 %q", code, msg, cursorRefusal)
	}
	for _, argv := range [][]string{
		{"prompt", "--provider", "cursor", "hi"},
		{"frame", "--provider", "cursor"},
		{"new", "--provider", "cursor", "-C", ws, "hi"},
		{"new", "--wait", "--provider", "cursor", "-C", ws, "hi"},
	} {
		stdout, stderr, code := executeIn(argv, noStdin())
		if code != 2 || stderr != cursorRefusal+"\n" || stdout != "" {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q; want 2 %q", argv, code, stdout, stderr, cursorRefusal)
		}
	}
	r := runServeIn(t, hostEnv{}, "--provider", "cursor", "--workspace", ws)
	if code, msg := exitCode(t, r.result(t, serveStep)); code != 2 || msg != cursorRefusal {
		t.Fatalf("craze serve --provider cursor: exit %d %q", code, msg)
	}
	const plain = `craze: unknown provider "nosuch" (want grok, claude, antigravity, codex, or native)`
	if _, stderr, code := executeIn([]string{"prompt", "--provider", "nosuch", "hi"}, noStdin()); code != 2 || stderr != plain+"\n" {
		t.Fatalf("--provider nosuch: exit %d %q", code, stderr)
	}
}

// TestServeLoadOfACursorSessionIsExplained (A-2, A-4): craze serve --load
// cursor:<id> and --load of a craze id whose row is cursor's are exit 1, the
// session's provider named and the note after; a provider never known is
// still the usage error. Negative control: dropping either retired branch in
// serve_cmd.go fails its case.
func TestServeLoadOfACursorSessionIsExplained(t *testing.T) {
	env, ws := serveHome(t)
	const id = "0199aaaa-bbbb-7ccc-8ddd-0000000000c1"
	seedIndexRow(t, sessions.Row{SessionID: "c-1", Provider: "cursor", CWD: absDir(ws), CrazeID: id, Title: "a cursor one"})
	for _, tc := range []struct {
		load string
		code int
		msg  string
	}{
		{"cursor:c-1", 1, `craze serve: --load "cursor:c-1": that session's provider "cursor" is not one this craze can resume; ` + cursorNote},
		{id, 1, `craze serve: --load "` + id + `": that session's provider "cursor" is not one this craze can resume; ` + cursorNote},
		{"nosuch:c-1", 2, `craze serve: --load "nosuch:c-1": unknown provider "nosuch" (want ` + providerIDs + ")"},
	} {
		r := runServeIn(t, hostEnv{}, "--load", tc.load)
		if code, msg := exitCode(t, r.result(t, serveStep)); code != tc.code || msg != tc.msg {
			t.Fatalf("craze serve --load %s: exit %d %q, want %d %q", tc.load, code, msg, tc.code, tc.msg)
		}
	}
	if entries, _ := rundir.Hosts(env); len(entries) != 0 {
		t.Fatalf("a refused load left hosts behind: %+v", entries)
	}
}

// TestASavedCursorRowIsExplainedWhenNamed (A-2, A-4): the session list's
// check of a saved row (savedRunnable) and craze new --load of a cursor
// session's exact id refuse it with the note; another provider craze does not
// know keeps the plain words. Negative control: retiredSuffix answering ""
// fails the savedRunnable half; newLoadRow without its retired check says "no
// saved session" and fails the --load half.
func TestASavedCursorRowIsExplainedWhenNamed(t *testing.T) {
	_, ws := serveHome(t)
	_, err := savedRunnable(sessions.Row{SessionID: "c-1", Provider: "cursor", CWD: ws})
	want := `craze: that session's provider "cursor" is not one this craze can resume; ` + cursorNote
	if err == nil || err.Error() != want {
		t.Fatalf("savedRunnable(cursor): %v, want %q", err, want)
	}
	if _, err := savedRunnable(sessions.Row{SessionID: "n-1", Provider: "nosuch", CWD: ws}); err == nil ||
		err.Error() != `craze: that session's provider "nosuch" is not one this craze can resume` {
		t.Fatalf("savedRunnable(nosuch): %v", err)
	}

	const id = "0199c0de-cccc-7000-8000-0000cccc0001"
	writeSavedIndex(t, savedRow(id, "cursor", "c-sid", ws, "a cursor one", time.Minute),
		savedRow("", "cursor", "c-legacy", ws, "", 2*time.Minute))
	refusal := `craze new: that session's provider "cursor" is not one this craze can resume; ` + cursorNote + "\n"
	for _, load := range []string{id, "cursor:c-sid", "c-sid", "cursor:c-legacy"} {
		stdout, stderr, code := loadIn(noStdin(), load)
		if code != 1 || stderr != refusal || stdout != "" {
			t.Fatalf("craze new --load %s: exit %d, stdout %q, stderr %q; want 1 %q", load, code, stdout, stderr, refusal)
		}
	}
	// A short id is a search, and a cursor row is no candidate.
	if _, stderr, code := loadIn(noStdin(), "cccc0001"); code != 1 || stderr != "craze new: no saved session cccc0001 (craze ps --saved lists them)\n" {
		t.Fatalf("craze new --load cccc0001: exit %d %q", code, stderr)
	}
}

// TestSavedCursorRowsAreNeverOffered (A-4): a saved cursor row is not what
// --continue loads, not in --resume's list and not in craze ps --saved —
// the grok row beside it is — and it stays in the index.
func TestSavedCursorRowsAreNeverOffered(t *testing.T) {
	indexHome(t)
	ws := t.TempDir()
	seedRow(t, sessions.Row{SessionID: "grok-1", Provider: "grok", CWD: ws, Title: "grok row", TitleKind: sessions.TitleKindAgent}, time.Hour)
	seedRow(t, sessions.Row{SessionID: "cursor-1", Provider: "cursor", CWD: ws, Title: "cursor row", TitleKind: sessions.TitleKindAgent}, time.Minute)
	if _, built, err := runResolveLoad(t, ws, "--continue"); err != nil || len(built) != 1 || built[0].LoadSessionID != "grok-1" {
		t.Fatalf("--continue built %+v (%v), want the grok row", built, err)
	}
	cfg, _, err := runResolveLoad(t, ws, "--resume")
	if err != nil || len(cfg.Resume) != 1 || cfg.Resume[0].SessionID != "grok-1" {
		t.Fatalf("--resume offered %+v (%v), want the grok row alone", cfg.Resume, err)
	}
	stdout, _, code := executeErr([]string{"ps", "--saved", "--no-hub", "--json", "-C", ws})
	var res protocol.SavedResult
	if code != 0 || json.Unmarshal([]byte(stdout), &res) != nil || len(res.Sessions) != 1 || res.Sessions[0].Provider != "grok" ||
		res.Sessions[0].ProviderSessionID != "grok-1" {
		t.Fatalf("craze ps --saved exited %d: %q, want the grok row alone", code, stdout)
	}
	body, err := os.ReadFile(indexPath(t))
	if err != nil || !strings.Contains(string(body), `"sessionId":"cursor-1"`) {
		t.Fatalf("the cursor row left the index (%v):\n%s", err, body)
	}
}

// TestARetiredDefaultRunsGrokWithAWarning (A-3): provider = "cursor" in
// config.toml, and separately CRAZE_PROVIDER=cursor, resolve to grok — a
// fallback, so nothing is persisted — with the retired warning naming where
// the id came from; "nonsense" is the unknown-provider warning, using grok.
// Negative control: defaultFor without its retired branch fails the first two.
func TestARetiredDefaultRunsGrokWithAWarning(t *testing.T) {
	for _, tc := range []struct {
		name, config, env, warning string
	}{
		{"config.toml", "provider = \"cursor\"\n", "", cursorWarning("config.toml")},
		{"CRAZE_PROVIDER", "", "cursor", cursorWarning("CRAZE_PROVIDER")},
		{"CRAZE_PROVIDER over config.toml", "provider = \"cursor\"\n", "cursor", cursorWarning("CRAZE_PROVIDER")},
		{"nonsense", "provider = \"nonsense\"\n", "", `craze: unknown provider "nonsense", using grok` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crazeHome(t)
			if tc.config != "" {
				writeCrazeConfig(t, tc.config)
			}
			t.Setenv("CRAZE_PROVIDER", tc.env)
			got, stderr, err := providerFor(t, false)
			if err != nil || got.Provider.Name() != "grok" || !got.Fallback || got.Locked {
				t.Fatalf("resolved %+v, %v; want grok, a fallback", got, err)
			}
			if stderr != tc.warning {
				t.Fatalf("stderr %q, want %q", stderr, tc.warning)
			}
		})
	}
}

// TestAPromptOnARetiredDefaultLeavesTheConfig (A-3): craze prompt with no
// --provider and config.toml's provider cursor runs grok, says the warning
// once on stderr — nothing on stdout but the answer — and leaves config.toml
// byte for byte as it was (no persisted default).
func TestAPromptOnARetiredDefaultLeavesTheConfig(t *testing.T) {
	isolateRunEnv(t)
	body := "# mine\nprovider = \"cursor\"\ntheme = \"gruvbox\"\n"
	config := writeCrazeConfig(t, body)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	stdout, stderr, code := executeIn([]string{"prompt", "--agent-bin", fakeAgentPath(t), "--workspace", t.TempDir(), "hi"}, noStdin())
	if code != 0 || stdout != "echo: hi" || stderr != cursorWarning("config.toml") {
		t.Fatalf("craze prompt on a cursor default: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got, err := os.ReadFile(config); err != nil || string(got) != body {
		t.Fatalf("config.toml after the run: %q (%v), want it unchanged", got, err)
	}
}

// TestNewWaitOnARetiredDefault (A-3): craze new --wait with no --provider
// and config.toml's provider cursor starts grok, saying the warning once on
// stderr, and leaves config.toml as it was; a default naming nothing craze
// knows is still refused, exit 1. Negative control: new --wait without its
// retired branch refuses the cursor default as unknown.
func TestNewWaitOnARetiredDefault(t *testing.T) {
	env, ws, _ := unattendedHome(t)
	agents := fmt.Sprintf("host_idle_exit = \"30s\"\nhost_idle_exit_unattended = \"30s\"\n\n[agents]\ngrok = %q\n", fakeAgentPath(t))
	body := "provider = \"cursor\"\n" + agents
	if err := os.WriteFile(filepath.Join(os.Getenv("CRAZE_HOME"), "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRAZE_PROVIDER", "")
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	stdout, stderr, code := executeErr([]string{"new", "--wait", "-C", ws, "do", "it"})
	if code != 0 || stderr != cursorWarning("config.toml") || !strings.HasPrefix(stdout, "echo: do it\n---\ncompleted · ") {
		t.Fatalf("craze new --wait on a cursor default: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	entries, err := rundir.Hosts(env)
	if err != nil || len(entries) != 1 || entries[0].Provider != "grok" {
		t.Fatalf("the hosts: %+v (%v), want one grok host", entries, err)
	}
	if got, err := os.ReadFile(filepath.Join(os.Getenv("CRAZE_HOME"), "config.toml")); err != nil || string(got) != body {
		t.Fatalf("config.toml after the run: %q (%v)", got, err)
	}

	if err := os.WriteFile(filepath.Join(os.Getenv("CRAZE_HOME"), "config.toml"), []byte("provider = \"nonsense\"\n"+agents), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = executeErr([]string{"new", "--wait", "-C", ws, "do", "it"})
	if code != 1 || !strings.Contains(stderr, `"nonsense"`) || strings.Contains(stderr, "retired") {
		t.Fatalf("craze new --wait on a nonsense default: exit %d, stdout %q, stderr %q; want 1, naming it", code, stdout, stderr)
	}
}

// TestHubDefaultProviderOfARetiredConfig (A-3): sessions.createOptions'
// default is the successor's when config.toml names cursor, as the hub's
// create resolves it.
func TestHubDefaultProviderOfARetiredConfig(t *testing.T) {
	writeCrazeConfig(t, "provider = \"cursor\"\n")
	if got := hubDefaultProvider(); got != "grok" {
		t.Fatalf("the hub's default over a cursor config: %q, want grok", got)
	}
}

// TestAHubCreateOnARetiredDefaultLeavesTheConfig (A-3): through a real hub —
// a craze hub child whose hosts are craze serve children over the fake agent
// — craze new with no --provider on config.toml's provider cursor starts a
// grok session and says the retired warning once on stderr, as every default
// path does — under --json too, whose stdout is the create's result alone;
// config.toml is byte for byte as it was once its host has stopped (a host
// saves its provider after its start, and its stop waits for that); and the
// hub's log says the retired line once over every create. Four creates:
// plain; --fast, whose check of the default would bind a provider into the
// create; from Claude Code, whose guard would too; and --json. Negative
// controls: the hub naming grok on its host's command line (create ignoring
// createReq.hostDefault) has the plain create's host save provider = "grok";
// newTargetOf binding the successor has the --fast create's; runNew without
// its warning fails every create's stderr.
func TestAHubCreateOnARetiredDefaultLeavesTheConfig(t *testing.T) {
	serveHome(t)
	body := fmt.Sprintf("# mine\nprovider = \"cursor\"\nhost_idle_exit = \"30s\"\n\n[agents]\ngrok = %q\n", fakeAgentPath(t))
	config := writeCrazeConfig(t, body)
	env := rundir.ProcessEnv()
	hubAsChild(t, cliChildHubHosts+"=1")
	t.Cleanup(func() { stopEveryHost(t, env) })
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	for _, tc := range []struct {
		name, claudeCode string
		flags            []string
	}{
		{"plain", "", nil},
		{"--fast", "", []string{"--fast"}},
		{"from Claude Code", "1", nil},
		{"--json", "", []string{"--json"}},
	} {
		markers(t, "", tc.claudeCode, "")
		argv := append(append([]string{"new"}, tc.flags...), "-C", t.TempDir(), "do", "it")
		stdout, stderr, code := executeErr(argv)
		if code != 0 || stderr != cursorWarning("config.toml") {
			t.Fatalf("%s: craze new exited %d: stdout %q, stderr %q (hub log: %s)", tc.name, code, stdout, stderr, hubLog(env)())
		}
		if tc.name == "--json" {
			var res protocol.CreateResult
			if json.Unmarshal([]byte(stdout), &res) != nil || res.Session.SessionID == "" || strings.Count(stdout, "\n") != 1 {
				t.Fatalf("%s: stdout %q, want the create's result alone", tc.name, stdout)
			}
		} else if !strings.HasPrefix(stdout, "started ") {
			t.Fatalf("%s: stdout %q", tc.name, stdout)
		}
		if e := createdEntry(t, env, ""); e.Provider != "grok" {
			t.Fatalf("%s: the created host's entry %+v, want a grok host", tc.name, e)
		}
		stopEveryHost(t, env)
		if got, err := os.ReadFile(config); err != nil || string(got) != body {
			t.Fatalf("%s: config.toml after the session: %q (%v), want it unchanged", tc.name, got, err)
		}
	}
	if n := strings.Count(hubLog(env)(), `craze: provider "cursor" (config.toml) is retired — `); n != 1 {
		t.Fatalf("the hub's log says the retired line %d times, want once:\n%s", n, hubLog(env)())
	}
}

// TestNewGuardOnARetiredDefault (A-7 with A-3): from a grok caller
// (GROK_AGENT=1 alone), plain craze new with no --provider on config.toml's
// provider cursor — with --fast too, and under --json — is refused as grok,
// the provider that would start, exit 2, as --provider grok is: with no hub
// running, and with one running (whose sessions.createOptions says grok;
// newDefaultTarget answers the config file's retired id without asking it).
// Negative control: newTargetOf answering a retired id as it is lets the
// no-hub cases by, to the hub's failure.
func TestNewGuardOnARetiredDefault(t *testing.T) {
	_, ws := serveHome(t)
	writeCrazeConfig(t, "provider = \"cursor\"\n\n[agents]\ngrok = \"/nonexistent/agent\"\n")
	markers(t, "", "", "1")
	check := func(what string) {
		t.Helper()
		for _, tc := range []struct {
			argv   []string
			asJSON bool
		}{
			{[]string{"-C", ws, "hi"}, false},
			{[]string{"--fast", "-C", ws, "hi"}, false},
			{[]string{"--json", "-C", ws, "hi"}, true},
		} {
			stdout, stderr, code := guardRun(t, tc.argv...)
			// The retired warning comes first, as craze new --wait says it,
			// then the refusal "as grok".
			warn := "craze: " + retired.Warning("cursor", configSource) + "\n"
			rest, ok := strings.CutPrefix(stderr, warn)
			if !ok {
				t.Fatalf("%s%v: stderr %q; want it to start with the retired warning %q", what, tc.argv, stderr, warn)
			}
			wantRefused(t, what+fmt.Sprint(tc.argv), "grok", stdout, rest, code, tc.asJSON)
		}
	}
	check("no hub: ")
	inProcessHub(t, rundir.ProcessEnv(), hubCreates())
	check("a hub running: ")
}

// TestAgentsCursorIsIgnored (A-5): an [agents].cursor entry left in
// config.toml is ignored, with no output — grok's own entry still names its
// binary.
func TestAgentsCursorIsIgnored(t *testing.T) {
	isolateRunEnv(t)
	writeCrazeConfig(t, fmt.Sprintf("[agents]\ncursor = \"/nonexistent/old-agent\"\ngrok = %q\n", fakeAgentPath(t)))
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	stdout, stderr, code := executeIn([]string{"prompt", "--workspace", t.TempDir(), "hi"}, noStdin())
	if code != 0 || stdout != "echo: hi" || stderr != "" {
		t.Fatalf("craze prompt beside [agents].cursor: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// TestPluginDirIsHiddenAndDeprecated (A-6): --plugin-dir still parses —
// repeatable — on the root, prompt, frame and serve, is in no --help, and a
// command given it writes exactly one deprecation line to stderr, whatever
// the count: prompt --json's stdout is what it is without the flag. Negative
// control: warnPluginDir never called fails the stderr checks; the flag not
// hidden fails the help check.
func TestPluginDirIsHiddenAndDeprecated(t *testing.T) {
	root := NewRootCmd()
	cmds := map[string]*cobra.Command{"craze": root}
	for _, sub := range root.Commands() {
		cmds[sub.Name()] = sub
	}
	for _, name := range []string{"craze", "prompt", "frame", "serve"} {
		cmd, ok := cmds[name]
		if !ok {
			t.Fatalf("no %q command", name)
		}
		f := cmd.Flags().Lookup("plugin-dir")
		if f == nil || !f.Hidden || f.Value.Type() != "stringArray" {
			t.Fatalf("%s --plugin-dir: %+v, want a hidden stringArray", name, f)
		}
	}
	for _, argv := range [][]string{{"--help"}, {"prompt", "--help"}, {"frame", "--help"}, {"serve", "--help"}} {
		if out := runHelp(t, argv...); strings.Contains(out, "plugin-dir") {
			t.Fatalf("craze %v names --plugin-dir:\n%s", argv, out)
		}
	}

	isolateRunEnv(t)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	run := func(extra ...string) (string, string, int) {
		argv := append([]string{"prompt", "--json", "--agent-bin", fakeAgentPath(t), "--workspace", t.TempDir()}, extra...)
		return executeIn(append(argv, "hi"), noStdin())
	}
	plainOut, plainErr, code := run()
	if code != 0 || plainErr != "" || !strings.Contains(plainOut, `"echo: "`) {
		t.Fatalf("craze prompt --json: exit %d %q", code, plainErr)
	}
	stdout, stderr, code := run("--plugin-dir", "/p/one", "--plugin-dir", "/p/two")
	if code != 0 || stderr != pluginDirDeprecated+"\n" {
		t.Fatalf("craze prompt --json --plugin-dir: exit %d, stderr %q, want the one deprecation line", code, stderr)
	}
	if !slices.Equal(withoutSeq(t, stdout), withoutSeq(t, plainOut)) {
		t.Fatalf("--plugin-dir moved prompt --json's stdout:\n%s\nwithout it:\n%s", stdout, plainOut)
	}
}

// TestPluginDirOnFrameAndServe (A-6): craze frame given --plugin-dir says
// the deprecation line once on stderr, and its frame on stdout is the one it
// draws without it; craze serve's refusal past it still says the line first.
func TestPluginDirOnFrameAndServe(t *testing.T) {
	isolateRunEnv(t)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	frame := func(extra ...string) (string, string, int) {
		argv := append([]string{"frame", "--cols", "60", "--rows", "12", "--agent-bin", fakeAgentPath(t), "--fake-script", "echo",
			"--keys", "hi<enter><wait:text:echo: hi>", "--freeze", "--timeout", "10s"}, extra...)
		return executeIn(argv, noStdin())
	}
	plainOut, plainErr, code := frame()
	if code != 0 || plainErr != "" || !strings.Contains(plainOut, "echo: hi") {
		t.Fatalf("craze frame: exit %d %q", code, plainErr)
	}
	stdout, stderr, code := frame("--plugin-dir", "/p")
	if code != 0 || stderr != pluginDirDeprecated+"\n" || stdout != plainOut {
		t.Fatalf("craze frame --plugin-dir: exit %d, stderr %q; stdout moved %v", code, stderr, stdout != plainOut)
	}
	_, stderr, code = executeIn([]string{"serve", "--plugin-dir", "/p", "--provider", "cursor"}, noStdin())
	if code != 2 || stderr != pluginDirDeprecated+"\n"+cursorRefusal+"\n" {
		t.Fatalf("craze serve --plugin-dir --provider cursor: exit %d, stderr %q", code, stderr)
	}
}

// TestPluginDirIsNeverForwarded (A-6): a launch given --plugin-dir spawns its
// host with no --plugin-dir — the host's command line is the one a launch
// without it builds. Negative control: serveSpec appending --plugin-dir
// fails it.
func TestPluginDirIsNeverForwarded(t *testing.T) {
	_, with := parseTUIFlags(t, "--plugin-dir", "/p/one", "--provider", "grok", "--workspace", "/w")
	_, without := parseTUIFlags(t, "--provider", "grok", "--workspace", "/w")
	a := hostspawn.Args(serveSpec(with, "", "0123456789ab", "/l"))
	b := hostspawn.Args(serveSpec(without, "", "0123456789ab", "/l"))
	if !slices.Equal(a, b) || slices.ContainsFunc(a, func(s string) bool { return strings.Contains(s, "plugin-dir") }) {
		t.Fatalf("the host's command line with --plugin-dir %q, without %q", a, b)
	}
}

// TestGrokAgentMarksTheCaller (A-7): with GROK_AGENT=1 alone, craze new
// --provider grok is the self-delegation refusal and --provider native goes
// on; craze resolve reports the caller grok. GROK_AGENT=my-agent alone and
// CURSOR_AGENT=1 alone mark no caller.
func TestGrokAgentMarksTheCaller(t *testing.T) {
	_, ws := serveHome(t)
	isolateRunEnv(t)
	markers(t, "", "", "1")
	stdout, stderr, code := guardRun(t, "--provider", "grok", "-C", ws, "hi")
	wantRefused(t, "--provider grok from grok", "grok", stdout, stderr, code, false)
	noHub := regexp.MustCompile(`^craze new: hub: no hub in a test binary[^\n]*\n$`)
	if _, stderr, code := guardRun(t, "--provider", "native", "-C", ws, "hi"); code != 1 || !noHub.MatchString(stderr) {
		t.Fatalf("--provider native from grok: exit %d %q, want the hub's failure", code, stderr)
	}
	// craze resolve's overview exits 1 when no route is eligible, which
	// would make its exit status a fact of the developer's PATH (codex,
	// claude, agy installed or not): a PATH of stub agents only, as
	// TestResolveOffline's, makes the routes' binaries present everywhere.
	stubs := t.TempDir()
	for _, name := range []string{"codex", "claude", "claude-agent-acp", "agy"} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte("#!/bin/sh\nexit 99\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", stubs)
	for _, tc := range []struct {
		name, grokAgent, cursorAgent, want string
	}{
		{"GROK_AGENT=1", "1", "", "caller: grok\n"},
		{"GROK_AGENT=my-agent", "my-agent", "", "caller: unknown\n"},
		{"CURSOR_AGENT=1", "", "1", "caller: unknown\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers(t, "", "", tc.grokAgent)
			t.Setenv("CURSOR_AGENT", tc.cursorAgent)
			stdout, stderr, code := executeIn([]string{"resolve"}, noStdin())
			if code != 0 || !strings.HasPrefix(stdout, tc.want) {
				t.Fatalf("craze resolve: exit %d, stdout %q, stderr %q; want it to start %q", code, stdout, stderr, tc.want)
			}
		})
	}
	_, stderr, code = executeIn([]string{"resolve", "--caller", "cursor"}, noStdin())
	if code == 0 || !strings.Contains(stderr, `caller provider "cursor" is retired; `+cursorNote) {
		t.Fatalf("craze resolve --caller cursor: exit %d %q", code, stderr)
	}
}

// TestASessionListSpawnOnARetiredDefault (A-3): with config.toml's provider
// cursor, the launch's own session runs grok as a fallback, and a new
// session from the session list that inherits that provider — no /provider
// pick (tui.SpawnSpec.ProviderPicked false) — spawns its host with no
// --provider, so the host resolves the same fallback and config.toml is
// byte for byte as it was, its comment kept. One /provider picked is the
// user's choice: its host is told --provider=grok and saves it, as a list's
// new session always has. Negative control: spawnFor passing spec's provider
// whatever was picked has the unpicked host save provider = "grok".
func TestASessionListSpawnOnARetiredDefault(t *testing.T) {
	for _, picked := range []bool{false, true} {
		t.Run(fmt.Sprintf("picked=%v", picked), func(t *testing.T) {
			env, ws, cmds := launchHome(t, nil)
			body := fmt.Sprintf("# mine\nprovider = \"cursor\"\nhost_idle_exit = \"30s\"\n\n[agents]\ngrok = %q\n", fakeAgentPath(t))
			config := writeCrazeConfig(t, body)
			t.Setenv("CRAZE_PROVIDER", "")
			t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
			t.Cleanup(func() { stopEveryHost(t, env) })
			elsewhere := absDir(t.TempDir())
			f := launchFlags(t, ws)
			f.agentBin = ""
			fakeRun(t, func(cfg tui.Config) (tui.Result, error) {
				if !cfg.FallbackDefault || cfg.Provider.Name() != "grok" {
					t.Fatalf("resolved %q, fallback %v; want grok, a fallback", cfg.Provider.Name(), cfg.FallbackDefault)
				}
				// The launch's own session, as the picker's Esc starts it.
				own, err := cfg.NewBackend(cfg.Provider, false)
				if err != nil {
					t.Fatalf("NewBackend: %v", err)
				}
				started(t, own)
				// The session list's new session, as sessNewSpec builds it.
				ref, err := cfg.Sessions.Spawn(tui.SpawnSpec{Workspace: elsewhere, Provider: agent.GrokProvider(), ProviderPicked: picked,
					PermissionMode: backend.PermissionBypass})
				if err != nil {
					t.Fatalf("Spawn: %v", err)
				}
				b, err := cfg.Sessions.Open(ref)
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				go func() {
					for {
						if _, err := b.Read(ctx); err != nil {
							return
						}
					}
				}()
				started(t, b)
				_ = b.Close()
				_ = own.Close()
				return tui.Result{}, nil
			})
			if err := runTUI(nil, f, hostEnv{}); err != nil {
				t.Fatalf("runTUI: %v", err)
			}
			// A host saves its provider after its start, and its stop waits
			// for that.
			stopEveryHost(t, env)
			got, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			if !picked && string(got) != body {
				t.Fatalf("config.toml after the list's unpicked new session: %q, want it unchanged %q", got, body)
			}
			if picked && tui.ConfigProvider() != "grok" {
				t.Fatalf("config.toml after the list's picked new session: %q, want provider = \"grok\" saved", got)
			}
			if argv := argvOf(t, cmds, 1); hasArg(argv, "--provider=") != picked {
				t.Fatalf("the list's host (picked %v) was spawned with %q", picked, argv)
			}
		})
	}
}

// TestAnEndedCursorSessionIsNotOfferedAReload (A-4): a session of the
// retired provider that has ended — its row in the index, no live host — is
// `the session has ended` to craze wait with no reload hint (craze send
// would refuse it), and as a waiting command says its end (endedLine); a
// grok session's still has one. craze send naming it by its whole craze id
// is exit 1 with the retirement's note, as craze new --load answers; its
// short id is a search, and a cursor row no candidate. Negative controls:
// reloadHint without its provider check offers the cursor session a reload;
// sendIndexRow without its retired check says `no session`.
func TestAnEndedCursorSessionIsNotOfferedAReload(t *testing.T) {
	newWaitRig(t, 0)
	const cursorID, grokID = "0199c0de-3333-7000-8000-00000000c0c1", "0199c0de-3333-7000-8000-00000000c0c2"
	now := time.Now()
	for _, row := range []sessions.Row{
		{SessionID: "c-1", Provider: "cursor", CWD: "/w", CrazeID: cursorID, CreatedAt: now, UpdatedAt: now},
		{SessionID: "g-1", Provider: "grok", CWD: "/w", CrazeID: grokID, CreatedAt: now, UpdatedAt: now},
	} {
		if err := (&sessions.Store{}).Upsert(row); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		argv []string
		code int
		want string
	}{
		{[]string{"wait", "00c0c1"}, 1, "craze wait: the session has ended\n"},
		{[]string{"wait", "00c0c2"}, 1, "craze wait: the session has ended (craze send 0000c0c2 <prompt> reloads it)\n"},
		{[]string{"send", cursorID, "hi"}, 1, `craze send: that session's provider "cursor" is not one this craze can resume; ` + cursorNote + "\n"},
		{[]string{"send", "0000c0c1", "hi"}, 1, "craze send: no session 0000c0c1\n"},
	} {
		stdout, stderr, code := executeErr(c.argv)
		if code != c.code || stdout != "" || stderr != c.want {
			t.Errorf("craze %q: exit %d, %q %q; want %d %q", c.argv, code, stdout, stderr, c.code, c.want)
		}
	}
	if got := endedLine(cursorID); got != "the session ended" {
		t.Errorf("endedLine of the cursor session: %q", got)
	}
	if got := endedLine(grokID); got != "the session ended (craze send 0000c0c2 <prompt> reloads it)" {
		t.Errorf("endedLine of the grok session: %q", got)
	}
}

// TestNewLoadOfARetiredSessionNamedExactly (A-4): craze new --load's lookup
// (newLoadRow) explains a retired provider's session named exactly — before
// its partial tiers, so a grok session whose craze id merely ends with the
// name is never opened in its place — and a session whose newest row is
// cursor's is explained by that row when named by an older grok row's
// provider session id, or its grok:<id>, which a load of the session would
// not take. A grok session named exactly, or by its id's end, is found as
// ever. Negative controls: retiredSessionNamed checked only once no tier
// matches opens the grok session for 00abcd; retiredSessionNamed reading
// the named row's own provider says `no saved session g-old`.
func TestNewLoadOfARetiredSessionNamedExactly(t *testing.T) {
	serveHome(t)
	ws := absDir(t.TempDir())
	const grokID, threadID = "0199c0de-aaaa-7000-8000-00000000abcd", "0199c0de-bbbb-7000-8000-0000000bbbb1"
	writeSavedIndex(t,
		savedRow(grokID, "grok", "g-live", ws, "a grok one", time.Minute),
		savedRow("", "cursor", "00abcd", ws, "", 2*time.Minute),
		savedRow(threadID, "cursor", "c-new", ws, "", 3*time.Minute),
		savedRow(threadID, "grok", "g-old", ws, "", 4*time.Minute),
	)
	refusal := `that session's provider "cursor" is not one this craze can resume; ` + cursorNote
	for _, id := range []string{"00abcd", "cursor:00abcd", threadID, "g-old", "grok:g-old", "c-new"} {
		if row, err := newLoadRow(id); err == nil || err.Error() != refusal {
			t.Errorf("newLoadRow(%s) = %+v, %v; want %q", id, row, err, refusal)
		}
	}
	for _, id := range []string{grokID, "g-live", "0abcd"} {
		if row, err := newLoadRow(id); err != nil || row.CrazeID != grokID {
			t.Errorf("newLoadRow(%s) = %+v, %v; want the grok session", id, row, err)
		}
	}
}

// TestRootProviderCursorOffATerminal (A-2): the root command's --provider
// cursor with stdout no terminal — redirected, as a script runs it — is the
// unknown-provider refusal with the note, exit 2, not the non-tty refusal,
// which would hide it; a provider craze has still meets the non-tty one.
// Negative control: root's RunE without its provider check answers the
// non-tty refusal for cursor.
func TestRootProviderCursorOffATerminal(t *testing.T) {
	crazeHome(t)
	for _, tc := range []struct {
		provider, want string
	}{
		{"cursor", cursorRefusal},
		{"grok", "craze: refusing to start TUI on a non-tty"},
	} {
		var stdout bytes.Buffer
		cmd := NewRootCmd()
		cmd.SetIn(&bytes.Buffer{})
		cmd.SetOut(&stdout)
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetArgs([]string{"--provider", tc.provider})
		if code, msg := exitCode(t, cmd.Execute()); code != 2 || msg != tc.want || stdout.Len() != 0 {
			t.Fatalf("craze --provider %s off a terminal: exit %d %q, stdout %q; want 2 %q", tc.provider, code, msg, stdout.String(), tc.want)
		}
	}
}

// TestPsSavedLeavesOutAnOlderHubsCursorRows (A-4): a hub that outlived the
// upgrade — its sessions.saved answering, as the older craze's does, a
// cursor session among the rest — has craze ps --saved list the rest alone,
// in the table and under --json, whose line is then byte for byte what
// --no-hub --json prints over the same index (which never offers it).
// Negative control: psSavedFromHub without its filter prints the cursor row.
func TestPsSavedLeavesOutAnOlderHubsCursorRows(t *testing.T) {
	env, all, _ := psSavedMachine(t)
	creates := hubCreates()
	saved := creates.Saved
	creates.Saved = func(q protocol.SavedParams, logf func(string, ...any)) (protocol.SavedResult, *protocol.Error) {
		res, perr := saved(q, logf)
		if perr == nil {
			old := protocol.SavedSession{ID: "0192f0aa-5555-7000-8000-0000000cccc5", CrazeSessionID: "0192f0aa-5555-7000-8000-0000000cccc5",
				Provider: "cursor", ProviderSessionID: "c-old", Workspace: filepath.Join(env.Home, "a"), CreatedAt: savedSeen, UpdatedAt: savedSeen}
			res.Sessions = append([]protocol.SavedSession{old}, res.Sessions...)
		}
		return res, perr
	}
	inProcessHub(t, env, creates)
	stdout, stderr, code := executeErr([]string{"ps", "--saved"})
	if code != 0 || stderr != "" || strings.Contains(stdout, "cursor") {
		t.Fatalf("craze ps --saved through an older hub exited %d (%q):\n%s", code, stderr, stdout)
	}
	if got := savedTable(t, stdout); fmt.Sprint(got) != fmt.Sprint(all) {
		t.Fatalf("craze ps --saved through an older hub printed\n%s\nwant rows %q", stdout, all)
	}
	viaHub, stderr, code := executeErr([]string{"ps", "--saved", "--json"})
	if code != 0 || stderr != "" || strings.Contains(viaHub, "cursor") {
		t.Fatalf("craze ps --saved --json through an older hub exited %d (%q): %s", code, stderr, viaHub)
	}
	direct, _, code := executeErr([]string{"ps", "--saved", "--json", "--no-hub"})
	if code != 0 || viaHub != direct {
		t.Fatalf("through the hub %q\nwith --no-hub %q", viaHub, direct)
	}
}

// TestReviewProviderCursorIsNamed (A-2): craze review --provider cursor is
// the usage error it was, exit 2, now naming the provider with the
// retirement's note after — not a generic invalid combination; an id never
// known names itself with the plain words. Negative control: routes without
// its provider check lets cursor through to routing, exit 1 with no route.
func TestReviewProviderCursorIsNamed(t *testing.T) {
	_, ws, _ := unattendedHome(t)
	initReviewRepo(t, ws)
	for _, tc := range []struct{ provider, want string }{
		{"cursor", `craze review: unknown provider "cursor" (want ` + providerIDs + "); " + cursorNote},
		{"nosuch", `craze review: unknown provider "nosuch" (want ` + providerIDs + ")"},
	} {
		stdout, stderr, code := executeIn([]string{"review", "--provider", tc.provider, "-C", ws, "look", "at", "it"}, noStdin())
		if code != 2 || stdout != "" || stderr != tc.want+"\n" {
			t.Fatalf("craze review --provider %s: exit %d, stdout %q, stderr %q; want 2 %q", tc.provider, code, stdout, stderr, tc.want)
		}
	}
}
