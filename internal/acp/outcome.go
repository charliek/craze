package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// PickKind returns the id of the option that answers kind. An option whose
// id spells the kind itself (grok's "allow-once" for allow_once) wins over
// the first option of that kind: grok prepends "enable-always-approve", also
// kind allow_once, to every request, and picking it by position would turn
// on always-approve for the rest of the session when the user asked to allow
// one call.
func PickKind(opts []PermissionOption, kind string) (string, bool) {
	first := ""
	for _, o := range opts {
		if o.Kind != kind || o.OptionID == "" {
			continue
		}
		if KindSpelledBy(o.OptionID, kind) {
			return o.OptionID, true
		}
		if first == "" {
			first = o.OptionID
		}
	}
	return first, first != ""
}

// KindSpelledBy reports whether an option id is the kind under another
// spelling: case and the dash/underscore choice are ignored.
func KindSpelledBy(id, kind string) bool {
	norm := func(s string) string {
		return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "-", "_"))
	}
	return norm(id) == norm(kind)
}

// PickYoloAllow selects allow_always, then allow_once, using the option's own id.
func PickYoloAllow(opts []PermissionOption) (string, bool) {
	if id, ok := PickKind(opts, KindAllowAlways); ok {
		return id, true
	}
	return PickKind(opts, KindAllowOnce)
}

func optionIDInRequest(opts []PermissionOption, id string) bool {
	if id == "" {
		return false
	}
	for _, o := range opts {
		if o.OptionID == id {
			return true
		}
	}
	return false
}

type outcomeField struct {
	key   string
	value any
}

// outcome builds every reply body craze sends to a blocking agent request:
// {"outcome":{"outcome":"<name>", …fields}} with the fields in the order
// given. This is the single place the nesting lives, so switching to the
// fallback shape recorded in plan §9 is a change to this function alone.
func outcome(name string, fields ...outcomeField) json.RawMessage {
	var b bytes.Buffer
	b.WriteString(`{"outcome":{"outcome":`)
	writeJSON(&b, name)
	for _, f := range fields {
		b.WriteByte(',')
		writeJSON(&b, f.key)
		b.WriteByte(':')
		writeJSON(&b, f.value)
	}
	b.WriteString(`}}`)
	return b.Bytes()
}

func writeJSON(b *bytes.Buffer, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		b.WriteString("null")
		return
	}
	b.Write(raw)
}

func selectedOutcome(optionID string) json.RawMessage {
	return outcome("selected", outcomeField{"optionId", optionID})
}

func cancelledOutcome() json.RawMessage {
	return outcome("cancelled")
}

func grokFlatOutcome(name string, fields ...outcomeField) json.RawMessage {
	var b bytes.Buffer
	b.WriteString(`{"outcome":`)
	writeJSON(&b, name)
	for _, f := range fields {
		b.WriteByte(',')
		writeJSON(&b, f.key)
		b.WriteByte(':')
		writeJSON(&b, f.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// errUnsupportedDialect is an outcome builder's answer for a dialect it has no
// reply shape for. No production path reaches it: dialectHandles refuses every
// request a dialect has no business sending before a handler can run.
func errUnsupportedDialect(d DialectID) error {
	return fmt.Errorf("acp: unsupported dialect %q", d)
}

// cancelledResult is the cancelled reply in the request's own shape: grok's
// flat outcome for its ask and plan, the elicitation withdrawal for a form,
// and ACP's nested cancelled outcome for a permission request on every
// dialect. An ask or plan method on a dialect that has no such method is an
// error (errUnsupportedDialect).
func cancelledResult(d DialectID, method string) (json.RawMessage, error) {
	switch {
	case isGrokAskMethod(method) || isGrokPlanMethod(method):
		if d == DialectGrok {
			return grokFlatOutcome("cancelled"), nil
		}
		return nil, errUnsupportedDialect(d)
	case method == MethodElicitationCreate:
		// An elicitation still open at a cancel, a close or its turn's end
		// is withdrawn as Esc withdraws it in Claude Code (plan 052 § B4).
		return elicitationResult("cancel", nil), nil
	}
	return cancelledOutcome(), nil
}

// askOutcome answers every question of the request in request order, keeping
// only option ids the request itself offered, in the dialect's own shape.
func askOutcome(d DialectID, req AskQuestionRequest, dec AskDecision) (json.RawMessage, error) {
	switch d {
	case DialectGrok:
		return grokAskOutcome(req, dec), nil
	case DialectClaude, DialectAntigravity:
		// claude and agy ask only through elicitation/create (plan 052 § B4,
		// plan 053 § B4), each answered in its own key scheme.
		return elicitationOutcome(elicitationKeysFor(d), req, dec), nil
	}
	return nil, errUnsupportedDialect(d)
}

func grokAskOutcome(req AskQuestionRequest, dec AskDecision) json.RawMessage {
	switch {
	case dec.Cancelled:
		return grokFlatOutcome("cancelled")
	case dec.Skip:
		return grokFlatOutcome("skip_interview")
	}
	var b bytes.Buffer
	b.WriteString(`{"outcome":"accepted","answers":{`)
	seen := make(map[string]struct{})
	first := true
	for _, q := range req.Questions {
		key := q.Prompt
		if key == "" {
			key = q.ID
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if !first {
			b.WriteByte(',')
		}
		first = false
		picked := dec.Answers[q.ID]
		if len(picked) == 0 {
			picked = dec.Answers[key]
		}
		writeJSON(&b, key)
		b.WriteByte(':')
		writeJSON(&b, knownOptionIDs(q, picked))
	}
	b.WriteString(`}}`)
	return b.Bytes()
}

func knownOptionIDs(q AskQuestion, picked []string) []string {
	out := []string{}
	for _, id := range picked {
		for _, o := range q.Options {
			if o.ID != "" && o.ID == id {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

// AskAutoAnswers picks the first option of each question, the reply craze
// sends when nothing interactive is listening.
func AskAutoAnswers(req AskQuestionRequest) map[string][]string {
	answers := make(map[string][]string, len(req.Questions))
	for _, q := range req.Questions {
		if len(q.Options) > 0 && q.Options[0].ID != "" {
			answers[q.ID] = []string{q.Options[0].ID}
		} else {
			answers[q.ID] = nil
		}
	}
	return answers
}

// planOutcome answers a plan request: grok's exit_plan_mode is the only one.
func planOutcome(d DialectID, dec PlanDecision) (json.RawMessage, error) {
	if d != DialectGrok {
		return nil, errUnsupportedDialect(d)
	}
	switch {
	case dec.Cancelled:
		return grokFlatOutcome("cancelled"), nil
	case dec.Accept:
		return grokFlatOutcome("approved"), nil
	default:
		return grokFlatOutcome("abandoned"), nil
	}
}
