package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The assistant reads and changes workflows, roles and settings.

const (
	forNewTasks    = "It counts for new tasks. Tasks that exist keep the stages that they were made with."
	forNewRuns     = "It counts for runs that are started from now on. A run that works or waits keeps what it was started with."
	keepStages     = "Tasks that exist keep the stages that they were made with."
	losesDefault   = "The projects that use it lose their default workflow."
	stagesLoseRole = "Tasks that still have a stage with this role could not start that stage any more."
	mayEditFiles   = "Agents with this role could then edit files."
	onlyFirstUsers = "It is used in more places than are listed here."
	waitsAreStored = "For some stages only the way in which their waiting is written down changes, not what they wait for now."
	deletesEvents  = "Events, steps, file changes and notifications that are older are deleted for good."
	deletesRaw     = "Raw data of the providers that is older is deleted for good."
	deletesFiles   = "Files that are older and that nothing uses are deleted for good."
	noSuchWorkflow = "This workflow does not exist"
	noSuchRole     = "This role does not exist"
	usersShown     = 50
)

// --- workflows ---

// workflowState is a stored workflow. Its version covers all of it.
type workflowState struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Stages      []stage   `json:"stages"`
	Builtin     bool      `json:"builtin"`
}

func readWorkflow(ctx context.Context, q querier, where string, arg any) (*workflowState, error) {
	rows, err := q.Query(ctx, `SELECT id, name, description, stages, builtin FROM workflows WHERE `+where, arg)
	if err != nil {
		return nil, err
	}
	w, err := pgx.CollectOneRow(rows, pgx.RowToAddrOfStructByPos[workflowState])
	return w, refError(err, "workflow_id", noSuchWorkflow)
}

const usesWorkflow = `SELECT 'project', id, name FROM projects WHERE workflow_id = $1 ORDER BY lower(name), id LIMIT $2`

func (x *assist) workflowUsers(p *proposal, id uuid.UUID) error {
	return x.most(p, x.users(p, usesWorkflow, id, usersShown+1))
}

// most says so if not everything that uses a thing fits into the list.
func (x *assist) most(p *proposal, err error) error {
	if len(p.UsedBy) > usersShown {
		p.UsedBy = p.UsedBy[:usersShown]
		p.note(onlyFirstUsers)
	}
	return err
}

func (x *assist) getWorkflow() (any, error) {
	var in struct {
		ID   *uuid.UUID `json:"workflow_id"`
		Name string     `json:"name"`
	}
	if err := x.readArgs("get_workflow"); err != nil {
		return nil, err
	}
	if err := x.input(&in); err != nil {
		return nil, err
	}
	if (in.ID == nil) == (in.Name == "") {
		return nil, badRequest("Give workflow_id or name.")
	}
	where, arg := `id = $1`, any(in.ID)
	if in.ID == nil {
		where, arg = `lower(name) = lower($1) ORDER BY name <> $1, id LIMIT 1`, in.Name
	}
	w, err := readWorkflow(x.ctx, x.s.pool, where, arg)
	if err != nil {
		return nil, err
	}
	var p proposal
	if err := x.workflowUsers(&p, w.ID); err != nil {
		return nil, err
	}
	return workflowAnswer(w, p.UsedBy), nil
}

func workflowAnswer(w *workflowState, used []changeUser) map[string]any {
	waits, stages := waitsOf(w.Stages), []map[string]any{}
	for i, g := range w.Stages {
		stages = append(stages, map[string]any{"position": i + 1, "key": g.Key, "name": g.Name, "role": g.Role, "instructions": g.Instructions, "model": g.Model, "effort": g.Effort,
			"gate": g.Gate, "verdict": g.Verdict, "after": g.After, "waits_for": waits[i]})
	}
	return map[string]any{"id": w.ID, "name": w.Name, "description": w.Description, "builtin": w.Builtin, "stages": stages, "used_by": used, "version": versionOf(w), "page": "/workflows"}
}

// waitsOf returns the keys of the stages for which each stage waits. Without a list of its own
// it is the one before it, as in addStages.
func waitsOf(l []stage) [][]string {
	out := make([][]string, len(l))
	for i, g := range l {
		switch {
		case g.After != nil:
			out[i] = slices.Clone(g.After)
		case i > 0:
			out[i] = []string{l[i-1].Key}
		default:
			out[i] = []string{}
		}
	}
	return out
}

// stageField is one fact of a stage. The keys in waits become names, which a person knows.
type stageField struct {
	name  string
	value any
	usual bool // not worth a line for a stage that is new or goes away
}

func stageFields(g stage, waits []string, names map[string]string, position int) []stageField {
	for i, k := range waits {
		waits[i] = first(names[k], k)
	}
	return []stageField{{"name", g.Name, false}, {"role", g.Role, false}, {"instructions", g.Instructions, g.Instructions == ""}, {"model", g.Model, g.Model == ""}, {"effort", g.Effort, g.Effort == ""},
		{"gate", g.Gate, !g.Gate}, {"verdict", g.Verdict, !g.Verdict}, {"waits_for", waits, false}, {"position", position, false}}
}

// stageRows compares two lists of stages. moved has the keys of those that were moved: the
// position of the others changes only because of them.
func (p *proposal) stageRows(old, now []stage, moved map[string]bool) {
	names, count := map[string]string{}, map[string]int{}
	at := func(l []stage, key string) int {
		return slices.IndexFunc(l, func(g stage) bool { return g.Key == key })
	}
	// A stage that is there before and after goes by the name that the person knows.
	label := func(g stage) string {
		if i := at(old, g.Key); i >= 0 {
			return old[i].Name
		}
		return g.Name
	}
	for _, g := range slices.Concat(now, old) {
		if _, known := names[g.Key]; !known {
			names[g.Key] = label(g)
			count[label(g)]++
		}
	}
	for k, n := range names {
		if count[n] > 1 {
			names[k] = n + " (" + k + ")"
		}
	}
	waitsOld, waitsNow := waitsOf(old), waitsOf(now)
	for i, g := range now {
		group := names[g.Key]
		fields := stageFields(g, waitsNow[i], names, i+1)
		j := at(old, g.Key)
		if j < 0 {
			for _, f := range fields {
				if !f.usual {
					p.row(&group, f.name, nil, f.value)
				}
			}
			continue
		}
		for n, f := range stageFields(old[j], waitsOld[j], names, j+1) {
			if f.name == "waits_for" && sameKeys(f.value.([]string), fields[n].value.([]string)) || f.name == "position" && !moved[g.Key] {
				continue
			}
			p.row(&group, f.name, f.value, fields[n].value)
		}
	}
	for j, g := range old {
		if at(now, g.Key) >= 0 {
			continue
		}
		group := names[g.Key]
		for _, f := range stageFields(g, waitsOld[j], names, j+1) {
			if !f.usual {
				p.row(&group, f.name, f.value, nil)
			}
		}
	}
}

func sameKeys(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// checkWorkflow applies the rules of the web app to a workflow that would be written. was is the
// name that it has now.
func (x *assist) checkWorkflow(in *workflowInput, id uuid.UUID, was string) error {
	roles, err := x.s.roles(x.ctx, x.s.pool)
	if err != nil {
		return err
	}
	if err := in.check(roles); err != nil || in.Name == was {
		return err
	}
	return x.free(`SELECT EXISTS (SELECT 1 FROM workflows WHERE lower(name) = lower($1) AND id <> $2)`, in.Name, id, "name", workflowNameTaken)
}

func (x *assist) free(sql, name string, id uuid.UUID, field, why string) error {
	var taken bool
	err := x.s.pool.QueryRow(x.ctx, sql, name, id).Scan(&taken)
	if err == nil && taken {
		return invalidField(field, why)
	}
	return err
}

// putWorkflow is the rest of a proposal that writes a workflow.
func (x *assist) putWorkflow(p *proposal, id uuid.UUID, in workflowInput) {
	p.do = func(ctx context.Context) (any, error) {
		var w workflowState
		if err := x.s.act(ctx, x.s.putWorkflow, "PUT", id, in, &w); err != nil {
			return nil, err
		}
		return map[string]any{"id": w.ID, "name": w.Name, "version": versionOf(w), "page": "/workflows"}, nil
	}
}

// holdWorkflow keeps a workflow as the assistant read it until the end of the transaction.
func (x *assist) holdWorkflow(p *proposal, id uuid.UUID, v string) {
	p.lock = func(tx pgx.Tx) error {
		// First the table, as an import of a profile does. Otherwise each could wait for the other.
		if _, err := tx.Exec(x.ctx, `LOCK TABLE workflows IN ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		w, err := readWorkflow(x.ctx, tx, `id = $1 FOR UPDATE`, id)
		if err != nil {
			return err
		}
		return sameVersion(v, w)
	}
}

func (x *assist) planCreateWorkflow(p *proposal) error {
	var in workflowInput
	if err := x.input(&in); err != nil {
		return err
	}
	p.Target.Name = strings.TrimSpace(in.Name)
	return x.newWorkflow(p, in)
}

func (x *assist) newWorkflow(p *proposal, in workflowInput) error {
	id := uuid.New()
	if err := x.checkWorkflow(&in, id, ""); err != nil {
		return err
	}
	p.row(nil, "name", nil, in.Name)
	if in.Description != "" {
		p.row(nil, "description", nil, in.Description)
	}
	p.stageRows(nil, in.Stages, nil)
	x.putWorkflow(p, id, in)
	return nil
}

func (x *assist) planCopyWorkflow(p *proposal) error {
	var in struct {
		ID          uuid.UUID `json:"workflow_id"`
		Version     string    `json:"version"`
		Name        string    `json:"name"`
		Description *string   `json:"description"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	p.Target.Name = strings.TrimSpace(in.Name)
	w, err := readWorkflow(x.ctx, x.s.pool, `id = $1`, in.ID)
	if err != nil {
		return err
	}
	if err := sameVersion(in.Version, w); err != nil {
		return err
	}
	x.holdWorkflow(p, in.ID, in.Version)
	if in.Description == nil {
		in.Description = &w.Description
	}
	return x.newWorkflow(p, workflowInput{Name: in.Name, Description: *in.Description, Stages: w.Stages})
}

// stageChange is one entry of changes in update_workflow.
type stageChange struct {
	Op           string          `json:"op"`
	Key          string          `json:"key"`
	Name         *string         `json:"name"`
	Role         *string         `json:"role"`
	Instructions *string         `json:"instructions"`
	Model        *string         `json:"model"`
	Effort       *string         `json:"effort"`
	Gate         *bool           `json:"gate"`
	Verdict      *bool           `json:"verdict"`
	After        json.RawMessage `json:"after"` // nil: not given; null: the stage before it
	PlaceBefore  *string         `json:"place_before"`
	PlaceAfter   *string         `json:"place_after"`
}

func (c *stageChange) places() bool { return c.PlaceBefore != nil || c.PlaceAfter != nil }

// fields says whether anything but the position and the waiting is given.
func (c *stageChange) fields() bool {
	return c.Name != nil || c.Role != nil || c.Instructions != nil || c.Model != nil || c.Effort != nil || c.Gate != nil || c.Verdict != nil
}

func (c *stageChange) apply(g *stage) error {
	for _, v := range []struct{ to, from *string }{{&g.Name, c.Name}, {&g.Role, c.Role}, {&g.Instructions, c.Instructions}, {&g.Model, c.Model}, {&g.Effort, c.Effort}} {
		if v.from != nil {
			*v.to = *v.from
		}
	}
	if c.Gate != nil {
		g.Gate = *c.Gate
	}
	if c.Verdict != nil {
		g.Verdict = *c.Verdict
	}
	if c.After != nil {
		g.After = nil
		if err := json.Unmarshal(c.After, &g.After); err != nil {
			return badRequest("The arguments are not valid.")
		}
	}
	return nil
}

// The refusals of changes of stages. %s are keys of stages, as the person or the assistant wrote them.
const (
	noStage       = "There is no stage with the key %s."
	stageExists   = "There is a stage with the key %s already. Choose another key, or use update."
	stageGone     = "The stage %s was removed in the same call. Use update to change a stage."
	addNeeds      = "The new stage %s needs a name and a role."
	updateNeeds   = "Say what should change in the stage %s. To give it another position, use move."
	removeOnly    = "To remove the stage %s, give nothing but its key."
	moveNeeds     = "To move the stage %s, give place_before or place_after, and nothing else but after."
	onePlace      = "Give the stage %s one position: place_before or place_after."
	ownPlace      = "The stage %s cannot be placed next to itself."
	waitsForGone  = "The stage %s waits for %s, which would be removed. Say in the same call what it waits for then: update it with after."
	waitsForLater = "The stage %s waits for %s, which would not stand before it any more. Say in the same call what it waits for then, or choose another position."
	waitsUnknown  = "The stage %s cannot wait for %s: there is no such stage."
	waitsUnclear  = "This would also change what the stage %s waits for, from %s to %s. Say in the same call what it waits for: update it with after, or with null for the stage before it."
)

// changeStages applies the changes in their order. told has the stages whose waiting was named,
// moved those that got another position.
func changeStages(old []stage, changes []stageChange) (now []stage, moved map[string]bool, err error) {
	now = slices.Clone(old)
	for i := range now {
		now[i].After = slices.Clone(now[i].After)
	}
	told, removed := map[string]bool{}, map[string]bool{}
	moved = map[string]bool{}
	at := func(key string) int {
		return slices.IndexFunc(now, func(g stage) bool { return g.Key == key })
	}
	place := func(c *stageChange, g stage) error {
		if c.PlaceBefore != nil && c.PlaceAfter != nil {
			return badRequest(onePlace, c.Key)
		}
		if !c.places() {
			now = append(now, g)
			return nil
		}
		key, behind := deref(c.PlaceBefore), 0
		if c.PlaceAfter != nil {
			key, behind = *c.PlaceAfter, 1
		}
		i := at(key)
		switch {
		case key == c.Key:
			return badRequest(ownPlace, c.Key)
		case i < 0:
			return badRequest(noStage, key)
		}
		now = slices.Insert(now, i+behind, g)
		return nil
	}
	for i := range changes {
		c := &changes[i]
		n := at(c.Key)
		if c.Op == "add" {
			switch {
			case removed[c.Key]:
				return nil, nil, badRequest(stageGone, c.Key)
			case n >= 0:
				return nil, nil, badRequest(stageExists, c.Key)
			case c.Name == nil || c.Role == nil:
				return nil, nil, badRequest(addNeeds, c.Key)
			}
			g := stage{Key: c.Key}
			if err := errors.Join(c.apply(&g), place(c, g)); err != nil {
				return nil, nil, err
			}
			continue
		}
		if n < 0 {
			if removed[c.Key] {
				return nil, nil, badRequest(stageGone, c.Key)
			}
			return nil, nil, badRequest(noStage, c.Key)
		}
		told[c.Key] = told[c.Key] || c.After != nil
		switch c.Op {
		case "update":
			if c.places() || !c.fields() && c.After == nil {
				return nil, nil, badRequest(updateNeeds, c.Key)
			}
			if err := c.apply(&now[n]); err != nil {
				return nil, nil, err
			}
		case "remove":
			if c.places() || c.fields() || c.After != nil {
				return nil, nil, badRequest(removeOnly, c.Key)
			}
			now, removed[c.Key] = slices.Delete(now, n, n+1), true
		case "move":
			if !c.places() || c.fields() {
				return nil, nil, badRequest(moveNeeds, c.Key)
			}
			g := now[n]
			if err := c.apply(&g); err != nil {
				return nil, nil, err
			}
			now, moved[c.Key] = slices.Delete(now, n, n+1), true
			if err := place(c, g); err != nil {
				return nil, nil, err
			}
		}
	}
	return now, moved, checkWaits(old, now, told, removed)
}

// checkWaits refuses a change that would let a stage wait for something else without anybody
// having said so. In a plain row of stages, one after the other, there is only one way to
// understand an added, removed or moved stage. Everywhere else it has to be said.
func checkWaits(old, now []stage, told, removed map[string]bool) error {
	before := map[string]bool{}
	for _, g := range now {
		for _, k := range g.After {
			switch {
			case before[k]:
			case removed[k]:
				return badRequest(waitsForGone, g.Key, k)
			case slices.ContainsFunc(now, func(o stage) bool { return o.Key == k }):
				return badRequest(waitsForLater, g.Key, k)
			default:
				return badRequest(waitsUnknown, g.Key, k)
			}
		}
		before[g.Key] = true
	}
	if inRow(old) && inRow(now) {
		return nil
	}
	was := map[string][]string{}
	for i, w := range waitsOf(old) {
		was[old[i].Key] = w
	}
	// Whoever waited for a removed stage then waits for what that one waited for.
	var expand func(keys []string) []string
	expand = func(keys []string) (out []string) {
		for _, k := range keys {
			next := []string{k}
			if removed[k] {
				next = expand(was[k])
			}
			for _, n := range next {
				if !slices.Contains(out, n) {
					out = append(out, n)
				}
			}
		}
		return out
	}
	names := func(l []string) string { return first(strings.Join(l, ", "), "nobody") }
	for i, w := range waitsOf(now) {
		key := now[i].Key
		if o, there := was[key]; there && !told[key] && !sameKeys(expand(o), w) {
			return badRequest(waitsUnclear, key, names(o), names(w))
		}
	}
	return nil
}

// inRow says whether every stage waits for just the one before it.
func inRow(l []stage) bool {
	for i, w := range waitsOf(l) {
		if i == 0 && len(w) > 0 || i > 0 && (len(w) != 1 || w[0] != l[i-1].Key) {
			return false
		}
	}
	return true
}

func (x *assist) planUpdateWorkflow(p *proposal) error {
	var in struct {
		ID          uuid.UUID     `json:"workflow_id"`
		Version     string        `json:"version"`
		Name        *string       `json:"name"`
		Description *string       `json:"description"`
		Changes     []stageChange `json:"changes"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	w, err := readWorkflow(x.ctx, x.s.pool, `id = $1`, in.ID)
	if err != nil {
		return err
	}
	p.aim(w.ID, w.Name)
	if err := x.workflowUsers(p, w.ID); err != nil {
		return err
	}
	if err := sameVersion(in.Version, w); err != nil {
		return err
	}
	x.holdWorkflow(p, in.ID, in.Version)
	stages, moved, err := changeStages(w.Stages, in.Changes)
	if err != nil {
		return err
	}
	to := workflowInput{Name: w.Name, Description: w.Description, Stages: stages}
	if in.Name != nil {
		to.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		to.Description = *in.Description
	}
	p.row(nil, "name", w.Name, to.Name)
	p.row(nil, "description", w.Description, to.Description)
	p.stageRows(w.Stages, to.Stages, moved)
	if err := x.checkWorkflow(&to, w.ID, w.Name); err != nil {
		return err
	}
	after := *w
	after.Name, after.Description, after.Stages = to.Name, to.Description, to.Stages
	if versionOf(after) == versionOf(w) {
		return badRequest(nothingToDo)
	}
	if rewritten(w.Stages, to.Stages) {
		p.note(waitsAreStored)
	}
	p.note(forNewTasks)
	x.putWorkflow(p, w.ID, to)
	return nil
}

// rewritten says whether a stage has another entry for its waiting that means the same now.
func rewritten(old, now []stage) bool {
	a, b := waitsOf(old), waitsOf(now)
	for i, g := range now {
		if j := slices.IndexFunc(old, func(o stage) bool { return o.Key == g.Key }); j >= 0 && sameKeys(a[j], b[i]) &&
			((old[j].After == nil) != (g.After == nil) || !slices.Equal(old[j].After, g.After)) {
			return true
		}
	}
	return false
}

func (x *assist) planDeleteWorkflow(p *proposal) error {
	var in struct {
		ID      uuid.UUID `json:"workflow_id"`
		Version string    `json:"version"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	w, err := readWorkflow(x.ctx, x.s.pool, `id = $1`, in.ID)
	if err != nil {
		return err
	}
	p.aim(w.ID, w.Name)
	if err := x.workflowUsers(p, w.ID); err != nil {
		return err
	}
	if w.Builtin {
		return conflict(workflowStays)
	}
	if err := sameVersion(in.Version, w); err != nil {
		return err
	}
	x.holdWorkflow(p, in.ID, in.Version)
	p.row(nil, "name", w.Name, nil)
	if w.Description != "" {
		p.row(nil, "description", w.Description, nil)
	}
	p.stageRows(w.Stages, nil, nil)
	if len(p.UsedBy) > 0 {
		p.note(losesDefault)
	}
	p.note(keepStages)
	p.do = func(ctx context.Context) (any, error) {
		return map[string]any{"deleted": w.ID, "name": w.Name}, x.s.act(ctx, x.s.deleteWorkflow, "DELETE", w.ID, nil, nil)
	}
	return nil
}

// --- roles ---

type roleState struct {
	role
	Builtin bool `json:"builtin"`
}

func readRole(ctx context.Context, q querier, where string, arg any) (*roleState, error) {
	r := &roleState{}
	err := q.QueryRow(ctx, `SELECT id, key, name, description, instructions, model, effort, read_only, subagent, tools, skills, builtin FROM agent_roles WHERE `+where, arg).
		Scan(&r.ID, &r.Key, &r.Name, &r.Description, &r.Instructions, &r.Model, &r.Effort, &r.ReadOnly, &r.Subagent, &r.Tools, &r.Skills, &r.Builtin)
	if err != nil {
		return nil, refError(err, "role_id", noSuchRole)
	}
	r.Tools, r.Skills = orEmpty(r.Tools), orEmpty(r.Skills)
	return r, nil
}

// roleUsers lists workflows with a stage of this role, projects that give it an agent of their
// own, and tasks that still have such a stage to do.
func (x *assist) roleUsers(p *proposal, key string) error {
	return x.most(p, x.users(p, `SELECT type, id, name FROM (
 SELECT 1 AS o, 'workflow' AS type, w.id, w.name FROM workflows w WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(w.stages) g WHERE g ->> 'role' = $1)
 UNION ALL SELECT 2, 'project', id, name FROM projects WHERE role_agents ? $1
 UNION ALL SELECT 3, 'task', t.id, t.title FROM tasks t WHERE t.merged_into IS NULL AND EXISTS (SELECT 1 FROM tasks c WHERE c.parent_task_id = t.id AND c.stage ->> 'role' = $1 AND c.status NOT IN ('COMPLETED', 'CANCELLED'))
) u ORDER BY o, lower(name), id LIMIT $2`, key, usersShown+1))
}

func (x *assist) getRole() (any, error) {
	var in struct {
		ID  *uuid.UUID `json:"role_id"`
		Key string     `json:"key"`
	}
	if err := x.readArgs("get_role"); err != nil {
		return nil, err
	}
	if err := x.input(&in); err != nil {
		return nil, err
	}
	if (in.ID == nil) == (in.Key == "") {
		return nil, badRequest("Give role_id or key.")
	}
	where, arg := `id = $1`, any(in.ID)
	if in.ID == nil {
		where, arg = `key = $1`, in.Key
	}
	r, err := readRole(x.ctx, x.s.pool, where, arg)
	if err != nil {
		return nil, err
	}
	var p proposal
	if err := x.roleUsers(&p, r.Key); err != nil {
		return nil, err
	}
	return struct {
		*roleState
		UsedBy  []changeUser `json:"used_by"`
		Version string       `json:"version"`
		Page    string       `json:"page"`
	}{r, p.UsedBy, versionOf(r), "/library"}, nil
}

func roleFields(r *role) []stageField {
	return []stageField{{"key", r.Key, false}, {"name", r.Name, false}, {"description", r.Description, false}, {"instructions", r.Instructions, false}, {"model", r.Model, r.Model == ""}, {"effort", r.Effort, r.Effort == ""},
		{"read_only", r.ReadOnly, false}, {"subagent", r.Subagent, false}, {"tools", r.Tools, len(r.Tools) == 0}, {"skills", r.Skills, len(r.Skills) == 0}}
}

func (x *assist) holdRole(p *proposal, id uuid.UUID, v string) {
	p.lock = func(tx pgx.Tx) error {
		if _, err := tx.Exec(x.ctx, `LOCK TABLE agent_roles IN ROW EXCLUSIVE MODE`); err != nil { // as in holdWorkflow
			return err
		}
		r, err := readRole(x.ctx, tx, `id = $1 FOR UPDATE`, id)
		if err != nil {
			return err
		}
		return sameVersion(v, r)
	}
}

func (x *assist) putRole(p *proposal, r role) {
	p.do = func(ctx context.Context) (any, error) {
		var out roleState
		if err := x.s.act(ctx, x.s.putRole, "PUT", r.ID, r, &out); err != nil {
			return nil, err
		}
		return map[string]any{"id": out.ID, "key": out.Key, "name": out.Name, "version": versionOf(&out), "page": "/library"}, nil
	}
}

func (x *assist) planCreateRole(p *proposal) error {
	r := role{Subagent: true} // as in the web app
	if err := x.input(&r); err != nil {
		return err
	}
	r.ID = uuid.New()
	p.Target.Name = strings.TrimSpace(r.Name)
	if err := r.check(); err != nil {
		return err
	}
	if err := x.free(`SELECT EXISTS (SELECT 1 FROM agent_roles WHERE key = $1 AND id <> $2)`, r.Key, r.ID, "key", roleKeyTaken); err != nil {
		return err
	}
	for _, f := range roleFields(&r) {
		if !f.usual {
			p.row(nil, f.name, nil, f.value)
		}
	}
	x.putRole(p, r)
	return nil
}

func (x *assist) planUpdateRole(p *proposal) error {
	var in struct {
		ID           uuid.UUID `json:"role_id"`
		Version      string    `json:"version"`
		Name         *string   `json:"name"`
		Description  *string   `json:"description"`
		Instructions *string   `json:"instructions"`
		Model        *string   `json:"model"`
		Effort       *string   `json:"effort"`
		ReadOnly     *bool     `json:"read_only"`
		Subagent     *bool     `json:"subagent"`
		Tools        *[]string `json:"tools"`
		Skills       *[]string `json:"skills"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	old, err := readRole(x.ctx, x.s.pool, `id = $1`, in.ID)
	if err != nil {
		return err
	}
	p.aim(old.ID, old.Name)
	if err := x.roleUsers(p, old.Key); err != nil {
		return err
	}
	if err := sameVersion(in.Version, old); err != nil {
		return err
	}
	x.holdRole(p, in.ID, in.Version)
	now := old.role
	set(&now.Name, in.Name)
	set(&now.Description, in.Description)
	set(&now.Instructions, in.Instructions)
	set(&now.Model, in.Model)
	set(&now.Effort, in.Effort)
	set(&now.ReadOnly, in.ReadOnly)
	set(&now.Subagent, in.Subagent)
	set(&now.Tools, in.Tools)
	set(&now.Skills, in.Skills)
	failed := now.check() // it also trims the name
	after := roleFields(&now)
	for i, f := range roleFields(&old.role) {
		p.row(nil, f.name, f.value, after[i].value)
	}
	if failed != nil {
		return failed
	}
	if len(p.Rows) == 0 {
		return badRequest(nothingToDo)
	}
	if old.ReadOnly && !now.ReadOnly {
		p.note(mayEditFiles)
	}
	p.note(forNewRuns)
	x.putRole(p, now)
	return nil
}

func set[T any](to, from *T) {
	if from != nil {
		*to = *from
	}
}

func (x *assist) planDeleteRole(p *proposal) error {
	var in struct {
		ID      uuid.UUID `json:"role_id"`
		Version string    `json:"version"`
	}
	if err := x.input(&in); err != nil {
		return err
	}
	r, err := readRole(x.ctx, x.s.pool, `id = $1`, in.ID)
	if err != nil {
		return err
	}
	p.aim(r.ID, r.Name)
	if err := x.roleUsers(p, r.Key); err != nil {
		return err
	}
	uses := func(what string) bool {
		return slices.ContainsFunc(p.UsedBy, func(u changeUser) bool { return u.Type == what })
	}
	if r.Builtin || uses("workflow") {
		return conflict(roleStays)
	}
	if err := sameVersion(in.Version, r); err != nil {
		return err
	}
	x.holdRole(p, in.ID, in.Version)
	for _, f := range roleFields(&r.role) {
		if !f.usual {
			p.row(nil, f.name, f.value, nil)
		}
	}
	if uses("task") {
		p.note(stagesLoseRole)
	}
	p.do = func(ctx context.Context) (any, error) {
		return map[string]any{"deleted": r.ID, "name": r.Name}, x.s.act(ctx, x.s.deleteRole, "DELETE", r.ID, nil, nil)
	}
	return nil
}

// --- settings ---

func (x *assist) getSettings() (any, error) {
	if err := x.readArgs("get_settings"); err != nil {
		return nil, err
	}
	v, err := readSettings(x.ctx, x.s.pool)
	if err != nil {
		return nil, err
	}
	return struct {
		Settings
		Version string `json:"version"`
		Page    string `json:"page"`
	}{v, versionOf(v), "/settings"}, nil
}

func (x *assist) planUpdateSettings(p *proposal) error {
	old, err := readSettings(x.ctx, x.s.pool)
	if err != nil {
		return err
	}
	now := old
	now.Notify = maps.Clone(old.Notify)
	v, _ := x.args["version"].(string)
	p.Target.Name = "Settings"
	if err := sameVersion(v, old); err != nil {
		return err
	}
	if err := x.input(&now); err != nil { // a field or a switch that is not given stays
		return err
	}
	now.DataThroughPlugins = old.DataThroughPlugins // only the person changes it, on the page
	failed := now.check()
	for _, f := range []struct {
		name     string
		old, now int
	}{{"retention_days", old.RetentionDays, now.RetentionDays}, {"raw_retention_days", old.RawRetentionDays, now.RawRetentionDays}, {"max_concurrent_executions", old.MaxConcurrentExecutions, now.MaxConcurrentExecutions},
		{"approval_timeout_sec", old.ApprovalTimeoutSec, now.ApprovalTimeoutSec}, {"stale_after_min", old.StaleAfterMin, now.StaleAfterMin}, {"attachment_days", old.AttachmentDays, now.AttachmentDays}} {
		p.row(nil, f.name, f.old, f.now)
	}
	for _, k := range slices.Sorted(maps.Keys(now.Notify)) {
		p.row(nil, "notify."+k, old.Notify[k], now.Notify[k])
	}
	if failed != nil {
		return failed
	}
	if len(p.Rows) == 0 {
		return badRequest(nothingToDo)
	}
	shorter := func(old, now int) bool { return now != 0 && (old == 0 || now < old) } // 0: for ever
	if shorter(old.RetentionDays, now.RetentionDays) {
		p.note(deletesEvents)
	}
	if now.RawRetentionDays < old.RawRetentionDays {
		p.note(deletesRaw)
	}
	if shorter(old.AttachmentDays, now.AttachmentDays) {
		p.note(deletesFiles)
	}
	p.lock = func(tx pgx.Tx) error {
		// There may be no row yet, and then there is nothing to hold.
		if _, err := tx.Exec(x.ctx, `INSERT INTO settings (key, value) VALUES ('settings', $1) ON CONFLICT (key) DO NOTHING`, defaultSettings()); err != nil {
			return err
		}
		if _, err := tx.Exec(x.ctx, `SELECT 1 FROM settings WHERE key = 'settings' FOR UPDATE`); err != nil {
			return err
		}
		held, err := readSettings(x.ctx, tx)
		if err != nil {
			return err
		}
		return sameVersion(v, held)
	}
	p.do = func(ctx context.Context) (any, error) {
		var out Settings
		if err := x.s.act(ctx, x.s.putSettings, "PUT", uuid.Nil, now, &out); err != nil {
			return nil, err
		}
		return map[string]any{"settings": out, "version": versionOf(out), "page": "/settings"}, nil
	}
	return nil
}
