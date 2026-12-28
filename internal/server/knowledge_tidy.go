package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/task"
	"missioncontrol/providers/contracts"

	kb "missioncontrol/internal/knowledge"
)

// Tidying a source with an AI has four steps, and a person takes each: the texts are listed,
// they go to the AI, its proposal is shown, and it is carried out. The AI has no tools and
// only plans; package knowledge moves the lines.

const tidyTitle = "Tidy knowledge"

const tidySQL = `SELECT jsonb_build_object('id', id, 'status', status, 'target', jsonb_build_object('kind', target_kind, 'id', target_id), 'path', path, 'machine_id', machine_id,
 'machine_name', (SELECT display_name FROM machines m WHERE m.id = machine_id), 'folder', folder, 'note', note, 'provider', provider, 'model', model, 'files', files, 'bytes', bytes, 'excluded', excluded,
 'error', error, 'unsure', status = 'FAILED' AND coalesce((SELECT c.unsure AND c.status = 'FAILED' FROM knowledge_changes c WHERE c.id = change_id), false), 'task_id', task_id, 'change_id', change_id, 'digest', digest, 'created_at', created_at, 'updated_at', updated_at, 'proposal', proposal) FROM knowledge_tidies`

// A proposal that is over keeps what was done, not the texts.
const tidyForget = `texts = NULL, change = NULL, updated_at = now(), proposal = CASE WHEN proposal IS NOT NULL THEN jsonb_set(proposal, '{changes}',
 (SELECT coalesce(jsonb_agg(c || '{"diff": "", "truncated": true}'), '[]') FROM jsonb_array_elements(proposal -> 'changes') c)) END`

func (s *Server) listTidies(w http.ResponseWriter, r *http.Request) error {
	wh := &where{}
	wh.uuid(r.URL.Query(), "workspace_id", "workspace_id = ?")
	if wh.err != nil {
		return wh.err
	}
	return s.sendList(w, r, tidySQL+wh.sql()+` ORDER BY created_at DESC, id LIMIT 20`, wh.args...)
}

func (s *Server) sendTidy(w http.ResponseWriter, r *http.Request, code int, id uuid.UUID) error {
	return s.sendOneCode(w, r, code, tidySQL+` WHERE id = $1`, id)
}

func (s *Server) getTidy(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendTidy(w, r, 200, id)
}

func (s *Server) prepareTidy(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Target    knowledgeTarget `json:"target"`
		Path      string          `json:"path"`
		MachineID *uuid.UUID      `json:"machine_id"`
		Note      string          `json:"note"`
		Language  string          `json:"language"`
		Provider  string          `json:"provider"`
		Model     string          `json:"model"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.Language != "" && in.Language != "en" && in.Language != "vi" {
		return invalidField("language", "The language is en or vi")
	}
	if err := errors.Join(short("note", in.Note, 4000, false), checkModel("model", in.Model, "")); err != nil {
		return err
	}
	if s.cfg.DataDir == "" {
		return errNoData // it could not be applied
	}
	ctx := r.Context()
	x, err := s.knowledgeTargetOf(ctx, in.Target)
	if err != nil {
		return err
	}
	all, err := s.knowledgeOf(ctx, &x.WorkspaceID, nil)
	if err != nil {
		return err
	}
	x = all.Scopes[slices.IndexFunc(all.Scopes, func(o *knowledgeScope) bool { return o.Kind == in.Target.Kind && o.ID == in.Target.ID })]
	i := slices.IndexFunc(x.Entries, func(k knowledgeEntry) bool {
		return k.FullPath != nil && in.Path != "" && (k.Path == in.Path || *k.FullPath == path.Clean(in.Path))
	})
	if i < 0 {
		return invalidField("path", "This is not a source here")
	}
	k := &x.Entries[i]
	if k.Check != nil && deref(k.Check.Kind) == kb.KindFile {
		return invalidField("path", "Only a folder can be tidied")
	}
	machines, err := s.knownMachines(ctx)
	if err != nil {
		return err
	}
	need := machinesOf(x, all.Scopes, machines)
	if in.MachineID != nil {
		need = slices.DeleteFunc(slices.Clone(need), func(m knownMachine) bool { return m.ID != *in.MachineID })
		if len(need) == 0 {
			return invalidField("machine_id", "This source is not used on this machine")
		}
	}
	m := machineFor(k, need)
	if m == nil {
		return askFailed(codeOffline, "The machine is offline.")
	}
	t, err := s.pickTarget(ctx, "", &m.ID, in.Provider, needsAssistant)
	if err != nil {
		return err
	}
	model := modelFor(contracts.Descriptor{Models: t.Models}, first(in.Model, "@balanced"))

	unhurried(w)
	zip, err := s.collect(ctx, m.ID, []kb.CollectSource{{Key: "s1", Scope: x.Kind, Source: kb.Source{Path: *k.FullPath, About: k.About, Title: k.Title, Group: k.Group, First: k.First}}}, true, nil)
	if err != nil {
		return err
	}
	defer zip.remove()
	done, err := s.large(ctx)
	if err != nil {
		return err
	}
	defer done()
	pkg, closed, err := zip.open(ctx)
	if err != nil {
		return err
	}
	defer closed()
	texts, files, size := []kb.TextFile{}, []knowledgeFile{}, int64(0)
	excluded := orEmpty(pkg.Excluded)
	for i := range pkg.Files {
		f := &pkg.Files[i]
		why := ""
		var data []byte
		switch {
		case !kb.IsText(f.Doc.Path):
			why = kb.ReasonType
		case f.Bytes > kb.MaxText:
			why = kb.ReasonTooLarge
		default:
			if size += f.Bytes; size > kb.MaxTidy {
				continue // too much for one prompt, so the texts are not needed
			}
			if data, err = f.Load(kb.MaxText); err != nil {
				return err
			}
			if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
				why, size = kb.ReasonType, size-f.Bytes
			}
		}
		if why != "" {
			excluded = append(excluded, kb.Excluded{Path: f.Doc.Path, Reason: why})
			continue
		}
		texts = append(texts, kb.TextFile{Path: f.Doc.Path, Text: string(data)})
		files = append(files, knowledgeFile{f.Doc.Path, f.Title, f.Bytes})
	}
	if size > kb.MaxTidy {
		return conflict("This source cannot be tidied: these documents are too much for one go (%d KB, at most %d KB); choose a smaller folder.", size>>10, kb.MaxTidy>>10)
	}
	if _, err := kb.TidyPrompt(texts, in.Note, in.Language); err != nil {
		return conflict("This source cannot be tidied: %s.", clean(err.Error(), 500))
	}
	raw, err := json.Marshal(texts)
	if err != nil {
		return err
	}
	id := uuid.New()
	if _, err := s.pool.Exec(ctx, `INSERT INTO knowledge_tidies (id, workspace_id, target_kind, target_id, machine_id, path, folder, note, language, provider, model, status, files, bytes, excluded, texts, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, nullif($11, ''), 'PREPARED', $12, $13, $14, $15, $16)`,
		id, x.WorkspaceID, x.Kind, x.ID, m.ID, k.Path, *k.FullPath, strings.TrimSpace(in.Note), in.Language, t.Provider, model, files, size, excluded, raw, who(ctx).Name); err != nil {
		return err
	}
	s.auditRequest(r, "knowledge.tidy_prepare", x.Kind, x.ID, map[string]any{"tidy_id": id, "files": len(files), "bytes": size, "excluded": len(excluded)})
	s.changed("knowledge")
	return s.sendTidy(w, r, 201, id)
}

func (s *Server) startTidy(w http.ResponseWriter, r *http.Request) error {
	if err := personGuard(r, "Only a person sends documents to an AI here. Use the app or an admin token."); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	var ws, machine uuid.UUID
	var provider, model string
	err = s.pool.QueryRow(ctx, `UPDATE knowledge_tidies SET status = 'RUNNING', error = NULL, updated_at = now() WHERE id = $1 AND status = 'PREPARED' RETURNING workspace_id, machine_id, provider, coalesce(model, '')`, id).
		Scan(&ws, &machine, &provider, &model)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.tidyIs(ctx, id, "It can be started only once, while it is prepared.")
	} else if err != nil {
		return err
	}
	ex, err := s.runTidy(ctx, id, taskInput{Title: tidyTitle, WorkspaceID: &ws, assistant: true, hidden: true, origin: "created", status: task.Ready, basis: "user",
		ExecConfig: &execConfig{Provider: provider, MachineID: &machine, Model: model, AcceptProviderResult: true, MaxDurationSec: 1800}})
	if err != nil {
		return err
	}
	s.auditRequest(r, "knowledge.tidy_start", "knowledge_tidy", id, map[string]any{"execution_id": ex, "provider": provider})
	s.changed("knowledge")
	return s.sendTidy(w, r, 200, id)
}

func (s *Server) runTidy(ctx context.Context, id uuid.UUID, in taskInput) (ex uuid.UUID, err error) {
	t, err := s.newTask(ctx, in)
	made := err == nil
	if made {
		if _, err = s.pool.Exec(ctx, `UPDATE knowledge_tidies SET task_id = $2 WHERE id = $1`, id, t); err == nil {
			ex, err = s.queueExecution(ctx, t, nil)
		}
	}
	if err == nil {
		return ex, nil
	}
	_, rerr := s.pool.Exec(ctx, `UPDATE knowledge_tidies SET status = 'PREPARED', task_id = NULL, updated_at = now() WHERE id = $1 AND status = 'RUNNING'`, id)
	if made {
		_, derr := s.pool.Exec(ctx, `DELETE FROM tasks WHERE id = $1 AND hidden`, t)
		rerr = errors.Join(rerr, derr)
	}
	if rerr != nil {
		s.log.Error("cannot take a proposal back", "tidy", id, "error", rerr)
	}
	return ex, err
}

// tidyIs says why a step is not possible now.
func (s *Server) tidyIs(ctx context.Context, id uuid.UUID, what string) error {
	var status string
	if err := s.pool.QueryRow(ctx, `SELECT status FROM knowledge_tidies WHERE id = $1`, id).Scan(&status); err != nil {
		return err
	}
	return conflict("This proposal is %s. %s", status, what)
}

// equipTidy writes the prompt of the hidden task. The texts are nowhere else but in the
// proposal and the run. The run has no tools at all.
func equipTidy(ctx context.Context, q querier, spec *contracts.ExecSpec, taskID uuid.UUID, resume bool) error {
	var raw []byte
	var note, language string
	err := q.QueryRow(ctx, `SELECT texts, note, language FROM knowledge_tidies WHERE task_id = $1 AND status = 'RUNNING' AND texts IS NOT NULL`, taskID).Scan(&raw, &note, &language)
	if resume || errors.Is(err, pgx.ErrNoRows) {
		return conflict("Mission Control uses this task itself. It cannot be continued.")
	} else if err != nil {
		return err
	}
	var texts []kb.TextFile
	if err := json.Unmarshal(raw, &texts); err != nil {
		return err
	}
	spec.Isolated, spec.Instructions = true, ""
	spec.Prompt, err = kb.TidyPrompt(texts, note, language)
	return err
}

type tidyOperation struct {
	Kind string   `json:"kind"`
	From []string `json:"from"`
	To   []string `json:"to"`
	Why  string   `json:"why"`
}

type tidyProposal struct {
	Summary    string          `json:"summary"`
	Source     kb.TidySource   `json:"source"`
	Operations []tidyOperation `json:"operations"`
	Documents  []kb.TidyDoc    `json:"documents"`
	Changes    []kb.FileChange `json:"changes"`
}

// proposalOf turns the answer of the AI into a proposal and the change that it stands for.
func proposalOf(folder string, raw []byte, answer string) (*tidyProposal, *kb.Change, error) {
	var texts []kb.TextFile
	if err := json.Unmarshal(raw, &texts); err != nil {
		return nil, nil, errors.New("the texts are not there any more")
	}
	plan, err := kb.ParseTidy(answer)
	if err != nil {
		return nil, nil, err
	}
	res, err := kb.ApplyTidy(texts, plan)
	if err != nil {
		return nil, nil, err
	}
	c := &kb.Change{ID: uuid.New(), Folder: folder, Writes: res.Writes, Deletes: res.Deletes}
	if err := c.Check(); err != nil {
		return nil, nil, err
	}
	p := &tidyProposal{Summary: plan.Summary, Source: res.Source, Operations: []tidyOperation{}, Documents: orEmpty(res.Documents), Changes: orEmpty(res.Changes)}
	for _, o := range plan.Operations {
		x := tidyOperation{Kind: o.Kind, From: orEmpty(o.From), To: []string{}, Why: o.Why}
		for _, t := range o.To {
			x.To = append(x.To, t.Path)
		}
		p.Operations = append(p.Operations, x)
	}
	return p, c, nil
}

// settleTidies takes over the answers of runs that ended. All it needs is in the database,
// so a restart changes nothing.
func (s *Server) settleTidies(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT y.id, y.task_id, y.folder, y.texts, y.updated_at < now() - interval '1 minute', coalesce(e.status, ''), coalesce(e.result, ''), coalesce(nullif(e.status_reason, ''), e.error, '')
FROM knowledge_tidies y LEFT JOIN LATERAL (SELECT * FROM executions e WHERE e.task_id = y.task_id ORDER BY e.attempt DESC LIMIT 1) e ON true
WHERE y.status = 'RUNNING' AND coalesce(e.status, '') NOT IN ('QUEUED', 'DISPATCHED', 'RUNNING')`)
	if err != nil {
		return err
	}
	type ended struct {
		ID                     uuid.UUID
		Task                   *uuid.UUID
		Folder                 string
		Texts                  []byte
		Old                    bool
		Status, Result, Reason string
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ended])
	if err != nil {
		return err
	}
	var errs []error
	for _, x := range l {
		if x.Status == "" { // the server stopped before the run was there
			if x.Old {
				_, err := s.pool.Exec(ctx, `WITH back AS (UPDATE knowledge_tidies SET status = 'PREPARED', task_id = NULL, updated_at = now() WHERE id = $1 AND status = 'RUNNING' RETURNING id)
DELETE FROM tasks WHERE id = $2 AND hidden AND EXISTS (SELECT 1 FROM back)`, x.ID, x.Task)
				errs = append(errs, err)
				s.changed("knowledge")
			}
			continue
		}
		why := ""
		var p *tidyProposal
		var c *kb.Change
		if x.Status != string(task.Completed) {
			why = "The run of the AI ended without an answer: " + first(x.Reason, x.Status)
		} else if p, c, err = proposalOf(x.Folder, x.Texts, x.Result); err != nil {
			why = "There is no usable proposal: " + err.Error()
		}
		if why != "" {
			_, err = s.pool.Exec(ctx, `UPDATE knowledge_tidies SET status = 'FAILED', error = $2, `+tidyForget+` WHERE id = $1 AND status = 'RUNNING'`, x.ID, clean(why, 800))
		} else {
			raw, merr := json.Marshal(c)
			if merr != nil {
				return merr
			}
			_, err = s.pool.Exec(ctx, `UPDATE knowledge_tidies SET status = 'READY', proposal = $2, change = $3, digest = $4, texts = NULL, updated_at = now() WHERE id = $1 AND status = 'RUNNING'`,
				x.ID, p, raw, digestOf(x.Folder, p, c.Writes, c.Deletes))
		}
		if err == nil && x.Task != nil {
			err = s.scrub(ctx, *x.Task)
		}
		errs = append(errs, err)
		s.changed("knowledge")
	}
	return errors.Join(errs...)
}

// scrub removes the documents that a hidden task left in the records of its run. What it
// used stays, because it counts.
func (s *Server) scrub(ctx context.Context, taskID uuid.UUID) error {
	const texts = `'{text,result,title,error,description,activity,content,input,output,output_excerpt}'::text[]`
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var hidden bool
		if err := tx.QueryRow(ctx, `SELECT hidden FROM tasks WHERE id = $1 FOR UPDATE`, taskID).Scan(&hidden); errors.Is(err, pgx.ErrNoRows) || err == nil && !hidden {
			return nil
		} else if err != nil {
			return err
		}
		const sessions = `(SELECT session_id FROM executions WHERE task_id = $1)`
		for _, q := range []string{
			`UPDATE executions SET spec = spec || '{"prompt": ""}', result = NULL, error = NULL WHERE task_id = $1 AND (spec ->> 'prompt' <> '' OR result IS NOT NULL OR error IS NOT NULL)`,
			`UPDATE tasks SET result = NULL, error = NULL WHERE id = $1`,
			`UPDATE sessions SET title = '` + tidyTitle + `', first_prompt = NULL WHERE id IN ` + sessions,
			`UPDATE agents SET result = NULL, error = NULL, activity = NULL, description = NULL WHERE session_id IN ` + sessions,
			`DELETE FROM artifacts WHERE session_id IN ` + sessions,
			`DELETE FROM notifications WHERE link = '/tasks/' || $1::uuid`,
			`UPDATE events SET payload = payload - ` + texts + `, summary = '` + tidyTitle + `', raw = NULL
 WHERE (session_id IN ` + sessions + ` OR execution_id IN (SELECT id FROM executions WHERE task_id = $1)) AND (raw IS NOT NULL OR payload ?| ` + texts + `)`,
		} {
			if _, err := tx.Exec(ctx, q, taskID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) applyTidy(w http.ResponseWriter, r *http.Request) error {
	if err := personGuard(r, "Only a person applies a proposal. Use the app or an admin token."); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Digest string `json:"digest"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	ctx := r.Context()
	var status, digest, folder string
	var raw []byte
	var p *tidyProposal
	var machine uuid.UUID
	var t knowledgeTarget
	var busy bool
	if err := s.pool.QueryRow(ctx, `SELECT status, coalesce(digest, ''), folder, change, proposal, machine_id, target_kind, target_id, change_id IS NOT NULL FROM knowledge_tidies WHERE id = $1`, id).
		Scan(&status, &digest, &folder, &raw, &p, &machine, &t.Kind, &t.ID, &busy); err != nil {
		return err
	}
	switch {
	case status != "READY" || p == nil:
		return s.tidyIs(ctx, id, "Only one that is READY can be applied.")
	case busy:
		return conflict("This proposal is being applied already.")
	case digest != in.Digest:
		return changedSince("This is not the proposal that you saw. Look at it again.")
	}
	var c kb.Change
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	x, err := s.knowledgeTargetOf(ctx, t)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(x.Entries, func(k knowledgeEntry) bool { return deref(k.FullPath) == folder })
	if i < 0 {
		return changedSince("This source is not in the list any more.")
	}
	unhurried(w)
	if err := s.unchanged(ctx, machine, &c); err != nil {
		return err
	}
	writes, deletes := len(c.Writes), len(c.Deletes)
	change := knowledgeChange{Uses: []string{folder}, Kind: "tidy", Workspace: x.WorkspaceID, Target: t, Machine: machine, Tidy: &id}
	old := x.Entries[i].knowledge
	change.Name = first(old.Title, path.Base(folder))
	now := merged(old, knowledge{Title: clean(p.Source.Title, 200), About: clean(p.Source.About, 1000), Group: clean(p.Source.Group, 100)}, true)
	if now != old {
		change.Sources = []sourceChange{{&old, now}}
	}
	done, err := s.beginChange(ctx, change, &c)
	if err != nil {
		return err
	}
	s.auditRequest(r, "knowledge.tidy_apply", t.Kind, t.ID, map[string]any{"tidy_id": id, "change_id": done, "machine_id": machine, "folder": folder, "writes": writes, "deletes": deletes})
	return s.sendTidy(w, r, 200, id)
}

// unchanged asks whether the files are still those that a change was made for. The machine
// checks the same again when it writes.
func (s *Server) unchanged(ctx context.Context, machine uuid.UUID, c *kb.Change) error {
	want := map[string]*string{}
	var paths []string
	for _, x := range c.Writes {
		want[x.Path], paths = x.Expect, append(paths, x.Path)
	}
	for _, x := range c.Deletes {
		want[x.Path], paths = &x.Expect, append(paths, x.Path)
	}
	if len(paths) == 0 {
		return nil
	}
	there, err := s.statAll(ctx, machine, c.Folder, paths)
	if err != nil {
		return err
	}
	for _, at := range paths {
		f, ok := there[at]
		if !ok {
			return incomplete("stat")
		}
		if f.Refused != nil {
			return conflict("The machine does not let %s be changed: %s", at, clean(*f.Refused, 300))
		}
		if e := want[at]; (e == nil) != (f.SHA256 == nil) || e != nil && *e != *f.SHA256 {
			return changedSince("The file " + at + " changed since the proposal. Prepare a new one.")
		}
	}
	return nil
}

func (s *Server) discardTidy(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.endTidy(r.Context(), id, "DISCARDED", ""); err != nil {
		return err
	}
	s.auditRequest(r, "knowledge.tidy_discard", "knowledge_tidy", id, nil)
	return s.sendTidy(w, r, 200, id)
}

// endTidy ends a proposal that was not applied, with its run and its texts.
func (s *Server) endTidy(ctx context.Context, id uuid.UUID, status, why string) error {
	ctx = context.WithoutCancel(ctx)
	var t *uuid.UUID
	err := s.pool.QueryRow(ctx, `UPDATE knowledge_tidies SET status = $2, error = coalesce(nullif($3, ''), error), texts = NULL, change = NULL, proposal = NULL, digest = NULL, updated_at = now()
 WHERE id = $1 AND (status IN ('PREPARED', 'RUNNING', 'READY') AND change_id IS NULL OR status = 'FAILED') RETURNING task_id`, id, status, why).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.tidyIs(ctx, id, "It cannot be discarded now.")
	} else if err != nil {
		return err
	}
	s.changed("knowledge")
	if t == nil {
		return nil
	}
	var ex uuid.UUID
	err = s.pool.QueryRow(ctx, `SELECT id FROM executions WHERE task_id = $1 AND status IN ('QUEUED', 'DISPATCHED', 'RUNNING') AND cancel_requested_at IS NULL`, t).Scan(&ex)
	if err == nil {
		if err := s.actAs(ctx, "Mission Control", s.cancelExecution, "POST", ex, nil, nil); err != nil {
			s.log.Warn("cannot cancel the run of a proposal", "tidy", id, "error", err)
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return s.scrub(ctx, *t)
}

// expireTidies ends proposals that nobody used for a day. Events of a run can arrive late,
// so the records of the last days are cleaned again.
func (s *Server) expireTidies(ctx context.Context) error {
	l, err := s.pool.Query(ctx, `SELECT id, status = 'FAILED' FROM knowledge_tidies WHERE (status IN ('PREPARED', 'RUNNING', 'READY') AND change_id IS NULL OR status = 'FAILED' AND change_id IS NOT NULL) AND updated_at < now() - interval '1 day'`)
	if err != nil {
		return err
	}
	type unused struct {
		ID     uuid.UUID
		Failed bool
	}
	old, err := pgx.CollectRows(l, pgx.RowToStructByPos[unused])
	if err != nil {
		return err
	}
	var errs []error
	for _, x := range old {
		why := "It was not used within a day, so its copies of the documents were deleted."
		if x.Failed {
			why = "" // its own error says more
		}
		errs = append(errs, s.endTidy(ctx, x.ID, "DISCARDED", why))
	}
	if l, err = s.pool.Query(ctx, `SELECT task_id FROM knowledge_tidies WHERE status <> 'RUNNING' AND task_id IS NOT NULL AND updated_at > now() - interval '3 days'`); err != nil {
		return err
	}
	done, err := pgx.CollectRows(l, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, t := range done {
		errs = append(errs, s.scrub(ctx, t))
	}
	return errors.Join(errs...)
}
