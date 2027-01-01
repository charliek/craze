package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/charliek/craze"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/paths"
	"github.com/charliek/craze/internal/version"
)

type skillInstallFlags struct {
	noClaude bool
	project  bool
	claude   bool
	force    bool
	json     bool
}

func newSkillCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill",
		Short: "List skills, turn them on and off, and install craze's own",
		Long: "See which skills and commands craze's own agent (--provider native) finds here, " +
			"turn them on and off one by one, and install the skill that teaches other agents to use craze.\n\n" +
			"`craze skill list` shows each one with its state and the folder it comes from. " +
			"`craze skill set <name> off` turns one off. " +
			"`craze skill install` writes craze's bundled skill to ~/.agents/skills/craze/ and " +
			"links it into ~/.claude/skills/craze, or pass --project for a repository install.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return usagef("%s: unknown command; want list, set or install", cmd.CommandPath())
		},
	}
	cmd.AddCommand(newSkillListCmd(), newSkillSetCmd(), newSkillInstallCmd())
	return cmd
}

func newSkillInstallCmd() *cobra.Command {
	f := &skillInstallFlags{}
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install or refresh craze's bundled skill in ~/.agents/skills/craze",
		Long: "Install craze's bundled skill (SKILL.md and references/commands.md) into " +
			"~/.agents/skills/craze/ and create a per-skill symlink at ~/.claude/skills/craze.\n\n" +
			"Pass --no-claude to skip the Claude Code symlink (for example if you already use " +
			"the Craze Claude Code plugin). Pass --project to write ./.agents/skills/craze/ " +
			"in the current directory (without a ./.claude/skills/craze symlink unless --claude is also set). " +
			"Refuses to overwrite an unmanaged directory, file or foreign symlink unless --force is given.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSkillInstall(cmd, *f)
		},
	}
	cmd.Flags().BoolVar(&f.noClaude, "no-claude", false, "write canonical files only; do not create the Claude symlink")
	cmd.Flags().BoolVar(&f.project, "project", false, "install into ./.agents/skills/craze in the current directory instead of $HOME")
	cmd.Flags().BoolVar(&f.claude, "claude", false, "also create the .claude/skills/craze symlink (default for user scope; opt-in for --project)")
	cmd.Flags().BoolVar(&f.force, "force", false, "replace an existing unmanaged directory, file or foreign symlink")
	cmd.Flags().BoolVar(&f.json, "json", false, "print one JSON object describing the install")
	return cmd
}

func runSkillInstall(cmd *cobra.Command, f skillInstallFlags) error {
	if f.claude && f.noClaude {
		return usagef("craze skill install: --claude and --no-claude cannot be combined")
	}
	var home, cwd string
	var err error
	if f.project {
		cwd, err = os.Getwd()
		if err != nil {
			return skillFail(cmd, f.json, fmt.Errorf("working directory: %w", err))
		}
	} else {
		home = paths.HomeDir()
	}

	res, err := installSkill(skillInstallOpts{
		Home:        home,
		Cwd:         cwd,
		FS:          craze.CrazeSkillFS,
		SkillRoot:   "skills/craze",
		SkillName:   "craze",
		Version:     version.Version,
		Project:     f.project,
		Claude:      f.claude,
		NoClaude:    f.noClaude,
		Force:       f.force,
		CheckPlugin: true,
	})
	if err != nil {
		return skillFail(cmd, f.json, err)
	}

	out := cmd.OutOrStdout()
	ignoreSIGPIPE()
	if f.json {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			return skillFail(cmd, false, err)
		}
		return nil
	}

	if _, err := fmt.Fprintf(out, "%s craze skill (%s)\n", res.Status, res.Scope); err != nil {
		return skillFail(cmd, false, err)
	}
	if _, err := fmt.Fprintf(out, "  dir:  %s (%d files)\n", res.Dir, len(res.Files)); err != nil {
		return skillFail(cmd, false, err)
	}
	if res.Link != "" {
		if _, err := fmt.Fprintf(out, "  link: %s -> %s\n", res.Link, res.Target); err != nil {
			return skillFail(cmd, false, err)
		}
	}
	if res.Note != "" {
		fmt.Fprintf(errWriter(cmd), "craze skill install: note: %s\n", sanitizeLine(res.Note))
	}
	return nil
}

// skillFail is a craze skill command's failure: one line on stderr, and under
// --json the error object on stdout as well.
func skillFail(cmd *cobra.Command, asJSON bool, err error) error {
	msg := cmd.CommandPath() + ": " + sanitizeLine(err.Error())
	if asJSON {
		b, merr := json.Marshal(failureBody{Error: kindError(msg, errkind.Internal)})
		if merr == nil {
			ignoreSIGPIPE()
			_, _ = cmd.OutOrStdout().Write(append(b, '\n'))
		}
		return &exitError{code: 1, msg: msg, reported: true}
	}
	return exitf(1, "%s", msg)
}
