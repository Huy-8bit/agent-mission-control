package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	diskspace "missioncontrol/internal/disk"
	kb "missioncontrol/internal/knowledge"
)

// Uploads and exports can have any size. Each one has a record from the beginning, and a
// request waits for its end only for a while.

const (
	knowledgeKept = 24 * time.Hour
	shownRows     = 200 // rows of a list that an answer has itself; the rest comes in pages
)

// Variables for tests.
var (
	answerWait = 20 * time.Second // for long work, before the answer is that it goes on
	uploadIdle = 2 * time.Minute  // the longest time without a byte of an upload
)

// errNoData is the answer of everything that has to keep a file for a while.
var errNoData = conflict("The server has no folder for files. Set AMC_DATA_DIR.")

func (s *Server) knowledgePath(id uuid.UUID) string {
	return filepath.Join(s.cfg.DataDir, "knowledge", id.String())
}

// space watches the disk of the data folder.
func (s *Server) space() diskspace.Space { return diskspace.Space{Dir: s.cfg.DataDir, Ask: s.diskFree} }

// noSpace turns an error of a full disk into an answer, and is nil for any other.
func noSpace(err error) *apiError {
	full := new(diskspace.Full)
	switch {
	case errors.As(err, &full):
		return &apiError{Status: 507, Code: "no_space", Message: "There is not enough space on the disk of the server.", Needed: full.Needed, Free: full.Free}
	case errors.Is(err, syscall.ENOSPC):
		return &apiError{Status: 507, Code: "no_space", Message: "The disk of the server is full."}
	}
	return nil
}

// keepKnowledge writes a file that lies in the data folder until it is used or too old.
func (s *Server) keepKnowledge(id uuid.UUID, write func(io.Writer) error) (int64, error) {
	if s.cfg.DataDir == "" {
		return 0, errNoData
	}
	p := s.knowledgePath(id)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	var size int64
	if err = write(s.space().Writer(f)); err == nil {
		size, err = f.Seek(0, io.SeekCurrent)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(p)
	}
	return size, err
}

// patient reads a body for as long as something comes. The limit of the server for a whole
// request is far too short for a large file.
type patient struct {
	io.ReadCloser
	c    *http.ResponseController
	next time.Time
}

func (p *patient) Read(b []byte) (int, error) {
	if now := time.Now(); now.After(p.next) {
		_ = p.c.SetReadDeadline(now.Add(uploadIdle))
		p.next = now.Add(uploadIdle / 8)
	}
	return p.ReadCloser.Read(b)
}

func patientBody(w http.ResponseWriter, r *http.Request) {
	r.Body = &patient{ReadCloser: r.Body, c: http.NewResponseController(w)}
}

// unhurried lets a request whose body is read take its time. Otherwise it would end when the
// time for reading is over.
func unhurried(w http.ResponseWriter) { _ = http.NewResponseController(w).SetReadDeadline(time.Time{}) }

// turn lets one piece of work at a time search files, because that takes a processor and
// memory. It waits as long as it has to; see large for a request that cannot.
func (s *Server) turn(ctx context.Context) (func(), error) {
	select {
	case s.packing <- struct{}{}:
		return sync.OnceFunc(func() { <-s.packing }), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// packRow is one file of an upload, an export or a preview.
type packRow struct {
	path                       string
	to, action, reason, detail *string
	bytes                      *int64
	unscanned                  *bool
}

func excludedRows(l []kb.Excluded) []packRow {
	out := make([]packRow, 0, len(l))
	for _, x := range l {
		r := packRow{path: x.Path, reason: &x.Reason}
		if x.Detail != "" {
			r.detail = &x.Detail
		}
		out = append(out, r)
	}
	return out
}

func putRows(ctx context.Context, tx pgx.Tx, id uuid.UUID, part string, l []packRow) error {
	text := func(p *string) any {
		if p == nil {
			return nil
		}
		return storable(*p)
	}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"knowledge_file_rows"}, []string{"file_id", "part", "n", "path", "to_path", "action", "reason", "detail", "bytes", "unscanned"},
		pgx.CopyFromSlice(len(l), func(i int) ([]any, error) {
			r := &l[i]
			return []any{id, part, i + 1, storable(r.path), text(r.to), text(r.action), text(r.reason), text(r.detail), r.bytes, r.unscanned}, nil
		}))
	return err
}

// storable is a text that the database takes.
func storable(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// firstOf is what an answer shows of a long list.
func firstOf[T any](l []T) []T { return orEmpty(l[:min(len(l), shownRows)]) }

var fileWord = map[string]string{"import": "upload", "export": "export"}

// openRow is the condition of a file that has not run out. The day of its row counts from the
// end of the work, so before that it cannot run out.
const openRow = `(expires_at > now() OR state = 'WORKING')`

const fileColumns = ` || meta || jsonb_build_object('id', id, 'name', name, 'bytes', size, 'expires_at', expires_at, 'state', state, 'done_files', done_files, 'done_bytes', done_bytes, 'total_bytes', total_bytes, 'error', error) FROM knowledge_files WHERE id = $1`

// The totals before meta are for rows of the version before, which had whole lists there.
var fileSQL = map[string]string{
	"import": `SELECT jsonb_build_object('files_total', jsonb_array_length(meta -> 'files'), 'excluded_total', jsonb_array_length(meta -> 'excluded'), 'unscanned_total', jsonb_array_length(jsonb_path_query_array(meta, '$.files[*] ? (@.unscanned == true)')))` +
		fileColumns + ` AND kind = 'import' AND ` + openRow,
	"export": `SELECT jsonb_build_object('excluded_total', jsonb_array_length(meta -> 'excluded'), 'unscanned_total', jsonb_array_length(meta -> 'unscanned'))` +
		fileColumns + ` AND kind = 'export' AND ` + openRow,
}

// fileJob is the work on an upload or an export.
type fileJob struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	files  map[string]int64 // by who does it: this server or a machine
	bytes  map[string]int64
	total  atomic.Int64 // 0: not known
}

func (j *fileJob) progress(who string) func(files int, bytes int64) {
	return func(files int, bytes int64) {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.files[who], j.bytes[who] = max(j.files[who], int64(files)), max(j.bytes[who], bytes)
	}
}

func (j *fileJob) done() (files, bytes int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for who := range j.files {
		files, bytes = files+j.files[who], bytes+j.bytes[who]
	}
	return files, bytes
}

// fileDone is a finished upload or export.
type fileDone struct {
	name string
	size int64
	meta any
	rows map[string][]packRow // by part
	drop func()               // at the beginning: ends what was prepared if the work cannot begin
}

var errForgotten = conflict("This was deleted before it was finished.")

// workOnFile makes the record of an upload or an export and lets do write its file. If that
// ends soon the answer is the result, with 201, or its error, and then nothing is left. Else
// the answer is the record as it is now, with 202, and the work goes on.
func (s *Server) workOnFile(w http.ResponseWriter, r *http.Request, id uuid.UUID, kind string, begin fileDone, do func(context.Context, *fileJob) (*fileDone, error)) error {
	unhurried(w)
	now := time.Now()
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO knowledge_files (id, kind, name, size, meta, state, created_by, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, 'WORKING', $6, $7, $8)`,
		id, kind, begin.name, begin.size, begin.meta, who(r.Context()).Name, now, now.Add(knowledgeKept)); err != nil {
		if begin.drop != nil {
			begin.drop()
		}
		return err
	}
	keep := context.WithoutCancel(r.Context())
	ctx, cancel := context.WithCancel(keep)
	stop := context.AfterFunc(s.closing, cancel)
	j := &fileJob{cancel: cancel, files: map[string]int64{}, bytes: map[string]int64{}}
	s.fileJobs.Store(id, j)

	var mu sync.Mutex // decides who tells about an error
	ended, left := false, false
	result := make(chan error, 1)
	go func() {
		defer stop()
		defer cancel()
		x, err := s.guarded(ctx, j, do)
		if err == nil {
			err = s.fileReady(ctx, id, x)
		}
		mu.Lock()
		defer mu.Unlock()
		ended = true
		s.fileJobs.Delete(id)
		if err != nil {
			_ = os.Remove(s.knowledgePath(id))
			sql, args := `DELETE FROM knowledge_files WHERE id = $1`, []any{id}
			if left {
				sql, args = `UPDATE knowledge_files SET state = 'FAILED', error = $2, expires_at = $3 WHERE id = $1`, []any{id, s.failure(err), time.Now().Add(knowledgeKept)}
			}
			if _, e := s.pool.Exec(keep, sql, args...); e != nil {
				s.log.Error("cannot record the end of an upload or export", "id", id, "error", e)
			}
		}
		if left {
			s.changed("knowledge")
		}
		result <- err
	}()
	go s.tellProgress(ctx, id, j)

	t := time.NewTimer(answerWait)
	defer t.Stop()
	select {
	case err := <-result:
		if err != nil {
			return err
		}
		return s.sendOneCode(w, r, 201, fileSQL[kind], id)
	case <-t.C:
	case <-r.Context().Done():
	}
	mu.Lock()
	left = !ended
	mu.Unlock()
	if left {
		return s.sendOneCode(w, r, 202, fileSQL[kind], id)
	}
	if err := <-result; err != nil {
		return err
	}
	return s.sendOneCode(w, r, 201, fileSQL[kind], id)
}

// guarded keeps a mistake in the work on a strange file from ending the server.
func (s *Server) guarded(ctx context.Context, j *fileJob, do func(context.Context, *fileJob) (*fileDone, error)) (x *fileDone, err error) {
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("the work on an upload or export broke", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			err = errors.New("the work on a file broke")
		}
	}()
	return do(ctx, j)
}

// failure is what a person reads about work that nobody waits for any more.
func (s *Server) failure(err error) string {
	e := new(apiError)
	switch full := noSpace(err); {
	case full != nil:
		return full.Message
	case errors.As(err, &e):
		return e.Message
	case errors.Is(err, context.Canceled):
		return stoppedInWork
	}
	s.log.Error("an upload or export failed", "error", err)
	return "Internal error. See the server log."
}

const stoppedInWork = "The server was stopped while it worked on this. Try it again."

func (s *Server) fileReady(ctx context.Context, id uuid.UUID, x *fileDone) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE knowledge_files SET state = 'READY', name = $2, size = $3, meta = $4, expires_at = $5 WHERE id = $1 AND state = 'WORKING'`, id, x.name, x.size, x.meta, time.Now().Add(knowledgeKept))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errForgotten
		}
		for part, l := range x.rows {
			if err := putRows(ctx, tx, id, part, l); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) tellProgress(ctx context.Context, id uuid.UUID, j *fileJob) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		files, bytes := j.done()
		if _, err := s.pool.Exec(ctx, `UPDATE knowledge_files SET done_files = $2, done_bytes = $3, total_bytes = nullif($4::bigint, 0) WHERE id = $1 AND state = 'WORKING'`, id, files, bytes, j.total.Load()); err != nil && ctx.Err() == nil {
			s.log.Warn("cannot record the progress of an upload or export", "id", id, "error", err)
		}
	}
}

// openFile finds a finished upload or export.
func (s *Server) openFile(ctx context.Context, id uuid.UUID, kind string) (f *os.File, name string, err error) {
	var state, why string
	if err := s.pool.QueryRow(ctx, `SELECT name, state, coalesce(error, '') FROM knowledge_files WHERE id = $1 AND kind = $2 AND `+openRow, id, kind).Scan(&name, &state, &why); err != nil {
		return nil, "", err
	}
	switch state {
	case "WORKING":
		return nil, "", conflict("This is still being worked on. Wait a moment.")
	case "FAILED":
		return nil, "", conflict("This cannot be used. %s", why)
	}
	if f, err = os.Open(s.knowledgePath(id)); err != nil {
		return nil, "", notFound(fileWord[kind])
	}
	return f, name, nil
}

func (s *Server) getFile(kind string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		return s.sendOne(w, r, fileSQL[kind], id)
	}
}

// deleteFile forgets an upload or an export and stops the work on it.
func (s *Server) deleteFile(kind string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		tag, err := s.pool.Exec(r.Context(), `DELETE FROM knowledge_files WHERE id = $1 AND kind = $2`, id, kind)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return notFound(fileWord[kind])
		}
		if j, ok := s.fileJobs.Load(id); ok {
			j.(*fileJob).cancel()
		}
		// Also when there is a job: it may have finished the file and not know of this.
		_ = os.Remove(s.knowledgePath(id))
		s.auditRequest(r, map[string]string{"import": "knowledge.upload_delete", "export": "knowledge.export_delete"}[kind], "knowledge_"+kind, id, nil)
		w.WriteHeader(204)
		return nil
	}
}

// listFileRows gives the files of an upload or an export in pages.
func (s *Server) listFileRows(kind string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		ctx, q := r.Context(), r.URL.Query()
		part := first(q.Get("part"), "files")
		if part != "files" && part != "excluded" && (part != "plan" || kind != "import") {
			return invalidField("part", "Choose files, excluded or, for an upload, plan")
		}
		limit, err := pageLimit(q, shownRows)
		if err != nil {
			return err
		}
		after, err := numbers(r, "after")
		if err != nil {
			return err
		}
		var state string
		var plan *string
		if err := s.pool.QueryRow(ctx, `SELECT state, plan FROM knowledge_files WHERE id = $1 AND kind = $2 AND `+openRow, id, kind).Scan(&state, &plan); err != nil {
			return err
		}
		if state == "WORKING" {
			return conflict("This is still being worked on. Wait a moment.")
		}
		if part == "plan" && deref(plan) != q.Get("digest") {
			return changedSince("This is not the last preview of this upload. Look at it again.")
		}
		var action *string
		if v := q.Get("action"); v != "" {
			action = &v
		}
		out, err := s.one(ctx, `WITH x AS (SELECT * FROM knowledge_file_rows WHERE file_id = $1 AND part = $2 AND ($3::text IS NULL OR action = $3) AND (NOT $4 OR unscanned)),
 p AS (SELECT * FROM x WHERE n > $5 ORDER BY n LIMIT $6)
SELECT jsonb_build_object('items', coalesce((SELECT jsonb_agg(jsonb_build_object('n', n, 'path', path, 'to', to_path, 'action', action, 'reason', reason, 'detail', detail, 'bytes', bytes, 'unscanned', unscanned) ORDER BY n) FROM p), '[]'),
 'next', (SELECT max(n) FROM p WHERE EXISTS (SELECT 1 FROM x WHERE n > (SELECT max(n) FROM p))), 'total', (SELECT count(*) FROM x))`,
			id, part, action, q.Get("unscanned") == "true", min(after[0], 1<<30), limit)
		if err != nil {
			return err
		}
		writeJSON(w, 200, out)
		return nil
	}
}
