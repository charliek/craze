package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/charliek/craze/internal/acp"
)

// TestGrokProviderData pins the grok value the spawn, auth and TUI cuts read.
func TestGrokProviderData(t *testing.T) {
	p := GrokProvider()
	if p.Name() != "grok" {
		t.Fatalf("name %q", p.Name())
	}
	if got := p.Bins(); !reflect.DeepEqual(got, []string{"grok"}) {
		t.Fatalf("bins %q", got)
	}
	for _, bad := range []string{"agent", "cursor"} {
		if slices.Contains(p.Bins(), bad) {
			t.Fatalf("grok bins must never contain %q", bad)
		}
	}
	if got := p.Dialect(); got != acp.DialectGrok {
		t.Fatalf("dialect %q", got)
	}
	if got := p.AuthMethodIDs(); !reflect.DeepEqual(got, []string{acp.AuthXAIAPIKey, acp.AuthCachedToken}) {
		t.Fatalf("auth ids %q", got)
	}
	if p.LoginHint() != "grok login" {
		t.Fatalf("login hint %q", p.LoginHint())
	}
	wantCaps := Capabilities{
		FastToggle: true, SubagentRows: true, SubagentTranscript: true,
		Effort: true, Modes: true, Todos: true,
		AskCards: true, PlanCards: true, ParameterizedPicker: true,
		Interject: true,
	}
	if p.Capabilities() != wantCaps {
		t.Fatalf("capabilities %+v", p.Capabilities())
	}
	scan := p.SkillScan()
	wantRoots := []string{filepath.Join(".grok", "skills"), filepath.Join(".agents", "skills")}
	if !reflect.DeepEqual(scan.RelRoots, wantRoots) {
		t.Fatalf("rel roots %q", scan.RelRoots)
	}
	if p.ImplementPrompt() != "Implement the plan above." {
		t.Fatalf("implement prompt %q", p.ImplementPrompt())
	}
}

// TestProviderArgsOrder pins argv construction per provider, ExtraArgs first.
func TestProviderArgsOrder(t *testing.T) {
	grok := GrokProvider()
	if got, want := grok.Args([]string{"-script=echo"}, true),
		[]string{"-script=echo", "--no-auto-update", "agent", "--always-approve", "stdio"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("grok force argv %q", got)
	}
	if got, want := grok.Args([]string{"-script=echo"}, false),
		[]string{"-script=echo", "--no-auto-update", "agent", "stdio"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("grok argv %q", got)
	}
}

// TestProviderByNameLookup pins empty-means-grok and the unknown-id error
// (plan 060 A-1, A-3): the empty name is the default provider, grok, and a
// non-empty name no registry holds — cursor's among them, now it is gone — is
// an error naming it, never a fallback to the default.
func TestProviderByNameLookup(t *testing.T) {
	if p, err := ProviderByName(""); err != nil || p.Name() != "grok" || p.Name() != DefaultProvider().Name() {
		t.Fatalf("empty name = %+v, %v; want grok, the default", p, err)
	}
	if DefaultProvider().Name() != "grok" {
		t.Fatalf("the default provider is %q, want grok", DefaultProvider().Name())
	}
	if p, err := ProviderByName("grok"); err != nil || p.Name() != "grok" {
		t.Fatalf("grok = %+v, %v", p, err)
	}
	if p, err := ProviderByName("native"); err != nil || p.Name() != "native" {
		t.Fatalf("native = %+v, %v", p, err)
	}
	for _, name := range []string{"cursor", "agent", "nosuch", "Grok", "GROK", " grok"} {
		p, err := ProviderByName(name)
		if err == nil {
			t.Fatalf("ProviderByName(%q) = %q, want an error", name, p.Name())
		}
		if want := "agent: unknown provider " + strconv.Quote(name); err.Error() != want {
			t.Fatalf("ProviderByName(%q) error %q, want %q", name, err, want)
		}
	}
}

// TestProvidersOrder pins the one registry's order (plan 060 A-1): grok first,
// as the default, then claude, antigravity, codex and native — the order the
// picker, --help and the docs list them in. Cursor is in neither list.
func TestProvidersOrder(t *testing.T) {
	want := []string{"grok", "claude", "antigravity", "codex", "native"}
	var got []string
	for _, p := range Providers() {
		got = append(got, p.Name())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Providers() = %q, want %q", got, want)
	}
	if !slices.Equal(ProviderNames(), want) {
		t.Fatalf("ProviderNames() = %q, want %q", ProviderNames(), want)
	}
}

// TestUnknownProviderInfoIsCapabilityLess (plan 060 A-8): a snapshot naming a
// provider no constructor knows — a session index row written under cursor,
// read by a craze without it — rebuilds as a bare provider: its name, no
// capabilities, no dialect, no skill scan, and no fallback to grok's. The zero
// ProviderInfo is the default's, grok's.
func TestUnknownProviderInfoIsCapabilityLess(t *testing.T) {
	for _, name := range []string{"cursor", "nosuch"} {
		info := ProviderInfo{Name: name}
		if got := info.provider().Name(); got != name {
			t.Fatalf("%s rebuilt as %q", name, got)
		}
		if info.Capabilities() != (Capabilities{}) {
			t.Fatalf("%s has capabilities %+v, want none", name, info.Capabilities())
		}
		if info.Dialect() != "" {
			t.Fatalf("%s has dialect %q, want none", name, info.Dialect())
		}
		if len(info.SkillScan().RelRoots) != 0 {
			t.Fatalf("%s has a skill scan %q", name, info.SkillScan().RelRoots)
		}
		if info.Label() != name {
			t.Fatalf("%s is labelled %q", name, info.Label())
		}
	}
	zero := ProviderInfo{}
	if zero.provider().Name() != "grok" || zero.Capabilities() != GrokProvider().Capabilities() || zero.Dialect() != acp.DialectGrok {
		t.Fatalf("the zero ProviderInfo is %q %+v %q, want grok's", zero.provider().Name(), zero.Capabilities(), zero.Dialect())
	}
}

// TestProviderInfoRoundTrip pins the U1 contract: a snapshot rebuilds its
// provider from the name, so capabilities survive the copy.
func TestProviderInfoRoundTrip(t *testing.T) {
	grok := GrokProvider().Info()
	if got := grok.provider(); got.Name() != "grok" {
		t.Fatalf("rebuilt %+v", got)
	}
	if !grok.Capabilities().SubagentRows {
		t.Fatal("a grok snapshot must report SubagentRows true")
	}
	if !grok.Capabilities().SubagentTranscript {
		t.Fatal("a grok snapshot must report SubagentTranscript true")
	}
	if !grok.Capabilities().FastToggle {
		t.Fatal("a grok snapshot must report FastToggle true")
	}
	if grok.Dialect() != acp.DialectGrok {
		t.Fatalf("dialect %q", grok.Dialect())
	}
}

// TestGrokAuthMethodSelection pins the env-key preference over the daemon's
// default cached_token while the grok home holds no auth.json.
func TestGrokAuthMethodSelection(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	grok := GrokProvider()
	both := &acp.InitializeResult{AuthMethods: []acp.AuthMethod{{ID: acp.AuthCachedToken}, {ID: acp.AuthXAIAPIKey}}}
	t.Setenv("XAI_API_KEY", "test-key")
	if id, meta, ok := newSession(Options{Provider: &grok}).authMethod(both, ""); !ok || id != acp.AuthXAIAPIKey {
		t.Fatalf("env key should win: %q %v %v", id, meta, ok)
	} else if meta["headless"] != true {
		t.Fatalf("grok auth carries headless meta: %v", meta)
	}
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("GROK_CODE_XAI_API_KEY", "")
	if id, _, ok := newSession(Options{Provider: &grok}).authMethod(both, ""); !ok || id != acp.AuthCachedToken {
		t.Fatalf("without a key the cached token wins: %q %v", id, ok)
	}
	if _, _, ok := newSession(Options{Provider: &grok}).authMethod(&acp.InitializeResult{}, ""); ok {
		t.Fatal("no advertised methods means no login")
	}
	if _, _, ok := newSession(Options{Provider: &grok}).authMethod(&acp.InitializeResult{
		AuthMethods: []acp.AuthMethod{{ID: "grok.com"}},
	}, ""); ok {
		t.Fatal("interactive browser login is never picked")
	}
	if _, _, ok := newSession(Options{Provider: &grok}).authMethod(&acp.InitializeResult{
		AuthMethods: []acp.AuthMethod{{ID: acp.AuthXAIAPIKey}},
	}, ""); ok {
		t.Fatal("advertised api_key without an env key is not usable")
	}
}

// TestGrokAuthReadsChildEnv pins that the key has to be in the environment
// the daemon is spawned with: Options.Env replaces the parent environment,
// so a parent key the child cannot see must not pick xai.api_key, and a key
// only the child has must.
func TestGrokAuthReadsChildEnv(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	grok := GrokProvider()
	both := &acp.InitializeResult{AuthMethods: []acp.AuthMethod{{ID: acp.AuthXAIAPIKey}, {ID: acp.AuthCachedToken}}}
	t.Setenv("XAI_API_KEY", "parent-only")
	if id, _, ok := newSession(Options{Provider: &grok, Env: []string{"PATH=/bin", "GROK_HOME=" + os.Getenv("GROK_HOME")}}).authMethod(both, ""); !ok || id != acp.AuthCachedToken {
		t.Fatalf("a key the child cannot see must not be used: %q %v", id, ok)
	}
	t.Setenv("XAI_API_KEY", "")
	if id, _, ok := newSession(Options{Provider: &grok, Env: []string{"XAI_API_KEY=", "GROK_CODE_XAI_API_KEY=child", "GROK_HOME=" + os.Getenv("GROK_HOME")}}).authMethod(both, ""); !ok || id != acp.AuthXAIAPIKey {
		t.Fatalf("a key only the child has must be used: %q %v", id, ok)
	}
}

// TestGrokAuthOrderFollowsAuthJSON (plan 060 § B2): a stored sign-in — the
// grok home's auth.json, the home resolved as grokHome resolves it — puts
// cached_token first, over an env key; without one the env key leads. The
// home is the child's: GROK_HOME (relative to the agent's directory), else
// HOME/.grok. Every other provider keeps its listed order.
func TestGrokAuthOrderFollowsAuthJSON(t *testing.T) {
	grok := GrokProvider()
	both := &acp.InitializeResult{AuthMethods: []acp.AuthMethod{{ID: acp.AuthXAIAPIKey}, {ID: acp.AuthCachedToken}}}
	signedIn := t.TempDir()
	writeAuthJSON(t, signedIn)
	empty := t.TempDir()
	home := t.TempDir()
	writeAuthJSON(t, filepath.Join(home, ".grok"))
	cwd := t.TempDir()
	writeAuthJSON(t, filepath.Join(cwd, "rel-grok"))
	for _, tc := range []struct {
		name string
		env  map[string]string
		cwd  string
		want string
	}{
		{"auth.json beats the key", map[string]string{"GROK_HOME": signedIn, "XAI_API_KEY": "k"}, "", acp.AuthCachedToken},
		{"no auth.json: the key", map[string]string{"GROK_HOME": empty, "XAI_API_KEY": "k"}, "", acp.AuthXAIAPIKey},
		{"no auth.json, no key", map[string]string{"GROK_HOME": empty}, "", acp.AuthCachedToken},
		{"HOME/.grok without GROK_HOME", map[string]string{"HOME": home, "XAI_API_KEY": "k"}, "", acp.AuthCachedToken},
		{"a relative GROK_HOME is the agent's directory's", map[string]string{"GROK_HOME": "rel-grok", "HOME": empty, "XAI_API_KEY": "k"}, cwd, acp.AuthCachedToken},
		{"a relative GROK_HOME elsewhere", map[string]string{"GROK_HOME": "rel-grok", "HOME": home, "XAI_API_KEY": "k"}, empty, acp.AuthXAIAPIKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string { return tc.env[k] }
			id, meta, ok := grok.authFor(both, getenv, tc.cwd)
			if !ok || id != tc.want {
				t.Fatalf("picked %q (%v), want %q", id, ok, tc.want)
			}
			if meta["headless"] != true {
				t.Fatalf("meta %v", meta)
			}
		})
	}
	// The unified build advertises cached_token and grok.com alone.
	unified := &acp.InitializeResult{AuthMethods: []acp.AuthMethod{{ID: acp.AuthCachedToken}, {ID: "grok.com"}}}
	if id, _, ok := grok.authFor(unified, func(k string) string { return map[string]string{"GROK_HOME": empty, "XAI_API_KEY": "k"}[k] }, ""); !ok || id != acp.AuthCachedToken {
		t.Fatalf("unified build: %q %v", id, ok)
	}
	// The order is grok's alone: another provider's methods are listed as
	// they always were (claude declares none).
	claude := ClaudeProvider()
	if got := claude.authOrder(func(k string) string { return map[string]string{"GROK_HOME": signedIn}[k] }, ""); len(got) != 0 {
		t.Fatalf("claude order %+v", got)
	}
}

// TestGrokSignedIn: present, absent, and not knowing (no home to look in).
func TestGrokSignedIn(t *testing.T) {
	signedIn := t.TempDir()
	writeAuthJSON(t, signedIn)
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if present, absent := GrokSignedIn(env(map[string]string{"GROK_HOME": signedIn}), ""); !present || absent {
		t.Fatalf("with auth.json: present %v absent %v", present, absent)
	}
	if present, absent := GrokSignedIn(env(map[string]string{"GROK_HOME": t.TempDir()}), ""); present || !absent {
		t.Fatalf("without auth.json: present %v absent %v", present, absent)
	}
	// A home that is a file: the stat fails with ENOTDIR, which confirms
	// nothing either way.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if present, absent := GrokSignedIn(env(map[string]string{"GROK_HOME": file}), ""); present || absent {
		t.Fatalf("an unreadable home: present %v absent %v", present, absent)
	}
}

func writeAuthJSON(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestGrokFastOption (plan 060 § B1): on grok, the unified build's fast —
// id fast, no category, a select whose values are exactly false and true — is
// the fast toggle; nothing close to it is, and no other provider reads it as
// one. The model_config rule is unchanged for every provider, claude's
// refusal included.
func TestGrokFastOption(t *testing.T) {
	grokFast := ConfigOption{ID: "fast", Name: "Speed", Type: "select", Current: "false",
		SelectValues: []SelectValue{{Value: "false", Name: "Standard"}, {Value: "true", Name: "Fast"}}}
	with := func(f func(*ConfigOption)) ConfigOption {
		o := grokFast
		o.SelectValues = slices.Clone(grokFast.SelectValues)
		f(&o)
		return o
	}
	grok, claude := GrokProvider(), ClaudeProvider()
	if !grok.isFastOption(grokFast) {
		t.Fatal("grok's uncategorised fast is its fast toggle")
	}
	if !grok.isFastOption(with(func(o *ConfigOption) { o.SelectValues[0], o.SelectValues[1] = o.SelectValues[1], o.SelectValues[0] })) {
		t.Fatal("the values' order is no evidence")
	}
	for name, opt := range map[string]ConfigOption{
		"another id":     with(func(o *ConfigOption) { o.ID = "speed" }),
		"a category":     with(func(o *ConfigOption) { o.Category = "thought_level" }),
		"no type":        with(func(o *ConfigOption) { o.Type = "" }),
		"a boolean":      with(func(o *ConfigOption) { o.Type = "boolean" }),
		"other values":   with(func(o *ConfigOption) { o.SelectValues[1].Value = "on" }),
		"a third value":  with(func(o *ConfigOption) { o.SelectValues = append(o.SelectValues, SelectValue{Value: "turbo"}) }),
		"one value":      with(func(o *ConfigOption) { o.SelectValues = o.SelectValues[:1] }),
		"false twice":    with(func(o *ConfigOption) { o.SelectValues[1].Value = "false" }),
		"capitalised id": with(func(o *ConfigOption) { o.ID = "Fast" }),
	} {
		if grok.isFastOption(opt) {
			t.Errorf("%s: grok read %+v as its fast toggle", name, opt)
		}
	}
	for _, p := range []Provider{claude, AntigravityProvider(), CodexProvider(), NativeProvider()} {
		if p.isFastOption(grokFast) {
			t.Errorf("%s read grok's uncategorised fast as a fast toggle", p.Name())
		}
	}
	modelConfig := ConfigOption{ID: "fast", Name: "Fast", Category: "model_config", Type: "select",
		SelectValues: []SelectValue{{Value: "false"}, {Value: "true"}}}
	for _, p := range []Provider{grok, claude} {
		if !p.isFastOption(modelConfig) {
			t.Errorf("%s: the model_config fast is still a fast toggle", p.Name())
		}
	}
	// claude's refusal still reads its own model_config fast, and only that.
	if !claude.Info().ConfigHidden(modelConfig) || claude.Info().ConfigHidden(grokFast) {
		t.Fatal("claude's fast refusal moved")
	}
	snap := Snapshot{Provider: grok.Info(), Config: []ConfigOption{grokFast}}
	if got := FastOption(snap); got == nil || got.ID != "fast" {
		t.Fatalf("FastOption on a grok snapshot: %+v", got)
	}
	if got := FastOption(Snapshot{Provider: claude.Info(), Config: []ConfigOption{grokFast}}); got != nil {
		t.Fatalf("FastOption on a claude snapshot: %+v", got)
	}
	if off, on, ok := FastOnOff(&grokFast); !ok || off != "false" || on != "true" {
		t.Fatalf("FastOnOff %q %q %v", off, on, ok)
	}
}

// TestGrokFastOptionFromTheWire (review C1 #1): what grok's fast is read off
// is the option as parsed from the agent's JSON. Only a select the agent
// typed "select", with its own false and true values, is the toggle: an
// uncategorised `fast` advertised as a boolean — whose values
// parseConfigOption synthesizes — or with no type at all is not.
func TestGrokFastOptionFromTheWire(t *testing.T) {
	grok := GrokProvider().Info()
	for _, tc := range []struct {
		name, wire string
		want       bool
	}{
		{"the unified build's select", `[{"id":"fast","name":"Speed","type":"select","currentValue":"false","options":[{"value":"false","name":"Standard"},{"value":"true","name":"Fast"}]}]`, true},
		{"a boolean", `[{"id":"fast","name":"Speed","type":"boolean","currentValue":false}]`, false},
		{"a boolean with options", `[{"id":"fast","name":"Speed","type":"boolean","currentValue":"false","options":[{"value":"false","name":"Standard"},{"value":"true","name":"Fast"}]}]`, false},
		{"no type", `[{"id":"fast","name":"Speed","currentValue":"false","options":[{"value":"false","name":"Standard"},{"value":"true","name":"Fast"}]}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := parseReplyConfigOptions(json.RawMessage(tc.wire))
			if err != nil || len(opts) != 1 {
				t.Fatalf("parsed %+v, %v", opts, err)
			}
			if got := FastOption(Snapshot{Provider: grok, Config: opts}) != nil; got != tc.want {
				t.Fatalf("fast toggle %v, want %v: %+v", got, tc.want, opts[0])
			}
			if got := FastOption(Snapshot{Provider: grok, Config: parseConfigOptions(json.RawMessage(tc.wire))}) != nil; got != tc.want {
				t.Fatalf("over the push path: fast toggle %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSessionCopiesProviderAtNew(t *testing.T) {
	p := GrokProvider()
	s := newSession(Options{Provider: &p})
	p = ClaudeProvider()
	if s.provider().Name() != "grok" {
		t.Fatalf("mutating the caller's provider changed the session: %q", s.provider().Name())
	}
}

func TestSkillScanReturnsCopies(t *testing.T) {
	p := GrokProvider()
	scan := p.SkillScan()
	scan.RelRoots[0] = "mutated"
	got := p.SkillScan()
	if got.RelRoots[0] == "mutated" {
		t.Fatal("SkillScan shared backing storage")
	}
}
