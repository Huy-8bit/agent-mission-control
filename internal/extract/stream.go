package extract

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"missioncontrol/internal/disk"
)

// maxRatio is how much larger than the file its content may be. A document rarely comes
// near it; a file that is made to do harm does. A variable for tests.
var maxRatio int64 = 200

func openAt(ctx context.Context, f io.ReaderAt, size int64, w io.Writer) (*reader, error) {
	z, err := zip.NewReader(f, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	r := newReader(z)
	r.ctx, r.to, r.left = ctx, w, max(maxEntry, size*maxRatio)
	return r, nil
}

// OfficeTo writes the whole text of a DOCX, XLSX or PPTX file, the same that Office returns
// but without its limit. It holds only a small part in memory. After an error the text is
// not complete. The error is ErrFormat if the file is no such document.
func OfficeTo(ctx context.Context, f io.ReaderAt, size int64, w io.Writer) error {
	r, err := openAt(ctx, f, size, &trimmed{w: w})
	if err != nil {
		return err
	}
	return r.main()
}

// OfficeRestTo writes the text that OfficeTo leaves out: deleted text, fields, descriptions,
// formulas, sheets that are not listed, comments, headers, footers, notes, properties and the
// targets of links. all is false if something is there that could not be
// read as text, such as a picture or an embedded file.
func OfficeRestTo(ctx context.Context, f io.ReaderAt, size int64, w io.Writer) (all bool, err error) {
	r, err := openAt(ctx, f, size, &trimmed{w: w})
	if err != nil {
		return false, err
	}
	r.left *= maxViews // some parts are read more than once
	return r.rest()
}

// trimmed leaves out the white space at the beginning and at the end.
type trimmed struct {
	w     io.Writer
	begun bool
	held  strings.Builder // white space that is the end, unless more comes
}

func (t *trimmed) Write(p []byte) (int, error) { return t.WriteString(string(p)) }

func (t *trimmed) WriteString(s string) (int, error) {
	n := len(s)
	if !t.begun {
		if s = strings.TrimLeftFunc(s, unicode.IsSpace); s == "" {
			return n, nil
		}
		t.begun = true
	}
	body := strings.TrimRightFunc(s, unicode.IsSpace)
	if t.held.Len() > 0 && (body != "" || t.held.Len() > 1<<20) {
		if _, err := io.WriteString(t.w, t.held.String()); err != nil {
			return 0, err
		}
		t.held.Reset()
	}
	if body != "" {
		if _, err := io.WriteString(t.w, body); err != nil {
			return 0, err
		}
	}
	t.held.WriteString(s[len(body):])
	return n, nil
}

// memTexts is how much of the texts of a workbook stays in memory. The rest lies in a file
// that nobody else can open.
var memTexts = 64 << 20

// texts are the shared strings of a workbook.
type texts struct {
	ends []int64
	mem  []byte
	base int64 // where mem begins
	file *disk.Temp
}

func (t *texts) add(s string) error {
	t.mem = append(t.mem, s...)
	t.ends = append(t.ends, t.base+int64(len(t.mem)))
	if len(t.mem) < memTexts {
		return nil
	}
	if t.file == nil {
		f, err := disk.CreateTemp()
		if err != nil {
			return errors.Join(ErrDisk, err)
		}
		t.file = f
	}
	if _, err := t.file.Write(t.mem); err != nil {
		return errors.Join(ErrDisk, err)
	}
	t.base, t.mem = t.base+int64(len(t.mem)), t.mem[:0]
	return nil
}

func (t *texts) at(i int) (string, error) {
	from := int64(0)
	if i > 0 {
		from = t.ends[i-1]
	}
	if from >= t.base {
		return string(t.mem[from-t.base : t.ends[i]-t.base]), nil
	}
	b := make([]byte, t.ends[i]-from)
	if _, err := t.file.ReadAt(b, from); err != nil {
		return "", errors.Join(ErrDisk, err)
	}
	return string(b), nil
}

func (t *texts) close() {
	if t.file != nil {
		t.file.Close()
	}
}
