package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/chatgptauth"
	"github.com/charliek/craze/internal/harness/llm/messagesapi"
	"github.com/charliek/craze/internal/harness/modeltable"
	"github.com/charliek/craze/internal/harness/websearch"
	"github.com/charliek/craze/internal/paths"
	"github.com/charliek/craze/internal/rundir"
)

// chatgptFence is where TestMain points the ChatGPT plan's endpoints: port 9
// of the loopback address (the discard service's, served by nothing on a
// developer's machine or a CI runner), so a request that should never have
// been sent is refused there.
const chatgptFence = "http://127.0.0.1:9"

// init clears the unified grok fake's knobs (cmd/craze-fake-agent/grok.go)
// from the environment the package inherits: one left in a developer's shell
// would change what every test of the default grok fixture sees. A test that
// wants one sets it itself.
func init() {
	for _, knob := range []string{"CRAZE_FAKE_GROK_REPLY_ONLY", "CRAZE_FAKE_GROK_FAST", "CRAZE_FAKE_GROK_PUSH", "CRAZE_FAKE_GROK_LOAD_OPTIONS"} {
		_ = os.Unsetenv(knob)
	}
}

// TestMain is the guard plan 020 R6 asks for. The TUI and `craze prompt`
// journal every session by default, so a test in this package that builds a
// real session without pointing CRAZE_HOME at a temp directory would journal
// into the developer's own craze directory — and lazy creation only delays
// the file to the session's first line. Every such test sets CRAZE_HOME; this
// proves it, by failing the run if a journal written by this test process
// appeared under the real journal directory.
//
// "Real" is computed from the environment the test binary started with,
// before any test rewrites it: the journal directory as craze would resolve
// it (an exported CRAZE_HOME included), and ~/.craze/journal besides, which a
// test that cleared CRAZE_HOME but kept HOME would reach. A new file there
// counts only when its header's pid is this process's, so a craze the
// developer runs at the same time cannot trip the guard, and a file whose
// header cannot be read is left alone for the same reason.
func TestMain(m *testing.M) {
	dirs := realJournalDirs()
	before := journalsIn(dirs)
	// Every TUI run serves a control socket (plan 027 C13), in the runtime
	// base's first usable candidate: $XDG_RUNTIME_DIR/craze on a desktop.
	// A test that reached it would leave its namespace directory in the
	// developer's own runtime directory, so the whole package runs under a
	// short one of its own (never $TMPDIR: sun_path, plan 027 §3.8). A test
	// that wants another sets CRAZE_RUNTIME_DIR itself.
	runtimeDir, err := os.MkdirTemp("/tmp", "czc")
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL: a runtime directory for the package:", err)
		os.Exit(1)
	}
	_ = os.Setenv("CRAZE_RUNTIME_DIR", runtimeDir)
	_ = os.Unsetenv("XDG_RUNTIME_DIR")
	_ = os.Unsetenv(controlSocketEnv)
	// The ordinary craze runs its session in a detached host (plan 030 §3.5).
	// Every test in this package that drives runTUI was written for the TUI
	// that hosts its own session, and keeps testing that path under the
	// opt-out; a launch test turns it back on itself (launch_test.go).
	_ = os.Setenv(detachEnv, "0")
	// A session.stop or a list's cancel to a host that is serving answers at
	// once, but a loaded machine (the whole suite at once, a CI runner) can
	// hold the host's answer past production's spawnStopWait, which then
	// fails a test about what the stop does, not how fast: here the bound is
	// generous, kept under serveStep so a withinStep around a stop still
	// names it. TestStopHostIsBoundedBySpawnStopWait checks the bound itself,
	// against a host that never answers.
	spawnStopWait = generousStopWait
	// The shipped model catalog brings its providers' variable names into
	// every native table (plan 031 §3.13): a key exported in the developer's
	// shell would fund — and change the model list of — a session a test here
	// builds from the process environment. None of them is set for the
	// package; a test that wants one sets it itself.
	names := modeltable.CatalogEnvNames()
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "FAIL: the shipped model catalog names no variables to unset")
		os.Exit(1)
	}
	for _, name := range names {
		_ = os.Unsetenv(name)
	}
	// The ChatGPT plan's endpoints (plan 033 §3.10) are aimed at a loopback
	// port nothing serves, for the package and every craze child it starts:
	// the sign-in's tests stand in for chatgptauth through auth_chatgpt.go's
	// seams, and a path that reached the real package anyway — a native
	// session's model refresh, a sign-in run in a child — gets a refused
	// connection on this machine instead of reaching OpenAI (common.md: fake
	// servers only).
	_ = os.Setenv(chatgptauth.IssuerEnv, chatgptFence)
	_ = os.Setenv(chatgptauth.APIEnv, chatgptFence+"/v1")
	// Anthropic's API (plan 044 P30) the same way: `craze auth login
	// anthropic` and a native session's open fetch the account's model list
	// whenever a key funds the provider, and a test that funds it without a
	// fake of its own (t.Setenv over this) gets a refused connection here.
	_ = os.Setenv(messagesapi.TestAPIEnv, chatgptFence)
	// The web search (plan 051 §B) the same way: its key is not a catalog
	// name, so it is unset by name, and its endpoint is aimed at the fence,
	// so a session offered the web tools without a fake of its own gets a
	// refused connection instead of reaching Exa.
	_ = os.Unsetenv(modeltable.ExaKeyEnv)
	_ = os.Setenv(websearch.TestEndpointEnv, chatgptFence+"/mcp")
	// The macOS login session is pinned to the GUI's for the package and
	// every test child it starts (plan 036): a host whose agent exits at its
	// start says the login-session hint outside it (loginSessionHint), so a
	// host's start failure never depends on the runner's session — a Mac
	// runner's that is not the GUI one, or Linux's, which is not known. A
	// test about the session sets rundir.GUISessionEnv itself, over this.
	_ = os.Setenv(rundir.GUISessionEnv, "1")
	// The caller markers the self-delegation guard reads (plan 052 § J2): a
	// run of the suite from inside Claude Code (CLAUDECODE=1), grok
	// (GROK_AGENT=1) or a craze session would otherwise refuse a test's craze
	// new on that provider. None is set for the package; a test that wants
	// one sets it. CURSOR_AGENT is not read, but is cleared all the same:
	// a test of that (plan 060 A7) sets it itself.
	for _, name := range []string{claudeCodeEnv, grokAgentEnv, "CURSOR_AGENT", antigravityAgentEnv, codexThreadEnv, agent.SessionProviderEnv} {
		_ = os.Unsetenv(name)
	}
	// What grok's billing inference and sign-in order read (plan 060 § B2;
	// resolve_cmd.go's grok probe, agent.GrokSignedIn): the review tests run
	// grok, so a key exported in the developer's shell (XAI_API_KEY, the
	// legacy GROK_CODE_XAI_API_KEY, or CURSOR_API_KEY, which the unified
	// build pays with ahead of its sign-in) would mark their route api_key
	// and block it as paid, and a GROK_HOME, GROK_AUTH_PATH or GROK_AUTH
	// pointing at a real sign-in would undo the inference a test expects.
	// None is set for the package; a test that wants one sets it.
	for _, name := range []string{"XAI_API_KEY", "GROK_CODE_XAI_API_KEY", "CURSOR_API_KEY", "GROK_HOME", "GROK_AUTH_PATH", "GROK_AUTH"} {
		_ = os.Unsetenv(name)
	}
	code := m.Run()
	_ = os.RemoveAll(runtimeDir)
	if leaked := journaledBy(os.Getpid(), dirs, before); len(leaked) > 0 {
		fmt.Fprintln(os.Stderr, "FAIL: a test journaled into the real craze directory; set CRAZE_HOME to a temp dir in it:")
		for _, path := range leaked {
			fmt.Fprintln(os.Stderr, "\t"+path)
		}
		code = 1
	}
	os.Exit(code)
}

// TestTheLoginSessionIsPinned (plan 036): TestMain pins the macOS login
// session to the GUI's for the package, so a host's login-session hint never
// depends on the machine's own session, on either OS: known, and the GUI's,
// here too where it would not be known.
func TestTheLoginSessionIsPinned(t *testing.T) {
	if _, gui, known := rundir.GUISession(); !gui || !known {
		t.Fatalf("the package's login session: gui %v, known %v; want the GUI's, pinned by TestMain (%s=1)", gui, known, rundir.GUISessionEnv)
	}
}

// realJournalDirs is where a test that forgot CRAZE_HOME would journal:
// paths.JournalDir under the starting environment, and the default under
// HOME when that differs.
func realJournalDirs() []string {
	var dirs []string
	if dir := paths.JournalDir(); dir != "" {
		dirs = append(dirs, dir)
	}
	if home := paths.HomeDir(); home != "" {
		if dir := filepath.Join(home, ".craze", "journal"); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// journalsIn is every journal file under dirs: <dir>/<workspace slug>/*.jsonl.
func journalsIn(dirs []string) map[string]bool {
	files := map[string]bool{}
	for _, dir := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dir, "*", "*.jsonl"))
		for _, m := range matches {
			files[m] = true
		}
	}
	return files
}

// journaledBy is every journal file under dirs that was not in before and
// whose header says pid wrote it.
func journaledBy(pid int, dirs []string, before map[string]bool) []string {
	var out []string
	for path := range journalsIn(dirs) {
		if !before[path] && headerPID(path) == pid {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// headerPID is the pid a journal's header line records, or 0 when the first
// line is not a readable header.
func headerPID(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	if !sc.Scan() {
		return 0
	}
	var h struct {
		Type string `json:"type"`
		PID  int    `json:"pid"`
	}
	if json.Unmarshal(sc.Bytes(), &h) != nil || h.Type != "header" {
		return 0
	}
	return h.PID
}
