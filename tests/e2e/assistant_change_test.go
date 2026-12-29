package e2e

import (
	"os"
	"strings"
	"testing"
	"time"
)

// workflow returns the stored workflow with this name, or nil.
func (s *stack) workflow(name string) map[string]any {
	s.t.Helper()
	for _, w := range s.call("GET", "/factory", nil)["workflows"].([]any) {
		if w := w.(map[string]any); w["name"] == name {
			return w
		}
	}
	return nil
}

// asked waits for the request of a conversation. It returns nil if the conversation ended without one.
func (s *stack) asked(id string, most time.Duration) map[string]any {
	s.t.Helper()
	for end := time.Now().Add(most); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if l := s.list("/approvals?status=PENDING&task_id=" + id); len(l) > 0 {
			return l[0].(map[string]any)
		}
		if x := execution(s.detail(id)); x["ended_at"] != nil {
			s.t.Logf("ended without a question: %v %v %v", x["status"], x["result"], x["error"])
			return nil
		}
	}
	s.t.Fatal("waited too long for a request")
	return nil
}

func (s *stack) decide(ask map[string]any, decision string) {
	s.t.Helper()
	s.call("POST", "/approvals/"+ask["id"].(string)+"/decision", map[string]any{"decision": decision})
}

func (s *stack) preview(ask map[string]any) map[string]any {
	s.t.Helper()
	return s.call("GET", "/approvals/"+ask["id"].(string)+"/change", nil)
}

// TestAssistantChangesWorkflow goes through the real programs: the simulated assistant calls a
// tool, its hook asks, a person answers, and amc mcp carries it out.
func TestAssistantChangesWorkflow(t *testing.T) {
	s := start(t, "mock")
	say := func(tool string, in map[string]any) string {
		t.Helper()
		return s.call("POST", "/assistant/conversations", map[string]any{"text": "call tool mission-control." + tool + " " + js(in)})["id"].(string)
	}
	ended := func(id string) string {
		t.Helper()
		var x map[string]any
		s.eventually("the end of the conversation", func() bool { x = execution(s.detail(id)); return x["ended_at"] != nil })
		out, _ := x["result"].(string)
		return out
	}
	read := func(name string) string { // needs no yes
		t.Helper()
		out := ended(say("get_workflow", map[string]any{"name": name}))
		_, v, ok := strings.Cut(out, `"version":"`)
		if !ok {
			t.Fatalf("get_workflow: %s", out)
		}
		v, _, _ = strings.Cut(v, `"`)
		return v
	}
	// do refuses a call first and looks that nothing changed, then allows the same call.
	do := func(tool string, in map[string]any, kind string) {
		t.Helper()
		before := js(s.call("GET", "/factory", nil))
		for _, decision := range []string{"reject", "approve"} {
			id := say(tool, in)
			ask := s.asked(id, time.Minute)
			if ask == nil {
				t.Fatalf("%s did not ask", tool)
			}
			if c := s.preview(ask); c["kind"] != kind || c["problem"] != nil || len(c["rows"].([]any)) == 0 {
				t.Errorf("%s: %s", tool, js(c))
			}
			if now := js(s.call("GET", "/factory", nil)); now != before {
				t.Fatalf("%s changed something before the answer", tool)
			}
			s.decide(ask, decision)
			out := ended(id)
			t.Logf("%s, %s: %.200s", tool, decision, out)
			if now := js(s.call("GET", "/factory", nil)); (now != before) != (decision == "approve") {
				t.Fatalf("%s after %s: %s", tool, decision, now)
			}
		}
	}

	do("create_workflow", map[string]any{"name": "Release", "stages": []any{map[string]any{"key": "plan", "name": "Plan", "role": "architect", "instructions": "Say what goes out"}, map[string]any{"key": "build", "name": "Build", "role": "implementer"}}}, "create")
	w := s.workflow("Release")
	do("update_workflow", map[string]any{"workflow_id": w["id"], "version": read("Release"), "changes": []any{map[string]any{"op": "update", "key": "build", "model": "@strong", "gate": true}}}, "update")
	now := s.workflow("Release")["stages"].([]any)
	if a, b := now[0], now[1].(map[string]any); js(a) != js(w["stages"].([]any)[0]) || b["model"] != "@strong" || b["gate"] != true || b["role"] != "implementer" {
		t.Errorf("stages: %s", js(now))
	}
	old := map[string]any{"workflow_id": w["id"], "version": read("Release")}
	do("delete_workflow", old, "delete")
	if s.workflow("Release") != nil {
		t.Error("it is still there")
	}
}

// TestClaudeAssistantChangesWorkflow lets a person do the same by chat, in Vietnamese, with the
// real Claude Code: AMC_TEST_CLAUDE=1 go test -run ClaudeAssistantChangesWorkflow -v ./tests/e2e
func TestClaudeAssistantChangesWorkflow(t *testing.T) {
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
	const name = "Phát hành thử"
	// say sends a message, answers the one question that it must lead to, and waits for the end.
	id := ""
	say := func(text, tool, decision string) map[string]any {
		t.Helper()
		begin, before := time.Now(), js(s.call("GET", "/factory", nil))
		if id == "" {
			id = s.call("POST", "/assistant/conversations", map[string]any{"text": text})["id"].(string)
		} else {
			runs := len(s.detail(id)["executions"].([]any))
			s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": text})
			s.eventually("the next run", func() bool { return len(s.detail(id)["executions"].([]any)) > runs })
		}
		ask := s.asked(id, 3*time.Minute)
		if ask == nil {
			t.Fatalf("%q led to no question", text)
		}
		t.Logf("%q: asked after %s: %v %s", text, time.Since(begin).Round(time.Second), ask["tool_name"], js(ask["input"]))
		c := s.preview(ask)
		t.Logf("preview: %s", js(c))
		if !strings.HasSuffix(ask["tool_name"].(string), tool) || c["problem"] != nil {
			t.Fatalf("not the expected request")
		}
		if js(s.call("GET", "/factory", nil)) != before {
			t.Fatal("changed before the answer")
		}
		s.decide(ask, decision)
		if again := s.asked(id, 3*time.Minute); again != nil {
			t.Fatalf("asked again after %s: %v %s", decision, again["tool_name"], js(again["input"]))
		}
		if now := js(s.call("GET", "/factory", nil)); (now != before) != (decision == "approve") {
			t.Fatalf("after %s: %s", decision, now)
		}
		return c
	}
	say("Tạo quy trình tên \""+name+"\" gồm 2 bước: bước 1 key plan tên \"Lập kế hoạch\" vai trò architect, bước 2 key build tên \"Thực hiện\" vai trò implementer. Mô tả: Thử nghiệm.", "create_workflow", "approve")
	w := s.workflow(name)
	if w == nil || len(w["stages"].([]any)) != 2 {
		t.Fatalf("created: %s", js(w))
	}
	say("Đổi bước \"Thực hiện\" của quy trình đó: cần người duyệt kết quả.", "update_workflow", "approve")
	now := s.workflow(name)
	a, b := now["stages"].([]any)[0], now["stages"].([]any)[1].(map[string]any)
	if b["gate"] != true || b["role"] != "implementer" || js(a) != js(w["stages"].([]any)[0]) || now["description"] != w["description"] {
		t.Errorf("changed: %s\nfrom %s", js(now), js(w))
	}
	say("Xoá quy trình \""+name+"\".", "delete_workflow", "reject")
	if s.workflow(name) == nil {
		t.Fatal("deleted after a no")
	}
	say("Tôi đổi ý rồi, xoá quy trình \""+name+"\" đi.", "delete_workflow", "approve")
	if s.workflow(name) != nil {
		t.Error("it is still there")
	}
	for _, x := range s.detail(id)["executions"].([]any) {
		t.Logf("assistant: %v %v", x.(map[string]any)["status"], x.(map[string]any)["result"])
	}
}
