package server

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	kb "missioncontrol/internal/knowledge"
)

const tidyMark = "marzipan" // a word of the documents, to find what is left of them

func tidyPlan(ops ...any) string {
	b, _ := json.Marshal(obj{"summary": "Two notes are one", "source": obj{"title": "Notes", "about": "Everything on deploys", "group": "Ops"}, "operations": ops,
		"documents": []any{obj{"path": "deploy.md", "title": "Deploy", "about": "How to deploy", "group": ""}}})
	return "Here is the plan:\n```json\n" + string(b) + "\n```"
}

var mergePlan = tidyPlan(obj{"kind": "merge", "from": []string{"a.md", "b.md"}, "to": []any{obj{"path": "deploy.md", "title": "Deploy"}}, "why": "Same subject"})

func tidyShop(t *testing.T) (e *env, d *disk, ws, app string) {
	return shop(t, map[string]string{"/work/app/docs/a.md": "# A\nPush the " + tidyMark + ".\n", "/work/app/docs/b.md": "# B\nThen wait.\n", "/work/app/docs/c.md": "# C\nOther.\n",
		"/work/app/docs/key.md": "The key is " + awsKey, "/work/app/docs/.env": "A=1", "/work/app/docs/plan.pdf": "%PDF"}, []any{}, []any{obj{"path": "docs", "about": "Docs"}})
}

func (d *disk) prepare(app string) string {
	d.e.t.Helper()
	return d.e.call(d.e.admin, "POST", "/knowledge/tidy", obj{"target": obj{"kind": "project", "id": app}, "path": "docs", "note": "Keep it short", "language": "en", "provider": "fake"}, 201)["id"].(string)
}

// propose goes as far as the answer of the AI.
func (d *disk) propose(id, answer string) (spec, tidy obj) {
	d.e.t.Helper()
	d.e.call(d.e.admin, "POST", "/knowledge/tidy/"+id+"/start", nil, 200)
	spec = d.run()
	d.begin(spec)
	d.finish(spec, answer)
	if err := d.e.s.settleTidies(d.e.t.Context()); err != nil {
		d.e.t.Fatal(err)
	}
	return spec, d.e.get("/knowledge/tidy/" + id)
}

// leftovers names the tables that still hold words of the documents.
func (e *env) leftovers() (out []string) {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
	if err != nil {
		e.t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		tables = append(tables, n)
	}
	for _, n := range tables {
		if e.sql(`SELECT count(*) FROM `+n+` x WHERE x::text LIKE '%`+tidyMark+`%'`) != "0" {
			out = append(out, n)
		}
	}
	// bytea is shown as hex
	if e.sql(`SELECT count(*) FROM knowledge_tidies WHERE position('`+tidyMark+`'::bytea IN coalesce(texts, '')) > 0 OR change IS NOT NULL`) != "0" {
		out = append(out, "texts")
	}
	return out
}

func TestTidyWholeLife(t *testing.T) {
	e, d, ws, app := tidyShop(t)
	before := d.all()
	id := d.prepare(app)
	x := e.get("/knowledge/tidy/" + id)
	if x["status"] != "PREPARED" || len(x["files"].([]any)) != 3 || len(x["excluded"].([]any)) < 3 || x["task_id"] != nil {
		t.Fatalf("prepared: %v", x)
	}
	if e.sql(`SELECT count(*) FROM executions`) != "0" {
		t.Fatal("something was sent before the person agreed")
	}
	e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/apply", obj{"digest": ""}, 409)

	spec, x := d.propose(id, mergePlan)
	prompt := spec["prompt"].(string)
	if spec["isolated"] != true || spec["assistant"] != true || spec["instructions"] != nil && spec["instructions"] != "" || spec["add_dirs"] != nil {
		t.Errorf("the run has more than the question: %v", spec)
	}
	if !strings.Contains(prompt, tidyMark) || !strings.Contains(prompt, "Keep it short") || strings.Contains(prompt, awsKey) || strings.Contains(prompt, "A=1") {
		t.Errorf("prompt: %s", prompt)
	}
	p, _ := x["proposal"].(obj)
	if x["status"] != "READY" || p == nil || p["summary"] != "Two notes are one" || len(p["operations"].([]any)) != 1 || len(p["changes"].([]any)) != 4 {
		t.Fatalf("proposal: %v", x)
	}
	if b, _ := json.Marshal(p["changes"]); !strings.Contains(string(b), tidyMark) {
		t.Errorf("the person sees no text: %s", b)
	}
	if !maps.Equal(before, d.all()) {
		t.Fatal("a proposal wrote something")
	}

	// The run is nowhere among the work, and its records have no documents.
	for _, at := range []string{"/tasks", "/assistant/conversations", "/inbox"} {
		if b, _ := json.Marshal(e.get(at)); strings.Contains(string(b), x["task_id"].(string)) {
			t.Errorf("%s shows it: %s", at, b)
		}
	}
	session := e.sql(`SELECT session_id FROM executions WHERE task_id = $1::uuid`, x["task_id"])
	for _, at := range []string{"/graph", "/events", "/graph?session_id=" + session, "/events?session_id=" + session, "/events?task_id=" + x["task_id"].(string)} {
		if b, _ := json.Marshal(e.get(at)); strings.Contains(string(b), session) || strings.Contains(string(b), x["task_id"].(string)) {
			t.Errorf("%s shows it: %s", at, b)
		}
	}
	// No other task takes the session over, because it would go on with tools.
	other := e.call(e.admin, "POST", "/tasks", obj{"title": "Other", "workspace_id": e.sql(`SELECT workspace_id FROM sessions WHERE id = $1::uuid`, session)}, 201)["id"].(string)
	e.call(e.admin, "POST", "/tasks/"+other+"/sessions", obj{"session_id": session}, 400)
	e.call(e.admin, "POST", "/tasks/"+x["task_id"].(string)+"/messages", obj{"text": "Go on"}, 409)
	for _, n := range e.leftovers() {
		if n != "knowledge_tidies" && n != "texts" { // the proposal needs them until it is over
			t.Errorf("%s still holds the documents", n)
		}
	}

	apply := "/knowledge/tidy/" + id + "/apply"
	if y := e.call(e.admin, "POST", apply, obj{"digest": "other"}, 409); y["error"].(obj)["code"] != "changed" {
		t.Errorf("another proposal: %v", y)
	}
	d.set(func() { d.files["/work/app/docs/b.md"] = "# B\nEdited.\n" })
	if y := e.call(e.admin, "POST", apply, obj{"digest": x["digest"]}, 409); y["error"].(obj)["code"] != "changed" || d.count(kb.OpApply) != 0 {
		t.Errorf("a file changed since: %v", y)
	}
	d.set(func() { d.files["/work/app/docs/b.md"] = before["/work/app/docs/b.md"] })
	y := e.call(e.admin, "POST", apply, obj{"digest": x["digest"]}, 200)
	if y["status"] != "APPLIED" || y["change_id"] == nil {
		t.Fatalf("applied: %v", y)
	}
	now := d.all()
	if _, ok := now["/work/app/docs/a.md"]; ok || !strings.Contains(now["/work/app/docs/deploy.md"], tidyMark) || !strings.Contains(now["/work/app/docs/deploy.md"], "Then wait.") || !strings.Contains(now["/work/app/docs/INDEX.md"], "deploy.md") ||
		now["/work/app/docs/key.md"] != before["/work/app/docs/key.md"] {
		t.Errorf("files: %v", now)
	}
	if s := e.sources(app)[0]; s["title"] != "Notes" || s["about"] != "Everything on deploys" || s["path"] != "docs" {
		t.Errorf("source: %v", s)
	}
	if l := e.leftovers(); len(l) != 0 {
		t.Errorf("these still hold the documents: %v", l)
	}
	e.call(e.admin, "POST", apply, obj{"digest": x["digest"]}, 409)

	c := items(e.get("/knowledge/changes?workspace_id=" + ws))[0]
	if c["kind"] != "tidy" || c["id"] != y["change_id"] {
		t.Errorf("change: %v", c)
	}
	e.call(e.admin, "POST", "/knowledge/changes/"+c["id"].(string)+"/undo", nil, 200)
	if !maps.Equal(before, d.all()) || e.get("/knowledge/tidy/" + id)["status"] != "UNDONE" || e.sources(app)[0]["about"] != "Docs" {
		t.Errorf("undo: %v %v", d.all(), e.sources(app))
	}
	if len(items(e.get("/knowledge/tidy?workspace_id="+ws))) != 1 {
		t.Error("it is not in the list")
	}
}

func TestTidyRefusesBadAnswers(t *testing.T) {
	e, d, _, app := tidyShop(t)
	before := d.all()
	for name, answer := range map[string]string{
		"no plan":       "Sorry, I cannot do that.",
		"cut off":       mergePlan[:len(mergePlan)-40],
		"outside":       tidyPlan(obj{"kind": "move", "from": []string{"a.md"}, "to": []any{obj{"path": "../../evil.md"}}, "why": ""}),
		"hidden":        tidyPlan(obj{"kind": "move", "from": []string{"a.md"}, "to": []any{obj{"path": ".ssh/x.md"}}, "why": ""}),
		"another file":  tidyPlan(obj{"kind": "move", "from": []string{"key.md"}, "to": []any{obj{"path": "k.md"}}, "why": ""}),
		"over a file":   tidyPlan(obj{"kind": "move", "from": []string{"a.md"}, "to": []any{obj{"path": "c.md"}}, "why": ""}),
		"unknown":       tidyPlan(obj{"kind": "delete", "from": []string{"a.md"}, "to": []any{}, "why": ""}),
		"part of a doc": tidyPlan(obj{"kind": "split", "from": []string{"a.md"}, "to": []any{obj{"path": "a1.md", "lines": []int{1, 1}}, obj{"path": "a2.md", "lines": []int{99, 120}}}, "why": ""}),
	} {
		id := d.prepare(app)
		_, x := d.propose(id, answer)
		if x["status"] != "FAILED" || x["error"] == nil || x["proposal"] != nil {
			t.Errorf("%s: %v", name, x)
		}
		e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/apply", obj{"digest": x["digest"]}, 409)
	}
	if !maps.Equal(before, d.all()) || d.count(kb.OpApply) != 0 {
		t.Error("something was written")
	}
	if l := e.leftovers(); len(l) != 0 {
		t.Errorf("these still hold the documents: %v", l)
	}

	// A run that fails.
	id := d.prepare(app)
	e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/start", nil, 200)
	s := d.run()
	d.begin(s)
	ex := uuid.MustParse(s["execution_id"].(string))
	d.send(d.event(ev{typ: event.ExecutionUpdated, session: s["external_session_id"].(string), exec: &ex, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusFailed, Reason: "limit reached"}}))
	if err := e.s.settleTidies(t.Context()); err != nil {
		t.Fatal(err)
	}
	if x := e.get("/knowledge/tidy/" + id); x["status"] != "FAILED" || !strings.Contains(x["error"].(string), "limit reached") {
		t.Errorf("failed run: %v", x)
	}
	if b, _ := json.Marshal(e.get("/inbox")); strings.Contains(string(b), s["task_id"].(string)) {
		t.Errorf("the inbox shows a run that nobody started: %s", b)
	}
}

func TestTidyRestartDiscardAndExpiry(t *testing.T) {
	e, d, ws, app := tidyShop(t)

	// The server stopped after RUNNING was written and before the run was there.
	id := d.prepare(app)
	exec(t, e, `UPDATE knowledge_tidies SET status = 'RUNNING', updated_at = now() - interval '5 minutes'`)
	if err := e.s.settleKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := e.get("/knowledge/tidy/" + id)["status"]; s != "PREPARED" {
		t.Fatalf("status: %v", s)
	}

	// Another process of the server takes over the answer: nothing is kept in memory.
	e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/start", nil, 200)
	e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/start", nil, 409) // once
	s := d.run()
	d.begin(s)
	if err := e.s.settleKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := e.get("/knowledge/tidy/" + id)["status"]; s != "RUNNING" {
		t.Fatalf("status: %v", s)
	}
	d.finish(s, mergePlan)
	next := New(t.Context(), e.s.cfg, e.pool, e.in, e.s.hub, e.s.log, 1)
	if err := next.settleKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := e.get("/knowledge/tidy/" + id)["status"]; s != "READY" {
		t.Fatalf("status: %v", s)
	}

	// It is not kept for ever.
	exec(t, e, `UPDATE knowledge_tidies SET updated_at = now() - interval '2 days'`)
	if err := e.s.cleanKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if x := e.get("/knowledge/tidy/" + id); x["status"] != "DISCARDED" || x["proposal"] != nil {
		t.Errorf("after a day: %v", x)
	}

	// Discarding stops the run.
	id = d.prepare(app)
	e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/start", nil, 200)
	s = d.run()
	d.begin(s)
	if x := e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/discard", nil, 200); x["status"] != "DISCARDED" {
		t.Errorf("discard: %v", x)
	}
	if e.sql(`SELECT cancel_requested_at IS NOT NULL FROM executions WHERE id = $1::uuid`, s["execution_id"]) != "true" {
		t.Error("the run goes on")
	}
	d.finish(s, mergePlan) // too late
	if err := e.s.cleanKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if x := e.get("/knowledge/tidy/" + id); x["status"] != "DISCARDED" || x["proposal"] != nil {
		t.Errorf("a late answer: %v", x)
	}
	if l := e.leftovers(); len(l) != 0 {
		t.Errorf("these still hold the documents: %v", l)
	}
	e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/discard", nil, 409)

	// What cannot be prepared.
	in := obj{"target": obj{"kind": "project", "id": app}, "path": "docs", "provider": "fake"}
	for name, more := range map[string]obj{"not a source": {"path": "src"}, "language": {"language": "xx"}, "target": {"target": obj{"kind": "workspace", "id": uuid.NewString()}}, "of the workspace": {"target": obj{"kind": "workspace", "id": ws}}} {
		x := maps.Clone(in)
		maps.Copy(x, more)
		if out := e.call(e.admin, "POST", "/knowledge/tidy", x, 400); out["error"] == nil {
			t.Errorf("%s: %v", name, out)
		}
	}
	d.set(func() { d.files = map[string]string{"/work/app/docs/plan.pdf": "%PDF"} })
	e.call(e.admin, "POST", "/knowledge/tidy", in, 409)
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 day'`)
	if x := e.call(e.admin, "POST", "/knowledge/tidy", in, 409); x["error"].(obj)["code"] != "offline" {
		t.Errorf("offline: %v", x)
	}
}

// With AMC_LOGIN=off every program of the computer is let in, also an agent. The steps that
// send documents away or write a proposal need the page.
func TestTidyNeedsAPerson(t *testing.T) {
	e, d, _, app := tidyShop(t)
	id := d.prepare(app)
	e.s.cfg.NoLogin = true
	t.Cleanup(func() { e.s.cfg.NoLogin = false })
	for _, step := range []string{"start", "apply"} {
		req, _ := http.NewRequest("POST", e.url+"/api/v1/knowledge/tidy/"+id+"/"+step, strings.NewReader("{}"))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("%s: a program was let in: %d", step, res.StatusCode)
		}
	}
	if x := e.get("/knowledge/tidy/" + id); x["status"] != "PREPARED" {
		t.Errorf("status: %v", x["status"])
	}
}

// Two proposals at once leave the conversations their places.
func TestTidyLeavesRoomForTheAssistant(t *testing.T) {
	e, d, _, app := tidyShop(t)
	start := func() {
		t.Helper()
		e.call(e.admin, "POST", "/knowledge/tidy/"+d.prepare(app)+"/start", nil, 200)
	}
	start()
	first := d.run()
	d.begin(first)
	start() // waits for the first
	for range 2 {
		e.call(e.admin, "POST", "/assistant/conversations", obj{"text": "Hello"}, 201)
		s := d.run()
		if s["isolated"] == true {
			t.Fatal("a second proposal runs beside the first")
		}
		d.begin(s)
	}
	d.finish(first, mergePlan)
	if s := d.run(); s["isolated"] != true {
		t.Errorf("the second proposal should run now: %v", s)
	}
}

// The machine wrote nothing that we know of: the proposal ends, and does not stay for good.
func TestTidyWithoutAnswer(t *testing.T) {
	old := askTime[kb.OpApply]
	askTime[kb.OpApply] = 700 * time.Millisecond
	t.Cleanup(func() { askTime[kb.OpApply] = old })
	e, d, _, app := tidyShop(t)
	before := d.all()
	failed := func() string {
		t.Helper()
		id := d.prepare(app)
		_, x := d.propose(id, mergePlan)
		d.set(func() { d.mute[kb.OpApply] = true })
		if y := e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/apply", obj{"digest": x["digest"]}, 200); y["status"] != "READY" || y["change_id"] == nil || y["unsure"] != false {
			t.Fatalf("applying: %v", y)
		}
		e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/discard", nil, 409) // not in the middle
		exec(t, e, `UPDATE knowledge_changes SET created_at = now() - interval '2 hours' WHERE status = 'APPLYING'`)
		if err := e.s.settleKnowledge(t.Context()); err != nil {
			t.Fatal(err)
		}
		e.until("it is given up", func() bool { return e.get("/knowledge/tidy/" + id)["status"] == "FAILED" })
		if y := e.get("/knowledge/tidy/" + id); y["unsure"] != true || y["error"] == nil {
			t.Errorf("given up: %v", y)
		}
		return id
	}
	id := failed()
	change := e.get("/knowledge/tidy/" + id)["change_id"].(string)
	e.call(e.admin, "POST", "/knowledge/changes/"+change+"/undo", nil, 200)
	if y := e.get("/knowledge/tidy/" + id); y["status"] != "UNDONE" || y["unsure"] != false || !maps.Equal(before, d.all()) {
		t.Errorf("undone: %v %v", y, d.all())
	}
	id = failed()
	change = e.get("/knowledge/tidy/" + id)["change_id"].(string)
	if y := e.call(e.admin, "POST", "/knowledge/tidy/"+id+"/discard", nil, 200); y["status"] != "DISCARDED" {
		t.Errorf("discarded: %v", y)
	}
	e.call(e.admin, "POST", "/knowledge/changes/"+change+"/undo", nil, 200) // still possible
	id = failed()
	exec(t, e, `UPDATE knowledge_tidies SET updated_at = now() - interval '2 days'`)
	if err := e.s.cleanKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if y := e.get("/knowledge/tidy/" + id); y["status"] != "DISCARDED" || !strings.Contains(y["error"].(string), "undo") {
		t.Errorf("after a day: %v", y)
	}
}
