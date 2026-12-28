package claudecode

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"missioncontrol/internal/event"
)

// modelEvents are the events that say on which model a sub-agent runs, without repeats.
func modelEvents(t *testing.T, ev []event.Event) (models []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, e := range ev {
		var a event.Agent
		if e.Type != event.AgentUpdated || seen[e.EventID.String()] {
			continue
		}
		if err := e.DecodePayload(&a); err != nil {
			t.Fatal(err)
		}
		if a.Model != "" {
			seen[e.EventID.String()] = true
			if e.External.Agent != testSub || *e.AgentID != event.AgentID(sid, testSub) || a.Status != "" {
				t.Errorf("not a plain fact about the sub-agent: %+v %+v", e, a)
			}
			models = append(models, a.Model)
		}
	}
	return models
}

func subLine(n int, model string) string {
	return fmt.Sprintf(`{"type":"assistant","sessionId":"%s","agentId":"%s","isSidechain":true,"parentUuid":"x","uuid":"u%d","cwd":"/home/dev/demo","timestamp":"2026-01-10T10:01:%02d.000Z","message":{"id":"msg_x%d","model":%q,"role":"assistant","content":[{"type":"text","text":"step %d"}],"usage":{"input_tokens":1,"output_tokens":1}}}`+"\n",
		testSession, testSub, n, n, n, model, n)
}

// The stream reports the parent first and without a model. The model must still arrive,
// with the first message, and with the same ID from the log and from the stream.
func TestSubAgentModelComesWithItsFirstMessage(t *testing.T) {
	t.Parallel()
	stream, _ := fromStream(t)
	key := "agent:" + testSub + ":model:msg_s1:claude-test-1"
	for name, ev := range map[string][]event.Event{"logs": fromLogs(t), "stream": stream} {
		e, a := find[event.Agent](t, ev, key)
		if a.Model != "claude-test-1" || e.Type != event.AgentUpdated {
			t.Errorf("%s: %+v", name, a)
		}
		end := slices.IndexFunc(ev, func(e event.Event) bool { return e.EventID == event.ID(sid, "agent:"+testSub+":end") })
		at := slices.IndexFunc(ev, func(x event.Event) bool { return x.EventID == e.EventID })
		if name == "stream" && (end < 0 || at > end) {
			t.Errorf("%s: the model came at %d, after the end at %d", name, at, end)
		}
		if _, p := find[event.Agent](t, ev, "agent:"+testSub+":parent"); p.Model != "" {
			t.Errorf("%s: the link to the parent has a model, which another channel would drop: %+v", name, p)
		}
	}
	for name, ev := range map[string][]event.Event{"hooks": fromHooks(t), "logs": fromLogs(t), "stream": stream} {
		if _, a := find[event.Agent](t, ev, "agent:"+testSub+":model:resolved:claude-test-1"); a.Model != "claude-test-1" {
			t.Errorf("%s: the model in the result of the call: %+v", name, a)
		}
	}
}

func TestSubAgentModelWhileItRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTest(t)
	main, sub := logTree(t, a)
	// Only the assignment was written, and what was asked for is no model.
	whole, err := os.ReadFile(sub)
	if err != nil {
		t.Fatal(err)
	}
	head := string(whole[:strings.IndexByte(string(whole), '\n')+1])
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(main, "")
	write(strings.TrimSuffix(sub, ".jsonl")+".meta.json", `{"agentType":"general-purpose","spawnDepth":1,"model":"inherit"}`)
	write(sub, head)
	state := &memState{m: map[string]string{}}
	var got sink
	var r *logReader
	start := func(a *Adapter) {
		r = a.reader(testEnv, state, got.emit, time.Unix(0, 0))
		r.scan(time.Unix(0, 0))
	}
	poll := func(want ...string) {
		t.Helper()
		if err := r.poll(ctx); err != nil {
			t.Fatal(err)
		}
		if m := modelEvents(t, got.events); !slices.Equal(m, want) {
			t.Errorf("models %q, want %q", m, want)
		}
	}
	start(a)
	poll()
	text := head + subLine(1, "<synthetic>") + subLine(2, "claude-test-1") + subLine(3, "claude-test-1")
	write(sub, text)
	poll("claude-test-1")
	// A new process goes on in the middle and says nothing twice.
	b := newTest(t)
	b.configDir = a.configDir
	start(b)
	text += subLine(4, "claude-test-1") + subLine(5, "<synthetic>")
	write(sub, text)
	poll("claude-test-1")
	text += subLine(6, "claude-test-2") + subLine(7, "claude-test-1")
	write(sub, text)
	poll("claude-test-1", "claude-test-2", "claude-test-1")
	// The whole log again, without the stored offset, gives the same IDs.
	state.m = map[string]string{}
	c := newTest(t)
	c.configDir = a.configDir
	n := len(got.events)
	start(c)
	poll("claude-test-1", "claude-test-2", "claude-test-1")
	if len(got.events) == n {
		t.Error("the log was not read again")
	}
	for _, e := range got.events {
		var s event.Session
		if e.Type == event.SessionUpdated && e.DecodePayload(&s) == nil && s.Model != "" {
			t.Errorf("the model of a sub-agent became that of the session: %+v", s)
		}
	}
}

// What is older than the window is not reported. The first message inside it still tells the model.
func TestSubAgentModelAfterTheBackfillWindow(t *testing.T) {
	t.Parallel()
	a := newTest(t)
	_, sub := logTree(t, a)
	if err := os.WriteFile(sub, []byte(subLine(1, "claude-test-1")+subLine(30, "claude-test-1")), 0o600); err != nil {
		t.Fatal(err)
	}
	var got sink
	r := a.reader(testEnv, &memState{m: map[string]string{}}, got.emit, time.Date(2026, 1, 10, 10, 1, 20, 0, time.UTC))
	r.scan(time.Unix(0, 0))
	if err := r.poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, m := find[event.Agent](t, got.events, "agent:"+testSub+":model:msg_x30:claude-test-1"); m.Model != "claude-test-1" {
		t.Errorf("%+v", m)
	}
}
