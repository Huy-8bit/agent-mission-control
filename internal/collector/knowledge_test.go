package collector

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/event"
	kb "missioncontrol/internal/knowledge"
	"missioncontrol/internal/redact"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

// knowledgeWorld is a daemon that runs, with one allowed folder.
type knowledgeWorld struct {
	*testing.T
	srv                 *collectortest.Server
	d                   *Daemon
	base, root, outside string
}

func newKnowledgeWorld(t *testing.T) *knowledgeWorld {
	t.Helper()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	w := &knowledgeWorld{T: t, base: base, root: filepath.Join(base, "work"), outside: filepath.Join(base, "outside")}
	w.write(map[string]string{"work/kb/README.md": "# Start\n", "work/kb/a.md": "# A\nnight\n", "work/kb/deep/b.md": "# B\n", "outside/c.md": "# C\n"})
	w.srv = collectortest.New(t)
	a, err := mock.New(json.RawMessage(`{"enabled":true,"silent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	c := DefaultConfig()
	c.ServerURL, c.Token = w.srv.URL, collectortest.Token
	c.Redact = []string{`INTERNAL-\d+`}
	c.ExcludePaths = []string{filepath.Join(w.root, "private")}
	c.Execution = Execution{Enabled: true, AllowedRoots: []string{w.root}, MaxConcurrent: 4}
	if w.d, err = New(Options{Config: c, StateDir: filepath.Join(base, "work", "state"), Log: quiet, Adapters: []contracts.Adapter{a}, CommandWait: time.Second, Instructions: []string{"RULES.md"}}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *knowledgeWorld) run() *knowledgeWorld {
	start(w.T, func(ctx context.Context) { _ = w.d.Run(ctx) })
	return w
}

func (w *knowledgeWorld) write(files map[string]string) {
	w.Helper()
	for p, s := range files {
		p = filepath.Join(w.base, p)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(s), 0o644)); err != nil {
			w.Fatal(err)
		}
	}
}

func (w *knowledgeWorld) link(to, at string) {
	w.Helper()
	if err := os.Symlink(to, filepath.Join(w.base, at)); err != nil {
		w.Fatal(err)
	}
}

func (w *knowledgeWorld) ask(q kb.Request, bundle []byte) (kb.Answer, string, uuid.UUID) {
	w.Helper()
	id := w.srv.Knowledge(q, bundle)
	a := w.srv.WaitAck(w.T, id)
	var out kb.Answer
	if a.Accepted {
		if err := json.Unmarshal(a.Knowledge, &out); err != nil {
			w.Fatal(err)
		}
		return out, "", id
	}
	if a.Reason == "" {
		w.Error("a refusal without a reason")
	}
	return out, a.Reason, id
}

// tree is every file below the allowed folder, apart from the state of the collector.
func (w *knowledgeWorld) tree() map[string]string {
	w.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(w.base, func(p string, e os.DirEntry, err error) error {
		if err != nil || p == w.d.state {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(w.base, p)
		if e.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			out[rel] = string(b)
		} else if e.IsDir() {
			out[rel+"/"] = ""
		}
		return nil
	})
	return out
}

func equal(a, b map[string]string) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func hashOf(s string) *string { h := kb.Hash([]byte(s)); return &h }

func (w *knowledgeWorld) change(folder string, writes []kb.Write, deletes []kb.Delete) (kb.Request, []byte) {
	w.Helper()
	id := uuid.New()
	var b bytes.Buffer
	if err := kb.WriteChange(&b, kb.Change{ID: id, Folder: folder, Writes: writes, Deletes: deletes}); err != nil {
		w.Fatal(err)
	}
	return kb.Request{Op: kb.OpApply, ChangeID: &id, Folder: folder}, b.Bytes()
}

func TestKnowledgeCheckListRead(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/kb/.env": "A=1", "work/kb/s.md": "Mật khẩu: Hoa@2024", "work/kb/x.pdf": "%PDF", "work/kb/run.sh": "x", "work/kb/own.md": "see INTERNAL-77", "work/mat-khau.md": "x", "work/empty/x.sh": "",
		"work/kb/.hidden/h.md": "x", "work/private/p.md": "x", "work/title.md": "# Password: hunter22\n", "work/kb/big.txt": strings.Repeat("ă", kb.MaxText)})
	w.link(w.outside, "work/out")
	w.link(filepath.Join(w.outside, "c.md"), "work/kb/c.md")
	w.link(filepath.Join(w.root, "kb"), "work/alias")
	w.link(filepath.Join(w.root, "mat-khau.md"), "work/plain.md")
	w.link(filepath.Join(w.base, "nowhere"), "work/dead")
	w.run()
	at := func(p string) string { return filepath.Join(w.root, p) }

	want := map[string]string{at("kb"): "ok", at("alias"): "ok", at("kb/a.md"): "ok", at("none"): "missing", at("empty"): "empty", at("out"): "outside", at("out/c.md"): "outside", w.outside: "outside", "/etc": "outside",
		filepath.Join(w.outside, "none"): "outside", at("mat-khau.md"): "secret", at("plain.md"): "secret", at("kb/s.md"): "secret", at("kb/.hidden"): "unreadable", at("dead"): "unreadable", "relative": "unreadable",
		at("state"): "outside", at("private"): "outside", at("../outside"): "outside"}
	var paths []string
	for p := range want {
		paths = append(paths, p)
	}
	a, why, _ := w.ask(kb.Request{Op: kb.OpCheck, Paths: paths}, nil)
	if why != "" || len(a.Checks) != len(paths) {
		t.Fatalf("%s %+v", why, a)
	}
	for i, c := range a.Checks {
		if c.Path != paths[i] || c.Status != want[c.Path] {
			t.Errorf("%s: %s (%s), want %s", c.Path, c.Status, c.Reason, want[c.Path])
		}
		if c.Path == at("kb") {
			if c.Index == nil || *c.Index != "README.md" || c.Documents != 5 || !strings.Contains(c.Reason, "left out") || slices.ContainsFunc(c.Outline, func(d kb.Doc) bool { return d.Path == "s.md" || d.Path == "own.md" }) || *c.Kind != "directory" || !slices.ContainsFunc(c.Outline, func(d kb.Doc) bool { return d.Path == "deep/b.md" && d.Title == "B" && d.SHA256 != "" }) {
				t.Errorf("%+v", c)
			}
		}
		if b, _ := json.Marshal(c); bytes.Contains(b, []byte("Hoa@")) || bytes.Contains(b, []byte("hunter")) {
			t.Errorf("a check shows a secret: %s", b)
		}
	}

	a, why, _ = w.ask(kb.Request{Op: kb.OpList, Path: at("kb")}, nil)
	if why != "" {
		t.Fatal(why)
	}
	got := map[string]string{}
	for _, e := range a.List.Entries {
		got[e.Name] = e.Kind
		if e.Excluded != nil {
			got[e.Name] += " " + *e.Excluded
		}
	}
	if got["deep"] != "directory" || got["a.md"] != "file" || got[".env"] != "file secret_name" || got["c.md"] != "link link" || got["run.sh"] != "file type" || got[".hidden"] != "" || got["s.md"] != "file secret_content" || got["own.md"] != "file secret_content" || a.List.Entries[0].Name != "deep" {
		t.Errorf("%v", got)
	}

	a, _, _ = w.ask(kb.Request{Op: kb.OpRead, Path: at("kb/a.md")}, nil)
	if r := a.Read; r == nil || r.Text == nil || *r.Text != "# A\nnight\n" || r.SHA256 != *hashOf("# A\nnight\n") || r.Mime != "text/markdown" {
		t.Errorf("%+v", r)
	}
	a, _, _ = w.ask(kb.Request{Op: kb.OpRead, Path: at("kb/big.txt")}, nil)
	if r := a.Read; r == nil || r.Text == nil || !r.Truncated || len(*r.Text) > kb.MaxText || len(*r.Text) < kb.MaxText-4 {
		t.Error("a large text must be cut")
	}
	for p, reason := range map[string]string{"kb/.env": kb.ReasonSecretName, "plain.md": kb.ReasonSecretName, "kb/s.md": kb.ReasonSecretContent, "kb/own.md": kb.ReasonSecretContent, "kb/run.sh": kb.ReasonType, "kb/.hidden/h.md": kb.ReasonHidden} {
		a, why, _ = w.ask(kb.Request{Op: kb.OpRead, Path: at(p)}, nil)
		if r := a.Read; why != "" || r.Excluded == nil || r.Excluded.Reason != reason || r.Text != nil || r.SHA256 != "" {
			t.Errorf("%s: %q %+v", p, why, r)
		}
	}
	for _, p := range []string{filepath.Join(w.outside, "c.md"), at("out/c.md"), at("kb/c.md"), at("kb/none.md"), at("kb"), "/etc/passwd", at("state/collector.lock"), at("private/p.md"), at("kb/../../outside/c.md")} {
		if _, why, _ := w.ask(kb.Request{Op: kb.OpRead, Path: p}, nil); why == "" {
			t.Errorf("%s was read", p)
		}
	}
	if _, why, _ := w.ask(kb.Request{Op: "format"}, nil); why == "" {
		t.Error("an unknown question was accepted")
	}
}

func TestKnowledgeCollect(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/kb/.env": "A=1", "work/kb/s.md": "Mật khẩu: Hoa@2024", "work/kb/own.md": "INTERNAL-77", "work/kb/MOCK-AGENT.md": "x", "work/kb/rules.md": "x", "work/kb/x.pdf": "%PDF", "work/kb/l.md": "caf\xe9", "work/one.md": "# One"})
	w.link(w.outside, "work/kb/out")
	w.run()
	src := func(p string) kb.CollectSource {
		return kb.CollectSource{Key: strings.ToLower(strings.TrimSuffix(filepath.Base(p), ".md")), Scope: "workspace", Source: kb.Source{Path: p, About: "x"}}
	}
	q := kb.Request{Op: kb.OpCollect, Sources: []kb.CollectSource{src(filepath.Join(w.root, "gone")), src(filepath.Join(w.root, "kb")), src(w.outside), src(filepath.Join(w.root, "one.md"))}}
	a, why, id := w.ask(q, nil)
	if why != "" {
		t.Fatal(why)
	}
	p, err := kb.ReadZip(w.srv.Bundle(id))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range p.Files {
		names = append(names, f.Path)
	}
	if want := []string{"files/kb/README.md", "files/kb/a.md", "files/kb/deep/b.md", "files/kb/l.md", "files/kb/x.pdf", "files/one/one.md"}; !slices.Equal(names, want) || a.Collect.Files != len(want) {
		t.Errorf("%v", names)
	}
	reasons := map[string]string{}
	for _, x := range a.Collect.Excluded {
		reasons[x.Path] = x.Reason
	}
	for p, r := range map[string]string{"kb/.env": kb.ReasonSecretName, "kb/s.md": kb.ReasonSecretContent, "kb/own.md": kb.ReasonSecretContent, "kb/MOCK-AGENT.md": kb.ReasonInstructions, "kb/rules.md": kb.ReasonInstructions, "kb/out": kb.ReasonLink, "outside": kb.ReasonOutside, "gone": kb.ReasonUnreadable} {
		if reasons[p] != r {
			t.Errorf("%s: %q, want %q", p, reasons[p], r)
		}
	}
	if b, _ := json.Marshal(p.Manifest); bytes.Contains(b, []byte(w.base)) || bytes.Contains(b, []byte("Hoa@")) {
		t.Errorf("the manifest has a folder of the person or a secret: %s", b)
	}
	q.TextOnly = true
	if a, _, _ = w.ask(q, nil); a.Collect.Files != 4 {
		t.Errorf("text only: %+v", a.Collect)
	}
	if left, _ := filepath.Glob(filepath.Join(w.d.state, "knowledge-*")); len(left) != 0 {
		t.Errorf("left over: %v", left)
	}
}

func TestKnowledgeStat(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.link(w.outside, "work/kb/out")
	w.link(filepath.Join(w.outside, "c.md"), "work/kb/c.md")
	w.run()
	paths := map[string]string{"a.md": "", "new/deep/x.md": "", "../x.md": kb.ReasonUnsafePath, "out/x.md": kb.ReasonLink, "c.md": kb.ReasonLink, ".git/x.md": kb.ReasonHidden, "rules.md": kb.ReasonInstructions, "sub/mock-agent.md": kb.ReasonInstructions, "x.sh": kb.ReasonType, ".env": kb.ReasonSecretName, "a.md/x.md": kb.ReasonUnsafePath}
	var list []string
	for p := range paths {
		list = append(list, p)
	}
	a, why, _ := w.ask(kb.Request{Op: kb.OpStat, Folder: filepath.Join(w.root, "kb"), Paths: list}, nil)
	if why != "" {
		t.Fatal(why)
	}
	for _, f := range a.Stat.Files {
		r := ""
		if f.Refused != nil {
			r = *f.Refused
		}
		if r != paths[f.Path] || (f.SHA256 != nil) != (f.Path == "a.md") {
			t.Errorf("%+v, want %q", f, paths[f.Path])
		}
	}
	if a, why, _ = w.ask(kb.Request{Op: kb.OpStat, Folder: filepath.Join(w.root, "new", "folder"), Paths: []string{"x.md"}}, nil); why != "" || a.Stat.Files[0].Refused != nil {
		t.Errorf("a new folder: %s %+v", why, a.Stat)
	}
	for _, f := range []string{w.outside, filepath.Join(w.root, "kb/out"), filepath.Join(w.root, "kb/out/new"), filepath.Join(w.root, ".git"), filepath.Join(w.root, "kb/a.md"), filepath.Join(w.root, "kb/a.md/x"), filepath.Join(w.root, "state"), filepath.Join(w.outside, "new"), filepath.Join(w.root, "../outside/new"), "kb", filepath.Join(w.root, "secrets/x")} {
		if a, why, _ := w.ask(kb.Request{Op: kb.OpStat, Folder: f, Paths: []string{"x.md"}}, nil); why == "" && a.Stat.Files[0].Refused == nil {
			t.Errorf("%s could be written", f)
		}
	}
}

func TestKnowledgeApplyAndUndo(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t).run()
	if err := os.Chmod(filepath.Join(w.root, "kb/a.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := w.tree()
	q, zip := w.change(filepath.Join(w.root, "kb"), []kb.Write{{Path: "a.md", Data: []byte("# New\n"), Expect: hashOf("# A\nnight\n")}, {Path: "n/m/x.md", Data: []byte("x")}},
		[]kb.Delete{{Path: "deep/b.md", Expect: *hashOf("# B\n")}})
	a, why, _ := w.ask(q, zip)
	if why != "" || *a.Apply != (kb.ApplyAnswer{Created: 1, Replaced: 1, Deleted: 1}) {
		t.Fatalf("%s %+v", why, a.Apply)
	}
	now := w.tree()
	if _, there := now["work/kb/deep/"]; there || now["work/kb/a.md"] != "# New\n" || now["work/kb/n/m/x.md"] != "x" {
		t.Errorf("%v", now)
	}
	if st, _ := os.Stat(filepath.Join(w.root, "kb/a.md")); st.Mode().Perm() != 0o600 {
		t.Errorf("the mode became %v", st.Mode())
	}
	if st, err := os.Stat(w.d.changeDir(*q.ChangeID)); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the backup folder: %v %v", st, err)
	}
	// Once more: the same answer, also without a bundle, and nothing happens.
	if a, why, _ = w.ask(q, nil); why != "" || a.Apply.Created != 1 || !equal(now, w.tree()) {
		t.Errorf("a repeated change: %s %+v", why, a.Apply)
	}

	undo := kb.Request{Op: kb.OpUndo, ChangeID: q.ChangeID}
	w.write(map[string]string{"work/kb/n/m/x.md": "edited"})
	if _, why, _ = w.ask(undo, nil); !strings.Contains(why, "n/m/x.md") {
		t.Errorf("an undo over an edit: %q", why)
	}
	w.write(map[string]string{"work/kb/n/m/x.md": "x"})
	if !equal(now, w.tree()) {
		t.Error("a refused undo changed something")
	}
	for range 2 {
		if a, why, _ = w.ask(undo, nil); why != "" || *a.Undo != (kb.UndoAnswer{Restored: 2, Removed: 1}) {
			t.Errorf("undo: %s %+v", why, a.Undo)
		}
		if !equal(before, w.tree()) {
			t.Errorf("after the undo: %v", w.tree())
		}
	}
	if _, why, _ = w.ask(q, zip); why == "" {
		t.Error("an undone change was applied again")
	}
	other := uuid.New()
	if _, why, _ = w.ask(kb.Request{Op: kb.OpUndo, ChangeID: &other}, nil); why == "" {
		t.Error("an unknown change was undone")
	}
	// A folder that does not exist yet goes away again.
	q, zip = w.change(filepath.Join(w.root, "fresh", "kb"), []kb.Write{{Path: "x.md", Data: []byte("x")}}, nil)
	if _, why, _ = w.ask(q, zip); why != "" {
		t.Fatal(why)
	}
	if _, why, _ = w.ask(kb.Request{Op: kb.OpUndo, ChangeID: q.ChangeID}, nil); why != "" || !equal(before, w.tree()) {
		t.Errorf("a new folder: %s %v", why, w.tree())
	}
}

func TestKnowledgeApplyRefused(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.link(w.outside, "work/kb/out")
	w.link(filepath.Join(w.outside, "c.md"), "work/kb/c.md")
	w.run()
	before := w.tree()
	folder := filepath.Join(w.root, "kb")
	one := func(p, s string, expect *string) []kb.Write {
		return []kb.Write{{Path: p, Data: []byte(s), Expect: expect}}
	}
	for name, c := range map[string]struct {
		folder  string
		writes  []kb.Write
		deletes []kb.Delete
	}{
		"exists":        {folder, one("a.md", "x", nil), nil},
		"other content": {folder, one("a.md", "x", hashOf("other")), nil},
		"gone":          {folder, one("none.md", "x", hashOf("other")), nil},
		"second wrong":  {folder, append(one("first.md", "x", nil), one("a.md", "x", nil)...), nil},
		"link":          {folder, one("c.md", "x", hashOf("# C\n")), nil},
		"through link":  {folder, one("out/new.md", "x", nil), nil},
		"instructions":  {folder, one("sub/Rules.md", "x", nil), nil},
		"of a provider": {folder, one("MOCK-AGENT.md", "x", nil), nil},
		"own pattern":   {folder, one("x.md", "INTERNAL-77", nil), nil},
		"outside":       {w.outside, one("x.md", "x", nil), nil},
		"state":         {w.root, one("state/x.md", "x", nil), nil},
		"delete link":   {folder, nil, []kb.Delete{{Path: "c.md", Expect: *hashOf("# C\n")}}},
		"delete other":  {folder, nil, []kb.Delete{{Path: "a.md", Expect: *hashOf("other")}}},
	} {
		q, zip := w.change(c.folder, c.writes, c.deletes)
		if _, why, _ := w.ask(q, zip); why == "" {
			t.Errorf("%s was accepted", name)
		}
		if _, err := os.Stat(w.d.changeDir(*q.ChangeID)); err == nil {
			t.Errorf("%s left a record", name)
		}
	}
	q, zip := w.change(folder, one("x.md", "x", nil), nil)
	q.Folder = w.root
	if _, why, _ := w.ask(q, zip); why == "" {
		t.Error("a bundle for another folder was accepted")
	}
	id := uuid.New()
	q.Folder, q.ChangeID = folder, &id
	if _, why, _ := w.ask(q, zip); why == "" {
		t.Error("a bundle of another change was accepted")
	}
	if _, why, _ := w.ask(q, []byte("no zip")); why == "" {
		t.Error("a broken bundle was accepted")
	}
	if !equal(before, w.tree()) {
		t.Errorf("something changed: %v", w.tree())
	}
}

// TestKnowledgeInterrupted breaks a change and an undo at every step, by an error and by
// a crash.
func TestKnowledgeInterrupted(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t) // not running: the calls are made here
	before := w.tree()
	folder := filepath.Join(w.root, "kb")
	var bundle []byte
	w.srv.Intercept = func(rw http.ResponseWriter, r *http.Request, _ []byte) bool {
		if strings.HasSuffix(r.URL.Path, "/bundle") {
			_, _ = rw.Write(bundle)
			return true
		}
		return false
	}
	begin := func() (kb.Request, error) {
		q, zip := w.change(folder, []kb.Write{{Path: "a.md", Data: []byte("new"), Expect: hashOf("# A\nnight\n")}, {Path: "n/x.md", Data: []byte("x")}}, []kb.Delete{{Path: "deep/b.md", Expect: *hashOf("# B\n")}})
		bundle = zip
		_, err := w.d.applyKnowledge(context.Background(), uuid.New(), *q.ChangeID, folder, &kb.Work{})
		return q, err
	}
	stop := func(at string, err error) {
		w.d.knowledge.fault = func(step string) error {
			if step == at {
				return err
			}
			return nil
		}
	}
	for _, at := range []string{"write:a.md", "write:n/x.md", "delete:deep/b.md", "end"} {
		stop(at, errors.New("disk full"))
		q, err := begin()
		if err == nil || !equal(before, w.tree()) {
			t.Errorf("an error at %s: %v %v", at, err, w.tree())
		}
		if _, err := w.d.loadChange(*q.ChangeID); err == nil {
			t.Errorf("an error at %s left a record", at)
		}

		stop(at, errCrash)
		if q, err = begin(); !errors.Is(err, errCrash) {
			t.Fatal(err)
		}
		stop("", nil)
		w.d.repairKnowledge()
		if !equal(before, w.tree()) {
			t.Errorf("a crash at %s was not repaired: %v", at, w.tree())
		}
		// The server may ask again after the crash.
		if _, err := w.d.applyKnowledge(context.Background(), uuid.New(), *q.ChangeID, folder, &kb.Work{}); err != nil {
			t.Errorf("again after a crash at %s: %v", at, err)
		}
		if _, err := w.d.undoKnowledge(*q.ChangeID); err != nil || !equal(before, w.tree()) {
			t.Errorf("undo after %s: %v", at, err)
		}
	}
	for _, at := range []string{"restore:deep/b.md", "restore:n/x.md", "restore:a.md"} {
		q, err := begin()
		if err != nil {
			t.Fatal(err)
		}
		stop(at, errCrash)
		if _, err := w.d.undoKnowledge(*q.ChangeID); err == nil {
			t.Fatal("no crash")
		}
		stop("", nil)
		w.d.repairKnowledge()
		if j, err := w.d.loadChange(*q.ChangeID); err != nil || j.State != changeUndone || !equal(before, w.tree()) {
			t.Errorf("an undo that crashed at %s: %v %v", at, err, w.tree())
		}
	}
	// Another program writes in the middle: its file stays, the rest goes back.
	w.d.knowledge.fault = func(step string) error {
		if step == "delete:deep/b.md" {
			w.write(map[string]string{"work/kb/n/x.md": "of somebody else"})
			return errors.New("stop")
		}
		return nil
	}
	if _, err := begin(); err == nil || !strings.Contains(err.Error(), "n/x.md") {
		t.Errorf("the file of somebody else is not named: %v", err)
	}
	if now := w.tree(); now["work/kb/n/x.md"] != "of somebody else" || now["work/kb/a.md"] != "# A\nnight\n" {
		t.Errorf("%v", now)
	}
	_ = w.d.Close()
}

// TestKnowledgeSwappedLink puts a link in the way after the checks.
func TestKnowledgeSwappedLink(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	defer w.d.Close()
	folder := filepath.Join(w.root, "kb")
	q, zip := w.change(folder, []kb.Write{{Path: "deep/new.md", Data: []byte("x")}}, nil)
	w.srv.Intercept = func(rw http.ResponseWriter, _ *http.Request, _ []byte) bool { _, _ = rw.Write(zip); return true }
	w.d.knowledge.fault = func(step string) error {
		if strings.HasPrefix(step, "write:") {
			return errors.Join(os.Rename(filepath.Join(folder, "deep"), filepath.Join(folder, "old")), os.Symlink(w.outside, filepath.Join(folder, "deep")))
		}
		return nil
	}
	if _, err := w.d.applyKnowledge(context.Background(), uuid.New(), *q.ChangeID, folder, &kb.Work{}); err == nil {
		t.Error("it wrote through a link")
	}
	if list, _ := os.ReadDir(w.outside); len(list) != 1 {
		t.Errorf("outside: %v", list)
	}
}

func TestKnowledgePrune(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	defer w.d.Close()
	add := func(age time.Duration, state string) uuid.UUID {
		j := &journal{ID: uuid.New(), State: state, At: time.Now().Add(-age)}
		if err := errors.Join(os.MkdirAll(w.d.changeDir(j.ID), 0o700), w.d.saveChange(j)); err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	old, open := add(keepChangeFor+2*time.Hour, changeApplied), add(keepChangeFor+3*time.Hour, changeUndoing)
	kept := add(keepChangeFor+time.Hour, changeApplied)
	for range keepChanges - 1 {
		add(time.Hour, changeApplied)
	}
	w.d.pruneChanges()
	has := func(id uuid.UUID) bool { _, err := w.d.loadChange(id); return err == nil }
	if has(old) || !has(open) || !has(kept) {
		t.Errorf("old %v, open %v, kept %v", has(old), has(open), has(kept))
	}
}

// loose is a provider that does not know about runs without tools.
type loose struct{ contracts.Adapter }

func (l loose) Descriptor() contracts.Descriptor {
	d := l.Adapter.Descriptor()
	d.ID = "loose"
	return d
}

func (l loose) Prepare(context.Context, contracts.Env, contracts.ExecSpec, contracts.RunHooks) (contracts.Process, contracts.RunParser, error) {
	return contracts.Process{}, nil, errors.New("must not be called")
}

func TestIsolatedRun(t *testing.T) {
	t.Parallel()
	w := newModeWorld(t, 0, nil)
	long := `{"summary":"` + strings.Repeat("ab ", 20_000) + `"}`
	isolated := func(s *contracts.ExecSpec) {
		s.Assistant, s.Isolated, s.PermissionMode, s.Cwd, s.AllowedTools, s.AddDirs = true, true, "auto", "/", []string{"Bash"}, []string{"/etc"}
	}
	s := w.run("approve write sleep 5 fail "+mock.AnswerOpen+long+mock.AnswerClose, isolated)
	if e := w.srv.WaitEnd(t, s.ExecutionID); e.Status != event.StatusCompleted || e.Result != long {
		t.Errorf("status %s, %d of %d bytes: %s", e.Status, len(e.Result), len(long), e.Error)
	}
	for _, e := range w.srv.Events() {
		if e.Type == event.ToolStarted || e.Type == event.ApprovalRequested || e.Type == event.FileModified {
			t.Errorf("an isolated run had a %s", e.Type)
		}
	}
	// Any other result keeps the old limit.
	words := strings.Repeat("ab ", 20_000)
	o := w.run("sleep 1", nil)
	w.srv.WaitEvent(t, "tool", func(e event.Event) bool { return e.Type == event.ToolStarted && *e.ExecutionID == o.ExecutionID })
	if a := w.srv.WaitAck(t, w.srv.Message(o.ExecutionID, contracts.Message{ID: uuid.New(), Text: words})); !a.Accepted {
		t.Fatal(a.Reason)
	}
	if e := w.srv.WaitEnd(t, o.ExecutionID); len(e.Result) > redact.MaxMessage || len(e.Result) < redact.MaxMessage-4 {
		t.Errorf("an ordinary result has %d bytes", len(e.Result))
	}

	for name, change := range map[string]func(*contracts.ExecSpec){
		"no assistant": func(s *contracts.ExecSpec) { s.Isolated = true },
		"resumed":      func(s *contracts.ExecSpec) { isolated(s); s.Resume = true },
		"with files":   func(s *contracts.ExecSpec) { isolated(s); s.Attachments = []contracts.Attachment{w.srv.File("a", "b")} },
	} {
		s := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: mock.ID, Prompt: "x", Cwd: w.root, PermissionMode: "manual", ExternalSessionID: uuid.NewString()}
		change(&s)
		if a := w.srv.WaitAck(t, w.srv.Run(s)); a.Accepted {
			t.Errorf("%s was accepted", name)
		}
	}
	a, _ := mock.New(json.RawMessage(`{"enabled":true,"silent":true}`))
	w.d.runner.adapters = map[string]contracts.Adapter{"loose": loose{a}}
	spec := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: "loose", Prompt: "x", ExternalSessionID: uuid.NewString()}
	isolated(&spec)
	if _, err := w.d.runner.admit(spec); err == nil || !strings.Contains(err.Error(), "without tools") {
		t.Errorf("a provider that cannot isolate: %v", err)
	}
}

func wordFile(t *testing.T, parts map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range parts {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(`<w:x xmlns:w="w"><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:x>`))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestKnowledgeOwnPatterns: what the person calls a secret is one in Office files, titles
// and descriptions too.
func TestKnowledgeOwnPatterns(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/kb/o.docx": wordFile(t, map[string]string{"word/document.xml": "see INTERNAL-77 now"}),
		"work/kb/n.docx": wordFile(t, map[string]string{"word/document.xml": "hello", "word/comments.xml": "INTERNAL-77"}), "work/kb/t.md": "# INTERNAL-77\n"})
	w.run()
	kbDir := filepath.Join(w.root, "kb")
	for _, name := range []string{"o.docx", "n.docx", "t.md"} {
		a, why, _ := w.ask(kb.Request{Op: kb.OpRead, Path: filepath.Join(kbDir, name)}, nil)
		if why != "" || a.Read.Text != nil || a.Read.Excluded == nil || a.Read.Excluded.Reason != kb.ReasonSecretContent {
			t.Errorf("read %s: %s %+v", name, why, a.Read)
		}
	}
	check, _, _ := w.ask(kb.Request{Op: kb.OpCheck, Paths: []string{kbDir, filepath.Join(kbDir, "t.md")}}, nil)
	list, _, _ := w.ask(kb.Request{Op: kb.OpList, Path: kbDir}, nil)
	col, why, id := w.ask(kb.Request{Op: kb.OpCollect, Sources: []kb.CollectSource{{Key: "k", Scope: "workspace", Source: kb.Source{Path: kbDir, About: "about INTERNAL-77", Title: "Docs"}}}}, nil)
	if why != "" || check.Checks[1].Status != kb.CheckSecret {
		t.Fatalf("%s %+v", why, check.Checks)
	}
	p, err := kb.ReadZip(w.srv.Bundle(id))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Files) != 3 || len(col.Collect.Excluded) != 4 || p.Manifest.Sources[0].About != "" || p.Manifest.Sources[0].Title != "Docs" {
		t.Errorf("%+v %+v", col.Collect, p.Manifest)
	}
	for _, x := range []any{check, list, col, p.Manifest} {
		if b, _ := json.Marshal(x); bytes.Contains(b, []byte("INTERNAL-")) {
			t.Errorf("the pattern of the person is not applied: %s", b)
		}
	}
}

func TestKnowledgeExcludePaths(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/private/p.md": "old"})
	w.run()
	before := w.tree()
	for _, dir := range []string{"private", "PRIVATE", "Private"} {
		q, b := w.change(w.root, []kb.Write{{Path: dir + "/n.md", Data: []byte("n")}}, nil)
		if _, why, _ := w.ask(q, b); !strings.Contains(why, "exclude_paths") {
			t.Errorf("apply below %s: %q", dir, why)
		}
		q, b = w.change(filepath.Join(w.root, dir), []kb.Write{{Path: "n.md", Data: []byte("n")}}, nil)
		if _, why, _ := w.ask(q, b); why == "" {
			t.Errorf("apply in %s was accepted", dir)
		}
		a, _, _ := w.ask(kb.Request{Op: kb.OpStat, Folder: w.root, Paths: []string{dir + "/p.md"}}, nil)
		if f := a.Stat.Files[0]; f.Refused == nil || f.SHA256 != nil {
			t.Errorf("stat %s: %+v", dir, f)
		}
		if a, why, _ := w.ask(kb.Request{Op: kb.OpRead, Path: filepath.Join(w.root, dir, "p.md")}, nil); why == "" {
			t.Errorf("read below %s: %+v", dir, a.Read)
		}
	}
	for _, dir := range []string{"state", "STATE"} {
		if _, why, _ := w.ask(kb.Request{Op: kb.OpList, Path: filepath.Join(w.root, dir)}, nil); why == "" {
			t.Errorf("%s of the collector was listed", dir)
		}
		if a, _, _ := w.ask(kb.Request{Op: kb.OpStat, Folder: w.root, Paths: []string{dir + "/x.md"}}, nil); a.Stat.Files[0].Refused == nil {
			t.Errorf("%s of the collector can be written", dir)
		}
	}
	a, _, _ := w.ask(kb.Request{Op: kb.OpList, Path: w.root}, nil)
	if i := slices.IndexFunc(a.List.Entries, func(e kb.Entry) bool { return e.Name == "private" }); i < 0 || a.List.Entries[i].Excluded == nil {
		t.Errorf("%+v", a.List.Entries)
	}
	if !equal(before, w.tree()) {
		t.Errorf("%v", w.tree())
	}
}

// TestKnowledgeStaleJournal: a change that could not be taken back must never touch the
// files of a later one.
func TestKnowledgeStaleJournal(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	defer w.d.Close()
	folder := filepath.Join(w.root, "kb")
	var bundle []byte
	w.srv.Intercept = func(rw http.ResponseWriter, _ *http.Request, _ []byte) bool { _, _ = rw.Write(bundle); return true }
	apply := func(writes []kb.Write) (uuid.UUID, error) {
		q, b := w.change(folder, writes, nil)
		bundle = b
		_, err := w.d.applyKnowledge(context.Background(), uuid.New(), *q.ChangeID, folder, &kb.Work{})
		return *q.ChangeID, err
	}
	fault := func(at string, err error, do func()) {
		w.d.knowledge.fault = func(step string) error {
			if step != at {
				return nil
			}
			if do != nil {
				do()
			}
			return err
		}
	}
	state := func(id uuid.UUID) string {
		j, err := w.d.loadChange(id)
		if err != nil {
			t.Fatal(err)
		}
		return j.State
	}
	three := []kb.Write{{Path: "1.md", Data: []byte("AAA")}, {Path: "2.md", Data: []byte("BBB")}, {Path: "a.md", Data: []byte("CCC"), Expect: hashOf("# A\nnight\n")}}

	fault("write:2.md", nil, func() { w.write(map[string]string{"work/kb/a.md": "of a person"}) })
	first, err := apply(three)
	if err == nil || !strings.Contains(err.Error(), "a.md") || state(first) != changeFailed {
		t.Fatalf("%v %s", err, state(first))
	}
	if now := w.tree(); now["work/kb/a.md"] != "of a person" || now["work/kb/1.md"] != "" || now["work/kb/2.md"] != "" {
		t.Errorf("the other files were not taken back: %v", now)
	}
	if j, _ := w.d.loadChange(first); j != nil {
		if b, err := os.ReadFile(w.d.backupPath(j, 2)); err != nil || string(b) != "# A\nnight\n" {
			t.Errorf("the copy is gone: %v %q", err, b)
		}
	}
	fault("", nil, nil)
	three[2].Expect = hashOf("of a person")
	second, err := apply(three)
	if err != nil {
		t.Fatal(err)
	}
	good := w.tree()
	safe := func(when string) {
		t.Helper()
		w.d.repairKnowledge()
		if !equal(good, w.tree()) {
			t.Fatalf("%s: a later change was damaged: %v", when, w.tree())
		}
	}
	safe("failed")
	if _, err := w.d.undoKnowledge(first); !errors.Is(err, errLater) {
		t.Errorf("undo of an old change: %v", err)
	}
	safe("failed, undo asked")
	// A journal that is open although a later change went well, as older versions left it.
	for _, s := range []string{changeApplying, changeUndoing} {
		j, _ := w.d.loadChange(first)
		j.State = s
		if err := w.d.saveChange(j); err != nil {
			t.Fatal(err)
		}
		safe(s)
		if state(first) != changeFailed {
			t.Errorf("%s became %s", s, state(first))
		}
	}

	// An undo during which a person writes: the rest goes back, and that is the end.
	fault("restore:2.md", nil, func() { w.write(map[string]string{"work/kb/1.md": "of a person"}) })
	if _, err := w.d.undoKnowledge(second); err == nil || state(second) != changeFailed {
		t.Errorf("%v %s", err, state(second))
	}
	fault("", nil, nil)
	if now := w.tree(); now["work/kb/1.md"] != "of a person" || now["work/kb/2.md"] != "" || now["work/kb/a.md"] != "of a person" {
		t.Errorf("%v", now)
	}
	good = w.tree()
	safe("failed undo")

	// A crash in an undo, and a person writes before the next start.
	third, err := apply([]kb.Write{{Path: "x.md", Data: []byte("X")}, {Path: "y.md", Data: []byte("Y")}})
	if err != nil {
		t.Fatal(err)
	}
	fault("restore:x.md", errCrash, nil)
	if _, err := w.d.undoKnowledge(third); !errors.Is(err, errCrash) {
		t.Fatal(err)
	}
	fault("", nil, nil)
	w.write(map[string]string{"work/kb/y.md": "of a person"})
	w.d.repairKnowledge()
	if now := w.tree(); now["work/kb/y.md"] != "of a person" || now["work/kb/x.md"] != "" || state(third) != changeFailed {
		t.Errorf("%s %v", state(third), now)
	}
}

// TestKnowledgeCheckSecretContent: a run gets the outline of a check, so a file with a
// secret must not be named there, not even as the table of contents.
func TestKnowledgeCheckSecretContent(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/x/README.md": "Mật khẩu: Hoa@2024", "work/x/a.md": "# A", "work/x/big.md": "# Big\n" + strings.Repeat("x\n", knowledgeHash/2)})
	w.run()
	dir := filepath.Join(w.root, "x")
	a, why, _ := w.ask(kb.Request{Op: kb.OpCheck, Paths: []string{dir}}, nil)
	if why != "" {
		t.Fatal(why)
	}
	c := a.Checks[0]
	if c.Index != nil || c.Documents != 2 || len(c.Outline) != 2 || c.Outline[0].Path != "a.md" || c.Outline[0].Unscanned {
		t.Errorf("%+v", c)
	}
	if d := c.Outline[1]; d.Unscanned != (d.SHA256 == "") || d.Unscanned != strings.Contains(c.Reason, "1 documents are not searched") || d.Unscanned != (c.Unsearched == 1) {
		t.Errorf("a file that was not searched counts as clean: %+v", c)
	}
	a, _, _ = w.ask(kb.Request{Op: kb.OpList, Path: dir}, nil)
	for _, e := range a.List.Entries {
		if secret := e.Excluded != nil && *e.Excluded == kb.ReasonSecretContent; secret != (e.Name == "README.md") {
			t.Errorf("%+v", e)
		}
	}
}
