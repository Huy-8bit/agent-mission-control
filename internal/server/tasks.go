package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
	"missioncontrol/internal/live"
	"missioncontrol/internal/store"
	"missioncontrol/internal/task"
)

func (s *Server) taskFilter(r *http.Request) *where {
	q, wh := r.URL.Query(), &where{}
	wh.uuid(q, "workspace_id", "workspace_id = ?")
	wh.uuid(q, "project_id", "project_id = ?")
	wh.uuid(q, "repository_id", "repository_id = ?")
	wh.text(q, "provider", "provider = ?")
	wh.list(q, "status", "status = ANY(?)")
	wh.list(q, "origin", "origin = ANY(?)")
	wh.uuid(q, "parent_id", "parent_task_id = ?")
	wh.uuid(q, "session_id", "id IN (SELECT ts.task_id FROM task_sessions ts WHERE ts.session_id = ?)")
	wh.text(q, "tag", "? = ANY(tags)")
	wh.time(q, "from", "last_activity_at >= ?")
	wh.time(q, "to", "created_at <= ?")
	wh.search(q, "title ILIKE ?")
	if v := q.Get("view"); v != "" {
		cond, ok := taskViews[v]
		if !ok {
			wh.err = invalidField("view", "This view does not exist")
		}
		wh.add(strings.ReplaceAll(cond, "needs_person", needsPerson))
	} else if q.Get("parent_id") == "" && q.Get("session_id") == "" {
		wh.add("NOT archived")
	}
	if q.Get("parent_id") == "" && q.Get("session_id") == "" {
		wh.add("stage IS NULL") // stages show inside their task
		wh.add(notAssistant)
	}
	return wh
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) error {
	return s.sendPage(w, r, s.taskFilter(r), "v_tasks v", doc, "last_activity_at", 100)
}

const taskDetailDoc = `SELECT to_jsonb(v) || jsonb_build_object('description', t.description, 'plan', t.plan, 'acceptance_criteria', t.acceptance_criteria,
 'exec_config', t.exec_config, 'result', t.result, 'error', t.error,
 'depends_on', coalesce((SELECT jsonb_agg(to_jsonb(o) ORDER BY d.created_at) FROM task_dependencies d JOIN v_tasks o ON o.id = d.depends_on_id WHERE d.task_id = t.id), '[]'),
 'dependents', coalesce((SELECT jsonb_agg(to_jsonb(o) ORDER BY d.created_at) FROM task_dependencies d JOIN v_tasks o ON o.id = d.task_id WHERE d.depends_on_id = t.id), '[]'),
 'children', coalesce((SELECT jsonb_agg(to_jsonb(c) ORDER BY c.created_at) FROM (SELECT * FROM v_tasks c WHERE c.parent_task_id = t.id AND c.stage IS NULL ORDER BY created_at LIMIT 200) c), '[]'),
 'sessions', coalesce((SELECT jsonb_agg(to_jsonb(x) - 'workspace_id' - 'repository_id' - 'machine_id' ORDER BY x.last_activity_at DESC)
    FROM task_sessions ts JOIN v_sessions x ON x.id = ts.session_id WHERE ts.task_id = t.id), '[]'),
 'executions', coalesce((SELECT jsonb_agg(to_jsonb(e) ORDER BY e.attempt DESC) FROM v_executions e WHERE e.task_id = t.id), '[]'),
 'messages', coalesce((SELECT jsonb_agg(` + messageDoc + ` ORDER BY m.created_at, m.id) FROM task_messages m WHERE m.task_id = t.id), '[]'),
 'attachments', coalesce((SELECT jsonb_agg(` + attachmentDoc + ` ORDER BY a.created_at, a.id) FROM attachments a JOIN attachment_links l ON l.attachment_id = a.id AND l.target = 'task' AND l.target_id = t.id), '[]'),
 'revision_count', (SELECT count(*) FROM task_revisions r WHERE r.task_id = t.id),
 'stages', coalesce((SELECT jsonb_agg(to_jsonb(c) || jsonb_build_object('result', x.result, 'error', x.error, 'instructions', x.stage ->> 'instructions') ORDER BY (x.stage ->> 'index')::int)
    FROM tasks x JOIN v_tasks c ON c.id = x.id WHERE x.parent_task_id = t.id AND x.stage IS NOT NULL), '[]'))
FROM v_tasks v JOIN tasks t ON t.id = v.id WHERE v.id = $1`

func (s *Server) sendTask(w http.ResponseWriter, r *http.Request, code int, id uuid.UUID) error {
	d, err := s.one(r.Context(), taskDetailDoc, id)
	if err != nil {
		return err
	}
	out, err := s.withPermission(r.Context(), id, d)
	if err != nil {
		return err
	}
	writeJSON(w, code, out)
	return nil
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var into *uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT merged_into FROM tasks WHERE id = $1`, id).Scan(&into); err != nil {
		return err
	}
	if into != nil {
		id = *into
	}
	return s.sendTask(w, r, 200, id)
}

type criterion struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
}

type execConfig struct {
	Provider             string     `json:"provider,omitempty"`
	MachineID            *uuid.UUID `json:"machine_id,omitempty"`
	Cwd                  string     `json:"cwd,omitempty"`
	UseWorktree          bool       `json:"use_worktree,omitempty"`
	PermissionMode       string     `json:"permission_mode,omitempty"`
	AllowedTools         []string   `json:"allowed_tools,omitempty"`
	Model                string     `json:"model,omitempty"`
	MaxDurationSec       int        `json:"max_duration_sec,omitempty"`
	MaxTurns             int        `json:"max_turns,omitempty"`
	AcceptProviderResult bool       `json:"accept_provider_result,omitempty"`
	Effort               string     `json:"effort,omitempty"`
	SubagentModel        string     `json:"subagent_model,omitempty"`
	// KnowledgeProjects limits the knowledge that the run is told about. nil: the default.
	KnowledgeProjects *[]uuid.UUID `json:"knowledge_projects,omitempty"`
	// Team is who does a task without a workflow: auto (or empty), lead or solo. TeamAuto
	// is only in the config of an execution: the server decided, not a person.
	Team     string `json:"team,omitempty"`
	TeamAuto bool   `json:"team_auto,omitempty"`
	// RoleModels replaces the model of single roles for this task, by role key. It goes before
	// the sub-agent model of the project, not before that of the task.
	RoleModels map[string]string `json:"role_models,omitempty"`
	// Workers is only in the config of an execution of a lead run: the planned crew.
	Workers []crewWorker `json:"workers,omitempty"`
}

// crewWorker is a worker that the main agent was told about. An empty model or effort is
// not fixed by Mission Control.
type crewWorker struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	ReadOnly bool   `json:"read_only"`
}

type taskInput struct {
	Title              string      `json:"title"`
	Description        string      `json:"description"`
	WorkspaceID        *uuid.UUID  `json:"workspace_id"`
	ProjectID          *uuid.UUID  `json:"project_id"`
	RepositoryID       *uuid.UUID  `json:"repository_id"`
	ParentTaskID       *uuid.UUID  `json:"parent_task_id"`
	Priority           *int        `json:"priority"`
	Tags               []string    `json:"tags"`
	AcceptanceCriteria []criterion `json:"acceptance_criteria"`
	DependsOn          []uuid.UUID `json:"depends_on"`
	ExecConfig         *execConfig `json:"exec_config"`
	Run                bool        `json:"run"`
	Draft              bool        `json:"draft"`
	WorkflowID         *uuid.UUID  `json:"workflow_id"`
	// StageModels replaces the model of single stages, by their key.
	StageModels    map[string]string `json:"stage_models"`
	AttachmentIDs  []uuid.UUID       `json:"attachment_ids"`
	ConversationID *uuid.UUID        `json:"conversation_id"`
	TellAgent      bool              `json:"tell_agent"` // of a change
	Plan           *string           `json:"-"`
	origin         string
	provider       string
	status         task.Status
	basis          event.Basis
	session        *uuid.UUID
	assistant      bool
	hidden         bool // of Mission Control itself; also set assistant
	scope          *view
}

func cleanTitle(t string) (string, error) {
	t = strings.Join(strings.Fields(t), " ")
	if t == "" || len(t) > 300 {
		return "", invalidField("title", "The title must have 1 to 300 characters")
	}
	return t, nil
}

func checkTaskFields(description string, priority *int, tags []string, criteria []criterion, cfg *execConfig) error {
	if len(description) > 100_000 {
		return invalidField("description", "The description is too long")
	}
	if priority != nil && (*priority < 0 || *priority > 3) {
		return invalidField("priority", "The priority must be 0 to 3")
	}
	if len(tags) > 20 {
		return invalidField("tags", "At most 20 tags")
	}
	for _, t := range tags {
		if strings.TrimSpace(t) == "" || len(t) > 50 {
			return invalidField("tags", "A tag must have 1 to 50 characters")
		}
	}
	if len(criteria) > 50 {
		return invalidField("acceptance_criteria", "At most 50 criteria")
	}
	for _, c := range criteria {
		if strings.TrimSpace(c.Text) == "" || len(c.Text) > 1000 {
			return invalidField("acceptance_criteria", "A criterion must have 1 to 1000 characters")
		}
	}
	if cfg != nil {
		cfg.TeamAuto, cfg.Workers = false, nil
		if !slices.Contains([]string{"", teamAuto, teamLead, teamSolo}, cfg.Team) {
			return invalidField("exec_config.team", "Who does the work is auto, lead or solo")
		}
		if cfg.Cwd != "" && (!isAbs(cfg.Cwd) || strings.ContainsRune(cfg.Cwd, 0)) {
			return invalidField("exec_config.cwd", "The directory must be an absolute path")
		}
		if cfg.MaxDurationSec < 0 || cfg.MaxDurationSec > 24*3600 || cfg.MaxTurns < 0 || cfg.MaxTurns > 1000 {
			return invalidField("exec_config", "The limits are out of range")
		}
		if err := errors.Join(checkModel("exec_config.model", cfg.Model, cfg.Effort), checkModel("exec_config.subagent_model", cfg.SubagentModel, "")); err != nil {
			return err
		}
		if len(cfg.RoleModels) > maxRoleModels {
			return invalidField("exec_config.role_models", "At most 50 role models")
		}
		for k, m := range cfg.RoleModels {
			if !roleKey.MatchString(k) {
				return invalidField("exec_config.role_models", "This role key is not valid")
			}
			if err := checkModel("exec_config.role_models", m, ""); err != nil {
				return err
			}
			if m == "" { // nothing chosen
				delete(cfg.RoleModels, k)
			}
		}
	}
	return nil
}

// isAbs accepts Unix and Windows paths, because the server may run on another system.
func isAbs(p string) bool {
	return filepath.IsAbs(p) || strings.HasPrefix(p, "/") || len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) error {
	var in taskInput
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	in.origin, in.status, in.basis = "created", task.Ready, event.User
	if in.Draft {
		in.status = task.Draft
	}
	id, err := s.newTask(r.Context(), in)
	if err != nil {
		return err
	}
	if in.WorkflowID != nil {
		err = s.addStages(r.Context(), id, in)
	}
	if in.Run || err != nil {
		if err == nil && in.WorkflowID != nil {
			_, err = s.runWorkflow(r.Context(), id)
		} else if err == nil {
			_, err = s.queueExecution(r.Context(), id, nil)
		}
		if err != nil {
			// The request failed as a whole, so a corrected form does not make a second task.
			if _, derr := s.pool.Exec(context.WithoutCancel(r.Context()), `DELETE FROM tasks WHERE parent_task_id = $1 AND stage IS NOT NULL`, id); derr != nil {
				return errors.Join(err, derr)
			}
			if _, derr := s.pool.Exec(context.WithoutCancel(r.Context()), `DELETE FROM tasks WHERE id = $1`, id); derr != nil {
				return errors.Join(err, derr)
			}
			s.changed("tasks")
			return err
		}
	}
	s.auditRequest(r, "task.create", "task", id, map[string]any{"title": in.Title, "run": in.Run})
	return s.sendTask(w, r, 201, id)
}

func (s *Server) newTask(ctx context.Context, in taskInput) (uuid.UUID, error) {
	var err error
	if in.Title, err = cleanTitle(in.Title); err != nil {
		return uuid.Nil, err
	}
	if err := checkTaskFields(in.Description, in.Priority, in.Tags, in.AcceptanceCriteria, in.ExecConfig); err != nil {
		return uuid.Nil, err
	}
	id, now := uuid.New(), time.Now().UTC()
	priority := 1
	if in.Priority != nil {
		priority = *in.Priority
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	if in.AcceptanceCriteria == nil {
		in.AcceptanceCriteria = []criterion{}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ws := store.Inbox
		if in.WorkspaceID != nil {
			ws = *in.WorkspaceID
		} else if in.RepositoryID != nil {
			if err := tx.QueryRow(ctx, `SELECT workspace_id FROM repositories WHERE id = $1`, in.RepositoryID).Scan(&ws); err != nil {
				return refError(err, "repository_id", "This repository does not exist")
			}
		} else if in.ProjectID != nil {
			if err := tx.QueryRow(ctx, `SELECT workspace_id FROM projects WHERE id = $1`, in.ProjectID).Scan(&ws); err != nil {
				return refError(err, "project_id", "This project does not exist")
			}
		}
		if in.ExecConfig != nil && in.ProjectID == nil {
			// The folder says where the work belongs, unless the person said it.
			home, p, err := place(ctx, tx, in.ExecConfig.MachineID, in.ExecConfig.Cwd)
			if err != nil {
				return err
			}
			if home != nil && in.WorkspaceID == nil && in.RepositoryID == nil {
				ws = *home
			}
			if home != nil && ws == *home {
				in.ProjectID = p
			}
		}
		if err := checkRefs(ctx, tx, ws, in.ProjectID, in.RepositoryID, in.ParentTaskID); err != nil {
			return err
		}
		var provider any
		if in.provider != "" {
			provider = in.provider
		} else if in.ExecConfig != nil && in.ExecConfig.Provider != "" {
			provider = in.ExecConfig.Provider
		}
		var started *time.Time
		if in.status == task.Running {
			started = &now
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tasks (id, workspace_id, project_id, repository_id, parent_task_id, title, title_by_user, description, status, status_basis,
 status_at, origin, provider, priority, tags, acceptance_criteria, exec_config, source_session_id, created_at, started_at, last_activity_at, assistant, scope, conversation_id, hidden)
VALUES ($1, $2, $3, $4, $5, $6, true, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $10, $18, $10, $19, $20, $21, $22)`,
			id, ws, in.ProjectID, in.RepositoryID, in.ParentTaskID, in.Title, in.Description, string(in.status), string(in.basis), now, in.origin,
			provider, priority, in.Tags, in.AcceptanceCriteria, in.ExecConfig, in.session, started, in.assistant, in.scope, in.ConversationID, in.hidden); err != nil {
			return err
		}
		if err := linkFiles(ctx, tx, in.AttachmentIDs, "task", id); err != nil {
			return err
		}
		for _, d := range in.DependsOn {
			if err := addDependency(ctx, tx, id, d); err != nil {
				return err
			}
		}
		if in.session != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO task_sessions (task_id, session_id, basis) VALUES ($1, $2, 'reported')`, id, in.session); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return id, err
	}
	s.taskEvent(ctx, event.TaskCreated, id, in.basis, event.Task{Title: in.Title, Status: string(in.status)}, "Task created: "+in.Title)
	return id, nil
}

func refError(err error, field, message string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return invalidField(field, message)
	}
	return err
}

func checkRefs(ctx context.Context, tx pgx.Tx, ws uuid.UUID, project, repository, parent *uuid.UUID) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT archived_at IS NULL FROM workspaces WHERE id = $1`, ws).Scan(&ok); err != nil || !ok {
		if err == nil || errors.Is(err, pgx.ErrNoRows) {
			return invalidField("workspace_id", "This workspace does not exist")
		}
		return err
	}
	for _, c := range []struct {
		id           *uuid.UUID
		field, table string
	}{{project, "project_id", "projects"}, {repository, "repository_id", "repositories"}, {parent, "parent_task_id", "tasks"}} {
		if c.id == nil {
			continue
		}
		var have uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT workspace_id FROM `+c.table+` WHERE id = $1`, c.id).Scan(&have); err != nil {
			return refError(err, c.field, "This item does not exist")
		}
		if have != ws {
			return invalidField(c.field, "This item belongs to another workspace")
		}
	}
	return nil
}

// taskEvent records what a person or an MCP client did, as history. The projector
// does not change the task again.
func (s *Server) taskEvent(ctx context.Context, t event.Type, id uuid.UUID, basis event.Basis, payload event.Task, summary string) {
	ev := s.ownEvent(t, basis)
	ev.TaskID = &id
	ev.Summary = summary
	ev.SetPayload(payload)
	if payload.Status == string(task.Failed) {
		ev.Severity = event.Error
	}
	if err := s.in.SubmitOwn(context.WithoutCancel(ctx), ev); err != nil {
		s.log.Error("cannot record a task event", "task", id, "error", err)
	}
}

// ServerMachine stands for this server in events that no collector sent.
var ServerMachine = uuid.MustParse("00000000-0000-4000-8000-000000000003")

func (s *Server) ownEvent(t event.Type, basis event.Basis) *event.Event {
	src := event.SourceAPI
	if basis == event.Reported {
		src = event.SourceMCP
	}
	return &event.Event{EventID: uuid.New(), SchemaVersion: event.SchemaVersion, Type: t, Timestamp: time.Now().UTC(), Provider: "mission-control",
		MachineID: ServerMachine, Source: src, Basis: basis, Severity: event.Info}
}

func (s *Server) patchTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := readJSON(r, smallBody, &raw); err != nil {
		return err
	}
	body, _ := json.Marshal(raw)
	var in taskInput
	if err := json.Unmarshal(body, &in); err != nil {
		return badRequest("The body is not valid: %s", err)
	}
	if v, ok := raw["plan"]; ok {
		if err := json.Unmarshal(v, &in.Plan); err != nil || in.Plan != nil && len(*in.Plan) > 100_000 {
			return invalidField("plan", "The plan is not valid")
		}
	}
	if err := checkTaskFields(in.Description, in.Priority, in.Tags, in.AcceptanceCriteria, in.ExecConfig); err != nil {
		return err
	}
	fields, revision := []string{}, 0
	var mode *permissionChange
	onlyMode := false // nothing else in the settings changed
	begin := func(f func(tx pgx.Tx) error) error { return s.write(r.Context(), f) }
	_, settings := raw["exec_config"]
	if settings { // they hold the permission mode, which has its own record
		begin = func(f func(tx pgx.Tx) error) error {
			return s.withModeLocks(r.Context(), id, func(tx pgx.Tx) error {
				if err := joinWrite(r.Context(), tx); err != nil {
					return err
				}
				return f(tx)
			})
		}
	}
	err = begin(func(tx pgx.Tx) (err error) {
		ctx := r.Context()
		fields = fields[:0]
		var ws uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT workspace_id FROM tasks WHERE id = $1 AND merged_into IS NULL FOR UPDATE`, id).Scan(&ws); err != nil {
			return err
		}
		if err := checkRefs(ctx, tx, ws, in.ProjectID, in.RepositoryID, in.ParentTaskID); err != nil {
			return err
		}
		set := func(name, sql string, v any) error {
			if _, ok := raw[name]; !ok {
				return nil
			}
			fields = append(fields, name)
			_, err := tx.Exec(ctx, `UPDATE tasks SET `+sql+` WHERE id = $1`, id, v)
			return err
		}
		if _, ok := raw["title"]; ok {
			if in.Title, err = cleanTitle(in.Title); err != nil {
				return err
			}
		}
		if _, ok := raw["priority"]; ok && in.Priority == nil {
			return invalidField("priority", "The priority must be 0 to 3")
		}
		if in.Tags == nil {
			in.Tags = []string{}
		}
		if in.AcceptanceCriteria == nil {
			in.AcceptanceCriteria = []criterion{}
		}
		if in.ParentTaskID != nil {
			if err := checkParent(ctx, tx, id, *in.ParentTaskID); err != nil {
				return err
			}
		}
		old, err := readRequest(ctx, tx, id)
		if err != nil {
			return err
		}
		const rest = `SELECT coalesce((exec_config - 'permission_mode')::text, '') FROM tasks WHERE id = $1`
		var was, before, after string
		if settings {
			if was, err = savedMode(ctx, tx, id); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, rest, id).Scan(&before); err != nil {
				return err
			}
		}
		if err := errors.Join(
			set("title", "title = $2, title_by_user = true", in.Title),
			set("description", "description = $2", in.Description),
			set("project_id", "project_id = $2", in.ProjectID),
			set("repository_id", "repository_id = $2", in.RepositoryID),
			set("parent_task_id", "parent_task_id = $2", in.ParentTaskID),
			set("priority", "priority = $2", in.Priority),
			set("tags", "tags = $2", in.Tags),
			set("plan", "plan = $2", in.Plan),
			set("acceptance_criteria", "acceptance_criteria = $2", in.AcceptanceCriteria),
			set("exec_config", "exec_config = $2", in.ExecConfig),
		); err != nil {
			return err
		}
		if settings {
			if mode, err = s.savePermission(r, tx, id, was); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, rest, id).Scan(&after); err != nil {
				return err
			}
			onlyMode = before == after
		}
		revision, err = revise(ctx, tx, id, old)
		return err
	})
	if err != nil {
		return err
	}
	if mode != nil {
		s.permissionChanged(r.Context(), mode, nil)
	}
	if len(fields) > 0 {
		s.auditRequest(r, "task.update", "task", id, map[string]any{"fields": fields})
	}
	if len(fields) > 0 && (mode == nil || !onlyMode || len(fields) > 1) { // the change of the mode is a line of its own
		s.taskEvent(r.Context(), event.TaskUpdated, id, event.User, event.Task{Title: in.Title}, "Task changed: "+strings.Join(fields, ", "))
	}
	if in.TellAgent && revision > 0 {
		if err := s.tellAgent(r.Context(), id, revision); err != nil {
			return err // the change itself is saved; the answer says why the agent does not know it
		}
	}
	return s.sendTask(w, r, 200, id)
}

// checkParent refuses a task above another one if it is below it already.
func checkParent(ctx context.Context, q querier, id, parent uuid.UUID) error {
	var cycle bool
	err := q.QueryRow(ctx, `WITH RECURSIVE up AS (SELECT id, parent_task_id FROM tasks WHERE id = $1
 UNION SELECT t.id, t.parent_task_id FROM tasks t JOIN up ON t.id = up.parent_task_id) SELECT EXISTS (SELECT 1 FROM up WHERE id = $2)`, parent, id).Scan(&cycle)
	if err == nil && cycle {
		err = conflict("A task cannot be below itself.")
	}
	return err
}

func (s *Server) setTaskStatus(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Status task.Status `json:"status"`
		Reason string      `json:"reason"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	from, err := s.changeStatus(r.Context(), id, in.Status, event.User, in.Reason, nil, nil)
	if err != nil {
		return err
	}
	s.auditRequest(r, "task.status", "task", id, map[string]any{"from": from, "to": in.Status, "reason": in.Reason})
	return s.sendTask(w, r, 200, id)
}

func (s *Server) changeStatus(ctx context.Context, id uuid.UUID, to task.Status, basis event.Basis, reason string, result, failure *string) (task.Status, error) {
	if !task.Valid(to) {
		return "", invalidField("status", "This status does not exist")
	}
	var from task.Status
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT status FROM tasks WHERE id = $1 AND merged_into IS NULL FOR UPDATE`, id).Scan(&from); err != nil {
			return err
		}
		if from != to && (basis == event.User && !task.UserCanSet(from, to) || !task.CanTransition(from, to)) {
			return conflict("A task cannot go from %s to %s.", from, to)
		}
		_, err := tx.Exec(ctx, `UPDATE tasks SET status = $2, status_basis = $3, status_reason = nullif($4, ''), status_at = now(), last_activity_at = now(),
 started_at = CASE WHEN $2 IN ('RUNNING', 'PLANNING') THEN coalesce(started_at, now()) ELSE started_at END,
 completed_at = CASE WHEN $2 IN ('COMPLETED', 'FAILED', 'CANCELLED') THEN now() END,
 result = coalesce($5, result), error = CASE WHEN $2 = 'FAILED' THEN coalesce($6, error) END WHERE id = $1`, id, string(to), string(basis), reason, result, failure)
		return err
	})
	if err != nil {
		return from, err
	}
	t := event.TaskUpdated
	switch to {
	case task.Completed:
		t = event.TaskCompleted
	case task.Failed:
		t = event.TaskFailed
	case task.Running:
		t = event.TaskStarted
	}
	s.taskEvent(ctx, t, id, basis, event.Task{Status: string(to), Reason: reason}, "Task status: "+string(from)+" to "+string(to))
	return from, errors.Join(s.in.SyncDependents(ctx, id), s.in.SyncWorkflow(ctx, id))
}

func addDependency(ctx context.Context, tx pgx.Tx, id, on uuid.UUID) error {
	if err := checkDependency(ctx, tx, id, on); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO task_dependencies (task_id, depends_on_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, on)
	return err
}

func checkDependency(ctx context.Context, q querier, id, on uuid.UUID) error {
	if id == on {
		return conflict("A task cannot depend on itself.")
	}
	var same, cycle bool
	err := q.QueryRow(ctx, `WITH RECURSIVE down AS (SELECT depends_on_id FROM task_dependencies WHERE task_id = $2
 UNION SELECT d.depends_on_id FROM task_dependencies d JOIN down ON d.task_id = down.depends_on_id)
SELECT (SELECT workspace_id FROM tasks WHERE id = $1) = o.workspace_id, EXISTS (SELECT 1 FROM down WHERE depends_on_id = $1)
FROM tasks o WHERE o.id = $2 AND o.merged_into IS NULL`, id, on).Scan(&same, &cycle)
	if err != nil {
		return refError(err, "depends_on_id", "This task does not exist")
	}
	if !same {
		return invalidField("depends_on_id", "This task belongs to another workspace")
	}
	if cycle {
		return conflict("This dependency would make a cycle.")
	}
	return nil
}

func (s *Server) addDependency(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		DependsOnID uuid.UUID `json:"depends_on_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(7410003)`); err != nil { // two adds could make a cycle together
			return err
		}
		return addDependency(r.Context(), tx, id, in.DependsOnID)
	}); err != nil {
		return err
	}
	return s.dependencyChanged(w, r, "task.dependency_add", id, in.DependsOnID)
}

func (s *Server) removeDependency(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	on, err := pathID(r, "dep_id")
	if err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM task_dependencies WHERE task_id = $1 AND depends_on_id = $2`, id, on)
		if err == nil && tag.RowsAffected() == 0 {
			err = notFound("dependency")
		}
		return err
	}); err != nil {
		return err
	}
	return s.dependencyChanged(w, r, "task.dependency_remove", id, on)
}

func (s *Server) dependencyChanged(w http.ResponseWriter, r *http.Request, action string, id, on uuid.UUID) error {
	s.auditRequest(r, action, "task", id, map[string]any{"depends_on_id": on})
	if err := s.in.SyncDependents(r.Context(), on); err != nil {
		return err
	}
	if err := s.in.SyncTask(r.Context(), id); err != nil {
		return err
	}
	s.changed("tasks")
	w.WriteHeader(204)
	return nil
}

func (s *Server) linkSession(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		SessionID uuid.UUID `json:"session_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `INSERT INTO task_sessions (task_id, session_id, basis) SELECT t.id, s.id, 'user' FROM tasks t, sessions s
WHERE t.id = $1 AND s.id = $2 AND t.merged_into IS NULL AND t.workspace_id = s.workspace_id AND s.id NOT IN (`+hiddenSessions+`) ON CONFLICT (task_id, session_id) DO UPDATE SET basis = 'user'`, id, in.SessionID)
		if err == nil && tag.RowsAffected() == 0 {
			err = badRequest(otherPlace)
		}
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, "task.link_session", "task", id, map[string]any{"session_id": in.SessionID})
	s.changed("tasks", "sessions")
	w.WriteHeader(204)
	return nil
}

const otherPlace = "The task and the session must exist in the same workspace."

func checkMerge(ctx context.Context, q querier, id, into uuid.UUID) error {
	if id == into {
		return conflict("A task cannot be merged into itself.")
	}
	var origin string
	var from, to uuid.UUID
	if err := q.QueryRow(ctx, `SELECT origin, workspace_id FROM tasks WHERE id = $1 AND merged_into IS NULL`, id).Scan(&origin, &from); err != nil {
		return err
	}
	if origin != "inferred" && origin != "discovered" {
		return conflict("Only discovered and inferred tasks can be merged.")
	}
	var below bool
	if err := q.QueryRow(ctx, `WITH RECURSIVE up AS (SELECT id, parent_task_id FROM tasks WHERE id = $1
 UNION SELECT t.id, t.parent_task_id FROM tasks t JOIN up ON t.id = up.parent_task_id)
SELECT (SELECT workspace_id FROM tasks WHERE id = $1 AND merged_into IS NULL), EXISTS (SELECT 1 FROM up WHERE id = $2)`, into, id).Scan(&to, &below); err != nil {
		return invalidField("into_task_id", "This task does not exist")
	}
	if from != to {
		return invalidField("into_task_id", "This task belongs to another workspace")
	}
	if below {
		return conflict("A task cannot be merged into a task below it.")
	}
	return nil
}

func (s *Server) mergeTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Into uuid.UUID `json:"into_task_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	err = s.write(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tasks WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		if err := checkMerge(ctx, tx, id, in.Into); err != nil {
			return err
		}
		for _, q := range []string{
			`INSERT INTO task_sessions (task_id, session_id, basis) SELECT $2, session_id, 'user' FROM task_sessions WHERE task_id = $1 ON CONFLICT DO NOTHING`,
			`UPDATE tasks SET parent_task_id = $2 WHERE parent_task_id = $1`,
			`INSERT INTO task_dependencies (task_id, depends_on_id) SELECT task_id, $2 FROM task_dependencies WHERE depends_on_id = $1 AND task_id <> $2 ON CONFLICT DO NOTHING`,
			`DELETE FROM task_dependencies WHERE $2::uuid IS NOT NULL AND (task_id = $1 OR depends_on_id = $1)`,
			`UPDATE artifacts SET task_id = $2 WHERE task_id = $1`,
			`UPDATE tasks SET merged_into = $2 WHERE id = $1 OR merged_into = $1`,
		} {
			if _, err := tx.Exec(ctx, q, id, in.Into); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.auditRequest(r, "task.merge", "task", id, map[string]any{"into": in.Into})
	s.changed("tasks", "sessions")
	return s.sendTask(w, r, 200, in.Into)
}

func (s *Server) taskGraph(w http.ResponseWriter, r *http.Request) error {
	wh := &where{}
	q := r.URL.Query()
	wh.uuid(q, "workspace_id", "workspace_id = ?")
	wh.uuid(q, "project_id", "project_id = ?")
	wh.uuid(q, "task_id", `id IN (WITH RECURSIVE c AS (SELECT ?::uuid AS id UNION
 SELECT x.id FROM c, LATERAL (SELECT depends_on_id AS id FROM task_dependencies WHERE task_id = c.id UNION ALL SELECT task_id FROM task_dependencies WHERE depends_on_id = c.id) x) SELECT id FROM c)`)
	if q.Get("task_id") == "" {
		wh.add(`id IN (SELECT task_id FROM task_dependencies UNION SELECT depends_on_id FROM task_dependencies)`)
	}
	if wh.err != nil {
		return wh.err
	}
	const limit = 300
	tasks, err := s.list(r.Context(), `SELECT to_jsonb(v) FROM v_tasks v`+wh.sql()+` ORDER BY last_activity_at DESC LIMIT 301`, wh.args...)
	if err != nil {
		return err
	}
	truncated := len(tasks) > limit
	if truncated {
		tasks = tasks[:limit]
	}
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		var x struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(t, &x); err != nil {
			return err
		}
		ids[i] = x.ID
	}
	deps, err := s.list(r.Context(), `SELECT jsonb_build_object('task_id', task_id, 'depends_on_id', depends_on_id) FROM task_dependencies
WHERE task_id = ANY($1::uuid[]) AND depends_on_id = ANY($1::uuid[])`, ids)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"tasks": tasks, "dependencies": deps, "truncated": truncated})
	return nil
}

// changed tells the web app that projections changed without an event.
func (s *Server) changed(kinds ...string) { s.hub.Publish(live.Message{Kinds: kinds}) }
