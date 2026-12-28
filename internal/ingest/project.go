package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
	"missioncontrol/internal/live"
	"missioncontrol/internal/store"
)

// fresh is how old an event may be, on arrival, to still say what happens now.
// Older events come from history import and must not make a session look active.
const fresh = 10 * time.Minute

type outcome struct {
	items  []live.Item
	kindsM map[string]bool
	wake   []string
}

func (o *outcome) kind(k string) { o.kindsM[k] = true }
func (o *outcome) kinds() []string {
	out := make([]string, 0, len(o.kindsM))
	for k := range o.kindsM {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type projection struct {
	ctx        context.Context
	tx         pgx.Tx
	batch      *pgx.Batch
	out        *outcome
	sessions   map[uuid.UUID]bool // touched
	executions map[uuid.UUID]bool // touched
	execs      map[uuid.UUID]execRef
	modes      map[uuid.UUID]modeRef // changes of the permission mode that a machine reports
	replay     bool
}

type execRef struct{ machine, task, session uuid.UUID }

func newProjection(ctx context.Context, tx pgx.Tx) *projection {
	return &projection{ctx: ctx, tx: tx, batch: &pgx.Batch{}, out: &outcome{kindsM: map[string]bool{}},
		sessions: map[uuid.UUID]bool{}, executions: map[uuid.UUID]bool{}, execs: map[uuid.UUID]execRef{}}
}

func (p *projection) q(sql string, args ...any) { p.batch.Queue(sql, args...) }

// checkPayload decodes the payload once to reject bad ones before any write.
func checkPayload(e *event.Event, trusted bool) error {
	e.Payload = stripNUL(e.Payload)
	e.Raw = stripNUL(e.Raw)
	e.Summary = validText([]byte(e.Summary))
	if len(e.Payload) > 0 && !bytes.HasPrefix(bytes.TrimSpace(e.Payload), []byte("{")) {
		return fmt.Errorf("payload must be an object")
	}
	var target any
	switch e.Type {
	case event.SessionStarted, event.SessionUpdated, event.SessionEnded:
		target = &event.Session{}
	case event.MessageUser, event.MessageAssistant:
		target = &event.Message{}
	case event.AgentStarted, event.AgentUpdated, event.AgentCompleted, event.AgentFailed:
		target = &event.Agent{}
		if e.AgentID == nil {
			return fmt.Errorf("%s needs agent_id", e.Type)
		}
	case event.ToolStarted, event.ToolCompleted, event.ToolFailed, event.CommandStarted, event.CommandCompleted:
		target = &event.Tool{}
		if e.AgentID == nil || e.External.ToolCall == "" {
			return fmt.Errorf("%s needs agent_id and external.tool_call", e.Type)
		}
	case event.FileRead, event.FileModified:
		var f event.File
		if err := e.DecodePayload(&f); err != nil {
			return err
		}
		if f.Path == "" || (f.Change != "read" && f.Change != "created" && f.Change != "modified" && f.Change != "deleted") {
			return fmt.Errorf("%s needs a path and a valid change", e.Type)
		}
		return nil
	case event.ApprovalRequested:
		var a event.ApprovalRequest
		if err := e.DecodePayload(&a); err != nil {
			return err
		}
		if a.ApprovalID == uuid.Nil {
			return fmt.Errorf("%s needs approval_id", e.Type)
		}
		return nil
	case event.ApprovalResolved:
		var a event.ApprovalResolution
		if err := e.DecodePayload(&a); err != nil {
			return err
		}
		if a.ApprovalID == uuid.Nil {
			return fmt.Errorf("%s needs approval_id", e.Type)
		}
		switch a.Status {
		case event.ApprovalExpired, event.ApprovalExternal, event.ApprovalWithdrawn:
			return nil
		case event.ApprovalApproved, event.ApprovalRejected:
			if trusted {
				return nil
			}
			return fmt.Errorf("only a person can approve or reject")
		}
		return fmt.Errorf("unknown approval status %q", a.Status)
	case event.UsageUpdated:
		var u event.Usage
		if err := e.DecodePayload(&u); err != nil {
			return err
		}
		if u.Key == "" || (u.Scope != "message" && u.Scope != "run") || min(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheCreationTokens) < 0 {
			return fmt.Errorf("%s needs a key, a scope and values that are not negative", e.Type)
		}
		return nil
	case event.ArtifactCreated:
		var a event.Artifact
		if err := e.DecodePayload(&a); err != nil {
			return err
		}
		if a.ArtifactID == uuid.Nil || a.Kind == "" || a.Title == "" {
			return fmt.Errorf("%s needs artifact_id, kind and title", e.Type)
		}
		return nil
	case event.DeliveryUpdated:
		var d event.Delivery
		if err := e.DecodePayload(&d); err != nil {
			return err
		}
		if e.ExecutionID == nil {
			return fmt.Errorf("%s needs execution_id", e.Type)
		}
		switch d.Status {
		case "", event.DeliveryDelivered, event.DeliveryAcknowledged, event.DeliveryFailed, event.DeliveryReturned:
		default:
			return fmt.Errorf("unknown delivery status %q", d.Status)
		}
		for _, f := range d.Files {
			switch f.Status {
			case event.DeliveryDelivered, event.DeliveryFailed, event.DeliveryUnsupported:
			default:
				return fmt.Errorf("unknown delivery status %q of a file", f.Status)
			}
		}
		return nil
	case event.PermissionChanged:
		return checkPermission(e, trusted)
	case event.ExecutionUpdated:
		var x event.Execution
		if err := e.DecodePayload(&x); err != nil {
			return err
		}
		if e.ExecutionID == nil {
			return fmt.Errorf("%s needs execution_id", e.Type)
		}
		switch x.Status {
		case event.StatusRunning, event.StatusCompleted, event.StatusFailed, event.StatusCancelled, event.ExecTimedOut, event.ExecInterrupted, event.ExecQueued:
			return nil
		}
		return fmt.Errorf("unknown execution status %q", x.Status)
	case event.TaskCreated, event.TaskStarted, event.TaskUpdated, event.TaskCompleted, event.TaskFailed:
		target = &event.Task{}
		if e.TaskID == nil {
			return fmt.Errorf("%s needs task_id", e.Type)
		}
		if !trusted {
			if e.SessionID == nil || e.External.Task == "" || *e.TaskID != event.ProviderTaskID(*e.SessionID, e.External.Task) {
				return fmt.Errorf("task_id does not match session and external.task")
			}
		}
	default:
		return nil
	}
	return e.DecodePayload(target)
}

// Lock order inside a batch is irrelevant: there is a single writer.

const (
	qSession = `INSERT INTO sessions (id, external_id, provider, machine_id, workspace_id, simulated, last_activity_at)
VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (id) DO UPDATE SET
 last_activity_at = greatest(sessions.last_activity_at, excluded.last_activity_at), simulated = sessions.simulated OR excluded.simulated`

	qAgent = `INSERT INTO agents (id, session_id, external_id, is_main, last_activity_at) VALUES ($1, $2, nullif($3, ''), $3 = '', $4)
ON CONFLICT (id) DO UPDATE SET last_activity_at = greatest(agents.last_activity_at, excluded.last_activity_at)`

	qSessionMeta = `UPDATE sessions SET
 title = CASE WHEN $3 <> '' AND $2 >= coalesce(title_at, '-infinity') THEN $3 ELSE title END,
 title_at = CASE WHEN $3 <> '' THEN greatest(title_at, $2) ELSE title_at END,
 cwd = coalesce(cwd, nullif($4, '')),
 branch = CASE WHEN $2 >= meta_at THEN coalesce(nullif($5, ''), branch) ELSE coalesce(branch, nullif($5, '')) END,
 commit = CASE WHEN $2 >= meta_at THEN coalesce(nullif($6, ''), commit) ELSE coalesce(commit, nullif($6, '')) END,
 is_worktree = is_worktree OR $7,
 model = CASE WHEN $2 >= meta_at THEN coalesce(nullif($8, ''), model) ELSE coalesce(model, nullif($8, '')) END,
 permission_mode = CASE WHEN $2 >= meta_at THEN coalesce(nullif($9, ''), permission_mode) ELSE coalesce(permission_mode, nullif($9, '')) END,
 entrypoint = coalesce(entrypoint, nullif($10, '')),
 client_version = coalesce(nullif($11, ''), client_version),
 pid = coalesce(nullif($12, 0), pid),
 meta_at = greatest(meta_at, $2)
WHERE id = $1`

	qSessionStatus = `UPDATE sessions SET status = $2, status_basis = $3, status_at = $4, waiting_for = nullif($5, ''),
 ended_at = CASE WHEN $2 = 'ENDED' THEN $4::timestamptz END, end_reason = CASE WHEN $2 = 'ENDED' THEN nullif($6, '') END
WHERE id = $1 AND $4 >= status_at`

	// Activity makes a session active again only if nothing better is known.
	qSessionWake = `UPDATE sessions SET status = 'ACTIVE', status_basis = 'inferred', status_at = $2, ended_at = NULL, end_reason = NULL
WHERE id = $1 AND status IN ('UNKNOWN', 'STALE') AND $2 > status_at`

	// A new repository goes to the workspace that has set up its folder, else to Inbox.
	qRepository = `INSERT INTO repositories (id, workspace_id, project_id, name, kind, remote)
SELECT $1, coalesce(x.workspace_id, $2), x.project_id, $3, $4, nullif($5, '') FROM (SELECT) o LEFT JOIN LATERAL amc_place($6, $7) x ON true
ON CONFLICT (id) DO NOTHING`
	qLocation = `INSERT INTO repository_locations (repository_id, machine_id, root, branch, commit, is_worktree, last_seen_at)
VALUES ($1, $2, $3, nullif($4, ''), nullif($5, ''), $6, $7) ON CONFLICT (repository_id, machine_id, root) DO UPDATE SET
 branch = excluded.branch, commit = excluded.commit, last_seen_at = excluded.last_seen_at
WHERE excluded.last_seen_at >= repository_locations.last_seen_at`
	// The session of a task stays in the workspace of the task.
	qSessionRepository = `UPDATE sessions SET repository_id = r.id, workspace_id = coalesce(
 (SELECT t.workspace_id FROM executions e JOIN tasks t ON t.id = e.task_id WHERE e.session_id = sessions.id AND NOT t.assistant LIMIT 1), r.workspace_id) FROM repositories r
WHERE sessions.id = $1 AND r.id = $2 AND sessions.repository_id IS NULL`

	// Closing keeps status_at at the last fact about the agent, so that a late event, such as
	// the end of the agent, still replaces the guess.
	qEndAgents = `UPDATE agents SET status = CASE WHEN status = 'IDLE' THEN 'COMPLETED' ELSE 'UNKNOWN' END, status_basis = 'inferred',
 ended_at = $2, activity = NULL WHERE session_id = $1 AND status IN ('RUNNING', 'IDLE') AND $2 >= status_at`
	qEndTools     = `UPDATE tool_calls SET status = 'UNKNOWN' WHERE session_id = $1 AND status = 'RUNNING' AND at <= $2`
	qEndApprovals = `UPDATE approvals SET status = 'EXPIRED', resolved_at = $2, resolution_reason = 'The session ended'
WHERE session_id = $1 AND status = 'PENDING' AND requested_at <= $2`

	qPrompt = `UPDATE sessions SET first_prompt = $3, first_prompt_at = $2 WHERE id = $1 AND $2 < coalesce(first_prompt_at, 'infinity')`

	qAgentMeta = `UPDATE agents SET name = coalesce(nullif($2, ''), name), agent_type = coalesce(nullif($3, ''), agent_type),
 role = coalesce(nullif($4, ''), role), description = coalesce(nullif($5, ''), description),
 model = CASE WHEN $11 >= model_at THEN coalesce(nullif($6, ''), model) ELSE coalesce(model, nullif($6, '')) END,
 model_at = CASE WHEN $6 <> '' THEN greatest(model_at, $11) ELSE model_at END,
 parent_agent_id = CASE WHEN is_main THEN NULL ELSE coalesce($7, parent_agent_id) END,
 result = coalesce(nullif($8, ''), result), error = coalesce(nullif($9, ''), error),
 started_at = CASE WHEN $10 THEN least(started_at, $11) ELSE started_at END WHERE id = $1`
	qAgentStatus = `UPDATE agents SET status = $2, status_basis = $3, status_at = $4,
 ended_at = CASE WHEN $2 IN ('RUNNING', 'IDLE') THEN NULL ELSE $4::timestamptz END,
 activity = CASE WHEN $2 = 'RUNNING' THEN activity END WHERE id = $1 AND $4 >= status_at`
	qAgentActivity = `UPDATE agents SET activity = nullif($2, ''), activity_at = $3 WHERE id = $1 AND $3 >= activity_at`
	// A tool call shows that the agent runs, if the provider did not say anything newer.
	qAgentWake = `UPDATE agents SET status = 'RUNNING', status_basis = 'inferred', status_at = $2, ended_at = NULL
WHERE id = $1 AND status IN ('UNKNOWN', 'IDLE') AND $2 > status_at`

	qToolStart = `INSERT INTO tool_calls (id, session_id, agent_id, external_id, name, kind, status, input_summary, input, command, started_at, at)
VALUES ($1, $2, $3, $4, $5, $6, 'RUNNING',
 nullif($7, ''), $8, nullif($9, ''), $10, $10)
ON CONFLICT (id) DO UPDATE SET started_at = least(tool_calls.started_at, excluded.started_at), at = least(tool_calls.at, excluded.at),
 input_summary = coalesce(tool_calls.input_summary, excluded.input_summary), input = coalesce(tool_calls.input, excluded.input),
 command = coalesce(tool_calls.command, excluded.command),
 duration_ms = coalesce(tool_calls.duration_ms, (extract(epoch FROM tool_calls.ended_at - excluded.started_at) * 1000)::bigint)`
	qToolEnd = `INSERT INTO tool_calls (id, session_id, agent_id, external_id, name, kind, status, input_summary, input, command,
 output_excerpt, truncated, error, exit_code, ended_at, duration_ms, at)
VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''), $9, nullif($10, ''), nullif($11, ''), $12, nullif($13, ''), $14, $15, $16, $15)
ON CONFLICT (id) DO UPDATE SET status = excluded.status, ended_at = excluded.ended_at,
 output_excerpt = excluded.output_excerpt, truncated = excluded.truncated, error = excluded.error, exit_code = excluded.exit_code,
 input_summary = coalesce(tool_calls.input_summary, excluded.input_summary), input = coalesce(tool_calls.input, excluded.input),
 command = coalesce(tool_calls.command, excluded.command),
 duration_ms = coalesce(excluded.duration_ms, (extract(epoch FROM excluded.ended_at - tool_calls.started_at) * 1000)::bigint)
WHERE tool_calls.status IN ('RUNNING', 'UNKNOWN')`

	qFile = `INSERT INTO file_changes (id, session_id, agent_id, tool_call_id, path, change, added, removed, patch, at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, nullif($9, ''), $10) ON CONFLICT (id) DO NOTHING`

	qUsage = `INSERT INTO usage_records (session_id, key, agent_id, scope, model, input_tokens, output_tokens, cache_read_tokens,
 cache_creation_tokens, estimated_cost_usd, at) VALUES ($1, $2, $3, $4, nullif($5, ''), $6, $7, $8, $9, $10, $11)
ON CONFLICT (session_id, key) DO UPDATE SET model = coalesce(excluded.model, usage_records.model),
 input_tokens = greatest(usage_records.input_tokens, excluded.input_tokens),
 output_tokens = greatest(usage_records.output_tokens, excluded.output_tokens),
 cache_read_tokens = greatest(usage_records.cache_read_tokens, excluded.cache_read_tokens),
 cache_creation_tokens = greatest(usage_records.cache_creation_tokens, excluded.cache_creation_tokens),
 estimated_cost_usd = greatest(usage_records.estimated_cost_usd, excluded.estimated_cost_usd),
 at = least(usage_records.at, excluded.at)`

	qApproval = `INSERT INTO approvals (id, session_id, agent_id, execution_id, tool_name, action, input, reason, risk, decidable, requested_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''), $9, $10, $11, $12) ON CONFLICT (id) DO UPDATE SET
 agent_id = excluded.agent_id, execution_id = excluded.execution_id, tool_name = excluded.tool_name, action = excluded.action,
 input = excluded.input, reason = excluded.reason, risk = excluded.risk, decidable = excluded.decidable,
 requested_at = least(approvals.requested_at, excluded.requested_at), expires_at = excluded.expires_at
WHERE approvals.status = 'PENDING' OR approvals.tool_name = '' -- what a person decided about does not change afterwards`
	qApprovalUpdate = `UPDATE approvals SET status = $2, resolved_at = $3, resolved_by = nullif($4, ''), resolution_reason = nullif($5, '')
WHERE id = $1 AND status = 'PENDING' AND ($2 NOT IN ('APPROVED', 'REJECTED') OR expires_at IS NULL OR expires_at > $3)`
	// The resolution can arrive before the request.
	qApprovalStub = `INSERT INTO approvals (id, session_id, status, requested_at, resolved_at, resolved_by, resolution_reason)
SELECT $1, $2, $3, $4, $4, nullif($5, ''), nullif($6, '') WHERE $2::uuid IS NOT NULL ON CONFLICT (id) DO NOTHING`
	qAfterApproval = `UPDATE sessions SET status = 'ACTIVE', status_basis = 'inferred', status_at = $2, waiting_for = NULL
WHERE id = (SELECT session_id FROM approvals WHERE id = $1) AND status = 'WAITING_FOR_APPROVAL' AND $2 >= status_at
 AND NOT EXISTS (SELECT 1 FROM approvals o WHERE o.session_id = sessions.id AND o.status = 'PENDING')`

	qArtifact = `INSERT INTO artifacts (id, workspace_id, task_id, session_id, agent_id, execution_id, kind, title, mime, content, uri, truncated, created_at)
VALUES ($1, coalesce((SELECT workspace_id FROM sessions WHERE id = $3), (SELECT workspace_id FROM tasks WHERE id = $2)),
 (SELECT id FROM tasks WHERE id = $2), $3, $4, $5, $6, $7, coalesce(nullif($8, ''), 'text/plain'), nullif($9, ''), nullif($10, ''), $11, $12)
ON CONFLICT (id) DO NOTHING`

	qExecution = `UPDATE executions SET status = $2, status_basis = $3, status_reason = nullif($4, ''),
 started_at = CASE WHEN $2 = 'RUNNING' THEN $5 ELSE coalesce(started_at, accepted_at) END,
 ended_at = CASE WHEN $2 IN ('RUNNING', 'QUEUED') THEN NULL ELSE $5::timestamptz END,
 exit_code = coalesce($6, exit_code), provider_outcome = coalesce(nullif($7, ''), provider_outcome),
 result = coalesce(nullif($8, ''), result), error = coalesce(nullif($9, ''), error), estimated_cost_usd = coalesce($10, estimated_cost_usd)
WHERE id = $1 AND (status IN ('QUEUED', 'DISPATCHED') OR (status = 'RUNNING' AND $2 <> 'RUNNING') OR (status = 'INTERRUPTED' AND status_basis = 'inferred'))`

	// Without a message ID it is the prompt of the run, which can carry several messages.
	qMessageDelivery = `UPDATE task_messages SET status = $3, error = nullif($4, ''), delivered_at = CASE WHEN $3 = 'FAILED' THEN delivered_at ELSE coalesce(delivered_at, $5) END,
 acknowledged_at = CASE WHEN $3 = 'ACKNOWLEDGED' THEN $5::timestamptz END
WHERE execution_id = $1 AND (id = $2 OR $2::uuid IS NULL AND mechanism = 'resume') AND (status = 'SENDING' OR status = 'DELIVERED' AND $3 <> 'DELIVERED')`
	qMessageBack = `UPDATE task_messages SET status = 'QUEUED', execution_id = NULL, mechanism = NULL, given_at = NULL, delivered_at = NULL
WHERE execution_id = $1 AND id = $2 AND status IN ('SENDING', 'DELIVERED')`
	qMessageFiles = `UPDATE attachment_deliveries SET status = 'FAILED', error = 'The run ended first' WHERE execution_id = $1
 AND attachment_id IN (SELECT attachment_id FROM attachment_links WHERE target = 'message' AND target_id = $2)`
	qFileDelivery = `UPDATE attachment_deliveries SET status = $3, mechanism = coalesce(nullif($4, ''), mechanism), error = nullif($5, ''), updated_at = $6 WHERE execution_id = $1 AND attachment_id = $2`

	qProviderTask = `INSERT INTO tasks (id, workspace_id, project_id, repository_id, parent_task_id, title, title_at, description, status, status_basis,
 status_at, origin, provider, simulated, external_id, source_session_id, created_at, started_at, completed_at, last_activity_at)
SELECT $1, s.workspace_id, r.project_id, s.repository_id,
 coalesce((SELECT id FROM tasks WHERE id = $3), (SELECT task_id FROM executions WHERE session_id = $2 ORDER BY requested_at DESC LIMIT 1)),
 coalesce(nullif($4, ''), 'Task ' || $5), $6, $7, $8, 'reported', $6, 'discovered', s.provider, s.simulated, $5, $2, $6,
 CASE WHEN $8 = 'RUNNING' THEN $6::timestamptz END, CASE WHEN $8 = 'COMPLETED' THEN $6::timestamptz END, $6
FROM sessions s LEFT JOIN repositories r ON r.id = s.repository_id WHERE s.id = $2
ON CONFLICT (id) DO UPDATE SET
 title = CASE WHEN tasks.title_by_user OR $4 = '' OR $6 < tasks.title_at THEN tasks.title ELSE $4 END,
 title_at = greatest(tasks.title_at, excluded.title_at),
 description = coalesce(nullif($7, ''), tasks.description),
 created_at = least(tasks.created_at, excluded.created_at), last_activity_at = greatest(tasks.last_activity_at, excluded.last_activity_at),
 status = CASE WHEN $9 AND $6 >= tasks.status_at AND NOT (tasks.status_basis = 'user' AND tasks.status IN ('COMPLETED', 'FAILED', 'CANCELLED')) THEN $8 ELSE tasks.status END,
 status_basis = CASE WHEN $9 AND $6 >= tasks.status_at AND NOT (tasks.status_basis = 'user' AND tasks.status IN ('COMPLETED', 'FAILED', 'CANCELLED')) THEN 'reported' ELSE tasks.status_basis END,
 completed_at = CASE WHEN $9 AND $6 >= tasks.status_at AND $8 = 'COMPLETED' THEN $6 ELSE tasks.completed_at END,
 status_at = CASE WHEN $9 THEN greatest(tasks.status_at, $6) ELSE tasks.status_at END`
	qProviderTaskSession = `INSERT INTO task_sessions (task_id, session_id, basis) SELECT id, $2, 'reported' FROM tasks WHERE id = $1 ON CONFLICT DO NOTHING`
)

func (p *projection) loadExecutions(items []*item) error {
	var ids []uuid.UUID
	for _, it := range items {
		if it.ev.ExecutionID != nil {
			if _, ok := p.execs[*it.ev.ExecutionID]; !ok {
				ids = append(ids, *it.ev.ExecutionID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := p.tx.Query(p.ctx, `SELECT id, machine_id, task_id, session_id FROM executions WHERE id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var r execRef
	_, err = pgx.ForEachRow(rows, []any{&id, &r.machine, &r.task, &r.session}, func() error { p.execs[id] = r; return nil })
	return err
}

// apply projects events in the given order.
func (p *projection) apply(items []*item) error {
	if err := p.loadExecutions(items); err != nil {
		return err
	}
	if err := p.loadModes(items); err != nil {
		return err
	}
	type seen struct {
		ev  *event.Event
		max time.Time
		sim bool
	}
	sessions, agents := map[uuid.UUID]*seen{}, map[uuid.UUID]*seen{}
	var sessionOrder, agentOrder []uuid.UUID
	for _, it := range items {
		e := it.ev
		if e.ExecutionID != nil {
			ref, ok := p.execs[*e.ExecutionID]
			switch {
			case !ok:
				return &badEvent{fmt.Errorf("execution %s does not exist", *e.ExecutionID)}
			case ref.machine != e.MachineID:
				return &badEvent{fmt.Errorf("execution %s belongs to another machine", *e.ExecutionID)}
			}
			it.task = event.Ptr(ref.task)
		} else if e.TaskID != nil && (it.trusted || strings.HasPrefix(string(e.Type), "task.")) {
			it.task = e.TaskID
		}
		if e.SessionID == nil {
			continue
		}
		id := *e.SessionID
		p.sessions[id] = true
		if s := sessions[id]; s == nil {
			sessions[id] = &seen{e, e.Timestamp, e.Simulated}
			sessionOrder = append(sessionOrder, id)
		} else {
			s.sim = s.sim || e.Simulated
			if e.Timestamp.After(s.max) {
				s.max = e.Timestamp
			}
		}
		if e.AgentID != nil {
			if a := agents[*e.AgentID]; a == nil {
				agents[*e.AgentID] = &seen{ev: e, max: e.Timestamp}
				agentOrder = append(agentOrder, *e.AgentID)
			} else if e.Timestamp.After(a.max) {
				a.max = e.Timestamp
			}
		}
	}
	for _, id := range sessionOrder {
		s := sessions[id]
		p.q(qSession, id, s.ev.External.Session, s.ev.Provider, s.ev.MachineID, store.Inbox, s.sim, s.max)
	}
	for _, id := range agentOrder {
		a := agents[id]
		p.q(qAgent, id, *a.ev.SessionID, a.ev.External.Agent, a.max)
	}
	for _, it := range items {
		if err := p.one(it); err != nil {
			return &badEvent{err}
		}
	}
	return p.flush()
}

func (p *projection) flush() error {
	if p.batch.Len() == 0 {
		return nil
	}
	b := p.batch
	p.batch = &pgx.Batch{}
	return p.tx.SendBatch(p.ctx, b).Close()
}

func (p *projection) one(it *item) error {
	e := it.ev
	at := e.Timestamp
	recent := it.received.Sub(at) < fresh
	switch e.Type {
	case event.SessionStarted, event.SessionUpdated, event.SessionEnded:
		return p.session(e, at)

	case event.MessageUser:
		var m event.Message
		if err := e.DecodePayload(&m); err != nil {
			return err
		}
		if !m.Synthetic && e.External.Agent == "" && strings.TrimSpace(m.Text) != "" {
			p.q(qPrompt, *e.SessionID, at, m.Text)
		}
		if e.External.Agent == "" && recent {
			p.q(qSessionStatus, *e.SessionID, event.SessionActive, e.Basis, at, "", "")
		}

	case event.AgentStarted, event.AgentUpdated, event.AgentCompleted, event.AgentFailed:
		var a event.Agent
		if err := e.DecodePayload(&a); err != nil {
			return err
		}
		parent := e.ParentAgentID
		if parent != nil && *parent == *e.AgentID {
			parent = nil
		}
		p.q(qAgentMeta, *e.AgentID, a.Name, a.AgentType, a.Role, a.Description, a.Model, parent, a.Result, a.Error, e.Type == event.AgentStarted, at)
		status := a.Status
		switch {
		case e.Type == event.AgentCompleted:
			status = event.StatusCompleted
		case e.Type == event.AgentFailed:
			status = event.StatusFailed
		case e.Type == event.AgentStarted && status == "":
			status = event.StatusRunning
		}
		if status != "" {
			if !validRunStatus(status) {
				return fmt.Errorf("unknown agent status %q", status)
			}
			p.q(qAgentStatus, *e.AgentID, status, e.Basis, at)
		}
		if a.Activity != "" {
			p.q(qAgentActivity, *e.AgentID, a.Activity, at)
		}

	case event.ToolStarted, event.CommandStarted:
		var t event.Tool
		if err := e.DecodePayload(&t); err != nil {
			return err
		}
		id := event.ToolCallID(*e.SessionID, e.External.ToolCall)
		command := ""
		if t.Command != nil {
			command = t.Command.Command
		}
		p.q(qToolStart, id, *e.SessionID, *e.AgentID, e.External.ToolCall, toolName(t), toolKind(e, t), t.InputSummary, jsonObject(t.Input), command, at)
		p.q(qAgentActivity, *e.AgentID, strings.TrimSpace(t.Name+" "+t.InputSummary), at)
		if recent {
			p.q(qSessionWake, *e.SessionID, at)
			p.q(qAgentWake, *e.AgentID, at)
		}

	case event.ToolCompleted, event.ToolFailed, event.CommandCompleted:
		var t event.Tool
		if err := e.DecodePayload(&t); err != nil {
			return err
		}
		status := event.StatusCompleted
		command := ""
		var exit *int
		if t.Command != nil {
			command, exit = t.Command.Command, t.Command.ExitCode
		}
		if e.Type == event.ToolFailed || (e.Type == event.CommandCompleted && exit != nil && *exit != 0) {
			status = event.StatusFailed
			if t.Status == event.StatusDenied || t.Status == event.StatusCancelled {
				status = t.Status
			}
		}
		id := event.ToolCallID(*e.SessionID, e.External.ToolCall)
		p.q(qToolEnd, id, *e.SessionID, *e.AgentID, e.External.ToolCall, toolName(t), toolKind(e, t), status, t.InputSummary, jsonObject(t.Input),
			command, t.OutputExcerpt, t.Truncated, t.Error, exit, at, t.DurationMS)
		p.q(qAgentActivity, *e.AgentID, "", at)
		if recent {
			p.q(qSessionWake, *e.SessionID, at)
		}

	case event.FileRead, event.FileModified:
		var f event.File
		if err := e.DecodePayload(&f); err != nil {
			return err
		}
		var tool *uuid.UUID
		if e.External.ToolCall != "" {
			tool = event.Ptr(event.ToolCallID(*e.SessionID, e.External.ToolCall))
		}
		p.q(qFile, e.EventID, *e.SessionID, e.AgentID, tool, f.Path, f.Change, f.Added, f.Removed, f.Patch, at)

	case event.UsageUpdated:
		var u event.Usage
		if err := e.DecodePayload(&u); err != nil {
			return err
		}
		p.q(qUsage, *e.SessionID, u.Key, e.AgentID, u.Scope, u.Model, u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheCreationTokens, u.EstimatedCostUSD, at)

	case event.ApprovalRequested:
		var a event.ApprovalRequest
		if err := e.DecodePayload(&a); err != nil {
			return err
		}
		var risk any
		if a.Risk != nil {
			if a.Risk.Reasons == nil {
				a.Risk.Reasons = []string{}
			}
			risk = a.Risk
		}
		p.q(qApproval, a.ApprovalID, *e.SessionID, e.AgentID, e.ExecutionID, a.ToolName, a.Action, jsonObject(a.Input), a.Reason, risk, a.Decidable, at, a.ExpiresAt)
		if recent {
			p.q(qSessionStatus, *e.SessionID, event.SessionWaiting, e.Basis, at, a.Action, "")
		}
		p.out.kind("approvals")
		p.out.wake = append(p.out.wake, "approval:"+a.ApprovalID.String())
		if a.Decidable && !p.replay {
			p.notify("approval", "warn", "Approval needed: "+a.ToolName, a.Action, "/approvals?id="+a.ApprovalID.String(), a.ApprovalID.String())
		}

	case event.ApprovalResolved:
		var a event.ApprovalResolution
		if err := e.DecodePayload(&a); err != nil {
			return err
		}
		p.q(qApprovalUpdate, a.ApprovalID, a.Status, at, a.By, a.Reason)
		p.q(qApprovalStub, a.ApprovalID, e.SessionID, a.Status, at, a.By, a.Reason)
		p.q(qAfterApproval, a.ApprovalID, at)
		p.out.kind("approvals")
		p.out.wake = append(p.out.wake, "approval:"+a.ApprovalID.String())

	case event.ArtifactCreated:
		var a event.Artifact
		if err := e.DecodePayload(&a); err != nil {
			return err
		}
		p.q(qArtifact, a.ArtifactID, it.task, e.SessionID, e.AgentID, e.ExecutionID, a.Kind, a.Title, a.Mime, a.Content, a.URI, a.Truncated, at)

	case event.ExecutionUpdated:
		var x event.Execution
		if err := e.DecodePayload(&x); err != nil {
			return err
		}
		p.q(qExecution, *e.ExecutionID, x.Status, e.Basis, x.Reason, at, x.ExitCode, x.ProviderOutcome, x.Result, x.Error, x.EstimatedCostUSD)
		p.executions[*e.ExecutionID] = true
		p.out.wake = append(p.out.wake, "commands")

	case event.DeliveryUpdated:
		if p.replay {
			return nil // messages and files are not a projection
		}
		var d event.Delivery
		if err := e.DecodePayload(&d); err != nil {
			return err
		}
		for _, f := range d.Files {
			p.q(qFileDelivery, *e.ExecutionID, f.AttachmentID, f.Status, f.Mechanism, f.Error, at)
		}
		switch d.Status {
		case "":
		case event.DeliveryReturned:
			p.q(qMessageFiles, *e.ExecutionID, d.MessageID)
			p.q(qMessageBack, *e.ExecutionID, d.MessageID)
		default:
			p.q(qMessageDelivery, *e.ExecutionID, d.MessageID, d.Status, d.Error, at)
		}
		p.out.kind("tasks")
		p.out.kind("executions")

	case event.PermissionChanged:
		return p.permission(it)

	case event.TaskCreated, event.TaskStarted, event.TaskUpdated, event.TaskCompleted, event.TaskFailed:
		if it.trusted {
			p.out.kind("tasks")
			return nil // the task was written by the operation that made the event
		}
		var t event.Task
		if err := e.DecodePayload(&t); err != nil {
			return err
		}
		status, has := providerTaskStatus(e.Type, t.Status)
		p.q(qProviderTask, *e.TaskID, *e.SessionID, t.ParentTaskID, t.Title, e.External.Task, at, t.Description, status, has)
		p.q(qProviderTaskSession, *e.TaskID, *e.SessionID)
		p.out.kind("tasks")

	case event.NotificationRaised, event.MessageAssistant:
		// Kept as history only.
	}
	return nil
}

func (p *projection) session(e *event.Event, at time.Time) error {
	var s event.Session
	if err := e.DecodePayload(&s); err != nil {
		return err
	}
	id := *e.SessionID
	branch, commit, worktree := "", "", false
	if r := s.Repository; r != nil {
		branch, commit, worktree = r.Branch, r.Commit, r.IsWorktree
	}
	p.q(qSessionMeta, id, at, s.Title, s.Cwd, branch, commit, worktree, s.Model, s.PermissionMode, s.Entrypoint, s.ClientVersion, s.PID)
	if r := s.Repository; r != nil && r.Root != "" {
		kind, name := r.Kind, r.Name
		if kind != "git" {
			kind = "directory"
		}
		if name == "" {
			name = r.Root
		}
		rid := RepositoryID(e.MachineID, r)
		home := r.MainWorktree
		if home == "" {
			home = r.Root
		}
		p.q(qRepository, rid, store.Inbox, name, kind, r.Remote, e.MachineID, home)
		p.q(qLocation, rid, e.MachineID, r.Root, r.Branch, r.Commit, r.IsWorktree, at)
		p.q(qSessionRepository, id, rid)
		p.out.kind("repositories")
	}
	switch e.Type {
	case event.SessionStarted:
		p.q(`UPDATE sessions SET started_at = least(started_at, $2) WHERE id = $1`, id, at)
		if s.Status == "" {
			s.Status = event.SessionIdle // it waits for the first prompt
		}
	case event.SessionEnded:
		s.Status = event.SessionEndedSt
	}
	if s.Status == "" {
		return nil
	}
	switch s.Status {
	case event.SessionActive, event.SessionIdle, event.SessionWaiting, event.SessionEndedSt, event.SessionStale, event.SessionUnknown:
	default:
		return fmt.Errorf("unknown session status %q", s.Status)
	}
	p.q(qSessionStatus, id, s.Status, e.Basis, at, s.WaitingFor, s.EndReason)
	if s.Status == event.SessionEndedSt {
		p.q(qEndAgents, id, at)
		p.q(qEndTools, id, at)
		p.q(qEndApprovals, id, at)
		p.out.kind("approvals")
	}
	return nil
}

// notify adds one notification. The ID is derived, so a repeat adds nothing.
func (p *projection) notify(kind, severity, title, body, link, key string) {
	setting := kind
	p.q(`INSERT INTO notifications (id, kind, severity, title, body, link)
SELECT $1, $2, $3, $4, $5, $6 WHERE coalesce((SELECT (value -> 'notify' ->> $7)::boolean FROM settings WHERE key = 'settings'), true)
ON CONFLICT (id) DO NOTHING`, uuid.NewSHA1(repoNamespace, []byte("notification\x1f"+kind+"\x1f"+key)), kind, severity, title, clip(body, 400), link, setting)
	p.out.kind("notifications")
}

const qInsertEvents = `INSERT INTO events (event_id, schema_version, event_type, occurred_at, received_at, provider, machine_id, workspace_id, session_id,
 task_id, agent_id, parent_agent_id, execution_id, correlation_id, causation_id, external, source, basis, severity, simulated, summary, payload, raw)
SELECT x.event_id, x.schema_version, x.event_type, x."timestamp", x.received_at, x.provider, x.machine_id,
 coalesce(s.workspace_id, t.workspace_id), x.session_id, x.task_id, x.agent_id, x.parent_agent_id, x.execution_id,
 nullif(x.correlation_id, ''), x.causation_id, x.external, x.source, x.basis, x.severity, coalesce(x.simulated, false), nullif(x.summary, ''), x.payload, x.raw
FROM jsonb_to_recordset($1::jsonb) AS x(ord int, event_id uuid, schema_version int, event_type text, "timestamp" timestamptz, received_at timestamptz,
 provider text, machine_id uuid, session_id uuid, task_id uuid, agent_id uuid, parent_agent_id uuid, execution_id uuid, correlation_id text,
 causation_id uuid, external jsonb, source text, basis text, severity text, simulated boolean, summary text, payload jsonb, raw jsonb)
LEFT JOIN sessions s ON s.id = x.session_id LEFT JOIN tasks t ON t.id = x.task_id
ORDER BY x.ord
RETURNING seq, event_id, workspace_id,
 (SELECT coalesce(a.name, a.agent_type, CASE WHEN a.is_main THEN 'Main agent' END) FROM agents a WHERE a.id = events.agent_id),
 (SELECT coalesce(s.title, left(s.first_prompt, 200)) FROM sessions s WHERE s.id = events.session_id)`

type storedEvent struct {
	Ord int `json:"ord"`
	*event.Event
	ReceivedAt time.Time `json:"received_at"`
}

// streamEvent is the Event schema of the API without payload and raw.
type streamEvent struct {
	*event.Event
	Payload      *struct{}  `json:"payload,omitempty"`
	Raw          *struct{}  `json:"raw,omitempty"`
	Seq          int64      `json:"seq"`
	WorkspaceID  *uuid.UUID `json:"workspace_id"`
	ReceivedAt   time.Time  `json:"received_at"`
	AgentName    *string    `json:"agent_name"`
	SessionTitle *string    `json:"session_title"`
}

func (p *projection) insertEvents(items []*item) error {
	recs := make([]storedEvent, len(items))
	byID := make(map[uuid.UUID]*item, len(items))
	for i, it := range items {
		it.ev.TaskID = it.task
		if it.ev.Type == event.ArtifactCreated {
			it.ev.Payload = withoutContent(it.ev.Payload) // the content is in the artifacts table
		}
		recs[i] = storedEvent{i, it.ev, it.received}
		byID[it.ev.EventID] = it
	}
	body, err := json.Marshal(recs)
	if err != nil {
		return &badEvent{err}
	}
	rows, err := p.tx.Query(p.ctx, qInsertEvents, string(body))
	if err != nil {
		return err
	}
	var id uuid.UUID
	var se streamEvent
	_, err = pgx.ForEachRow(rows, []any{&se.Seq, &id, &se.WorkspaceID, &se.AgentName, &se.SessionTitle}, func() error {
		it := byID[id]
		se.Event, se.ReceivedAt = it.ev, it.received
		b, err := json.Marshal(se)
		if err != nil {
			return err
		}
		li := live.Item{Seq: se.Seq, JSON: b}
		if se.WorkspaceID != nil {
			li.Workspace = *se.WorkspaceID
		}
		p.out.items = append(p.out.items, li)
		return nil
	})
	sort.Slice(p.out.items, func(i, j int) bool { return p.out.items[i].Seq < p.out.items[j].Seq })
	return err
}

func withoutContent(payload json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(payload, &m) != nil {
		return payload
	}
	delete(m, "content")
	b, _ := json.Marshal(m)
	return b
}

func providerTaskStatus(t event.Type, given string) (status string, known bool) {
	switch t {
	case event.TaskCompleted:
		return "COMPLETED", true
	case event.TaskFailed:
		return "FAILED", true
	case event.TaskStarted:
		return "RUNNING", true
	case event.TaskCreated:
		if given == "" {
			return "READY", true
		}
	}
	switch given {
	case "READY", "RUNNING", "BLOCKED", "CANCELLED", "COMPLETED", "FAILED", "PLANNING":
		return given, true
	}
	return "READY", false
}

func validRunStatus(s string) bool {
	switch s {
	case event.StatusRunning, event.StatusIdle, event.StatusCompleted, event.StatusFailed, event.StatusCancelled, event.StatusUnknown:
		return true
	}
	return false
}

func toolName(t event.Tool) string {
	if t.Name == "" {
		return "unknown"
	}
	return t.Name
}

func toolKind(e *event.Event, t event.Tool) string {
	switch {
	case t.Kind != "":
		return t.Kind
	case e.Type == event.CommandStarted || e.Type == event.CommandCompleted:
		return "command"
	}
	return "other"
}

func jsonObject(m map[string]any) any {
	if len(m) == 0 {
		return nil
	}
	return m
}

// stripNUL removes \u0000, which PostgreSQL cannot store in text or jsonb.
func stripNUL(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(`\u0000`)) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return raw
	}
	b, err := json.Marshal(cleanValue(v))
	if err != nil {
		return raw
	}
	return b
}

func cleanValue(v any) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, "\x00", "")
	case []any:
		for i := range x {
			x[i] = cleanValue(x[i])
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, y := range x {
			out[strings.ReplaceAll(k, "\x00", "")] = cleanValue(y)
		}
		return out
	}
	return v
}

func validText(b []byte) string {
	return strings.ReplaceAll(strings.ToValidUTF8(string(b), "\uFFFD"), "\x00", "")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
