package main

// The fake's base dialect is grok (craze plan 060): an unprefixed script <name>
// is grok-<name> (canonicalScript), the grok- prefix staying as an alias. A
// grok-<name> script is either one of grok's own (grokNative: its turn, its
// catalog or its load are grok-shaped through and through) or runs the
// dialect-neutral behaviour <name> (grokBehaviours) over the unified grok
// dialect (grok.go): grok's initialize, auth, session/new, prompt_complete and
// load result around it.
//
// Where a behaviour sends something of its own around session/new, it is
// grok-shaped:
//
//	grok-preinstall     the mode, title and moved catalog land before
//	                    session/new's reply, the catalog grok's with the model
//	                    on composer-2.5 (grokPreinstallModel)
//	grok-edit-race      the raced call is a search_replace, the tool name grok
//	                    edits are told by
//	grok-load-long      the 600 chunks are tagged _meta.isReplay, and the
//	                    result is grok's {models}
//	grok-load-settings  grok's replay, then a mode and a catalog the result
//	                    ({models} alone) says nothing of
//	grok-planmode       the session starts in plan, and the implement mode its
//	                    turns are judged by is grok's default
//	grok-modellate      session/new's catalog without its model option, and
//	                    session/set_model answered {} for any id with nothing
//	                    pushed: the agent whose first model option arrives
//	                    only after a set_model (grok's own shape after a
//	                    load, whose result carries no catalog)
//	grok-modelconfig-refuse session/set_model answered -32601: the model moves
//	                    through set_config_option alone
//
// grok-noauth advertises no sign-in method in place of grok's.

import (
	"strings"

	"github.com/charliek/craze/internal/acp"
)

// grokNative are the scripts that are grok's own, named in full: their
// behaviour is the script itself.
var grokNative = map[string]bool{
	"grok-echo": true, "grok-target": true, "grok-ask": true, "grok-ask-wrapped": true, "grok-plan": true,
	"grok-edits": true, "grok-load": true, "grok-long-turn": true, "grok-long-turn-fallback": true,
	"grok-prompt-dump": true, "grok-reject-image": true,
	"grok-btw": true, "grok-btw-missing": true, "grok-btw-escape": true,
	"grok-subagent": true, "grok-subagent-fail": true, "grok-subagent-two": true,
	"grok-subagent-two-hold": true, "grok-subagent-nested": true, "grok-subagent-late": true,
	"grok-subagent-late-hold": true, "grok-subagent-hold": true, "grok-subagent-cancel": true,
	"grok-subagent-cancel-early": true,
	"grok-legacy":                true, "grok-legacy-prompt-dump": true,
}

// grokBehaviours are the dialect-neutral behaviours a grok-<name> script (or
// the bare <name>) runs over grok.
var grokBehaviours = map[string]bool{
	"review-complete-on-cancel": true, "review-short": true, "review-damaged-index": true,
	"dirty_tree": true, "stall": true, "empty": true, "followup": true, "tool": true, "tasks": true,
	"effort": true, "modelconfig": true, "modelconfig-refuse": true, "modellate": true,
	"preinstall": true, "permission": true, "hang": true, "hang-ack": true, "sigint-hold": true,
	"authfail": true, "noauth": true, "diff": true, "bigdiff": true, "bash": true,
	"commands": true, "nocommands": true, "callorder": true, "markdown": true, "title": true,
	"planmode": true, "env": true, "turnfail": true, "long-reply": true, "edit-race": true, "edit-paths": true,
	"load-missing": true, "load-hang": true, "load-long": true, "load-settings": true,
	"exit-two-lines": true,
}

// otherDialect reports whether script is another dialect's (claude, agy,
// codex): one canonicalScript leaves alone.
func otherDialect(script string) bool {
	return claudeScript(script) || antigravityScript(script) || strings.HasPrefix(script, "codex-")
}

// canonicalScript is script with its dialect named: an unprefixed script is
// grok's, grok-<script>.
func canonicalScript(script string) string {
	if otherDialect(script) || grokScript(script) {
		return script
	}
	return "grok-" + script
}

// knownGrokScript reports whether a canonical grok script is one the fake
// runs.
func knownGrokScript(script string) bool {
	if grokNative[script] {
		return true
	}
	rest, ok := strings.CutPrefix(script, "grok-")
	return ok && grokBehaviours[rest]
}

// behaviourOf is the behaviour a canonical script runs: <name> for
// grok-<name> when <name> is a dialect-neutral behaviour, else script itself.
func behaviourOf(script string) string {
	if rest, ok := strings.CutPrefix(script, "grok-"); ok && !grokNative[script] && grokBehaviours[rest] {
		return rest
	}
	return script
}

// grokPreinstallModel is the model grok-preinstall's pre-reply catalog moves
// the session to, named here because the test reads it back.
const grokPreinstallModel = "composer-2.5"

// grokPreinstallUpdates is preinstallUpdates over grok: the same mode and
// title, and the session's catalog as grok would push it with the model moved
// to grokPreinstallModel — every one contradicting the session/new reply that
// follows. The session's state is left on its start model, as that reply
// says.
func (s *server) grokPreinstallUpdates() {
	s.update(fakeSessionID, map[string]any{
		"sessionUpdate": acp.UpdateCurrentMode,
		"currentModeId": "plan",
	})
	s.update(fakeSessionID, map[string]any{
		"sessionUpdate": acp.UpdateSessionInfo,
		"title":         preinstallTitle,
	})
	st := newGrokState()
	st.model = grokPreinstallModel
	s.update(fakeSessionID, map[string]any{
		"sessionUpdate": acp.UpdateConfigOption,
		"configOptions": st.options(),
	})
}

// grokWithoutModel is opts without the model option: grok-modellate's
// session/new catalog.
func grokWithoutModel(opts []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(opts))
	for _, o := range opts {
		if o["id"] != grokModelOpt {
			out = append(out, o)
		}
	}
	return out
}
