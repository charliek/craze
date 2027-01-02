# Upgrading

Eleven sections: [since v0.7.0](#since-v070), unreleased;
[since v0.6.1](#since-v061), v0.7.0's;
[since v0.6.0](#since-v060), v0.6.1's;
[since v0.5.0](#since-v050), v0.6.0's;
[since v0.4.1](#since-v041), v0.5.0's;
[since v0.4.0](#since-v040), v0.4.1's;
[since v0.3.0](#since-v030), v0.4.0's; [since v0.2.0](#since-v020), the fifth release's; [since v0.1.1](#since-v011), the third release's; [since
v0.1.0](#since-v010), the second release's; and [from v0.0.1](#from-v001), the
first release's. Whatever the version, [upgrading
while sessions run](#upgrading-while-sessions-run) says what an upgrade does
to the hub and the sessions already running.

## Upgrading while sessions run

Sessions run on through an upgrade: each keeps the craze it started with, and
so does the per-machine [hub](#the-hub) until it exits by itself. What a hub
from before the upgrade can still do depends on how the upgrade replaces
craze:

- **macOS (Homebrew) and apt: nothing to do.** The new craze takes the old
  one's place at the same path, so the old hub starts the new craze's
  sessions.
- **Linuxbrew, or any install that removes the old binary:** a hub from before
  this release cannot start sessions after the upgrade — the craze it runs
  them with is gone. `craze new` says the session host cannot be started and
  names that hub's pid: `the session host cannot be started; the hub (pid
  <pid>) runs craze <old> and this is craze <new>: if craze was upgraded, stop
  that hub with kill <pid> (no session ends) and run this again`. `kill` it:
  every session runs on, and the next command that needs a hub (`craze ps`, `craze
  new`, the TUI's session list) starts the new craze's.
- **From this release on, the hub says so itself** — `this hub's craze
  (<path>) was replaced by an upgrade: stop this hub with kill <pid> (no
  session ends) and run this again` — and goes on serving its clients and the
  sessions it lists until you stop it. A TUI left running from before the
  upgrade cannot start a session either, and says `craze was upgraded or
  removed since this craze started (<path> is gone): quit and start craze
  again`.

A running hub too old for what a command needs (`craze new --title` against a
hub from before titles) now ends its refusal with the same way out: `this hub
(craze <v>) cannot …; it exits once no session runs and no client is
connected, or stop it now with kill <pid> (no session ends)`, where it used to
end `it exits when idle`.

## Since v0.7.0

### Native sessions no longer read Claude's skill folders

A native session reads skills from `.craze/skills` and `.agents/skills`, in the
project and in your home directory ([Native
skills](../reference/configuration.md#native-skills)). It no longer reads
`.claude/skills` or `~/.claude/skills`.

- **A skill that is only in a Claude folder stops appearing in native
  sessions.** To keep it, move it into `.agents/skills`, where other agents
  find it too, or into `.craze/skills` for craze alone. Under your home
  directory a link works as well:
  `mkdir -p ~/.craze/skills && ln -s ~/.claude/skills/<name> ~/.craze/skills/<name>`. [`craze skill
  list`](../reference/cli.md#craze-skill-list) names the skills that only
  Claude's folders hold.
- Your own skills are read one folder deep: `~/.agents/skills/<name>/SKILL.md`,
  not `~/.agents/skills/<topic>/<name>/SKILL.md`. craze used to walk
  `~/.claude/skills` deeper than that.
- When `~/.craze/skills` and `~/.agents/skills` hold different skills of one
  name, `~/.craze/skills` wins, as `~/.claude/skills` used to.
- Skills from plugins enabled in Claude Code, `.claude/commands`, rules,
  personas and `CLAUDE.md` are read as before. `[compat.claude] skills = false`
  still turns off all of the project's and your own skills.
- Sessions on grok, claude, antigravity and codex are unaffected.

### A native step cancelled while its tools run

craze's native agent is built on Fantasy v0.48.4 (it was v0.45.0), which ends a
cancelled step at once when it is cancelled while that step's tools run, rather
than finishing the step first. Nothing about the step is lost, and two things
read differently:

- **The step's usage is reported.** The model's request was billed when its
  answer finished streaming, before its tools ran: that usage is now on the
  interrupted step in the transcript (the session's spend counts it), and a
  `craze wait` or `craze cancel` of a native turn stopped in its first step has
  that `usage` (it had none). The same holds for a cancel that lands just after
  a text-only answer finished streaming.
- **A steer the cut step answered is kept.** A steer sent into that step's
  request was read by the model, and its tools may have acted on it: it is
  written ahead of the interrupted step, as a finished step's is, and no longer
  comes back as unanswered to be sent again. A steer whose step was cut off
  before its answer finished streaming still comes back.
- **What to do:** nothing.

## Since v0.6.1

### GPT-6.3 Astra is the Astra model

- **The ChatGPT plan lists GPT-6.3 Astra** (`chatgpt/gpt-6.3-astra`).
  ChatGPT names it only to a client of version 0.177.1 or newer, so craze now
  asks for its list as 0.177.1 (it was 0.166.0). A session on it starts at
  `high` effort (ChatGPT's own default is `medium`); its efforts are `low` to
  `max`, as GPT-6.2 Astra's. The cached list is fetched again the first time it
  is needed, and a `--model chatgpt/gpt-6.3-astra` the old list lacks fetches
  it at once rather than failing as an unknown model.
- **The plugin's `craze:astra` preset** runs `chatgpt/gpt-6.3-astra` (it ran
  `chatgpt/gpt-6.2-astra`) and needs this release: an older craze answers it
  `unknown model`.
- **The `astra` routing target** of `craze resolve` and `craze review` is at
  version `6.3` (it was `6.2`): its routes are `codex` / `gpt-6.3-astra`,
  native `chatgpt/gpt-6.3-astra`, native `openai/gpt-6.3-astra` and
  `openrouter/gpt-astra-latest`. `--target astra@6.2` still reaches GPT-6.2
  Astra. `sol` stays at `6.2`.
- **On an OpenAI API key**, `openai/gpt-6.3-astra` is new, at GPT-6.2 Astra's
  prices ($8 / $40 per million tokens, cached $0.40) and starting at `high`.
  `openai/gpt-6.2-astra` is
  [deprecated](../reference/configuration.md#deprecated-models) in its favour,
  and `openai/gpt-6-astra`, deprecated since v0.3.0, now names
  `openai/gpt-6.3-astra` as its replacement. A deprecated model still runs by
  name, a pin or the model memory, with a warning naming the replacement, but
  no picker offers it.
- **On OpenRouter**, `openrouter/gpt-astra-latest` now answers as GPT-6.3
  Astra, at the same prices; nothing changes in craze.
- **What to do:** nothing, unless you pinned `openai/gpt-6.2-astra`
  (`default_model`, a `[subagents]` model or tier, a persona's `model:`) or
  name it in a script: move it to `openai/gpt-6.3-astra` before a later
  release retires it.

### Built-in opt-in `grok` routing target

`craze resolve` and `craze review` now ship a built-in `grok` target (`maker =
"xai"`, `effort = "high"`, `cap = "20m"`, `version = "4.7"`, route `grok` /
`grok-4.7`, `version_template = "grok-{v}"`, `billing = "subscription"`). It is
strictly opt-in: the default `review`, `adversarial-review` and `panel` roles
are unchanged. Use `--target grok` (or `--target grok@4.6`), or opt in via
`config.toml` (array fields replace the default list):

```toml
[roles.panel]
seats = ["opus", "neon", "sol", "grok"]
```

From a `grok` caller (`GROK_AGENT=1` or `CRAZE_SESSION_PROVIDER=grok`), roles
skip `grok` with `same_maker` and custom panels resolve a `grok` seat as
`native_subagent`. When `grok` is the detected immediate caller (for example
`CRAZE_SESSION_PROVIDER=grok`, or `GROK_AGENT=1` with no other provider marker
set), `--target grok` refuses with `self_delegation` (exit `2`) unless
`--allow-same-provider` is passed.

If your `config.toml` already defines a custom `[targets.grok]` stanza, omitted
fields now inherit the built-in defaults (including `version = "4.7"`, which
expands any route `version_template` unless `version = ""` or another version is
set). A legacy custom stanza with `maker = "grok"` continues to match a `grok`
caller for `same_maker` and panel `native_subagent`; switching it to `maker =
"xai"` (or removing the custom stanza) aligns with the built-in default.

### Per-run quota-pool skipping in `craze review`

When an attempt during `craze review` fails with verified account- or
plan-level quota exhaustion (for example Codex `usageLimitExceeded` on a
confirmed subscription account, or `insufficient_quota` / `billing_error` /
HTTP `402`), `craze review` now skips remaining sibling routes that share the
same billing pool for the rest of that run, logging `quota_pool_exhausted` on
stderr and recording the skipped routes in `--json`'s `skipped` field (omitted
when empty). For example, `craze review --target sol` fast-fails with exit `3`
instead of trying `native/chatgpt/gpt-6.2-sol`, and `craze review --role
review` jumps straight from `sol` to `opus`/`neon` on `attempt 2`. Skipping is
strictly in-memory per invocation (no cooldown files on disk), never triggers
on `sessionBudgetExceeded`, transient `rateLimitExceeded`, `auth` refusals, or
unverified Codex startup errors, keeps `codex` API keys and native `openai`
API keys in separate pools, and leaves custom native endpoints unpooled (they
do not participate in pool skipping). Codex turn errors carrying HTTP `402` now
also classify as `quota` (previously `agent`) across Codex sessions, making
them eligible for fallback and quota-pool skipping in `craze review`.

### grok on the unified build

Cursor's installer now switches `cursor-agent`, `agent` and `grok` to one
binary, the unified grok build (`grok --version` ends `[unified]`), which signs
in through cursor.com and lists every model Cursor did beside grok's own. The
grok provider now drives that build's controls:

- **Fast mode.** grok has the fast toggle now. The unified build advertises a
  per-model `fast` option (named `Speed`, values `false`/`true`) only while a
  fast-capable model is selected — composer-2.5, gpt-6.2-sol, claude-opus-5-5
  and others; gemini-4-neon, kimi-k3 and the muse models have none. While it is
  there, the [model dialog](../reference/tui.md#model-dialog) shows a `fast`
  tab, the status row shows `fast` when it is on, and the session list's
  `/fast` and `craze --fast`/`--no-fast` set it at start. `--fast` is matched
  against the model `--model` moves to, so `craze new --provider grok --model
  gpt-6.2-sol --fast` starts with fast on even when grok's own default model
  has no fast setting; `--fast` on a model without one is skipped with the
  usual diagnostic. Before, grok never showed or set fast.
- **Effort `none`.** The session list's `/effort` offers `none` (after
  `default`), and routing's target `effort` and `craze resolve --effort` now
  also take `none`, beside `minimal` and `low` … `max` (which they took
  before). `none` runs a model that lists it (grok's GPT models:
  gpt-6-sol, gpt-5.5, …) without reasoning. The journal's `effort_unmatched`
  `reason` keeps spelling "no level matched" as `none`: that is the reason, not
  the effort. Routing never adjusts another level down to `none`: a requested
  effort the model lacks goes to the closest level at or below it above
  `none`, else the model's first non-`none` level.
- **Model order.** grok's model list — the model dialog and the session list's
  `/model` — keeps the agent's own order after the current model, instead of
  putting grok-named models first and sorting the rest by name. Every other
  provider's order is unchanged.
- **Sign-in order.** When grok has a stored sign-in — a login in `GROK_AUTH`,
  or the file grok reads its sign-in from: the one `GROK_AUTH_PATH` names when
  it is set, else `auth.json` in grok's home (`GROK_HOME`, else `~/.grok`) —
  craze authenticates with `cached_token` first, as grok itself prefers a
  stored sign-in; without one (or when craze cannot check), `XAI_API_KEY` (or
  `GROK_CODE_XAI_API_KEY`) still goes first where the build offers
  `xai.api_key` (grok 1.0.x; the unified build offers only `cached_token` and
  an interactive cursor.com sign-in craze never picks).
  Before, an exported key always went first.
- **Billing.** `craze resolve` (and `craze review`'s routing) infers `api_key`
  for a grok route when `CURSOR_API_KEY` is exported, whatever grok has
  stored: the unified build reads it at start and uses it ahead of the account
  signed in. For `XAI_API_KEY` (or `GROK_CODE_XAI_API_KEY`) it infers
  `api_key` only when grok is confirmed to have no stored sign-in: `GROK_AUTH`
  unset, and no file where grok reads one (`GROK_AUTH_PATH`'s, else the
  home's `auth.json`; a relative `GROK_AUTH_PATH` or `GROK_HOME` is read from
  `craze review -C`'s workspace). With a stored sign-in, or a file it cannot
  check, an xAI key infers nothing and the route keeps the billing it
  declares. The inference only marks a route as paid: it can replace a
  declared `subscription`, never relax a declared `api_key`. Before, any
  exported xAI key made every grok route `api_key`, and `CURSOR_API_KEY` made
  every cursor route `api_key`.

### The cursor provider is gone

The unified build took `cursor-agent`'s place, and craze's `cursor` provider,
which spoke the old standalone `cursor-agent`'s dialect, could no longer start
a session there (`agent: no supported auth method`). craze no longer has it:
it is not listed by `craze providers`, offered by the picker or `/provider`,
named in `--help` or accepted as a provider id. **grok is the default
provider** in its place, and Cursor's models — composer-2.5 and the rest —
run on it, with effort and fast mode ([above](#grok-on-the-unified-build)).
Everywhere craze lists providers, the order is now grok, claude, antigravity,
codex, native. Nothing that names cursor breaks silently:

- **`provider = "cursor"` in `config.toml`, or `CRAZE_PROVIDER=cursor`,**
  starts grok, with a warning: `craze: provider "cursor" (config.toml) is
  retired — Cursor's models now run on grok; using grok. Set provider =
  "grok" or pick one with /provider.` Each is read where it always was.
  `CRAZE_PROVIDER=cursor` reaches the commands that resolve a launch
  provider, which print the line with `(CRAZE_PROVIDER)` in it: `craze
  prompt` and `craze providers` on stderr (`craze providers --hub`, which
  asks the hub, never reads it), a `craze serve` with its diagnostics, and
  the TUI, whose picker preselects grok, on stderr once it exits. The
  hub-backed creates — `craze new`, `craze new --wait` and the hub itself —
  never read the variable. `provider = "cursor"` reaches those four as well
  (when `CRAZE_PROVIDER` is unset), and `craze new` and `craze new --wait`
  without `--provider`, and a hub `session.create` that names no provider.
  `craze new` and `craze new --wait` print the line once on stderr (`craze
  new --json`'s stdout is its result alone); the hub writes it to its log once
  per start, and `sessions.createOptions` reports `grok` as its
  `defaultProvider`. craze never rewrites `config.toml` and does not save the
  fallback — nor does a new session the TUI's session list starts on it
  without a `/provider` choice — so the line comes back on every launch until
  you set `provider = "grok"` or choose a provider in the picker or with the
  session list's `/provider`, which saves it as ever.
- **Any other unknown id** in `config.toml` or `CRAZE_PROVIDER` behaves as
  before, with grok as the fallback: `craze: unknown provider "x", using
  grok`. The two paths that never fall back still do not: `craze new --wait`
  with no `--provider` exits 1, and a hub `session.create` that names no
  provider is `bad_request`.
- **`--provider cursor` is refused**, exit 2, by the TUI (even with its
  stdout redirected), `craze prompt`, `craze new` (with or without `--wait`)
  and `craze serve`: `craze: unknown
  provider "cursor" (want grok, claude, antigravity, codex, or native);
  Cursor's models now run on grok: --provider grok --model composer-2.5`. A hub
  `session.create` that names `cursor` is `bad_request`: `params.provider
  "cursor" is not a provider this craze can start; Cursor's models now run on
  grok: --provider grok --model composer-2.5`. Run `--provider grok --model
  composer-2.5`, or any other of Cursor's models, instead.
- **Sessions that ran on cursor stay in the session index but are not
  offered**: `--continue`, the `--resume` picker, the session list and `craze
  ps --saved` leave them out — `craze ps --saved` through a hub from before
  the upgrade too, which still lists them. Named by a whole id — `craze new
  --load <id>`, `craze serve --load <craze id>` or `--load cursor:<id>`,
  `craze send <craze id>`, a hub `session.reopen` — one is refused, exit 1,
  with `that session's provider "cursor" is not one this craze can resume;
  Cursor's models now run on grok: --provider grok --model composer-2.5`
  (`not_accepting`, reason `not_resumable`, on the wire). `craze new --load`
  answers so before it tries an id as the end or beginning of another
  session's, and for a session whose newest row is cursor's however it is
  named — an older grok row of it included, since a load takes the newest
  row. `craze wait` on one that has ended says `the session has ended`, with
  no `craze send … reloads it` hint. They are never moved to grok, which
  cannot load another agent's session, and never deleted: start a new grok
  session to go on with the work.
- **`[agents].cursor` in `config.toml` is ignored**, with no warning, and a
  stale `~/.cache/craze/catalogs/cursor.json` model catalog is never read.
- **Routing.** A route in `config.toml` that names `provider = "cursor"` makes
  routing fail closed — `craze resolve` and `craze review` exit 2 — with the
  route named: `target "sol" route provider "cursor" is retired; Cursor's
  models now run on grok: --provider grok --model composer-2.5`. `--caller
  cursor`, on either command, is a usage error, exit 2, with the same note
  (`caller provider "cursor" is retired; …`), and so is `craze review
  --provider cursor`: `craze review: unknown provider "cursor" (want grok,
  claude, antigravity, codex, or native); Cursor's models now run on grok: …`.
  Point the route at `grok`, with the model's id. `CURSOR_API_KEY` now marks
  a grok route `api_key`, as it marked a cursor route, since the unified build
  uses it ahead of its stored sign-in: a grok route declared `subscription`
  needs `--allow-paid-fallback` while it is exported (see Billing above).
- **`--plugin-dir` is deprecated.** It added directories to the plugin
  commands and skills craze expanded for the cursor provider. Native's own
  expansion reads Claude Code's enabled plugins, as it always has, and never
  read it, and grok, claude, antigravity and codex load their own. `craze`,
  `craze prompt` and `craze serve` still accept it, so a script that passes
  it keeps running, but it is hidden from `--help`, its value is ignored, and
  when it is given craze writes one line to stderr: `craze: --plugin-dir is deprecated and
  ignored (no provider reads it)`. A launch no longer hands it to its session
  host. It will be removed in a later release. craze no longer reads Cursor's
  plugin cache (`~/.cursor/plugins/cache`) either. Native's expansion of a
  plugin command or skill now substitutes only `${CLAUDE_PLUGIN_ROOT}` with
  the plugin's install path: a body that uses `${CURSOR_PLUGIN_ROOT}`, which
  it used to substitute too, reaches the model with it as written.
- **`GROK_AGENT=1` marks a grok caller; `CURSOR_AGENT` is not read.** grok
  sets `GROK_AGENT=1` in every shell command its agent runs, so `craze new`
  run from one now knows its caller is grok and refuses to start grok, exit 2,
  unless `--allow-same-provider` is given ([Starting your own
  provider](../reference/cli.md#starting-your-own-provider)), and `craze
  resolve` counts grok as the caller. Only exactly `1` counts: a user may
  export an agent's name there. Before, a grok agent craze had not started
  itself (one outside a craze session) set no marker craze trusted, and was
  never refused; one inside a craze session was, and still is, known by the
  `CRAZE_SESSION_PROVIDER` craze sets. `CURSOR_AGENT` used to name cursor;
  it is no longer read, since the unified build sets `GROK_AGENT` beside it
  and Cursor's editor agent may set it without being grok.
  `CRAZE_SESSION_PROVIDER` still comes first.
- **A hub from before the upgrade.** The new craze refuses `--provider cursor`
  itself, before any hub sees it. A hub still running the craze from before
  the upgrade keeps that craze's providers, though, and on `provider =
  "cursor"` a `craze new` with no `--provider` that it serves asks it for a
  cursor session (the `using grok` warning `craze new` prints is the new
  craze's reading of the file, not that hub's). Where the upgrade put the new
  craze at the old one's path (Homebrew, apt), that hub hands `--provider
  cursor` to the new craze, which refuses it, and `craze new` says the session
  host could not start, then names the hub's pid: `craze new: the session host
  could not start: unknown provider "cursor" (…); Cursor's models now run on
  grok: …; the hub (pid <pid>) runs craze <old> and this is craze <new>: if
  craze was upgraded, stop that hub with kill <pid> (no session ends) and run
  this again`. Where the upgrade removed the old binary (Linuxbrew), that hub
  starts no session at all and says so itself ([Upgrading while sessions
  run](#upgrading-while-sessions-run)). Only where the old craze is still
  installed at the hub's path, beside the new one, does that hub start
  cursor, which then fails at its sign-in, as the old provider does on the
  unified build (``agent: no supported auth method (run `agent login`)``); that
  line names no hub pid. Either way, stop that hub with `kill <pid>` (no
  session ends; `pgrep -af 'craze hub'` on Linux, `pgrep -fl 'craze hub'` on
  macOS, lists it with its binary's path), and the next command that needs a
  hub starts the new craze's.
- **Cursor sessions still running** keep running in their old host until they
  end. The new craze lists them (`craze ps`, the session list) and opens them
  under their own provider's name, but lends them nothing of grok's: they
  have only the controls their host reports (none before it answers), and
  craze scans no skill directories for their `/` menu. The session list
  opened over one starts no new session of its provider: with no `/provider`
  choice it says `a new session cannot run provider "cursor"; Cursor's models
  now run on grok: --provider grok --model composer-2.5`. Stop one with `craze
  stop` (or `Ctrl+X` in the session list) and go on in a new grok session.
- **macOS: the login-session check is gone.** It was for the standalone
  `cursor-agent`, whose sign-in sat in the login keychain, which is locked
  outside the Mac's GUI login session (over `ssh`). The unified build keeps its
  sign-in in grok's home (`~/.grok/auth.json`), so craze no longer judges the
  login session: `craze providers` (and `--hub`, the picker, `/provider` and
  `sessions.createOptions`) never mark a provider `unavailable` for it, and a
  `craze` or `craze prompt` started over `ssh` no longer says `cursor may not
  start here: …`. A detached host whose agent exits at its start, outside the
  login session, still ends its error with the hint to start it from a
  terminal in the Mac's login session; the hint no longer names cursor.
- **The `craze:cursor` preset is gone** from the Claude Code plugin, with no
  replacement. Cursor's models run on grok: hand them to `craze:delegate`
  with the first line `target: grok composer-2.5` (or another of Cursor's
  models); for grok's own model, the `craze:grok` preset runs grok-4.7
  ([Claude Code sub-agents](claude-code.md)). `craze:delegate` answers a
  `target: cursor` line with `delegate: invalid target line: cursor is retired;
  Cursor's models run on grok: target: grok composer-2.5`, and runs nothing.

## Since v0.6.0

### User-scope `~/.agents/skills`, symlinked skill discovery, and `craze skill install`

Native sessions now scan `~/.agents/skills/<name>/SKILL.md` (after
`~/.claude/skills`) in addition to project `.agents/skills`. Under user skill
roots in native sessions — and in the Cursor and Grok slash menus — top-level
symlinked skill directories (such as `~/.claude/skills/<name>` linking to
`~/.agents/skills/<name>`, or symlinks installed by `npx skills add -g`,
`nocturn`, or `parcel`) are now followed to read their direct regular `SKILL.md`
and deduplicated by inode (`os.SameFile`), rather than skipped.

- Distinct skill directories with the same name under both `~/.claude/skills`
  and `~/.agents/skills` still resolve in favor of `~/.claude/skills`.
- `[compat.claude] skills = false` disables both `~/.claude/skills` and
  `~/.agents/skills`.
- Nested symlinks, symlinked `SKILL.md` files, project-level skill symlinks,
  and targets under `~/.claude/skills/synced` remain skipped.
- `craze skill install` installs the bundled `craze` skill directly into
  `~/.agents/skills/craze/` with a relative symlink at `~/.claude/skills/craze`
  (or `--no-claude` / `--project`); see [Claude Code sub-agents](claude-code.md#standalone-skill-craze-skill-install).

## Since v0.5.0

### GLM 5.4 on the Z.AI Coding Plan

Nothing needs migrating. `glm-5.4` is GLM 5.4, Z.AI's newest model, on the
Z.AI Coding Plan (a flat-rate plan, so unpriced like the other Z.AI models):
a 1M-token window, effort `low`, `high` or `max` (default `max`), and, unlike
GLM 5.3, it takes images. Z.AI offers it on the Coding Plan only for now, so
it is not on Fireworks or OpenRouter.

- **The Z.AI Coding Plan starts on `glm-5.4`** (it was `glm-5.3`) for a new
  session that remembers nothing and has no `default_model`. With the shipped
  provider order the plan comes first, so any machine with a Z.AI key starts
  its new sessions on GLM 5.4. A remembered model still wins, as before;
  write `default_model = "glm-5.3"` in `models.toml` to keep the old start.
- **`glm-5.3` is not deprecated**: it stays in the pickers and runs as before.

### A Codex provider

craze can now drive **OpenAI's Codex CLI (`codex app-server`) on your ChatGPT or
OpenAI account** ([the codex
provider](../reference/configuration.md#the-codex-provider)). It is listed after
antigravity and before native, and `--provider codex`, `provider = "codex"` and
`CRAZE_PROVIDER=codex` reach it. Nothing needs migrating for the providers you
use. What changes:

- **Every provider listing has a sixth row**, `codex`, between antigravity and
  native: unavailable on a machine without `codex`, with `install codex, or set
  [agents].codex in …`. A script that reads `craze providers --json` or
  `sessions.createOptions` by position, or counts five providers, sees six.
  The unknown-provider and no-default errors name `codex` too (`want cursor,
  grok, claude, antigravity, codex, or native`), and the picker's last row is
  still native.
- **`[agents].codex`** in `config.toml` is read: `codex`'s absolute path, as the
  other `[agents]` keys are.
- **`codex` is a provider id now.** It used to be an unknown one: `--provider
  codex` exited 2.
- **`craze new` refuses the calling agent's own provider** on codex too:
  `CODEX_THREAD_ID`, which `codex` sets in its shell commands, is a fourth
  standalone caller marker beside `CLAUDECODE`, `CURSOR_AGENT` and
  `ANTIGRAVITY_AGENT`. With exactly one of the four set (and no
  `CRAZE_SESSION_PROVIDER`) it names the caller; with two or more, the caller
  is unknown and nothing is refused. If a terminal of yours exports
  `CODEX_THREAD_ID` without running `codex`, `craze new --provider codex` from
  it exits 2 until you pass `--allow-same-provider`
  ([Starting your own provider](../reference/cli.md#starting-your-own-provider)).
- **The Claude Code plugin's `craze:delegate` takes `codex` and `effort=ultra`**,
  and every agent file's no-self rule now names Codex ([Claude
  Code](claude-code.md)).
- **Effort `ultra` and compact rate-limit windows.** Models that offer `ultra`
  (such as `gpt-6.2-sol`) list it in `/effort` and the session-list effort
  picker. On the status row, generic compact duration rate-limit windows
  (`24h`, `1d`, `15m`) render alongside `5h` and `7d`.
- **Modes and sandbox.** `--ask` and `--plan` both run inside Codex's
  OS-enforced read-only sandbox with `approvalPolicy: "never"` (no interactive
  approval prompts, no disk writes through shell or `apply_patch`); Codex hooks
  and MCP servers still run outside Codex's command sandbox
  ([the provider's page](../reference/configuration.md#the-codex-provider)).

### Moving from codex-run.py to craze review

Use `craze review --changes-since main --out /tmp/review.md` to write the
full review. The legacy runner's empty-response exit 4 becomes 3
(`empty`), its stall exit 5 becomes 3 (`stalled`), and its time-cap exit
6 becomes 5 (`timed_out`). A review that needs input exits 4. Use the
JSON error kind to distinguish failures that share an exit code.

### Native OpenAI WebSocket transport

Native `chatgpt` and `openai` models now default to a persistent WebSocket on
OpenAI's Responses API, with automatic fallback to HTTP SSE. To use HTTP SSE
from the start, set `openai_transport = "sse"` in `config.toml` or start the
host with `CRAZE_OPENAI_TRANSPORT=sse`.

Both transports send the system prompt as a `developer` input message on
OpenAI's endpoint for higher prefix-cache hit rates.
[Native OpenAI transport](../reference/configuration.md#native-openai-transport)

### Transcript layouts and themes

A new terminal starts in Grouped layout. Press `F2` to cycle through Compact
and Classic. Classic shows one row per tool call. Use `F4` to inspect details
with the keyboard, or `Ctrl+O` to expand the transcript. Saved sessions use
the same layouts when you reopen them.

All seven existing theme names still select their revised palettes. Use
`/theme high-contrast` for stronger contrast, or open `/theme` to preview a
palette before saving it.

### Terminal keyboard input

Craze now asks compatible terminals to report modified keys. `Shift+Enter`
inserts a newline when the terminal reports Shift. If the terminal sends a
plain Enter, use `Ctrl+J` to insert a newline.

## Since v0.4.1

### An antigravity provider

craze can now drive **Google's Antigravity CLI, `agy`, on your Antigravity
plan** ([the antigravity
provider](../reference/configuration.md#the-antigravity-provider)). It is
listed after claude and before native, and `--provider antigravity`,
`provider = "antigravity"` and `CRAZE_PROVIDER=antigravity` reach it. Nothing
needs migrating for the providers you use. What changes:

- **Every provider listing has a fifth row**, `antigravity`, between claude and
  native: unavailable on a machine without `agy`, with `install agy, or set
  [agents].antigravity in …`. A script that reads `craze providers --json` or
  `sessions.createOptions` by position, or counts four providers, sees five.
  The unknown-provider and no-default errors name `antigravity` too (`want
  cursor, grok, claude, antigravity, or native`), and the picker's last row is
  still native.
- **`[agents].antigravity`** in `config.toml` is read: `agy`'s absolute path,
  as the other `[agents]` keys are.
- **`antigravity` is a provider id now.** It used to be an unknown one:
  `--provider antigravity` exited 2.
- **`craze new` refuses the calling agent's own provider** on antigravity too:
  `ANTIGRAVITY_AGENT`, which `agy` sets in its shell commands, is a third
  caller marker beside `CLAUDECODE` and `CURSOR_AGENT`. With exactly one of the
  three set (and no `CRAZE_SESSION_PROVIDER`) it names the caller; with two or
  more, the caller is unknown and nothing is refused. If a terminal of yours
  exports `ANTIGRAVITY_AGENT` without running `agy`, `craze new --provider
  antigravity` from it exits 2 until you pass `--allow-same-provider`
  ([Starting your own provider](../reference/cli.md#starting-your-own-provider)).
- **The Claude Code plugin gains `craze:neon`**, a preset on antigravity's
  `gemini-4-neon` at high effort, and `craze:delegate` takes `antigravity` as a
  target. Neither takes `mode=ask`: `agy` has no read-only mode. Every agent
  file's no-self rule now names antigravity ([Claude
  Code](claude-code.md)).
- **`agy`'s limits** ([the provider's page](../reference/configuration.md#what-it-does-not-do)):
  `--ask` is refused before the spawn, a session id `agy` no longer has loads
  as an empty session, and sub-agents `agy` launches asynchronously may be cut
  off when an unattended turn ends.

## Since v0.4.0

### Gemini 4 Neon on OpenRouter

Nothing needs migrating. `openrouter/gemini-4-neon` is Gemini 4 Neon, Google's
fast, mid-priced Gemini 4 model for coding and agent work ($3 / $15 per million
tokens, effort `low` to `xhigh`). OpenRouter's Gemini models are now Neon and
Gemini 4 Hydrogen, which stays OpenRouter's start model. This release
deprecates one model: it is out of the pickers (`/model`, the session list, the
agent tool's list), but it runs by name as before, with a
[notice](../reference/cli.md#model-notices) on a waiting command's result.

| Deprecated (out of the pickers, still runs by name) | Use |
|---|---|
| `openrouter/gemini-pro-latest` | `openrouter/gemini-4-neon` |

The router still answers as Gemini 4 Carbon at $2 / $10; Neon costs half as
much again, so craze never switches you to it. A `default_model` or
`[subagents]` reference to `openrouter/gemini-pro-latest` stands, with a
warning naming Neon. `openrouter/gemini-4-argon`, deprecated in v0.3.0 for the
router, now names `openrouter/gemini-4-neon` as its replacement.

## Since v0.3.0

### GPT-6.2 Sol and Astra, Gemini 4 Hydrogen and Qwen4 Max

- **The ChatGPT plan lists GPT-6.2 Sol and GPT-6.2 Astra**
  (`chatgpt/gpt-6.2-sol`, `chatgpt/gpt-6.2-astra`). ChatGPT names them only
  to a client of version 0.166.0 or newer, so craze now asks for its list as
  0.166.0 (it was 0.160.0). The plan's start model is `chatgpt/gpt-6.2-sol`
  where the account lists it, then `gpt-6.1-sol`, then `gpt-5.6-sol`. The
  cached list is fetched again the first time it is needed: a session's
  start, a sign-in, or a `--model chatgpt/…` the old list lacks, which no
  longer fails as an unknown model when that list is stale. A session's own
  refresh runs after it has chosen its model, so the first session after the
  upgrade that names no model may still start on `chatgpt/gpt-6.1-sol` from
  the old list; later ones start on 6.2 Sol. To get it at once, pass
  `--model chatgpt/gpt-6.2-sol`, or pick it with `/model`.
- **The plugin's `craze:sol` and `craze:astra` presets** run
  `chatgpt/gpt-6.2-sol` and `chatgpt/gpt-6.2-astra` (they ran
  `chatgpt/gpt-6.1-sol` and `chatgpt/gpt-6-astra`), and need this release: an
  older craze answers them `unknown model`.
- **On an OpenAI API key**, `openai/gpt-6.2-sol` (the start model, at GPT-6.1
  Sol's prices) and `openai/gpt-6.2-astra` ($8 / $40 per million tokens,
  cached $0.40) are new. `openai/gpt-6.1-sol` and `openai/gpt-6-astra` are
  [deprecated](../reference/configuration.md#deprecated-models): they still run
  by name, a pin or the model memory, with a warning naming the replacement,
  but no picker offers them and nothing starts on them for you.
- **On OpenRouter**, `openrouter/gemini-4-hydrogen` (Gemini 4 Hydrogen, $1.50
  / $7.50) is the start model, and `openrouter/gemini-flash-latest` is
  deprecated in its favour: Google dropped the Flash name with Gemini 4, and
  that router already answered as Hydrogen at twice the price craze showed.
  `openrouter/qwen4-max` (Qwen4 Max, $1.425 / $4.275) is new.
  `openrouter/gpt-astra-latest` now answers as GPT-6.2 Astra and is priced at
  its $8 / $40 (cached $0.40), down from $10 / $50.
- **What to do:** nothing, unless you pinned a deprecated model
  (`default_model`, a `[subagents]` model or tier, a persona's `model:`) or
  name one in a script: move it to its replacement before a later release
  retires it ([the shipped catalog](../reference/configuration.md#the-shipped-catalog)).

### Web search retries a rate limit, and says what went wrong

- **A rate-limited search or fetch is tried again** before the model sees it:
  up to three attempts, waiting as long as Exa's `Retry-After` asks (a second
  when it does not say), with jitter, inside the call's 25 seconds. A batch of
  parallel searches on Exa's keyless endpoint, which used to lose most of its
  calls to the limit, now completes. A keyed account's limit (10 requests a
  second) is retried the same way.
- **At most four web calls are at Exa at once** per session, its sub-agents
  included; more wait their turn, and time spent waiting does not count against
  a call's 25 seconds.
- **The texts the model reads change.** A rate limit that outlasts the retries
  reads `Web search rate limited (HTTP 429) on Exa's keyless endpoint. Wait a
  few seconds before searching again. A free Exa key raises the limit: store
  one with 'craze auth login websearch/exa' (or set EXA_API_KEY); a key stored
  now is used from the next turn.` (it was `… (HTTP 429). Setting
  EXA_API_KEY raises the limit`); keyed, `Web search rate limited (HTTP 429).
  Wait a few seconds before searching again, and send fewer searches at once.`
  A keyless HTTP 403 says the keyless endpoint refuses IPv6 and proxied
  connections. A fetch Exa could not make reads in plain words: `The page was
  not found (HTTP 404, or it no longer exists): <url>. Search for its current
  address.` for `CRAWL_NOT_FOUND`, and likewise for `CRAWL_UNKNOWN_ERROR` and
  `CRAWL_EMPTY_CONTENT` ([Rate limits and
  failures](../reference/configuration.md#rate-limits-and-failures)).

### Web search: a key stored mid-session, a three-way card, and `/websearch`

- **A key stored while a session runs is used from its next turn.**
  `craze auth login websearch/exa` during a keyless session used to change
  nothing until the next session; now the session's next turn learns the key,
  redacts it and sends it. A session that opened with `EXA_API_KEY` keeps that
  key.
- **The consent card has three options**: **Always allow** (remembered; it
  was **Allow via Exa**), **Allow for this session** (new, not remembered) and
  **Disable web search**, now the third option. A program that answers the card
  by its index must move a disable from the second option to the third.
- **An answer in one session counts in the others.** A session reads the
  remembered choice again before it asks, so once one session's card is
  answered (Always allow or Disable), sessions that opened before it no longer
  ask. Two whose first web calls both come before either card is answered each
  show one.
- **`/websearch`** is a new slash command in native sessions: the session's
  key, consent and call totals, and `/websearch on|off|ask` for new sessions
  ([Web search status](../reference/tui.md#web-search-status)).
- **A new state section, `webStatus`**, carries a native session's web search
  status ([protocol](../reference/protocol.md)); older clients skip it.

### `websearch` takes `domains` and `num_results`

- **Two optional settings on `websearch`**: `domains`, up to 10 sites to
  search only, and `num_results`, 1 to 10 results (8 when unset). A search
  with `domains` goes to Exa's `web_search_advanced_exa`. The tool's
  description, and a new line with every search that returns results (after
  them, or before them when they are long enough to be cut; none when there
  are no results), tell the model that results are excerpts and to fetch a
  page before relying on a detail from it. Tool definitions change, so a
  native session's cached prompt prefix starts fresh once
  ([Native web search](../reference/configuration.md#native-web-search)).

### A Claude provider

craze can now drive **your own Claude Code on your Claude Pro or Max plan**
through the `claude-agent-acp` adapter ([Claude on your
plan](claude.md)). It is listed after grok — by `craze providers`, the
startup picker, `/provider`, `--help` and the hub's `sessions.createOptions` —
and `--provider claude`, `provider = "claude"` and `CRAZE_PROVIDER=claude`
reach it. What changes for everyone else:

- **Every provider listing has a fourth row**, `claude`, between grok and
  native: unavailable on a machine without the adapter or Claude Code, named
  with its install command. A script that reads `craze providers --json` or
  `sessions.createOptions` by position, or counts three providers, sees four.
  The unknown-provider and no-default errors name `claude` too
  (`want cursor, grok, claude, or native`).
- **The usage section is no longer native-only**: a claude session reports
  one too, with optional `plan`, `window`, `windowUtilization`, `resetsAt` and
  `model` keys after the four it always has ([Usage](../reference/protocol.md#usage)).
  A client that does not know them is unaffected.
- **A `notice` event** carries one of Claude Code's notices, and a claude
  session sends `compaction` events too, with no sizes; `craze prompt --json`
  prints a `notice` line ([JSON events](../reference/cli.md#json-events)).
  Only claude sends `notice`; native sessions already sent `compaction`.
- **The claude overage guard keeps a record**, `claude-overage.json` in
  craze's directory, which refuses claude starts and prompts on the machine
  until the limit it names resets ([Extra usage](claude.md#extra-usage-the-overage-guard)).
  A session it stops ends with the new close cause `overage`, and its host
  stops with it.

- **`claude` is a provider id now.** It used to be an unknown one: `--provider
  claude` exited 2, and `provider = "claude"` warned and started cursor. Both
  now start a claude session, which checks your Claude login and refuses
  anything but a Pro or Max plan ([Claude
  sessions](../reference/cli.md#claude-sessions)).
- **`[agents].claude`** in `config.toml` is read: the adapter's path, as the
  other `[agents]` keys are.
- **Every ACP agent's environment gains `CRAZE_SESSION_PROVIDER`**, set to the
  session's provider (`cursor`, `grok`, `claude`), replacing any it inherited;
  [the hub](../reference/cli.md#the-hub) removes it from its hosts'.
  Nothing else in a cursor or grok agent's environment changes.
- **`craze new` refuses the calling agent's own provider**, exit 2, kind
  `usage`: `craze: this agent already runs on <provider>; use your own
  sub-agent tool for <provider> work, not craze (--allow-same-provider
  overrides)`. The caller is `CRAZE_SESSION_PROVIDER` (which a native session's
  shell commands now carry too, as `native`), else Claude Code's `CLAUDECODE=1`
  or a standalone cursor-agent's `CURSOR_AGENT`. A script run from inside a
  craze session that starts a session on that session's own provider — `craze
  new --provider native` from a native session's shell, say — now exits 2;
  `--allow-same-provider` (new) restores the old behaviour ([Starting your own
  provider](../reference/cli.md#starting-your-own-provider)). `craze send`,
  `wait` and `cancel` are unchanged.
- **The Claude Code plugin's skill is provider-neutral**: any agent, not only
  Claude Code, can follow it, and it names claude as a target, reached with
  `craze new --wait --provider claude` from an agent that does not run on
  Claude. There is no `craze:claude` agent; every agent file now opens with
  the rule never to call its own provider ([Claude Code
  sub-agents](claude-code.md#dont-call-yourself)).
- **A tool still running when a turn fails is shown failed.** A turn that
  fails — the agent's error, or the agent exiting — closes the tool rows it
  left running, on every provider, where they used to spin on.
- **A claude session's index row records its model and its effort**
  (`model` and `effort` in `sessions.jsonl`), which an older craze keeps as
  unknown keys; a resume asks for both again.
- **The protocol gains a question's free text**, additive and optional: a
  question item's `allowText`, `asks.answer`'s `answer.text` and an ask
  ending's `text` ([A question's free
  text](../reference/protocol.md#a-questions-free-text)). Only claude sets
  them; a client that does not know them is unaffected.
- **A single-choice question takes one pick**, on every provider: an
  `asks.answer` naming two option ids for a question without
  `allowMultiple` is now `bad_request`, reason `bad_answer` (it used to be
  accepted and only the first id sent). craze's own TUI never sent one.
- **A question can be answered `cancel`**, and its ending carries
  `cancelled`; claude's adds `by: withdrawn`, a `required` question item and a
  `done`'s `keptPlanning` — all additive.
- **A foreign turn's end can say how it ended**: `foreignTurn.cancelled` and
  `foreignTurn.err` (`{kind, message}`), with two new `reason` values,
  `background` and `compaction` ([The foreign
  turn](../reference/protocol.md#the-foreign-turn)); a sub-agent row can carry
  `noCancel`. All additive, and only claude sets them: a grok or native
  foreign turn's brackets, and `lastTurn` for them, are unchanged.

### The gx provider is gone

craze no longer has a `gx` provider (the third-party fork of the Grok CLI): it
is not listed by `craze providers`, offered by the picker, named in `--help` or
accepted as a provider id. Nothing that mentions it breaks:

- **`provider = "gx"` in `config.toml`, or `CRAZE_PROVIDER=gx`,** warns `craze:
  unknown provider "gx", using cursor` and starts cursor, as any unknown id
  does. Pick a provider again (`/provider`, or `provider = "grok"`) to replace
  it. Two paths do not fall back, as for any unknown default: `craze new
  --wait` with no `--provider` exits 1, and a hub `session.create` that names
  no provider is `bad_request` (`sessions.createOptions` omits the stale
  default). Name a provider, or fix `config.toml`.
- **`--provider gx` is refused**, exit 2: `craze: unknown provider "gx" (want
  cursor, grok, or native)`. The same refusal answers `craze new --provider gx`
  and a `session.create` that names `gx`.
- **Sessions that ran on gx stay in the session index but are not offered**:
  `--continue`, `--resume`, the resume picker and `craze ps --saved` leave
  them out, and opening one by its id says `that session's provider "gx" is
  not one this craze can resume`. They are not deleted.
- **`[agents].gx` in `config.toml` is ignored**, with no warning, and a stale
  `models/gx.json` cache is never read.
- **`source = "gx"` on a `models.toml` entry** still means what it did (the
  legacy marker, see [how the files
  merge](../reference/configuration.md#how-the-files-merge)): that is a mark on
  an old file, not the provider.

If you used gx, `grok` speaks the same protocol and uses the same `~/.grok`
home: point `[agents].grok` at the binary, or set `CRAZE_AGENT_BIN`.

## Since v0.2.0

**The waiting commands' JSON changes.** A program that reads `craze new --wait
--json`, `craze send --wait --json` or `craze wait --json` needs the changes below.
Exit codes do not change but for [a stop mid-turn](#a-stop-mid-turn), [`craze stop` on a
session that has ended](#other-commands), and [a prompt over 32
KiB](#a-prompt-can-be-512-kib): one up to 512 KiB now runs, and one that `craze send` gives
a busy session is exit 1 (it was exit 2). `craze prompt
--json` is unchanged but for [one new line](#a-stream-that-fails-partway), and so is plain `craze new --json` but for one new key. A waiter and a host of different versions work
together: an error from an older host reads as kind `unknown`, retryable false, and
a kind from a newer host that this craze does not know reads as `unknown` with the
`retryable` that host sent.

### Results and failures

**`error` is one object.** It used to be a string on a result (exit 3, 4, 5) and a
message-only object on a failure (exit 1). It is `{message, kind, retryable,
detail?}` on both. A program reads `.error.message` on both now.

```json
{"status":"failed","error":"native: provider \"openai\" failed (HTTP 429): Rate limit reached"}
{"error":{"message":"the turn's ending was not observed"},"handle":"…"}
```

becomes

```json
{"status":"failed","stopReason":"error","error":{"message":"native: provider \"openai\" failed (HTTP 429): Rate limit reached","kind":"provider","retryable":true,"detail":{"status":429,"provider_code":"rate_limit_exceeded"}}}
{"error":{"message":"the turn's ending was not observed","kind":"unobserved","retryable":true},"handle":"…"}
```

**`kind` and `retryable` are new.** Branch on them rather than the words. The set
is closed, and [the reference](../reference/cli.md#failure-kinds) lists it, with
what each means and whether it may be retried.

**A turn that stopped short has an `error` too.** A `failed` result always has
one now. The plain footer's `stopped:` line is gone with it, its words under
`error:`.

```json
{"status":"failed","stopReason":"max_tokens"}
```

becomes

```json
{"status":"failed","stopReason":"max_tokens","error":{"message":"the turn stopped short: max_tokens","kind":"agent","retryable":false}}
```

**`stopReason` is always there on a terminal status.** It was absent when craze did
not know it (a result read from how the session says its last turn ended, or a
failure with no reason). Its value is the engine's when it sent one, else `error`
for a failed turn and `cancelled` for a cancelled or dropped one; a turn the agent
ran on its own reports `end_turn`.

```json
{"status":"completed","partial":true}
```

becomes

```json
{"status":"completed","stopReason":"end_turn","partial":true}
```

**`model` is left out until it is resolved.** It used to be `""`.

```json
{"status":"cancelled","session":"","provider":"cursor","model":""}
```

becomes

```json
{"status":"cancelled","session":"","provider":"cursor","stopReason":"cancelled","error":{"message":"interrupted before the prompt was sent","kind":"interrupted","retryable":false}}
```

**`planEnded` is new.** `true` when the turn ended at a plan it presented: cursor's
and grok's `completed` with `stopReason: cancelled`, and a native session's approved
plan, which keeps `end_turn`. Read it rather than inferring it from `stopReason`
and `plan`.

```json
{"status":"completed","stopReason":"cancelled","plan":"1. …"}
```

becomes

```json
{"status":"completed","stopReason":"cancelled","planEnded":true,"plan":"1. …"}
```

See [each status](../reference/cli.md#each-status) for what each one carries.

### A stop mid-turn

**A turn a stop cuts short is a `cancelled` result, exit 3. It used to be a failure,
exit 1.** A waiting command whose turn is running when `craze stop`, a `SIGTERM` to
the host or the host's other stops end the session now reports that turn: what it
did, what it spent so far, and what began the stop. A script that took exit 1 to mean
a stopped session reads exit 3 and `stopReason: stopped`, or `error.kind: stopped`.

```json
{"error":{"message":"the session ended (craze send 175bfe79 <prompt> reloads it)","kind":"stopped","retryable":false},"handle":"0199c0de-1111-7000-8000-397e175bfe79.41.turn-3"}
```

becomes

```json
{"status":"cancelled","session":"0199c0de-1111-7000-8000-397e175bfe79","short":"175bfe79","provider":"native","turn":"turn-3","message":"Reading the tests next.","stopReason":"stopped","error":{"message":"the session ended (craze send 175bfe79 <prompt> reloads it)","kind":"stopped","retryable":false,"detail":{"cause":"stop"}},"toolCalls":2,"durationMs":8120,"files":[],"usage":{"contextTokens":16590,"contextWindow":272000,"turn":{…},"session":{…}},"usageComplete":false,"attach":"craze attach --session 175bfe79"}
```

**`usageComplete` is new.** `false` when a step was in flight as the turn was cut
short, or the waiter did not see all of the turn, its spend then maybe missing from
`usage`; otherwise absent. A cancelled result says so too, and `craze cancel` mid-step
reads that way now:

```json
{"status":"cancelled","stopReason":"cancelled"}
```

becomes

```json
{"status":"cancelled","stopReason":"cancelled","usageComplete":false}
```

**A killed host is told from a stop and from a lost connection.** It used to be told
by the registry alone, so a live host whose entry had gone read as exited. A host now
records that it began to stop, in `<hostId>.stop` beside its log, so a stop whose
ending never reached the waiter is still the exit-3 `cancelled` result above. With no
such word, `host_exited` means the process is gone, and carries the usage folded so
far. `connection_lost` is a process shown running, whose turn runs on, or one that
cannot be told, whose message says the turn may have ended. Both stay exit 1.

```json
{"error":{"message":"the session ended (craze send 175bfe79 <prompt> reloads it)","kind":"host_exited","retryable":true},"handle":"…"}
```

becomes

```json
{"error":{"message":"the session ended: its host exited with no ending for the turn (craze send 175bfe79 <prompt> reloads it)","kind":"host_exited","retryable":true},"handle":"…","usage":{"contextTokens":16590,"contextWindow":272000,"turn":{…},"session":{…}},"usageComplete":false}
```

A prompt still queued when the session stops never ran, and stays exit 1, kind
`stopped`, now with `detail.cause` when it is known.

The stream and `lastTurn` gain an optional [`cause`](../reference/protocol.md#what-began-a-close)
on a close's ending, and `lastTurn` an optional `withdrawn`. A host from before them
sends neither: its stop reads with no `detail.cause`, and a prompt it withdrew reads
`usageComplete: false`.

See [a turn cut short](../reference/cli.md#a-turn-cut-short).

### `files`

**`files` now lists only successful edits inside the workspace, spelled from it.** It
used to list every path an edit-kind call named, however the call ended: an edit plan
mode refused, a `search_replace` whose old text did not match and a permission denied
were all in it. Agent-private files were too.

```json
{"files":["/work/proj/stats/core.py","/work/proj/refused.py","/home/me/.grok/sessions/%2Fwork%2Fproj/01a19050-6468-79c1-ac66-263c44a65a74/plan.md"]}
```

becomes

```json
{"files":["stats/core.py"],"planFile":"/home/me/.grok/sessions/%2Fwork%2Fproj/01a19050-6468-79c1-ac66-263c44a65a74/plan.md"}
```

- A program that opened a path from `files` joins it to the workspace first.
- A program that filtered craze's or grok's plan file out of `files` can stop, and reads
  `planFile`.
- Edits elsewhere are in `outsideFiles`, absolute. `filesTruncated: true` says a call
  named more than 64 paths.
- grok's and gx's edits count by tool name (`search_replace`, `write`). A new grok edit
  tool does not count until craze knows its name.
- cursor's deletes and moves count, so a deleted file and both names of a rename are
  listed. They used to be missing.

`files` still says only what edit tools reported. Plan mode refuses edit tools but lets
the shell through, and shell writes are never in `files`: a program that must know every
change diffs the workspace itself. See [what `files`
lists](../reference/cli.md#what-files-lists). A waiter on a host from before this change
reads `files: []`, whatever that host's turn edited, because the host is what decides.

### A stream that fails partway

**A native step now survives a mid-stream reset.** It used to cost the turn: an HTTP/2
`RST_STREAM` or `GOAWAY`, an unexpected EOF or a server's error event after the model
had begun answering was final. Such a step is now sent again from the same input, once
by default: [`provider_retries`](../reference/configuration.md#native-provider-retries)
(0 to 3) sets it, and `provider_retries = 0` keeps the old behaviour. Failures of
another kind, and everything the ChatGPT plan's route says not to repeat, stay final.

A waiting command's result reports the final attempt, and gains `retries`, absent for
none. A turn's cost may now hold requests no report shows: a discarded attempt may
have been billed.

```json
{"status":"completed","message":"The final attempt's answer.","toolCalls":1,"retries":1, "…":"…"}
```

**`craze prompt --json` gains one line type**, `step_retry`, and its other lines do
not change. It says which lines already read to drop: the `text`, `thought` and `tool`
lines of the same `agent` from `seq` `from` on. [A reader that ignores
it](../reference/cli.md#a-retried-step-in-the-stream) reads the abandoned attempt's
text before the final one's. Plain `craze prompt` cannot take back what it wrote, and
says so on stderr.

**A socket client** sees a new `step_retry` event and `retracted` on a snapshot's
entries: [what they mean](../reference/protocol.md#a-steps-retry). One that ignores
both draws the abandoned attempt as if it stood.

### A prompt can be 512 KiB

**`craze new --wait` and `craze send` take a prompt of up to 512 KiB** from any source
(words, `--prompt-file`, stdin); it was 32 KiB. Over 512 KiB is the usage error it was,
exit 2, kind `prompt`, now reading `the prompt is over 512 KiB`.

**A `craze send` over 32 KiB to a busy session is refused in its own words.** A prompt
that has to wait in the session's queue behind a running turn is still held to the
queue's 32 KiB per row. That used to be refused before anything was sent, as a usage
error, exit 2; now the session refuses it: exit 1, kind `prompt`, nothing queued, with or without `--wait`:

```text
craze send: the prompt was refused: it is over 32 KiB, the most a prompt can wait in the session's queue, and the session was busy; send it once the turn has ended
```

A program that sends follow-ups only between rounds never meets it. [The
prompt](../reference/cli.md#the-prompt) has the rules, and [a waiter run
detached](../reference/cli.md#a-waiter-run-detached) what a program driving craze from
elsewhere needs to know.

### Other commands

**A usage error under `--json` prints an object.** Any command, exit 2 as before,
the stderr line as before. Stdout used to be empty. `craze prompt`'s stays empty.

```json
{"error":{"message":"craze wait: unknown or malformed flag; see craze wait --help","kind":"usage","retryable":false}}
```

An unreadable, empty or over-size prompt is kind `prompt`, and an unknown
`--provider` kind `config`, at the same exit 2.

**`craze stop` on a session that has ended exits 0.** It used to exit 1, so a retried
stop read as a failure. It says so on stdout now, and the new `--json` names it:

```text
craze stop: the session has ended          (stderr, exit 1)
```

becomes

```text
session 175bfe79 has already ended         (stdout, exit 0)
```

and with `--json`, which is new (the old command had none, and printed the line above
on stderr with nothing on stdout):

```json
{"session":"0199c0de-1111-7000-8000-397e175bfe79","short":"175bfe79","result":"already_ended"}
```

A script that took exit 1 to mean "already gone" reads exit 0, or `result`. An unknown
id stays exit 1: [`craze stop`](../reference/cli.md#craze-stop) lists each outcome.
`craze cancel` without `--json` on a session that has ended stays exit 1. With `--json`,
new too, it is exit 0, `already_ended`, and
[`--turn`](../reference/cli.md#craze-cancel) cancels one named turn only.

**An index or registry that cannot be read is told from an unknown id.** `craze stop`
and `craze cancel` used to say `no session <id>` for an index they could not read, and
`the session has ended` for a running host whose registry entry they could not read. Both
are still exit 1; the message says which.

**Unattended hosts idle out after ten minutes, and an ask no longer pins them.** A host
`craze new --wait` started, or `craze send` reloaded from one, used to stay for
`host_idle_exit`, an hour by default, and indefinitely with a permission ask open. It
now exits after [`host_idle_exit_unattended`](../reference/configuration.md#host-idle-exit),
ten minutes by default, ask or no ask, background work behind that ask included. So after `needs_input`, exit 4, under `--no-force`,
answer within that limit, or stay attached, or raise it: `host_idle_exit_unattended =
"1h"` gives you the old limit, but for the ask. `craze send` still loads an ended
session again. A host already running keeps the limit it started with.

**`--exit-after-turn` and `--session-file` are new**, on `craze new --wait` and `craze
send --wait`, and `craze ps --json --brief`. See [ending with the
turn](../reference/cli.md#ending-with-the-turn), [the session
file](../reference/cli.md#the-session-file) and [`craze ps`](../reference/cli.md#craze-ps).
`--exit-after-turn` refuses a host from before it, or one a TUI hosts, before sending
the prompt: exit 1, kind `config`.

**Plain `craze new --json` gains `kind`.** Its `error` is the wire's, as it was.

```json
{"error":{"message":"/no/such/dir is not a directory"}}
```

becomes

```json
{"error":{"message":"/no/such/dir is not a directory"},"kind":"workspace"}
```

**A killed host's shell commands are ended.** A native host killed outright used to
leave its shell commands running with nothing to end them. They are now sent `SIGTERM`
and then `SIGKILL`, by a waiter that sees the host go, or else by the next craze
command to run: see [what a dead host leaves
running](../reference/cli.md#what-a-dead-host-leaves-running), including what it does
not reach. A command you meant to outlive its host has to leave its process group
(`setsid`), as one meant to outlive its call already does. A command that finds a
group ignoring `SIGTERM` takes about 2 s longer to exit, with its output already
written. Every native command now has `CRAZE_HOST_ID` in its environment.
`<hostId>.pgids` in the host logs' directory now has a longer line and exists for a
host run by hand too; anything that read it should stop. It is also no longer removed
with the host's logs after 7 days.

**Restart the hub after upgrading.** A hub from before this release, still running, can
start a new host through the replaced binary, and when that host dies it removes the
host's record without signalling anything, because it can't read the new lines. Those
commands then run on, as they did before this release. To restart it, take its pid from
the `pid` field of `~/.cache/craze/hubs/<ns>.json`, or from a message that names it,
check that `ps -o args= -p <pid>` still shows `craze hub`, and `kill <pid>`. Running
hosts keep running; a session still being created at that moment may fail, and can be
created again. The next command that needs a hub (`craze ps`, `craze new`, the TUI's
session list) starts the new one. `craze version`, `craze wait` and `craze ps --no-hub`
don't.

**cursor's and grok's refusal of `--model` says so.** A model the agent will not
start on used to read `json-rpc error -32602: Invalid params`, and now says `the
agent refused model "x": Invalid params`, kind `model_not_found`. The agent's own
data on that error, which can quote its request, stays out of it, as it always has.

### Native models: deprecation and the context default

**`usage.contextWindow` is the context a session works within.** On a native
model with a [context default](../reference/configuration.md#native-context-default)
— a context smaller than its window — the usage report's `contextWindow` (the
stream's usage section, the waiting commands' `usage`), the status row's `NN%
ctx` and the waiting footer's `context x/y` are that default, not the window,
and automatic compaction runs at its share of it. The window sent to the
provider and the price do not change. The [OpenAI](#an-openai-api-key) models
have one, 272,000 tokens; `default_context = 0` under a model in `models.toml`
turns the default off, so the session compacts at its share of the whole
window again (`[compaction] auto = false` is what turns automatic compaction
off).
`default_context` is a new `models.toml` key: a file that writes it does not
load in an older craze.

**A model can be deprecated.** A release may mark a shipped model
[deprecated](../reference/configuration.md#deprecated-models), naming its
replacement ([this one deprecates four](#native-model-catalog-refresh)): it runs as before when named (`--model`, a pin, the model
memory, a resumed session, a `[subagents]` model or tier), but `/model`, the
session list, the agent tool's model list and a new session's own choice
leave it out. Each reference your `models.toml` makes to one warns at session
start. It is retired no earlier than the next minor release and 30 days later.

**A retired `--model` names its replacement.** `--model` naming a retired alias
fails as before (kind `config`), but when the catalog names a replacement the
message is `native: <alias> was retired; use <replacement>`, with no alias list
after it. A `default_model`, `[subagents]` model or tier, or `[models]` entry
naming such an alias is still dropped, now with a warning naming the
replacement.

**`--model` takes `<provider id>/<alias>`.** `zai-coding-plan/glm-5.3` runs
`glm-5.3`; an alias that already has its prefix is unchanged.

**The agent tool's model list.** The `agent` tool's description, and its
"Unknown model" answer, list the models a `/model` list would offer plus the
ones you configured (`[subagents]` model and tiers, `default_model`, the
parent's own model). The "Unknown model" answer used to list every alias of
the table, funded or not.

### Strict model flags under `craze new --wait`, and `craze models`

**`craze new --wait` on the native provider checks its model flags before it
starts a host.** It refused a `--model` that names nothing, or names a retired
alias, from the host's start; it now refuses them [before any host is
spawned](../reference/cli.md#model-checks) — a retired alias with the same
message, one that names nothing with `native: unknown model "<name>"; craze
models lists the models` rather than every model (a session's own start error
still lists them) — still exit 1 and kind `config`, and a `detail.reason` (`model_unknown`, `model_retired`, with
`detail.replaced_by` when the catalog names the replacement). Two refusals are
new:

- **`--fast` fails** (`fast_not_offered`): no native model has a fast variant. It
  used to be ignored with a line in the session's diagnostics. Drop it; `--no-fast`
  is still accepted.
- **An `--effort` the model does not list fails** (`effort_not_offered`) when
  `--model` is given, the message listing the model's levels (`… has no effort
  control` for a model with none). It used to start at the model's own effort
  with a diagnostic line. [`craze models <alias> --json`](../reference/cli.md#craze-models)
  lists a model's `efforts`.

Plain `craze new`, `craze send`, `craze prompt`, the TUI and the ACP providers keep
the lenient rule. An error's `detail` may now hold `reason`, `model` and
`replaced_by` besides `status`, `provider_code` and `cause`: ignore keys you do
not know.

**Deprecated models are noted.** A native result or exit-1 failure on a
[deprecated](../reference/configuration.md#deprecated-models) model prints one
stderr line (`craze new: <alias> is deprecated; use <replacement>`) and, with
`--json`, a top-level [`warnings`](../reference/cli.md#model-notices) array. A
program that reads stderr line by line, or rejects unknown keys, sees them; the
status and exit code do not change.

**`craze models`** is new: the native models, each with its provider, maker,
status, replacement, efforts, context and whether it is funded and offered here
(`--json` for a program, `--shipped` for the catalog alone); the table ends
with the warnings the model table gave on loading and a note for each maker
whose models the [source order](#one-source-per-maker) hides. Each release ships
the catalog as `models.json`, listed in `checksums.txt`.

### Native model catalog refresh

Nothing needs migrating. This release deprecates four models: each is out of
the pickers (`/model`, the session list, the agent tool's list) and no new
session starts on it for you, but it runs by name as before, with a
[notice](../reference/cli.md#model-notices) on a waiting command's result. A
[deprecated](../reference/configuration.md#deprecated-models) model is not
retired; it is retired no earlier than the next minor release and 30 days
later.

| Deprecated (out of the pickers, still runs by name) | Use |
|---|---|
| `fireworks/kimi-k3` | `fireworks/kimi-k3p1-pro` |
| `fireworks/deepseek-v4p1-flash` | `fireworks/deepseek-v4p1-flash-1017` |
| `openrouter/gemini-4-argon` | `openrouter/gemini-pro-latest`, itself deprecated [since v0.4.0](#since-v040): use `openrouter/gemini-4-neon` |
| `openrouter/minimax-m3` | `openrouter/minimax-m3.1-flash` |

A replacement has its own price (Kimi K3.1 Pro is two thirds of Kimi K3's, M3.1
Flash half of M3's), so craze never switches you to it.

- **Fireworks starts on `fireworks/deepseek-v4p1-flash-1017`** (it was
  `fireworks/ember-1`) for a new session that remembers nothing and has no
  `default_model`, so a machine whose only key is a Fireworks key starts its
  new sessions on DeepSeek V4.1 Flash 1017. The owner chose it on 2026-11-14
  from the November 2026 start-model evaluation (issue #118), where it passed
  34 of 34 runs for $1.49 at list price; answer quality was not judged. Write
  `default_model = "fireworks/ember-1"` in `models.toml` to keep the old start,
  or `default_model = "fireworks/kimi-k3p1-pro"` to start on Kimi K3.1 Pro
  (the start of unreleased builds from `main` from 2026-11-13); a
  remembered model still wins, as before. DeepSeek's models are also on
  OpenRouter. If your own `source_order` puts `openrouter` before `fireworks`
  and you have an OpenRouter key, this start model is hidden, and a new
  session goes on through the start rules as if Fireworks had no start model:
  with the shipped provider order, to OpenRouter's start model ([One source
  per maker](#one-source-per-maker)).
- **A deprecated model is no fallback.** When craze must pick a funded model
  by alias because no start model resolves, it no longer takes
  `fireworks/deepseek-v4p1-flash`; it takes `fireworks/deepseek-v4p1-flash-1017`.
- **A reference in `models.toml` to a deprecated model warns** at session start:
  your `default_model`, the `[subagents]` model or a tier, or a `[models]` entry.
  Point it at the replacement when you like.
- **OpenRouter's routers are priced at their maker's own rate.**
  `openrouter/deepseek-flash-latest` is $0.30 input / $1.20 output per million
  tokens (cached input $0.006), `openrouter/glm-flash-latest` $0.15 / $0.50
  ($0.03) and `openrouter/glm-latest` $1.40 / $4.40 ($0.26). The model list's
  prices were the cheapest endpoint's, and requests on 2026-11-11 were billed 3
  to 9 times them, so the spend craze shows for these three rises to what a
  request costs. A price you wrote in `models.toml` still wins.
- **The four GPT routers work within 272,000 tokens.**
  `openrouter/gpt-sol-latest`, `gpt-astra-latest`, `gpt-luna-latest` and the new
  `gpt-terra-latest` now have a [context
  default](../reference/configuration.md#native-context-default) of 272,000 and
  OpenAI's long-context price above it, as the [OpenAI](#an-openai-api-key)
  models do: a session compacts at 85% of 272,000 rather than of the whole
  window, and its `contextWindow` and `NN% ctx` are measured against it.
  A session resumed after upgrading that already holds more than 231,200
  tokens compacts before its next turn, and until then its `NN% ctx` can read
  above 100%.
  `default_context = 0` under a router in `models.toml` turns the default off:
  the session then compacts at 85% of the whole window again, as before.
- **Muse Ember 1.0** (`muse-ember-1.0`) joins Meta, with a context default of
  200,000 and Meta's price above it. It is not Meta's start.
- **Claude Fable 5.2** (`anthropic/claude-fable-5-2`) is priced now: $8 input /
  $40 output per million tokens. Its spend was unpriced when only the
  account's list named it. The `fable` tier word and `list = "newest"` pick it
  without a fetched list.
- **A retired alias now names its replacement** where the catalog knew one:
  `openrouter/gpt-6.1-sol` and `openrouter/gpt-6-sol` point at
  `openrouter/gpt-sol-latest`, `openrouter/gpt-6-astra` at
  `openrouter/gpt-astra-latest`, `openrouter/gpt-6-luna` at
  `openrouter/gpt-luna-latest`, `openrouter/gemini-3.8-flash` at
  `openrouter/gemini-flash-latest` and `openrouter/glm-5.3-flash` at
  `openrouter/glm-flash-latest`. `--model` naming one is refused as before,
  now with `; use <replacement>` and `detail.replaced_by`.

### An OpenAI API key

craze ships an [`openai` provider](../reference/configuration.md#openai):
OpenAI's own API on an API key, billed per token, with four models
(`openai/gpt-6.1-sol`, `openai/gpt-6-astra`, `openai/gpt-6.1-terra`,
`openai/gpt-6-luna`). It is not the ChatGPT plan, which is unchanged.

- **An exported `OPENAI_API_KEY` runs OpenAI's models, but craze never
  chooses one with it alone.** Its models are in `/model` (unless the ChatGPT
  plan offers OpenAI's: [One source per maker](#one-source-per-maker)), and
  `--model openai/gpt-6.1-sol`, a `default_model` pin, a model you pick with
  `/model` (the model memory then starts it again) and a sub-agent's
  configured model run on the variable. But many machines export it for other
  tools, so while it is the provider's only key craze never starts a new
  session on an OpenAI model for you, nor falls back to one: a machine whose
  only key it is stays `needs setup`, now with the reason `OPENAI_API_KEY is
  set in the environment, but no key is stored for OpenAI` and the fix
  `craze auth login openai, or start with --model openai/gpt-6.1-sol`, and a
  new session with no `--model` is refused with that reason (kind `config`).
  Storing the key with `craze auth login openai` (or `/connect`) lets craze
  choose its models; to keep craze off the variable altogether, write
  `env_keys = []` under `[providers.openai]` in `providers.toml`. The variable
  was already kept out of the commands a native session runs, as every key
  variable is.
- **A machine with only an OpenAI key stored starts** on
  `openai/gpt-6.1-sol`. A machine on which another provider's start model
  resolves starts where it did: `openai` is last in the provider order.
- **Two machines with an OpenAI key stored do move**, both only when nothing
  is remembered and no `default_model` is pinned:
    - one whose only other funded models are your own (a local provider, say)
      starts on `openai/gpt-6.1-sol`, a paid model, rather than on the first
      of yours by alias, the last resort, because a provider's start model is
      tried before the last resort. An exported `ANTHROPIC_API_KEY` already
      does the same.
    - one with a written `provider_order` that leaves `openai` out: its start
      model is never tried, but the last resort still considers every funded
      model by alias, and `openai/gpt-6-astra` sorts before `openrouter/…`
      and most others.

    To keep either where it was, pin the model you want with
    `default_model`. With the variable alone, neither moves.
- **A written `provider_order` must name `openai`** for a new session to start
  on its start model.
- **Your own `[providers.openai]` or `openai/...` entries** now merge over the
  shipped ones ([how the files merge](../reference/configuration.md#how-the-files-merge)):
  an entry that only sets an `api_key` inherits `env_keys`, so an exported
  `OPENAI_API_KEY` is the key its requests send, while the stored key lets
  craze choose its models; one that changes `driver` or `base_url` without
  `env_keys` takes nothing from the variable. A model entry
  of yours under one of the four aliases changes only the keys it writes.
  An old import's `[providers.openai]` (`source = "gx"`) whose `base_url`
  points elsewhere (a LiteLLM proxy, say) now funds nothing, with one warning:
  its `api_key` and `env_keys` are never sent to `api.openai.com` (remove
  `source = "gx"` to use the entry as written), and an entry whose own
  `base_url` the driver refuses falls back to OpenAI's endpoint without them.
  Likewise a `[providers.anthropic]` entry with a `base_url` that is not
  Anthropic's own (a gateway's) now loses its `api_key` and `env_keys` with
  the `base_url`, with a warning: that key is no longer sent to Anthropic.
- **Cache writes are counted and priced** on the Responses API routes (the
  OpenAI key's, Meta's and the ChatGPT plan's): tokens a request writes to the
  provider's cache are cache writes in the usage report, where they were
  input. A model with no `cache_write` rate prices them at its input rate, so
  Meta's and your own models cost what they did; `cache_write = 0` written out
  prices them at 0.
- **A 429 or an in-stream error that says the account's credit or spend
  limit is gone** ends the turn at once, kind `quota`, on the
  `openai-responses` driver: OpenAI's
  `insufficient_quota`, `credit_balance_exhausted`,
  `organization_spend_limit_exceeded`, `project_spend_limit_exceeded` and
  `organization_usage_limit_exceeded`, in its code or its type. It used to be
  sent again in the turn first, and the four new codes were kind `provider`,
  retryable.
- **A 403 on a key provider but Anthropic's** reads `native: <Name> refused the
  request (HTTP 403): <the provider's message>; if the API key is the problem,
  replace it with "craze auth login <id>"`. It read `<Name> rejected the API
  key (HTTP 403)`, without the provider's message. Its kind is still `auth`.
- **A 400 or 403 whose code is `model_not_found`** is kind `model_not_found` on
  every key provider but Anthropic's; it was `provider` (a 400) or `auth` (a
  403).
- **An overload inside the stream** (`server_is_overloaded`,
  `service_unavailable_error`) is retried before any output, and after it as a
  server's fault, like a server error.
- **A `models.toml` entry that lowers a shipped model's `context_window`**
  below its long-context tier's threshold, writing no `long_context_above`,
  now stands with the tier off and one warning. It was dropped whole, with a
  warning, the shipped entry used.
- **A session on one of the shipped `openai/*` models cannot be reopened by an
  older craze once this version has continued it**: its transcript keeps each
  message's phase in a form older versions do not read. That includes a model
  of your own that is spelled and wired exactly like a shipped one (an
  `openai/gpt-6.1-sol` of yours on your own `[providers.openai]` with the same
  `wire_model`), which now counts as the shipped model. Sessions on your other
  models, on any provider (one you named `openai` included), and on every
  other provider keep their transcripts as before.
- **The Claude Code plugin's `craze:sol` and `craze:astra`** stay on the
  ChatGPT plan. With an OpenAI key alone, run `craze:delegate` with `target:
  native openai/gpt-6.1-sol effort=high`, which names the model, so a key
  only in the environment runs it too ([Claude Code](claude-code.md#the-agents)).

### One source per maker

Nothing needs migrating. When one maker's models are reachable through
several providers, craze now offers them from the first one you fund in the
[source order](../reference/configuration.md#one-source-per-maker)
(`zai-coding-plan`, `chatgpt`, `meta`, `openai`, `anthropic`, `fireworks`,
`openrouter`). The others' rows leave `/model`, the session list's `/model`
and the agent tool's menu, and no new session starts on them for you; each
still runs by name (`--model`, `default_model`, a resume, a persona's
`model:`, `[subagents]`). With unchanged credentials, these rows leave
`/model`:

| You have | Rows that leave `/model` |
|---|---|
| A ChatGPT sign-in (with its model list) and an OpenAI key | `openai/*` |
| A ChatGPT sign-in (with its model list) or an OpenAI key, and OpenRouter | `openrouter/gpt-sol-latest`, `gpt-astra-latest`, `gpt-luna-latest`, `gpt-terra-latest` |
| Z.AI Coding Plan and Fireworks | `fireworks/glm-5p3`, `fireworks/glm-5p3-flash` |
| Z.AI Coding Plan or Fireworks, and OpenRouter | `openrouter/glm-latest`, `openrouter/glm-flash-latest` |
| Fireworks and OpenRouter | `openrouter/deepseek-flash-latest` |
| Meta and OpenRouter | `openrouter/muse-spark-1.3`, `openrouter/muse-wonder` (new in this release) |

Hiding is per maker: with the ChatGPT plan's list, every `openai/*` row
leaves, including a model the plan does not list. `source_order = []` in
`models.toml` brings every row back; `source_order = ["openai"]` puts the key
first. **A `models.toml` that writes `source_order` cannot be read by an older
craze** (it refuses keys it does not know), so a directory shared with an
older binary should not write it.

- **A remembered model on a hidden source no longer starts new sessions.**
  If you last picked, say, `openrouter/gpt-sol-latest` or `fireworks/glm-5p3`
  in `/model` and a higher source of that maker is connected (ChatGPT plan or
  an OpenAI key; a Z.AI key), a new session passes over it and starts on the
  next remembered model that is offered; your `default_model` applies only
  when no remembered model is usable, and the provider order after that. The
  entry stays in `recent.json`, and starts again once its source is the one
  in force. To keep starting there, put its source first with `source_order`
  in `models.toml` (`source_order = ["openrouter"]`, say), or pass `--model`
  each time; `/model` cannot pick a hidden model. A remembered deprecated
  model still starts.
- **craze no longer moves a new session to a per-token bill on its own while
  the ChatGPT plan is signed in but offers none of its models** — no usable
  model list, another account's list, or plan usage off. It then passes over
  OpenAI's models on every other source, and every model billed per token —
  on a provider whose models are priced, an account-listed or hand-added
  model with no price of its own included — on a provider after `chatgpt` in
  the start order or left out of it: with the catalog's order, Fireworks,
  OpenRouter, Meta, Anthropic and OpenAI. **This moves machines
  that started before:** with such a sign-in and a Fireworks key (or an
  OpenRouter, Meta or Anthropic key), nothing remembered and no pin, a new
  session no longer starts on that provider's start model; it refuses (kind
  `config`): `native: signed in to ChatGPT, but its models are not available,
  and craze does not start a new session on fireworks/deepseek-v4p1-flash-1017
  (Fireworks) on its own; run craze auth login chatgpt, or start with --model
  fireworks/deepseek-v4p1-flash-1017`. Signing in again fixes it; so do `--model`, a
  `default_model` pin, a model you picked with `/model` (the model memory),
  or a `provider_order` that lists that provider before `chatgpt`. A Z.AI key,
  before the plan in the order, still starts on Z.AI's start model (now
  `glm-5.4`), and a model on a
  provider of your own none of whose models has a price still starts. A
  registration a sign-out left behind holds nothing back. A sign-in your
  `provider_order` leaves out holds back no other maker's models, but still
  holds OpenAI's models on a later source (the source order's rule). `craze
  providers` and the hub show native as `needs setup` with that reason, not
  "no model provider has a key". A resumed session whose own model no longer
  runs does not fall back to such a model either.
- **A sub-agent call naming a hidden or deprecated model** that you did not
  configure is refused, naming the models it may use. It used to run. A
  persona's `model:` and `[subagents]` still resolve any model.
- **A quota or plan-limit failure in the TUI** is followed by a note naming
  the maker's other funded sources and how to continue on one (`/exit`, then
  `craze -c --model <alias>`); craze never switches for you. The TUI adds the
  note from its own table; the failure's message is unchanged, so a waiting
  command (`craze new --wait`, `craze send --wait`, `craze wait`) or `craze
  prompt` never receives it, whichever command started the session.
- **`craze auth list`** ends with a note for each maker whose models are
  hidden, as [`craze models`](../reference/cli.md#craze-models) does.
- **New:** `openrouter/muse-spark-1.3` and `openrouter/muse-wonder`, Meta's
  models on OpenRouter, offered when you have OpenRouter and no Meta key.

### `EXA_API_KEY` is kept out of native commands

Nothing needs migrating. A native session now treats an exported
`EXA_API_KEY` as a key, as it treats every provider's variable
([Keys](../reference/configuration.md#keys)), in every configuration — a
`models.toml` with `catalog = false` included: the commands it runs (`bash`, a
background command, a sub-agent's) are started without the variable, and its
value is redacted from what the tools return. **A script of yours that reads
`EXA_API_KEY` no longer finds it when a native session's shell runs it**; run
it outside craze. The variable funds no model.

### Native web search

Nothing needs migrating. A native session gains two tools, `websearch` and
`webfetch`, which search the web and fetch pages through Exa
([Native web search](../reference/configuration.md#native-web-search)). What
changes for you:

- **In the TUI**, a native session is offered them, and the first time its
  model calls one, a question card asks you: **Allow via Exa** or **Disable
  web search**. The answer is remembered in a new file,
  `~/.craze/native/websearch.json` (`0600`), and later sessions do not ask;
  `Esc` declines for that session only. The model's search queries and the
  URLs it fetches go to Exa once you allow it.
- **Headless runs do not change.** `craze prompt`, `craze new --wait` and an
  unattended host answer their own questions, so they never ask and are
  offered no web tools — their model requests carry exactly the tools they
  did — unless you allowed web search before or turned it on in
  `config.toml`.
- **A caller can decide per run**: `--web-search` and `--no-web-search` on
  `craze new --wait`, `craze prompt` and `craze serve`
  ([Web search flags](../reference/cli.md#web-search-flags)).
  `--no-web-search` guarantees no web tools, whatever the home says;
  `--web-search` offers them without asking, and is refused (exit 1, kind
  `config`, `detail.reason` `web_search_not_offered` under `craze new --wait
  --json`) by `websearch = false` in `config.toml` or on a provider other than
  native. The choice is recorded on the session's index row (`webSearch`) and
  every later load keeps it, `craze send`'s reload included. An older craze
  rejects either flag as an unknown flag (exit 2), and keeps a row's
  `webSearch` key as it found it. A hub still running from before the
  upgrade does not reopen a session that records a choice: `craze new
  --load` says `this hub (craze <v>) cannot reopen a session created with
  --web-search or --no-web-search; …`, exit 1, until that hub exits or is
  stopped ([`reopenWebSearch`](../reference/protocol.md#the-hubs-result)).
- **`detail.reason` has a fifth value**, `web_search_not_offered`, and it comes
  with no `detail.model`: the model is there on the four model reasons only. A
  program that took `model` to be present with every `reason` must allow for
  its absence.
- **To turn it off** everywhere, whatever was remembered:
  `websearch = false` in `~/.craze/config.toml`. To turn it on without being
  asked: a `[websearch]` table with `provider = "exa"`. Any other value under
  `websearch` is read as off, with a line saying so.
- **`EXA_API_KEY`**, when exported, is sent to Exa to raise its rate limit
  (see [above](#exa_api_key-is-kept-out-of-native-commands) for what else
  craze does with it).
- **A stored Exa key.** `craze auth login websearch/exa` (or `exa`, when no
  model provider of yours is called that) stores one in a new file,
  `~/.craze/native/credentials.toml` (`0600`); `craze auth logout
  websearch/exa` removes it. `EXA_API_KEY` still comes first, then the stored
  key, then Exa's keyless endpoint
  ([The stored web search key](../reference/configuration.md#the-stored-web-search-key)).
  An older craze sharing the directory never reads the file, and
  `providers.toml` is not touched.
- **`craze auth list` gains a section**: after the providers, a blank line,
  `Web search`, and one row, `Exa  websearch/exa  <how it is keyed>`. A script
  that parses the list's rows stops at the blank line. The numbered list `craze
  auth login` shows on a terminal gains the web search after the providers
  (`Provider [1-8]`), and the usage errors that list provider ids end with
  `websearch/exa`. If a provider of yours is called `exa`, bare `exa` stays
  that provider.
- The file tools refuse `websearch.json` and `credentials.toml` as they refuse
  `providers.toml`.
- **Sub-agent personas.** A bare `WebSearch` or `WebFetch` in a persona's
  `tools` used to be dropped; it now names `websearch` or `webfetch`, which
  the sub-agent has when its parent's session opened with web search on (not
  while the parent is still waiting on the consent card). A persona that listed
  only those names, and so ran with no tools, now has them in such a session.
  A restricted entry (`WebFetch(domain:example.com)`) in `tools` is reported
  as a name craze cannot map and grants nothing; in `disallowedTools` it
  removes `webfetch`.

## Since v0.1.1

Nothing needs migrating.

- **Plain `craze prompt` puts a blank line between text runs.** Text that
  follows a tool call, a thought or the end of a turn (a `--follow-up`'s
  reply, for one) used to run on from the text before it, as in
  `…first reply…second reply`; it now starts a paragraph. A script that
  split plain output on the old run-on must expect the break. `--json`
  events, `--wait` messages and the exclusion of sub-agent text are unchanged.
  See [craze prompt](../reference/cli.md#craze-prompt).
- **Shift+Enter starts a new line in Ghostty and Roost.** Those terminals
  send Shift+Enter as a sequence of its own, which craze used to drop, so the
  key did nothing; it is now the composer's newline, as `Alt+Enter` and
  `Ctrl+J` are. Terminals that send Shift+Enter as a bare `Enter` still send
  the message. See [Keys](../reference/tui.md#keys).
- **A `craze:wonder` Claude Code preset** runs the native `muse-wonder-1.0`
  at its default effort, for hard tasks. See [Claude
  Code](claude-code.md#the-agents).

- **A native `/model` switch no longer carries the effort over.** `/model X`
  — typed, picked in the model dialog, or an attached client's switch — lands
  on the effort you last used on X, else X's `default_effort`, where it used
  to keep the effort you were on whenever X offered it: Muse Wonder at `max`,
  then `/model anthropic/claude-opus-5-5`, now runs Opus at its own `medium`
  rather than `max`. To keep a level across a switch, name it:
  `/model anthropic/claude-opus-5-5 max`. Switching to the model you are on
  keeps its effort, and ACP providers are unchanged. See [Effort on a
  switch](../reference/tui.md#effort-on-a-switch).
- **A native session's `/model` list is ranked again at every switch**, the
  model switched to moving up at once rather than in the next session.
- **For a client reading the session stream:** a native session's catalog
  models carry `efforts`, `defaultEffort` and `switchEffort`, and its info
  document says [`capabilities.effortFacts`](../reference/protocol.md#capabilities);
  a switch or an effort change that changes them publishes the `catalog`
  section in the same delta as its `model` and `config` sections. Nothing
  else moved: a client that ignores the new members folds the same state.
- **`muse-spark-1.3` offers `max`.** Its contributor tier stays at `minimal`
  to `xhigh`.
- **Native Meta models now use Meta's Responses API.** The shipped `meta`
  provider moved from Chat Completions to the [`openai-responses`
  driver](../reference/configuration.md#the-responses-api-driver). On Chat
  Completions Meta withholds a model's reasoning from an API key, so every
  step of a tool loop reasoned from scratch; on the Responses API craze replays
  each step's encrypted reasoning on the next request, and sends the session's
  id as `prompt_cache_key`, so Meta caches the session's prompt. In our
  comparison on `muse-spark-1.3-contributor` (9 tasks, 3 runs each) it passed
  as many tasks as Chat Completions at about 0.6 times the median spend per
  run. A session recorded on Chat Completions resumes on it. To go back, write
  `[providers.meta]` with `driver = "openai-compat"`, `base_url =
  "https://api.meta.ai/v1"` and `env_keys = ["META_API_KEY"]`. `env_keys` may
  be left out if the entry has an inline `api_key`. If the entry says `source =
  "gx"` (an old gx import wrote it), remove that line or set `source =
  "manual"`, since craze ignores such an entry's driver. An entry you wrote
  with `driver = "openai-compat"` and no `env_keys` or `api_key` no longer
  takes `META_API_KEY`: it still loads, with a warning to add `env_keys`. One
  with a `base_url` and no `driver` now sends Responses requests to that URL,
  so add `driver = "openai-compat"` to keep a Chat Completions endpoint. See
  [Going back to Chat
  Completions](../reference/configuration.md#going-back-to-chat-completions).
- **A `models.toml` model with more than 8 efforts, or one over 32 bytes or
  not one printable line, no longer loads**; it names the entry and the key.
- **`/effort` in a session.** A bare `/effort` opens a picker of the current
  model's levels; `/effort <level>` sets one. It is listed after `/exit`, so
  `/e` still selects `/exit`, and only where the current model has an effort
  control: anywhere else an agent's or a plugin's own `/effort` is what runs,
  as before. Like `/model`, it is refused while a turn runs. See
  [Effort](../reference/tui.md#effort).
- **The native model dialog's effort row follows the highlighted model**: its
  levels, on the effort a switch to it would land on, and no row for a model
  with no effort control. A switch from the dialog now sends the effort the
  row showed for that model, so it lands where the box said even if another
  craze process remembered another effort since. ACP providers' dialogs are
  unchanged. See [Model dialog](../reference/tui.md#model-dialog).
- **The session list's `/effort` offers real levels**: on native the chosen
  model's (`default` alone for one with no effort control), on an ACP
  provider `minimal` and `max` too; a value outside them is refused, and an
  effort the newly chosen model does not offer is shown `(not offered)` on the
  rule. See [Effort and fast mode](../reference/tui.md#effort-and-fast-mode).
- **`/model <id> <effort>` matches the effort word as `--effort` does**: the
  level's id exactly, then in any case, then its name — so a level the agent
  calls `High` under another id is taken as `high` — where it compared the id
  in any case alone. A word that names two levels is now refused as
  `--effort` refuses it.
- **For a client reading the session stream:** the slash catalog gains a
  builtin `effort` row, `requires: "effort"` and `run.picker: "effort"`; a
  client that does not know `requires: "effort"` hides it, as it hides any
  row with a value it does not know. See [Slash
  catalog](../reference/protocol.md#slash-catalog).
- **Spend on long Haiku 5.5 prompts now prices Anthropic's higher tier.** A
  request whose prompt — input, cache reads and cache writes — is over 100,000
  tokens is priced at Haiku 5.5's long-context rates, five times the base
  ones, where it read at the base rates and so read low. Each request is
  priced on its own, a sub-agent's and a compaction's included. A
  `models.toml` cost can set a tier of its own with `long_context_above` and a
  `[models."<alias>".cost.long_context]` table, or turn Haiku's off with
  `long_context_above = 0`. Transcripts gain an optional `long_context` beside
  a sub-agent's usage row and a compaction's usage, which an older craze
  ignores. In a session written before this, sub-agent rows and compactions
  price as they did, while each of its own long Haiku 5.5 steps now reads at
  the tier, so its spend can rise on a resume. See [Long-context
  pricing](../reference/configuration.md#long-context-pricing).
- **A typed `/model`, `/plan`, `/ask` or `/agent` mid-turn now says why it
  did nothing.** While a turn runs, a slash builtin that needs the agent used
  to do nothing at all; it now adds one error row, `Finish or stop the running
  work first, then /model.` (the same line `/connect` shows), and the draft
  stays in the composer. Nothing runs differently: the builtins that run
  mid-turn (`/exit`, `/help`, `/theme`, `/tasks`, `/clear`, `/rename`, `/btw`)
  still do. See [Queued messages](../reference/tui.md#queued-messages).
- **The session list shows each running session's model at 100 columns and
  wider.** A 20-cell column after the provider, cut with `…`, blank on saved
  rows. At narrower terminals nothing changes. At 100 columns the title, what
  it wants and the directory each give up some width to make room. See
  [Session list](../reference/tui.md#session-list).
- **Reasons, fixes and notes wrap instead of being cut short.** The provider
  dialog's reason and fix each wrap over up to two rows, so a fix naming
  `config.toml` shows its whole path and the box can be a row or two taller
  than before (it still keeps one height as the cursor moves). The session
  list's hint line wraps a note — a failed start's names the host's log —
  over up to three rows, taken from the list while it shows, and
  `/provider`'s refusal wraps over up to three rows under the candidates, its
  fix included. A path wider than a row is broken after a `/`, never in the
  middle of a name (also `/connect`'s `Stored in` line). Anything still too
  long is cut short with `…`. See [Provider
  states](../reference/tui.md#provider-states) and [Session
  list](../reference/tui.md#session-list).
- **A stopped session leaves the roster at once.** Its host marks itself
  stopping before anything of the stop can be seen — before a stop's receipt,
  or before a signal's, an idle exit's or its own TUI's quit goes ahead — and
  the hub's roster, the session list and `craze ps` list it no more: it is
  gone at the roster's next round, and nothing the hub sees of it after the
  mark reaches a roster subscriber — it used to be listed, closing or
  unreachable, for about a second after the stop's receipt. Notifications
  composed from what the hub saw before the mark may still arrive after the
  receipt, as late as a slow subscriber reads them, and may still carry the
  session; no time bound is promised for them, and lines on different
  connections were never ordered against each other. Once the hub's next
  read sees the mark, the session is removed and not listed again. (The mark
  is best effort: a host that cannot write it, or a hub that cannot read it
  back, leaves the row until the host's entry is gone, as before.) So the
  session list no longer shows `Closing…` on a stopped row: the row
  going is the feedback, and the session is a saved row from then on. This
  holds for sessions whose host started after the upgrade; a host from an
  earlier release writes no mark, and its stop looks as it did. For a reader
  of the registry, an entry gains a `stopping` member. See [The hub's
  roster](../reference/protocol.md#the-hubs-roster) and [Session
  list](../reference/tui.md#session-list).
- **A saved session can be brought back through the hub.** `craze ps --saved`
  lists the sessions saved in the session index that no host runs, and `craze
  new --load <id>` reopens one in a host of its own (`reopened <id> in
  <dir>`), or answers `already running` when a host serves it already. A
  client of the hub (shed, a phone) does the same with
  [`sessions.saved`](../reference/protocol.md#sessionssaved) and
  [`session.reopen`](../reference/protocol.md#sessionreopen) where the hub's
  `hello` says `reopen`. A hub still running from before the upgrade cannot:
  `craze new --load` says `this hub (craze <v>) cannot reopen a saved session;
  it exits once no session runs and no client is connected, or stop it now
  with kill <pid> (no session ends)`, exit 1 (no session ends with it), and
  `craze ps --saved` reads the session index itself. See [`craze new
  --load`](../reference/cli.md#craze-new-load).
- **The session list shows a saved session by its newest row only.** A
  session whose newest index row is of a provider this craze does not know (a
  newer craze's) used to be offered by an older row, which its resume would
  then not load; it is no longer offered at all. See [Saved
  sessions](../reference/tui.md#saved-sessions).

## Since v0.1.0

Nothing needs migrating. Every change is an addition, but several change what
an existing command or configuration does — read each item below, which says
how to keep the old behaviour where you can. In particular, the Anthropic
provider takes up an `ANTHROPIC_API_KEY` you already export, and a
`[providers.anthropic]` of your own now overlays craze's Anthropic provider.

- **`craze -c` and `--continue` skip sub-agent sessions.** A session started by
  `craze new --wait` (the Claude Code plugin's) is marked `unattended` in the
  session index, and `--continue` loads the newest session that is not one. In a
  workspace holding only such sessions it refuses, saying how many there are:
  `craze: no session to continue in /abs/workspace (3 sub-agent sessions here:
  craze -r lists them)`. `--resume` lists them after your own sessions, tagged
  `sub-agent`. See [`--continue` and
  `--resume`](../reference/cli.md#-continue-and-resume).
- **OpenRouter models are `~family-latest` routers.** Where OpenRouter has a
  router for a family, craze's alias sends it (`openrouter/gpt-sol-latest`), so
  the alias may resolve to a newer model after OpenRouter moves the router. To
  stay on a numbered model, add it to `models.toml` with its wire id. See [The
  shipped catalog](../reference/configuration.md#the-shipped-catalog).
- **A skill saved mid-session appears in the `/` menu at the session's next
  turn end, not when you type `/`.** The session's host now builds the menu
  (the [slash catalog](../reference/protocol.md#slash-catalog)) and walks the
  disk for skills itself — at the start, after every turn, at each command
  list the agent sends (whether or not it differs from the last), and when a
  client attaches (`craze attach` from another terminal) — so a bare `/` no
  longer rescans. Some agents, Grok among them, send their command list again
  a few seconds after a skill file appears, so there a skill can arrive without
  any of those. A TUI attached to a session served by an older craze keeps
  rescanning on a bare `/`, as before. See [Slash
  commands](../reference/tui.md#slash-commands).
- **For a client reading the session stream:** a delta carrying `commands`
  or `plugins` now carries the `slash` section beside them (with
  [`capabilities.slashCatalog`](../reference/protocol.md#capabilities)), a
  change of the disk skills alone publishes `slash` alone, and an
  `available_commands_update` identical to the last one publishes nothing — it
  used to republish `commands` and `plugins` every time. Nothing else moved:
  `commands` and `plugins` are what they were, the codec versions are
  unchanged, and a client that ignores `slash` folds the same state.
- **A native session starts on the first connected provider, in a fixed
  order**: Z.AI Coding Plan, ChatGPT plan, Fireworks, OpenRouter, Meta,
  Anthropic, each on its own start model, unless you remembered a model with
  `/model` or pinned one with `default_model`. `provider_order` in
  `models.toml` changes the order.
- **Anthropic is a native provider.** Claude models run on Anthropic's API with
  an API key ([Anthropic](../reference/configuration.md#anthropic)). An
  `ANTHROPIC_API_KEY` exported in your shell now funds it — and, as every key
  variable craze knows, is kept out of the commands a native session runs and
  redacted from what they print. A native session started with it fetches the
  account's model list from Anthropic as it opens (`GET /v1/models`, which
  costs nothing, at most once a day). To keep an exported key from funding
  craze, write `env_keys = []` under `[providers.anthropic]` in
  `providers.toml`.
- **Sub-agent tier words pick a Claude model on Anthropic.** Under a parent
  running on Anthropic, an `agent` call or a persona that says `model: haiku`
  (or `fable`, `opus`, `sonnet`) with no `[subagents.tiers]` entry for it runs
  on the newest Claude model of that family, where it ran on the parent's own
  model before; map the word in `[subagents.tiers]` to choose otherwise
  ([Sub-agent models](../reference/tui.md#sub-agent-models)). Other parents are
  unchanged.
- **A `[providers.anthropic]` of your own now overlays craze's Anthropic
  provider**: its `driver` and `base_url` are ignored, each with a warning, and
  its key goes to Anthropic's API. Rename yours (`[providers.my-gateway]`, and
  its models' `provider`) to keep a gateway.
- **New commands:** `craze new --wait`, `craze send`, `craze wait`, `craze
  cancel` and `craze stop` drive sessions from a script or another program
  ([CLI reference](../reference/cli.md#craze-new)); the [Claude
  Code](claude-code.md) plugin uses them.
- **`/btw <question>`** asks a side question in a view of its own, without
  adding to the session, on native, Grok and gx
  ([TUI reference](../reference/tui.md#side-questions-btw)).
- **A native turn the model refuses ends with a note**: `craze: the model
  declined this request (refusal category: cyber). Switch models with /model,
  or rephrase.`, after whatever the model wrote — `(refusal)` when the provider
  names no category. It is shown, and is the end of `craze prompt --json`'s
  `message`, but it is craze's: never saved in the session or sent to a model.
  The stop reason is still `refusal`.
- **`craze new --title <title>`** names a session from its start, pinned as a
  `/rename` is ([CLI reference](../reference/cli.md#craze-new)); a client of
  the hub sends `title` with
  [`session.create`](../reference/protocol.md#sessioncreate) where the hub's
  `hello` says `createTitle`. A hub still running from before the upgrade
  cannot: `craze new --title` says `this hub (craze <v>) cannot set a title at
  create`, exit 1, until that hub has exited idle (no session ends with it).
  `/rename` and a create's title are normalized alike, to exactly what the
  session stores: the session index's row now drops what the session's own
  title always dropped (a zero-width space, a bidi control, a carriage
  return), so the two agree, and a space the 120-character cut would leave
  at the end is trimmed.

## From v0.0.1

v0.0.1 was the first release. Nothing in `~/.craze` needs migrating: it wrote
only `config.toml` and `sessions.jsonl` (each with a `.lock` beside it), and
this version reads both unchanged. Your theme, your default provider and your
saved sessions carry over, and `craze --continue` and `craze --resume` load
the sessions v0.0.1 saved. A downgrade works too: v0.0.1 keeps what it does
not know, and falls back to `cursor` with a warning from a
`provider = "native"`.

What changed is how craze behaves around those files. This section lists each
change a v0.0.1 user meets, how to turn it off where it can be turned off, and
the setting that controls it.

| Change | Opt out |
|--------|---------|
| [`CRAZE_CONFIG` is gone](#craze_config-is-now-craze_home) | none; use `CRAZE_HOME` |
| [Sessions outlive the terminal](#sessions-outlive-the-terminal) | `detach = false` or `CRAZE_DETACH=0` |
| [A journal of every session](#the-journal) | `journal = false` or `CRAZE_JOURNAL=0` |
| [A control socket](#the-control-socket) | `control_socket = false` or `CRAZE_CONTROL_SOCKET=0` |
| [A per-machine hub](#the-hub) | `craze ps --no-hub`; it exits by itself |
| [Status reports to herdr and roost](#status-reports-to-herdr-and-roost) | `host_status = false` or `--no-host-status` |
| [`native` in the picker](#native-in-the-provider-picker) | `--provider` skips the picker |
| [`←` opens the session list](#opens-the-session-list) | `detach = false` |
| [`--agent-bin` is per launch](#-agent-bin-and-craze_agent_bin) | `[agents]` in `config.toml` |
| [`seq` in `prompt --json`](#seq-in-prompt-json) | none; it is additive |
| [New directories](#new-directories) | see the page |

## `CRAZE_CONFIG` is now `CRAZE_HOME`

v0.0.1 read `CRAZE_CONFIG`, the path of the config *file*. It is removed, not
kept as an alias: with it set, every command exits with status 2 before
reading or writing anything (`craze bridge` exits 1), except `--help` and
`--version`:

```text
craze: CRAZE_CONFIG is no longer supported; unset it and set CRAZE_HOME to the directory that holds config.toml instead (it defaults to ~/.craze)
```

To move over, unset `CRAZE_CONFIG` (check your shell's startup files and any
scripts) and set `CRAZE_HOME` to the **directory** the file was in:
`CRAZE_CONFIG=/some/dir/config.toml` becomes `CRAZE_HOME=/some/dir`. craze now
looks for the fixed names `config.toml` and `sessions.jsonl` there, so a config
file with any other name has to be renamed `config.toml`. `CRAZE_HOME` moves
the whole [craze directory](../reference/configuration.md#the-craze-directory),
and no variable moves a single file on its own.

## Sessions outlive the terminal

The ordinary `craze` no longer runs the session inside the terminal's process.
It starts a detached host (`craze serve`, in a session of its own with no
terminal) and the TUI is that host's client. Closing the terminal, a dropped
ssh connection or a SIGHUP closes the *view*: the host and its agent keep
running, and a turn already under way keeps working. `craze -c` or `craze
attach` picks it up again, and `craze ps` lists what is running.

- **Stop a session:** `/exit`, `Ctrl+D` or a second `Ctrl+C` in the TUI or in
  `craze attach` ends it everywhere; in the session list (`←`), `Ctrl+X` stops a
  working session's turn and, pressed twice, closes an idle one. A stopped session stays
  resumable with `craze -c`.
- **Idle exit:** a host with no client attached and nothing in flight exits by
  itself after an hour. (A host a waiting command started: ten minutes, since v0.2.0.) `host_idle_exit` in `config.toml` sets that (`"20m"`,
  `"2h30m"`, `"never"`); a session that was never prompted is capped at five
  minutes, and a host whose start failed goes as soon as its launcher has been
  told.
- **Turn it off:** `detach = false` in `config.toml`, or `CRAZE_DETACH=0` for
  one run, runs the session inside the TUI's own process as v0.0.1 did:
  closing the terminal ends it, and nothing outlives it.

An unattended host's agent is a running process, so a long-lived session holds
whatever its agent holds. See [Detached
hosts](../reference/configuration.md#detached-hosts) and [Sessions outlive their
terminal](../reference/cli.md#sessions-outlive-their-terminal). A host's own log
is `~/.cache/craze/host-logs/<hostId>.log`.

## The journal

Every session now writes a journal, one file per session, under
`~/.craze/journal/<workspace>/` (or `$CRAZE_HOME/journal/`). A `craze prompt`
run leaves one file too. It records the events, and your prompts and every
tool's output as the session admitted them. The journal itself adds no
redaction. Native already replaces the provider keys it knows with
`[craze:redacted-credential]` — in a `!` command's output before the prompt is
recorded, and in its tools' results — but any other secret, such as a token you
typed by hand or one craze does not know, can be in it in plain text. The files are `0600`
in `0700` directories, never uploaded, and **never pruned**: they accumulate
until you delete them (deleting the directory is always safe).

- **Turn it off:** `journal = false` in `config.toml`, or `CRAZE_JOURNAL=0` for
  one run. The opt-out fails closed: anything craze cannot read as a plain
  `true` means off.

See [Session journal](../reference/configuration.md#session-journal).

## The control socket

Every host binds a Unix-domain control socket, which is how `craze attach`,
`craze bridge` and the session list reach it. It lives in a `0700` runtime
directory, `$XDG_RUNTIME_DIR/craze/<ns>/` (`/tmp/craze-<uid>` where there is
none), is mode `0600`, and is reachable only by you.

- **Turn it off:** `control_socket = false` in `config.toml`, or
  `CRAZE_CONTROL_SOCKET=0` for one run. A detached host is reachable only
  through its socket, so with the socket off detaching is off too. The opt-out
  fails closed.

See [The control socket](../reference/configuration.md#the-control-socket).

## The hub

`craze hub` is one process per user and craze directory. It serves the list of
running sessions and starts sessions in the background (`craze new`). You never
start it: `craze ps`, `craze new` and the TUI's session list start one when
none runs, and the next one finds it. **It exits by itself 60 seconds after the
last host has gone and the last client has disconnected.** Killing it loses
nothing: hosts run on without it. `craze ps --no-hub` reads each session's host
directly and starts none. Its log is `~/.cache/craze/host-logs/hub-<ns>.log`.
See [The hub](../reference/cli.md#the-hub).

## Status reports to herdr and roost

Inside a herdr pane or a roost tab, craze reports its state (idle, working,
blocked), a one-line reason, and the provider and model to that host, never
conversation content. Outside both it reports nothing.

- **Turn it off:** `host_status = false` in `config.toml`, or `--no-host-status`
  on the command line. That also leaves the agent's environment whole.

See [Host status](../reference/configuration.md#host-status).

## `native` in the provider picker

Without `--provider`, the startup picker now lists `native`, craze's own agent,
beside `cursor`, `grok` and `gx` (gx only when its binary resolves). A provider
that cannot start is dimmed and says why: `native` reads `needs setup` until you
give it an API key or sign in to a ChatGPT plan (see [Native
provider](quick-start.md#native-provider)). The default is still the one you
had: `$CRAZE_PROVIDER`, then `provider` in `config.toml`, then cursor.
`--provider cursor` (or grok, gx) skips the picker.

## `←` opens the session list

On an empty composer `←` opens the [session list](../reference/tui.md#session-list),
and `/sessions` does the same. It applies only when sessions run in detached
hosts (the default): with `detach = false` or `CRAZE_DETACH=0` the key reaches
the composer as it did in v0.0.1.

## `--agent-bin` and `CRAZE_AGENT_BIN`

`--agent-bin` and `CRAZE_AGENT_BIN` now apply only to the launch's own
provider: the one the command line resolved (`--provider`, `$CRAZE_PROVIDER`,
`provider` in `config.toml`, then cursor), or the loaded session's for a
`--continue` or `--resume`. A session of another provider, one the picker or the
session list starts, or one the hub creates, never runs the binary a launch
named for its own. To set a provider's binary for good, use `[agents]` in
`config.toml` with an absolute path:

```toml
[agents]
cursor = "/opt/cursor/bin/cursor-agent"
```

See [Agent binaries](../reference/configuration.md#agent-binaries).

## `seq` in `prompt --json`

Every event `craze prompt --json` prints now carries a `seq`, the number the
journal and the control socket use for it. It is an added field: a reader that
ignores unknown fields is unaffected. See [JSON events](../reference/cli.md#json-events).

## New directories

craze now also creates, all `0700` with `0600` files, and only when it needs
them:

| Where | Holds |
|-------|-------|
| `~/.craze/journal/` | [the journals](#the-journal) |
| `~/.craze/native/` | the native provider's keys (`providers.toml`), `models.toml`, `recent.json`, and the ChatGPT plan's tokens (`auth/chatgpt.json`); native session transcripts (`sessions/`); created on first use |
| `~/.craze/attachments/` | images pasted into the composer, swept after seven days |
| `~/.cache/craze/` | the host registry, the hub's record, locks, host logs and the model catalog cache; under your own `$HOME`, not `CRAZE_HOME` |
| `$XDG_RUNTIME_DIR/craze/<ns>/` | [the sockets](#the-control-socket) |

`~/.craze` itself moves with `CRAZE_HOME`; the cache and runtime directories do
not. A `~/.cache/craze` that already exists with a looser mode than `0700` is
refused, and craze never changes it: `chmod 700` it or remove it, or run with
`CRAZE_DETACH=0`. See [The craze directory](../reference/configuration.md#the-craze-directory).
