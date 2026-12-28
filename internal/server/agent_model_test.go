package server

import (
	"context"
	"testing"
	"time"

	"missioncontrol/internal/event"
	"missioncontrol/internal/ingest"
)

// The model of an agent is what was seen, or unknown. It is never that of the session or of the plan.
func TestAgentModel(t *testing.T) {
	e := newEnv(t)
	m := e.machine("laptop", false)
	start := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	main := ""
	begin := func(agent string) *event.Event {
		return m.event(ev{typ: event.AgentStarted, session: "s", agent: agent, parent: &main, at: at(1), payload: event.Agent{AgentType: "Explore"}})
	}
	says := func(agent, model string, s int) *event.Event {
		return m.event(ev{typ: event.AgentUpdated, session: "s", agent: agent, at: at(s), payload: event.Agent{Model: model}})
	}
	usage := func(agent, key, scope, model string, s int) *event.Event {
		return m.event(ev{typ: event.UsageUpdated, session: "s", agent: agent, at: at(s), payload: event.Usage{Key: key, Scope: scope, Model: model, OutputTokens: 1}})
	}
	m.send(
		m.event(ev{typ: event.SessionStarted, session: "s", at: at(0), payload: event.Session{Cwd: "/work/app", Model: "session-model"}}),
		m.event(ev{typ: event.AgentStarted, session: "s", at: at(0), payload: event.Agent{Status: event.StatusRunning, IsMain: true}}),
		// Still at work: only its first message was seen.
		begin("running"), says("running", "early", 2),
		// Over, with the newer model first: the order of arrival says nothing.
		begin("done"), says("done", "new", 6), says("done", "old", 3),
		m.event(ev{typ: event.AgentCompleted, session: "s", agent: "done", at: at(7), payload: event.Agent{Result: "ok"}}),
		// Stored by an older collector: no model of the agent, but its messages have one.
		begin("legacy"), usage("legacy", "l2", "message", "second", 5), usage("legacy", "l1", "message", "first", 4),
		begin("wish"), says("wish", "inherit", 2),
		begin("wish-seen"), says("wish-seen", "inherit", 2), usage("wish-seen", "w", "message", "real", 3),
		// The record of a run can carry what was asked for.
		begin("run-only"), usage("run-only", "r", "run", "asked-for", 3),
		begin("unknown"),
	)
	check := func(when string, want map[string]any) {
		t.Helper()
		sid := m.sid("s")
		listed := map[string]any{}
		for _, a := range e.get("/graph?session_id=" + sid.String())["agents"].([]any) {
			x := a.(map[string]any)
			listed[x["id"].(string)] = x["model"]
		}
		for agent, model := range want {
			id := event.AgentID(sid, agent).String()
			if one := e.get("/agents/" + id)["model"]; one != model || listed[id] != model {
				t.Errorf("%s: model of %q = %v, in the graph %v, want %v", when, agent, one, listed[id], model)
			}
		}
	}
	want := map[string]any{"": "session-model", "running": "early", "done": "new", "legacy": "second", "wish": nil, "wish-seen": "real", "run-only": nil, "unknown": nil}
	check("live", want)
	if _, err := ingest.Replay(context.Background(), e.pool, false); err != nil {
		t.Fatal(err)
	}
	check("after a replay", want)
	m.send(usage("", "m1", "message", "main-model", 8))
	check("main agent with messages", map[string]any{"": "main-model", "unknown": nil})
}
