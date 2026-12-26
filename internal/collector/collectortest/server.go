// Package collectortest is a small in-memory server with the /collector endpoints, for
// tests of the collector and the command line.
package collectortest

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

const Token = "test-token"

// Ack is the answer to a command.
type Ack struct {
	Accepted bool            `json:"accepted"`
	Reason   string          `json:"reason"`
	Scan     json.RawMessage `json:"scan"`
	// For choose_directory.
	Directory string `json:"directory"`
	Cancelled bool   `json:"cancelled"`
}

type Server struct {
	*httptest.Server
	// Intercept may answer a request itself; it then returns true. Set it before use.
	Intercept func(w http.ResponseWriter, r *http.Request, body []byte) bool

	mu         sync.Mutex
	events     []event.Event
	seen       map[uuid.UUID]bool
	commands   []map[string]any
	acks       map[uuid.UUID]Ack
	approvals  map[uuid.UUID][2]string
	heartbeats []json.RawMessage
	registered json.RawMessage
	files      map[string][]byte
}

func New(t *testing.T) *Server {
	s := &Server{seen: map[uuid.UUID]bool{}, acks: map[uuid.UUID]Ack{}, approvals: map[uuid.UUID][2]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	var in io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		in = z
	}
	body, err := io.ReadAll(in)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+Token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.Intercept != nil && s.Intercept(w, r, body) {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/collector")
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case path == "/register":
		s.registered = body
		reply(map[string]any{"server_time": time.Now()})
	case path == "/heartbeat":
		s.heartbeats = append(s.heartbeats, body)
		reply(map[string]any{"server_time": time.Now()})
	case path == "/events":
		var b struct {
			Events []event.Event `json:"events"`
		}
		if err := json.Unmarshal(body, &b); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dup := 0
		for _, e := range b.Events {
			if s.seen[e.EventID] {
				dup++
				continue
			}
			s.seen[e.EventID] = true
			s.events = append(s.events, e)
			if e.Type == event.ApprovalRequested {
				var p event.ApprovalRequest
				_ = e.DecodePayload(&p)
				if _, ok := s.approvals[p.ApprovalID]; !ok {
					s.approvals[p.ApprovalID] = [2]string{event.ApprovalPending}
				}
			}
		}
		reply(map[string]any{"accepted": len(b.Events) - dup, "duplicates": dup, "rejected": []any{}})
	case path == "/commands":
		out := s.commands
		s.commands = nil
		if out == nil {
			out = []map[string]any{}
		}
		reply(map[string]any{"commands": out})
	case strings.HasPrefix(path, "/commands/"):
		var a Ack
		_ = json.Unmarshal(body, &a)
		s.acks[uuid.MustParse(strings.Split(path, "/")[2])] = a
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(path, "/attachments/"):
		b, ok := s.files[strings.TrimPrefix(path, "/attachments/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	case strings.HasPrefix(path, "/approvals/"):
		a, ok := s.approvals[uuid.MustParse(strings.TrimPrefix(path, "/approvals/"))]
		if !ok {
			http.NotFound(w, r)
			return
		}
		reply(map[string]any{"status": a[0], "reason": a[1]})
	default:
		http.NotFound(w, r)
	}
}

// Run queues a run command and returns the command ID.
func (s *Server) Run(spec contracts.ExecSpec) uuid.UUID {
	return s.command(map[string]any{"type": "run", "execution_id": spec.ExecutionID, "spec": spec})
}

func (s *Server) Cancel(execution uuid.UUID) uuid.UUID {
	return s.command(map[string]any{"type": "cancel", "execution_id": execution})
}

// Message gives a message to a run.
func (s *Server) Message(execution uuid.UUID, m contracts.Message) uuid.UUID {
	return s.command(map[string]any{"type": "message", "execution_id": execution, "message": m})
}

// File makes an attachment that the server offers.
func (s *Server) File(name, content string) contracts.Attachment {
	id, sum := uuid.New(), sha256.Sum256([]byte(content))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files == nil {
		s.files = map[string][]byte{}
	}
	s.files[id.String()] = []byte(content)
	return contracts.Attachment{ID: id, Name: name, MIME: "text/plain", Kind: "text", Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
}

// Choose asks for a folder.
func (s *Server) Choose() uuid.UUID {
	return s.command(map[string]any{"type": "choose_directory", "language": "vi"})
}

// Scan asks for the documents and agents of a folder.
func (s *Server) Scan(dir string) uuid.UUID {
	return s.command(map[string]any{"type": "scan_directory", "directory": dir})
}

// Capture asks for a picture of a page.
func (s *Server) Capture(page string) uuid.UUID {
	return s.command(map[string]any{"type": "capture_page", "page": page, "language": "vi"})
}

func (s *Server) command(c map[string]any) uuid.UUID {
	id := uuid.New()
	c["id"] = id
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, c)
	return id
}

// Decide answers an approval.
func (s *Server) Decide(id uuid.UUID, status, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approvals[id] = [2]string{status, reason}
}

func (s *Server) Events() []event.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]event.Event{}, s.events...)
}

func (s *Server) Heartbeats() []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]json.RawMessage{}, s.heartbeats...)
}

// Wait polls until f gives a value.
func Wait[T any](t *testing.T, what string, f func() (T, bool)) T {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if v, ok := f(); ok {
			return v
		}
	}
	t.Fatalf("no %s in time", what)
	panic("unreachable")
}

// WaitAck waits for the answer to a command.
func (s *Server) WaitAck(t *testing.T, id uuid.UUID) Ack {
	t.Helper()
	return Wait(t, "acknowledgement", func() (Ack, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		a, ok := s.acks[id]
		return a, ok
	})
}

// WaitEvent waits for an event that match accepts.
func (s *Server) WaitEvent(t *testing.T, what string, match func(event.Event) bool) event.Event {
	t.Helper()
	return Wait(t, what, func() (event.Event, bool) {
		for _, e := range s.Events() {
			if match(e) {
				return e, true
			}
		}
		return event.Event{}, false
	})
}

// WaitEnd waits for the final state of a run.
func (s *Server) WaitEnd(t *testing.T, execution uuid.UUID) event.Execution {
	t.Helper()
	var p event.Execution
	s.WaitEvent(t, "end of the run", func(e event.Event) bool {
		if e.Type != event.ExecutionUpdated || e.ExecutionID == nil || *e.ExecutionID != execution {
			return false
		}
		p = event.Execution{}
		return e.DecodePayload(&p) == nil && p.Status != event.StatusRunning
	})
	return p
}
