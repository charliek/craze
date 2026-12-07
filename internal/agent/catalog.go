package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/charliek/craze/internal/acp"
	"github.com/charliek/craze/internal/harness/modeltable"
)

func parseModels(raw json.RawMessage) (current string, models []ModelInfo) {
	if len(raw) == 0 {
		return "", nil
	}
	var parsed struct {
		CurrentModelID  string `json:"currentModelId"`
		AvailableModels []struct {
			ModelID string `json:"modelId"`
			Name    string `json:"name"`
		} `json:"availableModels"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", nil
	}
	current = sanitizeText(parsed.CurrentModelID)
	for _, m := range parsed.AvailableModels {
		id := sanitizeText(m.ModelID)
		if id == "" {
			continue
		}
		name := sanitizeText(m.Name)
		if name == "" {
			name = id
		}
		models = append(models, ModelInfo{ID: id, Name: name})
	}
	return current, models
}

func parseModes(raw json.RawMessage) (current string, modes []ModeInfo) {
	if len(raw) == 0 {
		return "", nil
	}
	var parsed struct {
		CurrentModeID  string `json:"currentModeId"`
		AvailableModes []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"availableModes"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", nil
	}
	current = sanitizeText(parsed.CurrentModeID)
	for _, m := range parsed.AvailableModes {
		id := sanitizeText(m.ID)
		if id == "" {
			continue
		}
		name := sanitizeText(m.Name)
		if name == "" {
			name = id
		}
		modes = append(modes, ModeInfo{ID: id, Name: name, Description: sanitizeText(m.Description)})
	}
	return current, modes
}

func snapshotFromNew(res *acp.NewSessionResult) Snapshot {
	return snapshotFromNewProvider(res, DefaultProvider(), nil)
}

func snapshotFromNewProvider(res *acp.NewSessionResult, p Provider, init *acp.InitializeResult) Snapshot {
	if res == nil {
		return Snapshot{}
	}
	modelsRaw := res.Models
	if _, models := parseModels(modelsRaw); len(models) == 0 && init != nil {
		if fallback := init.ModelState(); len(fallback) > 0 {
			modelsRaw = fallback
		}
	}
	curModel, models := parseModels(modelsRaw)
	curMode, modes := parseModes(res.Modes)
	if len(modes) == 0 {
		if modes = p.FallbackModes(); len(modes) > 0 && curMode == "" {
			curMode = modes[0].ID
		}
	}
	config := parseConfigOptions(res.ConfigOptions)
	if p.configModels {
		// The model option is the catalog (plan 053 § C2): its values the
		// models, its value the current one. The legacy block is not read —
		// agy lists each model there once per effort level — so every reader
		// of Snapshot.Models sees the base models, and effort stays the
		// control it is.
		models, curModel = nil, ""
		if opt := ModelConfigOptionIn(config); opt != nil {
			models, curModel = configOptionModels(*opt), opt.Current
		}
	}
	if curModel == "" {
		// A provider that keeps its model in a config option and names no
		// current model in its models block — the shape a session/set_model-less
		// agent has — would otherwise start on no model at all while advertising
		// exactly which one it is on (r25 finding 3). The models block keeps
		// precedence whenever it names one: two disagreeing sources are a fact
		// about the agent, and the one craze has always believed is the models
		// block. onUpdate's config arm will not flip it afterwards either — an
		// update that re-lists the option unchanged is not a change.
		if opt := ModelConfigOptionIn(config); opt != nil && opt.Current != "" {
			curModel = opt.Current
		}
	}
	return Snapshot{
		Models:       models,
		Modes:        modes,
		Config:       config,
		CurrentModel: curModel,
		CurrentMode:  curMode,
	}
}

func commandsFromUpdate(cmds []acp.AvailableCommand) []CommandInfo {
	out := make([]CommandInfo, 0, len(cmds))
	for _, c := range cmds {
		name := sanitizeText(c.Name)
		if name == "" {
			continue
		}
		out = append(out, CommandInfo{Name: name, Description: sanitizeText(c.Description)})
	}
	return out
}

// parseConfigOptions is the tolerant parse, and it is the one the agent's own
// updates and the session/new and session/load results go through: a member it
// cannot read as an option is skipped and the rest are kept, and anything that
// is not an array at all is no catalog. That is unchanged by plan 025. An update
// has no caller to be answered — refusing it whole would leave the session on
// the catalog before it for no one's benefit — whereas a settings reply does,
// and is held to parseReplyConfigOptions instead.
func parseConfigOptions(raw json.RawMessage) []ConfigOption {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]ConfigOption, 0, len(items))
	for _, item := range items {
		opt, ok := parseConfigOption(item)
		if !ok {
			continue
		}
		out = append(out, opt)
	}
	return out
}

// parseReplyConfigOptions is a settings reply's catalog, which is all or
// nothing (plan 025 design 1, "malformed is an error"; astra r2 item 7): every
// member of the array has to be an option, or the reply is malformed — the
// error wraps acp.ErrBadCatalog — and nothing of it is installed. raw is the
// array acp handed over (acp.ConfigCatalog.Options), already known to be one.
//
// A member is malformed exactly when parseConfigOption cannot read it, which is
// when it is not a JSON object (a number, a string, a list — or null, which
// reads as an object with no id), when one of the fields it reads as text
// (id, name, category, type) is of another JSON type, or when it has no id.
// There is nothing else: parseConfigOption skips no option it can read. One of
// a type craze draws no control for is kept, with that type and no values, and
// an unknown field is ignored, as is a currentValue that is no scalar (read as
// ""). What is inside an option's own value list is the option's: a value that
// cannot be read is left out of it by parseSelectValues, on this path as on the
// push path, and the option stands.
func parseReplyConfigOptions(raw json.RawMessage) ([]ConfigOption, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%w: %v", acp.ErrBadCatalog, err)
	}
	out := make([]ConfigOption, 0, len(items))
	for i, item := range items {
		opt, ok := parseConfigOption(item)
		if !ok {
			// The member itself stays out of the error, which a client may draw:
			// the journal has the wire.
			return nil, fmt.Errorf("%w: member %d is not an option", acp.ErrBadCatalog, i)
		}
		out = append(out, opt)
	}
	return out, nil
}

func parseConfigOption(raw json.RawMessage) (ConfigOption, bool) {
	var parsed struct {
		ID           string          `json:"id"`
		Name         string          `json:"name"`
		Category     string          `json:"category"`
		Type         string          `json:"type"`
		CurrentValue json.RawMessage `json:"currentValue"`
		Options      json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.ID == "" {
		return ConfigOption{}, false
	}
	id := sanitizeText(parsed.ID)
	name := sanitizeText(parsed.Name)
	if name == "" {
		name = id
	}
	typ := sanitizeText(parsed.Type)
	opt := ConfigOption{
		ID:       id,
		Name:     name,
		Category: sanitizeText(parsed.Category),
		Type:     typ,
		Current:  parseConfigCurrent(typ, parsed.CurrentValue),
	}
	switch typ {
	case "select", "":
		opt.SelectValues = parseSelectValues(parsed.Options)
	case "boolean":
		// A boolean is a two-value select wearing another hat, so it is
		// flattened into one here and nothing downstream — the effort
		// heuristics, the model dialog's toggle rows — has to know which shape
		// the agent happened to advertise. Its type becomes the unstated one,
		// which every select check takes as a select (usableSelect): only an
		// option the agent itself typed "select" is Type "select", which is
		// what a check that needs an advertised select reads (grok's fast,
		// isGrokFastSelect).
		opt.SelectValues = parseSelectValues(parsed.Options)
		if len(opt.SelectValues) == 0 {
			opt.SelectValues = []SelectValue{{Value: "false", Name: "Off"}, {Value: "true", Name: "On"}}
		}
		opt.Type = ""
	}
	return opt, true
}

func parseConfigCurrent(typ string, raw json.RawMessage) string {
	_ = typ // every scalar shape is handled the same way
	return sanitizeText(scalarString(raw))
}

// scalarString renders a JSON scalar as the string craze sends back on the
// wire. The unified grok build advertises its fast toggle as strings
// ("false"/"true") in every capture craze has; accepting a bare JSON true or a
// number is hardening against that shape changing, not a fix for anything
// observed.
func scalarString(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return str
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return strconv.FormatBool(b)
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	return ""
}

func parseSelectValues(raw json.RawMessage) []SelectValue {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]SelectValue, 0, len(items))
	for _, item := range items {
		var probe struct {
			Value   json.RawMessage `json:"value"`
			Name    string          `json:"name"`
			Group   string          `json:"group"`
			Options json.RawMessage `json:"options"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			continue
		}
		nested := bytes.TrimSpace(probe.Options)
		if probe.Group != "" || (len(nested) > 0 && nested[0] == '[') {
			out = append(out, parseSelectValues(probe.Options)...)
			continue
		}
		value := sanitizeText(scalarString(probe.Value))
		if value == "" {
			continue
		}
		name := sanitizeText(probe.Name)
		if name == "" {
			name = value
		}
		out = append(out, SelectValue{Value: value, Name: name})
	}
	return out
}

// NextModeID is the mode Shift+Tab moves to: the advertised mode after the
// current one, wrapping. A provider with a cycle of its own (claude's
// Manual → accept edits → plan, plan 052 § C1) moves only through the
// advertised modes in it, in the agent's order, so a mode outside it is
// reachable by name and never by the key; from such a mode the key goes to
// the cycle's first.
func NextModeID(snap Snapshot) string {
	modes := snap.Modes
	if cycle := snap.Provider.provider().CycleModes(); cycle != nil {
		modes = make([]ModeInfo, 0, len(snap.Modes))
		for _, m := range snap.Modes {
			if slices.Contains(cycle, m.ID) {
				modes = append(modes, m)
			}
		}
	}
	if len(modes) == 0 {
		return ""
	}
	idx := -1
	for i, m := range modes {
		if m.ID == snap.CurrentMode {
			idx = i
			break
		}
	}
	if idx < 0 {
		return modes[0].ID
	}
	return modes[(idx+1)%len(modes)].ID
}

// errUnknownModel is MatchModel's refusal of a name no advertised model has,
// as against one several models share: what lets MatchModelEffort tell a
// string that names no model from one that names too many.
var errUnknownModel = errors.New("unknown model")

func MatchModel(snap Snapshot, raw string) (string, error) {
	want := normalizeIdent(raw)
	if want == "" {
		return "", fmt.Errorf("empty model")
	}
	models := snapshotModels(snap)
	for _, m := range models {
		if normalizeIdent(m.ID) == want {
			return m.ID, nil
		}
	}
	var hits []string
	for _, m := range models {
		if normalizeIdent(m.Name) == want {
			hits = append(hits, m.ID)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return "", fmt.Errorf("%w %q", errUnknownModel, raw)
	default:
		return "", fmt.Errorf("ambiguous model %q", raw)
	}
}

func normalizeIdent(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == ' ' || c == '_' {
			c = '-'
		}
		out = append(out, c)
	}
	return string(out)
}

func snapshotModels(snap Snapshot) []ModelInfo {
	if len(snap.Models) > 0 {
		return CloneModels(snap.Models)
	}
	for _, c := range snap.Config {
		if c.Category != "model" {
			continue
		}
		return configModelInfos(c)
	}
	return nil
}

// configOptionModels is the model list of a provider whose models are its
// model option's values (Provider.configModels, plan 053 § C2): the option's
// values, within the catalog's bounds (boundCatalog) — the list rides the
// catalog section (configModelsLocked), whose bounds are the session's to
// keep — its current model kept among them.
func configOptionModels(opt ConfigOption) []ModelInfo {
	models, _ := boundCatalog(configModelInfos(opt), opt.Current)
	return models
}

// configModelInfos is a model option's values as models: the value the id,
// its name the name (else the value).
func configModelInfos(c ConfigOption) []ModelInfo {
	out := make([]ModelInfo, 0, len(c.SelectValues))
	for _, v := range c.SelectValues {
		if v.Value == "" {
			continue
		}
		name := v.Name
		if name == "" {
			name = v.Value
		}
		out = append(out, ModelInfo{ID: v.Value, Name: name})
	}
	return out
}

// CatalogModels is the model catalog snap advertises, in the agent's own
// order: its models block, else its model option's values — the list the
// model dialog orders (OrderModels) before it puts the current model first. A
// detached host records it in the catalog cache (plan 030 §3.14), which the
// session list's /model reads before any session of that provider exists.
func CatalogModels(snap Snapshot) []ModelInfo { return snapshotModels(snap) }

func modelDisplayName(m ModelInfo) string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

// blockPrefix is the alias prefix of the block a native model is listed in,
// "" for none: the ChatGPT plan's, or Anthropic's (OrderModels).
func blockPrefix(id string) string {
	for _, p := range []string{modeltable.ChatGPTAliasPrefix, modeltable.AnthropicAliasPrefix} {
		if strings.HasPrefix(id, p) {
			return p
		}
	}
	return ""
}

func isGrokModel(m ModelInfo) bool {
	return strings.Contains(strings.ToLower(m.ID), "grok") ||
		strings.Contains(strings.ToLower(m.Name), "grok")
}

func sortModelBucket(ms []ModelInfo) {
	sort.Slice(ms, func(i, j int) bool {
		ni, nj := modelDisplayName(ms[i]), modelDisplayName(ms[j])
		if ni != nj {
			return ni < nj
		}
		return ms[i].ID < ms[j].ID
	})
}

// OrderModels returns advertised models with the current model first, then
// the remembered ones by rank (ModelInfo.Recent, newest first: plan 031
// §3.6), then any id/name matching grok, then the rest by display name and
// id — but two blocks, each kept in the order the session listed it and
// placed among the rest where modeltable.Choices placed it, after the models
// it listed before the block: the ChatGPT plan's models
// (modeltable.ChatGPTAliasPrefix), in the account's own priority order (plan
// 033 §3.11, A19; C14r2, V5: sorted by name, the dialog listed Luna,
// GPT-5.5, Sol, Terra, Astra for astra, sol, terra, luna, gpt-5.5), and
// Anthropic's (modeltable.AnthropicAliasPrefix), newest first (plan 044
// §3.5, P28). Only a native session's models carry a rank or either prefix
// — an ACP provider's never do — so an ACP picker's order is what it always
// was. Nothing is labelled: the order, and the current model being the
// pre-selected row, say it all (owner, Q4).
//
// A grok session's list (snap.Provider is grok's) keeps the agent's own order
// instead (plan 060 § B4): the unified build lists some fifty models from
// several makers in an order of its own, so after the current model and the
// remembered ones nothing is bucketed or sorted. Every other provider, and the
// zero ProviderInfo, keeps the order above.
func OrderModels(snap Snapshot) []ModelInfo {
	models := snapshotModels(snap)
	if len(models) == 0 {
		return nil
	}
	if snap.Provider.Name == grokName {
		return orderAsListed(snap, models)
	}
	var cur, recent, grok, rest []ModelInfo
	// A block's place in rest — after the models listed before it — and its
	// models, in the order the session listed them; blocks in the order met.
	type block struct {
		at     int
		models []ModelInfo
	}
	var blocks []*block
	byPrefix := map[string]*block{}
	seenCurrent := false
	for _, m := range models {
		if !seenCurrent && snap.CurrentModel != "" && m.ID == snap.CurrentModel {
			cur = append(cur, m)
			seenCurrent = true
			continue
		}
		if m.Recent > 0 {
			recent = append(recent, m)
			continue
		}
		if prefix := blockPrefix(m.ID); prefix != "" {
			b := byPrefix[prefix]
			if b == nil {
				b = &block{at: len(rest)}
				byPrefix[prefix] = b
				blocks = append(blocks, b)
			}
			b.models = append(b.models, m)
			continue
		}
		if isGrokModel(m) {
			grok = append(grok, m)
			continue
		}
		rest = append(rest, m)
	}
	// By rank, and a tie — which no session advertises — as the other
	// buckets break theirs, so the order never depends on the input's: the
	// bucket order first, then a stable sort by rank that keeps it.
	sortModelBucket(recent)
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].Recent < recent[j].Recent })
	sortModelBucket(grok)
	sortModelBucket(rest)
	// The last met first: a block met later sits at or after an earlier
	// one's place, which its insertion then leaves where it was.
	for i := len(blocks) - 1; i >= 0; i-- {
		rest = slices.Insert(rest, blocks[i].at, blocks[i].models...)
	}
	out := make([]ModelInfo, 0, len(models))
	out = append(out, cur...)
	out = append(out, recent...)
	out = append(out, grok...)
	out = append(out, rest...)
	return out
}

// orderAsListed is OrderModels for a provider whose own order is kept: the
// current model, then the remembered ones by rank as OrderModels ranks them,
// then the rest exactly as the session listed them.
func orderAsListed(snap Snapshot, models []ModelInfo) []ModelInfo {
	var cur, recent, rest []ModelInfo
	seenCurrent := false
	for _, m := range models {
		switch {
		case !seenCurrent && snap.CurrentModel != "" && m.ID == snap.CurrentModel:
			cur = append(cur, m)
			seenCurrent = true
		case m.Recent > 0:
			recent = append(recent, m)
		default:
			rest = append(rest, m)
		}
	}
	sortModelBucket(recent)
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].Recent < recent[j].Recent })
	out := make([]ModelInfo, 0, len(models))
	out = append(out, cur...)
	out = append(out, recent...)
	return append(out, rest...)
}

func isEffortSelect(opt ConfigOption) bool {
	if !usableSelect(opt) {
		return false
	}
	id := strings.ToLower(opt.ID)
	name := strings.ToLower(opt.Name)
	return strings.Contains(id, "effort") || strings.Contains(id, "reasoning") ||
		strings.Contains(name, "effort") || strings.Contains(name, "reasoning")
}

// usableSelect reports whether opt is a select craze can set: of type select
// (or none said) with at least one value.
func usableSelect(opt ConfigOption) bool {
	return (opt.Type == "" || opt.Type == "select") && len(opt.SelectValues) > 0
}

// effortRank orders the options isEffortSelect admits. The exact id `effort`
// comes first, ahead of every category: an agent can file `thinking` under
// thought_level beside its effort select (plan 025 X1.2), so a category is
// no evidence that an option is the effort, and the one name that is
// unambiguous wins whatever the agent's categories say. isEffortSelect already
// keeps `thinking` out by its id and name; this is the second lock on the same
// door, so a future spelling that slipped past the first cannot outrank the
// real control.
func effortRank(opt ConfigOption) int {
	if strings.EqualFold(opt.ID, "effort") {
		return 0
	}
	if opt.Category == "model_option" {
		return 1
	}
	if opt.Category == "thought_level" {
		return 2
	}
	return 3
}

// EffortOption returns the advertised effort/reasoning select, preferring id
// effort, then category model_option, then thought_level, else the first match.
// Which options qualify is the session provider's call.
func EffortOption(snap Snapshot) *ConfigOption {
	p := snap.Provider.provider()
	bestI := -1
	bestRank := 4
	for i, opt := range snap.Config {
		if !p.isEffortOption(opt) {
			continue
		}
		r := effortRank(opt)
		if bestI < 0 || r < bestRank {
			bestI = i
			bestRank = r
		}
	}
	if bestI < 0 {
		return nil
	}
	opt := snap.Config[bestI]
	return &opt
}

// FastOption returns the advertised fast toggle — a model_config `fast`
// (claude's), or the unified grok build's uncategorised `fast` on a grok
// session (Provider.isFastOption) — or nil when the session offers none.
func FastOption(snap Snapshot) *ConfigOption {
	p := snap.Provider.provider()
	for _, c := range snap.Config {
		if p.isFastOption(c) {
			opt := c
			return &opt
		}
	}
	return nil
}

// fastOffName is the name an agent gives its fast toggle's off value (claude's
// "Off"), and fastOffValue the value (the unified grok build's "false"). The
// values are the agent's own spelling and craze sends them back verbatim, so
// what a value means has to be read off its name or its own spelling — never
// off its position in the list.
const (
	fastOffName  = "off"
	fastOffValue = "false"
)

// FastOnOff splits the fast toggle's advertised values into the one that means
// off and the one that means on. Off is the value the agent names "off" or
// spells "false"; whatever else it advertises is on. Position is not evidence:
// an agent that lists its on value first, or renames both, would otherwise
// invert the row and send "on" as off.
func FastOnOff(opt *ConfigOption) (off, on string, ok bool) {
	if opt == nil {
		return "", "", false
	}
	for _, v := range opt.SelectValues {
		switch {
		case isFastOff(v):
			if off == "" {
				off = v.Value
			}
		case on == "":
			on = v.Value
		}
	}
	// Without an on value there is nothing to switch to, so the row falls back
	// to the raw values rather than guessing one of them means on.
	return off, on, on != ""
}

// isFastOff recognises the toggle's off value either way the agent can spell
// it, so a singleton or a renamed pair still reads the right way round.
func isFastOff(v SelectValue) bool {
	return strings.EqualFold(strings.TrimSpace(v.Name), fastOffName) ||
		strings.EqualFold(strings.TrimSpace(v.Value), fastOffValue)
}

// FastOn reports whether the session's fast toggle exists and is on, which is
// the only case the status row names it.
func FastOn(snap Snapshot) bool {
	opt := FastOption(snap)
	_, on, ok := FastOnOff(opt)
	return ok && opt.Current == on
}

// modelCategory is the config category a provider keeps its MODEL in, rather
// than behind session/set_model. Changing that option is changing the model,
// which is why a session that has the concept moves Snapshot.CurrentModel with
// it and says both sections in one delta (plan 021 §3.8, r23 finding 3).
const modelCategory = "model"

// ModelConfigOption returns the first config option with category "model".
func ModelConfigOption(snap Snapshot) *ConfigOption {
	return ModelConfigOptionIn(snap.Config)
}

// ModelConfigOptionIn is ModelConfigOption over a bare option list: the config
// a session holds under its own lock, or the one an update just brought, where
// there is no Snapshot to ask. One definition of "the model option", so the
// session that writes CurrentModel from it and the UI that reads it can never
// pick different options.
func ModelConfigOptionIn(cfg []ConfigOption) *ConfigOption {
	for _, c := range cfg {
		if c.Category == modelCategory {
			opt := c
			return &opt
		}
	}
	return nil
}

// IsModelConfigOption reports whether opt is of the category a provider keeps
// its model in. That alone does not make a write to it a MODEL change: the
// model option is the first of the category (ModelConfigOptionIn), and a
// catalog that lists a second — a selector naming a model for something other
// than the session's turns — lists an ordinary option (Session.SetConfig).
func IsModelConfigOption(opt ConfigOption) bool { return opt.Category == modelCategory }

// modeCategory is the category an agent files its mode option under (claude's
// and agy's).
const modeCategory = "mode"

// withoutModelOptions is cfg after a model change that brought no catalog of
// its own: the mode option and the model option kept, the model option moved
// to model, and every other option dropped (plan 025 design 2, panel astra 3)
// — except any other option of category "model", which is kept at its own
// value.
//
// Those others — effort, fast and the like — are per model on grok, and what
// cfg holds are the PREVIOUS model's: offering them would offer a
// control the new model may not have, or hide one it does, and setting one
// would be refused ("Unknown model config option"). They are gone until the
// next catalog the agent sends, a push or a later reply, brings the new
// model's back.
//
// The model option reads the model the agent has just accepted, rather than
// the value the previous catalog left in it, so that the Model section and the
// Config section of the delta announcing the change say the same thing — and
// so that a later list carrying the old value is read, in arrival order, as
// the change it is.
//
// Only the model option moves: the first of the category (ModelConfigOptionIn),
// the one the change was made on and the one CurrentModel is read back from
// (adoptModelLocked). A second model-category option is a selector of its own
// — a model for something other than the session's turns — and writing the new
// model into it would say the agent had moved a selector nobody asked it to
// move (astra r5 item 1). It is kept at all, where effort and the rest are
// dropped, because it is not one of the previous model's controls: its values
// are models, not a model's settings, so the switch is no reason to think it
// gone, and dropping it would hide a selector the agent still offers. If the
// new model has no such selector, the agent's next catalog takes it away, as
// it brings the new model's effort back.
//
// A fresh slice: cfg is left as it was.
func withoutModelOptions(cfg []ConfigOption, model string) []ConfigOption {
	out := make([]ConfigOption, 0, 2)
	moved := false
	for _, opt := range cfg {
		switch {
		case IsModelConfigOption(opt) && !moved:
			moved = true
			opt.Current = model
			out = append(out, opt)
		case IsModelConfigOption(opt), opt.Category == modeCategory:
			out = append(out, opt)
		}
	}
	return out
}

// MatchEffortValue is raw, an effort word as the user typed it, spelled the way
// opt offers it: matched as --effort is at a session's start (effortValue; plan
// 047 D4) — surrounding space dropped, then the value whose id is raw exactly,
// else the one whose id is raw in any case, else the one whose name is, the
// first rule that matches anything deciding and having to match exactly one
// value — and answered in the agent's own spelling, the value's id, which is
// what craze sends back. ok is false when there is no option, it offers no
// such value, or the word names more than one.
func MatchEffortValue(opt *ConfigOption, raw string) (string, bool) {
	want := strings.TrimSpace(raw)
	if opt == nil || want == "" {
		return "", false
	}
	v, why := effortValue(opt, want)
	return v, why == ""
}

func splitLastToken(s string) (rest, last string) {
	s = strings.TrimSpace(s)
	i := strings.LastIndexAny(s, " \t")
	if i < 0 {
		return "", s
	}
	return strings.TrimSpace(s[:i]), s[i+1:]
}

// MatchModelEffort reads `/model <model> [effort]` model first (plan 025
// design 5): the model is matched against the model list alone, and no effort
// catalog is consulted. The only catalog there is to consult is the one the
// session is on NOW, and with per-model options (grok's) that says nothing
// about the model being switched to — read through it, `/model grok-4.6 high`
// typed on composer-2.5, which has no effort, was a model named "grok-4.6 high".
//
// If the whole of args names a model, that is the model and there is no
// effort, whatever its last word looks like. Otherwise, if everything before
// the last token names one, that is the model and the last token is the effort
// CANDIDATE, as typed: whether it is an effort at all, and how the agent spells
// it, is for the destination's own catalog to say once the session is on it
// (MatchEffortValue). Otherwise args is an unknown model, reported as
// MatchModel reports it — whole, as it always was. A name several models share
// is reported as ambiguous rather than read some other way, whole or head.
func MatchModelEffort(snap Snapshot, args string) (model, effort string, err error) {
	args = strings.TrimSpace(args)
	id, err := MatchModel(snap, args)
	if !errors.Is(err, errUnknownModel) {
		return id, "", err
	}
	rest, last := splitLastToken(args)
	if rest == "" {
		return "", "", err
	}
	head, headErr := MatchModel(snap, rest)
	switch {
	case headErr == nil:
		return head, last, nil
	case errors.Is(headErr, errUnknownModel):
		return "", "", err
	}
	return "", "", headErr
}
