package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	kb "missioncontrol/internal/knowledge"
)

// Knowledge is a list of sources on workspaces and projects. The files stay on the machine;
// here is what a machine said about them at the last look.

func (s *Server) knowledgeRoutes() []Route {
	return []Route{
		{"GET", "/knowledge", readers, s.getKnowledge},
		{"POST", "/knowledge/check", admins, s.checkKnowledge},
		{"GET", "/knowledge/folder", readers, s.knowledgeFolder},
		{"GET", "/knowledge/document", readers, s.knowledgeDocument},
		{"POST", "/knowledge/imports", admins, s.uploadKnowledge},
		{"GET", "/knowledge/imports/{id}", readers, s.getFile("import")},
		{"DELETE", "/knowledge/imports/{id}", admins, s.deleteFile("import")},
		{"GET", "/knowledge/imports/{id}/files", readers, s.listFileRows("import")},
		{"POST", "/knowledge/imports/{id}/preview", admins, s.previewImport},
		{"POST", "/knowledge/imports/{id}/apply", admins, s.applyImport},
		{"POST", "/knowledge/exports", admins, s.exportKnowledge},
		{"GET", "/knowledge/exports/{id}", readers, s.getFile("export")},
		{"DELETE", "/knowledge/exports/{id}", admins, s.deleteFile("export")},
		{"GET", "/knowledge/exports/{id}/files", readers, s.listFileRows("export")},
		{"GET", "/knowledge/exports/{id}/content", readers, s.exportContent},
		{"GET", "/knowledge/changes", readers, s.listKnowledgeChanges},
		{"POST", "/knowledge/changes/{id}/undo", admins, s.undoKnowledge},
		{"GET", "/knowledge/tidy", readers, s.listTidies},
		{"POST", "/knowledge/tidy", admins, s.prepareTidy},
		{"GET", "/knowledge/tidy/{id}", readers, s.getTidy},
		{"POST", "/knowledge/tidy/{id}/start", admins, s.startTidy},
		{"POST", "/knowledge/tidy/{id}/apply", admins, s.applyTidy},
		{"POST", "/knowledge/tidy/{id}/discard", admins, s.discardTidy},
		{"GET", "/collector/knowledge/{command_id}/bundle", collectors, s.knowledgeBundle},
		{"POST", "/collector/knowledge/{command_id}/bundle", collectors, s.knowledgeUpload},
		{"POST", "/collector/knowledge/{command_id}/progress", collectors, s.knowledgeProgress},
	}
}

const (
	ofWorkspace = "workspace"
	ofProject   = "project"
)

type knowledgeTarget struct {
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
}

type knowledgeCheck struct {
	MachineID   uuid.UUID `json:"machine_id"`
	MachineName string    `json:"machine_name"`
	CheckedAt   time.Time `json:"checked_at"`
	Status      string    `json:"status"`
	Kind        *string   `json:"kind"`
	Documents   int       `json:"documents"`
	Bytes       int64     `json:"bytes"`
	Index       *string   `json:"index"`
	Outline     []kb.Doc  `json:"-"`
	Truncated   bool      `json:"truncated"`
	Reason      *string   `json:"reason"`
	Unsearched  int       `json:"unsearched"`
	Searching   bool      `json:"searching"`
	// Files is Outline without what only the server needs.
	Files []knowledgeFile `json:"outline"`
}

type knowledgeFile struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Bytes int64  `json:"bytes"`
}

func filesOfDocs(l []kb.Doc) []knowledgeFile {
	out := make([]knowledgeFile, 0, len(l))
	for _, d := range l {
		out = append(out, knowledgeFile{d.Path, d.Title, d.Bytes})
	}
	return out
}

type knowledgeEntry struct {
	knowledge
	FullPath *string         `json:"full_path"`
	Check    *knowledgeCheck `json:"check"`
	all      []*knowledgeCheck
}

type knowledgeScope struct {
	Kind        string           `json:"kind"`
	ID          uuid.UUID        `json:"id"`
	WorkspaceID uuid.UUID        `json:"workspace_id"`
	Name        string           `json:"name"`
	Root        *string          `json:"root"`
	MachineID   *uuid.UUID       `json:"machine_id"`
	MachineName *string          `json:"machine_name"`
	Entries     []knowledgeEntry `json:"entries"`
}

type knowledgePlace struct {
	ScopeKind string    `json:"scope_kind"`
	ScopeID   uuid.UUID `json:"scope_id"`
	Path      string    `json:"path"`
}

type knowledgeIssue struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	knowledgePlace
	Other  *knowledgePlace `json:"other"`
	Detail *string         `json:"detail"`
}

type knowledgeOverview struct {
	Scopes []*knowledgeScope `json:"scopes"`
	Issues []knowledgeIssue  `json:"issues"`
}

// full returns the full path of a source, or nil if it is not known.
func (x *knowledgeScope) full(k knowledge) *string {
	p := (&project{Root: x.Root}).at(k)
	if !isAbs(p) {
		return nil
	}
	p = path.Clean(p)
	return &p
}

// knowledgeScopes loads the workspaces, each with its projects, and their sources.
func (s *Server) knowledgeScopes(ctx context.Context, q querier, ws *uuid.UUID) ([]*knowledgeScope, error) {
	rows, err := q.Query(ctx, `SELECT x.* FROM (
 SELECT 'workspace' AS kind, w.id, w.id AS ws, w.name, NULL::text, NULL::uuid, NULL::text, w.knowledge, lower(w.name) AS o, 0 AS n FROM workspaces w WHERE w.archived_at IS NULL
 UNION ALL SELECT 'project', p.id, p.workspace_id, p.name, p.root, p.machine_id, m.display_name, p.knowledge, lower(w.name), 1
 FROM projects p JOIN workspaces w ON w.id = p.workspace_id AND w.archived_at IS NULL LEFT JOIN machines m ON m.id = p.machine_id) x
WHERE $1::uuid IS NULL OR x.ws = $1 ORDER BY x.o, x.ws, x.n, lower(x.name), x.id`, ws)
	if err != nil {
		return nil, err
	}
	out := []*knowledgeScope{}
	var x knowledgeScope
	var l []knowledge
	var o string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&x.Kind, &x.ID, &x.WorkspaceID, &x.Name, &x.Root, &x.MachineID, &x.MachineName, &l, &o, &n}, func() error {
		c := x
		c.Entries = make([]knowledgeEntry, 0, len(l))
		for _, k := range l {
			c.Entries = append(c.Entries, knowledgeEntry{knowledge: k, FullPath: c.full(k)})
		}
		out, x, l = append(out, &c), knowledgeScope{}, nil
		return nil
	})
	return out, err
}

type knownMachine struct {
	ID     uuid.UUID
	Name   string
	Online bool
}

func (s *Server) knownMachines(ctx context.Context) ([]knownMachine, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, display_name, amc_machine_connected(last_seen_at) FROM machines WHERE NOT virtual ORDER BY amc_machine_connected(last_seen_at) DESC, display_name, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[knownMachine])
}

// machinesOf says on which machines the sources of a scope are needed: that of the project,
// or for a workspace those of its projects. If no project names one, it is every machine.
func machinesOf(x *knowledgeScope, all []*knowledgeScope, machines []knownMachine) (out []knownMachine) {
	for _, m := range machines {
		if x.MachineID != nil && *x.MachineID == m.ID || x.MachineID == nil && slices.ContainsFunc(all, func(o *knowledgeScope) bool {
			return o.WorkspaceID == x.WorkspaceID && o.MachineID != nil && *o.MachineID == m.ID
		}) {
			out = append(out, m)
		}
	}
	if x.MachineID == nil && len(out) == 0 {
		return machines
	}
	return out
}

func loadChecks(ctx context.Context, q querier, machine *uuid.UUID, paths []string) (map[string][]*knowledgeCheck, error) {
	out := map[string][]*knowledgeCheck{}
	if len(paths) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT c.path, c.machine_id, m.display_name, c.checked_at, c.status, c.kind, c.documents, c.bytes, c.index_path, c.outline, c.truncated, c.reason, c.unsearched, c.searching
FROM knowledge_checks c JOIN machines m ON m.id = c.machine_id WHERE c.path = ANY($1) AND ($2::uuid IS NULL OR c.machine_id = $2) ORDER BY (c.status <> 'ok'), c.checked_at DESC`, paths, machine)
	if err != nil {
		return nil, err
	}
	var at string
	var x knowledgeCheck
	_, err = pgx.ForEachRow(rows, []any{&at, &x.MachineID, &x.MachineName, &x.CheckedAt, &x.Status, &x.Kind, &x.Documents, &x.Bytes, &x.Index, &x.Outline, &x.Truncated, &x.Reason, &x.Unsearched, &x.Searching}, func() error {
		c := x
		c.Files = filesOfDocs(c.Outline)
		out[at], x = append(out[at], &c), knowledgeCheck{}
		return nil
	})
	return out, err
}

// knowledgeOf is the overview. notes say why a machine could not be asked just now.
func (s *Server) knowledgeOf(ctx context.Context, ws *uuid.UUID, notes map[uuid.UUID]string) (*knowledgeOverview, error) {
	scopes, err := s.knowledgeScopes(ctx, s.pool, ws)
	if err != nil {
		return nil, err
	}
	machines, err := s.knownMachines(ctx)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, x := range scopes {
		for _, k := range x.Entries {
			if k.FullPath != nil {
				paths = append(paths, *k.FullPath)
			}
		}
	}
	checks, err := loadChecks(ctx, s.pool, nil, paths)
	if err != nil {
		return nil, err
	}
	need := map[*knowledgeScope][]knownMachine{}
	for _, x := range scopes {
		need[x] = machinesOf(x, scopes, machines)
		for i := range x.Entries {
			k := &x.Entries[i]
			if k.FullPath == nil {
				continue
			}
			for _, c := range checks[*k.FullPath] {
				if slices.ContainsFunc(need[x], func(m knownMachine) bool { return m.ID == c.MachineID }) {
					k.all = append(k.all, c)
				}
			}
			if len(k.all) > 0 {
				k.Check = k.all[0]
			}
		}
	}
	return &knowledgeOverview{Scopes: scopes, Issues: knowledgeIssues(scopes, need, notes)}, nil
}

// smallSource is the number of documents that need no table of contents.
const smallSource = 3

func knowledgeIssues(scopes []*knowledgeScope, need map[*knowledgeScope][]knownMachine, notes map[uuid.UUID]string) []knowledgeIssue {
	out := []knowledgeIssue{}
	type place struct {
		scope *knowledgeScope
		k     *knowledgeEntry
	}
	where := func(p place) knowledgePlace { return knowledgePlace{p.scope.Kind, p.scope.ID, p.k.Path} }
	add := func(kind, severity string, p place, other *place, detail string) {
		x := knowledgeIssue{Kind: kind, Severity: severity, knowledgePlace: where(p)}
		if other != nil {
			o := where(*other)
			x.Other = &o
		}
		if detail != "" {
			x.Detail = &detail
		}
		out = append(out, x)
	}
	together := func(a, b *knowledgeScope) bool { // the same path means the same files
		return a.WorkspaceID == b.WorkspaceID && (a.MachineID == nil || b.MachineID == nil || *a.MachineID == *b.MachineID)
	}
	var seen []place
	type copyOf struct {
		p    place
		file string
	}
	copies := map[string][]copyOf{} // by workspace, machine and content
	for _, x := range scopes {
		for i := range x.Entries {
			p := place{x, &x.Entries[i]}
			k := p.k
			good := k.Check != nil && k.Check.Status == kb.CheckOK
			switch {
			case k.Check == nil:
				why := ""
				for _, m := range need[x] {
					if why = first(why, notes[m.ID]); why == "" && !m.Online {
						why = "The machine " + m.Name + " is offline."
					}
				}
				add("unchecked", "hint", p, nil, why)
			case !good:
				severity := "error"
				if k.Check.Status == kb.CheckEmpty {
					severity = "warning"
				}
				add(k.Check.Status, severity, p, nil, first(deref(k.Check.Reason), "On "+k.Check.MachineName))
			default:
				for _, c := range k.all {
					if c.Status != kb.CheckOK { // it works on another machine
						add(c.Status, "warning", p, nil, "On "+c.MachineName)
					}
				}
			}
			if k.About == "" {
				add("no_about", "hint", p, nil, "")
			}
			if good && k.Check.Index == nil && deref(k.Check.Kind) == kb.KindDirectory && k.Check.Documents > smallSource {
				add("no_index", "hint", p, nil, "")
			}
			if k.FullPath == nil {
				continue
			}
			for _, o := range seen {
				if !together(x, o.scope) {
					continue
				}
				switch a, b := *k.FullPath, *o.k.FullPath; {
				case a == b:
					add("duplicate_path", "warning", p, &o, "")
				case inRoots(a, []string{b}):
					add("nested", "hint", p, &o, "")
				case inRoots(b, []string{a}):
					add("nested", "hint", o, &p, "")
				}
			}
			seen = append(seen, p)
			if good {
				for _, d := range k.Check.Outline {
					if d.SHA256 != "" && d.Bytes > 0 {
						file := *k.FullPath
						if d.Path != "" && deref(k.Check.Kind) != kb.KindFile {
							file = path.Join(file, d.Path)
						}
						key := x.WorkspaceID.String() + k.Check.MachineID.String() + d.SHA256
						if !slices.ContainsFunc(copies[key], func(c copyOf) bool { return c.file == file }) {
							copies[key] = append(copies[key], copyOf{p, file})
						}
					}
				}
			}
		}
	}
	// One line per pair of sources, however many documents they have in common.
	type pair struct{ a, b *knowledgeEntry }
	type common struct {
		a, b place
		text string
		n    int
	}
	pairs := map[pair]*common{}
	var order []*common
	for _, key := range sortedKeys(copies) {
		l := copies[key]
		for _, c := range l[1:] {
			id := pair{c.p.k, l[0].p.k}
			if pairs[id] == nil {
				pairs[id] = &common{a: c.p, b: l[0].p, text: c.file + " = " + l[0].file}
				order = append(order, pairs[id])
			}
			pairs[id].n++
		}
	}
	for _, c := range order {
		if c.n > 1 {
			c.text += " (+" + itoa(c.n-1) + ")"
		}
		add("duplicate_content", "warning", c.a, &c.b, c.text)
	}
	rank := map[string]int{"error": 0, "warning": 1, "hint": 2}
	slices.SortStableFunc(out, func(a, b knowledgeIssue) int { return cmp.Compare(rank[a.Severity], rank[b.Severity]) })
	return out
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func queryID(r *http.Request, name string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, invalidField(name, name+" must be a UUID")
	}
	return &id, nil
}

func (s *Server) getKnowledge(w http.ResponseWriter, r *http.Request) error {
	ws, err := queryID(r, "workspace_id")
	if err != nil {
		return err
	}
	out, err := s.knowledgeOf(r.Context(), ws, nil)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) checkKnowledge(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		WorkspaceID uuid.UUID  `json:"workspace_id"`
		MachineID   *uuid.UUID `json:"machine_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	ctx := r.Context()
	scopes, err := s.knowledgeScopes(ctx, s.pool, &in.WorkspaceID)
	if err != nil {
		return err
	}
	if len(scopes) == 0 {
		return invalidField("workspace_id", "This workspace does not exist")
	}
	machines, err := s.knownMachines(ctx)
	if err != nil {
		return err
	}
	paths := map[uuid.UUID][]string{}
	for _, x := range scopes {
		for _, m := range machinesOf(x, scopes, machines) {
			if in.MachineID != nil && *in.MachineID != m.ID {
				continue
			}
			for _, k := range x.Entries {
				if k.FullPath != nil && !slices.Contains(paths[m.ID], *k.FullPath) {
					paths[m.ID] = append(paths[m.ID], *k.FullPath)
				}
			}
		}
	}
	notes := s.look(ctx, machines, paths)
	if err := ctx.Err(); err != nil {
		return err
	}
	s.auditRequest(r, "knowledge.check", "workspace", in.WorkspaceID, map[string]any{"machines": len(paths)})
	out, err := s.knowledgeOf(ctx, &in.WorkspaceID, notes)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

// look asks machines about paths, all at the same time, and keeps what they say. The result
// says why a machine gave no answer.
func (s *Server) look(ctx context.Context, machines []knownMachine, paths map[uuid.UUID][]string) map[uuid.UUID]string {
	notes := map[uuid.UUID]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, m := range machines {
		l := paths[m.ID]
		if len(l) == 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for part := range slices.Chunk(l, 50) {
				if err := s.lookAt(ctx, m.ID, part); err != nil {
					why := "The machine " + m.Name + " could not be asked."
					if e := new(apiError); errors.As(err, &e) {
						why = m.Name + ": " + e.Message
					} else if ctx.Err() == nil {
						s.log.Error("cannot check knowledge", "machine", m.ID, "error", err)
					}
					mu.Lock()
					notes[m.ID] = why
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	s.changed("knowledge")
	return notes
}

var checkStates = []string{kb.CheckOK, kb.CheckMissing, kb.CheckOutside, kb.CheckEmpty, kb.CheckSecret, kb.CheckUnreadable}

const maxOutline = 2000

func (s *Server) lookAt(ctx context.Context, machine uuid.UUID, paths []string) error {
	a, _, err := s.askMachine(ctx, machine, kb.Request{Op: kb.OpCheck, Paths: paths}, "")
	if err != nil {
		return err
	}
	if a.Checks == nil {
		return incomplete("check")
	}
	b := &pgx.Batch{}
	for _, c := range a.Checks {
		if !slices.Contains(paths, c.Path) || !slices.Contains(checkStates, c.Status) {
			continue // not what was asked
		}
		if c.Kind != nil && *c.Kind != kb.KindDirectory && *c.Kind != kb.KindFile {
			c.Kind = nil
		}
		if len(c.Outline) > maxOutline {
			c.Outline, c.Truncated = c.Outline[:maxOutline], true
		}
		for i := range c.Outline {
			c.Outline[i].Title = clean(c.Outline[i].Title, 200)
		}
		b.Queue(`INSERT INTO knowledge_checks (machine_id, path, status, kind, documents, bytes, index_path, outline, truncated, reason, checked_at, unsearched, searching) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, nullif($10, ''), now(), $11, $12)
ON CONFLICT (machine_id, md5(path)) DO UPDATE SET status = excluded.status, kind = excluded.kind, documents = excluded.documents, bytes = excluded.bytes, index_path = excluded.index_path,
 outline = excluded.outline, truncated = excluded.truncated, reason = excluded.reason, checked_at = excluded.checked_at, unsearched = excluded.unsearched, searching = excluded.searching`,
			machine, c.Path, c.Status, c.Kind, c.Documents, c.Bytes, c.Index, orEmpty(c.Outline), c.Truncated, clean(c.Reason, 500), max(0, c.Unsearched), c.Searching)
	}
	return s.pool.SendBatch(ctx, b).Close()
}

// readable refuses a place that is not below a source of a workspace or a project.
func (s *Server) readable(ctx context.Context, machine uuid.UUID, at string) error {
	if !isAbs(at) || strings.ContainsRune(at, 0) || len(at) > 4000 {
		return invalidField("path", "Give a full path")
	}
	scopes, err := s.knowledgeScopes(ctx, s.pool, nil)
	if err != nil {
		return err
	}
	for _, x := range scopes {
		if x.MachineID != nil && *x.MachineID != machine {
			continue
		}
		for _, k := range x.Entries {
			if k.FullPath != nil && inRoots(at, []string{*k.FullPath}) {
				return nil
			}
		}
	}
	return &apiError{Status: 403, Code: "forbidden", Message: "This is not below a source of knowledge."}
}

func (s *Server) knowledgePlaceOf(r *http.Request) (machine uuid.UUID, at string, err error) {
	id, err := queryID(r, "machine_id")
	if err != nil {
		return machine, "", err
	}
	if id == nil {
		return machine, "", invalidField("machine_id", "machine_id is required")
	}
	at = r.URL.Query().Get("path")
	if at != "" {
		at = path.Clean(at)
	}
	return *id, at, s.readable(r.Context(), *id, at)
}

func (s *Server) knowledgeFolder(w http.ResponseWriter, r *http.Request) error {
	machine, at, err := s.knowledgePlaceOf(r)
	if err != nil {
		return err
	}
	n, err := numbers(r, "offset")
	if err != nil {
		return err
	}
	sources, err := s.sourcesAt(r.Context(), machine, at)
	if err != nil {
		return err
	}
	a, _, err := s.askMachine(r.Context(), machine, kb.Request{Op: kb.OpList, Path: at, Sources: sources, Offset: int(min(n[0], 1<<30))}, "")
	if err != nil {
		return err
	}
	if a.List == nil {
		return incomplete("list")
	}
	a.List.Entries = orEmpty(a.List.Entries)
	writeJSON(w, 200, a.List)
	return nil
}

func (s *Server) knowledgeDocument(w http.ResponseWriter, r *http.Request) error {
	machine, at, err := s.knowledgePlaceOf(r)
	if err != nil {
		return err
	}
	n, err := numbers(r, "from_line", "from_offset", "lines")
	if err != nil {
		return err
	}
	if slices.Max(n) > 0 {
		return s.knowledgePart(w, r, machine, at, n)
	}
	d, err := s.readDocument(r.Context(), machine, at)
	if err != nil {
		return err
	}
	var sum *string
	if d.SHA256 != "" {
		sum = &d.SHA256
	}
	writeJSON(w, 200, map[string]any{"path": d.Path, "name": d.Name, "bytes": d.Bytes, "sha256": sum, "mime": d.Mime, "text": d.Text, "truncated": d.Truncated, "excluded": d.Excluded})
	return nil
}

// readDocument reads one document. The machine keeps secrets back; this looks once more.
func (s *Server) readDocument(ctx context.Context, machine uuid.UUID, at string) (*kb.ReadAnswer, error) {
	a, _, err := s.askMachine(ctx, machine, kb.Request{Op: kb.OpRead, Path: at}, "")
	if err != nil {
		return nil, err
	}
	if a.Read == nil {
		return nil, incomplete("read")
	}
	d := a.Read
	if d.Excluded == nil {
		if why, bad := kb.SecretName(path.Base(at)); bad {
			d.Excluded = &kb.Excluded{Path: at, Reason: kb.ReasonSecretName, Detail: why}
		} else if d.Text != nil {
			if why, bad := kb.SecretContent(path.Base(at), []byte(*d.Text)); bad {
				d.Excluded = &kb.Excluded{Path: at, Reason: kb.ReasonSecretContent, Detail: why}
			}
		}
	}
	if d.Excluded != nil {
		d.Text = nil
	}
	return d, nil
}

// --- keeping what an older client does not know ---

type sentSources []map[string]json.RawMessage

// keep takes title, group and first over from the saved source with the same path when the
// request does not name them, because an older client sends only path and about.
func (l sentSources) keep(now, old []knowledge) {
	for i := range now {
		if i >= len(l) {
			return
		}
		at := slices.IndexFunc(old, func(o knowledge) bool { return path.Clean(o.Path) == path.Clean(strings.TrimSpace(now[i].Path)) })
		if at < 0 {
			continue
		}
		if _, ok := l[i]["title"]; !ok {
			now[i].Title = old[at].Title
		}
		if _, ok := l[i]["group"]; !ok {
			now[i].Group = old[at].Group
		}
		if _, ok := l[i]["first"]; !ok {
			now[i].First = old[at].First
		}
	}
}
