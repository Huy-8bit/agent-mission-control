package knowledge

import (
	"archive/zip"
	"bytes"
	gocontext "context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"missioncontrol/internal/disk"
)

// largeOffice is a document that is too large to be held in memory while it is searched.
func largeOffice(t testing.TB, more string) []byte {
	noise := make([]byte, 9<<20)
	state := uint32(1)
	for i := range noise {
		state = state*1664525 + 1013904223
		noise[i] = byte(state >> 24)
	}
	return officeFile(t, "word/document.xml", wordText("hello "+more), "word/media/image1.png", string(noise))
}

// The image of the server has no folder for temporary files of the system.
func TestLargeOfficeWithoutSystemTemp(t *testing.T) {
	data := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(data, "missing"))
	b, bad := largeOffice(t, ""), largeOffice(t, "Password: Abc@12345")
	stream := func(b []byte) io.Reader { return struct{ io.Reader }{bytes.NewReader(b)} }
	if _, _, _, err := ScanReader(t.Context(), "a.docx", stream(b), 0); err == nil && runtime.GOOS != "windows" {
		t.Error("the test proves nothing")
	}
	dir := filepath.Join(data, "tmp")
	if err := disk.UseTemp(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.UseTemp("") })
	if _, bad, un, err := ScanReader(t.Context(), "a.docx", stream(b), 0); bad || !un || err != nil {
		t.Errorf("%v %v %v", bad, un, err)
	}
	if _, bad, _, err := ScanReader(t.Context(), "a.docx", stream(bad), 0); !bad || err != nil {
		t.Errorf("a secret: %v %v", bad, err)
	}
	p, err := ReadZip(pack(t, nil, "docs/a.docx", string(b), "docs/b.docx", string(bad), "docs/c.md", "# C"))
	if err != nil || len(p.Files) != 2 || len(p.Excluded) != 1 {
		t.Errorf("%+v %v", p, err)
	}
	if l, _ := os.ReadDir(dir); len(l) != 0 {
		t.Errorf("left behind: %v", l)
	}
}

func TestManyExcluded(t *testing.T) {
	t.Parallel()
	m, open := sample(map[string]string{"a.md": "# A"})
	for i := range 120_000 {
		m.Excluded = append(m.Excluded, Excluded{Path: fmt.Sprintf("docs/a folder with a long name/%040d/program.exe", i), Reason: ReasonType, Detail: "x"})
	}
	var b bytes.Buffer
	if err := WriteZip(&b, m, open); err != nil {
		t.Fatal(err)
	}
	p, err := ReadZip(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if l := p.Manifest.Excluded; len(l) != 120_000 || l[119_999] != m.Excluded[119_999] || p.Manifest.ExcludedMore != 0 || len(p.Files) != 1 {
		t.Errorf("%d rows, %d more, %d files", len(l), p.Manifest.ExcludedMore, len(p.Files))
	}
}

// What has no room in the manifest is counted, by the writer as well as after it.
func TestExcludedWithoutRoom(t *testing.T) {
	rows, size := maxRows, maxRowBytes
	t.Cleanup(func() { maxRows, maxRowBytes = rows, size })
	m, open := sample(map[string]string{"a.md": "# A"})
	for i := range 100 {
		m.Excluded = append(m.Excluded, Excluded{Path: fmt.Sprint("p", i), Reason: ReasonType})
	}
	for _, x := range []struct {
		rows  int
		bytes int64
	}{{10, size}, {rows, 1000}} {
		maxRows, maxRowBytes = x.rows, x.bytes
		m.ExcludedMore = 7
		var b bytes.Buffer
		if err := WriteZip(&b, m, open); err != nil {
			t.Fatal(err)
		}
		p, err := ReadZip(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if n := len(p.Manifest.Excluded); n == 0 || n == 100 || n+p.Manifest.ExcludedMore != 107 {
			t.Errorf("%d rows and %d more", n, p.Manifest.ExcludedMore)
		}
	}
	// One that names more than a writer would is refused.
	maxRows = rows
	var b bytes.Buffer
	if err := WriteZip(&b, Manifest{Sources: m.Sources, Excluded: m.Excluded}, open); err != nil {
		t.Fatal(err)
	}
	maxRows = 5
	if _, err := ReadZip(b.Bytes()); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("too many rows: %v", err)
	}
}

func TestManifestForms(t *testing.T) {
	t.Parallel()
	head := `{"format":"` + Format + `","version":1,`
	for name, x := range map[string]struct {
		s          string
		ours, fail bool
	}{
		"null lists":      {head + `"sources":null,"excluded":null}`, true, false},
		"format at last":  {`{"later":{"a":[1]},"sources":[],"excluded":[{"path":"x","reason":"type"}],"version":1,"format":"` + Format + `"}`, true, false},
		"cut":             {head + `"sources":[`, false, true},
		"more after it":   {head + `"sources":[]} {}`, false, true},
		"rows of a kind":  {head + `"excluded":{"a":1}}`, false, true},
		"of a web app":    {`{"name":"x","version":"2.1"}`, false, false},
		"a list":          {`[1,2]`, false, false},
		"no JSON":         {`hello`, false, false},
		"another number":  {`{"format":5}`, false, false},
		"another program": {`{"format":"other"}`, false, true},
		"large and other": {`{"a":"` + strings.Repeat("x y ", 3<<20) + `"}`, false, false},
	} {
		p, err := ReadZip(pack(t, func(h *zip.FileHeader) { h.Method = zip.Store }, "manifest.json", x.s))
		if (err != nil) != x.fail || err == nil && (p.Manifest != nil) != x.ours {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
}

// One file that changes during a long export does not stop it, and nothing that was not
// searched gets out.
func TestFilesThatChangeWhilePacked(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a line of text that nobody changed\n", 100_000)
	was := map[string]string{"same.md": "# Same", "new.md": "# Old", "words.md": "clean " + t.Name(), "gone.md": "# Gone", "broken.md": "# Broken", "large.md": long}
	m := Manifest{Sources: []ManifestSource{{Key: "s1", Kind: KindDirectory, Scope: "workspace", Source: Source{Path: "docs"}}, {Key: "s2", Kind: KindFile, Scope: "workspace", Source: Source{Path: "one.md"}}}}
	for _, p := range []string{"broken.md", "gone.md", "large.md", "new.md", "same.md", "words.md"} {
		x, err := Inspect(t.Context(), p, strings.NewReader(was[p]), int64(len(was[p])), nil)
		if err != nil {
			t.Fatal(err)
		}
		m.Sources[0].Files = append(m.Sources[0].Files, x.Doc)
	}
	m.Sources[1].Files = []Doc{{Path: "one.md", SHA256: Hash([]byte("before"))}}
	now := map[string]string{"same.md": was["same.md"], "new.md": "# New", "words.md": "token " + fakeGH, "large.md": long[:len(long)-5] + "AFTER", "one.md": "after"}
	open := func(_ int, p string) (io.ReadCloser, error) {
		switch p {
		case "gone.md":
			return nil, os.ErrNotExist
		case "broken.md":
			return io.NopCloser(io.MultiReader(strings.NewReader("# Bro"), errReader{})), nil
		}
		return io.NopCloser(strings.NewReader(now[p])), nil
	}
	if err := WriteZip(io.Discard, m, open); err == nil {
		t.Error("nobody was told")
	}
	left := map[string]Excluded{}
	var b bytes.Buffer
	if err := WriteZipTo(t.Context(), &b, m, open, &Work{Left: func(i int, d Doc, why Excluded) { left[why.Path] = why }}); err != nil {
		t.Fatal(err)
	}
	p, err := ReadZip(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Files) != 1 || string(p.Files[0].Data) != "# Same" || len(p.Manifest.Sources[0].Files) != 1 || len(p.Manifest.Sources[1].Files) != 0 || len(p.Manifest.Excluded) != 6 {
		t.Errorf("%d files, %+v", len(p.Files), p.Manifest)
	}
	for path, why := range map[string]string{"docs/new.md": ReasonUnreadable, "docs/words.md": ReasonUnreadable, "docs/gone.md": ReasonUnreadable, "docs/broken.md": ReasonUnreadable, "docs/large.md": ReasonUnreadable, "one.md": ReasonUnreadable} {
		if x := left[path]; x.Reason != why || strings.Contains(x.Detail, "ghp_") {
			t.Errorf("%s: %+v, want %s", path, x, why)
		}
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil || len(z.File) != 2 {
		t.Errorf("%d entries, %v", len(z.File), err)
	}

	// A stop or a full disk is not the fault of a file.
	ctx, stop := gocontext.WithCancel(t.Context())
	stop()
	if err := WriteZipTo(ctx, io.Discard, m, open, &Work{Left: func(int, Doc, Excluded) {}}); !errors.Is(err, gocontext.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("broken") }

// Files of every size, also those that wait on the disk, come out as they went in.
func TestPackedWhole(t *testing.T) {
	t.Parallel()
	for _, size := range []int64{0, 10, asideMem, 7 << 20} {
		var text bytes.Buffer
		if _, err := io.Copy(&text, &lines{size: size}); err != nil {
			t.Fatal(err)
		}
		m, _ := sample(map[string]string{"sub/tệp.txt": ""})
		m.Sources[0].Files[0].SHA256 = Hash(text.Bytes())
		var b bytes.Buffer
		if err := WriteZipTo(t.Context(), &b, m, func(int, string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(text.Bytes())), nil },
			&Work{Left: func(_ int, _ Doc, why Excluded) { t.Error(why) }}); err != nil {
			t.Fatal(err)
		}
		if p, err := ReadZip(b.Bytes()); err != nil || len(p.Files) != 1 || !bytes.Equal(p.Files[0].Data, text.Bytes()) {
			t.Errorf("%d bytes: %v", size, err)
		}
	}
}
