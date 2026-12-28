// Package rollout reads the session logs that Codex writes, one file per thread:
// CODEX_HOME/sessions/YYYY/MM/DD/rollout-<time>-<thread>.jsonl. It only reads.
package rollout

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// ID is the provider ID of Codex.
const ID = "codex"

const (
	maxLogLine = 16 << 20
	emitBatch  = 100
	filePoll   = 1500 * time.Millisecond
	dirPoll    = 10 * time.Second
	// settle is how old the log of "codex exec" must be before it is read. The channel
	// that started a managed run learns the thread ID only just before the file appears.
	settle = 5 * time.Second
	// minWindow is the least age of a changed file that a scan still finds.
	minWindow = time.Minute
)

// Source is the session logs of one Codex home directory.
type Source struct {
	Dir      string // CODEX_HOME, such as ~/.codex
	Backfill time.Duration
	// Resolve gives the session ID under which a thread is reported, and whether
	// another channel reports its "codex exec" turns. nil means (thread, false).
	Resolve func(thread string) (external string, managed bool)

	filePoll, dirPoll, settle time.Duration // shortened in tests
}

func (s *Source) resolve(thread string) (string, bool) {
	if s.Resolve == nil {
		return thread, false
	}
	external, managed := s.Resolve(thread)
	if external == "" {
		external = thread
	}
	return external, managed
}

func or(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// logFile is the log of one thread, or of a continuation of it.
type logFile struct {
	path   string
	key    string // in the state store
	offset int64
	info   os.FileInfo // as last read
	thread *thread     // nil until the first line is read
}

type reader struct {
	src   *Source
	env   contracts.Env
	state contracts.StateStore // nil for an import
	emit  contracts.Emit
	files map[string]*logFile
	since time.Time // older events are not reported
}

func (s *Source) reader(env contracts.Env, state contracts.StateStore, emit contracts.Emit, since time.Time) *reader {
	return &reader{src: s, env: env, state: state, emit: emit, files: map[string]*logFile{}, since: since}
}

// Watch reads the session logs until ctx ends.
func (s *Source) Watch(ctx context.Context, env contracts.Env, state contracts.StateStore, emit contracts.Emit) error {
	r := s.reader(env, state, emit, time.Now().Add(-s.Backfill))
	window := max(s.Backfill, minWindow)
	var scanned time.Time
	for {
		if time.Since(scanned) >= or(s.dirPoll, dirPoll) {
			r.scan(time.Now().Add(-window))
			scanned = time.Now()
		}
		if err := r.poll(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(or(s.filePoll, filePoll)):
		}
	}
}

// Import reads every log that changed after since, from its beginning.
func (s *Source) Import(ctx context.Context, env contracts.Env, since time.Time, emit contracts.Emit) error {
	r := s.reader(env, nil, emit, since)
	r.scan(since)
	return r.poll(ctx)
}

// scan finds the logs that changed after the given time. Symbolic links inside the
// log directories are not followed.
func (r *reader) scan(after time.Time) {
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return // not there, or not readable
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if depth < 3 {
					walk(path, depth+1)
				}
				continue
			}
			if !strings.HasPrefix(e.Name(), "rollout-") || !strings.HasSuffix(e.Name(), ".jsonl") || r.files[path] != nil {
				continue
			}
			st, err := e.Info()
			if err != nil || !st.Mode().IsRegular() || st.ModTime().Before(after) {
				continue
			}
			// The name alone is the key, so that archiving a log keeps its offset.
			r.files[path] = &logFile{path: path, key: "rollout:" + e.Name()}
		}
	}
	walk(filepath.Join(r.src.Dir, "sessions"), 0)
	walk(r.archive(), 0)
	for path, f := range r.files { // quiet files are found again by the next scan
		if f.info != nil && f.info.ModTime().Before(after) {
			delete(r.files, path)
		}
	}
}

func (r *reader) archive() string { return filepath.Join(r.src.Dir, "archived_sessions") }

// poll reads what is new, in the order of the file names, which begin with the time.
func (r *reader) poll(ctx context.Context) error {
	order := make([]*logFile, 0, len(r.files))
	for _, f := range r.files {
		order = append(order, f)
	}
	sort.Slice(order, func(i, j int) bool { return order[i].key < order[j].key })
	for _, f := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, err := os.Lstat(f.path)
		if err != nil || !st.Mode().IsRegular() {
			delete(r.files, f.path)
			if r.state != nil && errors.Is(err, os.ErrNotExist) {
				if _, err := os.Lstat(filepath.Join(r.archive(), filepath.Base(f.path))); err != nil {
					_ = r.state.Delete(f.key)
				}
			}
			continue
		}
		if f.info != nil && os.SameFile(f.info, st) && st.Size() == f.offset && st.ModTime().Equal(f.info.ModTime()) {
			continue
		}
		if err := r.read(ctx, f, st); err != nil {
			return err
		}
	}
	return nil
}

// open reads the first line, which says whose log this is, and finds the place to go
// on. It reports false if the file cannot be read yet.
func (r *reader) open(ctx context.Context, fh *os.File, f *logFile, size int64) (bool, error) {
	t := r.head(fh, size)
	if t == nil {
		return false, nil
	}
	if t.originator == "codex_exec" {
		if wait := or(r.src.settle, settle) - time.Since(t.created); wait > 0 {
			if r.state != nil {
				return false, nil // at a later poll
			}
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(min(wait, or(r.src.settle, settle))):
			}
		}
	}
	f.offset = 0
	if r.state != nil {
		if v, ok := r.state.Get(f.key); ok {
			f.offset, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if f.offset > size || f.offset < 0 {
		f.offset = 0
	}
	f.thread = t
	return true, nil
}

func (r *reader) head(fh *os.File, size int64) (t *thread) {
	stop := errors.New("first line")
	if _, err := fh.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	_ = readLines(io.LimitReader(fh, size), maxLogLine, func(b []byte, _ int64) error {
		var l line
		if json.Unmarshal(b, &l) == nil && l.Type == "session_meta" {
			t = newThread(l)
		}
		return stop
	})
	return t
}

func (r *reader) read(ctx context.Context, f *logFile, st os.FileInfo) error {
	fh, err := os.Open(f.path)
	if err != nil {
		return nil // gone or not readable; try again at the next poll
	}
	defer fh.Close()
	size := st.Size()
	if f.info != nil && (size < f.offset || !os.SameFile(f.info, st)) { // replaced
		f.thread, f.info = nil, nil
		if r.state != nil {
			_ = r.state.Delete(f.key)
		}
	}
	fresh := f.thread == nil
	if fresh {
		if ok, err := r.open(ctx, fh, f, size); !ok {
			return err
		}
	}
	t := f.thread
	external, managed := r.src.resolve(t.root)
	c := &conversion{env: r.env, t: t, ext: external, managed: managed,
		session: event.SessionID(ID, r.env.MachineID, external)}
	if fresh && f.offset > 0 {
		// Read what was already reported again, to know the turn and what was said.
		if _, err := fh.Seek(0, io.SeekStart); err != nil {
			return nil
		}
		if err := readLines(io.LimitReader(fh, f.offset), maxLogLine, func(b []byte, _ int64) error {
			c.line(ctx, b)
			return ctx.Err()
		}); err != nil {
			return err
		}
	}
	if _, err := fh.Seek(f.offset, io.SeekStart); err != nil {
		return nil
	}
	var out []event.Event
	base, end := f.offset, f.offset
	flush := func() error {
		if len(out) > 0 {
			if err := r.emit(ctx, out...); err != nil {
				return err
			}
			out = out[:0]
		}
		f.offset = end
		if r.state != nil {
			return r.state.Set(f.key, strconv.FormatInt(end, 10))
		}
		return nil
	}
	err = readLines(io.LimitReader(fh, size-base), maxLogLine, func(b []byte, n int64) error {
		end = base + n
		for _, e := range c.line(ctx, b) {
			if e.Timestamp.Before(r.since) && e.Type != event.SessionStarted && e.Type != event.AgentStarted {
				continue
			}
			out = append(out, e)
		}
		if len(out) >= emitBatch {
			return flush()
		}
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	f.info = st
	return nil
}

// readLines calls f for each complete line, with the offset after it. A last line
// without a newline is left for later. Lines over limit are skipped.
func readLines(src io.Reader, limit int, f func(b []byte, end int64) error) error {
	r := bufio.NewReaderSize(src, 64<<10)
	var buf []byte
	var end int64
	skip := false
	for {
		part, err := r.ReadSlice('\n')
		end += int64(len(part))
		if len(buf)+len(part) > limit {
			skip, buf = true, nil
		}
		if !skip {
			buf = append(buf, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if skip {
			skip, buf = false, nil
			if err := f(nil, end); err != nil {
				return err
			}
			continue
		}
		if err := f(buf, end); err != nil {
			return err
		}
		if cap(buf) > 1<<20 {
			buf = nil
		}
		buf = buf[:0]
	}
}
