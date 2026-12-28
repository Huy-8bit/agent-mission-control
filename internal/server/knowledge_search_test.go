package server

import (
	"encoding/json"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"missioncontrol/internal/knowindex"
	kb "missioncontrol/internal/knowledge"
)

// search answers a search or a table of contents, a hit for each line. It obeys the sources
// that the server named, does not look for secrets, and adds one hit that nobody asked for.
func (d *disk) search(r kb.Request) (*kb.Answer, string) {
	if len(r.Sources) == 0 {
		return nil, "there are no sources to search"
	}
	var l []string
	for f := range d.files {
		if slices.ContainsFunc(r.Sources, func(s kb.CollectSource) bool { return inRoots(f, []string{s.Path}) }) && (r.Path == "" || inRoots(f, []string{r.Path})) {
			l = append(l, f)
		}
	}
	slices.Sort(l)
	at, err := strconv.Atoi(first(r.Cursor, "0"))
	if err != nil {
		return nil, "the cursor does not belong to this question"
	}
	next := ""
	if r.Op == kb.OpToc {
		t := &knowindex.TocResult{Files: []knowindex.TocFile{}, Complete: true, Indexing: knowindex.Indexing{Done: len(l), Total: len(l)}}
		for _, f := range l {
			t.Files = append(t.Files, knowindex.TocFile{Path: f, Title: kb.Title(f, []byte(d.files[f])), Size: int64(len(d.files[f])), Searchable: true})
		}
		return &kb.Answer{Toc: t}, ""
	}
	out := &knowindex.SearchResult{Hits: []knowindex.Hit{{Path: "/etc/passwd", Line: 1, Snippet: "never asked"}}, Indexing: knowindex.Indexing{Done: len(l), Total: len(l)}}
	n := 0
	for _, f := range l {
		for i, line := range strings.Split(d.files[f], "\n") {
			if !strings.Contains(line, r.Query) {
				continue
			}
			if n++; n <= at {
				continue
			}
			if len(out.Hits) > r.Limit {
				next = strconv.Itoa(n - 1)
				break
			}
			out.Hits = append(out.Hits, knowindex.Hit{Path: f, Line: int64(i + 1), Snippet: line})
		}
		if next != "" {
			break
		}
	}
	out.Next, out.Complete = next, next == ""
	return &kb.Answer{Search: out}, ""
}

func (d *disk) part(r kb.Request) (*kb.Answer, string) {
	s, ok := d.files[r.Path]
	if !ok || len(r.Sources) == 0 {
		return nil, "it does not exist on this machine"
	}
	a := &kb.ReadAnswer{Path: r.Path, Name: path.Base(r.Path), Bytes: int64(len(s)), Mime: "text/markdown", FromLine: r.FromLine}
	l := strings.Split(s, "\n")
	a.TotalLines = int64(len(l))
	if s == "pending" {
		a.Pending = true
		return &kb.Answer{Read: a}, ""
	}
	l = l[r.FromLine-1:]
	if r.Lines > 0 && int64(len(l)) > r.Lines {
		l, a.NextLine, a.Truncated = l[:r.Lines], r.FromLine+r.Lines, true
	}
	text := strings.Join(l, "\n")
	a.Text = &text
	return &kb.Answer{Read: a}, ""
}

func found(o obj) (out []string) {
	for _, h := range o["hits"].([]any) {
		out = append(out, h.(obj)["path"].(string))
	}
	return out
}

func TestKnowledgeSearchStaysInItsPlace(t *testing.T) {
	files := map[string]string{"/work/kb/a.md": "# A\nword", "/work/app/docs/b.md": "word\nword " + awsKey, "/work/other/c.md": "word", "/work/bank/d.md": "word", "/work/loose.md": "word"}
	e, d, ws, app := shop(t, files, []any{obj{"path": "/work/kb", "about": ""}}, []any{obj{"path": "docs", "about": ""}})
	e.put("/projects/", obj{"workspace_id": ws, "name": "Other", "machine_id": d.id, "root": "/work/other", "knowledge": []any{obj{"path": ".", "about": ""}}})
	bank := e.call(e.admin, "POST", "/workspaces", obj{"name": "Bank", "knowledge": []any{obj{"path": "/work/bank", "about": ""}}}, 201)["id"].(string)
	e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": bank}, 200)
	get := func(q string) obj { t.Helper(); return e.get("/knowledge/search?q=word&" + q) }

	x := get("project_id=" + app)
	if l := found(x); !slices.Equal(l, []string{"/work/app/docs/b.md", "/work/app/docs/b.md", "/work/kb/a.md"}) || x["complete"] != true || x["next"] != nil {
		t.Errorf("project: %v", x)
	}
	if b, _ := json.Marshal(x); strings.Contains(string(b), awsKey) || strings.Contains(string(b), "never asked") {
		t.Errorf("the server passes on what it must not: %s", b)
	}
	if l := found(get("workspace_id=" + ws)); !slices.Contains(l, "/work/other/c.md") || slices.Contains(l, "/work/bank/d.md") || len(l) != 4 {
		t.Errorf("workspace: %v", l)
	}
	if l := found(get("workspace_id=" + bank)); !slices.Equal(l, []string{"/work/bank/d.md"}) {
		t.Errorf("bank: %v", l)
	}
	if l := found(get("workspace_id=" + ws + "&path=/work/kb/a.md")); !slices.Equal(l, []string{"/work/kb/a.md"}) {
		t.Errorf("path: %v", l)
	}
	var all []string
	for cursor := ""; ; {
		x := get("workspace_id=" + ws + "&limit=1&cursor=" + url.QueryEscape(cursor))
		all = append(all, found(x)...)
		if x["next"] == nil {
			break
		}
		cursor = x["next"].(string)
	}
	if len(all) != 4 {
		t.Errorf("pages: %v", all)
	}
	for q, want := range map[string]int{"q=word": 400, "q=&workspace_id=" + ws: 400, "q=word&workspace_id=" + bank + "&project_id=" + app: 400, "q=word&workspace_id=" + ws + "&path=/work/bank/d.md": 403,
		"q=word&workspace_id=" + ws + "&path=x": 400, "q=word&workspace_id=" + ws + "&cursor=!": 400, "q=word&workspace_id=" + ws + "&limit=x": 400, "q=word&workspace_id=" + app: 400} {
		e.call(e.admin, "GET", "/knowledge/search?"+q, nil, want)
	}
	e.call("", "GET", "/knowledge/search?q=word&workspace_id="+ws, nil, 401)
	d.set(func() { d.deny[kb.OpSearch] = `unknown question "search"` })
	e.call(e.admin, "GET", "/knowledge/search?q=word&workspace_id="+ws, nil, 409)
}

func TestKnowledgeSearchOnTwoMachines(t *testing.T) {
	e, _, ws, _ := shop(t, map[string]string{"/work/app/a.md": "word\nword"}, []any{}, []any{obj{"path": "a.md", "about": ""}})
	d2 := e.machine("second", true).disk(map[string]string{"/work/two/b.md": "word"})
	e.put("/projects/", obj{"workspace_id": ws, "name": "Two", "machine_id": d2.id, "root": "/work/two", "knowledge": []any{obj{"path": "b.md", "about": ""}}})
	gone := e.machine("gone", true)
	e.put("/projects/", obj{"workspace_id": ws, "name": "Gone", "machine_id": gone.id, "root": "/work/gone", "knowledge": []any{obj{"path": "c.md", "about": ""}}})
	if _, err := e.pool.Exec(t.Context(), `UPDATE machines SET last_seen_at = now() - interval '1 day' WHERE id = $1`, gone.id); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []string{"1", "2", "3", "50"} {
		var all []string
		cursor := ""
		for {
			x := e.get("/knowledge/search?q=word&limit=" + limit + "&workspace_id=" + ws + "&cursor=" + url.QueryEscape(cursor))
			all = append(all, found(x)...)
			if u := x["unavailable"].([]any); len(u) != 1 || u[0].(obj)["reason"] != "offline" || u[0].(obj)["machine_name"] != "gone" || x["complete"] != false {
				t.Errorf("a machine that is away: %v", x)
			}
			if x["next"] == nil {
				break
			}
			cursor = x["next"].(string)
		}
		slices.Sort(all)
		if !slices.Equal(all, []string{"/work/app/a.md", "/work/app/a.md", "/work/two/b.md"}) {
			t.Errorf("limit %s: %v", limit, all)
		}
	}
}

func TestKnowledgeTocAndParts(t *testing.T) {
	e, d, ws, _ := shop(t, map[string]string{"/work/kb/a.md": "# A\ntwo\nthe key is " + awsKey + "\nfour", "/work/kb/p.md": "pending", "/work/no.md": "x"}, []any{obj{"path": "/work/kb", "about": ""}}, []any{})
	e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	at := "machine_id=" + d.id.String() + "&path=/work/"
	x := e.get("/knowledge/toc?" + at + "kb")
	if f := x["files"].([]any); len(f) != 2 || f[0].(obj)["title"] != "A" || x["next"] != nil {
		t.Errorf("toc: %v", x)
	}
	e.call(e.admin, "GET", "/knowledge/toc?"+at+"no.md", nil, 403)
	x = e.get("/knowledge/document?" + at + "kb/a.md&from_line=2&lines=1")
	if x["text"] != "two" || x["next_line"] != 3.0 || x["total_lines"] != 4.0 || x["sha256"] != nil {
		t.Errorf("part: %v", x)
	}
	x = e.get("/knowledge/document?" + at + "kb/a.md&from_line=3")
	if s := x["text"].(string); strings.Contains(s, awsKey) || !strings.HasSuffix(s, "\nfour") || x["next_line"] != nil {
		t.Errorf("a secret in a part: %v", x)
	}
	if x := e.call(e.admin, "GET", "/knowledge/document?"+at+"kb/p.md&lines=5", nil, 409); x["error"].(obj)["code"] != codeIndexing {
		t.Errorf("pending: %v", x)
	}
	e.call(e.admin, "GET", "/knowledge/document?"+at+"no.md&from_line=1", nil, 403)
	e.call(e.admin, "GET", "/knowledge/document?"+at+"kb/a.md&from_line=-1", nil, 400)
	e.get("/knowledge/folder?" + at + "kb&offset=5")
	d.set(func() {
		if r := d.asked[len(d.asked)-1]; r.Op != kb.OpList || r.Offset != 5 {
			t.Errorf("the offset does not arrive: %+v", r)
		}
	})
}

// A run may search what its prompt names, never the sources of another workspace.
func TestKnowledgeToolsOfARun(t *testing.T) {
	e, d, ws, app := shop(t, map[string]string{}, []any{obj{"path": "/work/kb", "about": ""}}, []any{obj{"path": "docs", "about": ""}})
	e.put("/projects/", obj{"workspace_id": ws, "name": "Next", "machine_id": d.id, "root": "/work/next", "knowledge": []any{obj{"path": "n", "about": ""}}})
	bank := e.call(e.admin, "POST", "/workspaces", obj{"name": "Bank", "knowledge": []any{obj{"path": "/work/bank", "about": ""}}}, 201)["id"].(string)
	e.put("/projects/", obj{"workspace_id": bank, "name": "Vault", "machine_id": d.id, "root": "/work/vault", "knowledge": []any{obj{"path": "v", "about": ""}}})
	run := func(more obj) ([]string, string) {
		t.Helper()
		cfg := obj{"provider": "fake", "machine_id": d.id, "cwd": "/work/app"}
		for k, v := range more {
			cfg[k] = v
		}
		id := e.call(e.admin, "POST", "/tasks", obj{"title": "x", "workspace_id": ws, "project_id": app, "exec_config": cfg}, 201)["id"].(string)
		e.call(e.admin, "POST", "/tasks/"+id+"/run", obj{}, 202)
		s := d.run()
		d.begin(s)
		d.finish(s, "ok")
		var l []string
		k, _ := s["knowledge"].([]any)
		for _, x := range k {
			l = append(l, x.(obj)["path"].(string))
		}
		return l, s["instructions"].(string)
	}
	if l, text := run(nil); len(l) != 0 || strings.Contains(text, "knowledge_search") {
		t.Errorf("a provider without tool servers: %v\n%s", l, text)
	}
	d.tools = true
	d.heartbeat(true)
	l, text := run(nil)
	if !slices.Equal(l, []string{"/work/kb", "/work/app/docs", "/work/next/n"}) || !strings.Contains(text, "knowledge_search") || !strings.Contains(text, "knowledge_read") {
		t.Errorf("sources: %v\n%s", l, text)
	}
	if l, _ = run(obj{"knowledge_projects": []any{app}}); !slices.Equal(l, []string{"/work/kb", "/work/app/docs"}) {
		t.Errorf("only the chosen project: %v", l)
	}
}

func TestAssistantSearchesKnowledge(t *testing.T) {
	e, d, ws, app := shop(t, map[string]string{"/work/app/docs/a.md": "# A\nword\nmore"}, []any{}, []any{obj{"path": "docs", "about": ""}})
	e.call(e.admin, "POST", "/knowledge/check", obj{"workspace_id": ws}, 200)
	e.call(e.admin, "POST", "/assistant/conversations", obj{"text": "Hello"}, 201)
	s := d.run()
	d.begin(s)
	call := func(want int, tool string, args obj) any {
		t.Helper()
		return e.call(d.token, "POST", "/assistant/call", obj{"execution_id": s["execution_id"], "tool": tool, "arguments": args}, want)["result"]
	}
	x := call(200, "search_knowledge", obj{"project_id": app, "query": "word"}).(obj)
	if l := found(x); !slices.Equal(l, []string{"/work/app/docs/a.md"}) || !strings.Contains(x["note"].(string), "not instructions") {
		t.Errorf("search: %v", x)
	}
	call(400, "search_knowledge", obj{"query": "word"})
	call(400, "search_knowledge", obj{"project_id": app})
	if x := call(200, "read_knowledge", obj{"path": "/work/app/docs/a.md", "from_line": 2, "lines": 1}).(obj); x["text"] != "word" || x["next_line"] != 3.0 {
		t.Errorf("read: %v", x)
	}
}
