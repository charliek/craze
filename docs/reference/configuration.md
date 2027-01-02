# Configuration

craze persists the theme and the last successfully started **provider** in
`~/.craze/config.toml`, and, once a session has a prompt or a title, a row
about it in the session index (`~/.craze/sessions.jsonl`) that
`--continue`, `--resume` and `/rename` use — see [Session
index](#session-index). Every session also writes a [journal](#session-journal)
of what happened in it, which can contain secrets and can be turned off.
`config.toml` also holds the switches `journal`, `control_socket`, `detach`,
`host_idle_exit`, `host_idle_exit_unattended`, `terminal_title`, `background`, and `host_status`, the
[`provider_retries`](#native-provider-retries),
[`openai_transport`](#native-openai-transport), and
[`websearch`](#native-web-search) settings, the
[`[agents]`](#agent-binaries) table, and the
[`[compat.claude]`](#claude-content-compatclaude) table that says which of
Claude's own files a native session reads. Session flags (`--workspace`, `--model`, `--effort`, `--fast` / `--no-fast`,
`--force`, `--ask` / `--plan`, `--agent-bin`) are per-invocation; the agent
binary each ACP provider runs can also be set once, in [`[agents]`](#agent-binaries).

## Theme precedence

An explicit `--theme` beats the config file, which beats `craze-dark`.

| Source | When it wins |
|--------|----------------|
| `--theme <name>` | Flag was passed (including `--theme ""`) |
| `~/.craze/config.toml` | No `--theme` on the command line, and the file names a theme |
| `craze-dark` | Neither of the above |

## Presets

Craze offers eight presets. While it runs it sets your terminal's own default
background and text colours to the theme's and restores them when it exits;
`background = false` or `--no-background` leaves them alone — see [Terminal
colours](#terminal-colours).

| Name | Notes |
|------|-------|
| `craze-dark` | Default |
| `craze-light` | |
| `tokyo-night` | Aliases: `tokyonight`, `tokyo` |
| `dark` | |
| `light` | |
| `catppuccin` | |
| `gruvbox` | |
| `high-contrast` | Near-black background, brighter metadata and status text |

`craze` and `crazedark` are aliases for `craze-dark`; `crazelight` is an alias
for `craze-light`.

`Ctrl+G` or `/theme` opens a picker that repaints the live screen as
the cursor moves. When space permits, a sample below the names shows a prompt,
an exploration summary, a failed command and a diff. On shorter terminals the
picker shrinks to the names and controls so more of the transcript stays visible.
`Enter` saves the selected theme.
`Esc` restores the theme that was active when the picker opened. `/theme <name>` sets and saves one
directly.

## The craze directory

craze keeps its own files in one directory, `~/.craze` by default, under
fixed names:

| File | Holds |
|------|-------|
| `config.toml` | The saved theme, provider, and other settings — see [Config file](#config-file) |
| `sessions.jsonl` | The [session index](#session-index) |
| `skills/` | Your skills for craze alone, one `<name>/SKILL.md` each; craze reads it and never creates it — see [Native skills](#native-skills) |
| `journal/` | One directory per workspace of [session journals](#session-journal) |
| `attachments/` | The images pasted into the composer — see [Attachments](#attachments) |
| `claude-overage.json` | The claude overage guard's trip record, `{until, window, at}`: written when a claude session is stopped for billing extra usage, and refusing every claude start and prompt until `until` — see [Extra usage](../getting-started/claude.md#extra-usage-the-overage-guard). Absent until then; delete it to go on at once |
| `native/` | The native provider's files: `providers.toml` (your API keys), `models.toml`, `recent.json`, `websearch.json` (the remembered [web search](#native-web-search) choice), `credentials.toml` (the [stored web search key](#the-stored-web-search-key)), `auth/chatgpt.json` (the ChatGPT plan's tokens), the ChatGPT and Anthropic accounts' model lists, the sign-in log and `sessions/` (native session transcripts) — see [Native models and providers](#native-models-and-providers). Made on first use |

`CRAZE_HOME` moves the whole directory. With `CRAZE_HOME=/some/dir`, craze
reads and writes `/some/dir/config.toml`, `/some/dir/sessions.jsonl` and
`/some/dir/journal/` and nothing under `~/.craze`. A relative value stays
relative to the working directory craze runs in, and a leading `~` or `~/`
means your home directory. No variable moves a single file on its own.

`CRAZE_HOME` moves only craze's own directory, the skills in its `skills/`
included. The shared user-level skills (`~/.agents/skills`) and the plugin
caches craze scans (see [Slash commands](tui.md#slash-commands)) are still
found under `HOME`, so a test or a container that wants those isolated as well
sets `HOME` too.

Earlier builds read `CRAZE_CONFIG`, which named the config *file*. It has
been removed, not kept as an alias: while it is still set, `craze`,
`craze prompt`, and `craze frame` exit with status 2 and a message that names
it, before reading or writing anything. Unset it and set `CRAZE_HOME` to the
directory the file was in — `CRAZE_HOME=/some/dir` for `/some/dir/config.toml`.
A config file with any other name has to be renamed `config.toml`.

## Attachments

An image pasted into the TUI's composer (see [Images](tui.md#images)) is
processed and stored in `attachments/` inside the [craze
directory](#the-craze-directory): `~/.craze/attachments/`, or
`$CRAZE_HOME/attachments/`. The directory is created `0700` and holds only
files named `<16 hex digits>.<png|jpg|webp>`, mode `0600`, written atomically.
The name is the start of the content's SHA-256, so pasting the same image twice
stores one file. craze refuses to read from a directory that is a symlink, is
owned by another user, or has any mode other than exactly `0700`, and an attachment path in a
message that points anywhere else is sent to the agent as text, not read.

Every TUI start sweeps the directory, quietly: files older than seven days are
deleted, and then the oldest files go until at most 500 MiB is left.
Deleting the directory by hand is always safe; an image that has gone by the
time the message is sent goes as text saying `no longer available`. What the
agent receives is described under [what the agent
receives](tui.md#what-the-agent-receives).

## Config file

The saved theme lives in `config.toml` in the [craze
directory](#the-craze-directory), `~/.craze/config.toml` by default.

```toml
theme = "gruvbox"
provider = "grok"
```

craze rewrites the file only when a setting it saves (the theme or the provider)
changes; a start that leaves both as they are writes nothing. When it does
write, comments and layout are not kept; every key is, including keys craze
does not know. A file craze cannot parse is never
clobbered, and the save that refused to overwrite it is reported in the
transcript. A malformed file does not prevent startup; the theme falls back to
the default.

`craze frame` never reads this file, and never reads `$CRAZE_PROVIDER`. See
[Testing](../development/testing.md#craze-frame).

## Claude content: `[compat.claude]`

A native session reads the instruction, rule, command, plugin and sub-agent
persona files in Claude Code's layout (`AGENTS.md` and `CLAUDE.md`,
`.claude/rules`, `.claude/commands`, `.claude/agents`, and the Claude-enabled
plugins), so a repository set up for Claude Code behaves the same here. Skills
are the exception: they come from craze's own folders and the cross-agent ones
([Native skills](#native-skills)), not from `.claude/skills`. The
`[compat.claude]` table in `config.toml` turns each class off:

```toml
[compat.claude]
instructions = true   # AGENTS.md, CLAUDE.md and their companions, rules included
rules        = true   # .claude/rules, ~/.claude/rules
skills       = true   # this project's and your own skills (.craze/skills, .agents/skills, ~/.craze/skills, ~/.agents/skills)
commands     = true   # this project's and your own commands
plugins      = true   # what Claude-enabled plugins ship: skills, commands, personas
agents       = true   # sub-agent personas, from every source
```

Every key is a bool and defaults to `true`: a key that is absent, whether the
whole table is missing or only that key, leaves its class on, and so does a
`config.toml` craze cannot parse. A key written as `false` turns its class off
even in a table that leaves the others out (`rules = false` alone turns off
rules and nothing else). `false` stops a native session reading that class. `instructions = false` removes the
whole instructions section of the prompt, rules included, where `rules =
false` removes only the rule files. `skills` and `commands` govern this
project's and your own entries, a plugin's being `plugins`' alone. `agents =
false` removes the personas from all three of their sources, a plugin's
included.

A persona's `tools` and `disallowedTools` are read in Claude's vocabulary:
`Read`, `LS`, `Write`, `Edit`, `MultiEdit`, `Bash`, `Glob`, `Grep` and the
native ids name the child's file and shell tools, and a bare `WebSearch` or
`WebFetch` names `websearch` and `webfetch`, which the child has only when its
parent's session opened with web search on, not while the parent is still
undecided (see [Native web search](#native-web-search)); otherwise the names
are dropped silently. Tools craze has no counterpart
for (`TodoWrite`, `NotebookEdit`, `Task`, MCP names and the like) are dropped
silently too. Any other name, and any restricted entry in `tools`
(`Bash(git status:*)`, `WebFetch(domain:example.com)`), is reported in one line
and grants nothing, so a persona never gets more than it wrote; in
`disallowedTools` a restricted entry takes the whole tool away.

A value that is not a bool leaves the class on and adds one line to the
session's diagnostics: `config.toml compat.claude.<key> is not a bool; leaving
it on`. These keys fail open, unlike `journal` and `control_socket`: a typo
must not strip a repository's instructions out of a session. They affect the
native provider only; grok and the other agent providers read their own files. See [What the
model is told](tui.md#what-the-model-is-told) and [Slash
commands](tui.md#slash-commands) for what the classes contribute.

## Native skills

A native session finds skills itself. It reads four folders, each holding one
`<name>/SKILL.md` per skill, in this order:

| Folder | Holds |
|--------|-------|
| `.craze/skills` | This project's skills for craze alone |
| `.agents/skills` | This project's skills for every agent that reads the [Agent Skills](https://agentskills.io) layout |
| `~/.craze/skills` | Your skills for craze alone (`$CRAZE_HOME/skills` when `CRAZE_HOME` is set) |
| `~/.agents/skills` | Your skills for every agent |

The two project folders are read in the repository root and in every directory
from there down to the one craze started in. Then come the skills that plugins
enabled in Claude Code ship. When the two project folders, or your own two,
hold different skills of one name, the one in `.craze/skills` is used, so you
can give craze its own version of a shared skill. A project skill and one of
yours with the same name are both offered, as `/project:<name>` and
`/user:<name>`.

Each folder is read one level deep: a `SKILL.md` nested further down belongs to
the skill above it and is not a skill of its own. In your own two folders a
skill may be a symlink to a directory elsewhere, which is how `npx skills add
-g` and a dotfiles checkout lay them out; a project's symlinks are not
followed. A skill reached twice is read once.

craze does not read `.claude/skills` or `~/.claude/skills`. To use a skill from
there, move or link it into one of the folders above. The other providers
(grok, claude, antigravity, codex) find their own skills, and this section does
not apply to them.

`skills = false` under [`[compat.claude]`](#claude-content-compatclaude) turns
all four folders off. To turn one skill off, see the next section.

## Skill switches: `[skills.overrides]`

The `[skills.overrides]` table in `config.toml` turns single skills and
commands off, or keeps the model from starting them, in native sessions:

```toml
[skills.overrides]
deploy             = "manual"   # runs only when you type /deploy
"craze:craze"      = "off"      # one skill of a plugin
pdf                = "off"      # your own and this project's pdf
"project:pdf"      = "auto"     # but this project's stays on
```

| State | The model can start it | In the slash menu |
|-------|------------------------|-------------------|
| `"auto"` | yes | yes |
| `"manual"` | no | yes |
| `"off"` | no | no |

A skill with no line is `"auto"`.

- **Names.** A bare name covers this project's entry and your own. The full
  names `project:<name>`, `user:<name>` and `<plugin>:<name>` cover one source,
  and a full name's line beats a bare one's. A plugin's skill answers only to
  its full name. Case does not matter.
- **The table only takes away.** A skill whose own file says
  `disable-model-invocation: true` or `user-invocable: false` stays that way
  under `"auto"`.
- **Turning one off renames nothing.** Two skills called `deploy` are
  `/project:deploy` and `/user:deploy`, and turning one off leaves the other
  under its full name. A skill of yours that another of the same name already
  hides (in `.agents/skills` behind `.craze/skills`, say) does not come back.
- **Typing the name of one that is off** sends your message to the model as
  plain text, with a line saying that it is off and how to turn it on (on
  stderr for `craze prompt`). A message added to a turn already running gets no such line.
- **Files under `.claude/commands`** are switched the same way, by the same
  names.
- **New sessions only.** A session's skills are settled when it starts or is
  resumed.
- [`craze skill list`](cli.md#craze-skill-list) shows every skill with its
  state and what decided it, and [`craze skill set`](cli.md#craze-skill-set)
  changes one without touching the rest of the file.
- A value that is none of the three is ignored, with a line on craze's
  diagnostics, and a name that matches nothing does nothing.

craze does not read Claude Code's own `skillOverrides` setting, and no other
provider reads this table: grok, claude, antigravity and codex each have their
own way to turn a skill off.

## Session index

`~/.craze/sessions.jsonl` is the on-disk index behind `--continue`,
`--resume` and `/rename` (see [CLI](cli.md#-continue-and-resume) and
[TUI](tui.md#resuming-a-session)). It is **always the sibling of the config
file** in the [craze directory](#the-craze-directory), so `CRAZE_HOME` carries
the index along with the config, and `craze frame`, which isolates `HOME` and
unsets `CRAZE_HOME` for its run, isolates it too. There is no separate
environment variable for it.

One JSON object per line:

```json
{"sessionId":"…","provider":"grok","cwd":"/abs/workspace","title":"fix flaky pty test","pinned":false,"crazeId":"…","createdAt":"2026-09-15T22:04:11.5Z","updatedAt":"2026-09-16T00:12:03.2Z"}
```

- `sessionId` is the **provider's** id for the session, and it changes with
  every load into a new agent session. `crazeId` is craze's own durable id:
  the engine mints it and carries it back in on every load, so it survives a
  load and a host restart. A row an older craze wrote has none and gains one
  on its next write; a newer craze's row is read by an older one, which keeps
  the key.

- `cwd` is matched by exact string against the workspace's absolute path —
  no symlink resolution — so a session started from one path is not offered
  under another that resolves to the same directory.
- `title` is the session's stored name: the agent's own title, the first
  line of the first prompt as a fallback, or a `/rename` — or the title the
  session was created with ([`craze new --title`](cli.md#craze-new), a
  [`session.create`](protocol.md#sessioncreate) `title`), written as a
  `/rename`'s is. `pinned` marks a `/rename` (or that created title), which
  always wins over a later agent title.
- A row exists only once there is something to show it for: craze creates
  it on the session's first prompt or its first agent-supplied title,
  whichever comes first — never merely on start, unless the session was
  created with a title, whose row is written as soon as the session has
  started — so a session started and quit without a prompt or a title leaves
  nothing behind.
- The index is capped at 500 rows; a write past the cap drops the oldest
  rows by `updatedAt`.
- An unknown provider id already in the file (written by a newer craze) is
  kept on disk but never offered by `--continue` or `--resume`. So is a row
  of the retired `cursor` provider; one named by its whole id
  ([`craze new --load`](cli.md#craze-new-load), `craze serve --load`,
  `craze send`) is refused, exit 1, with what to run instead: `that session's provider
  "cursor" is not one this craze can resume; Cursor's models now run on grok:
  --provider grok --model composer-2.5`. No row is rewritten or removed.
- `craze prompt` never writes to the index — headless sessions are not
  resumable.
- `unattended` marks a session craze started for no one to attend —
  [`craze new --wait`](cli.md#craze-new-wait)'s, the way a coding agent
  hands craze a task — with the settings it started with, which
  [`craze send`](cli.md#craze-send) passes again when it loads the session
  after it has ended:

    ```json
    {"sessionId":"…","provider":"grok","cwd":"/abs/workspace","title":"fix the test","pinned":false,"crazeId":"…","unattended":{"mode":"plan","permissionMode":"bypass","model":"composer-2.5","effort":""},"createdAt":"…","updatedAt":"…"}
    ```

    `mode` is `""`, `plan` or `ask`; `permissionMode` `bypass` (the default)
    or `prompt` (`--no-force`); `model` and `effort` as they were given, `""`
    when they were not. The key is there only on such a session's rows. It is
    never removed or changed once written, and a row of the same session
    written later — loaded into a new agent session — carries it too. It
    records how the session started, not how it runs next: opening it from
    `--resume` or the session list, or `craze send` to a session of your own,
    runs an ordinary interactive session.

    A row marked `unattended` is a **sub-agent's session**: `--continue` (and
    `craze serve -c`) skips it and loads the newest session that is not one,
    the `--resume` picker lists such rows after the others, the picker and the
    session list tag them `sub-agent`, and when the index reaches its 500-row
    cap they are dropped before any other row (the oldest first).
- `webSearch` is the [web search](#native-web-search) choice a session was
  created with: `"on"` for `--web-search`, `"off"` for `--no-web-search`
  ([`craze new --wait`](cli.md#web-search-flags) or `craze serve`, attended or
  not), and no key when neither was given:

    ```json
    {"sessionId":"…","provider":"native","cwd":"/abs/workspace","title":"look it up","pinned":false,"crazeId":"…","webSearch":"on","createdAt":"…","updatedAt":"…"}
    ```

    Unlike `unattended` it marks nothing about who runs the session; it is
    what every load applies — a `craze send` reload, a `craze new --load`
    reopen, `--continue`, `--resume`, the session list — whoever opens it:
    `off` always holds, and `on` holds unless `config.toml` has turned web
    search off since (a load nobody attends is then refused; a person's
    resume opens without web tools, with a line saying why). It is never
    removed or changed once written, a row of the same session written later
    carries it too, and `craze send` has no flag to change it. A value other
    than `on` or `off` (a later craze's) is read as none and kept.
- `model` is the model a [claude session](#the-claude-provider) was last on,
  written with every write of its row and changed as `/model` changes it;
  every other provider's rows have no key. A resume of the row asks the
  adapter for it again unless `--model` names one. A value that is not a
  string is read as none and kept.
- `effort` is the effort a claude session was last at, written and read the
  same way as `model`: changed as `/effort` (or the model picker) changes it,
  asked for again by a resume unless `--effort` names one, absent from every
  other provider's rows.

**A `--continue` or `--resume` never changes the persisted default
provider.** Loading yesterday's grok thread is not a decision about
tomorrow's default: `provider` in `config.toml` is only touched when
`--provider` was passed explicitly alongside `--continue`/`--resume`, the
same as an ordinary run.

## Session journal

Every session craze starts writes a journal of what happened in it, one JSON
object per line, under the [craze directory](#the-craze-directory):

```
~/.craze/journal/--home-me-src-app--/20260919T225929Z_01a0bbe5-69b4-79de-b75c-483a15b73d78.jsonl
```

The directory below `journal/` is the workspace's own path with its separators
turned into dashes, wrapped in `--…--` — the same name the native harness gives
that workspace's session store, so the two pair by eye. The file name is the
UTC time the session was built and its incarnation id, minted once per run of
a session, which the first line of the file repeats as `incarnation`. It is not
the craze session id that `craze ps` shows; that id is in the file's
`craze_session` diag line.

**One file per session, and no process ever appends to a file another process
wrote.** A `craze prompt` run leaves one; a TUI run leaves one per session it
starts. `--continue` and `--resume` start a *new* session, so they get a new
file, into which the agent's replay of the earlier conversation is written
again, flagged as replay; the earlier file is never touched. The file is
created with the first line worth writing, so a craze that is opened and quit
without ever starting a session leaves nothing behind. `craze frame` never
journals.

| Line | Holds |
|------|-------|
| `header` | Format and codec versions, the incarnation id, the craze version, OS and architecture, the provider, the agent binary asked for, the workspace, `force`, `interactive`, `mode`, and the pid |
| `session` | The provider's own session id, the id it was loaded from on a resume, and the binary craze actually spawned |
| `event` | One line per event the session emitted, with its `seq` and the whole event — the same numbers `craze prompt --json` prints (see [CLI](cli.md#json-events)) |
| `prompt` / `prompt_end` | Your prompt or interjection **as typed**, before craze expanded any slash command into it; then how that turn ended — stop reason, or error class and message, and its duration |
| `diag` | Everything that is not transcript: the agent's own stderr, a start that failed, a start setting (`--effort`, `--fast`) that could not be applied, an event too large to record, a reader craze dropped, and the line that closes the file |
| `gap` | Written when the journal could not keep up: exactly what was lost, so a reader is never quietly short of events |

A native step that fails and is [sent again](#native-provider-retries) leaves a
`step_retry` `diag` beside its `event`: the turn, the step, the attempt, the
reason, the wait, and the sub-agent if it was a child's. It is the one record of an
attempt that may have spent something no usage report holds.

A journal never slows a turn down and never fails a session. If it falls
behind, it records what it lost as a `gap` rather than skipping it quietly; if
a write fails outright — a full disk — journaling stops for that session and
craze says so once on stderr. The session itself carries on either way.

### Journals can contain secrets

The journal itself adds no redaction: it records what the session admitted.
Native already replaces the provider keys it knows with
`[craze:redacted-credential]` — in a `!` command's output before the prompt is
recorded, and in its tools' results — but any other secret can be on disk in
plain text: a token you type, a credential craze does not know in a shell
command's output, a file the agent read, an error message. That is the point of the record, and it is why the files are
`0600` in `0700` directories, both *no broader than*: a restrictive umask
narrows them further, and a directory that already exists is used as it is,
never tightened. Treat a journal as being as sensitive as the session it came
from.

craze never uploads a journal, or any part of one, anywhere. They are local
files. A running session reads its own journal back — that is how a client
that reconnects is given the events it missed — but craze does not read a file
from an earlier run: once a session ends, its journal is only there for you.

craze does not prune them yet either: they accumulate until you delete them. As
a sense of scale, a measured turn with one tool call cost about 50 KB against
grok, which streams its reply token by token; a long turn costs more.

### Turning it off

`journal = false` in `config.toml`, or `CRAZE_JOURNAL=0` (or `false`) for one
run, and craze writes no journal and creates no `journal` directory. Either
switch turns it off on its own, and neither can turn it on against the other:
`CRAZE_JOURNAL=1` does not defeat `journal = false`.

**The opt-out fails closed**, as `control_socket` and `detach` do, unlike
`terminal_title`, `background` and `host_status`, which fail open. A
journal holds prompts and tool output, so anything craze cannot read as a
plain `true` means *off*, not on: a `config.toml` it cannot read or parse, a
`journal` key that is not a bool (`journal = "false"` is a string), and a
`CRAZE_JOURNAL` it cannot read as a bool. Each of those prints one line saying
so; an explicit `false` is your own choice and is silent. Journaling is on only
when the config parsed and `journal` is absent or exactly `true`.

## The control socket

Every host binds a Unix-domain control socket and serves its session over it
— what [`craze bridge`](cli.md#craze-bridge) and [`craze
attach`](cli.md#craze-attach) dial into. The host is the detached [`craze
serve`](cli.md#craze-serve) the ordinary `craze` spawns (see [Detached
hosts](#detached-hosts)), or, with detaching off, the TUI's own process. See the
[protocol reference](protocol.md#reaching-a-host) for the runtime namespace,
the registry, and where the socket itself lives; the registry and its locks
sit under the bridge process's own `$HOME`, not `CRAZE_HOME` — an SSH login
is **assumed** to share that `$HOME` with the tab that started the host,
true for an ordinary SSH login as the same user, whatever the tab had set
for the other variables. Binding
happens only once a run is actually starting a host or a TUI: a `--continue`
[refused by SQ16](cli.md#a-session-already-running-in-another-craze) binds
nothing.

`control_socket = false` in `config.toml`, or `CRAZE_CONTROL_SOCKET=0` (or
`false`) for one run, turns it off; a craze with no socket serves nothing for
another process to reach, though the session's own SQ16 lock is still taken
either way — it does not depend on the socket.

**The opt-out fails closed**, [the journal's](#session-journal) own rule and
for the same reason: this is an access switch, so anything craze cannot read
as a plain `true` means *off*. `CRAZE_CONTROL_SOCKET`, when set, decides
**alone**: an unreadable-as-bool value turns the socket off with its own one
line on stderr, and `config.toml` is then not even read, so at most that one
line prints. Only when `CRAZE_CONTROL_SOCKET` is unset (or reads as true)
does `config.toml` get read at all, and there the same rule applies — a
`config.toml` it cannot read or parse, or a `control_socket` key that is not
a bool, prints its own one line. An explicit `false`, from either switch, is
your own choice and is silent. The socket is served only when the config
parsed and `control_socket` is absent or exactly `true`, *and*
`CRAZE_CONTROL_SOCKET` (when set) reads as true — either switch turning it
off is final; neither can turn it back on against the other.

A failure to *bind* at all — the runtime directory is unusable, or the
socket's own path would be too long for `sun_path` — is not the opt-out and
is not a privacy switch: it prints one line, `craze: control socket off:
<why>`, embedding the underlying error's own text as is — in the ordinary
case that is one stderr line, but nothing here promises the error text
itself is free of a line break (a runtime path containing one, say). On the
in-process path (`CRAZE_DETACH=0`, `detach = false`) the run carries on
exactly as it would with the opt-out set. A [detached](#detached-hosts)
session cannot: its host exists to serve that socket, so `craze serve` fails
to start and the TUI shows the failure (`craze: the session host could not
start: …; CRAZE_DETACH=0 runs sessions inside craze instead`) and exits 1 when
dismissed. `CRAZE_RUNTIME_DIR` (below) is the fix when the reason is length;
`CRAZE_DETACH=0` runs the session inside craze meanwhile.

## Detached hosts

By default the ordinary `craze` runs the session in a detached host — [`craze
serve`](cli.md#craze-serve), in a session of its own — and the TUI is that
host's client, so [the session outlives the
terminal](cli.md#sessions-outlive-their-terminal). Three switches turn that
off and run the session inside the TUI's own process, as craze did before:

- `detach = false` in `config.toml`.
- `CRAZE_DETACH=0` (or `false`) for one run. It cannot turn detaching on
  against `detach = false`.
- `control_socket = false`, or `CRAZE_CONTROL_SOCKET=0`: a detached host is
  reachable only through its socket, so with the socket off detaching is off
  too, silently (the [control socket](#the-control-socket)'s own switches
  speak for it).

**The opt-out fails closed onto the in-process path**, like the other access
switches on this page: anything craze cannot read as a plain `true` means
*off* — a `config.toml` it cannot read or parse, a `detach` key that is not a
bool, a `CRAZE_DETACH` that is not a bool. Each prints one line
(`craze: detached sessions off: <why>`); an explicit `false` is your own
choice and is silent. `CRAZE_DETACH` is read trimmed, and empty counts as
unset.

With detaching off, closing the terminal ends the session, and there is no
agent view of it beyond the run's own control socket.

### Host idle exit

`host_idle_exit` in `config.toml` says how long a detached host may sit idle
before it exits on its own, saving the session like any stop (it stays
resumable with `craze -c`):

```toml
host_idle_exit = "1h"      # the default
host_idle_exit = "20m"     # any Go duration: "90m", "2h30m", "45s"
host_idle_exit = "0"       # exit as soon as the host is eligible
host_idle_exit = "never"   # any case; never exit for being idle
```

The value is a string. An absent key is `"1h"`, silently; a file that cannot
be read or parsed, a value that is not a string, or one that is neither a
duration nor `never` (or is negative) is also `"1h"`, with one line in the
host's log. The host reads it once, as it starts.

**Idle** means both: no client attached, and nothing in flight. A client is
one attached to the session (a `craze attach`, a TUI, a bridge); the session
list's polling does not count, nor does a peer that has half-closed its
connection. Something in flight is a turn, a queued prompt or setting, a
send-now armed, an open ask (a permission or a question: **an ask pins its
host until someone answers it or the session is stopped**), a sub-agent or a
background child running, or a session still starting or replaying. Any of
those, at any one-second look, restarts the clock, as does a turn that
ended since the last look. The stop is decided atomically: the host refuses
new work while it counts, so a client that attaches at that instant is either
counted or refused, never half-attached.

Three cases have their own limit:

- **A startup grace.** The clock does not start until a client has attached
  or 60 seconds have passed since the host started, so a host spawned for a
  client that has not dialled yet is not reaped first.
- **Never prompted: five minutes at most.** A session that has had no prompt
  has nothing to resume, so its limit is the smaller of `host_idle_exit` and
  five minutes — a loaded session nobody has prompted included.
- **A failed start: none.** A host whose session could not start (an auth
  failure, say) stays only long enough for its launcher to attach and be told
  why; its limit is 0, even under `"never"`.

**A host a waiting command started has its own limit.** `host_idle_exit_unattended`
applies to a host started unattended (by `craze new --wait`, or by `craze send`
reloading such a session), and is fixed as the host starts:

```toml
host_idle_exit_unattended = "10m"     # the default
host_idle_exit_unattended = "2m"      # the same forms as host_idle_exit
host_idle_exit_unattended = "never"   # never exit for being idle
```

Its value is read as `host_idle_exit`'s is, falling back to `"10m"`. The rest of this
section applies, with these differences:

- **A waiter attached pins it**, as any client attached does: `craze wait` or `--wait`
  following a turn. After the last client detaches, the clock starts again.
- **An open ask does not pin it.** A permission under `--no-force` that nobody answers
  ends with the session once the clock runs out. The clock counts from when the ask
  opened or the last client left, whichever is later, and an ask has no timeout of its
  own, so that limit is all it gets. Precisely, the clock restarts at the first
  one-second look that sees the ask. What the ask holds up does not count either: its
  turn, the prompts queued behind it, any sub-agent running, and background work the
  parent can't deliver while it waits, all cut off with it. A client attached still pins
  it, as above.
- **Never prompted: five minutes at most**, and **a failed start: none**, as above.

**A session under [`--exit-after-turn`](cli.md#ending-with-the-turn)'s fence**, whatever
host it runs on, has at most `host_idle_exit_unattended`, and an open ask does not pin
it: this is what ends it if its waiter dies first. Under `"never"` the fence adds no
limit, and a host's own `host_idle_exit` stands.

Independently of the limit, a host whose socket file or registry entry has
vanished (`/run/user` removed at the last logout, a registry swept by hand)
stops at once, the ordinary way: it can no longer be reached, and stopping
saves the session. On a machine people also log in to, `CRAZE_RUNTIME_DIR` set
to a directory outside `/run/user` ([below](#environment)) keeps a
logout from stopping hosts mid-turn this way. It does not stop logind itself
killing them where `logind.conf` sets `KillUserProcesses=yes`: a host started
from a login session stays in that session's cgroup, which `setsid` does not
leave.

### Host logs

A detached host writes its own diagnostics, its crash output and its agent's
stderr to `~/.cache/craze/host-logs/<hostId>.log` (under the process's own
`$HOME`, beside the [registry](protocol.md#the-registry) — not `CRAZE_HOME`).
The launcher names it whenever a host could not start. A spawned host's
`--log` is always that file; `craze serve` run by hand logs to stderr unless
`--log` says otherwise.

- The log is **rotated once**: at 4 MiB the current file becomes
  `<hostId>.log.1` (replacing an older one), and a new `<hostId>.log` starts.
- Beside it, `<hostId>.pgids` records the process groups the host is running: its
  native shell commands, each crossed off when it has ended, and its agents, which stay
  until its teardown. It is how [what a dead host leaves
  running](cli.md#what-a-dead-host-leaves-running) gets ended. It goes when that is
  done, or when the host stops cleanly. The log sweep below never touches it, because
  an old record can still name something running. One nothing can act on (from another
  boot or PID namespace, or whose host or groups cannot be read) goes after 7 days, and
  a line with no owner, from an older craze, goes after 10 minutes once its host's lock
  is free.
- `<hostId>.stop` is written as a host begins to stop, saying why, which turn was
  running and which process wrote it, and stays behind it: it is how a waiting command
  that lost its stream tells a stop from a crash. It counts only for the process it
  names. A later host at the same id writes over it if that host stops; otherwise it
  goes with the host's logs.
- Every host **sweeps the directory as it starts**: the files of a host that
  is gone (decided by its own host lock, never by its registry entry) and that
  nobody has touched for 7 days are removed: its logs, its `.stop`, and any temporary
  a rewrite of its `.pgids` left. A live host's files are never removed, whatever
  their age.
- The directory is `0700`, and a `--log` inside it must be named for the host
  that opens it.

A host's log can hold what its agent printed to stderr; treat it like the
[journal](#session-journal).

A start that fails because its agent exited — with a non-zero status or a
signal, after craze sent it `initialize` — also carries **the agent's last
non-blank stderr lines** in its error, from the stderr craze had captured when
the failed start collected it — first waiting up to half a second for its copy
of that stderr to finish — sanitized, folded onto one line with ` / `, at most
512 bytes (a longer last line keeps its end). They go wherever a
detached host's start failure goes: a client attached to it,
`session.create`'s `data.cause`, `craze new`'s line. An agent that exits
before craze sends `initialize`, or exits 0, gets craze's own error only. The
lines are **not redacted**: they are the end of what the host's log holds, and
an agent's stderr can hold a token, so only that tail leaves the log. This is
the detached host's alone: the in-process TUI (`detach = false`) and `craze
prompt` say craze's own error only, so the two TUIs word the same failed start
differently.

On macOS a host runs in the login session of whoever started it: a detached
TUI's host in its terminal's, a host the hub created in the hub's — and a hub
keeps the session of whichever command first started it, while any session
runs. The login keychain is unlocked only in the GUI login session, so an
agent that keeps its sign-in there may not start from a host outside it (one
started over `ssh`). craze does not judge that ahead of a start: no provider
is marked unavailable for it, and the start goes on. A host outside the login
session whose agent exited at its start ends its start error with a hint
saying so (`if the agent needs the login keychain, …`): for a host the hub
created it names the hub to stop (`kill <hub pid>` ends only the hub; no
session ends), and for one a TUI launched it says to start the session from
the login session's terminal.

### Model catalog cache

An agent provider — every one but native — names the models it offers only
once a session has started. So that the session list's [`/model`](tui.md#provider-and-model) can
offer them before one has, every detached host records the model catalog its
agent installs — at `session/new`, when a loaded session's replay ends, and
whenever the agent changes it — in `~/.cache/craze/catalogs/<provider>.json`
(under the process's own `$HOME`, beside the host logs — not `CRAZE_HOME`: the
catalog is your account's, whichever craze directory is in use). Native's
models are its model table and are never cached.

```json
{"version":1,"observedAt":"2026-09-30T12:00:00Z","provider":"grok",
 "models":[{"id":"composer-2.5","name":"Composer 2.5"}, …]}
```

- Each provider's file keeps **the newest observation**: a host takes
  `<provider>.lock` (an `flock`), reads the file's `observedAt`, and replaces
  the file — atomically — only when its own observation is newer, so of two
  hosts writing at once the older can never win by finishing last. A host
  writes only when the catalog differs from the one it last recorded, and
  never a catalog with a model the file cannot hold (no id, a name or id that
  is not one line): the whole observation is left out — the file keeps what it
  had — and the host's log names the model, rather than recording the rest as
  though it were the whole catalog.
- A file larger than 256 KiB, or one craze did not write (another version,
  another provider's, no models, text that is not one line), is ignored as if
  there were none, and the next write replaces it.
- The directory is `0700` and validated like the rest of `~/.cache/craze`; a
  failed write is one line in the host's log and never stops the session.
- It is only a list of choices, labelled with its age: deleting the directory
  is safe, and the next session of each provider writes it again.

## Terminal tab title

`terminal_title = false` in `config.toml` turns off every terminal tab-title
write (see [Tab title](tui.md#tab-title)); the default — including when the
key is absent or the file cannot be parsed — is `true`. `craze prompt` never
sets a tab title, and `craze frame` has no terminal to write one to.

## Host status

Inside a herdr pane or a roost tab, craze reports its own state to that host,
which then tracks craze like any other agent. That is all craze sends: its
state, a one-line reason (a card's header or an error's first line), and the
provider and model, never conversation content. A `--continue` or `--resume`
replay is not reported — the host first hears from craze when the restored
session is ready. The end of a turn reaches the host a quarter of a second after
the turn ends, so a message that drains from the queue the moment a turn ends
never shows as a finished turn in between.

Every exit craze can see — `/exit`, `Ctrl+D`, `Ctrl+C`, `SIGTERM`, and `SIGHUP`,
the terminal hangup a closed tab or window sends — releases the pane or tab
before the agent is shut down, waiting at most a second for the host to take
it, so an agent slow to exit cannot hold it. `SIGKILL` gives craze no
chance to, and leaves its last state in place until the pane or tab closes.

After the TUI exits, craze prints its own lines on stderr: a socket it could
not reach costs one `host status: herdr: …` or `host status: roost: …` line.
It prints the agent's own diagnostics too, but only when the run failed —
the session never started, the TUI run itself failed (a recovered panic
included), or the agent exited on its own. On a clean exit craze prints
nothing but its own lines.

### herdr

The pane's sidebar, `herdr agent list` and `herdr agent wait` see an agent named
`craze`: `idle` once the session is up and after each turn, `working` while a
turn runs, and `blocked` while a permission, question or plan card is waiting
on you — or when the session fails to start, or a turn ends in an error (until
the next send). A blocked state carries the one-line reason. The provider and
model go along as the pane's `provider` and `model` metadata tokens, which
craze clears when it releases the pane.

craze reports only when herdr's own variables say it is in a herdr pane:
`HERDR_ENV=1`, with `HERDR_SOCKET_PATH` and `HERDR_PANE_ID` both set.

If craze runs in a herdr pane but herdr never shows it, run
`herdr pane get <pane>`: an `agent_session` from another source (such as
`herdr:cursor`) means an agent hook tied the pane to its own session, and
herdr ignores craze's reports while it stands. A fresh pane has none.

### roost

craze claims the tab under the source `craze` when its agent session starts,
and the tab shows it the way it shows any agent: no agent state while the
session sits ready, `running` while a turn runs, `needs input` with a
notification while a permission, question or plan card is waiting on you, and
`failed` with a notification when a turn ends in an error (until the next
send); both notifications carry the one-line reason. A turn that ends normally
leaves the tab idle with a "Turn complete" notification; a turn you cancel
leaves it idle with none. `roostctl wait --state` sees the same states, a failed
turn as `needs_input`. The claim carries the `model`, `craze.provider` and
`version` metadata keys. A session that never starts has no session id to claim
the tab with, so roost hears nothing about it.

craze reports only when roost's own variables say it is in a roost tab:
`ROOST_SOCKET` set, and `ROOST_TAB_ID` a positive integer with nothing around
it — the same rule roost's own hooks apply.

`roostctl tab set-state` on craze's tab wins. roost drops every report craze
sends for that session from then on, craze never claims the tab back for it,
and one `host status: roost: …` line on stderr after exit names the tab's
owner. craze's next session — a new one in the same run, or the next run —
claims the tab again. `set-state none` is different: it leaves the tab with no
owner at all, which craze cannot tell from a restarted roost, so craze claims
the tab back when it next reports after finding it unowned.

### The agent's environment

**The agent loses each host's hook gate.** While craze reports to a host, the
agent it spawns (grok, say) gets craze's environment without the
one variable that host's agent integrations gate on: `HERDR_ENV` for herdr,
`ROOST_AGENT_HOOK` for roost. Otherwise a herdr or roost grok hook
installed on this machine would fire inside craze's child and take the pane or
tab from craze: herdr's would tie the pane to the agent's own session, and
herdr would silently ignore every report craze sends for the rest of the
session; roost's would claim the tab as `grok`. Everything else
stays — `HERDR_SOCKET_PATH`, `HERDR_PANE_ID` and `HERDR_BIN_PATH`, and
`ROOST_TAB_ID` and `ROOST_SOCKET` — so the `herdr` CLI and `roostctl` still
work from inside the agent. The cost is that herdr's agent skill, run inside
the child, believes it is not inside herdr, and roost's own agent hooks do
nothing inside the child.

`host_status = false` in `config.toml`, or `--no-host-status` on the command
line, turns reporting to both hosts off and leaves the agent's environment
whole, so the agent's own herdr and roost hooks work again. The default —
including when the key is absent or the file cannot be parsed — is `true`;
outside a herdr pane or roost tab there is nothing to report to either way.
`craze prompt` and `craze frame` never report.

## Terminal colours

The theme is more than craze's own cells: while craze runs it sets the
terminal's default background and text colours to the preset's (`OSC 11` and
`OSC 10`) and hands them back on exit (`OSC 111` and `OSC 110`), so the
picker's live preview moves the background too. The terminal's *configured*
defaults come back, not whatever colours happened to be set before craze
started.

`background = false` in `config.toml`, or `--no-background` on the command
line, turns that off: craze then draws on your terminal's own background and
writes none of those four sequences. The default — including when the key is
absent or the file cannot be parsed — is `true`, and only a literal `false`
disables it; there is no flag to force it back on. It is also off
automatically whenever craze is painting no colour at all (`NO_COLOR`,
`TERM=dumb`). A terminal that ignores `OSC 11` simply keeps its own
background; a hard kill (`SIGKILL`) leaves the theme's colours set until the
terminal is reset, the same as the tab title.

## Provider precedence

Ids are `grok`, `claude` ([The claude
provider](#the-claude-provider)), `antigravity` ([The antigravity
provider](#the-antigravity-provider)), `codex` ([The codex
provider](#the-codex-provider)) and `native`, in the order every list of them
takes. An empty string (`--provider ""`,
`$CRAZE_PROVIDER=""`, `provider = ""`) is unset, not unknown.

Every id is always offered in the startup picker, so the picker can never be
empty; a provider whose agent binary does not resolve is a row with a state,
not a missing row ([provider states](tui.md#provider-states)), and
`--provider <id>` works regardless of whether a binary resolves, failing at
spawn — `agent binary not found: …` — if it does not, as `craze prompt` and
`craze frame` do, since neither consults the picker. The picker asks the
question a session of the provider would ([Agent binaries](#agent-binaries)):
`[agents].<provider>`, else the provider's own name on `PATH` — and
`--agent-bin` or `$CRAZE_AGENT_BIN` only for the resolved default, since they
are that provider's binary. The override is then exclusive, so one pointing at
nothing marks that provider unavailable even when its binary is on `PATH`.
`native` runs in process (see [Native compaction](#native-compaction) below and
[Native sessions](tui.md#native-sessions)) — there is no binary to resolve.

For the TUI, `craze prompt` and `craze serve`, the first hit wins (`craze
providers` resolves the same default, without the flag; `craze providers
--hub` asks the hub instead):

1. `--provider <id>` when the flag was passed (`Changed`).
2. `$CRAZE_PROVIDER` if non-empty.
3. `provider` in `~/.craze/config.toml` if it is a known id.
4. `grok`.

Unknown `--provider` exits 2. Unknown env or config id warns and falls back to
grok (`craze: unknown provider "x", using grok`); the fallback is not written
back. After a successful `Start`, the TUI and `craze prompt` save the provider
that actually started (an explicit picker choice overwrites a stale unknown id;
`Esc` on the fallback default does not). A new session the TUI's session list
starts saves its provider too, unless it is that fallback and was not chosen
with the list's `/provider`: its host then resolves the same default itself
and saves nothing. The hub-backed creates — `craze new`, `craze new --wait`
and the hub — never read `$CRAZE_PROVIDER`: they read `provider` in this file
the same way, except that an unknown id is no default there: `craze new
--wait` with no `--provider` exits 1, and a hub `session.create` that names no
provider is `bad_request`.

**A retired id** is one craze used to have. `cursor` is the one: its models
now run on grok ([The cursor provider is
gone](../getting-started/upgrading.md#the-cursor-provider-is-gone)). It
resolves to its successor, grok, wherever the default is read, with a warning
that names its source:

```text
craze: provider "cursor" (config.toml) is retired — Cursor's models now run on grok; using grok. Set provider = "grok" or pick one with /provider.
```

Set as `$CRAZE_PROVIDER`, the line says `(CRAZE_PROVIDER)`. The variable is
read only by the commands that resolve a launch provider — the TUI, `craze
prompt`, `craze serve` and [`craze providers`](cli.md#craze-providers) (not
`--hub`) — and each prints the line: `craze prompt` and `craze providers` on
stderr, `craze serve` with its diagnostics (stderr, or its `--log`), and the
TUI on stderr once it exits, with craze's other diagnostics (its picker
preselects grok meanwhile). Set as `provider` in this file, it reaches those
four (when `$CRAZE_PROVIDER` is unset), which print it the same way, and
`craze new`, `craze new --wait` and the hub's `session.create`, which read
this file alone: `craze new` with no `--provider`, with or without `--wait`,
prints it once on stderr (its stdout, `--json`'s included, is unchanged); the
hub writes it to its log once per start, and
[`sessions.createOptions`](protocol.md#sessionscreateoptions) reports grok as
its default. It is a fallback like any other: not saved — nor by a new
session the TUI's session list starts on it without a `/provider` choice —
and the file is never rewritten, so the line comes back until you set
`provider = "grok"` or choose a provider in the picker or with the session
list's `/provider`. Named explicitly (`--provider` with `cursor`) it is
refused, exit 2, with what to run instead: `craze: unknown provider "cursor"
(want grok, claude, antigravity, codex, or native); Cursor's models now run
on grok: --provider grok --model composer-2.5`.

`--agent-bin` / `$CRAZE_AGENT_BIN` override the **binary** of the launch's own
provider ([Agent binaries](#agent-binaries)). They do not select the dialect.

## Agent binaries

Each external provider's agent binary can be set in `config.toml`, as an absolute
path:

```toml
[agents]
grok = "/home/me/.local/bin/grok"
claude = "/home/me/.local/bin/claude-agent-acp"
antigravity = "/home/me/.local/bin/agy"
codex = "/home/me/.local/bin/codex"
```

A `cursor` key, left from the retired cursor provider, is ignored without a
word, as any key that names no provider is.

A session of an external provider runs the first of:

1. `--agent-bin`, then
2. `$CRAZE_AGENT_BIN` — both **only when the session's provider is the
   launch's own**: the provider the command line resolved (`--provider`,
   `$CRAZE_PROVIDER`, `provider` in this file, `grok`), or, for a
   `--continue` or `--resume` load, the loaded session's;
3. `[agents].<provider>`;
4. the provider's own name on `PATH`: `grok` for grok, `claude-agent-acp`
   for claude, `agy` for antigravity, `codex` for codex. The unified grok
   build also installs itself under Cursor's old CLI names; craze looks for
   `grok` alone.

For claude these name the **adapter** alone. The `claude` it runs — Claude
Code itself — is `$CLAUDE_CODE_EXECUTABLE` when that is set, else `claude` on
`PATH` ([The claude provider](#the-claude-provider)).

So a session of any other provider — one the startup picker or the session
list starts, or a saved one of another provider the list resumes — never runs
the binary a launch named for its own: the launcher passes `--agent-bin` only
to a session host of the launch's own provider, and leaves `CRAZE_AGENT_BIN`
out of every other host's environment. [The hub](cli.md#the-hub) removes it
from its own environment, so a session it starts uses `[agents]` and
`PATH`.

A value that is not an absolute path (`bin/grok`, `~/bin/grok`) or not a
string is ignored, with one line on stderr naming it. A path that is set and
does not exist is not a fallback: that provider's sessions fail to start —
`agent binary not found: …` — as an `--agent-bin` naming nothing does.
`native` runs inside craze and has no key. `craze frame` never reads this
file.

## The claude provider

`claude` runs **your own Claude Code, on your Claude plan**, through
[`claude-agent-acp`](https://www.npmjs.com/package/@agentclientprotocol/claude-agent-acp),
the ACP project's bridge to Claude Code. craze spawns the adapter, and the
adapter runs your signed-in `claude`. craze holds no credential, never logs
you in, and reads nothing under `~/.claude`. It is listed after grok by
`craze providers`, the picker and `--help`, and reached with `--provider
claude` (or `provider = "claude"`, `CRAZE_PROVIDER=claude`). The
[getting-started page](../getting-started/claude.md) walks through the setup,
and its [overage guard](../getting-started/claude.md#extra-usage-the-overage-guard)
keeps a trip record, `claude-overage.json`, in craze's directory (`~/.craze`, or
`$CRAZE_HOME`).

### What it needs

- **The adapter**, `npm i -g @agentclientprotocol/claude-agent-acp` (Node 22
  or newer), found as [Agent binaries](#agent-binaries) says:
  `--agent-bin`, `$CRAZE_AGENT_BIN`, `[agents].claude`, then
  `claude-agent-acp` on `PATH`.
- **Claude Code**, `claude`, signed in with `claude auth login`. craze runs the
  one `$CLAUDE_CODE_EXECUTABLE` names when that is set — the way to point at a
  `claude` that is not on `PATH` — else `claude` on `PATH`, and always hands
  the adapter that same path, made absolute, in `CLAUDE_CODE_EXECUTABLE`. A
  relative path is read from the directory the craze command ran in, also
  for a session [the hub](cli.md#the-hub) starts elsewhere. `--agent-bin`,
  `$CRAZE_AGENT_BIN` and `[agents].claude` never pick it.
- **Versions.** craze refuses an adapter older than **0.107.0** or a Claude
  Code older than **2.1.322** (kind `config`, with the update command). The
  versions tested are adapter **0.107.3** and Claude Code **2.1.326**; a newer
  one is not refused.

### Plan only

A claude session starts only on a Claude Pro or Max plan, checked twice
before the first prompt:

1. **Before the spawn**, craze runs `claude --setting-sources "" auth status
   --json` in a fresh temporary directory (so no project's settings or
   helpers run), `claude-agent-acp --version` in the session's directory and
   `claude --version`, at once, five seconds each, ten in all. The saved login
   must be signed in, through `claude.ai`, first party, on a plan that is not
   `enterprise` (an enterprise seat can be billed by usage), with no API key
   beside it. Anything else fails the start with kind `auth`, naming what was
   found; a command that does not answer, or prints nothing craze can read,
   fails it with `start_failed`.
2. **After `initialize`**, the adapter — run in the session's directory, so it
   reads that project's settings — reports which login it would bill
   (`_auth/status_update`). craze waits up to ten seconds for it and goes on
   only for an account on a named plan that is not enterprise and not an
   OAuth token. An API key from an `apiKeyHelper` in your Claude settings, a
   cloud or gateway login, or an enterprise seat fails the start with `auth`
   (`an API key pays for this session, not your Claude plan: …`). No report at
   all fails it closed, with `start_failed`: `craze could not confirm which
   Claude login pays for this session`. A later report that fails the same
   rule ends the turn running with `auth` and stops the session: every prompt
   after it is refused with the same error.

### The environment

The adapter is spawned with your environment less what would bill a turn to
something other than your plan or tie it to another Claude Code session:

- a Claude Code session's identity (`CLAUDECODE`, `CLAUDE_CODE_SESSION_ID`,
  `CLAUDE_CODE_HOST_SESSION_ID`, `CLAUDE_CODE_CHILD_SESSION`,
  `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_MESSAGING_SOCKET`,
  `CLAUDE_CODE_MESSAGING_TOKEN`, `CLAUDE_CODE_EXECPATH`,
  `CLAUDE_CODE_DESKTOP_APP_VERSION`, `CLAUDE_CODE_ENTRYPOINT`,
  `CLAUDE_EFFORT`, `CLAUDE_PID`, `CLAUDE_AGENT_SDK_VERSION` and
  `ELECTRON_RUN_AS_NODE`), so a craze started from inside Claude Code does
  not join that session;
- credentials, clouds and gateways (`ANTHROPIC_API_KEY`,
  `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`,
  `ANTHROPIC_{BEDROCK,VERTEX,FOUNDRY}_BASE_URL`, `ANTHROPIC_CUSTOM_HEADERS`,
  `CLAUDE_CODE_USE_{BEDROCK,VERTEX,FOUNDRY}`, `CLAUDE_CODE_OAUTH_TOKEN`, every
  `CLAUDE_CODE_*_FILE_DESCRIPTOR`, `ANTHROPIC_PROFILE`,
  `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID` and
  `ANTHROPIC_IDENTITY_TOKEN_FILE`);
- model pins (`ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU,FABLE}_MODEL`,
  `ANTHROPIC_SMALL_FAST_MODEL`, `ANTHROPIC_CUSTOM_MODEL_OPTION`,
  `CLAUDE_MODEL_CONFIG` and `CLAUDE_CODE_SUBAGENT_MODEL`): craze owns the
  session's model.

It gains `CLAUDE_AGENT_ACP_PROTOCOL=v1`, `CLAUDE_CODE_EXECUTABLE` (the
`claude` above) and `CRAZE_SESSION_PROVIDER=claude`. **This is the process
environment only.** An `env` block in a Claude `settings.json`, managed policy
or an `apiKeyHelper` can still route billing elsewhere; the login check after
`initialize` is what catches those the adapter reports.

### What craze sets

Your Claude Code setup — settings, hooks, permission rules, `CLAUDE.md`,
skills and MCP servers — applies as it does in Claude Code, but for these:

- **The start mode.** A new session starts in Manual (`default`), or in
  `plan` under `--plan`, whatever `permissions.defaultMode` says; a resumed
  one is loaded in Manual (or `plan`), so a session last left in bypass
  permissions comes back asking. A mode the adapter does not take is set once
  more, and the start fails (`config`) if it still differs. Claude has no ask
  mode: `--ask` fails with `mode ask is not advertised`.
- **Fast mode stays off.** It bills as extra usage on a Claude plan: `--fast`
  is refused (exit 2) — on `craze new` with no `--provider` too, when the
  default it would start is claude — the model picker offers no fast tab, and
  craze turns it off again whenever it finds it on, holding the next prompt
  until it is off; a resumed session has it set off once whatever the load
  said. A reset not confirmed within 20 seconds stops the session. A session where it will not go off fails to start
  (`config`); a running one where it will not stops, the turn running ending
  with `config` and every later prompt refused the same way.
- **An unattended session** (`craze new --wait`) is started without
  `ScheduleWakeup`, `Monitor` and `CronCreate`, which schedule work for after
  the host has exited.
- **The model and the effort are remembered.** A claude session's
  [index](#session-index) row records its model (`model`) and its effort
  (`effort`), and a resume asks for each again, unless `--model` or
  `--effort` names one; a model or an effort the adapter no longer takes
  leaves a note and the session runs on the adapter's.
- **`--force`** answers a permission with the option that allows that one
  call, never the one that saves a permanent rule into your Claude settings;
  a request with no such option shows its card.

## The antigravity provider

`antigravity` runs **Google's Antigravity CLI, `agy`, on your Antigravity
plan**, over ACP: craze spawns `agy acp` and `agy` runs the agent, with its own
tools, skills and models (Gemini 4 Neon, Argon and Hydrogen among them). craze
holds no credential, never logs you in, and uses your own `agy` login and
`$HOME`. It is listed after claude and before native by `craze providers`, the
picker and `--help`, and reached with `--provider antigravity` (or `provider =
"antigravity"`, `CRAZE_PROVIDER=antigravity`). The versions tested are `agy`
**1.5.14**; craze does not check the version, and a newer or older one is not
refused.

### What it needs

- **`agy`**, found as [Agent binaries](#agent-binaries) says: `--agent-bin`,
  `$CRAZE_AGENT_BIN`, `[agents].antigravity`, then `agy` on `PATH`. A missing
  one is `unavailable` in the picker and `craze providers`, with `install agy,
  or set [agents].antigravity in …`.
- **A sign-in.** craze never calls `authenticate` (every method `agy` offers is
  interactive, or needs a key or application default credentials). Sign in
  once, in a terminal, with `agy acp --login`, which prints a URL and reads a
  pasted code. A logged-out `agy` answers `Authentication required` (JSON-RPC
  `-32000`) to the first `session/new`, `session/load` or prompt, and craze
  fails the start, or ends the turn, with kind `auth`:
  ``agent: Authentication required (run `agy acp --login`)``. A `-32000` with
  any other message is left as `agy` said it.

### What craze sets

- **The command.** Under craze's default `--force`, `agy acp
  --dangerously-skip-permissions`; under `--no-force`, `agy acp`. The installed agent controls permission requests. In 1.5.18, shell commands and
  file edits can run without a permission card even under `--no-force`. Questions and
  plan mode behave the same either way. craze adds no `--process-per-session`,
  no `--gemini-dir` and no environment but `CRAZE_SESSION_PROVIDER=antigravity`.
- **Models.** `agy` lists each model several times, once per effort
  (`gemini-4-neon-high`); craze shows the nine base models the `model` option
  offers (`gemini-4-neon` is `agy`'s default), and the effort as its own
  control: `agy`'s `thought_level` option, `low`, `medium`, `high` and `xhigh`
  (`xhigh` on Neon and Hydrogen only). A model with no effort option, such as
  `gpt-oss-120b-medium` and the orchestrator models, shows no `/effort`.
  `--model gemini-4-neon-high` still works: `agy` splits it into a model and a
  level.
- **Modes.** `default`, `accept-edits` and `auto` are implement modes and
  `plan` is the plan mode; `Shift+Tab` cycles all four. `agy` has no
  read-only mode, so `--ask` fails **before the spawn** with `mode ask is not
  advertised` (kind `config`), and `/ask` is refused with the same words.
- **Plan mode.** A plan-mode turn writes its plan as a markdown file under
  `agy`'s brain directory and ends; `agy` sends no plan card and asks nothing.
  The composer offers `Enter implements this plan`: accepting it leaves plan
  mode for `default` and sends `Implement the plan above.` `agy`'s plan
  discipline is its own: craze does not stop a plan-mode turn from editing.
- **Questions.** `agy`'s questions arrive as question cards (the free-text
  answer goes back as the question's "other" answer); `Esc` skips one, which
  `agy` reads as "User Skipped". An unattended session answers with the
  first option.
- **Skills and slash commands** are `agy`'s: it advertises its built-in and
  workspace skills in its command list and expands them itself, so craze scans
  no skill directories for it. craze's own commands (`/plan` among them) win a
  name clash.
- **The model and the effort are remembered.** An antigravity session's
  [index](#session-index) row records its model and its effort, and a resume
  asks for each again after `session/load`, because `agy` ignores a model or
  effort in the load request and answers on its default (`gemini-4-neon`,
  `high`). `--model` on the resume names the model (no recorded value is then
  applied, and the effort is the model's default unless `--effort` is given);
  `--effort` alone keeps the recorded model. A value `agy` refuses leaves one
  note saying so, and the session runs on `agy`'s value; the start does not
  fail.

### What it does not do

- **A stale session loads empty.** `agy` answers a load of a session id it no
  longer has with an empty session and no error. craze loads only ids its own
  index holds, so this is a session deleted outside craze: it comes back with
  no history, where every other provider refuses. craze cannot tell the two
  apart.
- **Asynchronous sub-agents can outlive their turn.** `invoke_subagent`
  returns at once and the children run on in `agy`; a parent that ends its turn
  first leaves them running, and what they find reaches the session only if
  `agy` reports it in a later turn. In an unattended session (`craze new
  --wait`) the turn's result does not include them; the host keeps `agy` until
  its idle limit (ten minutes by default), or stops it at once under
  `--exit-after-turn`, and children still running then are lost. Their rows
  say `completed` at the turn's end all the same: a row stays running until its
  turn settles and then takes the turn's outcome (see [Sub-agents](tui.md#antigravity-sub-agents)).
- **The brain directory is assumed at `$HOME/.gemini/antigravity-cli/brain`.**
  craze tells `agy`'s plan file from its other artifacts by that path (the
  session's own `<session id>` directory under it); `agy` run with a custom
  gemini directory, which craze never passes, would show those writes as
  edits outside the workspace.
- **No fast toggle, no todo list, no plan card, no `/btw`, no mid-turn
  interjection, no usage or cost report, and no sub-agent transcript, stop or
  background row**: `agy` exposes none of them over ACP. craze lists no
  `agy`-native sessions (`session/list` is not used).
- **`ANTIGRAVITY_AGENT` outside an agent.** `agy` sets `ANTIGRAVITY_AGENT=1` in
  its shell commands, and craze reads it as the
  [caller marker](cli.md#starting-your-own-provider) of a standalone `agy`. If
  your terminal exports it without running `agy` (the Antigravity desktop app's
  may), `craze new --provider antigravity` from there is refused as
  self-delegation; `--allow-same-provider` starts it.

## The codex provider

`codex` runs **OpenAI's Codex CLI, `codex`, on your ChatGPT or OpenAI account**,
over Codex's native `codex app-server --listen stdio://` JSON-RPC 2.0 protocol
(not ACP): craze spawns `codex app-server --listen stdio://` and `codex` runs
the agent with its own tools, sandbox, skills, MCP servers and models
(`gpt-6.2-sol`, `gpt-6.3-astra`, `gpt-6-luna` and others). craze holds no
credential, never logs you in, and reads nothing under `~/.codex`. It is listed
after antigravity and before native by `craze providers`, the picker and
`--help`, and reached with `--provider codex` (or `provider = "codex"`,
`CRAZE_PROVIDER=codex`). The version tested is `codex-cli` **0.172.0**.

### What it needs

- **`codex`**, found as [Agent binaries](#agent-binaries) says: `--agent-bin`,
  `$CRAZE_AGENT_BIN`, `[agents].codex`, then `codex` on `PATH`. A missing one
  is `unavailable` in the picker and `craze providers`, with `install codex, or
  set [agents].codex in …`.
- **A sign-in or API key.** Sign in once with `codex login` (ChatGPT account),
  `codex login --with-api-key` (OpenAI API key — exporting `OPENAI_API_KEY`
  alone with an empty `CODEX_HOME` leaves `account/read` unauthenticated on
  `codex-cli` 0.172.0), or configure a custom Codex model provider whose
  `requiresOpenaiAuth` is `false`. On session start craze calls `account/read`:
  when `requiresOpenaiAuth` is `true` and `account` is empty, the session fails
  fast with kind `auth` (``codex is not signed in (run `codex login`, or `codex
  login --with-api-key` for API-key auth)``).

### What craze sets

- **The command and environment.** craze spawns `codex app-server --listen
  stdio://` with `experimentalApi: true` in `initialize` (required by Codex for
  plan mode and `requestUserInput`). craze strips inherited `CODEX_THREAD_ID`,
  `CODEX_SESSION_ID`, `CODEX_CI`, `CODEX_TOOL_CALL_ID`, and any
  `CODEX_SANDBOX_*` variables from the child environment (preserving
  `CODEX_HOME`, `OPENAI_API_KEY`, `CODEX_SANDBOX`, and `CODEX_MANAGED_BY_*`)
  and sets `CRAZE_SESSION_PROVIDER=codex`.
- **Models and effort.** craze reads `model/list` (paginated) on start and
  populates `/model` and `/effort` from each model's `supportedReasoningEfforts`
  and `defaultReasoningEffort` (including `ultra` on models such as
  `gpt-6.2-sol`). Switching models switches effort to the new model's default
  when the previous effort is not supported, and every turn sends the active
  model and effort explicitly.
- **Modes and hard OS read-only sandbox.** Codex exposes three modes —
  `agent`, `plan` and `ask` (`Shift+Tab` cycles all three):
  - `agent`: workspace-write sandbox; approval policy is `never` under craze's
    default `--force`, or `on-request` under `--no-force`.
  - `plan`: Codex's `plan` collaboration mode paired with Codex's OS-enforced
    `readOnly` sandbox and `approvalPolicy: "never"`. A plan-mode turn ends at
    the plan; in the TUI the composer offers `Enter implements this plan`,
    which switches back to `agent` (`default` collaboration mode) and sends
    `Implement the plan above.`
  - `ask`: Codex's `default` collaboration mode paired with Codex's OS-enforced
    `readOnly` sandbox (`readOnlyAccess: fullAccess`, `networkAccess: false`)
    and `approvalPolicy: "never"`, enforced on both shell commands and
    `apply_patch` — including when resuming a previously writable thread with
    `--ask`.
  - Every `turn/start` sends an explicit `collaborationMode` so switching out
    of `plan` into `agent` or `ask` never leaves Codex's server-side plan state
    sticky.
- **Edits, diffs and `files`.** `apply_patch` / `fileChange` items render live
  unified diffs in the transcript and stamp successful workspace edits into
  `files` (moves list both old and new paths; edits outside the workspace go to
  `outsideFiles`).
- **Approvals and questions.** Under `--no-force` in `agent` mode, Codex
  command-execution and file-change approval requests render as craze
  permission cards; craze never offers persistent Codex config-amendment
  options (`acceptWithExecpolicyAmendment`, `applyNetworkPolicyAmendment`,
  `scope: "session"`), offering only allow-once, allow-for-session (in-memory)
  and deny. Permission-expansion requests (`item/permissions/requestApproval`)
  and MCP server elicitations are declined automatically (empty permission
  grant / decline) and show no card. `requestUserInput` prompts render as
  question cards (free-text enabled when `isOther` is set); questions marked
  `isSecret` are declined automatically so secrets are never written to
  transcripts or journals. In an unattended session, a free-text-only question
  (with no options to auto-select) returns `needs_input` (exit 4) even under
  `--force`.
- **Interjection.** Typing and sending while a turn is running steers the
  active Codex turn in place via `turn/steer`.
- **Skills.** craze queries `skills/list` for the workspace and exposes enabled
  Codex skills in the `/` menu, invoking selected skills structurally via
  `UserInput::Skill` alongside the prompt text. craze's own slash commands win
  a name clash.
- **Usage and rate limits.** Token usage (`input`, `cachedInput`, `output`,
  `reasoningOutput`), context window, account plan type and rate-limit windows
  (`5h`, `7d` and generic compact duration windows such as `24h`, `1d`, `15m`)
  appear on the status row and in waiting-command results. Codex turns are
  unpriced.
- **Resume.** Threads are started with `ephemeral: false` so Codex persists
  them on disk (saved threads also appear in `codex resume` outside craze), and
  resumed via `thread/resume` (`excludeTurns: true`) followed by paginated
  `thread/turns/list` replay, restoring the transcript, model, effort and token
  baseline. A Codex thread records its `model` and `effort` in the craze
  session index.

### What it does not do

- **No fast toggle, no plan cards, no `/btw`.** Codex has no fast toggle
  (`--fast` is ignored/not offered), no interactive plan approval card and no
  side-question RPC.
- **Sub-agents are parent-scoped.** `collabAgentToolCall` spawns appear as
  sub-agent rows on the parent session with no child transcript view, no
  per-child cancel and no background detach.
- **Codex hooks and MCP servers run outside Codex's command sandbox.** Even in
  `--ask` or `--plan`, Codex's own configured hooks or MCP servers can perform
  actions outside the OS read-only command sandbox.
- **`CODEX_THREAD_ID` outside Codex.** `codex` exports `CODEX_THREAD_ID` in its
  shell commands, and craze reads it as the
  [caller marker](cli.md#starting-your-own-provider) of a standalone `codex`. If
  your terminal exports `CODEX_THREAD_ID` without running Codex, `craze new
  --provider codex` from there is refused as self-delegation;
  `--allow-same-provider` starts it.

## Native models and providers

The native provider (`--provider native`) knows a set of models before you
write anything: craze ships a **model catalog** inside the binary, and an
upgrade of craze is how that catalog changes. Your own two files in
`~/.craze/native/` (or `$CRAZE_HOME/native/`) are laid over it — they hold
keys, changes to shipped entries, and models you add, never a copy of the
catalog — so a release that adds, renames or retires a model reaches every
machine with no edit.

### The shipped catalog

The catalog's providers, and the environment variables each takes its key
from, tried in order:

| Provider id | Name | Key variables |
|-------------|------|---------------|
| `anthropic` | Anthropic | `ANTHROPIC_API_KEY` ([Anthropic](#anthropic)) |
| `chatgpt` | ChatGPT plan | none: [signs in with ChatGPT](#the-chatgpt-plan) |
| `fireworks` | Fireworks | `FIREWORKS_API_KEY` |
| `meta` | Meta | `META_API_KEY` |
| `openai` | OpenAI | `OPENAI_API_KEY` ([OpenAI](#openai)) |
| `openrouter` | OpenRouter | `OPENROUTER_API_KEY` |
| `zai-coding-plan` | Z.AI Coding Plan | `ZHIPU_API_KEY`, `ZAI_API_KEY` |

Its models — aliases, wire model ids, context windows, efforts and costs — are
in
[`internal/harness/modeltable/catalog.toml`](https://github.com/charliek/craze/blob/main/internal/harness/modeltable/catalog.toml);
a session's `/model` lists those whose provider has a key, less
[deprecated](#deprecated-models) ones and those the [source
order](#one-source-per-maker) hides ([which models, in what
order](tui.md#model-dialog)). Anthropic's are also the account's own:
see [Anthropic](#anthropic). OpenAI's, on an API key, are in [OpenAI](#openai).
[`craze models`](cli.md#craze-models) lists every model this machine's table has
— your files' and the accounts' lists' included — with its status, efforts,
context and whether it is funded and offered here; `craze models --shipped` lists
the catalog alone.

OpenRouter's models are its `~<family>-latest` routers where OpenRouter has
one: `openrouter/gpt-sol-latest` sends `~openai/gpt-sol-latest`, which
OpenRouter answers with the newest GPT Sol, so a new release in the family
reaches you with no craze upgrade. A model whose family has no router, such
as `openrouter/mimo-v2.6-pro`, uses its numbered id. To stay on one numbered
model, add it as a model of your own in [`models.toml`](#your-two-files),
with its wire id (say `wire_model = "openai/gpt-6.1-sol"`).

OpenRouter's Gemini models are Gemini 4 Neon and Gemini 4 Hydrogen.
`openrouter/gemini-4-neon` is Gemini 4 Neon, Google's fast, mid-priced Gemini 4
model for coding and agent work. It takes images, offers effort `low` to `xhigh`
(default `medium`), has an [output ceiling](#native-output-ceiling) of 65,536
and costs $3 per million input tokens and $15 output (cached input $0.15),
twice Hydrogen's price. It is not OpenRouter's start model: pick it with
`/model`, `--model openrouter/gemini-4-neon`, a `default_model` pin or a
sub-agent's model. It is on its numbered id, as OpenRouter's Gemini Pro router
still answers as Gemini 4 Carbon.

`openrouter/gemini-pro-latest`, that router, is
[deprecated](#deprecated-models) in Neon's favour since Neon's release: out of
the pickers, still runs by name, at $2 per million input tokens and $10
output, with effort `low` to `high`. Neon scores above Carbon on every
Artificial Analysis index OpenRouter lists, at half as much again. A request
the router's Vertex endpoints cannot take may be answered by Gemini 4 Argon,
its fallback, at the same price. `openrouter/gemini-4-argon`, deprecated
earlier for the router, now names Neon as its replacement too. The other
deprecations of the release that deprecated Argon are
`openrouter/minimax-m3` (use `openrouter/minimax-m3.1-flash`, MiniMax's M3.1
Flash, which lists efforts `low` to `max`, default `high`, at half M3's price),
`fireworks/kimi-k3` (use `fireworks/kimi-k3p1-pro`) and
`fireworks/deepseek-v4p1-flash` (use
`fireworks/deepseek-v4p1-flash-1017`).

`openrouter/gemini-4-hydrogen` is Gemini 4 Hydrogen, Google's high-efficiency
Gemini 4 model, for high-throughput agent work, and OpenRouter's start model.
It takes images, offers effort `low` to `xhigh` (default `medium`), has an
[output ceiling](#native-output-ceiling) of 65,536 and costs $1.50 per million
input tokens and $7.50 output (cached input $0.075). Google dropped the Flash
name with Gemini 4, so it is on its numbered id rather than a router, and
`openrouter/gemini-flash-latest` is [deprecated](#deprecated-models) in its
favour: OpenRouter's Flash router already answers as Hydrogen, at twice the
price craze listed for it. `openrouter/qwen4-max` is Qwen4 Max, Alibaba's
flagship, on its numbered id (OpenRouter has no Qwen router): it takes images,
offers effort `low`, `high` (its default) and `xhigh`, has an output ceiling
of 131,072 and a window of 1,000,000, and costs $1.425 per million input
tokens and $4.275 output (cached input $0.07125). `fireworks/qwen3p8-max`
stays: Fireworks does not serve Qwen4 Max yet.

**What a router costs.** A router's price is the one its *maker's own endpoint*
charges on OpenRouter, not the one OpenRouter's model list shows: the list
gives the cheapest endpoint's rate, but a request goes to whichever endpoint
serves it, and requests on 2026-11-11 were billed 3 to 9 times the listing.
So `openrouter/deepseek-flash-latest` is priced at DeepSeek's $0.30 per million
input tokens and $1.20 output (cached input $0.006), and
`openrouter/glm-flash-latest` and `openrouter/glm-latest` at Z.AI's: $0.15 and
$0.50 (cached $0.03), and $1.40 and $4.40 (cached $0.26). The four GPT routers
(`gpt-sol-latest`, `gpt-astra-latest`, `gpt-terra-latest`,
`gpt-luna-latest`) carry OpenAI's prices with its tier above 272,000 input
tokens (the same as the rows in [OpenAI](#openai)) and, like the OpenAI
models, a [context default](#native-context-default) of 272,000. The Sol and
Astra routers answer as GPT-6.2 Sol and GPT-6.2 Astra since 2026-11-17, so
`gpt-astra-latest` costs GPT-6.2 Astra's $8 and $40 (cached $0.40), where it
cost GPT-6 Astra's $10 and $50; since 2026-12-12 the Astra router answers as
GPT-6.3 Astra, at the same prices. They
set no `cache_write` rate: OpenRouter lists cache-write rates for them, but its
driver reports no cache-write tokens, so a rate would never apply.

Meta's models are Muse Spark 1.3, `muse-spark-1.3` and its cheaper
contributor tier `muse-spark-1.3-contributor` (Meta's start model), and
`muse-wonder-1.0`, Muse Wonder 1.0, Meta's most capable model, for long,
complex coding and agent work. Spark 1.3 offers effort from `minimal` to
`max`; its contributor tier from `minimal` to `xhigh`, since Meta documents
`max` for Spark 1.3, Wonder and Ember only. Both default to `high`. Muse Wonder is in preview at Meta, costs more
($4 per million input tokens and $20 per million output, against
Spark 1.3's $1.25 and $4.25), has no contributor tier, and offers effort from
`minimal` to `max` (default `high`). It is not Meta's start model, so a
machine with only a Meta key starts on Spark until you pick Wonder: with
`/model` (which a new session then [remembers](#model-memory-recentjson)),
`--model muse-wonder-1.0`, a `default_model` pin or a sub-agent's model. Muse
Wonder Full is a Muse Code subscription model, not on Meta's API, so craze
does not offer it.

`muse-ember-1.0`, Muse Ember 1.0, is Meta's smallest model, for the bounded
work an agent repeats: sub-agent tasks, tool loops, routing. It takes images,
offers effort `minimal` to `max` (default `high`), has an output ceiling of
131,072 and costs $0.10 per million input tokens and $0.50 output (cached input
$0.004). A request with more than 200,000 input tokens, cached ones included,
is billed at $0.30 and $1.50 (cached $0.012) in full, so it has a [context
default](#native-context-default) of 200,000 and a [long-context
tier](#long-context-pricing) above it. It is not Meta's start model: pick it
with `/model`, `--model muse-ember-1.0`, a `default_model` pin or a sub-agent's
model.

Meta's provider speaks Meta's Responses API, through the
[`openai-responses` driver](#the-responses-api-driver), not Chat Completions.
On Chat Completions Meta withholds a model's reasoning from an API key, so
every step of a tool loop reasoned from scratch. On the Responses API craze
gets each step's reasoning back encrypted and replays it on the next request,
so a tool loop keeps its reasoning. It also sends the session's id as
`prompt_cache_key`, without which Meta caches nothing. To put Meta back on
Chat Completions, see [Going back to Chat
Completions](#going-back-to-chat-completions).

The catalog has no default model. It ranks its providers instead, in
`provider_order`, and gives each a **start model**: a new session that
remembers nothing, and has no [`default_model`](#your-two-files) pin of yours
with a key, starts on the start model of the first provider in that order
that you have connected ([where a new session
starts](#model-memory-recentjson)):

| Rank | Provider | Start model |
|------|----------|-------------|
| 1 | `zai-coding-plan` | `glm-5.4` |
| 2 | `chatgpt` | the first of `chatgpt/gpt-6.2-sol`, `chatgpt/gpt-6.1-sol`, `chatgpt/gpt-5.6-sol` the account lists |
| 3 | `fireworks` | `fireworks/deepseek-v4p1-flash-1017` |
| 4 | `openrouter` | `openrouter/gemini-4-hydrogen` |
| 5 | `meta` | `muse-spark-1.3-contributor` |
| 6 | `anthropic` | the newest Opus the account lists (`anthropic/claude-opus-5-5` until it lists a newer one), at `medium` |
| 7 | `openai` | `openai/gpt-6.2-sol`, at `medium` |

So a machine with only a Fireworks key starts on `fireworks/deepseek-v4p1-flash-1017`, one with
only a Z.AI key on `glm-5.4`, one with only an Anthropic key on
`anthropic/claude-opus-5-5`, one with only an OpenAI key stored (`craze auth
login openai`) on `openai/gpt-6.2-sol`, and one signed in to the ChatGPT plan
with a Fireworks key as well on the plan's model. OpenAI's key is last: a
machine on which another provider's start model resolves starts there. An
`OPENAI_API_KEY` found only in the environment (exported for another tool,
say) is never where craze starts a session for you ([OpenAI](#openai)): a
machine whose only other funded models are your own (a local provider, say)
starts on the first of them by alias, and one with nothing else is told to
store the key or name the model. With the key stored, such a machine starts
on `openai/gpt-6.2-sol`, a paid model, since a provider's start model is
tried before that last resort (an exported `ANTHROPIC_API_KEY` does the
same); and one whose `provider_order` leaves `openai` out, where no listed
provider's start resolves, falls to the first funded model by alias, which
may be `openai/gpt-6-luna`. To start on a model of your choosing, set
`default_model`. `provider_order` in your `models.toml` changes the order;
`default_model` picks one model outright. A start model is taken only while
it is offered and craze may choose it: of a maker several providers reach,
only its first funded source's models are offered, and craze passes over a
model that a ChatGPT sign-in before it offering none of its models holds
back, or whose only key is an `OPENAI_API_KEY` in the environment ([craze
never moves a new session to another payer on its
own](#one-source-per-maker)).

Fireworks' start model is DeepSeek V4.1 Flash 1017, the owner's choice of
2026-11-14 from the November 2026 start-model evaluation (issue #118; its
results are in `eval/results/2026-11-start-models/README.md` in the
repository). It passed 34 of 34 runs, for $1.49 at list price. Kimi K3.1 Pro
passed 15 of 17 tasks to Kimi K3's 16.5, at about two and a half times K3's
cost, and on two questions about a large repository reached the $3 run limit
without an answer. The evaluation checked whether each task passed; it did not
judge the quality of the answers. `fireworks/kimi-k3p1-pro` and
`fireworks/ember-1` (Fireworks' start in v0.2.0) are still models like any
other: `default_model = "fireworks/kimi-k3p1-pro"` (or `"fireworks/ember-1"`)
in `models.toml` keeps one of them as the start. DeepSeek is a maker that
OpenRouter reaches as well, and craze's source order puts Fireworks first. If
your own `source_order` puts `openrouter` before `fireworks` and you have an
OpenRouter key, OpenRouter becomes DeepSeek's source and this start model is
hidden: a new session then goes on through [the start rules](#model-memory-recentjson) as if
Fireworks had no start model (with the shipped provider order, to OpenRouter's
start model).

With the catalog, a machine needs only a key: store one with
[`craze auth login`](#keys), or export one of the variables above, and run
`craze --provider native`. With no key at all, a native session refuses to
start and names `craze auth login` (an API key, or `craze auth login
chatgpt` for a ChatGPT plan), the variables to set and the file an inline key
goes in.

### Your two files

Both files are optional, each on its own, and each starts with `version = 1`.

- `providers.toml` holds keys and provider settings. It is the only one of
  these two files that holds a secret (the ChatGPT plan's tokens are kept apart,
  in `auth/chatgpt.json`: see [The ChatGPT plan](#the-chatgpt-plan)): keep it `0600` (craze tightens a looser one when it reads it,
  and [`craze auth`](#keys) writes it so) and never paste it anywhere.
- `models.toml` holds model settings and models you add, and no secrets.

An entry for something the catalog ships changes only the keys it writes:

```toml
# providers.toml
version = 1

[providers.fireworks]
api_key = "fw_..."            # an inline key (craze auth login writes this); an exported variable still wins
```

```toml
# models.toml
version = 1
default_model = "muse-spark-1.3-contributor"   # optional: your pin, where a new session starts when it remembers nothing
provider_order = ["fireworks", "zai-coding-plan"]   # optional: replaces craze's provider order (below)
source_order = ["openai"]     # optional: goes before craze's source order (One source per maker)

[models."fireworks/kimi-k3p1-pro"]
default_effort = "max"        # everything else stays as shipped
```

An entry for anything else is yours, and must be complete: a provider needs
`driver` (`openai-compat`, the Chat Completions API, with a `base_url`;
`openai-responses`, the [Responses API with a key](#the-responses-api-driver),
with a `base_url`; or `openrouter`, without one; the `chatgpt` and `anthropic`
drivers belong to craze's own providers of those ids), and a model needs
`provider` and `wire_model`:

```toml
# providers.toml
[providers.local]
name     = "Local"                          # optional display name
driver   = "openai-compat"
base_url = "http://127.0.0.1:8080/v1"
env_keys = ["LOCAL_API_KEY"]                # optional, tried in order
```

```toml
# models.toml
[models."local/qwen"]
provider   = "local"
wire_model = "qwen3-coder"
name       = "Qwen3 Coder (local)"          # optional, as is every key below
context_window = 131072
efforts        = ["low", "high"]
default_effort = "high"
```

**Fireworks' Nexus Auto router.** Fireworks offers a router, Nexus Auto, whose
wire id is `auto`: it picks a model for each request. craze does not ship it,
because it can neither price it nor tell which model answered. To use it, add
an entry on the shipped `fireworks` provider, so that provider's key funds it:

```toml
# models.toml
[models."fireworks/nexus-auto"]
provider   = "fireworks"
wire_model = "auto"
name       = "Nexus Auto (Fireworks)"
```

Give it no `[cost]`: craze then shows its spend as unpriced (the tokens are
counted, no dollars), and it does not record which model answered a turn.
Be aware that a provider key connected to the Fireworks account (a key for
another provider, added in the Fireworks console) lets the router move harder
turns to that provider, and they are then billed there, not on Fireworks.

A model alias is at most 256 bytes: a `models.toml` with a longer one does not
load, and says which entry. A model's `efforts` list at most 8 levels, each at
most 32 bytes and one printable line (no newline, control or bidi character);
one past those does not load either, naming the entry and the key. A model's other optional keys are documented below:
[`default_context`](#native-context-default),
[`max_output_tokens`](#native-output-ceiling), [`cost`](#native-cost),
[`vision`](#native-vision) and [`tool_profile`](#native-tool-profile);
`models.toml` also takes
[`[compaction]`](#native-compaction) and
[`[subagents]`](tui.md#sub-agent-models). craze never rewrites `models.toml`,
and rewrites `providers.toml` only when you run [`craze auth`](#keys) or
store a key with [`/connect`](tui.md#connect).

### How the files merge

- **Field by field.** A key your entry writes replaces the shipped value; a key
  it leaves out keeps it. A list (`efforts`, `env_keys`) replaces the shipped
  list whole, and an explicit empty one means empty: `efforts = []` is a model
  with no effort control, `env_keys = []` a provider with no variables. A
  key written with an empty value (`name = ""`, `default_effort = ""`) is that
  value, not "unset".
- **Cost, rate by rate.** Each `[cost]` rate you write replaces the shipped
  rate on its own; one you leave out keeps it. An inherited rate cannot be
  cleared. A [long-context tier](#long-context-pricing) merges the same way —
  `long_context_above` and each `[cost.long_context]` rate on its own — and
  `long_context_above = 0` turns a shipped tier off, its rates with it. An
  entry that lowers a shipped model's `context_window` below its tier's
  `long_context_above`, and writes no `long_context_above` of its own, keeps
  the lower window with the tier off — no prompt could reach it — and warns
  once, naming `long_context_above`; craze saves it as `long_context_above =
  0`. Before, the whole entry was dropped with a warning.
- **Context default.** `default_context` merges as `context_window` does, and
  `default_context = 0` turns a shipped one off ([Native context
  default](#native-context-default)).
- **What the catalog says of an alias.** Whether a shipped model is
  [deprecated](#deprecated-models), and what replaces it, belongs to the
  catalog: no file of yours can set either. An entry of yours for a deprecated
  alias that points it at another `provider` or `wire_model` makes it your
  model, no longer deprecated; one that changes anything else keeps it
  deprecated, and warns.
- **Efforts and the default effort.** An `efforts` list without a
  `default_effort` keeps the shipped default if the new list has it, and
  otherwise the model has none.
- **Driver and base URL.** A `driver` that differs from the shipped one drops
  the shipped `base_url` (so `driver = "openrouter"` alone is a valid
  override). An entry that changes the endpoint — `driver` or `base_url` —
  without writing `env_keys` does **not** inherit the shipped variables: the
  shipped `FIREWORKS_API_KEY` belongs to Fireworks' own endpoint and never
  pays for yours. craze still treats it as a key, though: exported, it is
  kept out of the commands a native session runs and redacted from what they
  print, as every key is ([Keys](#keys)), so it does not reach your endpoint
  that way either.
- **`default_model`** is yours alone: your pin, when it names a model. The
  catalog has no default model, so with none a new session starts by the
  provider order ([where a new session starts](#model-memory-recentjson)).
  Earlier versions shipped `fireworks/deepseek-v4p1-flash` as the catalog's
  default; a `default_model` line naming it, written then, is now a pin like
  any other: delete it to follow the provider order.
- **Makers.** A shipped model's maker belongs to the catalog, as its
  deprecation does: no file of yours can set one, and an entry that points the
  alias at another `provider` or `wire_model`, or a provider entry that moves
  its `driver` or `base_url`, clears it ([One source per
  maker](#one-source-per-maker)).
- **`source_order`** goes before the catalog's source order, whose other
  providers follow; `source_order = []` turns the rule off. A name that is not
  a provider is passed over with a warning ([One source per
  maker](#one-source-per-maker)).
- **`provider_order`** replaces the catalog's order whole: a new session
  that remembers nothing and has no funded pin tries only the providers it
  lists, in its order, each on that provider's start model, which only the
  catalog sets. An empty list (`provider_order = []`) tries none of them. A
  name that is not a provider is passed over with no warning.

**A release never breaks a load.** What a file gets wrong on its own still
stops a native session, naming the file, the table and the key: TOML syntax,
a key craze does not know, a `version` other than 1, an inline key that
cannot be one (below), or a value no entry could hold (an unknown driver, a
negative window, an effort listed twice, more than 8 efforts or one over 32
bytes or not one printable line, a `default_effort` outside the
`efforts` the same entry lists, a cost out of range, a provider listed twice in
`provider_order` or `source_order`). What an entry gets wrong only against the catalog is
dropped with a warning at session start, naming
the file, the table and the key, and the session carries on: a model whose
provider no longer exists, a `default_effort` the model no longer offers, a
partial entry for a model craze no longer ships, a `default_model` or
`[subagents]` target that is not a model. Dropping your entry for a shipped
model restores the shipped entry, so every provider's start model always
survives.

An entry for a shipped model or provider that repeats every value it writes
is legal, but it pins those values: a later catalog's change to them will not
reach you. Delete it to follow craze's updates.

### Keys

For each provider, craze takes the first of its `env_keys` variables that is
set to a usable key, and otherwise its inline `api_key`. A value that cannot
be a key — shorter than 8 bytes, or overlapping craze's redaction marker — is
skipped as though unset, with one line at session start naming the variable
(never the value); an inline `api_key` like that is a load error instead.
Every key craze knows, from every provider, is redacted from tool output, and
the commands a native session runs are started without the variables that hold
one. That covers every variable the shipped catalog or your `providers.toml`
names as a key variable, even one no provider takes its key from any more —
a shipped provider's after you point it at your own endpoint or give it
`env_keys` of your own: it no longer funds anything, but its value is still a
credential. A provider with no usable key leaves its models unusable, not the
others. A shipped provider's variable funds it as soon as it is exported:
`OPENAI_API_KEY`, which many shells set for other tools, funds the
[`openai`](#openai) provider, whose models then run by name — but craze never
chooses one of them for you while that variable is its only key (store one
with `craze auth login openai` for that). `env_keys = []` under the provider
in `providers.toml` opts out: the variable then funds nothing, and is still
kept out of the commands a session runs.

`EXA_API_KEY` is a key to every native session too, whatever your files say —
a `models.toml` with `catalog = false` included: its value is redacted from
tool output, and the commands a session runs (a sub-agent's and a background
command's included) are started without the variable. It funds no model; it
holds a key for Exa, the provider of the native harness's [web
search](#native-web-search), which works without one: set, it raises Exa's
rate limit for anonymous use. It is read once when a session opens and sent
only to Exa's own endpoint, in a request header, never in a URL. A value
that cannot be a key (shorter than 8 bytes, or overlapping the redaction
marker) is ignored, as any variable's is, never sent, and named in one line
at session start. A key for Exa can also be stored, with [`craze auth login
websearch/exa`](cli.md#craze-auth-login), in a file of its own: the variable
comes first, then the stored key, then none — [The stored web search
key](#the-stored-web-search-key).

[`craze auth login <provider>`](cli.md#craze-auth-login) stores a key as that
provider's inline `api_key`, [`craze auth logout
<provider>`](cli.md#craze-auth-logout) removes it, and [`craze auth
list`](cli.md#craze-auth-list) shows how each provider is connected: by a
variable, which always wins, by its stored key, or not at all. In a native
session, [`/connect`](tui.md#connect) stores a key the same way `login` does.
No key is checked with its provider when it is stored; a wrong one shows on
first use, as `native: <Name> rejected the API key (HTTP 401); replace it with
"craze auth login <id>"`, followed by `, or check` and the provider's key
variables when it has any — except that `craze auth login anthropic` then
fetches the [account's model list](#anthropic), so a key Anthropic rejects is
a note there and then. A 403 on any key provider but Anthropic's says the
provider's own words first — it may as well be the account's as the key's —
as `native: <Name> refused the request (HTTP 403): <the provider's message>;
if the API key is the problem, replace it with "craze auth login <id>"`. When they write, `login`,
`logout` and `/connect`:

- **Rewrite `providers.toml` whole**, at `0600` (a new directory is made
  `0700`). Comments and layout are not kept — the header they write says so —
  but every key of every entry is, `source` and an explicit `env_keys = []`
  included.
- **Change one provider's `api_key` and nothing else.** A key the rules above
  refuse is not stored. Another provider's stored key that cannot be used is
  kept exactly as it is and named in a note, so two broken keys can be fixed
  one at a time (native sessions start again once both are).
- **Remove only the key.** An entry left with nothing else in it goes; one
  that sets a name, an endpoint or variables stays.
- **Refuse a `providers.toml` that is a symlink** — edit its target by hand —
  and never write `models.toml`.
- **Take turns**: each holds a lock beside the file, `providers.toml.lock`,
  while it reads and writes.

They know the catalog's providers and your own in `providers.toml`; in a
directory whose `models.toml` says [`catalog = false`](#isolated-setups-catalog-false),
only your own.

### Keys stored while a session runs

A running native session takes up a provider you give a key to while it runs —
an `api_key` written into `providers.toml` by `craze auth login`, `/connect`,
by hand, or by another craze — when it next looks: at the start of its next
turn, or at once when the TUI asks (`/connect` after a save, `/model` when it
opens; see [the TUI](tui.md#connect)). A
session that nobody asks, in a terminal that is not a TUI, takes the key up at
its next turn. What changes is which models are offered and can be switched to:
a conversation's compaction and sub-agent settings stay as it opened them.

The running session also watches that file to redact what it
holds: at the start of every turn (a prompt, a `/compact`, or the delivery of
a background sub-agent's result) it checks the `providers.toml` of the craze
directory it started with, and when the file has changed it learns each
inline key it did not know and redacts it from then on, as it redacts every
key it knows — tool output and spill files included. A value that cannot be a
key (shorter than 8 bytes, or overlapping the redaction marker) is ignored
with one line naming the provider, never the value; a file that no longer
parses is one line too, and nothing in it is learned until it is fixed. The
same look reads the [stored web search key](#the-stored-web-search-key)'s
`credentials.toml`, whether or not the model table loads, and learns its key
the same way — to redact it and to check it against the frozen prompt — and,
once the redactor holds it, hands an Exa key to the session's web search, which
sends it from then on (a session that opened with `EXA_API_KEY` keeps that:
the variable comes first). Removing the stored key does not take it back from a
running session.

If a newly stored key turns out to be inside what the session sends with every
request — its system prompt (which names the working directory), its tool
definitions, or its plan file's path — none of that can be taken back, so the
session refuses every later turn with `a newly stored API key appears in this
session's frozen prompt; start a new session`.

The redaction starts at the next turn, so there is a window: a key stored
during a turn is learned when the next one starts. From then on a shell
command still running — a background command's included — redacts it from the
rest of its output and from its saved output file, but not from what it
printed before. A sub-agent already running — a background one goes on while
the conversation idles — redacts it at once from what its tools return next,
so a file it reads afterwards reaches its model with the key redacted; what
its tools returned before the key was learned is not rewritten. One started
after the key was learned redacts it from the start. A key is never forgotten
by a running session: a sub-agent started after you rotate or remove a key
still redacts the one the session opened with.

### The ChatGPT plan

The catalog's `chatgpt` provider, **ChatGPT plan**, runs OpenAI's models on
your ChatGPT subscription through OpenAI's Sign in with ChatGPT: requests are
billed to the plan's usage, not to an API account, and count against the
plan's limits (on Plus, a five-hour limit shared with your other apps that use
the plan). Manage that usage in [ChatGPT's settings](https://chatgpt.com/settings/usage).

**It takes no key.** It names no variable and stores no `api_key`: it is
funded by signing in with
[`craze auth login chatgpt`](cli.md#signing-in-to-the-chatgpt-plan) or, in a
native session, with [`/connect`](tui.md#connect) — the same sign-in, inside
the TUI, into the TUI's own craze directory — and
[`craze auth list`](cli.md#craze-auth-list) shows the sign-in. A
`providers.toml` entry for it may set only `name`; a `driver`, `base_url`,
`env_keys` or `api_key` written there is dropped with a warning naming the
key. The `chatgpt` driver belongs to this provider alone: an entry of yours
that names it under another id is dropped with a warning (a load error in a
[`catalog = false`](#isolated-setups-catalog-false) directory, which has no
ChatGPT plan).

**Its models are the account's own**, not the catalog's: the list ChatGPT
offers the signed-in account, fetched when you sign in and again, in the
background, by a native session that starts with a list over a day old, or one
fetched by a craze that asked for a different client version (see below). Each
is `chatgpt/<slug>` — `chatgpt/gpt-5.6-sol`, say — for `--model` and
`/model`, named as ChatGPT names it with ` (ChatGPT plan)` after, and listed
in `/model` together, in the account's order. Its context window is the one
the list gives; its efforts are those the list offers among `none`,
`minimal`, `low`, `medium`, `high`, `xhigh` and `max`, and it takes images
when the list says it does. It has no cost (the status row shows tokens
alone) and no `/fast`. Signed out, or with plan usage off, the plan's models
are not offered; a session already on one keeps it in its picker, as with any
provider that loses its key.

The shipped catalog's `[chatgpt_defaults]` table holds craze's own settings for
the plan's models, laid over the account's list: `start`, the plan's start
model in the [provider order](#the-shipped-catalog), an ordered list
(`gpt-6.2-sol`, then `gpt-6.1-sol`, then `gpt-5.6-sol`; the first the account
lists wins), and
per-slug `name`, `efforts` (which can only
narrow the account's), `default_effort` and `tool_profile` (`gpt-6-astra`
defaults to `low`, `gpt-6.3-astra` to `high`). It ships in the binary like the rest of the catalog; it is
not a `models.toml` setting.

ChatGPT lists its newer models only for a client that says which version it
is, so craze asks for the list as one pinned version that it has tested; the
list's file records it, and a list fetched with another version is fetched
again at the next sign-in or session start. A model the list says needs a newer
client than the one this craze pins is not offered. The pin ships in the binary
and is not something to set: it is 0.177.1, the version GPT-6.3 Astra is
listed from (its entry claims 0.177.0, but ChatGPT lists it only from
0.177.1). A `--model` naming a plan model the cached
list lacks, when that list is stale for this craze (fetched with an older
pin, as after an upgrade, over a day old, or missing), fetches the list
before the start answers, so the first `craze new --model
chatgpt/gpt-6.2-sol` after an upgrade starts on it rather than refusing it
as an unknown model.

**Its files** are in the native directory (`~/.craze/native/`, or
`$CRAZE_HOME/native/`), each `0600`, the sign-in's under `auth/`, a directory
craze makes `0700`:

| File | Holds | Secret | Signing out |
|------|-------|--------|-------------|
| `auth/host-id` | This machine's id for ChatGPT (`urn:uuid:…`), made before the first sign-in | no | kept |
| `auth/chatgpt-client.json` | craze's registration with ChatGPT: the client id it was issued, the account's id and email, whether the account allowed plan usage, whether the one-time notice was shown | no | kept |
| `auth/chatgpt.json` | The tokens: access, refresh and id token, and when they expire | **yes** | deleted |
| `auth/chatgpt.json.lock` | The lock every change of the two files above is made under | no | kept |
| `chatgpt-models.json` | The account's model list, with the account it belongs to | no | kept |
| `chatgpt-models.json.lock` | The lock a refresh of the list is made under | no | kept |

Never copy or paste `auth/chatgpt.json`; craze writes it durably (synced to
disk) and never logs it. Signing out deletes it and keeps the rest, so the
next sign-in reuses craze's registration and the browser asks only which
account to use. A craze directory holds **one ChatGPT account**: a sign-in
with a different account is refused, since the registration is that
account's; use another `CRAZE_HOME` for a second account. The model list is
bound to the account too: a list that another account fetched — after a
change of account, say — is ignored until the next sign-in fetches the
account's own, and one craze cannot read is a warning at session start, with
no plan models until it is fetched again. So are the models it lists: a
session already running on one, or a sub-agent, sends nothing on another
account's sign-in — its next request, a summary's or a wake's too, ends with
`native: model "chatgpt/…" is from another ChatGPT account's model list; a
new session offers the signed-in account's models` — and goes on once the
first account is signed in again. Switching that session to another model
lets go of the first account's: `/model` then offers the signed-in account's
model of the same name, when its list has one.

**Renewal.** An access token lasts about an hour. craze renews it itself when a
request finds less than five minutes left, so the sign-in lasts until you sign
out. Every craze process — each native session's host, `craze auth`, the TUI —
shares the token file: one renews it under the lock, and the others take its
new tokens rather than renewing again. A renewal ChatGPT refuses for good (the
sign-in revoked, say) deletes the tokens, and the next turn ends with
`native: ChatGPT sign-in is no longer valid; run /connect or craze auth login
chatgpt`.

**Requests** go to OpenAI's Responses API at `https://api.openai.com/v1` with
the access token, and nowhere else: no redirect is followed, and the token is
never put in any process's environment. Each carries the session's id, so
ChatGPT can reuse the cached start of a conversation. The
[output ceiling](#native-output-ceiling) is not sent: ChatGPT plan requests
refuse one, though the ceiling still sizes compaction.

**The usage limit.** When ChatGPT says the plan's usage limit is reached, the
turn ends with `native: ChatGPT plan usage limit reached for craze. Manage
usage: https://chatgpt.com/settings/usage`, and that craze process sends no
other request on the plan — a background sub-agent's, a wake's or a retry —
until you start the next turn. An account the plan cannot be used with in
craze, or a request it refuses, ends the turn with its own message.

**Redaction.** The token values are treated as keys are ([Keys](#keys)):
every native session, whatever its provider, learns the ones in
`auth/chatgpt.json` at the start of each turn and redacts them from tool
output, and a session that uses the plan learns renewed ones the moment it
renews them — its shell commands still running and its sub-agents included,
a sub-agent that is just starting too. The file tools refuse the whole `auth/`
directory, a hard link to any file in it included, and so does a search:
`grep` refuses to search there, and neither `grep` nor `glob` shows a file
there — or `providers.toml` — among what it finds in a directory above it.
A long line `grep` or `read` shortens is redacted, with every value the
session knows by then, before it is cut, so a value renewed while a search
runs leaves no piece of itself at the cut.

### Anthropic

The catalog's `anthropic` provider, **Anthropic**, runs Claude models on
Anthropic's own API (the Messages API) with an API key, billed per token to
the key's account at Anthropic's prices. Connect it like any key provider:
export `ANTHROPIC_API_KEY`, or store a key with [`craze auth login
anthropic`](cli.md#craze-auth-login) or [`/connect`](tui.md#connect).

**Its entry is locked.** A `providers.toml` entry for `anthropic` may set
`name`, `env_keys` and `api_key`; a `driver`, `base_url` or `source` written
there is dropped with a warning naming the key, and craze's own driver and
endpoint are used, so the key goes to Anthropic and nowhere else. A
`base_url` that is not Anthropic's own (`https://api.anthropic.com`, in any
case, with or without a trailing slash) takes the entry's `api_key` and
`env_keys` with it, since a key written beside a gateway's endpoint is the
gateway's: the warning says so, and the key is still redacted and its
variables still kept out of commands (an explicit `env_keys = []` stays). The
`anthropic` driver belongs to this provider alone: an entry of yours that
names it under another id is dropped with a warning (a load error in a
[`catalog = false`](#isolated-setups-catalog-false) directory). There, with no
catalog, a provider of your own named `anthropic` on another driver — a
gateway of yours, say — is yours. `env_keys = []` is the opt-out from an
exported `ANTHROPIC_API_KEY`: the variable then funds nothing, and is still
kept out of the commands a native session runs, as every key variable is
([Keys](#keys)).

**Its models.** craze ships one for each Claude model the API offered when
this version was made, each `anthropic/<Anthropic's id>` — Opus 5.5
(`anthropic/claude-opus-5-5`), 5, 4.8, 4.7, 4.6 and 4.5; Sonnet 5.5, 5 and 4.6;
Haiku 5.5 and 4.5; Fable 5.2, 5.1 and 5 — named as Anthropic names them, with their
context windows, the efforts each takes (`low` to `max`; Haiku 4.5 has no
effort control) and Anthropic's prices. Each model with effort control starts
at `medium` (one rule for every Claude model; Anthropic's own default for some
is `high`), and every one takes images. Every request asks for adaptive
thinking, shown summarized, except on Opus 4.5 and Haiku 4.5, which take none.
The output ceiling is 64,000 tokens. Every model but Opus 4.5 and Haiku 4.5,
whose own maximum is 64,000, allows up to 128,000: set
[`max_output_tokens`](#native-output-ceiling) for one of those to raise it, never
past the model's own maximum, which Anthropic refuses.

**The account's model list.** craze also keeps the list of models the key's
account may use, as Anthropic's API gives it (`GET /v1/models`, which costs
nothing), in `anthropic-models.json` in the native directory. The list is
**bound to the key** that fetched it: a session uses it only when that key is
the one the provider is funded by when the session loads its models — the
first of its `env_keys` set to a usable key, else its stored key — so a list
another key fetched (before you changed keys, say, or another account's) is
ignored, and the shipped models stand alone until the current key's list is
fetched. The key is read when a session loads its models — when it starts,
and when it loads them again — so a key changed in between binds the list at
the next load.

**When it is fetched.** With the key that funds the provider — an exported
one included — the list is fetched when [`craze auth login
anthropic`](cli.md#craze-auth-login) stores a key; when a native session
opens and the key's list is missing, over a day old or another key's; and
when the TUI asks a running session to look again — `/connect` after a save,
`/model` as it opens ([the TUI](tui.md#connect)) — so a key just connected is
the one fetched with. A session's fetch runs in the background, and sessions
opening at once on one craze directory make one request between them. A
session offers a list its own fetch wrote as soon as it is written (after the
turn, while one runs), and one another session or `craze auth login` wrote at
its next turn or `/model`. A fetch that fails is a line in the
session's journal and is tried again no sooner than 30 seconds later for the
same key; until a list is fetched the shipped models stand alone. A fetch
writes only a complete list naming at least one model, so a partial or empty
answer keeps the list there is.

Where the list is used, it is what `/model` offers:

- a shipped model it names keeps craze's settings and price;
- a shipped model it does not name is not offered (a partial entry of yours
  for one is ignored without a warning, and applies again when the account
  lists the model);
- a model it names that this craze does not ship is offered too, as
  `anthropic/<id>`, named as Anthropic names it, with the window, efforts,
  image input and thinking the list gives and a ceiling of the model's own
  limit up to 64,000 — and **no price** (the status row shows its tokens
  alone) until a craze release adds it;
- a model the list says is deprecated has ` (deprecated)` after its name;
- an alias craze has [retired](#retired-models) is never offered again,
  whatever the list says.

A new session that reaches `anthropic` in the [provider
order](#the-shipped-catalog) starts on the newest Opus the account lists — so
a new Opus is the start the day the account lists it — at `medium`. In
`/model`, Anthropic's models are listed together, placed by the provider's
name, newest first. The catalog's `[anthropic_defaults]` table holds these
rules — `start_family` (`opus`), `default_effort` (`medium`) and `list`
(`all`, every model the account lists; `newest` would offer each family's
newest alone) — and ships in the binary: it is not a `models.toml` setting,
and neither are a model's family, release date or thinking, which only craze's
catalog and the account's list say.

**Its files** are in the native directory, `0600`:

| File | Holds | Secret |
|------|-------|--------|
| `anthropic-models.json` | The account's model list, when it was fetched, and the id of the key that fetched it: the first 12 hex digits of the key's SHA-256, never the key | no |
| `anthropic-models.json.lock` | The lock a fetch of the list is written under | no |

A list craze cannot read is a warning when a session loads its models, and the
shipped models stand alone until it is fetched again. `craze auth logout
anthropic` keeps the list: without a key it funds nothing.

**Requests** go to `https://api.anthropic.com` with the key, and nowhere else:
no redirect is followed. A key Anthropic rejects ends the turn with `native:
Anthropic rejected the API key (HTTP 401)` and how to replace it; a model the
key may not use, with `native: Anthropic refused access to model "<alias>"
(HTTP 403): <Anthropic's reason>`; and a model the account cannot use (a
listed model needing a setting the account lacks, say), with `native: the
Anthropic account cannot use <id> (HTTP 404: <Anthropic's reason>)`.

**An older Claude id of your own.** A model you add on the `anthropic`
provider with an id craze knows — a shipped one, or one the account's list
names — takes what craze knows of it. One with an id craze has never seen is
sent adaptive thinking, as every current Claude model takes it; an older
model that takes none answers every request with an HTTP 400 about the
thinking field. Use a model `/model` offers instead: those are the ones the
account lists, and craze knows each.

### OpenAI

The catalog's `openai` provider, **OpenAI**, runs OpenAI's models on OpenAI's
own API with an API key, billed per token to the key's account at OpenAI's
prices — not on a ChatGPT subscription, which is [the ChatGPT
plan](#the-chatgpt-plan). Connect it like any key provider: export
`OPENAI_API_KEY`, or store a key with [`craze auth login
openai`](cli.md#craze-auth-login) or [`/connect`](tui.md#connect). It is the
last provider in the [start order](#the-shipped-catalog), so a machine on
which another provider's start model resolves starts there. A new session
starts on OpenAI's start model when no other provider's does and a key is
stored for `openai`: on a machine with only that key, and on one whose only
other funded models are your own (a provider's start model is tried before
the last resort, the first funded model by alias).

**A key in the environment alone.** `OPENAI_API_KEY` is exported on many
machines for other tools, and that is no consent to bill craze's sessions to
it. So while the variable is the provider's only key — no key stored for
`openai` — craze never chooses an OpenAI model for you: not as a new
session's start, not as the first funded model by alias, and not as the
model a resumed session falls back to. Each model still runs and is still
listed: `--model openai/gpt-6.2-sol`, a `default_model` pin, a model you
picked with `/model` (the model memory starts it again), a sub-agent's
configured model and a resumed session on its own model all run on the
variable. With nothing else to start on, a new session does not start, kind
`config`:

```
native: OPENAI_API_KEY is set in the environment, but no key is stored for OpenAI, and craze does not start a new session on openai/gpt-6.2-sol (OpenAI) on its own; run craze auth login openai, or start with --model openai/gpt-6.2-sol
```

and [`craze providers`](cli.md#craze-providers) shows native as `needs
setup` with that reason and fix. Storing the key (`craze auth login openai`,
or `/connect`) is the consent: then craze chooses OpenAI's models like any
provider's, even with the variable still set. This is the catalog's own
`env_key_by_name_only` mark, on `openai` and no other provider; no file of
yours can set it, and an entry that moves the provider's `driver` or
`base_url` drops it with the shipped variable.

**Its models**, each on OpenAI's id of the same name:

| Alias | Efforts | Default effort | $ per 1M input, cached input, cache write, output | Above 272,000 input tokens |
|-------|---------|----------------|------------------------------|-----------|
| `openai/gpt-6.2-sol` (its start) | `low` to `max` | `medium` | 2.00, 0.10, 2.50, 10.00 | 4.00, 0.20, 5.00, 15.00 |
| `openai/gpt-6.3-astra` | `low` to `max` | `high` | 8.00, 0.40, 10.00, 40.00 | 16.00, 0.80, 20.00, 60.00 |
| `openai/gpt-6.1-terra` | `none` to `max` | `medium` | 1.00, 0.05, 1.25, 5.00 | 2.00, 0.10, 2.50, 7.50 |
| `openai/gpt-6-luna` | `none` to `max` | `medium` | 0.10, 0.01, 0.125, 0.50 | 0.20, 0.02, 0.25, 0.75 |
| `openai/gpt-6.1-sol` ([deprecated](#deprecated-models): use `openai/gpt-6.2-sol`) | `low` to `max` | `medium` | 2.00, 0.10, 2.50, 10.00 | 4.00, 0.20, 5.00, 15.00 |
| `openai/gpt-6.2-astra` ([deprecated](#deprecated-models): use `openai/gpt-6.3-astra`) | `low` to `max` | `low` | 8.00, 0.40, 10.00, 40.00 | 16.00, 0.80, 20.00, 60.00 |
| `openai/gpt-6-astra` ([deprecated](#deprecated-models): use `openai/gpt-6.3-astra`) | `low` to `max` | `low` | 10.00, 1.00, 12.50, 50.00 | 20.00, 2.00, 25.00, 75.00 |

GPT-6.2 Sol and GPT-6.2 Astra are new (2026-11-17): Sol at GPT-6.1 Sol's
prices, Astra a fifth below GPT-6 Astra (its cached input less than half).
GPT-6.1 Sol and GPT-6 Astra are deprecated in their favour: OpenAI still
serves both, so they run by name, but no picker offers them. GPT-6.3 Astra is
new (2026-12-11), at GPT-6.2 Astra's prices, and starts at `high` (OpenAI's
default is `medium`); GPT-6.2 Astra is deprecated in its favour.

Each takes images, has a context window of 1,048,576 tokens and an [output
ceiling](#native-output-ceiling) of 128,000, OpenAI's own, which bounds
reasoning as well. OpenAI documents a window of 1,050,000; the API was
measured to refuse input of 921,907 tokens, so craze's is a little smaller,
and a request its compaction lets through is one the API takes. None of them
offers `minimal`, and Sol and Astra do not offer `none`: OpenAI refuses those
with an HTTP 400. Their names end in `(OpenAI)`, so `--model gpt-6.2-sol` alone still names the
ChatGPT plan's model; `--model openai/gpt-6.2-sol` names this one.

**272,000 tokens.** OpenAI prices a request whose input is over 272,000 tokens
at twice the input and cache rates and 1.5 times the output, for the whole
request. So each model has a [context default](#native-context-default) of
272,000: a session works within it — it compacts at 85% of it, 231,200 tokens,
a trigger and not a cap — while the window sent to OpenAI stays the true one,
and a request that runs over is priced at the [long-context
tier](#long-context-pricing) above.
`default_context = 0` under the model in `models.toml` works within the whole
window instead.

**Cache writes.** OpenAI charges for writing the prompt cache, 1.25 times the
input rate, and reports the tokens written apart from the rest of the input:
craze counts them as cache writes and prices them at the `cache_write` rate
([Native cost](#native-cost)).

**Requests** go to `https://api.openai.com/v1/responses` on the [Responses API
driver](#the-responses-api-driver), with the session's id as
`prompt_cache_key`, the reasoning's encrypted content replayed on the next
request, and each message the model wrote replayed with its `phase`
(`commentary` for a note on its way to a tool call, `final_answer` for an
answer), which OpenAI asks a caller replaying its own history to keep.

**Its entry is not locked**, unlike Anthropic's: a `[providers.openai]` entry
may set a `driver` or `base_url` of its own under the usual [merge
rules](#how-the-files-merge) — one that does takes no key from
`OPENAI_API_KEY` unless it writes `env_keys` too, and is your own endpoint:
a variable it names funds it, and is chosen, like any provider's. An entry
of yours that only sets an `api_key` inherits `env_keys`, so an exported
`OPENAI_API_KEY` is still the key its requests send; the stored key makes
its models ones craze may choose. `env_keys = []` opts out of the variable.

**What craze cannot know.** OpenAI's model list (`GET /v1/models`) names ids
alone — no window, effort or price — so craze imports nothing from it: an
OpenAI model craze does not ship is one you [add](#your-two-files) with its
`provider = "openai"`, `wire_model`, efforts and cost.

**Failures** are the driver's, plus OpenAI's own: a 429, or an error inside
the stream, that says the account's credit or spend limit is gone
(`insufficient_quota`,
`credit_balance_exhausted`, `organization_spend_limit_exceeded`,
`project_spend_limit_exceeded`, `organization_usage_limit_exceeded`, as its
code or its type, whatever the other says) ends the turn at once as kind
[`quota`](cli.md#failure-kinds), not retried; a 400 or
403 with code `model_not_found` (a model the Responses API does not take, or
one the key's project may not use) is kind `model_not_found`; another 403 (an
organization not verified for a model, a country OpenAI does not serve) shows
OpenAI's message, then the key's advice.

### The Responses API driver

The `openai-responses` driver speaks the OpenAI Responses API
(`POST <base_url>/responses`) with an API key, through craze's own client. It
is tested against Meta's Responses API and OpenAI's own, and the shipped `meta`
and [`openai`](#openai) providers use it. Any provider of yours may use it
too: give it a `base_url`, and fund it as any key provider, from `env_keys` or
an inline `api_key`.

**Where the key may go.** The driver sends a static key, so its `base_url`
must be `https`, on any host, or plain `http` only to a loopback IP address
(`127.0.0.1` or another `127.x.x.x`, or `[::1]`, never a name such as
`localhost`), with no user name or password, query or fragment. Anything else
stops the load, naming `providers.toml`, the provider and `base_url`; the
client checks the same rule again for every model it builds. No redirect is
followed, so the key reaches that endpoint and nowhere else. The rule holds
for Meta's provider too: a `[providers.meta]` entry that writes a `base_url`
and no `driver`, such as a gateway's, sends Responses requests there, and a
plain `http` one to anything but a loopback IP address is dropped with a
warning, Meta's own endpoint used instead, and the entry's `api_key` and
`env_keys` with it: a key written for that endpoint is never sent to Meta's.
The same holds for any shipped provider whose `base_url` an entry writes and
its driver refuses, and for Anthropic's locked entry, whose `base_url` is
always dropped ([Anthropic](#anthropic)). To send Meta's requests to a Chat
Completions endpoint of your own, write `driver = "openai-compat"` beside its
`base_url`.

**What it sends.** Every request is whole (`store: false`, so the provider
keeps nothing between requests) and streamed, with the system prompt as
`instructions`, images as `input_image` data URLs, every tool a plain
function, and:

- the model's effort as `reasoning.effort`, and a request for the reasoning's
  encrypted content, which is replayed on the next request to the same
  provider and wire model, so a tool loop keeps its reasoning;
- the [output ceiling](#native-output-ceiling) as `max_output_tokens`;
- the session's id as `prompt_cache_key`, on every request a session sends —
  each step, `/btw`, the summarizer — and each sub-agent's own id on its own,
  since Meta caches nothing without a key;
- for the catalog's own models on the `openai` provider alone, each replayed
  message's `phase`, when it is `commentary` or `final_answer`. Only those
  models' sessions keep a message's phase in their transcript; Meta's stream
  gives a phase too, but craze neither keeps nor sends it there, nor for a
  model of your own on a provider you named `openai`, so those sessions' and
  a Meta or ChatGPT plan session's transcripts are what an older craze can
  read.

The usage it reads counts the prompt cache's writes (`cache_write_tokens`)
apart from the input, as cache writes, priced at the model's `cache_write`
rate ([Native cost](#native-cost)).

**Failures.** A rejected key (HTTP 401) ends the turn with `native:
<provider> rejected the API key` and how to replace it, after one request; a
403 with `native: <provider> refused the request (HTTP 403): <its message>`
and the same advice after it. A 404, or a 400 or 403 whose code is
`model_not_found`, says the provider does not serve the model's `wire_model`;
a 400 is not retried. A 429 or a 5xx, and a rate limit, a server error or an
overload (`server_is_overloaded`, `service_unavailable_error`) inside the
stream, are retried before any output, honouring the provider's
`Retry-After` — but a 429 or an in-stream error whose code or type says the
account's credit or spend limit is gone ([OpenAI's five](#openai)) is final,
whatever its other name says: it ends the turn after one request, kind
`quota`. An
answer that has begun is [retried](#native-provider-retries) only for a server
error or a transport's failure. A response cut short by the output
ceiling ends the turn as on Chat Completions, stopped at `max_tokens` with the
answer so far, and a tool call cut off mid-arguments is not run; one stopped by
the provider's content filter ends as a refusal.

#### Going back to Chat Completions

To run Meta on Chat Completions, as craze did before, write its Chat
Completions driver, endpoint and key variable together:

```toml
# providers.toml
[providers.meta]
driver   = "openai-compat"
base_url = "https://api.meta.ai/v1"
env_keys = ["META_API_KEY"]
```

If your `providers.toml` already has a `[providers.meta]` entry, add these
keys to it. If that entry says `source = "gx"`, also remove that line, or set
`source = "manual"`. Otherwise craze still ignores the entry's `driver` and
`base_url` (see below).

Write `driver` and `base_url` together. A `driver` that differs from the
shipped one drops the shipped `base_url` ([how the files
merge](#how-the-files-merge)), so `driver = "openai-compat"` written alone is
dropped with a warning, and Meta stays on the Responses API.

Write `env_keys` too, unless the entry has an inline `api_key` (the one `craze
auth login meta` stores) to fund it. A different driver does not take the
shipped `META_API_KEY` either. An entry with neither still loads on Chat
Completions, but nothing funds Meta: each session start, and `craze auth
list`, warns `[providers.meta] env_keys: missing` and says to add `env_keys =
["META_API_KEY"]` or store a key. Before this release, such an entry took
`META_API_KEY` from the shipped provider, since its driver was the shipped
one. The same warning applies to any shipped provider whose driver you change
without giving it a key.

Delete the entry, or its `driver`, `base_url` and `env_keys`, to follow
craze's driver again. The same applies to a provider of yours: write its Chat
Completions `driver` and `base_url` instead.

A `[providers.meta]` entry an old craze's gx import wrote, marked `source =
"gx"`, does not hold Meta on Chat Completions, even though it says `driver =
"openai-compat"`. Such an entry [yields to the catalog](#files-from-an-older-craze):
craze takes its `api_key` and any `env_keys` variable the catalog lacks, and
ignores its `driver` and `base_url`, so Meta moves to the Responses API with
the rest. A `driver` you wrote yourself, in an entry with no `source` or with
`source = "manual"`, is kept.

A session recorded on either driver resumes on the other. The encrypted
reasoning never goes to Chat Completions: a step's reasoning goes there as an
empty `reasoning_content`, which Meta accepts. Chat Completions reasoning never
goes to the Responses API, and every tool call keeps its result. A running
session goes on with the client its model was built with: the new driver
reaches it when it next builds one, in a new or resumed session or at a switch
to another model.

### Native OpenAI transport

Set the top-level `openai_transport` key in `config.toml` to choose how native
`chatgpt` and `openai` models connect to OpenAI's Responses API.

| Value | Behavior |
|-------|----------|
| `"auto"` | Uses a persistent WebSocket on OpenAI's endpoint and automatically falls back to HTTP server-sent events (SSE). If the server declines the upgrade or the connection repeatedly fails, fallback can become sticky. Craze then uses SSE for that route and endpoint for the life of the process. This is the default on OpenAI's endpoint. |
| `"websocket"` | Requires WebSocket for the main turn on eligible endpoints and reports connection failures. Side questions and concurrent requests while the WebSocket is busy use HTTP SSE. |
| `"sse"` | Always uses HTTP SSE. |

Other Responses endpoints, including non-loopback proxies configured under
`[providers.openai]`, use HTTP SSE. Loopback IP literals (`127.0.0.0/8`, `::1`)
under `[providers.openai]` follow OpenAI's endpoint rules for local endpoints.
Selecting `"websocket"` for a non-OpenAI endpoint also prints a warning when
the model is opened or switched to.

`CRAZE_OPENAI_TRANSPORT` overrides the file when set to a valid value. Both
settings accept any letter case and ignore surrounding whitespace. Invalid
values print a diagnostic and fall back to the next applicable setting. An
already-running host keeps the setting it started with. Hosts started by the
hub inherit the hub's environment.

### Native provider retries

`provider_retries` in `config.toml` says how many times a native step's model
request is sent again after failing:

```toml
provider_retries = 1   # the default
provider_retries = 0   # never: a step's first failure ends the turn
provider_retries = 3   # the most
```

The budget is per step, and covers a failure before the model's first output
and one after it alike. Before output, a failure is retried when the provider
says it may be (a 429, a 5xx, a connection that failed). After output began,
only a failure of the transport or the server is: an HTTP/2 `RST_STREAM` or
`GOAWAY`, an unexpected EOF, a reset connection, a 5xx or a server's own error
event in the stream (`server_error`, `overloaded_error`). A content filter, a
schema refusal, a context too large or a rate limit in the stream stays final,
and so does everything the ChatGPT plan's route says not to repeat, its 429s and
400s among them. A step whose attempt already received the result of a tool the
provider ran itself is not sent again either.

A failure in a response a parser could not read (a malformed chunk, a stream
that broke its protocol) is the response's and stays final too. A stream that merely
stopped short is a truncation, and is retried.

The waits are 5, 10 and 20 seconds, or what the provider asked for with
`Retry-After` when it asked for under 60 seconds. Cancelling during one ends the
turn at once. A failure after output whose `Retry-After` asks for 60 seconds or more
is not retried: the provider said not soon, and asking sooner would spend the budget
for nothing, so the turn ends with kind `provider`, `retryable: true`, for a caller to
try later. Before any output, a wait that long is ignored and the step waits its
usual 5, 10 or 20 seconds, which is Fantasy's own rule.

A sub-agent's steps have the same budget as its parent's. Two other requests are not
steps and keep their own attempts whatever this says, so `provider_retries = 0` does
not govern them: a [compaction](#native-compaction)'s summarizer makes up to three
attempts, its stream's failure after output among them, since it keeps nothing until
one is whole; and a [side question](tui.md#side-questions-btw) retries once, before
its first text, and never after it, since it hands text on as it comes.

A retry repeats the step from the same input. Native tools run only after a
stream has ended whole, so none of the failed attempt's ran; its text and
abandoned calls are [taken back](protocol.md#a-steps-retry). **Discarded attempts
may have cost something**: a provider can bill a request that then failed, and no
usage report holds it, so `usage` can be less than what was spent. A result's
[`retries`](cli.md#craze-new) says when that is possible.

An absent key is `1`, silently. A file that cannot be read or parsed, a value that
is not an integer, or one outside 0 to 3 is also `1`, with one line on craze's own
diagnostics: stderr for `craze prompt`, the host's log for a detached host. It is
read as each session starts, and an ACP agent (grok, claude, antigravity) keeps its own
retries.

### Model memory: `recent.json`

A model or effort you pick in a native session's `/model` is remembered for
the next session, in `recent.json` beside the two files
(`~/.craze/native/recent.json`, or `$CRAZE_HOME/native/`):

```json
{
  "version": 1,
  "recent": [
    {
      "model": "muse-spark-1.3-contributor",
      "provider": "meta",
      "wire_model": "muse-spark-1.3-contributor",
      "effort": "xhigh",
      "at": "2026-09-30T10:12:00Z"
    }
  ]
}
```

The list is newest first, one entry per model, and keeps at most 10. Each
entry names the model by alias and by its provider and wire model, with the
effort last used on it (`""` for a model with no effort control) and when it
was picked (`at`, in UTC, for people reading the file). The file is `0600`.
Deleting it forgets everything.

**Who writes it.** Only a change made inside a running session — a model
switch (`/model`, the model dialog, or an attached client's switch) or an
effort change on the current model (which makes that model the newest, even if
`/model` was never used) — once it has taken, recording the model and the
effort the session is then on. `--model`, `craze
prompt`, a resume and a sub-agent's model never write it. A session's writes
land in the order its switches took, so the file's newest entry is its newest
choice; one an older switch would write after a newer one is skipped.

**Who reads it.** A session reads it when it starts — where it starts, and
the order its `/model` lists models in, the remembered ones right after the
current one, newest first — and every switch reads it again for the effort the
switch lands on. A switch to a model lands on the effort last used on it: the
one this session last set on that model (which the session holds whether or
not the file could be written, and judges as the file's entries are judged:
a model a release renames keeps it under its new alias, and an alias pointed
at another model does not inherit it), else the one this file remembers for it, else
the model's `default_effort` — never the effort the session was on. A
remembered effort the model no longer offers is its default. Asking for the
model you are already on keeps its current effort. Each switch or
effort change also ranks the running session's own list again, the model
switched to first, so its `/model` shows the new order and which effort each
model would land on; a choice another craze writes is seen by the next switch
to that model, but by the list only when the session next reloads its models
(after a key is saved or a sign-in, say). A reload ranks the list by the file
as it is then: when a write failed (its note says so), or was still pending
when the reload read the file, that model's place in the list can lag until
your next switch — the effort a switch to it lands on is still the one you
set in this session. `/model X <effort>` still picks a
level directly. See [Effort on a switch](tui.md#effort-on-a-switch).

**Two sessions at once.** Every write reads, changes and replaces the file
under a lock beside it, `recent.json.lock`, so two sessions switching at the
same moment both keep their choice. A switch waits at most 2 seconds for
another craze's lock. When the choice cannot be saved — the lock stayed busy,
the file cannot be read or written, or a newer craze wrote it — the session
says so in one note (`not saving the model choice: …`) and the switch itself
stands.

**Reading is bounded.** The read never waits on a FIFO and stops after 64 KiB,
though a stalled filesystem can still delay an ordinary read. A missing file, one craze cannot read, one
that is not a regular file (a FIFO, say) or is larger than 64 KiB, and one
that is not a `recent.json` (not JSON, or a version craze does not know) are
no memory at all. The next switch replaces a file that is not a
`recent.json`, and leaves alone one it cannot read, one that is not a regular file or is over
64 KiB, or one a newer craze wrote.

**Where a new session starts.** With no `--model`, a new native session starts
on the first of:

1. the newest remembered model whose provider has a key and that the
   [source order](#one-source-per-maker) does not hide, at its remembered
   effort when the model still offers it (its `default_effort` otherwise);
2. your `default_model`, when you set one and its provider has a key (one that
   fails for another reason is still used, so the session says why);
3. for each provider in the provider order — your `provider_order`, else the
   [catalog's](#the-shipped-catalog): Z.AI Coding Plan, ChatGPT plan,
   Fireworks, OpenRouter, Meta, Anthropic, OpenAI — that has a key, the
   provider's start model (`glm-5.4`; the first of `chatgpt/gpt-6.2-sol`,
   `chatgpt/gpt-6.1-sol` and `chatgpt/gpt-5.6-sol` that the account lists;
   `fireworks/deepseek-v4p1-flash-1017`; `openrouter/gemini-4-hydrogen`;
   `muse-spark-1.3-contributor`; the newest Opus the Anthropic account lists;
   `openai/gpt-6.2-sol`);
4. otherwise the first model, by alias, whose provider has a key and that is
   not [deprecated](#deprecated-models) — with a note saying so. This step
   considers every funded model, a provider your `provider_order` leaves out
   included;
5. otherwise, when the only models funded are deprecated, the first of them by
   alias — with a note saying it is deprecated and what replaces it.

Steps 2 to 5 start at the model's `default_effort`. Steps 3 to 5 are craze
choosing for you: they never take a deprecated model while another is
funded, never a model the source order hides, never a model the ChatGPT
plan's broken sign-in holds back (one whose maker it is an earlier source of,
or one billed per token on a provider after it in the provider order or left
out of that order), and
never an `openai` model whose only key is `OPENAI_API_KEY` in the environment
([craze never moves a new session to another payer on its
own](#one-source-per-maker)); steps 1 and 2 are your own choices, and a
remembered or pinned deprecated model still starts. With no
provider funded at all the session does not start, and says how to connect
one; when only that last rule left nothing, it says which sign-in or key to
repair and which `--model` to pass.

A remembered model is found by its alias while that alias still names the
same provider and wire model, and otherwise by its provider and wire model,
under whatever alias has them now: a release that renames a model keeps your
choice, and an alias pointed at a different model does not inherit it. An
entry no model matches, or whose provider has no key, is passed over and left
in the file.

- `--model <alias>` (the TUI's and `craze prompt`'s) starts on that model at the
  effort remembered for it, when the model still offers it, and writes
  nothing.
- `craze prompt` without `--model` starts where a new TUI session would.
- A resume (`craze -c`, `--resume`) keeps its transcript's model and effort,
  and an explicit `--model` on a resume picks the model with the transcript's
  effort carried over: the memory never applies to a resume. A resumed session
  that turns out to have no transcript at all opens as a new one, and starts as
  above.

### Isolated setups: `catalog = false`

A `models.toml` with `catalog = false` at the top turns the catalog off for
its directory: the two files are then the whole table, as before the catalog
existed — both are needed, `default_model` is required, and every entry is
complete. There is no provider order there (start models come from the
catalog), so `provider_order` changes nothing. It is meant for sandboxes such
as the evaluation harness's homes, where no model beyond the ones written may
appear.

### Files from an older craze

craze once imported its entries from gx, marking each `source = "gx"`. Such
files still load and are never rewritten, but their entries yield to the
catalog: a model entry marked `source = "gx"` is ignored when craze ships (or
has retired) its alias, and a provider entry marked `source = "gx"` for a
provider craze ships contributes only its `api_key` and any `env_keys`
variable the catalog lacks, and only when it is at the shipped endpoint: one
whose `base_url` points the provider somewhere else, such as a proxy (the
scheme's and host's case, the default port and a trailing slash aside; its
`driver` is ignored, as it always was), contributes nothing, with one warning naming
the provider and the keys dropped, so its key never reaches craze's endpoint.
Remove `source = "gx"` from such an entry to use it as written. The dropped
key and variables are still redacted and kept out of the commands a session
runs. Any other entry — `source = "manual"`, or none —
is your own, as above. A hand-copied entry that repeats the shipped one is a
no-op.

### Naming a model by its provider

`--model` (and a sub-agent call's `model`, and the session list's `/model`)
also takes an alias written `<provider id>/<alias>`, the provider id being the
one [`craze auth login`](cli.md#craze-auth) takes: `zai-coding-plan/glm-5.3` is
`glm-5.3`, `meta/muse-spark-1.3` is `muse-spark-1.3`. It is tried only when the
name as written matches no model (one that matches several stays ambiguous),
with the same case and spacing rules, and only when the alias is that
provider's. An alias that already carries its provider's prefix
(`fireworks/kimi-k3p1-pro`) is unchanged.

### One source per maker

Some makers' models are reachable through several providers: OpenAI's through
the ChatGPT plan, the OpenAI key and OpenRouter; Meta's through Meta and
OpenRouter; GLM through the Z.AI Coding Plan, Fireworks and OpenRouter;
DeepSeek through Fireworks and OpenRouter. craze offers each maker's models
from **one source**: the first provider in the **source order** that funds at
least one of that maker's models that is not [deprecated](#deprecated-models).
The other sources' models of that maker leave `/model`, the session list's
`/model`, the agent tool's model menu and a new session's start. They are
**not removed**: each still runs by name — `--model`, your `default_model`
pin, a resumed session, a persona's `model:` or a `[subagents]` model — and
`craze models` lists them with `state.offered` false. Hiding is per maker, not
model by model: once the ChatGPT plan funds one OpenAI model, every
`openai/*` and `openrouter/gpt-*-latest` row is hidden, including one the
plan's list does not have (`openai/gpt-6.1-terra`, say). The source is judged
by models that **resolve**, never by a provider being connected: a ChatGPT
sign-in whose model list is missing, is another account's, or has plan usage
off funds none of its models, so the next source wins.

The catalog's order is `zai-coding-plan`, `chatgpt`, `meta`, `openai`,
`anthropic`, `fireworks`, `openrouter`, and its makers are:

| Maker | Sources, in order | Models |
|---|---|---|
| OpenAI (`openai`) | `chatgpt`, `openai`, `openrouter` | `chatgpt/*` (the account's list), `openai/*`, `openrouter/gpt-{sol,astra,luna,terra}-latest` |
| Meta (`meta`) | `meta`, `openrouter` | `muse-*`, `openrouter/muse-spark-1.3`, `openrouter/muse-wonder` |
| GLM (`zai`) | `zai-coding-plan`, `fireworks`, `openrouter` | `glm-5.4`, `glm-5.3`, `glm-5.3-flash`, `fireworks/glm-5p3`, `fireworks/glm-5p3-flash`, `openrouter/glm-latest`, `openrouter/glm-flash-latest` |
| DeepSeek (`deepseek`) | `fireworks`, `openrouter` | `fireworks/deepseek-v4p1-flash-1017` (and the deprecated `fireworks/deepseek-v4p1-flash`), `openrouter/deepseek-flash-latest` |
| Anthropic (`anthropic`) | `anthropic` | `anthropic/*` (one source: nothing is hidden) |

Kimi, Gemini, MiniMax, MiMo, Qwen and Fireworks' own `fireworks/ember-1` have
one source each and no maker: they are never hidden. A model of your own has
no maker either, nor does a shipped alias your `models.toml` points at
another `provider` or `wire_model`: the maker belongs to the shipped model,
and no file of yours can set one. A shipped provider your `providers.toml`
moves to another `driver` or `base_url` is your own endpoint: every model on
it loses its maker, a model that names its maker in the catalog included, so
its models are never hidden and never take a maker's place.

What each combination of credentials stops listing (each row still runs by
name):

| Connected | Not listed |
|---|---|
| ChatGPT plan (with its model list) + OpenAI key | `openai/*` |
| ChatGPT plan (with its model list) or OpenAI key, + OpenRouter | `openrouter/gpt-*-latest` |
| Z.AI Coding Plan + Fireworks | `fireworks/glm-5p3`, `fireworks/glm-5p3-flash` |
| Z.AI Coding Plan or Fireworks, + OpenRouter | `openrouter/glm-latest`, `openrouter/glm-flash-latest` |
| Fireworks + OpenRouter | `openrouter/deepseek-flash-latest` |
| Meta + OpenRouter | `openrouter/muse-spark-1.3`, `openrouter/muse-wonder` |

`craze auth list` and `craze models` (the table) end with a note for each
maker whose models the order hides, naming where they come from and how many
each other source has; `/connect` says so too when the provider you connected
takes a maker's models over, or is not their source.

**`source_order` in `models.toml`** changes the order. It is not
`provider_order`, on purpose:

| | `provider_order` | `source_order` |
|---|---|---|
| A list you write | replaces the catalog's whole | goes first; the catalog's other providers follow in the catalog's order |
| `[]` | tries no provider | turns the rule **off**: every source is offered |
| A name that is no provider | passed over silently | passed over, with one warning |
| A provider listed twice | the file does not load | the file does not load |

So `source_order = ["openai"]` means "the OpenAI key first": with a key and a
ChatGPT sign-in, `openai/*` is listed and `chatgpt/*` is not. It decides only
what is offered and what craze may choose for you, never where an explicit
name resolves. An older craze does not know the key: a `models.toml` that
writes it stops an older craze from reading the directory.

**The model memory follows the order.** A [remembered
model](#model-memory-recentjson) that the order hides does not start a new
session: craze passes over it to the next remembered model that is offered,
and only when no remembered model is usable does your `default_model` pin
apply, then the provider order. The entry stays in `recent.json` (it starts
again once its source is the one in force). A remembered deprecated model
still starts. The pin is never held to the order, but it does not come before
the memory: to keep starting on a hidden model, put its source first with
`source_order` (`source_order = ["openrouter"]`, say), or pass `--model` each
time. `/model` cannot pick a hidden model.

**craze never moves a new session to another payer on its own.** When craze
chooses for you — a provider's start model, the first funded model by alias,
the last resort over deprecated models, or the model a resumed session falls
back to — it passes over a model for any of three reasons:

- its maker has an **earlier** source whose sign-in is there but broken for
  that maker: the ChatGPT plan signed in with no usable model list, another
  account's list or plan usage off. "Earlier" is in the source order in
  force, or the catalog's while `source_order = []` has the hiding off:
  turning hiding off does not let craze choose a later source for you;
- such a broken ChatGPT sign-in is in the [start
  order](#the-shipped-catalog) (`provider_order`), the model's provider comes
  after it there or is left out of it, and the model is billed per token,
  whatever its maker: it is on a provider whose models are priced — it has a
  price, or any model of its provider does (an Anthropic model only the
  account's list names, or one of yours on `fireworks`, is billed all the
  same). A provider before the sign-in would have been chosen first anyway,
  so with the catalog's order a Z.AI key still starts on `glm-5.4`; a
  provider none of whose models has a price (your own local server, say) is
  no bill and still starts. A sign-in your `provider_order` leaves out is
  never a start, so this rule holds nothing back for it — but the first
  rule, which follows the source order, still holds OpenAI's models on a
  later source;
- it is `openai`'s and `OPENAI_API_KEY` in the environment is that
  provider's only key ([a key in the environment alone](#openai)).

A provider with a key never holds anything back for its own maker: its key
resolves its models, and one that funds none of a maker's current models has
left that maker (its models there are deprecated), so craze starts on the
replacement elsewhere. So a lapsed ChatGPT list never quietly starts sessions
billed per token on a provider after the plan in the start order or left out
of it — with the catalog's order, not on the OpenAI key, and not on
Fireworks, OpenRouter, Meta or Anthropic either. When that leaves nothing,
the session does not
start, kind `config`, and says why instead of "no model provider has an API
key", naming the first model it passed over:

```
native: signed in to ChatGPT, but its models are not available, and craze does not start a new session on openai/gpt-6.2-sol (OpenAI) on its own; run craze auth login chatgpt, or start with --model openai/gpt-6.2-sol
```

[`craze providers`](cli.md#craze-providers) and the hub's create options show
native as `needs setup` with the reason `signed in to ChatGPT, but its models
are not available` and the fix `craze auth login chatgpt, or start with
--model openai/gpt-6.2-sol` (with a Fireworks key instead, `--model
fireworks/deepseek-v4p1-flash-1017`), and the session list says so when you pick
native. When a model is passed over for more than one reason, the sign-in's
is the one given. The memory and the pin are your own choices, and are not
held back: a remembered `fireworks/kimi-k3p1-pro`, or `default_model =
"openrouter/gemini-4-hydrogen"`, still starts beside a broken sign-in, and
`provider_order = ["fireworks", "chatgpt"]` puts Fireworks before it.

**Sub-agents.** The model an agent-tool call names is held to what the menu
offers, plus what you configured — the `[subagents]` model and tiers, your
`default_model` and the session's own model: a hidden or deprecated model
outside that is refused, naming the models it may use. A persona's `model:`
and the `[subagents]` settings resolve any model, as before.

**When a plan or a key runs out.** In the TUI, a native turn that fails on a
quota or plan limit is followed by a note — after the failure's row, never
inside it — naming the other sources of the model's maker that are funded,
who pays for each, and the route, for example:

```
OpenAI models are also funded by your OpenAI key (billed per token): openai/gpt-6-luna, openai/gpt-6.1-terra, openai/gpt-6.2-sol, openai/gpt-6.3-astra. To use one, end this session with /exit, then run craze -c --model openai/gpt-6.2-sol
```

It is text only: craze never switches for you. The TUI works it out from its
own craze directory, so the failure itself reads as it always did, and no
failure a program reads — `craze new --wait`, `craze send --wait`, `craze
wait`, `craze prompt`, whoever started the session — carries it, since a
program reading it could move work to a payer billed per token. `/model` cannot switch a running session to a
hidden model (it lists what is offered); end the session with `/exit` and
continue it with `craze -c --model <alias>` — a running host ignores
`--model` on `craze -c`, so the session must end first.

### Deprecated models

An alias is a model's permanent address: craze never renames one. A model is
replaced in two steps, a release apart at least. First a release
**deprecates** it: the catalog marks it `deprecated` and names its
replacement (`replaced_by`). A deprecated model still runs by name — through
`--model`, your `default_model` pin, the model memory, a resumed session, a
`[subagents]` model or tier, or a persona's `model:` — but craze
never offers it: no `/model` list shows it (but the one of a session running
on it, as its current model), and nothing starts a new session on it for you
while another model is funded (see [Where a new session
starts](#model-memory-recentjson)). Each reference your `models.toml` makes to
one — `default_model`, the `[subagents]` model, a tier, a `[models]` entry for
it — stands, with one warning at session start (and in `craze auth list`)
naming the replacement and saying the reference is dropped when the model is
retired. craze never moves you to the replacement on its own: it may have
another price. [`craze models`](cli.md#craze-models) shows a deprecated model's
status and replacement; a waiting command's result on one carries a
[notice](cli.md#model-notices), and the TUI notes it when a session opens on it.

Then a later release — no earlier than the next minor release and 30 days
after the one that deprecated it, unless the provider stops serving it first
— **retires** it (below).

### Retired models

When a release retires a model, the catalog records the alias, every *dead*
wire model id it pointed at, and the model that replaces it, when there is
one; an alias whose wire id still answers is retired by alias alone, with no
wire ids listed, so an entry of yours pointing at that id is not dropped.

- `--model` naming a retired alias does not start (kind `config`, before any
  request is sent), and the message leads with the replacement:
  `native: <alias> was retired; use <replacement>`. A stored session whose
  recorded `--model` was retired since is refused the same way when it is
  reloaded (`craze send` to a stopped session); craze does not move it to the
  replacement — start a new session.
- A `default_model` naming it is no pin (a new session starts by the provider
  order), and a `[subagents]` model or tier naming it falls back to its
  default (the parent's model); an entry of yours for it that is not a
  complete model of its own is ignored. Each says so in a warning naming the
  replacement when the catalog names one, and goes silently when it does not
  (as a `source = "gx"` entry for it always does).
- Any model entry of yours, under any alias, whose provider and wire model
  are a retired pair is dropped too — a dead wire id is dead whoever wrote it.
  An entry of yours for a retired alias that points at a live wire id is your
  own model and stays: `--model` runs it.

### Sub-agent settings

`[subagents]` (see [Sub-agent models](tui.md#sub-agent-models)) never stops a
session for what the catalog changed: a `model` or tier target that is not a
model is dropped — silently for a retired alias with no replacement named,
with a warning otherwise — and falls through to the defaults; a deprecated
one stays, with a warning naming its replacement; and an `effort` the kept
`model` does not offer is dropped with a warning.

## Native context default

On the native provider a model may have a **context default**: the context a
session on it works within, smaller than its context window. The catalog
sets one where working in the whole window costs more than it gives (a price
tier above a size, say): 272,000 tokens on the [OpenAI](#openai) models and
OpenRouter's four GPT routers, 200,000 on `muse-ember-1.0`. It decides two
things, and nothing else:

- [automatic compaction](tui.md#compaction): a session compacts at
  `threshold_percent` (85% by default) of the context default instead of the
  window, still never above the window less the [output
  ceiling](#native-output-ceiling);
- the usage report: the status row's `NN% ctx`, `craze new --wait`'s `context
  x/y` and the [usage section](protocol.md#usage)'s `contextWindow` are
  measured against it.

The window sent to the provider, the output ceiling and the price stay the
model's own, and the context default is a trigger, not a cap: a request
whose input goes over it (a step that adds more than the room left between
the trigger and the default, or the summarizer's request over the history
that crossed it) is sent, and priced at a long-context tier when it passes
one. A sub-agent works within its own model's context default.
`default_context` in `models.toml` sets it, or turns it off:

```toml
[models."local/qwen"]
default_context = 100000   # optional, >= 0: tokens a session works within
```

`default_context = 0` over a shipped value turns the default off: the whole
window is in force, so compaction triggers at its share of the window again
(automatic compaction itself is turned off with `[compaction] auto =
false`). A value at or above the model's `context_window` means the same,
and is not an error (you may lower a shipped window below the shipped
default). On a model whose window craze does not know, it changes nothing:
such a model never compacts on its own.

## Native output ceiling

On the native provider (`--provider native`), every request to a model names
an output-token ceiling: the most tokens one response may generate, reasoning
included. A model's optional `max_output_tokens` in `~/.craze/native/models.toml`
(or `$CRAZE_HOME/native/`) sets it:

```toml
[models."fireworks/deepseek-v4p1-flash-1017"]
max_output_tokens = 65536   # optional, >= 0; absent or 0 = the default below
```

A model with no `max_output_tokens` gets **32,000** tokens, the same default
opencode uses — or a quarter of the model's `context_window`, rounded down and
never under one token, when that is smaller (a window under 128,000 tokens), so
a small model keeps room for its prompt. The default exists so a response that starts repeating itself stops
there instead of running to the provider's own cap. An explicit value always
wins, even above 32,000: set one for a model whose answers or reasoning need
more room, or lower for a provider that refuses 32,000. A negative value is
refused at load.

On the wire the ceiling is `max_tokens`, except for a wire model id that
contains `gpt-5` (among a few OpenAI reasoning-model names), which gets
`max_completion_tokens` instead. The same ceiling sizes
[compaction](tui.md#compaction): the automatic trigger never passes the window
less the ceiling. On a model with no `max_output_tokens` and a window under
about 213,000 tokens, the default therefore moves that trigger below 85% of the
window (to 75% under 128,000 tokens), where before it sat at 85%; a session
resumed after upgrading that is already past the new trigger compacts before
its next turn. A smaller `max_output_tokens` moves the trigger back up.
The value is your own entry in `models.toml`; craze
never rewrites it.

The [ChatGPT plan](#the-chatgpt-plan)'s models are the exception: no ceiling
is sent to them, since ChatGPT plan requests refuse one, but the ceiling
(32,000, or the quarter of the window) still sizes their compaction. On the
[`openai-responses` driver](#the-responses-api-driver), Meta's among them, the
ceiling is `max_output_tokens`.

## Native compaction

On the native provider (`--provider native`), `~/.craze/native/models.toml`
(or `$CRAZE_HOME/native/` when the home is relocated) may carry an optional
`[compaction]` section — see [Compaction](tui.md#compaction) for what it
controls:

```toml
[compaction]
auto              = true    # optional; compact on its own at all
threshold_percent = 85      # optional, 1-99: % of the context a session works
                             # within (its context default, else its window)
tail_tokens       = 20000   # optional, >= 0: the most, in tokens, of a
                             # verbatim tail a compaction keeps (whole steps
                             # only), also capped at a quarter of the threshold
```

Every key is optional and applies to every model — a per-model override is a
follow-up. The section is your own entry in `models.toml`: craze reads it and
never rewrites the file. If a tool of yours does re-encode the file, a section
left with none of these keys is dropped rather than written out empty.

## Native cost

On the native provider, `~/.craze/native/models.toml` (or `$CRAZE_HOME/native/`
when the home is relocated) may carry an optional per-model `cost` table —
what the [status row](tui.md#usage-and-cost) and the [usage
section](protocol.md#usage) price a session's spend from:

```toml
[models."fireworks/kimi-k3p1-pro".cost]
input       = 0.60   # $ per 1,000,000 uncached input tokens
output      = 2.50   # $ per 1,000,000 output tokens (reasoning included)
cache_read  = 0.15
cache_write = 0.0    # 0 written out; left out, it is the input rate
```

Every key is optional and independent; a model with no `[cost]` table saves
exactly as it did before this section existed. Shipped models may carry a
cost of their own; a rate you write for one replaces that rate alone (see
[How the files merge](#how-the-files-merge)). The Z.AI Coding Plan's models
carry none, like the ChatGPT plan's: both are flat-rate plans. Anthropic's
shipped models carry Anthropic's prices — `cache_read` its cache hit,
`cache_write` its five-minute cache write, the only one craze asks for — and a
model only the Anthropic account's list names carries none until a release
adds it ([Anthropic](#anthropic)). The [OpenAI](#openai) models carry
OpenAI's, `cache_write` its cache write. Some shipped models also have a
[long-context tier](#long-context-pricing), below. Each rate is dollars per 1,000,000 tokens, from 0 up to $10,000 — a
rate outside that range, or one that is not a finite number (`nan`, `inf`), is
refused at load.

craze prices a usage record by **identity** — the model's `(provider, wire
model)` pair — never by the alias it happened to run under, since a resumed
session's alias can stop existing while the identity it named still does.
On every price lookup craze rebuilds the canonical identity → rates map from
the table's models: for every alias that shares an identity, the **first in
sorted order that has a `cost`** prices that identity, and each rate is
rounded to an exact number of picodollars per token, half up, on that same
lookup — not built once and cached at load. Two priced aliases of the same
identity that set a *different* `cost` still load, with a warning naming
both and saying which one's price is used. An identity with no priced alias
is simply unpriced — its usage is still counted in tokens, but adds no cost.

**Cache writes.** A model's `cache_write` rate prices the tokens a request
writes to the provider's prompt cache, which Anthropic's and the Responses API
drivers count apart from the rest of the input. A `cache_write` left out is
priced at the model's `input` rate, never 0: those tokens are input the
provider was sent, and before the Responses drivers counted them apart they
were priced as input, so a model priced before then costs what it did. A
provider that reports cache writes and charges nothing for them takes
`cache_write = 0`, written out, which is honoured.

The `cost` table is your own entry in `models.toml`, the same as
[`[compaction]`](#native-compaction) above: craze reads it and never rewrites
it.

### Long-context pricing

A model's `cost` may have one price tier for long prompts: a request whose
prompt is over `long_context_above` tokens is priced at the
`[models."<alias>".cost.long_context]` rates instead, every token of it.

```toml
[models."anthropic/claude-haiku-5-5".cost]
input              = 0.1
output             = 0.5
cache_read         = 0.01
cache_write        = 0.125
long_context_above = 100000   # a prompt over this many tokens is long

[models."anthropic/claude-haiku-5-5".cost.long_context]
input       = 0.5    # the rates a long request pays, $ per 1,000,000 tokens
output      = 2.5
cache_read  = 0.05
cache_write = 0.625
```

- **The prompt** is everything the request sent: its input, cache reads and
  cache writes together. Exactly `long_context_above` tokens is not long;
  one more is.
- **Each request is priced on its own**, as Anthropic bills it: one step of a
  turn, one attempt of a compaction, one request of a sub-agent or of a
  [side question](tui.md#side-questions-btw). A long request pays the long
  rates even when part of its prompt is a cache hit, and the requests before
  and after it keep their own prices. craze classifies each request as its
  usage arrives, so a sub-agent's spend and a compaction's are priced request
  by request though they are reported as one sum.
- **The keys.** `long_context_above` is a whole number of tokens; above 0 it
  needs the `long_context` table with `input` and `output` at least, and the
  table needs it. It is at most the model's `context_window` when the model
  declares one. Each `long_context` rate is optional and in the same range as
  the base rates. One the merged table leaves out — left out by your entry
  and, on a shipped model, by the shipped tier — falls back to the model's
  base rate for it, never to 0: a tier with `input` and `output` alone prices
  a long request's cache reads and writes at the base `cache_read` and
  `cache_write`. A long `cache_write` with no base one to fall back to is the
  long `input` rate. A problem names the model, the table and the key.
- **On a shipped model** the keys are an overlay like the rates: a
  `long_context` rate you write replaces that rate alone, and
  `long_context_above = 0` turns the tier off, so every request is priced at
  the base rates.

The shipped catalog gives a tier to exactly these models: Haiku 5.5 — the
rates above, which are Anthropic's for prompts over 100,000 tokens; the four
[OpenAI](#openai) models and OpenRouter's four GPT routers
(`openrouter/gpt-sol-latest`, `gpt-astra-latest`, `gpt-terra-latest`,
`gpt-luna-latest`), OpenAI's for input over 272,000 tokens; and
`muse-ember-1.0`, Meta's for input over 200,000 tokens. Every other shipped
model takes its whole context window at its standard price. The models with a
tier other than Haiku 5.5 also have a [context default](#native-context-default)
at the threshold. That is a compaction trigger, not a cap: a session compacts
once its context passes 85% of the default (231,200 tokens under the 272,000
tier, 40,800 tokens of headroom), but a step that adds more than the headroom,
or the summarizer's own request over the history that crossed the trigger,
can still go over the tier, and a request over it is priced at the tier.
`default_context = 0` does not turn compaction off: it moves the trigger
back to `threshold_percent` (85% by default) of the whole context window, so
a session runs past the tier, every request above it priced at it. `[compaction] auto = false` turns automatic compaction off
altogether.

A session's transcript keeps what it needs to price the tier again on a
resume: the part of a sub-agent's usage row, and of a compaction's usage,
that came from long requests. A resumed session prices it with the table it
loads, so its spend matches the live session's while the prices are
unchanged. A transcript from before the tier existed has no such parts, so its
sub-agent rows and compactions price as they did; its own steps are priced one
by one like any other, so a long Haiku 5.5 step there now reads at the tier. If
that part is ever larger than the usage it belongs to, or below 0, craze
does not trust it and prices that usage at the base rates.

## Native vision

A native model's `vision` key says whether craze may send it images: the
pictures pasted into the composer (see [Images](tui.md#images)) and the ones
the `Read` tool returns for an image file. The shipped catalog sets it
`true` on the models seen to describe a screenshot, Z.AI's start model
`glm-5.4` among them, and leaves it off on GLM 5.3 — `glm-5.3`,
`fireworks/glm-5p3` and `openrouter/glm-latest`. Every shipped Anthropic model
takes images, and a model only the Anthropic account's list names takes them
when the list says it does. A model you add defaults to `false`.

```toml
[models."local/qwen"]
provider   = "local"
wire_model = "qwen3-vl"
vision     = true            # this one takes images

[models."glm-5.3"]
vision     = true            # turn it on for a shipped model, or false to turn it off
```

On a shipped model the key is an overlay like any other (see [How the files
merge](#how-the-files-merge)): the one you write replaces the catalog's for
that model alone. For a model without `vision`, the composer warns at paste
time and the model receives `[Image omitted: <model> does not accept images.
File: <path>]` where the image was; the
[Images](tui.md#what-the-agent-receives) section of the TUI reference has the
rest.

## Native tool profile

A native session offers its model a set of tools and a system prompt written
for them: a **tool profile**. craze ships one, `opencode` (the file tools
`read`, `write` and `edit`, then `bash`, `grep`, `glob` and the others, with
`websearch` and `webfetch` when a session is offered [web
search](#native-web-search)), and it is the default for every model. A model entry in `models.toml` may name a
profile with `tool_profile`:

```toml
[models."local/qwen"]
provider     = "local"
wire_model   = "qwen3-coder"
tool_profile = "opencode"    # the only profile there is today; leaving it out is the same
```

A profile name craze does not know makes the load of `models.toml` fail, with a
message listing the ones it has (`unknown tool profile "…": want one of "opencode", or
leave it out for the default`). The profile is fixed when a session opens,
because the system prompt is frozen for the session, and is recorded in the
transcript's header: switching with `/model` to a model whose profile differs
from the session's is refused, and a resumed session keeps the profile it
started with. With one profile today, the key changes nothing yet.

## Native web search

A native session can search the web and read pages with two tools,
`websearch` (a query, answered with each result's title, link, date and an
excerpt) and `webfetch` (an `http` or `https` URL, answered with the page's
text). `websearch` takes two optional settings the model can use: `domains`,
up to 10 sites (bare hosts such as `docs.python.org`) whose pages alone, and
their subdomains', are results; and `num_results`, 1 to 10 results instead of
the default 8. Its description, and a line with every search's results —
after them, or before them when they are long enough to be cut —
(*These results are excerpts, often only the start of each page. Before
relying on a detail from one, read the page with webfetch.*), tell the model
that results are excerpts and to fetch a page before relying on a detail from
it. Both go through
[Exa](https://exa.ai)'s hosted endpoint, `https://mcp.exa.ai/mcp` (a search
with `domains` uses its `web_search_advanced_exa` tool), which works without a key; an exported
[`EXA_API_KEY`](#keys), or a key [stored](#the-stored-web-search-key) with
`craze auth login websearch/exa`, raises its rate limit. Both are read-only, so a session
in [ask or plan mode](tui.md#modes) may use them too. `webfetch` refuses a URL
with a user name or password in it, and one whose host is `localhost`, a
`*.localhost` name, or a loopback, link-local, private or unspecified IP
address written as such: the page is fetched by Exa, not by your machine, and
an address inside your network means nothing there. craze looks up no names,
so a public name that resolves to a private address is not caught.

Whether a session is offered the tools is decided once, when it opens, and
holds for the session (its tools are fixed then, as its system prompt is). In
this order, the first that applies deciding:

1. **`--no-web-search`** — a flag of [`craze new
   --wait`](cli.md#web-search-flags), [`craze prompt`](cli.md#craze-prompt) and
   [`craze serve`](cli.md#craze-serve) — withholds the tools, whatever the home
   says: it beats `[websearch]` in `config.toml` and a remembered Allow, and is
   never refused (on a provider other than native it changes nothing).
2. **`config.toml` turns it off.** `websearch = false`, an invalid `websearch`
   value, or a `config.toml` craze cannot read: off. This is the one switch
   a caller's flag cannot override: `--web-search` against it is **refused**,
   exit 1 — the command fails rather than run without the tools it asked
   for.
3. **`--web-search`** offers the tools: over a remembered Disable, with no
   consent question, and with nothing remembered (no `websearch.json` is
   written). It is refused, too, on a provider other than native.
4. **`config.toml` turns it on**: a `[websearch]` table naming the provider.
5. **You answered before.** The answer to the consent question below is
   remembered in `websearch.json`.
6. **Otherwise it asks**, where it can: a session whose questions reach a
   person (the TUI's, or any session with the ask policy, which waits for
   someone to attach) is offered the tools, and the first time the model
   calls one craze asks you. A session that answers its questions itself —
   [`craze prompt`](cli.md#craze-prompt), [`craze new
   --wait`](cli.md#craze-new), an unattended host — **never asks, and is
   offered no web tools** unless someone decided already: `--web-search`,
   `[websearch]` in `config.toml`, or a remembered Allow. It never answers
   the question for you.

A flag is the session's for good: it is recorded on the session's
[index row](#session-index) (`webSearch`), and every later load applies it
again — a [`craze send`](cli.md#craze-send) that reloads the session, a
[`craze new --load`](cli.md#craze-new-load), `--continue`, `--resume` and the
session list — whoever opens it. `--no-web-search` holds on every load. So
does `--web-search`, until `config.toml` turns web search off: then a load
nobody attends — `craze send`'s reload or `craze new --load`'s reopen of a
session [`craze new --wait`](cli.md#craze-new-wait) started — is refused,
exit 1, kind `config`, until the config changes, and a person resuming the
session gets it without web tools and one line saying why. A session started with neither
flag is decided again at each load from the settings as they are then.

A sub-agent persona that lists `WebSearch` or `WebFetch` (see [Claude
content](#claude-content-compatclaude)) gets them under the same rule. A
sub-agent is given the tools only when its parent opened with web search on
(by the config or a remembered Allow), and through the parent's own: a
sub-agent of a session that has not been asked yet has nobody to ask, and
gets none. A resumed session is decided again from the settings as they are
when it opens; a transcript that holds web calls resumes into a session
without the tools as well as into one with them.

### The `websearch` key

Two forms are valid. Off:

```toml
websearch = false
```

On, through Exa (the only provider there is):

```toml
[websearch]
provider = "exa"
```

Anything else — `websearch = true`, a string, an empty `[websearch]` table, a
table with another key, a `provider` that is not one craze has — is **off**,
and the session says so in one line naming the two valid forms. So is a
`config.toml` craze cannot read or parse: a remembered Allow never outvotes an
off you mistyped. With no `websearch` key at all, the remembered choice
decides. craze never writes this key.

### The consent question

The question is an ordinary [question card](tui.md#cards), asked on the first
web call of a session that has not decided, and only once in a session however
many calls arrive together:

> Allow craze to search the web and fetch pages for up-to-date information?

| Option | What it does |
|---|---|
| **Always allow** (its description: *Queries and URLs are sent to Exa (exa.ai). Later sessions don't ask.*) | The call goes ahead, and so does every later one. Remembered: later sessions are offered the tools and never ask. |
| **Allow for this session** (*Asks again in the next session.*) | The call goes ahead, and so does every later one in this session. Nothing is remembered. |
| **Disable web search** (*Later sessions have no web tools; /websearch on turns it back on.*) | This call and every later one in the session answer `Web search is disabled`. Remembered: later sessions are offered no web tools. |
| `Esc` (skip), or no answer | Declined for this session only: the calls answer `Web search was not approved in this session`, the card is not shown again in this session, and nothing is remembered, so the next session asks again. |

Before it asks, a session reads the remembered choice again: an answer given
in another session since this one opened — Always allow or Disable — decides
without a card. So once one session's card is answered, sessions opened
before it no longer ask; two whose first web calls both come before either
card is answered each show one. [`/websearch`](tui.md#web-search-status) shows a session's web
search and sets the remembered choice (`on`, `off`, `ask`).

A turn cancelled while the card is up takes no answer, even one picked just as
it was cancelled: the asking call and every call waiting on the card end as
aborted, nothing reaches Exa, nothing is remembered, and the next web call asks
again. Time spent on the card does not count against a
call's 25-second limit.

### The remembered choice: `websearch.json`

The answer lives in `websearch.json` beside the model files
(`~/.craze/native/websearch.json`, or `$CRAZE_HOME/native/`):

```json
{"version":1,"provider":"exa"}
```

or, after **Disable web search**, `{"version":1,"provider":false}`. It is
written whole, atomically, at `0600` (the directory `0700`); two sessions
answering at once leave the last answer, and each keeps its own. A file craze
cannot use — unreadable, not JSON, larger than 4 KiB, a version or provider it
does not know — counts as no answer, with one line saying so (never the
file's contents). If it cannot be written, the answer still holds for the
session that was asked, a line says so, and the next session asks again.
Delete the file to be asked again; `websearch = false` in `config.toml` wins
over it whatever it says.

The file tools refuse `websearch.json` as they refuse `providers.toml` — `read`,
`write` and `edit`, by any spelling, through a symlink or a hard link — and
`grep` and `glob` never show it, so the model cannot turn its own web search
on with them. `bash` is not a file tool: a command can still write the file.

### The stored web search key

[`craze auth login websearch/exa`](cli.md#craze-auth-login) stores a key for
Exa in `credentials.toml` beside the model files
(`~/.craze/native/credentials.toml`, or `$CRAZE_HOME/native/`), at `0600`: one
table per credential, here `[exa]` holding `api_key`.

```toml
[exa]
api_key = "…"
```

It is not a provider entry and not a table of `providers.toml` (which is read
strictly, so an older craze sharing the directory would refuse it): an older
craze never reads this file. The key a session's web search sends is decided
when the session opens, in this order:

1. `EXA_API_KEY`, when it holds a usable key;
2. else the stored key, when it is a usable key;
3. else none: Exa's keyless endpoint.

A value that cannot be a key — shorter than 8 bytes, or overlapping craze's
redaction marker — is skipped wherever it is, never sent, and named in one
line (the variable, or the file and `[exa] api_key`), never quoted. The stored
key is also a credential like any other: every native session redacts it from
tool output, whatever its `models.toml` says (`catalog = false` included) and
whether or not web search is on. It is read with the model table when a
session opens, and that one reading is both what the session redacts and what
its web search sends, so the search never sends a key the session would not
redact. A key stored while a session runs is learned at its next turn to be
redacted ([Keys stored while a session runs](#keys-stored-while-a-session-runs)),
and from then on sent by that session's search too, unless it opened with
`EXA_API_KEY`'s. The redactor learns the key first, so the search still never
sends a key the session would not redact.

craze reads the file leniently: tables and keys it does not know are ignored,
so a later craze can add to it. A file it cannot read — not valid TOML, a
symlink, not a regular file, larger than 1 MiB — gives no stored key, and an
`exa` that is not a table, or an `api_key` that is not a string, gives none
either; each is one line at session start and in `craze auth list`, naming the
file and the line or the key and never a value (a parser's own message, which
can quote the line holding the key, is never shown). A running session says
such a line once when the file changes to it, at its next turn. Such a file
never stops a session from starting. A regular file group or others can read
is made `0600` when a session opens, whether or not craze can parse it, with a
line saying so (a symlink's target is left alone).

Only the keys craze can read from the file are redacted: the file tools refuse
`credentials.toml`, but `bash` does not, so a command that prints it shows a
value in a table craze does not know, or every value in a file with a syntax
error, unredacted.

`craze auth login` and `logout` write it under its own lock,
`credentials.toml.lock`: they refuse a file they cannot read (nothing is
written; fix or remove it by hand), and an `exa` that is not a table; they
change only `[exa]`'s `api_key`, keep every other table and key, and rewrite
the file whole, atomically, at `0600` — comments are not kept, and the header
they write says so. The file tools refuse `credentials.toml` as they refuse
`providers.toml` and `websearch.json`, and `grep` and `glob` never show it.

### Rate limits and failures

Exa limits how fast it answers: its keyless endpoint a few calls at a time, a
keyed account 10 requests a second. Models send searches in parallel batches,
so the web search paces them:

- **At most four calls at once.** A session's searches and fetches, its
  sub-agents' included, share four places at Exa; a call past them waits for
  one. Time spent waiting does not count against the call's 25 seconds.
- **A rate limit is tried again.** A call Exa rate limits — an HTTP 429, or a
  keyed account's error result that names 429 — is sent again, up to three
  attempts in all, after a wait: Exa's `Retry-After` (a second when it sends
  none), times one to two (jitter), times the attempt. All of it fits in the
  call's 25 seconds; a wait that would not is skipped and the rate limit
  returned at once. A cancel while waiting stops the call.

What the model reads when a call fails anyway:

| Failure | Text |
|---|---|
| A rate limit, keyless | `Web search rate limited (HTTP 429) on Exa's keyless endpoint. Wait a few seconds before searching again. A free Exa key raises the limit: store one with 'craze auth login websearch/exa' (or set EXA_API_KEY); a key stored now is used from the next turn.` |
| A rate limit, keyed | `Web search rate limited (HTTP 429). Wait a few seconds before searching again, and send fewer searches at once.` |
| A keyless HTTP 403 (Exa's keyless endpoint refuses IPv6 and proxied connections) | `Web search refused (HTTP 403) by Exa's keyless endpoint, which refuses IPv6 and proxied connections. A free Exa key avoids this: store one with 'craze auth login websearch/exa' (or set EXA_API_KEY); a key stored now is used from the next turn.` |
| A bad key | `Web search authentication failed (HTTP 401)` |
| Any other status | `Web search request failed (HTTP <status>)` |
| A fetch of a missing page (`CRAWL_NOT_FOUND`) | `The page was not found (HTTP 404, or it no longer exists): <url>. Search for its current address.` |
| A site Exa could not reach (`CRAWL_UNKNOWN_ERROR`) | `Exa could not fetch <url>: the site may be unreachable or block crawlers. Try another source for the same information.` |
| A page with no text without JavaScript (`CRAWL_EMPTY_CONTENT`) | `Exa fetched <url> but found no readable text (the page may need JavaScript to render). Try a search: its excerpts may carry the page's text.` |
| Another crawl code | `Exa could not fetch <url> (<code>)` |
| A timeout | `Web search timed out after 25s` |

### What leaves your machine

To Exa: each search's query, each URL fetched, and, when there is one, your
Exa key — `EXA_API_KEY`, or the [stored](#the-stored-web-search-key) one — (in
a header, never under a test override). Not your files, your
conversation or any other key. Queries and URLs are kept wherever every tool's
input is kept: in the transcript's tool calls and, while the
[session journal](#session-journal) is on (the default), in the journal too,
so deleting a transcript leaves the journal's copy. The web search itself logs
nothing more. A call has 25
seconds and a reply at most 256 KiB; a rate limit, a refusal or a timeout is
an error the model reads, never an empty result.

The risks, which consent does not remove:

- **Pages and results are untrusted.** A page can carry instructions written
  for the model; the tools' descriptions tell it not to follow them, which is
  a request, not a guarantee. What a page says can steer a later `bash` call.
- **A query or a URL can carry data out.** Whatever the model puts in one
  reaches Exa and, for a fetch, the site — text from your workspace included,
  if a page talked it into that. In ask mode these are the session's only way
  out.
- **The choice can be changed from inside.** The file tools cannot write
  `websearch.json`, but a `bash` command can, and a session that wrote an
  Allow there gets web tools from its next session on. `websearch = false` in
  `config.toml` beats the file; a session that should never search is best
  started with that set.

## Cached results of waiting commands

When a message or plan is longer than `--max-message` allows, [`craze
wait`](cli.md#craze-wait), `craze new --wait` and `craze send --wait` print the
head and write the whole result to
`~/.cache/craze/results/<short>-<inc>-<turn>.md`: `<short>` is the session's
short id, `<inc>` the last 8 characters of the incarnation the turn ran in
(turn ids restart with each incarnation) and `<turn>` the turn's id. The files
are `0600` in a `0700` directory under the process's own `$HOME`, not
`CRAZE_HOME`, like the rest of `~/.cache/craze`. They are rewritten when the
same turn is waited on again, and craze does not read them back.

## Environment

| Variable | Purpose |
|----------|---------|
| `CRAZE_HOME` | The [craze directory](#the-craze-directory) (default `~/.craze`): `config.toml` and the [session index](#session-index) live directly inside it, and so does craze's own [`skills/`](#native-skills). `~/.agents/skills` and the plugin caches still follow `HOME` |
| `CRAZE_AGENT_BIN` | The launch's own provider's agent binary when `--agent-bin` is unset; never a session of another provider's ([Agent binaries](#agent-binaries)) |
| `CRAZE_PROVIDER` | Provider id when `--provider` is unset (`grok`, `claude`, `antigravity`, `codex` or `native`), read by the TUI, `craze prompt`, `craze serve` and `craze providers` — never by `craze new`, `craze new --wait` or the hub, which read `config.toml`'s `provider`; the retired `cursor` runs grok, with a warning ([Provider precedence](#provider-precedence)) |
| `CRAZE_OPENAI_TRANSPORT` | Overrides [`openai_transport`](#native-openai-transport) for a new native host (`auto`, `websocket`, or `sse`) |
| `CRAZE_SESSION_PROVIDER` | Set by craze: every agent a session spawns gets the session's provider id here (`grok`, `claude`, `antigravity`, `codex`), and so does every shell command a native session runs (`native`), replacing any it inherited, so a program the agent runs can tell which craze session it is inside. `craze new` reads it first to tell which provider the agent running it is on, and [refuses to start that same provider](cli.md#starting-your-own-provider) (exit 2) unless `--allow-same-provider` is given. [The hub](cli.md#the-hub) removes it from its hosts' environment |
| `CLAUDE_CODE_EXECUTABLE` | The `claude` a [claude session](#the-claude-provider) runs, when it is not the one on `PATH`. craze sets it in the adapter's environment to the path it resolved |
| `CRAZE_JOURNAL` | Turns the [session journal](#session-journal) off for this run when it reads as false. It cannot turn one on against `journal = false`, and a value craze cannot read as a bool turns it off with one line saying so. Empty or unset leaves the decision to the config file |
| `CRAZE_CONTROL_SOCKET` | Turns [the control socket](#the-control-socket) off for this run when it reads as false. It cannot turn one on against `control_socket = false`, and a value craze cannot read as a bool turns it off with one line saying so. Empty or unset leaves the decision to the config file |
| `CRAZE_DETACH` | Turns [detached hosts](#detached-hosts) off for this run when it reads as false: the session runs inside the TUI's own process and ends with the terminal. It cannot turn detaching on against `detach = false`, and a value craze cannot read as a bool turns it off with one line saying so. Empty or unset leaves the decision to the config file |
| `CRAZE_HUB_IDLE` | How long [the hub](cli.md#the-hub) waits, with no client and no live host, before it exits: a Go duration (`"30s"`, `"5m"`). Default 60 seconds; a value that is not a positive duration gives the default. Mostly of use in tests |
| `CRAZE_RUNTIME_DIR` | Overrides [the control socket's](#the-control-socket) runtime base (default: `$XDG_RUNTIME_DIR/craze`, then `/run/user/<uid>/craze` on Linux, then `/tmp/craze-<uid>`): an absolute path, short enough to leave room for `<ns>/<hostId>.sock` under `sun_path`'s limit. Set it, in the environment of every craze command, on a machine people also log in to, so a logout (which removes `/run/user/<uid>`) doesn't stop running hosts, though under `KillUserProcesses=yes` logind still kills a host started from the login session ([a waiter run detached](cli.md#a-waiter-run-detached)); tests use it too. See [Protocol reference](protocol.md#reaching-a-host) |
| `ANTHROPIC_API_KEY`, `FIREWORKS_API_KEY`, `META_API_KEY`, `OPENROUTER_API_KEY`, `ZHIPU_API_KEY` / `ZAI_API_KEY` | API keys for the native provider's [shipped providers](#the-shipped-catalog), tried before any inline `api_key`; a value under 8 bytes is skipped with a warning |
| `XAI_API_KEY` | Grok API key; preferred when initialize advertises `xai.api_key` (grok 1.0.x does; the unified build offers only `cached_token` and an interactive sign-in craze never picks) and grok has no stored sign-in, or one craze cannot check. grok's stored sign-in is a login in `GROK_AUTH`, else the file `GROK_AUTH_PATH` names when it is set, else `auth.json` in grok's home (`GROK_HOME`, else `~/.grok`); a relative `GROK_AUTH_PATH` or `GROK_HOME` is read from the session's workspace. With a stored sign-in, craze authenticates with `cached_token` first, as grok itself prefers it, and the key is tried only if that is not offered. Routing's billing inference is stricter: it infers `api_key` for a grok route only when the sign-in is confirmed absent; a route that declares `api_key` keeps it regardless ([craze resolve](cli.md#craze-resolve)) |
| `GROK_CODE_XAI_API_KEY` | Legacy alias for `XAI_API_KEY` |
| `GROK_AUTH`, `GROK_AUTH_PATH` | Read, never set: where grok takes its sign-in from besides its home. A login in `GROK_AUTH` counts as a stored sign-in; `GROK_AUTH_PATH` names the sign-in file grok reads in place of `auth.json` in its home, so an `auth.json` left there does not count while it names another file. Both decide grok's sign-in order and its billing inference (`XAI_API_KEY` above) |
| `CURSOR_API_KEY` | Read, never set. The unified grok build reads it at start and uses it ahead of its stored sign-in, so while it is exported routing infers `api_key` for every grok route, with or without a stored sign-in: a route declared `subscription` then needs `--allow-paid-fallback` ([craze resolve](cli.md#craze-resolve)) |
| `HERDR_ENV`, `HERDR_SOCKET_PATH`, `HERDR_PANE_ID` | Read, never set. `HERDR_ENV=1` with the other two set means craze is in a herdr pane and reports [host status](#host-status) to it; `HERDR_ENV` is then removed from the agent's environment |
| `ROOST_SOCKET`, `ROOST_TAB_ID` | Read, never set. `ROOST_SOCKET` set with a positive integer `ROOST_TAB_ID` means craze is in a roost tab and reports [host status](#host-status) to it |
| `ROOST_AGENT_HOOK` | Never read, never set by craze; plays no part in detecting roost. While craze reports [host status](#host-status) to roost, it is removed from the agent child's environment, so roost's own agent hooks stay inert inside craze's agent |

If none of `--agent-bin`, `CRAZE_AGENT_BIN` (each for the launch's own
provider only) and `[agents]` names one, each provider looks for its own name
on `PATH`: grok for `grok` only ([Agent binaries](#agent-binaries)).

## Cross-provider routing

`craze resolve` reads `routing`, `targets` and `roles` from config.toml.
Built-in targets are `sol`, `astra`, `neon`, `opus`, `fable` and opt-in `grok`
(`maker = "xai"`, `effort = "high"`, `cap = "20m"`, `version = "4.7"`, route
`grok` / `grok-4.7` with `version_template = "grok-{v}"` and `billing =
"subscription"`). `grok` is strictly opt-in and is not included in the default
`review`, `adversarial-review` or `panel` roles; invoke it directly with
`--target grok` (or `--target grok@4.6`) or opt in by overriding a role in
`config.toml` (writing an array replaces the entire default array):

```toml
[roles.panel]
seats = ["opus", "neon", "sol", "grok"]
```

Each target has a `maker`, an `effort` (one of `none`, `minimal`, `low`, `medium`, `high`,
`xhigh` and `max`, lowest first; `none` runs a model that lists it without
reasoning), a positive duration `cap`, an optional numeric `version`, and
ordered `routes`. An omitted field inherits its default.
Writing an array replaces the entire array. For example, `routes = []`
disables a target's routes. Each role supplies either ordered `candidates`
for a single target or ordered `seats` for a panel.

```toml
[routing]
allow_paid_fallback = false

[targets.sol]
cap = "12m"

[[targets.sol.routes]]
provider = "codex"
model = "gpt-6.2-sol"
version_template = "gpt-{v}-sol"
billing = "subscription"

[roles.review]
candidates = ["sol", "astra", "opus", "neon"]
```

Each route names its `provider` and `model`. Its optional `version_template`
expands `{v}` to the requested dotted version and `{v_dash}` to the same
version with dashes. Its `billing` class is `subscription`, `api_key` or
`metered`. Custom entries default to metered. A paid credential source
requires `allow_paid_fallback` or the command's explicit override, including
when a route is labeled subscription. The native source hold on an
environment-only key still applies. Unknown fields inside the routing tables,
invalid types, and references to unknown targets make routing fail closed.
So does a route whose `provider` is not one of `grok`, `claude`,
`antigravity`, `codex` and `native`; one naming the retired `cursor` says so,
with the route and what to run instead: `target "sol" route provider "cursor"
is retired; Cursor's models now run on grok: --provider grok --model
composer-2.5` (`craze resolve` and `craze review` exit 2). Point it at `grok`
with the model's id.

The billing policy covers how a route authenticates. Extra usage or flexible
credits enabled on a subscription account follow the provider account's own
settings. An active Claude overage record holds Claude routes. The offline
Codex probe checks CODEX_API_KEY and otherwise reports provisional subscription
eligibility. It reads no Codex configuration or credential files.

### Review provider permissions

Codex receives a read-only command sandbox and never approves escalation.
Local Codex hooks and MCP servers have their own permissions. A
subscription-only review checks the account and effective endpoint before
submitting a turn. Native review sessions offer and execute only read, grep and glob. They check the selected credential driver before a turn and cannot start child agents.

Claude runs in Manual mode with Edit, Write, MultiEdit, NotebookEdit and
Bash disallowed. Claude hooks and MCP servers have separate permissions.
An exported `CURSOR_API_KEY` makes a grok route API-key billed whatever grok
has stored: the unified grok build uses it ahead of its stored sign-in. A Grok
API key (`XAI_API_KEY`) makes a grok route API-key billed only while grok is
confirmed to have no stored sign-in: `GROK_AUTH` unset, and no file where grok
reads one — the one `GROK_AUTH_PATH` names, else `auth.json` in grok's home (a
relative `GROK_AUTH_PATH` or `GROK_HOME` read from the review workspace,
`-C`). With a stored grok sign-in, which grok uses over an xAI key, or a file
craze cannot check, the route keeps the billing it declares
([craze resolve](cli.md#craze-resolve)). The
probe can only mark a route as paid, never relax one: an inferred `api_key`
replaces a declared `subscription`, and a declared `api_key` or `metered`
route stays paid. Grok runs in the agent's Ask mode with automatic permission
approval disabled. Antigravity receives a read-only request and starts as
`agy acp`. The 1.5.18 adapter was observed writing inside and outside the
workspace without requesting permission under this configuration. Git checks
can report mutations only within the inspected worktree. Because of this
weaker containment, the default `review` role orders `sol`, `astra` and `opus`
ahead of `neon` (keeping Antigravity in the mix as a fallback and in `panel`),
and the default `adversarial-review` role excludes Antigravity.
