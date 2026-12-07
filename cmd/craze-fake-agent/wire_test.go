package main

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charliek/craze/internal/acp"
)

// The fake over an in-process pipe, read frame by frame: the order the fake
// writes in is the order a client's read loop sees.

// wireWait bounds every read; a correct run never comes near it.
const wireWait = 10 * time.Second

// barrierMethod is a method no script knows. The fake handles every request
// on its read loop, one at a time, so everything a request's handler writes is
// on the wire before the -32601 for the one after it: a barrier, not a timeout,
// is how "nothing was pushed" is observed.
const barrierMethod = "craze/fake-barrier"

type fakeWire struct {
	t      *testing.T
	enc    *acp.Encoder
	frames chan *acp.Message
	nextID int
}

// init clears the unified grok fake's knobs (cmd/craze-fake-agent/grok.go)
// from the environment the package inherits: one left in a developer's shell
// would change what every test of the default grok fixture sees. A test that
// wants one sets it itself.
func init() {
	for _, knob := range []string{"CRAZE_FAKE_GROK_REPLY_ONLY", "CRAZE_FAKE_GROK_FAST", "CRAZE_FAKE_GROK_PUSH", "CRAZE_FAKE_GROK_LOAD_OPTIONS"} {
		_ = os.Unsetenv(knob)
	}
}

// dialFake starts script on a pipe and returns the client end.
func dialFake(t *testing.T, script string) *fakeWire {
	t.Helper()
	agentIn, clientOut := io.Pipe()
	clientIn, agentOut := io.Pipe()
	conn := acp.NewConn(agentIn, agentOut)
	newServer(conn, script)
	conn.Start()
	w := &fakeWire{t: t, enc: acp.NewEncoder(clientOut), frames: make(chan *acp.Message, 64)}
	done := make(chan struct{})
	go func() {
		defer close(w.frames)
		dec := acp.NewDecoder(clientIn)
		for {
			msg, err := dec.ReadMessage()
			if err != nil {
				return
			}
			select {
			case w.frames <- msg:
			case <-done:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(done)
		_ = clientOut.Close()
		_ = conn.Close()
	})
	return w
}

func (w *fakeWire) send(method string, params any) json.RawMessage {
	w.t.Helper()
	w.nextID++
	id, _ := json.Marshal(w.nextID)
	raw, err := json.Marshal(params)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.enc.WriteMessage(&acp.Message{ID: id, Method: method, Params: raw}); err != nil {
		w.t.Fatalf("write %s: %v", method, err)
	}
	return id
}

func (w *fakeWire) recv() *acp.Message {
	w.t.Helper()
	select {
	case msg, ok := <-w.frames:
		if !ok {
			w.t.Fatal("the fake closed the wire")
		}
		return msg
	case <-time.After(wireWait):
		w.t.Fatalf("no frame within %v", wireWait)
	}
	return nil
}

// call sends one request and reads up to its answer, returning the answer and
// every frame the fake wrote before it.
func (w *fakeWire) call(method string, params any) (*acp.Message, []*acp.Message) {
	w.t.Helper()
	id := w.send(method, params)
	var before []*acp.Message
	for {
		msg := w.recv()
		if msg.IsResponse() && string(msg.ID) == string(id) {
			return msg, before
		}
		before = append(before, msg)
	}
}

// ok is call for a request that must succeed with nothing written before its
// answer.
func (w *fakeWire) ok(method string, params any) json.RawMessage {
	w.t.Helper()
	resp, before := w.call(method, params)
	if resp.Error != nil {
		w.t.Fatalf("%s %v refused: %+v", method, params, resp.Error)
	}
	if len(before) != 0 {
		w.t.Fatalf("%s %v wrote %d frames before its answer: %s", method, params, len(before), frameNames(before))
	}
	return resp.Result
}

// barrier is every frame the fake wrote after the last answer.
func (w *fakeWire) barrier() []*acp.Message {
	w.t.Helper()
	resp, before := w.call(barrierMethod, map[string]any{})
	if resp.Error == nil || resp.Error.Code != acp.CodeMethodNotFound {
		w.t.Fatalf("the barrier was answered %+v", resp)
	}
	return before
}

func fields(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("result %s: %v", raw, err)
	}
	return out
}

func replyCatalog(t *testing.T, raw json.RawMessage) []wireOption {
	t.Helper()
	cfg, ok := fields(t, raw)["configOptions"]
	if !ok {
		t.Fatalf("the reply %s carries no configOptions", raw)
	}
	var out []wireOption
	if err := json.Unmarshal(cfg, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// updateOf is a session/update's kind and the whole update.
func updateOf(t *testing.T, msg *acp.Message) (string, map[string]json.RawMessage) {
	t.Helper()
	if msg.Method != acp.MethodSessionUpdate {
		t.Fatalf("frame %s is not a session/update", frameNames([]*acp.Message{msg}))
	}
	var n struct {
		SessionID string                     `json:"sessionId"`
		Update    map[string]json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(msg.Params, &n); err != nil {
		t.Fatal(err)
	}
	var kind string
	_ = json.Unmarshal(n.Update["sessionUpdate"], &kind)
	return kind, n.Update
}

// pushedCatalog is a config_option_update's catalog.
func pushedCatalog(t *testing.T, msg *acp.Message) []wireOption {
	t.Helper()
	kind, upd := updateOf(t, msg)
	if kind != acp.UpdateConfigOption {
		t.Fatalf("the push is a %s, not a config_option_update", kind)
	}
	var out []wireOption
	if err := json.Unmarshal(upd["configOptions"], &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func frameNames(msgs []*acp.Message) string {
	var out []string
	for _, m := range msgs {
		switch {
		case m.Method == acp.MethodSessionUpdate:
			var n struct {
				Update struct {
					SessionUpdate string `json:"sessionUpdate"`
				} `json:"update"`
			}
			_ = json.Unmarshal(m.Params, &n)
			out = append(out, "update:"+n.Update.SessionUpdate)
		case m.Method != "":
			out = append(out, m.Method)
		default:
			out = append(out, "reply:"+string(m.ID))
		}
	}
	return "[" + strings.Join(out, " ") + "]"
}

// ids is a catalog as "id=value" pairs, in order: the whole of what a test
// compares, since the ids say which options there are and the values say which
// catalog it is.
func ids(catalog []wireOption) string {
	out := make([]string, 0, len(catalog))
	for _, o := range catalog {
		out = append(out, o.ID+"="+o.CurrentValue)
	}
	return strings.Join(out, " ")
}

// wireValue is one value of a select option as a reply or a push carries it.
type wireValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// wireOption is one config option as a reply or a push carries it.
type wireOption struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Description  string      `json:"description"`
	Category     string      `json:"category"`
	Type         string      `json:"type"`
	CurrentValue string      `json:"currentValue"`
	Options      []wireValue `json:"options"`
}
