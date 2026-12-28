package claudecode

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

const (
	maxLogLine   = 16 << 20
	rebuildBytes = 4 << 20 // read again before a stored offset, to find open calls
	recentLines  = 2 * time.Minute
	forgetAfter  = time.Hour
	emitBatch    = 100
)

// logFile is one session log, or the log of a sub-agent.
type logFile struct {
	path    string
	key     string // in the state store
	session string
	agent   string // empty for the main log
	offset  int64
	mod     time.Time
	opened  bool
	linked  bool // the parent of the agent is reported
	started bool
	since   time.Time // older events are not reported
}

type logReader struct {
	a      *Adapter
	env    contracts.Env
	state  contracts.StateStore // nil for an import
	emit   contracts.Emit
	files  map[string]*logFile
	convos map[string]*convo
	live   bool
	since  time.Time
}

func (a *Adapter) reader(env contracts.Env, state contracts.StateStore, emit contracts.Emit, since time.Time) *logReader {
	return &logReader{a: a, env: env, state: state, emit: emit, files: map[string]*logFile{}, convos: map[string]*convo{}, live: state != nil, since: since}
}

// Watch reads session logs and the session listing until ctx ends.
func (a *Adapter) Watch(ctx context.Context, env contracts.Env, state contracts.StateStore, emit contracts.Emit) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listing := make(chan struct{})
	go func() {
		defer close(listing)
		if on(a.cfg.PollListing) {
			a.pollListing(ctx, env, emit)
		}
	}()
	defer func() { cancel(); <-listing }()
	if !on(a.cfg.WatchLogs) {
		<-ctx.Done()
		return nil
	}
	r := a.reader(env, state, emit, time.Now().Add(-a.backfill()))
	var scanned time.Time
	for {
		if time.Since(scanned) >= a.dirPoll {
			r.scan(time.Now().Add(-a.backfill()))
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
		case <-time.After(a.filePoll):
		}
	}
}

// Import reads every log that changed after since, from its beginning.
func (a *Adapter) Import(ctx context.Context, env contracts.Env, since time.Time, emit contracts.Emit) error {
	r := a.reader(env, nil, emit, since)
	r.scan(since)
	return r.poll(ctx)
}

// scan finds the logs that changed after the given time.
func (r *logReader) scan(after time.Time) {
	root := filepath.Join(r.a.configDir, "projects")
	projects, err := os.ReadDir(root)
	if err != nil {
		return // not there yet, or not readable; the hooks still work
	}
	add := func(path, session, agent string, e os.DirEntry) {
		st, err := e.Info()
		if err != nil || !st.Mode().IsRegular() || st.ModTime().Before(after) || r.files[path] != nil {
			return
		}
		key, err := filepath.Rel(root, path)
		if err != nil {
			return
		}
		r.files[path] = &logFile{path: path, key: "log:" + filepath.ToSlash(key), session: session, agent: agent, since: r.since}
	}
	for _, p := range projects {
		if !p.IsDir() {
			continue
		}
		dir := filepath.Join(root, p.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if session, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok {
				add(filepath.Join(dir, e.Name()), session, "", e)
				continue
			}
			if !e.IsDir() {
				continue
			}
			sub := filepath.Join(dir, e.Name(), "subagents")
			agents, err := os.ReadDir(sub)
			if err != nil {
				continue
			}
			for _, f := range agents {
				name, ok := strings.CutSuffix(f.Name(), ".jsonl")
				if id, isAgent := strings.CutPrefix(name, "agent-"); ok && isAgent {
					add(filepath.Join(sub, f.Name()), e.Name(), id, f)
				}
			}
		}
	}
	for path, f := range r.files { // quiet files are found again by the next scan
		if f.opened && !f.mod.IsZero() && f.mod.Before(after) {
			delete(r.files, path)
		}
	}
	used := map[string]bool{}
	for _, f := range r.files {
		used[f.session] = true
	}
	for id := range r.convos {
		if !used[id] {
			delete(r.convos, id)
		}
	}
}

// poll reads what is new. Main logs come first, because they name the parents.
func (r *logReader) poll(ctx context.Context) error {
	order := make([]*logFile, 0, len(r.files))
	for _, f := range r.files {
		order = append(order, f)
	}
	sort.Slice(order, func(i, j int) bool {
		if (order[i].agent == "") != (order[j].agent == "") {
			return order[i].agent == ""
		}
		return order[i].path < order[j].path
	})
	for _, f := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, err := os.Stat(f.path)
		if err != nil {
			delete(r.files, f.path)
			if r.state != nil && errors.Is(err, os.ErrNotExist) {
				_ = r.state.Delete(f.key)
			}
			continue
		}
		if f.opened && st.Size() == f.offset && st.ModTime().Equal(f.mod) {
			continue
		}
		if err := r.read(ctx, f, st.Size()); err != nil {
			return err
		}
		f.mod = st.ModTime()
	}
	return nil
}

func (r *logReader) convo(session string) *convo {
	c := r.convos[session]
	if c == nil {
		c = r.a.convo(r.env, event.SourceLog)
		if r.live {
			c.recent = func(t time.Time) bool { return time.Since(t) < recentLines }
		}
		r.convos[session] = c
	}
	return c
}

func (r *logReader) read(ctx context.Context, f *logFile, size int64) error {
	fh, err := os.Open(f.path)
	if err != nil {
		return nil // gone or not readable; try again at the next poll
	}
	defer fh.Close()
	c := r.convo(f.session)
	if !f.opened {
		if r.state != nil {
			if v, ok := r.state.Get(f.key); ok {
				f.offset, _ = strconv.ParseInt(v, 10, 64)
			}
		}
		if f.offset > size || f.offset < 0 {
			f.offset = 0
		}
		if f.offset > 0 {
			r.rebuild(ctx, fh, f, c)
			f.started = true
		}
		f.opened = true
	}
	if size < f.offset {
		f.offset = 0 // the file was replaced
	}
	if size == f.offset {
		return nil
	}
	if _, err := fh.Seek(f.offset, io.SeekStart); err != nil {
		return nil
	}
	var out []event.Event
	base := f.offset
	flush := func(end int64) error {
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
	end := base
	err = readLines(io.LimitReader(fh, size-base), maxLogLine, func(b []byte, n int64) error {
		end = base + n
		for _, e := range r.line(ctx, f, c, b) {
			if e.Timestamp.Before(f.since) && e.Type != event.SessionStarted && e.Type != event.AgentStarted {
				if e.Type == event.SessionUpdated { // announce the facts again later
					r.a.sessions.with(f.session, func(x *session) { x.known = false })
				}
				delete(c.models, f.agent)
				continue
			}
			out = append(out, e)
		}
		if len(out) >= emitBatch {
			return flush(end)
		}
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	return flush(end)
}

func (r *logReader) line(ctx context.Context, f *logFile, c *convo, b []byte) (out []event.Event) {
	if !f.started && f.agent == "" {
		if !relevant(b) {
			return nil
		}
		var l line
		if json.Unmarshal(b, &l) == nil && l.session() == f.session && !l.at().IsZero() && l.Cwd != "" {
			f.started = true
			s := r.a.scope(r.env, f.session, "", event.SourceLog, l.at())
			out = s.started(ctx, meta{cwd: l.Cwd, branch: l.GitBranch, version: l.Version, entrypoint: l.Entrypoint, mode: l.Mode}, event.Session{})
		}
	}
	out = append(out, c.logLine(ctx, b)...)
	if f.agent != "" && !f.linked {
		out = append(out, r.link(f, c)...)
	}
	return out
}

// link reports the parent of a sub-agent from the small file next to its log.
func (r *logReader) link(f *logFile, c *convo) []event.Event {
	f.linked = true // one attempt per process; the hooks and the main log know it too
	b, err := os.ReadFile(strings.TrimSuffix(f.path, ".jsonl") + ".meta.json")
	if err != nil || len(b) > 1<<20 {
		return nil
	}
	var m struct {
		AgentType   string `json:"agentType"`
		Description string `json:"description"`
		ToolUseID   string `json:"toolUseId"`
		SpawnDepth  int    `json:"spawnDepth"`
		// Its model is the one that was asked for, such as "inherit", and not a fact.
	}
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	st, err := os.Stat(f.path)
	if err != nil {
		return nil
	}
	caller, known := c.callers[m.ToolUseID]
	if !known && m.SpawnDepth == 1 {
		known = true // started by the main agent
	}
	s := r.a.scope(r.env, f.session, caller, event.SourceLog, st.ModTime())
	in := toolInput{SubagentType: m.AgentType, Description: m.Description}
	if known && caller != f.agent {
		return []event.Event{s.child(f.agent, in)}
	}
	s.agent = f.agent
	return []event.Event{s.event(event.AgentUpdated, "agent:"+f.agent+":meta", "", event.Agent{Name: m.Description, AgentType: m.AgentType})}
}

// rebuild reads the lines before the stored offset again, to know the open calls and
// the current prompt. It reports nothing, except that facts are announced again.
func (r *logReader) rebuild(ctx context.Context, fh *os.File, f *logFile, c *convo) {
	from := max(0, f.offset-rebuildBytes)
	if _, err := fh.Seek(from, io.SeekStart); err != nil {
		return
	}
	recent := c.recent
	c.recent = func(time.Time) bool { return false }
	defer func() { c.recent = recent }()
	first := from > 0
	_ = readLines(io.LimitReader(fh, f.offset-from), maxLogLine, func(b []byte, _ int64) error {
		if first { // probably cut in the middle
			first = false
			return nil
		}
		c.logLine(ctx, b)
		return ctx.Err()
	})
	r.a.sessions.with(f.session, func(x *session) { x.known = false })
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
