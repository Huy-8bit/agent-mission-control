package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/extract"
	"missioncontrol/internal/store"
	"missioncontrol/providers/contracts"
)

// Files are kept outside the database, under the hash of their content. The same file is
// stored once. A name from outside is never part of a path.

// blobs is the file store. Another implementation needs only these four operations.
type blobs struct {
	root string
	mu   sync.RWMutex // a delete must not meet an upload of the same content
}

var hashName = func(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == 64
}

func (b *blobs) path(sum string) (string, error) {
	if b.root == "" || !hashName(sum) {
		return "", errors.New("no such file")
	}
	return filepath.Join(b.root, "blobs", sum[:2], sum), nil
}

// receive writes a stream to a temporary file and returns its hash.
func (b *blobs) receive(r io.Reader, limit int64) (tmp, sum string, size int64, err error) {
	dir := filepath.Join(b.root, "incoming")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", 0, err
	}
	f, err := os.CreateTemp(dir, "up-*")
	if err != nil {
		return "", "", 0, err
	}
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(r, limit+1))
	if err = errors.Join(err, f.Close()); err == nil && size > limit {
		err = &apiError{Status: 413, Code: "too_large", Message: "This file is too large. The limit is " + itoa(int(limit>>20)) + " MB."}
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", "", 0, err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), size, nil
}

func (b *blobs) keep(tmp, sum string) error {
	p, err := b.path(sum)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (b *blobs) open(sum string) (*os.File, error) {
	p, err := b.path(sum)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

func (b *blobs) remove(sum string) error {
	p, err := b.path(sum)
	if err != nil {
		return err
	}
	if err := os.Remove(p); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func unsupported(message string) error {
	return &apiError{Status: 415, Code: "unsupported_type", Message: message}
}

const attachmentDoc = `to_jsonb(a) - 'text_sha256' || jsonb_build_object('has_text', a.text_sha256 IS NOT NULL OR a.kind = 'text',
 'task_ids', coalesce((SELECT jsonb_agg(l.target_id) FROM attachment_links l WHERE l.attachment_id = a.id AND l.target = 'task'), '[]'),
 'project_ids', coalesce((SELECT jsonb_agg(l.target_id) FROM attachment_links l WHERE l.attachment_id = a.id AND l.target = 'project'), '[]'),
 'message_count', (SELECT count(*) FROM attachment_links l WHERE l.attachment_id = a.id AND l.target = 'message'))`

func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request) error {
	if s.blobs.root == "" {
		return conflict("The server has no folder for files. Set AMC_DATA_DIR.")
	}
	q, ctx := r.URL.Query(), r.Context()
	name := cleanFileName(q.Get("name"))
	if name == "" {
		return invalidField("name", "The file needs a name")
	}
	ws := store.Inbox
	if v := q.Get("workspace_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return invalidField("workspace_id", "workspace_id must be a UUID")
		}
		ws = id
	}
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return checkRefs(ctx, tx, ws, nil, nil, nil) }); err != nil {
		return err
	}
	if r.ContentLength > s.cfg.MaxUploadSize {
		return &apiError{Status: 413, Code: "too_large", Message: "This file is too large. The limit is " + itoa(int(s.cfg.MaxUploadSize>>20)) + " MB."}
	}
	tmp, sum, size, err := s.blobs.receive(r.Body, s.cfg.MaxUploadSize)
	if err != nil {
		if e := new(apiError); !errors.As(err, &e) && ctx.Err() != nil {
			return badRequest("The upload was stopped.")
		}
		return err
	}
	defer os.Remove(tmp)
	if size == 0 {
		return invalidField("name", "The file is empty")
	}
	kind, mt, err := classify(tmp, name)
	if err != nil {
		return err
	}
	meta, state := map[string]any{}, "AVAILABLE"
	var text, problem *string
	s.blobs.mu.RLock()
	defer s.blobs.mu.RUnlock()
	switch kind {
	case "image":
		if f, err := os.Open(tmp); err == nil {
			if c, _, err := image.DecodeConfig(f); err == nil {
				meta["width"], meta["height"] = c.Width, c.Height
			}
			_ = f.Close()
		}
	case "office":
		content, cut, err := extract.Office(tmp)
		if err != nil {
			why := "The text of this document cannot be read: " + err.Error()
			problem, state = &why, "FAILED"
			break
		}
		meta["chars"], meta["truncated"] = utf8.RuneCountInString(content), cut
		t, h, _, err := s.blobs.receive(strings.NewReader(content), int64(extract.MaxText)+1)
		if err != nil {
			return err
		}
		defer os.Remove(t)
		if err := s.blobs.keep(t, h); err != nil {
			return err
		}
		text = &h
	}
	if err := s.blobs.keep(tmp, sum); err != nil {
		return err
	}
	id := uuid.New()
	if _, err := s.pool.Exec(ctx, `INSERT INTO attachments (id, workspace_id, name, mime, kind, size, sha256, text_sha256, status, error, meta, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		id, ws, name, mt, kind, size, sum, text, state, problem, meta, who(ctx).Name); err != nil {
		return err
	}
	s.auditRequest(r, "attachment.upload", "attachment", id, map[string]any{"name": name, "size": size, "kind": kind})
	s.changed("attachments")
	return s.sendOneCode(w, r, 201, `SELECT `+attachmentDoc+` FROM attachments a WHERE id = $1`, id)
}

func cleanFileName(n string) string {
	n = filepath.Base(strings.ReplaceAll(strings.ToValidUTF8(n, ""), `\`, "/"))
	n = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 { // also marks that turn the direction of text
			return -1
		}
		return r
	}, n))
	if n == "." || n == "/" {
		return ""
	}
	for len(n) > 200 {
		_, size := utf8.DecodeRuneInString(n)
		n = n[size:]
	}
	return n
}

var officeTypes = map[string]string{
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

// classify looks at the content. The name only helps to name the kind of a text file.
func classify(path, name string) (kind, mt string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	head := make([]byte, 512<<10)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", "", err
	}
	head = head[:n]
	switch mt = http.DetectContentType(head); {
	case strings.HasPrefix(mt, "image/"):
		return "image", mt, nil
	case mt == "application/pdf":
		return "pdf", mt, nil
	case strings.HasPrefix(string(head), "PK\x03\x04"):
		if t := extract.Kind(path); t != "" {
			return "office", officeTypes[t], nil
		}
		return "", "", unsupported("Archives are not accepted. Unpack it and attach the files that matter.")
	case strings.HasPrefix(string(head), "\xd0\xcf\x11\xe0"):
		return "", "", unsupported("This is an old Office format. Save it as DOCX, XLSX or PPTX.")
	}
	for i := 0; i < utf8.UTFMax && n == cap(head) && !utf8.Valid(head); i++ {
		head = head[:len(head)-1] // the cut can be inside a character
	}
	if !utf8.Valid(head) || strings.ContainsRune(string(head), 0) {
		return "", "", unsupported("This type of file is not supported. Accepted are images, PDF, DOCX, XLSX, PPTX and text files in UTF-8.")
	}
	mt, _, _ = strings.Cut(mime.TypeByExtension(strings.ToLower(filepath.Ext(name))), ";")
	switch {
	case strings.HasSuffix(strings.ToLower(name), ".md"):
		mt = "text/markdown"
	case !strings.HasPrefix(mt, "text/") && mt != "application/json" && mt != "application/xml" && mt != "application/yaml" && mt != "image/svg+xml":
		mt = "text/plain"
	}
	return "text", mt, nil
}

func (s *Server) listAttachments(w http.ResponseWriter, r *http.Request) error {
	q, wh := r.URL.Query(), &where{}
	wh.uuid(q, "workspace_id", "workspace_id = ?")
	wh.uuid(q, "task_id", "id IN (SELECT attachment_id FROM attachment_links WHERE target = 'task' AND target_id = ?)")
	wh.uuid(q, "project_id", "id IN (SELECT attachment_id FROM attachment_links WHERE target = 'project' AND target_id = ?)")
	wh.search(q, "name ILIKE ?")
	return s.sendPage(w, r, wh, "attachments a", attachmentDoc, "created_at", 50)
}

func (s *Server) getAttachment(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.sendOne(w, r, `SELECT `+attachmentDoc+` FROM attachments a WHERE id = $1`, id)
}

func (s *Server) deleteAttachment(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var name string
	if err := s.pool.QueryRow(r.Context(), `SELECT name FROM attachments WHERE id = $1`, id).Scan(&name); err != nil {
		return err
	}
	if err := s.dropAttachments(r.Context(), []uuid.UUID{id}); err != nil {
		return err
	}
	s.auditRequest(r, "attachment.delete", "attachment", id, map[string]any{"name": name})
	s.changed("attachments", "tasks")
	w.WriteHeader(204)
	return nil
}

// dropAttachments deletes the rows, and each file that no other row names.
func (s *Server) dropAttachments(ctx context.Context, list []uuid.UUID) error {
	s.blobs.mu.Lock()
	defer s.blobs.mu.Unlock()
	rows, err := s.pool.Query(ctx, `WITH gone AS (DELETE FROM attachments WHERE id = ANY($1) RETURNING sha256, text_sha256)
SELECT DISTINCT h FROM gone, unnest(ARRAY[sha256, text_sha256]) h WHERE h IS NOT NULL AND NOT EXISTS (SELECT 1 FROM attachments o WHERE o.id <> ALL($1) AND (o.sha256 = h OR o.text_sha256 = h))`, list)
	if err != nil {
		return err
	}
	sums, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var errs []error
	for _, h := range sums {
		errs = append(errs, s.blobs.remove(h))
	}
	return errors.Join(errs...)
}

// cleanAttachments removes files that nothing uses, and uploads that never ended.
func (s *Server) cleanAttachments(ctx context.Context) error {
	if s.blobs.root == "" {
		return nil
	}
	old, _ := filepath.Glob(filepath.Join(s.blobs.root, "incoming", "up-*"))
	for _, f := range old {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > time.Hour {
			_ = os.Remove(f)
		}
	}
	settings, err := s.loadSettings(ctx)
	if err != nil || settings.AttachmentDays == 0 {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM attachments a WHERE created_at < now() - make_interval(days => $1) AND NOT EXISTS (SELECT 1 FROM attachment_links l WHERE l.attachment_id = a.id AND CASE l.target
 WHEN 'task' THEN EXISTS (SELECT 1 FROM tasks t WHERE t.id = l.target_id) WHEN 'project' THEN EXISTS (SELECT 1 FROM projects p WHERE p.id = l.target_id) ELSE EXISTS (SELECT 1 FROM task_messages m WHERE m.id = l.target_id) END) LIMIT 1000`, settings.AttachmentDays)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(list) == 0 {
		return err
	}
	return s.dropAttachments(ctx, list)
}

type fileRow struct {
	name, mime, kind, sum string
	text                  *string
}

func (s *Server) fileRow(ctx context.Context, id uuid.UUID) (x fileRow, err error) {
	err = s.pool.QueryRow(ctx, `SELECT name, mime, kind, sha256, text_sha256 FROM attachments WHERE id = $1`, id).Scan(&x.name, &x.mime, &x.kind, &x.sum, &x.text)
	return x, err
}

func (s *Server) attachmentContent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	x, err := s.fileRow(r.Context(), id)
	if err != nil {
		return err
	}
	// Only formats without scripts open in the browser. A text file could be a web page.
	inline := r.URL.Query().Get("inline") == "true" && (x.kind == "image" || x.kind == "pdf")
	mt, how := "application/octet-stream", "attachment"
	if inline {
		mt, how = x.mime, "inline"
	}
	h := w.Header()
	h.Set("Content-Disposition", how+"; filename*=UTF-8''"+url.PathEscape(x.name))
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; object-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'; sandbox")
	if inline && x.kind == "pdf" { // the viewer of the browser does not work in a sandbox
		h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'")
		h.Set("X-Frame-Options", "SAMEORIGIN")
	}
	h.Set("Cache-Control", "private, max-age=3600")
	return s.sendBlob(w, r, x.sum, mt)
}

func (s *Server) sendBlob(w http.ResponseWriter, r *http.Request, sum, mt string) error {
	f, err := s.blobs.open(sum)
	if err != nil {
		s.log.Error("an attached file is missing in the store", "sha256", sum, "error", err)
		return notFound("file")
	}
	defer f.Close()
	w.Header().Set("Content-Type", mt)
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil
}

const previewSize = 512 << 10

func (s *Server) attachmentText(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	x, err := s.fileRow(r.Context(), id)
	if err != nil {
		return err
	}
	sum := x.sum
	if x.text != nil {
		sum = *x.text
	} else if x.kind != "text" {
		return conflict("This file has no text that Mission Control can read.")
	}
	f, err := s.blobs.open(sum)
	if err != nil {
		return notFound("file")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, previewSize+1))
	if err != nil {
		return err
	}
	cut := len(b) > previewSize
	writeJSON(w, 200, map[string]any{"text": strings.ToValidUTF8(string(b[:min(len(b), previewSize)]), ""), "truncated": cut})
	return nil
}

func (s *Server) linkAttachment(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		TaskID    *uuid.UUID `json:"task_id"`
		ProjectID *uuid.UUID `json:"project_id"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if (in.TaskID == nil) == (in.ProjectID == nil) {
		return badRequest("Give task_id or project_id.")
	}
	target, to := "task", in.TaskID
	if to == nil {
		target, to = "project", in.ProjectID
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		return linkFiles(r.Context(), tx, []uuid.UUID{id}, target, *to)
	}); err != nil {
		return err
	}
	s.auditRequest(r, "attachment.link", "attachment", id, map[string]any{target + "_id": to})
	s.changed("attachments", "tasks")
	return s.sendOne(w, r, `SELECT `+attachmentDoc+` FROM attachments a WHERE id = $1`, id)
}

// linkFiles links files to a task or a project. Workspaces stay apart: only a file that is
// not sorted yet moves to the workspace of its first use. The assistant works for all of
// them, so its conversations take every file and move none.
func linkFiles(ctx context.Context, tx pgx.Tx, list []uuid.UUID, target string, to uuid.UUID) error {
	if len(list) == 0 {
		return nil
	}
	if len(list) > 20 {
		return invalidField("attachment_ids", "At most 20 files at once")
	}
	var ws uuid.UUID
	chat := false
	q := `SELECT workspace_id, false FROM projects WHERE id = $1`
	if target == "task" {
		q = `SELECT workspace_id, assistant FROM tasks WHERE id = $1 AND merged_into IS NULL`
	}
	if err := tx.QueryRow(ctx, q, to).Scan(&ws, &chat); err != nil {
		return refError(err, target+"_id", "This item does not exist")
	}
	rows, err := tx.Query(ctx, `SELECT id, workspace_id, status, name FROM attachments WHERE id = ANY($1) FOR UPDATE`, list)
	if err != nil {
		return err
	}
	seen := 0
	var id, have uuid.UUID
	var state, name string
	var move []uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&id, &have, &state, &name}, func() error {
		seen++
		switch {
		case state != "AVAILABLE":
			return invalidField("attachment_ids", "This file cannot be used: "+name)
		case chat || have == ws:
		case have == store.Inbox:
			move = append(move, id)
		default:
			return invalidField("attachment_ids", "This file belongs to another workspace: "+name)
		}
		return nil
	}); err != nil {
		return err
	}
	if uniq := map[uuid.UUID]bool{}; true {
		for _, x := range list {
			uniq[x] = true
		}
		if seen != len(uniq) {
			return invalidField("attachment_ids", "An attached file does not exist any more")
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE attachments SET workspace_id = $2 WHERE id = ANY($1)`, move, ws); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO attachment_links (attachment_id, target, target_id) SELECT unnest($1::uuid[]), $2, $3 ON CONFLICT DO NOTHING`, list, target, to)
	return err
}

func (s *Server) unlinkAttachment(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	q := r.URL.Query()
	target := "task"
	if q.Get("project_id") != "" {
		target = "project"
	}
	to, err := uuid.Parse(q.Get(target + "_id"))
	if err != nil {
		return badRequest("Give task_id or project_id.")
	}
	if err := s.write(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM attachment_links WHERE attachment_id = $1 AND target = $2 AND target_id = $3`, id, target, to)
		return err
	}); err != nil {
		return err
	}
	s.auditRequest(r, "attachment.unlink", "attachment", id, map[string]any{target + "_id": to})
	s.changed("attachments", "tasks")
	w.WriteHeader(204)
	return nil
}

// filesOf lists the files for a run and records that they wait for their delivery.
func filesOf(ctx context.Context, tx querier, sql string, args ...any) ([]contracts.Attachment, error) {
	rows, err := tx.Query(ctx, `SELECT a.id, a.name, a.mime, a.kind, a.size, a.sha256, a.text_sha256 IS NOT NULL FROM attachments a WHERE a.status = 'AVAILABLE' AND a.id IN (SELECT attachment_id FROM attachment_links WHERE `+sql+`) ORDER BY a.created_at, a.id LIMIT 50`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (a contracts.Attachment, err error) {
		err = r.Scan(&a.ID, &a.Name, &a.MIME, &a.Kind, &a.Size, &a.SHA256, &a.HasText)
		return a, err
	})
}

func expectFiles(ctx context.Context, tx pgx.Tx, execution uuid.UUID, list []contracts.Attachment) error {
	for _, a := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO attachment_deliveries (attachment_id, execution_id) VALUES ($1, $2)
ON CONFLICT (execution_id, attachment_id) DO UPDATE SET status = 'PENDING', mechanism = NULL, error = NULL, updated_at = now()`, a.ID, execution); err != nil {
			return err
		}
	}
	return nil
}

// collectorAttachment gives a file to the machine that runs the work it belongs to.
func (s *Server) collectorAttachment(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	ex, err := uuid.Parse(r.URL.Query().Get("execution_id"))
	if err != nil {
		return badRequest("execution_id is required.")
	}
	var sum string
	var text *string
	if err := s.pool.QueryRow(r.Context(), `SELECT a.sha256, a.text_sha256 FROM attachments a JOIN attachment_deliveries d ON d.attachment_id = a.id JOIN executions e ON e.id = d.execution_id
WHERE a.id = $1 AND e.id = $2 AND e.machine_id = $3 AND e.status IN ('DISPATCHED', 'RUNNING')`, id, ex, machine).Scan(&sum, &text); err != nil {
		return err
	}
	if r.URL.Query().Get("part") == "text" {
		if text == nil {
			return notFound("text")
		}
		sum = *text
	}
	return s.sendBlob(w, r, sum, "application/octet-stream")
}
