package modeltable

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestShippedCatalog is the check a catalog change has to pass (plan 031
// §3.1; RELEASING.md): catalog.toml decodes strictly into its own schema,
// every provider has a display name, a valid driver and base URL and at least
// one env_keys name and no key — the ChatGPT plan's none at all, since it
// signs in (plan 033 §3.11) — every model validates against the catalog's own
// providers, no two aliases share an identity, provider_order names every
// provider exactly once and nothing else, each provider's start is models of
// its own (plan 038 §2), the retired aliases are unique and none is a model,
// and no model's identity is a retired one. Merged over an empty directory it
// is a valid Table, with no default model of its own. And plan 044 §3.5's
// Anthropic rules: its provider takes no endpoint and no start (its start is
// [anthropic_defaults] start_family's newest), every seed is anthropic/<its
// wire id> and carries the three catalog-only keys — family, released,
// thinking — which no other model carries.
func TestShippedCatalog(t *testing.T) {
	c, err := shippedCatalog()
	if err != nil {
		t.Fatalf("the embedded catalog does not decode: %v", err)
	}
	if err := c.validate(CatalogFile); err != nil {
		t.Fatalf("the shipped catalog breaks a rule the merge relies on: %v", err)
	}
	// The rules restated one by one, so a failure reads as the rule it
	// breaks even if validate itself were wrong.
	for id, p := range c.Providers {
		if p.Driver == DriverChatGPT {
			if id != ChatGPTProvider || p.Name == "" || len(p.EnvKeys) != 0 || p.BaseURL != "" || p.APIKey != "" || p.Source != "" {
				t.Errorf("provider %q = %+v: want the chatgpt id, a name, and no env_keys, base URL, key or source", id, p)
			}
			continue
		}
		if p.Name == "" || len(p.EnvKeys) == 0 || p.APIKey != "" || p.Source != "" {
			t.Errorf("provider %q = %+v: want a name, env_keys, no key, no source", id, p)
		}
	}
	ids := map[identity]string{}
	for alias, m := range c.Models {
		id := identity{m.Provider, m.WireModel}
		if other, ok := ids[id]; ok {
			t.Errorf("%s and %s share the identity %v", alias, other, id)
		}
		ids[id] = alias
		onAnthropic := c.Providers[m.Provider].Driver == DriverAnthropic
		seed := m.Family != "" && m.Released != "" && m.Thinking != "" && alias == AnthropicAliasPrefix+m.WireModel
		switch {
		case onAnthropic && !seed:
			t.Errorf("Anthropic seed %s = %+v: want anthropic/<wire id> with a family, a release and a thinking", alias, m)
		case !onAnthropic && anthropicOnlyKey(m) != "":
			t.Errorf("%s is no Anthropic model but sets %s", alias, anthropicOnlyKey(m))
		}
	}
	if p := c.Providers[AnthropicProvider]; p.Driver != DriverAnthropic || p.BaseURL != "" || c.Starts[AnthropicProvider] != nil {
		t.Errorf("anthropic = %+v, start %q: want the anthropic driver, no base URL and no start key", p, c.Starts[AnthropicProvider])
	}
	if !slices.Equal(slices.Sorted(slices.Values(c.ProviderOrder)), slices.Sorted(maps.Keys(c.Providers))) {
		t.Errorf("provider_order %q does not name every provider once: %q", c.ProviderOrder, slices.Sorted(maps.Keys(c.Providers)))
	}
	for id, start := range c.Starts {
		if id == ChatGPTProvider || len(start) == 0 {
			t.Errorf("provider %q has start %q: want none for the ChatGPT plan, and a non-empty one otherwise", id, start)
		}
		for _, alias := range start {
			if m, ok := c.Models[alias]; !ok || m.Provider != id {
				t.Errorf("provider %q's start %q is not one of its models (%+v)", id, alias, m)
			}
		}
	}
	retired := map[string]bool{}
	for _, r := range c.Retired {
		if retired[r.Alias] {
			t.Errorf("%s is retired twice", r.Alias)
		}
		retired[r.Alias] = true
		if _, ok := c.Models[r.Alias]; ok {
			t.Errorf("retired %s is still a model", r.Alias)
		}
		for _, w := range r.WireModels {
			if alias, ok := ids[identity{r.Provider, w}]; ok {
				t.Errorf("retired identity %s %s is shipped model %s", r.Provider, w, alias)
			}
		}
	}
	tbl, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("the catalog alone does not load: %v", err)
	}
	if err := tbl.Validate(); err != nil {
		t.Fatalf("the catalog alone is not a valid Table: %v", err)
	}
	if tbl.DefaultModel != "" || tbl.ProviderOrder != nil || !slices.Equal(tbl.StartOrder(), c.ProviderOrder) {
		t.Fatalf("the catalog alone pins %q, orders %q (start order %q); want no pin and the catalog's order", tbl.DefaultModel, tbl.ProviderOrder, tbl.StartOrder())
	}
	// The vision flags (plan 033 X57, from V2's live probe): exactly these
	// models were seen to describe a pasted screenshot, so exactly these are
	// true; glm-5.3 stays false, which is what the composer's paste note and
	// the host's placeholder (D-38, P8) are for.
	// Plan 038 §2.5 adds Ember-1 and GLM 5.3 Flash on Fireworks, each seen
	// taking an image live; GLM 5.3 on Fireworks does not, as on Z.AI. The
	// OpenRouter *-latest routers (2026-10-09) keep their models' flags, and
	// DeepSeek Flash Latest and MiMo V2.6 Pro were seen describing an image
	// read from disk; GLM Latest, GLM 5.3 on OpenRouter, takes text only.
	// Plan 044 adds the thirteen Anthropic seeds (plan 050 a fourteenth, Fable 5.2): each takes image input by
	// the account's list (image_input), and the four headline models were seen
	// describing an image live before they shipped (P31). Plan 045's Muse
	// Wonder 1.0 named an image's colour live (MW-7) and read one from disk
	// through craze. Gemini 4 Argon on OpenRouter (2026-10-13) described an
	// image read from disk through craze. Plan 050's four OpenAI models each
	// named an image's colour live (2026-11-11), and Luna described one read
	// from disk through craze.
	seesImages := map[string]bool{
		"openai/gpt-6-astra": true, "openai/gpt-6-luna": true,
		"openai/gpt-6.1-sol": true, "openai/gpt-6.1-terra": true,
		"anthropic/claude-fable-5": true, "anthropic/claude-fable-5-1": true,
		"anthropic/claude-haiku-4-5-20251001": true, "anthropic/claude-haiku-5-5": true,
		"anthropic/claude-opus-4-5-20251101": true, "anthropic/claude-opus-4-6": true,
		"anthropic/claude-opus-4-7": true, "anthropic/claude-opus-4-8": true,
		"anthropic/claude-opus-5": true, "anthropic/claude-opus-5-5": true,
		"anthropic/claude-sonnet-4-6": true, "anthropic/claude-sonnet-5": true,
		"anthropic/claude-sonnet-5-5":   true,
		"fireworks/deepseek-v4p1-flash": true, "fireworks/kimi-k3": true,
		// Plan 050's refresh, each seen describing an image read from disk
		// through craze on 2026-11-11.
		"anthropic/claude-fable-5-2": true, "fireworks/deepseek-v4p1-flash-1017": true,
		"fireworks/kimi-k3p1-pro": true, "muse-ember-1.0": true,
		"openrouter/gemini-pro-latest": true, "openrouter/gpt-terra-latest": true,
		"openrouter/minimax-m3.1-flash": true,
		"fireworks/ember-1":             true, "fireworks/glm-5p3-flash": true,
		"fireworks/qwen3p8-max": true, "glm-5.3-flash": true,
		"muse-spark-1.3": true, "muse-spark-1.3-contributor": true,
		"muse-wonder-1.0":                  true,
		"openrouter/deepseek-flash-latest": true, "openrouter/gemini-4-argon": true,
		"openrouter/gemini-flash-latest": true, "openrouter/glm-flash-latest": true,
		"openrouter/gpt-astra-latest": true, "openrouter/gpt-luna-latest": true,
		"openrouter/gpt-sol-latest": true, "openrouter/mimo-v2.6-pro": true,
		"openrouter/minimax-m3": true,
		// The 2026-11-17 refresh: Hydrogen and Qwen4 Max each described an
		// image read from disk through craze; the GPT-6.2 seeds take image
		// input by their model pages, and each described one through craze on
		// an OpenAI key.
		"openrouter/gemini-4-hydrogen": true, "openrouter/qwen4-max": true,
		"openai/gpt-6.2-astra": true, "openai/gpt-6.2-sol": true,
		// GPT-6.3 Astra (2026-12-12) takes image input by its model page and
		// described one read from disk through craze on an OpenAI key.
		"openai/gpt-6.3-astra": true,
		// 2026-11-18: Gemini 4 Neon described an image read from disk
		// through craze.
		"openrouter/gemini-4-neon": true,
		// 2026-11-27: GLM 5.4 on the Z.AI Coding Plan described an image on
		// the endpoint and read from disk through craze (GLM 5.3 refuses one).
		"glm-5.4": true,
		// Plan 050 C5's Muse models through OpenRouter: vision as OpenRouter's
		// model list says and Meta's direct entries are (both take image
		// input); live through craze on 2026-11-11 only a tool loop was run on
		// these routes.
		"openrouter/muse-spark-1.3": true, "openrouter/muse-wonder": true,
	}
	for alias := range seesImages {
		if md, ok := tbl.Models[alias]; !ok || !md.Vision {
			t.Errorf("%s: vision = %v (present %v), want true", alias, md.Vision, ok)
		}
	}
	for _, alias := range []string{"glm-5.3", "fireworks/glm-5p3", "openrouter/glm-latest"} {
		if md, ok := tbl.Models[alias]; !ok || md.Vision {
			t.Errorf("%s: vision = %v (present %v), want false", alias, md.Vision, ok)
		}
	}
	for alias, md := range tbl.Models {
		if md.Vision && !seesImages[alias] {
			t.Errorf("%s is marked vision but is not on X57's list", alias)
		}
	}
	// The OpenAI key's seeds (plan 050) are named so that a bare
	// gpt-6.1-sol never binds to the key route: --model matches a display
	// name as the agent normalises it (lowercase, spaces and underscores as
	// dashes, agent.normalizeIdent), and the ChatGPT plan's models are named
	// for the bare slug. Only the openai seeds: Claude Fable 5, Opus 5 and
	// Sonnet 5 normalise to their aliases' suffixes, harmlessly.
	normalize := strings.NewReplacer(" ", "-", "_", "-")
	for alias, m := range c.Models {
		if m.Provider != "openai" {
			continue
		}
		_, rest, _ := strings.Cut(alias, "/")
		if normalize.Replace(strings.ToLower(m.Name)) == rest {
			t.Errorf("%s is named %q, which a bare %s would match", alias, m.Name, rest)
		}
	}
}

// shippedAliasHistory reads testdata/shipped-aliases.txt: one alias a line,
// blank lines and # comments skipped.
func shippedAliasHistory(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/shipped-aliases.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ln := range strings.Split(string(b), "\n") {
		if ln = strings.TrimSpace(ln); ln != "" && !strings.HasPrefix(ln, "#") {
			out = append(out, ln)
		}
	}
	return out
}

// checkAliasHistory is the retirement procedure as a rule (plan 031 §3.1;
// RELEASING.md): every alias craze has shipped is still a model or a retired
// alias, and every model is in the history. It returns each break.
func checkAliasHistory(c *Catalog, history []string) []string {
	var bad []string
	retired := map[string]bool{}
	for _, r := range c.Retired {
		retired[r.Alias] = true
	}
	inHistory := map[string]bool{}
	for _, a := range history {
		inHistory[a] = true
		if _, ok := c.Models[a]; !ok && !retired[a] {
			bad = append(bad, a+" was shipped and is neither a model nor a [[retired]] alias")
		}
	}
	for a := range c.Models {
		if !inHistory[a] {
			bad = append(bad, a+" is a model missing from testdata/shipped-aliases.txt")
		}
	}
	slices.Sort(bad)
	return bad
}

// TestShippedCatalogHistory makes retirement a test failure, not a memory
// (plan 031 review r5): removing a model from catalog.toml without a
// [[retired]] row, or adding one without recording it in the history, breaks
// `make test`.
func TestShippedCatalogHistory(t *testing.T) {
	c, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	history := shippedAliasHistory(t)
	for _, b := range checkAliasHistory(c, history) {
		t.Error(b)
	}
	// Negative controls: a model deleted from a copy without retiring it, and
	// a model added without a history line, are each a break.
	dropped := *c
	dropped.Models = maps.Clone(c.Models)
	delete(dropped.Models, "glm-5.3")
	if bad := checkAliasHistory(&dropped, history); len(bad) != 1 || !strings.HasPrefix(bad[0], "glm-5.3 was shipped") {
		t.Errorf("a model removed without retiring it reports %q", bad)
	}
	added := *c
	added.Models = maps.Clone(c.Models)
	added.Models["brand-new"] = c.Models["glm-5.3"]
	if bad := checkAliasHistory(&added, history); len(bad) != 1 || !strings.HasPrefix(bad[0], "brand-new is a model missing") {
		t.Errorf("a model added without a history line reports %q", bad)
	}
	// Retiring it instead is fine.
	dropped.Retired = append(slices.Clone(c.Retired), Retired{Alias: "glm-5.3", Provider: "zai-coding-plan"})
	if bad := checkAliasHistory(&dropped, history); len(bad) != 0 {
		t.Errorf("a retired model reports %q", bad)
	}
}

// TestShippedCatalogOwnerDecisions pins the decisions about the catalog's
// contents that are not rules of its shape (plan 031 P5, §3.1): the
// providers' display names, the ChatGPT plan's among them (plan 033 §3.11),
// and no generic MODEL_API_KEY — a variable that name could be set for
// anything, and would fund (and be redacted as) Meta. And the ChatGPT plan's
// defaults: gpt-6.1-sol then gpt-5.6-sol to start on, gpt-6-astra at low
// effort, gpt-6.3-astra at high, and none of it a model of the catalog's. And plan 038 §2: the
// provider order, each provider's start, the three Fireworks models it adds
// and the prices it fills. And OpenRouter's models (2026-10-09): each family
// with a ~<family>-latest router is on it, so a new release needs no catalog
// change, and the numbered aliases it replaced retire the alias only. And plan
// 044: the Anthropic provider, next to last in the order (O4); its fourteen seeds;
// [anthropic_defaults] — the newest Opus to start on (O1), medium effort for
// every model (D3), every model offered (O3); a key alone starts a session
// on anthropic/claude-opus-5-5 at medium; and the four headline prices (LF-8,
// P29: Sonnet 5.5's cache hit is $0.10). And plan 045: Muse Wonder 1.0 on
// Meta, with Spark still Meta's start (the owner's pin). And plan 047 D14:
// Meta on its Responses API (driver openai-responses), at its own endpoint and
// variable. And Gemini 4 Argon on OpenRouter (2026-10-13), on its numbered id.
// And plan 050: the OpenAI key's provider, last in the order, and its four
// seeds, each with a long-context tier.
func TestShippedCatalogOwnerDecisions(t *testing.T) {
	c, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for id, p := range c.Providers {
		names[id] = p.Name
		if slices.Contains(p.EnvKeys, "MODEL_API_KEY") {
			t.Errorf("provider %q ships MODEL_API_KEY", id)
		}
	}
	want := map[string]string{"anthropic": "Anthropic", "chatgpt": "ChatGPT plan", "fireworks": "Fireworks", "meta": "Meta", "openai": "OpenAI", "openrouter": "OpenRouter", "zai-coding-plan": "Z.AI Coding Plan"}
	if !maps.Equal(names, want) {
		t.Fatalf("providers = %v, want %v", names, want)
	}
	if c.Providers["chatgpt"].Driver != DriverChatGPT {
		t.Fatalf("chatgpt's driver = %q", c.Providers["chatgpt"].Driver)
	}
	if p := c.Providers["meta"]; p.Driver != DriverOpenAIResponses || p.BaseURL != "https://api.meta.ai/v1" || !slices.Equal(p.EnvKeys, []string{"META_API_KEY"}) {
		t.Fatalf("meta = %+v, want driver %q at https://api.meta.ai/v1 on META_API_KEY", p, DriverOpenAIResponses)
	}
	wantDefaults := ChatGPTDefaults{Start: []string{"gpt-6.2-sol", "gpt-6.1-sol", "gpt-5.6-sol"}, startSet: true, ModelsClientVersion: "0.177.1", Models: map[string]ChatGPTModelDefaults{"gpt-6-astra": {DefaultEffort: "low"}, "gpt-6.3-astra": {DefaultEffort: "high"}}}
	if !reflect.DeepEqual(c.ChatGPT, wantDefaults) {
		t.Fatalf("[chatgpt_defaults] = %+v, want %+v", c.ChatGPT, wantDefaults)
	}
	for alias, m := range c.Models {
		if m.Provider == ChatGPTProvider || strings.HasPrefix(alias, ChatGPTAliasPrefix) {
			t.Errorf("%s is a shipped model of the ChatGPT plan; its models are the account's own", alias)
		}
	}
	if want := []string{"zai-coding-plan", "chatgpt", "fireworks", "openrouter", "meta", "anthropic", "openai"}; !slices.Equal(c.ProviderOrder, want) {
		t.Fatalf("provider_order = %q, want %q", c.ProviderOrder, want)
	}
	// Plan 050 C5: one source per maker, in the owner's order of 2026-11-11,
	// and the makers as the plan's table tags them — a provider's for every
	// model of it, a host's or an aggregator's model its own. Kimi, Gemini,
	// MiniMax, MiMo, Qwen and Fireworks' own Ember-1 have no maker (one
	// source each).
	if want := []string{"zai-coding-plan", "chatgpt", "meta", "openai", "anthropic", "fireworks", "openrouter"}; !slices.Equal(c.SourceOrder, want) {
		t.Fatalf("source_order = %q, want %q", c.SourceOrder, want)
	}
	if want := map[string]string{"chatgpt": "openai", "openai": "openai", "meta": "meta", "zai-coding-plan": "zai", "anthropic": "anthropic"}; !maps.Equal(c.ProviderMakers, want) {
		t.Fatalf("provider makers = %v, want %v", c.ProviderMakers, want)
	}
	// A key found only in the environment is never chosen for the owner on
	// openai, and on no other provider: marking a released one would refuse
	// starts that work today (the owner's decision of 2026-11-12).
	if want := map[string]bool{"openai": true}; !maps.Equal(c.EnvKeyByNameOnly, want) {
		t.Fatalf("env_key_by_name_only = %v, want %v", c.EnvKeyByNameOnly, want)
	}
	wantModelMakers := map[string]string{
		"openrouter/gpt-sol-latest": "openai", "openrouter/gpt-astra-latest": "openai",
		"openrouter/gpt-luna-latest": "openai", "openrouter/gpt-terra-latest": "openai",
		"fireworks/glm-5p3": "zai", "fireworks/glm-5p3-flash": "zai",
		"openrouter/glm-latest": "zai", "openrouter/glm-flash-latest": "zai",
		"fireworks/deepseek-v4p1-flash-1017": "deepseek", "fireworks/deepseek-v4p1-flash": "deepseek",
		"openrouter/deepseek-flash-latest": "deepseek",
		"openrouter/muse-spark-1.3":        "meta", "openrouter/muse-wonder": "meta",
	}
	gotModelMakers := map[string]string{}
	for alias, m := range c.Models {
		if m.Maker != "" {
			gotModelMakers[alias] = m.Maker
		}
	}
	if !maps.Equal(gotModelMakers, wantModelMakers) {
		t.Fatalf("model makers = %v, want %v", gotModelMakers, wantModelMakers)
	}
	shippedTable, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for alias, m := range shippedTable.Models {
		want := cmp.Or(wantModelMakers[alias], c.ProviderMakers[m.Provider])
		if m.Maker != want {
			t.Errorf("%s loads with maker %q, want %q", alias, m.Maker, want)
		}
	}
	wantStarts := map[string][]string{
		"zai-coding-plan": {"glm-5.4"},
		"fireworks":       {"fireworks/deepseek-v4p1-flash-1017"},
		"openrouter":      {"openrouter/gemini-4-hydrogen"},
		"meta":            {"muse-spark-1.3-contributor"},
		"openai":          {"openai/gpt-6.2-sol"},
	}
	if !reflect.DeepEqual(c.Starts, wantStarts) {
		t.Fatalf("starts = %q, want %q", c.Starts, wantStarts)
	}
	// OpenRouter's models and their wire ids: a family's router where
	// OpenRouter has one, the numbered id where it does not (Gemini 4 Argon,
	// Hydrogen and Neon, MiMo, MiniMax, Meta's Muse models, Qwen4 Max).
	wantOpenRouter := map[string]string{
		"openrouter/deepseek-flash-latest": "~deepseek/deepseek-flash-latest",
		"openrouter/gemini-4-argon":        "google/gemini-4-argon",
		"openrouter/gemini-4-hydrogen":     "google/gemini-4-hydrogen",
		"openrouter/gemini-4-neon":         "google/gemini-4-neon",
		"openrouter/gemini-flash-latest":   "~google/gemini-flash-latest",
		"openrouter/gemini-pro-latest":     "~google/gemini-pro-latest",
		"openrouter/glm-flash-latest":      "~z-ai/glm-flash-latest",
		"openrouter/glm-latest":            "~z-ai/glm-latest",
		"openrouter/gpt-astra-latest":      "~openai/gpt-astra-latest",
		"openrouter/gpt-luna-latest":       "~openai/gpt-luna-latest",
		"openrouter/gpt-sol-latest":        "~openai/gpt-sol-latest",
		"openrouter/gpt-terra-latest":      "~openai/gpt-terra-latest",
		"openrouter/mimo-v2.6-pro":         "xiaomi/mimo-v2.6-pro",
		"openrouter/minimax-m3":            "minimax/minimax-m3",
		"openrouter/minimax-m3.1-flash":    "minimax/minimax-m3.1-flash",
		"openrouter/muse-spark-1.3":        "meta/muse-spark-1.3",
		"openrouter/muse-wonder":           "meta/muse-wonder",
		"openrouter/qwen4-max":             "qwen/qwen4-max",
	}
	gotOpenRouter := map[string]string{}
	for alias, m := range c.Models {
		if m.Provider == "openrouter" {
			gotOpenRouter[alias] = m.WireModel
		}
	}
	if !maps.Equal(gotOpenRouter, wantOpenRouter) {
		t.Fatalf("OpenRouter's models = %q, want %q", gotOpenRouter, wantOpenRouter)
	}
	// OpenRouter takes only low, high and max for GLM and DeepSeek (its model
	// list's supported_efforts), so those routers offer no others.
	for _, alias := range []string{"openrouter/deepseek-flash-latest", "openrouter/glm-flash-latest", "openrouter/glm-latest"} {
		if got := c.Models[alias].Efforts; !slices.Equal(got, []string{"low", "high", "max"}) {
			t.Errorf("%s efforts = %q, want low, high, max", alias, got)
		}
	}
	// Gemini 4 Argon: its supported_efforts at OpenRouter's default, medium,
	// and a ceiling every endpoint takes (its Vertex endpoints' 65536).
	if m := c.Models["openrouter/gemini-4-argon"]; m.Name != "Gemini 4 Argon (OpenRouter)" || m.ContextWindow != 1048576 || m.MaxOutputTokens != 65536 ||
		!slices.Equal(m.Efforts, []string{"low", "medium", "high"}) || m.DefaultEffort != "medium" || !m.Vision {
		t.Errorf("openrouter/gemini-4-argon = %+v", m)
	}
	// Meta's models (plan 045): the two Spark 1.3 tiers and Muse Wonder 1.0,
	// each on its own wire id. Wonder takes minimal to max (the API refuses
	// none, MW-6) at Spark's default, high, and its ceiling is the family's
	// 131072, not the window (D2); the start above stays Spark's contributor.
	wantMeta := map[string]string{
		"muse-ember-1.0":             "muse-ember-1.0",
		"muse-spark-1.3":             "muse-spark-1.3",
		"muse-spark-1.3-contributor": "muse-spark-1.3-contributor",
		"muse-wonder-1.0":            "muse-wonder-1.0",
	}
	gotMeta := map[string]string{}
	for alias, m := range c.Models {
		if m.Provider == "meta" {
			gotMeta[alias] = m.WireModel
		}
	}
	if !maps.Equal(gotMeta, wantMeta) {
		t.Fatalf("Meta's models = %q, want %q", gotMeta, wantMeta)
	}
	if m := c.Models["muse-wonder-1.0"]; m.Name != "Muse Wonder 1.0 (Meta)" || m.ContextWindow != 1048576 || m.MaxOutputTokens != 131072 ||
		!slices.Equal(m.Efforts, []string{"minimal", "low", "medium", "high", "xhigh", "max"}) || m.DefaultEffort != "high" || !m.Vision {
		t.Errorf("muse-wonder-1.0 = %+v", m)
	}
	// Spark's efforts (plan 047 D6, O3): Spark 1.3 takes max, as Meta's docs
	// say; its contributor tier stays at minimal to xhigh (no evidence that
	// max does more there, SM-4). Both at high.
	for alias, want := range map[string][]string{
		"muse-spark-1.3":             {"minimal", "low", "medium", "high", "xhigh", "max"},
		"muse-spark-1.3-contributor": {"minimal", "low", "medium", "high", "xhigh"},
	} {
		if m := c.Models[alias]; !slices.Equal(m.Efforts, want) || m.DefaultEffort != "high" {
			t.Errorf("%s efforts %q at %q; want %q at high", alias, m.Efforts, m.DefaultEffort, want)
		}
	}
	// The three Fireworks models (§2.5), as verified live.
	for alias, want := range map[string]struct {
		wire, name, effort string
		vision             bool
	}{
		"fireworks/ember-1":       {"accounts/fireworks/models/ember-1", "Ember-1 (Fireworks)", "high", true},
		"fireworks/glm-5p3":       {"accounts/fireworks/models/glm-5p3", "GLM 5.3 (Fireworks)", "max", false},
		"fireworks/glm-5p3-flash": {"accounts/fireworks/models/glm-5p3-flash", "GLM 5.3 Flash (Fireworks)", "high", true},
	} {
		m := c.Models[alias]
		if m.Provider != "fireworks" || m.WireModel != want.wire || m.Name != want.name || m.ContextWindow != 1048576 ||
			!slices.Equal(m.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) || m.DefaultEffort != want.effort || m.Vision != want.vision {
			t.Errorf("%s = %+v", alias, m)
		}
	}
	// The prices (§2.5, §2.6): input, output, cache read, per 1M tokens.
	for alias, want := range map[string][3]float64{
		"fireworks/ember-1":                  {3.0, 15.0, 0.3},
		"fireworks/glm-5p3":                  {1.4, 4.4, 0.26},
		"fireworks/glm-5p3-flash":            {0.15, 0.5, 0.03},
		"fireworks/qwen3p8-max":              {2.0, 6.0, 0.25},
		"openrouter/deepseek-flash-latest":   {0.3, 1.2, 0.006},
		"openrouter/gemini-4-argon":          {2.0, 10.0, 0.1},
		"openrouter/gemini-flash-latest":     {0.75, 3.75, 0.075},
		"openrouter/glm-flash-latest":        {0.15, 0.5, 0.03},
		"openrouter/glm-latest":              {1.4, 4.4, 0.26},
		"openrouter/mimo-v2.6-pro":           {0.435, 0.87, 0.0036},
		"openrouter/minimax-m3":              {0.3, 1.2, 0.06},
		"openrouter/minimax-m3.1-flash":      {0.15, 0.6, 0.015},
		"openrouter/gemini-pro-latest":       {2.0, 10.0, 0.1},
		"fireworks/kimi-k3":                  {3.0, 15.0, 0.3},
		"fireworks/kimi-k3p1-pro":            {2.0, 10.0, 0.2},
		"fireworks/deepseek-v4p1-flash":      {0.3, 1.2, 0.006},
		"fireworks/deepseek-v4p1-flash-1017": {0.3, 1.2, 0.006},
		"muse-ember-1.0":                     {0.1, 0.5, 0.004},
		"muse-spark-1.3-contributor":         {0.1, 0.2, 0.002},
		"muse-wonder-1.0":                    {4.0, 20.0, 0.2},
	} {
		cost := c.Models[alias].Cost
		if cost == nil || cost.Input == nil || cost.Output == nil || cost.CacheRead == nil ||
			[3]float64{*cost.Input, *cost.Output, *cost.CacheRead} != want {
			t.Errorf("%s cost = %+v, want %v", alias, cost, want)
		}
	}
	// The Z.AI coding plan is flat-rate, like ChatGPT's: unpriced.
	for _, alias := range []string{"glm-5.3", "glm-5.3-flash"} {
		if cost := c.Models[alias].Cost; cost != nil {
			t.Errorf("%s is priced (%+v): the coding plan is flat-rate", alias, cost)
		}
	}
	// Anthropic (plan 044): the provider, its defaults, its seeds — the
	// account's thirteen models of 2026-10-11 and the fourteenth, Fable 5.2, of
	// 2026-11-11 — and where a key alone starts.
	if p := c.Providers[AnthropicProvider]; p.Driver != DriverAnthropic || !slices.Equal(p.EnvKeys, []string{"ANTHROPIC_API_KEY"}) {
		t.Fatalf("anthropic = %+v, want the anthropic driver on ANTHROPIC_API_KEY", p)
	}
	if want := (AnthropicDefaults{StartFamily: "opus", DefaultEffort: "medium", List: AnthropicListAll}); c.Anthropic != want {
		t.Fatalf("[anthropic_defaults] = %+v, want %+v", c.Anthropic, want)
	}
	var seeds []string
	for alias, m := range c.Models {
		if m.Provider == AnthropicProvider {
			seeds = append(seeds, m.WireModel)
			if strings.HasSuffix(m.WireModel, "-4-5-20251101") || strings.HasSuffix(m.WireModel, "-4-5-20251001") {
				if m.Thinking != ThinkingNone {
					t.Errorf("%s thinking = %q: the 4.5 models take no adaptive thinking", alias, m.Thinking)
				}
			} else if m.Thinking != ThinkingAdaptive {
				t.Errorf("%s thinking = %q, want adaptive", alias, m.Thinking)
			}
		}
	}
	wantSeeds := []string{"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2", "claude-haiku-4-5-20251001", "claude-haiku-5-5",
		"claude-opus-4-5-20251101", "claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5",
		"claude-opus-5-5", "claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5"}
	if slices.Sort(seeds); !slices.Equal(seeds, wantSeeds) {
		t.Fatalf("Anthropic seeds = %q, want %q", seeds, wantSeeds)
	}
	if efforts := c.Models["anthropic/claude-haiku-4-5-20251001"].Efforts; efforts != nil {
		t.Errorf("Haiku 4.5 efforts = %q, want none: it has no effort control", efforts)
	}
	tbl, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start, err := tbl.StartPick(nil, fakeEnv(map[string]string{"ANTHROPIC_API_KEY": anthropicKey}))
	if err != nil || start != (Start{Alias: "anthropic/claude-opus-5-5", Effort: "medium"}) {
		t.Fatalf("an Anthropic key alone starts on %+v, %v; want anthropic/claude-opus-5-5 at medium", start, err)
	}
	// The headline prices: input, output, cache hit, 5-minute cache write.
	for alias, want := range map[string][4]float64{
		"anthropic/claude-opus-5-5":   {4, 20, 0.2, 5},
		"anthropic/claude-sonnet-5-5": {2, 10, 0.1, 2.5},
		"anthropic/claude-haiku-5-5":  {0.1, 0.5, 0.01, 0.125},
		"anthropic/claude-fable-5-1":  {10, 50, 0.25, 12.5},
		"anthropic/claude-fable-5-2":  {8, 40, 0.2, 10},
	} {
		cost := c.Models[alias].Cost
		if cost == nil || cost.Input == nil || cost.Output == nil || cost.CacheRead == nil || cost.CacheWrite == nil ||
			[4]float64{*cost.Input, *cost.Output, *cost.CacheRead, *cost.CacheWrite} != want {
			t.Errorf("%s cost = %+v, want %v", alias, cost, want)
		}
	}
	// Haiku 5.5's long-context tier (plan 047 D10, LC-1…3, re-checked
	// 2026-10-13): above 100,000 prompt tokens, input, output, cache hit and
	// 5-minute write at 0.5, 2.5, 0.05 and 0.625. Exactly these shipped
	// models have a tier, and no other: Haiku 5.5, the OpenAI key's four
	// seeds and OpenRouter's four GPT routers (OpenAI's 272,000 tier, plan
	// 050), and Muse Ember (Meta's 200,000 tier).
	wantTiered := []string{
		"anthropic/claude-haiku-5-5", "muse-ember-1.0",
		"openai/gpt-6-astra", "openai/gpt-6-luna", "openai/gpt-6.1-sol", "openai/gpt-6.1-terra",
		"openai/gpt-6.2-astra", "openai/gpt-6.2-sol", "openai/gpt-6.3-astra",
		"openrouter/gpt-astra-latest", "openrouter/gpt-luna-latest", "openrouter/gpt-sol-latest", "openrouter/gpt-terra-latest",
	}
	var tiered []string
	for alias, m := range c.Models {
		if cost := m.Cost; cost != nil && (cost.LongContextAbove != nil || cost.LongContext != nil) {
			tiered = append(tiered, alias)
		}
	}
	if slices.Sort(tiered); !slices.Equal(tiered, wantTiered) {
		t.Errorf("models with a long-context tier = %q, want exactly %q", tiered, wantTiered)
	}
	{
		cost := c.Models["anthropic/claude-haiku-5-5"].Cost
		l := cost.LongContext
		if cost.LongContextAbove == nil || *cost.LongContextAbove != 100_000 || l == nil ||
			l.Input == nil || l.Output == nil || l.CacheRead == nil || l.CacheWrite == nil ||
			[4]float64{*l.Input, *l.Output, *l.CacheRead, *l.CacheWrite} != [4]float64{0.5, 2.5, 0.05, 0.625} {
			t.Errorf("Haiku 5.5 tier: above %v; want above 100000 at [0.5 2.5 0.05 0.625]", deref(cost.LongContextAbove))
		}
	}
	if r, ok := tbl.Price(AnthropicProvider, "claude-haiku-5-5"); !ok || r != (Rates{
		Input: 100_000, Output: 500_000, CacheRead: 10_000, CacheWrite: 125_000, LongContextAbove: 100_000,
		LongContext: TierRates{Input: 500_000, Output: 2_500_000, CacheRead: 50_000, CacheWrite: 625_000},
	}) {
		t.Errorf("Haiku 5.5 prices at %+v, %v", r, ok)
	}
	// The OpenAI key (plan 050): its provider, last in the order, on Meta's
	// Responses driver at OpenAI's endpoint; its four seeds with the efforts
	// the API took (minimal nowhere, none on Terra and Luna alone), the
	// measured window, the documented ceiling written out, a 272,000 context
	// default, and OpenAI's prices with the cache write and the tier above
	// 272,000 input tokens (twice the input and cache rates, 1.5 times the
	// output).
	if p := c.Providers["openai"]; p.Driver != DriverOpenAIResponses || p.BaseURL != "https://api.openai.com/v1" ||
		!slices.Equal(p.EnvKeys, []string{"OPENAI_API_KEY"}) {
		t.Fatalf("openai = %+v, want driver %q at https://api.openai.com/v1 on OPENAI_API_KEY", p, DriverOpenAIResponses)
	}
	lowToMax := []string{"low", "medium", "high", "xhigh", "max"}
	noneToMax := append([]string{"none"}, lowToMax...)
	for alias, want := range map[string]struct {
		name       string
		efforts    []string
		effort     string
		base       [4]float64 // input, output, cache_read, cache_write
		long       [4]float64
		deprecated bool // GPT-6.1 Sol and GPT-6 Astra, for GPT-6.2's (2026-11-17)
	}{
		"openai/gpt-6.2-sol":   {"GPT-6.2 Sol (OpenAI)", lowToMax, "medium", [4]float64{2, 10, 0.1, 2.5}, [4]float64{4, 15, 0.2, 5}, false},
		"openai/gpt-6.3-astra": {"GPT-6.3 Astra (OpenAI)", lowToMax, "high", [4]float64{8, 40, 0.4, 10}, [4]float64{16, 60, 0.8, 20}, false},
		"openai/gpt-6.2-astra": {"GPT-6.2 Astra (OpenAI)", lowToMax, "low", [4]float64{8, 40, 0.4, 10}, [4]float64{16, 60, 0.8, 20}, true},
		"openai/gpt-6.1-sol":   {"GPT-6.1 Sol (OpenAI)", lowToMax, "medium", [4]float64{2, 10, 0.1, 2.5}, [4]float64{4, 15, 0.2, 5}, true},
		"openai/gpt-6-astra":   {"GPT-6 Astra (OpenAI)", lowToMax, "low", [4]float64{10, 50, 1, 12.5}, [4]float64{20, 75, 2, 25}, true},
		"openai/gpt-6.1-terra": {"GPT-6.1 Terra (OpenAI)", noneToMax, "medium", [4]float64{1, 5, 0.05, 1.25}, [4]float64{2, 7.5, 0.1, 2.5}, false},
		"openai/gpt-6-luna":    {"GPT-6 Luna (OpenAI)", noneToMax, "medium", [4]float64{0.1, 0.5, 0.01, 0.125}, [4]float64{0.2, 0.75, 0.02, 0.25}, false},
	} {
		m := c.Models[alias]
		if m.Provider != "openai" || "openai/"+m.WireModel != alias || m.Name != want.name || m.ContextWindow != 1048576 ||
			m.DefaultContext != 272000 || m.MaxOutputTokens != 128000 || !slices.Equal(m.Efforts, want.efforts) ||
			m.DefaultEffort != want.effort || !m.Vision || m.Deprecated != want.deprecated {
			t.Errorf("%s = %+v", alias, m)
			continue
		}
		cost := m.Cost
		if cost == nil || deref(cost.LongContextAbove) != 272000 || cost.LongContext == nil {
			t.Errorf("%s cost = %+v: want a tier above 272000", alias, cost)
			continue
		}
		l := cost.LongContext
		if got := [4]float64{deref(cost.Input), deref(cost.Output), deref(cost.CacheRead), deref(cost.CacheWrite)}; got != want.base {
			t.Errorf("%s base rates = %v, want %v", alias, got, want.base)
		}
		if got := [4]float64{deref(l.Input), deref(l.Output), deref(l.CacheRead), deref(l.CacheWrite)}; got != want.long {
			t.Errorf("%s long rates = %v, want %v", alias, got, want.long)
		}
	}
	// An OpenAI key stored alone starts on Sol at medium; one found only in
	// the environment is never chosen (env_key_by_name_only); beside an
	// Anthropic key it moves nothing: openai is last.
	stored, err := Load(writeFiles(t, "version = 1\n\n[providers.openai]\napi_key = \"sk-openai-canary-not-a-secret\"\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	start, err = stored.StartPick(nil, fakeEnv(nil))
	if err != nil || start != (Start{Alias: "openai/gpt-6.2-sol", Effort: "medium"}) {
		t.Fatalf("an OpenAI key stored alone starts on %+v, %v; want openai/gpt-6.2-sol at medium", start, err)
	}
	start, err = tbl.StartPick(nil, fakeEnv(map[string]string{"OPENAI_API_KEY": "sk-openai-canary-not-a-secret"}))
	if h := (*HeldError)(nil); !errors.As(err, &h) || h.EnvVar != "OPENAI_API_KEY" || h.Alias != "openai/gpt-6.2-sol" {
		t.Fatalf("an OpenAI key in the environment alone starts on %+v, %v; want openai/gpt-6.2-sol held", start, err)
	}
	start, err = tbl.StartPick(nil, fakeEnv(map[string]string{"OPENAI_API_KEY": "sk-openai-canary-not-a-secret", "ANTHROPIC_API_KEY": anthropicKey}))
	if err != nil || start.Alias != "anthropic/claude-opus-5-5" {
		t.Fatalf("an OpenAI and an Anthropic key start on %+v, %v; want anthropic/claude-opus-5-5", start, err)
	}
	// Aliases the owner dropped while their wire ids still answer retire the
	// alias only (plan 031 X6): a hand entry pointing at the live id stays the
	// user's own model (§3.3), so these rows name no identity.
	for _, r := range c.Retired {
		switch r.Alias {
		case "fireworks/glm-5p3-fast", "fireworks/kimi-k3-fast",
			"openrouter/gpt-5.6-luna", "openrouter/gpt-5.6-sol", "openrouter/gpt-5.6-terra",
			"openrouter/gpt-6-sol", "openrouter/gemini-3.8-flash", "openrouter/glm-5.3-flash",
			"openrouter/gpt-6-astra", "openrouter/gpt-6-luna", "openrouter/gpt-6.1-sol":
			if len(r.WireModels) != 0 {
				t.Errorf("retired %q names live wire ids %v", r.Alias, r.WireModels)
			}
		}
	}
}

// TestCatalogValidateRefuses: each rule TestShippedCatalog relies on is one
// validate enforces — a catalog breaking it is refused, naming the place. The
// shipped catalog, changed one way at a time, is each case.
func TestCatalogValidateRefuses(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mutate     func(*Catalog)
		table, key string
	}{
		{"a provider without a name", func(c *Catalog) { setEntry(c.Providers, "meta", func(p *Provider) { p.Name = "" }) }, "providers.meta", "name"},
		{"a provider without env_keys", func(c *Catalog) { setEntry(c.Providers, "meta", func(p *Provider) { p.EnvKeys = nil }) }, "providers.meta", "env_keys"},
		{"a provider with a key", func(c *Catalog) { setEntry(c.Providers, "meta", func(p *Provider) { p.APIKey = canary }) }, "providers.meta", "api_key"},
		{"a bad base URL", func(c *Catalog) { setEntry(c.Providers, "meta", func(p *Provider) { p.BaseURL = "nope" }) }, "providers.meta", "base_url"},
		{"a model on no provider", func(c *Catalog) {
			m := c.Models["glm-5.3"]
			m.Provider = "gone"
			c.Models["glm-5.3"] = m
		}, `models."glm-5.3"`, "provider"},
		{"two aliases of one identity", func(c *Catalog) { c.Models["glm-5.3-again"] = c.Models["glm-5.3"] }, `models."glm-5.3-again"`, "wire_model"},
		// Plan 038 §2.1–§2.2: the order, and each provider's start.
		{"no provider_order", func(c *Catalog) { c.ProviderOrder = nil }, "", "provider_order"},
		{"a provider ordered twice", func(c *Catalog) { c.ProviderOrder = append(c.ProviderOrder, "meta") }, "", "provider_order"},
		{"an unknown provider ordered", func(c *Catalog) { c.ProviderOrder = append(c.ProviderOrder, "nope") }, "", "provider_order"},
		{"a provider left out of the order", func(c *Catalog) {
			c.ProviderOrder = slices.DeleteFunc(c.ProviderOrder, func(id string) bool { return id == "meta" })
		}, "", "provider_order"},
		{"a start alias of another provider", func(c *Catalog) { c.Starts["fireworks"] = []string{"glm-5.3"} }, "providers.fireworks", "start"},
		{"a start alias that is not a model", func(c *Catalog) { c.Starts["fireworks"] = []string{"fireworks/nope"} }, "providers.fireworks", "start"},
		{"a start alias twice", func(c *Catalog) {
			c.Starts["fireworks"] = []string{"fireworks/ember-1", "fireworks/ember-1"}
		}, "providers.fireworks", "start"},
		{"an empty start", func(c *Catalog) { c.Starts["fireworks"] = []string{} }, "providers.fireworks", "start"},
		{"a start for the ChatGPT plan", func(c *Catalog) { c.Starts["chatgpt"] = []string{"glm-5.3"} }, "providers.chatgpt", "start"},
		{"a retired alias twice", func(c *Catalog) { c.Retired = append(c.Retired, c.Retired[0]) }, "retired", "alias"},
		{"a retired alias that is a model", func(c *Catalog) {
			c.Retired = append(c.Retired, Retired{Alias: "glm-5.3", Provider: "zai-coding-plan"})
		}, "retired", "alias"},
		{"a retired identity that is shipped", func(c *Catalog) {
			c.Retired = append(c.Retired, Retired{Alias: "old", Provider: "zai-coding-plan", WireModels: []string{"glm-5.3"}})
		}, "retired", "wire_models"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := ShippedCatalog()
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(c)
			wantFileError(t, c.validate(CatalogFile), CatalogFile, tc.table, tc.key)
		})
	}
}

// TestCatalogSchemaRefusesUserKeys: the catalog's own schema has no api_key,
// source, catalog, default_model, [subagents] or [compaction], so a strict
// decode refuses each — a key can never be shipped by mistake, nor a setting
// that belongs to the user (plan 031 §3.1). default_model is the user's pin
// alone since plan 038 §2.3: a catalog that still has one does not load.
func TestCatalogSchemaRefusesUserKeys(t *testing.T) {
	const head = "version = 1\nprovider_order = [\"p\"]\n"
	const prov = "\n[providers.p]\nname = \"P\"\ndriver = \"openrouter\"\nenv_keys = [\"P_KEY\"]\nstart = [\"m\"]\n"
	const model = "\n[models.m]\nprovider = \"p\"\nwire_model = \"w\"\n"
	if _, err := parseCatalog(CatalogFile, []byte(head+prov+model)); err != nil {
		t.Fatalf("control: %v", err)
	}
	for _, tc := range []struct{ name, doc, table, key string }{
		{"api_key", head + prov + "api_key = \"" + canary + "\"\n" + model, "providers.p", "api_key"},
		{"provider source", head + prov + "source = \"gx\"\n" + model, "providers.p", "source"},
		{"model source", head + prov + model + "source = \"gx\"\n", "models.m", "source"},
		{"catalog", "catalog = false\n" + head + prov + model, "", "catalog"},
		{"default_model", head + "default_model = \"m\"\n" + prov + model, "", "default_model"},
		{"subagents", head + prov + model + "\n[subagents]\nmodel = \"m\"\n", "", "subagents"},
		{"compaction", head + prov + model + "\n[compaction]\nauto = false\n", "", "compaction"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseCatalog(CatalogFile, []byte(tc.doc))
			fe := wantFileError(t, err, CatalogFile, tc.table, tc.key)
			if fe.Reason != "unknown key" || strings.Contains(err.Error(), canary) {
				t.Fatalf("err = %v, want an unknown key that does not quote the value", err)
			}
		})
	}
}

// TestShippedCatalogLoadsShareNothing: the embedded catalog is decoded once
// and deep-copied into every load (plan 031 §3.1), so two tables — or two
// ShippedCatalog copies — share no map, slice or pointer, and changing one
// changes neither the other nor the next load.
func TestShippedCatalogLoadsShareNothing(t *testing.T) {
	a, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// b and fresh read one directory: a table that funds the ChatGPT plan
	// keeps the directory its sign-in is in (plan 033 §3.11), so two loads of
	// two directories differ by that alone.
	bDir := t.TempDir()
	b, err := Load(bDir)
	if err != nil {
		t.Fatal(err)
	}
	if shared := sharedRefs(a, b); len(shared) > 0 {
		t.Fatalf("two loads share %d references, e.g. at %s", len(shared), shared[0])
	}
	internal, err := shippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	c1, _ := ShippedCatalog()
	for name, other := range map[string]any{"a load": a, "a ShippedCatalog copy": c1} {
		if shared := sharedRefs(internal, other); len(shared) > 0 {
			t.Fatalf("%s shares %d references with the decoded catalog, e.g. at %s", name, len(shared), shared[0])
		}
	}

	// Changing everything reachable in one load leaves the next untouched.
	m := a.Models["fireworks/kimi-k3"]
	m.Efforts[0] = "changed"
	*m.Cost.Input = 999
	a.Models["fireworks/kimi-k3"] = m
	a.Providers["fireworks"].EnvKeys[0] = "CHANGED"
	a.Models["new"] = Model{}
	fresh, err := Load(bDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fresh, b) {
		t.Fatal("a change to one load reached the next one")
	}
}

// sharedRefs lists the paths at which x and y hold the same map, the same
// slice backing array or the same pointer.
func sharedRefs(x, y any) []string {
	seen := map[uintptr]string{}
	var walk func(v reflect.Value, path string, record bool, out *[]string)
	walk = func(v reflect.Value, path string, record bool, out *[]string) {
		mark := func(p uintptr) {
			if p == 0 {
				return
			}
			if record {
				seen[p] = path
			} else if first, ok := seen[p]; ok {
				*out = append(*out, path+" (also "+first+")")
			}
		}
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				return
			}
			mark(v.Pointer())
			walk(v.Elem(), path, record, out)
		case reflect.Map:
			if v.IsNil() {
				return
			}
			mark(v.Pointer())
			for _, k := range v.MapKeys() {
				walk(v.MapIndex(k), path+"["+k.String()+"]", record, out)
			}
		case reflect.Slice:
			if v.Cap() == 0 {
				return
			}
			mark(v.Pointer())
			for i := range v.Len() {
				walk(v.Index(i), path, record, out)
			}
		case reflect.Struct:
			for i := range v.NumField() {
				walk(v.Field(i), path+"."+v.Type().Field(i).Name, record, out)
			}
		case reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem(), path, record, out)
			}
		}
	}
	var out []string
	walk(reflect.ValueOf(x), "x", true, &out)
	walk(reflect.ValueOf(y), "y", false, &out)
	return out
}

// TestCatalogEnvNames: every variable a shipped provider takes a key from,
// sorted, once each — what the tests unset (plan 031 §3.13).
func TestCatalogEnvNames(t *testing.T) {
	got := CatalogEnvNames()
	c, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, p := range c.Providers {
		for _, n := range p.EnvKeys {
			if !slices.Contains(want, n) {
				want = append(want, n)
			}
		}
	}
	slices.Sort(want)
	if !slices.Equal(got, want) || len(got) == 0 {
		t.Fatalf("CatalogEnvNames = %q, want %q", got, want)
	}
	for _, n := range []string{"FIREWORKS_API_KEY", "META_API_KEY", "OPENROUTER_API_KEY", "ZHIPU_API_KEY"} {
		if !slices.Contains(got, n) {
			t.Errorf("CatalogEnvNames lacks %s", n)
		}
	}
	got[0] = "changed"
	if CatalogEnvNames()[0] == "changed" {
		t.Fatal("CatalogEnvNames returned shared storage")
	}
}

// TestLoadReportsABrokenCatalog: a catalog that does not validate fails the
// merged table's validation, naming the entry, rather than loading a table
// the harness cannot use. TestShippedCatalog keeps this from ever shipping;
// this proves the load would not paper over it.
func TestLoadReportsABrokenCatalog(t *testing.T) {
	c, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	setEntry(c.Providers, "meta", func(p *Provider) { p.Driver = "nope" })
	_, err = LoadWith(t.TempDir(), c)
	var fe *FileError
	if !errors.As(err, &fe) || fe.Table != "providers.meta" || fe.Key != "driver" {
		t.Fatalf("err = %v, want the broken provider named", err)
	}
}

// TestShippedCatalogRefresh pins plan 050 C4's catalog refresh as the owner
// decided it (2026-11-11/12): four models deprecated (out of the pickers,
// still resolvable with their key, naming an active replacement; Gemini 4
// Argon's is Gemini 4 Neon since Gemini Pro Latest's deprecation on
// 2026-11-18), Fireworks' start (Kimi K3.1 Pro then; DeepSeek V4.1 Flash 1017
// since 2026-11-14), each new entry's numbers (Gemini Pro Latest's in
// TestShippedCatalogGeminiNeon since its deprecation), the GPT routers'
// tier and context default, the open-weight routers at their maker's own
// rate, and the backfilled replacements of the retired rows.
func TestShippedCatalogRefresh(t *testing.T) {
	tbl, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	// Deprecated, not retired: the full entry stays, it resolves with its
	// provider's key, names an active replacement, and is never offered.
	env := fakeEnv(map[string]string{"FIREWORKS_API_KEY": "fw-key-not-a-secret-01", "OPENROUTER_API_KEY": "or-key-not-a-secret-01"})
	offered := tbl.Offered(env)
	for old, replacement := range map[string]string{
		"fireworks/kimi-k3":             "fireworks/kimi-k3p1-pro",
		"fireworks/deepseek-v4p1-flash": "fireworks/deepseek-v4p1-flash-1017",
		"openrouter/gemini-4-argon":     "openrouter/gemini-4-neon",
		"openrouter/minimax-m3":         "openrouter/minimax-m3.1-flash",
	} {
		m, ok := tbl.Models[old]
		if !ok || !m.Deprecated || m.ReplacedBy != replacement {
			t.Errorf("%s = %+v (present %v), want deprecated, replaced by %s", old, m, ok, replacement)
		}
		if r, ok := tbl.Models[replacement]; !ok || r.Deprecated {
			t.Errorf("%s replaces %s but is %+v (present %v), want an active model", replacement, old, r, ok)
		}
		if r, err := tbl.Resolve(old, env); err != nil || !r.Deprecated || r.ReplacedBy != replacement {
			t.Errorf("Resolve(%s) = %+v, %v; want it to run, deprecated, replaced by %s", old, r, err, replacement)
		}
		if _, err := tbl.Resolve(old, fakeEnv(nil)); err == nil {
			t.Errorf("Resolve(%s) with no key succeeded", old)
		}
		if offered[old] {
			t.Errorf("%s is deprecated but offered", old)
		}
		if !offered[replacement] {
			t.Errorf("%s is not offered", replacement)
		}
	}
	// With both keys, plan 050 C5's source order also hides OpenRouter's
	// DeepSeek and GLM routers behind Fireworks, which comes first for both
	// makers: they still run by name, and are not offered. OpenRouter's
	// models of no maker stay offered.
	for _, alias := range []string{"openrouter/deepseek-flash-latest", "openrouter/glm-latest", "openrouter/glm-flash-latest"} {
		if _, err := tbl.Resolve(alias, env); err != nil || offered[alias] {
			t.Errorf("%s: resolves %v, offered %v; want it to run and not be offered", alias, err, offered[alias])
		}
	}
	for _, alias := range []string{"fireworks/glm-5p3", "openrouter/gemini-4-hydrogen", "openrouter/mimo-v2.6-pro"} {
		if !offered[alias] {
			t.Errorf("%s is not offered", alias)
		}
	}
	// Fireworks starts on DeepSeek V4.1 Flash 1017 (the owner's choice of
	// 2026-11-14, from the November 2026 start-model eval); Kimi K3.1 Pro,
	// its start before, and Ember-1, the one before that, are ordinary models.
	if got := cat.Starts["fireworks"]; !slices.Equal(got, []string{"fireworks/deepseek-v4p1-flash-1017"}) {
		t.Errorf("Fireworks starts on %q, want fireworks/deepseek-v4p1-flash-1017", got)
	}
	for _, alias := range []string{"fireworks/kimi-k3p1-pro", "fireworks/ember-1"} {
		if m := tbl.Models[alias]; m.Deprecated || !offered[alias] {
			t.Errorf("%s = %+v, offered %v; want an ordinary active model", alias, m, offered[alias])
		}
	}

	rates := func(alias string) [3]float64 {
		cost := tbl.Models[alias].Cost
		if cost == nil {
			return [3]float64{-1}
		}
		return [3]float64{deref(cost.Input), deref(cost.Output), deref(cost.CacheRead)}
	}
	allEfforts := []string{"low", "medium", "high", "xhigh", "max"}
	allSix := []string{"minimal", "low", "medium", "high", "xhigh", "max"}
	// Each new entry, as live-checked on 2026-11-11.
	for alias, want := range map[string]struct {
		wire, name      string
		window, ceiling int
		efforts         []string
		effort          string
		price           [3]float64
	}{
		"fireworks/kimi-k3p1-pro":            {"accounts/fireworks/models/kimi-k3p1-pro", "Kimi K3.1 Pro (Fireworks)", 1048576, 0, allEfforts, "high", [3]float64{2, 10, 0.2}},
		"fireworks/deepseek-v4p1-flash-1017": {"accounts/fireworks/models/deepseek-v4p1-flash-1017", "DeepSeek V4.1 Flash 1017 (Fireworks)", 1048576, 0, allEfforts, "high", [3]float64{0.3, 1.2, 0.006}},
		"openrouter/gpt-terra-latest":        {"~openai/gpt-terra-latest", "GPT Terra Latest (OpenRouter)", 1050000, 0, allEfforts, "medium", [3]float64{1, 5, 0.05}},
		"openrouter/minimax-m3.1-flash":      {"minimax/minimax-m3.1-flash", "MiniMax M3.1 Flash (OpenRouter)", 1048576, 0, allEfforts, "high", [3]float64{0.15, 0.6, 0.015}},
		"muse-ember-1.0":                     {"muse-ember-1.0", "Muse Ember 1.0 (Meta)", 1048576, 131072, allSix, "high", [3]float64{0.1, 0.5, 0.004}},
		"anthropic/claude-fable-5-2":         {"claude-fable-5-2", "Claude Fable 5.2", 1000000, 64000, allEfforts, "medium", [3]float64{8, 40, 0.2}},
	} {
		m, ok := tbl.Models[alias]
		if !ok || m.WireModel != want.wire || m.Name != want.name || m.ContextWindow != want.window || m.MaxOutputTokens != want.ceiling ||
			!slices.Equal(m.Efforts, want.efforts) || m.DefaultEffort != want.effort || !m.Vision || m.Deprecated {
			t.Errorf("%s = %+v (present %v)", alias, m, ok)
		}
		if got := rates(alias); got != want.price {
			t.Errorf("%s prices at %v, want %v", alias, got, want.price)
		}
	}
	if cost := tbl.Models["anthropic/claude-fable-5-2"].Cost; cost == nil || deref(cost.CacheWrite) != 10 || cost.LongContext != nil {
		t.Errorf("Fable 5.2 cost = %+v, want cache_write 10 and no tier", cost)
	}
	if m := tbl.Models["anthropic/claude-fable-5-2"]; m.Family != "fable" || m.Released != "2026-11-09" || m.Thinking != ThinkingAdaptive {
		t.Errorf("Fable 5.2 = %+v, want family fable, released 2026-11-09, adaptive thinking", m)
	}

	// Muse Ember: Meta's 200,000 tier, and a context default at it; not Meta's start.
	ember := tbl.Models["muse-ember-1.0"]
	if ember.DefaultContext != 200000 || ember.Cost.LongContextAbove == nil || *ember.Cost.LongContextAbove != 200000 ||
		ember.Cost.LongContext == nil || [3]float64{deref(ember.Cost.LongContext.Input), deref(ember.Cost.LongContext.Output), deref(ember.Cost.LongContext.CacheRead)} != [3]float64{0.3, 1.5, 0.012} {
		t.Errorf("muse-ember-1.0 = %+v, cost %+v; want default_context 200000 and a tier above 200000 at 0.3 / 1.5 / 0.012", ember, ember.Cost)
	}
	if slices.Contains(cat.Starts["meta"], "muse-ember-1.0") {
		t.Errorf("Meta starts on %q: Ember is not a start", cat.Starts["meta"])
	}

	// The four GPT routers: OpenAI's 272,000 tier and context default, and
	// no cache_write (the openrouter driver reports no cache-write tokens).
	for alias, want := range map[string]struct{ base, long [3]float64 }{
		"openrouter/gpt-sol-latest":   {[3]float64{2, 10, 0.1}, [3]float64{4, 15, 0.2}},
		"openrouter/gpt-astra-latest": {[3]float64{8, 40, 0.4}, [3]float64{16, 60, 0.8}},
		"openrouter/gpt-terra-latest": {[3]float64{1, 5, 0.05}, [3]float64{2, 7.5, 0.1}},
		"openrouter/gpt-luna-latest":  {[3]float64{0.1, 0.5, 0.01}, [3]float64{0.2, 0.75, 0.02}},
	} {
		m := tbl.Models[alias]
		if m.Cost == nil || m.Cost.LongContext == nil {
			t.Errorf("%s has no tier: %+v", alias, m.Cost)
			continue
		}
		l := m.Cost.LongContext
		if m.ContextWindow != 1050000 || m.DefaultContext != 272000 || m.Cost.LongContextAbove == nil || *m.Cost.LongContextAbove != 272000 ||
			rates(alias) != want.base ||
			[3]float64{deref(l.Input), deref(l.Output), deref(l.CacheRead)} != want.long || m.Cost.CacheWrite != nil || l.CacheWrite != nil {
			t.Errorf("%s = %+v, cost %+v, tier %+v; want window 1050000, default_context 272000, base rates %v, a tier above 272000 at %v, no cache_write", alias, m, m.Cost, l, want.base, want.long)
		}
	}
	// The open-weight routers at their maker's own endpoint on OpenRouter.
	for alias, want := range map[string][3]float64{
		"openrouter/deepseek-flash-latest": {0.3, 1.2, 0.006},
		"openrouter/glm-flash-latest":      {0.15, 0.5, 0.03},
		"openrouter/glm-latest":            {1.4, 4.4, 0.26},
	} {
		if got := rates(alias); got != want {
			t.Errorf("%s prices at %v, want its maker's endpoint rate %v", alias, got, want)
		}
	}

	// The retired rows whose successors the catalog named point at today's
	// active successor.
	wantRepl := map[string]string{
		"openrouter/gpt-6-sol":        "openrouter/gpt-sol-latest",
		"openrouter/gpt-6.1-sol":      "openrouter/gpt-sol-latest",
		"openrouter/gpt-6-astra":      "openrouter/gpt-astra-latest",
		"openrouter/gpt-6-luna":       "openrouter/gpt-luna-latest",
		"openrouter/gemini-3.8-flash": "openrouter/gemini-4-hydrogen",
		"openrouter/glm-5.3-flash":    "openrouter/glm-flash-latest",
	}
	for _, r := range cat.Retired {
		if r.ReplacedBy != wantRepl[r.Alias] {
			t.Errorf("retired %s replaced_by = %q, want %q", r.Alias, r.ReplacedBy, wantRepl[r.Alias])
		}
	}
}

// TestShippedCatalogGPT62 pins the 2026-11-17 refresh as the owner decided
// it: the ChatGPT plan's start on 6.2 Sol (its pin, 0.166.0 then, is
// TestShippedCatalogGPT63's now); the OpenAI key's GPT-6.2 seeds, with
// GPT-6.1 Sol and GPT-6 Astra deprecated in their favour and the key's start
// on 6.2 Sol; Gemini Flash Latest deprecated for Gemini 4 Hydrogen, now
// OpenRouter's start; and Qwen4 Max on OpenRouter.
func TestShippedCatalogGPT62(t *testing.T) {
	tbl, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cat.ChatGPT.Start, []string{"gpt-6.2-sol", "gpt-6.1-sol", "gpt-5.6-sol"}) {
		t.Errorf("[chatgpt_defaults] = %+v, want start gpt-6.2-sol, gpt-6.1-sol, gpt-5.6-sol", cat.ChatGPT)
	}
	for provider, want := range map[string]string{"openai": "openai/gpt-6.2-sol", "openrouter": "openrouter/gemini-4-hydrogen"} {
		if got := cat.Starts[provider]; !slices.Equal(got, []string{want}) {
			t.Errorf("%s starts on %q, want %s", provider, got, want)
		}
	}
	env := fakeEnv(map[string]string{"OPENROUTER_API_KEY": "or-key-not-a-secret-01"})
	offered := tbl.Offered(env)
	for old, replacement := range map[string]string{
		"openai/gpt-6.1-sol":             "openai/gpt-6.2-sol",
		"openai/gpt-6-astra":             "openai/gpt-6.3-astra",
		"openrouter/gemini-flash-latest": "openrouter/gemini-4-hydrogen",
	} {
		m, ok := tbl.Models[old]
		if !ok || !m.Deprecated || m.ReplacedBy != replacement {
			t.Errorf("%s = %+v (present %v), want deprecated, replaced by %s", old, m, ok, replacement)
		}
		if r, ok := tbl.Models[replacement]; !ok || r.Deprecated {
			t.Errorf("%s replaces %s but is %+v (present %v), want an active model", replacement, old, r, ok)
		}
		if offered[old] {
			t.Errorf("%s is deprecated but offered", old)
		}
	}
	for _, alias := range []string{"openrouter/gemini-4-hydrogen", "openrouter/qwen4-max"} {
		if !offered[alias] {
			t.Errorf("%s is not offered", alias)
		}
	}
	type rates struct{ input, output, cacheRead, cacheWrite float64 }
	baseOf := func(c *Cost) rates {
		return rates{deref(c.Input), deref(c.Output), deref(c.CacheRead), deref(c.CacheWrite)}
	}
	allEfforts := []string{"low", "medium", "high", "xhigh", "max"}
	for alias, want := range map[string]struct {
		wire, name      string
		window, ceiling int
		defaultContext  int
		efforts         []string
		effort          string
		base, long      rates
	}{
		"openai/gpt-6.2-sol":           {"gpt-6.2-sol", "GPT-6.2 Sol (OpenAI)", 1048576, 128000, 272000, allEfforts, "medium", rates{2, 10, 0.1, 2.5}, rates{4, 15, 0.2, 5}},
		"openrouter/gemini-4-hydrogen": {"google/gemini-4-hydrogen", "Gemini 4 Hydrogen (OpenRouter)", 1048576, 65536, 0, []string{"low", "medium", "high", "xhigh"}, "medium", rates{1.5, 7.5, 0.075, 0}, rates{}},
		"openrouter/qwen4-max":         {"qwen/qwen4-max", "Qwen4 Max (OpenRouter)", 1000000, 131072, 0, []string{"low", "high", "xhigh"}, "high", rates{1.425, 4.275, 0.07125, 0}, rates{}},
	} {
		m, ok := tbl.Models[alias]
		if !ok || m.WireModel != want.wire || m.Name != want.name || m.ContextWindow != want.window || m.MaxOutputTokens != want.ceiling ||
			m.DefaultContext != want.defaultContext || !slices.Equal(m.Efforts, want.efforts) || m.DefaultEffort != want.effort || !m.Vision || m.Deprecated {
			t.Errorf("%s = %+v (present %v)", alias, m, ok)
			continue
		}
		if m.Cost == nil || baseOf(m.Cost) != want.base {
			t.Errorf("%s cost = %+v, want %+v", alias, m.Cost, want.base)
			continue
		}
		if want.long == (rates{}) {
			if m.Cost.LongContext != nil || m.Cost.LongContextAbove != nil {
				t.Errorf("%s has a long-context tier %+v, want none", alias, m.Cost.LongContext)
			}
			continue
		}
		l := m.Cost.LongContext
		if m.Cost.LongContextAbove == nil || *m.Cost.LongContextAbove != 272000 || l == nil ||
			(rates{deref(l.Input), deref(l.Output), deref(l.CacheRead), deref(l.CacheWrite)}) != want.long {
			t.Errorf("%s tier = %+v above %v, want %+v above 272000", alias, l, m.Cost.LongContextAbove, want.long)
		}
	}
}

// TestShippedCatalogGeminiNeon pins the 2026-11-18 change as the owner decided
// it: Gemini 4 Neon on OpenRouter, on its numbered id, and Gemini Pro Latest
// (Gemini 4 Carbon) deprecated in its favour, the owner's Gemini lineup being
// Neon and Hydrogen. Hydrogen stays OpenRouter's start.
func TestShippedCatalogGeminiNeon(t *testing.T) {
	tbl, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if got := cat.Starts["openrouter"]; !slices.Equal(got, []string{"openrouter/gemini-4-hydrogen"}) {
		t.Errorf("openrouter starts on %q, want openrouter/gemini-4-hydrogen", got)
	}
	const neon, pro = "openrouter/gemini-4-neon", "openrouter/gemini-pro-latest"
	env := fakeEnv(map[string]string{"OPENROUTER_API_KEY": "or-key-not-a-secret-01"})
	offered := tbl.Offered(env)
	m, ok := tbl.Models[neon]
	if !ok || m.WireModel != "google/gemini-4-neon" || m.Name != "Gemini 4 Neon (OpenRouter)" || m.ContextWindow != 1048576 ||
		m.MaxOutputTokens != 65536 || m.DefaultContext != 0 || !slices.Equal(m.Efforts, []string{"low", "medium", "high", "xhigh"}) ||
		m.DefaultEffort != "medium" || !m.Vision || m.Deprecated {
		t.Errorf("%s = %+v (present %v)", neon, m, ok)
	}
	if m.Cost == nil || [3]float64{deref(m.Cost.Input), deref(m.Cost.Output), deref(m.Cost.CacheRead)} != [3]float64{3, 15, 0.15} ||
		m.Cost.CacheWrite != nil || m.Cost.LongContext != nil || m.Cost.LongContextAbove != nil {
		t.Errorf("%s cost = %+v, want 3 / 15 / 0.15 and no tier", neon, m.Cost)
	}
	if !offered[neon] {
		t.Errorf("%s is not offered", neon)
	}
	// Deprecated, not retired: the entry stays whole, at its numbers, runs
	// with its key, and is never offered.
	p, ok := tbl.Models[pro]
	if !ok || !p.Deprecated || p.ReplacedBy != neon || p.WireModel != "~google/gemini-pro-latest" || p.Name != "Gemini Pro Latest (OpenRouter)" ||
		p.ContextWindow != 1048576 || p.MaxOutputTokens != 65536 ||
		!slices.Equal(p.Efforts, []string{"low", "medium", "high"}) || p.DefaultEffort != "medium" || !p.Vision {
		t.Errorf("%s = %+v (present %v), want deprecated, replaced by %s, its entry whole", pro, p, ok, neon)
	}
	if r, err := tbl.Resolve(pro, env); err != nil || !r.Deprecated || r.ReplacedBy != neon {
		t.Errorf("Resolve(%s) = %+v, %v; want it to run, deprecated, replaced by %s", pro, r, err, neon)
	}
	if offered[pro] {
		t.Errorf("%s is deprecated but offered", pro)
	}
}

// TestShippedCatalogGPT63 pins the 2026-12-12 refresh as the owner decided
// it: the ChatGPT plan's pin at 0.177.1, the least client_version the server
// lists GPT-6.3 Astra for (its entry claims 0.177.0, which gets the old
// list), with the plan's GPT-6.3 Astra starting at high; the OpenAI key's
// GPT-6.3 Astra seed, at GPT-6.2 Astra's window and prices and starting at
// high; and GPT-6.2 Astra deprecated in its favour, still runnable by name.
func TestShippedCatalogGPT63(t *testing.T) {
	tbl, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := ShippedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if cat.ChatGPT.ModelsClientVersion != "0.177.1" {
		t.Errorf("[chatgpt_defaults] models_client_version = %q, want 0.177.1", cat.ChatGPT.ModelsClientVersion)
	}
	if d := cat.ChatGPT.Models["gpt-6.3-astra"]; d.DefaultEffort != "high" {
		t.Errorf("[chatgpt_defaults.models.\"gpt-6.3-astra\"] = %+v, want default_effort high", d)
	}
	if got := cat.Starts["openai"]; !slices.Equal(got, []string{"openai/gpt-6.2-sol"}) {
		t.Errorf("openai starts on %q, want openai/gpt-6.2-sol (Sol stays on 6.2)", got)
	}
	m, ok := tbl.Models["openai/gpt-6.3-astra"]
	if !ok || m.Provider != "openai" || m.WireModel != "gpt-6.3-astra" || m.Name != "GPT-6.3 Astra (OpenAI)" ||
		m.ContextWindow != 1048576 || m.DefaultContext != 272000 || m.MaxOutputTokens != 128000 ||
		!slices.Equal(m.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) || m.DefaultEffort != "high" || !m.Vision || m.Deprecated {
		t.Fatalf("openai/gpt-6.3-astra = %+v (present %v)", m, ok)
	}
	c := m.Cost
	if c == nil || deref(c.Input) != 8 || deref(c.Output) != 40 || deref(c.CacheRead) != 0.4 || deref(c.CacheWrite) != 10 ||
		c.LongContextAbove == nil || *c.LongContextAbove != 272000 || c.LongContext == nil ||
		deref(c.LongContext.Input) != 16 || deref(c.LongContext.Output) != 60 || deref(c.LongContext.CacheRead) != 0.8 || deref(c.LongContext.CacheWrite) != 20 {
		t.Errorf("openai/gpt-6.3-astra cost = %+v", c)
	}
	// Funded by an OpenAI key, so "not offered" is the deprecation's doing,
	// not a missing key: 6.3 is offered, and each deprecated alias still runs
	// by name, naming 6.3 as its replacement.
	env := fakeEnv(map[string]string{"OPENAI_API_KEY": "sk-openai-canary-not-a-secret"})
	offered := tbl.Offered(env)
	if !offered["openai/gpt-6.3-astra"] {
		t.Errorf("openai/gpt-6.3-astra is not offered on an OpenAI key")
	}
	for _, old := range []string{"openai/gpt-6.2-astra", "openai/gpt-6-astra"} {
		d, ok := tbl.Models[old]
		if !ok || !d.Deprecated || d.ReplacedBy != "openai/gpt-6.3-astra" {
			t.Errorf("%s = %+v (present %v), want deprecated, replaced by openai/gpt-6.3-astra", old, d, ok)
		}
		if offered[old] {
			t.Errorf("%s is deprecated but offered", old)
		}
		if r, err := tbl.Resolve(old, env); err != nil || !r.Deprecated || r.ReplacedBy != "openai/gpt-6.3-astra" {
			t.Errorf("%s resolves %+v, %v; want it to run by name, replaced by openai/gpt-6.3-astra", old, r, err)
		}
	}
}
