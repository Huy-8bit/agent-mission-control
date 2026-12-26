package mock

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// message is one line of output of the scripted process.
type message struct {
	Type        string       `json:"type"` // init, text, tool_start, tool_end, file, usage, result
	At          time.Time    `json:"at"`
	Session     string       `json:"session"`
	Cwd         string       `json:"cwd,omitempty"`
	Text        string       `json:"text,omitempty"`
	ID          string       `json:"id,omitempty"`
	Tool        *event.Tool  `json:"tool,omitempty"`
	File        *event.File  `json:"file,omitempty"`
	Usage       *event.Usage `json:"usage,omitempty"`
	OK          bool         `json:"ok,omitempty"`
	Interrupted bool         `json:"interrupted,omitempty"`
	Error       string       `json:"error,omitempty"`
	Cost        *float64     `json:"cost,omitempty"`
}

// Prepare starts "amc mock-agent" from the same binary as the hooks.
func (a *Adapter) Prepare(_ context.Context, env contracts.Env, spec contracts.ExecSpec, hooks contracts.RunHooks) (contracts.Process, contracts.RunParser, error) {
	if len(hooks.Command) == 0 {
		return contracts.Process{}, nil, errors.New("the hook command is missing")
	}
	if spec.Worktree != "" {
		return contracts.Process{}, nil, errors.New("the mock provider has no worktrees")
	}
	cmd, err := json.Marshal(hooks.Command)
	if err != nil {
		return contracts.Process{}, nil, err
	}
	args := []string{"mock-agent", "--session", spec.ExternalSessionID, "--mode", spec.PermissionMode, "--hook", string(cmd)}
	if spec.Resume {
		args = append(args, "--resume")
	}
	p := &parser{env: env, spec: spec}
	in, files, err := p.Encode(contracts.Message{ID: spec.ExecutionID, Text: spec.Prompt, Attachments: spec.Attachments})
	return contracts.Process{Path: hooks.Command[0], Args: args, Dir: spec.Cwd, Stdin: in, KeepOpen: true, Files: files}, p, err
}

// input is one line for the scripted process.
type input struct {
	ID    uuid.UUID `json:"id"`
	Text  string    `json:"text"`
	Files []string  `json:"files,omitempty"`
}

func (p *parser) Encode(m contracts.Message) ([]byte, []event.FileDelivery, error) {
	in := input{ID: m.ID, Text: m.Text}
	var files []event.FileDelivery
	for _, a := range m.Attachments {
		in.Files = append(in.Files, a.Path)
		files = append(files, event.FileDelivery{AttachmentID: a.ID, Status: event.DeliveryDelivered, Mechanism: contracts.FileReference})
	}
	b, err := json.Marshal(in)
	return append(b, '\n'), files, err
}

func (p *parser) Signals() (confirmed []uuid.UUID, turn bool) {
	confirmed, turn = p.confirmed, p.turn
	p.confirmed, p.turn = nil, false
	return confirmed, turn
}

type parser struct {
	env  contracts.Env
	spec contracts.ExecSpec
	n    int
	out  contracts.Outcome

	confirmed []uuid.UUID
	turn      bool
}

func (p *parser) Outcome() contracts.Outcome { return p.out }

func (p *parser) ParseLine(_ context.Context, line []byte) ([]event.Event, error) {
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		return nil, err
	}
	p.n++
	run := p.spec.ExecutionID.String()
	ev := func(t event.Type, key, summary string, payload any) event.Event {
		e := newEvent(p.env, p.spec.ExternalSessionID, "", event.SourceMock, m.At, t, key, summary, payload)
		e.External.ToolCall = m.ID
		return e
	}
	seq := run + ":" + strconv.Itoa(p.n)
	switch m.Type {
	case "init":
		s := event.Session{Status: event.SessionActive, Cwd: m.Cwd, Model: "mock-1", PermissionMode: p.spec.PermissionMode, Entrypoint: "mock",
			Title: "Simulated: " + firstWords(p.spec.Prompt, 8)}
		if p.env.Repository != nil {
			s.Repository = p.env.Repository(context.Background(), m.Cwd)
		}
		if p.spec.Resume {
			return []event.Event{ev(event.SessionUpdated, "session:resume:"+run, "Session resumed", s)}, nil
		}
		return []event.Event{ev(event.SessionStarted, "session:start", "Session started", s),
			ev(event.AgentStarted, "agent:main:start", "Main agent", event.Agent{IsMain: true, Role: "main", Model: "mock-1", Status: event.StatusRunning}),
			ev(event.MessageUser, "prompt:"+run, firstWords(p.spec.Prompt, 20), event.Message{Text: p.spec.Prompt})}, nil
	case "ack":
		id, err := uuid.Parse(m.ID)
		if err != nil {
			return nil, err
		}
		p.confirmed = append(p.confirmed, id)
		if id == p.spec.ExecutionID {
			return nil, nil
		}
		m.ID = ""
		return []event.Event{ev(event.MessageUser, "live:"+id.String(), firstWords(m.Text, 20), event.Message{Text: m.Text})}, nil
	case "text":
		return []event.Event{ev(event.MessageAssistant, "say:"+seq, firstWords(m.Text, 20), event.Message{Text: m.Text})}, nil
	case "tool_start":
		return []event.Event{ev(event.ToolStarted, "tool:"+m.ID+":start", m.Tool.Name+": "+m.Tool.InputSummary, m.Tool)}, nil
	case "tool_end":
		t := event.ToolCompleted
		if m.Tool.Status != "" {
			t = event.ToolFailed
		}
		return []event.Event{ev(t, "tool:"+m.ID+":end", m.Tool.Name+": "+m.Tool.InputSummary, m.Tool)}, nil
	case "file":
		return []event.Event{ev(event.FileModified, "file:"+m.ID, m.File.Change+" "+m.File.Path, m.File)}, nil
	case "usage":
		return []event.Event{ev(event.UsageUpdated, "usage:"+m.Usage.Key, "", m.Usage)}, nil
	case "result":
		p.turn = true
		p.out = contracts.Outcome{Reported: true, Success: m.OK, Interrupted: m.Interrupted, Result: m.Text, Error: m.Error, EstimatedCostUSD: m.Cost}
		return []event.Event{ev(event.AgentUpdated, "agent:main:idle:"+run, "", event.Agent{Status: event.StatusIdle, IsMain: true}),
			ev(event.UsageUpdated, "usage:run:"+run, "", event.Usage{Key: "run:" + run, Scope: "run", Model: "mock-1", EstimatedCostUSD: m.Cost})}, nil
	}
	return nil, nil
}

var sleepWord = regexp.MustCompile(`(?i)\bsleep\s+(\d{1,4})\b`)

// Agent is the scripted process. Words in the prompt choose what it does: "fail",
// "approve", "write", "sleep N", "stubborn" (ignores polite signals). It prints JSON
// lines and returns the exit code.
func Agent(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var session, mode string
	var hook []string
	resume := false
	for i := 0; i < len(args); i++ {
		next := func() string {
			if i++; i < len(args) {
				return args[i]
			}
			return ""
		}
		switch args[i] {
		case "--session":
			session = next()
		case "--mode":
			mode = next()
		case "--hook":
			if err := json.Unmarshal([]byte(next()), &hook); err != nil {
				fmt.Fprintln(stderr, "mock-agent: --hook must be a JSON array")
				return 2
			}
		case "--resume":
			resume = true
		}
	}
	if session == "" {
		fmt.Fprintln(stderr, "mock-agent: --session is required")
		return 2
	}
	lines := bufio.NewReader(stdin)
	read := func() (in input, err error) {
		b, err := lines.ReadBytes('\n')
		if len(b) > 0 {
			err = json.Unmarshal(b, &in)
		}
		return in, err
	}
	begin, err := read()
	if err != nil {
		fmt.Fprintln(stderr, "mock-agent: the input is not valid:", err)
		return 2
	}
	prompt := strings.ToLower(begin.Text)
	has := func(w string) bool { return strings.Contains(prompt, w) }

	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for s := range sig {
			if has("stubborn") {
				continue
			}
			if s == syscall.SIGTERM {
				os.Exit(143)
			}
			cancel()
		}
	}()

	enc := json.NewEncoder(stdout)
	say := func(m message) {
		m.At, m.Session = time.Now().UTC(), session
		_ = enc.Encode(m)
	}
	inbox := make(chan input)
	go func() {
		defer close(inbox)
		for {
			in, err := read()
			if err != nil {
				return
			}
			inbox <- in
		}
	}()
	take := func(in input) {
		say(message{Type: "ack", ID: in.ID.String(), Text: in.Text})
		for _, f := range in.Files {
			b, err := os.ReadFile(f)
			if err != nil {
				say(message{Type: "text", Text: "The file cannot be read: " + err.Error()})
				continue
			}
			say(message{Type: "text", Text: fmt.Sprintf("Read %s, %d bytes.", filepath.Base(f), len(b))})
		}
	}
	cwd, _ := os.Getwd()
	n := 0
	unique := strconv.FormatInt(time.Now().UnixNano(), 36)
	tool := func(name, kind, summary, command string, work func(t *event.Tool)) {
		n++
		id := fmt.Sprintf("mock_%s_%d", unique, n)
		t := &event.Tool{Name: name, Kind: kind, InputSummary: summary}
		if command != "" {
			t.InputSummary, t.Command = command, &event.Command{Command: command, Cwd: cwd}
		}
		say(message{Type: "tool_start", ID: id, Tool: t})
		began := time.Now()
		work(t)
		t.DurationMS = ptr(time.Since(began).Milliseconds())
		say(message{Type: "tool_end", ID: id, Tool: t})
	}
	write := func() {
		path := filepath.Join(cwd, "mock-output.txt")
		tool("Write", "file_write", path, "", func(t *event.Tool) {
			if err := os.WriteFile(path, []byte("Written by the mock provider.\n"), 0o644); err != nil {
				t.Status, t.Error = event.StatusFailed, err.Error()
				return
			}
			say(message{Type: "file", ID: fmt.Sprintf("mock_%s_%d", unique, n), File: &event.File{Path: path, Change: "created",
				Added: ptr(1), Removed: ptr(0), Patch: "@@ -0,0 +1,1 @@\n+Written by the mock provider.\n"}})
		})
	}
	cost := 0.0

	say(message{Type: "init", Cwd: cwd})
	take(begin)
	if resume {
		say(message{Type: "text", Text: "Continuing the simulated session."})
	} else {
		say(message{Type: "text", Text: "This is a simulated run. No model is involved."})
	}
	say(message{Type: "usage", Usage: &event.Usage{Key: "mock_" + unique, Scope: "message", Model: "mock-1", InputTokens: 100, OutputTokens: 20}})
	result := "The simulated run is complete."
	if has("approve") {
		denied := ""
		if mode != "auto" {
			denied = ask(ctx, hook, session, cwd)
		}
		if denied == "" {
			write()
			result = "The action was approved and done."
		} else {
			tool("Bash", "command", "", "touch mock-output.txt", func(t *event.Tool) { t.Status, t.Error = event.StatusDenied, denied })
			result = "The action was not approved: " + denied
		}
	}
	if has("write") {
		write()
	}
	if m := sleepWord.FindStringSubmatch(prompt); m != nil {
		sec, _ := strconv.Atoi(m[1])
		tool("Bash", "command", "", "sleep "+m[1], func(t *event.Tool) {
			end := time.NewTimer(time.Duration(sec) * time.Second)
			defer end.Stop()
			messages := inbox
			for {
				select {
				case <-end.C:
					return
				case <-ctx.Done():
					t.Status = event.StatusCancelled
					return
				case in, ok := <-messages:
					if !ok {
						messages = nil
						continue
					}
					take(in)
					result = "The simulated run is complete. It also got: " + in.Text
				}
			}
		})
	}
	if ctx.Err() != nil { // like the real CLI: exit code 0 after an interrupt
		say(message{Type: "result", Interrupted: true, Error: "interrupted", Cost: &cost})
		return 0
	}
	if has("fail") {
		tool("Bash", "command", "", "make test", func(t *event.Tool) {
			t.Status, t.Error, t.Command.ExitCode = event.StatusFailed, "Exit code 2", ptr(2)
		})
		fmt.Fprintln(stderr, "mock-agent: simulated failure")
		say(message{Type: "result", Error: "simulated failure", Cost: &cost})
		return 1
	}
	say(message{Type: "text", Text: result})
	say(message{Type: "result", OK: true, Text: result, Cost: &cost})
	for {
		select {
		case <-ctx.Done():
			return 0
		case in, ok := <-inbox:
			if !ok {
				return 0
			}
			take(in)
			say(message{Type: "result", OK: true, Text: "It also got: " + in.Text, Cost: &cost})
		}
	}
}

// ask runs the permission hook. It returns why the action is denied, or "".
func ask(ctx context.Context, hook []string, session, cwd string) string {
	if len(hook) == 0 {
		return "no permission hook"
	}
	body, _ := json.Marshal(hookBody{Event: permissionEvent, SessionID: session, Cwd: cwd, ToolName: "Bash",
		ToolInput: map[string]any{"command": "touch mock-output.txt"}})
	cmd := exec.CommandContext(ctx, hook[0], hook[1:]...)
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.Output()
	var a answer
	if err != nil || json.Unmarshal(out, &a) != nil {
		return "no decision"
	}
	if a.Decision == event.ApprovalApproved {
		return ""
	}
	if a.Reason != "" {
		return a.Reason
	}
	return "rejected"
}
