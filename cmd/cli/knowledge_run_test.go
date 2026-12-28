package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/internal/collector"
	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

// An agent in a run searches its knowledge through the real tool server, and does not reach
// the source of another workspace on the same machine.
func TestKnowledgeForReal(t *testing.T) {
	t.Parallel()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	for p, text := range map[string]string{"mine/a.md": "# Hợp đồng\n\nkhách hàng thanh toán\n", "mine/s.md": "khách hàng\nMật khẩu: Hoa@2024\n", "theirs/b.md": "khách hàng khác\n"} {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := collectortest.New(t)
	m, err := mock.New(json.RawMessage(`{"enabled":true,"silent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	agent := &withTools{Adapter: m}
	c := collector.DefaultConfig()
	c.ServerURL, c.Token, c.AMCPath = srv.URL, collectortest.Token, self(t)
	c.Execution = collector.Execution{Enabled: true, AllowedRoots: []string{root}, MaxConcurrent: 2}
	d, err := collector.New(collector.Options{Config: c, StateDir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Adapters: []contracts.Adapter{agent},
		CommandWait: time.Second, GraceInterrupt: time.Second, GraceTerminate: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	spec := contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: mock.ID, Prompt: "approve", Cwd: root, PermissionMode: "manual",
		ExternalSessionID: uuid.NewString(), ApprovalTimeoutSec: 60, Knowledge: []contracts.KnowledgeSource{{Path: filepath.Join(root, "mine")}}}
	if a := srv.WaitAck(t, srv.Run(spec)); !a.Accepted {
		t.Fatal(a.Reason)
	}
	srv.WaitEvent(t, "approval", func(e event.Event) bool { return e.Type == event.ApprovalRequested })
	agent.mu.Lock()
	argv := agent.servers[0].Argv()
	agent.mu.Unlock()

	cmd := exec.Command(argv[0], argv[1:]...) // with no variable of ours
	cmd.Env, cmd.Dir = []string{asProgram + "=1"}, root
	call, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	s, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(call, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	use := func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		r, err := s.CallTool(call, &sdk.CallToolParams{Name: tool, Arguments: args})
		if err != nil || len(r.Content) != 1 {
			t.Fatalf("%s: %+v %v", tool, r, err)
		}
		return r.Content[0].(*sdk.TextContent).Text, !r.IsError
	}
	if l, err := s.ListTools(call, nil); err != nil || len(l.Tools) != 3 {
		t.Errorf("tools: %+v %v", l, err)
	}
	if got, ok := use("knowledge_search", map[string]any{"query": "khach hang"}); !ok || !strings.Contains(got, "a.md") || strings.Contains(got, "s.md") || strings.Contains(got, "theirs") || strings.Contains(got, "Hoa@") {
		t.Errorf("search: %s", got)
	}
	if got, ok := use("knowledge_read", map[string]any{"path": filepath.Join(root, "mine", "a.md"), "from_line": 3}); !ok || !strings.Contains(got, "khách hàng thanh toán") {
		t.Errorf("read: %s", got)
	}
	for _, p := range []string{"theirs/b.md", "mine/../theirs/b.md", "mine/s.md"} {
		if got, ok := use("knowledge_read", map[string]any{"path": root + "/" + p}); ok || strings.Contains(got, "khác") || strings.Contains(got, "Hoa@") {
			t.Errorf("%s was read: %s", p, got)
		}
	}
	srv.Cancel(spec.ExecutionID)
	srv.WaitEvent(t, "end", func(e event.Event) bool { return e.Type == event.SessionEnded })
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, ok := use("knowledge_search", map[string]any{"query": "khach"}); !ok {
			break
		} else if time.Now().After(end) {
			t.Fatal("the tools work after the run")
		}
	}
}
