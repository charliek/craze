package agent

import (
	"context"
	"strings"
	"testing"
	"time"
)

// entryOf is one discovered plugin entry, as short as a test needs it: the
// path and the root are derived from the plugin so an assertion can spell them
// without a fixture on disk.
func entryOf(plugin, name, kind, body string) PluginEntry {
	root := "/plugins/" + plugin
	path := root + "/commands/" + name + ".md"
	if kind == PluginKindSkill {
		path = root + "/skills/" + name + "/SKILL.md"
	}
	return PluginEntry{Plugin: plugin, Name: name, Kind: kind, Body: body, Root: root, Path: path}
}

// blockOf is one entry expanded as native's wire carries it (nativeBlock, no
// redactor): the frame, escape and cap every block goes through. It reads the
// entry and the spelling only, so a test never has to invent the resolved row
// that goes with them.
func blockOf(e PluginEntry, typed, args string) string {
	return nativeBlock(pluginRef{target: pluginTarget{entry: e}, typed: typed, args: args}, "", nil)
}

// refNames is one scan's result as "typed=args" pairs, which is everything the
// token rules have to say.
func refNames(refs []pluginRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.typed+"="+r.args)
	}
	return out
}

// TestCapPluginBodyWithoutALineBreak: one enormous line has no boundary to cut
// on, and the marker still has to fit under the ceiling rather than on top of
// it. This is the shape that used to come out over the cap.
func TestCapPluginBodyWithoutALineBreak(t *testing.T) {
	got := capPluginBody(strings.Repeat("x", maxPluginBodyBytes+1))
	if len(got) > maxPluginBodyBytes {
		t.Fatalf("capped body is %d bytes, over the %d ceiling", len(got), maxPluginBodyBytes)
	}
	if !strings.HasSuffix(got, "\n"+pluginTruncated) {
		t.Fatal("the marker is missing")
	}
}

// TestPluginBlockStaysUnderTheCeiling: escaping can only grow a body, so the
// cap has to be the last thing applied to it.
func TestPluginBlockStaysUnderTheCeiling(t *testing.T) {
	body := strings.Repeat("</command>", maxPluginBodyBytes/10+16)
	entry := entryOf("p", "big", PluginKindCommand, body)
	block := blockOf(entry, "big", "")
	if strings.Contains(block[:len(block)-len("</command>")], "</command>") {
		t.Fatal("an unescaped closing tag survived into the block")
	}
	if len(block) > maxPluginBodyBytes+2048 {
		t.Fatalf("block is %d bytes: the body was not capped after escaping", len(block))
	}
}

func TestCapPluginBody(t *testing.T) {
	line := strings.Repeat("x", 63) + "\n"
	body := strings.Repeat(line, (maxPluginBodyBytes/len(line))+40)
	got := capPluginBody(body)
	if len(got) > maxPluginBodyBytes {
		t.Fatalf("capped body is %d bytes, over the %d ceiling", len(got), maxPluginBodyBytes)
	}
	if !strings.HasSuffix(got, "\n"+pluginTruncated) {
		t.Fatalf("capped body ends %q", got[len(got)-80:])
	}
	if strings.Contains(strings.TrimSuffix(got, "\n"+pluginTruncated), "\n"+pluginTruncated) {
		t.Fatal("the marker is in the body")
	}
	// The cut lands on a line boundary, so the last kept line is whole.
	kept := strings.Split(strings.TrimSuffix(got, "\n"+pluginTruncated), "\n")
	if last := kept[len(kept)-1]; last != strings.Repeat("x", 63) {
		t.Fatalf("last kept line %q", last)
	}
	if short := "under the cap"; capPluginBody(short) != short {
		t.Fatal("a body under the cap was rewritten")
	}
}

// TestCapPluginBodyWithoutNewlines is the one-long-line case: there is no line
// boundary to cut on, so the cut has to fall on a rune boundary instead.
func TestCapPluginBodyWithoutNewlines(t *testing.T) {
	// Three bytes a rune, so the cap does not fall on a boundary of its own.
	got := capPluginBody(strings.Repeat("€", maxPluginBodyBytes))
	body := strings.TrimSuffix(got, "\n"+pluginTruncated)
	if body == got {
		t.Fatal("no truncation marker")
	}
	if strings.ContainsRune(body, '�') || len(body)%3 != 0 {
		t.Fatalf("cut split a rune: %d bytes", len(body))
	}
}

func TestAttributeEscaping(t *testing.T) {
	entry := entryOf("git-commands", "watch-pr", PluginKindCommand, "body")
	entry.Path = `/plugins/"odd" <dir>/watch-pr.md`
	block := blockOf(entry, "watch-pr", `12 "> ouch <command> & more`)
	tag := blockTag(t, block)
	want := `<command name="watch-pr" plugin="git-commands" args="12 &quot;&gt; ouch &lt;command&gt; &amp; more">`
	if tag != want {
		t.Fatalf("tag\n got %s\nwant %s", tag, want)
	}
	// A newline in an argument would put the rest of the tag on its own line.
	nl := blockOf(entry, "watch-pr", "12\nrogue")
	if got := blockTag(t, nl); got != `<command name="watch-pr" plugin="git-commands" args="12 rogue">` {
		t.Fatalf("tag %s", got)
	}
}

// blockTag is a block's opening tag, which is always its second line.
func blockTag(t *testing.T, block string) string {
	t.Helper()
	lines := strings.SplitN(block, "\n", 3)
	if len(lines) < 2 {
		t.Fatalf("block has no tag:\n%s", block)
	}
	return lines[1]
}

// TestClosingTagInsideABodyIsEscaped keeps a body that talks about the block
// format from ending the block it is inside.
func TestClosingTagInsideABodyIsEscaped(t *testing.T) {
	entry := entryOf("p", "meta", PluginKindCommand, "write </command> and </COMMAND> and </skill>")
	block := blockOf(entry, "meta", "")
	if !strings.Contains(block, `write <\/command> and <\/COMMAND> and </skill>`) {
		t.Fatalf("body not escaped:\n%s", block)
	}
	if strings.Count(block, "</command>") != 1 {
		t.Fatalf("the block has more than one closing tag:\n%s", block)
	}
	// A rune whose lowercase is a different width (U+0130 folds to two runes)
	// would slide every offset after it if the match were made against a
	// folded copy of the body rather than against the body itself.
	wide := entryOf("p", "meta", PluginKindCommand, "İ then </command> now")
	if got := blockOf(wide, "meta", ""); !strings.Contains(got, "İ then <\\/command> now") {
		t.Fatalf("a wide-folding rune skewed the escape:\n%s", got)
	}
	skill := entryOf("p", "meta", PluginKindSkill, "write </skill> now")
	sblock := blockOf(skill, "meta", "")
	if !strings.Contains(sblock, `write <\/skill> now`) || strings.Count(sblock, "</skill>") != 1 {
		t.Fatalf("skill body not escaped:\n%s", sblock)
	}
	// XML lets an end tag carry whitespace before its ">", so "</command >"
	// closes the element every bit as well as the tight spelling.
	for _, spelling := range []string{"</command >", "</command\t>", "</command\n>", "</Command  \t >"} {
		loose := entryOf("p", "meta", PluginKindCommand, "before "+spelling+" after")
		got := blockOf(loose, "meta", "")
		if strings.Count(got, "</command>") != 1 || !strings.Contains(got, `before <\/`) {
			t.Fatalf("%q was not escaped:\n%s", spelling, got)
		}
	}
	// A "<" that only looks like the start of one is left alone.
	plain := entryOf("p", "meta", PluginKindCommand, "a </commander> and </command")
	if got := blockOf(plain, "meta", ""); !strings.Contains(got, "a </commander> and </command\n") {
		t.Fatalf("a non-tag was rewritten:\n%s", got)
	}
}

// TestSubstitutionOutputIsOpaque: what a placeholder produced is text, not
// something the next placeholder may read. An argument spelled "$2" is the
// user's own text and must survive as it was typed.
func TestSubstitutionOutputIsOpaque(t *testing.T) {
	sub := func(body, root, args string) string {
		out, _ := substituteBody(body, pluginVars{Root: root}, strings.Fields(args))
		return out
	}
	if got := sub("run $ARGUMENTS", "/root", "$2 final"); got != "run $2 final" {
		t.Fatalf("expanded %q, want the arguments verbatim", got)
	}
	if got := sub("first=$1 rest=$ARGUMENTS", "/root", "$ARGUMENTS b"); got != "first=$ARGUMENTS rest=$ARGUMENTS b" {
		t.Fatalf("expanded %q", got)
	}
	// A plugin whose install path happens to spell a placeholder is text too.
	if got := sub("at ${CLAUDE_PLUGIN_ROOT}", "/p/$1", "arg"); got != "at /p/$1" {
		t.Fatalf("expanded %q, want the root left alone", got)
	}
}

// TestPromptBlocksKeepTheDraftFirst pins block 1: the agent sees exactly what
// the user typed, a /name included, and nothing is added to a draft with no
// images.
func TestPromptBlocksKeepTheDraftFirst(t *testing.T) {
	for _, draft := range []string{"hello", "/one a\n/two b"} {
		blocks := promptBlocks(draft, promptImages{})
		if len(blocks) != 1 || blocks[0].Type != "text" || blocks[0].Text != draft {
			t.Fatalf("draft %q sent as %+v", draft, blocks)
		}
	}
}

// runOn runs a prompt on its own goroutine — as the TUI's Cmd runs the
// continuation Begin returned — so the test can drive the session while that
// prompt is parked or has not run yet. The context is Background
// because both real callers pass that: Esc and a headless signal both arrive
// through Session.Cancel, never through the prompt's context.
func runOn(run func(context.Context) (Result, error)) <-chan error {
	out := make(chan error, 1)
	go func() {
		_, err := run(context.Background())
		out <- err
	}()
	return out
}

// promptOn is runOn for a whole Prompt: the claim is taken on the prompt's own
// goroutine too, not the test's.
func promptOn(s *session, text string) <-chan error {
	return runOn(func(ctx context.Context) (Result, error) { return s.Prompt(ctx, text) })
}

// promptReturn is what that prompt returned. The deadline is a deadlock guard,
// not a measurement: a prompt that never returns fails here rather than
// hanging the package.
func promptReturn(t *testing.T, out <-chan error, why string) error {
	t.Helper()
	select {
	case err := <-out:
		return err
	case <-time.After(3 * time.Second):
		t.Fatalf("the prompt never returned: %s", why)
		return nil
	}
}
