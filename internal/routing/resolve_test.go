package routing

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/charliek/craze/internal/errkind"
)

func loadText(t *testing.T, body string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestStrictMerge(t *testing.T) {
	cfg, err := loadText(t, `[agents]
other = "ignored"
[routing]
allow_paid_fallback = true
[targets.sol]
cap = "1m"
routes = []
[roles.review]
candidates = []
`)
	if err != nil || !cfg.Routing.AllowPaidFallback || cfg.Targets["sol"].Maker != "openai" || cfg.Targets["sol"].Cap != "1m" || len(cfg.Targets["sol"].Routes) != 0 || len(cfg.Roles["review"].Candidates) != 0 || len(cfg.Targets["astra"].Routes) != 4 {
		t.Fatalf("%+v %v", cfg, err)
	}
	for _, bad := range []string{"invalid=[", "[roles.review]\n\"candidateſ\"=['opus']", "[\"targetſ\".sol]\nroutes=[]", "[routing]\nALLOW_PAID_FALLBACK=true", "[routing]\nallow_paid_fallbac = true", "[routing]\nallow_paid_fallback = 1", "[targets.sol]\ncap='-1m'", "[targets.sol]\ncap='none'", "[targets.sol]\nunknown=0", "[[targets.sol.routes]]\nprovider='codex'\nmodel='m'\nbilling='cheap'", "[[targets.sol.routes]]\nprovider='codex'\nmodel='m'\nversion_templat='abc'", "[roles.mine]\ncandidates=['no-such-target']", "[roles.review]\nseats=[]\ncandidates=[]"} {
		_, err := loadText(t, bad)
		if info, ok := errkind.Of(err); !ok || info.Kind != errkind.Config {
			t.Errorf("accepted %q: %v", bad, err)
		}
	}
}

func TestVersionsAndPaidGuard(t *testing.T) {
	funded := func(p, _ string) Facts {
		if p == "codex" {
			return Facts{Efforts: []string{"low", "high", "xhigh"}}
		}
		return Facts{}
	}
	cfg := Defaults()
	for _, tc := range []struct {
		target, want string
		pin          bool
	}{{"sol@6.1", "gpt-6.1-sol", true}, {"opus", "opus", false}, {"fable", "fable", false}, {"fable@5.1", "claude-fable-5-1", true}} {
		res, ok, err := cfg.Resolve(Request{Target: tc.target, Effort: "max"}, funded)
		if err != nil || !ok || res.Routes[0].Model != tc.want || (res.Routes[0].Version != nil) != tc.pin {
			t.Fatalf("%s %+v %v", tc.target, res, err)
		}
		if tc.target == "sol@6.1" && (res.Routes[0].Effort != "xhigh" || len(res.Warnings) != 1 || len(res.Routes) != 2 || res.Skipped[1].Reason != NoVersionTemplate) {
			t.Errorf("%+v", res)
		}
	}
	for _, req := range []Request{{Target: "unknown"}, {Target: "sol@abc"}, {Target: "sol@"}, {Target: "sol@6", Version: "6"}, {Target: "sol", Role: "panel"}, {Version: "3"}} {
		if _, _, err := cfg.Resolve(req, funded); err == nil {
			t.Errorf("accepted %+v", req)
		}
	}
	cfg.Targets["key"] = Target{Maker: "openai", Effort: "high", Cap: "1m", Routes: []Route{{Provider: "native", Model: "custom", Billing: Subscription}}}
	probe := func(string, string) Facts { return Facts{Billing: APIKey} }
	res, ok, _ := cfg.Resolve(Request{Target: "key"}, probe)
	if ok || res.Skipped[0].Reason != PaidBlocked {
		t.Fatal(res)
	}
	res, ok, _ = cfg.Resolve(Request{Target: "key", AllowPaid: true}, probe)
	if !ok || res.Routes[0].Billing != APIKey {
		t.Fatal(res)
	}
	// Configured target version expands version_template on routes that define one.
	cfgVer, err := loadText(t, "[targets.sol]\nversion = \"6.1\"\n")
	if err != nil {
		t.Fatal(err)
	}
	res, ok, err = cfgVer.Resolve(Request{Target: "sol"}, funded)
	if err != nil || !ok || res.Routes[0].Model != "gpt-6.1-sol" || res.Routes[0].Version == nil || *res.Routes[0].Version != "6.1" {
		t.Fatalf("configured version expansion: %+v %v", res, err)
	}
}
func TestCallerAndPanel(t *testing.T) {
	env := map[string]string{"CODEX_THREAD_ID": "1", "CLAUDECODE": "1"}
	get := func(k string) string { return env[k] }
	c, err := DetectCaller(get, "", "")
	if err != nil || !slices.Equal(c.Providers, []string{"claude", "codex"}) || c.Immediate != "" {
		t.Fatal(c, err)
	}
	cfg := Defaults()
	probe := func(string, string) Facts { return Facts{} }
	res, ok, _ := cfg.Resolve(Request{Role: "panel", Caller: c}, probe)
	if !ok || res.Seats[0].Mode != "native_subagent" || res.Seats[1].Mode != "craze_review" || res.Seats[2].Mode != "native_subagent" {
		t.Fatal(res)
	}
	res, ok, _ = cfg.Resolve(Request{Role: "review", Caller: c}, probe)
	if !ok || res.Routes[0].Target != "neon" || res.Skipped[0].Reason != SameMaker {
		t.Fatal(res)
	}
	// Single-target roles flatten eligible routes across remaining candidates in
	// priority order (sol -> astra -> opus -> neon) so runtime fallback can step
	// across targets and diagnostics still report downstream same_maker skips.
	claudeCaller := Caller{Providers: []string{"claude"}, Immediate: "claude"}
	res, ok, _ = cfg.Resolve(Request{Role: "review", Caller: claudeCaller}, probe)
	if !ok || len(res.Routes) != 5 || res.Routes[0].Target != "sol" || res.Routes[2].Target != "astra" || res.Routes[4].Target != "neon" || !slices.Contains(res.Skipped, Skip{Target: "opus", Reason: SameMaker}) {
		t.Fatalf("claude review flatten: %+v", res)
	}
	codexCaller := Caller{Providers: []string{"codex"}, Immediate: "codex"}
	res, ok, _ = cfg.Resolve(Request{Role: "review", Caller: codexCaller}, probe)
	if !ok || len(res.Routes) != 2 || res.Routes[0].Target != "opus" || res.Routes[1].Target != "neon" || res.Skipped[0] != (Skip{Target: "sol", Reason: SameMaker}) || res.Skipped[1] != (Skip{Target: "astra", Reason: SameMaker}) {
		t.Fatalf("codex review order & flatten: %+v", res)
	}
	res, ok, _ = cfg.Resolve(Request{Role: "adversarial-review", Caller: codexCaller}, probe)
	if !ok || len(res.Routes) != 2 || res.Routes[0].Target != "fable" || res.Routes[1].Target != "opus" || res.CapSeconds != 1500 {
		t.Fatalf("codex adversarial flatten: %+v", res)
	}
	c, err = DetectCaller(get, "", "codex")
	if err != nil || !slices.Equal(c.Providers, []string{"codex"}) || c.Immediate != "codex" {
		t.Fatal(c, err)
	}
	res, ok, _ = cfg.Resolve(Request{Target: "sol", Caller: c}, probe)
	if !ok || res.Routes[0].Provider != "native" || res.Skipped[0].Reason != SelfDelegation {
		t.Fatal(res)
	}
	res, ok, _ = cfg.Resolve(Request{Role: "panel", Caller: c}, func(string, string) Facts { return Facts{Reason: BinaryMissing} })
	if ok || len(res.Seats) != 3 || res.Seats[0].Status != "unresolvable" {
		t.Fatal(res)
	}
}

// TestEffortVocabularyNamesNone (plan 060 § B3, B-4): a target's effort and a
// request's --effort may be none (the unified grok build's and the ChatGPT
// plan's no-reasoning level) and minimal, below low; a level nothing names is
// still a config error. ClampEffort walks down to minimal but never clamps to
// none unless none was asked for (review C1 #4): with nothing at or below the
// request above none, it takes the first advertised level that is not none,
// whatever order the model lists its levels in.
func TestEffortVocabularyNamesNone(t *testing.T) {
	for _, effort := range []string{"none", "minimal"} {
		cfg, err := loadText(t, "[targets.sol]\neffort = '"+effort+"'\n")
		if err != nil || cfg.Targets["sol"].Effort != effort {
			t.Fatalf("effort %q in config: %+v %v", effort, cfg.Targets["sol"], err)
		}
		subscribed := func(string, string) Facts { return Facts{Billing: Subscription} }
		if _, _, err := Defaults().Resolve(Request{Target: "sol", Effort: effort}, subscribed); err != nil {
			t.Fatalf("--effort %s: %v", effort, err)
		}
	}
	if _, err := loadText(t, "[targets.sol]\neffort = 'zero'\n"); err == nil {
		t.Fatal("an effort nothing names was accepted")
	}
	if _, _, err := Defaults().Resolve(Request{Target: "sol", Effort: "zero"}, nil); err == nil {
		t.Fatal("--effort zero was accepted")
	}
	for _, tc := range []struct {
		want   string
		levels []string
		got    string
	}{
		{"low", []string{"high", "none"}, "high"},
		{"low", []string{"none", "high"}, "high"},
		{"none", []string{"none", "high"}, "none"},
		{"none", []string{"high", "low"}, "high"},
		{"minimal", []string{"none", "low"}, "low"},
		{"low", []string{"none", "minimal", "high"}, "minimal"},
		{"high", []string{"none"}, "none"},
		{"high", nil, "high"},
	} {
		if got := ClampEffort(tc.want, tc.levels); got != tc.got {
			t.Fatalf("ClampEffort(%s, %q) = %q, want %q", tc.want, tc.levels, got, tc.got)
		}
	}
}

func TestGrokOptInTargetAndCallerParity(t *testing.T) {
	cfg := Defaults()
	// Default roles stay unchanged: grok is strictly opt-in.
	if !slices.Equal(cfg.Roles["review"].Candidates, []string{"sol", "astra", "opus", "neon"}) {
		t.Fatalf("review role changed: %v", cfg.Roles["review"].Candidates)
	}
	if !slices.Equal(cfg.Roles["adversarial-review"].Candidates, []string{"astra", "fable", "opus"}) {
		t.Fatalf("adversarial-review role changed: %v", cfg.Roles["adversarial-review"].Candidates)
	}
	if !slices.Equal(cfg.Roles["panel"].Seats, []string{"opus", "neon", "sol"}) {
		t.Fatalf("panel role changed: %v", cfg.Roles["panel"].Seats)
	}

	probe := func(string, string) Facts { return Facts{} }

	// Built-in --target grok and versioned --target grok@4.6.
	res, ok, err := cfg.Resolve(Request{Target: "grok"}, probe)
	if err != nil || !ok || res.Kind != "target" || res.CapSeconds != 1200 || res.Effort != "high" ||
		len(res.Routes) != 1 || res.Routes[0].Provider != "grok" || res.Routes[0].Model != "grok-4.7" ||
		res.Routes[0].Version == nil || *res.Routes[0].Version != "4.7" || res.Routes[0].Billing != Subscription {
		t.Fatalf("--target grok: ok=%v err=%v res=%+v", ok, err, res)
	}
	res, ok, err = cfg.Resolve(Request{Target: "grok@4.6"}, probe)
	if err != nil || !ok || len(res.Routes) != 1 || res.Routes[0].Model != "grok-4.6" ||
		res.Routes[0].Version == nil || *res.Routes[0].Version != "4.6" {
		t.Fatalf("--target grok@4.6: ok=%v err=%v res=%+v", ok, err, res)
	}

	// Custom role + panel with grok: test GROK_AGENT=1 and CRAZE_SESSION_PROVIDER=grok independently.
	customCfg, err := loadText(t, `
[roles.review]
candidates = ["grok", "opus"]
[roles.panel]
seats = ["opus", "neon", "sol", "grok"]
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		env       map[string]string
		immediate string
	}{
		{"GROK_AGENT=1", map[string]string{"GROK_AGENT": "1"}, "grok"},
		{"CRAZE_SESSION_PROVIDER=grok", map[string]string{"CRAZE_SESSION_PROVIDER": "grok"}, "grok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller, err := DetectCaller(func(k string) string { return tc.env[k] }, tc.immediate, "")
			if err != nil || !slices.Equal(caller.Providers, []string{"grok"}) || caller.Immediate != "grok" {
				t.Fatalf("DetectCaller: %+v %v", caller, err)
			}
			// same_maker skips grok in a role.
			r, ok, err := customCfg.Resolve(Request{Role: "review", Caller: caller}, probe)
			if err != nil || !ok || len(r.Routes) != 1 || r.Routes[0].Target != "opus" ||
				!slices.Contains(r.Skipped, Skip{Target: "grok", Reason: SameMaker}) {
				t.Fatalf("role same_maker: ok=%v err=%v res=%+v", ok, err, r)
			}
			// Custom panel marks grok seat as native_subagent for grok caller.
			r, ok, err = customCfg.Resolve(Request{Role: "panel", Caller: caller}, probe)
			if err != nil || !ok || len(r.Seats) != 4 || r.Seats[3].Target != "grok" ||
				r.Seats[3].Mode != "native_subagent" || r.Seats[3].Status != "resolved" ||
				r.Seats[0].Mode != "craze_review" {
				t.Fatalf("panel native_subagent: ok=%v err=%v res=%+v", ok, err, r)
			}
			// Explicit --target grok from grok caller refuses with self_delegation unless AllowSame.
			r, ok, err = customCfg.Resolve(Request{Target: "grok", Caller: caller}, probe)
			if err != nil || ok || len(r.Routes) != 0 || len(r.Skipped) != 1 || r.Skipped[0].Reason != SelfDelegation {
				t.Fatalf("self_delegation: ok=%v err=%v res=%+v", ok, err, r)
			}
			r, ok, err = customCfg.Resolve(Request{Target: "grok", Caller: caller, AllowSame: true}, probe)
			if err != nil || !ok || len(r.Routes) != 1 || r.Routes[0].Provider != "grok" {
				t.Fatalf("AllowSame: ok=%v err=%v res=%+v", ok, err, r)
			}
		})
	}

	// Non-grok caller gets craze_review for grok seat in custom panel.
	r, ok, err := customCfg.Resolve(Request{Role: "panel", Caller: Caller{Providers: []string{"claude"}, Immediate: "claude"}}, probe)
	if err != nil || !ok || r.Seats[0].Mode != "native_subagent" || r.Seats[3].Mode != "craze_review" {
		t.Fatalf("claude caller custom panel: ok=%v err=%v res=%+v", ok, err, r)
	}

	// Load() overlay compatibility with a legacy user [targets.grok] stanza specifying maker = "grok".
	legacyCfg, err := loadText(t, `
[targets.grok]
maker = "grok"
cap = "15m"
[[targets.grok.routes]]
provider = "grok"
model = "grok-4.6"
billing = "subscription"
[roles.review]
candidates = ["grok", "opus"]
[roles.panel]
seats = ["opus", "grok"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if legacyCfg.Targets["grok"].Cap != "15m" || legacyCfg.Targets["grok"].Version != "4.7" || legacyCfg.Targets["grok"].Routes[0].Model != "grok-4.6" {
		t.Fatalf("legacy overlay fields: %+v", legacyCfg.Targets["grok"])
	}
	grokCaller := Caller{Providers: []string{"grok"}, Immediate: "grok"}
	r, ok, err = legacyCfg.Resolve(Request{Role: "review", Caller: grokCaller}, probe)
	if err != nil || !ok || len(r.Routes) != 1 || r.Routes[0].Target != "opus" ||
		!slices.Contains(r.Skipped, Skip{Target: "grok", Reason: SameMaker}) {
		t.Fatalf("legacy maker=grok same_maker: ok=%v err=%v res=%+v", ok, err, r)
	}
	r, ok, err = legacyCfg.Resolve(Request{Role: "panel", Caller: grokCaller}, probe)
	if err != nil || !ok || r.Seats[1].Mode != "native_subagent" {
		t.Fatalf("legacy maker=grok panel: ok=%v err=%v res=%+v", ok, err, r)
	}
}

// TestOpenAITargetVersions pins the OpenAI targets' shipped versions: astra
// on GPT-6.3 Astra since 2026-12-12 (every versioned route on its 6.3 id),
// sol still on GPT-6.2 Sol.
func TestOpenAITargetVersions(t *testing.T) {
	d := Defaults()
	for name, want := range map[string]struct{ version, model string }{
		"astra": {"6.3", "gpt-6.3-astra"},
		"sol":   {"6.2", "gpt-6.2-sol"},
	} {
		tg := d.Targets[name]
		if tg.Version != want.version || len(tg.Routes) != 4 {
			t.Fatalf("%s = %+v, want version %s and 4 routes", name, tg, want.version)
		}
		for i, prefix := range []string{"", "chatgpt/", "openai/"} {
			if got := tg.Routes[i].Model; got != prefix+want.model {
				t.Errorf("%s route %d model = %q, want %q", name, i, got, prefix+want.model)
			}
		}
		if got := tg.Routes[3].Model; got != "openrouter/gpt-"+name+"-latest" {
			t.Errorf("%s router route = %q", name, got)
		}
	}
}
