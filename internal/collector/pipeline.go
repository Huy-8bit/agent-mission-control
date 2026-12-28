package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/spool"
	"missioncontrol/internal/event"
	kb "missioncontrol/internal/knowledge"
	"missioncontrol/internal/redact"
)

const recentEvents = 50000

// recent remembers the last event IDs. It forgets in halves, so it needs no list.
type recent struct {
	cur, old map[uuid.UUID]struct{}
	limit    int
}

func newRecent(n int) *recent {
	return &recent{cur: map[uuid.UUID]struct{}{}, old: map[uuid.UUID]struct{}{}, limit: n}
}

func (r *recent) has(id uuid.UUID) bool {
	if _, ok := r.cur[id]; ok {
		return true
	}
	_, ok := r.old[id]
	return ok
}

func (r *recent) add(id uuid.UUID) {
	if len(r.cur) >= r.limit {
		r.old, r.cur = r.cur, map[uuid.UUID]struct{}{}
	}
	r.cur[id] = struct{}{}
}

// within reports whether path is dir or inside it. Both must be clean and absolute.
func within(path, dir string) bool {
	if path == dir {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return strings.HasPrefix(path, dir)
}

// pathFilter decides which directories may be observed.
type pathFilter struct{ include, exclude []string }

func newPathFilter(include, exclude []string) pathFilter {
	both := func(in []string) (out []string) {
		for _, p := range in {
			out = append(out, p)
			if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
				out = append(out, r)
			}
		}
		return out
	}
	return pathFilter{both(include), both(exclude)}
}

func (f pathFilter) active() bool { return len(f.include)+len(f.exclude) > 0 }

func matches(path string, list []string) bool {
	if path == "" {
		return false
	}
	path = filepath.Clean(path)
	real, err := filepath.EvalSymlinks(path)
	for _, d := range list {
		if within(path, d) || err == nil && within(real, d) {
			return true
		}
	}
	return false
}

func (f pathFilter) excluded(path string) bool { return matches(path, f.exclude) }

// covers is excluded that also ignores case, as the disks of macOS and Windows do. On
// another disk it can only refuse too much.
func (f pathFilter) covers(path string) bool { return f.excluded(path) || folded(path, f.exclude...) }

func folded(path string, list ...string) bool {
	if len(list) == 0 {
		return false
	}
	path = kb.PathKey(filepath.Clean(path))
	for _, d := range list {
		if within(path, kb.PathKey(d)) {
			return true
		}
	}
	return false
}

func (f pathFilter) allowed(cwd string) bool {
	return !f.excluded(cwd) && (len(f.include) == 0 || matches(cwd, f.include))
}

type managedSession struct{ execution, task uuid.UUID }

// pipeline takes normalized events to the spool: filter, redact, deduplicate, store.
type pipeline struct {
	machine uuid.UUID
	filter  pathFilter
	red     *redact.Redactor
	spool   *spool.Spool
	max     int64
	log     *slog.Logger

	mu      sync.Mutex
	seen    *recent
	allowed map[uuid.UUID]bool // by session, only if the filter is active
	managed map[uuid.UUID]managedSession
}

func newPipeline(c Config, sp *spool.Spool, red *redact.Redactor, log *slog.Logger) *pipeline {
	return &pipeline{
		machine: c.MachineID, filter: newPathFilter(c.IncludePaths, c.ExcludePaths), red: red, spool: sp,
		max: c.SpoolMaxBytes, log: log, seen: newRecent(recentEvents),
		allowed: map[uuid.UUID]bool{}, managed: map[uuid.UUID]managedSession{},
	}
}

func (p *pipeline) manage(session uuid.UUID, m managedSession) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.managed[session] = m
}

func (p *pipeline) release(session uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.managed, session)
}

// emitSlow is for bulk sources. It waits while the spool is more than half full, so
// that an import cannot push out live events.
func (p *pipeline) emitSlow(ctx context.Context, events ...event.Event) error {
	for p.spool.Stats().Bytes > p.max/2 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return p.emit(ctx, events...)
}

func (p *pipeline) emit(ctx context.Context, events ...event.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lines := make([][]byte, 0, len(events))
	ids := make([]uuid.UUID, 0, len(events))
	for i := range events {
		e := events[i]
		if !p.admit(&e) {
			continue
		}
		if err := p.red.Event(&e); err != nil {
			p.log.Warn("event dropped", "type", e.Type, "error", err)
			continue
		}
		if err := e.Validate(time.Now()); err != nil {
			p.log.Warn("event dropped", "type", e.Type, "error", err)
			continue
		}
		b, err := encodeEvent(&e)
		if err != nil {
			p.log.Warn("event dropped", "type", e.Type, "error", err)
			continue
		}
		lines = append(lines, b)
		ids = append(ids, e.EventID)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	fresh := lines[:0]
	for i, id := range ids {
		if !p.seen.has(id) {
			p.seen.add(id)
			fresh = append(fresh, lines[i])
		}
	}
	return p.spool.Append(fresh...)
}

func encodeEvent(e *event.Event) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte{'\n'}), nil
}

// admit fills common fields and applies the path filter. With a filter, events of a
// session whose directory is not known are dropped.
func (p *pipeline) admit(e *event.Event) bool {
	e.MachineID = p.machine
	if e.SchemaVersion == 0 {
		e.SchemaVersion = event.SchemaVersion
	}
	if e.Severity == "" {
		e.Severity = event.Info
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen.has(e.EventID) {
		return false
	}
	if e.SessionID == nil {
		return true
	}
	if m, ok := p.managed[*e.SessionID]; ok {
		if e.ExecutionID == nil {
			e.ExecutionID = event.Ptr(m.execution)
		}
		if e.TaskID == nil {
			e.TaskID = event.Ptr(m.task)
		}
		return true
	}
	if !p.filter.active() {
		return true
	}
	switch e.Type {
	case event.SessionStarted, event.SessionUpdated:
		var s event.Session
		if e.DecodePayload(&s) == nil && s.Cwd != "" {
			if len(p.allowed) > recentEvents {
				p.allowed = map[uuid.UUID]bool{}
			}
			p.allowed[*e.SessionID] = p.filter.allowed(s.Cwd)
		}
	case event.FileRead, event.FileModified:
		var f event.File
		if e.DecodePayload(&f) != nil || p.filter.excluded(f.Path) {
			return false
		}
	case event.ToolStarted, event.ToolCompleted, event.ToolFailed, event.ApprovalRequested:
		p.hideExcluded(e)
	}
	return p.allowed[*e.SessionID]
}

// hideExcluded removes the content of a tool call that works on an excluded path.
func (p *pipeline) hideExcluded(e *event.Event) {
	var m map[string]any
	if e.DecodePayload(&m) != nil {
		return
	}
	in, _ := m["input"].(map[string]any)
	paths, _ := in["files"].([]any) // a patch names every file that it changes
	for _, k := range []string{"file_path", "notebook_path", "path", "cwd"} {
		paths = append(paths, in[k])
	}
	for _, v := range paths {
		if s, _ := v.(string); s != "" && p.filter.excluded(s) {
			for _, k := range []string{"input", "input_summary", "output_excerpt", "error", "reason"} {
				delete(m, k)
			}
			if _, ok := m["action"]; ok {
				m["action"] = "Excluded path"
			}
			e.Summary = "Excluded path"
			e.Raw = nil
			e.SetPayload(m)
			return
		}
	}
}
