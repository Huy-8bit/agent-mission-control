package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"missioncontrol/internal/config"
	"missioncontrol/internal/event"
	"missioncontrol/internal/ingest"
	"missioncontrol/internal/live"
	"missioncontrol/internal/store"
	"missioncontrol/internal/testdb"
)

// --- schema check: every JSON answer of a test must match api/openapi.yaml ---

type spec struct {
	doc map[string]any
}

func loadSpec(t testing.TB) *spec {
	b, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	if err := yaml.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return &spec{d}
}

func (s *spec) deref(v map[string]any) map[string]any {
	for {
		ref, ok := v["$ref"].(string)
		if !ok {
			return v
		}
		var cur any = s.doc
		for _, p := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			cur = cur.(map[string]any)[p]
		}
		v = cur.(map[string]any)
	}
}

func (s *spec) response(method, path, code string) (map[string]any, bool) {
	p, ok := s.doc["paths"].(map[string]any)[path].(map[string]any)
	if !ok {
		return nil, false
	}
	op, ok := p[strings.ToLower(method)].(map[string]any)
	if !ok {
		return nil, false
	}
	rs := op["responses"].(map[string]any)
	r, ok := rs[code].(map[string]any)
	if !ok {
		if code[0] == '2' {
			return nil, false
		}
		r = rs["default"].(map[string]any)
	}
	r = s.deref(r)
	c, ok := r["content"].(map[string]any)
	if !ok {
		return nil, true
	}
	j, ok := c["application/json"].(map[string]any)
	if !ok {
		return nil, true
	}
	return j["schema"].(map[string]any), true
}

func typeOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		if x == float64(int64(x)) {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	}
	return "object"
}

func (s *spec) check(v any, schema map[string]any, at string) []string {
	schema = s.deref(schema)
	var errs []string
	if all, ok := schema["allOf"].([]any); ok {
		for _, x := range all {
			errs = append(errs, s.check(v, x.(map[string]any), at)...)
		}
		return errs
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		if opts, ok := schema[k].([]any); ok {
			var first []string
			for _, x := range opts {
				e := s.check(v, x.(map[string]any), at)
				if len(e) == 0 {
					return nil
				}
				if first == nil || len(e) < len(first) {
					first = e
				}
			}
			return first
		}
	}
	got := typeOf(v)
	var want []string
	switch x := schema["type"].(type) {
	case string:
		want = []string{x}
	case []any:
		for _, y := range x {
			want = append(want, y.(string))
		}
	}
	if len(want) > 0 {
		ok := false
		for _, w := range want {
			ok = ok || w == got || w == "number" && got == "integer"
		}
		if !ok {
			return []string{at + ": is " + got + ", want " + strings.Join(want, "|")}
		}
	}
	if en, ok := schema["enum"].([]any); ok && v != nil {
		found := false
		for _, e := range en {
			found = found || e == v
		}
		if !found {
			errs = append(errs, at+": value not in enum")
		}
	}
	switch x := v.(type) {
	case map[string]any:
		if req, ok := schema["required"].([]any); ok {
			for _, k := range req {
				if _, ok := x[k.(string)]; !ok {
					errs = append(errs, at+"."+k.(string)+": missing")
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for k, y := range x {
			if p, ok := props[k].(map[string]any); ok {
				errs = append(errs, s.check(y, p, at+"."+k)...)
			}
		}
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for _, y := range x {
				errs = append(errs, s.check(y, items, at+"[]")...)
			}
		}
	}
	return errs
}

// --- environment ---

type env struct {
	t      testing.TB
	pool   *pgxpool.Pool
	s      *Server
	in     *ingest.Ingestor
	url    string
	spec   *spec
	routes []*regexp.Regexp
	admin  string
}

func newEnv(t testing.TB) *env {
	pool := testdb.Open(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if testing.Verbose() {
		log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	}
	ts := httptest.NewUnstartedServer(nil)
	addr := ts.Listener.Addr().String()
	u, _ := url.Parse("http://" + addr)
	hub := live.NewHub()
	in := ingest.New(pool, hub, log)
	ctx, cancel := context.WithCancel(context.Background())
	go in.Run(ctx)
	s := New(ctx, config.Server{Addr: addr, PublicURL: u, DataDir: t.TempDir(), MaxUploadSize: 1 << 20}, pool, in, hub, log, 1)
	ts.Config.Handler = s.Handler()
	ts.Start()
	t.Cleanup(func() { cancel(); ts.Close(); <-in.Done() })
	e := &env{t: t, pool: pool, s: s, in: in, url: ts.URL, spec: loadSpec(t)}
	for _, r := range s.Routes() {
		e.routes = append(e.routes, regexp.MustCompile("^"+regexp.MustCompile(`\{[a-z_]+\}`).ReplaceAllString(r.Path, "[^/]+")+"$"))
	}
	e.admin = e.token("admin", nil)
	return e
}

func (e *env) token(role string, ws *uuid.UUID) string {
	e.t.Helper()
	_, secret, err := CreateToken(context.Background(), e.pool, "test "+role, role, ws)
	if err != nil {
		e.t.Fatal(err)
	}
	return secret
}

// call sends a request, checks the answer against the OpenAPI document and returns it.
func (e *env) call(token, method, path string, body any, want int) map[string]any {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.url+"/api/v1"+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		e.t.Fatalf("%s %s: status %d, want %d: %s", method, path, res.StatusCode, want, b)
	}
	var out map[string]any
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, b)
		}
	}
	plain := strings.SplitN(path, "?", 2)[0]
	for i, r := range e.s.Routes() {
		if r.Method == method && e.routes[i].MatchString(plain) {
			schema, ok := e.spec.response(method, r.Path, res.Status[:3])
			if !ok {
				e.t.Errorf("%s %s: answer %d is not documented", method, r.Path, res.StatusCode)
			} else if schema != nil {
				errs := e.spec.check(out, schema, "")
				if len(errs) > 8 {
					errs = errs[:8]
				}
				if len(errs) > 0 {
					e.t.Errorf("%s %s does not match the contract:\n  %s", method, r.Path, strings.Join(errs, "\n  "))
				}
			}
			break
		}
	}
	return out
}

func (e *env) get(path string) map[string]any {
	e.t.Helper()
	return e.call(e.admin, "GET", path, nil, 200)
}

func items(m map[string]any) []map[string]any {
	out := []map[string]any{}
	for _, x := range m["items"].([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

// machine is a registered fake collector.
type machine struct {
	e     *env
	id    uuid.UUID
	token string
	n     int
	live  bool // the provider takes messages while it works
	tools bool // normal runs of the provider take tool servers
}

func (e *env) machine(name string, execution bool) *machine {
	e.t.Helper()
	m := &machine{e: e, id: uuid.New(), token: e.token("collector", nil)}
	e.call(m.token, "POST", "/collector/register", map[string]any{"machine_id": m.id, "hostname": name, "os": "linux", "arch": "arm64", "version": "test"}, 200)
	e.s.plugins.forgetUnsent(m.id) // the question of every registration, which only the tests of plugins want
	m.heartbeat(execution)
	return m
}

func (m *machine) heartbeat(execution bool) {
	m.e.t.Helper()
	cap := func(l string) map[string]any { return map[string]any{"level": l} }
	live := "unsupported"
	if m.live {
		live = "full"
	}
	tools := "unsupported"
	if m.tools {
		tools = "full"
	}
	m.e.call(m.token, "POST", "/collector/heartbeat", map[string]any{"version": "test",
		"health": map[string]any{"execution_enabled": execution, "allowed_roots": []string{"/work"}, "max_executions": 2, "spool_bytes": 0, "spool_events": 0},
		"providers": []any{map[string]any{"descriptor": map[string]any{"id": "fake", "name": "Fake agent", "execution_modes": []any{map[string]any{"id": "ask", "label": "Ask", "description": "Ask first"}},
			"capabilities": map[string]any{"task_execution": cap("full"), "session_cancel": cap("full"), "session_resume": cap("full"), "approvals": cap("full"),
				"subagent_observation": cap("full"), "live_messages": cap(live), "image_input": cap(live), "file_input": cap(live),
				"tool_servers": cap("full"), "run_tools": cap(tools), "approval_handling": cap("full")}},
			"status": map[string]any{"installed": true, "version": "1.0"}}}}, 200)
}

type ev struct {
	typ     event.Type
	session string
	agent   string
	parent  *string
	tool    string
	task    string
	at      time.Time
	exec    *uuid.UUID
	basis   event.Basis
	payload any
}

func (m *machine) event(x ev) *event.Event {
	m.n++
	out := &event.Event{EventID: uuid.New(), SchemaVersion: 1, Type: x.typ, Timestamp: x.at.UTC(), Provider: "fake", MachineID: m.id,
		External: event.External{Session: x.session, Agent: x.agent, ToolCall: x.tool, Task: x.task}, Source: event.SourceHook, Basis: event.Reported, Severity: event.Info, ExecutionID: x.exec}
	if x.basis != "" {
		out.Basis = x.basis
	}
	if x.session != "" {
		sid := event.SessionID("fake", m.id, x.session)
		out.SessionID = &sid
		out.AgentID = event.Ptr(event.AgentID(sid, x.agent))
		if x.parent != nil {
			out.ParentAgentID = event.Ptr(event.AgentID(sid, *x.parent))
		}
		if x.task != "" {
			out.TaskID = event.Ptr(event.ProviderTaskID(sid, x.task))
		}
	}
	if x.payload != nil {
		out.SetPayload(x.payload)
	}
	return out
}

func (m *machine) send(events ...*event.Event) map[string]any {
	m.e.t.Helper()
	return m.e.call(m.token, "POST", "/collector/events", map[string]any{"events": events}, 200)
}

func (m *machine) sid(ext string) uuid.UUID { return event.SessionID("fake", m.id, ext) }

// story is one realistic session: a prompt, tools with one failure, a sub-agent, an edit, usage.
func (m *machine) story(ext string, start time.Time) []*event.Event {
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	main, n5 := "", 5
	exit := 1
	return []*event.Event{
		m.event(ev{typ: event.SessionStarted, session: ext, at: at(0), payload: event.Session{Cwd: "/work/app", Model: "m1", Repository: &event.Repository{Kind: "git", Root: "/work/app", Name: "app", Remote: "https://example.com/acme/app.git", Branch: "main", Commit: "abc"}}}),
		m.event(ev{typ: event.MessageUser, session: ext, at: at(1), payload: event.Message{Text: "Fix the login form"}}),
		m.event(ev{typ: event.AgentStarted, session: ext, at: at(1), payload: event.Agent{Status: event.StatusRunning}}),
		m.event(ev{typ: event.ToolStarted, session: ext, tool: "t1", at: at(2), payload: event.Tool{Name: "Read", Kind: "read", InputSummary: "login.ts"}}),
		m.event(ev{typ: event.ToolCompleted, session: ext, tool: "t1", at: at(3), payload: event.Tool{Name: "Read", Kind: "read"}}),
		m.event(ev{typ: event.FileRead, session: ext, tool: "t1", at: at(3), payload: event.File{Path: "/work/app/login.ts", Change: "read"}}),
		m.event(ev{typ: event.AgentStarted, session: ext, agent: "sub1", parent: &main, at: at(4), payload: event.Agent{AgentType: "Explore", Description: "Look around"}}),
		m.event(ev{typ: event.ToolStarted, session: ext, agent: "sub1", tool: "t2", at: at(5), payload: event.Tool{Name: "Bash", Kind: "command", Command: &event.Command{Command: "npm test"}}}),
		m.event(ev{typ: event.ToolFailed, session: ext, agent: "sub1", tool: "t2", at: at(7), payload: event.Tool{Name: "Bash", Kind: "command", Error: "exit 1", Command: &event.Command{Command: "npm test", ExitCode: &exit}}}),
		m.event(ev{typ: event.AgentCompleted, session: ext, agent: "sub1", parent: &main, at: at(8), payload: event.Agent{Result: "found it"}}),
		m.event(ev{typ: event.ToolStarted, session: ext, tool: "t3", at: at(9), payload: event.Tool{Name: "Edit", Kind: "edit", InputSummary: "login.ts"}}),
		m.event(ev{typ: event.ToolCompleted, session: ext, tool: "t3", at: at(10), payload: event.Tool{Name: "Edit", Kind: "edit"}}),
		m.event(ev{typ: event.FileModified, session: ext, tool: "t3", at: at(10), payload: event.File{Path: "/work/app/login.ts", Change: "modified", Added: &n5, Patch: "@@ -1 +1 @@\n-a\n+b\n"}}),
		m.event(ev{typ: event.TaskCreated, session: ext, task: "1", at: at(11), payload: event.Task{Title: "Write a test", Status: "READY"}}),
		m.event(ev{typ: event.TaskCompleted, session: ext, task: "1", at: at(12), payload: event.Task{Title: "Write a test"}}),
		m.event(ev{typ: event.UsageUpdated, session: ext, at: at(12), payload: event.Usage{Key: "msg1", Scope: "message", Model: "m1", InputTokens: 100, OutputTokens: 20}}),
		m.event(ev{typ: event.ArtifactCreated, session: ext, at: at(12), payload: event.Artifact{ArtifactID: uuid.NewSHA1(uuid.NameSpaceURL, []byte(ext)), Kind: "report", Title: "Report", Content: "text"}}),
	}
}

func (m *machine) end(ext string, at time.Time) *event.Event {
	return m.event(ev{typ: event.SessionEnded, session: ext, at: at, payload: event.Session{EndReason: "exit"}})
}

// --- tests ---

func TestRoutesMatchOpenAPI(t *testing.T) {
	s := &Server{}
	var have, want []string
	for _, r := range s.Routes() {
		have = append(have, r.Method+" "+r.Path)
	}
	for path, ops := range loadSpec(t).doc["paths"].(map[string]any) {
		for m := range ops.(map[string]any) {
			if m != "parameters" {
				want = append(want, strings.ToUpper(m)+" "+path)
			}
		}
	}
	sort.Strings(have)
	sort.Strings(want)
	if a, b := strings.Join(have, "\n"), strings.Join(want, "\n"); a != b {
		t.Errorf("routes and api/openapi.yaml differ\nroutes:\n%s\n\ndocument:\n%s", a, b)
	}
}

func TestObserveSession(t *testing.T) {
	e := newEnv(t)
	m := e.machine("laptop", false)
	start := time.Now().Add(-time.Minute)
	events := m.story("s1", start)
	if r := m.send(events...); r["accepted"].(float64) != float64(len(events)) {
		t.Fatalf("not accepted: %v", r)
	}
	if r := m.send(events...); r["duplicates"].(float64) != float64(len(events)) {
		t.Fatalf("duplicates were stored again: %v", r)
	}
	list := items(e.get("/sessions"))
	if len(list) != 1 {
		t.Fatalf("sessions: %v", list)
	}
	s := list[0]
	for k, v := range map[string]any{"title": "Fix the login form", "status": "ACTIVE", "agent_count": 2.0, "tool_call_count": 3.0, "error_count": 1.0, "can_resume": false, "branch": "main"} {
		if s[k] != v {
			t.Errorf("session %s = %v, want %v", k, s[k], v)
		}
	}
	id := s["id"].(string)
	e.get("/sessions/" + id)
	tasks := items(e.get("/tasks"))
	if len(tasks) != 2 {
		t.Fatalf("want the inferred task and the discovered one: %v", tasks)
	}
	for _, x := range tasks {
		e.get("/tasks/" + x["id"].(string))
		if x["origin"] == "discovered" && (x["status"] != "COMPLETED" || x["parent_task_id"] == nil) {
			t.Errorf("discovered task: %v", x)
		}
	}
	for _, p := range []string{"/overview", "/analytics", "/workspaces", "/projects", "/repositories", "/machines", "/providers", "/graph", "/graph?session_id=" + id, "/tool-calls", "/tool-calls?session_id=" + id,
		"/timeline?session_id=" + id, "/events", "/events?session_id=" + id + "&q=login", "/changes", "/artifacts", "/approvals", "/notifications", "/settings", "/tokens", "/audit", "/system", "/dead-letters",
		"/task-graph", "/execution-targets", "/auth/me"} {
		e.get(p)
	}
	ws := items(e.get("/workspaces"))[0]["id"].(string)
	e.get("/workspaces/" + ws)
	e.get("/overview?workspace_id=" + ws + "&provider=fake&machine_id=" + m.id.String())
	e.get("/analytics?workspace_id=" + ws + "&provider=fake&machine_id=" + m.id.String())
	for _, a := range e.get("/graph?session_id=" + id)["agents"].([]any) {
		e.get("/agents/" + a.(map[string]any)["id"].(string))
	}
	e.get("/artifacts/" + items(e.get("/artifacts"))[0]["id"].(string))
	e.get("/events/" + events[0].EventID.String())

	m.send(m.end("s1", time.Now()))
	s = items(e.get("/sessions"))[0]
	if s["status"] != "ENDED" {
		t.Errorf("status = %v", s["status"])
	}
	for _, x := range items(e.get("/tasks")) {
		if x["origin"] == "inferred" && x["status"] == "COMPLETED" {
			t.Error("the end of a session must not complete its task")
		}
	}
}

// snapshot reads all derived rows without the values that depend on arrival.
func snapshot(t *testing.T, pool *pgxpool.Pool) string {
	var out strings.Builder
	for _, q := range []string{
		`SELECT jsonb_agg(to_jsonb(s) - 'live_at' ORDER BY id) FROM sessions s`,
		`SELECT jsonb_agg(to_jsonb(a) - 'status_at' ORDER BY id) FROM agents a`, // status_at is the age of a guess here, and not in the API,
		`SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM tool_calls a`,
		`SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM file_changes a`,
		`SELECT jsonb_agg(to_jsonb(a) ORDER BY session_id, key) FROM usage_records a`,
		`SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM approvals a`,
		`SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM tasks a`,
		`SELECT jsonb_agg(to_jsonb(a) - 'created_at' ORDER BY task_id, session_id) FROM task_sessions a`,
	} {
		var b []byte
		if err := pool.QueryRow(context.Background(), q).Scan(&b); err != nil {
			t.Fatal(err)
		}
		out.Write(bytes.ReplaceAll(b, []byte("}, {"), []byte("},\n{")))
		out.WriteString("\n")
	}
	return out.String()
}

func diff(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range x {
		if i >= len(y) || x[i] != y[i] {
			if i < len(y) {
				return "have " + x[i] + "\nwant " + y[i]
			}
			return "extra " + x[i]
		}
	}
	return ""
}

func TestReplayRebuildsTheSameState(t *testing.T) {
	e := newEnv(t)
	m := e.machine("laptop", false)
	start := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	m.send(m.story("s1", start)...)
	m.send(append(m.story("s2", start.Add(time.Second)), m.end("s2", start.Add(30*time.Second)))...)
	before := snapshot(t, e.pool)
	n, err := ingest.Replay(context.Background(), e.pool, false)
	if err != nil || n != 35 {
		t.Fatalf("replay: %d events, %v", n, err)
	}
	if after := snapshot(t, e.pool); after != before {
		t.Error(diff(after, before))
	}
	e.get("/sessions")
}

func TestOrderDoesNotMatter(t *testing.T) {
	e := newEnv(t)
	m := e.machine("laptop", false)
	start := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	events := append(m.story("s1", start), m.end("s1", start.Add(20*time.Second)))
	m.send(events...)
	want := snapshot(t, e.pool)
	for round := 0; round < 6; round++ {
		if _, err := e.pool.Exec(context.Background(), `TRUNCATE events, sessions, tasks, artifacts CASCADE`); err != nil {
			t.Fatal(err)
		}
		mixed := append([]*event.Event(nil), events...)
		for i := range mixed { // a fixed, different order per round
			j := (i*7 + round*3) % len(mixed)
			mixed[i], mixed[j] = mixed[j], mixed[i]
		}
		if round == 0 {
			for i, j := 0, len(mixed)-1; i < j; i, j = i+1, j-1 {
				mixed[i], mixed[j] = mixed[j], mixed[i]
			}
		}
		for i := 0; i < len(mixed); i += 4 {
			m.send(mixed[i:min(i+4, len(mixed))]...)
		}
		if got := snapshot(t, e.pool); got != want {
			t.Errorf("round %d: %s", round, diff(got, want))
		}
	}
}

func TestExecutionLifecycle(t *testing.T) {
	e := newEnv(t)
	m := e.machine("runner", true)
	cfg := map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Outside", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/../etc"}}, 400)
	first := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "First", "run": true, "exec_config": cfg, "acceptance_criteria": []any{map[string]any{"text": "It works"}}}, 201)
	second := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Second", "run": true, "exec_config": cfg, "depends_on": []any{first["id"]}}, 201)
	if first["status"] != "QUEUED" || second["status"] != "BLOCKED" {
		t.Fatalf("first %v, second %v", first["status"], second["status"])
	}
	e.call(e.admin, "POST", "/tasks/"+first["id"].(string)+"/run", nil, 409)
	e.call(e.admin, "POST", "/tasks/"+first["id"].(string)+"/dependencies", map[string]any{"depends_on_id": second["id"]}, 409)

	cmds := e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)
	if len(cmds) != 1 {
		t.Fatalf("only the first task may run: %v", cmds)
	}
	cmd := cmds[0].(map[string]any)
	spec := cmd["spec"].(map[string]any)
	if !strings.Contains(spec["prompt"].(string), "It works") {
		t.Errorf("prompt: %v", spec["prompt"])
	}
	exec := uuid.MustParse(cmd["execution_id"].(string))
	e.call(m.token, "POST", "/collector/commands/"+cmd["id"].(string)+"/ack", map[string]any{"accepted": true}, 204)
	ext := spec["external_session_id"].(string)
	now := time.Now()
	m.send(m.event(ev{typ: event.ExecutionUpdated, session: ext, exec: &exec, at: now, basis: event.Measured, payload: event.Execution{Status: event.StatusRunning}}),
		m.event(ev{typ: event.SessionStarted, session: ext, exec: &exec, at: now, payload: event.Session{Cwd: "/work/app", Status: event.SessionActive}}))
	if s := e.get("/tasks/" + first["id"].(string)); s["status"] != "RUNNING" {
		t.Fatalf("status %v", s["status"])
	}
	if n := len(items(e.get("/tasks"))); n != 2 {
		t.Errorf("a managed session must not make another task: %d", n)
	}

	// approval
	ap := uuid.New()
	exp := time.Now().Add(time.Minute)
	m.send(m.event(ev{typ: event.ApprovalRequested, session: ext, exec: &exec, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: "Bash", Action: "rm -r build", Decidable: true, ExpiresAt: &exp}}))
	if s := e.get("/tasks/" + first["id"].(string)); s["status"] != "WAITING_FOR_APPROVAL" {
		t.Errorf("status %v", s["status"])
	}
	answer := make(chan map[string]any, 1)
	go func() { answer <- e.call(m.token, "GET", "/collector/approvals/"+ap.String()+"?wait=10", nil, 200) }()
	time.Sleep(50 * time.Millisecond)
	e.call(e.token("viewer", nil), "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": "approve"}, 403)
	e.call(e.admin, "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": "approve"}, 200)
	select {
	case a := <-answer:
		if a["status"] != "APPROVED" {
			t.Errorf("answer: %v", a)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the long poll did not wake up")
	}
	e.call(e.admin, "POST", "/approvals/"+ap.String()+"/decision", map[string]any{"decision": "reject"}, 409)
	if s := e.get("/tasks/" + first["id"].(string)); s["status"] != "RUNNING" {
		t.Errorf("status after approval %v", s["status"])
	}

	// the run ends; a person decides that the task is done
	cost := 0.01
	m.send(m.event(ev{typ: event.ExecutionUpdated, session: ext, exec: &exec, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusCompleted, Result: "ok", EstimatedCostUSD: &cost}}),
		m.end(ext, time.Now()))
	got := e.get("/tasks/" + first["id"].(string))
	if got["status"] != "WAITING_FOR_USER" || got["result"] != "ok" {
		t.Errorf("after the run: %v %v", got["status"], got["result"])
	}
	if c := e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any); len(c) != 0 {
		t.Errorf("the dependent task started too early")
	}
	e.call(e.admin, "POST", "/tasks/"+first["id"].(string)+"/status", map[string]any{"status": "COMPLETED"}, 200)
	cmds = e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)
	if len(cmds) != 1 {
		t.Fatalf("the dependent task must start now: %v", cmds)
	}
	// cancel the second
	x2 := cmds[0].(map[string]any)["execution_id"].(string)
	e.call(m.token, "POST", "/collector/commands/"+x2+"/ack", map[string]any{"accepted": true}, 204)
	e.call(e.admin, "POST", "/executions/"+x2+"/cancel", nil, 202)
	e.call(e.admin, "POST", "/executions/"+x2+"/cancel", nil, 409)
	cmds = e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)
	if len(cmds) != 1 || cmds[0].(map[string]any)["type"] != "cancel" {
		t.Fatalf("cancel command: %v", cmds)
	}
	e.call(m.token, "POST", "/collector/commands/"+cmds[0].(map[string]any)["id"].(string)+"/ack", map[string]any{"accepted": true}, 204)
	ex2 := uuid.MustParse(x2)
	m.send(m.event(ev{typ: event.ExecutionUpdated, exec: &ex2, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusCancelled}}))
	if s := e.get("/tasks/" + second["id"].(string)); s["status"] != "INTERRUPTED" {
		t.Errorf("status %v", s["status"])
	}
	// resume the first session
	r := e.call(e.admin, "POST", "/sessions/"+m.sid(ext).String()+"/resume", map[string]any{"prompt": "Go on"}, 202)
	if r["resume"] != true || r["attempt"] != 2.0 {
		t.Errorf("resume: %v", r)
	}
}

func TestSecurity(t *testing.T) {
	e := newEnv(t)
	a, b := e.machine("a", false), e.machine("b", false)
	viewer := e.token("viewer", nil)
	for _, r := range e.s.Routes() {
		if r.access == public {
			continue
		}
		path := regexp.MustCompile(`\{[a-z_]+\}`).ReplaceAllString(r.Path, uuid.NewString())
		e.call("", r.Method, path, nil, 401)
		if r.access != readers {
			e.call(viewer, r.Method, path, nil, 403)
		}
		if r.access != collectors {
			e.call(a.token, r.Method, path, nil, 403)
		}
	}
	// a collector cannot write about another machine, or act as a person
	x := b.event(ev{typ: event.SessionStarted, session: "s", at: time.Now()})
	if r := a.send(x); len(r["rejected"].([]any)) != 1 {
		t.Errorf("event of another machine: %v", r)
	}
	y := a.event(ev{typ: event.ApprovalResolved, session: "s", at: time.Now(), basis: event.User, payload: event.ApprovalResolution{ApprovalID: uuid.New(), Status: event.ApprovalApproved}})
	if r := a.send(y); len(r["rejected"].([]any)) != 1 {
		t.Errorf("forged approval: %v", r)
	}
	if n := len(items(e.get("/dead-letters"))); n != 2 {
		t.Errorf("dead letters: %d", n)
	}
	// wrong host, and cross-site use of a cookie
	do := func(change func(*http.Request)) int {
		req, _ := http.NewRequest("POST", e.url+"/api/v1/auth/login-codes", nil)
		change(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if c := do(func(r *http.Request) { r.Host = "evil.example"; r.Header.Set("Authorization", "Bearer "+e.admin) }); c != 421 {
		t.Errorf("foreign host: %d", c)
	}
	code, _, _, err := CreateLoginCode(context.Background(), e.pool, e.url)
	if err != nil {
		t.Fatal(err)
	}
	login := func() *http.Response {
		req, _ := http.NewRequest("POST", e.url+"/api/v1/auth/login", strings.NewReader(`{"secret":"`+code+`"}`))
		req.Header.Set("Origin", e.url)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	res := login()
	if res.StatusCode != 200 || len(res.Cookies()) != 1 || !res.Cookies()[0].HttpOnly {
		t.Fatalf("login: %d", res.StatusCode)
	}
	if again := login(); again.StatusCode != 401 {
		t.Errorf("a login code works twice: %d", again.StatusCode)
	}
	ck := res.Cookies()[0]
	if c := do(func(r *http.Request) { r.AddCookie(ck); r.Header.Set("Origin", "http://evil.example") }); c != 403 {
		t.Errorf("cross-origin: %d", c)
	}
	if c := do(func(r *http.Request) { r.AddCookie(ck) }); c != 403 {
		t.Errorf("no origin with a cookie: %d", c)
	}
	if c := do(func(r *http.Request) { r.AddCookie(ck); r.Header.Set("Origin", e.url) }); c != 201 {
		t.Errorf("same origin: %d", c)
	}
}

func TestMCP(t *testing.T) {
	e := newEnv(t)
	other := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Other"}, 201)
	foreign := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Foreign", "workspace_id": other["id"]}, 201)
	ws := store.Inbox
	tok := e.token("mcp", &ws)
	call := func(want int, tool string, args map[string]any) map[string]any {
		t.Helper()
		r := e.call(tok, "POST", "/mcp/call", map[string]any{"tool": tool, "arguments": args}, want)
		x, _ := r["result"].(map[string]any)
		return x
	}
	sid := call(200, "register_session", map[string]any{"title": "Plan the trip", "client": "claude-app"})["session_id"]
	tid := call(200, "create_task", map[string]any{"title": "Research", "session_id": sid, "status": "RUNNING"})["task_id"]
	sub := call(200, "create_subtask", map[string]any{"title": "Read", "parent_task_id": tid, "acceptance_criteria": []string{"Two sources"}})["task_id"]
	ag := call(200, "register_agent", map[string]any{"session_id": sid, "name": "reader", "task_id": sub})["agent_id"]
	call(200, "report_activity", map[string]any{"session_id": sid, "agent_id": ag, "activity": "Reading"})
	call(200, "report_progress", map[string]any{"task_id": tid, "progress": 0.4, "note": "two of five"})
	call(400, "report_progress", map[string]any{"task_id": tid, "progress": 1.4})
	call(200, "report_blocker", map[string]any{"task_id": tid, "reason": "Need a date", "needs_user": true})
	call(200, "update_task", map[string]any{"task_id": tid, "status": "RUNNING", "plan": "1. read"})
	call(200, "attach_artifact", map[string]any{"task_id": tid, "title": "Notes", "content": "abc"})
	if s := call(200, "complete_task", map[string]any{"task_id": sub}); s["status"] != "WAITING_FOR_USER" {
		t.Errorf("open criteria: %v", s["status"])
	}
	if s := call(200, "complete_task", map[string]any{"task_id": tid, "result": "done"}); s["status"] != "COMPLETED" {
		t.Errorf("complete: %v", s["status"])
	}
	call(200, "get_task", map[string]any{"task_id": tid})
	call(200, "list_tasks", nil)
	call(200, "get_workspace_context", nil)
	call(400, "get_task", map[string]any{"task_id": foreign["id"]})
	call(400, "complete_task", map[string]any{"task_id": foreign["id"]})
	call(400, "create_subtask", map[string]any{"title": "x", "parent_task_id": foreign["id"]})
	call(400, "nothing", nil)
	d := e.get("/tasks/" + tid.(string))
	if d["origin"] != "mcp" || d["status_basis"] != "reported" || len(d["sessions"].([]any)) != 1 {
		t.Errorf("task: %v %v", d["origin"], d["status_basis"])
	}
	if n := len(items(e.get("/machines"))); n != 0 {
		t.Error("the virtual machine is listed")
	}
	e.get("/sessions/" + sid.(string))
	e.get("/graph?session_id=" + sid.(string))
}

func TestWorkers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	m := e.machine("laptop", true)
	m.send(m.story("s1", time.Now().Add(-time.Minute))...)
	ap, past := uuid.New(), time.Now().Add(-5*time.Second)
	m.send(m.event(ev{typ: event.ApprovalRequested, session: "s1", at: time.Now().Add(-30 * time.Second), payload: event.ApprovalRequest{ApprovalID: ap, ToolName: "Bash", Decidable: true, ExpiresAt: &past}}))
	if err := e.s.expireApprovals(ctx); err != nil {
		t.Fatal(err)
	}
	if a := items(e.get("/approvals"))[0]; a["status"] != "EXPIRED" {
		t.Errorf("approval %v", a["status"])
	}
	// an unaccepted lease goes back to the queue
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "T", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work"}}, 201)
	e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)
	exec(t, e, `UPDATE executions SET lease_until = now() - interval '1 second'`)
	if err := e.s.leases(ctx); err != nil {
		t.Fatal(err)
	}
	c := e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)
	if len(c) != 1 {
		t.Fatalf("the run was not offered again: %v", c)
	}
	e.call(m.token, "POST", "/collector/commands/"+c[0].(map[string]any)["id"].(string)+"/ack", map[string]any{"accepted": true}, 204)
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '20 minutes' WHERE NOT virtual`)
	if err := e.s.leases(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.s.offlineMachines(ctx); err != nil {
		t.Fatal(err)
	}
	if s := e.get("/tasks/" + task["id"].(string)); s["status"] != "INTERRUPTED" {
		t.Errorf("status %v", s["status"])
	}
	exec(t, e, `UPDATE sessions SET last_activity_at = now() - interval '2 hours', status_at = now() - interval '2 hours'`)
	if err := e.s.staleSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if s := items(e.get("/sessions"))[0]; s["status"] != "STALE" {
		t.Errorf("status %v", s["status"])
	}
	// an agent that an old step woke afterwards does not count as working
	exec(t, e, `UPDATE agents SET status = 'RUNNING', last_activity_at = now() - interval '2 hours', status_at = now() - interval '2 hours'`)
	if err := e.s.staleSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.get("/sessions?limit=1"); items(n)[0]["active_agent_count"] != 0.0 {
		t.Errorf("a quiet session has working agents: %v", items(n)[0]["active_agent_count"])
	}
	// new activity brings it back
	m.send(m.event(ev{typ: event.ToolStarted, session: "s1", tool: "t9", at: time.Now(), payload: event.Tool{Name: "Read"}}))
	if s := items(e.get("/sessions"))[0]; s["status"] != "ACTIVE" {
		t.Errorf("status %v", s["status"])
	}
	exec(t, e, `UPDATE events SET occurred_at = now() - interval '100 days' WHERE event_type = 'file.read'`)
	if err := e.s.Retention(ctx); err != nil { // no limit by default
		t.Fatal(err)
	}
	var old int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE event_type = 'file.read'`).Scan(&old); err != nil || old == 0 {
		t.Errorf("old events were removed without a limit: %d %v", old, err)
	}
	limit := defaultSettings()
	limit.RetentionDays = 90
	e.s.settings.v = &limit
	if err := e.s.Retention(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.Replay(ctx, e.pool, false); err != ingest.ErrPartial {
		t.Errorf("replay after retention: %v", err)
	}
}

func exec(t *testing.T, e *env, sql string) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql); err != nil {
		t.Fatal(err)
	}
}

func TestStreamResumes(t *testing.T) {
	old := pingEvery
	pingEvery = 50 * time.Millisecond
	t.Cleanup(func() { pingEvery = old }) // after the server of newEnv has stopped
	e := newEnv(t)
	m := e.machine("laptop", false)
	m.send(m.story("s1", time.Now().Add(-time.Minute))...)
	var seq int64
	if err := e.pool.QueryRow(context.Background(), `SELECT max(seq) - 3 FROM events`).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.url+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+e.admin)
	req.Header.Set("Last-Event-ID", itoa(int(seq)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	go func() {
		time.Sleep(200 * time.Millisecond)
		m.send(m.end("s1", time.Now()))
	}()
	buf, got := make([]byte, 64<<10), ""
	for !strings.Contains(got, `"session.ended"`) {
		n, err := res.Body.Read(buf)
		if err != nil {
			t.Fatalf("stream: %v after %s", err, got)
		}
		got += string(buf[:n])
	}
	if !strings.Contains(got, "event: ping\ndata: {}\n\n") {
		t.Error("no ping that a browser can see")
	}
	if n := strings.Count(got, `"event_type"`); n != 4 {
		t.Errorf("%d events, want the 3 missed ones and the new one: %s", n, got)
	}
}

// Two machines may use the same provider session ID, and each runs only its own work.
func TestSeveralMachines(t *testing.T) {
	e := newEnv(t)
	a, b := e.machine("a", true), e.machine("b", true)
	now := time.Now()
	for _, m := range []*machine{a, b} {
		m.send(m.event(ev{typ: event.SessionStarted, session: "same", at: now, payload: event.Session{Cwd: "/work/app", Status: event.SessionActive}}))
	}
	got := map[string]bool{}
	for _, s := range items(e.get("/sessions")) {
		got[s["machine"].(map[string]any)["id"].(string)] = true
	}
	if len(got) != 2 || len(items(e.get("/sessions?machine_id="+a.id.String()))) != 1 {
		t.Errorf("sessions of machines %v", got)
	}
	e.call(b.token, "POST", "/collector/register", map[string]any{"machine_id": a.id, "hostname": "b", "os": "linux", "arch": "arm64", "version": "test"}, 409)

	cfg := map[string]any{"provider": "fake", "machine_id": a.id, "cwd": "/work/app"}
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "For a", "run": true, "exec_config": cfg}, 201)
	commands := func(m *machine) []any {
		return e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)
	}
	if n := len(commands(b)); n != 0 {
		t.Errorf("machine b got %d commands of machine a", n)
	}
	mine := commands(a)
	if len(mine) != 1 {
		t.Fatalf("machine a got %d commands", len(mine))
	}
	cmd := mine[0].(map[string]any)
	e.call(b.token, "POST", "/collector/commands/"+cmd["id"].(string)+"/ack", map[string]any{"accepted": false, "reason": "x"}, 404)

	// b reports a result for the run of a
	exec := uuid.MustParse(cmd["execution_id"].(string))
	ext := cmd["spec"].(map[string]any)["external_session_id"].(string)
	b.send(b.event(ev{typ: event.ExecutionUpdated, session: ext, exec: &exec, at: now, basis: event.Measured, payload: event.Execution{Status: event.StatusCompleted}}))
	if s := e.get("/tasks/" + task["id"].(string))["status"]; s != "QUEUED" {
		t.Errorf("another machine changed the task to %v", s)
	}
}
