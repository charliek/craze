package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/charliek/craze/internal/acp"
)

// TestGrokStateIsPerSession (review C1 #7): the unified grok scripts keep a
// catalog per session id, and a set moves — and pushes to — the session its
// request names, not whichever session the server last loaded. Two loads
// under different ids each start on muse-spark-1.3; a set on the first after
// the second is loaded changes the first alone. authenticate refuses
// xai.api_key, which the unified build does not advertise, and takes
// cached_token.
func TestGrokStateIsPerSession(t *testing.T) {
	w := dialPermodel(t, "grok-load")
	w.ok(acp.MethodInitialize, map[string]any{"protocolVersion": acp.ProtocolVersion})
	if resp, _ := w.call(acp.MethodAuthenticate, map[string]any{"methodId": acp.AuthXAIAPIKey}); resp.Error == nil {
		t.Fatal("the unified build took xai.api_key, which it does not advertise")
	}
	w.ok(acp.MethodAuthenticate, map[string]any{"methodId": acp.AuthCachedToken})
	load := func(id string) string {
		t.Helper()
		resp, _ := w.call(acp.MethodSessionLoad, map[string]any{"sessionId": id, "cwd": "/tmp", "mcpServers": []any{}})
		if resp.Error != nil {
			t.Fatalf("load %s: %+v", id, resp.Error)
		}
		var res struct {
			Models struct {
				Current string `json:"currentModelId"`
			} `json:"models"`
		}
		if err := json.Unmarshal(resp.Result, &res); err != nil {
			t.Fatal(err)
		}
		return res.Models.Current
	}
	set := func(sid, id, value string) (string, []string) {
		t.Helper()
		resp, before := w.call(acp.MethodSessionSetConfig, map[string]string{"sessionId": sid, "configId": id, "value": value})
		if resp.Error != nil {
			t.Fatalf("set %s %s=%s: %+v", sid, id, value, resp.Error)
		}
		if len(before) != 0 {
			t.Fatalf("set %s %s=%s wrote %s before its reply", sid, id, value, frameNames(before))
		}
		var pushedTo []string
		for _, f := range w.barrier() {
			var n struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(f.Params, &n)
			pushedTo = append(pushedTo, n.SessionID)
		}
		return ids(replyCatalog(t, resp.Result)), pushedTo
	}
	if got := load("s-a"); got != grokStartModel {
		t.Fatalf("s-a loads on %q", got)
	}
	set("s-a", "model", "gpt-6.2-sol")
	if got := load("s-b"); got != grokStartModel {
		t.Fatalf("s-b loads on %q, not a fresh session's model", got)
	}
	got, pushedTo := set("s-a", "fast", "true")
	if got != "model=gpt-6.2-sol reasoning_effort=high fast=true" {
		t.Fatalf("s-a's catalog %s", got)
	}
	if len(pushedTo) != 2 || pushedTo[0] != "s-a" || pushedTo[1] != "s-a" {
		t.Fatalf("the set on s-a pushed to %q", pushedTo)
	}
	if got, _ := set("s-b", "reasoning_effort", "low"); got != "model=muse-spark-1.3 reasoning_effort=low" {
		t.Fatalf("s-b's catalog %s", got)
	}
}

// TestGrokSetRepliesThenPushes pins the order live grok 2.0.13 sends a set's
// frames in (plan 060 smoke-1): the reply carrying the whole catalog first,
// then an _x.ai/session_notification model_changed naming the model and its
// effort, then a config_option_update with the same list. A switch lands the
// new model on its default effort and keeps the session's fast: composer-2.5
// fast on, then gpt-6.2-sol arrives fast "true" and effort high, whatever
// gpt-6.2-sol was set to before. A fresh session starts fast "false".
func TestGrokSetRepliesThenPushes(t *testing.T) {
	w := dialPermodel(t, "grok-echo")
	w.ok(acp.MethodInitialize, map[string]any{"protocolVersion": acp.ProtocolVersion})
	w.ok(acp.MethodAuthenticate, map[string]any{"methodId": acp.AuthCachedToken})
	resp, _ := w.call(acp.MethodSessionNew, map[string]any{"cwd": "/tmp", "mcpServers": []any{}})
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	_ = w.barrier()
	set := func(id, value, want string) {
		t.Helper()
		resp, before := w.call(acp.MethodSessionSetConfig, map[string]string{"sessionId": fakeSessionID, "configId": id, "value": value})
		if resp.Error != nil {
			t.Fatalf("set %s=%s: %+v", id, value, resp.Error)
		}
		if len(before) != 0 {
			t.Fatalf("set %s=%s wrote %s before its reply", id, value, frameNames(before))
		}
		if got := ids(replyCatalog(t, resp.Result)); got != want {
			t.Fatalf("set %s=%s: the reply's catalog %s, want %s", id, value, got, want)
		}
		after := w.barrier()
		if len(after) != 2 || after[0].Method != acp.MethodGrokSessionNotificationWrapped || after[1].Method != acp.MethodSessionUpdate {
			t.Fatalf("set %s=%s: after the reply %s, want model_changed then config_option_update", id, value, frameNames(after))
		}
		var changed struct {
			Update map[string]string `json:"update"`
		}
		if err := json.Unmarshal(after[0].Params, &changed); err != nil {
			t.Fatal(err)
		}
		model, _, _ := strings.Cut(strings.TrimPrefix(want, "model="), " ")
		if changed.Update["sessionUpdate"] != "model_changed" || changed.Update["model_id"] != model {
			t.Fatalf("set %s=%s: model_changed %v", id, value, changed.Update)
		}
		// model_changed carries the effort the catalog now holds, and none
		// for a model that has no effort.
		effort := ""
		for _, kv := range strings.Fields(want) {
			if v, ok := strings.CutPrefix(kv, "reasoning_effort="); ok {
				effort = v
			}
		}
		if got, ok := changed.Update["reasoning_effort"]; got != effort || ok != (effort != "") {
			t.Fatalf("set %s=%s: model_changed's reasoning_effort %q (present %v), want %q", id, value, got, ok, effort)
		}
		if got := ids(pushedCatalog(t, after[1])); got != want {
			t.Fatalf("set %s=%s: the pushed catalog %s, want the reply's %s", id, value, got, want)
		}
		// The push is the reply's list itself: every option, its values and
		// its choices, in order.
		var replied struct {
			ConfigOptions []any `json:"configOptions"`
		}
		var pushed struct {
			Update struct {
				ConfigOptions []any `json:"configOptions"`
			} `json:"update"`
		}
		if err := json.Unmarshal(resp.Result, &replied); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(after[1].Params, &pushed); err != nil {
			t.Fatal(err)
		}
		if len(replied.ConfigOptions) == 0 || !reflect.DeepEqual(replied.ConfigOptions, pushed.Update.ConfigOptions) {
			t.Fatalf("set %s=%s: the pushed options differ from the reply's:\nreply %v\npush  %v", id, value, replied.ConfigOptions, pushed.Update.ConfigOptions)
		}
	}
	set("model", "gpt-6.2-sol", "model=gpt-6.2-sol reasoning_effort=high fast=false")
	set("reasoning_effort", "max", "model=gpt-6.2-sol reasoning_effort=max fast=false")
	set("model", "composer-2.5", "model=composer-2.5 fast=false")
	set("fast", "true", "model=composer-2.5 fast=true")
	set("model", "kimi-k3", "model=kimi-k3 reasoning_effort=high")
	set("model", "gpt-6.2-sol", "model=gpt-6.2-sol reasoning_effort=high fast=true")
	resp, _ = w.call(acp.MethodSessionNew, map[string]any{"cwd": "/tmp", "mcpServers": []any{}})
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	_ = w.barrier()
	set("model", "gpt-6.2-sol", "model=gpt-6.2-sol reasoning_effort=high fast=false")
}
