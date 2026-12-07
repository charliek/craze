package hub

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/charliek/craze/internal/protocol"
)

// The retired cursor provider at the hub (plan 060 A2): a create that names
// it is bad_request with the note after the hub's own words, and a configured
// default naming it resolves to grok, said once in the hub's log per start.

// retiredCreator is a creator over a hub whose log is out, knowing grok and
// claude, its configured default def.
func retiredCreator(def string, out *bytes.Buffer) *creator {
	return newCreator(&hub{out: out}, *creates(def))
}

func TestACreateNamingCursorIsRefusedWithTheNote(t *testing.T) {
	var out bytes.Buffer
	cr := retiredCreator("grok", &out)
	req := &createReq{p: protocol.CreateParams{Cwd: t.TempDir(), Provider: "cursor"}}
	err := cr.check(req)
	const want = `params.provider "cursor" is not a provider this craze can start; ` +
		`Cursor's models now run on grok: --provider grok --model composer-2.5`
	if err == nil || err.Message != want || err.Data.Reason != protocol.ReasonBadRequest {
		t.Fatalf("a create naming cursor: %+v, want bad_request %q", err, want)
	}
	// Any other unknown id keeps the hub's words alone.
	req = &createReq{p: protocol.CreateParams{Cwd: t.TempDir(), Provider: "nosuch"}}
	if err := cr.check(req); err == nil || err.Message != `params.provider "nosuch" is not a provider this craze can start` {
		t.Fatalf("a create naming nosuch: %+v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("a refusal logged %q", out.String())
	}
}

func TestACursorDefaultResolvesToGrokLoggedOnce(t *testing.T) {
	var out bytes.Buffer
	cr := retiredCreator("cursor", &out)
	for i := range 2 {
		req := &createReq{p: protocol.CreateParams{Cwd: t.TempDir()}}
		if err := cr.check(req); err != nil {
			t.Fatalf("create %d on a cursor default: %+v", i, err)
		}
		if req.provider != "grok" || !req.hostDefault {
			t.Fatalf("create %d resolved %q (left to the host: %v), want grok, left to the host", i, req.provider, req.hostDefault)
		}
	}
	const line = ` craze hub: craze: provider "cursor" (config.toml) is retired — Cursor's models now run on grok; using grok. ` +
		`Set provider = "grok" or pick one with /provider.` + "\n"
	if got := out.String(); strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, line) {
		t.Fatalf("the hub's log %q, want one line ending %q", got, line)
	}
	// A default naming nothing craze knows is still refused.
	cr = retiredCreator("nosuch", &out)
	if err := cr.check(&createReq{p: protocol.CreateParams{Cwd: t.TempDir()}}); err == nil || err.Data.Reason != protocol.ReasonBadRequest {
		t.Fatalf("a nosuch default: %+v", err)
	}
	// A default craze has, and a create naming grok over a cursor default,
	// are the host's to take as named.
	for _, tc := range []struct{ def, named string }{{"grok", ""}, {"cursor", "grok"}} {
		req := &createReq{p: protocol.CreateParams{Cwd: t.TempDir(), Provider: tc.named}}
		if err := retiredCreator(tc.def, &out).check(req); err != nil || req.provider != "grok" || req.hostDefault {
			t.Fatalf("default %q, named %q: %+v, resolved %q (left to the host: %v)", tc.def, tc.named, err, req.provider, req.hostDefault)
		}
	}
}

// TestACursorDefaultsHostResolvesItsProvider: a create naming none on a
// cursor default spawns its host with no --provider — the host resolves the
// same config file's cursor to grok as the fallback it is, which it never
// saves as the default (plan 060 A2: config.toml is never rewritten) — and a
// create naming grok on the same hub passes --provider=grok, as every named
// provider is passed (the negative control). Negative control: create
// passing p.provider whatever hostDefault says fails the first spawn.
func TestACursorDefaultsHostResolvesItsProvider(t *testing.T) {
	env := testEnv(t)
	s := hostsAsChildren(t, env, always("ok"))
	rn := runWith(t, env, nil, creates("cursor"))
	sock := rn.line(t).Socket
	rn.serving(t)
	c := dial(t, sock)
	c.hello(t)
	work := t.TempDir()
	result(t, createOn(t, c, protocol.CreateParams{Cwd: work}))
	result(t, createOn(t, c, protocol.CreateParams{Cwd: work, Provider: "grok"}))
	if s.count() != 2 {
		t.Fatalf("%d hosts spawned, want 2", s.count())
	}
	providerArg := func(a string) bool { return strings.HasPrefix(a, "--provider") }
	if _, argv := s.cmd(0); slices.ContainsFunc(argv, providerArg) || !slices.Contains(argv, "--workspace="+work) {
		t.Fatalf("the cursor default's host command line %q: want no --provider", argv)
	}
	if _, argv := s.cmd(1); !slices.Contains(argv, "--provider=grok") {
		t.Fatalf("a create naming grok spawned %q: want --provider=grok", argv)
	}
}
