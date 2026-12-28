package knowledge

import (
	"bytes"
	gocontext "context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf16"

	"missioncontrol/internal/extract"
)

// scanWhole is what hits says about the whole text in memory. It is the measure for the scan
// that sees only a part at a time.
func scanWhole(name string, b []byte) scanned {
	if IsOffice(name) {
		var main, rest strings.Builder
		mainErr := extract.OfficeTo(gocontext.Background(), bytes.NewReader(b), int64(len(b)), &main)
		if h := hits(name, main.String()); len(h) > 0 {
			return scanned{detail: fmt.Sprintf("%s, line %d", h[0].kind, h[0].from+1), bad: true}
		}
		all, err := extract.OfficeRestTo(gocontext.Background(), bytes.NewReader(b), int64(len(b)), &rest)
		if h := hits(name, rest.String()); len(h) > 0 {
			return scanned{detail: h[0].kind + ", in deleted or hidden text, a comment, header, note or link", bad: true}
		}
		return scanned{unscanned: mainErr != nil || err != nil || !all}
	}
	if h := hits(name, Text(b)); len(h) > 0 {
		return scanned{detail: fmt.Sprintf("%s, line %d", h[0].kind, h[0].from+1), bad: true}
	}
	_, ok := text(b)
	return scanned{unscanned: !ok || !IsText(name)}
}

// testOverlap is smaller than the normal one, so that a short text has many edges.
const testOverlap = 4 << 10

var windows = []int{64, 4 << 10, 4 << 20}

// samples are the texts of all tests about secrets, those with one and those without.
func samples(t testing.TB) (out [][2]string) {
	out = append(officeForms(t), hiddenForms...)
	for _, s := range []string{"token " + fakeGH, "x\ny " + fakeBot, "a\n\n" + fakePEM, "psql postgres://app:Tr0ub4dor@db.example.net/x", `{"password": "Tr0ub4dor"}`, "Authorization: Bearer 9f8e7d6c5b4a392817060504",
		"\r\n\r\nclient_secret: 9f8e7d6c5b4a39281706\r\n", "9f8e7d6c5b4a39281706", "\n\n 9f8e7d6c5b4a39281706 \n\n", "password: string", "Mật khẩu phải dài ít nhất 8 ký tự và có số.", "| Mật khẩu | Quyền |\n|---|---|",
		"-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----", "Mật khẩu:\n\n- dài 12 ký tự\n- có số", "\xff\nPassword: Abc@12345", "a\x00b", "Pass\x00word: Abc@12345", "M\xe2t kh\xe2u", "\uFEFFMật khẩu\nAbc@12345", "",
		"\"password\": \"Abc\n@12345\"", "<b>password</b>\n<i>Abc@12345</i>", "&#112;assword: Abc@12345", "<table><tr><td>&#112;in</td><td>Abc@12345</td></tr></table>", "password=\"\nAbc@12345\"", "Password: \"" + strings.Repeat("x y\n", 300) + "\""} {
		out = append(out, [2]string{"a.md", s})
	}
	out = append(out, [2]string{"a.csv", "host,password\napp01,Hoa@2024\n"}, [2]string{"b.csv", "host;password\napp01;Hoa@2024\n"}, [2]string{"a.tsv", "user\tpin\na\t123456\n"}, [2]string{"a.pdf", "%PDF"}, [2]string{"broken.docx", "%PDF"})
	docs, _ := filepath.Glob("../../docs/*.md")
	for _, f := range docs {
		if b, err := os.ReadFile(f); err == nil {
			out = append(out, [2]string{f, string(b)})
		}
	}
	return out
}

// TestScanWindows is the gate of the scan in parts: wherever the edges are, it says the same
// as the scan of the whole text.
func TestScanWindows(t *testing.T) {
	t.Parallel()
	quiet := strings.Repeat("Một dòng không có gì đặc biệt, only words.\n", 40)
	check := func(t *testing.T, name, s string) {
		t.Helper()
		want := scanWhole(name, []byte(s))
		for _, w := range windows {
			if w == 64 && len(s) > 8<<10 {
				continue // each edge searches the overlap again
			}
			readers := []io.Reader{strings.NewReader(s)}
			if IsOffice(name) { // read at any place, or put aside first
				readers = append(readers, struct{ io.Reader }{strings.NewReader(s)})
			}
			for _, r := range readers {
				got, err := scanSizes{w, scanLine, 2 * w, testOverlap}.reader(t.Context(), name, r, int64(len(s)), nil)
				if err != nil || got != want {
					t.Errorf("%s %.60q (%d bytes) with a window of %d: %+v %v, want %+v", name, s, len(s), w, got, err, want)
				}
			}
		}
	}
	for i, l := range slices.Collect(slices.Chunk(samples(t), 20)) {
		t.Run(fmt.Sprint("samples ", i), func(t *testing.T) {
			t.Parallel()
			for _, x := range l {
				check(t, x[0], x[1])
				if IsText(x[0]) && len(x[1]) <= 4<<10 {
					check(t, x[0], quiet+x[1]+"\n"+quiet)
				}
			}
		})
	}
	// Every place of an edge, for the forms that go over more than one line.
	for _, s := range []string{fakePEM, "Mật khẩu:\n\nAbc@12345", "## Mật khẩu\n\nx\n\nAbc@12345", "User | Password\n---|---\nadmin | Abc@12345", "<tr>\n<td>Password</td>\n<td>Abc@12345</td>\n</tr>", "CREATE USER x\n  IDENTIFIED BY 'Abc@12345'", "token " + fakeGH, "a " + fakeBot} {
		t.Run(s, func(t *testing.T) {
			t.Parallel()
			for n := range 70 {
				check(t, "a.md", strings.Repeat("x", n)+"\n"+s+"\n"+quiet[:200])
			}
		})
	}
}

func TestScanWideText(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"Mật khẩu: Hoa@2024", "Kế hoạch 😀😀 của năm", "a\nx y\n\nPassword 😀: Abc@12345", "a\x00b"} {
		for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			b := order.AppendUint16(nil, 0xFEFF)
			for _, x := range utf16.Encode([]rune(s)) {
				b = order.AppendUint16(b, x)
			}
			for _, cut := range []int{0, 1} {
				b := b[:len(b)-cut]
				want := scanWhole("a.txt", b)
				for w := 1; w < 12; w++ {
					if got, err := (scanSizes{w, scanLine, 2 * w, testOverlap}).reader(t.Context(), "a.txt", bytes.NewReader(b), int64(len(b)), nil); err != nil || got != want {
						t.Errorf("%q in parts of %d: %+v %v, want %+v", s, w, got, err, want)
					}
				}
			}
		}
	}
}

func FuzzScanWindows(f *testing.F) {
	for _, x := range samples(f) {
		if IsText(x[0]) && len(x[1]) < 2000 {
			f.Add([]byte(x[1]), uint8(7))
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, w uint8) {
		for _, name := range []string{"a.md", "a.csv"} {
			want := scanWhole(name, b)
			got, err := scanSizes{int(w) + 1, scanLine, int(w) + 1, testOverlap}.reader(t.Context(), name, bytes.NewReader(b), int64(len(b)), nil)
			// More may be found: a window begins where the whole text goes on.
			if err != nil || want.bad && !got.bad || got.unscanned != want.unscanned && !got.bad {
				t.Errorf("%s %q with a window of %d: %+v %v, want %+v", name, b, w+1, got, err, want)
			}
		}
	})
}

// repeated gives a text n times and then another, without holding it.
func repeated(s string, n int, end string) io.Reader {
	return io.MultiReader(io.LimitReader(&loop{s: s}, int64(len(s))*int64(n)), strings.NewReader(end))
}

type loop struct {
	s  string
	at int
}

func (l *loop) Read(p []byte) (n int, _ error) {
	for n < len(p) {
		c := copy(p[n:], l.s[l.at:])
		n, l.at = n+c, (l.at+c)%len(l.s)
	}
	return n, nil
}

// What a line means can depend on one that is far above it.
func TestScanFarHeader(t *testing.T) {
	t.Parallel()
	z := scanSizes{128 << 10, scanLine, scanPiece, scanOverlap}
	far := 8 * z.window // the header is many windows away
	row := "app01,x,(vault),some more text to fill the row\n"
	for name, end := range map[string]string{"found": "app02,y,Hoa@2024,\n", "clean": ""} {
		r := io.MultiReader(strings.NewReader("host,user,password,note\n"), repeated(row, far/len(row), end))
		got, err := z.reader(t.Context(), "a.csv", r, 0, nil)
		if err != nil || got.unscanned || got.bad != (end != "") || got.bad && got.detail != fmt.Sprintf("password, line %d", far/len(row)+2) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	// The same in one table of HTML.
	cell := "<tr>\n<td>app01</td>\n<td>(vault)</td>\n</tr>\n"
	r := io.MultiReader(strings.NewReader("<table><tr><th>Host</th><th>Password</th></tr>\n"), repeated(cell, far/len(cell), "<tr><td>a</td>\n<td>Hoa@2024</td></tr>"))
	if got, err := z.reader(t.Context(), "a.html", r, 0, nil); !got.bad || err != nil {
		t.Errorf("a table of HTML: %+v %v", got, err)
	}
}

// A line may be as long as the file.
func TestScanLongLine(t *testing.T) {
	t.Parallel()
	// As in the normal sizes the overlap is a small part of a line. Each half is longer than it,
	// and the whole than every line below.
	words, key := strings.Repeat("lorem ipsum dolor ", 3*testOverlap/18), "\"password\":\"Abc@12345\","
	for name, s := range map[string]string{"json": `{` + words + key + words + `}`, "github": words + fakeGH + " " + words, "end": words + "Password: Abc@12345", "next": words + "Password:\nAbc@12345\n", "key": words + "\n" + fakePEM + "\n" + words, "begin": key + words} {
		for _, line := range []int{8 << 10, 12<<10 + 5} {
			for off := range 3 {
				t.Run(fmt.Sprintf("%s in parts of %d, %d", name, line, off), func(t *testing.T) {
					t.Parallel()
					if got, err := (scanSizes{8 << 10, line, scanPiece, testOverlap}).reader(t.Context(), "a.json", strings.NewReader(strings.Repeat("é", off)+s), 0, nil); err != nil || !got.bad {
						t.Errorf("%+v %v", got, err)
					}
				})
			}
		}
	}
	clean := strings.Repeat(`"password":"required","token":"string","a":"password: must be long",`, 200)
	for _, line := range []int{8 << 10, 12<<10 + 5, scanLine} {
		t.Run(fmt.Sprintf("clean in parts of %d", line), func(t *testing.T) {
			t.Parallel()
			if got, err := (scanSizes{8 << 10, line, scanPiece, testOverlap}).reader(t.Context(), "a.json", strings.NewReader(clean), 0, nil); err != nil || got.bad {
				t.Errorf("%+v %v", got, err)
			}
		})
	}
	// Nobody can say which column a part of a row is in.
	row := "user,password\n" + strings.Repeat("a", 100) + "," + strings.Repeat("b ", 6_000) + "\nx,y\n"
	if got, err := (scanSizes{4 << 10, 4 << 10, scanPiece, testOverlap}).reader(t.Context(), "a.csv", strings.NewReader(row), 0, nil); !got.bad && !errors.Is(err, ErrUnfinished) {
		t.Errorf("a row that is too long: %+v %v", got, err)
	}
}

func TestScanStops(t *testing.T) {
	t.Parallel()
	broken := errors.New("broken")
	for _, name := range []string{"a.md", "a.docx", "a.pdf"} {
		if _, _, _, err := ScanReader(t.Context(), name, io.MultiReader(strings.NewReader("words"), iotest.ErrReader(broken)), 9); !errors.Is(err, broken) {
			t.Errorf("%s: %v", name, err)
		}
		ctx, stop := gocontext.WithCancel(t.Context())
		stop()
		if _, _, _, err := ScanReader(ctx, name, strings.NewReader("words"), 5); !errors.Is(err, gocontext.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestScanOwn(t *testing.T) {
	t.Parallel()
	own := func(s string) int { return strings.Index(s, "INTERNAL-7") }
	for _, w := range windows {
		for _, before := range []int{0, 1, 5000} {
			s := strings.Repeat("a line\n", before) + "see INTERNAL-7\n" + strings.Repeat("a line\n", 1000)
			got, err := scanSizes{w, scanLine, 2 * w, testOverlap}.reader(t.Context(), "a.md", strings.NewReader(s), 0, own)
			if err != nil || got.detail != fmt.Sprintf("own pattern, line %d", before+1) {
				t.Errorf("%d lines before, window %d: %+v %v", before, w, got, err)
			}
		}
	}
	b := officeFile(t, "word/document.xml", wordText("hello"), "word/comments.xml", wordText("INTERNAL-7"))
	if x, err := Inspect(t.Context(), "a.docx", bytes.NewReader(b), int64(len(b)), own); err != nil || !x.Bad || x.SHA256 != "" {
		t.Errorf("%+v %v", x, err)
	}
	if x, err := Inspect(t.Context(), "a.docx", bytes.NewReader(b), int64(len(b)), nil); err != nil || x.Bad || x.SHA256 != Hash(b) || x.Bytes != int64(len(b)) {
		t.Errorf("%+v %v", x, err)
	}
}

func TestScanRandomText(t *testing.T) {
	t.Parallel()
	parts := []string{"Password", "Mật khẩu", ":", "|", "\n", " ", "Abc@12345", "<tr>", "<td>", "</td>", "</tr>", ",", "\"", "'", "=", "token", "x1", "---", "## ", "-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----", "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIB", "...", "a b", "\t", ">", "\r\n", "</table>", "123456"}
	for seed := range uint64(8) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(1, seed))
			for range 200 {
				var b strings.Builder
				for range 1 + r.IntN(40) {
					b.WriteString(parts[r.IntN(len(parts))])
				}
				s, name := b.String(), []string{"a.md", "a.csv", "a.tsv"}[r.IntN(3)]
				want := scanWhole(name, []byte(s))
				for _, w := range []int{1, 17, 64} {
					if got, err := (scanSizes{w, scanLine, 2 * w, testOverlap}).reader(t.Context(), name, strings.NewReader(s), 0, nil); err != nil || want.bad && !got.bad {
						t.Fatalf("%s %q with a window of %d: %+v %v, want %+v", name, s, w, got, err, want)
					}
				}
			}
		})
	}
}

func BenchmarkScan(b *testing.B) {
	for name, s := range map[string]string{
		"ascii":      "The service writes one record for each order and sends it to the next step.\n",
		"vietnamese": "Quy trình của khách hàng được mô tả trong tài liệu, không có gì khác biệt so với kế hoạch.\n",
		"labels":     "Quy trình của token và mật khẩu được mô tả trong tài liệu, key và secret.\n",
	} {
		b.Run(name, func(b *testing.B) {
			const size = 32 << 20
			b.SetBytes(size)
			for b.Loop() {
				if _, bad, _, err := ScanReader(b.Context(), "a.md", io.LimitReader(&loop{s: s}, size), size); bad || err != nil {
					b.Fatal(bad, err)
				}
			}
		})
	}
}
