package disk

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTemp(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "not", "there")) // as in the image of the server
	t.Cleanup(func() { _ = UseTemp("") })
	data := t.TempDir()
	dir := filepath.Join(data, "tmp")
	// What a crash left, and a link that somebody put there.
	outside := filepath.Join(data, "outside.txt")
	if err := errors.Join(os.WriteFile(outside, []byte("keep"), 0o600), os.MkdirAll(filepath.Join(dir, "a"), 0o755), os.WriteFile(filepath.Join(dir, "a", "text"), []byte("left"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(data, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
	}
	if err := UseTemp(dir); err != nil {
		t.Fatal(err)
	}
	if l, err := os.ReadDir(dir); err != nil || len(l) != 0 {
		t.Errorf("%v %v", l, err)
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "keep" {
		t.Errorf("a file outside: %q %v", b, err)
	}
	if st, err := os.Stat(dir); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o700 {
		t.Errorf("%v %v", st.Mode(), err)
	}
	f, err := CreateTemp()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, "hello"); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 3)
	if _, err := f.ReadAt(b, 1); err != nil || string(b) != "ell" {
		t.Errorf("%q %v", b, err)
	}
	if l, _ := os.ReadDir(dir); runtime.GOOS != "windows" && len(l) != 0 {
		t.Errorf("a crash would leave %v", l)
	}
	f.Close()
	if l, _ := os.ReadDir(dir); len(l) != 0 {
		t.Errorf("it is still there: %v", l)
	}

	full, err := Space{Dir: dir, Ask: func(string) (int64, error) { return Reserve, nil }}.CreateTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	if _, err := full.Write([]byte("x")); !errors.As(err, new(*Full)) {
		t.Errorf("a full disk: %v", err)
	}
}
