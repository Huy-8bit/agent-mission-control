package knowledge

import (
	"bytes"
	gocontext "context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/disk"
)

// lines gives a text of size bytes in which no line comes twice, so that it packs like a
// real one.
type lines struct {
	n, size int64
	i       int
	left    []byte
}

func (l *lines) Read(p []byte) (n int, err error) {
	if l.n >= l.size {
		return 0, io.EOF
	}
	for n < len(p) && l.n < l.size {
		if len(l.left) == 0 {
			l.i++
			l.left = fmt.Appendf(l.left[:0], "%d. Bước %x của quy trình: the order %d goes to the next step, không có gì khác.\n", l.i, uint32(l.i)*2654435761, l.i*7919)
		}
		c := copy(p[n:], l.left[:min(int64(len(l.left)), l.size-l.n)])
		n, l.n, l.left = n+c, l.n+int64(c), l.left[c:]
	}
	return n, nil
}

// peak follows the memory that this program uses while f runs.
func peak(f func()) uint64 {
	var most atomic.Uint64
	stop, done := make(chan bool), make(chan bool)
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			if runtime.ReadMemStats(&m); m.HeapInuse+m.StackInuse > most.Load() {
				most.Store(m.HeapInuse + m.StackInuse)
			}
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
	return most.Load()
}

func inFile(t *testing.T, name string, write func(io.Writer) error) (*os.File, int64) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if err := write(f); err != nil {
		t.Fatal(err)
	}
	size, _ := f.Seek(0, io.SeekEnd)
	return f, size
}

// roundTrip packs one large file and many small ones, opens the package, keeps it and makes a
// change of it.
func roundTrip(t *testing.T, size int64, files int) {
	m := Manifest{ExportedAt: time.Now(), Sources: []ManifestSource{{Key: "s1", Kind: KindDirectory, Scope: "workspace", Source: Source{Path: "docs"}}}}
	m.Sources[0].Files = append(m.Sources[0].Files, Doc{Path: "large.txt"})
	for i := range files {
		m.Sources[0].Files = append(m.Sources[0].Files, Doc{Path: fmt.Sprintf("tệp/%03d/%d.md", i/1000, i)})
	}
	step := func(name string, begin time.Time) {
		t.Logf("%s: %v", name, time.Since(begin).Round(10*time.Millisecond))
	}
	begin := time.Now()
	zip, n := inFile(t, "a.zip", func(w io.Writer) error {
		return WriteZip(w, m, func(_ int, p string) (io.ReadCloser, error) {
			if p == "large.txt" {
				return io.NopCloser(&lines{size: size}), nil
			}
			return io.NopCloser(strings.NewReader("# " + p + "\nshort\n")), nil
		})
	})
	step("packed", begin)
	clear(scans.m) // the next one is another program
	begin = time.Now()
	var seen atomic.Int64
	p, err := OpenZip(t.Context(), zip, n, &Work{Progress: func(_ int, b int64) { seen.Store(b) }})
	if err != nil {
		t.Fatal(err)
	}
	step("opened", begin)
	if len(p.Files) != files+1 || len(p.Excluded) != 0 || p.Files[0].Bytes != size || seen.Load() < size {
		t.Fatalf("%d files, %v, %d bytes, %d seen", len(p.Files), p.Excluded, p.Files[0].Bytes, seen.Load())
	}
	begin = time.Now()
	kept, n := inFile(t, "kept", func(w io.Writer) error { return p.Keep(t.Context(), w) })
	if p, err = OpenKept(kept, n); err != nil || len(p.Files) != files+1 {
		t.Fatal(err)
	}
	step("kept", begin)
	begin = time.Now()
	c := Change{ID: uuid.New(), Folder: "/kb"}
	for _, f := range p.Files {
		c.Writes = append(c.Writes, Write{Path: f.Doc.Path, Open: f.Open, Bytes: f.Bytes, SHA256: f.SHA256})
	}
	change, n := inFile(t, "change", func(w io.Writer) error { return WriteChange(w, c) })
	step("change packed", begin)
	clear(scans.m)
	begin = time.Now()
	got, err := OpenChange(t.Context(), change, n, nil)
	if err != nil || len(got.Writes) != files+1 {
		t.Fatal(err)
	}
	step("change opened", begin)
	for _, i := range []int{0, files} {
		r, err := got.Writes[i].Reader()
		if err != nil {
			t.Fatal(err)
		}
		s := newSummer()
		if _, err := io.Copy(s, r); err != nil || s.n != got.Writes[i].Size() || s.sum() != got.Writes[i].Hash() {
			t.Errorf("%s: %d bytes, %v", got.Writes[i].Path, s.n, err)
		}
		r.Close()
	}
}

func TestLargePackage(t *testing.T) {
	roundTrip(t, 3*scanWindow+1<<20, 300)
}

func TestManyFiles(t *testing.T) {
	roundTrip(t, 100, 3000)
}

// needLarge skips a test that takes minutes and much of the disk.
func needLarge(t *testing.T, bytes int64) {
	t.Helper()
	if os.Getenv("AMC_TEST_LARGE") != "1" {
		t.Skip("set AMC_TEST_LARGE=1")
	}
	if err := (disk.Space{Dir: t.TempDir()}).Need(bytes); err != nil {
		t.Skip(err)
	}
}

// More than 4 GB, so that the zip needs the format for large files.
func TestLargePackageForReal(t *testing.T) {
	const size = 9 << 29
	needLarge(t, 4*size)
	if n := peak(func() { roundTrip(t, size, 10) }); n > 500<<20 {
		t.Errorf("it took %d MB of memory", n>>20)
	} else {
		t.Logf("at most %d MB of memory", n>>20)
	}
}

func TestManyFilesForReal(t *testing.T) {
	needLarge(t, 1<<30)
	if n := peak(func() { roundTrip(t, 100, 50_000) }); n > 500<<20 {
		t.Errorf("it took %d MB of memory", n>>20)
	} else {
		t.Logf("at most %d MB of memory", n>>20)
	}
}

// A file that packs very well must not look like harm to whoever opens the package.
func TestGentlePacking(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]string{"one line": strings.Repeat("the same line\n", 1<<20), "zeros after text": strings.Repeat("a b c d e f\n", 10) + strings.Repeat("0", 20<<20), "short": "x", "empty": ""} {
		m, open := sample(map[string]string{"a.md": s})
		var b bytes.Buffer
		if err := WriteZip(&b, m, open); err != nil {
			t.Fatal(err)
		}
		p, err := ReadZip(b.Bytes())
		if err != nil || len(p.Files) != 1 || string(p.Files[0].Data) != s {
			t.Errorf("%s: %v", name, err)
		}
		if len(s) > 1<<20 && b.Len() > len(s)/20 {
			t.Errorf("%s: %d bytes became %d", name, len(s), b.Len())
		}
	}
}

func TestEachStops(t *testing.T) {
	t.Parallel()
	broken := errors.New("broken")
	var n atomic.Int64
	err := Each(t.Context(), 1000, func(int) int64 { return 1 }, func(_ gocontext.Context, i int) error {
		if n.Add(1); i == 5 {
			return broken
		}
		return nil
	})
	if !errors.Is(err, broken) || n.Load() > 100 {
		t.Errorf("%v after %d", err, n.Load())
	}
	ctx, stop := gocontext.WithCancel(t.Context())
	stop()
	if err := Each(ctx, 5, func(int) int64 { return 1 }, func(gocontext.Context, int) error { return nil }); !errors.Is(err, gocontext.Canceled) {
		t.Errorf("%v", err)
	}
	if err := Each(t.Context(), 0, nil, nil); err != nil {
		t.Errorf("%v", err)
	}
}
