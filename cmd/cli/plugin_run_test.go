package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/internal/collector"
	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/event"
	"missioncontrol/internal/plugin"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

// withTools is the scripted agent. It keeps the tool servers that it got.
type withTools struct {
	*mock.Adapter
	mu      sync.Mutex
	servers []contracts.ToolServer
}

func (a *withTools) Prepare(ctx context.Context, env contracts.Env, spec contracts.ExecSpec, hooks contracts.RunHooks) (contracts.Process, contracts.RunParser, error) {
	a.mu.Lock()
	a.servers = hooks.Servers
	a.mu.Unlock()
	return a.Adapter.Prepare(ctx, env, spec, hooks)
}

// The sample plugin from the import to a call of its tool, through the real launcher.
func TestPluginForReal(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip(err)
	}
	const secret = "canary-5d1c-secret"
	root, _ := filepath.EvalSymlinks(t.TempDir())
	hello, _ := filepath.Abs("../../plugins/hello")
	state := t.TempDir()
	t.Cleanup(func() { _ = plugin.Remove(filepath.Join(state, "plugins")) }) // its folders are read-only
	srv := collectortest.New(t)
	m, err := mock.New(json.RawMessage(`{"enabled":true,"silent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	agent := &withTools{Adapter: m}
	c := collector.DefaultConfig()
	c.ServerURL, c.Token, c.AMCPath = srv.URL, collectortest.Token, self(t)
	c.Execution = collector.Execution{Enabled: true, AllowedRoots: []string{root}, MaxConcurrent: 2}
	d, err := collector.New(collector.Options{Config: c, StateDir: state, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Adapters: []contracts.Adapter{agent},
		CommandWait: time.Second, GraceInterrupt: time.Second, GraceTerminate: time.Second,
		ChooseFolder:  func(context.Context, string, string) (string, error) { return hello, nil },
		ConfirmPlugin: func(context.Context, string, string) (bool, error) { return true, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	ask := func(c plugin.Command) plugin.Installed {
		t.Helper()
		a := srv.WaitAck(t, srv.Plugin(uuid.New(), c, nil))
		var out plugin.Ack
		if err := json.Unmarshal(a.Plugin, &out); err != nil || !a.Accepted || out.Code != "" || len(out.Issues) > 0 || len(out.Installed) != 1 {
			t.Fatalf("%s: %+v %+v", c.Op, a, out)
		}
		return out.Installed[0]
	}
	id := uuid.New()
	ask(plugin.Command{Op: plugin.OpChoose, ID: id})
	v := secret
	p := ask(plugin.Command{Op: plugin.OpConfigure, ID: id, Config: map[string]any{"greeting": "Chào"}, Secrets: plugin.Secrets{"sample_secret": &v}})
	if p = ask(plugin.Command{Op: plugin.OpApprove, ID: id, Digest: p.Digest, Allow: []string{"say_hello"}}); p.Status != plugin.Approved {
		t.Fatalf("%+v", p)
	}
	spec := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: mock.ID, Prompt: "approve", Cwd: root, PermissionMode: "manual",
		ExternalSessionID: uuid.NewString(), ApprovalTimeoutSec: 600, Plugins: []contracts.PluginRef{{ID: id, Key: p.Key, Digest: p.Digest}}}
	if a := srv.WaitAck(t, srv.Run(spec)); !a.Accepted {
		t.Fatal(a.Reason)
	}
	srv.WaitEvent(t, "approval", func(e event.Event) bool { return e.Type == event.ApprovalRequested })
	agent.mu.Lock()
	argv := agent.servers[0].Argv()
	agent.mu.Unlock()

	// As a provider starts it: with an environment of its own, and no variable of ours.
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env, cmd.Dir = []string{asProgram + "=1", "FOREIGN=1"}, root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	call, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	s, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(call, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	defer s.Close()
	use := func(tool string, args map[string]any) string {
		t.Helper()
		r, err := s.CallTool(call, &sdk.CallToolParams{Name: tool, Arguments: args})
		if err != nil || r.IsError || len(r.Content) != 1 {
			t.Fatalf("%s: %+v %v", tool, r, err)
		}
		return r.Content[0].(*sdk.TextContent).Text
	}
	if got := use("say_hello", map[string]any{"name": "An"}); got != "Chào, An!" {
		t.Errorf("%q", got)
	}
	if got := use("secret_status", map[string]any{}); !strings.Contains(got, "is set") {
		t.Errorf("%q", got)
	}
	// The launcher became the plugin, and its arguments show no secret.
	ps, _ := exec.Command("ps", "-ww", "-o", "command=", "-p", str(cmd.Process.Pid)).Output()
	if !bytes.Contains(ps, []byte("server.py")) || bytes.Contains(ps, []byte(secret)) || bytes.Contains(ps, []byte("plugin-run")) {
		t.Errorf("process: %s", ps)
	}
	if l, _ := os.ReadDir(filepath.Join(state, "plugins", "content", id.String(), p.Digest, "__pycache__")); len(l) > 0 {
		t.Error("the plugin wrote into its own folder")
	}
	if l, err := collector.ListPlugins(state); err != nil || l[0].Status != plugin.Approved {
		t.Errorf("after the run: %+v %v", l, err)
	}

	// The end of the run ends a server that its provider left behind.
	srv.Cancel(spec.ExecutionID)
	ended := make(chan struct{})
	go func() { _ = s.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(time.Minute):
		t.Error("the tool server outlived its run")
	}
	if out, code, _ := amc(t, state, nil, nil, argv[1:]...); code == 0 || !strings.Contains(out, "not active") && !strings.Contains(out, "has ended") {
		t.Errorf("a start after the run: %d %s", code, out)
	}
	if out, code, _ := amc(t, state, nil, nil, "plugin-run", "x"); code == 0 {
		t.Errorf("wrong arguments: %s", out)
	}
}

func str(n int) string { b, _ := json.Marshal(n); return string(b) }
