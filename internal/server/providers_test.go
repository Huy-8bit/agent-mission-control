package server

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/store"
)

// twoProviders adds to a machine a provider that can do less than "fake". Its name sorts
// first, so nothing here can pass by the order of the alphabet.
func (m *machine) twoProviders() {
	m.e.t.Helper()
	cap := map[string]any{"level": "full"}
	caps := func(l ...string) map[string]any {
		out := map[string]any{}
		for _, c := range l {
			out[c] = cap
		}
		return out
	}
	denies := func(m map[string]any, l ...string) map[string]any {
		for _, c := range l {
			m[c] = map[string]any{"level": "unsupported"}
		}
		return m
	}
	of := func(id string, capabilities map[string]any, modes []string, models []any) map[string]any {
		var l []any
		for _, x := range modes {
			l = append(l, map[string]any{"id": x, "name": x, "description": x})
		}
		return map[string]any{"descriptor": map[string]any{"id": id, "name": id, "capabilities": capabilities, "execution_modes": l, "models": models},
			"status": map[string]any{"installed": true, "version": "1.0"}}
	}
	model := func(id, tier string) map[string]any { return map[string]any{"id": id, "name": id, "tier": tier} }
	m.e.call(m.token, "POST", "/collector/heartbeat", map[string]any{"version": "test",
		"health": map[string]any{"execution_enabled": true, "allowed_roots": []string{"/work"}, "max_executions": 2, "spool_bytes": 0, "spool_events": 0},
		"providers": []any{
			of("aaa", denies(caps("task_execution", "session_resume", "subagent_observation"), "worktrees", "agent_definitions", "run_callbacks"), []string{"read-only", "workspace-write"}, []any{model("small-strong", "strong"), model("small-fast", "fast")}),
			of("fake", caps("task_execution", "session_resume", "approval_handling", "tool_servers", "subagent_observation"), []string{"ask"}, []any{model("big", "strong"), model("tiny", "fast"), model("odd", "")}),
		}}, 200)
}

func TestSecondProvider(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()

	for _, x := range items(e.get("/execution-targets")) {
		if more := x["provider"] == "fake"; x["approvals"] != more || x["assistant"] != more {
			t.Errorf("target: %v", x)
		}
	}
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello", "provider": "aaa"}, 409)
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello"}, 201)
	if s := m.next(); s["provider"] != "fake" {
		t.Errorf("assistant: %v", s["provider"])
	}
	picked, err := e.s.pickTarget(t.Context(), "/work/app", nil, "")
	if err != nil || picked.Provider != "fake" {
		t.Errorf("default provider: %v %v", picked, err)
	}

	// The mode of the workspace is one of the other provider, and so is the model.
	e.call(e.admin, "PATCH", "/workspaces/"+store.Inbox.String(), map[string]any{"settings": map[string]any{"default_permission_mode": "ask"}}, 200)
	// What is sent to the machine. It takes two runs at once, so read it where it is stored.
	run := func(model string) (spec map[string]any) {
		t.Helper()
		id := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Do " + model, "run": true,
			"exec_config": map[string]any{"provider": "aaa", "machine_id": m.id, "cwd": "/work/app", "model": model, "team": "solo"}}, 201)["id"]
		if err := e.pool.QueryRow(t.Context(), `SELECT spec FROM executions WHERE task_id = $1`, id).Scan(&spec); err != nil {
			t.Fatal(err)
		}
		return spec
	}
	for model, want := range map[string]any{"big": "small-strong", "tiny": "small-fast", "odd": nil, "my-own-model": "my-own-model", "@fast": "small-fast"} {
		if s := run(model); s["model"] != want || s["permission_mode"] != "read-only" {
			t.Errorf("%s: model %v mode %v", model, s["model"], s["permission_mode"])
		}
	}
}

func TestContinueWithAnotherProvider(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.send(m.story("s1", time.Now().Add(-time.Hour))...)
	m.send(m.end("s1", time.Now()))
	sid := m.sid("s1").String()
	// The task was set up for another provider before the session was linked to it.
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Go on", "exec_config": map[string]any{
		"provider": "aaa", "machine_id": m.id, "cwd": "/work/app", "permission_mode": "read-only", "model": "small-fast", "team": "solo", "max_turns": 3}}, 201)["id"].(string)
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM task_sessions WHERE session_id = $1`, sid); err != nil {
		t.Fatal(err)
	}
	e.call(e.admin, "POST", "/tasks/"+task+"/sessions", map[string]any{"session_id": sid}, 204)
	e.call(e.admin, "POST", "/sessions/"+sid+"/resume", map[string]any{"prompt": "Go on"}, 202)
	if s := m.next(); s["provider"] != "fake" || s["permission_mode"] != "ask" || s["model"] != nil || s["max_turns"] != nil {
		t.Errorf("spec: %v", s)
	}
}

// "aaa" says that it takes no worktree and no agent definitions. "fake" names neither, as an
// old collector, so it keeps both.
func TestWorktreesAndAgentDefinitions(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	e.s.cfg.Telegram.Token = "set" // the pictures block is for a server with a bot
	for _, x := range items(e.get("/execution-targets")) {
		if more := x["provider"] == "fake"; x["worktrees"] != more || x["agent_definitions"] != more {
			t.Errorf("target: %v", x)
		}
	}
	e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": store.Inbox, "name": "App", "machine_id": m.id, "root": "/work/app",
		"subagent_model": "tiny", "role_agents": map[string]any{"analyst": "my-analyst", "implementer": "my-builder"}}, 200)
	config := func(provider string, more map[string]any) map[string]any {
		out := map[string]any{"provider": provider, "machine_id": m.id, "cwd": "/work/app"}
		maps.Copy(out, more)
		return out
	}
	spec := func(task any) (out map[string]any) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT spec FROM executions WHERE task_id = $1 OR task_id IN (SELECT id FROM tasks WHERE parent_task_id = $1) ORDER BY requested_at LIMIT 1`, task).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	run := func(provider string, more map[string]any, workflow any) map[string]any {
		t.Helper()
		in := map[string]any{"title": "Build it all", "run": true, "exec_config": config(provider, more)}
		if workflow != nil {
			in["workflow_id"] = workflow
		}
		return spec(e.call(e.admin, "POST", "/tasks", in, 201)["id"])
	}

	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Apart", "run": true, "exec_config": config("aaa", map[string]any{"use_worktree": true})}, 400)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Team", "run": true, "exec_config": config("aaa", map[string]any{"team": "lead"})}, 400)
	s := run("aaa", map[string]any{"subagent_model": "small-fast"}, nil)
	if s["agents"] != nil || s["subagent_model"] != nil || strings.Contains(s["instructions"].(string), "# Sub-agents") || strings.Contains(s["instructions"].(string), "You lead a team") || strings.Contains(s["instructions"].(string), "amc send-image") {
		t.Errorf("a provider without agent definitions: %v", s)
	}
	s = run("fake", map[string]any{"use_worktree": true, "team": "lead"}, nil)
	if s["agents"] == nil || s["subagent_model"] != "tiny" || s["worktree"] == nil || !strings.Contains(s["instructions"].(string), "amc send-image") {
		t.Errorf("an old collector keeps what it had: %v", s)
	}

	var workflow, instructions string
	if err := e.pool.QueryRow(t.Context(), `SELECT w.id::text, r.instructions FROM workflows w JOIN agent_roles r ON r.key = w.stages -> 0 ->> 'role' WHERE w.name = 'Software factory'`).Scan(&workflow, &instructions); err != nil {
		t.Fatal(err)
	}
	if s = run("aaa", nil, workflow); s["agent"] != nil || s["agents"] != nil || !strings.Contains(s["instructions"].(string), instructions) {
		t.Errorf("the role needs all its instructions: %v", s)
	}
	if s = run("fake", nil, workflow); s["agent"] != "my-analyst" || strings.Contains(s["instructions"].(string), instructions) {
		t.Errorf("the project's agent: %v", s)
	}
}
