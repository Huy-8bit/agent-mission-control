package e2e

// The server program and the real collector daemon carry out power requests together.
// This computer is never touched: the daemon runs inside the test with a fake power system,
// and the collector program, which holds the real one, is neither built nor started here.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/collector"
	"missioncontrol/internal/testdb"
)

// fakePower only writes down what it was asked.
type fakePower struct {
	mu            sync.Mutex
	checked, done []string
	doneAt        time.Time
}

func (*fakePower) Actions() []string {
	return []string{collector.PowerSleep, collector.PowerShutdown, collector.PowerRestart}
}

func (f *fakePower) Check(_ context.Context, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = append(f.checked, action)
	return nil
}

func (f *fakePower) Do(_ context.Context, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.done, f.doneAt = append(f.done, action), time.Now()
	return nil
}

func (f *fakePower) calls() (checked, done []string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.checked), slices.Clone(f.done), f.doneAt
}

var powerPort atomic.Int32

func freeTestPort(t *testing.T) string {
	t.Helper()
	for {
		n := 17400 + int(powerPort.Add(1)) - 1
		if n > 17499 {
			t.Fatal("no free port in 17400-17499")
		}
		addr := "127.0.0.1:" + strconv.Itoa(n)
		if l, err := net.Listen("tcp", addr); err == nil {
			l.Close()
			return addr
		}
	}
}

// powerStack is one server with its own database, and the files of one machine.
type powerStack struct {
	*stack
	db, config, log, machine string
}

func startPower(t *testing.T, bin, settings string) *powerStack {
	t.Helper()
	dir, err := os.MkdirTemp("", "amc-pw") // short: Unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	addr := freeTestPort(t)
	p := &powerStack{stack: &stack{t: t, dir: dir, bin: bin, url: "http://" + addr}, db: testdb.URL(t),
		config: filepath.Join(dir, "collector.json"), log: filepath.Join(dir, "daemon.log")}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AMC_") {
			p.env = append(p.env, kv)
		}
	}
	p.env = append(p.env, "AMC_DATABASE_URL="+p.db, "AMC_ADDR="+addr, "AMC_PUBLIC_URL="+p.url, "AMC_DATA_DIR="+filepath.Join(dir, "files"))
	p.serve()
	p.token = strings.TrimSpace(p.run("amc-server", "token", "create", "-name", "e2e", "-role", "admin"))
	ctok := strings.TrimSpace(p.run("amc-server", "token", "create", "-name", "c", "-role", "collector"))
	c := `{"server_url":"` + p.url + `","token":"` + ctok + `"` + settings + `}`
	if err := os.WriteFile(p.config, []byte(c), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("collector:\n%s", p.logged())
		}
	})
	return p
}

func (p *powerStack) serve() {
	p.t.Helper()
	p.server = p.spawn("amc-server", "serve")
	p.eventually("the server to answer", func() bool {
		r, err := http.Get(p.url + "/healthz")
		if err == nil {
			r.Body.Close()
		}
		return err == nil && r.StatusCode == 200
	})
}

func (p *powerStack) kill() {
	p.t.Helper()
	if err := p.server.Process.Kill(); err != nil {
		p.t.Fatal(err)
	}
	_ = p.server.Wait()
}

// daemon runs a collector without providers until stop is called or the test ends.
func (p *powerStack) daemon(power *fakePower, heartbeat time.Duration) (stop func()) {
	p.t.Helper()
	c, err := collector.LoadConfig(p.config)
	if err != nil {
		p.t.Fatal(err)
	}
	p.machine = c.MachineID.String()
	log, err := os.OpenFile(p.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		p.t.Fatal(err)
	}
	d, err := collector.New(collector.Options{Config: c, StateDir: filepath.Join(p.dir, "state"), Power: power,
		Log: slog.New(slog.NewTextHandler(log, nil)), Heartbeat: heartbeat})
	if err != nil {
		p.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- d.Run(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-ended:
			if err != nil {
				p.t.Error(err)
			}
		case <-time.After(20 * time.Second):
			p.t.Error("the collector did not stop")
		}
		log.Close()
	})
	p.t.Cleanup(stop)
	return stop
}

func (p *powerStack) logged() string {
	b, _ := os.ReadFile(p.log)
	return string(b)
}

// power is what the server says about the machine, or nil while it does not know it.
func (p *powerStack) power() map[string]any {
	p.t.Helper()
	req, _ := http.NewRequest("GET", p.url+"/api/v1/machines/"+p.machine+"/power", nil)
	req.Header.Set("Authorization", "Bearer "+p.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var out map[string]any
	if res.StatusCode != 200 || json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// ready waits for the first heartbeat.
func (p *powerStack) ready() map[string]any {
	p.t.Helper()
	var out map[string]any
	p.eventually("the heartbeat", func() bool {
		out = p.power()
		return out != nil && out["connected"] == true && out["reason"] != "collector_outdated"
	})
	return out
}

func (p *powerStack) ask(action string) (int, map[string]any) {
	p.t.Helper()
	return p.post(p.token, "/machines/"+p.machine+"/power", map[string]any{"action": action, "execution_ids": []string{}})
}

// request starts a countdown and says when, by the clock of the test, it surely is over.
func (p *powerStack) request(action string) (id string, posted, over time.Time) {
	p.t.Helper()
	posted = time.Now()
	code, r := p.ask(action)
	if code != 202 || r["status"] != "REQUESTED" || r["action"] != action {
		p.t.Fatalf("request: %d %s", code, js(r))
	}
	return r["id"].(string), posted, time.Now().Add(33 * time.Second)
}

func (p *powerStack) entry(id string) map[string]any {
	p.t.Helper()
	for _, x := range p.power()["recent"].([]any) {
		if x := x.(map[string]any); x["id"] == id {
			return x
		}
	}
	p.t.Fatalf("request %s is gone", id)
	return nil
}

func (p *powerStack) becomes(id string, status ...string) map[string]any {
	p.t.Helper()
	var r map[string]any
	p.eventually("the request to be "+strings.Join(status, " or "), func() bool {
		r = p.entry(id)
		return slices.Contains(status, r["status"].(string))
	})
	return r
}

// never checks, after the countdown, that the machine was not asked to do anything.
func never(t *testing.T, over time.Time, fakes ...*fakePower) {
	t.Helper()
	time.Sleep(time.Until(over))
	for _, f := range fakes {
		if _, done, _ := f.calls(); len(done) != 0 {
			t.Errorf("the machine did %v", done)
		}
	}
}

func (p *powerStack) says(line string) {
	p.t.Helper()
	if !strings.Contains(p.logged(), line) {
		p.t.Errorf("the collector did not say %q", line)
	}
}

func TestPower(t *testing.T) {
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "amc-server"), "missioncontrol/cmd/server").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Setenv("AMC_HOME", bin) // no source of the app there, whatever this runs inside
	const beat = 200 * time.Millisecond

	t.Run("heartbeat", func(t *testing.T) {
		t.Parallel()
		p, f := startPower(t, bin, ""), &fakePower{}
		p.daemon(f, beat)
		m := p.ready()
		if js(m["actions"]) != `["sleep","shutdown","restart"]` || m["reason"] != nil || m["delay_sec"] != 30.0 || m["active"] != nil || len(m["recent"].([]any)) != 0 {
			t.Errorf("power: %s", js(m))
		}
		if checked, done, _ := f.calls(); len(checked)+len(done) != 0 {
			t.Errorf("a heartbeat asked the system: %v %v", checked, done)
		}
	})

	t.Run("runs to the end", func(t *testing.T) {
		t.Parallel()
		p, f := startPower(t, bin, ""), &fakePower{}
		p.daemon(f, beat)
		p.ready()
		id, posted, over := p.request("shutdown")
		p.becomes(id, "COUNTDOWN")
		if m := p.list("/machines"); !strings.Contains(js(m), id) {
			t.Errorf("the machine does not show the open request: %s", js(m))
		}
		time.Sleep(time.Until(posted.Add(28 * time.Second)))
		if _, done, _ := f.calls(); len(done) != 0 {
			t.Fatalf("done before the end of the countdown: %v", done)
		}
		time.Sleep(time.Until(over))
		r := p.becomes(id, "DONE")
		checked, done, at := f.calls()
		if !slices.Equal(checked, []string{"shutdown"}) || !slices.Equal(done, []string{"shutdown"}) {
			t.Errorf("checked %v, done %v", checked, done)
		}
		if after := at.Sub(posted); after < 30*time.Second {
			t.Errorf("done after %s", after)
		}
		if r["error"] != nil || r["resolved_at"] == nil || r["via"] != "api" || r["requested_by"] != "e2e" || p.power()["active"] != nil {
			t.Errorf("request: %s", js(r))
		}
		db, err := pgx.Connect(t.Context(), p.db)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close(context.Background())
		var audit string
		if err := db.QueryRow(t.Context(), `SELECT string_agg(action, ' ' ORDER BY action) FROM audit_log WHERE detail ->> 'request_id' = $1`, id).Scan(&audit); err != nil || audit != "machine.power machine.power_result" {
			t.Errorf("audit: %q %v", audit, err)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		t.Parallel()
		p, f := startPower(t, bin, ""), &fakePower{}
		p.daemon(f, beat)
		p.ready()
		id, _, over := p.request("shutdown")
		p.becomes(id, "COUNTDOWN")
		cancel := "/machines/" + p.machine + "/power/" + id + "/cancel"
		if code, r := p.post(p.token, cancel, nil); code != 200 || r["status"] != "CANCELLED" {
			t.Fatalf("cancel: %d %s", code, js(r))
		}
		if code, r := p.post(p.token, cancel, nil); code != 409 {
			t.Errorf("second cancel: %d %s", code, js(r))
		}
		never(t, over, f)
		p.becomes(id, "CANCELLED")
		p.says("the server called the power action off")
	})

	t.Run("collector restarts", func(t *testing.T) {
		t.Parallel()
		p, old, next := startPower(t, bin, ""), &fakePower{}, &fakePower{}
		stop := p.daemon(old, beat)
		p.ready()
		id, _, over := p.request("restart")
		p.becomes(id, "COUNTDOWN")
		stop()
		p.says("the power action is dropped")
		p.daemon(next, beat)
		p.becomes(id, "EXPIRED")
		never(t, over, old, next)
		p.becomes(id, "EXPIRED")
		if checked, _, _ := next.calls(); len(checked) != 0 {
			t.Errorf("the new collector got the old request: %v", checked)
		}
	})

	t.Run("server is gone at the end of the countdown", func(t *testing.T) {
		t.Parallel()
		p, f := startPower(t, bin, ""), &fakePower{}
		p.daemon(f, beat)
		p.ready()
		id, _, over := p.request("sleep")
		p.becomes(id, "COUNTDOWN")
		p.kill()
		never(t, over, f)
		p.says("a power action got no clear yes in time")
		p.serve()
		// The new server expires it, or the late report of the collector arrives first.
		r := p.becomes(id, "EXPIRED", "FAILED")
		never(t, time.Now().Add(3*time.Second), f)
		t.Logf("after the server came back: %v %v", r["status"], r["error"])
	})

	t.Run("server restarts in the countdown", func(t *testing.T) {
		t.Parallel()
		p, f := startPower(t, bin, ""), &fakePower{}
		p.daemon(f, beat)
		p.ready()
		id, posted, over := p.request("sleep")
		p.becomes(id, "COUNTDOWN")
		p.kill()
		p.serve()
		p.becomes(id, "EXPIRED")
		if time.Since(posted) > 25*time.Second {
			t.Fatal("the server came back too late for this case")
		}
		never(t, over, f)
		p.becomes(id, "EXPIRED")
		p.says("the server called the power action off")
	})

	t.Run("disabled", func(t *testing.T) {
		t.Parallel()
		p, f := startPower(t, bin, `,"power":{"disabled":true}`), &fakePower{}
		p.daemon(f, time.Hour) // one heartbeat only, so that what is forged below stays
		m := p.ready()
		if js(m["actions"]) != `[]` || m["reason"] != "disabled" {
			t.Errorf("power: %s", js(m))
		}
		const off = "The owner of this machine switched power actions off."
		if code, r := p.ask("sleep"); code != 409 || !strings.Contains(js(r), off) {
			t.Errorf("request: %d %s", code, js(r))
		}
		// A server that hands out the command all the same: the collector itself refuses.
		db, err := pgx.Connect(t.Context(), p.db)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close(context.Background())
		if _, err := db.Exec(t.Context(), `UPDATE machines SET health = jsonb_set(health, '{power}', '{"actions":["sleep"],"reason":""}') WHERE id = $1`, p.machine); err != nil {
			t.Fatal(err)
		}
		id, _, _ := p.request("sleep")
		if r := p.becomes(id, "FAILED"); r["error"] != off {
			t.Errorf("request: %s", js(r))
		}
		if checked, done, _ := f.calls(); len(checked)+len(done) != 0 {
			t.Errorf("the system was asked: %v %v", checked, done)
		}
	})
}
