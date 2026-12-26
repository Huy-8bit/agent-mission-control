package collector

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"missioncontrol/internal/collector/spool"
)

const (
	batchEvents = 500
	batchBytes  = 2 << 20
	linger      = 200 * time.Millisecond
	sendTimeout = 60 * time.Second
)

// sender delivers the spool in order. It never gives up on a server that is away; it
// discards an event only when the server refuses exactly that event.
type sender struct {
	api   *api
	spool *spool.Spool
	log   *slog.Logger
	retry backoff

	mu        sync.Mutex // one delivery at a time
	sent      atomic.Int64
	discarded atomic.Int64
	report    func(error)
}

func (s *sender) run(ctx context.Context) {
	for {
		b, err := s.spool.Read(batchEvents, batchBytes)
		if err != nil {
			s.log.Error("cannot read the spool", "error", err)
			if !sleep(ctx, time.Second) {
				return
			}
			continue
		}
		if len(b.Lines) == 0 {
			s.skip(b)
			select {
			case <-ctx.Done():
				return
			case <-s.spool.Wait():
				if !sleep(ctx, linger) { // let a batch build up
					return
				}
			}
			continue
		}
		if err := s.deliver(ctx, b); err != nil {
			if ctx.Err() != nil {
				return
			}
			s.report(err)
			d := s.retry.next()
			var se *statusError
			if errors.As(err, &se) && se.retryAfter > 0 {
				d = se.retryAfter
			}
			if !sleep(ctx, d) {
				return
			}
			continue
		}
		s.retry.reset()
		s.report(nil)
	}
}

// flush tries once to empty the spool, for shutdown.
func (s *sender) flush(ctx context.Context) error {
	for ctx.Err() == nil {
		b, err := s.spool.Read(batchEvents, batchBytes)
		if err != nil || len(b.Lines) == 0 {
			s.skip(b)
			return err
		}
		if err := s.deliver(ctx, b); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *sender) skip(b spool.Batch) {
	if b.Skip != nil {
		s.log.Warn("damaged lines in the spool were skipped")
		if err := s.spool.Ack(*b.Skip, 0); err != nil {
			s.log.Error("cannot store the spool cursor", "error", err)
		}
	}
}

// deliver posts a batch and acknowledges what the server took. When the server
// refuses the request itself, the batch is halved until the bad event is alone.
func (s *sender) deliver(ctx context.Context, b spool.Batch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.post(ctx, b.Lines, b.Ends)
}

func (s *sender) post(ctx context.Context, lines [][]byte, ends []spool.Pos) error {
	body := make([]byte, 0, 64<<10)
	body = append(body, `{"events":[`...)
	body = append(body, bytes.Join(lines, []byte{','})...)
	body = append(body, `]}`...)
	var res struct {
		Accepted   int `json:"accepted"`
		Duplicates int `json:"duplicates"`
		Rejected   []struct {
			EventID string `json:"event_id"`
			Reason  string `json:"reason"`
		} `json:"rejected"`
	}
	err := s.api.send(ctx, sendTimeout, http.MethodPost, "/events", body, &res)
	switch statusCode(err) {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		if n := len(lines); n > 1 {
			if err := s.post(ctx, lines[:n/2], ends[:n/2]); err != nil {
				return err
			}
			return s.post(ctx, lines[n/2:], ends[n/2:])
		}
		s.discarded.Add(1)
		s.log.Error("the server refused an event; it is discarded", "error", err, "event", eventID(lines[0]))
		return s.spool.Ack(ends[0], 1)
	}
	if err != nil {
		return err
	}
	for i, r := range res.Rejected {
		if i == 5 {
			break
		}
		s.log.Warn("the server put an event in its dead letters", "event", r.EventID, "reason", r.Reason)
	}
	s.sent.Add(int64(len(lines)))
	return s.spool.Ack(ends[len(ends)-1], len(lines))
}

func eventID(line []byte) string {
	const key = `"event_id":"`
	if i := bytes.Index(line, []byte(key)); i >= 0 && len(line) >= i+len(key)+36 {
		return string(line[i+len(key) : i+len(key)+36])
	}
	return ""
}
