package agent

import (
	"context"
	"slices"
	"testing"
)

// The unified grok build (plan 060 § B), against the fake's grok- scripts: a
// per-model catalog whose effort and fast come and go with the model
// (cmd/craze-fake-agent/grok.go). The session starts on muse-spark-1.3, effort
// minimal…max and no fast; gpt-6.2-sol has effort low…max and fast;
// composer-2.5 fast alone; kimi-k3 effort low/high/max alone.

// grokSettingsSession is startSettingsSession on the grok provider.
func grokSettingsSession(t *testing.T, script string, opts Options) *session {
	t.Helper()
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("GROK_CODE_XAI_API_KEY", "")
	grok := GrokProvider()
	opts.Provider = &grok
	opts.Force = true
	s, _ := startSettingsSession(t, script, opts)
	return s
}

// effortValuesOf is the snapshot's effort select's values, nil with none.
func effortValuesOf(snap Snapshot) []string {
	opt := EffortOption(snap)
	if opt == nil {
		return nil
	}
	out := make([]string, 0, len(opt.SelectValues))
	for _, v := range opt.SelectValues {
		out = append(out, v.Value)
	}
	return out
}

// TestGrokFastFollowsTheModel (B-1): the fast toggle is the current model's —
// absent on the start model, present on gpt-6.2-sol, kept on composer-2.5
// (which drops the effort), gone again on muse — and setting it sends
// set_config_option fast. The negative control is the start model itself,
// which offers no fast at all.
func TestGrokFastFollowsTheModel(t *testing.T) {
	calls := dumpCalls(t)
	s := grokSettingsSession(t, "grok-echo", Options{})
	ctx := context.Background()
	snap := s.Snapshot()
	if FastOption(snap) != nil {
		t.Fatalf("muse-spark-1.3 offers no fast: %s", cfgString(snap.Config))
	}
	if got := effortValuesOf(snap); !slices.Equal(got, []string{"minimal", "low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("muse's efforts %q", got)
	}
	if _, err := s.SetConfig(ctx, "", "model", "gpt-6.2-sol", ""); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	if fast := FastOption(snap); snap.CurrentModel != "gpt-6.2-sol" || fast == nil || fast.Current != "false" {
		t.Fatalf("on gpt-6.2-sol: model %q, %s", snap.CurrentModel, cfgString(snap.Config))
	}
	if got := effortValuesOf(snap); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("sol's efforts %q", got)
	}
	if _, err := s.SetConfig(ctx, "", "fast", "true", ""); err != nil {
		t.Fatal(err)
	}
	if !FastOn(s.Snapshot()) {
		t.Fatalf("fast did not land: %s", cfgString(s.Snapshot().Config))
	}
	if _, err := s.SetConfig(ctx, "", "model", "composer-2.5", ""); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	if EffortOption(snap) != nil || FastOption(snap) == nil {
		t.Fatalf("composer-2.5 has fast and no effort: %s", cfgString(snap.Config))
	}
	if _, err := s.SetConfig(ctx, "", "model", "muse-spark-1.3", ""); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	if FastOption(snap) != nil || EffortOption(snap) == nil {
		t.Fatalf("muse-spark-1.3 drops fast: %s", cfgString(snap.Config))
	}
	want := []string{"model=gpt-6.2-sol", "fast=true", "model=composer-2.5", "model=muse-spark-1.3"}
	if got := sets(calls()); !slices.Equal(got, want) {
		t.Fatalf("the sets %q, want %q", got, want)
	}
	wantFoldMatchesSnapshot(t, flushAll(s), s.Snapshot())
}

// TestGrokStartSettingsFollowTheModel (B-1, B-4): --fast and --effort are
// chosen against the catalog --model left, which on grok is read off the set's
// own reply: --model gpt-6.2-sol --fast from the start model, which has no
// fast, starts with it on. --fast on a model without it is the existing note
// (fast_unmatched), the negative control; --effort none, a level muse does
// not list, is effort_unmatched with its reason still spelled "none".
//
// The reply-only cases (CRAZE_FAKE_GROK_REPLY_ONLY) push no
// config_option_update, so the destination model's fast is in the model
// switch's reply and nowhere else: --fast still lands only if the start reads
// the reply. The fast-on cases (CRAZE_FAKE_GROK_FAST=true) start every fast
// model with fast on, so --no-fast has a "false" to write, and --fast, already
// on, writes nothing.
func TestGrokStartSettingsFollowTheModel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opts   Options
		sent   []string
		model  string
		effort string
		fast   string
		kind   string // the one diag kind noted, "" for none
		reason string // effort_unmatched's reason
		env    []string
	}{
		{"--model sol --fast", Options{Model: "gpt-6.2-sol", Fast: boolPtr(true)}, []string{"model=gpt-6.2-sol", "fast=true"}, "gpt-6.2-sol", "high", "true", "", "", nil},
		{"--model sol --effort max --fast", Options{Model: "gpt-6.2-sol", Effort: "max", Fast: boolPtr(true)}, []string{"model=gpt-6.2-sol", "reasoning_effort=max", "fast=true"}, "gpt-6.2-sol", "max", "true", "", "", nil},
		{"--model sol --no-fast, already off", Options{Model: "gpt-6.2-sol", Fast: boolPtr(false)}, []string{"model=gpt-6.2-sol"}, "gpt-6.2-sol", "high", "false", "", "", nil},
		{"--fast on the start model", Options{Fast: boolPtr(true)}, nil, "muse-spark-1.3", "high", "", diagFastUnmatched, "", nil},
		{"--model composer --fast --effort high", Options{Model: "composer-2.5", Effort: "high", Fast: boolPtr(true)}, []string{"model=composer-2.5", "fast=true"}, "composer-2.5", "", "true", diagEffortUnmatched, effortUnoffered, nil},
		{"--model kimi --effort max", Options{Model: "kimi-k3", Effort: "max"}, []string{"model=kimi-k3", "reasoning_effort=max"}, "kimi-k3", "max", "", "", "", nil},
		{"--effort none, unlisted", Options{Effort: "none"}, nil, "muse-spark-1.3", "high", "", diagEffortUnmatched, "none", nil},
		{"--effort minimal", Options{Effort: "minimal"}, []string{"reasoning_effort=minimal"}, "muse-spark-1.3", "minimal", "", "", "", nil},
		{"--model sol --fast, the reply alone", Options{Model: "gpt-6.2-sol", Fast: boolPtr(true)}, []string{"model=gpt-6.2-sol", "fast=true"}, "gpt-6.2-sol", "high", "true", "", "", []string{"CRAZE_FAKE_GROK_REPLY_ONLY", "1"}},
		{"--model sol --no-fast, fast on", Options{Model: "gpt-6.2-sol", Fast: boolPtr(false)}, []string{"model=gpt-6.2-sol", "fast=false"}, "gpt-6.2-sol", "high", "false", "", "", []string{"CRAZE_FAKE_GROK_FAST", "true"}},
		{"--model sol --no-fast, fast on, the reply alone", Options{Model: "gpt-6.2-sol", Fast: boolPtr(false)}, []string{"model=gpt-6.2-sol", "fast=false"}, "gpt-6.2-sol", "high", "false", "", "", []string{"CRAZE_FAKE_GROK_FAST", "true", "CRAZE_FAKE_GROK_REPLY_ONLY", "1"}},
		{"--model sol --fast, already on", Options{Model: "gpt-6.2-sol", Fast: boolPtr(true)}, []string{"model=gpt-6.2-sol"}, "gpt-6.2-sol", "high", "true", "", "", []string{"CRAZE_FAKE_GROK_FAST", "true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i+1 < len(tc.env); i += 2 {
				t.Setenv(tc.env[i], tc.env[i+1])
			}
			calls := dumpCalls(t)
			s := grokSettingsSession(t, "grok-echo", tc.opts)
			if got := sets(calls()); !slices.Equal(got, tc.sent) {
				t.Fatalf("sent %q, want %q", got, tc.sent)
			}
			snap := s.Snapshot()
			if snap.CurrentModel != tc.model || optCurrent(snap, "reasoning_effort") != tc.effort || optCurrent(snap, "fast") != tc.fast {
				t.Fatalf("the session starts on %q at %s", snap.CurrentModel, cfgString(snap.Config))
			}
			wantFoldMatchesSnapshot(t, flushAll(s), snap)
			w := journalOf(t, s.log)
			closeJournaled(t, s, w)
			lines := fileLines(t, w)
			for _, kind := range []string{diagEffortUnmatched, diagFastUnmatched, diagSettingRefused} {
				want := 0
				if kind == tc.kind {
					want = 1
				}
				notes := diags(lines, kind)
				if len(notes) != want {
					t.Fatalf("%d %s notes, want %d", len(notes), kind, want)
				}
				if kind == diagEffortUnmatched && want == 1 && notes[0]["reason"] != tc.reason {
					t.Fatalf("effort_unmatched reason %v, want %q", notes[0]["reason"], tc.reason)
				}
			}
		})
	}
}

// TestEffortNoMatchIsSpelledNone (B-4): the reason's journal spelling is
// unchanged by the rename, and a level named none is matched like any other.
func TestEffortNoMatchIsSpelledNone(t *testing.T) {
	if effortNoMatch != "none" {
		t.Fatalf("effortNoMatch is %q; the journal's reason is \"none\"", effortNoMatch)
	}
	opt := &ConfigOption{ID: "reasoning_effort", SelectValues: []SelectValue{{Value: "none", Name: "None"}, {Value: "low", Name: "Low"}}}
	if value, why := effortValue(opt, "none"); value != "none" || why != "" {
		t.Fatalf("--effort none against a none level: %q, %q", value, why)
	}
}

// TestGrokFastCarriesAcrossASwitch (plan 060 smoke-1, live grok 2.0.13): fast
// is the grok session's, not the model's, so a model with fast arrives with
// whatever fast was last set to, and effort lands on the new model's default.
// --model composer-2.5 --fast starts with fast on; a switch to gpt-6.2-sol
// arrives fast "true" and effort high, which craze takes from the switch
// itself — the snapshot and the fold say fast — and no second fast is ever
// written. The control is a fresh session's gpt-6.2-sol, which starts fast
// "false"; its effort max does not survive a switch either.
func TestGrokFastCarriesAcrossASwitch(t *testing.T) {
	calls := dumpCalls(t)
	s := grokSettingsSession(t, "grok-echo", Options{Model: "composer-2.5", Fast: boolPtr(true)})
	if !FastOn(s.Snapshot()) {
		t.Fatalf("--model composer-2.5 --fast: %s", cfgString(s.Snapshot().Config))
	}
	if _, err := s.SetConfig(context.Background(), "", "model", "gpt-6.2-sol", ""); err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if snap.CurrentModel != "gpt-6.2-sol" || optCurrent(snap, "fast") != "true" || optCurrent(snap, "reasoning_effort") != "high" {
		t.Fatalf("the switch to gpt-6.2-sol: model %q at %s, want fast carried and effort high", snap.CurrentModel, cfgString(snap.Config))
	}
	if want := []string{"model=composer-2.5", "fast=true", "model=gpt-6.2-sol"}; !slices.Equal(sets(calls()), want) {
		t.Fatalf("the sets %q, want %q", sets(calls()), want)
	}
	wantFoldMatchesSnapshot(t, flushAll(s), snap)

	fresh := grokSettingsSession(t, "grok-echo", Options{Model: "gpt-6.2-sol"})
	if got := optCurrent(fresh.Snapshot(), "fast"); got != "false" {
		t.Fatalf("a fresh session's gpt-6.2-sol starts fast %q", got)
	}
	// Effort does not carry: max on gpt-6.2-sol, then a switch to a model that
	// offers max too, lands on that model's default.
	if _, err := fresh.SetConfig(context.Background(), "", "reasoning_effort", "max", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.SetConfig(context.Background(), "", "model", "muse-spark-1.3", ""); err != nil {
		t.Fatal(err)
	}
	if got := optCurrent(fresh.Snapshot(), "reasoning_effort"); got != "high" {
		t.Fatalf("max on gpt-6.2-sol, then muse-spark-1.3: effort %q, want its default high", got)
	}
}

// The grok catalogs TestAGrokReplysCatalogIsOrderedWithPushesAtTheBoundary
// moves between, as cfgString has them.
const (
	grokComposer     = "model=composer-2.5 fast=false"
	grokComposerFast = "model=composer-2.5 fast=true"
	grokSol          = "model=gpt-6.2-sol reasoning_effort=high fast=false"
)

// grokProviderCatalog is providerCatalog on grok, which has no mode option to
// probe with: a set of fast to the value it holds, whose reply is the agent's
// whole list. The last thing a case does.
func grokProviderCatalog(t *testing.T, s *session) string {
	t.Helper()
	fast := FastOption(s.Snapshot())
	if fast == nil {
		t.Fatal("the probe needs a model with fast")
	}
	cat, err := s.client.SetConfig(context.Background(), "fast", fast.Current)
	if err != nil {
		t.Fatalf("the probe: %v", err)
	}
	if !cat.Present {
		t.Fatal("the probe's reply carried no catalog")
	}
	return cfgString(parseConfigOptions(cat.Options))
}

// TestAGrokReplysCatalogIsOrderedWithPushesAtTheBoundary is
// TestAReplysCatalogIsOrderedWithPushesAtTheBoundary over grok's dialect
// (plan 060 C2): a settings reply and an agent push that both carry a
// catalog are applied in wire order, whichever order two goroutines take
// s.mu in. CRAZE_FAKE_GROK_PUSH fixes the wire — a push just ahead of the
// reply, or behind it moving fast, or behind it moving the model — and the
// setter's section is put on either side of a push behind the reply. The
// later of the two always wins on the agent, the snapshot, the folded deltas
// and the chips, an older reply never overwriting a different, newer push.
func TestAGrokReplysCatalogIsOrderedWithPushesAtTheBoundary(t *testing.T) {
	const (
		wire         = "the wire's order"
		sectionFirst = "the setter's section, then the push"
		pushFirst    = "the push, then the setter's section"
	)
	for _, tc := range []struct {
		push, order string
		value       string // SetOutcome.Value
		model, cfg  string // where everything ends
		own         string // the catalog the setter's own delta carries
		chips       string
	}{
		{"before", wire, "composer-2.5", "composer-2.5", grokComposer, grokComposer, ""},
		{"after", sectionFirst, "composer-2.5", "composer-2.5", grokComposerFast, grokComposer, "fast"},
		{"after", pushFirst, "composer-2.5", "composer-2.5", grokComposerFast, grokComposerFast, "fast"},
		{"model-after", sectionFirst, "composer-2.5", "gpt-6.2-sol", grokSol, grokComposer, "high"},
		{"model-after", pushFirst, "gpt-6.2-sol", "gpt-6.2-sol", grokSol, grokSol, "high"},
	} {
		t.Run(tc.push+"/"+tc.order, func(t *testing.T) {
			t.Setenv("CRAZE_FAKE_GROK_PUSH", tc.push)
			s := startGrokScript(t, "grok-echo", false)
			awaitCatalog(t, s)
			var g *pushGate
			switch tc.order {
			case sectionFirst:
				g = gatePushes(t, s, true)
			case pushFirst:
				g = gatePushes(t, s, false)
				s.beforeSetSection = func() { g.awaitApplied(t) }
			}
			out, err := s.SetModel(context.Background(), "c-1/1", "composer-2.5")
			if err != nil {
				t.Fatalf("SetModel: %v", err)
			}
			if tc.order == sectionFirst {
				g.release()
				g.awaitApplied(t)
			}
			if out.Value != tc.value {
				t.Fatalf("SetModel confirmed %q, want %q", out.Value, tc.value)
			}
			snap := s.Snapshot()
			wantOnModel(t, snap, tc.model, tc.cfg)
			evs := flushAll(s)
			wantFoldMatchesSnapshot(t, evs, snap)
			wantModelAndConfigAgree(t, evs)
			own := ownDeltas(evs, "c-1/1")
			if len(own) != 1 || own[0].State.Model == nil || own[0].State.Config == nil {
				t.Fatalf("the setter published %d deltas, want one carrying both sections:\n%s", len(own), formatEvents(evs))
			}
			if got := cfgString(own[0].State.Config.Options); got != tc.own {
				t.Fatalf("the setter's delta carries\n  %s\nwant\n  %s", got, tc.own)
			}
			f := foldDeltas(evs)
			folded := Snapshot{Provider: GrokProvider().Info(), CurrentModel: f.Model, Config: f.Config}
			if got := chipText(folded); got != tc.chips {
				t.Fatalf("the chips over the folded state read %q, want %q", got, tc.chips)
			}
			if got := chipText(snap); got != tc.chips {
				t.Fatalf("the chips over the snapshot read %q, want %q", got, tc.chips)
			}
			if got := grokProviderCatalog(t, s); got != tc.cfg {
				t.Fatalf("the agent holds\n  %s\nand the session ended on\n  %s", got, tc.cfg)
			}
		})
	}
}

// wantModelAndConfigAgree fails at the first event of evs after which the
// fold's model and its config's model option name different models: a client
// folding the stream there would show one model with another's settings.
func wantModelAndConfigAgree(t *testing.T, evs []Event) {
	t.Helper()
	for i := range evs {
		f := foldDeltas(evs[:i+1])
		opt := ModelConfigOptionIn(f.Config)
		if opt != nil && opt.Current != f.Model {
			t.Fatalf("after event %d the fold is on model %q with %q's config:\n%s", i, f.Model, opt.Current, formatEvents(evs[:i+1]))
		}
	}
}

// TestAGrokPushAheadOfTheSettersSectionSaysTheModel (review of C2, item 3):
// grok answers a model set with the new model's catalog and then pushes the
// same list. The reply's install moves the model and leaves it unannounced
// for the setter's section; a push applied before that section runs publishes
// a config delta of its own, which must say the model too, or a client
// folding the stream sits on muse-spark-1.3 with composer-2.5's options until
// the setter's delta. The setter is parked at its barrier until the push has
// been applied, and the events published by then are folded before it is let
// go; the final state is the one the session always ended on.
func TestAGrokPushAheadOfTheSettersSectionSaysTheModel(t *testing.T) {
	s := startGrokScript(t, "grok-echo", false)
	awaitCatalog(t, s)
	if got := s.Snapshot().CurrentModel; got != grokStartModel {
		t.Fatalf("the session started on %q", got)
	}
	g := gatePushes(t, s, false)
	var early []Event
	s.beforeSetSection = func() {
		g.awaitApplied(t)
		early = flushAll(s)
	}
	out, err := s.SetModel(context.Background(), "c-1/1", "composer-2.5")
	if err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	// Before the setter's section: the push's own delta, and nothing of the
	// setter's yet.
	if len(ownDeltas(early, "c-1/1")) != 0 {
		t.Fatalf("the setter published before its section:\n%s", formatEvents(early))
	}
	pushed := false
	for _, ev := range early {
		if ev.Type == EventMeta && ev.State != nil && ev.State.Config != nil && ev.Cause == "" &&
			cfgString(ev.State.Config.Options) == grokComposer {
			pushed = true
		}
	}
	if !pushed {
		t.Fatalf("the push's delta was not published before the setter's section:\n%s", formatEvents(early))
	}
	wantModelAndConfigAgree(t, early)
	evs := append(early, flushAll(s)...)
	wantModelAndConfigAgree(t, evs)
	// The end state is unchanged: the setter confirms composer-2.5 with one
	// delta of both sections, and fold, snapshot and agent agree.
	if out.Value != "composer-2.5" {
		t.Fatalf("SetModel confirmed %q", out.Value)
	}
	snap := s.Snapshot()
	wantOnModel(t, snap, "composer-2.5", grokComposer)
	wantFoldMatchesSnapshot(t, evs, snap)
	own := ownDeltas(evs, "c-1/1")
	if len(own) != 1 || own[0].State.Model == nil || *own[0].State.Model != "composer-2.5" ||
		own[0].State.Config == nil || cfgString(own[0].State.Config.Options) != grokComposer {
		t.Fatalf("the setter's deltas:\n%s", formatEvents(own))
	}
	if got := grokProviderCatalog(t, s); got != grokComposer {
		t.Fatalf("the agent holds %s", got)
	}
}
