package tui

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/routing"
)

// writeConfigFile points CRAZE_HOME at a fresh directory and writes body as
// its config.toml. Returns the config file's path.
func writeConfigFile(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, configName)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRAZE_HOME", dir)
	return path
}

// TestSaveThemePreservesUnknownKeys is the safety property the config feature
// is judged on: craze reads the file as a map, so a key it knows nothing about
// still exists after it has written the theme.
func TestSaveThemePreservesUnknownKeys(t *testing.T) {
	path := writeConfigFile(t, `theme = "dark"
mouse = false
future = ["a", "b"]

[agent]
binary = "/usr/bin/grok"
timeout = 30
`)
	if got := ConfigTheme(); got != "dark" {
		t.Fatalf("theme %q", got)
	}
	if err := SaveTheme("gruvbox"); err != nil {
		t.Fatal(err)
	}
	if got := ConfigTheme(); got != "gruvbox" {
		t.Fatalf("theme after save %q", got)
	}

	cfg, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg["mouse"] != false {
		t.Fatalf("mouse = %v", cfg["mouse"])
	}
	future, _ := cfg["future"].([]any)
	if len(future) != 2 || future[0] != "a" {
		t.Fatalf("future = %v", cfg["future"])
	}
	agentCfg, _ := cfg["agent"].(map[string]any)
	if agentCfg["binary"] != "/usr/bin/grok" || agentCfg["timeout"] != int64(30) {
		t.Fatalf("agent table = %v", cfg["agent"])
	}

	// The write is a rename over the target, so no half-written copy is left
	// behind; the lock file the save serialises on is expected to stay.
	assertNoConfigTempFiles(t, path)
}

// assertNoConfigTempFiles holds the atomic-write contract: the directory ends
// up with the config and the lock file SaveTheme flocks, and nothing else.
func assertNoConfigTempFiles(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := map[string]bool{filepath.Base(path): true, filepath.Base(path) + configLockSuffix: true}
	for _, n := range names {
		if !want[n] {
			t.Fatalf("temp files left behind: %v", names)
		}
	}
}

// TestSaveThemeLeavesAMalformedConfigAlone: rewriting a file craze could not
// parse would throw away settings that are still the user's.
func TestSaveThemeLeavesAMalformedConfigAlone(t *testing.T) {
	body := "theme = \"dark\"\nthis is not toml [[[\n"
	path := writeConfigFile(t, body)

	err := SaveTheme("gruvbox")
	if err == nil {
		t.Fatal("saving over a malformed config should fail")
	}
	if !errors.Is(err, ErrConfigMalformed) {
		t.Fatalf("error %v, want ErrConfigMalformed", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Fatalf("the error should name the file: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != body {
		t.Fatalf("the config was rewritten:\n%s", b)
	}
	if got := ConfigTheme(); got != "" {
		t.Fatalf("an unreadable config has no theme, got %q", got)
	}
	assertNoConfigTempFiles(t, path)
}

// TestSaveThemeSerialisesWithAnotherWriter is the data-loss property: a second
// writer that reads the file, takes its time and then renames its own copy back
// must not be able to drop the theme craze wrote in between. SaveTheme holds
// the lock across its whole read-modify-write, so the other writer's rename
// lands first and craze reads what it left.
func TestSaveThemeSerialisesWithAnotherWriter(t *testing.T) {
	path := writeConfigFile(t, "theme = \"dark\"\n")

	// The other writer takes the lock and reads, exactly as SaveTheme does.
	unlock, err := lockConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	other, err := readConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}

	saved := make(chan error, 1)
	go func() { saved <- SaveTheme("gruvbox") }()
	// Long enough for the save to reach the lock and block on it.
	time.Sleep(100 * time.Millisecond)

	other["mouse"] = false
	if err := writeConfig(path, other); err != nil {
		t.Fatal(err)
	}
	unlock()

	select {
	case err := <-saved:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SaveTheme never got the lock")
	}

	cfg, err := readConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg["theme"] != "gruvbox" {
		t.Fatalf("the other writer's stale copy overwrote the theme: %v", cfg)
	}
	if cfg["mouse"] != false {
		t.Fatalf("the other writer's key was lost: %v", cfg)
	}
}

// TestConfigThemeWithoutAFile reads empty, and the first save creates the
// craze directory itself as well as the file.
func TestConfigThemeWithoutAFile(t *testing.T) {
	t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "nested"))
	if got := ConfigTheme(); got != "" {
		t.Fatalf("theme %q, want empty", got)
	}
	if err := SaveTheme("catppuccin"); err != nil {
		t.Fatal(err)
	}
	if got := ConfigTheme(); got != "catppuccin" {
		t.Fatalf("theme %q after the first save", got)
	}
}

// TestConfigPathFollowsHomeAndCrazeHome pins where the file lives, because
// the isolation every test and the frame runner rely on is HOME and
// CRAZE_HOME based: ~/.craze/config.toml by default, and config.toml directly
// inside CRAZE_HOME when that is set.
func TestConfigPathFollowsHomeAndCrazeHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CRAZE_HOME", "")
	if got, want := configPath(), filepath.Join(home, configDir, configName); got != want {
		t.Fatalf("configPath %q, want %q", got, want)
	}
	crazeHome := t.TempDir()
	t.Setenv("CRAZE_HOME", crazeHome)
	if got, want := configPath(), filepath.Join(crazeHome, configName); got != want {
		t.Fatalf("configPath %q with CRAZE_HOME set, want %q", got, want)
	}
}

// TestConfigTerminalTitleDefaultsTrue is the off switch's default: a config
// file that never mentions terminal_title at all still shows the tab title.
func TestConfigTerminalTitleDefaultsTrue(t *testing.T) {
	writeConfigFile(t, "theme = \"dark\"\n")
	if !ConfigTerminalTitle() {
		t.Fatal("terminal_title should default to true")
	}
}

// TestConfigTerminalTitleOff is the explicit off switch itself.
func TestConfigTerminalTitleOff(t *testing.T) {
	writeConfigFile(t, "terminal_title = false\n")
	if ConfigTerminalTitle() {
		t.Fatal("terminal_title = false should read false")
	}
	writeConfigFile(t, "terminal_title = true\n")
	if !ConfigTerminalTitle() {
		t.Fatal("terminal_title = true should read true")
	}
}

// TestConfigTerminalTitleMalformedDefaultsTrue matches ConfigTheme's own
// unreadable-config rule: a config craze cannot parse is not a reason to also
// lose the tab title, so it reads as the default rather than as off.
func TestConfigTerminalTitleMalformedDefaultsTrue(t *testing.T) {
	writeConfigFile(t, "this is not toml [[[\n")
	if !ConfigTerminalTitle() {
		t.Fatal("an unreadable config should default terminal_title to true")
	}
}

// TestConfigBackgroundTable is the whole of the setting's parsing rule (§3.4):
// only a literal `background = false` turns the themed terminal background
// off. A missing file, a file craze cannot parse, a missing key and a value
// that is not a bool all read as on — losing the theme's background is a
// worse answer to a broken config than ignoring the key it could not read.
func TestConfigBackgroundTable(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"missing key", "theme = \"dark\"\n", true},
		{"malformed file", "this is not toml [[[\n", true},
		{"true", "background = true\n", true},
		{"false", "background = false\n", false},
		{"non-bool", "background = \"no\"\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if got := ConfigBackground(); got != tc.want {
				t.Fatalf("ConfigBackground() = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "nothing"))
		if !ConfigBackground() {
			t.Fatal("no config file at all should still theme the background")
		}
	})
}

// TestConfigHostStatusTable is the whole of host_status's parsing rule (plan
// 015 §3.5): only a literal `host_status = false` turns host reporting off, and
// everything else — a missing file, an unparseable one, a missing key, a value
// that is not a bool — reads as on, exactly as background does.
func TestConfigHostStatusTable(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"missing key", "theme = \"dark\"\n", true},
		{"malformed file", "this is not toml [[[\n", true},
		{"true", "host_status = true\n", true},
		{"false", "host_status = false\n", false},
		{"non-bool", "host_status = \"no\"\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if got := ConfigHostStatus(); got != tc.want {
				t.Fatalf("ConfigHostStatus() = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "nothing"))
		if !ConfigHostStatus() {
			t.Fatal("no config file at all should still report host status")
		}
	})
}

// TestConfigCompatClaudeTable is the whole of [compat.claude]'s parsing rule
// (plan 022 §3.5, A13): every key defaults to true, only a literal false turns
// one off, and an absent table, a partial one and a config craze cannot read
// all leave every class on.
//
// The one place it parts company with the switches above is a value that is
// not a bool: it is the default *and* a line, because a typo there silently
// strips the user's own instructions or half their slash menu out of a session
// rather than losing a tab title.
func TestConfigCompatClaudeTable(t *testing.T) {
	allOn := agent.ClaudeCompat{}
	for _, tc := range []struct {
		name string
		body string
		want agent.ClaudeCompat
		why  []string
	}{
		{"absent table", "theme = \"dark\"\n", allOn, nil},
		{"malformed file", "this is not toml [[[\n", allOn, nil},
		{"empty table", "[compat.claude]\n", allOn, nil},
		{"a table that is not claude's", "[compat.other]\nskills = false\n", allOn, nil},
		{"everything on", "[compat.claude]\ninstructions = true\nrules = true\nskills = true\ncommands = true\nplugins = true\n", allOn, nil},
		{
			name: "everything off",
			body: "[compat.claude]\ninstructions = false\nrules = false\nskills = false\ncommands = false\nplugins = false\n",
			want: agent.ClaudeCompat{NoInstructions: true, NoRules: true, NoSkills: true, NoCommands: true, NoPlugins: true},
		},
		{
			name: "partial",
			body: "[compat.claude]\nskills = false\n",
			want: agent.ClaudeCompat{NoSkills: true},
		},
		{
			name: "one key at a time: instructions",
			body: "[compat.claude]\ninstructions = false\n",
			want: agent.ClaudeCompat{NoInstructions: true},
		},
		{
			name: "one key at a time: rules",
			body: "[compat.claude]\nrules = false\n",
			want: agent.ClaudeCompat{NoRules: true},
		},
		{
			name: "one key at a time: commands",
			body: "[compat.claude]\ncommands = false\n",
			want: agent.ClaudeCompat{NoCommands: true},
		},
		{
			name: "one key at a time: plugins",
			body: "[compat.claude]\nplugins = false\n",
			want: agent.ClaudeCompat{NoPlugins: true},
		},
		{
			name: "a value that is not a bool",
			body: "[compat.claude]\nskills = \"no\"\ncommands = false\n",
			want: agent.ClaudeCompat{NoCommands: true},
			why:  []string{"config.toml compat.claude.skills is not a bool; leaving it on"},
		},
		{
			// Two of them, and the order is the table's own rather than the
			// map's, so one run's diagnostics are every run's.
			name: "two values that are not bools",
			body: "[compat.claude]\nplugins = 1\ninstructions = \"yes\"\n",
			want: allOn,
			why: []string{
				"config.toml compat.claude.instructions is not a bool; leaving it on",
				"config.toml compat.claude.plugins is not a bool; leaving it on",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			got, why := ConfigCompatClaude()
			if got != tc.want {
				t.Errorf("ConfigCompatClaude() = %+v, want %+v", got, tc.want)
			}
			if strings.Join(why, "|") != strings.Join(tc.why, "|") {
				t.Errorf("diagnostics %q, want %q", why, tc.why)
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "nothing"))
		got, why := ConfigCompatClaude()
		if got != allOn || why != nil {
			t.Fatalf("no config file at all gave %+v and %q, want every class on and nothing said", got, why)
		}
	})
}

// TestConfigCompatClaudeAgents is the sixth key, agents (plan 026 §3.4): the
// personas' switch, read by the same rule as the other five — on by default,
// off only for a literal false, and a value that is not a bool is on plus a
// line, reported after the five in the table's own order.
func TestConfigCompatClaudeAgents(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want agent.ClaudeCompat
		why  []string
	}{
		{"absent", "[compat.claude]\nskills = false\n", agent.ClaudeCompat{NoSkills: true}, nil},
		{"on", "[compat.claude]\nagents = true\n", agent.ClaudeCompat{}, nil},
		{"off", "[compat.claude]\nagents = false\n", agent.ClaudeCompat{NoAgents: true}, nil},
		{"off with plugins off", "[compat.claude]\nagents = false\nplugins = false\n",
			agent.ClaudeCompat{NoAgents: true, NoPlugins: true}, nil},
		{"not a bool", "[compat.claude]\nagents = \"off\"\nrules = 0\n", agent.ClaudeCompat{}, []string{
			"config.toml compat.claude.rules is not a bool; leaving it on",
			"config.toml compat.claude.agents is not a bool; leaving it on",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			got, why := ConfigCompatClaude()
			if got != tc.want {
				t.Errorf("ConfigCompatClaude() = %+v, want %+v", got, tc.want)
			}
			if strings.Join(why, "|") != strings.Join(tc.why, "|") {
				t.Errorf("diagnostics %q, want %q", why, tc.why)
			}
		})
	}
}

// TestConfigDetachTable is `detach`'s parsing rule (plan 030 §3.5): on by
// default, off with no reason for an explicit false, and off with a reason
// for a config craze cannot read or a value that is not a bool — the
// in-process path is the safe side of a switch craze cannot read.
func TestConfigDetachTable(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
		why        string
	}{
		{"missing key", "theme = \"dark\"\n", true, ""},
		{"true", "detach = true\n", true, ""},
		{"false", "detach = false\n", false, ""},
		{"non-bool", "detach = \"no\"\n", false, "config.toml detach is not a bool"},
		{"malformed file", "this is not toml [[[\n", false, "config.toml could not be parsed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if on, why := ConfigDetach(); on != tc.want || why != tc.why {
				t.Fatalf("ConfigDetach() = %v, %q; want %v, %q", on, why, tc.want, tc.why)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "nothing"))
		if on, why := ConfigDetach(); !on || why != "" {
			t.Fatalf("no config file: %v, %q", on, why)
		}
	})
}

// TestConfigHostIdleExitTable is `host_idle_exit`'s parsing rule (plan 030
// §3.6): a Go duration, "0", or "never" in any case; an absent key the
// default hour, silently; and everything craze cannot read the default hour
// with a line saying why — the host fails safe onto the owner's default.
func TestConfigHostIdleExitUnattended(t *testing.T) {
	ten := HostIdleExit{After: 10 * time.Minute}
	for _, tc := range []struct {
		name, body string
		want       HostIdleExit
		why        string
	}{
		{"missing key, whatever host_idle_exit says", "host_idle_exit = \"2s\"\n", ten, ""},
		{"a duration", "host_idle_exit_unattended = \"2s\"\n", HostIdleExit{After: 2 * time.Second}, ""},
		{"zero", "host_idle_exit_unattended = \"0\"\n", HostIdleExit{}, ""},
		{"never", "host_idle_exit_unattended = \"NEVER\"\n", HostIdleExit{Never: true}, ""},
		{"an integer", "host_idle_exit_unattended = 0\n", ten, "config.toml host_idle_exit_unattended is not a string"},
		{"negative", "host_idle_exit_unattended = \"-1m\"\n", ten, "config.toml host_idle_exit_unattended \"-1m\" is neither a duration nor \"never\""},
		{"malformed file", "this is not toml [[[\n", ten, "config.toml could not be parsed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if got, why := ConfigHostIdleExitUnattended(); got != tc.want || why != tc.why {
				t.Fatalf("ConfigHostIdleExitUnattended() = %+v, %q; want %+v, %q", got, why, tc.want, tc.why)
			}
		})
	}
}

func TestConfigHostIdleExitTable(t *testing.T) {
	hour := HostIdleExit{After: time.Hour}
	for _, tc := range []struct {
		name, body string
		want       HostIdleExit
		why        string
	}{
		{"missing key", "theme = \"dark\"\n", hour, ""},
		{"a duration", "host_idle_exit = \"2s\"\n", HostIdleExit{After: 2 * time.Second}, ""},
		{"minutes, spaced", "host_idle_exit = \" 90m \"\n", HostIdleExit{After: 90 * time.Minute}, ""},
		{"zero", "host_idle_exit = \"0\"\n", HostIdleExit{}, ""},
		{"never", "host_idle_exit = \"never\"\n", HostIdleExit{Never: true}, ""},
		{"Never", "host_idle_exit = \"Never\"\n", HostIdleExit{Never: true}, ""},
		{"an integer", "host_idle_exit = 0\n", hour, "config.toml host_idle_exit is not a string"},
		{"no unit", "host_idle_exit = \"10\"\n", hour, "config.toml host_idle_exit \"10\" is neither a duration nor \"never\""},
		{"negative", "host_idle_exit = \"-1m\"\n", hour, "config.toml host_idle_exit \"-1m\" is neither a duration nor \"never\""},
		{"malformed file", "this is not toml [[[\n", hour, "config.toml could not be parsed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if got, why := ConfigHostIdleExit(); got != tc.want || why != tc.why {
				t.Fatalf("ConfigHostIdleExit() = %+v, %q; want %+v, %q", got, why, tc.want, tc.why)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "nothing"))
		if got, why := ConfigHostIdleExit(); got != hour || why != "" {
			t.Fatalf("no config file: %+v, %q", got, why)
		}
	})
}

// TestConfigAgentBin is `[agents]` (plan 032 §3.11, P7): one absolute path per
// ACP provider, read for that provider alone. A value that is not an absolute
// path — relative, "~", blank — or not a string, and a table that is not one,
// is ignored with a line naming it; native and an unknown provider have no
// key; a missing file, an absent table and a malformed file are silent.
func TestConfigAgentBin(t *testing.T) {
	for _, tc := range []struct {
		name, body, provider, path, why string
	}{
		{"absolute", "[agents]\ngrok = \"/opt/grok/bin/grok\"\n", "grok", "/opt/grok/bin/grok", ""},
		{"cleaned and trimmed", "[agents]\ngrok = \" /opt//grok/../grok/agent \"\n", "grok", "/opt/grok/agent", ""},
		{"another provider's key", "[agents]\ngrok = \"/opt/grok\"\n", "claude", "", ""},
		{"a retired provider's key (gx)", "[agents]\ngx = \"/opt/gx\"\n", "gx", "", ""},
		{"a retired provider's key (cursor)", "[agents]\ncursor = \"/opt/cursor/agent\"\n", "cursor", "", ""},
		{"relative", "[agents]\ngrok = \"bin/grok\"\n", "grok", "", `config.toml agents.grok "bin/grok" is not an absolute path; ignoring it`},
		{"home", "[agents]\ngrok = \"~/bin/grok\"\n", "grok", "", `config.toml agents.grok "~/bin/grok" is not an absolute path; ignoring it`},
		{"blank", "[agents]\ngrok = \"  \"\n", "grok", "", `config.toml agents.grok "" is not an absolute path; ignoring it`},
		{"not a string", "[agents]\ngrok = 3\n", "grok", "", "config.toml agents.grok is not a string; ignoring it"},
		{"not a table", "agents = \"/opt/grok\"\n", "grok", "", "config.toml agents is not a table; ignoring it"},
		{"native", "[agents]\nnative = \"/opt/native\"\n", "native", "", ""},
		{"no table", "theme = \"gruvbox\"\n", "grok", "", ""},
		{"malformed", "[agents\n", "grok", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if path, why := ConfigAgentBin(tc.provider); path != tc.path || why != tc.why {
				t.Fatalf("ConfigAgentBin(%q) = %q, %q; want %q, %q", tc.provider, path, why, tc.path, tc.why)
			}
		})
	}
	t.Run("no file", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "nothing"))
		if path, why := ConfigAgentBin("grok"); path != "" || why != "" {
			t.Fatalf("no file: %q, %q", path, why)
		}
	})
}

// TestConfigProviderRetriesTable is `provider_retries`' parsing rule: an integer
// from 0 to 3, anything else the default with a line.
func TestConfigProviderRetriesTable(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int
		why        string
	}{
		{"missing key", "theme = \"dark\"\n", 1, ""},
		{"none", "provider_retries = 0\n", 0, ""},
		{"the most", "provider_retries = 3\n", 3, ""},
		{"past the most", "provider_retries = 4\n", 1, "config.toml provider_retries 4 is not between 0 and 3"},
		{"negative", "provider_retries = -1\n", 1, "config.toml provider_retries -1 is not between 0 and 3"},
		{"a string", "provider_retries = \"2\"\n", 1, "config.toml provider_retries is not an integer"},
		{"malformed file", "this is not toml [[[\n", 1, "config.toml could not be parsed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if got, why := ConfigProviderRetries(); got != tc.want || why != tc.why {
				t.Fatalf("ConfigProviderRetries() = %d, %q; want %d, %q", got, why, tc.want, tc.why)
			}
		})
	}
}

func TestConfigOpenAITransport(t *testing.T) {
	const invalid = "config.toml openai_transport must be auto, websocket, or sse"
	for _, tc := range []struct {
		name, body, mode, why string
	}{
		{"absent", "theme = \"dark\"\n", "", ""},
		{"auto", "openai_transport = \"auto\"\n", "auto", ""},
		{"websocket", "openai_transport = \"websocket\"\n", "websocket", ""},
		{"sse", "openai_transport = \"sse\"\n", "sse", ""},
		{"mixed case and spaces", "openai_transport = \"  WebSocket  \"\n", "websocket", ""},
		{"unknown string", "openai_transport = \"tcp\"\n", "", invalid},
		{"empty string", "openai_transport = \"\"\n", "", invalid},
		{"non-string", "openai_transport = true\n", "", invalid},
		{"malformed TOML", "openai_transport = [\n", "", "config.toml could not be parsed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			if mode, why := ConfigOpenAITransport(); mode != tc.mode || why != tc.why {
				t.Fatalf("ConfigOpenAITransport() = %q, %q; want %q, %q", mode, why, tc.mode, tc.why)
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", t.TempDir())
		if err := os.Mkdir(configPath(), 0o700); err != nil {
			t.Fatal(err)
		}
		if mode, why := ConfigOpenAITransport(); mode != "" || why != "config.toml could not be read" {
			t.Fatalf("ConfigOpenAITransport() = %q, %q", mode, why)
		}
	})
}

func TestConfigOpenAITransportSurvivesPreferenceWrites(t *testing.T) {
	const value = "  WebSocket  "
	writeConfigFile(t, "openai_transport = \""+value+"\"\n")
	for _, save := range []func() error{func() error { return SaveTheme("gruvbox") }, func() error { return SaveProvider("codex") }} {
		if err := save(); err != nil {
			t.Fatal(err)
		}
		cfg, err := readConfig()
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg["openai_transport"]; got != value {
			t.Fatalf("openai_transport = %q after saving a preference, want %q", got, value)
		}
	}
}

func TestSavePreferencesPreservesRouting(t *testing.T) {
	path := writeConfigFile(t, `[routing]
allow_paid_fallback = true
[[targets.sol.routes]]
provider = "native"
model = "chatgpt/test"
billing = "subscription"
[[targets.sol.routes]]
provider = "codex"
model = "test"
version_template = "test-{v}"
[roles.review]
candidates = ["sol"]
`)
	before, err := routing.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, save := range []func() error{func() error { return SaveTheme("gruvbox") }, func() error { return SaveProvider("codex") }} {
		if err := save(); err != nil {
			t.Fatal(err)
		}
		after, err := routing.Load(path)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("routing changed: %+v, %v", after, err)
		}
	}
}

// TestConfigSkillOverrides is [skills.overrides]'s parsing rule: only the three
// states count, names fold case, and whatever craze cannot use is said and
// leaves that skill alone.
func TestConfigSkillOverrides(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want agent.SkillOverrides
		why  []string
	}{
		{name: "absent table", body: "theme = \"dark\"\n"},
		{name: "malformed file", body: "this is not toml [[[\n"},
		{name: "another table under skills", body: "[skills.other]\na = 1\n"},
		{
			name: "every state, and every spelling of a name",
			body: "[skills.overrides]\nDeploy = \"manual\"\n\"craze:craze\" = \"off\"\n\"project:deploy\" = \"auto\"\n",
			want: agent.SkillOverrides{"deploy": agent.SkillManual, "craze:craze": agent.SkillOff, "project:deploy": agent.SkillAuto},
		},
		{
			name: "values that are not states",
			body: "[skills.overrides]\na = false\nb = \"Off\"\nc = \"off\"\n",
			want: agent.SkillOverrides{"c": agent.SkillOff},
			why: []string{
				`config.toml skills.overrides."a" is not "auto", "manual" or "off"; ignoring it`,
				`config.toml skills.overrides."b" is not "auto", "manual" or "off"; ignoring it`,
			},
		},
		{
			name: "one name in two cases",
			body: "[skills.overrides]\npdf = \"off\"\nPDF = \"manual\"\n",
			want: agent.SkillOverrides{"pdf": agent.SkillManual},
			why:  []string{`config.toml skills.overrides."pdf" names a skill the table already names; ignoring it`},
		},
		{name: "skills is not a table", body: "skills = false\n", why: []string{"config.toml skills is not a table; ignoring it"}},
		{name: "overrides is not a table", body: "[skills]\noverrides = \"off\"\n", why: []string{"config.toml skills.overrides is not a table; ignoring it"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigFile(t, tc.body)
			got, why := ConfigSkillOverrides()
			if len(got) != len(tc.want) || (len(got) > 0 && !maps.Equal(got, tc.want)) {
				t.Errorf("ConfigSkillOverrides() = %v, want %v", got, tc.want)
			}
			if strings.Join(why, "|") != strings.Join(tc.why, "|") {
				t.Errorf("diagnostics %q, want %q", why, tc.why)
			}
		})
	}
}
