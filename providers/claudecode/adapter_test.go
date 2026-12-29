package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/contracts/contracttest"
)

const (
	testSession = "aaaaaaaa-1111-4222-8333-bbbbbbbbbbbb"
	testSub     = "a0123456789abcdef"
	reasoning   = "PRIVATE-REASONING-TEXT"
	fileContent = "FILE-CONTENT-MUST-NOT-LEAK"
)

var (
	machine = uuid.MustParse("99999999-0000-4000-8000-000000000001")
	testEnv = contracts.Env{MachineID: machine, Capture: "standard"}
	sid     = event.SessionID(ID, machine, testSession)
)

// newTest returns an adapter that can never find the real program or the real logs.
func newTest(t *testing.T) *Adapter {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho '9.9.9 (Test)'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Config{ClaudePath: bin, ConfigDir: filepath.Join(dir, "config")})
	a, err := New(raw)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func fixture(t *testing.T, name string) [][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
}

func hookFixture(t *testing.T) (out []contracts.HookInput) {
	for _, l := range fixture(t, "hooks.jsonl") {
		var x struct {
			ReceivedAt time.Time       `json:"received_at"`
			Body       json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(l, &x); err != nil {
			t.Fatal(err)
		}
		out = append(out, contracts.HookInput{ReceivedAt: x.ReceivedAt, Body: x.Body})
	}
	return out
}

func fromHooks(t *testing.T) (out []event.Event) {
	a := newTest(t)
	for _, in := range hookFixture(t) {
		ev, err := a.NormalizeHook(context.Background(), testEnv, in)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev...)
	}
	return out
}

var testSpec = contracts.ExecSpec{ExecutionID: uuid.MustParse("77777777-0000-4000-8000-000000000001"), TaskID: uuid.MustParse("77777777-0000-4000-8000-000000000002"),
	Provider: ID, Prompt: "Build the demo feature", Cwd: "/home/dev/demo", PermissionMode: "manual", ExternalSessionID: testSession}

func fromStream(t *testing.T) ([]event.Event, contracts.Outcome) {
	_, p, err := newTest(t).Prepare(context.Background(), testEnv, testSpec, contracts.RunHooks{Command: []string{"/opt/amc", "hook", ID}, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var out []event.Event
	for _, l := range fixture(t, "stream.jsonl") {
		ev, err := p.ParseLine(context.Background(), l)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev...)
	}
	return out, p.Outcome()
}

// logTree writes the log fixtures the way the provider does.
func logTree(t *testing.T, a *Adapter) (main, sub string) {
	dir := filepath.Join(a.configDir, "projects", "-home-dev-demo")
	subs := filepath.Join(dir, testSession, "subagents")
	if err := os.MkdirAll(subs, 0o700); err != nil {
		t.Fatal(err)
	}
	main, sub = filepath.Join(dir, testSession+".jsonl"), filepath.Join(subs, "agent-"+testSub+".jsonl")
	for src, dst := range map[string]string{"session.jsonl": main, "subagent.jsonl": sub, "subagent.meta.json": strings.TrimSuffix(sub, ".jsonl") + ".meta.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", src))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return main, sub
}

type sink struct{ events []event.Event }

func (s *sink) emit(_ context.Context, ev ...event.Event) error {
	s.events = append(s.events, ev...)
	return nil
}

func fromLogs(t *testing.T) []event.Event {
	a := newTest(t)
	logTree(t, a)
	var s sink
	if err := a.Import(context.Background(), testEnv, time.Unix(0, 0), s.emit); err != nil {
		t.Fatal(err)
	}
	return s.events
}

func TestContract(t *testing.T) {
	t.Parallel()
	contracttest.Run(t, contracttest.Suite{
		New: func(t *testing.T) contracts.Adapter { return newTest(t) }, Env: testEnv, Hooks: hookFixture(t),
		Output: fixture(t, "stream.jsonl"), Spec: testSpec, Forbidden: []string{reasoning, fileContent}})
}

// index maps the IDs of events whose type has one of the prefixes to a description.
func index(ev []event.Event, prefixes ...string) map[uuid.UUID]string {
	out := map[uuid.UUID]string{}
	for _, e := range ev {
		for _, p := range prefixes {
			if strings.HasPrefix(string(e.Type), p) {
				out[e.EventID] = fmt.Sprintf("%s agent=%s call=%s", e.Type, e.External.Agent, e.External.ToolCall)
			}
		}
	}
	return out
}

func same(t *testing.T, an, bn string, a, b map[uuid.UUID]string) {
	t.Helper()
	for id, d := range a {
		if _, ok := b[id]; !ok {
			t.Errorf("only %s have %s", an, d)
		}
	}
	for id, d := range b {
		if _, ok := a[id]; !ok {
			t.Errorf("only %s have %s", bn, d)
		}
	}
}

// The same session through hooks, logs and the output stream gives the same IDs.
func TestChannelsAgree(t *testing.T) {
	t.Parallel()
	hooks, logs := fromHooks(t), fromLogs(t)
	stream, _ := fromStream(t)
	for _, e := range [][]event.Event{logs, stream} {
		b, _ := json.Marshal(e)
		if bytes.Contains(b, []byte(reasoning)) || bytes.Contains(b, []byte(fileContent)) {
			t.Error("reasoning or file content leaked")
		}
	}
	denied := event.ID(sid, "tool:toolu_denied:end")
	tools := []string{"tool.", "file."}
	h, l, s := index(hooks, tools...), index(logs, tools...), index(stream, tools...)
	if _, ok := h[denied]; ok {
		t.Error("the hooks cannot know the end of a denied call")
	}
	same(t, "logs", "streams", l, s)
	delete(l, denied)
	same(t, "hooks", "logs", h, l)
	if len(h) != 18 {
		t.Errorf("got %d tool and file events, want 18", len(h))
	}
	same(t, "hooks", "logs", index(hooks, "message."), index(logs, "message."))
	same(t, "hooks", "logs", index(hooks, "agent.started", "agent.completed", "session.started"), index(logs, "agent.started", "agent.completed", "session.started"))
	parent := event.ID(sid, "agent:"+testSub+":parent")
	for name, ev := range map[string][]event.Event{"hooks": hooks, "logs": logs, "stream": stream} {
		i := slices.IndexFunc(ev, func(e event.Event) bool { return e.EventID == parent })
		if i < 0 {
			t.Errorf("%s: no parent", name)
			continue
		}
		if e := ev[i]; *e.AgentID != event.AgentID(sid, testSub) || *e.ParentAgentID != event.AgentID(sid, "") {
			t.Errorf("%s: wrong parent", name)
		}
	}
}

func find[T any](t *testing.T, ev []event.Event, key string) (event.Event, T) {
	t.Helper()
	var p T
	id := event.ID(sid, key)
	for _, e := range ev {
		if e.EventID == id {
			if err := e.DecodePayload(&p); err != nil {
				t.Fatal(err)
			}
			return e, p
		}
	}
	t.Fatalf("no event with key %s", key)
	return event.Event{}, p
}

func TestHookDetails(t *testing.T) {
	t.Parallel()
	ev := fromHooks(t)
	e, tool := find[event.Tool](t, ev, "tool:toolu_fail:end")
	if e.Type != event.ToolFailed || tool.Status != event.StatusFailed || tool.Command == nil || tool.Command.ExitCode == nil || *tool.Command.ExitCode != 3 || *tool.DurationMS != 17 {
		t.Errorf("failed command: %s %+v", e.Type, tool)
	}
	_, tool = find[event.Tool](t, ev, "tool:toolu_ok:end")
	if tool.Kind != "command" || tool.Command.ExitCode != nil || tool.OutputExcerpt != "hi" {
		t.Errorf("the exit code of a successful command is not known: %+v", tool)
	}
	_, file := find[event.File](t, ev, "file:toolu_write:/home/dev/demo/b.txt")
	if file.Change != "created" || *file.Added != 2 || *file.Removed != 0 || !strings.Contains(file.Patch, "+one\n+two\n") {
		t.Errorf("created file: %+v", file)
	}
	_, file = find[event.File](t, ev, "file:toolu_edit:/home/dev/demo/a.txt")
	if file.Change != "modified" || *file.Added != 1 || *file.Removed != 1 || file.Patch != "@@ -1,1 +1,1 @@\n-hello\n+hello world\n" {
		t.Errorf("edited file: %+v", file)
	}
	_, tool = find[event.Tool](t, ev, "tool:toolu_write:start")
	if _, ok := tool.Input["content"]; ok || tool.Input["file_path"] == nil {
		t.Errorf("the input repeats the file content: %+v", tool.Input)
	}
	_, msg := find[event.Message](t, ev, "prompt:11111111-aaaa-4bbb-8ccc-000000000002")
	if !msg.Synthetic {
		t.Error("a task notification is not a message of the user")
	}
	_, msg = find[event.Message](t, ev, "prompt:11111111-aaaa-4bbb-8ccc-000000000001")
	if msg.Synthetic || msg.Text != "Build the demo feature" {
		t.Errorf("prompt: %+v", msg)
	}
	e, _ = find[event.Agent](t, ev, "agent:"+testSub+":end")
	if e.Type != event.AgentCompleted || e.External.Agent != testSub {
		t.Errorf("sub-agent end: %+v", e)
	}
	_, main := find[event.Agent](t, ev, "agent:main:start")
	if !main.IsMain {
		t.Error("the main agent is not marked")
	}
}

func hookCall(t *testing.T, a *Adapter, at time.Time, fields map[string]any) []event.Event {
	t.Helper()
	m := map[string]any{"session_id": testSession, "cwd": "/home/dev/demo", "permission_mode": "default"}
	for k, v := range fields {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	ev, err := a.NormalizeHook(context.Background(), testEnv, contracts.HookInput{ReceivedAt: at, Body: b})
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func types(ev []event.Event) (out []string) {
	for _, e := range ev {
		out = append(out, string(e.Type))
	}
	return out
}

func TestHookEvents(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name   string
		in     map[string]any
		want   []event.Type
		detail func(*testing.T, event.Event)
	}{
		{"resume", map[string]any{"hook_event_name": "SessionStart", "source": "resume"}, []event.Type{event.SessionUpdated, event.SessionStarted, event.AgentUpdated}, nil},
		{"compact", map[string]any{"hook_event_name": "SessionStart", "source": "compact"}, []event.Type{event.SessionUpdated}, nil},
		{"stop with a running sub-agent", map[string]any{"hook_event_name": "Stop", "last_assistant_message": "wait", "background_tasks": []any{map[string]any{"type": "subagent", "status": "running"}}},
			[]event.Type{event.SessionUpdated, event.MessageAssistant, event.SessionUpdated, event.AgentUpdated}, func(t *testing.T, e event.Event) {
				if !strings.Contains(string(e.Payload), event.StatusIdle) {
					t.Errorf("main agent: %s", e.Payload)
				}
			}},
		{"stop failure", map[string]any{"hook_event_name": "StopFailure", "error": "rate_limit", "error_details": "later"}, []event.Type{event.SessionUpdated, event.AgentFailed, event.SessionUpdated}, nil},
		{"denied", map[string]any{"hook_event_name": "PermissionDenied", "tool_name": "Bash", "tool_input": map[string]any{"command": "x"}, "tool_use_id": "t1", "reason": "no"},
			[]event.Type{event.SessionUpdated, event.ToolFailed}, func(t *testing.T, e event.Event) {
				if !strings.Contains(string(e.Payload), `"DENIED"`) {
					t.Errorf("%s", e.Payload)
				}
			}},
		{"interrupted", map[string]any{"hook_event_name": "PostToolUseFailure", "tool_name": "Bash", "tool_use_id": "t1", "is_interrupt": true, "error": "stopped"},
			[]event.Type{event.SessionUpdated, event.ToolFailed}, func(t *testing.T, e event.Event) {
				if !strings.Contains(string(e.Payload), `"CANCELLED"`) {
					t.Errorf("%s", e.Payload)
				}
			}},
		{"task", map[string]any{"hook_event_name": "TaskCreated", "task_id": "7", "task_subject": "Do it"}, []event.Type{event.SessionUpdated, event.TaskCreated}, func(t *testing.T, e event.Event) {
			var p event.Task
			_ = e.DecodePayload(&p)
			if *e.TaskID != event.ProviderTaskID(sid, "7") || e.External.Task != "7" || *p.ParentTaskID != event.SessionTaskID(sid) || p.Title != "Do it" {
				t.Errorf("task: %+v %+v", e, p)
			}
		}},
		{"task completed", map[string]any{"hook_event_name": "TaskCompleted", "task_id": "7"}, []event.Type{event.SessionUpdated, event.TaskCompleted}, nil},
		{"mcp", map[string]any{"hook_event_name": "PostToolUse", "tool_name": "mcp__x__y", "tool_use_id": "t1", "tool_response": []any{map[string]any{"type": "text", "text": "answer"}}},
			[]event.Type{event.SessionUpdated, event.ToolCompleted}, func(t *testing.T, e event.Event) {
				var p event.Tool
				_ = e.DecodePayload(&p)
				if p.Kind != "mcp" || p.OutputExcerpt != "answer" {
					t.Errorf("%+v", p)
				}
			}},
		{"unknown", map[string]any{"hook_event_name": "SomethingNew"}, []event.Type{event.SessionUpdated}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ev := hookCall(t, newTest(t), at, c.in)
			var want []string
			for _, w := range c.want {
				want = append(want, string(w))
			}
			if !slices.Equal(types(ev), want) {
				t.Fatalf("got %v, want %v", types(ev), want)
			}
			if c.detail != nil {
				c.detail(t, ev[len(ev)-1])
			}
		})
	}
}

func TestObservedApproval(t *testing.T) {
	t.Parallel()
	a := newTest(t)
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	input := map[string]any{"command": "sudo rm -rf /var/x"}
	ev := hookCall(t, a, at, map[string]any{"hook_event_name": "PermissionRequest", "tool_name": "Bash", "tool_input": input})
	i := slices.IndexFunc(ev, func(e event.Event) bool { return e.Type == event.ApprovalRequested })
	var req event.ApprovalRequest
	if err := ev[i].DecodePayload(&req); err != nil {
		t.Fatal(err)
	}
	if req.Decidable || req.ExpiresAt != nil || req.Risk.Level != "high" {
		t.Errorf("request: %+v", req)
	}
	// Another call of the same agent does not answer the request.
	other := hookCall(t, a, at.Add(time.Second), map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "t0", "tool_input": map[string]any{"command": "ls"}})
	if slices.Contains(types(other), string(event.ApprovalResolved)) {
		t.Error("resolved by another call")
	}
	ev = hookCall(t, a, at.Add(2*time.Second), map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "t1", "tool_input": input})
	if !slices.Equal(types(ev), []string{"approval.resolved", "session.updated", "tool.completed"}) {
		t.Fatalf("got %v", types(ev))
	}
	var res event.ApprovalResolution
	_ = ev[0].DecodePayload(&res)
	if res.ApprovalID != req.ApprovalID || res.Status != event.ApprovalExternal || ev[0].Basis != event.Inferred {
		t.Errorf("resolution: %+v", res)
	}
	// A denied call has no end event; the end of the batch answers it.
	hookCall(t, a, at.Add(3*time.Second), map[string]any{"hook_event_name": "PermissionRequest", "tool_name": "Bash", "tool_input": input})
	ev = hookCall(t, a, at.Add(4*time.Second), map[string]any{"hook_event_name": "PostToolBatch"})
	if !slices.Contains(types(ev), string(event.ApprovalResolved)) {
		t.Errorf("not resolved by the batch: %v", types(ev))
	}
}

func TestDecision(t *testing.T) {
	t.Parallel()
	a := newTest(t)
	if got := string(a.EncodeDecision(event.ApprovalApproved, "")); got != `{"hookSpecificOutput":{"decision":{"behavior":"allow"},"hookEventName":"PermissionRequest"}}` {
		t.Error(got)
	}
	if got := string(a.EncodeDecision(event.ApprovalRejected, "not now")); !strings.Contains(got, `"behavior":"deny"`) || !strings.Contains(got, "not now") {
		t.Error(got)
	}
}

func TestStream(t *testing.T) {
	t.Parallel()
	ev, o := fromStream(t)
	if !o.Reported || !o.Success || o.Interrupted || o.Result != "All done." || *o.EstimatedCostUSD != 0.25 {
		t.Errorf("outcome: %+v", o)
	}
	_, u := find[event.Usage](t, ev, "usage:run:"+testSpec.ExecutionID.String()+":1")
	if u.Scope != "run" || u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheCreationTokens != 0 || *u.EstimatedCostUSD != 0.25 {
		t.Errorf("run usage: %+v", u)
	}
	e, tool := find[event.Tool](t, ev, "tool:toolu_denied:end")
	if e.Type != event.ToolFailed || tool.Status != event.StatusDenied {
		t.Errorf("denied call: %+v", tool)
	}
}

func TestOutcome(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, line           string
		resume               bool
		success, interrupted bool
		cost                 float64 // -1: unknown
	}{
		{"interrupted", `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s","terminal_reason":"aborted_tools","total_cost_usd":1}`, false, false, true, 1},
		{"max turns", `{"type":"result","subtype":"error_max_turns","is_error":true,"session_id":"s"}`, false, false, false, -1},
		{"error with subtype success", `{"type":"result","subtype":"success","is_error":true,"result":"API error","session_id":"s"}`, false, false, false, -1},
		{"resumed without parts", `{"type":"result","subtype":"success","session_id":"s","total_cost_usd":3}`, true, true, false, -1},
		{"resumed with parts", `{"type":"result","subtype":"success","session_id":"s","total_cost_usd":3,"model_usage_since_last_result":{"m":{"costUSD":0.5}}}`, true, true, false, 0.5},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := &parser{c: newTest(t).convo(testEnv, event.SourceStream), spec: contracts.ExecSpec{Resume: c.resume}}
			if _, err := p.ParseLine(context.Background(), []byte(c.line)); err != nil {
				t.Fatal(err)
			}
			o := p.Outcome()
			if !o.Reported || o.Success != c.success || o.Interrupted != c.interrupted || (o.Error == "") != c.success {
				t.Errorf("%+v", o)
			}
			if (o.EstimatedCostUSD == nil) != (c.cost < 0) || o.EstimatedCostUSD != nil && *o.EstimatedCostUSD != c.cost {
				t.Errorf("cost: %v", o.EstimatedCostUSD)
			}
		})
	}
}

// Agents that are stopped while the main agent waits for them leave the work undone, although
// the provider reports success.
func TestStoppedWorkers(t *testing.T) {
	t.Parallel()
	const (
		start  = `{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"t1","description":"Part","task_type":"local_agent","session_id":"s"}`
		stop   = `{"type":"system","subtype":"task_notification","task_id":"a1","status":"stopped","session_id":"s"}`
		done   = `{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed","session_id":"s"}`
		other  = `{"type":"system","subtype":"task_notification","task_id":"shell","status":"stopped","session_id":"s"}`
		result = `{"type":"result","subtype":"success","result":"I wait","session_id":"s"}`
		main   = `{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"Go on"}]},"session_id":"s"}`
		sub    = `{"type":"assistant","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"Work"}]},"parent_tool_use_id":"t1","session_id":"s"}`
	)
	for _, c := range []struct {
		name    string
		lines   []string
		success bool
	}{
		{"stopped while the main agent waits", []string{start, result, sub, stop}, false},
		{"done while the main agent waits", []string{start, result, sub, done, main, result}, true},
		{"stopped by the main agent", []string{start, stop, result}, true},
		{"the main agent went on after it", []string{start, result, stop, main, result}, true},
		{"a background command", []string{start, done, result, other}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := &parser{c: newTest(t).convo(testEnv, event.SourceStream)}
			for _, l := range c.lines {
				if _, err := p.ParseLine(context.Background(), []byte(l)); err != nil {
					t.Fatal(err)
				}
			}
			if o := p.Outcome(); o.Success != c.success || o.Interrupted == c.success || (o.Error == "") != c.success {
				t.Errorf("%+v", o)
			}
		})
	}
}

func TestPrepare(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "x")
	t.Setenv("ANTHROPIC_API_KEY", "x")
	a := newTest(t)
	dir := t.TempDir()
	spec := testSpec
	spec.Model, spec.MaxTurns, spec.AllowedTools, spec.Worktree, spec.ApprovalTimeoutSec = "opus", 5, []string{"Read", "Bash(git log:*)"}, "wt-1", 60
	p, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Command: []string{"/opt/my tools/amc", "hook", ID, "--managed"}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--replay-user-messages", "--session-id", testSession, "--permission-mode", "manual",
		"--settings", filepath.Join(dir, "settings.json"), "--max-turns", "5", "--model", "opus", "--allowedTools", "Read,Bash(git log:*)", "--worktree", "wt-1"}
	if !slices.Equal(p.Args, want) {
		t.Errorf("args: %q", p.Args)
	}
	for _, kv := range p.Env {
		if strings.HasPrefix(kv, "ANTHROPIC") || strings.HasPrefix(kv, "CLAUDE") && !strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") && kv != waitForAgents+"=0" {
			t.Errorf("the environment has %s", kv)
		}
	}
	if !slices.Contains(p.Env, waitForAgents+"=0") {
		t.Error("a run does not wait for its background agents")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	var s struct {
		Hooks map[string][]hookGroup `json:"hooks"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if h := s.Hooks["PermissionRequest"][0].Hooks[0]; h.Timeout != 90 || h.Async || h.Command != "'/opt/my tools/amc' hook claude-code --managed" {
		t.Errorf("permission hook: %+v", h)
	}
	if h := s.Hooks["PreToolUse"][0].Hooks[0]; h.Timeout != hookTimeout {
		t.Errorf("hook: %+v", h)
	}
	spec.Resume, spec.PermissionMode = true, "bypassPermissions"
	if _, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: dir}); err == nil {
		t.Error("bypassPermissions was accepted")
	}
}

func TestStatusAndVersions(t *testing.T) {
	t.Parallel()
	a := newTest(t)
	if s := a.Status(context.Background()); !s.Installed || s.Version != "9.9.9" || s.LoggedIn != nil {
		t.Errorf("%+v", s)
	}
	a.cfg.ClaudePath = "/does/not/exist"
	if s := a.Status(context.Background()); s.Installed || s.Detail == "" {
		t.Errorf("%+v", s)
	}
	dir := t.TempDir()
	var paths []string
	for _, v := range []string{"2.1.9", "2.1.100", "2.1.30"} {
		p := filepath.Join(dir, v, "x", "claude")
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		_ = os.WriteFile(p, nil, 0o700)
		paths = append(paths, p)
	}
	if got := newest(paths); got != paths[1] {
		t.Error(got)
	}
}

func TestListing(t *testing.T) {
	t.Parallel()
	a := newTest(t)
	parse := func(s string) []listed {
		l, err := parseListing([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	at := time.Now()
	busy := parse(`[{"pid":5,"cwd":"/home/dev/demo","kind":"interactive","startedAt":1,"sessionId":"` + testSession + `","name":"demo","status":"busy"}]`)
	state, ev := a.compare(context.Background(), testEnv, map[string]listed{}, busy, at)
	if len(ev) != 2 || !strings.Contains(string(ev[1].Payload), `"ACTIVE"`) || ev[1].Source != event.SourceProcess {
		t.Fatalf("%v", types(ev))
	}
	if _, ev = a.compare(context.Background(), testEnv, state, busy, at.Add(time.Second)); len(ev) != 0 {
		t.Errorf("events without a change: %v", types(ev))
	}
	for _, c := range [][3]string{{"waiting", "permission prompt", event.SessionWaiting}, {"waiting", "input", event.SessionIdle}, {"idle", "", event.SessionIdle}, {"new", "", ""}} {
		if s, _ := (listed{Status: c[0], WaitingFor: c[1]}).state(); s != c[2] {
			t.Errorf("%v: %s", c, s)
		}
	}
	_, ev = a.compare(context.Background(), testEnv, state, nil, at.Add(time.Minute))
	if len(ev) != 1 || ev[0].Type != event.SessionEnded || ev[0].Basis != event.Inferred || !strings.Contains(string(ev[0].Payload), "process not listed") {
		t.Errorf("%v", ev)
	}
	if _, ok := a.LiveSessions(); ok {
		t.Error("live sessions without a listing")
	}
}
