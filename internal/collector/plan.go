package collector

import (
	"context"
	"time"

	"missioncontrol/providers/contracts"
)

const planEvery = 5 * time.Minute

// planUsage is the last reading of one provider. After a failure the old limits stay,
// with their own time.
type planUsage struct {
	Provider  string                `json:"provider"`
	CheckedAt time.Time             `json:"checked_at"`
	ReadAt    *time.Time            `json:"read_at"` // when the limits were read; nil: never
	Reason    string                `json:"reason,omitempty"`
	Limits    []contracts.PlanLimit `json:"limits"`
}

func (d *Daemon) readPlans(ctx context.Context) {
	for _, id := range d.order {
		p, ok := d.adapters[id].(contracts.PlanReporter)
		if !ok {
			continue
		}
		limits, reason := p.PlanUsage(ctx)
		if ctx.Err() != nil {
			return
		}
		d.planMu.Lock()
		u, now := d.plans[id], time.Now().UTC()
		u.Provider, u.CheckedAt, u.Reason = id, now, reason
		if reason == "" {
			u.ReadAt, u.Limits = &now, limits
		} else if u.Limits == nil {
			u.Limits = []contracts.PlanLimit{}
		}
		d.plans[id] = u
		d.planMu.Unlock()
		if reason != "" {
			d.log.Debug("the limits of the plan are not known", "provider", id, "reason", reason)
		}
	}
}

func (d *Daemon) planUsage() (out []planUsage) {
	d.planMu.Lock()
	defer d.planMu.Unlock()
	for _, id := range d.order {
		if u, ok := d.plans[id]; ok {
			out = append(out, u)
		}
	}
	return out
}
