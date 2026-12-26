package collector

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// silence is how long a run waits for a message that the agent did not confirm after it
// ended its turn.
const silence = 90 * time.Second

var errEnded = errors.New("the run has ended")

// input is the way into a running agent. A message is pending from the write until the
// provider confirms it. The input closes when a turn ends and nothing is pending; that
// is what tells the provider to finish.
type input struct {
	mu      sync.Mutex
	w       io.WriteCloser
	open    bool
	known   map[uuid.UUID]bool
	pending map[uuid.UUID]bool
	jobs    chan job
	timer   *time.Timer
}

type job struct {
	m    contracts.Message
	done func(error)
}

func (in *input) close() {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.open {
		in.open = false
		_ = in.w.Close()
	}
}

// converse writes the prompt and then every message, in order.
func (r *runner) converse(x *run, w io.WriteCloser, proc contracts.Process, p contracts.RunParser) {
	c, ok := p.(contracts.Conversation)
	x.in.mu.Lock()
	x.in.w, x.in.open = w, true
	x.in.known, x.in.pending = map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	if ok && proc.KeepOpen {
		x.in.pending[x.spec.ExecutionID] = true
		x.in.jobs = make(chan job, 64)
	}
	jobs := x.in.jobs
	x.in.mu.Unlock()
	go func() {
		if _, err := w.Write(proc.Stdin); err != nil {
			r.report(x, "failed", event.Delivery{Status: event.DeliveryFailed, Error: "The provider did not take the prompt", Files: refused(proc.Files, "The provider did not take the prompt")})
		} else {
			r.report(x, "delivered", event.Delivery{Status: event.DeliveryDelivered, Files: proc.Files})
		}
		if jobs == nil {
			x.in.close()
			return
		}
		for {
			select {
			case j := <-jobs:
				j.done(r.write(x, c, j.m))
			case <-x.ctx.Done():
				for {
					select {
					case j := <-jobs:
						j.done(errEnded)
					default:
						return
					}
				}
			}
		}
	}()
}

// message gives a message to a run. done gets the answer, unless an error is returned.
func (r *runner) message(id uuid.UUID, m contracts.Message, done func(error)) error {
	x := r.get(id)
	if x == nil {
		return errors.New("this run is not active on this machine")
	}
	if err := checkFiles(m.Attachments); err != nil {
		return err
	}
	if m.Text == "" || len(m.Text) > maxPrompt {
		return errors.New("the message is empty or too long")
	}
	x.in.mu.Lock()
	defer x.in.mu.Unlock()
	switch {
	case x.in.known[m.ID]:
		return errKnown
	case x.in.w == nil:
		return errors.New("the run has not started yet")
	case !x.in.open:
		return errEnded
	case x.in.jobs == nil:
		return errors.New("this provider takes no messages while it works")
	}
	select {
	case x.in.jobs <- job{m, done}:
		return nil
	default:
		return errors.New("too many messages wait for this run")
	}
}

func (r *runner) write(x *run, c contracts.Conversation, m contracts.Message) error {
	if err := r.files.fetch(x.ctx, x.spec.ExecutionID, x.spec.TaskID, m.Attachments); err != nil {
		return err
	}
	b, files, err := c.Encode(m)
	if err != nil {
		return err
	}
	x.in.mu.Lock()
	if x.in.known[m.ID] {
		x.in.mu.Unlock()
		return nil
	}
	if !x.in.open {
		x.in.mu.Unlock()
		return errEnded
	}
	x.in.pending[m.ID] = true // from now on the input stays open
	w := x.in.w
	x.in.mu.Unlock()
	if _, err := w.Write(b); err != nil {
		x.in.mu.Lock()
		delete(x.in.pending, m.ID)
		x.in.mu.Unlock()
		return errEnded
	}
	x.in.mu.Lock()
	x.in.known[m.ID] = true
	x.in.mu.Unlock()
	r.report(x, "delivered", event.Delivery{MessageID: &m.ID, Status: event.DeliveryDelivered, Files: files})
	return nil
}

// signals handles what the provider said about its input.
func (r *runner) signals(x *run, c contracts.Conversation) {
	confirmed, turn := c.Signals()
	if len(confirmed) == 0 && !turn {
		return
	}
	in := &x.in
	var acked []uuid.UUID
	in.mu.Lock()
	for _, id := range confirmed {
		if in.pending[id] {
			delete(in.pending, id)
			acked = append(acked, id)
		}
	}
	if turn {
		delete(in.pending, x.spec.ExecutionID) // an older version may not confirm the prompt
	}
	if in.timer != nil {
		in.timer.Stop()
		in.timer = nil
	}
	end := turn && len(in.pending) == 0
	if turn && !end {
		in.timer = time.AfterFunc(silence, in.close)
	}
	in.mu.Unlock()
	if end {
		in.close()
	}
	for _, id := range acked {
		d := event.Delivery{Status: event.DeliveryAcknowledged}
		if id != x.spec.ExecutionID {
			d.MessageID = &id
		}
		r.report(x, "acknowledged", d)
	}
}

// endInput gives messages back that the agent never took.
func (r *runner) endInput(x *run, stopped string) {
	in := &x.in
	in.close()
	in.mu.Lock()
	if in.timer != nil {
		in.timer.Stop()
	}
	var left []uuid.UUID
	for id := range in.pending {
		if id != x.spec.ExecutionID {
			left = append(left, id)
		}
	}
	in.pending = map[uuid.UUID]bool{}
	in.mu.Unlock()
	for _, id := range left {
		d := event.Delivery{MessageID: &id, Status: event.DeliveryReturned}
		if stopped == stopCancel {
			// Nobody asked for a new run, so it must not start one.
			d.Status, d.Error = event.DeliveryFailed, "The run was stopped before the agent took this message."
		}
		r.report(x, "returned", d)
	}
}

func (r *runner) report(x *run, key string, d event.Delivery) {
	of := "prompt"
	if d.MessageID != nil {
		of = d.MessageID.String()
	}
	e := r.newEvent(x, event.DeliveryUpdated, "delivery:"+x.spec.ExecutionID.String()+":"+of+":"+key)
	e.Basis = event.Measured
	e.Summary = "Message " + map[string]string{event.DeliveryDelivered: "delivered", event.DeliveryAcknowledged: "acknowledged by the provider",
		event.DeliveryFailed: "not delivered", event.DeliveryReturned: "returned: the run ended first", "": "files"}[d.Status]
	if d.Status == event.DeliveryFailed {
		e.Severity = event.Warn
	}
	e.SetPayload(d)
	if err := r.emit(x.ctx, e); err != nil {
		r.log.Error("cannot store an event", "error", err)
	}
}

func refused(in []event.FileDelivery, why string) (out []event.FileDelivery) {
	for _, f := range in {
		out = append(out, event.FileDelivery{AttachmentID: f.AttachmentID, Status: event.DeliveryFailed, Error: why})
	}
	return out
}

func undelivered(in []contracts.Attachment, err error) (out []event.FileDelivery) {
	for _, a := range in {
		out = append(out, event.FileDelivery{AttachmentID: a.ID, Status: event.DeliveryFailed, Error: err.Error()})
	}
	return out
}
