package knowindex

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/encoding/unicode"
)

const (
	maxHeads   = 500     // of one file in the catalogue; the others are read when they are asked for
	fewHeads   = 20      // when the source has very many
	manyHeads  = 500_000 // of one source
	retryAfter = 10 * time.Minute
	showEvery  = time.Second      // until files that are ready can be searched
	saveEvery  = 30 * time.Second // during a long refresh
)

// Stats is the result of a refresh.
type Stats struct {
	Files   int  // in the source, without those that Skip leaves out
	Read    int  // that were new or changed
	Pending int  // that changed while they were read
	Rebuilt bool // there was no usable catalogue
}

type flight struct {
	cancel     context.CancelFunc
	waiting    int
	done       chan struct{}
	ready, all atomic.Int64
	stats      Stats
	err        error
}

// Refresh brings the catalogue of a source up to date. It reads only files whose size or time
// changed. If the same source is being refreshed already, it waits for that. progress may be
// nil; it is called in the goroutine of the caller. When ctx ends, what was done is kept.
func (x *Index) Refresh(ctx context.Context, in Source, progress func(done, total int)) (Stats, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Stats{}, err
		}
		s, err := x.openSource(in.Path)
		if err != nil {
			return Stats{}, err
		}
		x.mu.Lock()
		f := x.flights[s.key]
		switch {
		case f == nil:
			run, cancel := context.WithCancel(context.WithoutCancel(ctx))
			f = &flight{cancel: cancel, waiting: 1, done: make(chan struct{})}
			x.flights[s.key] = f
			x.mu.Unlock()
			go func() {
				defer s.root.Close()
				f.stats, f.err = x.refresh(run, s, f)
				cancel()
				x.mu.Lock()
				delete(x.flights, s.key)
				x.mu.Unlock()
				close(f.done)
			}()
		case f.waiting == 0: // everyone who wanted it is gone and it is stopping
			x.mu.Unlock()
			s.root.Close()
			select {
			case <-f.done:
			case <-ctx.Done():
			}
			continue
		default:
			f.waiting++
			x.mu.Unlock()
			s.root.Close()
		}
		return x.wait(ctx, f, progress)
	}
}

func (x *Index) wait(ctx context.Context, f *flight, progress func(done, total int)) (Stats, error) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	last := [2]int64{-1, -1}
	report := func() {
		now := [2]int64{f.ready.Load(), f.all.Load()}
		if progress != nil && now != last && now[1] > 0 {
			last = now
			progress(int(now[0]), int(now[1]))
		}
	}
	for {
		select {
		case <-f.done:
			report()
			return f.stats, f.err
		case <-tick.C:
			report()
		case <-ctx.Done():
			x.mu.Lock()
			f.waiting--
			last := f.waiting == 0
			x.mu.Unlock()
			if last {
				f.cancel()
				<-f.done // nothing goes on behind the back of the caller
			}
			return Stats{}, ctx.Err()
		}
	}
}

func (x *Index) refresh(ctx context.Context, s *source, f *flight) (st Stats, err error) {
	if err := x.prepare(s.key); err != nil {
		return st, fmt.Errorf("the folder of the index: %w", err)
	}
	old := x.catalog(s)
	st.Rebuilt = !old.Walked && len(old.Files) == 0
	files, err := x.walk(ctx, s)
	if err != nil {
		return st, err
	}
	st.Files = len(files)
	var todo []int
	heads := atomic.Int64{}
	for i, e := range files {
		if e.Verdict == leftOut {
			continue
		}
		if was := old.find(e.Rel); was != nil && x.keep(s, was, e) {
			files[i] = was
			heads.Add(int64(len(was.Heads)))
		} else {
			todo = append(todo, i)
		}
	}
	st.Read = len(todo)
	f.all.Store(int64(len(files)))
	f.ready.Store(int64(len(files) - len(todo)))

	var mu sync.Mutex // files
	snapshot := func() *catalog {
		mu.Lock()
		defer mu.Unlock()
		return &catalog{Version: catalogVersion, Rules: x.cfg.Rules, Source: s.real, Walked: true, Files: slices.Clone(files)}
	}
	x.publish(s.key, snapshot())

	var work sync.WaitGroup
	next := make(chan int)
	for range min(cap(x.slots), len(todo)) {
		work.Go(func() {
			for i := range next {
				select {
				case x.slots <- struct{}{}:
				case <-ctx.Done():
					continue
				}
				most := int64(maxHeads)
				if heads.Load() > manyHeads {
					most = fewHeads
				}
				e := x.look(ctx, s, files[i], int(most))
				<-x.slots
				if ctx.Err() != nil {
					continue // it was not looked at completely
				}
				heads.Add(int64(len(e.Heads)))
				mu.Lock()
				files[i] = e
				mu.Unlock()
				f.ready.Add(1)
			}
		})
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for _, i := range todo {
			select {
			case next <- i:
			case <-ctx.Done():
			}
		}
		close(next)
		work.Wait()
	}()
	show, saved := time.NewTicker(showEvery), time.Now()
	defer show.Stop()
	for running := true; running; {
		select {
		case <-finished:
			running = false
		case <-show.C:
			c := snapshot()
			x.publish(s.key, c)
			if time.Since(saved) > saveEvery {
				if err := x.save(s.key, c); err != nil {
					f.cancel()
					<-finished
					return st, fmt.Errorf("the catalogue: %w", err)
				}
				saved = time.Now()
			}
		}
	}
	c := snapshot()
	x.publish(s.key, c)
	for _, e := range c.Files {
		if e.Verdict == pending {
			st.Pending++
		}
	}
	if !old.Walked || !slices.Equal(old.Files, c.Files) {
		if err := x.save(s.key, c); err != nil {
			return st, fmt.Errorf("the catalogue: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return st, err
	}
	x.tidyTexts(s.key, c)
	now := time.Now()
	return st, os.Chtimes(x.sourceDir(s.key), now, now)
}

// keep says whether what is known about a file still holds.
func (x *Index) keep(s *source, was, now *entry) bool {
	if was.Size != now.Size || was.Mtime != now.Mtime || was.Verdict == pending || was.Verdict == leftOut {
		return false
	}
	if was.Retry != 0 && time.Since(time.Unix(was.Retry, 0)).Abs() > retryAfter {
		return false
	}
	if was.Text {
		st, err := os.Lstat(x.textPath(s.key, was.Sum))
		return err == nil && st.Size() == was.TextSize
	}
	return true
}

// walk lists the files of a source, sorted by path. It follows no link.
func (x *Index) walk(ctx context.Context, s *source) ([]*entry, error) {
	plain := func(rel string, st fs.FileInfo) *entry {
		return &entry{Rel: rel, Size: st.Size(), Mtime: st.ModTime().UnixNano()}
	}
	if s.name != "" {
		st, err := s.root.Lstat(s.name)
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			return nil, errStale
		}
		if x.skip(s, s.name, false) {
			return nil, nil
		}
		return []*entry{plain(s.name, st)}, nil
	}
	own, err := os.Stat(x.dir) // our own files are no knowledge
	if err != nil {
		return nil, err
	}
	var out []*entry
	dirs := []string{"."}
	for len(dirs) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
		dir, list, err := openList(s.root, rel, own)
		if err != nil && rel == "." {
			return nil, err // better the old catalogue than an empty one
		}
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			out = append(out, &entry{Rel: rel, Verdict: leftOut})
			continue
		}
		for i, d := range list {
			if i%1000 == 999 && ctx.Err() != nil {
				break
			}
			p := path.Join(rel, d.Name())
			if x.skip(s, p, d.IsDir()) {
				continue
			}
			if d.IsDir() {
				dirs = append(dirs, p)
				continue
			}
			st, err := dir.Lstat(d.Name())
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil || !st.Mode().IsRegular():
				out = append(out, &entry{Rel: p, Verdict: leftOut})
			default:
				out = append(out, plain(p, st))
			}
		}
		if dir != nil {
			dir.Close()
		}
	}
	slices.SortFunc(out, byRel)
	return out, ctx.Err()
}

var errLink = errors.New("this is a link")

func openList(root *os.Root, rel string, own fs.FileInfo) (*os.Root, []fs.DirEntry, error) {
	seen, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if !seen.IsDir() {
		return nil, nil, errLink
	}
	if os.SameFile(seen, own) {
		return nil, nil, nil
	}
	dir, err := root.OpenRoot(rel)
	if err != nil {
		return nil, nil, err
	}
	now, err := dir.Stat(".")
	if err == nil && !os.SameFile(seen, now) {
		err = errLink
	}
	var list []fs.DirEntry
	if err == nil {
		var f *os.File
		if f, err = dir.Open("."); err == nil {
			list, err = f.ReadDir(-1)
			f.Close()
		}
	}
	if err != nil {
		dir.Close()
		return nil, nil, err
	}
	return dir, list, nil
}

var noText = map[string]bool{".pdf": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".tif": true, ".tiff": true, ".heic": true, ".ico": true}

func isOffice(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".docx", ".xlsx", ".pptx":
		return true
	}
	return false
}

// look reads one file: first what it is, then whether it holds a secret, then its outline.
func (x *Index) look(ctx context.Context, s *source, seen *entry, most int) *entry {
	e, err := x.examine(ctx, s, seen, most)
	bare := &entry{Rel: seen.Rel, Size: seen.Size, Mtime: seen.Mtime}
	switch {
	case err == nil:
		return e
	case errors.Is(err, errStale) || errors.Is(err, fs.ErrNotExist):
		bare.Verdict = pending // the next refresh looks again
	case errors.Is(err, ErrSecret):
		bare.Verdict = secret
	case errors.Is(err, ErrNotSearchable):
		bare.Verdict, bare.Retry = unscanned, time.Now().Unix()
	default:
		bare.Verdict, bare.Retry = failed, time.Now().Unix()
	}
	return bare
}

func (x *Index) examine(ctx context.Context, s *source, seen *entry, most int) (*entry, error) {
	f, st, err := openPlain(s.root, seen.Rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !seen.same(st) {
		return nil, errStale
	}
	e := &entry{Rel: seen.Rel, Size: seen.Size, Mtime: seen.Mtime, Verdict: clean}
	start := make([]byte, min(8<<10, e.Size))
	if _, err := io.ReadFull(f, start); err != nil {
		return nil, cmp.Or(short(err), err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	office := isOffice(e.Rel)
	wide := bytes.HasPrefix(start, []byte{0xFF, 0xFE}) || bytes.HasPrefix(start, []byte{0xFE, 0xFF})
	e.HasText = office || !noText[strings.ToLower(path.Ext(e.Rel))] && !bytes.HasPrefix(start, []byte("%PDF-")) && (wide || !bytes.Contains(start, []byte{0}))

	if e.HasText {
		_, bad, unsure, err := x.cfg.Scan(ctx, path.Base(e.Rel), f, e.Size)
		switch {
		case bad:
			return nil, ErrSecret
		case err != nil:
			return nil, err
		case unsure && !office:
			return nil, ErrNotChecked
		case unsure:
			e.Verdict = unscanned
		}
	} else {
		e.Verdict = unscanned
	}

	sum := sha256.New()
	if !e.HasText || office || wide {
		if err := copyCtx(ctx, sum, f); err != nil {
			return nil, err
		}
		e.Sum = sum.Sum(nil)
	}
	switch {
	case !e.HasText:
	case office || wide:
		if err := x.takeText(ctx, s, e, f); err != nil {
			return nil, err
		}
		t, err := os.Open(x.textPath(s.key, e.Sum))
		if err != nil {
			return nil, err
		}
		err = e.read(ctx, t, io.Discard, most)
		t.Close()
		if err != nil {
			return nil, err
		}
	default:
		if err := e.read(ctx, f, sum, most); err != nil {
			return nil, err
		}
		e.Sum = sum.Sum(nil)
	}
	if st, err = f.Stat(); err != nil || !e.same(st) { // it changed while it was read
		return nil, errStale
	}
	return e, nil
}

func short(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errStale
	}
	return nil
}

// takeText writes the text of an Office or UTF-16 file into the text folder and searches it
// for secrets too, because that text is what is shown.
func (x *Index) takeText(ctx context.Context, s *source, e *entry, f *os.File) error {
	name := x.textPath(s.key, e.Sum)
	tmp, err := os.CreateTemp(filepath.Dir(name), ".tmp-*.txt") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	// A small file can unpack to very much.
	w := &limited{w: tmp, left: 200*e.Size + 64<<20}
	if isOffice(e.Rel) {
		err = x.cfg.OfficeText(ctx, f, e.Size, w)
	} else {
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			err = copyCtx(ctx, w, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Reader(f))
		}
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case w.err != nil: // the disk, or too much text
		return w.err
	case err != nil:
		return ErrNotSearchable
	}
	_, bad, unsure, err := x.cfg.Scan(ctx, "text.txt", tmp, w.n)
	switch {
	case bad:
		return ErrSecret
	case err != nil:
		return err
	case unsure:
		return ErrNotChecked
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	e.Text, e.TextSize = true, w.n
	return os.Rename(tmp.Name(), name)
}

type limited struct {
	w       io.Writer
	n, left int64
	err     error
}

func (l *limited) Write(p []byte) (int, error) {
	if l.err == nil && int64(len(p)) > l.left {
		l.err = errors.New("the text in this file is far larger than the file")
	}
	if l.err != nil {
		return 0, l.err
	}
	n, err := l.w.Write(p)
	l.n, l.left, l.err = l.n+int64(n), l.left-int64(n), err
	return n, err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func copyCtx(ctx context.Context, w io.Writer, r io.Reader) error {
	_, err := io.CopyBuffer(w, ctxReader{ctx, r}, make([]byte, 256<<10))
	return err
}

// read goes through the text once: headings, number of lines and places to start.
func (e *entry) read(ctx context.Context, r io.Reader, also io.Writer, most int) error {
	o := &outline{style: styleOf(e.Rel)}
	first, above := "", ""
	o.emit = func(h heading) error {
		if e.HeadsAll++; first == "" {
			first = h.Text
		}
		above = h.Text
		if n := len(e.Checks); n > 0 && h.Line < e.Checks[n-1].Line && e.Rest != nil {
			e.Checks[n-1].Head = h.Text // its underline came after the check
		}
		switch {
		case len(e.Heads) < most:
			e.Heads = append(e.Heads, h)
		case e.Rest == nil:
			e.Rest = &outline{Off: h.Off, Line: h.Line, Marks: o.Marks}
		}
		return nil
	}
	s := &lineScan{line: 1}
	if o.style != "" {
		s.onLine = o.add
	}
	s.onCheck = func(c check) {
		if e.Rest != nil {
			c.Head = above
		}
		c.Fence = o.Fence
		e.Checks = append(e.Checks, c)
	}
	if err := copyCtx(ctx, io.MultiWriter(also, s), r); err != nil {
		return err
	}
	lines, err := s.finish()
	if err != nil {
		return err
	}
	e.Lines, e.Title = lines, cmp.Or(first, o.title)
	if s.off != e.textSize() {
		return errStale
	}
	if n := len(e.Checks); n > 0 && e.Checks[n-1].Off == s.off {
		e.Checks = e.Checks[:n-1]
	}
	return nil
}
