package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/collector/spool"
	"missioncontrol/internal/event"
	"missioncontrol/internal/redact"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func testEvent(session, key string) event.Event {
	s := event.SessionID("p", uuid.Nil, session)
	e := event.Event{EventID: event.ID(s, key), SchemaVersion: 1, Type: event.MessageUser, Timestamp: time.Now().UTC(), Provider: "p",
		SessionID: &s, Source: event.SourceCustom, Basis: event.Reported, Severity: event.Info}
	e.SetPayload(event.Message{Text: key})
	return e
}

func sessionEvent(session, cwd string) event.Event {
	e := testEvent(session, "start:"+cwd)
	e.Type = event.SessionStarted
	e.SetPayload(event.Session{Cwd: cwd})
	return e
}

func newTestPipeline(t *testing.T, c Config) *pipeline {
	t.Helper()
	if c.SpoolMaxBytes == 0 {
		c.SpoolMaxBytes = 1 << 20
	}
	sp, err := spool.Open(t.TempDir(), c.SpoolMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	red, err := redact.New("standard", nil)
	if err != nil {
		t.Fatal(err)
	}
	return newPipeline(c, sp, red, quiet)
}

func newTestSender(t *testing.T, srv *collectortest.Server, n int) *sender {
	t.Helper()
	p := newTestPipeline(t, Config{})
	for i := range n {
		if err := p.emit(context.Background(), testEvent("s", string(rune('a'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	return &sender{api: newAPI(srv.URL, collectortest.Token), spool: p.spool, log: quiet, report: func(error) {},
		retry: backoff{min: time.Millisecond, max: 5 * time.Millisecond}}
}

func start(t *testing.T, f func(context.Context)) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f(ctx) }()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func TestSenderRetries(t *testing.T) {
	t.Parallel()
	srv := collectortest.New(t)
	var calls atomic.Int32
	var limited, after atomic.Int64
	srv.Intercept = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		switch calls.Add(1) {
		case 1, 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 3:
			hj, _, _ := w.(http.Hijacker).Hijack()
			hj.Close()
		case 4:
			limited.Store(time.Now().UnixNano())
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			after.CompareAndSwap(0, time.Now().UnixNano())
			return false
		}
		return true
	}
	s := newTestSender(t, srv, 5)
	start(t, s.run)
	collectortest.Wait(t, "delivery", func() (int, bool) { n := len(srv.Events()); return n, n == 5 })
	if d := time.Duration(after.Load() - limited.Load()); d < time.Second {
		t.Errorf("Retry-After was ignored: %v", d)
	}
	collectortest.Wait(t, "acknowledged spool", func() (int64, bool) { n := s.spool.Stats().Events; return n, n == 0 })
	if s.sent.Load() != 5 || s.discarded.Load() != 0 {
		t.Errorf("sent %d, discarded %d", s.sent.Load(), s.discarded.Load())
	}
}

func TestSenderSplits(t *testing.T) {
	t.Parallel()
	srv := collectortest.New(t)
	srv.Intercept = func(w http.ResponseWriter, _ *http.Request, body []byte) bool {
		if bytes.Contains(body, []byte(`"text":"c"`)) {
			w.WriteHeader(http.StatusBadRequest)
			return true
		}
		if bytes.Count(body, []byte(`"event_id"`)) > 2 {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return true
		}
		return false
	}
	s := newTestSender(t, srv, 7)
	if err := s.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.Events()); n != 6 || s.discarded.Load() != 1 || s.spool.Stats().Events != 0 {
		t.Errorf("%d events arrived, %d discarded, %d left", n, s.discarded.Load(), s.spool.Stats().Events)
	}
}

func TestPipeline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	in, out := filepath.Join(base, "work"), filepath.Join(base, "work-other")
	secret := filepath.Join(in, "secret")
	_ = os.MkdirAll(secret, 0o700)
	_ = os.Mkdir(out, 0o700)
	link := filepath.Join(base, "link")
	_ = os.Symlink(secret, link)
	p := newTestPipeline(t, Config{IncludePaths: []string{in}, ExcludePaths: []string{secret}, MachineID: uuid.New()})
	file := func(session, path string) event.Event {
		e := testEvent(session, "file:"+path)
		e.Type = event.FileModified
		e.SetPayload(event.File{Path: path, Change: "modified"})
		return e
	}
	tool := testEvent("in", "tool")
	tool.Type = event.ToolStarted
	tool.SetPayload(event.Tool{Name: "Read", Kind: "file_read", Input: map[string]any{"file_path": secret + "/x"}, InputSummary: secret + "/x"})
	patch := testEvent("in", "patch")
	patch.Type, patch.Summary = event.ToolStarted, "apply_patch "+secret+"/b"
	patch.SetPayload(event.Tool{Name: "apply_patch", Kind: "file_write", InputSummary: in + "/a " + secret + "/b", Input: map[string]any{"files": []string{in + "/a", secret + "/b"}}})
	if err := p.emit(ctx,
		testEvent("unknown", "no directory yet"),
		sessionEvent("in", in), testEvent("in", "kept"), testEvent("in", "kept"), file("in", in+"/a"), file("in", secret+"/a"), tool, patch,
		sessionEvent("out", out), testEvent("out", "outside"),
		sessionEvent("linked", link), testEvent("linked", "through a link"),
	); err != nil {
		t.Fatal(err)
	}
	b, _ := p.spool.Read(100, 1<<20)
	all := string(bytes.Join(b.Lines, []byte("\n")))
	if len(b.Lines) != 5 || !strings.Contains(all, `"kept"`) || strings.Contains(all, "secret/") {
		t.Errorf("%d lines:\n%s", len(b.Lines), all)
	}
	exec, task := uuid.New(), uuid.New()
	managed := testEvent("managed", "x")
	p.manage(*managed.SessionID, managedSession{exec, task})
	if err := p.emit(ctx, managed); err != nil {
		t.Fatal(err)
	}
	b, _ = p.spool.Read(100, 1<<20)
	var e event.Event
	_ = json.Unmarshal(b.Lines[len(b.Lines)-1], &e)
	if e.ExecutionID == nil || *e.ExecutionID != exec || *e.TaskID != task || e.MachineID != p.machine {
		t.Errorf("the run is not on its event: %+v", e)
	}
}

func TestRecent(t *testing.T) {
	t.Parallel()
	r := newRecent(10)
	var ids []uuid.UUID
	for range 25 {
		id := uuid.New()
		ids = append(ids, id)
		r.add(id)
		if len(r.cur)+len(r.old) > 20 {
			t.Fatal("it grows")
		}
	}
	if !r.has(ids[24]) || !r.has(ids[15]) || r.has(ids[0]) {
		t.Error("wrong memory")
	}
}

func TestPolicy(t *testing.T) {
	t.Parallel()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root, evil := filepath.Join(base, "root"), filepath.Join(base, "root-evil")
	_ = os.MkdirAll(filepath.Join(root, "repo"), 0o700)
	_ = os.Mkdir(evil, 0o700)
	_ = os.Symlink(evil, filepath.Join(root, "escape"))
	_ = os.Symlink(filepath.Join(root, "repo"), filepath.Join(base, "into"))
	_ = os.WriteFile(filepath.Join(root, "file"), nil, 0o600)
	x := Execution{Enabled: true, AllowedRoots: []string{root}, MaxConcurrent: 1}
	d := contracts.Descriptor{ExecutionModes: []contracts.ExecutionMode{{ID: "manual"}, {ID: "bypassPermissions"}}}
	good := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Prompt: "x", Cwd: filepath.Join(root, "repo"), PermissionMode: "manual",
		ExternalSessionID: uuid.NewString(), Model: "claude-opus-5-6[1m]", AllowedTools: []string{"Read", "Bash(git log:*)", "mcp__a__b"}, Worktree: "wt_1"}
	if cwd, err := x.check(good, d); err != nil || cwd != good.Cwd {
		t.Fatal(cwd, err)
	}
	linked := good
	linked.Cwd = filepath.Join(base, "into")
	if cwd, err := x.check(linked, d); err != nil || cwd != good.Cwd {
		t.Errorf("a link into the root: %s %v", cwd, err)
	}
	for name, change := range map[string]func(*contracts.ExecSpec){
		"parent path":      func(s *contracts.ExecSpec) { s.Cwd = root + "/repo/../../root-evil" },
		"sibling prefix":   func(s *contracts.ExecSpec) { s.Cwd = evil },
		"symlink escape":   func(s *contracts.ExecSpec) { s.Cwd = root + "/escape" },
		"relative":         func(s *contracts.ExecSpec) { s.Cwd = "repo" },
		"missing":          func(s *contracts.ExecSpec) { s.Cwd = root + "/none" },
		"file":             func(s *contracts.ExecSpec) { s.Cwd = root + "/file" },
		"bypass":           func(s *contracts.ExecSpec) { s.PermissionMode = "bypassPermissions" },
		"unknown mode":     func(s *contracts.ExecSpec) { s.PermissionMode = "" },
		"worktree path":    func(s *contracts.ExecSpec) { s.Worktree = "../x" },
		"worktree flag":    func(s *contracts.ExecSpec) { s.Worktree = "-x" },
		"resume, worktree": func(s *contracts.ExecSpec) { s.Resume = true },
		"session":          func(s *contracts.ExecSpec) { s.ExternalSessionID = "--help" },
		"session form":     func(s *contracts.ExecSpec) { s.ExternalSessionID = "{" + s.ExternalSessionID + "}" },
		"model":            func(s *contracts.ExecSpec) { s.Model = "--dangerously-skip-permissions" },
		"tool":             func(s *contracts.ExecSpec) { s.AllowedTools = []string{"--settings"} },
		"tool newline":     func(s *contracts.ExecSpec) { s.AllowedTools = []string{"Bash(a\nb)"} },
		"prompt":           func(s *contracts.ExecSpec) { s.Prompt = "" },
	} {
		s := good
		change(&s)
		if _, err := x.check(s, d); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, off := range []Execution{{AllowedRoots: x.AllowedRoots}, {Enabled: true}} {
		if _, err := off.check(good, d); err == nil {
			t.Errorf("%+v accepted a run", off)
		}
	}
}

func TestAssistantRuns(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	a, err := mock.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{policy: Execution{Enabled: true, AllowedRoots: []string{t.TempDir()}, MaxConcurrent: 1}, dir: filepath.Join(state, "runs"), state: state,
		adapters: map[string]contracts.Adapter{a.Descriptor().ID: a}, pipe: newTestPipeline(t, Config{MachineID: uuid.New(), Capture: "standard"}), log: quiet, active: map[uuid.UUID]*run{}, done: newRecent(10)}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := func() contracts.ExecSpec {
		return contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: a.Descriptor().ID, Prompt: "x", Cwd: "/etc", PermissionMode: "acceptEdits",
			ExternalSessionID: uuid.NewString(), AllowedTools: []string{"Bash"}, AddDirs: []string{"/etc"}, Assistant: true}
	}
	for range maxAssistants {
		x, err := r.admit(spec())
		if err != nil {
			t.Fatal(err)
		}
		if own, _ := assistantDir(state); x.cwd != own || x.spec.PermissionMode != a.Descriptor().ExecutionModes[0].ID || x.spec.AllowedTools != nil || x.spec.AddDirs != nil {
			t.Errorf("the server chose the limits: %s %+v", x.cwd, x.spec)
		}
	}
	if _, err := r.admit(spec()); err == nil {
		t.Error("too many conversations")
	}
	tidy := func() contracts.ExecSpec { s := spec(); s.Isolated = true; return s }
	if _, err := r.admit(tidy()); err != nil {
		t.Errorf("conversations took the place of a run without tools: %v", err)
	}
	if _, err := r.admit(tidy()); err == nil {
		t.Error("too many runs without tools")
	}
	work := spec()
	work.Assistant, work.AllowedTools, work.AddDirs, work.PermissionMode = false, nil, nil, a.Descriptor().ExecutionModes[0].ID
	if _, err := r.admit(work); err == nil {
		t.Error("a task ran outside the allowed folders")
	}
	work.Cwd = r.policy.AllowedRoots[0]
	if _, err := r.admit(work); err != nil {
		t.Errorf("conversations took the place of a task: %v", err)
	}
	r.policy.Enabled = false
	if _, err := r.admit(spec()); err == nil {
		t.Error("a conversation ran although runs are off")
	}
}

func TestConfig(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a", "collector.json")
	c := DefaultConfig()
	c.MachineID, c.ServerURL, c.Token, c.ExcludePaths = uuid.Nil, "http://127.0.0.1:1/", "x", []string{"~/private"}
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadConfig(path)
	if err != nil || a.MachineID == uuid.Nil || a.MachineID != b.MachineID {
		t.Errorf("machine ID %v then %v, %v", a.MachineID, b.MachineID, err)
	}
	if a.ServerURL != "http://127.0.0.1:1" || !filepath.IsAbs(a.ExcludePaths[0]) || a.Execution.Enabled {
		t.Errorf("%+v", a)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	for _, bad := range []func(*Config){
		func(c *Config) { c.Capture = "all" }, func(c *Config) { c.ServerURL = "ftp://x" },
		func(c *Config) { c.ServerURL = "http://u:p@x" }, func(c *Config) { c.IncludePaths = []string{"rel"} },
	} {
		c := DefaultConfig()
		c.ServerURL = "http://x"
		bad(&c)
		if c.normalize() == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}

func TestLineWriter(t *testing.T) {
	t.Parallel()
	var got []string
	w := &lineWriter{max: 10, line: func(b []byte) { got = append(got, string(b)) }}
	for _, s := range []string{"ab", "c\nde", "f\n\n", strings.Repeat("x", 11), "yy\nok\nlast"} {
		_, _ = w.Write([]byte(s))
	}
	w.flush()
	if !slices.Equal(got, []string{"abc", "def", "ok", "last"}) {
		t.Errorf("%q", got)
	}
}

func testDaemon(t *testing.T, srv *collectortest.Server, state string) *Daemon {
	t.Helper()
	c := DefaultConfig()
	c.ServerURL, c.Token = srv.URL, collectortest.Token
	d, err := New(Options{Config: c, StateDir: state, Log: quiet, Reserved: []string{"claude-code"},
		Heartbeat: 20 * time.Millisecond, InboxPoll: 20 * time.Millisecond, CommandWait: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDaemon(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := collectortest.New(t)
	// Long enough that the socket needs another place.
	state := filepath.Join(t.TempDir(), strings.Repeat("long-directory-name-", 5))
	_ = os.MkdirAll(state, 0o700)
	offline := ipc.CustomEvent{Type: event.SessionStarted, Session: "s1", Key: "start", Summary: "from the inbox"}
	if err := ipc.WriteInbox(state, ipc.Message{Provider: "my-agent", Custom: []ipc.CustomEvent{offline}}); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ipc.InboxDir(state), "0-bad.json"), []byte("{"), 0o600)
	d := testDaemon(t, srv, state)
	if _, err := New(d.opt); err == nil {
		t.Error("a second collector started on the same state")
	}
	stop := start(t, func(ctx context.Context) { _ = d.Run(ctx) })
	srv.WaitEvent(t, "inbox event", func(e event.Event) bool { return e.Summary == "from the inbox" })
	if left, _ := os.ReadDir(ipc.InboxDir(state)); len(left) != 0 {
		collectortest.Wait(t, "empty inbox", func() (int, bool) { l, _ := os.ReadDir(ipc.InboxDir(state)); return 0, len(l) == 0 })
	}
	online := ipc.CustomEvent{Type: event.ApprovalRequested, Session: "s1", ToolCall: "t1", Payload: json.RawMessage(`{"tool_name":"x","decidable":true}`)}
	if _, err := ipc.Send(ctx, state, ipc.Message{Provider: "my-agent", Custom: []ipc.CustomEvent{online}}); err != nil {
		t.Fatal(err)
	}
	e := srv.WaitEvent(t, "approval", func(e event.Event) bool { return e.Type == event.ApprovalRequested })
	var a event.ApprovalRequest
	if err := e.DecodePayload(&a); err != nil || a.Decidable || a.ApprovalID == uuid.Nil {
		t.Errorf("%+v %v", a, err)
	}
	for _, m := range []ipc.Message{
		{Provider: "claude-code", Custom: []ipc.CustomEvent{offline}},
		{Provider: "Bad Name", Custom: []ipc.CustomEvent{offline}},
		{Provider: "my-agent", Custom: []ipc.CustomEvent{{Type: event.ExecutionUpdated, Session: "s"}}},
		{Provider: "my-agent", Custom: []ipc.CustomEvent{{Type: "nonsense", Session: "s"}}},
		{Provider: "none", Hook: &contracts.HookInput{Body: []byte("{}")}},
		{Provider: "my-agent"},
	} {
		if _, err := ipc.Send(ctx, state, m); err == nil {
			t.Errorf("accepted %+v", m)
		}
	}
	var h Heartbeat
	if err := ipc.Call(ctx, state, http.MethodGet, "/v1/status", nil, &h); err != nil || h.Health.Capture != "standard" || h.Health.MaxExecutions != 2 {
		t.Errorf("%+v %v", h, err)
	}
	hb := collectortest.Wait(t, "heartbeat", func() (json.RawMessage, bool) {
		if l := srv.Heartbeats(); len(l) > 0 {
			return l[0], true
		}
		return nil, false
	})
	if bytes.Contains(hb, []byte("live_sessions")) || !bytes.Contains(hb, []byte(`"providers":[]`)) {
		t.Errorf("heartbeat: %s", hb)
	}
	// Events that come while the server is away survive a restart.
	stop()
	srv2 := collectortest.New(t)
	var up atomic.Bool
	srv2.Intercept = func(w http.ResponseWriter, _ *http.Request, _ []byte) bool {
		if !up.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return true
		}
		return false
	}
	d = testDaemon(t, srv2, state)
	stop = start(t, func(ctx context.Context) { _ = d.Run(ctx) })
	collectortest.Wait(t, "socket", func() (int, bool) {
		_, err := ipc.Send(ctx, state, ipc.Message{Provider: "my-agent", Custom: []ipc.CustomEvent{{Type: event.MessageUser, Session: "s1", Key: "k", Summary: "kept"}}})
		return 0, err == nil
	})
	stop()
	if len(srv2.Events()) != 0 {
		t.Error("events arrived at a server that was away")
	}
	up.Store(true)
	d = testDaemon(t, srv2, state)
	start(t, func(ctx context.Context) { _ = d.Run(ctx) })
	srv2.WaitEvent(t, "kept event", func(e event.Event) bool { return e.Summary == "kept" })
}
