package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/task"
)

// The assistant changes tasks, their stages, sessions and messages.

const (
	ownTalk        = "This is a conversation with the assistant, not a task."
	noSuchTask     = "This task does not exist"
	noSuchSession  = "This session does not exist"
	noSuchItem     = "This item does not exist"
	otherWorkspace = "This item belongs to another workspace"
	startsAtOnce   = "Its agent starts at once."
	startsLater    = "It is only created. No agent starts."
	startsOver     = "It starts over in a new conversation."
	startsStages   = "Every stage that is not completed runs, one after the other."
	freerMode      = "With this permission mode the agent asks less often than with the most careful one."
	carefulMode    = "The permission mode becomes the most careful one of the new place. Changing it to another one is a request of its own."
	forNextRun     = "It counts from the next run. A run that works or waits keeps what it was started with."
	stageModel     = "This stage, or the role of it, has a model of its own, which goes first."
	tellsAgent     = "The running agent is told about the new request."
	agentStops     = "The agent stops within some seconds. What it did so far stays."
	runLeaves      = "The waiting run leaves the queue. Nothing has started yet."
	approvesResult = "This approves the result."
	laterAgain     = "Every stage after it runs again."
	mergeMoves     = "Its sessions, sub-tasks and files that it made move to the other task. The task itself is not shown any more. This cannot be undone."
	stagesStay     = "This task works in stages. Change the settings of a stage."
	stageDecides   = "The workflow decides this for a stage."
	bulkMisfit     = "This cannot be done with the task %s now: it may be so already, or an agent works on it."
	stagesKeep     = "Its stages keep their project."
	bulkMost       = 50
)

// workState is a task as it is stored, without what its agent changes while it works.
type workState struct {
	ID           uuid.UUID   `json:"id"`
	WorkspaceID  uuid.UUID   `json:"workspace_id"`
	ProjectID    *uuid.UUID  `json:"project_id"`
	RepositoryID *uuid.UUID  `json:"repository_id"`
	ParentTaskID *uuid.UUID  `json:"parent_task_id"`
	Title        string      `json:"title"`
	Description  string      `json:"description"`
	Plan         *string     `json:"plan"`
	Priority     int         `json:"priority"`
	Tags         []string    `json:"tags"`
	Criteria     []criterion `json:"acceptance_criteria"`
	Exec         *execConfig `json:"exec_config"`

	Status    task.Status `json:"-"`
	Workflow  *string     `json:"-"`
	Stage     *stage      `json:"-"`
	Assistant bool        `json:"-"`
	Attempts  int         `json:"-"`
	Busy      bool        `json:"-"` // it, or a stage of it, has a run that waits or works
}

const workSQL = `SELECT id, workspace_id, project_id, repository_id, parent_task_id, title, description, plan, priority, tags, acceptance_criteria, exec_config, status, workflow, stage, assistant,
 (SELECT count(*) FROM executions e WHERE e.task_id = t.id OR e.task_id IN (SELECT id FROM tasks c WHERE c.parent_task_id = t.id AND c.stage IS NOT NULL)),
 EXISTS (SELECT 1 FROM executions e WHERE e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING') AND (e.task_id = t.id OR e.task_id IN (SELECT id FROM tasks c WHERE c.parent_task_id = t.id AND c.stage IS NOT NULL)))
FROM tasks t WHERE id = $1 AND merged_into IS NULL`

func readWork(ctx context.Context, q querier, id uuid.UUID, more string) (*workState, error) {
	rows, err := q.Query(ctx, workSQL+more, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToAddrOfStructByPos[workState])
}

// work reads a task that the assistant may touch: none of its own conversations.
func (x *assist) work(field string, id uuid.UUID) (*workState, error) {
	t, err := readWork(x.ctx, x.s.pool, id, "")
	if err != nil {
		return nil, refError(err, field, noSuchTask)
	}
	if t.Assistant {
		return nil, conflict(ownTalk)
	}
	return t, nil
}

// target is work for the task that the proposal is about.
func (x *assist) target(p *proposal) (*workState, error) {
	t, err := x.work("task_id", x.a.TaskID)
	if err == nil {
		p.aim(t.ID, t.Title)
	}
	return t, err
}

// check refuses tasks that do not exist and the assistant's own conversations.
func (x *assist) check() error {
	_, err := x.work("task_id", x.a.TaskID)
	return err
}

// named returns the name of something that a task or a repository refers to, and refuses what
// is of another workspace.
func (x *assist) named(table, name, field string, id *uuid.UUID, ws uuid.UUID) (any, error) {
	if id == nil {
		return nil, nil
	}
	var out string
	var of uuid.UUID
	if err := x.s.pool.QueryRow(x.ctx, `SELECT `+name+`, workspace_id FROM `+table+` WHERE id = $1`, id).Scan(&out, &of); err != nil {
		return nil, refError(err, field, noSuchItem)
	}
	if of != ws {
		return nil, invalidField(field, otherWorkspace)
	}
	return out, nil
}

// called is the name of something that is stored, or nil.
func (x *assist) called(table, name string, id *uuid.UUID) (any, error) {
	if id == nil {
		return nil, nil
	}
	var out string
	err := x.s.pool.QueryRow(x.ctx, `SELECT `+name+` FROM `+table+` WHERE id = $1`, id).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return id.String(), nil
	}
	return out, err
}

func criteriaLines(l []criterion) []string {
	out := []string{}
	for _, c := range l {
		mark := "[ ] "
		if c.Done {
			mark = "[x] "
		}
		out = append(out, mark+c.Text)
	}
	return out
}

func textOr(s string) any { // an empty choice is none
	if s == "" {
		return nil
	}
	return s
}

// --- create ---

// planCreateTask chooses who does the work, and refuses what that provider does not offer.
func (x *assist) planCreateTask(p *proposal) error {
	var more struct {
		Criteria []string `json:"acceptance_criteria"`
	}
	if err := x.input(&more); err != nil {
		return err
	}
	title, err := cleanTitle(deref(x.a.Title))
	p.Target.Name = title
	if err != nil {
		return err
	}
	in := map[string]any{"title": title, "description": deref(x.a.Description)}
	p.row(nil, "title", nil, title)
	p.row(nil, "description", nil, deref(x.a.Description))
	criteria := []criterion{}
	for _, c := range more.Criteria {
		criteria = append(criteria, criterion{Text: c})
	}
	in["acceptance_criteria"] = criteria
	if err := checkTaskFields(deref(x.a.Description), nil, nil, criteria, nil); err != nil {
		return err
	}
	if len(criteria) > 0 {
		p.row(nil, "acceptance_criteria", nil, more.Criteria)
	}
	if x.a.WorkspaceID != nil {
		in["workspace_id"] = *x.a.WorkspaceID
		name, err := x.openWorkspace(*x.a.WorkspaceID)
		if err != nil {
			return err
		}
		p.row(nil, "workspace", nil, name)
	}
	var stages []stage
	if x.a.Workflow != "" {
		if x.a.Team == teamLead || x.a.Team == teamSolo {
			return invalidField("team", "A workflow says who does the work. Leave team out")
		}
		if x.a.Effort != "" {
			return invalidField("effort", "In a workflow the role of each stage sets the effort. Leave effort out")
		}
		var id uuid.UUID
		var name string
		if err := x.s.pool.QueryRow(x.ctx, `SELECT id, name, stages FROM workflows WHERE lower(name) = lower($1)`, x.a.Workflow).Scan(&id, &name, &stages); err != nil {
			return refError(err, "workflow", "There is no workflow with this name. See get_setup.")
		}
		in["workflow_id"] = id
		p.row(nil, "workflow", nil, name)
	}
	run := x.a.Run == nil || *x.a.Run
	folder := x.a.Folder
	var machine *uuid.UUID // of the project, when the work is in its folder
	if x.a.ProjectID != nil {
		in["project_id"] = *x.a.ProjectID
		var root *string
		var on *uuid.UUID
		var name string
		var ws uuid.UUID
		if err := x.s.pool.QueryRow(x.ctx, `SELECT root, machine_id, name, workspace_id FROM projects WHERE id = $1`, x.a.ProjectID).Scan(&root, &on, &name, &ws); err != nil {
			return refError(err, "project_id", "This project does not exist")
		}
		if x.a.WorkspaceID != nil && ws != *x.a.WorkspaceID {
			return invalidField("project_id", otherWorkspace)
		}
		p.row(nil, "project", nil, name)
		folder = first(folder, deref(root))
		if root != nil && path.Clean(folder) == path.Clean(*root) {
			machine = on
		}
	}
	if folder == "" {
		var err error
		if folder, err = x.onlyFolder(); err != nil {
			return err
		}
	}
	switch {
	case folder != "":
		t, err := x.place(folder, machine)
		if err != nil {
			return err
		}
		mode := x.a.Mode
		if mode == "" && len(t.Modes) > 0 {
			mode = t.Modes[0].ID // the most careful one, also when the workspace's default is freer
		}
		cfg := execConfig{Provider: t.Provider, MachineID: &t.MachineID, Cwd: folder, Model: deref(x.a.Model), Effort: x.a.Effort, PermissionMode: mode, Team: x.a.Team}
		if err := checkTaskFields("", nil, nil, nil, &cfg); err != nil {
			return err
		}
		in["exec_config"] = cfg
		p.row(nil, "folder", nil, folder)
		p.row(nil, "provider", nil, t.Provider)
		for _, f := range [][2]string{{"model", cfg.Model}, {"effort", cfg.Effort}, {"permission_mode", mode}, {"team", cfg.Team}} {
			p.row(nil, f[0], nil, textOr(f[1]))
		}
		p.freer(t, mode)
		// The model of a role goes before the task's, the model of a stage before both.
		if model := deref(x.a.Model); model != "" && len(stages) > 0 {
			models := map[string]string{}
			for _, st := range stages {
				models[st.Key] = model
			}
			in["stage_models"] = models
		}
	case run || x.a.Workflow != "":
		return invalidField("folder", "Several projects are possible. Ask the person which one, or see get_setup")
	case x.a.Provider != "" || deref(x.a.Model) != "" || x.a.Effort != "" || x.a.Mode != "" || x.a.Team != "":
		return invalidField("folder", "A task keeps provider, model, effort, permission_mode and team only with a folder. Give folder or project_id, or leave these out")
	}
	in["run"], in["conversation_id"] = run, x.chat
	if err := x.passOn(p, in); err != nil {
		return err
	}
	if run {
		p.note(startsAtOnce)
	} else {
		p.note(startsLater)
	}
	p.do = func(ctx context.Context) (any, error) {
		var out struct {
			ID uuid.UUID `json:"id"`
		}
		if err := x.s.act(ctx, x.s.createTask, "POST", uuid.Nil, in, &out); err != nil {
			return nil, err
		}
		return x.brief(out.ID)
	}
	return nil
}

// freer warns of a permission mode that asks less often than it could.
func (p *proposal) freer(t *execTarget, mode string) {
	if slices.Index(modeIDs(t), mode) > 0 {
		p.note(freerMode)
	}
}

// passOn adds files to a request. Only those of this conversation: the person attached them here.
func (x *assist) passOn(p *proposal, in map[string]any) error {
	if len(x.a.AttachmentIDs) == 0 {
		return nil
	}
	if len(x.a.AttachmentIDs) > 20 {
		return invalidField("attachment_ids", "At most 20 files at once")
	}
	names := []string{}
	for _, id := range x.a.AttachmentIDs {
		var name string
		if err := x.s.pool.QueryRow(x.ctx, `SELECT name FROM attachments WHERE id = $2 AND id IN (`+chatFiles+`)`, x.chat, id).Scan(&name); err != nil {
			return refError(err, "attachment_ids", "This file is not attached to this conversation. See list_files")
		}
		names = append(names, name)
	}
	p.row(nil, "files", nil, names)
	in["attachment_ids"] = x.a.AttachmentIDs
	return nil
}

// --- change ---

// execChange is settings in update_task.
type execChange struct {
	Provider   *string     `json:"provider"`
	MachineID  *uuid.UUID  `json:"machine_id"`
	Folder     *string     `json:"folder"`
	Worktree   *bool       `json:"use_worktree"`
	Model      *string     `json:"model"`
	Effort     *string     `json:"effort"`
	Subagent   *string     `json:"subagent_model"`
	RoleModels *[]nameFor  `json:"role_models"`
	Seconds    *int        `json:"max_duration_sec"`
	Accept     *bool       `json:"accept_provider_result"`
	Team       *string     `json:"team"`
	Projects   []uuid.UUID `json:"knowledge_projects"`
}

// nameFor is one entry of a map that a tool takes as a list.
type nameFor struct {
	Role  string `json:"role"`
	Model string `json:"model"`
	Agent string `json:"agent"`
}

func modelsByRole(field string, l []nameFor, value func(nameFor) string) (map[string]string, error) {
	out := map[string]string{}
	for _, v := range l {
		if _, twice := out[v.Role]; twice {
			return nil, invalidField(field, "The same role is there twice")
		}
		if value(v) != "" {
			out[v.Role] = value(v)
		}
	}
	return out, nil
}

func mapLines(m map[string]string) []string {
	out := []string{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, k+": "+m[k])
	}
	return out
}

func (x *assist) planUpdateTask(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	var in struct {
		Plan     *string      `json:"plan"`
		Criteria *[]criterion `json:"acceptance_criteria"`
		Project  *uuid.UUID   `json:"project_id"`
		Repo     *uuid.UUID   `json:"repository_id"`
		Parent   *uuid.UUID   `json:"parent_task_id"`
		Tell     bool         `json:"tell_agent"`
		Settings *execChange  `json:"settings"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	body := map[string]any{}
	if x.a.Title != nil {
		title, err := cleanTitle(*x.a.Title)
		if err != nil {
			return err
		}
		body["title"] = title
		p.row(nil, "title", t.Title, title)
	}
	if x.a.Description != nil {
		body["description"] = *x.a.Description
		p.row(nil, "description", t.Description, *x.a.Description)
	}
	asked := len(p.Rows) > 0
	if x.given("plan") {
		if len(deref(in.Plan)) > 100_000 {
			return invalidField("plan", "The plan is not valid")
		}
		body["plan"] = in.Plan
		if deref(in.Plan) != deref(t.Plan) {
			p.row(nil, "plan", textOr(deref(t.Plan)), textOr(deref(in.Plan)))
		}
	}
	if x.a.Priority != nil {
		body["priority"] = *x.a.Priority
		p.row(nil, "priority", t.Priority, *x.a.Priority)
	}
	if x.a.Tags != nil {
		body["tags"] = *x.a.Tags
		p.row(nil, "tags", orEmpty(t.Tags), orEmpty(*x.a.Tags))
	}
	if in.Criteria != nil {
		body["acceptance_criteria"] = *in.Criteria
		p.row(nil, "acceptance_criteria", criteriaLines(t.Criteria), criteriaLines(*in.Criteria))
	}
	if err := checkTaskFields(deref(x.a.Description), x.a.Priority, deref(x.a.Tags), deref(in.Criteria), nil); err != nil {
		return err
	}
	for _, f := range []struct {
		field, row, table, name string
		old, now                *uuid.UUID
	}{{"project_id", "project", "projects", "name", t.ProjectID, in.Project}, {"repository_id", "repository", "repositories", "name", t.RepositoryID, in.Repo}, {"parent_task_id", "parent_task", "tasks", "title", t.ParentTaskID, in.Parent}} {
		if !x.given(f.field) || deref(f.old) == deref(f.now) {
			continue
		}
		before, err := x.called(f.table, f.name, f.old)
		if err != nil {
			return err
		}
		after, err := x.named(f.table, f.name, f.field, f.now, t.WorkspaceID)
		if err != nil {
			return err
		}
		if f.now != nil && f.table == "tasks" {
			if _, err := x.work(f.field, *f.now); err != nil {
				return err
			}
			if err := checkParent(x.ctx, x.s.pool, t.ID, *f.now); err != nil {
				return err
			}
		}
		body[f.field] = f.now
		if before == after { // another one with the same name
			before, after = before.(string)+" ("+f.old.String()+")", after.(string)+" ("+f.now.String()+")"
		}
		p.row(nil, f.row, before, after)
		if f.field == "project_id" && t.Workflow != nil {
			p.note(stagesKeep)
		}
	}
	if in.Settings != nil {
		cfg, err := x.newSettings(p, t, in.Settings)
		if err != nil {
			return err
		}
		body["exec_config"] = cfg
	}
	if len(body) == 0 {
		return badRequest("Say what should change.")
	}
	if len(p.Rows) == 0 {
		return badRequest(nothingToDo)
	}
	if in.Tell && asked {
		body["tell_agent"] = true
		p.note(tellsAgent)
	}
	p.lock = func(tx pgx.Tx) error {
		held, err := readWork(x.ctx, tx, t.ID, " FOR UPDATE")
		if err != nil {
			return refError(err, "task_id", noSuchTask)
		}
		return sameVersion(versionOf(t), held)
	}
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.patchTask, "PATCH", t.ID, body, nil); err != nil {
			return nil, err
		}
		return x.brief(t.ID)
	}
	return nil
}

// newSettings applies a change to what the next run of a task uses. The permission mode is not
// part of it: set_permission_mode has a question of its own. It only becomes the most careful one
// where the old one cannot stay.
func (x *assist) newSettings(p *proposal, t *workState, in *execChange) (*execConfig, error) {
	if t.Workflow != nil {
		return nil, conflict(stagesStay)
	}
	old := execConfig{}
	if t.Exec != nil {
		old = *t.Exec
	}
	cfg := old
	if t.Stage != nil && (in.Worktree != nil || in.Accept != nil || in.Team != nil) {
		return nil, conflict(stageDecides)
	}
	items, err := x.s.execTargets(x.ctx)
	if err != nil {
		return nil, err
	}
	// place and offered read these from the arguments.
	y := *x
	y.a = assistantArgs{Provider: first(deref(in.Provider), old.Provider), Model: in.Model, Effort: deref(in.Effort)}
	if in.Provider != nil || in.MachineID != nil || in.Folder != nil {
		folder := first(strings.TrimSpace(deref(in.Folder)), old.Cwd)
		if folder == "" {
			return nil, invalidField("folder", "Give the folder in which the agent works")
		}
		machine := in.MachineID
		if machine == nil {
			machine = old.MachineID
		}
		at, err := y.place(folder, machine)
		if err != nil {
			return nil, err
		}
		if at.Provider != old.Provider { // what was chosen for another provider does not go with it
			cfg = execConfig{UseWorktree: old.UseWorktree, MaxDurationSec: old.MaxDurationSec, AcceptProviderResult: old.AcceptProviderResult, KnowledgeProjects: old.KnowledgeProjects, Team: old.Team}
		}
		cfg.Provider, cfg.MachineID, cfg.Cwd = at.Provider, &at.MachineID, folder
		if modes := modeIDs(at); len(modes) > 0 && !slices.Contains(modes, cfg.PermissionMode) {
			cfg.PermissionMode = modes[0]
			if old.PermissionMode != cfg.PermissionMode {
				p.note(carefulMode)
			}
		}
	} else if i := slices.IndexFunc(items, func(o execTarget) bool {
		return o.Provider == old.Provider && old.MachineID != nil && o.MachineID == *old.MachineID
	}); i >= 0 {
		if err := y.offered(items, &items[i]); err != nil {
			return nil, err
		}
	}
	set(&cfg.UseWorktree, in.Worktree)
	set(&cfg.Model, in.Model)
	set(&cfg.Effort, in.Effort)
	set(&cfg.SubagentModel, in.Subagent)
	set(&cfg.MaxDurationSec, in.Seconds)
	set(&cfg.AcceptProviderResult, in.Accept)
	set(&cfg.Team, in.Team)
	if cfg.Team == teamAuto && old.Team == "" {
		cfg.Team = ""
	}
	if in.RoleModels != nil {
		if cfg.RoleModels, err = modelsByRole("role_models", *in.RoleModels, func(v nameFor) string { return v.Model }); err != nil {
			return nil, err
		}
	}
	if v, ok := x.args["settings"].(map[string]any); ok {
		if v, given := v["knowledge_projects"]; given {
			cfg.KnowledgeProjects = nil // as usual
			if v != nil {
				l := orEmpty(in.Projects)
				cfg.KnowledgeProjects = &l
			}
		}
	}
	if err := checkTaskFields("", nil, nil, nil, &cfg); err != nil {
		return nil, err
	}
	before, err := x.settingRows(&old, t.WorkspaceID, false)
	if err != nil {
		return nil, err
	}
	after, err := x.settingRows(&cfg, t.WorkspaceID, true)
	if err != nil {
		return nil, err
	}
	n := len(p.Rows)
	for i, f := range before {
		p.row(nil, f.name, f.value, after[i].value)
	}
	if len(p.Rows) > n {
		p.note(forNextRun)
	}
	if in.Model != nil && t.Stage != nil {
		var own bool
		if err := x.s.pool.QueryRow(x.ctx, `SELECT $1 <> '' OR EXISTS (SELECT 1 FROM agent_roles WHERE key = $2 AND model <> '')`, t.Stage.Model, t.Stage.Role).Scan(&own); err != nil {
			return nil, err
		}
		if own {
			p.note(stageModel)
		}
	}
	return &cfg, nil
}

func (x *assist) settingRows(c *execConfig, ws uuid.UUID, check bool) ([]stageField, error) {
	machine, err := x.called("machines", "display_name", c.MachineID)
	if err != nil {
		return nil, err
	}
	var projects any
	if c.KnowledgeProjects != nil {
		names := []string{}
		for _, id := range *c.KnowledgeProjects {
			name, err := x.called("projects", "name", &id)
			if check {
				name, err = x.named("projects", "name", "knowledge_projects", &id, ws)
			}
			if err != nil {
				return nil, err
			}
			names = append(names, name.(string))
		}
		projects = names
	}
	number := func(n int) any {
		if n == 0 {
			return nil
		}
		return n
	}
	var tools any
	if len(c.AllowedTools) > 0 {
		tools = c.AllowedTools
	}
	return []stageField{{"provider", textOr(c.Provider), false}, {"machine", machine, false}, {"folder", textOr(c.Cwd), false}, {"permission_mode", textOr(c.PermissionMode), false},
		{"team", first(c.Team, teamAuto), false}, {"model", textOr(c.Model), false}, {"effort", textOr(c.Effort), false}, {"subagent_model", textOr(c.SubagentModel), false}, {"role_models", mapLines(c.RoleModels), false},
		{"use_worktree", c.UseWorktree, false}, {"accept_provider_result", c.AcceptProviderResult, false}, {"max_duration_sec", number(c.MaxDurationSec), false}, {"knowledge_projects", projects, false},
		{"allowed_tools", tools, false}, {"max_turns", number(c.MaxTurns), false}}, nil
}

// --- run, stop, status, messages ---

func (x *assist) planRunTask(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	switch {
	case t.Busy:
		return conflict(runsAlready)
	case t.Workflow != nil:
		p.note(startsStages)
	case t.Exec == nil || t.Exec.Provider == "" || t.Exec.MachineID == nil:
		return invalidField("exec_config", chooseMachine)
	case t.Exec.Cwd == "":
		return invalidField("exec_config.cwd", chooseFolder)
	case t.Attempts > 0:
		p.note(startsOver)
	}
	if t.Workflow == nil {
		rows, err := x.settingRows(t.Exec, t.WorkspaceID, false)
		if err != nil {
			return err
		}
		mode, err := savedMode(x.ctx, x.s.pool, t.ID)
		if err != nil {
			return err
		}
		for _, f := range rows {
			switch f.name {
			case "provider", "machine", "folder", "model":
				p.row(nil, f.name, nil, f.value)
			case "permission_mode":
				p.row(nil, f.name, nil, textOr(mode))
			}
		}
	}
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.runTask, "POST", t.ID, nil, nil); err != nil {
			return nil, err
		}
		return x.brief(t.ID)
	}
	return nil
}

func (x *assist) planSendMessage(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	in := map[string]any{"text": x.a.Text}
	p.row(nil, "message", nil, x.a.Text)
	if err := x.passOn(p, in); err != nil {
		return err
	}
	if strings.TrimSpace(x.a.Text) == "" && len(x.a.AttachmentIDs) == 0 {
		return short("text", "", 1, true)
	}
	if err := short("text", x.a.Text, 100_000, false); err != nil {
		return err
	}
	c, err := x.s.channelTo(x.ctx, &t.ID, nil, nil)
	if err != nil {
		return err
	}
	if c.Mechanism == viaNone {
		return conflict("%s", c.Reason)
	}
	p.note(c.Reason)
	p.do = func(ctx context.Context) (any, error) {
		var out struct {
			Status    string  `json:"status"`
			Mechanism *string `json:"mechanism"`
		}
		if err := x.s.act(ctx, x.s.sendMessage, "POST", t.ID, in, &out); err != nil {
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
	return nil
}

func (x *assist) planStopTask(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var state string
	var can bool
	if err := x.s.pool.QueryRow(x.ctx, `SELECT e.id, e.status, e.can_cancel FROM v_executions e JOIN tasks t ON t.id = e.task_id WHERE (t.id = $1 OR t.parent_task_id = $1 AND t.stage IS NOT NULL)
 AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING') ORDER BY e.requested_at LIMIT 1`, t.ID).Scan(&id, &state, &can); err != nil {
		return refError(err, "task_id", "No agent runs for this task now, or it was started outside Mission Control")
	}
	if !can {
		return conflict(cannotCancel)
	}
	if state == "QUEUED" {
		p.note(runLeaves)
	} else {
		p.note(agentStops)
	}
	p.do = func(ctx context.Context) (any, error) {
		var out struct {
			Status string `json:"status"`
		}
		if err := x.s.act(ctx, x.s.cancelExecution, "POST", id, nil, &out); err != nil {
			return nil, err
		}
		return map[string]any{"run": out.Status, "note": "A running agent needs some seconds to stop."}, nil
	}
	return nil
}

func (x *assist) planSetStatus(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	to, _ := x.a.Status.(string)
	p.row(nil, "status", string(t.Status), to)
	if t.Status != task.Status(to) && !task.UserCanSet(t.Status, task.Status(to)) {
		return conflict("A task cannot go from %s to %s.", t.Status, to)
	}
	if len(p.Rows) == 0 {
		return badRequest(nothingToDo)
	}
	if x.a.Reason != "" {
		p.row(nil, "reason", nil, x.a.Reason)
	}
	if to == string(task.Completed) {
		p.note(approvesResult)
	}
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.setTaskStatus, "POST", t.ID, map[string]any{"status": to, "reason": x.a.Reason}, nil); err != nil {
			return nil, err
		}
		return x.brief(t.ID)
	}
	return nil
}

func (x *assist) planRemoveMessage(p *proposal) error {
	t, err := x.work("task_id", x.a.TaskID)
	if err != nil {
		return err
	}
	var in struct {
		ID uuid.UUID `json:"message_id"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	var text string
	var waits bool
	if err := x.s.pool.QueryRow(x.ctx, `SELECT text, `+notGiven+` FROM task_messages m WHERE id = $1 AND task_id = $2`, in.ID, t.ID).Scan(&text, &waits); err != nil {
		return refError(err, "message_id", "This message does not exist")
	}
	p.aim(in.ID, t.Title)
	if !waits {
		return conflict(messageGone)
	}
	p.row(nil, "message", text, nil)
	p.do = func(ctx context.Context) (any, error) {
		return map[string]any{"removed": in.ID}, x.s.actAt(ctx, "Assistant", x.s.deleteMessage, "DELETE", map[string]uuid.UUID{"id": t.ID, "message_id": in.ID}, "/", nil, nil)
	}
	return nil
}

// --- how tasks belong together ---

// waitsFor changes the list of tasks for which one waits.
func (x *assist) waitsFor(p *proposal, add bool) (t *workState, on uuid.UUID, err error) {
	if t, err = x.target(p); err != nil {
		return nil, on, err
	}
	var in struct {
		On uuid.UUID `json:"depends_on_id"`
	}
	if err = x.input(&in); err != nil {
		return nil, on, err
	}
	var title string
	if err = x.s.pool.QueryRow(x.ctx, `SELECT title FROM tasks WHERE id = $1 AND NOT assistant`, in.On).Scan(&title); err != nil {
		return nil, on, refError(err, "depends_on_id", noSuchTask)
	}
	var before []string
	var there bool
	if err = x.s.pool.QueryRow(x.ctx, `SELECT coalesce(array_agg(o.title ORDER BY o.title, o.id), '{}'), coalesce(bool_or(o.id = $2), false) FROM task_dependencies d JOIN tasks o ON o.id = d.depends_on_id WHERE d.task_id = $1`, t.ID, in.On).Scan(&before, &there); err != nil {
		return nil, on, err
	}
	after := slices.Clone(before)
	if there == add {
		p.row(nil, "depends_on", nil, before)
		return nil, on, badRequest(nothingToDo)
	}
	if add {
		after = append(after, title)
	} else {
		i := slices.Index(after, title)
		after = slices.Delete(after, i, i+1)
	}
	p.row(nil, "depends_on", orEmpty(before), orEmpty(after))
	return t, in.On, nil
}

func (x *assist) planAddDependency(p *proposal) error {
	t, on, err := x.waitsFor(p, true)
	if err != nil {
		return err
	}
	if err := checkDependency(x.ctx, x.s.pool, t.ID, on); err != nil {
		return err
	}
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.addDependency, "POST", t.ID, map[string]any{"depends_on_id": on}, nil); err != nil {
			return nil, err
		}
		return x.brief(t.ID)
	}
	return nil
}

func (x *assist) planRemoveDependency(p *proposal) error {
	t, on, err := x.waitsFor(p, false)
	if err != nil {
		return err
	}
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.actAt(ctx, "Assistant", x.s.removeDependency, "DELETE", map[string]uuid.UUID{"id": t.ID, "dep_id": on}, "/", nil, nil); err != nil {
			return nil, err
		}
		return x.brief(t.ID)
	}
	return nil
}

func (x *assist) planSendBack(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	var in struct {
		To uuid.UUID `json:"to_task_id"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	var name string
	if err := x.s.pool.QueryRow(x.ctx, `SELECT stage ->> 'name' FROM tasks WHERE id = $1 AND stage IS NOT NULL AND merged_into IS NULL`, in.To).Scan(&name); err != nil {
		return refError(err, "to_task_id", notAStage)
	}
	p.row(nil, "stage", nil, name)
	if x.a.Text != "" {
		p.row(nil, "message", nil, x.a.Text)
	}
	if len(x.a.Text) > 100_000 {
		return invalidField("text", "The message is too long")
	}
	b, err := x.s.wayBack(x.ctx, t.ID, in.To)
	if err != nil {
		return err
	}
	var again []string
	if err := x.s.pool.QueryRow(x.ctx, `SELECT array_agg(stage ->> 'name' ORDER BY (stage ->> 'index')::int) FROM tasks WHERE parent_task_id = $1 AND id IN (`+after+`)`, b.parent, in.To).Scan(&again); err != nil {
		return err
	}
	p.row(nil, "runs_again", nil, again)
	p.note(laterAgain)
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.sendBack, "POST", t.ID, map[string]any{"to_task_id": in.To, "text": x.a.Text}, nil); err != nil {
			return nil, err
		}
		return x.brief(in.To)
	}
	return nil
}

func (x *assist) planMergeTask(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	var in struct {
		Into uuid.UUID `json:"into_task_id"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	into, err := x.work("into_task_id", in.Into)
	if err != nil {
		return err
	}
	p.row(nil, "into_task", nil, into.Title)
	if err := x.most(p, x.users(p, `SELECT 'task', id, title FROM tasks WHERE merged_into IS NULL AND (parent_task_id = $1 OR id IN (SELECT task_id FROM task_dependencies WHERE depends_on_id = $1)) ORDER BY lower(title), id LIMIT $2`, t.ID, usersShown+1)); err != nil {
		return err
	}
	if err := checkMerge(x.ctx, x.s.pool, t.ID, into.ID); err != nil {
		return err
	}
	p.note(mergeMoves)
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.mergeTask, "POST", t.ID, map[string]any{"into_task_id": into.ID}, nil); err != nil {
			return nil, err
		}
		return x.brief(into.ID)
	}
	return nil
}

// planBulkTasks files several tasks at once. Each one that is named must change: the person said
// yes to all of them.
func (x *assist) planBulkTasks(p *proposal) error {
	var in struct {
		IDs     []uuid.UUID `json:"task_ids"`
		Project *uuid.UUID  `json:"project_id"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	p.Target.Name = fmt.Sprintf("%d tasks", len(in.IDs))
	if len(in.IDs) == 0 || len(in.IDs) > bulkMost {
		return invalidField("task_ids", "Give 1 to 50 tasks")
	}
	moves := x.a.Action == "project"
	if moves != x.given("project_id") {
		return badRequest("Give project_id with the action project, and only with it.")
	}
	fits := map[string]string{
		"archive":   `NOT archived AND NOT EXISTS (SELECT 1 FROM executions e JOIN tasks c ON c.id = e.task_id WHERE (c.id = v.id OR c.parent_task_id = v.id) AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))`,
		"unarchive": `archived`,
		"confirm":   `NOT confirmed AND origin IN ('inferred', 'discovered')`,
		"project":   `true`,
	}[x.a.Action]
	titles, projects, into := []string{}, []string{}, any(nil)
	seen := map[uuid.UUID]bool{}
	for _, id := range in.IDs {
		if seen[id] {
			return invalidField("task_ids", "The same task is there twice")
		}
		seen[id] = true
		t, err := x.work("task_ids", id)
		if err != nil {
			return err
		}
		titles = append(titles, t.Title)
		var ok bool
		if err := x.s.pool.QueryRow(x.ctx, `SELECT EXISTS (SELECT 1 FROM v_tasks v WHERE id = $1 AND stage IS NULL AND `+fits+`)`, id).Scan(&ok); err != nil {
			return err
		}
		if !ok || moves && deref(t.ProjectID) == deref(in.Project) {
			return conflict(bulkMisfit, t.Title)
		}
		if !moves {
			continue
		}
		if into, err = x.named("projects", "name", "project_id", in.Project, t.WorkspaceID); err != nil {
			return err
		}
		if old, err := x.called("projects", "name", t.ProjectID); err != nil {
			return err
		} else if name, ok := old.(string); ok && !slices.Contains(projects, name) {
			projects = append(projects, name)
		}
	}
	p.row(nil, "tasks", nil, titles)
	body := map[string]any{"ids": in.IDs, "action": x.a.Action}
	switch x.a.Action {
	case "archive":
		p.row(nil, "archived", false, true)
	case "unarchive":
		p.row(nil, "archived", true, false)
	case "confirm":
		p.row(nil, "confirmed", false, true)
	case "project":
		body["project_id"] = in.Project
		p.row(nil, "project", textOr(strings.Join(projects, ", ")), into)
	}
	p.do = func(ctx context.Context) (any, error) {
		var out map[string]any
		err := x.s.act(ctx, x.s.bulkTasks, "POST", uuid.Nil, body, &out)
		return out, err
	}
	return nil
}

// --- sessions ---

// session reads one that the assistant may touch: none of its own conversations.
func (x *assist) session(id uuid.UUID) (title string, ws uuid.UUID, err error) {
	var own bool
	if err = x.s.pool.QueryRow(x.ctx, `SELECT coalesce(nullif(title, ''), provider || ' · ' || coalesce(cwd, '')), workspace_id, NOT (`+notAssistantSession+`) FROM v_sessions WHERE id = $1`, id).Scan(&title, &ws, &own); err != nil {
		return "", ws, refError(err, "session_id", noSuchSession)
	}
	if own {
		return "", ws, conflict(ownTalk)
	}
	return title, ws, nil
}

func (x *assist) planLinkSession(p *proposal) error {
	t, err := x.target(p)
	if err != nil {
		return err
	}
	id := deref(x.a.SessionID)
	title, ws, err := x.session(id)
	if err != nil {
		return err
	}
	var there bool
	if err := x.s.pool.QueryRow(x.ctx, `SELECT EXISTS (SELECT 1 FROM task_sessions WHERE task_id = $1 AND session_id = $2 AND basis = 'user')`, t.ID, id).Scan(&there); err != nil {
		return err
	}
	switch {
	case ws != t.WorkspaceID:
		return badRequest(otherPlace)
	case there:
		return badRequest(nothingToDo)
	}
	p.row(nil, "session", nil, title)
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.linkSession, "POST", t.ID, map[string]any{"session_id": id}, nil); err != nil {
			return nil, err
		}
		return x.brief(t.ID)
	}
	return nil
}

// planResumeSession continues a session. Without a mode from the person it takes the most careful
// one, also when the task or its workspace has a freer one.
func (x *assist) planResumeSession(p *proposal) error {
	var in struct {
		ID      uuid.UUID `json:"session_id"`
		Prompt  string    `json:"prompt"`
		Seconds int       `json:"max_duration_sec"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	title, _, err := x.session(in.ID)
	if err != nil {
		return err
	}
	p.aim(in.ID, title)
	p.row(nil, "message", nil, in.Prompt)
	if strings.TrimSpace(in.Prompt) == "" || len(in.Prompt) > 100_000 {
		return invalidField("prompt", "Write what the agent should do next")
	}
	if in.Seconds < 0 || in.Seconds > int(24*time.Hour/time.Second) {
		return invalidField("max_duration_sec", "The limit is out of range")
	}
	of, err := x.s.taskToResume(x.ctx, in.ID)
	if err != nil {
		return err
	}
	t, err := x.work("session_id", of)
	if err != nil {
		return err
	}
	p.row(nil, "task", nil, t.Title)
	var can bool
	var machine uuid.UUID
	var provider string
	if err := x.s.pool.QueryRow(x.ctx, `SELECT can_resume, machine_id, provider FROM v_sessions WHERE id = $1`, in.ID).Scan(&can, &machine, &provider); err != nil {
		return err
	}
	if !can {
		return conflict(cannotResume)
	}
	if t.Busy {
		return conflict(runsAlready)
	}
	items, err := x.s.execTargets(x.ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(items, func(o execTarget) bool { return o.MachineID == machine && o.Provider == provider })
	if i < 0 || len(items[i].Modes) == 0 {
		return conflict(cannotResume)
	}
	mode := first(x.a.Mode, items[i].Modes[0].ID)
	p.row(nil, "permission_mode", nil, mode)
	if !slices.Contains(modeIDs(&items[i]), mode) {
		return invalidField("permission_mode", "The provider does not offer this permission mode")
	}
	p.freer(&items[i], mode)
	if in.Seconds > 0 {
		p.row(nil, "max_duration_sec", nil, in.Seconds)
	}
	p.do = func(ctx context.Context) (any, error) {
		if err := x.s.act(ctx, x.s.resumeSession, "POST", in.ID, map[string]any{"prompt": in.Prompt, "permission_mode": mode, "max_duration_sec": in.Seconds}, nil); err != nil {
			return nil, err
		}
		return x.brief(t.ID)
	}
	return nil
}

// openWorkspace returns the name of a workspace that is not archived.
func (x *assist) openWorkspace(id uuid.UUID) (name string, err error) {
	if err = x.s.pool.QueryRow(x.ctx, `SELECT name FROM workspaces WHERE id = $1 AND archived_at IS NULL`, id).Scan(&name); err != nil {
		err = refError(err, "workspace_id", "This workspace does not exist")
	}
	return name, err
}
