package claudecode

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"missioncontrol/internal/event"
)

type memState struct {
	mu sync.Mutex
	m  map[string]string
}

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

func TestWatcherResumesAndHandlesTornLines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := newTest(t)
	main, _ := logTree(t, a)
	whole, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	want := index(fromLogs(t), "tool.", "message.")

	// The file ends in the middle of a line, inside the results of open calls.
	cut := bytes.Index(whole, []byte(`"toolu_write","content":"File`))
	if cut < 0 {
		t.Fatal("fixture changed")
	}
	if err := os.WriteFile(main, whole[:cut], 0o600); err != nil {
		t.Fatal(err)
	}
	state := &memState{m: map[string]string{}}
	var got sink
	r := a.reader(testEnv, state, got.emit, time.Unix(0, 0))
	r.scan(time.Unix(0, 0))
	if err := r.poll(ctx); err != nil {
		t.Fatal(err)
	}
	n := len(got.events)
	if err := r.poll(ctx); err != nil || len(got.events) != n {
		t.Fatalf("events without a change: %v", err)
	}
	// A new process goes on at the stored offset and still knows the open calls.
	b := newTest(t)
	b.configDir = a.configDir
	if err := os.WriteFile(main, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	r = b.reader(testEnv, state, got.emit, time.Unix(0, 0))
	r.scan(time.Unix(0, 0))
	if err := r.poll(ctx); err != nil {
		t.Fatal(err)
	}
	same(t, "watched", "imported", index(got.events, "tool.", "message."), want)
	_, tool := find[event.Tool](t, got.events, "tool:toolu_write:end")
	if tool.Name != "Write" {
		t.Errorf("the open call was forgotten: %+v", tool)
	}
	for _, e := range got.events {
		if e.Type == event.SessionUpdated && strings.Contains(string(e.Payload), `"status"`) {
			t.Error("an old session got a status")
		}
	}
	// A replaced, shorter file is read from its start.
	got.events = nil
	line := fmt.Sprintf(`{"type":"user","sessionId":"%s","uuid":"u9","promptId":"p9","cwd":"/home/dev/demo","timestamp":"%s","message":{"role":"user","content":"again"}}`+"\n", testSession, time.Now().UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(main, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.poll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, m := find[event.Message](t, got.events, "prompt:p9"); m.Text != "again" {
		t.Errorf("%+v", m)
	}
	if _, s := find[event.Session](t, got.events, "session:active:p9"); s.Status != event.SessionActive {
		t.Errorf("a recent prompt makes the session active: %+v", s)
	}
}

func TestBackfillWindow(t *testing.T) {
	t.Parallel()
	a := newTest(t)
	logTree(t, a)
	var got sink
	r := a.reader(testEnv, &memState{m: map[string]string{}}, got.emit, time.Now()) // the fixture is older
	r.scan(time.Unix(0, 0))
	if err := r.poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, e := range got.events {
		if e.Type != event.SessionStarted && e.Type != event.AgentStarted && e.Type != event.AgentUpdated {
			t.Errorf("old event %s", e.Type)
		}
	}
	r = a.reader(testEnv, &memState{m: map[string]string{}}, got.emit, time.Now())
	r.scan(time.Now().Add(time.Hour))
	if len(r.files) != 0 {
		t.Error("old files are read")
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

func TestWatchStops(t *testing.T) {
	t.Parallel()
	a := newTest(t)
	logTree(t, a)
	a.filePoll, a.dirPoll, a.listPoll = 5*time.Millisecond, 10*time.Millisecond, time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan struct{}, 1000)
	done := make(chan error, 1)
	go func() {
		done <- a.Watch(ctx, testEnv, &memState{m: map[string]string{}}, func(context.Context, ...event.Event) error {
			select {
			case got <- struct{}{}:
			default:
			}
			return nil
		})
	}()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Error("no events")
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}
