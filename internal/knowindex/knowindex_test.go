package knowindex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"
)

const token = "zq-secret-token"

// fixture is a source with an index whose functions are simple and count their calls.
type fixture struct {
	t     *testing.T
	x     *Index
	dir   string // the source
	state string
	src   []Source

	mu    sync.Mutex
	scans map[string]int
	skip  func(rel string) bool
}

func setup(t *testing.T, change ...func(*Config)) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), state: filepath.Join(t.TempDir(), "index"), scans: map[string]int{}}
	f.src = []Source{{Path: f.dir}}
	f.x = f.open(change...)
	return f
}

func (f *fixture) open(change ...func(*Config)) *Index {
	cfg := Config{Rules: "1", Budget: time.Minute,
		Scan: func(ctx context.Context, name string, r io.ReaderAt, size int64) (string, bool, bool, error) {
			f.mu.Lock()
			f.scans[name]++
			f.mu.Unlock()
			return scanToken(ctx, r, size)
		},
		OfficeText: func(_ context.Context, r io.ReaderAt, size int64, w io.Writer) error {
			b := make([]byte, size)
			if _, err := r.ReadAt(b, 0); err != nil && err != io.EOF {
				return err
			}
			text, ok := bytes.CutPrefix(b, []byte("PK"))
			if !ok {
				return errors.New("no document")
			}
			_, err := w.Write(text)
			return err
		},
		Hide: func(s string) string { return strings.ReplaceAll(s, "hide-me", "[hidden]") },
		Skip: func(rel string, _ bool) bool { return f.skip != nil && f.skip(rel) },
	}
	for _, c := range change {
		c(&cfg)
	}
	return Open(f.state, cfg)
}

func scanToken(ctx context.Context, r io.ReaderAt, size int64) (string, bool, bool, error) {
	in, keep := io.NewSectionReader(r, 0, size), 0
	b := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", false, false, err
		}
		n, err := in.Read(b[keep:])
		if bytes.Contains(b[:keep+n], []byte(token)) {
			return "token", true, false, nil
		}
		if err != nil {
			return "", false, false, nil
		}
		k := min(keep+n, len(token))
		copy(b, b[keep+n-k:keep+n])
		keep = k
	}
}

func (f *fixture) write(rel, text string) string {
	f.t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) refresh() Stats {
	f.t.Helper()
	st, err := f.x.Refresh(context.Background(), f.src[0], nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

func (f *fixture) search(text string) *SearchResult {
	f.t.Helper()
	r, err := f.x.Search(context.Background(), f.src, Query{Text: text})
	if err != nil {
		f.t.Fatalf("search %q: %v", text, err)
	}
	return r
}

func (f *fixture) names(r *SearchResult) (out []string) {
	for _, h := range r.Hits {
		rel, _ := filepath.Rel(f.dir, h.Path)
		out = append(out, fmt.Sprintf("%s:%d", filepath.ToSlash(rel), h.Line))
	}
	return out
}

func (f *fixture) want(text string, want ...string) *SearchResult {
	f.t.Helper()
	r := f.search(text)
	if got := f.names(r); !slices.Equal(got, want) {
		f.t.Errorf("search %q: %v, want %v", text, got, want)
	}
	if !r.Complete || r.Next != "" {
		f.t.Errorf("search %q is not complete: %+v", text, r)
	}
	return r
}

func (f *fixture) read(p string) error {
	_, err := f.x.Read(context.Background(), f.src, ReadQuery{Path: p})
	return err
}

func (f *fixture) refused(p string, want error) {
	f.t.Helper()
	if err := f.read(p); !errors.Is(err, want) {
		f.t.Errorf("reading %s: %v, want %v", p, err, want)
	}
}

func TestAccents(t *testing.T) {
	f := setup(t)
	f.write("a.md", "# Hợp đồng\n\nKhách hàng ĐẦU tiên ở Đà Nẵng\n")
	f.write("b.md", "plain khach hang dau tien o da nang\n")
	f.write("c.md", norm.NFD.String("Khách hàng ĐẦU tiên ở Đà Nẵng")+"\n")
	f.refresh()
	f.want("khach hang", "a.md:3", "b.md:1", "c.md:1")
	f.want("DAU da nang", "a.md:3", "b.md:1", "c.md:1")
	for _, form := range []norm.Form{norm.NFC, norm.NFD} {
		if r := f.want(form.String("khách hàng đầu"), "a.md:3", "c.md:1"); r.Matched != "" {
			t.Errorf("matched = %q", r.Matched)
		}
	}
	// Nothing has these accents, so the words are looked for without them.
	if r := f.want("khạch hãng", "a.md:3", "b.md:1", "c.md:1"); r.Matched != WithoutAccents {
		t.Errorf("matched = %q", r.Matched)
	}
	f.want("má") // neither form
	if h := f.search("đầu").Hits[0]; h.Heading != "Hợp đồng" || !strings.Contains(h.Snippet, "Khách hàng ĐẦU") {
		t.Errorf("hit = %+v", h)
	}
}

func TestExactMarks(t *testing.T) {
	f := setup(t)
	f.write("a.txt", "mà\n")
	f.write("b.txt", "má\n")
	// Two ways to write ậ: the marks are in another order, or half composed.
	f.write("c.txt", "ha\u0323\u0302u\n")
	f.write("d.txt", "h\u00e2\u0323u\n")
	f.refresh()
	f.want("má", "b.txt:1")
	f.want("hậu", "c.txt:1", "d.txt:1")
}

func TestAllWordsAndBestLines(t *testing.T) {
	f := setup(t)
	f.write("one.md", "alpha\nbeta\nalpha\nalpha\nalpha beta\nbeta alpha\n")
	f.write("two.md", "alpha\ngamma\n")
	f.refresh()
	r := f.search("alpha beta")
	if got := f.names(r); !slices.Equal(got, []string{"one.md:5", "one.md:6", "one.md:1"}) { // the phrase first
		t.Errorf("hits = %v", got)
	}
	if r.Hits[2].More != 3 {
		t.Errorf("more = %d, want 3", r.Hits[2].More)
	}
	f.want("gamma", "two.md:2")
	f.want("beta gamma")
	for _, q := range []string{"", " \t", strings.Repeat("x", 1001), strings.Join(numbers(40), " ")} {
		if _, err := f.x.Search(t.Context(), f.src, Query{Text: q}); !errors.Is(err, ErrQuery) {
			t.Errorf("query %.20q: %v", q, err)
		}
	}
}

func numbers(n int) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("n%02d", i))
	}
	return out
}

func TestOnlyChangedFilesAreRead(t *testing.T) {
	f := setup(t)
	for i := range 20 {
		f.write(fmt.Sprintf("d/%02d.md", i), fmt.Sprintf("word%02d common\n", i))
	}
	if st := f.refresh(); st.Files != 20 || st.Read != 20 || !st.Rebuilt {
		t.Fatalf("first refresh: %+v", st)
	}
	clear(f.scans)
	if st := f.refresh(); st.Read != 0 || len(f.scans) != 0 {
		t.Fatalf("nothing changed: %+v %v", st, f.scans)
	}
	f.write("d/07.md", "other common words\n")
	os.Remove(filepath.Join(f.dir, "d/08.md"))
	if st := f.refresh(); st.Read != 1 || st.Files != 19 || len(f.scans) != 1 || f.scans["07.md"] != 1 {
		t.Fatalf("one change: %+v %v", st, f.scans)
	}
	f.want("other", "d/07.md:1")
	f.want("word07")
	f.want("word08")
	f.x = f.open() // the catalogue on the disk is enough
	clear(f.scans)
	if st := f.refresh(); st.Read != 0 || st.Rebuilt {
		t.Fatalf("after a restart: %+v", st)
	}
	f.want("word09", "d/09.md:1")
	f.x = f.open(func(c *Config) { c.Rules = "2" }) // earlier verdicts do not count
	if st := f.refresh(); st.Read != 19 {
		t.Fatalf("after new rules: %+v", st)
	}
}

func TestSecretsDisappear(t *testing.T) {
	f := setup(t)
	p := f.write("a.md", "# Title one\nharmless words\n")
	office := f.write("b.docx", "PKharmless office\n")
	f.refresh()
	f.want("harmless", "a.md:2", "b.docx:1")
	f.write("a.md", "# Title one\nharmless words "+token+"\n")
	f.write("b.docx", "PKharmless office "+token+"\n")
	// Even before the next refresh the new content is not shown.
	if r := f.search("harmless"); len(r.Hits) != 0 || r.Complete {
		t.Errorf("a changed file is searched: %+v", r)
	}
	f.refused(p, ErrNotReady)
	f.refresh()
	if r := f.want("harmless"); r.Skipped != 2 {
		t.Errorf("skipped = %d", r.Skipped)
	}
	f.refused(p, ErrSecret)
	f.refused(office, ErrSecret)
	toc, err := f.x.Toc(t.Context(), f.src, "", "", 0)
	if err != nil || len(toc.Files) != 0 {
		t.Errorf("toc = %+v, %v", toc, err)
	}
	if err := filepath.Walk(f.state, func(p string, st os.FileInfo, err error) error { // no text is left behind
		if strings.HasSuffix(p, ".txt") {
			t.Errorf("%s is still there", p)
		}
		if st.Mode().Perm()&0o077 != 0 {
			t.Errorf("others can read %s", p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestScanThatFailsHidesTheFile(t *testing.T) {
	f := setup(t, func(c *Config) {
		scan := c.Scan
		c.Scan = func(ctx context.Context, name string, r io.ReaderAt, size int64) (string, bool, bool, error) {
			switch name {
			case "error.md":
				return "", false, false, errors.New("no")
			case "unsure.md", "unsure.docx":
				return "", false, true, nil
			}
			return scan(ctx, name, r, size)
		}
	})
	for _, n := range []string{"error.md", "unsure.md", "ok.md"} {
		f.write(n, "word\n")
	}
	f.write("unsure.docx", "PKword\n") // a picture in it cannot be searched; its text was
	f.refresh()
	f.want("word", "ok.md:1", "unsure.docx:1")
	f.refused(filepath.Join(f.dir, "error.md"), ErrNotChecked)
	f.refused(filepath.Join(f.dir, "unsure.md"), ErrNotChecked)
	if x := Open(f.state+"2", Config{}); x != nil { // nothing is configured
		if _, err := x.Refresh(t.Context(), f.src[0], nil); err != nil {
			t.Fatal(err)
		}
		if r, err := x.Search(t.Context(), f.src, Query{Text: "word"}); err != nil || len(r.Hits) != 0 {
			t.Errorf("without a scan: %+v, %v", r, err)
		}
	}
}

func TestOutsideAndLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights there")
	}
	f := setup(t)
	out := t.TempDir()
	secret := filepath.Join(out, "outside.md")
	if err := os.WriteFile(secret, []byte("foreign word\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.write("in.md", "own word\n")
	for from, to := range map[string]string{"link.md": secret, "folder": out, "loop": f.dir} {
		if err := os.Symlink(to, filepath.Join(f.dir, from)); err != nil {
			t.Fatal(err)
		}
	}
	f.refresh()
	if r := f.want("word", "in.md:1"); r.Skipped != 3 {
		t.Errorf("skipped = %d", r.Skipped)
	}
	for _, p := range []string{secret, filepath.Join(f.dir, "link.md"), filepath.Join(f.dir, "folder", "outside.md"), f.dir + "/../" + filepath.Base(out) + "/outside.md", "in.md", "", f.dir + "x"} {
		f.refused(p, ErrOutside)
		if p == "" {
			continue
		}
		if _, err := f.x.Search(t.Context(), f.src, Query{Text: "word", Path: p}); !errors.Is(err, ErrOutside) {
			t.Errorf("searching %s: %v", p, err)
		}
		if _, err := f.x.Toc(t.Context(), f.src, p, "", 0); !errors.Is(err, ErrOutside) {
			t.Errorf("contents of %s: %v", p, err)
		}
	}
	if err := f.read(filepath.Join(f.dir, "loop", "in.md")); err != nil { // it leads back into the source
		t.Error(err)
	}
	f.refused(filepath.Join(f.dir, "gone.md"), ErrNotFound)
	// The same index answers for one source only what that source has.
	if _, err := f.x.Read(t.Context(), []Source{{Path: out}}, ReadQuery{Path: filepath.Join(f.dir, "in.md")}); !errors.Is(err, ErrOutside) {
		t.Errorf("reading from another source: %v", err)
	}
}

// A path is exchanged for a link after it was indexed, as an attacker would do.
func TestExchangedPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights there")
	}
	f := setup(t)
	out := t.TempDir()
	at := time.Now().Add(-time.Hour)
	same := func(p string) {
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"sub/a.md", "b.md"} {
		same(f.write(rel, "own    word\n"))
	}
	if err := os.WriteFile(filepath.Join(out, "a.md"), []byte("foreignword\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	same(filepath.Join(out, "a.md"))
	f.refresh()
	f.want("word", "b.md:1", "sub/a.md:1")
	os.Rename(filepath.Join(f.dir, "sub"), filepath.Join(f.dir, "sub2"))
	os.Remove(filepath.Join(f.dir, "b.md"))
	if err := errors.Join(os.Symlink(out, filepath.Join(f.dir, "sub")), os.Symlink(filepath.Join(out, "a.md"), filepath.Join(f.dir, "b.md"))); err != nil {
		t.Fatal(err)
	}
	if r := f.search("word"); len(r.Hits) != 0 || r.Complete {
		t.Errorf("a link was followed: %+v", r)
	}
	f.refused(filepath.Join(f.dir, "b.md"), ErrOutside)
	f.refused(filepath.Join(f.dir, "sub", "a.md"), ErrOutside)

	// The same while many questions run: nothing foreign is ever returned.
	g := setup(t)
	p := g.write("x/a.md", "own    word\n")
	same(p)
	g.refresh()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		x, y := filepath.Join(g.dir, "x"), filepath.Join(g.dir, "y")
		for {
			select {
			case <-stop:
				return
			default:
			}
			os.Rename(x, y)
			os.Symlink(out, x)
			os.Remove(x)
			os.Rename(y, x)
		}
	}()
	for range 300 {
		if r, err := g.x.Search(t.Context(), g.src, Query{Text: "word"}); err == nil {
			for _, h := range r.Hits {
				if strings.Contains(h.Snippet, "foreign") {
					t.Fatal("a file outside was read")
				}
			}
		}
		if r, err := g.x.Read(t.Context(), g.src, ReadQuery{Path: p}); err == nil && strings.Contains(r.Text, "foreign") {
			t.Fatal("a file outside was read")
		}
	}
	close(stop)
	<-done
}

func TestSkipCountsAtOnce(t *testing.T) {
	f := setup(t)
	p := f.write("private/a.md", "word\n")
	f.refresh()
	f.want("word", "private/a.md:1")
	f.skip = func(rel string) bool { return rel == "private" } // the rule is new
	f.want("word")
	f.refused(p, ErrNotFound)
	f.refresh()
	f.want("word")
}

func TestDamagedCatalogue(t *testing.T) {
	f := setup(t)
	f.write("a.md", "word\n")
	f.refresh()
	files, _ := filepath.Glob(filepath.Join(f.state, "*", catalogName))
	if len(files) != 1 {
		t.Fatal(files)
	}
	good, _ := os.ReadFile(files[0])
	flipped := bytes.Clone(good)
	flipped[len(flipped)/2] ^= 0xff
	for name, b := range map[string][]byte{"cut": good[:len(good)/2], "empty": nil, "noise": []byte("noise"), "flipped": flipped} {
		if err := os.WriteFile(files[0], b, 0o600); err != nil {
			t.Fatal(err)
		}
		f.x = f.open()
		if r := f.search("word"); len(r.Hits) != 0 || r.Complete {
			t.Errorf("%s: a search without a catalogue is complete: %+v", name, r)
		}
		if st := f.refresh(); !st.Rebuilt || st.Read != 1 {
			t.Errorf("%s: %+v", name, st)
		}
		f.want("word", "a.md:1")
	}
}

func TestFilesWithoutText(t *testing.T) {
	f := setup(t)
	pdf := f.write("doc.pdf", "%PDF-1.7 word\n")
	f.write("pic.png", "\x89PNG word\n")
	f.write("wrong.txt", "%PDF-1.7 word\n")
	f.write("binary.md", "word\x00\x01\n")
	f.write("broken.docx", "word\n")
	f.write("a.md", "word\n")
	f.refresh()
	if r := f.want("word", "a.md:1"); r.NotSearchable != 5 {
		t.Errorf("not searchable = %d", r.NotSearchable)
	}
	f.refused(pdf, ErrNotSearchable)
	toc, err := f.x.Toc(t.Context(), f.src, "", "", 0)
	if err != nil || len(toc.Files) != 6 || !toc.Complete {
		t.Fatalf("toc = %+v, %v", toc, err)
	}
	for _, file := range toc.Files {
		if want := filepath.Base(file.Path) == "a.md"; file.Searchable != want || file.Size == 0 {
			t.Errorf("%+v", file)
		}
	}
}

func TestUTF16AndHide(t *testing.T) {
	f := setup(t)
	b := []byte{0xFF, 0xFE}
	for _, r := range "Khách hàng hide-me\n" {
		b = append(b, byte(r), byte(r>>8))
	}
	p := f.write("wide.txt", string(b))
	f.refresh()
	r := f.want("khách", "wide.txt:1")
	out, err := f.x.Read(t.Context(), f.src, ReadQuery{Path: p})
	if err != nil || out.Text != "Khách hàng [hidden]" || !strings.Contains(r.Hits[0].Snippet, "[hidden]") {
		t.Errorf("read %+v, %v; hit %+v", out, err, r.Hits)
	}
}

// Pages that end after every step must give what one page gives.
func TestPagesLoseNothing(t *testing.T) {
	f := setup(t)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 40 {
		var b strings.Builder
		for range 1 + rng.IntN(8) {
			b.WriteString([]string{"alpha\n", "beta\n", "alpha beta\n", "other\n"}[rng.IntN(4)])
		}
		f.write(fmt.Sprintf("%d/%02d.md", i%3, i), b.String())
	}
	f.write("1/long.md", strings.Repeat("filler line\n", 400_000)+"alpha\n"+strings.Repeat("filler line\n", 5_000)+"beta alpha\n")
	f.write("2/one.json", strings.Repeat("x", 5<<20)+" alpha "+strings.Repeat("y", 1<<20)+" beta")
	f.refresh()
	collect := func(limit int, budget time.Duration) (out []Hit, pages int) {
		f.x.budget = budget
		q := Query{Text: "alpha beta", Limit: limit}
		for {
			r, err := f.x.Search(t.Context(), f.src, q)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Hits) > limit {
				t.Fatalf("%d hits, limit %d", len(r.Hits), limit)
			}
			out = append(out, r.Hits...)
			if pages++; pages > 2000 {
				t.Fatal("it does not end")
			}
			if r.Next == "" {
				if !r.Complete {
					t.Error("the last page is not complete")
				}
				return out, pages
			}
			if r.Complete {
				t.Error("a page with more after it is complete")
			}
			q.Cursor = r.Next
		}
	}
	all, _ := collect(50, time.Minute)
	if len(all) < 25 {
		t.Fatalf("only %d hits", len(all))
	}
	for _, limit := range []int{5} {
		if got, _ := collect(limit, time.Minute); !slices.Equal(got, all) {
			t.Errorf("limit %d: %d hits, want %d", limit, len(got), len(all))
		}
	}
	got, pages := collect(50, 1) // no time at all: each page is one step
	if !slices.Equal(got, all) || pages < 40 {
		t.Errorf("without time: %d hits on %d pages, want %d", len(got), pages, len(all))
	}
	// Files that come and go between pages take nothing from the others.
	f.x.budget = time.Minute
	first, err := f.x.Search(t.Context(), f.src, Query{Text: "alpha beta", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	f.write("0/000.md", "alpha beta\n")
	f.refresh()
	rest, err := f.x.Search(t.Context(), f.src, Query{Text: "alpha beta", Cursor: first.Next, Limit: 50})
	if err != nil || rest.Hits[0] != all[1] {
		t.Errorf("after a change: %+v, %v; want %+v", rest, err, all[1])
	}
	for _, c := range []string{"!", "e30", encodeCursor(searchCursor{ID: "x"})} {
		if _, err := f.x.Search(t.Context(), f.src, Query{Text: "alpha beta", Cursor: c}); !errors.Is(err, ErrCursor) {
			t.Errorf("cursor %q: %v", c, err)
		}
	}
	if _, err := f.x.Search(t.Context(), f.src, Query{Text: "alpha", Cursor: first.Next}); !errors.Is(err, ErrCursor) {
		t.Errorf("the cursor of another question: %v", err)
	}
}

func TestReadByLines(t *testing.T) {
	f := setup(t)
	var b strings.Builder
	for i := range 700_000 {
		fmt.Fprintf(&b, "dòng %d\n", i+1)
	}
	p := f.write("big.txt", b.String())
	long := strings.Repeat("đường ", 3_000_000)
	one := f.write("one.json", "first\n"+long+"\nlast")
	empty := f.write("empty.md", "")
	f.refresh()
	r, err := f.x.Read(t.Context(), f.src, ReadQuery{Path: p, FromLine: 654_321, Lines: 2})
	if err != nil || r.Text != "dòng 654321\ndòng 654322" || r.NextLine != 654_323 || r.TotalLines != 700_000 {
		t.Fatalf("%+v, %v", r, err)
	}
	if r, err = f.x.Read(t.Context(), f.src, ReadQuery{Path: p, FromLine: 700_000}); err != nil || r.Text != "dòng 700000" || r.NextLine != 0 {
		t.Fatalf("%+v, %v", r, err)
	}
	for _, q := range []ReadQuery{{Path: p, FromLine: 700_001}, {Path: p, FromLine: 1, FromOffset: 100}, {Path: one, FromLine: 2, FromOffset: 1 << 40}} {
		if _, err := f.x.Read(t.Context(), f.src, q); !errors.Is(err, ErrRange) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if r, err = f.x.Read(t.Context(), f.src, ReadQuery{Path: empty}); err != nil || r.Text != "" || r.NextLine != 0 {
		t.Fatalf("%+v, %v", r, err)
	}
	// The whole of a long line, piece by piece.
	var got strings.Builder
	q := ReadQuery{Path: one, FromLine: 2}
	for q.FromLine == 2 {
		if r, err = f.x.Read(t.Context(), f.src, q); err != nil {
			t.Fatal(err)
		}
		if n := len([]rune(r.Text)); n > maxChars {
			t.Fatalf("%d characters", n)
		}
		got.WriteString(r.Text)
		q.FromLine, q.FromOffset = r.NextLine, r.NextOffset
	}
	if s := strings.TrimSuffix(got.String(), "\nlast"); s != long {
		t.Errorf("%d bytes, want %d", len(s), len(long))
	}
	h := f.search("last").Hits
	if len(h) != 1 || h[0].Line != 3 {
		t.Errorf("%+v", h)
	}
}

func TestToc(t *testing.T) {
	f := setup(t)
	var b strings.Builder
	for i := range 1200 {
		fmt.Fprintf(&b, "## Part %d\n```\n# no heading\n```\ntext%d\n", i+1, i+1)
	}
	p := f.write("many.md", b.String())
	f.write("rst.rst", "Title\n=====\n\nSub\n---\n")
	f.write("none.csv", "# a,b\n")
	f.refresh()
	r, err := f.x.Toc(t.Context(), f.src, "", "", 0)
	if err != nil || len(r.Files) != 3 || r.Files[0].Title != "Part 1" || r.Files[0].HeadingsTotal != 1200 || len(r.Files[1].Headings) != 0 || len(r.Files[2].Headings) != 2 {
		t.Fatalf("%+v, %v", r, err)
	}
	for _, budget := range []time.Duration{time.Minute, 1} {
		f.x.budget = budget
		cursor, n := "", 0
		for {
			r, err := f.x.Toc(t.Context(), f.src, p, cursor, 77)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range r.Files[0].Headings {
				n++
				if h.Text != fmt.Sprintf("Part %d", n) || h.Line != int64(5*n-4) {
					t.Fatalf("heading %d: %+v", n, h)
				}
			}
			if cursor = r.Next; cursor == "" {
				break
			}
		}
		if n != 1200 {
			t.Errorf("%d headings", n)
		}
	}
	f.x.budget = time.Minute
	if h := f.search("text1100").Hits; len(h) != 1 || h[0].Heading != "Part 1100" {
		t.Errorf("%+v", h)
	}
	cursor, names := "", []string{}
	for {
		r, err := f.x.Toc(t.Context(), f.src, f.dir, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range r.Files {
			names = append(names, filepath.Base(x.Path))
		}
		if cursor = r.Next; cursor == "" {
			break
		}
	}
	if !slices.Equal(names, []string{"many.md", "none.csv", "rst.rst"}) {
		t.Errorf("%v", names)
	}
}

func TestSourcesInsideEachOther(t *testing.T) {
	f := setup(t)
	f.write("sub/a.md", "word\n")
	f.write("b.md", "word\n")
	f.src = []Source{{Path: filepath.Join(f.dir, "b.md")}, {Path: f.dir}, {Path: filepath.Join(f.dir, "sub")}, {Path: filepath.Join(f.dir, "gone")}}
	for _, s := range f.src[:3] {
		if _, err := f.x.Refresh(t.Context(), s, nil); err != nil {
			t.Fatal(err)
		}
	}
	r := f.search("word")
	if got := f.names(r); !slices.Equal(got, []string{"b.md:1", "sub/a.md:1"}) || len(r.Unavailable) != 1 || r.Complete {
		t.Errorf("%v %+v", got, r)
	}
}

func TestManyAtOnce(t *testing.T) {
	f := setup(t)
	for i := range 3000 {
		f.write(fmt.Sprintf("%02d/%04d.md", i%50, i), fmt.Sprintf("# File %d\n\ncommon number%d\n", i, i))
	}
	var work sync.WaitGroup
	for i := range 8 {
		work.Go(func() {
			if _, err := f.x.Refresh(t.Context(), f.src[0], func(done, total int) {
				if done > total {
					t.Errorf("%d of %d", done, total)
				}
			}); err != nil {
				t.Error(err)
			}
			if r, err := f.x.Search(t.Context(), f.src, Query{Text: fmt.Sprintf("number%d", 1000+i)}); err != nil || len(r.Hits) != 1 || !r.Complete {
				t.Errorf("%+v, %v", r, err)
			}
		})
	}
	work.Wait()
	for name, n := range f.scans {
		if n != 1 {
			t.Fatalf("%s was read %d times", name, n)
		}
	}
	seen, q := map[string]bool{}, Query{Text: "common", Limit: 50}
	for {
		r, err := f.x.Search(t.Context(), f.src, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range r.Hits {
			if seen[h.Path] {
				t.Fatalf("%s twice", h.Path)
			}
			seen[h.Path] = true
		}
		if q.Cursor = r.Next; q.Cursor == "" {
			break
		}
	}
	if len(seen) != 3000 {
		t.Errorf("%d files found", len(seen))
	}
}

func TestStoppedRefreshGoesOn(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := setup(t, func(c *Config) {
		scan := c.Scan
		c.Scan = func(ctx context.Context, name string, r io.ReaderAt, size int64) (string, bool, bool, error) {
			if name == "150.md" {
				cancel()
				<-ctx.Done()
				return "", false, false, ctx.Err()
			}
			return scan(ctx, name, r, size)
		}
	})
	for i := range 300 {
		f.write(fmt.Sprintf("%03d.md", i), "word\n")
	}
	if _, err := f.x.Refresh(ctx, f.src[0], nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if r := f.search("word"); r.Complete || r.Indexing.Done >= 300 || r.Indexing.Total != 300 {
		t.Errorf("%+v", r.Indexing)
	}
	f.x = f.open()
	if st := f.refresh(); st.Read == 0 || st.Read > 200 {
		t.Errorf("what was done is lost: %+v", st)
	}
}

func TestPrune(t *testing.T) {
	f := setup(t)
	f.write("a.md", "word\n")
	f.refresh()
	if err := f.x.Prune(time.Hour); err != nil {
		t.Fatal(err)
	}
	f.want("word", "a.md:1")
	if err := f.x.Prune(-time.Hour); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.ReadDir(f.state); len(l) != 0 {
		t.Errorf("%v", l)
	}
	if r := f.search("word"); r.Complete {
		t.Error("complete without a catalogue")
	}
}

func FuzzFold(f *testing.F) {
	f.Add("Khách HÀNG Đà\nNẵng", 3)
	f.Add("a\u0302\u0323b", 1)
	f.Fuzz(func(t *testing.T, s string, at int) {
		for _, form := range []*folding{exactForm(), plainForm()} {
			b := form.fold(nil, []byte(s))
			if strings.Count(string(b), "\n") != strings.Count(s, "\n") {
				t.Fatalf("lines of %q changed", s)
			}
			if again := form.fold(nil, b); !bytes.Equal(again, b) && norm.NFC.IsNormalString(s) && form.plain {
				t.Fatalf("%q folds to %q and then to %q", s, b, again)
			}
			if len(b) > 0 {
				if o := form.origin([]byte(s), max(0, at)%len(b)); o < 0 || o > len(s) {
					t.Fatalf("place %d in %q", o, s)
				}
			}
		}
	})
}
