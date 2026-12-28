package knowledge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// fit cuts the list of what was left out to what a reader takes, and returns its size.
func (m *Manifest) fit() (size int64, err error) {
	for i, x := range m.Excluded {
		b, err := json.Marshal(x)
		if err != nil {
			return 0, err
		}
		if i >= maxRows || size+int64(len(b))+1 > maxRowBytes {
			m.ExcludedMore += len(m.Excluded) - i
			m.Excluded = m.Excluded[:i:i]
			break
		}
		size += int64(len(b)) + 1
	}
	return size, nil
}

// write puts the manifest of a zip with so many files into w. It fails if nobody could read it.
func (m Manifest) write(w io.Writer, files int) error {
	rows, err := m.fit()
	if err != nil {
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if int64(len(b))-rows > maxManifest(files) {
		return fmt.Errorf("the descriptions of the sources are too large for one package: %d MB", (int64(len(b))-rows)>>20)
	}
	_, err = w.Write(b)
	return err
}

var errQuota = errors.New("the manifest is too large")

// quota gives a little at a time, so that a decoder does not get much more than it needs.
type quota struct {
	r    io.Reader
	left int64
	err  error // of r
}

func (q *quota) Read(p []byte) (int, error) {
	if q.left <= 0 {
		return 0, errQuota
	}
	n, err := q.r.Read(p[:min(int64(len(p)), q.left, 32<<10)])
	q.left -= int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		q.err = err
	}
	return n, err
}

// parseManifest returns nil if the file is no manifest of a package. The list of what was left
// out is read row by row, because its length has nothing to do with the number of files.
func parseManifest(e entry, files int) (*Manifest, error) {
	in, err := e.unpack()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	q := &quota{r: in, left: maxManifest(files)}
	m, ours, err := decodeManifest(q)
	switch {
	case q.err != nil:
		return nil, q.err
	case ours && errors.Is(err, errQuota):
		return nil, fmt.Errorf("the zip was refused: %s is too large", quote(e.name))
	case err != nil && ours:
		return nil, errors.New("the zip was refused: its manifest is not valid")
	case err != nil:
		return nil, nil
	case m.Format != Format:
		return nil, fmt.Errorf("the zip was refused: its format %s is not known", quote(m.Format))
	case m.Version > Version:
		return nil, fmt.Errorf("the package has version %d; this program knows only version %d and older. Update Mission Control first", m.Version, Version)
	case m.Version < 1:
		return nil, errors.New("the zip was refused: its manifest is not valid")
	}
	return m, nil
}

// decodeManifest says also whether the file names a format, as only a package does.
func decodeManifest(q *quota) (m *Manifest, ours bool, err error) {
	d := json.NewDecoder(q)
	want := func(c json.Delim) error {
		t, err := d.Token()
		if err == nil && t != c {
			err = errors.New("another kind of value was expected")
		}
		return err
	}
	if err := want('{'); err != nil {
		return nil, false, err
	}
	m = &Manifest{Excluded: []Excluded{}}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, ours, err
		}
		name, _ := key.(string)
		switch strings.ToLower(name) {
		case "format":
			var f *string
			if err = d.Decode(&f); err == nil && f != nil {
				m.Format, ours = *f, true
			}
		case "version":
			err = d.Decode(&m.Version)
		case "exported_at":
			err = d.Decode(&m.ExportedAt)
		case "workspace":
			err = d.Decode(&m.Workspace)
		case "sources":
			m.Sources = nil
			err = d.Decode(&m.Sources)
		case "excluded_more":
			err = d.Decode(&m.ExcludedMore)
		case "excluded":
			err = decodeRows(d, q, m)
		default:
			var rest json.RawMessage
			err = d.Decode(&rest)
		}
		if err != nil {
			return nil, ours, err
		}
	}
	if err := want('}'); err != nil {
		return nil, ours, err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) { // this reads to the end, where the checksum is
		return nil, ours, errors.Join(err, errors.New("something follows the manifest"))
	}
	if !ours {
		return nil, false, errors.New("the format is missing")
	}
	m.ExcludedMore = max(0, m.ExcludedMore)
	return m, true, nil
}

func decodeRows(d *json.Decoder, q *quota, m *Manifest) error {
	t, err := d.Token()
	if err != nil || t == nil { // null
		return err
	}
	if t != json.Delim('[') {
		return errors.New("a list was expected")
	}
	m.Excluded = []Excluded{}
	from := d.InputOffset()
	q.left += maxRowBytes
	for d.More() {
		if len(m.Excluded) >= maxRows {
			return errQuota
		}
		var x Excluded
		if err := d.Decode(&x); err != nil {
			return err
		}
		m.Excluded = append(m.Excluded, x)
	}
	if _, err := d.Token(); err != nil {
		return err
	}
	q.left -= max(0, maxRowBytes-(d.InputOffset()-from)) // what they did not need
	return nil
}
