package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	kb "missioncontrol/internal/knowledge"
)

// The server cannot see the files of a machine, so it asks its collector. Like the other
// questions to a machine, an open one lives in memory: whoever asked waits for the answer.

type asks struct {
	mu sync.Mutex
	m  map[uuid.UUID]*ask
}

type ask struct {
	machine uuid.UUID
	req     kb.Request
	bundle  string // the file that the machine may fetch
	upload  string // the file with what the machine sent
	sent    bool
	done    chan asked
	alive   chan struct{} // the machine said that it still works
	tell    func(files int, bytes int64)
	full    error // there was no space here for what the machine sent
}

type asked struct {
	accepted bool
	reason   string
	answer   json.RawMessage
}

// askTime is how long a machine may be silent. One that says that it still works gets more.
var askTime = map[string]time.Duration{kb.OpCheck: time.Minute, kb.OpList: 20 * time.Second, kb.OpRead: 30 * time.Second, kb.OpCollect: 2 * time.Minute,
	kb.OpStat: time.Minute, kb.OpApply: 3 * time.Minute, kb.OpUndo: 3 * time.Minute,
	kb.OpSearch: 25 * time.Second, kb.OpToc: 25 * time.Second}

func (p *asks) open(machine uuid.UUID, req kb.Request, bundle string) (uuid.UUID, *ask) {
	return p.openWith(machine, req, bundle, nil)
}

func (p *asks) openWith(machine uuid.UUID, req kb.Request, bundle string, tell func(files int, bytes int64)) (uuid.UUID, *ask) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, x := uuid.New(), &ask{machine: machine, req: req, bundle: bundle, done: make(chan asked, 1), alive: make(chan struct{}, 1), tell: tell}
	if p.m == nil {
		p.m = map[uuid.UUID]*ask{}
	}
	p.m[id] = x
	return id, x
}

// close forgets a question and says whether the machine got it.
func (p *asks) close(id uuid.UUID) (sent bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.m[id]; x != nil {
		sent = x.sent
	}
	delete(p.m, id)
	return sent
}

func (p *asks) take(machine uuid.UUID) (out []map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, x := range p.m {
		if x.machine == machine && !x.sent {
			x.sent = true
			out = append(out, map[string]any{"id": id, "type": "knowledge", "knowledge": x.req})
		}
	}
	return out
}

func (p *asks) answer(machine, id uuid.UUID, a asked) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[id]
	if x == nil || x.machine != machine || !x.sent {
		return false
	}
	select {
	case x.done <- a:
	default:
	}
	return true
}

// of returns an open question that this machine got.
func (p *asks) of(machine, id uuid.UUID, op string) (bundle string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[id]
	if x == nil || x.machine != machine || !x.sent || x.req.Op != op {
		return "", false
	}
	return x.bundle, true
}

// progress hears that a machine still works on an open question.
func (p *asks) progress(machine, id uuid.UUID, files int, bytes int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[id]
	if x == nil || x.machine != machine || !x.sent {
		return false
	}
	select {
	case x.alive <- struct{}{}:
	default:
	}
	if x.tell != nil {
		x.tell(files, bytes)
	}
	return true
}

func (p *asks) noRoom(machine, id uuid.UUID, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.m[id]; x != nil && x.machine == machine {
		x.full = err
	}
}

func (p *asks) fullOf(x *ask) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return x.full
}

// receive takes the file of a collect. A machine sends again if our answer was lost, so an
// earlier file is given back to be removed.
func (p *asks) receive(machine, id uuid.UUID, file string) (before string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[id]
	if x == nil || x.machine != machine || !x.sent || x.req.Op != kb.OpCollect {
		return "", false
	}
	before, x.upload = x.upload, file
	return before, true
}

// Codes of the errors of askMachine. Only after codeSilent is it open whether the machine
// did something.
const (
	codeOffline = "offline"
	codeRefused = "refused"
	codeSilent  = "no_answer"
	codePartly  = "partly_done" // refused, after files were changed that did not come back
)

// partly are words of the collector for a change that it could neither finish nor take back.
var partly = []string{"could not be taken back completely", "not everything could be brought back", "a later change touched the same files", "the old files are kept in",
	"the record of this change is damaged", "the folder now leads to another place"}

func refusalCode(reason string) string {
	if !strings.Contains(reason, "nothing was undone") && slices.ContainsFunc(partly, func(p string) bool { return strings.Contains(reason, p) }) {
		return codePartly
	}
	return codeRefused
}

func askFailed(code, message string) error {
	return &apiError{Status: 409, Code: code, Message: message}
}

func codeOf(err error) string {
	if e := new(apiError); errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func (s *Server) online(ctx context.Context, machine uuid.UUID) error {
	var ok bool
	if err := s.pool.QueryRow(ctx, `SELECT amc_machine_connected(last_seen_at) FROM machines WHERE id = $1 AND NOT virtual`, machine).Scan(&ok); err != nil {
		return refError(err, "machine_id", "This machine does not exist")
	}
	if !ok {
		return askFailed(codeOffline, "The machine is offline.")
	}
	return nil
}

// askMachine sends one question about files to a machine and waits for the answer. The
// second result is the file with the zip that a collect brought; the caller removes it.
func (s *Server) askMachine(ctx context.Context, machine uuid.UUID, req kb.Request, bundle string) (answer *kb.Answer, upload string, err error) {
	return s.askMachineLong(ctx, machine, req, bundle, nil)
}

// askMachineLong is askMachine that also passes on how far the machine is.
func (s *Server) askMachineLong(ctx context.Context, machine uuid.UUID, req kb.Request, bundle string, tell func(files int, bytes int64)) (answer *kb.Answer, upload string, err error) {
	if err := s.online(ctx, machine); err != nil {
		return nil, "", err
	}
	id, x := s.asks.openWith(machine, req, bundle, tell)
	defer func() {
		s.asks.close(id) // nothing is received any more
		if err != nil && x.upload != "" {
			_ = os.Remove(x.upload)
		}
	}()
	s.hub.Wake("commands")
	deadline := time.NewTimer(askTime[req.Op])
	defer deadline.Stop()
	silent := func(why string) error {
		if s.asks.close(id) {
			return askFailed(codeSilent, why)
		}
		return askFailed(codeOffline, "The machine did not take the request. Is its collector running?")
	}
	var a asked
	for waiting := true; waiting; {
		select {
		case a = <-x.done:
			waiting = false
		case <-x.alive:
			deadline.Reset(askTime[req.Op])
		case <-deadline.C:
			return nil, "", silent("The machine did not answer. Is its collector up to date?")
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-s.closing.Done():
			return nil, "", silent("The server is stopping.")
		}
	}
	if !a.accepted {
		if full := s.asks.fullOf(x); full != nil {
			return nil, "", full
		}
		return nil, "", askFailed(refusalCode(a.reason), "The machine refused: "+clean(first(a.reason, "it gave no reason"), 500))
	}
	out := &kb.Answer{}
	if len(a.answer) == 0 || json.Unmarshal(a.answer, out) != nil {
		return nil, "", askFailed(codeSilent, "The answer of the machine cannot be read. Is its collector up to date?")
	}
	s.asks.close(id)
	return out, x.upload, nil
}

func incomplete(op string) error {
	return askFailed(codeSilent, "The machine gave no answer to "+op+". Is its collector up to date?")
}

func (s *Server) knowledgeBundle(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "command_id")
	if err != nil {
		return err
	}
	name, ok := s.asks.of(machine, id, kb.OpApply)
	if !ok || name == "" {
		return notFound("command")
	}
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	unhurried(w)
	w.Header().Set("Content-Type", "application/zip")
	if st, err := f.Stat(); err == nil {
		w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	}
	_, _ = io.Copy(w, f)
	return nil
}

func (s *Server) knowledgeProgress(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "command_id")
	if err != nil {
		return err
	}
	var in struct {
		Files int   `json:"files"`
		Bytes int64 `json:"bytes"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	if !s.asks.progress(machine, id, in.Files, in.Bytes) {
		return &apiError{Status: 410, Code: "gone", Message: "Nobody waits for this answer any more."}
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) knowledgeUpload(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "command_id")
	if err != nil {
		return err
	}
	if _, ok := s.asks.of(machine, id, kb.OpCollect); !ok {
		return notFound("command")
	}
	if err := s.space().Need(r.ContentLength); err != nil {
		s.asks.noRoom(machine, id, err)
		return err
	}
	patientBody(w, r)
	file := uuid.New()
	if _, err := s.keepKnowledge(file, func(w io.Writer) error {
		if _, err := io.Copy(w, r.Body); err != nil && noSpace(err) == nil {
			return badRequest("The zip is not complete.")
		} else if err != nil {
			return err
		}
		return nil
	}); err != nil {
		if noSpace(err) != nil {
			s.asks.noRoom(machine, id, err)
		}
		return err
	}
	before, ok := s.asks.receive(machine, id, s.knowledgePath(file))
	if !ok {
		_ = os.Remove(s.knowledgePath(file))
		return notFound("command")
	}
	if before != "" {
		_ = os.Remove(before)
	}
	w.WriteHeader(204)
	return nil
}

// largeTime is how long a request waits for its turn with large files.
var largeTime = 2 * time.Minute

// large is turn for a request whose person waits for the result. Nobody waits for a machine
// while holding it. The result ends the turn; calling it twice is fine.
func (s *Server) large(ctx context.Context) (func(), error) {
	t := time.NewTimer(largeTime)
	defer t.Stop()
	select {
	case s.packing <- struct{}{}:
		return sync.OnceFunc(func() { <-s.packing }), nil
	case <-t.C:
		return nil, conflict("Other uploads or exports are being worked on. Try again in a moment.")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
