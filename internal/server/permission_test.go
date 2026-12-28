package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/ingest"
	"missioncontrol/internal/store"
)

// withModes announces a provider with three modes. live says that a running agent takes another one.
func (m *machine) withModes(live string) {
	m.e.t.Helper()
	caps := map[string]any{}
	for _, c := range []string{"task_execution", "session_cancel", "session_resume", "tool_servers", "approval_handling"} {
		caps[c] = map[string]any{"level": "full"}
	}
	caps["live_permission_mode"] = map[string]any{"level": live}
	mode := func(id, name string) any {
		return map[string]any{"id": id, "name": name, "description": name}
	}
	m.e.call(m.token, "POST", "/collector/heartbeat", map[string]any{"version": "test",
		"health": map[string]any{"execution_enabled": true, "allowed_roots": []string{"/work"}, "max_executions": 4, "spool_bytes": 0, "spool_events": 0},
		"providers": []any{map[string]any{"descriptor": map[string]any{"id": "fake", "name": "Fake agent", "execution_modes": []any{mode("ask", "Ask"), mode("edits", "Accept edits"), mode("auto", "Automatic")}, "capabilities": caps},
			"status": map[string]any{"installed": true, "version": "1.0"}}}}, 200)
}

func (m *machine) modeTask(run bool, more map[string]any) string {
	m.e.t.Helper()
	in := map[string]any{"title": "Work", "run": run, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "permission_mode": "ask"}}
	maps.Copy(in, more)
	return m.e.call(m.e.admin, "POST", "/tasks", in, 201)["id"].(string)
}

func (e *env) setMode(task, mode string, want int) map[string]any {
	e.t.Helper()
	return e.call(e.admin, "POST", "/tasks/"+task+"/permission-mode", map[string]any{"permission_mode": mode}, want)
}

// modeEvent is what the collector reports about a change.
func (m *machine) modeEvent(spec map[string]any, change map[string]any, status, failure string, withdrawn int) *event.Event {
	x := uuid.MustParse(spec["execution_id"].(string))
	ev := m.event(ev{typ: event.PermissionChanged, session: spec["external_session_id"].(string), exec: &x, at: time.Now(), basis: event.Measured,
		payload: event.Permission{ChangeID: uuid.MustParse(change["id"].(string)), To: change["to_mode"].(string), By: "Somebody else", Status: status, Error: failure, Withdrawn: withdrawn}})
	ev.Source = event.SourceRunner
	return ev
}

func (e *env) latest(task string) map[string]any {
	e.t.Helper()
	l := e.get("/tasks/" + task)["permission_changes"].([]any)
	if len(l) == 0 {
		e.t.Fatal("no change is recorded")
	}
	return l[0].(map[string]any)
}

// runModes returns the mode in the config and in the spec of the latest run, and that of the task.
func (e *env) runModes(task string) (out string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce((SELECT (config ->> 'permission_mode') || ' ' || (spec ->> 'permission_mode') FROM executions WHERE task_id = t.id ORDER BY attempt DESC LIMIT 1), '- -') || ' ' || (exec_config ->> 'permission_mode')
FROM tasks t WHERE id = $1`, task).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// modeLines returns the summaries of the history of the mode, newest last.
func (e *env) modeLines() (out []string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce(array_agg(summary ORDER BY seq), '{}') FROM events WHERE event_type = 'permission.changed'`).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestPermissionOfARunningAgent(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("partial")
	id := m.modeTask(true, nil)

	// The run waits: it starts with the new mode.
	if p := e.get("/tasks/" + id)["permission"].(map[string]any); p["mode"] != "ask" || p["effect"] != "now" || p["pending"] != nil || len(p["modes"].([]any)) != 3 {
		t.Errorf("state: %v", p)
	}
	c := e.setMode(id, "edits", 202)
	if c["status"] != "APPLIED" || c["from_mode"] != "ask" || c["to_mode"] != "edits" || c["via"] != "api" || c["requested_by"] != "test admin" || c["execution_id"] == nil || c["resolved_at"] == nil {
		t.Errorf("change of a waiting run: %v", c)
	}
	if got := e.runModes(id); got != "edits edits edits" {
		t.Errorf("modes: %s", got)
	}
	e.setMode(id, "edits", 409)
	e.setMode(id, "bypassPermissions", 400)
	e.setMode(id, "", 400)
	spec := m.next()
	if spec["permission_mode"] != "edits" {
		t.Fatalf("spec: %v", spec["permission_mode"])
	}

	// Handed out, but it does not work yet: the command waits for the start.
	c = e.setMode(id, "auto", 202)
	if c["status"] != "PENDING" || c["resolved_at"] != nil {
		t.Fatalf("change of a run: %v", c)
	}
	if l := m.commands(); len(l) != 0 {
		t.Errorf("a command before the start: %v", l)
	}
	m.begin(spec)
	raw := func() []any {
		return e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)
	}
	if l := raw(); len(l) != 1 || len(raw()) != 1 {
		t.Fatalf("the command must come until it is acknowledged: %v", l)
	}
	cmd := m.commands()[0]
	want := map[string]any{"id": c["id"], "mode": "auto", "from": "edits", "by": "test admin", "via": "api"}
	if cmd["type"] != "permission_mode" || cmd["id"] != c["id"] || cmd["execution_id"] != spec["execution_id"] || !maps.Equal(cmd["change"].(map[string]any), want) {
		t.Errorf("command: %v", cmd)
	}
	if len(raw()) != 0 {
		t.Error("the command came again after the answer")
	}
	e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", map[string]any{"accepted": true}, 204) // a repeat is harmless

	// Nothing counts as changed before the provider says so.
	if got := e.runModes(id); got != "edits edits edits" {
		t.Errorf("modes while it is open: %s", got)
	}
	if p := e.get("/tasks/" + id)["permission"].(map[string]any); p["mode"] != "edits" || p["pending"].(map[string]any)["id"] != c["id"] {
		t.Errorf("state: %v", p)
	}
	if n := len(e.modeLines()); n != 1 {
		t.Errorf("%d lines in the history before the outcome", n)
	}
	e.setMode(id, "ask", 409)

	m.send(m.modeEvent(spec, c, "APPLIED", "", 2))
	if x := e.latest(id); x["status"] != "APPLIED" || x["withdrawn"] != 2.0 || x["requested_by"] != "test admin" {
		t.Errorf("after the confirmation: %v", x)
	}
	if got := e.runModes(id); got != "auto edits auto" { // the spec is what the run began with
		t.Errorf("modes: %s", got)
	}
	want2 := []string{"Permission mode: Ask → Accept edits, by test admin", "Permission mode: Accept edits → Automatic, by test admin"}
	if l := e.modeLines(); strings.Join(l, "|") != strings.Join(want2, "|") {
		t.Errorf("history: %q", l)
	}
	var lines []map[string]any
	for _, x := range items(e.get("/activity?task_id=" + id)) {
		if x["kind"] == "permission_changed" {
			lines = append(lines, x)
		}
	}
	if len(lines) != 2 || lines[0]["text"] != want2[1] || lines[0]["task_id"] != id {
		t.Errorf("activity: %v", lines)
	}
	e.get("/activity?agent_id=" + event.AgentID(m.sid(spec["external_session_id"].(string)), "").String() + "&session_id=" + m.sid(spec["external_session_id"].(string)).String())

	// It failed, or nobody knows, and then the confirmation comes all the same.
	c = e.setMode(id, "ask", 202)
	m.commands()
	m.send(m.modeEvent(spec, c, "FAILED", "No answer in 20 s", 0))
	if x := e.latest(id); x["status"] != "FAILED" || x["error"] != "No answer in 20 s" || e.runModes(id) != "auto edits auto" {
		t.Errorf("after the failure: %v, %s", x, e.runModes(id))
	}
	m.send(m.modeEvent(spec, c, "APPLIED", "", 0))
	if x := e.latest(id); x["status"] != "APPLIED" || x["error"] != nil || e.runModes(id) != "ask edits ask" {
		t.Errorf("a late confirmation: %v, %s", x, e.runModes(id))
	}

	// A replay keeps what a person decided.
	before := e.runModes(id)
	if _, err := ingest.Replay(t.Context(), e.pool, false); err != nil {
		t.Fatal(err)
	}
	if after := e.runModes(id); after != before || len(e.get("/tasks/" + id)["permission_changes"].([]any)) != 3 {
		t.Errorf("after a replay: %s, before %s", after, before)
	}

	// The next run begins with the last mode.
	m.finish(spec, "done")
	if p := e.get("/tasks/" + id)["permission"].(map[string]any); p["mode"] != "ask" || p["effect"] != "next_run" || p["reason"] == "" {
		t.Errorf("state without a run: %v", p)
	}
	if c = e.setMode(id, "auto", 202); c["status"] != "NEXT_RUN" || c["execution_id"] != nil {
		t.Errorf("change without a run: %v", c)
	}
	e.call(e.admin, "POST", "/tasks/"+id+"/run", nil, 202)
	if got := e.runModes(id); got != "auto auto auto" {
		t.Errorf("the next run: %s", got)
	}
}

func TestPermissionOnlyFromTheMachineOfTheRun(t *testing.T) {
	e := newEnv(t)
	m, other := e.machine("desk", true), e.machine("other", true)
	m.withModes("full")
	other.withModes("full")
	id, second := m.modeTask(true, nil), m.modeTask(true, nil)
	spec, spec2 := m.next(), m.next()
	m.begin(spec)
	m.begin(spec2)
	c := e.setMode(id, "auto", 202)

	rejected := func(name string, by *machine, ev *event.Event) {
		t.Helper()
		if r := by.send(ev); r["accepted"] != 0.0 || len(r["rejected"].([]any)) != 1 {
			t.Errorf("%s was taken: %v", name, r)
		}
		if x := e.latest(id); x["status"] != "PENDING" || e.runModes(id) != "ask ask ask" {
			t.Errorf("%s changed something: %v", name, x)
		}
	}
	rejected("the word of another machine", other, other.modeEvent(spec, c, "APPLIED", "", 0))
	rejected("a change of another run", m, m.modeEvent(spec2, c, "APPLIED", "", 0))
	rejected("another mode", m, m.modeEvent(spec, map[string]any{"id": c["id"], "to_mode": "edits"}, "APPLIED", "", 0))
	rejected("a change that nobody asked for", m, m.modeEvent(spec, map[string]any{"id": uuid.NewString(), "to_mode": "auto"}, "APPLIED", "", 0))
	rejected("an open state", m, m.modeEvent(spec, c, "PENDING", "", 0))
	custom := m.modeEvent(spec, c, "APPLIED", "", 0)
	custom.Source = event.SourceCustom
	rejected("the word of an agent", m, custom)
	e.call(other.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", map[string]any{"accepted": false, "reason": "the run has ended"}, 404)

	// Who may ask.
	for _, role := range []string{"viewer", "collector"} {
		e.call(e.token(role, nil), "POST", "/tasks/"+second+"/permission-mode", map[string]any{"permission_mode": "auto"}, 403)
	}
	ws := uuid.MustParse(e.get("/tasks/" + second)["workspace_id"].(string))
	mcp := e.token("mcp", &ws)
	e.call(mcp, "POST", "/tasks/"+second+"/permission-mode", map[string]any{"permission_mode": "auto"}, 403)
	e.call(mcp, "POST", "/mcp/call", map[string]any{"tool": "set_permission_mode", "arguments": map[string]any{"task_id": second, "permission_mode": "auto"}}, 400)
	e.call(mcp, "POST", "/mcp/call", map[string]any{"tool": "update_task", "arguments": map[string]any{"task_id": second, "permission_mode": "auto", "exec_config": map[string]any{"permission_mode": "auto"}}}, 200)
	if got := e.runModes(second); got != "ask ask ask" {
		t.Errorf("modes of the other task: %s", got)
	}
	e.setMode(uuid.NewString(), "auto", 404)
}

func TestPermissionWhenTheRunEnds(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	begin := func() (string, map[string]any, map[string]any) {
		id := m.modeTask(true, nil)
		spec := m.next()
		m.begin(spec)
		return id, spec, e.setMode(id, "auto", 202)
	}
	check := func(name, id, status, modes string) {
		t.Helper()
		if x := e.latest(id); x["status"] != status || x["resolved_at"] == nil {
			t.Errorf("%s: %v", name, x)
		}
		if got := e.runModes(id); got != modes {
			t.Errorf("%s: modes %s, want %s", name, got, modes)
		}
	}

	id, spec, c := begin()
	m.finish(spec, "done")
	check("the run ended", id, "NEXT_RUN", "ask ask auto")
	m.commands()
	if err := e.s.settlePermissions(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.s.settlePermissions(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l := e.modeLines(); len(l) != 1 || l[0] != "Permission mode from the next run: Ask → Automatic, by test admin" {
		t.Errorf("history: %q", l)
	}
	m.send(m.modeEvent(spec, c, "APPLIED", "", 0)) // it was true before the end
	check("a late confirmation", id, "APPLIED", "auto ask auto")

	id, _, c = begin()
	e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", map[string]any{"accepted": false, "reason": "the run has ended"}, 204)
	check("the machine says that it ended", id, "NEXT_RUN", "ask ask auto")

	id, spec, c = begin()
	e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", map[string]any{"accepted": false, "reason": "broken pipe"}, 204)
	check("the machine refused", id, "FAILED", "ask ask ask")
	if x := e.latest(id); x["error"] != "broken pipe" {
		t.Errorf("error: %v", x)
	}
	e.setMode(id, "auto", 202) // again is allowed
	m.commands()
	m.finish(spec, "done")

	// The collector is gone: the lease ends the run, or a crash of the server left it half done.
	id, spec, _ = begin()
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 hour' WHERE hostname = 'desk'`)
	if err := e.s.leases(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("the machine is gone", id, "NEXT_RUN", "ask ask auto")
	m.withModes("full")
	id, spec, _ = begin()
	exec(t, e, `UPDATE executions SET status = 'INTERRUPTED', ended_at = now() WHERE id = '`+spec["execution_id"].(string)+`'`)
	if p := e.get("/tasks/" + id)["permission"].(map[string]any); p["pending"] != nil {
		t.Errorf("a change is open without a run: %v", p)
	}
	if err := e.s.settlePermissions(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("the pass in the background", id, "NEXT_RUN", "ask ask auto")

	// The next run begins before that pass.
	id, spec, _ = begin()
	exec(t, e, `UPDATE executions SET status = 'INTERRUPTED', ended_at = now() WHERE id = '`+spec["execution_id"].(string)+`'`)
	e.call(e.admin, "POST", "/tasks/"+id+"/run", nil, 202)
	check("a new run at once", id, "NEXT_RUN", "auto auto auto")
	m.next()

	// A run that is being stopped takes nothing any more.
	id, spec, c = begin()
	m.send(m.modeEvent(spec, c, "APPLIED", "", 0))
	e.call(e.admin, "POST", "/executions/"+spec["execution_id"].(string)+"/cancel", nil, 202)
	if c = e.setMode(id, "edits", 202); c["status"] != "NEXT_RUN" {
		t.Errorf("a run that is being stopped: %v", c)
	}
}

func TestPermissionProviderCannotChange(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("unsupported")
	id := m.modeTask(true, nil)
	spec := m.next()
	m.begin(spec)
	c := e.setMode(id, "auto", 202)
	if c["status"] != "NEXT_RUN" || e.runModes(id) != "ask ask auto" || len(m.commands()) != 0 {
		t.Errorf("change: %v, %s", c, e.runModes(id))
	}
	p := e.get("/tasks/" + id)["permission"].(map[string]any)
	if p["mode"] != "ask" || p["next_mode"] != "auto" || p["effect"] != "next_run" || !strings.Contains(p["reason"].(string), "Fake agent cannot") {
		t.Errorf("the agent keeps its mode, and the page must say so: %v", p)
	}
	e.setMode(id, "auto", 409)
	e.setMode(id, "ask", 202) // taken back
	m.finish(spec, "done")
	if got := e.runModes(id); got != "ask ask ask" {
		t.Errorf("modes: %s", got)
	}

	if x := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Nowhere"}, 201); x["permission"] != nil {
		t.Errorf("a task without a provider: %v", x["permission"])
	} else {
		e.setMode(x["id"].(string), "auto", 409)
	}
}

func TestPermissionOfWaitingMessages(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("unsupported")
	id := m.modeTask(true, nil)
	spec := m.next()
	m.begin(spec)
	write := func(mode string) {
		t.Helper()
		e.call(e.admin, "POST", "/tasks/"+id+"/messages", map[string]any{"text": "Go on", "permission_mode": mode}, 202)
	}
	deliver := func() string {
		t.Helper()
		if err := e.s.deliverMessages(t.Context()); err != nil {
			t.Fatal(err)
		}
		return e.runModes(id)
	}
	write("auto")
	e.setMode(id, "edits", 202) // newer than the message
	m.finish(spec, "done")
	if got := deliver(); got != "edits edits edits" {
		t.Errorf("an old message undid the change: %s", got)
	}
	spec = m.next()
	m.begin(spec)
	write("ask") // newer than the change
	m.finish(spec, "done")
	if got := deliver(); got != "ask ask edits" {
		t.Errorf("the mode of a newer message counts for its run: %s", got)
	}
}

func TestPermissionOfAWorkflow(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id := m.modeTask(true, map[string]any{"workflow_id": factoryFlow})
	modesOf := func() (out string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT string_agg(coalesce(e.config ->> 'permission_mode', '-') || '/' || (t.exec_config ->> 'permission_mode'), ' ' ORDER BY (t.stage ->> 'index')::int NULLS FIRST)
FROM tasks t LEFT JOIN executions e ON e.task_id = t.id WHERE t.id = $1 OR t.parent_task_id = $1`, id).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	spec := m.next()
	m.begin(spec)
	stages := e.get("/tasks/" + id)["stages"].([]any)
	c := e.setMode(id, "auto", 202)
	if c["status"] != "PENDING" || c["task_id"] != id || c["execution_id"] != spec["execution_id"] {
		t.Fatalf("change: %v", c)
	}
	rest := strings.Repeat(" auto/auto", len(stages)-1)
	if got := modesOf(); got != "-/ask ask/ask"+strings.Repeat(" ask/ask", len(stages)-1) {
		t.Errorf("while the stage has not confirmed: %s", got)
	}
	first := stages[0].(map[string]any)["id"].(string)
	e.setMode(first, "edits", 409) // the same run has an open change
	m.commands()
	m.send(m.modeEvent(spec, c, "APPLIED", "", 0))
	if got := modesOf(); got != "-/auto auto/auto"+rest {
		t.Errorf("after the confirmation: %s", got)
	}
	e.setMode(id, "auto", 409)
	// One stage alone, and the list of the workflow shows it too.
	if c = e.setMode(stages[1].(map[string]any)["id"].(string), "ask", 202); c["status"] != "APPLIED" {
		t.Errorf("a stage that waits: %v", c)
	}
	if l := e.get("/tasks/" + id)["permission_changes"].([]any); len(l) != 2 {
		t.Errorf("changes of the workflow: %v", l)
	}
	m.finish(spec, "done")
	e.setMode(id, "edits", 202)
	if got := modesOf(); !strings.HasPrefix(got, "-/edits auto/edits edits/edits") { // a completed stage can be sent back
		t.Errorf("after a stage: %s", got)
	}
	// Settings saved for another provider say nothing about the stages of this one.
	e.call(e.admin, "PATCH", "/tasks/"+id, map[string]any{"exec_config": map[string]any{"provider": "other", "machine_id": m.id, "cwd": "/work/app", "permission_mode": "auto"}}, 200)
	if got := modesOf(); !strings.HasPrefix(got, "-/auto auto/edits edits/edits") {
		t.Errorf("after another provider: %s", got)
	}
}

// A change is either in the spec that a machine takes, or it becomes a command.
func TestPermissionAgainstClaim(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	seen := map[string]int{}
	for i := range 25 {
		id := m.modeTask(true, nil)
		var spec map[string]any
		var c *permissionChange
		var err error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, raw, cerr := e.s.claim(t.Context(), m.id)
			if cerr != nil || json.Unmarshal(raw, &spec) != nil {
				t.Errorf("claim: %v %s", cerr, raw)
			}
		}()
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i%5) * 500 * time.Microsecond)
			c, err = e.s.changePermission(t.Context(), uuid.MustParse(id), "auto", "Anna", "web", nil)
		}()
		wg.Wait()
		if err != nil || spec == nil {
			t.Fatalf("change: %v %v", err, spec)
		}
		seen[c.Status]++
		if want := map[string]string{"APPLIED": "auto", "PENDING": "ask"}[c.Status]; spec["permission_mode"] != want {
			t.Fatalf("%s, but the machine got %v", c.Status, spec["permission_mode"])
		}
		m.begin(spec)
		if n := len(m.commands()); n != map[string]int{"PENDING": 1}[c.Status] {
			t.Fatalf("%s with %d commands", c.Status, n)
		}
		m.finish(spec, "done")
	}
	t.Logf("outcomes: %v", seen)
}

// The end of a run and a new run at the same moment as changes.
func TestPermissionAtOnce(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	for range 10 {
		id := m.modeTask(true, nil)
		spec := m.next()
		m.begin(spec)
		type result struct {
			c   *permissionChange
			err error
		}
		results := make(chan result, 6)
		var wg sync.WaitGroup
		for i := range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, err := e.s.changePermission(t.Context(), uuid.MustParse(id), []string{"auto", "edits"}[i%2], "Anna", "web", nil)
				results <- result{c, err}
			}()
		}
		wg.Wait()
		close(results)
		n := 0
		for r := range results {
			if r.err == nil {
				n++
			} else if status(r.err) != 409 {
				t.Errorf("refused with %v", r.err)
			}
		}
		if n != 1 {
			t.Fatalf("%d changes are open at once", n)
		}
		// Now the run ends while somebody else asks.
		wg.Add(2)
		go func() { defer wg.Done(); m.finish(spec, "done") }()
		var err error
		go func() {
			defer wg.Done()
			_, err = e.s.changePermission(t.Context(), uuid.MustParse(id), "edits", "Ben", "web", nil)
		}()
		wg.Wait()
		if err != nil && status(err) != 409 {
			t.Errorf("at the end of a run: %v", err)
		}
		var open int
		var last string
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE status = 'PENDING'), (array_agg(to_mode ORDER BY requested_at DESC))[1] FROM permission_changes WHERE task_id = $1`, id).Scan(&open, &last); err != nil || open != 0 {
			t.Fatalf("%d changes are open after the end: %v", open, err)
		}
		if got := e.runModes(id); !strings.HasSuffix(got, " "+last) {
			t.Fatalf("the task has %s, the last change was %s", got, last)
		}
	}
}

func TestPermissionWithdrawnApproval(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id := m.modeTask(true, nil)
	spec := m.next()
	m.begin(spec)
	x, ext := uuid.MustParse(spec["execution_id"].(string)), spec["external_session_id"].(string)
	ap, exp := uuid.New(), time.Now().Add(time.Minute)
	m.send(m.event(ev{typ: event.ApprovalRequested, session: ext, exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: "Bash", Action: "ls", Decidable: true, ExpiresAt: &exp}}))
	if s := e.get("/tasks/" + id); s["status"] != "WAITING_FOR_APPROVAL" {
		t.Fatalf("status %v", s["status"])
	}
	resolve := func(status string) *event.Event {
		return m.event(ev{typ: event.ApprovalResolved, session: ext, exec: &x, at: time.Now(), payload: event.ApprovalResolution{ApprovalID: ap, Status: status, Reason: "The permission mode changed"}})
	}
	if r := m.send(resolve("APPROVED")); r["accepted"] != 0.0 {
		t.Error("a machine approved")
	}
	m.send(resolve("WITHDRAWN"))
	if s := e.get("/tasks/" + id); s["status"] != "RUNNING" {
		t.Errorf("status %v", s["status"])
	}
	if s := e.get("/sessions/" + m.sid(ext).String()); s["status"] != "ACTIVE" {
		t.Errorf("session %v", s["status"])
	}
	for _, i := range items(e.get("/inbox")) {
		if i["kind"] == "approval" {
			t.Errorf("the inbox still asks: %v", i)
		}
	}
	if a := items(e.get("/approvals"))[0]; a["status"] != "WITHDRAWN" {
		t.Errorf("approval: %v", a)
	}
	e.call(m.token, "GET", "/collector/approvals/"+ap.String()+"?wait=0", nil, 200)
	e.call(e.admin, "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": "approve"}, 409)
}

func TestAssistantChangesPermission(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id, second := m.modeTask(true, nil), m.modeTask(false, nil)
	spec := m.next()
	m.begin(spec)
	chat := e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello"}, 201)
	talk := m.next()
	m.begin(talk)
	if chat["permission"] != nil {
		t.Errorf("the mode of a conversation is not for the person: %v", chat["permission"])
	}
	e.setMode(chat["id"].(string), "auto", 409)

	call := func(want int, task, mode string) map[string]any {
		t.Helper()
		x := e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": talk["execution_id"], "tool": "set_permission_mode", "arguments": map[string]any{"task_id": task, "permission_mode": mode}}, want)
		r, _ := x["result"].(map[string]any)
		return r
	}
	// ask sends a request for permission from a run, and a person answers it.
	ask := func(run map[string]any, tool string, input map[string]any, decision string) uuid.UUID {
		t.Helper()
		x, ap, exp := uuid.MustParse(run["execution_id"].(string)), uuid.New(), time.Now().Add(time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: run["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: tool, Action: tool, Input: input, Decidable: true, ExpiresAt: &exp}}))
		if decision != "" {
			e.call(e.admin, "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": decision}, 200)
		}
		return ap
	}
	const tool = "mcp__mission-control__set_permission_mode"
	args := func(task, mode string) map[string]any {
		return map[string]any{"task_id": task, "permission_mode": mode}
	}
	call(403, second, "auto")
	ask(talk, tool, args(second, "auto"), "")                                    // open
	ask(talk, tool, args(second, "auto"), "reject")                              // refused
	ask(talk, tool, args(second, "edits"), "approve")                            // another mode
	ask(talk, tool, args(id, "auto"), "approve")                                 // another task
	ask(talk, tool, nil, "approve")                                              // nothing known
	ask(talk, "mcp__mission-control__run_task", args(second, "auto"), "approve") // another tool
	ask(talk, "mcp__mission-control__not_set_permission_mode", args(second, "auto"), "approve")
	ask(spec, tool, args(second, "auto"), "approve") // another run
	call(403, second, "auto")
	if got := e.runModes(second); got != "- - ask" {
		t.Fatalf("changed without a yes: %s", got)
	}

	// A machine cannot change what a person said yes to.
	old := ask(talk, tool, args(second, "ask"), "approve")
	x := uuid.MustParse(talk["execution_id"].(string))
	m.send(m.event(ev{typ: event.ApprovalRequested, session: talk["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: old, ToolName: tool, Input: args(second, "auto"), Decidable: true}}))
	call(403, second, "auto")

	late := ask(talk, tool, args(second, "auto"), "approve")
	exec(t, e, fmt.Sprintf(`UPDATE approvals SET resolved_at = now() - interval '11 minutes' WHERE id = '%s'`, late))
	call(403, second, "auto")
	yes := ask(talk, tool, args(second, "auto"), "approve")
	r := call(200, second, "auto")
	c := r["change"].(map[string]any)
	if r["status"] != "NEXT_RUN" || c["via"] != "assistant" || c["requested_by"] != "test admin" || e.runModes(second) != "- - auto" {
		t.Errorf("result: %v", r)
	}
	var used uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT approval_id FROM permission_changes WHERE id = $1`, c["id"]).Scan(&used); err != nil || used != yes {
		t.Errorf("approval %v %v", used, err)
	}
	e.setMode(second, "ask", 202)
	call(403, second, "auto") // used
	if _, err := e.s.changePermission(t.Context(), uuid.MustParse(second), "auto", "X", "assistant", &yes); status(err) != 403 {
		t.Errorf("the same yes twice: %v", err)
	}
	ask(talk, tool, args(chat["id"].(string), "auto"), "approve")
	call(409, chat["id"].(string), "auto") // never itself

	// A running agent: the answer waits for the provider.
	go func() {
		for range 200 {
			if l := m.commandsOf("permission_mode"); len(l) > 0 {
				ch := l[0]["change"].(map[string]any)
				b, _ := json.Marshal(map[string]any{"events": []any{m.modeEvent(spec, map[string]any{"id": ch["id"], "to_mode": ch["mode"]}, "APPLIED", "", 0)}})
				req, _ := http.NewRequest("POST", e.url+"/api/v1/collector/events", strings.NewReader(string(b)))
				req.Header.Set("Authorization", "Bearer "+m.token)
				if res, err := http.DefaultClient.Do(req); err == nil {
					res.Body.Close()
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if r = call(200, id, "auto"); r["status"] != "APPLIED" || e.runModes(id) != "auto ask auto" {
		t.Errorf("a running agent: %v", r)
	}
	ask(talk, tool, args(id, "ask"), "approve")
	if r = call(200, id, "ask"); r["status"] != "PENDING" || !strings.Contains(r["what"].(string), "not confirmed") {
		t.Errorf("no answer of the provider: %v", r)
	}
	b, _ := json.Marshal(e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": talk["execution_id"], "tool": "get_task", "arguments": map[string]any{"task_id": id}}, 200))
	if !strings.Contains(string(b), `"pending":{`) || !strings.Contains(string(b), `"effect":"now"`) {
		t.Errorf("get_task: %s", b)
	}
}

// commandsOf reads the open commands of one type without an answer.
func (m *machine) commandsOf(typ string) (out []map[string]any) {
	req, _ := http.NewRequest("GET", m.e.url+"/api/v1/collector/commands?wait=0", nil)
	req.Header.Set("Authorization", "Bearer "+m.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var x struct {
		Commands []map[string]any `json:"commands"`
	}
	_ = json.NewDecoder(res.Body).Decode(&x)
	for _, c := range x.Commands {
		if c["type"] == typ {
			out = append(out, c)
		}
	}
	return out
}

// What the collector sends can cross with its acknowledgement, and everything can come in one batch.
func TestPermissionReportsOfTheCollector(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("partial")
	id := m.modeTask(true, nil)
	spec := m.next()
	m.begin(spec)
	ack := func(c map[string]any, body map[string]any) {
		t.Helper()
		e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", body, 204)
	}
	bare := func(c map[string]any, status, failure string) *event.Event { // without a session
		ev := m.modeEvent(spec, c, status, failure, 0)
		ev.SessionID, ev.AgentID, ev.External = nil, nil, event.External{}
		return ev
	}
	check := func(name, status, modes string) {
		t.Helper()
		if x, got := e.latest(id), e.runModes(id); x["status"] != status || got != modes {
			t.Errorf("%s: %v, modes %s", name, x, got)
		}
	}

	// The outcome comes before the acknowledgement, and no late word resets it.
	c := e.setMode(id, "auto", 202)
	m.send(bare(c, "APPLIED", ""))
	ack(c, map[string]any{"accepted": true})
	ack(c, map[string]any{"accepted": false, "reason": "the run has ended"})
	ack(c, map[string]any{"accepted": false, "reason": "too many changes wait for this run"})
	m.send(bare(c, "FAILED", "late"))
	check("after late words", "APPLIED", "auto ask auto")

	for _, reason := range []string{"this run is not active on this machine", "a conversation with the assistant keeps its permission mode", "execution is disabled in this collector's configuration",
		`permission mode "edits" is not allowed`, "this provider cannot change the permission mode of a running agent", "too many changes wait for this run"} {
		c = e.setMode(id, "edits", 202)
		ack(c, map[string]any{"accepted": false, "reason": reason})
		check(reason, "FAILED", "auto ask auto")
		if x := e.latest(id); x["error"] != reason {
			t.Errorf("error: %v", x["error"])
		}
	}

	// The spool brings the withdrawn request, the change and the end of the run together.
	x, ext := uuid.MustParse(spec["execution_id"].(string)), spec["external_session_id"].(string)
	ap := uuid.New()
	m.send(m.event(ev{typ: event.ApprovalRequested, session: ext, exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: "Bash", Decidable: true}}))
	c = e.setMode(id, "edits", 202)
	r := m.send(m.event(ev{typ: event.ApprovalResolved, session: ext, exec: &x, at: time.Now(), payload: event.ApprovalResolution{ApprovalID: ap, Status: "WITHDRAWN"}}),
		m.modeEvent(spec, c, "APPLIED", "", 1), m.end(ext, time.Now()),
		m.event(ev{typ: event.ExecutionUpdated, session: ext, exec: &x, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusCompleted, Result: "done"}}))
	if r["accepted"] != 4.0 {
		t.Fatalf("batch: %v", r)
	}
	check("one batch", "APPLIED", "edits ask edits")
	if a := items(e.get("/approvals"))[0]; a["status"] != "WITHDRAWN" {
		t.Errorf("approval: %v", a)
	}
}

func TestPermissionFromABrowser(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id := m.modeTask(false, nil)
	post := func(path, body string, cookies ...*http.Cookie) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("POST", e.url+"/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Origin", e.url)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	in := post("/auth/login", `{"secret":"`+e.admin+`"}`)
	if res := post("/tasks/"+id+"/permission-mode", `{"permission_mode":"auto"}`, in.Cookies()...); res.StatusCode != 202 {
		t.Fatalf("login %d, change %d", in.StatusCode, res.StatusCode)
	}
	if x := e.latest(id); x["via"] != "web" {
		t.Errorf("change: %v", x)
	}
}

// Without a login, a plain call of a program on this machine cannot give an agent more rights.
func TestPermissionWithoutLogin(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id := m.modeTask(true, nil)
	config := func(mode string) map[string]any {
		return map[string]any{"exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "permission_mode": mode}}
	}
	draft := m.modeTask(false, nil)
	run := m.next()
	m.begin(run)
	m.finish(run, "done")
	session := e.get("/tasks/" + id)["sessions"].([]any)[0].(map[string]any)["id"].(string)

	e.s.cfg.NoLogin = true
	t.Cleanup(func() { e.s.cfg.NoLogin = false })
	do := func(method, path, site string, body map[string]any, want int) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, e.url+"/api/v1"+path, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s %s from %q: %d, want %d", method, path, site, res.StatusCode, want)
		}
	}
	for site, want := range map[string]int{"": 403, "none": 403, "same-site": 401, "cross-site": 401} { // another page is nobody at all
		do("POST", "/tasks/"+id+"/permission-mode", site, map[string]any{"permission_mode": "auto"}, want)
	}
	do("PATCH", "/tasks/"+id, "", config("auto"), 403)
	do("POST", "/tasks/"+id+"/messages", "", map[string]any{"text": "go on", "permission_mode": "auto"}, 403)
	do("POST", "/sessions/"+session+"/resume", "", map[string]any{"prompt": "go on", "permission_mode": "auto"}, 403)
	if got := e.runModes(id); got != "ask ask ask" {
		t.Errorf("modes after the refusals: %s", got)
	}
	if l := e.get("/tasks/" + id)["permission_changes"].([]any); len(l) != 0 {
		t.Errorf("a refused change is recorded: %v", l)
	}
	// What does not change the mode stays open, and so does a draft.
	do("PATCH", "/tasks/"+id, "", config("ask"), 200)
	do("PATCH", "/tasks/"+id, "", map[string]any{"title": "Other work"}, 200)
	do("PATCH", "/tasks/"+draft, "", config("edits"), 200)

	do("POST", "/tasks/"+id+"/permission-mode", "same-origin", map[string]any{"permission_mode": "edits"}, 202)
	if c := e.latest(id); c["via"] != "web" || c["requested_by"] != "Local user" {
		t.Errorf("change in the app: %v", c)
	}
	if c := e.setMode(id, "auto", 202); c["via"] != "api" { // an admin token needs no browser
		t.Errorf("change with a token: %v", c)
	}
	do("POST", "/tasks/"+id+"/messages", "", map[string]any{"text": "go on", "permission_mode": "auto"}, 202) // the mode that it has
}

// The settings of a task are another way to its mode, with the same record.
func TestPermissionInTheSettings(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	patch := func(id, mode string, more map[string]any, want int) {
		t.Helper()
		cfg := map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "permission_mode": mode}
		maps.Copy(cfg, more)
		e.call(e.admin, "PATCH", "/tasks/"+id, map[string]any{"exec_config": cfg}, want)
	}
	changed := func(id string) (n int) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM events WHERE task_id = $1 AND summary LIKE 'Task changed:%'`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	id := m.modeTask(false, nil)
	patch(id, "edits", nil, 200) // a draft
	if l := e.get("/tasks/" + id)["permission_changes"].([]any); len(l) != 0 || changed(id) != 1 {
		t.Errorf("a draft: %v, %d", l, changed(id))
	}

	// A run that waits takes it.
	e.call(e.admin, "POST", "/tasks/"+id+"/run", nil, 202)
	patch(id, "ask", nil, 200)
	if c := e.latest(id); c["status"] != "APPLIED" || c["from_mode"] != "edits" || c["to_mode"] != "ask" || c["one_run"] != false || e.runModes(id) != "ask ask ask" {
		t.Errorf("a run that waits: %v, %s", c, e.runModes(id))
	}

	// A run that works keeps its mode.
	run := m.next()
	m.begin(run)
	patch(id, "auto", nil, 200)
	if c := e.latest(id); c["status"] != "NEXT_RUN" || c["from_mode"] != "ask" || c["via"] != "api" || e.runModes(id) != "ask ask auto" {
		t.Errorf("a run that works: %v, %s", c, e.runModes(id))
	}
	if c := m.commands(); len(c) != 0 {
		t.Errorf("commands: %v", c)
	}
	if n, l := changed(id), e.modeLines(); n != 1 || len(l) != 2 { // one line for each change, not two
		t.Errorf("history: %d, %q", n, l)
	}
	patch(id, "auto", map[string]any{"max_turns": 5}, 200)
	if n, l := changed(id), e.modeLines(); n != 2 || len(l) != 2 {
		t.Errorf("history without a change of the mode: %d, %q", n, l)
	}

	// Not while another change is on its way, but other settings can be saved.
	e.setMode(id, "edits", 202)
	patch(id, "ask", nil, 409)
	patch(id, "auto", map[string]any{"max_turns": 6}, 200)
	if got := e.runModes(id); got != "ask ask auto" {
		t.Errorf("after the refusal: %s", got)
	}
}

// The mode of a message counts for its run. The task keeps its own.
func TestPermissionForOneRun(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id := m.modeTask(true, nil)
	run := m.next()
	m.begin(run)
	m.finish(run, "done")
	e.call(e.admin, "POST", "/tasks/"+id+"/messages", map[string]any{"text": "go on", "permission_mode": "auto"}, 202)
	run = m.next()
	c := e.latest(id)
	if c["status"] != "APPLIED" || c["one_run"] != true || c["from_mode"] != "ask" || c["to_mode"] != "auto" || c["via"] != "api" || c["requested_by"] != "test admin" || c["execution_id"] != run["execution_id"] {
		t.Errorf("change: %v", c)
	}
	if got := e.runModes(id); got != "auto auto ask" {
		t.Errorf("modes: %s", got)
	}
	if l := e.modeLines(); len(l) != 1 || !strings.HasPrefix(l[0], "Permission mode for one run: Ask → Automatic") {
		t.Errorf("history: %q", l)
	}
	m.begin(run)
	m.finish(run, "done")

	session := e.get("/tasks/" + id)["sessions"].([]any)[0].(map[string]any)["id"].(string)
	e.call(e.admin, "POST", "/sessions/"+session+"/resume", map[string]any{"prompt": "more", "permission_mode": "edits"}, 202)
	run = m.next()
	if c := e.latest(id); c["to_mode"] != "edits" || c["one_run"] != true || run["permission_mode"] != "edits" {
		t.Errorf("resume: %v", c)
	}
	m.begin(run)
	m.finish(run, "done")
	e.call(e.admin, "POST", "/tasks/"+id+"/messages", map[string]any{"text": "and on", "permission_mode": "ask"}, 202) // its own mode
	if run = m.next(); run["permission_mode"] != "ask" || len(e.modeLines()) != 2 {
		t.Errorf("the mode of the task: %v, %q", run["permission_mode"], e.modeLines())
	}
}

// A new task for the app starts with the mode that the person chose last.
func TestPermissionOfAnImprovement(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	if _, err := e.pool.Exec(t.Context(), `UPDATE machines SET health = health || '{"app_dir": "/work/app"}' WHERE id = $1`, m.id); err != nil {
		t.Fatal(err)
	}
	id := m.modeTask(true, map[string]any{"exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "permission_mode": "auto"}})
	run := m.next()
	m.begin(run)
	m.finish(run, "done")
	if c := e.setMode(id, "ask", 202); c["status"] != "NEXT_RUN" {
		t.Fatalf("change: %v", c)
	}
	e.call(e.admin, "POST", "/app/improve", map[string]any{"text": "Add a button"}, 201)
	if run = m.next(); run["task_id"] == id || run["permission_mode"] != "ask" {
		t.Errorf("the new task: %v", run["permission_mode"])
	}
}

// Without a login, an agent cannot approve its own request with a plain call from its shell.
func TestDecisionWithoutLogin(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	m.modeTask(true, nil)
	spec := m.next()
	m.begin(spec)
	x, ext := uuid.MustParse(spec["execution_id"].(string)), spec["external_session_id"].(string)
	ask := func() uuid.UUID {
		t.Helper()
		ap, exp := uuid.New(), time.Now().Add(time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: ext, exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: "Bash", Action: "ls", Decidable: true, ExpiresAt: &exp}}))
		return ap
	}
	status := func(ap uuid.UUID) (out string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT status FROM approvals WHERE id = $1`, ap).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	e.s.cfg.NoLogin = true
	t.Cleanup(func() { e.s.cfg.NoLogin = false })
	do := func(ap uuid.UUID, decision, site string, want int) {
		t.Helper()
		req, _ := http.NewRequest("POST", e.url+"/api/v1/approvals/"+ap.String()+"/decision", strings.NewReader(`{"decision":"`+decision+`"}`))
		req.Header.Set("Content-Type", "application/json")
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s from %q: %d, want %d", decision, site, res.StatusCode, want)
		}
	}
	ap := ask()
	do(ap, "approve", "", 403)
	do(ap, "approve", "none", 403)
	do(ap, "reject", "", 403)
	if got := status(ap); got != "PENDING" {
		t.Errorf("after the refusals: %s", got)
	}
	do(ap, "approve", "same-origin", 200)
	if got := status(ap); got != "APPROVED" {
		t.Errorf("in the app: %s", got)
	}
	ap = ask()
	e.call(e.admin, "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": "approve"}, 200) // a token needs no browser
	ap = ask()
	if err := e.s.actAs(t.Context(), "Telegram", e.s.decideApproval, "POST", ap, map[string]any{"decision": "approve"}, nil); err != nil || status(ap) != "APPROVED" {
		t.Errorf("Telegram: %v, %s", err, status(ap))
	}
}

// stagesOf gives the modes of the runs and the settings, first those of the workflow.
func (e *env) stagesOf(id string) (out string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT string_agg(coalesce((SELECT CASE WHEN config ->> 'permission_mode' = spec ->> 'permission_mode' OR status <> 'QUEUED' THEN config ->> 'permission_mode' ELSE 'MIXED' END
 FROM executions WHERE task_id = t.id ORDER BY attempt DESC LIMIT 1), '-') || '/' || (t.exec_config ->> 'permission_mode'), ' ' ORDER BY (t.stage ->> 'index')::int NULLS FIRST) FROM tasks t WHERE t.id = $1 OR t.parent_task_id = $1`, id).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// log gives the changes that a task shows, newest first.
func (e *env) modeLog(id string) (out []string) {
	e.t.Helper()
	for _, x := range e.get("/tasks/" + id)["permission_changes"].([]any) {
		c := x.(map[string]any)
		if c["requested_by"] != "test admin" || c["via"] != "api" || c["requested_at"] == nil {
			e.t.Errorf("change: %v", c)
		}
		out = append(out, fmt.Sprintf("%v>%v %v", c["from_mode"], c["to_mode"], c["status"]))
	}
	return out
}

func (e *env) stageIDs(id string) (out []string) {
	e.t.Helper()
	for _, x := range e.get("/tasks/" + id)["stages"].([]any) {
		out = append(out, x.(map[string]any)["id"].(string))
	}
	return out
}

// The outcome of the stage that works decides for the whole workflow, and each stage shows it.
func TestPermissionOutcomeOfAWorkflow(t *testing.T) {
	for _, how := range []string{"APPLIED", "FAILED", "NEXT_RUN", "the run has ended", "end", "FAILED, then APPLIED"} {
		t.Run(how, func(t *testing.T) {
			e := newEnv(t)
			m := e.machine("desk", true)
			m.withModes("full")
			id := m.modeTask(true, map[string]any{"workflow_id": factoryFlow})
			ids := e.stageIDs(id)
			rest := len(ids) - 2
			// The first stage is completed, the second works, the others wait.
			run := m.next()
			m.begin(run)
			m.finish(run, "done")
			e.call(e.admin, "POST", "/tasks/"+ids[0]+"/status", map[string]any{"status": "COMPLETED"}, 200)
			if run = m.next(); run["task_id"] != ids[1] {
				t.Fatalf("the run of %v", run["task_id"])
			}
			m.begin(run)
			c := e.setMode(id, "auto", 202)
			before := "-/ask ask/ask ask/ask" + strings.Repeat(" ask/ask", rest)
			if got := e.stagesOf(id); c["status"] != "PENDING" || got != before {
				t.Fatalf("before the outcome: %v, %s", c["status"], got)
			}
			if l := e.modeLog(ids[2]); len(l) != 0 {
				t.Errorf("a waiting stage before the outcome: %v", l)
			}

			want, own, waits := "-/auto ask/auto auto/auto"+strings.Repeat(" auto/auto", rest), "ask>auto APPLIED", "[ask>auto APPLIED]"
			switch how {
			case "end":
				m.finish(run, "done")
			case "the run has ended":
				var cmd map[string]any
				for _, x := range e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any) {
					cmd = x.(map[string]any)
				}
				e.call(m.token, "POST", "/collector/commands/"+cmd["id"].(string)+"/ack", map[string]any{"accepted": false, "reason": how}, 204)
			case "FAILED, then APPLIED":
				m.send(m.modeEvent(run, c, "FAILED", "not confirmed", 0))
				if got := e.stagesOf(id); got != before {
					t.Errorf("after the failure: %s", got)
				}
				m.send(m.modeEvent(run, c, "APPLIED", "", 0))
			default:
				m.send(m.modeEvent(run, c, how, "refused", 0))
			}
			switch how {
			case "FAILED":
				want, own, waits = before, "ask>auto FAILED", "[]"
			case "NEXT_RUN", "the run has ended", "end":
				want, own = "-/auto ask/auto ask/auto"+strings.Repeat(" auto/auto", rest), "ask>auto NEXT_RUN"
			}
			if got := e.stagesOf(id); got != want {
				t.Errorf("modes: %s, want %s", got, want)
			}
			done := map[bool]string{true: "[]", false: "[ask>auto NEXT_RUN]"}[how == "FAILED"] // counts if it is sent back
			for i, w := range map[string]string{id: "[" + own + "]", ids[0]: done, ids[1]: "[" + own + "]", ids[2]: waits, ids[len(ids)-1]: waits} {
				if got := fmt.Sprint(e.modeLog(i)); got != w {
					t.Errorf("history of %s: %s, want %s", i, got, w)
				}
			}
			count := func(q string) (n int) {
				for _, x := range items(e.get("/activity?" + q)) {
					if x["kind"] == "permission_changed" {
						n++
					}
				}
				return n
			}
			if n, k, s := count("limit=100"), count("limit=100&task_id="+id), count("limit=100&task_id="+ids[1]); n != 1 || k != 1 || s != 1 {
				t.Errorf("lines of activity: %d, %d of the workflow, %d of its stage", n, k, s)
			}
		})
	}
}

// Each stage that works decides for itself. The first success brings the mode to the rest.
func TestPermissionOfSeveralStages(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id := m.modeTask(true, map[string]any{"workflow_id": factoryFlow})
	ids := e.stageIDs(id)
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM task_dependencies WHERE task_id = $1`, ids[1]); err != nil { // both can start
		t.Fatal(err)
	}
	runs := map[string]map[string]any{}
	for range 2 {
		run := m.next()
		m.begin(run)
		runs[run["task_id"].(string)] = run
	}
	a, b := runs[ids[0]], runs[ids[1]]
	if a == nil || b == nil {
		t.Fatalf("runs: %v", runs)
	}
	rest := strings.Repeat(" ask/ask", len(ids)-2)
	open := func() (x, y map[string]any) {
		t.Helper()
		for _, c := range e.get("/tasks/" + id)["permission_changes"].([]any) {
			switch c := c.(map[string]any); {
			case c["status"] != "PENDING":
			case c["execution_id"] == a["execution_id"]:
				x = c
			case c["execution_id"] == b["execution_id"]:
				y = c
			}
		}
		if x == nil || y == nil {
			t.Fatal("both stages need a change")
		}
		return x, y
	}

	e.setMode(id, "auto", 202)
	x, y := open()
	m.send(m.modeEvent(a, x, "FAILED", "refused", 0))
	if got := e.stagesOf(id); got != "-/ask ask/ask ask/ask"+rest {
		t.Errorf("after one failure: %s", got)
	}
	m.send(m.modeEvent(b, y, "APPLIED", "", 0))
	auto := strings.ReplaceAll(rest, "ask", "auto")
	if got := e.stagesOf(id); got != "-/auto ask/ask auto/auto"+auto {
		t.Errorf("one failed, one took it: %s", got)
	}
	m.send(m.modeEvent(a, x, "APPLIED", "", 0)) // confirmed late
	if got := e.stagesOf(id); got != "-/auto auto/auto auto/auto"+auto {
		t.Errorf("after the late confirmation: %s", got)
	}
	if l := fmt.Sprint(e.modeLog(ids[2])); l != "[ask>auto APPLIED]" {
		t.Errorf("a waiting stage shows %s", l)
	}
	if l := e.modeLog(id); len(l) != 2 { // one for each run that was asked
		t.Errorf("the workflow shows %v", l)
	}

	// The choice for one stage after the request stays when the request succeeds.
	m.commands()
	e.setMode(id, "edits", 202)
	x, y = open()
	e.setMode(ids[2], "ask", 202)
	m.send(m.modeEvent(a, x, "APPLIED", "", 0), m.modeEvent(b, y, "APPLIED", "", 0))
	if got := e.stagesOf(id); !strings.HasPrefix(got, "-/edits edits/edits edits/edits ask/ask") {
		t.Errorf("a newer choice for one stage: %s", got)
	}
}

// A provider that cannot change a run: the stage that works keeps its mode, the others change
// at once, and each says so.
func TestPermissionOfAWorkflowThatCannotChange(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("unsupported")
	id := m.modeTask(true, map[string]any{"workflow_id": factoryFlow})
	ids := e.stageIDs(id)
	run := m.next()
	m.begin(run)
	if c := e.setMode(id, "auto", 202); c["status"] != "NEXT_RUN" {
		t.Errorf("change: %v", c)
	}
	if got := e.stagesOf(id); got != "-/auto ask/auto"+strings.Repeat(" auto/auto", len(ids)-1) {
		t.Errorf("modes: %s", got)
	}
	for i, w := range map[string]string{id: "[ask>auto NEXT_RUN]", ids[0]: "[ask>auto NEXT_RUN]", ids[1]: "[ask>auto APPLIED]"} {
		if got := fmt.Sprint(e.modeLog(i)); got != w {
			t.Errorf("history: %s, want %s", got, w)
		}
	}
}

// The end of a stage, a claim and a change of the workflow at the same moment.
func TestPermissionOfAWorkflowAtOnce(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	for range 8 {
		id := m.modeTask(true, map[string]any{"workflow_id": factoryFlow})
		ids := e.stageIDs(id)
		run := m.next()
		m.begin(run)
		var wg sync.WaitGroup
		var err error
		wg.Add(3)
		go func() { defer wg.Done(); m.finish(run, "done") }()
		go func() {
			defer wg.Done()
			_, err = e.s.changePermission(t.Context(), uuid.MustParse(id), "auto", "Anna", "web", nil)
		}()
		go func() {
			defer wg.Done()
			_, _, _ = e.s.claim(t.Context(), uuid.MustParse(m.id.String()))
		}()
		wg.Wait()
		if err != nil {
			t.Fatal(err)
		}
		if got := e.stagesOf(id); strings.Contains(got, "MIXED") || strings.Contains(got, "/ask") {
			t.Fatalf("modes: %s", got)
		}
		if l := e.get("/tasks/" + ids[2])["permission_changes"].([]any); len(l) != 1 {
			t.Fatalf("history of a stage: %v", l)
		}
		if _, err := e.pool.Exec(t.Context(), `UPDATE executions SET status = 'CANCELLED', ended_at = now() WHERE status IN ('QUEUED', 'DISPATCHED', 'RUNNING')`); err != nil {
			t.Fatal(err)
		}
	}
}

// Without a login, a plain call cannot get an admin token, a login or a freer standard mode.
func TestAdminWithoutLogin(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	ws := "/workspaces/" + store.Inbox.String()
	id := m.modeTask(true, map[string]any{"workflow_id": factoryFlow})
	stages := e.stageIDs(id)
	e.s.cfg.NoLogin = true
	t.Cleanup(func() { e.s.cfg.NoLogin = false })
	do := func(method, path, site, body string, want int) {
		t.Helper()
		req, _ := http.NewRequest(method, e.url+"/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s %s from %q: %d, want %d", method, path, site, res.StatusCode, want)
		}
	}
	for _, x := range []struct {
		method, path, body string
		ok                 int
	}{{"POST", "/tokens", `{"name":"x","role":"admin"}`, 201}, {"POST", "/auth/login-codes", "", 201}, {"PATCH", ws, `{"settings":{"default_permission_mode":"auto"}}`, 200}} {
		do(x.method, x.path, "", x.body, 403)
		do(x.method, x.path, "same-origin", x.body, x.ok)
	}
	do("PATCH", ws, "", `{"settings":{"default_permission_mode":"auto","max_concurrent_executions":3}}`, 200) // the same mode
	do("PATCH", ws, "", `{"rules":"Be kind"}`, 200)
	do("PATCH", ws, "", `{"settings":{}}`, 403) // this would take it away
	e.call(e.admin, "PATCH", ws, map[string]any{"settings": map[string]any{"default_permission_mode": "ask"}}, 200)
	e.call(e.admin, "POST", "/tokens", map[string]any{"name": "y", "role": "viewer"}, 201)

	// A stage that did not run yet belongs to a workflow that did.
	do("PATCH", "/tasks/"+stages[1], "", `{"exec_config":{"provider":"fake","machine_id":"`+m.id.String()+`","cwd":"/work/app","permission_mode":"auto"}}`, 403)
}
