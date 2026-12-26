// Package spool is an append-only queue on disk: JSON-lines segments with a persisted
// cursor. It has many writers and one reader.
package spool

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"missioncontrol/internal/collector/ipc"
)

const (
	segmentSuffix  = ".jsonl"
	maxSegmentSize = 8 << 20
	syncInterval   = time.Second
)

// Pos is a place in the spool: a segment number and a byte offset in it.
type Pos struct {
	Segment uint64 `json:"segment"`
	Offset  int64  `json:"offset"`
}

type cursor struct {
	Pos
	Dropped int64 `json:"dropped"`
}

type segment struct {
	id     uint64
	size   int64
	events int64 // events after the cursor
}

type Stats struct {
	Events  int64 // not yet acknowledged
	Bytes   int64
	Dropped int64 // lost because the spool was full, over its lifetime
}

type Spool struct {
	dir      string
	maxBytes int64
	segSize  int64

	mu       sync.Mutex
	segments []*segment // oldest first; the last one is open for writing
	w        *os.File
	cur      cursor
	lastSync time.Time
	closed   bool
	notify   chan struct{}
}

// Open opens or creates a spool. A torn last line, left by a crash, is removed.
func Open(dir string, maxBytes int64) (*Spool, error) {
	if maxBytes <= 0 {
		return nil, errors.New("spool: size limit must be positive")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Spool{dir: dir, maxBytes: maxBytes, segSize: max(min(maxSegmentSize, maxBytes/8), 1), notify: make(chan struct{}, 1)}
	if b, err := os.ReadFile(s.cursorPath()); err == nil {
		// A damaged cursor only means that events are sent again.
		_ = json.Unmarshal(b, &s.cur)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		id, err := strconv.ParseUint(strings.TrimSuffix(e.Name(), segmentSuffix), 10, 64)
		if err != nil || !strings.HasSuffix(e.Name(), segmentSuffix) {
			continue
		}
		if id < s.cur.Segment {
			os.Remove(filepath.Join(dir, e.Name()))
			continue
		}
		s.segments = append(s.segments, &segment{id: id})
	}
	sort.Slice(s.segments, func(i, j int) bool { return s.segments[i].id < s.segments[j].id })
	if len(s.segments) == 0 {
		if err := s.addSegment(s.cur.Segment + 1); err != nil {
			return nil, err
		}
		s.cur.Pos = Pos{Segment: s.segments[0].id}
		return s, s.saveCursor()
	}
	if first := s.segments[0].id; s.cur.Segment != first {
		s.cur.Pos = Pos{Segment: first}
	}
	for i, seg := range s.segments {
		if err := s.load(seg, i == len(s.segments)-1); err != nil {
			return nil, err
		}
	}
	last := s.segments[len(s.segments)-1]
	if s.w, err = os.OpenFile(s.path(last.id), os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
		return nil, err
	}
	s.signal()
	return s, nil
}

func (s *Spool) cursorPath() string { return filepath.Join(s.dir, "cursor.json") }
func (s *Spool) path(id uint64) string {
	return filepath.Join(s.dir, fmt.Sprintf("%020d%s", id, segmentSuffix))
}

// load counts what is left to read in a segment and cuts a torn end.
func (s *Spool) load(seg *segment, last bool) error {
	f, err := os.OpenFile(s.path(seg.id), os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	var from int64
	if seg.id == s.cur.Segment {
		if st, err := f.Stat(); err == nil && s.cur.Offset > st.Size() {
			s.cur.Offset = 0
		}
		from = s.cur.Offset
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return err
	}
	seg.size = from
	r := bufio.NewReaderSize(f, 256<<10)
	var line int64
	for {
		b, err := r.ReadSlice('\n')
		line += int64(len(b))
		if err == nil {
			seg.size += line
			seg.events++
			line = 0
			continue
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if !errors.Is(err, io.EOF) {
			return err
		}
		break
	}
	if line > 0 && last {
		return f.Truncate(seg.size)
	}
	return nil
}

func (s *Spool) addSegment(id uint64) error {
	f, err := os.OpenFile(s.path(id), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if s.w != nil {
		_ = s.w.Sync()
		s.w.Close()
	}
	s.w = f
	s.segments = append(s.segments, &segment{id: id})
	return nil
}

func (s *Spool) saveCursor() error {
	b, _ := json.Marshal(s.cur)
	return ipc.WriteFileAtomic(s.cursorPath(), b, 0o600)
}

func (s *Spool) signal() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// Wait returns a channel that gets a value after an append.
func (s *Spool) Wait() <-chan struct{} { return s.notify }

// Append stores lines. Each must be one JSON document without a newline.
func (s *Spool) Append(lines ...[]byte) error {
	if len(lines) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("spool: closed")
	}
	last := s.segments[len(s.segments)-1]
	if last.size >= s.segSize {
		if err := s.addSegment(last.id + 1); err != nil {
			return err
		}
		last = s.segments[len(s.segments)-1]
	}
	var buf bytes.Buffer
	for _, l := range lines {
		if bytes.IndexByte(l, '\n') >= 0 {
			return errors.New("spool: line contains a newline")
		}
		buf.Write(l)
		buf.WriteByte('\n')
	}
	n, err := s.w.Write(buf.Bytes())
	if err != nil {
		// Remove what was written, so that the next line starts clean.
		if n > 0 {
			_ = os.Truncate(s.path(last.id), last.size)
		}
		return fmt.Errorf("spool: %w", err)
	}
	last.size += int64(n)
	last.events += int64(len(lines))
	if time.Since(s.lastSync) > syncInterval {
		_ = s.w.Sync()
		s.lastSync = time.Now()
	}
	if err := s.enforce(); err != nil {
		return err
	}
	s.signal()
	return nil
}

// enforce drops the oldest segments while the spool is over its limit.
func (s *Spool) enforce() error {
	dropped := false
	for len(s.segments) > 1 && s.sizeOnDisk() > s.maxBytes {
		old := s.segments[0]
		s.cur.Dropped += old.events
		s.segments = s.segments[1:]
		s.cur.Pos = Pos{Segment: s.segments[0].id}
		os.Remove(s.path(old.id))
		dropped = true
	}
	if dropped {
		return s.saveCursor()
	}
	return nil
}

func (s *Spool) sizeOnDisk() (n int64) {
	for _, g := range s.segments {
		n += g.size
	}
	return n
}

// Batch is a run of unacknowledged lines. Ends[i] is the position after Lines[i].
type Batch struct {
	Lines [][]byte
	Ends  []Pos
	// Skip is the position after damaged lines that follow the last line, if any.
	Skip *Pos
}

// Read returns the next lines without removing them.
func (s *Spool) Read(maxLines int, maxBytes int64) (Batch, error) {
	s.mu.Lock()
	pos := s.cur.Pos
	segs := make([]segment, 0, len(s.segments))
	for _, g := range s.segments {
		segs = append(segs, *g)
	}
	s.mu.Unlock()

	var b Batch
	var total int64
	for _, g := range segs {
		if g.id < pos.Segment {
			continue
		}
		if g.id > pos.Segment {
			pos = Pos{Segment: g.id}
		}
		if pos.Offset >= g.size {
			continue
		}
		f, err := os.Open(s.path(g.id))
		if errors.Is(err, os.ErrNotExist) {
			continue // dropped by the size limit in the meantime
		}
		if err != nil {
			return b, err
		}
		done, err := s.readSegment(f, g, &pos, &b, &total, maxLines, maxBytes)
		f.Close()
		if err != nil || done {
			return b, err
		}
	}
	return b, nil
}

func (s *Spool) readSegment(f *os.File, g segment, pos *Pos, b *Batch, total *int64, maxLines int, maxBytes int64) (bool, error) {
	if _, err := f.Seek(pos.Offset, io.SeekStart); err != nil {
		return true, err
	}
	r := bufio.NewReaderSize(io.LimitReader(f, g.size-pos.Offset), 256<<10)
	for {
		if len(b.Lines) >= maxLines {
			return true, nil
		}
		line, err := r.ReadBytes('\n')
		if len(line) == 0 && errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return true, err
		}
		body := bytes.TrimSuffix(line, []byte{'\n'})
		if len(b.Lines) > 0 && *total+int64(len(body)) > maxBytes {
			return true, nil
		}
		pos.Offset += int64(len(line))
		if !json.Valid(body) {
			p := *pos
			b.Skip = &p
			continue
		}
		*total += int64(len(body))
		b.Lines = append(b.Lines, body)
		b.Ends = append(b.Ends, *pos)
		b.Skip = nil
	}
}

// Ack removes everything before pos. n is the number of lines this covers.
func (s *Spool) Ack(pos Pos, n int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pos.Segment < s.cur.Segment || pos.Segment == s.cur.Segment && pos.Offset <= s.cur.Offset {
		return nil // dropped by the size limit in the meantime
	}
	left := int64(n)
	for len(s.segments) > 1 && s.segments[0].id < pos.Segment {
		left -= s.segments[0].events
		os.Remove(s.path(s.segments[0].id))
		s.segments = s.segments[1:]
	}
	first := s.segments[0]
	first.events = max(0, first.events-max(0, left))
	s.cur.Pos = pos
	if len(s.segments) > 1 && pos.Offset >= first.size {
		os.Remove(s.path(first.id))
		s.segments = s.segments[1:]
		s.cur.Pos = Pos{Segment: s.segments[0].id}
	}
	return s.saveCursor()
}

func (s *Spool) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Stats{Dropped: s.cur.Dropped}
	for _, g := range s.segments {
		st.Events += g.events
		st.Bytes += g.size
	}
	st.Bytes -= s.cur.Offset
	return st
}

func (s *Spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return errors.Join(s.w.Sync(), s.w.Close(), s.saveCursor())
}
