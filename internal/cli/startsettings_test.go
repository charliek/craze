package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/backend"
	"github.com/charliek/craze/internal/engine"
	"github.com/charliek/craze/internal/protocol"
	"github.com/charliek/craze/internal/roster"
	"github.com/charliek/craze/internal/sessions"
	"github.com/charliek/craze/internal/tui"
)

// Plan 032 §3.11 (C14) on the command line: --effort and --fast/--no-fast as
// session flags, carried to every host and session a command line starts; and
// the agent binary resolved per provider (P7) — the launch's --agent-bin, else
// CRAZE_AGENT_BIN, both only for the launch's own provider, then
// `[agents].<provider>`, then PATH — with the launcher passing the flag only
// to, and leaving the variable only in the environment of, a host of that
// provider (A13). Every host is this test binary run as craze serve with the
// fake agent, and every wait is bounded on its own (serveStep).

// TestTheFastFlagsAreOneSetting: --fast, --no-fast and neither are the
// session's three fast settings, and both at once is the usage error --ask
// with --plan is.
func TestTheFastFlagsAreOneSetting(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want *bool
	}{
		{nil, nil},
		{[]string{"--fast"}, boolPtr(true)},
		{[]string{"--no-fast"}, boolPtr(false)},
	} {
		_, f := parseTUIFlags(t, tc.argv...)
		if err := f.settle(); err != nil {
			t.Fatalf("%q: %v", tc.argv, err)
		}
		got := f.fastSetting()
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Fatalf("%q: fast %v, want %v", tc.argv, got, tc.want)
		}
		var back tuiFlags
		back.setFast(got)
		if back.fast != f.fast || back.noFast != f.noFast {
			t.Fatalf("%q: setFast(fastSetting()) is %+v", tc.argv, back)
		}
	}
	_, f := parseTUIFlags(t, "--fast", "--no-fast")
	err := f.settle()
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 || ee.msg != "craze: --fast and --no-fast are mutually exclusive" {
		t.Fatalf("--fast with --no-fast: %v, want the usage error", err)
	}
}

func boolPtr(v bool) *bool { return &v }

// TestAgentBinaryOrder is P7's resolution, step by step: for the launch's own
// provider --agent-bin, else CRAZE_AGENT_BIN (left to the agent's own lookup,
// which reads it), else [agents], else PATH; for any other provider [agents],
// else PATH, the variable left out of the lookup — the cases a launch's
// override used to reach (SF-93's negative control). A config value craze
// cannot take is said on diag and ignored; native has no binary.
func TestAgentBinaryOrder(t *testing.T) {
	grok, agy, native := agent.GrokProvider(), agent.AntigravityProvider(), agent.NativeProvider()
	for _, tc := range []struct {
		name      string
		p, launch agent.Provider
		flag, env string
		config    string
		want      agentBin
		wantDiag  bool
	}{
		{name: "own: the flag first", p: grok, launch: grok, flag: "/f", env: "/e", config: "grok = \"/c\"", want: agentBin{path: "/f"}},
		{name: "own: then the variable", p: grok, launch: grok, env: "/e", config: "grok = \"/c\"", want: agentBin{}},
		{name: "own: then [agents]", p: grok, launch: grok, config: "grok = \"/c\"", want: agentBin{path: "/c", noEnv: true}},
		{name: "own: then PATH", p: grok, launch: grok, want: agentBin{noEnv: true}},
		{name: "another: [agents], never the flag or the variable", p: agy, launch: grok, flag: "/f", env: "/e", config: "antigravity = \"/g\"", want: agentBin{path: "/g", noEnv: true}},
		{name: "another: PATH, never the flag or the variable", p: agy, launch: grok, flag: "/f", env: "/e", config: "grok = \"/c\"", want: agentBin{noEnv: true}},
		{name: "a relative [agents] is ignored", p: agy, launch: grok, config: "antigravity = \"bin/agy\"", want: agentBin{noEnv: true}, wantDiag: true},
		{name: "native has none", p: native, launch: grok, flag: "/f", env: "/e", config: "grok = \"/c\"", want: agentBin{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envAgentBin, tc.env)
			crazeHome(t)
			if tc.config != "" {
				writeCrazeConfig(t, "[agents]\n"+tc.config+"\n")
			}
			var diag bytes.Buffer
			if got := agentBinary(tc.p, tc.launch, tc.flag, &diag); got != tc.want {
				t.Fatalf("agentBinary = %+v, want %+v", got, tc.want)
			}
			if (diag.Len() > 0) != tc.wantDiag {
				t.Fatalf("diag %q", diag.String())
			}
			var opts agent.Options
			agentBinary(tc.p, tc.launch, tc.flag, nil).apply(&opts)
			if opts.Binary != tc.want.path || opts.NoBinaryEnv != tc.want.noEnv {
				t.Fatalf("applied %q, %v", opts.Binary, opts.NoBinaryEnv)
			}
		})
	}
}

// TestSessionOptionsCarryTheStartSettings: the in-process path's session
// description (and craze serve's) takes --effort, trimmed, and --fast/--no-fast
// for every session the command line starts, and its binary by P7: the
// launch's own provider gets the flag, another (the provider picker's other
// rows) its own.
func TestSessionOptionsCarryTheStartSettings(t *testing.T) {
	t.Setenv(envAgentBin, "")
	crazeHome(t)
	_, f := parseTUIFlags(t, "--effort", " high ", "--no-fast", "--agent-bin", "/f")
	grok, agy := agent.GrokProvider(), agent.AntigravityProvider()
	own := sessionOptions(f, t.TempDir(), "", nil, nil, nil, grok, grok, sessions.Row{})
	if own.Effort != "high" || own.Fast == nil || *own.Fast || own.Binary != "/f" || own.NoBinaryEnv {
		t.Fatalf("the launch's own session: %+v", own)
	}
	other := sessionOptions(f, t.TempDir(), "", nil, nil, nil, agy, grok, sessions.Row{})
	if other.Effort != "high" || other.Fast == nil || other.Binary != "" || !other.NoBinaryEnv {
		t.Fatalf("another provider's session: %+v", other)
	}
	_, none := parseTUIFlags(t)
	if o := sessionOptions(none, t.TempDir(), "", nil, nil, nil, grok, grok, sessions.Row{}); o.Effort != "" || o.Fast != nil {
		t.Fatalf("no start settings: %+v", o)
	}
}

// agentWrapper writes an executable named name in dir that notes each run in
// marker and runs the fake agent as script: an agent binary a test can tell
// apart from the fake itself.
func agentWrapper(t *testing.T, dir, name, script, marker string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	body := fmt.Sprintf("#!/bin/sh\necho ran >> '%s'\nCRAZE_FAKE_SCRIPT=%s exec '%s' \"$@\"\n", marker, script, fakeAgentPath(t))
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// ran reports whether a wrapper noted a run in marker.
func ran(marker string) bool {
	_, err := os.Stat(marker)
	return err == nil
}

// agyBinary sets up an antigravity agent binary (agy) that runs the fake as
// script, the way where says — "config" in `[agents].antigravity` of this
// test's CRAZE_HOME, "path" as `agy` on PATH — and answers its marker: another
// provider's binary than the launch's grok, told apart from the fake itself.
func agyBinary(t *testing.T, where, script string) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "agy-ran")
	dir := t.TempDir()
	bin := agentWrapper(t, dir, "agy", script, marker)
	switch where {
	case "config":
		// Into the CRAZE_HOME the test already has: the registry's namespace
		// is keyed by it.
		home := os.Getenv("CRAZE_HOME")
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(fmt.Sprintf("[agents]\nantigravity = %q\n", bin)), 0o600); err != nil {
			t.Fatal(err)
		}
	case "path":
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return marker
}

// hostEnvOf is the n-th spawned host's environment, as it was started.
func hostEnvOf(t *testing.T, cmds *childCmds, n int) []string {
	t.Helper()
	cmds.mu.Lock()
	defer cmds.mu.Unlock()
	if n >= len(cmds.cmds) {
		t.Fatalf("host %d was never spawned (%d were)", n, len(cmds.cmds))
	}
	return cmds.cmds[n].Env
}

// hasEnv reports whether env sets key to something, as the agent's lookup
// reads it: set and non-empty.
func hasEnv(env []string, key string) bool {
	return slices.ContainsFunc(env, func(kv string) bool {
		v, ok := strings.CutPrefix(kv, key+"=")
		return ok && v != ""
	})
}

// TestTheListGivesAnotherProvidersSessionItsOwnBinary is A13's second leg: a
// grok launch with --agent-bin, or with CRAZE_AGENT_BIN, starts a grok
// session and then an antigravity one from the list. The grok host is the
// launch's own provider's — the flag on its command line, the variable in its
// environment, and the fake (not the agy binary) runs — the negative control
// of the antigravity host, which is passed neither, the variable left out of
// its environment, and runs the agy binary `[agents].antigravity` names, or
// `agy` on PATH. A saved antigravity row resumed from the list is the same.
func TestTheListGivesAnotherProvidersSessionItsOwnBinary(t *testing.T) {
	for _, via := range []string{"flag", "env"} {
		for _, where := range []string{"config", "path"} {
			t.Run(via+"/"+where, func(t *testing.T) {
				env, ws, cmds := launchHome(t, nil)
				t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
				marker := agyBinary(t, where, "antigravity-basic")
				f := launchFlags(t, ws)
				fake := f.agentBin
				if via == "env" {
					t.Setenv(envAgentBin, fake)
					f.agentBin = ""
				}
				elsewhere := absDir(t.TempDir())
				open := func(cfg tui.Config, ref roster.Ref) {
					b, err := cfg.Sessions.Open(ref)
					if err != nil {
						t.Fatalf("Open: %v", err)
					}
					defer func() { _ = b.Close() }()
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					go func() {
						for {
							if _, err := b.Read(ctx); err != nil {
								return
							}
						}
					}()
					if err := b.Start(stepCtx(t)); err != nil {
						t.Fatalf("Start: %v", err)
					}
				}
				fakeRun(t, func(cfg tui.Config) (tui.Result, error) {
					for _, p := range []agent.Provider{agent.GrokProvider(), agent.AntigravityProvider()} {
						ref, err := cfg.Sessions.Spawn(tui.SpawnSpec{Workspace: elsewhere, Provider: p, PermissionMode: backend.PermissionBypass})
						if err != nil {
							t.Fatalf("Spawn %s: %v", p.Name(), err)
						}
						open(cfg, ref)
						if got, want := ran(marker), p.Name() == "antigravity"; got != want {
							t.Fatalf("after the %s session started the agy binary ran: %v, want %v", p.Name(), got, want)
						}
					}
					return tui.Result{}, nil
				})
				if err := runTUI(nil, f, hostEnv{}); err != nil {
					t.Fatalf("runTUI: %v", err)
				}
				grokArgv, agyArgv := argvOf(t, cmds, 0), argvOf(t, cmds, 1)
				if !hasArg(grokArgv, "--provider=grok") || !hasArg(agyArgv, "--provider=antigravity") {
					t.Fatalf("the hosts' command lines: %q, %q", grokArgv, agyArgv)
				}
				if got := hasArg(grokArgv, "--agent-bin="+fake); got != (via == "flag") {
					t.Fatalf("the grok host's command line %q passes the launch's --agent-bin: %v", grokArgv, got)
				}
				if got := hasEnv(hostEnvOf(t, cmds, 0), envAgentBin); got != (via == "env") {
					t.Fatalf("the grok host's environment has %s: %v", envAgentBin, got)
				}
				if hasArg(agyArgv, "--agent-bin=") || hasEnv(hostEnvOf(t, cmds, 1), envAgentBin) {
					t.Fatalf("the antigravity host was handed the grok launch's binary: %q", agyArgv)
				}
				if left, _ := os.ReadDir(filepath.Join(env.Home, ".cache", "craze", "hosts")); len(left) != 0 {
					t.Fatalf("the hosts the list started and never left running are still there: %v", left)
				}
			})
		}
	}
	t.Run("a saved antigravity row", func(t *testing.T) {
		env, ws, cmds := launchHome(t, nil)
		t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
		// The agy binary loads: the row's session is the fake's to replay.
		marker := agyBinary(t, "config", "antigravity-basic")
		t.Setenv(envAgentBin, fakeAgentPath(t))
		f := launchFlags(t, ws)
		elsewhere := absDir(t.TempDir())
		row := sessions.Row{SessionID: "saved-agy-1", Provider: "antigravity", CWD: elsewhere, Title: "an antigravity one",
			CrazeID: "0199aaaa-bbbb-7ccc-8ddd-0000000000f1", UpdatedAt: time.Now()}
		seedIndexRow(t, row)
		fakeRun(t, func(cfg tui.Config) (tui.Result, error) {
			b, err := cfg.Sessions.Open(roster.SavedRef(row))
			if err != nil {
				t.Fatalf("Open of the saved row: %v", err)
			}
			started(t, b)
			if info := b.Info(); info.Provider != "antigravity" {
				t.Fatalf("the resumed session is %q", info.Provider)
			}
			_ = b.Close()
			return tui.Result{}, nil
		})
		if err := runTUI(nil, f, hostEnv{}); err != nil {
			t.Fatalf("runTUI: %v", err)
		}
		argv := argvOf(t, cmds, 0)
		if !hasArg(argv, "--load="+row.CrazeID) || hasArg(argv, "--agent-bin=") || hasEnv(hostEnvOf(t, cmds, 0), envAgentBin) {
			t.Fatalf("the saved antigravity row's host: %q", argv)
		}
		if !ran(marker) {
			t.Fatal("the saved antigravity row's host did not run [agents].antigravity")
		}
		stopEntry(t, onlyHost(t, env), cmds.pids()[0])
	})
}

// TestTheInProcessPathScopesTheBinaryAndAppliesTheStartSettings is the
// opt-out's half of A13 and P6: under `detach = false` the TUI builds its
// sessions itself, in a process that has CRAZE_AGENT_BIN. Its own provider's
// (grok's) session runs the launch's binary at --effort; the provider
// picker's antigravity runs `[agents].antigravity`, or `agy` on PATH — the
// agent's own lookup leaves the variable out (agent.Options.NoBinaryEnv) —
// the fake never standing in for it.
func TestTheInProcessPathScopesTheBinaryAndAppliesTheStartSettings(t *testing.T) {
	for _, where := range []string{"config", "path"} {
		t.Run(where, func(t *testing.T) {
			_, ws := serveHome(t)
			t.Setenv("CRAZE_FAKE_SCRIPT", "effort")
			marker := agyBinary(t, where, "antigravity-basic")
			t.Setenv(envAgentBin, fakeAgentPath(t))
			f := &tuiFlags{workspace: ws, force: true, effort: "low"}
			fakeRun(t, func(cfg tui.Config) (tui.Result, error) {
				own := cfg.NewSession(agent.GrokProvider())
				defer func() { _ = own.Close() }()
				if err := own.Start(stepCtx(t)); err != nil {
					t.Fatalf("the grok session: %v", err)
				}
				if ran(marker) {
					t.Fatal("the launch's own session ran the agy binary")
				}
				if opt := agent.EffortOption(own.Snapshot()); opt == nil || opt.Current != "low" {
					t.Fatalf("the grok session started at effort %+v, want low", opt)
				}
				other := cfg.NewSession(agent.AntigravityProvider())
				defer func() { _ = other.Close() }()
				if err := other.Start(stepCtx(t)); err != nil {
					t.Fatalf("the antigravity session: %v", err)
				}
				if !ran(marker) {
					t.Fatal("the picker's antigravity session did not run its own binary")
				}
				return tui.Result{}, nil
			})
			if err := runTUI(nil, f, hostEnv{}); err != nil {
				t.Fatalf("runTUI: %v", err)
			}
		})
	}
}

// TestALaunchsOwnProviderFollowsItsLoad: the launcher's own provider is the
// resolved one until a load names another — --continue's row, or the resume
// picker's — and hostOptions hands the launch's binary to a host of that
// provider alone, leaving CRAZE_AGENT_BIN out of every other's environment.
func TestALaunchsOwnProviderFollowsItsLoad(t *testing.T) {
	grok, agy, native := agent.GrokProvider(), agent.AntigravityProvider(), agent.NativeProvider()
	l := newLauncher(nil, &tuiFlags{agentBin: "/f"}, resolvedProvider{Provider: grok}, nil)
	defer l.finish()
	check := func(p agent.Provider, own bool) {
		t.Helper()
		o := l.hostOptions(l.flags, p, "")
		if (o.flags.agentBin == "/f") != own || o.foreign == own {
			t.Fatalf("%s's host under a %s launch: --agent-bin %q, foreign %v", p.Name(), l.launchProvider().Name(), o.flags.agentBin, o.foreign)
		}
	}
	check(grok, true)
	check(agy, false)
	check(native, false)
	l.setLaunchProvider(agy)
	check(grok, false)
	check(agy, true)
}

// TestADetachedHostSetsItsStartSettingsBeforeAnyPrompt is P6 on a spawned
// host, with the schedule forced: the host is handed --effort and --fast, its
// ok comes before its agent starts, and each set is held on the fake's set
// gate while a client's prompt is sent — refused, the session still starting
// — so the agent reads the one prompt that is admitted, once the host is
// ready, after both sets.
func TestADetachedHostSetsItsStartSettingsBeforeAnyPrompt(t *testing.T) {
	env, ws := serveHome(t)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	callsPath := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CRAZE_FAKE_DUMP_CALLS", callsPath)
	calls := func() []string {
		b, _ := os.ReadFile(callsPath)
		return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	}
	// What the agent read of each prompt: the calls record a prompt by its
	// method alone, so only this tells "first" from "early" (SF-136).
	promptsPath := filepath.Join(t.TempDir(), "prompts")
	t.Setenv("CRAZE_FAKE_DUMP_PROMPTS", promptsPath)
	gate := filepath.Join(t.TempDir(), "set-gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRAZE_FAKE_SET_GATE", gate)
	release := func() {
		t.Helper()
		w, err := os.OpenFile(gate, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte{1})
		_ = w.Close()
	}
	cmds := spawnAsChild(t, nil)
	spawnBounds(t, serveStep, serveStep, serveStep)
	opts := spawnFor(t, env, ws)
	// grok's gpt-6.2-sol offers both reasoning effort and fast (the start
	// model, muse-spark-1.3, offers no fast): its set comes first, and is
	// held on the gate like the other two.
	opts.flags.model, opts.flags.effort, opts.flags.fast = "gpt-6.2-sol", "low", true
	ref, err := spawnNow(t, opts)
	if err != nil {
		t.Fatalf("spawnHost: %v", err)
	}
	argv := argvOf(t, cmds, 0)
	if !slices.Contains(argv, "--model=gpt-6.2-sol") || !slices.Contains(argv, "--effort=low") || !slices.Contains(argv, "--fast") {
		t.Fatalf("the host's command line %q", argv)
	}
	for _, set := range []string{"model=gpt-6.2-sol", "reasoning_effort=low", "fast=true"} {
		deadline := time.Now().Add(serveStep)
		for !slices.Contains(calls(), "session/set_config_option "+set) {
			if time.Now().After(deadline) {
				t.Fatalf("the agent never read the %s set: %q", set, calls())
			}
			time.Sleep(10 * time.Millisecond)
		}
		s := dialServe(t, ref.entry)
		if res, err := s.Submit(stepCtx(t), engine.Command{Client: s.ClientID(), ID: "1"}, "early", engine.SubmitQueue, ""); !errors.Is(err, engine.ErrNotAccepting) {
			t.Fatalf("a prompt while %s is on the wire: %+v, %v; want refused", set, res, err)
		}
		_ = s.Close()
		release()
	}
	waitServingEntry(t, env, true, func() error { return nil }, &lockedBuffer{})
	promptUnattached(t, ref.entry, "first")
	if lt := waitLastTurn(t, ref.entry); lt.Outcome != protocol.TurnDone {
		t.Fatalf("the turn ended %+v", lt)
	}
	got := calls()
	prompt := slices.Index(got, "session/prompt")
	if prompt < 0 || slices.Index(got, "session/set_config_option model=gpt-6.2-sol") > prompt ||
		slices.Index(got, "session/set_config_option reasoning_effort=low") > prompt ||
		slices.Index(got, "session/set_config_option fast=true") > prompt {
		t.Fatalf("the agent's calls: %q", got)
	}
	if n := strings.Count(strings.Join(got, "\n"), "session/prompt"); n != 1 {
		t.Fatalf("%d prompts reached the agent, want the admitted one: %q", n, got)
	}
	// The fake records a prompt before it answers it, so the turn that has
	// ended has its prompt here.
	if b, _ := os.ReadFile(promptsPath); string(b) != `{"prompt":[{"type":"text","text":"first"}]}`+"\n" {
		t.Fatalf("the agent read %q, want the admitted prompt alone", b)
	}
	_, s := attachedTranscript(t, ref.entry)
	stopOver(t, s, "1")
	waitReaped(t, ref.child.PID())
}

// TestAnInProcessLoadIsTheLaunchsOwnProvider: under the opt-out a load's
// provider is the launch's own whatever was resolved — `craze -c --agent-bin X`
// of an antigravity row with grok the configured default runs X — while a new
// session of a provider other than the resolved one (the provider picker's
// antigravity, under that same grok default) does not take X: with nothing
// else naming agy's binary its start fails, which is the negative control.
func TestAnInProcessLoadIsTheLaunchsOwnProvider(t *testing.T) {
	for _, load := range []bool{true, false} {
		t.Run(fmt.Sprintf("load %v", load), func(t *testing.T) {
			_, ws := serveHome(t)
			fake := fakeAgentPath(t)
			t.Setenv("PATH", t.TempDir())
			t.Setenv("CRAZE_FAKE_SCRIPT", "antigravity-basic")
			if err := os.WriteFile(filepath.Join(os.Getenv("CRAZE_HOME"), "config.toml"), []byte("provider = \"grok\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f := &tuiFlags{agentBin: fake, workspace: ws, force: true}
			if load {
				f.cont = true
				seedIndexRow(t, sessions.Row{SessionID: "sess-load-1", Provider: "antigravity", CWD: absDir(ws), Title: "an antigravity one",
					CrazeID: "0199aaaa-bbbb-7ccc-8ddd-0000000000f2", UpdatedAt: time.Now()})
			}
			fakeRun(t, func(cfg tui.Config) (tui.Result, error) {
				s := cfg.Session
				if !load {
					s = cfg.NewSession(agent.AntigravityProvider())
				}
				if s == nil {
					t.Fatal("no session was built")
				}
				defer func() { _ = s.Close() }()
				err := s.Start(stepCtx(t))
				switch {
				case load && err != nil:
					t.Fatalf("the antigravity row's load under a grok default: %v", err)
				case !load && (err == nil || !strings.Contains(err.Error(), "agent binary not found")):
					t.Fatalf("the picker's antigravity under a grok default: %v, want no binary found", err)
				}
				return tui.Result{}, nil
			})
			if err := runTUI(nil, f, hostEnv{}); err != nil {
				t.Fatalf("runTUI: %v", err)
			}
		})
	}
}
