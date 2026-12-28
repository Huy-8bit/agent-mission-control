package server

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
)

type workerState struct {
	Name      string     `json:"name"`
	LastRunAt *time.Time `json:"last_run_at"`
	LastError *string    `json:"last_error"`
}

type workerStates struct {
	mu sync.Mutex
	m  map[string]*workerState
}

func (w *workerStates) set(name string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now().UTC()
	st := &workerState{Name: name, LastRunAt: &now}
	if err != nil {
		e := err.Error()
		st.LastError = &e
	}
	w.m[name] = st
}

func (w *workerStates) list() []workerState {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []workerState{}
	for _, s := range w.m {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RunWorkers runs the periodic jobs until ctx ends. Each job is safe to repeat.
func (s *Server) RunWorkers(ctx context.Context) {
	jobs := []struct {
		name  string
		every time.Duration
		f     func(context.Context) error
	}{
		{"stale_sessions", 30 * time.Second, s.staleSessions},
		{"execution_leases", 10 * time.Second, s.leases},
		{"approval_expiry", 5 * time.Second, s.expireApprovals},
		{"machines", 10 * time.Second, s.offlineMachines},
		{"messages", 2 * time.Second, s.deliverMessages},
		{"permission_modes", 2 * time.Second, s.settlePermissions},
		{"power", 2 * time.Second, s.settlePower},
		{"retention", time.Hour, s.Retention},
		{"attachments", time.Hour, s.cleanAttachments},
		{"knowledge", 2 * time.Second, s.settleKnowledge},
		{"knowledge_clean", 10 * time.Minute, s.cleanKnowledge},
		{"knowledge_check", 5 * time.Minute, s.refreshKnowledge},
	}
	var wg sync.WaitGroup
	if b := newTelegram(s); b != nil {
		wg.Add(1)
		go func() { defer wg.Done(); b.run(ctx) }()
	}
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTimer(time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
				err := j.f(ctx)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					s.log.Error("worker failed", "worker", j.name, "error", err)
				}
				s.workers.set(j.name, err)
				t.Reset(j.every)
			}
		}()
	}
	wg.Wait()
}

// staleSessions marks open sessions that show no sign of life. The time of the state is
// the last sign of life, so a late event about anything newer still wins.
func (s *Server) staleSessions(ctx context.Context) error {
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE sessions SET status = 'STALE', status_basis = 'inferred', waiting_for = NULL, status_at = greatest(status_at, last_activity_at)
WHERE status IN ('ACTIVE', 'IDLE', 'WAITING_FOR_APPROVAL') AND greatest(last_activity_at, live_at) < now() - make_interval(mins => $1) RETURNING id`, settings.StaleAfterMin)
		if err != nil {
			return err
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return err
		}
		// An old step that arrives late, as in an import, can wake an agent of a session that is over.
		if rows, err = tx.Query(ctx, `SELECT DISTINCT a.session_id FROM agents a JOIN sessions s ON s.id = a.session_id
WHERE a.status = 'RUNNING' AND s.status IN ('STALE', 'ENDED') AND greatest(a.last_activity_at, a.status_at) < now() - make_interval(mins => $1)`, settings.StaleAfterMin); err != nil {
			return err
		}
		late, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		if ids = append(ids, late...); len(ids) == 0 {
			return nil
		}
		for _, q := range []string{
			`UPDATE agents SET status = 'UNKNOWN', status_basis = 'inferred', activity = NULL WHERE session_id = ANY($1) AND status IN ('RUNNING', 'IDLE')`,
			`UPDATE tool_calls SET status = 'UNKNOWN' WHERE session_id = ANY($1) AND status = 'RUNNING'`,
			`UPDATE approvals SET status = 'EXPIRED', resolved_at = now(), resolution_reason = 'The session shows no activity' WHERE session_id = ANY($1) AND status = 'PENDING'`,
		} {
			if _, err := tx.Exec(ctx, q, ids); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || len(ids) == 0 {
		return err
	}
	if err := s.in.SyncSessions(ctx, ids); err != nil {
		return err
	}
	s.changed("sessions", "agents", "tool_calls", "approvals")
	return nil
}

// leases returns work that no collector took, and closes runs whose machine is gone.
func (s *Server) leases(ctx context.Context) error {
	tag, err := s.pool.Exec(ctx, `UPDATE executions SET status = 'QUEUED', lease_until = NULL WHERE status = 'DISPATCHED' AND accepted_at IS NULL AND lease_until < now() AND cancel_requested_at IS NULL`)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		s.changed("executions")
		s.hub.Wake("commands")
	}
	rows, err := s.pool.Query(ctx, `UPDATE executions e SET status = CASE WHEN e.accepted_at IS NULL THEN 'CANCELLED' ELSE 'INTERRUPTED' END, status_basis = 'inferred', ended_at = now(),
 status_reason = CASE WHEN e.accepted_at IS NULL THEN 'Cancelled before it started' ELSE 'The machine has not reported for 15 minutes. The run may still be active there.' END
FROM machines m WHERE m.id = e.machine_id AND (
 e.status IN ('DISPATCHED', 'RUNNING') AND e.accepted_at IS NOT NULL AND m.last_seen_at < now() - interval '15 minutes'
 OR e.status = 'DISPATCHED' AND e.accepted_at IS NULL AND e.cancel_requested_at IS NOT NULL AND e.lease_until < now()) RETURNING e.id`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.in.SyncExecution(ctx, id); err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		s.changed("executions", "tasks")
	}
	return nil
}

// expireApprovals closes requests that nobody answered. The collector denies them on
// its own clock; this only keeps the record right.
func (s *Server) expireApprovals(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT a.id, s.id, s.provider, s.machine_id, s.external_id, a.execution_id, a.tool_name FROM approvals a JOIN sessions s ON s.id = a.session_id
WHERE a.status = 'PENDING' AND a.expires_at < now() - interval '2 seconds' LIMIT 100`)
	if err != nil {
		return err
	}
	var events []*event.Event
	var id, sid, machine uuid.UUID
	var provider, ext, tool string
	var exec *uuid.UUID
	_, err = pgx.ForEachRow(rows, []any{&id, &sid, &provider, &machine, &ext, &exec, &tool}, func() error {
		ev := s.ownEvent(event.ApprovalResolved, event.Measured)
		ev.Source = event.SourceServer
		ev.Provider, ev.MachineID, ev.SessionID, ev.External.Session = provider, machine, event.Ptr(sid), ext
		if exec != nil {
			ev.ExecutionID = event.Ptr(*exec)
		}
		ev.CorrelationID, ev.Summary = "approval:"+id.String(), tool+": expired"
		ev.SetPayload(event.ApprovalResolution{ApprovalID: id, Status: event.ApprovalExpired, Reason: "Nobody answered in time"})
		events = append(events, ev)
		return nil
	})
	if err != nil || len(events) == 0 {
		return err
	}
	return s.in.SubmitOwn(ctx, events...)
}

func (s *Server) offlineMachines(ctx context.Context) error {
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `UPDATE machines SET offline_notified = true WHERE NOT virtual AND NOT offline_notified AND last_seen_at < now() - interval '2 minutes' RETURNING id, display_name, last_seen_at`)
	if err != nil {
		return err
	}
	type gone struct {
		ID   uuid.UUID
		Name string
		Seen time.Time
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[gone])
	if err != nil || len(list) == 0 {
		return err
	}
	if settings.Notify["machine_offline"] {
		for _, m := range list {
			if _, err := s.pool.Exec(ctx, `INSERT INTO notifications (id, kind, severity, title, body, link) VALUES ($1, 'machine_offline', 'warn', $2, $3, '/machines')`,
				uuid.New(), "Machine offline: "+m.Name, "Last seen "+m.Seen.UTC().Format(time.RFC3339)); err != nil {
				return err
			}
		}
	}
	s.changed("machines", "providers", "notifications")
	return nil
}

const retentionBatch = 5000

// Retention removes old history in small steps. Sessions, agents, tasks and usage stay.
func (s *Server) Retention(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM login_codes WHERE expires_at < now()`); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM web_sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return err
	}
	loop := func(sql string, args ...any) error {
		for {
			tag, err := s.pool.Exec(ctx, sql, args...)
			if err != nil || tag.RowsAffected() < retentionBatch {
				return err
			}
		}
	}
	raw := time.Now().AddDate(0, 0, -settings.RawRetentionDays)
	if err := loop(`UPDATE events SET raw = NULL WHERE seq IN (SELECT seq FROM events WHERE raw IS NOT NULL AND received_at < $1 LIMIT $2)`, raw, retentionBatch); err != nil {
		return err
	}
	if settings.RetentionDays == 0 {
		return nil
	}
	cut := time.Now().AddDate(0, 0, -settings.RetentionDays)
	var any bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE occurred_at < $1)`, cut).Scan(&any); err != nil {
		return err
	}
	if any { // recorded first: a crash in the middle must still be known to replay
		if _, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('events_removed_before', to_jsonb($1::timestamptz)) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, cut); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`DELETE FROM events WHERE seq IN (SELECT seq FROM events WHERE occurred_at < $1 LIMIT $2)`,
		`DELETE FROM tool_calls WHERE id IN (SELECT id FROM tool_calls WHERE at < $1 LIMIT $2)`,
		`DELETE FROM file_changes WHERE id IN (SELECT id FROM file_changes WHERE at < $1 LIMIT $2)`,
		`DELETE FROM dead_letters WHERE id IN (SELECT id FROM dead_letters WHERE received_at < $1 LIMIT $2)`,
		`DELETE FROM notifications WHERE id IN (SELECT id FROM notifications WHERE created_at < $1 LIMIT $2)`,
		`DELETE FROM artifacts WHERE id IN (SELECT id FROM artifacts WHERE created_at < $1 LIMIT $2)`,
	} {
		if err := loop(q, cut, retentionBatch); err != nil {
			return err
		}
	}
	return nil
}
