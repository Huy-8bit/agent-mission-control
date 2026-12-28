// Package disk refuses work that would fill a disk, before and while it is done.
package disk

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// Reserve is always left for other programs.
	Reserve = 1 << 30
	step    = 64 << 20 // bytes that are written between two looks
)

// Full says that there is too little space.
type Full struct {
	Needed int64 // bytes, with what is always left
	Free   int64
}

func (e *Full) Error() string {
	return fmt.Sprintf("there is not enough space on the disk: %s needed, %s free", size(e.Needed), size(e.Free))
}

func size(n int64) string {
	if n >= 10<<30 {
		return fmt.Sprintf("%d GB", n>>30)
	}
	return fmt.Sprintf("%d MB", (n+1<<20-1)>>20)
}

// Free asks the system how many bytes a person can still write in a folder. It may not exist yet.
func Free(dir string) (int64, error) {
	for {
		_, err := os.Stat(dir)
		up := filepath.Dir(dir)
		if !errors.Is(err, fs.ErrNotExist) || up == dir {
			break
		}
		dir = up
	}
	return free(dir)
}

// Same reports two folders on one disk. A folder that does not exist is on none.
func Same(a, b string) bool { return same(a, b) }

// Space watches the disk of one folder. Ask takes the place of Free in tests.
type Space struct {
	Dir string
	Ask func(dir string) (int64, error)
}

// Need fails if there is no space for so many bytes. A system that does not say how much is
// free stops nobody.
func (s Space) Need(n int64) error {
	ask := s.Ask
	if ask == nil {
		ask = Free
	}
	free, err := ask(s.Dir)
	if err != nil {
		return nil
	}
	if n = max(n, 0) + Reserve; n > free {
		return &Full{n, free}
	}
	return nil
}

// Writer looks at the space again and again while something of unknown size is written.
func (s Space) Writer(w io.Writer) io.Writer { return &writer{s: s, w: w} }

type writer struct {
	s    Space
	w    io.Writer
	left int64
}

func (w *writer) Write(p []byte) (int, error) {
	if w.left -= int64(len(p)); w.left < 0 {
		if err := w.s.Need(int64(len(p))); err != nil {
			return 0, err
		}
		w.left = step
	}
	return w.w.Write(p)
}
