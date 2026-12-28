package collector

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"missioncontrol/internal/disk"
	"missioncontrol/internal/extract"
	"missioncontrol/internal/knowindex"
	kb "missioncontrol/internal/knowledge"
	"missioncontrol/providers/contracts"
)

const (
	knowledgeEntries  = 20000 // looked at below one source
	knowledgeDepth    = 40
	knowledgeOutline  = 300  // documents named for one source
	knowledgeOutlines = 1500 // and for all sources of one check
	knowledgeList     = 1000
	knowledgeSources  = 2000
	knowledgePaths    = 2 * kb.StatPaths
	knowledgeCheck    = 40 * time.Second // the server waits a minute
	knowledgeSource   = 10 * time.Second
	knowledgeHash     = 4 << 20         // a larger file is searched in the background, by the index
	knowledgeListScan = 8 * time.Second // the server waits 20 seconds for a list
	knowledgeBeat     = 10 * time.Second
)

// knowledge is the part of the daemon that works with knowledge files.
type knowledge struct {
	mu      sync.Mutex // one change at a time
	work    sync.WaitGroup
	slots   chan struct{} // for questions with a quick answer
	packs   chan struct{} // for packages, which can take minutes
	busyMu  sync.Mutex
	busy    map[uuid.UUID]bool // commands, in case one is sent again
	private map[string]bool    // names of files that providers read as instructions
	fault   func(step string) error
	free    func(dir string) (int64, error) // instead of asking the system; for tests
	beat    time.Duration
}

func newKnowledge(adapters []contracts.Adapter, more []string) *knowledge {
	k := &knowledge{slots: make(chan struct{}, 4), packs: make(chan struct{}, 2), beat: knowledgeBeat, busy: map[uuid.UUID]bool{}, private: map[string]bool{}}
	for _, a := range adapters {
		if n, ok := a.(contracts.InstructionNamer); ok {
			more = append(slices.Clone(more), n.InstructionFiles()...)
		}
	}
	for _, n := range more {
		k.private[kb.PathKey(n)] = true
	}
	return k
}

// instructions reports a file that a provider obeys without being asked.
func (k *knowledge) instructions(rel string) bool { return k.private[kb.PathKey(path.Base(rel))] }

func (d *Daemon) startKnowledge(ctx context.Context, c command) {
	k := d.knowledge
	if c.Knowledge == nil {
		d.ack(ctx, c, errors.New("the command has no question"))
		return
	}
	k.busyMu.Lock()
	defer k.busyMu.Unlock()
	if k.busy[c.ID] {
		return
	}
	k.busy[c.ID] = true
	k.work.Go(func() {
		defer func() {
			k.busyMu.Lock()
			defer k.busyMu.Unlock()
			delete(k.busy, c.ID)
		}()
		// The server hears of the work also while it waits for its turn.
		ctx, work, stop := d.beatKnowledge(ctx, c.ID)
		defer stop()
		slots := k.slots
		switch c.Knowledge.Op {
		case kb.OpCollect:
			slots = k.packs
		case kb.OpApply, kb.OpUndo: // they wait for each other and for nobody else
			slots = make(chan struct{}, 1)
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return
		}
		out, err := d.askKnowledge(ctx, c.ID, *c.Knowledge, work)
		if err != nil {
			d.log.Warn("a question about knowledge was refused", "op", c.Knowledge.Op, "reason", err)
			d.ack(ctx, c, err)
			return
		}
		d.answer(ctx, c, map[string]any{"accepted": true, "knowledge": out})
	})
}

// beatKnowledge tells the server from time to time how far a command is, so that long work is
// not taken for a machine that is gone. When the server does not want the answer any more, the
// context ends.
func (d *Daemon) beatKnowledge(ctx context.Context, command uuid.UUID) (context.Context, *kb.Work, func()) {
	ctx, cancel := context.WithCancel(ctx)
	var files, size atomic.Int64
	work := &kb.Work{Progress: func(f int, b int64) {
		files.Store(max(files.Load(), int64(f)))
		size.Store(max(size.Load(), b))
	}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for sleep(ctx, d.knowledge.beat) {
			err := d.api.call(ctx, 15*time.Second, http.MethodPost, "/knowledge/"+command.String()+"/progress", map[string]int64{"files": files.Load(), "bytes": size.Load()}, nil)
			if statusCode(err) == http.StatusGone {
				cancel()
			}
		}
	}()
	return ctx, work, func() { cancel(); <-done }
}

// space watches the disk of a folder.
func (d *Daemon) space(dir string) disk.Space { return disk.Space{Dir: dir, Ask: d.knowledge.free} }

func (d *Daemon) askKnowledge(ctx context.Context, command uuid.UUID, r kb.Request, work *kb.Work) (out kb.Answer, err error) {
	if len(r.Paths) > knowledgePaths || len(r.Sources) > knowledgeSources {
		return out, errors.New("the question names too many paths")
	}
	switch r.Op {
	case kb.OpCheck:
		out.Checks = d.checkKnowledge(ctx, r.Paths)
		d.startSearch(out.Checks)
	case kb.OpList:
		out.List, err = d.listKnowledge(ctx, r.Path, r.Offset, indexSources(r.Sources))
	case kb.OpSearch:
		out.Search, err = d.searchKnowledge(ctx, indexSources(r.Sources), knowindex.Query{Text: r.Query, Path: r.Path, Cursor: r.Cursor, Limit: r.Limit})
	case kb.OpToc:
		out.Toc, err = d.tocKnowledge(ctx, indexSources(r.Sources), r.Path, r.Cursor, r.Limit)
	case kb.OpRead:
		if r.FromLine > 0 || r.Lines > 0 {
			out.Read, err = d.readPart(ctx, r)
			break
		}
		out.Read, err = d.readKnowledge(ctx, r.Path)
	case kb.OpCollect:
		out.Collect, err = d.collectKnowledge(ctx, command, r.Sources, r.TextOnly, work)
	case kb.OpStat:
		out.Stat, err = d.statKnowledge(r.Folder, r.Paths)
	case kb.OpApply, kb.OpUndo:
		if r.ChangeID == nil || !validID(*r.ChangeID) {
			return out, errors.New("the ID of the change is missing")
		}
		if r.Op == kb.OpApply {
			out.Apply, err = d.applyKnowledge(ctx, command, *r.ChangeID, r.Folder, work)
		} else {
			out.Undo, err = d.undoKnowledge(*r.ChangeID)
		}
		d.search.changed()
	default:
		err = fmt.Errorf("unknown question %q", r.Op)
	}
	return out, err
}

// refusal is why a path is not used. Reason is one of the reasons of an Excluded.
type refusal struct{ reason, detail string }

func (r *refusal) Error() string {
	text := map[string]string{
		kb.ReasonOutside: "it is outside allowed_roots of this machine", kb.ReasonHidden: "it is in a hidden folder", kb.ReasonLink: "it is a link",
		kb.ReasonSecretName: "its name says that it holds a secret", kb.ReasonSecretContent: "it holds a secret", kb.ReasonTooLarge: "it is too large",
		kb.ReasonType: "this type of file is not used as knowledge", kb.ReasonInstructions: "agents read this file as instructions",
		kb.ReasonUnreadable: "it cannot be read", kb.ReasonUnsafePath: "the path is not safe", kb.ReasonTooDeep: "there are too many folders in folders",
		kb.ReasonUnsearchable: "it could not be searched for secrets to its end", reasonMissing: "it does not exist on this machine",
	}[r.reason]
	if r.detail != "" {
		text += " (" + r.detail + ")"
	}
	return text
}

const reasonMissing = "missing"

func refuse(reason string) *refusal { return &refusal{reason: reason} }

func reasonOf(err error) string {
	var r *refusal
	if errors.As(err, &r) {
		return r.reason
	}
	if errors.Is(err, fs.ErrNotExist) {
		return reasonMissing
	}
	return kb.ReasonUnreadable
}

func excluded(p string, err error) kb.Excluded {
	x := kb.Excluded{Path: p, Reason: reasonOf(err)}
	if x.Reason == reasonMissing {
		x.Reason, x.Detail = kb.ReasonUnreadable, "missing"
	}
	var r *refusal
	if errors.As(err, &r) && r.detail != "" {
		x.Detail = r.detail
	}
	return x
}

// spot is a place on the disk: an allowed root without links, and the way below it.
type spot struct{ root, rel string }

func (s spot) path() string { return filepath.Join(s.root, filepath.FromSlash(s.rel)) }

// find resolves the links in a path and then compares it with allowed_roots. If the path
// does not exist, the nearest folder that does decides; missing says so.
func (d *Daemon) find(p string) (s spot, missing bool, err error) {
	if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
		return s, false, refuse(kb.ReasonUnsafePath)
	}
	at, rest := filepath.Clean(p), ""
	for {
		if _, err := os.Lstat(at); err == nil {
			break
		} else if errors.Is(err, fs.ErrPermission) {
			return s, false, refuse(kb.ReasonUnreadable)
		}
		up := filepath.Dir(at)
		if up == at {
			return s, false, refuse(kb.ReasonOutside)
		}
		at, rest, missing = up, filepath.Join(filepath.Base(at), rest), true
	}
	real, err := filepath.EvalSymlinks(at)
	if err != nil { // a link that leads nowhere
		return s, false, refuse(kb.ReasonLink)
	}
	real = filepath.Join(real, rest)
	for _, root := range d.runner.rules().AllowedRoots {
		if r, err := filepath.EvalSymlinks(root); err == nil && within(real, r) && len(r) > len(s.root) {
			s.root = r
		}
	}
	if s.root == "" || d.ownState(real) {
		return spot{}, missing, refuse(kb.ReasonOutside)
	}
	if d.pipe.filter.covers(real) {
		return spot{}, missing, &refusal{kb.ReasonOutside, "exclude_paths"}
	}
	rel, err := filepath.Rel(s.root, real)
	if err != nil {
		return spot{}, missing, refuse(kb.ReasonOutside)
	}
	s.rel = filepath.ToSlash(rel)
	if s.rel == "." {
		return s, missing, nil
	}
	// The name that was given counts too: a link may hide what it leads to, or the reverse.
	for _, name := range []string{s.rel, filepath.Base(p)} {
		if why, bad := kb.SecretName(name); bad {
			return s, missing, &refusal{kb.ReasonSecretName, why}
		}
	}
	if kb.Hidden(s.rel) {
		return s, missing, refuse(kb.ReasonHidden)
	}
	return s, missing, nil
}

// ownState reports a path in the private folder of the collector.
func (d *Daemon) ownState(p string) bool {
	own, err := filepath.EvalSymlinks(d.state)
	return folded(p, d.state) || err == nil && folded(p, own)
}

// openDir walks down one name at a time and never through a link. After each step it
// compares what it opened with what it saw, so a link that is put there in between is
// noticed. perm makes a folder that is missing; without it that is an error.
func openDir(top *os.Root, rel string, perm func(rel string) fs.FileMode) (*os.Root, error) {
	cur, err := top.OpenRoot(".")
	if err != nil || rel == "." || rel == "" {
		return cur, err
	}
	walked := ""
	for _, name := range strings.Split(rel, "/") {
		walked = path.Join(walked, name)
		st, err := cur.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) && perm != nil {
			if err = cur.Mkdir(name, perm(walked)); err == nil || errors.Is(err, fs.ErrExist) {
				st, err = cur.Lstat(name)
			}
		}
		var next *os.Root
		switch {
		case err != nil:
		case st.Mode()&fs.ModeSymlink != 0:
			err = refuse(kb.ReasonLink)
		case !st.IsDir():
			err = refuse(kb.ReasonUnsafePath)
		default:
			if next, err = cur.OpenRoot(name); err == nil {
				if now, serr := next.Stat("."); serr != nil || !os.SameFile(st, now) {
					next.Close()
					err = refuse(kb.ReasonLink)
				}
			}
		}
		cur.Close()
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// openFile opens a regular file, never a link, and never waits at a pipe.
func openFile(dir *os.Root, name string) (*os.File, fs.FileInfo, error) {
	st, err := dir.Lstat(name)
	switch {
	case err != nil:
		return nil, nil, err
	case st.Mode()&fs.ModeSymlink != 0:
		return nil, nil, refuse(kb.ReasonLink)
	case !st.Mode().IsRegular():
		return nil, nil, refuse(kb.ReasonUnsafePath)
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, nil, err
	}
	if now, err := f.Stat(); err != nil || !os.SameFile(st, now) {
		f.Close()
		return nil, nil, refuse(kb.ReasonLink)
	}
	return f, st, nil
}

// openBelow opens a file by its path below a folder.
func openBelow(dir *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	sub, err := openDir(dir, path.Dir(rel), nil)
	if err != nil {
		return nil, nil, err
	}
	defer sub.Close()
	return openFile(sub, path.Base(rel))
}

func entries(dir *os.Root, most int) ([]fs.DirEntry, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	list, err := f.ReadDir(most)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	slices.SortFunc(list, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return list, err
}

// packages are folders of programs. Nobody wrote knowledge there.
var packages = map[string]bool{"node_modules": true, "__pycache__": true, "venv": true}

// noise is never worth a line in a report.
var noise = map[string]bool{".DS_Store": true, ".git": true, "Thumbs.db": true, "desktop.ini": true}

type walker struct {
	d         *Daemon
	ctx       context.Context
	end       time.Time // zero: no limit
	base      string    // the folder on the disk
	left      int
	truncated bool
	file      func(dir *os.Root, rel string) error // dir is the folder that has the file
	skip      func(kb.Excluded)
}

func (w *walker) walk(dir *os.Root, rel string, depth int) error {
	list, err := entries(dir, w.left+1)
	if err != nil {
		w.skip(excluded(rel, err))
		return nil
	}
	for _, e := range list {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if w.left--; w.left < 0 || !w.end.IsZero() && time.Now().After(w.end) {
			w.truncated = true
			return nil
		}
		name := e.Name()
		if noise[name] {
			continue
		}
		p := path.Join(rel, name)
		why, bad := kb.SecretName(name)
		switch {
		case bad:
			w.skip(kb.Excluded{Path: p, Reason: kb.ReasonSecretName, Detail: why})
		case kb.Hidden(name):
			w.skip(kb.Excluded{Path: p, Reason: kb.ReasonHidden})
		case e.Type()&fs.ModeSymlink != 0:
			w.skip(kb.Excluded{Path: p, Reason: kb.ReasonLink})
		case w.d.pipe.filter.covers(filepath.Join(w.base, filepath.FromSlash(p))):
			w.skip(kb.Excluded{Path: p, Reason: kb.ReasonOutside, Detail: "exclude_paths"})
		case e.IsDir() && (packages[name] || w.d.ownState(filepath.Join(w.base, filepath.FromSlash(p)))):
			w.skip(kb.Excluded{Path: p, Reason: kb.ReasonType})
		case e.IsDir() && depth >= knowledgeDepth:
			w.skip(kb.Excluded{Path: p, Reason: kb.ReasonTooDeep, Detail: fmt.Sprintf("more than %d folders in each other", knowledgeDepth)})
		case e.IsDir():
			sub, err := openDir(dir, name, nil)
			if err != nil {
				w.skip(excluded(p, err))
				continue
			}
			err = w.walk(sub, p, depth+1)
			sub.Close()
			if err != nil || w.truncated {
				return err
			}
		case !e.Type().IsRegular() || kb.Allowed(name) != nil:
			w.skip(kb.Excluded{Path: p, Reason: kb.ReasonType})
		default:
			if _, err := kb.CleanPath(p); err != nil {
				w.skip(kb.Excluded{Path: p, Reason: kb.ReasonUnsafePath})
				continue
			}
			if err := w.file(dir, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// at opens the root of a spot and the folder that it is, or that it is in.
func (s spot) open() (dir *os.Root, isDir bool, err error) {
	top, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, false, err
	}
	defer top.Close()
	if s.rel == "." {
		dir, err = openDir(top, ".", nil)
		return dir, true, err
	}
	parent, err := openDir(top, path.Dir(s.rel), nil)
	if err != nil {
		return nil, false, err
	}
	st, err := parent.Lstat(path.Base(s.rel))
	if err != nil || !st.IsDir() {
		return parent, false, errors.Join(err)
	}
	defer parent.Close()
	dir, err = openDir(parent, path.Base(s.rel), nil)
	return dir, true, err
}

func (d *Daemon) checkKnowledge(ctx context.Context, paths []string) []kb.Check {
	out, end, left := []kb.Check{}, time.Now().Add(knowledgeCheck), knowledgeOutlines
	check := func(p string) kb.Check {
		c := kb.Check{Path: p, Status: kb.CheckOK, Outline: []kb.Doc{}}
		until := time.Now().Add(knowledgeSource)
		if until.After(end) {
			until = end
		}
		if err := d.checkSource(ctx, &c, until, min(left, knowledgeOutline)); err != nil {
			c.Reason = err.Error()
			switch reasonOf(err) {
			case reasonMissing:
				c.Status = kb.CheckMissing
			case kb.ReasonOutside:
				c.Status = kb.CheckOutside
			case kb.ReasonSecretName, kb.ReasonSecretContent:
				c.Status = kb.CheckSecret
			default:
				c.Status = kb.CheckUnreadable
			}
		}
		left -= len(c.Outline)
		return c
	}
	var waiting []knowindex.Source
	for _, p := range paths {
		c := check(p)
		if out = append(out, c); c.Searching {
			waiting = append(waiting, knowindex.Source{Path: p})
		}
	}
	if len(waiting) == 0 {
		return out
	}
	// Often the index is soon ready. If not, it goes on, and the next check knows more.
	d.search.again(waiting)
	d.search.refresh(ctx, waiting, min(knowledgeWait, time.Until(end)))
	for i, c := range out {
		if c.Searching && time.Until(end) > 0 {
			left += len(c.Outline)
			out[i] = check(c.Path)
		}
	}
	return out
}

var indexNames = []string{"index.md", "readme.md", "_index.md", "summary.md", "00-index.md", "readme.txt"}

func (d *Daemon) checkSource(ctx context.Context, c *kb.Check, end time.Time, most int) error {
	s, missing, err := d.find(c.Path)
	if err != nil {
		return err
	}
	if missing {
		return refuse(reasonMissing)
	}
	dir, isDir, err := s.open()
	if dir != nil {
		defer dir.Close()
	}
	if err != nil {
		return err
	}
	kind := kb.KindFile
	known := d.search.x.Known([]knowindex.Source{{Path: c.Path}})
	if !isDir {
		c.Kind = &kind
		name := path.Base(s.rel)
		doc, waits, err := d.outline(ctx, dir, name, name, end, known, s.path())
		if err != nil {
			return err
		}
		if c.Searching = waits; doc.Unscanned {
			c.Unsearched = 1
		}
		c.Documents, c.Bytes, c.Outline = 1, doc.Bytes, append(c.Outline, doc)
		if doc.Unscanned && searchable(name) {
			c.Reason = "not searched for secrets completely"
		}
		if doc.Bytes == 0 {
			c.Status = kb.CheckEmpty
		}
		return nil
	}
	kind = kb.KindDirectory
	c.Kind = &kind
	rank, skipped, unknown := len(indexNames), 0, 0
	search := time.Now().Add(time.Until(end) * 6 / 10) // the rest is for the names of the other files
	w := walker{d: d, ctx: ctx, end: end, base: s.path(), left: knowledgeEntries, skip: func(kb.Excluded) { skipped++ }}
	w.file = func(dir *os.Root, rel string) error {
		if !kb.IsDocument(rel) {
			return nil
		}
		n := slices.Index(indexNames, strings.ToLower(rel))
		full, enough := filepath.Join(s.path(), filepath.FromSlash(rel)), len(c.Outline) >= most
		if enough && n < 0 {
			c.Truncated = true
			st, err := dir.Lstat(path.Base(rel))
			if err != nil {
				skipped++
				return nil
			}
			switch state, _ := known.Of(full, st); state {
			case knowindex.Secret, knowindex.Failed:
				skipped++
				return nil
			case knowindex.Waiting:
				c.Searching = true
				fallthrough
			case knowindex.Partly:
				if c.Unsearched++; searchable(rel) {
					unknown++
				}
			}
			c.Documents++
			c.Bytes += st.Size()
			return nil
		}
		doc, waits, err := d.outline(ctx, dir, path.Base(rel), rel, search, known, full)
		if err != nil {
			skipped++
			return nil
		}
		if n >= 0 && n < rank {
			rank, c.Index = n, &rel
		}
		if c.Searching = c.Searching || waits; doc.Unscanned {
			if c.Unsearched++; searchable(rel) {
				unknown++
			}
		}
		c.Documents++
		c.Bytes += doc.Bytes
		if enough {
			c.Truncated = true
		} else {
			c.Outline = append(c.Outline, doc)
		}
		return nil
	}
	if err := w.walk(dir, "", 0); err != nil {
		return err
	}
	c.Truncated = c.Truncated || w.truncated
	if c.Documents == 0 && !w.truncated {
		c.Status = kb.CheckEmpty
	}
	var notes []string
	if skipped > 0 {
		notes = append(notes, fmt.Sprintf("%d files or folders are left out", skipped))
	}
	if unknown > 0 {
		notes = append(notes, fmt.Sprintf("%d documents are not searched for secrets completely", unknown))
	}
	c.Reason = strings.Join(notes, "; ")
	return nil
}

func searchable(rel string) bool { return kb.IsText(rel) || kb.IsOffice(rel) }

// outline describes a document and refuses one that holds a secret. What the index found out
// about the file as it is now counts. Else a small one is searched here, and a large one, or one
// that comes too late, waits for the index. full is the path without links.
func (d *Daemon) outline(ctx context.Context, dir *os.Root, name, rel string, end time.Time, known *knowindex.Known, full string) (doc kb.Doc, waits bool, err error) {
	f, st, err := openFile(dir, name)
	if err != nil {
		return kb.Doc{}, false, err
	}
	defer f.Close()
	state, sum := known.Of(full, st)
	if state != knowindex.Clean && state != knowindex.Partly && st.Size() <= knowledgeHash && time.Now().Before(end) {
		doc, err := d.inspect(ctx, rel, f, st.Size(), d.ownRule())
		doc.Title = d.safeTitle(doc.Title)
		return doc, false, err
	}
	switch state {
	case knowindex.Secret:
		return kb.Doc{}, false, refuse(kb.ReasonSecretContent)
	case knowindex.Failed:
		return kb.Doc{}, false, refuse(kb.ReasonUnsearchable)
	}
	b, err := io.ReadAll(io.LimitReader(f, 16<<10))
	return kb.Doc{Path: rel, Bytes: st.Size(), SHA256: sum, Unscanned: state != knowindex.Clean, Title: d.safeTitle(kb.Title(rel, b))}, state == knowindex.Waiting, err
}

// safeTitle is the title, unless the heading itself holds a secret.
func (d *Daemon) safeTitle(t string) string {
	if _, bad := d.secret("title.md", []byte(t)); bad {
		return ""
	}
	return t
}

// inspect describes a file and refuses one that holds a secret, or that could not be searched
// to its end.
func (d *Daemon) inspect(ctx context.Context, rel string, f io.ReaderAt, size int64, own func(string) int) (kb.Doc, error) {
	x, err := kb.Inspect(ctx, rel, f, size, own)
	switch {
	case x.Bad:
		return kb.Doc{}, &refusal{kb.ReasonSecretContent, x.Detail}
	case ctx.Err() != nil:
		return kb.Doc{}, ctx.Err()
	case errors.Is(err, kb.ErrUnfinished):
		return kb.Doc{}, refuse(kb.ReasonUnsearchable)
	case err != nil:
		return kb.Doc{}, err
	}
	return x.Doc, nil
}

// listKnowledge lists a folder, a page at a time. offset is Next of the page before. sources
// are those that the folder lies in.
func (d *Daemon) listKnowledge(ctx context.Context, p string, offset int, sources []knowindex.Source) (*kb.ListAnswer, error) {
	s, missing, err := d.find(p)
	if err == nil && missing {
		err = refuse(reasonMissing)
	}
	if err != nil {
		return nil, err
	}
	dir, isDir, err := s.open()
	if dir != nil {
		defer dir.Close()
	}
	if err != nil {
		return nil, err
	}
	if !isDir {
		return nil, errors.New("this is not a folder")
	}
	list, err := entries(dir, -1)
	if err != nil {
		return nil, err
	}
	at := 0 // entries that a person sees
	out := &kb.ListAnswer{Path: filepath.Clean(p), Entries: []kb.Entry{}}
	end := time.Now().Add(knowledgeListScan)
	known, searching := d.search.x.Known(sources), false
	slices.SortStableFunc(list, func(a, b fs.DirEntry) int { // folders first
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		return 0
	})
	for _, e := range list {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		name := e.Name()
		_, secret := kb.SecretName(name)
		if noise[name] || kb.Hidden(name) && !secret {
			continue
		}
		if at++; at <= offset {
			continue
		}
		if len(out.Entries) == knowledgeList {
			out.Truncated, out.Next = true, at-1
			break
		}
		x := kb.Entry{Name: name, Path: filepath.Join(out.Path, name), Kind: kb.KindFile}
		no := func(why string) { x.Excluded = &why }
		if st, err := e.Info(); err == nil && !e.IsDir() {
			x.Bytes = st.Size()
		}
		switch {
		case d.pipe.filter.covers(filepath.Join(s.path(), name)):
			if e.IsDir() {
				x.Kind = kb.KindDirectory
			}
			no(kb.ReasonOutside)
		case e.IsDir():
			x.Kind = kb.KindDirectory
			if secret {
				no(kb.ReasonSecretName)
			} else if packages[name] {
				no(kb.ReasonType)
			}
		case secret:
			no(kb.ReasonSecretName)
		case e.Type()&fs.ModeSymlink != 0:
			x.Kind = "link"
			no(kb.ReasonLink)
		case !e.Type().IsRegular():
			x.Kind = "other"
			no(kb.ReasonType)
		case kb.Allowed(name) != nil:
			no(kb.ReasonType)
		default:
			doc, waits, err := d.outline(ctx, dir, name, name, end, known, filepath.Join(s.path(), name))
			if err != nil {
				no(reasonOf(err))
			}
			x.Title, x.Unsearched = doc.Title, doc.Unscanned && kb.IsDocument(name)
			x.Searching = x.Unsearched && waits && len(sources) > 0
			searching = searching || x.Searching
		}
		out.Entries = append(out.Entries, x)
	}
	if searching {
		d.search.refresh(ctx, sources, 0)
	}
	return out, nil
}

func (d *Daemon) readKnowledge(ctx context.Context, p string) (*kb.ReadAnswer, error) {
	out := &kb.ReadAnswer{Path: filepath.Clean(p), Name: filepath.Base(p), Mime: cmp.Or(kb.Mime(p), "application/octet-stream")}
	no := func(err error) (*kb.ReadAnswer, error) {
		x := excluded(out.Name, err)
		out.Excluded = &x
		return out, nil
	}
	s, missing, err := d.find(p)
	if err == nil && missing {
		err = refuse(reasonMissing)
	}
	if r := reasonOf(err); err != nil && (r == kb.ReasonSecretName || r == kb.ReasonHidden) {
		return no(err)
	}
	if err != nil {
		return nil, err
	}
	dir, isDir, err := s.open()
	if dir != nil {
		defer dir.Close()
	}
	if err != nil {
		return nil, err
	}
	if isDir {
		return nil, errors.New("this is a folder")
	}
	name := path.Base(s.rel) // a link may have another name than its file
	if kb.Allowed(name) != nil {
		return no(refuse(kb.ReasonType))
	}
	out.Mime = kb.Mime(name)
	f, st, err := openFile(dir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out.Bytes = st.Size()
	doc, err := d.inspect(ctx, name, f, st.Size(), d.ownRule())
	if r := reasonOf(err); err != nil && (r == kb.ReasonSecretContent || r == kb.ReasonUnsearchable) {
		return no(err)
	}
	if err != nil {
		return nil, err
	}
	out.SHA256 = doc.SHA256
	var text string
	switch {
	case kb.IsText(name):
		b, err := io.ReadAll(io.NewSectionReader(f, 0, 2*kb.MaxText+2)) // enough in every encoding
		if err != nil {
			return nil, err
		}
		if text = kb.Text(b); int64(len(b)) < st.Size() {
			text, out.Truncated = strings.TrimRight(text, "\uFFFD"), true
		}
	case kb.IsOffice(name):
		first := &firstPart{max: kb.MaxText + 1}
		if err := extract.OfficeTo(ctx, f, st.Size(), first); err != nil && !errors.Is(err, errEnough) {
			return out, ctx.Err() // no text is known
		}
		text = first.String()
	default:
		return out, nil
	}
	if len(text) > kb.MaxText {
		text, out.Truncated = strings.ToValidUTF8(text[:kb.MaxText], ""), true
	}
	// Somebody may have written into the file since it was searched.
	if why, bad := d.secret("text.md", []byte(text)); bad {
		out.SHA256 = ""
		return no(&refusal{kb.ReasonSecretContent, why})
	}
	out.Text = &text
	return out, nil
}

var errEnough = errors.New("the rest is not needed")

// firstPart keeps the beginning of what is written.
type firstPart struct {
	strings.Builder
	max int
}

func (p *firstPart) Write(b []byte) (int, error) {
	n := min(len(b), p.max-p.Len())
	p.Builder.Write(b[:n])
	if n < len(b) {
		return n, errEnough
	}
	return n, nil
}

// secret searches a content for what the program knows and what the person added. One that
// cannot be searched to its end counts as a secret.
func (d *Daemon) secret(name string, b []byte) (string, bool) {
	why, bad, _, err := kb.ScanOwn(context.Background(), name, bytes.NewReader(b), int64(len(b)), d.ownRule())
	if err != nil {
		return err.Error(), true
	}
	return why, bad
}

// collectKnowledge packs sources. The first pass decides about every file; the second one
// writes it and checks that it is still the same.
func (d *Daemon) collectKnowledge(ctx context.Context, command uuid.UUID, sources []kb.CollectSource, textOnly bool, work *kb.Work) (*kb.CollectAnswer, error) {
	m := kb.Manifest{ExportedAt: time.Now(), Sources: []kb.ManifestSource{}, Excluded: []kb.Excluded{}}
	out := &kb.CollectAnswer{}
	var dirs []*os.Root // of m.Sources
	defer func() {
		for _, r := range dirs {
			r.Close()
		}
	}()
	for _, src := range sources {
		x, dir, no, err := d.collectSource(ctx, src, textOnly, work)
		if err != nil {
			return nil, err
		}
		m.Excluded = append(m.Excluded, no...)
		if x == nil {
			continue
		}
		m.Sources, dirs = append(m.Sources, *x), append(dirs, dir)
		for _, f := range x.Files {
			out.Files++
			out.Bytes += f.Bytes
		}
	}
	m.Excluded = append(m.Excluded, m.HideSecrets(func(s string) (string, bool) { return d.secret("text.md", []byte(s)) })...)
	out.Excluded = slices.Clone(m.Excluded)

	if err := d.step("pack"); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(d.state, "knowledge-*.zip") // mode 0600
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := kb.WriteZipTo(ctx, d.space(d.state).Writer(tmp), m, func(i int, rel string) (io.ReadCloser, error) {
		f, _, err := openBelow(dirs[i], rel)
		return f, err
	}, &kb.Work{Progress: work.Progress, Left: func(_ int, f kb.Doc, why kb.Excluded) {
		out.Files, out.Bytes, out.Excluded = out.Files-1, out.Bytes-f.Bytes, append(out.Excluded, why)
	}}); err != nil {
		return nil, err
	}
	if n := len(out.Excluded); n > kb.ShownExcluded {
		out.Excluded, out.ExcludedTotal = out.Excluded[:kb.ShownExcluded], n
	}
	return out, d.api.upload(ctx, bundlePath(command), tmp)
}

func bundlePath(command uuid.UUID) string { return "/knowledge/" + command.String() + "/bundle" }

// collectSource decides about every file of a source. Without a source all of it is left out.
func (d *Daemon) collectSource(ctx context.Context, src kb.CollectSource, textOnly bool, work *kb.Work) (_ *kb.ManifestSource, _ *os.Root, no []kb.Excluded, err error) {
	base := filepath.Base(src.Path)
	if _, err := kb.CleanPath(base); err != nil {
		base = src.Key
	}
	x := &kb.ManifestSource{Key: src.Key, Kind: kb.KindDirectory, Scope: src.Scope, Project: src.Project, Source: src.Source, Files: []kb.Doc{}}
	x.Path = base
	s, missing, err := d.find(src.Path)
	if err == nil && missing {
		err = refuse(reasonMissing)
	}
	var dir *os.Root
	isDir, used := false, false
	if err == nil {
		dir, isDir, err = s.open()
	}
	defer func() {
		if dir != nil && !used {
			dir.Close()
		}
	}()
	if err != nil {
		return nil, nil, []kb.Excluded{excluded(base, err)}, nil
	}
	type file struct {
		rel  string
		size int64
		doc  kb.Doc
		err  error
	}
	var list []file
	add := func(at *os.Root, rel string) error {
		f := file{rel: rel}
		if st, err := at.Lstat(path.Base(rel)); err == nil {
			f.size = st.Size()
		}
		list = append(list, f)
		return nil
	}
	show := func(string) string { return base }
	if isDir {
		show = func(rel string) string { return base + "/" + rel }
		w := walker{d: d, ctx: ctx, base: s.path(), left: math.MaxInt / 2, file: add, skip: func(e kb.Excluded) {
			e.Path = show(e.Path)
			no = append(no, e)
		}}
		err = w.walk(dir, "", 0)
	} else {
		x.Kind, x.Path = kb.KindFile, path.Base(s.rel)
		if e := kb.Allowed(x.Path); e != nil {
			return nil, nil, []kb.Excluded{{Path: base, Reason: e.Reason, Detail: e.Detail}}, nil
		}
		err = add(dir, x.Path)
	}
	if err == nil {
		err = kb.Each(ctx, len(list), func(i int) int64 { return list[i].size }, func(ctx context.Context, i int) error {
			f := &list[i]
			f.doc, f.err = d.collectFile(ctx, dir, f.rel, textOnly, work)
			work.Did(1, f.doc.Bytes)
			return ctx.Err()
		})
	}
	if err != nil {
		return nil, nil, nil, err
	}
	for _, f := range list {
		if f.err != nil {
			no = append(no, excluded(show(f.rel), f.err))
		} else {
			x.Files = append(x.Files, f.doc)
		}
	}
	if !isDir && len(x.Files) == 0 {
		return nil, nil, no, nil
	}
	used = true
	return x, dir, no, nil
}

// collectFile decides whether a file may go out.
func (d *Daemon) collectFile(ctx context.Context, dir *os.Root, rel string, textOnly bool, work *kb.Work) (kb.Doc, error) {
	if d.knowledge.instructions(rel) {
		return kb.Doc{}, refuse(kb.ReasonInstructions)
	}
	if textOnly && !kb.IsText(rel) {
		return kb.Doc{}, refuse(kb.ReasonType)
	}
	f, st, err := openBelow(dir, rel)
	if err != nil {
		return kb.Doc{}, err
	}
	defer f.Close()
	if !textOnly {
		return d.inspect(ctx, rel, f, st.Size(), d.ownRule())
	}
	b, err := io.ReadAll(io.LimitReader(f, kb.MaxText+1))
	if err != nil {
		return kb.Doc{}, err
	}
	if len(b) > kb.MaxText {
		return kb.Doc{}, refuse(kb.ReasonTooLarge)
	}
	doc, err := d.inspect(ctx, rel, bytes.NewReader(b), int64(len(b)), d.ownRule())
	if err == nil && (!utf8.Valid(b) || slices.Contains(b, 0)) {
		err = &refusal{kb.ReasonUnreadable, "not UTF-8"}
	}
	return doc, err
}

// upload sends a file as it is.
func (a *api) upload(ctx context.Context, path string, f *os.File) error {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	return again(ctx, func() error {
		return a.transfer(ctx, http.MethodPost, path, io.NewSectionReader(f, 0, size), size, nil, nil)
	})
}

// fetch gets a file into f.
func (a *api) fetch(ctx context.Context, path string, f *os.File, space disk.Space) (size int64, err error) {
	err = again(ctx, func() error {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := f.Truncate(0); err != nil {
			return err
		}
		return a.transfer(ctx, http.MethodGet, path, nil, 0, space.Writer(f), space.Need)
	})
	if err == nil {
		size, err = f.Seek(0, io.SeekCurrent)
	}
	return size, err
}

// again tries up to three times, unless the server refuses or the disk is full.
func again(ctx context.Context, do func() error) (err error) {
	for try := range 3 {
		if try > 0 && !sleep(ctx, time.Duration(try)*time.Second) {
			return ctx.Err()
		}
		err = do()
		var full *disk.Full
		if c := statusCode(err); err == nil || c >= 400 && c < 500 || c == http.StatusInsufficientStorage || errors.As(err, &full) {
			break
		}
	}
	return err
}

// transferIdle is how long nothing may move. The whole may take as long as it needs.
var transferIdle = 2 * time.Minute

// transfer sends or gets a file that may be large.
func (a *api) transfer(ctx context.Context, method, path string, body io.Reader, size int64, to io.Writer, need func(int64) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(transferIdle, func() { cancel(errors.New("the connection to the server stands still")) })
	defer idle.Stop()
	if body != nil {
		body = moving{body, idle}
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/zip")
	}
	fail := func(err error) error {
		if c := context.Cause(ctx); err != nil && c != nil {
			return c
		}
		return err
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return &statusError{code: resp.StatusCode, msg: string(b)}
	}
	if to == nil {
		return nil
	}
	if err := need(resp.ContentLength); err != nil {
		return err
	}
	_, err = io.Copy(to, moving{resp.Body, idle})
	return fail(err)
}

type moving struct {
	r    io.Reader
	idle *time.Timer
}

func (m moving) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	if n > 0 {
		m.idle.Reset(transferIdle)
	}
	return n, err
}
