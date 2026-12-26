package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

const listTimeout = 15 * time.Second

// listed is one entry of "claude agents --json".
type listed struct {
	PID        int    `json:"pid"`
	Cwd        string `json:"cwd"`
	Kind       string `json:"kind"`
	SessionID  string `json:"sessionId"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor"`
}

func parseListing(b []byte) ([]listed, error) {
	var out []listed
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("session listing: %w", err)
	}
	return out, nil
}

func (a *Adapter) list(ctx context.Context) ([]listed, error) {
	path, err := a.find()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "agents", "--json")
	cmd.Env, cmd.Dir = a.environ(), a.home
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("session listing: %w", err)
	}
	return parseListing(bytes.TrimSpace(out))
}

func (l listed) state() (status, waitingFor string) {
	switch l.Status {
	case "busy":
		return event.SessionActive, ""
	case "idle":
		return event.SessionIdle, ""
	case "waiting":
		w := strings.ToLower(l.WaitingFor)
		if strings.Contains(w, "permission") || strings.Contains(w, "approv") {
			return event.SessionWaiting, l.WaitingFor
		}
		return event.SessionIdle, l.WaitingFor
	}
	return "", l.WaitingFor
}

// pollListing reports changes between successful listings.
func (a *Adapter) pollListing(ctx context.Context, env contracts.Env, emit contracts.Emit) {
	last := map[string]listed{}
	for {
		at := time.Now() // the answer describes this moment, not the end of the call
		now, err := a.list(ctx)
		if err == nil {
			var ev []event.Event
			last, ev = a.compare(ctx, env, last, now, at)
			a.mu.Lock()
			a.live, a.liveAt = a.live[:0:0], time.Now()
			for id := range last {
				a.live = append(a.live, id)
			}
			a.mu.Unlock()
			if len(ev) > 0 && emit(ctx, ev...) != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.listPoll):
		}
	}
}

func (a *Adapter) compare(ctx context.Context, env contracts.Env, last map[string]listed, now []listed, at time.Time) (map[string]listed, []event.Event) {
	next := make(map[string]listed, len(now))
	var out []event.Event
	for _, l := range now {
		if l.SessionID == "" || len(l.SessionID) > 256 {
			continue
		}
		next[l.SessionID] = l
		if old, ok := last[l.SessionID]; ok && old == l {
			continue
		}
		s := a.scope(env, l.SessionID, "", event.SourceProcess, at)
		out = append(out, s.facts(ctx, meta{cwd: l.Cwd})...)
		status, waiting := l.state()
		a.sessions.with(l.SessionID, func(x *session) { x.ended = false })
		out = append(out, s.event(event.SessionUpdated, "session:listing:"+s.stamp(), "", event.Session{
			Status: status, WaitingFor: waiting, Title: clip(l.Name, 500), Cwd: l.Cwd, PID: l.PID}))
	}
	for id := range last {
		if _, ok := next[id]; ok {
			continue
		}
		ended := false
		a.sessions.with(id, func(x *session) { ended, x.ended = x.ended, true })
		if ended {
			continue // the provider said so itself
		}
		s := a.scope(env, id, "", event.SourceProcess, at)
		e := s.event(event.SessionEnded, "session:end:"+s.stamp(), "Session ended", event.Session{Status: event.SessionEndedSt, EndReason: "process not listed"})
		e.Basis = event.Inferred
		out = append(out, e)
	}
	return next, out
}

// LiveSessions returns the last listing if it is fresh.
func (a *Adapter) LiveSessions() ([]string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.liveAt.IsZero() || time.Since(a.liveAt) > 2*a.listPoll+listTimeout {
		return nil, false
	}
	return append([]string{}, a.live...), true
}
