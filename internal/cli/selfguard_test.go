package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/errkind"
)

// The self-delegation guard (plan 052 § J2, J6): the caller's markers and
// their precedence, the verdict and its override, and each path of craze new
// checked against the provider it would actually start.

// sameProvider is the guard's refusal for provider p, word for word.
func sameProvider(p string) string {
	return "craze: this agent already runs on " + p + "; use your own sub-agent tool for " + p +
		" work, not craze (--allow-same-provider overrides)"
}

// markers sets the caller markers for one case: "" unsets one. Optional
// variadic values are ANTIGRAVITY_AGENT and CODEX_THREAD_ID. CURSOR_AGENT is
// always unset (a case that wants it sets it after).
func markers(t *testing.T, session, claudeCode, grokAgent string, extra ...string) {
	t.Helper()
	agy, codex := "", ""
	if len(extra) > 0 {
		agy = extra[0]
	}
	if len(extra) > 1 {
		codex = extra[1]
	}
	for name, v := range map[string]string{
		agent.SessionProviderEnv: session,
		claudeCodeEnv:            claudeCode,
		grokAgentEnv:             grokAgent,
		"CURSOR_AGENT":           "",
		antigravityAgentEnv:      agy,
		codexThreadEnv:           codex,
	} {
		t.Setenv(name, v)
		if v == "" {
			_ = os.Unsetenv(name)
		}
	}
}

// TestCallerProviderMarkers (plan 060 A7): CRAZE_SESSION_PROVIDER first,
// whatever else is set; then Claude Code's CLAUDECODE=1 or grok's
// GROK_AGENT=1 alone — exactly "1": "true", "grok" or any other value names
// no caller — both together (one launched the other, each inherits the
// other's) name no caller, and neither does a CLAUDECODE that is not 1.
// CURSOR_AGENT is never read: alone it names nobody, and beside GROK_AGENT=1
// (the unified build sets both) the caller is grok.
func TestCallerProviderMarkers(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		session, claudeCode, grokA string
		cursorAgent                string
		want                       string
	}{
		{"nothing", "", "", "", "", ""},
		{"Claude Code", "", "1", "", "", "claude"},
		{"CLAUDECODE not 1", "", "0", "", "", ""},
		{"grok", "", "", "1", "", "grok"},
		{"GROK_AGENT true is none", "", "", "true", "", ""},
		{"GROK_AGENT grok is none", "", "", "grok", "", ""},
		{"CURSOR_AGENT alone is none", "", "", "", "1", ""},
		{"CURSOR_AGENT beside GROK_AGENT=1 is grok", "", "", "1", "1", "grok"},
		{"CURSOR_AGENT beside CLAUDECODE is claude", "", "1", "", "1", "claude"},
		{"both env markers: ambiguous", "", "1", "1", "", ""},
		{"the session marker alone", "grok", "", "", "", "grok"},
		{"the session marker beats CLAUDECODE", "antigravity", "1", "", "", "antigravity"},
		{"the session marker beats GROK_AGENT", "native", "", "1", "", "native"},
		{"the session marker settles the ambiguity", "claude", "1", "1", "", "claude"},
		{"a blank session marker is none", "  ", "1", "", "", "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers(t, tc.session, tc.claudeCode, tc.grokA)
			if tc.cursorAgent != "" {
				t.Setenv("CURSOR_AGENT", tc.cursorAgent)
			}
			if got := callerProvider(os.Getenv); got != tc.want {
				t.Fatalf("callerProvider = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCallerProviderAntigravityMarker: ANTIGRAVITY_AGENT is a third standalone
// marker: alone it names antigravity, with any other marker the caller is
// unknown, and CRAZE_SESSION_PROVIDER still wins.
func TestCallerProviderAntigravityMarker(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		session, claudeCode, grok string
		agy, want                 string
	}{
		{"alone", "", "", "", "1", "antigravity"},
		{"with CLAUDECODE", "", "1", "", "1", ""},
		{"with GROK_AGENT", "", "", "1", "1", ""},
		{"all three", "", "1", "1", "1", ""},
		{"claude and grok, no agy", "", "1", "1", "", ""},
		{"the session marker wins", "grok", "", "", "1", "grok"},
		{"the session marker settles the ambiguity", "antigravity", "1", "", "1", "antigravity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers(t, tc.session, tc.claudeCode, tc.grok, tc.agy)
			if got := callerProvider(os.Getenv); got != tc.want {
				t.Fatalf("callerProvider = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCallerProviderCodexMarker: CODEX_THREAD_ID is a fourth standalone marker
// (plan 054 § E1): alone it names codex, with any other marker the guard stands
// aside, and CRAZE_SESSION_PROVIDER still wins.
func TestCallerProviderCodexMarker(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		session, claudeCode, grok string
		agy, codex, want          string
	}{
		{"alone", "", "", "", "", "019d-thread", "codex"},
		{"with CLAUDECODE", "", "1", "", "", "019d-thread", ""},
		{"with GROK_AGENT", "", "", "1", "", "019d-thread", ""},
		{"with ANTIGRAVITY_AGENT", "", "", "", "1", "019d-thread", ""},
		{"session marker wins", "claude", "", "", "", "019d-thread", "claude"},
		{"session marker settles ambiguity", "codex", "1", "", "", "019d-thread", "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers(t, tc.session, tc.claudeCode, tc.grok, tc.agy, tc.codex)
			if got := callerProvider(os.Getenv); got != tc.want {
				t.Fatalf("callerProvider = %q, want %q", got, tc.want)
			}
		})
	}
	markers(t, "", "", "", "", "t1")
	if err := selfDelegation("codex", false); err == nil || err.Error() != sameProvider("codex") {
		t.Fatalf("codex from CODEX_THREAD_ID = %v, want self-delegation refusal", err)
	}
	if err := selfDelegation("codex", true); err != nil {
		t.Fatalf("--allow-same-provider = %v, want nil", err)
	}
}

// TestSelfDelegationVerdict: the caller's own provider is a usage error, exit
// 2, kind usage, in exactly the plan's words; --allow-same-provider, another
// provider, no caller, no target and an unknown target all pass.
func TestSelfDelegationVerdict(t *testing.T) {
	markers(t, "", "1", "")
	err := selfDelegation("claude", false)
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 || ee.msg != sameProvider("claude") || ee.ErrorInfo().Kind != errkind.Usage {
		t.Fatalf("claude from Claude Code: %#v", err)
	}
	for _, target := range []string{"antigravity", "grok", "native", "", "nosuch"} {
		if err := selfDelegation(target, false); err != nil {
			t.Errorf("%q from Claude Code: %v", target, err)
		}
	}
	if err := selfDelegation("claude", true); err != nil {
		t.Errorf("--allow-same-provider: %v", err)
	}
	markers(t, "grok", "1", "")
	if err := selfDelegation("claude", false); err != nil {
		t.Errorf("claude from a grok session Claude Code started: %v", err)
	}
	if err := selfDelegation("grok", false); err == nil || err.Error() != sameProvider("grok") {
		t.Errorf("grok from a grok session: %v", err)
	}
	markers(t, "", "", "")
	if err := selfDelegation("claude", false); err != nil {
		t.Errorf("no caller: %v", err)
	}
}

// TestNewGuardOnTheHubsDefault: plain craze new with no --provider checks the
// hub's default — and only when there is a caller to check it against — binds
// a default that passes into the create, and leaves none, or an unknown one,
// to the hub's own refusal; a retired one is checked as its successor and
// never bound. --allow-same-provider asks nothing. Negative control:
// newTargetOf answering a retired id as it is, bound, fails the cursor cases.
func TestNewGuardOnTheHubsDefault(t *testing.T) {
	asked := 0
	def := func(id string) func() string {
		return func() string { asked++; return id }
	}
	markers(t, "", "", "")
	if got, err := newGuard(&newFlags{}, "", def("claude")); err != nil || got != "" || asked != 0 {
		t.Fatalf("no caller: %q %v, asked %d", got, err, asked)
	}
	markers(t, "", "1", "")
	if _, err := newGuard(&newFlags{}, "", def("claude")); err == nil || err.Error() != sameProvider("claude") {
		t.Fatalf("a claude default from Claude Code: %v", err)
	}
	if got, err := newGuard(&newFlags{}, "", def("grok")); err != nil || got != "grok" {
		t.Fatalf("a grok default: %q %v, want it bound", got, err)
	}
	for _, id := range []string{"", "nosuch"} {
		if got, err := newGuard(&newFlags{}, "", def(id)); err != nil || got != "" {
			t.Fatalf("default %q: %q %v, want the hub's own answer", id, got, err)
		}
	}
	// A retired default (plan 060 A2) is checked as its successor, and
	// passing, is left to the hub, never bound: named, its session would
	// save it as the default.
	if got, err := newGuard(&newFlags{}, "", def("cursor")); err != nil || got != "" {
		t.Fatalf("a cursor default from Claude Code: %q %v, want it checked as grok and left to the hub", got, err)
	}
	markers(t, "", "", "1")
	if _, err := newGuard(&newFlags{}, "", def("cursor")); err == nil || err.Error() != sameProvider("grok") {
		t.Fatalf("a cursor default from grok: %v, want the refusal of grok", err)
	}
	markers(t, "", "1", "")
	asked = 0
	if got, err := newGuard(&newFlags{allowSame: true}, "", def("claude")); err != nil || got != "" || asked != 0 {
		t.Fatalf("--allow-same-provider: %q %v, asked %d", got, err, asked)
	}
	if got, err := newGuard(&newFlags{}, "claude", def("grok")); err == nil || got != "claude" || asked != 0 {
		t.Fatalf("--provider claude: %q %v, asked %d", got, err, asked)
	}
}

// guardRun is one craze new under the guard: its stdout, stderr and exit.
func guardRun(t *testing.T, argv ...string) (string, string, int) {
	t.Helper()
	return executeIn(append([]string{"new"}, argv...), noStdin())
}

// wantRefused checks a run was the guard's refusal of p: exit 2, its line on
// stderr, and under --json the usage object on stdout.
func wantRefused(t *testing.T, what, p, stdout, stderr string, code int, asJSON bool) {
	t.Helper()
	wantOut := ""
	if asJSON {
		msg, _ := json.Marshal(sameProvider(p))
		wantOut = `{"error":{"message":` + string(msg) + `,"kind":"usage","retryable":false}}` + "\n"
	}
	if code != 2 || stderr != sameProvider(p)+"\n" || stdout != wantOut {
		t.Fatalf("%s: exit %d, stdout %q, stderr %q; want the refusal of %s", what, code, stdout, stderr, p)
	}
}

// TestNewGuardEachPath (R2-6): each path of craze new refuses the caller's own
// provider as the target it would really start — --provider; plain new's
// configured default (no hub runs here); --wait's config.toml default, which
// a conflicting CRAZE_PROVIDER does not move; and --load's saved row — plain
// and under --json, before anything is dialled or spawned.
func TestNewGuardEachPath(t *testing.T) {
	_, ws := serveHome(t)
	isolateRunEnv(t)
	// Every agent binary points nowhere, so a path the guard failed to stop
	// fails to start rather than run a real agent.
	agents := "\n[agents]\ngrok = \"/nonexistent/agent\"\nclaude = \"/nonexistent/agent\"\n"
	writeFileT(t, filepath.Join(os.Getenv("CRAZE_HOME"), "config.toml"), "provider = \"claude\"\n"+agents)
	t.Setenv("CRAZE_PROVIDER", "grok")
	markers(t, "", "1", "")
	for _, asJSON := range []bool{false, true} {
		j := func(argv ...string) []string {
			if asJSON {
				return append([]string{"--json"}, argv...)
			}
			return argv
		}
		stdout, stderr, code := guardRun(t, j("--provider", "claude", "-C", ws, "hi")...)
		wantRefused(t, "--provider claude", "claude", stdout, stderr, code, asJSON)
		stdout, stderr, code = guardRun(t, j("-C", ws, "hi")...)
		wantRefused(t, "the configured default, CRAZE_PROVIDER grok", "claude", stdout, stderr, code, asJSON)
		stdout, stderr, code = guardRun(t, j("--wait", "-C", ws, "hi")...)
		wantRefused(t, "--wait on config.toml's default, CRAZE_PROVIDER grok", "claude", stdout, stderr, code, asJSON)
		stdout, stderr, code = guardRun(t, j("--wait", "--provider", "claude", "-C", ws, "hi")...)
		wantRefused(t, "--wait --provider claude", "claude", stdout, stderr, code, asJSON)
	}

	// A refused --wait has not read its --prompt-file, and leaves it there.
	task := filepath.Join(ws, "task.md")
	writeFileT(t, task, "hi")
	stdout, stderr, code := guardRun(t, "--wait", "--provider", "claude", "-C", ws, "--prompt-file", task, "--remove-prompt-file")
	wantRefused(t, "--wait --prompt-file --remove-prompt-file", "claude", stdout, stderr, code, false)
	if _, err := os.Stat(task); err != nil {
		t.Fatalf("the refused run removed its prompt file: %v", err)
	}

	// From a grok session, the grok default refused and claude let by.
	writeFileT(t, filepath.Join(os.Getenv("CRAZE_HOME"), "config.toml"), "provider = \"grok\"\n"+agents)
	t.Setenv("CRAZE_PROVIDER", "claude")
	markers(t, "grok", "1", "")
	stdout, stderr, code = guardRun(t, "--wait", "-C", ws, "hi")
	wantRefused(t, "--wait on a grok default from grok", "grok", stdout, stderr, code, false)
	stdout, stderr, code = guardRun(t, "-C", ws, "hi")
	wantRefused(t, "plain new on a grok default from grok", "grok", stdout, stderr, code, false)

	// --load: the saved row's provider.
	writeSavedIndex(t, savedRow("0199c0de-aaaa-7000-8000-0000aaaa1111", "claude", "s-a", ws, "", time.Minute))
	markers(t, "", "1", "")
	stdout, stderr, code = loadIn(noStdin(), "aaaa1111")
	wantRefused(t, "--load of a claude row", "claude", stdout, stderr, code, false)
	stdout, stderr, code = loadIn(noStdin(), "aaaa1111", "--json")
	wantRefused(t, "--load --json of a claude row", "claude", stdout, stderr, code, true)
}

// TestNewGuardPasses: what the guard lets by goes on to the path's next step —
// here a failure past the guard, never the refusal: the hub a test binary
// cannot start (plain new, --load), or a -C that is no directory (--wait,
// which checks it after the guard). --allow-same-provider passes every path,
// and a grok session marker beside CLAUDECODE=1 may target claude.
func TestNewGuardPasses(t *testing.T) {
	_, ws := serveHome(t)
	isolateRunEnv(t)
	writeSavedIndex(t, savedRow("0199c0de-aaaa-7000-8000-0000aaaa1111", "claude", "s-a", ws, "", time.Minute))
	missing := filepath.Join(ws, "no-such-dir")
	noHub := regexp.MustCompile(`^craze new: hub: no hub in a test binary[^\n]*\n$`)
	for _, tc := range []struct {
		name        string
		session     string
		argv        []string
		wantWorkdir bool
	}{
		{"--allow-same-provider, plain", "", []string{"--allow-same-provider", "--provider", "claude", "-C", ws, "hi"}, false},
		{"--allow-same-provider, --wait", "", []string{"--wait", "--allow-same-provider", "--provider", "claude", "-C", missing, "hi"}, true},
		{"--allow-same-provider, --load", "", []string{"--load", "aaaa1111", "--allow-same-provider"}, false},
		{"a grok session Claude Code started, plain", "grok", []string{"--provider", "claude", "-C", ws, "hi"}, false},
		{"a grok session Claude Code started, --wait", "grok", []string{"--wait", "--provider", "claude", "-C", missing, "hi"}, true},
		{"a grok session Claude Code started, --load", "grok", []string{"--load", "aaaa1111"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markers(t, tc.session, "1", "")
			stdout, stderr, code := guardRun(t, tc.argv...)
			if tc.wantWorkdir {
				if code != 1 || stderr != "craze new: "+missing+" is not a directory\n" {
					t.Fatalf("exit %d, stdout %q, stderr %q; want the directory's failure", code, stdout, stderr)
				}
				return
			}
			if code != 1 || !noHub.MatchString(stderr) {
				t.Fatalf("exit %d, stdout %q, stderr %q; want the hub's failure", code, stdout, stderr)
			}
		})
	}
	// craze send, wait and cancel are not guarded: they continue a session
	// already started, and take no override.
	root := NewRootCmd()
	for _, name := range []string{"send", "wait", "cancel"} {
		cmd, _, err := root.Find([]string{name})
		if err != nil || cmd.Name() != name || cmd.Flags().Lookup(allowSameProviderFlag) != nil {
			t.Errorf("craze %s: %v, or it takes --%s", name, err, allowSameProviderFlag)
		}
	}
}
