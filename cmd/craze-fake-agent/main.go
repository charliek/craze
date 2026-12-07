package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

const usage = `craze-fake-agent is a scripted ACP stdio server for tests.

Usage:
  craze-fake-agent [flags] [ignored...]

The base dialect is grok's (unified build, below): an unprefixed script <name>
is grok-<name>, the grok- prefix an alias. The claude-, antigravity- and
codex- scripts speak their own agents' dialects.

Flags:
  -script string
        Scripted behavior (default "echo"):
          echo        initialize, authenticate, session/new; echo prompt text
          followup    first prompt and second prompt return different replies
          sigint-hold echo for the first prompt; every later prompt waits for
                      session/cancel (answered cancelled) or, with
                      CRAZE_FAKE_GATE set, one byte from that FIFO (answered
                      as echo): a signal sent between turns always finds the
                      second turn in flight
          tool        emit a tool_call update then a text chunk
          tasks       emit two tool_calls with updates, then text "done tasks"
          diff        read tool with rawOutput plus an edit tool with a diff
          bigdiff     edit tool with 200 KiB diff sides
          bash        execute tool completing with exitCode 127
          grok-subagent one grok explore child with progress and finish
          grok-subagent-fail same, child finishes failed
          grok-subagent-two two parallel children, colliding tool ids
          grok-subagent-two-hold same, hangs after sub-1's progress instead
                      of finishing (a golden's last event to wait on)
          grok-subagent-nested grandchild spawned on the child's session
          grok-subagent-late child still running at prompt_complete
          grok-subagent-late-hold same off-beat prompt_complete, but the
                      child is then held forever (no late line, no finish):
                      the running frame can never race a child that finished
          grok-subagent-cancel cancel with a running child (finish after)
          grok-subagent-cancel-early cancel after the child finished
          commands    echo, but session/new advertises 24 commands with long
                      descriptions (one of them multi-line) for the slash menu
          nocommands  echo, but no available_commands_update ever comes
                      (a SET-COMMANDS directive aside): the session learns no
                      agent commands, and no catalog arrives to set off a
                      skill rescan
          callorder   nocommands, and every reply ends with a receipt naming
                      each session/prompt and session/cancel read so far, in
                      arrival order
          markdown    a thought run, then one reply exercising markdown-lite
          title       session_info_update then echo
          env         reply "envset: <names> :end" naming which of
                      ROOST_AGENT_HOOK, ROOST_TAB_ID, HERDR_ENV and
                      HERDR_PANE_ID are set in the agent's environment
                      ("none" when none is)
          planmode    session/new in plan mode; replies planned/implementing
          effort      same as echo (session/new includes effort configOptions)
          modelconfig same as echo: grok's session/new catalog already
                      carries the category "model" config option
          modelconfig-refuse same, and session/set_model is answered -32601:
                      the shape of an agent that has no session/set_model and
                      keeps its model among its options, so a client that
                      tried set_model first would have to fall back to
                      set_config
          modellate   echo with no model option at session/new and no
                      session/set_model follow-up of its own: the shape of an
                      agent whose FIRST config list arrives only after
                      session/set_model has been answered, still carrying the
                      model value it held before that set_model, is delivered
                      by the test itself (r28 finding 3), so the schedule that
                      exercises it is forced rather than raced on the wire
          preinstall  echo, but a current_mode_update, a session_info_update
                      and a moved config list are sent BEFORE session/new is
                      answered, so every one of them is dispatched ahead of the
                      snapshot that reply carries — and contradicts it
          permission  request allow_once / reject_once and wait for the client
          hang        do not finish the prompt until session/cancel
          hang-ack    hang, plus one "ack: <prompt text>" chunk sent first so a
                      client can wait for proof the prompt was read before it
                      cancels, instead of racing session/cancel against
                      session/prompt on the wire
          authfail    initialize ok, authenticate error
          exit-two-lines reads its first request (craze's initialize), leaves
                      it unanswered, writes "Error: KEYCHAIN LOCKED" and "Run
                      unlock and retry." to stderr and exits 1: an agent that
                      dies at its start with two lines to say why, as an
                      agent does on a locked keychain. The request is read first,
                      so it was written before the exit: the call fails with
                      the exit's status, never with a write's broken pipe
          long-reply  echo's session, but every prompt is answered with 600
                      message chunks, "line 1" to "line 600", then end_turn
          turnfail    a normal session whose session/prompt fails with a
                      JSON-RPC error (-32000 "the turn failed")
          noauth      initialize with empty authMethods; reject authenticate
          grok-echo   grok initialize/auth; echo; x.ai/session/prompt_complete
          grok-target grok-echo with grok-4.7 and grok-4.6 in its unified catalog
          grok-ask    x.ai/ask_user_question then complete
          grok-plan   x.ai/exit_plan_mode then complete
          grok-ask-wrapped wrapped _x.ai/ask_user_question then complete
          grok-edits  tool calls ending and naming paths every way a
                      result's files is told from (grok's tool names, its plan
                      file), then text "edited"
          edit-paths  grok tool calls ending and naming paths every way a
                      path can be spelled (relative, symlinked, file: URIs,
                      outside the workspace, 70 at once), then text "edited"
          edit-race   a completed edit before session/new's reply; its failed
                      update after, once CRAZE_FAKE_GATE lets it
          grok-long-turn two 600 ms execute tools then DONE step1 step2, with
                      x.ai/queue/changed at turn start and x.ai/interject
                      merged at the next tool result (DONE step1
                      <interjection> step2)
          grok-long-turn-fallback interjections are never merged: each becomes
                      grok's own interject-fallback turn once the session is
                      idle, ended by turn_completed alone
          grok-load   advertises loadSession; session/load replays a two-chunk
                      user message, a thought, a completed tool_call and a
                      reply, all tagged _meta.isReplay, a
                      subagent_spawned/finished pair and a turn_completed on
                      _x.ai/session_notification; answers {models} alone
          load-missing session/load fails -32602 "Session not found"
          load-hang   session/load is never answered
          load-long   session/load replays 600 message chunks then answers
          load-settings grok-load's replay plus a current_mode_update and a
                      config_option_update, answered by a result that says
                      nothing of either ({models} alone)
          grok-prompt-dump echo's session, but each prompt is answered with
                      one chunk listing its blocks: "prompt N: K blocks", then
                      per block its index and type, a text block's quoted
                      text, an image's mimeType, data=<base64 length>,
                      bytes=<decoded length> and uri
          grok-btw    grok-echo, and _x.ai/btw is answered "btw: <question>" in
                      grok's nested shape ({"result":{"answer":...}}), recorded
                      in the prompt dump as {"btw":"<question>"}; a question
                      holding HOLD-BTW is never answered; the bare x.ai/btw
                      answers -32601
          grok-btw-missing the same, but _x.ai/btw is answered -32601, as an
                      older grok does
          grok-btw-escape the same, but the answer carries terminal escape
                      sequences ("btw: \x1b[31m<question>\x1b[0m\x07"), and
                      HOLD-BTW is not special
          grok-reject-image a prompt carrying an image block is refused
                      -32602 (after one message chunk when its text holds
                      SAY-FIRST); the resend that follows it first gets a
                      queue/changed naming the refused prompt (p-<n-1>) alone,
                      by the resend's block 1, and that prompt's
                      prompt_complete (cancelled), then its own queue entry,
                      dump, prompt_complete and a reply carrying its promptId
                      (p-<n>)

          claude-basic claude-agent-acp 0.107.3's shape (claude.go): no auth
                      methods, an _auth/status_update after initialize, setup
                      requests whose configOptions apply in order and are
                      skipped silently when refused; prompt directives STOP,
                      WRITE, WRITE-NOONCE, FAST-ON, AUTH-LATER, TOOL-FAIL,
                      TOOL-EXIT, HANG; the CRAZE_FAKE_CLAUDE_* knobs shape
                      the rest
          claude-load the same with loadSession, a short replay, and
                      session/new refused
          claude-ask, claude-ask-odd, claude-plan, claude-plan-odd,
          claude-steer claude-basic whose other prompts run a card turn
                      (claude_cards.go): AskUserQuestion's form (MULTI: two
                      questions), forms craze cannot show, ExitPlanMode, every
                      odd plan exit, and a turn held for _session/steering;
                      each says the answer it got
          claude-wake, claude-wake-early, claude-wake-placeholder,
          claude-wake-placeholder-late, claude-wake-opentool,
          claude-wake-nousage, claude-wake-trailing, claude-replay-load,
          claude-notice-idle, claude-compaction-idle, claude-subagent,
          claude-subagent-nested, claude-subagent-early-child,
          claude-subagent-reuse, claude-subagent-unknown, claude-child-ask,
          claude-held-bg-subagent, claude-unattended-bg
                      background work and children (claude_bg.go): wakes
                      with no prompt in flight, idle traffic, sub-agents
                      announced with subagent_update, and the held prompt
          claude-usage, claude-overage, claude-errors
                      usage and plan limits, the overage guard's trips and
                      the prompt errors (claude_usage.go)
          antigravity-basic agy 1.5.14's shape (antigravity.go): string ids
                      on its requests, a catalog of base models with
                      thought_level beside them, a load that replays and
                      comes back on the default; a prompt's first word picks
                      its turn (ASK, RUN, SLEEP, EDITS, PLAN, SUBAGENTS, ...)
          antigravity-loggedout
                      session/new and session/load answer -32000
                      "Authentication required"

Every script advertises promptCapabilities as its dialect's live agent does:
image true for the grok scripts (the unified build), false for the
grok-legacy ones (grok 1.0.x).

The grok- scripts answer as the unified grok build does (grok.go):
cached_token and grok.com auth, modes default/plan/ask, and a per-model
catalog of four models in the agent's order — composer-2.5 (fast, no effort),
gpt-6.2-sol (effort low..max, fast), muse-spark-1.3 (effort minimal..max, no
fast; the start model) and kimi-k3 (effort low/high/max, no fast) — with
reasoning_effort under thought_level and fast under no category;
set_config_option is stateful: a model change rebuilds the options, lands on
the new model's default effort and keeps the session's fast; every set answers
the options, then sends an _x.ai/session_notification model_changed and pushes
the same options as a config_option_update, in that order (live grok 2.0.13).

The dialect-neutral behaviours above (grokvariants.go) run over that unified
dialect, named bare or grok-<name> alike; where one speaks around session/new
it is grok-shaped: preinstall's mode, title and moved catalog land before
session/new's reply with the model on composer-2.5; edit-race's raced call is
a search_replace; planmode starts in plan, its implement mode grok's default;
load-long's 600 chunks are tagged _meta.isReplay and answered by grok's
{models}; modellate's session/new catalog lacks its model option, and
session/set_model is answered {} for any id; modelconfig-refuse answers
session/set_model -32601; noauth advertises no sign-in method.

          grok-legacy grok 1.0.x's shape over grok-echo: xai.api_key and
                      cached_token, image:false, no modes, one model
                      (grok-4.6), effort low/high under model_option, no fast,
                      and a set_config_option answered {}
          grok-legacy-prompt-dump grok-prompt-dump over that same shape

The load scripts (grok-load and the load- scripts) refuse session/new with an
error, so a test can prove no client fell back to it. Every other script
advertises loadSession false and answers session/load with -32601.

Environment:
  --version            print CRAZE_FAKE_ADAPTER_VERSION (default 0.107.3) and
                       exit, whatever the script: the claude adapter's
                       preflight answer.
  CRAZE_FAKE_DUMP_ENV=<path>  every script writes its environment here at
                       startup, sorted, one variable a line: by name alone,
                       except CRAZE_SESSION_PROVIDER, CLAUDE_AGENT_ACP_PROTOCOL
                       and CLAUDE_CODE_EXECUTABLE, written NAME=value.
  CRAZE_FAKE_LINGER=1  do not exit when stdin closes: stay alive until a signal
                       ends the process, or 30 s at most. Without it the fake
                       dies of its own closed stdin however craze exits, so a
                       test cannot tell an agent craze shut down from one it
                       orphaned.
  CRAZE_FAKE_STUBBORN=1  CRAZE_FAKE_LINGER for 90 s, and SIGTERM, SIGINT,
                       SIGHUP and SIGPIPE are ignored: only SIGKILL ends the
                       process before then, so a test can prove a detached
                       host's spawner kills the agent's process group itself.
  CRAZE_FAKE_STDERR=<line>  every script except hang and hang-ack writes this
                       line to stderr once at startup and once per
                       session/prompt. hang and hang-ack stay silent, by the
                       same house rule that keeps their behaviour otherwise
                       unchanged.
  CRAZE_FAKE_GATE=<path>  tasks stops after its first tool_call until it has
                       read one byte from <path>, a FIFO: the test writes one
                       byte per turn to release it, so it can act while the
                       turn is known to be in progress. Unset, tasks runs
                       straight through. sigint-hold's held prompts also end
                       on that byte, answered as echo, and every step of the
                       long-turn scripts waits for one (CRAZE_FAKE_STEP is
                       then unused): a turn held for as long as the test needs.
                       So does a grok-long-turn-fallback fallback turn whose
                       interjection's text contains HOLD-FALLBACK, in place of
                       its fixed window.
  CRAZE_FAKE_DUMP_PROMPTS=<path>  every script appends one JSON line to this
                       file per session/prompt it reads ({"prompt":[blocks]},
                       each block as prompt-dump describes it) and per
                       x.ai/interject ({"interject":"<text>"}), in arrival
                       order.
  CRAZE_FAKE_DUMP_CALLS=<path>  every script appends one line to this file per
                       request and notification it reads, in arrival order:
                       the method, and for session/set_config_option a space
                       and "<configId>=<value>".
  CRAZE_FAKE_SET_GATE=<path>  every session/set_config_option is answered only
                       once one byte has been read from <path>, a FIFO (one
                       byte per set), off the read loop: the fake reads -- and
                       CRAZE_FAKE_DUMP_CALLS records -- whatever craze sends
                       while a set is held.
  CRAZE_FAKE_SET_REFUSE=<id>  every session/set_config_option of option <id>
                       is refused -32602 (data.message "Refused config option:
                       <id>"), after CRAZE_FAKE_SET_GATE's byte when that is
                       set too.
  CRAZE_FAKE_LATE_CATALOG=1  session/new's available_commands_update is held
                       back until the first session/prompt is read, and sent
                       then, ahead of that prompt's turn: the catalog lands
                       while craze's first prompt is in flight, the schedule
                       the image resend's heard rule has to survive (craze
                       plan 033 C3r) without a race against the reader.
  CRAZE_FAKE_GROK_REPLY_ONLY=1  on a unified grok- script, a
                       session/set_config_option sends neither model_changed
                       nor a config_option_update after its reply: the reply
                       alone carries the new catalog.
  CRAZE_FAKE_GROK_FAST=true  on a unified grok- script, the session starts
                       with fast on.
  CRAZE_FAKE_GROK_PUSH=before|after|model-after  on a unified grok- script,
                       a set of the model is followed by a push that moves
                       the session: its list with the last knob (fast, else
                       effort) moved, written just BEFORE the reply (the
                       reply's list stands) or after it (the knob stays
                       moved); or, model-after, the next model's list after
                       the reply (the agent moving the model on its own).
  CRAZE_FAKE_GROK_LOAD_OPTIONS=<model>  on a unified grok load script, the
                       load result carries the restored session's
                       configOptions, the session on <model> at its default
                       effort.
  CRAZE_FAKE_SESSION_ID=<id>  session/new answers this session id instead of
                       fake-session-1, so several sessions in one test HOME
                       are several rows of its session index. {dir} in it is
                       the name of the agent's working directory -- the
                       session's workspace -- for the hosts one terminal
                       starts, which inherit its environment.

Every script, whatever it does with a prompt, first reads two directives: a
prompt whose text starts "SET-COMMANDS a,b" makes the agent send an
available_commands_update naming exactly the commands a and b, before the turn
starts. Sent twice with the same names it is a repeat of an identical catalog. Likewise
"SET-TITLE <text>" sends a session_info_update titled <text>, the agent naming
its own session.

Unknown arguments (including acp, agent, stdio, --always-approve, --yolo,
--no-auto-update, --dangerously-skip-permissions) are ignored so this binary
can stand in for grok agent stdio, claude-agent-acp or agy acp.
`

func main() {
	script := "echo"
	if env := os.Getenv("CRAZE_FAKE_SCRIPT"); env != "" {
		script = env
	}
	args := os.Args[1:]
	for _, a := range args {
		if a == "--version" {
			// The claude adapter's preflight (craze plan 052 § A4): answered
			// whatever the script, since it is spawned with no -script.
			adapterVersion()
		}
	}
	isCodexArg := false
	for _, a := range args {
		if a == "app-server" {
			isCodexArg = true
			break
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprint(os.Stdout, usage)
			os.Exit(0)
		case a == "-script" || a == "--script":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "craze-fake-agent: -script requires a value")
				os.Exit(2)
			}
			i++
			script = args[i]
		case strings.HasPrefix(a, "-script="):
			script = strings.TrimPrefix(a, "-script=")
		case strings.HasPrefix(a, "--script="):
			script = strings.TrimPrefix(a, "--script=")
		}
	}
	if isCodexArg && !strings.HasPrefix(script, "codex-") {
		script = "codex-basic"
	}
	if strings.HasPrefix(script, "codex-") {
		switch script {
		case "codex-basic", "codex-dirty-quota", "codex-quota", "codex-session-budget", "codex-apikey-quota", "codex-subscription-refused", "codex-paid-endpoint", "codex-loggedout", "codex-apikey", "codex-custom-provider",
			"codex-approval", "codex-filechange-approval", "codex-ask", "codex-ask-secret",
			"codex-ask-freetext", "codex-hang", "codex-hang-interrupt", "codex-steer",
			"codex-resume", "codex-resume-missing", "codex-child-thread", "codex-foreign",
			"codex-completed-before-reply", "codex-error-401", "codex-retry-usagelimit",
			"codex-retry-context", "codex-exit-zero-midturn", "codex-exit-nonzero-midturn",
			"codex-complete-then-exit", "codex-permissions-req", "codex-slow-ratelimits",
			"codex-model-multipage", "codex-model-loop-cursor", "codex-edits",
			"codex-exit-two-lines":
		default:
			fmt.Fprintf(os.Stderr, "craze-fake-agent: unknown codex script %q\n", script)
			os.Exit(2)
		}
		dumpArgv()
		dumpEnv()
		if script == "codex-exit-two-lines" {
			exitTwoLines()
		}
		if err := runCodex(script); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	script = canonicalScript(script)
	if !knownGrokScript(script) && !knownOtherScript(script) {
		fmt.Fprintf(os.Stderr, "craze-fake-agent: unknown script %q\n", script)
		os.Exit(2)
	}
	dumpArgv()
	dumpEnv()
	if behaviourOf(script) == "exit-two-lines" {
		exitTwoLines()
	}
	if err := run(script); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// exitTwoLines is exit-two-lines (plan 035 A6): an agent that dies at its
// start with two lines on its stderr, as an agent does on a locked keychain.
// It reads its first request — craze's initialize — before it says anything,
// so that request was written while the agent ran: the call is still pending
// at the exit and fails with the exit's status (acp: agent exited: exit
// status 1), never with the broken pipe a write to an agent already gone
// would get, whatever the scheduling.
func exitTwoLines() {
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	fmt.Fprint(os.Stderr, "Error: KEYCHAIN LOCKED\nRun unlock and retry.\n")
	os.Exit(1)
}

// knownOtherScript reports whether script is one of the claude or agy
// scripts the fake runs.
func knownOtherScript(script string) bool {
	switch script {
	case "claude-basic", "claude-load",
		"claude-ask", "claude-ask-odd", "claude-plan", "claude-plan-odd", "claude-steer",
		"claude-wake", "claude-wake-early", "claude-wake-placeholder", "claude-wake-placeholder-late",
		"claude-wake-opentool", "claude-wake-nousage", "claude-wake-trailing",
		"claude-replay-load", "claude-notice-idle", "claude-compaction-idle",
		"claude-subagent", "claude-subagent-nested", "claude-subagent-early-child",
		"claude-subagent-reuse", "claude-subagent-unknown", "claude-child-ask",
		"claude-held-bg-subagent", "claude-unattended-bg",
		"claude-usage", "claude-overage", "claude-errors",
		"antigravity-basic", "antigravity-loggedout":
		return true
	}
	return false
}

func dumpArgv() {
	p := os.Getenv("CRAZE_FAKE_DUMP_ARGV")
	if p == "" {
		return
	}
	_ = os.WriteFile(p, []byte(strings.Join(os.Args[1:], "\n")+"\n"), 0o644)
}
