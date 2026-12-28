package server

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	kb "missioncontrol/internal/knowledge"
)

var notInName = regexp.MustCompile(`[^\p{L}\p{N}]+`)

type exportDoc struct {
	Files     int            `json:"files"`
	Sources   []bundleSource `json:"sources"`
	Excluded  []kb.Excluded  `json:"excluded"`  // the first ones, as Unscanned
	Unscanned []string       `json:"unscanned"` // files of the export
	// Nil: not known yet.
	ExcludedTotal  *int `json:"excluded_total"`
	UnscannedTotal *int `json:"unscanned_total"`
}

// machineFor chooses the machine that is asked for a source: one that had it at the last
// look, else the first that is there.
func machineFor(k *knowledgeEntry, need []knownMachine) *knownMachine {
	for _, c := range k.all {
		if i := slices.IndexFunc(need, func(m knownMachine) bool { return m.ID == c.MachineID && m.Online && c.Status == kb.CheckOK }); i >= 0 {
			return &need[i]
		}
	}
	for i := range need {
		if need[i].Online {
			return &need[i]
		}
	}
	return nil
}

// exportKnowledge collects sources of one workspace, from every machine that has some.
func (s *Server) exportKnowledge(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		WorkspaceID      uuid.UUID    `json:"workspace_id"`
		IncludeWorkspace bool         `json:"include_workspace"`
		ProjectIDs       *[]uuid.UUID `json:"project_ids"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	ctx := r.Context()
	if s.cfg.DataDir == "" {
		return errNoData
	}
	if err := s.space().Need(0); err != nil {
		return err
	}
	now, err := s.knowledgeOf(ctx, &in.WorkspaceID, nil)
	if err != nil {
		return err
	}
	if len(now.Scopes) == 0 {
		return invalidField("workspace_id", "This workspace does not exist")
	}
	machines, err := s.knownMachines(ctx)
	if err != nil {
		return err
	}
	name := "knowledge"
	doc := exportDoc{Sources: []bundleSource{}, Excluded: []kb.Excluded{}, Unscanned: []string{}}
	man := kb.Manifest{ExportedAt: time.Now().UTC()}
	ask, seen := map[uuid.UUID][]kb.CollectSource{}, map[string]bool{}
	for _, x := range now.Scopes {
		if x.Kind == ofWorkspace {
			man.Workspace = x.Name
			name = first(strings.Trim(strings.ToLower(notInName.ReplaceAllString(x.Name, "-")), "-"), name)
			if !in.IncludeWorkspace {
				continue
			}
		} else if in.ProjectIDs != nil && !slices.Contains(*in.ProjectIDs, x.ID) {
			continue
		}
		need := machinesOf(x, now.Scopes, machines)
		for i := range x.Entries {
			k := &x.Entries[i]
			if k.FullPath == nil {
				continue
			}
			base := path.Base(*k.FullPath)
			m := machineFor(k, need)
			if m == nil {
				doc.Excluded = append(doc.Excluded, kb.Excluded{Path: base, Reason: kb.ReasonOtherMachine, Detail: "The machine is offline"})
				continue
			}
			if id := m.ID.String() + *k.FullPath; seen[id] {
				continue
			} else {
				seen[id] = true
			}
			src := kb.CollectSource{Key: "s" + itoa(len(seen)), Scope: x.Kind, Source: kb.Source{Path: *k.FullPath, About: k.About, Title: k.Title, Group: k.Group, First: k.First}}
			if x.Kind == ofProject {
				src.Project = x.Name
			}
			ask[m.ID] = append(ask[m.ID], src)
		}
	}
	if len(ask) == 0 {
		return conflict("There is no source that can be exported now. Is the machine connected?")
	}
	name = "knowledge-" + name + "-" + man.ExportedAt.Format("20060102") + ".zip"
	id := uuid.New()
	return s.workOnFile(w, r, id, "export", fileDone{name: name, meta: doc}, func(ctx context.Context, j *fileJob) (*fileDone, error) {
		x, err := s.packExport(ctx, j, id, ask, doc, man)
		if err != nil {
			return nil, err
		}
		x.name = name
		s.auditRequest(r, "knowledge.export", "workspace", in.WorkspaceID, map[string]any{"export_id": id, "files": x.meta.(exportDoc).Files, "excluded": len(x.rows["excluded"])})
		return x, nil
	})
}

// packExport collects the sources from their machines and writes them into one zip.
func (s *Server) packExport(ctx context.Context, j *fileJob, id uuid.UUID, ask map[uuid.UUID][]kb.CollectSource, doc exportDoc, man kb.Manifest) (*fileDone, error) {
	type part struct {
		pkg packed
		err error
	}
	parts := map[uuid.UUID]part{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for m, l := range ask {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pkg, err := s.collect(ctx, m, l, false, j.progress(m.String()))
			mu.Lock()
			defer mu.Unlock()
			parts[m] = part{pkg, err}
		}()
	}
	wg.Wait()
	defer func() {
		for _, p := range parts {
			p.pkg.remove()
		}
	}()
	done, err := s.turn(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	data := map[string]*kb.PackedFile{} // by key and path
	for m, l := range ask {
		p := parts[m]
		var pkg *kb.Package
		if p.err == nil {
			var closed func()
			if pkg, closed, p.err = p.pkg.open(ctx); p.err == nil {
				defer closed()
			}
		}
		if p.err != nil {
			if len(ask) == 1 || codeOf(p.err) == "" {
				return nil, p.err
			}
			for _, x := range l {
				doc.Excluded = append(doc.Excluded, kb.Excluded{Path: path.Base(x.Path), Reason: kb.ReasonOtherMachine, Detail: clean(p.err.Error(), 300)})
			}
			continue
		}
		doc.Excluded = append(doc.Excluded, pkg.Excluded...)
		man.ExcludedMore += pkg.Manifest.ExcludedMore
		for _, x := range pkg.Manifest.Sources {
			i := slices.IndexFunc(l, func(c kb.CollectSource) bool { return c.Key == x.Key })
			if i < 0 || len(x.Files) == 0 {
				continue
			}
			c := l[i] // what it is called comes from here, not from the machine
			x.Scope, x.Project, x.About, x.Title, x.Group, x.First = c.Scope, c.Project, c.About, c.Title, c.Group, c.First
			man.Sources = append(man.Sources, x)
		}
		for i := range pkg.Files {
			f := &pkg.Files[i]
			key, _, _ := strings.Cut(strings.TrimPrefix(f.Path, "files/"), "/")
			data[key+"/"+f.Doc.Path] = f
		}
	}
	if len(man.Sources) == 0 {
		return nil, conflict("No file of these sources can be exported. Check the sources first.")
	}
	order := func(k string) int {
		n := 0
		for _, c := range k[1:] {
			n = n*10 + int(c-'0')
		}
		return n
	}
	slices.SortFunc(man.Sources, func(a, b kb.ManifestSource) int { return order(a.Key) - order(b.Key) })
	doc.Excluded = append(doc.Excluded, man.HideSecrets(nil)...) // in the notes of the sources
	man.Excluded = doc.Excluded
	files, rows := map[string]int{}, []packRow{}
	for _, x := range man.Sources {
		files[x.Key] = len(x.Files)
		for i := range x.Files {
			f := &x.Files[i]
			at := x.Path + "/" + f.Path
			if rows = append(rows, packRow{path: at, bytes: &f.Bytes, unscanned: &f.Unscanned}); f.Unscanned {
				doc.Unscanned = append(doc.Unscanned, at)
			}
		}
	}
	doc.Files, doc.Sources = len(rows), bundleSources(&man, func(k string) int { return files[k] })
	var refused error
	size, err := s.keepKnowledge(id, func(w io.Writer) error {
		refused = kb.WriteZipTo(ctx, w, man, func(i int, p string) (io.ReadCloser, error) {
			f, ok := data[man.Sources[i].Key+"/"+p]
			if !ok {
				return nil, errors.New("the file is missing")
			}
			return f.Open()
		}, nil)
		return refused
	})
	if refused != nil && ctx.Err() == nil && noSpace(refused) == nil {
		return nil, conflict("The export failed: %s.", clean(refused.Error(), 500))
	}
	if err != nil {
		return nil, err
	}
	excluded, unscanned := len(doc.Excluded)+man.ExcludedMore, len(doc.Unscanned)
	out := &fileDone{size: size, rows: map[string][]packRow{"files": rows, "excluded": excludedRows(doc.Excluded)}}
	doc.Excluded, doc.Unscanned, doc.ExcludedTotal, doc.UnscannedTotal = firstOf(doc.Excluded), firstOf(doc.Unscanned), &excluded, &unscanned
	out.meta = doc
	return out, nil
}

// packed is the zip that a machine sent. It lies in a file until it is opened.
type packed struct {
	file     string
	excluded []kb.Excluded
	more     bool // the manifest names others that were left out
}

func (p packed) remove() {
	if p.file != "" {
		_ = os.Remove(p.file)
	}
}

// open checks the zip like one from a stranger. What the machine left out is listed with
// what this check left out. The files are read when somebody opens them, until closed.
func (p packed) open(ctx context.Context) (pkg *kb.Package, closed func(), err error) {
	f, err := os.Open(p.file)
	if err != nil {
		return nil, nil, err
	}
	closed = func() { _ = f.Close() }
	defer func() {
		if err != nil {
			closed()
		}
	}()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if pkg, err = kb.OpenZip(ctx, f, st.Size(), nil); err != nil {
		if ctx.Err() != nil || noSpace(err) != nil {
			return nil, nil, err
		}
		return nil, nil, askFailed(codeRefused, "The files of the machine are refused: "+clean(err.Error(), 500))
	}
	if pkg.Manifest == nil {
		return nil, nil, incomplete("collect")
	}
	left := p.excluded
	if p.more {
		left = pkg.Manifest.Excluded
	}
	pkg.Excluded = append(orEmpty(left), pkg.Excluded...)
	return pkg, closed, nil
}

// collect brings files of a machine here.
func (s *Server) collect(ctx context.Context, machine uuid.UUID, l []kb.CollectSource, textOnly bool, tell func(files int, bytes int64)) (packed, error) {
	a, file, err := s.askMachineLong(ctx, machine, kb.Request{Op: kb.OpCollect, Sources: l, TextOnly: textOnly}, "", tell)
	if err != nil {
		return packed{}, err
	}
	p := packed{file: file}
	if a.Collect == nil || file == "" {
		p.remove()
		return packed{}, incomplete("collect")
	}
	p.excluded, p.more = a.Collect.Excluded, a.Collect.ExcludedTotal > len(a.Collect.Excluded)
	return p, nil
}

func (s *Server) exportContent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	f, name, err := s.openFile(r.Context(), id, "export")
	if err != nil {
		return err
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	st, err := f.Stat()
	if err != nil {
		return err
	}
	unhurried(w)
	http.ServeContent(w, r, "", st.ModTime(), f) // a broken download can go on
	return nil
}
