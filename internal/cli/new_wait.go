package cli

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/retired"
	"github.com/charliek/craze/internal/tui"
)

// craze new --wait (plan 041 §3.2, W2): another path than plain craze new's.
// No hub and no session.create (P1): the session's host is spawned here,
// directly, as the TUI's launcher spawns one (spawnHost, serveSpec) — with
// the session flags given, --no-host-status, the hidden --unattended
// (unattended.go), the environment the hub hands its hosts (hub.ChildEnv: no
// CRAZE_PROVIDER, CRAZE_AGENT_BIN, TMUX, HERDR_* …) and no --agent-bin, so
// the agent binary is `[agents]`'s or PATH's, as a hub-created host's is. It
// is detached in a session of its own (setsid), so it outlives the command
// and the process group that ran it, and started through an intermediate
// that leaves it out of the command's process tree (spawnOptions.reparent,
// X32), so a signal for that whole tree — Claude Code's TaskStop — reaches
// the command alone, which cancels its own turn, and the session goes on;
// -C defaults to the current directory.
//
// Then the command is the waiter's (§3.1): it attaches, sends the prompt
// (PROMPT…, --prompt-file, or stdin: prompt_input.go) once the attachment's
// incarnation is proven, and follows the prompt's turn to its end, printing
// the result as craze wait does — exit 0 completed, 3 failed or cancelled, 4
// needs_input, 5 running at --timeout, 1 craze's own failure. Before its
// prompt was sent, a signal stops the session the command spawned and reports
// it `cancelled` (exit 3), and --timeout's end stops it too (exit 1); a
// provider that cannot start is exit 1 with the host's words. The session
// runs on once its turn ends, for craze send to continue, unless
// --exit-after-turn ends it with its result (promptJob.endWithTurn).

// newWhat names craze new in its lines.
const newWhat = "craze new"

// runNewWait is craze new --wait (the file's comment): the flags, the
// provider, the directory and the prompt all checked before anything is
// spawned.
func runNewWait(cmd *cobra.Command, f *newFlags, args []string, sigs <-chan os.Signal) error {
	started := time.Now()
	switch {
	case f.fast && f.noFast:
		return usagef("craze new: --fast and --no-fast are mutually exclusive")
	case f.plan && f.ask:
		return usagef("craze new: --plan and --ask are mutually exclusive")
	case f.webSearch && f.noWebSearch:
		return webFlagsExclusive("craze new")
	case f.timeout < 0:
		return usagef("craze new: --timeout must not be negative")
	case f.maxMessage < 0:
		return usagef("craze new: --max-message must not be negative")
	}
	if err := checkSessionFile(cmd, newWhat, f.sessionFile); err != nil {
		return err
	}
	if err := f.prompt.check(cmd, newWhat, args); err != nil {
		return err
	}
	// --title as plain craze new takes it (newTitle: the hub's own
	// normalization), handed to the host this spawns as its --title, which
	// is what the hub's create hands its own (plan 043 D8).
	title, err := newTitle(cmd, f)
	if err != nil {
		return err
	}
	// An explicit --provider by its id alone, as plain craze new checks it
	// (plan 037 LC-4).
	provider := strings.TrimSpace(f.provider)
	if provider != "" {
		if err := f.checkNamedProvider(provider); err != nil {
			return err
		}
	}
	// The default a hub-created session would have had, read once: what the
	// guard checks is what starts. config.toml's provider (the hub's own
	// hubCreates rule), never CRAZE_PROVIDER, which the host's environment
	// does not carry.
	configured := ""
	if provider == "" {
		configured = strings.TrimSpace(tui.ConfigProvider())
		// A retired default resolves to its successor, said on stderr (plan
		// 060 A2): config.toml is left as it is, and nothing is persisted.
		if r, ok := retired.Lookup(configured); ok {
			warnRetiredProvider(cmd.ErrOrStderr(), configured, configSource)
			configured = r.Successor
		}
	}
	// The self-delegation guard (plan 052 § J2, R2-6), on the provider this
	// starts — before the prompt is read, so a refused --remove-prompt-file
	// keeps its file. An unknown or missing default is its own error below.
	if err := selfDelegation(cmp.Or(provider, configured), f.allowSame); err != nil {
		return err
	}
	stdout := cmd.OutOrStdout()
	// craze new's rule: a stdout whose reader has gone fails its write rather
	// than kill the command before its stderr line.
	ignoreSIGPIPE()
	r := newPromptJob(cmd, newWhat, "", true, started, f.timeout, f.json, f.maxMessage, sigs)
	defer r.close()
	// A --web-search that cannot be honoured (plan 051 F.2, S2) is refused
	// before the prompt is read, so --prompt-file and --remove-prompt-file's
	// file are left as they were, and ahead of the model check below, which
	// it wins over (no model notice is said).
	if err := newWaitWebCheck(f, cmp.Or(provider, configured)); err != nil {
		return failJSON(stdout, r.out, err)
	}
	// Under --timeout and the signals, as the rest of the command (C3 review
	// r1, 6), and before anything is spawned.
	text, err := f.prompt.read(r.ctx, cmd, newWhat, args, r.signalled)
	if err != nil {
		return failJSON(stdout, r.out, err)
	}
	r.text = text
	r.exitAfterTurn, r.file = f.exitAfterTurn, newSessionFile(f.sessionFile)
	r.file.clear()
	fail := func(kind errkind.Kind, format string, a ...any) error {
		return failJSON(stdout, r.out, kindf(kind, newWhat+": "+format, a...))
	}
	dir := f.dir
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fail(errkind.Workspace, "the current directory: %v", err)
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fail(errkind.Workspace, "%s: %v", dir, err)
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return fail(errkind.Workspace, "%s is not a directory", abs)
	}
	if provider == "" {
		provider = configured
		if provider == "" {
			return fail(errkind.Config, "no default provider yet; pass --provider %s", newProviderChoices)
		}
		p, err := agent.ProviderByName(provider)
		if err != nil {
			return fail(errkind.Config, "config.toml's provider %q is not one this craze knows; pass --provider %s", provider, newProviderChoices)
		}
		if err := f.refuseFast(p); err != nil {
			return err
		}
	}
	if provider == agent.NativeProvider().Name() {
		// The pre-check (plan 050 C2, modelcheck.go): what the host would
		// refuse of --model, and the strict --effort and --fast, refused here
		// before a host is spawned, with a reason a program reads.
		// The alias it matched is what the notices are about, a refusal's too.
		asked, err := nativeStartCheck(r.ctx, newWhat, strings.TrimSpace(f.model), strings.TrimSpace(f.effort), f.fast)
		r.out.asked = asked
		if err != nil {
			return failJSON(stdout, r.out, err)
		}
	}
	flags := tuiFlags{workspace: abs, provider: provider, model: strings.TrimSpace(f.model), effort: strings.TrimSpace(f.effort),
		fast: f.fast, noFast: f.noFast, webSearch: f.webSearch, noWebSearch: f.noWebSearch,
		force: !f.noForce, noForce: f.noForce, ask: f.ask, plan: f.plan, noHostStatus: true}
	// No model: --model is only what was asked for, which the agent may yet
	// refuse, and a result says the model once the session has said it.
	r.session = resultSession{provider: provider}
	ref, err := r.spawn(spawnOptions{env: r.env, flags: flags, unattended: true, hubEnv: true, reparent: true, title: title}, true)
	if err != nil {
		return r.failBefore(spawnExit(newWhat, err))
	}
	r.session.id = ref.entry.CrazeSessionID
	if err := r.file.host(newWhat, ref.entry); err != nil {
		return r.failBefore(err)
	}
	newWaitHostKnown(r)
	conn, err := dialWait(r.ctx, ref.entry, ref.entry.CrazeSessionID, newWhat, nil)
	if err != nil {
		return r.failBefore(err)
	}
	// The detach as the command exits ends at a signal the waiter did not
	// take (runWait's rule).
	defer conn.close(r.relayed)
	return r.waitFor(conn)
}

// newWaitWebCheck is craze new --wait's web search refusal (plan 051 S2): with
// --web-search, the provider the session would start on — explicit, already
// checked, else config.toml's, as the default below resolves it — and the
// refusal half of the web decision (webStartCheck), given now and unattended.
// A missing or unknown default provider is left to its own error, later.
func newWaitWebCheck(f *newFlags, provider string) error {
	if !f.webSearch {
		return nil
	}
	if provider == "" {
		provider = tui.ConfigProvider()
	}
	if provider == "" {
		return nil
	}
	p, err := agent.ProviderByName(provider)
	if err != nil {
		return nil
	}
	return webStartCheck(newWhat, agent.WebFlagOn, agent.WebFlagGiven, false, p)
}

// newWaitHostKnown sees the host known and --session-file written, nothing dialled:
// a no-op, and the barrier a test sends a signal at when it means one that comes
// before the prompt, with that file there to be taken away.
var newWaitHostKnown = func(*promptJob) {}

// spawnExit is a failed spawn (spawnHost) as command what's exit 1: the
// spawn's own line — the host's words, and where its log is — under the
// command's name rather than craze's.
func spawnExit(what string, err error) error {
	var se *spawnError
	if !errors.As(err, &se) {
		return &exitError{code: 1, msg: what + ": " + sanitizeLine(err.Error()), cause: err, kind: errkind.StartFailed}
	}
	// A refusal is the host's own line, "craze serve: …" (choiceRefusal): of
	// what the host was asked to run, which it will refuse again.
	kind := errkind.StartFailed
	if se.kind == spawnRefused {
		kind = errkind.Config
	}
	msg := strings.TrimPrefix(strings.TrimPrefix(sanitizeLine(se.msg), "craze: "), "craze serve: ")
	return &exitError{code: 1, msg: what + ": " + msg, cause: err, kind: kind}
}
