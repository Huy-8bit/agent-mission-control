// Package extract reads the text of Office documents. It opens files from outside, so it
// limits what it reads and never writes a file of the archive to disk.
package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
)

const maxFiles = 20_000

// Variables, so that tests need no large files.
var (
	MaxText        = 2 << 20   // of the result
	maxEntry int64 = 100 << 20 // unpacked size that is read
)

// Kind returns "docx", "xlsx", "pptx" or "".
func Kind(file string) string {
	z, err := zip.OpenReader(file)
	if err != nil {
		return ""
	}
	defer z.Close()
	return kindOf(&z.Reader)
}

func kindOf(z *zip.Reader) string {
	kind := ""
	for _, f := range z.File {
		switch f.Name {
		case "word/document.xml":
			return "docx"
		case "xl/workbook.xml":
			kind = "xlsx"
		case "ppt/presentation.xml":
			if kind == "" {
				kind = "pptx"
			}
		}
	}
	return kind
}

type reader struct {
	ctx    context.Context
	z      *zip.Reader
	index  map[string]*zip.File
	left   int64 // unpacked bytes that may still be read
	piece  int64 // of these, for one piece of XML, which is held in memory
	out    strings.Builder
	to     io.Writer // instead of out, and then without a limit
	full   bool      // no more text is wanted
	missed bool      // something is there that nobody can search
	err    error     // why
}

func newReader(z *zip.Reader) *reader {
	r := &reader{ctx: context.Background(), z: z, index: make(map[string]*zip.File, len(z.File)), left: maxEntry}
	for _, f := range z.File {
		if r.index[f.Name] == nil {
			r.index[f.Name] = f
		}
	}
	return r
}

func (r *reader) write(s string) {
	switch {
	case r.full || s == "":
	case r.to != nil:
		_, err := io.WriteString(r.to, s)
		r.fail(err)
	case r.out.Len()+len(s) > MaxText:
		r.full = true
	default:
		r.out.WriteString(s)
	}
}

func (r *reader) fail(err error) {
	if err != nil && !r.full {
		r.full, r.err = true, err
	}
}

// ErrDisk says that the texts of a workbook could not be put aside.
var ErrDisk = errors.New("the texts of the workbook cannot be kept")

// ErrLarge says that only a part of the document was read, because reading on could take
// all memory or never end.
var ErrLarge = errors.New("the document is too large when it is unpacked")

// maxPiece bounds what is in memory at one time: a text, a row or an attribute.
const (
	maxPiece = 32 << 20
	maxDepth = 10_000 // elements in elements
)

type limited struct {
	in io.Reader
	r  *reader
}

func (l limited) Read(p []byte) (int, error) {
	most := min(l.r.left, l.r.piece)
	if err := l.r.ctx.Err(); err != nil {
		l.r.fail(err)
		return 0, err
	} else if most <= 0 {
		l.r.fail(ErrLarge)
		return 0, ErrLarge
	}
	n, err := l.in.Read(p[:min(int64(len(p)), most)])
	if err != nil && !errors.Is(err, io.EOF) {
		l.r.fail(err)
	}
	l.r.left -= int64(n)
	l.r.piece -= int64(n)
	return n, err
}

// tokens calls f for the elements and the text of one part, until f returns false.
func (r *reader) tokens(name string, f func(xml.Token) bool) error {
	e := r.index[name]
	if e == nil {
		return fmt.Errorf("the part %s is missing", name)
	}
	in, err := e.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	d, depth := xml.NewDecoder(limited{in, r}), 0
	for {
		r.piece = maxPiece
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch t.(type) {
		case xml.StartElement:
			if depth++; depth > maxDepth {
				r.fail(ErrLarge)
				return ErrLarge
			}
		case xml.EndElement:
			depth--
		}
		if !f(t) || r.full {
			return r.err
		}
	}
}

// Office returns the text of a DOCX, XLSX or PPTX file, and whether it was shortened.
func Office(file string) (text string, cut bool, err error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return "", false, err
	}
	defer z.Close()
	return office(&z.Reader)
}

// OfficeBytes is Office for a file in memory.
func OfficeBytes(b []byte) (text string, cut bool, err error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return "", false, err
	}
	return office(z)
}

// ErrFormat says that a file is no document of these kinds, so nothing of it was read.
var ErrFormat = errors.New("the format is not known")

func office(z *zip.Reader) (text string, cut bool, err error) {
	if len(z.File) > maxFiles {
		return "", false, errors.New("the document has too many parts")
	}
	r := newReader(z)
	if err := r.main(); err != nil {
		return "", false, err
	}
	return strings.TrimSpace(r.out.String()), r.full, nil
}

func (r *reader) main() (err error) {
	switch kindOf(r.z) {
	case "docx":
		_, err = r.flow("word/document.xml", shown)
	case "pptx":
		slides := r.parts("ppt/slides/slide")
		for i, p := range slides {
			r.write(fmt.Sprintf("\n## Slide %d\n\n", i+1))
			if _, err = r.flow(p, shown); err != nil {
				break
			}
		}
	case "xlsx":
		err = r.sheets()
	default:
		err = ErrFormat
	}
	return err
}

// parts lists numbered parts in the order of their numbers.
func (r *reader) parts(prefix string) []string {
	number := func(n string) int {
		i, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(n, prefix), ".xml"))
		if err != nil {
			return -1
		}
		return i
	}
	var out []string
	for _, f := range r.z.File {
		if strings.HasPrefix(f.Name, prefix) && number(f.Name) >= 0 {
			out = append(out, f.Name)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return number(a) - number(b) })
	return out
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func (r *reader) sheets() error {
	shared := &texts{}
	defer shared.close()
	if err := r.shared(shared); err != nil {
		return err
	}
	list, err := r.listed()
	if err != nil {
		return err
	}
	for _, s := range list {
		if r.index[s.part] == nil {
			continue // a chart sheet, for example
		}
		r.write("\n## " + s.name + "\n\n")
		if err := r.cells(s.part, shared); err != nil {
			return err
		}
	}
	return nil
}

// shared keeps the texts that the cells of all sheets name by a number.
func (r *reader) shared(to *texts) error {
	if r.index["xl/sharedStrings.xml"] == nil {
		return nil
	}
	var b strings.Builder
	text := false
	return r.tokens("xl/sharedStrings.xml", func(t xml.Token) bool {
		switch t := t.(type) {
		case xml.StartElement:
			text = t.Name.Local == "t"
			if t.Name.Local == "si" {
				b.Reset()
			}
		case xml.EndElement:
			text = false
			if t.Name.Local == "si" {
				if err := to.add(b.String()); err != nil {
					r.fail(err)
					return false
				}
			}
		case xml.CharData:
			if text && b.Len() < maxPiece {
				b.Write(t)
			} else if text {
				r.fail(ErrLarge)
			}
		}
		return true
	})
}

type sheet struct{ name, part string }

// listed are the sheets of a workbook, hidden ones too, in their order.
func (r *reader) listed() (list []sheet, err error) {
	target := map[string]string{}
	if err := r.tokens("xl/_rels/workbook.xml.rels", func(t xml.Token) bool {
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "Relationship" {
			target[attr(e, "Id")] = attr(e, "Target")
		}
		return true
	}); err != nil {
		return nil, err
	}
	err = r.tokens("xl/workbook.xml", func(t xml.Token) bool {
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "sheet" {
			id := ""
			for _, a := range e.Attr {
				if a.Name.Local == "id" && a.Name.Space != "" {
					id = a.Value
				}
			}
			p := target[id]
			if !strings.HasPrefix(p, "/") {
				p = path.Join("xl", p)
			}
			list = append(list, sheet{attr(e, "name"), strings.TrimPrefix(p, "/")})
		}
		return true
	})
	return list, err
}

func (r *reader) cells(part string, shared *texts) error {
	var kind, value string
	var row []string
	size := 0
	read := false
	return r.tokens(part, func(t xml.Token) bool {
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row, size = row[:0], 0
			case "c":
				kind, value = attr(t, "t"), ""
				for col := column(attr(t, "r")); len(row) < col && col <= 1000; {
					row = append(row, "") // an empty cell is not in the file
				}
			case "v", "t":
				read = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				read = false
			case "c":
				if i, err := strconv.Atoi(value); kind == "s" && err == nil && i >= 0 && i < len(shared.ends) {
					var err error
					if value, err = shared.at(i); err != nil {
						r.fail(err)
						return false
					}
				}
				if size += len(value) + 16; size > maxPiece {
					r.fail(ErrLarge)
					return false
				}
				row = append(row, strings.Join(strings.Fields(value), " "))
			case "row":
				if line := strings.TrimRight(strings.Join(row, "\t"), "\t"); line != "" {
					r.write(line + "\n")
				}
			}
		case xml.CharData:
			if read && len(value) > maxPiece {
				r.fail(ErrLarge)
			} else if read {
				value += string(t)
			}
		}
		return true
	})
}

// column turns "C7" into 2.
func column(ref string) int {
	n := 0
	for _, c := range ref {
		if c < 'A' || c > 'Z' {
			break
		}
		n = n*26 + int(c-'A') + 1
	}
	return n - 1
}
