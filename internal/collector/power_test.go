package collector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
)

// fakePower does nothing. No test may use SystemPower.
type fakePower struct {
	trace    *trace
	checkErr error
	doErr    error
	do       func(context.Context) error
	check    func(context.Context) error
}

func (f *fakePower) Actions() []string { return []string{PowerSleep, PowerShutdown, PowerRestart} }

func (f *fakePower) Check(ctx context.Context, action string) error {
	f.trace.add("check " + action)
	if f.check != nil {
		return f.check(ctx)
	}
	return f.checkErr
}

func (f *fakePower) Do(ctx context.Context, action string) error {
	f.trace.add("do " + action)
	if f.do != nil {
		return f.do(ctx)
	}
	return f.doErr
}

// trace has what the system and the server saw, in order.
type trace struct {
	mu   sync.Mutex
	list []string
}

func (x *trace) add(s string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.list = append(x.list, s)
}

func (x *trace) get() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return slices.Clone(x.list)
}

func (x *trace) has(prefix string) bool {
	return slices.ContainsFunc(x.get(), func(s string) bool { return strings.HasPrefix(s, prefix) })
}

type powerWorld struct {
	srv    *collectortest.Server
	d      *Daemon
	sys    *fakePower
	trace  *trace
	offset atomic.Int64 // of the wall clock
	// begin may answer the last question itself. Set it before run.
	begin func(w http.ResponseWriter, r *http.Request) bool
	stop  func()
}

func newPowerWorld(t *testing.T) *powerWorld {
	t.Helper()
	x := &trace{}
	w := &powerWorld{srv: collectortest.New(t), trace: x, sys: &fakePower{trace: x}}
	w.srv.Intercept = func(rw http.ResponseWriter, r *http.Request, _ []byte) bool {
		switch name := filepath.Base(r.URL.Path); name {
		case "begin":
			x.add(name)
			return w.begin != nil && w.begin(rw, r)
		case "ack", "result":
			x.add(name)
		}
		return false
	}
	w.d = testDaemon(t, w.srv, t.TempDir())
	w.d.opt.Power = w.sys
	w.d.power.wall = func() time.Time { return time.Now().Round(0).Add(time.Duration(w.offset.Load())) }
	return w
}

func (w *powerWorld) run(t *testing.T) {
	w.stop = start(t, func(ctx context.Context) { _ = w.d.Run(ctx) })
}

func (w *powerWorld) ask(action string, delay time.Duration) uuid.UUID {
	id := uuid.New()
	w.srv.Power(id, action, delay)
	return id
}

// notDone stops the daemon, which waits for its power actions, and says that none was done.
func (w *powerWorld) notDone(t *testing.T) {
	t.Helper()
	w.stop()
	if w.trace.has("do ") {
		t.Errorf("the action was done: %v", w.trace.get())
	}
}

const shortDelay = 150 * time.Millisecond

func TestPower(t *testing.T) {
	t.Parallel()
	w := newPowerWorld(t)
	w.run(t)
	for _, action := range []string{PowerSleep, PowerShutdown, PowerRestart} {
		before, began := len(w.trace.get()), time.Now()
		id := w.ask(action, shortDelay)
		if r := w.srv.WaitPowerResult(t, id); !r.OK || r.Error != "" {
			t.Errorf("%s: %+v", action, r)
		}
		if e := time.Since(began); e < shortDelay {
			t.Errorf("%s: done after %v", action, e)
		}
		want := []string{"check " + action, "ack", "begin", "do " + action, "result"}
		if got := w.trace.get()[before:]; !slices.Equal(got, want) {
			t.Errorf("order: %v", got)
		}
		if !w.srv.WaitAck(t, id).Accepted {
			t.Errorf("%s was not accepted", action)
		}
	}
	h := lastPower(t, w.srv)
	if !slices.Equal(h.Actions, []string{PowerSleep, PowerShutdown, PowerRestart}) || h.Reason != "" {
		t.Errorf("health: %+v", h)
	}
}

func lastPower(t *testing.T, srv *collectortest.Server) PowerHealth {
	t.Helper()
	hb := collectortest.Wait(t, "heartbeat", func() (json.RawMessage, bool) {
		l := srv.Heartbeats()
		if len(l) == 0 {
			return nil, false
		}
		return l[len(l)-1], true
	})
	var h struct {
		Health struct {
			Power *PowerHealth `json:"power"`
		} `json:"health"`
	}
	if err := json.Unmarshal(hb, &h); err != nil || h.Health.Power == nil || h.Health.Power.Actions == nil {
		t.Fatalf("no power in the heartbeat: %v %s", err, hb)
	}
	return *h.Health.Power
}

func TestPowerWithoutYes(t *testing.T) {
	t.Parallel()
	hang := func(_ http.ResponseWriter, r *http.Request) bool {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		return true
	}
	for name, c := range map[string]struct {
		begin  func(http.ResponseWriter, *http.Request) bool
		refuse bool
		report bool
	}{
		"refused": {refuse: true},
		"unknown": {begin: func(w http.ResponseWriter, r *http.Request) bool { http.NotFound(w, r); return true }},
		"gone": {report: true, begin: func(w http.ResponseWriter, _ *http.Request) bool {
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
			return true
		}},
		"broken":  {report: true, begin: func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusBadGateway); return true }},
		"empty":   {report: true, begin: func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusNoContent); return true }},
		"no":      {report: true, begin: func(w http.ResponseWriter, _ *http.Request) bool { _, _ = w.Write([]byte(`{"go":false}`)); return true }},
		"garbage": {report: true, begin: func(w http.ResponseWriter, _ *http.Request) bool { _, _ = w.Write([]byte(`go`)); return true }},
		"slow":    {report: true, begin: hang},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newPowerWorld(t)
			w.begin = c.begin
			w.srv.RefuseBegin(c.refuse)
			w.d.power.begin = 200 * time.Millisecond
			w.run(t)
			id := w.ask(PowerShutdown, shortDelay)
			if c.report {
				if r := w.srv.WaitPowerResult(t, id); r.OK || r.Error != ErrPowerLate.Error() {
					t.Errorf("%+v", r)
				}
			} else {
				collectortest.Wait(t, "end", func() (int, bool) { return 0, w.trace.has("begin") })
				w.d.power.work.Wait()
			}
			w.notDone(t)
			n := 0
			for _, s := range w.trace.get() {
				if s == "begin" {
					n++
				}
			}
			if n != 1 {
				t.Errorf("begin was asked %d times", n)
			}
			if _, ok := w.srv.PowerResult(id); ok != c.report {
				t.Errorf("reported: %v", ok)
			}
		})
	}
}

func TestPowerRefused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*powerWorld)
		action string
		delay  time.Duration
		reason string
		health string
	}{
		"no permission": {change: func(w *powerWorld) { w.sys.checkErr = ErrPowerNotAllowed }, reason: ErrPowerNotAllowed.Error()},
		"other error":   {change: func(w *powerWorld) { w.sys.checkErr = errors.New("a\n b") }, reason: "The system refused the command: a b"},
		"open question": {change: func(w *powerWorld) {
			w.sys.check = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		}, reason: ErrPowerNoAnswer.Error()},
		"slept during the check": {change: func(w *powerWorld) {
			w.sys.check = func(context.Context) error { w.offset.Store(int64(time.Hour)); return nil }
		}, reason: ErrPowerLate.Error()},
		"disabled":            {change: func(w *powerWorld) { w.d.cfg.Power.Disabled = true }, reason: errPowerDisabled.Error(), health: PowerDisabled},
		"no system":           {change: func(w *powerWorld) { w.d.opt.Power = nil }, reason: errPowerUnsupported.Error(), health: PowerUnsupported},
		"no system, disabled": {change: func(w *powerWorld) { w.d.opt.Power, w.d.cfg.Power.Disabled = nil, true }, reason: errPowerUnsupported.Error(), health: PowerUnsupported},
		"other action":        {action: "lock", reason: errPowerUnsupported.Error()},
		"no action":           {action: "-", reason: errPowerUnsupported.Error()},
		"negative":            {delay: -time.Millisecond, reason: ErrPowerLate.Error()},
		"too long":            {delay: time.Minute + time.Millisecond, reason: ErrPowerLate.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newPowerWorld(t)
			if c.change != nil {
				c.change(w)
			}
			w.run(t)
			action, delay := PowerShutdown, shortDelay
			if c.action != "" {
				action = strings.Trim(c.action, "-")
			}
			if c.delay != 0 {
				delay = c.delay
			}
			if a := w.srv.WaitAck(t, w.ask(action, delay)); a.Accepted || a.Reason != c.reason {
				t.Errorf("%+v", a)
			}
			if h := lastPower(t, w.srv); h.Reason != c.health || (len(h.Actions) == 0) != (c.health != "") {
				t.Errorf("health: %+v", h)
			}
			w.notDone(t)
			if w.trace.has("begin") {
				t.Error("a refused action went on")
			}
		})
	}
}

// A command without a delay is not one that starts at once.
func TestPowerWithoutDelay(t *testing.T) {
	t.Parallel()
	w := newPowerWorld(t)
	w.d.startPower(t.Context(), command{ID: uuid.New(), Type: "power", Action: PowerSleep, received: w.d.power.wall()})
	w.d.power.work.Wait()
	if got := w.trace.get(); !slices.Equal(got, []string{"ack"}) {
		t.Errorf("%v", got)
	}
	w.d.Close()
}

// The machine slept, or somebody changed its clock.
func TestPowerClock(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		jump    time.Duration
		atBegin bool
	}{
		"slept in the countdown":  {jump: time.Minute},
		"slept while asking":      {jump: 10 * time.Second, atBegin: true},
		"slept long while asking": {jump: time.Hour, atBegin: true},
		"set back":                {jump: -time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newPowerWorld(t)
			w.begin = func(http.ResponseWriter, *http.Request) bool {
				if c.atBegin {
					w.offset.Store(int64(c.jump))
				}
				return false
			}
			w.run(t)
			id := w.ask(PowerSleep, time.Second)
			if !w.srv.WaitAck(t, id).Accepted {
				t.Fatal("not accepted")
			}
			if !c.atBegin {
				w.offset.Store(int64(c.jump))
			}
			if r := w.srv.WaitPowerResult(t, id); r.OK || r.Error != ErrPowerLate.Error() {
				t.Errorf("%+v", r)
			}
			w.notDone(t)
			if w.trace.has("begin") != c.atBegin {
				t.Errorf("%v", w.trace.get())
			}
		})
	}
}

func TestPowerStopped(t *testing.T) {
	t.Parallel()
	w := newPowerWorld(t)
	w.run(t)
	id := w.ask(PowerShutdown, time.Minute)
	if !w.srv.WaitAck(t, id).Accepted {
		t.Fatal("not accepted")
	}
	began := time.Now()
	w.notDone(t)
	if e := time.Since(began); e > 5*time.Second {
		t.Errorf("the countdown held the daemon for %v", e)
	}
	if w.trace.has("begin") {
		t.Error("the server was asked after the stop")
	}
}

// A person cancels and asks again at once: only the new request counts.
func TestPowerReplaced(t *testing.T) {
	t.Parallel()
	w := newPowerWorld(t)
	entered, release := make(chan struct{}), make(chan struct{})
	w.sys.do = func(context.Context) error { close(entered); <-release; return nil }
	w.run(t)
	old := w.ask(PowerShutdown, time.Minute)
	if !w.srv.WaitAck(t, old).Accepted {
		t.Fatal("not accepted")
	}
	next := w.ask(PowerSleep, shortDelay)
	<-entered
	// What has begun is not replaced.
	if a := w.srv.WaitAck(t, w.ask(PowerRestart, 0)); a.Accepted || a.Reason != errPowerBusy.Error() {
		t.Errorf("a second action: %+v", a)
	}
	close(release)
	if r := w.srv.WaitPowerResult(t, next); !r.OK {
		t.Errorf("%+v", r)
	}
	w.stop()
	if got := w.srv.Begun(); !slices.Equal(got, []uuid.UUID{next}) || w.trace.has("do "+PowerShutdown) || w.trace.has("do "+PowerRestart) {
		t.Errorf("%v %v", got, w.trace.get())
	}
}

// The system may still do what it did not answer. Only a clear error is a failure.
func TestPowerUnclear(t *testing.T) {
	t.Parallel()
	fail := func(err error) func(context.Context) error { return func(context.Context) error { return err } }
	cases := map[string]struct {
		do     func(context.Context) error
		failed string
	}{
		"own timeout":   {do: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }},
		"event timeout": {do: fail(macPowerError(errors.New("exit status 1"), "execution error: AppleEvent timed out. (-1712)"))},
		"cancelled":     {do: fail(context.Canceled)},
		"not allowed":   {do: fail(macPowerError(errors.New("exit status 1"), "(-1743)")), failed: ErrPowerNotAllowed.Error()},
		"exit code":     {do: fail(macPowerError(errors.New("exit status 1"), "")), failed: "The system refused the command: exit status 1"},
	}
	if runtime.GOOS != "windows" {
		// This shell ends only itself.
		killed := exec.Command("/bin/sh", "-c", "kill -TERM $$").Run()
		cases["ended by a signal"] = struct {
			do     func(context.Context) error
			failed string
		}{do: fail(macPowerError(killed, "some text"))}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newPowerWorld(t)
			w.sys.do = c.do
			w.d.power.limit = 50 * time.Millisecond
			w.run(t)
			id := w.ask(PowerShutdown, shortDelay)
			collectortest.Wait(t, "action", func() (int, bool) { return 0, w.trace.has("do ") })
			w.d.power.work.Wait()
			r, ok := w.srv.PowerResult(id)
			if ok != (c.failed != "") || r.OK || r.Error != c.failed {
				t.Errorf("reported %v: %+v", ok, r)
			}
		})
	}
}

func TestPowerOnce(t *testing.T) {
	t.Parallel()
	w := newPowerWorld(t)
	w.sys.doErr = errors.New("synthetic")
	w.run(t)
	id := uuid.New()
	w.srv.Power(id, PowerSleep, shortDelay)
	w.srv.Power(id, PowerSleep, shortDelay)
	if r := w.srv.WaitPowerResult(t, id); r.OK || r.Error != "The system refused the command: synthetic" {
		t.Errorf("%+v", r)
	}
	w.srv.Power(id, PowerSleep, 0)
	// A later command shows that the repeated one was handled.
	w.srv.WaitPowerResult(t, w.ask(PowerRestart, 0))
	w.stop()
	n := 0
	for _, s := range w.trace.get() {
		if s == "do "+PowerSleep {
			n++
		}
	}
	if n != 1 || len(w.srv.Begun()) != 2 {
		t.Errorf("%v", w.trace.get())
	}
}

// Only the arguments are compared. Nothing here may run them.
func TestMacPowerCommands(t *testing.T) {
	t.Parallel()
	tell := func(s string) []string {
		return []string{"/usr/bin/osascript", "-e", `tell application "System Events" to ` + s}
	}
	for action, want := range map[string][2][]string{
		PowerSleep:    {nil, {"/usr/bin/pmset", "sleepnow"}},
		PowerShutdown: {tell("count processes"), tell("shut down")},
		PowerRestart:  {tell("count processes"), tell("restart")},
		"lock":        {},
		"":            {},
	} {
		if got := macPowerCheck(action); !slices.Equal(got, want[0]) {
			t.Errorf("check %q: %q", action, got)
		}
		if got := macPowerCommand(action); !slices.Equal(got, want[1]) {
			t.Errorf("%q: %q", action, got)
		}
	}
	exit := errors.New("exit status 1")
	for stderr, want := range map[string]string{
		"0:10: execution error: Not authorized to send Apple events to System Events. (-1743)\n": ErrPowerNotAllowed.Error(),
		"execution error: AppleEvent timed out. (-1712)":                                         ErrPowerNoAnswer.Error(),
		"something else\n": "The system refused the command: something else",
		"":                 "The system refused the command: exit status 1",
	} {
		if got := powerError(macPowerError(exit, stderr)); got.Error() != want {
			t.Errorf("%q: %v", stderr, got)
		}
	}
	if macPowerError(nil, "a warning") != nil {
		t.Error("a success became an error")
	}
}

func TestPowerConfig(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "collector.json")
	c := DefaultConfig()
	c.ServerURL = "http://localhost:7410"
	if c.Power.Disabled {
		t.Error("off by default")
	}
	c.Power.Disabled = true
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	if c, err := LoadConfig(path); err != nil || !c.Power.Disabled {
		t.Errorf("%+v %v", c.Power, err)
	}
}
