package server

import (
	"encoding/json"
	"strings"
	"testing"

	"missioncontrol/internal/assistant"
	"missioncontrol/internal/store"
)

func TestAssistant(t *testing.T) {
	e := newEnv(t)
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello"}, 409) // no machine
	m := e.machine("desk", true)
	e.call(e.token("viewer", nil), "POST", "/assistant/conversations", map[string]any{"text": "Hello"}, 403)
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": " "}, 400)
	work := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Repair 100%", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)["id"].(string)
	run := m.next()
	m.begin(run)

	chat := e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "What runs?\n[Open page: /tasks]"}, 201)
	id := chat["id"].(string)
	if chat["title"] != "What runs?" {
		t.Errorf("title: %v", chat["title"])
	}
	s := m.next()
	if s["assistant"] != true || s["permission_mode"] != "ask" || s["cwd"] != "" || !strings.Contains(s["instructions"].(string), "assistant of Mission Control") {
		t.Fatalf("spec: %v", s)
	}
	m.begin(s)
	if len(items(e.get("/tasks"))) != 1 || len(items(e.get("/sessions"))) != 1 || len(items(e.get("/assistant/conversations"))) != 1 {
		t.Error("the conversation must stay out of the work, and the work out of the conversations")
	}

	call := func(want int, tool string, args map[string]any) any {
		t.Helper()
		if want == 200 {
			m.agree(s, tool, args)
		}
		return e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": s["execution_id"], "tool": tool, "arguments": args}, want)["result"]
	}
	has := func(v any, want string) {
		t.Helper()
		if b, _ := json.Marshal(v); !strings.Contains(string(b), want) {
			t.Errorf("no %q in %s", want, b)
		}
	}
	has(call(200, "get_overview", nil), work)
	has(call(200, "get_usage", nil), `"supported":false`)
	has(call(200, "get_setup", nil), "Software factory")
	has(call(200, "list_sessions", map[string]any{"active": true}), work)
	has(call(200, "get_task", map[string]any{"task_id": work}), "Repair 100%")
	call(200, "get_activity", map[string]any{"task_id": work})
	if l := call(200, "list_tasks", map[string]any{"search": "100%", "status": []string{"RUNNING"}}).([]any); len(l) != 1 {
		t.Errorf("tasks: %v", l)
	}
	for tool, args := range map[string]map[string]any{"get_task": {}, "run_task": {}, "send_message": {"text": "x"}, "stop_task": {}, "set_task_status": {"status": "COMPLETED"}, "update_task": {"title": "x"}} { // not its own conversation
		args["task_id"] = id
		call(409, tool, args)
	}
	call(400, "decide_approval", nil)
	has(call(200, "update_workspace", map[string]any{"workspace_id": store.Inbox, "name": "Main work"}), "Main work")
	has(call(200, "get_setup", nil), "Main work")
	has(call(200, "create_workspace", map[string]any{"name": "Side work"}), "Side work")
	call(409, "update_workspace", map[string]any{"workspace_id": store.Inbox, "name": "Side work"})

	call(400, "set_task_status", map[string]any{"task_id": work, "status": "NONSENSE"})
	has(call(200, "send_message", map[string]any{"task_id": work, "text": "also the docs"}), "when the present run ends")
	call(200, "update_task", map[string]any{"task_id": work, "priority": 2})
	has(call(200, "stop_task", map[string]any{"task_id": work}), "run")
	m.commands()
	call(400, "create_task", map[string]any{"title": "x", "description": "y", "workflow": "none"})
	call(409, "create_task", map[string]any{"title": "x", "description": "y", "folder": "/etc"})
	call(400, "set_project", map[string]any{"root": "/work/app"})
	made := call(200, "set_project", map[string]any{"workspace_id": store.Inbox, "name": "App", "root": "/work/app", "rules": "Be brief", "knowledge": []any{map[string]any{"path": "docs"}}}).(map[string]any)["id"]
	has(call(200, "set_project", map[string]any{"project_id": made, "description": "The app"}), "Be brief")
	has(call(200, "create_task", map[string]any{"title": "In it", "description": "Do it", "project_id": made, "run": false}), "In it")
	has(call(200, "create_task", map[string]any{"title": "New", "description": "Do it", "workflow": "software factory"}), "QUEUED") // in the only folder
	has(call(200, "create_task", map[string]any{"title": "Team", "description": "Do it", "team": "lead", "run": false}), "Team")
	var team string
	if err := e.pool.QueryRow(t.Context(), `SELECT exec_config ->> 'team' FROM tasks WHERE title = 'Team'`).Scan(&team); err != nil || team != "lead" {
		t.Errorf("the choice of the assistant was lost: %q %v", team, err)
	}
	var by int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE actor LIKE '%Assistant%'`).Scan(&by); err != nil || by == 0 {
		t.Errorf("the audit log does not name the assistant: %d %v", by, err)
	}

	// Only the machine of a running conversation may call.
	e.call(e.machine("other", true).token, "POST", "/assistant/call", map[string]any{"execution_id": s["execution_id"], "tool": "get_overview"}, 403)
	e.call(e.admin, "POST", "/assistant/call", map[string]any{"execution_id": s["execution_id"], "tool": "get_overview"}, 403)
	e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": run["execution_id"], "tool": "get_overview"}, 403)
	m.finish(s, "One task runs.")
	call(403, "get_overview", nil)
	if x := e.get("/tasks/" + id); x["status"] != "COMPLETED" {
		t.Errorf("an answered conversation waits: %v", x["status"])
	}
	e.call(e.admin, "POST", "/tasks/"+id+"/messages", map[string]any{"text": "And now?", "permission_mode": "wild"}, 202)
	for _, c := range m.commands() { // first of all, although a task waits as well
		if again, _ := c["spec"].(map[string]any); again["assistant"] == true {
			if again["resume"] != true || again["permission_mode"] != "ask" || again["external_session_id"] != s["external_session_id"] {
				t.Errorf("the next question: %v", again)
			}
			return
		}
	}
	t.Error("the next question did not go out")
}

func TestAssistantTools(t *testing.T) {
	for _, x := range assistant.Tools {
		if s := x.Schema(); x.About == "" || s["type"] != "object" {
			t.Errorf("%s: %v", x.Name, s)
		}
	}
	if pageLine("a\n[Open page: /x]") != "a" || pageLine("a") != "a" {
		t.Error("page line")
	}
}
