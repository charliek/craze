package main

// The session/load scripts, together because they are one replay seen several
// ways: `grok-load` is grok's (every notification tagged _meta.isReplay, a
// sub-agent lifecycle pair, a turn_completed, and a result carrying models
// alone), and the others are that replay's edges — an agent that refuses the
// id, one that never answers, one whose replay is longer than any client
// buffer, and one whose replay changes settings its result says nothing of.

import (
	"context"
	"encoding/json"
	"os"
	"strconv"

	"github.com/charliek/craze/internal/acp"
)

// replayToolCallID is the id the replayed tool call carries, with no live
// counterpart.
const replayToolCallID = "replay-0-1"

// The replayed transcript, in one place so a golden can be read against it.
const (
	replayUserChunk1 = "List the files in the"
	replayUserChunk2 = " current working directory in one line."
	replayThought    = "Recalling the earlier turn."
	replayToolTitle  = "List Directory"
	replayToolOutput = "main.py README.md"
	// Deliberately free of the word "restored": a replay golden's frame
	// script waits on <wait:text:restored> for the note that marks the end of
	// the replay, and an answer carrying that word would satisfy the wait
	// mid-replay instead.
	replayAnswer = "the workspace holds main.py and README.md"
)

// loadScript names the scripts that advertise loadSession, answer session/load,
// and refuse session/new. Every other script keeps loadSession false and
// answers session/load with the -32601 an agent without the capability sends.
func loadScript(script string) bool {
	switch script {
	case "grok-load", "load-missing", "load-hang", "load-long", "load-settings":
		return true
	}
	return false
}

// mainID is the session the scripts stream on: the id session/load was asked
// for, or the fixed fake id when no load has happened. Without it a craze that
// loads any other id would see its own prompts echoed onto a session it is not
// listening to.
func (s *server) mainID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadedID != "" {
		return s.loadedID
	}
	return fakeSessionID
}

// handleLoad answers one session/load. Every replay notification goes out
// before the reply: replay end is the RPC result, which is what the live
// agents do and what craze's LoadSession invariant rests on.
func (s *server) handleLoad(msg *acp.Message) {
	var p acp.LoadSessionParams
	_ = json.Unmarshal(msg.Params, &p)
	sid := p.SessionID
	if sid == "" {
		sid = fakeSessionID
	}
	s.mu.Lock()
	s.loadedID = sid
	s.mu.Unlock()

	switch s.behaviour {
	case "load-hang":
		// Answers nothing, ever. The client's own deadline is the only thing
		// that can end this call.
		return
	case "load-missing":
		// An id the agent does not have.
		_ = s.conn.ReplyErr(msg.ID, &acp.RPCError{Code: -32602, Message: "Session not found"})
	case "load-long":
		// The deadlock regression: far more replay events than a client's
		// event buffer holds, all of them before the RPC result. A client that
		// only starts draining once the load returns never gets there.
		for i := 0; i < 600; i++ {
			s.replayUpdate(sid, acp.SessionUpdate{
				SessionUpdate: acp.UpdateAgentMessage,
				Content:       &acp.ContentBlock{Type: "text", Text: "line " + strconv.Itoa(i+1) + "\n"},
			}, true)
		}
		s.reply(msg.ID, s.loadResult(sid))
	case "load-settings":
		// A replay that changes settings, and a result that contradicts every
		// one of them: grok's replay, a mode and a catalog update tagged as
		// replay, and grok's result, which carries neither modes nor options:
		// the mode goes back to grok's fallback and the options vanish. It is
		// the input for "the load reply overwrites what the replay said"
		// (craze plan 021, r23 finding 2).
		s.grokReplay(sid)
		s.replayUpdate(sid, map[string]any{
			"sessionUpdate": acp.UpdateCurrentMode,
			"currentModeId": "plan",
		}, true)
		s.replayUpdate(sid, map[string]any{
			"sessionUpdate": acp.UpdateConfigOption,
			"configOptions": []map[string]any{{
				"id": "effort", "name": "Effort", "category": "thought_level",
				"type": "select", "currentValue": "high",
				"options": []map[string]any{
					{"value": "low", "name": "Low"},
					{"value": "high", "name": "High"},
				},
			}},
		}, true)
		s.reply(msg.ID, s.loadResult(sid))
	default: // "grok-load"
		s.grokReplay(sid)
		// grok's load result: models alone — no modes, no configOptions.
		s.reply(msg.ID, s.loadResult(sid))
	}
}

// loadResult is grok's load result: {models} alone, unless
// CRAZE_FAKE_GROK_LOAD_OPTIONS asks for its options too.
func (s *server) loadResult(sid string) map[string]any {
	if model := os.Getenv("CRAZE_FAKE_GROK_LOAD_OPTIONS"); model != "" && s.grokUnified {
		return s.grokLoadWithOptions(sid, model)
	}
	return map[string]any{"models": s.grokModels(sid, true)}
}

// grokLoadWithOptions is CRAZE_FAKE_GROK_LOAD_OPTIONS=<model> (craze plan 060
// C2): a grok load result that carries the restored session's configOptions
// beside its models, the session restored on model at its default effort —
// the shape a test of settings applied over a load needs, which live grok's
// {models} alone gives it nothing to set.
func (s *server) grokLoadWithOptions(sid, model string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.grokSession(sid, true)
	if m, ok := st.lookup(model); ok {
		st.model, st.effort = m.id, m.defaultEffort
	}
	return map[string]any{"models": st.modelsBlock(), "configOptions": st.options()}
}

// grokReplay is grok's: the same transcript with params._meta.isReplay on
// every notification, a tool call that arrives already completed, and the
// sub-agent lifecycle and turn_completed that ride
// _x.ai/session_notification.
func (s *server) grokReplay(sid string) {
	child := "sub-1"
	desc := "List directory files"
	s.replayChunk(sid, "user_message_chunk", replayUserChunk1, true)
	s.replayChunk(sid, "user_message_chunk", replayUserChunk2, true)
	s.replayChunk(sid, acp.UpdateAgentThought, replayThought, true)
	s.replayUpdate(sid, map[string]any{
		"sessionUpdate": acp.UpdateToolCall,
		"toolCallId":    replayToolCallID,
		"title":         replayToolTitle,
		"status":        "completed",
		"content":       []map[string]any{replayToolContent()},
		"rawOutput":     map[string]any{"type": "Text", "text": replayToolOutput},
		"_meta":         map[string]any{"x.ai/tool": map[string]any{"name": "list_dir", "kind": "list"}},
	}, true)
	s.subagentNotifyMeta(sid, map[string]any{
		"sessionUpdate":     "subagent_spawned",
		"subagent_id":       child,
		"attempt_id":        "at1.test",
		"parent_session_id": sid,
		"parent_prompt_id":  "prompt-1",
		"child_session_id":  child,
		"subagent_type":     "explore",
		"description":       desc,
		"capability_mode":   "read-only",
		"role":              "explore",
		"model":             "grok-4.6",
	}, true)
	s.subagentNotifyMeta(sid, map[string]any{
		"sessionUpdate":    "subagent_finished",
		"subagent_id":      child,
		"attempt_id":       "at1.test",
		"child_session_id": child,
		"status":           "completed",
		"tool_calls":       1,
		"turns":            1,
		"duration_ms":      2873,
		"tokens_used":      4740,
		"output":           replayToolOutput,
	}, true)
	s.replayChunk(sid, acp.UpdateAgentMessage, replayAnswer, true)
	// The replayed terminator. Live grok sends it on a method craze does not
	// dispatch, but a client must not let a replayed one end a turn it never
	// started, so the fake puts it where it would be noticed.
	s.subagentNotifyMeta(sid, map[string]any{
		"sessionUpdate": acp.UpdateTurnCompleted,
		"prompt_id":     "prompt-1",
		"stop_reason":   acp.StopEndTurn,
	}, true)
}

func replayToolContent() map[string]any {
	return map[string]any{
		"type":    "content",
		"content": map[string]any{"type": "text", "text": replayToolOutput},
	}
}

func (s *server) replayChunk(sid, kind, text string, replay bool) {
	s.replayUpdate(sid, acp.SessionUpdate{
		SessionUpdate: kind,
		Content:       &acp.ContentBlock{Type: "text", Text: text},
	}, replay)
}

// replayUpdate is update() with grok's replay tag: _meta.isReplay sits on the
// notification params, beside sessionId and update, not inside the update.
func (s *server) replayUpdate(sid string, upd any, replay bool) {
	raw, err := json.Marshal(upd)
	if err != nil {
		return
	}
	params := map[string]any{"sessionId": sid, "update": json.RawMessage(raw)}
	if replay {
		params["_meta"] = map[string]any{"isReplay": true}
	}
	body, err := json.Marshal(params)
	if err != nil {
		return
	}
	_ = s.conn.Notify(context.Background(), acp.MethodSessionUpdate, json.RawMessage(body))
}
