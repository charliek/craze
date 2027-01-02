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
			"links it into ~/.claude/skills/craze, or pass --project for a repository install. " +
			"`craze skill status` says what is installed there, and `craze skill uninstall` removes it.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return usagef("%s: unknown command; want list, set, install, status or uninstall", cmd.CommandPath())
		},
	}
	cmd.AddCommand(newSkillListCmd(), newSkillSetCmd(), newSkillInstallCmd(),
		newSkillStatusCmd(), newSkillUninstallCmd())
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
	opts, err := bundledSkillOpts(f.project)
	if err != nil {
		return skillFail(cmd, f.json, err)
	}
	opts.Claude, opts.NoClaude, opts.Force, opts.CheckPlugin = f.claude, f.noClaude, f.force, true

	res, err := installSkill(opts)
	if err != nil {
		return skillFail(cmd, f.json, err)
	}

	if f.json {
		return printSkillJSON(cmd, res)
	}
	out := cmd.OutOrStdout()
	ignoreSIGPIPE()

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

// bundledSkillOpts is craze's own skill, in the home directory or the current one.
func bundledSkillOpts(project bool) (skillInstallOpts, error) {
	opts := skillInstallOpts{
		FS: craze.CrazeSkillFS, SkillRoot: "skills/craze", SkillName: "craze",
		Version: version.Version, Project: project,
	}
	if !project {
		opts.Home = paths.HomeDir()
		return opts, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return opts, fmt.Errorf("working directory: %w", err)
	}
	opts.Cwd = cwd
	return opts, nil
}

func newSkillStatusCmd() *cobra.Command {
	var project, asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Say whether craze's bundled skill is installed, edited or outdated",
		Long: "Say whether craze's bundled skill is installed, which version wrote it, and whether " +
			"it was edited or is outdated. Changes nothing, and exits 0 whatever it finds.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := bundledSkillOpts(project)
			if err != nil {
				return skillFail(cmd, asJSON, err)
			}
			res, err := skillStatus(opts)
			if err != nil {
				return skillFail(cmd, asJSON, err)
			}
			if asJSON {
				return printSkillJSON(cmd, res)
			}
			return printSkillText(cmd, res.Skills[0].text())
		},
	}
	cmd.Flags().BoolVar(&project, "project", false, "look in the current directory instead of $HOME")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object describing what is installed")
	return cmd
}

func newSkillUninstallCmd() *cobra.Command {
	var project, force, asJSON bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove craze's bundled skill and the Claude Code link to it",
		Long: "Remove the copy that `craze skill install` wrote and the Claude Code symlink to it. " +
			"Refuses an edited copy unless --force is given, and always refuses one that craze did not write. " +
			"Nothing to remove is a success.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := bundledSkillOpts(project)
			if err != nil {
				return skillFail(cmd, asJSON, err)
			}
			opts.Force = force
			res, err := uninstallSkill(opts)
			if err != nil {
				return skillFail(cmd, asJSON, err)
			}
			if asJSON {
				return printSkillJSON(cmd, res)
			}
			if res.Note != "" {
				fmt.Fprintf(errWriter(cmd), "craze skill uninstall: note: %s\n", sanitizeLine(res.Note))
			}
			return printSkillText(cmd, res.Skills[0].text())
		},
	}
	cmd.Flags().BoolVar(&project, "project", false, "remove it from the current directory instead of $HOME")
	cmd.Flags().BoolVar(&force, "force", false, "remove the copy even if it was edited")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object describing what was removed")
	return cmd
}

func (e skillStatusEntry) text() string {
	switch e.State {
	case skillMissing:
		return fmt.Sprintf("craze skill is not installed at %s\n", e.Dir)
	case skillUnmanaged:
		return fmt.Sprintf("%s was not written by craze\n", e.Dir)
	}
	text := "craze skill " + e.InstalledVersion
	if e.Outdated {
		text += ", outdated"
	}
	if e.Edited == nil {
		text += ", possibly edited"
	} else if *e.Edited {
		text += ", edited"
	}
	text += fmt.Sprintf("\n  dir:  %s\n", e.Dir)
	if e.Link != "" {
		text += fmt.Sprintf("  link: %s\n", e.Link)
	}
	return text
}

func (u skillUninstalled) text() string {
	if u.Status == "absent" {
		return fmt.Sprintf("craze skill is not installed at %s\n", u.Dir)
	}
	text := fmt.Sprintf("removed craze skill\n  dir:  %s\n", u.Dir)
	if u.Link != "" {
		text += fmt.Sprintf("  link: %s\n", u.Link)
	}
	return text
}

func printSkillJSON(cmd *cobra.Command, res any) error {
	ignoreSIGPIPE()
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetEscapeHTML(false)
	if err := enc.Encode(res); err != nil {
		return skillFail(cmd, false, err)
	}
	return nil
}

func printSkillText(cmd *cobra.Command, text string) error {
	ignoreSIGPIPE()
	if _, err := fmt.Fprint(cmd.OutOrStdout(), text); err != nil {
		return skillFail(cmd, false, err)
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
