package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/task"
)

// MCPMachine is the virtual machine of sessions that MCP clients report.
var MCPMachine = uuid.MustParse("00000000-0000-4000-8000-000000000004")

const mcpProvider = "mcp"

type mcpArgs struct {
	SessionID          *uuid.UUID `json:"session_id"`
	TaskID             uuid.UUID  `json:"task_id"`
	ParentTaskID       *uuid.UUID `json:"parent_task_id"`
	AgentID            *uuid.UUID `json:"agent_id"`
	ParentAgentID      *uuid.UUID `json:"parent_agent_id"`
	Client             string     `json:"client"`
	Title              *string    `json:"title"`
	Description        *string    `json:"description"`
	Plan               *string    `json:"plan"`
	AcceptanceCriteria []string   `json:"acceptance_criteria"`
	Tags               []string   `json:"tags"`
	Status             string     `json:"status"`
	Reason             string     `json:"reason"`
	NeedsUser          bool       `json:"needs_user"`
	Progress           *float64   `json:"progress"`
	Note               string     `json:"note"`
	Name               string     `json:"name"`
	Role               string     `json:"role"`
	Activity           string     `json:"activity"`
	Kind               string     `json:"kind"`
	Mime               string     `json:"mime"`
	Content            string     `json:"content"`
	URI                string     `json:"uri"`
	Result             string     `json:"result"`
	Error              string     `json:"error"`
	Limit              int        `json:"limit"`
}

// mcpCall runs one MCP tool. All access is limited to the workspace of the token. No tool
// can start a run, answer an approval or read another workspace.
func (s *Server) mcpCall(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	var a mcpArgs
	if len(in.Arguments) > 0 {
		if err := json.Unmarshal(in.Arguments, &a); err != nil {
			return badRequest("The arguments are not valid: %s", err)
		}
	}
	for name, v := range map[string]string{"reason": a.Reason, "note": a.Note, "name": a.Name, "role": a.Role, "activity": a.Activity, "client": a.Client, "kind": a.Kind, "mime": a.Mime, "uri": a.URI} {
		if len(v) > 2000 {
			return invalidField(name, name+" must have at most 2000 characters")
		}
	}
	if len(a.Result) > 20_000 || len(a.Error) > 20_000 {
		return badRequest("result and error must have at most 20000 characters. Attach a longer text as an artifact.")
	}
	p := who(r.Context())
	if p.Workspace == nil {
		return &apiError{Status: 403, Code: "forbidden", Message: "This token has no workspace."}
	}
	m := &mcp{s: s, ctx: r.Context(), ws: *p.Workspace, a: a}
	f := map[string]func() (any, error){
		"register_session": m.registerSession, "register_agent": m.registerAgent, "create_task": m.createTask, "create_subtask": m.createSubtask,
		"update_task": m.updateTask, "report_progress": m.progress, "report_activity": m.activity, "report_blocker": m.blocker,
		"attach_artifact": m.artifact, "complete_task": m.complete, "fail_task": m.fail, "get_task": m.getTask, "list_tasks": m.listTasks,
		"get_workspace_context": m.context,
	}[in.Tool]
	if f == nil {
		return badRequest("Unknown tool %q.", in.Tool)
	}
	var archived bool
	if err := s.pool.QueryRow(r.Context(), `SELECT archived_at IS NOT NULL FROM workspaces WHERE id = $1`, m.ws).Scan(&archived); err != nil {
		return err
	}
	if archived {
		return conflict("The workspace of this token is archived.")
	}
	out, err := f()
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"result": out})
	return nil
}

type mcp struct {
	s   *Server
	ctx context.Context
	ws  uuid.UUID
	a   mcpArgs
}

// session finds a session registered through this tool set in this workspace.
func (m *mcp) session() (ext string, err error) {
	if m.a.SessionID == nil {
		return "", invalidField("session_id", "session_id is required. Call register_session first.")
	}
	err = m.s.pool.QueryRow(m.ctx, `SELECT external_id FROM sessions WHERE id = $1 AND workspace_id = $2 AND provider = $3 AND machine_id = $4`, m.a.SessionID, m.ws, mcpProvider, MCPMachine).Scan(&ext)
	return ext, refError(err, "session_id", "This session does not exist in this workspace")
}

func (m *mcp) sessionEvent(t event.Type, ext, agent string) *event.Event {
	ev := m.s.ownEvent(t, event.Reported)
	ev.Provider, ev.MachineID = mcpProvider, MCPMachine
	ev.External = event.External{Session: ext, Agent: agent}
	ev.SessionID = event.Ptr(event.SessionID(mcpProvider, MCPMachine, ext))
	return ev
}

func (m *mcp) checkTask(id uuid.UUID) (status, basis string, err error) {
	err = m.s.pool.QueryRow(m.ctx, `SELECT status, status_basis FROM tasks WHERE id = $1 AND workspace_id = $2 AND merged_into IS NULL`, id, m.ws).Scan(&status, &basis)
	return status, basis, refError(err, "task_id", "This task does not exist in this workspace")
}

func (m *mcp) registerSession() (any, error) {
	ext := uuid.NewString()
	id := event.SessionID(mcpProvider, MCPMachine, ext)
	// The row exists first, so that the event finds the right workspace.
	if _, err := m.s.pool.Exec(m.ctx, `INSERT INTO sessions (id, external_id, provider, machine_id, workspace_id, last_activity_at) VALUES ($1, $2, $3, $4, $5, now())`,
		id, ext, mcpProvider, MCPMachine, m.ws); err != nil {
		return nil, err
	}
	title := ""
	if m.a.Title != nil {
		title = clean(*m.a.Title, 200)
	}
	ev := m.sessionEvent(event.SessionStarted, ext, "")
	ev.SetPayload(event.Session{Title: title, Entrypoint: m.a.Client, Status: event.SessionActive})
	ev.Summary = "Session registered: " + title
	main := m.sessionEvent(event.AgentStarted, ext, "")
	main.AgentID = event.Ptr(event.AgentID(id, ""))
	main.SetPayload(event.Agent{Name: m.a.Client, Status: event.StatusRunning})
	return map[string]any{"session_id": id}, m.s.in.SubmitOwn(m.ctx, ev, main)
}

func clean(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return s
}

func (m *mcp) registerAgent() (any, error) {
	ext, err := m.session()
	if err != nil {
		return nil, err
	}
	if m.a.Name == "" {
		return nil, invalidField("name", "name is required")
	}
	key := uuid.NewString()
	ev := m.sessionEvent(event.AgentStarted, ext, key)
	id := event.AgentID(*ev.SessionID, key)
	ev.AgentID = &id
	parent := event.AgentID(*ev.SessionID, "")
	if m.a.ParentAgentID != nil {
		if err := m.checkAgent(*m.a.ParentAgentID); err != nil {
			return nil, err
		}
		parent = *m.a.ParentAgentID
	}
	ev.ParentAgentID = &parent
	ev.SetPayload(event.Agent{Name: m.a.Name, Role: m.a.Role, Status: event.StatusRunning})
	ev.Summary = "Agent registered: " + m.a.Name
	if m.a.TaskID != uuid.Nil {
		if _, _, err := m.checkTask(m.a.TaskID); err != nil {
			return nil, err
		}
	}
	if err := m.s.in.SubmitOwn(m.ctx, ev); err != nil {
		return nil, err
	}
	if m.a.TaskID != uuid.Nil {
		if _, err := m.s.pool.Exec(m.ctx, `UPDATE agents SET task_id = $2 WHERE id = $1`, id, m.a.TaskID); err != nil {
			return nil, err
		}
	}
	return map[string]any{"agent_id": id}, nil
}

func (m *mcp) checkAgent(id uuid.UUID) error {
	var ok bool
	if err := m.s.pool.QueryRow(m.ctx, `SELECT EXISTS (SELECT 1 FROM agents WHERE id = $1 AND session_id = $2)`, id, m.a.SessionID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return invalidField("agent_id", "This agent does not belong to the session")
	}
	return nil
}

func (m *mcp) createTask() (any, error) {
	if m.a.Title == nil {
		return nil, invalidField("title", "title is required")
	}
	in := taskInput{Title: *m.a.Title, WorkspaceID: &m.ws, ParentTaskID: m.a.ParentTaskID, Tags: m.a.Tags, origin: "mcp", provider: mcpProvider, status: task.Ready, basis: event.Reported}
	if m.a.Description != nil {
		in.Description = *m.a.Description
	}
	for _, c := range m.a.AcceptanceCriteria {
		in.AcceptanceCriteria = append(in.AcceptanceCriteria, criterion{Text: c})
	}
	switch task.Status(m.a.Status) {
	case "", task.Ready:
	case task.Planning, task.Running:
		in.status = task.Status(m.a.Status)
	default:
		return nil, invalidField("status", "A new task can be READY, PLANNING or RUNNING")
	}
	if m.a.SessionID != nil {
		if _, err := m.session(); err != nil {
			return nil, err
		}
		in.session = m.a.SessionID
	}
	id, err := m.s.newTask(m.ctx, in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"task_id": id, "status": in.status}, nil
}

func (m *mcp) createSubtask() (any, error) {
	if m.a.ParentTaskID == nil {
		return nil, invalidField("parent_task_id", "parent_task_id is required")
	}
	return m.createTask()
}

func (m *mcp) updateTask() (any, error) {
	if _, _, err := m.checkTask(m.a.TaskID); err != nil {
		return nil, err
	}
	fields := []string{}
	var title *string
	if m.a.Title != nil {
		t, err := cleanTitle(*m.a.Title)
		if err != nil {
			return nil, err
		}
		title = &t
		fields = append(fields, "title")
	}
	if m.a.Description != nil {
		if len(*m.a.Description) > 100_000 {
			return nil, invalidField("description", "The description is too long")
		}
		fields = append(fields, "description")
	}
	if m.a.Plan != nil {
		if len(*m.a.Plan) > 100_000 {
			return nil, invalidField("plan", "The plan is too long")
		}
		fields = append(fields, "plan")
	}
	if len(fields) > 0 {
		// A title or a description that a person wrote is not replaced.
		if _, err := m.s.pool.Exec(m.ctx, `UPDATE tasks SET title = CASE WHEN origin = 'created' THEN title ELSE coalesce($2, title) END,
 description = CASE WHEN origin = 'created' THEN description ELSE coalesce($3, description) END, plan = coalesce($4, plan), last_activity_at = now() WHERE id = $1`,
			m.a.TaskID, title, m.a.Description, m.a.Plan); err != nil {
			return nil, err
		}
		m.s.taskEvent(m.ctx, event.TaskUpdated, m.a.TaskID, event.Reported, event.Task{}, "Task changed: "+strings.Join(fields, ", "))
	}
	if m.a.Status != "" {
		switch st := task.Status(m.a.Status); st {
		case task.Planning, task.Running, task.Ready, task.Blocked, task.WaitingForUser, task.WaitingForAgent:
			return m.status(st, m.a.Reason, nil, nil)
		default:
			return nil, invalidField("status", "Use complete_task or fail_task to end a task. Other values: READY, PLANNING, RUNNING, BLOCKED, WAITING_FOR_USER, WAITING_FOR_AGENT")
		}
	}
	return m.brief()
}

// status changes a task as reported by the client. It never replaces an end state that a
// person chose, and it does not touch a task that Mission Control is running.
func (m *mcp) status(to task.Status, reason string, result, failure *string) (any, error) {
	st, basis, err := m.checkTask(m.a.TaskID)
	if err != nil {
		return nil, err
	}
	if basis == string(event.User) && task.Terminal(task.Status(st)) {
		return nil, conflict("A person set this task to %s. Ask them to open it again.", st)
	}
	var managed bool
	if err := m.s.pool.QueryRow(m.ctx, `SELECT EXISTS (SELECT 1 FROM executions WHERE task_id = $1 AND status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))`, m.a.TaskID).Scan(&managed); err != nil {
		return nil, err
	}
	if managed {
		return nil, conflict("Mission Control is running this task and tracks its status itself.")
	}
	if _, err := m.s.changeStatus(m.ctx, m.a.TaskID, to, event.Reported, reason, result, failure); err != nil {
		return nil, err
	}
	return m.brief()
}

func (m *mcp) brief() (any, error) {
	return m.s.one(m.ctx, `SELECT jsonb_build_object('task_id', id, 'title', title, 'status', status, 'status_reason', status_reason, 'progress', progress) FROM v_tasks WHERE id = $1`, m.a.TaskID)
}

func (m *mcp) progress() (any, error) {
	if m.a.Progress == nil || !(*m.a.Progress >= 0 && *m.a.Progress <= 1) {
		return nil, invalidField("progress", "progress must be from 0 to 1")
	}
	if _, _, err := m.checkTask(m.a.TaskID); err != nil {
		return nil, err
	}
	if _, err := m.s.pool.Exec(m.ctx, `UPDATE tasks SET progress = $2, progress_note = nullif($3, ''), last_activity_at = now() WHERE id = $1`, m.a.TaskID, *m.a.Progress, m.a.Note); err != nil {
		return nil, err
	}
	m.s.taskEvent(m.ctx, event.TaskUpdated, m.a.TaskID, event.Reported, event.Task{Progress: m.a.Progress, ProgressNote: m.a.Note}, "Progress reported: "+itoa(int(*m.a.Progress*100+0.5))+"%")
	return m.brief()
}

func (m *mcp) activity() (any, error) {
	ext, err := m.session()
	if err != nil {
		return nil, err
	}
	if m.a.Activity == "" {
		return nil, invalidField("activity", "activity is required")
	}
	agent := ""
	if m.a.AgentID != nil {
		if err := m.s.pool.QueryRow(m.ctx, `SELECT coalesce(external_id, '') FROM agents WHERE id = $1 AND session_id = $2`, m.a.AgentID, m.a.SessionID).Scan(&agent); err != nil {
			return nil, refError(err, "agent_id", "This agent does not belong to the session")
		}
	}
	ev := m.sessionEvent(event.AgentUpdated, ext, agent)
	ev.AgentID = event.Ptr(event.AgentID(*ev.SessionID, agent))
	st := event.StatusRunning
	switch m.a.Status {
	case "":
	case event.StatusRunning, event.StatusIdle, event.StatusCompleted, event.StatusFailed:
		st = m.a.Status
	default:
		return nil, invalidField("status", "status must be RUNNING, IDLE, COMPLETED or FAILED")
	}
	ev.SetPayload(event.Agent{Activity: m.a.Activity, Status: st})
	ev.Summary = m.a.Activity
	return map[string]any{"ok": true}, m.s.in.SubmitOwn(m.ctx, ev)
}

func (m *mcp) blocker() (any, error) {
	if m.a.Reason == "" {
		return nil, invalidField("reason", "reason is required")
	}
	if m.a.NeedsUser {
		return m.status(task.WaitingForUser, m.a.Reason, nil, nil)
	}
	return m.status(task.Blocked, m.a.Reason, nil, nil)
}

func (m *mcp) artifact() (any, error) {
	if _, _, err := m.checkTask(m.a.TaskID); err != nil {
		return nil, err
	}
	if m.a.Title == nil || strings.TrimSpace(*m.a.Title) == "" || len(*m.a.Title) > 300 {
		return nil, invalidField("title", "The title must have 1 to 300 characters")
	}
	if (m.a.Content == "") == (m.a.URI == "") {
		return nil, badRequest("Give either content or uri.")
	}
	if len(m.a.Content) > 200_000 {
		return nil, invalidField("content", "content must have at most 200000 bytes")
	}
	if m.a.Kind == "" {
		m.a.Kind = "document"
	}
	id := uuid.New()
	ev := m.s.ownEvent(event.ArtifactCreated, event.Reported)
	ev.TaskID = &m.a.TaskID
	ev.SetPayload(event.Artifact{ArtifactID: id, Kind: m.a.Kind, Title: *m.a.Title, Mime: m.a.Mime, Content: m.a.Content, URI: m.a.URI})
	ev.Summary = "Artifact attached: " + *m.a.Title
	return map[string]any{"artifact_id": id}, m.s.in.SubmitOwn(m.ctx, ev)
}

func (m *mcp) complete() (any, error) {
	if _, _, err := m.checkTask(m.a.TaskID); err != nil {
		return nil, err
	}
	var open int
	if err := m.s.pool.QueryRow(m.ctx, `SELECT count(*) FROM tasks t, jsonb_array_elements(t.acceptance_criteria) c WHERE t.id = $1 AND NOT coalesce((c ->> 'done')::boolean, false)`, m.a.TaskID).Scan(&open); err != nil {
		return nil, err
	}
	var result *string
	if m.a.Result != "" {
		result = &m.a.Result
	}
	if open > 0 {
		return m.status(task.WaitingForUser, "The agent reports that it is done. "+itoa(open)+" acceptance criteria need a check by a person.", result, nil)
	}
	return m.status(task.Completed, "Completed as reported by the agent", result, nil)
}

func (m *mcp) fail() (any, error) {
	if m.a.Error == "" {
		return nil, invalidField("error", "error is required")
	}
	return m.status(task.Failed, "Failed as reported by the agent", nil, &m.a.Error)
}

func (m *mcp) getTask() (any, error) {
	if _, _, err := m.checkTask(m.a.TaskID); err != nil {
		return nil, err
	}
	return m.s.one(m.ctx, taskDetailDoc, m.a.TaskID)
}

func (m *mcp) listTasks() (any, error) {
	if m.a.Limit <= 0 || m.a.Limit > 100 {
		m.a.Limit = 30
	}
	var status any
	if m.a.Status != "" {
		status = strings.Split(m.a.Status, ",")
	}
	return m.s.list(m.ctx, `SELECT jsonb_build_object('task_id', id, 'title', title, 'status', status, 'origin', origin, 'progress', progress, 'parent_task_id', parent_task_id, 'last_activity_at', last_activity_at)
FROM v_tasks WHERE workspace_id = $1 AND ($2::text[] IS NULL OR status = ANY($2)) ORDER BY last_activity_at DESC LIMIT $3`, m.ws, status, m.a.Limit)
}

func (m *mcp) context() (any, error) {
	return m.s.one(m.ctx, `SELECT jsonb_build_object('workspace', jsonb_build_object('id', w.id, 'name', w.name, 'description', w.description),
 'knowledge', w.knowledge, 'rules', w.rules, 'projects', coalesce((SELECT jsonb_agg(jsonb_build_object('id', p.id, 'name', p.name, 'description', p.description, 'folder', p.root, 'knowledge', p.knowledge) ORDER BY p.name) FROM projects p WHERE p.workspace_id = w.id), '[]'),
 'repositories', coalesce((SELECT jsonb_agg(jsonb_build_object('id', r.id, 'name', r.name) ORDER BY r.name) FROM repositories r WHERE r.workspace_id = w.id), '[]'),
 'open_tasks', coalesce((SELECT jsonb_agg(jsonb_build_object('task_id', t.id, 'title', t.title, 'status', t.status)) FROM
   (SELECT * FROM tasks t WHERE t.workspace_id = w.id AND t.merged_into IS NULL AND t.origin <> 'inferred' AND t.status NOT IN ('COMPLETED', 'FAILED', 'CANCELLED') ORDER BY t.last_activity_at DESC LIMIT 20) t), '[]'),
 'time', $2::timestamptz) FROM workspaces w WHERE w.id = $1`, m.ws, time.Now().UTC())
}
