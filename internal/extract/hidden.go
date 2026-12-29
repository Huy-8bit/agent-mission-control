package extract

import (
	"encoding/xml"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A file holds more than its reader shows: what was deleted while changes were tracked,
// fields, descriptions of pictures, formulas, sheets that no list names. It all goes out
// with the file, so whoever judges a file needs it too.

// view is one way to read a part in which changes are tracked.
type view int

const (
	shown    view = iota // the text as it is now, and nothing else
	original             // as it was before the changes
	whole                // all text, with a space where a change begins or ends
	maxViews = 5         // how often one part is read at most
)

// rest writes what main leaves out. all is false if something could not be read, such as a
// picture, an embedded file or a part that is no valid XML.
func (r *reader) rest() (all bool, err error) {
	all = true
	seen, listed, joined := map[string]bool{}, map[string]bool{}, map[string]bool{}
	kind := kindOf(r.z) // main reads only the parts of this kind
	r.write(r.z.Comment + between)
	if kind == "xlsx" {
		l, _ := r.listed() // on an error main says so, and then no sheet counts as read
		for _, s := range l {
			listed[s.part] = true
		}
	}
	shared := &texts{}
	defer shared.close()
	for _, f := range r.z.File {
		n := f.Name
		if f.Comment != "" {
			r.write(f.Comment + between)
		}
		if strings.HasSuffix(n, "/") {
			all = all && f.UncompressedSize64 == 0
			continue
		}
		if seen[n] { // find gives only the first of two
			all = false
			continue
		}
		seen[n] = true
		switch {
		case strings.HasSuffix(n, ".rels"):
			if err = r.tokens(n, func(t xml.Token) bool {
				if e, ok := t.(xml.StartElement); ok && attr(e, "TargetMode") == "External" {
					r.write(attr(e, "Target") + "\n")
				}
				return true
			}); err == nil {
				err = r.each(n)
			}
		case n == "word/document.xml", kind == "pptx" && slidePart.MatchString(n):
			err = r.unseen(n)
		case strings.HasPrefix(n, "xl/worksheets/") && strings.HasSuffix(n, ".xml"):
			if err = r.behind(n); err == nil && !listed[n] {
				if shared.ends == nil {
					err = r.shared(shared)
				}
				if err == nil {
					err = r.cells(n, shared)
				}
			}
		case n == "xl/sharedStrings.xml":
			err = r.each(n) // also those that no cell uses
		case pivotPart.MatchString(n):
			if err = r.everything(n); err == nil {
				err = r.pivot(n, joined)
			}
		case strings.HasSuffix(n, ".xml"), strings.HasSuffix(n, ".vml"):
			err = r.everything(n)
		default:
			all = false
		}
		if r.err != nil {
			return false, r.err
		}
		all = all && err == nil
	}
	for n := range seen {
		if recordPart.MatchString(n) && !joined[n] {
			all = false // values whose names are not known
		}
	}
	return all && !r.missed, nil
}

var (
	slidePart  = regexp.MustCompile(`^ppt/slides/slide\d+\.xml$`)
	pivotPart  = regexp.MustCompile(`^xl/pivotCache/pivotCacheDefinition\w*\.xml$`)
	recordPart = regexp.MustCompile(`^xl/pivotCache/pivotCacheRecords\w*\.xml$`)

	// spoken are attributes that hold what a person wrote.
	spoken = map[string]bool{"descr": true, "title": true, "alt": true, "tooltip": true, "instr": true, "string": true, "prompt": true, "promptTitle": true, "error": true, "errorTitle": true, "display": true, "href": true, "comment": true}
	// valued are elements that hold it in the attribute val.
	valued = map[string]bool{"docVar": true, "alias": true, "tag": true, "default": true, "statusText": true, "helpText": true, "listItem": true, "lvlText": true, "placeholder": true, "listEntry": true, "tblCaption": true, "tblDescription": true, "inputCells": true, "filter": true, "customFilter": true}

	// secretly are names of attributes whose value is worth a look, however it is written.
	secretly = regexp.MustCompile(`(?i)passw|pwd|secret|token|api_?key|credential`)
	// hashed are elements in which such an attribute holds only a hash.
	hashed = regexp.MustCompile(`(?i)protection|protectedRange|modifyVerifier|fileSharing`)
	// placed are elements that hold a number of the layout.
	placed = map[string]bool{"posOffset": true, "pctPosHOffset": true, "pctPosVOffset": true, "pctWidth": true, "pctHeight": true}
)

// between ends a text so that nothing takes it together with the next one.
const between = "\n;\n"

// said lists the texts in the attributes of an element, each on a line.
func said(e xml.StartElement) (out string) {
	for _, a := range e.Attr {
		n := a.Name.Local
		if v := strings.TrimSpace(a.Value); v != "" && (spoken[n] || valued[e.Name.Local] && (n == "val" || n == "name" || n == "displayText" || n == "value")) {
			out += v + "\n"
		}
	}
	return out
}

// aside is said and all else in the attributes of an element that may be text. Names and
// numbers of the format itself are left out.
func (r *reader) aside(e xml.StartElement) string {
	out := said(e)
	if out != "" {
		out += between[1:]
	}
	key, value := "", ""
	for _, a := range e.Attr {
		n, v := a.Name.Local, strings.TrimSpace(a.Value)
		if v == "" || n == "xmlns" || a.Name.Space == "xmlns" {
			continue
		}
		switch n {
		case "name", "key":
			key = v
		case "value", "val", "v":
			value = v
		}
		switch {
		case r.packed(v):
		case secretly.MatchString(n):
			if !hashed.MatchString(e.Name.Local) {
				out += between[1:] + n + `="` + v + `"` + between
			}
		case spoken[n]: // said has it
		case len(v) >= 16 || strings.ContainsAny(v, " \t\n:=@/;"):
			out += between[1:] + v + between
		}
	}
	if key != "" && value != "" && !r.packed(value) {
		out += between[1:] + key + ": " + value + between
	}
	return out
}

// packed says whether a text is a file in letters (base64). Nobody can search it, so the
// document counts as not read completely.
func (r *reader) packed(s string) bool {
	if len(s) < 200 {
		return false
	}
	parts := strings.Fields(s)
	for i, p := range parts {
		if i < len(parts)-1 && len(p) < 60 { // these are words
			return false
		}
		for _, c := range []byte(p) {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '+' && c != '/' && c != '=' {
				return false
			}
		}
	}
	r.missed = r.missed || len(parts) > 0
	return len(parts) > 0
}

// place says whether the text of an element is only a number of the layout.
func place(element, s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil && placed[element]
}

// remark is what stands in a part and belongs to no element.
func remark(t xml.Token) string {
	s := ""
	switch t := t.(type) {
	case xml.Comment:
		s = string(t)
	case xml.Directive:
		s = string(t)
	case xml.ProcInst:
		if t.Target != "xml" {
			s = string(t.Inst)
		}
	}
	if s = strings.TrimSpace(s); s != "" {
		return between + s + between
	}
	return ""
}

// pivot writes the values that a pivot table keeps of its source, which may be gone, each
// with the name of its column. joined gets the parts with rows that were read.
func (r *reader) pivot(name string, joined map[string]bool) error {
	var columns []string
	size := 0
	cell := func(column string, e xml.StartElement) {
		if v := attr(e, "v"); v != "" && (e.Name.Local == "s" || e.Name.Local == "n") {
			r.write(column + ": " + v + between)
		}
	}
	if err := r.tokens(name, func(t xml.Token) bool {
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "cacheField" {
			columns = append(columns, attr(e, "name"))
			if size += len(attr(e, "name")) + 16; size > maxPiece {
				r.fail(ErrLarge)
			}
		} else if ok && len(columns) > 0 {
			cell(columns[len(columns)-1], e)
		}
		return true
	}); err != nil {
		return err
	}
	rels := path.Join(path.Dir(name), "_rels", path.Base(name)+".rels")
	if r.index[rels] == nil {
		return nil
	}
	var rows []string
	if err := r.tokens(rels, func(t xml.Token) bool {
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "Relationship" {
			p := attr(e, "Target")
			if !strings.HasPrefix(p, "/") {
				p = path.Join(path.Dir(name), p)
			}
			if p = strings.TrimPrefix(p, "/"); recordPart.MatchString(p) && r.index[p] != nil && !joined[p] {
				joined[p] = true
				rows = append(rows, p)
			}
		}
		return true
	}); err != nil {
		return err
	}
	for _, p := range rows {
		depth, at := 0, 0
		if err := r.tokens(p, func(t xml.Token) bool {
			switch t := t.(type) {
			case xml.StartElement:
				if depth++; depth == 2 {
					at = 0
				} else if depth == 3 {
					if at < len(columns) {
						cell(columns[at], t)
					} else {
						r.missed = true
					}
					at++
				}
			case xml.EndElement:
				depth--
			}
			return true
		}); err != nil {
			return err
		}
	}
	return nil
}

// marks is what a pass over a part found.
type marks struct{ tracked, fields, other bool }

// unseen writes what flow does not show of a part that main has written already.
func (r *reader) unseen(name string) error {
	var m marks
	in := ""
	if err := r.tokens(name, func(t xml.Token) bool {
		r.write(remark(t))
		switch e := t.(type) {
		case xml.EndElement:
			in = ""
		case xml.CharData:
			switch in {
			case "t", "delText", "instrText", "delInstrText":
			default:
				s := strings.TrimSpace(string(e))
				m.other = m.other || s != "" && !place(in, s)
			}
		case xml.StartElement:
			in = e.Name.Local
			switch in {
			case "del", "ins", "moveFrom", "moveTo", "delText":
				m.tracked = true
			case "instrText", "delInstrText":
				m.fields = true
			}
			r.write(r.aside(e))
		}
		return true
	}); err != nil {
		return err
	}
	if m.tracked {
		if _, err := r.flow(name, original); err != nil {
			return err
		}
	}
	if m.tracked || m.fields || m.other {
		_, err := r.flow(name, whole)
		return err
	}
	return nil
}

// everything writes all text of a part that main does not read, in all views.
func (r *reader) everything(name string) error {
	m, err := r.flow(name, whole)
	if err != nil || !m.tracked {
		return err
	}
	if _, err = r.flow(name, original); err == nil {
		_, err = r.flow(name, shown)
	}
	return err
}

// flow writes the paragraphs and tables of a part. Word and PowerPoint both have p, t, tab,
// br and tables of tr and tc. The view whole takes the text of any other element too.
func (r *reader) flow(name string, v view) (m marks, err error) {
	var (
		names []string // of the elements around
		cells = 0      // of the row so far
		texts = 0      // paragraphs and the like around
		gone  = 0      // elements around whose text this view leaves out
		cut   = 0      // deleted text around
		added = 0      // new text around
		last  = ""     // kind of the text before
		empty = true   // the line
		named = ""     // the name of a part of a workbook
		notes strings.Builder
	)
	write := func(s string) {
		if s != "" {
			r.write(s)
			empty = strings.HasSuffix(s, "\n")
		}
	}
	line := func() {
		if v != whole || !empty {
			write("\n")
		}
		last = ""
	}
	flush := func() {
		if notes.Len() > 0 {
			if !empty {
				write("\n")
			}
			write(notes.String())
			notes.Reset()
		}
	}
	err = r.tokens(name, func(t xml.Token) bool {
		switch t := t.(type) {
		case xml.StartElement:
			n := t.Name.Local
			parent := ""
			if len(names) > 0 {
				parent = names[len(names)-1]
			}
			names = append(names, n)
			switch n {
			case "del", "moveFrom":
				m.tracked = true
				cut++
				if v == shown {
					gone++
				}
			case "ins", "moveTo":
				m.tracked = true
				added++
				if v == original {
					gone++
				}
			case "p", "si", "text", "div":
				if texts++; v == whole && texts > 1 && !empty {
					line()
				}
			case "tab":
				if v != whole || parent != "tabs" {
					write("\t")
				}
			case "br", "cr":
				write("\n")
			case "noBreakHyphen":
				write("-")
			case "tc":
				if cells++; cells > 1 {
					write("\t| ")
				}
			case "tr":
				cells = 0
			case "definedName":
				named = attr(t, "name")
			case "property":
				if v == whole {
					write(attr(t, "name") + ": ")
				}
			}
			if v == whole {
				notes.WriteString(r.aside(t))
				if notes.Len() > 1<<20 {
					flush()
				}
			}
		case xml.EndElement:
			n := t.Name.Local
			names = names[:max(0, len(names)-1)]
			switch n {
			case "del", "moveFrom":
				cut--
				if v == shown {
					gone--
				}
			case "ins", "moveTo":
				added--
				if v == original {
					gone--
				}
			case "p", "si", "text", "div":
				if texts--; cells == 0 {
					line()
				} else {
					write(" ")
					last = ""
				}
				if v == whole && texts == 0 && cells == 0 {
					flush()
				}
			case "tr":
				cells = 0
				line()
				if v == whole {
					flush()
				}
			default:
				if v == whole && texts == 0 && cells == 0 && !empty {
					line()
				}
			}
		case xml.Comment, xml.ProcInst, xml.Directive:
			if v == whole {
				notes.WriteString(remark(t))
			}
		case xml.CharData:
			if len(names) == 0 || gone > 0 {
				return true
			}
			n, kind := names[len(names)-1], ""
			switch {
			case cut > 0:
				kind = "deleted"
			case added > 0:
				kind = "new"
			}
			switch n {
			case "t":
			case "delText":
				if m.tracked = true; v == shown {
					return true
				}
				kind = "deleted"
			case "instrText", "delInstrText":
				if m.fields = true; v != whole {
					return true
				}
				kind = "field"
			default:
				s := strings.TrimSpace(string(t))
				if v != whole || s == "" || place(n, s) || n == "definedName" && !strings.Contains(s, `"`) && !strings.ContainsAny(s[:1], "0123456789+-") { // else it is the place of a cell
					return true
				}
				if r.packed(s) {
					return true
				}
				if texts == 0 && empty {
					if n != "definedName" {
						named = label(n, names)
					}
					write(named + ": ")
				}
				write(strings.TrimRight(string(t), "\r\n"))
				return true
			}
			if v == whole && kind != last && !empty {
				write(" ")
			}
			last = kind
			write(string(t))
		}
		return true
	})
	if v == whole {
		if !empty {
			line()
		}
		flush()
	}
	return m, err
}

// label is the name of an element, or that of the one around it if it says nothing.
func label(n string, names []string) string {
	if len(names) > 1 && slices.Contains([]string{"v", "f", "value", "val"}, n) {
		return names[len(names)-2]
	}
	return n
}

// each writes the texts of a part one by one, for texts that do not belong together.
func (r *reader) each(name string) error {
	return r.leaves(name, func(string) bool { return true }, "si")
}

// behind writes what a sheet holds and does not show: formulas, headers, hints.
func (r *reader) behind(name string) error {
	return r.leaves(name, func(n string) bool { return n != "v" && n != "t" }, "")
}

// leaves writes the text of the elements that want names. In an element group the texts
// belong together.
func (r *reader) leaves(name string, want func(string) bool, group string) error {
	in, open, any := "", 0, false
	return r.tokens(name, func(t xml.Token) bool {
		r.write(remark(t))
		switch t := t.(type) {
		case xml.StartElement:
			if in = t.Name.Local; in == group {
				open++
			}
			r.write(r.aside(t))
		case xml.EndElement:
			if in = ""; t.Name.Local == group {
				open--
			}
			if any && open == 0 {
				r.write(between)
				any = false
			}
		case xml.CharData:
			if in != "" && want(in) && !r.packed(string(t)) && len(strings.TrimSpace(string(t))) > 0 {
				r.write(string(t))
				any = true
			}
		}
		return true
	})
}
