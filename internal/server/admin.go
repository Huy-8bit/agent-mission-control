package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/ingest"
	"missioncontrol/internal/store"
	"missioncontrol/internal/version"
)

func itoa(n int) string { return strconv.Itoa(n) }

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (s *Server) submit(ctx context.Context, machine uuid.UUID, events []json.RawMessage) (ingest.Result, error) {
	res, err := s.in.Submit(ctx, ingest.Origin{Machine: machine}, events)
	if res.Rejected == nil {
		res.Rejected = []ingest.Rejection{}
	}
	return res, err
}

// --- workspaces ---

const workspaceDoc = `SELECT jsonb_build_object('id', w.id, 'name', w.name, 'description', w.description, 'knowledge', w.knowledge, 'rules', w.rules, 'is_inbox', w.is_inbox, 'settings', w.settings, 'created_at', w.created_at,
 'stats', jsonb_build_object(
  'projects', (SELECT count(*) FROM projects p WHERE p.workspace_id = w.id),
  'repositories', (SELECT count(*) FROM repositories p WHERE p.workspace_id = w.id),
  'machines', (SELECT count(DISTINCT s.machine_id) FROM sessions s WHERE s.workspace_id = w.id),
  'sessions_active', (SELECT count(*) FROM sessions s WHERE s.workspace_id = w.id AND s.status IN ('ACTIVE', 'WAITING_FOR_APPROVAL') AND s.` + notAssistantSession + `),
  'sessions_total', (SELECT count(*) FROM sessions s WHERE s.workspace_id = w.id),
  'tasks_active', (SELECT count(*) FROM tasks t WHERE t.workspace_id = w.id AND t.merged_into IS NULL AND t.stage IS NULL AND NOT t.assistant AND t.status IN ('PLANNING', 'RUNNING', 'WAITING_FOR_AGENT', 'WAITING_FOR_USER', 'WAITING_FOR_APPROVAL', 'RETRYING')),
  'agents_active', (SELECT count(*) FROM agents a JOIN sessions s ON s.id = a.session_id WHERE s.workspace_id = w.id AND a.status = 'RUNNING'),
  'tool_errors_24h', (SELECT count(*) FROM tool_calls c JOIN sessions s ON s.id = c.session_id WHERE s.workspace_id = w.id AND c.status = 'FAILED' AND c.at > now() - interval '24 hours'),
  'last_activity_at', (SELECT max(s.last_activity_at) FROM sessions s WHERE s.workspace_id = w.id)))
FROM workspaces w WHERE w.archived_at IS NULL`

func (s *Server) listWorkspaces(w http.ResponseWriter, r *http.Request) error {
	return s.sendList(w, r, workspaceDoc+` ORDER BY w.is_inbox, lower(w.name)`)
}

func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendOne(w, r, workspaceDoc+` AND w.id = $1`, id)
}

type workspaceInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	// What every project of the workspace has in common.
	Knowledge *[]knowledge       `json:"knowledge,omitempty"`
	Rules     *string            `json:"rules,omitempty"`
	Settings  *workspaceSettings `json:"settings"`
}

type workspaceSettings struct {
	MaxConcurrentExecutions *int    `json:"max_concurrent_executions,omitempty"`
	DefaultPermissionMode   *string `json:"default_permission_mode,omitempty"`
	ExecutionEnabled        *bool   `json:"execution_enabled,omitempty"`
}

func (in *workspaceInput) check() error {
	if in.Name != nil {
		*in.Name = strings.TrimSpace(*in.Name)
		if *in.Name == "" || len(*in.Name) > 100 {
			return invalidField("name", "The name must have 1 to 100 characters")
		}
	}
	if in.Description != nil && len(*in.Description) > 5000 {
		return invalidField("description", "The description is too long")
	}
	if in.Rules != nil {
		if err := short("rules", *in.Rules, 50_000, false); err != nil {
			return err
		}
	}
	if in.Knowledge != nil {
		l, err := checkSources(*in.Knowledge, false)
		if err != nil {
			return err
		}
		in.Knowledge = &l
	}
	if in.Settings != nil && in.Settings.MaxConcurrentExecutions != nil && (*in.Settings.MaxConcurrentExecutions < 1 || *in.Settings.MaxConcurrentExecutions > 32) {
		return invalidField("settings.max_concurrent_executions", "The limit must be 1 to 32")
	}
	return nil
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request) error {
	var in workspaceInput
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.Name == nil {
		return invalidField("name", "The name is required")
	}
	if err := in.check(); err != nil {
		return err
	}
	id := uuid.New()
	if err := s.write(r.Context(), func(tx pgx.Tx) error { return insertWorkspace(r.Context(), tx, id, &in) }); err != nil {
		if isUnique(err) {
			return &apiError{Status: 409, Code: "conflict", Message: "A workspace with this name exists.", Fields: map[string]string{"name": "This name is taken"}}
		}
		return err
	}
	s.auditRequest(r, "workspace.create", "workspace", id, map[string]any{"name": *in.Name})
	s.changed("workspaces")
	doc, err := s.one(r.Context(), workspaceDoc+` AND w.id = $1`, id)
	if err != nil {
		return err
	}
	writeJSON(w, 201, doc)
	return nil
}

func insertWorkspace(ctx context.Context, q execer, id uuid.UUID, in *workspaceInput) error {
	var settings any = json.RawMessage("{}")
	if in.Settings != nil {
		settings = in.Settings
	}
	_, err := q.Exec(ctx, `INSERT INTO workspaces (id, org_id, name, description, settings, knowledge, rules) VALUES ($1, $2, $3, coalesce($4, ''), $5, coalesce($6::jsonb, '[]'), coalesce($7, ''))`,
		id, store.DefaultOrg, in.Name, in.Description, settings, in.Knowledge, in.Rules)
	return err
}

// updateWorkspace changes what is set in the input.
func updateWorkspace(ctx context.Context, q execer, id uuid.UUID, in *workspaceInput) error {
	var settings any
	if in.Settings != nil {
		settings = in.Settings
	}
	tag, err := q.Exec(ctx, `UPDATE workspaces SET name = coalesce($2, name), description = coalesce($3, description), settings = coalesce($4, settings), knowledge = coalesce($5::jsonb, knowledge), rules = coalesce($6, rules)
WHERE id = $1 AND archived_at IS NULL`, id, in.Name, in.Description, settings, in.Knowledge, in.Rules)
	if err == nil && tag.RowsAffected() == 0 {
		return notFound("workspace")
	}
	return err
}

func (s *Server) patchWorkspace(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := readJSON(r, smallBody, &raw); err != nil {
		return err
	}
	var in workspaceInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return badRequest("The body is not valid JSON for this request: %s", err)
	}
	if err := in.check(); err != nil {
		return err
	}
	if in.Knowledge != nil {
		var sent struct {
			Knowledge sentSources `json:"knowledge"`
		}
		var old []knowledge
		if err := json.Unmarshal(raw, &sent); err != nil {
			return badRequest("The body is not valid JSON for this request: %s", err)
		}
		if err := s.pool.QueryRow(r.Context(), `SELECT knowledge FROM workspaces WHERE id = $1`, id).Scan(&old); err != nil {
			return err
		}
		sent.Knowledge.keep(*in.Knowledge, old)
	}
	if in.Settings != nil {
		var mode string
		if err := s.pool.QueryRow(r.Context(), `SELECT coalesce(settings ->> 'default_permission_mode', '') FROM workspaces WHERE id = $1`, id).Scan(&mode); err != nil {
			return err
		}
		if mode != deref(in.Settings.DefaultPermissionMode) {
			if err := personGuard(r, "Only a person changes the default permission mode. Use the app or an admin token."); err != nil {
				return err
			}
		}
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error { return updateWorkspace(r.Context(), tx, id, &in) }); err != nil {
		return err
	}
	s.auditRequest(r, "workspace.update", "workspace", id, nil)
	s.changed("workspaces")
	return s.sendOne(w, r, workspaceDoc+` AND w.id = $1`, id)
}

func (s *Server) archiveWorkspace(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if id == store.Inbox {
		return conflict("Inbox cannot be archived.")
	}
	err = s.write(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		tag, err := tx.Exec(ctx, `UPDATE workspaces SET archived_at = now() WHERE id = $1 AND archived_at IS NULL`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return notFound("workspace")
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM executions e JOIN tasks t ON t.id = e.task_id WHERE t.workspace_id = $1 AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))`, id).Scan(&active); err != nil {
			return err
		}
		if active {
			return conflict("This workspace has queued or running executions.")
		}
		rows, err := tx.Query(ctx, `SELECT id FROM repositories WHERE workspace_id = $1`, id)
		if err != nil {
			return err
		}
		repos, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, repo := range repos {
			if err := moveRepository(ctx, tx, repo, store.Inbox); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE workspace_id = $1 AND revoked_at IS NULL`, id)
		return err
	})
	if err != nil {
		return err
	}
	s.auditRequest(r, "workspace.archive", "workspace", id, nil)
	s.changed("workspaces", "repositories", "sessions", "tasks")
	w.WriteHeader(204)
	return nil
}

// moveRepository moves a repository with its sessions, their events and the tasks
// that came from them.
func moveRepository(ctx context.Context, tx pgx.Tx, repo, ws uuid.UUID) error {
	for _, q := range []string{
		`UPDATE repositories SET workspace_id = $2, project_id = NULL WHERE id = $1`,
		`UPDATE sessions SET workspace_id = $2 WHERE repository_id = $1`,
		`UPDATE tasks SET workspace_id = $2, project_id = NULL WHERE repository_id = $1`,
		`UPDATE artifacts SET workspace_id = $2 WHERE session_id IN (SELECT id FROM sessions WHERE repository_id = $1)`,
		`UPDATE events SET workspace_id = $2 WHERE session_id IN (SELECT id FROM sessions WHERE repository_id = $1)`,
	} {
		if _, err := tx.Exec(ctx, q, repo, ws); err != nil {
			return err
		}
	}
	return nil
}

const repositoryDoc = `SELECT jsonb_build_object('id', r.id, 'workspace_id', r.workspace_id, 'project_id', r.project_id, 'name', r.name, 'kind', r.kind, 'remote', r.remote,
 'sessions_active', (SELECT count(*) FROM sessions s WHERE s.repository_id = r.id AND s.status IN ('ACTIVE', 'WAITING_FOR_APPROVAL')),
 'sessions_total', (SELECT count(*) FROM sessions s WHERE s.repository_id = r.id),
 'last_activity_at', (SELECT max(s.last_activity_at) FROM sessions s WHERE s.repository_id = r.id),
 'locations', coalesce((SELECT jsonb_agg(jsonb_build_object('machine_id', l.machine_id, 'machine_name', m.display_name, 'root', l.root, 'branch', l.branch, 'commit', l.commit,
   'is_worktree', l.is_worktree, 'last_seen_at', l.last_seen_at) ORDER BY l.last_seen_at DESC) FROM repository_locations l JOIN machines m ON m.id = l.machine_id WHERE l.repository_id = r.id), '[]'))
FROM repositories r`

func (s *Server) listRepositories(w http.ResponseWriter, r *http.Request) error {
	wh := &where{}
	wh.uuid(r.URL.Query(), "workspace_id", "r.workspace_id = ?")
	wh.uuid(r.URL.Query(), "project_id", "r.project_id = ?")
	if wh.err != nil {
		return wh.err
	}
	return s.sendList(w, r, repositoryDoc+wh.sql()+` ORDER BY lower(r.name), r.id`, wh.args...)
}

func (s *Server) patchRepository(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := readJSON(r, smallBody, &raw); err != nil {
		return err
	}
	var in struct {
		WorkspaceID *uuid.UUID `json:"workspace_id"`
		ProjectID   *uuid.UUID `json:"project_id"`
		Name        *string    `json:"name"`
	}
	b, _ := json.Marshal(raw)
	if err := json.Unmarshal(b, &in); err != nil {
		return badRequest("The body is not valid: %s", err)
	}
	err = s.write(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		var ws uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT workspace_id FROM repositories WHERE id = $1 FOR UPDATE`, id).Scan(&ws); err != nil {
			return err
		}
		if in.WorkspaceID != nil && *in.WorkspaceID != ws {
			ws = *in.WorkspaceID
			if err := checkRefs(ctx, tx, ws, nil, nil, nil); err != nil {
				return err
			}
			if err := moveRepository(ctx, tx, id, ws); err != nil {
				return err
			}
		}
		if _, ok := raw["project_id"]; ok {
			if err := checkRefs(ctx, tx, ws, in.ProjectID, nil, nil); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE repositories SET project_id = $2 WHERE id = $1`, id, in.ProjectID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE tasks SET project_id = $2 WHERE repository_id = $1 AND origin = 'inferred'`, id, in.ProjectID); err != nil {
				return err
			}
		}
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" || len(n) > 200 {
				return invalidField("name", "The name must have 1 to 200 characters")
			}
			if _, err := tx.Exec(ctx, `UPDATE repositories SET name = $2, name_by_user = true WHERE id = $1`, id, n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.auditRequest(r, "repository.update", "repository", id, map[string]any{"workspace_id": in.WorkspaceID, "project_id": in.ProjectID, "name": in.Name})
	s.changed("repositories", "workspaces", "sessions", "tasks")
	return s.sendOne(w, r, repositoryDoc+` WHERE r.id = $1`, id)
}

// --- machines and providers ---

const machineDoc = `SELECT jsonb_build_object('id', m.id, 'hostname', m.hostname, 'display_name', m.display_name, 'os', m.os, 'arch', m.arch, 'collector_version', m.collector_version,
 'connected', amc_machine_connected(m.last_seen_at), 'last_seen_at', m.last_seen_at, 'created_at', m.created_at, 'health', m.health,
 'power', (SELECT ` + powerDoc + ` FROM power_requests r WHERE r.machine_id = m.id AND ` + powerOpen + `)) FROM machines m WHERE NOT m.virtual`

func (s *Server) listMachines(w http.ResponseWriter, r *http.Request) error {
	return s.sendList(w, r, machineDoc+` ORDER BY lower(m.display_name)`)
}

func (s *Server) patchMachine(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		DisplayName string `json:"display_name"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if in.DisplayName == "" || len(in.DisplayName) > 100 {
		return invalidField("display_name", "The name must have 1 to 100 characters")
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE machines SET display_name = $2 WHERE id = $1 AND NOT virtual`, id, in.DisplayName)
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, "machine.rename", "machine", id, map[string]any{"display_name": in.DisplayName})
	s.changed("machines")
	return s.sendOne(w, r, machineDoc+` AND m.id = $1`, id)
}

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request) error {
	return s.sendList(w, r, `SELECT to_jsonb(v) FROM v_provider_status v ORDER BY machine_name, descriptor ->> 'id'`)
}

// --- notifications, settings, tokens, audit, system ---

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := pageLimit(q, 50)
	if err != nil {
		return err
	}
	cond := ""
	if q.Get("unread") == "true" {
		cond = " WHERE read_at IS NULL"
	}
	items, err := s.list(r.Context(), `SELECT to_jsonb(v) FROM notifications v`+cond+` ORDER BY created_at DESC, id LIMIT $1`, limit)
	if err != nil {
		return err
	}
	var unread int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM notifications WHERE read_at IS NULL`).Scan(&unread); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"items": items, "unread": unread})
	return nil
}

func (s *Server) readNotifications(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []uuid.UUID `json:"ids"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE notifications SET read_at = now() WHERE read_at IS NULL AND (cardinality($1::uuid[]) = 0 OR id = ANY($1))`, append([]uuid.UUID{}, in.IDs...))
		return err
	}); err != nil {
		return err
	}
	s.changed("notifications")
	w.WriteHeader(204)
	return nil
}

type Settings struct {
	RetentionDays           int `json:"retention_days"`
	RawRetentionDays        int `json:"raw_retention_days"`
	MaxConcurrentExecutions int `json:"max_concurrent_executions"`
	ApprovalTimeoutSec      int `json:"approval_timeout_sec"`
	StaleAfterMin           int `json:"stale_after_min"`
	AttachmentDays          int `json:"attachment_days"`
	// DataThroughPlugins: agents reach databases, brokers and the like only through plugins.
	DataThroughPlugins bool            `json:"data_through_plugins"`
	Notify             map[string]bool `json:"notify"`
}

func defaultSettings() Settings {
	return Settings{RetentionDays: 0, RawRetentionDays: 7, MaxConcurrentExecutions: 3, ApprovalTimeoutSec: 600, StaleAfterMin: 30, AttachmentDays: 30, DataThroughPlugins: true,
		Notify: map[string]bool{"approval": true, "task_failed": true, "task_waiting": true, "machine_offline": true}}
}

type settingsCache struct {
	mu sync.Mutex
	v  *Settings
}

func (s *Server) loadSettings(ctx context.Context) (Settings, error) {
	s.settings.mu.Lock()
	defer s.settings.mu.Unlock()
	if s.settings.v != nil {
		return *s.settings.v, nil
	}
	v, err := readSettings(ctx, s.pool)
	if err != nil {
		return v, err
	}
	s.settings.v = &v
	return v, nil
}

func readSettings(ctx context.Context, q querier) (Settings, error) {
	v := defaultSettings()
	var raw json.RawMessage
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key = 'settings'`).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	if raw != nil {
		if err := json.Unmarshal(raw, &v); err != nil {
			return v, err
		}
	}
	return v, nil
}

func saveSettings(ctx context.Context, q execer, v *Settings) error {
	_, err := q.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('settings', $1) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, v)
	return err
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) error {
	v, err := s.loadSettings(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

func (in *Settings) check() error {
	v := defaultSettings()
	for k := range in.Notify {
		if _, ok := v.Notify[k]; !ok {
			return invalidField("notify", "Unknown notification: "+k)
		}
		v.Notify[k] = in.Notify[k]
	}
	in.Notify = v.Notify
	switch {
	case in.RetentionDays < 0 || in.RetentionDays > 3650:
		return invalidField("retention_days", "Must be 0 to 3650")
	case in.RawRetentionDays < 0 || in.RawRetentionDays > 3650:
		return invalidField("raw_retention_days", "Must be 0 to 3650")
	case in.MaxConcurrentExecutions < 1 || in.MaxConcurrentExecutions > 32:
		return invalidField("max_concurrent_executions", "Must be 1 to 32")
	case in.ApprovalTimeoutSec < 30 || in.ApprovalTimeoutSec > 3600:
		return invalidField("approval_timeout_sec", "Must be 30 to 3600")
	case in.AttachmentDays < 0 || in.AttachmentDays > 3650:
		return invalidField("attachment_days", "Must be 0 to 3650")
	case in.StaleAfterMin < 5 || in.StaleAfterMin > 10080:
		return invalidField("stale_after_min", "Must be 5 to 10080")
	}
	return nil
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) error {
	now, err := readSettings(r.Context(), s.pool)
	if err != nil {
		return err
	}
	in := Settings{DataThroughPlugins: now.DataThroughPlugins} // a caller that does not know it changes nothing
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.DataThroughPlugins != now.DataThroughPlugins {
		if err := personGuard(r, "Only a person changes how agents reach databases. Use the app or an admin token."); err != nil {
			return err
		}
	}
	if err := in.check(); err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error { return saveSettings(r.Context(), tx, &in) }); err != nil {
		return err
	}
	s.settings.mu.Lock()
	s.settings.v = nil // read again: of two writes at once the last one counts
	s.settings.mu.Unlock()
	p := who(r.Context())
	s.audit(r.Context(), p.Name+" ("+p.Role+")", "settings.update", "settings", "", map[string]any{"settings": in})
	s.changed("settings")
	s.hub.Wake("commands")
	writeJSON(w, 200, in)
	return nil
}

const tokenDoc = `to_jsonb(v) - 'hash'`

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) error {
	return s.sendList(w, r, `SELECT `+tokenDoc+` FROM api_tokens v ORDER BY revoked_at IS NOT NULL, created_at DESC`)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) error {
	if err := personGuard(r, "Only a person creates a token. Use the app, an admin token or amc-server token create."); err != nil {
		return err
	}
	var in struct {
		Name        string     `json:"name"`
		Role        string     `json:"role"`
		WorkspaceID *uuid.UUID `json:"workspace_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	id, secret, err := CreateToken(r.Context(), s.pool, in.Name, in.Role, in.WorkspaceID)
	if err != nil {
		return err
	}
	s.auditRequest(r, "token.create", "token", id, map[string]any{"name": in.Name, "role": in.Role})
	doc, err := s.one(r.Context(), `SELECT `+tokenDoc+` FROM api_tokens v WHERE id = $1`, id)
	if err != nil {
		return err
	}
	writeJSON(w, 201, map[string]any{"token": doc, "secret": secret})
	return nil
}

// CreateToken is also used by the server command "token create".
func CreateToken(ctx context.Context, pool *pgxpool.Pool, name, role string, ws *uuid.UUID) (uuid.UUID, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return uuid.Nil, "", invalidField("name", "The name must have 1 to 100 characters")
	}
	switch role {
	case "admin", "viewer", "collector":
		if ws != nil {
			return uuid.Nil, "", invalidField("workspace_id", "Only MCP tokens belong to a workspace")
		}
	case "mcp":
		if ws == nil {
			return uuid.Nil, "", invalidField("workspace_id", "An MCP token needs a workspace")
		}
	default:
		return uuid.Nil, "", invalidField("role", "This role does not exist")
	}
	secret, h := NewSecret("amc_" + role + "_")
	id := uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO api_tokens (id, name, hash, role, workspace_id) VALUES ($1, $2, $3, $4, $5)`, id, name, h, role, ws)
	return id, secret, err
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return notFound("token")
	}
	s.auditRequest(r, "token.revoke", "token", id, nil)
	w.WriteHeader(204)
	return nil
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) error {
	return s.sendPage(w, r, &where{}, "audit_log v", doc, "at", 100)
}

func (s *Server) listDeadLetters(w http.ResponseWriter, r *http.Request) error {
	return s.sendPage(w, r, &where{}, "dead_letters v", `jsonb_build_object('id', id, 'received_at', received_at, 'machine_id', machine_id, 'reason', reason,
 'body', coalesce(body, to_jsonb(body_text)), 'retried_at', retried_at)`, "received_at", 50)
}

func (s *Server) retryDeadLetter(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var machine *uuid.UUID
	var body json.RawMessage
	if err := s.pool.QueryRow(r.Context(), `SELECT machine_id, body FROM dead_letters WHERE id = $1`, id).Scan(&machine, &body); err != nil {
		return err
	}
	if machine == nil || body == nil {
		return conflict("This event is damaged and cannot be sent again.")
	}
	res, err := s.submit(r.Context(), *machine, []json.RawMessage{body})
	if err != nil {
		return err
	}
	out := map[string]any{"accepted": len(res.Rejected) == 0}
	if len(res.Rejected) > 0 {
		out["reason"] = res.Rejected[0].Reason
		// The repeat made a second dead letter with the same content.
		if _, err := s.pool.Exec(r.Context(), `DELETE FROM dead_letters WHERE id IN (SELECT id FROM dead_letters WHERE body = $1 AND id <> $2 ORDER BY received_at DESC LIMIT 1)`, body, id); err != nil {
			return err
		}
		_, err = s.pool.Exec(r.Context(), `UPDATE dead_letters SET retried_at = now(), reason = $2 WHERE id = $1`, id, res.Rejected[0].Reason)
	} else {
		_, err = s.pool.Exec(r.Context(), `DELETE FROM dead_letters WHERE id = $1`, id)
	}
	if err != nil {
		return err
	}
	s.auditRequest(r, "dead_letter.retry", "dead_letter", id, out)
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) error {
	var size, events int64
	var oldest *time.Time
	if err := s.pool.QueryRow(r.Context(), `SELECT pg_database_size(current_database()), greatest((SELECT reltuples FROM pg_class WHERE oid = 'events'::regclass), 0)::bigint, (SELECT min(occurred_at) FROM events)`).
		Scan(&size, &events, &oldest); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"version": version.Version, "started_at": s.started,
		"database": map[string]any{"ok": true, "size_bytes": size, "events": events, "oldest_event_at": oldest, "schema_version": s.schema},
		"ingest":   s.in.Stats(), "stream_clients": s.hub.Len(), "workers": s.workers.list()})
	return nil
}
