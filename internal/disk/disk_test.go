package disk

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
)

func TestSpace(t *testing.T) {
	if n, err := Free(filepath.Join(t.TempDir(), "not", "there")); err != nil || n <= 0 {
		t.Errorf("%d %v", n, err)
	}
	free := int64(Reserve + 100)
	s := Space{Ask: func(string) (int64, error) { return free, nil }}
	var full *Full
	if err := s.Need(100); err != nil {
		t.Error(err)
	}
	if err := s.Need(101); !errors.As(err, &full) || full.Needed != Reserve+101 || full.Free != free {
		t.Errorf("%v", err)
	}
	// The disk becomes full while something is written.
	w, piece := s.Writer(io.Discard), make([]byte, 100)
	if _, err := w.Write(piece); err != nil {
		t.Error(err)
	}
	free = 0
	n := 0
	for ; n < 2*step; n += len(piece) {
		if _, err := w.Write(piece); err != nil {
			break
		}
	}
	if n > step {
		t.Errorf("noticed after %d bytes", n)
	}
	s.Ask = func(string) (int64, error) { return 0, errors.New("unknown") }
	if err := s.Need(1 << 60); err != nil {
		t.Error(err)
	}
}
