package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// where collects conditions. "?" in a condition becomes the next parameter.
type where struct {
	conds []string
	args  []any
	err   error
}

func (w *where) add(cond string, args ...any) {
	for _, a := range args {
		w.args = append(w.args, a)
		cond = strings.Replace(cond, "?", "$"+strconv.Itoa(len(w.args)), 1)
	}
	w.conds = append(w.conds, cond)
}

func (w *where) sql() string {
	if len(w.conds) == 0 {
		return " WHERE true"
	}
	return " WHERE " + strings.Join(w.conds, " AND ")
}

func (w *where) uuid(q url.Values, name, cond string) {
	v := q.Get(name)
	if v == "" {
		return
	}
	id, err := uuid.Parse(v)
	if err != nil {
		w.err = invalidField(name, name+" must be a UUID")
		return
	}
	args := make([]any, strings.Count(cond, "?"))
	for i := range args {
		args[i] = id
	}
	w.add(cond, args...)
}

func (w *where) text(q url.Values, name, cond string) {
	if v := q.Get(name); v != "" {
		w.add(cond, v)
	}
}

func (w *where) list(q url.Values, name, cond string) {
	if v := q.Get(name); v != "" {
		w.add(cond, strings.Split(v, ","))
	}
}

func (w *where) time(q url.Values, name, cond string) {
	v := q.Get(name)
	if v == "" {
		return
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		w.err = invalidField(name, name+" must be an RFC 3339 time")
		return
	}
	w.add(cond, t)
}

func (w *where) search(q url.Values, cond string) {
	v := strings.TrimSpace(q.Get("q"))
	if v == "" {
		return
	}
	if len(v) > 200 {
		w.err = invalidField("q", "q must be at most 200 characters")
		return
	}
	v = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(v) + "%"
	args := make([]any, strings.Count(cond, "?"))
	for i := range args {
		args[i] = v
	}
	w.add(cond, args...)
}

// session and task conditions shared by several lists.
const (
	inTask = `session_id IN (SELECT ts.session_id FROM task_sessions ts WHERE ts.task_id = ?)`
)

func (s *Server) list(ctx context.Context, sql string, args ...any) ([]json.RawMessage, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	if out == nil {
		out = []json.RawMessage{}
	}
	return out, err
}

func (s *Server) one(ctx context.Context, sql string, args ...any) (json.RawMessage, error) {
	var out json.RawMessage
	err := s.pool.QueryRow(ctx, sql, args...).Scan(&out)
	return out, err
}

func (s *Server) sendList(w http.ResponseWriter, r *http.Request, sql string, args ...any) error {
	items, err := s.list(r.Context(), sql, args...)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"items": items})
	return nil
}

func (s *Server) sendOne(w http.ResponseWriter, r *http.Request, sql string, args ...any) error {
	return s.sendOneCode(w, r, 200, sql, args...)
}

func (s *Server) sendOneCode(w http.ResponseWriter, r *http.Request, code int, sql string, args ...any) error {
	item, err := s.one(r.Context(), sql, args...)
	if err != nil {
		return err
	}
	writeJSON(w, code, item)
	return nil
}

type page struct {
	Items      []json.RawMessage `json:"items"`
	NextCursor *string           `json:"next_cursor"`
}

// page lists newest first by (timeCol, id). from is "table alias"; doc is the JSON expression.
func (s *Server) page(r *http.Request, w *where, from, doc, timeCol string, def int) (page, error) {
	q := r.URL.Query()
	limit, err := pageLimit(q, def)
	if err != nil {
		return page{}, err
	}
	if c := q.Get("cursor"); c != "" {
		t, id, err := decodeCursor(c)
		if err != nil {
			return page{}, err
		}
		w.add("("+timeCol+", id) < (?, ?)", t, id)
	}
	if w.err != nil {
		return page{}, w.err
	}
	rows, err := s.pool.Query(r.Context(), fmt.Sprintf(`SELECT %s, %s, id FROM %s%s ORDER BY %s DESC, id DESC LIMIT %d`,
		doc, timeCol, from, w.sql(), timeCol, limit+1), w.args...)
	if err != nil {
		return page{}, err
	}
	p := page{Items: []json.RawMessage{}}
	var item json.RawMessage
	var t, lastT time.Time
	var id, lastID uuid.UUID
	more := false
	_, err = pgx.ForEachRow(rows, []any{&item, &t, &id}, func() error {
		if len(p.Items) == limit {
			more = true
			return nil
		}
		p.Items = append(p.Items, append(json.RawMessage(nil), item...))
		lastT, lastID = t, id
		return nil
	})
	if err == nil && more {
		c := base64.RawURLEncoding.EncodeToString([]byte(lastT.UTC().Format(time.RFC3339Nano) + "|" + lastID.String()))
		p.NextCursor = &c
	}
	return p, err
}

func (s *Server) sendPage(w http.ResponseWriter, r *http.Request, wh *where, from, doc, timeCol string, def int) error {
	p, err := s.page(r, wh, from, doc, timeCol, def)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

func decodeCursor(c string) (time.Time, uuid.UUID, error) {
	bad := invalidField("cursor", "This cursor is not valid")
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, bad
	}
	ts, ids, ok := strings.Cut(string(b), "|")
	if !ok {
		return time.Time{}, uuid.Nil, bad
	}
	t, err1 := time.Parse(time.RFC3339Nano, ts)
	id, err2 := uuid.Parse(ids)
	if err1 != nil || err2 != nil {
		return time.Time{}, uuid.Nil, bad
	}
	return t, id, nil
}
