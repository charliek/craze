package cli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/paths"
	"github.com/charliek/craze/internal/tui"
)

// skillListSchema is the number in the JSON's "schema", craze skill set's too. A key or a value may
// be added under one number; anything a reader could trip over is a new one.
const skillListSchema = 1

type skillListFlags struct {
	dir  string
	json bool
}

// skillListJSON is `craze skill list --json`. Every list is present, empty
// rather than null, so a reader can range over it.
type skillListJSON struct {
	Schema    int                   `json:"schema"`
	Provider  string                `json:"provider"`
	Workspace string                `json:"workspace"`
	Config    skillListConfig       `json:"config"`
	Folders   []agent.SkillFolder   `json:"folders"`
	Skills    []agent.ReportedSkill `json:"skills"`
	Skipped   []agent.SkippedSkill  `json:"skipped"`
	// NotRead is the SKILL.md files only Claude Code's folders hold.
	NotRead   []string `json:"notRead"`
	Unmatched []string `json:"unmatched"`
	// Notes is a line for each entry that can be shown nowhere, for a provider
	// key in its name or its path.
	Notes []string `json:"notes"`
}

type skillListConfig struct {
	// Path is the config.toml [skills.overrides] is read from, there or not.
	Path string `json:"path"`
	// Disabled is the classes [compat.claude] turns off of the three a skill or
	// command can belong to: their folders are not in the list.
	Disabled []string `json:"disabled"`
	// Problems is what craze could not use of the file, a line each.
	Problems []string `json:"problems"`
}

func newSkillListCmd() *cobra.Command {
	f := &skillListFlags{}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the skills and commands craze's own agent finds",
		Long: "List the skills and commands a session of craze's own agent (--provider native) started " +
			"in this directory would have: each one's state, its folder, and what decided the state.\n\n" +
			"States are set in [skills.overrides] in config.toml. The other providers' agents find " +
			"their own skills, which this does not show.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runSkillList(cmd, *f) },
	}
	cmd.Flags().StringVarP(&f.dir, "dir", "C", "", "list for this directory (default: the current one)")
	cmd.Flags().BoolVar(&f.json, "json", false, "print one JSON object: the folders read, the skills, and what was skipped")
	return cmd
}

func runSkillList(cmd *cobra.Command, f skillListFlags) error {
	ws, err := skillDir(cmd, f.dir)
	if err != nil {
		return err
	}
	compat, problems := tui.ConfigCompatClaude()
	overrides, why := tui.ConfigSkillOverrides()
	problems = append(problems, why...)
	if err := tui.ConfigProblem(); err != nil {
		problems = append(problems, sanitizeLine(err.Error()))
	}
	rep := agent.NativeSkillReport(ws, "", compat, overrides)
	out := skillListJSON{
		Schema: skillListSchema, Provider: agent.NativeProvider().Name(), Workspace: rep.Workspace,
		Config:  skillListConfig{Path: paths.ConfigPath(), Disabled: orEmpty(disabledSkillClasses(compat)), Problems: orEmpty(problems)},
		Folders: orEmpty(rep.Folders), Skills: orEmpty(rep.Skills), Skipped: orEmpty(rep.Skipped),
		NotRead: orEmpty(rep.NotRead), Unmatched: orEmpty(rep.Unmatched), Notes: orEmpty(rep.Notes),
	}
	ignoreSIGPIPE()
	if f.json {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetEscapeHTML(false)
		err = enc.Encode(out)
	} else {
		err = writeSkillList(cmd.OutOrStdout(), out, paths.HomeDir())
	}
	if err != nil {
		return skillFail(cmd, false, err)
	}
	return nil
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// skillDir is the directory a craze skill command looks from, absolute.
func skillDir(cmd *cobra.Command, dir string) (string, error) {
	ws, err := resolveWorkspace(dir)
	if err != nil {
		if dir == "" {
			return "", exitf(1, "%s: working directory: %s", cmd.CommandPath(), sanitizeLine(err.Error()))
		}
		return "", usagef("%s: --dir must be an existing directory", cmd.CommandPath())
	}
	return filepath.Abs(ws)
}

func disabledSkillClasses(c agent.ClaudeCompat) []string {
	var off []string
	if c.NoSkills {
		off = append(off, "skills")
	}
	if c.NoCommands {
		off = append(off, "commands")
	}
	if c.NoPlugins {
		off = append(off, "plugins")
	}
	return off
}

// writeSkillList is the list for a person: the skills as a table, then the
// folders and whatever did not go as its author would expect.
func writeSkillList(w io.Writer, l skillListJSON, home string) error {
	short := func(path string) string { return sanitizeLine(shortPath(path, l.Workspace, home)) }
	var b strings.Builder
	if len(l.Skills) == 0 {
		b.WriteString("no skills or commands found\n")
	} else {
		tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "STATE\tNAME\tTYPED AS\tFOLDER\tNOTE")
		for _, s := range l.Skills {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.State, sanitizeLine(s.ID), sanitizeLine(cmp.Or(s.Command, "-")), short(s.Folder), sanitizeLine(skillListNote(s)))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if len(l.Folders) > 0 {
		b.WriteString("\nlooked in, in this order:\n")
		for _, f := range l.Folders {
			b.WriteString("  " + short(f.Path))
			switch f.Status {
			case agent.FolderMissing:
				b.WriteString("  (not there)")
			case agent.FolderSymlink:
				b.WriteString("  (a link, not followed in a project)")
			case agent.FolderUnusable:
				b.WriteString("  (not a folder, or a link that leads nowhere)")
			case agent.FolderNoAccess:
				b.WriteString("  (craze may not read it)")
			}
			b.WriteString("\n")
		}
	}
	if len(l.Skipped) > 0 {
		b.WriteString("\npassed over:\n")
		for _, s := range l.Skipped {
			b.WriteString("  " + short(s.Path) + ": " + skipWords(s, short) + "\n")
		}
	}
	if len(l.NotRead) > 0 {
		b.WriteString("\nin Claude Code's folders, which craze does not read (move or link one into ~/.craze/skills or ~/.agents/skills to use it):\n")
		for _, p := range l.NotRead {
			b.WriteString("  " + short(filepath.Dir(p)) + "\n")
		}
	}
	if len(l.Config.Disabled) > 0 {
		b.WriteString("\n[compat.claude] turns off: " + strings.Join(l.Config.Disabled, ", ") + "\n")
	}
	if len(l.Unmatched) > 0 {
		b.WriteString("\nin [skills.overrides] and not found here: " + sanitizeLine(strings.Join(l.Unmatched, ", ")) + "\n")
	}
	for _, p := range append(slices.Clone(l.Notes), l.Config.Problems...) {
		b.WriteString("\n" + sanitizeLine(p) + "\n")
	}
	// The padding tabwriter leaves before an empty last cell.
	lines := strings.Split(b.String(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	_, err := io.WriteString(w, strings.Join(lines, "\n"))
	return err
}

// skillListNote is why a skill is in its state, and what of it the model does
// not get.
func skillListNote(s agent.ReportedSkill) string {
	var notes []string
	if d := s.DecidedBy; d != nil {
		if d.By == "config" {
			notes = append(notes, "config.toml: "+d.Key)
		} else {
			notes = append(notes, "its own file: "+d.Key)
		}
	}
	if s.State == agent.SkillAuto || s.State == agent.SkillModelOnly {
		switch {
		case !s.Listed && strings.TrimSpace(s.Description) == "":
			notes = append(notes, "no description, so the model is not told of it")
		case !s.Listed:
			notes = append(notes, "past the size of the model's list")
		case !s.Described:
			notes = append(notes, "description too long for the model's list")
		}
	}
	return strings.Join(notes, "; ")
}

func skipWords(s agent.SkippedSkill, short func(string) string) string {
	switch s.Reason {
	case agent.SkipShadowed:
		return "the same name as " + short(s.By)
	case agent.SkipSameFile:
		return "the same file as " + short(s.By)
	case agent.SkipUnusable:
		return "its name or its contents cannot be used"
	case agent.SkipUnreadable:
		return "cannot be read, is a link, or is too large"
	case agent.SkipSymlink:
		return "a link, not followed in a project"
	case agent.SkipFileLimit:
		return "past the number of files craze reads"
	case agent.SkipPlugin:
		return "a plugin whose id craze cannot use"
	}
	return s.Reason
}

// shortPath is path as a person would write it: under the workspace without
// it, under the home directory with a ~.
func shortPath(path, workspace, home string) string {
	for _, root := range []struct{ dir, as string }{{workspace, ""}, {home, "~/"}} {
		if root.dir == "" {
			continue
		}
		if rel, err := filepath.Rel(root.dir, path); err == nil && filepath.IsLocal(rel) && rel != "." {
			return root.as + rel
		}
	}
	return path
}
