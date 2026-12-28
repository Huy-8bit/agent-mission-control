package e2e

// Knowledge and the setup profile with the real programs: two installations, each with its
// own server, database, collector and folders. All data is made up.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/testdb"
)

type obj = map[string]any

// installation is one Mission Control with its collector, on a port of the test range.
type installation struct {
	*stack
	db      *pgx.Conn
	machine string
}

func binaries(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "bin")
	for name, pkg := range map[string]string{"amc-server": "server", "amc-collector": "collector", "amc": "cli"} {
		if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, name), "missioncontrol/cmd/"+pkg).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	return bin
}

func freePort(t *testing.T) string {
	t.Helper()
	first := rand.IntN(100)
	for i := range 100 {
		addr := fmt.Sprintf("127.0.0.1:%d", 17400+(first+i)%100)
		if l, err := net.Listen("tcp", addr); err == nil {
			l.Close()
			return addr
		}
	}
	t.Fatal("no free port in 17400-17499")
	return ""
}

// install is start of e2e_test.go with a port of the test range and a home of its own.
func install(t *testing.T, bin, name string) *installation {
	t.Helper()
	dir, err := os.MkdirTemp("", "amc-e2e") // short: Unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, _ = filepath.EvalSymlinks(dir)
	addr := freePort(t)
	s := &stack{t: t, provider: "mock", dir: dir, bin: bin, url: "http://" + addr, work: filepath.Join(dir, "work")}
	for _, d := range []string{s.work, filepath.Join(dir, "home")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AMC_") && !strings.HasPrefix(kv, "HOME=") {
			s.env = append(s.env, kv)
		}
	}
	database := testdb.URL(t)
	s.env = append(s.env, "HOME="+filepath.Join(dir, "home"), "AMC_DATABASE_URL="+database, "AMC_ADDR="+addr, "AMC_PUBLIC_URL="+s.url,
		"AMC_CONFIG="+filepath.Join(dir, "collector.json"), "AMC_STATE_DIR="+filepath.Join(dir, "state"), "AMC_DATA_DIR="+filepath.Join(dir, "files"))
	s.server = s.spawn("amc-server", "serve")
	s.eventually("the server to answer", func() bool {
		r, err := http.Get(s.url + "/healthz")
		if err == nil {
			r.Body.Close()
		}
		return err == nil && r.StatusCode == 200
	})
	s.token = strings.TrimSpace(s.run("amc-server", "token", "create", "-name", name, "-role", "admin"))
	ctok := strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "c", "-role", "collector"))
	s.run("amc-collector", "init", "--server", s.url, "--token", ctok)
	config := filepath.Join(dir, "collector.json")
	var c obj
	b, _ := os.ReadFile(config)
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	c["providers"] = obj{"mock": obj{"enabled": true}, "claude-code": obj{"enabled": false, "watch_logs": false, "poll_listing": false, "backfill_hours": 0},
		"codex": obj{"enabled": false, "watch_logs": false, "backfill_hours": 0}}
	c["execution"] = obj{"enabled": true, "allowed_roots": []string{s.work}, "max_concurrent": 2}
	b, _ = json.Marshal(c)
	if err := os.WriteFile(config, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s.observer = s.spawn("amc-collector", "run")
	s.eventually("the collector to be ready", func() bool { return s.target() != nil })
	db, err := pgx.Connect(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	return &installation{stack: s, db: db, machine: s.target()["machine_id"].(string)}
}

// use makes failures belong to the subtest that runs.
func use(t *testing.T, l ...*installation) {
	for _, x := range l {
		old := x.t
		x.t = t
		t.Cleanup(func() { x.t = old })
	}
}

// send is call for answers that may be errors.
func (x *installation) send(method, path, contentType string, body []byte) (int, []byte) {
	x.t.Helper()
	req, _ := http.NewRequest(method, x.url+"/api/v1"+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+x.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

type part struct{ name, data string }

func (x *installation) files(parts ...part) (int, obj) {
	x.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, p := range parts {
		f, err := w.CreatePart(textproto.MIMEHeader{"Content-Disposition": {fmt.Sprintf(`form-data; name="file"; filename=%q`, p.name)}, "Content-Type": {"application/octet-stream"}})
		if err != nil {
			x.t.Fatal(err)
		}
		_, _ = f.Write([]byte(p.data))
	}
	w.Close()
	code, body := x.send("POST", "/knowledge/imports", w.FormDataContentType(), b.Bytes())
	var out obj
	_ = json.Unmarshal(body, &out)
	return code, out
}

func (x *installation) count(sql string, args ...any) (n int) {
	x.t.Helper()
	if err := x.db.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		x.t.Fatal(err)
	}
	return n
}

func (x *installation) exec(sql string, args ...any) {
	x.t.Helper()
	if _, err := x.db.Exec(context.Background(), sql, args...); err != nil {
		x.t.Fatal(err)
	}
}

func list(v any) (out []obj) {
	l, _ := v.([]any)
	for _, x := range l {
		out = append(out, x.(map[string]any))
	}
	return out
}

func pick(l []obj, key string, value any) obj {
	for _, x := range l {
		if x[key] == value {
			return x
		}
	}
	return nil
}

func text(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// tree is every file below a folder with its bytes.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if g, ok := got[k]; !ok {
			t.Errorf("%s: %s is missing", what, k)
		} else if g != v {
			t.Errorf("%s: %s has other bytes: %q", what, k, g)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: %s should not be there", what, k)
		}
	}
}

// Made up, and put together here so that no scanner takes this file for one with secrets.
var fakeToken = "ghp_" + strings.Repeat("Ab3dE9", 6)

const secretMark = "SECRET-MARK-"

func secretFiles() map[string]string {
	return map[string]string{
		".env":              "PASSWORD=" + secretMark + "env-9x\n",
		"githubtoken.txt":   secretMark + "tokenfile\n",
		"mat-khau.txt":      secretMark + "matkhau\n",
		"My-Credential.pdf": "%PDF-1.4\n" + secretMark + "pdf\n",
		"migration-t24/00-thong-tin-dang-nhap.md": "# Login\n\n" + secretMark + "login\n",
		"notes-token.md": "# Notes\n\nUse " + fakeToken + " for the build.\n",
		"title-token.md": "# Build with " + fakeToken + "\n\nThe steps.\n",
	}
}

func holdsSecret(b []byte) bool {
	return bytes.Contains(b, []byte(secretMark)) || bytes.Contains(b, []byte(fakeToken))
}

func makeZip(t *testing.T, add func(z *zip.Writer)) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	add(z)
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func put(t *testing.T, z *zip.Writer, name, data string, mode fs.FileMode) {
	t.Helper()
	h := &zip.FileHeader{Name: name, Method: zip.Deflate}
	if mode != 0 {
		h.SetMode(mode)
	}
	w, err := z.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(data))
}

func TestKnowledgeAndProfile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix signals")
	}
	bin := binaries(t)
	a := install(t, bin, "a")

	// --- 1. the setup of machine A ---
	var (
		common = filepath.Join(a.work, "common")
		shop   = filepath.Join(a.work, "shop")
		docs   = filepath.Join(shop, "docs")
		good   = map[string]string{
			"guide.md":   "# Guide\n\nBODY-MARK-guide: start the shop with care.\n",
			"deploy.md":  "# Deploy\n\nBODY-MARK-deploy: deploy on Mondays.\n",
			"sub/api.md": "# API\n\nBODY-MARK-api: the API answers in JSON.\n",
		}
		shared = map[string]string{"style.md": "# Style\n\nBODY-MARK-style: short sentences.\n"}
	)
	writeTree(t, common, shared)
	writeTree(t, docs, good)
	writeTree(t, docs, secretFiles())
	writeTree(t, shop, map[string]string{"outside.md": "# Not a source\n"})

	roleID, flowID, project := uuid.NewString(), uuid.NewString(), uuid.NewString()
	a.call("PUT", "/factory/roles/"+roleID, obj{"key": "dba", "name": "Database keeper", "description": "Looks after the data", "instructions": "Be careful with data.",
		"model": "", "effort": "", "read_only": true, "subagent": true, "tools": []string{"Read"}, "skills": []string{}})
	a.call("PUT", "/factory/workflows/"+flowID, obj{"name": "Migrate", "description": "Safely", "stages": []any{obj{"key": "one", "name": "One", "role": "dba", "instructions": "Look first."}}})
	ws := a.call("POST", "/workspaces", obj{"name": "Shop", "description": "The shop", "rules": "Write tests.", "settings": obj{"max_concurrent_executions": 2}})["id"].(string)
	body := obj{"workspace_id": ws, "machine_id": a.machine, "root": shop, "name": "App", "description": "The app", "rules": "Be brief.",
		"knowledge": []any{obj{"path": "docs", "about": "How the shop works"}}, "model": "mock-1", "subagent_model": "mock-1",
		"role_agents": obj{"dba": "my-dba"}, "workflow_id": flowID}
	a.call("PUT", "/projects/"+project, body)
	// Exactly what an earlier version stored: a path and a description.
	a.exec(`UPDATE workspaces SET knowledge = $2::jsonb WHERE id = $1`, ws, text([]any{obj{"path": common, "about": "Shared habits"}}))
	a.exec(`UPDATE projects SET knowledge = $2::jsonb WHERE id = $1`, project, `[{"path":"docs","about":"How the shop works"}]`)

	sources := func(x *installation, ws, kind, id string) (out []obj) {
		x.t.Helper()
		return list(pick(list(x.call("GET", "/knowledge?workspace_id="+ws, nil)["scopes"]), "id", id)["entries"])
	}
	paths := func(l []obj) (out []string) {
		for _, x := range l {
			out = append(out, x["path"].(string))
		}
		slices.Sort(out)
		return out
	}
	document := func(x *installation, p string) (int, obj) {
		x.t.Helper()
		code, b := x.send("GET", "/knowledge/document?machine_id="+x.machine+"&path="+url.QueryEscape(p), "", nil)
		if holdsSecret(b) {
			x.t.Errorf("a secret came back for %s: %s", p, b)
		}
		var out obj
		_ = json.Unmarshal(b, &out)
		return code, out
	}

	t.Run("check and read", func(t *testing.T) {
		use(t, a)
		over := a.call("POST", "/knowledge/check", obj{"workspace_id": ws})
		for _, id := range []string{ws, project} {
			e := list(pick(list(over["scopes"]), "id", id)["entries"])
			if len(e) != 1 || e[0]["check"] == nil || e[0]["check"].(map[string]any)["status"] != "ok" || e[0]["title"] != "" || e[0]["first"] != false {
				t.Fatalf("entry in the old form: %s", text(e))
			}
		}
		check := sources(a, ws, "project", project)[0]["check"].(map[string]any)
		for name := range good {
			if pick(list(check["outline"]), "path", name) == nil {
				t.Errorf("the outline lacks %s: %s", name, text(check["outline"]))
			}
		}
		// The outline goes into the prompt of runs, so a file that holds a secret is not in it.
		for name := range secretFiles() {
			if d := pick(list(check["outline"]), "path", name); d != nil {
				t.Errorf("the outline of the check names %s: %s", name, text(d))
			}
		}
		if holdsSecret([]byte(text(over))) {
			t.Error("the overview holds a secret")
		}
		code, d := document(a, filepath.Join(docs, "guide.md"))
		if code != 200 || d["text"] != good["guide.md"] {
			t.Errorf("read: %d %s", code, text(d))
		}
		for name := range secretFiles() {
			code, d := document(a, filepath.Join(docs, filepath.FromSlash(name)))
			if code == 200 && (d["text"] != nil || d["excluded"] == nil) {
				t.Errorf("%s can be read: %s", name, text(d))
			}
		}
		for _, p := range []string{filepath.Join(shop, "outside.md"), docs + "/../outside.md", "/etc/hosts"} {
			if code, d := document(a, p); code < 400 {
				t.Errorf("%s is outside every source: %d %s", p, code, text(d))
			}
		}
		folder := a.call("GET", "/knowledge/folder?machine_id="+a.machine+"&path="+url.QueryEscape(docs), nil)
		if holdsSecret([]byte(text(folder))) {
			t.Errorf("the list of the folder carries a secret in a title: %s", text(folder))
		}
		secrets := secretFiles()
		for _, e := range list(folder["entries"]) {
			if _, secret := secrets[e["name"].(string)]; secret && e["excluded"] == nil {
				t.Errorf("the list offers %v", e)
			}
		}
	})

	t.Run("upload, again, undo", func(t *testing.T) {
		use(t, a)
		parts := []part{{"notes/one.md", "# One\n\nfirst\n"}, {"notes/two.md", "# Two\n\nsecond\n"}, {".env", secretMark + "up\n"}, {"leak.md", "key " + fakeToken + "\n"}}
		folder := filepath.Join(shop, "imported")
		before := paths(sources(a, ws, "project", project))
		run := func() (obj, obj) {
			t.Helper()
			code, up := a.files(parts...)
			if code != 201 {
				t.Fatalf("upload: %d %s", code, text(up))
			}
			if len(list(up["files"])) != 2 || len(list(up["excluded"])) != 2 || holdsSecret([]byte(text(up))) {
				t.Errorf("upload: %s", text(up))
			}
			in := obj{"target": obj{"kind": "project", "id": project}, "machine_id": a.machine, "folder": folder, "on_conflict": "skip"}
			at := "/knowledge/imports/" + up["id"].(string)
			preview := a.call("POST", at+"/preview", in)
			in["digest"] = preview["digest"]
			return preview, a.call("POST", at+"/apply", in)["change"].(map[string]any)
		}
		preview, change := run()
		for _, f := range list(preview["files"]) {
			if f["action"] != "create" {
				t.Errorf("file: %v", f)
			}
		}
		if change["status"] != "APPLIED" || change["created"] != 2.0 {
			t.Fatalf("change: %v", change)
		}
		wrote := map[string]string{"notes/one.md": parts[0].data, "notes/two.md": parts[1].data}
		sameTree(t, "after the upload", tree(t, folder), wrote)
		after := paths(sources(a, ws, "project", project))
		if len(after) != len(before)+1 || !slices.Contains(after, "imported") {
			t.Errorf("sources: %v after %v", after, before)
		}
		preview, again := run()
		for _, f := range list(preview["files"]) {
			if f["action"] != "same" {
				t.Errorf("second time: %v", f)
			}
		}
		if again["created"] != 0.0 || again["replaced"] != 0.0 {
			t.Errorf("second change: %v", again)
		}
		sameTree(t, "after the second upload", tree(t, folder), wrote)
		if got := paths(sources(a, ws, "project", project)); !slices.Equal(got, after) {
			t.Errorf("the second upload changed the sources: %v", got)
		}
		if u := a.call("POST", "/knowledge/changes/"+change["id"].(string)+"/undo", nil); u["status"] != "UNDONE" {
			t.Errorf("undo: %v", u)
		}
		sameTree(t, "after undo", tree(t, folder), map[string]string{})
		if got := paths(sources(a, ws, "project", project)); !slices.Equal(got, before) {
			t.Errorf("sources after undo: %v, before %v", got, before)
		}
	})

	var zipBytes []byte
	want := map[string]string{} // by the name of the source and the path below it
	for k, v := range good {
		want["docs/"+k] = v
	}
	for k, v := range shared {
		want["common/"+k] = v
	}
	t.Run("export", func(t *testing.T) {
		use(t, a)
		x := a.call("POST", "/knowledge/exports", obj{"workspace_id": ws, "include_workspace": true, "project_ids": nil})
		code, b := a.send("GET", "/knowledge/exports/"+x["id"].(string)+"/content", "", nil)
		if code != 200 {
			t.Fatalf("download: %d %s", code, b)
		}
		zipBytes = b
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		entries := map[string]string{}
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(r)
			r.Close()
			if holdsSecret(data) || holdsSecret([]byte(f.Name)) {
				t.Errorf("a secret is in %s", f.Name)
			}
			entries[f.Name] = string(data)
		}
		var m struct {
			Format  string
			Sources []struct {
				Key, Path, Scope string
				Files            []struct{ Path string }
			}
			Excluded []struct{ Path, Reason string }
		}
		if err := json.Unmarshal([]byte(entries["manifest.json"]), &m); err != nil || m.Format != "agent-mission-control-knowledge" {
			t.Fatalf("manifest: %v %s", err, entries["manifest.json"])
		}
		delete(entries, "manifest.json")
		got := map[string]string{}
		for _, s := range m.Sources {
			if strings.Contains(s.Path, "/") {
				t.Errorf("the manifest holds a path of this machine: %s", s.Path)
			}
			for _, f := range s.Files {
				got[s.Path+"/"+f.Path] = entries["files/"+s.Key+"/"+f.Path]
				delete(entries, "files/"+s.Key+"/"+f.Path)
			}
		}
		sameTree(t, "zip", got, want)
		if len(entries) > 0 {
			t.Errorf("entries that the manifest does not list: %v", entries)
		}
		if strings.Contains(string(b), a.work) || bytes.Contains([]byte(text(x)), []byte(fakeToken)) {
			t.Error("the export shows too much")
		}
		for name := range secretFiles() {
			found := func(l []string) bool {
				return slices.ContainsFunc(l, func(p string) bool { return strings.HasSuffix(p, name) })
			}
			var told, listed []string
			for _, e := range list(x["excluded"]) {
				told = append(told, e["path"].(string))
			}
			for _, e := range m.Excluded {
				listed = append(listed, e.Path)
			}
			if !found(told) {
				t.Errorf("the answer does not say that %s was left out: %v", name, told)
			}
			if !found(listed) {
				t.Errorf("the manifest does not say that %s was left out: %v", name, listed)
			}
		}
	})

	t.Run("another installation", func(t *testing.T) {
		use(t, a)
		b := install(t, bin, "b")
		out := a.call("POST", "/profile/export", obj{"workspace_ids": []string{ws}, "include": obj{"roles": true, "workflows": true, "workspaces": true, "projects": true, "settings": true}})
		file := out["file"].(map[string]any)
		if holdsSecret([]byte(text(out))) {
			t.Error("the profile holds a secret")
		}
		in := obj{"file": file, "paths": []any{obj{"from": a.work, "to": b.work, "machine_id": b.machine}}}
		apply := func(choices obj) (preview obj, results []obj) {
			t.Helper()
			in["choices"] = choices
			delete(in, "digest")
			preview = b.call("POST", "/profile/preview", in)
			in["digest"] = preview["digest"]
			return preview, list(b.call("POST", "/profile/import", in)["results"])
		}
		counts := func() string {
			return fmt.Sprint(b.count(`SELECT count(*) FROM agent_roles`), b.count(`SELECT count(*) FROM workflows`), b.count(`SELECT count(*) FROM workspaces`), b.count(`SELECT count(*) FROM projects`))
		}
		preview, _ := apply(obj{})
		for _, p := range list(preview["paths"]) {
			if p["to"] == nil || p["allowed"] != true {
				t.Errorf("path: %v", p)
			}
		}
		for _, what := range []string{"rules", "knowledge", "instructions", "tools"} {
			if pick(list(preview["permissions"]), "what", what) == nil {
				t.Errorf("the preview does not show %s", what)
			}
		}
		references := func() (string, obj) {
			t.Helper()
			w := pick(list(b.call("GET", "/workspaces", nil)["items"]), "name", "Shop")
			p := pick(list(b.call("GET", "/projects", nil)["items"]), "name", "App")
			f := b.call("GET", "/factory", nil)
			flow := pick(list(f["workflows"]), "name", "Migrate")
			role := pick(list(f["roles"]), "key", "dba")
			if w == nil || p == nil || flow == nil || role == nil {
				t.Fatalf("missing: %s %s %s %s", text(w), text(p), text(flow), text(role))
			}
			if p["workspace_id"] != w["id"] || p["workflow_id"] != flow["id"] || p["machine_id"] != b.machine || p["root"] != filepath.Join(b.work, "shop") ||
				p["model"] != "mock-1" || p["subagent_model"] != "mock-1" || text(p["role_agents"]) != `{"dba":"my-dba"}` || w["rules"] != "Write tests." {
				t.Errorf("project: %s", text(p))
			}
			if s := text(list(flow["stages"])[0]); !strings.Contains(s, `"role":"dba"`) {
				t.Errorf("stage: %s", s)
			}
			e := sources(b, w["id"].(string), "workspace", w["id"].(string))
			if len(e) != 1 || e[0]["path"] != filepath.Join(b.work, "common") || e[0]["about"] != "Shared habits" {
				t.Errorf("workspace sources: %s", text(e))
			}
			return w["id"].(string), p
		}
		bws, bp := references()
		was := counts()
		preview, results := apply(obj{})
		for _, it := range list(preview["items"]) {
			if it["state"] != "same" || it["choice"] != "skip" {
				t.Errorf("second preview: %s", text(it))
			}
		}
		for _, r := range results {
			if r["state"] != "same" && r["state"] != "skipped" {
				t.Errorf("second import: %v", r)
			}
		}
		if got := counts(); got != was {
			t.Errorf("the second import made doubles: %s, before %s", got, was)
		}

		// Another rule here: the default keeps it, replace takes that of the file, copy adds one.
		change := func() {
			t.Helper()
			x := obj{}
			for _, k := range []string{"workspace_id", "machine_id", "root", "name", "description", "knowledge", "role_agents", "workflow_id", "model", "subagent_model"} {
				x[k] = bp[k]
			}
			x["rules"] = "Changed here."
			b.call("PUT", "/projects/"+bp["id"].(string), x)
		}
		rules := func(name string) any {
			t.Helper()
			p := pick(list(b.call("GET", "/projects", nil)["items"]), "name", name)
			if p == nil {
				return nil
			}
			return p["rules"]
		}
		change()
		preview, _ = apply(obj{})
		it := pick(list(preview["items"]), "kind", "project")
		if it["state"] != "different" || it["choice"] != "skip" || rules("App") != "Changed here." {
			t.Errorf("default: %s, rules %v", text(it), rules("App"))
		}
		key := it["key"].(string)
		apply(obj{key: "replace"})
		if rules("App") != "Be brief." || counts() != was {
			t.Errorf("replace: %v %s", rules("App"), counts())
		}
		change()
		apply(obj{key: "copy"})
		if rules("App") != "Changed here." || rules("App 2") != "Be brief." {
			t.Errorf("copy: %v / %v, %s", rules("App"), rules("App 2"), text(b.call("GET", "/projects", nil)["items"]))
		}

		// The zip of A, into the folder of the project here.
		code, up := b.files(part{"knowledge.zip", string(zipBytes)})
		if code != 201 || up["kind"] != "bundle" || len(list(up["sources"])) != 2 {
			t.Fatalf("upload: %d %s", code, text(up))
		}
		bshop := filepath.Join(b.work, "shop")
		input := obj{"target": obj{"kind": "project", "id": bp["id"]}, "machine_id": b.machine, "folder": bshop, "on_conflict": "skip"}
		at := "/knowledge/imports/" + up["id"].(string)
		pv := b.call("POST", at+"/preview", input)
		input["digest"] = pv["digest"]
		done := b.call("POST", at+"/apply", input)["change"].(map[string]any)
		if done["status"] != "APPLIED" || done["created"] != float64(len(want)) {
			t.Errorf("change: %v; preview %s", done, text(pv))
		}
		sameTree(t, "on B", tree(t, bshop), want)
		got := paths(sources(b, bws, "project", bp["id"].(string)))
		if !slices.Equal(got, []string{"common", "docs"}) {
			t.Errorf("sources on B: %v", got)
		}
		b.call("POST", "/knowledge/check", obj{"workspace_id": bws})
		if code, d := document(b, filepath.Join(bshop, "docs", "guide.md")); code != 200 || d["text"] != good["guide.md"] {
			t.Errorf("read on B: %d %s", code, text(d))
		}
	})

	t.Run("hostile zips", func(t *testing.T) {
		use(t, a)
		rows := func() int { return a.count(`SELECT count(*) FROM knowledge_files`) }
		kept := func() map[string]string { return tree(t, filepath.Join(a.dir, "files")) }
		was, data, work := rows(), kept(), tree(t, a.work)
		zips := map[string]func(z *zip.Writer){
			"parent":      func(z *zip.Writer) { put(t, z, "ok.md", "# ok\n", 0); put(t, z, "../escape.md", "# out\n", 0) },
			"deep parent": func(z *zip.Writer) { put(t, z, "a/../../escape.md", "# out\n", 0) },
			"absolute":    func(z *zip.Writer) { put(t, z, filepath.Join(a.work, "abs.md"), "# out\n", 0) },
			"backslash":   func(z *zip.Writer) { put(t, z, `..\escape.md`, "# out\n", 0) },
			"symlink":     func(z *zip.Writer) { put(t, z, "link.md", "/etc/hosts", fs.ModeSymlink|0o777) },
			"bomb": func(z *zip.Writer) {
				zero := strings.Repeat("0", 19<<20)
				for i := range 12 {
					put(t, z, fmt.Sprintf("big%d.md", i), zero, 0)
				}
			},
		}
		for name, add := range zips {
			code, out := a.files(part{"bad.zip", makeZip(t, add)})
			if code != 400 {
				t.Errorf("%s: %d %s", name, code, text(out))
			}
		}
		for _, name := range []string{"../escape.md", "/etc/escape.md"} {
			if code, out := a.files(part{name, "# out\n"}, part{"ok.md", "# ok\n"}); code != 400 {
				t.Errorf("a part named %s: %d %s", name, code, text(out))
			}
		}
		if n := rows(); n != was {
			t.Errorf("uploads kept: %d, before %d", n, was)
		}
		sameTree(t, "data folder", kept(), data)
		sameTree(t, "folders of A", tree(t, a.work), work)
	})

	t.Run("AI tidy", func(t *testing.T) {
		use(t, a)
		kbDir := filepath.Join(shop, "kb")
		before := map[string]string{
			"long.md":      "# Cats\nTIDY-MARK cats sleep.\nThey purr.\n# Dogs\nTIDY-MARK dogs bark.\nThey run.\n",
			"tea.md":       "# Tea\r\nTIDY-MARK boil the water.\r\n",
			"mug.md":       "# Mug\nTIDY-MARK warm the mug.", // no line end
			"old.md":       "# Old\nTIDY-MARK see [tea](tea.md).\n",
			"mat-khau.txt": secretMark + "tidy\n",
		}
		writeTree(t, kbDir, before)
		x := obj{}
		for k, v := range body {
			x[k] = v
		}
		x["knowledge"] = []any{obj{"path": "docs", "about": "How the shop works"}, obj{"path": "kb", "about": "Animals and drinks"}}
		a.call("PUT", "/projects/"+project, x)
		a.call("POST", "/knowledge/check", obj{"workspace_id": ws})
		plan := obj{"summary": "Sorted.", "source": obj{"title": "Notes", "about": "Animals and drinks.", "group": "misc"},
			"operations": []any{
				obj{"kind": "split", "from": []string{"long.md"}, "to": []any{obj{"path": "cats.md", "title": "Cats", "lines": []int{1, 3}}, obj{"path": "dogs.md", "title": "Dogs", "lines": []int{4, 6}}}, "why": "two topics"},
				obj{"kind": "merge", "from": []string{"tea.md", "mug.md"}, "to": []any{obj{"path": "drinks.md", "title": "Drinks"}}, "why": "one topic"},
				obj{"kind": "move", "from": []string{"old.md"}, "to": []any{obj{"path": "archive/old.md"}}, "why": "old"}},
			"documents": []any{obj{"path": "cats.md", "title": "Cats", "about": "About cats.", "group": "animals"}}}
		prepare := func(answer string) obj {
			t.Helper()
			return a.call("POST", "/knowledge/tidy", obj{"target": obj{"kind": "project", "id": project}, "path": "kb", "language": "en", "note": "<mock-answer>" + answer + "</mock-answer>"})
		}
		hidden := func() int { return a.count(`SELECT count(*) FROM tasks WHERE hidden`) }
		var tasks []string
		start := func(id string) obj {
			t.Helper()
			x := a.call("POST", "/knowledge/tidy/"+id+"/start", nil)
			if x["task_id"] != nil {
				tasks = append(tasks, x["task_id"].(string))
			}
			a.eventually("the proposal", func() bool {
				x = a.call("GET", "/knowledge/tidy/"+id, nil)
				return x["status"] != "RUNNING"
			})
			return x
		}

		y := prepare(text(plan))
		if y["status"] != "PREPARED" || len(list(y["files"])) != 4 || y["task_id"] != nil || y["proposal"] != nil || hidden() != 0 {
			t.Fatalf("prepared: %s, %d tasks", text(y), hidden())
		}
		if pick(list(y["excluded"]), "reason", "secret_name") == nil && !strings.Contains(text(y["excluded"]), "mat-khau") {
			t.Errorf("the file with passwords is not named: %s", text(y["excluded"]))
		}
		id := y["id"].(string)
		y = start(id)
		if y["status"] != "READY" {
			t.Fatalf("after the run: %s", text(y))
		}
		sameTree(t, "before apply", tree(t, kbDir), before)
		p := y["proposal"].(map[string]any)
		if len(list(p["operations"])) != 3 || len(list(p["changes"])) == 0 || p["summary"] != "Sorted." {
			t.Errorf("proposal: %s", text(p))
		}
		done := a.call("POST", "/knowledge/tidy/"+id+"/apply", obj{"digest": y["digest"]})
		if done["status"] != "APPLIED" {
			t.Fatalf("apply: %s", text(done))
		}
		now := tree(t, kbDir)
		var all []string
		for _, v := range now {
			all = append(all, v)
		}
		for name, v := range before {
			if name == "mat-khau.txt" {
				if now[name] != v {
					t.Errorf("the file with passwords changed: %q", now[name])
				}
				continue
			}
			for _, line := range strings.Split(strings.ReplaceAll(v, "\r\n", "\n"), "\n") {
				line, _, _ = strings.Cut(line, "](") // links are repaired
				if line != "" && !strings.Contains(strings.Join(all, "\n"), line) {
					t.Errorf("the line %q of %s is gone", line, name)
				}
			}
		}
		for _, name := range []string{"cats.md", "dogs.md", "drinks.md", "archive/old.md", "INDEX.md"} {
			if _, ok := now[name]; !ok {
				t.Errorf("%s is missing: %v", name, now)
			}
		}
		for _, name := range []string{"long.md", "tea.md", "mug.md", "old.md"} {
			if _, ok := now[name]; ok {
				t.Errorf("%s is still there", name)
			}
		}
		if u := a.call("POST", "/knowledge/changes/"+done["change_id"].(string)+"/undo", nil); u["status"] != "UNDONE" {
			t.Errorf("undo: %v", u)
		}
		sameTree(t, "after undo", tree(t, kbDir), before)
		if got := a.call("GET", "/knowledge/tidy/"+id, nil)["status"]; got != "UNDONE" {
			t.Errorf("proposal after undo: %v", got)
		}
		if e := pick(sources(a, ws, "project", project), "path", "kb"); e["about"] != "Animals and drinks" || e["title"] != "" || e["group"] != "" {
			t.Errorf("source after undo: %s", text(e))
		}

		// Dropped before and after the run.
		d := prepare(text(plan))["id"].(string)
		if got := a.call("POST", "/knowledge/tidy/"+d+"/discard", nil)["status"]; got != "DISCARDED" {
			t.Errorf("discard: %v", got)
		}
		d = prepare(text(plan))["id"].(string)
		start(d)
		if y := a.call("POST", "/knowledge/tidy/"+d+"/discard", nil); y["status"] != "DISCARDED" || y["proposal"] != nil {
			t.Errorf("discard of a proposal: %s", text(y))
		}
		y = start(prepare("I would rather not.")["id"].(string))
		if y["status"] != "FAILED" || y["error"] == nil || y["proposal"] != nil {
			t.Errorf("a bad answer: %s", text(y))
		}
		sameTree(t, "after discard and failure", tree(t, kbDir), before)

		if len(tasks) != 3 {
			t.Errorf("tasks of the proposals: %v", tasks)
		}
		for _, at := range []string{"/tasks", "/tasks?workspace_id=" + ws, "/assistant/conversations", "/inbox", "/overview", "/notifications"} {
			code, b := a.send("GET", at, "", nil)
			if code != 200 {
				t.Errorf("%s: %d %s", at, code, b)
			}
			for _, id := range tasks {
				if bytes.Contains(b, []byte(id)) {
					t.Errorf("%s shows the hidden task %s", at, id)
				}
			}
		}
		// The texts are removed from the records when a proposal is over.
		for _, table := range []string{"tasks", "executions", "events", "sessions", "agents", "knowledge_tidies", "audit_log"} {
			if a.count(`SELECT count(*) FROM information_schema.tables WHERE table_name = $1`, table) == 0 {
				continue
			}
			a.eventually("no document text in "+table, func() bool {
				return a.count(`SELECT count(*) FROM `+table+` x WHERE to_jsonb(x)::text LIKE '%TIDY-MARK%'`) == 0
			})
		}
	})

	t.Run("a run is told its sources", func(t *testing.T) {
		use(t, a)
		a.call("POST", "/knowledge/check", obj{"workspace_id": ws})
		id := a.task("Look into it", "say hello", obj{"project_id": project, "exec_config": obj{"provider": "mock", "machine_id": a.machine, "cwd": shop, "permission_mode": "manual"}})
		a.wait(id, "WAITING_FOR_USER")
		var told string
		if err := a.db.QueryRow(context.Background(), `SELECT coalesce(spec ->> 'instructions', '') FROM executions WHERE task_id = $1`, id).Scan(&told); err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{docs, common, "How the shop works", "Shared habits", "guide.md", "sub/api.md", "style.md"} {
			if !strings.Contains(told, s) {
				t.Errorf("the run is not told %q:\n%s", s, told)
			}
		}
		for _, s := range []string{"BODY-MARK", secretMark, fakeToken} {
			if strings.Contains(told, s) {
				t.Errorf("the run is told content %q:\n%s", s, told)
			}
		}
	})
}
