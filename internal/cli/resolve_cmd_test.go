package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/chatgptauth"
	"github.com/charliek/craze/internal/harness/modeltable"
	"github.com/charliek/craze/internal/routing"
)

func TestResolveOffline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CRAZE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("CRAZE_AGENT_BIN", "/missing/ignore-me")
	for _, k := range []string{"CODEX_THREAD_ID", "CODEX_API_KEY", "CRAZE_SESSION_PROVIDER", "CLAUDECODE", "ANTIGRAVITY_AGENT", "CURSOR_AGENT", "GROK_AGENT"} {
		t.Setenv(k, "")
	}
	for _, name := range []string{"codex", "claude", "claude-agent-acp", "grok"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	nativeDir := filepath.Join(dir, "native")
	if err := os.Mkdir(nativeDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{modeltable.ProvidersFile, modeltable.CredentialsFile} {
		path := filepath.Join(nativeDir, file)
		if err := os.WriteFile(path, []byte("version = 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
	}
	root := NewRootCmd()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetArgs([]string{"resolve", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var res resolveResultJSON
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil || res.Kind != "overview" || len(res.Targets) != 6 {
		t.Fatalf("%s %v", buf.String(), err)
	}
	idx := slices.IndexFunc(res.Targets, func(s routing.Selection) bool { return s.Target == "grok" })
	if idx < 0 || res.Targets[idx].Status != "resolved" || len(res.Targets[idx].Routes) != 1 ||
		res.Targets[idx].Routes[0].Provider != "grok" || res.Targets[idx].Routes[0].Model != "grok-4.7" ||
		res.Targets[idx].Routes[0].Billing != routing.Subscription {
		t.Fatalf("grok overview entry: %+v", res.Targets)
	}
	probe := offlineRouteProbe("")
	if f := probe("codex", "x"); !f.Provisional || f.Reason != "" {
		t.Fatal(f)
	}
	t.Setenv("CODEX_API_KEY", "sk-test")
	if f := probe("codex", "x"); f.Provisional || f.Billing != routing.APIKey {
		t.Fatal(f)
	}
	t.Setenv("OPENAI_API_KEY", "sk-environment-key-of-sufficient-length")
	if f := offlineRouteProbe("")("native", "openai/gpt-6.2-sol"); f.Reason != routing.HeldEnvKey {
		t.Fatal(f)
	}
	for _, file := range []string{modeltable.ProvidersFile, modeltable.CredentialsFile} {
		s, err := os.Stat(filepath.Join(nativeDir, file))
		if err != nil || s.Mode().Perm() != 0644 {
			t.Fatalf("resolver changed %s", file)
		}
	}
	for _, absent := range []string{".codex", "sessions.jsonl", "config.toml.lock"} {
		if _, err := os.Stat(filepath.Join(dir, absent)); !os.IsNotExist(err) {
			t.Fatal(absent, err)
		}
	}
}

func TestRouteHonorsClaudeOverage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record")
	defer agent.SetClaudeOverageForTest(path, nil, 0)()
	if err := os.WriteFile(path, []byte(`{"until":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("CRAZE_HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("CLAUDE_CODE_EXECUTABLE", "")
	for _, name := range []string{"claude", "claude-agent-acp"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if f := offlineRouteProbe("")("claude", "opus"); f.Reason != routing.OverageHold {
		t.Fatal(f)
	}
}

func TestResolveReportsSkipsAndRejectsEmptySelectors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CRAZE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	for _, k := range []string{"CRAZE_SESSION_PROVIDER", "CLAUDECODE", "ANTIGRAVITY_AGENT", "CURSOR_AGENT", "GROK_AGENT", "CODEX_API_KEY", "OPENAI_API_KEY", "OPENROUTER_API_KEY"} {
		t.Setenv(k, "")
	}
	t.Setenv("CODEX_THREAD_ID", "1")
	for _, bin := range []string{"codex", "agy"} {
		if err := os.WriteFile(filepath.Join(dir, bin), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, flags := range [][]string{{"--target", "sol@6.2", "--version="}, {"--version="}, {"--target=", "--role", "review"}} {
		_, _, code := executeErr(append([]string{"resolve"}, flags...))
		if code != 2 {
			t.Fatalf("%v exit %d", flags, code)
		}
	}
	out, stderr, code := executeErr([]string{"resolve", "--target", "sol", "--json"})
	var doc routing.Result
	if code != 2 || json.Unmarshal([]byte(out), &doc) != nil || doc.Schema != 1 || doc.Routes == nil || len(doc.Routes) != 0 || len(doc.Skipped) != 4 || doc.Skipped[0].Reason != routing.SelfDelegation || doc.Skipped[1].Reason != routing.NotSignedIn || doc.Skipped[2].Reason != routing.PaidBlocked || doc.Skipped[3].Reason != routing.PaidBlocked {
		t.Fatalf("exit %d %s %s", code, out, stderr)
	}
	out, stderr, code = executeErr([]string{"resolve", "--target", "neon", "--effort", "max", "--json"})
	if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || len(doc.Routes) == 0 || doc.Routes[0].Effort != "xhigh" || strings.Count(stderr, "adjusted") != 1 {
		t.Fatalf("exit %d %s %s", code, out, stderr)
	}
}

func TestNativeRouteChecksAccountListEvenWithUserModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CRAZE_HOME", home)
	dir := filepath.Join(home, "native")
	if err := os.MkdirAll(chatgptauth.AuthDir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeJSON := func(path string, v any) {
		t.Helper()
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		write(path, b)
	}
	writeJSON(chatgptauth.ClientFile(dir), chatgptauth.Client{ClientID: "app_test", Subject: "test-user", PlanUsage: true, NoticeShown: true})
	write(chatgptauth.TokenFile(dir), []byte("test-token"))
	write(filepath.Join(dir, modeltable.ModelsFile), []byte(`version = 1
[models."chatgpt/custom"]
provider = "chatgpt"
wire_model = "gpt-6.2-sol"
`))
	list := chatgptauth.Models{Version: 1, Subject: "test-user", ClientID: "app_test", ClientVersion: modeltable.ChatGPTModelsClientVersion(), FetchedAt: time.Now().UTC(), Models: []chatgptauth.Model{{Slug: "gpt-other"}}}
	writeJSON(chatgptauth.ModelsFile(dir), list)
	if f := loadNativeProbe()("chatgpt/custom"); f.Reason != routing.ModelUnavailable {
		t.Fatalf("fresh list %+v", f)
	}
	list.FetchedAt = time.Now().Add(-48 * time.Hour)
	writeJSON(chatgptauth.ModelsFile(dir), list)
	if f := loadNativeProbe()("chatgpt/custom"); f.Reason != "" || !f.Provisional {
		t.Fatalf("stale list %+v", f)
	}
}

func TestCustomAntigravityRouteEffort(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CRAZE_HOME", dir)
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "agy"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := routing.Defaults()
	for _, id := range []string{"claude-opus-5-5", "claude-sonnet-5-5-high", "gemini-4-argon"} {
		cfg.Targets["custom"] = routing.Target{Maker: "test", Effort: "max", Cap: "1m", Routes: []routing.Route{{Provider: "antigravity", Model: id, Billing: routing.Subscription}}}
		r, ok, err := cfg.Resolve(routing.Request{Target: "custom"}, offlineRouteProbe(""))
		if err != nil || !ok || r.Routes[0].Effort != "high" || len(r.Warnings) != 1 {
			t.Fatalf("%s %+v %v", id, r, err)
		}
	}
}

// TestResolveGrokBillingFollowsAuthJSON (plan 060 § B2, B-3): the offline
// probe infers api_key billing for grok only with an env key AND the grok
// home's auth.json confirmed absent; a stored sign-in — which grok prefers
// over the key — or a home whose state cannot be read infers nothing. A route
// that declares api_key keeps it either way; one declaring subscription is
// relabelled only when the key is what will pay (as before).
func TestResolveGrokBillingFollowsAuthJSON(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CRAZE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("CRAZE_AGENT_BIN", "")
	if err := os.WriteFile(filepath.Join(dir, "grok"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	signedIn, empty := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(signedIn, "auth.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, key, alias, home, want string
	}{
		{"key, no auth.json", "xai-k", "", empty, routing.APIKey},
		{"legacy key name, no auth.json", "", "xai-k", empty, routing.APIKey},
		{"key and auth.json", "xai-k", "", signedIn, ""},
		{"no key", "", "", empty, ""},
		{"key, home unreadable", "xai-k", "", notADir, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XAI_API_KEY", tc.key)
			t.Setenv("GROK_CODE_XAI_API_KEY", tc.alias)
			t.Setenv("GROK_HOME", tc.home)
			if f := offlineRouteProbe("")("grok", "composer-2.5"); f.Billing != tc.want || f.Reason != "" {
				t.Fatalf("probe %+v, want billing %q", f, tc.want)
			}
		})
	}
	// ~/.grok when GROK_HOME is unset.
	t.Setenv("XAI_API_KEY", "xai-k")
	t.Setenv("GROK_CODE_XAI_API_KEY", "")
	t.Setenv("GROK_HOME", "")
	if f := offlineRouteProbe("")("grok", "composer-2.5"); f.Billing != routing.APIKey {
		t.Fatalf("no ~/.grok/auth.json: %+v", f)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".grok"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".grok", "auth.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if f := offlineRouteProbe("")("grok", "composer-2.5"); f.Billing != "" {
		t.Fatalf("~/.grok/auth.json: %+v", f)
	}

	cfg := routing.Defaults()
	for _, tc := range []struct {
		name, declared, home, want string
	}{
		{"declared api_key, signed in", routing.APIKey, signedIn, routing.APIKey},
		{"declared api_key, key pays", routing.APIKey, empty, routing.APIKey},
		{"declared subscription, signed in", routing.Subscription, signedIn, routing.Subscription},
		{"declared subscription, key pays", routing.Subscription, empty, routing.APIKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GROK_HOME", tc.home)
			cfg.Targets["custom"] = routing.Target{Maker: "test", Effort: "high", Cap: "1m", Routes: []routing.Route{{Provider: "grok", Model: "composer-2.5", Billing: tc.declared}}}
			r, _, err := cfg.Resolve(routing.Request{Target: "custom", AllowPaid: true}, offlineRouteProbe(""))
			if err != nil || len(r.Routes) != 1 || r.Routes[0].Billing != tc.want {
				t.Fatalf("%+v %v, want billing %q", r, err, tc.want)
			}
		})
	}
}

// TestGrokBillingProbeReadsTheLaunchWorkspace (review C1 #2): a relative
// GROK_HOME is read from the directory the agent is launched in — craze
// review's -C — not from the command's working directory. With
// GROK_HOME=.grok, an exported key, and auth.json in only one of the two
// directories, the probe and craze review's routing follow the -C one: a
// review launched where grok has no stored sign-in is api_key billed (and so
// paid-blocked without --allow-paid-fallback), and one launched where it has
// one is not, whatever the working directory holds.
func TestGrokBillingProbeReadsTheLaunchWorkspace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CRAZE_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	t.Setenv("CRAZE_AGENT_BIN", "")
	for _, k := range []string{"CRAZE_SESSION_PROVIDER", "CLAUDECODE", "ANTIGRAVITY_AGENT", "CURSOR_AGENT", "GROK_AGENT", "CODEX_THREAD_ID"} {
		t.Setenv(k, "")
	}
	if err := os.WriteFile(filepath.Join(home, "grok"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XAI_API_KEY", "xai-k")
	t.Setenv("GROK_CODE_XAI_API_KEY", "")
	t.Setenv("GROK_HOME", ".grok")
	signedIn, bare := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(signedIn, ".grok"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(signedIn, ".grok", "auth.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, cwd, workspace, want string
	}{
		{"launched where grok is signed in", bare, signedIn, ""},
		{"launched where it is not", signedIn, bare, routing.APIKey},
		{"no -C: the working directory, signed in", signedIn, "", ""},
		{"no -C: the working directory, not signed in", bare, "", routing.APIKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(tc.cwd)
			if f := offlineRouteProbe(tc.workspace)("grok", "composer-2.5"); f.Billing != tc.want {
				t.Fatalf("probe billing %q, want %q", f.Billing, tc.want)
			}
			f := reviewFlags{dir: tc.workspace}
			f.request.Provider = "grok"
			res, _, _ := f.routes()
			paidBlocked := slices.ContainsFunc(res.Skipped, func(s routing.Skip) bool { return s.Reason == routing.PaidBlocked })
			if paidBlocked != (tc.want == routing.APIKey) {
				t.Fatalf("review routing: paid-blocked %v, want %v: %+v", paidBlocked, tc.want == routing.APIKey, res)
			}
		})
	}
}

func TestResolveGrokTargetAndSelfDelegation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CRAZE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("CRAZE_AGENT_BIN", "")
	for _, k := range []string{"CRAZE_SESSION_PROVIDER", "CLAUDECODE", "ANTIGRAVITY_AGENT", "CURSOR_AGENT", "GROK_AGENT", "CODEX_THREAD_ID"} {
		t.Setenv(k, "")
	}
	if err := os.WriteFile(filepath.Join(dir, "grok"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}

	out, stderr, code := executeErr([]string{"resolve", "--target", "grok", "--json"})
	var doc routing.Result
	if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || doc.Kind != "target" || doc.CapSeconds != 1200 ||
		len(doc.Routes) != 1 || doc.Routes[0].Provider != "grok" || doc.Routes[0].Model != "grok-4.7" ||
		doc.Routes[0].Version == nil || *doc.Routes[0].Version != "4.7" || doc.Routes[0].Billing != routing.Subscription {
		t.Fatalf("--target grok: exit %d out=%s stderr=%s", code, out, stderr)
	}

	out, stderr, code = executeErr([]string{"resolve", "--target", "grok@4.6", "--json"})
	doc = routing.Result{}
	if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || len(doc.Routes) != 1 ||
		doc.Routes[0].Model != "grok-4.6" || doc.Routes[0].Version == nil || *doc.Routes[0].Version != "4.6" {
		t.Fatalf("--target grok@4.6: exit %d out=%s stderr=%s", code, out, stderr)
	}

	for _, marker := range []struct{ key, val string }{
		{"GROK_AGENT", "1"},
		{"CRAZE_SESSION_PROVIDER", "grok"},
	} {
		t.Run(marker.key, func(t *testing.T) {
			t.Setenv(marker.key, marker.val)
			out, stderr, code := executeErr([]string{"resolve", "--target", "grok", "--json"})
			var doc routing.Result
			if code != 2 || json.Unmarshal([]byte(out), &doc) != nil || len(doc.Routes) != 0 ||
				len(doc.Skipped) != 1 || doc.Skipped[0].Reason != routing.SelfDelegation || doc.Caller.Immediate != "grok" {
				t.Fatalf("refusal: exit %d out=%s stderr=%s", code, out, stderr)
			}
			out, stderr, code = executeErr([]string{"resolve", "--target", "grok", "--allow-same-provider", "--json"})
			doc = routing.Result{}
			if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || len(doc.Routes) != 1 ||
				doc.Routes[0].Provider != "grok" || doc.Routes[0].Model != "grok-4.7" {
				t.Fatalf("allow-same-provider: exit %d out=%s stderr=%s", code, out, stderr)
			}
		})
	}
}
