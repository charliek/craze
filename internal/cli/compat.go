package cli

import (
	"fmt"
	"io"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/tui"
)

// compatClaude is craze's [compat.claude] table as a session's Options carry
// it (plan 022 §3.5): which classes of Claude's own content a native session
// reads. Every key defaults to true, so a run with no config file, or with no
// such table, gets everything — and a value that is not a bool gets the
// default and one line on craze's own lane, because a typo there would
// otherwise look like craze having lost the user's instructions.
//
// diag is the same lane journalDir writes on: the TUI's deferred craze
// stream, headless craze's stderr. Unlike the journal's directory this is read
// at each session the run builds rather than once, since a run that rebuilds a
// session after a provider switch is a run that should see the config as it is
// then; the only cost is that a config with a typo in it says so once per
// session rather than once per run.
func compatClaude(diag io.Writer) agent.ClaudeCompat {
	c, why := tui.ConfigCompatClaude()
	for _, line := range why {
		if diag != nil {
			fmt.Fprintf(diag, "craze: %s\n", line)
		}
	}
	return c
}

// skillOverrides is craze's [skills.overrides] table as a session's options
// carry it: which skills and commands are off or run only when typed. An entry
// craze cannot use changes nothing and is said on the same lane, since a
// mistyped "off" otherwise reads as a switch that does not work.
func skillOverrides(diag io.Writer) agent.SkillOverrides {
	o, why := tui.ConfigSkillOverrides()
	for _, line := range why {
		if diag != nil {
			fmt.Fprintf(diag, "craze: %s\n", line)
		}
	}
	return o
}

// providerRetries is `provider_retries` as a session's options carry it, a line
// on the same lane when craze cannot use the value.
func providerRetries(diag io.Writer) *int {
	n, why := tui.ConfigProviderRetries()
	if why != "" && diag != nil {
		fmt.Fprintf(diag, "craze: %s\n", why)
	}
	return &n
}

// openAITransport passes the config setting to the session and reports any
// invalid value on craze's diagnostic stream.
func openAITransport(diag io.Writer) string {
	mode, why := tui.ConfigOpenAITransport()
	if why != "" && diag != nil {
		fmt.Fprintf(diag, "craze: %s\n", why)
	}
	return mode
}
