package knowledge

import (
	"bytes"
	gocontext "context" // context is a constant of this package
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"missioncontrol/internal/disk"
	"missioncontrol/internal/extract"
)

// ErrUnfinished says that a file could not be searched for secrets to its end. Such a file is
// refused: nobody knows what the rest holds.
var ErrUnfinished = errors.New("the file could not be searched for secrets to its end")

const (
	scanWindow  = 4 << 20   // text that is searched at one time
	scanOverlap = 64 << 10  // of it that is searched again with what follows, and at least keyLines lines
	scanLine    = 4 << 20   // a longer line is searched in parts
	scanPiece   = 512 << 10 // of a window, for one processor
	scanHold    = 8 << 20   // the most that is searched again
)

type scanKey struct{ sum, ext string }

type scanned struct {
	detail         string
	bad, unscanned bool
}

// scans remembers results by content: one file is looked at when it is chosen, again when
// it is packed and again when it is unpacked, and nobody has to trust the first look.
var scans = struct {
	sync.Mutex
	m map[scanKey]scanned
}{m: map[scanKey]scanned{}}

const maxScans = 100_000

// recall gives the result for a content with this hash that this program searched before.
func recall(name, sum string) (r scanned, ok bool) {
	scans.Lock()
	defer scans.Unlock()
	r, ok = scans.m[scanKey{sum, ext(name)}]
	return r, ok
}

func remember(name, sum string, r scanned) {
	scans.Lock()
	defer scans.Unlock()
	if len(scans.m) >= maxScans {
		clear(scans.m)
	}
	scans.m[scanKey{sum, ext(name)}] = r
}

// Scan is SecretContent that also says when the content could not be searched.
func Scan(name string, b []byte) (detail string, bad, unscanned bool) {
	sum := Hash(b)
	r, ok := recall(name, sum)
	if !ok {
		var err error
		r, err = normalScan.file(gocontext.Background(), name, bytes.NewReader(b), int64(len(b)), nil)
		if err != nil {
			r.unscanned = !r.bad
		}
		remember(name, sum, r)
	}
	return r.detail, r.bad, r.unscanned
}

// ScanReader is Scan for a file of any size. It holds only a small part in memory and reads r
// to the end unless it finds something. After an error the file counts as refused: what was
// read says nothing about the rest. An Office file that is no io.ReaderAt goes through a
// temporary file that nobody else can read.
func ScanReader(ctx gocontext.Context, name string, r io.Reader, size int64) (detail string, bad, unscanned bool, err error) {
	x, err := normalScan.reader(ctx, name, r, size, nil)
	return x.detail, x.bad, x.unscanned, err
}

// ScanFile is ScanReader for a file that can be read at any place.
func ScanFile(ctx gocontext.Context, name string, f io.ReaderAt, size int64) (detail string, bad, unscanned bool, err error) {
	return ScanOwn(ctx, name, f, size, nil)
}

// ScanOwn is ScanFile that also asks own about the text. own returns where a match begins, or
// -1. It gets the text in windows that overlap; a match longer than that may be missed.
func ScanOwn(ctx gocontext.Context, name string, f io.ReaderAt, size int64, own func(text string) int) (detail string, bad, unscanned bool, err error) {
	x, err := normalScan.file(ctx, name, f, size, own)
	return x.detail, x.bad, x.unscanned, err
}

// scanSizes are variables of a scan, so that tests can put the edges anywhere.
type scanSizes struct{ window, line, piece, overlap int }

var normalScan = scanSizes{scanWindow, scanLine, scanPiece, scanOverlap}

func (z scanSizes) reader(ctx gocontext.Context, name string, r io.Reader, size int64, own func(string) int) (out scanned, err error) {
	if f, ok := r.(io.ReaderAt); ok && IsOffice(name) {
		return z.file(ctx, name, f, size, own)
	}
	switch {
	case IsOffice(name):
		return z.spooled(ctx, name, r, own)
	case !IsText(name) && Mime(name) != "":
		_, err := io.Copy(io.Discard, reading{ctx, r})
		return scanned{unscanned: true}, err
	}
	var d decoder
	t := newTextScan(name, z, own)
	b := make([]byte, min(1<<20, max(z.window, 1)))
	for {
		n, err := io.ReadFull(reading{ctx, r}, b)
		end := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !end {
			return out, err
		}
		if _, stop := t.WriteString(d.next(b[:n], end)); stop != nil || end {
			break
		}
	}
	h, err := t.end()
	if h != nil {
		return scanned{detail: fmt.Sprintf("%s, line %d", h.kind, h.from+1), bad: true}, nil
	}
	return scanned{unscanned: d.odd}, err
}

func (z scanSizes) file(ctx gocontext.Context, name string, f io.ReaderAt, size int64, own func(string) int) (out scanned, err error) {
	if !IsOffice(name) {
		return z.reader(ctx, name, io.NewSectionReader(f, 0, size), size, own)
	}
	t := newTextScan(name, z, own)
	mainErr := extract.OfficeTo(ctx, f, size, t)
	h, err := t.end()
	if h != nil {
		return scanned{detail: fmt.Sprintf("%s, line %d", h.kind, h.from+1), bad: true}, nil
	}
	if err = errors.Join(err, unfinished(ctx, mainErr)); err != nil {
		return out, err
	}
	t = newTextScan(name, z, own)
	all, restErr := extract.OfficeRestTo(ctx, f, size, t)
	h, err = t.end()
	if h != nil {
		return scanned{detail: h.kind + ", in deleted or hidden text, a comment, header, note or link", bad: true}, nil
	}
	if err = errors.Join(err, unfinished(ctx, restErr)); err != nil {
		return out, err
	}
	return scanned{unscanned: mainErr != nil || restErr != nil || !all}, nil
}

// unfinished tells a document that is too large to be read from one that is damaged. The
// second is like a picture: nobody can read it, and it is marked.
func unfinished(ctx gocontext.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, extract.ErrLarge) || errors.Is(err, extract.ErrDisk) {
		return fmt.Errorf("%w: %w", ErrUnfinished, err)
	}
	return nil
}

func (z scanSizes) spooled(ctx gocontext.Context, name string, r io.Reader, own func(string) int) (out scanned, err error) {
	const small = 8 << 20
	b, err := io.ReadAll(io.LimitReader(reading{ctx, r}, small))
	if err != nil {
		return out, err
	}
	if len(b) < small {
		return z.file(ctx, name, bytes.NewReader(b), int64(len(b)), own)
	}
	f, err := disk.CreateTemp()
	if err != nil {
		return out, err
	}
	defer f.Close()
	size, err := io.Copy(f, io.MultiReader(bytes.NewReader(b), reading{ctx, r}))
	if err != nil {
		return out, err
	}
	return z.file(ctx, name, f, size, own)
}

// reading stops when nobody waits any more.
type reading struct {
	ctx gocontext.Context
	r   io.Reader
}

func (r reading) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// decoder is Text for a file that comes in parts.
type decoder struct {
	begun  bool
	big    bool // UTF-16, the higher byte first
	wide   bool // UTF-16
	broken bool // the text so far ends with a byte that is no text
	odd    bool // something is no readable text
	held   []byte
}

func (d *decoder) next(b []byte, end bool) string {
	if len(d.held) > 0 {
		b = append(d.held, b...)
		d.held = nil
	}
	if !d.begun {
		if len(b) < 3 && !end {
			d.held = slices.Clone(b)
			return ""
		}
		d.begun = true
		switch {
		case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
			b = b[3:]
		case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
			d.wide, b = true, b[2:]
		case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
			d.wide, d.big, b = true, true, b[2:]
		}
	}
	if d.wide {
		u := make([]uint16, 0, len(b)/2+1)
		for ; len(b) >= 2; b = b[2:] {
			x, y := uint16(b[0]), uint16(b[1])
			if d.big {
				x, y = y, x
			}
			u = append(u, y<<8|x)
		}
		if end {
			d.odd = d.odd || len(b) > 0
			return strings.ReplaceAll(string(utf16.Decode(u)), "\x00", "")
		}
		d.held = slices.Clone(b)
		if n := len(u); n > 0 && u[n-1] >= 0xD800 && u[n-1] < 0xDC00 { // the other half follows
			x, y := byte(u[n-1]), byte(u[n-1]>>8)
			if d.big {
				x, y = y, x
			}
			d.held, u = append([]byte{x, y}, d.held...), u[:n-1]
		}
		return strings.ReplaceAll(string(utf16.Decode(u)), "\x00", "")
	}
	if !end {
		for n := 1; n < utf8.UTFMax && n <= len(b); n++ {
			if at := len(b) - n; utf8.RuneStart(b[at]) {
				if !utf8.FullRune(b[at:]) {
					d.held, b = slices.Clone(b[at:]), b[:at]
				}
				break
			}
		}
	}
	if len(b) == 0 {
		return ""
	}
	first, n := utf8.DecodeRune(b)
	join := d.broken && first == utf8.RuneError && n <= 1
	last, n := utf8.DecodeLastRune(b)
	d.broken = last == utf8.RuneError && n <= 1
	s := string(b)
	if !utf8.ValidString(s) {
		d.odd = true
		if s = strings.ToValidUTF8(s, "\uFFFD"); join { // a run of such bytes is one mark
			s = strings.TrimPrefix(s, "\uFFFD")
		}
	}
	if strings.IndexByte(s, 0) >= 0 {
		d.odd = true
		s = strings.ReplaceAll(s, "\x00", "")
	}
	return s
}

// textScan finds the first of the hits of a text that comes in parts. It must find what hits
// finds in the whole text; TestScanWindows compares the two.
type textScan struct {
	scanSizes
	name string
	own  func(string) int
	buf  []byte // not searched yet; a whole number of characters
	line int    // of its beginning
	done bool

	lone lone // see lone

	labels *labeler
	html   htmlRows
	any    bool // a line could hold a secret with a name

	keep   keeper
	lines  []string // for shapes
	origin []int
	size   int

	ownText []byte // for own
	ownLine int
	ownNew  int // bytes of it that own did not see

	// Of a line that is searched in parts.
	long     bool
	lap      int    // bytes of buf that belong to the part before too
	cols     bool   // it is in a table with secrets
	warm     bool   // it could hold a secret
	key      string // a part of it with the beginning or end of a private key
	before   string // the part before, if it was not kept
	lastWarm bool   // the part before could hold a secret

	best, table *hit
	rank        int
	ownHit      *hit
}

func newTextScan(name string, z scanSizes, own func(string) int) *textScan {
	return &textScan{scanSizes: z, name: name, own: own, keep: newKeeper()}
}

var errFound = errors.New("found")

func (t *textScan) Write(p []byte) (int, error) { return t.WriteString(string(p)) }

// WriteString takes whole characters. It fails when the first hit is known.
func (t *textScan) WriteString(s string) (int, error) {
	if t.done {
		return 0, errFound
	}
	t.lone.add(s)
	t.buf = append(t.buf, s...)
	if len(t.buf) >= t.window {
		t.run(false)
	}
	if t.over() {
		t.done = true
		return len(s), errFound
	}
	return len(s), nil
}

// over says that nothing before the best hit can be found any more.
func (t *textScan) over() bool {
	return t.best != nil && t.line > t.best.from+keyLines || t.ownHit != nil
}

// end returns the first hit, or nil if there is none.
func (t *textScan) end() (*hit, error) {
	if !t.done {
		t.run(true)
	}
	t.shape(true)
	t.asked(true)
	if h := t.lone.hit(); h != nil {
		t.found(*h, 0)
	}
	if t.table != nil && t.any {
		t.found(*t.table, 2)
	}
	switch {
	case t.best != nil:
		return t.best, nil
	case t.ownHit != nil:
		return t.ownHit, nil
	case t.html.lost, t.labels != nil && t.labels.lost:
		return nil, fmt.Errorf("%w: a table has a row that is too long", ErrUnfinished)
	}
	return nil, nil
}

// found keeps the hit that hits would list first.
func (t *textScan) found(h hit, rank int) {
	if t.best == nil || h.from < t.best.from || h.from == t.best.from && rank < t.rank {
		t.best, t.rank = &h, rank
	}
}

// run searches the lines that are complete.
func (t *textScan) run(end bool) {
	for {
		if t.long {
			n := bytes.IndexByte(t.buf[t.lap:], '\n')
			switch step := max(1, t.scanSizes.line/4); {
			case n >= 0:
				t.part(string(t.buf[:t.lap+n]), true, true)
				t.drop(t.lap + n + 1)
				t.long, t.lap = false, 0
			case end:
				t.part(string(t.buf), true, false)
				t.drop(len(t.buf))
				return
			case len(t.buf)-t.lap >= step:
				cut := t.lap + step
				for cut < len(t.buf) && !utf8.RuneStart(t.buf[cut]) {
					cut++
				}
				t.part(string(t.buf[:cut]), false, false)
				again := max(0, cut-t.overlap)
				for !utf8.RuneStart(t.buf[again]) {
					again++
				}
				t.drop(again)
				t.lap = cut - again
			default:
				return
			}
			continue
		}
		if n := bytes.LastIndexByte(t.buf, '\n'); n >= 0 && !end {
			t.batch(string(t.buf[:n+1]), false)
			t.drop(n + 1)
		}
		if end {
			t.batch(string(t.buf), true)
			t.drop(len(t.buf))
			return
		}
		if len(t.buf) < t.scanSizes.line {
			return
		}
		t.long, t.lap = true, 0
	}
}

func (t *textScan) drop(n int) { t.buf = append(t.buf[:0], t.buf[n:]...) }

func (t *textScan) labeler(first string) *labeler {
	if t.labels == nil {
		t.labels = newLabeler(t.name, first)
	}
	return t.labels
}

const batchLines = 1 << 16 // so that empty lines do not fill the memory

// batch searches whole lines. Without end, s ends with a line break.
func (t *textScan) batch(s string, end bool) {
	t.ask(s)
	for s != "" || end {
		n, count := len(s), strings.Count(s, "\n")
		if count > batchLines {
			n = 0
			for range batchLines {
				n += strings.IndexByte(s[n:], '\n') + 1
			}
		}
		last := end && n == len(s)
		t.search(s[:n], last)
		if s = s[n:]; last {
			return
		}
	}
}

func (t *textScan) search(s string, end bool) {
	lines := strings.Split(s, "\n")
	if !end {
		lines = lines[:len(lines)-1]
	}
	x := t.labeler(lines[0])
	warm, looks := make([]bool, len(lines)), make([]*lineLook, len(lines))
	all := len(x.t.cols) > 0 // every line is a row of a table with secrets
	work := func(from, to int) {
		for i := from; i < to; i++ {
			if warm[i] = hot(lines[i]); warm[i] || all {
				looks[i] = x.look(lines[i])
			}
		}
	}
	if n := runtime.GOMAXPROCS(0); len(s) < 64<<10 || n == 1 {
		work(0, len(lines))
	} else {
		var wg sync.WaitGroup
		step := max(1, len(lines)/(4*n))
		next := make(chan int, len(lines)/step+1)
		for i := 0; i < len(lines); i += step {
			next <- i
		}
		close(next)
		for range n {
			wg.Go(func() {
				for i := range next {
					work(i, min(i+step, len(lines)))
				}
			})
		}
		wg.Wait()
	}
	for i, l := range lines {
		t.any = t.any || warm[i]
		if t.keep.next(l, warm[i]) {
			t.take(l, t.line+i)
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() { t.shape(false) })
	wg.Go(func() { t.rows(s, end) })
	var first *hit
	for i, l := range lines {
		if kind := x.next(l, warm[i], looks[i]); kind != "" && first == nil {
			first = &hit{t.line + i, t.line + i, kind}
		}
	}
	wg.Wait()
	if first != nil {
		t.found(*first, 3)
	}
	t.line += len(lines)
}

func (t *textScan) rows(s string, end bool) {
	t.html.feed(s, end)
	if len(t.html.out) > 0 && t.table == nil {
		t.table = &t.html.out[0]
	}
	t.html.out = nil
}

// take keeps a line for shapes, or a part of one.
func (t *textScan) take(l string, at int) {
	t.lines, t.origin, t.size = append(t.lines, l), append(t.origin, at), t.size+len(l)+1
}

// shape searches the lines that were taken when they are enough. It keeps the last ones for
// the next time, and all from where a hit begins that could go on.
func (t *textScan) shape(end bool) {
	if len(t.lines) == 0 || t.size < t.window && !end {
		return
	}
	hits, open, first := shapesAtOnce(t.lines, t.origin, t.piece, t.overlap)
	from := before(t.lines, len(t.lines), t.overlap)
	size := 0
	for _, l := range t.lines[from:] {
		size += len(l) + 1
	}
	for first >= 0 && from > first && size < scanHold {
		from--
		size += len(t.lines[from]) + 1
	}
	for i, h := range hits {
		if end || !open[i] || from > first { // else it is looked at again
			t.found(h, 1)
		}
	}
	t.lines, t.origin, t.size = slices.Clone(t.lines[from:]), slices.Clone(t.origin[from:]), 0
}

// before returns the line from which on a text has to be searched again with what follows at.
func before(lines []string, at, overlap int) int {
	for n, size := 0, 0; at > 0 && (n < keyLines || size < overlap) && size < scanHold/2; n++ {
		at--
		size += len(lines[at]) + 1
	}
	return at
}

// shapesAtOnce is shapesOf with one piece for each processor. The pieces overlap like windows.
func shapesAtOnce(lines []string, origin []int, piece, overlap int) (out []hit, open []bool, first int) {
	size := 0
	for _, l := range lines {
		size += len(l) + 1
	}
	if size < 2*piece {
		return shapesOf(lines, origin)
	}
	type part struct {
		from, to int
		hits     []hit
		open     []bool
		first    int
	}
	parts, fill := []*part{{}}, 0
	for i, l := range lines {
		if fill += len(l) + 1; fill >= piece && i+1 < len(lines) {
			parts[len(parts)-1].to = i + 1
			parts, fill = append(parts, &part{from: before(lines, i+1, overlap)}), 0
		}
	}
	parts[len(parts)-1].to = len(lines)
	var wg sync.WaitGroup
	turn := make(chan struct{}, runtime.GOMAXPROCS(0))
	for _, p := range parts {
		wg.Go(func() {
			turn <- struct{}{}
			p.hits, p.open, p.first = shapesOf(lines[p.from:p.to], origin[p.from:p.to])
			<-turn
		})
	}
	wg.Wait()
	for i, p := range parts {
		if last := i == len(parts)-1; !last && p.first >= 0 {
			return shapesOf(lines, origin) // what follows may make another hit of it
		} else if last {
			if first = p.first; first >= 0 {
				first += p.from
			}
		}
		out, open = append(out, p.hits...), append(open, p.open...)
	}
	return out, open, first
}

// part searches a piece of a line that is too long to be searched whole. Its first lap bytes
// were in the piece before. full says that the line has an end.
func (t *textScan) part(s string, last, full bool) {
	x := t.labeler(s)
	fresh := s[t.lap:]
	if t.lap == 0 {
		t.cols, t.warm, t.key, t.before, t.lastWarm = len(x.t.cols) > 0, false, "", "", false
	}
	text := fresh
	if full {
		text += "\n"
	}
	t.ask(text)
	t.rows(text, last && !full)
	warm := hot(s)
	t.any, t.warm = t.any || warm, t.warm || warm
	if warm && strings.Contains(strings.ToUpper(s), "PRIVATE KEY") {
		t.key = s
	}
	if warm || t.lastWarm || t.keep.line <= t.keep.until {
		if t.before != "" {
			t.take(";", gapLine)
			t.take(t.before, t.line)
		}
		t.take(fresh, t.line)
		t.before = ""
	} else {
		t.before = strings.ToValidUTF8(fresh[max(0, len(fresh)-t.overlap):], "")
	}
	t.lastWarm = warm
	if warm || t.cols || x.waiting > 0 {
		look := s
		if !last {
			look += " . ." // so that a value that is cut is not taken for one word
		}
		o := x.look(look)
		o.part = true
		if o.cells != nil && (t.cols || len(o.row.heads) > 0) {
			x.lost = true
		}
		if kind := x.next(s, true, o); kind != "" {
			t.found(hit{t.line, t.line, kind}, 3)
		}
	}
	t.shape(false)
	if last {
		t.keep.next(t.key, t.warm)
		t.line++
	}
}

// ask gives the text to own.
func (t *textScan) ask(s string) {
	if t.own == nil || t.ownHit != nil {
		return
	}
	t.ownText, t.ownNew = append(t.ownText, s...), t.ownNew+len(s)
	if t.ownNew >= t.window {
		t.asked(false)
	}
}

func (t *textScan) asked(end bool) {
	if t.own == nil || t.ownHit != nil || t.ownNew == 0 {
		return
	}
	s := string(t.ownText)
	if at := t.own(s); at >= 0 {
		line := t.ownLine + strings.Count(s[:at], "\n")
		t.ownHit = &hit{line, line, "own pattern"}
		return
	}
	from := len(s)
	for n := 0; !end && from > 0 && (n < keyLines || len(s)-from < t.overlap) && len(s)-from < scanHold/2; n++ {
		from = strings.LastIndexByte(s[:from-1], '\n') + 1
	}
	if len(s)-from > scanHold { // one line that does not end
		for from = len(s) - t.overlap; !utf8.RuneStart(s[from]); from++ {
		}
	}
	t.ownLine += strings.Count(s[:from], "\n")
	t.ownText, t.ownNew = append(t.ownText[:0], s[from:]...), 0
}

// lone finds a text that is nothing but one long value without words.
type lone struct {
	text  []byte
	line  int
	after bool // white space followed
	no    bool
}

func (l *lone) add(s string) {
	for i := 0; i < len(s) && !l.no; {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case !unicode.IsSpace(r):
			if l.text = append(l.text, s[i:i+n]...); l.after || len(l.text) > 4096 {
				l.no = true
			}
		case len(l.text) > 0:
			l.after = true
		case r == '\n':
			l.line++
		}
		i += n
	}
}

func (l *lone) hit() *hit {
	if l.no || !random(string(l.text)) {
		return nil
	}
	return &hit{l.line, l.line, kindLone}
}

// summer counts and hashes what goes through, and keeps the beginning for the title.
type summer struct {
	h    hash.Hash
	n    int64
	head []byte
}

func newSummer() *summer { return &summer{h: sha256.New()} }

func (s *summer) sum() string { return hex.EncodeToString(s.h.Sum(nil)) }

const headSize = 16 << 10 // what Title looks at

func (s *summer) Write(p []byte) (int, error) {
	s.n += int64(len(p))
	if len(s.head) < headSize {
		s.head = append(s.head, p[:min(len(p), headSize-len(s.head))]...)
	}
	return s.h.Write(p)
}

// Inspected is what one reading of a file tells.
type Inspected struct {
	Doc
	Detail string // of the secret
	Bad    bool
}

// Inspect searches a file for secrets, asks own too, and hashes it. The hash is that of what
// was searched, or empty if a secret was found.
func Inspect(ctx gocontext.Context, name string, f io.ReaderAt, size int64, own func(string) int) (out Inspected, err error) {
	out.Path = name
	s := newSummer()
	var r scanned
	if IsOffice(name) { // it is not read from the beginning to the end, so it may change meanwhile
		whole := func(to io.Writer) error {
			_, err := io.Copy(to, reading{ctx, io.NewSectionReader(f, 0, size)})
			return err
		}
		if err = whole(s); err != nil {
			return out, err
		}
		if r, err = normalScan.file(ctx, name, f, size, own); err == nil && !r.bad {
			again := newSummer()
			if err = whole(again); err == nil && again.sum() != s.sum() {
				err = errors.New("the file changes just now")
			}
		}
	} else {
		return InspectReader(ctx, name, io.NewSectionReader(f, 0, size), size, own)
	}
	if err != nil || r.bad {
		out.Detail, out.Bad = r.detail, r.bad
		return out, err
	}
	return s.inspected(name, r), nil
}

// InspectReader is Inspect for a content that is read once.
func InspectReader(ctx gocontext.Context, name string, f io.Reader, size int64, own func(string) int) (out Inspected, err error) {
	s := newSummer()
	r, err := normalScan.reader(ctx, name, struct{ io.Reader }{io.TeeReader(f, s)}, size, own)
	if err != nil || r.bad {
		return Inspected{Doc: Doc{Path: name}, Detail: r.detail, Bad: r.bad}, err
	}
	return s.inspected(name, r), nil
}

func (s *summer) inspected(name string, r scanned) Inspected {
	sum := s.sum()
	remember(name, sum, r)
	return Inspected{Doc: Doc{Path: name, Title: Title(name, s.head), Bytes: s.n, SHA256: sum, Unscanned: r.unscanned}}
}
