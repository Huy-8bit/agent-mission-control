package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	sessionDoc = `to_jsonb(v) - 'workspace_id' - 'repository_id' - 'machine_id'`
	doc        = `to_jsonb(v)`
)

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) error {
	q, wh := r.URL.Query(), &where{}
	wh.uuid(q, "workspace_id", "workspace_id = ?")
	wh.uuid(q, "repository_id", "repository_id = ?")
	wh.uuid(q, "project_id", "id IN (SELECT amc_project_sessions(?))")
	wh.uuid(q, "machine_id", "machine_id = ?")
	wh.text(q, "provider", "provider = ?")
	wh.list(q, "status", "status = ANY(?)")
	wh.time(q, "from", "last_activity_at >= ?")
	wh.time(q, "to", "coalesce(started_at, last_activity_at) <= ?")
	wh.search(q, "(title ILIKE ? OR cwd ILIKE ? OR branch ILIKE ? OR external_id ILIKE ?)")
	wh.add(notAssistantSession)
	return s.sendPage(w, r, wh, "v_sessions v", sessionDoc, "last_activity_at", 50)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendOne(w, r, `SELECT `+sessionDoc+` FROM v_sessions v WHERE id = $1`, id)
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendOne(w, r, `SELECT to_jsonb(v) FROM v_agents v WHERE id = $1`, id)
}

func (s *Server) listToolCalls(w http.ResponseWriter, r *http.Request) error {
	q, wh := r.URL.Query(), &where{}
	wh.uuid(q, "session_id", "session_id = ?")
	wh.uuid(q, "agent_id", "agent_id = ?")
	wh.uuid(q, "task_id", inTask)
	wh.text(q, "kind", "kind = ?")
	wh.list(q, "status", "status = ANY(?)")
	return s.sendPage(w, r, wh, "tool_calls v", `to_jsonb(v) - 'external_id' - 'at'`, "at", 100)
}

func (s *Server) listChanges(w http.ResponseWriter, r *http.Request) error {
	q, wh := r.URL.Query(), &where{}
	if q.Get("include_reads") != "true" {
		wh.add("change <> 'read'")
	}
	wh.uuid(q, "workspace_id", "session_id IN (SELECT id FROM sessions WHERE workspace_id = ?)")
	wh.uuid(q, "project_id", "session_id IN (SELECT amc_project_sessions(?))")
	wh.uuid(q, "session_id", "session_id = ?")
	wh.uuid(q, "agent_id", "agent_id = ?")
	wh.uuid(q, "task_id", inTask)
	wh.search(q, "path ILIKE ?")
	return s.sendPage(w, r, wh, "file_changes v", `to_jsonb(v) || (SELECT jsonb_build_object(
 'task_id', (SELECT coalesce(t.merged_into, t.id) FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id WHERE ts.session_id = v.session_id ORDER BY (t.origin = 'inferred'), ts.created_at LIMIT 1),
 'relative_path', coalesce((SELECT substr(v.path, length(l.root) + 2) FROM repository_locations l
   WHERE l.repository_id = s.repository_id AND l.machine_id = s.machine_id AND starts_with(v.path, l.root || '/') ORDER BY length(l.root) DESC LIMIT 1), v.path))
 FROM sessions s WHERE s.id = v.session_id)`, "at", 100)
}

func (s *Server) listArtifacts(w http.ResponseWriter, r *http.Request) error {
	q, wh := r.URL.Query(), &where{}
	wh.uuid(q, "workspace_id", "workspace_id = ?")
	wh.uuid(q, "project_id", "session_id IN (SELECT amc_project_sessions(?))")
	wh.uuid(q, "session_id", "session_id = ?")
	if q.Get("task_id") != "" {
		id, err := uuid.Parse(q.Get("task_id"))
		if err != nil {
			return invalidField("task_id", "task_id must be a UUID")
		}
		wh.add("(task_id = ? OR (task_id IS NULL AND "+inTask+"))", id, id)
	}
	wh.text(q, "kind", "kind = ?")
	return s.sendPage(w, r, wh, "artifacts v", `to_jsonb(v) - 'content' - 'workspace_id' || jsonb_build_object('size', coalesce(octet_length(content), 0))`, "created_at", 50)
}

func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendOne(w, r, `SELECT to_jsonb(v) - 'workspace_id' || jsonb_build_object('size', coalesce(octet_length(content), 0), 'content', coalesce(content, '')) FROM artifacts v WHERE id = $1`, id)
}

func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) error {
	q, wh := r.URL.Query(), &where{}
	wh.uuid(q, "workspace_id", "workspace_id = ?")
	wh.uuid(q, "project_id", "session_id IN (SELECT amc_project_sessions(?))")
	wh.list(q, "status", "status = ANY(?)")
	wh.uuid(q, "session_id", "session_id = ?")
	wh.uuid(q, "task_id", inTask)
	return s.sendPage(w, r, wh, "v_approvals v", `to_jsonb(v) - 'workspace_id'`, "requested_at", 50)
}

// --- graph and timeline ---

func (s *Server) graph(w http.ResponseWriter, r *http.Request) error {
	ctx, q := r.Context(), r.URL.Query()
	limit, err := pageLimit(q, 500)
	if err != nil {
		return err
	}
	wh := &where{}
	wh.add("session_id NOT IN (" + hiddenSessions + ")")
	wh.uuid(q, "session_id", "session_id = ?")
	wh.uuid(q, "task_id", inTask)
	wh.uuid(q, "workspace_id", "session_id IN (SELECT id FROM sessions WHERE workspace_id = ?)")
	wh.uuid(q, "project_id", "session_id IN (SELECT amc_project_sessions(?))")
	if q.Get("active") == "true" {
		wh.add(`session_id IN (SELECT id FROM sessions WHERE status IN ('ACTIVE', 'IDLE', 'WAITING_FOR_APPROVAL') OR last_activity_at > now() - interval '1 hour')`)
		wh.add(`(is_main OR status = 'RUNNING' OR last_activity_at > now() - interval '1 hour')`)
	}
	if wh.err != nil {
		return wh.err
	}
	// Main agents first, so that a cut never leaves a tree without its root.
	agents, err := s.list(ctx, fmt.Sprintf(`SELECT to_jsonb(v) FROM v_agents v JOIN (SELECT id FROM agents%s
 ORDER BY is_main DESC, last_activity_at DESC LIMIT %d) x USING (id) ORDER BY v.started_at NULLS LAST, v.id`, wh.sql(), limit+1), wh.args...)
	if err != nil {
		return err
	}
	truncated := len(agents) > limit
	if truncated {
		agents = agents[:limit]
	}
	sessionIDs, taskIDs := map[string]bool{}, map[string]bool{}
	for _, a := range agents {
		var x struct {
			SessionID string  `json:"session_id"`
			TaskID    *string `json:"task_id"`
		}
		if err := json.Unmarshal(a, &x); err != nil {
			return err
		}
		sessionIDs[x.SessionID] = true
		if x.TaskID != nil {
			taskIDs[*x.TaskID] = true
		}
	}
	sessions, err := s.list(ctx, `SELECT `+sessionDoc+` FROM v_sessions v WHERE id = ANY($1::uuid[])`, setKeys(sessionIDs))
	if err != nil {
		return err
	}
	tasks, err := s.list(ctx, `SELECT to_jsonb(v) FROM v_tasks v WHERE id = ANY($1::uuid[])`, setKeys(taskIDs))
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"agents": agents, "sessions": sessions, "tasks": tasks, "truncated": truncated})
	return nil
}

func setKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

type span struct {
	ID           string     `json:"id"`
	ParentID     *string    `json:"parent_id"`
	Kind         string     `json:"kind"`
	RefID        *uuid.UUID `json:"ref_id,omitempty"`
	Name         string     `json:"name"`
	Detail       *string    `json:"detail"`
	Status       string     `json:"status"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at"`
	EstimatedEnd bool       `json:"estimated_end"`
}

// timeline builds spans from the projections. An end that was not observed is set to
// the last activity and marked as estimated.
func (s *Server) timeline(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := pageLimit(q, 500)
	if err != nil {
		return err
	}
	limit *= 4
	wh := &where{}
	wh.uuid(q, "session_id", "id = ?")
	wh.uuid(q, "task_id", "id IN (SELECT ts.session_id FROM task_sessions ts WHERE ts.task_id = ?)")
	if wh.err != nil {
		return wh.err
	}
	if len(wh.conds) != 1 {
		return badRequest("Give session_id or task_id.")
	}
	rows, err := s.pool.Query(r.Context(), `
WITH ss AS (SELECT * FROM sessions`+wh.sql()+`)
SELECT 'execution:' || e.id, NULL, 'execution', e.id, 'Attempt ' || e.attempt, e.status_reason, e.status, coalesce(e.started_at, e.requested_at), e.ended_at, false, 0
 FROM executions e WHERE e.session_id IN (SELECT id FROM ss)
UNION ALL
SELECT 'session:' || s.id, (SELECT 'execution:' || e.id FROM executions e WHERE e.session_id = s.id AND NOT e.resume ORDER BY attempt LIMIT 1), 'session', s.id,
 coalesce(s.title, left(s.first_prompt, 200), 'Session ' || left(s.external_id, 8)), s.cwd, s.status, coalesce(s.started_at, s.first_prompt_at, s.last_activity_at),
 CASE WHEN s.ended_at IS NOT NULL THEN greatest(s.ended_at, s.last_activity_at) WHEN s.status IN ('STALE', 'UNKNOWN') THEN s.last_activity_at END,
 s.status IN ('STALE', 'UNKNOWN') OR (s.ended_at IS NOT NULL AND s.status_basis = 'inferred'), 1 FROM ss s
UNION ALL
SELECT 'agent:' || a.id, CASE WHEN a.parent_agent_id IS NOT NULL THEN 'agent:' || a.parent_agent_id ELSE 'session:' || a.session_id END, 'agent', a.id,
 coalesce(a.name, a.description, a.agent_type, CASE WHEN a.is_main THEN 'Main agent' ELSE 'Sub-agent' END), a.agent_type, a.status,
 coalesce(a.started_at, a.last_activity_at), CASE WHEN a.status IN ('RUNNING', 'IDLE') THEN NULL ELSE coalesce(a.ended_at, a.last_activity_at) END,
 a.ended_at IS NULL AND a.status NOT IN ('RUNNING', 'IDLE') OR a.status_basis = 'inferred' AND a.ended_at IS NOT NULL, 2
 FROM agents a WHERE a.session_id IN (SELECT id FROM ss)
UNION ALL
(SELECT 'tool:' || t.id, 'agent:' || t.agent_id, CASE WHEN t.kind = 'command' THEN 'command' ELSE 'tool' END, t.id, t.name, coalesce(t.command, t.input_summary), t.status,
 coalesce(t.started_at, t.at - make_interval(secs => coalesce(t.duration_ms, 0) / 1000.0)), CASE WHEN t.status = 'RUNNING' THEN NULL ELSE coalesce(t.ended_at, t.at) END,
 t.ended_at IS NULL AND t.status <> 'RUNNING', 3
 FROM tool_calls t WHERE t.session_id IN (SELECT id FROM ss) ORDER BY t.at DESC LIMIT `+strconv.Itoa(limit+1)+`)
UNION ALL
SELECT 'approval:' || p.id, coalesce('agent:' || p.agent_id, 'session:' || p.session_id), 'approval', p.id, 'Approval: ' || p.tool_name, p.action, p.status,
 p.requested_at, p.resolved_at, false, 4 FROM approvals p WHERE p.session_id IN (SELECT id FROM ss)
ORDER BY 11, 8, 1`, wh.args...)
	if err != nil {
		return err
	}
	spans := []span{}
	var sp span
	var ord, tools int
	_, err = pgx.ForEachRow(rows, []any{&sp.ID, &sp.ParentID, &sp.Kind, &sp.RefID, &sp.Name, &sp.Detail, &sp.Status, &sp.StartedAt, &sp.EndedAt, &sp.EstimatedEnd, &ord}, func() error {
		if ord == 3 {
			tools++
		}
		if sp.EndedAt != nil && sp.EndedAt.Before(sp.StartedAt) {
			end := sp.StartedAt
			sp.EndedAt = &end
		}
		spans = append(spans, sp)
		return nil
	})
	if err != nil {
		return err
	}
	var from, to *time.Time
	for i := range spans {
		if t := spans[i].StartedAt; from == nil || t.Before(*from) {
			from = &t
		}
		end := spans[i].StartedAt
		if spans[i].EndedAt != nil {
			end = *spans[i].EndedAt
		}
		if to == nil || end.After(*to) {
			to = &end
		}
	}
	// A parent that is not in the result would hide its children.
	known := map[string]bool{}
	for _, x := range spans {
		known[x.ID] = true
	}
	for i := range spans {
		if p := spans[i].ParentID; p != nil && !known[*p] {
			spans[i].ParentID = nil
		}
	}
	writeJSON(w, 200, map[string]any{"from": from, "to": to, "spans": spans, "truncated": tools > limit})
	return nil
}

// --- events ---

const eventDoc = `jsonb_strip_nulls(jsonb_build_object('event_id', e.event_id, 'schema_version', e.schema_version, 'event_type', e.event_type,
 'timestamp', e.occurred_at, 'provider', e.provider, 'machine_id', e.machine_id, 'session_id', e.session_id, 'task_id', e.task_id, 'agent_id', e.agent_id,
 'parent_agent_id', e.parent_agent_id, 'execution_id', e.execution_id, 'correlation_id', e.correlation_id, 'causation_id', e.causation_id,
 'external', e.external, 'source', e.source, 'basis', e.basis, 'severity', e.severity, 'simulated', e.simulated, 'summary', e.summary, 'seq', e.seq,
 'received_at', e.received_at)) || jsonb_build_object('payload', coalesce(e.payload, '{}'), 'workspace_id', e.workspace_id,
 'agent_name', (SELECT coalesce(a.name, a.agent_type, CASE WHEN a.is_main THEN 'Main agent' END) FROM agents a WHERE a.id = e.agent_id),
 'session_title', (SELECT coalesce(s.title, left(s.first_prompt, 200)) FROM sessions s WHERE s.id = e.session_id))`

func eventFilter(q url.Values) *where {
	wh := &where{}
	wh.uuid(q, "workspace_id", "e.workspace_id = ?")
	wh.uuid(q, "project_id", "e.session_id IN (SELECT amc_project_sessions(?))")
	wh.uuid(q, "machine_id", "e.machine_id = ?")
	wh.text(q, "provider", "e.provider = ?")
	wh.uuid(q, "session_id", "e.session_id = ?")
	wh.uuid(q, "agent_id", "e.agent_id = ?")
	wh.uuid(q, "execution_id", "e.execution_id = ?")
	wh.text(q, "correlation_id", "e.correlation_id = ?")
	if v := q.Get("task_id"); v != "" {
		if id, err := uuid.Parse(v); err != nil {
			wh.err = invalidField("task_id", "task_id must be a UUID")
		} else {
			wh.add("(e.task_id = ? OR e.session_id IN (SELECT ts.session_id FROM task_sessions ts WHERE ts.task_id = ?))", id, id)
		}
	}
	if v := q.Get("type"); v != "" {
		var exact []string
		var conds []string
		var args []any
		for _, t := range strings.Split(v, ",") {
			if group, ok := strings.CutSuffix(t, ".*"); ok {
				conds = append(conds, "e.event_type LIKE ?")
				args = append(args, strings.NewReplacer("%", "", "_", "").Replace(group)+".%")
			} else {
				exact = append(exact, t)
			}
		}
		if len(exact) > 0 {
			conds = append(conds, "e.event_type = ANY(?)")
			args = append(args, exact)
		}
		wh.add("("+strings.Join(conds, " OR ")+")", args...)
	}
	wh.list(q, "severity", "e.severity = ANY(?)")
	wh.time(q, "from", "e.occurred_at >= ?")
	wh.time(q, "to", "e.occurred_at <= ?")
	wh.search(q, "e.summary ILIKE ?")
	return wh
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := pageLimit(q, 100)
	if err != nil {
		return err
	}
	wh := eventFilter(q)
	order, cmp := "DESC", "<"
	if q.Get("order") == "asc" {
		order, cmp = "ASC", ">"
	}
	if c := q.Get("cursor"); c != "" {
		n, err := strconv.ParseInt(c, 10, 64)
		if err != nil {
			return invalidField("cursor", "This cursor is not valid")
		}
		wh.add("e.seq "+cmp+" ?", n)
	}
	if wh.err != nil {
		return wh.err
	}
	items, last, more, err := s.events(r.Context(), wh, order, limit)
	if err != nil {
		return err
	}
	var next *string
	if more {
		c := strconv.FormatInt(last, 10)
		next = &c
	}
	writeJSON(w, 200, map[string]any{"items": items, "next_cursor": next})
	return nil
}

// hiddenSessions are those of runs that Mission Control makes for itself.
const hiddenSessions = `SELECT x.session_id FROM executions x JOIN tasks h ON h.id = x.task_id WHERE h.hidden AND x.session_id IS NOT NULL`

func (s *Server) events(ctx context.Context, wh *where, order string, limit int) (items []json.RawMessage, last int64, more bool, err error) {
	wh.add("(e.session_id IS NULL OR e.session_id NOT IN (" + hiddenSessions + "))")
	wh.add("(e.task_id IS NULL OR e.task_id NOT IN (SELECT id FROM tasks WHERE hidden))")
	wh.add("(e.execution_id IS NULL OR e.execution_id NOT IN (SELECT x.id FROM executions x JOIN tasks h ON h.id = x.task_id WHERE h.hidden))")
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`SELECT %s, e.seq FROM events e%s ORDER BY e.seq %s LIMIT %d`, eventDoc, wh.sql(), order, limit+1), wh.args...)
	if err != nil {
		return nil, 0, false, err
	}
	items = []json.RawMessage{}
	var item json.RawMessage
	var seq int64
	_, err = pgx.ForEachRow(rows, []any{&item, &seq}, func() error {
		if len(items) == limit {
			more = true
			return nil
		}
		items = append(items, append(json.RawMessage(nil), item...))
		last = seq
		return nil
	})
	return items, last, more, err
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "event_id")
	if err != nil {
		return err
	}
	return s.sendOne(w, r, `SELECT `+eventDoc+` || jsonb_strip_nulls(jsonb_build_object('raw', e.raw)) FROM events e WHERE e.event_id = $1`, id)
}
