package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
)

const maxCatchUp = 1000

var pingEvery = 15 * time.Second // shorter in tests

// stream sends committed events. Subscribing before reading the database, and skipping
// what was already sent, makes sure that nothing is lost in between.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var workspace uuid.UUID
	if v := q.Get("workspace_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return invalidField("workspace_id", "workspace_id must be a UUID")
		}
		workspace = id
	}
	after := r.Header.Get("Last-Event-ID")
	if after == "" {
		after = q.Get("after")
	}
	rc := http.NewResponseController(w)
	sub := s.hub.Subscribe(256)
	defer s.hub.Unsubscribe(sub)

	var last int64
	if err := s.pool.QueryRow(r.Context(), `SELECT coalesce(max(seq), 0) FROM events`).Scan(&last); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)

	send := func(kind, id string, data []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(20 * time.Second))
		if id != "" {
			if _, err := fmt.Fprintf(w, "id: %s\n", id); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
		return err
	}
	done := errors.New("closed")
	run := func() error {
		sent := last
		if from, err := strconv.ParseInt(after, 10, 64); err == nil && from >= 0 {
			switch {
			case from > last || last-from > 5*maxCatchUp:
				// Another database, or too much was missed.
				if err := send("reset", strconv.FormatInt(last, 10), []byte("{}")); err != nil {
					return err
				}
			default:
				wh := &where{}
				wh.add("e.seq > ?", from)
				wh.add("e.seq <= ?", last)
				if workspace != uuid.Nil {
					wh.add("e.workspace_id = ?", workspace)
				}
				items, _, more, err := s.events(r.Context(), wh, "ASC", maxCatchUp)
				if err != nil {
					return err
				}
				if more {
					if err := send("reset", strconv.FormatInt(last, 10), []byte("{}")); err != nil {
						return err
					}
					break
				}
				for _, it := range items {
					var m map[string]json.RawMessage
					if err := json.Unmarshal(it, &m); err != nil {
						return err
					}
					delete(m, "payload")
					b, _ := json.Marshal(m)
					if err := send("event", string(m["seq"]), b); err != nil {
						return err
					}
				}
			}
		}
		if err := send("hello", strconv.FormatInt(last, 10), []byte(`{"seq":`+strconv.FormatInt(last, 10)+`}`)); err != nil {
			return err
		}
		if err := rc.Flush(); err != nil {
			return err
		}
		ping := time.NewTicker(pingEvery)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return done
			case <-s.closing.Done():
				return done
			case <-ping.C:
				// A named event: browsers do not show comments, and the client needs to
				// notice a connection that died without an error.
				if err := send("ping", "", []byte("{}")); err != nil {
					return err
				}
			case m, ok := <-sub.C:
				if !ok {
					_ = send("reset", "", []byte("{}"))
					_ = rc.Flush()
					return done
				}
				for _, it := range m.Items {
					if it.Seq <= sent || (workspace != uuid.Nil && it.Workspace != workspace) {
						continue
					}
					if err := send("event", strconv.FormatInt(it.Seq, 10), it.JSON); err != nil {
						return err
					}
				}
				if len(m.Kinds) > 0 {
					b, _ := json.Marshal(map[string]any{"kinds": m.Kinds})
					if err := send("change", "", b); err != nil {
						return err
					}
				}
			}
			if err := rc.Flush(); err != nil {
				return err
			}
		}
	}
	if err := run(); err != nil && !errors.Is(err, done) && r.Context().Err() == nil {
		s.log.Debug("stream ended", "error", err)
	}
	return nil // the header is already sent
}
