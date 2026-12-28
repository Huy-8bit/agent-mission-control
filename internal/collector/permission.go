package collector

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/redact"
	"missioncontrol/providers/contracts"
)

const (
	confirmMode = 20 * time.Second // for the provider's answer to a new mode
	maxEarly    = 8                // changes that wait for the start of a run
)

// modeChange is a change that was written and has no answer yet. It stays after the time
// is over, because a late answer still counts.
type modeChange struct {
	contracts.ModeChange
	timer *time.Timer
}

// withdrawn is why a held request ends when the permission mode changes.
type withdrawn struct{ mode string }

func (withdrawn) Error() string { return "the permission mode changed" }

// holds are the permission requests of a run that wait for a person.
type holds struct {
	mu      sync.Mutex
	open    map[*hold]bool
	changed time.Time // the last confirmed change
	mode    string
}

type hold struct {
	cancel  context.CancelCauseFunc
	settled chan struct{}
	back    bool // it was taken back; read it after settled
}

// add holds a request that began at a time. One that the provider asked under an older
// mode, but that comes only now, is taken back at once.
func (h *holds) add(began time.Time, cancel context.CancelCauseFunc) *hold {
	h.mu.Lock()
	defer h.mu.Unlock()
	x := &hold{cancel: cancel, settled: make(chan struct{})}
	if began.Before(h.changed) {
		cancel(withdrawn{h.mode})
		return x
	}
	if h.open == nil {
		h.open = map[*hold]bool{}
	}
	h.open[x] = true
	return x
}

func (h *holds) settle(x *hold) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.open, x)
	close(x.settled)
}

// withdraw takes every held request back and returns them.
func (h *holds) withdraw(mode string, at time.Time) (out []*hold) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changed, h.mode = at, mode
	for x := range h.open {
		x.cancel(withdrawn{mode})
		delete(h.open, x)
		out = append(out, x)
	}
	return out
}

// setMode gives a new permission mode to a run. The server checked too, but this machine
// decides. done gets the answer, unless an error is returned.
func (r *runner) setMode(id uuid.UUID, c contracts.ModeChange, done func(error)) error {
	r.mu.Lock()
	x, known, over, enabled := r.active[id], r.modes.has(c.ID), r.done.has(id), r.policy.Enabled
	r.mu.Unlock()
	if x != nil {
		x.in.mu.Lock()
		queued := x.in.queued[c.ID]
		x.in.mu.Unlock()
		if queued {
			return errQueued
		}
	}
	switch {
	case known:
		return errKnown
	case x == nil && over:
		return errEnded
	case x == nil:
		return errors.New("this run is not active on this machine")
	case x.spec.Assistant:
		return errors.New("a conversation with the assistant keeps its permission mode")
	case !enabled:
		return errors.New("execution is disabled in this collector's configuration")
	case !modeAllowed(c.Mode, x.name):
		return fmt.Errorf("permission mode %q is not allowed", c.Mode)
	}
	if l := x.name.Capabilities[contracts.LivePermissionMode].Level; l == "" || l == contracts.Unsupported {
		return errNoSwitch
	}
	in, j := &x.in, job{change: &c, done: done}
	in.mu.Lock()
	defer in.mu.Unlock()
	switch {
	case in.over || in.w != nil && !in.open:
		return errEnded
	case in.w == nil && len(in.early) < maxEarly:
		in.early = append(in.early, in.job(c.ID, j))
		return nil
	case in.w != nil && !in.switches:
		return errNoSwitch
	}
	select {
	case in.jobs <- in.job(c.ID, j): // a nil channel before the start takes nothing
		return nil
	default:
		delete(in.queued, c.ID)
		return errors.New("too many changes wait for this run")
	}
}

var errNoSwitch = errors.New("this provider cannot change the permission mode of a running agent")

func modeAllowed(mode string, d contracts.Descriptor) bool {
	return !bypassMode.MatchString(mode) && slices.ContainsFunc(d.ExecutionModes, func(m contracts.ExecutionMode) bool { return m.ID == mode })
}

// writeMode runs in the one goroutine that writes to the provider. The change does not
// keep the input open: a run that ends first never took it.
func (r *runner) writeMode(x *run, s contracts.ModeSwitcher, c contracts.ModeChange) error {
	r.mu.Lock()
	known := r.modes.has(c.ID)
	r.mu.Unlock()
	if known {
		return nil
	}
	b, err := s.EncodeMode(c)
	if err != nil {
		return err
	}
	in, m := &x.in, &modeChange{ModeChange: c}
	in.mu.Lock()
	if !in.open {
		in.mu.Unlock()
		return errEnded
	}
	in.changes[c.ID] = m // before the write, because the answer can come at once
	w := in.w
	in.mu.Unlock()
	if _, err := w.Write(b); err != nil {
		in.mu.Lock()
		delete(in.changes, c.ID)
		in.mu.Unlock()
		return errEnded
	}
	r.mu.Lock()
	r.modes.add(c.ID)
	r.mu.Unlock()
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.changes[c.ID] == m {
		m.timer = time.AfterFunc(r.confirm, func() { r.unconfirmed(x, m) })
	}
	return nil
}

func (r *runner) unconfirmed(x *run, m *modeChange) {
	// Under the lock, so that a late confirmation is always the later event.
	x.in.mu.Lock()
	defer x.in.mu.Unlock()
	if x.in.changes[m.ID] == m {
		r.permission(x, m.ModeChange, event.Permission{Status: event.PermissionFailed,
			Error: fmt.Sprintf("The provider did not confirm the new mode within %v. It is not known whether it took effect.", r.confirm)}, event.Measured, time.Now())
	}
}

// answers handles what the provider said about new modes. It runs in the output reader
// and must not wait for a held request.
func (r *runner) answers(x *run, s contracts.ModeSwitcher) {
	for _, res := range s.ModeResults() {
		in := &x.in
		in.mu.Lock()
		m := in.changes[res.ID]
		delete(in.changes, res.ID)
		if m != nil && m.timer != nil {
			m.timer.Stop()
		}
		in.mu.Unlock()
		if m == nil {
			continue
		}
		at := time.Now()
		if res.Error != "" {
			r.permission(x, m.ModeChange, event.Permission{Status: event.PermissionFailed, Error: redact.Cut(res.Error, 1000)}, event.Reported, at)
			continue
		}
		held := x.holds.withdraw(m.Mode, at)
		in.applying.Go(func() {
			n := 0
			for _, h := range held {
				if <-h.settled; h.back {
					n++
				}
			}
			r.permission(x, m.ModeChange, event.Permission{Status: event.PermissionApplied, Withdrawn: n}, event.Reported, at)
		})
	}
}

func (r *runner) permission(x *run, c contracts.ModeChange, p event.Permission, basis event.Basis, at time.Time) {
	p.ChangeID, p.From, p.To, p.By, p.Via = c.ID, c.From, c.Mode, c.By, c.Via
	e := r.newEvent(x, event.PermissionChanged, "permission:"+c.ID.String()+":"+p.Status)
	e.Basis, e.Timestamp = basis, at.UTC()
	e.Summary = "Permission mode changed to " + c.Mode
	if p.Status == event.PermissionFailed {
		e.Severity, e.Summary = event.Warn, "Permission mode not changed to "+c.Mode
	}
	e.SetPayload(p)
	if err := r.emit(x.ctx, e); err != nil {
		r.log.Error("cannot store an event", "error", err)
	}
	r.log.Info("permission mode", "execution", x.spec.ExecutionID, "mode", c.Mode, "status", p.Status, "withdrawn", p.Withdrawn)
}
