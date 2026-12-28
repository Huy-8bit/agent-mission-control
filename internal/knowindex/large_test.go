//go:build !windows

package knowindex

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// These need several gigabytes of disk and some minutes: AMC_TEST_LARGE=1.
func large(t *testing.T, need uint64) *fixture {
	if os.Getenv("AMC_TEST_LARGE") != "1" {
		t.Skip("set AMC_TEST_LARGE=1")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(os.TempDir(), &st); err != nil {
		t.Fatal(err)
	}
	if free := st.Bavail * uint64(st.Bsize); free < need+10<<30 {
		t.Skipf("only %d MB are free", free>>20)
	}
	return setup(t)
}

// measure runs f and fails if the heap grew above most.
func measure(t *testing.T, what string, most uint64, f func()) {
	t.Helper()
	runtime.GC()
	var peak atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			peak.Store(max(peak.Load(), m.HeapInuse))
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	start := time.Now()
	f()
	took := time.Since(start)
	close(stop)
	<-done
	var u syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	rss := int64(u.Maxrss)
	if runtime.GOOS != "darwin" { // kilobytes there
		rss <<= 10
	}
	t.Logf("%-32s %8s, heap at most %d MB, process so far at most %d MB", what, took.Round(time.Millisecond), peak.Load()>>20, rss>>20)
	if peak.Load() > most {
		t.Errorf("%s took %d MB of memory", what, peak.Load()>>20)
	}
}

func (f *fixture) stream(rel string, fill func(w *bufio.Writer)) string {
	f.t.Helper()
	p := filepath.Join(f.dir, rel)
	out, err := os.Create(p)
	if err != nil {
		f.t.Fatal(err)
	}
	w := bufio.NewWriterSize(out, 1<<20)
	fill(w)
	if err := w.Flush(); err != nil {
		f.t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// all follows every page and returns the hits and the pages.
func (f *fixture) all(text string) (hits []Hit, pages int) {
	f.t.Helper()
	f.x.budget = 15 * time.Second
	q := Query{Text: text, Limit: 50}
	for {
		r, err := f.x.Search(context.Background(), f.src, q)
		if err != nil {
			f.t.Fatal(err)
		}
		hits, pages = append(hits, r.Hits...), pages+1
		if q.Cursor = r.Next; q.Cursor == "" {
			if !r.Complete {
				f.t.Error("not complete")
			}
			return hits, pages
		}
	}
}

func TestLargeFile(t *testing.T) {
	f := large(t, 3<<30)
	size, line := int64(3)<<30, 0
	p := f.stream("big.md", func(w *bufio.Writer) {
		body := strings.Repeat("Khách hàng thanh toán khoản vay đúng hạn theo hợp đồng tín dụng.\n", 40)
		for n := int64(0); n < size; line += 42 {
			h := fmt.Sprintf("## Mục %d\n\n", line)
			w.WriteString(h)
			w.WriteString(body)
			n += int64(len(h) + len(body))
		}
		w.WriteString("cuối cùng: mốc-đặc-biệt\n")
		line++
	})
	measure(t, "index 3 GB", 500<<20, func() { f.refresh() })
	measure(t, "refresh without a change", 500<<20, func() { f.refresh() })
	measure(t, "search, a word at the end", 500<<20, func() {
		h, pages := f.all("mốc-đặc-biệt")
		if len(h) != 1 || h[0].Line != int64(line) || !strings.HasPrefix(h[0].Heading, "Mục ") {
			t.Errorf("%+v", h)
		}
		t.Logf("%d pages", pages)
	})
	measure(t, "search, a word that is not there", 500<<20, func() {
		if h, _ := f.all("khongcotunay"); len(h) != 0 {
			t.Errorf("%+v", h)
		}
	})
	measure(t, "read lines near the end", 500<<20, func() {
		r, err := f.x.Read(t.Context(), f.src, ReadQuery{Path: p, FromLine: int64(line)})
		if err != nil || r.Text != "cuối cùng: mốc-đặc-biệt" {
			t.Errorf("%+v, %v", r, err)
		}
	})
}

func TestLargeLine(t *testing.T) {
	f := large(t, 1<<30)
	f.stream("line.json", func(w *bufio.Writer) {
		s := strings.Repeat(`{"tên":"khách hàng","số":1},`, 1000)
		for n := 0; n < 1<<30; n += len(s) {
			w.WriteString(s)
		}
		w.WriteString("dấu-cuối")
	})
	measure(t, "index a line of 1 GB", 500<<20, func() { f.refresh() })
	measure(t, "search in it", 500<<20, func() {
		h, _ := f.all("dấu-cuối")
		if len(h) != 1 || h[0].Offset < 1<<30-1<<20 || h[0].Line != 1 {
			t.Fatalf("%+v", h)
		}
		r, err := f.x.Read(t.Context(), f.src, ReadQuery{Path: h[0].Path, FromLine: 1, FromOffset: h[0].Offset})
		if err != nil || !strings.HasSuffix(r.Text, "dấu-cuối") {
			t.Errorf("%v", err)
		}
	})
}

func TestLargeNumber(t *testing.T) {
	const n = 50_000
	f := large(t, 1<<30)
	for i := range n {
		f.write(fmt.Sprintf("%03d/%05d.md", i%500, i), fmt.Sprintf("# Tài liệu %d\n\nnội dung chung số%05d\n", i, i))
	}
	measure(t, "index 50,000 files", 500<<20, func() { f.refresh() })
	measure(t, "refresh without a change", 500<<20, func() { f.refresh() })
	f.write("007/00007.md", "khác\n")
	measure(t, "refresh with one change", 500<<20, func() {
		if st := f.refresh(); st.Read != 1 {
			t.Errorf("%+v", st)
		}
	})
	measure(t, "search for one file", 500<<20, func() {
		if h, _ := f.all("số49999"); len(h) != 1 {
			t.Errorf("%+v", h)
		}
	})
	measure(t, "search on 1,000 pages", 500<<20, func() {
		h, pages := f.all("nội dung chung")
		seen := map[string]bool{}
		for _, x := range h {
			seen[x.Path] = true
		}
		if len(h) != n-1 || len(seen) != n-1 {
			t.Errorf("%d hits, %d files", len(h), len(seen))
		}
		t.Logf("%d pages", pages)
	})
	measure(t, "table of contents", 500<<20, func() {
		cursor, files := "", 0
		for {
			r, err := f.x.Toc(t.Context(), f.src, "", cursor, 500)
			if err != nil {
				t.Fatal(err)
			}
			files += len(r.Files)
			if cursor = r.Next; cursor == "" {
				break
			}
		}
		if files != n {
			t.Errorf("%d files", files)
		}
	})
}
