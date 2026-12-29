package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/assistant"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/event"
	"missioncontrol/internal/gitinfo"
	"missioncontrol/internal/redact"
	"missioncontrol/providers/contracts"
)

const (
	maxStreamLine          = 16 << 20
	stderrTail             = 4 << 10
	defaultApprovalTimeout = 300 * time.Second
)

// Why a run was stopped by the collector.
const (
	stopCancel   = event.StatusCancelled
	stopTimeout  = event.ExecTimedOut
	stopShutdown = event.ExecInterrupted
	stopTool     = event.StatusFailed // an isolated run used a tool
)

type run struct {
	spec     contracts.ExecSpec
	adapter  contracts.Adapter
	name     contracts.Descriptor
	session  uuid.UUID
	cwd      string // resolved working directory; that of the worktree once known
	base     string // commit at the start
	dirty    bool   // there were uncommitted changes at the start
	ctx      context.Context
	end      context.CancelFunc
	stop     chan string // the first stop reason
	finished chan struct{}
	in       input
	holds    holds
	procs    pluginProcs
}

func (r *run) requestStop(reason string) {
	select {
	case r.stop <- reason:
	default:
	}
}

func (r *run) approvalTimeout() time.Duration {
	if r.spec.ApprovalTimeoutSec > 0 {
		return time.Duration(r.spec.ApprovalTimeoutSec) * time.Second
	}
	return defaultApprovalTimeout
}

// runRecord is on disk while a run is active.
type runRecord struct {
	Spec      contracts.ExecSpec `json:"spec"`
	Simulated bool               `json:"simulated,omitempty"`
	PID       int                `json:"pid,omitempty"`
	Started   string             `json:"started,omitempty"` // start time of the process
}

// runner starts and stops provider processes.
type runner struct {
	policy   Execution // guarded by mu
	machine  uuid.UUID
	dir      string // private directory for records and generated files
	state    string
	config   string // file with the server and the token, for the tools of an assistant
	socket   string
	amc      func() (string, error)
	files    *files
	plugins  *pluginStore
	adapters map[string]contracts.Adapter
	env      contracts.Env
	pipe     *pipeline
	red      *redact.Redactor
	log      *slog.Logger

	graceInt, graceTerm, confirm time.Duration

	mu      sync.Mutex
	active  map[uuid.UUID]*run
	done    *recent
	modes   *recent // changes of the permission mode that a provider got
	closing bool
}

func (r *runner) rules() Execution {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.policy
}

func (r *runner) setRules(x Execution) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.policy = x
}

func (r *runner) running() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active)
}

func (r *runner) get(id uuid.UUID) *run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active[id]
}

func (r *runner) sessions() (out []uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.active {
		out = append(out, x.session)
	}
	return out
}

func (r *runner) recordPath(id uuid.UUID) string { return filepath.Join(r.dir, id.String()+".json") }

func (r *runner) saveRecord(id uuid.UUID, rec runRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return ipc.WriteFileAtomic(r.recordPath(id), b, 0o600)
}

// recover reports runs that were active when the last collector ended.
func (r *runner) recover(ctx context.Context) {
	files, _ := filepath.Glob(filepath.Join(r.dir, "*.json"))
	for _, f := range files {
		var rec runRecord
		b, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(b, &rec) != nil || rec.Spec.ExecutionID == uuid.Nil {
			os.Remove(f)
			continue
		}
		reason := "The collector was restarted during the run"
		if rec.PID > 0 && rec.Started != "" && processStart(rec.PID) == rec.Started {
			reason += "; the process that was left over has been stopped"
			_ = terminateGroup(rec.PID)
			sleep(ctx, 500*time.Millisecond)
			_ = killGroup(rec.PID)
		}
		x := &run{spec: rec.Spec, session: event.SessionID(rec.Spec.Provider, r.machine, rec.Spec.ExternalSessionID),
			name: contracts.Descriptor{ID: rec.Spec.Provider, Simulated: rec.Simulated}}
		if err := r.emit(ctx, r.execEvent(x, "end", event.Execution{Status: event.ExecInterrupted, Reason: reason})); err != nil {
			r.log.Error("cannot report an interrupted run", "execution", rec.Spec.ExecutionID, "error", err)
			continue
		}
		r.done.add(rec.Spec.ExecutionID)
		os.Remove(f)
		os.RemoveAll(strings.TrimSuffix(f, ".json"))
	}
}

func (r *runner) emit(ctx context.Context, ev ...event.Event) error {
	return r.pipe.emit(context.WithoutCancel(ctx), ev...)
}

func (r *runner) newEvent(x *run, t event.Type, key string) event.Event {
	return event.Event{
		EventID: event.ID(x.session, key), SchemaVersion: event.SchemaVersion, Type: t, Timestamp: time.Now().UTC(),
		Provider: x.spec.Provider, MachineID: r.machine, SessionID: event.Ptr(x.session),
		TaskID: event.Ptr(x.spec.TaskID), ExecutionID: event.Ptr(x.spec.ExecutionID),
		External: event.External{Session: x.spec.ExternalSessionID},
		Source:   event.SourceRunner, Basis: event.Measured, Severity: event.Info, Simulated: x.name.Simulated,
	}
}

func (r *runner) execEvent(x *run, key string, p event.Execution) event.Event {
	e := r.newEvent(x, event.ExecutionUpdated, "execution:"+x.spec.ExecutionID.String()+":"+key)
	e.Summary = "Run " + strings.ToLower(strings.ReplaceAll(p.Status, "_", " "))
	if p.Status == event.StatusFailed || p.Status == event.ExecTimedOut || p.Status == event.ExecInterrupted {
		e.Severity = event.Error
	}
	e.SetPayload(p)
	return e
}

const maxAssistants = 2

// maxIsolated is for runs without tools. They take no place of a conversation. The server
// keeps to the same limits when it hands out runs.
const maxIsolated = 1

// assistantDir is the folder of all conversations with the assistant. It stays empty.
func assistantDir(state string) (string, error) {
	dir := filepath.Join(state, "assistant")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}

var errKnown = errors.New("already accepted")

// admit checks a run and reserves a place for it. Call launch or drop next.
func (r *runner) admit(spec contracts.ExecSpec) (*run, error) {
	a := r.adapters[spec.Provider]
	if a == nil {
		return nil, fmt.Errorf("provider %q is not enabled on this machine", spec.Provider)
	}
	if _, ok := a.(contracts.Executor); !ok {
		return nil, fmt.Errorf("provider %q cannot run tasks", spec.Provider)
	}
	d := a.Descriptor()
	r.mu.Lock()
	known := r.active[spec.ExecutionID] != nil || r.done.has(spec.ExecutionID)
	r.mu.Unlock()
	if known {
		return nil, errKnown
	}
	rules := r.rules()
	if spec.Isolated {
		if _, ok := a.(contracts.IsolatedExecutor); !ok {
			return nil, fmt.Errorf("provider %q cannot run without tools", spec.Provider)
		}
		if !spec.Assistant || spec.Resume || len(spec.Attachments) > 0 {
			return nil, errors.New("a run without tools is a new conversation with the assistant, without files")
		}
	}
	if spec.Assistant {
		if len(d.ExecutionModes) == 0 {
			return nil, fmt.Errorf("provider %q cannot run the assistant", spec.Provider)
		}
		// This machine decides what an assistant is: always asked, in an empty folder, with
		// nothing but its tools. So the folder needs no place in allowed_roots.
		dir, err := assistantDir(r.state)
		if err != nil {
			return nil, err
		}
		spec = contracts.ExecSpec{ExecutionID: spec.ExecutionID, TaskID: spec.TaskID, Provider: spec.Provider, Prompt: spec.Prompt, Cwd: dir, Assistant: true, Isolated: spec.Isolated,
			PermissionMode: d.ExecutionModes[0].ID, Model: spec.Model, Effort: spec.Effort, Instructions: spec.Instructions, MaxDurationSec: spec.MaxDurationSec,
			ExternalSessionID: spec.ExternalSessionID, Resume: spec.Resume, ApprovalTimeoutSec: spec.ApprovalTimeoutSec, Attachments: spec.Attachments}
		if len(rules.AllowedRoots) > 0 {
			rules.AllowedRoots = append(slices.Clone(rules.AllowedRoots), dir)
		}
	}
	cwd, err := rules.check(spec, d)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	x := &run{spec: spec, adapter: a, name: d, cwd: cwd, ctx: ctx, end: cancel, stop: make(chan string, 1),
		finished: make(chan struct{}), session: event.SessionID(spec.Provider, r.machine, spec.ExternalSessionID)}
	x.spec.Cwd = cwd
	r.mu.Lock()
	defer r.mu.Unlock()
	fail := func(msg string) (*run, error) { cancel(); return nil, errors.New(msg) }
	if r.closing {
		return fail("the collector is shutting down")
	}
	same, most := 0, r.policy.MaxConcurrent
	if spec.Isolated {
		most = maxIsolated
	} else if spec.Assistant {
		most = maxAssistants
	}
	for _, o := range r.active {
		if o.spec.Assistant == spec.Assistant && o.spec.Isolated == spec.Isolated {
			same++
		}
	}
	if same >= most {
		return fail(fmt.Sprintf("this machine already runs %d of %d allowed runs", same, most))
	}
	for _, o := range r.active {
		if o.session == x.session {
			return fail("this session is already running here")
		}
	}
	if err := r.saveRecord(spec.ExecutionID, runRecord{Spec: x.spec, Simulated: d.Simulated}); err != nil {
		return fail("cannot store the run: " + err.Error())
	}
	r.active[spec.ExecutionID] = x
	r.pipe.manage(x.session, managedSession{spec.ExecutionID, spec.TaskID})
	return x, nil
}

func (r *runner) drop(x *run, remember bool) {
	x.end()
	x.in.mu.Lock()
	early := x.in.early
	x.in.early, x.in.over = nil, true
	x.in.mu.Unlock()
	os.RemoveAll(filepath.Join(r.dir, x.spec.ExecutionID.String()))
	os.Remove(r.recordPath(x.spec.ExecutionID))
	r.mu.Lock()
	delete(r.active, x.spec.ExecutionID)
	if remember {
		r.done.add(x.spec.ExecutionID)
	}
	r.mu.Unlock()
	// Late hooks and log lines of this run are still attributed to it for a while.
	time.AfterFunc(time.Minute, func() {
		for _, s := range r.sessions() {
			if s == x.session {
				return
			}
		}
		r.pipe.release(x.session)
	})
	close(x.finished)
	for _, j := range early { // the run never started
		j.done(errEnded)
	}
}

// launch runs the provider to its end and reports the result.
func (r *runner) launch(x *run) {
	defer r.drop(x, true)
	res := r.execute(x)
	short := res
	if !x.spec.Isolated { // the whole text is in the artifact; an isolated answer is read by a program
		short.Result = redact.Cut(r.red.Text(res.Result), redact.MaxMessage)
	}
	ev := []event.Event{r.execEvent(x, "end", short)}
	if art := r.artifacts(x, res); len(art) > 0 {
		ev = append(art, ev...) // outputs first, so that they are there when the run ends
	}
	if err := r.emit(x.ctx, ev...); err != nil {
		r.log.Error("cannot store the result of a run", "execution", x.spec.ExecutionID, "error", err)
	}
	r.log.Info("run ended", "execution", x.spec.ExecutionID, "status", res.Status)
}

func failed(format string, a ...any) event.Execution {
	return event.Execution{Status: event.StatusFailed, Error: fmt.Sprintf(format, a...)}
}

// servers are the tool servers of Mission Control in a normal run. Each source adds its
// own. A conversation with the assistant has only hooks.Tools.
func (r *runner) servers(x *run, amc string) (out []contracts.ToolServer) {
	if x.spec.Assistant || x.spec.Isolated {
		return nil
	}
	out = append(out, r.pluginServers(x, amc)...)
	out = append(out, r.knowledgeServers(x, amc)...)
	return out
}

// private are folders of the collector that an agent has no business in.
func (r *runner) private(x *run) []string {
	if x.spec.Assistant || x.spec.Isolated || r.plugins == nil {
		return nil // has no files at all
	}
	return []string{r.plugins.dir}
}

func (r *runner) execute(x *run) event.Execution {
	hooks := contracts.RunHooks{Dir: filepath.Join(r.dir, x.spec.ExecutionID.String())}
	if err := os.MkdirAll(hooks.Dir, 0o700); err != nil {
		return failed("cannot create a directory for the run: %v", err)
	}
	amc, err := r.amc()
	if err != nil {
		return failed("%v", err)
	}
	hooks.Command = []string{amc, "hook", x.spec.Provider, "--managed"}
	if x.spec.Assistant && !x.spec.Isolated {
		cmd := []string{amc, "mcp", "--assistant", x.spec.ExecutionID.String()}
		if r.config != "" {
			cmd = append(cmd, "--config", r.config)
		}
		hooks.Tools = &contracts.ToolServer{Name: assistant.Server, Command: cmd, ReadOnly: assistant.ReadOnly()}
	}
	hooks.Servers, hooks.Private = r.servers(x, amc), r.private(x)
	r.equip(x, &hooks)
	defer x.endPlugins()
	if err := r.files.fetch(x.ctx, x.spec.ExecutionID, x.spec.TaskID, x.spec.Attachments); err != nil {
		r.report(x, "files", event.Delivery{Files: undelivered(x.spec.Attachments, err)})
		return failed("cannot get the attached files: %v", err)
	}
	if dir := r.files.dir(x.spec.TaskID); !x.spec.Assistant && isDir(dir) {
		x.spec.AddDirs = append(slices.Clone(x.spec.AddDirs), dir)
	}
	proc, parser, err := x.adapter.(contracts.Executor).Prepare(x.ctx, r.env, x.spec, hooks)
	if err != nil {
		return failed("cannot prepare the run: %v", err)
	}
	if x.spec.Worktree == "" {
		x.base, x.dirty = gitStart(x.ctx, x.cwd)
	}

	cmd := exec.Command(proc.Path, proc.Args...)
	cmd.Dir = proc.Dir
	if cmd.Dir == "" {
		cmd.Dir = x.cwd
	}
	env := proc.Env
	if env == nil {
		env = os.Environ()
	}
	for _, kv := range env {
		if !strings.HasPrefix(kv, "AMC_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env,
		ipc.EnvExecutionID+"="+x.spec.ExecutionID.String(), ipc.EnvTaskID+"="+x.spec.TaskID.String(),
		ipc.EnvApprovals+"=1", ipc.EnvApprovalTimeout+"="+strconv.Itoa(int(x.approvalTimeout().Seconds())),
		ipc.EnvSocket+"="+r.socket, ipc.EnvStateDir+"="+r.state)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return failed("cannot open the input of the provider: %v", err)
	}
	out := &lineWriter{max: maxStreamLine, line: func(b []byte) { r.line(x, parser, b) }}
	tail := &tailWriter{max: 4 * stderrTail}
	cmd.Stdout, cmd.Stderr = out, tail
	cmd.WaitDelay = 2 * time.Second // a child that keeps the pipe open must not hold the run
	ownGroup(cmd)

	select {
	case reason := <-x.stop:
		return event.Execution{Status: reason, Reason: "Stopped before the start"}
	default:
	}
	cwd := x.cwd // the output reader may change it
	if err := cmd.Start(); err != nil {
		return failed("cannot start the provider: %v", err)
	}
	pid := cmd.Process.Pid
	r.log.Info("run started", "execution", x.spec.ExecutionID, "provider", x.spec.Provider, "pid", pid)
	if err := r.saveRecord(x.spec.ExecutionID, runRecord{Spec: x.spec, Simulated: x.name.Simulated, PID: pid, Started: processStart(pid)}); err != nil {
		r.log.Warn("cannot store the run record", "error", err)
	}
	if err := r.emit(x.ctx, r.execEvent(x, "running", event.Execution{Status: event.StatusRunning, Cwd: cwd})); err != nil {
		r.log.Error("cannot store an event", "error", err)
	}

	r.converse(x, stdin, proc, parser)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stopped, waitErr := r.supervise(x, pid, exited)
	out.flush()
	r.endInput(x, stopped)

	res := r.result(x, parser.Outcome(), stopped, cmd.ProcessState, waitErr, tail)
	end := r.newEvent(x, event.SessionEnded, "session:end:run:"+x.spec.ExecutionID.String())
	end.Source = event.SourceProcess
	end.Summary = "The provider process ended"
	end.SetPayload(event.Session{Status: event.SessionEndedSt, EndReason: "process exited"})
	if err := r.emit(x.ctx, end); err != nil {
		r.log.Error("cannot store an event", "error", err)
	}
	return res
}

// supervise waits for the process and stops it on request or at the time limit:
// first an interrupt, then a termination signal, then a kill.
func (r *runner) supervise(x *run, pid int, exited <-chan error) (stopped string, err error) {
	var limit <-chan time.Time
	if x.spec.MaxDurationSec > 0 {
		t := time.NewTimer(time.Duration(x.spec.MaxDurationSec) * time.Second)
		defer t.Stop()
		limit = t.C
	}
	select {
	case err = <-exited:
		return "", err
	case stopped = <-x.stop:
	case <-limit:
		stopped = stopTimeout
	}
	graceInt, graceTerm := r.graceInt, r.graceTerm
	if stopped == stopShutdown {
		graceInt, graceTerm = min(graceInt, 3*time.Second), min(graceTerm, 2*time.Second)
	}
	r.log.Info("stopping a run", "execution", x.spec.ExecutionID, "reason", stopped)
	defer func() { _ = killGroup(pid) }() // children that outlived the provider
	_ = interrupt(pid)
	select {
	case err = <-exited:
		return stopped, err
	case <-time.After(graceInt):
	}
	_ = terminateGroup(pid)
	select {
	case err = <-exited:
		return stopped, err
	case <-time.After(graceTerm):
	}
	_ = killGroup(pid)
	return stopped, <-exited
}

func (r *runner) result(x *run, o contracts.Outcome, stopped string, ps *os.ProcessState, waitErr error, tail *tailWriter) event.Execution {
	res := event.Execution{Result: o.Result, Error: o.Error, EstimatedCostUSD: o.EstimatedCostUSD}
	exit := -1
	if ps != nil {
		if exit = ps.ExitCode(); exit >= 0 {
			res.ExitCode = &exit
		}
	}
	if o.Reported {
		res.ProviderOutcome = "error"
		if o.Success {
			res.ProviderOutcome = "success"
		}
	}
	switch {
	case stopped != "":
		res.Status = stopped
		res.Reason = map[string]string{
			stopCancel:   "Cancelled from Mission Control",
			stopTimeout:  fmt.Sprintf("The time limit of %d seconds was reached", x.spec.MaxDurationSec),
			stopShutdown: "The collector was shut down during the run",
			stopTool:     "The agent used a tool in a run that has none",
		}[stopped]
	case o.Reported && o.Success && exit == 0:
		res.Status = event.StatusCompleted
	case o.Interrupted:
		res.Status, res.Reason = event.ExecInterrupted, "The provider reported an interruption"
	default:
		res.Status = event.StatusFailed
		switch {
		case !o.Reported:
			res.Reason = "The provider ended without a final result"
		case o.Success:
			res.Reason = "The provider reported success but the process failed"
		default:
			res.Reason = "The provider reported an error"
		}
		if ps == nil && waitErr != nil {
			res.Reason += ": " + waitErr.Error()
		}
		if t := redact.Cut(r.red.Text(tail.String()), stderrTail); t != "" {
			res.Error = strings.TrimSpace(res.Error + "\n" + t)
		}
	}
	return res
}

// line handles one line of provider output.
func (r *runner) line(x *run, p contracts.RunParser, b []byte) {
	events, err := p.ParseLine(x.ctx, b)
	if c, ok := p.(contracts.Conversation); ok {
		defer r.signals(x, c)
	}
	if s, ok := p.(contracts.ModeSwitcher); ok {
		defer r.answers(x, s)
	}
	if err != nil {
		r.log.Debug("unreadable line in the provider output", "execution", x.spec.ExecutionID, "error", err)
	}
	if len(events) == 0 {
		return
	}
	for i := range events {
		if t := events[i].Type; x.spec.Isolated && (t == event.ToolStarted || t == event.CommandStarted) {
			r.log.Error("a run without tools used one; it is stopped", "execution", x.spec.ExecutionID)
			x.requestStop(stopTool)
		}
		events[i].ExecutionID = event.Ptr(x.spec.ExecutionID)
		if events[i].TaskID == nil {
			events[i].TaskID = event.Ptr(x.spec.TaskID)
		}
		if x.spec.Worktree != "" && x.base == "" && (events[i].Type == event.SessionStarted || events[i].Type == event.SessionUpdated) {
			events = append(events, r.enterWorktree(x, events[i])...)
		}
	}
	if err := r.emit(x.ctx, events...); err != nil {
		r.log.Error("cannot store events of a run", "error", err)
	}
}

// enterWorktree records the directory the provider reports for its new worktree. It
// is used for the diff only if it is inside the allowed roots too.
func (r *runner) enterWorktree(x *run, e event.Event) []event.Event {
	var s event.Session
	if e.DecodePayload(&s) != nil || s.Cwd == "" {
		return nil
	}
	rules := r.rules()
	dir, err := rules.resolve(s.Cwd)
	if err != nil || dir == x.cwd {
		return nil
	}
	x.cwd = dir
	x.base, x.dirty = gitStart(x.ctx, dir)
	return []event.Event{r.execEvent(x, "worktree", event.Execution{Status: event.StatusRunning, Cwd: dir})}
}

func gitStart(ctx context.Context, dir string) (head string, dirty bool) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	if head = gitinfo.Head(ctx, dir); head == "" {
		return "", false
	}
	out, err := gitinfo.Run(ctx, dir, 1024, append(gitinfo.NoFilters(ctx, dir), "status", "--porcelain", "--untracked-files=normal")...)
	return head, err == nil && len(out) > 0
}

// cancel stops a run. It reports false if the run is not here.
func (r *runner) cancel(id uuid.UUID) bool {
	x := r.get(id)
	if x == nil {
		return false
	}
	x.requestStop(stopCancel)
	return true
}

// close stops all runs and waits until they are reported.
func (r *runner) close() {
	r.mu.Lock()
	r.closing = true
	var all []*run
	for _, x := range r.active {
		all = append(all, x)
	}
	r.mu.Unlock()
	for _, x := range all {
		x.requestStop(stopShutdown)
	}
	for _, x := range all {
		<-x.finished
	}
}

// lineWriter calls line for every complete line. Lines over max are skipped.
type lineWriter struct {
	max  int
	line func([]byte)
	buf  []byte
	skip bool
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part, p = p[:i], p[i+1:]
		} else {
			p = nil
		}
		if !w.skip && len(w.buf)+len(part) > w.max {
			w.skip, w.buf = true, nil
		}
		if !w.skip {
			w.buf = append(w.buf, part...)
		}
		if i >= 0 {
			w.flush()
		}
	}
	return n, nil
}

func (w *lineWriter) flush() {
	if b := bytes.TrimSpace(w.buf); len(b) > 0 && !w.skip {
		w.line(b)
	}
	w.buf, w.skip = w.buf[:0], false
}

// tailWriter keeps the end of the output.
type tailWriter struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p[max(0, len(p)-t.max):]...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return len(p), nil
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.ToValidUTF8(strings.TrimSpace(string(t.b)), "")
	if len(s) > stderrTail {
		s = strings.ToValidUTF8(s[len(s)-stderrTail:], "")
	}
	return s
}
