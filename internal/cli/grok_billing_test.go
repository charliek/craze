package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charliek/craze/internal/routing"
)

// TestGrokBillingCursorAPIKey (plan 060 § B2, branch review): the unified
// grok build reads CURSOR_API_KEY at its start and uses it ahead of the
// account signed in, so an exported one marks every grok route api_key —
// with auth.json present, absent or unreadable, and whatever GROK_AUTH or
// GROK_AUTH_PATH say — as v0.6.1 marked a cursor route for it. An xAI key
// keeps B2's rule (api_key only while no sign-in is stored), and without
// either key nothing is inferred. A declared subscription route is then
// paid_blocked by craze resolve unless paid fallback is allowed.
func TestGrokBillingCursorAPIKey(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CRAZE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("CRAZE_AGENT_BIN", "")
	if err := os.WriteFile(filepath.Join(dir, "grok"), []byte("#!/bin/sh\nexit 99\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	signedIn, empty := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(signedIn, "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, cursor, xai, home, auth, authPath, want string
	}{
		{"cursor key, auth.json", "cur-k", "", signedIn, "", "", routing.APIKey},
		{"cursor key, no auth.json", "cur-k", "", empty, "", "", routing.APIKey},
		{"cursor key, home unreadable", "cur-k", "", notADir, "", "", routing.APIKey},
		{"cursor key, GROK_AUTH", "cur-k", "", empty, "login", "", routing.APIKey},
		{"cursor key, GROK_AUTH_PATH present", "cur-k", "", empty, "", filepath.Join(signedIn, "auth.json"), routing.APIKey},
		{"cursor and xai keys, auth.json", "cur-k", "xai-k", signedIn, "", "", routing.APIKey},
		{"xai key, auth.json", "", "xai-k", signedIn, "", "", ""},
		{"xai key, no auth.json", "", "xai-k", empty, "", "", routing.APIKey},
		{"xai key, GROK_AUTH", "", "xai-k", empty, "login", "", ""},
		{"xai key, GROK_AUTH_PATH present", "", "xai-k", empty, "", filepath.Join(signedIn, "auth.json"), ""},
		{"xai key, GROK_AUTH_PATH missing beside auth.json", "", "xai-k", signedIn, "", filepath.Join(empty, "auth.json"), routing.APIKey},
		{"no key, auth.json", "", "", signedIn, "", "", ""},
		{"no key, no auth.json", "", "", empty, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CURSOR_API_KEY", tc.cursor)
			t.Setenv("XAI_API_KEY", tc.xai)
			t.Setenv("GROK_CODE_XAI_API_KEY", "")
			t.Setenv("GROK_HOME", tc.home)
			t.Setenv("GROK_AUTH", tc.auth)
			t.Setenv("GROK_AUTH_PATH", tc.authPath)
			if f := offlineRouteProbe("")("grok", "composer-2.5"); f.Billing != tc.want || f.Reason != "" {
				t.Fatalf("probe %+v, want billing %q", f, tc.want)
			}
		})
	}
	// A grok route the probe cannot run is binary_missing first, key or not.
	t.Setenv("CURSOR_API_KEY", "cur-k")
	t.Setenv("PATH", t.TempDir())
	if f := offlineRouteProbe("")("grok", "composer-2.5"); f.Reason != routing.BinaryMissing {
		t.Fatalf("no grok on PATH: %+v", f)
	}
	t.Setenv("PATH", dir)

	// craze resolve: a declared subscription route is paid_blocked under the
	// cursor key, with or without a stored sign-in, until paid fallback is
	// allowed; without the key it is selected as declared.
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(
		"[targets.comp]\nmaker = \"test\"\neffort = \"high\"\n"+
			"[[targets.comp.routes]]\nprovider = \"grok\"\nmodel = \"composer-2.5\"\nbilling = \"subscription\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("GROK_AUTH", "")
	t.Setenv("GROK_AUTH_PATH", "")
	for _, tc := range []struct {
		name, cursor, home string
		allowPaid          bool
		code               int
		billing            string
	}{
		{"cursor key, auth.json", "cur-k", signedIn, false, 1, ""},
		{"cursor key, no auth.json", "cur-k", empty, false, 1, ""},
		{"cursor key, auth.json, paid allowed", "cur-k", signedIn, true, 0, routing.APIKey},
		{"no key, auth.json", "", signedIn, false, 0, routing.Subscription},
		{"no key, no auth.json", "", empty, false, 0, routing.Subscription},
	} {
		t.Run("resolve: "+tc.name, func(t *testing.T) {
			t.Setenv("CURSOR_API_KEY", tc.cursor)
			t.Setenv("GROK_HOME", tc.home)
			args := []string{"resolve", "--target", "comp", "--json"}
			if tc.allowPaid {
				args = append(args, "--allow-paid-fallback")
			}
			out, stderr, code := executeErr(args)
			var doc routing.Result
			if code != tc.code || json.Unmarshal([]byte(out), &doc) != nil {
				t.Fatalf("exit %d, want %d: %s %s", code, tc.code, out, stderr)
			}
			if tc.billing == "" {
				if len(doc.Routes) != 0 || len(doc.Skipped) != 1 || doc.Skipped[0].Reason != routing.PaidBlocked || doc.Skipped[0].Provider != "grok" {
					t.Fatalf("want grok paid_blocked: %s", out)
				}
				return
			}
			if len(doc.Routes) != 1 || doc.Routes[0].Provider != "grok" || doc.Routes[0].Billing != tc.billing {
				t.Fatalf("want grok %s: %s", tc.billing, out)
			}
		})
	}
}

// TestReviewRefusesGrokOnACursorAPIKey: craze review --provider grok on the
// unified build's paid key is refused without --allow-paid-fallback — no
// attempt, exit 1, the direct route skipped paid_blocked — as it is for an
// xAI key with no stored sign-in; unlike the xAI key, a stored sign-in does
// not lift it, since grok pays with CURSOR_API_KEY first. With the flag the
// review runs on the route marked api_key; without either key it runs as the
// subscription it declares.
func TestReviewRefusesGrokOnACursorAPIKey(t *testing.T) {
	_, ws, _ := unattendedHome(t)
	initReviewRepo(t, ws)
	t.Setenv("CRAZE_FAKE_SCRIPT", "echo")
	t.Setenv("CRAZE_SESSION_PROVIDER", "")
	grokHome := filepath.Join(os.Getenv("HOME"), ".grok")
	for _, tc := range []struct {
		name, cursor, xai string
		signedIn, allow   bool
		code              int
		billing           string
	}{
		{"cursor key", "cur-k", "", false, false, 1, ""},
		{"cursor key, signed in", "cur-k", "", true, false, 1, ""},
		{"xai key, not signed in", "", "xai-k", false, false, 1, ""},
		{"xai key, signed in", "", "xai-k", true, false, 0, routing.Subscription},
		{"cursor key, paid allowed", "cur-k", "", true, true, 0, routing.APIKey},
		{"no key", "", "", false, false, 0, routing.Subscription},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CURSOR_API_KEY", tc.cursor)
			t.Setenv("XAI_API_KEY", tc.xai)
			if err := os.RemoveAll(grokHome); err != nil {
				t.Fatal(err)
			}
			if tc.signedIn {
				if err := os.MkdirAll(grokHome, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(grokHome, "auth.json"), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"review", "--json", "--provider", "grok", "--model", "composer-2.5", "--allow-same-provider", "-C", ws}
			if tc.allow {
				args = append(args, "--allow-paid-fallback")
			}
			out, stderr, code := executeIn(append(args, "inspect"), strings.NewReader(""))
			var r reviewResultJSON
			if code != tc.code || json.Unmarshal([]byte(out), &r) != nil {
				t.Fatalf("exit %d, want %d: %s %s", code, tc.code, out, stderr)
			}
			if tc.billing == "" {
				if len(r.Attempts) != 0 || r.Error == nil || string(r.Error.Kind) != "config" || !strings.Contains(stderr, "skipped direct grok paid_blocked") {
					t.Fatalf("want a paid_blocked refusal: %s %s", out, stderr)
				}
				return
			}
			if r.Route == nil || r.Route.Provider != "grok" || r.Route.Billing != tc.billing || len(r.Attempts) != 1 {
				t.Fatalf("want a grok %s review: %s %s", tc.billing, out, stderr)
			}
		})
	}
}
