package knowindex

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	defaultLines = 400
	maxChars     = 40_000 // of one answer
	defaultFiles = 100
	maxFiles     = 500
	fileHeads    = 10 // headings of each file in the list of many
)

// ReadQuery asks for a part of a file.
type ReadQuery struct {
	Path       string
	FromLine   int64 // from 1; 0 means 1
	FromOffset int64 // bytes from the start of that line, to go on inside a very long one
	Lines      int64 // 0 means 400
	Chars      int   // the most characters of the answer: up to 40,000, which is also what 0 means
}

// ReadResult has whole lines, unless one line alone is too long: then NextOffset says where
// in the line NextLine to go on. Without NextLine the end of the file is reached.
type ReadResult struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"` // of the file
	Text       string `json:"text"`
	FromLine   int64  `json:"from_line"`
	FromOffset int64  `json:"from_offset,omitempty"`
	NextLine   int64  `json:"next_line,omitempty"`
	NextOffset int64  `json:"next_offset,omitempty"`
	TotalLines int64  `json:"total_lines"`
}

// Read returns a part of a file, by its lines. With an error the result has at most the size.
func (x *Index) Read(ctx context.Context, sources []Source, q ReadQuery) (*ReadResult, error) {
	if q.Path == "" {
		return nil, ErrOutside
	}
	c, err := x.scope(ctx, sources, q.Path)
	if err != nil {
		return nil, err
	}
	defer c.close()
	if !c.file {
		return nil, ErrNotSearchable // a folder
	}
	f := c.refs[0]
	if err := f.e.why(); err != nil {
		return &ReadResult{Path: f.s.abs(f.e.Rel), Size: f.e.Size}, err
	}
	out := &ReadResult{Path: f.s.abs(f.e.Rel), Size: f.e.Size, FromLine: max(1, q.FromLine), FromOffset: max(0, q.FromOffset), TotalLines: f.e.Lines}
	if q.Lines <= 0 {
		q.Lines = defaultLines
	}
	if q.Chars <= 0 || q.Chars > maxChars {
		q.Chars = maxChars
	}
	if f.e.Lines == 0 && out.FromLine == 1 && out.FromOffset == 0 {
		return out, nil
	}
	err = x.withText(f.s, f.e, func(in io.ReaderAt, size int64) error {
		at, err := f.e.lineStart(in, out.FromLine)
		if err != nil {
			return err
		}
		if out.FromOffset > 0 {
			if at, err = f.e.inLine(ctx, in, out.FromLine, at, at+out.FromOffset); err != nil {
				return err
			}
		}
		b := make([]byte, min(size-at, int64(q.Chars+1)*utf8.UTFMax))
		if err := readAt(in, b, at); err != nil {
			return err
		}
		n, lines, whole := cut(b, q.Lines, q.Chars)
		if whole == 0 && int64(n) < size-at { // one line is too much
			out.NextLine, out.NextOffset = out.FromLine, out.FromOffset+int64(n)
		} else if at+int64(n) < size {
			out.NextLine = out.FromLine + lines
		}
		out.Text = x.cfg.Hide(oneText(bytes.TrimSuffix(b[:n], []byte("\n"))))
		return nil
	})
	if err != nil {
		return nil, outward(err)
	}
	return out, nil
}

// outward gives errors from the disk a text without paths of the machine.
func outward(err error) error {
	switch {
	case errors.Is(err, errStale):
		return ErrNotReady
	case errors.Is(err, errSkipped), errors.Is(err, fs.ErrNotExist):
		return ErrNotFound
	}
	return err
}

// cut returns how many bytes of b are whole lines within the limits, and how many lines. If
// not even one line fits, it returns the part that does, and whole is 0.
func cut(b []byte, most int64, room int) (n int, lines int64, whole int) {
	chars := 0
	i := 0
	for i < len(b) && chars < room {
		_, size := utf8.DecodeRune(b[i:])
		i += size
		chars++
		if b[i-1] == '\n' {
			n, whole = i, i
			if lines++; lines == most {
				return n, lines, whole
			}
		}
	}
	if whole == 0 || i == len(b) && chars < room { // the last line has no end
		return i, lines + 1, whole
	}
	return n, lines, whole
}

// inLine checks that to is in the line that begins at start, and moves it to the beginning
// of a character.
func (e *entry) inLine(ctx context.Context, in io.ReaderAt, line, start, to int64) (int64, error) {
	if to < start || to >= e.textSize() {
		return 0, ErrRange
	}
	from := start
	if c := e.before(func(c check) bool { return c.Off <= to }); c.Off > start {
		if c.Line != line {
			return 0, ErrRange
		}
		from = c.Off
	}
	if to-from > 4*checkEvery {
		return 0, errStale
	}
	b := make([]byte, to-from+1)
	if err := readAt(in, b, from); err != nil {
		return 0, err
	}
	if bytes.IndexByte(b[:len(b)-1], '\n') >= 0 {
		return 0, ErrRange
	}
	for i := len(b) - 1; i > 0 && i > len(b)-utf8.UTFMax && !utf8.RuneStart(b[i]); i-- {
		to--
	}
	return to, ctx.Err()
}

// TocHeading is a heading of a document.
type TocHeading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int64  `json:"line"`
}

// TocFile is a document. Headings are the first ones; if there are more than that, ask for the
// table of contents of the file itself.
type TocFile struct {
	Path          string       `json:"path"`
	Title         string       `json:"title,omitempty"`
	Size          int64        `json:"size"`
	Lines         int64        `json:"lines,omitempty"`
	Searchable    bool         `json:"searchable"`
	Headings      []TocHeading `json:"headings,omitempty"`
	HeadingsTotal int64        `json:"headings_total,omitempty"`
}

// TocResult is a page of a table of contents. Next, Complete and Skipped are as in SearchResult.
type TocResult struct {
	Files       []TocFile `json:"files"`
	Complete    bool      `json:"complete"`
	Indexing    Indexing  `json:"indexing"`
	Skipped     int       `json:"skipped"`
	Unavailable []string  `json:"unavailable,omitempty"`
	Next        string    `json:"next,omitempty"`
}

type tocCursor struct {
	ID   string   `json:"q"`
	At   place    `json:"p"`
	Gap  bool     `json:"i,omitempty"`
	Head int      `json:"h,omitempty"` // of the headings in the catalogue
	Rest *outline `json:"o,omitempty"` // or of the others
}

// Toc lists the files below path with their first headings, or all headings if path is one
// file. limit counts files or headings: 1 to 500, 0 means 100. A page can be shorter, because
// it has at most about 40,000 characters.
func (x *Index) Toc(ctx context.Context, sources []Source, path, cursor string, limit int) (*TocResult, error) {
	end := time.Now().Add(x.budget)
	if limit <= 0 {
		limit = defaultFiles
	}
	limit = min(limit, maxFiles)
	c, err := x.scope(ctx, sources, path)
	if err != nil {
		return nil, err
	}
	defer c.close()
	cur := tocCursor{ID: c.identity("toc", path, ""), Gap: !c.walked}
	at, same := 0, true
	if cursor != "" {
		id := cur.ID
		if err := decodeCursor(cursor, &cur); err != nil {
			return nil, err
		}
		if cur.ID != id || cur.Head < 0 {
			return nil, ErrCursor
		}
		if at, same, err = c.seek(cur.At); err != nil {
			return nil, err
		}
	}
	out := &TocResult{Files: []TocFile{}, Indexing: c.indexing, Skipped: c.skipped, Unavailable: c.unavailable}
	if c.file {
		if !same {
			cur.Head, cur.Rest = 0, nil
		}
		if err := x.tocFile(ctx, c.refs[0], &cur, out, limit, end); err != nil {
			return nil, outward(err)
		}
		out.Complete = out.Next == ""
		return out, nil
	}
	chars := 0
	for ; at < len(c.refs); at++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := c.refs[at]
		if len(out.Files) > 0 && (len(out.Files) == limit || chars > maxChars || !time.Now().Before(end)) {
			cur.At = placeOf(r)
			out.Next = encodeCursor(cur)
			break
		}
		if x.skipped(r.s, r.e.Rel, false) {
			continue
		}
		st, err := r.s.root.Lstat(r.e.Rel)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || r.e.Verdict == pending || !r.e.same(st) {
			cur.Gap = true
			continue
		}
		f := x.tocEntry(r)
		for _, h := range r.e.Heads[:min(len(r.e.Heads), fileHeads)] {
			f.Headings = append(f.Headings, x.tocHeading(h))
			chars += len(h.Text) + 40
		}
		chars += len(f.Path) + len(f.Title) + 80
		out.Files = append(out.Files, f)
	}
	out.Complete = out.Next == "" && !cur.Gap && len(c.unavailable) == 0
	return out, nil
}

func (x *Index) tocEntry(r ref) TocFile {
	e := r.e
	f := TocFile{Path: r.s.abs(e.Rel), Size: e.Size, Lines: e.Lines, Searchable: e.readable(), HeadingsTotal: e.HeadsAll}
	if e.Title != "" {
		f.Title = x.cfg.Hide(e.Title)
	}
	return f
}

func (x *Index) tocHeading(h heading) TocHeading {
	return TocHeading{h.Level, x.cfg.Hide(h.Text), h.Line}
}

func (x *Index) tocFile(ctx context.Context, r ref, cur *tocCursor, out *TocResult, limit int, end time.Time) error {
	e := r.e
	if err := e.why(); err != nil && !errors.Is(err, ErrNotSearchable) {
		return err
	}
	if x.skipped(r.s, e.Rel, false) {
		return errSkipped
	}
	f := x.tocEntry(r)
	next := func() {
		cur.At = placeOf(r)
		out.Next = encodeCursor(*cur)
	}
	if !e.HasText {
		out.Files = append(out.Files, f)
		return nil
	}
	chars := 0
	err := x.withText(r.s, e, func(in io.ReaderAt, size int64) error {
		add := func(h heading) bool {
			if len(f.Headings) == limit || chars > maxChars {
				return false
			}
			f.Headings = append(f.Headings, x.tocHeading(h))
			chars += len(h.Text) + 40
			return true
		}
		if cur.Rest == nil {
			for _, h := range e.Heads[min(cur.Head, len(e.Heads)):] {
				if !add(h) {
					next()
					return nil
				}
				cur.Head++
			}
			if e.Rest == nil {
				return nil
			}
			cur.Rest = e.Rest
		}
		from := *cur.Rest
		if from.Off < 0 || from.Off > size || from.Line < 1 {
			return ErrCursor
		}
		began, n := from.Off, 0
		var state outline
		err := e.headings(in, from, func(o outline) error {
			state = o
			if n++; n%1024 == 0 && o.Off > began {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !time.Now().Before(end) {
					return errStop
				}
			}
			return nil
		}, func(h heading) error {
			if !add(h) {
				state = outline{Off: h.Off, Line: h.Line, Marks: state.Marks}
				return errStop
			}
			return nil
		})
		if errors.Is(err, errStop) {
			cur.Rest = &state
			next()
			return nil
		}
		return err
	})
	out.Files = slices.Insert(out.Files, 0, f)
	return err
}
