package collector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/disk"
	kb "missioncontrol/internal/knowledge"
)

// bigText writes a text of about n bytes and returns its hash.
func bigText(t *testing.T, at, word string, n int64) string {
	t.Helper()
	f, err := os.Create(at)
	if err != nil {
		t.Fatal(err)
	}
	h, line := sha256.New(), bytes.Repeat([]byte(word+" is a common word here\n"), 20_000)
	w := io.MultiWriter(f, h)
	for n > 0 && err == nil {
		b := line[:min(n, int64(len(line)))]
		_, err = w.Write(b)
		n -= int64(len(b))
	}
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hashFile(t *testing.T, at string) string {
	t.Helper()
	f, err := os.Open(at)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// fileServer keeps the bundles of a daemon on the disk, as the real server does. The one for
// tests keeps them in memory.
type fileServer struct {
	bundle string // what the daemon gets
	got    string // where to put what it sends
	beats  atomic.Int64
	gone   atomic.Bool
}

func (s *fileServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/progress"):
		s.beats.Add(1)
		if s.gone.Load() {
			http.Error(w, "gone", 410)
		} else {
			w.WriteHeader(204)
		}
	case r.Method == http.MethodPost:
		f, err := os.Create(s.got)
		if err == nil {
			_, err = io.Copy(f, r.Body)
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
		}
	default:
		http.ServeFile(w, r, s.bundle)
	}
}

// most returns the largest amount of memory in use while f runs.
func most(f func()) uint64 {
	var high uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			high = max(high, m.HeapInuse+m.StackInuse)
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	f()
	close(stop)
	<-done
	return high
}

// replaceLarge collects a large file, replaces it, crashes on the way back and undoes it.
func replaceLarge(t *testing.T, size int64, files int) {
	w := newKnowledgeWorld(t)
	defer w.d.Close()
	srv := &fileServer{bundle: filepath.Join(w.base, "bundle"), got: filepath.Join(w.base, "got")}
	h := httptest.NewServer(srv)
	defer h.Close()
	w.d.api = newAPI(h.URL, "x")
	folder := filepath.Join(w.root, "kb")
	at, fresh := filepath.Join(folder, "large.txt"), filepath.Join(w.base, "fresh")
	old, next := bigText(t, at, "old", size), bigText(t, fresh, "new", size)
	many := map[string]string{}
	for i := range files {
		many[fmt.Sprintf("work/kb/many/%d/%d.md", i/1000, i)] = fmt.Sprintf("# %d", i)
	}
	w.write(many)
	step := func(what string, begin time.Time) {
		t.Logf("%s: %v", what, time.Since(begin).Round(10*time.Millisecond))
	}

	begin := time.Now()
	a, err := w.d.collectKnowledge(t.Context(), uuid.New(), []kb.CollectSource{{Key: "k", Scope: "workspace", Source: kb.Source{Path: folder}}}, false, &kb.Work{})
	if err != nil || a.Files != files+4 || len(a.Excluded) != 0 {
		t.Fatalf("%v %+v", err, a)
	}
	step("collected", begin)
	got, err := os.Open(srv.got)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	st, _ := got.Stat()
	pkg, err := kb.OpenZip(t.Context(), got, st.Size(), nil)
	if err != nil || len(pkg.Files) != files+4 || !slices.ContainsFunc(pkg.Files, func(f kb.PackedFile) bool { return f.Doc.Path == "large.txt" && f.SHA256 == old }) {
		t.Fatalf("the package: %v", err)
	}

	id := uuid.New()
	c := kb.Change{ID: id, Folder: folder, Writes: []kb.Write{{Path: "large.txt", Expect: &old, Bytes: size, SHA256: next, Open: func() (io.ReadCloser, error) { return os.Open(fresh) }}}}
	for i := range files {
		c.Writes = append(c.Writes, kb.Write{Path: fmt.Sprintf("new/%d/%d.md", i/1000, i), Data: fmt.Appendf(nil, "# %d", i)})
	}
	b, err := os.Create(srv.bundle)
	if err == nil {
		err = errors.Join(kb.WriteChange(b, c), b.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	begin = time.Now()
	done, err := w.d.applyKnowledge(t.Context(), uuid.New(), id, folder, &kb.Work{})
	if err != nil || done.Replaced != 1 || done.Created != files || hashFile(t, at) != next {
		t.Fatalf("apply: %v %+v", err, done)
	}
	step("applied", begin)

	w.d.knowledge.fault = func(step string) error {
		if step == "restore:large.txt" {
			return errCrash
		}
		return nil
	}
	if _, err := w.d.undoKnowledge(id); !errors.Is(err, errCrash) {
		t.Fatal(err)
	}
	w.d.knowledge.fault = nil
	begin = time.Now()
	w.d.repairKnowledge()
	if j, err := w.d.loadChange(id); err != nil || j.State != changeUndone || hashFile(t, at) != old {
		t.Errorf("undo: %v", err)
	}
	step("undone", begin)
	if _, err := os.Stat(filepath.Join(folder, "new")); err == nil {
		t.Error("new files are left")
	}
	if left, _ := filepath.Glob(filepath.Join(w.d.state, "knowledge-*.zip")); len(left) != 0 {
		t.Errorf("left over: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(w.d.changeDir(id), "before-*")); len(left) != 0 {
		t.Errorf("copies are left: %v", left)
	}
}

func TestKnowledgeLargeReplace(t *testing.T) { replaceLarge(t, 80<<20, 500) }

func TestKnowledgeLargeReplaceForReal(t *testing.T) {
	if os.Getenv("AMC_TEST_LARGE") != "1" {
		t.Skip("set AMC_TEST_LARGE=1")
	}
	if err := (disk.Space{Dir: t.TempDir()}).Need(10 << 30); err != nil {
		t.Skip(err)
	}
	n := most(func() { replaceLarge(t, 1<<30, 0) })
	t.Logf("at most %d MB of memory", n>>20)
	m := most(func() { replaceLarge(t, 1<<20, 50_000) })
	t.Logf("at most %d MB of memory for many files", m>>20)
	if max(n, m) > 500<<20 {
		t.Error("that is too much memory")
	}
}

func TestKnowledgeCollectLeavesOut(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	deep := "work/kb/" + strings.Repeat("d/", knowledgeDepth+2)
	files := map[string]string{deep + "x.md": "# X", "work/kb/" + strings.Repeat("d/", knowledgeDepth) + "in.md": "# In"}
	for i := range kb.ShownExcluded + 20 {
		files[fmt.Sprintf("work/kb/s/%04d.md", i)] = "Mật khẩu: Hoa@2024"
	}
	w.write(files)
	w.run()
	a, why, id := w.ask(kb.Request{Op: kb.OpCollect, Sources: []kb.CollectSource{{Key: "k", Scope: "workspace", Source: kb.Source{Path: filepath.Join(w.root, "kb")}}}}, nil)
	if why != "" || a.Collect.Files != 4 || len(a.Collect.Excluded) != kb.ShownExcluded || a.Collect.ExcludedTotal != kb.ShownExcluded+21 {
		t.Fatalf("%s %d %d of %d", why, a.Collect.Files, len(a.Collect.Excluded), a.Collect.ExcludedTotal)
	}
	p, err := kb.ReadZip(w.srv.Bundle(id))
	if err != nil {
		t.Fatal(err)
	}
	if l := p.Manifest.Excluded; len(l) != kb.ShownExcluded+21 || !slices.ContainsFunc(l, func(x kb.Excluded) bool { return x.Reason == kb.ReasonTooDeep && strings.HasPrefix(x.Path, "kb/d/") }) {
		t.Errorf("%d in the manifest", len(l))
	}
	if b, _ := json.Marshal(a.Collect); bytes.Contains(b, []byte("Hoa@")) {
		t.Error("a secret is shown")
	}
}

func TestKnowledgeReadLarge(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	at := filepath.Join(w.root, "kb/large.txt")
	sum := bigText(t, at, "tiếng Việt", 30<<20)
	w.run()
	a, why, _ := w.ask(kb.Request{Op: kb.OpRead, Path: at}, nil)
	if r := a.Read; why != "" || r.Text == nil || !r.Truncated || r.Bytes != 30<<20 || r.SHA256 != sum || len(*r.Text) > kb.MaxText || len(*r.Text) < kb.MaxText-4 {
		t.Fatalf("%s %+v", why, a.Read.Excluded)
	}
	f, err := os.OpenFile(at, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, "\nMật khẩu: Hoa@2024\n"); err != nil || f.Close() != nil {
		t.Fatal(err)
	}
	a, _, _ = w.ask(kb.Request{Op: kb.OpRead, Path: at}, nil)
	if r := a.Read; r.Text != nil || r.Excluded == nil || r.Excluded.Reason != kb.ReasonSecretContent {
		t.Errorf("a secret behind 30 MB: %+v", r)
	}
	l, _, _ := w.ask(kb.Request{Op: kb.OpList, Path: filepath.Join(w.root, "kb")}, nil)
	for _, e := range l.List.Entries {
		if e.Name == "large.txt" && e.Excluded != nil {
			t.Errorf("size is no reason any more: %v", *e.Excluded)
		}
	}
}

func TestKnowledgeFullDisk(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	defer w.d.Close()
	before := w.tree()
	folder := filepath.Join(w.root, "kb")
	var bundle []byte
	w.srv.Intercept = func(rw http.ResponseWriter, r *http.Request, _ []byte) bool { _, _ = rw.Write(bundle); return true }
	begin := func() (uuid.UUID, error) {
		q, zip := w.change(folder, []kb.Write{{Path: "a.md", Data: []byte("new"), Expect: hashOf("# A\nnight\n")}, {Path: "n.md", Data: []byte("x")}}, nil)
		bundle = zip
		_, err := w.d.applyKnowledge(context.Background(), uuid.New(), *q.ChangeID, folder, &kb.Work{})
		return *q.ChangeID, err
	}
	n := 0
	free := func(looks int) {
		n = looks
		w.d.knowledge.free = func(string) (int64, error) {
			if n--; n >= 0 {
				return 1 << 40, nil
			}
			return disk.Reserve, nil
		}
	}
	for looks := range 5 { // for the zip, for all of it, and for each copy
		free(looks)
		id, err := begin()
		if n >= 0 {
			if err != nil {
				t.Fatal(err)
			}
			free(0)
			if _, err := w.d.undoKnowledge(id); err == nil || !strings.Contains(err.Error(), "nothing was undone") {
				t.Errorf("undo on a full disk: %v", err)
			}
			free(100)
			if _, err := w.d.undoKnowledge(id); err != nil {
				t.Error(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "not enough space") {
			t.Errorf("after %d looks: %v", looks, err)
		} else if _, err := os.Stat(w.d.changeDir(id)); err == nil {
			t.Errorf("after %d looks a record is left", looks)
		}
		if !equal(before, w.tree()) {
			t.Fatalf("after %d looks: %v", looks, w.tree())
		}
	}
	free(0)
	if _, err := w.d.collectKnowledge(t.Context(), uuid.New(), []kb.CollectSource{{Key: "k", Scope: "workspace", Source: kb.Source{Path: folder}}}, false, &kb.Work{}); err == nil || !strings.Contains(err.Error(), "not enough space") {
		t.Errorf("collect: %v", err)
	}
}

// A copy that is damaged must never take the place of a file.
func TestKnowledgeDamagedCopy(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	defer w.d.Close()
	folder := filepath.Join(w.root, "kb")
	q, zip := w.change(folder, []kb.Write{{Path: "a.md", Data: []byte("new"), Expect: hashOf("# A\nnight\n")}}, nil)
	w.srv.Intercept = func(rw http.ResponseWriter, _ *http.Request, _ []byte) bool { _, _ = rw.Write(zip); return true }
	if _, err := w.d.applyKnowledge(t.Context(), uuid.New(), *q.ChangeID, folder, &kb.Work{}); err != nil {
		t.Fatal(err)
	}
	j, _ := w.d.loadChange(*q.ChangeID)
	if err := os.WriteFile(w.d.backupPath(j, 0), []byte("# A\nnigh"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.d.undoKnowledge(*q.ChangeID); !errors.Is(err, errDamaged) {
		t.Errorf("%v", err)
	}
	if now := w.tree(); now["work/kb/a.md"] != "new" || len(now) != len(w.tree()) {
		t.Errorf("%v", now)
	}
}

// The server hears of long work, and can end it.
func TestKnowledgeBeat(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	defer w.d.Close()
	srv := &fileServer{}
	h := httptest.NewServer(srv)
	defer h.Close()
	w.d.api, w.d.knowledge.beat = newAPI(h.URL, "x"), 20*time.Millisecond
	ctx, work, stop := w.d.beatKnowledge(t.Context(), uuid.New())
	work.Did(1, 10)
	for srv.beats.Load() < 3 {
		time.Sleep(5 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Error("it ended")
	}
	srv.gone.Store(true)
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("nobody waits for it, and it goes on")
	}
	stop()
	n := srv.beats.Load()
	time.Sleep(60 * time.Millisecond)
	if srv.beats.Load() != n {
		t.Error("it is told of work that is over")
	}
}

// A connection that stands still ends; one that is only slow does not.
func TestTransferIdle(t *testing.T) {
	old := transferIdle
	transferIdle = 300 * time.Millisecond
	defer func() { transferIdle = old }()
	pause := 100 * time.Millisecond
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range 8 {
			_, _ = io.WriteString(w, "part ")
			_ = http.NewResponseController(w).Flush()
			select {
			case <-time.After(pause):
			case <-r.Context().Done():
			}
		}
	}))
	defer h.Close()
	get := func() (string, error) {
		var b bytes.Buffer
		err := newAPI(h.URL, "x").transfer(t.Context(), http.MethodGet, "/x", nil, 0, &b, func(int64) error { return nil })
		return b.String(), err
	}
	if s, err := get(); err != nil || len(s) != 40 {
		t.Errorf("slow: %q %v", s, err)
	}
	pause = 2 * time.Second
	if s, err := get(); err == nil || !strings.Contains(err.Error(), "stands still") {
		t.Errorf("still: %q %v", s, err)
	}
}
