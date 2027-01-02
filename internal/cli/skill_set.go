package cli

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/tui"
)

type skillSetFlags struct {
	dir    string
	dryRun bool
	json   bool
}

// skillSetJSON is `craze skill set --json`.
type skillSetJSON struct {
	Schema int `json:"schema"`
	// Name is the name given, State the state asked for, and Previous the one
	// its own line in the table held, absent for no line.
	Name     string           `json:"name"`
	State    agent.SkillState `json:"state"`
	Previous agent.SkillState `json:"previous,omitempty"`
	Changed  bool             `json:"changed"`
	DryRun   bool             `json:"dryRun"`
	Config   string           `json:"config"`
	// Matches is what the name covers in this directory, each with the state
	// it comes to.
	Matches []skillSetMatch `json:"matches"`
	Notes   []string        `json:"notes"`
}

type skillSetMatch struct {
	ID    string           `json:"id"`
	State agent.SkillState `json:"state"`
}

// skillNameRE is a name as the table takes one: a skill's, or source:name, in
// the class every name craze offers is made of.
var skillNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]+(:[A-Za-z0-9_-]+)?$`)

func newSkillSetCmd() *cobra.Command {
	f := &skillSetFlags{}
	cmd := &cobra.Command{
		Use:   "set <name> auto|manual|off",
		Short: "Turn one skill on or off for craze's own agent",
		Long: "Set one skill or command's state for new sessions of craze's own agent (--provider native), " +
			"in [skills.overrides] in config.toml. Nothing else in the file changes.\n\n" +
			"auto:   the model may start it, and so may you (the default)\n" +
			"manual: it runs only when you type its name\n" +
			"off:    it is gone from the slash menu and from the model's list\n\n" +
			"A bare name covers this project's skill and your own. project:<name>, user:<name> and " +
			"<plugin>:<name> cover one, and `craze skill list` shows each one's.",
		Example: "  craze skill set deploy manual\n  craze skill set craze:craze off\n  craze skill set deploy auto",
		// Counted in RunE, which runs after the root's check of the environment.
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 2 {
				return usagef("%s: takes a skill's name and a state: auto, manual or off", cmd.CommandPath())
			}
			return runSkillSet(cmd, *f, args[0], args[1])
		},
	}
	cmd.Flags().StringVarP(&f.dir, "dir", "C", "", "look for the skill from this directory (default: the current one)")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "say what would change and write nothing")
	cmd.Flags().BoolVar(&f.json, "json", false, "print one JSON object describing the change")
	return cmd
}

func runSkillSet(cmd *cobra.Command, f skillSetFlags, name, to string) error {
	name = strings.TrimPrefix(name, "/")
	if !skillNameRE.MatchString(name) {
		return usagef("%s: the name must be a skill's, or <source>:<name>, as craze skill list shows it", cmd.CommandPath())
	}
	state, ok := agent.ParseSkillState(to)
	if !ok {
		return usagef("%s: the state must be auto, manual or off", cmd.CommandPath())
	}
	ws, err := skillDir(cmd, f.dir)
	if err != nil {
		return err
	}
	compat, _ := tui.ConfigCompatClaude()
	before, _ := tui.ConfigSkillOverrides()
	// A plugin's skill is typed by its bare name and turned off by its full
	// one. A bare name that is only a plugin's would be written, do nothing and
	// read as done.
	if plugins := onlyPlugins(agent.NativeSkillReport(ws, "", compat, before), name); len(plugins) > 0 {
		return usagef("%s: that is a plugin's skill, which is set by its full name: %s", cmd.CommandPath(), strings.Join(plugins, " or "))
	}
	ch, err := tui.SetSkillOverride(name, state, f.dryRun)
	if err != nil {
		return skillFail(cmd, f.json, err)
	}
	out := skillSetJSON{
		Schema: skillListSchema, Name: name, State: state, Previous: ch.Previous, Changed: ch.Changed, DryRun: f.dryRun, Config: ch.Path,
	}
	overrides, _ := tui.ConfigSkillOverrides()
	if f.dryRun {
		overrides = overrides.With(name, state)
	}
	rep := agent.NativeSkillReport(ws, "", compat, overrides)
	out.Matches, out.Notes = skillSetMatches(rep, name, state)

	ignoreSIGPIPE()
	w := cmd.OutOrStdout()
	if f.json {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			return skillFail(cmd, false, err)
		}
		return nil
	}
	if _, err := fmt.Fprintln(w, skillSetWords(out, before.For(name))); err != nil {
		return skillFail(cmd, false, err)
	}
	for _, n := range out.Notes {
		fmt.Fprintf(errWriter(cmd), "%s: note: %s\n", cmd.CommandPath(), sanitizeLine(n))
	}
	return nil
}

// skillSetWords is the change in a line. was is what the table gave the name
// before, by its own line or its bare name's.
func skillSetWords(s skillSetJSON, was agent.SkillState) string {
	switch {
	case !s.Changed:
		return fmt.Sprintf("%s is already %s; nothing to change", s.Name, s.State)
	case s.DryRun:
		return fmt.Sprintf("%s would be %s in new sessions (now %s); nothing was written", s.Name, s.State, was)
	}
	return fmt.Sprintf("%s is %s in new sessions (was %s)", s.Name, s.State, was)
}

// onlyPlugins is the full names of the plugins' skills called name, where name
// is a bare one and no skill of the project's or the user's has it.
func onlyPlugins(rep agent.SkillReport, name string) []string {
	var plugins []string
	for _, s := range rep.Skills {
		if agent.SkillOverrideKey(s.Name) != agent.SkillOverrideKey(name) {
			continue
		}
		if s.Source == "project" || s.Source == "user" {
			return nil
		}
		plugins = append(plugins, s.ID)
	}
	return plugins
}

// skillSetMatches is what name covers in rep, and what is worth saying about
// that: a name that covers nothing here, and a skill the setting does not have
// the last word on.
func skillSetMatches(rep agent.SkillReport, name string, state agent.SkillState) ([]skillSetMatch, []string) {
	matches, notes := []skillSetMatch{}, []string{}
	key := agent.SkillOverrideKey(name)
	for _, s := range rep.Skills {
		bare := (s.Source == "project" || s.Source == "user") && agent.SkillOverrideKey(s.Name) == key
		if agent.SkillOverrideKey(s.ID) != key && !bare {
			continue
		}
		matches = append(matches, skillSetMatch{ID: s.ID, State: s.State})
		if s.State == state {
			continue
		}
		switch d := s.DecidedBy; {
		case d == nil:
		case d.By == "config":
			if agent.SkillOverrideKey(d.Key) == key {
				// Manual on a skill its file hides from the menu: nobody is left
				// to start it.
				notes = append(notes, fmt.Sprintf("%s comes to %s: its own file keeps it out of the menu, so there is no typing it", s.ID, s.State))
			} else {
				notes = append(notes, fmt.Sprintf("%s stays %s: config.toml names it in full, as %s", s.ID, s.State, d.Key))
			}
		default:
			notes = append(notes, fmt.Sprintf("%s stays %s: its own file sets %s", s.ID, s.State, d.Key))
		}
	}
	if len(matches) == 0 {
		notes = append(notes, "no skill of that name is found from this directory; the setting is kept for where there is one")
	}
	return matches, notes
}
