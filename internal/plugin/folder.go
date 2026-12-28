package plugin

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

var errMoved = errors.New("the folder changed while it was read; try again")

// ErrChanged says that the files of an installed plugin are not the expected ones.
var ErrChanged = errors.New("the files of the plugin changed on the disk")

// ReadFolder reads and checks a plugin in a folder. It follows no link. The error is for a
// folder that cannot be read; every problem of the plugin is an issue.
func ReadFolder(dir string) (*Bundle, error) {
	c := newCollector()
	if err := c.folder(dir, true); err != nil {
		return nil, err
	}
	return c.finish(true), nil
}

// Verify reads an installed plugin again and returns its manifest, made from the same bytes
// as the digest. Here nothing is ignored: any other file, link or change is ErrChanged.
func Verify(dir, digest string) (*Manifest, error) {
	c := newCollector()
	if err := c.folder(dir, false); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errMoved) {
			return nil, fmt.Errorf("%w: %v", ErrChanged, err)
		}
		return nil, err
	}
	b := c.finish(false)
	if len(b.Issues) > 0 {
		return nil, fmt.Errorf("%w: %v", ErrChanged, b.Issues[0])
	}
	if digest == "" || b.Digest != digest {
		return nil, ErrChanged
	}
	return b.Manifest, nil
}

func (c *collector) folder(dir string, ignore bool) error {
	top, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if top.Mode()&fs.ModeSymlink != 0 {
		c.issue(Link, "", "The chosen folder is a link. Choose the folder itself.")
		return nil
	}
	if !top.IsDir() {
		return fmt.Errorf("%s is no folder", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if now, err := root.Stat("."); err != nil || !os.SameFile(top, now) {
		return errMoved
	}
	type found struct {
		rel  string
		info fs.FileInfo
	}
	var list []found
	entries, dirs := 0, []found{{".", top}}
	for len(dirs) > 0 && !c.tooMany {
		d := dirs[0]
		dirs = dirs[1:]
		// The root keeps every path inside. Comparing the file afterwards also finds a link
		// that somebody put there between the two calls.
		f, now, err := open(root, d.rel, d.info)
		if err != nil {
			return err
		}
		if !now.IsDir() {
			f.Close()
			return errMoved
		}
		for !c.tooMany {
			names, err := f.ReadDir(256)
			for _, e := range names {
				rel := path.Join(d.rel, e.Name())
				if entries++; entries > maxEntries {
					c.many()
					break
				}
				if !c.clean(rel) || ignore && c.skip(rel) {
					continue
				}
				info, err := root.Lstat(rel)
				if err != nil {
					f.Close()
					return gone(err)
				}
				switch {
				case info.IsDir():
					if c.add(rel, false) {
						dirs = append(dirs, found{rel, info})
					}
				case !info.Mode().IsRegular():
					c.issue(Link, rel, "This is a link or another special file. Put the file itself into the plugin.")
				case c.add(rel, true):
					c.size(info.Size())
					if list = append(list, found{rel, info}); len(list) > MaxFiles {
						c.many()
					}
				}
			}
			if err != nil {
				if err == io.EOF {
					break
				}
				f.Close()
				return err
			}
		}
		f.Close()
	}
	if c.tooMany || c.total > MaxTotal {
		return nil
	}
	for _, x := range list {
		f, now, err := open(root, x.rel, x.info)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(f, x.info.Size()+1))
		f.Close()
		if err != nil {
			return err
		}
		if int64(len(b)) != x.info.Size() {
			return errMoved
		}
		c.files = append(c.files, File{Path: x.rel, Exec: now.Mode().Perm()&0o111 != 0, Data: b})
	}
	return nil
}

func gone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return errMoved
	}
	return err
}

// open opens what was seen before, and nothing that took its place. It does not wait for
// the other end of a pipe.
func open(root *os.Root, rel string, seen fs.FileInfo) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, gone(err)
	}
	now, err := f.Stat()
	if err == nil && (!os.SameFile(seen, now) || now.Mode().Type() != seen.Mode().Type()) {
		err = errMoved
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, now, nil
}

// Unpack writes a checked plugin to target, read-only. The files are complete before the
// folder gets its name, and what was there before comes back if that fails. The parent has
// to exist and to belong to Mission Control alone.
func (b *Bundle) Unpack(target string) (err error) {
	if !b.OK() {
		return errors.New("a plugin with issues is not unpacked")
	}
	parent, name := filepath.Split(filepath.Clean(target))
	tmp, err := os.MkdirTemp(parent, "."+name+".new-") // 0700
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = Remove(tmp)
		}
	}()
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	defer root.Close()
	dirs := map[string]bool{}
	for _, f := range b.Files {
		for d := path.Dir(f.Path); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
		if err := root.MkdirAll(path.Dir(f.Path), 0o700); err != nil {
			return err
		}
		if err := write(root, f); err != nil {
			return err
		}
	}
	for _, d := range slices.Backward(sortedKeys(dirs)) { // the inner ones first
		if err := root.Chmod(d, 0o500); err != nil {
			return err
		}
	}
	if err := root.Chmod(".", 0o500); err != nil {
		return err
	}
	if _, err := Verify(tmp, b.Digest); err != nil {
		return fmt.Errorf("the plugin could not be written: %w", err)
	}
	old := ""
	if _, err := os.Lstat(target); err == nil {
		old = strings.Replace(tmp, ".new-", ".old-", 1)
		if err := os.Rename(target, old); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		if old != "" {
			err = errors.Join(err, os.Rename(old, target))
		}
		return err
	}
	if old != "" {
		_ = Remove(old) // the new version is there; what is left over does no harm
	}
	return nil
}

func write(root *os.Root, f File) error {
	mode := fs.FileMode(0o400)
	if f.Exec {
		mode = 0o500
	}
	w, err := root.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = w.Write(f.Data)
	if err == nil {
		err = w.Chmod(mode)
	}
	if err == nil {
		err = w.Sync()
	}
	return errors.Join(err, w.Close())
}

// Remove deletes an unpacked plugin, whose folders are read-only. It follows no link, and
// a folder that is not there is no error.
func Remove(dir string) error {
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			// Called before the folder is read, and again with the error of reading it.
			if e := os.Chmod(p, 0o700); e != nil {
				return e
			}
		}
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.RemoveAll(dir)
}
