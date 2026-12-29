package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/store"
)

// A project is a folder with its knowledge and rules, inside one workspace. Several
// projects may use the same folder. The projects of a workspace share their knowledge;
// a run never gets that of another workspace.

const projectDoc = `to_jsonb(p) || jsonb_build_object('machine_name', (SELECT display_name FROM machines m WHERE m.id = p.machine_id), 'stats', jsonb_build_object(
 'tasks_active', (SELECT count(*) FROM tasks t WHERE t.project_id = p.id AND t.merged_into IS NULL AND t.stage IS NULL AND NOT t.assistant AND t.archived_at IS NULL AND t.status IN ('PLANNING', 'RUNNING', 'WAITING_FOR_AGENT', 'WAITING_FOR_USER', 'WAITING_FOR_APPROVAL', 'RETRYING')),
 'sessions_active', (SELECT count(*) FROM sessions s WHERE s.id IN (SELECT amc_project_sessions(p.id)) AND s.status IN ('ACTIVE', 'WAITING_FOR_APPROVAL') AND s.` + notAssistantSession + `)))`

type knowledge struct {
	Path  string `json:"path"`
	About string `json:"about"`
	Title string `json:"title"`
	Group string `json:"group"` // sources of one group stand together
	First bool   `json:"first"` // agents look here first
}

type project struct {
	ID            uuid.UUID         `json:"id"`
	WorkspaceID   uuid.UUID         `json:"workspace_id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	MachineID     *uuid.UUID        `json:"machine_id"`
	Root          *string           `json:"root"`
	Rules         string            `json:"rules"`
	Knowledge     []knowledge       `json:"knowledge"`
	RoleAgents    map[string]string `json:"role_agents"`
	WorkflowID    *uuid.UUID        `json:"workflow_id"`
	Model         string            `json:"model"`
	SubagentModel string            `json:"subagent_model"`
}

// at returns the full path of a knowledge source.
func (p *project) at(k knowledge) string {
	if isAbs(k.Path) || p.Root == nil {
		return k.Path
	}
	return path.Join(*p.Root, k.Path)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) error {
	wh := &where{}
	wh.add("workspace_id IN (SELECT id FROM workspaces WHERE archived_at IS NULL)")
	wh.uuid(r.URL.Query(), "workspace_id", "workspace_id = ?")
	if wh.err != nil {
		return wh.err
	}
	return s.sendList(w, r, `SELECT `+projectDoc+` FROM projects p`+wh.sql()+` ORDER BY lower(name)`, wh.args...)
}

// checkSources tidies a list of sources. Without a root each one needs its full path.
func checkSources(l []knowledge, root bool) ([]knowledge, error) {
	if len(l) > 50 {
		return nil, invalidField("knowledge", "At most 50 sources")
	}
	seen, out := map[string]bool{}, make([]knowledge, 0, len(l))
	for i, k := range l {
		if strings.TrimSpace(k.Path) == "" || strings.ContainsAny(k.Path, "\x00\r\n") || len(k.Path) > 4000 || len(k.About) > 1000 || len(k.Title) > 200 || len(k.Group) > 100 {
			return nil, invalidField("knowledge", fmt.Sprintf("Source %d is not valid", i+1))
		}
		k.Path = path.Clean(strings.TrimSpace(k.Path))
		if k.Path == ".." || strings.HasPrefix(k.Path, "../") || !root && !isAbs(k.Path) {
			return nil, invalidField("knowledge", "A source outside the project needs its full path")
		}
		if seen[k.Path] {
			return nil, invalidField("knowledge", "The same source is there twice: "+k.Path)
		}
		seen[k.Path] = true
		for _, v := range []*string{&k.About, &k.Title, &k.Group} {
			*v = strings.Join(strings.Fields(*v), " ")
		}
		out = append(out, k)
	}
	return out, nil
}

func (x *project) check() error {
	if x.Root != nil && strings.TrimSpace(*x.Root) == "" {
		x.Root = nil
	}
	if x.Root != nil {
		if !isAbs(*x.Root) || strings.ContainsRune(*x.Root, 0) || len(*x.Root) > 4000 {
			return invalidField("root", "The directory must be an absolute path")
		}
		if x.MachineID == nil {
			return invalidField("machine_id", "Choose the machine of this folder")
		}
		root := path.Clean(*x.Root)
		x.Root = &root
		if strings.TrimSpace(x.Name) == "" {
			x.Name = path.Base(strings.ReplaceAll(root, `\`, "/"))
		}
	} else {
		x.MachineID = nil
	}
	x.Name = strings.TrimSpace(x.Name)
	if err := errors.Join(short("name", x.Name, 120, true), short("description", x.Description, 5000, false), short("rules", x.Rules, 50_000, false),
		checkModel("model", x.Model, ""), checkModel("subagent_model", x.SubagentModel, "")); err != nil {
		return err
	}
	l, err := checkSources(x.Knowledge, x.Root != nil)
	if err != nil {
		return err
	}
	x.Knowledge = l
	if x.RoleAgents == nil {
		x.RoleAgents = map[string]string{}
	}
	for k, a := range x.RoleAgents {
		if a == "" {
			delete(x.RoleAgents, k)
		} else if !roleKey.MatchString(k) || !agentName.MatchString(a) {
			return invalidField("role_agents", "This agent name is not valid: "+a)
		}
	}
	return nil
}

// saveProject creates or replaces a checked project, with what belongs to its folder.
func saveProject(ctx context.Context, tx pgx.Tx, x *project) error {
	if err := checkRefs(ctx, tx, x.WorkspaceID, nil, nil, nil); err != nil {
		return err
	}
	var from *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT workspace_id FROM projects WHERE id = $1 FOR UPDATE`, x.ID).Scan(&from); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO projects (id, workspace_id, name, description, machine_id, root, rules, knowledge, role_agents, workflow_id, model, subagent_model) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (id) DO UPDATE SET workspace_id = excluded.workspace_id, name = excluded.name, description = excluded.description, machine_id = excluded.machine_id, root = excluded.root, rules = excluded.rules, knowledge = excluded.knowledge,
 role_agents = excluded.role_agents, workflow_id = excluded.workflow_id, model = excluded.model, subagent_model = excluded.subagent_model, updated_at = now()`,
		x.ID, x.WorkspaceID, x.Name, x.Description, x.MachineID, x.Root, x.Rules, x.Knowledge, x.RoleAgents, x.WorkflowID, x.Model, x.SubagentModel); err != nil {
		return err
	}
	if from != nil && *from != x.WorkspaceID {
		if err := moveProject(ctx, tx, x.ID, x.WorkspaceID); err != nil {
			return err
		}
	}
	if x.Root == nil || x.WorkspaceID == store.Inbox {
		return nil
	}
	return claim(ctx, tx, *x.MachineID, x.WorkspaceID)
}

func (s *Server) putProject(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := readJSON(r, smallBody, &raw); err != nil {
		return err
	}
	var x project
	var sent struct {
		Knowledge sentSources `json:"knowledge"`
	}
	if err := errors.Join(json.Unmarshal(raw, &x), json.Unmarshal(raw, &sent)); err != nil {
		return badRequest("The body is not valid JSON for this request: %s", err)
	}
	if err := x.check(); err != nil {
		return err
	}
	x.ID = id
	err = s.write(r.Context(), func(tx pgx.Tx) error {
		// The import of a profile locks the table. Whoever comes second must wait before it holds a row.
		if _, err := tx.Exec(r.Context(), `LOCK TABLE projects IN ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		var old []knowledge
		if err := tx.QueryRow(r.Context(), `SELECT knowledge FROM projects WHERE id = $1 FOR UPDATE`, id).Scan(&old); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		sent.Knowledge.keep(x.Knowledge, old)
		return saveProject(r.Context(), tx, &x)
	})
	if err != nil {
		if e := new(apiError); !errors.As(err, &e) && isUnique(err) {
			return invalidField("name", "Another project of this workspace has this name")
		}
		return err
	}
	s.auditRequest(r, "project.save", "project", id, map[string]any{"name": x.Name, "workspace_id": x.WorkspaceID})
	s.changed("projects", "workspaces", "repositories", "sessions", "tasks")
	return s.sendOne(w, r, `SELECT `+projectDoc+` FROM projects p WHERE id = $1`, id)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM projects WHERE id = $1`, id)
		if err == nil && tag.RowsAffected() == 0 {
			err = notFound("project")
		}
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, "project.delete", "project", id, nil)
	s.changed("projects", "workspaces", "repositories", "tasks")
	w.WriteHeader(204)
	return nil
}

func ids(ctx context.Context, tx pgx.Tx, q string, args ...any) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// moveProject takes the repositories and the tasks of a project along to its new workspace.
func moveProject(ctx context.Context, tx pgx.Tx, id, ws uuid.UUID) error {
	repos, err := ids(ctx, tx, `SELECT id FROM repositories WHERE project_id = $1`, id)
	if err != nil {
		return err
	}
	tasks, err := ids(ctx, tx, `SELECT id FROM tasks WHERE project_id = $1`, id)
	if err != nil {
		return err
	}
	for _, r := range repos {
		if err := moveRepository(ctx, tx, r, ws); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE repositories SET project_id = $1 WHERE id = ANY($2)`, id, repos); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tasks SET project_id = $1 WHERE id = ANY($2)`, id, tasks); err != nil {
		return err
	}
	return moveTasks(ctx, tx, tasks, ws)
}

// moveTasks moves tasks with the sessions of their runs.
func moveTasks(ctx context.Context, tx pgx.Tx, tasks []uuid.UUID, ws uuid.UUID) error {
	if len(tasks) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE tasks SET workspace_id = $2 WHERE id = ANY($1)`, tasks, ws); err != nil {
		return err
	}
	sessions, err := ids(ctx, tx, `UPDATE sessions SET workspace_id = $2 WHERE workspace_id <> $2 AND id IN (SELECT session_id FROM executions WHERE task_id = ANY($1)) RETURNING id`, tasks, ws)
	if err != nil {
		return err
	}
	for _, q := range []string{`UPDATE artifacts SET workspace_id = $2 WHERE session_id = ANY($1)`, `UPDATE events SET workspace_id = $2 WHERE session_id = ANY($1)`} {
		if _, err := tx.Exec(ctx, q, sessions, ws); err != nil {
			return err
		}
	}
	return nil
}

// claim moves what waits in Inbox and lies in a project folder of the workspace there.
// What a person put into another workspace stays.
func claim(ctx context.Context, tx pgx.Tx, machine, ws uuid.UUID) error {
	repos, err := ids(ctx, tx, `SELECT DISTINCT r.id FROM repositories r JOIN repository_locations l ON l.repository_id = r.id AND l.machine_id = $1
 CROSS JOIN LATERAL amc_place(l.machine_id, l.root) x WHERE r.workspace_id = $3 AND x.workspace_id = $2`, machine, ws, store.Inbox)
	if err != nil {
		return err
	}
	for _, r := range repos {
		if err := moveRepository(ctx, tx, r, ws); err != nil {
			return err
		}
	}
	// The one project there gets the repositories without a project, and what was inferred from them.
	named, err := ids(ctx, tx, `UPDATE repositories r SET project_id = x.project_id FROM repository_locations l CROSS JOIN LATERAL amc_place(l.machine_id, l.root) x
WHERE l.repository_id = r.id AND l.machine_id = $1 AND r.workspace_id = $2 AND r.project_id IS NULL AND x.workspace_id = $2 AND x.project_id IS NOT NULL RETURNING r.id`, machine, ws)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE tasks t SET project_id = r.project_id FROM repositories r WHERE r.id = ANY($1) AND t.repository_id = r.id AND t.project_id IS NULL`, named); err != nil {
		return err
	}
	const placed = ` FROM tasks t CROSS JOIN LATERAL amc_place($1, t.exec_config ->> 'cwd') x
WHERE t.exec_config ->> 'machine_id' = $1::text AND NOT t.assistant AND x.workspace_id = $2`
	tasks, err := ids(ctx, tx, `SELECT t.id`+placed+` AND t.workspace_id = $3`, machine, ws, store.Inbox)
	if err != nil {
		return err
	}
	if err := moveTasks(ctx, tx, tasks, ws); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE tasks o SET project_id = y.project_id FROM (SELECT t.id, x.project_id`+placed+` AND t.workspace_id = $2 AND t.project_id IS NULL AND x.project_id IS NOT NULL) y WHERE o.id = y.id`, machine, ws)
	return err
}

// place finds the workspace and the project of a directory. Both can be nil.
func place(ctx context.Context, q querier, machine *uuid.UUID, dir string) (ws, id *uuid.UUID, err error) {
	if machine == nil || dir == "" {
		return nil, nil, nil
	}
	err = q.QueryRow(ctx, `SELECT workspace_id, project_id FROM amc_place($1, $2)`, machine, path.Clean(dir)).Scan(&ws, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return ws, id, err
}

// work says where a task belongs.
type work struct {
	workspace uuid.UUID
	project   *uuid.UUID
	name      string // of the workspace
	inbox     bool
}

// projectsOf returns the project of a run and the other projects of its workspace. It
// refuses a folder that only another workspace has set up.
func (s *Server) projectsOf(ctx context.Context, q querier, at work, machine uuid.UUID, dir string) (own *project, others []*project, err error) {
	rows, err := q.Query(ctx, `SELECT id, workspace_id, name, description, machine_id, root, rules, knowledge, role_agents, workflow_id, model, subagent_model FROM projects
WHERE workspace_id = $1 AND (machine_id = $2 OR machine_id IS NULL OR id = $3) ORDER BY lower(name)`, at.workspace, machine, at.project)
	if err != nil {
		return nil, nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToAddrOfStructByPos[project])
	if err != nil {
		return nil, nil, err
	}
	deepest, count := 0, 0
	var named *project
	for _, p := range all {
		if at.project != nil && p.ID == *at.project {
			named = p
		}
		if p.Root == nil || !inRoots(dir, []string{*p.Root}) {
			continue
		}
		switch n := len(*p.Root); {
		case n > deepest:
			own, deepest, count = p, n, 1
		case n == deepest:
			own, count = nil, count+1 // several projects work here, so none is meant
		}
	}
	if named != nil {
		own = named
	}
	if count == 0 {
		var project, ws string
		err := q.QueryRow(ctx, `SELECT p.name, w.name FROM projects p JOIN workspaces w ON w.id = p.workspace_id AND w.archived_at IS NULL
WHERE p.workspace_id <> $1 AND p.machine_id = $2 AND starts_with($3 || '/', p.root || '/') ORDER BY length(p.root) DESC, p.name LIMIT 1`, at.workspace, machine, path.Clean(dir)).Scan(&project, &ws)
		if err == nil {
			return nil, nil, invalidField("exec_config.cwd", fmt.Sprintf("This folder belongs to the project %s of the workspace %s. Choose that workspace, or set up the folder in this one", project, ws))
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
	}
	if at.inbox {
		return own, nil, nil // what is not sorted yet has nothing in common
	}
	for _, p := range all {
		if p != own && len(p.Knowledge) > 0 {
			others = append(others, p)
		}
	}
	return own, others, nil
}
