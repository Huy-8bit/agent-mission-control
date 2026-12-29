package server

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The inbox is derived: an item is there as long as its cause is. The key names one
// occurrence, so a task that fails again comes back after it was put aside.

// openWork selects the tasks that a person knows about. A session that only happened to
// become a task does not ask for anything, unless the person confirmed the task.
const openWork = `merged_into IS NULL AND archived_at IS NULL AND NOT assistant AND (origin <> 'inferred' OR confirmed_at IS NOT NULL)`

const inboxSQL = `WITH t AS (SELECT *, id::text || ':' || floor(extract(epoch FROM status_at))::bigint AS occ FROM tasks t WHERE ` + openWork + `
  -- A stage speaks for its workflow, so the same thing is not there twice.
  AND NOT (workflow IS NOT NULL AND EXISTS (SELECT 1 FROM tasks c WHERE c.parent_task_id = t.id AND c.stage IS NOT NULL AND c.status = t.status))),
i AS (
 SELECT 0 AS o, 'approval:' || v.id AS key, 'approval' AS kind, 'warn' AS severity, v.workspace_id, v.task_id, v.task_title, v.session_id, v.agent_id, v.agent_name, v.id AS approval_id,
   NULL::uuid AS message_id, NULL::uuid AS machine_id, v.tool_name AS title, v.action AS detail, CASE WHEN v.decidable THEN 'PENDING' ELSE 'OUTSIDE' END AS state, v.requested_at AS at, false AS can_dismiss
 FROM v_approvals v WHERE v.status = 'PENDING'
 UNION ALL SELECT 1, 'question:' || c.id, 'question', 'warn', s.workspace_id, k.id, k.title, s.id, c.agent_id, NULL, NULL, NULL, NULL, 'The agent asks something', c.input_summary, 'OUTSIDE', c.at, true
 FROM tool_calls c JOIN sessions s ON s.id = c.session_id LEFT JOIN LATERAL (SELECT x.id, x.title FROM task_sessions ts JOIN tasks x ON x.id = ts.task_id WHERE ts.session_id = s.id ORDER BY (x.origin = 'inferred') LIMIT 1) k ON true
 WHERE c.status = 'RUNNING' AND c.name = 'AskUserQuestion' AND s.status IN ('ACTIVE', 'WAITING_FOR_APPROVAL', 'IDLE')
 UNION ALL SELECT CASE WHEN asks THEN 1 ELSE 2 END, CASE WHEN asks THEN 'question:' ELSE 'review:' END || occ, CASE WHEN asks THEN 'question' ELSE 'review' END, 'warn', workspace_id, id, title, session_id, NULL, NULL, NULL, NULL, NULL,
   title, coalesce(left(result, 600), status_reason), status, status_at, true
 FROM (SELECT t.*, (SELECT ts.session_id FROM task_sessions ts WHERE ts.task_id = t.id ORDER BY ts.created_at DESC LIMIT 1) AS session_id,
   -- Only the form of the last line says so: it ends with a question mark.
   coalesce(rtrim(result, E' \n\r\t*_') LIKE '%?', false) AS asks FROM t WHERE status = 'WAITING_FOR_USER') t
 UNION ALL SELECT 3, 'failed:' || occ, CASE status WHEN 'FAILED' THEN 'failed' ELSE 'interrupted' END, CASE status WHEN 'FAILED' THEN 'error' ELSE 'warn' END, workspace_id, id, title, NULL, NULL, NULL, NULL, NULL, NULL,
   title, coalesce(status_reason, left(error, 600)), status, status_at, true
 FROM t WHERE status IN ('FAILED', 'INTERRUPTED') AND status_at > now() - interval '14 days'
 UNION ALL SELECT 4, 'blocked:' || occ, 'blocked', 'warn', workspace_id, id, title, NULL, NULL, NULL, NULL, NULL, NULL, title, status_reason, status, status_at, true
 FROM t WHERE status = 'BLOCKED' AND (NOT EXISTS (SELECT 1 FROM task_dependencies d JOIN tasks x ON x.id = d.depends_on_id WHERE d.task_id = t.id AND x.status <> 'COMPLETED')
   OR EXISTS (SELECT 1 FROM task_dependencies d JOIN tasks x ON x.id = d.depends_on_id WHERE d.task_id = t.id AND x.status IN ('FAILED', 'CANCELLED', 'INTERRUPTED') AND x.stage IS NULL))
 UNION ALL SELECT 3, 'message:' || m.id, 'message_failed', 'error', k.workspace_id, k.id, k.title, m.session_id, m.agent_id, (SELECT coalesce(g.name, g.agent_type) FROM agents g WHERE g.id = m.agent_id), NULL, m.id, NULL,
   left(m.text, 200), m.error, m.status, m.created_at, true
 FROM task_messages m JOIN tasks k ON k.id = m.task_id WHERE m.status = 'FAILED' AND m.created_at > now() - interval '14 days'
 UNION ALL SELECT 3, 'file:' || d.execution_id || ':' || d.attachment_id, 'file_failed', 'warn', k.workspace_id, k.id, k.title, e.session_id, NULL, NULL, NULL, NULL, NULL, a.name, d.error, d.status, d.updated_at, true
 FROM attachment_deliveries d JOIN executions e ON e.id = d.execution_id JOIN tasks k ON k.id = e.task_id JOIN attachments a ON a.id = d.attachment_id
 WHERE d.status IN ('FAILED', 'UNSUPPORTED') AND d.updated_at > now() - interval '14 days' AND e.attempt = (SELECT max(attempt) FROM executions x WHERE x.task_id = e.task_id)
 UNION ALL SELECT 5, 'machine:' || id || ':' || floor(extract(epoch FROM last_seen_at))::bigint, 'machine_offline', 'warn', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, id, display_name, 'The collector is not connected', 'OFFLINE', last_seen_at, true
 FROM machines WHERE NOT virtual AND NOT amc_machine_connected(last_seen_at) AND last_seen_at > now() - interval '7 days'
 UNION ALL SELECT 5, 'provider:' || p.machine_id || ':' || p.provider, 'provider_problem', 'warn', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, p.machine_id, coalesce(p.descriptor ->> 'name', p.provider), coalesce(p.detail, 'The provider is not signed in on this machine'), 'NOT_SIGNED_IN', p.updated_at, true
 FROM machine_providers p JOIN machines m ON m.id = p.machine_id WHERE p.installed AND p.logged_in = false AND NOT m.virtual
 UNION ALL SELECT 6, 'result:' || occ, 'result', 'info', workspace_id, id, title, NULL, NULL, NULL, NULL, NULL, NULL, title, left(result, 600), status, status_at, true
 FROM t WHERE status = 'COMPLETED' AND status_basis <> 'user' AND stage IS NULL AND status_at > now() - interval '3 days')
`

// workOf is the task that a person knows: a stage speaks for its workflow.
const workOf = `CASE WHEN x.stage IS NULL THEN x.id ELSE coalesce(x.parent_task_id, x.id) END`

// needsPerson selects the tasks with an open item in the inbox. A stage speaks for its workflow. The inbox
// and the list of tasks both use it, so that they name the same number. The views call it needs_person.
const needsPerson = `id IN (` + inboxSQL + ` SELECT ` + workOf + ` FROM i JOIN tasks x ON x.id = i.task_id
 WHERE i.kind <> 'result' AND NOT EXISTS (SELECT 1 FROM inbox_dismissed d WHERE d.key = i.key))`

func (s *Server) inbox(w http.ResponseWriter, r *http.Request) error {
	q, wh := r.URL.Query(), &where{}
	wh.uuid(q, "workspace_id", "(workspace_id = ? OR workspace_id IS NULL)")
	wh.uuid(q, "project_id", "(workspace_id IS NULL OR task_id IN (SELECT id FROM tasks WHERE project_id = ?) OR session_id IN (SELECT amc_project_sessions(?)))")
	aside := "NOT EXISTS"
	if q.Get("dismissed") == "true" {
		aside = "EXISTS"
	}
	wh.add(aside + " (SELECT 1 FROM inbox_dismissed d WHERE d.key = i.key)")
	if wh.err != nil {
		return wh.err
	}
	return s.sendList(w, r, inboxSQL+`SELECT to_jsonb(i) - 'o' || jsonb_build_object('work_id', (SELECT `+workOf+` FROM tasks x WHERE x.id = i.task_id)) FROM i`+wh.sql()+` ORDER BY o, at DESC, key LIMIT 200`, wh.args...)
}

func (s *Server) dismissInbox(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Keys    []string `json:"keys"`
		Restore bool     `json:"restore"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if len(in.Keys) == 0 || len(in.Keys) > 200 {
		return invalidField("keys", "Give 1 to 200 keys")
	}
	for _, k := range in.Keys {
		if len(k) > 300 {
			return invalidField("keys", "This key is not valid")
		}
		if strings.HasPrefix(k, "approval:") {
			return conflict("A request for permission needs an answer. It cannot be put aside.")
		}
	}
	q := `INSERT INTO inbox_dismissed (key, by) SELECT DISTINCT unnest($1::text[]), $2 ON CONFLICT DO NOTHING`
	if in.Restore {
		q = `DELETE FROM inbox_dismissed WHERE key = ANY($1) AND $2::text IS NOT NULL`
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), q, in.Keys, who(r.Context()).Name)
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, "inbox.dismiss", "inbox", uuid.Nil, map[string]any{"keys": in.Keys, "restore": in.Restore})
	s.changed("inbox")
	w.WriteHeader(204)
	return nil
}

// --- views of the task list ---

const (
	statusActive = `status IN ('QUEUED', 'PLANNING', 'RUNNING', 'WAITING_FOR_AGENT', 'RETRYING')`
	known        = `(origin NOT IN ('inferred', 'discovered') OR confirmed)`
	// A task is in one of these three at most.
	viewWaiting = `NOT archived AND needs_person`
	viewRunning = `NOT archived AND ` + statusActive + ` AND NOT needs_person`
	viewRecent  = `NOT archived AND ` + known + ` AND status IN ('COMPLETED', 'FAILED', 'INTERRUPTED', 'CANCELLED') AND last_activity_at > now() - interval '7 days' AND NOT needs_person`
)

// taskViews keeps apart what people work on and what was only observed.
var taskViews = map[string]string{
	"running":    viewRunning,
	"attention":  viewWaiting,
	"recent":     viewRecent,
	"focus":      `((` + viewRunning + `) OR (` + viewWaiting + `) OR (` + viewRecent + `) OR NOT archived AND ` + known + ` AND status IN ('DRAFT', 'READY'))`,
	"tracked":    `NOT archived AND (` + known + ` OR ` + statusActive + ` OR needs_person)`,
	"discovered": `NOT archived AND NOT confirmed AND origin = 'discovered'`,
	"inferred":   `NOT archived AND NOT confirmed AND origin = 'inferred'`,
	"history":    `NOT archived AND ` + known + ` AND status IN ('COMPLETED', 'FAILED', 'CANCELLED', 'INTERRUPTED')`,
	"unknown":    `NOT archived AND status = 'UNKNOWN'`,
	"archived":   `archived`,
}

func (s *Server) countViews(w http.ResponseWriter, r *http.Request) error {
	wh := &where{}
	wh.uuid(r.URL.Query(), "workspace_id", "workspace_id = ?")
	wh.uuid(r.URL.Query(), "project_id", "project_id = ?")
	if wh.err != nil {
		return wh.err
	}
	var b strings.Builder
	for name, cond := range taskViews {
		b.WriteString(", '" + name + "', count(*) FILTER (WHERE " + cond + ")")
	}
	wh.add("merged_into IS NULL AND stage IS NULL AND NOT assistant")
	return s.sendOne(w, r, `SELECT jsonb_build_object(`+b.String()[2:]+`) FROM (SELECT status, origin, `+needsPerson+` AS needs_person, last_activity_at, archived_at IS NOT NULL AS archived, confirmed_at IS NOT NULL AS confirmed FROM tasks`+wh.sql()+`) x`, wh.args...)
}

func (s *Server) bulkTasks(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs       []string   `json:"ids"`
		Action    string     `json:"action"`
		ProjectID *uuid.UUID `json:"project_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if len(in.IDs) == 0 || len(in.IDs) > 500 {
		return invalidField("ids", "Give 1 to 500 tasks")
	}
	set := map[string]string{
		// Work in progress stays visible.
		"archive":   `archived_at = now() WHERE archived_at IS NULL AND NOT EXISTS (SELECT 1 FROM executions e JOIN tasks c ON c.id = e.task_id WHERE (c.id = t.id OR c.parent_task_id = t.id) AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))`,
		"unarchive": `archived_at = NULL WHERE archived_at IS NOT NULL`,
		"confirm":   `confirmed_at = now(), archived_at = NULL WHERE confirmed_at IS NULL AND origin IN ('inferred', 'discovered')`,
		// Only inside the workspace: moving to another one takes the sessions along.
		"project": `project_id = $2 WHERE project_id IS DISTINCT FROM $2 AND ($2::uuid IS NULL OR workspace_id = (SELECT workspace_id FROM projects WHERE id = $2))`,
	}[in.Action]
	if set == "" {
		return invalidField("action", "This action does not exist")
	}
	var n int64
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		args := []any{in.IDs}
		if in.Action == "project" {
			args = append(args, in.ProjectID)
		}
		tag, err := tx.Exec(r.Context(), `UPDATE tasks t SET `+set+` AND id::text = ANY($1) AND merged_into IS NULL AND stage IS NULL AND NOT assistant`, args...)
		n = tag.RowsAffected()
		if err != nil || in.Action != "project" {
			return err
		}
		_, err = tx.Exec(r.Context(), `UPDATE tasks c SET project_id = p.project_id FROM tasks p WHERE c.parent_task_id = p.id AND c.stage IS NOT NULL AND p.id::text = ANY($1)`, in.IDs)
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, "task."+in.Action, "task", uuid.Nil, map[string]any{"ids": in.IDs, "changed": n})
	s.changed("tasks", "projects", "sessions")
	writeJSON(w, 200, map[string]any{"changed": n})
	return nil
}
