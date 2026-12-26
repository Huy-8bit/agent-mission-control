package server

import (
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

// chooseWait is a little longer than the collector keeps its window open.
const chooseWait = 200 * time.Second

// picker is an open question for a folder on one machine. It lives in memory only: the
// person waits for the answer in the browser.
type picker struct {
	id       uuid.UUID
	language string
	sent     bool
	done     chan picked
}

type picked struct {
	directory, reason string
	cancelled         bool
}

type pickers struct {
	mu sync.Mutex
	m  map[uuid.UUID]*picker // by machine
}

func (p *pickers) open(machine uuid.UUID, language string) *picker {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m[machine] != nil {
		return nil
	}
	x := &picker{id: uuid.New(), language: language, done: make(chan picked, 1)}
	if p.m == nil {
		p.m = map[uuid.UUID]*picker{}
	}
	p.m[machine] = x
	return x
}

func (p *pickers) close(machine uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, machine)
}

// take returns the question for this machine once.
func (p *pickers) take(machine uuid.UUID) *picker {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[machine]
	if x == nil || x.sent {
		return nil
	}
	x.sent = true
	return x
}

func (p *pickers) answer(machine, id uuid.UUID, a picked) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[machine]
	if x == nil || x.id != id {
		return false
	}
	select {
	case x.done <- a:
	default:
	}
	return true
}

// chooseDirectory opens the folder window on the machine and waits for the choice. The
// collector there allows the folder; this server cannot.
func (s *Server) chooseDirectory(w http.ResponseWriter, r *http.Request) error {
	machine, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Language string `json:"language"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if in.Language != "vi" {
		in.Language = "en"
	}
	var online bool
	if err := s.pool.QueryRow(r.Context(), `SELECT amc_machine_connected(last_seen_at) FROM machines WHERE id = $1`, machine).Scan(&online); err != nil {
		return err
	}
	if !online {
		return conflict("The machine is offline.")
	}
	x := s.pickers.open(machine, in.Language)
	if x == nil {
		return conflict("A folder chooser is already open on this machine.")
	}
	defer s.pickers.close(machine)
	s.hub.Wake("commands")
	deadline := time.NewTimer(chooseWait)
	defer deadline.Stop()
	select {
	case a := <-x.done:
		if a.cancelled {
			writeJSON(w, 200, map[string]any{"directory": nil})
			return nil
		}
		if a.directory == "" {
			return conflict("The machine did not allow a folder: %s", a.reason)
		}
		s.auditRequest(r, "machine.allow_directory", "machine", machine, map[string]any{"directory": a.directory})
		s.changed("machines", "providers")
		writeJSON(w, 200, map[string]any{"directory": a.directory})
		return nil
	case <-deadline.C:
		return conflict("The machine did not answer. Is its collector up to date?")
	case <-r.Context().Done():
		return r.Context().Err()
	case <-s.closing.Done():
		return conflict("The server is stopping.")
	}
}
