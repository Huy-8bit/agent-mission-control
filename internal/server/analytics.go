package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

// scope holds the filters shared by the overview and the analytics page, as two CTEs:
// s = matching sessions, k = matching tasks. $1 and $2 are the time range.
type scope struct {
	cte      string
	args     []any
	from, to time.Time
}

func readScope(q url.Values, def time.Duration) (*scope, error) {
	now := time.Now().UTC()
	sc := &scope{from: now.Add(-def), to: now}
	for name, t := range map[string]*time.Time{"from": &sc.from, "to": &sc.to} {
		if v := q.Get(name); v != "" {
			x, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return nil, invalidField(name, name+" must be an RFC 3339 time")
			}
			*t = x.UTC()
		}
	}
	if !sc.from.Before(sc.to) {
		return nil, invalidField("from", "from must be before to")
	}
	a, b := &where{args: []any{sc.from, sc.to}}, &where{}
	a.uuid(q, "workspace_id", "workspace_id = ?")
	a.uuid(q, "repository_id", "repository_id = ?")
	a.uuid(q, "project_id", "id IN (SELECT amc_project_sessions(?))")
	a.text(q, "provider", "provider = ?")
	a.uuid(q, "machine_id", "machine_id = ?")
	b.args = a.args
	b.uuid(q, "workspace_id", "workspace_id = ?")
	b.uuid(q, "repository_id", "repository_id = ?")
	b.uuid(q, "project_id", "project_id = ?")
	b.text(q, "provider", "provider = ?")
	b.uuid(q, "machine_id", "id IN (SELECT ts.task_id FROM task_sessions ts JOIN s ON s.id = ts.session_id WHERE s.machine_id = ?)")
	if a.err != nil {
		return nil, a.err
	}
	sc.args = b.args
	// The first use of $1 and $2 gives them a type even when a query does not need them.
	sc.cte = `WITH range AS (SELECT $1::timestamptz AS a, $2::timestamptz AS b), s AS (SELECT * FROM sessions` + a.sql() + `), k AS (SELECT * FROM tasks` + b.sql() + ` AND merged_into IS NULL AND stage IS NULL AND NOT assistant) `
	return sc, nil
}

func (s *Server) scoped(ctx context.Context, sc *scope, sql string) ([]json.RawMessage, error) {
	return s.list(ctx, sc.cte+sql, sc.args...)
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) error {
	sc, err := readScope(r.URL.Query(), 24*time.Hour)
	if err != nil {
		return err
	}
	ctx := r.Context()
	bucket := "day"
	switch d := sc.to.Sub(sc.from); {
	case d <= 3*time.Hour:
		bucket = "minute"
	case d <= 4*24*time.Hour:
		bucket = "hour"
	}
	counts, err := s.one(ctx, sc.cte+`SELECT jsonb_build_object(
 'workspaces', (SELECT count(*) FROM workspaces WHERE archived_at IS NULL),
 'projects', (SELECT count(*) FROM projects),
 'machines_connected', (SELECT count(*) FROM machines WHERE NOT virtual AND amc_machine_connected(last_seen_at)),
 'machines_total', (SELECT count(*) FROM machines WHERE NOT virtual),
 'sessions_active', (SELECT count(*) FROM s WHERE status IN ('ACTIVE', 'WAITING_FOR_APPROVAL')),
 'sessions_total', (SELECT count(*) FROM s WHERE last_activity_at >= $1 AND coalesce(started_at, last_activity_at) <= $2),
 'tasks_running', (SELECT count(*) FROM k WHERE status IN ('RUNNING', 'PLANNING', 'WAITING_FOR_AGENT', 'RETRYING')),
 'tasks_waiting', (SELECT count(*) FROM k WHERE status IN ('WAITING_FOR_USER', 'WAITING_FOR_APPROVAL')),
 'tasks_blocked', (SELECT count(*) FROM k WHERE status = 'BLOCKED'),
 'tasks_completed', (SELECT count(*) FROM k WHERE status = 'COMPLETED' AND completed_at BETWEEN $1 AND $2),
 'tasks_failed', (SELECT count(*) FROM k WHERE status IN ('FAILED', 'INTERRUPTED') AND coalesce(completed_at, status_at) BETWEEN $1 AND $2),
 'approvals_pending', (SELECT count(*) FROM approvals a JOIN s ON s.id = a.session_id WHERE a.status = 'PENDING'),
 'agents_active', (SELECT count(*) FROM agents a JOIN s ON s.id = a.session_id WHERE a.status = 'RUNNING'),
 'subagents_active', (SELECT count(*) FROM agents a JOIN s ON s.id = a.session_id WHERE a.status = 'RUNNING' AND NOT a.is_main))`, sc.args...)
	if err != nil {
		return err
	}
	step := "1 " + bucket
	trend, err := s.scoped(ctx, sc, `, b AS (SELECT generate_series(date_trunc('`+bucket+`', $1::timestamptz), $2::timestamptz, interval '`+step+`') AS at),
 t AS (SELECT date_trunc('`+bucket+`', c.at) AS at, count(*) AS n, count(*) FILTER (WHERE c.status = 'FAILED') AS e FROM tool_calls c JOIN s ON s.id = c.session_id WHERE c.at BETWEEN $1 AND $2 GROUP BY 1),
 n AS (SELECT date_trunc('`+bucket+`', started_at) AS at, count(*) AS n FROM s WHERE started_at BETWEEN $1 AND $2 GROUP BY 1)
SELECT jsonb_build_object('at', b.at, 'sessions', coalesce(n.n, 0), 'tool_calls', coalesce(t.n, 0), 'tool_errors', coalesce(t.e, 0))
FROM b LEFT JOIN t ON t.at = b.at LEFT JOIN n ON n.at = b.at ORDER BY b.at`)
	if err != nil {
		return err
	}
	workspaces, err := s.scoped(ctx, sc, `SELECT jsonb_build_object('id', w.id, 'name', w.name,
 'sessions_active', (SELECT count(*) FROM s WHERE s.workspace_id = w.id AND s.status IN ('ACTIVE', 'WAITING_FOR_APPROVAL')),
 'agents_active', (SELECT count(*) FROM agents a JOIN s ON s.id = a.session_id WHERE s.workspace_id = w.id AND a.status = 'RUNNING'),
 'tasks_active', (SELECT count(*) FROM k WHERE k.workspace_id = w.id AND k.status IN ('RUNNING', 'PLANNING', 'WAITING_FOR_AGENT', 'RETRYING', 'WAITING_FOR_USER', 'WAITING_FOR_APPROVAL')),
 'tool_calls', coalesce(t.n, 0), 'tool_errors', coalesce(t.e, 0),
 'approvals_pending', (SELECT count(*) FROM approvals a JOIN s ON s.id = a.session_id WHERE s.workspace_id = w.id AND a.status = 'PENDING'),
 'last_activity_at', (SELECT max(last_activity_at) FROM s WHERE s.workspace_id = w.id))
FROM workspaces w LEFT JOIN (SELECT s.workspace_id, count(*) AS n, count(*) FILTER (WHERE c.status = 'FAILED') AS e
  FROM tool_calls c JOIN s ON s.id = c.session_id WHERE c.at BETWEEN $1 AND $2 GROUP BY 1) t ON t.workspace_id = w.id
WHERE w.archived_at IS NULL ORDER BY coalesce(t.n, 0) DESC, lower(w.name)`)
	if err != nil {
		return err
	}
	providers, err := s.list(ctx, `SELECT to_jsonb(v) FROM v_provider_status v ORDER BY machine_name, descriptor ->> 'id'`)
	if err != nil {
		return err
	}
	attention, err := s.scoped(ctx, sc, `SELECT jsonb_strip_nulls(jsonb_build_object('kind', kind, 'id', id, 'title', title, 'detail', detail, 'at', at)) FROM (
 SELECT 0 AS o, 'approval' AS kind, a.id, a.tool_name AS title, a.action AS detail, a.requested_at AS at FROM approvals a JOIN s ON s.id = a.session_id WHERE a.status = 'PENDING'
 UNION ALL SELECT 1, 'task_waiting', id, title, status_reason, status_at FROM k WHERE status = 'WAITING_FOR_USER' AND origin <> 'inferred'
 UNION ALL SELECT 2, 'task_failed', id, title, coalesce(status_reason, error), status_at FROM k WHERE status IN ('FAILED', 'INTERRUPTED') AND status_at BETWEEN $1 AND $2
 UNION ALL SELECT 3, 'machine_offline', id, display_name, 'The collector is not connected', last_seen_at FROM machines
   WHERE NOT virtual AND NOT amc_machine_connected(last_seen_at) AND last_seen_at > now() - interval '7 days'
 UNION ALL SELECT 4, 'session_waiting', id, coalesce(title, left(first_prompt, 200), external_id), waiting_for, status_at FROM s
   WHERE status = 'WAITING_FOR_APPROVAL' AND NOT EXISTS (SELECT 1 FROM approvals a WHERE a.session_id = s.id AND a.status = 'PENDING')
 UNION ALL SELECT 5, 'task_blocked', id, title, status_reason, status_at FROM k WHERE status = 'BLOCKED') x ORDER BY o, at DESC LIMIT 50`)
	if err != nil {
		return err
	}
	const at = `status IN ('PLANNING', 'RUNNING', 'WAITING_FOR_AGENT', 'RETRYING', 'QUEUED', 'WAITING_FOR_APPROVAL')`
	active, err := s.scoped(ctx, sc, `, act AS (SELECT id FROM k WHERE archived_at IS NULL AND (`+at+` OR status IN ('WAITING_FOR_USER', 'BLOCKED') AND (origin NOT IN ('inferred', 'discovered') OR confirmed_at IS NOT NULL))
  ORDER BY (`+at+`) DESC, last_activity_at DESC LIMIT 50),
 ses AS (SELECT DISTINCT act.id AS task_id, ts.session_id FROM act JOIN tasks t ON t.id = act.id OR t.parent_task_id = act.id AND t.stage IS NOT NULL JOIN task_sessions ts ON ts.task_id = t.id)
SELECT to_jsonb(v) || jsonb_build_object(
 'branch', (SELECT x.branch FROM ses JOIN sessions x ON x.id = ses.session_id WHERE ses.task_id = v.id ORDER BY x.last_activity_at DESC LIMIT 1),
 'agents_active', (SELECT count(*) FROM ses JOIN agents a ON a.session_id = ses.session_id WHERE ses.task_id = v.id AND a.status = 'RUNNING'),
 'approvals_pending', (SELECT count(*) FROM ses JOIN approvals a ON a.session_id = ses.session_id WHERE ses.task_id = v.id AND a.status = 'PENDING'),
 'current_stage', (SELECT c.stage ->> 'name' FROM tasks c WHERE c.parent_task_id = v.id AND c.stage IS NOT NULL AND c.status NOT IN ('COMPLETED', 'QUEUED', 'READY', 'BLOCKED', 'DRAFT') ORDER BY (c.stage ->> 'index')::int LIMIT 1),
 'activity', (SELECT jsonb_build_object('name', c.name, 'summary', left(c.input_summary, 300), 'status', c.status, 'agent_name', CASE WHEN NOT a.is_main THEN coalesce(a.name, a.agent_type) END, 'at', c.at)
   FROM ses CROSS JOIN LATERAL (SELECT * FROM tool_calls c WHERE c.session_id = ses.session_id ORDER BY at DESC, id DESC LIMIT 1) c JOIN agents a ON a.id = c.agent_id WHERE ses.task_id = v.id ORDER BY c.at DESC LIMIT 1))
FROM v_tasks v JOIN act ON act.id = v.id ORDER BY (v.`+at+`) DESC, v.last_activity_at DESC`)
	if err != nil {
		return err
	}
	agents, err := s.scoped(ctx, sc, `SELECT to_jsonb(v) FROM v_agents v WHERE v.id IN (SELECT a.id FROM agents a JOIN s ON s.id = a.session_id WHERE a.status = 'RUNNING' ORDER BY a.last_activity_at DESC LIMIT 50) ORDER BY v.last_activity_at DESC`)
	if err != nil {
		return err
	}
	recent, err := s.scoped(ctx, sc, `SELECT to_jsonb(v) FROM v_tasks v WHERE v.id IN (SELECT id FROM k WHERE archived_at IS NULL AND (origin NOT IN ('inferred', 'discovered') OR confirmed_at IS NOT NULL)
 AND status IN ('COMPLETED', 'FAILED', 'INTERRUPTED', 'CANCELLED') AND status_at BETWEEN $1 AND $2 ORDER BY status_at DESC LIMIT 20) ORDER BY v.last_activity_at DESC`)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"counts": counts, "trend": trend, "trend_bucket": bucket, "workspaces": workspaces, "providers": providers, "attention": attention,
		"active_tasks": active, "active_agents": agents, "recent_tasks": recent})
	return nil
}

func (s *Server) analytics(w http.ResponseWriter, r *http.Request) error {
	sc, err := readScope(r.URL.Query(), 7*24*time.Hour)
	if err != nil {
		return err
	}
	ctx := r.Context()
	// A metric without data has no value: 0 would be a claim.
	summary, err := s.one(ctx, sc.cte+`, done AS (SELECT status, count(*) AS n FROM k WHERE coalesce(completed_at, status_at) BETWEEN $1 AND $2 AND status IN ('COMPLETED', 'FAILED', 'INTERRUPTED', 'CANCELLED') GROUP BY 1),
 open AS (SELECT count(*) AS n FROM k WHERE status = 'UNKNOWN' AND last_activity_at BETWEEN $1 AND $2),
 x AS (SELECT e.* FROM executions e JOIN k ON k.id = e.task_id WHERE e.requested_at BETWEEN $1 AND $2),
 c AS (SELECT c.* FROM tool_calls c JOIN s ON s.id = c.session_id WHERE c.at BETWEEN $1 AND $2 AND c.status IN ('COMPLETED', 'FAILED')),
 a AS (SELECT a.id, a.is_main, greatest(a.started_at, $1) AS f, least(coalesce(a.ended_at, CASE WHEN a.status = 'RUNNING' THEN now() ELSE a.last_activity_at END), $2) AS t
   FROM agents a JOIN s ON s.id = a.session_id WHERE a.started_at <= $2 AND coalesce(a.ended_at, a.last_activity_at) >= $1),
 peak AS (SELECT max(n) AS n FROM (SELECT sum(d) OVER (ORDER BY at, d) AS n FROM (SELECT f AS at, 1 AS d FROM a WHERE t > f UNION ALL SELECT t, -1 FROM a WHERE t > f) z) z),
 util AS (SELECT sum(extract(epoch FROM a.t - a.f)) AS total, sum((SELECT sum(c.duration_ms) FROM c WHERE c.agent_id = a.id)) / 1000.0 AS busy FROM a WHERE NOT is_main AND t > f)
SELECT jsonb_object_agg(name, jsonb_strip_nulls(jsonb_build_object('note', note)) || jsonb_build_object('value', round(value::numeric, 6), 'basis', CASE WHEN value IS NULL THEN 'unavailable' ELSE basis END)) FROM (
 SELECT 'task_completion_rate' AS name, (SELECT sum(n) FILTER (WHERE status = 'COMPLETED') * 1.0 / nullif(sum(n), 0) FROM done)::float8 AS value, 'measured' AS basis, format('%s of %s tasks that ended. %s with an unclear state are not counted', (SELECT coalesce(sum(n) FILTER (WHERE status = 'COMPLETED'), 0) FROM done), (SELECT coalesce(sum(n), 0) FROM done), (SELECT n FROM open)) AS note
 UNION ALL SELECT 'task_failure_rate', (SELECT coalesce(sum(n) FILTER (WHERE status IN ('FAILED', 'INTERRUPTED')), 0) * 1.0 / nullif(sum(n), 0) FROM done)::float8, 'measured', format('%s of %s tasks that ended. Interrupted ones count as errors', (SELECT coalesce(sum(n) FILTER (WHERE status IN ('FAILED', 'INTERRUPTED')), 0) FROM done), (SELECT coalesce(sum(n), 0) FROM done))
 UNION ALL SELECT 'avg_execution_ms', (SELECT avg(extract(epoch FROM ended_at - started_at)) * 1000 FROM x WHERE started_at IS NOT NULL AND ended_at IS NOT NULL)::float8, 'measured', 'Runs started from Mission Control'
 UNION ALL SELECT 'avg_session_ms', (SELECT avg(extract(epoch FROM ended_at - started_at)) * 1000 FROM s WHERE ended_at > started_at AND started_at BETWEEN $1 AND $2)::float8, 'measured', 'Sessions with a known start and end, including the time they waited for a person'
 UNION ALL SELECT 'avg_task_wait_ms', (SELECT avg(extract(epoch FROM started_at - requested_at)) * 1000 FROM x WHERE started_at IS NOT NULL)::float8, 'measured', 'From the request to the start of the run'
 UNION ALL SELECT 'avg_approval_wait_ms', (SELECT avg(extract(epoch FROM p.resolved_at - p.requested_at)) * 1000 FROM approvals p JOIN s ON s.id = p.session_id
   WHERE p.status IN ('APPROVED', 'REJECTED') AND p.requested_at BETWEEN $1 AND $2)::float8, 'measured', 'Requests answered in Mission Control'
 UNION ALL SELECT 'retry_rate', (SELECT count(*) FILTER (WHERE m > 1) * 1.0 / nullif(count(*), 0) FROM (SELECT max(attempt) AS m FROM x WHERE NOT resume GROUP BY task_id) z)::float8, 'measured', 'Tasks with more than one attempt'
 UNION ALL SELECT 'tool_error_rate', (SELECT count(*) FILTER (WHERE status = 'FAILED') * 1.0 / nullif(count(*), 0) FROM c)::float8, 'measured', 'Failed among finished tool calls'
 UNION ALL SELECT 'max_concurrent_agents', (SELECT n FROM peak)::float8, 'inferred', 'From the known start and last activity of agents'
 UNION ALL SELECT 'agent_utilization', (SELECT least(busy / nullif(total, 0), 1) FROM util)::float8, 'estimated', 'Share of sub-agent time spent in tool calls. Model time is not visible.'
 UNION ALL SELECT 'estimated_cost_usd', (SELECT sum(u.estimated_cost_usd) FROM usage_records u JOIN s ON s.id = u.session_id WHERE u.at BETWEEN $1 AND $2)::float8, 'estimated', 'Calculated by the provider client for runs that report it. Not a bill.'
) m`, sc.args...)
	if err != nil {
		return err
	}
	out := map[string]any{"summary": summary}
	for name, sql := range map[string]string{
		"tasks_by_status": `SELECT jsonb_build_object('status', status, 'count', count(*)) FROM k WHERE last_activity_at >= $1 AND created_at <= $2 GROUP BY status ORDER BY count(*) DESC`,
		"tools": `SELECT jsonb_build_object('name', c.name, 'calls', count(*), 'errors', count(*) FILTER (WHERE c.status = 'FAILED'), 'avg_ms', round(avg(c.duration_ms), 1),
 'p95_ms', percentile_cont(0.95) WITHIN GROUP (ORDER BY c.duration_ms)) FROM tool_calls c JOIN s ON s.id = c.session_id WHERE c.at BETWEEN $1 AND $2 GROUP BY c.name ORDER BY count(*) DESC LIMIT 50`,
		"errors": `SELECT jsonb_build_object('message', message, 'tool', name, 'count', count(*)) FROM (SELECT left(split_part(coalesce(c.error, 'No message'), E'\n', 1), 200) AS message, c.name
 FROM tool_calls c JOIN s ON s.id = c.session_id WHERE c.status = 'FAILED' AND c.at BETWEEN $1 AND $2) z GROUP BY message, name ORDER BY count(*) DESC, message LIMIT 20`,
		"daily": `, b AS (SELECT generate_series(date_trunc('day', $1::timestamptz), $2::timestamptz, interval '1 day') AS at),
 t AS (SELECT date_trunc('day', c.at) AS at, count(*) AS n, count(*) FILTER (WHERE c.status = 'FAILED') AS e FROM tool_calls c JOIN s ON s.id = c.session_id WHERE c.at BETWEEN $1 AND $2 GROUP BY 1),
 n AS (SELECT date_trunc('day', started_at) AS at, count(*) AS n FROM s WHERE started_at BETWEEN $1 AND $2 GROUP BY 1),
 g AS (SELECT date_trunc('day', a.started_at) AS at, count(*) AS n FROM agents a JOIN s ON s.id = a.session_id WHERE a.started_at BETWEEN $1 AND $2 GROUP BY 1),
 u AS (SELECT date_trunc('day', x.at) AS at, sum(x.input_tokens) AS i, sum(x.output_tokens) AS o FROM usage_records x JOIN s ON s.id = x.session_id WHERE x.at BETWEEN $1 AND $2 GROUP BY 1)
SELECT jsonb_build_object('at', b.at, 'sessions', coalesce(n.n, 0), 'agents', coalesce(g.n, 0), 'tool_calls', coalesce(t.n, 0), 'tool_errors', coalesce(t.e, 0),
 'input_tokens', coalesce(u.i, 0), 'output_tokens', coalesce(u.o, 0)) FROM b LEFT JOIN t USING (at) LEFT JOIN n USING (at) LEFT JOIN g USING (at) LEFT JOIN u USING (at) ORDER BY at`,
		"providers": `, r AS (SELECT * FROM s WHERE last_activity_at >= $1 AND coalesce(started_at, last_activity_at) <= $2)
SELECT jsonb_build_object('provider', r.provider, 'sessions', count(*),
 'agents', (SELECT count(*) FROM agents a JOIN r x ON x.id = a.session_id WHERE x.provider = r.provider),
 'tool_calls', (SELECT count(*) FROM tool_calls c JOIN r x ON x.id = c.session_id WHERE x.provider = r.provider AND c.at BETWEEN $1 AND $2),
 'tool_errors', (SELECT count(*) FROM tool_calls c JOIN r x ON x.id = c.session_id WHERE x.provider = r.provider AND c.status = 'FAILED' AND c.at BETWEEN $1 AND $2),
 'avg_session_ms', round((avg(extract(epoch FROM r.ended_at - r.started_at)) FILTER (WHERE r.ended_at > r.started_at) * 1000)::numeric)) FROM r GROUP BY r.provider ORDER BY count(*) DESC`,
		"tokens": `SELECT x FROM (SELECT jsonb_build_object('model', coalesce(u.model, 'unknown'), 'input_tokens', sum(u.input_tokens), 'output_tokens', sum(u.output_tokens),
 'cache_read_tokens', sum(u.cache_read_tokens), 'cache_creation_tokens', sum(u.cache_creation_tokens)) AS x, sum(u.output_tokens) AS o, sum(u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_creation_tokens) AS n
FROM usage_records u JOIN s ON s.id = u.session_id WHERE u.at BETWEEN $1 AND $2 GROUP BY u.model) z WHERE n > 0 ORDER BY o DESC`,
	} {
		if out[name], err = s.scoped(ctx, sc, sql); err != nil {
			return err
		}
	}
	writeJSON(w, 200, out)
	return nil
}
