package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/plugin"
)

// report stores plugins as if the machine had just reported them.
func (m *machine) report(l ...plugin.Installed) {
	m.e.t.Helper()
	if err := m.e.s.copyPlugins(m.e.t.Context(), m.id, l, uuid.Nil, ""); err != nil {
		m.e.t.Fatal(err)
	}
}

// switches returns the settings of a plugin in a form that is easy to compare.
func (e *env) switches(id uuid.UUID) (out string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce(string_agg(CASE WHEN workspace_id IS NOT NULL THEN 'workspace' WHEN project_id IS NOT NULL THEN 'project' ELSE 'all' END || ' ' || enabled || ' ' || by || ' ' || via, ', ' ORDER BY workspace_id NULLS FIRST, project_id NULLS FIRST), '') FROM plugin_scopes WHERE plugin_id = $1`, id).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestAssistantPlugins(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	x, y := installed("jira", plugin.Approved), installed("other", plugin.Pending)
	x.Config, x.SecretsSet = map[string]any{"base_url": "https://canary.example"}, []string{"token"}
	x.Manifest.Description = "Reads\nissues \u202e*now*"
	m.report(x, y)
	ws := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "W"}, 201)["id"].(string)
	task := m.modeTask(true, nil)
	spec := m.next()
	m.begin(spec)
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello"}, 201)
	talk := m.next()
	m.begin(talk)

	use := func(run map[string]any, name string, args map[string]any, want int) map[string]any {
		t.Helper()
		out := e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": run["execution_id"], "tool": name, "arguments": args}, want)
		r, _ := out["result"].(map[string]any)
		return r
	}
	call := func(want int, args map[string]any) map[string]any {
		t.Helper()
		return use(talk, "set_plugin", args, want)
	}
	ask := func(run map[string]any, tool string, input map[string]any, decision string) uuid.UUID {
		t.Helper()
		ex, ap, exp := uuid.MustParse(run["execution_id"].(string)), uuid.New(), time.Now().Add(time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: run["external_session_id"].(string), exec: &ex, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: tool, Action: tool, Input: input, Decidable: true, ExpiresAt: &exp}}))
		if decision != "" {
			e.call(e.admin, "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": decision}, 200)
		}
		return ap
	}
	const tool = "mcp__mission-control__set_plugin"
	args := func(id uuid.UUID, on bool, more ...any) map[string]any {
		out := map[string]any{"plugin_id": id.String(), "enabled": on}
		for i := 0; i < len(more); i += 2 {
			out[more[i].(string)] = more[i+1]
		}
		return out
	}
	used := func() (n int) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM plugin_yes`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	b, _ := json.Marshal(use(talk, "list_plugins", nil, 200))
	for _, want := range []string{`"key":"jira"`, `"secrets_set":["token"]`, `"secrets_missing":["token"]`, `"status":"PENDING"`, `"page":"/plugins"`, `"machine":"desk"`, `"description":"Reads issues *now*"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	if strings.Contains(string(b), "canary") || strings.Contains(string(b), "base_url") {
		t.Errorf("the configuration is shown: %s", b)
	}

	// None of these is a yes to exactly this call.
	on := args(x.ID, true)
	call(403, on)
	open := ask(talk, tool, on, "")
	ask(talk, tool, on, "reject")
	ask(talk, tool, args(x.ID, false), "approve")
	ask(talk, tool, args(y.ID, true), "approve")
	ask(talk, tool, args(x.ID, true, "workspace_id", ws), "approve")
	ask(talk, tool, args(x.ID, true, "note", "more"), "approve")
	ask(talk, tool, map[string]any{"plugin_id": x.ID.String(), "enabled": "true"}, "approve")
	ask(talk, tool, map[string]any{"plugin_id": x.ID.String()}, "approve")
	ask(talk, tool, nil, "approve")
	ask(talk, "mcp__mission-control__set_permission_mode", on, "approve")
	ask(talk, "mcp__mission-control__not_set_plugin", on, "approve")
	ask(spec, tool, on, "approve") // of an agent
	call(403, on)
	// A machine cannot say yes for a person.
	ex := uuid.MustParse(talk["execution_id"].(string))
	m.send(m.event(ev{typ: event.ApprovalResolved, session: talk["external_session_id"].(string), exec: &ex, at: time.Now(), payload: event.ApprovalResolution{ApprovalID: open, Status: event.ApprovalApproved, By: "test admin"}}))
	call(403, on)
	old := ask(talk, tool, on, "approve")
	exec(t, e, fmt.Sprintf(`UPDATE approvals SET resolved_at = now() - interval '11 minutes' WHERE id = '%s'`, old))
	call(403, on)
	use(spec, "set_plugin", on, 403) // the run of a task is no conversation
	use(spec, "list_plugins", nil, 403)
	if e.switches(x.ID) != "" || used() != 0 {
		t.Fatalf("switched without a yes: %s", e.switches(x.ID))
	}
	for _, bad := range []map[string]any{{}, {"plugin_id": x.ID.String()}, args(x.ID, true, "workspace_id", ws, "project_id", uuid.NewString()), args(x.ID, true, "note", "x")} {
		call(400, bad)
	}
	call(404, args(uuid.New(), true))

	// One yes, two calls at once: it counts once.
	ask(talk, tool, args(x.ID, true, "workspace_id", nil), "approve") // null is the same as not given
	var wg sync.WaitGroup
	var mu sync.Mutex
	done, refused := 0, 0
	for range 4 {
		wg.Go(func() {
			raw, _ := json.Marshal(on)
			a := &assist{s: e.s, ctx: t.Context(), execution: ex, raw: raw}
			_, err := a.setPlugin()
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				done++
			} else if status(err) == 403 {
				refused++
			} else {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if done != 1 || refused != 3 || used() != 1 || e.switches(x.ID) != "all true test admin assistant" {
		t.Fatalf("%d done, %d refused, %d used, %s", done, refused, used(), e.switches(x.ID))
	}
	call(403, on)

	// The yes of a change that does not happen is not used up.
	call(409, args(y.ID, true))
	if used() != 1 || e.switches(y.ID) != "" {
		t.Errorf("a plugin that is not approved: %d used, %s", used(), e.switches(y.ID))
	}
	r := call(200, args(x.ID, true, "workspace_id", ws))
	if b, _ := json.Marshal(r); !strings.Contains(string(b), `"name":"W"`) || strings.Contains(string(b), "canary") {
		t.Errorf("the answer: %s", b)
	}
	if b, _ := json.Marshal(r); strings.Contains(string(b), "still_on_in") {
		t.Errorf("on: %s", b)
	}
	r = call(200, args(x.ID, false))
	if l, _ := r["still_on_in"].([]any); len(l) != 1 || l[0].(map[string]any)["name"] != "W" || !strings.Contains(r["what"].(string), "NOT off") {
		t.Errorf("a place that stays on is not named: %v", r)
	}
	if s := e.switches(x.ID); s != "all false test admin assistant, workspace true test admin assistant" {
		t.Errorf("switches: %s", s)
	}
	var audits int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE action = 'plugin.scope' AND detail ->> 'via' = 'assistant'`).Scan(&audits); err != nil || audits != 3 {
		t.Errorf("audit: %d %v", audits, err)
	}

	// Another version was approved after the question.
	ask(talk, tool, on, "approve")
	later := time.Now().Add(time.Second)
	x.Digest, x.ApprovedAt = "d2", &later
	m.report(x, y)
	call(403, on)

	// A yes to a plugin is no yes to another permission mode.
	ask(talk, tool, map[string]any{"task_id": task, "permission_mode": "auto"}, "approve")
	use(talk, "set_permission_mode", map[string]any{"task_id": task, "permission_mode": "auto"}, 403)
}

// Agents that use the tool server of Mission Control have no way to plugins.
func TestAgentsHaveNoPluginTools(t *testing.T) {
	e := newEnv(t)
	x := installed("jira", plugin.Approved)
	e.machine("desk", true).report(x)
	ws := uuid.MustParse(e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "W"}, 201)["id"].(string))
	token := e.token("mcp", &ws)
	for _, name := range []string{"list_plugins", "set_plugin"} {
		e.call(token, "POST", "/mcp/call", map[string]any{"tool": name, "arguments": map[string]any{"plugin_id": x.ID, "enabled": true}}, 400)
	}
	if s := e.switches(x.ID); s != "" {
		t.Error(s)
	}
}
