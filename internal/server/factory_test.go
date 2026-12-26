package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/store"
)

const (
	factoryFlow = "00000000-0000-4000-8000-000000000201"
	bugFlow     = "00000000-0000-4000-8000-000000000202"
)

// next takes the one run that the machine gets now, or nil.
func (m *machine) next() map[string]any {
	m.e.t.Helper()
	cmds := m.e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)
	if len(cmds) == 0 {
		return nil
	}
	if len(cmds) > 1 {
		m.e.t.Fatalf("more than one command: %v", cmds)
	}
	c := cmds[0].(map[string]any)
	m.e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", map[string]any{"accepted": true}, 204)
	return c["spec"].(map[string]any)
}

// commands takes everything that waits for the machine.
func (m *machine) commands() (out []map[string]any) {
	m.e.t.Helper()
	for _, x := range m.e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any) {
		c := x.(map[string]any)
		m.e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", map[string]any{"accepted": true}, 204)
		out = append(out, c)
	}
	return out
}

func (m *machine) begin(spec map[string]any) {
	x, ext := uuid.MustParse(spec["execution_id"].(string)), spec["external_session_id"].(string)
	m.send(m.event(ev{typ: event.ExecutionUpdated, session: ext, exec: &x, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusRunning}}),
		m.event(ev{typ: event.SessionStarted, session: ext, exec: &x, at: time.Now(), payload: event.Session{Cwd: "/work/app", Status: event.SessionActive}}))
}

func (m *machine) finish(spec map[string]any, result string) {
	x, ext := uuid.MustParse(spec["execution_id"].(string)), spec["external_session_id"].(string)
	m.send(m.end(ext, time.Now()), m.event(ev{typ: event.ExecutionUpdated, session: ext, exec: &x, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusCompleted, Result: result}}))
}

func TestFactorySettings(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	f := e.get("/factory")
	if len(f["roles"].([]any)) != 10 || len(f["workflows"].([]any)) != 3 {
		t.Fatalf("defaults: %v", f)
	}
	role := map[string]any{"key": "dba", "name": "DBA", "description": "Knows databases", "instructions": "Be careful", "model": "@strong", "effort": "high", "read_only": true, "subagent": true}
	id, other := uuid.NewString(), uuid.NewString()
	e.call(e.admin, "PUT", "/factory/roles/"+id, role, 200)
	e.call(e.admin, "PUT", "/factory/roles/"+other, role, 400) // the key is taken
	role["model"] = "--evil"
	e.call(e.admin, "PUT", "/factory/roles/"+id, role, 400)
	e.call(e.token("viewer", nil), "PUT", "/factory/roles/"+id, role, 403)
	builtin := f["roles"].([]any)[0].(map[string]any)["id"].(string)
	e.call(e.admin, "DELETE", "/factory/roles/"+builtin, nil, 409)

	stages := []any{map[string]any{"key": "one", "name": "One", "role": "dba", "instructions": ""}}
	e.call(e.admin, "PUT", "/factory/workflows/"+id, map[string]any{"name": "Mine", "description": "", "stages": []any{map[string]any{"key": "one", "name": "One", "role": "nobody", "instructions": ""}}}, 400)
	e.call(e.admin, "PUT", "/factory/workflows/"+id, map[string]any{"name": "Mine", "description": "", "stages": append(stages, stages[0])}, 400)
	e.call(e.admin, "PUT", "/factory/workflows/"+id, map[string]any{"name": "Mine", "description": "", "stages": stages}, 200)
	e.call(e.admin, "DELETE", "/factory/roles/"+id, nil, 409) // used by a workflow
	e.call(e.admin, "DELETE", "/factory/workflows/"+id, nil, 204)
	e.call(e.admin, "DELETE", "/factory/roles/"+id, nil, 204)
	e.call(e.admin, "DELETE", "/factory/workflows/"+factoryFlow, nil, 409)

	project := map[string]any{"workspace_id": store.Inbox, "machine_id": m.id, "root": "/work/app/", "name": "", "knowledge": []any{map[string]any{"path": "../secret", "about": ""}}}
	e.call(e.admin, "PUT", "/projects/"+id, project, 400)
	project["knowledge"] = []any{map[string]any{"path": "docs/", "about": "Start\nhere"}}
	e.call(e.token("viewer", nil), "PUT", "/projects/"+id, project, 403)
	got := e.call(e.admin, "PUT", "/projects/"+id, project, 200)
	if got["root"] != "/work/app" || got["name"] != "app" || got["knowledge"].([]any)[0].(map[string]any)["about"] != "Start here" {
		t.Errorf("project: %v", got)
	}
	e.call(e.admin, "PUT", "/projects/"+other, project, 400) // the name is taken in this workspace
	project["name"] = "second"
	e.call(e.admin, "PUT", "/projects/"+other, project, 200) // but the folder may have several projects
	e.call(e.admin, "DELETE", "/projects/"+other, nil, 204)

	answer := make(chan map[string]any, 1)
	go func() {
		answer <- e.call(e.admin, "POST", "/machines/"+m.id.String()+"/scan-directory", map[string]any{"directory": "/work/app"}, 200)
	}()
	c := e.call(m.token, "GET", "/collector/commands?wait=5", nil, 200)["commands"].([]any)[0].(map[string]any)
	if c["type"] != "scan_directory" || c["directory"] != "/work/app" {
		t.Fatalf("command: %v", c)
	}
	scan := map[string]any{"sources": []any{map[string]any{"path": "docs", "kind": "directory", "documents": 3, "suggested": true}}, "agents": []any{map[string]any{"name": "app-reviewer"}}, "instructions": []string{"CLAUDE.md"}, "truncated": false}
	e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", map[string]any{"accepted": true, "directory": "/work/app", "scan": scan}, 204)
	<-answer
	if x := items(e.get("/projects"))[0]; x["scanned_at"] == nil || x["scan"] == nil {
		t.Errorf("the scan was not kept: %v", x)
	}
	e.call(e.admin, "DELETE", "/projects/"+id, nil, 204)
}

func TestRunGetsTheSettingsOfItsProject(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": store.Inbox, "machine_id": m.id, "root": "/work", "name": "All", "model": "wide"}, 200)
	e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": store.Inbox, "machine_id": m.id, "root": "/work/app", "name": "App", "rules": "Never deploy.", "model": "big", "subagent_model": "small",
		"knowledge": []any{map[string]any{"path": "docs", "about": "How it works"}, map[string]any{"path": "/work/shared", "about": ""}}, "role_agents": map[string]any{"reviewer": "app-reviewer"}}, 200)
	run := func(cfg map[string]any) map[string]any {
		cfg["provider"], cfg["machine_id"] = "fake", m.id
		e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Work", "run": true, "exec_config": cfg}, 201)
		s := m.next()
		m.begin(s)
		m.finish(s, "ok")
		return s
	}
	s := run(map[string]any{"cwd": "/work/app/sub"})
	text := s["instructions"].(string)
	for _, want := range []string{"/work/app/docs: How it works", "/work/shared", "Never deploy.", "- app-reviewer:", "- implementer:", "[model: small]"} {
		if !strings.Contains(text, want) {
			t.Errorf("the instructions lack %q:\n%s", want, text)
		}
	}
	if s["model"] != "big" || s["subagent_model"] != "small" || len(s["agents"].([]any)) != 9 {
		t.Errorf("settings: %v %v %d", s["model"], s["subagent_model"], len(s["agents"].([]any)))
	}
	if d := s["add_dirs"].([]any); len(d) != 2 { // the task runs below the project folder
		t.Errorf("directories: %v", d)
	}
	if s := run(map[string]any{"cwd": "/work/app", "model": "own"}); s["model"] != "own" || len(s["add_dirs"].([]any)) != 1 {
		t.Errorf("the choice of the task must win: %v", s)
	}
	if s := run(map[string]any{"cwd": "/work/apple"}); s["model"] != "wide" || strings.Contains(s["instructions"].(string), "Never deploy") {
		t.Errorf("another folder got these settings: %v", s["model"])
	}
}

func TestAFailedModelIsNotKept(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	e.tiers()
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Work", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "model": ""}}, 201)["id"].(string)
	first := m.next()
	m.begin(first)
	m.finish(first, "ok")
	say := func(body map[string]any) map[string]any {
		t.Helper()
		e.call(e.admin, "POST", "/tasks/"+task+"/messages", body, 202)
		s := m.next()
		if s == nil || s["resume"] != true {
			t.Fatalf("no continuation: %v", s)
		}
		return s
	}
	bad := say(map[string]any{"text": "go on", "model": "mistyped"})
	m.begin(bad)
	x := uuid.MustParse(bad["execution_id"].(string))
	m.send(m.event(ev{typ: event.ExecutionUpdated, session: bad["external_session_id"].(string), exec: &x, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusFailed}}),
		m.end(bad["external_session_id"].(string), time.Now()))
	if again := say(map[string]any{"text": "once more"}); bad["model"] != "mistyped" || again["model"] != "big" {
		t.Errorf("failed with %v, then %v", bad["model"], again["model"])
	}
}

func TestTeamFor(t *testing.T) {
	for _, c := range []struct {
		title, description string
		criteria           int
		want               string
	}{
		{"Redesign the whole UI", "", 0, teamLead},
		{"Why does the login fail?", "", 0, teamSolo},
		{"Title", "Why does the login fail?", 2, teamSolo},
		{"Title", "  Vì sao đăng nhập lỗi？\n", 0, teamSolo},
		{"Title", "Why does the login fail?", 3, teamLead},
		{"Title", "Why does it fail?\nRepair it, ok?", 0, teamLead},
		{"Why?", "Repair the login", 0, teamLead},
		{"Title", strings.Repeat("ệ", shortQuestion-2) + "?", 0, teamSolo},
		{"Title", strings.Repeat("ệ", shortQuestion-1) + "?", 0, teamLead},
	} {
		if got := teamFor(c.title, c.description, c.criteria); got != c.want {
			t.Errorf("%q %.40q with %d criteria: %s, want %s", c.title, c.description, c.criteria, got, c.want)
		}
	}
}

// tiers gives the provider of a machine one model of each tier.
func (e *env) tiers() {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE machine_providers SET descriptor = jsonb_set(descriptor, '{models}', '[{"id":"big","name":"Big","tier":"strong"},{"id":"mid","name":"Mid","tier":"balanced"},{"id":"small","name":"Small","tier":"fast"}]')`); err != nil {
		e.t.Fatal(err)
	}
}

// agentModels maps the workers of a run to their models.
func agentModels(spec map[string]any) map[string]any {
	out := map[string]any{}
	for _, a := range spec["agents"].([]any) {
		x := a.(map[string]any)
		out[x["key"].(string)] = x["model"]
	}
	return out
}

func TestModelsOfATeam(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	e.tiers()
	run := func(cwd string, cfg map[string]any) (spec, config map[string]any) {
		t.Helper()
		cfg["provider"], cfg["machine_id"], cfg["cwd"] = "fake", m.id, cwd
		task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Work", "run": true, "exec_config": cfg}, 201)
		spec = m.next()
		m.begin(spec)
		m.finish(spec, "ok")
		return spec, task["executions"].([]any)[0].(map[string]any)["config"].(map[string]any)
	}
	crew := func(config map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		l, _ := config["workers"].([]any)
		for _, w := range l {
			x := w.(map[string]any)
			out[x["key"].(string)] = x
		}
		return out
	}

	// The main agent is strong, each worker has the model of its role, and input cannot name the crew.
	spec, config := run("/work/a", map[string]any{"workers": []any{map[string]any{"key": "x", "name": "X", "model": "evil", "effort": "", "read_only": false}}})
	w := crew(config)
	if spec["model"] != "big" || config["model"] != "big" || len(w) != 10 || w["quick-editor"]["model"] != "small" || w["designer"]["model"] != "mid" ||
		w["senior-implementer"]["model"] != "big" || w["reviewer"]["read_only"] != true || w["reviewer"]["name"] != "Reviewer" {
		t.Errorf("team: %v %v", spec["model"], w)
	}
	if a := agentModels(spec); a["explorer"] != "small" || a["implementer"] != "mid" || a["reviewer"] != "big" {
		t.Errorf("agents: %v", a)
	}
	if text := spec["instructions"].(string); !strings.Contains(text, "[model: small, fast]") {
		t.Errorf("the roles lack their models:\n%s", text)
	}
	if spec, config := run("/work/a", map[string]any{"team": "solo", "workers": []any{map[string]any{"key": "x", "name": "X", "model": "", "effort": "", "read_only": false}}}); spec["model"] != nil || config["workers"] != nil {
		t.Errorf("solo: %v %v", spec["model"], config["workers"])
	}

	// The task may choose the model of a role; one model for all goes before it.
	spec, config = run("/work/a", map[string]any{"model": "own", "role_models": map[string]any{"implementer": "@fast", "tester": "special", "reviewer": ""}})
	if a := agentModels(spec); spec["model"] != "own" || a["implementer"] != "small" || a["tester"] != "special" || a["reviewer"] != "big" || crew(config)["tester"]["model"] != "special" {
		t.Errorf("role models: %v %v", spec["model"], a)
	}
	_, config = run("/work/a", map[string]any{"subagent_model": "@fast", "role_models": map[string]any{"implementer": "special"}})
	if w := crew(config); w["implementer"]["model"] != "small" || w["architect"]["model"] != "small" {
		t.Errorf("one model for all: %v", w)
	}

	// A project's model goes before the tier, and its own agent has no known model.
	e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": store.Inbox, "machine_id": m.id, "root": "/work/app", "name": "App", "model": "wide", "role_agents": map[string]any{"reviewer": "app-reviewer"}}, 200)
	spec, config = run("/work/app", map[string]any{})
	if r := crew(config)["reviewer"]; spec["model"] != "wide" || r["name"] != "app-reviewer" || r["model"] != "" || r["read_only"] != false {
		t.Errorf("project: %v %v", spec["model"], r)
	}

	// What the task chooses for a role goes before the project's model for sub-agents, which
	// the other roles still get. The choice for the project's own agent does nothing.
	e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": store.Inbox, "machine_id": m.id, "root": "/work/sub", "name": "Sub", "subagent_model": "@balanced",
		"role_agents": map[string]any{"reviewer": "app-reviewer"}}, 200)
	workerModel := func(config map[string]any, key string) any { return crew(config)[key]["model"] }
	spec, config = run("/work/sub", map[string]any{"role_models": map[string]any{"implementer": "@fast", "reviewer": "special"}})
	if a := agentModels(spec); spec["subagent_model"] != nil || config["subagent_model"] != nil || a["implementer"] != "small" || a["architect"] != "mid" || a["explorer"] != "mid" || a["reviewer"] != nil ||
		workerModel(config, "implementer") != "small" || workerModel(config, "architect") != "mid" || workerModel(config, "reviewer") != "" {
		t.Errorf("role over project: %v %v %v %v", spec["subagent_model"], config["subagent_model"], a, crew(config))
	}
	if text := spec["instructions"].(string); !strings.Contains(text, "[model: small, fast]") || !strings.Contains(text, "[the project's own agent]") {
		t.Errorf("the role list does not say what applies:\n%s", text)
	}
	// Without a choice that reaches a worker, the project's model stays over all.
	for _, chosen := range []map[string]any{nil, {"reviewer": "special", "nobody": "special"}} {
		spec, config = run("/work/sub", map[string]any{"role_models": chosen})
		if spec["subagent_model"] != "mid" || config["subagent_model"] != "mid" || workerModel(config, "implementer") != "mid" || workerModel(config, "reviewer") != "mid" {
			t.Errorf("project for all, %v: %v %v", chosen, spec["subagent_model"], crew(config))
		}
	}
	// The task's one model for all goes before both.
	spec, config = run("/work/sub", map[string]any{"subagent_model": "own", "role_models": map[string]any{"implementer": "@fast"}})
	if spec["subagent_model"] != "own" || workerModel(config, "implementer") != "own" || workerModel(config, "reviewer") != "own" {
		t.Errorf("task for all: %v %v", spec["subagent_model"], crew(config))
	}

	// A stage follows the same rule, and a continuation gets what the first attempt got.
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Flow", "run": true, "workflow_id": bugFlow,
		"exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/sub", "role_models": map[string]any{"implementer": "@fast"}}}, 201)
	stageRun := m.next()
	if a := agentModels(stageRun); stageRun["subagent_model"] != nil || a["implementer"] != "small" || a["architect"] != "mid" {
		t.Errorf("stage: %v %v", stageRun["subagent_model"], a)
	}
	m.begin(stageRun)
	m.finish(stageRun, "ok")
	var session string
	if err := e.pool.QueryRow(t.Context(), `SELECT session_id FROM executions WHERE external_session_id = $1`, stageRun["external_session_id"]).Scan(&session); err != nil {
		t.Fatal(err)
	}
	e.call(e.admin, "POST", "/sessions/"+session+"/resume", map[string]any{"prompt": "go on"}, 202)
	again := m.next()
	if a := agentModels(again); again["resume"] != true || again["model"] != stageRun["model"] || again["subagent_model"] != nil || a["implementer"] != "small" || a["architect"] != "mid" {
		t.Errorf("continuation: %v %v %v", again["model"], again["subagent_model"], a)
	}

	many := map[string]any{}
	for i := range maxRoleModels + 1 {
		many["r"+itoa(i)] = "x"
	}
	for _, bad := range []map[string]any{{"Bad Key": "x"}, {"implementer": "--evil"}, many} {
		e.call(e.admin, "POST", "/tasks", map[string]any{"title": "x", "exec_config": map[string]any{"role_models": bad}}, 400)
	}
}

func TestAResumedRunKeepsItsModel(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	e.tiers()
	for i, c := range []struct {
		team, project string
		first         any
	}{{"lead", "", "big"}, {"solo", "", nil}, {"solo", "wide", "wide"}} {
		cwd := "/work/" + itoa(i)
		project := func(model string) {
			e.call(e.admin, "PUT", "/projects/"+uuid.NewSHA1(uuid.Nil, []byte(cwd)).String(), map[string]any{"workspace_id": store.Inbox, "machine_id": m.id, "root": cwd, "name": "P" + itoa(i), "model": model}, 200)
		}
		project(c.project)
		e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Work", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": cwd, "team": c.team}}, 201)
		s := m.next()
		m.begin(s)
		m.finish(s, "ok")
		project("changed")
		var session string
		if err := e.pool.QueryRow(t.Context(), `SELECT session_id FROM executions WHERE external_session_id = $1`, s["external_session_id"]).Scan(&session); err != nil {
			t.Fatal(err)
		}
		e.call(e.admin, "POST", "/sessions/"+session+"/resume", map[string]any{"prompt": "go on"}, 202)
		again := m.next()
		if s["model"] != c.first || again == nil || again["resume"] != true || again["model"] != c.first {
			t.Errorf("%s with project model %q: first %v, again %v", c.team, c.project, s["model"], again["model"])
		}
		m.begin(again)
		m.finish(again, "ok")
	}
}

func TestWhoDoesTheWork(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	run := func(description, team string) (spec, config map[string]any) {
		task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Work", "description": description, "run": true,
			"exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "team": team, "team_auto": true}}, 201)
		spec = m.next()
		m.begin(spec)
		m.finish(spec, "ok")
		return spec, task["executions"].([]any)[0].(map[string]any)["config"].(map[string]any)
	}
	large := "Redesign the whole interface"
	for _, c := range []struct {
		description, team, want string
		auto                    any
	}{{large, "", teamLead, true}, {"Is it down?", "auto", teamSolo, true}, {large, "solo", teamSolo, nil}, {"Is it down?", "lead", teamLead, nil}} {
		spec, config := run(c.description, c.team)
		if config["team"] != c.want || config["team_auto"] != c.auto || strings.Contains(spec["instructions"].(string), "# You lead a team") != (c.want == teamLead) {
			t.Errorf("%q %q: %v", c.description, c.team, config)
		}
	}
	// A continuation with nothing recorded stays with one agent; recorded or chosen, it is kept.
	for _, c := range []struct{ team, want string }{{"auto", teamSolo}, {"lead", teamLead}} {
		id := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Old", "description": large, "run": true,
			"exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "team": c.team}}, 201)["id"].(string)
		s := m.next()
		m.begin(s)
		m.finish(s, "ok")
		if _, err := e.pool.Exec(t.Context(), `UPDATE executions SET config = config - 'team' WHERE task_id = $1`, id); err != nil {
			t.Fatal(err)
		}
		e.call(e.admin, "POST", "/tasks/"+id+"/messages", map[string]any{"text": "go on"}, 202)
		again := m.next()
		if strings.Contains(again["instructions"].(string), "# You lead a team") != (c.want == teamLead) {
			t.Errorf("%s: %v", c.team, again["instructions"])
		}
		m.begin(again)
		m.finish(again, "ok")
	}
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "x", "exec_config": map[string]any{"team": "many"}}, 400)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Only noted", "exec_config": map[string]any{"team": "lead"}}, 201)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Flow", "description": large, "run": true, "workflow_id": bugFlow,
		"exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "team": "lead"}}, 201)
	if s := m.next(); strings.Contains(s["instructions"].(string), "# You lead a team") {
		t.Errorf("a stage leads a team: %v", s["instructions"])
	}
	var teams int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM executions e JOIN tasks t ON t.id = e.task_id WHERE t.stage IS NOT NULL AND e.config ->> 'team' IS NOT NULL`).Scan(&teams); err != nil || teams != 0 {
		t.Errorf("stages with a team: %d %v", teams, err)
	}
}

func TestWorkspacesKeepTheirKnowledge(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	// Work that was there before anybody set up a project waits in Inbox.
	before := event.SessionID("fake", m.id, "old")
	repo := &event.Repository{Root: "/work/app", Name: "app", Kind: "directory"}
	m.send(m.event(ev{typ: event.SessionStarted, session: "old", at: time.Now(), payload: event.Session{Cwd: "/work/app", Repository: repo, Status: event.SessionActive}}))
	cfg := func(cwd string) map[string]any {
		return map[string]any{"provider": "fake", "machine_id": m.id, "cwd": cwd}
	}
	planned := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Planned", "exec_config": cfg("/work/app")}, 201)["id"].(string)

	bank := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Bank"}, 201)["id"].(string)
	shop := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Shop"}, 201)["id"].(string)
	put := func(ws, name, root, doc string) string {
		id := uuid.NewString()
		e.call(e.admin, "PUT", "/projects/"+id, map[string]any{"workspace_id": ws, "name": name, "description": "About " + name, "machine_id": m.id, "root": root, "knowledge": []any{map[string]any{"path": doc, "about": ""}}}, 200)
		return id
	}
	cob := put(bank, "cob", "/work/app", "docs/cob")
	if x := e.get("/tasks/" + planned); x["workspace_id"] != bank || x["project_id"] != cob {
		t.Errorf("the waiting task did not move: %v %v", x["workspace_id"], x["project_id"])
	}
	var ws uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT workspace_id FROM sessions WHERE id = $1`, before).Scan(&ws); err != nil || ws.String() != bank {
		t.Errorf("the old session did not move: %v %v", ws, err)
	}
	ops := put(bank, "ops", "/work/app", "docs/ops")
	put(shop, "web", "/work/web", "docs/web")

	run := func(code int, task map[string]any) (map[string]any, string) {
		t.Helper()
		task["title"], task["run"] = "Work", true
		x := e.call(e.admin, "POST", "/tasks", task, code)
		if code != 201 {
			return x, ""
		}
		s := m.next()
		m.begin(s)
		m.finish(s, "ok")
		return x, s["instructions"].(string)
	}
	has := func(text string, want, not []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("the instructions lack %q:\n%s", w, text)
			}
		}
		for _, w := range not {
			if strings.Contains(text, w) {
				t.Errorf("the instructions have %q:\n%s", w, text)
			}
		}
	}
	x, text := run(201, map[string]any{"project_id": ops, "exec_config": cfg("/work/app")})
	if x["workspace_id"] != bank {
		t.Errorf("the project gives the workspace: %v", x["workspace_id"])
	}
	has(text, []string{"Workspace: Bank. Project: ops.", "About ops", "/work/app/docs/ops", "# Knowledge shared in this workspace", "/work/app/docs/cob"}, []string{"docs/web"})
	if i := strings.Index(text, "docs/ops"); i > strings.Index(text, "# Knowledge shared") {
		t.Error("the knowledge of the project itself comes first")
	}
	// Two projects have this folder, so neither is meant, but the workspace is clear.
	x, text = run(201, map[string]any{"exec_config": cfg("/work/app")})
	if x["workspace_id"] != bank || x["project_id"] != nil {
		t.Errorf("place: %v %v", x["workspace_id"], x["project_id"])
	}
	has(text, []string{"docs/ops", "docs/cob"}, []string{"docs/web", "# Project knowledge"})
	x, text = run(201, map[string]any{"exec_config": cfg("/work/web")})
	if x["workspace_id"] != shop || x["project_id"] == nil {
		t.Errorf("place: %v %v", x["workspace_id"], x["project_id"])
	}
	has(text, []string{"Workspace: Shop. Project: web.", "docs/web"}, []string{"docs/ops", "docs/cob", "# Knowledge shared"})
	// The folder of another workspace is refused, also for a project of this one.
	run(400, map[string]any{"workspace_id": bank, "exec_config": cfg("/work/web")})
	run(400, map[string]any{"project_id": ops, "exec_config": cfg("/work/web")})

	// A new session in the folder goes to its workspace by itself.
	m.send(m.event(ev{typ: event.SessionStarted, session: "new", at: time.Now(), payload: event.Session{Cwd: "/work/web/sub", Repository: &event.Repository{Root: "/work/web/sub", Name: "sub", Kind: "directory"}, Status: event.SessionActive}}))
	if err := e.pool.QueryRow(t.Context(), `SELECT workspace_id FROM sessions WHERE id = $1`, event.SessionID("fake", m.id, "new")).Scan(&ws); err != nil || ws.String() != shop {
		t.Errorf("a new session: %v %v", ws, err)
	}

	// A project that moves takes its tasks along.
	move := e.get("/projects?workspace_id=" + shop)["items"].([]any)[0].(map[string]any)
	id := move["id"].(string)
	e.call(e.admin, "PUT", "/projects/"+id, map[string]any{"workspace_id": bank, "name": "web", "machine_id": m.id, "root": "/work/web"}, 200)
	if y := e.get("/tasks/" + x["id"].(string)); y["workspace_id"] != bank || y["project_id"] != id {
		t.Errorf("the task stayed behind: %v %v", y["workspace_id"], y["project_id"])
	}
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM sessions WHERE workspace_id = $1`, shop).Scan(new(int)); err != nil {
		t.Error(err)
	}
}

func TestWorkspaceGivesItsProjectsWhatTheyShare(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Bad", "knowledge": []any{map[string]any{"path": "docs", "about": ""}}}, 400)
	ws := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Bank", "rules": "Read first.", "knowledge": []any{map[string]any{"path": "/work/docs", "about": "Common"}}}, 201)["id"].(string)
	ids := map[string]string{}
	for _, name := range []string{"cob", "ops"} {
		ids[name] = uuid.NewString()
		e.call(e.admin, "PUT", "/projects/"+ids[name], map[string]any{"workspace_id": ws, "name": name, "machine_id": m.id, "root": "/work", "rules": "Only " + name + ".", "knowledge": []any{map[string]any{"path": "docs", "about": ""}, map[string]any{"path": "docs/" + name, "about": ""}}}, 200)
	}
	if x := e.call(e.admin, "PATCH", "/workspaces/"+ws, map[string]any{"description": "Money"}, 200); x["rules"] != "Read first." || len(x["knowledge"].([]any)) != 1 {
		t.Errorf("a change of the description lost something: %v", x)
	}
	cfg := map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work"}
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Work", "run": true, "project_id": ids["ops"], "exec_config": cfg}, 201)["id"].(string)
	s := m.next()
	m.begin(s)
	text, at := s["instructions"].(string), 0
	for _, want := range []string{"# Knowledge of this workspace", "- /work/docs: Common", "# Project knowledge", "- /work/docs/ops", "# Knowledge shared", "- /work/docs/cob", "# Rules of this workspace", "Read first.", "Only ops."} {
		i := strings.Index(text[at:], want)
		if i < 0 {
			t.Fatalf("the instructions lack %q in its place:\n%s", want, text)
		}
		at += i
	}
	if strings.Count(text, "- /work/docs:")+strings.Count(text, "- /work/docs\n") != 1 || strings.Contains(text, "Only cob.") {
		t.Errorf("a source is there twice, or the rules of another project:\n%s", text)
	}

	// Both projects use one folder, so only the task says which one a session is about.
	count := func(path string) int { return len(items(e.get(path))) }
	for _, path := range []string{"/sessions", "/tasks", "/approvals", "/inbox", "/activity", "/changes", "/events"} {
		if n := count(path + "?project_id=" + ids["cob"]); n != 0 {
			t.Errorf("%s shows %d of another project", path, n)
		}
	}
	if count("/sessions?project_id="+ids["ops"]) != 1 || count("/tasks?project_id="+ids["ops"]) != 1 || count("/activity?project_id="+ids["ops"]) == 0 {
		t.Error("the work of the project is missing")
	}
	if g := e.get("/graph?project_id=" + ids["ops"]); len(g["agents"].([]any)) != 1 {
		t.Errorf("graph: %v", g["agents"])
	}
	if n := e.get("/task-views?project_id=" + ids["cob"])["focus"]; n != 0.0 {
		t.Errorf("task views: %v", n)
	}
	m.finish(s, "ok")

	bulk := func(project any) float64 {
		return e.call(e.admin, "POST", "/tasks/bulk", map[string]any{"ids": []string{task}, "action": "project", "project_id": project}, 200)["changed"].(float64)
	}
	other := uuid.NewString()
	e.call(e.admin, "PUT", "/projects/"+other, map[string]any{"workspace_id": store.Inbox, "name": "far"}, 200)
	if bulk(other) != 0 || bulk(ids["cob"]) != 1 || count("/sessions?project_id="+ids["cob"]) != 1 || bulk(nil) != 1 || count("/tasks?project_id="+ids["cob"]) != 0 {
		t.Error("tasks did not change their project")
	}
}

func TestWorkflow(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	cfg := map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "use_worktree": true,
		"role_models": map[string]any{"analyst": "cheap", "implementer": "other"}}
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Bad", "run": true, "workflow_id": bugFlow, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/etc"}}, 400)
	if n := len(items(e.get("/tasks?parent_id="+uuid.NewString()))) + len(items(e.get("/tasks"))); n != 0 {
		t.Fatalf("a refused task left %d behind", n)
	}
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Login fails", "description": "Repair the login", "run": true, "workflow_id": bugFlow, "exec_config": cfg, "stage_models": map[string]any{"fix": "special"}}, 201)
	id := task["id"].(string)
	get := func() (map[string]any, []map[string]any) {
		t.Helper()
		x := e.get("/tasks/" + id)
		var l []map[string]any
		for _, s := range x["stages"].([]any) {
			l = append(l, s.(map[string]any))
		}
		return x, l
	}
	expect := func(parent string, want ...string) []map[string]any {
		t.Helper()
		x, l := get()
		got := []string{}
		for _, s := range l {
			got = append(got, s["status"].(string))
		}
		if x["status"] != parent || strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatalf("task %v (%v), stages %v; want %s, %v", x["status"], x["status_reason"], got, parent, want)
		}
		return l
	}
	// The task is as recent as its stages, else it is listed in the wrong place.
	fresh := func(stage int, field string) {
		t.Helper()
		x, l := get()
		at, err := time.Parse(time.RFC3339, x["last_activity_at"].(string))
		want, err2 := time.Parse(time.RFC3339, l[stage][field].(string))
		if err != nil || err2 != nil || at.Before(want) {
			t.Errorf("last activity %v, but stage %d has %s %v", x["last_activity_at"], stage, field, l[stage][field])
		}
	}
	expect("QUEUED", "QUEUED", "BLOCKED", "BLOCKED")
	if n := len(items(e.get("/tasks"))); n != 1 {
		t.Errorf("stages must not show as tasks of their own: %d", n)
	}
	e.call(e.admin, "POST", "/tasks/"+id+"/run", nil, 409)
	e.call(e.admin, "POST", "/tasks/"+id+"/messages", map[string]any{"text": "hello"}, 409)

	cause := m.next()
	if p := cause["prompt"].(string); !strings.Contains(p, "Repair the login") || !strings.Contains(p, "Find the cause (1 of 3)") || strings.Contains(p, "earlier stages") {
		t.Errorf("prompt: %s", p)
	}
	if cause["model"] != "cheap" { // the choice of the task for the role; stage_models goes before it
		t.Errorf("model of the role: %v", cause["model"])
	}
	if cause["read_only"] != true || cause["worktree"] != nil || !strings.Contains(cause["instructions"].(string), "# Your role: Analyst") {
		t.Errorf("the role is missing: %v", cause)
	}
	m.begin(cause)
	expect("RUNNING", "RUNNING", "BLOCKED", "BLOCKED")
	fresh(0, "started_at")
	m.finish(cause, "The cookie expires")
	l := expect("WAITING_FOR_USER", "WAITING_FOR_USER", "BLOCKED", "BLOCKED") // the gate
	if m.next() != nil {
		t.Fatal("the next stage passed the gate")
	}
	e.call(e.admin, "POST", "/tasks/"+l[0]["id"].(string)+"/status", map[string]any{"status": "COMPLETED"}, 200)
	expect("QUEUED", "COMPLETED", "QUEUED", "BLOCKED")

	fix := m.next()
	if !strings.Contains(fix["prompt"].(string), "The cookie expires") || fix["model"] != "special" || fix["read_only"] != nil {
		t.Errorf("fix: %v", fix)
	}
	m.begin(fix)
	m.finish(fix, "Repaired")
	expect("QUEUED", "COMPLETED", "COMPLETED", "QUEUED") // no gate
	test := m.next()
	if !strings.Contains(test["prompt"].(string), "VERDICT: PASS") {
		t.Errorf("the verdict was not asked for")
	}
	m.begin(test)
	m.finish(test, "It still fails\n\n**VERDICT: CHANGES**")
	l = expect("WAITING_FOR_USER", "COMPLETED", "COMPLETED", "WAITING_FOR_USER")
	if l[2]["status_reason"] != "The agent asks for changes" {
		t.Errorf("reason: %v", l[2]["status_reason"])
	}

	// back to the fix, in the same conversation, and the test runs again after it
	last := "/tasks/" + l[2]["id"].(string) + "/send-back"
	e.call(e.admin, "POST", last, map[string]any{"to_task_id": l[2]["id"]}, 400)
	e.call(e.admin, "POST", last, map[string]any{"to_task_id": l[1]["id"], "text": "Look at the clock"}, 202)
	expect("QUEUED", "COMPLETED", "RETRYING", "BLOCKED")
	again := m.next()
	if p := again["prompt"].(string); again["resume"] != true || again["external_session_id"] != fix["external_session_id"] || !strings.Contains(p, "It still fails") || !strings.Contains(p, "Look at the clock") {
		t.Errorf("sent back: %v", again)
	}
	m.begin(again)
	m.finish(again, "Repaired the clock")
	test = m.next()
	if p := test["prompt"].(string); !strings.Contains(p, "Repaired the clock") {
		t.Errorf("the test got old results: %s", p)
	}
	m.begin(test)
	m.finish(test, "Good\nVERDICT: PASS")
	l = expect("WAITING_FOR_USER", "COMPLETED", "COMPLETED", "WAITING_FOR_USER")
	e.call(e.admin, "POST", "/tasks/"+l[2]["id"].(string)+"/status", map[string]any{"status": "COMPLETED"}, 200)
	expect("COMPLETED", "COMPLETED", "COMPLETED", "COMPLETED")
	fresh(2, "completed_at")
	if x, _ := get(); x["result"] != "Good\nVERDICT: PASS" {
		t.Errorf("result: %v", x["result"])
	}
}

func states(task map[string]any) string {
	var l []string
	for _, x := range task["messages"].([]any) {
		l = append(l, x.(map[string]any)["status"].(string))
	}
	return strings.Join(l, " ")
}

func TestMessages(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Talk", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	path := "/tasks/" + task["id"].(string)
	e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "early"}, 409)
	first := m.next()
	m.begin(first)
	e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "  "}, 400)
	a := e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "one"}, 202)
	b := e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "two", "model": "other"}, 202)
	c := e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "three"}, 202)
	if a["status"] != "QUEUED" || b["status"] != "QUEUED" {
		t.Fatalf("messages: %v %v", a, b)
	}
	e.call(e.admin, "DELETE", path+"/messages/"+c["id"].(string), nil, 204)
	if got := states(e.get(path)); got != "QUEUED QUEUED CANCELLED" {
		t.Errorf("waiting messages: %s", got)
	}
	if err := e.s.deliverMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.next() != nil {
		t.Fatal("a message went out while the agent worked")
	}
	m.finish(first, "done")
	if err := e.s.deliverMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := m.next()
	if s == nil || s["prompt"] != "one\n\ntwo" || s["resume"] != true || s["model"] != "other" || s["external_session_id"] != first["external_session_id"] {
		t.Fatalf("the messages were not sent as one: %v", s)
	}
	if got := states(e.get(path)); got != "SENDING SENDING CANCELLED" {
		t.Errorf("messages after the run was queued: %s", got)
	}
	e.call(e.admin, "DELETE", path+"/messages/"+a["id"].(string), nil, 409)
	m.begin(s)
	m.finish(s, "done")
	if x := e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "now"}, 202); x["status"] != "SENDING" || x["mechanism"] != "resume" {
		t.Errorf("a message to a quiet task must go at once: %v", x)
	}
}
