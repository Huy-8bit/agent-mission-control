package extract

import (
	"encoding/xml"
	"path"
	"regexp"
	"slices"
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
	seen, listed := map[string]bool{}, map[string]bool{}
	if r.index["xl/workbook.xml"] != nil {
		l, _ := r.listed() // on an error main says so, and then no sheet counts as read
		for _, s := range l {
			listed[s.part] = true
		}
	}
	shared := &texts{}
	defer shared.close()
	for _, f := range r.z.File {
		n := f.Name
		if strings.HasSuffix(n, "/") {
			continue
		}
		if seen[n] { // find gives only the first of two
			all = false
			continue
		}
		seen[n] = true
		base := path.Base(n)
		switch {
		case strings.HasSuffix(n, ".rels"):
			err = r.tokens(n, func(t xml.Token) bool {
				if e, ok := t.(xml.StartElement); ok && attr(e, "TargetMode") == "External" {
					r.write(attr(e, "Target") + "\n")
				}
				return true
			})
		case n == "[Content_Types].xml", stylePart.MatchString(base):
		case n == "word/document.xml", slidePart.MatchString(n):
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
	return all, nil
}

var (
	slidePart = regexp.MustCompile(`^ppt/slides/slide\d+\.xml$`)
	stylePart = regexp.MustCompile(`^(?:styles\w*|theme\d*|webSettings|fontTable|tableStyles|calcChain)\.xml$`)

	// spoken are attributes that hold what a person wrote.
	spoken = map[string]bool{"descr": true, "title": true, "alt": true, "tooltip": true, "instr": true, "string": true, "prompt": true, "promptTitle": true, "error": true, "errorTitle": true, "display": true, "href": true}
	// valued are elements that hold it in the attribute val.
	valued = map[string]bool{"docVar": true, "alias": true, "tag": true, "default": true, "statusText": true, "helpText": true, "listItem": true, "lvlText": true, "placeholder": true}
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

// marks is what a pass over a part found.
type marks struct{ tracked, fields bool }

// unseen writes what flow does not show of a part that main has written already.
func (r *reader) unseen(name string) error {
	var m marks
	if err := r.tokens(name, func(t xml.Token) bool {
		if e, ok := t.(xml.StartElement); ok {
			switch e.Name.Local {
			case "del", "ins", "moveFrom", "moveTo", "delText":
				m.tracked = true
			case "instrText", "delInstrText":
				m.fields = true
			}
			if s := said(e); s != "" {
				r.write(s + between[1:])
			}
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
	if m.tracked || m.fields {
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
				if s := said(t); s != "" {
					notes.WriteString(s + between[1:])
				}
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
				if v != whole || s == "" || n == "definedName" && !strings.Contains(s, `"`) { // else it is the place of a cell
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
		switch t := t.(type) {
		case xml.StartElement:
			if in = t.Name.Local; in == group {
				open++
			}
			if s := said(t); s != "" {
				r.write(s + between[1:])
			}
		case xml.EndElement:
			if in = ""; t.Name.Local == group {
				open--
			}
			if any && open == 0 {
				r.write(between)
				any = false
			}
		case xml.CharData:
			if in != "" && want(in) && len(strings.TrimSpace(string(t))) > 0 {
				r.write(string(t))
				any = true
			}
		}
		return true
	})
}
