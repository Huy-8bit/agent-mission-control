package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	kb "missioncontrol/internal/knowledge"
)

// rows gets all pages of a list of files.
func (e *env) rows(at, query string, limit int) (out []obj, total float64) {
	e.t.Helper()
	after := 0.0
	for {
		p := e.get(fmt.Sprintf("%s/files?limit=%d&after=%d&%s", at, limit, int(after), query))
		for _, x := range p["items"].([]any) {
			out = append(out, x.(obj))
		}
		if total = p["total"].(float64); p["next"] == nil {
			return out, total
		}
		if p["next"].(float64) <= after {
			e.t.Fatal("the pages do not go on")
		}
		after = p["next"].(float64)
	}
}

func TestKnowledgeOfManyFiles(t *testing.T) {
	const good, bad = 2500, 230
	e, d, ws, app := shop(t, map[string]string{"/work/app/docs/f/0007.md": "# Mine", "/work/app/docs/f/0008.md": "# 8"}, []any{}, []any{obj{"path": "docs", "about": "Docs"}})
	var l []named
	for i := range good {
		l = append(l, named{fmt.Sprintf("f/%04d.md", i), fmt.Sprintf("# %d", i)})
	}
	for i := range bad {
		l = append(l, named{fmt.Sprintf("f/s%03d.md", i), "The key is " + awsKey})
	}
	d.set(func() { d.links["/work/app/docs/f/2499.md"] = true })
	up := e.send(e.admin, 201, l...)
	if up["name"] != "2730 files" || up["files_total"] != 2500.0 || up["excluded_total"] != 230.0 || up["unscanned_total"] != 0.0 || len(up["files"].([]any)) != 200 || len(up["excluded"].([]any)) != 200 {
		t.Fatalf("totals: %v %v %v, %d and %d shown", up["name"], up["files_total"], up["excluded_total"], len(up["files"].([]any)), len(up["excluded"].([]any)))
	}
	at := "/knowledge/imports/" + up["id"].(string)
	files, total := e.rows(at, "", 500)
	if len(files) != good || total != good || files[good-1]["path"] != "f/2499.md" || files[0]["bytes"] != 3.0 {
		t.Errorf("files: %d of %v", len(files), total)
	}
	left, total := e.rows(at, "part=excluded", 100)
	if len(left) != bad || total != bad || left[bad-1]["reason"] != "secret_content" || strings.Contains(fmt.Sprint(left), awsKey) {
		t.Errorf("left out: %d of %v, %v", len(left), total, left[bad-1])
	}
	if l, total := e.rows(at, "unscanned=true", 100); len(l) != 0 || total != 0 {
		t.Errorf("unscanned: %d", len(l))
	}

	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/app/docs", "on_conflict": "replace"}
	p := e.call(e.admin, "POST", at+"/preview", in, 200)
	if n := d.count(kb.OpStat); n != 2 {
		t.Errorf("the machine was asked %d times", n)
	}
	shown := p["files"].([]any)
	if c := p["counts"].(obj); p["files_total"] != 2500.0 || len(shown) != 200 || c["create"] != 2497.0 || c["replace"] != 1.0 || c["same"] != 1.0 || c["refused"] != 1.0 {
		t.Errorf("preview: %v %v", p["files_total"], p["counts"])
	}
	if shown[0].(obj)["action"] != "refused" || shown[1].(obj)["action"] != "replace" || shown[2].(obj)["path"] != "f/0000.md" {
		t.Errorf("the order: %v", shown[:3])
	}
	of := "part=plan&digest=" + p["digest"].(string)
	if l, total := e.rows(at, of, 500); len(l) != good || total != good || l[7]["action"] != "replace" {
		t.Errorf("plan: %d of %v", len(l), total)
	}
	if l, total := e.rows(at, of+"&action=refused", 500); len(l) != 1 || total != 1 || l[0]["reason"] != "link" || l[0]["to"] != "f/2499.md" {
		t.Errorf("refused: %v", l)
	}
	e.call(e.admin, "GET", at+"/files?part=plan&digest=other", nil, 409)
	e.call(e.admin, "GET", at+"/files?part=other", nil, 400)
	e.call(e.admin, "GET", "/knowledge/exports/"+up["id"].(string)+"/files", nil, 404)
	in["digest"] = p["digest"]
	if c := e.call(e.admin, "POST", at+"/apply", in, 200)["change"].(obj); c["status"] != "APPLIED" || c["created"] != 2497.0 || c["replaced"] != 1.0 {
		t.Errorf("change: %v", c)
	}

	d.set(func() {
		for i := range bad {
			d.files[fmt.Sprintf("/work/app/docs/k%03d.md", i)] = "The key is " + awsKey
		}
	})
	x := e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": ws}, 201)
	at = "/knowledge/exports/" + x["id"].(string)
	if x["files"] != 2499.0 || x["excluded_total"] != 230.0 || len(x["excluded"].([]any)) != 200 || x["state"] != "READY" {
		t.Errorf("export: %v %v", x["files"], x["excluded_total"])
	}
	if l, _ := e.rows(at, "", 500); len(l) != 2499 || l[0]["path"] != "docs/f/0000.md" {
		t.Errorf("files of the export: %d", len(l))
	}
	if l, _ := e.rows(at, "part=excluded", 500); len(l) != bad {
		t.Errorf("left out of the export: %d", len(l))
	}
	e.call(e.admin, "GET", at+"/files?part=plan", nil, 400)
	_, data, _ := e.fetch(e.admin, at+"/content")
	if pkg, err := kb.ReadZip([]byte(data)); err != nil || len(pkg.Files) != 2499 {
		t.Errorf("content: %v", err)
	}
}

// A machine that names only the first of many files that it left out.
func TestKnowledgeExcludedOfTheManifest(t *testing.T) {
	file := filepath.Join(t.TempDir(), "bundle")
	var b bytes.Buffer
	m := kb.Manifest{Excluded: []kb.Excluded{{Path: "a"}, {Path: "b"}}, Sources: []kb.ManifestSource{}}
	if err := errors.Join(kb.WriteZip(&b, m, nil), os.WriteFile(file, b.Bytes(), 0o600)); err != nil {
		t.Fatal(err)
	}
	for more, want := range map[bool]int{false: 1, true: 2} {
		pkg, closed, err := packed{file, []kb.Excluded{{Path: "a"}}, more}.open(t.Context())
		if err != nil || len(pkg.Excluded) != want {
			t.Fatalf("%v: %v %v", more, pkg, err)
		}
		closed()
	}
}

func TestKnowledgeOnAFullDisk(t *testing.T) {
	e, d, ws, app := shop(t, map[string]string{"/work/app/docs/a.md": "# A"}, []any{}, []any{obj{"path": "docs", "about": ""}})
	up := e.send(e.admin, 201, named{"b.md", "# B"})
	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/app/docs", "on_conflict": "skip"}
	at := "/knowledge/imports/" + up["id"].(string)
	in["digest"] = e.call(e.admin, "POST", at+"/preview", in, 200)["digest"]
	e.s.diskFree = func(string) (int64, error) { return 1<<30 - 1, nil }
	for what, x := range map[string]obj{
		"upload": e.send(e.admin, 507, named{"c.md", "# C"}),
		"export": e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": ws}, 507),
		"apply":  e.call(e.admin, "POST", at+"/apply", in, 507),
	} {
		x := x["error"].(obj)
		if x["code"] != "no_space" || x["free"] != float64(1<<30-1) || x["needed"].(float64) < float64(1<<30) {
			t.Errorf("%s: %v", what, x)
		}
	}
	if l, _ := os.ReadDir(filepath.Join(e.s.cfg.DataDir, "knowledge")); len(l) != 1 || e.sql(`SELECT count(*) FROM knowledge_files`) != "1" || e.sql(`SELECT count(*) FROM knowledge_changes`) != "0" {
		t.Errorf("%d files are kept", len(l))
	}
	// What a machine sends does not fit: the person hears of the disk of the server.
	m := e.machine("other", true)
	end := make(chan error, 1)
	go func() {
		_, _, err := e.s.askMachine(context.WithoutCancel(t.Context()), m.id, kb.Request{Op: kb.OpCollect}, "")
		end <- err
	}()
	var c []map[string]any
	e.until("the question is there", func() bool { c = e.s.asks.take(m.id); return len(c) == 1 })
	id := c[0]["id"].(uuid.UUID).String()
	e.call(m.token, "POST", "/collector/knowledge/"+id+"/bundle", obj{}, 507)
	e.call(m.token, "POST", "/collector/commands/"+id+"/ack", obj{"accepted": false, "reason": "server answered 507"}, 204)
	if err := <-end; status(err) != 507 {
		t.Errorf("a machine that sends too much: %v", err)
	}
	// The space goes while something is written.
	n := 0
	e.s.diskFree = func(string) (int64, error) {
		if n++; n > 2 {
			return 1 << 30, nil
		}
		return 1 << 40, nil
	}
	e.send(e.admin, 507, named{"c.md", "# C"})
	if l, _ := os.ReadDir(filepath.Join(e.s.cfg.DataDir, "knowledge")); len(l) != 1 {
		t.Errorf("%d files are kept", len(l))
	}
}

// slowly sends a body in pieces.
type slowly struct {
	b     []byte
	pause time.Duration
	piece int
}

func (s *slowly) Read(p []byte) (int, error) {
	if len(s.b) == 0 {
		return 0, io.EOF
	}
	time.Sleep(s.pause)
	n := copy(p, s.b[:min(s.piece, len(s.b))])
	s.b = s.b[n:]
	return n, nil
}

// An upload takes as long as it needs, but one that stands still ends.
func TestSlowKnowledgeUpload(t *testing.T) {
	old := uploadIdle
	uploadIdle = 700 * time.Millisecond
	t.Cleanup(func() { uploadIdle = old })
	e := newEnv(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &http.Server{ReadTimeout: 300 * time.Millisecond, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = strings.TrimPrefix(e.url, "http://")
		e.s.Handler().ServeHTTP(w, r)
	})}
	go func() { _ = h.Serve(l) }()
	t.Cleanup(func() { _ = h.Close() })
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	p, _ := w.CreateFormFile("file", "a.md")
	_, _ = io.WriteString(p, strings.Repeat("word ", 4000))
	_ = w.Close()
	send := func(pause time.Duration) (int, string) {
		req, _ := http.NewRequest("POST", "http://"+l.Addr().String()+"/api/v1/knowledge/imports", &slowly{bytes.Clone(b.Bytes()), pause, b.Len()/12 + 1})
		req.Header.Set("Authorization", "Bearer "+e.admin)
		req.Header.Set("Content-Type", w.FormDataContentType())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, s := send(100 * time.Millisecond); code != 201 {
		t.Errorf("slow: %d %s", code, s)
	}
	if code, s := send(1500 * time.Millisecond); code == 201 {
		t.Errorf("it stood still: %d %s", code, s)
	}
	if n := e.sql(`SELECT count(*) FROM knowledge_files`); n != "1" {
		t.Errorf("%s uploads", n)
	}
	e.until("the rest is gone", func() bool { l, _ := os.ReadDir(filepath.Join(e.s.cfg.DataDir, "knowledge")); return len(l) == 1 })
}

func TestKnowledgeWorkOfAStoppedServer(t *testing.T) {
	e, d, _, app := shop(t, map[string]string{}, []any{}, []any{})
	id, left := uuid.New(), uuid.New()
	insert := `INSERT INTO knowledge_files (id, kind, name, size, meta, state, created_at, expires_at) VALUES ($1, 'import', 'x', 1, '{"kind":"files","from":null,"sources":[],"files":[],"excluded":[],"files_total":null}', $2, $3, now() + interval '1 day')`
	if _, err := e.pool.Exec(t.Context(), insert, id, "WORKING", e.s.started.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	now := uuid.New()
	if _, err := e.pool.Exec(t.Context(), insert, now, "WORKING", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.keepKnowledge(left, func(w io.Writer) error { _, err := io.WriteString(w, "half"); return err }); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(e.s.settleKnowledge(t.Context()), e.s.cleanKnowledge(t.Context())); err != nil {
		t.Fatal(err)
	}
	if x := e.get("/knowledge/imports/" + id.String()); x["state"] != "FAILED" || x["error"] != stoppedInWork {
		t.Errorf("it is still under way: %v", x)
	}
	if x := e.get("/knowledge/imports/" + now.String()); x["state"] != "WORKING" {
		t.Errorf("the work of this server: %v", x)
	}
	if _, err := os.Stat(e.s.knowledgePath(left)); err != nil {
		t.Error("a file of this server is gone")
	}
	before := e.s.started.Add(-time.Second)
	if err := errors.Join(os.Chtimes(e.s.knowledgePath(left), before, before), e.s.cleanKnowledge(t.Context())); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.s.knowledgePath(left)); err == nil {
		t.Error("the file of an earlier server is still there")
	}

	// An upload of the version before.
	old := uuid.New()
	if _, err := e.s.keepKnowledge(old, func(w io.Writer) error {
		z := gzip.NewWriter(w)
		g := gob.NewEncoder(z)
		type contents struct{ Data []byte }
		return errors.Join(g.Encode(&kb.Package{Files: []kb.PackedFile{{Path: "o.md", Doc: kb.Doc{Path: "o.md", Bytes: 5, SHA256: kb.Hash([]byte("# Old"))}}}}), g.Encode(contents{[]byte("# Old")}), z.Close())
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO knowledge_files (id, kind, name, size, meta, expires_at) VALUES ($1, 'import', 'x', 1, '{"kind":"files","from":null,"sources":[],"files":[{"path":"o.md","bytes":5,"unscanned":false}],"excluded":[]}', now() + interval '1 day')`, old); err != nil {
		t.Fatal(err)
	}
	at := "/knowledge/imports/" + old.String()
	if x := e.get(at); x["state"] != "READY" || x["files_total"] != 1.0 || x["excluded_total"] != 0.0 || x["unscanned_total"] != 0.0 {
		t.Errorf("an old upload: %v", x)
	}
	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/kb", "on_conflict": "skip"}
	in["digest"] = e.call(e.admin, "POST", at+"/preview", in, 200)["digest"]
	e.call(e.admin, "POST", at+"/apply", in, 200)
	if d.all()["/work/kb/o.md"] != "# Old" {
		t.Errorf("files: %v", d.all())
	}
}

// A machine that says from time to time that it still works gets the time it needs.
func TestKnowledgeProgress(t *testing.T) {
	old := askTime[kb.OpCollect]
	askTime[kb.OpCollect] = 400 * time.Millisecond
	t.Cleanup(func() { askTime[kb.OpCollect] = old })
	e := newEnv(t)
	m, other := e.machine("desk", true), e.machine("other", true)
	ask := func(beats int) (at string, end chan error, told *[]int64) {
		end, told = make(chan error, 1), &[]int64{}
		go func() {
			_, _, err := e.s.askMachineLong(context.WithoutCancel(t.Context()), m.id, kb.Request{Op: kb.OpCollect}, "", func(_ int, b int64) { *told = append(*told, b) })
			end <- err
		}()
		var c []map[string]any
		e.until("the question is there", func() bool { c = e.s.asks.take(m.id); return len(c) == 1 })
		id := c[0]["id"].(uuid.UUID).String()
		at = "/collector/knowledge/" + id + "/progress"
		for i := range beats {
			e.call(m.token, "POST", at, obj{"files": i, "bytes": i * 10}, 204)
			time.Sleep(100 * time.Millisecond)
		}
		return at, end, told
	}
	at, end, told := ask(10)
	e.call(other.token, "POST", at, obj{"files": 1, "bytes": 1}, 410)
	e.call(e.admin, "POST", at, obj{}, 403)
	e.call(m.token, "POST", strings.Replace(strings.Replace(at, "/progress", "/ack", 1), "/collector/knowledge/", "/collector/commands/", 1), obj{"accepted": true, "knowledge": obj{"collect": obj{"files": 1}}}, 204)
	if err := <-end; err != nil || !slices.Contains(*told, 90) {
		t.Errorf("an answer after 1 second: %v %v", err, *told)
	}
	at, end, _ = ask(2)
	if err := <-end; codeOf(err) != codeSilent {
		t.Errorf("a machine that says nothing any more: %v", err)
	}
	e.call(m.token, "POST", at, obj{"files": 1, "bytes": 1}, 410)
}

// A change that takes longer than a request goes on by itself.
func TestLongKnowledgeChange(t *testing.T) {
	old := answerWait
	t.Cleanup(func() { answerWait = old })
	e, d, _, app := shop(t, map[string]string{}, []any{}, []any{})
	up := e.send(e.admin, 201, named{"a.md", "# A"})
	at := "/knowledge/imports/" + up["id"].(string)
	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/kb", "on_conflict": "skip"}
	in["digest"] = e.call(e.admin, "POST", at+"/preview", in, 200)["digest"]
	answerWait = 100 * time.Millisecond
	hold := func() (free func()) {
		c := make(chan struct{})
		d.set(func() { d.holds = c })
		free = sync.OnceFunc(func() { d.set(func() { d.holds = nil }); close(c) })
		t.Cleanup(free) // also when the test ends early
		return free
	}
	free := hold()
	c := e.call(e.admin, "POST", at+"/apply", in, 200)["change"].(obj)
	undo := "/knowledge/changes/" + c["id"].(string) + "/undo"
	e.call(e.admin, "POST", undo, nil, 409)
	if err := e.s.settleKnowledge(t.Context()); err != nil { // it is not asked again meanwhile
		t.Error(err)
	}
	free()
	if c["status"] != "APPLYING" {
		t.Errorf("change: %v", c)
	}
	state := func() obj { return items(e.get("/knowledge/changes"))[0] }
	e.until("the change ends", func() bool {
		_, busy := e.s.changing.Load(uuid.MustParse(c["id"].(string)))
		return state()["status"] == "APPLIED" && !busy
	})
	if d.count(kb.OpApply) != 1 || len(e.sources(app)) != 1 {
		t.Errorf("asked %d times", d.count(kb.OpApply))
	}
	free = hold()
	x := e.call(e.admin, "POST", undo, nil, 202)
	notes := func() string {
		return e.sql(`SELECT count(*) FROM audit_log WHERE action = 'knowledge.undo' AND actor = (SELECT actor FROM audit_log WHERE action = 'knowledge.import' LIMIT 1)`)
	}
	if x["status"] != "APPLIED" || x["undoing"] != true || notes() != "0" {
		t.Errorf("undo: %v", x)
	}
	free()
	e.until("the undo ends", func() bool { return state()["status"] == "UNDONE" })
	e.until("the note who undid it", func() bool { return notes() == "1" })
	if b, _ := json.Marshal(d.all()); string(b) != "{}" {
		t.Errorf("files: %s", b)
	}
}
