package hostspawn

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestArgsPassTheStartSettingsOnlyWhenSet: --effort and --fast/--no-fast
// (plan 032 §3.11) reach craze serve's command line only when the spawner set
// them — "" and nil leave the host the provider's own defaults — and an effort
// that looks like a flag stays a value. internal/cli's
// TestSpawnArgvCarriesEverySessionFlag parses the result with serve's own
// flag set.
func TestArgsPassTheStartSettingsOnlyWhenSet(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		name     string
		spec     Spec
		want     []string
		dontWant []string
	}{
		{"neither", Spec{}, nil, []string{"--effort=", "--fast", "--no-fast"}},
		{"effort and fast", Spec{Effort: "-high", Fast: &on}, []string{"--effort=-high", "--fast"}, []string{"--no-fast"}},
		{"no-fast", Spec{Fast: &off}, []string{"--no-fast"}, []string{"--effort=", "--fast"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argv := Args(tc.spec)
			for _, a := range tc.want {
				if !slices.Contains(argv, a) {
					t.Fatalf("%q lacks %s", argv, a)
				}
			}
			for _, a := range tc.dontWant {
				if slices.ContainsFunc(argv, func(x string) bool { return x == a || strings.HasSuffix(a, "=") && strings.HasPrefix(x, a) }) {
					t.Fatalf("%q passes %s", argv, a)
				}
			}
		})
	}
}

// TestArgsPassTheRequestOnlyWhenSet: a hub's create (plan 032 §3.10) hands
// its host --request-id and --request-hash; every other spawn passes neither.
func TestArgsPassTheRequestOnlyWhenSet(t *testing.T) {
	argv := Args(Spec{HostID: "0123456789ab", Log: "/l", RequestID: "-r1", RequestHash: "abc"})
	for _, a := range []string{"--request-id=-r1", "--request-hash=abc"} {
		if !slices.Contains(argv, a) {
			t.Fatalf("%q lacks %s", argv, a)
		}
	}
	for _, a := range Args(Spec{HostID: "0123456789ab", Log: "/l"}) {
		if strings.HasPrefix(a, "--request-") {
			t.Fatalf("a spawn with no request passes %s", a)
		}
	}
}

// TestArgsPassTheHubPIDOnlyWhenSet (plan 035 P3): a hub's create hands its
// host --hub-pid, its own pid, for the macOS login-session hint to name;
// every other spawn — a TUI's launch, the list's — passes none.
func TestArgsPassTheHubPIDOnlyWhenSet(t *testing.T) {
	if argv := Args(Spec{HostID: "0123456789ab", Log: "/l", HubPID: 4242}); !slices.Contains(argv, "--hub-pid=4242") {
		t.Fatalf("%q lacks --hub-pid=4242", argv)
	}
	for _, a := range Args(Spec{HostID: "0123456789ab", Log: "/l"}) {
		if strings.HasPrefix(a, "--hub-pid") {
			t.Fatalf("a spawn with no hub passes %s", a)
		}
	}
}

// TestArgsPassUnattendedOnlyWhenSet (plan 041 §3.2): craze new --wait's and
// craze send's spawns hand their host --unattended; every other spawn — a
// TUI's launch, the list's, the hub's create — passes none.
func TestArgsPassUnattendedOnlyWhenSet(t *testing.T) {
	if argv := Args(Spec{HostID: "0123456789ab", Log: "/l", Unattended: true}); !slices.Contains(argv, "--unattended") {
		t.Fatalf("%q lacks --unattended", argv)
	}
	if argv := Args(Spec{HostID: "0123456789ab", Log: "/l", NoHostStatus: true}); slices.Contains(argv, "--unattended") {
		t.Fatalf("an attended spawn passes --unattended: %q", argv)
	}
}

// TestArgsPassWebSearchOnlyWhenSet (plan 051 F.1): the tri-state reaches craze
// serve as --web-search for "on", --no-web-search for "off", and neither for
// "" — or for a value that is neither, which no spawner sets.
func TestArgsPassWebSearchOnlyWhenSet(t *testing.T) {
	for v, want := range map[string][]string{
		"on":    {"--web-search"},
		"off":   {"--no-web-search"},
		"":      nil,
		"maybe": nil,
	} {
		argv := Args(Spec{HostID: "0123456789ab", Log: "/l", WebSearch: v})
		var got []string
		for _, a := range argv {
			if strings.Contains(a, "web-search") {
				got = append(got, a)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("WebSearch %q: %q, want %q", v, got, want)
		}
	}
}

// TestArgsPassOutliveSpawnerOnlyWhenSet (plan 041 C3 review r2, 1): craze
// send's reload hands its host --outlive-spawner; every other spawn passes
// none.
func TestArgsPassOutliveSpawnerOnlyWhenSet(t *testing.T) {
	if argv := Args(Spec{HostID: "0123456789ab", Log: "/l", OutliveSpawner: true}); !slices.Contains(argv, "--outlive-spawner") {
		t.Fatalf("%q lacks --outlive-spawner", argv)
	}
	if argv := Args(Spec{HostID: "0123456789ab", Log: "/l", Unattended: true}); slices.Contains(argv, "--outlive-spawner") {
		t.Fatalf("a spawn not for a reload passes --outlive-spawner: %q", argv)
	}
}

// TestArgsPassTheTitleOnlyWhenSet (plan 043 D8): a titled create's spawn —
// the hub's, craze new --wait's — hands its host --title, spelled
// --flag=value so a title that looks like a flag stays a value; every other
// spawn passes none.
func TestArgsPassTheTitleOnlyWhenSet(t *testing.T) {
	if argv := Args(Spec{HostID: "0123456789ab", Log: "/l", Title: "-fix the build"}); !slices.Contains(argv, "--title=-fix the build") {
		t.Fatalf("%q lacks --title=-fix the build", argv)
	}
	for _, a := range Args(Spec{HostID: "0123456789ab", Log: "/l", RequestID: "r", RequestHash: "h"}) {
		if strings.HasPrefix(a, "--title") {
			t.Fatalf("an untitled spawn passes %s", a)
		}
	}
}

// TestArgsNeverPassAPluginDir (plan 060 A6): --plugin-dir is deprecated and
// ignored, so no spawn hands it on to its host, whatever the spec holds:
// every field of Spec is filled — a string or a string slice with a value, a
// bool true, an int and a *bool set — and the command line carries no
// --plugin-dir. Filling by reflection means a field added back to carry it is
// filled too.
func TestArgsNeverPassAPluginDir(t *testing.T) {
	var spec Spec
	v := reflect.ValueOf(&spec).Elem()
	on := true
	for i := range v.NumField() {
		f := v.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("/plugins/x")
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Int:
			f.SetInt(4242)
		case reflect.Pointer:
			f.Set(reflect.ValueOf(&on))
		case reflect.Slice:
			f.Set(reflect.ValueOf([]string{"/plugins/x"}))
		default:
			t.Fatalf("Spec.%s is a %s the fill does not know", v.Type().Field(i).Name, f.Kind())
		}
	}
	argv := Args(spec)
	for _, a := range argv {
		if strings.HasPrefix(a, "--plugin-dir") {
			t.Fatalf("a spawn passes %s: %q", a, argv)
		}
	}
	if !slices.Contains(argv, "--agent-bin=/plugins/x") {
		t.Fatalf("control: the filled spec's --agent-bin is not on %q", argv)
	}
}
