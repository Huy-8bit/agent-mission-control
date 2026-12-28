package ingest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
)

// A change of the permission mode is what a person decided, so it lives in its own table
// and a replay leaves it alone. The machine only reports what became of it.

// modeRef is what the server knows about a change. The words of the machine do not count.
type modeRef struct {
	execution        uuid.UUID
	from             *string
	to, by, via      string
	fromName, toName string
}

// A change can be meant for a workflow. Its run that works decides: with the outcome, in the
// same transaction, the workflow, its other stages and their waiting runs get the mode too, and
// a failure changes nothing anywhere. When several stages work, each one decides for itself and
// the first success brings the mode to the rest.
const (
	qModeRuns = `SELECT 1 FROM executions e WHERE e.id = (SELECT execution_id FROM permission_changes WHERE id = $1)
 OR e.status = 'QUEUED' AND e.task_id IN (SELECT t.id FROM permission_changes c JOIN tasks t ON t.parent_task_id = c.task_id AND t.stage IS NOT NULL WHERE c.id = $1) ORDER BY e.id FOR UPDATE`
	qModeTasks = `SELECT 1 FROM tasks WHERE id IN (SELECT t.id FROM permission_changes c JOIN tasks t ON t.id = c.task_id OR t.parent_task_id = c.task_id AND t.stage IS NOT NULL WHERE c.id = $1) ORDER BY id FOR UPDATE`

	qModeSettle = `WITH n AS (UPDATE permission_changes SET status = $3, error = NULL, withdrawn = $4, resolved_at = $5, announced = $6
  WHERE id = $1 AND execution_id = $2 AND (status = 'PENDING' OR $3 = 'APPLIED' AND status <> 'APPLIED') RETURNING *),
 c AS (SELECT n.*, e.provider, e.task_id AS run_task, true AS runs FROM n JOIN executions e ON e.id = n.execution_id),` + modeCarry
	qModeNew = `WITH n AS (INSERT INTO permission_changes (id, task_id, execution_id, from_mode, to_mode, requested_by, via, status, approval_id, requested_at, resolved_at)
  VALUES ($1, $2, $3, nullif($4, ''), $5, $6, $7, $8, $9, $10, CASE WHEN $8 <> 'PENDING' THEN clock_timestamp() END) RETURNING *),
 c AS (SELECT n.*, $11::text AS provider, (SELECT task_id FROM executions WHERE id = n.execution_id) AS run_task, $12::boolean AS runs FROM n),` + modeCarry
	qModeFailed = `UPDATE permission_changes SET status = 'FAILED', error = nullif($3, ''), withdrawn = $4, resolved_at = $5, announced = $6
WHERE id = $1 AND execution_id = $2 AND status = 'PENDING'`

	// modeCarry gives the mode of c to all that it is meant for, if c counts, and writes a line
	// for each stage that got it this way. What a newer change decided stays. A waiting run
	// that is just being claimed is not waited for: its stage gets the mode from its next run.
	modeCarry = `
 own AS (UPDATE executions e SET config = jsonb_set(e.config, '{permission_mode}', to_jsonb(c.to_mode)),
   spec = CASE e.status WHEN 'QUEUED' THEN jsonb_set(e.spec, '{permission_mode}', to_jsonb(c.to_mode)) ELSE e.spec END
  FROM c WHERE e.id = c.execution_id AND c.status = 'APPLIED'
   AND NOT EXISTS (SELECT 1 FROM permission_changes n WHERE n.execution_id = e.id AND n.status = 'APPLIED' AND n.requested_at > c.requested_at)),
 x AS (SELECT t.id, coalesce(nullif(t.exec_config ->> 'permission_mode', ''), -- or the standard, as for a new run
    (SELECT CASE WHEN p.descriptor -> 'execution_modes' @> jsonb_build_array(jsonb_build_object('id', w.settings ->> 'default_permission_mode')) THEN w.settings ->> 'default_permission_mode' ELSE p.descriptor #>> '{execution_modes,0,id}' END
     FROM machine_providers p, workspaces w WHERE p.machine_id::text = t.exec_config ->> 'machine_id' AND p.provider = c.provider AND w.id = t.workspace_id)) AS mode
  FROM c JOIN tasks t ON t.id = c.task_id OR t.parent_task_id = c.task_id AND t.stage IS NOT NULL
  WHERE c.status IN ('APPLIED', 'NEXT_RUN') AND t.exec_config ->> 'provider' = c.provider
   AND NOT EXISTS (SELECT 1 FROM permission_changes n WHERE NOT n.one_run AND (n.task_id = t.id OR t.stage IS NOT NULL AND n.task_id = t.parent_task_id)
    AND n.status IN ('APPLIED', 'NEXT_RUN') AND n.requested_at > c.requested_at)
   AND NOT EXISTS (SELECT 1 FROM permission_changes n JOIN executions e ON e.id = n.execution_id -- its own run decides
    WHERE e.task_id = t.id AND n.task_id = c.task_id AND n.requested_at = c.requested_at AND n.id <> c.id AND n.status IN ('PENDING', 'FAILED'))),
 r AS (SELECT e.id, e.task_id, e.config ->> 'permission_mode' AS mode FROM executions e JOIN x ON x.id = e.task_id CROSS JOIN c
  WHERE c.runs AND e.status = 'QUEUED' AND e.provider = c.provider AND e.id IS DISTINCT FROM c.execution_id AND e.config ->> 'permission_mode' IS DISTINCT FROM c.to_mode
   AND NOT EXISTS (SELECT 1 FROM permission_changes n WHERE n.execution_id = e.id AND n.one_run AND n.requested_at > c.requested_at) FOR UPDATE OF e SKIP LOCKED),
 u AS (UPDATE executions e SET spec = jsonb_set(e.spec, '{permission_mode}', to_jsonb(c.to_mode)), config = jsonb_set(e.config, '{permission_mode}', to_jsonb(c.to_mode))
  FROM r, c WHERE e.id = r.id RETURNING e.id, r.task_id, r.mode),
 k AS (UPDATE tasks t SET exec_config = jsonb_set(t.exec_config, '{permission_mode}', to_jsonb(c.to_mode)) FROM x, c
  WHERE t.id = x.id AND (x.id = c.run_task OR x.mode IS DISTINCT FROM c.to_mode) RETURNING t.id)
INSERT INTO permission_changes (id, task_id, execution_id, from_mode, to_mode, requested_by, via, status, carried_by, announced, requested_at, resolved_at)
SELECT gen_random_uuid(), x.id, u.id, nullif(coalesce(u.mode, x.mode), c.to_mode), c.to_mode, c.requested_by, c.via, CASE WHEN u.id IS NULL THEN 'NEXT_RUN' ELSE 'APPLIED' END, c.id, true, c.requested_at, c.resolved_at
FROM c CROSS JOIN x LEFT JOIN u ON u.task_id = x.id LEFT JOIN k ON k.id = x.id
WHERE (u.id IS NOT NULL OR k.id IS NOT NULL) AND x.id <> c.task_id AND x.id IS DISTINCT FROM c.run_task`
)

// ModeChange is a new change for RecordMode.
type ModeChange struct {
	ID, Task                  uuid.UUID
	Execution                 *uuid.UUID
	From, To, By, Via, Status string
	Approval                  *uuid.UUID
	At                        time.Time // of the request; the rows of one request share it
	Provider                  string    // the mode is one of this provider
	Runs                      bool      // waiting runs take it too
}

// RecordMode writes a change and, if it counts already, what follows from it. The caller holds
// the runs and the tasks.
func RecordMode(ctx context.Context, tx pgx.Tx, c ModeChange) error {
	_, err := tx.Exec(ctx, qModeNew, c.ID, c.Task, c.Execution, c.From, c.To, c.By, c.Via, c.Status, c.Approval, c.At, c.Provider, c.Runs)
	return err
}

// SettleMode gives an open change its outcome, NEXT_RUN or FAILED, with what follows from it.
// It returns false if the change has one already.
func SettleMode(ctx context.Context, tx pgx.Tx, change uuid.UUID, status, failure string) (bool, error) {
	for _, q := range []string{qModeRuns, qModeTasks} {
		if _, err := tx.Exec(ctx, q, change); err != nil {
			return false, err
		}
	}
	var run *uuid.UUID
	var now time.Time
	err := tx.QueryRow(ctx, `SELECT execution_id, clock_timestamp() FROM permission_changes WHERE id = $1 AND status = 'PENDING' FOR UPDATE`, change).Scan(&run, &now)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if status == event.PermissionFailed {
		_, err = tx.Exec(ctx, qModeFailed, change, run, failure, 0, now, false)
	} else {
		_, err = tx.Exec(ctx, qModeSettle, change, run, status, 0, now, false)
	}
	return err == nil, err
}

func checkPermission(e *event.Event, trusted bool) error {
	var x event.Permission
	if err := e.DecodePayload(&x); err != nil {
		return err
	}
	switch {
	case x.ChangeID == uuid.Nil || x.To == "":
		return fmt.Errorf("%s needs change_id and to", e.Type)
	case !trusted && e.ExecutionID == nil:
		return fmt.Errorf("%s needs execution_id", e.Type)
	case !trusted && e.Source == event.SourceCustom:
		return fmt.Errorf("%s cannot be sent by an agent", e.Type)
	case x.Withdrawn < 0:
		return fmt.Errorf("withdrawn must not be negative")
	}
	switch x.Status {
	case event.PermissionApplied, event.PermissionNextRun, event.PermissionFailed:
		return nil
	}
	return fmt.Errorf("unknown status %q of a permission mode", x.Status)
}

func (p *projection) loadModes(items []*item) error {
	if p.replay {
		return nil
	}
	var ids []uuid.UUID
	for _, it := range items {
		var x event.Permission
		if it.ev.Type == event.PermissionChanged && !it.trusted && it.ev.DecodePayload(&x) == nil {
			ids = append(ids, x.ChangeID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := p.tx.Query(p.ctx, `SELECT c.id, c.execution_id, c.from_mode, c.to_mode, c.requested_by, c.via, coalesce(amc_mode_name(e.machine_id, e.provider, c.from_mode), ''), amc_mode_name(e.machine_id, e.provider, c.to_mode)
FROM permission_changes c JOIN executions e ON e.id = c.execution_id WHERE c.id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	p.modes = map[uuid.UUID]modeRef{}
	var id uuid.UUID
	var r modeRef
	_, err = pgx.ForEachRow(rows, []any{&id, &r.execution, &r.from, &r.to, &r.by, &r.via, &r.fromName, &r.toName}, func() error { p.modes[id] = r; return nil })
	return err
}

func (p *projection) permission(it *item) error {
	if p.replay {
		return nil
	}
	e := it.ev
	var x event.Permission
	if err := e.DecodePayload(&x); err != nil {
		return err
	}
	p.out.kind("tasks")
	p.out.kind("executions")
	if it.trusted { // the server settled it; this is the line in the history
		p.q(`UPDATE permission_changes SET announced = true WHERE id = $1`, x.ChangeID)
		return nil
	}
	r, ok := p.modes[x.ChangeID]
	if !ok || r.execution != *e.ExecutionID || r.to != x.To {
		return fmt.Errorf("execution %s has no such change of the permission mode", *e.ExecutionID)
	}
	x.From, x.By, x.Via, x.Error = "", r.by, r.via, clip(x.Error, 2000)
	if r.from != nil {
		x.From = *r.from
	}
	e.SetPayload(x)
	e.Summary = PermissionSummary(x.Status, r.fromName, r.toName, r.by, x.Error)
	// The same order of locks as everywhere: the runs, their tasks, the change.
	p.q(qModeRuns, x.ChangeID)
	p.q(qModeTasks, x.ChangeID)
	if x.Status == event.PermissionFailed {
		p.q(qModeFailed, x.ChangeID, r.execution, x.Error, x.Withdrawn, e.Timestamp, true)
	} else {
		p.q(qModeSettle, x.ChangeID, r.execution, x.Status, x.Withdrawn, e.Timestamp, true)
	}
	p.out.wake = append(p.out.wake, "permission:"+x.ChangeID.String())
	return nil
}

// OneRun is an applied mode that counts for one run only, for PermissionSummary.
const OneRun = "ONE_RUN"

// PermissionSummary is the line in the history of a task. from can be empty: not known.
func PermissionSummary(status, from, to, by, failure string) string {
	s := to
	if from != "" {
		s = from + " → " + to
	}
	switch status {
	case event.PermissionFailed:
		s = "Permission mode not changed: " + s
	case OneRun:
		s = "Permission mode for one run: " + s
	case event.PermissionNextRun:
		s = "Permission mode from the next run: " + s
	default:
		s = "Permission mode: " + s
	}
	if by != "" {
		s += ", by " + by
	}
	if status == event.PermissionFailed && failure != "" {
		s += ". " + clip(failure, 300)
	}
	return s
}

// SettlePermissions gives a mode that a run did not take before its end to the next run.
// ids are executions or tasks; nil means all. It returns the changes that it settled.
func SettlePermissions(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT c.id FROM permission_changes c JOIN executions e ON e.id = c.execution_id
WHERE c.status = 'PENDING' AND e.status NOT IN ('QUEUED', 'DISPATCHED', 'RUNNING') AND ($1::uuid[] IS NULL OR e.id = ANY($1) OR e.task_id = ANY($1)) ORDER BY c.requested_at, c.id`, ids)
	if err != nil {
		return nil, err
	}
	open, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	var done []uuid.UUID
	for _, id := range open {
		ok, err := SettleMode(ctx, tx, id, event.PermissionNextRun, "")
		if err != nil {
			return nil, err
		}
		if ok {
			done = append(done, id)
		}
	}
	return done, nil
}

func (p *projection) settlePermissions(executions []uuid.UUID) error {
	done, err := SettlePermissions(p.ctx, p.tx, executions)
	for _, id := range done {
		p.out.kind("tasks")
		p.out.wake = append(p.out.wake, "permission:"+id.String())
	}
	return err
}
