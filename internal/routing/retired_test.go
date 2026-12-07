package routing

import (
	"slices"
	"testing"

	"github.com/charliek/craze/internal/errkind"
)

// The retired cursor provider in routing (plan 060 A2, A5, A7).

const cursorNote = "Cursor's models now run on grok: --provider grok --model composer-2.5"

// TestARouteNamingCursorIsAConfigErrorWithTheNote: a route naming cursor is
// a config error naming the target's route and the note; one naming no
// provider at all keeps the generic refusal, and one with a known provider
// and a bad model still says provider or model.
func TestARouteNamingCursorIsAConfigErrorWithTheNote(t *testing.T) {
	_, err := loadText(t, "[[targets.sol.routes]]\nprovider='cursor'\nmodel='composer-2.5'\n")
	want := `target "sol" route provider "cursor" is retired; ` + cursorNote
	if info, ok := errkind.Of(err); !ok || info.Kind != errkind.Config || err.Error() != want {
		t.Fatalf("a cursor route: %v, want the config error %q", err, want)
	}
	for _, body := range []string{
		"[[targets.sol.routes]]\nprovider='nosuch'\nmodel='m'\n",
		"[[targets.sol.routes]]\nprovider='grok'\nmodel=' '\n",
	} {
		_, err := loadText(t, body)
		if err == nil || err.Error() != "invalid target route provider or model" {
			t.Fatalf("%q: %v, want the generic refusal", body, err)
		}
	}
	if KnownProvider("cursor") {
		t.Fatal("cursor is still a known route provider")
	}
}

// TestCallerCursorIsRefusedWithTheNote: --caller cursor is a config error
// carrying the note; another unknown caller keeps the generic words.
func TestCallerCursorIsRefusedWithTheNote(t *testing.T) {
	none := func(string) string { return "" }
	_, err := DetectCaller(none, "", "cursor")
	if info, ok := errkind.Of(err); !ok || info.Kind != errkind.Config || err.Error() != `caller provider "cursor" is retired; `+cursorNote {
		t.Fatalf("--caller cursor: %v", err)
	}
	if _, err := DetectCaller(none, "", "nosuch"); err == nil || err.Error() != "unknown caller provider" {
		t.Fatalf("--caller nosuch: %v", err)
	}
}

// TestDetectCallerGrokMarker (plan 060 A7): GROK_AGENT names grok only when
// it is exactly "1"; CURSOR_AGENT is never read, alone or beside it; the
// session marker is still added first.
func TestDetectCallerGrokMarker(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"GROK_AGENT=1", map[string]string{"GROK_AGENT": "1"}, []string{"grok"}},
		{"GROK_AGENT=true", map[string]string{"GROK_AGENT": "true"}, []string{}},
		{"GROK_AGENT=grok", map[string]string{"GROK_AGENT": "grok"}, []string{}},
		{"GROK_AGENT empty", map[string]string{"GROK_AGENT": ""}, []string{}},
		{"CURSOR_AGENT alone", map[string]string{"CURSOR_AGENT": "1"}, []string{}},
		{"CURSOR_AGENT beside GROK_AGENT=1", map[string]string{"CURSOR_AGENT": "1", "GROK_AGENT": "1"}, []string{"grok"}},
		{"the session marker first", map[string]string{"CRAZE_SESSION_PROVIDER": "claude", "GROK_AGENT": "1"}, []string{"claude", "grok"}},
		{"with Claude Code", map[string]string{"CLAUDECODE": "1", "GROK_AGENT": "1"}, []string{"claude", "grok"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := DetectCaller(func(k string) string { return tc.env[k] }, "", "")
			if err != nil || !slices.Equal(c.Providers, tc.want) {
				t.Fatalf("callers %q, %v; want %q", c.Providers, err, tc.want)
			}
		})
	}
}
