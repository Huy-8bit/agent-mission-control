package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/assistant"
	"missioncontrol/providers/contracts"
)

// notAssistant leaves the conversations with the assistant out of the work.
const (
	notAssistant        = `id NOT IN (SELECT id FROM tasks WHERE assistant)`
	notAssistantSession = `id NOT IN (SELECT ts.session_id FROM task_sessions ts JOIN tasks t ON t.id = ts.task_id WHERE t.assistant)`
)

// startConversation begins a conversation with the assistant. The person goes on with
// POST /tasks/{id}/messages, as in every other conversation.
func (s *Server) startConversation(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text      string      `json:"text"`
		MachineID *uuid.UUID  `json:"machine_id"`
		Provider  string      `json:"provider"`
		Model     string      `json:"model"`
		Effort    string      `json:"effort"`
		Files     []uuid.UUID `json:"attachment_ids"`
		Scope     *view       `json:"scope"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Text) == "" && len(in.Files) > 0 {
		in.Text = "See the attached files."
	}
	if err := short("text", in.Text, 100_000, true); err != nil {
		return err
	}
	t, err := s.pickTarget(r.Context(), "", in.MachineID, in.Provider, needsAssistant)
	if err != nil {
		return err
	}
	said, _, _ := strings.Cut(pageLine(in.Text), contextOpen) // what the person wrote
	title := strings.Join(strings.Fields(said), " ")
	if utf8.RuneCountInString(title) > 80 {
		title = string([]rune(title)[:79]) + "…"
	}
	if title == "" {
		title = "Conversation"
	}
	x := taskInput{Title: title, Description: in.Text, AttachmentIDs: in.Files, assistant: true, scope: in.Scope, origin: "created", status: "READY", basis: "user",
		ExecConfig: &execConfig{Provider: t.Provider, MachineID: &t.MachineID, Model: first(in.Model, "@balanced"), Effort: in.Effort, AcceptProviderResult: true}}
	id, err := s.newTask(r.Context(), x)
	if err != nil {
		return err
	}
	if _, err = s.queueExecution(r.Context(), id, nil); err != nil {
		_, _ = s.pool.Exec(context.WithoutCancel(r.Context()), `DELETE FROM tasks WHERE id = $1`, id)
		return err
	}
	s.auditRequest(r, "assistant.start", "task", id, nil)
	return s.sendTask(w, r, 201, id)
}

// pageLine returns the text without the line that says which page is open.
func pageLine(text string) string {
	if i := strings.LastIndex(text, "\n[Open page: "); i >= 0 {
		return text[:i]
	}
	return text
}

func (s *Server) listConversations(w http.ResponseWriter, r *http.Request) error {
	return s.sendList(w, r, `SELECT to_jsonb(v) FROM v_tasks v WHERE id IN (SELECT id FROM tasks WHERE assistant AND NOT hidden) ORDER BY last_activity_at DESC LIMIT 50`)
}

// equipAssistant is the counterpart of equip for a conversation with the assistant.
func equipAssistant(spec *contracts.ExecSpec, cfg *execConfig, res *resumeRequest, d contracts.Descriptor) {
	if res != nil {
		cfg.Model, cfg.Effort = first(res.model, cfg.Model), first(res.effort, cfg.Effort)
	}
	cfg.Model = modelFor(d, cfg.Model)
	spec.Assistant, spec.Model, spec.Effort, spec.Instructions = true, cfg.Model, cfg.Effort, assistant.Instructions
}

type execTarget struct {
	MachineID uuid.UUID `json:"machine_id"`
	Provider  string    `json:"provider"`
	Simulated bool      `json:"simulated"`
	Available bool      `json:"available"`
	Reason    string    `json:"reason"`
	Roots     []string  `json:"allowed_roots"`
	// Modes begin with the most careful one.
	Modes []contracts.ExecutionMode `json:"execution_modes"`
	// Approvals: the provider can ask the person during a run.
	Approvals bool `json:"approvals"`
	Assistant bool `json:"assistant"`
	// What the provider offers for a run. Empty: it lists none.
	Name    string            `json:"provider_name"`
	Models  []contracts.Model `json:"models"`
	Efforts []string          `json:"efforts"`
}

// execTargets returns every provider of every machine, also those that cannot work now.
func (s *Server) execTargets(ctx context.Context) ([]execTarget, error) {
	var out struct {
		Items []execTarget `json:"items"`
	}
	err := s.act(ctx, s.executionTargets, "GET", uuid.Nil, nil, &out)
	return out.Items, err
}

// needsAssistant narrows pickTarget to what can run the assistant.
const needsAssistant = true

// pickTarget returns the first machine and provider that can work, in a folder if one is given.
// A real one goes before a simulated one, and then one that can ask before one that cannot.
func (s *Server) pickTarget(ctx context.Context, folder string, machine *uuid.UUID, provider string, assist ...bool) (*execTarget, error) {
	items, err := s.execTargets(ctx)
	if err != nil {
		return nil, err
	}
	return chooseTarget(items, folder, func(t *execTarget) bool {
		return (machine == nil || t.MachineID == *machine) && (provider == "" || t.Provider == provider)
	}, len(assist) > 0 && assist[0])
}

// chooseTarget is pickTarget among the targets that match.
func chooseTarget(items []execTarget, folder string, match func(*execTarget) bool, assist bool) (*execTarget, error) {
	var best *execTarget
	why := "No machine is connected that can run agents. Start the collector with the command amc."
	for i := range items {
		t := &items[i]
		if !match(t) {
			continue
		}
		if !t.Available {
			why = t.Reason
			continue
		}
		if assist && !t.Assistant {
			why = "This provider cannot run the assistant."
			continue
		}
		if folder != "" && !inRoots(folder, t.Roots) {
			why = "This folder is not allowed on any connected machine. The person allows it with “Choose folder” in the app."
			continue
		}
		if best == nil || best.Simulated && !t.Simulated || best.Simulated == t.Simulated && !best.Approvals && t.Approvals {
			best = t
		}
	}
	if best == nil {
		return nil, conflict("%s", why)
	}
	return best, nil
}

// memo keeps the answer of a handler that is called from inside.
type memo struct {
	header http.Header
	bytes.Buffer
}

func (m *memo) Header() http.Header { return m.header }
func (m *memo) WriteHeader(int)     {}

// act does what the same request of a person would do, with the same checks. The audit
// log names the assistant.
func (s *Server) act(ctx context.Context, h handler, method string, id uuid.UUID, body, out any) error {
	return s.actAs(ctx, "Assistant", h, method, id, body, out)
}

func (s *Server) actAs(ctx context.Context, name string, h handler, method string, id uuid.UUID, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(context.WithValue(ctx, principalKey{}, Principal{Role: "admin", Name: name}), method, "/", bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.SetPathValue("id", id.String())
	w := &memo{header: http.Header{}}
	if err := h(w, r); err != nil {
		return err
	}
	if out == nil || w.Len() == 0 {
		return nil
	}
	return json.Unmarshal(w.Bytes(), out)
}

type assistantArgs struct {
	TaskID        uuid.UUID    `json:"task_id"`
	SessionID     *uuid.UUID   `json:"session_id"`
	WorkspaceID   *uuid.UUID   `json:"workspace_id"`
	ProjectID     *uuid.UUID   `json:"project_id"`
	Search        string       `json:"search"`
	Status        any          `json:"status"` // a list to filter, one value to set
	Active        bool         `json:"active"`
	Limit         int          `json:"limit"`
	Title         *string      `json:"title"`
	Description   *string      `json:"description"`
	Folder        string       `json:"folder"`
	Workflow      string       `json:"workflow"`
	Team          string       `json:"team"`
	Run           *bool        `json:"run"`
	Provider      string       `json:"provider"`
	Model         *string      `json:"model"`
	Effort        string       `json:"effort"`
	Mode          string       `json:"permission_mode"`
	Criteria      []string     `json:"acceptance_criteria"`
	Text          string       `json:"text"`
	Reason        string       `json:"reason"`
	Priority      *int         `json:"priority"`
	Tags          *[]string    `json:"tags"`
	Root          string       `json:"root"`
	Name          *string      `json:"name"`
	Knowledge     *[]knowledge `json:"knowledge"`
	Rules         *string      `json:"rules"`
	SubagentModel *string      `json:"subagent_model"`
	AttachmentIDs []uuid.UUID  `json:"attachment_ids"`
	Page          string       `json:"page"`
	Caption       string       `json:"caption"`
	MachineID     uuid.UUID    `json:"machine_id"`
	Action        string       `json:"action"`
	ExecutionIDs  *[]uuid.UUID `json:"execution_ids"`
	Path          string       `json:"path"`
	From          int          `json:"from"`
	Query         string       `json:"query"`
	Cursor        string       `json:"cursor"`
	FromLine      int64        `json:"from_line"`
	FromOffset    int64        `json:"from_offset"`
	Lines         int64        `json:"lines"`
	About         string       `json:"about"`
	AttachmentID  *uuid.UUID   `json:"attachment_id"`
	Replace       bool         `json:"replace"`
}

type assist struct {
	s         *Server
	ctx       context.Context
	a         assistantArgs
	chat      uuid.UUID // the task that is this conversation
	execution uuid.UUID // the run that calls
	raw       json.RawMessage
}

// assistantCall carries out one tool call of the assistant. The collector of the machine
// sends it, and only for a conversation that runs there now.
func (s *Server) assistantCall(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	var in struct {
		ExecutionID uuid.UUID       `json:"execution_id"`
		Tool        string          `json:"tool"`
		Arguments   json.RawMessage `json:"arguments"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	x := &assist{s: s, ctx: r.Context(), execution: in.ExecutionID, raw: in.Arguments}
	if err := s.pool.QueryRow(r.Context(), `SELECT t.id FROM executions e JOIN tasks t ON t.id = e.task_id
 WHERE e.id = $1 AND e.machine_id = $2 AND t.assistant AND NOT t.hidden AND e.status IN ('DISPATCHED', 'RUNNING')`, in.ExecutionID, machine).Scan(&x.chat); errors.Is(err, pgx.ErrNoRows) {
		return &apiError{Status: 403, Code: "forbidden", Message: "This is not a running conversation with the assistant."}
	} else if err != nil {
		return err
	}
	if len(in.Arguments) > 0 {
		if err := json.Unmarshal(in.Arguments, &x.a); err != nil {
			return badRequest("The arguments are not valid: %s", err)
		}
	}
	f := map[string]func() (any, error){
		"get_overview": x.overview, "get_usage": func() (any, error) { return s.planUsage(x.ctx) }, "get_inbox": x.inbox, "list_files": x.files, "get_setup": x.setup, "list_tasks": x.listTasks, "get_task": x.getTask, "get_activity": x.activity, "list_sessions": x.listSessions,
		"create_task": x.createTask, "run_task": x.runTask, "send_message": x.sendMessage, "stop_task": x.stopTask, "set_task_status": x.setStatus, "update_task": x.updateTask,
		"create_workspace": x.createWorkspace, "update_workspace": x.updateWorkspace, "set_project": x.setProject, "set_permission_mode": x.setPermission, "delete_project": x.deleteProject, "send_page_picture": x.sendPage,
		"list_knowledge": x.listKnowledge, "search_knowledge": x.searchKnowledge, "read_knowledge": x.readKnowledge, "add_knowledge": x.addKnowledge,
		"get_power": x.getPower, "power_machine": x.powerMachine, "list_plugins": x.listPlugins, "set_plugin": x.setPlugin,
	}[in.Tool]
	if f == nil || assistant.Find(in.Tool) == nil {
		return badRequest("Unknown tool %q.", in.Tool)
	}
	out, err := f()
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"result": out})
	return nil
}

func (x *assist) limit(def, most int) int {
	if x.a.Limit < 1 {
		return def
	}
	return min(x.a.Limit, most)
}

func (x *assist) overview() (any, error) {
	return x.s.one(x.ctx, `WITH k AS (SELECT * FROM tasks WHERE merged_into IS NULL AND NOT assistant),
 b AS (SELECT id, title, status, status_reason, status_at FROM k WHERE stage IS NULL)
SELECT jsonb_build_object('now', now(),
 'running', coalesce((SELECT jsonb_agg(to_jsonb(b)) FROM b WHERE status IN ('QUEUED', 'PLANNING', 'RUNNING', 'WAITING_FOR_AGENT', 'RETRYING')), '[]'),
 'waiting_for_the_person', coalesce((SELECT jsonb_agg(to_jsonb(b)) FROM b WHERE status IN ('WAITING_FOR_USER', 'WAITING_FOR_APPROVAL', 'BLOCKED')), '[]'),
 'failed_or_stopped_in_the_last_day', coalesce((SELECT jsonb_agg(to_jsonb(b)) FROM b WHERE status IN ('FAILED', 'INTERRUPTED') AND status_at > now() - interval '1 day'), '[]'),
 'completed_in_the_last_day', (SELECT count(*) FROM b WHERE status = 'COMPLETED' AND status_at > now() - interval '1 day'),
 'open_approvals', coalesce((SELECT jsonb_agg(jsonb_build_object('task_id', v.task_id, 'task', v.task_title, 'tool', v.tool_name, 'action', left(v.action, 300), 'expires_at', v.expires_at)) FROM v_approvals v
   WHERE v.status = 'PENDING' AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = v.task_id AND t.assistant)), '[]'),
 'machines', coalesce((SELECT jsonb_agg(jsonb_build_object('id', id, 'name', display_name, 'connected', amc_machine_connected(last_seen_at), 'last_seen_at', last_seen_at)) FROM machines WHERE NOT virtual), '[]'))`)
}

func (x *assist) setup() (any, error) {
	var targets map[string]any
	if err := x.s.act(x.ctx, x.s.executionTargets, "GET", uuid.Nil, nil, &targets); err != nil {
		return nil, err
	}
	rest, err := x.s.one(x.ctx, `SELECT jsonb_build_object(
 'projects', coalesce((SELECT jsonb_agg(to_jsonb(p) - 'scan' - 'scanned_at' - 'updated_at' - 'created_at' ORDER BY p.name) FROM projects p JOIN workspaces w ON w.id = p.workspace_id AND w.archived_at IS NULL), '[]'),
 'workflows', coalesce((SELECT jsonb_agg(jsonb_build_object('name', name, 'description', description, 'stages', (SELECT jsonb_agg(e - 'instructions') FROM jsonb_array_elements(stages) e)) ORDER BY position) FROM workflows), '[]'),
 'roles', coalesce((SELECT jsonb_agg(jsonb_build_object('key', key, 'name', name, 'description', description, 'model', model, 'read_only', read_only) ORDER BY position) FROM agent_roles), '[]'),
 'workspaces', coalesce((SELECT jsonb_agg(jsonb_build_object('id', id, 'name', name, 'description', description, 'is_inbox', is_inbox)) FROM workspaces WHERE archived_at IS NULL), '[]'))`)
	if err != nil {
		return nil, err
	}
	return map[string]any{"targets": targets["items"], "setup": rest}, nil
}

func like(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s) + "%"
}

func (x *assist) listTasks() (any, error) {
	wh := &where{}
	wh.add("stage IS NULL")
	wh.add(notAssistant)
	if x.a.Search != "" {
		wh.add("title ILIKE ?", like(x.a.Search))
	}
	if l, ok := x.a.Status.([]any); ok && len(l) > 0 {
		var want []string
		for _, v := range l {
			if s, ok := v.(string); ok {
				want = append(want, s)
			}
		}
		wh.add("status = ANY(?)", want)
	}
	if x.a.WorkspaceID != nil {
		wh.add("workspace_id = ?", *x.a.WorkspaceID)
	}
	return x.s.list(x.ctx, `SELECT jsonb_strip_nulls(jsonb_build_object('id', id, 'title', title, 'status', status, 'reason', status_reason, 'status_is', status_basis, 'origin', origin, 'workflow', workflow, 'progress', progress,
 'created_at', created_at, 'last_activity_at', last_activity_at)) FROM v_tasks v`+wh.sql()+` ORDER BY last_activity_at DESC LIMIT `+itoa(x.limit(20, 50)), wh.args...)
}

func (x *assist) listSessions() (any, error) {
	wh := &where{}
	wh.add(notAssistantSession)
	if x.a.Active {
		wh.add("status IN ('ACTIVE', 'IDLE', 'WAITING_FOR_APPROVAL')")
	}
	if x.a.Search != "" {
		wh.add("title ILIKE ?", like(x.a.Search))
	}
	return x.s.list(x.ctx, `SELECT jsonb_strip_nulls(jsonb_build_object('id', id, 'title', title, 'status', status, 'waiting_for', waiting_for, 'provider', provider, 'model', model, 'folder', cwd, 'started_in_mission_control', managed,
 'started_at', started_at, 'last_activity_at', last_activity_at, 'agents', agent_count, 'steps', tool_call_count, 'failed_steps', error_count, 'task_ids', task_ids)) FROM v_sessions v`+wh.sql()+
		` ORDER BY last_activity_at DESC LIMIT `+itoa(x.limit(20, 50)), wh.args...)
}

func (x *assist) inbox() (any, error) {
	return x.s.list(x.ctx, inboxSQL+`SELECT jsonb_strip_nulls(jsonb_build_object('kind', kind, 'severity', severity, 'state', state, 'title', title, 'detail', left(detail, 600), 'at', at, 'task_id', i.task_id, 'task', task_title, 'session_id', session_id, 'agent', agent_name))
FROM i WHERE ($1::uuid IS NULL OR workspace_id = $1 OR workspace_id IS NULL) AND NOT EXISTS (SELECT 1 FROM inbox_dismissed d WHERE d.key = i.key)
 AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = i.task_id AND t.assistant) ORDER BY o, at DESC LIMIT 60`, x.a.WorkspaceID)
}

const chatFiles = `SELECT a.id FROM attachments a JOIN attachment_links l ON l.attachment_id = a.id AND l.target = 'task' AND l.target_id = $1`

func (x *assist) files() (any, error) {
	return x.s.list(x.ctx, `SELECT jsonb_build_object('id', id, 'name', name, 'kind', kind, 'size', size, 'attached_at', created_at) FROM attachments WHERE id IN (`+chatFiles+`) ORDER BY created_at, id`, x.chat)
}

// passOn adds files to a request. Only those of this conversation: the person attached them here.
func (x *assist) passOn(in map[string]any) error {
	if len(x.a.AttachmentIDs) == 0 {
		return nil
	}
	var other bool
	if err := x.s.pool.QueryRow(x.ctx, `SELECT EXISTS (SELECT 1 FROM unnest($2::uuid[]) f WHERE f NOT IN (`+chatFiles+`))`, x.chat, x.a.AttachmentIDs).Scan(&other); err != nil {
		return err
	}
	if other {
		return invalidField("attachment_ids", "This file is not attached to this conversation. See list_files")
	}
	in["attachment_ids"] = x.a.AttachmentIDs
	return nil
}

// check refuses tasks that do not exist and the assistant's own conversations.
func (x *assist) check() error {
	var own bool
	err := x.s.pool.QueryRow(x.ctx, `SELECT assistant FROM tasks WHERE id = $1 AND merged_into IS NULL`, x.a.TaskID).Scan(&own)
	if err == nil && own {
		return conflict("This is a conversation with the assistant, not a task.")
	}
	return refError(err, "task_id", "This task does not exist")
}

func (x *assist) getTask() (any, error) {
	if err := x.check(); err != nil {
		return nil, err
	}
	d, err := x.s.one(x.ctx, `SELECT jsonb_strip_nulls(jsonb_build_object('id', v.id, 'title', v.title, 'status', v.status, 'reason', v.status_reason, 'status_is', v.status_basis, 'can_be_set_to', v.allowed_transitions,
 'origin', v.origin, 'request', left(t.description, 4000), 'plan', left(t.plan, 4000), 'acceptance_criteria', t.acceptance_criteria, 'progress', v.progress, 'result', left(t.result, 8000), 'error', left(t.error, 2000),
 'run_with', t.exec_config, 'workflow', v.workflow, 'waits_for_tasks', v.blocked_by_count, 'created_at', v.created_at, 'started_at', v.started_at, 'completed_at', v.completed_at,
 'runs', (SELECT jsonb_agg(jsonb_build_object('attempt', e.attempt, 'status', e.status, 'reason', e.status_reason, 'error', left(e.error, 1000), 'requested_at', e.requested_at, 'started_at', e.started_at, 'ended_at', e.ended_at, 'cost_usd_estimate', e.estimated_cost_usd) ORDER BY e.attempt DESC) FROM executions e WHERE e.task_id = t.id),
 'stages', (SELECT jsonb_agg(jsonb_build_object('id', c.id, 'name', c.stage ->> 'name', 'role', c.stage ->> 'role', 'status', c.status, 'reason', c.status_reason, 'person_approves', c.stage -> 'gate', 'result', left(c.result, 1500)) ORDER BY (c.stage ->> 'index')::int) FROM tasks c WHERE c.parent_task_id = t.id AND c.stage IS NOT NULL),
 'sessions', (SELECT jsonb_agg(jsonb_build_object('id', x.id, 'status', x.status, 'can_be_continued', x.can_resume)) FROM task_sessions ts JOIN v_sessions x ON x.id = ts.session_id WHERE ts.task_id = t.id),
 'files', (SELECT jsonb_agg(jsonb_build_object('id', a.id, 'name', a.name, 'kind', a.kind) ORDER BY a.created_at) FROM attachments a JOIN attachment_links l ON l.attachment_id = a.id AND l.target = 'task' AND l.target_id = t.id),
 'messages_of_the_person', (SELECT jsonb_agg(d ORDER BY at) FROM (SELECT m.created_at AS at, jsonb_strip_nulls(jsonb_build_object('at', m.created_at, 'text', left(m.text, 600), 'state', m.status, 'error', m.error, 'for_sub_agent', (SELECT coalesce(g.name, g.agent_type) FROM agents g WHERE g.id = m.agent_id))) AS d FROM task_messages m WHERE m.task_id = t.id ORDER BY m.created_at DESC LIMIT 10) q),
 'open_approvals', (SELECT jsonb_agg(jsonb_build_object('tool', a.tool_name, 'action', left(a.action, 500), 'expires_at', a.expires_at)) FROM v_approvals a WHERE a.task_id = t.id AND a.status = 'PENDING')))
FROM v_tasks v JOIN tasks t ON t.id = v.id WHERE v.id = $1`, x.a.TaskID)
	if err != nil {
		return nil, err
	}
	return x.s.withPermission(x.ctx, x.a.TaskID, d)
}

func (x *assist) activity() (any, error) {
	if (x.a.TaskID == uuid.Nil) == (x.a.SessionID == nil) {
		return nil, badRequest("Give task_id or session_id.")
	}
	if x.a.SessionID == nil {
		if err := x.check(); err != nil {
			return nil, err
		}
	}
	return x.s.list(x.ctx, `WITH s AS (SELECT session_id AS id FROM task_sessions WHERE task_id = $1 UNION SELECT $2::uuid WHERE $2::uuid IS NOT NULL
  UNION SELECT ts.session_id FROM task_sessions ts JOIN tasks c ON c.id = ts.task_id WHERE c.parent_task_id = $1 AND c.stage IS NOT NULL),
 x AS (SELECT occurred_at AS at, jsonb_build_object('at', occurred_at, 'who', CASE event_type WHEN 'message.user' THEN 'person' ELSE 'agent' END, 'says', left(coalesce(payload ->> 'text', summary), 1200)) AS d
   FROM events WHERE session_id IN (SELECT id FROM s) AND event_type IN ('message.user', 'message.assistant')
  UNION ALL SELECT c.at, jsonb_strip_nulls(jsonb_build_object('at', c.at, 'who', coalesce(CASE WHEN a.is_main THEN 'agent' END, a.name, a.agent_type, 'sub-agent'), 'step', c.name, 'status', c.status,
    'input', left(coalesce(c.command, c.input_summary, c.input::text), 400), 'error', left(c.error, 400))) FROM tool_calls c LEFT JOIN agents a ON a.id = c.agent_id WHERE c.session_id IN (SELECT id FROM s))
SELECT d FROM (SELECT * FROM x ORDER BY at DESC LIMIT `+itoa(x.limit(25, 60))+`) y ORDER BY at`, x.a.TaskID, x.a.SessionID)
}

// brief is what the assistant needs to know after a change. What the task runs with comes
// from its latest run, else from what was chosen for it. The permission mode is that of the
// active run, else that of the next one, because a person can change it at any time. Before the first run of stages, a
// model is only named when every stage has it, because their roles bring models of their own.
func (x *assist) brief(id uuid.UUID) (any, error) {
	st, err := x.s.permissionOf(x.ctx, id)
	if err != nil {
		return nil, err
	}
	var mode *string
	if st != nil {
		mode = st.Mode
	}
	return x.s.one(x.ctx, `SELECT jsonb_strip_nulls(jsonb_build_object('id', v.id, 'title', v.title, 'status', v.status, 'reason', v.status_reason, 'workflow', v.workflow,
 'provider', c.config ->> 'provider', 'permission_mode', $2::text, 'model',
  CASE WHEN ran.config IS NOT NULL OR NOT EXISTS (SELECT 1 FROM tasks s WHERE s.stage IS NOT NULL AND (s.id = v.id OR s.parent_task_id = v.id)
    AND s.stage ->> 'model' IS DISTINCT FROM c.config ->> 'model') THEN c.config ->> 'model' END))
FROM v_tasks v LEFT JOIN LATERAL (SELECT e.config FROM executions e WHERE e.task_id = v.id ORDER BY e.attempt DESC LIMIT 1) ran ON true
CROSS JOIN LATERAL (SELECT coalesce(ran.config, (SELECT t.exec_config FROM tasks t WHERE t.id = v.id)) AS config) c WHERE v.id = $1`, id, mode)
}

func (x *assist) createTask() (any, error) {
	in := map[string]any{"title": deref(x.a.Title), "description": deref(x.a.Description)}
	if x.a.WorkspaceID != nil {
		in["workspace_id"] = *x.a.WorkspaceID
	}
	criteria := []criterion{}
	for _, c := range x.a.Criteria {
		criteria = append(criteria, criterion{Text: c})
	}
	in["acceptance_criteria"] = criteria
	var stages []stage
	if x.a.Workflow != "" {
		if x.a.Team == teamLead || x.a.Team == teamSolo {
			return nil, invalidField("team", "A workflow says who does the work. Leave team out")
		}
		if x.a.Effort != "" {
			return nil, invalidField("effort", "In a workflow the role of each stage sets the effort. Leave effort out")
		}
		var id uuid.UUID
		if err := x.s.pool.QueryRow(x.ctx, `SELECT id, stages FROM workflows WHERE lower(name) = lower($1)`, x.a.Workflow).Scan(&id, &stages); err != nil {
			return nil, refError(err, "workflow", "There is no workflow with this name. See get_setup.")
		}
		in["workflow_id"] = id
	}
	run := x.a.Run == nil || *x.a.Run
	folder := x.a.Folder
	var machine *uuid.UUID // of the project, when the work is in its folder
	if x.a.ProjectID != nil {
		in["project_id"] = *x.a.ProjectID
		var root *string
		var on *uuid.UUID
		if err := x.s.pool.QueryRow(x.ctx, `SELECT root, machine_id FROM projects WHERE id = $1`, x.a.ProjectID).Scan(&root, &on); err != nil {
			return nil, refError(err, "project_id", "This project does not exist")
		}
		folder = first(folder, deref(root))
		if root != nil && path.Clean(folder) == path.Clean(*root) {
			machine = on
		}
	}
	if folder == "" {
		var err error
		if folder, err = x.onlyFolder(); err != nil {
			return nil, err
		}
	}
	switch {
	case folder != "":
		t, err := x.place(folder, machine)
		if err != nil {
			return nil, err
		}
		mode := x.a.Mode
		if mode == "" && len(t.Modes) > 0 {
			mode = t.Modes[0].ID // the most careful one, also when the workspace's default is freer
		}
		in["exec_config"] = execConfig{Provider: t.Provider, MachineID: &t.MachineID, Cwd: folder, Model: deref(x.a.Model), Effort: x.a.Effort, PermissionMode: mode, Team: x.a.Team}
		// The model of a role goes before the task's, the model of a stage before both.
		if model := deref(x.a.Model); model != "" && len(stages) > 0 {
			models := map[string]string{}
			for _, st := range stages {
				models[st.Key] = model
			}
			in["stage_models"] = models
		}
	case run || x.a.Workflow != "":
		return nil, invalidField("folder", "Several projects are possible. Ask the person which one, or see get_setup")
	case x.a.Provider != "" || deref(x.a.Model) != "" || x.a.Effort != "" || x.a.Mode != "" || x.a.Team != "":
		return nil, invalidField("folder", "A task keeps provider, model, effort, permission_mode and team only with a folder. Give folder or project_id, or leave these out")
	}
	in["run"], in["conversation_id"] = run, x.chat
	if err := x.passOn(in); err != nil {
		return nil, err
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if err := x.s.act(x.ctx, x.s.createTask, "POST", uuid.Nil, in, &out); err != nil {
		return nil, err
	}
	return x.brief(out.ID)
}

// place chooses who runs a new task and refuses what that provider does not offer. Without
// a named provider, a named model says which one it is. A machine narrows the choice.
func (x *assist) place(folder string, machine *uuid.UUID) (*execTarget, error) {
	items, err := x.s.execTargets(x.ctx)
	if err != nil {
		return nil, err
	}
	provider, model := x.a.Provider, deref(x.a.Model)
	tier, byTier := strings.CutPrefix(model, "@")
	named := func(t *execTarget) bool { return provider == "" || t.Provider == provider }
	here := func(t *execTarget) bool { return (machine == nil || t.MachineID == *machine) && named(t) }
	lists := func(t *execTarget) bool {
		return slices.ContainsFunc(t.Models, func(m contracts.Model) bool { return m.ID == model })
	}
	if len(items) > 0 && !slices.ContainsFunc(items, func(t execTarget) bool { return named(&t) }) {
		var known []string
		for _, t := range items {
			if !slices.Contains(known, t.Provider) {
				known = append(known, t.Provider)
			}
		}
		return nil, invalidField("provider", fmt.Sprintf("There is no provider %q. Known providers: %s.", provider, strings.Join(known, ", ")))
	}
	if machine != nil && len(items) > 0 && !slices.ContainsFunc(items, func(t execTarget) bool { return here(&t) }) {
		return nil, conflict("The machine of this project does not offer this provider.")
	}
	listed := model != "" && !byTier && slices.ContainsFunc(items, func(t execTarget) bool { return here(&t) && lists(&t) })
	anywhere := offering(items, modelIDs, model)
	if provider == "" && model != "" && !byTier && len(anywhere.by) == 0 && len(items) > 0 {
		msg := fmt.Sprintf("No provider lists the model %q. Name the provider to use it all the same.", model)
		if len(anywhere.values) > 0 {
			msg += " Listed models: " + strings.Join(anywhere.values, ", ") + "."
		}
		return nil, invalidField("model", msg)
	}
	match := func(t *execTarget) bool { return here(t) && (!listed || lists(t)) }
	// fits says whether a target offers every named value.
	fits := func(t *execTarget) bool {
		switch {
		case byTier && !slices.Contains(modelTiers(t), tier):
			return false
		case model != "" && !byTier && len(t.Models) > 0 && len(anywhere.by) > 0 && !lists(t):
			return false
		case x.a.Mode != "" && !slices.Contains(modeIDs(t), x.a.Mode):
			return false
		}
		return x.a.Effort == "" || len(t.Efforts) == 0 || slices.Contains(t.Efforts, x.a.Effort)
	}
	t, err := chooseTarget(items, folder, match, false)
	if err != nil {
		return nil, err
	}
	// Another machine with the same provider can offer what this one does not.
	better := func(o *execTarget) bool { return match(o) && o.Provider == t.Provider && fits(o) }
	if !fits(t) && slices.ContainsFunc(items, func(o execTarget) bool { return better(&o) }) {
		return chooseTarget(items, folder, better, false)
	}
	// check refuses a value that the chosen provider does not offer and says who does.
	check := func(field, what, value string, offers func(*execTarget) []string) error {
		if slices.Contains(offers(t), value) {
			return nil
		}
		has := "none"
		if l := offers(t); len(l) > 0 {
			has = strings.Join(l, ", ")
		}
		msg := fmt.Sprintf("Provider %q does not offer the %s %q. It offers: %s.", t.Provider, what, value, has)
		if others := offering(items, offers, value).by; len(others) > 0 {
			msg += " Offered by: " + strings.Join(others, ", ") + "."
		}
		return invalidField(field, msg)
	}
	switch {
	case byTier:
		err = check("model", "model tier", tier, modelTiers)
	// A name that no provider lists goes on as it is, as the provider may know it.
	case model != "" && len(t.Models) > 0 && len(anywhere.by) > 0:
		err = check("model", "model", model, modelIDs)
	}
	if err == nil && x.a.Mode != "" {
		err = check("permission_mode", "permission mode", x.a.Mode, modeIDs)
	}
	if err == nil && x.a.Effort != "" && len(t.Efforts) > 0 {
		err = check("effort", "effort", x.a.Effort, func(t *execTarget) []string { return t.Efforts })
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

func modelIDs(t *execTarget) (l []string) {
	for _, m := range t.Models {
		l = append(l, m.ID)
	}
	return l
}

func modelTiers(t *execTarget) (l []string) {
	for _, m := range t.Models {
		if m.Tier != "" {
			l = append(l, m.Tier)
		}
	}
	return l
}

func modeIDs(t *execTarget) (l []string) {
	for _, m := range t.Modes {
		l = append(l, m.ID)
	}
	return l
}

// offering collects from all targets the values that they offer, and the providers that
// offer the wanted one.
func offering(items []execTarget, offers func(*execTarget) []string, want string) (out struct{ values, by []string }) {
	add := func(l *[]string, v string) {
		if !slices.Contains(*l, v) {
			*l = append(*l, v)
		}
	}
	for i := range items {
		t := &items[i]
		for _, v := range offers(t) {
			add(&out.values, v)
			if v == want {
				add(&out.by, t.Provider)
			}
		}
	}
	return out
}

// onlyFolder returns the folder of the projects, or the one allowed folder, if there is just one.
func (x *assist) onlyFolder() (string, error) {
	var l []string
	err := x.s.pool.QueryRow(x.ctx, `SELECT coalesce(array_agg(DISTINCT root), '{}') FROM projects WHERE root IS NOT NULL AND workspace_id IN (SELECT id FROM workspaces WHERE archived_at IS NULL)
 AND ($1::uuid IS NULL OR workspace_id = $1)`, x.a.WorkspaceID).Scan(&l)
	if err == nil && len(l) == 0 {
		err = x.s.pool.QueryRow(x.ctx, `SELECT coalesce(array_agg(DISTINCT r), '{}') FROM machines m, jsonb_array_elements_text(CASE jsonb_typeof(m.health -> 'allowed_roots') WHEN 'array' THEN m.health -> 'allowed_roots' ELSE '[]' END) r WHERE NOT virtual`).Scan(&l)
	}
	if err != nil || len(l) != 1 {
		return "", err
	}
	return l[0], nil
}

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

func (x *assist) runTask() (any, error) {
	if err := x.check(); err != nil {
		return nil, err
	}
	if err := x.s.act(x.ctx, x.s.runTask, "POST", x.a.TaskID, nil, nil); err != nil {
		return nil, err
	}
	return x.brief(x.a.TaskID)
}

func (x *assist) sendMessage() (any, error) {
	if err := x.check(); err != nil {
		return nil, err
	}
	in := map[string]any{"text": x.a.Text}
	if err := x.passOn(in); err != nil {
		return nil, err
	}
	var out struct {
		Status    string  `json:"status"`
		Mechanism *string `json:"mechanism"`
	}
	if err := x.s.act(x.ctx, x.s.sendMessage, "POST", x.a.TaskID, in, &out); err != nil {
		return nil, err
	}
	what := "A new run in the same conversation began with this message."
	switch {
	case deref(out.Mechanism) == viaDirect:
		what = "The message is on its way to the running agent. It gets it at its next step. get_task shows its state."
	case out.Status == "QUEUED":
		what = "The message waits. It is sent when the present run ends or the machine is back."
	}
	return map[string]any{"message": what}, nil
}

func (x *assist) stopTask() (any, error) {
	if err := x.check(); err != nil {
		return nil, err
	}
	var id uuid.UUID
	if err := x.s.pool.QueryRow(x.ctx, `SELECT e.id FROM executions e JOIN tasks t ON t.id = e.task_id WHERE (t.id = $1 OR t.parent_task_id = $1 AND t.stage IS NOT NULL)
 AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING') ORDER BY e.requested_at LIMIT 1`, x.a.TaskID).Scan(&id); err != nil {
		return nil, refError(err, "task_id", "No agent runs for this task now, or it was started outside Mission Control")
	}
	var out struct {
		Status string `json:"status"`
	}
	if err := x.s.act(x.ctx, x.s.cancelExecution, "POST", id, nil, &out); err != nil {
		return nil, err
	}
	return map[string]any{"run": out.Status, "note": "A running agent needs some seconds to stop."}, nil
}

func (x *assist) setStatus() (any, error) {
	if err := x.check(); err != nil {
		return nil, err
	}
	if err := x.s.act(x.ctx, x.s.setTaskStatus, "POST", x.a.TaskID, map[string]any{"status": x.a.Status, "reason": x.a.Reason}, nil); err != nil {
		return nil, err
	}
	return x.brief(x.a.TaskID)
}

func (x *assist) updateTask() (any, error) {
	if err := x.check(); err != nil {
		return nil, err
	}
	in := map[string]any{}
	if x.a.Title != nil {
		in["title"] = *x.a.Title
	}
	if x.a.Description != nil {
		in["description"] = *x.a.Description
	}
	if x.a.Priority != nil {
		in["priority"] = *x.a.Priority
	}
	if x.a.Tags != nil {
		in["tags"] = *x.a.Tags
	}
	if len(in) == 0 {
		return nil, badRequest("Say what should change.")
	}
	if err := x.s.act(x.ctx, x.s.patchTask, "PATCH", x.a.TaskID, in, nil); err != nil {
		return nil, err
	}
	return x.brief(x.a.TaskID)
}

func (x *assist) createWorkspace() (any, error) {
	return x.workspace(x.s.createWorkspace, "POST", uuid.Nil)
}

func (x *assist) updateWorkspace() (any, error) {
	if x.a.WorkspaceID == nil || x.a.Name == nil && x.a.Description == nil && x.a.Knowledge == nil && x.a.Rules == nil {
		return nil, badRequest("Give workspace_id, and what shall change.")
	}
	if x.a.Knowledge != nil {
		var old []knowledge
		if err := x.s.pool.QueryRow(x.ctx, `SELECT knowledge FROM workspaces WHERE id = $1`, x.a.WorkspaceID).Scan(&old); err != nil {
			return nil, refError(err, "workspace_id", "This workspace does not exist")
		}
		x.sent().keep(*x.a.Knowledge, old)
	}
	return x.workspace(x.s.patchWorkspace, "PATCH", *x.a.WorkspaceID)
}

func (x *assist) workspace(h handler, method string, id uuid.UUID) (any, error) {
	var out struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}
	err := x.s.act(x.ctx, h, method, id, workspaceInput{Name: x.a.Name, Description: x.a.Description, Knowledge: x.a.Knowledge, Rules: x.a.Rules}, &out)
	return out, err
}

func (x *assist) setProject() (any, error) {
	p := project{ID: uuid.New()}
	if x.a.ProjectID != nil {
		old, err := x.s.one(x.ctx, `SELECT to_jsonb(p) FROM projects p WHERE id = $1`, x.a.ProjectID)
		if err != nil {
			return nil, refError(err, "project_id", "This project does not exist")
		}
		if err := json.Unmarshal(old, &p); err != nil {
			return nil, err
		}
	} else if x.a.WorkspaceID == nil || x.a.Name == nil {
		return nil, badRequest("Give project_id to change a project, or workspace_id and name for a new one.")
	}
	if x.a.WorkspaceID != nil {
		p.WorkspaceID = *x.a.WorkspaceID
	}
	if root := strings.TrimRight(x.a.Root, "/"); root != "" && root != deref(p.Root) {
		t, err := x.s.pickTarget(x.ctx, root, nil, "")
		if err != nil {
			return nil, err
		}
		p.MachineID, p.Root = &t.MachineID, &root
	}
	for _, v := range []struct {
		to   *string
		from *string
	}{{&p.Name, x.a.Name}, {&p.Description, x.a.Description}, {&p.Rules, x.a.Rules}, {&p.Model, x.a.Model}, {&p.SubagentModel, x.a.SubagentModel}} {
		if v.from != nil {
			*v.to = *v.from
		}
	}
	if x.a.Knowledge != nil {
		x.sent().keep(*x.a.Knowledge, p.Knowledge)
		p.Knowledge = *x.a.Knowledge
	}
	var out map[string]any
	if err := x.s.act(x.ctx, x.s.putProject, "PUT", p.ID, p, &out); err != nil {
		return nil, err
	}
	delete(out, "scan")
	return out, nil
}

func (x *assist) deleteProject() (any, error) {
	if x.a.ProjectID == nil {
		return nil, badRequest("Give project_id.")
	}
	if err := x.s.act(x.ctx, x.s.deleteProject, "DELETE", *x.a.ProjectID, nil, nil); err != nil {
		return nil, refError(err, "project_id", "This project does not exist")
	}
	return map[string]any{"deleted": x.a.ProjectID, "note": "Files, tasks and sessions stay."}, nil
}
