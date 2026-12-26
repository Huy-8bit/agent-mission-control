// Package extract reads the text of Office documents. It opens files from outside, so it
// limits what it reads and never writes a file of the archive to disk.
package extract

import (
	"archive/zip"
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
	for name, kind := range map[string]string{"word/document.xml": "docx", "xl/workbook.xml": "xlsx", "ppt/presentation.xml": "pptx"} {
		if find(&z.Reader, name) != nil {
			return kind
		}
	}
	return ""
}

func find(z *zip.Reader, name string) *zip.File {
	for _, f := range z.File {
		if f.Name == name {
			return f
		}
	}
	return nil
}

type reader struct {
	z    *zip.Reader
	left int64 // unpacked bytes that may still be read
	out  strings.Builder
	full bool
}

func (r *reader) write(s string) {
	if r.out.Len()+len(s) > MaxText {
		r.full = true
		return
	}
	if !r.full {
		r.out.WriteString(s)
	}
}

var errLarge = errors.New("the document is too large when it is unpacked")

type limited struct {
	r    io.Reader
	left *int64
}

func (l limited) Read(p []byte) (int, error) {
	if *l.left <= 0 {
		return 0, errLarge
	}
	n, err := l.r.Read(p[:min(int64(len(p)), *l.left)])
	*l.left -= int64(n)
	return n, err
}

// tokens calls f for the elements and the text of one part, until f returns false.
func (r *reader) tokens(name string, f func(xml.Token) bool) error {
	e := find(r.z, name)
	if e == nil {
		return fmt.Errorf("the part %s is missing", name)
	}
	in, err := e.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	d := xml.NewDecoder(limited{in, &r.left})
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if !f(t) || r.full {
			return nil
		}
	}
}

// Office returns the text of a DOCX, XLSX or PPTX file, and whether it was shortened.
func Office(file string) (text string, cut bool, err error) {
	kind := Kind(file)
	z, err := zip.OpenReader(file)
	if err != nil {
		return "", false, err
	}
	defer z.Close()
	if len(z.File) > maxFiles {
		return "", false, errors.New("the document has too many parts")
	}
	r := &reader{z: &z.Reader, left: maxEntry}
	switch kind {
	case "docx":
		err = r.paragraphs("word/document.xml")
	case "pptx":
		slides := r.parts("ppt/slides/slide")
		for i, p := range slides {
			r.write(fmt.Sprintf("\n## Slide %d\n\n", i+1))
			if err = r.paragraphs(p); err != nil {
				break
			}
		}
	case "xlsx":
		err = r.sheets()
	default:
		err = errors.New("the format is not known")
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(r.out.String()), r.full, nil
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

// paragraphs works for Word and PowerPoint: both have p, t, tab, br and tables of tr and tc.
func (r *reader) paragraphs(name string) error {
	text, cells := false, 0
	return r.tokens(name, func(t xml.Token) bool {
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				text = true
			case "tab":
				r.write("\t")
			case "br":
				r.write("\n")
			case "tc":
				if cells++; cells > 1 {
					r.write("\t| ")
				}
			case "tr":
				cells = 0
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				text = false
			case "p":
				if cells == 0 {
					r.write("\n")
				} else {
					r.write(" ")
				}
			case "tr":
				cells = 0
				r.write("\n")
			}
		case xml.CharData:
			if text {
				r.write(string(t))
			}
		}
		return true
	})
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
	var shared []string
	if find(r.z, "xl/sharedStrings.xml") != nil {
		var b strings.Builder
		text := false
		if err := r.tokens("xl/sharedStrings.xml", func(t xml.Token) bool {
			switch t := t.(type) {
			case xml.StartElement:
				text = t.Name.Local == "t"
				if t.Name.Local == "si" {
					b.Reset()
				}
			case xml.EndElement:
				text = false
				if t.Name.Local == "si" {
					shared = append(shared, b.String())
				}
			case xml.CharData:
				if text {
					b.Write(t)
				}
			}
			return true
		}); err != nil {
			return err
		}
	}
	target := map[string]string{}
	if err := r.tokens("xl/_rels/workbook.xml.rels", func(t xml.Token) bool {
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "Relationship" {
			target[attr(e, "Id")] = attr(e, "Target")
		}
		return true
	}); err != nil {
		return err
	}
	type sheet struct{ name, part string }
	var list []sheet
	if err := r.tokens("xl/workbook.xml", func(t xml.Token) bool {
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
	}); err != nil {
		return err
	}
	for _, s := range list {
		if find(r.z, s.part) == nil {
			continue // a chart sheet, for example
		}
		r.write("\n## " + s.name + "\n\n")
		if err := r.cells(s.part, shared); err != nil {
			return err
		}
	}
	return nil
}

func (r *reader) cells(part string, shared []string) error {
	var kind, value string
	var row []string
	read := false
	return r.tokens(part, func(t xml.Token) bool {
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row = row[:0]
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
				if i, err := strconv.Atoi(value); kind == "s" && err == nil && i >= 0 && i < len(shared) {
					value = shared[i]
				}
				row = append(row, strings.Join(strings.Fields(value), " "))
			case "row":
				if line := strings.TrimRight(strings.Join(row, "\t"), "\t"); line != "" {
					r.write(line + "\n")
				}
			}
		case xml.CharData:
			if read {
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
