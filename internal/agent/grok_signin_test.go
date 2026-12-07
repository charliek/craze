package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charliek/craze/internal/acp"
)

// init clears where grok reads a sign-in from besides its home (GrokSignedIn):
// a GROK_AUTH or GROK_AUTH_PATH left in a developer's shell would put
// cached_token first in every grok auth-order test that reads the process
// environment (TestGrokAuthMethodSelection, a session's childEnv). A test
// that wants one sets it itself.
func init() {
	for _, name := range []string{"GROK_AUTH", "GROK_AUTH_PATH"} {
		_ = os.Unsetenv(name)
	}
}

// TestGrokSignedInReadsWhereGrokDoes (plan 060 § B2, branch review): grok
// reads its sign-in from the file GROK_AUTH_PATH names when it is set — not
// from the home's auth.json — and takes a login in GROK_AUTH, so GrokSignedIn
// does too. A missing GROK_AUTH_PATH file is absent whatever the home holds;
// one that exists is present with no auth.json in the home; GROK_AUTH is
// present whatever the files say. Without either, the home's auth.json
// decides, as before.
func TestGrokSignedInReadsWhereGrokDoes(t *testing.T) {
	leftover := t.TempDir() // HOME, with a ~/.grok/auth.json
	writeAuthJSON(t, filepath.Join(leftover, ".grok"))
	bare := t.TempDir() // HOME, with no ~/.grok at all
	elsewhere := t.TempDir()
	stored := filepath.Join(elsewhere, "grok-auth.json")
	if err := os.WriteFile(stored, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(elsewhere, "missing.json")
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "rel-auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name            string
		env             map[string]string
		cwd             string
		present, absent bool
	}{
		{"GROK_AUTH_PATH missing, a leftover ~/.grok/auth.json", map[string]string{"HOME": leftover, "GROK_AUTH_PATH": missing}, "", false, true},
		{"GROK_AUTH_PATH missing, a GROK_HOME auth.json", map[string]string{"HOME": bare, "GROK_HOME": filepath.Join(leftover, ".grok"), "GROK_AUTH_PATH": missing}, "", false, true},
		{"GROK_AUTH_PATH present, no auth.json in the home", map[string]string{"HOME": bare, "GROK_AUTH_PATH": stored}, "", true, false},
		{"a relative GROK_AUTH_PATH is the agent's directory's", map[string]string{"HOME": bare, "GROK_AUTH_PATH": "rel-auth.json"}, cwd, true, false},
		{"a relative GROK_AUTH_PATH elsewhere", map[string]string{"HOME": leftover, "GROK_AUTH_PATH": "rel-auth.json"}, elsewhere, false, true},
		{"GROK_AUTH_PATH that cannot be read", map[string]string{"HOME": leftover, "GROK_AUTH_PATH": filepath.Join(notADir, "auth.json")}, "", false, false},
		{"GROK_AUTH, nothing on disk", map[string]string{"HOME": bare, "GROK_AUTH": "login"}, "", true, false},
		{"GROK_AUTH over a missing GROK_AUTH_PATH", map[string]string{"HOME": bare, "GROK_AUTH_PATH": missing, "GROK_AUTH": "login"}, "", true, false},
		{"neither: ~/.grok/auth.json", map[string]string{"HOME": leftover}, "", true, false},
		{"neither: no ~/.grok/auth.json", map[string]string{"HOME": bare}, "", false, true},
		{"neither: GROK_HOME's auth.json", map[string]string{"HOME": bare, "GROK_HOME": filepath.Join(leftover, ".grok")}, "", true, false},
		{"neither: a GROK_HOME without one", map[string]string{"HOME": leftover, "GROK_HOME": bare}, "", false, true},
		{"empty GROK_AUTH and GROK_AUTH_PATH are unset", map[string]string{"HOME": leftover, "GROK_AUTH": "", "GROK_AUTH_PATH": ""}, "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			present, absent := GrokSignedIn(func(k string) string { return tc.env[k] }, tc.cwd)
			if present != tc.present || absent != tc.absent {
				t.Fatalf("present %v absent %v, want %v %v", present, absent, tc.present, tc.absent)
			}
		})
	}

	// authOrder follows: with an env key and a build offering xai.api_key,
	// the key leads only where grok has no sign-in to prefer over it.
	grok := GrokProvider()
	both := &acp.InitializeResult{AuthMethods: []acp.AuthMethod{{ID: acp.AuthXAIAPIKey}, {ID: acp.AuthCachedToken}}}
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"GROK_AUTH_PATH missing beside a leftover auth.json: the key", map[string]string{"HOME": leftover, "GROK_AUTH_PATH": missing, "XAI_API_KEY": "k"}, acp.AuthXAIAPIKey},
		{"GROK_AUTH_PATH present: the sign-in", map[string]string{"HOME": bare, "GROK_AUTH_PATH": stored, "XAI_API_KEY": "k"}, acp.AuthCachedToken},
		{"GROK_AUTH: the sign-in", map[string]string{"HOME": bare, "GROK_AUTH": "login", "XAI_API_KEY": "k"}, acp.AuthCachedToken},
	} {
		t.Run("order: "+tc.name, func(t *testing.T) {
			if id, _, ok := grok.authFor(both, func(k string) string { return tc.env[k] }, ""); !ok || id != tc.want {
				t.Fatalf("picked %q (%v), want %q", id, ok, tc.want)
			}
		})
	}
}
