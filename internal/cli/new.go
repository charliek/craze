package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/engine"
	"github.com/charliek/craze/internal/errkind"
	"github.com/charliek/craze/internal/hub"
	"github.com/charliek/craze/internal/protocol"
	"github.com/charliek/craze/internal/retired"
	"github.com/charliek/craze/internal/rundir"
	"github.com/charliek/craze/internal/tui"
	"github.com/charliek/craze/internal/version"
)

// craze new --load (plan 046 B6) reopens a saved session through the same hub
// instead: reopen.go.
//
// craze new (plan 032 §3.12, P8): a session started in the background, through
// the per-machine hub — hub.Ensure finds it or starts one that can create
// sessions — by its session.create, under a requestId of this run's own. It
// returns once the session has started (the hub answers then), printing
// `started <id> in <dir>` — the id's last eight characters, as craze ps shows
// it — and, for a first prompt whose answer was lost, that the prompt may not
// have reached it. The session runs on in its own host; craze attach, the
// session list and craze ps find it.
//
// A connection to the hub that ends before its answer — the hub restarted
// mid-create — is tried once more, through Ensure again, under the same
// requestId, so the hub that answers it joins the session the first one
// started rather than start a second (protocol.md: a create is retried only
// under its own requestId). Any refusal is the hub's words, exit 1; so is a
// session that started and refused its first prompt (the result says so, and
// the session runs on, idle). A spawn_failed from a hub of another craze
// version — one still running from before an upgrade that removed its binary
// — gains how to stop that hub, by its pid from its hello (plan 046 U2,
// newFailure). With --json every one of those failures also
// prints one JSON object on stdout (newFailureJSON); a usage error prints its
// own, from the root (usageJSON).
//
// --title (plan 043 D8, P11) names the session from its start, pinned as a
// /rename pins one: normalized here as the hub normalizes it
// (engine.NormalizeTitle, so a blank one is a usage error before anything is
// dialled), sent as session.create's title, and needed of the hub — Ensure
// asks for createTitle as well as sessionCreate (hub.CreateNeed), so a
// running hub from before titles is LacksError's "cannot set a title at
// create", exit 1, never the hub's unknown_field and never an untitled
// session. With --wait it is the spawned host's --title, as the hub's create
// passes it.

const (
	// newBudget bounds a craze new: the hub's Ensure, and the create, which
	// waits for the session's start (60 s on the hub) and its first prompt's
	// answer (15 s).
	newBudget = 2 * time.Minute
	// newPromptLost is what craze new adds when the first prompt's answer was
	// lost.
	newPromptLost = "the prompt may not have reached it"
)

// newProviderChoices is the providers craze new's no-default refusal names,
// as a choice: "grok, claude, antigravity, codex or native".
var newProviderChoices = joinOrPlain(agent.ProviderNames())

// newClient is who craze new says it is to the hub.
var newClient = protocol.ClientInfo{Kind: "cli", Name: "craze new", Version: version.Version}

type newFlags struct {
	dir                   string
	provider, model       string
	effort                string
	fast, noFast, noForce bool
	json                  bool
	// title is --title (plan 043 D8): the session's name from its start.
	title string
	// load is --load (plan 046 B6): a saved session to reopen through the
	// hub instead of a new one (reopen.go's runNewLoad).
	load string
	// allowSame is --allow-same-provider (plan 052 § J2): the self-delegation
	// guard's override (selfguard.go).
	allowSame bool

	// --wait and the flags only it takes (plan 041 §3.2, new_wait.go).
	wait      bool
	plan, ask bool
	// webSearch and noWebSearch are --web-search and --no-web-search (plan
	// 051 F.1): the new session's web tools, and its row's record of them.
	webSearch, noWebSearch bool
	timeout                time.Duration
	maxMessage             int
	prompt                 promptInput
	// exitAfterTurn and sessionFile are --exit-after-turn and --session-file.
	exitAfterTurn bool
	sessionFile   string
}

// newWaitOnly is every flag only craze new --wait takes: on plain craze new
// each is a usage error.
var newWaitOnly = []string{"timeout", "max-message", "prompt-file", "remove-prompt-file", "plan", "ask", "exit-after-turn", "session-file",
	"web-search", "no-web-search"}

func newNewCmd() *cobra.Command {
	f := &newFlags{}
	cmd := &cobra.Command{
		Use:   "new [PROMPT...]",
		Short: "Start a session in the background, through the per-machine hub",
		Long: "craze new starts a session in its own host, through the per-machine hub (started on " +
			"demand), in the current directory or -C's, and returns once it has started: its id and " +
			"directory, and — given a PROMPT — whether its first prompt was taken. The session runs on; " +
			"craze attach, the session list (←) and craze ps find it. With --load it brings back a saved " +
			"session instead (craze ps --saved lists them), or answers the one running it already. Without --provider the hub's " +
			"configured default (config.toml's provider) starts it. With --wait it starts an unattended " +
			"session itself, without the hub — questions answered with their first option; a plan ends its " +
			"turn and comes back in the result (grok is never told it was accepted) — " +
			"sends it the prompt (PROMPT, --prompt-file, or stdin) and waits for its turn's result, as " +
			"craze wait prints one; craze send continues the session.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("load") {
				return runNewLoad(cmd, f, args)
			}
			if f.wait {
				sigs, stop := waitSignals()
				defer stop()
				return runNewWait(cmd, f, args, sigs)
			}
			for _, name := range newWaitOnly {
				if cmd.Flags().Changed(name) {
					return usagef("craze new: --%s needs --wait", name)
				}
			}
			return runNew(cmd, f, args)
		},
	}
	cmd.Flags().StringVarP(&f.dir, "dir", "C", "", "start the session in this directory (default: the current one)")
	registerProviderFlag(cmd, &f.provider)
	cmd.Flags().StringVar(&f.model, "model", "", "model to start on: an agent model id, or a model alias")
	cmd.Flags().StringVar(&f.effort, "effort", "", "effort to start at, where the model offers one: a level's id or name (default: the model's own)")
	cmd.Flags().BoolVar(&f.fast, "fast", false, "start with the fast setting on, where the model offers one")
	cmd.Flags().BoolVar(&f.noFast, "no-fast", false, "start with the fast setting off, where the model offers one")
	cmd.Flags().BoolVar(&f.noForce, "no-force", false, "disable yolo: the session's agent asks for permission, and a client answers")
	cmd.Flags().StringVar(&f.title, "title", "", "name the session this from its start, pinned as /rename pins a title (one line, at most 120 characters)")
	cmd.Flags().BoolVar(&f.json, "json", false, "print the hub's answer (session.create's result, or with --load session.reopen's) as JSON; with --wait, the result")
	cmd.Flags().BoolVar(&f.allowSame, allowSameProviderFlag, false, "start the session even on the provider the agent running this command is on "+
		"(CRAZE_SESSION_PROVIDER, or Claude Code's, grok's, agy's, or Codex's own marker), which craze new otherwise refuses")
	cmd.Flags().StringVar(&f.load, "load", "", "reopen this saved session through the hub instead of starting one: an id craze ps --saved prints, "+
		"or a whole craze or provider session id; it waits for the session's start and sends no prompt")
	// --wait (plan 041 §3.2): another path, past the hub — the session's
	// host spawned here, unattended, sent the prompt and followed to its
	// turn's end.
	cmd.Flags().BoolVar(&f.wait, "wait", false, "start an unattended session here, without the hub, send it the prompt, and wait for its turn's result")
	cmd.Flags().BoolVar(&f.plan, "plan", false, "with --wait: start in plan mode")
	cmd.Flags().BoolVar(&f.ask, "ask", false, "with --wait: start in ask mode")
	// --web-search/--no-web-search (plan 051 F.1): --wait's alone. A plain
	// craze new's session is a person's, whose session asks.
	registerWebSearchFlags(cmd, &f.webSearch, &f.noWebSearch, "with --wait: ")
	cmd.Flags().DurationVar(&f.timeout, "timeout", 0, "with --wait: stop waiting after this long (from the command's start): the result is running, exit 5, with a handle to follow it (default: no limit)")
	cmd.Flags().IntVar(&f.maxMessage, "max-message", 0, "with --wait: print at most this many characters of the message and the plan together, and write the whole result to a file named in the output (default: no limit)")
	registerExitFlags(cmd, &f.exitAfterTurn, &f.sessionFile)
	registerPromptInputFlags(cmd, &f.prompt)
	return cmd
}

// runNew is craze new (the file's comment).
func runNew(cmd *cobra.Command, f *newFlags, args []string) error {
	if f.fast && f.noFast {
		return usagef("craze new: --fast and --no-fast are mutually exclusive")
	}
	title, err := newTitle(cmd, f)
	if err != nil {
		return err
	}
	// An explicit, non-empty --provider is checked here, before anything is
	// dialled (plan 037 LC-4): by its id alone — no CRAZE_PROVIDER, no
	// config, no default — and a wrong one is the usage error every other
	// command gives, exit 2, kind config under --json. Omitted or empty, the
	// hub chooses: its configured default.
	provider, err := newProvider(f, newDefaultTarget)
	if err != nil {
		return err
	}
	// A create naming no provider over a retired default (plan 060 A2):
	// the hub starts its successor, and says so only on its log, so the
	// warning every default path prints is said here, once, on stderr —
	// stdout, --json's included, is the create's alone. Before the guard,
	// as craze new --wait says it: a refusal "as grok" then has its reason
	// beside it. config.toml is left as it is (newTargetOf binds no
	// successor).
	if configured := tui.ConfigProvider(); provider == "" && retired.Note(configured) != "" {
		warnRetiredProvider(cmd.ErrOrStderr(), configured, configSource)
	}
	if provider, err = newGuard(f, provider, newDefaultTarget); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	// A stdout whose reader has gone fails its write with EPIPE rather than
	// killing craze new with SIGPIPE before its stderr line (plan 035 r18): a
	// failure printed as JSON first must still say why on stderr and exit 1,
	// as cli.md's "--json failures" promises, and so must a result that
	// cannot be written.
	ignoreSIGPIPE()
	fail := newFail(out, f.json)
	dir := f.dir
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fail(errkind.Workspace, err, "the current directory: %v", err)
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fail(errkind.Workspace, err, "%s: %v", dir, err)
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return fail(errkind.Workspace, nil, "%s is not a directory", abs)
	}
	// The hub's refusal of a create that names no provider when it has no
	// default is wire words (params.provider …), and its badParams carries
	// no reason of its own to tell it by. So in plain mode the same question
	// is asked here first, of the config file the hub reads its default
	// from (hubCreates' tui.ConfigProvider, which trims it), and answered in
	// craze's words — never by matching the hub's message. Not
	// hubDefaultProvider: an unknown configured id is the hub's own
	// (different) refusal, not "no default". --json passes the hub's refusal
	// through whole, as cli.md documents.
	if provider == "" && !f.json && tui.ConfigProvider() == "" {
		return fail(errkind.Config, nil, "no default provider yet; pass --provider %s", newProviderChoices)
	}
	id, err := newRequestID()
	if err != nil {
		return fail(errkind.Internal, err, "%v", err)
	}
	p := protocol.CreateParams{Cwd: abs, Prompt: strings.Join(args, " "), Provider: provider,
		Model: strings.TrimSpace(f.model), Effort: strings.TrimSpace(f.effort), RequestID: id, Title: title}
	if strings.TrimSpace(p.Prompt) == "" {
		p.Prompt = ""
	}
	switch {
	case f.fast:
		on := true
		p.Fast = &on
	case f.noFast:
		off := false
		p.Fast = &off
	}
	if f.noForce {
		p.PermissionMode = protocol.PermissionPrompt
	}
	env := rundir.ProcessEnv()
	ctx, cancel := context.WithTimeout(context.Background(), newBudget)
	defer cancel()
	raw, hello, err := createThroughHub(ctx, env, p)
	if err != nil {
		return fail(hubFailureKind(err), err, "%s", newFailure(err, hello))
	}
	var res protocol.CreateResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return fail(errkind.Internal, nil, "the hub's answer: %v", err)
	}
	if f.json {
		if _, err := fmt.Fprintf(out, "%s\n", raw); err != nil {
			return err
		}
	} else {
		ws := res.Session.Host.Workspace
		if ws == "" {
			ws = abs
		}
		// A write that fails (stdout's reader gone: EPIPE, ignoreSIGPIPE) is the
		// run's failure, as the --json result's is: exit 1 with the write's
		// error, never a silent exit 0 (plan 035 r19).
		if _, err := fmt.Fprintf(out, "started %s in %s\n", psShort(res.Session.SessionID), psLine(psTilde(env.Home, ws))); err != nil {
			return err
		}
		if res.Prompt == protocol.CreatePromptUnknown {
			if _, err := fmt.Fprintln(out, newPromptLost); err != nil {
				return err
			}
		}
	}
	if res.Prompt == protocol.CreatePromptRefused {
		return exitf(1, "craze new: the session started and refused its first prompt: %s", sanitizeLine(res.PromptError))
	}
	return nil
}

// createThroughHub is p's create through the hub (the file's comment): Ensure,
// needing sessionCreate — and createTitle for a create with a title
// (hub.CreateNeed, plan 043 P11) — within hubBudget (X34), then the create
// within ctx; a connection that ended before the answer is tried once more,
// the same requestId, through Ensure again — and only that. It answers too the
// hello of the hub that took the create's own connection (plan 046 U2), for
// newFailure — not Ensure's, whose hub may have ended and another bound the
// socket since: the zero value when the create got no hello.
func createThroughHub(ctx context.Context, env rundir.Env, p protocol.CreateParams) (json.RawMessage, protocol.HubHelloResult, error) {
	for retried := false; ; retried = true {
		ectx, cancel := context.WithTimeout(ctx, hubBudget)
		sock, err := hub.Ensure(ectx, env, hub.CreateNeed(p))
		cancel()
		if err != nil {
			return nil, protocol.HubHelloResult{}, err
		}
		raw, hello, err := hub.CreateHello(ctx, sock, newClient, p)
		if err == nil || retried || !errors.Is(err, hub.ErrUnanswered) || ctx.Err() != nil {
			return raw, hello, err
		}
	}
}

// newFailure is a failed hub request in craze new's words: the hub's own
// message for its refusal — a start that failed carries its cause in it — and
// an older hub said as Ensure says it; anything else as it is, on one line.
// A refusal hub.UpgradeRemedy finds may be an upgrade's — a spawn_failed from
// a hub, as hello says it, of another craze version — gains that remedy after
// a "; " (plan 046 U2): the hub's pid, both versions and how to stop it.
func newFailure(err error, hello protocol.HubHelloResult) string {
	msg := err.Error()
	var perr *protocol.Error
	if errors.As(err, &perr) {
		msg = perr.Message
	}
	if remedy := hub.UpgradeRemedy(err, hello); remedy != "" {
		msg += "; " + remedy
	}
	return sanitizeLine(msg)
}

// newFail is craze new's fail, writing to out: every exit-1 path before the
// session started (SF-124, plan 035 P5) — the stderr line as ever and, under
// --json (asJSON), one JSON object on stdout first (newFailureJSON).
func newFail(out io.Writer, asJSON bool) func(kind errkind.Kind, err error, format string, args ...any) error {
	return func(kind errkind.Kind, err error, format string, args ...any) error {
		msg := fmt.Sprintf(format, args...)
		if asJSON {
			fmt.Fprintf(out, "%s\n", newFailureJSON(err, kind, msg))
		}
		return kindf(kind, "craze new: %s", msg)
	}
}

// hubFailureKind is what a failed hub request was: a refusal by what it says,
// and otherwise a hub that could not be started or reached, whose session did
// not start.
func hubFailureKind(err error) errkind.Kind {
	var perr *protocol.Error
	if !errors.As(err, &perr) {
		if errors.Is(err, hub.ErrUnanswered) {
			return errkind.ConnectionLost
		}
		return errkind.StartFailed
	}
	switch perr.Data.Reason {
	case protocol.ReasonStartFailed:
		return startKind(perr.Data.Kind)
	case protocol.ReasonSpawnFailed, protocol.ReasonClosing, protocol.ReasonNotReady:
		return errkind.StartFailed
	case protocol.ReasonHostUnreachable:
		return errkind.ConnectionLost
	case protocol.ReasonUnknownSession, protocol.ReasonNotResumable, protocol.ReasonBadRequest:
		return errkind.Config
	}
	return errkind.Internal
}

// newFailureJSON is a failed craze new's one JSON object (SF-124, plan 035
// P5): a protocol refusal as {"error": <protocol.Error>}, so a script reads
// .error.data.code, .reason and .cause where it reads them on the wire; any
// other failure as {"error":{"message": msg}}; and either way kind beside it,
// the kind the waiting commands' error says. Neither key is one of
// session.create's result, so success and failure stay disjoint.
func newFailureJSON(err error, kind errkind.Kind, msg string) []byte {
	var body any = struct {
		Message string `json:"message"`
	}{msg}
	var perr *protocol.Error
	if errors.As(err, &perr) {
		body = perr
	}
	raw, merr := json.Marshal(struct {
		Error any          `json:"error"`
		Kind  errkind.Kind `json:"kind"`
	}{body, kind})
	if merr != nil {
		raw = []byte(`{"error":{"message":"craze new failed"},"kind":"internal"}`)
	}
	return raw
}

// newTitle is --title (plan 043 D8, P9): "" when it was not given, and
// otherwise engine.NormalizeTitle's — the hub's own normalization, and craze
// serve --title's, so the title the session ends up with is the one this
// sends — or, for one that normalizes to nothing, a usage error: a title is
// omitted, never sent blank.
func newTitle(cmd *cobra.Command, f *newFlags) (string, error) {
	if f.title == "" && !cmd.Flags().Changed("title") {
		return "", nil
	}
	title := engine.NormalizeTitle(f.title)
	if title == "" {
		return "", usagef("craze new: --title is blank")
	}
	return title, nil
}

// newRequestID is a fresh requestId for one craze new: "new-" and 16 random
// hex digits.
func newRequestID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "new-" + hex.EncodeToString(b[:]), nil
}

// newDefaultTarget is the default a plain craze new's create would start on:
// the running hub's own default (sessions.createOptions.defaultProvider), or —
// with no hub running, or one that cannot say — the config file's, which the
// hub this create starts will read (hubCreates' tui.ConfigProvider). "" for
// none; the create's own refusal says so. A retired id in the config file
// (plan 060 A2) is answered as it is, and no hub is asked: every hub reads
// its default from that file, and this craze's answers a retired one's
// successor in its place (hubDefaultProvider), which would hide that it is
// one. Its callers take the answer through newTargetOf.
func newDefaultTarget() string {
	if id := tui.ConfigProvider(); retired.Note(id) != "" {
		return id
	}
	ctx, cancel := context.WithTimeout(context.Background(), hubBudget)
	defer cancel()
	if sock, err := hub.Find(ctx, rundir.ProcessEnv(), protocol.ConnectionCapabilities{CreateOptions: true}); err == nil {
		if raw, err := hub.CreateOptions(ctx, sock, newClient); err == nil {
			var res protocol.CreateOptionsResult
			if json.Unmarshal(raw, &res) == nil {
				return strings.TrimSpace(res.DefaultProvider)
			}
		}
	}
	return tui.ConfigProvider()
}

// newTargetOf is the provider a create that names none starts on the default
// id (newDefaultTarget's answer), and whether the create may name it — bind
// it, so that the hub, which reads its default again when it creates, cannot
// start another (review C2b 4): id itself, bound; or for a retired id (plan
// 060 A2) its successor, never bound. A create naming its provider makes it a
// choice, which the new session saves as the next plain craze's default,
// rewriting config.toml; one naming none leaves the retired id to the hub and
// its host, which resolve it to the same successor as the fallback it is and
// save nothing.
func newTargetOf(id string) (string, bool) {
	if r, ok := retired.Lookup(id); ok {
		return r.Successor, false
	}
	return id, true
}

// newProvider is the provider craze new's create names: --provider, checked
// by its id alone (plan 037 LC-4) and held to --fast (refuseFast); or, with
// none, "" — the hub's own default — unless --fast was given. Then --fast is
// held to the provider the create would start (target: newDefaultTarget,
// through newTargetOf; plan 052 § J2's rule for the target, review F3), exit
// 2 on claude, and that provider is the one named — unless it stands in for a
// retired default (newTargetOf), which is left to the hub.
func newProvider(f *newFlags, target func() string) (string, error) {
	provider := strings.TrimSpace(f.provider)
	if provider != "" {
		return provider, f.checkNamedProvider(provider)
	}
	if f.fast {
		if id, bind := newTargetOf(target()); id != "" {
			if p, err := agent.ProviderByName(id); err == nil {
				if err := f.refuseFast(p); err != nil {
					return "", err
				}
				// Bound into the create (review C2b 4): the hub reads its
				// default again when it creates, and one changed in between
				// would start a provider this check never saw. Only when the
				// check ran: with no --fast the hub's own default stands.
				if bind {
					return id, nil
				}
			}
		}
	}
	return "", nil
}

// checkNamedProvider checks an explicit --provider by its id alone (plan 037
// LC-4) and holds it to --fast (refuseFast).
func (f *newFlags) checkNamedProvider(id string) error {
	p, err := agent.ProviderByName(id)
	if err != nil {
		return unknownProviderError(id)
	}
	return f.refuseFast(p)
}

// refuseFast is refuseFast for craze new's --fast and --no-fast on p.
func (f *newFlags) refuseFast(p agent.Provider) error {
	return refuseFast("craze new", p, fastFlags(f.fast, f.noFast))
}

// newGuard is plain craze new's self-delegation guard (plan 052 § J2, R2-6),
// on the provider the create would start: provider when one is named, and
// otherwise the hub's own default (target: newDefaultTarget, read before the
// create, through newTargetOf — a retired default is checked as its
// successor), resolved only when there is a caller to check it against. A
// default that passes is bound into the create, as --fast's is (newProvider),
// so the id checked is the one the create starts — but never a retired
// default's successor (newTargetOf); with no default, or one no provider has,
// nothing is checked and the hub's own refusal stands.
func newGuard(f *newFlags, provider string, target func() string) (string, error) {
	if f.allowSame || !callerKnown() {
		return provider, nil
	}
	if provider != "" {
		return provider, selfDelegation(provider, false)
	}
	id, bind := newTargetOf(target())
	if _, err := agent.ProviderByName(id); id == "" || err != nil {
		return "", nil
	}
	if !bind {
		return "", selfDelegation(id, false)
	}
	return id, selfDelegation(id, false)
}
