package collector

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	kb "missioncontrol/internal/knowledge"
)

// A check says of every document whether it was searched for secrets, however large it is and
// however many there are.
func TestKnowledgeCheckOfLargeFiles(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	at := func(p string) string { return filepath.Join(w.root, p) }
	many := map[string]string{"work/kb/manual.pdf": "%PDF"}
	for i := range knowledgeOutline + 20 {
		many[fmt.Sprintf("work/many/%04d.md", i)] = "# Page\n"
	}
	w.write(many)
	sum := bigText(t, at("kb/clean.txt"), "night", knowledgeHash+1<<20)
	bigText(t, at("kb/notes.txt"), "day", knowledgeHash+1<<20)
	f, err := os.OpenFile(at("kb/notes.txt"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, "\nPassword: Hoa@2024\n")
	f.Close()
	bigText(t, at("one.txt"), "one", knowledgeHash+1<<20)
	w.run()

	check := func() map[string]kb.Check {
		t.Helper()
		a, why, _ := w.ask(kb.Request{Op: kb.OpCheck, Paths: []string{at("kb"), at("kb/notes.txt"), at("one.txt"), at("many")}}, nil)
		if why != "" {
			t.Fatal(why)
		}
		out := map[string]kb.Check{}
		for _, c := range a.Checks {
			out[filepath.Base(c.Path)] = c
		}
		return out
	}
	var got map[string]kb.Check
	for end := time.Now().Add(time.Minute); ; {
		got = check()
		left := false
		for name, c := range got {
			if left = left || c.Searching; c.Searching && c.Unsearched == 0 {
				t.Errorf("%s waits for nothing: %+v", name, c)
			}
		}
		if !left {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("it never ends: %+v", got)
		}
	}
	doc := func(c kb.Check, p string) *kb.Doc {
		if i := slices.IndexFunc(c.Outline, func(d kb.Doc) bool { return d.Path == p }); i >= 0 {
			return &c.Outline[i]
		}
		return nil
	}
	folder := got["kb"]
	if d := doc(folder, "clean.txt"); d == nil || d.Unscanned || d.SHA256 != sum || d.Bytes != knowledgeHash+1<<20 {
		t.Errorf("a clean file: %+v", d)
	}
	if doc(folder, "notes.txt") != nil || folder.Documents != 5 || folder.Unsearched != 1 { // the PDF
		t.Errorf("%d documents, %d not searched", folder.Documents, folder.Unsearched)
	}
	if c := got["notes.txt"]; c.Status != kb.CheckSecret {
		t.Errorf("a source with a secret at its end: %+v", c)
	}
	if c := got["one.txt"]; c.Status != kb.CheckOK || c.Unsearched != 0 || c.Reason != "" {
		t.Errorf("a source that is one file: %+v", c)
	}
	if c := got["many"]; c.Documents != knowledgeOutline+20 || len(c.Outline) != knowledgeOutline || c.Unsearched != 0 {
		t.Errorf("many: %d documents, %d named, %d not searched", c.Documents, len(c.Outline), c.Unsearched)
	}

	list := func(q kb.Request) map[string]kb.Entry {
		t.Helper()
		a, why, _ := w.ask(q, nil)
		if why != "" {
			t.Fatal(why)
		}
		out := map[string]kb.Entry{}
		for _, e := range a.List.Entries {
			out[e.Name] = e
		}
		return out
	}
	l := list(kb.Request{Op: kb.OpList, Path: at("kb"), Sources: sourcesOf(at("kb"))})
	if e := l["notes.txt"]; e.Excluded == nil || *e.Excluded != kb.ReasonSecretContent {
		t.Errorf("the secret in the list: %+v", e)
	}
	if e := l["clean.txt"]; e.Excluded != nil || e.Unsearched || e.Searching {
		t.Errorf("a clean file in the list: %+v", e)
	}
	if e := l["manual.pdf"]; e.Excluded != nil || !e.Unsearched || e.Searching {
		t.Errorf("a PDF in the list: %+v", e)
	}
	// An older server names no sources. Nothing is known then, and the list says so.
	if e := list(kb.Request{Op: kb.OpList, Path: at("kb")})["clean.txt"]; !e.Unsearched || e.Searching {
		t.Errorf("without sources: %+v", e)
	}
	// A verdict is worth nothing for a file that changed.
	bigText(t, at("one.txt"), "two", knowledgeHash+2<<20)
	if e := list(kb.Request{Op: kb.OpList, Path: w.root, Sources: sourcesOf(at("one.txt"))})["one.txt"]; !e.Unsearched || !e.Searching {
		t.Errorf("a changed file: %+v", e)
	}
}

// A file that changes or goes while an export is packed is left out and named.
func TestKnowledgeCollectOfChangingFiles(t *testing.T) {
	t.Parallel()
	w := newKnowledgeWorld(t)
	w.write(map[string]string{"work/kb/change.md": "# Before\n", "work/kb/gone.md": "# Gone\n"})
	w.d.knowledge.fault = func(step string) error {
		if step == "pack" {
			w.write(map[string]string{"work/kb/change.md": "Password: Hoa@2024\n"})
			return os.Remove(filepath.Join(w.root, "kb/gone.md"))
		}
		return nil
	}
	w.run()
	a, why, id := w.ask(kb.Request{Op: kb.OpCollect, Sources: []kb.CollectSource{{Key: "s1", Scope: "workspace", Source: kb.Source{Path: filepath.Join(w.root, "kb")}}}}, nil)
	if why != "" {
		t.Fatal(why)
	}
	p, err := kb.ReadZip(w.srv.Bundle(id))
	if err != nil {
		t.Fatal(err)
	}
	if a.Collect.Files != 3 || len(p.Files) != 3 || len(a.Collect.Excluded) != 2 || len(p.Manifest.Excluded) != 2 {
		t.Errorf("%+v, %d files in the package", a.Collect, len(p.Files))
	}
	for _, x := range a.Collect.Excluded {
		if x.Path != "kb/change.md" && x.Path != "kb/gone.md" || x.Reason != kb.ReasonUnreadable || !strings.Contains(x.Detail, "while it was packed") {
			t.Errorf("%+v", x)
		}
	}
}
