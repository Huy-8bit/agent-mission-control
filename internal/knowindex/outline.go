package knowindex

import (
	"bytes"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	checkEvery = 4 << 20 // a place to start at the next line after this many bytes
	checkMid   = 5 << 20 // and inside a line after this many
	linePrefix = 4 << 10 // of a line that is looked at for a heading
	maxTitle   = 200
	frontLines = 200
)

// lineScan splits a stream into lines and remembers no more of a line than its beginning.
type lineScan struct {
	off, line int64 // of the next byte; lines count from 1
	start     int64 // of the line
	prefix    []byte
	onLine    func(b []byte, off, line int64) error // may be nil
	onCheck   func(check)                           // may be nil
	last      int64                                 // the last check
}

func (s *lineScan) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part = p[:i]
		}
		s.middle(part)
		if i < 0 {
			if s.onLine != nil {
				s.prefix = append(s.prefix, part[:min(len(part), linePrefix-len(s.prefix))]...)
			}
			s.off += int64(len(p))
			break
		}
		if s.onLine != nil {
			b := part[:min(len(part), linePrefix-len(s.prefix))]
			if len(s.prefix) > 0 {
				b = append(s.prefix, b...)
			}
			if err := s.onLine(b, s.start, s.line); err != nil {
				return 0, err
			}
			s.prefix = s.prefix[:0]
		}
		s.off += int64(i) + 1
		s.line++
		s.start = s.off
		if s.onCheck != nil && s.off-s.last >= checkEvery {
			s.last = s.off
			s.onCheck(check{Off: s.off, Line: s.line})
		}
		p = p[i+1:]
	}
	return n, nil
}

// middle finds places inside a long line. It wants some bytes after the place, to stay
// between characters and before no combining mark.
func (s *lineScan) middle(part []byte) {
	const room = 64
	for s.onCheck != nil {
		at := max(s.last+checkMid, s.off) - s.off
		if int64(len(part))-at < room+utf8.UTFMax {
			return
		}
		b := part[at:]
		cut, found := 0, false
		for i := range room {
			if !utf8.RuneStart(b[i]) {
				continue
			}
			if !found {
				cut, found = i, true
			}
			if r, _ := utf8.DecodeRune(b[i:]); !unicode.Is(unicode.Mn, r) {
				cut = i
				break
			}
		}
		s.last = s.off + at + int64(cut)
		s.onCheck(check{Off: s.last, Line: s.line, Mid: true})
	}
}

// finish handles a last line without an end and returns the number of lines.
func (s *lineScan) finish() (int64, error) {
	if s.start == s.off {
		return s.line - 1, nil
	}
	if s.onLine != nil {
		return s.line, s.onLine(s.prefix, s.start, s.line)
	}
	return s.line, nil
}

// outline finds headings line by line. Its exported part is enough to go on at a later time.
type outline struct {
	Off, Line int64
	Fence     string // the code block that is open
	Marks     string // underlines of a reStructuredText, in the order of their levels

	style             string
	front             bool
	title             string // from the front matter
	prev              []byte
	prevOff, prevLine int64
	emit              func(heading) error
}

const (
	styleMarkdown = "md"
	styleHash     = "hash" // only lines with #
	styleAdoc     = "adoc"
	styleRst      = "rst"
)

func styleOf(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".mdx", ".markdown":
		return styleMarkdown
	case ".txt", ".docx", ".xlsx", ".pptx":
		return styleHash
	case ".adoc":
		return styleAdoc
	case ".rst":
		return styleRst
	}
	return ""
}

var (
	hashHead   = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$`)
	adocHead   = regexp.MustCompile(`^(={1,6})[ \t]+(\S.*)$`)
	fenceMark  = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	frontTitle = regexp.MustCompile(`^title:[ \t]*["']?(.+?)["']?[ \t]*$`)
	noTitle    = regexp.MustCompile(`^\s*(?:[-*+>|#]|\d+[.)]\s)`) // a list, quote or table before a line of dashes
)

func (o *outline) add(b []byte, off, line int64) error {
	b = bytes.TrimSuffix(b, []byte("\r"))
	if off == 0 {
		b = bytes.TrimPrefix(b, []byte("\uFEFF"))
	}
	head := func(level int, text string, off, line int64) error {
		o.prev = o.prev[:0]
		if text = oneLine(text, maxTitle); text == "" {
			return nil
		}
		return o.emit(heading{Level: level, Text: text, Line: line, Off: off})
	}
	if o.style == styleMarkdown {
		if line == 1 && string(bytes.TrimSpace(b)) == "---" {
			o.front = true
			return nil
		}
		if o.front {
			if m := frontTitle.FindSubmatch(b); m != nil && o.title == "" {
				o.title = oneLine(string(m[1]), maxTitle)
			}
			if string(bytes.TrimSpace(b)) == "---" || line > frontLines {
				o.front = false
			}
			return nil
		}
		if t := bytes.TrimLeft(b, " "); len(t) > 2 && (t[0] == '`' || t[0] == '~') {
			if m := fenceMark.FindSubmatch(b); m != nil {
				switch mark := string(m[1]); {
				case o.Fence == "":
					o.Fence = mark
				case mark[0] == o.Fence[0] && len(mark) >= len(o.Fence):
					o.Fence = ""
				}
				o.prev = o.prev[:0]
				return nil
			}
		}
		if o.Fence != "" {
			return nil
		}
	}
	switch o.style {
	case styleMarkdown, styleHash:
		if t := bytes.TrimLeft(b, " "); len(t) > 0 && t[0] == '#' {
			if m := hashHead.FindSubmatch(b); m != nil {
				return head(len(m[1]), string(m[2]), off, line)
			}
		}
	case styleAdoc:
		if m := adocHead.FindSubmatch(b); m != nil {
			return head(len(m[1]), string(m[2]), off, line)
		}
	}
	if o.style == styleMarkdown || o.style == styleRst {
		if c := underline(b); c != 0 && len(o.prev) > 0 {
			switch {
			case o.style == styleRst && underline(o.prev) == 0:
				i := strings.IndexByte(o.Marks, c)
				if i < 0 {
					i = len(o.Marks)
					o.Marks += string(c)
				}
				return head(i+1, string(o.prev), o.prevOff, o.prevLine)
			case o.style == styleMarkdown && c == '=':
				return head(1, string(o.prev), o.prevOff, o.prevLine)
			case o.style == styleMarkdown && c == '-' && !noTitle.Match(o.prev):
				return head(2, string(o.prev), o.prevOff, o.prevLine)
			}
		}
		o.prev, o.prevOff, o.prevLine = append(o.prev[:0], bytes.TrimSpace(b)...), off, line
	}
	return nil
}

// resume is the place from which another outline finds the headings that are still to come.
func (o *outline) resume(off, line int64) outline {
	if len(o.prev) > 0 { // it may be a title when the next line is known
		off, line = o.prevOff, o.prevLine
	}
	return outline{Off: off, Line: line, Fence: o.Fence, Marks: o.Marks}
}

// underline returns the character of which a line consists, or 0.
func underline(b []byte) byte {
	b = bytes.TrimRight(b, " \t")
	if len(b) < 3 || !strings.ContainsRune("=-~^\"'*+#", rune(b[0])) {
		return 0
	}
	for _, c := range b {
		if c != b[0] {
			return 0
		}
	}
	return b[0]
}

var errStop = errors.New("stop")

// oneLine makes a text from outside fit for one line.
func oneLine(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		if unicode.Is(unicode.Bidi_Control, r) || r == utf8.RuneError || r == '\uFEFF' {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > most {
		s = strings.TrimSpace(strings.ToValidUTF8(s[:most], "")) + "…"
	}
	return s
}

// headings streams the headings of a file from a place on. onLine gets, before each line, the
// place from which to go on if it ends the stream there. Both return errStop to end it.
func (e *entry) headings(r io.ReaderAt, from outline, onLine func(next outline) error, f func(heading) error) error {
	o := from
	o.style, o.emit = styleOf(e.Rel), f
	s := &lineScan{off: from.Off, start: from.Off, line: from.Line}
	s.onLine = func(b []byte, off, line int64) error {
		if onLine != nil {
			if err := onLine(o.resume(off, line)); err != nil {
				return err
			}
		}
		return o.add(b, off, line)
	}
	_, err := io.CopyBuffer(s, io.NewSectionReader(r, from.Off, e.textSize()-from.Off), make([]byte, 128<<10))
	if err == nil {
		_, err = s.finish()
	}
	return err
}
