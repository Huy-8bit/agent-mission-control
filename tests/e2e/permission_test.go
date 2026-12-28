package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// post sends a request with a token and returns the refusal too.
func (s *stack) post(token, path string, body any) (int, map[string]any) {
	s.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", s.url+"/api/v1"+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ = io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return res.StatusCode, out
}

func (s *stack) detail(id string) map[string]any { return s.call("GET", "/tasks/"+id, nil) }

func (s *stack) list(path string) []any { return s.call("GET", path, nil)["items"].([]any) }

// change asks for another permission mode and wants it to be taken up.
func (s *stack) change(t *testing.T, id, mode string) map[string]any {
	t.Helper()
	code, c := s.post(s.token, "/tasks/"+id+"/permission-mode", map[string]any{"permission_mode": mode})
	if code != 202 {
		t.Fatalf("change to %s: %d %s", mode, code, js(c))
	}
	return c
}

// settled waits until a change is not pending any more.
func (s *stack) settled(t *testing.T, id string, change map[string]any, most time.Duration) map[string]any {
	t.Helper()
	begin := time.Now()
	for end := begin.Add(most); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		for _, x := range s.detail(id)["permission_changes"].([]any) {
			if x := x.(map[string]any); x["id"] == change["id"] && x["status"] != "PENDING" {
				asked, _ := time.Parse(time.RFC3339Nano, x["requested_at"].(string))
				done, _ := time.Parse(time.RFC3339Nano, x["resolved_at"].(string))
				t.Logf("change to %v: %v after %s (withdrawn %v)", x["to_mode"], x["status"], done.Sub(asked).Round(time.Millisecond), x["withdrawn"])
				return x
			}
		}
	}
	t.Fatalf("the change stays pending: %s", js(s.detail(id)["permission_changes"]))
	return nil
}

func modeOf(x any) any { return x.(map[string]any)["permission_mode"] }

// once checks that the history and the activity tell of exactly one change.
func (s *stack) once(t *testing.T, id string, c map[string]any) {
	t.Helper()
	var events, lines []any
	s.eventually("the change in the history", func() bool {
		events = s.list("/events?type=permission.changed&task_id=" + id)
		return len(events) > 0
	})
	for _, a := range s.list("/activity?task_id=" + id) {
		if a.(map[string]any)["kind"] == "permission_changed" {
			lines = append(lines, a)
		}
	}
	if len(events) != 1 || len(lines) != 1 {
		t.Fatalf("history: %d events, %d lines of activity: %s %s", len(events), len(lines), js(events), js(lines))
	}
	e := events[0].(map[string]any)
	p := e["payload"].(map[string]any)
	if p["from"] != c["from_mode"] || p["to"] != c["to_mode"] || p["by"] != "e2e" || p["via"] != "api" || p["status"] != c["status"] || e["timestamp"] == nil {
		t.Errorf("event: %s", js(e))
	}
	l := lines[0].(map[string]any)
	text, _ := l["text"].(string)
	if !strings.Contains(text, "→") || !strings.Contains(text, "by e2e") || l["at"] == nil {
		t.Errorf("activity: %s", js(l))
	}
	t.Logf("history: %v | activity: %v", e["summary"], text)
}

func TestPermissionMode(t *testing.T) {
	s := start(t, "mock")
	running := func(t *testing.T, title, prompt string) string {
		t.Helper()
		id := s.task(title, prompt, nil)
		s.wait(id, "RUNNING")
		s.eventually("the command to run", func() bool { return len(s.list("/tool-calls?task_id="+id)) > 0 })
		return id
	}

	t.Run("a running agent", func(t *testing.T) {
		id := running(t, "Change while it sleeps", "sleep 4")
		before := execution(s.detail(id))
		if p := s.detail(id)["permission"].(map[string]any); p["mode"] != "manual" || p["effect"] != "now" {
			t.Errorf("permission: %s", js(p))
		}
		c := s.change(t, id, "auto")
		if c["status"] != "PENDING" || c["execution_id"] != before["id"] || c["from_mode"] != "manual" || c["requested_by"] != "e2e" || c["via"] != "api" {
			t.Errorf("change: %s", js(c))
		}
		got := s.settled(t, id, c, 10*time.Second)
		d := s.detail(id)
		x := execution(d)
		if got["status"] != "APPLIED" || x["id"] != before["id"] || x["attempt"] != 1.0 || x["status"] != "RUNNING" || len(d["executions"].([]any)) != 1 {
			t.Errorf("%v; run %v %v %v", got["status"], x["id"], x["attempt"], x["status"])
		}
		if modeOf(x["config"]) != "auto" || modeOf(d["exec_config"]) != "auto" || d["permission"].(map[string]any)["mode"] != "auto" {
			t.Errorf("mode: run %v, task %v, state %s", modeOf(x["config"]), modeOf(d["exec_config"]), js(d["permission"]))
		}
		s.wait(id, "WAITING_FOR_USER")
		s.once(t, id, got)
		s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "say more"})
		s.eventually("the next run", func() bool {
			x = execution(s.detail(id))
			return x["attempt"] == 2.0 && x["status"] == "COMPLETED"
		})
		if modeOf(x["config"]) != "auto" {
			t.Errorf("next run: %v", modeOf(x["config"]))
		}
	})

	t.Run("a waiting approval", func(t *testing.T) {
		id := s.task("Waits for approval", "approve", nil)
		s.wait(id, "WAITING_FOR_APPROVAL")
		c := s.change(t, id, "auto")
		got := s.settled(t, id, c, 10*time.Second)
		d := s.wait(id, "WAITING_FOR_USER")
		x := execution(d)
		if got["status"] != "APPLIED" || got["withdrawn"] != 1.0 {
			t.Errorf("change: %s", js(got))
		}
		if x["attempt"] != 1.0 || x["status"] != "COMPLETED" || !strings.Contains(x["result"].(string), "approved and done") {
			t.Errorf("run: %s", js(x))
		}
		a := s.list("/approvals?task_id=" + id)
		if len(a) != 1 || a[0].(map[string]any)["status"] != "WITHDRAWN" {
			t.Errorf("approvals: %s", js(a))
		}
		s.once(t, id, got)
	})

	t.Run("the provider refuses", func(t *testing.T) {
		id := running(t, "Keeps its mode", "keep mode, sleep 3")
		got := s.settled(t, id, s.change(t, id, "auto"), 10*time.Second)
		if e, _ := got["error"].(string); got["status"] != "FAILED" || !strings.Contains(e, "cannot change") {
			t.Errorf("change: %s", js(got))
		}
		d := s.wait(id, "WAITING_FOR_USER")
		if modeOf(execution(d)["config"]) != "manual" || modeOf(d["exec_config"]) != "manual" || d["permission"].(map[string]any)["mode"] != "manual" {
			t.Errorf("the mode changed: %v %v", modeOf(execution(d)["config"]), modeOf(d["exec_config"]))
		}
		s.once(t, id, got)
	})

	var endedFirst string
	var endedChange map[string]any
	t.Run("the run ends first", func(t *testing.T) {
		id := running(t, "Ends first", "ignore mode, sleep 3")
		endedFirst = id
		c := s.change(t, id, "auto")
		for name, want := range map[string]int{"manual": 409, "auto": 409} { // one change at a time
			if code, out := s.post(s.token, "/tasks/"+id+"/permission-mode", map[string]any{"permission_mode": name}); code != want {
				t.Errorf("a second change to %s: %d %s", name, code, js(out))
			}
		}
		got := s.settled(t, id, c, 15*time.Second)
		d := s.wait(id, "WAITING_FOR_USER")
		if got["status"] != "NEXT_RUN" || modeOf(execution(d)["config"]) != "manual" || modeOf(d["exec_config"]) != "auto" {
			t.Errorf("%v; run %v, task %v", got["status"], modeOf(execution(d)["config"]), modeOf(d["exec_config"]))
		}
		endedChange = got
		s.once(t, id, got)
		s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "say more"})
		s.eventually("the next run", func() bool {
			x := execution(s.detail(id))
			return x["attempt"] == 2.0 && x["status"] == "COMPLETED" && modeOf(x["config"]) == "auto"
		})
	})

	t.Run("no confirmation in time", func(t *testing.T) {
		id := running(t, "Says nothing", "ignore mode, sleep 24")
		got := s.settled(t, id, s.change(t, id, "auto"), 30*time.Second)
		if e, _ := got["error"].(string); got["status"] != "FAILED" || !strings.Contains(e, "not known") {
			t.Errorf("change: %s", js(got))
		}
		d := s.detail(id)
		if modeOf(execution(d)["config"]) != "manual" || modeOf(d["exec_config"]) != "manual" {
			t.Errorf("the mode changed: %v %v", modeOf(execution(d)["config"]), modeOf(d["exec_config"]))
		}
		s.wait(id, "WAITING_FOR_USER")
		s.once(t, id, got)
		if endedChange != nil { // the time for its answer is long over
			s.once(t, endedFirst, endedChange)
		}
	})

	t.Run("a workflow", func(t *testing.T) {
		const flow = "00000000-0000-4000-8000-0000000002e1"
		// In the mode "manual" the second stage would stop to ask.
		s.call("PUT", "/factory/workflows/"+flow, map[string]any{"name": "Two stages", "stages": []any{
			map[string]any{"key": "one", "name": "One", "role": "analyst", "instructions": "sleep 4"},
			map[string]any{"key": "two", "name": "Two", "role": "analyst", "instructions": "approve"},
		}})
		id := s.task("In stages", "hello", map[string]any{"workflow_id": flow})
		stage := func(i int) map[string]any {
			return s.detail(s.detail(id)["stages"].([]any)[i].(map[string]any)["id"].(string))
		}
		s.eventually("the command of the first stage", func() bool { return len(s.list("/tool-calls?task_id="+stage(0)["id"].(string))) > 0 })
		before := execution(stage(0))
		c := s.change(t, id, "auto")
		if c["status"] != "PENDING" || c["execution_id"] != before["id"] {
			t.Errorf("change: %s", js(c))
		}
		got := s.settled(t, id, c, 10*time.Second)
		first := stage(0)
		if x := execution(first); got["status"] != "APPLIED" || x["id"] != before["id"] || x["attempt"] != 1.0 || x["status"] != "RUNNING" || modeOf(x["config"]) != "auto" {
			t.Errorf("first stage: %v, run %v %v %v %v", got["status"], x["id"], x["attempt"], x["status"], modeOf(x["config"]))
		}
		s.eventually("both stages to be completed", func() bool {
			return stage(0)["status"] == "COMPLETED" && stage(1)["status"] == "COMPLETED"
		})
		second := stage(1)
		x := execution(second)
		if r, _ := x["result"].(string); modeOf(x["config"]) != "auto" || modeOf(second["exec_config"]) != "auto" || !strings.Contains(r, "approved and done") {
			t.Errorf("later stage: run %v, task %v, result %v", modeOf(x["config"]), modeOf(second["exec_config"]), x["result"])
		}
		if a := s.list("/approvals?task_id=" + second["id"].(string)); len(a) != 0 {
			t.Errorf("the later stage asked: %s", js(a))
		}
		if d := s.detail(id); modeOf(d["exec_config"]) != "auto" || len(d["executions"].([]any)) != 0 {
			t.Errorf("workflow: %v, runs %s", modeOf(d["exec_config"]), js(d["executions"]))
		}
		for name, task := range map[string]string{"workflow": id, "first stage": first["id"].(string), "later stage": second["id"].(string)} {
			rows := s.detail(task)["permission_changes"].([]any)
			var lines []any
			for _, a := range s.list("/activity?task_id=" + task) {
				if a.(map[string]any)["kind"] == "permission_changed" {
					lines = append(lines, a)
				}
			}
			t.Logf("%s: rows %s | activity %s", name, js(rows), js(lines))
			if len(rows) != 1 || len(lines) != 1 {
				t.Errorf("%s: %d rows in the history, %d lines of activity", name, len(rows), len(lines))
			}
		}
	})

	t.Run("who may not", func(t *testing.T) {
		id := running(t, "Not for agents", "sleep 8")
		ws := s.list("/workspaces")[0].(map[string]any)["id"].(string)
		mcpToken := strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "mcp", "-role", "mcp", "-workspace", ws))
		collectorToken := strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "other", "-role", "collector"))
		for name, token := range map[string]string{"mcp": mcpToken, "collector": collectorToken} {
			code, out := s.post(token, "/tasks/"+id+"/permission-mode", map[string]any{"permission_mode": "auto"})
			t.Logf("%s token: %d %s", name, code, js(out))
			if code != 401 && code != 403 {
				t.Errorf("the %s token was not refused: %d", name, code)
			}
		}
		code, out := s.post(mcpToken, "/mcp/call", map[string]any{"tool": "set_permission_mode", "arguments": map[string]any{"task_id": id, "permission_mode": "auto"}})
		if code != 400 {
			t.Errorf("mcp/call: %d %s", code, js(out))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.Command(filepath.Join(s.bin, "amc"), "mcp", "-server", s.url)
		cmd.Env = append(s.env, "AMC_MCP_TOKEN="+mcpToken)
		c, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		tools, err := c.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools.Tools {
			if strings.Contains(tool.Name, "permission") {
				t.Errorf("an agent has the tool %s", tool.Name)
			}
		}
		if code, out := s.post(s.token, "/tasks/"+id+"/permission-mode", map[string]any{"permission_mode": "bypassPermissions"}); code != 400 && code != 422 {
			t.Errorf("unknown mode: %d %s", code, js(out))
		}
		if code, out := s.post(s.token, "/tasks/"+id+"/permission-mode", map[string]any{"permission_mode": "manual"}); code != 409 {
			t.Errorf("the same mode: %d %s", code, js(out))
		}
		d := s.detail(id)
		if modeOf(execution(d)["config"]) != "manual" || modeOf(d["exec_config"]) != "manual" || len(d["permission_changes"].([]any)) != 0 {
			t.Errorf("something changed: %s", js(d["permission_changes"]))
		}
		s.wait(id, "WAITING_FOR_USER")
	})

	t.Run("the assistant", func(t *testing.T) {
		task := running(t, "Target", "sleep 10")
		id := s.call("POST", "/assistant/conversations", map[string]any{"text": "sleep 6"})["id"].(string)
		s.wait(id, "RUNNING")
		x := execution(s.detail(id))
		if s.detail(id)["permission"] != nil {
			t.Error("a conversation shows a permission mode to change")
		}
		if code, out := s.post(s.token, "/tasks/"+id+"/permission-mode", map[string]any{"permission_mode": "auto"}); code != 409 {
			t.Errorf("a conversation: %d %s", code, js(out))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.Command(filepath.Join(s.bin, "amc"), "mcp", "--assistant", x["id"].(string), "--config", filepath.Join(s.dir, "collector.json"))
		cmd.Env = s.env
		c, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		r, err := c.CallTool(ctx, &sdk.CallToolParams{Name: "set_permission_mode", Arguments: map[string]any{"task_id": task, "permission_mode": "auto"}})
		if err != nil {
			t.Fatal(err)
		}
		text := r.Content[0].(*sdk.TextContent).Text
		t.Logf("without approval: %s", text)
		if !r.IsError || modeOf(s.detail(task)["exec_config"]) != "manual" || len(s.detail(task)["permission_changes"].([]any)) != 0 {
			t.Errorf("a call that nobody approved changed something: %s", text)
		}
		s.call("POST", "/executions/"+x["id"].(string)+"/cancel", nil)
		s.wait(task, "WAITING_FOR_USER")
	})
}

// fakeCodex is a program that answers as Codex does. It notes the arguments of each run,
// and a prompt with "sleep" waits until the file release exists.
const fakeCodex = `#!/bin/sh
case "$1" in
--version) echo 'codex-cli 9.9.9-test.1' ;;
login) echo 'Logged in using ChatGPT' >&2 ;;
exec)
	[ "$2" = --help ] && exit 0
	prompt=$(cat)
	printf '%s %s\n' "$$" "$*" | tr '\n' ' ' >>"DIR/runs"
	echo >>"DIR/runs"
	echo '{"type":"thread.started","thread_id":"cccccccc-1111-7222-8333-dddddddddddd"}'
	echo '{"type":"turn.started"}'
	case "$prompt" in *sleep*) while [ ! -f "DIR/release" ]; do [ -d "DIR" ] || exit 1; sleep 0.1; done ;; esac
	echo '{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"OK","phase":"final_answer"}}'
	echo '{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":1,"reasoning_output_tokens":0}}'
	;;
*) exit 1 ;;
esac
`

func TestPermissionModeOfCodex(t *testing.T) {
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "codex"), []byte(strings.ReplaceAll(fakeCodex, "DIR", fake)), 0o700); err != nil {
		t.Fatal(err)
	}
	// Neither the program nor the settings of the person.
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CODEX_HOME", filepath.Join(fake, "home"))
	s := start(t, "codex")
	runs := func() []string {
		b, _ := os.ReadFile(filepath.Join(fake, "runs"))
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	id := s.call("POST", "/tasks", map[string]any{"title": "Codex keeps its mode", "description": "sleep", "run": true,
		"exec_config": map[string]any{"provider": "codex", "machine_id": s.target()["machine_id"], "cwd": s.work, "permission_mode": "workspace-write"}})["id"].(string)
	s.wait(id, "RUNNING")
	s.eventually("the program", func() bool { return runs()[0] != "" })
	if p := s.detail(id)["permission"].(map[string]any); p["effect"] != "next_run" || !strings.Contains(p["reason"].(string), "cannot change") {
		t.Errorf("permission: %s", js(p))
	}
	c := s.change(t, id, "read-only")
	if e, _ := c["execution_id"].(string); c["status"] != "NEXT_RUN" || e != "" || c["from_mode"] != "workspace-write" {
		t.Errorf("change: %s", js(c))
	}
	time.Sleep(time.Second) // a restart would show by now
	d := s.detail(id)
	x, p := execution(d), d["permission"].(map[string]any)
	if x["status"] != "RUNNING" || x["attempt"] != 1.0 || modeOf(x["config"]) != "workspace-write" || modeOf(d["exec_config"]) != "read-only" {
		t.Errorf("run %v %v %v, task %v", x["status"], x["attempt"], modeOf(x["config"]), modeOf(d["exec_config"]))
	}
	if p["mode"] != "workspace-write" || p["next_mode"] != "read-only" {
		t.Errorf("permission: %s", js(p))
	}
	t.Logf("reason: %v", p["reason"])
	if r := runs(); len(r) != 1 || !strings.Contains(r[0], " -s workspace-write ") {
		t.Errorf("runs: %q", r)
	}
	s.once(t, id, c)
	if err := os.WriteFile(filepath.Join(fake, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.wait(id, "WAITING_FOR_USER")
	s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "say more"})
	s.eventually("the next run", func() bool {
		x = execution(s.detail(id))
		return x["attempt"] == 2.0 && x["ended_at"] != nil
	})
	if r := runs(); x["status"] != "COMPLETED" || modeOf(x["config"]) != "read-only" || len(r) != 2 || !strings.Contains(r[1], " -s read-only ") {
		t.Errorf("next run %v %v: %q", x["status"], modeOf(x["config"]), r)
	}
}

// claudeRun is one task of the real Claude Code.
type claudeRun struct {
	s        *stack
	t        *testing.T
	id       string
	begin    time.Time
	approved map[string]bool
}

func (r *claudeRun) start(prompt string) {
	r.begin, r.approved = time.Now(), map[string]bool{}
	r.id = r.s.call("POST", "/tasks", map[string]any{"title": "Change the mode", "description": prompt, "run": true,
		"exec_config": map[string]any{"provider": "claude-code", "machine_id": r.s.target()["machine_id"], "cwd": r.s.work, "permission_mode": "manual", "model": "haiku", "effort": "low"}})["id"].(string)
}

func (r *claudeRun) until(what string, f func(task map[string]any) bool) map[string]any {
	r.t.Helper()
	for end := time.Now().Add(150 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		d := r.s.detail(r.id)
		if f(d) {
			return d
		}
		if execution(d)["ended_at"] != nil {
			r.log()
			r.t.Fatalf("the run ended before %s: %s", what, js(execution(d)))
		}
	}
	r.log()
	r.t.Fatalf("waited too long for %s", what)
	return nil
}

func (r *claudeRun) approvals() (out []map[string]any) {
	for _, a := range r.s.list("/approvals?task_id=" + r.id) {
		out = append(out, a.(map[string]any))
	}
	return out
}

// approve says yes to what waits, but never to a change of a file.
func (r *claudeRun) approve() {
	for _, a := range r.approvals() {
		if a["status"] == "PENDING" && a["tool_name"] != "Write" && a["tool_name"] != "Edit" && !r.approved[a["id"].(string)] {
			r.approved[a["id"].(string)] = true
			r.t.Logf("approve %v %s after %s", a["tool_name"], js(a["input"]), time.Since(r.begin).Round(time.Second))
			r.s.call("POST", "/approvals/"+a["id"].(string)+"/decision", map[string]any{"decision": "approve"})
		}
	}
}

func (r *claudeRun) call(tool, contains string) map[string]any {
	for _, c := range r.s.list("/tool-calls?task_id=" + r.id) {
		if c := c.(map[string]any); c["name"] == tool && strings.Contains(js(c), contains) {
			return c
		}
	}
	return nil
}

func (r *claudeRun) log() {
	for _, a := range r.approvals() {
		r.t.Logf("approval: %v %v %s", a["tool_name"], a["status"], js(a["input"]))
	}
	for _, c := range r.s.list("/tool-calls?task_id=" + r.id) {
		c := c.(map[string]any)
		r.t.Logf("tool: %v %v agent %v %.150v", c["name"], c["status"], c["agent_id"], c["input_summary"])
	}
}

// finish waits for the end of the same run and checks the file and the mode.
func (r *claudeRun) finish(file string, change map[string]any) {
	r.t.Helper()
	d := r.until("the end of the run", func(d map[string]any) bool {
		r.approve()
		for _, a := range r.approvals() {
			if a["status"] == "PENDING" && (a["tool_name"] == "Write" || a["tool_name"] == "Edit") {
				r.log()
				r.t.Fatalf("the write waits for approval although the mode is acceptEdits: %s", js(a))
			}
		}
		return execution(d)["ended_at"] != nil
	})
	x := execution(d)
	r.t.Logf("ended after %s: %v %v", time.Since(r.begin).Round(time.Second), x["status"], x["result"])
	r.log()
	if change["status"] != "APPLIED" {
		r.t.Errorf("change: %s", js(change))
	}
	if x["status"] != "COMPLETED" || x["attempt"] != 1.0 || len(d["executions"].([]any)) != 1 || modeOf(x["config"]) != "acceptEdits" || modeOf(d["exec_config"]) != "acceptEdits" {
		r.t.Errorf("run %v attempt %v, mode %v, task %v", x["status"], x["attempt"], modeOf(x["config"]), modeOf(d["exec_config"]))
	}
	if _, err := os.Stat(filepath.Join(r.s.work, file)); err != nil {
		r.t.Errorf("the file was not written: %v", err)
	}
	r.s.once(r.t, r.id, change)
}

// TestClaudePermissionMode changes the mode of a run of the real Claude Code. It uses the
// plan of the person who runs it: AMC_TEST_CLAUDE=1 go test -run ClaudePermission -v ./tests/e2e
func TestClaudePermissionMode(t *testing.T) {
	if os.Getenv("AMC_TEST_CLAUDE") == "" {
		t.Skip("AMC_TEST_CLAUDE is not set")
	}
	for _, kv := range os.Environ() { // this may run inside a session of Claude Code
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "CLAUDE") || k == "AI_AGENT" {
			t.Setenv(k, "") // restores it afterwards
			os.Unsetenv(k)
		}
	}
	s := start(t, "claude-code")
	run := func(t *testing.T, prompt string) *claudeRun {
		t.Helper()
		r := &claudeRun{s: s, t: t}
		r.start(prompt)
		return r
	}
	sleeping := func(r *claudeRun) {
		r.t.Helper()
		var since time.Time
		r.until("the command to run", func(map[string]any) bool {
			r.approve()
			c := r.call("Bash", "sleep 12")
			if c == nil || c["status"] != "RUNNING" {
				return false
			}
			if since.IsZero() {
				since = time.Now()
			}
			return time.Since(since) > 2*time.Second // past a request that was still open
		})
	}

	t.Run("during a command", func(t *testing.T) {
		r := run(t, "First run the shell command `sleep 12` once, in the foreground, and wait for it. After it has ended, use the Write tool to create the file one.txt containing hi. Then answer DONE. Do nothing else.")
		sleeping(r)
		c := s.change(t, r.id, "acceptEdits")
		got := s.settled(t, r.id, c, 25*time.Second)
		if st := r.call("Bash", "sleep 12")["status"]; st != "RUNNING" {
			t.Errorf("the command was %v when the change was confirmed", st)
		}
		r.finish("one.txt", got)
		for _, a := range r.approvals() {
			if a["tool_name"] == "Write" {
				t.Errorf("an approval was asked for the write: %s", js(a))
			}
		}
	})

	t.Run("a waiting write", func(t *testing.T) {
		r := run(t, "Use the Write tool to create the file two.txt containing hi. Then answer DONE. Do nothing else.")
		r.until("the write to wait", func(map[string]any) bool {
			r.approve()
			for _, a := range r.approvals() {
				if a["tool_name"] == "Write" && a["status"] == "PENDING" {
					return true
				}
			}
			return false
		})
		c := s.change(t, r.id, "acceptEdits")
		got := s.settled(t, r.id, c, 25*time.Second)
		r.finish("two.txt", got)
		if got["withdrawn"] != 1.0 {
			t.Errorf("withdrawn: %v", got["withdrawn"])
		}
		writes := 0
		for _, a := range r.approvals() {
			if a["tool_name"] == "Write" {
				writes++
				if a["status"] != "WITHDRAWN" {
					t.Errorf("approval: %s", js(a))
				}
			}
		}
		if writes != 1 {
			t.Errorf("approvals for the write: %d", writes)
		}
	})

	t.Run("at the start", func(t *testing.T) {
		r := run(t, "Use the Write tool to create the file three.txt containing hi. Then answer DONE. Do nothing else.")
		var seen any
		for end := time.Now().Add(30 * time.Second); seen != "RUNNING"; time.Sleep(5 * time.Millisecond) {
			x := execution(s.detail(r.id))
			if seen = x["status"]; x["ended_at"] != nil || time.Now().After(end) {
				t.Fatalf("never seen running: %s", js(x))
			}
		}
		t.Logf("running after %s", time.Since(r.begin).Round(time.Millisecond))
		c := s.change(t, r.id, "acceptEdits")
		t.Logf("answer: %v", c["status"])
		got := s.settled(t, r.id, c, 25*time.Second)
		r.finish("three.txt", got)
		n := 0
		for _, a := range r.approvals() {
			if a["tool_name"] == "Write" {
				n++
			}
		}
		t.Logf("approvals asked for the write: %d", n)
	})

	t.Run("with a sub-agent", func(t *testing.T) {
		r := run(t, "Use the Agent tool once to start one general-purpose sub-agent in the foreground (not in the background) and wait for it. Its task, word for word: \"Run the shell command `sleep 12` once in the foreground and wait for it. After it has ended, use the Write tool to create the file four.txt containing hi. Then answer DONE.\" Do not do any of this yourself. Then answer DONE.")
		sleeping(r)
		main := r.call("Agent", "")
		if main == nil {
			main = r.call("Task", "")
		}
		bash := r.call("Bash", "sleep 12")
		if main == nil || bash["agent_id"] == main["agent_id"] {
			r.log()
			t.Fatal("the command does not run in a sub-agent")
		}
		c := s.change(t, r.id, "acceptEdits")
		got := s.settled(t, r.id, c, 25*time.Second)
		r.finish("four.txt", got)
		if w := r.call("Write", "four.txt"); w == nil || w["agent_id"] != bash["agent_id"] {
			t.Errorf("the sub-agent did not write the file: %s", js(w))
		}
		for _, a := range r.approvals() {
			if a["tool_name"] == "Write" {
				t.Errorf("an approval was asked for the write: %s", js(a))
			}
		}
	})
}

// TestClaudeAssistantChangesMode lets a person ask the assistant for another mode of a task
// that works, both with the real Claude Code: AMC_TEST_CLAUDE=1 go test -run ClaudeAssistantChangesMode -v ./tests/e2e
func TestClaudeAssistantChangesMode(t *testing.T) {
	if os.Getenv("AMC_TEST_CLAUDE") == "" {
		t.Skip("AMC_TEST_CLAUDE is not set")
	}
	for _, kv := range os.Environ() { // this may run inside a session of Claude Code
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "CLAUDE") || k == "AI_AGENT" {
			t.Setenv(k, "") // restores it afterwards
			os.Unsetenv(k)
		}
	}
	s := start(t, "claude-code")
	const title = "Chờ bốn mươi giây"
	task := &claudeRun{s: s, t: t, begin: time.Now(), approved: map[string]bool{}}
	task.id = s.call("POST", "/tasks", map[string]any{"title": title, "run": true,
		"description": "Run the shell command `sleep 40` once, in the foreground, and wait for it. Then answer DONE. Do nothing else.",
		"exec_config": map[string]any{"provider": "claude-code", "machine_id": s.target()["machine_id"], "cwd": s.work, "permission_mode": "manual", "model": "haiku", "effort": "low"}})["id"].(string)
	task.until("the command to run", func(map[string]any) bool {
		task.approve()
		c := task.call("Bash", "sleep 40")
		return c != nil && c["status"] == "RUNNING"
	})
	before := execution(s.detail(task.id))

	begin := time.Now()
	id := s.call("POST", "/assistant/conversations", map[string]any{"text": "Đổi quyền của task \"" + title + "\" sang acceptEdits.\n[Open page: /tasks]"})["id"].(string)
	var ask map[string]any
	for ask == nil && time.Since(begin) < 90*time.Second {
		if l := s.list("/approvals?status=PENDING&task_id=" + id); len(l) > 0 {
			ask = l[0].(map[string]any)
		} else if x := execution(s.detail(id)); x["ended_at"] != nil {
			t.Fatalf("no approval was asked: %s", js(x))
		}
		time.Sleep(100 * time.Millisecond)
	}
	if ask == nil {
		t.Fatal("no approval was asked in time")
	}
	t.Logf("asked after %s: %v %s", time.Since(begin).Round(time.Second), ask["tool_name"], js(ask["input"]))
	in, _ := ask["input"].(map[string]any)
	if !strings.HasSuffix(ask["tool_name"].(string), "set_permission_mode") || in["task_id"] != task.id || in["permission_mode"] != "acceptEdits" || ask["decidable"] != true {
		t.Fatalf("approval: %s", js(ask))
	}
	d := s.detail(task.id)
	if modeOf(d["exec_config"]) != "manual" || modeOf(execution(d)["config"]) != "manual" || len(d["permission_changes"].([]any)) != 0 {
		t.Fatalf("changed before the answer: %s %s", js(d["exec_config"]), js(d["permission_changes"]))
	}
	s.call("POST", "/approvals/"+ask["id"].(string)+"/decision", map[string]any{"decision": "approve"})
	var change map[string]any
	s.eventually("the change", func() bool {
		if l := s.detail(task.id)["permission_changes"].([]any); len(l) > 0 {
			change = l[0].(map[string]any)
		}
		return change != nil && change["status"] != "PENDING"
	})
	d = s.detail(task.id)
	x := execution(d)
	t.Logf("change: %s", js(change))
	if change["status"] != "APPLIED" || change["via"] != "assistant" || change["execution_id"] != before["id"] ||
		x["id"] != before["id"] || x["attempt"] != 1.0 || len(d["executions"].([]any)) != 1 || modeOf(x["config"]) != "acceptEdits" || modeOf(d["exec_config"]) != "acceptEdits" {
		t.Errorf("run %v %v %v, mode %v, task %v", x["id"], x["attempt"], x["status"], modeOf(x["config"]), modeOf(d["exec_config"]))
	}
	t.Logf("the command was %v when the change was seen", task.call("Bash", "sleep 40")["status"])
	var events []any
	s.eventually("the change in the history", func() bool {
		events = s.list("/events?type=permission.changed&task_id=" + task.id)
		return len(events) > 0
	})
	if p := events[0].(map[string]any)["payload"].(map[string]any); len(events) != 1 || p["via"] != "assistant" || p["status"] != "APPLIED" {
		t.Errorf("history: %s", js(events))
	}
	var conv map[string]any
	s2 := time.Now().Add(90 * time.Second)
	for conv = execution(s.detail(id)); conv["ended_at"] == nil && time.Now().Before(s2); conv = execution(s.detail(id)) {
		time.Sleep(200 * time.Millisecond)
	}
	t.Logf("assistant, %v: %v", conv["status"], conv["result"])
	for _, c := range s.list("/tool-calls?task_id=" + id) {
		c := c.(map[string]any)
		t.Logf("assistant tool: %v %v %.200v", c["name"], c["status"], c["input_summary"])
	}
	if conv["status"] != "COMPLETED" {
		t.Errorf("conversation: %s", js(conv))
	}
	d = task.until("the end of the run", func(d map[string]any) bool {
		task.approve()
		return execution(d)["ended_at"] != nil
	})
	if x = execution(d); x["status"] != "COMPLETED" || x["attempt"] != 1.0 || len(d["executions"].([]any)) != 1 {
		t.Errorf("run: %s", js(x))
	}
}
