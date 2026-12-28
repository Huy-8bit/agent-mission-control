package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	kb "missioncontrol/internal/knowledge"
)

// The knowledge tools of the assistant. It reads what is registered, and can add one
// document after a person said yes. It has no tool to tidy, to import or to undo.

const (
	readChars  = 40_000 // of a document in one answer
	listedDocs = 40     // documents that are named per source
)

func (x *assist) listKnowledge() (any, error) {
	ws := x.a.WorkspaceID
	if x.a.ProjectID != nil {
		if err := x.s.pool.QueryRow(x.ctx, `SELECT workspace_id FROM projects WHERE id = $1`, x.a.ProjectID).Scan(&ws); err != nil {
			return nil, refError(err, "project_id", "This project does not exist")
		}
	}
	all, err := x.s.knowledgeOf(x.ctx, ws, nil)
	if err != nil {
		return nil, err
	}
	places := []map[string]any{}
	for _, c := range all.Scopes {
		if len(c.Entries) == 0 || x.a.ProjectID != nil && c.Kind == ofProject && c.ID != *x.a.ProjectID {
			continue
		}
		sources := []map[string]any{}
		for _, k := range c.Entries {
			m := map[string]any{"path": k.FullPath, "title": k.Title, "about": k.About, "group": k.Group, "read_first": k.First, "state": "unchecked"}
			if h := k.Check; h != nil {
				m["state"], m["machine_id"], m["machine"], m["checked_at"], m["kind"], m["documents"], m["index"] = h.Status, h.MachineID, h.MachineName, h.CheckedAt, h.Kind, h.Documents, h.Index
				m["outline"] = h.Files[:min(len(h.Files), listedDocs)]
			}
			sources = append(sources, m)
		}
		places = append(places, map[string]any{"kind": c.Kind, "id": c.ID, "workspace_id": c.WorkspaceID, "name": c.Name, "machine_id": c.MachineID, "sources": sources})
	}
	return map[string]any{"places": places, "issues": all.Issues[:min(len(all.Issues), 50)]}, nil
}

func (x *assist) readKnowledge() (any, error) {
	if x.a.Path == "" {
		return nil, invalidField("path", "Give the full path of a document. See list_knowledge")
	}
	at, machine := path.Clean(x.a.Path), x.a.MachineID
	if machine == uuid.Nil {
		m, err := x.machineOfPath(at)
		if err != nil {
			return nil, err
		}
		machine = m
	}
	if err := x.s.readable(x.ctx, machine, at); err != nil {
		return nil, err
	}
	if x.a.FromLine > 0 || x.a.Lines > 0 {
		return x.readLines(machine, at)
	}
	d, err := x.s.readDocument(x.ctx, machine, at)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"path": d.Path, "bytes": d.Bytes, "excluded": d.Excluded, "truncated": d.Truncated}
	if d.Text != nil {
		r := []rune(*d.Text)
		from := min(max(x.a.From, 0), len(r))
		to := min(from+readChars, len(r))
		out["text"], out["from"], out["truncated"] = string(r[from:to]), from, d.Truncated || to < len(r)
		if to < len(r) {
			out["next_from"] = to
		}
	} else if d.Excluded == nil {
		out["note"] = "This document has no text that can be read here."
	}
	return out, nil
}

// machineOfPath finds the machine that has a document below a source.
func (x *assist) machineOfPath(at string) (uuid.UUID, error) {
	all, err := x.s.knowledgeOf(x.ctx, nil, nil)
	if err != nil {
		return uuid.Nil, err
	}
	machines, err := x.s.knownMachines(x.ctx)
	if err != nil {
		return uuid.Nil, err
	}
	for _, c := range all.Scopes {
		for i := range c.Entries {
			if k := &c.Entries[i]; k.FullPath != nil && inRoots(at, []string{*k.FullPath}) {
				if m := machineFor(k, machinesOf(c, all.Scopes, machines)); m != nil {
					return m.ID, nil
				}
			}
		}
	}
	return uuid.Nil, conflict("No connected machine has a source of knowledge with this path. See list_knowledge.")
}

// addKnowledge writes one document. It goes the way of an import, with all its checks.
func (x *assist) addKnowledge() (any, error) {
	if (x.a.ProjectID == nil) == (x.a.WorkspaceID == nil) {
		return nil, badRequest("Give project_id or workspace_id, not both.")
	}
	t := knowledgeTarget{ofProject, uuid.Nil}
	if x.a.ProjectID != nil {
		t.ID = *x.a.ProjectID
	} else {
		t = knowledgeTarget{ofWorkspace, *x.a.WorkspaceID}
	}
	c, err := x.s.knowledgeTargetOf(x.ctx, t)
	if err != nil {
		return nil, err
	}
	name, data := deref(x.a.Name), []byte(x.a.Text)
	switch {
	case (x.a.AttachmentID == nil) == (x.a.Text == ""):
		return nil, badRequest("Give text or attachment_id, one of the two.")
	case x.a.AttachmentID != nil:
		var file, sum string
		err := x.s.pool.QueryRow(x.ctx, `SELECT name, sha256 FROM attachments WHERE id = $2 AND id IN (`+chatFiles+`)`, x.chat, x.a.AttachmentID).Scan(&file, &sum)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, invalidField("attachment_id", "This file is not attached to this conversation. See list_files")
		} else if err != nil {
			return nil, err
		}
		f, err := x.s.blobs.open(sum)
		if err != nil {
			return nil, err
		}
		data, err = io.ReadAll(f) // the server limits attachments
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		name = first(name, file)
	case path.Ext(name) == "" && name != "":
		name += ".md"
	}
	if name == "" {
		return nil, invalidField("name", "Give the document a name, such as deploy.md")
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	if err := errors.Join(addStored(z, name, bytes.NewReader(data)), z.Close()); err != nil {
		return nil, err
	}
	done, err := x.s.large(x.ctx)
	if err != nil {
		return nil, err
	}
	pkg, err := kb.ReadZip(b.Bytes())
	done()
	if err != nil {
		return nil, invalidField("name", "This document is refused: "+clean(err.Error(), 300))
	}
	if len(pkg.Files) == 0 {
		why := "its type"
		if len(pkg.Excluded) > 0 {
			why = pkg.Excluded[0].Reason + " " + pkg.Excluded[0].Detail
		}
		return nil, invalidField("text", "This document must not become knowledge: "+clean(why, 300))
	}
	all, err := x.s.knowledgeOf(x.ctx, &c.WorkspaceID, nil)
	if err != nil {
		return nil, err
	}
	machines, err := x.s.knownMachines(x.ctx)
	if err != nil {
		return nil, err
	}
	c = all.Scopes[slices.IndexFunc(all.Scopes, func(o *knowledgeScope) bool { return o.Kind == t.Kind && o.ID == t.ID })]
	in := importInput{Target: t, MachineID: x.a.MachineID, Folder: x.a.Folder, OnConflict: onSkip}
	if x.a.Replace {
		in.OnConflict = onReplace
	}
	for _, k := range c.Entries { // its present folder, if nothing else was said
		if h := k.Check; in.Folder == "" && h != nil && h.Status == kb.CheckOK && deref(h.Kind) == kb.KindDirectory && (in.MachineID == uuid.Nil || in.MachineID == h.MachineID) {
			in.Folder, in.MachineID = *k.FullPath, h.MachineID
		}
	}
	if in.Folder == "" && c.Root != nil {
		in.Folder = path.Join(*c.Root, "knowledge")
	}
	if in.Folder == "" {
		return nil, invalidField("folder", "This place has no folder with knowledge yet. Ask the person for one, or run a check in the app")
	}
	if in.MachineID == uuid.Nil {
		m := machineFor(&knowledgeEntry{}, machinesOf(c, all.Scopes, machines))
		if m == nil {
			return nil, askFailed(codeOffline, "The machine is offline.")
		}
		in.MachineID = m.ID
	}
	p, err := x.s.planImport(x.ctx, pkg, in)
	if err != nil {
		return nil, err
	}
	if len(p.Files) == 1 {
		switch f := p.Files[0]; f.Action {
		case "skip":
			return nil, conflict("There is another document with this name: %s. Choose another name, or set replace after the person agreed.", path.Join(p.Folder, f.To))
		case "refused":
			return nil, conflict("The machine does not take this document: %s.", deref(f.Reason))
		}
	}
	for i := range p.changes { // the note of the person is for a source that is new
		if about := clean(x.a.About, 1000); p.changes[i].Before == nil && about != "" {
			p.changes[i].After.About = about
		}
	}
	p.fill(pkg)
	id, err := x.s.carryOut(x.ctx, p, in, path.Base(name))
	if err != nil {
		return nil, err
	}
	x.s.audit(x.ctx, "Assistant", "knowledge.add", t.Kind, t.ID.String(), map[string]any{"change_id": id, "machine_id": in.MachineID, "folder": p.Folder, "replace": x.a.Replace})
	var status string
	if err := x.s.pool.QueryRow(x.ctx, `SELECT status FROM knowledge_changes WHERE id = $1`, id).Scan(&status); err != nil {
		return nil, err
	}
	return map[string]any{"file": path.Join(p.Folder, p.Files[0].To), "result": p.Files[0].Action, "state": status, "sources": p.Sources, "note": "The person can undo it on the page /knowledge."}, nil
}

// sent are the sources as the assistant wrote them, to see which fields it left out.
func (x *assist) sent() sentSources {
	var in struct {
		Knowledge sentSources `json:"knowledge"`
	}
	_ = json.Unmarshal(x.raw, &in) // it was read before
	return in.Knowledge
}
