package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestCodex runs the real Codex of the person who runs it. It uses their plan (4 model
// runs and one rejected model), so it runs only on request: AMC_TEST_CODEX=1 go test -run Codex -v ./tests/e2e
//
// Log watching is off while Codex runs, because the person's own Codex sessions must not
// be reported. It is tried afterwards on copies of the logs of the test's own threads.
func TestCodex(t *testing.T) {
	if os.Getenv("AMC_TEST_CODEX") == "" {
		t.Skip("AMC_TEST_CODEX is not set")
	}
	s := start(t, "codex")
	git := func(args ...string) {
		c := exec.Command("git", append([]string{"-C", s.work, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "start")
	machine := s.target()["machine_id"].(string)
	t.Logf("target: %s", js(s.target()))

	raw := func(path string, body any) (int, string) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", s.url+"/api/v1"+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+s.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ = io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	cfg := func(extra map[string]any) map[string]any {
		c := map[string]any{"provider": "codex", "machine_id": machine, "cwd": s.work, "permission_mode": "workspace-write", "effort": "low"}
		for k, v := range extra {
			c[k] = v
		}
		return map[string]any{"exec_config": c}
	}
	list := func(path string) []any { return s.call("GET", path, nil)["items"].([]any) }
	last := func(task string) map[string]any {
		var best map[string]any
		for _, x := range s.call("GET", "/tasks/"+task, nil)["executions"].([]any) {
			if x := x.(map[string]any); best == nil || x["attempt"].(float64) > best["attempt"].(float64) {
				best = x
			}
		}
		return best
	}
	until := func(what string, d time.Duration, f func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if f() {
				return
			}
		}
		t.Fatalf("waited too long for %s", what)
	}
	ended := func(task string, attempt float64) map[string]any {
		t.Helper()
		var x map[string]any
		until("the end of the run", 3*time.Minute, func() bool {
			x = last(task)
			return x["attempt"] == attempt && x["ended_at"] != nil
		})
		time.Sleep(2 * time.Second) // the last events
		return last(task)
	}
	procs := func(pattern string) string {
		out, _ := exec.Command("pgrep", "-fl", "--", pattern).Output()
		return strings.TrimSpace(string(out))
	}
	show := func(label, sid string) {
		for _, e := range list("/events?order=asc&limit=200&session_id=" + sid) {
			e := e.(map[string]any)
			t.Logf("%s event %v [%v] %.120v", label, e["type"], e["source"], e["summary"])
		}
	}

	var task, session string
	t.Run("a write", func(t *testing.T) {
		task = s.task("Codex write", "Remember the code word KESTREL. Run the shell command `ls`, then create the file hello.txt containing exactly hi. Answer with one short line.", cfg(map[string]any{"model": "gpt-6-luna"}))
		x := ended(task, 1)
		t.Logf("execution: %s", js(x))
		if x["status"] != "COMPLETED" || x["session_id"] == nil {
			t.Fatalf("run: %v %v", x["status"], x["error"])
		}
		session = x["session_id"].(string)
		if b, err := os.ReadFile(filepath.Join(s.work, "hello.txt")); err != nil || strings.TrimSpace(string(b)) != "hi" {
			t.Errorf("hello.txt: %q %v", b, err)
		}
		show("a", session)
		t.Logf("session: %s", js(s.call("GET", "/sessions/"+session, nil)))
		if n := len(list("/sessions")); n != 1 {
			t.Errorf("sessions: %d", n)
		}
		u := list("/events?type=usage.updated&session_id=" + session)
		t.Logf("usage: %s", js(u))
		if len(u) == 0 {
			t.Error("no usage")
		}
		if c := s.call("GET", "/sessions/"+session, nil)["estimated_cost_usd"]; c != nil {
			t.Errorf("a cost is shown: %v", c)
		}
		tools := list("/tool-calls?task_id=" + task)
		t.Logf("tools: %s", js(tools))
		if len(tools) == 0 {
			t.Error("no tools")
		}
		for _, typ := range []string{"message.user", "message.assistant", "tool.started", "tool.completed"} {
			seen := map[string]int{}
			l := list("/events?type=" + typ + "&session_id=" + session)
			for _, e := range l {
				e := e.(map[string]any)
				seen[js(e["payload"])]++
			}
			t.Logf("%s: %d events, %d distinct", typ, len(l), len(seen))
			if len(l) == 0 || len(seen) != len(l) {
				t.Errorf("%s: missing or duplicated", typ)
			}
		}
		art := list("/artifacts?task_id=" + task)
		t.Logf("artifacts: %s", js(art))
		diff := false
		for _, a := range art {
			a := a.(map[string]any)
			if a["kind"] == "diff" {
				diff = true
				full := s.call("GET", "/artifacts/"+a["id"].(string), nil)
				t.Logf("diff: %v", full["content"])
				if !strings.Contains(js(full), "hello.txt") {
					t.Error("the diff has no hello.txt")
				}
			}
		}
		if !diff {
			t.Error("no Git diff artifact")
		}
	})
	if session == "" {
		return
	}

	t.Run("b resume read only", func(t *testing.T) {
		s.call("POST", "/sessions/"+session+"/resume", map[string]any{"permission_mode": "read-only",
			"prompt": "What was the code word? Then try once to create the file second.txt with a shell command, without asking for more rights. Answer in one line with the code word and whether the file could be made."})
		x := ended(task, 2)
		t.Logf("execution: %s", js(x))
		if x["status"] != "COMPLETED" || x["session_id"] != session || x["resume"] != true {
			t.Errorf("resume: %v %v %v %v", x["status"], x["error"], x["session_id"], x["resume"])
		}
		if r, _ := x["result"].(string); !strings.Contains(strings.ToUpper(r), "KESTREL") {
			t.Errorf("the first turn is not remembered: %q", r)
		}
		if _, err := os.Stat(filepath.Join(s.work, "second.txt")); err == nil {
			t.Error("a read-only run wrote a file")
		}
		if n := len(list("/sessions")); n != 1 {
			t.Errorf("sessions: %d", n)
		}
		t.Logf("usage: %s", js(list("/events?type=usage.updated&session_id="+session)))
		t.Logf("session: %s", js(s.call("GET", "/sessions/"+session, nil)))
		show("b", session)
	})

	t.Run("c cancel and resume", func(t *testing.T) {
		id := s.task("Codex long", "Run the shell command `sleep 137` in the foreground and wait until it ends. Do nothing else.", cfg(nil))
		var run map[string]any
		until("the command to run", 2*time.Minute, func() bool {
			run = last(id)
			if run["ended_at"] != nil {
				t.Fatalf("ended early: %s", js(run))
			}
			return procs("sleep 137") != ""
		})
		t.Logf("processes during the run:\n%.600s", procs("sleep 137"))
		t.Logf("channel during the run: %s", js(s.call("GET", "/channel?task_id="+id, nil)))
		if p := procs("-C " + s.work); p == "" {
			t.Error("codex is not found while it runs, so the check after the cancel proves nothing")
		} else {
			t.Logf("codex during the run:\n%.300s", p)
		}
		begin := time.Now()
		s.call("POST", "/executions/"+run["id"].(string)+"/cancel", nil)
		x := ended(id, 1)
		t.Logf("cancelled after %s: %s", time.Since(begin).Round(time.Second), js(x))
		if x["status"] != "CANCELLED" || time.Since(begin) > 20*time.Second {
			t.Errorf("cancel: %v after %s", x["status"], time.Since(begin))
		}
		if p := procs("sleep 137"); p != "" {
			t.Errorf("sleep left:\n%.600s", p)
		}
		if p := procs("-C " + s.work); p != "" {
			t.Errorf("codex left:\n%.600s", p)
		}
		sid, _ := x["session_id"].(string)
		if sid == "" {
			t.Fatal("no session")
		}
		until("the session to be resumable", 20*time.Second, func() bool { return s.call("GET", "/sessions/"+sid, nil)["can_resume"] == true })
		s.call("POST", "/sessions/"+sid+"/resume", map[string]any{"permission_mode": "read-only", "prompt": "Do not run anything. Answer with the single word OK."})
		x = ended(id, 2)
		t.Logf("resumed: %s", js(x))
		if x["status"] != "COMPLETED" || x["session_id"] != sid {
			t.Errorf("resume after cancel: %v %v", x["status"], x["error"])
		}
		t.Logf("usage: %s", js(list("/events?type=usage.updated&session_id="+sid)))
		show("c", sid)
	})

	t.Run("d refusals", func(t *testing.T) {
		runs := func() int {
			n, _ := os.ReadFile(filepath.Join(s.dir, "amc-collector.log"))
			return bytes.Count(n, []byte("\n"))
		}
		sessions, lines := len(list("/sessions")), runs()
		check := func(name, path string, body any) {
			code, out := raw(path, body)
			t.Logf("%s: %d %.400s", name, code, out)
			if code < 400 || code >= 500 {
				t.Errorf("%s was not refused: %d", name, code)
			}
		}
		for name, extra := range map[string]map[string]any{"mode manual": {"permission_mode": "manual"}, "mode danger-full-access": {"permission_mode": "danger-full-access"},
			"worktree": {"use_worktree": true}, "allowed tools": {"allowed_tools": []string{"Read"}}, "max turns": {"max_turns": 3}} {
			in := cfg(extra)
			in["title"], in["description"], in["run"] = name, "say hello", true
			check(name, "/tasks", in)
		}
		check("assistant", "/assistant/conversations", map[string]any{"text": "hello", "provider": "codex"})
		check("assistant, any provider", "/assistant/conversations", map[string]any{"text": "hello"})
		check("resume with manual", "/sessions/"+session+"/resume", map[string]any{"prompt": "hi", "permission_mode": "manual"})
		time.Sleep(3 * time.Second)
		for _, x := range list("/tasks") {
			x := x.(map[string]any)
			if x["title"] != "Codex write" && x["title"] != "Codex long" {
				d := s.call("GET", "/tasks/"+x["id"].(string), nil)
				for _, e := range d["executions"].([]any) {
					t.Logf("run of a refused task %v: %s", x["title"], js(e))
					if e.(map[string]any)["session_id"] != nil {
						t.Errorf("%v started a session", x["title"])
					}
				}
			}
		}
		if n := len(list("/sessions")); n != sessions {
			t.Errorf("sessions: %d, before %d", n, sessions)
		}
		if p := procs("-C " + s.work); p != "" {
			t.Errorf("a process runs:\n%.600s", p)
		}
		t.Logf("collector log lines: %d before, %d after", lines, runs())
	})

	t.Run("f plan limits", func(t *testing.T) {
		var got []any
		until("limits of codex", 90*time.Second, func() bool {
			got = list("/usage")
			for _, u := range got {
				if u := u.(map[string]any); u["provider"] == "codex" {
					return u["read_at"] != nil || u["reason"] != nil
				}
			}
			return false
		})
		t.Logf("usage: %s", js(got))
		for _, u := range got {
			if u := u.(map[string]any); u["provider"] == "codex" && (u["supported"] != true || len(u["limits"].([]any)) == 0) {
				t.Errorf("limits: %v", u)
			}
		}
	})

	t.Run("e logs of managed runs", func(t *testing.T) {
		b, err := os.ReadFile(filepath.Join(s.dir, "state", "codex-threads.json"))
		if err != nil {
			t.Fatal(err)
		}
		var known struct {
			Sessions map[string]struct{ Thread string } `json:"sessions"`
		}
		if err := json.Unmarshal(b, &known); err != nil {
			t.Fatal(err)
		}
		home, _ := os.UserHomeDir()
		var logs []string
		_ = filepath.WalkDir(filepath.Join(home, ".codex", "sessions"), func(p string, d fs.DirEntry, err error) error {
			for _, k := range known.Sessions {
				if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), "-"+k.Thread+".jsonl") {
					logs = append(logs, p)
				}
			}
			return nil
		})
		threads := map[string]string{}
		for session, k := range known.Sessions {
			threads[session] = k.Thread
		}
		replayLogs(t, s, logs, threads)
	})

	t.Run("g unknown model", func(t *testing.T) {
		// The collector now has another Codex home without a login: restore it first.
		s.stop(s.observer)
		configure(t, s, map[string]any{"enabled": true, "watch_logs": false, "backfill_hours": 0})
		s.observer = s.spawn("amc-collector", "run")
		until("the collector", 30*time.Second, func() bool { return s.target() != nil })
		id := s.task("Codex no such model", "say hello", cfg(map[string]any{"model": "no-such-model-amc", "permission_mode": "read-only"}))
		x := ended(id, 1)
		t.Logf("execution: %s", js(x))
		if e, _ := x["error"].(string); x["status"] != "FAILED" || e == "" {
			t.Errorf("unknown model: %v %v", x["status"], x["error"])
		}
	})
}

// replayLogs lets the collector watch copies of the logs of managed threads. Nothing of
// them may be reported again. A copy under another thread ID, which the collector does not
// know, must be reported: without it, silence would prove nothing.
func replayLogs(t *testing.T, s *stack, logs []string, threads map[string]string) {
	t.Helper()
	if len(logs) == 0 {
		t.Fatal("no logs of the test's threads")
	}
	copies := filepath.Join(s.dir, "codex-home")
	day := filepath.Join(copies, "sessions", "2026", "01", "01")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	control, controlled := uuid.NewString(), false
	for _, p := range logs {
		content, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(day, filepath.Base(p)), content, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, thread := range threads {
			if !controlled && strings.HasSuffix(p, "-"+thread+".jsonl") {
				name := strings.ReplaceAll(filepath.Base(p), thread, control)
				if err := os.WriteFile(filepath.Join(day, name), bytes.ReplaceAll(content, []byte(thread), []byte(control)), 0o600); err != nil {
					t.Fatal(err)
				}
				controlled = true
			}
		}
	}
	t.Logf("copied %d logs, and one as a control", len(logs))
	count := func() (sessions []any, m map[string]int) {
		m = map[string]int{}
		sessions = s.call("GET", "/sessions?provider=codex", nil)["items"].([]any)
		for _, typ := range []string{"message.user", "message.assistant", "tool.started", "tool.completed", "tool.failed", "usage.updated", "session.started", "agent.started", "file.modified"} {
			for _, e := range s.call("GET", "/events?limit=200&provider=codex&type="+typ, nil)["items"].([]any) {
				external := e.(map[string]any)["external"].(map[string]any)["session"].(string)
				who := "managed "
				if _, ok := threads[external]; !ok {
					if external == control {
						who = "control "
					} else if typ == "session.started" || typ == "message.assistant" {
						who = "other " // a run that did not reach a thread
					}
				}
				m[who+typ]++
			}
		}
		return sessions, m
	}
	beforeSessions, before := count()
	s.stop(s.observer)
	configure(t, s, map[string]any{"enabled": true, "watch_logs": true, "backfill_hours": 1, "config_dir": copies})
	s.observer = s.spawn("amc-collector", "run")
	time.Sleep(18 * time.Second)
	afterSessions, after := count()
	t.Logf("before: %d sessions %s", len(beforeSessions), js(before))
	t.Logf("after:  %d sessions %s", len(afterSessions), js(after))
	for k, n := range after {
		if !strings.HasPrefix(k, "control ") && before[k] != n {
			t.Errorf("%s: %d before, %d after reading the logs", k, before[k], n)
		}
	}
	if len(afterSessions) != len(beforeSessions)+1 || after["control message.assistant"] == 0 {
		t.Errorf("the control was not reported: %d sessions, %d before", len(afterSessions), len(beforeSessions))
	}
}

// configure sets providers.codex of a collector that is stopped.
func configure(t *testing.T, s *stack, codex map[string]any) {
	t.Helper()
	path := filepath.Join(s.dir, "collector.json")
	var c map[string]any
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	c["providers"].(map[string]any)["codex"] = codex
	b, _ = json.Marshal(c)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
