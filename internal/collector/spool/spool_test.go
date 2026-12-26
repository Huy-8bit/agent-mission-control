package spool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T, dir string, limit int64) *Spool {
	t.Helper()
	s, err := Open(dir, limit)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func item(i int) []byte { return fmt.Appendf(nil, `{"n":%d}`, i) }

func add(t *testing.T, s *Spool, from, to int) {
	t.Helper()
	for i := from; i < to; i++ {
		if err := s.Append(item(i)); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, s *Spool, n int) Batch {
	t.Helper()
	b, err := s.Read(n, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func expect(t *testing.T, b Batch, from, to int) {
	t.Helper()
	if len(b.Lines) != to-from {
		t.Fatalf("got %d lines, want %d", len(b.Lines), to-from)
	}
	for i, l := range b.Lines {
		if string(l) != string(item(from+i)) {
			t.Fatalf("line %d is %s", i, l)
		}
	}
}

func TestCrash(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir, 1<<20)
	add(t, s, 0, 10)
	b := read(t, s, 4)
	expect(t, b, 0, 4)
	if err := s.Ack(b.Ends[3], 4); err != nil {
		t.Fatal(err)
	}
	// No Close: the process was killed, and its last write was cut.
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	f, _ := os.OpenFile(files[len(files)-1], os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"n":99,"to`)
	f.Close()
	s = open(t, dir, 1<<20)
	if st := s.Stats(); st.Events != 6 || st.Bytes != 6*8 {
		t.Errorf("%+v", st)
	}
	add(t, s, 10, 12)
	b = read(t, s, 100)
	expect(t, b, 4, 12)
	if err := s.Ack(b.Ends[7], 8); err != nil {
		t.Fatal(err)
	}
	if st := s.Stats(); st.Events != 0 || st.Bytes != 0 {
		t.Errorf("%+v", st)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, dir, 1<<20)
	if b = read(t, s, 100); len(b.Lines) != 0 {
		t.Errorf("acknowledged lines came back: %d", len(b.Lines))
	}
}

func TestDamage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir, 1<<20)
	add(t, s, 0, 2)
	s.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	_ = os.WriteFile(files[0], []byte("{\"n\":0}\ngarbage\n{\"n\":1}\nmore garbage\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "cursor.json"), []byte("broken"), 0o600)
	s = open(t, dir, 1<<20)
	b := read(t, s, 10)
	expect(t, b, 0, 2)
	if b.Skip == nil {
		t.Fatal("the damaged end is not reported")
	}
	_ = s.Ack(b.Ends[1], 2)
	if b = read(t, s, 10); len(b.Lines) != 0 || b.Skip == nil {
		t.Fatalf("%+v", b)
	}
	_ = s.Ack(*b.Skip, 0)
	if b = read(t, s, 10); b.Skip != nil {
		t.Error("damaged lines are read again")
	}
}

func TestLimit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir, 8000)
	add(t, s, 100, 3100) // 10 bytes each
	st := s.Stats()
	if st.Bytes > 8000 || st.Dropped == 0 || st.Dropped+st.Events != 3000 {
		t.Errorf("%+v", st)
	}
	var disk int64
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	for _, f := range files {
		fi, _ := os.Stat(f)
		disk += fi.Size()
	}
	if disk > 9000 {
		t.Errorf("%d bytes on disk", disk)
	}
	b := read(t, s, 5000)
	expect(t, b, 100+int(st.Dropped), 3100)
	// Batches cross segments and the count stays right.
	for n := len(b.Lines); n > 0; {
		c := read(t, s, 70)
		if err := s.Ack(c.Ends[len(c.Ends)-1], len(c.Lines)); err != nil {
			t.Fatal(err)
		}
		if n -= len(c.Lines); s.Stats().Events != int64(n) {
			t.Fatalf("%d events left, want %d", s.Stats().Events, n)
		}
	}
	s.Close()
	if s = open(t, dir, 8000); s.Stats().Dropped != st.Dropped {
		t.Error("the number of dropped events was forgotten")
	}
}

func TestBatchBytesAndNewlines(t *testing.T) {
	t.Parallel()
	s := open(t, t.TempDir(), 1<<20)
	big := []byte(`"` + strings.Repeat("x", 1000) + `"`)
	if err := s.Append(big, big, big); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Read(10, 2100); len(b.Lines) != 2 {
		t.Errorf("%d lines", len(b.Lines))
	}
	if b, _ := s.Read(10, 10); len(b.Lines) != 1 {
		t.Errorf("a line over the limit must go alone, got %d", len(b.Lines))
	}
	if err := s.Append([]byte("a\nb")); err == nil {
		t.Error("a newline was accepted")
	}
}
