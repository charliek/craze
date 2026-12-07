package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charliek/craze/internal/acp"
)

// The settings reply's install on grok's per-model catalog (plan 025's design,
// restored by plan 060's branch review). These were permodel_test.go's tests
// of the paths every provider with a per-model catalog shares — the Model
// section a reply's install leaves owed, the reply's all-or-nothing catalog,
// "the model option" as one option, the set_model fallback, an option bound to
// the model it was chosen for — and they went with that file when the cursor
// provider was removed (C3), though grok's unified build still runs every one
// of those paths. They run on the unified grok fake (grok-echo and its
// CRAZE_FAKE_GROK_* knobs, grok-load, grok-legacy; cmd/craze-fake-agent/grok.go)
// or, where no fake script answers the shape a case needs, over the in-process
// pipes with the test as the agent (newInProcess on grok's dialect).

// configPushOf is a config_option_update carrying cfg, in the wire's shape: what
// the agent sends when it moves an option on its own.
func configPushOf(cfg []ConfigOption) acp.SessionNotification {
	// The id is the other helpers' (settings_test.go): onUpdate, driven
	// directly as the read loop drives it, routes nothing by it.
	return acp.SessionNotification{
		SessionID: loadSessionID,
		Update:    mustJSON(map[string]any{"sessionUpdate": acp.UpdateConfigOption, "configOptions": wireOptions(cfg)}),
	}
}

// wireOptions is cfg as a configOptions array in the wire's shape: what a
// push carries and what a settings reply answers with.
func wireOptions(cfg []ConfigOption) []map[string]any {
	opts := make([]map[string]any, 0, len(cfg))
	for _, o := range cfg {
		values := make([]map[string]string, 0, len(o.SelectValues))
		for _, v := range o.SelectValues {
			values = append(values, map[string]string{"value": v.Value, "name": v.Name})
		}
		opts = append(opts, map[string]any{
			"id": o.ID, "name": o.Name, "category": o.Category, "type": o.Type,
			"currentValue": o.Current, "options": values,
		})
	}
	return opts
}

// withValue is cfg with option id at value, as a fresh slice.
func withValue(cfg []ConfigOption, id, value string) []ConfigOption {
	out := cloneConfig(cfg)
	for i := range out {
		if out[i].ID == id {
			out[i].Current = value
		}
	}
	return out
}

// pushAheadOfReply has the FIRST settings reply the session gets preceded by a
// push carrying move(the catalog the session holds) through the read loop's own
// entry point (onUpdate), and only then the reply (onSettingsReply): the two
// reach the session in that order, on the read goroutine, with nothing between
// them — two frames written one behind the other, the push first. The setter
// is inside its call all the while, waiting for that reply. Every later reply
// goes straight to the session. The answer reports whether the push ran.
func pushAheadOfReply(s *session, move func([]ConfigOption) []ConfigOption) func() bool {
	var fired atomic.Bool
	s.client.SetSettingsHandler(func(r acp.SettingsReply) error {
		if fired.CompareAndSwap(false, true) {
			s.mu.Lock()
			cfg := move(cloneConfig(s.snap.Config))
			s.mu.Unlock()
			s.onUpdate(configPushOf(cfg))
		}
		return s.onSettingsReply(r)
	})
	return fired.Load
}

// TestAModelTheReplyMovedBackIsStillAnnounced is astra r2 item 1: the Model
// section is owed whenever an install has moved the model without saying so,
// and that is not the same as "the model differs from the one before the
// call".
//
// The schedule, forced on the read loop (pushAheadOfReply), on grok-echo under
// CRAZE_FAKE_GROK_REPLY_ONLY (the reply carries the catalog and nothing is
// pushed behind it, so the one push is the test's):
//
//  1. SetConfig(reasoning_effort, low) on muse-spark-1.3 — A — sends
//     set_config_option(reasoning_effort).
//  2. Ahead of its reply, the agent pushes a catalog whose model option is on
//     composer-2.5 — B. onUpdate applies it and announces Model=B and B's
//     Config: a client folding the stream is on B.
//  3. The reply is the fake's answer, muse-spark-1.3's catalog with effort low.
//     Its install moves the model B → A and announces nothing — its setter does.
//  4. The setter's section finds A, the model it was on before its call.
//
// Before the fix that section compared the two, found them equal and enqueued
// the Config section alone: Snapshot() said A for good and the fold said B for
// good. Now the install leaves the Model section owed and the section pays it.
//
// The debt is the session's, not the call's, so when another setter's section
// runs first — SetConfig parked at its barrier, after the install and before
// its section, while SetMode or SetTitle runs to the end — that section pays
// it, and the stream says A from that delta on.
func TestAModelTheReplyMovedBackIsStillAnnounced(t *testing.T) {
	const onA, onB = grokStartModel, "composer-2.5"
	toB := func(cfg []ConfigOption) []ConfigOption { return withValue(cfg, "model", onB) }
	wantCfg := "model=muse-spark-1.3 reasoning_effort=low"
	// wantThePushSaidB is the schedule's own evidence: the agent's delta said B
	// before anything said A again.
	wantThePushSaidB := func(t *testing.T, evs []Event) {
		t.Helper()
		for _, ev := range ownDeltas(evs, "") {
			if st := ev.State; st.Model != nil && *st.Model == onB && st.Config != nil {
				return
			}
		}
		t.Fatalf("no push moved the model to %s ahead of the reply:\n%s", onB, formatEvents(evs))
	}

	t.Run("the setter's own section", func(t *testing.T) {
		t.Setenv("CRAZE_FAKE_GROK_REPLY_ONLY", "1")
		s := startGrokScript(t, "grok-echo", false)
		awaitCatalog(t, s)
		fired := pushAheadOfReply(s, toB)
		out, err := s.SetConfig(context.Background(), "c-1/1", "reasoning_effort", "low", "")
		if err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		if !fired() {
			t.Fatal("the push never ran ahead of the reply")
		}
		if out.Value != "low" {
			t.Fatalf("SetConfig confirmed %q, want the installed low", out.Value)
		}
		snap := s.Snapshot()
		wantOnModel(t, snap, onA, wantCfg)
		evs := flushAll(s)
		wantThePushSaidB(t, evs)
		own := ownDeltas(evs, "c-1/1")
		if len(own) != 1 || own[0].State.Model == nil || *own[0].State.Model != onA || own[0].State.Config == nil {
			t.Fatalf("the setter's delta does not say the model its reply moved back to:\n%s", formatEvents(evs))
		}
		wantFoldMatchesSnapshot(t, evs, snap)
		s.mu.Lock()
		owed := s.modelUnannounced
		s.mu.Unlock()
		if owed {
			t.Fatal("the setter's delta said the model and the debt is still standing")
		}
	})

	for _, other := range []struct {
		name string
		run  func(s *session) error
	}{
		{"SetMode", func(s *session) error {
			_, err := s.SetMode(context.Background(), "c-1/2", "plan")
			return err
		}},
		{"SetTitle", func(s *session) error { return s.SetTitle("c-1/2", "renamed") }},
	} {
		t.Run(other.name+"'s section first", func(t *testing.T) {
			t.Setenv("CRAZE_FAKE_GROK_REPLY_ONLY", "1")
			s := startGrokScript(t, "grok-echo", false)
			awaitCatalog(t, s)
			fired := pushAheadOfReply(s, toB)
			// The first section to reach the barrier is SetConfig's, after its
			// reply's install; it waits there until the other setter is done.
			// Every later one — SetMode's own — goes straight through.
			var calls atomic.Int32
			parked, release := make(chan struct{}), make(chan struct{})
			s.beforeSetSection = func() {
				if calls.Add(1) == 1 {
					close(parked)
					<-release
				}
			}
			done := make(chan error, 1)
			go func() {
				_, err := s.SetConfig(context.Background(), "c-1/1", "reasoning_effort", "low", "")
				done <- err
			}()
			select {
			case <-parked:
			case <-time.After(10 * time.Second):
				t.Fatal("SetConfig never reached its section")
			}
			if !fired() {
				close(release)
				t.Fatal("the push never ran ahead of the reply")
			}
			if err := other.run(s); err != nil {
				close(release)
				t.Fatalf("%s: %v", other.name, err)
			}
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("SetConfig: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("SetConfig never came back")
			}
			snap := s.Snapshot()
			wantOnModel(t, snap, onA, wantCfg)
			evs := flushAll(s)
			wantThePushSaidB(t, evs)
			paid := ownDeltas(evs, "c-1/2")
			if len(paid) != 1 || paid[0].State.Model == nil || *paid[0].State.Model != onA {
				t.Fatalf("%s's delta, the first after the install, does not say the model:\n%s", other.name, formatEvents(evs))
			}
			wantFoldMatchesSnapshot(t, evs, snap)
		})
	}
}

// TestConfigPathRefused is the fallback's decision alone: -32601, or -32602
// whose data says the option is unknown, sends the change on to set_model
// (X1.3); a model refused — the unified build's "Invalid model value", grok
// 1.0.x's bare string "unknown model id" (X2) — and everything else is the
// caller's error.
func TestConfigPathRefused(t *testing.T) {
	data := func(s string) json.RawMessage { return json.RawMessage(s) }
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"-32601", &acp.RPCError{Code: acp.CodeMethodNotFound, Message: "Method not found"}, true},
		{"unknown option", &acp.RPCError{Code: acp.CodeInvalidParams, Message: "Invalid params",
			Data: data(`{"message":"Unknown model config option: model"}`)}, true},
		{"unknown option, wrapped", errors.Join(errors.New("ctx"), &acp.RPCError{Code: acp.CodeInvalidParams,
			Data: data(`{"message":"Unknown model config option: model"}`)}), true},
		{"invalid model", &acp.RPCError{Code: acp.CodeInvalidParams, Message: "Invalid params",
			Data: data(`{"message":"Invalid model value: nope"}`)}, false},
		{"grok's unknown model", &acp.RPCError{Code: acp.CodeInvalidParams, Message: "Invalid params",
			Data: data(`"unknown model id"`)}, false},
		{"-32602 with no data", &acp.RPCError{Code: acp.CodeInvalidParams, Message: "Invalid params"}, false},
		{"another code", &acp.RPCError{Code: -32000, Data: data(`{"message":"Unknown model config option: model"}`)}, false},
		{"not an RPC error", acp.ErrClosed, false},
		{"nil", nil, false},
	} {
		if got := configPathRefused(tc.err); got != tc.want {
			t.Errorf("%s: configPathRefused = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// grokModelOption is a model select over grok's fake models, on model.
func grokModelOption(model string) ConfigOption {
	return ConfigOption{
		ID: "model", Name: "Model", Category: "model", Type: "select", Current: model,
		SelectValues: []SelectValue{{Value: "composer-2.5", Name: "Composer 2.5"}, {Value: grokStartModel, Name: "Muse Spark 1.3"}},
	}
}

// grokEffortOption is a reasoning_effort select at effort.
func grokEffortOption(effort string) ConfigOption {
	return ConfigOption{
		ID: "reasoning_effort", Name: "Reasoning Effort", Category: "thought_level", Type: "select", Current: effort,
		SelectValues: []SelectValue{{Value: "low", Name: "Low"}, {Value: "high", Name: "High"}},
	}
}

// grokFastOption is the unified build's fast select at fast.
func grokFastOption(fast string) ConfigOption {
	return ConfigOption{
		ID: "fast", Name: "Speed", Type: "select", Current: fast,
		SelectValues: []SelectValue{{Value: "false", Name: "Standard"}, {Value: "true", Name: "Fast"}},
	}
}

// selectorCatalog is a catalog with two options of category "model": the model
// option, first, and review_model — omitted when review is "" — a second
// selector, naming a model for something other than the session's turns; then
// an effort select. No fake script advertises such a catalog, so the agent that
// answers with one is the test itself (newInProcess).
func selectorCatalog(model, review, effort string) []ConfigOption {
	cfg := []ConfigOption{grokModelOption(model)}
	if review != "" {
		sel := grokModelOption(review)
		sel.ID, sel.Name = "review_model", "Review model"
		cfg = append(cfg, sel)
	}
	return append(cfg, grokEffortOption(effort))
}

// inProcessOn is newInProcess on grok's dialect with the read loop wired as
// Start wires it, the session on model holding held. record, when set, sees
// every settings reply on its way into the install.
func inProcessOn(t *testing.T, model string, held []ConfigOption, record func(acp.SettingsReply)) (*inProcess, *session) {
	t.Helper()
	p := newInProcess(t, acp.DialectGrok, nil)
	s := p.s
	p.client.SetUpdateHandler(s.onUpdate)
	p.client.SetSettingsHandler(func(r acp.SettingsReply) error {
		if record != nil {
			record(r)
		}
		return s.onSettingsReply(r)
	})
	s.mu.Lock()
	s.snap.CurrentModel = model
	s.snap.Config = cloneConfig(held)
	s.mu.Unlock()
	return p, s
}

// setterAnswer is what a setter run off the test's goroutine came back with.
type setterAnswer struct {
	out SetOutcome
	err error
}

// runSetter runs set off the test's goroutine, which goes on to play the agent.
func runSetter(s *session, set func(*session) (SetOutcome, error)) <-chan setterAnswer {
	done := make(chan setterAnswer, 1)
	go func() {
		out, err := set(s)
		done <- setterAnswer{out, err}
	}()
	return done
}

// awaitSetter is the setter's answer, failing the test when it never comes.
func awaitSetter(t *testing.T, done <-chan setterAnswer) setterAnswer {
	t.Helper()
	select {
	case a := <-done:
		return a
	case <-time.After(5 * time.Second):
		t.Fatal("the setter never came back")
	}
	return setterAnswer{}
}

// TestASecondModelSelectorIsNotTheModel is astra r5 item 1: "the model option"
// is ONE option — the first of category "model" (ModelConfigOptionIn) —
// wherever a model change is recognised or applied. A write to any other
// model-category option is an ordinary option's: it is not sent as a model
// change (SetConfig), its reply is not installed as one (installReplyLocked),
// it confirms its own value rather than the model, and its delta carries no
// Model section. And a model change whose reply brings no catalog moves only
// the model option (withoutModelOptions): a second selector keeps its value.
//
// The agent is the test, over the in-process pipes on grok's dialect, so the
// order of every frame is the wire's own: the request is read, then the agent's
// push (when there is one) and the reply are written behind it, and the read
// loop applies them in that order. The session is on A, holding the case's
// catalog.
//
//   - "a push lists it, the reply is {}" is the review's schedule exactly: the
//     held catalog has no review_model, so SetConfig(review_model, B) goes out
//     unmarked; the agent's push installs model=A, review_model=B, effort=low
//     ahead of the reply; the reply is {}. Before the fix the held catalog then
//     listed review_model as a model-category option, so the reply was taken
//     for a model change to B: catalogOnModelLocked compared B with the model
//     option's A, withoutModelOptions moved BOTH selectors to B and dropped
//     effort, and the session announced B — while the agent's model option
//     still said A.
//   - "the reply carries it" is the same answer in the reply's own catalog.
//     Before the fix it was installed as a model change too: CurrentModel
//     stayed A only because adoption read the first option, and the write
//     confirmed the model (A) rather than its own value, with a Model section.
//   - "the held catalog lists it" is SetConfig's own decision: before the fix
//     it sent the write as a model change (SetModelOption), and the {} reply
//     moved the session to B and dropped effort.
//   - "a model change keeps it" is withoutModelOptions: SetModel(B) answered {}
//     moves the model option to B and leaves review_model on A. Before the fix
//     both read B.
func TestASecondModelSelectorIsNotTheModel(t *testing.T) {
	const onA, onB = grokStartModel, "composer-2.5"
	setReview := func(s *session) (SetOutcome, error) {
		return s.SetConfig(context.Background(), "c-1/1", "review_model", onB, "")
	}
	for _, tc := range []struct {
		name string
		held []ConfigOption
		set  func(*session) (SetOutcome, error)
		// wantID is the option the request must name on the wire; push, when
		// set, is written ahead of the reply; reply is its result.
		wantID string
		push   []ConfigOption
		reply  any
		// marked is whether the request is a model change; value, model and
		// cfg are what it confirms and the session then holds; deltaModel is
		// the Model section its delta carries, "" for none.
		marked            bool
		value, model, cfg string
		deltaModel        string
	}{
		{
			name: "a push lists it, the reply is {}", held: selectorCatalog(onA, "", "high"), set: setReview,
			wantID: "review_model", push: selectorCatalog(onA, onB, "low"), reply: map[string]any{},
			value: onB, model: onA, cfg: "model=muse-spark-1.3 review_model=composer-2.5 reasoning_effort=low",
		},
		{
			name: "the reply carries it", held: selectorCatalog(onA, "", "high"), set: setReview,
			wantID: "review_model", reply: map[string]any{"configOptions": wireOptions(selectorCatalog(onA, onB, "low"))},
			value: onB, model: onA, cfg: "model=muse-spark-1.3 review_model=composer-2.5 reasoning_effort=low",
		},
		{
			name: "the held catalog lists it", held: selectorCatalog(onA, onA, "high"), set: setReview,
			wantID: "review_model", reply: map[string]any{},
			value: onB, model: onA, cfg: "model=muse-spark-1.3 review_model=composer-2.5 reasoning_effort=high",
		},
		{
			name: "a model change keeps it", held: selectorCatalog(onA, onA, "high"),
			set: func(s *session) (SetOutcome, error) {
				return s.SetModel(context.Background(), "c-1/1", onB)
			},
			wantID: "model", reply: map[string]any{},
			marked: true, value: onB, model: onB, cfg: "model=composer-2.5 review_model=muse-spark-1.3", deltaModel: onB,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Each reply's marking recorded on its way into the install.
			var marked atomic.Bool
			p, s := inProcessOn(t, onA, tc.held, func(r acp.SettingsReply) { marked.Store(r.ModelChange) })
			done := runSetter(s, tc.set)
			req := p.expect(t, acp.MethodSessionSetConfig)
			var params acp.SetConfigParams
			if err := json.Unmarshal(req.Params, &params); err != nil || params.ConfigID != tc.wantID || params.Value != onB {
				t.Fatalf("craze wrote set_config_option %s (%v), want %s=%s", req.Params, err, tc.wantID, onB)
			}
			if tc.push != nil {
				n := configPushOf(tc.push)
				n.SessionID = "s1"
				p.notify(t, acp.MethodSessionUpdate, string(mustJSON(n)))
			}
			p.reply(t, req.ID, tc.reply)
			a := awaitSetter(t, done)

			if a.err != nil {
				t.Fatalf("the write answered %v", a.err)
			}
			if marked.Load() != tc.marked {
				t.Fatalf("the request's ModelChange is %v, want %v", marked.Load(), tc.marked)
			}
			if a.out.Value != tc.value {
				t.Fatalf("the write confirmed %q, want %q", a.out.Value, tc.value)
			}
			snap := s.Snapshot()
			wantOnModel(t, snap, tc.model, tc.cfg)
			evs := flushAll(s)
			own := ownDeltas(evs, "c-1/1")
			if len(own) != 1 || own[0].State.Config == nil {
				t.Fatalf("the write's deltas:\n%s", formatEvents(evs))
			}
			if got := cfgString(own[0].State.Config.Options); got != tc.cfg {
				t.Fatalf("the write's delta says the catalog is %s, want %s", got, tc.cfg)
			}
			switch m := own[0].State.Model; {
			case tc.deltaModel == "" && m != nil:
				t.Fatalf("the write's delta carries the Model section %q: a second selector's write is not a model change", *m)
			case tc.deltaModel != "" && (m == nil || *m != tc.deltaModel):
				t.Fatalf("the write's delta does not say the model it moved to:\n%s", formatEvents(evs))
			}
		})
	}
}

// TestTheSetModelFallbackDropsThePreviousModelsOptions is panel astra 3: when
// the model moves by session/set_model — no model option advertised, or the
// agent refusing the config path as an unknown option — the reply carries no
// catalog, and what the session holds are the PREVIOUS model's options. They
// are dropped, the model option kept (moved), rather than offered for a model
// that may not have them, and the next catalog the agent sends brings the new
// model's back. A model the agent refuses is refused on either path: nothing
// changes and nothing is published.
//
// grok reaches set_model wherever it advertises no model option: a unified
// session that has not advertised one yet (grok-modellate), a session restored
// by grok-load, whose result carries no catalog, and grok 1.0.x (grok-legacy),
// which never had one. No grok build refuses the config path
// for its model option — the unified build moves the model or answers "Invalid
// model value" — so that case, and a set_config_option of the model answered
// {}, are played by the test over the in-process pipes: changeModel's fallback
// is craze's own, whatever agent is behind it.
func TestTheSetModelFallbackDropsThePreviousModelsOptions(t *testing.T) {
	const onA, onB = grokStartModel, "composer-2.5"
	t.Run("the config path refused", func(t *testing.T) {
		p, s := inProcessOn(t, onA, []ConfigOption{grokModelOption(onA), grokEffortOption("high")}, nil)
		done := runSetter(s, func(s *session) (SetOutcome, error) {
			return s.SetModel(context.Background(), "c-1/1", onB)
		})
		req := p.expect(t, acp.MethodSessionSetConfig)
		var params acp.SetConfigParams
		if err := json.Unmarshal(req.Params, &params); err != nil || params.ConfigID != "model" || params.Value != onB {
			t.Fatalf("craze wrote set_config_option %s (%v), want model=%s", req.Params, err, onB)
		}
		if err := p.enc.WriteMessage(&acp.Message{ID: req.ID, Error: &acp.RPCError{
			Code: acp.CodeInvalidParams, Message: "Invalid params", Data: json.RawMessage(`{"message":"Unknown model config option: model"}`),
		}}); err != nil {
			t.Fatal(err)
		}
		req = p.expect(t, acp.MethodSessionSetModel)
		var mp acp.SetModelParams
		if err := json.Unmarshal(req.Params, &mp); err != nil || mp.ModelID != onB {
			t.Fatalf("craze wrote set_model %s (%v), want %s", req.Params, err, onB)
		}
		p.reply(t, req.ID, map[string]any{})
		a := awaitSetter(t, done)
		if a.err != nil || a.out.Value != onB {
			t.Fatalf("SetModel = (%+v, %v)", a.out, a.err)
		}
		// The model option survives, moved to the model set_model moved to, so
		// the Model and the Config section of the one delta agree.
		wantOnModel(t, s.Snapshot(), onB, "model=composer-2.5")
		evs := flushAll(s)
		if len(evs) != 1 || evs[0].State == nil || evs[0].State.Model == nil || evs[0].State.Config == nil {
			t.Fatalf("the fallback published:\n%s", formatEvents(evs))
		}
		if got := cfgString(evs[0].State.Config.Options); got != "model=composer-2.5" {
			t.Fatalf("the fallback's delta carries %s", got)
		}
		// The next catalog the agent answers is composer-2.5's, fast and all.
		done = runSetter(s, func(s *session) (SetOutcome, error) {
			return s.SetConfig(context.Background(), "c-1/2", "fast", "true", "")
		})
		req = p.expect(t, acp.MethodSessionSetConfig)
		p.reply(t, req.ID, map[string]any{"configOptions": wireOptions([]ConfigOption{grokModelOption(onB), grokFastOption("true")})})
		if a := awaitSetter(t, done); a.err != nil {
			t.Fatalf("SetConfig: %v", a.err)
		}
		wantOnModel(t, s.Snapshot(), onB, "model=composer-2.5 fast=true")
	})
	// No model option: grok-modellate's fresh session holds muse-spark-1.3's
	// effort and no model option, and answers set_model with {}. The catalog is
	// judged by CurrentModel alone, so the effort, muse-spark-1.3's, is dropped
	// rather than shown against composer-2.5.
	t.Run("no model option", func(t *testing.T) {
		s := startGrokScript(t, "grok-modellate", false)
		settle(t, s)
		if ModelConfigOption(s.Snapshot()) != nil {
			t.Fatal("grok-modellate's session/new advertised a model option")
		}
		wantOnModel(t, s.Snapshot(), onA, "reasoning_effort=high")
		out, err := s.SetModel(context.Background(), "c-1/1", onB)
		if err != nil || out.Value != onB {
			t.Fatalf("SetModel = (%+v, %v)", out, err)
		}
		wantOnModel(t, s.Snapshot(), onB, "")
		// No option to read the model from: the marker is what keeps a first
		// model option carrying muse-spark-1.3 from rolling this back (r27
		// finding 2).
		s.mu.Lock()
		armed := s.modelBeforeSet[onA]
		s.mu.Unlock()
		if !armed {
			t.Fatal("a set_model with no model option armed no marker")
		}
	})
	// The next catalog brings composer-2.5's own options back. grok-modellate's
	// set_model does not move the fake's state, so this half runs on a session
	// grok-load restored, whose set_model does (and whose catalog is empty, so
	// it shows nothing of the drop itself: the subtest above does).
	t.Run("no model option, the next catalog", func(t *testing.T) {
		s := newLoadSession(t, "grok-load", nil)
		if err := s.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		flushAll(s)
		if ModelConfigOption(s.Snapshot()) != nil {
			t.Fatal("grok-load's result advertised a model option")
		}
		out, err := s.SetModel(context.Background(), "c-1/1", onB)
		if err != nil || out.Value != onB {
			t.Fatalf("SetModel = (%+v, %v)", out, err)
		}
		wantOnModel(t, s.Snapshot(), onB, "")
		if _, err := s.SetConfig(context.Background(), "c-1/2", "fast", "true", ""); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		wantOnModel(t, s.Snapshot(), onB, "model=composer-2.5 fast=true")
	})
	// A change to the model the session is already on brought no catalog
	// because it needed none: what the session holds is that model's, and
	// nothing is dropped — by set_model with no model option to go by
	// (grok-legacy), or by the one call answered {} (the test as the agent).
	t.Run("the model it is already on, over grok-legacy", func(t *testing.T) {
		s := startGrokScript(t, "grok-legacy", false)
		settle(t, s)
		if _, err := s.SetModel(context.Background(), "c-1/1", "grok-4.6"); err != nil {
			t.Fatalf("SetModel: %v", err)
		}
		wantOnModel(t, s.Snapshot(), "grok-4.6", "reasoning_effort=high")
	})
	t.Run("the model it is already on, the one call answered {}", func(t *testing.T) {
		p, s := inProcessOn(t, onA, []ConfigOption{grokModelOption(onA), grokEffortOption("high")}, nil)
		done := runSetter(s, func(s *session) (SetOutcome, error) {
			return s.SetModel(context.Background(), "c-1/1", onA)
		})
		req := p.expect(t, acp.MethodSessionSetConfig)
		p.reply(t, req.ID, map[string]any{})
		if a := awaitSetter(t, done); a.err != nil {
			t.Fatalf("SetModel: %v", a.err)
		}
		wantOnModel(t, s.Snapshot(), onA, "model=muse-spark-1.3 reasoning_effort=high")
	})
	// grok-echo refuses an unknown model on the config path, a session grok-load
	// restored on set_model.
	for _, script := range []string{"grok-echo", "grok-load"} {
		t.Run("a refused model on "+script, func(t *testing.T) {
			var s *session
			if script == "grok-load" {
				s = newLoadSession(t, script, nil)
				if err := s.Start(t.Context()); err != nil {
					t.Fatal(err)
				}
				flushAll(s)
			} else {
				s = startGrokScript(t, script, false)
				settle(t, s)
			}
			before := s.Snapshot()
			_, err := s.SetModel(context.Background(), "c-1/1", "no-such-model")
			var rpcErr *acp.RPCError
			if !errors.As(err, &rpcErr) || !strings.HasPrefix(rpcErr.DataMessage(), "Invalid model value") {
				t.Fatalf("an unknown model answered %v, want the agent's refusal", err)
			}
			wantOnModel(t, s.Snapshot(), before.CurrentModel, cfgString(before.Config))
			if evs := flushAll(s); len(evs) != 0 {
				t.Fatalf("a refused model published:\n%s", formatEvents(evs))
			}
		})
	}
}

// replaceLastMember is a reply's configOptions with its last member replaced
// by member. It runs on the read loop, so it reports nothing: a raw it cannot
// read is returned as it is, and the case then fails on what it asserts.
func replaceLastMember(raw json.RawMessage, member string) json.RawMessage {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return raw
	}
	items[len(items)-1] = json.RawMessage(member)
	out, err := json.Marshal(items)
	if err != nil {
		return raw
	}
	return out
}

// TestAMalformedReplyInstallsNothing is astra r2 item 7 at the session: a
// settings reply whose catalog holds a member that is not an option is an
// error, and nothing of it is installed — plan 025 design 1's "malformed is an
// error" for the members of the array as well as for the array itself.
//
// The reply is grok-echo's own (under CRAZE_FAKE_GROK_REPLY_ONLY, so nothing
// is pushed behind it), with its last member — reasoning_effort on
// muse-spark-1.3, fast on composer-2.5 — replaced by the review's
// `{"id":"fast","name":7}` on the read loop before the session sees it. Before
// the fix the tolerant parse dropped that member and installed the rest:
// SetConfig published a catalog without the option it set and answered
// ErrOptionGone, and SetModel switched with fast missing. Now both answer the
// error, the snapshot is exactly as it was, nothing is published, and a model
// change does not go on to set_model — the agent took the change, and a second
// one would be a write craze did not mean.
func TestAMalformedReplyInstallsNothing(t *testing.T) {
	const bad = `{"id":"fast","name":7}`
	for _, tc := range []struct {
		name string
		set  func(s *session) (SetOutcome, error)
	}{
		{"an option", func(s *session) (SetOutcome, error) {
			return s.SetConfig(context.Background(), "c-1/1", "reasoning_effort", "low", "")
		}},
		{"a model change", func(s *session) (SetOutcome, error) {
			return s.SetModel(context.Background(), "c-1/1", "composer-2.5")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CRAZE_FAKE_GROK_REPLY_ONLY", "1")
			s := startGrokScript(t, "grok-echo", false)
			settle(t, s)
			s.client.SetSettingsHandler(func(r acp.SettingsReply) error {
				r.Catalog.Options = replaceLastMember(r.Catalog.Options, bad)
				return s.onSettingsReply(r)
			})
			before := s.Snapshot()
			out, err := tc.set(s)
			if !errors.Is(err, acp.ErrBadCatalog) {
				t.Fatalf("a reply with a malformed member answered (%+v, %v), want acp.ErrBadCatalog", out, err)
			}
			if out.Ticket != nil {
				t.Fatal("a refused reply came with a ticket")
			}
			wantOnModel(t, s.Snapshot(), before.CurrentModel, cfgString(before.Config))
			if evs := flushAll(s); len(evs) != 0 {
				t.Fatalf("a refused reply published:\n%s", formatEvents(evs))
			}
			s.mu.Lock()
			owed, markers := s.modelUnannounced, len(s.modelBeforeSet)
			s.mu.Unlock()
			if owed || markers != 0 {
				t.Fatalf("a refused reply left owed=%v and %d markers", owed, markers)
			}
		})
	}
}

// TestAReplysCatalogIsAllOrNothing is the line astra r2 item 7 draws, at the
// parser: a settings reply's member is malformed exactly when parseConfigOption
// cannot read it — not an object, a text field of another JSON type, no id —
// and one such member makes the whole reply ErrBadCatalog. Everything that
// parser reads is kept, the kinds craze draws no control for included, so
// nothing well-formed is refused. The push path's parse is unchanged: it skips
// the member and keeps the rest.
func TestAReplysCatalogIsAllOrNothing(t *testing.T) {
	const good = `{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"high",` +
		`"options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}`
	for _, tc := range []struct{ name, member string }{
		{"a number", `7`},
		{"a string", `"fast"`},
		{"a boolean", `true`},
		{"a list", `[]`},
		{"null", `null`},
		{"no id", `{"name":"Fast","currentValue":"true"}`},
		{"an empty id", `{"id":"","currentValue":"true"}`},
		{"an id that is not text", `{"id":7}`},
		{"a name that is not text", `{"id":"fast","name":7}`},
		{"a category that is not text", `{"id":"fast","category":["model_config"]}`},
		{"a type that is not text", `{"id":"fast","type":{"kind":"select"}}`},
	} {
		raw := json.RawMessage("[" + good + "," + tc.member + "]")
		if got, err := parseReplyConfigOptions(raw); !errors.Is(err, acp.ErrBadCatalog) {
			t.Errorf("%s: a reply parsed as %s, %v; want acp.ErrBadCatalog", tc.name, cfgString(got), err)
		}
		if got := cfgString(parseConfigOptions(raw)); got != "effort=high" {
			t.Errorf("%s: the push path read %q, want the member skipped and the rest kept", tc.name, got)
		}
	}
	for _, tc := range []struct{ name, member, want string }{
		{"a type craze draws nothing for", `{"id":"note","type":"text","currentValue":"hi"}`, "effort=high note=hi"},
		{"an unknown field", `{"id":"fast","type":"select","currentValue":"true","extra":{"x":1}}`, "effort=high fast=true"},
		{"a currentValue that is no scalar", `{"id":"fast","currentValue":{"on":true}}`, "effort=high fast="},
		{"a value list that is not a list", `{"id":"fast","currentValue":"true","options":"on/off"}`, "effort=high fast=true"},
		{"an unreadable value in the list", `{"id":"fast","currentValue":"true","options":[7,{"value":"true","name":"On"}]}`,
			"effort=high fast=true"},
		{"a boolean option", `{"id":"fast","type":"boolean","currentValue":true}`, "effort=high fast=true"},
	} {
		raw := json.RawMessage("[" + good + "," + tc.member + "]")
		got, err := parseReplyConfigOptions(raw)
		if err != nil || cfgString(got) != tc.want {
			t.Errorf("%s: a reply parsed as (%s, %v), want %s", tc.name, cfgString(got), err, tc.want)
		}
		if push := parseConfigOptions(raw); !reflect.DeepEqual(push, got) {
			t.Errorf("%s: the two parses disagree on a well-formed catalog: %+v vs %+v", tc.name, push, got)
		}
	}
	if got, err := parseReplyConfigOptions(json.RawMessage(`[]`)); err != nil || len(got) != 0 {
		t.Errorf("the empty list parsed as (%+v, %v): it is a catalog, and it clears", got, err)
	}
}

// TestAnOptionBoundToAModelTheAgentLeftIsNeverSent is astra r2 item 3 at the
// session: the binding goes down with the change and is checked under the
// session's lock at the last moment before the write, so a model the agent
// moved on its own — after the engine's worker looked — refuses it there.
//
// The schedule, forced by the fake's wire (CRAZE_FAKE_GROK_PUSH=model-after)
// and the push gate:
//
//  1. SetModel(composer-2.5) on grok-echo is answered with composer-2.5's
//     catalog, and right behind the reply the agent moves on its own to the
//     next model, gpt-6.2-sol, and pushes that catalog. The case waits until
//     the push has been applied: the read loop has told the session.
//  2. SetConfig(fast, true) bound to composer-2.5 — chosen from its catalog,
//     and what the worker would have let through had it looked before step
//     1's push landed. Both models have a fast toggle that takes "true", so
//     nothing but the binding can refuse it.
//  3. The session's check finds gpt-6.2-sol: ErrStaleModel. Nothing is
//     written — the agent's gpt-6.2-sol keeps fast off — and nothing is
//     published.
//
// Before the fix the binding stopped at the worker, the write went out, and
// gpt-6.2-sol's fast was turned on by a choice made for composer-2.5.
func TestAnOptionBoundToAModelTheAgentLeftIsNeverSent(t *testing.T) {
	t.Setenv("CRAZE_FAKE_GROK_PUSH", "model-after")
	s := startGrokScript(t, "grok-echo", false)
	settle(t, s)
	g := gatePushes(t, s, false)
	if _, err := s.SetModel(context.Background(), "c-1/1", "composer-2.5"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	g.awaitApplied(t)
	moved := s.Snapshot()
	wantOnModel(t, moved, "gpt-6.2-sol", grokSol)
	flushAll(s)

	out, err := s.SetConfig(context.Background(), "c-1/2", "fast", "true", "composer-2.5")
	if !errors.Is(err, ErrStaleModel) {
		t.Fatalf("an option bound to composer-2.5, set on gpt-6.2-sol, answered (%+v, %v), want ErrStaleModel", out, err)
	}
	wantOnModel(t, s.Snapshot(), "gpt-6.2-sol", cfgString(moved.Config))
	if evs := flushAll(s); len(evs) != 0 {
		t.Fatalf("a refused option published:\n%s", formatEvents(evs))
	}
	if got := grokProviderCatalog(t, s); got != grokSol {
		t.Fatalf("the refused option reached the agent, which holds %s", got)
	}
	// Bound to the model the session is on, the same change is sent and lands.
	if _, err := s.SetConfig(context.Background(), "c-1/3", "fast", "true", "gpt-6.2-sol"); err != nil {
		t.Fatalf("the option bound to the current model: %v", err)
	}
	wantOnModel(t, s.Snapshot(), "gpt-6.2-sol", strings.Replace(grokSol, "fast=false", "fast=true", 1))
}
