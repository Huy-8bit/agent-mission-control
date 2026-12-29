package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x02\x00\x00\x00\x03\x08\x06\x00\x00\x00\xb9\xea\xde\x81"

func (e *env) upload(name, content, ws string, want int) map[string]any {
	e.t.Helper()
	q := url.Values{"name": {name}}
	if ws != "" {
		q.Set("workspace_id", ws)
	}
	req, _ := http.NewRequest("POST", e.url+"/api/v1/attachments?"+q.Encode(), strings.NewReader(content))
	req.Header.Set("Authorization", "Bearer "+e.admin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		e.t.Fatalf("upload %s: status %d, want %d: %s", name, res.StatusCode, want, b)
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if want == 201 {
		schema, _ := e.spec.response("POST", "/attachments", "201")
		if errs := e.spec.check(out, schema, ""); len(errs) > 0 {
			e.t.Errorf("upload: %v", errs)
		}
	}
	return out
}

func (e *env) fetch(token, path string) (int, string, http.Header) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.url+"/api/v1"+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func (e *env) files() (n int) {
	_ = filepath.Walk(filepath.Join(e.s.blobs.root), func(_ string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func office(t *testing.T, parts map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, text)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestAttachments(t *testing.T) {
	e := newEnv(t)
	img := e.upload("../../etc/shot.png", png, "", 201)
	if img["kind"] != "image" || img["mime"] != "image/png" || img["name"] != "shot.png" || img["status"] != "AVAILABLE" || img["meta"].(map[string]any)["width"] != 2.0 {
		t.Errorf("image: %v", img)
	}
	id := img["id"].(string)

	// The content decides. A page with a script is text, and it never opens in the browser.
	page := e.upload("shot.jpg", "<html><script>alert(1)</script></html>", "", 201)
	if page["kind"] != "text" {
		t.Errorf("a web page: %v", page)
	}
	code, body, h := e.fetch(e.admin, "/attachments/"+page["id"].(string)+"/content?inline=true")
	if code != 200 || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || h.Get("Content-Type") != "application/octet-stream" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a web page is served as %v %v", h, body)
	}
	if code, body, h = e.fetch(e.admin, "/attachments/"+id+"/content?inline=true"); code != 200 || body != png || h.Get("Content-Type") != "image/png" {
		t.Errorf("image content: %d %v", code, h)
	}
	if code, _, _ = e.fetch("", "/attachments/"+id+"/content"); code != 401 {
		t.Errorf("content without a login: %d", code)
	}

	e.upload("x.zip", office(t, map[string]string{"a.txt": "x"}), "", 415)
	e.upload("tool", "\x7fELF\x02\x01\x01\x00\x00\x00", "", 415)
	e.upload("empty.txt", "", "", 400)
	e.upload("", "x", "", 400)
	e.upload("big.txt", strings.Repeat("x", 1<<20+1), "", 413)
	e.upload("x.txt", "x", uuid.NewString(), 400)
	if l, _ := filepath.Glob(filepath.Join(e.s.blobs.root, "incoming", "*")); len(l) != 0 {
		t.Errorf("refused uploads stay on disk: %v", l)
	}

	doc := e.upload("req.docx", office(t, map[string]string{"word/document.xml": `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>Log in</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>a</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>b</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`}), "", 201)
	if x := e.get("/attachments/" + doc["id"].(string) + "/text"); doc["has_text"] != true || !strings.HasPrefix(x["text"].(string), "Log in\na \t| b") {
		t.Errorf("document: %v %q", doc, x["text"])
	}
	bad := e.upload("bad.docx", office(t, map[string]string{"word/document.xml": `<a><b>`}), "", 201)
	if bad["status"] != "FAILED" || bad["error"] == nil {
		t.Errorf("a damaged document: %v", bad)
	}
	e.call(e.admin, "GET", "/attachments/"+id+"/text", nil, 409)

	// The same content is stored once, and stays while one record needs it.
	n := e.files()
	same := e.upload("copy.png", png, "", 201)
	if e.files() != n {
		t.Errorf("a copy was stored again")
	}
	e.call(e.admin, "DELETE", "/attachments/"+same["id"].(string), nil, 204)
	if code, _, _ := e.fetch(e.admin, "/attachments/"+id+"/content"); code != 200 {
		t.Errorf("deleting a copy removed the file: %d", code)
	}

	// Workspaces stay apart. A file that is not sorted moves with its first use.
	a := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "A"}, 201)["id"].(string)
	b := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "B"}, 201)["id"].(string)
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "With files", "workspace_id": a, "attachment_ids": []string{id}}, 201)
	if l := task["attachments"].([]any); len(l) != 1 || l[0].(map[string]any)["workspace_id"] != a {
		t.Errorf("files of the task: %v", l)
	}
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Other", "workspace_id": b, "attachment_ids": []string{id}}, 400)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Damaged", "workspace_id": b, "attachment_ids": []any{bad["id"]}}, 400)
	if l := items(e.get("/tasks")); len(l) != 1 || l[0]["attachment_count"] != 1.0 {
		t.Errorf("a refused task was kept: %v", l)
	}
	if l := items(e.get("/attachments?task_id=" + task["id"].(string))); len(l) != 1 {
		t.Errorf("list: %v", l)
	}

	// Files that nothing uses go after a while.
	if _, err := e.pool.Exec(t.Context(), `UPDATE attachments SET created_at = now() - interval '31 days'`); err != nil {
		t.Fatal(err)
	}
	if err := e.s.cleanAttachments(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l := items(e.get("/attachments")); len(l) != 1 || l[0]["id"] != id || e.files() != 1 {
		t.Errorf("after the clean-up: %v, %d files", l, e.files())
	}
}

func (m *machine) delivery(spec map[string]any, d event.Delivery) {
	m.e.t.Helper()
	x := uuid.MustParse(spec["execution_id"].(string))
	if r := m.send(m.event(ev{typ: event.DeliveryUpdated, session: spec["external_session_id"].(string), exec: &x, at: time.Now(), basis: event.Measured, payload: d})); r["accepted"] != 1.0 {
		m.e.t.Fatalf("delivery not accepted: %v", r)
	}
}

func TestLiveMessage(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.live = true
	m.heartbeat(true)
	file := e.upload("notes.md", "# Notes", "", 201)["id"].(string)
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Talk", "run": true, "attachment_ids": []string{file}, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	path := "/tasks/" + task["id"].(string)
	channel := func(q, want string) map[string]any {
		t.Helper()
		c := e.get("/channel?" + q)
		if c["mechanism"] != want {
			t.Fatalf("channel is %v (%v), want %s", c["mechanism"], c["reason"], want)
		}
		return c
	}
	message := func(id string) map[string]any {
		t.Helper()
		for _, x := range e.get(path)["messages"].([]any) {
			if y := x.(map[string]any); y["id"] == id {
				return y
			}
		}
		t.Fatalf("message %s is missing", id)
		return nil
	}
	channel("task_id="+task["id"].(string), "none")
	run := m.next()
	if l, _ := run["attachments"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != file {
		t.Fatalf("files of the run: %v", run["attachments"])
	}
	exec := run["execution_id"].(string)
	// Only the machine that has the run gets its files.
	get := "/collector/attachments/" + file + "?execution_id="
	if code, body, _ := e.fetch(m.token, get+exec); code != 200 || body != "# Notes" {
		t.Errorf("file for the machine: %d %s", code, body)
	}
	other := e.machine("other", true)
	if code, _, _ := e.fetch(other.token, get+exec); code != 404 {
		t.Errorf("another machine got the file: %d", code)
	}
	m.begin(run)
	delivery := func() map[string]any {
		return e.get("/executions/" + exec)["deliveries"].([]any)[0].(map[string]any)
	}
	if d := delivery(); d["status"] != "PENDING" {
		t.Errorf("before the report: %v", d)
	}
	m.delivery(run, event.Delivery{Status: "DELIVERED", Files: []event.FileDelivery{{AttachmentID: uuid.MustParse(file), Status: "DELIVERED", Mechanism: "extracted_text"}}})
	if d := delivery(); d["status"] != "DELIVERED" || d["mechanism"] != "extracted_text" {
		t.Errorf("after the report: %v", d)
	}

	// direct, with a file, sent twice with one ID
	c := channel("task_id="+task["id"].(string), "direct")
	if c["starts_run"] != false || c["execution_id"] != exec {
		t.Errorf("channel: %v", c)
	}
	img := e.upload("shot.png", png, "", 201)["id"].(string)
	msg := uuid.NewString()
	in := map[string]any{"id": msg, "text": "Look at this", "attachment_ids": []string{img}, "mechanism": "direct"}
	e.call(e.admin, "POST", path+"/messages", in, 202)
	if x := e.call(e.admin, "POST", path+"/messages", in, 202); x["status"] != "SENDING" || x["mechanism"] != "direct" || len(x["attachments"].([]any)) != 1 {
		t.Errorf("message: %v", x)
	}
	if n := len(e.get(path)["messages"].([]any)); n != 1 {
		t.Fatalf("sent twice: %d messages", n)
	}
	e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "x", "mechanism": "resume"}, 409)
	l := m.commands()
	if len(l) != 1 || l[0]["type"] != "message" || l[0]["execution_id"] != exec {
		t.Fatalf("commands: %v", l)
	}
	if x := l[0]["message"].(map[string]any); x["text"] != "Look at this" || x["id"] != msg || len(x["attachments"].([]any)) != 1 {
		t.Errorf("message for the machine: %v", x)
	}
	if len(m.commands()) != 0 {
		t.Error("the message was given out again after the answer")
	}
	e.call(e.admin, "DELETE", path+"/messages/"+msg, nil, 409)
	mid := uuid.MustParse(msg)
	m.delivery(run, event.Delivery{MessageID: &mid, Status: "ACKNOWLEDGED"})
	m.delivery(run, event.Delivery{MessageID: &mid, Status: "DELIVERED"}) // late
	if x := message(msg); x["status"] != "ACKNOWLEDGED" || x["acknowledged_at"] == nil || x["delivered_at"] == nil {
		t.Errorf("after the reports: %v", x)
	}

	// for a sub-agent: through the main agent
	main := ""
	m.send(m.event(ev{typ: event.AgentStarted, session: run["external_session_id"].(string), agent: "helper", parent: &main, at: time.Now(), payload: event.Agent{Status: event.StatusRunning, AgentType: "tester", Description: "Test the login"}}))
	sub := event.AgentID(m.sid(run["external_session_id"].(string)), "helper").String()
	if c := channel("agent_id="+sub, "parent_agent"); c["agent_name"] != "tester" {
		t.Errorf("channel: %v", c)
	}
	x := e.call(e.admin, "POST", path+"/messages", map[string]any{"text": "Also test logout", "agent_id": sub}, 202)
	if x["target"] != "sub_agent" || x["mechanism"] != "parent_agent" {
		t.Errorf("message to a sub-agent: %v", x)
	}
	l = m.commands()
	if s := l[0]["message"].(map[string]any)["text"].(string); !strings.HasPrefix(s, "Also test logout\n\n"+contextOpen) || !strings.Contains(s, `"tester"`) || !strings.HasSuffix(s, contextClose) {
		t.Errorf("text for the main agent: %s", s)
	}
	if e.get(path)["status"] != "RUNNING" {
		t.Error("a message changed the state of the task")
	}

	// The run ends before the agent took it: it goes into the next run by itself.
	sid := uuid.MustParse(x["id"].(string))
	m.delivery(run, event.Delivery{MessageID: &sid, Status: "RETURNED"})
	if y := message(x["id"].(string)); y["status"] != "QUEUED" || y["mechanism"] != nil {
		t.Errorf("returned: %v", y)
	}
	m.finish(run, "done")
	if err := e.s.deliverMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	next := m.next()
	if next == nil || next["resume"] != true || !strings.Contains(next["prompt"].(string), "Also test logout") {
		t.Fatalf("next run: %v", next)
	}
	m.begin(next)
	m.delivery(next, event.Delivery{Status: "ACKNOWLEDGED"})
	if y := message(x["id"].(string)); y["status"] != "ACKNOWLEDGED" || y["mechanism"] != "resume" || y["execution_id"] != next["execution_id"] {
		t.Errorf("in the next run: %v", y)
	}

	// a changed request, with its history
	e.call(e.admin, "PATCH", path, map[string]any{"acceptance_criteria": []any{map[string]any{"text": "Works", "done": false}}, "tell_agent": true}, 200)
	e.call(e.admin, "PATCH", path, map[string]any{"acceptance_criteria": []any{map[string]any{"text": "Works", "done": true}}}, 200) // progress only
	r := items(e.get(path + "/revisions"))
	if len(r) != 1 || r[0]["message_id"] == nil || r[0]["execution_id"] != next["execution_id"] || e.get(path)["revision_count"] != 1.0 {
		t.Errorf("revisions: %v", r)
	}
	if l = m.commands(); len(l) != 1 || !strings.Contains(l[0]["message"].(map[string]any)["text"].(string), "- Works") {
		t.Errorf("the agent was not told: %v", l)
	}

	// A run whose machine vanished gives nothing back. The worker does.
	if _, err := e.pool.Exec(t.Context(), `UPDATE executions SET status = 'INTERRUPTED', ended_at = now() - interval '10 seconds' WHERE id = $1`, next["execution_id"]); err != nil {
		t.Fatal(err)
	}
	if err := e.s.deliverMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	if y := message(r[0]["message_id"].(string)); y["status"] == "SENDING" && y["mechanism"] == "direct" {
		t.Errorf("the message hangs in a run that ended: %v", y)
	}
}

func TestChannelOutside(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.send(m.story("s1", time.Now().Add(-time.Minute))...)
	c := e.get("/channel?session_id=" + m.sid("s1").String())
	if c["mechanism"] != "none" || !strings.Contains(c["reason"].(string), "its own client") {
		t.Errorf("an open session of a terminal: %v", c)
	}
	m.send(m.end("s1", time.Now()))
	if c = e.get("/channel?session_id=" + m.sid("s1").String()); c["mechanism"] != "resume" || c["starts_run"] != true {
		t.Errorf("an ended session: %v", c)
	}
	e.call(e.admin, "GET", "/channel", nil, 400)
}

func TestInboxAndViews(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	cfg := map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}
	kinds := func(q string) string {
		var l []string
		for _, x := range items(e.get("/inbox" + q)) {
			l = append(l, x["kind"].(string))
		}
		return strings.Join(l, " ")
	}
	id := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Ask", "run": true, "exec_config": cfg}, 201)["id"].(string)
	if k := kinds(""); k != "" {
		t.Errorf("nothing waits yet: %s", k)
	}
	run := m.next()
	m.begin(run)
	m.finish(run, "Two ways are possible.\n\n**Which one do you want?**")
	if k := kinds(""); k != "question" {
		t.Errorf("a question: %s", k)
	}
	if x := items(e.get("/inbox"))[0]; x["work_id"] != id {
		t.Errorf("the task that a person knows: %v", x["work_id"])
	}
	key := items(e.get("/inbox"))[0]["key"].(string)
	e.call(e.admin, "POST", "/inbox/dismiss", map[string]any{"keys": []string{key}}, 204)
	if a, b := kinds(""), kinds("?dismissed=true"); a != "" || b != "question" {
		t.Errorf("put aside: %q %q", a, b)
	}
	e.call(e.admin, "POST", "/inbox/dismiss", map[string]any{"keys": []string{key}, "restore": true}, 204)
	e.call(e.admin, "POST", "/inbox/dismiss", map[string]any{"keys": []string{"approval:x"}}, 409)
	e.call(e.admin, "POST", "/tasks/"+id+"/status", map[string]any{"status": "COMPLETED"}, 200)
	if k := kinds(""); k != "" {
		t.Errorf("after the review: %s", k)
	}

	// Sessions of a terminal do not flood the lists.
	m.send(m.story("s1", time.Now().Add(-time.Minute))...)
	m.send(m.end("s1", time.Now()))
	v := e.get("/task-views")
	if v["focus"] != 1.0 || v["recent"] != 1.0 || v["inferred"] != 1.0 || v["discovered"] != 1.0 || v["running"] != 0.0 || v["archived"] != 0.0 {
		t.Errorf("views: %v", v)
	}
	for name := range taskViews {
		if n := len(items(e.get("/tasks?view=" + name))); float64(n) != v[name] {
			t.Errorf("view %s lists %d, the count says %v", name, n, v[name])
		}
	}
	e.call(e.admin, "GET", "/tasks?view=x", nil, 400)
	inferred := items(e.get("/tasks?view=inferred"))[0]["id"].(string)
	bulk := func(action string, want float64) {
		t.Helper()
		if r := e.call(e.admin, "POST", "/tasks/bulk", map[string]any{"ids": []string{inferred}, "action": action}, 200); r["changed"] != want {
			t.Errorf("%s: %v", action, r)
		}
	}
	bulk("archive", 1)
	bulk("archive", 0)
	if n := len(items(e.get("/tasks"))); n != 2 {
		t.Errorf("an archived task shows: %d", n)
	}
	if e.get("/tasks/" + inferred)["archived"] != true {
		t.Error("an archived task must still open")
	}
	bulk("unarchive", 1)
	bulk("confirm", 1)
	if v := e.get("/task-views"); v["inferred"] != 0.0 {
		t.Errorf("a confirmed task still counts as inferred: %v", v)
	}
	e.call(e.admin, "POST", "/tasks/bulk", map[string]any{"ids": []string{inferred}, "action": "delete"}, 400)

	o := e.get("/overview")
	if l := o["recent_tasks"].([]any); len(l) != 2 {
		t.Errorf("recent tasks: %v", l)
	}
}

func TestOverviewActiveTask(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Work", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	run := m.next()
	m.begin(run)
	ext := run["external_session_id"].(string)
	m.send(m.event(ev{typ: event.AgentStarted, session: ext, at: time.Now(), payload: event.Agent{Status: event.StatusRunning}}),
		m.event(ev{typ: event.ToolStarted, session: ext, tool: "t1", at: time.Now(), payload: event.Tool{Name: "Bash", Kind: "command", InputSummary: "make"}}))
	o := e.get("/overview")
	a, g := o["active_tasks"].([]any), o["active_agents"].([]any)
	if len(a) != 1 || len(g) != 1 {
		t.Fatalf("overview: %v %v", a, g)
	}
	x := a[0].(map[string]any)
	if y, _ := x["activity"].(map[string]any); y["name"] != "Bash" || y["summary"] != "make" || x["agents_active"] != 1.0 || x["active_agent_count"] != 1.0 || x["execution_status"] != "RUNNING" {
		t.Errorf("active task: %v", x)
	}
}

func TestActivity(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", false)
	start := time.Now().Add(-time.Hour)
	m.send(m.story("s1", start)...)
	var more []*event.Event
	for i := range 6 { // edits with a word between them are one step
		at := start.Add(time.Duration(20+i) * time.Second)
		id := "e" + itoa(i)
		more = append(more, m.event(ev{typ: event.ToolStarted, session: "s1", tool: id, at: at, payload: event.Tool{Name: "Edit", Kind: "file_write", InputSummary: "/work/app/f" + itoa(i) + ".ts"}}),
			m.event(ev{typ: event.ToolCompleted, session: "s1", tool: id, at: at, payload: event.Tool{Name: "Edit", Kind: "file_write"}}),
			m.event(ev{typ: event.MessageAssistant, session: "s1", at: at.Add(time.Millisecond), payload: event.Message{Text: "Next"}}))
	}
	more = append(more, m.event(ev{typ: event.MessageUser, session: "s1", at: start.Add(40 * time.Second), payload: event.Message{Text: "<task-notification>", Synthetic: true}}))
	m.send(more...)
	by := map[string]map[string]any{}
	for _, x := range items(e.get("/activity")) {
		by[x["kind"].(string)] = x
	}
	if x := by["edited"]; x["count"] != 6.0 || len(x["names"].([]any)) != 5 || len(x["tool_call_ids"].([]any)) != 6 || x["status"] != "COMPLETED" {
		t.Errorf("edits: %v", x)
	}
	if x := by["tested"]; x["failed"] != 1.0 || x["status"] != "FAILED" || x["error"] != "exit 1" || x["agent_name"] != "Explore" || x["agent_is_main"] != false {
		t.Errorf("tests: %v", x)
	}
	if by["asked"]["text"] != "Fix the login form" || by["agent_completed"] == nil || by["artifact"] == nil {
		t.Errorf("items: %v", by)
	}
	// pages have everything once
	seen, before := map[string]bool{}, ""
	for range 30 {
		p := e.get("/activity?limit=2&session_id=" + m.sid("s1").String() + before)
		for _, x := range items(p) {
			if x["kind"] == "said" || x["kind"] == "asked" {
				if seen[x["id"].(string)] {
					t.Errorf("twice: %v", x)
				}
				seen[x["id"].(string)] = true
			}
		}
		if p["next_before"] == nil {
			break
		}
		before = "&before=" + url.QueryEscape(p["next_before"].(string))
	}
	if len(seen) != 7 {
		t.Errorf("messages over all pages: %d", len(seen))
	}
	for cmd, want := range map[string]string{"go test ./...": "tested", "cd web && npx vitest run": "tested", "npm run test:unit": "tested", "CI=1 pytest -q": "tested", "./gradlew clean test": "tested", "grep pytest setup.py": "ran", "cat test.txt": "ran", "echo go test": "ran"} {
		if got := activityKind("command", "Bash", cmd); got != want {
			t.Errorf("%q is %s, want %s", cmd, got, want)
		}
	}
}

func TestParallelStages(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	st := func(key string, after any) map[string]any {
		s := map[string]any{"key": key, "name": key, "role": "analyst", "instructions": "", "gate": false, "model": ""}
		if after != nil {
			s["after"] = after
		}
		return s
	}
	flow := uuid.NewString()
	put := func(want int, stages ...any) {
		t.Helper()
		e.call(e.admin, "PUT", "/factory/workflows/"+flow, map[string]any{"name": "Fan", "description": "", "stages": stages}, want)
	}
	put(400, st("a", nil), st("b", []string{"c"}), st("c", nil))
	put(200, st("a", nil), st("b", []string{"a"}), st("c", []string{"a"}), st("d", []string{"b", "c"}))
	id := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Fan out", "run": true, "workflow_id": flow, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)["id"].(string)
	status := func() string {
		x := e.get("/tasks/" + id)
		l := []string{x["status"].(string)}
		for _, s := range x["stages"].([]any) {
			l = append(l, s.(map[string]any)["status"].(string))
		}
		return strings.Join(l, " ")
	}
	a := m.next()
	m.begin(a)
	m.finish(a, "result of a")
	l := append(m.commands(), m.commands()...) // a poll gives one run
	if len(l) != 2 {
		t.Fatalf("b and c must run at the same time: %d, %s", len(l), status())
	}
	b, c := l[0]["spec"].(map[string]any), l[1]["spec"].(map[string]any)
	if p := c["prompt"].(string); !strings.Contains(p, "result of a") {
		t.Errorf("prompt of c: %s", p)
	}
	m.begin(b)
	m.begin(c)
	m.finish(b, "result of b")
	if s := status(); s != "RUNNING COMPLETED COMPLETED RUNNING BLOCKED" {
		t.Errorf("one branch is ready: %s", s)
	}
	if m.next() != nil {
		t.Fatal("d did not wait for both branches")
	}
	m.finish(c, "result of c")
	d := m.next()
	if d == nil {
		t.Fatalf("d did not start: %s", status())
	}
	if p := d["prompt"].(string); !strings.Contains(p, "result of b") || !strings.Contains(p, "result of c") {
		t.Errorf("prompt of d: %s", p)
	}
}

func TestAssistantScope(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Payment page"}, 201)["id"].(string)
	file := e.upload("shot.png", png, "", 201)["id"].(string)
	chat := e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "How is it going?", "attachment_ids": []string{file}, "scope": map[string]any{"task_id": task, "page": "/tasks/" + task}}, 201)
	run := m.next()
	p := run["prompt"].(string)
	if !strings.HasPrefix(p, "How is it going?\n\n"+contextOpen) || !strings.Contains(p, "Payment page ("+task+")") || len(run["attachments"].([]any)) != 1 {
		t.Errorf("prompt: %s", p)
	}
	if chat["title"] != "How is it going?" || strings.Contains(chat["description"].(string), contextOpen) {
		t.Errorf("the context shows: %v", chat)
	}
	m.begin(run)
	call := func(want int, tool string, args map[string]any) string {
		t.Helper()
		if want == 200 {
			m.agree(run, tool, args)
		}
		b, _ := json.Marshal(e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": run["execution_id"], "tool": tool, "arguments": args}, want))
		return string(b)
	}
	if l := call(200, "list_files", nil); !strings.Contains(l, file) || !strings.Contains(l, "shot.png") {
		t.Errorf("files: %s", l)
	}
	foreign := e.upload("other.png", png, "", 201)["id"].(string)
	call(400, "create_task", map[string]any{"title": "Fix it", "description": "See the picture", "folder": "/work/app", "run": false, "attachment_ids": []string{foreign}})
	call(200, "create_task", map[string]any{"title": "Fix it", "description": "See the picture", "folder": "/work/app", "run": false, "attachment_ids": []string{file}})
	made := items(e.get("/tasks?q=Fix+it"))[0]
	if made["conversation_id"] != chat["id"] || made["attachment_count"] != float64(1) {
		t.Errorf("the task does not know where it came from: %v", made)
	}
	if one := call(200, "get_task", map[string]any{"task_id": made["id"]}); !strings.Contains(one, "shot.png") {
		t.Errorf("task: %s", one)
	}
	e.pool.Exec(t.Context(), `UPDATE tasks SET status = 'WAITING_FOR_USER', status_at = now() WHERE id = $1`, task)
	if l := call(200, "get_inbox", nil); !strings.Contains(l, "Payment page") {
		t.Errorf("inbox: %s", l)
	}
}
