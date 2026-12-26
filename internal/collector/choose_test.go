package collector

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/collector/ipc"
)

func TestStop(t *testing.T) {
	t.Parallel()
	d := testDaemon(t, collectortest.New(t), t.TempDir())
	d.stop = func() {}
	ask := func(body string) int {
		w := httptest.NewRecorder()
		d.handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/stop", strings.NewReader(body)))
		return w.Code
	}
	id := uuid.New()
	d.runner.active[id] = &run{}
	if a, b := ask(""), ask(`{"force":false}`); a != http.StatusConflict || b != http.StatusConflict {
		t.Errorf("a collector with a run was stopped: %d %d", a, b)
	}
	if c := ask(`{"force":true}`); c != http.StatusAccepted {
		t.Errorf("force: %d", c)
	}
	delete(d.runner.active, id)
	if c := ask(""); c != http.StatusAccepted {
		t.Errorf("idle: %d", c)
	}
}

func TestChooseDirectory(t *testing.T) {
	t.Parallel()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	project, sub := filepath.Join(base, "project"), filepath.Join(base, "project", "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	srv := collectortest.New(t)
	d := testDaemon(t, srv, filepath.Join(base, "state"))
	d.opt.ConfigPath = filepath.Join(base, "collector.json")
	c := d.cfg
	c.Execution = Execution{AllowedRoots: []string{}}
	if err := SaveConfig(d.opt.ConfigPath, c); err != nil {
		t.Fatal(err)
	}
	d.runner.setRules(Execution{MaxConcurrent: 2})
	type answer struct {
		dir string
		err error
	}
	answers := make(chan answer, 1)
	d.opt.ChooseFolder = func(_ context.Context, prompt, _ string) (string, error) {
		if !strings.Contains(prompt, "thư mục") {
			t.Errorf("prompt: %s", prompt)
		}
		a := <-answers
		return a.dir, a.err
	}
	ended := make(chan struct{})
	start(t, func(ctx context.Context) { defer close(ended); _ = d.Run(ctx) })
	ask := func(dir string, err error) collectortest.Ack {
		t.Helper()
		answers <- answer{dir, err}
		return srv.WaitAck(t, srv.Choose())
	}

	if a := ask("", errNotChosen); a.Accepted || !a.Cancelled {
		t.Errorf("closed window: %+v", a)
	}
	if a := ask("", errors.New("no screen")); a.Accepted || a.Cancelled || a.Reason != "no screen" {
		t.Errorf("no window: %+v", a)
	}
	if a := ask("/", nil); a.Accepted {
		t.Errorf("the whole disk was allowed")
	}
	if x := d.runner.rules(); x.Enabled {
		t.Errorf("a refusal switched execution on")
	}
	for _, dir := range []string{project, sub, project} {
		if a := ask(dir, nil); !a.Accepted || a.Directory != dir {
			t.Errorf("%s: %+v", dir, a)
		}
	}
	saved, err := LoadConfig(d.opt.ConfigPath)
	if err != nil || !saved.Execution.Enabled || !slices.Equal(saved.Execution.AllowedRoots, []string{project}) {
		t.Errorf("saved: %+v %v", saved.Execution, err)
	}
	x := d.runner.rules()
	if _, err := x.resolve(sub); err != nil || !x.Enabled || x.MaxConcurrent != 2 {
		t.Errorf("rules in use: %+v %v", x, err)
	}
	if hb := srv.Heartbeats(); !strings.Contains(string(hb[len(hb)-1]), project) {
		t.Errorf("the server was not told: %s", hb[len(hb)-1])
	}
	if err := ipc.Call(context.Background(), d.state, http.MethodPost, "/v1/stop", nil, nil); err != nil {
		t.Error(err)
	}
	<-ended
}
