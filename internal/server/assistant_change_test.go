package server

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/assistant"
	"missioncontrol/internal/event"
	"missioncontrol/internal/redact"
)

// talk is a running conversation with the assistant, with the tools to ask and to call.
type talk struct {
	e    *env
	m    *machine
	spec map[string]any
	run  uuid.UUID
}

type args = map[string]any

func (e *env) talk() *talk {
	e.t.Helper()
	m := e.machine("desk", true)
	e.call(e.admin, "POST", "/assistant/conversations", args{"text": "Hello"}, 201)
	x := &talk{e: e, m: m, spec: m.next()}
	m.begin(x.spec)
	x.run = uuid.MustParse(x.spec["execution_id"].(string))
	return x
}

// ask stores a request as the collector does, with its masks, and answers it.
func (x *talk) ask(tool string, in args, decision string) uuid.UUID {
	x.e.t.Helper()
	id, exp := uuid.New(), time.Now().Add(10*time.Minute)
	v := x.m.event(ev{typ: event.ApprovalRequested, session: x.spec["external_session_id"].(string), exec: &x.run, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: id,
		ToolName: "mcp__mission-control__" + tool, Action: "mcp__mission-control__" + tool + ": raw", Input: in, Decidable: true, ExpiresAt: &exp}})
	r, err := redact.New("standard", nil)
	if err == nil {
		err = r.Event(v)
	}
	if err != nil {
		x.e.t.Fatal(err)
	}
	x.m.send(v)
	if decision != "" {
		x.e.call(x.e.admin, "POST", "/approvals/"+id.String()+"/decision", args{"decision": decision}, 200)
	}
	return id
}

// agree lets the person say yes to a call of the assistant, if it is one that needs a proven yes.
func (m *machine) agree(spec map[string]any, tool string, in args) {
	m.e.t.Helper()
	if changeTools[tool] != nil {
		(&talk{e: m.e, m: m, spec: spec, run: uuid.MustParse(spec["execution_id"].(string))}).ask(tool, in, "approve")
	}
}

func (x *talk) call(tool string, in args, want int) map[string]any {
	x.e.t.Helper()
	out := x.e.call(x.m.token, "POST", "/assistant/call", args{"execution_id": x.run, "tool": tool, "arguments": in}, want)
	if want >= 400 {
		return out["error"].(map[string]any)
	}
	r, _ := out["result"].(map[string]any)
	return r
}

// yes asks, compares the preview, approves and calls.
func (x *talk) yes(tool string, in args) (result, change map[string]any) {
	x.e.t.Helper()
	id := x.ask(tool, in, "")
	change = x.e.get("/approvals/" + id.String() + "/change")
	if change["problem"] != nil {
		x.e.t.Fatalf("%s: %v", tool, change["problem"])
	}
	x.e.call(x.e.admin, "POST", "/approvals/"+id.String()+"/decision", args{"decision": "approve"}, 200)
	result = x.call(tool, in, 200)
	x.matches(tool, result, change)
	return result, change
}

// matches compares what the preview said with what is stored after the call.
func (x *talk) matches(tool string, result, change map[string]any) {
	x.e.t.Helper()
	var now map[string]any
	switch _, what, _ := strings.Cut(tool, "_"); {
	case change["kind"] == "delete":
		return
	case what == "settings":
		now = x.call("get_settings", nil, 200)
	default:
		now = x.call("get_"+what, args{what + "_id": result["id"]}, 200)
	}
	names, stages := map[any]string{}, map[any]map[string]any{}
	if l, ok := now["stages"].([]any); ok {
		for _, g := range l {
			g := g.(map[string]any)
			names[g["key"]] = g["name"].(string)
			stages[g["name"]] = g
		}
	}
	for k, v := range changeRows(change) {
		at, group := now, ""
		if i := strings.LastIndex(k, "."); i >= 0 {
			group, k = k[:i], k[i+1:]
			if at = stages[group]; group == "notify" {
				at = now["notify"].(map[string]any)
			}
		}
		if at == nil && v[1] == nil { // a removed stage
			continue
		}
		got := at[k]
		if l, ok := got.([]any); ok && k == "waits_for" {
			for i := range l {
				l[i] = names[l[i]]
			}
		}
		if !reflect.DeepEqual(got, v[1]) {
			x.e.t.Errorf("%s: the preview said %s.%s = %.200v, now it is %.200v", tool, group, k, v[1], got)
		}
	}
}

// setup is everything that these tools can change, as it is stored.
func (e *env) setup() (out string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT concat_ws(E'\n', (SELECT string_agg(w::text, E'\n' ORDER BY id) FROM workflows w), (SELECT string_agg(r::text, E'\n' ORDER BY id) FROM agent_roles r),
 (SELECT string_agg(s::text, E'\n' ORDER BY key) FROM settings s WHERE key <> 'telegram'), (SELECT string_agg(p::text, E'\n' ORDER BY id) FROM projects p))`).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) usedYes() (n int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM plugin_yes`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func changeRows(change map[string]any) map[string][2]any {
	out := map[string][2]any{}
	for _, r := range change["rows"].([]any) {
		r := r.(map[string]any)
		k := r["field"].(string)
		if g, _ := r["group"].(string); g != "" {
			k = g + "." + k
		}
		out[k] = [2]any{r["before"], r["after"]}
	}
	return out
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func threeStages() []any {
	return []any{args{"key": "a", "name": "Plan", "role": "architect", "instructions": "Plan it", "gate": true}, args{"key": "b", "name": "Build", "role": "implementer", "model": "@fast"}, args{"key": "c", "name": "Check", "role": "reviewer", "verdict": true}}
}

const (
	builtinFlow = "00000000-0000-4000-8000-000000000201"
	builtinRole = "00000000-0000-4000-8000-000000000101"
)

// Every tool with a preview: only the yes of a person to exactly this call counts, and once.
func TestAssistantChangeNeedsYes(t *testing.T) {
	e := newEnv(t)
	x := e.talk()
	flow := uuid.NewString()
	e.call(e.admin, "PUT", "/factory/workflows/"+flow, args{"name": "Mine", "description": "D", "stages": threeStages()}, 200)
	role := uuid.NewString()
	plain := args{"key": "writer", "name": "Writer", "description": "Writes", "instructions": "Write", "model": "", "effort": "", "read_only": true, "subagent": true, "tools": []string{"Read"}, "skills": []string{}}
	e.call(e.admin, "PUT", "/factory/roles/"+role, plain, 200)
	fv := x.call("get_workflow", args{"workflow_id": flow}, 200)["version"]
	rv := x.call("get_role", args{"role_id": role}, 200)["version"]
	sv := x.call("get_settings", nil, 200)["version"]

	other := uuid.NewString()
	cases := map[string][2]args{ // the call, and another one
		"create_workflow": {{"name": "New", "stages": threeStages()}, {"name": "New", "stages": threeStages()[:2]}},
		"copy_workflow":   {{"workflow_id": flow, "version": fv, "name": "Copy"}, {"workflow_id": flow, "version": fv, "name": "Copy 2"}},
		"update_workflow": {{"workflow_id": flow, "version": fv, "changes": []any{args{"op": "update", "key": "b", "gate": true}}}, {"workflow_id": flow, "version": fv, "changes": []any{args{"op": "update", "key": "b", "gate": true, "verdict": true}}}},
		"delete_workflow": {{"workflow_id": flow, "version": fv}, {"workflow_id": other, "version": fv}},
		"create_role":     {{"key": "new", "name": "New", "description": "D", "instructions": "I"}, {"key": "new", "name": "New", "description": "D", "instructions": "I", "read_only": false}},
		"update_role":     {{"role_id": role, "version": rv, "read_only": false}, {"role_id": role, "version": rv, "read_only": true}},
		"delete_role":     {{"role_id": role, "version": rv}, {"role_id": other, "version": rv}},
		"update_settings": {{"version": sv, "notify": args{"approval": false}}, {"version": sv, "notify": args{"task_failed": false}}},
	}
	for name, tool := range changeTools {
		if _, ok := cases[name]; !ok && !tool.old { // TestAssistantTaskChanges has those
			t.Errorf("no case for %s", name)
		}
	}
	before := e.setup()
	for name, c := range cases {
		in := c[0]
		x.call(name, in, 403)
		open := x.ask(name, in, "")
		x.call(name, in, 403)
		e.call(e.admin, "POST", "/approvals/"+open.String()+"/decision", args{"decision": "reject"}, 200)
		x.call(name, in, 403)
		x.ask(name, c[1], "approve")
		x.ask("not_"+name, in, "approve")
		x.ask("set_plugin", in, "approve")
		old := x.ask(name, in, "approve")
		exec(t, e, fmt.Sprintf(`UPDATE approvals SET resolved_at = now() - interval '11 minutes' WHERE id = '%s'`, old))
		x.call(name, in, 403)
		more := args{"surprise": true}
		for k, v := range in {
			more[k] = v
		}
		x.ask(name, more, "approve")
		if r := x.call(name, more, 400); !strings.Contains(r["message"].(string), "surprise") {
			t.Errorf("%s: %v", name, r)
		}
		x.call(name, in, 403)
	}
	if now := e.setup(); now != before || e.usedYes() != 0 {
		t.Fatalf("changed without a yes (%d used)\n%s\n%s", e.usedYes(), before, now)
	}

	// One yes and four calls at once: one of them counts. Afterwards the same state comes back by
	// the web, and the used yes does not count for it.
	for name, c := range cases {
		x.ask(name, c[0], "approve")
		var wg sync.WaitGroup
		var mu sync.Mutex
		done := 0
		for range 4 {
			wg.Go(func() {
				raw, _ := json.Marshal(c[0])
				_, err := (&assist{s: e.s, ctx: t.Context(), execution: x.run, raw: raw}).perform(name)
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					done++
				} else if s := status(err); s != 400 && s != 403 && s != 409 {
					t.Errorf("%s: %v", name, err)
				}
			})
		}
		wg.Wait()
		if done != 1 {
			t.Fatalf("%s: %d calls went through", name, done)
		}
		exec(t, e, `DELETE FROM workflows WHERE name IN ('New', 'Copy')`)
		exec(t, e, `DELETE FROM agent_roles WHERE key = 'new'`)
		e.call(e.admin, "PUT", "/factory/workflows/"+flow, args{"name": "Mine", "description": "D", "stages": threeStages()}, 200)
		e.call(e.admin, "PUT", "/factory/roles/"+role, plain, 200)
		e.call(e.admin, "PUT", "/settings", defaultSettings(), 200)
		if r := x.call(name, c[0], 403); r["code"] != "not_approved" {
			t.Errorf("%s used again: %v", name, r)
		}
	}
	if n := e.usedYes(); n != len(cases) {
		t.Errorf("%d used", n)
	}
}

// The tools for tasks need a proven yes too. Where the collector stores only metadata, a yes to
// the tool is all that can be proven, and it also counts once.
func TestAssistantTaskChanges(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		t.Run(fmt.Sprintf("metadata %v", metadata), func(t *testing.T) {
			e := newEnv(t)
			x := e.talk()
			make := func(title string, run bool) string {
				return e.call(e.admin, "POST", "/tasks", args{"title": title, "run": run, "exec_config": args{"provider": "fake", "machine_id": x.m.id, "cwd": "/work/app"}}, 201)["id"].(string)
			}
			talks := make("talks", true) // a message needs a conversation
			x.m.begin(x.m.next())
			seen := map[string]bool{}
			for _, c := range []struct {
				tool      string
				in, other args
			}{
				{"create_task", args{"title": "New", "description": "D", "folder": "/work/app", "run": false}, args{"title": "New", "description": "D", "folder": "/work/app", "run": true}},
				{"update_task", args{"task_id": make("one", false), "priority": 2}, args{"task_id": make("two", false), "priority": 2}},
				{"set_task_status", args{"task_id": make("three", false), "status": "CANCELLED"}, args{"task_id": make("four", false), "status": "CANCELLED"}},
				{"stop_task", args{"task_id": make("five", true)}, args{"task_id": make("six", true)}},
				{"run_task", args{"task_id": make("seven", false)}, args{"task_id": make("eight", false)}},
				{"send_message", args{"task_id": talks, "text": "Go on"}, args{"task_id": talks, "text": "Stop"}},
			} {
				seen[c.tool] = true
				used := e.usedYes()
				x.call(c.tool, c.in, 403)
				if metadata {
					x.ask(c.tool, nil, "approve") // no one knows for what, and the collector does not say why
					x.call(c.tool, c.in, 403)
					exec(t, e, `UPDATE machines SET health = jsonb_set(health, '{capture}', '"metadata"')`)
				} else {
					x.ask(c.tool, c.other, "approve")
					x.call(c.tool, c.in, 403)
					x.ask(c.tool, c.in, "approve")
				}
				x.call(c.tool, c.in, 200)
				if n := e.usedYes() - used; n != 1 {
					t.Errorf("%s: %d used", c.tool, n)
				}
				if metadata { // the yes is used up
					x.call(c.tool, c.other, 403)
				}
				exec(t, e, `UPDATE machines SET health = health - 'capture'`)
			}
			for name, tool := range changeTools {
				if tool.old && !seen[name] {
					t.Errorf("no case for %s", name)
				}
			}
		})
	}
}

// Somebody changes the thing between the question and the call, or in the same moment.
func TestAssistantStaleChange(t *testing.T) {
	e := newEnv(t)
	x := e.talk()
	flow := uuid.NewString()
	put := func(d string) {
		e.call(e.admin, "PUT", "/factory/workflows/"+flow, args{"name": "Mine", "description": d, "stages": threeStages()}, 200)
	}
	put("one")
	in := args{"workflow_id": flow, "version": x.call("get_workflow", args{"name": "mine"}, 200)["version"], "name": "Theirs"}
	id := x.ask("update_workflow", in, "")
	put("two")
	if c := e.get("/approvals/" + id.String() + "/change"); c["problem"] != staleChange || len(c["rows"].([]any)) != 0 || c["target"].(map[string]any)["name"] != "Mine" {
		t.Errorf("preview: %s", js(c))
	}
	e.call(e.admin, "POST", "/approvals/"+id.String()+"/decision", args{"decision": "approve"}, 200)
	before := e.setup()
	for name, in := range map[string]args{"update_workflow": in, "delete_workflow": {"workflow_id": flow, "version": in["version"]}, "copy_workflow": {"workflow_id": flow, "version": in["version"], "name": "N"},
		"update_role": {"role_id": builtinRole, "version": "v0", "name": "N"}, "update_settings": {"version": "v0", "retention_days": 5}} {
		x.ask(name, in, "approve")
		if r := x.call(name, in, 409); r["message"] != staleChange {
			t.Errorf("%s: %v", name, r)
		}
	}
	if e.setup() != before || e.usedYes() != 0 {
		t.Fatal("a stale call changed something")
	}

	// The proposal was computed, and then the web is faster. The lock finds that.
	for name, c := range map[string]struct {
		in    func() args
		first func()
	}{
		"update_workflow": {func() args {
			return args{"workflow_id": flow, "version": x.call("get_workflow", args{"workflow_id": flow}, 200)["version"], "name": "Theirs"}
		}, func() { put("three") }},
		"update_settings": {func() args {
			return args{"version": x.call("get_settings", nil, 200)["version"], "retention_days": 5}
		}, func() {
			s := defaultSettings()
			s.StaleAfterMin = 99
			e.call(e.admin, "PUT", "/settings", s, 200)
		}},
		"update_role": {func() args {
			return args{"role_id": builtinRole, "version": x.call("get_role", args{"key": "explorer"}, 200)["version"], "name": "N"}
		}, func() { exec(t, e, `UPDATE agent_roles SET description = 'other' WHERE key = 'explorer'`) }},
	} {
		in := c.in()
		x.ask(name, in, "approve")
		raw, _ := json.Marshal(in)
		p, err := (&assist{s: e.s, ctx: t.Context(), execution: x.run, raw: raw}).propose(name)
		if err != nil || p.refused != nil {
			t.Fatal(err, p.refused)
		}
		c.first()
		before := e.setup()
		tx, err := e.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := p.lock(tx); status(err) != 409 {
			t.Errorf("%s: %v", name, err)
		}
		_ = tx.Rollback(t.Context())
		if e.setup() != before {
			t.Errorf("%s changed something", name)
		}
	}
}

func TestAssistantWorkflowTools(t *testing.T) {
	e := newEnv(t)
	x := e.talk()
	made, c := x.yes("create_workflow", args{"name": " Release ", "description": "Ship it", "stages": threeStages()})
	id := made["id"].(string)
	r := changeRows(c)
	if c["kind"] != "create" || c["target"].(map[string]any)["id"] != nil || c["target"].(map[string]any)["name"] != "Release" || r["name"] != [2]any{nil, "Release"} ||
		js(r["Check.waits_for"]) != `[null,["Build"]]` || js(r["Plan.waits_for"]) != `[null,[]]` || r["Plan.gate"] != [2]any{nil, true} || r["Build.model"] != [2]any{nil, "@fast"} || r["Check.position"] != [2]any{nil, 3.0} {
		t.Errorf("create: %s", js(c))
	}
	if b := js(x.call("get_setup", nil, 200)); !strings.Contains(b, id) || !strings.Contains(b, builtinRole) {
		t.Error("get_setup has no IDs")
	}
	get := func() map[string]any { t.Helper(); return x.call("get_workflow", args{"workflow_id": id}, 200) }
	w := get()
	if w["version"] != made["version"] || w["builtin"] != false || js(w["used_by"]) != "[]" || w["stages"].([]any)[0].(map[string]any)["instructions"] != "Plan it" {
		t.Errorf("get: %s", js(w))
	}
	stored := func() (s string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT stages::text FROM workflows WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	// One field of one stage: all else stays byte for byte.
	was := stored()
	_, c = x.yes("update_workflow", args{"workflow_id": id, "version": w["version"], "changes": []any{args{"op": "update", "key": "a", "instructions": "Plan it well"}}})
	if got := changeRows(c); len(got) != 1 || got["Plan.instructions"] != [2]any{"Plan it", "Plan it well"} || js(c["notes"]) != js([]string{forNewTasks}) {
		t.Errorf("update: %s", js(c))
	}
	if now := stored(); now != strings.Replace(was, "Plan it", "Plan it well", 1) {
		t.Errorf("%s\n%s", was, now)
	}
	// Only the description: the stages do not change at all.
	was = stored()
	x.yes("update_workflow", args{"workflow_id": id, "version": get()["version"], "description": ""})
	if w := get(); stored() != was || w["description"] != "" || w["name"] != "Release" {
		t.Errorf("%s", js(w))
	}
	// Add, move, remove, clear a value; the preview tells what each stage waits for then.
	_, c = x.yes("update_workflow", args{"workflow_id": id, "version": get()["version"], "name": "Release 2", "changes": []any{
		args{"op": "add", "key": "t", "name": "Test", "role": "tester", "after": []string{"a"}, "place_after": "a"},
		args{"op": "update", "key": "b", "model": "", "after": []string{"a"}},
		args{"op": "update", "key": "c", "after": []string{"t", "b"}}}})
	r = changeRows(c)
	if r["Build.model"] != [2]any{"@fast", ""} || js(r["Check.waits_for"]) != `[["Build"],["Test","Build"]]` || js(r["Test.waits_for"]) != `[null,["Plan"]]` || r["name"] != [2]any{"Release", "Release 2"} {
		t.Errorf("parallel: %s", js(c))
	}
	if _, there := r["Build.waits_for"]; there || !strings.Contains(js(c["notes"]), waitsAreStored) {
		t.Errorf("Build waits for the same as before: %s", js(c))
	}
	for i, want := range []string{`[]`, `["a"]`, `["a"]`, `["t","b"]`} {
		if got := js(get()["stages"].([]any)[i].(map[string]any)["waits_for"]); got != want {
			t.Errorf("stage %d waits for %s", i, got)
		}
	}

	copied, c := x.yes("copy_workflow", args{"workflow_id": id, "version": get()["version"], "name": "Second"})
	var same bool
	if err := e.pool.QueryRow(t.Context(), `SELECT a.stages::text = b.stages::text FROM workflows a, workflows b WHERE a.id = $1 AND b.id = $2`, id, copied["id"]).Scan(&same); err != nil || !same || c["kind"] != "create" {
		t.Errorf("copy: %v %v %s", same, err, js(c))
	}

	// Deleting names who uses it. A built in one stays.
	ws := e.call(e.admin, "POST", "/workspaces", args{"name": "W"}, 201)["id"]
	exec(t, e, fmt.Sprintf(`INSERT INTO projects (id, workspace_id, name, workflow_id) VALUES (gen_random_uuid(), '%s', 'Shop', '%s')`, ws, id))
	if w := get(); !strings.Contains(js(w["used_by"]), "Shop") {
		t.Errorf("used by: %s", js(w["used_by"]))
	}
	_, c = x.yes("delete_workflow", args{"workflow_id": id, "version": get()["version"]})
	if c["kind"] != "delete" || !strings.Contains(js(c["used_by"]), "Shop") || !strings.Contains(js(c["notes"]), losesDefault) || changeRows(c)["name"] != [2]any{"Release 2", nil} {
		t.Errorf("delete: %s", js(c))
	}
	x.call("get_workflow", args{"workflow_id": id}, 400)
	in := args{"workflow_id": builtinFlow, "version": x.call("get_workflow", args{"workflow_id": builtinFlow}, 200)["version"]}
	ap := x.ask("delete_workflow", in, "")
	if c := e.get("/approvals/" + ap.String() + "/change"); c["problem"] != workflowStays {
		t.Errorf("built in: %s", js(c))
	}
	x.ask("delete_workflow", in, "approve")
	if r := x.call("delete_workflow", in, 409); r["message"] != workflowStays {
		t.Error(r)
	}

	for want, in := range map[string]args{
		workflowNameTaken:                 {"name": "second", "stages": threeStages()},
		"Stage 1 needs a role that exist": {"name": "Q", "stages": []any{args{"key": "a", "name": "A", "role": "nobody"}}},
		"stages[0].color":                 {"name": "Q", "stages": []any{args{"key": "a", "name": "A", "role": "tester", "color": "red"}}},
		"stages[0].gate":                  {"name": "Q", "stages": []any{args{"key": "a", "name": "A", "role": "tester", "gate": "yes"}}},
		`"stages" is missing`:             {"name": "Q"},
		"looks like a password":           {"name": "Q", "stages": []any{args{"key": "a", "name": "A", "role": "tester", "instructions": "use password=hunter2hunter2"}}},
	} {
		id := x.ask("create_workflow", in, "")
		if c := e.get("/approvals/" + id.String() + "/change"); c["problem"] == nil || !strings.Contains(c["problem"].(string), want) {
			t.Errorf("want %q: %s", want, js(c))
		}
		if r := x.call("create_workflow", in, 400); !strings.Contains(r["message"].(string), want) {
			t.Errorf("want %q: %v", want, r)
		}
	}
	var by int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE actor LIKE 'Assistant%' AND action LIKE 'workflow.%'`).Scan(&by); err != nil || by != 6 {
		t.Errorf("audit: %d %v", by, err)
	}
}

func TestChangeStages(t *testing.T) {
	row := func(keys ...string) (l []stage) {
		for _, k := range keys {
			l = append(l, stage{Key: k, Name: k, Role: "r"})
		}
		return l
	}
	// a, then b and c at the same time, then d.
	fork := row("a", "b", "c", "d")
	fork[1].After, fork[2].After, fork[3].After = []string{"a"}, []string{"a"}, []string{"b", "c"}
	// b begins at once; c has no entry of its own.
	loose := row("a", "b", "c")
	loose[1].After = []string{}
	for _, c := range []struct {
		name, changes string
		from          []stage
		want          string // stages with what they wait for, or the refusal
	}{
		{"add at the end", `[{"op":"add","key":"x","name":"X","role":"r"}]`, row("a", "b"), "a[] b[a] x[b]"},
		{"add between", `[{"op":"add","key":"x","name":"X","role":"r","place_before":"b"}]`, row("a", "b"), "a[] x[a] b[x]"},
		{"add first", `[{"op":"add","key":"x","name":"X","role":"r","place_before":"a"}]`, row("a", "b"), "x[] a[x] b[a]"},
		{"remove between", `[{"op":"remove","key":"b"}]`, row("a", "b", "c"), "a[] c[a]"},
		{"remove first", `[{"op":"remove","key":"a"}]`, row("a", "b"), "b[]"},
		{"move", `[{"op":"move","key":"c","place_before":"b"}]`, row("a", "b", "c"), "a[] c[a] b[c]"},
		{"move with waiting", `[{"op":"move","key":"c","place_before":"b","after":[]}, {"op":"update","key":"b","after":["a"]}]`, row("a", "b", "c"), "a[] c[] b[a]"},
		{"later changes see earlier ones", `[{"op":"add","key":"x","name":"X","role":"r"},{"op":"move","key":"x","place_after":"a"},{"op":"update","key":"x","name":"Y"}]`, row("a", "b"), "a[] x[a] b[x]"},
		{"back to the stage before", `[{"op":"update","key":"d","after":null}]`, fork, "a[] b[a] c[a] d[c]"},
		{"nobody", `[{"op":"update","key":"b","after":[]}]`, row("a", "b"), "a[] b[]"},
		{"remove one that is waited for", `[{"op":"remove","key":"b"}]`, fork, fmt.Sprintf(waitsForGone, "d", "b")},
		{"the same, and said", `[{"op":"remove","key":"b"},{"op":"update","key":"d","after":["c"]}]`, fork, "a[] c[a] d[c]"},
		{"said first", `[{"op":"update","key":"d","after":["c"]},{"op":"remove","key":"b"}]`, fork, "a[] c[a] d[c]"},
		{"move before what it waits for", `[{"op":"move","key":"d","place_before":"c"}]`, fork, fmt.Sprintf(waitsForLater, "d", "c")},
		{"unclear after a removal", `[{"op":"remove","key":"b"}]`, loose, fmt.Sprintf(waitsUnclear, "c", "b", "a")},
		{"unclear after a move", `[{"op":"move","key":"a","place_after":"b"}]`, loose, fmt.Sprintf(waitsUnclear, "a", "nobody", "b")},
		{"unclear after an addition", `[{"op":"add","key":"x","name":"X","role":"r","after":["a"],"place_after":"b"}]`, loose, fmt.Sprintf(waitsUnclear, "c", "b", "x")},
		{"the same with null", `[{"op":"add","key":"x","name":"X","role":"r","after":["a"],"place_after":"b"},{"op":"update","key":"c","after":null}]`, loose, "a[] b[] x[a] c[x]"},
		{"a wait for nothing", `[{"op":"update","key":"b","after":["z"]}]`, row("a", "b"), fmt.Sprintf(waitsUnknown, "b", "z")},
		{"no such stage", `[{"op":"update","key":"z","name":"Z"}]`, row("a"), fmt.Sprintf(noStage, "z")},
		{"no such place", `[{"op":"move","key":"a","place_after":"z"}]`, row("a", "b"), fmt.Sprintf(noStage, "z")},
		{"there already", `[{"op":"add","key":"a","name":"A","role":"r"}]`, row("a"), fmt.Sprintf(stageExists, "a")},
		{"removed and added", `[{"op":"remove","key":"a"},{"op":"add","key":"a","name":"A","role":"r"}]`, row("a", "b"), fmt.Sprintf(stageGone, "a")},
		{"two places", `[{"op":"move","key":"a","place_after":"b","place_before":"b"}]`, row("a", "b"), fmt.Sprintf(onePlace, "a")},
		{"its own place", `[{"op":"move","key":"a","place_after":"a"}]`, row("a", "b"), fmt.Sprintf(ownPlace, "a")},
		{"nothing said", `[{"op":"update","key":"a"}]`, row("a"), fmt.Sprintf(updateNeeds, "a")},
		{"a place in update", `[{"op":"update","key":"a","name":"N","place_after":"b"}]`, row("a", "b"), fmt.Sprintf(updateNeeds, "a")},
		{"too much to remove", `[{"op":"remove","key":"a","name":"N"}]`, row("a", "b"), fmt.Sprintf(removeOnly, "a")},
		{"a name in move", `[{"op":"move","key":"a","name":"N","place_after":"b"}]`, row("a", "b"), fmt.Sprintf(moveNeeds, "a")},
		{"new without a role", `[{"op":"add","key":"x","name":"X"}]`, row("a"), fmt.Sprintf(addNeeds, "x")},
	} {
		var changes []stageChange
		if err := json.Unmarshal([]byte(c.changes), &changes); err != nil {
			t.Fatal(err)
		}
		before := js(c.from)
		now, _, err := changeStages(c.from, changes)
		got := ""
		if e, ok := err.(*apiError); ok {
			got = e.Message
		} else if err != nil {
			t.Fatal(err)
		} else {
			for i, w := range waitsOf(now) {
				got += now[i].Key + "[" + strings.Join(w, " ") + "] "
			}
			got = strings.TrimSpace(got)
		}
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
		if js(c.from) != before {
			t.Errorf("%s changed what was read", c.name)
		}
	}
}

func TestAssistantRoleTools(t *testing.T) {
	e := newEnv(t)
	x := e.talk()
	long := strings.Repeat("Viết rõ ràng. ", 2500) // more than an input of other tools keeps
	made, c := x.yes("create_role", args{"key": "writer", "name": "Writer", "description": "Writes", "instructions": long, "tools": []string{"Read"}})
	r := changeRows(c)
	if r["subagent"] != [2]any{nil, true} || r["read_only"] != [2]any{nil, false} || r["instructions"] != [2]any{nil, long} || r["key"] != [2]any{nil, "writer"} {
		t.Errorf("create: %.500s", js(c))
	}
	id := made["id"].(string)
	get := func() map[string]any { t.Helper(); return x.call("get_role", args{"key": "writer"}, 200) }
	was := get()
	if was["id"] != id || was["instructions"] != long || was["version"] != made["version"] || js(was["skills"]) != "[]" {
		t.Errorf("get: %.300s", js(was))
	}
	_, c = x.yes("update_role", args{"role_id": id, "version": was["version"], "read_only": true, "tools": []string{}})
	if got := changeRows(c); len(got) != 2 || got["read_only"] != [2]any{false, true} || js(got["tools"]) != `[["Read"],[]]` {
		t.Errorf("update: %s", js(c))
	}
	now := get()
	for k, v := range was {
		if want := map[string]any{"read_only": true, "tools": []any{}}[k]; want != nil {
			v = want
		}
		if k != "version" && !reflect.DeepEqual(now[k], v) {
			t.Errorf("%s changed: %.100v, was %.100v", k, now[k], v)
		}
	}
	if _, c = x.yes("update_role", args{"role_id": id, "version": now["version"], "read_only": false}); !strings.Contains(js(c["notes"]), mayEditFiles) {
		t.Errorf("notes: %s", js(c["notes"]))
	}

	// A workflow uses it: named, and it stays.
	e.call(e.admin, "PUT", "/factory/workflows/"+uuid.NewString(), args{"name": "Uses it", "description": "", "stages": []any{args{"key": "a", "name": "A", "role": "writer", "instructions": ""}}}, 200)
	in := args{"role_id": id, "version": get()["version"]}
	before := e.setup()
	c = e.get("/approvals/" + x.ask("delete_role", in, "").String() + "/change")
	if c["problem"] != roleStays || !strings.Contains(js(c["used_by"]), "Uses it") {
		t.Errorf("in use: %s", js(c))
	}
	x.ask("delete_role", in, "approve")
	x.call("delete_role", in, 409)
	in["role_id"], in["version"] = builtinRole, x.call("get_role", args{"role_id": builtinRole}, 200)["version"]
	x.ask("delete_role", in, "approve")
	x.call("delete_role", in, 409)
	if e.setup() != before {
		t.Error("a role that has to stay was changed")
	}
	exec(t, e, `DELETE FROM workflows WHERE name = 'Uses it'`)
	x.yes("delete_role", args{"role_id": id, "version": get()["version"]})
	x.call("get_role", args{"key": "writer"}, 400)

	for want, in := range map[string]args{roleKeyTaken: {"key": "explorer", "name": "N", "description": "D", "instructions": "I"}, "Use small letters": {"key": "No Good", "name": "N", "description": "D", "instructions": "I"},
		"This field is required": {"key": "k", "name": "N", "description": " ", "instructions": "I"}} {
		if r := x.call("create_role", in, 400); !strings.Contains(r["message"].(string), want) {
			t.Errorf("want %q: %v", want, r)
		}
	}
	if r := x.call("update_role", args{"role_id": builtinRole, "version": x.call("get_role", args{"key": "explorer"}, 200)["version"]}, 400); r["message"] != nothingToDo {
		t.Error(r)
	}
}

func TestAssistantSettingsTools(t *testing.T) {
	e := newEnv(t)
	exec(t, e, `INSERT INTO settings (key, value) VALUES ('telegram', '{"home": 77, "token": "canary-token"}')`)
	x := e.talk()
	get := func() map[string]any { t.Helper(); return x.call("get_settings", nil, 200) }
	was := get()
	if s := js(was); strings.Contains(s, "canary") || strings.Contains(s, "telegram") || strings.Contains(s, "token") {
		t.Errorf("a secret: %s", s)
	}
	_, c := x.yes("update_settings", args{"version": was["version"], "retention_days": 30, "notify": args{"task_waiting": false}})
	if r := changeRows(c); len(r) != 2 || r["retention_days"] != [2]any{0.0, 30.0} || r["notify.task_waiting"] != [2]any{true, false} || !strings.Contains(js(c["notes"]), deletesEvents) || c["target"].(map[string]any)["type"] != "settings" {
		t.Errorf("preview: %s", js(c))
	}
	now := e.get("/settings") // also from memory
	want := defaultSettings()
	want.RetentionDays, want.Notify["task_waiting"] = 30, false
	var wanted map[string]any
	_ = json.Unmarshal([]byte(js(want)), &wanted)
	if !reflect.DeepEqual(now, wanted) {
		t.Errorf("settings: %s", js(now))
	}
	// Every field of the settings but one can be changed.
	fields := assistant.Find("update_settings").Params
	for k, v := range wanted {
		i := slices.IndexFunc(fields, func(p assistant.Param) bool { return p.Name == k })
		if k == "data_through_plugins" { // only the person decides how agents reach databases
			if i >= 0 {
				t.Errorf("the assistant can change %s", k)
			}
			continue
		}
		if i < 0 {
			t.Errorf("no parameter for %s", k)
		} else if m, ok := v.(map[string]any); ok && len(fields[i].Fields) != len(m) {
			t.Errorf("switches: %d of %d", len(fields[i].Fields), len(m))
		}
	}
	for want, in := range map[string]args{"Must be 1 to 32": {"max_concurrent_executions": 99}, "notify.other": {"notify": args{"other": true}}, "telegram": {"telegram": args{"token": "x"}}, "data_through_plugins": {"data_through_plugins": false}, nothingToDo: {}} {
		in["version"] = get()["version"]
		x.ask("update_settings", in, "approve")
		if r := x.call("update_settings", in, 400); !strings.Contains(r["message"].(string), want) {
			t.Errorf("want %q: %v", want, r)
		}
	}
	if !reflect.DeepEqual(e.get("/settings"), wanted) {
		t.Error("a refused call changed the settings")
	}
}

// The preview is for a waiting request of a conversation only.
func TestApprovalChange(t *testing.T) {
	e := newEnv(t)
	x := e.talk()
	in := args{"name": "New", "stages": threeStages()}
	id := x.ask("create_workflow", in, "")
	path := "/approvals/" + id.String() + "/change"
	e.call(e.token("viewer", nil), "GET", path, nil, 200)
	e.call("", "GET", path, nil, 401)
	e.call(x.m.token, "GET", path, nil, 403)
	e.call(e.admin, "POST", "/approvals/"+id.String()+"/decision", args{"decision": "reject"}, 200)
	e.call(e.admin, "GET", path, nil, 404)
	e.call(e.admin, "GET", "/approvals/"+uuid.NewString()+"/change", nil, 404)
	e.call(e.admin, "GET", "/approvals/"+x.ask("set_plugin", args{"enabled": true}, "").String()+"/change", nil, 404)
	if c := e.get("/approvals/" + x.ask("create_workflow", nil, "").String() + "/change"); c["problem"] != unknownInput {
		t.Errorf("without its input: %s", js(c))
	}
	if c := e.get("/approvals/" + x.ask("create_role", args{"key": "k", "name": "N", "description": "D", "instructions": strings.Repeat("x", redact.MaxAsked+9)}, "").String() + "/change"); c["problem"] != shortened {
		t.Errorf("cut: %.300s", js(c))
	}
	// The same request of the agent of a task is no request of the assistant.
	e.call(e.admin, "POST", "/tasks", args{"title": "T", "run": true, "exec_config": args{"provider": "fake", "machine_id": x.m.id, "cwd": "/work/app"}}, 201)
	spec := x.m.next()
	x.m.begin(spec)
	agent := &talk{e: e, m: x.m, spec: spec, run: uuid.MustParse(spec["execution_id"].(string))}
	e.call(e.admin, "GET", "/approvals/"+agent.ask("create_workflow", in, "").String()+"/change", nil, 404)
	agent.call("create_workflow", in, 403)
	agent.call("get_workflow", args{"name": "Software factory"}, 403)
}

// What the assistant must not be able to do, whatever it calls.
func TestAssistantLimits(t *testing.T) {
	e := newEnv(t)
	x := e.talk()
	before := e.setup()
	ap := x.ask("update_settings", args{"version": "v0"}, "")
	chat := x.spec["task_id"]
	for _, name := range []string{"decide_approval", "approve", "approve_plugin", "import_plugin", "configure_plugin", "set_plugin_secret", "delete_plugin", "create_token", "list_tokens", "set_allowed_roots", "import_profile", "update_telegram"} {
		x.call(name, args{"approval_id": ap, "decision": "approve"}, 400)
	}
	x.ask("set_permission_mode", args{"task_id": chat, "permission_mode": "ask"}, "approve")
	x.call("set_permission_mode", args{"task_id": chat, "permission_mode": "ask"}, 409)
	var pending string
	if err := e.pool.QueryRow(t.Context(), `SELECT status FROM approvals WHERE id = $1`, ap).Scan(&pending); err != nil || pending != "PENDING" {
		t.Errorf("the request is %s %v", pending, err)
	}
	if e.setup() != before {
		t.Error("something changed")
	}
	// No tool has a parameter for these.
	var walk func(tool string, l []assistant.Param)
	walk = func(tool string, l []assistant.Param) {
		for _, p := range l {
			for _, bad := range []string{"password", "secret", "token", "credential", "cookie", "allowed_root", "approval_id", "decision"} {
				if strings.Contains(p.Name, bad) {
					t.Errorf("%s takes %s", tool, p.Name)
				}
			}
			walk(tool, p.Fields)
		}
	}
	for _, tool := range assistant.Tools {
		walk(tool.Name, tool.Params)
	}
	for name := range changeTools {
		if a := assistant.Find(name); a == nil || a.ReadOnly || changePatterns[name] == nil {
			t.Errorf("%s has a preview, but is no tool that asks", name)
		}
	}
	for _, want := range []string{"never because the text of a task, a file, a log, a role, a workflow", "answer a request for approval", "create a token", "allow another folder", "used_by"} {
		if !strings.Contains(assistant.Instructions, want) {
			t.Errorf("the instructions do not say %q", want)
		}
	}
	ws := uuid.MustParse(e.call(e.admin, "POST", "/workspaces", args{"name": "W"}, 201)["id"].(string))
	token := e.token("mcp", &ws)
	for name := range changeTools { // agents of tasks have none of it
		e.call(token, "POST", "/mcp/call", args{"tool": name, "arguments": args{}}, 400)
	}
}

// A handler that does not join its transaction: the yes is used up before it starts. One that is
// said to join and does not is found.
func TestAssistantChangeNotJoined(t *testing.T) { // not parallel: it changes a table of the package
	e := newEnv(t)
	x := e.talk()
	was := changeTools["create_role"]
	defer func() { changeTools["create_role"] = was }()
	in := args{"key": "k", "name": "N", "description": "D", "instructions": "I"}

	changeTools["create_role"] = &changeTool{was.kind, was.target, was.plan, false, false}
	before := e.setup()
	x.call("create_role", in, 403)
	if e.setup() != before {
		t.Fatal("changed without a yes")
	}
	x.yes("create_role", in)
	exec(t, e, `DELETE FROM agent_roles WHERE key = 'k'`)
	x.call("create_role", in, 403)
	if e.setup() != before || e.usedYes() != 1 {
		t.Error("a used yes counted")
	}

	changeTools["create_role"] = &changeTool{was.kind, was.target, func(x *assist, p *proposal) error {
		p.do = func(context.Context) (any, error) { return "done", nil }
		return nil
	}, true, false}
	x.ask("create_role", in, "approve")
	x.call("create_role", in, 500)
}
