package mock

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/contracts/contracttest"
)

var env = contracts.Env{MachineID: uuid.MustParse("99999999-0000-4000-8000-000000000001")}

func newTest(t *testing.T) *Adapter {
	a, err := New(json.RawMessage(`{"enabled":true,"speed":100000}`))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

const ext = "aaaaaaaa-1111-4222-8333-bbbbbbbbbbbb"

func TestContract(t *testing.T) { // not parallel: it changes the directory
	spec := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: ID, Prompt: "do it, then write", PermissionMode: "auto", ExternalSessionID: ext}
	t.Chdir(t.TempDir())
	var out bytes.Buffer
	if code := Agent([]string{"--session", ext, "--mode", "auto"}, strings.NewReader(`{"text":"just text"}`+"\n"), &out, &out); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	contracttest.Run(t, contracttest.Suite{New: func(t *testing.T) contracts.Adapter { return newTest(t) }, Env: env, Spec: spec,
		Hooks:  []contracts.HookInput{{ReceivedAt: at, Body: []byte(`{"hook_event_name":"PermissionRequest","session_id":"` + ext + `","tool_name":"Bash","tool_input":{"command":"ls"}}`)}},
		Output: bytes.Split(bytes.TrimSpace(out.Bytes()), []byte{'\n'})})
}

func TestScenario(t *testing.T) {
	t.Parallel()
	at := time.Now().Add(-time.Hour)
	ev := Scenario(env, 1, at, 1)
	s := contracttest.Suite{New: func(t *testing.T) contracts.Adapter { return newTest(t) }, Env: env}
	ids := s.Check(t, ev)
	seen := map[uuid.UUID]bool{}
	for i, id := range ids {
		if seen[id] {
			t.Errorf("event %d (%s) has an ID that was used", i, ev[i].Type)
		}
		seen[id] = true
	}
	parents, count := map[uuid.UUID]uuid.UUID{}, map[event.Type]int{}
	for i, e := range ev {
		if i > 0 && e.Timestamp.Before(ev[i-1].Timestamp) {
			t.Error("the time goes back")
		}
		count[e.Type]++
		if e.Type == event.AgentStarted && e.ParentAgentID != nil {
			parents[*e.AgentID] = *e.ParentAgentID
		}
	}
	deepest := 0
	for a := range parents {
		d := 0
		for p, ok := parents[a]; ok; p, ok = parents[p] {
			d++
		}
		deepest = max(deepest, d)
	}
	if deepest != 3 {
		t.Errorf("the deepest agent is at level %d, want 3", deepest)
	}
	for _, typ := range []event.Type{event.AgentFailed, event.ToolFailed, event.ApprovalRequested, event.ApprovalResolved, event.FileModified, event.UsageUpdated, event.TaskCompleted, event.SessionEnded} {
		if count[typ] == 0 {
			t.Errorf("no %s", typ)
		}
	}
	if len(Scenario(env, 1, at, 1)) != len(ev) || Scenario(env, 1, at, 1)[5].EventID != ev[5].EventID || Scenario(env, 2, at, 1)[5].EventID == ev[5].EventID {
		t.Error("the scenario is not a function of its seed")
	}
}

type mem map[string]string

func (m mem) Get(k string) (string, bool) { v, ok := m[k]; return v, ok }
func (m mem) Set(k, v string) error       { m[k] = v; return nil }
func (m mem) Delete(k string) error       { delete(m, k); return nil }

func TestWatch(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	n := 0
	err := newTest(t).Watch(ctx, env, mem{}, func(_ context.Context, ev ...event.Event) error {
		n += len(ev)
		if ev[0].Type == event.SessionEnded {
			cancel()
		}
		return nil
	})
	if err != nil || n < 40 {
		t.Errorf("%d events, %v", n, err)
	}
	if a, err := New(nil); a != nil || err != nil {
		t.Error("the mock provider must be off by default")
	}
}
