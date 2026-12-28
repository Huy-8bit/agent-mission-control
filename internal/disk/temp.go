package disk

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// The system folder for temporary files may be missing, as in the image of the server, small,
// or shared with others. A program names its own private folder with UseTemp at its start.

var temp struct {
	sync.RWMutex
	space Space
}

// UseTemp makes dir the private folder for the temporary files of this program and removes
// what an earlier process left there. No other process may use it. An empty dir is the folder
// of the system again.
func UseTemp(dir string) error {
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err == nil {
			err = emptyDir(abs)
		}
		if err != nil {
			return fmt.Errorf("the folder for temporary files: %w", err)
		}
		dir = abs
	}
	temp.Lock()
	defer temp.Unlock()
	temp.space = Space{Dir: dir}
	return nil
}

// emptyDir makes a private folder that has nothing in it. If a link is there, it goes and
// not what it leads to.
func emptyDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	return os.Mkdir(dir, 0o700)
}

// Temp is a temporary file that nobody else can open. It is gone after Close, and in most
// systems also after a crash.
type Temp struct {
	f *os.File
	w io.Writer
}

// CreateTemp makes a file in the folder of UseTemp, or in that of the system if a program
// named none. Writing fails before the disk is full.
func CreateTemp() (*Temp, error) {
	temp.RLock()
	s := temp.space
	temp.RUnlock()
	return s.CreateTemp()
}

// CreateTemp makes a temporary file in the folder that s watches.
func (s Space) CreateTemp() (*Temp, error) {
	f, err := os.CreateTemp(s.Dir, "amc-*") // mode 0600
	if err != nil {
		return nil, err
	}
	if s.Dir == "" {
		s.Dir = os.TempDir()
	}
	if runtime.GOOS != "windows" {
		_ = os.Remove(f.Name()) // it lives as long as it is open
	}
	return &Temp{f, s.Writer(f)}, nil
}

func (t *Temp) Write(p []byte) (int, error)                  { return t.w.Write(p) }
func (t *Temp) Read(p []byte) (int, error)                   { return t.f.Read(p) }
func (t *Temp) ReadAt(p []byte, off int64) (int, error)      { return t.f.ReadAt(p, off) }
func (t *Temp) Seek(offset int64, whence int) (int64, error) { return t.f.Seek(offset, whence) }

// Close removes the file. Calling it twice is fine.
func (t *Temp) Close() error {
	err := t.f.Close()
	_ = os.Remove(t.f.Name())
	return err
}
