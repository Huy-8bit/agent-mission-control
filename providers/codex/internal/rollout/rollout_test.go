package rollout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

var testEnv = contracts.Env{MachineID: uuid.MustParse("11111111-1111-1111-1111-111111111111"), Capture: "standard"}

const (
	rootThread = "00000000-0000-7000-8000-000000000001"
	subThread  = "00000000-0000-7000-8000-000000000002"
	runThread  = "00000000-0000-7000-8000-000000000005"
)

var all = time.Unix(0, 0)

type memState struct {
	mu sync.Mutex
	m  map[string]string
}

func newState() *memState { return &memState{m: map[string]string{}} }

func (s *memState) Get(k string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok
}
func (s *memState) Set(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}
func (s *memState) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, k)
	return nil
}

type sink struct {
	mu     sync.Mutex
	events []event.Event
}

func (s *sink) emit(_ context.Context, e ...event.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e...)
	return nil
}

func (s *sink) ids() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []uuid.UUID
	for _, e := range s.events {
		out = append(out, e.EventID)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return out
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func logPath(dir, name string) string {
	return filepath.Join(dir, "sessions", "2026", "01", "02", "rollout-2026-01-02T10-00-00-"+name+".jsonl")
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// tree makes a Codex home with the named fixtures.
func tree(t *testing.T, names ...string) *Source {
	t.Helper()
	s := &Source{Dir: t.TempDir(), Backfill: 100 * 365 * 24 * time.Hour}
	for _, n := range names {
		write(t, logPath(s.Dir, n), fixture(t, n))
	}
	return s
}

func imported(t *testing.T, s *Source) *sink {
	t.Helper()
	got := &sink{}
	if err := s.Import(context.Background(), testEnv, all, got.emit); err != nil {
		t.Fatal(err)
	}
	for _, e := range got.events {
		if err := e.Validate(time.Now()); err != nil {
			t.Errorf("%s: %v", e.Type, err)
		}
		if e.Provider != ID || e.SessionID == nil || e.AgentID == nil {
			t.Errorf("%s: wrong envelope", e.Type)
		}
		b, _ := json.Marshal(e)
		if strings.Contains(string(b), "SECRET") {
			t.Errorf("forbidden text in %s", b)
		}
	}
	return got
}

func payload[T any](t *testing.T, e event.Event) (v T) {
	t.Helper()
	if err := e.DecodePayload(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func ofType(events []event.Event, types ...event.Type) []event.Event {
	var out []event.Event
	for _, e := range events {
		if slices.Contains(types, e.Type) {
			out = append(out, e)
		}
	}
	return out
}

func TestConversion(t *testing.T) {
	t.Parallel()
	got := imported(t, tree(t, "root")).events
	count := map[event.Type]int{}
	for _, e := range got {
		count[e.Type]++
	}
	want := map[event.Type]int{event.SessionStarted: 1, event.AgentStarted: 1, event.SessionUpdated: 5, event.AgentUpdated: 4,
		event.MessageUser: 1, event.MessageAssistant: 1, event.ToolStarted: 3, event.ToolCompleted: 4, event.ToolFailed: 1,
		event.FileRead: 1, event.FileModified: 3, event.UsageUpdated: 1}
	for typ, n := range want {
		if count[typ] != n {
			t.Errorf("%s: %d, want %d", typ, count[typ], n)
		}
		delete(count, typ)
	}
	if len(count) > 0 {
		t.Errorf("more events: %v", count)
	}
	read := ofType(got, event.FileRead)[0]
	if f := payload[event.File](t, read); f.Path != "/home/dev/demo/main.go" || read.Basis != event.Inferred {
		t.Errorf("%+v %s", f, read.Basis)
	}
	failed := ofType(got, event.ToolFailed)[0]
	tool := payload[event.Tool](t, failed)
	if tool.Command.Command != "go test ./..." || *tool.Command.ExitCode != 1 || *tool.DurationMS != 1500 || tool.Status != event.StatusFailed {
		t.Errorf("%+v", tool)
	}
	for _, e := range ofType(got, event.ToolStarted) {
		if e.External.ToolCall == failed.External.ToolCall && failed.Timestamp.Sub(e.Timestamp) != time.Second {
			t.Errorf("times %s %s", e.Timestamp, failed.Timestamp)
		}
	}
	changes := map[string]event.File{}
	for _, e := range ofType(got, event.FileModified) {
		f := payload[event.File](t, e)
		changes[filepath.Base(f.Path)] = f
	}
	if f := changes["new.go"]; f.Change != "created" || *f.Added != 3 {
		t.Errorf("%+v", f)
	}
	if f := changes["main.go"]; f.Change != "modified" || *f.Added != 1 || *f.Removed != 1 {
		t.Errorf("%+v", f)
	}
	if f := changes["gone.go"]; f.Change != "deleted" || f.Patch != "" {
		t.Errorf("%+v", f)
	}
	u := payload[event.Usage](t, ofType(got, event.UsageUpdated)[0])
	if u != (event.Usage{Key: "resp_1", Scope: "message", Model: "gpt-test", InputTokens: 400, OutputTokens: 50, CacheReadTokens: 600}) {
		t.Errorf("usage %+v", u)
	}
	if m := payload[event.Message](t, ofType(got, event.MessageUser)[0]); m.Text != "Fix the parser" || m.Synthetic {
		t.Errorf("%+v", m)
	}
}

func TestSubAgents(t *testing.T) {
	t.Parallel()
	got := imported(t, tree(t, "sub", "guardian")).events
	session := event.SessionID(ID, testEnv.MachineID, rootThread)
	for _, e := range got {
		if *e.SessionID != session || e.External.Session != rootThread || *e.AgentID == event.AgentID(session, "") {
			t.Errorf("%s is not of a sub-agent of the root: %+v", e.Type, e.External)
		}
		if e.Type == event.SessionStarted || e.Type == event.SessionUpdated || e.Type == event.MessageUser {
			t.Errorf("%s from a sub-agent", e.Type)
		}
	}
	starts := ofType(got, event.AgentStarted)
	if len(starts) != 2 || *starts[0].ParentAgentID != event.AgentID(session, "") {
		t.Fatalf("starts %+v", starts)
	}
	if payload[event.Agent](t, starts[0]).Name != "Ada" {
		starts[0] = starts[1] // the reviewer comes first by file name
	}
	a := payload[event.Agent](t, starts[0])
	if a.Name != "Ada" || a.AgentType != "explorer" || *starts[0].AgentID != event.AgentID(session, subThread) {
		t.Errorf("%+v", a)
	}
	if n := len(ofType(got, event.AgentCompleted)); n != 2 {
		t.Errorf("%d ends", n)
	}
	if n := len(ofType(got, event.UsageUpdated)); n != 2 {
		t.Errorf("%d usage", n)
	}
	if n := len(ofType(got, event.MessageAssistant)); n != 1 { // not the reviewer's
		t.Errorf("%d messages", n)
	}
}

func TestNestedParent(t *testing.T) {
	t.Parallel()
	l := line{Payload: []byte(`{"id":"c","session_id":"a","source":{"subagent":{"thread_spawn":{"parent_thread_id":"b","depth":2}}}}`)}
	if th := newThread(l); th.root != "a" || th.parent != "b" || !th.sub {
		t.Errorf("%+v", th)
	}
}

func TestLegacyLog(t *testing.T) {
	t.Parallel()
	got := imported(t, tree(t, "legacy")).events
	user, say := ofType(got, event.MessageUser), ofType(got, event.MessageAssistant)
	if len(user) != 1 || len(say) != 1 || payload[event.Message](t, user[0]).Text != "Old question" {
		t.Errorf("%d %d", len(user), len(say))
	}
}

func TestManaged(t *testing.T) {
	t.Parallel()
	s := tree(t, "managed")
	s.Resolve = func(thread string) (string, bool) { return "run-1", thread == runThread }
	got := imported(t, s).events
	if n := len(ofType(got, event.SessionStarted, event.AgentStarted)); n != 0 {
		t.Errorf("%d starts", n)
	}
	for _, e := range got {
		if e.External.Session != "run-1" || e.Timestamp.Before(time.Date(2026, 1, 2, 10, 0, 57, 0, time.UTC)) {
			t.Errorf("%s at %s is of the exec turn", e.Type, e.Timestamp)
		}
	}
	msgs := ofType(got, event.MessageUser, event.MessageAssistant)
	if len(msgs) != 1 || payload[event.Message](t, msgs[0]).Text != "Typed in the app" {
		t.Errorf("messages %d", len(msgs))
	}
	if u := ofType(got, event.UsageUpdated); len(u) != 1 || payload[event.Usage](t, u[0]).Key != "resp_5" {
		t.Errorf("usage %d", len(u))
	}
	// The sub-agents of a managed session are reported.
	s = tree(t, "sub")
	s.Resolve = func(string) (string, bool) { return "run-1", true }
	if got := imported(t, s).events; len(ofType(got, event.AgentStarted, event.ToolCompleted)) != 2 {
		t.Errorf("sub-agent: %d events", len(got))
	}
}

// watch runs Watch until it has been quiet for a while.
func watch(t *testing.T, s *Source, state contracts.StateStore, got *sink, until int) {
	t.Helper()
	s.filePoll, s.dirPoll = 5*time.Millisecond, 10*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Watch(ctx, testEnv, state, got.emit) }()
	for end := time.Now().Add(5 * time.Second); len(got.ids()) < until && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

var names = []string{"root", "sub", "guardian", "legacy", "managed"}

func TestWatchGivesTheSameIDsAsImport(t *testing.T) {
	t.Parallel()
	s := tree(t, names...)
	want := imported(t, s).ids()
	if len(slices.Compact(slices.Clone(want))) < len(want)-1 { // the threads never share an event
		t.Error("event IDs repeat")
	}
	got := &sink{}
	watch(t, s, newState(), got, len(want))
	if !slices.Equal(got.ids(), want) {
		t.Errorf("watch gave %d events, import %d", len(got.ids()), len(want))
	}
}

func TestRestartAndPartialLine(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"root", "managed", "sub", "legacy"} {
		s := tree(t, name)
		s.Resolve = func(thread string) (string, bool) { return thread, thread == runThread }
		want := imported(t, s).ids()
		whole := fixture(t, name)
		lines := bytes.SplitAfter(whole, []byte("\n"))
		state, got, cut := newState(), &sink{}, 0
		for i, l := range lines[:len(lines)-1] {
			// Stop in the middle of each line in turn, with a new process every time.
			write(t, logPath(s.Dir, name), whole[:cut+len(l)/2])
			r := s.reader(testEnv, state, got.emit, all)
			r.src.settle = time.Millisecond
			r.scan(all)
			if err := r.poll(context.Background()); err != nil {
				t.Fatal(err)
			}
			if v, _ := state.Get("rollout:" + filepath.Base(logPath(s.Dir, name))); i > 0 && v == "" {
				t.Fatal("no offset")
			}
			cut += len(l)
		}
		write(t, logPath(s.Dir, name), whole)
		r := s.reader(testEnv, state, got.emit, all)
		r.scan(all)
		if err := r.poll(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.ids(), want) {
			t.Errorf("%s: %d events, want %d, each once", name, len(got.ids()), len(want))
		}
	}
}

func TestOffsetsFollowEmit(t *testing.T) {
	t.Parallel()
	s := tree(t, "root")
	state := newState()
	r := s.reader(testEnv, state, func(context.Context, ...event.Event) error { return errors.New("busy") }, all)
	r.scan(all)
	if err := r.poll(context.Background()); err == nil || len(state.m) != 0 {
		t.Errorf("%v %v", err, state.m)
	}
}

func TestReplacedArchivedAndLinked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := tree(t, "root")
	path := logPath(s.Dir, "root")
	state, got := newState(), &sink{}
	r := s.reader(testEnv, state, got.emit, all)
	poll := func() int {
		got.events = nil
		r.scan(all)
		if err := r.poll(ctx); err != nil {
			t.Fatal(err)
		}
		return len(got.events)
	}
	all := poll()
	archived := filepath.Join(s.Dir, "archived_sessions", filepath.Base(path))
	if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, archived); err != nil {
		t.Fatal(err)
	}
	if n := poll() + poll(); n != 0 {
		t.Errorf("archiving reads again: %d", n)
	}
	lines := bytes.SplitAfter(fixture(t, "root"), []byte("\n"))
	write(t, archived, bytes.Join(lines[:2], nil)) // shorter
	if n := poll(); n == 0 || n >= all {
		t.Errorf("replaced: %d", n)
	}
	other := filepath.Join(t.TempDir(), "x.jsonl")
	write(t, other, fixture(t, "sub"))
	if err := os.Symlink(other, logPath(s.Dir, "link")); err != nil {
		t.Fatal(err)
	}
	if n := poll(); n != 0 {
		t.Errorf("a link is followed: %d", n)
	}
}

func TestExecWaitsForTheThreadToBeKnown(t *testing.T) {
	t.Parallel()
	s := tree(t, "managed")
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	write(t, logPath(s.Dir, "managed"), bytes.ReplaceAll(fixture(t, "managed"), []byte("2026-01-02T10:00:50.000Z"), []byte(now)))
	s.settle = time.Hour
	got := &sink{}
	r := s.reader(testEnv, newState(), got.emit, all)
	r.scan(all)
	if err := r.poll(context.Background()); err != nil || len(got.events) != 0 {
		t.Fatalf("%v %d", err, len(got.events))
	}
	s.settle = time.Millisecond
	time.Sleep(2 * time.Millisecond)
	if err := r.poll(context.Background()); err != nil || len(got.events) == 0 {
		t.Fatalf("%v %d", err, len(got.events))
	}
}

func TestBackfillWindow(t *testing.T) {
	t.Parallel()
	s := tree(t, "root", "sub")
	got := &sink{}
	r := s.reader(testEnv, newState(), got.emit, time.Now())
	r.scan(all)
	if err := r.poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, e := range got.events {
		if e.Type != event.SessionStarted && e.Type != event.AgentStarted {
			t.Errorf("old event %s", e.Type)
		}
	}
}

func TestReadLines(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 200<<10)
	src := "a\n" + long + "\nb\n\ntorn"
	var got []string
	var end int64
	err := readLines(strings.NewReader(src), 100<<10, func(b []byte, n int64) error {
		got = append(got, strings.TrimSpace(string(b)))
		end = n
		return nil
	})
	if err != nil || strings.Join(got, ",") != "a,,b," || end != int64(len(src)-4) {
		t.Errorf("%q %d %v", got, end, err)
	}
}
