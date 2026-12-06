package main

// The grok- scripts answer as the unified grok build does (grok 2.0.13,
// "[unified]", probed 2026-12-04; craze plan 060 § 2.1, probes/): initialize
// advertises cached_token and grok.com ("Cursor", an interactive sign-in craze
// never picks), image:true, and _meta.modelState beside x.ai/pluginDirs:false;
// session/new answers modes default/plan/ask, a models block, and
// configOptions holding the model select (category model), the current
// model's reasoning_effort (category thought_level) when it has one, and its
// fast select (no category, values "false"/"true") when it has one.
//
// The catalog is per model, as the unified build's is. The fake lists four
// models, each standing for one shape the live list has:
//
//	composer-2.5    no effort; fast                (composer-2.5)
//	gpt-6.2-sol     effort low…max, high; fast     (gpt-6.2-sol, claude-opus-5-5)
//	muse-spark-1.3  effort minimal…max, high; no fast — the current model
//	kimi-k3         effort low, high, max; no fast (kimi-k3, glm-5p3)
//
// in the agent's own order (composer, sol, muse, kimi — not alphabetical, so a
// client that sorts is told from one that keeps the order). The session starts
// on muse-spark-1.3, a model without fast, so --model gpt-6.2-sol --fast is the
// path where the start setting has to read the catalog the model switch left.
//
// session/set_config_option is stateful, as live: (model, X) moves the
// session to X and rebuilds configOptions for it — adding or dropping
// reasoning_effort and fast — and (id, v) sets one of the current model's
// options. Either way the whole list is pushed as a config_option_update and
// then returned as the reply's configOptions (acpfast.py: the reply carries
// them, and a config_option_update follows the set). A value the model does
// not have is refused -32602. Each model's effort and fast persist across
// switches. The state is the session's: keyed by the request's sessionId, and
// started afresh by every session/new and session/load of that id.
//
// authenticate refuses (-32000) a method initialize did not advertise —
// xai.api_key on the unified build — as an agent that never offered it would.
//
// Two knobs shape the unified scripts for the start-setting tests:
//
//	CRAZE_FAKE_GROK_REPLY_ONLY=1  a set answers with the options and pushes
//	                              no config_option_update: the reply alone
//	                              carries the new model's catalog
//	CRAZE_FAKE_GROK_FAST=true     every fast-capable model starts with fast
//	                              on, so --no-fast has a "false" to write
//
// grok-legacy and grok-legacy-<script> answer as grok 1.0.x did instead, for
// the tests that cover an older build: xai.api_key and cached_token, image
// false, no modes in initialize's place of them, one model (grok-4.6) with a
// low/high effort select under model_option and no fast, and a set that
// answers {} (grokLegacyBase).

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/charliek/craze/internal/acp"
)

// grokLegacyPrefix is the legacy variants' prefix: grok-legacy-prompt-dump is
// grok-prompt-dump over the 1.0.x shape.
const grokLegacyPrefix = "grok-legacy"

// grokLegacyBase is the grok script a legacy variant runs and true, or script
// and false when it is not one: grok-legacy is grok-echo, and
// grok-legacy-<x> is grok-<x>.
func grokLegacyBase(script string) (string, bool) {
	if script == grokLegacyPrefix {
		return "grok-echo", true
	}
	if rest, ok := strings.CutPrefix(script, grokLegacyPrefix+"-"); ok {
		return "grok-" + rest, true
	}
	return script, false
}

// grokEffort is one level of a model's reasoning_effort select.
type grokEffort struct{ value, name string }

// grokModel is one model of the unified catalog: its efforts (none for no
// select) and default, and whether it has fast.
type grokModel struct {
	id, name      string
	efforts       []grokEffort
	defaultEffort string
	fast          bool
}

var (
	grokLow     = grokEffort{"low", "Low"}
	grokMedium  = grokEffort{"medium", "Medium"}
	grokHigh    = grokEffort{"high", "High"}
	grokXHigh   = grokEffort{"xhigh", "Extra High"}
	grokMax     = grokEffort{"max", "Max"}
	grokMinimal = grokEffort{"minimal", "Minimal"}
)

// grokUnifiedModels is the fake's unified catalog, in the agent's order.
func grokUnifiedModels() []grokModel {
	return []grokModel{
		{id: "composer-2.5", name: "Composer 2.5", fast: true},
		{id: "gpt-6.2-sol", name: "GPT-6.2 Sol", fast: true, defaultEffort: "high",
			efforts: []grokEffort{grokLow, grokMedium, grokHigh, grokXHigh, grokMax}},
		{id: "muse-spark-1.3", name: "Muse Spark 1.3", defaultEffort: "high",
			efforts: []grokEffort{grokMinimal, grokLow, grokMedium, grokHigh, grokXHigh, grokMax}},
		{id: "kimi-k3", name: "Kimi K3", defaultEffort: "high",
			efforts: []grokEffort{grokLow, grokHigh, grokMax}},
	}
}

// grokStartModel is the model a unified session starts on.
const grokStartModel = "muse-spark-1.3"

// The unified build's option ids.
const (
	grokModelOpt  = "model"
	grokEffortOpt = "reasoning_effort"
	grokFastOpt   = "fast"
)

// grokState is a unified session's catalog state: the current model, and the
// effort and fast each model holds.
type grokState struct {
	models []grokModel
	model  string
	effort map[string]string
	fast   map[string]string
}

func newGrokState() *grokState {
	st := &grokState{models: grokUnifiedModels(), model: grokStartModel, effort: map[string]string{}, fast: map[string]string{}}
	startFast := "false"
	if os.Getenv("CRAZE_FAKE_GROK_FAST") == "true" {
		startFast = "true"
	}
	for _, m := range st.models {
		st.effort[m.id] = m.defaultEffort
		if m.fast {
			st.fast[m.id] = startFast
		}
	}
	return st
}

func (st *grokState) lookup(id string) (grokModel, bool) {
	for _, m := range st.models {
		if m.id == id {
			return m, true
		}
	}
	return grokModel{}, false
}

// options is configOptions for the current model: model, then
// reasoning_effort when it has efforts, then fast when it has it.
func (st *grokState) options() []map[string]any {
	modelValues := make([]map[string]string, 0, len(st.models))
	for _, m := range st.models {
		modelValues = append(modelValues, map[string]string{"value": m.id, "name": m.name})
	}
	out := []map[string]any{{
		"id": grokModelOpt, "name": "Model", "category": "model", "type": "select",
		"currentValue": st.model, "options": modelValues,
	}}
	cur, _ := st.lookup(st.model)
	if len(cur.efforts) > 0 {
		values := make([]map[string]string, 0, len(cur.efforts))
		for _, e := range cur.efforts {
			values = append(values, map[string]string{"value": e.value, "name": e.name})
		}
		out = append(out, map[string]any{
			"id": grokEffortOpt, "name": "Reasoning Effort", "category": "thought_level", "type": "select",
			"currentValue": st.effort[cur.id], "options": values,
		})
	}
	if cur.fast {
		out = append(out, map[string]any{
			"id": grokFastOpt, "name": "Speed", "type": "select",
			"currentValue": st.fast[cur.id],
			"options": []map[string]string{
				{"value": "false", "name": "Standard"},
				{"value": "true", "name": "Fast"},
			},
		})
	}
	return out
}

// modelsBlock is session/new's (and initialize's modelState's) models block.
func (st *grokState) modelsBlock() map[string]any {
	avail := make([]map[string]string, 0, len(st.models))
	for _, m := range st.models {
		avail = append(avail, map[string]string{"modelId": m.id, "name": m.name})
	}
	return map[string]any{
		"currentModelId":  st.model,
		"availableModels": avail,
		"_meta":           map[string]any{"acceptsUnlistedModelIds": true},
	}
}

// set applies one set_config_option; ok is false, with the refusal's message,
// for an id or value the current model does not have.
func (st *grokState) set(id, value string) (string, bool) {
	cur, _ := st.lookup(st.model)
	switch id {
	case grokModelOpt:
		if _, ok := st.lookup(value); !ok {
			return "Invalid model value: " + value, false
		}
		st.model = value
		return "", true
	case grokEffortOpt:
		for _, e := range cur.efforts {
			if e.value == value {
				st.effort[cur.id] = value
				return "", true
			}
		}
	case grokFastOpt:
		if cur.fast && (value == "false" || value == "true") {
			st.fast[cur.id] = value
			return "", true
		}
	}
	return "Unknown model config option: " + id, false
}

// grokSession is session id's unified state, made afresh when fresh is set
// or when there is none yet. The caller holds s.mu.
func (s *server) grokSession(id string, fresh bool) *grokState {
	if s.grok == nil {
		s.grok = map[string]*grokState{}
	}
	st := s.grok[id]
	if st == nil || fresh {
		st = newGrokState()
		s.grok[id] = st
	}
	return st
}

// grokModels is the models block a grok script answers with for session id
// (fresh: its state started anew, as session/new and session/load start it):
// the unified session's, or grok 1.0.x's one model on a legacy script. With
// no id — initialize's modelState — it is a new session's.
func (s *server) grokModels(id string, fresh bool) map[string]any {
	if !s.grokUnified {
		return grokLegacyModels()
	}
	if id == "" {
		return newGrokState().modelsBlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grokSession(id, fresh).modelsBlock()
}

// grokConfigOptions is the configOptions a grok script's session/new answers
// with for session id.
func (s *server) grokConfigOptions(id string) []map[string]any {
	if !s.grokUnified {
		return grokLegacyConfigOptions()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grokSession(id, false).options()
}

// grokAuthMethods is a grok script's initialize authMethods.
func (s *server) grokAuthMethods() []map[string]string {
	if !s.grokUnified {
		return []map[string]string{
			{"id": acp.AuthXAIAPIKey, "name": "API Key"},
			{"id": acp.AuthCachedToken, "name": "Cached Token"},
		}
	}
	return []map[string]string{
		{"id": acp.AuthCachedToken, "name": "cached_token", "description": "Cached token from ~/.grok/auth.json"},
		{"id": "grok.com", "name": "Cursor", "description": "Sign in with Cursor"},
	}
}

// grokAuthRefused is why a unified grok script refuses authenticate's method,
// "" when initialize advertised it.
func (s *server) grokAuthRefused(params json.RawMessage) string {
	if !s.grokUnified {
		return ""
	}
	var p acp.AuthenticateParams
	_ = json.Unmarshal(params, &p)
	for _, m := range s.grokAuthMethods() {
		if m["id"] == p.MethodID {
			return ""
		}
	}
	return "Unsupported auth method: " + p.MethodID
}

// grokInitMeta is a grok script's initialize _meta.
func (s *server) grokInitMeta() map[string]any {
	meta := map[string]any{"modelState": s.grokModels("", false)}
	if s.grokUnified {
		meta["x.ai/pluginDirs"] = false
	}
	return meta
}

// grokSetConfig is session/set_config_option on a unified grok script: the
// request's session moves, the whole list is pushed to it as a
// config_option_update (not under CRAZE_FAKE_GROK_REPLY_ONLY), and the reply
// carries it too.
func (s *server) grokSetConfig(msg *acp.Message) {
	var p struct {
		SessionID string `json:"sessionId"`
		ConfigID  string `json:"configId"`
		Value     string `json:"value"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	s.mu.Lock()
	st := s.grokSession(p.SessionID, false)
	why, ok := st.set(p.ConfigID, p.Value)
	cfg := st.options()
	s.mu.Unlock()
	if !ok {
		_ = s.conn.ReplyErr(msg.ID, pmInvalidParams(why))
		return
	}
	if os.Getenv("CRAZE_FAKE_GROK_REPLY_ONLY") != "1" {
		s.update(p.SessionID, map[string]any{
			"sessionUpdate": acp.UpdateConfigOption,
			"configOptions": cfg,
		})
	}
	s.reply(msg.ID, map[string]any{"configOptions": cfg})
}

// grokSetModel is session/set_model on a unified grok script, which a client
// reaches only without the model option — after grok-load, whose result
// carries none. No probe sent it to the unified build, so the fake answers as
// grok 1.0.x and cursor did: the request's session moves, the answer is {},
// and nothing is pushed.
func (s *server) grokSetModel(msg *acp.Message) {
	var p acp.SetModelParams
	_ = json.Unmarshal(msg.Params, &p)
	s.mu.Lock()
	why, ok := s.grokSession(p.SessionID, false).set(grokModelOpt, p.ModelID)
	s.mu.Unlock()
	if !ok {
		_ = s.conn.ReplyErr(msg.ID, pmInvalidParams(why))
		return
	}
	s.reply(msg.ID, map[string]any{})
}

// grokLegacyConfigOptions is grok 1.0.x's session/new configOptions: one
// effort select, under model_option.
func grokLegacyConfigOptions() []map[string]any {
	return []map[string]any{
		{
			"id":           "reasoning_effort",
			"name":         "Effort",
			"category":     "model_option",
			"type":         "select",
			"currentValue": "high",
			"options": []map[string]string{
				{"value": "low", "name": "Low"},
				{"value": "high", "name": "High"},
			},
		},
	}
}

// grokLegacyModels is grok 1.0.x's models block: one model.
func grokLegacyModels() map[string]any {
	return map[string]any{
		"currentModelId": "grok-4.6",
		"availableModels": []map[string]string{
			{"modelId": "grok-4.6", "name": "Grok 4.6"},
		},
	}
}
