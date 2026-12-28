package knowledge

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	maxPath    = 1000
	maxSegment = 255
)

var reserved = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])(?:\.|$)`)

// shortName is a second name that Windows gives to a file: CLAUDE~1.MD, GIT~1. It would
// lead past every check of the real name.
var shortName = regexp.MustCompile(`^[^.]{0,7}~[0-9]+(?:\.[^.]{0,3})?$`)

// PathError says why a path is refused. Harm: it leads out of its folder, so it looks made to
// do harm. Any other one only has a name that some system cannot keep.
type PathError struct {
	Path, Why string
	Harm      bool
}

func (e *PathError) Error() string {
	if e.Path == "" {
		return "the path is empty"
	}
	return fmt.Sprintf("the path %s is not safe: %s", quote(e.Path), e.Why)
}

var drive = regexp.MustCompile(`^[A-Za-z]:(?:[\\/]|$)`)

// leadsOut reads a path as every system would.
func leadsOut(p string) bool {
	if drive.MatchString(p) {
		return true
	}
	for _, s := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		if strings.TrimRight(s, ". ") == "" { // also the beginning of an absolute path
			return true
		}
	}
	return false
}

// LeaveOut describes a file of a folder that a person chose whose name cannot be kept. ok is
// false if the path must refuse everything that came with it.
func LeaveOut(err error) (x Excluded, ok bool) {
	var e *PathError
	if !errors.As(err, &e) || e.Harm {
		return x, false
	}
	return Excluded{Path: oneLine(e.Path, maxPath), Reason: ReasonUnsafePath, Detail: e.Why}, true
}

// CleanPath checks a relative path with forward slashes that comes from outside. It
// accepts only what is a plain path on every system, and changes nothing.
func CleanPath(p string) (string, error) {
	bad := func(why string) (string, error) { return "", &PathError{p, why, leadsOut(p)} }
	switch {
	case p == "":
		return bad("")
	case len(p) > maxPath:
		return bad("it is too long")
	case !utf8.ValidString(p):
		return bad("it is not UTF-8")
	case strings.HasPrefix(p, "/"):
		return bad("it is absolute")
	case strings.ContainsAny(p, "\\:"):
		return bad(`it has a \ or :`)
	}
	for _, r := range p {
		// Marks that change the direction of writing can hide the real ending.
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return bad("it has a control character")
		}
	}
	for _, s := range strings.Split(p, "/") {
		switch {
		case s == "" || s == "." || s == "..":
			return bad("it does not stay below its folder")
		case len(s) > maxSegment:
			return bad("a name is too long")
		case strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.HasPrefix(s, " "):
			return bad("a name begins or ends with a space or a dot")
		case reserved.MatchString(s):
			return bad("a name is reserved by the system")
		case shortName.MatchString(s):
			return bad("a name looks like the short name of another file")
		}
	}
	return p, nil
}

func quote(p string) string { return fmt.Sprintf("%.200q", p) }

// PathKey is equal for two paths that are one file on a system that ignores case, or
// characters without width.
func PathKey(p string) string {
	if !ascii(p) {
		p = strings.Map(func(r rune) rune {
			if r >= 0x200B && r <= 0x200F || r >= 0x202A && r <= 0x202E || r >= 0x206A && r <= 0x206F || r == 0xFEFF {
				return -1
			}
			return r
		}, p)
	}
	return norm.NFC.String(strings.ToLower(strings.ToUpper(norm.NFC.String(p))))
}

// pathSet finds paths that are the same file, or a file where another needs a folder.
type pathSet struct{ files, dirs map[string]bool }

func newPathSet() *pathSet { return &pathSet{map[string]bool{}, map[string]bool{}} }

func (s *pathSet) add(p string) error {
	k := PathKey(p)
	if s.files[k] || s.dirs[k] {
		return fmt.Errorf("the path %s is there twice, or differs only in upper and lower case", quote(p))
	}
	for d := path.Dir(k); d != "."; d = path.Dir(d) {
		if s.files[d] {
			return fmt.Errorf("the path %s needs a folder where there is a file", quote(p))
		}
		s.dirs[d] = true
	}
	s.files[k] = true
	return nil
}

// Hash is the SHA-256 in hexadecimal.
func Hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// types are the files that count as knowledge, with their MIME type. Programs and
// scripts are none.
var types = map[string]string{
	".md": "text/markdown", ".mdx": "text/markdown", ".markdown": "text/markdown", ".txt": "text/plain", ".rst": "text/x-rst", ".adoc": "text/asciidoc",
	".csv": "text/csv", ".tsv": "text/tab-separated-values", ".json": "application/json", ".yaml": "application/yaml", ".yml": "application/yaml",
	".xml": "application/xml", ".html": "text/html", ".htm": "text/html", ".sql": "application/sql", ".mmd": "text/vnd.mermaid", ".puml": "text/plain",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".pdf": "application/pdf", ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

func ext(p string) string { return strings.ToLower(path.Ext(p)) }

// Mime is the type by the name, or "" if it is no knowledge.
func Mime(p string) string { return types[ext(p)] }

// IsText says whether the file is read as text.
func IsText(p string) bool {
	m := Mime(p)
	return m != "" && !IsOffice(p) && m != "application/pdf" && (!strings.HasPrefix(m, "image/") || ext(p) == ".svg")
}

// IsOffice says whether text can be taken out of the file.
func IsOffice(p string) bool {
	switch ext(p) {
	case ".docx", ".xlsx", ".pptx":
		return true
	}
	return false
}

// IsDocument says whether a person would call the file a document. Images are none.
func IsDocument(p string) bool {
	return Mime(p) != "" && !strings.HasPrefix(Mime(p), "image/")
}

// active are files with the type of a document that programs act on.
var active = regexp.MustCompile(`(?i)^(?:package|package-lock|composer|tsconfig[\w.-]*|launch|tasks)\.json$|^(?:docker-)?compose[\w.-]*\.ya?ml$|^\.?pre-commit-config\.ya?ml$|^pom\.xml$|^build\.xml$`)

// Allowed says why a file must not be knowledge: its name tells of a secret, it is
// hidden or it has another type. The path must be clean.
func Allowed(rel string) *Excluded {
	if d, bad := SecretName(rel); bad {
		return &Excluded{Path: rel, Reason: ReasonSecretName, Detail: d}
	}
	if Hidden(rel) {
		return &Excluded{Path: rel, Reason: ReasonHidden}
	}
	if Mime(rel) == "" || active.MatchString(path.Base(rel)) {
		return &Excluded{Path: rel, Reason: ReasonType}
	}
	return nil
}

// Hidden reports a segment that begins with a dot, or a folder that systems add.
func Hidden(rel string) bool {
	for _, s := range strings.Split(rel, "/") {
		if strings.HasPrefix(s, ".") || s == "__MACOSX" {
			return true
		}
	}
	return false
}

// text decodes a document. ok is false if the bytes are no readable text.
func text(b []byte) (s string, ok bool) {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		b = b[3:]
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		var order binary.ByteOrder = binary.LittleEndian
		if b[0] == 0xFE {
			order = binary.BigEndian
		}
		u := make([]uint16, 0, len(b)/2)
		for b = b[2:]; len(b) >= 2; b = b[2:] {
			u = append(u, order.Uint16(b))
		}
		return string(utf16.Decode(u)), len(b) == 0
	}
	return string(b), utf8.Valid(b) && !bytes.ContainsRune(b, 0)
}

// Text decodes a document as UTF-8. Bytes that are no text are left out.
func Text(b []byte) string {
	s, _ := text(b)
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

var (
	heading    = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$`)
	adocHead   = regexp.MustCompile(`^=[ \t]+(\S.*)$`)
	underline  = regexp.MustCompile(`^(?:={3,}|-{3,})[ \t]*$`)
	markdown   = map[string]bool{".md": true, ".mdx": true, ".markdown": true}
	fence      = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	frontTitle = regexp.MustCompile(`^title:[ \t]*["']?(.+?)["']?[ \t]*$`)
)

const maxTitle = 200

// Title is the first heading of a text, or "".
func Title(name string, b []byte) string {
	if !IsText(name) {
		return ""
	}
	if len(b) > 16<<10 {
		b = b[:16<<10]
	}
	lines, md := strings.Split(strings.ReplaceAll(Text(b), "\r\n", "\n"), "\n"), markdown[ext(name)]
	front, inFront, open := "", md && strings.TrimSpace(lines[0]) == "---", ""
	for i, l := range lines {
		if inFront {
			if m := frontTitle.FindStringSubmatch(l); m != nil {
				front = m[1]
			}
			if i > 0 && strings.TrimSpace(l) == "---" {
				inFront = false
			}
			continue
		}
		if md {
			if m := fence.FindStringSubmatch(l); m != nil {
				open = toggle(open, m[1])
				continue
			}
			if open != "" {
				continue
			}
		}
		var t string
		if m := heading.FindStringSubmatch(l); m != nil && (md || ext(name) == ".txt") {
			t = m[2]
		} else if m := adocHead.FindStringSubmatch(l); m != nil && ext(name) == ".adoc" {
			t = m[1]
		} else if (md || ext(name) == ".rst") && i > 0 && underline.MatchString(l) && strings.TrimSpace(lines[i-1]) != "" && !fence.MatchString(lines[i-1]) && (l[0] == '=' || ext(name) == ".rst") {
			t = lines[i-1]
		}
		if t = oneLine(t, maxTitle); t != "" {
			return t
		}
	}
	return oneLine(front, maxTitle)
}

// toggle follows the code fences: it returns the fence that is open after this one.
func toggle(open, mark string) string {
	switch {
	case open == "":
		return mark
	case mark[0] == open[0] && len(mark) >= len(open):
		return ""
	}
	return open
}

// oneLine makes a text from outside fit for one line.
func oneLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		if unicode.Is(unicode.Bidi_Control, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = strings.TrimSpace(strings.ToValidUTF8(s[:max], ""))
	}
	return s
}
