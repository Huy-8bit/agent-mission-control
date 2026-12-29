package server

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"missioncontrol/internal/store"
)

func TestAssistantChoosesProvider(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello"}, 201)
	s := m.next()
	m.begin(s)

	call := func(want int, args map[string]any) map[string]any {
		t.Helper()
		in := map[string]any{"title": "x", "description": "y", "folder": "/work/app", "run": false}
		for k, v := range args {
			in[k] = v
		}
		if want == 200 {
			m.agree(s, "create_task", in)
		}
		return e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": s["execution_id"], "tool": "create_task", "arguments": in}, want)
	}
	tasks := func() (n int) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM tasks WHERE NOT assistant`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	for name, c := range map[string]struct {
		args     map[string]any
		provider string
	}{
		"default":            {nil, "fake"},
		"tier":               {map[string]any{"model": "@fast"}, "fake"},
		"named":              {map[string]any{"provider": "aaa"}, "aaa"},
		"from the model":     {map[string]any{"model": "small-fast"}, "aaa"},
		"model and its mode": {map[string]any{"model": "small-strong", "permission_mode": "workspace-write"}, "aaa"},
		"named with mode":    {map[string]any{"provider": "aaa", "permission_mode": "workspace-write", "model": "@strong"}, "aaa"},
		"a full model name":  {map[string]any{"provider": "aaa", "model": "my-own-model"}, "aaa"},
	} {
		out := call(200, c.args)["result"].(map[string]any)
		careful := map[string]any{"aaa": "read-only", "fake": "ask"}[c.provider]
		if m := c.args["permission_mode"]; m != nil {
			careful = m
		}
		if out["provider"] != c.provider || out["model"] != c.args["model"] || out["permission_mode"] != careful {
			t.Errorf("%s: %v", name, out)
		}
	}

	before := tasks()
	for name, c := range map[string]struct {
		args map[string]any
		want []string
	}{
		"unknown provider":   {map[string]any{"provider": "zzz"}, []string{`no provider "zzz"`, "aaa, fake"}},
		"unknown model":      {map[string]any{"model": "nope"}, []string{`No provider lists the model "nope"`, "Name the provider", "small-fast"}},
		"effort in stages":   {map[string]any{"workflow": "software factory", "effort": "low"}, []string{"role of each stage sets the effort"}},
		"model of another":   {map[string]any{"provider": "fake", "model": "small-fast"}, []string{`Provider "fake"`, "big, tiny, odd", "Offered by: aaa"}},
		"mode of another":    {map[string]any{"permission_mode": "read-only"}, []string{`Provider "fake"`, "It offers: ask", "Offered by: aaa"}},
		"mode of the other":  {map[string]any{"model": "small-fast", "permission_mode": "ask"}, []string{`Provider "aaa"`, "Offered by: fake"}},
		"tier it lacks":      {map[string]any{"model": "@balanced"}, []string{"model tier", "strong, fast"}},
		"run at once":        {map[string]any{"run": true, "provider": "aaa", "model": "big"}, []string{`Provider "aaa"`, "Offered by: fake"}},
		"folder not allowed": {map[string]any{"provider": "aaa", "folder": "/etc"}, []string{"not allowed"}},
	} {
		code := 400
		if name == "folder not allowed" {
			code = 409
		}
		b, _ := json.Marshal(call(code, c.args))
		text := strings.ReplaceAll(string(b), `\"`, `"`)
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: no %q in %s", name, want, text)
			}
		}
	}

	// Without a folder the choice could not be kept. Two allowed folders, so none is the only one.
	if _, err := e.pool.Exec(t.Context(), `UPDATE machines SET health = jsonb_set(health, '{allowed_roots}', '["/work", "/srv"]') WHERE id = $1`, m.id); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"provider", "model", "effort", "permission_mode", "team"} {
		call(400, map[string]any{"folder": "", k: "aaa"})
	}
	if n := tasks(); n != before {
		t.Errorf("a refused call made a task: %d, was %d", n, before)
	}
	call(200, map[string]any{"folder": ""})

	// The only provider with the model cannot work: its reason, and no other provider.
	if _, err := e.pool.Exec(t.Context(), `UPDATE machine_providers SET installed = false WHERE provider = 'aaa'`); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(call(409, map[string]any{"model": "small-fast"})); !strings.Contains(string(b), "not installed") {
		t.Errorf("reason: %s", b)
	}
}

// assistantRun starts a conversation on a machine and returns how its assistant calls create_task.
func (m *machine) assistantRun() func(int, map[string]any) map[string]any {
	e := m.e
	e.t.Helper()
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello"}, 201)
	s := m.next()
	m.begin(s)
	return func(want int, args map[string]any) map[string]any {
		e.t.Helper()
		in := map[string]any{"title": "x", "description": "y", "folder": "/work/app", "run": false}
		maps.Copy(in, args)
		if want == 200 {
			m.agree(s, "create_task", in)
		}
		out, _ := e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": s["execution_id"], "tool": "create_task", "arguments": in}, want)["result"].(map[string]any)
		return out
	}
}

func TestAssistantCarefulModeAndStages(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	call := m.assistantRun()
	e.call(e.admin, "PATCH", "/workspaces/"+store.Inbox.String(), map[string]any{"settings": map[string]any{"default_permission_mode": "workspace-write"}}, 200)

	out := call(200, map[string]any{"provider": "aaa", "run": true})
	var mode string
	if err := e.pool.QueryRow(t.Context(), `SELECT spec ->> 'permission_mode' FROM executions WHERE task_id = $1`, out["id"]).Scan(&mode); err != nil || mode != "read-only" || out["permission_mode"] != "read-only" {
		t.Errorf("the freer default of the workspace was taken: %q %v %v", mode, out, err)
	}

	for _, run := range []bool{false, true} {
		out = call(200, map[string]any{"workflow": "software factory", "model": "tiny", "run": run})
		var stages, other int
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE coalesce((SELECT spec ->> 'model' FROM executions x WHERE x.task_id = c.id), c.stage ->> 'model') IS DISTINCT FROM 'tiny')
FROM tasks c WHERE parent_task_id = $1 AND stage IS NOT NULL`, out["id"]).Scan(&stages, &other); err != nil || stages == 0 || other != 0 || out["model"] != "tiny" {
			t.Errorf("run %v: %d of %d stages have another model, %v %v", run, other, stages, out, err)
		}
	}

	// A model of the task alone does not run in stages, so it is not named.
	var workflow string
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM workflows WHERE name = 'Software factory'`).Scan(&workflow); err != nil {
		t.Fatal(err)
	}
	id := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Stages", "workflow_id": workflow,
		"exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "model": "tiny"}}, 201)["id"].(string)
	b, err := (&assist{s: e.s, ctx: t.Context()}).brief(uuid.MustParse(id))
	if raw, _ := json.Marshal(b); err != nil || strings.Contains(string(raw), `"model"`) {
		t.Errorf("brief: %s %v", raw, err)
	}
}

func TestAssistantMachines(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	call := m.assistantRun()
	// A second machine, later in the order, with a newer "aaa".
	other := e.machine("laptop", true)
	other.twoProviders()
	if _, err := e.pool.Exec(t.Context(), `UPDATE machine_providers SET descriptor = jsonb_set(jsonb_set(descriptor, '{models}', descriptor -> 'models' || '[{"id": "newest", "tier": "balanced"}]'),
 '{execution_modes}', descriptor -> 'execution_modes' || '[{"id": "free"}]') WHERE provider = 'aaa' AND machine_id = $1`, other.id); err != nil {
		t.Fatal(err)
	}
	on := func(out map[string]any, want uuid.UUID) {
		t.Helper()
		var got string
		if err := e.pool.QueryRow(t.Context(), `SELECT exec_config ->> 'machine_id' FROM tasks WHERE id = $1`, out["id"]).Scan(&got); err != nil || got != want.String() {
			t.Errorf("machine %s, want %s: %v", got, want, err)
		}
	}
	for _, args := range []map[string]any{{"model": "newest"}, {"permission_mode": "free"}, {"model": "@balanced"}} {
		args["provider"] = "aaa"
		on(call(200, args), other.id)
	}

	for _, machine := range []uuid.UUID{m.id, other.id} {
		id := uuid.NewString()
		e.call(e.admin, "PUT", "/projects/"+id, map[string]any{"workspace_id": store.Inbox, "name": "App " + id, "machine_id": machine, "root": "/work/app"}, 200)
		on(call(200, map[string]any{"project_id": id, "folder": ""}), machine)
	}
}
