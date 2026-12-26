package event

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Stored IDs are derived with these functions. If one of these values changes, old and
// new events of the same session no longer meet: that needs a data migration.
func TestDerivedIDsAreStable(t *testing.T) {
	m := uuid.MustParse("11111111-2222-4333-8444-555555555555")
	s := SessionID("claude-code", m, "abc")
	for name, c := range map[string][2]string{
		"session":       {s.String(), "d20fa520-c806-56ca-9bd5-0dffddcb146f"},
		"main agent":    {AgentID(s, "").String(), "b09863f4-988a-554c-8329-13a7a12d2440"},
		"tool":          {ToolCallID(s, "t1").String(), "c8e86e68-f677-5aaa-8126-cc1b5c872fe0"},
		"provider task": {ProviderTaskID(s, "1").String(), "ca2de6a8-4332-5eee-841b-ec458124561f"},
		"session task":  {SessionTaskID(s).String(), "4fa0d6d6-499a-54e7-b614-f3477ed1d32d"},
		"event":         {ID(s, "tool:t1:end").String(), "e2be35bb-cb53-5662-95f9-dfc7b92dbbd4"},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %s, stored data has %s", name, c[0], c[1])
		}
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range []uuid.UUID{s, SessionID("claude-code", m, "abd"), SessionID("mock", m, "abc"), SessionID("claude-code", uuid.New(), "abc"),
		AgentID(s, "x"), ToolCallID(s, "x"), ProviderTaskID(s, "x"), ID(s, "x"), SessionID("a", m, "b\x1fc"), SessionID("a\x1fb", m, "c")} {
		if seen[id] {
			t.Errorf("%s is not unique", id)
		}
		seen[id] = true
	}
}

func TestValidate(t *testing.T) {
	now := time.Now()
	s := uuid.New()
	ok := Event{EventID: uuid.New(), SchemaVersion: SchemaVersion, Type: MessageUser, Timestamp: now, Provider: "p", MachineID: uuid.New(),
		SessionID: &s, Source: SourceHook, Basis: Reported, Severity: Info}
	if err := ok.Validate(now); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(*Event){
		"event_id":       func(e *Event) { e.EventID = uuid.Nil },
		"schema_version": func(e *Event) { e.SchemaVersion++ },
		"event_type":     func(e *Event) { e.Type = "x.y" },
		"timestamp is r": func(e *Event) { e.Timestamp = time.Time{} },
		"future":         func(e *Event) { e.Timestamp = now.Add(MaxFuture + time.Second) },
		"provider":       func(e *Event) { e.Provider = strings.Repeat("p", 65) },
		"source":         func(e *Event) { e.Source = "" },
		"external":       func(e *Event) { e.External.Task = strings.Repeat("x", 257) },
		"basis":          func(e *Event) { e.Basis = "guess" },
		"severity":       func(e *Event) { e.Severity = "fatal" },
		"session_id":     func(e *Event) { e.SessionID = nil },
		"JSON":           func(e *Event) { e.Payload = []byte("{") },
	} {
		e := ok
		change(&e)
		if err := e.Validate(now); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	for _, typ := range Types {
		if !validTypes[typ] {
			t.Errorf("%s is listed but not valid", typ)
		}
	}
}
