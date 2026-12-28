package server

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
	"missioncontrol/internal/ingest"
)

// The activity feed turns single calls into steps that a person can follow: calls of the
// same kind that one agent makes close together become one item. The rules are fixed. No
// model takes part, so an item never says more than its calls do.

const (
	activityGap  = 3 * time.Minute // a longer pause starts a new item
	activityRows = 3000            // read at once; the same number is in the query
)

type activityItem struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Status      string      `json:"status"`
	At          time.Time   `json:"at"`
	Until       *time.Time  `json:"until"`
	SessionID   *uuid.UUID  `json:"session_id"`
	AgentID     *uuid.UUID  `json:"agent_id"`
	AgentName   *string     `json:"agent_name"`
	AgentMain   bool        `json:"agent_is_main"`
	TaskID      *uuid.UUID  `json:"task_id"`
	TaskTitle   *string     `json:"task_title"`
	WorkspaceID *uuid.UUID  `json:"workspace_id"`
	Count       int         `json:"count"`
	Failed      int         `json:"failed"`
	Names       []string    `json:"names"`
	Text        *string     `json:"text"`
	Error       *string     `json:"error"`
	ToolCallIDs []uuid.UUID `json:"tool_call_ids"`
	first       time.Time
}

// testCommand finds the usual test runners at the start of a command or after a separator.
var testCommand = regexp.MustCompile(`(?:^|[;&|(]\s*|\s(?:run|exec|--)\s+)(?:\w+=\S+\s+)*(?:npx |pnpm |yarn |bunx |uv run |poetry run |python3? -m )?(?:go test|cargo test|make test|npm (?:run )?test|npm t\b|(?:pnpm|yarn|bun) (?:run )?test|vitest|jest|pytest|unittest|playwright test|mvn (?:\S+ )*test|gradle (?:\S+ )*test|\./gradlew (?:\S+ )*test|dotnet test|rspec|phpunit|ctest)\b`)

func activityKind(kind, name, command string) string {
	switch kind {
	case "file_read":
		return "read"
	case "file_write":
		return "edited"
	case "search", "web":
		return "searched"
	case "agent":
		return "delegated"
	case "command":
		if testCommand.MatchString(command) {
			return "tested"
		}
		return "ran"
	}
	return "tool"
}

// Four sources in one order. A change of the permission mode belongs to a task, also without
// a session, and is there once it is settled. $1 is the end of the range, exclusive.
const activitySQL = `WITH ses AS (SELECT s.id, s.workspace_id FROM sessions s WHERE %SESSIONS%),
x AS (
 (SELECT 'call' AS src, c.id::text AS id, c.kind, c.name, c.status, c.at, c.ended_at AS until, c.session_id, c.agent_id, left(coalesce(c.command, c.input_summary, ''), 400) AS label, left(c.error, 400) AS error, '' AS by, NULL::uuid AS task_id
  FROM tool_calls c WHERE c.at < $1 AND c.session_id IN (SELECT id FROM ses) AND %AGENT% ORDER BY c.at DESC LIMIT 3000)
 UNION ALL
 (SELECT 'event', e.event_id::text, e.event_type, '', '', e.occurred_at, NULL, e.session_id, e.agent_id, left(coalesce(e.payload ->> 'text', e.payload ->> 'title', e.payload ->> 'result', CASE WHEN e.event_type NOT LIKE 'agent.%' THEN e.summary END, ''), 1200), left(e.payload ->> 'error', 400), '', NULL
  FROM events e WHERE e.occurred_at < $1 AND e.session_id IN (SELECT id FROM ses) AND e.event_type IN ('message.user', 'message.assistant', 'agent.started', 'agent.completed', 'agent.failed', 'artifact.created') AND %EVENTAGENT%
   AND (e.payload ->> 'synthetic') IS DISTINCT FROM 'true'
  ORDER BY e.occurred_at DESC LIMIT 3000)
 UNION ALL
 (SELECT 'run', e.id::text || ':' || k.what, k.what, '', e.status, k.at, NULL, e.session_id, NULL, '', left(coalesce(e.error, e.status_reason), 400), '', NULL
  FROM executions e, LATERAL (VALUES ('run_started', e.started_at), ('run_ended', e.ended_at)) k (what, at) WHERE k.at < $1 AND e.session_id IN (SELECT id FROM ses) AND %RUNS% ORDER BY k.at DESC LIMIT 500)
 UNION ALL
 (SELECT 'mode', c.id::text, 'permission_changed', coalesce(amc_mode_name(p.machine, p.provider, c.from_mode), ''), CASE WHEN c.one_run THEN 'ONE_RUN' ELSE c.status END, c.resolved_at, NULL, e.session_id, NULL, amc_mode_name(p.machine, p.provider, c.to_mode), left(c.error, 400), c.requested_by, t.id
  FROM permission_changes c JOIN tasks t ON t.id = c.task_id LEFT JOIN executions e ON e.id = c.execution_id
  CROSS JOIN LATERAL (SELECT coalesce(e.machine_id, (nullif(t.exec_config ->> 'machine_id', ''))::uuid) AS machine, coalesce(e.provider, t.exec_config ->> 'provider') AS provider) p
  WHERE c.status <> 'PENDING' AND c.resolved_at < $1 AND %MODES% ORDER BY c.resolved_at DESC LIMIT 500))
SELECT x.src, x.id, x.kind, x.name, x.status, x.at, x.until, x.session_id, x.agent_id, x.label, x.error, coalesce(a.name, a.agent_type), coalesce(a.is_main, true), coalesce(m.id, k.id), coalesce(m.title, k.title), coalesce(m.workspace_id, ses.workspace_id), x.by
FROM (SELECT * FROM x ORDER BY at DESC LIMIT 3000) x LEFT JOIN ses ON ses.id = x.session_id LEFT JOIN tasks m ON m.id = x.task_id LEFT JOIN agents a ON a.id = x.agent_id
LEFT JOIN (SELECT DISTINCT ON (ts.session_id) ts.session_id, r.id, r.title FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id JOIN tasks r ON r.id = coalesce(t.merged_into, t.id) ORDER BY ts.session_id, (r.origin = 'inferred'), ts.created_at) k ON k.session_id = x.session_id
ORDER BY x.at DESC, x.id DESC`

func (s *Server) activity(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := pageLimit(q, 50)
	if err != nil {
		return err
	}
	before := time.Now().Add(time.Hour)
	if v := q.Get("before"); v != "" {
		if before, err = time.Parse(time.RFC3339Nano, v); err != nil {
			return invalidField("before", "before must be an RFC 3339 time")
		}
	}
	wh := &where{args: []any{before}}
	wh.uuid(q, "workspace_id", "s.workspace_id = ?")
	wh.uuid(q, "project_id", "s.id IN (SELECT amc_project_sessions(?))")
	wh.uuid(q, "session_id", "s.id = ?")
	wh.uuid(q, "task_id", "s.id IN (SELECT ts.session_id FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id, (SELECT ?::uuid AS id) want WHERE t.id = want.id OR t.merged_into = want.id OR t.parent_task_id = want.id AND t.stage IS NOT NULL)")
	wh.uuid(q, "agent_id", "s.id = (SELECT session_id FROM agents WHERE id = ?)")
	if wh.err != nil {
		return wh.err
	}
	if q.Get("task_id") == "" && q.Get("session_id") == "" && q.Get("agent_id") == "" {
		wh.add("s." + notAssistantSession)
	}
	mode := &where{args: wh.args}
	mode.uuid(q, "workspace_id", "t.workspace_id = ?")
	mode.uuid(q, "project_id", "t.project_id = ?")
	mode.uuid(q, "session_id", "e.session_id = ?")
	mode.uuid(q, "task_id", "EXISTS (SELECT 1 FROM (SELECT ?::uuid AS id) want WHERE t.id = want.id OR t.merged_into = want.id OR c.carried_by IS NULL AND (t.parent_task_id = want.id AND t.stage IS NOT NULL OR e.task_id = want.id))")
	mode.add("NOT t.assistant")
	if q.Get("task_id") == "" { // what a workflow brought to its stages is one change
		mode.add("c.carried_by IS NULL")
	}
	wh.args = mode.args
	modes := strings.TrimPrefix(mode.sql(), " WHERE ")
	call, ev, runs := "true", "true", "true"
	if v := q.Get("agent_id"); v != "" {
		wh.args = append(wh.args, uuid.MustParse(v)) // checked above
		n := "$" + itoa(len(wh.args))
		call, ev, runs = "c.agent_id = "+n, "e.agent_id = "+n, "false"
		modes = "false AND " + modes // it still names its parameters
	}
	sql := strings.NewReplacer("%SESSIONS%", strings.TrimPrefix(wh.sql(), " WHERE "), "%AGENT%", call, "%EVENTAGENT%", ev, "%RUNS%", runs, "%MODES%", modes).Replace(activitySQL)
	rows, err := s.pool.Query(r.Context(), sql, wh.args...)
	if err != nil {
		return err
	}
	type key struct {
		agent uuid.UUID
		kind  string
	}
	open := map[key]*activityItem{}
	items := []*activityItem{}
	var last time.Time
	full, count := false, 0
	var src, id, kind, name, status, label, by string
	var at time.Time
	var until *time.Time
	var session, task, ws *uuid.UUID
	var agent *uuid.UUID
	var failure, agentName, title *string
	var main bool
	_, err = pgx.ForEachRow(rows, []any{&src, &id, &kind, &name, &status, &at, &until, &session, &agent, &label, &failure, &agentName, &main, &task, &title, &ws, &by}, func() error {
		count++
		if full {
			return nil
		}
		what := kind
		switch src {
		case "call":
			what = activityKind(kind, name, label)
		case "event":
			what = map[string]string{"message.user": "asked", "message.assistant": "said", "agent.started": "agent_started", "agent.completed": "agent_completed", "agent.failed": "agent_failed", "artifact.created": "artifact"}[kind]
			if main && strings.HasPrefix(what, "agent_") && what != "agent_failed" {
				last = at
				return nil // the turns of the main agent are visible from its messages
			}
		}
		var g *activityItem
		k := key{kind: what}
		if src == "call" && agent != nil {
			k.agent = *agent
			if o := open[k]; o != nil && o.first.Sub(at) <= activityGap {
				g = o
			}
		}
		if g == nil {
			if len(items) >= limit && !at.Equal(last) {
				full = true
				return nil
			}
			g = &activityItem{ID: what + ":" + id, Kind: what, Status: "INFO", At: at, SessionID: session, AgentID: agent, AgentName: agentName, AgentMain: main, TaskID: task, TaskTitle: title, WorkspaceID: ws,
				Names: []string{}, ToolCallIDs: []uuid.UUID{}}
			items = append(items, g)
			if src == "call" {
				g.Status, open[k] = "COMPLETED", g
			}
		}
		last, g.first = at, at
		if src != "call" {
			g.Count = 1
			if label != "" {
				t := label
				g.Text = &t
			}
			g.Error = failure
			switch {
			case src == "mode":
				t := ingest.PermissionSummary(status, name, label, by, deref(failure))
				if g.Text = &t; name != "" {
					g.Names = append(g.Names, name)
				}
				if g.Names = append(g.Names, label); status == event.PermissionFailed {
					g.Status = "FAILED"
				}
			case what == "agent_failed" || what == "run_ended" && status == "FAILED":
				g.Status = "FAILED"
			case what == "run_ended":
				t := status
				g.Text = &t
			}
			return nil
		}
		// The rows come newest first. The item begins with its oldest call.
		g.Count++
		if g.At = at; until != nil && (g.Until == nil || until.After(*g.Until)) {
			g.Until = until
		}
		switch status {
		case "RUNNING":
			g.Status = "RUNNING"
		case "FAILED":
			if g.Failed++; g.Error == nil {
				g.Error = failure
			}
		}
		n := label
		if what == "tool" || n == "" {
			n = name
		}
		if n = strings.Join(strings.Fields(n), " "); len([]rune(n)) > 160 {
			n = string([]rune(n)[:159]) + "…"
		}
		if len(g.Names) < 5 && !slices.Contains(g.Names, n) {
			g.Names = append(g.Names, n)
		}
		if len(g.ToolCallIDs) < 200 {
			if u, err := uuid.Parse(id); err == nil {
				g.ToolCallIDs = append(g.ToolCallIDs, u)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, g := range items {
		if g.Failed == g.Count && g.Failed > 0 && g.Status != "RUNNING" {
			g.Status = "FAILED"
		}
	}
	slices.SortStableFunc(items, func(a, b *activityItem) int { return b.end().Compare(a.end()) })
	var next *time.Time
	if full || count >= activityRows {
		next = &last
	}
	writeJSON(w, 200, map[string]any{"items": items, "next_before": next})
	return nil
}

func (g *activityItem) end() time.Time {
	if g.Until != nil {
		return *g.Until
	}
	return g.At
}
