package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/retired"
	"github.com/charliek/craze/internal/tui"
)

const envProvider = "CRAZE_PROVIDER"

// providerIDs names every registered provider for the flag usage and the
// unknown-provider error. Computed so a new provider cannot be announced in
// one message and forgotten in the other.
var providerIDs = joinOr(agent.ProviderNames())

// joinOr joins names as a choice rather than a list: "" for none, the bare
// name for one, "a or b" (no comma) for two, and an Oxford "a, b, or c" for
// three or more.
func joinOr(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " or " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + ", or " + names[len(names)-1]
	}
}

// joinOrPlain is joinOr without the Oxford comma: "a, b, c or d", the
// spelling of a sentence that already has commas of its own (craze new's
// no-default refusal).
func joinOrPlain(names []string) string {
	if len(names) < 3 {
		return joinOr(names)
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// unknownProviderError is every command's refusal of a --provider that names
// no provider: a usage error that quotes the value — a recognised flag's,
// given on purpose — and lists the ids. A retired id (internal/retired) is
// refused the same way, with its note after: what to run instead (plan 060
// A2).
func unknownProviderError(id string) error {
	return usageKindf(errkind.Config, "craze: unknown provider %q (want %s)%s", id, providerIDs, retiredSuffix(id))
}

// retiredSuffix is "; <note>" for a retired provider id, "" for any other:
// what a refusal naming the id appends to its own words.
func retiredSuffix(id string) string {
	if note := retired.Note(id); note != "" {
		return "; " + note
	}
	return ""
}

type resolvedProvider struct {
	Provider agent.Provider
	Locked   bool
	Fallback bool
}

func registerProviderFlag(cmd *cobra.Command, dst *string) {
	cmd.Flags().StringVar(dst, "provider", "", providerUsage(agent.Providers()))
}

// providerUsage is --provider's help: every listed provider, grouped by its
// transport — "grok, claude, antigravity (ACP agents), codex (codex
// app-server), or native (runs inside craze)". Computed from the registry, as
// providerIDs is, so a new provider cannot be named in one and missing from
// the other. "Runs inside craze" is the refusal's own wording (refuseInProcess)
// and not "harness", an implementation word the root --help must not carry
// (TestRootHelpNamesNativeOnceAndNeverTheHarness).
func providerUsage(ps []agent.Provider) string {
	var acp, codex, own []string
	for _, p := range ps {
		switch p.Transport() {
		case agent.TransportInProcess:
			own = append(own, p.Name())
		case agent.TransportCodex:
			codex = append(codex, p.Name())
		default:
			acp = append(acp, p.Name())
		}
	}
	var groups []string
	if len(acp) > 0 {
		groups = append(groups, strings.Join(acp, ", ")+" (ACP agents)")
	}
	if len(codex) > 0 {
		groups = append(groups, strings.Join(codex, ", ")+" (codex app-server)")
	}
	if len(own) > 0 {
		groups = append(groups, strings.Join(own, ", ")+" (runs inside craze)")
	}
	return "provider: " + joinOr(groups)
}

func resolveProvider(cmd *cobra.Command, flag string, stderr io.Writer, hermetic bool) (resolvedProvider, error) {
	locked := hermetic
	if cmd != nil && cmd.Flags().Changed("provider") {
		locked = true
		if id := strings.TrimSpace(flag); id != "" {
			p, err := agent.ProviderByName(id)
			if err != nil {
				return resolvedProvider{}, unknownProviderError(id)
			}
			return resolvedProvider{Provider: p, Locked: true}, nil
		}
	}
	if hermetic {
		return resolvedProvider{Provider: agent.DefaultProvider(), Locked: true}, nil
	}
	if env := strings.TrimSpace(os.Getenv(envProvider)); env != "" {
		p, err := agent.ProviderByName(env)
		if err != nil {
			return resolvedProvider{Provider: defaultFor(stderr, env, envProvider), Locked: locked, Fallback: true}, nil
		}
		return resolvedProvider{Provider: p, Locked: locked}, nil
	}
	if cfg := strings.TrimSpace(tui.ConfigProvider()); cfg != "" {
		p, err := agent.ProviderByName(cfg)
		if err != nil {
			return resolvedProvider{Provider: defaultFor(stderr, cfg, configSource), Locked: locked, Fallback: true}, nil
		}
		return resolvedProvider{Provider: p, Locked: locked}, nil
	}
	return resolvedProvider{Provider: agent.DefaultProvider(), Locked: locked}, nil
}

// configSource names config.toml in the retired-provider warning.
const configSource = "config.toml"

// defaultFor is the provider a default path goes on with when the id it was
// given (from source: config.toml or $CRAZE_PROVIDER) names none this craze
// has, after saying so on w: a retired id's successor with the retired
// warning (plan 060 A2), any other id the default provider with the
// unknown-provider one. It is a fallback either way — never persisted, and
// the config file is never rewritten.
func defaultFor(w io.Writer, id, source string) agent.Provider {
	if r, ok := retired.Lookup(id); ok {
		if p, err := agent.ProviderByName(r.Successor); err == nil {
			warnRetiredProvider(w, id, source)
			return p
		}
	}
	warnUnknownProvider(w, id)
	return agent.DefaultProvider()
}

// envAgentBin is the environment's --agent-bin, read by acp's binary lookup.
const envAgentBin = "CRAZE_AGENT_BIN"

// agentBin is how a session finds its agent binary: the two fields of
// agent.Options that say it (apply).
type agentBin struct {
	// path is agent.Options.Binary: "" for the lookup's own order.
	path string
	// noEnv is agent.Options.NoBinaryEnv: CRAZE_AGENT_BIN is not this
	// session's, and the lookup leaves it out.
	noEnv bool
}

// apply sets the binary on opts.
func (b agentBin) apply(opts *agent.Options) {
	opts.Binary, opts.NoBinaryEnv = b.path, b.noEnv
}

// resolves reports whether p's binary resolves under b — the lookup p's
// session would make — for the startup picker (pickerProviders).
func (b agentBin) resolves(p agent.Provider) bool {
	if b.noEnv {
		return p.BinaryResolvesNoEnv(b.path)
	}
	return p.BinaryResolves(b.path)
}

// agentBinary is the agent binary a session of p starts with (plan 032
// §3.11, P7), in order: the launch's --agent-bin (flag), else
// CRAZE_AGENT_BIN — both only when p is the launch's own provider — then
// `[agents].<p>` in config.toml, then p's own PATH candidates. launch is the
// provider the command line resolved its own session to: --provider, else
// $CRAZE_PROVIDER, else the config's, else grok — the startup picker's
// preselection, so another provider picked there is another provider — and
// for a load (--continue, the resume picker's row) the row's, whose provider
// a load always takes. CRAZE_AGENT_BIN is left to the agent's own lookup,
// which reads it exactly as it always has, whenever it is p's; every other
// case resolves without it. A why line from the config goes to diag, which
// may be nil. An in-process provider has no binary, and gets none.
func agentBinary(p, launch agent.Provider, flag string, diag io.Writer) agentBin {
	if p.InProcess() {
		return agentBin{}
	}
	if p.Name() == launch.Name() {
		if flag != "" {
			return agentBin{path: flag}
		}
		if os.Getenv(envAgentBin) != "" {
			return agentBin{}
		}
	}
	path, why := tui.ConfigAgentBin(p.Name())
	if why != "" && diag != nil {
		fmt.Fprintln(diag, "craze: "+why)
	}
	return agentBin{path: path, noEnv: true}
}

// ownsAgentBin reports whether a host of p, spawned by a launch whose own
// provider is launch, takes the launch's --agent-bin and CRAZE_AGENT_BIN
// (agentBinary's rule): the launcher passes the flag to such a host, and to
// no other, and leaves the variable out of every other host's environment
// (plan 032 §3.11, P7).
func ownsAgentBin(p, launch agent.Provider) bool {
	return !p.InProcess() && p.Name() == launch.Name()
}

// refuseInProcess is the usage error for asking an in-process provider for
// something it has not got (plan 018 §3.4): an agent binary, from --agent-bin
// or CRAZE_AGENT_BIN, has nothing to be spawned as, and a mode (--ask or
// --plan, as mode) needs modes to map onto — silently ignoring a requested plan
// mode would be worse than refusing it. cmd is the command's name as its other
// usage errors spell it. It is nil for every provider craze spawns.
//
// The mode half is keyed on the capability rather than on "in-process", which
// is what lets native take --plan and --ask from H5 on while an in-process
// provider without modes is still refused (plan 023 §3.6). One function covers
// all three callers — prompt, a fresh TUI session and frame, which has no mode
// flag of its own and passes "" — so `craze --provider native --plan` switches
// plan mode on in the TUI path too. A load asks it of the loaded row's own
// provider, whatever was resolved: --continue of its row, and the resume
// picker of the row chosen, both before anything is claimed (plan 028 §3.5).
// The provider picker asks it of the provider chosen, before that is started
// or persisted (C19a): the resolved default is not the only one it can start.
//
// The environment variable counts exactly as acp reads it — set and
// non-empty — so a run the refusal lets through could never have spawned that
// binary either.
func refuseInProcess(cmd string, p agent.Provider, agentBin, mode string) error {
	if !p.InProcess() {
		return nil
	}
	switch {
	case agentBin != "":
		return usagef("%s: --agent-bin cannot be used with provider %s, which runs inside craze", cmd, p.Name())
	case os.Getenv(envAgentBin) != "":
		return usagef("%s: %s cannot be used with provider %s, which runs inside craze; unset it", cmd, envAgentBin, p.Name())
	case mode != "" && !p.Capabilities().Modes:
		return usagef("%s: --%s cannot be used with provider %s, which has no modes", cmd, mode, p.Name())
	}
	return nil
}

// refuseFast is the usage error for --fast on a provider that refuses it
// (plan 052 § D3): claude's fast mode bills as extra usage on a Claude plan.
// cmd is the command's name as its other usage errors spell it. --no-fast
// and neither flag pass.
func refuseFast(cmd string, p agent.Provider, fast *bool) error {
	if fast == nil || !*fast || !p.RefusesFast() {
		return nil
	}
	return usagef("%s: --fast cannot be used with provider %s: %s", cmd, p.Name(), agent.FastBillsExtra)
}

// knownProvider is the session index's view of the registry: a row whose
// provider id this build does not know is kept in the file but never offered
// (§3.2), because craze has no way to start it. A provider that is not
// resumable counts as unknown here (plan 028 §3.5): craze cannot load its
// sessions, so a row naming one — which craze never writes, but the index is
// user-editable JSON — is kept and never offered by --continue or --resume
// either. Hidden is not the question: before D-65 listed it, native was
// hidden and its rows still loaded.
func knownProvider(id string) bool {
	p, err := agent.ProviderByName(id)
	return err == nil && p.Resumable()
}

// providerFlagExplicit is "--provider was passed, and named something". It is
// what filters the session index and what lets a load still write the
// persisted default — both are about a choice the user made on this command
// line, which is why an id out of the environment or the config file does not
// count (§3.1).
func providerFlagExplicit(cmd *cobra.Command, flag string) bool {
	return cmd != nil && cmd.Flags().Changed("provider") && strings.TrimSpace(flag) != ""
}

func warnUnknownProvider(w io.Writer, id string) {
	if w == nil {
		return
	}
	fmt.Fprintf(w, "craze: unknown provider %q, using %s\n", id, agent.DefaultProvider().Name())
}

// warnRetiredProvider is the retired id's warning (retired.Warning) on w, for
// a default path that was given id from source.
func warnRetiredProvider(w io.Writer, id, source string) {
	if w == nil {
		return
	}
	fmt.Fprintln(w, "craze: "+retired.Warning(id, source))
}

// persistProvider writes the provider craze prompt just started as the default
// for the next plain craze. A fallback is not a choice, so it is not written;
// nor is a hidden provider, so trying one once never changes what a plain
// craze starts (plan 018 §3.4). The TUI's own write on startedMsg skips it the
// same way.
func persistProvider(r resolvedProvider) error {
	if r.Fallback || r.Provider.Hidden() {
		return nil
	}
	return tui.SaveProvider(r.Provider.Name())
}
