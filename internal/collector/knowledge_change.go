package collector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/disk"
	kb "missioncontrol/internal/knowledge"
)

// A change is kept while it is one of the last keepChanges or younger than keepChangeFor.
const (
	keepChanges   = 50
	keepChangeFor = 90 * 24 * time.Hour
)

// States of a journal. Applying and undoing are found only after a crash. Failed is a change
// or an undo that could not be taken back completely, because somebody else changed a file.
// Nothing repairs it without being asked: the files may belong to other work by now.
const (
	changeApplying = "applying"
	changeApplied  = "applied"
	changeUndoing  = "undoing"
	changeUndone   = "undone"
	changeFailed   = "failed"
)

// journal is on disk before the first file changes, with everything that brings the old
// state back.
type journal struct {
	ID     uuid.UUID         `json:"id"`
	State  string            `json:"state"`
	At     time.Time         `json:"at"`
	Folder string            `json:"folder"`
	Root   string            `json:"root"`
	Rel    string            `json:"rel"` // of the folder, below the root
	Files  []journalFile     `json:"files"`
	Dirs   []string          `json:"dirs"`  // folders that the change makes, below the root
	Modes  map[string]uint32 `json:"modes"` // of the folders that may become empty and go
	Apply  kb.ApplyAnswer    `json:"apply"`
	Undo   *kb.UndoAnswer    `json:"undo,omitempty"`
}

// journalFile is one file, below the folder. A nil hash means that there is no file.
type journalFile struct {
	Path   string  `json:"path"`
	Before *string `json:"before"`
	After  *string `json:"after"`
	Mode   uint32  `json:"mode,omitempty"`
}

func (d *Daemon) changesDir() string { return filepath.Join(d.state, "knowledge") }

func (d *Daemon) changeDir(id uuid.UUID) string { return filepath.Join(d.changesDir(), id.String()) }

func (d *Daemon) loadChange(id uuid.UUID) (*journal, error) {
	b, err := os.ReadFile(filepath.Join(d.changeDir(id), "journal.json"))
	if err != nil {
		return nil, err
	}
	j := &journal{}
	if err := json.Unmarshal(b, j); err != nil || j.ID != id {
		return nil, errors.New("the record of this change is damaged")
	}
	return j, nil
}

func (d *Daemon) saveChange(j *journal) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return ipc.WriteFileAtomic(filepath.Join(d.changeDir(j.ID), "journal.json"), b, 0o600)
}

func (d *Daemon) backupPath(j *journal, i int) string {
	return filepath.Join(d.changeDir(j.ID), fmt.Sprintf("before-%d", i))
}

func (j *journal) temp(i int) string { return fmt.Sprintf(".amc-%s-%d.tmp", j.ID, i) }

func (j *journal) at(rel string) string { return path.Join(j.Rel, rel) }

func same(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// changedNow is the hash of something that is no file of ours, such as a link or a folder.
var changedNow = "changed"

// now returns the hash of a file and nil if there is none.
func now(top *os.Root, rel string) (*string, error) {
	h, _, err := copyBelow(top, rel, nil)
	return h, err
}

// copyBelow is now and copies the file on the way, if to is not nil.
func copyBelow(top *os.Root, rel string, to io.Writer) (*string, fs.FileInfo, error) {
	f, st, err := openBelow(top, rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil, nil
	case err != nil:
		return &changedNow, nil, err
	}
	defer f.Close()
	sum := sha256.New()
	w := io.Writer(sum)
	if to != nil {
		w = io.MultiWriter(sum, to)
	}
	if _, err := io.Copy(w, f); err != nil {
		return &changedNow, nil, err
	}
	h := hex.EncodeToString(sum.Sum(nil))
	return &h, st, nil
}

// keep copies a file to a private place before it is changed. Without a file it returns nil.
func (d *Daemon) keep(top *os.Root, rel, to string) (h *string, st fs.FileInfo, err error) {
	if st, err := lstatBelow(top, rel); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	} else if err != nil {
		return nil, nil, err
	} else if err := d.space(d.state).Need(st.Size()); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, nil, err
	}
	h, st, err = copyBelow(top, rel, f)
	if err == nil {
		err = f.Sync()
	}
	return h, st, errors.Join(err, f.Close())
}

func lstatBelow(top *os.Root, rel string) (fs.FileInfo, error) {
	dir, err := openDir(top, path.Dir(rel), nil)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.Lstat(path.Base(rel))
}

// roomFor refuses a change that would fill a disk: the new files are written next to the old
// ones, and the old ones are copied first.
func (d *Daemon) roomFor(root string, fresh, old int64) error {
	if disk.Same(root, d.state) {
		return d.space(root).Need(fresh + old)
	}
	return errors.Join(d.space(root).Need(fresh), d.space(d.state).Need(old))
}

// place checks one path of a change, apart from its content.
func (d *Daemon) place(s spot, rel string) error {
	if _, err := kb.CleanPath(rel); err != nil {
		return refuse(kb.ReasonUnsafePath)
	}
	if x := kb.Allowed(rel); x != nil {
		return &refusal{x.Reason, x.Detail}
	}
	if d.knowledge.instructions(rel) {
		return refuse(kb.ReasonInstructions)
	}
	at := filepath.Join(s.path(), filepath.FromSlash(rel))
	if d.ownState(at) {
		return refuse(kb.ReasonOutside)
	}
	if d.pipe.filter.covers(at) {
		return &refusal{kb.ReasonOutside, "exclude_paths"}
	}
	return nil
}

// folder finds the folder of a change. It may not exist yet.
func (d *Daemon) folder(p string) (spot, *os.Root, error) {
	s, missing, err := d.find(p)
	if err == nil && missing {
		if _, cerr := kb.CleanPath(s.rel); cerr != nil {
			err = refuse(kb.ReasonUnsafePath)
		}
	}
	if err == nil && !missing {
		if st, serr := os.Lstat(s.path()); serr != nil || !st.IsDir() {
			err = errors.New("it is not a folder")
		}
	}
	if err != nil {
		return s, nil, fmt.Errorf("the folder cannot be used: %w", err)
	}
	top, err := os.OpenRoot(s.root)
	return s, top, err
}

func (d *Daemon) statKnowledge(folder string, paths []string) (*kb.StatAnswer, error) {
	s, top, err := d.folder(folder)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	out := &kb.StatAnswer{Folder: s.path(), Files: []kb.FileStat{}}
	for _, p := range paths {
		f := kb.FileStat{Path: p}
		err := d.place(s, p)
		if err == nil {
			f.SHA256, err = now(top, path.Join(s.rel, p))
		}
		if err != nil {
			why := reasonOf(err)
			f.SHA256, f.Refused = nil, &why
		}
		out.Files = append(out.Files, f)
	}
	return out, nil
}

// sizeBelow is 0 if there is no file.
func sizeBelow(top *os.Root, rel string) int64 {
	st, err := lstatBelow(top, rel)
	if err != nil || !st.Mode().IsRegular() {
		return 0
	}
	return st.Size()
}

func (d *Daemon) step(name string) error {
	if d.knowledge.fault != nil {
		return d.knowledge.fault(name)
	}
	return nil
}

// errCrash lets a test stop in the middle as a crash would.
var errCrash = errors.New("crash")

func (d *Daemon) applyKnowledge(ctx context.Context, command, id uuid.UUID, folder string, work *kb.Work) (*kb.ApplyAnswer, error) {
	d.knowledge.mu.Lock()
	defer d.knowledge.mu.Unlock()
	j, err := d.loadChange(id)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case j.Folder != folder:
		return nil, errors.New("this change belongs to another folder")
	case j.State == changeApplied:
		return &j.Apply, nil // asked again because the first answer was lost
	case j.State == changeApplying:
		if err := d.rollback(j); err != nil {
			return nil, err
		}
	case j.State == changeFailed:
		return nil, errors.New("this change failed before and could not be taken back completely; make a new one")
	default:
		return nil, errors.New("this change was undone")
	}
	bundle, err := os.CreateTemp(d.state, "knowledge-*.zip") // mode 0600
	if err != nil {
		return nil, err
	}
	defer os.Remove(bundle.Name())
	defer bundle.Close()
	size, err := d.api.fetch(ctx, bundlePath(command), bundle, d.space(d.state))
	if err != nil {
		return nil, fmt.Errorf("cannot get the change: %w", err)
	}
	// This also searches every new file for secrets.
	c, err := kb.OpenChange(ctx, bundle, size, &kb.Work{Own: d.ownRule(), Progress: work.Progress})
	if err != nil {
		return nil, err
	}
	if c.ID != id || c.Folder != folder {
		return nil, errors.New("this is not the change that was asked for")
	}
	s, top, err := d.folder(folder)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	var fresh, old int64
	for _, w := range c.Writes {
		fresh += w.Size()
		old += sizeBelow(top, path.Join(s.rel, w.Path))
	}
	for _, x := range c.Deletes {
		old += sizeBelow(top, path.Join(s.rel, x.Path))
	}
	if err := d.roomFor(s.root, fresh, old); err != nil {
		return nil, err
	}

	j = &journal{ID: id, State: changeApplying, At: time.Now().UTC(), Folder: folder, Root: s.root, Rel: s.rel, Files: []journalFile{}, Dirs: []string{}, Modes: map[string]uint32{}}
	if err := os.MkdirAll(d.changeDir(id), 0o700); err != nil {
		return nil, err
	}
	begun := false
	defer func() {
		if !begun {
			_ = os.RemoveAll(d.changeDir(id))
		}
	}()
	add := func(rel string, expect, after *string) error {
		if err := d.place(s, rel); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		h, st, err := d.keep(top, j.at(rel), d.backupPath(j, len(j.Files)))
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if !same(h, expect) {
			return fmt.Errorf("%s has changed in the meantime; nothing was written", rel)
		}
		f := journalFile{Path: rel, Before: h, After: after}
		if h != nil {
			f.Mode = uint32(st.Mode().Perm())
		}
		j.Files = append(j.Files, f)
		return ctx.Err()
	}
	made := map[string]bool{}
	for _, w := range c.Writes {
		h := w.Hash()
		if err := add(w.Path, w.Expect, &h); err != nil {
			return nil, err
		}
		for _, dir := range newDirs(top, path.Dir(j.at(w.Path))) {
			if !made[dir] {
				made[dir] = true
				j.Dirs = append(j.Dirs, dir)
			}
		}
		if w.Expect == nil {
			j.Apply.Created++
		} else {
			j.Apply.Replaced++
		}
	}
	for _, x := range c.Deletes {
		if err := add(x.Path, &x.Expect, nil); err != nil {
			return nil, err
		}
		for dir := path.Dir(j.at(x.Path)); dir != "." && dir != j.Rel; dir = path.Dir(dir) {
			if st, err := top.Lstat(dir); err == nil {
				j.Modes[dir] = uint32(st.Mode().Perm())
			}
		}
		j.Apply.Deleted++
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.saveChange(j); err != nil {
		return nil, err
	}
	begun = true
	if err := d.carryOut(top, j, c); err != nil {
		if errors.Is(err, errCrash) {
			return nil, err
		}
		if back := d.rollback(j); back != nil {
			return nil, fmt.Errorf("%w; %w", err, back)
		}
		return nil, fmt.Errorf("%w; everything is as it was before", err)
	}
	d.log.Info("knowledge files were changed", "change", id, "folder", s.path(), "created", j.Apply.Created, "replaced", j.Apply.Replaced, "deleted", j.Apply.Deleted)
	d.pruneChanges()
	return &j.Apply, nil
}

// newDirs lists the folders on the way that do not exist, the upper ones first.
func newDirs(top *os.Root, rel string) (out []string) {
	for ; rel != "."; rel = path.Dir(rel) {
		if _, err := top.Lstat(rel); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		out = append(out, rel)
	}
	slices.Reverse(out)
	return out
}

func (d *Daemon) carryOut(top *os.Root, j *journal, c *kb.Change) error {
	for i, w := range c.Writes {
		if err := d.step("write:" + w.Path); err != nil {
			return err
		}
		if err := put(top, j, i, w.Reader, w.Hash(), j.Files[i].Before); err != nil {
			return fmt.Errorf("%s: %w", w.Path, err)
		}
	}
	for i := len(c.Writes); i < len(j.Files); i++ {
		f := j.Files[i]
		if err := d.step("delete:" + f.Path); err != nil {
			return err
		}
		if err := remove(top, j.at(f.Path), f.Before); err != nil {
			return fmt.Errorf("%s: %w", f.Path, err)
		}
	}
	dirs := make([]string, 0, len(j.Modes))
	for dir := range j.Modes {
		dirs = append(dirs, dir)
	}
	removeDirs(top, dirs)
	if err := d.step("end"); err != nil {
		return err
	}
	j.State = changeApplied
	if err := d.saveChange(j); err != nil {
		j.State = changeApplying
		return err
	}
	return nil
}

var errChanged = errors.New("the file has changed in the meantime")

var errDamaged = errors.New("the kept copy is damaged")

// put writes file i of a journal next to its place and moves it there in one step. want is the
// hash of what open gives, expect is what must be there until the last moment.
func put(top *os.Root, j *journal, i int, open func() (io.ReadCloser, error), want string, expect *string) error {
	f := j.Files[i]
	perm := fs.FileMode(0o644)
	if f.Mode != 0 {
		perm = fs.FileMode(f.Mode)
	}
	dir, err := openDir(top, path.Dir(j.at(f.Path)), func(rel string) fs.FileMode {
		if m, ok := j.Modes[rel]; ok {
			return fs.FileMode(m)
		}
		return 0o755
	})
	if err != nil {
		return err
	}
	defer dir.Close()
	name, tmp := path.Base(f.Path), j.temp(i)
	_ = dir.Remove(tmp)
	h, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp) // gone already if all went well
	sum := sha256.New()
	from, err := open()
	if err == nil {
		_, err = io.Copy(io.MultiWriter(h, sum), from)
		from.Close()
	}
	if err == nil && hex.EncodeToString(sum.Sum(nil)) != want {
		err = errDamaged
	}
	if err == nil && f.Mode != 0 {
		err = h.Chmod(perm)
	}
	if err == nil {
		err = h.Sync()
	}
	if err = errors.Join(err, h.Close()); err != nil {
		return err
	}
	is, err := now(dir, name)
	if err != nil {
		return err
	}
	if !same(is, expect) {
		return errChanged
	}
	if expect == nil { // a link never replaces a file that appeared just now
		if err := dir.Link(tmp, name); err == nil {
			return nil
		} else if errors.Is(err, fs.ErrExist) {
			return errChanged
		}
	}
	return dir.Rename(tmp, name)
}

func remove(top *os.Root, rel string, expect *string) error {
	is, err := now(top, rel)
	if err != nil {
		return err
	}
	if !same(is, expect) {
		return errChanged
	}
	dir, err := openDir(top, path.Dir(rel), nil)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Remove(path.Base(rel))
}

// removeDirs takes empty folders away, the deepest first. One with content stays.
func removeDirs(top *os.Root, dirs []string) {
	dirs = slices.Clone(dirs)
	slices.SortFunc(dirs, func(a, b string) int { return strings.Count(b, "/") - strings.Count(a, "/") })
	for _, p := range dirs {
		if dir, err := openDir(top, path.Dir(p), nil); err == nil {
			if st, err := dir.Lstat(path.Base(p)); err == nil && st.IsDir() {
				_ = dir.Remove(path.Base(p)) // fails if there is something in it
			}
			dir.Close()
		}
	}
}

// restore brings the files of a journal back. A file that is neither as before nor as
// after the change belongs to somebody else now and stays.
func (d *Daemon) restore(top *os.Root, j *journal) (out kb.UndoAnswer, err error) {
	var errs []error
	for i := len(j.Files) - 1; i >= 0; i-- {
		f := j.Files[i]
		if dir, err := openDir(top, path.Dir(j.at(f.Path)), nil); err == nil {
			_ = dir.Remove(j.temp(i))
			dir.Close()
		}
		if err := d.step("restore:" + f.Path); errors.Is(err, errCrash) {
			return out, err
		} else if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Path, err))
			continue
		}
		is, err := now(top, j.at(f.Path))
		switch {
		case err == nil && same(is, f.Before):
		case err != nil || !same(is, f.After):
			err = errChanged
		case f.Before == nil:
			err = remove(top, j.at(f.Path), f.After)
		default:
			err = put(top, j, i, func() (io.ReadCloser, error) { return os.Open(d.backupPath(j, i)) }, *f.Before, f.After)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Path, err))
			continue
		}
		if f.Before == nil {
			out.Removed++
		} else {
			out.Restored++
		}
	}
	if len(errs) > 0 {
		if len(errs) > 5 {
			errs = errs[:5]
		}
		return out, fmt.Errorf("not everything could be brought back: %w", errors.Join(errs...))
	}
	removeDirs(top, j.Dirs)
	return out, nil
}

// reopen opens the folder of a journal, if it is still the same and still allowed.
func (d *Daemon) reopen(j *journal) (*os.Root, error) {
	s, top, err := d.folder(j.Folder)
	if err != nil {
		return nil, err
	}
	if s.root == j.Root && s.rel == j.Rel {
		return top, nil
	}
	top.Close()
	if s.path() != (spot{j.Root, j.Rel}).path() {
		return nil, errors.New("the folder now leads to another place")
	}
	// Another allowed root holds the same folder. The paths of the journal need the old one.
	return os.OpenRoot(j.Root)
}

// later finds a newer change that still stands and that has a file in common with j. What j
// would bring back is then not the state before that change.
func (d *Daemon) later(j *journal) *journal {
	mine := map[string]bool{}
	key := func(j *journal, f journalFile) string {
		return kb.PathKey(path.Join(filepath.ToSlash(j.Root), j.at(f.Path)))
	}
	for _, f := range j.Files {
		mine[key(j, f)] = true
	}
	for _, x := range d.changes() {
		if x.ID != j.ID && x.State != changeUndone && x.At.After(j.At) && slices.ContainsFunc(x.Files, func(f journalFile) bool { return mine[key(x, f)] }) {
			return x
		}
	}
	return nil
}

// giveUp closes a journal whose files could not all be brought back. The copies stay.
func (d *Daemon) giveUp(j *journal, why error) error {
	j.State = changeFailed
	if err := d.saveChange(j); err != nil {
		return errors.Join(why, err)
	}
	if slices.ContainsFunc(j.Files, func(f journalFile) bool { return f.Before != nil }) {
		return fmt.Errorf("%w; the old files are kept in %s", why, d.changeDir(j.ID))
	}
	return why
}

var errLater = errors.New("a later change touched the same files")

func (d *Daemon) rollback(j *journal) error {
	if d.later(j) != nil {
		return d.giveUp(j, errLater)
	}
	top, err := d.reopen(j)
	if err != nil {
		return err
	}
	defer top.Close()
	if _, err := d.restore(top, j); errors.Is(err, errCrash) {
		return err
	} else if err != nil {
		return d.giveUp(j, err)
	}
	return os.RemoveAll(d.changeDir(j.ID))
}

func (d *Daemon) undoKnowledge(id uuid.UUID) (*kb.UndoAnswer, error) {
	d.knowledge.mu.Lock()
	defer d.knowledge.mu.Unlock()
	j, err := d.loadChange(id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("this machine has no record of the change, so it cannot be undone")
	}
	if err != nil {
		return nil, err
	}
	if j.State == changeUndone && j.Undo != nil {
		return j.Undo, nil
	}
	return d.undo(j)
}

func (d *Daemon) undo(j *journal) (*kb.UndoAnswer, error) {
	if j.State == changeApplying { // a crash in the middle; nobody was told that it is done
		if err := d.rollback(j); err != nil {
			return nil, err
		}
		return &kb.UndoAnswer{}, nil
	}
	if d.later(j) != nil {
		if j.State == changeUndoing {
			return nil, d.giveUp(j, errLater)
		}
		return nil, fmt.Errorf("%w; nothing was undone", errLater)
	}
	top, err := d.reopen(j)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	if j.State != changeUndoing { // first look at all, then touch the first
		var old int64
		for i := range j.Files {
			if st, err := os.Stat(d.backupPath(j, i)); err == nil {
				old += st.Size()
			}
		}
		if err := d.space(j.Root).Need(old); err != nil {
			return nil, fmt.Errorf("%w; nothing was undone", err)
		}
		for _, f := range j.Files {
			is, err := now(top, j.at(f.Path))
			if err == nil && (same(is, f.After) || j.State == changeFailed && same(is, f.Before)) {
				continue
			}
			return nil, fmt.Errorf("%s was changed after this; nothing was undone", f.Path)
		}
	}
	j.State = changeUndoing
	if err := d.saveChange(j); err != nil {
		return nil, err
	}
	out, err := d.restore(top, j)
	if errors.Is(err, errCrash) {
		return nil, err
	}
	if err != nil {
		return nil, d.giveUp(j, err)
	}
	j.State, j.Undo = changeUndone, &out
	if err := d.saveChange(j); err != nil {
		return nil, err
	}
	for i := range j.Files {
		_ = os.Remove(d.backupPath(j, i))
	}
	d.log.Info("a change of knowledge files was undone", "change", j.ID, "restored", out.Restored, "removed", out.Removed)
	return &out, nil
}

// repairKnowledge ends what a crash left in the middle: a change is taken back, an undo is
// carried on.
func (d *Daemon) repairKnowledge() {
	d.knowledge.mu.Lock()
	defer d.knowledge.mu.Unlock()
	left, _ := filepath.Glob(filepath.Join(d.state, "knowledge-*.zip"))
	for _, f := range left {
		_ = os.Remove(f)
	}
	for _, j := range d.changes() {
		if j.State != changeApplying && j.State != changeUndoing {
			continue
		}
		if _, err := d.undo(j); err != nil {
			d.log.Error("a change of knowledge files was interrupted and could not be taken back completely", "change", j.ID, "folder", j.Folder, "state", j.State, "error", err)
		} else {
			d.log.Warn("a change of knowledge files was interrupted and has been taken back", "change", j.ID, "folder", j.Folder)
		}
	}
	d.pruneChanges()
}

// changes lists the journals, the newest first.
func (d *Daemon) changes() (out []*journal) {
	list, _ := os.ReadDir(d.changesDir())
	for _, e := range list {
		id, err := uuid.Parse(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		j, err := d.loadChange(id)
		if errors.Is(err, fs.ErrNotExist) { // a crash before anything was changed
			_ = os.RemoveAll(d.changeDir(id))
		}
		if err == nil {
			out = append(out, j)
		}
	}
	slices.SortFunc(out, func(a, b *journal) int { return b.At.Compare(a.At) })
	return out
}

func (d *Daemon) pruneChanges() {
	for i, j := range d.changes() {
		if i >= keepChanges && time.Since(j.At) > keepChangeFor && (j.State == changeApplied || j.State == changeUndone || j.State == changeFailed) {
			_ = os.RemoveAll(d.changeDir(j.ID))
		}
	}
}
