// Package e2e runs the real programs together: server, collector, CLI and the simulated
// provider, each as its own process, with a throwaway database and free ports.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/internal/testdb"
)

type stack struct {
	provider         string
	t                *testing.T
	dir, bin, url    string
	token, work      string
	env              []string
	server, observer *exec.Cmd
}

func start(t *testing.T, provider string) *stack {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix signals")
	}
	dir, err := os.MkdirTemp("", "amc-e2e") // short: Unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, _ = filepath.EvalSymlinks(dir)
	addr := freePort(t)
	s := &stack{t: t, provider: provider, dir: dir, bin: filepath.Join(dir, "bin"), url: "http://" + addr, work: filepath.Join(dir, "work")}
	if err := os.MkdirAll(s.work, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, pkg := range map[string]string{"amc-server": "server", "amc-collector": "collector", "amc": "cli"} {
		if out, err := exec.Command("go", "build", "-tags", "amc_e2e", "-o", filepath.Join(s.bin, name), "missioncontrol/cmd/"+pkg).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	for _, kv := range os.Environ() { // this may run inside a task of Mission Control
		if !strings.HasPrefix(kv, "AMC_") {
			s.env = append(s.env, kv)
		}
	}
	s.env = append(s.env, "AMC_DATABASE_URL="+testdb.URL(t), "AMC_ADDR="+addr, "AMC_PUBLIC_URL="+s.url,
		"AMC_CONFIG="+filepath.Join(dir, "collector.json"), "AMC_STATE_DIR="+filepath.Join(dir, "state"), "AMC_DATA_DIR="+filepath.Join(dir, "files"), "E2E_WINDOW="+dir)
	s.server = s.spawn("amc-server", "serve")
	s.eventually("the server to answer", func() bool {
		r, err := http.Get(s.url + "/healthz")
		if err == nil {
			r.Body.Close()
		}
		return err == nil && r.StatusCode == 200
	})
	s.token = strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "e2e", "-role", "admin"))
	ctok := strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "c", "-role", "collector"))
	s.run("amc-collector", "init", "--server", s.url, "--token", ctok)
	path := filepath.Join(dir, "collector.json")
	var c map[string]any
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	// Only the simulated provider: a test must not read the sessions of the person who runs it.
	c["providers"] = map[string]any{"mock": map[string]any{"enabled": provider == "mock"},
		"claude-code": map[string]any{"enabled": provider == "claude-code", "watch_logs": false, "poll_listing": false, "backfill_hours": 0},
		"codex":       map[string]any{"enabled": provider == "codex", "watch_logs": false, "backfill_hours": 0}}
	c["execution"] = map[string]any{"enabled": true, "allowed_roots": []string{s.work}, "max_concurrent": 2}
	b, _ = json.Marshal(c)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s.observer = s.spawn("amc-collector", "run")
	s.eventually("the collector to be ready", func() bool { return s.target() != nil })
	// noPower worked: this collector cannot put the computer of the test to sleep.
	if p := s.call("GET", "/machines/"+s.target()["machine_id"].(string)+"/power", nil); p["reason"] != "disabled" {
		t.Fatalf("power actions are not switched off: %v", p)
	}
	return s
}

// noPower switches power actions off in the collector's configuration. The collector
// program holds the real ones, so spawn does this before every start of it.
func (s *stack) noPower() {
	s.t.Helper()
	path := filepath.Join(s.dir, "collector.json")
	var c map[string]any
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err == nil {
		c["power"] = map[string]any{"disabled": true}
		b, _ = json.Marshal(c)
		err = os.WriteFile(path, b, 0o600)
	}
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *stack) spawn(name string, args ...string) *exec.Cmd {
	s.t.Helper()
	if name == "amc-collector" {
		s.noPower()
	}
	log, err := os.OpenFile(filepath.Join(s.dir, name+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		s.t.Fatal(err)
	}
	c := exec.Command(filepath.Join(s.bin, name), args...)
	c.Env, c.Stdout, c.Stderr = s.env, log, log
	if err := c.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() {
		s.stop(c)
		log.Close()
		if s.t.Failed() {
			b, _ := os.ReadFile(log.Name())
			s.t.Logf("%s:\n%s", name, b[max(0, len(b)-3000):])
		}
	})
	return c
}

func (s *stack) stop(c *exec.Cmd) {
	if c.ProcessState != nil {
		return
	}
	_ = c.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = c.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		s.t.Errorf("%s did not stop", c.Path)
		_ = c.Process.Kill()
		<-done
	}
}

func (s *stack) run(name string, args ...string) string {
	s.t.Helper()
	c := exec.Command(filepath.Join(s.bin, name), args...)
	var out, errb bytes.Buffer
	c.Env, c.Stdout, c.Stderr = s.env, &out, &errb
	if err := c.Run(); err != nil {
		s.t.Fatalf("%s %s: %v\n%s", name, args[0], err, errb.String())
	}
	return out.String()
}

func (s *stack) eventually(what string, f func() bool) {
	s.t.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if f() {
			return
		}
	}
	s.t.Fatalf("waited too long for %s", what)
}

func (s *stack) call(method, path string, body any) map[string]any {
	s.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, s.url+"/api/v1"+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+s.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ = io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		s.t.Fatalf("%s %s: %s %s", method, path, res.Status, b)
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func (s *stack) upload(name, content string) string {
	s.t.Helper()
	req, _ := http.NewRequest("POST", s.url+"/api/v1/attachments?name="+name, strings.NewReader(content))
	req.Header.Set("Authorization", "Bearer "+s.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != 201 {
		s.t.Fatalf("upload: %s %v", res.Status, out)
	}
	return out["id"].(string)
}

func (s *stack) target() map[string]any {
	for _, x := range s.call("GET", "/execution-targets", nil)["items"].([]any) {
		if t := x.(map[string]any); t["provider"] == s.provider && t["available"] == true {
			return t
		}
	}
	return nil
}

func (s *stack) task(title, prompt string, extra map[string]any) string {
	s.t.Helper()
	cfg := map[string]any{"provider": "mock", "machine_id": s.target()["machine_id"], "cwd": s.work, "permission_mode": "manual"}
	in := map[string]any{"title": title, "description": prompt, "run": true, "exec_config": cfg}
	for k, v := range extra {
		in[k] = v
	}
	return s.call("POST", "/tasks", in)["id"].(string)
}

func (s *stack) wait(id, status string) map[string]any {
	s.t.Helper()
	var t map[string]any
	s.eventually("task "+id+" to be "+status, func() bool {
		t = s.call("GET", "/tasks/"+id, nil)
		return t["status"] == status
	})
	return t
}

func execution(t map[string]any) map[string]any {
	return t["executions"].([]any)[0].(map[string]any)
}

func TestWholeSystem(t *testing.T) {
	s := start(t, "mock")

	first := s.task("Write a file", "write a file", nil)
	second := s.task("After it", "say hello", map[string]any{"depends_on": []string{first}})
	done := s.wait(first, "WAITING_FOR_USER")
	x := execution(done)
	if x["status"] != "COMPLETED" || x["session_id"] == nil || done["simulated"] != false {
		t.Errorf("execution: %v, simulated %v", x["status"], done["simulated"])
	}
	sess := s.call("GET", "/sessions/"+x["session_id"].(string), nil)
	if sess["simulated"] != true || sess["managed"] != true {
		t.Errorf("the session must be marked as simulated and managed: %v %v", sess["simulated"], sess["managed"])
	}
	if n := len(s.call("GET", "/changes?session_id="+x["session_id"].(string), nil)["items"].([]any)); n == 0 {
		t.Error("the changed file is missing")
	}
	if st := s.call("GET", "/tasks/"+second, nil)["status"]; st != "BLOCKED" {
		t.Errorf("the dependent task is %v", st)
	}
	s.call("POST", "/tasks/"+first+"/status", map[string]any{"status": "COMPLETED"})
	s.wait(second, "WAITING_FOR_USER")

	t.Run("approval", func(t *testing.T) {
		for _, d := range []string{"approve", "reject"} {
			id := s.task("Needs approval", "approve", nil)
			s.wait(id, "WAITING_FOR_APPROVAL")
			var ap map[string]any
			for _, a := range s.call("GET", "/approvals?status=PENDING", nil)["items"].([]any) {
				if a.(map[string]any)["task_id"] == id {
					ap = a.(map[string]any)
				}
			}
			if ap == nil || ap["decidable"] != true {
				t.Fatalf("approval: %v", ap)
			}
			s.call("POST", "/approvals/"+ap["id"].(string)+"/decision", map[string]any{"decision": d})
			s.eventually("the run to end", func() bool {
				return s.call("GET", "/tasks/"+id, nil)["active_execution_id"] == nil
			})
		}
	})
	t.Run("cancel and resume", func(t *testing.T) {
		id := s.task("Long", "sleep 60", nil)
		run := s.wait(id, "RUNNING")
		s.eventually("the session", func() bool { return execution(s.call("GET", "/tasks/"+id, nil))["session_id"] != nil })
		begin := time.Now()
		s.call("POST", "/executions/"+execution(run)["id"].(string)+"/cancel", nil)
		got := s.wait(id, "INTERRUPTED")
		if execution(got)["status"] != "CANCELLED" || time.Since(begin) > 15*time.Second {
			t.Errorf("cancel: %v after %s", execution(got)["status"], time.Since(begin))
		}
		sid := execution(got)["session_id"].(string)
		s.eventually("the session to be resumable", func() bool { return s.call("GET", "/sessions/"+sid, nil)["can_resume"] == true })
		// "Stop and send" of the web app does the same.
		if c := s.call("GET", "/channel?task_id="+id, nil); c["mechanism"] != "resume" || c["starts_run"] != true {
			t.Errorf("channel after the end: %v", c)
		}
		s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "say hello", "mechanism": "resume"})
		got = s.wait(id, "WAITING_FOR_USER")
		if e := execution(got); e["attempt"] != 2.0 || e["session_id"] != sid || e["resume"] != true {
			t.Errorf("resume: %v", e)
		}
	})
	t.Run("chat", func(t *testing.T) {
		id := s.task("Talk", "sleep 3", nil)
		s.wait(id, "RUNNING")
		s.eventually("the session", func() bool { return execution(s.call("GET", "/tasks/"+id, nil))["session_id"] != nil })
		file := s.upload("notes.txt", "remember the milk")
		m := s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "say hello", "attachment_ids": []string{file}})
		if m["mechanism"] != "direct" || m["status"] != "SENDING" {
			t.Errorf("a message to a working agent goes to it: %v %v", m["mechanism"], m["status"])
		}
		var x map[string]any
		s.eventually("the agent to confirm the message", func() bool {
			x = s.call("GET", "/tasks/"+id, nil)
			return x["messages"].([]any)[0].(map[string]any)["status"] == "ACKNOWLEDGED"
		})
		if e := execution(x); e["attempt"] != 1.0 || e["status"] != "RUNNING" {
			t.Errorf("the message must not start or end a run: %v", e)
		}
		s.eventually("the run to end with an answer to both", func() bool {
			x = s.call("GET", "/tasks/"+id, nil)
			return execution(x)["status"] == "COMPLETED"
		})
		e := execution(x)
		if r, _ := e["result"].(string); !strings.Contains(r, "say hello") {
			t.Errorf("result: %v", e["result"])
		}
		if d := e["deliveries"].([]any); len(d) != 1 || d[0].(map[string]any)["status"] != "DELIVERED" {
			t.Errorf("file: %v", d)
		}
		s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "say more"})
		s.eventually("the answer", func() bool {
			x := execution(s.call("GET", "/tasks/"+id, nil))
			return x["attempt"] == 2.0 && x["status"] == "COMPLETED"
		})
	})
	t.Run("knowledge and workflow", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(s.work, "docs"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.work, "docs", "a.md"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		machine := s.target()["machine_id"].(string)
		found := s.call("POST", "/machines/"+machine+"/scan-directory", map[string]any{"directory": s.work})
		if l := found["scan"].(map[string]any)["sources"].([]any); len(l) == 0 || l[0].(map[string]any)["path"] != "docs" {
			t.Errorf("scan: %v", l)
		}
		s.call("PUT", "/projects/00000000-0000-4000-8000-00000000f001", map[string]any{"workspace_id": "00000000-0000-4000-8000-000000000002", "machine_id": machine, "root": found["directory"], "name": "Work", "rules": "Be brief.", "knowledge": []any{map[string]any{"path": "docs", "about": ""}}})
		id := s.task("Look into it", "hello", map[string]any{"workflow_id": "00000000-0000-4000-8000-000000000203"})
		stage := func(i int) map[string]any {
			return s.call("GET", "/tasks/"+id, nil)["stages"].([]any)[i].(map[string]any)
		}
		// The simulated agent gives no verdict, so a person has to look.
		s.eventually("the second stage to wait", func() bool { return stage(1)["status"] == "WAITING_FOR_USER" })
		if stage(0)["status"] != "COMPLETED" || s.call("GET", "/tasks/"+id, nil)["status"] != "WAITING_FOR_USER" {
			t.Errorf("first stage: %v", stage(0)["status"])
		}
		s.call("POST", "/tasks/"+stage(1)["id"].(string)+"/send-back", map[string]any{"to_task_id": stage(0)["id"], "text": "again"})
		s.eventually("both stages to run again", func() bool {
			return stage(0)["attempt_count"] == 2.0 && stage(1)["attempt_count"] == 2.0 && stage(1)["status"] == "WAITING_FOR_USER"
		})
		s.call("POST", "/tasks/"+stage(1)["id"].(string)+"/status", map[string]any{"status": "COMPLETED"})
		s.wait(id, "COMPLETED")
	})
	t.Run("assistant", func(t *testing.T) {
		id := s.call("POST", "/assistant/conversations", map[string]any{"text": "sleep 15"})["id"].(string)
		s.wait(id, "RUNNING")
		x := execution(s.call("GET", "/tasks/"+id, nil))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.Command(filepath.Join(s.bin, "amc"), "mcp", "--assistant", x["id"].(string), "--config", filepath.Join(s.dir, "collector.json"))
		cmd.Env = s.env
		c, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		use := func(tool string, args map[string]any) (string, bool) {
			t.Helper()
			r, err := c.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			return r.Content[0].(*sdk.TextContent).Text, !r.IsError
		}
		if out, ok := use("get_overview", nil); !ok {
			t.Fatal(out)
		}
		in := map[string]any{"title": "From the assistant", "description": "say hello", "folder": s.work}
		if out, ok := use("create_task", in); ok {
			t.Fatalf("created without the yes of a person: %s", out)
		}
		// The simulated assistant asks as a real one does.
		asks := s.call("POST", "/assistant/conversations", map[string]any{"text": "call tool mission-control.create_task " + js(in)})["id"].(string)
		ask := s.asked(asks, 20*time.Second)
		if ask == nil {
			t.Fatal("it did not ask")
		}
		if c := s.preview(ask); c["kind"] != "create" || c["problem"] != nil {
			t.Errorf("preview: %s", js(c))
		}
		s.decide(ask, "approve")
		s.wait(asks, "COMPLETED")
		_, out, _ := strings.Cut(execution(s.call("GET", "/tasks/"+asks, nil))["result"].(string), "{")
		var made struct{ ID string }
		if err := json.NewDecoder(strings.NewReader("{" + out)).Decode(&made); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		s.eventually("the task to run beside the conversation", func() bool { return execution(s.call("GET", "/tasks/"+made.ID, nil))["status"] == "COMPLETED" })
		s.call("POST", "/executions/"+x["id"].(string)+"/cancel", nil)
		s.eventually("the conversation to stop", func() bool { return execution(s.call("GET", "/tasks/"+id, nil))["status"] == "CANCELLED" })
		if out, ok := use("get_overview", nil); ok {
			t.Errorf("the tools work after the end of the conversation: %s", out)
		}
	})
	t.Run("failure", func(t *testing.T) { s.wait(s.task("Fails", "fail", nil), "FAILED") })
	t.Run("custom agent", func(t *testing.T) {
		s.run("amc", "emit", "--provider", "my-agent", "--type", "session.started", "--session", "one", "--payload", `{"title":"My own agent"}`)
		s.eventually("the custom session", func() bool {
			return len(s.call("GET", "/sessions?provider=my-agent", nil)["items"].([]any)) == 1
		})
	})
	t.Run("server restart loses nothing", func(t *testing.T) {
		s.stop(s.server)
		for i := range 5 {
			s.run("amc", "emit", "--provider", "my-agent", "--type", "message.user", "--session", "one", "--key", fmt.Sprint("k", i), "--payload", `{"text":"hi"}`)
		}
		s.server = s.spawn("amc-server", "serve")
		s.eventually("the buffered events", func() bool {
			r, err := http.Get(s.url + "/healthz")
			if err != nil {
				return false
			}
			r.Body.Close()
			return len(s.call("GET", "/events?type=message.user&provider=my-agent", nil)["items"].([]any)) == 5
		})
	})
	t.Run("mcp", func(t *testing.T) {
		ws := s.call("GET", "/workspaces", nil)["items"].([]any)[0].(map[string]any)["id"].(string)
		tok := strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "mcp", "-role", "mcp", "-workspace", ws))
		cmd := exec.Command(filepath.Join(s.bin, "amc"), "mcp", "-server", s.url)
		cmd.Env = append(s.env, "AMC_MCP_TOKEN="+tok)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		c, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		r, err := c.CallTool(ctx, &sdk.CallToolParams{Name: "create_task", Arguments: map[string]any{"title": "From an app", "status": "RUNNING"}})
		if err != nil || r.IsError {
			t.Fatalf("%v %+v", err, r)
		}
		var out struct {
			TaskID string `json:"task_id"`
		}
		if err := json.Unmarshal([]byte(r.Content[0].(*sdk.TextContent).Text), &out); err != nil {
			t.Fatal(err)
		}
		if got := s.call("GET", "/tasks/"+out.TaskID, nil); got["origin"] != "mcp" || got["status_basis"] != "reported" {
			t.Errorf("task: %v %v", got["origin"], got["status_basis"])
		}
	})
}
