package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

const asProgram = "MC_COLLECTOR_TEST_AS_PROGRAM"

// TestMain lets the test binary be the amc program: the scripted agent and its hook.
func TestMain(m *testing.M) {
	if os.Getenv(asProgram) == "1" && len(os.Args) > 1 {
		switch os.Args[1] {
		case "mock-agent":
			os.Exit(mock.Agent(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		case "hook":
			body, _ := io.ReadAll(os.Stdin)
			id, task := uuid.MustParse(os.Getenv(ipc.EnvExecutionID)), uuid.MustParse(os.Getenv(ipc.EnvTaskID))
			reply, err := ipc.Send(context.Background(), os.Getenv(ipc.EnvStateDir), ipc.Message{Provider: os.Args[2], WaitDecision: true,
				Hook: &contracts.HookInput{ReceivedAt: time.Now(), ExecutionID: &id, TaskID: &task, Body: body}})
			if err != nil {
				os.Exit(1)
			}
			_, _ = os.Stdout.Write(reply.Output)
			os.Exit(0)
		}
	}
	os.Setenv(asProgram, "1")
	os.Setenv("GORACE", "atexit_sleep_ms=0")
	os.Exit(m.Run())
}

type modeWorld struct {
	*testing.T
	srv  *collectortest.Server
	d    *Daemon
	root string
}

func newModeWorld(t *testing.T, confirm time.Duration, intercept func(http.ResponseWriter, *http.Request, []byte) bool) *modeWorld {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	srv := collectortest.New(t)
	srv.Intercept = intercept
	a, err := mock.New(json.RawMessage(`{"enabled":true,"silent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	c := DefaultConfig()
	c.ServerURL, c.Token = srv.URL, collectortest.Token
	c.Execution = Execution{Enabled: true, AllowedRoots: []string{root}, MaxConcurrent: 4}
	if c.AMCPath, err = os.Executable(); err != nil {
		t.Fatal(err)
	}
	d, err := New(Options{Config: c, StateDir: t.TempDir(), Log: quiet, Adapters: []contracts.Adapter{a}, CommandWait: time.Second,
		GraceInterrupt: 300 * time.Millisecond, GraceTerminate: 200 * time.Millisecond, ConfirmMode: confirm})
	if err != nil {
		t.Fatal(err)
	}
	start(t, func(ctx context.Context) { _ = d.Run(ctx) })
	return &modeWorld{t, srv, d, root}
}

func (w *modeWorld) run(prompt string, change func(*contracts.ExecSpec)) contracts.ExecSpec {
	w.Helper()
	s := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: mock.ID, Prompt: prompt, Cwd: w.root,
		PermissionMode: "manual", ExternalSessionID: uuid.NewString(), ApprovalTimeoutSec: 30}
	if change != nil {
		change(&s)
	}
	if a := w.srv.WaitAck(w.T, w.srv.Run(s)); !a.Accepted {
		w.Fatal(a.Reason)
	}
	return s
}

func newChange(mode string) contracts.ModeChange {
	return contracts.ModeChange{ID: uuid.New(), Mode: mode, From: "manual", By: "ann", Via: "web"}
}

func (w *modeWorld) changes(id uuid.UUID) (out []event.Permission) {
	for _, e := range w.srv.Events() {
		var p event.Permission
		if e.Type == event.PermissionChanged && e.DecodePayload(&p) == nil && p.ChangeID == id {
			out = append(out, p)
		}
	}
	return out
}

func (w *modeWorld) waitChange(id uuid.UUID) event.Permission {
	w.Helper()
	return collectortest.Wait(w.T, "answer to the change", func() (event.Permission, bool) {
		if l := w.changes(id); len(l) > 0 {
			return l[len(l)-1], true
		}
		return event.Permission{}, false
	})
}

// request waits for the nth request of a run.
func (w *modeWorld) request(s contracts.ExecSpec, n int) uuid.UUID {
	w.Helper()
	return collectortest.Wait(w.T, "approval request", func() (uuid.UUID, bool) {
		k := 0
		for _, e := range w.srv.Events() {
			var p event.ApprovalRequest
			if e.Type == event.ApprovalRequested && *e.ExecutionID == s.ExecutionID && e.DecodePayload(&p) == nil {
				if k++; k == n {
					return p.ApprovalID, true
				}
			}
		}
		return uuid.Nil, false
	})
}

func (w *modeWorld) resolution(id uuid.UUID) (r event.ApprovalResolution) {
	for _, e := range w.srv.Events() {
		var p event.ApprovalResolution
		if e.Type == event.ApprovalResolved && e.DecodePayload(&p) == nil && p.ApprovalID == id {
			r = p
		}
	}
	return r
}

func (w *modeWorld) written() bool {
	_, err := os.Stat(filepath.Join(w.root, "mock-output.txt"))
	return err == nil
}

func TestModeChangeWhileRunning(t *testing.T) {
	t.Parallel()
	w := newModeWorld(t, 0, nil)
	s := w.run("sleep 2", nil)
	c := newChange("auto")
	if a := w.srv.WaitAck(t, w.srv.Mode(s.ExecutionID, c)); !a.Accepted {
		t.Fatal(a.Reason)
	}
	want := event.Permission{ChangeID: c.ID, From: "manual", To: "auto", By: "ann", Via: "web", Status: event.PermissionApplied}
	if p := w.waitChange(c.ID); p != want {
		t.Errorf("%+v", p)
	}
	e := w.srv.WaitEvent(t, "event", func(e event.Event) bool { return e.Type == event.PermissionChanged })
	if e.ExecutionID == nil || *e.ExecutionID != s.ExecutionID || *e.TaskID != s.TaskID || e.SessionID == nil || e.Basis != event.Reported {
		t.Errorf("%+v", e)
	}
	w.srv.WaitEvent(t, "mode of the session", func(e event.Event) bool {
		var p event.Session
		return e.Type == event.SessionUpdated && e.DecodePayload(&p) == nil && p.PermissionMode == "auto"
	})
	again := func(when string) {
		if a := w.srv.WaitAck(t, w.srv.Mode(s.ExecutionID, c)); !a.Accepted {
			t.Errorf("%s: %+v", when, a)
		}
	}
	again("repeated")
	if end := w.srv.WaitEnd(t, s.ExecutionID); end.Status != event.StatusCompleted {
		t.Errorf("%+v", end)
	}
	collectortest.Wait(t, "end of the run", func() (int, bool) { n := w.d.runner.running(); return n, n == 0 })
	again("repeated after the end")
	if a := w.srv.WaitAck(t, w.srv.Mode(s.ExecutionID, newChange("manual"))); a.Accepted || a.Reason != "the run has ended" {
		t.Errorf("ended run: %+v", a)
	}
	if n := len(w.changes(c.ID)); n != 1 {
		t.Errorf("%d events for one change", n)
	}
}

func TestModeChangeTakesRequestBack(t *testing.T) {
	t.Parallel()
	w := newModeWorld(t, 0, nil)
	s := w.run("approve this", nil)
	first := w.request(s, 1)
	// A mode that asks too: the request comes back as a new one and is held as usual.
	c := newChange("manual")
	w.srv.Mode(s.ExecutionID, c)
	second := w.request(s, 2)
	if p := w.waitChange(c.ID); p.Status != event.PermissionApplied || p.Withdrawn != 1 {
		t.Errorf("%+v", p)
	}
	if r := w.resolution(first); r.Status != event.ApprovalWithdrawn || r.Reason == "" || r.By != "" {
		t.Errorf("%+v", r)
	}
	if r := w.resolution(second); first == second || r.Status != "" || w.written() {
		t.Errorf("the new request is not held: %+v", r)
	}
	// Under auto the agent goes on without asking.
	c = newChange("auto")
	w.srv.Mode(s.ExecutionID, c)
	if end := w.srv.WaitEnd(t, s.ExecutionID); end.Status != event.StatusCompleted || !w.written() {
		t.Errorf("%+v", end)
	}
	if p := w.waitChange(c.ID); p.Withdrawn != 1 || w.resolution(second).Status != event.ApprovalWithdrawn {
		t.Errorf("%+v", p)
	}
}

// A decision that the server has already, but the collector does not know yet, counts.
func TestModeChangeKeepsDecision(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		last func(w http.ResponseWriter)
		want string
		back int
	}{
		"rejected":    {func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"status":"REJECTED","reason":"never"}`) }, "never", 0},
		"unreachable": {func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }, "no decision", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newModeWorld(t, 0, func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
				if !strings.Contains(r.URL.Path, "/approvals/") {
					return false
				}
				if r.URL.Query().Get("wait") != "0" {
					<-r.Context().Done() // the long poll hears nothing
					return true
				}
				c.last(w)
				return true
			})
			s := w.run("approve this", nil)
			w.request(s, 1)
			m := newChange("auto")
			w.srv.Mode(s.ExecutionID, m)
			if end := w.srv.WaitEnd(t, s.ExecutionID); !strings.Contains(end.Result, c.want) || w.written() {
				t.Errorf("an action that a person may have rejected was repeated: %+v", end)
			}
			if p := w.waitChange(m.ID); p.Status != event.PermissionApplied || p.Withdrawn != c.back {
				t.Errorf("%+v", p)
			}
		})
	}
}

func TestModeChangeFails(t *testing.T) {
	t.Parallel()
	w := newModeWorld(t, 2*time.Second, nil)
	for prompt, want := range map[string]string{"keep mode, approve": "simulated", "ignore mode, approve": "not known"} {
		s := w.run(prompt, nil)
		req := w.request(s, 1)
		c := newChange("auto")
		if a := w.srv.WaitAck(t, w.srv.Mode(s.ExecutionID, c)); !a.Accepted {
			t.Error(a.Reason)
		}
		if p := w.waitChange(c.ID); p.Status != event.PermissionFailed || !strings.Contains(p.Error, want) || p.Withdrawn != 0 {
			t.Errorf("%s: %+v", prompt, p)
		}
		if r := w.resolution(req); r.Status != "" {
			t.Errorf("%s: the request was taken back: %+v", prompt, r)
		}
		w.srv.Decide(req, event.ApprovalRejected, "still held")
		if end := w.srv.WaitEnd(t, s.ExecutionID); !strings.Contains(end.Result, "still held") {
			t.Errorf("%s: %+v", prompt, end)
		}
	}
}

func TestModeChangeRefused(t *testing.T) {
	t.Parallel()
	w := newModeWorld(t, 0, nil)
	s := w.run("sleep 60", nil)
	talk := w.run("sleep 60", func(s *contracts.ExecSpec) { s.Assistant = true })
	refuse := func(name string, id uuid.UUID, c contracts.ModeChange, want string) {
		t.Helper()
		if a := w.srv.WaitAck(t, w.srv.Mode(id, c)); a.Accepted || !strings.Contains(a.Reason, want) {
			t.Errorf("%s: %+v", name, a)
		}
	}
	refuse("bypass", s.ExecutionID, newChange("bypassPermissions"), "not allowed")
	refuse("unknown mode", s.ExecutionID, newChange("yolo"), "not allowed")
	refuse("empty mode", s.ExecutionID, newChange(""), "not allowed")
	refuse("assistant", talk.ExecutionID, newChange("auto"), "assistant")
	refuse("unknown run", uuid.New(), newChange("auto"), "not active")
	rules := w.d.runner.rules()
	rules.Enabled = false
	w.d.runner.setRules(rules)
	refuse("switched off", s.ExecutionID, newChange("auto"), "disabled")
	for _, e := range w.srv.Events() {
		if e.Type == event.PermissionChanged {
			t.Errorf("a refused change has an event: %s", e.Payload)
		}
	}
	// An agent cannot claim a change through "amc emit".
	if _, err := w.d.custom("my-agent", ipc.CustomEvent{Type: event.PermissionChanged, Session: "s"}); err == nil {
		t.Error("a custom agent reported a change")
	}
}

func TestModeOffered(t *testing.T) {
	t.Parallel()
	d := contracts.Descriptor{ExecutionModes: []contracts.ExecutionMode{{ID: "manual"}, {ID: "bypassPermissions"}}}
	if !modeAllowed("manual", d) || modeAllowed("bypassPermissions", d) || modeAllowed("auto", d) {
		t.Error("wrong modes")
	}
}

// fake is a provider whose answers the test gives.
type fake struct {
	results []contracts.ModeResult
}

func (*fake) ParseLine(context.Context, []byte) ([]event.Event, error) { return nil, nil }
func (*fake) Outcome() contracts.Outcome                               { return contracts.Outcome{} }
func (*fake) Encode(contracts.Message) ([]byte, []event.FileDelivery, error) {
	return []byte("m\n"), nil, nil
}
func (*fake) Signals() ([]uuid.UUID, bool)                      { return nil, false }
func (*fake) EncodeMode(c contracts.ModeChange) ([]byte, error) { return []byte(c.Mode + "\n"), nil }
func (f *fake) ModeResults() (out []contracts.ModeResult) {
	out, f.results = f.results, nil
	return out
}

type pipeEnd struct {
	mu     sync.Mutex
	b      strings.Builder
	closed bool
	fail   bool
}

func (p *pipeEnd) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.fail {
		return 0, os.ErrClosed
	}
	return p.b.Write(b)
}
func (p *pipeEnd) Close() error { p.mu.Lock(); defer p.mu.Unlock(); p.closed = true; return nil }
func (p *pipeEnd) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.b.String()
}

func newFakeRun(t *testing.T) (*runner, *run) {
	t.Helper()
	d := contracts.Descriptor{ID: "p", ExecutionModes: []contracts.ExecutionMode{{ID: "manual"}, {ID: "auto"}},
		Capabilities: map[contracts.Capability]contracts.CapabilityInfo{contracts.LivePermissionMode: {Level: contracts.Full}}}
	r := &runner{policy: Execution{Enabled: true}, dir: t.TempDir(), pipe: newTestPipeline(t, Config{MachineID: uuid.New(), Capture: "standard"}), log: quiet,
		files: &files{root: t.TempDir()}, active: map[uuid.UUID]*run{}, done: newRecent(10), modes: newRecent(10), confirm: 50 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	x := &run{spec: contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: "p", ExternalSessionID: uuid.NewString()}, name: d,
		ctx: ctx, end: cancel, stop: make(chan string, 1), finished: make(chan struct{}), session: uuid.New()}
	r.active[x.spec.ExecutionID] = x
	return r, x
}

func spooled(r *runner) (out []string) {
	b, _ := r.pipe.spool.Read(100, 1<<20)
	for _, l := range b.Lines {
		var e event.Event
		var p event.Permission
		if json.Unmarshal(l, &e) == nil && e.Type == event.PermissionChanged && e.DecodePayload(&p) == nil {
			out = append(out, p.Status)
		}
	}
	return out
}

func TestModeBeforeStartAndLate(t *testing.T) {
	t.Parallel()
	r, x := newFakeRun(t)
	acks := make(chan error, 10)
	done := func(err error) { acks <- err }
	c := newChange("auto")
	if err := r.setMode(x.spec.ExecutionID, c, done); err != nil {
		t.Fatal("a run that starts must take the change: ", err)
	}
	if err := r.setMode(x.spec.ExecutionID, c, done); !errors.Is(err, errQueued) { // sent again before the start
		t.Fatal(err)
	}
	w, f := &pipeEnd{}, &fake{}
	r.converse(x, w, contracts.Process{Stdin: []byte("prompt\n"), KeepOpen: true}, f)
	if err := <-acks; err != nil {
		t.Fatal(err)
	}
	if err := r.message(x.spec.ExecutionID, contracts.Message{ID: uuid.New(), Text: "x"}, done); err != nil {
		t.Fatal(err)
	}
	<-acks
	if got := w.String(); got != "prompt\nauto\nm\n" {
		t.Errorf("order of the input: %q", got)
	}
	if err := r.setMode(x.spec.ExecutionID, c, done); !errors.Is(err, errKnown) {
		t.Error("a known change:", err)
	}
	collectortest.Wait(t, "time limit", func() (int, bool) { return 0, slices.Equal(spooled(r), []string{event.PermissionFailed}) })
	// The provider answers late, and somebody else's answer comes too.
	f.results = []contracts.ModeResult{{ID: uuid.New()}, {ID: c.ID}}
	r.line(x, f, []byte("{}"))
	f.results = []contracts.ModeResult{{ID: c.ID}}
	r.line(x, f, []byte("{}"))
	r.endInput(x, "")
	if got := spooled(r); !slices.Equal(got, []string{event.PermissionFailed, event.PermissionApplied}) {
		t.Error(got)
	}
	if err := r.setMode(x.spec.ExecutionID, newChange("manual"), done); !errors.Is(err, errEnded) {
		t.Error("a closed input:", err)
	}
	r.drop(x, true)
}

func TestModeWithoutRun(t *testing.T) {
	t.Parallel()
	acks := make(chan error, 10)
	done := func(err error) { acks <- err }
	r, x := newFakeRun(t) // ends before the process starts
	if err := r.setMode(x.spec.ExecutionID, newChange("auto"), done); err != nil {
		t.Fatal(err)
	}
	r.drop(x, true)
	if err := <-acks; !errors.Is(err, errEnded) {
		t.Error(err)
	}
	r, x = newFakeRun(t) // the process is gone, the collector has not seen it yet
	w := &pipeEnd{fail: true}
	r.converse(x, w, contracts.Process{KeepOpen: true}, &fake{})
	c := newChange("auto")
	if err := r.setMode(x.spec.ExecutionID, c, done); err != nil {
		t.Fatal(err)
	}
	if err := <-acks; !errors.Is(err, errEnded) {
		t.Error(err)
	}
	r.endInput(x, "")
	r.drop(x, true)
	time.Sleep(2 * r.confirm)
	if got := spooled(r); len(got) != 0 {
		t.Error("a change that was never written has an event:", got)
	}
	// A pending change does not hold the run open.
	r, x = newFakeRun(t)
	w = &pipeEnd{}
	r.converse(x, w, contracts.Process{KeepOpen: true}, &fake{})
	if err := r.setMode(x.spec.ExecutionID, newChange("auto"), done); err != nil {
		t.Fatal(err)
	}
	<-acks
	r.signals(x, turnOver{})
	if w.mu.Lock(); !w.closed {
		t.Error("the input stays open for a change")
	}
	w.mu.Unlock()
	r.endInput(x, "")
	r.drop(x, true)
	time.Sleep(2 * r.confirm)
	if got := spooled(r); len(got) != 0 {
		t.Error("the run ended first, the server settles the change:", got)
	}
}

type turnOver struct{ fake }

func (turnOver) Signals() ([]uuid.UUID, bool)                                   { return nil, true }
func (turnOver) ParseLine(context.Context, []byte) ([]event.Event, error)       { return nil, nil }
func (turnOver) Outcome() contracts.Outcome                                     { return contracts.Outcome{} }
func (turnOver) Encode(contracts.Message) ([]byte, []event.FileDelivery, error) { return nil, nil, nil }

// A request that the provider made under the old mode may arrive after the confirmation.
func TestHolds(t *testing.T) {
	t.Parallel()
	var h holds
	add := func(began time.Time) (*hold, context.Context) {
		ctx, cancel := context.WithCancelCause(context.Background())
		return h.add(began, cancel), ctx
	}
	at := time.Now()
	one, c1 := add(at.Add(-time.Second))
	two, c2 := add(at.Add(-time.Second))
	h.settle(two)
	if got := h.withdraw("auto", at); len(got) != 1 || got[0] != one || context.Cause(c1) != error(withdrawn{"auto"}) || c2.Err() != nil {
		t.Errorf("%v", got)
	}
	late, c3 := add(at.Add(-time.Millisecond))
	next, c4 := add(at.Add(time.Millisecond))
	if c3.Err() == nil || c4.Err() != nil {
		t.Error("only a request from before the change is taken back")
	}
	if got := h.withdraw("manual", time.Now()); len(got) != 1 || got[0] != next {
		t.Error("a request was taken back twice")
	}
	for _, x := range []*hold{one, late, next} {
		h.settle(x)
	}
}

func TestModeChangesInParallel(t *testing.T) {
	t.Parallel()
	w := newModeWorld(t, 0, nil)
	s := w.run("approve sleep 1", nil)
	w.request(s, 1)
	var n atomic.Int32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			mode := []string{"manual", "auto"}[i%2]
			if w.srv.WaitAck(t, w.srv.Mode(s.ExecutionID, newChange(mode))).Accepted {
				n.Add(1)
			}
		})
	}
	wg.Wait()
	for i := 1; ; i++ { // the last mode may ask again
		end := false
		for _, e := range w.srv.Events() {
			var p event.Execution
			if e.Type == event.ExecutionUpdated && e.DecodePayload(&p) == nil && p.Status != event.StatusRunning {
				end = true
			}
			var a event.ApprovalRequest
			if e.Type == event.ApprovalRequested && e.DecodePayload(&a) == nil && w.resolution(a.ApprovalID).Status == "" {
				w.srv.Decide(a.ApprovalID, event.ApprovalApproved, "")
			}
		}
		if end {
			break
		}
		if i > 1000 {
			t.Fatal("the run does not end")
		}
		time.Sleep(10 * time.Millisecond)
	}
	applied := 0
	for _, e := range w.srv.Events() {
		if e.Type == event.PermissionChanged {
			applied++
		}
	}
	if applied != int(n.Load()) || applied == 0 {
		t.Errorf("%d events for %d accepted changes", applied, n.Load())
	}
}

// The report of a confirmed change comes before the end of the run, or the server would
// settle the change by itself.
func TestModeReportedBeforeEnd(t *testing.T) {
	t.Parallel()
	r, x := newFakeRun(t)
	f, acks := &fake{}, make(chan error, 1)
	r.converse(x, &pipeEnd{}, contracts.Process{KeepOpen: true}, f)
	c := newChange("auto")
	if err := r.setMode(x.spec.ExecutionID, c, func(err error) { acks <- err }); err != nil {
		t.Fatal(err)
	}
	<-acks
	ctx, cancel := context.WithCancelCause(context.Background())
	h := x.holds.add(time.Now(), cancel)
	time.AfterFunc(50*time.Millisecond, func() { <-ctx.Done(); h.back = true; x.holds.settle(h) })
	f.results = []contracts.ModeResult{{ID: c.ID}}
	r.line(x, f, []byte("{}")) // does not wait for the request
	r.endInput(x, "")
	if got := spooled(r); !slices.Equal(got, []string{event.PermissionApplied}) {
		t.Error("the run ended before the report:", got)
	}
	r.drop(x, true)
}

// The server repeats a command until its answer comes, which waits for a busy writer.
func TestRepeatsWhileWriterIsBusy(t *testing.T) {
	t.Parallel()
	r, x := newFakeRun(t)
	r.confirm = time.Minute
	w, acks := &pipeEnd{}, make(chan error, 300)
	done := func(err error) { acks <- err }
	w.mu.Lock() // the provider does not read the prompt yet
	r.converse(x, w, contracts.Process{Stdin: []byte("prompt\n"), KeepOpen: true}, &fake{})
	c, m := newChange("auto"), contracts.Message{ID: uuid.New(), Text: "x"}
	for i := range 100 {
		want := errQueued
		if i == 0 {
			want = nil
		}
		if err := r.setMode(x.spec.ExecutionID, c, done); !errors.Is(err, want) {
			t.Errorf("change %d: %v", i, err)
		}
		if err := r.message(x.spec.ExecutionID, m, done); !errors.Is(err, want) {
			t.Errorf("message %d: %v", i, err)
		}
	}
	w.mu.Unlock()
	for range 2 {
		if err := <-acks; err != nil {
			t.Error(err)
		}
	}
	collectortest.Wait(t, "empty queue", func() (int, bool) {
		x.in.mu.Lock()
		defer x.in.mu.Unlock()
		return 0, len(x.in.queued) == 0
	})
	if got := w.String(); got != "prompt\nauto\nm\n" || len(acks) != 0 {
		t.Errorf("%q, %d more answers", got, len(acks))
	}
	if err := r.setMode(x.spec.ExecutionID, c, done); !errors.Is(err, errKnown) {
		t.Error(err)
	}
	if err := r.message(x.spec.ExecutionID, m, done); !errors.Is(err, errKnown) {
		t.Error(err)
	}
	r.endInput(x, "")
	r.drop(x, true)
}

func TestRepeatedCommandsDuringDownload(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var open []map[string]any // repeated until they are answered
	acks := map[string][]string{}
	polls := 0
	release := make(chan struct{})
	w := newModeWorld(t, 0, func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		if strings.Contains(r.URL.Path, "/attachments/") {
			<-release
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/commands") && len(open) > 0 {
			polls++
			_ = json.NewEncoder(w).Encode(map[string]any{"commands": open})
			return true
		}
		for i, c := range open {
			if id := c["id"].(uuid.UUID).String(); strings.Contains(r.URL.Path, "/commands/"+id) {
				acks[id] = append(acks[id], string(body))
				open = slices.Delete(open, i, i+1)
				w.WriteHeader(http.StatusNoContent)
				return true
			}
		}
		return false
	})
	s := w.run("sleep 4", nil)
	w.srv.WaitEvent(t, "tool call", func(e event.Event) bool { return e.Type == event.ToolStarted })
	c := newChange("auto")
	one, two := contracts.Message{ID: uuid.New(), Text: "one", Attachments: []contracts.Attachment{w.srv.File("a.txt", "a")}}, contracts.Message{ID: uuid.New(), Text: "two"}
	mu.Lock()
	open = []map[string]any{{"id": one.ID, "type": "message", "execution_id": s.ExecutionID, "message": one},
		{"id": c.ID, "type": "permission_mode", "execution_id": s.ExecutionID, "change": c}}
	mu.Unlock()
	time.Sleep(700 * time.Millisecond)
	mu.Lock()
	open = append(open, map[string]any{"id": two.ID, "type": "message", "execution_id": s.ExecutionID, "message": two})
	mu.Unlock()
	time.Sleep(800 * time.Millisecond)
	mu.Lock()
	if polls < 3 || polls > 12 {
		t.Errorf("%d polls in 1.5 s", polls)
	}
	if len(acks) != 0 {
		t.Errorf("answers before the write: %v", acks)
	}
	mu.Unlock()
	close(release)
	if p := w.waitChange(c.ID); p.Status != event.PermissionApplied {
		t.Errorf("%+v", p)
	}
	if end := w.srv.WaitEnd(t, s.ExecutionID); !strings.HasSuffix(end.Result, "two") {
		t.Errorf("%+v", end)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, id := range []uuid.UUID{one.ID, c.ID, two.ID} {
		if a := acks[id.String()]; len(a) != 1 || !strings.Contains(a[0], `"accepted":true`) {
			t.Errorf("answers: %q", a)
		}
	}
}
