package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	kb "missioncontrol/internal/knowledge"
)

const awsKey = "AKIAQ7R2M5X8K3TPWLND" // synthetic

// disk is a fake collector with files in memory. It answers questions about knowledge the
// way that the real one does; internal/collector tests that one.
type disk struct {
	*machine
	mu      sync.Mutex
	files   map[string]string // by full path
	mute    map[string]bool   // questions that it carries out without an answer
	deny    map[string]string // questions that it refuses, and why
	links   map[string]bool   // files that it does not write
	checks  func(*kb.Check)   // changes what it says of a source
	entry   func(*kb.Entry)
	left    []kb.Excluded // more that a collect leaves out
	asked   []kb.Request
	changes map[uuid.UUID]map[string]*string // what a change replaced
	undone  map[uuid.UUID]bool
	applied map[uuid.UUID]kb.ApplyAnswer
	runs    chan map[string]any
	holds   chan struct{} // a write or an undo waits until it is closed
}

func (m *machine) disk(files map[string]string) *disk {
	d := &disk{machine: m, files: files, mute: map[string]bool{}, deny: map[string]string{}, links: map[string]bool{}, changes: map[uuid.UUID]map[string]*string{},
		undone: map[uuid.UUID]bool{}, applied: map[uuid.UUID]kb.ApplyAnswer{}, runs: make(chan map[string]any, 10)}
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
	m.e.t.Cleanup(func() { close(stop); <-done })
	return d
}

func (d *disk) http(method, path, kind string, body []byte) (int, []byte) {
	req, _ := http.NewRequest(method, d.e.url+"/api/v1/collector"+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+d.token)
	req.Header.Set("Content-Type", kind)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.e.t.Errorf("fake collector: %v", err)
		return 0, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (d *disk) poll() {
	code, b := d.http("GET", "/commands?wait=1", "", nil)
	var in struct {
		Commands []struct {
			ID        string         `json:"id"`
			Type      string         `json:"type"`
			Spec      map[string]any `json:"spec"`
			Knowledge *kb.Request    `json:"knowledge"`
		} `json:"commands"`
	}
	if code != 200 || json.Unmarshal(b, &in) != nil {
		d.e.t.Errorf("fake collector: commands: %d %s", code, b)
		time.Sleep(20 * time.Millisecond)
		return
	}
	for _, c := range in.Commands {
		ack := map[string]any{"accepted": true}
		if c.Knowledge != nil {
			d.mu.Lock()
			hold := d.holds
			d.mu.Unlock()
			if hold != nil && (c.Knowledge.Op == kb.OpApply || c.Knowledge.Op == kb.OpUndo) {
				<-hold
			}
			out, why := d.answer(c.ID, *c.Knowledge)
			d.mu.Lock()
			mute := d.mute[c.Knowledge.Op]
			d.mu.Unlock()
			if mute {
				continue
			}
			ack["knowledge"] = out
			if why != "" {
				ack = map[string]any{"accepted": false, "reason": why}
			}
		}
		b, _ := json.Marshal(ack)
		if code, b := d.http("POST", "/commands/"+c.ID+"/ack", "application/json", b); code != 204 {
			d.e.t.Errorf("fake collector: ack: %d %s", code, b)
		}
		if c.Type == "run" {
			d.runs <- c.Spec
		}
	}
}

func (d *disk) run() map[string]any {
	d.e.t.Helper()
	select {
	case s := <-d.runs:
		return s
	case <-time.After(5 * time.Second):
		d.e.t.Fatal("no run came")
		return nil
	}
}

// below lists the files of a source by their path in it.
func (d *disk) below(at string) (kind string, l []string) {
	if _, ok := d.files[at]; ok {
		return kb.KindFile, []string{path.Base(at)}
	}
	for f := range d.files {
		if rel, ok := strings.CutPrefix(f, at+"/"); ok {
			l = append(l, rel)
		}
	}
	slices.Sort(l)
	return kb.KindDirectory, l
}

func (d *disk) answer(id string, r kb.Request) (*kb.Answer, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, r)
	if why := d.deny[r.Op]; why != "" {
		return nil, why
	}
	out := &kb.Answer{}
	hash := func(at string) *string {
		s, ok := d.files[at]
		if !ok {
			return nil
		}
		h := kb.Hash([]byte(s))
		return &h
	}
	switch r.Op {
	case kb.OpCheck:
		out.Checks = []kb.Check{}
		for _, p := range r.Paths {
			c := kb.Check{Path: p, Status: kb.CheckOK, Outline: []kb.Doc{}}
			kind, l := d.below(p)
			switch {
			case !inRoots(p, []string{"/work"}):
				c.Status = kb.CheckOutside
			case len(l) == 0:
				c.Status = kb.CheckMissing
			default:
				c.Kind = &kind
				for _, f := range l {
					full := path.Join(p, f)
					if kind == kb.KindFile {
						full = p
					}
					s := d.files[full]
					if strings.EqualFold(kb.IndexName, f) {
						c.Index = &f
					}
					c.Documents, c.Bytes = c.Documents+1, c.Bytes+int64(len(s))
					c.Outline = append(c.Outline, kb.Doc{Path: f, Title: kb.Title(f, []byte(s)), Bytes: int64(len(s)), SHA256: kb.Hash([]byte(s))})
				}
			}
			if d.checks != nil {
				d.checks(&c)
			}
			out.Checks = append(out.Checks, c)
		}
	case kb.OpList:
		out.List = &kb.ListAnswer{Path: r.Path, Entries: []kb.Entry{}}
		_, l := d.below(r.Path)
		for _, f := range l {
			x := kb.Entry{Name: f, Path: path.Join(r.Path, f), Kind: kb.KindFile, Bytes: int64(len(d.files[path.Join(r.Path, f)]))}
			if d.entry != nil {
				d.entry(&x)
			}
			out.List.Entries = append(out.List.Entries, x)
		}
	case kb.OpSearch, kb.OpToc:
		return d.search(r)
	case kb.OpRead:
		if r.FromLine > 0 {
			return d.part(r)
		}
		s, ok := d.files[r.Path]
		if !ok {
			return nil, "it does not exist on this machine"
		}
		// It does not look for secrets, so that the server has to.
		out.Read = &kb.ReadAnswer{Path: r.Path, Name: path.Base(r.Path), Bytes: int64(len(s)), SHA256: *hash(r.Path), Mime: "text/markdown", Text: &s}
	case kb.OpCollect:
		out.Collect = &kb.CollectAnswer{Excluded: []kb.Excluded{}}
		m := kb.Manifest{ExportedAt: time.Now()}
		var at []string
		for _, c := range r.Sources {
			kind, l := d.below(c.Path)
			x := kb.ManifestSource{Key: c.Key, Kind: kind, Scope: c.Scope, Project: c.Project, Source: c.Source}
			x.Path, x.About = path.Base(c.Path), "not what the server said"
			for _, f := range l {
				full := path.Join(c.Path, f)
				if kind == kb.KindFile {
					full = c.Path
				}
				no := kb.Allowed(f)
				if why, bad, _ := kb.Scan(f, []byte(d.files[full])); no == nil && bad {
					no = &kb.Excluded{Reason: kb.ReasonSecretContent, Detail: why}
				}
				if no != nil {
					no.Path = path.Join(x.Path, f)
					out.Collect.Excluded = append(out.Collect.Excluded, *no)
					continue
				}
				x.Files = append(x.Files, kb.Doc{Path: f})
			}
			m.Sources, at = append(m.Sources, x), append(at, c.Path)
		}
		if len(d.left) > 0 { // as the collector: the answer has only the first
			m.Excluded = d.left
			out.Collect.Excluded, out.Collect.ExcludedTotal = d.left[:1], len(d.left)
		}
		var b bytes.Buffer
		if err := kb.WriteZip(&b, m, func(i int, f string) (io.ReadCloser, error) {
			full := path.Join(at[i], f)
			if _, ok := d.files[at[i]]; ok {
				full = at[i]
			}
			return io.NopCloser(strings.NewReader(d.files[full])), nil
		}); err != nil {
			return nil, err.Error()
		}
		if code, b := d.http("POST", "/knowledge/"+id+"/bundle", "application/zip", b.Bytes()); code != 204 {
			d.e.t.Errorf("fake collector: bundle: %d %s", code, b)
		}
	case kb.OpStat:
		if !inRoots(r.Folder, []string{"/work"}) {
			return nil, "the folder cannot be used: it is outside allowed_roots of this machine"
		}
		out.Stat = &kb.StatAnswer{Folder: r.Folder, Files: []kb.FileStat{}}
		for _, p := range r.Paths {
			f := kb.FileStat{Path: p, SHA256: hash(path.Join(r.Folder, p))}
			if d.links[path.Join(r.Folder, p)] {
				why := kb.ReasonLink
				f.SHA256, f.Refused = nil, &why
			}
			out.Stat.Files = append(out.Stat.Files, f)
		}
	case kb.OpApply:
		if a, ok := d.applied[*r.ChangeID]; ok {
			out.Apply = &a
			return out, ""
		}
		code, b := d.http("GET", "/knowledge/"+id+"/bundle", "", nil)
		c, err := kb.ReadChange(b)
		if code != 200 || err != nil || c.ID != *r.ChangeID || c.Folder != r.Folder {
			return nil, fmt.Sprintf("no change: %d %v", code, err)
		}
		old, a := map[string]*string{}, kb.ApplyAnswer{}
		keep := func(rel string, expect *string) bool {
			at := path.Join(c.Folder, rel)
			h := hash(at)
			if s, ok := d.files[at]; ok {
				old[at] = &s
			} else {
				old[at] = nil
			}
			return (h == nil) == (expect == nil) && (h == nil || *h == *expect)
		}
		for _, w := range c.Writes {
			if !keep(w.Path, w.Expect) {
				return nil, w.Path + " has changed in the meantime; nothing was written"
			}
		}
		for _, x := range c.Deletes {
			if !keep(x.Path, &x.Expect) {
				return nil, x.Path + " has changed in the meantime; nothing was written"
			}
		}
		for _, w := range c.Writes {
			if d.files[path.Join(c.Folder, w.Path)] = string(w.Data); w.Expect == nil {
				a.Created++
			} else {
				a.Replaced++
			}
		}
		for _, x := range c.Deletes {
			delete(d.files, path.Join(c.Folder, x.Path))
			a.Deleted++
		}
		d.changes[c.ID], d.applied[c.ID], out.Apply = old, a, &a
	case kb.OpUndo:
		old, ok := d.changes[*r.ChangeID]
		if !ok {
			return nil, "this machine has no record of the change, so it cannot be undone"
		}
		out.Undo = &kb.UndoAnswer{}
		if d.undone[*r.ChangeID] {
			return out, ""
		}
		for at, s := range old {
			if s == nil {
				delete(d.files, at)
				out.Undo.Removed++
			} else {
				d.files[at] = *s
				out.Undo.Restored++
			}
		}
		d.undone[*r.ChangeID] = true
	}
	return out, ""
}

func (d *disk) set(f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f()
}

func (d *disk) all() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.files)
}

func (d *disk) count(op string) (n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range d.asked {
		if r.Op == op {
			n++
		}
	}
	return n
}

type named struct{ name, text string }

// send uploads files the way that a browser does.
func (e *env) send(token string, want int, files ...named) obj {
	e.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, f := range files {
		p, _ := w.CreateFormFile("file", f.name)
		_, _ = io.WriteString(p, f.text)
	}
	_ = w.Close()
	req, _ := http.NewRequest("POST", e.url+"/api/v1/knowledge/imports", &b)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		e.t.Fatalf("upload: status %d, want %d: %s", res.StatusCode, want, raw)
	}
	out := obj{}
	if err := json.Unmarshal(raw, &out); err != nil {
		e.t.Fatal(err)
	}
	if want < 300 {
		schema, _ := e.spec.response("POST", "/knowledge/imports", itoa(want))
		if errs := e.spec.check(out, schema, ""); len(errs) > 0 {
			e.t.Errorf("upload: %v", errs)
		}
	}
	return out
}

func zipOf(files ...named) string {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range files {
		_ = addStored(z, f.name, strings.NewReader(f.text))
	}
	_ = z.Close()
	return b.String()
}

// shop is a workspace with one project on one machine.
func shop(t testing.TB, files map[string]string, workspace, project []any) (e *env, d *disk, ws, app string) {
	e = newEnv(t)
	d = e.machine("desk", true).disk(files)
	ws = e.call(e.admin, "POST", "/workspaces", obj{"name": "Shop", "knowledge": workspace}, 201)["id"].(string)
	app = e.put("/projects/", obj{"workspace_id": ws, "name": "App", "machine_id": d.id, "root": "/work/app", "knowledge": project})
	return e, d, ws, app
}

func (e *env) sources(app string) []obj {
	e.t.Helper()
	var out []obj
	for _, p := range items(e.get("/projects")) {
		if p["id"] == app {
			for _, k := range p["knowledge"].([]any) {
				out = append(out, k.(obj))
			}
		}
	}
	return out
}

func (e *env) sql(q string, args ...any) (out string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce((`+q+`)::text, 'NULL')`, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
	return out
}

func (e *env) until(what string, ok func() bool) {
	e.t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			e.t.Fatalf("it never happened: %s", what)
		}
	}
}

func issueKinds(o obj) (out []string) {
	for _, x := range o["issues"].([]any) {
		x := x.(obj)
		other := ""
		if y, ok := x["other"].(obj); ok {
			other = " " + y["path"].(string)
		}
		out = append(out, x["kind"].(string)+" "+x["path"].(string)+other)
	}
	slices.Sort(out)
	return out
}

func TestKnowledgeOfBeforeStaysUsable(t *testing.T) {
	e, d, ws, app := shop(t, map[string]string{}, []any{}, []any{})
	// Rows as the version before wrote them.
	exec(t, e, `UPDATE projects SET knowledge = '[{"path": "docs", "about": "Start here"}, {"path": "/work/shared", "about": ""}]' WHERE id = '`+app+`'`)
	exec(t, e, `UPDATE workspaces SET knowledge = '[{"path": "/work/common", "about": "Common"}]' WHERE id = '`+ws+`'`)
	o := e.get("/knowledge?workspace_id=" + ws)
	l := o["scopes"].([]any)
	if len(l) != 2 {
		t.Fatalf("scopes: %v", l)
	}
	k := l[1].(obj)["entries"].([]any)[0].(obj)
	if k["path"] != "docs" || k["full_path"] != "/work/app/docs" || k["about"] != "Start here" || k["title"] != "" || k["group"] != "" || k["first"] != false || k["check"] != nil {
		t.Errorf("entry: %v", k)
	}
	if got := issueKinds(o); !slices.Equal(got, []string{"no_about /work/shared", "unchecked /work/common", "unchecked /work/shared", "unchecked docs"}) {
		t.Errorf("issues: %q", got)
	}

	// An older client sends path and about only. What it does not know stays; "" removes it.
	save := func(k ...any) {
		e.call(e.admin, "PUT", "/projects/"+app, obj{"workspace_id": ws, "name": "App", "machine_id": d.id, "root": "/work/app", "knowledge": k}, 200)
	}
	save(obj{"path": "docs", "about": "a", "title": "Docs", "group": "Main", "first": true})
	save(obj{"path": "docs", "about": "b"}, obj{"path": "new", "about": ""})
	if s := e.sources(app); s[0]["about"] != "b" || s[0]["title"] != "Docs" || s[0]["group"] != "Main" || s[0]["first"] != true || s[1]["title"] != "" {
		t.Errorf("after an old client: %v", s)
	}
	save(obj{"path": "docs", "about": "b", "title": "", "group": "", "first": false})
	if s := e.sources(app); s[0]["title"] != "" || s[0]["group"] != "" || s[0]["first"] != false {
		t.Errorf("after a removal: %v", s)
	}
	e.call(e.admin, "PATCH", "/workspaces/"+ws, obj{"knowledge": []any{obj{"path": "/work/common", "about": "", "title": "All"}}}, 200)
	if x := e.call(e.admin, "PATCH", "/workspaces/"+ws, obj{"knowledge": []any{obj{"path": "/work/common", "about": "x"}}}, 200)["knowledge"].([]any)[0].(obj); x["title"] != "All" || x["about"] != "x" {
		t.Errorf("workspace: %v", x)
	}
}

func TestKnowledgeChecksAndIssues(t *testing.T) {
	e, d, ws, app := shop(t, map[string]string{
		"/work/app/docs/index.md": "# Index", "/work/app/docs/a.md": "# Alpha\ntext",
		"/work/app/big/1.md": "# One", "/work/app/big/2.md": "# Two", "/work/app/big/3.md": "# Three", "/work/app/big/4.md": "# Alpha\ntext",
		"/work/common/x.md": "# X",
	}, []any{obj{"path": "/work/common", "about": "Common"}, obj{"path": "/etc/docs", "about": "Outside"}},
		[]any{obj{"path": "docs", "about": "Docs"}, obj{"path": "/work/app/docs/a.md", "about": "One"}, obj{"path": "big", "about": "Big"}, obj{"path": "gone", "about": "Gone"}, obj{"path": "/work/common/", "about": "Again"}})
	o := e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	want := []string{"duplicate_content big /work/app/docs/a.md", "duplicate_path /work/common /work/common", "missing gone", "nested /work/app/docs/a.md docs", "no_index big", "outside /etc/docs"}
	got := issueKinds(o)
	for i := range got { // of two sources with the same file either may be the first
		got[i] = strings.Replace(got[i], "duplicate_content big docs", want[0], 1)
	}
	if !slices.Equal(got, want) {
		t.Errorf("issues:\n%q, want\n%q", got, want)
	}
	if first := o["issues"].([]any)[0].(obj); first["severity"] != "error" {
		t.Errorf("errors come first: %v", first)
	}
	c := e.get("/knowledge")["scopes"].([]any)
	i := slices.IndexFunc(c, func(x any) bool { return x.(obj)["id"] == app })
	docs := c[i].(obj)["entries"].([]any)[0].(obj)["check"].(obj)
	if docs["status"] != "ok" || docs["index"] != "index.md" || docs["documents"] != 2.0 || docs["machine_name"] != "desk" || docs["outline"].([]any)[0].(obj)["title"] != "Alpha" {
		t.Errorf("check: %v", docs)
	}

	// A machine that is not there: what was known stays, and new sources say why.
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 day'`)
	exec(t, e, `DELETE FROM knowledge_checks WHERE path = '/work/app/big'`)
	n := d.count(kb.OpCheck)
	o = e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	if b, _ := json.Marshal(o["issues"]); !strings.Contains(string(b), `offline`) || !slices.Contains(issueKinds(o), "unchecked big") || !slices.Contains(issueKinds(o), "missing gone") {
		t.Errorf("offline: %s", b)
	}
	if d.count(kb.OpCheck) != n {
		t.Error("a machine that is offline was asked")
	}
}

func TestKnowledgeAnswersOfAMachineAreNotTrusted(t *testing.T) {
	e, d, ws, _ := shop(t, map[string]string{"/work/app/docs/a.md": "# A\npassword: 'Xk29vPq7Lm41Zr'", "/work/app/docs/b.md": "# B"}, []any{}, []any{obj{"path": "docs", "about": ""}})
	at := func(p string) string { return "?machine_id=" + d.id.String() + "&path=" + p }
	x := e.get("/knowledge/document" + at("/work/app/docs/a.md"))
	if x["text"] != nil || x["excluded"].(obj)["reason"] != "secret_content" || strings.Contains(fmt.Sprint(x), "Xk29") {
		t.Errorf("a secret came through: %v", x)
	}
	if x := e.get("/knowledge/document" + at("/work/app/docs/b.md")); x["text"] != "# B" || x["excluded"] != nil {
		t.Errorf("document: %v", x)
	}
	if x := e.get("/knowledge/folder" + at("/work/app/docs")); len(x["entries"].([]any)) != 2 {
		t.Errorf("folder: %v", x)
	}
	// Only what is registered, and never through "..".
	n := d.count(kb.OpRead)
	for _, p := range []string{"/work/app/main.go", "/work/app/docs/../main.go", "/work/app/docsx/a.md", "/etc/passwd"} {
		e.call(e.admin, "GET", "/knowledge/document"+at(p), nil, 403)
		e.call(e.admin, "GET", "/knowledge/folder"+at(p), nil, 403)
	}
	e.call(e.admin, "GET", "/knowledge/document"+at("docs/a.md"), nil, 400)
	other := e.machine("other", true)
	e.call(e.admin, "GET", "/knowledge/document?machine_id="+other.id.String()+"&path=/work/app/docs/b.md", nil, 403) // the project is not there
	if d.count(kb.OpRead) != n {
		t.Error("the machine was asked")
	}
	d.set(func() { d.deny[kb.OpRead] = "no" })
	if x := e.call(e.admin, "GET", "/knowledge/document"+at("/work/app/docs/b.md"), nil, 409); x["error"].(obj)["code"] != "refused" {
		t.Errorf("refused: %v", x)
	}

	// Rights.
	viewer := e.token("viewer", nil)
	e.call(viewer, "GET", "/knowledge", nil, 200)
	id := uuid.NewString()
	for _, r := range [][2]string{{"POST", "/knowledge/check"}, {"DELETE", "/knowledge/imports/" + id}, {"POST", "/knowledge/imports/" + id + "/preview"}, {"POST", "/knowledge/imports/" + id + "/apply"}, {"POST", "/knowledge/exports"},
		{"POST", "/knowledge/changes/" + id + "/undo"}, {"POST", "/knowledge/tidy"}, {"POST", "/knowledge/tidy/" + id + "/start"}, {"POST", "/knowledge/tidy/" + id + "/apply"}, {"POST", "/knowledge/tidy/" + id + "/discard"}} {
		e.call(viewer, r[0], r[1], obj{}, 403)
	}
	e.send(viewer, 403, named{"a.md", "# A"})
	e.call(d.token, "GET", "/knowledge", nil, 403)
	e.call(e.admin, "GET", "/collector/knowledge/"+id+"/bundle", nil, 403)
	e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": uuid.NewString(), "include_workspace": true}, 400)
	_ = ws
}

func TestKnowledgeBundleBelongsToOneMachine(t *testing.T) {
	e := newEnv(t)
	m, other := e.machine("desk", true), e.machine("other", true)
	p := filepath.Join(t.TempDir(), "change")
	if err := os.WriteFile(p, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, _ := e.s.asks.open(m.id, kb.Request{Op: kb.OpApply}, p)
	defer e.s.asks.close(id)
	at := "/collector/knowledge/" + id.String() + "/bundle"
	if code, _, _ := e.fetch(m.token, at); code != 404 {
		t.Errorf("before the command was sent: %d", code)
	}
	m.e.s.asks.take(m.id)
	if code, _, _ := e.fetch(other.token, at); code != 404 {
		t.Errorf("another machine: %d", code)
	}
	e.call(other.token, "POST", "/collector/commands/"+id.String()+"/ack", obj{"accepted": true, "knowledge": obj{}}, 404)
	e.call(m.token, "POST", at, nil, 404) // nothing is collected
	if l, _ := os.ReadDir(filepath.Join(e.s.cfg.DataDir, "knowledge")); len(l) != 0 {
		t.Errorf("%d files of a refused upload are kept", len(l))
	}
	if code, b, _ := e.fetch(m.token, at); code != 200 || b != "synthetic" {
		t.Errorf("its own: %d %q", code, b)
	}
}

func TestKnowledgeImport(t *testing.T) {
	e, d, ws, app := shop(t, map[string]string{"/work/app/docs/same.md": "# Same", "/work/app/docs/other.md": "# Mine"}, []any{}, []any{obj{"path": "docs", "about": "Docs"}})
	before := d.all()
	up := e.send(e.admin, 201, named{"same.md", "# Same"}, named{"other.md", "# Theirs"}, named{"guides/new.md", "# New"}, named{".env", "A=1"}, named{"key.md", "The key is " + awsKey}, named{"run.sh", "echo"})
	if up["kind"] != "files" || up["from"] != nil || len(up["files"].([]any)) != 3 || len(up["excluded"].([]any)) != 3 {
		t.Fatalf("upload: %v", up)
	}
	if b, _ := json.Marshal(up); strings.Contains(string(b), awsKey) {
		t.Errorf("the answer has the key: %s", b)
	}
	id := up["id"].(string)
	e.get("/knowledge/imports/" + id)
	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/app/docs/", "on_conflict": "skip"}
	with := func(more obj) obj { x := maps.Clone(in); maps.Copy(x, more); return x }
	plan := func(more obj) (obj, string) {
		t.Helper()
		p := e.call(e.admin, "POST", "/knowledge/imports/"+id+"/preview", with(more), 200)
		out := []string{}
		for _, f := range p["files"].([]any) {
			f := f.(obj)
			out = append(out, f["action"].(string)+" "+f["to"].(string))
		}
		return p, strings.Join(out, ", ")
	}
	_, skip := plan(nil)
	_, replace := plan(obj{"on_conflict": "replace"})
	p, copied := plan(obj{"on_conflict": "copy"})
	cp := copyName("other.md", kb.Hash([]byte("# Theirs")))
	if skip != "same same.md, skip other.md, create guides/new.md" || replace != "same same.md, replace other.md, create guides/new.md" || copied != "same same.md, copy "+cp+", create guides/new.md" {
		t.Errorf("plans:\n%s\n%s\n%s", skip, replace, copied)
	}
	if len(p["sources"].([]any)) != 0 { // docs holds them already
		t.Errorf("sources: %v", p["sources"])
	}
	if !maps.Equal(before, d.all()) || d.count(kb.OpApply) != 0 {
		t.Fatal("a preview wrote something")
	}
	for _, bad := range []obj{{"folder": "docs"}, {"on_conflict": "overwrite"}, {"machine_id": uuid.NewString()}, {"target": obj{"kind": "project", "id": ws}}} {
		e.call(e.admin, "POST", "/knowledge/imports/"+id+"/preview", with(bad), 400)
	}
	if x := e.call(e.admin, "POST", "/knowledge/imports/"+id+"/preview", with(obj{"folder": "/etc"}), 409); x["error"].(obj)["code"] != "refused" {
		t.Errorf("a folder that is not allowed: %v", x)
	}

	// Only what was seen is carried out.
	r, _ := plan(obj{"on_conflict": "replace"})
	apply := "/knowledge/imports/" + id + "/apply"
	if x := e.call(e.admin, "POST", apply, with(obj{"digest": r["digest"]}), 409); x["error"].(obj)["code"] != "changed" {
		t.Errorf("another choice than in the preview: %v", x)
	}
	d.set(func() { d.files["/work/app/docs/other.md"] = "# Edited" })
	e.call(e.admin, "POST", apply, with(obj{"digest": r["digest"], "on_conflict": "replace"}), 409)
	if d.count(kb.OpApply) != 0 {
		t.Error("it was written although the file changed")
	}
	before = d.all()
	r, _ = plan(obj{"on_conflict": "replace"})
	out := e.call(e.admin, "POST", apply, with(obj{"digest": r["digest"], "on_conflict": "replace"}), 200)
	c := out["change"].(obj)
	if c["status"] != "APPLIED" || c["created"] != 1.0 || c["replaced"] != 1.0 || d.all()["/work/app/docs/other.md"] != "# Theirs" || d.all()["/work/app/docs/guides/new.md"] != "# New" {
		t.Errorf("change: %v %v", c, d.all())
	}
	if _, err := os.Stat(e.s.knowledgePath(uuid.MustParse(c["id"].(string)))); err == nil {
		t.Error("the texts of the change are still kept")
	}

	// Again: nothing to do, no second copy, no second source.
	for _, how := range []string{"replace", "copy", "skip"} {
		p, all := plan(obj{"on_conflict": how})
		if all != "same same.md, same other.md, same guides/new.md" {
			t.Errorf("again with %s: %s", how, all)
		}
		n := d.count(kb.OpApply)
		if x := e.call(e.admin, "POST", apply, with(obj{"digest": p["digest"], "on_conflict": how}), 200)["change"].(obj); x["status"] != "APPLIED" || x["created"] != 0.0 {
			t.Errorf("again: %v", x)
		}
		if d.count(kb.OpApply) != n {
			t.Error("the machine was asked to write nothing")
		}
	}
	undo := "/knowledge/changes/" + c["id"].(string) + "/undo"
	if x := e.call(e.admin, "POST", undo, nil, 200); x["status"] != "UNDONE" || !maps.Equal(before, d.all()) {
		t.Errorf("undo: %v %v", x, d.all())
	}
	e.call(e.admin, "POST", undo, nil, 409)
	if n := len(items(e.get("/knowledge/changes?workspace_id=" + ws))); n != 4 {
		t.Errorf("changes: %d", n)
	}
	log := e.sql(`SELECT string_agg(action || ' ' || detail::text, E'\n') FROM audit_log`)
	for _, w := range []string{"knowledge.upload", "knowledge.import", "knowledge.undo"} {
		if !strings.Contains(log, w) {
			t.Errorf("no %s in the audit log", w)
		}
	}
	if strings.Contains(log, awsKey) || strings.Contains(log, "# Theirs") {
		t.Error("the audit log has contents")
	}
	e.call(e.admin, "DELETE", "/knowledge/imports/"+id, nil, 204)
	e.call(e.admin, "GET", "/knowledge/imports/"+id, nil, 404)
	if _, err := os.Stat(e.s.knowledgePath(uuid.MustParse(id))); err == nil {
		t.Error("the upload is still there")
	}
}

func TestKnowledgeImportSources(t *testing.T) {
	e, d, ws, app := shop(t, map[string]string{}, []any{}, []any{})
	load := func(target obj, folder string, files ...named) []string {
		t.Helper()
		up := e.send(e.admin, 201, files...)
		in := obj{"target": target, "machine_id": d.id, "folder": folder, "on_conflict": "skip"}
		in["digest"] = e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/preview", in, 200)["digest"]
		o := e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/apply", in, 200)["overview"].(obj)
		var out []string
		for _, x := range o["scopes"].([]any) {
			if x := x.(obj); x["id"] == target["id"] {
				for _, k := range x["entries"].([]any) {
					out = append(out, k.(obj)["path"].(string))
				}
			}
		}
		return out
	}
	project := obj{"kind": "project", "id": app}
	if l := load(project, "/work/app", named{"kb/a.md", "# A"}, named{"kb/b.md", "# B"}, named{"readme.md", "# R"}); !slices.Equal(l, []string{"kb", "readme.md"}) { // never the whole project
		t.Errorf("into the root: %q", l)
	}
	if l := load(project, "/work/app/more", named{"a.md", "# A2"}, named{"b.md", "# B2"}); !slices.Equal(l, []string{"kb", "readme.md", "more"}) {
		t.Errorf("into a folder: %q", l)
	}
	if l := load(obj{"kind": "workspace", "id": ws}, "/work/common", named{"one.md", "# One"}); !slices.Equal(l, []string{"/work/common/one.md"}) {
		t.Errorf("one file: %q", l)
	}

	// Two sources with one name, a place that the machine refuses, and the way back.
	d.set(func() { d.links["/work/new/link.md"] = true })
	up := e.send(e.admin, 201, named{"x.zip", zipOf(named{"link.md", "# L"}, named{"ok.md", "# OK"})})
	in := obj{"target": project, "machine_id": d.id, "folder": "/work/new", "on_conflict": "skip"}
	p := e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/preview", in, 200)
	if f := p["files"].([]any)[0].(obj); f["action"] != "refused" || f["reason"] != "link" {
		t.Errorf("a link: %v", f)
	}
	in["digest"] = p["digest"]
	c := e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/apply", in, 200)["change"].(obj)
	if s := e.sources(app); len(s) != 4 || s[3]["path"] != "/work/new/ok.md" {
		t.Errorf("sources: %v", s)
	}
	// A source that a person edited since stays; the file goes.
	e.call(e.admin, "PUT", "/projects/"+app, obj{"workspace_id": ws, "name": "App", "machine_id": d.id, "root": "/work/app", "knowledge": []any{obj{"path": "kb", "about": ""}, obj{"path": "/work/new/ok.md", "about": "mine now"}}}, 200)
	e.call(e.admin, "POST", "/knowledge/changes/"+c["id"].(string)+"/undo", nil, 200)
	if s := e.sources(app); len(s) != 2 || s[1]["about"] != "mine now" {
		t.Errorf("sources after undo: %v", s)
	}
	if _, ok := d.all()["/work/new/ok.md"]; ok {
		t.Error("the file is still there")
	}
}

func TestKnowledgeUploadRefusesHarmfulZips(t *testing.T) {
	e := newEnv(t)
	link := func() string {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		h := &zip.FileHeader{Name: "a.md"}
		h.SetMode(os.ModeSymlink | 0o777)
		w, _ := z.CreateHeader(h)
		_, _ = io.WriteString(w, "/etc/passwd")
		_ = z.Close()
		return b.String()
	}()
	bomb := func() string {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("a.md")
		_, _ = w.Write(make([]byte, 19<<20))
		_ = z.Close()
		return b.String()
	}()
	for name, f := range map[string]named{
		"traversal":        {"x.zip", zipOf(named{"../../evil.md", "# x"})},
		"absolute":         {"x.zip", zipOf(named{"/etc/evil.md", "# x"})},
		"drive":            {"x.zip", zipOf(named{`C:\evil.md`, "# x"})},
		"link":             {"x.zip", link},
		"bomb":             {"x.zip", bomb},
		"twice":            {"x.zip", zipOf(named{"a.md", "1"}, named{"A.md", "2"})},
		"newer format":     {"x.zip", zipOf(named{"manifest.json", `{"format":"` + kb.Format + `","version":99,"sources":[]}`})},
		"no zip":           {"x.zip", "hello"},
		"name of one file": {"../evil.md", "# x"},
	} {
		if x := e.send(e.admin, 400, f); !strings.Contains(x["error"].(obj)["message"].(string)+fmt.Sprint(x), "refused") {
			t.Errorf("%s: %v", name, x)
		}
	}
	e.send(e.admin, 400)
	if n := e.sql(`SELECT count(*) FROM knowledge_files`); n != "0" {
		t.Errorf("%s uploads were kept", n)
	}
	if l, _ := os.ReadDir(filepath.Join(e.s.cfg.DataDir, "knowledge")); len(l) != 0 {
		t.Errorf("%d files were kept", len(l))
	}
}

func TestKnowledgeExportComesBack(t *testing.T) {
	files := map[string]string{"/work/common/hello.md": "# Hello", "/work/app/docs/a.md": "# A", "/work/app/docs/sub/b.md": "# B", "/work/app/docs/.env": "TOKEN=1", "/work/app/docs/mat-khau.md": "x",
		"/work/app/docs/github" + "token.txt": "x", "/work/app/docs/My Credentials.pdf": "x", "/work/app/docs/key.md": "The key is " + awsKey, "/work/app/one/a.md": "# Other A", "/work/app/adr.md": "# ADR"}
	e, _, ws, app := shop(t, files, []any{obj{"path": "/work/common", "about": "Common", "title": "Shared", "group": "Main", "first": true}},
		[]any{obj{"path": "docs", "about": "Docs", "title": "Documents"}, obj{"path": "adr.md", "about": "Decisions"}, obj{"path": "/work/common", "about": "Same place"}})
	x := e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": ws, "include_workspace": true}, 201)
	why := map[string]string{}
	for _, y := range x["excluded"].([]any) {
		why[y.(obj)["path"].(string)] = y.(obj)["reason"].(string)
	}
	if x["files"] != 4.0 || len(x["sources"].([]any)) != 3 || len(why) != 5 || why["docs/key.md"] != "secret_content" || why["docs/.env"] != "secret_name" || why["docs/mat-khau.md"] != "secret_name" {
		t.Errorf("export: %v", x)
	}
	code, data, h := e.fetch(e.admin, "/knowledge/exports/"+x["id"].(string)+"/content")
	if code != 200 || h.Get("Content-Type") != "application/zip" || !strings.Contains(h.Get("Content-Disposition"), "knowledge-shop-") {
		t.Fatalf("content: %d %v", code, h)
	}
	pkg, err := kb.ReadZip([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(pkg)
	if strings.Contains(string(raw), awsKey) || strings.Contains(string(raw), "/work") || strings.Contains(string(raw), "not what the server said") {
		t.Errorf("the package says too much: %s", raw)
	}

	// Into another installation, twice.
	e2, d2, _, app2 := shop(t, map[string]string{}, []any{}, []any{})
	in := obj{"target": obj{"kind": "project", "id": app2}, "machine_id": d2.id, "folder": "/work/kb", "on_conflict": "copy"}
	for range 2 {
		up := e2.send(e2.admin, 201, named{"k.zip", data})
		if up["kind"] != "bundle" || up["from"].(obj)["workspace"] != "Shop" {
			t.Fatalf("upload: %v", up)
		}
		p := e2.call(e2.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/preview", in, 200)
		in["digest"] = p["digest"]
		e2.call(e2.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/apply", in, 200)
	}
	if got := d2.all(); len(got) != 4 || got["/work/kb/common/hello.md"] != "# Hello" || got["/work/kb/docs/sub/b.md"] != "# B" || got["/work/kb/adr.md"] != "# ADR" {
		t.Errorf("files: %v", got)
	}
	s := e2.sources(app2)
	if len(s) != 3 || s[0]["path"] != "/work/kb/common" || s[0]["title"] != "Shared" || s[0]["group"] != "Main" || s[0]["first"] != true || s[0]["about"] != "Common" {
		t.Errorf("sources: %v", s)
	}

	// A secret in the notes of a source.
	exec(t, e, `UPDATE projects SET knowledge = '[{"path": "adr.md", "about": "The key is `+awsKey+`"}]' WHERE id = '`+app+`'`)
	y := e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": ws}, 201)
	if b, _ := json.Marshal(y); strings.Contains(string(b), awsKey) || !strings.Contains(string(b), "about: ") {
		t.Errorf("notes: %s", b)
	}
	e.s.packing <- struct{}{} // the turn was given back
	<-e.s.packing

	exec(t, e, `UPDATE knowledge_files SET expires_at = now() - interval '1 second'`)
	if code, _, _ := e.fetch(e.admin, "/knowledge/exports/"+x["id"].(string)+"/content"); code != 404 {
		t.Errorf("after a day: %d", code)
	}
	before := time.Now().Add(-time.Hour) // a young file may just be on its way
	for _, id := range []any{x["id"], y["id"]} {
		if err := os.Chtimes(e.s.knowledgePath(uuid.MustParse(id.(string))), before, before); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.s.cleanKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.ReadDir(filepath.Join(e.s.cfg.DataDir, "knowledge")); len(l) != 0 || e.sql(`SELECT count(*) FROM knowledge_files`) != "0" {
		t.Errorf("%d files are left", len(l))
	}
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 day'`)
	e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": ws, "project_ids": []string{app}}, 409)
}

// A machine that wrote the files but whose answer is lost, also over a restart.
func TestKnowledgeChangeWithoutAnswer(t *testing.T) {
	old := askTime[kb.OpApply]
	askTime[kb.OpApply] = 700 * time.Millisecond
	t.Cleanup(func() { askTime[kb.OpApply] = old })
	e, d, _, app := shop(t, map[string]string{}, []any{}, []any{})
	add := func(name string) obj {
		t.Helper()
		up := e.send(e.admin, 201, named{name, "# " + name})
		in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/kb", "on_conflict": "skip"}
		in["digest"] = e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/preview", in, 200)["digest"]
		return e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/apply", in, 200)["change"].(obj)
	}
	d.set(func() { d.mute[kb.OpApply] = true })
	c := add("a.md")
	if c["status"] != "APPLYING" || len(e.sources(app)) != 0 {
		t.Fatalf("change: %v", c)
	}
	e.call(e.admin, "POST", "/knowledge/changes/"+c["id"].(string)+"/undo", nil, 409)
	d.set(func() { d.mute[kb.OpApply] = false })
	// All that is needed is in the database and the data folder, so another process can go on.
	e.s.changing.Clear()
	if err := e.s.settleKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	state := func(id any) string { return e.sql(`SELECT status FROM knowledge_changes WHERE id = $1::uuid`, id) }
	e.until("the change ends", func() bool { return state(c["id"]) == "APPLIED" })
	if s := e.sources(app); len(s) != 1 || d.all()["/work/kb/a.md"] != "# a.md" {
		t.Errorf("sources: %v", s)
	}

	// Off for long, then there: it is asked once more, and that answer counts.
	d.set(func() { d.mute[kb.OpApply] = true })
	c = add("late.md")
	d.set(func() { d.mute[kb.OpApply] = false })
	exec(t, e, `UPDATE knowledge_changes SET created_at = now() - interval '2 hours' WHERE status = 'APPLYING'`)
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 day'`)
	settle := func() {
		t.Helper()
		if err := e.s.settleKnowledge(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	settle()
	if state(c["id"]) != "APPLYING" {
		t.Errorf("given up while the machine was off: %s", state(c["id"]))
	}
	exec(t, e, `UPDATE machines SET last_seen_at = now()`)
	settle()
	e.until("the late change ends", func() bool { return state(c["id"]) == "APPLIED" })

	// Never an answer: it failed, nobody knows what is there, and undo cleans up.
	d.set(func() { d.mute[kb.OpApply] = true })
	c = add("b.md")
	exec(t, e, `UPDATE knowledge_changes SET created_at = now() - interval '2 hours' WHERE status = 'APPLYING'`)
	n := d.count(kb.OpApply)
	settle()
	e.until("it is given up", func() bool { return state(c["id"]) == "FAILED" })
	if d.count(kb.OpApply) != n+1 {
		t.Errorf("asked %d times", d.count(kb.OpApply)-n)
	}
	if x := items(e.get("/knowledge/changes")); !slices.ContainsFunc(x, func(x map[string]any) bool { return x["id"] == c["id"] && x["unsure"] == true }) {
		t.Errorf("it does not say that files may have changed: %v", x)
	}
	if x := e.call(e.admin, "POST", "/knowledge/changes/"+c["id"].(string)+"/undo", nil, 200); x["status"] != "UNDONE" || x["unsure"] != false {
		t.Errorf("undo: %v", x)
	}
	if _, ok := d.all()["/work/kb/b.md"]; ok || len(e.sources(app)) != 2 {
		t.Error("the file or its source is still there")
	}

	// A machine that never comes back.
	c = add("c.md")
	exec(t, e, `UPDATE knowledge_changes SET created_at = now() - interval '8 days' WHERE status = 'APPLYING'`)
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '8 days'`)
	settle()
	if state(c["id"]) != "FAILED" {
		t.Errorf("state: %s", state(c["id"]))
	}
	exec(t, e, `UPDATE machines SET last_seen_at = now()`)
	d.set(func() { delete(d.files, "/work/kb/c.md") })

	// A refusal is known: nothing was written.
	d.set(func() { d.mute[kb.OpApply] = false; d.deny[kb.OpApply] = "disk full" })
	up := e.send(e.admin, 201, named{"c.md", "# C"})
	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/kb", "on_conflict": "skip"}
	in["digest"] = e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/preview", in, 200)["digest"]
	e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/apply", in, 409)
	l := items(e.get("/knowledge/changes"))[0]
	if l["status"] != "FAILED" || !strings.Contains(l["error"].(string), "disk full") {
		t.Errorf("refused: %v", l)
	}
	if l["unsure"] != false {
		t.Error("a plain refusal is unsure")
	}
	e.call(e.admin, "POST", "/knowledge/changes/"+l["id"].(string)+"/undo", nil, 409)

	// A refusal after files were written that did not come back.
	d.set(func() { d.deny[kb.OpApply] = "x.md: disk full; not everything could be brought back: c.md: disk full" })
	in["digest"] = e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/preview", in, 200)["digest"]
	e.call(e.admin, "POST", "/knowledge/imports/"+up["id"].(string)+"/apply", in, 409)
	if l := items(e.get("/knowledge/changes"))[0]; l["status"] != "FAILED" || l["unsure"] != true {
		t.Errorf("partly done: %v", l)
	}
}

// The words by which a refusal is known to have left something behind are the collector's.
func TestPartlyWordsOfTheCollector(t *testing.T) {
	b, err := os.ReadFile("../collector/knowledge_change.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range append(partly, "nothing was undone", "the folder cannot be used") {
		if !strings.Contains(string(b), w) {
			t.Errorf("the collector does not say %q any more; change partly", w)
		}
	}
	if refusalCode("a later change touched the same files; nothing was undone") != codeRefused {
		t.Error("an undo that did nothing is no half change")
	}
}

func (d *disk) load(target obj, folder, on string, files ...named) obj {
	d.e.t.Helper()
	up := d.e.send(d.e.admin, 201, files...)
	in := obj{"target": target, "machine_id": d.id, "folder": folder, "on_conflict": on}
	at := "/knowledge/imports/" + up["id"].(string)
	in["digest"] = d.e.call(d.e.admin, "POST", at+"/preview", in, 200)["digest"]
	return d.e.call(d.e.admin, "POST", at+"/apply", in, 200)["change"].(obj)
}

func TestUndoKeepsWhatLaterChangesNeed(t *testing.T) {
	e, d, _, app := shop(t, map[string]string{}, []any{}, []any{})
	tg := obj{"kind": "project", "id": app}
	undo := func(c obj) { e.call(e.admin, "POST", "/knowledge/changes/"+c["id"].(string)+"/undo", nil, 200) }
	paths := func() (out string) {
		for _, k := range e.sources(app) {
			out += k["path"].(string) + ":" + k["about"].(string) + " "
		}
		return out
	}
	a := d.load(tg, "/work/kb", "skip", named{"a.md", "# A"}, named{"b.md", "# B"})
	b := d.load(tg, "/work/kb", "skip", named{"c.md", "# C"})
	c := d.load(tg, "/work/kb", "skip", named{"d.md", "# D"})
	undo(a)
	if paths() != "/work/kb: " || len(d.all()) != 2 {
		t.Errorf("after the first: %q %v", paths(), d.all())
	}
	undo(b)
	if paths() != "/work/kb: " {
		t.Errorf("after the second: %q", paths())
	}
	undo(c)
	if paths() != "" || len(d.all()) != 0 {
		t.Errorf("after the last: %q %v", paths(), d.all())
	}

	// The last one first: nothing else needs the source of the first.
	a = d.load(tg, "/work/kb", "skip", named{"a.md", "# A"}, named{"b.md", "# B"})
	b = d.load(tg, "/work/kb", "skip", named{"c.md", "# C"})
	undo(b)
	undo(a)
	if paths() != "" {
		t.Errorf("in the other order: %q", paths())
	}

	// A later change of the notes goes back to what was there before the first.
	pack := func(about, text string) named {
		var z bytes.Buffer
		if err := kb.WriteZip(&z, kb.Manifest{Sources: []kb.ManifestSource{{Key: "s1", Kind: kb.KindDirectory, Scope: "project", Source: kb.Source{Path: "kb", About: about}, Files: []kb.Doc{{Path: about + ".md"}}}}},
			func(int, string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }); err != nil {
			t.Fatal(err)
		}
		return named{"kb.zip", z.String()}
	}
	a = d.load(tg, "/work", "replace", pack("one", "# 1"))
	b = d.load(tg, "/work", "replace", pack("two", "# 2"))
	undo(a)
	if paths() != "/work/kb:two " {
		t.Errorf("notes: %q", paths())
	}
	undo(b)
	if paths() != "" {
		t.Errorf("notes after both: %q", paths())
	}
}

func TestUndoWithoutAnswerGoesOn(t *testing.T) {
	old := askTime[kb.OpUndo]
	askTime[kb.OpUndo] = 700 * time.Millisecond
	t.Cleanup(func() { askTime[kb.OpUndo] = old })
	e, d, _, app := shop(t, map[string]string{}, []any{}, []any{})
	tg := obj{"kind": "project", "id": app}
	c := d.load(tg, "/work/kb", "skip", named{"a.md", "# A"})
	at := "/knowledge/changes/" + c["id"].(string) + "/undo"
	d.set(func() { d.mute[kb.OpUndo] = true })
	if x := e.call(e.admin, "POST", at, nil, 202); x["id"] != c["id"] || x["status"] != "APPLIED" || x["undoing"] != true {
		t.Errorf("no answer: %v", x)
	}
	now := func() obj { return items(e.get("/knowledge/changes"))[0] }
	if x := now(); x["status"] != "APPLIED" || x["undoing"] != true {
		t.Errorf("change: %v", x)
	}
	d.set(func() { d.mute[kb.OpUndo] = false })
	e.s.changing.Clear() // a restart
	if err := e.s.settleKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.until("the undo", func() bool { return now()["status"] == "UNDONE" })
	if x := now(); x["undoing"] != false || len(e.sources(app)) != 0 || len(d.all()) != 0 {
		t.Errorf("after the undo: %v %v", x, e.sources(app))
	}
	e.until("the note in the audit log", func() bool {
		return e.sql(`SELECT count(*) FROM audit_log WHERE action = 'knowledge.undo' AND actor = 'Mission Control'`) == "1"
	})

	// A refusal ends it, and the change stands.
	c = d.load(tg, "/work/kb", "skip", named{"a.md", "# A"})
	at = "/knowledge/changes/" + c["id"].(string) + "/undo"
	d.set(func() { d.deny[kb.OpUndo] = "a.md was changed after this; nothing was undone" })
	e.call(e.admin, "POST", at, nil, 409)
	if x := now(); x["status"] != "APPLIED" || x["undoing"] != false || !strings.Contains(x["error"].(string), "nothing was undone") {
		t.Errorf("refused: %v", x)
	}
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 day'`)
	e.call(e.admin, "POST", at, nil, 409)
	if now()["undoing"] != false {
		t.Error("it was never sent, so nothing goes on")
	}
}

func TestLargeFilesOneAtATime(t *testing.T) {
	old, wait := largeTime, answerWait
	largeTime, answerWait = 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { largeTime, answerWait = old, wait })
	e, d, ws, app := shop(t, map[string]string{"/work/app/docs/a.md": "# A"}, []any{}, []any{obj{"path": "docs", "about": ""}})
	slow := func(d time.Duration) { answerWait = d }
	slow(20 * time.Second)
	up := e.send(e.admin, 201, named{"b.md", "# B"})
	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/app/docs", "on_conflict": "skip"}
	at := "/knowledge/imports/" + up["id"].(string)
	done, err := e.s.large(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.large(t.Context()); codeOf(err) != "conflict" {
		t.Errorf("two at a time: %v", err)
	}
	in["digest"] = e.call(e.admin, "POST", at+"/preview", in, 200)["digest"] // it needs no contents
	pkg, _, closed, err := e.s.openImport(t.Context(), uuid.MustParse(up["id"].(string)))
	if err != nil || len(pkg.Files) != 1 || pkg.Files[0].Data != nil || pkg.Files[0].SHA256 == "" {
		t.Errorf("a preview has the contents: %v %v", pkg, err)
	}
	closed()

	// What must wait for its turn is not lost: it goes on after the answer.
	slow(100 * time.Millisecond)
	next := e.send(e.admin, 202, named{"c.md", "# C"})
	gone := e.send(e.admin, 202, named{"gone.md", "# G"})
	bad := e.send(e.admin, 202, named{"x.zip", "no zip"})
	x := e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": ws, "include_workspace": true}, 202)
	slow(20 * time.Second)
	if next["state"] != "WORKING" || next["files_total"] != nil || x["state"] != "WORKING" {
		t.Errorf("under way: %v %v", next, x)
	}
	waits := "/knowledge/imports/" + next["id"].(string)
	e.call(e.admin, "GET", waits+"/files", nil, 409)
	e.call(e.admin, "POST", waits+"/preview", in, 409)
	if code, _, _ := e.fetch(e.admin, "/knowledge/exports/"+x["id"].(string)+"/content"); code != 409 {
		t.Errorf("an export that is not ready: %d", code)
	}
	if err := e.s.cleanKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.call(e.admin, "DELETE", "/knowledge/imports/"+gone["id"].(string), nil, 204)
	e.call(e.admin, "POST", at+"/apply", in, 200) // it searches nothing
	done()
	done()
	state := func(kind string, o obj) obj {
		return e.call(e.admin, "GET", "/knowledge/"+kind+"/"+o["id"].(string), nil, 200)
	}
	e.until("the upload is ready", func() bool { return state("imports", next)["state"] == "READY" })
	e.until("the export is ready", func() bool { return state("exports", x)["state"] == "READY" })
	e.until("the bad one fails", func() bool { return state("imports", bad)["state"] == "FAILED" })
	if y := state("imports", bad); !strings.Contains(y["error"].(string), "refused") {
		t.Errorf("failed: %v", y)
	}
	if y := state("imports", next); y["files_total"] != 1.0 || len(y["files"].([]any)) != 1 {
		t.Errorf("ready: %v", y)
	}
	e.call(e.admin, "GET", "/knowledge/imports/"+gone["id"].(string), nil, 404)
	e.call(e.admin, "POST", "/knowledge/imports/"+bad["id"].(string)+"/preview", in, 409)
	if d.all()["/work/app/docs/b.md"] != "# B" {
		t.Errorf("files: %v", d.all())
	}
	// Two uploads and the export; what was only on its way is gone.
	if l, _ := os.ReadDir(filepath.Join(e.s.cfg.DataDir, "knowledge")); len(l) != 3 {
		t.Errorf("%d files are kept", len(l))
	}
	e.call(e.admin, "DELETE", "/knowledge/exports/"+x["id"].(string), nil, 204)
	e.call(e.admin, "GET", "/knowledge/exports/"+x["id"].(string), nil, 404)

	// The turn is free while a machine writes.
	d.set(func() { d.mute[kb.OpApply] = true })
	up = e.send(e.admin, 201, named{"d.md", "# D"})
	at = "/knowledge/imports/" + up["id"].(string)
	in["digest"] = e.call(e.admin, "POST", at+"/preview", in, 200)["digest"]
	oldApply := askTime[kb.OpApply]
	askTime[kb.OpApply] = time.Second
	defer func() { askTime[kb.OpApply] = oldApply }()
	end := make(chan struct{})
	n := d.count(kb.OpApply)
	go func() { defer close(end); e.call(e.admin, "POST", at+"/apply", in, 200) }()
	e.until("the machine is asked", func() bool { return d.count(kb.OpApply) > n })
	e.send(e.admin, 201, named{"e.md", "# E"})
	<-end
}

func TestKnowledgeInTheRun(t *testing.T) {
	files := map[string]string{"/work/kb/index.md": "# Index", "/work/app/adr/one.md": "# Use queues", "/work/app/adr/two.md": "# Use SQL", "/work/first/a.md": "# A"}
	e, d, ws, app := shop(t, files, []any{obj{"path": "/work/kb", "about": "Common", "title": "Handbook"}},
		[]any{obj{"path": "adr", "about": "Decisions", "group": "Design"}, obj{"path": "/work/gone", "about": "Old"}, obj{"path": "/work/first", "about": "", "first": true}})
	text := func() (string, []any) {
		t.Helper()
		id := e.call(e.admin, "POST", "/tasks", obj{"title": "x", "workspace_id": ws, "project_id": app, "exec_config": obj{"provider": "fake", "machine_id": d.id, "cwd": "/work/app"}}, 201)["id"].(string)
		e.call(e.admin, "POST", "/tasks/"+id+"/run", obj{}, 202)
		s := d.run()
		d.begin(s)
		d.finish(s, "ok")
		dirs, _ := s["add_dirs"].([]any)
		return s["instructions"].(string), dirs
	}
	s, dirs := text() // before the first look it is as it always was
	if strings.Contains(s, "MISSING") || strings.Contains(s, "Start with its index") || !slices.Contains(dirs, any("/work/gone")) {
		t.Errorf("without a look: %v\n%s", dirs, s)
	}
	e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	s, dirs = text()
	at := 0
	for _, want := range []string{"- /work/kb (Handbook): Common\n  Start with its index: /work/kb/index.md\n", "# Project knowledge", "Read first:\n- /work/first\n", "- /work/gone: Old\n  MISSING on this machine",
		"Design:\n- /work/app/adr: Decisions\n  It has no index. Documents:\n    one.md: Use queues\n    two.md: Use SQL\n"} {
		i := strings.Index(s[at:], want)
		if i < 0 {
			t.Fatalf("no %q in its place:\n%s", want, s)
		}
		at += i
	}
	if slices.Contains(dirs, any("/work/gone")) || !slices.Contains(dirs, any("/work/kb")) {
		t.Errorf("folders: %v", dirs)
	}

	// An old look does not keep a folder from the agent that may be back.
	exec(t, e, `UPDATE knowledge_checks SET checked_at = now() - interval '1 hour'`)
	if _, dirs := text(); !slices.Contains(dirs, any("/work/gone")) {
		t.Errorf("folders after an old look: %v", dirs)
	}

	// A huge source does not fill the context.
	d.set(func() {
		for i := range 500 {
			d.files[fmt.Sprintf("/work/app/adr/%03d.md", i)] = "# " + strings.Repeat("long ", 30)
		}
	})
	e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	if s, _ := text(); len(s) > 12_000 || !strings.Contains(s, " more\n") {
		t.Errorf("%d characters:\n%s", len(s), s)
	}
}

func TestAssistantKnowledge(t *testing.T) {
	long := "# Long\n" + strings.Repeat("ạ", 50_000)
	e, d, ws, app := shop(t, map[string]string{"/work/app/docs/a.md": "# A", "/work/app/docs/long.md": long}, []any{}, []any{obj{"path": "docs", "about": "Docs", "title": "T", "first": true}})
	e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	e.call(e.admin, "POST", "/assistant/conversations", obj{"text": "Hello"}, 201)
	s := d.run()
	if s["isolated"] == true {
		t.Error("the assistant needs its tools")
	}
	d.begin(s)
	call := func(want int, tool string, args obj) any {
		t.Helper()
		return e.call(d.token, "POST", "/assistant/call", obj{"execution_id": s["execution_id"], "tool": tool, "arguments": args}, want)["result"]
	}
	if b, _ := json.Marshal(call(200, "list_knowledge", obj{"project_id": app})); !strings.Contains(string(b), `"/work/app/docs"`) || !strings.Contains(string(b), `"long.md"`) {
		t.Errorf("list: %s", b)
	}
	if x := call(200, "read_knowledge", obj{"path": "/work/app/docs/a.md"}).(obj); x["text"] != "# A" {
		t.Errorf("read: %v", x)
	}
	x := call(200, "read_knowledge", obj{"path": "/work/app/docs/long.md"}).(obj)
	y := call(200, "read_knowledge", obj{"path": "/work/app/docs/long.md", "from": x["next_from"]}).(obj)
	if x["text"].(string)+y["text"].(string) != long || y["next_from"] != nil || x["truncated"] != true {
		t.Error("a long document does not come in whole parts")
	}
	call(403, "read_knowledge", obj{"path": "/work/app/main.go", "machine_id": d.id})
	call(409, "read_knowledge", obj{"path": "/work/app/main.go"})

	got := call(200, "add_knowledge", obj{"project_id": app, "name": "deploy", "text": "# Deploy"}).(obj)
	if got["file"] != "/work/app/docs/deploy.md" || got["state"] != "APPLIED" || d.all()["/work/app/docs/deploy.md"] != "# Deploy" {
		t.Errorf("add: %v", got)
	}
	call(409, "add_knowledge", obj{"project_id": app, "name": "deploy", "text": "# Other"})
	call(200, "add_knowledge", obj{"project_id": app, "name": "deploy", "text": "# Other", "replace": true})
	for _, bad := range []obj{{"name": "x", "text": "The key is " + awsKey}, {"name": ".env", "text": "a"}, {"name": "../x.md", "text": "a"}, {"name": "run.sh", "text": "a"}, {"name": "x"}} {
		bad["project_id"] = app
		call(400, "add_knowledge", bad)
	}
	got = call(200, "add_knowledge", obj{"workspace_id": ws, "name": "team.md", "text": "# Team", "folder": "/work/team", "about": "Who we are"}).(obj)
	if b, _ := json.Marshal(got["sources"]); !strings.Contains(string(b), "Who we are") && !strings.Contains(e.sql(`SELECT knowledge FROM workspaces WHERE id = $1::uuid`, ws), "Who we are") {
		t.Errorf("the note: %s", b)
	}
	if len(d.all()) != 4 {
		t.Errorf("files: %d", len(d.all()))
	}

	// What the assistant leaves out of the list stays.
	call(200, "set_project", obj{"project_id": app, "knowledge": []any{obj{"path": "docs", "about": "New"}}})
	if s := e.sources(app); s[0]["about"] != "New" || s[0]["title"] != "T" || s[0]["first"] != true {
		t.Errorf("set_project: %v", s)
	}
	if strings.Contains(e.sql(`SELECT string_agg(detail::text, ' ') FROM audit_log`), "# Deploy") {
		t.Error("the audit log has contents")
	}
}

func TestKnowledgeDailyLook(t *testing.T) {
	e, d, _, _ := shop(t, map[string]string{"/work/app/docs/a.md": "# A"}, []any{}, []any{obj{"path": "docs", "about": ""}})
	seen := func() string { return e.sql(`SELECT count(*) FROM knowledge_checks WHERE status = 'ok'`) }
	if err := e.s.refreshKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.until("the look", func() bool { return seen() == "1" })
	again := func(age string) int {
		t.Helper()
		exec(t, e, `UPDATE knowledge_checks SET checked_at = now() - interval '`+age+`'`)
		n := d.count(kb.OpCheck)
		if err := e.s.refreshKnowledge(t.Context()); err != nil {
			t.Fatal(err)
		}
		return d.count(kb.OpCheck) - n
	}
	if again("20 hours") != 0 || again("25 hours") != 1 {
		t.Error("a good source is looked at once a day")
	}
	// What was missing may come back at any time.
	exec(t, e, `UPDATE knowledge_checks SET status = 'missing'`)
	if again("1 minute") != 0 || again("5 minutes") != 1 || seen() != "1" {
		t.Error("a missing source is looked at again after some minutes")
	}
}
