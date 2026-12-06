package main

// The grok variants (craze plan 060 C2): grok-<name> runs the behaviour the
// unprefixed <name> script has — its prompt turn, its catalog, its load — over
// the unified grok dialect (grok.go) instead of cursor's: grok's initialize,
// auth, session/new, prompt_complete and load result around it. They are for
// the tests of craze behaviours no dialect owns, which have to keep running
// once cursor is gone.
//
// Where the unprefixed behaviour sends something in cursor's own shape, the
// variant sends grok's instead:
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
//	                    turns are judged by is grok's default, not agent
//	grok-modellate      session/new's catalog without its model option, and
//	                    session/set_model answered {} for any id with nothing
//	                    pushed: the agent whose first model option arrives
//	                    only after a set_model (grok's own shape after a
//	                    load, whose result carries no catalog)
//
// grok-hang, grok-hang-ack, grok-commands, grok-nocommands, grok-callorder,
// grok-load-missing, grok-load-hang, grok-authfail, grok-noauth and
// grok-permission are their unprefixed behaviour unchanged (grok-noauth advertises no sign-in method in
// place of grok's).

import (
	"strings"

	"github.com/charliek/craze/internal/acp"
)

// grokVariants are the behaviours a grok-<name> script runs.
var grokVariants = map[string]bool{
	"hang":          true,
	"hang-ack":      true,
	"commands":      true,
	"nocommands":    true,
	"callorder":     true,
	"preinstall":    true,
	"edit-race":     true,
	"load-missing":  true,
	"load-hang":     true,
	"load-long":     true,
	"load-settings": true,
	"modellate":     true,
	"authfail":      true,
	"noauth":        true,
	"planmode":      true,
	"permission":    true,
}

// behaviourOf is the behaviour script runs: <name> for grok-<name> when
// <name> is a grok variant's, else script itself.
func behaviourOf(script string) string {
	if rest, ok := strings.CutPrefix(script, "grok-"); ok && grokVariants[rest] {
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
