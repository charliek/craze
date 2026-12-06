package main

import (
	"encoding/json"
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
		var pushedTo []string
		for _, f := range before {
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
	if len(pushedTo) != 1 || pushedTo[0] != "s-a" {
		t.Fatalf("the set on s-a pushed to %q", pushedTo)
	}
	if got, _ := set("s-b", "reasoning_effort", "low"); got != "model=muse-spark-1.3 reasoning_effort=low" {
		t.Fatalf("s-b's catalog %s", got)
	}
}
