package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/contracts/contracttest"
)

const (
	testSession = "aaaaaaaa-1111-4222-8333-bbbbbbbbbbbb"
	testThread  = "cccccccc-1111-7222-8333-dddddddddddd"
	testChild   = "eeeeeeee-1111-7222-8333-dddddddddddd"
	reasoning   = "PRIVATE-REASONING-TEXT"
)

var (
	machine  = uuid.MustParse("99999999-0000-4000-8000-000000000001")
	testEnv  = contracts.Env{MachineID: machine, Capture: "standard"}
	testSpec = contracts.ExecSpec{ExecutionID: uuid.MustParse("77777777-0000-4000-8000-000000000001"), TaskID: uuid.MustParse("77777777-0000-4000-8000-000000000002"),
		Provider: ID, Prompt: "Build the demo feature", Cwd: "/home/dev/demo", PermissionMode: modeWrite, ExternalSessionID: testSession}
)

// newTest returns an adapter that can never find the real program, logs or settings.
func newTest(t *testing.T, state string) *Adapter {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nif [ \"$1\" = login ]; then echo 'Logged in using ChatGPT' >&2; else echo 'codex-cli 9.9.9-test.1'; fi\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Config{CodexPath: bin, ConfigDir: filepath.Join(dir, "config")})
	a, err := New(raw, state)
	if err != nil {
		t.Fatal(err)
	}
	a.managed = nil
	return a
}

func fixture(t *testing.T) [][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "stream.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
}

func lines(s ...string) (out [][]byte) {
	for _, l := range s {
		out = append(out, []byte(l))
	}
	return out
}

const (
	begin = `{"type":"thread.started","thread_id":"` + testThread + `"}`
	turn  = `{"type":"turn.started"}`
)

func done(input, cached, output int) string {
	return fmt.Sprintf(`{"type":"turn.completed","usage":{"input_tokens":%d,"cached_input_tokens":%d,"cache_write_input_tokens":0,"output_tokens":%d,"reasoning_output_tokens":0}}`, input, cached, output)
}

func prepare(t *testing.T, a *Adapter, spec contracts.ExecSpec) (contracts.Process, contracts.RunParser) {
	t.Helper()
	p, r, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return p, r
}

func play(t *testing.T, r contracts.RunParser, in [][]byte) (out []event.Event) {
	t.Helper()
	for _, l := range in {
		ev, err := r.ParseLine(context.Background(), l)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev...)
	}
	return out
}

func of(ev []event.Event, t event.Type) (out []event.Event) {
	for _, e := range ev {
		if e.Type == t {
			out = append(out, e)
		}
	}
	return out
}

func payload[T any](t *testing.T, e event.Event) (v T) {
	t.Helper()
	if err := e.DecodePayload(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// writeLog writes a session log of the test thread with the given lines.
func writeLog(t *testing.T, a *Adapter, l ...string) {
	t.Helper()
	dir := filepath.Join(a.configDir, "sessions", "2026", "01", "02")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-01-02T03-04-05-"+testThread+".jsonl"), []byte(strings.Join(l, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func total(input, cached, output int) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"cache_write_input_tokens":0,"output_tokens":%d}}}}`, input, cached, output)
}

func settings(approval, profile string) string {
	return `{"type":"turn_context","payload":{"approval_policy":"` + approval + `","permission_profile":` + profile + `}}`
}

const (
	writeProfile = `{"type":"managed","file_system":{"type":"restricted","entries":[{"access":"read"},{"access":"write"}]},"network":"restricted"}`
	readProfile  = `{"type":"managed","file_system":{"type":"restricted","entries":[{"access":"read"}]},"network":"restricted"}`
)

func TestContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		New: func(t *testing.T) contracts.Adapter { return newTest(t, t.TempDir()) },
		Env: testEnv, Output: fixture(t), Spec: testSpec, Forbidden: []string{reasoning},
	})
}

func TestStream(t *testing.T) {
	a := newTest(t, t.TempDir())
	_, r := prepare(t, a, testSpec)
	ev := play(t, r, fixture(t))
	o := r.Outcome()
	if !o.Success || o.Result != "The rounding is fixed." || o.Error != "" || o.EstimatedCostUSD != nil {
		t.Errorf("a warning or a reconnect changed the outcome: %+v", o)
	}
	for typ, n := range map[event.Type]int{event.SessionStarted: 1, event.AgentStarted: 1, event.MessageUser: 1, event.MessageAssistant: 2,
		event.ToolStarted: 4, event.ToolCompleted: 4, event.ToolFailed: 2, event.FileModified: 3, event.UsageUpdated: 1, event.NotificationRaised: 2, event.TaskCreated: 0} {
		if got := len(of(ev, typ)); got != n {
			t.Errorf("%d events %s, want %d", got, typ, n)
		}
	}
	for _, e := range ev {
		if e.External.Session != testSession || *e.SessionID != event.SessionID(ID, machine, testSession) {
			t.Errorf("%s has another session: %+v", e.Type, e.External)
		}
	}
	cmd := payload[event.Tool](t, of(ev, event.ToolFailed)[0])
	if cmd.Command.Command != "go test ./..." || *cmd.Command.ExitCode != 1 || cmd.OutputExcerpt != "FAIL demo\n" || cmd.Status != event.StatusFailed {
		t.Errorf("command: %+v %+v", cmd, cmd.Command)
	}
	u := payload[event.Usage](t, of(ev, event.UsageUpdated)[0])
	if u.InputTokens != 200 || u.CacheReadTokens != 700 || u.CacheCreationTokens != 100 || u.OutputTokens != 50 || u.Scope != "run" || u.EstimatedCostUSD != nil {
		t.Errorf("the input must not include the cache: %+v", u)
	}
	i := slices.IndexFunc(ev, func(e event.Event) bool { return e.External.Agent == testChild })
	if i < 0 || *ev[i].ParentAgentID != event.AgentID(*ev[i].SessionID, "") || *ev[i].AgentID != event.AgentID(*ev[i].SessionID, testChild) {
		t.Error("the sub-agent has no parent")
	}
}

func TestOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		lines             [][]byte
		reported, success bool
		text              string
	}{
		"failed":       {lines(begin, turn, `{"type":"turn.failed","error":{"message":"No quota"}}`), true, false, "No quota"},
		"stream error": {lines(begin, `{"type":"error","message":"No login"}`), false, false, "No login"},
		"stopped":      {lines(begin, turn), false, false, ""},
		"later turn":   {lines(begin, turn, done(1, 0, 1), turn), false, false, ""},
		"only warned":  {lines(begin, turn, `{"type":"error","message":"Reconnecting"}`, done(1, 0, 1)), true, true, ""},
	} {
		_, r := prepare(t, newTest(t, ""), testSpec)
		play(t, r, c.lines)
		if o := r.Outcome(); o.Reported != c.reported || o.Success != c.success || o.Error != c.text {
			t.Errorf("%s: %+v", name, o)
		}
	}
}

func TestArguments(t *testing.T) {
	a := newTest(t, t.TempDir())
	spec := testSpec
	spec.Model, spec.Effort, spec.Instructions, spec.AddDirs = "gpt-6-luna", "low", "Say \"é\"\\\nx='1'", []string{"/srv/kb"}
	limits := []string{"-c", `projects={"/home/dev/demo"={trust_level="untrusted"},"/home/dev"={trust_level="untrusted"},"/home"={trust_level="untrusted"},"/"={trust_level="untrusted"}}`,
		"-c", `approval_policy="never"`, "-c", "sandbox_workspace_write.network_access=false", "-c", "sandbox_workspace_write.writable_roots=[]", "-c", `approvals_reviewer="user"`}
	want := slices.Concat([]string{"exec", "--json", "--color", "never", "--skip-git-repo-check", "--ignore-rules", "-s", "workspace-write", "-C", "/home/dev/demo"}, limits,
		[]string{"--model=gpt-6-luna", "-c", `model_reasoning_effort="low"`, "-c", `developer_instructions="Say \"é\"\\\nx='1'"`, "-"})
	p, r := prepare(t, a, spec)
	if !slices.Equal(p.Args, want) {
		t.Errorf("got  %q\nwant %q", p.Args, want)
	}
	if string(p.Stdin) != spec.Prompt || p.KeepOpen || p.Dir != spec.Cwd {
		t.Errorf("%q %v %s", p.Stdin, p.KeepOpen, p.Dir)
	}
	play(t, r, lines(begin, turn, done(1, 0, 1)))

	spec.Resume, spec.ReadOnly, spec.Model, spec.Effort = true, true, "", ""
	p, _ = prepare(t, a, spec)
	want = slices.Concat([]string{"exec", "--json", "--color", "never", "--skip-git-repo-check", "--ignore-rules", "-s", "read-only", "-C", "/home/dev/demo"}, limits,
		[]string{"-c", `developer_instructions="Say \"é\"\\\nx='1'"`, "resume", testThread, "-"})
	if !slices.Equal(p.Args, want) {
		t.Errorf("resumed\ngot  %q\nwant %q", p.Args, want)
	}
	if string(p.Stdin) != spec.Prompt {
		t.Errorf("the agent knows these instructions: %q", p.Stdin)
	}
	spec.Instructions = "New rules"
	if p, _ = prepare(t, a, spec); !strings.HasPrefix(string(p.Stdin), spec.Prompt) || !strings.Contains(string(p.Stdin), "New rules") {
		t.Errorf("changed instructions do not reach a continued thread: %q", p.Stdin)
	}
}

func TestRefusals(t *testing.T) {
	a := newTest(t, "")
	for name, change := range map[string]func(*contracts.ExecSpec){
		"assistant":      func(s *contracts.ExecSpec) { s.Assistant = true },
		"isolated":       func(s *contracts.ExecSpec) { s.Isolated = true },
		"worktree":       func(s *contracts.ExecSpec) { s.Worktree = "w" },
		"agent":          func(s *contracts.ExecSpec) { s.Agent = "x" },
		"agents":         func(s *contracts.ExecSpec) { s.Agents = []contracts.AgentDef{{Key: "tester"}} },
		"subagent model": func(s *contracts.ExecSpec) { s.SubagentModel = "m" },
		"tools":          func(s *contracts.ExecSpec) { s.AllowedTools = []string{"Bash"} },
		"turns":          func(s *contracts.ExecSpec) { s.MaxTurns = 3 },
		"mode":           func(s *contracts.ExecSpec) { s.PermissionMode = "danger-full-access" },
		"mode, reading":  func(s *contracts.ExecSpec) { s.PermissionMode, s.ReadOnly = "x", true },
		"session":        func(s *contracts.ExecSpec) { s.ExternalSessionID = "--last" },
		"resume session": func(s *contracts.ExecSpec) { s.ExternalSessionID, s.Resume = "--last", true },
		"directory":      func(s *contracts.ExecSpec) { s.Cwd = "demo" },
		"instructions":   func(s *contracts.ExecSpec) { s.Instructions = strings.Repeat("x", maxInstructions) },
	} {
		spec := testSpec
		change(&spec)
		if _, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: t.TempDir()}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestAdministratorPolicy(t *testing.T) {
	a := newTest(t, "")
	file := filepath.Join(t.TempDir(), "managed_config.toml")
	a.managed = []policyFile{{file, []string{"approval", "sandbox"}}}
	for text, ok := range map[string]bool{"model = \"x\"": true, "Approval_policy = \"on-request\"": false, "[sandbox_workspace_write]": false} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := a.Prepare(context.Background(), testEnv, testSpec, contracts.RunHooks{}); (err == nil) != ok {
			t.Errorf("%s: %v", text, err)
		}
	}
}

// The log says with which settings Codex really worked.
func TestLimitsAreChecked(t *testing.T) {
	for _, c := range []struct {
		mode, line string
		ok         bool
	}{
		{modeWrite, settings("never", writeProfile), true},
		{modeRead, settings("never", readProfile), true},
		{modeRead, settings("never", writeProfile), false},
		{modeWrite, settings("on-request", writeProfile), false},
		{modeWrite, settings("never", `{"type":"disabled"}`), false},
		{modeWrite, settings("never", strings.Replace(writeProfile, `"network":"restricted"`, `"network":"enabled"`, 1)), false},
		{modeWrite, `{"type":"turn_context","payload":{"approval_policy":"never","sandbox_policy":{"type":"danger-full-access"}}}`, false},
	} {
		a, spec := newTest(t, ""), testSpec
		spec.PermissionMode = c.mode
		_, r := prepare(t, a, spec)
		writeLog(t, a, settings("on-request", `{"type":"disabled"}`), c.line) // the first is an older turn
		play(t, r, lines(begin, turn, done(1, 0, 1)))
		if o := r.Outcome(); o.Success != c.ok || !o.Reported {
			t.Errorf("%s: %+v", c.line, o)
		}
	}
}

func usageOf(t *testing.T, ev []event.Event) *event.Usage {
	t.Helper()
	l := of(ev, event.UsageUpdated)
	if len(l) == 0 {
		return nil
	}
	u := payload[event.Usage](t, l[len(l)-1])
	return &u
}

func TestResume(t *testing.T) {
	state := t.TempDir()
	a := newTest(t, state)
	_, r := prepare(t, a, testSpec)
	first := play(t, r, lines(begin, turn, `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"A"}}`, done(1000, 600, 10)))
	if ext, managed := a.logs.Resolve(testThread); ext != testSession || !managed {
		t.Errorf("resolve: %s %v", ext, managed)
	}
	if st, err := os.Stat(filepath.Join(state, "codex-threads.json")); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", st, err)
	}

	a = newTest(t, state) // after a restart
	spec := testSpec
	spec.Resume, spec.ExecutionID = true, uuid.New()
	p, r := prepare(t, a, spec)
	if !slices.Equal(p.Args[len(p.Args)-3:], []string{"resume", testThread, "-"}) {
		t.Errorf("%q", p.Args)
	}
	second := play(t, r, lines(begin, turn, `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"A"}}`, done(1700, 1200, 14)))
	if len(of(second, event.SessionStarted)) != 0 {
		t.Error("a continued session started again")
	}
	if u := usageOf(t, second); u == nil || u.InputTokens != 100 || u.CacheReadTokens != 600 || u.OutputTokens != 4 {
		t.Errorf("usage of the second run: %+v", u)
	}
	for _, e := range second {
		if slices.ContainsFunc(first, func(f event.Event) bool { return f.EventID == e.EventID }) {
			t.Errorf("%s has the ID of an event of the first run", e.Type)
		}
	}

	// The person went on in a terminal, which the session log reports, and a run was stopped.
	writeLog(t, a, total(1700, 1200, 14), total(5000, 4000, 100))
	spec.ExecutionID = uuid.New()
	_, r = prepare(t, a, spec)
	if u := usageOf(t, play(t, r, lines(begin, turn, done(5600, 4500, 101), turn, done(400, 300, 2)))); u == nil || u.InputTokens != 200 || u.CacheReadTokens != 800 || u.OutputTokens != 3 {
		t.Errorf("usage after a turn in the terminal: %+v", u)
	}
	// A total that began again says nothing about this run.
	spec.ExecutionID = uuid.New()
	_, r = prepare(t, a, spec)
	if u := usageOf(t, play(t, r, lines(begin, turn, done(300, 200, 5)))); u != nil {
		t.Errorf("invented usage: %+v", u)
	}
}

func TestResumeObservedSession(t *testing.T) {
	a := newTest(t, t.TempDir())
	if ext, managed := a.logs.Resolve(testThread); ext != testThread || managed {
		t.Errorf("resolve: %s %v", ext, managed)
	}
	spec := testSpec
	spec.Resume, spec.ExternalSessionID, spec.Instructions = true, testThread, "Rules"
	p, r := prepare(t, a, spec)
	if !slices.Contains(p.Args, testThread) || !strings.Contains(string(p.Stdin), "Rules") {
		t.Errorf("%q %q", p.Args, p.Stdin)
	}
	if ext, managed := a.logs.Resolve(testThread); ext != testThread || !managed {
		t.Errorf("the log reader would report the run too: %s %v", ext, managed)
	}
	if u := usageOf(t, play(t, r, lines(begin, turn, done(9000, 0, 9)))); u != nil {
		t.Errorf("the usage includes turns from before: %+v", u)
	}
	spec.ExecutionID = uuid.New()
	if _, r = prepare(t, a, spec); usageOf(t, play(t, r, lines(begin, turn, done(9500, 0, 10)))).InputTokens != 500 {
		t.Error("the last total was not kept")
	}
}

func TestThreadsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "codex-threads.json")
	a, err := openThreads(path)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := openThreads(path)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if err := a.put(fmt.Sprint("s", i), func(r *threadRecord) { r.Thread = fmt.Sprint("t", i) }); err != nil {
				t.Error(err)
			}
			a.resolve("t1")
			if m, err := readThreads(path); err != nil || len(m) == 0 {
				t.Errorf("a reader sees half a file: %v", err)
			}
		})
	}
	wg.Wait()
	if err := other.put("x", func(r *threadRecord) { r.Thread = "y" }); err != nil {
		t.Fatal(err)
	}
	if b, err := openThreads(path); err != nil || len(b.sessions) != 21 {
		t.Errorf("a stale writer lost entries: %d %v", len(b.sessions), err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := openThreads(path); err != nil || len(b.sessions) != 0 {
		t.Errorf("a damaged file: %v", err)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Error("the damaged file is gone")
	}
}

func TestUnsavedThreadIsReportedAndTriedAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // a file where the directory should be
		t.Fatal(err)
	}
	a := newTest(t, "")
	a.threads.path = filepath.Join(dir, "codex-threads.json")
	_, r := prepare(t, a, testSpec)
	ev, err := r.ParseLine(context.Background(), []byte(begin))
	if err == nil || len(ev) == 0 {
		t.Errorf("%d events, %v", len(ev), err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	play(t, r, lines(turn))
	if m, _ := readThreads(a.threads.path); m[testSession].Thread != testThread {
		t.Errorf("%+v", m)
	}
}

func TestAttachments(t *testing.T) {
	dir := t.TempDir()
	img, comma := filepath.Join(dir, "a.png"), filepath.Join(dir, "a,b.png")
	for _, f := range []string{img, comma} {
		if err := os.WriteFile(f, []byte("png"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	spec := testSpec
	spec.Attachments = []contracts.Attachment{
		{ID: uuid.New(), Name: "a.png", MIME: "image/png", Kind: "image", Path: img},
		{ID: uuid.New(), Name: "a,b.png", MIME: "image/png", Kind: "image", Path: comma},
		{ID: uuid.New(), Name: "k.png", MIME: "image/png", Kind: "image", Path: img, Reference: true},
		{ID: uuid.New(), Name: "x.heic", MIME: "image/heic", Kind: "image", Path: "/f/x.heic"},
		{ID: uuid.New(), Name: "d.pdf", MIME: "application/pdf", Kind: "pdf", Path: "/f/d.pdf", TextPath: "/f/d.pdf.txt"},
	}
	p, _ := prepare(t, newTest(t, ""), spec)
	var how, images []string
	for _, f := range p.Files {
		how = append(how, f.Mechanism)
	}
	for _, x := range p.Args {
		if v, ok := strings.CutPrefix(x, "--image="); ok {
			images = append(images, v)
		}
	}
	if !slices.Equal(how, []string{contracts.NativeImage, contracts.NativeImage, contracts.FileReference, contracts.FileReference, contracts.ExtractedText}) {
		t.Errorf("%q", how)
	}
	if len(images) != 2 || images[0] != img || strings.Contains(images[1], ",") {
		t.Errorf("%q", images)
	}
	if !strings.Contains(string(p.Stdin), "/f/d.pdf.txt") || !strings.HasPrefix(string(p.Stdin), spec.Prompt) {
		t.Errorf("%s", p.Stdin)
	}
}

func TestEnvironment(t *testing.T) {
	for _, n := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_THREAD_ID", "CODEX_SANDBOX", "CODEX_CA_CERTIFICATE", "CODEX_HOME"} {
		t.Setenv(n, "v-"+n)
	}
	a := newTest(t, "")
	env := strings.Join(a.environ(), "\n")
	for _, n := range []string{"v-OPENAI_API_KEY", "v-CODEX_API_KEY", "v-CODEX_THREAD_ID", "v-CODEX_SANDBOX", "v-CODEX_HOME"} {
		if strings.Contains(env, n) {
			t.Errorf("%s is there", n)
		}
	}
	if !strings.Contains(env, "v-CODEX_CA_CERTIFICATE") || !strings.Contains(env, "CODEX_HOME="+a.configDir) {
		t.Error("the setup of the installation is missing")
	}
	a.cfg.KeepAPIKeyEnv = true
	if env = strings.Join(a.environ(), "\n"); !strings.Contains(env, "v-OPENAI_API_KEY") || strings.Contains(env, "v-CODEX_THREAD_ID") {
		t.Error("keep_api_key_env")
	}
}

func TestNewAndStatus(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	if a, err := New(json.RawMessage(`{"enabled":false}`), ""); a != nil || err != nil {
		t.Error("switched off")
	}
	if a, err := New(nil, ""); a == nil || err != nil { // an older configuration has no entry
		t.Errorf("a missing entry means on: %v", err)
	}
	for _, bad := range []string{`{"config_dir":"x"}`, `[]`} {
		if _, err := New(json.RawMessage(bad), ""); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	a := newTest(t, "")
	st := a.Status(context.Background())
	if !st.Installed || st.Version != "9.9.9-test.1" || st.LoggedIn == nil || !*st.LoggedIn {
		t.Errorf("%+v", st)
	}
	a.cfg.CodexPath = "/does/not/exist"
	if st := a.Status(context.Background()); st.Installed || st.Detail == "" {
		t.Errorf("%+v", st)
	}
	if _, why := a.PlanUsage(context.Background()); why != contracts.PlanNotInstalled {
		t.Error(why)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := a.Watch(ctx, testEnv, nil, func(context.Context, ...event.Event) error { return nil }); err != nil {
		t.Errorf("without a Codex folder: %v", err)
	}
}

func TestNewestExtension(t *testing.T) {
	dir := t.TempDir()
	var all []string
	for _, v := range []string{"26.99.1", "26.1218.51550", "26.1218.6"} {
		p := filepath.Join(dir, "openai.chatgpt-"+v+"-darwin-arm64", "codex")
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		_ = os.WriteFile(p, nil, 0o700)
		all = append(all, p)
	}
	if got := newest(all); got != all[1] {
		t.Error(got)
	}
}

func TestQuoting(t *testing.T) {
	if got := tomlString("a\"\\\n\t\r\x7fé'\xff"); got != `"a\"\\\n\t\u000D\u007Fé'`+"\uFFFD\"" {
		t.Error(got)
	}
}

func TestBadLines(t *testing.T) {
	_, r := prepare(t, newTest(t, ""), testSpec)
	for _, l := range []string{`{"type":"thread.started","thread_id":"../x"}`, `{"type":"item.completed","item":7}`, `{"type":"item.completed"}`, "[]"} {
		if ev, err := r.ParseLine(context.Background(), []byte(l)); err == nil || len(ev) > 0 {
			t.Errorf("%s: %d events, %v", l, len(ev), err)
		}
	}
	for _, l := range []string{"null", "{}", `{"type":"turn.completed"}`} {
		if _, err := r.ParseLine(context.Background(), []byte(l)); err != nil {
			t.Errorf("%s: %v", l, err)
		}
	}
}

// The output of the runs and the session log together count each token once, also when a
// person goes on in a terminal between two runs.
func TestUsageIsCountedOnce(t *testing.T) {
	a := newTest(t, t.TempDir())
	child := strings.Replace(testChild, "e", "f", 1)
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	line := func(typ, payload string) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":%q,"payload":%s}`, at, typ, payload)
	}
	turnOf := func(id, trigger string) string {
		return line("event_msg", fmt.Sprintf(`{"type":"task_started","turn_id":%q,"turn_attribution":{"turn_trigger":%q}}`, id, trigger))
	}
	used := func(thread, id string, input, cached, output int) string {
		return line("token_usage_record", fmt.Sprintf(`{"thread_id":%q,"turn_id":%q,"response_id":"r-%s","model":"m","usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d}}`, thread, id, id, input, cached, output))
	}
	meta := line("session_meta", fmt.Sprintf(`{"id":%q,"timestamp":%q,"originator":"codex_exec","history_mode":"paginated","source":"exec"}`, testThread, at))
	log := []string{meta, turnOf("t1", "exec"), used(testThread, "t1", 1000, 600, 10), total(1000, 600, 10)}

	var ev []event.Event
	spec := testSpec
	_, r := prepare(t, a, spec)
	ev = append(ev, play(t, r, lines(begin, turn, done(1000, 600, 10)))...)
	log = append(log, turnOf("t2", "user"), used(testThread, "t2", 500, 100, 5), total(1500, 700, 15))
	writeLog(t, a, log...)
	spec.Resume, spec.ExecutionID = true, uuid.New()
	_, r = prepare(t, a, spec)
	ev = append(ev, play(t, r, lines(begin, turn, done(1800, 900, 18)))...)
	log = append(log, turnOf("t3", "exec"), used(testThread, "t3", 300, 200, 3), total(1800, 900, 18))
	writeLog(t, a, log...)
	sub := filepath.Join(a.configDir, "sessions", "2026", "01", "02", "rollout-2026-01-02T03-04-06-"+child+".jsonl")
	if err := os.WriteFile(sub, []byte(strings.Join([]string{
		line("session_meta", fmt.Sprintf(`{"id":%q,"session_id":%q,"parent_thread_id":%q,"timestamp":%q,"originator":"codex_exec","history_mode":"paginated","thread_source":"subagent","source":"exec"}`, child, testThread, testThread, at)),
		turnOf("c1", "agent"), used(child, "c1", 50, 0, 1)}, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.Import(context.Background(), testEnv, time.Unix(0, 0), func(_ context.Context, e ...event.Event) error {
		ev = append(ev, e...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var in, cached, out int64
	keys := map[string]bool{}
	for _, e := range of(ev, event.UsageUpdated) {
		u := payload[event.Usage](t, e)
		if e.External.Session != testSession || keys[u.Key] {
			t.Errorf("session %s, key %s", e.External.Session, u.Key)
		}
		keys[u.Key] = true
		in, cached, out = in+u.InputTokens, cached+u.CacheReadTokens, out+u.OutputTokens
	}
	if len(keys) != 4 || in != 900+50 || cached != 900 || out != 18+1 {
		t.Errorf("%d records: input %d, cached %d, output %d", len(keys), in, cached, out)
	}
	if n := len(of(ev, event.SessionStarted)); n != 1 {
		t.Errorf("the session started %d times", n)
	}
}
