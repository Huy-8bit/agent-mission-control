package server

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/providers/contracts"
)

// The limits of an account's plan come from the provider's own program, through the
// heartbeat. The server never sees a login. Tokens from the logs stand next to them as an
// estimate: they cover one machine only, and nobody can work out a percentage from them.

// planStale is the age after which a reading is no longer shown as the present state.
const planStale = 15 * time.Minute

type planLimit struct {
	Kind             string     `json:"kind"`
	Scope            *string    `json:"scope"`
	UsedPercent      *float64   `json:"used_percent"`
	RemainingPercent *float64   `json:"remaining_percent"`
	ResetsAt         *time.Time `json:"resets_at"`
	// WasReset: the limit has started again since the reading, so its use is not known.
	WasReset bool `json:"was_reset"`
}

type localTokens struct {
	Window              string    `json:"window"` // session or weekly
	Basis               string    `json:"basis"`  // always estimated
	From                time.Time `json:"from"`
	InputTokens         int64     `json:"input_tokens"`
	OutputTokens        int64     `json:"output_tokens"`
	CacheReadTokens     int64     `json:"cache_read_tokens"`
	CacheCreationTokens int64     `json:"cache_creation_tokens"`
}

type accountUsage struct {
	Provider         string      `json:"provider"`
	ProviderName     string      `json:"provider_name"`
	MachineID        uuid.UUID   `json:"machine_id"`
	MachineName      string      `json:"machine_name"`
	MachineConnected bool        `json:"machine_connected"`
	Supported        bool        `json:"supported"`
	ReadAt           *time.Time  `json:"read_at"`
	Stale            bool        `json:"stale"`
	Reason           *string     `json:"reason"` // why the last reading gave nothing
	Limits           []planLimit `json:"limits"`
	// LocalTokens leaves a window out when the logs have nothing about it.
	LocalTokens []localTokens `json:"local_tokens"`
}

type reportedPlan struct {
	Provider string                `json:"provider"`
	ReadAt   *time.Time            `json:"read_at"`
	Reason   string                `json:"reason"`
	Limits   []contracts.PlanLimit `json:"limits"`
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) error {
	out, err := s.planUsage(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

type usageReport struct {
	Items []accountUsage `json:"items"`
}

// planUsage lists the installed providers, of connected machines first.
func (s *Server) planUsage(ctx context.Context) (*usageReport, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.provider, p.descriptor ->> 'name', m.id, m.display_name, amc_machine_connected(m.last_seen_at),
 coalesce(p.descriptor -> 'capabilities' -> 'plan_usage' ->> 'level', 'unsupported') <> 'unsupported',
 CASE WHEN jsonb_typeof(m.health -> 'plan_usage') = 'array' THEN m.health -> 'plan_usage' ELSE '[]' END
FROM machine_providers p JOIN machines m ON m.id = p.machine_id
WHERE NOT m.virtual AND p.installed AND NOT coalesce((p.descriptor ->> 'simulated')::boolean, false)
ORDER BY amc_machine_connected(m.last_seen_at) DESC, m.display_name, p.provider`)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	out := &usageReport{Items: []accountUsage{}}
	var u accountUsage
	var all []reportedPlan
	_, err = pgx.ForEachRow(rows, []any{&u.Provider, &u.ProviderName, &u.MachineID, &u.MachineName, &u.MachineConnected, &u.Supported, &all}, func() error {
		x := u
		x.Limits, x.LocalTokens = []planLimit{}, []localTokens{}
		if i := slices.IndexFunc(all, func(p reportedPlan) bool { return p.Provider == u.Provider }); i >= 0 {
			x.read(all[i], now)
		}
		all = nil
		out.Items = append(out.Items, x)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range out.Items {
		if err := s.localTokens(ctx, &out.Items[i], now); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (u *accountUsage) read(p reportedPlan, now time.Time) {
	if u.ReadAt = p.ReadAt; p.ReadAt != nil {
		u.Stale = now.Sub(*p.ReadAt) > planStale
	}
	if p.Reason != "" {
		u.Reason = &p.Reason
	}
	for _, l := range p.Limits {
		x := planLimit{Kind: l.Kind, UsedPercent: l.UsedPercent, ResetsAt: l.ResetsAt}
		if l.Scope != "" {
			x.Scope = &l.Scope
		}
		if l.ResetsAt != nil && !l.ResetsAt.After(now) {
			x.WasReset, x.UsedPercent = true, nil
		}
		if x.UsedPercent != nil {
			left := max(0, 100-*x.UsedPercent)
			x.RemainingPercent = &left
		}
		u.Limits = append(u.Limits, x)
	}
}

// localTokens adds up what the logs of the machine say about the windows of the limits.
func (s *Server) localTokens(ctx context.Context, u *accountUsage, now time.Time) error {
	for _, w := range []struct {
		name string
		long time.Duration
	}{{"session", 5 * time.Hour}, {"weekly", 7 * 24 * time.Hour}} {
		t := localTokens{Window: w.name, Basis: "estimated", From: now.Add(-w.long)}
		for _, l := range u.Limits {
			if l.Kind == w.name && l.ResetsAt != nil && !l.WasReset {
				t.From = l.ResetsAt.Add(-w.long)
			}
		}
		var n int
		if err := s.pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(r.input_tokens), 0)::bigint, coalesce(sum(r.output_tokens), 0)::bigint, coalesce(sum(r.cache_read_tokens), 0)::bigint, coalesce(sum(r.cache_creation_tokens), 0)::bigint
FROM usage_records r JOIN sessions s ON s.id = r.session_id WHERE s.machine_id = $1 AND s.provider = $2 AND r.at >= $3`, u.MachineID, u.Provider, t.From).
			Scan(&n, &t.InputTokens, &t.OutputTokens, &t.CacheReadTokens, &t.CacheCreationTokens); err != nil {
			return err
		}
		if n > 0 {
			u.LocalTokens = append(u.LocalTokens, t)
		}
	}
	return nil
}
