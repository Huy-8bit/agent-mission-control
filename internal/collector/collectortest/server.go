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
	// For knowledge.
	Knowledge json.RawMessage `json:"knowledge"`
	// For plugin.
	Plugin json.RawMessage `json:"plugin"`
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
	noBegin    bool
	begun      []uuid.UUID
	results    map[uuid.UUID]PowerResult
	bundles    map[string][]byte
}

// PowerResult is the end of a power action.
type PowerResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

func New(t *testing.T) *Server {
	s := &Server{seen: map[uuid.UUID]bool{}, acks: map[uuid.UUID]Ack{}, approvals: map[uuid.UUID][2]string{}, results: map[uuid.UUID]PowerResult{}}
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
	case strings.HasPrefix(path, "/power/") && strings.HasSuffix(path, "/begin"):
		if s.noBegin {
			http.Error(w, "This power action is over.", http.StatusConflict)
			return
		}
		s.begun = append(s.begun, uuid.MustParse(strings.Split(path, "/")[2]))
		reply(map[string]any{"go": true})
	case strings.HasPrefix(path, "/power/") && strings.HasSuffix(path, "/result"):
		var p PowerResult
		_ = json.Unmarshal(body, &p)
		s.results[uuid.MustParse(strings.Split(path, "/")[2])] = p
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(path, "/attachments/"):
		b, ok := s.files[strings.TrimPrefix(path, "/attachments/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	case strings.HasPrefix(path, "/knowledge/") && strings.HasSuffix(path, "/progress"):
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(path, "/knowledge/"), strings.HasPrefix(path, "/plugins/"):
		id := strings.Split(path, "/")[2]
		if r.Method == http.MethodPost {
			s.setBundle(id, body)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		b, ok := s.bundles[id]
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

// Mode gives a new permission mode to a run. The same change may be sent again.
func (s *Server) Mode(execution uuid.UUID, c contracts.ModeChange) uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.acks, c.ID)
	s.commands = append(s.commands, map[string]any{"id": c.ID, "type": "permission_mode", "execution_id": execution, "change": c})
	return c.ID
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

// Power asks for a power action. The same ID may be sent again.
func (s *Server) Power(id uuid.UUID, action string, delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, map[string]any{"id": id, "type": "power", "action": action, "delay_ms": delay.Milliseconds()})
}

// RefuseBegin makes the server call off power actions at the end of their countdown.
func (s *Server) RefuseBegin(refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noBegin = refuse
}

// Begun has the power actions that got their yes.
func (s *Server) Begun() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uuid.UUID{}, s.begun...)
}

// PowerResult is the reported end of a power action, if there is one.
func (s *Server) PowerResult(id uuid.UUID) (PowerResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.results[id]
	return p, ok
}

// WaitPowerResult waits for the end of a power action.
func (s *Server) WaitPowerResult(t *testing.T, id uuid.UUID) PowerResult {
	t.Helper()
	return Wait(t, "result of the power action", func() (PowerResult, bool) { return s.PowerResult(id) })
}

func (s *Server) command(c map[string]any) uuid.UUID {
	id := uuid.New()
	c["id"] = id
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, c)
	return id
}

func (s *Server) setBundle(id string, b []byte) {
	if s.bundles == nil {
		s.bundles = map[string][]byte{}
	}
	s.bundles[id] = b
}

// Knowledge asks a question about knowledge files. The machine can fetch bundle.
func (s *Server) Knowledge(question any, bundle []byte) uuid.UUID {
	id := uuid.New()
	s.mu.Lock()
	defer s.mu.Unlock()
	if bundle != nil {
		s.setBundle(id.String(), bundle)
	}
	s.commands = append(s.commands, map[string]any{"id": id, "type": "knowledge", "knowledge": question})
	return id
}

// Plugin asks something about plugins. The machine can fetch bundle. The same ID may be
// sent again.
func (s *Server) Plugin(id uuid.UUID, question any, bundle []byte) uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bundle != nil {
		s.setBundle(id.String(), bundle)
	}
	delete(s.acks, id)
	s.commands = append(s.commands, map[string]any{"id": id, "type": "plugin", "plugin": question})
	return id
}

// Bundle is what the machine sent for a question.
func (s *Server) Bundle(id uuid.UUID) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bundles[id.String()]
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

// waitTime is long, because a busy machine starts programs slowly. A test that passes does
// not use it up.
const waitTime = 2 * time.Minute

// Wait polls until f gives a value.
func Wait[T any](t *testing.T, what string, f func() (T, bool)) T {
	t.Helper()
	for end := time.Now().Add(waitTime); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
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
