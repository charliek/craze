# CLI Reference

```bash
craze [flags]
craze prompt [text] [flags]
craze bridge [flags]
craze attach [flags]
craze ps [flags]
craze new [prompt...] [flags]
craze new --wait [prompt...] [--prompt-file <f>] [flags]
craze send <id> [prompt...] [--wait] [--prompt-file <f>] [flags]
craze wait <id> [--from <handle>] [--timeout <d>] [--max-message <n>] [--json]
craze cancel <id>
craze stop <id>
craze serve [flags]
craze auth login [provider] [--no-browser]
craze auth logout <provider>
craze auth list
craze providers [--hub] [--json]
craze version
craze completion bash|zsh|fish|powershell
craze help [command]
```

The default command is the [interactive TUI](tui.md). It refuses to start on a
non-tty.

## Flags

These flags apply to `craze` (the TUI). `craze prompt` takes most of the session
flags (not `--continue`); see [craze prompt](#craze-prompt).

| Flag | Description |
|------|-------------|
| `--workspace` | Existing workspace directory (default: current directory) |
| `--model` | Model to start on: an ACP model id, or on `native` a model alias. Native resolves it against every model it knows — shipped or yours, connected or not, [deprecated](configuration.md#deprecated-models) or not — and a model whose provider has no key refuses to start, saying how to give it one. An alias may also be written `<provider id>/<alias>`, the provider id being the one `craze auth login` takes (`zai-coding-plan/glm-5.3` is `glm-5.3`), when the name alone matches no model. An alias craze has [retired](configuration.md#retired-models) is refused (kind `config`) with its replacement first (`native: <alias> was retired; use <replacement>`, and nothing after it); a stored session whose recorded `--model` was retired since is refused the same way when it reloads, and is never moved to the replacement: start a new session. It applies to this start only, and is never remembered as a default; a new native session takes the effort last picked for that model in a session's `/model`, when the model still offers it ([Model memory](configuration.md#model-memory-recentjson)) |
| `--effort` | Effort to start at, where the model offers an effort setting: a level's id (`high`), the id in any case (`HIGH`), or its name (`extra high`) — tried in that order, and a step counts only when it matches exactly one level. Set after `--model`, so against that model's levels, and before the session takes any prompt. A value that matches no level, or more than one, or a model with no effort setting, leaves the model's own effort, with one line in the session's diagnostics (below). Applies to this start only — a `--continue` or `--resume` load included — and is never remembered. `craze new --wait` on `native` (with `--model`) and on `codex` is strict instead: a level the model does not list is refused with kind `config` ([model checks](#model-checks)) |
| `--fast`, `--no-fast` | Start with the model's fast setting on, or off, where the model offers one (on grok the unified build's per-model `fast`, which only fast-capable models advertise: composer-2.5, gpt-6.2-sol, claude-opus-5-5 and others). Neither leaves it as the model has it. With `--model`, it is matched against the model `--model` moves to, so `--provider grok --model gpt-6.2-sol --fast` starts with fast on even when grok's own default model has no fast setting. Set as `--effort` is; a model without one is a line in the session's diagnostics (below). No native model has one: `craze new --wait` on the native provider [refuses `--fast`](#model-checks). On `claude` `--fast` is refused, exit 2 (`--fast cannot be used with provider claude: fast mode bills extra usage on a Claude plan`), by every command that takes it; `--no-fast` is accepted |
| `--agent-bin` | Path to the agent binary for this launch's own provider (or `CRAZE_AGENT_BIN`); a session of another provider uses its own. See [Agent binaries](configuration.md#agent-binaries) |
| `--provider` | Provider: `grok` (the default; its unified build also runs Cursor's models), `claude`, `antigravity` (ACP agents; claude is Claude Code on your Claude plan, [Claude sessions](#claude-sessions); antigravity is Google's `agy` on your Antigravity plan, [Antigravity sessions](#antigravity-sessions)), `codex` (OpenAI's `codex app-server`, [Codex sessions](#codex-sessions)), or `native` (runs inside craze). Empty is unset. Unknown id exits 2; the retired `cursor` too, with what to run instead ([below](#the-retired-cursor-provider)) |
| `--force` | Run without interactive permission prompts (yolo): Grok's `--always-approve`, Antigravity's `agy acp --dangerously-skip-permissions` (without it, `agy acp`), and Codex's `approvalPolicy: "never"` (without it, `on-request` in `agent` mode). Default: on |
| `--no-force` | Disable yolo and handle permission requests |
| `--no-mouse` | Disable mouse reporting (wheel scroll and clicks) |
| `--no-background` | Keep the terminal's own background and text colours instead of the theme's. Same as `background = false` |
| `--no-host-status` | Report nothing to the herdr pane or roost tab craze runs in, and leave the agent's environment whole. Same as `host_status = false`. See [Host status](configuration.md#host-status) |
| `--theme` | TUI theme preset. See [Configuration](configuration.md) |
| `--ask` | Set session mode to ask after session start (on `codex`, runs in Codex's OS-enforced read-only sandbox with `approvalPolicy: "never"`). `claude` and `antigravity` have no ask mode: the start fails, `mode ask is not advertised` (on antigravity before the agent is spawned) |
| `--plan` | Set session mode to plan after session start (on `claude`, in `session/new` itself; on `codex`, uses Codex's `plan` collaboration mode with Codex's OS-enforced read-only sandbox) |
| `--continue`, `-c` | Load the newest session in this workspace instead of starting a new one, skipping sub-agent sessions. No matching session exits 1 |
| `--version`, `-v` | Print the craze version and exit, as `craze version` does. Answered before any argument is checked |
| `--resume`, `-r` | Open a picker of the last 10 sessions in this workspace. Empty index exits 1 the same way; `Esc` in the picker exits 0 |

`--ask` and `--plan` are mutually exclusive. So are `--fast` and `--no-fast`,
and `--continue` and `--resume` (exit 2).

`--effort` and `--fast`/`--no-fast` are set inside the session's start, after
`--model` and `--ask`/`--plan`, so no prompt — typed, queued, or sent by
another client — reaches the agent before them; that holds whether the
session runs in a [detached host](#sessions-outlive-their-terminal) or, under
`detach = false`, in the TUI's own process. A setting the agent refuses is a
line in the session's diagnostics, and the session starts without it; one the agent does not
answer within 15 s fails the start. Each one that is skipped or
refused is also a `diag` line in the session's
[journal](configuration.md#session-journal) (`effort_unmatched`,
`fast_unmatched`, `start_setting_refused`). An `effort_unmatched` line's
`reason` is `unoffered` (the model has no effort setting), `none` (no level
matched) or `ambiguous` (more than one did); its `none` is that reason, never
the effort level `none`, which `--effort none` asks for like any other level
on a model that lists it (grok's GPT models do).

The session's diagnostics (those lines) go to the
[host's log](configuration.md#host-logs) for the ordinary, detached `craze`, and
to stderr in process (`detach = false`) or for a `craze serve` run by hand.

`--plugin-dir` is **deprecated**, and hidden from `--help`: `craze`, `craze
prompt` and `craze serve` still accept it (repeatable, as before), so a script
that passes it keeps running, but its value is ignored and craze writes one
line to stderr — never stdout, so `--json` output is unchanged:

```text
craze: --plugin-dir is deprecated and ignored (no provider reads it)
```

It added directories to the plugin commands and skills craze expanded for
the retired cursor provider. Native's own expansion reads Claude Code's
enabled plugins and never read it, and grok, claude, antigravity and codex
load their own. A launch no longer hands it to the session host it spawns. It
will be removed.

`--provider` on the TUI skips the startup picker. Without it, `$CRAZE_PROVIDER`
then `provider` in the config file then `grok` is the default, and the picker
lets you change it before Start. The picker holds its choice to the same flags
`--provider` is held to: picking `native` with `--agent-bin` or
`CRAZE_AGENT_BIN` set shows the message `--provider native` would exit 2
with, as an error row, and starts nothing (see [TUI reference](tui.md)).
`--agent-bin` and `CRAZE_AGENT_BIN` are the resolved provider's: another
provider picked there runs the binary `[agents]` names for it, or the one on
`PATH` ([Agent binaries](configuration.md#agent-binaries)).
`craze prompt` has no picker; it uses the same precedence. `craze frame`
ignores env and config and defaults to grok unless `--provider` is passed.

```bash
./bin/craze
./bin/craze --provider grok
./bin/craze --workspace ../proj
./bin/craze --no-force
./bin/craze --theme gruvbox --no-mouse
./bin/craze --continue
./bin/craze --resume
./bin/craze --provider grok --continue
```

### The retired `cursor` provider

`cursor` was a provider id until Cursor's CLI became the unified grok build;
Cursor's models now run on grok ([The cursor provider is
gone](../getting-started/upgrading.md#the-cursor-provider-is-gone)). Every
command explains it rather than calling it merely unknown:

- **Named** — `--provider` naming `cursor` on `craze`, `craze prompt`, `craze
  new` (with or without `--wait`) or `craze serve` — it is refused, exit 2
  (`craze` says so whatever its stdout is, before its non-tty refusal; `craze
  new --json`, with or without `--wait`, also prints it as one JSON object on
  stdout, kind `config`):

    ```text
    craze: unknown provider "cursor" (want grok, claude, antigravity, codex, or native); Cursor's models now run on grok: --provider grok --model composer-2.5
    ```

- **As the default** it resolves to grok, with a warning that names where it
  came from — `craze: provider "cursor" (config.toml) is retired — Cursor's
  models now run on grok; using grok. Set provider = "grok" or pick one with
  /provider.` — and the source decides which commands take it:
    - `$CRAZE_PROVIDER=cursor` is read by the commands that resolve a launch
      provider — the TUI, `craze prompt`, `craze serve` and [`craze
      providers`](#craze-providers) (not `--hub`, which asks the hub) — which
      print the line with `(CRAZE_PROVIDER)` in it: `craze prompt` and `craze
      providers` on stderr, `craze serve` with its diagnostics (stderr, or its
      `--log`), and the TUI on stderr once it exits, with craze's other
      diagnostics (its picker preselects grok meanwhile). The hub-backed
      creates — `craze new`, `craze new --wait` and the hub — never read the
      variable.
    - `provider = "cursor"` in `config.toml` is read by those four (when
      `$CRAZE_PROVIDER` is unset), which print the line the same way, and by
      `craze new`, `craze new --wait` and the hub's `session.create`. `craze
      new`, with or without `--wait`, prints the line once on stderr when it
      starts a session with no `--provider` (its stdout, `--json`'s included,
      is unchanged);
      the hub that starts a plain `craze new`'s session writes it to its log,
      once per start, and reports grok as its default.

    Nothing is saved and `config.toml` is never rewritten ([Provider
    precedence](configuration.md#provider-precedence)) — nor by a new session
    the TUI's session list starts on that grok without a `/provider` choice,
    whose host resolves the same default itself.

- **A saved cursor session** is left out of `--continue`, `--resume`, the
  session list and [`craze ps --saved`](#saved-sessions) — which leaves out
  the cursor rows a hub from before the upgrade lists, too. Named by its whole
  id — [`craze new --load`](#craze-new-load), `craze serve --load <craze id>`
  or `--load cursor:<id>`, [`craze send <craze id>`](#craze-send) — it is
  refused, exit 1: `that session's provider "cursor" is not one this craze
  can resume; Cursor's models now run on grok: --provider grok --model
  composer-2.5`. `craze wait` on one that has ended says `the session has
  ended`, with no `craze send … reloads it` hint. grok cannot
  load it, so it is never moved there; the row stays in the index.

- **A session a host from before the upgrade still runs on cursor** is listed
  and opens, but the session list starts no new session of its provider:
  with no `/provider` choice, a new session there is refused on the hint
  line, `a new session cannot run provider "cursor"; Cursor's models now run
  on grok: --provider grok --model composer-2.5`. Choose one with
  `/provider`.

- **In routing** — a route's `provider` in `config.toml`, which [`craze
  resolve`](#craze-resolve) and [`craze review`](#craze-review) both read —
  it is a configuration error, exit 2, naming the route with the same note:
  `craze: target "sol" route provider "cursor" is retired; Cursor's models
  now run on grok: --provider grok --model composer-2.5`. `--caller` naming
  `cursor`, on `craze resolve` or `craze review`, is a usage error, exit 2,
  with the note too: `craze: caller provider "cursor" is retired; …`. `craze
  review --provider` naming `cursor` is a usage error, exit 2, as any
  provider it does not know is, naming it: `craze review: unknown provider
  "cursor" (want grok, claude, antigravity, codex, or native); Cursor's
  models now run on grok: --provider grok --model composer-2.5`.

### `--continue` and `--resume`

Both load a session out of the session index
(`~/.craze/sessions.jsonl` — see
[Configuration](configuration.md#session-index)), filtered to the current
workspace. An **explicit** `--provider` filters the search further; a
provider that only came from `$CRAZE_PROVIDER` or `config.toml` does not, so
a plain `--continue` finds the newest session for this workspace across
every provider, and picker rows show each row's own provider. Whichever row
is loaded, its own provider starts the agent — it overrides whatever
`--provider` would otherwise have resolved to, and it is never written back
as the persisted default (see
[Configuration](configuration.md#session-index)).

No matching row:

```text
craze: no session to continue in /abs/workspace
craze: no session to continue in /abs/workspace for provider grok
```

exit 1, and no TUI is drawn. `--continue` skips sessions started for a
coding agent (`craze new --wait`'s, marked `unattended` in the index): it
loads the newest session that is not one. A workspace holding only such
sessions refuses, and says how many there are:

```text
craze: no session to continue in /abs/workspace (3 sub-agent sessions here: craze -r lists them)
```

With exactly one it reads `(1 sub-agent session here: craze -r lists them)`.

The count is the marked rows `--resume` would list for that workspace and
provider filter. `--resume` shows them, after the other rows (they fill the
picker's ten only when fewer than ten others remain). A session index that exists but craze cannot
parse fails the same way, exit 1, naming the file; the index is never
rewritten by a failed read. `--continue` and `--resume` together is a usage
error, exit 2, and `--resume` on a non-tty gets the ordinary non-tty
refusal — checked before either flag is considered, so it fires even for a
workspace with no sessions at all.

A load the agent itself refuses (no `session/load` support, an unknown
session id, a working directory Grok rejects) is shown as an on-screen
error exactly like a failed `session/new`; the row stays in the index, craze
never falls back to starting a new session, and the exit code on quit is 1.

See [`/rename`](tui.md#slash-commands) and
[Resuming a session](tui.md#resuming-a-session) for what a restored session
looks like in the TUI.

### A session already running in another craze

*Everything below describes the claim as the in-process path makes it. With
[detached hosts](#sessions-outlive-their-terminal) (the default) the
launching `craze` first attaches directly to a live host that serves the
session, and otherwise spawns a host, which makes this same claim and answers
`held` when another craze has it — the launcher then finds the holder and
attaches to it. The refusals are worded the same, but the detached launcher
prints no line before the TUI for a plain reattach; only when the command line
gave flags a new session would take does it print the ignored-flag note
(`craze: that session is already running (pid N); attached to it (ignored:
--model)`), after the TUI exits. The stderr line shown below is the in-process
path's.*

`--continue` claims the row it loads before anything is built: its own lock
under `~/.cache/craze/locks/`, independent of `CRAZE_HOME` and the runtime
directory (see [Protocol reference](protocol.md#reaching-a-host)). **A row
that already has a craze id is claimed first, and a session another running
`craze` already holds is attached to instead of refused** — the second
`craze -c` becomes [`craze attach --session <id>`](#craze-attach), resolved
through the holder's host id, after one line on stderr:

```text
craze: that session is already running (pid N); attaching
```

The flags a *new* session would take (`--model`, `--effort`,
`--fast`/`--no-fast`, `--ask`, `--plan`, `--agent-bin`, `--provider`) do not
apply to an attach; each one this command
line explicitly passed is named in the note — whether the flag was
**changed** on the command line, not what it is worth — e.g. `(ignored:
--model, --provider)`. Nothing is built, spawned, bound, or claimed for it.
**A nonempty, explicit `--provider` also does one more thing the others
don't**: it filters the session index *before* the lookup that finds the row
to claim ([above](#-continue-and-resume)), so a `--provider` that excludes
the held session's own provider means that row is never found at all — the
ordinary no-match refusal fires (`craze: no session to continue … for
provider …`), and the attach path, note included, is never reached. An
empty, or all-whitespace, explicit `--provider` (`''`, `' '`) does **not**
filter the index — only a value with visible content counts — so the row is
still found and the attach path is still reached — and `--provider` is still
named in the note, exactly like the others, because it was still changed on
the command line. Two cases keep the plain "session held" refusal instead of
attaching:

- **A legacy row** (no durable craze id yet, from before `crazeId` existed)
  is refused before the claim, whose `EnsureCrazeID` would otherwise mint
  and write its id for a load the command line can never start.
- **The spawn flags this command line gives are refused first**, once this
  run holds the claim: `craze -c --agent-bin X` for a *held* session still
  attaches (an attach takes none of the spawn flags), but for a session this
  run just claimed itself, the same usage errors a new session's flags would
  give still apply, and the claim is released.

A holder whose live registry entry does not serve the claimed session (or
whose socket has not been bound yet) keeps the plain refusal instead, with
why appended: `— it serves no control socket` or `— it serves another
session`. A holder whose lock names no pid yet (`pid ?`, the instant after
its `flock`) also keeps the plain refusal:

```text
craze: that session is already running (pid N)
```

exit 1, and no agent is spawned — nothing is built once the row's session is
found to be held and cannot be attached to. Two narrower refusals cover the
claim mechanism itself, not the session:

```text
craze: the session index is busy — try again
craze: the session index changed — try again
```

The first is another writer holding the session index past a two-second
bound; the second is a legacy row with no durable id that left the index
between being read and being given one (another loader may already hold it
under an id this one does not know about — trying again re-reads the index).

`--resume`'s picker claims each row the same way, when you press <kbd>Enter</kbd>
on it — but it never attaches itself: a held row's error names the holder's
pid, plus `craze attach --session <hostId>` when the holder's live entry
actually serves that session, or why it cannot be reached instead (`— it
serves no control socket`, `— it serves another session`); the picker keeps
running either way, in place of loading it.

An unreadable lock tree or session index does not fail one way. The initial
lookup — `--continue`'s `Latest`, or `--resume`'s scan for rows — still exits
1 if it cannot be read, the same as no session found at all: there is no row
yet to warn about. Once a row is in hand, two things warn on stderr and let
the load proceed **unclaimed**: a **legacy row** (one with no durable
`crazeId`) whose id cannot be written to the index, and any failure to take
the session's claim other than another craze holding it (the lock tree
unusable, the lock file unopenable or unwritable) — whether the row already
had an id or was just given one. An unclaimed load has no protection
against a second craze loading the same session; the lock exists to stop
one, not to lock you out of your own session because a filesystem
misbehaved. Three things still refuse instead: the session already
**held** by another craze, a **busy** index, and a legacy row that
**vanished** from the index before it could be given an id.

### Native sessions

Native sessions are indexed and resumable on the same terms as grok's:
`--continue` and `--resume` find and load a native row the same way,
and `--plan`/`--ask` set the resumed session's mode explicitly, overriding
whatever mode the transcript's own last `mode_change` recorded (see
[Resuming a session](tui.md#resuming-a-session)).

`--agent-bin`/`CRAZE_AGENT_BIN` refuse a native row exactly as they refuse a
new native session — it has nothing to spawn — exit 2, before any index
write, crazeId mint, or session claim (`--continue` still reads the index to
find the row before the refusal is reached):

```text
craze: --agent-bin cannot be used with provider native, which runs inside craze
craze: CRAZE_AGENT_BIN cannot be used with provider native, which runs inside craze; unset it
```

A row whose transcript file does not exist yet — its first prompt was
cancelled before any output came back — is not a failed load: craze opens an
**empty** session under that same id instead of refusing. This is the one
deliberate exception to "a load never falls back to a new session" above —
it is still the same session, continuing from nothing, not a different one,
so nothing is silently switched out from under you.

A native transcript adds its own lock beneath [the claim
above](#a-session-already-running-in-another-craze): a transcript another craze
process already has open refuses the load the same way. A transcript left
with a torn or cut-off tail by a crash is trimmed back to its last complete
step on open, and the dropped bytes are kept beside it in a
`<stem>.torn-<UTC stamp>` file — the transcript's name with its `.jsonl`
suffix removed, e.g. `20260926T093537Z_<id>.jsonl`'s torn tail lands in
`20260926T093537Z_<id>.torn-20260927T101500Z` — rather than discarded; a tail written by
a newer craze build — one this version does not recognize — is never
trimmed, and the load is refused instead, so nothing unrecognized is thrown
away.

### Antigravity sessions

`--provider antigravity` runs **Google's Antigravity CLI, `agy`, on your
Antigravity plan** over ACP (`agy acp`); [The antigravity
provider](configuration.md#the-antigravity-provider) is the reference: the
sign-in, models and effort, modes, what a resume restores and what `agy` does not
offer over ACP. It is listed after claude and before native. The tested
version is `agy` 1.5.14.

| Case | Kind | Words |
|------|------|-------|
| `agy` is not found | `start_failed` | `agent binary not found: agy is not on PATH; install it, or set [agents].antigravity in …` |
| `agy` is not signed in (`-32000`, `Authentication required`, on start, load or a prompt) | `auth` | ``agent: Authentication required (run `agy acp --login`)`` |
| `--ask` (checked before `agy` is spawned) | `config` | `mode ask is not advertised` |
| A `--model` `agy` does not list (`-32602`) | `model_not_found` | `the agent refused model "<model>": <agy's reason>` |

Under the default `--force`, `agy` runs as `agy acp
--dangerously-skip-permissions`; `--no-force` runs `agy acp`. Version 1.5.18 can run commands and edit files without requesting permission. `craze new --wait` on antigravity returns the files
`edit_file` and `write_file` changed, and under `--plan` the brain plan file as
`planFile` ([What `files` lists](#what-files-lists)). `agy` runs sub-agents
asynchronously: in an unattended session they may be cut off when the turn ends.
A session id `agy` no longer has loads as an empty session, with no error.

### Codex sessions

`--provider codex` runs **OpenAI's Codex CLI, `codex`, on your ChatGPT or OpenAI
account** over `codex app-server --listen stdio://` (not ACP); [The codex
provider](configuration.md#the-codex-provider) is the reference: authentication,
models and `ultra` effort, modes and OS read-only sandbox, approvals, skills,
rate limits and resume. It is listed after antigravity and before native. The
tested version is `codex-cli` 0.172.0.

| Case | Kind | Words |
|------|------|-------|
| `codex` is not found | `start_failed` | `agent binary not found: codex is not on PATH; install it, or set [agents].codex in …` |
| `codex` is not signed in (no ChatGPT login or `codex login --with-api-key`, and `requiresOpenaiAuth: true`) | `auth` | ``codex is not signed in (run `codex login`, or `codex login --with-api-key` for API-key auth)`` |
| Unsupported `--effort` on unattended `craze new --wait --provider codex` | `config` | `--effort "<value>" is not supported by <model> (supported: …)` |
| Context window exceeded (`contextWindowExceeded`) | `context_too_large` | Codex's turn error message |
| Usage/plan limit exceeded (`usageLimitExceeded`) or HTTP `402` payment required | `quota` | Codex's turn error message |

Under the default `--force`, `agent` mode runs with `approvalPolicy: "never"`;
under `--no-force`, `agent` mode runs with `approvalPolicy: "on-request"` and
shows permission cards (with no persistent config-amendment options). Both
`--ask` and `--plan` enforce Codex's OS read-only sandbox with
`approvalPolicy: "never"` (including when resuming a previously writable thread
with `--ask`). `craze new --wait` on codex returns the workspace files
`apply_patch` / `fileChange` modified in `files` (moves list both paths;
outside-workspace paths go to `outsideFiles`).

### Claude sessions

`--provider claude` starts **your own Claude Code on your Claude plan**
through the `claude-agent-acp` adapter; [Claude on your
plan](../getting-started/claude.md) sets it up, and [The claude
provider](configuration.md#the-claude-provider) is the reference. It is listed
after grok by `craze providers`, the picker and `--help`. Before anything reaches
the model, a claude start can fail in these ways, each with its [kind](#failure-kinds):

| Failure | Kind | Words |
|---------|------|-------|
| The adapter is not found | `start_failed` | `agent binary not found: claude-agent-acp is not on PATH; install it, or set [agents].claude in …` |
| `claude` is not found | `start_failed` | `claude not found on PATH; install Claude Code (claude), or set CLAUDE_CODE_EXECUTABLE` |
| Claude Code is not signed in | `auth` | ``Claude Code is not signed in (run `claude auth login`)`` |
| The saved login is not a Pro or Max plan (an API key, an OAuth token, a cloud, an enterprise seat) | `auth` | `craze runs claude on a Claude Pro or Max plan only, and this login is …` |
| The adapter reports another login pays (an `apiKeyHelper`, a gateway, an enterprise seat) | `auth` | `an API key pays for this session, not your Claude plan: …`, or `this Claude login is …` |
| The adapter never says which login pays | `start_failed` | `craze could not confirm which Claude login pays for this session` |
| The adapter or Claude Code is older than craze needs | `config` | ``claude-agent-acp 0.106.0 is older than craze needs (0.107.0): run `npm i -g @agentclientprotocol/claude-agent-acp` ``, or ``… run `claude update` `` |
| A check does not answer in five seconds, or prints nothing craze can read | `start_failed` | ``` `claude auth status --json` did not answer in time ``` |
| `--ask` | `config` | `mode ask is not advertised` |
| The start mode, or fast mode off, does not take | `config` | `Claude Code kept this session in mode … where craze starts it in default`, `Claude Code kept fast mode on, …` |
| `--fast` | `usage`, exit 2 | `--fast cannot be used with provider claude: fast mode bills extra usage on a Claude plan` |
| The overage guard's trip record holds | `quota` | `Claude would bill this as extra usage: your plan's 7-day limit is reached (resets …). craze refuses Claude sessions on this machine until then (…/claude-overage.json)` |

A login check that fails later, while the session runs, ends the turn running
with `auth` and stops the session: every later prompt is refused the same way.
Fast mode that Claude Code turns on is turned off again before the next prompt
goes out; if it will not go off (the reset fails, or its reply still has it
on), the session stops the same way with `config`. `craze new --fast` with no
`--provider` is refused, exit 2, when the default it would start is claude.
A turn that stops with `refusal`, `max_tokens` or `max_turn_requests` ends as an
`agent` error naming the reason.

**The overage guard.** When Claude says a request was, or would be, billed as
extra usage, craze writes its trip record, ends the running turn — a prompted
one, or one Claude ran on its own — with `quota` (`Claude would bill this as
extra usage: your plan's <window> limit is reached (resets <time>). craze
stopped this session; the request in flight may already have been billed.`),
and stops the session: `session/cancel`, two seconds, then the adapter's
process group is killed. Until the record's reset time every claude start and
prompt on the machine is refused with `quota`. It is containment, not
prevention; [Extra usage](../getting-started/claude.md#extra-usage-the-overage-guard)
says what it cannot do.

**A claude turn's failure** takes its kind from the adapter's `errorKind`:

| Claude's `errorKind` (JSON-RPC `-32603`) | Kind |
|------|------|
| `billing_error` | `quota` |
| `rate_limit` with a rejected rate limit | `quota` (and the overage guard reads it) |
| any other `rate_limit` | `provider`, retryable |
| `authentication_failed`, `oauth_org_not_allowed`, `account_on_hold`, `verification_required` | `auth` |
| `model_not_found` | `model_not_found` |
| `invalid_request` saying the prompt is too long | `context_too_large` |
| `max_output_tokens` | `agent` |
| `overloaded`, `server_error` | `provider`, retryable |
| any other | `provider` |

A `-32000` (Claude Code's login gone) is `auth`; any other code is `agent`, as
for every ACP agent.

### Sessions outlive their terminal

The ordinary `craze` no longer runs the session inside the terminal's
process. It spawns a detached host — [`craze serve`](#craze-serve), in a
session of its own with no terminal — waits for the host to say it is ready,
and runs the TUI as that host's client over the [control
socket](protocol.md#reaching-a-host). What follows:

- **Closing the terminal keeps the session.** A closed terminal (SIGHUP), a
  SIGTERM to `craze`, and a dropped ssh connection are all *view closes*:
  the TUI goes, the host and its agent stay, and a turn already under way
  keeps working.
- **`craze -c` reattaches.** `--continue` (and a `--resume` choice) of a
  session a live host serves attaches to that host directly: nothing is
  spawned, and no note is printed unless the command line gave flags a new
  session would take (`craze: that session is already running (pid N);
  attached to it (ignored: --model)`). [`craze attach`](#craze-attach)
  reaches the same host.
- **`/exit` ends the session, everywhere.** `/exit`, <kbd>Ctrl+D</kbd> and
  the second <kbd>Ctrl+C</kbd> ask the host to stop the session
  (`session.stop`): the agent is closed, the session stays resumable if it
  has an index row (it has one once it was prompted), and every other client
  attached sees it end. The TUI waits at most two
  seconds for that, in total; a second quit ends the wait at once. A host
  that cannot stop its session (a TUI-hosted one, or one from an older
  craze) is detached from instead, with `craze: that session runs in an
  older craze; close it there`; any other failure prints `craze: the session
  may still be running: <reason>`. Exit 0 either way — except after a failed
  start, which exits 1.
- **An unattended host does not run for ever.** A host with no client
  attached and nothing in flight exits after
  [`host_idle_exit`](configuration.md#host-idle-exit) (an hour by default),
  saving the session like any stop. A host whose session was never prompted
  has its idle limit capped at five minutes (after the startup grace, and
  only while nothing keeps it busy); one whose start failed, as soon as its
  launcher has been told. A host a waiting command started has a shorter limit of
  its own, [`host_idle_exit_unattended`](configuration.md#host-idle-exit) (ten
  minutes by default).
- **A quit before the session is up leaves nothing behind.** A host this
  launch spawned whose session never came up in the TUI (quit while starting,
  a failed start) is stopped; a host that was already running is never
  stopped that way.
- **A host that could not come up is a start failure.** The message names the
  host's log (`~/.cache/craze/host-logs/<hostId>.log`, see
  [Host logs](configuration.md#host-logs)) and ends `; CRAZE_DETACH=0 runs
  sessions inside craze instead`; craze exits 1. A host that *refused* the
  session asked for (no such session, a held one that cannot be attached)
  shows the refusal as the in-process path does, from a picker as its error
  row.

The switches that turn this off (`detach = false`, `CRAZE_DETACH=0`, or the
control socket switched off) run the session inside the TUI's own process, as
before: closing the terminal ends it, and nothing outlives it. See
[Configuration](configuration.md#detached-hosts).

### The control socket

Every host binds a control socket in the runtime namespace and serves its
session over it: the detached host [`craze serve`](#craze-serve) by default,
or the TUI's own process when [detaching is off](configuration.md#detached-hosts)
(see
[Protocol reference](protocol.md#reaching-a-host)), which is what
[`craze bridge`](#craze-bridge) and [`craze attach`](#craze-attach) reach.
A launching `craze` binds nothing of its own; the in-process path binds only
for a run that actually starts the TUI — a `--continue` that attaches instead
(above) or refuses binds nothing and creates no socket of its own.

`control_socket = false` in `config.toml`, or `CRAZE_CONTROL_SOCKET=0` (or
`false`) for one run, turns it off; see
[Configuration](configuration.md#the-control-socket). The session lock above
is still taken either way — it does not depend on the socket.

## craze serve

```bash
craze serve [flags]
craze serve --load <craze session id | provider:session id> [flags]
```

Hosts one session with no terminal, over its control socket, until a client
ends it (`session.stop`), the process gets SIGTERM or SIGINT, or [it has been
idle](configuration.md#host-idle-exit) for too long. It builds the session
exactly as the TUI does: the engine, the claim on the session, the journal
and the session-index writes are the host's, and [`craze
attach`](#craze-attach) (or the ordinary `craze`, which is a client of it)
joins it. **You rarely run it yourself:** the ordinary `craze` spawns one per
session (its own session, stdio on `/dev/null`) and attaches to it. Run by hand
it is the same host in the foreground, logging to stderr; SIGHUP is ignored.

It takes the session flags the TUI takes — `--workspace`, `--model`,
`--effort`, `--fast`/`--no-fast`, `--agent-bin`, `--provider`,
`--force`/`--no-force`, `--ask`/`--plan`, `--continue`/`-c` —
with the same refusals in the same words (the retired `cursor` included), and the
deprecated, ignored `--plugin-dir` with the same stderr line ([Flags](#flags)), and:

| Flag | Description |
|------|-------------|
| `--load` | Load a session by id instead of starting one: a craze session id, or `<provider>:<session id>` for an index row that has no craze id yet. It runs in the row's own workspace: an explicit `--workspace` naming another directory is exit 2, a row whose directory is gone is exit 1, and no such row is exit 1. A row of the retired cursor provider, named by its craze id or as `cursor:<id>`, is exit 1 too: `craze serve: --load "<id>": that session's provider "cursor" is not one this craze can resume; Cursor's models now run on grok: --provider grok --model composer-2.5`. `--provider` filters as it does for `-c` |
| `--log` | Write the host's diagnostics, its crash output and the agent's stderr to this file, rotated once at 4 MiB (default: stderr) |
| `--web-search`, `--no-web-search` | A new session's [web search](#web-search-flags): offer a native session the web tools, or offer none, whatever the home says. The TUI does not take them. Both together exit 2; either with `--load` or `--continue` exit 2 (a loaded session keeps the choice it was created with). `--web-search` that cannot be honoured is exit 1, kind `config`, before anything is claimed. The choice is recorded on the session's row, attended or not |

`--host-id` and `--no-host-status` also exist, hidden: the spawner passes them
(the id it minted for the host, and the launching TUI's host-status choice).
They are internal, not a user interface.

A session another craze already holds is exit 1 — `craze serve: that session
is already running (pid N)`. A control socket switched off is a usage error
(exit 2): a headless host is reachable through nothing else. A session that
cannot be claimed (an unusable lock tree) is exit 1 with nothing left behind.
A host whose start failed (an auth failure, say) stays up, listed and
attachable, so its client is told why, and goes as soon as it has none.

The host's log and its retention are under
[Host logs](configuration.md#host-logs).

## craze prompt

Run a headless ACP turn (and optional follow-ups). Text comes from the
argument, or from stdin when it is not a tty.

```bash
./bin/craze prompt --json --provider grok --agent-bin ./bin/craze-fake-agent "hello"
echo "hello" | ./bin/craze prompt --json
./bin/craze prompt --json --follow-up "and then this" "start here"
```

| Flag | Description |
|------|-------------|
| `--workspace` | Existing workspace directory (default: current directory) |
| `--model` | Model to start on: an ACP model id (`session/set_model` after `session/new`), or a native model alias, resolved as the TUI's `--model` is, at the effort remembered for it. Never remembered. Without it a native run starts where a new TUI session would, on the remembered model ([Model memory](configuration.md#model-memory-recentjson)) |
| `--effort` | Effort to start at, where the model offers an effort setting: a level's id or name, matched as the TUI's `--effort` is (see [Flags](#flags)). Set after `--model` and before the first prompt; applies to this run only |
| `--fast`, `--no-fast` | Start with the model's fast setting on, or off, where the model offers one; neither leaves it as the model has it. Both together exit 2 |
| `--web-search`, `--no-web-search` | Offer this run's native session the web tools, or offer none, whatever the home says ([web search](#web-search-flags)). Both together exit 2. `--web-search` that cannot be honoured (an explicit off in `config.toml`, a provider other than native) is exit 1 before any provider is called: the message on stderr and, with `--json`, the `error` event; `--no-web-search` is never refused |
| `--agent-bin` | Path to the agent binary for this launch's provider (or `CRAZE_AGENT_BIN`, then `[agents]` in `config.toml`: [Agent binaries](configuration.md#agent-binaries)) |
| `--provider` | Provider: `grok`, `claude`, `antigravity` (ACP agents), `codex` (`codex app-server`), or `native` (runs inside craze); the retired `cursor` is refused, exit 2 ([The retired `cursor` provider](#the-retired-cursor-provider)) |
| `--follow-up` | Additional prompt on the same session (repeatable) — the headless queue, see below |
| `--permission-decision` | Headless permission answer: `allow-once` or `reject-once` (repeatable) |
| `--force` | Run without interactive permission prompts (`--always-approve` for Grok, `--dangerously-skip-permissions` for Antigravity, `approvalPolicy: "never"` for Codex). Default: on |
| `--no-force` | Disable yolo and handle permission requests |
| `--ask` | Set session mode to ask after session start (`codex` enforces its OS read-only sandbox). `claude` and `antigravity` have no ask mode: start fails, `mode ask is not advertised` |
| `--plan` | Set session mode to plan after session start (on `claude`, in `session/new` itself; on `codex`, uses Codex's `plan` collaboration mode with its OS read-only sandbox) |
| `--json` | Write only JSON events to stdout |

`--plugin-dir` is deprecated and ignored here too: one line on stderr, `craze:
--plugin-dir is deprecated and ignored (no provider reads it)`, and stdout is
unchanged ([Flags](#flags)).

Without `--json`, only the **main session's** assistant text is written to
stdout — a sub-agent's text is never printed, so a piped reply stays the
agent's own answer.

The text of each run is a paragraph of its own. A run that starts after a
tool call, a thought or the end of a turn is separated from the output so far
by a blank line, however the earlier text ended: nothing is added at the start
of the output or after a blank line, one newline after text ending in one, and
two otherwise (a chunk that begins with newlines supplies its own). A
sub-agent's tool calls and thoughts never start a run. `--json` events are
unchanged.

### `--follow-up` is the queue

Every `--follow-up` is queued before the first turn and sent one per settled
turn, in order — the same queue the TUI's `Enter` fills. It holds 32 messages
of up to 32 KiB each; past either bound the run stops with an error rather
than sending a truncated message.

The chain still ends the way it always did: a stop reason that is not
`end_turn`, or an error, stops it with exit 1 and no further turn. `SIGINT`,
`SIGTERM` and `SIGHUP` (the hangup a closed terminal sends) clear the queue
first and then cancel, so nothing starts behind the signal; the run exits 1.

When the agent starts a turn craze did not prompt for — Grok's interject
fallback (see [Queued messages](tui.md#queued-messages)), or a native
session's wake — the next queued
message waits for it, up to a minute, and the run exits 1 with a note on
stderr if it is still going after that.

### JSON events

`--json` writes one JSON object per line:

| `type` | Carries |
|--------|---------|
| `text` | Assistant reply chunk; `agent` names the sub-agent when the chunk belongs to one |
| `thought` | Reasoning chunk; `agent` as on `text` |
| `user` | A chunk of a sub-agent's prompt (with `agent`), or a Grok interjection on the main session (with `"interjection":true`) |
| `command` | A plugin command or skill craze expanded into the prompt |
| `queue` | One change to craze's own message queue |
| `foreign_turn` | A turn the agent started without a craze prompt, bracketed |
| `compaction` | One end of a compaction of the session's context (native, or claude); `agent` as on `text` |
| `notice` | One of Claude Code's notices on a claude session, or craze's own that a skill you typed is [turned off](configuration.md#skill-switches-skillsoverrides): `severity`, `title`, `description` |
| `step_retry` | A native step's model request failed and is being sent again; what its failed attempt streamed is not part of the answer ([below](#a-retried-step-in-the-stream)) |
| `tool` | Tool call create/update, merged by id; `agent` as on `text`; a sub-agent tool also carries `task` |
| `todos` | Todo list replace or merge |
| `permission` / `question` / `plan` | Blocking request. A permission is answered by `--permission-decision` (none left: rejected); a question gets its first option; a plan is accepted |
| `subagent` | Sub-agent lifecycle |
| `title` | The title the session took |
| `done` / `error` | Turn finished / turn failed |

Every line that came from the session's event stream carries `seq`, an integer,
as its **second** key — right after `type`. It is the number the session's
event log gave that event, the same one the session journal records for it, so
a headless caller can line the two up.

`seq` is increasing but **not** contiguous. The JSON above is a projection:
events it has nothing to say about (a mode change, a title-less metadata
update) are dropped, and a dropped event still took its number. Rely on the
order of two lines; never on the arithmetic between them.

The lines craze writes itself carry **no** `seq` at all, and craze never
invents one: a startup failure (an `error` line written before any session
existed) is the one left. The `queue` `removed` line for a row that left the
queue just as a signal landed used to be one too; it now carries a `seq` like
any other queue line, because taking a row and starting its turn are one
transaction in the engine (session control S1b). An absent `seq` means craze
said it, not the agent.

`agent` is the sub-agent's own session id (grok) and appears only on lines
that belong to one; main-session lines have no `agent` field. Grok streams a
sub-agent's session on the same connection, so its prompt, thoughts, tool
calls and replies arrive as tagged `user`, `thought`, `tool` and `text` lines.

`subagent` is the lifecycle,
`{"type":"subagent","event":"spawned|progress|finished","id":…}`, with
`attemptId`, `parentId`, `status`, `description`, `subagentType`, `model`,
`toolCallId`, `durationMs`, `toolCalls`, `turns`, `tokens`, `output` and
`error` alongside, each omitted when empty, plus `transcript` (whether the
provider streams one), which is always present — `true` or `false`. Grok's
lines come from its own lifecycle notifications. A claude session also writes `"event":"removed"` for a finished
sub-agent row it no longer keeps (a reader drops it too). `tool.task` carries `description`, `model`, `agentId`, `durationMs`
and `status` (`running`, `completed`, `failed`, `cancelled`).

`command` is one plugin command or skill a native session found on disk and
expanded into the prompt (see [Slash commands](tui.md#slash-commands)); only a
native session writes one:
`{"type":"command","name":"watch-pr","qualified":"git-commands:watch-pr",
"plugin":"git-commands","kind":"command","path":"/home/…/watch-pr.md",
"text":"…"}`. `name` is the entry's own name and `qualified` its
`plugin:name` spelling — the same row under two names when the bare one was
free; `text` is the block exactly as it went out on the wire, the only way a
headless caller can see what the agent was actually given. Plain mode
prints none of this.

`queue` is `{"type":"queue","event":"queued|edited|removed|sent","id":"q-1",
"position":0,"version":0,"text":"…"}`. `position` is the row's index **when
the change happened**, not where it sits now — so a `sent` line from the drain
carries 0 (the head was position 0 when it went), every line of a clear
carries 0 for the same reason, and a `sent` line for the TUI's send now
carries whatever row the user picked. `--follow-up` produces a `queued` line
per follow-up before the first turn and a `sent` line before each turn after
it. Plain (non-`--json`) mode prints none of this.

`foreign_turn` is `{"type":"foreign_turn","event":"started|ended","id":"…",
"text":"…"}`; the id is Grok's `interject-fallback-…` prompt id, or `wake-<n>` for a
native session delivering a background sub-agent's result with no turn running. Nothing
drains between the two lines.

`compaction` is `{"type":"compaction","phase":"started|ended",
"reason":"auto|manual|overflow","tokensBefore":…,"tokensAfter":…,
"error":"…"}`, with `agent` for a sub-agent's: the native session summarizing
its conversation to free context, on its own near the model's window, after
a request the window refused, or for `/compact [focus]` sent as the prompt
(`manual`). A `started` line is followed by its `ended` one; the counts are
the context's estimated size before and after, `0` on a `started` line and
for the after of one that failed, which carries `error` instead. `agent` and
`error` are omitted when empty. A claude session's compaction (Claude Code
compacting its context, on its own or for `/compact`) is always `auto` and
reports no sizes: both counts are `0`, and a cancelled one carries
`"error":"cancelled"`.

`notice` is `{"type":"notice","severity":"…","title":"…","description":"…"}`:
one of Claude Code's notices on a claude session — a hook's message, a
background task it stopped, a model it fell back from — or craze's own, on a
native session, that a name you typed is a skill or command [turned
off](configuration.md#skill-switches-skillsoverrides). Each key but `type` is
omitted when empty.

#### A retried step in the stream

`step_retry` is `{"type":"step_retry","seq":…,"turn":…,"step":…,"attempt":…,
"reason":"…","from":…,"discarded":true|false}`, with `agent` for a sub-agent's. The
step's model request failed and goes again from the same input ([which failures,
how many times](configuration.md#native-provider-retries)). With `discarded`, the
lines already printed for the failed attempt are not part of the answer and none of
its tools ran: **drop the `text`, `thought` and `tool` lines of the same `agent` whose
`seq` is `from` or more**. A reader that keeps only the last message, or accumulates
text, is the reader this line is for; one that does not know the line reads both
attempts' text, one after the other. `discarded` is `false` when the request failed
before any output, and there is nothing to drop.

Plain `craze prompt` writes text as it comes and cannot take it back: the next
attempt's text starts a new paragraph, and stderr says the text just printed is not
part of the answer. To be sure of the answer's text alone, use `--json` or `craze new
--wait`.

`done` is **not** EOF: it says the *turn* ended, not the sub-agents.
Lifecycle lines for a still-running sub-agent may follow the turn's `done` —
grok sends `subagent_finished` after `prompt_complete` when a turn is
cancelled — and a sub-agent spawned in one turn may report during the next.
Before every exit, `craze prompt` drains the stream: when no sub-agent was
ever spawned nothing is added; otherwise events keep being read and written
until every sub-agent is terminal, then 250 ms pass with no event, or 1.5 s
elapse — whichever comes first.

## craze bridge

```bash
./bin/craze bridge
./bin/craze bridge --session 01a0bbe5-69b4-79de-b75c-483a15b73d78
```

A pure byte pump for an SSH client: resolves the one
running craze session — or `--session`'s — dials its control socket, and
relays stdin/stdout to it verbatim. It speaks no protocol itself; `hello` is
the client's job, not this command's.

| Flag | Description |
|------|-------------|
| `--session` | A craze session id, a provider session id, or a host id, or a short form of one ([short ids](#short-session-ids)) (default: the one running session) |
| `--hub` | Relay to this machine's [hub](#the-hub) instead, starting it when none runs. Not with `--session` |
| `--no-start` | With `--hub` only: attach to a hub that is already running and never start one. With none running it exits 3 (`craze bridge: no hub is running`). Without `--hub` it is a bridge error, exit 1 (`craze bridge: --no-start needs --hub`) |

`--session`'s id is resolved against the registry under the bridge
process's own `$HOME` (`~/.cache/craze/hosts/*.json`; see
[Protocol reference](protocol.md#reaching-a-host)) — `HOME` wins over the
account database, so neither `CRAZE_HOME` nor `$XDG_RUNTIME_DIR` in an SSH
login's own environment can hide or misdirect it, but the SSH exec is
**assumed** to run with the same `HOME` as the tab that started the host:
true for an ordinary SSH login as the same user, not guaranteed in general.
With no `--session`, exactly one live host in total is the target; zero or
several is an error listing them on one line.

### Short session ids

`craze bridge --session` and `craze attach --session` take the short id
[`craze ps`](#craze-ps) prints, not only a whole id. The tiers are tried in
this order, and **the first tier that matches decides**:

1. an exact match on any field of any live session: its craze session id, its
   provider session id or its host id;
2. a craze session id's **end** (`craze ps`'s `SESSION` is its last eight
   characters);
3. a craze session id's beginning;
4. a host id's beginning.

Within the deciding tier, two different sessions are ambiguous and refused
(the error lists them, as an exact clash always was); one session matching by
several fields counts once. A provider session id must be given whole: its
shape is the agent's. A suffix or a prefix needs **at least four
characters**; a shorter one matches nothing (`no session <id>`). The hub's
`session.connect` stays exact: the roster gives it whole ids. [`craze new
--load`](#craze-new-load) resolves a saved session's id against the session
index by tiers of the same kind.

**The pump** (roost's bridge rules):

- stdout carries only bytes read off the socket, flushed as they arrive.
- stdin's EOF half-closes the socket's write side (`CloseWrite`) and keeps
  reading the socket — the session may still have plenty left to send. A peer
  that has already closed leaves nothing to half-close, which is no error: the
  bridge reads what is left and exits at its end.
- From stdin's EOF the bridge looks at its stdout about once a second: a
  reader gone entirely (a pipe whose reader closed, a Unix stream socket
  whose peer closed, as when an SSH connection drops) closes the socket and
  exits 1, `craze bridge: its reader went away (stdout closed)`, since a quiet
  session would never write the byte whose failure says so. The look starts at
  stdin's EOF; a reader lost while stdin is still open is found by the next
  failed write instead. A stdout that is neither a pipe nor a Unix stream
  socket (a file, a terminal, a TCP socket) is not looked at.
- The socket's own EOF ends the pump and exits 0.

**The error contract: every failure is one line on stderr, exit 1** (the one exception, `--hub --no-start` with no hub running, exits 3; see below). That
covers every failure *before* the pump starts — resolving the target,
dialing, the peer check — and "nothing on stdout" is true only for those:
flag parsing is included, so a stray removed config-file environment
variable (see [Configuration](configuration.md#the-craze-directory)) in an
SSH environment still reads as a bridge error in this same shape. Once the
pump is running, stdout carries socket bytes only (see below); a failure
mid-stream still exits 1 with the same one stderr line, but after whatever
socket bytes were already relayed to stdout:

```text
craze bridge: no session running
craze bridge: no session <id>
craze bridge: 2 sessions running; pass --session <id>: <id> (grok, /a), <id> (claude, /b)
craze bridge: session <id> is unreachable: <reason>
```

`craze bridge: no session <id>` is the contract line for an unknown
`--session`: a device reading it back knows the id it asked for is not (or no
longer) running here, not that something else broke.

**`--hub`** relays to [the hub](#the-hub) instead of one session's host,
starting it when none runs (found, like a host, under the bridge process's
own `$HOME`). The same pump and the same error contract apply; the client
says `hello` to the hub and then reads the [roster](protocol.md#the-hubs-roster)
or splices itself to a session with
[`session.connect`](protocol.md#the-hub-splice). Plain `craze bridge` is
unchanged. **`--hub --no-start`** attaches to a running hub only and never
starts one, so a caller asking "is there a hub to reach?" does not create the
very hub it is asking about. With a hub it splices exactly as `--hub` does;
with none it prints `craze bridge: no hub is running` and exits **3**, the one
bridge failure that is not 1. A hub that is running but does not answer
(wedged) is ended, as everywhere, and nothing replaces it, so the answer is
the same: no hub is running. A wedged hub that cannot be ended (its start
token unreadable, or the signal refused) is a failure like any other: exit 1. Its own failures:

```text
craze bridge: --hub and --session cannot be used together: the hub's session.connect names the session
craze bridge: no hub: <reason>
craze bridge: no hub is running
craze bridge: --no-start needs --hub
craze bridge: the hub is unreachable: <reason>
```

| Code | When |
|------|------|
| 0 | The socket closed cleanly (the session ended, or the far side hung up) |
| 1 | Every failure above but `no hub is running`: no session, an ambiguous `--session`, an unreachable socket, a read or write error. Never 255 (`ssh`'s own exit code for a failed connection) |
| 3 | `--hub --no-start` and no hub is running (a wedged hub, ended, counts as none) |
| 127 | Not `craze bridge`'s own exit: what an SSH client sees when the far end's shell falls off the published binary ladder (see [Protocol reference](protocol.md#ssh-exec-what-a-client-may-assume)) without ever reaching a `craze` to exec |

## craze attach

```bash
./bin/craze attach
./bin/craze attach --session 01a0bbe5-69b4-79de-b75c-483a15b73d78
```

Runs the full TUI over a running craze session's control socket: the session another `craze` process in this directory is hosting, or
`--session`'s. Nothing is spawned, nothing binds a socket, no session claim is
taken, and no index row is written. Quitting it (`/exit`, <kbd>Ctrl+D</kbd>,
<kbd>Ctrl+C</kbd> when idle) **ends the session** on a host that can stop it,
as it does in every client; only a closed terminal or SIGTERM leaves it
running (see [Quitting vs. the session ending](#quitting-vs-the-session-ending)).

| Flag | Description |
|------|-------------|
| `--session` | A craze session id, a provider session id, or a host id, or a short form of one ([short ids](#short-session-ids)) (default: the one session running in this directory) |
| `--theme` | TUI theme preset. See [Configuration](configuration.md) |
| `--no-mouse` | Disable mouse reporting (wheel scroll and clicks) |
| `--no-background` | Keep the terminal's own background and text colours instead of the theme's |

`--continue`/`-c`, `--resume`/`-r`, `--provider` and `--model` are refused —
an attach joins a running session rather than starting or loading one:

```text
craze attach: --continue does not apply: attach joins a running session
```

### Resolution

With an explicit `--session`, the one entry it names (matched the way
[`craze bridge`](#craze-bridge) matches: by craze session id, provider
session id or host id, or a [short id](#short-session-ids)); an invalid `--session` — whatever its value, `""`
included — is a usage error, exit 2, before a registry read builds a path.
No match is exit 1:

```text
craze attach: no session <id>
```

and several matches is exit 2, listing them (ids do not collide in practice,
but nothing here assumes it).

With no `--session`, the live sessions whose workspace is the current
directory (both sides made absolute, cleaned and symlink-resolved, so
`/tmp/x` and macOS's `/private/tmp/x` are one directory): exactly one is the
target. Several is exit 2:

```text
craze: 2 running craze sessions in /abs/workspace:
  01a0bbe5…  /abs/workspace  My session
  01a0bbe6…  /abs/workspace
attach to one with: craze attach --session <id>
```

None in this directory is exit 1, naming the sessions running elsewhere (id,
workspace, and title when the session index has one) plus the same hint — or
just the first line alone when nothing runs anywhere:

```text
craze: no running craze session in /abs/workspace
  01a0bbe7…  /abs/other      Other session
attach to one with: craze attach --session <id>
```

A listing never connects to a session just to describe it: the workspace and
title come from the registry and the session index alone.

Resolution runs before the terminal is checked, so a usage error or an
unambiguous exit 1/2 above is reported whatever stdout is; only once a target
is resolved does attach refuse a non-tty the same way the TUI does (a real
termios check per OS, so `craze attach >/dev/null` is refused too):

```text
craze attach: refusing to start TUI on a non-tty
```

A resolved target that cannot be dialled — the socket is gone, or the peer
check fails — is exit 1:

```text
craze attach: session <id> is unreachable: <reason>
```

### Viewer mode

The pickers, provider persistence, session swaps, host status reporting
(the herdr pane or roost tab belongs to the host) and session-index writes
are all the host's; an attach does none of them. Shell mode (`!`) still runs
locally, in the session's own workspace. The permission chip shows the
host's permission mode (its `--force`/`--no-force`) when the host advertises
it, and falls back to craze's own default (yolo) for an older host that does
not.

### Keys

Identical to the host TUI's: the session — its queue and its
turn — is shared, so the first <kbd>Ctrl+C</kbd> while a turn works cancels
the turn and clears the queue for **every** attached client, exactly as it
does in the host TUI. <kbd>Ctrl+C</kbd> when idle, a second <kbd>Ctrl+C</kbd>,
<kbd>Ctrl+D</kbd> and `/exit` all end the session
([below](#quitting-vs-the-session-ending)).

### Quitting vs. the session ending

Quitting `craze attach` is the same act as quitting the host's own TUI: <kbd>Ctrl+C</kbd> when idle, a second <kbd>Ctrl+C</kbd>,
<kbd>Ctrl+D</kbd> and `/exit` ask the host to **stop the session**
(`session.stop`). It ends for every client attached and stays resumable if
it has an index row; the attach exits 0 and prints nothing more (1 after a
failed start). Two things do not end it, and are **view closes** — the attach
detaches, exits 0, and the session goes on running on its host: SIGTERM, and a
closed terminal (SIGHUP).

A host that cannot stop its session — a TUI-hosted one (the in-process
opt-out), or one from an older craze — is detached from instead, and one line
on stderr says so:

```text
craze: that session runs in an older craze; close it there
```

A stop that went unanswered (the host stopped reading, or the two-second
deadline passed) is exit 0 too, saying so:

```text
craze: the session may still be running: <reason>
```

An attach TUI whose session ended some other way — another client's stop, the
host's own quit, the host's idle exit — prints one line on stderr once its own
screen is restored, and exits 0:

```text
craze: session ended
```

A transport failure the client's redials could not recover from — the
session may still be running, but this client lost it — is exit 1 instead:

```text
craze: lost the session: <reason>
```

### `craze -c` of a running session

See [A session already running in another craze](#a-session-already-running-in-another-craze):
`--continue`/`-c` (and a `--resume` choice) of a session already running in
another `craze` attaches to it through this same command, rather than
refusing.

## craze ps

```bash
./bin/craze ps
./bin/craze ps --json
./bin/craze ps --no-hub
./bin/craze ps --json --brief
./bin/craze ps --saved [-C <dir>] [--json] [--no-hub]
```

Lists every running craze session of this user on this machine — every live
host in the [registry](protocol.md#the-registry) under `$HOME` that has a
craze session id, whichever terminal or `CRAZE_HOME` started it — one row
each, from [the hub](#the-hub)'s roster:

```text
SESSION   STATE        PROVIDER  MODEL                       DIR       SINCE  TITLE
0000a001  needs you    grok      composer-2.5                ~/proj-a  2m     fix the flaky test
0000c003  starting     claude    -                           ~         3h     add the ps command
0000e007  idle         native    muse-spark-1.3-contributor  ~/newer   5m     -
```

| Column | |
|--------|---|
| `SESSION` | The last eight characters of the session's craze id: its random end. A craze id is a UUIDv7, whose first characters are its clock's, the same for every session started within a minute or so. `--json`, `craze attach --session` and `craze bridge --session` take the whole id |
| `STATE` | The session list's state: `needs you` (an ask is open), `working`, `starting` (its host has not answered yet), `failed` (its start or its last turn failed), `idle`, or `unreachable` (listed, and its socket does not answer) |
| `PROVIDER` | The session's provider |
| `MODEL` | The session's current model id, as `--model` takes it (its row's [`model`](protocol.md#the-row-facts)), cut with `…` to 32 cells; `-` when its host does not say (a craze from before plan 035) or has not answered yet. `--json` carries the whole id |
| `DIR` | The session's working directory, `~` for `$HOME` |
| `SINCE` | How long the session has been in its state, in one unit (`42s`, `5m`, `3h`, `6d`); `-` when its host does not say (an older craze) |
| `TITLE` | The session's title, else its first prompt (the session index's title), else `-`: one line, cut with `…` to what is left of the terminal's width, or to 100 cells when stdout is not a terminal |

Rows are ordered by state, in the order above, then newest in its state
first. On a terminal no line is wider than it: when fewer than 10 cells are
left for the title, `DIR` gives up cells first (down to 10), its paths cut
from the left so their ends stay, and a terminal too narrow even for the
other columns has every line cut. With nothing running it prints `no
sessions running`.

| Flag | Description |
|------|-------------|
| `--json` | Print the hub's roster (its `sessions.list` result, [the protocol's](protocol.md#the-hubs-roster) roster rows) on one line instead of the table; with `--saved`, the [`sessions.saved`](protocol.md#sessionssaved) result |
| `--brief` | With `--json`: the same rows without each session's `catalogs`, its model and mode lists, which are most of a row's size. A usage error, exit 2, without `--json`, whose table has none to leave out, and with `--saved`, whose rows have none |
| `--no-hub` | Read each session's host directly, without the hub; with `--saved`, the session index |
| `--saved` | List the saved sessions instead — not running, ready to reopen — newest first ([below](#saved-sessions)) |
| `-C`, `--dir <dir>` | With `--saved`, only the sessions that ran in this directory (made absolute and cleaned, then matched exactly). Without `--saved` it is a usage error, exit 2 |

`--no-hub` — and any failure to have a hub (none could be started, or it did
not answer within 10 s) — reads each host itself, exactly as the hub would
(one round of the same poll; the same rows), and says so on stderr:

```text
craze ps: --no-hub: reading each session's host directly
craze ps: the hub is not available (<reason>); reading each session's host directly
```

With `--json`, that roster's `epoch` is `""` and its `cursor` 0: it is no
hub's. `craze ps` exits 0 unless that read fails too — the registry cannot be
read — which is exit 1 with the reason on one line.

### Saved sessions

`craze ps --saved` lists this craze directory's **saved sessions**: those in
its [session index](configuration.md#session-index) that no running host
serves — what the [session list](tui.md#session-list)'s saved rows are,
chosen by the same rule — newest first, at most 200:

```text
SESSION   PROVIDER  DIR       AGE  TITLE
4c1d7e90  claude    ~/proj-a  2h   fix the flaky test
legacy01  grok      ~/proj-b  3d   -
```

| Column | |
|--------|---|
| `SESSION` | The last eight characters of the session's craze id, as `craze ps` shows a running one; a row from a craze before craze ids shows its provider session id's last eight |
| `PROVIDER` | The session's provider |
| `DIR` | The directory it ran in, `~` for `$HOME`; cut from the left on a narrow terminal, as `craze ps`'s is |
| `AGE` | How long since it was last active, in one unit (`42s`, `5m`, `3h`, `6d`) |
| `TITLE` | Its title, else `-`: one line, cut with `…` to the terminal's width (100 cells when stdout is not a terminal) |

One row per session, its newest — the row a reopen loads — listed only
when its provider is one this craze can resume (a session whose newest row is
a newer craze's, of a provider this one does not know, or of the retired
`cursor`, is not listed at all)
and the row is well-formed (a hand-edited row whose craze id is not one a load
takes — `[A-Za-z0-9._-]`, at most 128 bytes — is not:
[bounds](protocol.md#sessionssaved)), and **sub-agents' sessions are left out** (the session list shows
them, tagged). A session whose host is stopping is listed at once. A session
whose directory has gone is still listed: nothing is `stat`'ed. With nothing
saved it prints `no saved sessions`; with more than 200 (the index holds up
to 500), stderr says `craze ps: more saved sessions than these 200: only the
newest are listed`.

It lists through a **running** hub's [`sessions.saved`](protocol.md#sessionssaved)
and never starts one: the index is this craze directory's to read too. It
asks only a hub whose `hello` says [`reopen`](protocol.md#the-hubs-result) —
the capability that says a hub can list saved sessions and
[reopen](#craze-new-load) them. With no hub running, with `--no-hub`, or when
the hub cannot answer — one from an older craze, whose `hello` lacks
`reopen` — it reads the index itself, through the same function the hub
answers with, and says so on stderr:

```text
craze ps: no hub is running; reading the session index directly
craze ps: --no-hub: reading the session index directly
craze ps: the hub cannot list saved sessions (an older craze's); reading the session index directly
craze ps: the hub is not available (<reason>); reading the session index directly
```

`--json` prints the `sessions.saved` result on one line — `{"sessions":[…],
"more":…}`, each session's `id` what reopens it — byte for byte the same
through the hub or from the index. A hub that outlived an upgrade answers as
its older craze would, so a session it lists of a provider this craze cannot
resume (the retired `cursor`'s) is left out here too, in the table and under
`--json`, whose line is then written as this craze writes it. An index that cannot be read lists
nothing, exit 0 — the hub's log says why, or stderr when `craze ps` reads the
index itself; a registry that cannot be read, or one holding a live host's
entry that cannot be read, is exit 1 (a running session could not be told
from a saved one).

### The hub

The hub is one process per user and craze directory (`CRAZE_HOME`), `craze
hub`: it serves the [roster](protocol.md#the-hubs-roster) of every running
session and a [splice](protocol.md#the-hub-splice) to any one of them, on a
socket of its own in the runtime namespace. **Nothing needs starting by
hand:** `craze ps`, [`craze new`](#craze-new), `craze bridge --hub` and the
TUI's [session list](tui.md#session-list) start it when none runs —
re-executed, in a session of its own, its stdio on `/dev/null` — and the next
one finds it. A hub that does not answer is replaced.

It **exits by itself 60 seconds after the last host has gone and the last
client has disconnected** — one nobody ever connected to included — and
while any session runs it stays. Killing it loses nothing: hosts run on
without it, and the next `craze ps` starts another. A hub that outlives an
upgrade which removed its craze (Linuxbrew) cannot start sessions: its
refusal names its pid to `kill` (for an older craze's hub, `craze new` adds
it), and it serves on until then ([Upgrading while sessions
run](../getting-started/upgrading.md#upgrading-while-sessions-run)).

Its log is `~/.cache/craze/host-logs/hub-<ns>.log`, beside the
[host logs](configuration.md#host-logs) (under the process's own `$HOME`;
`<ns>` names the craze directory), rotated once at 4 MiB like a host's. On
macOS it says, as the hub starts, which login session the hub runs in —
`macOS login session: GUI (audit flags 0x2030)`, or `not GUI` for one first
started over `ssh` — because every session it creates inherits it
([`craze new`](#craze-new) says why that matters).

## craze new

```bash
./bin/craze new "fix the flaky test"
./bin/craze new -C ~/projects/lumen --provider grok --effort high "add the ps command"
./bin/craze new --title "ps command" "add the ps command"
./bin/craze new --json
./bin/craze new --load 4c1d7e90
```

Starts a session in the background — in its own host, through the hub's
[`session.create`](protocol.md#sessioncreate) — in the current directory or
`-C`'s, and returns once the session has started, its first prompt (the
arguments, joined by spaces) sent to it when there is one:

```text
started 8327352e in ~/projects/lumen
```

The id is the session's short id, as [`craze ps`](#craze-ps) shows it. When
the prompt was sent and its answer lost, a second line says `the prompt may
not have reached it`: the session exists, and may be working on it. The
session runs on as any detached session does — `craze attach`, the session
list (`←`) and `craze ps` find it — until its host's idle exit.

| Flag | Description |
|------|-------------|
| `-C`, `--dir <dir>` | Start the session in this directory (default: the current one) |
| `--provider <id>` | The session's provider. Without it the hub's configured default — `provider` in `config.toml`, the one the last session to start persisted; the retired `cursor` there is grok, with the [retired warning](#the-retired-cursor-provider) once on stderr (stdout, `--json`'s included, unchanged) and in the hub's log — and with none configured the create is refused (plain mode: `craze new: no default provider yet; pass --provider grok, claude, antigravity, codex or native`, exit 1; `--json` passes the hub's refusal through). An unknown id is a usage error, exit 2, kind `config` under `--json`; a `--provider` of the retired `cursor` is refused that way before any hub is asked, with what to run instead |
| `--model <id>` | The model to start on. Without it the session uses the agent's own default: craze keeps no default model of its own for an ACP provider |
| `--effort <value>` | The effort to start at, where the model offers one (as the [session flag](#flags)) |
| `--fast` / `--no-fast` | The fast setting to start with, where the model offers one |
| `--no-force` | The session's agent asks for permission, and a client answers (the default is a plain launch's: `--force`'s bypass — `config.toml` has no permission setting) |
| `--title <title>` | Name the session from its start, pinned as [`/rename`](tui.md#slash-commands) pins a title: every row that describes it carries it from the first one — in `craze ps`, the session list and the hub's roster (a roster subscription opened before the create may first receive a `connecting` placeholder with no row yet, before the titled `reachable` row), and no title the agent or the first prompt would give it replaces it (a later `/rename` does). Normalized as `/rename` normalizes one, to exactly what the session stores and the index holds — escape sequences, control characters, the zero-width space, word joiner and byte-order mark, and bidirectional embeddings, overrides and isolates dropped (ZWJ and ZWNJ kept), invalid UTF-8 as U+FFFD, one line with whitespace collapsed, at most 120 characters, the ends trimmed ([`session.create`](protocol.md#sessioncreate) lists it exactly); one that comes to nothing (`--title ""`, blank, only such characters) is a usage error, exit 2. Needs a hub whose create takes a title (below). With `--wait` the host this starts is named the same way |
| `--json` | Print the hub's answer (`session.create`'s result: the session as the roster lists it, and the prompt's outcome; with `--load`, `session.reopen`'s) on one line |
| `--wait` | Start an unattended session without the hub, send it the prompt and wait for its turn's result ([below](#craze-new-wait)) |
| `--load <id>` | Reopen a saved session through the hub instead of starting one ([below](#craze-new-load)): an id [`craze ps --saved`](#saved-sessions) prints, or a whole one |
| `--allow-same-provider` | Start the session even on the provider the agent running this command is on, which `craze new` otherwise refuses ([below](#starting-your-own-provider)). Taken by every path: plain, `--wait` and `--load` |

`--timeout`, `--max-message`, `--prompt-file`, `--remove-prompt-file`,
`--plan`, `--ask`, `--web-search` and `--no-web-search` are `--wait`'s alone:
without it each is a usage error (`craze new: --plan needs --wait`, exit 2). A
session plain `craze new` starts is a person's, whose web search asks.

#### Starting your own provider

`craze new` is how one coding agent hands work to another, and an agent never
needs it for its own provider: its own sub-agent tool does that. So when craze
can tell which provider the agent running it is on, and the session would start
on that same provider, it refuses, **exit 2**, kind `usage`, before any hub or
session is started (a `--prompt-file` is not read, and stays where it was):

```text
craze: this agent already runs on claude; use your own sub-agent tool for claude work, not craze (--allow-same-provider overrides)
```

With `--json` it is the [usage object](#usage-errors-under-json).
`--allow-same-provider` starts the session anyway.

The caller is read from the environment, in this order:

1. `CRAZE_SESSION_PROVIDER`, when set: craze sets it for every agent a session
   starts, to the session's provider — an ACP agent in its own environment,
   native in its shell commands' — replacing any it inherited, so it names the
   immediate caller.
2. Otherwise `claude` when `CLAUDECODE=1` (Claude Code's Bash tool sets it),
   `grok` when `GROK_AGENT=1` (grok sets it in every shell command its agent
   runs; only exactly `1` counts, since a user may export an agent's name
   there), `antigravity` when `ANTIGRAVITY_AGENT` is set (a standalone
   `agy`'s shell commands set it), or `codex` when `CODEX_THREAD_ID` is set (a
   standalone `codex`'s shell commands set it) — exactly one of them. With two
   or more, one started another and the caller is unknown: nothing is refused.

`CURSOR_AGENT` is not read: the unified grok build sets `GROK_AGENT` beside
it, and Cursor's editor agent may set it without being grok. If
your terminal exports `ANTIGRAVITY_AGENT` outside `agy` (the Antigravity desktop
app's may) or `CODEX_THREAD_ID` outside `codex`, `craze new` targeting that
provider from it is refused: pass `--allow-same-provider`. So a
grok session that Claude Code started (both `CLAUDECODE=1` and
`CRAZE_SESSION_PROVIDER=grok`) may start claude, and not grok.

The provider checked is the one each path would start: `--provider`'s; for plain
`craze new` without it, the hub's default (`sessions.createOptions`'s
`defaultProvider`, or `config.toml`'s `provider` when no hub runs), which the
create is then bound to, and none (no default, or one craze does not know) is
not checked; for `--wait` without it, `config.toml`'s `provider`, never
`CRAZE_PROVIDER`; for `--load`, the saved session's own. A retired `cursor`
default, on either path, is checked as grok, which is what starts — on plain
`craze new` from `config.toml` whether or not a hub runs — and is not bound
into the create, so the session stays a default's and does not save grok as
one. `craze send`, `wait` and `cancel` are never refused: they continue a
session already started.

The session's host finds its agent binary as a session the list starts for
another provider does — `[agents]` in `config.toml`, then `PATH`: a hub never
hands a host the launch's `--agent-bin` or `CRAZE_AGENT_BIN`. It persists its
provider as the next plain launch's default, as every new session does,
unless it is grok standing in for a retired `cursor` default: a fallback is
never saved.

A refusal is the hub's own words on one line, exit 1 — a session whose start
failed (`the session did not start: …`, its host's error), a
directory that does not exist, no provider. When a start failed because the
agent exited with a non-zero status or a signal after craze sent it
`initialize`, the error ends with **the agent's own last words**: its last
non-blank stderr lines, from what craze had captured when the failed start
collected them — first waiting up to half a second for its copy of that stderr
to finish — sanitized and folded onto the line with ` / `, at most 512 bytes,
and **not redacted** — `acp: agent exited: exit status 1: Error: Your macOS
login keychain is locked. / Run security unlock-keychain and try again.` for
an agent that keeps its sign-in in a locked keychain. An agent that exits before craze sends
`initialize`, or exits 0, gets craze's own words only. Everything the agent
printed is in the [host's log](configuration.md#host-logs). So is a session that started and
refused its first prompt: it runs on, idle, and the line says why. A hub from
before `craze new` says `this hub (craze <v>) cannot create sessions; it exits
once no session runs and no client is connected, or stop it now with kill
<pid> (no session ends)`: it is not replaced, and the next `craze new` after
it has gone starts this craze's. Likewise `--title` against a running hub from before
titles (its `hello` has no [`createTitle`](protocol.md#the-hubs-result)) is
`this hub (craze <v>) cannot set a title at create; it exits once no session
runs and no client is connected, or stop it now with kill <pid> (no session
ends)`, exit 1 (with `--json`, that message as the error object's): nothing is sent
to it, and no session is created without its title — run it again once that
hub has exited or been stopped, or create without `--title` and `/rename` the session.

A hub whose craze an upgrade removed (Linuxbrew deletes the old version's
directory) cannot start the session's host, and says so: `this hub's craze
(<path>) was replaced by an upgrade: stop this hub with kill <pid> (no session
ends) and run this again`; it goes on serving until you do. A hub of another
craze version than this one that cannot start the host — an older hub says
only `the session host cannot be started` — gets the way out added after its
words, from its `hello`: `; the hub (pid <pid>) runs craze <v> and this is
craze <this>: if craze was upgraded, stop that hub with kill <pid> (no
session ends) and run this again`. That addition is the stderr line's alone:
with `--json` the object is the hub's error as it sent it. See [Upgrading
while sessions
run](../getting-started/upgrading.md#upgrading-while-sessions-run).

Each run creates under a request id of its own, and a
connection to the hub that ends before the answer (the hub restarted
mid-create) is tried once more under the same id, so the new hub answers the
session the first one started rather than start a second.

**`--json` failures.** With `--json`, every failure also prints **one JSON
object** on stdout before the exit; the stderr line and the exit code are as
without `--json`. The one exception is stdout itself failing: a result that
cannot be written (stdout closed, a full disk) exits 1 with the write's error on
stderr, and stdout may hold nothing or part of the object. A refusal by the hub
is the wire's error, whole, under `error`, so a script reads `.error.data.code`,
`.error.data.reason` and `.error.data.cause` where it reads them on the wire, and
beside it `kind`, one of the [failure kinds](#failure-kinds):

```json
{"error":{"code":-32000,"message":"the session did not start: acp: agent exited: exit status 1: Error: KEYCHAIN LOCKED / Run unlock and retry.","data":{"code":"not_accepting","reason":"start_failed","cause":"acp: agent exited: exit status 1: Error: KEYCHAIN LOCKED / Run unlock and retry.","kind":"start_failed"}},"kind":"start_failed"}
```

Any other failure (no hub to be had, a `-C` that is no directory, an answer
that does not decode) is the message alone, and the kind:

```json
{"error":{"message":"/no/such/dir is not a directory"},"kind":"workspace"}
```

A usage error (exit 2) prints the [usage object](#usage-errors-under-json)
every command does. A success has no `error` key, and a session that started but
refused its first prompt is still the success object (exit 1, as before). Check
the exit code, then `.error`. This is plain `craze new`'s shape; `craze new
--wait` prints a [waiting command's](#craze-wait).

On macOS a session the hub creates runs in the hub's login (security)
session, and a hub keeps the session of whichever command first started it
for as long as it runs — and it runs while any session does. The login
keychain is unlocked only in the GUI login session, so an agent that keeps
its sign-in there needs craze, or its hub, **started from a terminal in your
Mac's login session** — a Roost tab, Terminal.app. craze does not judge that
ahead of a start (grok keeps its sign-in in its own home, not the keychain):
no provider is marked unavailable for it, and the start goes on. When a host
the hub first started over `ssh` sees its agent exit at the start, the error
ends with a hint naming the hub's pid, `…; this session runs outside your
macOS login session (its launcher was started over ssh): if the agent needs
the login keychain, stop the hub with kill 4242 (no session ends) and run this
again from a terminal in your Mac's login session (a Roost tab,
Terminal.app)`. `kill <hub pid>` ends only the hub: every session runs on,
and the next `craze new` starts a hub where it runs. The hint is added only
when the agent exited, and it says "if": being outside the login session does
not prove the keychain is what stopped the agent.

### craze new --load

```bash
./bin/craze ps --saved
./bin/craze new --load 4c1d7e90
./bin/craze new --load 0190ab12-cd34-7ef0-8123-456789abcdef --json
```

Brings back a [saved session](#saved-sessions) — one whose host has gone (an
idle exit, a reboot, a closed terminal) — through the hub's
[`session.reopen`](protocol.md#sessionreopen), and returns once its start
is done:

```text
reopened 4c1d7e90 in ~/projects/lumen
```

The session is loaded in a host of its own (`craze serve --load`), in the
directory it ran in and with the provider it ran with, as the session list
resumes one. When a host serves the session already — another client
reopened it, or it never stopped — the hub joins that host instead, starts
nothing and says so:

```text
already running 4c1d7e90 in ~/projects/lumen
```

Either way the session then runs as any detached session does: `craze
attach`, `craze send`, the session list and `craze ps` find it, and with
nobody attached its host idles out (within 5 minutes while it has had no new
prompt). It sends no prompt: `craze send` it one.

**The id.** It is resolved against this craze directory's session index —
running sessions included, so a reopen of one says `already running` — with
the [short session ids](#short-session-ids)' tiers, the first that matches
deciding:

1. an exact id: a craze session id, a provider session id, or
   `<provider>:<providerSessionId>` (the `id` `craze ps --saved --json`
   prints for a row from a craze before craze ids);
2. a craze session id's **end** — `craze ps --saved`'s `SESSION` — or, for a
   row with no craze id, its provider session id's end (what `SESSION` shows
   for one);
3. a craze session id's beginning.

A suffix or a prefix needs at least four characters. Two sessions in the
deciding tier are refused, exit 1, naming them (`craze new: 2 saved sessions
match 1111: aaaa1111 (claude, /w), bbbb1111 (grok, /v)`); none is `craze
new: no saved session <id> (craze ps --saved lists them)`, exit 1. A session
of the retired cursor provider is never a candidate, but an id naming one
exactly — its craze id, `cursor:<id>` or its provider session id, or any
row's of a session whose newest row is cursor's (a load takes the newest, so
an older grok row of it names it too) — is `craze new: that session's
provider "cursor" is not one this craze can resume; Cursor's models now run on
grok: --provider grok --model composer-2.5`, exit 1. It is answered once no
session matches the id exactly, before the id is tried as the end or the
beginning of a craze id, so another session whose id merely ends with it is
never opened in its place. The whole id goes to the hub.

`--json` is the only other flag it takes: it prints `session.reopen`'s
result — `{"session": <roster row>, "joined": …}` — on one line. Like plain
`craze new`, it never reads stdin. A prompt, and `--prompt-file`,
`--provider`, `--model`, `--effort`, `--fast`, `--no-fast`, `--no-force`,
`--title`, `-C`/`--dir`, `--wait`, `--plan`, `--ask`,
`--timeout`, `--max-message`, `--web-search` and `--no-web-search`, are usage
errors, exit 2 (`craze new: --load
does not take --provider: a reopened session keeps its own`): a reopened
session keeps its own directory, provider and settings (its web search
choice included).

It waits up to **4 minutes** for the hub's answer (the hub's own bound is
180 s). A refusal is the hub's words on one line, exit 1: a session whose
directory has gone (`that session ran in <dir>, which is no longer a
directory`), one whose start failed (`the session did not start: …`, its
host's error), one still held by a host that has not finished stopping
(`that session is held by host <id> (pid <pid>), which has not finished
stopping; try again`). With `--json` each failure is one JSON object, as
plain `craze new`'s are. A connection to the hub that ends before the answer
is tried once more with the same id: a reopen is safe to send again, and ends
on whatever host serves the session then.

A running hub from before reopen (its `hello` has no
[`reopen`](protocol.md#the-hubs-result)) is `this hub (craze <v>) cannot
reopen a saved session; it exits once no session runs and no client is
connected, or stop it now with kill <pid> (no session ends)`, exit 1: nothing
is sent to it. A `spawn_failed` from a hub of another craze version gets the
same upgrade remedy as plain `craze new`'s.

A session whose row records a [web search choice](#web-search-flags) needs a
hub whose hosts apply it (its `hello` says
[`reopenWebSearch`](protocol.md#the-hubs-result)): a hub starts its hosts from
its own executable, so one still running from before the record — an older
craze that outlived an upgrade — would open the session without the choice.
Such a hub is `this hub (craze <v>) cannot reopen a session created with
--web-search or --no-web-search; it exits once no session runs and no client
is connected, or stop it now with kill <pid> (no session ends)`, exit 1, and
nothing is sent to it; it still reopens a session that records none.

### craze new --wait

```bash
./bin/craze new --wait --provider native --model chatgpt/gpt-6.1-sol "fix the flaky test in stats/"
./bin/craze new --wait --timeout 9m --max-message 20000 --provider grok --prompt-file /tmp/task.md --remove-prompt-file
./bin/craze new --wait --plan --provider grok --model composer-2.5 --json "how would you split core.py?"
./bin/craze new --wait --exit-after-turn --session-file /tmp/run.json --provider native --json "fix the flaky test in stats/"
```

Hands a task to a new session and prints its result: what a coding agent runs
to delegate work to a model craze can drive. It is another path than plain
`craze new`'s — **no hub**: the session's host is started here, as the TUI
starts its own, and runs **unattended**:

- **Questions** the agent asks are answered with their first option, as
  [`craze prompt`](#craze-prompt) answers them, and **a plan** it presents
  ends the turn there: it is the result (`plan`), never accepted on the
  agent's behalf — so the agent cannot go on to carry it out unread (each is
  listed in the result, `auto-answered:`, a plan as `returned`). Permissions
  are allowed under the default bypass; with `--no-force` a permission
  request stays open for a person to answer (`needs_input`, exit 4).
- **No background work**: a native session runs every sub-agent and every
  shell command in the foreground, so a turn is whole when it ends.

The command starts the host, sends it the prompt and follows the turn the
prompt became to its end, printing the result exactly as
[`craze wait`](#craze-wait) prints one — the turn's last message and a footer,
or one JSON object with `--json` — and exiting with its status's code
([Waiting commands](#waiting-commands)): 0 completed, 3 failed or cancelled, 4
needs_input, 5 running at `--timeout`. The session runs on once the turn has
ended, until its host's [idle exit](configuration.md#host-idle-exit) (ten minutes
by default, `host_idle_exit_unattended`) or [`--exit-after-turn`](#ending-with-the-turn):
[`craze send`](#craze-send) gives it the next prompt, with the context of the
first; `craze attach`, `craze ps` and the session list find it like any
session.

The host is detached from the command: in a session of its own, so it
outlives the shell and the process group that ran it, and out of the
command's process tree — craze starts it through a short-lived process that
exits at once. So stopping the command — `Ctrl+C`, `SIGTERM`, or a tree kill
such as Claude Code's TaskStop, which signals every process descended from
the one it stops — never ends the host: the command cancels its own turn
(**Signals**, below) and the session goes on. The host is handed the
environment a session the hub creates is handed: none of `CRAZE_PROVIDER`,
`CRAZE_AGENT_BIN`, `TMUX`, `HERDR_*` or `ROOST_*`. So it finds its agent
binary in `[agents]` in `config.toml`, then on `PATH`, as such a session does.
Its [session index](configuration.md#session-index) rows carry `unattended`,
the settings it started with.

| Flag | Description |
|------|-------------|
| `-C`, `--dir <dir>` | The session's directory (default: the current one) |
| `--provider <id>` | The session's provider; without it `provider` in `config.toml` (the retired `cursor` there is grok, with the [retired warning](#the-retired-cursor-provider)), and with none configured exit 1 (`no default provider yet; pass --provider …`), as with one craze does not know (`config.toml's provider "x" is not one this craze knows; pass --provider …`) |
| `--model`, `--effort`, `--fast` / `--no-fast`, `--no-force` | As plain `craze new`'s, but on the native provider `--model`, an explicit `--effort` and `--fast` are [checked before the host starts](#model-checks): a model that is not there, an effort the model does not list, and `--fast` are refused, exit 1 |
| `--title <title>` | As plain `craze new`'s: the session's name from its start, pinned, normalized the same way (one that comes to nothing is a usage error). No hub is asked, so no hub's `createTitle` is needed: the host this starts is named directly |
| `--web-search`, `--no-web-search` | Offer the native session the web tools (`websearch`, `webfetch`), or offer none, whatever the home says ([below](#web-search-flags)); recorded for every later load. Both together exit 2. `--web-search` that cannot be honoured is [refused](#model-checks) before the prompt is read and before any host starts, exit 1 |
| `--plan`, `--ask` | Start in plan or ask mode — for a native session, `--ask` refuses edits and the shell, and `--plan` refuses edits but the agent's own plan file and lets the shell through; a task that says "read-only" is a request, not a rule. **The turn ends at the plan, on every provider**: the result is `completed` with the plan (`plan`), the session still in plan mode. A native session accepts its own plan and stops; on grok craze accepts nothing — it answers the plan cancelled and ends the turn (its stop reason `cancelled`, the plan auto-answered `returned`) — since an ACP agent told its plan is accepted goes on to carry it out. A plain `craze wait` afterwards reports such a turn the same way while its host still holds the turn's events, and `cancelled` once it does not; `craze wait --from <handle>` — the handle `craze send` prints — recognises it whenever its replay is honoured |
| `--prompt-file <path>` | Read the prompt from this file, `-` for stdin ([The prompt](#the-prompt)) |
| `--remove-prompt-file` | Delete `--prompt-file`'s file once it has been read |
| `--timeout <duration>` | Stop waiting after this long, counted from the command's start — the host's start included: `running`, exit 5, with a handle. Before the prompt was sent, the session is stopped instead, exit 1, `timed out before the prompt was sent` |
| `--max-message <n>` | As `craze wait`'s |
| `--exit-after-turn` | End the session with its turn: no other prompt is admitted, and the host is gone by the command's exit, with [these exceptions](#ending-with-the-turn) |
| `--session-file <path>` | Write the session's identity to this file as soon as its host is ready, and the handle once the prompt is taken ([below](#the-session-file)) |
| `--json` | Print the result as one JSON object; a failure as `{"error":{"message":…,"kind":…,"retryable":…}}` ([failures](#failures-and-kinds)) |

**Signals.** The prompt is the command's own, as a handle's turn is
`craze wait --from`'s: `Ctrl+C`, `SIGTERM` or `SIGHUP` remove it while it is
queued (`dropped`) or cancel its turn by its id (`cancelled`), exit 3, within
2 seconds; a second signal exits at once. The signal is the command's alone —
the host, out of its process tree, never receives it — so the session runs on
for [`craze send`](#craze-send). One that comes before the prompt
was sent — while the host starts, or the session does — stops the session the
command started: `cancelled`, exit 3, its error `interrupted before the prompt
was sent; the session it started was stopped` — or, when a second signal
already came, `… was told to stop`: the stop is sent, and the command does not
wait for the host to go. A prompt whose answer was lost, or cannot be read,
may have reached the session, which is then never stopped.

To run a waiter with no terminal, so that no signal reaches it, from a program that
reads its result later, see [a waiter run detached](#a-waiter-run-detached).

A provider that cannot start is exit 1 with the host's own words, and the
session is stopped:

```text
craze new: session 8327352e did not start: agent binary not found: /opt/grok/bin/grok; install it, or set [agents].grok in ~/.craze/config.toml; the session it started was stopped
```

A prompt whose answer was lost with its connection is never sent again: exit
1, `the prompt may not have reached it; craze wait <short> follows the
session`.

#### Model checks

The command checks what it was asked for **before any host is spawned**, so a
refusal starts no session and sends no request to a model provider: a
`--web-search` that cannot be honoured, on any provider, and on the native
provider (`--provider native`, or `provider = "native"` in `config.toml`) the
model, against the native model table it loads itself — the one [`craze
models`](#craze-models) reads. Each refusal is exit 1, kind `config`, with a
`detail` a program reads instead of the message:

| `detail.reason` | When | Message |
|-----------------|------|---------|
| `web_search_not_offered` | `--web-search` cannot be honoured: the provider is not native, `config.toml` turns web search off (`websearch = false`, an invalid `websearch` value, or a `config.toml` craze cannot read), or `CRAZE_TEST_EXA_MCP` is not a loopback URL. Checked first — before the prompt is read, so `--prompt-file` (and `--remove-prompt-file`'s file) is left as it was — and it wins over a model refusal. `--no-web-search` is never refused | `--web-search cannot be honoured: config.toml turns web search off (websearch = false)`, or `… web search is a native provider feature` |
| `model_unknown` | `--model` names no model (matched exactly as the session would match it, `<provider id>/<alias>` included) | `native: unknown model "<model>"; craze models lists the models` (a session's own start error, which a person reads, lists them) |
| `model_retired` | `--model` names an alias the catalog retired; `detail.replaced_by` names the replacement when the catalog has one | `native: <alias> was retired; use <replacement>` — the replacement before anything else |
| `effort_not_offered` | With `--model`, an `--effort` the model does not list (its levels in any case) | `--effort minimal: openai/gpt-6.1-sol offers low, medium, high, xhigh, max`, or `… has no effort control` |
| `fast_not_offered` | `--fast`: no native model has a fast variant. `--no-fast` is accepted, and changes nothing | `--fast: <alias> has no fast variant` |

```json
{"error":{"message":"native: openrouter/gpt-6.1-sol was retired; use openrouter/gpt-sol-latest","kind":"config","retryable":false,"detail":{"reason":"model_retired","model":"openrouter/gpt-6.1-sol","replaced_by":"openrouter/gpt-sol-latest"}}}
```

`web_search_not_offered` carries the reason alone: no `detail.model`. If the
host itself refuses `--web-search` (the config changed between the check and
its start), the failure has the same message and no `detail`.

```json
{"error":{"message":"--web-search cannot be honoured: config.toml turns web search off (websearch = false)","kind":"config","retryable":false,"detail":{"reason":"web_search_not_offered"}}}
```

`detail.model` is always there on the four model reasons: the model's alias as it
resolved, or as given when nothing did (only an alias's characters, at most 256
bytes), and `""` when nothing was named (`--fast` with no `--model`) or the name
held none of an alias's characters. `detail.replaced_by` is there only with
`model_retired`, when the catalog names a replacement. A refusal on a
[deprecated](configuration.md#deprecated-models) model carries its [notice](#model-notices)
too. With no `--model`, the session's start model is the host's to choose,
and `--effort` is not checked: a level it does not offer leaves the model's own,
as everywhere else. With no `--effort`, the model starts at its remembered effort
when the model memory has one, else at its default (`defaultEffort` in [`craze
models`](#the-models-document)); a waiting command never writes the memory.

This check is the only strict one: plain `craze new`, `craze send` (which takes no
`--model` or `--effort`, and never checks again — a reload starts with what the
session recorded), `craze prompt`, the TUI, and the ACP providers keep the lenient
rule of the [session flags](#flags). A model table this command cannot load checks
nothing, and the host then refuses the start as it always has (its own message,
which lists the models for one that names nothing, with no `detail`). A stored session whose recorded `--model` has since been
retired fails its reload on `craze send` with kind `config`, the replacement
named; start a new session on it.

#### Web search flags

A native session's [web tools](configuration.md#native-web-search) —
`websearch` and `webfetch`, through Exa — are decided when it opens. A session
that answers its own questions, as this one does, is offered them only when
someone has decided: `config.toml`, a remembered Allow from the TUI, or one of
these flags, which `craze prompt` and `craze serve` take too:

- **`--no-web-search`** guarantees no web tools. It beats any setting in the
  home — `[websearch]` in `config.toml` and a remembered Allow — and is never
  refused; on a provider other than native it changes nothing.
- **`--web-search`** offers the tools, over a remembered Disable, with no
  consent question and nothing remembered. **An explicit off in
  `config.toml` beats it**: `websearch = false` (or an invalid `websearch`
  value, or a `config.toml` that cannot be read) refuses it, exit 1,
  [`web_search_not_offered`](#model-checks) — the command fails rather than run
  without what it asked for. So does a provider other than native.
- **Neither**: the home decides — on with `[websearch]` in `config.toml` or a
  remembered Allow, off otherwise (never asked: nobody would answer).

Both together are a usage error, exit 2. The choice is the session's: its
index row records it ([`webSearch`](configuration.md#session-index)), every
later load applies it — [`craze send`](#craze-send)'s reload, `craze new
--load`, `--continue`, `--resume`, the session list — and `craze send` has no
flag to change it. A recorded `--web-search` that `config.toml` has since
turned off fails `craze send`'s reload, exit 1, kind `config`, until the
config changes; a person resuming the session in the TUI gets it without web
tools and one line saying why.

### Ending with the turn

`--exit-after-turn`, on `craze new --wait` and `craze send --wait`, is for a caller
that wants nothing left behind. **When the command writes a result that says `stopping:
true`, the session's host is gone by the time the command has exited.** That is a
`completed`, `failed`, `cancelled` or `needs_input` result, exits 0, 3 and 4. These are
the only cases with a host still there afterwards:

- **Exit 5**, `running` at `--timeout`: the turn goes on, so nothing is stopped.
- **An exit 1 that couldn't observe the turn's end** (`connection_lost`, `unobserved`, a
  cancel not confirmed after a signal): the turn may run on, so nothing is stopped.
  `host_exited` and `stopped` have no host to stop.
- **The prompt removed before it ran**, `dropped`, exit 3: the session was left running,
  for whoever removed it.
- **A host that can't be killed**: its stop failed and its process can't be told from
  another's, or isn't yours. Stderr says it may still be running.
- **A signal during the wait for the host to go**: the stop has been sent, and the
  command doesn't wait to see it through. Stderr says so.

It is refused **before the prompt is sent**, exit 1, kind `config`, on a host that can't
do this: one from an older craze, whose queue can't be held, and one a craze TUI hosts,
which can't be stopped from here. `craze new --wait` always has a host that can.

**The fence, from when the prompt is taken.** The host admits no other prompt to the
session from that moment, not only once the turn has ended, since one taken now could
never run:

- **A prompt sent meanwhile** is refused, whoever sends it. `craze send` exits 1, kind
  `stopped`, `the prompt was refused: engine: this session ends with its current prompt
  (--exit-after-turn), and takes no other`. On the protocol it is `not_accepting`,
  reason [`exit_fenced`](protocol.md#the-exit-fence). So is an interjection, which
  arriving after the turn could become a turn of the agent's own. Once the host has
  gone, the same `craze send` loads the session again in a new host, as for any session
  that has ended.
- **Prompts queued ahead of this one** were there first and run first, in order. The
  session stops after this prompt's turn, not before.
- **A prompt queued behind this one** can only come from a client that queued it with
  the session idle, before the fence. It is removed as the turn ends, with its
  `removed` event; a `craze send --wait` following it reads `dropped`, exit 3. It never
  starts.
- **This prompt removed** before it ran, by another client or by a failed turn ahead of
  it clearing the queue, lifts the fence. The command reads `dropped`, exit 3, with no
  `stopping`, sends no stop, and says on stderr that the session was left running:
  someone is using it, and a stop would cancel their turn. So does its own signal while
  the prompt waits in the queue.
- **An agent that starts a turn entirely on its own** can't be fenced. The stop ends it.
- **A session loaded again** by a later host has no fence: it belongs to that host.

**The stop, once the result is written.** The command first drops its attachment, so a
stdout nobody reads pins nothing, then writes the result to stdout. It sends
[`session.stop`](protocol.md#sessionstop) with cause `exit_after_turn`, and waits **up to
15 seconds** for the host's process to be gone, by its identity. The result says so:
`stopping: true`, and `session stopping` in the plain footer.

**15 seconds is not the most the command can take once the result is written.** The
stages run one after another: up to 5 s to send the stop, 15 s for the host to go, 2 s
for a host it had to kill, and about 7 s to [end what the host left
running](#what-a-dead-host-leaves-running), so about 29 s of timer allowances, plus up to
about 3.5 s as the command exits for a [sweep](#what-a-dead-host-leaves-running) still
under way. `--timeout` covers none of it. These bound craze's own waits, not the wall
clock: a call blocked on a stalled file system can take longer. A signal ends the 15 s,
the 2 s, the 7 s and the sweep's wait, and never the 5 s.

- **`needs_input` abandons the ask.** Nobody can answer it: the turn is cancelled with
  the session, and the result has no `handle`, there being nothing to follow. A caller
  that wants to answer asks must not pass this flag. That includes a prompt still queued
  behind another turn's open ask (`needs_input`, `blockedBy`): it never runs. A `craze
  wait` following the turn from elsewhere reads cause `exit_after_turn`.
- **The result comes first, and stands.** A caller has it even if the stop hangs, and
  nothing below changes its exit code. A stdout that has gone fails the write, exit 1 as
  for any waiting command, and the session is stopped all the same.
- **A stdout nobody reads** blocks the write, for as long as that lasts, with nothing
  attached, so the host's idle exit still ends it. A signal gives up on the write, says
  so on stderr, goes on to the stop, and exits with the result's code.
- **A stop that is refused, or gets no answer within 5 seconds, or a host still there
  after the 15:** the host is sent `SIGKILL`, its identity read straight before, and what
  it left running is ended as in [what a dead host leaves
  running](#what-a-dead-host-leaves-running). Stderr says what was done.
- **Any other client attached sees the session end**, a TUI included, as for any
  `craze stop`. Attached clients do not hold the stop back.

**After exit 5:** the fence stays and no further prompt is taken. `craze wait <id> --from
<handle>` reports the turn as usual and **never stops the session**: it has no such flag.
Call `craze stop` when you have the result, or leave it to the idle exit, which follows
the wait's detach.

**Signals.** A signal cancels the command's own turn, as without the flag
([Signals](#craze-new-wait)): that is a result, written and followed by the stop. Once
the result is out, a signal never keeps the stop from being sent; it only ends the wait
for the host to go. A second signal during the cancel exits at once with nothing more
sent. A prompt never sent stops nothing that was not already the command's own: `craze
new --wait` stops the session it started, and `craze send --wait` leaves its session as
it was.

**A waiter killed outright** sends nothing. The fence holds, and the idle exit is the
backstop: a session under a fence has at most `host_idle_exit_unattended`, whichever host
it runs on, from when nothing is attached and nothing is running. An open ask does not
hold it up.

### The session file

`--session-file <path>`, on `craze new --wait` and `craze send --wait`, tells a caller
which session it has before the result arrives:

```json
{"session":"0199c0de-1111-7000-8000-397e175bfe79","short":"175bfe79","hostPid":48213,"hostId":"0123456789ab"}
```

It is written atomically, `0600`, its parent directories made if they are missing, in
two steps:

1. **As soon as the host is known, before the prompt is sent.** A host the command
   started, `craze send`'s reload included, when its ready line arrives, before the
   session has finished starting. A session `craze send` found running, or a reload
   that found another host holding it, once attached, there being no ready line.
2. **With `handle`,** the one `craze wait --from` takes, once the host has answered the
   prompt. A failed rewrite is one line on stderr: the first write stays, and the turn
   and its result are unaffected.

A file already at the path is removed as the command starts, once its flags and prompt
have passed, so it is never taken for this run's; it reappears at step 1. A directory
there is left alone, and fails the first write.

**A first write that fails** is exit 1, kind `config`, before the prompt is sent. `craze
new --wait` stops the session it started. `craze send` leaves a session it found, and a
host it started by reloading, which another `craze send` may already have found.

**A session the command started that never took a prompt** is stopped, and leaves no
[index row](configuration.md#session-index) to name: its file is removed with it (a
signal or `--timeout` before the prompt, a refused prompt). Otherwise the file stays,
and names a real session whichever way the command ended.

### A waiter run detached

A program that drives craze from somewhere else — a service running each command through
a remote exec with no terminal, say — runs each round's waiter detached and reads its
result from files later. What it needs to know:

- **The waiter owns its turn**: a `SIGHUP`, `SIGTERM` or `SIGINT` to it cancels the turn
  ([Signals](#craze-new-wait)). So run it in a session of its own, so that the exec or
  shell that started it ending sends it nothing: `setsid`, stdin `/dev/null`, stdout to a
  file, and its exit code to a file once it exits. No terminal is needed anywhere.
  `$R` is a new directory for each round, with the prompt written to `$R/prompt.md`
  first: an `exit` left there by an earlier round would read as this one's end.

  ```sh
  setsid -f sh -c 'echo $$ >"$2/pid"
    craze new --wait --json --provider "$1" --session-file "$2/session.json" \
      --prompt-file "$2/prompt.md" --remove-prompt-file >"$2/result.json" 2>"$2/stderr"
    echo $? >"$2/exit.tmp" && mv "$2/exit.tmp" "$2/exit"' _ native "$R" </dev/null >/dev/null 2>&1
  ```

  `setsid(1)` is Linux's (util-linux); macOS has none. There, start the round in a new
  session from the driving program instead, with `setsid(2)`: Python's
  `subprocess.Popen(…, start_new_session=True)`, Go's `SysProcAttr{Setsid: true}`.
- **The exit file is the round's end.** The redirect creates `result.json`, empty, as the
  round starts, so read it only once `exit` is there. Written as above, `exit` appears
  whole; a plain `echo $? >"$2/exit"` creates it empty before writing it, so then read it
  only once it holds a line ending in a newline. When craze exits by itself (0 to 5),
  `result.json` is by then one JSON object on one line: a result, or for exit 1 and 2 a
  failure `{"error":{…}}`. `stderr` holds the failure's line, and otherwise nothing but a
  warning (a prompt file that could not be deleted, a session file that could not be
  rewritten). An exit code over 128 (137 for `SIGKILL`) is the shell's report that the
  waiter itself was killed: `result.json` may be empty, and the round is read as a lost
  waiter's (below). Any other code is the shell's own (127: it could not find `craze`),
  with `result.json` empty and the shell's line in `stderr`.
- **Whether the waiter is alive:** `pid` above is the round's shell, which waits for the
  waiter and writes `exit` after it. While that process lives (`kill -0 <pid>`) and there
  is no exit file, the round is running; with it gone and no exit file, the waiter was
  lost (below). A program that calls `setsid(2)` itself records the pid of the child it
  started. Pids are reused, so a pid alive long after its round should have ended may be
  another process: pair the check with the exit file, and with the session's own state
  (plain `craze wait`, below). `hostPid` in [the session file](#the-session-file) is the
  session's host, not the waiter: it outlives the waiter, and runs on between rounds.
- **[The session file](#the-session-file)** names the session before the result: read
  `session` from it to cancel or stop the round.
- **The next round** is `craze send <id> --wait --json …`, run the same way. A host that
  has [idled out](configuration.md#host-idle-exit) between rounds
  (`host_idle_exit_unattended`, ten minutes by default) is loaded again, unattended, with
  the settings it started with. A prompt can be up to 512 KiB ([The prompt](#the-prompt));
  send one only when no round is running, or one over 32 KiB is refused.
- **`craze cancel <id>`** ends a round: the waiter then writes `cancelled`, exit 3.
  **`craze stop <id>`** ends the session. Both take `--json`.
- **Don't pass `--timeout`** if "no exit file yet" is to mean "still running": at its end
  the waiter exits 5 and leaves the turn running with nobody following it. Bound a round
  with `craze cancel` instead.
- **A waiter lost** (killed: an exit code over 128, or no exit file and `pid` gone): while
  the session's host runs,
  plain `craze wait <id> --timeout 10s --json` reads where the turn stands without owning
  it. It never cancels the turn, on a signal or at its timeout: `running`, exit 5, while
  the turn runs, or the last turn's (partial) result. When the host has gone (the machine
  restarted, or the host [idled out](configuration.md#host-idle-exit) after the round), it
  is exit 1, kind `stopped`: `craze wait: the session has ended (craze send <short>
  <prompt> reloads it)`. The lost round's result can't be read then; `craze send` starts a
  new round in the same session, with its context.
- **Read `status` and `error.kind`,** not only the exit code: 3 covers `failed`,
  `cancelled` and `dropped`, and 1 every kind of craze's own failure.
- **A machine people also log in to:** a host whose socket is under `/run/user/<uid>` (the
  default on Linux when `XDG_RUNTIME_DIR` is that directory, or is unset and the directory
  is there) stops, saving the session,
  when logind removes that directory at the user's last logout — cutting a running turn
  short. Set `CRAZE_RUNTIME_DIR` (a short absolute path, a directory only you can write,
  `0700`; [the socket base](protocol.md#the-socket-base)) in the environment of every
  command, so hosts outlive logins. That does not help where `logind.conf` sets
  `KillUserProcesses=yes`: logind then kills a login session's processes at logout, and a
  host started from that session is still in it (`setsid` does not move a process out of
  its session's cgroup). The [registry](protocol.md#the-registry) is under
  `$HOME` and names each socket, so every command finds the hosts whatever its own
  runtime directory.
- **A key for a native provider** is set up with `craze auth login <provider>`, which with
  stdin not a terminal reads the key from stdin's first line (a trailing newline
  optional; [craze auth login](#craze-auth-login)). Signing in to `anthropic` also
  fetches its model list, which can take up to 30 seconds more.
- **Spend:** a native session's result carries `usage`. `usage.turn` is the round's own,
  and `usage.session` is the whole session's, counted across reloads, so the last round's
  `usage.session` is the total. It is a floor when a round was cut short with a step in
  flight (`usageComplete: false`), when a step was [sent again](configuration.md#native-provider-retries)
  (`retries`: a discarded attempt may have been billed), or when some usage had no price
  (`unpriced: true`, [Usage](protocol.md#usage)). A failure (exit 1) carries `usage` only
  [when the session ended under a turn](#no-ending-seen), so keep the last `usage.session`
  you read. A claude session's result carries `usage` too: tokens as Claude counts
  them, never priced (`costPicoUsd` 0, `unpriced: true`), its `usage.session` the
  turns this host ran, with the plan's limit beside them ([Usage](protocol.md#a-claude-sessions-usage)).
  grok and antigravity sessions report no usage.

## craze send

```bash
./bin/craze send 8327352e "now add a test for it"
./bin/craze send 8327352e --wait --timeout 9m --max-message 20000 --prompt-file /tmp/next.md --remove-prompt-file
./bin/craze send 8327352e --json "and the docs"
```

Sends a prompt to a session — any id [`craze ps`](#craze-ps) prints, or the
index's for one that has ended — queued behind any turn it is running, as a
prompt typed in its TUI is. Without `--wait` it prints where the prompt went
and the command that follows it, and exits 0:

```text
queued q-2 (position 1)
next: craze wait 8327352e --from 0199c0de-1111-7000-8000-397e175bfe79.41.row-q-2
```

`started turn-3` when the session was idle. `position` counts from the next
prompt to run; it is taken from the stream, or else from the session's queue
as it stands, and is left out — `queued q-2` alone — when the prompt has
already left the queue by then. A turn whose start the stream did not show
before the command gave up looking prints `next: craze wait <short>`, with no
handle. With `--json`, one object: `status` (`started` or `queued`),
`session`, `short`, `provider`, `turn` or `row` and `position` (absent when
unknown), `handle`, `attach`.

A prompt over 32 KiB is refused rather than queued when the session is busy
(exit 1, kind `prompt`, [The prompt](#the-prompt)); an idle session takes up to
512 KiB.

With `--wait` it follows **this** prompt to its turn's end — not a turn ahead
of it in the queue — and prints its result as `craze wait` does, with the same
statuses, exit codes and signals as [`craze new --wait`](#craze-new-wait): a
signal removes the prompt while it waits in the queue (`dropped`) or cancels
its turn (`cancelled`), and one before the prompt was sent is `cancelled`
too — the session left as it was. A program driving rounds from elsewhere runs it
detached ([a waiter run detached](#a-waiter-run-detached)).

**A session that has ended is loaded again.** When no running session has
the id, it is looked up in the [session index](configuration.md#session-index)
— the newest row of each session, by the same short, prefix and whole-id
rules (a row written before craze ids existed is not addressable; a session of
a provider craze cannot load again has no row: `no session <id>` — but one of
the retired cursor provider named by its whole craze id is exit 1, `craze
send: that session's provider "cursor" is not one this craze can resume;
Cursor's models now run on grok: --provider grok --model composer-2.5`;
several match: exit 1, naming them) — and a host is started to load it, as `craze new
--wait` starts one. A session `craze new --wait` started is loaded unattended
again, with the mode, permission mode, model and effort it started with (its
row's `unattended`); a session of your own is loaded as the ordinary
interactive session `--resume` would give you, so `craze send` is also a way
to message a saved session. The same happens when a running session's host is
closing it — stopped, or idling out: craze waits, up to 10 seconds, for that
host to go (or to keep the session) and loads it in its own; a host that is
gone by the time craze dials it is looked past the same way. Two `craze
send`s loading one session at once end up in one host, each prompt its own
turn. A session whose directory is gone, or that its agent refuses to load,
is exit 1 with the host's own words. The host a reload starts is never
stopped by `craze send`, whatever becomes of its prompt — another `craze send`
may have found it and prompted it meanwhile — not even when `craze send` gives
up while that host is still starting (a signal, `--timeout`): it stays up like
any session's host, until its [idle exit](configuration.md#host-idle-exit)
(an interactive one's `host_idle_exit`, an unattended one's
`host_idle_exit_unattended`) or `craze stop`.

A reloaded session keeps the [web search choice](#web-search-flags) it was
created with (its row's `webSearch`): `craze send` has no flag to change it. A
recorded `--web-search` that `config.toml` has since turned off fails the
reload of a session `craze new --wait` started, exit 1, kind `config`, the
host's words (`this session was created with --web-search, which cannot be
honoured: …`), until the config changes.

| Flag | Description |
|------|-------------|
| `--wait` | Wait for the prompt's turn to end and print its result |
| `--prompt-file <path>` | Read the prompt from this file, `-` for stdin ([The prompt](#the-prompt)) |
| `--remove-prompt-file` | Delete `--prompt-file`'s file once it has been read |
| `--timeout <duration>` | Give up after this long, counted from the command's start (a reload included). With `--wait`, `running` at its end, exit 5, with a handle |
| `--max-message <n>` | With `--wait`, as `craze wait`'s (a usage error without it) |
| `--exit-after-turn` | With `--wait` (a usage error without it): end the session with its turn, the host gone by the command's exit, with [these exceptions](#ending-with-the-turn). Exit 1, kind `config`, the prompt not sent, on a host that can't. On a session you are using too: every client attached sees it end |
| `--session-file <path>` | With `--wait` (a usage error without it): write the session's identity to this file before the prompt is sent, and the handle once it is taken ([The session file](#the-session-file)) |
| `--json` | One JSON object: the result with `--wait`, where the prompt went without it; a failure as `{"error":{"message":…,"kind":…,"retryable":…}}` ([failures](#failures-and-kinds)) |

### The prompt

`craze new --wait` and `craze send` take their prompt from exactly one
source:

- `--prompt-file <path>` — a file, or stdin for `-`;
- the words after the command's arguments, joined by spaces;
- stdin, when neither is given and stdin is not a terminal (`/dev/null`
  counts as one).

Words and `--prompt-file` together are a usage error (exit 2), and so are no
prompt at all, a prompt that is empty once the whitespace around it is gone,
and one over **512 KiB** (`the prompt is over 512 KiB; put the bulk of it in a
file the task names`, kind `prompt`), each refused before anything is started
or sent. The bound is the same for both commands and every source.

**A prompt that has to wait has a smaller bound.** A prompt over 32 KiB is
taken whenever the session starts it at once: `craze new --wait`'s always is,
and `craze send`'s is when the session is idle. One that would have to wait in
the session's queue behind a running turn meets the queue's own 32 KiB bound
(each queued row is at most 32 KiB) and the session refuses it: exit 1, kind
`prompt`, with `--wait` or without, and nothing is queued or run:

```text
craze send: the prompt was refused: it is over 32 KiB, the most a prompt can wait in the session's queue, and the session was busy; send it once the turn has ended
```

Send it again once the turn has ended (`craze wait <id>` waits for that), or
put the bulk of it in a file and send a short prompt that names the file. A
smaller prompt is also cheaper: a native turn sends it again with every
request it makes.

Words on a command line have the operating system's own bound as well (on
Linux 128 KiB for one argument, the whole command line included in a larger
one), so give a big prompt with `--prompt-file`, or on stdin. `--remove-prompt-file` deletes the file once it
has been read, whatever the prompt turns out to be (empty, too long), and
never a file it could not read; a file it cannot delete is said on stderr, and
the command goes on. The prompt is read under the command's `--timeout` and
its signals: a source that does not end — a pipe held open, a FIFO nobody
writes — ends the command, exit 1, `timed out reading the prompt from stdin`
or `interrupted while reading the prompt from <path>`, before anything is
started. Plain `craze new` keeps its own rule: its words, or no prompt — it
never reads stdin.

## craze wait

```bash
./bin/craze wait 8327352e
./bin/craze wait 8327352e --timeout 9m --max-message 20000
./bin/craze wait 8327352e --from 0199c0de-1111-7000-8000-00000000a001.41.turn-3 --json
```

Follows one turn of a running session and prints its result. The id is any
form [`craze ps`](#craze-ps) prints, resolved as
[short session ids](#short-session-ids) are; the session's whole id is what
goes on the wire.

- **`craze wait <id>`** follows the turn the session is working on — one
  craze started, or one the agent runs on its own — from where it is when the
  command attaches, and with nothing running reports the last turn at once. A
  session that has had no turn is `idle`. Its result is **partial**: what
  happened before the attach was not seen, so its tool calls, files and time
  count from what the session still holds, and an idle session's last turn
  has no stop reason and no `usage` — the session's last usage report need
  not be that turn's (a turn withdrawn before it opened reports none). It
  never touches the session: a signal (`Ctrl+C`, `SIGTERM`, `SIGHUP`) exits
  1, and the turn goes on. It is what a driver uses to read a round whose
  [detached waiter](#a-waiter-run-detached) was lost.
- **`--from <handle>`** follows exactly the turn or queued prompt a handle
  names, from the handle's place in the session's stream, so a turn that has
  ended since is still reported: whole when the handle's place is before the
  turn began — a queued prompt's, or a turn's that its own command started —
  and partial when the handle was taken mid-turn (plain `craze wait`'s). A
  `running` or `needs_input` result prints one (`next:`, or `.handle` with
  `--json`). A handle is `<incarnation>.<seq>.<target>` — the session's host
  incarnation, a place in its stream, and `turn-<n>`, `turn-<n>.row-<id>`
  (a turn that came from a queued prompt), `row-<id>` (a queued prompt) or
  `foreign-<id>` (a turn the agent ran on its own, its id base64url-encoded)
  — letters, digits, `.`, `_` and `-` only, so it needs no quoting. A prompt
  that was queued keeps its `row-<id>` handle once its turn runs: followed
  from it, the wait follows the prompt into its turn — and on into its next
  run, should the agent's own turn refuse it and put it back. A turn met
  mid-way — plain `craze wait`'s, or one picked up again from where the
  session stands after a reconnect the host could not replay — is named by
  its `turn-<n>`, since a handle names only what its place in the stream can
  follow; when that turn came from a queued prompt, the prompt is named
  beside it (`turn-<n>.row-<id>`), and a wait from the handle still follows
  the prompt into its next run should the turn be refused. **A handle
  is ownership**: a signal while `--from` waits cancels its own work and
  nothing else — a queued prompt is removed (`dropped`), its running turn
  cancelled by its id (`cancelled`, or whatever it ended as first) — within 2
  seconds, or exit 1, `cancel sent, not confirmed`; a second signal exits at
  once, without waiting even for its detach from the session. A turn the
  agent runs on its own is never cancelled this way, nor is anything in a
  host that is not the one the turn ran in: a cancel that would land in a
  restarted host is not sent (exit 1, `the session's host changed …`).
- **While the command waits for the session to start** (an attach to a
  session still coming up), a signal ends it at once — exit 1,
  `interrupted before session <short> answered`, the session untouched — as
  `--timeout`'s end does (`timed out before session <short> answered`).
- **As the command exits** it detaches from the session, waiting at most a few
  seconds for the host's answer (after a signal, what is left of its 2
  seconds); a signal then ends the detach at once.

```text
The flaky test raced the cache's eviction; I made eviction wait for readers.
---
completed · 27s · 5 tool calls · $0.04 · context 16.6k/272k
files: stats/core.py
session 175bfe79 · craze attach --session 175bfe79
```

The message is the turn's **last assistant message** — the reply after its
last tool call, thought or plan — and `(no final message)` when the turn wrote
none: never an earlier turn's. A plan the turn presented follows it, under
`plan:`. The footer's first line is the status, the turn's time and its tool
calls, then — for a native session — what the turn cost (`unpriced` when none
of it had a price; `+` when some did not) and how full the context is. Then,
each when there is one: `usage:` (a step's spend [left out](#a-turn-cut-short)),
`error:` (a failed turn, a stopped one, or one interrupted before its prompt was
sent), [`files:`](#what-files-lists) (with `outside the workspace:` and `plan file:`
when there are any), `web:` — the turn's [web calls](#web-search-counts), as
`web: 1 search, 2 fetches`, with ` (1 failed)` after it when any failed, and only
when the turn made one; its URLs are not printed — one
`auto-answered:` line per question or plan craze's approval policy answered,
`ask:` and `blocked by:` (`needs_input`), the session, and `next:` — the exact
command to run next for a `running` or `needs_input` result; `session stopping`
in its place for one `--exit-after-turn` ends, saying the ask is abandoned when one is
open.

| Status | Exit | |
|--------|------|---|
| `completed` | 0 | The turn ended `end_turn`, with no error; or at a plan it presented (`planEnded`) |
| `idle` | 0 | The session has had no turn |
| `failed` | 3 | The turn ended with an error, or with a stop other than `end_turn` |
| `cancelled` | 3 | The turn was cancelled, or [the session's close cut it short](#a-turn-cut-short) |
| `dropped` | 3 | The queued prompt was removed before it ran |
| `needs_input` | 4 | An ask is open that nothing here answers — a permission under `--no-force`, a question or a plan on an interactive host — the turn's own, or, for a queued prompt, the one holding up the turn ahead of it (`blocked by:`). Answer it in `craze attach`, or `craze cancel` or `craze stop` the session; the session is left as it is |
| `running` | 5 | `--timeout` passed; the turn goes on, and `craze wait <id> --from <handle>` follows it. Nothing looked at once `--timeout` has passed — an ask the turn opened among them — changes this answer |

| Flag | Description |
|------|-------------|
| `--from <handle>` | Follow exactly the turn or queued prompt the handle names, from its place in the stream; a signal then cancels it |
| `--timeout <duration>` | Stop waiting after this long, counted from the command's start (`9m`, `30s`): `running`, exit 5, with a handle. Default: no limit |
| `--max-message <n>` | Print at most `n` characters of the message and the plan together, never more: the message first, then the plan with what is left — cut back to the end of its last whole line when one ends within that, and left out when nothing is left. When anything is cut or left out, the plain output ends its message and plan with `[… cut: full result in <path>]`, and the whole result — the message, plan and footer, or the JSON — is written to `~/.cache/craze/results/<short>-<inc>-<turn>.md` (`0600`), where `<inc>` is the last 8 characters of the incarnation the turn ran in. A reloaded session numbers its turns from `turn-1` again, so this keeps each turn's file its own. If that file cannot be written, the output is cut all the same: the marker reads `[… cut: the full result could not be saved: <reason>]`, stderr says so, and `--json` names no `messageFile`. Default: no limit |
| `--json` | Print the result as one JSON object on one line |

With `--json`, one object. These keys are always there: `status`, `session`
(the whole id), `short`, `provider` and `attach`; `model` too, once the session's
model was resolved; and with a turn or a queued prompt, `turn` and/or `row`.

| Key | |
|-----|---|
| `message`, `toolCalls`, `durationMs`, `files` | On `completed`, `failed`, `cancelled` and `dropped`, always: `""`, `0` and `[]` when there is none. `files` is the paths successful edit-tool calls reported changing inside the workspace ([below](#what-files-lists)) |
| `retries` | How many times the turn's steps were [sent again](configuration.md#native-provider-retries) after a provider failure; absent for none. `message`, `toolCalls` and `files` hold the final attempts' alone. A discarded attempt may have cost something `usage` does not hold |
| `outsideFiles` | Absolute paths successful edit-tool calls reported changing outside the workspace, when there were any |
| `planFile` | The session's plan file, absolute, when the turn's edits wrote it; never in `files` or `outsideFiles` |
| `filesTruncated` | `true` when one call named more than 64 paths, so the lists hold its first 64 |
| `stopReason` | How the turn ended, on every terminal status ([below](#each-status)) |
| `error` | Why it did not complete: the [object](#failures-and-kinds) `{message, kind, retryable, detail?}` |
| `planEnded` | `true` when the turn ended at a plan it presented ([below](#each-status)) |
| `plan` | The text of a plan the turn presented, accepted automatically or not |
| `usage` | The last usage report before the turn's end (native and claude sessions), as the [stream's usage section](protocol.md#usage) carries it: `{contextTokens, contextWindow, turn, session}`, where `contextWindow` is the context the model works within — its [context default](configuration.md#native-context-default) when it has one, else its window. A partial result settled from where the session stands carries only what was seen of the turn itself — none for an idle session's last turn |
| `usageComplete` | `false` when a step was in flight as the turn was cut short, so its spend is not in `usage` ([below](#a-turn-cut-short)); never `true`, and otherwise absent |
| `autoAnswered` | `[{kind, summary, choice}]`: each question or plan craze's approval policy answered |
| `ask`, `blockedBy` | `needs_input`: the open ask, `{id, kind, summary}`, and for a queued prompt the turn holding it up |
| `handle` | `running`, `needs_input` (but for one that [`--exit-after-turn`](#ending-with-the-turn) ends), and a failure with one |
| `stopping` | `true` when [`--exit-after-turn`](#ending-with-the-turn) goes on to stop the session after this result; absent otherwise |
| `partial` | `true` when some of the turn's events were not seen |
| `messageCut` | `true` when the message was longer than 1 MiB: its end is kept |
| `messageFile` | `--max-message`'s file, holding the whole result, when it cut or left out the message or the plan; `message` and `plan` are then what was kept |
| `warnings` | [Model notices](#model-notices): `[{kind, model, replacedBy, message}]`, at most 8; absent when there are none |
| `webSearch` | A native session's [web search](#web-search-counts): `{"offered": <bool>, "searches": n, "fetches": n, "failed": n, "urls": [...], "urlsTruncated": true}` — `offered` always, the turn's counts when it made web calls. Absent for a non-native session, a host older than this craze, and every exit-1 envelope |

A key that does not apply is absent, never `null` or `false` — but for
`webSearch`'s `offered`, which is always written, `true` or `false`, whenever
`webSearch` is there (`usageComplete` is written only as `false`):

```json
{"status":"completed","session":"0199c0de-1111-7000-8000-397e175bfe79","short":"175bfe79","provider":"native","model":"chatgpt/gpt-6.1-sol","turn":"turn-2","message":"The flaky test raced …","stopReason":"end_turn","toolCalls":5,"durationMs":27100,"files":["stats/core.py"],"usage":{"contextTokens":16590,"contextWindow":272000,"turn":{…},"session":{…}},"webSearch":{"offered":false},"attach":"craze attach --session 175bfe79"}
```

### Web search counts

A native session's result carries `webSearch` — on every status, from every
command that waits (`craze wait`, `craze new --wait`, `craze send --wait`) — once
the waiter has read a host of this craze. `offered` says the session's tool list
held `websearch` and `webfetch` when it opened (web search on, or undecided with a
person to ask); a consent card answered *Disable* since leaves it `true`. The
rest is the target turn's tally, each member absent when zero or empty:

| Member | |
|--------|---|
| `searches`, `fetches` | The web calls the session's web service handled, whatever their outcome — a call cancelled in flight and one that waited on the consent card included. A call refused before it reached the service (a bad or non-public URL) is an ordinary failed tool call and not counted; a retried step adds nothing |
| `failed` | Those of them that returned an error: a provider error, a rate limit, a declined, disabled or cancelled consent, a cancellation in flight |
| `urls` | The URLs of successful results: a search's result URLs in result order, and a fetch's requested URL when the page had text (never one parsed from the page). The provider key is scrubbed, and each publication of the count redacts from the URL as returned every key the session has held at any count or publication so far — a sub-agent's included, which stays covered after it ends (a key learned while a count is being published is covered from the next one); each is then cut to at most 500 bytes at a character's boundary, listed once, first seen first, at most 100 |
| `urlsTruncated` | `true` when a URL was cut or left out, or two were folded into one that a later key could tell apart |

**What the numbers mean.** They are activity accounting for the turn's window —
the calls whose report reached the session while the turn ran, its sub-agents'
included — and **not a statement of which sources an answer used**. Zero counts
prove nothing about sources: a background sub-agent can search during one turn
and deliver its result in a later one, which then reports none; a count does not
mean the result reached the model (the call may be a child's whose result comes
later, or never); and a background child's search counts in the turn it
completed in, whichever turn started the child. Calls that finish while no turn
runs are counted in the session's next turn — the wake that delivers a background
result, or the next prompt.

Where the counts are complete, and where they are not:

| Result | `webSearch` |
|--------|-------------|
| `completed`, `failed`, `cancelled` (a close's `stopped` included) of a turn or a wake | `offered` and the turn's counts, complete up to the turn's cutoff: its end, or, for a turn a session's close cut short, the close (one exception, a window one event wide: *the one-event window*, below) |
| `cancelled`, `stopped`, `partial`, no ending seen (the host's stop record names the turn, or no record and the host marked stopping) | `offered` and whatever was seen: no completeness promise |
| `running` (`--timeout`) or `needs_input` of a turn | `offered` and the counts so far (a call waiting on the consent card is not counted yet) |
| `running`, `needs_input` (`blockedBy`) or `dropped` of a queued prompt | `offered` alone: never the counts of the turn ahead of it |
| `idle` with no last turn | `offered` alone |
| `idle` with a last turn | that turn's, as above |

A wait that attaches late is complete for a turn still running, or for the last
one while no other has started; one whose turn's ending was missed and another
turn has started is [`unobserved`](#failures-and-kinds) (exit 1) and carries no
`webSearch`. A partial result settled from where the session stands may be
short, never another turn's. A close is the cutoff: a call that finishes after it
is in no result. The counts belong to the session's incarnation, as turn ids do:
a reloaded session starts again from zero, and nothing is kept across a reload.

**The one-event window.** A `running` result's handle can fall after the last
event that carries the turn's counts: the session restates them just before the
turn's ending (or the close's), but a snapshot is cut at a committed event, so a
wait whose snapshot was cut exactly at that restating event and which timed out
before the very next event gets a handle past it. A `craze wait --from` that
handle, if the turn's ending is the first thing it reads (before it has caught
up with the session and looked at it), returns the ending without the counts:
`webSearch` is `offered` alone. The window is that one event wide, and the same
for a prompt's turn, a wake and a close; a `--from` that catches up first, or
any other timing, has the whole count.

A wake that runs while a turn waits to be claimed (`craze prompt`'s turn held
behind the agent's own, or any turn started while a wake held the session) is
its own turn: its calls are never in that turn's result, whether the turn
completes after it or the wait times out or the session closes while it runs.
One exception: a `craze wait --from` whose handle lies inside such a wake, which
times out or sees the session close before it has caught up with the session and
before the wake's ending arrives, cannot tell the wake is running and can report
the wake's counts as the turn's.

### Model notices

A native session's result on a [deprecated](configuration.md#deprecated-models)
model says so — from `craze wait`, `craze new --wait` and `craze send --wait`, on a
result and on an exit-1 failure alike: one line on stderr, and with `--json` a
top-level `warnings` array on the object (absent when it is empty, at most 8
entries; stdout stays one object on one line):

```text
craze new: fireworks/kimi-k3 is deprecated; use fireworks/kimi-k3p1-pro
```

```json
"warnings":[{"kind":"model_deprecated","model":"fireworks/kimi-k3","replacedBy":"fireworks/kimi-k3p1-pro","message":"fireworks/kimi-k3 is deprecated; use fireworks/kimi-k3p1-pro"}]
```

`model_deprecated` is the one `kind`; `model` is the session's model, `replacedBy`
its replacement and `message` the stderr line's words. The command judges it from
the native model table it loads itself; a table it cannot load says nothing, and
never changes a status or an exit code. An ACP session's model is never judged
against it. The model still runs: craze never moves a session to its replacement,
which has another price. The TUI shows the same sentence once, as a note, when a
session opens on such a model.

### What `files` lists

`files` is the paths successful edit-tool calls reported changing inside the
workspace. It is what the agent's tools said, not a look at the disk:

- **Only a call that reported success counts:** one whose status ended `completed`.
  A call that failed, was refused or was cancelled lists nothing, and neither does
  one that started and never finished. So an edit plan mode refused, a
  `search_replace` whose old text did not match, and a permission denied are not
  listed. A later call that succeeds on the same path lists it.
- **Only edit tools count.** Which calls those are depends on the provider:

    | Provider | A call is an edit when |
    |----------|------------------------|
    | `native` | its kind is `edit` (`write`, `edit`) |
    | `grok` | its tool is `search_replace` or `write`, whatever kind it reports; any other tool does not count |
    | `antigravity` | its tool is `edit_file` or `write_file`, whatever kind it reports; any other tool does not count. A write into the session's own `agy` brain directory is not a workspace edit: the one `agy` asks feedback on is the plan file, any other (`task_list.md`, a walkthrough) is dropped |
    | `codex` | its completed `fileChange` (`apply_patch`) item succeeded: every changed path counts, and moves (`move_path`) list both old and new paths |

- **Shell writes are never in `files`.** Plan mode refuses edit tools but lets the
  shell through, so a plan-mode turn can change the workspace with `files` empty.
  On `antigravity` plan mode is `agy`'s own and craze refuses nothing: a plan-mode
  turn's edits, if `agy` makes any, are in `files` like any other turn's.
  **A caller that must know every change should diff the workspace itself.**
- **A sub-agent's edits are not in its parent's `files`.** The list is the turn's own
  calls.
- **Paths are spelled from the workspace** (`stats/core.py`). A path is resolved before
  it is judged, a component at a time as the OS walks it: every symlink on the way
  followed, a `..` taken from where that left it (with `out` a link to `/elsewhere/sub`,
  `out/../x` is `/elsewhere/x`), and the final element as it is, so a deleted file
  resolves and an edit of a symlink names the link. A relative path is taken from the
  workspace. Inside means below the resolved `-C` at a path boundary (`/a/bc` is not
  inside `/a/b`), and a `-C` that is itself a symlink, as macOS's `/tmp` is, works. A
  link re-pointed after the call can land elsewhere; craze accepts that race, as plan
  mode's check of a path does.
- **A `file:` URI is read as its path.** Any other location with a scheme
  (`https://…`, `untitled:…`) names no file here and is left out, unless a file in the
  workspace is spelled that way.
- **A path is reported as it is,** not as a row shows it: JSON escapes what it must, so
  `a\u200bb.go` and a name with a control character come back exact. Bytes that are not
  UTF-8 are the exception. A path is judged on its bytes, so an edit inside is in
  `files`, but JSON cannot carry them, and each reads as U+FFFD: use it to know that a
  file changed, not to open it. Plain output's footer shows a sanitized line.
- **`outsideFiles` is the same list for paths outside the workspace,** absolute.
- **`planFile` is the session's plan file,** when the turn wrote it. It is told by
  where the file is, never by its name: native's is the one under
  `<craze home>/native/sessions`, and grok's is
  `<GROK_HOME or ~/.grok>/sessions/<encoded cwd>/<session>/plan.md` (a relative
  `GROK_HOME` is from the agent's working directory, the workspace), for the session id
  the agent gave this session (`providerSessionId` in the [session info
  document](protocol.md#the-session-info-document), not craze's). A `plan.md` anywhere
  else is a file like any other. antigravity's is the markdown file `agy` writes into
  its own brain directory for the session, `$HOME/.gemini/antigravity-cli/brain/<session id>/`,
  and asks feedback on (`RequestFeedback` in its tool call); `task_list.md` and the
  other artifacts `agy` writes there are not reported, and a write into another
  session's brain directory is an `outsideFiles` entry.
- **One call lists at most 64 paths.** `filesTruncated: true` says one named more.

### Each status

What each status carries:

| Status | Exit | `stopReason` | `error` | `usage` | `usageComplete` | `planEnded` | `stopping` |
|--------|------|--------------|---------|---------|-----------------|-------------|------------|
| `completed` | 0 | `end_turn`; `cancelled` for a plan returned to the caller | absent | the last report, when there was one | absent | `true` at a presented plan, else absent | `true` under `--exit-after-turn` |
| `idle` | 0 | absent | absent | absent | absent | absent | absent |
| `failed` | 3 | the engine's (`max_tokens`, `refusal`, `max_turn_requests`) when it sent one, else `error` | always | the last report, when there was one | absent | absent | `true` under `--exit-after-turn` |
| `cancelled` | 3 | `cancelled`; `stopped` when the session's close ended the turn | present when the prompt never reached the session (`interrupted`), or the session's close ended it (`stopped`); otherwise absent | the last report, when there was one | `false` when a step was in flight, else absent | absent | `true` under `--exit-after-turn` |
| `dropped` | 3 | `cancelled` | absent | absent | absent | absent | absent |
| `needs_input` | 4 | absent | absent | the last report, when there was one | absent | absent | `true` under `--exit-after-turn` |
| `running` | 5 | absent | absent | the last report, when there was one | absent | absent | absent |

**`stopReason`** is the engine's word when it sent one. A turn the agent ran on
its own (its bracket carries no reason) and a turn read from an older host report
`end_turn`.

**`planEnded`** is computed from how the turn actually ended. grok is
told a plan is cancelled, which ends the turn there: `completed`, `stopReason:
cancelled`. A native session's approved plan ends its turn with `end_turn`, the
reason it has always had, so `craze prompt`'s exit is unchanged. An agent that goes
on to carry an accepted plan out did not end at it, and has no `planEnded`. A
waiter that met the turn afterwards reads the turn's events back from its host to
tell, and gets the `plan` with it. It cannot once the host no longer holds those
events, once it has begun to stop, past `--timeout`'s end, or when the session has ended 256 more asks since
(the plan's ask has aged out of the ended list its snapshot looks in): `planEnded`
is then left out of a turn that did end at an approved plan.

**A turn read afterwards.** A plain `craze wait` that meets a turn already over,
or a wait that lost part of its stream, settles it from how the session says it
ended. Its status comes from that outcome, which calls a stop other than
`end_turn` done: `completed` there, `failed` when followed live; its `stopReason`
says which it was.

**A returned plan read as the host stops.** A waiter that met such a turn late, and whose
look back at its events is refused because the session is stopping, reads what its
snapshot says instead: a plan's ask the policy answered during this turn means `completed`,
`planEnded: true`, without the plan's text, which was in the event. A wait with no snapshot
of that moment (`--from` a handle placed past the plan) has nothing to go on, and reads
`cancelled`.

### A turn cut short

A stop that finds the turn running is the turn's result, not a failure of the wait:
`cancelled`, exit 3, `stopReason: stopped`, its `error` of kind `stopped` with
`detail.cause` saying [what began the stop](#what-began-a-stop). The result carries
what the turn had done: `message`, `toolCalls`, `files`, and `usage` as the last step
to finish reported it.

```json
{"status":"cancelled","session":"0199c0de-1111-7000-8000-397e175bfe79","short":"175bfe79","provider":"native","turn":"turn-2","message":"Reading the tests next.","stopReason":"stopped","error":{"message":"the session ended (craze send 175bfe79 <prompt> reloads it)","kind":"stopped","retryable":false,"detail":{"cause":"stop"}},"toolCalls":2,"durationMs":8120,"files":[],"usage":{"contextTokens":16590,"contextWindow":272000,"turn":{…},"session":{…}},"usageComplete":false,"attach":"craze attach --session 175bfe79"}
```

**`usageComplete` appears only as `false`, and only when a turn was cut short with a
step in flight, on a `cancelled` result or on the `host_exited` or `stopped` failure
of a turn whose ending was not seen: that step's spend is not in `usage`, because a
step reports only when it finishes.** Its absence from those means every step that
began has reported (a prompt withdrawn before it was sent began none). On any other
status it never appears: a `completed` turn's steps all finished, and a `failed`
turn's `usage` is simply what finished before the failure.

- A step counts as in flight from the turn's start, and after any report but that of
  a step that called no tool: one that did is followed by another, which nothing on
  the stream shows beginning. So `false` may be said of a turn stopped just before
  that next step began.
- A turn the waiter did not see whole (met running, restored from a snapshot or a
  handle's cursor mid-way, read afterwards) says `false` whatever came next: it cannot
  know what the part it missed began. A prompt withdrawn before it was sent says
  nothing, live or read afterwards; an older host's `lastTurn` does not say it was
  withdrawn, and reads `false`.
- A native stop in the first step, while the model's answer is still streaming, has
  no `usage` and `usageComplete: false`. A stop once that answer has finished
  streaming (while the step's tools run, say) has the step's `usage`, as does a stop
  after a finished step, and `usageComplete: false` with the next step under way.
- A `craze cancel` mid-step reads the same, with `stopReason: cancelled`.
- grok and antigravity report no usage and show no steps, so a turn of theirs that is cut
  short has no `usage` and says `usageComplete: false`; one that completes says
  neither.
- A sub-agent's steps are not steps of the turn. What it spent reaches `usage` with
  the report of the parent's step that called it, so a parent held in that call is in
  flight, and a sub-agent's spend so far is not counted.

A turn read afterwards says the same, the cause included where the host still answers:
what differs is that a waiter that met none of the turn has no `usage` to carry.

A stop racing the turn's own end: whichever ending the engine published first is the
one reported. A turn that had already ended has no close's ending, and reads as it
ended. What the stream does after a result has been read is ignored.

#### What began a stop

| `detail.cause` | |
|---|---|
| `stop` | `craze stop`, or a client's `session.stop` |
| `signal` | `SIGTERM` or `SIGINT` to the session's host |
| `idle` | the host's idle exit, which waits until no client is attached, so a waiting command does not meet it live |
| `exit_after_turn` | the stop a waiting command sends once its turn has ended |
| `lost_owner` | what the host answered to went away: the launcher waiting for its ready line, or its socket or registry entry |
| `overage` | a claude session's overage guard stopped it: Claude said a request was, or would be, billed as extra usage ([Extra usage](../getting-started/claude.md#extra-usage-the-overage-guard)) |

`detail.cause` is absent from a host older than it, and when a terminal closed the
session it was hosting: a `stopped` error still, with nothing more to say.

#### No ending seen

When the stream ends and no ending for the target has come, what the host said
decides, then its process. A host writes `<hostId>.stop` in the [host logs'
directory](configuration.md#host-logs) as it begins to stop, before it closes
anything, and leaves it behind: so a stop whose ending never reached the command
(a backlog the host's flush gave up on, a subscription dropped for overflow) is
still told from a crash, after the host has gone. The record names the process that
wrote it, and it counts only for that very host, as does a registry entry's stopping
mark: one with no such name, or another host's under the same id, says nothing, and the
host's process decides. A later host under the same id leaves an earlier record there
until its own stop writes over it, so a command still following the earlier host then
reads `host_exited`.

| What happened | Status or kind | Exit | |
|---|---|---|---|
| The host's stop record names the turn, or its registry entry says it is stopping | `cancelled`, `stopReason: stopped`, kind `stopped` | 3 | [the result of a turn cut short](#a-turn-cut-short) from what was seen of it, `partial`, `usageComplete: false`, and `detail.cause` from the record |
| The host said the session closed or the record names no such turn: a prompt still queued (it never ran), the agent's own turn, a turn already over when the stop began | `stopped` | 1 | `the session ended`, `usage` beside the error for a turn, and `detail.cause` when it is known |
| No word of a stop, and the host's process has gone (killed, say), its pid free or another's | `host_exited` | 1 | its `usage` and `usageComplete` beside the error |
| No word of a stop, and the host's process is running | `connection_lost` | 1 | the turn runs on in its host: the handle follows it |
| No word of a stop, and the process cannot be named (a host too old to record its start time, an OS craze cannot read it on) | `connection_lost` | 1 | its state is unknown, and the turn may have ended: the handle follows it if it did not |

A host is told by its pid and its process start time. A registry entry that is merely
missing says nothing: a host that exits removes its entry, a host that is killed has
it swept, and a pid can be another process's by then. craze never claims `host_exited`
for a process it cannot tell has gone.

```json
{"error":{"message":"the session ended: its host exited with no ending for the turn (craze send 175bfe79 <prompt> reloads it)","kind":"host_exited","retryable":true},"handle":"0199c0de-1111-7000-8000-397e175bfe79.41.turn-3","usage":{"contextTokens":16590,"contextWindow":272000,"turn":{…},"session":{…}},"usageComplete":false}
```

### What a dead host leaves running

A native session's shell commands lead a session and a process group of their own,
so a host that is killed outright, or crashes, takes none of them with it. Everything
a native host starts that way (a command in the foreground, a background job, the
`rg` behind `grep` and `glob`) is written down as it starts, in `<hostId>.pgids` in
the [host logs' directory](configuration.md#host-logs), and crossed off once it has
ended. Each carries `CRAZE_HOST_ID=<hostId>` in its environment, as does anything it
runs that isn't craze. Every craze clears that variable as it starts, so a hub, a host,
an agent or a TUI `!` command never has one. An agent's entry stays until its host's
teardown. A host's clean stop ends its own commands, its
background jobs included, and leaves no record; what follows is for a host that got
no chance to.

**The bound: a dead host's commands are signalled when a waiter sees it go, and
otherwise by the next craze command.** Until then they run on, and if no craze ever
runs again nothing ends them. Each group gets `SIGTERM`, then `SIGKILL` 2 s later if
anything in it is left. Each is read again straight before each of its signals.

- **The waiter** that finds its host gone, by the host's process and start time, ends
  the host's commands before it reports anything: [`host_exited`](#no-ending-seen), or a
  [`cancelled`](#a-turn-cut-short) result from a host killed part way through its stop.
  What the report says does not decide this. A host still there, stopping or not, ends
  its own commands, and the waiter leaves them to it. **Such a report promises this
  much:** the waiter has either finished with the record, or been cut short. Finished
  means each group recognised in it has had its signals, not that every process has gone
  yet; it waits for another craze already at the record, about 3.5 s at most, then takes
  up to about 3 s of its own. A `--timeout` or a further signal cuts that short, and so
  does a stalled file system at about 7 s. The report is then made at once and the record
  stays for the next craze, with whatever had not been signalled still running.
  `--exit-after-turn` does the same once the result is written, for a host that has gone
  after its stop or before it.
- **Every command that reads the host registry**, alongside its own work: `craze`,
  `attach`, `bridge`, `cancel`, `new`, `ps`, `send`, `stop` and `wait`. This never
  delays a command's start, is outside `--timeout`, and can't fail the command.
  A short command stays until the sweep is done once its output is written: a few
  milliseconds at most on a healthy machine, and when a group ignores `SIGTERM`, the
  2 s grace before its `SIGKILL`. It waits about 3.5 s at most, and a `SIGINT`,
  `SIGTERM` or `SIGHUP` ends that wait at once with the exit code the command had
  already determined. A process that exits before its `SIGKILL` goes out leaves the record for
  the next craze; the hub or a longer-running craze finishes it.
- **The hub**, at its start and every ten minutes while it runs. When a host the hub
  started dies, the hub ends its groups at once: an agent's with `SIGKILL`, a shell
  command's with the same `SIGTERM` and grace.

One pass acts on at most 20 dead hosts. It starts at a random place among the records,
so one left waiting is reached by a later pass, though no fixed number of passes
promises it. Choosing records and sending `SIGTERM` have about 1 s between them, counted
after the directory has been listed, and then comes the 2 s grace. A group that has had
its `SIGTERM` then gets its `SIGKILL` however long that took, unless the waiter is cut
short or the process exits first.

A host still running is never touched, nor is one mid-exit: what decides is the
host's own process and start time, written in the record. Several of these at once
are harmless: each holds the record's lock while it acts on it.

**What this does not cover:**

- **A process that leaves the group.** One that calls `setsid` or `setpgid` (`setsid`
  itself, a daemon, a shell's job control under `set -m`) escapes, as it escapes the
  kill a command's own end brings.
- **A group whose leader has exited, when nothing left in it can be recognised.** A
  group whose leader has gone can only be told from another's that has taken its number
  since by what is left in it. A member must be in the group's own session, have
  started after the leader, and still carry this host's `CRAZE_HOST_ID` in the
  environment it was started with. So a process running under `env -i`, alone in its
  group with the shell that started it gone, stays running, and so does a restricted
  process on macOS whose environment the system hides. While the leader is still
  there, the whole group goes, whatever is in it. An environment that cannot be read
  at all, of a process still there, is not an answer: nothing is signalled, the record
  stays and the next craze reads it again, until the record is 7 days old and goes
  with the process still running.
- **A command that could not be recorded.** The command runs and the host's log says
  why. That means an unusable host logs' directory, an identity or scope the host
  cannot read, a failed write, or more than 1000 groups running at once in one host.
  Crossing off is what keeps a long session of short commands far from that cap.
- **The instant between a command's start and its line being written.**
- **An agent's own commands** (a grok agent's, or any other agent provider's), which
  are the agent's own. An agent's group is ended only while the agent itself is
  running. An agent that has already exited leaves anything still in its group
  alone. A grok agent's commands end with the agent. A caller that needs certainty
  checks its workspace's processes itself.
- **Other boots and PID namespaces.** Numbers in a record written in a container, or
  before a reboot, mean nothing here, so nothing is signalled and the record is left
  to [age out](configuration.md#host-logs).
- **A craze the agent ran itself.** A process never signals its own group: a dead
  host's command that happens to be a craze leaves the record for the next craze
  outside it.
- **`craze prompt`, and a TUI running its session in its own process.** Neither has a
  host, so neither has a record. Killed outright, their shell commands run on.
- **The TUI's `!` commands**, which are the person's own and are never recorded, even
  in a TUI attached to a hosted session.
- **The `git` a native session runs as it starts.** It is short-lived and killed on
  any clean exit, so it is not recorded.
- **A process of another user's**, which a signal cannot reach.

### Failures and kinds

Everywhere a waiting command prints an `error` (a result's, and an exit-1 failure's)
it is one object:

```json
{"message":"native: provider \"openai\" failed (HTTP 429): Rate limit reached","kind":"provider","retryable":true,"detail":{"status":429,"provider_code":"rate_limit_exceeded"}}
```

`message` is for people, on one line. `kind` and `retryable` are for a program.
`detail` is present only when there is more to say, and holds `status` (the
provider's HTTP status), `provider_code` (its own short name for the failure),
`cause` ([what began a stop](#what-began-a-stop)), and, on a `config` failure of
[`craze new --wait`'s checks](#model-checks) or [`craze models`](#craze-models),
`reason` (`model_unknown`, `model_retired`, `effort_not_offered`,
`fast_not_offered` or `web_search_not_offered`, a closed set no other failure
carries), with `model` and `replaced_by` on the four model reasons (never on
`web_search_not_offered`): names and numbers, never text, a key or a piece of a
request. Consumers must ignore keys they do not know: a later craze may
add one. An ACP agent's JSON-RPC code is not an HTTP status, and is not reported
as one.

A failure is exit 1 with one line, and with `--json` one object on stdout first,
`handle` beside it when there is one, and `usage` and `usageComplete` [when the
session ended under a turn](#no-ending-seen):

```json
{"error":{"message":"the turn's ending was not observed","kind":"unobserved","retryable":true},"handle":"0199c0de-1111-7000-8000-397e175bfe79.41.turn-3"}
```

A dropped connection is redialled and the stream picked up where it was; a
host that can no longer replay that far answers with where the session stands,
and the result is then partial. The failures say:

```text
craze wait: no session <id>
craze wait: the session has ended (craze send <short> <prompt> reloads it)
craze wait: interrupted before session <short> answered
craze wait: timed out before session <short> answered
craze wait: timed out before the turn could be followed; craze wait <short> --from <handle> follows it
craze new: timed out before the turn could be followed; the prompt was taken; craze wait <short> --from <handle> follows it
craze wait: the session ended (craze send <short> <prompt> reloads it) (handle <handle>)
craze wait: the session ended: its host exited with no ending for the turn (craze send <short> <prompt> reloads it) (handle <handle>)
craze wait: the turn's ending was not observed (handle <handle>)
craze wait: the session's host changed before the cancel reached it; the turn's ending was not observed (handle <handle>)
craze wait: lost the connection to session <short>: <reason>; the turn runs on in its host; craze wait <short> --from <handle> follows it
craze wait: lost the connection to session <short>: <reason>; its host's state is unknown, and the turn may have ended; craze wait <short> --from <handle> follows it
craze wait: cancel sent, not confirmed; craze wait <short> --from <handle> follows it
```

`has ended` is an id no running session has, which the session index still
holds — with the `craze send … reloads it` hint only when that session's
provider is one craze can load again (never for the retired cursor's); with
`--from`, the handle is named beside it, as it is with every
failure once there is one. `ended` is the session ending while the command
waited with no ending for its target: a prompt still queued, the agent's own
turn ([no ending seen](#no-ending-seen)). A turn the session's close cut short is a
[`cancelled` result](#a-turn-cut-short), not this failure. `not observed` is a turn whose end cannot be learnt: its host
restarted (turn ids start again in a new host, so nothing the new host says is
taken for the turn's), or the turn ended and others ran since, out of the
host's reach.

### Failure kinds

`kind` is one of these, a closed set, classified where the failure happened rather
than guessed from its words. `retryable` means a fresh turn may succeed. It does
not promise that re-running a turn repeats no side effects already performed.

| Kind | When | Retryable |
|------|------|-----------|
| `usage` | A flag or argument error (exit 2). At exit 1 too: an id several sessions match | false |
| `config` | An unknown provider or model (on the native provider under `--wait`, a retired one, an `--effort` the model does not list or `--fast` too, each with a [`detail.reason`](#model-checks)), a `--web-search` that cannot be honoured (under `--wait` with `detail.reason` `web_search_not_offered`; and a reload of a session whose recorded `--web-search` `config.toml` has since turned off), bad configuration (a native model table that will not load, or one a configured key clashes with), an id no session has, a `--session-file` that cannot be written | false |
| `workspace` | `-C` is missing or not a directory | false |
| `prompt` | The prompt is unreadable, empty or over 512 KiB (exit 2); or, exit 1, a prompt over 32 KiB that `craze send` gave a busy session, which the session refused ([The prompt](#the-prompt)) | false |
| `start_failed` | The agent or host did not start | true |
| `timeout_before_prompt` | `--timeout` ended before the prompt was sent (for `craze wait`, before the turn could be followed) | true |
| `provider` | A model provider's failure of no kind below. Retryable for a connection that failed, a 5xx, a 408, and a 429 or an in-stream server error or overload (`server_is_overloaded`, `service_unavailable_error`) it did not mark final; not for any other 4xx, or what the ChatGPT route marks final (its every 429 and 400). On `claude`, an `errorKind` of no kind below: retryable for `overloaded`, `server_error` and a `rate_limit` that is not rejected | per class |
| `auth` | The provider refused the credentials (a 401, or a 403 — on every driver but `chatgpt` and `anthropic` one whose code is not `model_not_found`, its message giving the provider's own reason first; on those two every 403), or there are none to send; on `claude`, a login that is not a Claude Pro or Max plan, a `-32000`, or an `errorKind` of a login refused ([Claude sessions](#claude-sessions)); on `antigravity`, a `-32000` whose message says `Authentication required`, worded with the login to run, `agy acp --login` ([Antigravity sessions](#antigravity-sessions)); on `codex`, an unauthenticated `account/read` (with `requiresOpenaiAuth: true`) or an unauthorized turn error ([Codex sessions](#codex-sessions)) | false |
| `quota` | The account's quota, credit or plan limit is gone (a 402; a 429 or an in-stream error that says so). On the `openai-responses` driver a 429 or an in-stream error whose code or type is `insufficient_quota`, `credit_balance_exhausted`, `organization_spend_limit_exceeded`, `project_spend_limit_exceeded` or `organization_usage_limit_exceeded` ends the turn after one request, never retried in it. On `claude`, a `billing_error`, a rejected rate limit, and the [overage guard](#claude-sessions): its stop, and its refusal while its record holds. On `codex`, a `usageLimitExceeded` turn error | false |
| `context_too_large` | The request does not fit the model's context window (on `claude`, an `invalid_request` saying the prompt is too long; on `codex`, `contextWindowExceeded`) | false |
| `model_not_found` | The provider or agent does not serve the model: a 404, or on a key provider but Anthropic's a 400 or 403 whose code is `model_not_found`; on `claude`, its `model_not_found` | false |
| `agent` | An ACP agent's error, or a turn stopped short (`max_tokens`, `refusal`, `max_turn_requests`). Retryable only when the agent's own data says `"retryable":true`, or when the agent's own turn refused the prompt | false unless flagged |
| `stalled` | A review reached its inactivity deadline | true |
| `empty` | A completed review returned only whitespace | true |
| `dirty_tree` | The repository changed during a review attempt | false |
| `stopped` | The session was stopped, or has ended: on a `cancelled` result with its [cause](#what-began-a-stop), or exit 1 for a target the stop did not find running, or a prompt refused because the session [ends with its turn](#ending-with-the-turn) | false |
| `connection_lost` | The command lost its socket while the host is shown alive, or its state cannot be told: the turn then may have ended, and the message says which | true |
| `host_exited` | The host's process is shown gone with no ending observed and no word of a stop | true |
| `unobserved` | The turn's ending could not be learnt, a prompt may have reached the session with its answer lost, or `--timeout` ended with its answer out and the prompt was then taken | true |
| `interrupted` | The command was signalled, before or after the prompt | false |
| `internal` | Anything else: craze's own failure, a stored session whose transcript cannot be loaded (damaged, or written by a newer craze) included | false |
| `unknown` | An error from a host older than kinds, which claims nothing and so is not retryable; or a kind from a later craze this one does not know, which keeps the `retryable` that host sent | false unless sent |

Review integrity checks include non-executable permission changes and tracked paths marked assume-unchanged or skip-worktree. The Git inspection uses the requested workspace, disables external content filters and forbids remote transfers for missing objects. If an attempt makes the index unreadable, the result includes the review text and the index diagnostic. Files above the hashing budget are compared using their type, permissions, size, modification time and inode.

### Usage errors under `--json`

A command line that asks for `--json` and cannot run prints one object on stdout,
in the same words as the stderr line, which stays. This holds for any command,
whether or not it takes `--json`, and whatever made it a usage error (exit 2): an
unknown flag before or after `--json`, an invalid value, an argument error, or a
refusal before the command ran. `prompt` and `config` are kinds too: an unreadable,
empty or over-size prompt, and an unknown `--provider`.

```json
{"error":{"message":"craze wait: unknown or malformed flag; see craze wait --help","kind":"usage","retryable":false}}
```

`--json` is read as the flag parser reads it. `--title --json` is a title, `new
--wait -- --json` is a prompt, and a later `--json=false` takes it back: none of
those asked. [`craze prompt`](#craze-prompt) is the exception: its `--json` is an
event stream, whose usage errors stay on stderr alone. So are `craze bridge`, whose
stdout is a protocol, and a shell's completion request.

## craze cancel

```bash
./bin/craze cancel 8327352e
```

Cancels the turn the session is working on — whoever started it, a turn the
agent runs on its own included — and prints `cancelled turn-3` (`cancelled`
alone when no turn of craze's ran: the agent's own turn, or an ask open between
turns). With nothing running it prints `nothing to cancel`, exit 0. The
session goes on, and so does its queue: the next queued prompt starts. The id
is resolved as `craze wait`'s; a failure is exit 1 with one line. A session that has
ended is one of those without `--json`: `the session has ended`, exit 1.

| Flag | Description |
|------|-------------|
| `--turn <turn>` | Cancel this turn only, and only while it is the current one: a retried cancel can then never reach the next queued turn. It takes a result's `turn` field, `turn-3`. The host checks it as it takes the cancel, on every craze host there has been. It names a turn of craze's own, so an agent's own turn never matches. Turn ids restart with each host, so a session loaded again since has another `turn-3`: name a turn only while its host runs. Anything else prints `turn-3 is not the current turn; nothing was cancelled`, exit 0 |
| `--json` | One object: `{session, short, turn?, result}` |

With `--json`:

| `result` | Exit | `error.kind` | When |
|----------|------|--------------|------|
| `cancelled` | 0 | | The cancel was taken; `turn` names it, absent when no turn of craze's ran |
| `nothing_to_cancel` | 0 | | Nothing runs and no ask is open |
| `turn_not_current` | 0 | | `--turn` named a turn that has ended, or has not started; `turn` is that turn, and nothing was cancelled |
| `already_ended` | 0 | | No host serves the session and the index has its row, or its host went under the command |
| `not_found` | 1 | `config` | No running session has the id, and the index has no row for it |
| `ambiguous` | 1 | `usage` | The id matches more than one session |
| `index_error` | 1 | `internal` | The host registry or the session index could not be read, or a running host's registry entry couldn't, unless the id was found live elsewhere: nothing can be said of the id |
| `unreachable` | 1 | `connection_lost`, `start_failed` | The host is running and did not answer, or its session has not started |
| `failed` | 1 | `internal` | The host answered with another failure |

A failure is `{"error":{"message":…,"kind":…,"retryable":…},"result":…}`, with `session`
and `short` once the id was resolved to one, and its usual line on stderr.

## craze stop

```bash
./bin/craze stop 8327352e
```

Ends the session — its turn cancelled, its queue cleared, its host gone — and
prints `stopped 8327352e` once its host has taken the stop. It stays in the
session index, to resume. A session that has ended already prints `session 8327352e
has already ended`, also exit 0, so a stop can be sent again safely. A session a craze
TUI hosts cannot be stopped from here (exit 1): close it there. The id is resolved as
`craze wait`'s. A waiting command following a turn it cuts short reports [a `cancelled`
result](#a-turn-cut-short), exit 3, with that turn's usage so far.

| Flag | Description |
|------|-------------|
| `--json` | One object: `{session, short, result}` |

With `--json`:

| `result` | Exit | `error.kind` | When |
|----------|------|--------------|------|
| `stopped` | 0 | | The host took the stop, or went while it was being sent |
| `already_ended` | 0 | | No host serves the session and the index has its row, or its host had gone by the time it was dialled |
| `not_found` | 1 | `config` | No running session has the id, and the index has no row for it |
| `ambiguous` | 1 | `usage` | The id matches more than one session |
| `index_error` | 1 | `internal` | The host registry or the session index could not be read, or a running host's registry entry couldn't, unless the id was found live elsewhere: nothing can be said of the id |
| `unreachable` | 1 | `connection_lost`, `start_failed` | The host is running and did not answer, or its session has not started |
| `unsupported` | 1 | `internal` | A craze TUI hosts the session, or an older craze cannot be stopped from here |
| `failed` | 1 | `internal` | The host answered with another failure |

A stop that races the host's own exit reads `stopped` or `already_ended`, never a
failure. A session that never took a prompt has no index row, so once its host has gone
its id reads `not_found`. A failure is `{"error":{"message":…,"kind":…,"retryable":…},"result":…}`, with
`session` and `short` once the id was resolved to one, and its usual line on stderr.

## craze auth

```bash
craze auth login [provider] [--no-browser]
craze auth logout <provider>
craze auth list
```

Manages the API keys of the [native provider](configuration.md#native-models-and-providers)'s
model providers, the native web search's key (`websearch/exa`, below), and the
[ChatGPT plan](configuration.md#the-chatgpt-plan)'s
sign-in. A key is stored as its provider's `api_key` in
`native/providers.toml` in the craze directory (`~/.craze`, or `$CRAZE_HOME`),
written at `0600`; a provider's environment variable, when it holds a usable
key, is used before the stored one. **No key is checked with its provider**
when it is stored — a wrong one shows on first use — and for a key none of the
three commands makes a network request, but for one: a key stored for
Anthropic is followed by the account's model list, fetched with it
([below](#craze-auth-login)). What they do to the file is under
[Keys](configuration.md#keys).

The ChatGPT plan (`chatgpt`) takes no key: it is funded by signing in with
ChatGPT, so for it `login` [signs in](#signing-in-to-the-chatgpt-plan), `logout`
signs out, and `list` shows the sign-in. Those talk to OpenAI's sign-in
service, and nothing else does.

The native [web search](configuration.md#native-web-search)'s Exa key is not a model
provider's: it is named **`websearch/exa`**, and stored as `api_key` in the
`[exa]` table of `native/credentials.toml` (`0600`), a file of its own beside
`providers.toml` ([The stored web search key](configuration.md#the-stored-web-search-key)).
`EXA_API_KEY`, when it holds a usable key, is used before it; with neither,
the search uses Exa's keyless endpoint. `websearch/exa`, in any case, is always
the search key — `login` and `logout` take it before `providers.toml` is even
read, so a `providers.toml` craze cannot read never stops it being stored or
removed. Bare `exa` (or `Exa`) means the same **unless a model provider has
that id or display name**: then bare `exa` is that provider, exactly as any
provider name is, and the search key is reached as `websearch/exa`. Which name
reaches it changes nothing else: a search key stored before a provider named
`exa` appeared keeps working, and stays removable as `websearch/exa`. Bare
`exa` with a `providers.toml` craze cannot read fails as any provider name
does (exit 1), and the error says to name it `websearch/exa`.

A provider is named by its id or its display name, in any case: `fireworks`,
`Fireworks`, `"z.ai coding plan"`. The providers are the
[catalog's](configuration.md#the-shipped-catalog) and any of your own in
`providers.toml` (a directory whose `models.toml` says
[`catalog = false`](configuration.md#isolated-setups-catalog-false) has only
its own). The usage errors that list what can be named end with
`websearch/exa`. All three exit 1 when there is no craze directory (neither `HOME`
nor `CRAZE_HOME` is set). An argument too many, or a flag a command does not
take, is exit 2, and what was typed is not repeated back: it may be a key.

### craze auth login

Stores a provider's key. On a terminal, craze asks for it with a prompt that
does not echo (`Fireworks API key: `) — after a numbered list of the providers
to pick from when none is named, the connected ones marked `(connected)`. The
echo is off from before the first prompt is drawn until the key is read, so
nothing typed at either prompt shows, however quickly it comes: at the list,
only a number on it is written back, so a key pasted there by mistake is never
displayed. Ctrl-C at either prompt leaves the terminal's echo on. When stdin
is not a terminal, the key is stdin's first line (at most 8 KiB; the newline
that ends it is optional), so a script can pipe it in. Surrounding whitespace
is trimmed.

```bash
craze auth login fireworks        # prompts; the key is not shown as you type
craze auth login                  # pick from the list, then the prompt
printf '%s\n' "$FIREWORKS_KEY" | craze auth login fireworks
printf '%s\n' "$KEY" | craze auth login openai   # an OpenAI API key, billed per token
```

```text
Saved the Fireworks key in /home/you/.craze/native/providers.toml.
FIREWORKS_API_KEY is set in this environment; craze uses it before the stored key.
```

The second line only when that variable is set. Nothing is saved, and craze
exits 1, when the key is empty, shorter than 8 bytes, or overlaps craze's
redaction marker — the error names the rule, never the key.

`craze auth login openai` is also how craze may start a new session on
OpenAI's models for you: an `OPENAI_API_KEY` found only in the environment
runs them by name but is never chosen on its own ([a key in the environment
alone](configuration.md#openai)). A stored key is, even while the variable is
set too.

`craze auth login anthropic` then fetches the [Anthropic account's model
list](configuration.md#anthropic) (`GET /v1/models`, at most 30 seconds) with
the key that funds Anthropic — the one just saved, or `ANTHROPIC_API_KEY` when
that variable is set — so the next native session offers the account's models
from its start:

```text
Saved the Anthropic key in /home/you/.craze/native/providers.toml.
Fetched 13 Anthropic models.
```

A list that cannot be fetched — a key Anthropic rejects, no network — is one
`note:` on stderr instead, naming the status and never the key; the key stays
saved, craze exits 0, and a native session fetches the list when it opens. No provider named
without a terminal, or a name that matches none, is exit 2; the name is not
repeated back, in case what was typed there was the key. Another provider's
stored key that cannot be used is kept as it is and named in a note on
stderr, so it can be replaced or removed next.

`craze auth login websearch/exa` (or `exa`, unshadowed) stores the web
search's Exa key, read the same way — stdin's first line, or the no-echo
prompt `Exa API key: `. On a terminal with nothing named, the numbered list
has the web search after the providers, numbered on, under its own heading
(`Web search:` / `8. Exa (websearch/exa)`); typing `websearch/exa` there picks
the web search even when a model provider's display name is `websearch/exa`.
The key is held to the same rules (empty, shorter than 8 bytes, or overlapping
the redaction marker) and must be valid UTF-8 — otherwise exit 1, nothing
saved, `the key for websearch/exa was not saved: …` — and only `api_key` in
`[exa]` changes: every other table and key in the file — yours, or a later
craze's — is written back, and the file is rewritten whole, at `0600`, under
its own lock (`credentials.toml.lock`). A `credentials.toml` craze cannot read
— not valid TOML, a symlink, not a regular file, larger than 1 MiB — or whose
`exa` is not a table is refused (exit 1, nothing written), the error naming
the file and the line or key, never a value.

```bash
printf '%s\n' "$EXA_KEY" | craze auth login websearch/exa
```

```text
Saved the Exa web search key in /home/you/.craze/native/credentials.toml.
EXA_API_KEY is set in this environment; craze uses it before the stored key.
```

The second line only when `EXA_API_KEY` holds a usable key; when it is set to
one that cannot be a key, it says so instead (`EXA_API_KEY is set in this
environment to a value that cannot be a key (it is shorter than 8 bytes);
craze skips it and uses the stored key.`). A session already running keeps the
search key it opened with: a key stored now is sent from the next session (the
running one only learns it, to [redact](configuration.md#the-stored-web-search-key) it).

#### Signing in to the ChatGPT plan

`craze auth login chatgpt` — or `ChatGPT plan` picked from the list — signs in
with ChatGPT instead of asking for a key: no key is read, or asked for, for
the plan. craze prints an address to open in a browser, where you sign in to
ChatGPT and approve craze, and waits for the browser to come back to
`http://127.0.0.1:1455/auth/callback`, a listener craze runs for the length of
the sign-in. On a Linux desktop (`DISPLAY` or `WAYLAND_DISPLAY` set) or on
macOS, and not over SSH, it opens the address in your browser itself.

When the browser is on another machine, the page it is sent back to does not
load there: copy that page's whole address from the browser's address bar and
paste it at craze's `Redirect address: ` prompt. Like the key prompt, it does
not echo — the terminal's echo is off from before the address is printed until
the sign-in ends — so a key pasted there by mistake is never displayed. An
address craze accepts is confirmed by where it leads alone, never its query
(the one-time code):

```text
Redirect address:
Received the redirect to http://127.0.0.1:1455/auth/callback; signing in.
```

`--no-browser` opens no browser and runs no listener, so the pasted address is
the only way in: the way to sign in from an SSH session or a container. With
stdin not a terminal, each line of it is taken as a pasted address.

The address is printed plain, on one line — no box, no escape sequences — so
any terminal can select it whole, and one that finds links in text can open
it. It is the fallback for a terminal where `/connect`'s box gets the address
to neither the clipboard nor a link (see [the TUI
reference](tui.md#terminals)).

```bash
craze auth login chatgpt                # opens the browser on a desktop, else prints the address
craze auth login chatgpt --no-browser   # paste the redirect address from any machine
```

```text
Sign in with ChatGPT to use your ChatGPT plan in craze. Open this address in a browser and approve craze:

  https://auth.openai.com/api/accounts/authorize?client_id=…

craze is waiting for the browser to come back to http://127.0.0.1:1455/auth/callback.
If the browser is on another machine, that page will not load there: copy its whole address from the address bar and paste it here.
Redirect address:
Signed in to ChatGPT as you@example.com.
You're using your ChatGPT plan.
Eligible usage in this app uses your ChatGPT plan. Manage usage in your ChatGPT settings: https://chatgpt.com/settings/usage
ChatGPT plan models: chatgpt/gpt-6.3-astra, chatgpt/gpt-6.2-sol, chatgpt/gpt-6.2-astra, chatgpt/gpt-6.1-terra, chatgpt/gpt-6.1-sol, chatgpt/gpt-6-astra, …
```

The two notice lines appear once, the first time an account signs in with
plan usage; a later sign-in prints the account and the models alone. The
models are the account's own list, fetched then and there (a native session
fetches it again when it is a day old); a list that cannot be fetched is a
note on stderr, and the sign-in stands. Signing in again reuses craze's
registration with ChatGPT, so the browser asks only which account to use.

A pasted line that is not this sign-in's address is refused — never repeated
back — and craze goes on waiting: one that is not an address at all (a key,
say) is told the plan takes none, and the address of an earlier sign-in's
redirect is told `That is the redirect of an earlier sign-in attempt. Use the
address shown above.` When the browser comes back to craze's listener from a
different sign-in attempt — an earlier one's approval, say — craze says so,
once: `The browser came back from a different sign-in attempt. Use the address
shown above.` When craze could not listen at all, it says why before what to
paste: `craze is not listening for the browser: another program is using
127.0.0.1:1455.` With `--no-browser`, or when stdin is not a
terminal and no listener runs, the end of stdin with no address accepted is
exit 1. Ctrl-C cancels the sign-in and closes the listener, exit 130, and
changes nothing; it, `SIGTERM` and `SIGHUP` leave the terminal's echo on. Declining in the browser is exit 1, as is any error from
ChatGPT's sign-in service, which is named by its step, its HTTP status and its
OAuth error code — never a token, which craze never prints. A step that runs
out of time is named too: `craze auth login: exchange: timed out after 30s`.

An account that signs in without allowing craze to use its plan — the
permission ChatGPT asks for alongside the sign-in — is signed in with plan
usage off: craze keeps no tokens, its models cannot be used, and the next
`craze auth login chatgpt` asks ChatGPT to show the permission again:

```text
Signed in to ChatGPT as you@example.com, but ChatGPT plan usage is off: the account did not allow craze to use its ChatGPT plan, so the plan's models cannot be used.
To turn it on, run craze auth login chatgpt again and allow ChatGPT plan usage when ChatGPT asks.
```

#### The sign-in log

Every sign-in — `craze auth login chatgpt` and the TUI's
[`/connect`](tui.md#connect) alike — is recorded in the craze directory's
`native/logs/signin.log`, one JSON line per thing that happened, from the
attempt's start to its one outcome and the model list fetched after it: the
place to look when a sign-in did not finish. The `logs` directory is 0700 and
the file 0600. craze rotates the file once, to `signin.log.1` (replacing
the one before), when a line would take it past 1 MiB, so a log of craze's own
writing stays near 2 MiB across the two. A file something else grew past that
size is rotated whole when craze next writes, so the two can then hold more.
Several `craze` processes may write it at once; each line is appended whole, under a lock.

The log is **value-free**: a record holds the time, which surface wrote it
(`cli` or `tui`), the attempt's id — 8 random hex digits, the same on every
record of one attempt — the event, and the fields below: fixed words, HTTP
statuses, a port, counts and milliseconds. It never holds an address or its
query, a pasted line, an authorization code, a state, a nonce, a PKCE value,
the host id, a token, an email, the account's id, the client id, or any text a
server sent. craze checks every field as it writes it, and writes `invalid` for
a value outside its fixed set, so the log is safe to share when asking for
help.

```text
{"time":"2026-10-03T12:34:56.789Z","surface":"cli","attempt":"0a1b2c3d","event":"begin","mode":"paste_only","reason":"port_busy","port":1455,"registration":"new","elapsed_ms":3}
{"time":"2026-10-03T12:35:26.789Z","surface":"cli","attempt":"0a1b2c3d","event":"paste_refused","refusal":"mismatch","part":"state","elapsed_ms":30000}
{"time":"2026-10-03T12:35:41.789Z","surface":"cli","attempt":"0a1b2c3d","event":"redirect_received","via":"paste","elapsed_ms":45000}
{"time":"2026-10-03T12:35:42.789Z","surface":"cli","attempt":"0a1b2c3d","event":"signed_in","usage":"plan","registration":"new","elapsed_ms":46000}
{"time":"2026-10-03T12:35:43.589Z","surface":"cli","attempt":"0a1b2c3d","event":"models_fetched","models":9,"client_version":"0.177.1","elapsed_ms":800}
```

| Event | What happened | Its fields |
|---|---|---|
| `begin` | A sign-in started. | `mode`: `listening` (craze waits on 127.0.0.1 for the browser) or `paste_only`. `reason`, when it does not listen on 1455: `requested` (`--no-browser`), `port_busy` (another program has the port), `listen_failed`. `port`. `registration`: `new` (craze registers with ChatGPT) or `reused`. |
| `browser_opened`, `browser_failed` | craze opened the address in a browser, or could not. | — |
| `address_copied` | A click on the address, or `Ctrl+Y`, in `/connect` copied it; whether a clipboard took it is not known. | — |
| `listener_refused` | The listener refused a request on its callback path, the first of its kind in the attempt (the rest are counted). A request to any other path — a browser's favicon — is never recorded. | `refusal`: `other_attempt` (the browser came back from a different sign-in attempt), `not_ours` (another request without the sign-in's state), `over` (the sign-in already had its redirect). `status`: 400, or 410 for `over`. |
| `listener_refusals` | At the attempt's end, how many times one kind was refused, when it was more than once. | `refusal`, `status`, `count`. |
| `paste_refused` | A pasted line was refused. | `refusal`: `too_long`, `not_address` (an API key pasted out of habit, say), `mismatch`, `over`. `part`, of a `mismatch`: `scheme`, `userinfo`, `host`, `port`, `path`, or `state` (the redirect of an earlier attempt). |
| `redirect_received` | The browser's redirect arrived. | `via`: `listener` or `paste`. |
| `signed_in` | The sign-in finished. | `usage`: `plan`, or `off` (plan usage not allowed). `registration`. |
| `declined` | The sign-in was declined in the browser. | `step` `authorize`, `code` `access_denied`. |
| `failed` | The sign-in failed. | `step`: `begin`, `authorize`, `redirect`, `exchange`, `discovery`, `jwks`, `id_token` or `install`. `class`: `refused` (ChatGPT said no), `timeout` (the step ran out of time, or waited too long for another craze's lock), `network`, `dns`, `tls`, `http_redirect`, `bad_reply`, `bad_redirect`, `id_token`, `filesystem`, `cancelled`, `signed_out`, `sign_in_again`, `plan_usage_off`, `usage_limited`, `config` or `other`. For a refusal, `status` and `code` (an OAuth error code craze knows, or `unrecognised`); for an id_token, the `check` that failed (`signature`, `iss`, `aud`, `exp`, `nonce`, `subject`, …). |
| `cancelled` | The sign-in was stopped before it finished. | `reason`: `signal` (Ctrl-C, `SIGTERM`, `SIGHUP`), `no_input` (stdin ended), `esc`, `dialog` (the box closed another way, or the session was switched), `shutdown` (craze quit, or the session ended), `context`, `done`. |
| `models_fetched`, `models_empty`, `models_failed` | The plan's model list after a sign-in: fetched (`models`, how many), an empty reply that kept the list before, or the failure (`step`, `status`, `code`, `class`). | `client_version`: the version craze asks for the list with. |

Every attempt has exactly one of `signed_in`, `declined`, `failed` and
`cancelled`. A record may also carry `elapsed_ms` and `dropped`. `elapsed_ms` is
the time since its attempt began on an attempt's own events (`begin`,
`redirect_received`, `signed_in`, `failed` and the rest), but on the model
events (`models_fetched`, `models_empty`, `models_failed`) it is how long that
fetch itself took, which is not measured from the attempt's start. `dropped` is how many records were
lost just before it because the log was busy. A log craze cannot keep — its
directory a symbolic link, writable by other users or another user's, or the
file not a plain file of its own — is one `note:` on stderr as the command
ends, and the sign-in goes on without it. A sign-in never waits on the log: it
is written beside the sign-in, and at the end craze waits at most a second for
what is still to be written; records it could not write in that second are
lost, and are the same one `note:`.

### craze auth logout

Removes a provider's stored key, and only the key: whatever else its entry
sets stays. Exit 0 whether or not there was one.

```text
Removed the stored Fireworks key.
Fireworks is still connected through FIREWORKS_API_KEY.
```

With nothing stored the first line is `No stored Fireworks key.`; the second
is there only while a variable still funds the provider. No provider named is
exit 2. `craze auth logout anthropic` keeps the account's model list: it holds
no key, and without one it funds nothing.

`craze auth logout chatgpt` signs out of the ChatGPT plan: craze asks ChatGPT
to revoke the sign-in (waiting at most 10 seconds) and deletes its tokens from
this machine whatever the answer, keeping its registration so the next sign-in
reuses it:

```text
Signed out of ChatGPT: the sign-in is revoked, and its tokens are deleted from this machine.
An access token already issued may keep working for up to an hour, until it expires.
```

When ChatGPT does not confirm the revocation, the first line says `remote
revocation not confirmed` and that craze can be disconnected in ChatGPT's
settings, under Apps. Not signed in, it prints `Not signed in to ChatGPT.`
A key someone wrote for the plan in `providers.toml`, which it never uses, is
removed as well.

`craze auth logout websearch/exa` (or `exa`, unshadowed) removes the stored
web search key, and only `api_key`: anything else in `[exa]`, and every other
table, stays (an `[exa]` left empty is dropped). `Removed the stored Exa web
search key.`, or `No stored Exa web search key.` — with no `credentials.toml`,
nothing is written, not even the directory — then `Exa web search is still
connected through EXA_API_KEY.` while that variable holds a usable key. A file
craze cannot read, or whose `exa` is not a table, is refused as `login`
refuses it.

### craze auth list

One row per provider, by display name: its name, its id, and how it is
connected — `env <VAR>`, `stored key` or `not connected`, in the order a
session tries them. The ChatGPT plan's row is its sign-in: `signed in as
<email> · ChatGPT plan · renews automatically` (its tokens are renewed as
they near expiry, with no action from you), `plan usage disabled — run craze
auth login chatgpt`, or `not signed in`. It is read from the registration and
the token file's presence; no token is read, and none is ever printed.

```text
Anthropic         anthropic        env ANTHROPIC_API_KEY
ChatGPT plan      chatgpt          signed in as you@example.com · ChatGPT plan · renews automatically
Fireworks         fireworks        env FIREWORKS_API_KEY
Meta              meta             stored key
OpenAI            openai           env OPENAI_API_KEY
OpenRouter        openrouter       not connected
Z.AI Coding Plan  zai-coding-plan  not connected

Web search
Exa  websearch/exa  stored key
```

After the providers, a blank line and a **Web search** section: one row per
web search credential, by its full name — `env EXA_API_KEY`, `stored key`, or
`no key (keyless endpoint)`, in the order the search takes them. A variable set
to a value that cannot be a key is skipped, and shown: `stored key;
EXA_API_KEY is set but unusable` (or `no key (keyless endpoint); EXA_API_KEY
is set but unusable`), with a note naming the rule. The section needs only
`credentials.toml` and the environment, so it is printed even when
`providers.toml` cannot be read — then it is all of stdout, and the command
still exits 1 with that file's error.

`openai` is OpenAI's API on a key, billed per token
([OpenAI](configuration.md#openai)); `chatgpt` is the ChatGPT subscription. An
exported `OPENAI_API_KEY` connects `openai` as any provider's variable does,
and its models run by name; but with no key stored as well, craze never
chooses one of them for a new session on its own (`craze providers` says so).

Then notes, on stderr, each starting `note: ` and each said once: a stored key that cannot be
used, a `credentials.toml` craze cannot read (or an entry in it of the wrong
shape, or a stored web search key that cannot be one) — naming the file and
the line or key, never a value — an entry of yours that [repeats what craze
ships](configuration.md#how-the-files-merge) (delete it to follow craze's
updates), the warnings a native session prints when it starts, one line for
each maker whose models the [source
order](configuration.md#one-source-per-maker) hides — `note: GLM models come
from Fireworks; 2 models of OpenRouter are not listed and still run by name
(source_order in models.toml changes the order)` (`1 model of OpenRouter is
not listed and still runs by name` for one) — and, when the model table
does not load, a broken `models.toml` say, why. The rows need
only `providers.toml` and the catalog, so they are listed either way. No key,
nor any part of one, is ever printed.

## craze providers

```bash
./bin/craze providers
./bin/craze providers --json
./bin/craze providers --hub
./bin/craze providers --hub --json
```

Lists the agent providers craze can start a session of — grok, claude, antigravity, codex
and native, in that order — with each one's state on this machine and, for a
provider that is not ready, why and what to do about it. These are **agent**
providers, what [`--provider`](#flags) picks; [`craze auth
list`](#craze-auth-list) lists the native provider's **model** providers and
their keys.

```text
PROVIDER     STATE        REASON                              FIX
grok         ready        -                                   -
claude       unavailable  claude-agent-acp not found on PATH  install the adapter: npm i -g @agentclientprotocol/claude-agent-acp (Node ≥22), or set [agents].claude in /home/you/.craze/config.toml
antigravity  unavailable  agy not found on PATH               install agy, or set [agents].antigravity in /home/you/.craze/config.toml
codex        unavailable  codex not found on PATH             install codex, or set [agents].codex in /home/you/.craze/config.toml
native       needs setup  no model provider has a key         craze auth login (an API key, or "craze auth login chatgpt" for a ChatGPT plan)
```

| State | When |
|-------|------|
| `ready` | It can start here |
| `needs setup` | Native, with no model whose provider has a key: none is stored or exported, or the ChatGPT plan is signed in with plan usage off. [`craze auth login`](#craze-auth-login) connects one |
| `unavailable` | It cannot start here, and nothing in craze can fix that: the binary is missing, or native's model files cannot be read |

How each is judged:

- **grok** is ready when its agent binary resolves the way a
  session of it would find it ([Agent binaries](configuration.md#agent-binaries)):
  `$CRAZE_AGENT_BIN` for the provider a plain `craze` would start
  (`$CRAZE_PROVIDER`, else `provider` in `config.toml`, else grok; a retired
  `cursor` there counts as grok, and `craze providers` prints [the retired
  line](#the-retired-cursor-provider) on stderr each run; `--hub`, which asks
  the hub, prints none), then
  `[agents].grok`, then `grok` on `PATH`. A binary that
  is not found makes it unavailable, and the reason names where craze looked:
  `grok not found on PATH`, or the override and its path,
  `[agents].grok /opt/x/grok not found` (the fix then says to point
  that override at an existing binary). Whether grok is signed in is not
  checked here: a signed-out one fails the start. A provider
  whose binary is not found is still listed, as unavailable.
- **claude** ([Claude sessions](#claude-sessions)) is judged the same way as
  grok, for its two binaries:
  the adapter `claude-agent-acp` (found as grok's binary is)
  and Claude Code's `claude` (`$CLAUDE_CODE_EXECUTABLE`, else `PATH`). Either
  missing is unavailable, named with its install: `install the adapter: npm i
  -g @agentclientprotocol/claude-agent-acp (Node ≥22), or set [agents].claude
  in …`, and `install Claude Code (claude), or set CLAUDE_CODE_EXECUTABLE`.
- **antigravity** ([Antigravity sessions](#antigravity-sessions)) is judged as
  grok is, for its one binary, `agy`: `agy not found on PATH`,
  fix `install agy, or set [agents].antigravity in …`. Signing in is not checked
  here: a logged-out `agy` fails the start, with kind `auth`.
- **codex** ([Codex sessions](#codex-sessions)) is judged as grok is, for its
  one binary, `codex`: `codex not found on PATH`, fix
  `install codex, or set [agents].codex in …`. Signing in is not checked here:
  an unauthenticated `codex` fails the start on `account/read`, with kind `auth`.
- **native** is ready when its model table loads and a model's provider has a
  key — what a native session would start on. With none it needs setup
  (`no model provider has a key`). It also needs setup when models are funded
  but craze would not choose one for you ([craze never moves a new session to
  another payer on its own](configuration.md#one-source-per-maker)), each
  reason with its own fix. When the ChatGPT plan is signed in but offers none
  of its models (no usable model list, another account's list, or plan usage
  off) and every funded model is OpenAI's on another source or billed per
  token (on a provider whose models are priced) after `chatgpt` in the start
  order or on a provider left out of it, it is `signed in to
  ChatGPT, but its models are not available`, fix `craze auth login chatgpt,
  or start with --model openai/gpt-6.2-sol` (with only a Fireworks key, the
  fix names `fireworks/deepseek-v4p1-flash-1017`). When the only funded models are
  `openai`'s, by an `OPENAI_API_KEY` in the environment with no key stored,
  it is `OPENAI_API_KEY is set in the environment, but no key is stored for
  OpenAI`, fix `craze auth login openai, or start with --model
  openai/gpt-6.2-sol`; the variable's value is never shown. The hub's create
  options say the same.
  `providers.toml` or `models.toml` that cannot be read makes it unavailable;
  the reason names the file and nothing from it, since the error can quote a
  pasted key's name, and `craze auth list` shows the error. So does a machine
  with no home directory (`no home directory for native's keys`).

A reason and a fix are each one line of at most 200 cells. Nothing is cached:
each run reads `config.toml`, looks the binaries up and reads native's files
again, with no network request and no keychain access. The TUI's provider
dialog and the session list's `/provider` show the same states and refuse a
provider that cannot start when it is picked there ([Provider
states](tui.md#provider-states)); everywhere else the states only report: an
explicit `--provider <id>` (like `--resume` and `--continue`) starts a provider
whatever its state, with the same start error as ever when it cannot start.
`$CRAZE_PROVIDER` (like config.toml's `provider`) only chooses the provider
dialog's default, which the check gates like any other row.

| Flag | Description |
|------|-------------|
| `--json` | Print the providers on one line, as JSON, instead of the table |
| `--hub` | Ask the running hub instead: its own view, its default provider and its recent directories (below). It never starts a hub |

```json
{"providers":[{"id":"grok","label":"grok","state":"ready"},{"id":"claude","label":"claude","state":"unavailable","reason":"claude-agent-acp not found on PATH","fix":"install the adapter: npm i -g @agentclientprotocol/claude-agent-acp (Node ≥22), or set [agents].claude in /home/you/.craze/config.toml"},{"id":"native","label":"native","state":"needs_setup","reason":"no model provider has a key","fix":"craze auth login (an API key, or \"craze auth login chatgpt\" for a ChatGPT plan)"}]}
```

Each entry has the provider's `id` (what `--provider` takes), its `label` (what
the TUI shows), its `state` — `ready`, `needs_setup` or `unavailable` — and a
`reason` and a `fix`, present exactly when the state is not `ready`: the
objects the hub's
[`sessions.createOptions`](protocol.md#sessionscreateoptions) answers with.

### `--hub`

`--hub` asks the running per-machine hub — what `craze new` and a phone
create through — instead of answering from this process. The hub judges each
provider as a session it creates would start: its binary from `[agents]` in
the hub's `config.toml`, then the hub's `PATH`, never `$CRAZE_AGENT_BIN`; and
native from the hub's craze directory — the environment the hub started with,
which may not be this terminal's. After the table come the provider a `craze new` without
`--provider` starts (the retired `cursor` in the hub's `config.toml` shows as
grok, the provider the create starts) and the directories sessions last ran in, newest first:

```text
PROVIDER  STATE        REASON                       FIX
grok      ready        -                            -
native    needs setup  no model provider has a key  craze auth login (an API key, or "craze auth login chatgpt" for a ChatGPT plan)
default: grok
recent: /home/you/projects/lumen
recent: /home/you/projects/shed
```

`default: -` is no default (none set, or one craze does not know) and
`recent: -` no directory. `--hub --json` prints the hub's
`sessions.createOptions` result as the hub wrote it: `providers`,
`defaultProvider` when there is one, and `recentDirs` (`dir`, `usedAt`).

`--hub` finds a running hub and never starts one: a hub it started would only
answer with this terminal's own environment, which plain `craze providers`
already reports. With none running it says
`no hub is running` and exits 1 (`craze ps` starts one). A hub from an older
craze, which cannot answer, is reported (`this hub (craze …) cannot list what
it can create; it exits once no session runs and no client is connected, or
stop it now with kill <pid> (no session ends)`), exit 1, and left running.

`craze providers` exits 0 whenever it answered, whatever the states say; 1 on
an error, `--hub` with no hub to ask included; and 2 for an argument or a
flag it does not take.

## craze models

```bash
./bin/craze models
./bin/craze models --json
./bin/craze models openai/gpt-6.2-sol --json
env -i ./bin/craze models --shipped --json
```

Lists the models craze's built-in agent (the native provider) can run: each
alias, its model provider, whether it is active or deprecated and what replaces
it, its efforts and context, and on this machine whether a key or sign-in funds
it and a picker offers it. It answers from files alone: no form makes a network
request, reads a token or refreshes an account's list, and the document never
carries a key, a base URL or a path. A model table that does not load is exit 1,
kind `config`, naming the file alone — `craze models: models.toml could not be
read; run "craze auth list" for the error` — never anything from it, since the
error can quote a key pasted into it; `craze auth list` shows the error. With
`--shipped` the command reads no environment at all: it answers the same bytes
under `env -i` and under any environment, even one every other command refuses
(the removed config-file variable).

| Form | Reads | Prints |
|------|-------|--------|
| `craze models --shipped` | The catalog compiled into this craze, and nothing else: no file, no environment, no account list. It answers the same under `env -i` with no `HOME`, and is each release's `models.json` asset | The document below, with no `state` |
| `craze models` | This craze directory's model table, as a session loads it: your `providers.toml` and `models.toml` over the catalog, and the cached ChatGPT plan and Anthropic account lists | A table, then on stdout a `note:` line for each warning the table gave on loading (as `craze auth list` notes them, a file named without its directory: `note: models.toml: source_order: "nope" is not a provider; the name is passed over`) and one for each maker whose models the [source order](configuration.md#one-source-per-maker) hides, naming where they come from; with `--json`, the document, each row with its `state`, and no note |
| `craze models <alias>` | As the previous, or the catalog alone with `--shipped` | That model's row; a miss is exit 1 |

`<alias>` is read exactly as [`--model`](#flags) reads it: an alias or a model's
name in any case, or `<provider id>/<alias>` (`zai-coding-plan/glm-5.3` is
`glm-5.3`). A model that is not there is exit 1, and with `--json` the
[error object](#failures-and-kinds) the [pre-check of `craze new
--wait`](#model-checks) gives: kind `config`, `detail.reason` `model_retired`
(with `detail.replaced_by` when the catalog names a replacement, and the
message leading with it) or `model_unknown`, and `detail.model`. A miss under a
provider whose models are an account's own (`accountModels` not `none`) while
craze has no list of that account it can read carries `"unverifiable":true`
beside `error`: craze could not check, which is not the same as no such model.
The ChatGPT plan's list counts as read only when it is bound to the account
signed in, at least one of its entries was accepted as a model, and none was
left out for needing a newer craze; Anthropic's only when it is bound to the key
that funds the provider and at least one entry stands. So no file, one that
cannot be read, one bound to another account or key, one that gave no model
(empty, or every entry rejected), one holding a model this craze is too old for,
or no key or sign-in to bind one to, is no list read.

```json
{"error":{"message":"native: unknown model \"chatgpt/gpt-9\"; craze models lists the models","kind":"config","retryable":false,"detail":{"reason":"model_unknown","model":"chatgpt/gpt-9"}},"unverifiable":true}
```

| Flag | Description |
|------|-------------|
| `--json` | Print one JSON object on one line instead of the table |
| `--shipped` | Answer from the catalog compiled into this craze alone |

Exit 0 when it answered, 1 for a model that is not there or a model table that
does not load (kind `config`), 2 for a usage error.

### The models document

```json
{"schema":1,"crazeVersion":"0.2.0","models":[{"alias":"fireworks/kimi-k3","provider":"fireworks","maker":"","name":"Kimi K3 (Fireworks)","status":"deprecated","replacedBy":"fireworks/kimi-k3p1-pro","source":"catalog","efforts":["low","medium","high","xhigh","max"],"defaultEffort":"high","fast":false,"vision":true,"contextWindow":1048576,"defaultContext":0,"state":{"funded":true,"offered":false}}],"retired":[{"alias":"openrouter/gpt-6.1-sol","replacedBy":"openrouter/gpt-sol-latest"}],"providers":[{"id":"chatgpt","name":"ChatGPT plan","auth":"sign-in","accountModels":"only"},{"id":"openai","name":"OpenAI","auth":"key","accountModels":"none"}],"capabilities":{"webSearch":true}}
```

| Key | |
|-----|---|
| `schema` | An integer that only increases; `1` today. A consumer must ignore keys it does not know, here and in every object below |
| `crazeVersion` | The version of the craze that printed it |
| `models` | One row a model, sorted by alias |
| `retired` | The aliases the catalog retired, sorted: `alias`, and `replacedBy` when the catalog names a replacement. A retired alias is in no row, and `--model` refuses it — but for one exception the catalog has always had: a complete entry of your own in `models.toml` under a retired alias, pointing at a live provider and wire model, is your model ([retired models](configuration.md#retired-models)): it is a row, `source` `user`, and runs |
| `providers` | The **model** providers, sorted by `id` — what [`craze auth list`](#craze-auth-list) lists, not the agent providers [`craze providers`](#craze-providers) lists |
| `capabilities` | What this craze can do for a caller choosing among its models: `{"webSearch": true}` — it takes [`--web-search`](#web-search-flags) and reports a native turn's [web search counts](#web-search-counts) in a waiting command's result. The same in every form of the document (`--json` and `--shipped --json`; not `craze models <alias> --json`), and always `true` on a craze that has the key: a craze older than this one has no `capabilities` at all |

Each row carries every key below, always, but `replacedBy` (a deprecated row's
alone) and `state` (the local forms' alone):

| Row key | |
|---------|---|
| `alias` | The model's alias: what `--model` takes |
| `provider` | Its model provider's id: the id `craze auth login` takes, and the prefix `--model <provider id>/<alias>` takes |
| `maker` | Who made the model, when craze offers it from [one source](configuration.md#one-source-per-maker): `openai`, `meta`, `zai`, `deepseek` or `anthropic`; `""` for a model the catalog names no maker for (Kimi, Gemini, MiniMax, …) and for a model of your own |
| `name` | Its display name (the alias when it has none) |
| `status` | `active`, or `deprecated`: it still runs when named, but no picker offers it and nothing chooses it for you ([deprecated models](configuration.md#deprecated-models)) |
| `replacedBy` | A deprecated model's replacement |
| `source` | Where the alias comes from: `catalog` (a model craze ships, your overrides of its other keys included), `account` (one an account's own list brought that craze ships no entry for: every ChatGPT plan model, an Anthropic model the account lists that craze does not ship), or `user` (your own `models.toml` alias, and any shipped or listed alias your `models.toml` points at another `provider` or `wire_model`, which is then your model) |
| `efforts` | Its effort levels, in order; `[]` is no effort control: pass no `--effort` |
| `defaultEffort` | The effort a session starts at with no `--effort`; `""` for none |
| `fast` | Whether it has a fast variant: `false` on every native model, so `--fast` is [refused under `--wait`](#model-checks) |
| `vision` | Whether it takes images |
| `contextWindow` | Its window in tokens; `0` when unknown |
| `defaultContext` | The context a session works within when that is smaller than the window ([context default](configuration.md#native-context-default)); `0` for the whole window |
| `state` | This machine's: `funded` — a key or sign-in funds it, judged with no network call, so it is `true` as soon as `craze auth login <provider>` has stored a key — and `offered`, whether a picker lists it (funded, not deprecated, and not hidden by the [source order](configuration.md#one-source-per-maker)) |

| Provider key | |
|--------------|---|
| `id` | The provider's id |
| `name` | Its display name |
| `auth` | `key` (an API key) or `sign-in` (the ChatGPT plan) |
| `accountModels` | `none` (the catalog's and your files' models), `also` (the catalog's, and the account's own list's when craze has one: Anthropic), or `only` (the account's own list alone: the ChatGPT plan) |

Without `--json` it is a table, a model a row, with `FUNDED` and `OFFERED` on the
local form, then a `retired:` line a retired alias:

```text
ALIAS               PROVIDER   STATUS                                    EFFORTS                    CONTEXT            FUNDED  OFFERED
fireworks/kimi-k3   fireworks  deprecated (use fireworks/kimi-k3p1-pro)  low,medium,high,xhigh,max  1048576            yes     no
openai/gpt-6.2-sol  openai     active                                    low,medium,high,xhigh,max  272000 of 1048576  yes     yes
retired: openrouter/gpt-6.1-sol (use openrouter/gpt-sol-latest)
```

Each release publishes `craze models --shipped --json` as `models.json`, listed in
its `checksums.txt`, with `crazeVersion` the release's own version: what a
machine that pins a release can read before installing it — its `capabilities`
included, so a caller can tell before installing whether that release reports web
search.

## craze review

Run an unattended code review in a dedicated host. With no selector, Craze
uses the configured review role. A target uses its ordered fallback routes.
The final Markdown goes to stdout. Progress and route diagnostics go to stderr.

```sh
craze review --role review --changes-since main --out /tmp/review.md
craze review --target sol@6.2 --criteria adversarial --changes-since HEAD
craze review --provider native --model chatgpt/gpt-6.2-sol "Inspect the cache eviction tests"
craze review --bundle-only --changes-since main
```

| Option | Behavior |
| --- | --- |
| `--target`, `--version` | Choose a target and optional numeric version. A target can also include `@version`. |
| `--role` | Choose a single-target role. Use `craze resolve --role panel` to plan multiple seats. |
| `--provider`, `--model` | Run a provider directly with an optional model, or filter a named target by provider. |
| `--caller`, `--allow-same-provider` | Override caller detection for routing or explicitly allow an immediate-provider route. |
| `--allow-paid-fallback` | Admit eligible API-key and metered credentials, including direct provider requests. |
| `--effort`, `--timeout`, `--stall-timeout` | Override the model effort, total command time or maximum silence after submission. The default cap is the target's cap. The stall default is 10 minutes and 0 disables it. |
| `-C`, `--dir` | Select the workspace for Git and the provider. |
| `--prompt-file`, `--remove-prompt-file` | Join repeatable files in order with blank lines. Use `-` once for stdin. Positional words may accompany `--prompt-file` and are prepended before the files. Removal deletes regular input files after reading, before integrity checks. |
| `--criteria` | Select correctness, adversarial, plan or custom review criteria. Changes alone select correctness. Piped stdin can supply an additional request. |
| `--changes-since` | Freeze a commit and collect the net committed, staged, unstaged and untracked changes. Binary and large untracked content gets a summary. |
| `--keep-bundle`, `--bundle-only` | Keep a spilled diff after review or prepare a bundle without running a host. Bundle-only requires a ref and preserves the spill for the caller. |
| `--dirty-check` | Compare worktree contents, permissions, index, refs, HEAD and stash after each host stops. The default `fail` delivers the review with exit 3 on mutation. `warn` reports the changes and stops trying routes. `off` skips comparisons. |
| `--out`, `--max-message` | Atomically write the full review to a file before stdout. The stdout limit counts characters and defaults to 0 (unlimited). |
| `--json` | Emit one structured result. |

Inline diffs fit within 900 lines, 100 KiB and the remaining 512 KiB prompt
budget. Larger diffs use a private `changes.diff` with a line index. The raw
patch is limited to 5 MiB and carries a marker if truncated. Bundle-only JSON
includes `inlined`, `bundleFile`, `lines`, `bytes` and `files` with each
file's `name`, `first` and `last` line. JSON lists every indexed section in
the emitted patch. The prompt lists the first 300 and counts the rest. To hand inline content to a reviewer,
use the Markdown output. If shutdown cannot be verified, Craze retains a
spilled patch and prints its path to stderr. An open input pipe waits for
EOF when no prompt file or positional words were supplied.

Craze attempts a fallback after a start refusal or a qualifying provider
failure if the previous host and its children have stopped, the worktree
check passed and at least 45 seconds remain. When a failed attempt proves
account- or plan-level quota exhaustion on a verified billing pool (for example
`usageLimitExceeded`, `apiKeySpendLimitExceeded`, `insufficient_quota`,
`credit_balance_exhausted`, `project_spend_limit_exceeded`,
`organization_spend_limit_exceeded`, `organization_usage_limit_exceeded`,
`billing_error`, `subscription_sharing_usage_limit_exceeded`, or
HTTP `402`), Craze skips remaining routes in the same quota pool for the rest
of that `craze review` invocation without launching them, prints `craze review:
skipped <target> <provider> quota_pool_exhausted` on stderr, and records each
runtime skip in `skipped`. Per-session limits (`sessionBudgetExceeded`),
transient rate limits (`rateLimitExceeded`), unverified provisional Codex
startup failures, and `auth` refusals do not poison a pool; separate API-key
pools (`codex` vs native `openai`) and custom native endpoints never
cross-suppress. The `chatgpt_subscription` pool covers both `codex`
subscription routes (`sol` and `astra`) and native `chatgpt/*` routes under the
assumption that both sign-ins use the same ChatGPT account. Quota-pool state is
kept strictly in memory for a single invocation (no on-disk cooldown).

The result records `schema`, `status`, `message`, the selected `route`,
`attempts`, and (when runtime quota-pool skipping fires) `skipped` (omitted
when empty; offline preflight skips stay on stderr). Each attempt records its
route, `effectiveModel`, `effectiveEffort` when reported, `durationMs`, and a
sanitized `error`, `kind` or `reason` on failure. `outPath` and `bundleFile`
identify retained files. `dirtyFiles` also names changed Git metadata.
`incompleteCheck` indicates bounded checks on large or numerous files.
Integrity checks require a Git worktree. Submodule bundles show gitlink
changes. The integrity check also scans submodule worktree files within the
same bounds and excludes their private Git metadata. It reports changes and
leaves them on disk.

On Linux the standalone CLI adopts orphaned provider descendants and waits
for the kernel to confirm the last child exited. On macOS it checks process
groups, observed descendants and original parent generations. A newly
orphaned process of uncertain origin can prevent verification. Work started independently by an external service manager has
no parent link to the review host. An unverified stop returns exit 1 before
output or fallback.

A signal or cap during shutdown or the final integrity check preserves the
settled attempt in `attempts` and delivers its text. The command reports
`cancelled` or `timed_out` with `stopping`. If a reconnect recovers only a
tail, `messageCut` flags it and `dirtyFiles` still identifies changes.
An explicit `--max-message` also sets `messageCut` when it shortens JSON
output. The full completed message is saved with `--out`.
Partial text from a failed or cancelled turn is available in JSON.
Only a completed attempt can supply Markdown stdout or replace an existing
`--out` file. A cap or signal also interrupts a blocked stdout pipe after
Craze has saved the full review. When stderr is an unread pipe, progress
and exit diagnostics use the space available, including with `2>&1`.
A blocked JSON infrastructure error waits within the command budget. An
unverified final workspace check retains its failure when a deadline or
signal arrives during inspection.
`outPath` appears only after Craze saves a complete nonempty message.

Codex review attempts report the billing class from the running host. With
paid fallback enabled, an unverified endpoint can report `unknown` with
`provisional: true`. A startup refusal retains the preflight classification.

The built-in review role tries Sol, Astra, Opus, then Neon — ordering stronger
containment ahead of Antigravity while keeping Neon available as a fallback
and in panels. A Codex caller skips both OpenAI targets (`sol` and `astra`),
selects Claude Opus first, and falls back to Neon only if Opus is unavailable
or fails. On Antigravity 1.5.18, both
`agy acp` under `--no-force` and `agy acp --sandbox` allowed editing and shell
writes. A stock launch also wrote outside the worktree. The Git integrity
check covers the selected worktree. Select `--target opus` or `--target sol`
to avoid Antigravity fallback altogether.

| Exit | Meaning |
| --- | --- |
| 0 | Completed with review text, or prepared a bundle. |
| 1 | Pre-execution or infrastructure failure, including an empty route ladder. |
| 2 | Invalid usage, configuration, prompt or Git ref, or self-delegation refusal. |
| 3 | Failed or cancelled, including a stalled or empty response and a dirty worktree. |
| 4 | The provider needs input. The host was stopped. |
| 5 | The command-wide deadline expired. |

## craze resolve

Show which provider and model can serve a target, with the eligible fallbacks
in order and a reason for each skipped route. Runs entirely offline. Bare
`craze resolve` shows every configured target. For example:

```shell
craze resolve --target sol@6.1
craze resolve --role panel --json
```

Use `--target` with an optional numeric `@version` suffix or a separate
`--version`. Moving Claude aliases and unpinned OpenRouter latest aliases
report a null version. Use `--role` to resolve a named role. The shipped
review and adversarial-review roles exclude the caller's model family and
flatten eligible routes across the remaining candidates in order, so runtime
fallback can step within a target and across candidates without crossing onto
paid routes. Panel resolves each seat independently, labeling a supported
same-family seat `native_subagent`. The caller must configure the model,
effort and permissions of that sub-agent.

`--caller` overrides automatic maker detection: one of `grok`, `claude`,
`antigravity`, `codex` and `native`. The retired `cursor` there, on `craze
resolve` or `craze review`, is a usage error, exit 2, with the note: `craze:
caller provider "cursor" is retired; Cursor's models now run on grok:
--provider grok --model composer-2.5`.
Normally Craze takes the union of CRAZE_SESSION_PROVIDER, CLAUDECODE=1,
GROK_AGENT=1 (exactly `1`), ANTIGRAVITY_AGENT and CODEX_THREAD_ID for roles;
CURSOR_AGENT is not read. A route in `config.toml` that names the retired
`cursor` makes routing fail closed, exit 2, naming the route: `craze: target
"sol" route provider "cursor" is retired; Cursor's models now run on grok:
--provider grok --model composer-2.5` ([Cross-provider
routing](configuration.md#cross-provider-routing)). A known immediate caller skips its own provider
unless `--allow-same-provider` is set. `--effort` overrides the target default;
it is one of `none`, `minimal`, `low`, `medium`, `high`, `xhigh` and `max`,
lowest first. When the route's model has a known effort catalog, an
unsupported level is adjusted to it with a warning: the closest one at or
below the request, stopping above `none`, else the first non-`none` level the
model advertises (`none` itself only when it is all the model lists). An
adjustment never lands on `none` unless `none` was requested. A route whose
model has no known catalog (grok's, for one) is not adjusted: the level is
matched when the session starts. `--allow-paid-fallback` admits eligible
API-key and metered routes.

`--json` returns a versioned document. Its `schema` is 1. The `caller` has
`providers` and an optional `immediate` provider. The `kind` selects an
overview with `targets`, a panel with `seats`, or an individual selection with
`routes`. Results name the `target`, `effort`, `capSeconds`, `status` and
panel `mode` as applicable. Routes carry `provider`, `model`, `version`,
`billing`, `provisional` and an optional `note`. The first eligible route
wins. A route's `billing` is its declaration (metered when it declares
none), which the offline probe can only mark as paid, never relax: an
inferred `api_key` replaces a declared `subscription`, so the route needs
`--allow-paid-fallback` (or `routing.allow_paid_fallback = true`), and nothing the probe sees turns a declared
`api_key` or `metered` route into a subscription. A grok route is inferred
`api_key` whenever `CURSOR_API_KEY` is set: the unified grok build reads it at
start and uses it ahead of any stored sign-in, so it pays whatever grok has
stored. With `XAI_API_KEY` (or `GROK_CODE_XAI_API_KEY`) set, a grok route is
inferred `api_key` only when grok is confirmed to have no stored sign-in:
`GROK_AUTH` (a login in the environment) is unset, and the file grok reads its
sign-in from — the one `GROK_AUTH_PATH` names when it is set, else `auth.json`
in grok's home (`GROK_HOME`, else `~/.grok`) — does not exist. A relative
`GROK_AUTH_PATH` or `GROK_HOME` is read from the directory the agent runs in,
`craze review`'s `-C` or else the working directory. A stored grok sign-in is
what grok uses over an xAI key (unlike `CURSOR_API_KEY`), so with one, or when
the file cannot be checked, an xAI key infers nothing and the route keeps the
billing it declares. Inspect `warnings` for effort changes and `skipped` for each `reason`.

| Reason | Meaning |
| --- | --- |
| `paid_blocked` | The credential class requires explicit paid fallback. |
| `held_env_key` | The native source guard holds this model, including an environment-only key. |
| `overage_hold` | Claude's machine-wide overage guard refuses a start. |
| `not_signed_in` | Native has no plan-enabled ChatGPT sign-in. |
| `binary_missing` | The agent or companion binary cannot run in this environment. |
| `unfunded` | The native route has no usable funding or its model table cannot load. |
| `model_unavailable` | The requested model is absent from the local catalog or current account list. |
| `chatgpt_list_uncached` | A signed-in account's list needs a refresh. This provisional route stays eligible. |
| `no_version_template` | The route cannot honor a version pin. |
| `same_maker` | The role excludes an active caller's maker. |
| `self_delegation` | The route uses the immediate caller's provider. |
| `quota_pool_exhausted` | Runtime `craze review` only (never emitted offline by `craze resolve`): an earlier attempt in the same run proved account-level quota exhaustion on this route's billing pool. |

Exit 0 means a target is eligible, an overview has at least one eligible
target, or every panel seat resolved. Exit 1 means a selection lacks an
eligible route. A partial panel still prints every seat. Exit 2 reports
invalid flags, malformed routing configuration or a self-delegation refusal.

An explicitly empty routing selector is a usage error. When the immediate
caller has no eligible non-self route for a target, resolve still prints the
route diagnostics, including an empty `routes` array in JSON, and exits 2. A fresh native ChatGPT account list must
include the wire model even when a local alias names it. Antigravity Neon
and Hydrogen accept effort levels up to `xhigh`. The adapter’s Claude Opus and Sonnet 5.5 routes accept up to `high`.

## craze skill

See which skills craze's own agent finds, and install, check or remove craze's
bundled agent skill. Bare `craze skill` prints help; an unknown subcommand exits 2 without
echoing the argument.

## craze skill list

List the skills and commands a native session started in this directory would
have, with each one's state, its folder, and what decided the state. It reads
the disk the way a session does and starts nothing. The folders are in [Native
skills](configuration.md#native-skills), and the states are set in
[`[skills.overrides]`](configuration.md#skill-switches-skillsoverrides). The
other providers' agents find their own skills, which this does not show.

```bash
craze skill list
craze skill list -C ~/src/app
craze skill list --json
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--dir`, `-C` | the current directory | The directory to list for |
| `--json` | `false` | Print one JSON object |

After the table come the folders craze looked in, the files it passed over and
why, the skills that only Claude Code's own folders hold (craze does not read
those), and the names in `[skills.overrides]` that match nothing here.

With `--json`, stdout is one object. Every list in it is present, and empty
rather than `null`:

| Key | Holds |
|-----|-------|
| `schema` | `1`. New keys and values may appear under the same number |
| `provider` | `native` |
| `workspace` | The directory listed for, absolute |
| `config` | `path` of the `config.toml` read; `disabled`, which of `skills`, `commands` and `plugins` [`[compat.claude]`](configuration.md#claude-content-compatclaude) turns off; `problems`, a line for each setting craze could not use |
| `folders` | Every place craze looked, in order: `path`, `kind` (`skills`, `commands`, or `plugin` for an enabled plugin's directory), `source` (`project`, `user`, or the plugin's id), `store` (`craze` for craze alone, `agents` for the cross-agent folder, `claude` for Claude Code's) and `status` (`read`; `missing`; `symlink` for a project's folder that is a link, which craze does not follow; `unusable` for a file, or a link of your own that leads nowhere; or `no-access`) |
| `skills` | One object for each skill or command, below |
| `skipped` | Files found and not used: `path`, `folder`, `reason` and, for the first two reasons, `by`, the file used instead. `reason` is `shadowed` (another of that name came first), `same-file` (reached already by another path), `unusable` (its name or contents), `unreadable` (a link, too large, or no permission), `symlink` (a link in a project's folder), `file-limit`, or `plugin-id` (a whole plugin, whose id craze cannot use) |
| `notRead` | The `SKILL.md` files that only Claude Code's folders hold |
| `unmatched` | The names in `[skills.overrides]` that match nothing here |
| `notes` | A line for each skill that is shown nowhere because its name or path holds a provider key |

Each of `skills` has:

| Key | Holds |
|-----|-------|
| `id` | Its full name, `<source>:<name>`, which names it alone in `[skills.overrides]` |
| `command` | What you type for it, such as `/deploy`; absent when typing does nothing |
| `name`, `kind`, `source` | Its name, `skill` or `command`, and `project`, `user` or the plugin's id |
| `description` | Its description, when it has one |
| `path`, `folder` | Its file, and the `path` of the one of `folders` it was found in. A linked skill's file is where the link leads |
| `state` | `auto`, `manual`, `off`, or `model-only` for a skill whose file hides it from the menu: the setting and the file's own frontmatter together |
| `decidedBy` | What made the state so: `by` (`config` or `skill`) and `key`, the name in the table or the frontmatter key. Absent when nothing did |
| `listed`, `described` | Whether the model is told of it, and whether with its description. A description over the size the prompt allows is left out, and so is a skill that has none |

Exit codes: `0` on success, `1` on a failure to write, `2` on invalid flags or
a directory that does not exist.

## craze skill set

Set one skill or command's state for new native sessions, in
[`[skills.overrides]`](configuration.md#skill-switches-skillsoverrides) in
`config.toml`.

```bash
craze skill set deploy manual        # only when you type /deploy
craze skill set craze:craze off      # one skill of a plugin
craze skill set deploy auto          # back to normal
```

The state is `auto`, `manual` or `off`. A bare name covers this project's skill
and your own; `project:<name>`, `user:<name>` and `<plugin>:<name>` cover one.
`auto` takes the name's line out of the table, and writes `"auto"` only for a
full name whose bare name is set to something else.

| Flag | Default | Meaning |
|------|---------|---------|
| `--dry-run` | `false` | Say what would change and write nothing |
| `--dir`, `-C` | the current directory | Where to look for what the name covers. The setting itself applies everywhere |
| `--json` | `false` | Print one JSON object |

Only the lines involved change: your comments and the order of the file stay,
and a `config.toml` that is a symlink stays one. craze refuses, with exit 1 and
the file as it was, when the file is not valid TOML or when the table is written
in a way it cannot edit line by line (an inline table or dotted keys). A name
that matches nothing here is saved all the same, with a note, since the skill may
belong to another project. A bare name that only a plugin's skill has here is
refused with exit 2, and the message gives the full name to use.

With `--json`, stdout is one object with `schema`, `name`, `state`, `previous`
(what the name's own line said, absent when it had none), `changed`, `dryRun`,
`config` (the file's path), `matches` (`id` and resulting `state` of each skill
the name covers here) and `notes`.

Exit codes: `0` on success, also when there was nothing to change, `1` when the
file cannot be changed, `2` on invalid flags or arguments.

## craze skill install

Install or refresh craze's bundled skill in the canonical Agent Skills store
(`~/.agents/skills/craze/`) and create a per-skill symlink for Claude Code at
`~/.claude/skills/craze`. Run it again after upgrading craze to refresh the
files.

```bash
craze skill install
craze skill install --no-claude
craze skill install --project
craze skill install --project --claude
craze skill install --json
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--no-claude` | `false` | Skip creating the `.claude/skills/craze` symlink for the selected install scope without changing the canonical `.agents/skills/craze/` destination (`~/.agents/skills/craze/` for user scope, `./.agents/skills/craze/` with `--project`). Use this if you already enable the Craze Claude Code plugin to avoid duplicate `/craze` and `/craze:craze` entries. |
| `--project` | `false` | Install into `./.agents/skills/craze/` in the current directory instead of `$HOME`. Skips creating `./.claude/skills/craze` unless `--claude` is also passed. |
| `--claude` | `false` | Also create the `.claude/skills/craze` symlink (default for user scope; opt-in for `--project`). Cannot be combined with `--no-claude`. |
| `--force` | `false` | Replace an existing unmanaged directory, regular file, or foreign/dangling symlink at the destination. |
| `--json` | `false` | Print one JSON object describing the install (or a structured error object on stdout alongside the stderr line on exit 1 or 2). |

When `~/.claude/skills/craze` already exists as an unmanaged directory, regular
file, or symlink pointing elsewhere, `craze skill install` refuses (exit 1)
without modifying disk and suggests `--force`. Unmanaged extra files inside
`~/.agents/skills/craze/` are protected the same way. If `~/.claude` is a
dotfiles symlink, the relative link target is computed from physical parent
directories so it never dangles. If `~/.claude/skills` and `~/.agents/skills`
alias the same directory, the command refuses and suggests `--no-claude`.

With `--json`, stdout is one object with `skill`, `version`, `scope` (`user` or
`project`), `status` (`installed`, `updated`, or `unchanged`), `dir`, `files`,
and, when the invocation requests a Claude symlink (default user scope, or
`--project --claude`), `link` and `target`. If the Craze Claude
Code plugin is also enabled in `~/.claude/settings.json` during a user-scope
install with a Claude symlink, `note` (and a stderr note in human mode) points
out `--no-claude`.

The copy's `.craze-managed` marker names the craze version that wrote it and
holds a SHA-256 of the files beside it, which [`craze skill
status`](#craze-skill-status) compares them with.

Exit codes: `0` on success, `1` on conflict or filesystem failure, `2` on
invalid flags or arguments.

## craze skill status

Say whether craze's bundled skill is installed, which version wrote it, and
whether it was edited or is outdated. It looks where
[`craze skill install`](#craze-skill-install) writes, and changes nothing.

```bash
craze skill status
craze skill status --project
craze skill status --json
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--project` | `false` | Look in the current directory instead of `$HOME`. |
| `--json` | `false` | Print one JSON object describing what is installed (or the error object). |

With `--json`, stdout is the object that every CLI with a skill prints, so
another program can read them all the same way:

| Key | Meaning |
|-----|---------|
| `cli`, `version` | `craze`, and this craze's version |
| `scope` | `user` or `project` |
| `skills` | One object, below |
| `update` | The command that brings the copy up to date, as an array. It keeps the scope, and for an installed copy it leaves the Claude Code link as it is, made or not |
| `remove` | The command that removes the copy, as an array |

Its one object in `skills` has:

| Key | Meaning |
|-----|---------|
| `skill` | `craze` |
| `state` | `managed` (it has craze's marker), `missing`, or `unmanaged` (something else is there) |
| `dir` | Where the skill is, or would be |
| `link` | The Claude Code link, when it leads to `dir` |
| `installed_version` | The version that wrote the copy. Only when managed, as are the next two |
| `edited` | Whether the files differ from what was written. `null` when the marker is from before the SHA-256 and the files differ from this version's, because nothing shows whose change that is |
| `outdated` | Whether this craze ships other files than were written, or, without the SHA-256, than are there. A new version with the same files is not outdated |

Exit codes: `0` whatever it finds, `1` when it cannot look, `2` on invalid
flags or arguments.

## craze skill uninstall

Remove the copy that `craze skill install` wrote, and the Claude Code link that
leads to it or to where it was. A link that leads anywhere else stays, and so
do your other skills.

```bash
craze skill uninstall
craze skill uninstall --project
craze skill uninstall --force
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--project` | `false` | Remove it from the current directory instead of `$HOME`. |
| `--force` | `false` | Remove the copy even if it was edited, or may have been, or holds files that can't be read. |
| `--json` | `false` | Print one JSON object describing what was removed (or the error object). |

It never removes a copy that craze did not write, even with `--force`. The copy
and the link are checked before anything changes, moved out of the folders
agents read, and checked again before they are deleted. A failure on the way
puts both back. What can't go back, because something else took its place,
stays where it was moved to, and the error says where. Without `--force` only
what the last check found is deleted, so a file that another program adds after
it stays, and `note` says where.

With `--json`, stdout has `cli`, `version`, `scope` and `skills`, whose one
object has `skill`, `status` (`removed`, or `absent` when there was nothing),
`dir`, and `link` when a link was removed. `note` names anything that could not
be deleted after the move.

Exit codes: `0` when it is gone, also when it was never there, `1` on a refusal
or a filesystem failure, `2` on invalid flags or arguments.

## craze version

Print the craze version and exit.

```bash
./bin/craze version
```

## craze completion

```bash
craze completion bash|zsh|fish|powershell
```

Prints a shell completion script for craze, generated by cobra, the command
library craze is built on. Load it the way your shell loads any completion
script; `craze completion <shell> --help` says how for that shell. `craze help
[command]` is the same text as `craze [command] --help`.

## Exit codes

| Code | When |
|------|------|
| 0 | Session started; quitting after a usable session, including an error *during* the session; also `Esc` on the `--resume` picker (no session was ever started) |
| 1 | Session never started (no login, agent would not come up — a binary that is missing says `agent binary not found: grok is not on PATH; install it, or set [agents].grok in <config>` — or a load the agent refused), a runtime failure, or nothing to `--continue`/`--resume` — no matching session, or a session index craze could not read |
| 2 | Usage error: an unknown or malformed flag, a stray argument, an unknown command or provider or theme, a flag value or combination craze refuses (`--ask` with `--plan`, `--continue` with `--resume`), missing prompt text, or a non-tty TUI. The non-tty refusal is checked before `--continue`/`--resume` are considered. `craze bridge` is the exception: it exits 1 for every failure, usage errors included |

With `--json` in the line, a usage error also prints [one object](#usage-errors-under-json) on stdout. A usage error never echoes what was typed (a mistyped word may be a pasted key): `craze: unknown command; see craze --help` (with `(did you mean "ps"?)` when a command name is close), `craze ps: takes no arguments; see craze ps --help`, `craze prompt: unknown or malformed flag; see craze prompt --help`. A flag with an invalid value keeps its own message.

`craze frame` uses 2 for a bad key script and 3 for a wait timeout; that
command is hidden. See [Testing](../development/testing.md#craze-frame).

### Waiting commands

[`craze wait`](#craze-wait), [`craze new --wait`](#craze-new-wait) and
[`craze send --wait`](#craze-send) exit with their result's status, so a
script can branch on the code alone:

| Code | Status | When |
|------|--------|------|
| 0 | `completed`, `idle` | The turn ended `end_turn` with no error; `wait` on a session that has had no turn |
| 1 | — | craze failed ([kinds](#failure-kinds)): no such session, the session has ended, unreachable, a lost connection or an ending not observed (with the handle), the session ending while it waited, a cancel not confirmed after a signal; for `new --wait` and `send`, a session that could not start or load, `--timeout` before the prompt was sent, a prompt whose answer was lost (`the prompt may not have reached it`, never sent again), and for `send` a prompt over 32 KiB the busy session refused (kind `prompt`, nothing queued) |
| 2 | — | Usage error — for `new --wait` and `send`, no prompt, two prompts, an empty one or one over 512 KiB too |
| 3 | `failed`, `cancelled`, `dropped` | The turn ended without completing; the queued prompt was removed before it ran; a `new --wait` or `send --wait` interrupted before its prompt was sent |
| 4 | `needs_input` | An ask is open that nothing here answers |
| 5 | `running` | `--timeout` passed; the turn goes on (`craze wait <id> --from <handle>` follows it) |

`craze cancel` and `craze stop` exit 0 when they did what they say —
`nothing to cancel` and `craze stop` on a session that has ended included — 1 on a
failure, and 2 for a usage error. [`--json`](#craze-stop) names each outcome.
