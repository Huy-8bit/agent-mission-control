// Package knowindex finds and reads parts of knowledge that is too large to load: files of
// many gigabytes and folders with many thousands of files.
//
// It keeps a catalogue of each source on the disk (names, sizes, headings and places to
// start reading) and searches by streaming through the files, without an inverted index.
// The catalogue never holds the text of a document, except that of Office and UTF-16 files,
// which is taken out once.
//
// A file is read for an answer only if its present size and time are those for which the
// scan for secrets said that it is clean. Everything else is counted, never shown.
package knowindex

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/text/unicode/norm"
)

// Config is what the index needs from the program around it. Scan and Hide are required:
// without Scan no file is readable, and without Hide no text is returned.
type Config struct {
	// Scan searches one file for secrets. bad: it holds one. unscanned: something in it
	// could not be searched; that is accepted for the embedded parts of an Office file only.
	// It gets the open file and never a path, so that it cannot look at another file than
	// the one that is read. name tells the type only. It is also called for the text taken
	// out of a file, with a name that ends in .txt. It must return soon after ctx ends.
	Scan func(ctx context.Context, name string, r io.ReaderAt, size int64) (detail string, bad, unscanned bool, err error)
	// OfficeText writes the text of a docx, xlsx or pptx file.
	OfficeText func(ctx context.Context, r io.ReaderAt, size int64, w io.Writer) error
	// Hide takes secrets out of a text that is about to be returned.
	Hide func(text string) string
	// Skip leaves out a file or folder by its path below the source, with forward slashes.
	// It is asked again before a file is read. It is called from several goroutines.
	Skip func(rel string, isDir bool) bool
	// SkipPath is Skip by the absolute path without links. Optional.
	SkipPath func(absPath string, isDir bool) bool
	// Open replaces the way in which a source is opened, to apply the rules of the program
	// to it. It returns the path without links, and the folder that this is or that holds
	// the file. Optional.
	Open func(absPath string) (real string, dir *os.Root, isDir bool, err error)
	// Rules names the version of the rules behind Scan and OfficeText. When it changes, no
	// earlier verdict counts and every file is read again.
	Rules string
	// Budget is the time for one search or table of contents. 0 means 15 seconds.
	Budget time.Duration
}

// Source is a file or a folder that may be searched. Path is absolute.
type Source struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

var (
	ErrOutside       = errors.New("the path is not in the knowledge that may be read")
	ErrNotFound      = errors.New("this file or folder is not in the knowledge")
	ErrSecret        = errors.New("the file holds a secret and is not read")
	ErrNotChecked    = errors.New("the file could not be checked for secrets and is not read")
	ErrNotReady      = errors.New("the file is new or changed and is not indexed yet; try again later")
	ErrNotSearchable = errors.New("no text can be read from this type of file")
	ErrCursor        = errors.New("the cursor does not belong to this question")
	ErrQuery         = errors.New("the query is not usable")
	ErrRange         = errors.New("this place is not in the file")
)

// Indexing says how many files are ready. A search does not see the others.
type Indexing struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// Index answers questions about sources. It is safe for concurrent use.
type Index struct {
	dir     string
	cfg     Config
	budget  time.Duration
	workers int
	slots   chan struct{} // files that are being indexed, over all sources

	mu      sync.Mutex
	held    map[string]*held
	flights map[string]*flight
}

// Open prepares an index below stateDir. Nothing is read or written until it is used.
func Open(stateDir string, cfg Config) *Index {
	if cfg.Scan == nil {
		cfg.Scan = func(context.Context, string, io.ReaderAt, int64) (string, bool, bool, error) {
			return "", false, true, errors.New("no scan is configured")
		}
	}
	if cfg.Hide == nil {
		cfg.Hide = func(string) string { return "" }
	}
	if cfg.OfficeText == nil {
		cfg.OfficeText = func(context.Context, io.ReaderAt, int64, io.Writer) error {
			return errors.New("no reader for Office files is configured")
		}
	}
	x := &Index{dir: stateDir, cfg: cfg, budget: cfg.Budget, held: map[string]*held{}, flights: map[string]*flight{}}
	if x.budget <= 0 {
		x.budget = 15 * time.Second
	}
	x.workers = max(2, min(8, runtime.GOMAXPROCS(0)))
	x.slots = make(chan struct{}, max(2, x.workers/2))
	return x
}

// source is a Source that is open. Everything is read through root, so no link that is put
// into a path later can lead out of it.
type source struct {
	key   string // names the folder of the catalogue
	given string // the path in results
	real  string // without links
	dir   string // the folder that root is
	name  string // of the file, if the source is one
	root  *os.Root
	cat   *catalog
}

func (s *source) abs(rel string) string {
	if s.name != "" {
		return s.given
	}
	return filepath.Join(s.given, filepath.FromSlash(rel))
}

func (s *source) disk(rel string) string { return filepath.Join(s.dir, filepath.FromSlash(rel)) }

func newSource(p, real string) *source {
	sum := sha256.Sum256([]byte(real))
	return &source{key: hex.EncodeToString(sum[:16]), given: filepath.Clean(p), real: real, dir: real}
}

func (x *Index) openSource(p string) (*source, error) {
	if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
		return nil, fmt.Errorf("the source %q is not an absolute path", p)
	}
	if x.cfg.Open != nil {
		real, root, isDir, err := x.cfg.Open(p)
		if err != nil {
			return nil, err
		}
		s := newSource(p, real)
		if s.root = root; !isDir {
			s.dir, s.name = filepath.Dir(real), filepath.Base(real)
		}
		return s, nil
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	st, err := os.Lstat(real)
	if err != nil {
		return nil, err
	}
	s := newSource(p, real)
	switch {
	case st.Mode().IsRegular():
		s.dir, s.name = filepath.Dir(real), filepath.Base(real)
	case !st.IsDir():
		return nil, fmt.Errorf("the source %q is neither a file nor a folder", p)
	}
	if s.root, err = os.OpenRoot(s.dir); err != nil {
		return nil, err
	}
	if s.name == "" {
		if now, err := s.root.Stat("."); err != nil || !os.SameFile(st, now) {
			s.root.Close()
			return nil, fmt.Errorf("the source %q changed while it was opened", p)
		}
	}
	return s, nil
}

// skipped applies the exclusion rules to a path and to every folder above it.
func (x *Index) skipped(s *source, rel string, isDir bool) bool {
	if s.name == "" {
		for i := range len(rel) {
			if rel[i] == '/' && x.skip(s, rel[:i], true) {
				return true
			}
		}
	}
	return x.skip(s, rel, isDir)
}

func (x *Index) skip(s *source, rel string, isDir bool) bool {
	return x.cfg.Skip != nil && x.cfg.Skip(rel, isDir) || x.cfg.SkipPath != nil && x.cfg.SkipPath(s.disk(rel), isDir)
}

var (
	errStale   = errors.New("the file changed after it was indexed")
	errSkipped = errors.New("the file is left out")
)

// openPlain opens a regular file, never a link, and says what was really opened. It does
// not wait at a pipe.
func openPlain(root *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	seen, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if !seen.Mode().IsRegular() {
		return nil, nil, errStale
	}
	flag := os.O_RDONLY
	if runtime.GOOS != "windows" {
		flag |= syscall.O_NONBLOCK
	}
	f, err := root.OpenFile(rel, flag, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !os.SameFile(seen, st) {
		err = errStale
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

// withText gives f the text of a file, if the file is still the one that was found clean.
// It looks before and after, so what f got from a file that changed meanwhile is worth
// nothing: the caller must drop it if withText fails.
func (x *Index) withText(s *source, e *entry, f func(r io.ReaderAt, size int64) error) error {
	if !e.readable() {
		return errStale
	}
	if x.skipped(s, e.Rel, false) {
		return errSkipped
	}
	in, st, err := openPlain(s.root, e.Rel)
	if err != nil {
		return err
	}
	defer in.Close()
	if !e.same(st) {
		return errStale
	}
	r, size := in, e.Size
	if e.Text {
		if r, err = os.Open(x.textPath(s.key, e.Sum)); err != nil {
			return errStale // the next refresh makes it again
		}
		defer r.Close()
		if ts, err := r.Stat(); err != nil || ts.Size() != e.TextSize {
			return errStale
		}
		size = e.TextSize
	}
	if err := f(r, size); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return errStale // it became shorter
		}
		return err
	}
	if st, err = in.Stat(); err != nil || !e.same(st) {
		return errStale
	}
	return nil
}

// ref is one file of a question.
type ref struct {
	s *source
	e *entry
}

// scope is everything that a question is about.
type scope struct {
	sources     []*source
	refs        []ref // files to look at, in order; those that are not ready too
	file        bool  // the path names one file
	skipped     int
	other       int // files without text
	indexing    Indexing
	walked      bool // every source was listed completely once
	unavailable []string
}

func (c *scope) close() {
	for _, s := range c.sources {
		s.root.Close()
	}
}

func below(p, dir string) (rel string, ok bool) {
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// scope opens the sources and finds what p names in them; p may be empty.
func (x *Index) scope(ctx context.Context, sources []Source, p string) (c *scope, err error) {
	c = &scope{walked: true}
	defer func() {
		if err != nil {
			c.close()
			c = nil
		}
	}()
	seen := map[string]bool{}
	for _, in := range sources {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		s, err := x.openSource(in.Path)
		if err != nil {
			c.unavailable = append(c.unavailable, in.Path)
			continue
		}
		if seen[s.key] {
			s.root.Close()
			continue
		}
		seen[s.key] = true
		s.cat = x.catalog(s)
		c.sources = append(c.sources, s)
	}
	only, prefix := (*source)(nil), "."
	if p != "" {
		if only, prefix, err = c.locate(p); err != nil {
			return c, err
		}
	}
	for i, s := range c.sources {
		if only != nil && s != only {
			continue
		}
		c.walked = c.walked && s.cat.Walked
		for _, e := range s.cat.Files {
			if prefix != "." && e.Rel != prefix && !strings.HasPrefix(e.Rel, prefix+"/") {
				continue
			}
			if only == nil && c.earlier(i, s, e) {
				continue
			}
			c.file = c.file || only != nil && e.Rel == prefix
			c.indexing.Total++
			if e.Verdict != pending {
				c.indexing.Done++
			}
			switch {
			case e.Verdict == secret || e.Verdict == failed || e.Verdict == leftOut:
				c.skipped++
				if !c.file {
					continue
				}
			case e.Verdict != pending && !e.HasText:
				c.other++
			}
			c.refs = append(c.refs, ref{s, e})
		}
	}
	return c, nil
}

// earlier reports a file that an earlier source has too, because one is inside the other.
func (c *scope) earlier(i int, s *source, e *entry) bool {
	for _, o := range c.sources[:i] {
		if o.name != "" {
			if s.disk(e.Rel) == o.real && len(o.cat.Files) > 0 {
				return true
			}
			continue
		}
		if up, ok := below(s.dir, o.dir); ok && o.cat.find(path.Join(up, e.Rel)) != nil {
			return true
		}
	}
	return false
}

// locate finds the source that holds p. Links in p are followed first. The result is used
// only to look into the catalogue, which has nothing from outside.
func (c *scope) locate(p string) (*source, string, error) {
	if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
		return nil, "", ErrOutside
	}
	p = filepath.Clean(p)
	real, realErr := filepath.EvalSymlinks(p)
	inside := false
	for _, s := range c.sources {
		var rel string
		var ok bool
		if realErr == nil {
			rel, ok = below(real, s.real)
		} else if rel, ok = below(p, s.given); !ok { // perhaps the same name in another Unicode form
			rel, ok = below(p, s.real)
		}
		if !ok {
			continue
		}
		inside = true
		if s.name != "" {
			if rel == "." {
				return s, s.name, nil
			}
			continue
		}
		if rel == "." {
			return s, rel, nil
		}
		if found := s.cat.match(rel); found != "" {
			return s, found, nil
		}
		if realErr == nil && !s.cat.Walked {
			return nil, "", ErrNotReady
		}
	}
	if inside {
		return nil, "", ErrNotFound
	}
	return nil, "", ErrOutside
}

// match returns rel as the catalogue writes it, for a file or a folder, or "". A model often
// writes a name in another Unicode form than the disk.
func (c *catalog) match(rel string) string {
	hit := func(e string) bool { return e == rel || strings.HasPrefix(e, rel+"/") }
	if i, ok := slices.BinarySearchFunc(c.Files, rel, func(e *entry, r string) int { return strings.Compare(e.Rel, r) }); ok || i < len(c.Files) && hit(c.Files[i].Rel) {
		return rel
	}
	want := norm.NFC.String(rel)
	depth := strings.Count(rel, "/") + 1
	for _, e := range c.Files {
		if hit(e.Rel) {
			return rel
		}
		if parts := strings.SplitN(e.Rel, "/", depth+1); len(parts) >= depth {
			if name := strings.Join(parts[:depth], "/"); norm.NFC.String(name) == want {
				return name
			}
		}
	}
	return ""
}

// identity ties a cursor to its question.
func (c *scope) identity(kind, path, query string) string {
	h := sha256.New()
	for _, s := range []string{kind, path, query} {
		fmt.Fprintf(h, "%d:%s,", len(s), s)
	}
	for _, s := range c.sources {
		io.WriteString(h, s.key)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func encodeCursor(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		return ErrCursor
	}
	return nil
}

// place is where a page ended: the file that comes next, and which version of it.
type place struct {
	Source string `json:"s"`
	Rel    string `json:"r"`
	Size   int64  `json:"z"`
	Mtime  int64  `json:"t"`
}

func placeOf(r ref) place { return place{r.s.key, r.e.Rel, r.e.Size, r.e.Mtime} }

// seek finds a place among the files of now. same is false if that file is gone or changed.
func (c *scope) seek(p place) (at int, same bool, err error) {
	order := map[string]int{}
	for i, s := range c.sources {
		order[s.key] = i
	}
	want, ok := order[p.Source]
	if !ok {
		return 0, false, ErrCursor
	}
	at, _ = slices.BinarySearchFunc(c.refs, p, func(r ref, p place) int {
		if d := order[r.s.key] - want; d != 0 {
			return d
		}
		return strings.Compare(r.e.Rel, p.Rel)
	})
	if at < len(c.refs) {
		e := c.refs[at].e
		same = c.refs[at].s.key == p.Source && e.Rel == p.Rel && e.Size == p.Size && e.Mtime == p.Mtime && e.readable()
	}
	return at, same, nil
}
