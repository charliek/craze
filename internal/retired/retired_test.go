package retired

import "testing"

// TestCursorIsRetiredToGrok pins plan 060 A2's one entry, word for word: the
// note every refusal appends.
func TestCursorIsRetiredToGrok(t *testing.T) {
	p, ok := Lookup("cursor")
	if !ok {
		t.Fatal(`"cursor" is not retired`)
	}
	if p.ID != "cursor" || p.Successor != "grok" {
		t.Fatalf("cursor retired as %+v", p)
	}
	const want = "Cursor's models now run on grok: --provider grok --model composer-2.5"
	if p.Note != want || Note("cursor") != want {
		t.Fatalf("note = %q, want %q", p.Note, want)
	}
	if p.Gist != "Cursor's models now run on grok" {
		t.Fatalf("gist = %q", p.Gist)
	}
}

// TestWarningIsThePlansLine pins A2's default-path warning for both sources,
// and that an id that is not retired has none.
func TestWarningIsThePlansLine(t *testing.T) {
	for src, want := range map[string]string{
		"config.toml":    `provider "cursor" (config.toml) is retired — Cursor's models now run on grok; using grok. Set provider = "grok" or pick one with /provider.`,
		"CRAZE_PROVIDER": `provider "cursor" (CRAZE_PROVIDER) is retired — Cursor's models now run on grok; using grok. Set provider = "grok" or pick one with /provider.`,
	} {
		if got := Warning("cursor", src); got != want {
			t.Errorf("Warning(cursor, %s) =\n %q\nwant\n %q", src, got, want)
		}
	}
	if got := Warning("nonsense", "config.toml"); got != "" {
		t.Errorf("Warning(nonsense) = %q, want none", got)
	}
}

// TestOtherIdsAreNotRetired: a live provider, an unknown one, the empty id and
// a case variant are not in the table.
func TestOtherIdsAreNotRetired(t *testing.T) {
	for _, id := range []string{"grok", "native", "nonsense", "", "Cursor", "gx"} {
		if p, ok := Lookup(id); ok {
			t.Errorf("Lookup(%q) = %+v, want not retired", id, p)
		}
		if n := Note(id); n != "" {
			t.Errorf("Note(%q) = %q, want empty", id, n)
		}
	}
}
