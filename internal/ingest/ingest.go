// Package ingest is the only writer of events and of the projections made from them.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/event"
	"missioncontrol/internal/live"
)

const (
	queueCapacity = 64
	maxGroup      = 2000 // events written in one transaction
)

var ErrBusy = errors.New("the ingest queue is full")

// Origin says who sent a batch. A collector may only write facts about its machine.
type Origin struct {
	Machine uuid.UUID
	Trusted bool // made by this server
}

type Rejection struct {
	EventID string `json:"event_id"`
	Reason  string `json:"reason"`
}

type Result struct {
	Accepted   int         `json:"accepted"`
	Duplicates int         `json:"duplicates"`
	Rejected   []Rejection `json:"rejected"`
}

type item struct {
	ev       *event.Event
	received time.Time
	req      *request
	trusted  bool
	// Filled while projecting.
	task *uuid.UUID
}

type request struct {
	items  []*item
	result Result
	done   chan error
}

type Stats struct {
	QueueLength   int     `json:"queue_length"`
	QueueCapacity int     `json:"queue_capacity"`
	Accepted      int64   `json:"accepted"`
	Duplicates    int64   `json:"duplicates"`
	DeadLetters   int64   `json:"dead_letters"`
	LastBatchMS   float64 `json:"last_batch_ms"`
	LastSeq       int64   `json:"last_seq"`
}

type Ingestor struct {
	pool  *pgxpool.Pool
	hub   *live.Hub
	log   *slog.Logger
	queue chan *request

	mu       sync.RWMutex // guards closed against Submit
	closed   bool
	finished chan struct{}

	accepted, duplicates, dead, lastSeq atomic.Int64
	lastBatchUS                         atomic.Int64
}

func New(pool *pgxpool.Pool, hub *live.Hub, log *slog.Logger) *Ingestor {
	return &Ingestor{pool: pool, hub: hub, log: log, queue: make(chan *request, queueCapacity), finished: make(chan struct{})}
}

func (g *Ingestor) Stats() Stats {
	return Stats{len(g.queue), cap(g.queue), g.accepted.Load(), g.duplicates.Load(), g.dead.Load(),
		float64(g.lastBatchUS.Load()) / 1000, g.lastSeq.Load()}
}

// Submit validates a batch, waits until it is stored and returns the outcome. An error
// means nothing is known to be stored and the caller should send the batch again.
func (g *Ingestor) Submit(ctx context.Context, from Origin, events []json.RawMessage) (Result, error) {
	req := &request{done: make(chan error, 1)}
	now := time.Now().UTC()
	for _, raw := range events {
		ev := new(event.Event)
		var err error
		if len(raw) > event.MaxSize {
			err = fmt.Errorf("the event is larger than %d bytes", event.MaxSize)
		} else if err = json.Unmarshal(raw, ev); err == nil {
			err = check(ev, from, now)
		}
		if err != nil {
			if derr := g.deadLetter(ctx, from.Machine, raw, err.Error()); derr != nil {
				return Result{}, derr
			}
			req.result.Rejected = append(req.result.Rejected, Rejection{ev.EventID.String(), err.Error()})
			continue
		}
		req.items = append(req.items, &item{ev: ev, received: now, req: req, trusted: from.Trusted})
	}
	if len(req.items) == 0 {
		return req.result, nil
	}
	g.mu.RLock()
	if g.closed {
		g.mu.RUnlock()
		return Result{}, errors.New("the server is shutting down")
	}
	select {
	case g.queue <- req:
		g.mu.RUnlock()
	default:
		g.mu.RUnlock()
		return Result{}, ErrBusy
	}
	select {
	case err := <-req.done:
		return req.result, err
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
}

// SubmitOwn stores events made by the server itself.
func (g *Ingestor) SubmitOwn(ctx context.Context, events ...*event.Event) error {
	raws := make([]json.RawMessage, len(events))
	for i, e := range events {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		raws[i] = b
	}
	for try := 0; ; try++ {
		res, err := g.Submit(ctx, Origin{Trusted: true}, raws)
		if errors.Is(err, ErrBusy) && try < 50 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return err
		}
		if len(res.Rejected) > 0 {
			return errors.New(res.Rejected[0].Reason)
		}
		return nil
	}
}

func check(e *event.Event, from Origin, now time.Time) error {
	if err := e.Validate(now); err != nil {
		return err
	}
	if !from.Trusted {
		if e.MachineID != from.Machine {
			return errors.New("machine_id is not the machine of this token")
		}
		if e.Source == event.SourceAPI || e.Source == event.SourceServer || e.Source == event.SourceMCP || e.Basis == event.User {
			return errors.New("a collector cannot send this source or basis")
		}
	}
	if e.SessionID != nil {
		if e.External.Session == "" {
			return errors.New("external.session is required with session_id")
		}
		if *e.SessionID != event.SessionID(e.Provider, e.MachineID, e.External.Session) {
			return errors.New("session_id does not match provider, machine and external.session")
		}
		if e.AgentID != nil && *e.AgentID != event.AgentID(*e.SessionID, e.External.Agent) {
			return errors.New("agent_id does not match session and external.agent")
		}
	} else if e.AgentID != nil {
		return errors.New("agent_id needs session_id")
	}
	return checkPayload(e, from.Trusted)
}

func (g *Ingestor) deadLetter(ctx context.Context, machine uuid.UUID, raw []byte, reason string) error {
	g.dead.Add(1)
	var body any
	var text *string
	raw = stripNUL(raw)
	if len(raw) <= event.MaxSize && json.Valid(raw) {
		body = json.RawMessage(raw)
	} else {
		s := validText(raw[:min(len(raw), 4096)])
		text = &s
	}
	var m *uuid.UUID
	if machine != uuid.Nil {
		m = &machine
	}
	_, err := g.pool.Exec(ctx, `INSERT INTO dead_letters (id, machine_id, reason, body, body_text) VALUES ($1, $2, $3, $4, $5)`,
		uuid.New(), m, reason, body, text)
	return err
}

// Run writes batches until ctx ends, then finishes what is queued.
func (g *Ingestor) Run(ctx context.Context) {
	defer close(g.finished)
	work := context.WithoutCancel(ctx)
	go func() {
		<-ctx.Done()
		g.mu.Lock()
		g.closed = true
		close(g.queue)
		g.mu.Unlock()
	}()
	for first := range g.queue {
		group := []*request{first}
		n := len(first.items)
	more:
		for n < maxGroup {
			select {
			case r, ok := <-g.queue:
				if !ok {
					break more
				}
				group = append(group, r)
				n += len(r.items)
			default:
				break more
			}
		}
		g.write(work, group)
	}
}

// Done is closed when Run has written everything.
func (g *Ingestor) Done() <-chan struct{} { return g.finished }

func (g *Ingestor) write(ctx context.Context, group []*request) {
	start := time.Now()
	var items []*item
	for _, r := range group {
		items = append(items, r.items...)
	}
	err := g.store(ctx, items)
	if err != nil && permanent(err) {
		// Some event is bad. Write one by one, so that only that event is lost.
		g.log.Warn("batch failed, writing events one by one", "events", len(items), "error", err)
		err = nil
		for _, it := range items {
			one := g.store(ctx, []*item{it})
			if one == nil {
				continue
			}
			if !permanent(one) {
				err = one
				break
			}
			raw, _ := json.Marshal(it.ev)
			if derr := g.deadLetter(ctx, it.ev.MachineID, raw, one.Error()); derr != nil {
				err = derr
				break
			}
			it.req.result.Rejected = append(it.req.result.Rejected, Rejection{it.ev.EventID.String(), one.Error()})
		}
	}
	if err != nil {
		g.log.Error("cannot store events", "events", len(items), "error", err)
	}
	g.lastBatchUS.Store(time.Since(start).Microseconds())
	for _, r := range group {
		g.accepted.Add(int64(r.result.Accepted))
		g.duplicates.Add(int64(r.result.Duplicates))
		r.done <- err
	}
}

// permanent says that repeating the same write cannot succeed.
func permanent(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code[:2] {
		case "22", "23", "54":
			return true
		}
		return false
	}
	var bad *badEvent
	return errors.As(err, &bad)
}

type badEvent struct{ err error }

func (b *badEvent) Error() string { return b.err.Error() }

// store writes the items in one transaction and publishes them after the commit.
func (g *Ingestor) store(ctx context.Context, items []*item) error {
	var fresh []*item
	var dup []*item
	var out *outcome
	err := pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		fresh, dup = nil, nil
		ids := make([]uuid.UUID, len(items))
		for i, it := range items {
			ids[i] = it.ev.EventID
		}
		rows, err := tx.Query(ctx, `SELECT event_id FROM events WHERE event_id = ANY($1)`, ids)
		if err != nil {
			return err
		}
		known, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		seen := make(map[uuid.UUID]bool, len(items))
		for _, id := range known {
			seen[id] = true
		}
		for _, it := range items {
			if seen[it.ev.EventID] {
				dup = append(dup, it)
				continue
			}
			seen[it.ev.EventID] = true
			fresh = append(fresh, it)
		}
		if len(fresh) == 0 {
			return nil
		}
		p := newProjection(ctx, tx)
		if err := p.apply(fresh); err != nil {
			return err
		}
		if err := p.insertEvents(fresh); err != nil {
			return err
		}
		if err := p.sync(); err != nil {
			return err
		}
		out = p.out
		return nil
	})
	if err != nil {
		return err
	}
	for _, it := range fresh {
		it.req.result.Accepted++
	}
	for _, it := range dup {
		it.req.result.Duplicates++
	}
	if out != nil {
		if n := len(out.items); n > 0 {
			g.lastSeq.Store(out.items[n-1].Seq)
		}
		g.hub.Publish(live.Message{Items: out.items, Kinds: out.kinds()})
		g.hub.Wake(out.wake...)
	}
	return nil
}
