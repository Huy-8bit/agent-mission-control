package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/plugin"
	"missioncontrol/providers/contracts"
)

func (s *Server) pluginRoutes() []Route {
	return []Route{
		{"GET", "/plugins", readers, s.getPlugins},
		{"POST", "/plugins/check", admins, s.checkPlugins},
		{"POST", "/plugins/imports", admins, s.importPlugin},
		{"POST", "/plugins/choose-folder", admins, s.choosePlugin},
		{"GET", "/plugins/{id}/docs", readers, s.getPluginDocs},
		{"PATCH", "/plugins/{id}", admins, s.patchPlugin},
		{"DELETE", "/plugins/{id}", admins, s.deletePlugin},
		{"POST", "/plugins/{id}/copy", admins, s.copyPlugin},
		{"POST", "/plugins/{id}/approve", admins, s.approvePlugin},
		{"PUT", "/plugins/{id}/scope", admins, s.putPluginScope},
		{"POST", "/plugins/{id}/test", admins, s.testPlugin},
		{"GET", "/collector/plugins/{command_id}/bundle", collectors, s.pluginBundle},
	}
}

// Plugin is a plugin as its collector last reported it, with the places where it is on.
type Plugin struct {
	ID               uuid.UUID        `json:"id"`
	MachineID        uuid.UUID        `json:"machine_id"`
	MachineName      string           `json:"-"`
	Key              string           `json:"key"`
	Name             string           `json:"name"`
	Version          string           `json:"version"`
	Digest           string           `json:"digest"`
	Manifest         *plugin.Manifest `json:"manifest"`
	ApprovedManifest *plugin.Manifest `json:"approved_manifest"`
	Status           plugin.Status    `json:"status"`
	Reason           *string          `json:"reason"`
	Config           map[string]any   `json:"config"`
	Secrets          []PluginSecret   `json:"secrets"`
	Allow            []string         `json:"allow"`
	Scopes           []PluginScope    `json:"scopes"`
	Source           string           `json:"source"`
	CreatedBy        string           `json:"created_by"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
	ApprovedAt       *time.Time       `json:"approved_at"`
}

type PluginSecret struct {
	Name string `json:"name"`
	Set  bool   `json:"set"`
}

// PluginScope switches a plugin on or off. Without both IDs it counts everywhere.
type PluginScope struct {
	WorkspaceID *uuid.UUID `json:"workspace_id"`
	ProjectID   *uuid.UUID `json:"project_id"`
	Enabled     bool       `json:"enabled"`
	By          string     `json:"by"`
	Via         string     `json:"via"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// switchedOn says what counts for work in a workspace and maybe a project: a project goes
// before its workspace, a workspace before everywhere, and without a scope it is off.
func switchedOn(l []PluginScope, workspace uuid.UUID, project *uuid.UUID) bool {
	on, rank := false, 0
	for _, x := range l {
		n := 0
		switch {
		case x.ProjectID != nil:
			if project != nil && *project == *x.ProjectID {
				n = 3
			}
		case x.WorkspaceID != nil:
			if *x.WorkspaceID == workspace {
				n = 2
			}
		default:
			n = 1
		}
		if n > rank {
			on, rank = x.Enabled, n
		}
	}
	return on
}

const pluginScopes = `coalesce((SELECT jsonb_agg(jsonb_build_object('workspace_id', c.workspace_id, 'project_id', c.project_id, 'enabled', c.enabled, 'by', c.by, 'via', c.via, 'updated_at', c.updated_at)
 ORDER BY c.project_id NULLS FIRST, c.workspace_id NULLS FIRST) FROM plugin_scopes c WHERE c.plugin_id = p.id), '[]')`

// ListPlugins returns the plugins of all machines.
func (s *Server) ListPlugins(ctx context.Context) ([]Plugin, error) {
	return s.pluginsBy(ctx, nil, nil)
}

// GetPlugin returns one plugin, or an error with status 404.
func (s *Server) GetPlugin(ctx context.Context, id uuid.UUID) (*Plugin, error) {
	l, err := s.pluginsBy(ctx, &id, nil)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, notFound("plugin")
	}
	return &l[0], nil
}

func (s *Server) pluginsBy(ctx context.Context, id, machine *uuid.UUID) ([]Plugin, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.machine_id, m.display_name, p.key, p.name, p.version, p.digest, p.manifest, p.approved_manifest, p.status, p.reason, p.config, p.secrets_set, p.allow,
 `+pluginScopes+`, p.source, p.created_by, p.created_at, p.updated_at, p.approved_at
FROM plugins p JOIN machines m ON m.id = p.machine_id WHERE ($1::uuid IS NULL OR p.id = $1) AND ($2::uuid IS NULL OR p.machine_id = $2) ORDER BY m.display_name, p.machine_id, p.key`, id, machine)
	if err != nil {
		return nil, err
	}
	out := []Plugin{}
	for rows.Next() {
		var x Plugin
		var set []string
		if err := rows.Scan(&x.ID, &x.MachineID, &x.MachineName, &x.Key, &x.Name, &x.Version, &x.Digest, &x.Manifest, &x.ApprovedManifest, &x.Status, &x.Reason, &x.Config, &set, &x.Allow,
			&x.Scopes, &x.Source, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt, &x.ApprovedAt); err != nil {
			rows.Close()
			return nil, err
		}
		fillManifest(x.Manifest)
		fillManifest(x.ApprovedManifest)
		x.Allow, x.Secrets = orEmpty(x.Allow), []PluginSecret{}
		for _, f := range x.Manifest.UserConfig {
			if f.Sensitive {
				x.Secrets = append(x.Secrets, PluginSecret{f.Name, slices.Contains(set, f.Name)})
			}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// fillManifest makes empty lists of missing ones, except for the hosts, where that means
// that the author does not say.
func fillManifest(m *plugin.Manifest) {
	if m == nil {
		return
	}
	m.UserConfig, m.Tools, m.Server.Args = orEmpty(m.UserConfig), orEmpty(m.Tools), orEmpty(m.Server.Args)
	if m.Server.Env == nil {
		m.Server.Env = map[string]string{}
	}
}

// PluginSwitch is a change of where a plugin is on. Without both IDs it is about
// everywhere. A nil Enabled removes the setting, so that the wider one counts.
type PluginSwitch struct {
	WorkspaceID *uuid.UUID
	ProjectID   *uuid.UUID
	Enabled     *bool
	// AllPlaces switches also every workspace and project off that has a setting of its own.
	// It goes only with a false Enabled and without an ID.
	AllPlaces bool
}

// stillOn returns the settings that keep a plugin on when it is switched off everywhere, or
// in one workspace: those of narrower places.
func (s *Server) stillOn(ctx context.Context, l []PluginScope, workspace uuid.UUID) (out []PluginScope, err error) {
	var projects []uuid.UUID
	if workspace != uuid.Nil {
		rows, err := s.pool.Query(ctx, `SELECT id FROM projects WHERE workspace_id = $1`, workspace)
		if err != nil {
			return nil, err
		}
		if projects, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return nil, err
		}
	}
	for _, x := range l {
		if x.Enabled && (workspace == uuid.Nil && (x.WorkspaceID != nil || x.ProjectID != nil) || x.ProjectID != nil && slices.Contains(projects, *x.ProjectID)) {
			out = append(out, x)
		}
	}
	return out, nil
}

// SetPluginScope switches a plugin on or off and records who did it. The caller makes sure
// that a person wants it. by is a name and via one of the via constants. Only an approved
// plugin can be switched on.
func (s *Server) SetPluginScope(ctx context.Context, id uuid.UUID, c PluginSwitch, by, via string) (*Plugin, error) {
	return s.switchPlugin(ctx, id, c, via, func(pgx.Tx, pluginNow) (string, error) { return by, nil })
}

// pluginNow is what a yes of a person has to fit.
type pluginNow struct {
	Digest     string
	Status     plugin.Status
	ApprovedAt *time.Time
}

// switchPlugin is SetPluginScope for a yes that counts once. person checks it and marks it as
// used, and returns who gave it. It runs in the transaction of the change and with the plugin
// locked, so both happen or neither, and the plugin cannot change in between.
func (s *Server) switchPlugin(ctx context.Context, id uuid.UUID, c PluginSwitch, via string, person func(pgx.Tx, pluginNow) (string, error)) (*Plugin, error) {
	if c.WorkspaceID != nil && c.ProjectID != nil {
		return nil, badRequest("Give workspace_id or project_id, not both.")
	}
	if c.AllPlaces && (c.WorkspaceID != nil || c.ProjectID != nil || c.Enabled == nil || *c.Enabled) {
		return nil, badRequest("Only switching off works in all places at once.")
	}
	var key, by string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		var now pluginNow
		// The lock keeps the status until the end: the machine can report another one now.
		if err := tx.QueryRow(ctx, `SELECT key, digest, status, approved_at FROM plugins WHERE id = $1 FOR UPDATE`, id).Scan(&key, &now.Digest, &now.Status, &now.ApprovedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return notFound("plugin")
			}
			return err
		}
		if by, err = person(tx, now); err != nil {
			return err
		}
		for _, x := range []struct {
			id         *uuid.UUID
			table, one string
		}{{c.WorkspaceID, "workspaces", "workspace"}, {c.ProjectID, "projects", "project"}} {
			if x.id == nil {
				continue
			}
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+x.table+` WHERE id = $1)`, x.id).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return notFound(x.one)
			}
		}
		if c.Enabled == nil {
			_, err := tx.Exec(ctx, `DELETE FROM plugin_scopes WHERE plugin_id = $1 AND workspace_id IS NOT DISTINCT FROM $2 AND project_id IS NOT DISTINCT FROM $3`, id, c.WorkspaceID, c.ProjectID)
			return err
		}
		if *c.Enabled && now.Status != plugin.Approved {
			return askFailed(plugin.CodeNeedsApproval, "Only an approved plugin can be switched on. Look at what it may do and approve it first.")
		}
		_, err = tx.Exec(ctx, `INSERT INTO plugin_scopes (plugin_id, workspace_id, project_id, enabled, by, via) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (plugin_id, workspace_id, project_id) DO UPDATE SET enabled = excluded.enabled, by = excluded.by, via = excluded.via, updated_at = now()`, id, c.WorkspaceID, c.ProjectID, *c.Enabled, by, via)
		if err == nil && c.AllPlaces {
			_, err = tx.Exec(ctx, `UPDATE plugin_scopes SET enabled = false, by = $2, via = $3, updated_at = now() WHERE plugin_id = $1 AND enabled`, id, by, via)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"key": key, "workspace_id": c.WorkspaceID, "project_id": c.ProjectID, "enabled": c.Enabled, "via": via}
	if c.AllPlaces {
		detail["all_places"] = true
	}
	s.audit(ctx, by, "plugin.scope", "plugin", id.String(), detail)
	s.changed("plugins")
	return s.GetPlugin(ctx, id)
}

// givePlugins puts the plugins that are on now into the spec of a run that is about to
// start. Whatever a stored spec says about plugins does not count. only is the setting that
// data systems are reached through plugins.
func givePlugins(ctx context.Context, tx pgx.Tx, id uuid.UUID, raw json.RawMessage, only bool) (json.RawMessage, error) {
	var spec contracts.ExecSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, err
	}
	var machine, workspace uuid.UUID
	var project *uuid.UUID
	var d contracts.Descriptor
	var chat bool
	if err := tx.QueryRow(ctx, `SELECT e.machine_id, t.workspace_id, t.project_id, t.assistant, coalesce(p.descriptor, '{}') FROM executions e JOIN tasks t ON t.id = e.task_id
LEFT JOIN machine_providers p ON p.machine_id = e.machine_id AND p.provider = e.provider WHERE e.id = $1`, id).Scan(&machine, &workspace, &project, &chat, &d); err != nil {
		return nil, err
	}
	var refs []contracts.PluginRef
	if !chat && !spec.Assistant && !spec.Isolated && can(d, contracts.RunTools) { // an assistant has only its own tools
		rows, err := tx.Query(ctx, `SELECT p.id, p.key, p.digest, `+pluginScopes+` FROM plugins p WHERE p.machine_id = $1 AND p.status = 'APPROVED' ORDER BY p.key`, machine)
		if err != nil {
			return nil, err
		}
		var x contracts.PluginRef
		var scopes []PluginScope
		if _, err := pgx.ForEachRow(rows, []any{&x.ID, &x.Key, &x.Digest, &scopes}, func() error {
			if switchedOn(scopes, workspace, project) {
				refs = append(refs, x)
			}
			scopes = nil
			return nil
		}); err != nil {
			return nil, err
		}
	}
	only = only && !chat && !spec.Assistant && !spec.Isolated
	if len(refs) == 0 && len(spec.Plugins) == 0 && spec.DataThroughPlugins == only {
		return raw, nil
	}
	spec.Plugins, spec.DataThroughPlugins = refs, only
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE executions SET spec = $2 WHERE id = $1`, id, raw)
	return raw, err
}

// --- routes ---

func pluginGuard(r *http.Request) error {
	return personGuard(r, "Only a person changes plugins. Use the app or an admin token.")
}

func (s *Server) getPlugins(w http.ResponseWriter, r *http.Request) error {
	return s.sendPlugins(w, r, nil)
}

func (s *Server) sendPlugins(w http.ResponseWriter, r *http.Request, machine *uuid.UUID) error {
	l, err := s.pluginsBy(r.Context(), nil, machine)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"items": l})
	return nil
}

func (s *Server) sendPlugin(w http.ResponseWriter, r *http.Request, id uuid.UUID) error {
	x, err := s.GetPlugin(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, x)
	return nil
}

// pluginJobOf makes the command of the caller. detail goes to the audit log and holds names,
// never values; nil writes nothing there.
func pluginJobOf(r *http.Request, machine uuid.UUID, cmd plugin.Command, detail map[string]any) *pluginJob {
	p := who(r.Context())
	if cmd.Language != "vi" {
		cmd.Language = "en"
	}
	return &pluginJob{machine: machine, cmd: cmd, by: first(p.Name, "admin"), actor: p.Name + " (" + p.Role + ")", detail: detail}
}

// pluginOf checks the caller and returns the plugin of the path.
func (s *Server) pluginOf(r *http.Request) (*Plugin, error) {
	if err := pluginGuard(r); err != nil {
		return nil, err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	return s.GetPlugin(r.Context(), id)
}

func (s *Server) checkPlugins(w http.ResponseWriter, r *http.Request) error {
	if err := pluginGuard(r); err != nil {
		return err
	}
	var in struct {
		MachineID uuid.UUID `json:"machine_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if _, err := s.askPlugin(r.Context(), pluginJobOf(r, in.MachineID, plugin.Command{Op: plugin.OpScan}, nil)); err != nil {
		return err
	}
	return s.sendPlugins(w, r, &in.MachineID)
}

// newVersion returns the ID that an import gets: a new one, or that of the plugin to replace.
func (s *Server) newVersion(ctx context.Context, machine uuid.UUID, replace *uuid.UUID, cmd *plugin.Command) error {
	if replace == nil {
		cmd.ID = uuid.New()
		return nil
	}
	x, err := s.GetPlugin(ctx, *replace)
	if err != nil {
		return err
	}
	if x.MachineID != machine {
		return notFound("plugin")
	}
	cmd.ID, cmd.Replace = x.ID, true
	return nil
}

func (s *Server) importPlugin(w http.ResponseWriter, r *http.Request) error {
	if err := pluginGuard(r); err != nil {
		return err
	}
	q := r.URL.Query()
	machine, err := uuid.Parse(q.Get("machine_id"))
	if err != nil {
		return invalidField("machine_id", "machine_id is required")
	}
	var replace *uuid.UUID
	if v := q.Get("replace"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return invalidField("replace", "replace must be the ID of a plugin")
		}
		replace = &id
	}
	cmd := plugin.Command{Op: plugin.OpImport}
	if err := s.newVersion(r.Context(), machine, replace, &cmd); err != nil {
		return err
	}
	if err := s.online(r.Context(), machine); err != nil { // before the upload; askPlugin looks again
		if codeOf(err) == "invalid" {
			return notFound("machine")
		}
		return err
	}
	name, digest, err := s.keepPlugin(w, r)
	if err != nil {
		return err
	}
	defer os.Remove(name)
	cmd.Digest = digest
	x := pluginJobOf(r, machine, cmd, map[string]any{"replace": cmd.Replace})
	x.bundle = name
	return s.sendImport(w, r, x)
}

// keepPlugin writes the uploaded zip to a file and returns its name and SHA-256.
func (s *Server) keepPlugin(w http.ResponseWriter, r *http.Request) (name, digest string, err error) {
	if s.cfg.DataDir == "" {
		return "", "", errNoData
	}
	large := &apiError{Status: 413, Code: plugin.TooLarge, Message: "The zip is larger than 32 MB."}
	if r.ContentLength > plugin.MaxZip {
		return "", "", large
	}
	dir := filepath.Join(s.cfg.DataDir, "plugins")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	// Files of a server that was stopped in the middle.
	if old, err := filepath.Glob(filepath.Join(dir, "*.zip")); err == nil {
		for _, f := range old {
			if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > time.Hour {
				_ = os.Remove(f)
			}
		}
	}
	f, err := os.CreateTemp(dir, "*.zip") // 0600
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), http.MaxBytesReader(w, r.Body, plugin.MaxZip))
	var tooLarge *http.MaxBytesError
	var disk *os.PathError
	switch {
	case errors.As(err, &tooLarge):
		err = large
	case err != nil && !errors.As(err, &disk):
		err = badRequest("The upload is incomplete.")
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Server) choosePlugin(w http.ResponseWriter, r *http.Request) error {
	if err := pluginGuard(r); err != nil {
		return err
	}
	var in struct {
		MachineID uuid.UUID  `json:"machine_id"`
		Replace   *uuid.UUID `json:"replace"`
		Language  string     `json:"language"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	cmd := plugin.Command{Op: plugin.OpChoose, Language: in.Language}
	if err := s.newVersion(r.Context(), in.MachineID, in.Replace, &cmd); err != nil {
		return err
	}
	return s.sendImport(w, r, pluginJobOf(r, in.MachineID, cmd, map[string]any{"replace": cmd.Replace}))
}

func (s *Server) sendImport(w http.ResponseWriter, r *http.Request, x *pluginJob) error {
	a, err := s.askPlugin(r.Context(), x)
	if err != nil {
		return err
	}
	out := map[string]any{"plugin": nil, "issues": orEmpty(a.Issues), "ignored": orEmpty(a.Ignored), "cancelled": a.Cancelled}
	if len(a.Issues) == 0 && !a.Cancelled {
		if _, err := s.pool.Exec(r.Context(), `UPDATE plugins SET source = $2 WHERE id = $1`, x.cmd.ID, x.source); err != nil {
			return err
		}
		p, err := s.GetPlugin(r.Context(), x.cmd.ID)
		if status(err) == 404 {
			return askFailed(codeSilent, "The machine did not report the plugin. Look again at the plugins of the machine.")
		}
		if err != nil {
			return err
		}
		out["plugin"] = p
	}
	writeJSON(w, 200, out)
	return nil
}

// issuesError makes an answer of what the person has to put right in a form.
func issuesError(l []plugin.Issue) error {
	e := &apiError{Status: 400, Code: "invalid", Message: l[0].Error(), Fields: map[string]string{}}
	for _, x := range l {
		if e.Fields[x.Path] == "" {
			e.Fields[x.Path] = x.Message
		}
	}
	return e
}

// pluginDocs asks the machine for the documents of a plugin.
func (s *Server) pluginDocs(ctx context.Context, x *Plugin) ([]plugin.Doc, error) {
	a, err := s.askPlugin(ctx, &pluginJob{machine: x.MachineID, cmd: plugin.Command{Op: plugin.OpDocs, ID: x.ID}, by: "docs"})
	if err != nil {
		return nil, err
	}
	return orEmpty(a.Docs), nil
}

func (s *Server) getPluginDocs(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	x, err := s.GetPlugin(r.Context(), id)
	if err != nil {
		return err
	}
	l, err := s.pluginDocs(r.Context(), x)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"items": l})
	return nil
}

func checkPluginKey(key string) error {
	if plugin.Reserved(key) {
		return invalidField("key", "This name belongs to the tool servers of Mission Control itself. Use another one that does not begin with amc.")
	}
	if err := plugin.CheckKey(key); err != nil {
		return invalidField("key", "Use 1 to 40 lower-case letters, digits and hyphens, and begin with a letter or digit")
	}
	return nil
}

// copyPlugin installs a plugin once more on its machine, for another set of settings.
func (s *Server) copyPlugin(w http.ResponseWriter, r *http.Request) error {
	x, err := s.pluginOf(r)
	if err != nil {
		return err
	}
	var in struct {
		Key string `json:"key"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if err := checkPluginKey(in.Key); err != nil {
		return err
	}
	return s.changePlugin(w, r, pluginJobOf(r, x.MachineID, plugin.Command{Op: plugin.OpCopy, ID: uuid.New(), From: x.ID, Key: in.Key}, map[string]any{"from": x.ID, "from_key": x.Key}))
}

func (s *Server) patchPlugin(w http.ResponseWriter, r *http.Request) error {
	x, err := s.pluginOf(r)
	if err != nil {
		return err
	}
	var in struct {
		Key     *string        `json:"key"`
		Config  map[string]any `json:"config"`
		Secrets plugin.Secrets `json:"secrets"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		if status(err) == 400 { // the details could repeat a secret
			return badRequest("The body is not valid JSON for this request.")
		}
		return err
	}
	cmd := plugin.Command{Op: plugin.OpConfigure, ID: x.ID, Config: in.Config, Secrets: in.Secrets}
	detail := map[string]any{}
	if in.Key != nil {
		if err := checkPluginKey(*in.Key); err != nil {
			return err
		}
		cmd.Key, detail["new_key"] = *in.Key, *in.Key
	}
	if in.Key == nil && in.Config == nil && len(in.Secrets) == 0 {
		return badRequest("There is nothing to change.")
	}
	// The machine checks all values. What can be told from the manifest is refused here, so
	// that a secret in the wrong place goes nowhere.
	issues := x.Manifest.CheckSecrets(in.Secrets)
	for _, name := range slices.Sorted(maps.Keys(in.Config)) {
		if f := x.Manifest.Field(name); f == nil {
			issues = append(issues, plugin.Issue{Code: plugin.UnknownConfigKey, Path: clean(name, 80), Message: "The plugin has no such setting."})
		} else if f.Sensitive {
			issues = append(issues, plugin.Issue{Code: plugin.FieldInvalid, Path: name, Message: "This is a secret. Send it as a secret and not in the configuration."})
		}
	}
	if len(issues) > 0 {
		return issuesError(issues)
	}
	if in.Config != nil {
		detail["config"] = slices.Sorted(maps.Keys(in.Config))
	}
	if len(in.Secrets) > 0 {
		detail["secrets"] = slices.Sorted(maps.Keys(in.Secrets))
	}
	return s.changePlugin(w, r, pluginJobOf(r, x.MachineID, cmd, detail))
}

func (s *Server) changePlugin(w http.ResponseWriter, r *http.Request, x *pluginJob) error {
	a, err := s.askPlugin(r.Context(), x)
	if err != nil {
		return err
	}
	if len(a.Issues) > 0 {
		return issuesError(a.Issues)
	}
	return s.sendPlugin(w, r, x.cmd.ID)
}

func (s *Server) approvePlugin(w http.ResponseWriter, r *http.Request) error {
	x, err := s.pluginOf(r)
	if err != nil {
		return err
	}
	var in struct {
		Digest   string   `json:"digest"`
		Allow    []string `json:"allow"`
		Language string   `json:"language"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.Digest == "" {
		return invalidField("digest", "digest is required")
	}
	if in.Digest != x.Digest {
		return pluginRefusal(plugin.CodeDigestChanged, "")
	}
	if l := x.Manifest.CheckAllow(in.Allow); len(l) > 0 {
		return invalidField("allow", l[0].Error())
	}
	return s.changePlugin(w, r, pluginJobOf(r, x.MachineID, plugin.Command{Op: plugin.OpApprove, ID: x.ID, Digest: in.Digest, Allow: in.Allow, Language: in.Language},
		map[string]any{"digest": in.Digest, "allow": orEmpty(in.Allow)}))
}

func (s *Server) testPlugin(w http.ResponseWriter, r *http.Request) error {
	x, err := s.pluginOf(r)
	if err != nil {
		return err
	}
	if x.Manifest.IsSkill() {
		return badRequest("A skill is a text. There is nothing to start.")
	}
	if x.Status != plugin.Approved {
		return askFailed(plugin.CodeNeedsApproval, "Only an approved plugin is started.")
	}
	a, err := s.askPlugin(r.Context(), pluginJobOf(r, x.MachineID, plugin.Command{Op: plugin.OpTest, ID: x.ID}, map[string]any{}))
	if err != nil {
		return err
	}
	out := map[string]any{"tools": orEmpty(a.Tools), "undeclared": orEmpty(a.Undeclared), "missing": orEmpty(a.Missing)}
	if a.TestError != "" {
		out["error"] = a.TestError
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) deletePlugin(w http.ResponseWriter, r *http.Request) error {
	x, err := s.pluginOf(r)
	if err != nil {
		return err
	}
	if _, err := s.askPlugin(r.Context(), pluginJobOf(r, x.MachineID, plugin.Command{Op: plugin.OpRemove, ID: x.ID}, map[string]any{"key": x.Key, "name": x.Name, "version": x.Version})); err != nil {
		return err
	}
	if _, err := s.GetPlugin(r.Context(), x.ID); err == nil {
		return askFailed(codeRefused, "The machine still has the plugin.")
	} else if status(err) != 404 {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) putPluginScope(w http.ResponseWriter, r *http.Request) error {
	if err := pluginGuard(r); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		WorkspaceID *uuid.UUID      `json:"workspace_id"`
		ProjectID   *uuid.UUID      `json:"project_id"`
		Enabled     json.RawMessage `json:"enabled"` // null is not the same as missing
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	c := PluginSwitch{WorkspaceID: in.WorkspaceID, ProjectID: in.ProjectID}
	if in.Enabled == nil || json.Unmarshal(in.Enabled, &c.Enabled) != nil {
		return invalidField("enabled", "enabled must be true, false or null")
	}
	x, err := s.SetPluginScope(r.Context(), id, c, who(r.Context()).Name, viaOf(r))
	if err != nil {
		return err
	}
	writeJSON(w, 200, x)
	return nil
}
