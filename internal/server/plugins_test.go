package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/plugin"
	"missioncontrol/internal/store"
)

const pluginSecret = "canary-5c1f0e7a\"quoted" // synthetic; the quote shows whether it is ever escaped

func (p *pluginJobs) forgetUnsent(machine uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, x := range p.m {
		if x.machine == machine && !x.sent {
			delete(p.m, id)
		}
	}
}

// shelf is a fake collector with plugins in memory. internal/collector tests the real one.
type shelf struct {
	*machine
	mu      sync.Mutex
	l       []plugin.Installed
	secrets map[string]string
	asked   []plugin.Command
	zips    [][]byte
	next    func(plugin.Command) map[string]any // the whole ack; nil: the usual answer
	runs    chan map[string]any
}

func testManifest(name string) *plugin.Manifest {
	return &plugin.Manifest{Name: name, Version: "1.0.0", Description: "Reads issues",
		UserConfig: []plugin.ConfigField{{Name: "base_url", Type: "string", Title: "Address", Description: "x", Required: true}, {Name: "token", Type: "string", Title: "Token", Description: "x", Required: true, Sensitive: true}},
		Tools:      []plugin.Tool{{Name: "get", Description: "x", ReadOnly: true}, {Name: "write", Description: "x"}}, Permissions: plugin.Permissions{Files: "none"},
		Server: plugin.Server{Name: "x", Command: "python3", Env: map[string]string{"TOKEN": "${user_config.token}"}}}
}

func installed(key string, st plugin.Status) plugin.Installed {
	return plugin.Installed{ID: uuid.New(), Key: key, Name: key, Version: "1.0.0", Digest: "d-" + key, Status: st, Config: map[string]any{}, Manifest: testManifest(key)}
}

func (e *env) shelf(l ...plugin.Installed) *shelf {
	m := &machine{e: e, id: uuid.New(), token: e.token("collector", nil), tools: true}
	d := &shelf{machine: m, l: append([]plugin.Installed{}, l...), secrets: map[string]string{}, runs: make(chan map[string]any, 10)}
	m.register(200)
	m.heartbeat(true)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				d.poll()
			}
		}
	}()
	e.t.Cleanup(func() { close(stop); <-done })
	d.waitFor(len(l))
	return d
}

func (m *machine) register(want int) {
	m.e.t.Helper()
	m.e.call(m.token, "POST", "/collector/register", map[string]any{"machine_id": m.id, "hostname": "box", "os": "linux", "arch": "arm64", "version": "test"}, want)
}

// waitFor waits for the list that the server asks for after a registration.
func (d *shelf) waitFor(n int) {
	d.e.t.Helper()
	for range 200 {
		d.mu.Lock()
		ok := len(d.asked) > 0
		d.mu.Unlock()
		if ok && len(items(d.e.get("/plugins"))) >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.e.t.Fatal("the server did not ask for the plugins")
}

func (d *shelf) http(method, path string, body []byte) (int, []byte) {
	req, _ := http.NewRequest(method, d.e.url+"/api/v1/collector"+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+d.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.e.t.Errorf("fake collector: %v", err)
		return 0, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (d *shelf) poll() {
	code, b := d.http("GET", "/commands?wait=1", nil)
	var in struct {
		Commands []struct {
			ID     string          `json:"id"`
			Type   string          `json:"type"`
			Spec   map[string]any  `json:"spec"`
			Plugin *plugin.Command `json:"plugin"`
		} `json:"commands"`
	}
	if code != 200 || json.Unmarshal(b, &in) != nil {
		d.e.t.Errorf("fake collector: commands: %d %s", code, b)
		time.Sleep(20 * time.Millisecond)
		return
	}
	for _, c := range in.Commands {
		ack := map[string]any{"accepted": true}
		if c.Plugin != nil {
			if ack = d.answer(c.ID, *c.Plugin); ack == nil {
				continue
			}
		}
		b, _ := json.Marshal(ack)
		if code, b := d.http("POST", "/commands/"+c.ID+"/ack", b); code != 204 {
			d.e.t.Errorf("fake collector: ack: %d %s", code, b)
		}
		if c.Type == "run" {
			d.runs <- c.Spec
		}
	}
}

func (d *shelf) answer(id string, c plugin.Command) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, c)
	if d.next != nil && c.Op != plugin.OpList {
		return d.next(c)
	}
	at := slices.IndexFunc(d.l, func(x plugin.Installed) bool { return x.ID == c.ID })
	ack := plugin.Ack{}
	switch c.Op {
	case plugin.OpImport:
		code, b := d.http("GET", "/plugins/"+id+"/bundle", nil)
		if code != 200 {
			d.e.t.Errorf("bundle: %d %s", code, b)
		}
		d.zips = append(d.zips, b)
		if at < 0 {
			x := installed("jira", plugin.NeedsConfig)
			x.ID = c.ID
			d.l = append(d.l, x)
		} else {
			d.l[at].Status, d.l[at].Version, d.l[at].Digest = plugin.Pending, "2.0.0", "d2"
		}
		ack.Ignored = []string{".git"}
	case plugin.OpCopy:
		x := d.l[slices.IndexFunc(d.l, func(x plugin.Installed) bool { return x.ID == c.From })]
		x.ID, x.Key, x.Status, x.SecretsSet, x.Allow, x.ApprovedAt, x.ApprovedManifest = c.ID, c.Key, plugin.NeedsConfig, nil, nil, nil, nil
		d.l = append(d.l, x)
	case plugin.OpConfigure:
		if c.Config != nil {
			d.l[at].Config, d.l[at].Status = c.Config, plugin.Pending
		}
		if c.Key != "" {
			d.l[at].Key = c.Key
		}
		for k, v := range c.Secrets {
			d.secrets[k] = *v
			d.l[at].SecretsSet = append(d.l[at].SecretsSet, k)
		}
	case plugin.OpApprove:
		now := time.Now()
		d.l[at].Status, d.l[at].Allow, d.l[at].ApprovedAt, d.l[at].ApprovedManifest = plugin.Approved, c.Allow, &now, d.l[at].Manifest
	case plugin.OpTest:
		ack.Tools, ack.Undeclared, ack.Missing = []string{"get", "more"}, []string{"more"}, []string{"write"}
	case plugin.OpRemove:
		d.l = slices.Delete(d.l, at, at+1)
	}
	ack.Installed = append([]plugin.Installed{}, d.l...)
	return map[string]any{"accepted": true, "plugin": ack}
}

func (d *shelf) set(next func(plugin.Command) map[string]any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.next = next
}

func (d *shelf) change(id uuid.UUID, f func(*plugin.Installed)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.l {
		if d.l[i].ID == id {
			f(&d.l[i])
		}
	}
}

func (d *shelf) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.asked)
}

func (d *shelf) last() plugin.Command {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.asked[len(d.asked)-1]
}

func (d *shelf) check() map[string]map[string]any {
	d.e.t.Helper()
	out := map[string]map[string]any{}
	for _, x := range items(d.e.call(d.e.admin, "POST", "/plugins/check", map[string]any{"machine_id": d.id}, 200)) {
		out[x["key"].(string)] = x
	}
	return out
}

func (e *env) importZip(token, query string, body []byte, want int) map[string]any {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.url+"/api/v1/plugins/imports?"+query, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/zip")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		e.t.Fatalf("import: status %d, want %d: %s", res.StatusCode, want, b)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		e.t.Fatal(err)
	}
	schema, _ := e.spec.response("POST", "/plugins/imports", res.Status[:3])
	if errs := e.spec.check(out, schema, ""); len(errs) > 0 {
		e.t.Errorf("import does not match the contract: %v", errs)
	}
	return out
}

func codeIn(m map[string]any) any { return m["error"].(map[string]any)["code"] }

func TestPluginLife(t *testing.T) {
	e := newEnv(t)
	d := e.shelf()
	zip := []byte("the zip as it is")
	r := e.importZip(e.admin, "machine_id="+d.id.String(), zip, 200)
	p := r["plugin"].(map[string]any)
	id := p["id"].(string)
	if p["status"] != "NEEDS_CONFIG" || len(p["scopes"].([]any)) != 0 || p["created_by"] != "test admin" || r["ignored"].([]any)[0] != ".git" {
		t.Errorf("imported: %v", r)
	}
	if c := d.last(); !bytes.Equal(d.zips[0], zip) || c.Replace || c.ID.String() != id || len(c.Digest) != 64 {
		t.Errorf("the machine got %+v", c)
	}
	if l, _ := filepath.Glob(filepath.Join(e.s.cfg.DataDir, "plugins", "*")); len(l) != 0 {
		t.Errorf("the upload stays: %v", l)
	}
	path := "/plugins/" + id
	if c := codeIn(e.call(e.admin, "PUT", path+"/scope", map[string]any{"enabled": true}, 409)); c != "needs_approval" {
		t.Error(c)
	}
	if c := codeIn(e.call(e.admin, "POST", path+"/test", nil, 409)); c != "needs_approval" {
		t.Error(c)
	}
	for _, bad := range []map[string]any{{}, {"key": "Not Good"}, {"config": map[string]any{"nope": 1}}, {"config": map[string]any{"token": "x"}}, {"secrets": map[string]any{"base_url": "x"}}, {"secrets": map[string]any{"token": ""}}} {
		n := d.count()
		e.call(e.admin, "PATCH", path, bad, 400)
		if d.count() != n {
			t.Errorf("%v reached the machine", bad)
		}
	}
	p = e.call(e.admin, "PATCH", path, map[string]any{"key": "work", "config": map[string]any{"base_url": "https://example.com"}, "secrets": map[string]any{"token": "s"}}, 200)
	if p["status"] != "PENDING" || p["key"] != "work" || !p["secrets"].([]any)[0].(map[string]any)["set"].(bool) {
		t.Errorf("configured: %v", p)
	}
	if c := codeIn(e.call(e.admin, "POST", path+"/approve", map[string]any{"digest": "old", "allow": []string{}}, 409)); c != "digest_changed" {
		t.Error(c)
	}
	e.call(e.admin, "POST", path+"/approve", map[string]any{"digest": p["digest"], "allow": []string{"write"}}, 400)
	p = e.call(e.admin, "POST", path+"/approve", map[string]any{"digest": p["digest"], "allow": []string{"get"}, "language": "vi"}, 200)
	if p["status"] != "APPROVED" || p["approved_manifest"] == nil || p["approved_at"] == nil || d.last().Language != "vi" {
		t.Errorf("approved: %v", p)
	}
	if len(p["scopes"].([]any)) != 0 {
		t.Error("an approval must not switch it on")
	}
	r = e.call(e.admin, "POST", path+"/test", nil, 200)
	if len(r["tools"].([]any)) != 2 || r["missing"].([]any)[0] != "write" {
		t.Errorf("test: %v", r)
	}
	e.call(e.admin, "PUT", path+"/scope", map[string]any{"enabled": true}, 200)
	r = e.importZip(e.admin, "machine_id="+d.id.String()+"&replace="+id, zip, 200)
	if p = r["plugin"].(map[string]any); p["id"] != id || p["status"] != "PENDING" || p["version"] != "2.0.0" || len(p["scopes"].([]any)) != 1 || p["created_by"] != "test admin" {
		t.Errorf("updated: %v", p)
	}
	e.call(e.admin, "DELETE", path, nil, 204)
	if l := items(e.get("/plugins")); len(l) != 0 {
		t.Errorf("removed: %v", l)
	}
	e.call(e.admin, "DELETE", path, nil, 404)
}

// One plugin can be there several times, each with its own settings.
func TestPluginCopies(t *testing.T) {
	e := newEnv(t)
	x := installed("kafka", plugin.Approved)
	x.Config, x.SecretsSet = map[string]any{"base_url": "https://dev.example.com"}, []string{"token"}
	d := e.shelf(x)
	path := "/plugins/" + x.ID.String()
	e.call(e.admin, "PUT", path+"/scope", map[string]any{"enabled": true}, 200)
	n := d.count()
	for _, key := range []string{"", "Not Good", "amc-x"} {
		e.call(e.admin, "POST", path+"/copy", map[string]any{"key": key}, 400)
	}
	e.call(e.admin, "POST", "/plugins/"+uuid.NewString()+"/copy", map[string]any{"key": "kafka-uat"}, 404)
	if d.count() != n {
		t.Error("a wrong call reached the machine")
	}
	p := e.call(e.admin, "POST", path+"/copy", map[string]any{"key": "kafka-uat"}, 200)
	if c := d.last(); c.Op != plugin.OpCopy || c.From != x.ID || c.ID == x.ID || c.Key != "kafka-uat" {
		t.Errorf("the machine got %+v", c)
	}
	if p["id"] == x.ID.String() || p["key"] != "kafka-uat" || p["name"] != "kafka" || p["status"] != "NEEDS_CONFIG" || p["created_by"] != "test admin" || len(p["scopes"].([]any)) != 0 {
		t.Errorf("the copy: %v", p)
	}
	e.call(e.admin, "PATCH", "/plugins/"+p["id"].(string), map[string]any{"config": map[string]any{"base_url": "https://uat.example.com"}}, 200)
	for _, y := range items(e.get("/plugins")) {
		want := map[any]string{"kafka": "https://dev.example.com", "kafka-uat": "https://uat.example.com"}[y["key"]]
		if y["config"].(map[string]any)["base_url"] != want {
			t.Errorf("%v has %v", y["key"], y["config"])
		}
	}
	d.set(func(plugin.Command) map[string]any {
		return map[string]any{"accepted": false, "reason": `unknown command about plugins "copy"`}
	})
	if c := codeIn(e.call(e.admin, "POST", path+"/copy", map[string]any{"key": "third"}, 409)); c != "update_collector" {
		t.Error(c)
	}
}

func TestPluginAnswers(t *testing.T) {
	e := newEnv(t)
	x := installed("jira", plugin.Approved)
	d := e.shelf(x)
	path, on := "/plugins/"+x.ID.String(), "machine_id="+d.id.String()
	say := func(accepted bool, reason string, a *plugin.Ack) {
		d.set(func(plugin.Command) map[string]any {
			out := map[string]any{"accepted": accepted, "reason": reason}
			if a != nil {
				a.Installed = append([]plugin.Installed{}, d.l...)
				out["plugin"] = a
			}
			return out
		})
	}
	say(true, "", &plugin.Ack{Issues: []plugin.Issue{{Code: plugin.UnsafePath, Path: "../x", Message: "no"}}})
	if r := e.importZip(e.admin, on, []byte("z"), 200); r["plugin"] != nil || r["issues"].([]any)[0].(map[string]any)["code"] != "unsafe_path" {
		t.Errorf("refused import: %v", r)
	}
	say(true, "", &plugin.Ack{Cancelled: true})
	if r := e.call(e.admin, "POST", "/plugins/choose-folder", map[string]any{"machine_id": d.id}, 200); r["plugin"] != nil || r["cancelled"] != true {
		t.Errorf("cancelled: %v", r)
	}
	say(true, "", &plugin.Ack{Issues: []plugin.Issue{{Code: plugin.FieldInvalid, Path: "base_url", Message: "no"}}})
	if r := e.call(e.admin, "PATCH", path, map[string]any{"config": map[string]any{"base_url": "x"}}, 400); r["error"].(map[string]any)["fields"].(map[string]any)["base_url"] != "no" {
		t.Errorf("fields: %v", r)
	}
	approve := map[string]any{"digest": x.Digest, "allow": []string{}}
	for _, c := range []string{plugin.CodeDeclined, plugin.CodeDigestChanged, plugin.CodeNoWindow, plugin.CodeNeedsConfig} {
		for _, accepted := range []bool{true, false} {
			say(accepted, "", &plugin.Ack{Code: c})
			if got := codeIn(e.call(e.admin, "POST", path+"/approve", approve, 409)); got != c {
				t.Errorf("%s: %v", c, got)
			}
		}
	}
	say(true, "", &plugin.Ack{Code: plugin.CodeKeyTaken})
	if c := codeIn(e.importZip(e.admin, on, []byte("z"), 409)); c != "key_taken" {
		t.Error(c)
	}
	say(true, "", &plugin.Ack{Code: plugin.CodeInUse})
	if c := codeIn(e.call(e.admin, "DELETE", path, nil, 409)); c != "in_use" {
		t.Error(c)
	}
	say(true, "", &plugin.Ack{Code: plugin.CodeNotFound})
	e.call(e.admin, "DELETE", path, nil, 404)
	say(false, `unknown command type "plugin"`, nil)
	if c := codeIn(e.call(e.admin, "DELETE", path, nil, 409)); c != "update_collector" {
		t.Error(c)
	}
	say(false, "the disk is full", nil)
	if c := codeIn(e.call(e.admin, "DELETE", path, nil, 409)); c != "refused" {
		t.Error(c)
	}
	// Without a list nothing is known. That must not remove anything.
	d.set(func(plugin.Command) map[string]any { return map[string]any{"accepted": true} })
	if c := codeIn(e.call(e.admin, "DELETE", path, nil, 409)); c != "no_answer" {
		t.Error(c)
	}
	if len(items(e.get("/plugins"))) != 1 {
		t.Error("an answer without a list removed the plugin")
	}
	d.set(nil)
	e.importZip(e.admin, on, make([]byte, plugin.MaxZip+1), 413)
	e.importZip(e.admin, "machine_id="+uuid.NewString(), []byte("z"), 404)
	e.importZip(e.admin, "", []byte("z"), 400)
	e.importZip(e.admin, on+"&replace="+uuid.NewString(), []byte("z"), 404)
	e.call(e.admin, "POST", "/plugins/check", map[string]any{"machine_id": uuid.New()}, 404)
	if _, err := e.pool.Exec(context.Background(), `UPDATE machines SET last_seen_at = now() - interval '1 day' WHERE id = $1`, d.id); err != nil {
		t.Fatal(err)
	}
	if c := codeIn(e.importZip(e.admin, on, []byte("z"), 409)); c != "offline" {
		t.Error(c)
	}
}

func TestPluginAccess(t *testing.T) {
	e := newEnv(t)
	e.s.cfg.NoLogin = true // a token counts all the same
	x := installed("jira", plugin.Approved)
	d := e.shelf(x)
	id := "/plugins/" + x.ID.String()
	calls := []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", "/plugins/check", map[string]any{"machine_id": d.id}},
		{"POST", "/plugins/imports?machine_id=" + d.id.String(), nil},
		{"POST", "/plugins/choose-folder", map[string]any{"machine_id": d.id}},
		{"POST", "/skills/search", map[string]any{"directory": "skills.sh", "query": "sql"}},
		{"POST", "/skills/find", map[string]any{"url": "https://github.com/some/skills"}},
		{"POST", "/skills/install", map[string]any{"machine_id": d.id, "name": "x", "description": "x", "text": "x"}},
		{"PATCH", id, map[string]any{"key": "other"}},
		{"DELETE", id, nil},
		{"POST", id + "/copy", map[string]any{"key": "other"}},
		{"POST", id + "/approve", map[string]any{"digest": x.Digest, "allow": []string{}}},
		{"PUT", id + "/scope", map[string]any{"enabled": true}},
		{"POST", id + "/test", nil},
	}
	n := d.count()
	for _, role := range []string{"viewer", "mcp", "collector"} {
		token := d.token
		if role != "collector" {
			token = e.token(role, map[string]*uuid.UUID{"mcp": &store.Inbox}[role])
		}
		for _, c := range calls {
			e.call(token, c.method, c.path, c.body, 403)
		}
	}
	for _, c := range calls { // like curl in the shell of an agent
		if r := e.call("", c.method, c.path, c.body, 403); codeIn(r) != "forbidden" {
			t.Errorf("%s: %v", c.path, r)
		}
	}
	e.call("", "GET", "/plugins", nil, 200)
	if d.count() != n {
		t.Error("a refused call reached the machine")
	}
	// The app itself.
	b, _ := json.Marshal(map[string]any{"enabled": true})
	req, _ := http.NewRequest("PUT", e.url+"/api/v1"+id+"/scope", bytes.NewReader(b))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("the app: %v %v", res, err)
	}
	res.Body.Close()
	s := items(e.get("/plugins"))[0]["scopes"].([]any)[0].(map[string]any)
	if s["via"] != "web" || s["by"] != "Local user" {
		t.Errorf("scope: %v", s)
	}
}

// Only the machine that was asked gets the zip, and only as long as somebody waits.
func TestPluginBundleIsForOneMachine(t *testing.T) {
	e := newEnv(t)
	a, b := e.machine("a", true), e.machine("b", true)
	file := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(file, []byte("zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := e.s.plugins.open(&pluginJob{machine: a.id, cmd: plugin.Command{Op: plugin.OpImport}, bundle: file, by: "x"})
	get := func(m *machine, want int) {
		t.Helper()
		req, _ := http.NewRequest("GET", e.url+"/api/v1/collector/plugins/"+id.String()+"/bundle", nil)
		req.Header.Set("Authorization", "Bearer "+m.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("status %d, want %d", res.StatusCode, want)
		}
	}
	get(a, 404) // not handed out yet
	e.call(a.token, "GET", "/collector/commands?wait=0", nil, 200)
	get(a, 200)
	get(b, 404)
	e.call(b.token, "POST", "/collector/commands/"+id.String()+"/ack", map[string]any{"accepted": true, "plugin": map[string]any{"installed": []any{}}}, 404)
	e.s.plugins.leave(id)
	get(a, 404)
	// A late answer still brings the list.
	x := installed("late", plugin.Pending)
	e.call(a.token, "POST", "/collector/commands/"+id.String()+"/ack", map[string]any{"accepted": true, "plugin": plugin.Ack{Installed: []plugin.Installed{x}}}, 204)
	if l := items(e.get("/plugins")); len(l) != 1 || l[0]["key"] != "late" {
		t.Errorf("late answer: %v", l)
	}
	e.call(a.token, "POST", "/collector/commands/"+id.String()+"/ack", map[string]any{"accepted": true}, 404)
}

func TestPluginScopesAndClaim(t *testing.T) {
	e := newEnv(t)
	x, y := installed("jira", plugin.Approved), installed("other", plugin.Pending)
	d := e.shelf(x, y)
	ws := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "W"}, 201)["id"].(string)
	project := uuid.New()
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO projects (id, workspace_id, name) VALUES ($1, $2, 'P')`, project, ws); err != nil {
		t.Fatal(err)
	}
	path := "/plugins/" + x.ID.String() + "/scope"
	scope := func(body map[string]any) { t.Helper(); e.call(e.admin, "PUT", path, body, 200) }
	run := func(project any, provider bool) []any {
		t.Helper()
		d.tools = provider
		d.heartbeat(true)
		task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "T", "workspace_id": ws, "project_id": project,
			"exec_config": map[string]any{"provider": "fake", "machine_id": d.id, "cwd": "/work/app", "permission_mode": "ask"}}, 201)["id"].(string)
		e.call(e.admin, "POST", "/tasks/"+task+"/run", nil, 202)
		select {
		case s := <-d.runs:
			if _, err := e.pool.Exec(context.Background(), `UPDATE executions SET status = 'SUCCEEDED', ended_at = now() WHERE id = $1`, s["execution_id"]); err != nil {
				t.Fatal(err)
			}
			l, _ := s["plugins"].([]any)
			return l
		case <-time.After(5 * time.Second):
			t.Fatal("no run came")
			return nil
		}
	}
	want := func(why string, project any, on bool) {
		t.Helper()
		if l := run(project, true); (len(l) == 1) != on {
			t.Errorf("%s: %v", why, l)
		} else if on {
			if r := l[0].(map[string]any); r["id"] != x.ID.String() || r["key"] != "jira" || r["digest"] != x.Digest {
				t.Errorf("%s: %v", why, r)
			}
		}
	}
	want("no setting", project, false)
	scope(map[string]any{"enabled": true})
	want("everywhere", project, true)
	scope(map[string]any{"workspace_id": ws, "enabled": false})
	want("the workspace goes first", project, false)
	scope(map[string]any{"project_id": project, "enabled": true})
	want("the project goes first", project, true)
	want("without a project", nil, false)
	scope(map[string]any{"project_id": project, "enabled": nil})
	want("the project has no setting", project, false)
	scope(map[string]any{"workspace_id": ws, "enabled": nil})
	want("everywhere again", project, true)
	if l := run(project, false); len(l) != 0 {
		t.Errorf("a provider without run_tools got %v", l)
	}

	// The state at the start counts, not the one when the run was queued.
	for _, st := range []plugin.Status{plugin.Changed, plugin.Pending, plugin.NeedsConfig, "NEW_STATE"} {
		d.change(x.ID, func(p *plugin.Installed) { p.Status = st })
		if p := d.check()["jira"]; len(p["scopes"].([]any)) != 1 || p["status"] == "APPROVED" {
			t.Errorf("%s: %v", st, p)
		}
		want(string(st), project, false)
	}
	d.change(x.ID, func(p *plugin.Installed) { p.Status = plugin.Approved })
	d.check()
	want("approved again", project, true)

	e.call(e.admin, "PUT", "/plugins/"+y.ID.String()+"/scope", map[string]any{"enabled": true}, 409)
	e.call(e.admin, "PUT", "/plugins/"+y.ID.String()+"/scope", map[string]any{"enabled": false}, 200)
	e.call(e.admin, "PUT", path, map[string]any{"enabled": true, "workspace_id": ws, "project_id": project}, 400)
	e.call(e.admin, "PUT", path, map[string]any{}, 400)
	e.call(e.admin, "PUT", path, map[string]any{"enabled": true, "workspace_id": uuid.New()}, 404)
	e.call(e.admin, "PUT", path, map[string]any{"enabled": true, "project_id": uuid.New()}, 404)
	e.call(e.admin, "PUT", "/plugins/"+uuid.NewString()+"/scope", map[string]any{"enabled": true}, 404)
}

// A plugin that a stored spec names is not given to a run by that.
func TestClaimDropsStoredPlugins(t *testing.T) {
	e := newEnv(t)
	m := e.machine("a", true)
	task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "T", "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "permission_mode": "ask"}}, 201)["id"].(string)
	e.call(e.admin, "POST", "/tasks/"+task+"/run", nil, 202)
	if _, err := e.pool.Exec(context.Background(), `UPDATE executions SET spec = spec || '{"plugins": [{"id": "00000000-0000-4000-8000-000000000001", "key": "x", "digest": "d"}]}'`); err != nil {
		t.Fatal(err)
	}
	c := e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any)[0].(map[string]any)
	if l := c["spec"].(map[string]any)["plugins"]; l != nil {
		t.Errorf("plugins: %v", l)
	}
}

func TestPluginCopy(t *testing.T) {
	e := newEnv(t)
	x, y := installed("one", plugin.Approved), installed("two", plugin.Approved)
	d := e.shelf(x, y)
	for _, p := range []plugin.Installed{x, y} {
		e.call(e.admin, "PUT", "/plugins/"+p.ID.String()+"/scope", map[string]any{"enabled": true}, 200)
	}
	d.change(x.ID, func(p *plugin.Installed) { p.Key = "two" })
	d.change(y.ID, func(p *plugin.Installed) { p.Key = "one" })
	l := d.check()
	if l["two"]["id"] != x.ID.String() || l["one"]["id"] != y.ID.String() {
		t.Errorf("exchanged keys: %v", l)
	}
	// What cannot be read stays with its settings, but it cannot run.
	d.change(x.ID, func(p *plugin.Installed) { p.Manifest = nil })
	d.change(y.ID, func(p *plugin.Installed) { p.Name = "a\x00b" })
	l = d.check()
	for _, k := range []string{"one", "two"} {
		if l[k]["status"] != "CHANGED" || len(l[k]["scopes"].([]any)) != 1 {
			t.Errorf("%s: %v", k, l[k])
		}
	}
	// Another machine cannot take over a plugin by its ID.
	z := installed("mine", plugin.Approved)
	z.ID = x.ID
	other := e.shelf(z)
	other.check()
	for _, p := range items(e.get("/plugins")) {
		if p["id"] == x.ID.String() && (p["machine_id"] != d.id.String() || p["status"] != "CHANGED") {
			t.Errorf("taken over: %v", p)
		}
	}
	// A registration asks again.
	d.mu.Lock()
	d.l = d.l[1:]
	d.mu.Unlock()
	d.register(200)
	for i := 0; len(items(e.get("/plugins"))) != 1; i++ {
		if i > 200 {
			t.Fatal("the list was not asked for")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Two answers that cross each other leave open which list is the newer one.
func TestPluginAnswersThatCross(t *testing.T) {
	m := uuid.New()
	p := &pluginJobs{}
	open := func() (uuid.UUID, *pluginJob) {
		x := &pluginJob{machine: m, by: "x"}
		id := p.open(x)
		p.take(m)
		return id, x
	}
	a, ax := open()
	b, bx := open()
	if p.settle(a, ax, pluginResult{}) {
		t.Error("the first answer is not stale")
	}
	c, cx := open()
	if !p.settle(b, bx, pluginResult{}) || !p.settle(c, cx, pluginResult{}) {
		t.Error("answers that crossed must be asked for again")
	}
	open() // never answered: that must not lead to questions without end
	e, ex := open()
	if p.settle(e, ex, pluginResult{}) {
		t.Error("stale without another answer")
	}
	p.refresh(m)
	p.refresh(m)
	if l := p.take(m); len(l) != 1 {
		t.Errorf("questions for the list: %v", l)
	}
}

// Whatever happens to a secret, the server shows and keeps only its name.
func TestPluginSecretStaysHidden(t *testing.T) {
	e := newEnv(t)
	var logs bytes.Buffer
	var mu sync.Mutex
	e.s.log = slog.New(slog.NewTextHandler(writerFunc(func(b []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return logs.Write(b) }), &slog.HandlerOptions{Level: slog.LevelDebug}))
	x := installed("jira", plugin.Pending)
	d := e.shelf(x)
	path := "/plugins/" + x.ID.String()
	quoted, _ := json.Marshal(pluginSecret)
	var seen []string
	clear := func(where string, b []byte) {
		t.Helper()
		for _, c := range []string{pluginSecret, strings.Trim(string(quoted), `"`), "canary-5c1f0e7a"} {
			if bytes.Contains(b, []byte(c)) {
				t.Errorf("the secret is in %s: %s", where, b)
			}
		}
	}
	call := func(method, path string, body any, want int) {
		t.Helper()
		b, _ := json.Marshal(e.call(e.admin, method, path, body, want))
		seen = append(seen, string(b))
		clear("the answer of "+path, b)
	}
	body := map[string]any{"secrets": map[string]any{"token": pluginSecret}}
	call("PATCH", path, body, 200)
	if d.secrets["token"] != pluginSecret {
		t.Error("the machine did not get the secret")
	}
	// A careless machine repeats it wherever it can.
	d.set(func(c plugin.Command) map[string]any {
		return map[string]any{"accepted": false, "reason": "cannot save " + pluginSecret}
	})
	call("PATCH", path, body, 409)
	bad := x
	bad.Reason, bad.Config, bad.SecretsSet = "cannot use "+pluginSecret, map[string]any{"token": pluginSecret, "base_url": "u"}, []string{"token", pluginSecret}
	a := plugin.Ack{Installed: []plugin.Installed{bad}, Issues: []plugin.Issue{{Code: plugin.FieldInvalid, Path: "token", Message: "bad " + pluginSecret}}}
	d.set(func(plugin.Command) map[string]any { return map[string]any{"accepted": true, "plugin": a} })
	call("PATCH", path, body, 400)
	d.set(func(plugin.Command) map[string]any {
		return map[string]any{"accepted": true, "reason": pluginSecret, "plugin": plugin.Ack{Installed: a.Installed, Code: "new " + pluginSecret}}
	})
	call("PATCH", path, body, 409)
	d.set(nil)
	call("PATCH", path, map[string]any{"config": map[string]any{"token": pluginSecret}}, 400)
	call("PATCH", path, map[string]any{"secrets": []string{pluginSecret}}, 400)
	call("PATCH", path, map[string]any{"secrets": pluginSecret}, 400)
	for _, p := range []string{"/plugins", "/audit", "/events", "/notifications", "/machines", "/system", "/dead-letters"} {
		call("GET", p, nil, 200)
	}
	if !strings.Contains(strings.Join(seen, ""), `"secrets":["token"]`) {
		t.Error("the audit log does not name the secret")
	}
	mu.Lock()
	clear("the log", logs.Bytes())
	mu.Unlock()
	rows, err := e.pool.Query(context.Background(), `SELECT quote_ident(schemaname) || '.' || quote_ident(tablename) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	if len(tables) < 20 {
		t.Fatalf("tables: %v", tables)
	}
	for _, n := range tables {
		var b *string
		if err := e.pool.QueryRow(context.Background(), `SELECT string_agg(x::text, E'\n') FROM `+n+` x`).Scan(&b); err != nil {
			t.Fatal(n, err)
		}
		if b != nil {
			clear("the table "+n, []byte(*b))
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// The documents come from the machine. Nothing of them is stored.
func TestPluginDocs(t *testing.T) {
	e := newEnv(t)
	x := installed("jira", plugin.Pending) // the person reads before the approval
	d := e.shelf(x)
	path := "/plugins/" + x.ID.String() + "/docs"
	d.set(func(c plugin.Command) map[string]any {
		return map[string]any{"accepted": true, "plugin": plugin.Ack{Installed: []plugin.Installed{x}, Docs: []plugin.Doc{{Path: "README.md", Text: "# Use\x1b[31m\n<script>x</script>"}}}}
	})
	l := items(e.get(path))
	if len(l) != 1 || l[0]["path"] != "README.md" || !strings.HasPrefix(l[0]["text"].(string), "# Use") {
		t.Errorf("%v", l)
	}
	if c := d.last(); c.Op != plugin.OpDocs || c.ID != x.ID {
		t.Errorf("asked: %+v", c)
	}
	d.set(func(plugin.Command) map[string]any {
		return map[string]any{"accepted": true, "plugin": plugin.Ack{Installed: []plugin.Installed{x}, Code: plugin.CodeDigestChanged}}
	})
	if r := e.call(e.admin, "GET", path, nil, 409); codeIn(r) != plugin.CodeDigestChanged {
		t.Errorf("%v", r)
	}
	e.call(e.admin, "GET", "/plugins/"+uuid.NewString()+"/docs", nil, 404)
}

// How agents reach databases is the person's decision, and each run is told.
func TestDataThroughPlugins(t *testing.T) {
	e := newEnv(t)
	e.s.cfg.NoLogin = true
	now := e.get("/settings")
	if now["data_through_plugins"] != true {
		t.Fatalf("the default: %v", now)
	}
	m := e.machine("a", true)
	run := func() any {
		t.Helper()
		task := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "T", "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app", "permission_mode": "ask"}}, 201)["id"].(string)
		e.call(e.admin, "POST", "/tasks/"+task+"/run", nil, 202)
		return m.next()["data_through_plugins"]
	}
	if v := run(); v != true {
		t.Errorf("a run: %v", v)
	}
	now["data_through_plugins"] = false
	if r := e.call("", "PUT", "/settings", now, 403); codeIn(r) != "forbidden" { // like curl in the shell of an agent
		t.Errorf("%v", r)
	}
	delete(now, "data_through_plugins")
	now["retention_days"] = 9
	if got := e.call("", "PUT", "/settings", now, 200); got["data_through_plugins"] != true || got["retention_days"] != 9.0 {
		t.Errorf("left out: %v", got)
	}
	now["data_through_plugins"] = false
	e.call(e.admin, "PUT", "/settings", now, 200)
	if v := run(); v != nil && v != false {
		t.Errorf("a run after it is off: %v", v)
	}
}
