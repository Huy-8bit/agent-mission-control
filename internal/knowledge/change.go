package knowledge

import (
	"archive/zip"
	"bytes"
	gocontext "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/google/uuid"
)

const changeName = "change.json"

var hexHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// changeFile is change.json. The content of a write is the file Data of the zip.
type changeFile struct {
	ID      uuid.UUID     `json:"id"`
	Folder  string        `json:"folder"`
	Writes  []packedWrite `json:"writes"`
	Deletes []Delete      `json:"deletes"`
}

type packedWrite struct {
	Path   string  `json:"path"`
	Data   string  `json:"data"`
	Bytes  int64   `json:"bytes"`
	SHA256 string  `json:"sha256"`
	Expect *string `json:"expect"`
}

// Reader gives the content of a write.
func (w *Write) Reader() (io.ReadCloser, error) {
	if w.Open != nil {
		return w.Open()
	}
	return io.NopCloser(bytes.NewReader(w.Data)), nil
}

// Size is the number of bytes of a write.
func (w *Write) Size() int64 {
	if w.Open != nil {
		return w.Bytes
	}
	return int64(len(w.Data))
}

// Hash is the SHA-256 of the content of a write.
func (w *Write) Hash() string {
	if w.Open != nil {
		return w.SHA256
	}
	return Hash(w.Data)
}

// Check looks at everything about a change that needs no disk: paths, names, types, secrets
// and files that are named twice. Contents that must be opened are searched when they are
// packed and unpacked.
func (c *Change) Check() error {
	if err := c.names(); err != nil {
		return err
	}
	for _, w := range c.Writes {
		if d, bad := SecretContent(w.Path, w.Data); bad && w.Open == nil {
			return holdsSecret(w.Path, d)
		}
	}
	return nil
}

func holdsSecret(path, detail string) error {
	return fmt.Errorf("%s is refused: %s (%s)", quote(path), ReasonSecretContent, detail)
}

func (c *Change) names() error {
	if c.ID == uuid.Nil || c.Folder == "" {
		return errors.New("the change has no ID or no folder")
	}
	if len(c.Writes) >= maxEntries {
		return tooMany()
	}
	name := func(p string) error {
		if _, err := CleanPath(p); err != nil {
			return err
		}
		if x := Allowed(p); x != nil {
			return fmt.Errorf("%s is refused: %s", quote(p), x.Reason)
		}
		return nil
	}
	seen := newPathSet()
	for _, w := range c.Writes {
		if err := errors.Join(name(w.Path), seen.add(w.Path)); err != nil {
			return err
		}
		if w.Expect != nil && !hexHash.MatchString(*w.Expect) {
			return fmt.Errorf("%s: the expected hash is not valid", quote(w.Path))
		}
	}
	gone := map[string]bool{}
	for _, d := range c.Deletes {
		if err := name(d.Path); err != nil {
			return err
		}
		if k := PathKey(d.Path); gone[k] || seen.files[k] {
			return fmt.Errorf("the path %s is there twice, or differs only in upper and lower case", quote(d.Path))
		}
		gone[PathKey(d.Path)] = true
		if !hexHash.MatchString(d.Expect) {
			return fmt.Errorf("%s: the expected hash is not valid", quote(d.Path))
		}
	}
	return nil
}

// WriteChange packs a change for the collector: change.json and the data.
func WriteChange(w io.Writer, c Change) error {
	return WriteChangeTo(gocontext.Background(), w, c, nil)
}

// WriteChangeTo is WriteChange for long work.
func WriteChangeTo(ctx gocontext.Context, w io.Writer, c Change, work *Work) error {
	if err := c.names(); err != nil {
		return err
	}
	z := newZip(w)
	f := changeFile{ID: c.ID, Folder: c.Folder, Writes: []packedWrite{}, Deletes: append([]Delete{}, c.Deletes...)}
	for i, x := range c.Writes {
		p := packedWrite{Path: x.Path, Data: fmt.Sprintf("data/%d", i), Expect: x.Expect}
		r, err := x.Reader()
		if err != nil {
			return fmt.Errorf("%s: %w", quote(x.Path), err)
		}
		// The name decides how the content is searched, so a raw copy must have the same type.
		if k, ok := r.(*packedFile); ok && ext(k.doc.Path) != ext(x.Path) {
			r = struct{ io.ReadCloser }{r}
		}
		d, err := add(ctx, z, &zip.FileHeader{Name: p.Data, Method: zip.Deflate}, x.Path, x.Hash(), r, work)
		r.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", quote(x.Path), err)
		}
		if d.Bad {
			return holdsSecret(x.Path, d.Detail)
		}
		p.Bytes, p.SHA256 = d.Bytes, d.SHA256
		f.Writes = append(f.Writes, p)
		work.done(1, 0)
	}
	d, err := z.Create(changeName)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(d).Encode(f); err != nil {
		return err
	}
	return z.Close()
}

// ReadChange is OpenChange for a change in memory. The writes have their contents in Data.
func ReadChange(b []byte) (*Change, error) {
	c, err := OpenChange(gocontext.Background(), bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		return nil, err
	}
	for i := range c.Writes {
		w := &c.Writes[i]
		r, err := w.Open()
		if err != nil {
			return nil, err
		}
		w.Data, err = io.ReadAll(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		w.Open = nil
	}
	return c, nil
}

// OpenChange reads what WriteChange wrote and checks it as if it came from anyone. The
// contents are read from r when somebody opens them, so r must stay as it is.
func OpenChange(ctx gocontext.Context, r io.ReaderAt, size int64, work *Work) (*Change, error) {
	list, err := openZip(r, size)
	if err != nil {
		return nil, err
	}
	files := map[string]entry{}
	for _, e := range list {
		files[e.name] = e
	}
	e, ok := files[changeName]
	if !ok {
		return nil, errors.New("the change has no change.json")
	}
	raw, err := e.read(maxManifest(len(list)))
	if err != nil {
		return nil, err
	}
	var f changeFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, errors.New("change.json is not valid")
	}
	c := &Change{ID: f.ID, Folder: f.Folder, Writes: []Write{}, Deletes: append([]Delete{}, f.Deletes...)}
	delete(files, changeName)
	from := make([]entry, 0, len(f.Writes))
	for _, w := range f.Writes {
		e, ok := files[w.Data]
		if !ok {
			return nil, fmt.Errorf("the content of %s is missing", quote(w.Path))
		}
		delete(files, w.Data)
		from = append(from, e)
		c.Writes = append(c.Writes, Write{Path: w.Path, Expect: w.Expect, Bytes: w.Bytes, SHA256: w.SHA256,
			Open: opener(e.File, Doc{Path: w.Path, Bytes: w.Bytes, SHA256: w.SHA256})})
	}
	if len(files) > 0 {
		return nil, errors.New("the change has files that it does not name")
	}
	if err := c.names(); err != nil {
		return nil, err
	}
	err = Each(ctx, len(from), func(i int) int64 { return int64(from[i].UncompressedSize64) }, func(ctx gocontext.Context, i int) error {
		w := c.Writes[i]
		x, err := from[i].inspect(ctx, w.Path, w.SHA256, work)
		switch {
		case err != nil:
			return fmt.Errorf("%s: %w", quote(w.Path), err)
		case x.Bad:
			return holdsSecret(w.Path, x.Detail)
		case x.Bytes != w.Bytes || x.SHA256 != w.SHA256:
			return fmt.Errorf("the content of %s is not the one that was sent", quote(w.Path))
		}
		work.done(1, 0)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}
