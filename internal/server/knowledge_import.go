package server

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	kb "missioncontrol/internal/knowledge"
)

// An upload is data that nobody trusts. It is read and checked here, shown to the person,
// and checked again by the collector before anything is written.

type bundleSource struct {
	Key     string `json:"key"`
	Kind    string `json:"kind"`
	Scope   string `json:"scope"`
	Project string `json:"project"`
	Title   string `json:"title"`
	About   string `json:"about"`
	Group   string `json:"group"`
	First   bool   `json:"first"`
	Files   int    `json:"files"`
}

func bundleSources(m *kb.Manifest, count func(key string) int) []bundleSource {
	out := []bundleSource{}
	if m != nil {
		for _, x := range m.Sources {
			out = append(out, bundleSource{x.Key, x.Kind, x.Scope, x.Project, x.Title, x.About, x.Group, x.First, count(x.Key)})
		}
	}
	return out
}

type importFile struct {
	Path      string `json:"path"`
	Bytes     int64  `json:"bytes"`
	Unscanned bool   `json:"unscanned"`
}

type importDoc struct {
	Kind string `json:"kind"`
	From *struct {
		Workspace  string    `json:"workspace"`
		ExportedAt time.Time `json:"exported_at"`
	} `json:"from"`
	Sources        []bundleSource `json:"sources"`
	Files          []importFile   `json:"files"` // the first ones, as Excluded
	Excluded       []kb.Excluded  `json:"excluded"`
	FilesTotal     *int           `json:"files_total"` // nil: not known yet
	ExcludedTotal  *int           `json:"excluded_total"`
	UnscannedTotal *int           `json:"unscanned_total"`
}

func (s *Server) uploadKnowledge(w http.ResponseWriter, r *http.Request) error {
	if s.cfg.DataDir == "" {
		return errNoData
	}
	if err := s.space().Need(r.ContentLength); err != nil {
		return err
	}
	patientBody(w, r)
	sent, name, size, left, err := s.receiveUpload(r)
	if err != nil {
		return err
	}
	id := uuid.New()
	empty := importDoc{Kind: "files", Sources: []bundleSource{}, Files: []importFile{}, Excluded: []kb.Excluded{}}
	return s.workOnFile(w, r, id, "import", fileDone{name: name, size: size, meta: empty, drop: func() { _ = os.Remove(s.knowledgePath(sent)) }}, func(ctx context.Context, j *fileJob) (*fileDone, error) {
		defer os.Remove(s.knowledgePath(sent))
		done, err := s.turn(ctx)
		if err != nil {
			return nil, err
		}
		defer done()
		f, err := os.Open(s.knowledgePath(sent))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		pkg, err := kb.OpenZip(ctx, f, size, &kb.Work{Progress: j.progress("here"), Begin: j.total.Store})
		if err != nil {
			if ctx.Err() != nil || noSpace(err) != nil {
				return nil, err
			}
			return nil, invalidField("file", "This upload is refused: "+clean(err.Error(), 500))
		}
		pkg.Excluded = append(left, pkg.Excluded...)
		x, err := s.keepImport(ctx, id, name, pkg)
		if err == nil {
			s.auditRequest(r, "knowledge.upload", "knowledge_import", id, map[string]any{"name": name, "files": len(pkg.Files), "excluded": len(pkg.Excluded)})
		}
		return x, err
	})
}

// nextUpload finds the next file of a form, or nil.
func nextUpload(form *multipart.Reader) (*multipart.Part, string, error) {
	for {
		p, err := form.NextRawPart()
		if errors.Is(err, io.EOF) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", uploadFailed(err)
		}
		if p.FormName() != "file" {
			continue
		}
		// FileName would drop the folders.
		_, params, err := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
		if err != nil || params["filename"] == "" {
			return nil, "", invalidField("file", "Every file needs a name")
		}
		return p, params["filename"], nil
	}
}

// receiveUpload writes the files of a form into one zip. A single zip stays as it is. The
// caller removes the file. A person who drops a folder did not choose the names in it, so a
// file whose name some system cannot keep is left out alone. A path that leads out of the
// folder goes into the zip, which is refused for it as a whole.
func (s *Server) receiveUpload(r *http.Request) (sent uuid.UUID, name string, size int64, left []kb.Excluded, err error) {
	form, err := r.MultipartReader()
	if err != nil {
		return sent, "", 0, nil, badRequest("Send the documents as multipart/form-data with the field file.")
	}
	p, at, err := nextUpload(form)
	if err != nil {
		return sent, "", 0, nil, err
	}
	if p == nil {
		return sent, "", 0, nil, invalidField("file", "Choose a file")
	}
	name, sent = first(cleanFileName(at), "upload"), uuid.New()
	n := 1
	var zipped *uuid.UUID // the first file, when it is a zip and others follow
	if strings.EqualFold(path.Ext(at), ".zip") {
		if size, err = s.keepKnowledge(sent, func(f io.Writer) error { return copyUpload(f, p) }); err != nil {
			return sent, "", 0, nil, err
		}
		one, whole := at, sent
		if p, at, err = nextUpload(form); p == nil || err != nil {
			if err != nil {
				_ = os.Remove(s.knowledgePath(sent))
			}
			return sent, name, size, nil, err
		}
		defer os.Remove(s.knowledgePath(whole))
		zipped, name, sent = &whole, one, uuid.New()
	}
	size, err = s.keepKnowledge(sent, func(f io.Writer) error {
		z, packed := zip.NewWriter(f), 0
		add := func(name string, data io.Reader) error {
			_, bad := kb.CleanPath(name)
			if x, ok := kb.LeaveOut(bad); ok {
				left = append(left, x)
				return nil // the next part of the form passes over the rest of this one
			}
			packed++
			return addStored(z, name, data)
		}
		if zipped != nil {
			b, err := os.Open(s.knowledgePath(*zipped))
			if err != nil {
				return err
			}
			err = add(name, b)
			b.Close()
			if err != nil {
				return err
			}
			n++
		}
		for {
			if err := add(at, p); err != nil {
				return err
			}
			var err error
			if p, at, err = nextUpload(form); err != nil {
				return err
			}
			if p == nil && packed == 0 {
				return invalidField("file", fmt.Sprintf("No file of this upload has a name that can be kept. %s: %s.", clean(left[0].Path, 200), left[0].Detail))
			} else if p == nil {
				return z.Close()
			}
			n++
		}
	})
	if n > 1 {
		name = itoa(n) + " files"
	}
	return sent, name, size, left, err
}

func copyUpload(to io.Writer, from io.Reader) error {
	if _, err := io.Copy(to, from); err != nil {
		return uploadFailed(err)
	}
	return nil
}

func uploadFailed(err error) error {
	if noSpace(err) != nil {
		return err
	}
	return badRequest("The upload is not complete.")
}

func addStored(z *zip.Writer, name string, data io.Reader) error {
	w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return err
	}
	return copyUpload(w, data)
}

// keepImport keeps only what passed the checks, so no secret of an upload stays here.
func (s *Server) keepImport(ctx context.Context, id uuid.UUID, name string, pkg *kb.Package) (*fileDone, error) {
	size, err := s.keepKnowledge(id, func(w io.Writer) error { return pkg.Keep(ctx, w) })
	if err != nil {
		return nil, err
	}
	doc := importDoc{Kind: "files", Files: []importFile{}}
	items, _ := layout(pkg)
	n, unscanned := map[string]int{}, 0
	rows := make([]packRow, 0, len(items))
	for _, x := range items {
		if len(doc.Files) < shownRows {
			doc.Files = append(doc.Files, importFile{x.to, x.file.Bytes, x.file.Unscanned})
		}
		if n[x.key]++; x.file.Unscanned {
			unscanned++
		}
		rows = append(rows, packRow{path: x.to, bytes: &x.file.Bytes, unscanned: &x.file.Unscanned})
	}
	if m := pkg.Manifest; m != nil {
		doc.Kind = "bundle"
		doc.From = &struct {
			Workspace  string    `json:"workspace"`
			ExportedAt time.Time `json:"exported_at"`
		}{clean(m.Workspace, 200), m.ExportedAt}
	}
	files, excluded := len(items), len(pkg.Excluded)
	doc.Excluded, doc.FilesTotal, doc.ExcludedTotal, doc.UnscannedTotal = firstOf(pkg.Excluded), &files, &excluded, &unscanned
	doc.Sources = bundleSources(pkg.Manifest, func(k string) int { return n[k] })
	return &fileDone{name: name, size: size, meta: doc, rows: map[string][]packRow{"files": rows, "excluded": excludedRows(pkg.Excluded)}}, nil
}

// openImport opens an upload. Its files are read from the disk when somebody opens them, so
// the caller closes it at the end.
func (s *Server) openImport(ctx context.Context, id uuid.UUID) (pkg *kb.Package, name string, closed func(), err error) {
	f, name, err := s.openFile(ctx, id, "import")
	if err != nil {
		return nil, "", nil, err
	}
	closed = func() { _ = f.Close() }
	defer func() {
		if err != nil {
			closed()
		}
	}()
	head := make([]byte, 2)
	if _, err = f.ReadAt(head, 0); err != nil {
		return nil, "", nil, err
	}
	if head[0] == 0x1f && head[1] == 0x8b { // from the version before, which kept them for a day too
		pkg, err = oldImport(f)
		return pkg, name, closed, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, "", nil, err
	}
	pkg, err = kb.OpenKept(f, st.Size())
	return pkg, name, closed, err
}

func oldImport(f io.Reader) (*kb.Package, error) {
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	pkg := &kb.Package{}
	g := gob.NewDecoder(z)
	err = g.Decode(pkg)
	for i := 0; err == nil && i < len(pkg.Files); i++ {
		var c struct{ Data []byte }
		err = g.Decode(&c)
		pkg.Files[i].Data = c.Data
	}
	return pkg, err
}

// --- the plan of an import ---

type placedFile struct {
	to   string // below the folder
	key  string // of its source; empty in a plain upload
	file *kb.PackedFile
}

type placedSource struct {
	kb.ManifestSource
	to string
}

// layout gives every file its place below the folder. A source keeps the name it had. The
// result depends only on the package, so the same one always lands in the same place.
func layout(pkg *kb.Package) (files []placedFile, sources []placedSource) {
	if pkg.Manifest == nil {
		for i := range pkg.Files {
			files = append(files, placedFile{to: pkg.Files[i].Path, file: &pkg.Files[i]})
		}
		return files, nil
	}
	used, at := map[string]bool{}, map[string]placedSource{}
	for _, x := range pkg.Manifest.Sources {
		base := strings.TrimLeft(cleanFileName(x.Path), ". ")
		if p, err := kb.CleanPath(base); err != nil || p != base {
			base = x.Key
		}
		ext := ""
		if x.Kind == kb.KindFile {
			ext = path.Ext(base)
		}
		stem, name := strings.TrimSuffix(base, ext), base
		for n := 2; used[kb.PathKey(name)]; n++ {
			name = stem + "-" + itoa(n) + ext
		}
		used[kb.PathKey(name)] = true
		p := placedSource{x, name}
		at[x.Key], sources = p, append(sources, p)
	}
	for i := range pkg.Files {
		f := &pkg.Files[i]
		key, _, _ := strings.Cut(strings.TrimPrefix(f.Path, "files/"), "/")
		x, ok := at[key]
		if !ok {
			continue
		}
		to := x.to
		if x.Kind != kb.KindFile {
			to = path.Join(to, f.Doc.Path)
		}
		files = append(files, placedFile{to, key, f})
	}
	return files, sources
}

type importInput struct {
	Target     knowledgeTarget `json:"target"`
	MachineID  uuid.UUID       `json:"machine_id"`
	Folder     string          `json:"folder"`
	OnConflict string          `json:"on_conflict"`
}

const (
	onSkip    = "skip"
	onReplace = "replace"
	onCopy    = "copy"
)

type planFile struct {
	Path   string  `json:"path"`
	To     string  `json:"to"`
	Action string  `json:"action"`
	Reason *string `json:"reason"`
	Bytes  int64   `json:"bytes"`
}

type planSource struct {
	knowledge
	Action string `json:"action"`
}

// sourceChange is one entry of the list of sources that a change adds or replaces.
type sourceChange struct {
	Before *knowledge `json:"before"`
	After  knowledge  `json:"after"`
}

type importPlan struct {
	Digest     string         `json:"digest"`
	Folder     string         `json:"folder"`
	Files      []planFile     `json:"files"`
	FilesTotal int            `json:"files_total"`
	Counts     map[string]int `json:"counts"` // files by action
	Sources    []planSource   `json:"sources"`
	Problems   []string       `json:"problems"`

	scope   *knowledgeScope
	writes  []kb.Write // without the contents, which are in from
	from    []int      // the file of the package for each of writes
	uses    []string   // full paths of the sources that the writes lie in
	changes []sourceChange
	blocked string // why it cannot be carried out at all
}

func (s *Server) knowledgeTargetOf(ctx context.Context, t knowledgeTarget) (*knowledgeScope, error) {
	scopes, err := s.knowledgeScopes(ctx, s.pool, nil)
	if err != nil {
		return nil, err
	}
	for _, x := range scopes {
		if x.Kind == t.Kind && x.ID == t.ID {
			return x, nil
		}
	}
	return nil, invalidField("target", "This workspace or project does not exist")
}

func (s *Server) planImport(ctx context.Context, pkg *kb.Package, in importInput) (*importPlan, error) {
	scope, err := s.knowledgeTargetOf(ctx, in.Target)
	if err != nil {
		return nil, err
	}
	if scope.MachineID != nil && *scope.MachineID != in.MachineID {
		return nil, invalidField("machine_id", "This project works on another machine: "+deref(scope.MachineName))
	}
	if !isAbs(in.Folder) || strings.ContainsAny(in.Folder, "\x00\r\n") || len(in.Folder) > 2000 {
		return nil, invalidField("folder", "The folder must be an absolute path")
	}
	if in.OnConflict != onSkip && in.OnConflict != onReplace && in.OnConflict != onCopy {
		return nil, invalidField("on_conflict", "Choose skip, replace or copy")
	}
	in.Folder = path.Clean(in.Folder)
	files, sources := layout(pkg)
	place := map[*kb.PackedFile]int{}
	for i := range pkg.Files {
		place[&pkg.Files[i]] = i
	}
	p := &importPlan{Folder: in.Folder, Files: []planFile{}, Counts: map[string]int{}, Sources: []planSource{}, Problems: []string{}, scope: scope}
	var ask []string
	for _, f := range files {
		if ask = append(ask, f.to); in.OnConflict == onCopy {
			ask = append(ask, copyName(f.to, f.file.SHA256))
		}
	}
	there, err := s.statAll(ctx, in.MachineID, in.Folder, ask)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	usable := map[string]bool{} // sources of which something is or will be there
	var tops []string
	top := map[string]bool{}
	for _, f := range files {
		x := planFile{Path: f.to, To: f.to, Bytes: f.file.Bytes}
		write := func(expect *string) {
			p.writes, p.from = append(p.writes, kb.Write{Path: x.To, Expect: expect}), append(p.from, place[f.file])
		}
		refuse := func(why string) { x.Action, x.Reason = "refused", &why }
		now, ok := there[x.To]
		switch {
		case !ok:
			refuse("The machine said nothing about this place")
		case now.Refused != nil:
			refuse(clean(*now.Refused, 300))
		case now.SHA256 == nil:
			x.Action = "create"
			write(nil)
		case *now.SHA256 == f.file.SHA256:
			x.Action = "same"
		case in.OnConflict == onReplace:
			x.Action = "replace"
			write(now.SHA256)
		case in.OnConflict == onSkip:
			x.Action = "skip"
		default:
			x.To = copyName(f.to, f.file.SHA256)
			switch other, ok := there[x.To]; {
			case !ok:
				refuse("The machine said nothing about this place")
			case other.Refused != nil:
				refuse(clean(*other.Refused, 300))
			case other.SHA256 == nil:
				x.Action = "copy"
				write(nil)
			case *other.SHA256 == f.file.SHA256:
				x.Action = "same"
			default:
				refuse("Another file has the name of the copy")
			}
		}
		if key := kb.PathKey(x.To); taken[key] && x.Action != "refused" {
			if x.Action != "same" && x.Action != "skip" {
				p.writes, p.from = p.writes[:len(p.writes)-1], p.from[:len(p.from)-1]
			}
			refuse("Another file of this upload has the same name")
		} else {
			taken[key] = true
		}
		if x.Action != "refused" {
			usable[f.key] = true
			if t, _, _ := strings.Cut(x.To, "/"); !top[t] {
				top[t], tops = true, append(tops, t)
			}
		}
		p.Files = append(p.Files, x)
		p.Counts[x.Action]++
	}
	p.FilesTotal = len(p.Files)
	if len(files) == 0 {
		p.blocked = "There is no file to import."
		p.Problems = append(p.Problems, p.blocked)
	} else if len(tops) == 0 {
		p.blocked = "The machine takes none of these files."
		p.Problems = append(p.Problems, p.blocked)
	}

	var want []knowledge
	if pkg.Manifest == nil {
		want = plainSources(scope, in.Folder, p.Files, tops)
	}
	for _, x := range sources {
		if !usable[x.Key] {
			p.Problems = append(p.Problems, "Nothing of the source "+clean(first(x.Title, x.to), 200)+" can be imported, so it is not added.")
			continue
		}
		want = append(want, knowledge{Path: path.Join(in.Folder, x.to), About: clean(x.About, 1000), Title: clean(x.Title, 200), Group: clean(x.Group, 100), First: x.First})
	}
	final := make([]knowledge, 0, len(scope.Entries))
	for _, e := range scope.Entries {
		final = append(final, e.knowledge)
	}
	for _, k := range want {
		full := k.Path
		k.Path = scope.short(full)
		i := slices.IndexFunc(scope.Entries, func(e knowledgeEntry) bool { return deref(e.FullPath) == full })
		if i < 0 {
			p.Sources = append(p.Sources, planSource{k, "add"})
			p.changes, final = append(p.changes, sourceChange{nil, k}), append(final, k)
			continue
		}
		old := scope.Entries[i].knowledge
		if k = merged(old, k, in.OnConflict == onReplace); k == old {
			p.Sources = append(p.Sources, planSource{k, "same"})
			continue
		}
		p.Sources = append(p.Sources, planSource{k, "update"})
		p.changes, final[i] = append(p.changes, sourceChange{&old, k}), k
	}
	if _, err := checkSources(final, scope.Root != nil); err != nil && p.blocked == "" {
		p.blocked = "The list of sources would not be valid."
		if e := new(apiError); errors.As(err, &e) {
			p.blocked = "The list of sources would not be valid: " + e.Message
		}
		p.Problems = append(p.Problems, p.blocked)
	}
	for _, k := range final {
		if at := scope.full(k); at != nil && !slices.Contains(p.uses, *at) &&
			slices.ContainsFunc(p.writes, func(w kb.Write) bool { return inRoots(path.Join(in.Folder, w.Path), []string{*at}) }) {
			p.uses = append(p.uses, *at)
		}
	}
	var sums []string
	for _, f := range files {
		sums = append(sums, f.file.SHA256)
	}
	p.Digest = digestOf(in, p.Files, p.Sources, p.Problems, sums, p.changes, there)
	return p, nil
}

// statAll asks what is at places below a folder, as many at a time as one question may name.
func (s *Server) statAll(ctx context.Context, machine uuid.UUID, folder string, paths []string) (map[string]kb.FileStat, error) {
	there := make(map[string]kb.FileStat, len(paths))
	for l := range slices.Chunk(paths, kb.StatPaths) {
		a, _, err := s.askMachine(ctx, machine, kb.Request{Op: kb.OpStat, Folder: folder, Paths: l}, "")
		if err != nil {
			return nil, err
		}
		if a.Stat == nil {
			return nil, incomplete("stat")
		}
		for _, f := range a.Stat.Files {
			there[f.Path] = f
		}
	}
	return there, nil
}

// digestOf is a hash of everything that a person saw and of what it rests on.
func digestOf(v ...any) string {
	h := sha256.New()
	_ = json.NewEncoder(h).Encode(v)
	return hex.EncodeToString(h.Sum(nil))
}

// copyName is the name of a copy. It comes from the content, so the same copy is not made twice.
func copyName(p, sum string) string {
	ext := path.Ext(p)
	return strings.TrimSuffix(p, ext) + "-" + sum[:min(8, len(sum))] + ext
}

// short is the path of a source as the list has it: below the root without the root.
func (x *knowledgeScope) short(full string) string {
	if x.Root != nil && isAbs(*x.Root) {
		if rel, ok := strings.CutPrefix(full, strings.TrimSuffix(path.Clean(*x.Root), "/")+"/"); ok {
			return rel
		}
	}
	return full
}

// merged fills in what the saved source does not say, or takes over all that is new.
func merged(old, k knowledge, replace bool) knowledge {
	out := old
	for _, v := range []struct {
		to   *string
		from string
	}{{&out.About, k.About}, {&out.Title, k.Title}, {&out.Group, k.Group}} {
		if v.from != "" && (*v.to == "" || replace) {
			*v.to = v.from
		}
	}
	out.First = out.First || replace && k.First
	return out
}

// plainSources says which sources an upload without a manifest makes: none for what a
// source holds already, else the one file or the folder. The folder of the project itself
// is no source; what lies in it is.
func plainSources(x *knowledgeScope, folder string, files []planFile, tops []string) []knowledge {
	covered := func(at string) bool {
		return slices.ContainsFunc(x.Entries, func(e knowledgeEntry) bool { return e.FullPath != nil && inRoots(at, []string{*e.FullPath}) })
	}
	var out []knowledge
	add := func(at string) {
		if !covered(at) {
			out = append(out, knowledge{Path: at})
		}
	}
	good := slices.DeleteFunc(slices.Clone(files), func(f planFile) bool { return f.Action == "refused" })
	switch {
	case len(good) == 0:
	case len(good) == 1:
		add(path.Join(folder, good[0].To))
	case x.Root != nil && inRoots(*x.Root, []string{folder}):
		for _, t := range tops {
			add(path.Join(folder, t))
		}
	default:
		add(folder)
	}
	return out
}

func (s *Server) previewImport(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in importInput
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	unhurried(w)
	pkg, _, closed, err := s.openImport(r.Context(), id)
	if err != nil {
		return err
	}
	defer closed()
	p, err := s.planImport(r.Context(), pkg, in)
	if err != nil {
		return err
	}
	if err := s.keepPlan(r.Context(), id, p); err != nil {
		return err
	}
	p.Files = shownPlan(p.Files)
	writeJSON(w, 200, p)
	return nil
}

// keepPlan stores the rows of a preview for the pages of the list. The last preview counts.
func (s *Server) keepPlan(ctx context.Context, id uuid.UUID, p *importPlan) error {
	rows := make([]packRow, len(p.Files))
	for i := range p.Files {
		f := &p.Files[i]
		rows[i] = packRow{path: f.Path, to: &f.To, action: &f.Action, reason: f.Reason, bytes: &f.Bytes}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var old *string
		if err := tx.QueryRow(ctx, `SELECT plan FROM knowledge_files WHERE id = $1 FOR UPDATE`, id).Scan(&old); err != nil {
			return err
		}
		if deref(old) == p.Digest {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM knowledge_file_rows WHERE file_id = $1 AND part = 'plan'`, id); err != nil {
			return err
		}
		if err := putRows(ctx, tx, id, "plan", rows); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE knowledge_files SET plan = $2 WHERE id = $1`, id, p.Digest)
		return err
	})
}

// shownPlan chooses the rows of a long preview that a person needs first: what is refused and
// what is replaced.
func shownPlan(l []planFile) []planFile {
	if len(l) <= shownRows {
		return l
	}
	rank := func(f planFile) int {
		switch f.Action {
		case "refused":
			return 0
		case "replace":
			return 1
		}
		return 2
	}
	l = slices.Clone(l)
	slices.SortStableFunc(l, func(a, b planFile) int { return rank(a) - rank(b) })
	return l[:shownRows]
}

func changedSince(message string) error {
	return &apiError{Status: 409, Code: "changed", Message: message}
}

func (s *Server) applyImport(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		importInput
		Digest string `json:"digest"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	ctx := r.Context()
	unhurried(w)
	pkg, name, closed, err := s.openImport(ctx, id)
	if err != nil {
		return err
	}
	defer closed()
	p, err := s.planImport(ctx, pkg, in.importInput)
	if err != nil {
		return err
	}
	if p.Digest != in.Digest {
		return changedSince("Something changed since the preview. Look at it again.")
	}
	p.fill(pkg)
	files := len(p.writes)
	change, err := s.carryOut(ctx, p, in.importInput, name)
	if err != nil {
		return err
	}
	s.auditRequest(r, "knowledge.import", in.Target.Kind, in.Target.ID, map[string]any{"change_id": change, "machine_id": in.MachineID, "folder": p.Folder, "files": files, "sources": len(p.changes)})
	doc, err := s.one(ctx, changeSQL+` WHERE id = $1`, change)
	if err != nil {
		return err
	}
	now, err := s.knowledgeOf(ctx, &p.scope.WorkspaceID, nil)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"change": doc, "overview": now})
	return nil
}

// fill takes the contents of the writes from the package.
func (p *importPlan) fill(pkg *kb.Package) {
	for i := range p.writes {
		f := &pkg.Files[p.from[i]]
		p.writes[i].Data, p.writes[i].Open, p.writes[i].Bytes, p.writes[i].SHA256 = f.Data, f.Open, f.Bytes, f.SHA256
	}
}

// carryOut begins the change of a filled plan. The package is not needed after that.
func (s *Server) carryOut(ctx context.Context, p *importPlan, in importInput, name string) (uuid.UUID, error) {
	if p.blocked != "" {
		return uuid.Nil, conflict("%s", p.blocked)
	}
	c := &kb.Change{Folder: p.Folder, Writes: p.writes}
	p.writes = nil
	return s.beginChange(ctx, knowledgeChange{Kind: "import", Uses: p.uses, Workspace: p.scope.WorkspaceID, Target: in.Target, Machine: in.MachineID, Name: name, Sources: p.changes}, c)
}

// --- changes ---

const changeSQL = `SELECT jsonb_build_object('id', id, 'kind', kind, 'target', jsonb_build_object('kind', target_kind, 'id', target_id), 'name', name, 'machine_id', machine_id, 'folder', folder, 'status', status,
 'unsure', unsure AND status = 'FAILED', 'undoing', undo_at IS NOT NULL, 'files', files, 'done_files', done_files, 'created', created, 'replaced', replaced, 'deleted', deleted, 'error', error, 'created_at', created_at, 'undone_at', undone_at) FROM knowledge_changes`

type knowledgeChange struct {
	Kind      string
	Workspace uuid.UUID
	Target    knowledgeTarget
	Machine   uuid.UUID
	Name      string
	Sources   []sourceChange
	Uses      []string // full paths of the sources that its files lie in
	Tidy      *uuid.UUID
}

// beginChange records a change and carries it out. A machine that got the change but does
// not answer leaves it APPLYING: asking again is safe, and settleKnowledge does it. One that
// takes long is APPLYING too when this returns; the wait for the machine goes on.
func (s *Server) beginChange(ctx context.Context, x knowledgeChange, c *kb.Change) (uuid.UUID, error) {
	ctx = context.WithoutCancel(ctx) // a closed browser does not leave it half done
	c.ID = uuid.New()
	files := len(c.Writes) + len(c.Deletes)
	if files > 0 {
		if _, err := s.keepKnowledge(c.ID, func(w io.Writer) error { return kb.WriteChangeTo(ctx, w, *c, nil) }); err != nil {
			return c.ID, err
		}
	}
	c.Writes, c.Deletes = nil, nil
	s.changing.Store(c.ID, true)
	waits := false
	defer func() {
		if !waits {
			s.changing.Delete(c.ID)
		}
	}()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO knowledge_changes (id, kind, workspace_id, target_kind, target_id, machine_id, name, folder, sources, uses, status, created_by, files) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'APPLYING', $11, $12)`,
			c.ID, x.Kind, x.Workspace, x.Target.Kind, x.Target.ID, x.Machine, x.Name, c.Folder, orEmpty(x.Sources), orEmpty(x.Uses), who(ctx).Name, files); err != nil {
			return err
		}
		if x.Tidy == nil {
			return nil
		}
		tag, err := tx.Exec(ctx, `UPDATE knowledge_tidies SET change_id = $2, error = NULL, updated_at = now() WHERE id = $1 AND status = 'READY' AND change_id IS NULL`, x.Tidy, c.ID)
		if err == nil && tag.RowsAffected() == 0 {
			return conflict("This proposal is being applied already.")
		}
		return err
	})
	if err != nil {
		_ = os.Remove(s.knowledgePath(c.ID))
		return c.ID, err
	}
	if files == 0 {
		return c.ID, s.changeDone(ctx, c.ID, kb.ApplyAnswer{})
	}
	waits = true
	return c.ID, s.forAWhile(func() error {
		defer s.changing.Delete(c.ID)
		return s.runChange(ctx, c.ID, x.Machine, c.Folder, firstTry)
	}, nil)
}

// forAWhile waits for work, but not longer than a request should. Then the work goes on and
// the result is later.
func (s *Server) forAWhile(do func() error, later error) error {
	end := make(chan error, 1)
	go func() { end <- do() }()
	t := time.NewTimer(answerWait)
	defer t.Stop()
	select {
	case err := <-end:
		return err
	case <-t.C:
		return later
	}
}

// A machine that is there is asked again for retryFor. After that it is asked once more, so
// that a time in which the server or the machine was off does not count against it.
const (
	firstTry = iota
	nextTry
	lastTry
	retryFor = "1 hour"
	gaveUp   = "7 days" // of a machine that never came back
)

// stopped says that a missing answer is our own doing, or that the machine went away.
func (s *Server) stopped(ctx context.Context, machine uuid.UUID) bool {
	return ctx.Err() != nil || s.closing.Err() != nil || s.online(ctx, machine) != nil
}

const maybeWritten = "The machine gave no answer. Some files may have changed; undo puts them back."

// tellChange records how many files of a change the machine has looked at. tell never waits,
// because the lock of all questions is held around it; told ends the recording.
func (s *Server) tellChange(ctx context.Context, id uuid.UUID) (tell func(files int, bytes int64), told func()) {
	news, end := make(chan int, 1), make(chan struct{})
	go func() {
		defer close(end)
		for n := range news {
			if _, err := s.pool.Exec(ctx, `UPDATE knowledge_changes SET done_files = greatest(done_files, least($2, files)) WHERE id = $1 AND status = 'APPLYING'`, id, n); err != nil && ctx.Err() == nil {
				s.log.Warn("cannot record the progress of a change", "change", id, "error", err)
			}
		}
	}()
	return func(files int, _ int64) {
			select {
			case news <- files:
			default: // the last one is still being written; the next beat has a newer number
			}
		}, func() {
			close(news)
			<-end
		}
}

// runChange asks the machine to write the files. The error of a refusal is also in the record.
func (s *Server) runChange(ctx context.Context, id, machine uuid.UUID, folder string, try int) error {
	tell, told := s.tellChange(ctx, id)
	a, _, err := s.askMachineLong(ctx, machine, kb.Request{Op: kb.OpApply, ChangeID: &id, Folder: folder}, s.knowledgePath(id), tell)
	told()
	if err == nil && a.Apply == nil {
		err = incomplete("apply")
	}
	code := codeOf(err)
	// After a crash in the middle the collector takes the change back first. If the folder
	// cannot be used then, what was written is still there.
	unsure := code == codePartly || try != firstTry && err != nil && strings.Contains(err.Error(), "the folder cannot be used")
	switch {
	case err == nil:
		return s.changeDone(ctx, id, *a.Apply)
	case code == codeRefused, code == codePartly:
		return errors.Join(s.changeFailed(ctx, id, err, unsure), err)
	case try == lastTry && !s.stopped(ctx, machine):
		return s.changeFailed(ctx, id, conflict(maybeWritten), true)
	case try != firstTry || code == codeSilent:
		return nil
	default:
		return errors.Join(s.changeFailed(ctx, id, err, false), err)
	}
}

func (s *Server) changeFailed(ctx context.Context, id uuid.UUID, why error, unsure bool) error {
	text := "The files could not be written."
	if e := new(apiError); errors.As(why, &e) {
		text = e.Message
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE knowledge_changes SET status = 'FAILED', error = $2, unsure = $3 WHERE id = $1 AND status = 'APPLYING'`, id, text, unsure); err != nil {
			return err
		}
		if unsure { // the files of the proposal may be there, so it is over
			_, err := tx.Exec(ctx, `UPDATE knowledge_tidies SET status = 'FAILED', error = $2, `+tidyForget+` WHERE change_id = $1 AND status = 'READY'`, id, text)
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE knowledge_tidies SET change_id = NULL, error = $2, updated_at = now() WHERE change_id = $1 AND status = 'READY'`, id, text)
		return err
	})
	_ = os.Remove(s.knowledgePath(id))
	s.changed("knowledge")
	return err
}

// changeDone takes the sources of the change over, together with its end.
func (s *Server) changeDone(ctx context.Context, id uuid.UUID, a kb.ApplyAnswer) error {
	var look []string
	var machine uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var t knowledgeTarget
		var sources []sourceChange
		if err := lockChanges(ctx, tx); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `UPDATE knowledge_changes SET status = 'APPLIED', created = $2, replaced = $3, deleted = $4, error = NULL WHERE id = $1 AND status = 'APPLYING'
 RETURNING machine_id, target_kind, target_id, sources`, id, a.Created, a.Replaced, a.Deleted).Scan(&machine, &t.Kind, &t.ID, &sources)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE knowledge_tidies SET status = 'APPLIED', `+tidyForget+` WHERE change_id = $1 AND status = 'READY'`, id); err != nil {
			return err
		}
		return editSources(ctx, tx, t, func(x *knowledgeScope, l []knowledge) []knowledge {
			for _, c := range sources {
				if at := x.full(c.After); at != nil {
					look = append(look, *at)
				}
				if i := x.find(l, c.After); i >= 0 {
					l[i] = c.After
				} else {
					l = append(l, c.After)
				}
			}
			for _, k := range l { // also what the files lie in
				if at := x.full(k); at != nil && !slices.Contains(look, *at) {
					look = append(look, *at)
				}
			}
			return l
		})
	})
	if err != nil {
		return err
	}
	_ = os.Remove(s.knowledgePath(id))
	s.changed("knowledge", "projects", "workspaces")
	s.lookLater(machine, look)
	return nil
}

// lookLater looks at sources after a change. Nobody waits for it.
func (s *Server) lookLater(machine uuid.UUID, paths []string) {
	if len(paths) > 0 {
		go s.look(s.closing, []knownMachine{{ID: machine}}, map[uuid.UUID][]string{machine: paths})
	}
}

// find returns the place of the source with the same full path in a list.
func (x *knowledgeScope) find(l []knowledge, k knowledge) int {
	at := x.full(k)
	return slices.IndexFunc(l, func(o knowledge) bool { p := x.full(o); return at != nil && p != nil && *p == *at })
}

// editSources changes the list of a workspace or a project that is there now. A target
// that was deleted meanwhile has no list any more.
func editSources(ctx context.Context, tx pgx.Tx, t knowledgeTarget, f func(*knowledgeScope, []knowledge) []knowledge) error {
	table, root := "workspaces", "NULL::text"
	if t.Kind == ofProject {
		table, root = "projects", "root"
	}
	x := &knowledgeScope{Kind: t.Kind, ID: t.ID}
	var l []knowledge
	// Before the row, as in putProject: the import of a profile locks the table.
	if _, err := tx.Exec(ctx, `LOCK TABLE `+table+` IN ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT `+root+`, knowledge FROM `+table+` WHERE id = $1 FOR UPDATE`, t.ID).Scan(&x.Root, &l); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE `+table+` SET knowledge = $2 WHERE id = $1`, t.ID, orEmpty(f(x, l)))
	return err
}

func (s *Server) listKnowledgeChanges(w http.ResponseWriter, r *http.Request) error {
	wh := &where{}
	wh.uuid(r.URL.Query(), "workspace_id", "workspace_id = ?")
	if wh.err != nil {
		return wh.err
	}
	return s.sendList(w, r, changeSQL+wh.sql()+` ORDER BY created_at DESC, id LIMIT 100`, wh.args...)
}

// lockChanges lets one change at a time take over or give back sources.
func lockChanges(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7410010)`)
	return err
}

func (s *Server) undoKnowledge(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, busy := s.changing.LoadOrStore(id, true); busy {
		return conflict("This change is being worked on. Wait a moment.")
	}
	waits := false
	defer func() {
		if !waits {
			s.changing.Delete(id)
		}
	}()
	unhurried(w)
	ctx := context.WithoutCancel(r.Context())
	var status string
	var unsure bool
	var machine uuid.UUID
	var files int
	var t knowledgeTarget
	if err := s.pool.QueryRow(ctx, `SELECT status, unsure, machine_id, created + replaced + deleted, target_kind, target_id FROM knowledge_changes WHERE id = $1`, id).
		Scan(&status, &unsure, &machine, &files, &t.Kind, &t.ID); err != nil {
		return err
	}
	switch {
	case status == "UNDONE":
		return conflict("This change was undone already.")
	case status != "APPLIED" && !unsure:
		return conflict("Only a change that was carried out can be undone. This one is %s.", status)
	}
	if files > 0 || unsure {
		if err := s.online(ctx, machine); err != nil {
			return err
		}
		// Written down first, so that a stop of the server does not lose it.
		if _, err := s.pool.Exec(ctx, `UPDATE knowledge_changes SET undo_at = now() WHERE id = $1`, id); err != nil {
			return err
		}
		waits = true
		err = s.forAWhile(func() error {
			defer s.changing.Delete(id)
			err := s.runUndo(ctx, id, machine, firstTry)
			if err == nil { // here, because the request may be answered long before
				s.auditRequest(r, "knowledge.undo", t.Kind, t.ID, map[string]any{"change_id": id})
			}
			return err
		}, askFailed(codeSilent, "later"))
	} else if err = s.undoDone(ctx, id); err == nil {
		s.auditRequest(r, "knowledge.undo", t.Kind, t.ID, map[string]any{"change_id": id})
	}
	if codeOf(err) == codeSilent { // it goes on, and the change says so
		return s.sendOneCode(w, r, 202, changeSQL+` WHERE id = $1`, id)
	} else if err != nil {
		return err
	}
	return s.sendOne(w, r, changeSQL+` WHERE id = $1`, id)
}

// runUndo asks the machine to bring the files back. Without an answer the wish stays, and
// settleKnowledge asks again: the machine does it only once.
func (s *Server) runUndo(ctx context.Context, id, machine uuid.UUID, try int) error {
	a, _, err := s.askMachine(ctx, machine, kb.Request{Op: kb.OpUndo, ChangeID: &id}, "")
	if err == nil && a.Undo == nil {
		err = incomplete("undo")
	}
	switch code := codeOf(err); {
	case err == nil:
		return s.undoDone(ctx, id)
	case code == codeRefused, code == codePartly, try == firstTry && code == codeOffline:
		return errors.Join(s.undoOver(ctx, id, err), err)
	case try == lastTry && !s.stopped(ctx, machine):
		return errors.Join(s.undoOver(ctx, id, conflict("The machine gave no answer to the undo. Some files may be back already. Try it again.")), err)
	}
	return err
}

// undoOver ends an undo that did not happen. The change stands as before.
func (s *Server) undoOver(ctx context.Context, id uuid.UUID, why error) error {
	text := "The change could not be undone."
	if e := new(apiError); errors.As(why, &e) {
		text = e.Message
	}
	_, err := s.pool.Exec(ctx, `UPDATE knowledge_changes SET undo_at = NULL, error = $2 WHERE id = $1 AND status <> 'UNDONE'`, id, text)
	s.changed("knowledge")
	return err
}

// undoDone gives the sources of a change back, together with its end.
func (s *Server) undoDone(ctx context.Context, id uuid.UUID) error {
	var look []string
	var machine uuid.UUID
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockChanges(ctx, tx); err != nil {
			return err
		}
		var status string
		var t knowledgeTarget
		var sources []sourceChange
		if err := tx.QueryRow(ctx, `SELECT status, machine_id, target_kind, target_id, sources FROM knowledge_changes WHERE id = $1 FOR UPDATE`, id).Scan(&status, &machine, &t.Kind, &t.ID, &sources); err != nil {
			return err
		}
		if status == "UNDONE" {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE knowledge_changes SET status = 'UNDONE', undone_at = now(), undo_at = NULL, error = NULL WHERE id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE knowledge_tidies SET status = 'UNDONE', updated_at = now() WHERE change_id = $1`, id); err != nil {
			return err
		}
		if status != "APPLIED" {
			return nil // its sources were never added
		}
		heirs, err := standing(ctx, tx, id, t)
		if err != nil {
			return err
		}
		if err := editSources(ctx, tx, t, func(x *knowledgeScope, l []knowledge) []knowledge {
			for _, c := range sources { // what a person changed or added since stays
				i := x.find(l, c.After)
				if i < 0 {
					continue
				}
				next := heirOf(x, heirs, c)
				switch {
				case l[i] != c.After:
				case c.Before != nil:
					l[i] = *c.Before
				case next != nil: // the files of a later change lie in it, so it goes with that one
					next.Sources, next.changed = append(next.Sources, c), true
				default:
					l = slices.Delete(l, i, i+1)
				}
			}
			for _, k := range l {
				if at := x.full(k); at != nil {
					look = append(look, *at)
				}
			}
			return l
		}); err != nil {
			return err
		}
		for _, h := range heirs {
			if h.changed {
				if _, err := tx.Exec(ctx, `UPDATE knowledge_changes SET sources = $2 WHERE id = $1`, h.ID, h.Sources); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.changed("knowledge", "projects", "workspaces")
	s.lookLater(machine, look)
	return nil
}

// heir is another change of the same list that still stands, or may.
type heir struct {
	ID      uuid.UUID
	Sources []sourceChange
	Uses    []string
	changed bool
}

func standing(ctx context.Context, tx pgx.Tx, id uuid.UUID, t knowledgeTarget) (out []*heir, err error) {
	rows, err := tx.Query(ctx, `SELECT id, sources, uses FROM knowledge_changes WHERE id <> $1 AND target_kind = $2 AND target_id = $3 AND (status IN ('APPLYING', 'APPLIED') OR status = 'FAILED' AND unsure)
 AND created_at >= (SELECT created_at FROM knowledge_changes WHERE id = $1) ORDER BY created_at, id`, id, t.Kind, t.ID)
	if err != nil {
		return nil, err
	}
	var h heir
	_, err = pgx.ForEachRow(rows, []any{&h.ID, &h.Sources, &h.Uses}, func() error {
		x := h
		out, h = append(out, &x), heir{}
		return nil
	})
	return out, err
}

// heirOf finds the next change whose files lie in the source of c. A later change that
// began with what c made of the source begins with what was there before c from now on.
func heirOf(x *knowledgeScope, heirs []*heir, c sourceChange) (user *heir) {
	at := x.full(c.After)
	for _, h := range heirs {
		for i := range h.Sources {
			if b := h.Sources[i].Before; b != nil && *b == c.After {
				h.Sources[i].Before, h.changed = c.Before, true
				return h
			}
		}
		if user == nil && at != nil && slices.Contains(h.Uses, *at) {
			user = h
		}
	}
	return user
}

// settleKnowledge goes on with changes that a machine did not answer, also after a restart,
// and with proposals whose run is over.
func (s *Server) settleKnowledge(ctx context.Context) error {
	// What an earlier process worked on nobody works on now.
	if _, err := s.pool.Exec(ctx, `UPDATE knowledge_files SET state = 'FAILED', error = $2, expires_at = $3 WHERE state = 'WORKING' AND created_at < $1`, s.started, stoppedInWork, time.Now().Add(knowledgeKept)); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.machine_id, c.folder, c.undo_at IS NOT NULL, coalesce(c.undo_at, c.created_at) < now() - interval '`+retryFor+`', coalesce(c.undo_at, c.created_at) < now() - interval '`+gaveUp+`', amc_machine_connected(m.last_seen_at)
FROM knowledge_changes c JOIN machines m ON m.id = c.machine_id WHERE c.status = 'APPLYING' OR c.undo_at IS NOT NULL`)
	if err != nil {
		return err
	}
	type open struct {
		ID, Machine              uuid.UUID
		Folder                   string
		Undo, Late, Gone, Online bool
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[open])
	if err != nil {
		return err
	}
	var errs []error
	for _, x := range l {
		if _, busy := s.changing.LoadOrStore(x.ID, true); busy {
			continue
		}
		if !x.Online {
			if x.Gone && x.Undo {
				errs = append(errs, s.undoOver(ctx, x.ID, conflict("The machine did not come back, so the undo was given up.")))
			} else if x.Gone {
				errs = append(errs, s.changeFailed(ctx, x.ID, conflict(maybeWritten), true))
			}
			s.changing.Delete(x.ID)
			continue
		}
		try := nextTry
		if x.Late {
			try = lastTry
		}
		go func() { // it can take minutes
			defer s.changing.Delete(x.ID)
			var err error
			if x.Undo {
				if err = s.runUndo(ctx, x.ID, x.Machine, try); err == nil {
					s.audit(ctx, "Mission Control", "knowledge.undo", "knowledge_change", x.ID.String(), map[string]any{"change_id": x.ID})
				}
			} else {
				err = s.runChange(ctx, x.ID, x.Machine, x.Folder, try)
			}
			if err != nil && ctx.Err() == nil {
				s.log.Warn("a change of knowledge is not finished", "change", x.ID, "error", err)
			}
		}()
	}
	return errors.Join(append(errs, s.settleTidies(ctx))...)
}

// badAgain is when a source is looked at again that was not usable, or whose machine had not
// searched all of it for secrets yet.
const badAgain = 4 * time.Minute

// refreshKnowledge looks once a day at the sources of machines that are there, so that a
// run gets a table of contents. A machine that gives no answer is left alone for an hour.
func (s *Server) refreshKnowledge(ctx context.Context) error {
	scopes, err := s.knowledgeScopes(ctx, s.pool, nil)
	if err != nil {
		return err
	}
	machines, err := s.knownMachines(ctx)
	if err != nil {
		return err
	}
	var all []string
	for _, x := range scopes {
		for _, k := range x.Entries {
			if k.FullPath != nil {
				all = append(all, *k.FullPath)
			}
		}
	}
	checks, err := loadChecks(ctx, s.pool, nil, all)
	if err != nil {
		return err
	}
	want := map[uuid.UUID][]string{}
	for _, x := range scopes {
		for _, m := range machinesOf(x, scopes, machines) {
			if at, ok := s.lookFailed.Load(m.ID); !m.Online || ok && time.Since(at.(time.Time)) < time.Hour {
				continue
			}
			for _, k := range x.Entries {
				if k.FullPath == nil || slices.Contains(want[m.ID], *k.FullPath) || slices.ContainsFunc(checks[*k.FullPath], func(c *knowledgeCheck) bool {
					return c.MachineID == m.ID && (time.Since(c.CheckedAt) < 24*time.Hour && c.Status == kb.CheckOK && !c.Searching || time.Since(c.CheckedAt) < badAgain)
				}) {
					continue
				}
				want[m.ID] = append(want[m.ID], *k.FullPath)
			}
		}
	}
	if len(want) == 0 {
		return nil
	}
	for m := range s.look(ctx, machines, want) {
		s.lookFailed.Store(m, time.Now())
	}
	return nil
}

// endLostWork ends uploads and exports that say after a day that they are worked on, while
// nobody does: the end of their work could not be recorded.
func (s *Server) endLostWork(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT id FROM knowledge_files WHERE state = 'WORKING' AND expires_at < now()`)
	if err != nil {
		return err
	}
	l, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range l {
		if _, busy := s.fileJobs.Load(id); busy {
			continue
		}
		if _, err := s.pool.Exec(ctx, `UPDATE knowledge_files SET state = 'FAILED', error = $2, expires_at = $3 WHERE id = $1 AND state = 'WORKING'`, id, stoppedInWork, time.Now().Add(knowledgeKept)); err != nil {
			return err
		}
	}
	return nil
}

// cleanKnowledge forgets uploads, exports and proposals after a day, and files that a stopped
// process left without a record.
func (s *Server) cleanKnowledge(ctx context.Context) error {
	if err := s.endLostWork(ctx); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `DELETE FROM knowledge_files WHERE expires_at < now() AND state <> 'WORKING' RETURNING id`)
	if err != nil {
		return err
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range old {
		_ = os.Remove(s.knowledgePath(id))
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM knowledge_checks WHERE checked_at < now() - interval '30 days'`); err != nil {
		return err
	}
	if err := s.expireTidies(ctx); err != nil {
		return err
	}
	if s.cfg.DataDir == "" {
		return nil
	}
	l, err := os.ReadDir(filepath.Join(s.cfg.DataDir, "knowledge"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range l {
		id, err := uuid.Parse(f.Name())
		if st, serr := f.Info(); err != nil || serr != nil || !st.ModTime().Before(s.started) {
			continue // of this process, which removes its files itself; it may wait for its turn
		}
		var used bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM knowledge_files WHERE id = $1) OR EXISTS (SELECT 1 FROM knowledge_changes WHERE id = $1 AND status = 'APPLYING')`, id).Scan(&used); err != nil {
			return err
		}
		if !used {
			if err := os.Remove(s.knowledgePath(id)); err != nil {
				return fmt.Errorf("cannot remove an old upload: %w", err)
			}
		}
	}
	return nil
}
