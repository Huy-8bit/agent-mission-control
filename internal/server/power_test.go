package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/store"
)

// The collector in these tests is a few HTTP calls. Nothing here can reach a real machine.

// withPower announces what the machine can do. nil is a collector that is too old.
func (m *machine) withPower(power any) {
	m.e.t.Helper()
	b, _ := json.Marshal(power)
	if _, err := m.e.pool.Exec(m.e.t.Context(), `UPDATE machines SET health = CASE WHEN $2::jsonb = 'null' THEN health - 'power' ELSE jsonb_set(health, '{power}', $2::jsonb) END, last_seen_at = now() WHERE id = $1`, m.id, string(b)); err != nil {
		m.e.t.Fatal(err)
	}
}

var allPower = map[string]any{"actions": powerActions, "reason": ""}

func (e *env) powerMachine(name string) *machine {
	e.t.Helper()
	m := e.machine(name, true)
	m.withPower(allPower)
	return m
}

func (m *machine) power(action string, seen []string, want int) map[string]any {
	m.e.t.Helper()
	if seen == nil {
		seen = []string{}
	}
	return m.e.call(m.e.admin, "POST", "/machines/"+m.id.String()+"/power", map[string]any{"action": action, "execution_ids": seen}, want)
}

func (m *machine) cancelPower(id any, want int) map[string]any {
	m.e.t.Helper()
	return m.e.call(m.e.admin, "POST", "/machines/"+m.id.String()+"/power/"+id.(string)+"/cancel", nil, want)
}

func (m *machine) ackPower(id any, accepted bool, reason string, want int) {
	m.e.t.Helper()
	m.e.call(m.token, "POST", "/collector/commands/"+id.(string)+"/ack", map[string]any{"accepted": accepted, "reason": reason}, want)
}

func (m *machine) beginPower(id any, want int) {
	m.e.t.Helper()
	if r := m.e.call(m.token, "POST", "/collector/power/"+id.(string)+"/begin", nil, want); want == 200 && r["go"] != true {
		m.e.t.Errorf("begin: %v", r)
	}
}

func (m *machine) powerResult(id any, ok bool, failure string, want int) {
	m.e.t.Helper()
	m.e.call(m.token, "POST", "/collector/power/"+id.(string)+"/result", map[string]any{"ok": ok, "error": failure}, want)
}

// due moves the time of a request, so that left seconds are left.
func (m *machine) due(id any, left int) {
	m.e.t.Helper()
	if _, err := m.e.pool.Exec(m.e.t.Context(), `UPDATE power_requests SET execute_at = clock_timestamp() + make_interval(secs => $2) WHERE id = $1`, id, left); err != nil {
		m.e.t.Fatal(err)
	}
}

func (m *machine) powerIs(id any, status string) *powerRequest {
	m.e.t.Helper()
	r, err := m.e.s.readPower(m.e.t.Context(), uuid.MustParse(id.(string)))
	if err != nil {
		m.e.t.Fatal(err)
	}
	if r.Status != status || (r.ResolvedAt == nil) != r.open() {
		m.e.t.Errorf("request: %+v, want %s", r, status)
	}
	return r
}

// countdown is a request that the machine took.
func (m *machine) countdown(action string) string {
	m.e.t.Helper()
	id := m.power(action, nil, 202)["id"].(string)
	if l := m.commandsOf("power"); len(l) != 1 || l[0]["id"] != id {
		m.e.t.Fatalf("commands: %v", l)
	}
	m.ackPower(id, true, "", 204)
	m.powerIs(id, powerCountdown)
	return id
}

func message(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

func (e *env) settlePower() {
	e.t.Helper()
	if err := e.s.settlePower(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) powerAudit() (out []string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce(array_agg(actor || '|' || action || '|' || target_type || '|' || (detail ->> 'status') || '|' || (detail ->> 'via') ORDER BY at), '{}') FROM audit_log WHERE action LIKE 'machine.power%'`).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestPower(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	path := "/machines/" + m.id.String()
	work := e.task(m, "Repair", true)
	run := m.next()
	m.begin(run)
	m.send(m.event(ev{typ: event.SessionStarted, session: "terminal", at: time.Now(), payload: event.Session{Cwd: "/work/other", Status: event.SessionActive}}))

	p := e.get(path + "/power")
	tasks := p["tasks"].([]any)
	if p["connected"] != true || p["reason"] != nil || len(p["actions"].([]any)) != 3 || p["delay_sec"] != 30.0 || p["active"] != nil || len(p["recent"].([]any)) != 0 || len(tasks) != 1 {
		t.Fatalf("power: %v", p)
	}
	if x := tasks[0].(map[string]any); x["execution_id"] != run["execution_id"] || x["task_id"] != work || x["title"] != "Repair" || x["status"] != "RUNNING" {
		t.Errorf("task: %v", x)
	}
	if l := p["sessions"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != m.sid("terminal").String() {
		t.Errorf("sessions: %v", l)
	}

	r := m.power("shutdown", []string{run["execution_id"].(string)}, 202)
	id := r["id"]
	if r["status"] != powerRequested || r["machine_name"] != "desk" || r["via"] != "api" || r["requested_by"] != "test admin" || len(r["tasks"].([]any)) != 1 {
		t.Errorf("request: %v", r)
	}
	if x := m.powerIs(id, powerRequested); x.ExecuteAt.Sub(x.RequestedAt) != powerDelay {
		t.Errorf("delay: %v", x.ExecuteAt.Sub(x.RequestedAt))
	}
	if x := items(e.get("/machines"))[0]["power"].(map[string]any); x["id"] != id {
		t.Errorf("machine: %v", x)
	}
	l := m.commandsOf("power")
	if len(l) != 1 || l[0]["action"] != "shutdown" || l[0]["delay_ms"].(float64) <= 20000 || l[0]["delay_ms"].(float64) > 30000 {
		t.Fatalf("command: %v", l)
	}
	if l := m.commandsOf("power"); len(l) != 0 {
		t.Errorf("the command came twice: %v", l)
	}
	m.ackPower(id, true, "", 204)
	m.ackPower(id, true, "", 204) // a repeat is harmless
	m.powerIs(id, powerCountdown)
	m.due(id, 0)
	m.beginPower(id, 200)
	m.powerIs(id, powerRunning)
	m.powerResult(id, true, "", 204)
	m.powerResult(id, true, "", 204)
	m.powerResult(id, false, "no", 409)
	m.powerIs(id, powerDone)
	if x := items(e.get("/machines"))[0]["power"]; x != nil {
		t.Errorf("machine afterwards: %v", x)
	}
	p = e.get(path + "/power")
	if l := p["recent"].([]any); p["active"] != nil || len(l) != 1 || l[0].(map[string]any)["status"] != powerDone || len(l[0].(map[string]any)["tasks"].([]any)) != 1 {
		t.Errorf("power afterwards: %v", p)
	}
	want := []string{"test admin (api)|machine.power|machine|REQUESTED|api", "desk (collector)|machine.power_result|machine|DONE|api"}
	if l := e.powerAudit(); strings.Join(l, "\n") != strings.Join(want, "\n") {
		t.Errorf("audit: %q", l)
	}
	var kept string
	if err := e.pool.QueryRow(t.Context(), `SELECT detail -> 'task_ids' ->> 0 FROM audit_log WHERE action = 'machine.power' AND target_id = $1`, m.id.String()).Scan(&kept); err != nil || kept != work {
		t.Errorf("tasks in the audit: %q %v", kept, err)
	}
}

func TestPowerRefused(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	refused := func(action, want string) {
		t.Helper()
		if got := message(m.power(action, nil, 409)); got != want {
			t.Errorf("%s: %q, want %q", action, got, want)
		}
	}
	reason := func(want string) {
		t.Helper()
		if p := e.get("/machines/" + m.id.String() + "/power"); p["reason"] != want || len(p["actions"].([]any)) != 0 {
			t.Errorf("power: %v, want %s", p, want)
		}
	}
	m.withPower(nil)
	refused("sleep", "Its collector is too old for this. Update it first.")
	reason("collector_outdated")
	m.withPower("nonsense")
	reason("collector_outdated")
	m.withPower(map[string]any{"actions": []string{}, "reason": "disabled"})
	refused("sleep", "The owner of this machine switched power actions off.")
	reason("disabled")
	m.withPower(map[string]any{"actions": []string{}, "reason": "unsupported"})
	refused("sleep", "This machine cannot do that.")
	reason("unsupported")
	m.withPower(map[string]any{"actions": []string{"sleep", "explode"}, "reason": ""})
	refused("shutdown", "This machine cannot do that.")
	m.power("explode", nil, 400)
	if p := e.get("/machines/" + m.id.String() + "/power"); len(p["actions"].([]any)) != 1 {
		t.Errorf("actions: %v", p["actions"])
	}
	m.withPower(allPower)
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 minute' WHERE hostname = 'desk'`)
	refused("sleep", "The machine is offline.")
	reason("offline")
	m.withPower(allPower)
	exec(t, e, `UPDATE machines SET health = health || '{"update": {"state": "running"}}' WHERE hostname = 'desk'`)
	refused("sleep", "An update is running already.")

	for _, id := range []string{ServerMachine.String(), uuid.NewString()} { // the virtual machine and none
		e.call(e.admin, "GET", "/machines/"+id+"/power", nil, 404)
		e.call(e.admin, "POST", "/machines/"+id+"/power", map[string]any{"action": "sleep", "execution_ids": []string{}}, 404)
	}
	e.call(e.admin, "POST", "/machines/"+m.id.String()+"/power", map[string]any{"action": "sleep"}, 400) // the person must have seen what runs
	if l := e.powerAudit(); len(l) != 0 || len(m.commandsOf("power")) != 0 {
		t.Errorf("something was recorded: %q", l)
	}
}

func TestPowerOnlyForPersons(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	path := "/machines/" + m.id.String() + "/power"
	body := map[string]any{"action": "sleep", "execution_ids": []string{}}
	mcp := e.token("mcp", &store.Inbox)
	for _, token := range []string{e.token("viewer", nil), m.token, mcp} {
		e.call(token, "POST", path, body, 403)
		e.call(token, "POST", path+"/"+uuid.NewString()+"/cancel", nil, 403)
	}
	e.call(e.token("viewer", nil), "GET", path, nil, 200)
	for _, tool := range []string{"get_power", "power_machine"} {
		e.call(mcp, "POST", "/mcp/call", map[string]any{"tool": tool, "arguments": map[string]any{"machine_id": m.id, "action": "sleep", "execution_ids": []string{}}}, 400)
	}

	e.s.cfg.NoLogin = true
	t.Cleanup(func() { e.s.cfg.NoLogin = false })
	do := func(path, site string, want int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", e.url+"/api/v1"+path, strings.NewReader(string(b)))
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s from %q: %d, want %d", path, site, res.StatusCode, want)
		}
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return out
	}
	if got := message(do(path, "", 403)); got != "Only a person switches a machine off or puts it to sleep. Use the app, the assistant, Telegram or an admin token." {
		t.Errorf("message: %q", got)
	}
	do(path, "none", 403)
	do(path, "cross-site", 401)
	if l := e.powerAudit(); len(l) != 0 {
		t.Errorf("a refused call left something: %q", l)
	}
	r := do(path, "same-origin", 202)
	if r["via"] != "web" || r["requested_by"] != "Local user" {
		t.Errorf("request: %v", r)
	}
	cancel := path + "/" + r["id"].(string) + "/cancel"
	do(cancel, "", 403)
	do(cancel, "same-origin", 200)
	m.powerIs(r["id"], powerCancelled)
}

func TestPowerRunsChanged(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	e.task(m, "First", true)
	first := m.next()["execution_id"].(string)
	e.task(m, "Second", true)
	second := m.next()["execution_id"].(string)
	r := m.power("restart", []string{first}, 409)
	if r["error"].(map[string]any)["code"] != "power_runs_changed" || message(r) != "Other tasks run on this machine now. Look again and confirm once more." {
		t.Errorf("answer: %v", r)
	}
	m.power("restart", []string{first, second, uuid.NewString()}, 202) // one that ended meanwhile is fine
	if got := message(m.power("sleep", []string{first, second}, 409)); got != "Another power action is on its way for this machine." {
		t.Errorf("a second request: %q", got)
	}
	e.powerMachine("other").power("sleep", nil, 202) // each machine for itself
}

func TestPowerCancel(t *testing.T) {
	e := newEnv(t)
	m, other := e.powerMachine("desk"), e.powerMachine("other")
	id := m.power("sleep", nil, 202)["id"].(string)
	other.cancelPower(id, 404)
	if r := m.cancelPower(id, 200); r["status"] != powerCancelled {
		t.Errorf("cancel: %v", r)
	}
	if l := m.commandsOf("power"); len(l) != 0 {
		t.Errorf("a cancelled request went out: %v", l)
	}
	if got := message(m.cancelPower(id, 409)); got != "This power action is over." {
		t.Errorf("again: %q", got)
	}

	id = m.countdown("shutdown")
	m.due(id, 0)
	m.cancelPower(id, 200)
	m.ackPower(id, true, "", 204) // a repeat of the answer does not open it again
	m.beginPower(id, 409)
	m.powerResult(id, false, "The time for this action was over, so nothing was done.", 204)
	m.powerResult(id, true, "", 409)
	m.powerIs(id, powerCancelled)

	id = m.countdown("shutdown")
	m.due(id, 0)
	m.beginPower(id, 200)
	if got := message(m.cancelPower(id, 409)); got != "It is too late to cancel." {
		t.Errorf("too late: %q", got)
	}
	m.powerIs(id, powerRunning)
	m.powerResult(id, false, "The system refused the command: no", 204)
	if r := m.powerIs(id, powerFailed); deref(r.Error) != "The system refused the command: no" {
		t.Errorf("error: %v", deref(r.Error))
	}
	m.cancelPower(uuid.NewString(), 404)
}

// Whoever comes first wins, and never both.
func TestPowerCancelAgainstBegin(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	for range 15 {
		id := uuid.MustParse(m.countdown("sleep"))
		m.due(id.String(), 0)
		var wg sync.WaitGroup
		var began, cancelled bool
		wg.Go(func() {
			req, _ := http.NewRequest("POST", e.url+"/api/v1/collector/power/"+id.String()+"/begin", nil)
			req.Header.Set("Authorization", "Bearer "+m.token)
			if res, err := http.DefaultClient.Do(req); err == nil {
				res.Body.Close()
				began = res.StatusCode == 200
			}
		})
		wg.Go(func() {
			_, err := e.s.cancelPower(t.Context(), m.id, id, "X", viaWeb)
			cancelled = err == nil
		})
		wg.Wait()
		if began == cancelled {
			t.Fatalf("began %v, cancelled %v", began, cancelled)
		}
		if began {
			m.powerResult(id.String(), true, "", 204)
		}
	}
}

func TestPowerBegin(t *testing.T) {
	e := newEnv(t)
	m, other := e.powerMachine("desk"), e.powerMachine("other")
	id := m.power("sleep", nil, 202)["id"].(string)
	m.due(id, 0)
	m.beginPower(id, 409) // it did not take the command
	m.ackPower(id, true, "", 204)
	m.powerIs(id, powerRequested) // an answer to what was never sent
	if l := m.commandsOf("power"); len(l) != 0 {
		t.Errorf("handed out after its time: %v", l)
	}
	m.cancelPower(id, 200)

	id = m.countdown("sleep")
	// Another machine has no say in it.
	other.ackPower(id, false, "no", 404)
	other.beginPower(id, 404)
	other.powerResult(id, true, "", 404)
	e.call(e.admin, "POST", "/collector/power/"+id+"/begin", nil, 403)
	m.beginPower(uuid.NewString(), 404)

	m.beginPower(id, 409) // half a minute too early
	m.powerResult(id, true, "", 409)
	m.powerIs(id, powerCountdown)
	m.due(id, -16)
	m.beginPower(id, 409) // too late, also when no worker looked yet
	m.powerIs(id, powerCountdown)
	m.due(id, -14)
	m.beginPower(id, 200)
	m.beginPower(id, 409) // once
	m.powerResult(id, true, "", 204)

	// The machine refuses at once, or finds out in the countdown.
	id = m.power("restart", nil, 202)["id"].(string)
	m.commandsOf("power")
	m.ackPower(id, false, "power actions are off", 204)
	if r := m.powerIs(id, powerFailed); deref(r.Error) != "power actions are off" {
		t.Errorf("error: %v", deref(r.Error))
	}
	id = m.countdown("restart")
	m.powerResult(id, false, "macOS did\x00 not allow it.", 204)
	if r := m.powerIs(id, powerFailed); deref(r.Error) != "macOS did not allow it." {
		t.Errorf("error: %v", deref(r.Error))
	}
	m.due(id, 0)
	m.beginPower(id, 409)
}

func TestPowerExpires(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	id := m.power("shutdown", nil, 202)["id"].(string) // nobody fetches it
	m.due(id, -14)
	e.settlePower()
	m.powerIs(id, powerRequested)
	m.due(id, -16)
	e.settlePower()
	e.settlePower()
	m.powerIs(id, powerExpired)

	id = m.countdown("shutdown")
	m.due(id, -16)
	next := m.power("sleep", nil, 202)["id"].(string) // it does not wait for the worker
	m.powerIs(id, powerExpired)
	m.ackPower(id, true, "", 204)
	m.beginPower(id, 409)

	// The server starts again: what it took before is over, even within its time.
	exec(t, e, `UPDATE power_requests SET server_process = gen_random_uuid() WHERE id = '`+next+`'`)
	if l := m.commandsOf("power"); len(l) != 0 {
		t.Errorf("a request from before the start of the server went out: %v", l)
	}
	e.settlePower()
	m.powerIs(next, powerExpired)
	id = m.countdown("shutdown")
	m.due(id, 0)
	exec(t, e, `UPDATE power_requests SET server_process = gen_random_uuid() WHERE id = '`+id+`'`)
	m.beginPower(id, 409)
	e.settlePower()

	// The collector starts again.
	other := e.powerMachine("other")
	theirs := other.power("sleep", nil, 202)["id"]
	id = m.power("shutdown", nil, 202)["id"].(string)
	e.call(m.token, "POST", "/collector/register", map[string]any{"machine_id": m.id, "hostname": "desk", "os": "darwin", "arch": "arm64", "version": "test"}, 200)
	m.powerIs(id, powerExpired)
	if l := m.commandsOf("power"); len(l) != 0 {
		t.Errorf("an old request reached the new collector: %v", l)
	}
	other.powerIs(theirs, powerRequested)

	// No result: nobody knows, until the machine says it after all.
	id = m.countdown("restart")
	m.due(id, 0)
	m.beginPower(id, 200)
	e.settlePower()
	m.powerIs(id, powerRunning)
	exec(t, e, `UPDATE power_requests SET begun_at = now() - interval '3 minutes' WHERE id = '`+id+`'`)
	e.settlePower()
	m.powerIs(id, powerUnknown)
	m.powerResult(id, true, "", 204)
	m.powerIs(id, powerDone)
	want := "Mission Control|machine.power_result|machine|UNKNOWN|api\ndesk (collector)|machine.power_result|machine|DONE|api"
	if l := strings.Join(e.powerAudit(), "\n"); !strings.HasSuffix(l, want) || strings.Count(l, "|EXPIRED|") != 5 {
		t.Errorf("audit: %s", l)
	}
}

func TestPowerHoldsNewRuns(t *testing.T) {
	e := newEnv(t)
	m, other := e.powerMachine("desk"), e.powerMachine("other")
	id := m.power("shutdown", nil, 202)["id"].(string)
	e.task(m, "Waits", true)
	e.task(other, "Runs", true)
	if other.next() == nil {
		t.Error("another machine waits too")
	}
	if l := m.commandsOf("run"); len(l) != 0 {
		t.Fatalf("a run on the way down: %v", l) // this poll took the power command
	}
	m.ackPower(id, true, "", 204)
	none := func(when string) {
		t.Helper()
		if l := m.commands(); len(l) != 0 {
			t.Fatalf("%s: %v", when, l)
		}
	}
	none("in the countdown")
	m.due(id, 0)
	m.beginPower(id, 200)
	none("while it goes down")
	m.powerResult(id, true, "", 204)
	none("right after it")
	exec(t, e, `UPDATE power_requests SET resolved_at = now() - interval '61 seconds' WHERE id = '`+id+`'`)
	if m.next() == nil {
		t.Error("the run never starts")
	}

	seen := []string{}
	for _, x := range e.get("/machines/" + m.id.String() + "/power")["tasks"].([]any) {
		seen = append(seen, x.(map[string]any)["execution_id"].(string))
	}
	id = m.power("sleep", seen, 202)["id"].(string)
	e.task(m, "Waits again", true)
	if l := m.commands(); len(l) != 1 || l[0]["type"] != "power" {
		t.Errorf("commands: %v", l)
	}
	none("before the cancellation")
	m.cancelPower(id, 200)
	if m.next() == nil {
		t.Error("the run does not start after the cancellation")
	}
}

// A run is either seen by the request or not handed out.
func TestPowerAgainstClaim(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	for i := range 12 {
		e.task(m, fmt.Sprint("Work ", i), true)
		var wg sync.WaitGroup
		var err1, err2 error
		var claimed bool
		wg.Go(func() {
			_, spec, err := e.s.claim(t.Context(), m.id)
			claimed, err2 = spec != nil, err
		})
		wg.Go(func() { _, err1 = e.s.requestPower(t.Context(), m.id, "sleep", nil, "X", viaWeb, nil) })
		wg.Wait()
		if err2 != nil || claimed == (err1 == nil) || err1 != nil && status(err1) != 409 {
			t.Fatalf("claimed %v (%v), request: %v", claimed, err2, err1)
		}
		exec(t, e, `UPDATE power_requests SET status = 'CANCELLED', resolved_at = now() WHERE status = 'REQUESTED'`)
		exec(t, e, `UPDATE executions SET status = 'CANCELLED', ended_at = now()`)
	}

	// Only one of several requests at once, and only one poll gets it.
	var wg sync.WaitGroup
	var mu sync.Mutex
	made, given := 0, 0
	for range 6 {
		wg.Go(func() {
			if _, err := e.s.requestPower(t.Context(), m.id, "sleep", nil, "X", viaWeb, nil); err == nil {
				mu.Lock()
				made++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for range 6 {
		wg.Go(func() {
			if c, err := e.s.powerCommand(t.Context(), m.id); err == nil && c != nil {
				mu.Lock()
				given++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if made != 1 || given != 1 {
		t.Errorf("%d requests, handed out %d times", made, given)
	}
}

func TestAssistantPower(t *testing.T) {
	e := newEnv(t)
	m, other := e.powerMachine("desk"), e.powerMachine("other")
	e.task(m, "Repair", true)
	run := m.next()
	m.begin(run)
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Hello", "machine_id": m.id}, 201)
	talk := m.next()
	m.begin(talk)
	call := func(want int, tool string, args map[string]any) map[string]any {
		t.Helper()
		x := e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": talk["execution_id"], "tool": tool, "arguments": args}, want)
		if want != 200 {
			return x
		}
		return x["result"].(map[string]any)
	}
	p := call(200, "get_power", map[string]any{"machine_id": m.id})
	if p["this_conversation_runs_there"] != true || len(p["tasks"].([]any)) != 2 || p["machine_name"] != "desk" || len(p["actions"].([]any)) != 3 {
		t.Errorf("get_power: %v", p)
	}
	if p := call(200, "get_power", map[string]any{"machine_id": other.id}); p["this_conversation_runs_there"] != false {
		t.Errorf("get_power of the other machine: %v", p)
	}
	call(400, "get_power", nil)
	call(400, "get_power", map[string]any{"machine_id": uuid.New()})

	x := uuid.MustParse(talk["execution_id"].(string))
	ask := func(tool string, input map[string]any, decision string) uuid.UUID {
		t.Helper()
		ap, exp := uuid.New(), time.Now().Add(time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: talk["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: tool, Action: tool, Input: input, Decidable: true, ExpiresAt: &exp}}))
		if decision != "" {
			e.call(e.admin, "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": decision}, 200)
		}
		return ap
	}
	const tool = "mcp__mission-control__power_machine"
	args := func(on *machine, action string, runs ...any) map[string]any {
		return map[string]any{"machine_id": on.id.String(), "action": action, "execution_ids": append([]any{}, runs...)}
	}
	work, own := run["execution_id"], talk["execution_id"]
	want := args(m, "sleep", work, own)
	call(403, "power_machine", want)
	ask(tool, want, "")
	ask(tool, want, "reject")
	ask(tool, args(m, "wake", work, own), "approve") // another action
	ask(tool, args(other, "sleep", work, own), "approve")
	ask(tool, args(m, "sleep", own), "approve") // the person did not see the other run
	ask(tool, args(m, "sleep", work, own, uuid.NewString()), "approve")
	ask(tool, map[string]any{"machine_id": m.id.String(), "action": "sleep"}, "approve")
	ask(tool, nil, "approve")
	ask("mcp__mission-control__get_power", want, "approve")
	ask("mcp__mission-control__not_power_machine", want, "approve")
	old := ask(tool, want, "approve")
	exec(t, e, `UPDATE approvals SET resolved_at = now() - interval '61 seconds' WHERE id = '`+old.String()+`'`)
	if r := call(403, "power_machine", want); r["error"].(map[string]any)["code"] != "not_approved" {
		t.Errorf("without a yes: %v", r)
	}
	call(400, "power_machine", map[string]any{"machine_id": m.id, "action": "sleep"})
	if l := e.powerAudit(); len(l) != 0 {
		t.Fatalf("something happened without a yes: %q", l)
	}

	yes := ask(tool, args(m, "sleep", own, work), "approve") // in another order
	r := call(200, "power_machine", want)
	q := r["request"].(map[string]any)
	if r["status"] != powerRequested || q["via"] != "assistant" || q["requested_by"] != "test admin" || len(q["tasks"].([]any)) != 2 || !strings.Contains(r["what"].(string), "This conversation runs on it") {
		t.Errorf("result: %v", r)
	}
	var used, logged uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT approval_id, (SELECT (detail ->> 'approval_id')::uuid FROM audit_log WHERE action = 'machine.power') FROM power_requests WHERE id = $1`, q["id"]).Scan(&used, &logged); err != nil || used != yes || logged != yes {
		t.Errorf("approval %v, in the audit %v, %v", used, logged, err)
	}
	m.cancelPower(q["id"], 200)
	call(403, "power_machine", want) // used
	if _, err := e.s.requestPower(t.Context(), m.id, "sleep", []uuid.UUID{uuid.MustParse(work.(string)), x}, "X", viaAssistant, &yes); status(err) != 403 {
		t.Errorf("the same yes twice: %v", err)
	}

	for _, action := range []string{"shutdown", "restart"} {
		want := args(m, action, work, own)
		ask(tool, want, "approve")
		call(403, "power_machine", args(other, action, work, own))
		q := call(200, "power_machine", want)["request"].(map[string]any)
		if q["action"] != action || q["via"] != "assistant" || q["machine_id"] != m.id.String() {
			t.Errorf("%s: %v", action, q)
		}
		if l := m.commandsOf("power"); len(l) != 1 || l[0]["action"] != action {
			t.Errorf("command for %s: %v", action, l)
		}
		m.cancelPower(q["id"], 200)
		call(403, "power_machine", want)
	}

	// The run of the conversation does not need to be in the list: the person talks in it.
	ask(tool, args(m, "sleep", work), "approve")
	call(200, "power_machine", args(m, "sleep", work))
	m.cancelPower(e.get("/machines/" + m.id.String() + "/power")["active"].(map[string]any)["id"], 200)
	// A run that nobody named stops it.
	ask(tool, args(m, "sleep", own), "approve")
	if r := call(409, "power_machine", args(m, "sleep", own)); r["error"].(map[string]any)["code"] != "power_runs_changed" {
		t.Errorf("an unknown run: %v", r)
	}
}

const updateRuns = "An update is running already."

func TestPowerAgainstUpdate(t *testing.T) {
	e := newEnv(t)
	m, other := e.powerMachine("desk"), e.powerMachine("other")
	m.source(uuid.New(), time.Hour, nil)
	update := func() error { return e.s.startUpdate(t.Context(), uuid.Nil, nil) }

	// No update while a power action is open, in each of its states.
	id := m.power("restart", nil, 202)["id"].(string)
	refused := func(when string) {
		t.Helper()
		if got := message(e.call(e.admin, "POST", "/app/update", map[string]any{}, 409)); got != "Another power action is on its way for this machine." {
			t.Errorf("%s: %q", when, got)
		}
	}
	refused("requested")
	m.commandsOf("power")
	m.ackPower(id, true, "", 204)
	refused("countdown")
	m.due(id, 0)
	m.beginPower(id, 200)
	refused("running")
	m.powerResult(id, false, "no", 204)
	if e.s.updating.has(m.id) {
		t.Fatal("a refused update left its note")
	}

	// No power action while an update waits for its answer. The last heartbeat knows nothing of it.
	other.power("sleep", nil, 202) // another machine does not matter
	done := make(chan error, 1)
	go func() { done <- update() }()
	for i := 0; !e.s.updating.has(m.id); i++ {
		if i > 500 {
			t.Fatal("the update does not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := message(m.power("sleep", nil, 409)); got != updateRuns {
		t.Errorf("power during an update: %q", got)
	}
	m.installs(map[string]any{"accepted": false, "reason": "not now"})
	if err := <-done; status(err) != 409 {
		t.Errorf("update: %v", err)
	}

	// The last guard: whatever got past the others, there is no yes during an update.
	id = m.countdown("shutdown")
	m.due(id, 0)
	begin := func(want int) string {
		t.Helper()
		return message(e.call(m.token, "POST", "/collector/power/"+id+"/begin", nil, want))
	}
	if e.s.updating.open(m.id, nil) == nil {
		t.Fatal("an update is noted already")
	}
	if got := begin(409); got != updateRuns {
		t.Errorf("begin with a waiting update: %q", got)
	}
	e.s.updating.close(m.id)
	m.source(uuid.New(), time.Hour, map[string]any{"state": "running"})
	begin(409)
	m.powerIs(id, powerCountdown)
	m.source(uuid.New(), time.Hour, map[string]any{"state": "done"})
	begin(200)
}

// At the same moment exactly one of the two begins.
func TestPowerAndUpdateAtOnce(t *testing.T) {
	e := newEnv(t)
	m := e.powerMachine("desk")
	for range 25 {
		var wg sync.WaitGroup
		var x *updateRequest
		var err1, err2 error
		wg.Go(func() { x, err1 = e.s.openUpdate(t.Context(), m.id, nil) })
		wg.Go(func() { _, err2 = e.s.requestPower(t.Context(), m.id, "sleep", nil, "X", viaWeb, nil) })
		wg.Wait()
		if (err1 == nil) == (err2 == nil) || (x != nil) != (err1 == nil) {
			t.Fatalf("update: %v, power: %v", err1, err2)
		}
		if lost := first(errText(err1), errText(err2)); !strings.HasPrefix(lost, "conflict: ") {
			t.Fatalf("the one that lost: %s", lost)
		}
		if x != nil {
			e.s.updating.close(m.id)
		}
		exec(t, e, `UPDATE power_requests SET status = 'CANCELLED', resolved_at = now() WHERE status = 'REQUESTED'`)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
