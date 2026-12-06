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
