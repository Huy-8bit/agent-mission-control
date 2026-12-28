package knowledge

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

var (
	inlineLink = regexp.MustCompile(`(\]\([ \t]*)(<[^<>\n]*>|[^\s()<>]+(?:\([^\s()]*\)[^\s()]*)*)`)
	defLink    = regexp.MustCompile(`^( {0,3}\[[^\]^][^\]]*\]:[ \t]*)(<[^<>\n]*>|\S+)`)
	htmlLink   = regexp.MustCompile(`(?i)(\b(?:src|href)[ \t]*=[ \t]*")([^"\n]*)`)
	scheme     = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:`)
	linkForms  = []*regexp.Regexp{inlineLink, defLink, htmlLink}
)

// eachLink replaces the targets of the links in one line, but not those in code spans. It
// goes through the line once for each form, because a whole file can be one line.
func eachLink(l string, f func(string) string) string {
	for _, re := range linkForms {
		m := re.FindAllStringSubmatchIndex(l, -1)
		if len(m) == 0 {
			continue
		}
		var out strings.Builder
		done, ticks := 0, 0
		for _, x := range m {
			a, b := x[4], x[5]
			ticks += strings.Count(l[done:a], "`")
			out.WriteString(l[done:a])
			if ticks%2 == 0 {
				out.WriteString(f(l[a:b]))
			} else {
				out.WriteString(l[a:b])
			}
			ticks += strings.Count(l[a:b], "`")
			done = b
		}
		out.WriteString(l[done:])
		l = out.String()
	}
	return l
}

func withoutLinks(l string) string { return eachLink(l, func(string) string { return "" }) }

// relink repairs the relative links in a text that goes from one document to another.
func (t *tidy) relink(s, from, into string) string {
	lines := strings.Split(s, "\n")
	code := codeLines(lines)
	for i, l := range lines {
		if !code[i] && !fence.MatchString(l) {
			lines[i] = eachLink(l, func(x string) string { return t.link(x, from, into) })
		}
	}
	return strings.Join(lines, "\n")
}

func (t *tidy) link(raw, from, into string) string {
	bare := strings.HasPrefix(raw, "<")
	x := strings.TrimSuffix(strings.TrimPrefix(raw, "<"), ">")
	if x == "" || scheme.MatchString(x) || strings.HasPrefix(x, "/") {
		return raw
	}
	file, anchor, sharp := strings.Cut(x, "#")
	file, query, asked := strings.Cut(file, "?")
	name, err := url.PathUnescape(file)
	if err != nil {
		name = file
	}
	target := from
	if name != "" {
		target = path.Join(path.Dir(from), name)
	}
	to, known := target, false
	if w := t.where[target]; w != nil {
		known, to = true, w[0].path
		if line, ok := t.heads[target][strings.ToLower(anchor)]; ok && sharp {
			to = w[line].path
		}
	}
	if name == "" && (!known || to == into) {
		return raw // to a heading in the same document
	}
	if to == target && path.Dir(into) == path.Dir(from) {
		return raw // nothing moved
	}
	out := relPath(path.Dir(into), to)
	if strings.HasSuffix(name, "/") {
		out += "/"
	}
	if !bare {
		out = escapeLink(out)
	}
	if asked {
		out += "?" + query
	}
	if sharp {
		out += "#" + anchor
	}
	if bare {
		out = "<" + out + ">"
	}
	return out
}

// relPath is the way from a folder to a file, both below one root. The file may be
// outside the root, with ".." in front.
func relPath(dir, to string) string {
	if dir == "." {
		return to
	}
	a, b := strings.Split(dir, "/"), strings.Split(to, "/")
	for len(a) > 0 && len(b) > 1 && a[0] == b[0] && a[0] != ".." {
		a, b = a[1:], b[1:]
	}
	return strings.Repeat("../", len(a)) + strings.Join(b, "/")
}

var linkEscape = strings.NewReplacer("%", "%25", " ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E", "#", "%23", "?", "%3F", `"`, "%22")

func escapeLink(p string) string { return linkEscape.Replace(p) }

// slug is the anchor that most programs give to a heading.
func slug(h string) string {
	h = strings.ToLower(h)
	h = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Mn, r) || r == '-' || r == '_':
			return r
		case r == ' ':
			return '-'
		}
		return -1
	}, h)
	return h
}
