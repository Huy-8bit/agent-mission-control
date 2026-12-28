package knowindex

import (
	"bytes"
	"encoding/binary"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// folding brings text into a form in which bytes can be compared. Both forms are lower case
// and decomposed, so that a composed and a decomposed letter are equal. The plain form has
// no accents.
type folding struct {
	plain bool
	at    [1 << 16]uint32 // offset << 8 | begins with a mark << 7 | length
	data  []byte
}

var (
	exactForm = sync.OnceValue(func() *folding { return newFolding(false) })
	plainForm = sync.OnceValue(func() *folding { return newFolding(true) })
)

func newFolding(plain bool) *folding {
	f := &folding{plain: plain}
	for r := range rune(1 << 16) {
		s := string(r)
		switch {
		case r == '\u00a0':
			s = " "
		case r >= 0xAC00 && r <= 0xD7A3: // Hangul: a syllable must not match a part of another one
		case plain:
			s = strings.Map(func(r rune) rune {
				switch {
				case unicode.Is(unicode.Mn, r):
					return -1
				case r == 'đ' || r == 'Đ':
					return 'd'
				}
				return unicode.ToLower(r)
			}, norm.NFKD.String(s))
		default:
			s = norm.NFD.String(string(unicode.ToLower(r)))
		}
		mark := uint32(0)
		if first, _ := utf8.DecodeRuneInString(s); s != "" && unicode.Is(unicode.Mn, first) {
			mark = 1 << 7
		}
		f.at[r] = uint32(len(f.data))<<8 | mark | uint32(len(s))
		f.data = append(f.data, s...)
	}
	return f
}

func (f *folding) rune(r rune) (s []byte, mark bool) {
	if r >= 1<<16 {
		return utf8.AppendRune(nil, unicode.ToLower(r)), false
	}
	v := f.at[r]
	return f.data[v>>8 : v>>8+v&0x7f], v&0x80 != 0
}

const (
	high = 0x8080808080808080
	ones = 0x0101010101010101
)

// fold appends the form of src to dst. A new line stays one, and nothing else becomes one.
func (f *folding) fold(dst, src []byte) []byte {
	for i := 0; i < len(src); {
		if len(src)-i >= 8 {
			if w := binary.LittleEndian.Uint64(src[i:]); w&high == 0 { // 8 letters of ASCII at once
				upper := (w + (0x80-'A')*ones) &^ (w + (0x7f-'Z')*ones) & high
				dst = binary.LittleEndian.AppendUint64(dst, w|upper>>2)
				i += 8
				continue
			}
		}
		c := src[i]
		if c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			dst = append(dst, c)
			i++
			continue
		}
		r, n := utf8.DecodeRune(src[i:])
		i += n
		s, mark := f.rune(r)
		if mark && !f.plain {
			dst = insertMark(dst, s)
		} else {
			dst = append(dst, s...)
		}
	}
	return dst
}

// insertMark puts a mark behind a letter in the canonical order: some programs write the
// tone before the hat, or a composed letter and then a mark.
func insertMark(dst, s []byte) []byte {
	class := norm.NFD.Properties(s).CCC()
	at := len(dst)
	for range 32 {
		if at == 0 || dst[at-1] < utf8.RuneSelf {
			break
		}
		_, n := utf8.DecodeLastRune(dst[:at])
		if norm.NFD.Properties(dst[at-n:at]).CCC() <= class {
			break
		}
		at -= n
	}
	dst = append(dst, s...)
	if at < len(dst)-len(s) {
		copy(dst[at+len(s):], dst[at:len(dst)-len(s)])
		copy(dst[at:], s)
	}
	return dst
}

// index finds w in folded text. In the exact form a letter does not match the same letter
// with a mark behind it: "ma" is not in "má".
func (f *folding) index(b, w []byte) int {
	for from := 0; ; {
		i := bytes.Index(b[from:], w)
		if i < 0 {
			return -1
		}
		i += from
		next := b[i+len(w):]
		if f.plain || len(next) == 0 || next[0] < utf8.RuneSelf {
			return i
		}
		if r, _ := utf8.DecodeRune(next); !unicode.Is(unicode.Mn, r) {
			return i
		}
		from = i + 1
	}
}

// origin returns the place in src of the letter that became byte at of its form.
func (f *folding) origin(src []byte, at int) int {
	for i, n := 0, 0; i < len(src); {
		size, form := 1, 1
		if src[i] >= utf8.RuneSelf {
			var r rune
			r, size = utf8.DecodeRune(src[i:])
			s, _ := f.rune(r)
			form = len(s)
		}
		if n += form; n > at {
			return i
		}
		i += size
	}
	return len(src)
}
