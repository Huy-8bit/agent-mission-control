package claudecode

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	maxSessions = 2000
	maxPending  = 50
)

type pendingApproval struct {
	id      uuid.UUID
	agent   string
	tool    string
	input   string // hash
	managed bool   // answered through Mission Control
}

// meta are the session facts that are announced when they change.
type meta struct{ cwd, branch, model, mode, version, entrypoint string }

type session struct {
	meta     meta
	metaAt   time.Time
	known    bool
	prompts  map[string]string // current prompt ID by agent
	turn     [2]string         // prompt ID and text of the first message of the turn
	waiting  bool
	pending  []pendingApproval
	children map[string]bool // sub-agents; true while running
	ended    bool
	lastUsed time.Time
}

// tracker holds what the channels of one session need from each other.
type tracker struct {
	mu sync.Mutex
	m  map[string]*session
}

func newTracker() *tracker { return &tracker{m: map[string]*session{}} }

// with runs f on a session under the lock. f must not block.
func (t *tracker) with(id string, f func(*session)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.m[id]
	if s == nil {
		if len(t.m) >= maxSessions {
			t.evict()
		}
		s = &session{prompts: map[string]string{}, children: map[string]bool{}}
		t.m[id] = s
	}
	s.lastUsed = time.Now()
	f(s)
}

func (t *tracker) evict() {
	limit := time.Now().Add(-time.Hour)
	for k, s := range t.m {
		if s.lastUsed.Before(limit) && len(s.pending) == 0 {
			delete(t.m, k)
		}
	}
	for k := range t.m { // still full: any will do, its facts are announced again
		if len(t.m) < maxSessions {
			break
		}
		delete(t.m, k)
	}
}

// update merges newer facts and reports whether something changed.
func (s *session) update(m meta, at time.Time) (meta, bool) {
	if s.known && at.Before(s.metaAt) {
		return s.meta, false
	}
	old := s.meta
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&s.meta.cwd, m.cwd)
	set(&s.meta.branch, m.branch)
	set(&s.meta.model, m.model)
	set(&s.meta.mode, m.mode)
	set(&s.meta.version, m.version)
	set(&s.meta.entrypoint, m.entrypoint)
	s.metaAt = at
	first := !s.known
	s.known = true
	return s.meta, first || s.meta != old
}

func (s *session) setPrompt(agent, id string) {
	if id == "" {
		return
	}
	if len(s.prompts) > 500 {
		clear(s.prompts)
	}
	s.prompts[agent] = id
}

// sameTurn reports whether a prompt is one more message of the current turn.
func (s *session) sameTurn(id, text string) bool {
	if id == "" || id != s.turn[0] {
		s.turn = [2]string{id, text}
		return false
	}
	return text != s.turn[1]
}

func (s *session) busy() bool {
	for _, running := range s.children {
		if running {
			return true
		}
	}
	return false
}
