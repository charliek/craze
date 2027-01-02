package tui

import (
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charliek/craze/internal/agent"
)

func TestEditSkillOverride(t *testing.T) {
	const top = "# mine\ntheme = \"nord\"  # nice\n\n[compat.claude]\nrules = false\n"
	for _, tc := range []struct {
		name, text, skill string
		state             agent.SkillState
		want              string
		previous          agent.SkillState
		err               error
	}{
		{name: "no file", skill: "deploy", state: agent.SkillOff, want: "[skills.overrides]\ndeploy = \"off\"\n"},
		{name: "no table", text: top, skill: "craze:craze", state: agent.SkillManual,
			want: top + "\n[skills.overrides]\n\"craze:craze\" = \"manual\"\n"},
		{name: "no newline at the end", text: "theme = \"nord\"", skill: "a", state: agent.SkillOff,
			want: "theme = \"nord\"\n\n[skills.overrides]\na = \"off\"\n"},
		{name: "after the last line, before a comment that is the next table's",
			text:  "[skills.overrides] # mine\na = \"off\"\n\n# agents\n[agents]\ngrok = \"/x\"\n",
			skill: "b", state: agent.SkillOff,
			want: "[skills.overrides] # mine\na = \"off\"\nb = \"off\"\n\n# agents\n[agents]\ngrok = \"/x\"\n"},
		{name: "a changed line keeps its comment and its indent",
			text:  "[skills.overrides]\n  a = \"off\"   # why: a # b\nb = \"off\"\n",
			skill: "a", state: agent.SkillManual, previous: agent.SkillOff,
			want: "[skills.overrides]\n  a = \"manual\"  # why: a # b\nb = \"off\"\n"},
		{name: "auto takes the line out", text: "[skills.overrides]\na = \"off\"\nb = \"off\"\n",
			skill: "a", state: agent.SkillAuto, previous: agent.SkillOff, want: "[skills.overrides]\nb = \"off\"\n"},
		{name: "auto with no line changes nothing", text: top, skill: "a", state: agent.SkillAuto, want: top},
		{name: "the same state changes nothing", text: "[skills.overrides]\na   =   'off'\n",
			skill: "a", state: agent.SkillOff, previous: agent.SkillOff, want: "[skills.overrides]\na   =   'off'\n"},
		{name: "auto is written where the bare name would decide", text: "[skills.overrides]\na = \"off\"\n",
			skill: "project:a", state: agent.SkillAuto, want: "[skills.overrides]\na = \"off\"\n\"project:a\" = \"auto\"\n"},
		{name: "and not for a plugin's, which a bare name does not reach", text: "[skills.overrides]\na = \"off\"\n",
			skill: "pack:a", state: agent.SkillAuto, want: "[skills.overrides]\na = \"off\"\n"},
		{name: "the user's own spelling of a name is kept", text: "[skills.overrides]\nDeploy = \"off\"\n",
			skill: "deploy", state: agent.SkillManual, previous: agent.SkillOff, want: "[skills.overrides]\nDeploy = \"manual\"\n"},
		{name: "two spellings become one", text: "[skills.overrides]\na = \"off\"\nA = \"manual\"\n",
			skill: "a", state: agent.SkillOff, previous: agent.SkillManual, want: "[skills.overrides]\nA = \"off\"\n"},
		{name: "a value that is no state is replaced", text: "[skills.overrides]\na = 1 # odd\n",
			skill: "a", state: agent.SkillOff, want: "[skills.overrides]\na = \"off\"  # odd\n"},
		{name: "CRLF", text: "theme = \"nord\"\r\n[skills.overrides]\r\na = \"off\"\r\n",
			skill: "b", state: agent.SkillOff, want: "theme = \"nord\"\r\n[skills.overrides]\r\na = \"off\"\r\nb = \"off\"\r\n"},
		{name: "under a [skills] header", text: "[skills]\n\n[skills.overrides]\n",
			skill: "a", state: agent.SkillOff, want: "[skills]\n\n[skills.overrides]\na = \"off\"\n"},
		{name: "malformed", text: "nope = = 1\n", skill: "a", state: agent.SkillOff, err: ErrConfigMalformed},
		{name: "inline table", text: "[skills]\noverrides = { a = \"off\" }\n", skill: "b", state: agent.SkillOff, err: ErrConfigShape},
		{name: "dotted keys", text: "skills.overrides.a = \"off\"\n", skill: "b", state: agent.SkillOff, err: ErrConfigShape},
		{name: "skills is no table", text: "skills = false\n", skill: "b", state: agent.SkillOff, err: ErrConfigShape},
		{name: "skills is inline", text: "skills = {}\n", skill: "b", state: agent.SkillOff, err: ErrConfigShape},
		{name: "the header is text in a string", text: "x = \"\"\"\n[skills.overrides]\n\"\"\"\n", skill: "b", state: agent.SkillOff, err: ErrConfigShape},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, previous, err := editSkillOverride(tc.text, tc.skill, tc.state)
			if !errors.Is(err, tc.err) {
				t.Fatalf("error %v, want %v", err, tc.err)
			}
			if got != tc.want || previous != tc.previous {
				t.Fatalf("got %q (was %q)\nwant %q (was %q)", got, previous, tc.want, tc.previous)
			}
		})
	}
}

// TestEditSkillOverrideKeepsTheRest: whatever is done to the table, in any
// order, the text on both sides of it is never touched and the table reads
// back as what was set.
func TestEditSkillOverrideKeepsTheRest(t *testing.T) {
	const before = "# top\ntheme = \"nord\" # a\n\n[skills.overrides] # mine\n"
	const after = "\n# the agents\n[agents]\ngrok = \"/x#y\"\n"
	r := rand.New(rand.NewSource(1))
	names := []string{"a", "b:c", "d-e", "project:a", "user:a", "F"}
	want := map[string]agent.SkillState{}
	text := before + after
	for i := 0; i < 2000; i++ {
		name, st := names[r.Intn(len(names))], agent.SkillStates()[r.Intn(3)]
		next, previous, err := editSkillOverride(text, name, st)
		if err != nil {
			t.Fatalf("step %d, %s = %s: %v\n%s", i, name, st, err, text)
		}
		if previous != want[name] {
			t.Fatalf("step %d: %s was %q, want %q", i, name, previous, want[name])
		}
		full, own := strings.Contains(name, ":a"), want["a"]
		if want[name] = st; st == agent.SkillAuto && (!full || own == "" || own == agent.SkillAuto) {
			delete(want, name)
		}
		if !strings.HasPrefix(next, before) || !strings.HasSuffix(next, after) {
			t.Fatalf("step %d changed something else:\n%s", i, next)
		}
		text = next
	}
}

func TestSetSkillOverrideFile(t *testing.T) {
	t.Run("writes through a link, keeping it and the mode", func(t *testing.T) {
		path := writeConfigFile(t, "theme = \"nord\" # kept\n")
		real := filepath.Join(t.TempDir(), "dotfiles.toml")
		if err := os.Rename(path, real); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(real, 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, path); err != nil {
			t.Skipf("symlink: %v", err)
		}
		ch, err := SetSkillOverride("a", agent.SkillOff, false)
		if err != nil || !ch.Changed || ch.Previous != "" || ch.Path != path {
			t.Fatalf("%+v, %v", ch, err)
		}
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("the link is gone: %v, %v", info, err)
		}
		info, err := os.Stat(real)
		if err != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("the file's mode is %v, %v", info.Mode(), err)
		}
		b, _ := os.ReadFile(real)
		if want := "theme = \"nord\" # kept\n\n[skills.overrides]\na = \"off\"\n"; string(b) != want {
			t.Fatalf("the file is %q, want %q", b, want)
		}
	})
	t.Run("a dry run and a change of nothing leave the disk alone", func(t *testing.T) {
		t.Setenv("CRAZE_HOME", filepath.Join(t.TempDir(), "none"))
		ch, err := SetSkillOverride("a", agent.SkillOff, true)
		if err != nil || !ch.Changed {
			t.Fatalf("%+v, %v", ch, err)
		}
		if _, err := os.Stat(filepath.Dir(ch.Path)); !os.IsNotExist(err) {
			t.Fatalf("a dry run made the directory: %v", err)
		}
		if ch, err := SetSkillOverride("a", agent.SkillAuto, false); err != nil || ch.Changed {
			t.Fatalf("%+v, %v", ch, err)
		}
		if _, err := os.Stat(ch.Path); !os.IsNotExist(err) {
			t.Fatalf("auto over no file wrote one: %v", err)
		}
	})
	t.Run("a malformed file is left as it is", func(t *testing.T) {
		path := writeConfigFile(t, "nope = = 1\n")
		if _, err := SetSkillOverride("a", agent.SkillOff, false); !errors.Is(err, ErrConfigMalformed) {
			t.Fatalf("error %v", err)
		}
		if b, _ := os.ReadFile(path); string(b) != "nope = = 1\n" {
			t.Fatalf("the file is now %q", b)
		}
	})
}
