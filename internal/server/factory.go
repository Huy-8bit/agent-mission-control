package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// The factory: roles that agents play and workflows made of stages. queueExecution turns
// them, and the project of the task, into the settings of a run.

const (
	roleDoc     = `to_jsonb(r) - 'position'`
	workflowDoc = `to_jsonb(w) - 'position'`
)

var (
	roleKey   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	agentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	toolName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:*()., /-]{0,199}$`)
	effortKey = regexp.MustCompile(`^[a-z]{0,16}$`)
	modelKey  = regexp.MustCompile(`^(?:@(?:strong|balanced|fast)|[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99})?$`)
)

const maxRoleModels = 50

// Why a change is refused. The preview of the assistant says the same.
const (
	roleKeyTaken      = "Another role has this key"
	workflowNameTaken = "Another workflow has this name"
	roleStays         = "This role is built in or used by a workflow, so it stays."
	workflowStays     = "This workflow is built in, so it stays."
)

type role struct {
	ID           uuid.UUID `json:"id"`
	Key          string    `json:"key"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Instructions string    `json:"instructions"`
	Model        string    `json:"model"`
	Effort       string    `json:"effort"`
	ReadOnly     bool      `json:"read_only"`
	Subagent     bool      `json:"subagent"`
	Tools        []string  `json:"tools"`
	Skills       []string  `json:"skills"`
}

type stage struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	Instructions string `json:"instructions"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Gate         bool   `json:"gate,omitempty"`    // a person approves the result before the next stage
	Verdict      bool   `json:"verdict,omitempty"` // the stage passes only if its agent says so
	Index        int    `json:"index,omitempty"`   // from 1; only in a task
	Total        int    `json:"total,omitempty"`
	// After has the keys of the stages that it waits for. nil: the stage before it.
	After []string `json:"after,omitzero"`
}

func (s *Server) getFactory(w http.ResponseWriter, r *http.Request) error {
	out := map[string]any{}
	for name, q := range map[string]string{
		"roles":     `SELECT ` + roleDoc + ` FROM agent_roles r ORDER BY position, lower(name)`,
		"workflows": `SELECT ` + workflowDoc + ` FROM workflows w ORDER BY position, lower(name)`,
	} {
		l, err := s.list(r.Context(), q)
		if err != nil {
			return err
		}
		out[name] = l
	}
	writeJSON(w, 200, out)
	return nil
}

func short(field, v string, most int, required bool) error {
	if required && strings.TrimSpace(v) == "" {
		return invalidField(field, "This field is required")
	}
	if len(v) > most {
		return invalidField(field, "This text is too long")
	}
	return nil
}

func checkModel(field, model, effort string) error {
	if !modelKey.MatchString(model) {
		return invalidField(field, "This model name is not valid")
	}
	if !effortKey.MatchString(effort) {
		return invalidField("effort", "This effort is not valid")
	}
	return nil
}

// execer is the pool or a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (x *role) check() error {
	if !roleKey.MatchString(x.Key) {
		return invalidField("key", "Use small letters, digits and -, at most 40, starting with a letter")
	}
	if err := errors.Join(short("name", x.Name, 80, true), short("description", x.Description, 1000, true),
		short("instructions", x.Instructions, 50_000, true), checkModel("model", x.Model, x.Effort)); err != nil {
		return err
	}
	x.Tools, x.Skills = orEmpty(x.Tools), orEmpty(x.Skills)
	if len(x.Tools) > 100 || len(x.Skills) > 50 || slices.ContainsFunc(append(slices.Clone(x.Tools), x.Skills...), func(t string) bool { return !toolName.MatchString(t) }) {
		return invalidField("tools", "Use one tool or skill name per line, such as Read or mcp__server__tool")
	}
	x.Name = strings.TrimSpace(x.Name)
	return nil
}

func saveRole(ctx context.Context, q execer, x *role) error {
	_, err := q.Exec(ctx, `INSERT INTO agent_roles (id, key, name, description, instructions, model, effort, read_only, subagent, tools, skills) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (id) DO UPDATE SET key = CASE WHEN agent_roles.builtin THEN agent_roles.key ELSE excluded.key END, name = excluded.name, description = excluded.description,
 instructions = excluded.instructions, model = excluded.model, effort = excluded.effort, read_only = excluded.read_only, subagent = excluded.subagent, tools = excluded.tools, skills = excluded.skills, updated_at = now()`,
		x.ID, x.Key, x.Name, x.Description, x.Instructions, x.Model, x.Effort, x.ReadOnly, x.Subagent, x.Tools, x.Skills)
	return err
}

func (s *Server) putRole(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var x role
	if err := readJSON(r, smallBody, &x); err != nil {
		return err
	}
	x.ID = id
	if err := x.check(); err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error { return saveRole(r.Context(), tx, &x) }); err != nil {
		if isUnique(err) {
			return invalidField("key", roleKeyTaken)
		}
		return err
	}
	s.auditRequest(r, "role.save", "role", id, map[string]any{"key": x.Key})
	s.changed("factory")
	return s.sendOne(w, r, `SELECT `+roleDoc+` FROM agent_roles r WHERE id = $1`, id)
}

func (s *Server) deleteRole(w http.ResponseWriter, r *http.Request) error {
	return s.deleteFactory(w, r, "role", `DELETE FROM agent_roles r WHERE id = $1 AND NOT builtin AND NOT EXISTS (SELECT 1 FROM workflows w, jsonb_array_elements(w.stages) x WHERE x ->> 'role' = r.key)`,
		roleStays)
}

func (s *Server) deleteWorkflow(w http.ResponseWriter, r *http.Request) error {
	return s.deleteFactory(w, r, "workflow", `DELETE FROM workflows WHERE id = $1 AND NOT builtin`, workflowStays)
}

func (s *Server) deleteFactory(w http.ResponseWriter, r *http.Request, kind, q, refused string) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), q, id)
		if err == nil && tag.RowsAffected() == 0 {
			err = conflict("%s", refused)
		}
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, kind+".delete", kind, id, nil)
	s.changed("factory")
	w.WriteHeader(204)
	return nil
}

type workflowInput struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Stages      []stage `json:"stages"`
}

// check needs the roles that exist, by key.
func (x *workflowInput) check(roles map[string]*role) error {
	if err := errors.Join(short("name", x.Name, 80, true), short("description", x.Description, 1000, false)); err != nil {
		return err
	}
	if len(x.Stages) == 0 || len(x.Stages) > 20 {
		return invalidField("stages", "A workflow needs 1 to 20 stages")
	}
	seen := map[string]bool{}
	for i := range x.Stages {
		g := &x.Stages[i]
		g.Index, g.Total = 0, 0
		if !roleKey.MatchString(g.Key) || seen[g.Key] {
			return invalidField("stages", fmt.Sprintf("Stage %d needs a key of its own", i+1))
		}
		for j, k := range g.After {
			if !seen[k] || slices.Contains(g.After[:j], k) {
				return invalidField("stages", fmt.Sprintf("Stage %d can wait only for stages before it", i+1))
			}
		}
		seen[g.Key] = true
		if err := errors.Join(short("stages", g.Name, 80, true), short("stages", g.Instructions, 20_000, false), checkModel("stages", g.Model, g.Effort)); err != nil {
			return err
		}
		if roles[g.Role] == nil {
			return invalidField("stages", fmt.Sprintf("Stage %d needs a role that exists", i+1))
		}
	}
	x.Name = strings.TrimSpace(x.Name)
	return nil
}

func saveWorkflow(ctx context.Context, q execer, id uuid.UUID, x *workflowInput) error {
	_, err := q.Exec(ctx, `INSERT INTO workflows (id, name, description, stages) VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, description = excluded.description, stages = excluded.stages, updated_at = now()`, id, x.Name, x.Description, x.Stages)
	return err
}

func (s *Server) putWorkflow(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var x workflowInput
	if err := readJSON(r, smallBody, &x); err != nil {
		return err
	}
	roles, err := s.roles(r.Context(), s.pool)
	if err != nil {
		return err
	}
	if err := x.check(roles); err != nil {
		return err
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error { return saveWorkflow(r.Context(), tx, id, &x) }); err != nil {
		if isUnique(err) {
			return invalidField("name", workflowNameTaken)
		}
		return err
	}
	s.auditRequest(r, "workflow.save", "workflow", id, map[string]any{"name": x.Name})
	s.changed("factory")
	return s.sendOne(w, r, `SELECT `+workflowDoc+` FROM workflows w WHERE id = $1`, id)
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Server) roles(ctx context.Context, q querier) (map[string]*role, error) {
	rows, err := q.Query(ctx, `SELECT id, key, name, description, instructions, model, effort, read_only, subagent, tools, skills FROM agent_roles ORDER BY position, key`)
	if err != nil {
		return nil, err
	}
	l, err := pgx.CollectRows(rows, pgx.RowToAddrOfStructByPos[role])
	if err != nil {
		return nil, err
	}
	out := map[string]*role{}
	for _, x := range l {
		out[x.Key] = x
	}
	return out, nil
}

// tierOf is the tier of a model of the provider, or empty.
func tierOf(d contracts.Descriptor, id string) string {
	for _, m := range d.Models {
		if m.ID == id {
			return m.Tier
		}
	}
	return ""
}

// modelFor turns a tier into the provider's model. A tier that the provider does not
// have gives its default model.
func modelFor(d contracts.Descriptor, want string) string {
	tier, ok := strings.CutPrefix(want, "@")
	if !ok {
		return want
	}
	for _, m := range d.Models {
		if m.Tier == tier {
			return m.ID
		}
	}
	return ""
}

// foreignModels gives the tier of every model that another provider offers and this one does
// not. A role or a project can name such a model, and the run then takes its own of that tier.
// A name that no provider lists is passed on as it is.
func foreignModels(ctx context.Context, q querier, d contracts.Descriptor) (map[string]string, error) {
	rows, err := q.Query(ctx, `SELECT m ->> 'id', coalesce(m ->> 'tier', '') FROM machine_providers p,
 jsonb_array_elements(CASE jsonb_typeof(p.descriptor -> 'models') WHEN 'array' THEN p.descriptor -> 'models' ELSE '[]' END) m WHERE p.provider <> $1`, d.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var id, tier string
	_, err = pgx.ForEachRow(rows, []any{&id, &tier}, func() error {
		if !slices.ContainsFunc(d.Models, func(m contracts.Model) bool { return m.ID == id }) {
			out[id] = tier
		}
		return nil
	})
	return out, err
}

// modelPicker is modelFor for a choice that may have been made with another provider in mind.
func modelPicker(ctx context.Context, q querier, d contracts.Descriptor) (func(string) string, error) {
	foreign, err := foreignModels(ctx, q, d)
	return func(want string) string {
		if tier, ok := foreign[want]; ok {
			if tier == "" {
				return ""
			}
			want = "@" + tier
		}
		return modelFor(d, want)
	}, err
}

// runModel is the model that a run asks for: the chosen one, else the project's. The main
// agent of a new team plans and judges, so it gets the strong model unless somebody chose.
func runModel(chosen, projects string, newLead bool) string {
	model := first(chosen, projects)
	if newLead {
		model = first(model, "@strong")
	}
	return model
}

func first(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// equip adds the model, the roles, the knowledge and the rules of the project to a run.
func (s *Server) equip(ctx context.Context, tx querier, spec *contracts.ExecSpec, cfg *execConfig, at work, allowed []string, st *stage, res *resumeRequest, d contracts.Descriptor) (told []contextSource, err error) {
	roles, err := s.roles(ctx, tx)
	if err != nil {
		return nil, err
	}
	f, others, err := s.projectsOf(ctx, tx, at, *cfg.MachineID, cfg.Cwd)
	if err != nil {
		return nil, err
	}
	if f == nil {
		f = &project{}
	}
	pickModel, err := modelPicker(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	// Without it the run gets no agent definitions, and the role brings all its instructions.
	defines := unlessDenied(d, contracts.AgentDefinitions)
	var own *role
	model, effort := cfg.Model, cfg.Effort
	if st != nil {
		own = roles[st.Role]
		if own == nil {
			return nil, conflict("The role %s of this stage does not exist any more.", st.Role)
		}
		model, effort = first(st.Model, cfg.RoleModels[own.Key], own.Model, cfg.Model), first(st.Effort, own.Effort, cfg.Effort)
		spec.ReadOnly = own.ReadOnly
		// An agent of the project brings its own instructions.
		if defines {
			spec.Agent = f.RoleAgents[own.Key]
		}
	}
	lead := cfg.Team == teamLead
	model = runModel(model, f.Model, lead && res == nil)
	if res != nil {
		// A conversation keeps the model that it worked with, also none, unless the message names
		// one. An attempt that failed or never started says nothing: its model may be the fault.
		var before string
		err := tx.QueryRow(ctx, `SELECT coalesce(config ->> 'model', '') FROM executions WHERE session_id = $1 AND started_at IS NOT NULL AND status <> 'FAILED' ORDER BY requested_at DESC, attempt DESC LIMIT 1`,
			event.SessionID(cfg.Provider, *cfg.MachineID, res.external)).Scan(&before)
		switch {
		case err == nil:
			model = before
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, err
		case lead: // nothing worked yet, so as for a new run
			model = first(model, "@strong")
		}
		model, effort = first(res.model, model), first(res.effort, effort)
	}
	cfg.Model, cfg.Effort = pickModel(model), effort
	// One model for all workers is the task's choice, else the project's. The provider puts it
	// over every worker, so when the task chose models for single roles, the project's is
	// written into the other roles instead.
	projects := ""
	if !defines {
		cfg.SubagentModel = ""
	} else if cfg.SubagentModel == "" && choosesRoles(cfg.RoleModels, roles, f.RoleAgents) {
		projects = pickModel(f.SubagentModel)
	} else {
		cfg.SubagentModel = pickModel(first(cfg.SubagentModel, f.SubagentModel))
	}
	spec.Model, spec.Effort, spec.SubagentModel = cfg.Model, cfg.Effort, cfg.SubagentModel

	var b strings.Builder
	if own != nil {
		fmt.Fprintf(&b, "# Your role: %s\n\n", own.Name)
		if spec.Agent == "" {
			b.WriteString(own.Instructions + "\n\n")
		} else {
			b.WriteString(own.Description + "\n\n")
		}
	}
	if f.Name != "" || !at.inbox {
		b.WriteString("# Where this work belongs\n\nWorkspace: " + at.name + ".")
		if f.Name != "" {
			b.WriteString(" Project: " + f.Name + ".")
		}
		if d := strings.TrimSpace(f.Description); d != "" {
			b.WriteString("\n\n" + d)
		}
		b.WriteString("\n\nWorkspaces are kept apart. Do not use documents or notes of a project outside this workspace, unless the person names them.\n\n")
	}
	common := &project{}
	if !at.inbox {
		if err := tx.QueryRow(ctx, `SELECT knowledge, rules FROM workspaces WHERE id = $1`, at.workspace).Scan(&common.Knowledge, &common.Rules); err != nil {
			return nil, err
		}
	}
	seen, look := map[string]bool{}, &outline{}
	var before *knowledge // in the present list
	source := func(p *project, k knowledge) {
		at := p.at(k)
		if seen[at] {
			return
		}
		seen[at] = true
		told = append(told, contextSource{Project: p.Name, Path: at, About: k.About, Shared: p != f})
		b.WriteString(heading(before, k) + "- " + at)
		before = &k
		if k.Title != "" {
			b.WriteString(" (" + k.Title + ")")
		}
		if k.About != "" {
			b.WriteString(": " + k.About)
		}
		b.WriteString("\n" + look.about(at))
		// A source of another project must not stop this run, so only sure ones are opened.
		if !inRoots(at, []string{cfg.Cwd}) && look.isDir(at) && !look.gone(at) && (p == f || inRoots(at, allowed) && len(spec.AddDirs) < 50) {
			spec.AddDirs = append(spec.AddDirs, at)
		}
	}
	if pick := cfg.KnowledgeProjects; pick != nil { // the person chose for this task
		others = slices.DeleteFunc(others, func(p *project) bool { return !slices.Contains(*pick, p.ID) })
		if !slices.Contains(*pick, f.ID) {
			f.Knowledge = nil
		}
	}
	var named []string
	for _, p := range append([]*project{common, f}, others...) {
		p.Knowledge = inOrder(p.Knowledge)
		for _, k := range p.Knowledge {
			named = append(named, path.Clean(p.at(k)))
		}
	}
	if look.checks, err = loadChecks(ctx, tx, cfg.MachineID, named); err != nil {
		return nil, err
	}
	if len(common.Knowledge) > 0 {
		b.WriteString("# Knowledge of this workspace\n\nThe owner named these sources for every project of the workspace. Look in them before you conclude or change something. Go by the notes, the index or README and the names of the documents, and open only what the work needs, never everything. Say so if a source is missing.\n\n")
		for _, k := range common.Knowledge {
			source(common, k)
		}
		b.WriteString("\n")
	}
	if slices.ContainsFunc(f.Knowledge, func(k knowledge) bool { return !seen[f.at(k)] }) {
		b.WriteString("# Project knowledge\n\nThe owner of this project named these sources. Look in them before you conclude or change something. Go by the notes, the index or README and the names of the documents, and open only what the work needs, never everything. Say so if a source is missing.\n\n")
		before = nil
		for _, k := range f.Knowledge {
			source(f, k)
		}
		b.WriteString("\n")
	}
	head := false
	for _, p := range others {
		if !slices.ContainsFunc(p.Knowledge, func(k knowledge) bool { return !seen[p.at(k)] }) {
			continue
		}
		if !head {
			head = true
			b.WriteString("# Knowledge shared in this workspace\n\nThese sources belong to the other projects of the workspace. Use them when the work touches such a project, instead of finding it out again.\n\n")
		}
		b.WriteString("## " + p.Name + "\n\n")
		if d := strings.TrimSpace(p.Description); d != "" {
			b.WriteString(d + "\n\n")
		}
		before = nil
		for _, k := range p.Knowledge {
			source(p, k)
		}
		b.WriteString("\n")
	}
	if spec.Knowledge = searchable(told, d); len(spec.Knowledge) > 0 {
		b.WriteString(knowledgeTools)
	}
	if r := strings.TrimSpace(common.Rules); r != "" {
		b.WriteString("# Rules of this workspace\n\n" + r + "\n\n")
	}
	if strings.TrimSpace(f.Rules) != "" {
		b.WriteString("# Rules of this project\n\n" + strings.TrimSpace(f.Rules) + "\n\n")
	}
	cfg.Workers = nil
	var team strings.Builder
	for _, x := range sorted(roles) {
		if !x.Subagent || !defines {
			continue
		}
		name := x.Key
		pick := first(projects, pickModel(x.Model))
		if m := cfg.RoleModels[x.Key]; m != "" {
			pick = pickModel(m)
		}
		w := crewWorker{Key: x.Key, Name: x.Name, Model: pick, Effort: x.Effort, ReadOnly: x.ReadOnly}
		if a := f.RoleAgents[x.Key]; a != "" {
			name = a                            // the provider finds it in the project
			w = crewWorker{Key: x.Key, Name: a} // its model and limits are the project's own
		} else {
			spec.Agents = append(spec.Agents, contracts.AgentDef{Key: x.Key, Description: x.Description, Prompt: x.Instructions, Model: w.Model, Effort: x.Effort, ReadOnly: x.ReadOnly, Tools: x.Tools, Skills: x.Skills})
		}
		w.Model = first(cfg.SubagentModel, w.Model) // one model for every worker
		if lead {
			cfg.Workers = append(cfg.Workers, w)
		}
		model := "no model of its own"
		if w.Model != "" {
			model = "model: " + w.Model
			if t := tierOf(d, w.Model); t != "" {
				model += ", " + t
			}
		} else if f.RoleAgents[x.Key] != "" {
			model = "the project's own agent"
		}
		fmt.Fprintf(&team, "- %s: %s [%s]\n", name, x.Description, model)
	}
	if defines {
		b.WriteString(workers(cfg.Team, res != nil, team.String()))
	}
	if s.cfg.Telegram.Token != "" && !spec.ReadOnly && unlessDenied(d, contracts.RunCallbacks) {
		b.WriteString("\n# Pictures for the person\n\nThe person can be away from this machine and read Telegram on a phone. When they ask to see something, make a PNG or JPEG in the working folder or in /tmp and run: amc send-image --caption=\"one short line\" <file>. They are asked with a button before it goes out, so do not wait for it. Never put secrets into a picture.\n")
	}
	spec.Instructions = strings.TrimSpace(b.String())
	return told, nil
}

// choosesRoles says whether a choice of the task reaches a worker that this run defines.
// An agent of the project is not defined by the run, so a choice for its role does nothing.
func choosesRoles(chosen map[string]string, roles map[string]*role, projects map[string]string) bool {
	for k := range chosen {
		if x := roles[k]; x != nil && x.Subagent && projects[k] == "" {
			return true
		}
	}
	return false
}

// contextSource is a source that a run was told about. The agent decides what it reads.
type contextSource struct {
	Project string `json:"project"` // empty: of the workspace
	Path    string `json:"path"`
	About   string `json:"about,omitempty"`
	Shared  bool   `json:"shared"`
}

func sorted(m map[string]*role) []*role {
	out := []*role{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[k])
	}
	return out
}

// --- looking into a folder ---

// scans holds open questions about folders. Like the folder chooser, they live in memory.
type scans struct {
	mu sync.Mutex
	m  map[uuid.UUID]*folderScan
}

type folderScan struct {
	machine   uuid.UUID
	directory string
	sent      bool
	done      chan scanned
}

type scanned struct {
	directory, reason string
	result            json.RawMessage
}

func (p *scans) open(machine uuid.UUID, dir string) (uuid.UUID, *folderScan) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, x := uuid.New(), &folderScan{machine: machine, directory: dir, done: make(chan scanned, 1)}
	if p.m == nil {
		p.m = map[uuid.UUID]*folderScan{}
	}
	p.m[id] = x
	return id, x
}

func (p *scans) close(id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, id)
}

func (p *scans) take(machine uuid.UUID) (out []map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, x := range p.m {
		if x.machine == machine && !x.sent {
			x.sent = true
			out = append(out, map[string]any{"id": id, "type": "scan_directory", "directory": x.directory})
		}
	}
	return out
}

func (p *scans) answer(machine, id uuid.UUID, a scanned) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[id]
	if x == nil || x.machine != machine {
		return false
	}
	select {
	case x.done <- a:
	default:
	}
	return true
}

// scanDirectory asks the machine for the names of documents and agents in a folder.
func (s *Server) scanDirectory(w http.ResponseWriter, r *http.Request) error {
	machine, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Directory string `json:"directory"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if !isAbs(in.Directory) {
		return invalidField("directory", "The directory must be an absolute path")
	}
	var online bool
	if err := s.pool.QueryRow(r.Context(), `SELECT amc_machine_connected(last_seen_at) FROM machines WHERE id = $1`, machine).Scan(&online); err != nil {
		return err
	}
	if !online {
		return conflict("The machine is offline.")
	}
	id, x := s.scans.open(machine, in.Directory)
	defer s.scans.close(id)
	s.hub.Wake("commands")
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	select {
	case a := <-x.done:
		if len(a.result) == 0 {
			return conflict("The machine cannot look into this folder: %s", a.reason)
		}
		if _, err := s.pool.Exec(r.Context(), `UPDATE projects SET scan = $3, scanned_at = now() WHERE machine_id = $1 AND root = $2`, machine, a.directory, a.result); err != nil {
			return err
		}
		s.changed("projects")
		writeJSON(w, 200, map[string]any{"directory": a.directory, "scan": a.result})
		return nil
	case <-deadline.C:
		return conflict("The machine did not answer. Is its collector up to date?")
	case <-r.Context().Done():
		return r.Context().Err()
	case <-s.closing.Done():
		return conflict("The server is stopping.")
	}
}
