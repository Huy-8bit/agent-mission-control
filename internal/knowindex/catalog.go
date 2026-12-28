package knowindex

import (
	"bufio"
	"compress/gzip"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	catalogVersion = 1
	catalogName    = "catalog.gob.gz"
	heldFiles      = 200_000 // files in the catalogues that stay in memory
)

type verdict uint8

const (
	pending   verdict = iota // not looked at yet, or changed since
	clean                    // searched for secrets
	unscanned                // no text, or an Office file with parts that nobody can search
	secret
	failed  // the search for secrets did not finish
	leftOut // a link, a device, or a folder that cannot be read
)

// entry is a file. It is never changed after it is in a catalogue.
type entry struct {
	Rel      string // with forward slashes
	Size     int64
	Mtime    int64 // nanoseconds
	Sum      []byte
	Verdict  verdict
	HasText  bool // it can be searched and read
	Text     bool // its text is in the text folder
	TextSize int64
	Title    string
	Lines    int64
	Heads    []heading
	HeadsAll int64    // how many the file has
	Rest     *outline // where to go on if Heads is not all
	Checks   []check
	Retry    int64 // Unix time of a failure that may pass
}

type heading struct {
	Level int
	Text  string
	Line  int64
	Off   int64
}

// check is a place where reading can start. Mid: it is inside a line that is very long.
type check struct {
	Off, Line int64
	Mid       bool
	Head      string // the heading above, if Heads does not have it
	Fence     string
}

func (e *entry) readable() bool {
	return e.HasText && (e.Verdict == clean || e.Verdict == unscanned)
}

func (e *entry) same(st fs.FileInfo) bool {
	return st.Mode().IsRegular() && st.Size() == e.Size && st.ModTime().UnixNano() == e.Mtime
}

// textSize is the size of what is searched.
func (e *entry) textSize() int64 {
	if e.Text {
		return e.TextSize
	}
	return e.Size
}

// segments are the parts of a file that can be searched one by one.
func (e *entry) segments() int { return len(e.Checks) + 1 }

func (e *entry) segment(i int) (from check, end int64, tailMid bool) {
	from, end = check{Line: 1}, e.textSize()
	if i > 0 {
		from = e.Checks[i-1]
	}
	if i < len(e.Checks) {
		end, tailMid = e.Checks[i].Off, e.Checks[i].Mid
	}
	return from, end, tailMid
}

// catalog is the state of one source. It is replaced, never changed.
type catalog struct {
	Version int
	Rules   string
	Source  string
	Walked  bool // every name was listed; without it the list has holes
	Files   []*entry
}

func (c *catalog) find(rel string) *entry {
	i, ok := slices.BinarySearchFunc(c.Files, rel, func(e *entry, r string) int { return strings.Compare(e.Rel, r) })
	if !ok {
		return nil
	}
	return c.Files[i]
}

type held struct {
	cat  *catalog
	used time.Time
}

func (x *Index) sourceDir(key string) string { return filepath.Join(x.dir, key) }

func (x *Index) textPath(key string, sum []byte) string {
	return filepath.Join(x.dir, key, "text", hex.EncodeToString(sum)+".txt")
}

// catalog returns what is known about a source. It is empty if nothing usable is there.
func (x *Index) catalog(s *source) *catalog {
	x.mu.Lock()
	defer x.mu.Unlock()
	if h := x.held[s.key]; h != nil {
		h.used = time.Now()
		return h.cat
	}
	c, err := loadCatalog(filepath.Join(x.sourceDir(s.key), catalogName))
	if err != nil || c.Version != catalogVersion || c.Rules != x.cfg.Rules || c.Source != s.real {
		return &catalog{Version: catalogVersion, Rules: x.cfg.Rules, Source: s.real}
	}
	x.hold(s.key, c)
	return c
}

// hold keeps a catalogue in memory and lets go of those that were not used for longest.
func (x *Index) hold(key string, c *catalog) {
	x.held[key] = &held{c, time.Now()}
	for {
		files, oldest := 0, ""
		for k, h := range x.held {
			files += len(h.cat.Files)
			if k != key && x.flights[k] == nil && (oldest == "" || h.used.Before(x.held[oldest].used)) {
				oldest = k
			}
		}
		if files <= heldFiles || oldest == "" {
			return
		}
		delete(x.held, oldest)
	}
}

func (x *Index) publish(key string, c *catalog) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.hold(key, c)
}

func loadCatalog(name string) (*catalog, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return nil, err
	}
	c := &catalog{}
	if err := gob.NewDecoder(z).Decode(c); err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, z); err != nil { // the checksum is at the end
		return nil, err
	}
	if slices.Contains(c.Files, nil) || !slices.IsSortedFunc(c.Files, byRel) {
		return nil, errors.New("the catalogue is damaged")
	}
	return c, nil
}

func byRel(a, b *entry) int { return strings.Compare(a.Rel, b.Rel) }

// save replaces the catalogue on the disk in one step.
func (x *Index) save(key string, c *catalog) error {
	return writeAtomic(filepath.Join(x.sourceDir(key), catalogName), func(w io.Writer) error {
		z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		if err := gob.NewEncoder(z).Encode(c); err != nil {
			return err
		}
		return z.Close()
	})
}

// writeAtomic writes a file with mode 0600 that is there completely or not at all.
func writeAtomic(name string, fill func(io.Writer) error) (err error) {
	f, err := os.CreateTemp(filepath.Dir(name), ".tmp-*") // mode 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	b := bufio.NewWriterSize(f, 256<<10)
	err = fill(b)
	if err == nil {
		err = b.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	return err
}

// prepare makes the private folders of a source and removes what a crash left there.
func (x *Index) prepare(key string) error {
	for _, d := range []string{x.dir, x.sourceDir(key), filepath.Join(x.sourceDir(key), "text")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if d != x.dir {
			if err := os.Chmod(d, 0o700); err != nil {
				return err
			}
		}
		if old, _ := filepath.Glob(filepath.Join(d, ".tmp-*")); d != x.dir {
			for _, f := range old {
				os.Remove(f)
			}
		}
	}
	return nil
}

// tidyTexts removes the texts of files that are gone.
func (x *Index) tidyTexts(key string, c *catalog) {
	keep := map[string]bool{}
	for _, e := range c.Files {
		if e.Text {
			keep[filepath.Base(x.textPath(key, e.Sum))] = true
		}
	}
	dir := filepath.Join(x.sourceDir(key), "text")
	list, _ := os.ReadDir(dir)
	for _, f := range list {
		if !keep[f.Name()] {
			os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}

// Prune removes the catalogues of sources that were not refreshed for longer than age.
func (x *Index) Prune(age time.Duration) error {
	list, err := os.ReadDir(x.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range list {
		if b, err := hex.DecodeString(d.Name()); err != nil || len(b) != 16 || !d.IsDir() {
			continue // not ours
		}
		x.mu.Lock()
		// The folder changes when a catalogue is replaced, and each refresh touches it.
		if st, err := d.Info(); err == nil && x.flights[d.Name()] == nil && time.Since(st.ModTime()) > age {
			delete(x.held, d.Name())
			errs = append(errs, os.RemoveAll(filepath.Join(x.dir, d.Name())))
		}
		x.mu.Unlock()
	}
	return errors.Join(errs...)
}
