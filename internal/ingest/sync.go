package ingest

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
	"missioncontrol/internal/live"
	"missioncontrol/internal/task"
)

// Tasks follow sessions and executions through the rules in package task. The state is
// computed from the current rows, not from single events, so event order does not matter.

const qSessionTask = `INSERT INTO tasks (id, workspace_id, project_id, repository_id, title, description, status, status_basis, status_at,
 origin, provider, simulated, source_session_id, created_at, started_at, last_activity_at)
SELECT $1, s.workspace_id, r.project_id, s.repository_id,
 coalesce(nullif(s.title, ''), nullif(left(regexp_replace(s.first_prompt, '\s+', ' ', 'g'), 120), ''), 'Session ' || left(s.external_id, 8)),
 coalesce(s.first_prompt, ''), 'UNKNOWN', 'inferred', '-infinity', 'inferred', s.provider, s.simulated, s.id,
 coalesce(s.started_at, s.first_prompt_at, s.last_activity_at), coalesce(s.first_prompt_at, s.started_at), s.last_activity_at
FROM sessions s LEFT JOIN repositories r ON r.id = s.repository_id JOIN machines m ON m.id = s.machine_id
WHERE s.id = $2 AND NOT m.virtual
 AND (s.first_prompt IS NOT NULL OR EXISTS (SELECT 1 FROM tool_calls c WHERE c.session_id = s.id))
 AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.session_id = s.id AND NOT e.resume)
ON CONFLICT (id) DO UPDATE SET
 title = CASE WHEN tasks.title_by_user THEN tasks.title ELSE excluded.title END, description = excluded.description,
 workspace_id = excluded.workspace_id, repository_id = coalesce(tasks.repository_id, excluded.repository_id),
 project_id = coalesce(tasks.project_id, excluded.project_id),
 created_at = excluded.created_at, started_at = excluded.started_at,
 last_activity_at = greatest(tasks.last_activity_at, excluded.last_activity_at)`

func (p *projection) sync() error {
	if len(p.sessions) > 0 {
		ids := keys(p.sessions)
		for _, sid := range ids {
			// Events that arrive after the end of the session must not open anything again.
			for _, q := range []string{qEndAgents, qEndTools, qEndApprovals} {
				p.q(strings.ReplaceAll(q, "$2", `(SELECT status_at FROM sessions WHERE id = $1 AND status = 'ENDED')`), sid)
			}
			tid := event.SessionTaskID(sid)
			p.q(qSessionTask, tid, sid)
			p.q(`INSERT INTO task_sessions (task_id, session_id, basis) SELECT id, $2, 'inferred' FROM tasks WHERE id = $1 ON CONFLICT DO NOTHING`, tid, sid)
			p.q(`INSERT INTO task_sessions (task_id, session_id, basis) SELECT DISTINCT task_id, $1::uuid, 'measured' FROM executions WHERE session_id = $1 ON CONFLICT DO NOTHING`, sid)
			p.q(`UPDATE tasks SET parent_task_id = $1 WHERE source_session_id = $2 AND origin = 'discovered' AND parent_task_id IS NULL AND EXISTS (SELECT 1 FROM tasks WHERE id = $1)`, tid, sid)
			// The repository of a session can become known after its tasks.
			p.q(`UPDATE tasks t SET repository_id = s.repository_id, project_id = coalesce(t.project_id, r.project_id), workspace_id = s.workspace_id
FROM sessions s JOIN repositories r ON r.id = s.repository_id WHERE s.id = $1 AND t.source_session_id = s.id AND t.origin = 'discovered' AND t.repository_id IS NULL`, sid)
			// The task of a managed run shows the activity of its session, and so does the workflow that it is a stage of.
			p.q(`UPDATE tasks t SET last_activity_at = greatest(t.last_activity_at, x.at) FROM (
 SELECT unnest(ARRAY[c.id, CASE WHEN c.stage IS NOT NULL THEN c.parent_task_id END]) AS id, s.last_activity_at AS at
 FROM executions e JOIN sessions s ON s.id = e.session_id JOIN tasks c ON c.id = e.task_id
 WHERE e.session_id = $1 AND e.status IN ('DISPATCHED', 'RUNNING')) x WHERE t.id = x.id`, sid)
		}
		if err := p.flush(); err != nil {
			return err
		}
		if err := p.syncSessionTasks(ids); err != nil {
			return err
		}
		rows, err := p.tx.Query(p.ctx, `SELECT id FROM executions WHERE session_id = ANY($1) AND status IN ('DISPATCHED', 'RUNNING')`, ids)
		if err != nil {
			return err
		}
		open, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, id := range open {
			p.executions[id] = true
		}
	}
	return p.syncExecutions(keys(p.executions), 0)
}

type sessionTaskRow struct {
	id               uuid.UUID
	status, basis    string
	statusAt         *time.Time // nil: never set
	sStatus          string
	sStatusAt        *time.Time
	mainStatus       *string
	runningSubagents int
}

func (p *projection) syncSessionTasks(sessions []uuid.UUID) error {
	rows, err := p.tx.Query(p.ctx, `SELECT t.id, t.status, t.status_basis, nullif(t.status_at, '-infinity'), s.status, nullif(s.status_at, '-infinity'),
 (SELECT a.status FROM agents a WHERE a.session_id = s.id AND a.is_main),
 (SELECT count(*) FROM agents a WHERE a.session_id = s.id AND NOT a.is_main AND a.status = 'RUNNING')
FROM tasks t JOIN sessions s ON s.id = t.source_session_id WHERE t.source_session_id = ANY($1) AND t.origin = 'inferred' AND t.merged_into IS NULL
 AND NOT EXISTS (SELECT 1 FROM executions e WHERE e.task_id = t.id)`, sessions)
	if err != nil {
		return err
	}
	var r sessionTaskRow
	var changes []change
	_, err = pgx.ForEachRow(rows, []any{&r.id, &r.status, &r.basis, &r.statusAt, &r.sStatus, &r.sStatusAt, &r.mainStatus, &r.runningSubagents}, func() error {
		main := ""
		if r.mainStatus != nil {
			main = *r.mainStatus
		}
		d := task.FromSession(task.SessionFacts{Status: r.sStatus, MainAgentStatus: main, RunningSubagents: r.runningSubagents})
		changes = append(changes, change{id: r.id, from: task.Status(r.status), basis: event.Basis(r.basis), at: r.statusAt, factAt: r.sStatusAt, d: d})
		return nil
	})
	if err != nil {
		return err
	}
	return p.change(changes, 0)
}

type change struct {
	id      uuid.UUID
	from    task.Status
	basis   event.Basis
	at      *time.Time
	factAt  *time.Time
	d       task.Decision
	managed bool
	title   string
	result  *string
	err     *string
	started *time.Time
	attempt int
}

func (p *projection) change(changes []change, depth int) error {
	var changed []uuid.UUID
	for _, c := range changes {
		// What a person decided stays until something newer happens.
		if c.basis == event.User && c.at != nil && (c.factAt == nil || !c.factAt.After(*c.at)) {
			continue
		}
		if c.d.Status == "" || (c.d.Status == c.from && c.d.Basis == c.basis && c.at != nil) {
			continue
		}
		if c.d.Status != c.from && !task.CanTransition(c.from, c.d.Status) {
			continue
		}
		p.q(`UPDATE tasks SET status = $2, status_basis = $3, status_reason = nullif($4, ''), status_at = coalesce($5, now()),
 completed_at = CASE WHEN $2 IN ('COMPLETED', 'FAILED', 'CANCELLED') THEN coalesce($5, now()) END,
 started_at = coalesce(started_at, $6), result = coalesce($7, result), error = CASE WHEN $2 IN ('FAILED', 'INTERRUPTED') THEN $8 END WHERE id = $1`,
			c.id, string(c.d.Status), string(c.d.Basis), c.d.Reason, c.factAt, c.started, c.result, c.err)
		changed = append(changed, c.id)
		if c.managed && !p.replay && c.d.Status != c.from {
			key := c.id.String() + string(c.d.Status) + string(rune('0'+c.attempt%10)) + time.Now().Format(time.RFC3339)
			switch c.d.Status {
			case task.Failed, task.Interrupted:
				p.notify("task_failed", "error", "Task "+lower(c.d.Status)+": "+clip(c.title, 80), c.d.Reason, "/tasks/"+c.id.String(), key)
			case task.WaitingForUser, task.Completed:
				p.notify("task_waiting", "info", c.d.Reason+": "+clip(c.title, 80), "", "/tasks/"+c.id.String(), key)
			}
		}
	}
	if len(changed) == 0 {
		return p.flush()
	}
	p.out.kind("tasks")
	if err := p.flush(); err != nil {
		return err
	}
	if err := p.syncDependents(changed, depth); err != nil {
		return err
	}
	return p.syncWorkflows(changed)
}

// syncWorkflows updates the tasks whose stages changed.
func (p *projection) syncWorkflows(stages []uuid.UUID) error {
	rows, err := p.tx.Query(p.ctx, `SELECT t.id, t.title, t.status, t.status_basis, nullif(t.status_at, '-infinity'), max(nullif(c.status_at, '-infinity')), min(c.started_at),
 array_agg(c.stage ->> 'name' ORDER BY (c.stage ->> 'index')::int), array_agg(c.status ORDER BY (c.stage ->> 'index')::int),
 array_agg(coalesce((c.stage ->> 'gate')::boolean, false) ORDER BY (c.stage ->> 'index')::int),
 (array_agg(c.result ORDER BY (c.stage ->> 'index')::int DESC))[1]
FROM tasks t JOIN tasks c ON c.parent_task_id = t.id AND c.stage IS NOT NULL
WHERE t.workflow IS NOT NULL AND t.id IN (SELECT parent_task_id FROM tasks WHERE id = ANY($1) AND stage IS NOT NULL) GROUP BY t.id`, stages)
	if err != nil {
		return err
	}
	var changes []change
	var c change
	var names, status []string
	var gates []bool
	var last *string
	_, err = pgx.ForEachRow(rows, []any{&c.id, &c.title, &c.from, &c.basis, &c.at, &c.factAt, &c.started, &names, &status, &gates, &last}, func() error {
		facts := make([]task.StageFacts, len(names))
		for i := range names {
			facts[i] = task.StageFacts{Name: names[i], Status: task.Status(status[i]), Gate: gates[i]}
		}
		c.d, c.result = task.FromStages(facts), nil
		if c.d.Status == task.Completed || status[len(status)-1] == string(task.Completed) {
			c.result = last
		}
		changes = append(changes, c)
		return nil
	})
	if err != nil || len(changes) == 0 {
		return err
	}
	return p.changeWorkflows(changes)
}

// changeWorkflows also writes a new reason while the status stays, because the reason
// names the stage.
func (p *projection) changeWorkflows(changes []change) error {
	for _, c := range changes {
		if c.factAt != nil {
			p.q(`UPDATE tasks SET last_activity_at = greatest(last_activity_at, $2) WHERE id = $1`, c.id, *c.factAt)
		}
		if c.d.Status == c.from && c.d.Status != "" {
			p.q(`UPDATE tasks SET status_reason = $2 WHERE id = $1 AND status_basis <> 'user' AND status_reason IS DISTINCT FROM $2`, c.id, c.d.Reason)
		}
	}
	return p.change(changes, 0)
}

func lower(s task.Status) string {
	if s == task.Failed {
		return "failed"
	}
	return "interrupted"
}

// syncDependents updates queued tasks that wait for the given tasks.
func (p *projection) syncDependents(ids []uuid.UUID, depth int) error {
	if depth > 0 {
		return nil // a dependent only moves between BLOCKED and QUEUED, which unblocks nothing
	}
	rows, err := p.tx.Query(p.ctx, `SELECT e.id FROM task_dependencies d JOIN executions e ON e.task_id = d.task_id WHERE d.depends_on_id = ANY($1) AND e.status = 'QUEUED'`, ids)
	if err != nil {
		return err
	}
	execs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(execs) == 0 {
		return err
	}
	p.out.wake = append(p.out.wake, "commands")
	return p.syncExecutions(execs, depth+1)
}

func (p *projection) syncExecutions(ids []uuid.UUID, depth int) error {
	if len(ids) == 0 {
		return p.flush()
	}
	if !p.replay {
		if err := p.settlePermissions(ids); err != nil {
			return err
		}
	}
	rows, err := p.tx.Query(p.ctx, `SELECT t.id, t.title, t.status, t.status_basis, nullif(t.status_at, '-infinity'),
 e.status, coalesce(e.status_reason, ''), e.attempt, e.result, e.error, e.started_at,
 CASE WHEN e.status = 'QUEUED' THEN e.requested_at ELSE coalesce(e.ended_at, greatest(e.started_at, s.status_at), e.requested_at) END,
 (SELECT count(*) FROM approvals a WHERE a.execution_id = e.id AND a.status = 'PENDING'),
 (SELECT count(*) FROM task_dependencies d JOIN tasks o ON o.id = d.depends_on_id WHERE d.task_id = t.id AND o.status <> 'COMPLETED'),
 coalesce((e.config ->> 'accept_provider_result')::boolean, false), coalesce((t.stage ->> 'verdict')::boolean, false), coalesce(right(e.result, 2000), '')
FROM executions e JOIN tasks t ON t.id = e.task_id LEFT JOIN sessions s ON s.id = e.session_id
WHERE e.id = ANY($1) AND e.attempt = (SELECT max(attempt) FROM executions x WHERE x.task_id = e.task_id)`, ids)
	if err != nil {
		return err
	}
	var changes []change
	c := change{managed: true}
	var f task.ExecutionFacts
	_, err = pgx.ForEachRow(rows, []any{&c.id, &c.title, &c.from, &c.basis, &c.at, &f.Status, &f.Reason, &f.Attempt, &c.result, &c.err, &c.started,
		&c.factAt, &f.PendingApprovals, &f.BlockedBy, &f.AcceptProviderResult, &f.NeedsVerdict, &f.Result}, func() error {
		c.d = task.FromExecution(f)
		c.attempt = f.Attempt
		changes = append(changes, c)
		return nil
	})
	if err != nil {
		return err
	}
	return p.change(changes, depth)
}

func keys(m map[uuid.UUID]bool) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// SyncDependents updates queued tasks after a dependency changed.
func (g *Ingestor) SyncDependents(ctx context.Context, taskID uuid.UUID) error {
	return g.syncNow(ctx, func(p *projection) error { return p.syncDependents([]uuid.UUID{taskID}, 0) })
}

// SyncWorkflow updates the parent of a stage after a person changed the stage.
func (g *Ingestor) SyncWorkflow(ctx context.Context, stage uuid.UUID) error {
	return g.syncNow(ctx, func(p *projection) error { return p.syncWorkflows([]uuid.UUID{stage}) })
}

// SyncTask computes the status of a task from its latest attempt again.
func (g *Ingestor) SyncTask(ctx context.Context, taskID uuid.UUID) error {
	return g.syncNow(ctx, func(p *projection) error {
		rows, err := p.tx.Query(ctx, `SELECT id FROM executions WHERE task_id = $1 AND status IN ('QUEUED', 'DISPATCHED', 'RUNNING')`, taskID)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		return p.syncExecutions(ids, 0)
	})
}

// SyncSessions updates the tasks of sessions whose state was changed by a worker.
func (g *Ingestor) SyncSessions(ctx context.Context, ids []uuid.UUID) error {
	return g.syncNow(ctx, func(p *projection) error { return p.syncSessionTasks(ids) })
}

func (g *Ingestor) SyncExecution(ctx context.Context, id uuid.UUID) error {
	return g.syncNow(ctx, func(p *projection) error { return p.syncExecutions([]uuid.UUID{id}, 0) })
}

func (g *Ingestor) syncNow(ctx context.Context, f func(*projection) error) error {
	var out *outcome
	if err := pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		p := newProjection(ctx, tx)
		out = p.out
		return f(p)
	}); err != nil {
		return err
	}
	g.hub.Publish(live.Message{Kinds: out.kinds()})
	g.hub.Wake(out.wake...)
	return nil
}
