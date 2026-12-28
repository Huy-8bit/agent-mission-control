package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	kb "missioncontrol/internal/knowledge"
	"missioncontrol/internal/redact"
	"missioncontrol/internal/store"
)

// A profile is the setup of one Mission Control as a file for another one: roles, workflows,
// workspaces, projects and a few settings. It never holds tokens, the state of the Telegram
// bot, environment values or sessions. The import is in profile_plan.go.

const (
	profileFormat  = "agent-mission-control-profile"
	profileVersion = 1
	libraryFormat  = "agent-mission-control" // files with only roles or workflows, from the web app
	maxProfile     = 16 << 20
)

func (s *Server) profileRoutes() []Route {
	return []Route{
		{"POST", "/profile/export", admins, s.exportProfile},
		{"POST", "/profile/preview", admins, s.previewProfile},
		{"POST", "/profile/import", admins, s.importProfile},
	}
}

type profileMachine struct {
	ID    uuid.UUID
	Name  string
	Roots *[]string // nil: not known
}

type (
	profileRole struct {
		OriginID *uuid.UUID `json:"origin_id"`
		role
		ID       json.RawMessage `json:"id,omitempty"` // hides the one of role, which means nothing elsewhere
		Subagent *bool           `json:"subagent"`     // hides the one of role; absent means yes
		Builtin  bool            `json:"builtin"`
	}
	profileWorkflow struct {
		OriginID *uuid.UUID `json:"origin_id"`
		workflowInput
		Builtin bool `json:"builtin"`
	}
	profileWorkspace struct {
		OriginID    *uuid.UUID        `json:"origin_id"`
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Rules       string            `json:"rules"`
		Knowledge   []knowledge       `json:"knowledge"`
		Settings    workspaceSettings `json:"settings"`
	}
	profileProject struct {
		OriginID      *uuid.UUID        `json:"origin_id"`
		WorkspaceID   *uuid.UUID        `json:"workspace_id"` // the origin_id of the workspace
		WorkspaceName string            `json:"workspace_name"`
		Name          string            `json:"name"`
		Description   string            `json:"description"`
		Machine       *string           `json:"machine"`
		Root          *string           `json:"root"`
		Rules         string            `json:"rules"`
		Knowledge     []knowledge       `json:"knowledge"`
		RoleAgents    map[string]string `json:"role_agents"`
		Workflow      *profileRef       `json:"workflow"`
		Model         string            `json:"model"`
		SubagentModel string            `json:"subagent_model"`
	}
	profileRef struct {
		OriginID *uuid.UUID `json:"origin_id"`
		Name     string     `json:"name"`
	}
	// profileSettings leaves the retention out: an import must never delete old data.
	profileSettings struct {
		MaxConcurrentExecutions *int            `json:"max_concurrent_executions,omitempty"`
		ApprovalTimeoutSec      *int            `json:"approval_timeout_sec,omitempty"`
		StaleAfterMin           *int            `json:"stale_after_min,omitempty"`
		Notify                  map[string]bool `json:"notify,omitempty"`
	}
)

// profileState is all that an import depends on. Its hash is part of the digest.
type profileState struct {
	Roles      []*localRole
	Workflows  []*localWorkflow
	Workspaces []*localWorkspace
	Projects   []*project
	Settings   Settings
	Origins    []*profileOrigin
	Machines   []*profileMachine
}

type (
	localRole struct {
		role
		Builtin bool `json:"builtin"`
	}
	localWorkflow struct {
		ID uuid.UUID
		workflowInput
		Builtin bool `json:"builtin"`
	}
	localWorkspace struct {
		ID          uuid.UUID
		Name        string
		Description string
		Rules       string
		Knowledge   []knowledge
		Settings    workspaceSettings
	}
	profileOrigin struct {
		Kind     string
		OriginID uuid.UUID
		LocalID  uuid.UUID
		Name     string
		Paths    []pathMap
	}
)

func rowsOf[T any](ctx context.Context, q querier, out *[]*T, sql string) error {
	rows, err := q.Query(ctx, sql)
	if err != nil {
		return err
	}
	*out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (*T, error) {
		var b []byte
		if err := r.Scan(&b); err != nil {
			return nil, err
		}
		x := new(T)
		return x, json.Unmarshal(b, x)
	})
	return err
}

func readProfileState(ctx context.Context, q querier) (*profileState, error) {
	var st profileState
	var err error
	for _, f := range []func() error{
		func() error {
			return rowsOf(ctx, q, &st.Roles, `SELECT `+roleDoc+` FROM agent_roles r ORDER BY position, key`)
		},
		func() error {
			return rowsOf(ctx, q, &st.Workflows, `SELECT `+workflowDoc+` FROM workflows w ORDER BY position, lower(name), id`)
		},
		func() error {
			return rowsOf(ctx, q, &st.Workspaces, `SELECT to_jsonb(w) FROM workspaces w WHERE archived_at IS NULL ORDER BY is_inbox DESC, lower(name), id`)
		},
		func() error {
			return rowsOf(ctx, q, &st.Projects, `SELECT to_jsonb(p) - 'scan' FROM projects p WHERE workspace_id IN (SELECT id FROM workspaces WHERE archived_at IS NULL) ORDER BY lower(name), id`)
		},
		func() error {
			return rowsOf(ctx, q, &st.Origins, `SELECT jsonb_build_object('Kind', kind, 'OriginID', origin_id, 'LocalID', local_id, 'Name', name, 'Paths', paths) FROM profile_origins ORDER BY imported_at, kind, origin_id`)
		},
		func() error {
			return rowsOf(ctx, q, &st.Machines, `SELECT jsonb_build_object('ID', id, 'Name', display_name, 'Roots', CASE jsonb_typeof(health -> 'allowed_roots') WHEN 'array' THEN health -> 'allowed_roots' END) FROM machines WHERE NOT virtual ORDER BY id`)
		},
		func() error { st.Settings, err = readSettings(ctx, q); return err },
	} {
		if err := f(); err != nil {
			return nil, err
		}
	}
	return &st, nil
}

// --- export ---

func (s *Server) exportProfile(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		WorkspaceIDs *[]uuid.UUID `json:"workspace_ids"`
		Include      struct {
			Roles, Workflows, Workspaces, Projects, Settings bool
		} `json:"include"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if x := in.Include; !x.Roles && !x.Workflows && !x.Workspaces && !x.Projects && !x.Settings {
		return invalidField("include", "Choose what to export")
	}
	var st *profileState
	var systems map[uuid.UUID]string
	err := pgx.BeginTxFunc(r.Context(), s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		if st, err = readProfileState(r.Context(), tx); err != nil {
			return err
		}
		systems = map[uuid.UUID]string{}
		rows, err := tx.Query(r.Context(), `SELECT id, os FROM machines`)
		if err != nil {
			return err
		}
		var id uuid.UUID
		var os string
		_, err = pgx.ForEachRow(rows, []any{&id, &os}, func() error { systems[id] = os; return nil })
		return err
	})
	if err != nil {
		return err
	}
	chosen := map[uuid.UUID]*localWorkspace{}
	for _, x := range st.Workspaces {
		if in.WorkspaceIDs == nil || slices.Contains(*in.WorkspaceIDs, x.ID) {
			chosen[x.ID] = x
		}
	}
	for _, id := range deref(in.WorkspaceIDs) {
		if chosen[id] == nil {
			return invalidField("workspace_ids", "This workspace does not exist")
		}
	}
	origin := st.exportIDs()
	hide, err := newHider()
	if err != nil {
		return err
	}
	file := map[string]any{"format": profileFormat, "version": profileVersion, "exported_at": time.Now().UTC(), "settings": nil}
	counts := map[string]any{}
	put := func(name string, l []any) {
		file[name] = append([]any{}, l...)
		counts[name] = len(l)
	}
	var roles, workflows, workspaces, projects, machines []any
	if in.Include.Roles {
		for _, x := range st.Roles {
			id := origin("role", x.ID, x.Builtin)
			x.Tools, x.Skills = orEmpty(x.Tools), orEmpty(x.Skills)
			roles = append(roles, hide.item("role "+x.Key, profileRole{OriginID: &id, role: x.role, Subagent: &x.Subagent, Builtin: x.Builtin}))
		}
	}
	if in.Include.Workflows {
		for _, x := range st.Workflows {
			id := origin("workflow", x.ID, x.Builtin)
			workflows = append(workflows, hide.item("workflow "+x.Name, profileWorkflow{&id, x.workflowInput, x.Builtin}))
		}
	}
	if in.Include.Workspaces {
		for _, x := range st.Workspaces {
			if chosen[x.ID] == nil {
				continue
			}
			id := origin("workspace", x.ID, x.ID == store.Inbox)
			workspaces = append(workspaces, hide.item("workspace "+x.Name, profileWorkspace{&id, x.Name, x.Description, x.Rules, orEmpty(x.Knowledge), x.Settings}))
		}
	}
	if in.Include.Projects {
		keys := map[uuid.UUID]string{}
		for _, x := range st.Projects {
			ws := chosen[x.WorkspaceID]
			if ws == nil {
				continue
			}
			id, wsID := origin("project", x.ID, false), origin("workspace", ws.ID, ws.ID == store.Inbox)
			p := profileProject{OriginID: &id, WorkspaceID: &wsID, WorkspaceName: ws.Name, Name: x.Name, Description: x.Description, Root: x.Root, Rules: x.Rules,
				Knowledge: orEmpty(x.Knowledge), RoleAgents: x.RoleAgents, Model: x.Model, SubagentModel: x.SubagentModel}
			if x.MachineID != nil {
				if i := slices.IndexFunc(st.Machines, func(m *profileMachine) bool { return m.ID == *x.MachineID }); i >= 0 && keys[*x.MachineID] == "" {
					k := fmt.Sprintf("m%d", len(keys)+1)
					keys[*x.MachineID] = k
					machines = append(machines, hide.item("machine "+st.Machines[i].Name, map[string]any{"key": k, "name": st.Machines[i].Name, "os": systems[*x.MachineID]}))
				}
				if k := keys[*x.MachineID]; k != "" {
					p.Machine = &k
				}
			}
			if i := slices.IndexFunc(st.Workflows, func(f *localWorkflow) bool { return x.WorkflowID != nil && f.ID == *x.WorkflowID }); i >= 0 {
				f := st.Workflows[i]
				id := origin("workflow", f.ID, f.Builtin)
				p.Workflow = &profileRef{&id, f.Name}
			}
			projects = append(projects, hide.item("project "+x.Name, p))
		}
	}
	put("roles", roles)
	put("workflows", workflows)
	put("workspaces", workspaces)
	put("projects", projects)
	put("machines", machines)
	if in.Include.Settings {
		v := st.Settings
		file["settings"] = profileSettings{&v.MaxConcurrentExecutions, &v.ApprovalTimeoutSec, &v.StaleAfterMin, v.Notify}
	}
	b, err := json.Marshal(file)
	if err != nil {
		return err
	}
	if len(b) > maxProfile/2 { // it comes back inside of a request, perhaps with other spacing
		return &apiError{Status: 413, Code: "too_large", Message: "This is too much for one file. Export fewer workspaces at a time."}
	}
	counts["redacted"] = len(hide.found)
	p := who(r.Context())
	s.audit(r.Context(), p.Name+" ("+p.Role+")", "profile.export", "profile", "", counts)
	writeJSON(w, 200, map[string]any{"file": json.RawMessage(b), "redacted": orEmpty(hide.found)})
	return nil
}

// exportIDs gives each item the ID that it had where it was made, so that the place it came
// from knows it again. What is built in, and Inbox, has the same ID everywhere.
func (st *profileState) exportIDs() func(kind string, id uuid.UUID, fixed bool) uuid.UUID {
	local := map[string]bool{}
	for _, x := range st.Roles {
		local["role"+x.ID.String()] = true
	}
	for _, x := range st.Workflows {
		local["workflow"+x.ID.String()] = true
	}
	for _, x := range st.Workspaces {
		local["workspace"+x.ID.String()] = true
	}
	for _, x := range st.Projects {
		local["project"+x.ID.String()] = true
	}
	from := map[string]uuid.UUID{}
	for _, o := range st.Origins {
		k := o.Kind + o.LocalID.String()
		// An origin that still is an item of its own here keeps its ID for itself.
		if _, ok := from[k]; !ok && !local[o.Kind+o.OriginID.String()] {
			from[k] = o.OriginID
		}
	}
	return func(kind string, id uuid.UUID, fixed bool) uuid.UUID {
		if o, ok := from[kind+id.String()]; ok && !fixed {
			return o
		}
		return id
	}
}

// hider removes secrets from every text of an item.
type hider struct {
	r     *redact.Redactor
	found []map[string]string
}

func newHider() (*hider, error) {
	r, err := redact.New("", nil)
	return &hider{r: r}, err
}

var redactedMark = regexp.MustCompile(`\[REDACTED:([a-z-]+)\]`)

// plainKeys are fields that hold no text at all. shortKeys hold names and paths, where the
// search for secrets in prose would take a long name for a token; the known shapes of
// secrets are looked for there too.
var (
	plainKeys = map[string]bool{"origin_id": true, "workspace_id": true}
	shortKeys = map[string]bool{"key": true, "role": true, "after": true, "path": true, "root": true, "machine": true, "os": true, "model": true, "subagent_model": true, "effort": true}
)

// text hides the secrets of a text and names what they were, never their values.
func (h *hider) text(s string, prose bool) (out string, found []string) {
	if prose {
		out = h.lines(s)
	} else {
		out = h.r.Text(s)
	}
	if out != s {
		for _, m := range redactedMark.FindAllStringSubmatch(out, -1) {
			if !slices.Contains(found, m[1]) {
				found = append(found, m[1])
			}
		}
	}
	if prose {
		var more []string
		out, more = kb.HideSecrets(out)
		found = append(found, more...)
	}
	return out, found
}

// lines hides only the value where a line holds a secret. The patterns alone would also take
// "secret: k8s/my-app-secret" out of a rule. What remains, kb.HideSecrets takes line by line.
func (h *hider) lines(s string) string {
	l := strings.Split(s, "\n")
	for i, x := range l {
		if _, bad := kb.SecretContent("text.md", []byte(x)); bad {
			l[i] = h.r.Text(x)
		}
	}
	return strings.Join(l, "\n")
}

func (h *hider) item(where string, v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil // these are plain structs, which always encode
	}
	var doc any
	_ = json.Unmarshal(b, &doc)
	kind, name, _ := strings.Cut(where, " ")
	name, _ = h.text(name, true)
	return h.walk(kind+" "+name, "", doc)
}

func (h *hider) walk(where, field string, v any) any {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			y := x[k]
			if plainKeys[k] {
				continue
			}
			at := k
			if field != "" {
				at = field + "." + k
			}
			x[k] = h.walk(where, at, y)
		}
	case []any:
		for i := range x {
			x[i] = h.walk(where, fmt.Sprintf("%s[%d]", field, i+1), x[i])
		}
	case string:
		last, _, _ := strings.Cut(field[strings.LastIndexByte(field, '.')+1:], "[")
		tool, agent := strings.HasPrefix(field, "tools[") || strings.HasPrefix(field, "skills["), strings.HasPrefix(field, "role_agents.")
		t, kinds := h.text(x, !shortKeys[last] && !agent && (!tool || strings.Contains(x, " ")))
		if t == x {
			return x
		}
		h.found = append(h.found, map[string]string{"where": where + ": " + field, "detail": strings.Join(kinds, "; ")})
		switch {
		case tool:
			// A mark is no valid name, and an empty list of tools would mean all of them.
			return "REDACTED"
		case last == "model" || last == "subagent_model" || agent:
			return ""
		}
		return t
	}
	return v
}
