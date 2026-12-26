package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/event"
)

var ErrPartial = errors.New("retention has removed old events, so a replay would lose what they said; use --allow-partial to accept this")

// Replay rebuilds the derived tables from the stored events, in one transaction. What a
// person decided, executions and the content of artifacts are not derived and stay.
func Replay(ctx context.Context, pool *pgxpool.Pool, allowPartial bool) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var partial bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM settings WHERE key = 'events_removed_before')`).Scan(&partial); err != nil {
			return err
		}
		if partial && !allowPartial {
			return ErrPartial
		}
		for _, q := range []string{
			`DELETE FROM tool_calls`, `DELETE FROM file_changes`, `DELETE FROM usage_records`, `DELETE FROM approvals`, `DELETE FROM agents`,
			`DELETE FROM task_sessions WHERE basis = 'inferred'`,
			`UPDATE sessions SET simulated = false, title = NULL, title_at = NULL, first_prompt = NULL, first_prompt_at = NULL, cwd = NULL, branch = NULL, commit = NULL,
 is_worktree = false, meta_at = '-infinity', model = NULL, permission_mode = NULL, entrypoint = NULL, client_version = NULL, pid = NULL, status = 'UNKNOWN',
 status_basis = 'inferred', status_at = '-infinity', waiting_for = NULL, end_reason = NULL, started_at = NULL, ended_at = NULL, last_activity_at = '-infinity'
 WHERE EXISTS (SELECT 1 FROM events e WHERE e.session_id = sessions.id)`,
			`UPDATE tasks SET status = CASE origin WHEN 'inferred' THEN 'UNKNOWN' ELSE 'READY' END, status_basis = 'inferred', status_reason = NULL, status_at = '-infinity',
 completed_at = NULL, started_at = NULL, title_at = CASE origin WHEN 'discovered' THEN '-infinity'::timestamptz END WHERE origin IN ('inferred', 'discovered') AND status_basis <> 'user'
 AND NOT EXISTS (SELECT 1 FROM executions x WHERE x.task_id = tasks.id)`,
			`DECLARE replay CURSOR FOR SELECT received_at, jsonb_strip_nulls(jsonb_build_object('event_id', event_id, 'schema_version', schema_version, 'event_type', event_type,
 'timestamp', occurred_at, 'provider', provider, 'machine_id', machine_id, 'session_id', session_id, 'task_id', task_id, 'agent_id', agent_id,
 'parent_agent_id', parent_agent_id, 'execution_id', execution_id, 'correlation_id', correlation_id, 'causation_id', causation_id, 'external', external,
 'source', source, 'basis', basis, 'severity', severity, 'simulated', simulated, 'summary', summary)) || jsonb_build_object('payload', payload)
 FROM events ORDER BY occurred_at, seq`,
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		p := newProjection(ctx, tx)
		p.replay = true
		for {
			rows, err := tx.Query(ctx, `FETCH 2000 FROM replay`)
			if err != nil {
				return err
			}
			var items []*item
			var at time.Time
			var body json.RawMessage
			if _, err := pgx.ForEachRow(rows, []any{&at, &body}, func() error {
				ev := new(event.Event)
				if err := json.Unmarshal(body, ev); err != nil {
					return err
				}
				items = append(items, &item{ev: ev, received: at,
					trusted: ev.Source == event.SourceAPI || ev.Source == event.SourceServer || ev.Source == event.SourceMCP})
				return nil
			}); err != nil {
				return err
			}
			if len(items) == 0 {
				break
			}
			if err := p.apply(items); err != nil {
				return err
			}
			n += len(items)
		}
		return p.sync()
	})
	return n, err
}
