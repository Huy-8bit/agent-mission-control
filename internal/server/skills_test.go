package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"missioncontrol/internal/plugin"
)

func TestSkillPlaces(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://github.com/some/skills":                             "https://github.com/some/skills",
		" github.com/some/skills.git ":                               "https://github.com/some/skills",
		"https://github.com/some/skills/tree/main/a b/c":             "https://github.com/some/skills/tree/main/a%20b/c",
		"https://github.com/some/skills/blob/v1.2/skills/x/SKILL.md": "https://github.com/some/skills/tree/v1.2/skills/x",
		"https://github.com/some/skills/blob/v1.2/SKILL.md":          "https://github.com/some/skills/tree/v1.2",
		"http://github.com/some/skills":                              "",
		"https://github.com.evil.example/some/skills":                "",
		"https://user:pw@github.com/some/skills":                     "",
		"https://github.com/some":                                    "",
		"https://github.com/some/skills/tree/main/../../x":           "",
		"https://github.com/some/skills/tree/..":                     "",
		"https://github.com/some/../tree/main":                       "",
		"https://github.com/some/skills/issues/1":                    "",
		"https://github.com/some/skills/blob/main/README.md":         "",
		"file:///etc/passwd":                                         "",
		"https://skills.sh/some/skills":                              "https://github.com/some/skills",
		"https://www.skills.sh/some/skills/one":                      "https://github.com/some/skills one",
		"https://skills.sh/site/some.example/one":                    "",
		"https://127.0.0.1/some/skills":                              "",
	} {
		p, err := parsePlace(in)
		got := ""
		if err == nil {
			if got = p.String(); p.skill != "" {
				got += " " + p.skill
			}
		}
		if got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// fakeHub is GitHub and the two directories in one.
type fakeHub struct {
	files map[string]string // of every repository
	links map[string]bool
	asked atomic.Int32 // questions to the API
	t     testing.TB
}

const fakeCommit = "0123456789012345678901234567890123456789"

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if n := r.Header.Get("Authorization") + r.Header.Get("Cookie"); n != "" {
		h.t.Error("a login was sent")
	}
	path := r.URL.Path
	if strings.HasPrefix(path, "/repos/") {
		h.asked.Add(1)
	}
	switch rest, tree := strings.CutPrefix(path, "/repos/some/skills/git/trees/"+fakeCommit); {
	case path == "/repos/some/old/commits/HEAD":
		http.Redirect(w, r, "/repos/some/skills/commits/HEAD", http.StatusMovedPermanently)
	case path == "/repos/some/away/commits/HEAD":
		http.Redirect(w, r, strings.Replace("http://"+r.Host, "127.0.0.1", "localhost", 1)+"/repos/some/skills/commits/HEAD", http.StatusFound)
	case path == "/repos/some/junk/commits/HEAD":
		_, _ = w.Write([]byte("junk"))
	case path == "/repos/some/busy/commits/HEAD":
		w.WriteHeader(http.StatusForbidden)
	case path == "/repos/some/skills/commits/HEAD":
		_, _ = w.Write([]byte(fakeCommit))
	case tree:
		l := []map[string]any{}
		dir := strings.TrimPrefix(rest, ":")
		for name, text := range h.files {
			if !inDir(name, dir) {
				continue
			}
			mode := "100644"
			if h.links[name] {
				mode = "120000"
			}
			l = append(l, map[string]any{"path": strings.TrimPrefix(strings.TrimPrefix(name, dir), "/"), "mode": mode, "type": "blob", "size": len(text)})
		}
		if len(l) == 0 {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, 200, map[string]any{"tree": l, "truncated": false})
	case strings.HasPrefix(path, "/some/skills/"+fakeCommit+"/"):
		_, _ = w.Write([]byte(h.files[strings.TrimPrefix(path, "/some/skills/"+fakeCommit+"/")]))
	case path == "/api/search" && r.URL.Query().Get("q") == "sql & co":
		_, _ = w.Write([]byte(`{"skills":[{"id":"some/skills/one","source":"some/skills","skillId":"one","name":"one","installs":7},{"source":"some.example","skillId":"x","name":"x","installs":1}]}`))
	case path == "/api/v1/skills/search" && r.URL.Query().Get("q") == "sql & co":
		_, _ = w.Write([]byte(`{"success":true,"data":{"skills":[{"name":"two","description":"d","githubUrl":"https://github.com/some/skills/tree/main/skills/two","skillUrl":"javascript:x","stars":3},{"name":"evil","githubUrl":"https://evil.example/a/b"}]}}`))
	case path == "/api/search":
		_, _ = w.Write([]byte(`{"error":"no"}`))
	case path == "/api/v1/skills/search":
		w.WriteHeader(http.StatusTooManyRequests)
	default:
		http.NotFound(w, r)
	}
}

func (e *env) hub(files map[string]string) *fakeHub {
	h := &fakeHub{files: files, links: map[string]bool{}, t: e.t}
	srv := httptest.NewServer(h)
	e.t.Cleanup(srv.Close)
	e.s.repo.sites = &skillSites{api: srv.URL, raw: srv.URL, skillsSh: srv.URL, skillsMP: srv.URL}
	return h
}

func skillHead(name string) string {
	return "---\nname: " + name + "\ndescription: Use it for " + name + "\n---\n# Text\n"
}

func TestSkillDirectories(t *testing.T) {
	e := newEnv(t)
	d := e.shelf()
	h := e.hub(map[string]string{".agents/skills/one/SKILL.md": skillHead("one") + "copy", "skills/one/SKILL.md": skillHead("one"), "skills/one/b c.md": "x", "skills/two/SKILL.md": skillHead("other"), "skills/linked/SKILL.md": skillHead("linked"), "skills/linked/x": "../../secret"})
	h.links["skills/linked/x"] = true
	search := func(dir, q string, want int) map[string]any {
		t.Helper()
		return e.call(e.admin, "POST", "/skills/search", map[string]any{"directory": dir, "query": q}, want)
	}
	l := items(search("skills.sh", " sql & co ", 200))
	if len(l) != 1 || l[0]["url"] != "https://skills.sh/some/skills/one" || l[0]["repository"] != "some/skills" || l[0]["installs"] != 7.0 || l[0]["description"] != nil || l[0]["stars"] != nil {
		t.Errorf("skills.sh: %v", l)
	}
	m := items(search("skillsmp", "sql & co", 200))
	if len(m) != 1 || m[0]["url"] != "https://github.com/some/skills/tree/main/skills/two" || m[0]["page"] != nil || m[0]["description"] != "d" || m[0]["stars"] != 3.0 {
		t.Errorf("SkillsMP: %v", m)
	}
	for _, x := range []string{"skills.sh", "skillsmp"} {
		if c := codeIn(search(x, "other", 502)); c != "source" {
			t.Errorf("%s: %v", x, c)
		}
	}
	search("skills.sh", "x", 400)
	search("https://evil.example", "sql", 400)

	// The folder that is not hidden goes before its copy, and the address on GitHub is kept.
	r := e.call(e.admin, "POST", "/skills/install", map[string]any{"machine_id": d.id, "url": l[0]["url"]}, 200)
	b := plugin.ReadZip(d.zips[0])
	if !b.OK() || len(b.Files) != 2 || r["plugin"].(map[string]any)["source"] != "https://github.com/some/skills/tree/HEAD/skills/one" {
		t.Errorf("installed: %v %v %v", b.Issues, len(b.Files), r)
	}
	// By the name in the head, when the folder has another one.
	f := items(e.call(e.admin, "POST", "/skills/find", map[string]any{"url": "https://skills.sh/some/skills/other"}, 200))
	if len(f) != 1 || f[0]["path"] != "skills/two" {
		t.Errorf("by name: %v", f)
	}
	e.call(e.admin, "POST", "/skills/find", map[string]any{"url": "https://skills.sh/some/skills/none"}, 400)
	if h.asked.Load() != 2 {
		t.Errorf("GitHub was asked %d times", h.asked.Load())
	}
	r = e.call(e.admin, "POST", "/skills/install", map[string]any{"machine_id": d.id, "url": "https://github.com/some/skills/tree/HEAD/skills/linked"}, 200)
	if r["plugin"] != nil || len(r["issues"].([]any)) == 0 {
		t.Errorf("a link was taken: %v", r)
	}
	// Only the folder is listed when the address names one, and an old name still leads there.
	e.s.repo.last = nil
	if f = items(e.call(e.admin, "POST", "/skills/find", map[string]any{"url": "https://github.com/some/skills/tree/HEAD/skills/one"}, 200)); len(f) != 1 || f[0]["path"] != "skills/one" || f[0]["name"] != "one" {
		t.Errorf("one folder: %v", f)
	}
}

func TestSkillInstall(t *testing.T) {
	e := newEnv(t)
	d := e.shelf()
	h := e.hub(map[string]string{"README.md": "x", "skills/one/SKILL.md": skillHead("one"), "skills/one/scripts/a.py": "print(1)\n", "skills/two/SKILL.md": skillHead("two"), "skills/bad/SKILL.md": "no head",
		"tool/SKILL.md": skillHead("tool"), "tool/.mcp.json": "{}"})

	r := e.call(e.admin, "POST", "/skills/find", map[string]any{"url": "https://github.com/some/skills"}, 200)
	l := items(r)
	if len(l) != 4 || l[0]["path"] != "skills/bad" || l[0]["problem"] == nil || l[1]["name"] != "one" || l[1]["description"] != "Use it for one" || l[1]["problem"] != nil || l[1]["url"] != "https://github.com/some/skills/tree/HEAD/skills/one" {
		t.Fatalf("found: %v", l)
	}
	r = e.call(e.admin, "POST", "/skills/install", map[string]any{"machine_id": d.id, "url": l[1]["url"]}, 200)
	p := r["plugin"].(map[string]any)
	if p["source"] != l[1]["url"] || h.asked.Load() != 2 { // the commit and its files
		t.Errorf("installed: %v after %d questions", p["source"], h.asked.Load())
	}
	b := plugin.ReadZip(d.zips[0])
	if !b.OK() || b.Manifest.Name != "one" || len(b.Files) != 2 || !b.Manifest.IsSkill() {
		t.Fatalf("the machine got %+v %v", b.Manifest, b.Issues)
	}
	id := p["id"].(string)

	// The fake machine reports a plugin with a tool server. Make it what was sent.
	d.mu.Lock()
	d.l[0].Manifest, d.l[0].Name, d.l[0].Key, d.l[0].Digest, d.l[0].Status = b.Manifest, "one", "one", b.Digest, plugin.Approved
	d.mu.Unlock()
	d.check()
	n := d.count()
	r = e.call(e.admin, "POST", "/skills/install", map[string]any{"machine_id": d.id, "url": l[1]["url"], "replace": id}, 200)
	if r["same"] != true || d.count() != n || r["plugin"].(map[string]any)["status"] != "APPROVED" {
		t.Errorf("the same files took the approval away: %v", r)
	}
	r = e.call(e.admin, "POST", "/skills/install", map[string]any{"machine_id": d.id, "replace": id, "name": "one", "description": "Dùng khi: cần \"thử\"", "text": "# Mới\n"}, 200)
	if b = plugin.ReadZip(d.zips[1]); !b.OK() || b.Manifest.Description != "Dùng khi: cần \"thử\"" || !d.last().Replace || r["plugin"].(map[string]any)["source"] != "page" {
		t.Errorf("written: %+v %v", b.Manifest, r)
	}
	// Any other import forgets the source.
	e.importZip(e.admin, "machine_id="+d.id.String()+"&replace="+id, []byte("z"), 200)
	if x := items(e.get("/plugins"))[0]; x["source"] != "" {
		t.Errorf("source after a zip: %v", x["source"])
	}

	n = d.count()
	install := func(body map[string]any, want int) map[string]any {
		t.Helper()
		body["machine_id"] = d.id
		return e.call(e.admin, "POST", "/skills/install", body, want)
	}
	for _, x := range []map[string]any{{"text": "# x"}, {"text": "---\nname: x\n---\n"}, {"url": "https://github.com/some/skills/tree/HEAD/skills/bad"}, {"url": "https://github.com/some/skills/tree/HEAD/tool"}} {
		if r := install(x, 200); r["plugin"] != nil || len(r["issues"].([]any)) == 0 {
			t.Errorf("%v was taken: %v", x, r)
		}
	}
	for _, x := range []map[string]any{{}, {"url": "x", "text": "y"}, {"url": "https://github.com/some/skills"}, {"url": "https://github.com/some/none"}, {"url": "https://example.com/a/b"}, {"name": "x", "description": "x", "text": strings.Repeat("x", plugin.MaxDocBytes)}} {
		install(x, 400)
	}
	for _, u := range []string{"https://github.com/some/away", "https://github.com/some/junk", "https://github.com/some/busy"} {
		if c := codeIn(install(map[string]any{"url": u}, 502)); c != "source" {
			t.Errorf("%s: %v", u, c)
		}
	}
	if d.count() != n {
		t.Error("a refused skill reached the machine")
	}
}
