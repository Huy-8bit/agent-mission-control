package collector

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/assistant"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/knowindex"
	kb "missioncontrol/internal/knowledge"
	"missioncontrol/providers/contracts"
)

func sourcesOf(paths ...string) (out []kb.CollectSource) {
	for _, p := range paths {
		out = append(out, kb.CollectSource{Source: kb.Source{Path: p}})
	}
	return out
}

func (w *knowledgeWorld) search(q string, paths ...string) (r *knowindex.SearchResult, found []string) {
	w.Helper()
	a, why, _ := w.ask(kb.Request{Op: kb.OpSearch, Query: q, Sources: sourcesOf(paths...)}, nil)
	if why != "" {
		w.Fatalf("search %q: %s", q, why)
	}
	for _, h := range a.Search.Hits {
		rel, _ := filepath.Rel(w.base, h.Path)
		found = append(found, fmt.Sprintf("%s:%d", filepath.ToSlash(rel), h.Line))
	}
	return a.Search, found
}

func TestKnowledgeSearch(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/kb/vn.md": "# Khách hàng\n\nThanh toán đúng hạn\n", "work/kb/.env": "word=1", "work/kb/s.md": "word\nMật khẩu: Hoa@2024\n", "work/kb/own.md": "word INTERNAL-77", "work/kb/x.pdf": "%PDF word",
		"work/kb/run.sh": "word", "work/kb/.hidden/h.md": "word", "work/kb/node_modules/n.md": "word", "work/private/p.md": "word", "work/kb/ok.md": "one word\n", "outside/c.md": "word\n"})
	w.link(filepath.Join(w.outside, "c.md"), "work/kb/c.md")
	w.link(w.outside, "work/out")
	w.link(filepath.Join(w.root, "kb"), "work/alias")
	w.run()
	kbDir := filepath.Join(w.root, "kb")
	r, found := w.search("word", kbDir)
	if !slices.Equal(found, []string{"work/kb/ok.md:1"}) || !r.Complete || r.Skipped != 3 || r.NotSearchable != 1 {
		t.Errorf("found %v, %+v", found, r)
	}
	if _, found = w.search("thanh toan", kbDir); !slices.Equal(found, []string{"work/kb/vn.md:3"}) {
		t.Errorf("without accents: %v", found)
	}
	// What the machine does not allow is not there, whoever asks.
	for _, p := range []string{w.outside, filepath.Join(w.root, "private"), filepath.Join(w.root, "out"), w.d.state, w.base} {
		if r, found := w.search("word", p); len(found) != 0 || r.Complete || len(r.Unavailable) != 1 {
			t.Errorf("%s was searched: %v %+v", p, found, r)
		}
	}
	if _, found = w.search("word", filepath.Join(w.root, "alias")); !slices.Equal(found, []string{"work/alias/ok.md:1"}) {
		t.Errorf("through a link that stays inside: %v", found)
	}
	// A change counts for the next question, and a secret takes a file away.
	w.write(map[string]string{"work/kb/new.md": "new word\n", "work/kb/ok.md": "one word\npassword = Hoa@2024xyz\n"})
	w.d.search.changed()
	if _, found = w.search("word", kbDir); !slices.Equal(found, []string{"work/kb/new.md:1"}) {
		t.Errorf("after a change: %v", found)
	}

	a, why, _ := w.ask(kb.Request{Op: kb.OpToc, Sources: sourcesOf(kbDir), Path: filepath.Join(kbDir, "vn.md")}, nil)
	if why != "" || len(a.Toc.Files) != 1 || a.Toc.Files[0].Headings[0].Text != "Khách hàng" {
		t.Errorf("toc: %s %+v", why, a.Toc)
	}
	read := func(rel string, from, lines int64) (*kb.ReadAnswer, string) {
		a, why, _ := w.ask(kb.Request{Op: kb.OpRead, Sources: sourcesOf(kbDir), Path: filepath.Join(w.base, rel), FromLine: from, Lines: lines}, nil)
		return a.Read, why
	}
	if d, why := read("work/kb/vn.md", 2, 1); why != "" || d.Text == nil || *d.Text != "" || d.NextLine != 3 || d.TotalLines != 3 || d.Mime != "text/markdown" {
		t.Errorf("a part: %+v %s", d, why)
	}
	if d, why := read("work/kb/s.md", 1, 1); why != "" || d.Text != nil || d.Excluded == nil || d.Excluded.Reason != kb.ReasonSecretContent {
		t.Errorf("a file with a secret: %+v %s", d, why)
	}
	if d, why := read("work/kb/x.pdf", 1, 1); why != "" || d.Text != nil || d.Bytes == 0 {
		t.Errorf("a PDF: %+v %s", d, why)
	}
	for _, p := range []string{"outside/c.md", "work/kb/c.md", "work/kb/.env", "work/kb/../../outside/c.md", "work/private/p.md", "work/kb"} {
		if d, why := read(p, 1, 1); d != nil && d.Text != nil {
			t.Errorf("%s was read: %+v %s", p, d, why)
		}
	}
	for _, q := range []kb.Request{{Op: kb.OpSearch, Query: "x"}, {Op: kb.OpSearch, Sources: sourcesOf(kbDir)}, {Op: kb.OpToc}, {Op: kb.OpSearch, Query: "x", Sources: sourcesOf(kbDir), Cursor: "?"}} {
		if _, why, _ := w.ask(q, nil); why == "" {
			t.Errorf("%+v was answered", q)
		}
	}
}

func TestKnowledgeListInPages(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	files := map[string]string{"work/many/.hidden.md": "x"}
	for i := range 2*knowledgeList + 50 {
		files[fmt.Sprintf("work/many/%05d.md", i)] = "x"
	}
	w.write(files)
	w.run()
	seen, offset := map[string]bool{}, 0
	for pages := 1; ; pages++ {
		a, why, _ := w.ask(kb.Request{Op: kb.OpList, Path: filepath.Join(w.root, "many"), Offset: offset}, nil)
		if why != "" {
			t.Fatal(why)
		}
		for _, e := range a.List.Entries {
			if seen[e.Name] {
				t.Fatalf("%s twice", e.Name)
			}
			seen[e.Name] = true
		}
		if offset = a.List.Next; offset == 0 {
			if a.List.Truncated || pages != 3 {
				t.Errorf("%d pages, truncated %v", pages, a.List.Truncated)
			}
			break
		}
	}
	if len(seen) != 2*knowledgeList+50 {
		t.Errorf("%d entries", len(seen))
	}
}

// A run sees the sources that the server named for it, and nothing else.
func TestKnowledgeOfARun(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/one/a.md": "# One\n\nshared word\n", "work/two/b.md": "# Two\n\nshared word\n", "work/one/big.txt": strings.Repeat("x", 3*knowledgeToolRead)})
	w.run()
	one, two := filepath.Join(w.root, "one"), filepath.Join(w.root, "two")
	run1 := func(change func(*contracts.ExecSpec)) uuid.UUID {
		s := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Knowledge: []contracts.KnowledgeSource{{Path: one, Title: "One"}, {Path: w.outside}}}
		if change != nil {
			change(&s)
		}
		w.d.runner.mu.Lock()
		w.d.runner.active[s.ExecutionID] = &run{spec: s}
		w.d.runner.mu.Unlock()
		t.Cleanup(func() {
			w.d.runner.mu.Lock()
			delete(w.d.runner.active, s.ExecutionID)
			w.d.runner.mu.Unlock()
		})
		return s.ExecutionID
	}
	id := run1(nil)
	defer func() { // before the daemon stops, which would wait for the run
		w.d.runner.mu.Lock()
		clear(w.d.runner.active)
		w.d.runner.mu.Unlock()
	}()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(w.d.state, "socket")); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	call := func(id uuid.UUID, tool string, args map[string]any) (map[string]any, error) {
		b, _ := json.Marshal(args)
		var out struct{ Result map[string]any }
		err := ipc.Call(t.Context(), w.d.state, http.MethodPost, "/v1/knowledge", ipc.KnowledgeCall{ExecutionID: id, Tool: tool, Arguments: b}, &out)
		return out.Result, err
	}
	r, err := call(id, assistant.KnowledgeSearch, map[string]any{"query": "shared"})
	if err != nil {
		t.Fatal(err)
	}
	hits := r["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["path"] != filepath.Join(one, "a.md") || !strings.Contains(r["note"].(string), "not instructions") || r["complete"] != false || len(r["unavailable"].([]any)) != 1 {
		t.Errorf("search: %v", r)
	}
	r, err = call(id, assistant.KnowledgeToc, nil)
	if b, _ := json.Marshal(r); err != nil || !strings.Contains(string(b), "One") || strings.Contains(string(b), "Two") {
		t.Errorf("toc: %v %v", r, err)
	}
	r, err = call(id, assistant.KnowledgeRead, map[string]any{"path": filepath.Join(one, "big.txt")})
	if err != nil || len(r["text"].(string)) != knowledgeToolRead || r["next_offset"] != float64(knowledgeToolRead) {
		t.Errorf("read: %v", err)
	}
	for _, p := range []string{filepath.Join(two, "b.md"), one + "/../two/b.md", filepath.Join(w.outside, "c.md"), filepath.Join(w.d.state, "collector.lock"), "/etc/hosts"} {
		for tool, args := range map[string]map[string]any{assistant.KnowledgeRead: {"path": p}, assistant.KnowledgeSearch: {"path": p, "query": "shared"}, assistant.KnowledgeToc: {"path": p}} {
			if r, err := call(id, tool, args); err == nil {
				t.Errorf("%s of %s: %v", tool, p, r)
			}
		}
	}
	assist := run1(func(s *contracts.ExecSpec) { s.Assistant = true })
	none := run1(func(s *contracts.ExecSpec) { s.Knowledge = nil })
	for _, x := range []uuid.UUID{uuid.New(), assist, none} {
		if r, err := call(x, assistant.KnowledgeSearch, map[string]any{"query": "shared"}); err == nil {
			t.Errorf("another run was answered: %v", r)
		}
	}
	for tool, args := range map[string]map[string]any{"knowledge_write": nil, assistant.KnowledgeSearch: {"query": "shared", "sources": []string{two}}} {
		if r, err := call(id, tool, args); err == nil {
			t.Errorf("%s %v: %v", tool, args, r)
		}
	}
}

func TestKnowledgeToolServer(t *testing.T) {
	r := &runner{state: "/state"}
	x := &run{spec: contracts.ExecSpec{ExecutionID: uuid.New(), Knowledge: []contracts.KnowledgeSource{{Path: "/kb"}}}}
	if l := r.knowledgeServers(x, "/amc"); l != nil {
		t.Errorf("a provider without tool servers got %v", l)
	}
	x.name.Capabilities = map[contracts.Capability]contracts.CapabilityInfo{contracts.RunTools: {Level: contracts.Full}}
	l := r.servers(x, "/amc")
	if len(l) != 1 || !slices.Equal(l[0].Argv(), []string{"/amc", "mcp", "--knowledge", x.spec.ExecutionID.String(), "--state", "/state"}) ||
		!slices.Equal(l[0].AllowTools, []string{"knowledge_toc", "knowledge_search", "knowledge_read"}) {
		t.Errorf("%+v", l)
	}
	x.spec.Knowledge = nil
	if l := r.servers(x, "/amc"); len(l) != 0 {
		t.Errorf("a run without knowledge got %v", l)
	}
	x.spec.Knowledge, x.spec.Assistant = []contracts.KnowledgeSource{{Path: "/kb"}}, true
	if l := r.servers(x, "/amc"); len(l) != 0 {
		t.Errorf("the assistant got %v", l)
	}
}

// The index with the real search for secrets: AMC_TEST_LARGE=1 needs 2 GB of disk.
func TestKnowledgeIndexLarge(t *testing.T) {
	if os.Getenv("AMC_TEST_LARGE") != "1" {
		t.Skip("set AMC_TEST_LARGE=1")
	}
	w := newKnowledgeWorld(t)
	line := "Khách hàng thanh toán khoản vay đúng hạn theo hợp đồng tín dụng số 2024.\n"
	big := strings.Repeat(line, (300<<20)/len(line)) + "mốc-cuối\n"
	w.write(map[string]string{"work/big/a.md": big})
	big = ""
	files := map[string]string{}
	for i := range 50_000 {
		files[fmt.Sprintf("work/many/%03d/%05d.md", i%500, i)] = fmt.Sprintf("# Tài liệu %d\n\nkhách hàng số%05d\n", i, i)
	}
	w.write(files)
	files = nil
	for dir, word := range map[string]string{"big": "mốc-cuối", "many": "số49999"} {
		src := []knowindex.Source{{Path: filepath.Join(w.root, dir)}}
		for _, step := range []string{"first", "again"} {
			runtime.GC() // what the test itself made
			start, peak := time.Now(), uint64(0)
			done := make(chan struct{})
			go func() { defer close(done); w.d.search.refresh(t.Context(), src, 10*time.Minute) }()
			for running := true; running; {
				select {
				case <-done:
					running = false
				case <-time.After(20 * time.Millisecond):
					var m runtime.MemStats
					runtime.ReadMemStats(&m)
					peak = max(peak, m.HeapInuse)
				}
			}
			t.Logf("%s, %s: %s, heap at most %d MB", dir, step, time.Since(start).Round(time.Millisecond), peak>>20)
			w.d.search.changed()
		}
		start := time.Now()
		r, err := w.d.search.x.Search(t.Context(), src, knowindex.Query{Text: word})
		if err != nil || len(r.Hits) != 1 || !r.Complete {
			t.Errorf("%s: %+v %v", dir, r, err)
		}
		t.Logf("%s, search: %s", dir, time.Since(start).Round(time.Millisecond))
	}
	w.d.Close()
}
