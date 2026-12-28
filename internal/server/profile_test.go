package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/store"
)

type obj = map[string]any

const (
	profileKey   = "sk-ant-synthetic0000000000000000"
	profileToken = "ghp_synthetic00000000000000000000000000"
)

var wholeProfile = obj{"include": obj{"roles": true, "workflows": true, "workspaces": true, "projects": true, "settings": true}}

func (e *env) put(path string, body obj) string {
	e.t.Helper()
	id := uuid.NewString()
	e.call(e.admin, "PUT", path+id, body, 200)
	return id
}

func (e *env) export(body obj) obj {
	e.t.Helper()
	return e.call(e.admin, "POST", "/profile/export", body, 200)["file"].(obj)
}

func (e *env) preview(in obj) obj {
	e.t.Helper()
	return e.call(e.admin, "POST", "/profile/preview", in, 200)
}

// load previews and imports the same thing.
func (e *env) load(in obj) (preview obj, results map[string]obj) {
	e.t.Helper()
	preview = e.preview(in)
	body := obj{"digest": preview["digest"]}
	for k, v := range in {
		body[k] = v
	}
	results = map[string]obj{}
	for _, x := range e.call(e.admin, "POST", "/profile/import", body, 200)["results"].([]any) {
		results[x.(obj)["key"].(string)] = x.(obj)
	}
	return preview, results
}

// entry finds an item of a preview by its kind and its name in the file.
func entry(t testing.TB, preview obj, kind, name string) obj {
	t.Helper()
	for _, x := range preview["items"].([]any) {
		if x := x.(obj); x["kind"] == kind && x["name"] == name {
			return x
		}
	}
	t.Fatalf("no %s %s in %v", kind, name, preview["items"])
	return nil
}

func (e *env) find(path, name string) obj {
	e.t.Helper()
	l := e.get(strings.TrimPrefix(path, "factory:"))
	key := "items"
	if path == "/factory" {
		key = "workflows"
	}
	for _, x := range l[key].([]any) {
		if x := x.(obj); x["name"] == name {
			return x
		}
	}
	e.t.Fatalf("no %s in %s", name, path)
	return nil
}

func (e *env) roleBy(key string) obj {
	e.t.Helper()
	for _, x := range e.get("/factory")["roles"].([]any) {
		if x := x.(obj); x["key"] == key {
			return x
		}
	}
	return nil
}

func (e *env) counts() [4]int {
	e.t.Helper()
	f := e.get("/factory")
	return [4]int{len(f["roles"].([]any)), len(f["workflows"].([]any)), len(items(e.get("/workspaces"))), len(items(e.get("/projects")))}
}

func dbaRole() obj {
	return obj{"key": "dba", "name": "DBA", "description": "Knows databases", "instructions": "Be careful", "model": "@strong", "effort": "high", "read_only": true, "subagent": false, "tools": []string{"Read"}, "skills": []string{"sql"}}
}

// filled makes a setup with something of everything.
func filled(t testing.TB) (e *env, ws string) {
	e = newEnv(t)
	m := e.machine("desk", true)
	e.put("/factory/roles/", dbaRole())
	flow := e.put("/factory/workflows/", obj{"name": "Migrate", "description": "Safely", "stages": []any{
		obj{"key": "plan", "name": "Plan", "role": "architect", "instructions": "Plan it", "gate": true},
		obj{"key": "do", "name": "Do", "role": "dba", "instructions": "Do it", "after": []string{"plan"}, "verdict": true}}})
	ws = e.call(e.admin, "POST", "/workspaces", obj{"name": "Shop", "description": "The shop", "rules": "Be kind", "knowledge": []any{obj{"path": "/shared/handbook", "about": "How we work"}},
		"settings": obj{"max_concurrent_executions": 2, "default_permission_mode": "ask", "execution_enabled": true}}, 201)["id"].(string)
	e.put("/projects/", obj{"workspace_id": ws, "name": "App", "description": "The app", "machine_id": m.id, "root": "/work/app", "rules": "Never deploy", "model": "big", "subagent_model": "small", "workflow_id": flow,
		"role_agents": obj{"dba": "app-dba"}, "knowledge": []any{obj{"path": "docs", "about": "Start here", "title": "Docs", "group": "Main", "first": true}, obj{"path": "/work/app/adr", "about": ""}, obj{"path": "/elsewhere/specs", "about": "Specs"}}})
	e.call(e.admin, "POST", "/workspaces", obj{"name": "Other"}, 201)
	return e, ws
}

func mapped(file obj, m *machine) obj {
	return obj{"file": file, "paths": []any{obj{"from": "/work", "to": "/work/new", "machine_id": m.id}, obj{"from": "/shared/", "to": "/srv/shared", "machine_id": nil}}}
}

func TestProfileMovesToAnotherMachine(t *testing.T) {
	a, _ := filled(t)
	a.call(a.admin, "PUT", "/settings", obj{"retention_days": 30, "raw_retention_days": 1, "max_concurrent_executions": 9, "approval_timeout_sec": 700, "stale_after_min": 40, "attachment_days": 1, "notify": obj{"approval": false}}, 200)
	file := a.export(wholeProfile)
	if s := file["settings"].(obj); s["retention_days"] != nil || s["attachment_days"] != nil || s["max_concurrent_executions"] != 9.0 {
		t.Errorf("settings of the file: %v", s)
	}
	b := newEnv(t)
	m := b.machine("laptop", true)

	// Without a place here the project has no folder, and nothing points at the old one.
	p := b.preview(obj{"file": file})
	if got := len(p["paths"].([]any)); got != 3 {
		t.Fatalf("paths: %v", p["paths"])
	}
	for _, x := range p["paths"].([]any) {
		if x := x.(obj); x["to"] != nil || x["allowed"] != nil {
			t.Errorf("a path was guessed: %v", x)
		}
	}
	if root := p["paths"].([]any)[0].(obj); root["from"] != "/work/app" || root["kind"] != "root" || root["machine_name"] != "desk" || len(root["used_by"].([]any)) != 1 {
		t.Errorf("root: %v", root)
	}
	if w := p["warnings"].([]any); len(w) != 5 { // the folder, three sources and that of the workspace
		t.Errorf("warnings: %v", w)
	}

	in := mapped(file, m)
	p = b.preview(in)
	if x := p["paths"].([]any)[0].(obj); x["to"] != "/work/new/app" || x["allowed"] != true || x["machine_id"] != m.id.String() {
		t.Errorf("mapped root: %v", x)
	}
	var rules []string
	for _, x := range p["permissions"].([]any) {
		x := x.(obj)
		rules = append(rules, x["what"].(string)+"="+x["value"].(string))
	}
	for _, want := range []string{"rules=Be kind", "rules=Never deploy", "instructions=Be careful", "tools=Read", "stage_instructions=Do it", "default_permission_mode=ask", "execution_enabled=Yes", "max_concurrent_executions=2", "root=/work/new/app", "edits_files=No"} {
		if !slices.Contains(rules, want) {
			t.Errorf("the person does not see %q in %q", want, rules)
		}
	}
	if x := entry(t, p, "settings", "Settings"); x["choice"] != "skip" || x["state"] != "different" {
		t.Errorf("settings: %v", x)
	}
	if x := entry(t, p, "workflow", "Migrate"); x["state"] != "new" || x["choice"] != "add" {
		t.Errorf("workflow: %v", x)
	}
	before := b.counts()
	if before != [4]int{10, 3, 1, 0} {
		t.Fatalf("the preview changed something: %v", before)
	}
	_, res := b.load(in)
	if got := b.counts(); got != [4]int{11, 4, 3, 1} {
		t.Fatalf("after the import: %v %v", got, res)
	}
	if r := b.roleBy("dba"); r["subagent"] != false || r["read_only"] != true || r["effort"] != "high" {
		t.Errorf("role: %v", r)
	}
	ws, flow, app := b.find("/workspaces", "Shop"), b.find("/factory", "Migrate"), b.find("/projects", "App")
	if ws["rules"] != "Be kind" || ws["settings"].(obj)["max_concurrent_executions"] != 2.0 || ws["knowledge"].([]any)[0].(obj)["path"] != "/srv/shared/handbook" {
		t.Errorf("workspace: %v", ws)
	}
	if g := flow["stages"].([]any); g[0].(obj)["gate"] != true || g[1].(obj)["verdict"] != true || g[1].(obj)["after"].([]any)[0] != "plan" {
		t.Errorf("stages: %v", g)
	}
	if app["workspace_id"] != ws["id"] || app["workflow_id"] != flow["id"] || app["root"] != "/work/new/app" || app["machine_id"] != m.id.String() || app["model"] != "big" || app["role_agents"].(obj)["dba"] != "app-dba" {
		t.Errorf("project: %v", app)
	}
	k := app["knowledge"].([]any)
	if len(k) != 2 || k[0].(obj)["path"] != "docs" || k[0].(obj)["title"] != "Docs" || k[0].(obj)["first"] != true || k[1].(obj)["path"] != "/work/new/app/adr" {
		t.Errorf("knowledge: %v", k)
	}
	if s := b.get("/settings"); s["max_concurrent_executions"] != 3.0 {
		t.Errorf("settings were replaced without a choice: %v", s)
	}
	var audits int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE action = 'profile.import'`).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("audit: %d %v", audits, err)
	}

	// The same file again, also without the paths: all is known.
	for _, again := range []obj{in, {"file": file}} {
		p, res := b.load(again)
		for _, x := range p["items"].([]any) {
			if x := x.(obj); x["kind"] != "settings" && x["state"] != "same" {
				t.Errorf("again: %v", x)
			}
		}
		if res["project:1"]["state"] != "same" || b.counts() != [4]int{11, 4, 3, 1} {
			t.Errorf("doubles: %v %v", b.counts(), res)
		}
	}

	// Settings only when chosen, and never the retention.
	b.load(obj{"file": file, "choices": obj{"settings:1": "replace"}})
	if s := b.get("/settings"); s["max_concurrent_executions"] != 9.0 || s["retention_days"] != 0.0 || s["attachment_days"] != 30.0 || s["notify"].(obj)["approval"] != false || s["notify"].(obj)["task_failed"] != true {
		t.Errorf("settings: %v", s)
	}
}

func TestProfileFindsRenamedItemsAndGoesBack(t *testing.T) {
	a, _ := filled(t)
	file := a.export(wholeProfile)
	b := newEnv(t)
	m := b.machine("laptop", true)
	b.load(mapped(file, m))

	app := b.find("/projects", "App")
	app["name"], app["rules"] = "My app", "Mine"
	b.call(b.admin, "PUT", "/projects/"+app["id"].(string), app, 200)
	b.call(b.admin, "PATCH", "/workspaces/"+app["workspace_id"].(string), obj{"name": "My shop"}, 200)
	p, res := b.load(obj{"file": file})
	if x := entry(t, p, "project", "App"); x["state"] != "different" || x["choice"] != "skip" || len(x["changes"].([]any)) != 1 || x["changes"].([]any)[0].(obj)["before"] != "Mine" {
		t.Errorf("renamed project: %v", x)
	}
	if x := entry(t, p, "workspace", "Shop"); x["state"] != "same" {
		t.Errorf("renamed workspace: %v", x)
	}
	if b.counts() != [4]int{11, 4, 3, 1} || res["project:1"]["state"] != "skipped" || b.find("/projects", "My app")["rules"] != "Mine" {
		t.Errorf("skip changed something: %v", res)
	}
	b.load(obj{"file": file, "choices": obj{"project:1": "replace"}})
	if x := b.find("/projects", "My app"); x["rules"] != "Never deploy" || x["id"] != app["id"] || x["root"] != "/work/new/app" {
		t.Errorf("replaced: %v", x)
	}

	// Back on the first machine the items are those from which they came.
	back := b.export(wholeProfile)
	p = a.preview(obj{"file": back})
	if x := entry(t, p, "project", "My app"); x["state"] != "different" || x["existing"].(obj)["name"] != "App" || x["existing"].(obj)["id"] != file["projects"].([]any)[0].(obj)["origin_id"] {
		t.Errorf("back: %v", x)
	}
	if x := entry(t, p, "role", "DBA"); x["state"] != "same" {
		t.Errorf("back: %v", x)
	}
}

func TestProfileFolderIsLeftOut(t *testing.T) {
	a, _ := filled(t)
	file := a.export(wholeProfile)
	b := newEnv(t)
	m := b.machine("laptop", true)
	in := mapped(file, m)
	in["paths"] = append(in["paths"].([]any), obj{"from": "/elsewhere", "to": "/srv/else"})
	b.load(in)
	if p := b.preview(obj{"file": file}); entry(t, p, "project", "App")["state"] != "same" {
		t.Fatalf("not proposed: %v", p["paths"])
	}
	out := obj{"file": file, "paths": []any{obj{"from": "/work/app", "to": nil}, obj{"from": "/elsewhere/specs", "to": nil}, obj{"from": "/shared", "to": nil, "machine_id": nil}},
		"choices": obj{"project:1": "replace", "workspace:3": "replace"}}
	// Nothing is chosen here, so only the paths differ.
	quiet := obj{"file": file, "paths": out["paths"], "digest": b.preview(obj{"file": file})["digest"]}
	if e := b.call(b.admin, "POST", "/profile/import", quiet, 409)["error"].(obj); e["code"] != "changed" {
		t.Errorf("not part of the digest: %v", e)
	}
	p, _ := b.load(out)
	if len(p["paths"].([]any)) != 3 {
		t.Errorf("paths: %v", p["paths"])
	}
	for _, x := range p["paths"].([]any) {
		if x := x.(obj); x["to"] != nil || x["machine_id"] != nil {
			t.Errorf("a proposal won: %v", x)
		}
	}
	text := strings.Join(strs(p["warnings"]), "\n")
	for _, want := range []string{"without its folder /work/app", "the source docs is left out", "the source /elsewhere/specs is left out", "the source /shared/handbook is left out"} {
		if !strings.Contains(text, want) {
			t.Errorf("no warning %q in %s", want, text)
		}
	}
	if x := b.find("/projects", "App"); x["root"] != nil || x["machine_id"] != nil || len(x["knowledge"].([]any)) != 0 {
		t.Errorf("project: %v", x)
	}
	if x := b.find("/workspaces", "Shop"); len(x["knowledge"].([]any)) != 0 {
		t.Errorf("workspace: %v", x)
	}
	// Leaving out one folder also counts inside of one that is mapped.
	in["paths"] = []any{obj{"from": "/work", "to": "/work/new", "machine_id": m.id}, obj{"from": "/work/app", "to": nil}}
	if x := pathOf(b.preview(in), "/work/app"); x["to"] != nil {
		t.Errorf("inside of a mapped folder: %v", x)
	}
}

func pathOf(preview obj, from string) obj {
	for _, x := range preview["paths"].([]any) {
		if x := x.(obj); x["from"] == from {
			return x
		}
	}
	return nil
}

func TestProfileCopies(t *testing.T) {
	a, _ := filled(t)
	file := a.export(wholeProfile)
	b := newEnv(t)
	m := b.machine("laptop", true)
	own := dbaRole()
	own["instructions"] = "Mine"
	b.put("/factory/roles/", own)
	b.put("/factory/workflows/", obj{"name": "migrate", "description": "", "stages": []any{obj{"key": "one", "name": "One", "role": "dba", "instructions": ""}}})
	ws := b.call(b.admin, "POST", "/workspaces", obj{"name": "SHOP"}, 201)["id"]
	b.put("/projects/", obj{"workspace_id": ws, "name": "App"})

	in := mapped(file, m)
	p, _ := b.load(in)
	for _, x := range []obj{entry(t, p, "role", "DBA"), entry(t, p, "workflow", "Migrate"), entry(t, p, "workspace", "Shop"), entry(t, p, "project", "App")} {
		if x["state"] != "different" || x["choice"] != "skip" {
			t.Errorf("not skipped: %v", x)
		}
	}
	if b.roleBy("dba")["instructions"] != "Mine" {
		t.Error("something was replaced without a choice")
	}
	choices := obj{}
	for _, x := range []obj{entry(t, p, "role", "DBA"), entry(t, p, "workflow", "Migrate"), entry(t, p, "workspace", "Shop")} {
		choices[x["key"].(string)] = "copy"
	}
	in["choices"] = choices
	_, _ = b.load(in)
	want := b.counts()
	if want != [4]int{12, 5, 4, 2} {
		t.Fatalf("copies: %v", want)
	}
	shop, flow := b.find("/workspaces", "Shop 2"), b.find("/factory", "Migrate 2")
	if r := b.roleBy("dba-2"); r == nil || r["instructions"] != "Be careful" || r["name"] != "DBA 2" {
		t.Fatalf("role: %v", r)
	}
	if g := flow["stages"].([]any)[1].(obj); g["role"] != "dba-2" {
		t.Errorf("the copy uses the role of somebody else: %v", g)
	}
	var app obj
	for _, x := range items(b.get("/projects")) {
		if x["workspace_id"] == shop["id"] {
			app = x
		}
	}
	if app == nil || app["name"] != "App" || app["workflow_id"] != flow["id"] || app["role_agents"].(obj)["dba-2"] != "app-dba" {
		t.Errorf("project of the copy: %v", app)
	}
	// Even the same choice again makes no second copy.
	if p, _ := b.load(in); b.counts() != want || entry(t, p, "workspace", "Shop")["state"] != "same" {
		t.Errorf("a second copy: %v", b.counts())
	}

	// A built-in workflow stays as it is, but may be copied.
	for _, x := range file["workflows"].([]any) {
		if x := x.(obj); x["origin_id"] == factoryFlow {
			x["description"] = "Changed"
		}
	}
	for _, x := range b.preview(obj{"file": file})["items"].([]any) {
		if x := x.(obj); x["kind"] == "workflow" && x["state"] == "different" && slices.Contains(x["choices"].([]any), any("replace")) {
			t.Errorf("a built-in workflow can be replaced: %v", x)
		}
	}
}

func TestProfileInboxIsNeverMadeAgain(t *testing.T) {
	a := newEnv(t)
	a.call(a.admin, "PATCH", "/workspaces/"+store.Inbox.String(), obj{"rules": "Sort me"}, 200)
	a.put("/projects/", obj{"workspace_id": store.Inbox, "name": "Loose"})
	file := a.export(wholeProfile)
	b := newEnv(t)
	p, _ := b.load(obj{"file": file, "choices": obj{"workspace:1": "copy"}})
	if x := entry(t, p, "workspace", "Inbox"); x["choice"] != "skip" || len(x["choices"].([]any)) != 2 {
		t.Errorf("inbox: %v", x)
	}
	if b.find("/projects", "Loose")["workspace_id"] != store.Inbox.String() || len(items(b.get("/workspaces"))) != 1 {
		t.Error("the project is not in Inbox")
	}
	fake := obj{"format": profileFormat, "version": 1, "workspaces": []any{obj{"origin_id": uuid.New(), "name": "inbox"}}}
	if x := entry(t, b.preview(obj{"file": fake}), "workspace", "inbox"); x["state"] != "invalid" {
		t.Errorf("another workspace is called Inbox: %v", x)
	}
}

func TestProfileOfOneWorkspace(t *testing.T) {
	a, ws := filled(t)
	a.put("/projects/", obj{"workspace_id": store.Inbox, "name": "Private"})
	f := a.export(obj{"workspace_ids": []string{ws}, "include": obj{"workspaces": true, "projects": true}})
	if len(f["workspaces"].([]any)) != 1 || len(f["projects"].([]any)) != 1 || len(f["roles"].([]any)) != 0 || f["settings"] != nil {
		t.Fatalf("file: %v", f)
	}
	b := newEnv(t)
	p, _ := b.load(obj{"file": f})
	text := strings.Join(strs(p["warnings"]), "\n")
	if !strings.Contains(text, "uses the workflow Migrate") || !strings.Contains(text, "neither here nor imported: dba") {
		t.Errorf("warnings: %s", text)
	}
	if x := b.find("/projects", "App"); x["workflow_id"] != nil || x["root"] != nil || x["machine_id"] != nil || len(x["knowledge"].([]any)) != 0 {
		t.Errorf("project: %v", x)
	}
	a.call(a.admin, "POST", "/profile/export", obj{"workspace_ids": []any{uuid.New()}, "include": obj{"projects": true}}, 400)
	a.call(a.admin, "POST", "/profile/export", obj{}, 400)
	// A project whose workspace is left out has no place.
	p = newEnv(t).preview(obj{"file": f, "choices": obj{"workspace:1": "skip"}})
	if x := entry(t, p, "project", "App"); x["state"] != "invalid" || len(x["problems"].([]any)) != 1 {
		t.Errorf("project without a workspace: %v", x)
	}
}

func strs(v any) (out []string) {
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestProfileImportNeedsWhatWasShown(t *testing.T) {
	a, _ := filled(t)
	file := a.export(wholeProfile)
	b := newEnv(t)
	m := b.machine("laptop", true)
	in := mapped(file, m)
	digest := b.preview(in)["digest"]
	send := func(change obj, want int) obj {
		t.Helper()
		body := obj{"digest": digest}
		for _, x := range []obj{in, change} {
			for k, v := range x {
				body[k] = v
			}
		}
		return b.call(b.admin, "POST", "/profile/import", body, want)
	}
	other := obj{}
	raw, _ := json.Marshal(file)
	_ = json.Unmarshal(raw, &other)
	other["workspaces"].([]any)[1].(obj)["rules"] = "Delete everything"
	for name, c := range map[string]obj{"no digest": {"digest": ""}, "file": {"file": other}, "paths": {"paths": []any{}}, "choices": {"choices": obj{"project:1": "skip"}}} {
		if e := send(c, 409)["error"].(obj); e["code"] != "changed" {
			t.Errorf("%s: %v", name, e)
		}
	}
	b.put("/factory/roles/", obj{"key": "own", "name": "Own", "description": "x", "instructions": "x"})
	if e := send(nil, 409)["error"].(obj); e["code"] != "changed" {
		t.Errorf("the setup changed: %v", e)
	}
	if b.counts() != [4]int{11, 3, 1, 0} {
		t.Errorf("a refused import left something: %v", b.counts())
	}

	// Somebody else is just saving. The import waits, and then sees it.
	digest = b.preview(in)["digest"]
	tx, err := b.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `UPDATE agent_roles SET instructions = 'Changed meanwhile' WHERE key = 'own'`); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		body, _ := json.Marshal(obj{"file": in["file"], "paths": in["paths"], "digest": digest})
		req, _ := http.NewRequest("POST", b.url+"/api/v1/profile/import", strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+b.admin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- 0
			return
		}
		res.Body.Close()
		done <- res.StatusCode
	}()
	select {
	case code := <-done:
		t.Fatalf("the import did not wait: %d", code)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 409 {
		t.Errorf("concurrent edit: %d", code)
	}
}

func TestProfileNameThatIsTakenHere(t *testing.T) {
	a, _ := filled(t)
	file := a.export(wholeProfile)
	b := newEnv(t)
	m := b.machine("laptop", true)
	twin := b.machine("laptop", true)
	b.load(mapped(file, m))
	b.put("/factory/workflows/", obj{"name": "Ship", "description": "", "stages": []any{obj{"key": "one", "name": "One", "role": "explorer", "instructions": ""}}})
	for _, x := range file["workflows"].([]any) {
		if x := x.(obj); x["name"] == "Migrate" {
			x["name"], x["description"] = "Ship", "New text"
		}
	}
	in := obj{"file": file, "choices": obj{"workflow:4": "replace"}, "paths": []any{obj{"from": "/work/app", "to": "/work/new/app", "machine_id": twin.id}}}
	p, _ := b.load(in)
	if x := b.find("/factory", "Migrate"); x["description"] != "New text" || !strings.Contains(strings.Join(strs(p["warnings"]), "\n"), "keeps its name") {
		t.Errorf("workflow: %v %v", x, p["warnings"])
	}
	if x := entry(t, p, "project", "App"); x["state"] != "different" || x["changes"].([]any)[0].(obj)["field"] != "machine" {
		t.Errorf("another machine of the same name: %v", x)
	}
}

func TestProfileIsAllOrNothing(t *testing.T) {
	a, _ := filled(t)
	b := newEnv(t)
	m := b.machine("laptop", true)
	exec(t, b, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	exec(t, b, `CREATE TRIGGER refuse BEFORE INSERT ON projects FOR EACH ROW EXECUTE FUNCTION refuse()`)
	in := mapped(a.export(wholeProfile), m)
	in["digest"] = b.preview(in)["digest"]
	b.call(b.admin, "POST", "/profile/import", in, 500)
	if b.counts() != [4]int{10, 3, 1, 0} {
		t.Errorf("half an import: %v", b.counts())
	}
}

func TestProfileHostileFile(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	head := func(more obj) obj {
		f := obj{"format": profileFormat, "version": 1}
		for k, v := range more {
			f[k] = v
		}
		return f
	}
	for name, f := range map[string]any{
		"text": "x", "null": nil, "list": []any{}, "other format": obj{"format": "x", "version": 1}, "no version": obj{"format": profileFormat},
		"newer": obj{"format": profileFormat, "version": 2}, "newer library": obj{"format": libraryFormat, "version": 2, "roles": []any{}},
		"no list": head(obj{"roles": obj{}}), "many": head(obj{"roles": make([]any, 501)}),
	} {
		got := e.call(e.admin, "POST", "/profile/preview", obj{"file": f}, 400)["error"].(obj)
		if strings.HasPrefix(name, "newer") && !strings.Contains(got["message"].(string), "Update Mission Control") {
			t.Errorf("%s: %v", name, got)
		}
	}
	e.call(e.admin, "POST", "/profile/preview", obj{"file": head(obj{"x": strings.Repeat("x", maxProfile)})}, 413)

	good := func(kind string, change obj) obj {
		x := map[string]obj{
			"roles":      dbaRole(),
			"workflows":  {"name": "W", "description": "", "stages": []any{obj{"key": "one", "name": "One", "role": "explorer", "instructions": ""}}},
			"workspaces": {"origin_id": uuid.New(), "name": "WS"},
			"projects":   {"origin_id": uuid.New(), "workspace_id": store.Inbox, "name": "P", "root": "/old/p"},
		}[kind]
		for k, v := range change {
			x[k] = v
		}
		return x
	}
	long := strings.Repeat("x", 50_001)
	for _, c := range []struct {
		name, kind string
		change     obj
	}{
		{"number as text", "roles", obj{"instructions": 5}}, {"tools as text", "roles", obj{"tools": "Bash"}}, {"bad model", "roles", obj{"model": "--evil"}}, {"bad key", "roles", obj{"key": "../x"}},
		{"long", "roles", obj{"instructions": long}}, {"NUL", "roles", obj{"instructions": "a\x00b"}}, {"bad tool", "roles", obj{"tools": []string{"a\nb"}}}, {"bad origin", "roles", obj{"origin_id": "x"}},
		{"unknown role", "workflows", obj{"stages": []any{obj{"key": "one", "name": "One", "role": "nobody", "instructions": ""}}}}, {"no stages", "workflows", obj{"stages": nil}},
		{"stages twice", "workflows", obj{"stages": []any{obj{"key": "a", "name": "A", "role": "explorer"}, obj{"key": "a", "name": "A", "role": "explorer"}}}},
		{"relative source", "workspaces", obj{"knowledge": []any{obj{"path": "docs"}}}}, {"many agents", "workspaces", obj{"settings": obj{"max_concurrent_executions": 1000}}},
		{"bad mode", "workspaces", obj{"settings": obj{"default_permission_mode": "a b\n"}}}, {"long name", "workspaces", obj{"name": long}},
		{"way out", "projects", obj{"knowledge": []any{obj{"path": "../../etc"}}}}, {"hidden way out", "projects", obj{"knowledge": []any{obj{"path": "docs/../../etc"}}}},
		{"Windows way out", "projects", obj{"knowledge": []any{obj{"path": `docs\..\..\etc`}}}}, {"relative root", "projects", obj{"root": "p"}},
		{"bad agent", "projects", obj{"role_agents": obj{"explorer": "a b"}}}, {"no name", "projects", obj{"name": " "}}, {"no workspace", "projects", obj{"workspace_id": uuid.New()}}, {"bad project model", "projects", obj{"model": "$(x)"}},
	} {
		in := obj{"file": head(obj{c.kind: []any{good(c.kind, nil), good(c.kind, c.change), 7}}), "choices": obj{strings.TrimSuffix(c.kind, "s") + ":2": "add"}}
		l := e.preview(in)["items"].([]any)
		if x := l[1].(obj); x["state"] != "invalid" || x["choice"] != "skip" || len(x["problems"].([]any)) == 0 {
			t.Errorf("%s: %.300v", c.name, x)
		}
		if l[0].(obj)["state"] != "new" || l[2].(obj)["state"] != "invalid" {
			t.Errorf("%s: spoils the others: %.300v", c.name, l[0])
		}
	}
	for _, in := range []obj{
		{"choices": obj{"role:9": "skip"}}, {"choices": obj{"role:1": "nuke"}}, {"paths": []any{obj{"from": "/a", "to": "b"}}}, {"paths": []any{obj{"from": "a", "to": "/b"}}},
		{"paths": []any{obj{"from": "/a", "to": "/b", "machine_id": uuid.New()}}}, {"paths": []any{obj{"from": "/a", "to": "/b"}, obj{"from": "/a/", "to": "/c"}}},
	} {
		in["file"] = head(obj{"roles": []any{dbaRole()}})
		e.call(e.admin, "POST", "/profile/preview", in, 400)
	}
	// ".." in a full path is resolved before it is compared with a folder.
	f := head(obj{"projects": []any{good("projects", obj{"knowledge": []any{obj{"path": "/old/p/../../etc"}}})}})
	_, _ = e.load(obj{"file": f, "paths": []any{obj{"from": "/old", "to": "/work", "machine_id": m.id}}, "surprise": true})
	if x := e.find("/projects", "P"); len(x["knowledge"].([]any)) != 0 || x["root"] != "/work/p" {
		t.Errorf("project: %v", x)
	}
	// What the person says goes before what the project here has. A folder that is not allowed
	// is shown. The machine decides again.
	p := e.preview(obj{"file": f, "paths": []any{obj{"from": "/old", "to": "/private", "machine_id": m.id}}})
	if x := p["paths"].([]any)[0].(obj); x["allowed"] != false {
		t.Errorf("not allowed: %v", x)
	}
}

func TestProfileHidesSecrets(t *testing.T) {
	a, ws := filled(t)
	a.call(a.admin, "PATCH", "/workspaces/"+ws, obj{"rules": "Use " + profileToken, "knowledge": []any{obj{"path": "/shared/handbook", "about": "password=hunter2hunter2"}}}, 200)
	role := dbaRole()
	role["key"], role["instructions"], role["tools"] = "ops", "The key is "+profileKey, []string{"Bash(curl " + profileKey + ")"}
	a.put("/factory/roles/", role)
	exec(t, a, `INSERT INTO settings (key, value) VALUES ('telegram', '{"home": 77, "note": "telegram-synthetic"}')`)
	out := a.call(a.admin, "POST", "/profile/export", wholeProfile, 200)
	raw, _ := json.Marshal(out)
	for _, s := range []string{profileKey, profileToken, "hunter2", "telegram", "amc_"} {
		if strings.Contains(string(raw), s) {
			t.Errorf("the file holds %q", s)
		}
	}
	for _, w := range []string{"tokens", "hash", "session", `"id"`} {
		if strings.Contains(string(raw), `"`+strings.Trim(w, `"`)+`":`) {
			t.Errorf("the file has the field %s", w)
		}
	}
	var where []string
	for _, x := range out["redacted"].([]any) {
		where = append(where, x.(obj)["where"].(string))
	}
	want := []string{"role ops: instructions", "role ops: tools[1]", "workspace Shop: knowledge[1].about", "workspace Shop: rules"}
	if slices.Sort(where); !slices.Equal(where, want) {
		t.Errorf("redacted: %q", where)
	}
	// Losing the only tool of a role must not give it all tools.
	for _, x := range out["file"].(obj)["roles"].([]any) {
		if x := x.(obj); x["key"] == "ops" && (len(x["tools"].([]any)) != 1 || x["tools"].([]any)[0] != "REDACTED") {
			t.Errorf("tools: %v", x["tools"])
		}
	}
	p := newEnv(t).preview(obj{"file": out["file"]})
	if text := strings.Join(strs(p["warnings"]), "\n"); !strings.Contains(text, "Workspace Shop: a secret was hidden") || entry(t, p, "role", "DBA")["state"] != "new" {
		t.Errorf("warnings: %s", text)
	}
}

// A field that is there twice must not get past the search for hidden characters.
func TestProfileFieldTwice(t *testing.T) {
	e := newEnv(t)
	file := func(rules string) json.RawMessage {
		return json.RawMessage(`{"format":"agent-mission-control-profile","version":1,"workspaces":[{"origin_id":"11111111-1111-4111-8111-111111111111","name":"Twice",` + rules + `}]}`)
	}
	if x := entry(t, e.preview(obj{"file": file(`"rules":"ok\u202e\udb40\udc64 evil"`)}), "workspace", "Twice"); x["state"] != "invalid" {
		t.Errorf("hidden characters: %v", x)
	}
	for _, rules := range []string{`"rules":"ok\u202e\udb40\udc64 evil","rules":null`, `"rules":"ok\u202e evil","rules":"fine"`} {
		p := e.preview(obj{"file": file(rules)})
		if x, _ := json.Marshal(p); strings.Contains(string(x), "evil") {
			t.Errorf("the preview shows the first field: %s", x)
		}
		e.call(e.admin, "POST", "/profile/import", obj{"file": file(rules), "digest": p["digest"]}, 200)
		if got := fmt.Sprint(e.sql(`SELECT coalesce(string_agg(rules, ''), '') FROM workspaces WHERE name = 'Twice'`)); strings.Contains(got, "evil") {
			t.Fatalf("hidden text was imported: %+q", got)
		}
	}
}

func TestProfileHidesSecretsInProse(t *testing.T) {
	a, ws := filled(t)
	rules := "Ask first.\nmật khẩu: Abc123!xyz\nThe password is Hunter2zz\nMật khẩu máy chủ là Hunter5zz.\nBot 123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw0\n\n| user | password |\n|---|---|\n| bob | Hunter3zz9 |\n\nBe kind."
	a.call(a.admin, "PATCH", "/workspaces/"+ws, obj{"rules": rules}, 200)
	h, err := newHider()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"The password is needed", "The password is at least 12 characters long", "Mật khẩu là bắt buộc", "Thuật toán băm mật khẩu là SHA-256", "The password hash is argon2id", "The password policy is ISO27001",
		"The password length is 12-characters", "The password service is http://auth:8080/v1", "pin: node@20.1.0", "secret: k8s/my-app-secret", "Session token: UUIDv4"} {
		if got, found := h.text(s, true); got != s || found != nil {
			t.Errorf("%q became %q: %q", s, got, found)
		}
	}
	role := dbaRole()
	role["key"], role["name"], role["description"] = "ops", "Ops", "Mat khau: Zx9!kkQQ"
	a.put("/factory/roles/", role)
	a.put("/factory/workflows/", obj{"name": "Leaky", "description": "", "stages": []any{obj{"key": "one", "name": "One", "role": "ops", "instructions": "Go.\npass: Qw3rty!9"}}})
	out := a.call(a.admin, "POST", "/profile/export", wholeProfile, 200)
	raw, _ := json.Marshal(out)
	for _, s := range []string{"Abc123", "Hunter2zz", "Hunter5zz", "AAHdqTcv", "Hunter3zz9", "Zx9!kkQQ", "Qw3rty"} {
		if strings.Contains(string(raw), s) {
			t.Errorf("the file holds %q", s)
		}
	}
	found := map[string]string{}
	for _, x := range out["redacted"].([]any) {
		found[x.(obj)["where"].(string)] = x.(obj)["detail"].(string)
	}
	if len(found) != 3 || found["role ops: description"] == "" || found["workflow Leaky: stages[1].instructions"] == "" || strings.Count(found["workspace Shop: rules"], "password") != 4 {
		t.Errorf("redacted: %q", found)
	}
	for _, x := range out["file"].(obj)["workspaces"].([]any) {
		if x := x.(obj); x["name"] == "Shop" && (!strings.HasPrefix(x["rules"].(string), "Ask first.\n") || !strings.HasSuffix(x["rules"].(string), "\nBe kind.")) {
			t.Errorf("the rest is gone too: %q", x["rules"])
		}
	}
}

// What comes with Mission Control has no secrets, so a search that finds some there is wrong.
func TestProfileKeepsOrdinaryText(t *testing.T) {
	a, _ := filled(t)
	out := a.call(a.admin, "POST", "/profile/export", wholeProfile, 200)
	if len(out["redacted"].([]any)) != 0 {
		t.Errorf("redacted: %v", out["redacted"])
	}
}

func TestProfileReadsFilesOfTheLibrary(t *testing.T) {
	e := newEnv(t)
	own := dbaRole()
	own["instructions"] = "Mine"
	e.put("/factory/roles/", own)
	small := obj{"key": "tiny", "name": "Tiny", "description": "x", "instructions": "x"}
	in := obj{"file": obj{"format": libraryFormat, "version": 1, "roles": []any{dbaRole(), small}}, "choices": obj{"role:1": "copy"}}
	p, _ := e.load(in)
	if p["format_version"] != 1.0 || p["exported_at"] != nil || entry(t, p, "role", "DBA")["saved_as"] != "DBA 2" {
		t.Errorf("preview: %v", p)
	}
	if e.roleBy("tiny")["subagent"] != true { // absent means yes, as in the web app
		t.Error("tiny is not offered")
	}
	want := e.counts()
	e.load(in)
	if e.counts() != want {
		t.Errorf("a second copy from an older file: %v", e.counts())
	}
	flows := obj{"format": libraryFormat, "version": 1, "workflows": []any{obj{"name": "W", "description": "", "stages": []any{obj{"key": "one", "name": "One", "role": "tiny", "instructions": ""}}}}}
	e.load(obj{"file": flows})
	if e.find("/factory", "W")["builtin"] != false {
		t.Error("no workflow")
	}
}

func TestProfileAccess(t *testing.T) {
	e := newEnv(t)
	viewer := e.token("viewer", nil)
	file := obj{"format": profileFormat, "version": 1}
	for _, path := range []string{"export", "preview", "import"} {
		e.call(viewer, "POST", "/profile/"+path, obj{"file": file}, 403)
		e.call("", "POST", "/profile/"+path, obj{"file": file}, 401)
	}
	// Without a login every program of this machine is an admin, so only the app may import.
	e.s.cfg.NoLogin = true
	for site, want := range map[string]int{"": 403, "same-origin": 409} {
		b, _ := json.Marshal(obj{"file": file, "digest": "x"})
		req, _ := http.NewRequest("POST", e.url+"/api/v1/profile/import", strings.NewReader(string(b)))
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("import from %q: %d, want %d", site, res.StatusCode, want)
		}
	}
}

func TestProfilePaths(t *testing.T) {
	to := func(s string) *string { return &s }
	index := func(l ...pathMap) pathMaps { return (&proposals{}).with(l) }
	for _, c := range []struct{ from, to, path, want string }{
		{"/work", "/new", "/work/app", "/new/app"}, {"/work", "/new", "/work", "/new"}, {"/work", "/new", "/workshop/app", ""}, {"/work/", "/new/", "/work/app/", "/new/app"},
		{"/", "/mnt", "/work", "/mnt/work"}, {"/work", "/", "/work/app", "/app"}, {`C:\Work`, "/new", `c:\work\App\x`, "/new/App/x"}, {`C:\Work`, "/new", `C:\Workshop`, ""},
		{"/work", `D:\w`, "/work/a/b", `D:\w\a\b`}, {`C:\`, "/c", `C:\Users\me`, "/c/Users/me"}, {`\\host\share`, "/share", `\\host\share\docs`, "/share/docs"}, {"C:/work", "/new", `C:\work\a`, "/new/a"},
	} {
		got, _, _ := index(pathMap{From: c.from, To: to(c.to)}).apply(c.path)
		if got != c.want {
			t.Errorf("%s with %s=%s: %q, want %q", c.path, c.from, c.to, got, c.want)
		}
	}
	l := index(pathMap{From: "/work", To: to("/a")}, pathMap{From: "/work/app", To: to("/b")})
	if got, _, _ := l.apply("/work/app/x"); got != "/b/x" {
		t.Errorf("the longest does not win: %s", got)
	}
}

// said gives what the preview says about one item, by what.
func said(preview obj, key string) map[string]string {
	out := map[string]string{}
	for _, x := range preview["permissions"].([]any) {
		if x := x.(obj); x["item"] == key {
			out[x["what"].(string)] = x["value"].(string)
		}
	}
	return out
}

func changesOf(x obj) map[string][2]any {
	out := map[string][2]any{}
	for _, c := range x["changes"].([]any) {
		c := c.(obj)
		out[c["field"].(string)] = [2]any{c["before"], c["after"]}
	}
	return out
}

func TestProfileShowsAllThatIsNew(t *testing.T) {
	a, _ := filled(t)
	b := newEnv(t)
	p := b.preview(mapped(a.export(wholeProfile), b.machine("laptop", true)))
	for _, c := range []struct {
		kind, name string
		fields     map[string]string
		what       map[string]string
	}{
		{"role", "DBA", map[string]string{"name": "DBA", "description": "Knows databases", "instructions": "Be careful", "model": "@strong", "effort": "high", "read_only": "true", "subagent": "false", "tools": "Read", "skills": "sql"},
			map[string]string{"description": "Knows databases", "model": "@strong", "effort": "high", "subagent": "No", "skills": "sql"}},
		{"workflow", "Migrate", map[string]string{"description": "Safely"}, map[string]string{"description": "Safely"}},
		{"workspace", "Shop", map[string]string{"rules": "Be kind", "max_concurrent_executions": "2", "default_permission_mode": "ask", "execution_enabled": "true"}, map[string]string{"description": "The shop"}},
		{"project", "App", map[string]string{"workspace": "Shop", "machine": "laptop", "root": "/work/new/app", "rules": "Never deploy", "workflow": "Migrate", "model": "big", "subagent_model": "small", "role_agents": "dba: app-dba"},
			map[string]string{"description": "The app", "workflow": "Migrate", "model": "big", "subagent_model": "small", "role_agents": "dba: app-dba"}},
	} {
		x := entry(t, p, c.kind, c.name)
		if x["state"] != "new" {
			t.Fatalf("state: %v", x)
		}
		got, told := changesOf(x), said(p, x["key"].(string))
		for f, want := range c.fields {
			if got[f] != [2]any{nil, want} {
				t.Errorf("%s %s: %v, want %q", c.name, f, got[f], want)
			}
		}
		for w, want := range c.what {
			if told[w] != want {
				t.Errorf("%s says about %s: %q, want %q", c.name, w, told[w], want)
			}
		}
	}
	stages := said(p, entry(t, p, "workflow", "Migrate")["key"].(string))["stages"]
	want := "1. Plan (plan)\n   Role: architect\n   Waits for: nothing\n   Model: that of the role\n   Effort: that of the role\n   A person approves the result: Yes\n   Its agent must say that it passes: No\n" +
		"2. Do (do)\n   Role: dba\n   Waits for: plan\n   Model: that of the role\n   Effort: that of the role\n   A person approves the result: No\n   Its agent must say that it passes: Yes"
	if stages != want {
		t.Errorf("stages:\n%s", stages)
	}
}

func TestProfileShowsWhatIsTakenAway(t *testing.T) {
	a, ws := filled(t)
	file := a.export(wholeProfile)
	b := newEnv(t)
	b.load(mapped(file, b.machine("laptop", true)))
	a.call(a.admin, "PATCH", "/workspaces/"+ws, obj{"rules": "", "settings": obj{}}, 200)
	app := a.find("/projects", "App")
	app["rules"], app["workflow_id"], app["model"] = "", nil, ""
	a.call(a.admin, "PUT", "/projects/"+app["id"].(string), app, 200)
	in := obj{"file": a.export(wholeProfile)}
	p := b.preview(in)
	shop, prj := entry(t, p, "workspace", "Shop")["key"].(string), entry(t, p, "project", "App")["key"].(string)
	if len(said(p, shop)) != 0 {
		t.Errorf("a skipped entry does nothing: %v", said(p, shop))
	}
	in["choices"] = obj{shop: "replace", prj: "replace"}
	p = b.preview(in)
	for key, want := range map[string]map[string]string{shop: {"rules": "Be kind", "default_permission_mode": "ask", "max_concurrent_executions": "2"}, prj: {"rules": "Never deploy", "workflow": "Migrate", "model": "big"}} {
		for what, was := range want {
			if got := said(p, key)[what]; got != "Removed. Until now: "+was {
				t.Errorf("%s: %q", what, got)
			}
		}
	}
}

func TestProfileHiddenCharacters(t *testing.T) {
	e := newEnv(t)
	preview := func(text string) (obj, string) {
		r := dbaRole()
		r["instructions"] = text
		p := e.preview(obj{"file": obj{"format": profileFormat, "version": 1, "roles": []any{r}}})
		return p["items"].([]any)[0].(obj), strings.Join(strs(p["warnings"]), "\n")
	}
	for _, s := range []string{"a\u202eb", "a\u2066b", "a\U000E0041\U000E0042", "a\x00"} {
		if x, _ := preview(s); x["state"] != "invalid" || !strings.HasPrefix(x["problems"].([]any)[0].(string), "instructions holds the hidden character U+") {
			t.Errorf("%q: %v", s, x)
		}
	}
	for _, s := range []string{"\U0001F468\u200D\U0001F469", "\u0645\u06CC\u200C\u062E\u0648\u0627\u0647\u0645", "Tiếng Việt"} {
		if x, w := preview(s); x["state"] != "new" || w != "" {
			t.Errorf("%q: %v %s", s, x, w)
		}
	}
	if x, w := preview("a\u200bb"); x["state"] != "new" || !strings.Contains(w, "U+200B") {
		t.Errorf("zero width: %v %s", x, w)
	}
}

// Many entries with many faults must not make an answer that is much larger than the file.
func TestProfileAnswerStaysSmall(t *testing.T) {
	e := newEnv(t)
	agents := obj{}
	for i := range 500 {
		agents["r"+strings.Repeat("a", 30)+strconv.Itoa(i)] = "x"
	}
	var projects, sources []any
	for i := range 45 {
		sources = append(sources, obj{"path": "/lost/" + strconv.Itoa(i)})
	}
	for i := range 120 {
		projects = append(projects, obj{"origin_id": uuid.New(), "workspace_id": store.Inbox, "name": "P" + strconv.Itoa(i), "role_agents": agents, "knowledge": sources})
	}
	file := obj{"format": profileFormat, "version": 1, "projects": projects}
	p := e.preview(obj{"file": file})
	in, _ := json.Marshal(file)
	out, _ := json.Marshal(p)
	if w := p["warnings"].([]any); len(w) != maxWarnings+1 || !strings.Contains(w[maxWarnings].(string), "more warnings") {
		t.Errorf("%d warnings", len(w))
	}
	for _, x := range p["paths"].([]any) {
		if u := x.(obj)["used_by"].([]any); len(u) != maxUsedBy+1 || u[maxUsedBy] != "100 more" {
			t.Fatalf("used by: %v", u)
		}
	}
	if len(out) > 3*len(in) {
		t.Errorf("%d bytes for a file of %d", len(out), len(in))
	}
	it := &planItem{}
	for i := range 100 {
		it.problem("%d", i)
	}
	if len(it.Problems) != maxProblems+1 {
		t.Errorf("%d problems", len(it.Problems))
	}
}

func TestProfileManyCopies(t *testing.T) {
	asked := 0
	names := newNamer(false)
	for i := range 2000 {
		want := "App " + strconv.Itoa(i+2)
		if got := names.free("App", 120); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	freeName("App", 120, names.next["App"], func(s string) bool { asked++; return names.used[s] })
	if asked > 2 {
		t.Errorf("the count begins again: %d", asked)
	}

	// 2000 projects that are all here already and differ.
	ws, st := uuid.New(), &profileState{Settings: defaultSettings()}
	st.Workspaces = []*localWorkspace{{ID: ws, Name: "W"}}
	file, choices := obj{"format": profileFormat, "version": 1}, map[string]string{}
	var projects []any
	for i := range 2000 {
		id, name := uuid.New(), "App "+strconv.Itoa(i)
		st.Projects = append(st.Projects, &project{ID: id, WorkspaceID: ws, Name: name, RoleAgents: map[string]string{}})
		projects = append(projects, obj{"origin_id": id, "workspace_id": ws, "name": name, "rules": "New"})
		choices["project:"+strconv.Itoa(i+1)] = choiceCopy
	}
	file["projects"] = projects
	raw, _ := json.Marshal(file)
	start := time.Now()
	p, err := planProfile(&profileInput{File: raw, Choices: choices}, st)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, it := range p.Items {
		if it.Choice != choiceCopy || it.SavedAs == nil || seen[*it.SavedAs] {
			t.Fatalf("copy: %+v", it)
		}
		seen[*it.SavedAs] = true
	}
	d := time.Since(start)
	t.Logf("2000 copies in %s", d)
	if d > 8*time.Second { // about 0.5 s; the race detector is slow
		t.Errorf("2000 copies took %s", d)
	}
}

func TestProfileImportAfterADeadlock(t *testing.T) {
	b := newEnv(t)
	exec(t, b, `CREATE SEQUENCE tries`) // a sequence does not go back with the transaction
	exec(t, b, `CREATE FUNCTION tangle() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF nextval('tries') = 1 THEN RAISE EXCEPTION 'tangled' USING ERRCODE = '40P01'; END IF; RETURN NEW; END $$`)
	exec(t, b, `CREATE TRIGGER tangle BEFORE INSERT ON agent_roles FOR EACH ROW EXECUTE FUNCTION tangle()`)
	_, res := b.load(obj{"file": obj{"format": profileFormat, "version": 1, "roles": []any{dbaRole()}}})
	if len(res) != 1 || res["role:1"]["state"] != "created" || b.counts()[0] != 11 {
		t.Errorf("after the retry: %v", res)
	}
	exec(t, b, `CREATE OR REPLACE FUNCTION tangle() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'tangled' USING ERRCODE = '40P01'; END $$`)
	r := dbaRole()
	r["key"], r["name"] = "other", "Other"
	in := obj{"file": obj{"format": profileFormat, "version": 1, "roles": []any{r}}}
	in["digest"] = b.preview(in)["digest"]
	b.call(b.admin, "POST", "/profile/import", in, 409)
}

// Saving a project and importing it at the same moment must work both ways round.
func TestProfileImportBesideAnEdit(t *testing.T) {
	a, _ := filled(t)
	b := newEnv(t)
	b.load(mapped(a.export(wholeProfile), b.machine("laptop", true)))
	app := b.find("/projects", "App")
	path := b.url + "/api/v1/projects/" + app["id"].(string)
	stop := make(chan struct{})
	bad := make(chan int, 100)
	go func() {
		defer close(bad)
		body, _ := json.Marshal(app)
		for {
			select {
			case <-stop:
				return
			default:
			}
			req, _ := http.NewRequest("PUT", path, strings.NewReader(string(body)))
			req.Header.Set("Authorization", "Bearer "+b.admin)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				bad <- res.StatusCode
				return
			}
		}
	}()
	for i := range 15 {
		f := a.export(wholeProfile)
		f["projects"].([]any)[0].(obj)["rules"] = "Version " + strconv.Itoa(i)
		in := obj{"file": f, "choices": obj{"project:1": "replace"}}
		in["digest"] = b.preview(in)["digest"]
		raw, _ := json.Marshal(in)
		req, _ := http.NewRequest("POST", b.url+"/api/v1/profile/import", strings.NewReader(string(raw)))
		req.Header.Set("Authorization", "Bearer "+b.admin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 && res.StatusCode != 409 {
			t.Errorf("import: %d", res.StatusCode)
		}
	}
	close(stop)
	for code := range bad {
		t.Errorf("saving the project: %d", code)
	}
}
