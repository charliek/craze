package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charliek/craze/internal/acp"
)

func TestGrokEmptyModesInjected(t *testing.T) {
	snap := snapshotFromNewProvider(&acp.NewSessionResult{
		Models: json.RawMessage(`{"currentModelId":"grok-4.6","availableModels":[{"modelId":"grok-4.6","name":"Grok 4.6"}]}`),
	}, GrokProvider(), nil)
	if len(snap.Modes) != 3 || snap.Modes[0].ID != "default" || snap.Modes[1].ID != "plan" || snap.Modes[2].ID != "ask" {
		t.Fatalf("modes %+v", snap.Modes)
	}
	if snap.CurrentMode != "default" {
		t.Fatalf("current %q", snap.CurrentMode)
	}
	if id, ok := ResolveMode("agent", modeIDs(snap.Modes)); !ok || id != "default" {
		t.Fatalf("agent alias %q %v", id, ok)
	}
	cursor := snapshotFromNew(&acp.NewSessionResult{})
	if len(cursor.Modes) != 0 {
		t.Fatalf("cursor must not inject modes: %+v", cursor.Modes)
	}
}

func TestInitializeModelStateFallback(t *testing.T) {
	init := &acp.InitializeResult{Meta: json.RawMessage(`{"modelState":{"currentModelId":"grok-4.6","availableModels":[{"modelId":"grok-4.6","name":"Grok 4.6"}]}}`)}
	snap := snapshotFromNewProvider(&acp.NewSessionResult{}, GrokProvider(), init)
	if snap.CurrentModel != "grok-4.6" || len(snap.Models) != 1 || snap.Models[0].ID != "grok-4.6" {
		t.Fatalf("fallback %+v / %q", snap.Models, snap.CurrentModel)
	}
}

// TestTheInitialModelCanComeFromTheModelConfigOption is r25 finding 3 at the
// first snapshot a session ever has. An agent that keeps its model in a config
// option and names no current model in its models block would otherwise start
// on no model at all while advertising exactly which one it is on.
//
// The precedence is the one craze has always had: the models block wins
// whenever it names a model, even when the option disagrees with it. Two
// sources that disagree are a fact about the agent, not something to be
// resolved by whichever is read last.
func TestTheInitialModelCanComeFromTheModelConfigOption(t *testing.T) {
	modelOption := json.RawMessage(`[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"composer","options":[{"value":"default","name":"Default"},{"value":"composer","name":"Composer"}]}]`)
	t.Run("no models block", func(t *testing.T) {
		snap := snapshotFromNew(&acp.NewSessionResult{ConfigOptions: modelOption})
		if snap.CurrentModel != "composer" {
			t.Fatalf("the session started on %q, want the model option's value", snap.CurrentModel)
		}
	})
	t.Run("the models block wins when it names one", func(t *testing.T) {
		snap := snapshotFromNew(&acp.NewSessionResult{
			Models:        json.RawMessage(`{"currentModelId":"default","availableModels":[{"modelId":"default","name":"Default"}]}`),
			ConfigOptions: modelOption,
		})
		if snap.CurrentModel != "default" {
			t.Fatalf("the session started on %q, want the models block's value", snap.CurrentModel)
		}
	})
	t.Run("an empty option says nothing", func(t *testing.T) {
		snap := snapshotFromNew(&acp.NewSessionResult{
			ConfigOptions: json.RawMessage(`[{"id":"model","name":"Model","category":"model","type":"select","currentValue":""}]`),
		})
		if snap.CurrentModel != "" {
			t.Fatalf("the session started on %q", snap.CurrentModel)
		}
	})
	t.Run("an ordinary option is not a model", func(t *testing.T) {
		snap := snapshotFromNew(&acp.NewSessionResult{
			ConfigOptions: json.RawMessage(`[{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"high"}]`),
		})
		if snap.CurrentModel != "" {
			t.Fatalf("an effort option was read as the model: %q", snap.CurrentModel)
		}
	})
}

func TestParseModelsAndModes(t *testing.T) {
	modelsRaw := json.RawMessage(`{"currentModelId":"default","availableModels":[{"modelId":"default","name":"Default"},{"modelId":"composer","name":"Composer"}]}`)
	cur, models := parseModels(modelsRaw)
	if cur != "default" || len(models) != 2 || models[1].ID != "composer" {
		t.Fatalf("%q %+v", cur, models)
	}
	modesRaw := json.RawMessage(`{"currentModeId":"agent","availableModes":[{"id":"agent","name":"Agent"},{"id":"plan","name":"Plan"}]}`)
	curMode, modes := parseModes(modesRaw)
	if curMode != "agent" || len(modes) != 2 {
		t.Fatalf("%q %+v", curMode, modes)
	}
	id, err := MatchModel(Snapshot{Models: models}, "Composer")
	if err != nil || id != "composer" {
		t.Fatalf("match %q %v", id, err)
	}
	next := NextModeID(Snapshot{CurrentMode: "agent", Modes: modes})
	if next != "plan" {
		t.Fatalf("next %q", next)
	}
	next = NextModeID(Snapshot{CurrentMode: "plan", Modes: modes})
	if next != "agent" {
		t.Fatalf("wrap %q", next)
	}
	if got := NextModeID(Snapshot{CurrentMode: "missing", Modes: modes}); got != "agent" {
		t.Fatalf("unknown current should yield first mode, got %q", got)
	}
	if _, err := MatchModel(Snapshot{Models: models}, "nope"); err == nil {
		t.Fatal("expected unknown model")
	}
	if _, err := MatchModel(Snapshot{Models: []ModelInfo{
		{ID: "a", Name: "Twin"},
		{ID: "b", Name: "Twin"},
	}}, "Twin"); err == nil {
		t.Fatal("expected ambiguous model")
	}
}

func TestParseConfigOptions(t *testing.T) {
	raw := json.RawMessage(`[
		{
			"id":"effort",
			"name":"Effort",
			"category":"thought_level",
			"type":"select",
			"currentValue":"medium",
			"options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"}]
		},
		{
			"id":"grouped",
			"name":"Grouped",
			"type":"select",
			"currentValue":"a",
			"options":[{"group":"g1","name":"Group 1","options":[{"value":"a","name":"A"},{"value":"b","name":"B"}]}]
		},
		{
			"id":"thinking",
			"name":"Thinking",
			"type":"boolean",
			"currentValue":true
		}
	]`)
	opts := parseConfigOptions(raw)
	if len(opts) != 3 {
		t.Fatalf("len %d", len(opts))
	}
	if opts[0].ID != "effort" || opts[0].Current != "medium" || opts[0].Category != "thought_level" {
		t.Fatalf("%+v", opts[0])
	}
	if len(opts[0].SelectValues) != 2 || opts[0].SelectValues[1].Value != "medium" {
		t.Fatalf("select %+v", opts[0].SelectValues)
	}
	if len(opts[1].SelectValues) != 2 || opts[1].SelectValues[0].Value != "a" || opts[1].SelectValues[0].Name != "A" {
		t.Fatalf("grouped should skip headers: %+v", opts[1].SelectValues)
	}
	// A boolean arrives as a two-value select of no stated type, so the
	// dialog's toggle rows do not need a second shape, and nothing reads it
	// as one the agent typed "select".
	if opts[2].Type != "" || opts[2].Current != "true" || !usableSelect(opts[2]) {
		t.Fatalf("boolean %+v", opts[2])
	}
	off, on, ok := FastOnOff(&opts[2])
	if !ok || off != "false" || on != "true" {
		t.Fatalf("boolean off/on = %q/%q (%v)", off, on, ok)
	}
}

// TestParseSelectValuesStringifiesScalars is hardening, not a fix: every live
// capture advertises fast as strings. A shape change to bare JSON scalars must
// not silently drop the option's values.
func TestParseSelectValuesStringifiesScalars(t *testing.T) {
	got := parseSelectValues(json.RawMessage(
		`[{"value":false,"name":"Off"},{"value":true,"name":"Fast"},{"value":3,"name":"Three"}]`))
	if len(got) != 3 {
		t.Fatalf("len %d: %+v", len(got), got)
	}
	for i, want := range []string{"false", "true", "3"} {
		if got[i].Value != want {
			t.Fatalf("value %d = %q, want %q", i, got[i].Value, want)
		}
	}
}

// TestFastOptionLiveShape is the fast toggle exactly as cursor advertises it,
// U+200B padding and all.
func TestFastOptionLiveShape(t *testing.T) {
	raw := json.RawMessage(`[{"id":"fast","name":"Fast","description":"Significantly faster",
		"category":"model_config","type":"select","currentValue":"true",
		"options":[{"value":"false","name":"Off"},{"value":"true","name":"Fast\u200b\u200b"}]}]`)
	snap := Snapshot{Config: parseConfigOptions(raw)}
	opt := FastOption(snap)
	if opt == nil {
		t.Fatal("the live fast option should be found")
	}
	if opt.SelectValues[1].Name != "Fast" {
		t.Fatalf("the zero-width padding survived: %q", opt.SelectValues[1].Name)
	}
	off, on, ok := FastOnOff(opt)
	if !ok || off != "false" || on != "true" {
		t.Fatalf("off/on = %q/%q (%v)", off, on, ok)
	}
	if !FastOn(snap) {
		t.Fatal("currentValue true means fast is on")
	}
}

// TestFastOnOffReadsNamesNotOrder: the off value is the one the agent names
// "off" or spells "false", and whatever else it advertises is on. Reading the
// list positionally inverted a renamed pair — "on" then sent the off value —
// and refused a list with only the on value in it.
func TestFastOnOffReadsNamesNotOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		current  string
		values   []SelectValue
		off, on  string
		ok, fast bool
	}{
		{
			// The live shape, which must keep mapping exactly as it did.
			"cursor", "true",
			[]SelectValue{{Value: "false", Name: "Off"}, {Value: "true", Name: "Fast"}},
			"false", "true", true, true,
		},
		{
			"renamed, on listed first", "true",
			[]SelectValue{{Value: "true", Name: "Turbo"}, {Value: "false", Name: "Disabled"}},
			"false", "true", true, true,
		},
		{
			"only the on value advertised", "true",
			[]SelectValue{{Value: "true", Name: "Fast"}},
			"", "true", true, true,
		},
		{
			"only the off value advertised", "false",
			[]SelectValue{{Value: "false", Name: "Off"}},
			"false", "", false, false,
		},
		{
			"named off, spelled otherwise", "yes",
			[]SelectValue{{Value: "no", Name: "Off"}, {Value: "yes", Name: "On"}},
			"no", "yes", true, true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := ConfigOption{
				ID: "fast", Name: "Fast", Category: "model_config", Type: "select",
				Current: tc.current, SelectValues: tc.values,
			}
			off, on, ok := FastOnOff(&opt)
			if off != tc.off || on != tc.on || ok != tc.ok {
				t.Fatalf("off/on = %q/%q (%v), want %q/%q (%v)", off, on, ok, tc.off, tc.on, tc.ok)
			}
			if got := FastOn(Snapshot{Config: []ConfigOption{opt}}); got != tc.fast {
				t.Fatalf("FastOn = %v, want %v", got, tc.fast)
			}
		})
	}
}

func modelIDs(ms []ModelInfo) string {
	ids := make([]string, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	return strings.Join(ids, ",")
}

func TestOrderModels(t *testing.T) {
	snap := Snapshot{
		CurrentModel: "fast",
		Models: []ModelInfo{
			{ID: "other", Name: "Zed"},
			{ID: "grok", Name: "Grok"},
			{ID: "fast", Name: "Fast"},
		},
	}
	got := OrderModels(snap)
	if modelIDs(got) != "fast,grok,other" {
		t.Fatalf("current then grok then rest: %s", modelIDs(got))
	}
	if snap.Models[0].ID != "other" {
		t.Fatalf("OrderModels mutated input: %+v", snap.Models)
	}

	alphaFirst := Snapshot{
		CurrentModel: "fast",
		Models: []ModelInfo{
			{ID: "aaa", Name: "Aaa"},
			{ID: "grok", Name: "Grok"},
			{ID: "fast", Name: "Fast"},
		},
	}
	if modelIDs(OrderModels(alphaFirst)) != "fast,grok,aaa" {
		t.Fatalf("grok before unrelated: %s", modelIDs(OrderModels(alphaFirst)))
	}

	tied := Snapshot{
		Models: []ModelInfo{
			{ID: "b", Name: "Same"},
			{ID: "a", Name: "Same"},
		},
	}
	if modelIDs(OrderModels(tied)) != "a,b" {
		t.Fatalf("id tie-break: %s", modelIDs(OrderModels(tied)))
	}

	fromCfg := Snapshot{
		CurrentModel: "fast",
		Config: []ConfigOption{{
			ID:       "model",
			Name:     "Model",
			Category: "model",
			Type:     "select",
			SelectValues: []SelectValue{
				{Value: "other", Name: "Zed"},
				{Value: "grok", Name: "Grok"},
				{Value: "fast", Name: "Fast"},
			},
		}},
	}
	if modelIDs(OrderModels(fromCfg)) != "fast,grok,other" {
		t.Fatalf("config fallback: %s", modelIDs(OrderModels(fromCfg)))
	}
}

// TestOrderModelsKeepsGroksOwnOrder (plan 060 § B4): a grok session's list is
// the current model, then any remembered ones by rank, then the rest in the
// agent's own order — no grok bucket, no sort by name. Every other provider,
// and the zero ProviderInfo, keeps the bucket sort: the same list on claude,
// antigravity, codex, native, cursor and none is ordered exactly as before.
func TestOrderModelsKeepsGroksOwnOrder(t *testing.T) {
	models := []ModelInfo{
		{ID: "default", Name: "Auto"},
		{ID: "composer-2.5", Name: "Composer 2.5"},
		{ID: "grok-4.7", Name: "Grok 4.7"},
		{ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol"},
		{ID: "muse-spark-1.3", Name: "Muse Spark 1.3"},
		{ID: "kimi-k3", Name: "Kimi K3"},
		{ID: "claude-opus-5-5", Name: "Claude Opus 5.5"},
	}
	snap := Snapshot{Provider: GrokProvider().Info(), CurrentModel: "kimi-k3", Models: models}
	if got := modelIDs(OrderModels(snap)); got != "kimi-k3,default,composer-2.5,grok-4.7,gpt-6.2-sol,muse-spark-1.3,claude-opus-5-5" {
		t.Fatalf("grok: the current model, then the agent's order: %s", got)
	}
	noCurrent := Snapshot{Provider: GrokProvider().Info(), Models: models}
	if got := modelIDs(OrderModels(noCurrent)); got != "default,composer-2.5,grok-4.7,gpt-6.2-sol,muse-spark-1.3,kimi-k3,claude-opus-5-5" {
		t.Fatalf("grok with no current model: the agent's order: %s", got)
	}
	ranked := slices.Clone(models)
	ranked[5].Recent, ranked[1].Recent = 2, 1
	recent := Snapshot{Provider: GrokProvider().Info(), CurrentModel: "default", Models: ranked}
	if got := modelIDs(OrderModels(recent)); got != "default,composer-2.5,kimi-k3,grok-4.7,gpt-6.2-sol,muse-spark-1.3,claude-opus-5-5" {
		t.Fatalf("grok: the remembered still come first: %s", got)
	}
	if models[0].ID != "default" || models[5].ID != "kimi-k3" {
		t.Fatalf("OrderModels mutated its input: %+v", models)
	}
	const sorted = "kimi-k3,grok-4.7,default,claude-opus-5-5,composer-2.5,gpt-6.2-sol,muse-spark-1.3"
	for _, info := range []ProviderInfo{{}, ClaudeProvider().Info(), AntigravityProvider().Info(), CodexProvider().Info(), CursorProvider().Info(), NativeProvider().Info()} {
		other := Snapshot{Provider: info, CurrentModel: "kimi-k3", Models: models}
		if got := modelIDs(OrderModels(other)); got != sorted {
			t.Fatalf("provider %q: %s, want today's bucket sort %s", info.Name, got, sorted)
		}
	}
}

// TestOrderModelsPutsTheRememberedAfterTheCurrent (plan 031 §3.6): a native
// session's remembered models come right after the current one, by rank —
// whatever their names, and ahead of the grok bucket — and the current model
// stays first even when it is remembered too. The rest keep today's order.
// ACP models carry no rank, which is TestOrderModels above, unchanged.
func TestOrderModelsPutsTheRememberedAfterTheCurrent(t *testing.T) {
	snap := Snapshot{
		CurrentModel: "cur",
		Models: []ModelInfo{
			{ID: "zed", Name: "Zed"},
			{ID: "old", Name: "Aaa", Recent: 3},
			{ID: "grok", Name: "Grok"},
			{ID: "cur", Name: "Current", Recent: 2},
			{ID: "new", Name: "Zzz", Recent: 1},
			{ID: "abc", Name: "Abc"},
		},
	}
	if got := modelIDs(OrderModels(snap)); got != "cur,new,old,grok,abc,zed" {
		t.Fatalf("current, then remembered by rank, then grok, then the rest: %s", got)
	}
	// A tie in rank, which no session sends, falls back to name then id, so
	// the order never depends on the input's.
	tied := Snapshot{Models: []ModelInfo{{ID: "b", Name: "Same", Recent: 1}, {ID: "a", Name: "Same", Recent: 1}}}
	if got := modelIDs(OrderModels(tied)); got != "a,b" {
		t.Fatalf("rank tie-break: %s", got)
	}
}

// TestOrderModelsKeepsThePlansOrder (plan 033 C14r2, V5): the ChatGPT plan's
// models stay one block in the order the session listed them — the account's
// priority order, which modeltable.Choices gives them — placed where Choices
// placed the block among the rest (after Aaa, before Zed: by the provider's
// name, "ChatGPT plan"), while the current model still comes first, a
// remembered plan model with the remembered, and every other model as before.
// The control is the same models with the plan's prefix taken off, which the
// rest's rule sorts by name, as the V5 dialog showed them.
func TestOrderModelsKeepsThePlansOrder(t *testing.T) {
	plan := func(slug, name string) ModelInfo {
		return ModelInfo{ID: "chatgpt/" + slug, Name: name + " (ChatGPT plan)"}
	}
	snap := Snapshot{
		CurrentModel: "chatgpt/gpt-5.6-luna",
		Models: []ModelInfo{
			{ID: "test/new", Name: "Newest", Recent: 1},
			{ID: "test/aaa", Name: "Aaa"},
			plan("gpt-6-astra", "GPT-6-Astra"),
			plan("gpt-5.6-sol", "GPT-5.6-Sol"),
			plan("gpt-5.6-terra", "GPT-5.6-Terra"),
			plan("gpt-5.6-luna", "GPT-5.6-Luna"),
			plan("gpt-5.5", "GPT-5.5"),
			{ID: "xai/grok", Name: "Grok"},
			{ID: "test/zed", Name: "Zed"},
		},
	}
	want := "chatgpt/gpt-5.6-luna,test/new,xai/grok,test/aaa,chatgpt/gpt-6-astra,chatgpt/gpt-5.6-sol,chatgpt/gpt-5.6-terra,chatgpt/gpt-5.5,test/zed"
	if got := modelIDs(OrderModels(snap)); got != want {
		t.Fatalf("OrderModels =\n %s\nwant\n %s", got, want)
	}

	// The block first among the rest, as when nothing sorts before its
	// provider's name, and a remembered plan model taken out of it.
	first := Snapshot{Models: []ModelInfo{
		{ID: "chatgpt/gpt-5.6-sol", Name: "GPT-5.6-Sol (ChatGPT plan)", Recent: 1},
		plan("gpt-6-astra", "GPT-6-Astra"), plan("gpt-5.5", "GPT-5.5"), {ID: "test/zed", Name: "Zed"},
	}}
	if got := modelIDs(OrderModels(first)); got != "chatgpt/gpt-5.6-sol,chatgpt/gpt-6-astra,chatgpt/gpt-5.5,test/zed" {
		t.Fatalf("a block that leads the rest = %s", got)
	}

	control := snap
	control.CurrentModel = "gpt-5.6-luna"
	control.Models = make([]ModelInfo, len(snap.Models))
	for i, m := range snap.Models {
		m.ID = strings.TrimPrefix(m.ID, "chatgpt/")
		control.Models[i] = m
	}
	if got := modelIDs(OrderModels(control)); got != "gpt-5.6-luna,test/new,xai/grok,test/aaa,gpt-5.5,gpt-5.6-sol,gpt-5.6-terra,gpt-6-astra,test/zed" {
		t.Fatalf("control: without the plan's prefix the rest sort by name: %s", got)
	}
}

// TestOrderModelsKeepsAnthropicsOrder (plan 044 §3.5, P28): Anthropic's
// models stay one block in the order the session listed them — newest first,
// which modeltable.Choices gives them — placed where Choices placed it among
// the rest (after Abc, by the provider's name), beside the ChatGPT plan's
// block, each where it was listed. The control is the same models with the
// prefix taken off, which the rest's rule sorts by name.
func TestOrderModelsKeepsAnthropicsOrder(t *testing.T) {
	claude := func(id, name string) ModelInfo { return ModelInfo{ID: "anthropic/" + id, Name: name} }
	snap := Snapshot{
		CurrentModel: "test/aaa",
		Models: []ModelInfo{
			{ID: "test/aaa", Name: "Aaa"},
			{ID: "test/abc", Name: "Abc"},
			claude("claude-haiku-5-5", "Claude Haiku 5.5"),
			claude("claude-sonnet-5-5", "Claude Sonnet 5.5"),
			claude("claude-opus-5-5", "Claude Opus 5.5"),
			claude("claude-fable-5-1", "Claude Fable 5.1"),
			{ID: "chatgpt/gpt-6-astra", Name: "GPT-6-Astra (ChatGPT plan)"},
			{ID: "chatgpt/gpt-5.5", Name: "GPT-5.5 (ChatGPT plan)"},
			{ID: "test/zed", Name: "Zed"},
		},
	}
	want := "test/aaa,test/abc,anthropic/claude-haiku-5-5,anthropic/claude-sonnet-5-5,anthropic/claude-opus-5-5," +
		"anthropic/claude-fable-5-1,chatgpt/gpt-6-astra,chatgpt/gpt-5.5,test/zed"
	if got := modelIDs(OrderModels(snap)); got != want {
		t.Fatalf("OrderModels =\n %s\nwant\n %s", got, want)
	}
	// Two blocks with nothing between them keep the order they were listed in.
	adjacent := Snapshot{Models: []ModelInfo{claude("b", "Bbb"), claude("a", "Aaa"), {ID: "chatgpt/x", Name: "X"}, {ID: "test/zed", Name: "Zed"}}}
	if got := modelIDs(OrderModels(adjacent)); got != "anthropic/b,anthropic/a,chatgpt/x,test/zed" {
		t.Fatalf("adjacent blocks = %s", got)
	}

	control := snap
	control.Models = make([]ModelInfo, len(snap.Models))
	for i, m := range snap.Models {
		m.ID = strings.TrimPrefix(m.ID, "anthropic/")
		control.Models[i] = m
	}
	if got := modelIDs(OrderModels(control)); got != "test/aaa,test/abc,claude-fable-5-1,claude-haiku-5-5,claude-opus-5-5,claude-sonnet-5-5,chatgpt/gpt-6-astra,chatgpt/gpt-5.5,test/zed" {
		t.Fatalf("control: without the prefix the rest sort by name: %s", got)
	}
}

func TestEffortOptionPreference(t *testing.T) {
	vals := []SelectValue{
		{Value: "low", Name: "Low"},
		{Value: "medium", Name: "Medium"},
		{Value: "high", Name: "High"},
	}
	sel := func(id, name, cat string) ConfigOption {
		return ConfigOption{ID: id, Name: name, Category: cat, Type: "select", SelectValues: vals}
	}
	first := sel("reasoning_misc", "Reasoning", "")
	thought := sel("tl", "Reasoning", "thought_level")
	idEffort := sel("effort", "Effort", "")
	modelOpt := sel("x", "Effort", "model_option")

	// The exact id first, ahead of every category (plan 025 X1.2: cursor files
	// `thinking` under thought_level beside its effort, so a category is no
	// evidence), then model_option, then thought_level.
	got := EffortOption(Snapshot{Config: []ConfigOption{first, thought, modelOpt, idEffort}})
	if got == nil || got.ID != "effort" {
		t.Fatalf("prefer id effort, got %+v", got)
	}
	got = EffortOption(Snapshot{Config: []ConfigOption{first, thought, modelOpt}})
	if got == nil || got.ID != "x" {
		t.Fatalf("prefer model_option, got %+v", got)
	}
	got = EffortOption(Snapshot{Config: []ConfigOption{first, thought}})
	if got == nil || got.ID != "tl" {
		t.Fatalf("prefer thought_level, got %+v", got)
	}
	got = EffortOption(Snapshot{Config: []ConfigOption{first}})
	if got == nil || got.ID != "reasoning_misc" {
		t.Fatalf("first match, got %+v", got)
	}
	if EffortOption(Snapshot{}) != nil {
		t.Fatal("empty config should have no effort option")
	}
	if EffortOption(Snapshot{Config: []ConfigOption{{
		ID: "effort", Name: "Effort", Type: "boolean", Current: "true",
	}}}) != nil {
		t.Fatal("boolean thinking is not an effort select")
	}

	stubLike := EffortOption(Snapshot{Config: []ConfigOption{{
		ID: "effort", Name: "Effort", Category: "thought_level", Type: "select",
		Current: "medium", SelectValues: vals,
	}}})
	if stubLike == nil || stubLike.Current != "medium" || len(stubLike.SelectValues) != 3 {
		t.Fatalf("stub/fake shape %+v", stubLike)
	}
}

// TestEffortIsNotThinkingOrContext runs the effort and fast heuristics over
// cursor's own catalogs, captured live 2026-09-21 (Plan 025 X1) as
// set_config_option(model, X) answered them, the model option trimmed to four
// models: testdata/cursor-<model>.json. claude-opus-5 carries two selects
// craze does not offer — `thinking`, which shares effort's category
// (thought_level), and `context`, which shares fast's (model_config) — and
// neither may ever be taken for the control it sits beside: only the id and
// the name tell them apart. glm-5.2's effort is spelled `reasoning`, and it has
// no fast toggle. The captured currentValues are the account's persisted
// choices, which is why nothing here reads them.
func TestEffortIsNotThinkingOrContext(t *testing.T) {
	for _, tc := range []struct {
		model  string
		effort string // the id EffortOption must find, or "" for none
		fast   string // the id FastOption must find, or "" for none
	}{
		{"claude-opus-5", "effort", "fast"},
		{"glm-5.2", "reasoning", ""},
	} {
		t.Run(tc.model, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "cursor-"+tc.model+".json"))
			if err != nil {
				t.Fatal(err)
			}
			cfg := parseConfigOptions(raw)
			if len(cfg) == 0 {
				t.Fatalf("the capture parsed to nothing: %s", raw)
			}
			snap := Snapshot{Provider: CursorProvider().Info(), Config: cfg}
			if got := optionID(EffortOption(snap)); got != tc.effort {
				t.Fatalf("EffortOption found %q, want %q", got, tc.effort)
			}
			if got := optionID(FastOption(snap)); got != tc.fast {
				t.Fatalf("FastOption found %q, want %q", got, tc.fast)
			}
			// With the real controls taken away, what is left must not stand in
			// for them: a catalog of thinking and context has no effort select
			// and no fast toggle, whatever their categories say.
			var rest []ConfigOption
			for _, opt := range cfg {
				if opt.ID != tc.effort && opt.ID != tc.fast {
					rest = append(rest, opt)
				}
			}
			bare := Snapshot{Provider: CursorProvider().Info(), Config: rest}
			if got := EffortOption(bare); got != nil {
				t.Fatalf("without %q, EffortOption took %q", tc.effort, got.ID)
			}
			if got := FastOption(bare); got != nil {
				t.Fatalf("without %q, FastOption took %q", tc.fast, got.ID)
			}
		})
	}
}

func optionID(opt *ConfigOption) string {
	if opt == nil {
		return ""
	}
	return opt.ID
}

// TestMatchModelEffort is plan 025 design 5's rule: the model is matched
// against the model list alone — the whole string first, then everything
// before the last token — and the last token is only a candidate, as typed,
// for the destination's catalog to judge. It replaces TestSplitModelEffort,
// which pinned the rule design 5 retires: a suffix recognised only through the
// SOURCE model's effort catalog, so on a model without effort `/model grok high`
// was a model named "grok high".
func TestMatchModelEffort(t *testing.T) {
	effort := ConfigOption{
		ID: "effort", Name: "Effort", Category: "thought_level", Type: "select",
		SelectValues: []SelectValue{
			{Value: "low", Name: "Low"},
			{Value: "medium", Name: "Medium"},
			{Value: "high", Name: "High"},
		},
	}
	models := []ModelInfo{
		{ID: "grok", Name: "Grok"},
		{ID: "fast", Name: "Fast"},
		{ID: "c2", Name: "Composer 2"},
		{ID: "grok-max", Name: "Grok Max"},
		{ID: "a", Name: "Twin"},
		{ID: "b", Name: "Twin"},
	}
	for _, snap := range []struct {
		name string
		snap Snapshot
	}{
		{"on a model with effort", Snapshot{Models: models, Config: []ConfigOption{effort}}},
		// The design-5 case: the model the session is on has no effort, and
		// the split is the same, because no catalog is read.
		{"on a model without effort", Snapshot{Models: models}},
	} {
		for _, tc := range []struct {
			args, model, effort, err string
		}{
			{args: "grok high", model: "grok", effort: "high"},
			// The candidate as typed: its spelling is the destination's to give.
			{args: "grok HIGH", model: "grok", effort: "HIGH"},
			// Anything is a candidate once the head names a model; whether it
			// is an effort is the destination's catalog's call.
			{args: "grok turbo", model: "grok", effort: "turbo"},
			{args: "  grok \t high  ", model: "grok", effort: "high"},
			{args: "grok", model: "grok"},
			{args: "Fast", model: "fast"},
			// A name with a space is matched whole before it is split.
			{args: "Composer 2", model: "c2"},
			{args: "Composer 2 low", model: "c2", effort: "low"},
			// The whole string wins over a split, whatever its last word
			// looks like: "grok max" is the model grok-max, not grok at max.
			{args: "grok max", model: "grok-max"},
			{args: "high", err: `unknown model "high"`},
			// Unknown whole and head: reported whole, as it always was.
			{args: "Composer 3 high", err: `unknown model "Composer 3 high"`},
			{args: "Twin", err: `ambiguous model "Twin"`},
			{args: "Twin high", err: `ambiguous model "Twin"`},
		} {
			model, eff, err := MatchModelEffort(snap.snap, tc.args)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if model != tc.model || eff != tc.effort || gotErr != tc.err {
				t.Errorf("%s: %q → %q %q %q, want %q %q %q", snap.name, tc.args, model, eff, gotErr, tc.model, tc.effort, tc.err)
			}
		}
	}
	cfgOnly := Snapshot{
		Config: []ConfigOption{{
			ID: "model", Category: "model", Type: "select",
			SelectValues: []SelectValue{{Value: "fast", Name: "Fast"}},
		}},
	}
	id, err := MatchModel(cfgOnly, "Fast")
	if err != nil || id != "fast" {
		t.Fatalf("config models MatchModel %q %v", id, err)
	}
	// A model list that lives in the model option is split the same way.
	if id, eff, err := MatchModelEffort(cfgOnly, "Fast high"); err != nil || id != "fast" || eff != "high" {
		t.Fatalf("config models MatchModelEffort %q %q %v", id, eff, err)
	}
}

// TestMatchEffortValue is the candidate judged against a catalog as --effort
// is at start (plan 047 D4): any case and surrounding space, by id first and
// by name after — an exact id before a case-folded one, a case-folded id
// before a name — answered in the agent's own spelling, the value's id; and
// nothing when there is no option, it offers no such value, or the word names
// two. Negative control: the id-only match it replaced fails "High" on
// budget_high.
func TestMatchEffortValue(t *testing.T) {
	opt := &ConfigOption{ID: "reasoning", Type: "select", SelectValues: []SelectValue{{Value: "high"}, {Value: "Max"}}}
	named := &ConfigOption{ID: "effort", Type: "select", SelectValues: []SelectValue{
		{Value: "budget_low", Name: "Low"}, {Value: "budget_high", Name: "High"},
	}}
	crossed := &ConfigOption{ID: "effort", Type: "select", SelectValues: []SelectValue{
		{Value: "high", Name: "Low"}, {Value: "low", Name: "High"},
	}}
	twice := &ConfigOption{ID: "effort", Type: "select", SelectValues: []SelectValue{
		{Value: "a", Name: "Same"}, {Value: "b", Name: "same"},
	}}
	for _, tc := range []struct {
		opt  *ConfigOption
		raw  string
		want string
		ok   bool
	}{
		{opt, "high", "high", true},
		{opt, " HIGH ", "high", true},
		{opt, "max", "Max", true},
		{opt, "low", "", false},
		{opt, " ", "", false},
		{nil, "high", "", false},
		{named, "High", "budget_high", true},
		{named, "high", "budget_high", true},
		{named, "BUDGET_LOW", "budget_low", true},
		{crossed, "high", "high", true},
		{crossed, "LOW", "low", true},
		{twice, "same", "", false},
	} {
		if got, ok := MatchEffortValue(tc.opt, tc.raw); got != tc.want || ok != tc.ok {
			t.Errorf("%q → %q %v, want %q %v", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}
