package knowindex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/bits"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	defaultHits   = 20
	maxHits       = 50
	bestLines     = 3 // of one file
	maxQuery      = 1000
	maxWords      = 32
	overlap       = 8 << 10 // read again before a place inside a line, so that no word is cut
	batchFiles    = 64
	batchBytes    = checkEvery
	snippetBefore = 120
	snippetAfter  = 200
	snippetAround = 4 << 10 // looked at for secrets around a snippet
	longLine      = 8 << 10 // a hit in a longer line also says where in the line it is
)

// WithoutAccents is SearchResult.Matched when the words were found only without their accents.
const WithoutAccents = "without_accents"

// Query asks for files that hold every word of Text.
type Query struct {
	Text   string
	Path   string // a file or folder in the sources, or "" for all
	Cursor string // Next of the page before
	Limit  int    // 1 to 50 hits; 0 means 20
}

// Hit is one of the best lines of a file.
type Hit struct {
	Path    string `json:"path"`
	Line    int64  `json:"line"`
	Offset  int64  `json:"offset,omitempty"` // in a very long line: bytes from its start, for Read
	Heading string `json:"heading"`          // the nearest one above
	Snippet string `json:"snippet"`
	More    int64  `json:"more,omitempty"` // at the last hit of a file: how many other lines match
}

// SearchResult is a page of hits. If Next is not empty there is more to search. If Next is empty
// and Complete is false, files were passed over because they are not indexed yet or a source
// is not there.
type SearchResult struct {
	Hits          []Hit    `json:"hits"`
	Complete      bool     `json:"complete"`
	Indexing      Indexing `json:"indexing"`
	Skipped       int      `json:"skipped"`                  // files that hold a secret, could not be checked, or are links
	NotSearchable int      `json:"not_searchable,omitempty"` // files without text, such as pictures
	Unavailable   []string `json:"unavailable,omitempty"`    // sources that cannot be opened
	Next          string   `json:"next,omitempty"`
	Matched       string   `json:"matched,omitempty"`
}

// top is a line that matches.
type top struct {
	Line  int64 `json:"l"`
	Off   int64 `json:"o"` // of the first match in it
	Score int   `json:"s"`
}

// progress is what is known about a file that is searched in part.
type progress struct {
	Seg      int    `json:"g,omitempty"` // the next one
	Words    uint32 `json:"w,omitempty"` // found so far
	Tops     []top  `json:"t,omitempty"`
	Count    int64  `json:"c,omitempty"`  // lines that match
	Carry    uint32 `json:"cw,omitempty"` // words in a line that is not at its end
	CarryOff int64  `json:"co,omitempty"`
	Shown    int    `json:"n,omitempty"` // of Tops, after the last segment
}

type searchCursor struct {
	ID     string   `json:"q"`
	At     place    `json:"p"`
	Plain  bool     `json:"a,omitempty"` // the second pass, without accents
	Found  bool     `json:"f,omitempty"`
	Gap    bool     `json:"i,omitempty"` // a file was passed over that was not ready
	InFile progress `json:"m"`
}

// matcher finds the words of a query in folded text.
type matcher struct {
	form   *folding
	words  [][]byte
	phrase []byte
}

func (m *matcher) all() uint32 { return uint32(1<<len(m.words) - 1) }

func newMatcher(form *folding, words []string) *matcher {
	m := &matcher{form: form}
	for _, w := range words {
		b := form.fold(nil, []byte(w))
		if len(b) > 0 && !slices.ContainsFunc(m.words, func(o []byte) bool { return bytes.Equal(o, b) }) {
			m.words = append(m.words, b)
		}
	}
	m.phrase = bytes.Join(m.words, []byte(" "))
	return m
}

func parseQuery(text string) (exact, plain *matcher, err error) {
	if utf8.RuneCountInString(text) > maxQuery {
		return nil, nil, fmt.Errorf("%w: it has more than %d characters", ErrQuery, maxQuery)
	}
	words := strings.Fields(strings.ToValidUTF8(text, " "))
	plain = newMatcher(plainForm(), words)
	if len(plain.words) == 0 {
		return nil, nil, fmt.Errorf("%w: it has no words", ErrQuery)
	}
	exact = newMatcher(exactForm(), words)
	if max(len(plain.words), len(exact.words)) > maxWords-1 {
		return nil, nil, fmt.Errorf("%w: it has more than %d words", ErrQuery, maxWords-1)
	}
	if slices.EqualFunc(exact.words, plain.words, bytes.Equal) {
		return nil, plain, nil // no accents: one pass finds both forms
	}
	return exact, plain, nil
}

// found is the result of one segment.
type found struct {
	words      uint32
	tops       []top
	count      int64
	head, tail uint32 // words in the line that began before, and in the one that goes on
	headOff    int64
	tailOff    int64
	through    bool // the segment is a part of one line
}

// scan searches a part of a file. raw begins at off, in line number line. headMid and tailMid
// say that its first and last line are incomplete. buf is used again.
func (m *matcher) scan(raw []byte, off, line int64, headMid, tailMid bool, buf []byte) (out found, _ []byte) {
	b := m.form.fold(buf[:0], raw)
	out.through = headMid && tailMid && bytes.IndexByte(raw, '\n') < 0
	next := make([]int, len(m.words))
	seek := func(i, from int) {
		if next[i] = len(b); from < len(b) {
			if n := m.form.index(b[from:], m.words[i]); n >= 0 {
				next[i] = from + n
			}
		}
	}
	for i := range next {
		seek(i, 0)
	}
	at, n := 0, int64(0)       // in b: a line start and its number, from 0
	rawAt, rawN := 0, int64(0) // the same in raw, only as far as it was needed
	origin := func(ls, p int) int64 {
		for ; rawN < n; rawN++ {
			rawAt += bytes.IndexByte(raw[rawAt:], '\n') + 1
		}
		return off + int64(rawAt+m.form.origin(raw[rawAt:], p-ls))
	}
	for {
		p := slices.Min(next)
		if p >= len(b) {
			return out, b
		}
		ls := at + bytes.LastIndexByte(b[at:p], '\n') + 1
		n += int64(bytes.Count(b[at:ls], []byte{'\n'}))
		at = ls
		le := len(b)
		if i := bytes.IndexByte(b[p:], '\n'); i >= 0 {
			le = p + i
		}
		words := uint32(0)
		for i := range next {
			if next[i] < le {
				words |= 1 << i
				seek(i, le)
			}
		}
		switch {
		case ls == 0 && headMid:
			out.head, out.headOff = words, origin(ls, p)
		case le == len(b) && tailMid:
			out.tail, out.tailOff = words, origin(ls, p)
		default:
			out.words |= words
			out.count++
			score := 2 * bits.OnesCount32(words)
			if len(m.words) > 1 && words == m.all() && m.form.index(b[ls:le], m.phrase) >= 0 {
				score++
			}
			if len(out.tops) < bestLines || score > out.tops[bestLines-1].Score {
				out.tops = best(out.tops, top{line + n, origin(ls, p), score})
			}
		}
	}
}

// best adds lines and keeps the best ones; of equal ones the first.
func best(tops []top, more ...top) []top {
	tops = append(tops, more...)
	slices.SortStableFunc(tops, func(a, b top) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		return int(min(1, max(-1, a.Line-b.Line)))
	})
	return tops[:min(len(tops), bestLines)]
}

// add joins the next segment of a file, which begins in line.
func (p *progress) add(f found, line int64, headMid, tailMid bool) {
	p.Seg++
	if headMid {
		if p.Carry == 0 {
			p.CarryOff = f.headOff
		}
		p.Carry |= f.head
		if f.through {
			return
		}
		if p.Carry != 0 {
			p.Words |= p.Carry
			p.Count++
			p.Tops = best(p.Tops, top{line, p.CarryOff, 2 * bits.OnesCount32(p.Carry)})
		}
		p.Carry = 0
	}
	p.Words |= f.words
	p.Count += f.count
	p.Tops = best(p.Tops, f.tops...)
	if tailMid {
		p.Carry, p.CarryOff = f.tail, f.tailOff
	}
}

// part is a segment of a file, and task some of them that one worker takes.
type part struct {
	ref int
	seg int
	out found
	err error
}

type task struct {
	parts []part
	done  chan struct{}
}

type buffers struct{ raw, folded []byte }

func (x *Index) searchPart(m *matcher, r ref, seg int, buf *buffers) (out found, err error) {
	from, end, tailMid := r.e.segment(seg)
	start := from.Off
	if from.Mid {
		start = max(0, start-overlap)
	}
	if end < start || end-start > 4*checkEvery {
		return out, errStale // no catalogue of ours says so
	}
	err = x.withText(r.s, r.e, func(f io.ReaderAt, _ int64) error {
		buf.raw = slices.Grow(buf.raw[:0], int(end-start))[:end-start]
		if err := readAt(f, buf.raw, start); err != nil {
			return err
		}
		raw := buf.raw
		if from.Mid { // only this line, and whole characters
			before := raw[:from.Off-start]
			cut := bytes.LastIndexByte(before, '\n') + 1
			for cut < len(before) && !utf8.RuneStart(raw[cut]) {
				cut++
			}
			raw, start = raw[cut:], start+int64(cut)
		}
		out, buf.folded = m.scan(raw, start, from.Line, from.Mid, tailMid, buf.folded)
		return nil
	})
	return out, err
}

func readAt(f io.ReaderAt, b []byte, off int64) error {
	n, err := f.ReadAt(b, off)
	if n == len(b) {
		return nil
	}
	return err
}

// Search finds files that hold every word and returns their best lines, in the order of the
// sources and paths. It does not refresh. With a cursor it goes on where the page before
// ended; every page gets on by at least one step, however short the time is.
func (x *Index) Search(ctx context.Context, sources []Source, q Query) (*SearchResult, error) {
	end := time.Now().Add(x.budget)
	exact, plain, err := parseQuery(q.Text)
	if err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultHits
	}
	limit = min(limit, maxHits)
	c, err := x.scope(ctx, sources, q.Path)
	if err != nil {
		return nil, err
	}
	defer c.close()
	out := &SearchResult{Hits: []Hit{}, Indexing: c.indexing, Skipped: c.skipped, NotSearchable: c.other, Unavailable: c.unavailable}
	if c.file {
		if err := c.refs[0].e.why(); err != nil {
			return nil, err
		}
	}
	id := c.identity("search", q.Path, string(plain.phrase)+"\n"+norm.NFC.String(q.Text))
	c.refs = slices.DeleteFunc(c.refs, func(r ref) bool { return r.e.Verdict != pending && !r.e.HasText })

	cur := searchCursor{ID: id, Plain: exact == nil, Gap: !c.walked}
	at := 0
	if q.Cursor != "" {
		if err := decodeCursor(q.Cursor, &cur); err != nil {
			return nil, err
		}
		if cur.ID != id || exact == nil && !cur.Plain {
			return nil, ErrCursor
		}
		same := false
		if at, same, err = c.seek(cur.At); err != nil {
			return nil, err
		}
		if !same {
			cur.InFile = progress{}
		} else if m := cur.InFile; m.Seg < 0 || m.Seg > c.refs[at].e.segments() || m.Shown < 0 || m.Shown > len(m.Tops) || len(m.Tops) > bestLines {
			return nil, ErrCursor
		}
	}
	for {
		m := exact
		if cur.Plain {
			m = plain
		}
		run := &searchRun{x: x, c: c, m: m, cur: &cur, out: out, limit: limit, end: end}
		if at, err = run.pass(ctx, at); err != nil {
			return nil, err
		}
		if at < len(c.refs) {
			cur.At = placeOf(c.refs[at])
			out.Next = encodeCursor(cur)
			break
		}
		if cur.Plain || cur.Found {
			break
		}
		cur.Plain, cur.InFile, at = true, progress{}, 0
	}
	if exact != nil && cur.Plain && cur.Found {
		out.Matched = WithoutAccents
	}
	out.Complete = out.Next == "" && !cur.Gap && len(c.unavailable) == 0
	return out, nil
}

// why says why a file cannot be read, or nil.
func (e *entry) why() error {
	switch e.Verdict {
	case pending:
		return ErrNotReady
	case secret:
		return ErrSecret
	case failed, leftOut:
		return ErrNotChecked
	}
	if !e.HasText {
		return ErrNotSearchable
	}
	return nil
}

type searchRun struct {
	x     *Index
	c     *scope
	m     *matcher
	cur   *searchCursor
	out   *SearchResult
	limit int
	end   time.Time
	moved bool // this call did a step
}

// pass searches from the file at on and returns the file that comes next; cur has what is
// known about that one.
func (r *searchRun) pass(ctx context.Context, at int) (int, error) {
	refs, p := r.c.refs, &r.cur.InFile
	if at < len(refs) && p.Seg == refs[at].e.segments() && p.Seg > 0 && p.Shown > 0 { // only its other lines are left
		if !r.show(refs[at]) {
			return at, nil
		}
		at++
		*p = progress{}
	}
	if at >= len(refs) {
		return at, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	var work sync.WaitGroup
	defer work.Wait()
	defer cancel()
	order, tasks := make(chan *task, 2*r.x.workers), make(chan *task)
	work.Go(func() {
		defer close(tasks)
		defer close(order)
		r.feed(at, p.Seg, func(t *task) bool {
			select {
			case order <- t:
			case <-ctx.Done():
				return false
			}
			select {
			case tasks <- t:
			case <-ctx.Done():
				return false
			}
			return true
		})
	})
	for range r.x.workers {
		work.Go(func() {
			buf := &buffers{}
			for t := range tasks {
				for i := range t.parts {
					u := &t.parts[i]
					if u.err = ctx.Err(); u.err == nil {
						u.out, u.err = r.x.searchPart(r.m, refs[u.ref], u.seg, buf)
					}
				}
				close(t.done)
			}
		})
	}
	timer := time.NewTimer(time.Until(r.end))
	defer timer.Stop()
	late := timer.C
	bad := -1 // a file that is given up
	for {
		var t *task
		select {
		case t = <-order:
		case <-ctx.Done():
			return at, ctx.Err()
		}
		if t == nil {
			return len(refs), ctx.Err()
		}
		for waiting := true; waiting; {
			select {
			case <-t.done:
				waiting = false
			case <-ctx.Done():
				return at, ctx.Err()
			case <-late:
				if r.moved {
					return at, nil
				}
				late = nil // the first step is always done
			}
		}
		for _, u := range t.parts {
			if u.ref == bad {
				continue
			}
			if r.moved && (len(r.out.Hits) >= r.limit || !time.Now().Before(r.end)) {
				return at, nil
			}
			e := refs[u.ref].e
			r.moved = true
			if u.err != nil {
				if err := ctx.Err(); err != nil {
					return at, err
				}
				r.passOver(u.err)
				bad, at, *p = u.ref, u.ref+1, progress{}
				continue
			}
			from, _, tailMid := e.segment(u.seg)
			p.add(u.out, from.Line, from.Mid, tailMid)
			at = u.ref
			if p.Seg < e.segments() {
				continue
			}
			if p.Words == r.m.all() && !r.show(refs[at]) {
				return at, nil
			}
			at++
			*p = progress{}
		}
	}
}

// passOver notes a file that could not be searched now. One that is gone, or that the rules
// leave out by now, is no gap.
func (r *searchRun) passOver(err error) {
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errSkipped) {
		r.cur.Gap = true
	}
}

// feed cuts the files into tasks, in order.
func (r *searchRun) feed(at, seg int, send func(*task) bool) {
	t, size := &task{done: make(chan struct{})}, int64(0)
	for i := at; i < len(r.c.refs); i++ {
		e := r.c.refs[i].e
		for ; seg < e.segments(); seg++ {
			from, end, _ := e.segment(seg)
			t.parts = append(t.parts, part{ref: i, seg: seg})
			if size += end - from.Off; size >= batchBytes || len(t.parts) >= batchFiles {
				if !send(t) {
					return
				}
				t, size = &task{done: make(chan struct{})}, 0
			}
		}
		seg = 0
	}
	if len(t.parts) > 0 {
		send(t)
	}
}

// show adds the best lines of a file to the result. It returns false if some do not fit.
func (r *searchRun) show(f ref) bool {
	p := &r.cur.InFile
	hits := []Hit{}
	shown := p.Shown
	err := r.x.withText(f.s, f.e, func(in io.ReaderAt, _ int64) error {
		for ; shown < len(p.Tops) && len(r.out.Hits)+len(hits) < r.limit; shown++ {
			h, err := r.x.hit(f, in, p.Tops[shown])
			if err != nil {
				return err
			}
			if shown == len(p.Tops)-1 {
				h.More = p.Count - int64(len(p.Tops))
			}
			hits = append(hits, h)
		}
		return nil
	})
	if err != nil {
		r.passOver(err)
		return true
	}
	r.moved = true
	r.cur.Found = r.cur.Found || len(hits) > 0
	r.out.Hits = append(r.out.Hits, hits...)
	p.Shown = shown
	return shown == len(p.Tops)
}

func (x *Index) hit(f ref, in io.ReaderAt, t top) (Hit, error) {
	size := f.e.textSize()
	if t.Off < 0 || t.Off > size {
		return Hit{}, errStale
	}
	h := Hit{Path: f.s.abs(f.e.Rel), Line: t.Line}
	from, to := max(0, t.Off-longLine), min(size, t.Off+snippetAround)
	b := make([]byte, to-from)
	if err := readAt(in, b, from); err != nil {
		return h, err
	}
	at := int(t.Off - from)
	begin := 0
	if i := bytes.LastIndexByte(b[:at], '\n'); i >= 0 {
		begin = i + 1
	} else if from > 0 {
		start, err := f.e.lineStart(in, t.Line)
		if err != nil {
			return h, err
		}
		h.Offset = max(0, t.Off-snippetBefore-start)
	}
	stop := len(b)
	if i := bytes.IndexByte(b[at:], '\n'); i >= 0 {
		stop = at + i
	}
	for begin < at && !utf8.RuneStart(b[begin]) {
		begin++
	}
	line := oneText(b[begin:stop])
	left := len(oneText(b[begin:at]))
	if hidden := x.cfg.Hide(line); hidden != line {
		line, left = hidden, 0 // places are not known any more
	}
	lo, hi := max(0, left-snippetBefore), min(len(line), left+snippetAfter)
	for lo > 0 && !utf8.RuneStart(line[lo]) {
		lo--
	}
	for hi < len(line) && !utf8.RuneStart(line[hi]) {
		hi++
	}
	h.Snippet = strings.TrimSpace(line[lo:hi])
	if lo > 0 {
		h.Snippet = "…" + h.Snippet
	}
	if hi < len(line) || int64(stop)+from == to && to < size {
		h.Snippet += "…"
	}
	var err error
	h.Heading, err = x.above(f.e, in, t.Line)
	return h, err
}

// oneText makes valid text of bytes, without what no program shows.
func oneText(b []byte) string {
	return strings.NewReplacer("\x00", "", "\uFEFF", "", "\r", "").Replace(strings.ToValidUTF8(string(b), "\uFFFD"))
}

// above is the heading above a line. If the catalogue does not have it, it is read from the
// check before the line on.
func (x *Index) above(e *entry, in io.ReaderAt, line int64) (string, error) {
	text := ""
	i, found := slices.BinarySearchFunc(e.Heads, line, func(h heading, l int64) int { return int(min(1, max(-1, h.Line-l))) })
	if found {
		i++
	}
	if i > 0 {
		text = e.Heads[i-1].Text
	}
	if e.Rest != nil && line >= e.Rest.Line {
		from := *e.Rest
		if c := e.before(func(c check) bool { return c.Line <= line && !c.Mid }); c.Off > from.Off {
			from = outline{Off: c.Off, Line: c.Line, Fence: c.Fence, Marks: e.Rest.Marks}
			text = c.Head
		}
		err := e.headings(in, from, func(next outline) error {
			if next.Line > line {
				return errStop
			}
			return nil
		}, func(h heading) error {
			if h.Line > line {
				return errStop
			}
			text = h.Text
			return nil
		})
		if err != nil && !errors.Is(err, errStop) {
			return "", err
		}
	}
	return x.cfg.Hide(text), nil
}

// before is the last check for which ok is true; ok must be true for a beginning of them.
func (e *entry) before(ok func(check) bool) check {
	out := check{Line: 1}
	for _, c := range e.Checks {
		if ok(c) {
			out = c
		}
	}
	return out
}

// lineStart returns where a line begins. If there are not that many lines it is ErrRange.
func (e *entry) lineStart(in io.ReaderAt, line int64) (int64, error) {
	if line > e.Lines || line < 1 {
		return 0, ErrRange
	}
	c := e.before(func(c check) bool { return c.Line <= line && !c.Mid })
	buf := make([]byte, 256<<10)
	for c.Line < line {
		b := buf[:min(int64(len(buf)), e.textSize()-c.Off)]
		if len(b) == 0 {
			return 0, ErrRange
		}
		if err := readAt(in, b, c.Off); err != nil {
			return 0, err
		}
		if n := int64(bytes.Count(b, []byte{'\n'})); n < line-c.Line {
			c.Line += n
			c.Off += int64(len(b))
			continue
		}
		for ; c.Line < line; c.Line++ {
			i := bytes.IndexByte(b, '\n') + 1
			b = b[i:]
			c.Off += int64(i)
		}
	}
	return c.Off, nil
}
