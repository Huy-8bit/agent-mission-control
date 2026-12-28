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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector"
	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/event"
	"missioncontrol/providers/claudecode"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

// The test binary is also the amc program: hooks and the scripted agent start it.
const asProgram = "MC_TEST_AS_PROGRAM"

func TestMain(m *testing.M) {
	if os.Getenv(asProgram) == "1" {
		main()
	}
	os.Setenv(asProgram, "1")
	// Programs built with -race sleep a second at exit, longer than the grace periods here.
	os.Setenv("GORACE", "atexit_sleep_ms=0")
	for _, k := range []string{ipc.EnvStateDir, ipc.EnvSocket, ipc.EnvExecutionID, ipc.EnvTaskID, ipc.EnvApprovals, ipc.EnvConfig} {
		os.Unsetenv(k)
	}
	os.Exit(m.Run())
}

func self(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// amc runs the program with its own state directory.
func amc(t *testing.T, state string, stdin io.Reader, env []string, args ...string) (stdout string, code int, took time.Duration) {
	t.Helper()
	cmd := exec.Command(self(t), args...)
	cmd.Env = append(append(os.Environ(), ipc.EnvStateDir+"="+state), env...)
	cmd.Stdin = stdin
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	began := time.Now()
	err := cmd.Run()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		t.Fatal(err)
	}
	return out.String() + errOut.String(), cmd.ProcessState.ExitCode(), time.Since(began)
}

func inbox(t *testing.T, state string) []ipc.Message {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(ipc.InboxDir(state), "*.json"))
	var out []ipc.Message
	for _, f := range files {
		if st, _ := os.Stat(f); st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", st.Mode())
		}
		b, _ := os.ReadFile(f)
		var m ipc.Message
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

const promptHook = `{"hook_event_name":"UserPromptSubmit","session_id":"s1","cwd":"/home/dev/demo","prompt_id":"p1","prompt":"hello"}`

func TestHookWithoutCollector(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	out, code, _ := amc(t, state, strings.NewReader(promptHook), nil, "hook", "claude-code")
	if out != "" || code != 0 {
		t.Errorf("exit %d, output %q", code, out)
	}
	got := inbox(t, state)
	if len(got) != 1 || got[0].Provider != "claude-code" || string(got[0].Hook.Body) != promptHook || time.Since(got[0].Hook.ReceivedAt) > time.Minute {
		t.Fatalf("%+v", got)
	}
	quiet := func(name, state string, in io.Reader, env []string, args ...string) {
		t.Helper()
		out, code, took := amc(t, state, in, env, args...)
		if out != "" || code != 0 || took > 5*time.Second {
			t.Errorf("%s: exit %d after %v, output %q", name, code, took, out)
		}
	}
	quiet("broken input", state, strings.NewReader("{"), nil, "hook", "claude-code")
	quiet("no provider", state, strings.NewReader(promptHook), nil, "hook")
	quiet("too large", state, io.MultiReader(strings.NewReader(`"`), io.LimitReader(endless{}, 6<<20)), nil, "hook", "claude-code")
	run := []string{ipc.EnvExecutionID + "=" + uuid.NewString(), ipc.EnvApprovals + "=1"}
	quiet("the user's own hook in a managed run", state, strings.NewReader(promptHook), run, "hook", "claude-code")
	pr, pw := io.Pipe() // stdin that never ends
	go func() { time.Sleep(3 * time.Second); pw.Close() }()
	quiet("stdin stays open", state, pr, nil, "hook", "claude-code")
	if n := len(inbox(t, state)); n != 1 {
		t.Errorf("%d messages in the inbox, want 1", n)
	}
	missing := filepath.Join(state, "never", "set-up")
	quiet("never set up", missing, strings.NewReader(promptHook), nil, "hook", "claude-code")
	if _, err := os.Stat(missing); err == nil {
		t.Error("the hook created a state directory")
	}
	quiet("approval without a collector", state, strings.NewReader(`{"hook_event_name":"PermissionRequest","session_id":"s1"}`), run, "hook", "claude-code", "--managed")
	if n := len(inbox(t, state)); n != 2 {
		t.Errorf("%d messages in the inbox, want 2", n)
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestEmitAndIntegrate(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	if out, code, _ := amc(t, state, nil, nil, "emit", "--provider", "my-agent", "--type", "message.user", "--session", "s", "--payload", `{"text":"x"}`); code != 0 {
		t.Error(out)
	}
	if out, code, _ := amc(t, state, strings.NewReader("{\"type\":\"session.started\",\"session\":\"s\"}\n\n{\"type\":\"session.ended\",\"session\":\"s\"}\n"), nil, "emit", "--provider", "my-agent"); code != 0 {
		t.Error(out)
	}
	if got := inbox(t, state); len(got) != 2 || len(got[0].Custom)+len(got[1].Custom) != 3 {
		t.Errorf("%+v", got)
	}
	for _, args := range [][]string{{"--provider", "claude-code", "--type", "x"}, {"--provider", "codex", "--type", "x"}, {"--type", "x"}, {"--provider", "a", "--type", "x", "--payload", "{"}} {
		if _, code, _ := amc(t, state, strings.NewReader(""), nil, append([]string{"emit"}, args...)...); code == 0 {
			t.Errorf("%v was accepted", args)
		}
	}
	file := filepath.Join(state, "settings.json")
	if out, code, _ := amc(t, state, nil, nil, "integrate", "claude-code", "--amc", "/opt/amc"); code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, "/opt/amc hook claude-code") {
		t.Error(out)
	}
	if out, code, _ := amc(t, state, nil, nil, "integrate", "claude-code", "--write", "--amc", "/opt/amc"); code == 0 || !strings.Contains(out, "--settings-file") {
		t.Errorf("a file must be named: %s", out)
	}
	if out, code, _ := amc(t, state, nil, nil, "integrate", "claude-code", "--write", "--settings-file", file, "--amc", "/opt/amc"); code != 0 {
		t.Error(out)
	}
	if b, _ := os.ReadFile(file); !bytes.Contains(b, []byte("PermissionRequest")) {
		t.Errorf("%s", b)
	}
}

type world struct {
	t       *testing.T
	srv     *collectortest.Server
	state   string
	root    string
	cfg     collector.Config
	stop    func()
	claude  *claudecode.Adapter
	session string
}

// newWorld starts a collector with the mock provider that may run tasks in root.
func newWorld(t *testing.T) *world {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, srv: collectortest.New(t), state: t.TempDir(), root: root}
	w.cfg = collector.DefaultConfig()
	w.cfg.ServerURL, w.cfg.Token, w.cfg.AMCPath = w.srv.URL, collectortest.Token, self(t)
	w.cfg.Execution = collector.Execution{Enabled: true, AllowedRoots: []string{root}, MaxConcurrent: 2}
	raw, _ := json.Marshal(claudecode.Config{ClaudePath: "/does/not/exist", ConfigDir: t.TempDir(), WatchLogs: new(bool), PollListing: new(bool)})
	if w.claude, err = claudecode.New(raw); err != nil {
		t.Fatal(err)
	}
	w.start()
	return w
}

func (w *world) start() {
	w.t.Helper()
	m, err := mock.New(json.RawMessage(`{"enabled":true,"silent":true}`))
	if err != nil {
		w.t.Fatal(err)
	}
	d, err := collector.New(collector.Options{Config: w.cfg, StateDir: w.state, Adapters: []contracts.Adapter{m, w.claude},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), InboxPoll: 50 * time.Millisecond,
		GraceInterrupt: 300 * time.Millisecond, GraceTerminate: 200 * time.Millisecond, CommandWait: time.Second})
	if err != nil {
		w.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := d.Run(ctx); err != nil {
			w.t.Error(err)
		}
	}()
	w.stop = func() { cancel(); <-done }
	w.t.Cleanup(func() { w.stop() })
}

func (w *world) spec(prompt string) contracts.ExecSpec {
	return contracts.ExecSpec{ExecutionID: uuid.New(), TaskID: uuid.New(), Provider: mock.ID, Prompt: prompt, Cwd: w.root,
		PermissionMode: "manual", ExternalSessionID: uuid.NewString(), ApprovalTimeoutSec: 30}
}

func (w *world) run(spec contracts.ExecSpec) {
	w.t.Helper()
	if a := w.srv.WaitAck(w.t, w.srv.Run(spec)); !a.Accepted {
		w.t.Fatal(a.Reason)
	}
}

func (w *world) waitTool(spec contracts.ExecSpec) {
	w.t.Helper()
	w.srv.WaitEvent(w.t, "tool call", func(e event.Event) bool {
		return e.Type == event.ToolStarted && e.ExecutionID != nil && *e.ExecutionID == spec.ExecutionID
	})
}

func gitRepo(t *testing.T, dir string) {
	t.Helper()
	_ = os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("old\n"), 0o600)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
}

func TestRunSucceedsWithArtifacts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	gitRepo(t, w.root)
	spec := w.spec("please write a file")
	w.run(spec)
	end := w.srv.WaitEnd(t, spec.ExecutionID)
	if end.Status != event.StatusCompleted || end.ProviderOutcome != "success" || end.ExitCode == nil || *end.ExitCode != 0 || end.Result == "" || end.EstimatedCostUSD == nil {
		t.Errorf("%+v", end)
	}
	kinds := map[string]event.Artifact{}
	running := false
	for _, e := range w.srv.Events() {
		if e.SessionID == nil || *e.SessionID != event.SessionID(mock.ID, w.cfg.MachineID, spec.ExternalSessionID) {
			t.Errorf("%s of another session", e.Type)
		}
		if e.ExecutionID == nil || *e.ExecutionID != spec.ExecutionID || e.TaskID == nil || *e.TaskID != spec.TaskID || !e.Simulated {
			t.Errorf("%s has no run, task or simulated flag", e.Type)
		}
		switch e.Type {
		case event.ArtifactCreated:
			var a event.Artifact
			_ = e.DecodePayload(&a)
			kinds[a.Kind] = a
		case event.ExecutionUpdated:
			var p event.Execution
			_ = e.DecodePayload(&p)
			running = running || p.Status == event.StatusRunning && p.Cwd == w.root && e.Basis == event.Measured
		}
	}
	if !running {
		t.Error("the start was not reported")
	}
	if a := kinds["diff"]; !strings.Contains(a.Content, "+Written by the mock provider.") || !strings.Contains(a.Content, "mock-output.txt") {
		t.Errorf("diff: %+v", a)
	}
	if kinds["summary"].Content != end.Result {
		t.Errorf("summary: %+v", kinds["summary"])
	}
	// Continue the same session.
	again := w.spec("continue")
	again.ExternalSessionID, again.Resume = spec.ExternalSessionID, true
	w.run(again)
	if end = w.srv.WaitEnd(t, again.ExecutionID); end.Status != event.StatusCompleted {
		t.Errorf("%+v", end)
	}
	// The same command again must not start a second process.
	if a := w.srv.WaitAck(t, w.srv.Run(spec)); !a.Accepted {
		t.Error(a.Reason)
	}
	if left, _ := os.ReadDir(filepath.Join(w.state, "runs")); len(left) != 0 {
		t.Errorf("files are left: %v", left)
	}
}

func TestLiveMessages(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	spec := w.spec("sleep 5")
	spec.Attachments = []contracts.Attachment{w.srv.File("../notes one.txt", "twelve bytes")}
	w.run(spec)
	w.srv.WaitEvent(t, "a tool call", func(e event.Event) bool { return e.Type == event.ToolStarted })
	m := contracts.Message{ID: uuid.New(), Text: "use tabs", Attachments: []contracts.Attachment{w.srv.File("b.txt", "bb")}}
	if a := w.srv.WaitAck(t, w.srv.Message(spec.ExecutionID, m)); !a.Accepted {
		t.Fatal(a.Reason)
	}
	if a := w.srv.WaitAck(t, w.srv.Message(spec.ExecutionID, m)); !a.Accepted {
		t.Error("the same message again must be accepted and not sent twice")
	}
	bad := contracts.Message{ID: uuid.New(), Text: "x", Attachments: []contracts.Attachment{{ID: uuid.New(), Name: "gone", SHA256: strings.Repeat("0", 64)}}}
	if a := w.srv.WaitAck(t, w.srv.Message(spec.ExecutionID, bad)); a.Accepted {
		t.Error("a message without its file was accepted")
	}
	end := w.srv.WaitEnd(t, spec.ExecutionID)
	if end.Status != event.StatusCompleted || !strings.HasSuffix(end.Result, "It also got: use tabs") {
		t.Fatalf("%+v", end)
	}
	var states, said []string
	for _, e := range w.srv.Events() {
		switch e.Type {
		case event.DeliveryUpdated:
			var d event.Delivery
			if err := e.DecodePayload(&d); err != nil {
				t.Fatal(err)
			}
			of := "prompt"
			if d.MessageID != nil {
				of = "message"
			}
			for _, f := range d.Files {
				of += " " + f.Mechanism
			}
			states = append(states, of+" "+d.Status)
		case event.MessageAssistant:
			said = append(said, e.Summary)
		}
	}
	want := []string{"prompt file_reference DELIVERED", "prompt ACKNOWLEDGED", "message file_reference DELIVERED", "message ACKNOWLEDGED"}
	slices.Sort(states)
	slices.Sort(want)
	if !slices.Equal(states, want) {
		t.Errorf("deliveries: %q", states)
	}
	if all := strings.Join(said, "\n"); !strings.Contains(all, "notes one.txt, 12 bytes") || !strings.Contains(all, "b.txt, 2 bytes") {
		t.Errorf("the agent did not read the files: %s", all)
	}
	if a := w.srv.WaitAck(t, w.srv.Message(spec.ExecutionID, contracts.Message{ID: uuid.New(), Text: "late"})); a.Accepted {
		t.Error("a message to a finished run was accepted")
	}
}

func TestRunFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	spec := w.spec("fail please")
	w.run(spec)
	end := w.srv.WaitEnd(t, spec.ExecutionID)
	if end.Status != event.StatusFailed || end.ProviderOutcome != "error" || *end.ExitCode != 1 || !strings.Contains(end.Error, "mock-agent: simulated failure") {
		t.Errorf("%+v", end)
	}
}

func TestRunStops(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	polite, stubborn := w.spec("sleep 60"), w.spec("stubborn sleep 60")
	stubborn.MaxDurationSec = 1
	w.run(polite)
	w.run(stubborn)
	third := w.spec("one too many")
	if a := w.srv.WaitAck(t, w.srv.Run(third)); a.Accepted || !strings.Contains(a.Reason, "2 of 2") {
		t.Errorf("%+v", a)
	}
	w.waitTool(polite)
	if a := w.srv.WaitAck(t, w.srv.Cancel(polite.ExecutionID)); !a.Accepted {
		t.Error(a.Reason)
	}
	end := w.srv.WaitEnd(t, polite.ExecutionID)
	if end.Status != event.StatusCancelled || end.ExitCode == nil || *end.ExitCode != 0 {
		t.Errorf("cancelled: %+v", end)
	}
	if end = w.srv.WaitEnd(t, stubborn.ExecutionID); end.Status != event.ExecTimedOut || end.ProviderOutcome != "" || end.ExitCode != nil {
		t.Errorf("timed out: %+v", end)
	}
	if a := w.srv.WaitAck(t, w.srv.Cancel(polite.ExecutionID)); a.Accepted {
		t.Error("a finished run was cancelled")
	}
}

func TestApprovals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	request := func(spec contracts.ExecSpec) event.ApprovalRequest {
		var p event.ApprovalRequest
		w.srv.WaitEvent(t, "approval request", func(e event.Event) bool {
			return e.Type == event.ApprovalRequested && *e.ExecutionID == spec.ExecutionID && e.DecodePayload(&p) == nil
		})
		return p
	}
	output := filepath.Join(w.root, "mock-output.txt")

	no := w.spec("approve this")
	w.run(no)
	p := request(no)
	if !p.Decidable || p.ExpiresAt == nil || time.Until(*p.ExpiresAt) > 31*time.Second || p.Risk == nil {
		t.Errorf("%+v", p)
	}
	w.srv.Decide(p.ApprovalID, event.ApprovalRejected, "not today")
	if end := w.srv.WaitEnd(t, no.ExecutionID); !strings.Contains(end.Result, "not today") {
		t.Errorf("%+v", end)
	}
	if _, err := os.Stat(output); err == nil {
		t.Error("the rejected action was done")
	}

	late := w.spec("approve this")
	late.ApprovalTimeoutSec = 1
	w.run(late)
	p = request(late)
	w.srv.WaitEvent(t, "expiry", func(e event.Event) bool {
		var r event.ApprovalResolution
		return e.Type == event.ApprovalResolved && e.DecodePayload(&r) == nil && r.ApprovalID == p.ApprovalID && r.Status == event.ApprovalExpired && e.Basis == event.Measured
	})
	if end := w.srv.WaitEnd(t, late.ExecutionID); !strings.Contains(end.Result, "no decision") {
		t.Errorf("%+v", end)
	}

	yes := w.spec("approve this")
	w.run(yes)
	w.srv.Decide(request(yes).ApprovalID, event.ApprovalApproved, "")
	if end := w.srv.WaitEnd(t, yes.ExecutionID); end.Status != event.StatusCompleted || !strings.Contains(end.Result, "approved") {
		t.Errorf("%+v", end)
	}
	if _, err := os.Stat(output); err != nil {
		t.Error("the approved action was not done")
	}

	gone := w.spec("approve this")
	w.run(gone)
	p = request(gone)
	w.srv.Cancel(gone.ExecutionID)
	w.srv.WaitEvent(t, "end of the request", func(e event.Event) bool {
		var r event.ApprovalResolution
		return e.Type == event.ApprovalResolved && e.DecodePayload(&r) == nil && r.ApprovalID == p.ApprovalID
	})
	if end := w.srv.WaitEnd(t, gone.ExecutionID); end.Status != event.StatusCancelled {
		t.Errorf("%+v", end)
	}
}

func TestRefusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	outside := t.TempDir()
	_ = os.Symlink(outside, filepath.Join(w.root, "escape"))
	for name, change := range map[string]func(*contracts.ExecSpec){
		"outside":   func(s *contracts.ExecSpec) { s.Cwd = outside },
		"traversal": func(s *contracts.ExecSpec) { s.Cwd = w.root + "/../" + filepath.Base(outside) },
		"symlink":   func(s *contracts.ExecSpec) { s.Cwd = w.root + "/escape" },
		"provider":  func(s *contracts.ExecSpec) { s.Provider = "none" },
		"mode":      func(s *contracts.ExecSpec) { s.PermissionMode = "bypassPermissions" },
	} {
		s := w.spec("x")
		change(&s)
		if a := w.srv.WaitAck(t, w.srv.Run(s)); a.Accepted || a.Reason == "" {
			t.Errorf("%s: %+v", name, a)
		}
	}
	// The program of the provider is missing: accepted, then failed.
	s := w.spec("x")
	s.Provider = claudecode.ID
	w.run(s)
	if end := w.srv.WaitEnd(t, s.ExecutionID); end.Status != event.StatusFailed || !strings.Contains(end.Error, "claude_path") {
		t.Errorf("%+v", end)
	}
	if len(w.srv.Events()) != 1 {
		t.Errorf("%d events", len(w.srv.Events()))
	}
}

func TestShutdownAndCrash(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	spec := w.spec("sleep 60")
	w.run(spec)
	w.waitTool(spec)
	w.stop()
	if end := w.srv.WaitEnd(t, spec.ExecutionID); end.Status != event.ExecInterrupted {
		t.Errorf("shutdown: %+v", end)
	}
	// What a killed collector leaves behind.
	lost := w.spec("lost")
	b, _ := json.Marshal(map[string]any{"spec": lost, "simulated": true})
	if err := os.WriteFile(filepath.Join(w.state, "runs", lost.ExecutionID.String()+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	w.start()
	if end := w.srv.WaitEnd(t, lost.ExecutionID); end.Status != event.ExecInterrupted || !strings.Contains(end.Reason, "restarted") {
		t.Errorf("crash: %+v", end)
	}
}

func TestHookReachesServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if out, code, _ := amc(t, w.state, strings.NewReader(promptHook), nil, "hook", "claude-code"); out != "" || code != 0 {
		t.Errorf("exit %d, output %q", code, out)
	}
	e := w.srv.WaitEvent(t, "message", func(e event.Event) bool { return e.Type == event.MessageUser })
	if e.Provider != claudecode.ID || e.MachineID != w.cfg.MachineID || e.Simulated {
		t.Errorf("%+v", e)
	}
	// A permission request that nobody manages gives no answer and does not wait.
	// Waiting would take 300 s. The limit is far above the budget of a hook, because a busy
	// machine can need seconds to start the program.
	out, _, took := amc(t, w.state, strings.NewReader(`{"hook_event_name":"PermissionRequest","session_id":"s1","tool_name":"Bash","tool_input":{"command":"ls"}}`), nil, "hook", "claude-code")
	if out != "" || took > 30*time.Second {
		t.Errorf("output %q after %v", out, took)
	}
	e = w.srv.WaitEvent(t, "approval", func(e event.Event) bool { return e.Type == event.ApprovalRequested })
	var p event.ApprovalRequest
	if err := e.DecodePayload(&p); err != nil || p.Decidable {
		t.Errorf("%+v %v", p, err)
	}
}
