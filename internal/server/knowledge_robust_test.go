package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	kb "missioncontrol/internal/knowledge"
)

// The day that a file is kept begins when it is finished, however long that took.
func TestKnowledgeIsKeptFromItsEnd(t *testing.T) {
	e := newEnv(t)
	add := func(age string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if _, err := e.pool.Exec(t.Context(), `INSERT INTO knowledge_files (id, kind, name, size, meta, state, created_at, expires_at)
 VALUES ($1, 'export', 'x', 1, '{"files": 0, "sources": [], "excluded": [], "unscanned": [], "excluded_total": 0, "unscanned_total": 0}', 'WORKING', now() - $2::interval, now() - $2::interval + interval '24 hours')`, id, age); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.keepKnowledge(id, func(w io.Writer) error { _, err := io.WriteString(w, "x"); return err }); err != nil {
			t.Fatal(err)
		}
		return id
	}
	clean := func() {
		t.Helper()
		if err := e.s.cleanKnowledge(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	at := func(id uuid.UUID) string { return "/knowledge/exports/" + id.String() }
	hours := func(id uuid.UUID) string {
		return e.sql(`SELECT round(extract(epoch FROM expires_at - now()) / 3600) FROM knowledge_files WHERE id = $1`, id)
	}

	long := add("30 hours")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.s.fileJobs.Store(long, &fileJob{cancel: cancel})
	clean()
	if ctx.Err() != nil || e.get(at(long))["state"] != "WORKING" {
		t.Fatal("work that goes on was thrown away")
	}
	e.call(e.admin, "GET", at(long)+"/content", nil, 409) // not 404
	e.call(e.admin, "GET", at(long)+"/files", nil, 409)
	if err := e.s.fileReady(t.Context(), long, &fileDone{name: "x.zip", size: 1, meta: obj{"files": 0, "sources": []any{}, "excluded": []any{}, "unscanned": []any{}, "excluded_total": 0, "unscanned_total": 0}}); err != nil {
		t.Fatal(err)
	}
	e.s.fileJobs.Delete(long)
	clean()
	if x := e.get(at(long)); x["state"] != "READY" || hours(long) != "24" {
		t.Errorf("ready: %v, for %s hours", x["state"], hours(long))
	}

	// Work that nobody does any more ends as failed, and that too can be read for a day.
	lost := add("30 hours")
	clean()
	if x := e.get(at(lost)); x["state"] != "FAILED" || x["error"] == nil || hours(lost) != "24" {
		t.Errorf("lost: %v", x)
	}
	before := add("30 hours")
	e.s.started = time.Now()
	if err := e.s.settleKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	if x := e.get(at(before)); x["state"] != "FAILED" || hours(before) != "24" {
		t.Errorf("of the server before: %v", x)
	}
	exec(t, e, `UPDATE knowledge_files SET expires_at = now() - interval '1 minute'`)
	clean()
	if n := e.sql(`SELECT count(*) FROM knowledge_files`); n != "0" {
		t.Errorf("%s are left after their day", n)
	}
}

// Between the end of the work and the end of its job a deletion must take the file too.
func TestDeleteOfAFinishedFile(t *testing.T) {
	e, _, _, _ := shop(t, map[string]string{}, []any{}, []any{})
	up := e.send(e.admin, 201, named{"a.md", "# A"})
	id := uuid.MustParse(up["id"].(string))
	stopped := false
	e.s.fileJobs.Store(id, &fileJob{cancel: func() { stopped = true }})
	e.call(e.admin, "DELETE", "/knowledge/imports/"+id.String(), nil, 204)
	if _, err := os.Stat(e.s.knowledgePath(id)); !errors.Is(err, os.ErrNotExist) || !stopped {
		t.Errorf("the file is still there: %v", err)
	}
}

// One document, and far more names that were left out than a manifest once had room for.
func TestExportOfManyLeftOut(t *testing.T) {
	const n = 120_000
	e, d, ws, app := shop(t, map[string]string{"/work/app/docs/a.md": "# A"}, []any{}, []any{obj{"path": "docs", "about": ""}})
	var l []kb.Excluded
	for i := range n {
		l = append(l, kb.Excluded{Path: fmt.Sprintf("docs/%s/%06d.bin", strings.Repeat("folder", 8), i), Reason: kb.ReasonType})
	}
	d.set(func() { d.left = l })
	x := e.call(e.admin, "POST", "/knowledge/exports", obj{"workspace_id": ws, "project_ids": []string{app}}, 201)
	at := "/knowledge/exports/" + x["id"].(string)
	if x["state"] != "READY" || x["files"] != 1.0 || x["excluded_total"] != float64(n) || len(x["excluded"].([]any)) != shownRows {
		t.Fatalf("export: %v %v %v", x["state"], x["files"], x["excluded_total"])
	}
	if p := e.get(at + "/files?part=excluded&limit=500&after=119500"); p["total"] != float64(n) || len(p["items"].([]any)) != 500 || p["next"] != nil || p["items"].([]any)[499].(obj)["path"] != l[n-1].Path {
		t.Errorf("the last page: %v of %v", len(p["items"].([]any)), p["total"])
	}
	_, data, _ := e.fetch(e.admin, at+"/content")
	pkg, err := kb.ReadZip([]byte(data))
	if err != nil || len(pkg.Manifest.Excluded)+pkg.Manifest.ExcludedMore != n {
		t.Fatalf("the package cannot be read again: %v", err)
	}
	if up := e.send(e.admin, 201, named{"again.zip", data}); up["files_total"] != 1.0 {
		t.Errorf("import: %v", up["files_total"])
	}
}

// A person sees how much of a source nobody has searched, and it is looked at again soon.
func TestUnsearchedIsShown(t *testing.T) {
	e, d, ws, _ := shop(t, map[string]string{"/work/app/docs/a.md": "# A"}, []any{}, []any{obj{"path": "docs", "about": "x"}})
	d.set(func() {
		d.checks = func(c *kb.Check) { c.Unsearched, c.Searching = 3, true }
		d.entry = func(x *kb.Entry) { x.Unsearched, x.Searching = true, true }
	})
	check := func(o obj) obj {
		for _, x := range o["scopes"].([]any) {
			for _, k := range x.(obj)["entries"].([]any) {
				return k.(obj)["check"].(obj)
			}
		}
		return nil
	}
	if c := check(e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)); c["unsearched"] != 3.0 || c["searching"] != true {
		t.Errorf("check: %v", c)
	}
	l := e.get("/knowledge/folder?machine_id=" + d.id.String() + "&path=/work/app/docs")
	if x := l["entries"].([]any)[0].(obj); x["unsearched"] != true || x["searching"] != true {
		t.Errorf("list: %v", x)
	}
	d.mu.Lock()
	if r := d.asked[len(d.asked)-1]; r.Op != kb.OpList || len(r.Sources) != 1 || r.Sources[0].Path != "/work/app/docs" {
		t.Errorf("the machine cannot know what was searched: %+v", r)
	}
	d.mu.Unlock()
	d.set(func() { d.checks = nil })
	exec(t, e, `UPDATE knowledge_checks SET checked_at = now() - interval '5 minutes'`)
	if err := e.s.refreshKnowledge(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.until("the second look", func() bool { return check(e.get("/knowledge?workspace_id=" + ws))["searching"] == false })
}

// A bad name in a chosen folder costs only that file. A path that leads out costs all.
func TestUploadWithBadNames(t *testing.T) {
	e, _, _, _ := shop(t, map[string]string{}, []any{}, []any{})
	bad := []string{"kb/a:b.md", "kb/aux.md", "kb/draft~1.md"}
	up := e.send(e.admin, 201, named{bad[0], "# X"}, named{"kb/ok.md", "# OK"}, named{bad[1], "The key is " + awsKey}, named{bad[2], "# Y"})
	if up["files_total"] != 1.0 || up["excluded_total"] != 3.0 || up["name"] != "4 files" {
		t.Fatalf("upload: %v", up)
	}
	left, _ := e.rows("/knowledge/imports/"+up["id"].(string), "part=excluded", 100)
	for i, x := range left {
		if x["path"] != bad[i] || x["reason"] != kb.ReasonUnsafePath || x["detail"] == nil {
			t.Errorf("left out: %v", x)
		}
	}
	for _, p := range []string{"../a.md", "/etc/a.md", "kb/../../a.md", `..\a.md`, `C:\a.md`} {
		e.send(e.admin, 400, named{"kb/ok.md", "# OK"}, named{p, "# A"})
	}
	x := e.send(e.admin, 400, named{bad[0], "# X"}, named{bad[1], "# Y"})
	if m := fmt.Sprint(x["error"]); !strings.Contains(m, "a:b.md") {
		t.Errorf("it does not say why: %s", m)
	}
	// In a zip nobody chose the names one by one, so it is refused as before.
	e.send(e.admin, 400, named{"kb.zip", zipOf(named{"ok.md", "# OK"}, named{"a:b.md", "# X"})})
	if n := e.sql(`SELECT count(*) FROM knowledge_files`); n != "1" {
		t.Errorf("%s uploads are kept", n)
	}
	if l, _ := os.ReadDir(e.s.cfg.DataDir + "/knowledge"); len(l) != 1 {
		t.Errorf("%d files are kept", len(l))
	}
}

// A long change says how many files it has and how far the machine is.
func TestKnowledgeChangeSaysHowFar(t *testing.T) {
	old := answerWait
	t.Cleanup(func() { answerWait = old })
	e, d, _, app := shop(t, map[string]string{}, []any{}, []any{})
	hold := make(chan struct{})
	free := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(free)
	d.set(func() { d.holds = hold })
	up := e.send(e.admin, 201, named{"a.md", "# A"}, named{"b.md", "# B"})
	in := obj{"target": obj{"kind": "project", "id": app}, "machine_id": d.id, "folder": "/work/kb", "on_conflict": "skip"}
	at := "/knowledge/imports/" + up["id"].(string)
	in["digest"] = e.call(e.admin, "POST", at+"/preview", in, 200)["digest"]
	answerWait = 50 * time.Millisecond
	c := e.call(e.admin, "POST", at+"/apply", in, 200)["change"].(obj)
	if c["status"] != "APPLYING" || c["files"] != 2.0 || c["done_files"] != 0.0 {
		t.Errorf("change: %v", c)
	}
	var ask string
	e.s.asks.mu.Lock()
	for id, x := range e.s.asks.m {
		if x.req.Op == kb.OpApply {
			ask = id.String()
		}
	}
	e.s.asks.mu.Unlock()
	d.http("POST", "/knowledge/"+ask+"/progress", "application/json", []byte(`{"files": 1, "bytes": 3}`))
	now := func() obj { return items(e.get("/knowledge/changes"))[0] }
	e.until("the count", func() bool { return now()["done_files"] == 1.0 })
	free()
	d.set(func() { d.holds = nil })
	e.until("the end", func() bool { return now()["status"] == "APPLIED" })
}
