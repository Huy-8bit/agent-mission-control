// Package mock is a provider without a model. It plays a scripted session and runs a
// scripted process, so that everything can be tried and tested without a
// subscription. All its events are marked as simulated.
package mock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/risk"
	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

const ID = "mock"

// Config is providers.mock in collector.json.
type Config struct {
	Enabled bool    `json:"enabled"` // default false
	Seed    int64   `json:"seed,omitempty"`
	Speed   float64 `json:"speed,omitempty"` // 1 plays the scenario in about 40 seconds
	Repeat  bool    `json:"repeat,omitempty"`
	Silent  bool    `json:"silent,omitempty"` // no scenario, managed runs only
}

type Adapter struct{ cfg Config }

// New returns nil if the provider is switched off.
func New(raw json.RawMessage) (*Adapter, error) {
	var c Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, fmt.Errorf("providers.%s: %w", ID, err)
		}
	}
	if !c.Enabled {
		return nil, nil
	}
	if c.Speed <= 0 {
		c.Speed = 1
	}
	return &Adapter{cfg: c}, nil
}

func (a *Adapter) Descriptor() contracts.Descriptor {
	caps := map[contracts.Capability]contracts.CapabilityInfo{}
	for _, c := range contracts.AllCapabilities {
		caps[c] = contracts.CapabilityInfo{Level: contracts.Full, Note: "Simulated"}
	}
	caps[contracts.SessionPause] = contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "There is no pause in the adapter contract"}
	caps[contracts.HistoryImport] = contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "There is no history"}
	caps[contracts.PlanUsageReporting] = contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "There is no plan"}
	caps[contracts.SubagentMessages] = contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "Only the main agent takes messages"}
	caps[contracts.Worktrees] = contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "The simulated agent works in the folder itself"}
	caps[contracts.RunTools] = contracts.CapabilityInfo{Level: contracts.Full, Note: "Simulated: the words \"call tool SERVER.TOOL {arguments}\" in a prompt call a tool"}
	caps[contracts.AgentDefinitions] = contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "The script takes no sub-agent definitions"}
	for _, c := range []contracts.Capability{contracts.ImageInput, contracts.DocumentInput} {
		caps[c] = contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "Every file is given as a copy on the machine"}
	}
	return contracts.Descriptor{ID: ID, Name: "Mock (simulated)", Simulated: true, Capabilities: caps,
		ExecutionModes: []contracts.ExecutionMode{
			{ID: "manual", Name: "Ask", Description: "A prompt with the word \"approve\" waits for your decision"},
			{ID: "auto", Name: "Automatic", Description: "Never asks"},
		}}
}

func (a *Adapter) Status(context.Context) contracts.Status {
	return contracts.Status{Installed: true, Version: "simulated", Detail: "Scripted data, no model"}
}

func newEvent(env contracts.Env, ext, agent, source string, at time.Time, t event.Type, key, summary string, payload any) event.Event {
	s := event.SessionID(ID, env.MachineID, ext)
	e := event.Event{
		EventID: event.ID(s, key), SchemaVersion: event.SchemaVersion, Type: t, Timestamp: at.UTC(), Provider: ID,
		MachineID: env.MachineID, SessionID: &s, AgentID: event.Ptr(event.AgentID(s, agent)),
		External: event.External{Session: ext, Agent: agent}, Source: source, Basis: event.Reported,
		Severity: event.Info, Simulated: true, Summary: summary,
	}
	e.SetPayload(payload)
	return e
}

// hookBody is what the scripted process sends to its permission hook.
type hookBody struct {
	Event     string         `json:"hook_event_name"`
	SessionID string         `json:"session_id"`
	Cwd       string         `json:"cwd"`
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
}

const permissionEvent = "PermissionRequest"

func request(env contracts.Env, in contracts.HookInput) (*event.Event, error) {
	var h hookBody
	if err := json.Unmarshal(in.Body, &h); err != nil {
		return nil, fmt.Errorf("hook input: %w", err)
	}
	if h.SessionID == "" {
		return nil, errors.New("hook input has no session_id")
	}
	if h.Event != permissionEvent {
		return nil, nil
	}
	s := event.SessionID(ID, env.MachineID, h.SessionID)
	id := event.ID(s, "approval:"+h.ToolName+":"+strconv.FormatInt(in.ReceivedAt.UnixNano(), 10))
	cmd, _ := h.ToolInput["command"].(string)
	action, kind := h.ToolName+": "+cmd, "command"
	if strings.HasPrefix(h.ToolName, "mcp__") {
		cmd, action, kind = h.ToolName, h.ToolName, "mcp"
	}
	e := newEvent(env, h.SessionID, "", event.SourceMock, in.ReceivedAt, event.ApprovalRequested, "approval:"+id.String()+":requested",
		"Approval requested: "+cmd, event.ApprovalRequest{ApprovalID: id, ToolName: h.ToolName, Action: action,
			Input: h.ToolInput, Risk: risk.Assess(kind, cmd, "", h.Cwd)})
	e.Severity = event.Warn
	return &e, nil
}

func (a *Adapter) NormalizeHook(_ context.Context, env contracts.Env, in contracts.HookInput) ([]event.Event, error) {
	e, err := request(env, in)
	if e == nil || err != nil {
		return nil, err
	}
	return []event.Event{*e}, nil
}

func (a *Adapter) ApprovalFromHook(_ context.Context, env contracts.Env, in contracts.HookInput) (*event.Event, error) {
	return request(env, in)
}

type answer struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

func (a *Adapter) EncodeDecision(status, reason string) []byte {
	if status != event.ApprovalApproved && status != event.ApprovalRejected && status != event.ApprovalWithdrawn {
		return nil
	}
	b, _ := json.Marshal(answer{Decision: status, Reason: reason})
	return b
}

// Watch plays the scenario. Each start of the collector plays a new session.
func (a *Adapter) Watch(ctx context.Context, env contracts.Env, state contracts.StateStore, emit contracts.Emit) error {
	if a.cfg.Silent {
		<-ctx.Done()
		return nil
	}
	for {
		n := int64(0)
		if v, ok := state.Get("played"); ok {
			n, _ = strconv.ParseInt(v, 10, 64)
		}
		if err := state.Set("played", strconv.FormatInt(n+1, 10)); err != nil {
			return err
		}
		for _, e := range Scenario(env, a.cfg.Seed+n, time.Now(), a.cfg.Speed) {
			if !wait(ctx, time.Until(e.Timestamp)) {
				return nil
			}
			if err := emit(ctx, e); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		}
		if !a.cfg.Repeat {
			<-ctx.Done()
			return nil
		}
		if !wait(ctx, time.Duration(float64(20*time.Second)/a.cfg.Speed)) {
			return nil
		}
	}
}

func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// script builds a scenario.
type script struct {
	env   contracts.Env
	ext   string
	at    time.Time
	speed float64
	tools int
	msgs  int
	out   []event.Event
}

func (s *script) add(agent string, t event.Type, key, summary string, payload any) *event.Event {
	s.out = append(s.out, newEvent(s.env, s.ext, agent, event.SourceMock, s.at, t, key, summary, payload))
	return &s.out[len(s.out)-1]
}

func (s *script) pause(seconds float64) {
	s.at = s.at.Add(time.Duration(seconds / s.speed * float64(time.Second)))
}

func ptr[T any](v T) *T { return &v }

func (s *script) usage(agent string, in, out int64) {
	s.msgs++
	key := fmt.Sprintf("msg_%s_%d", s.ext[:8], s.msgs)
	s.add(agent, event.UsageUpdated, "usage:"+key, "", event.Usage{Key: key, Scope: "message", Model: "mock-1",
		InputTokens: in, OutputTokens: out, CacheReadTokens: 10 * in})
}

func (s *script) say(agent, text string) {
	s.msgs++
	s.add(agent, event.MessageAssistant, fmt.Sprintf("say:%d", s.msgs), text, event.Message{Text: text})
}

type call struct {
	name, kind, summary string
	command             string
	seconds             float64
	output              string
	exit                *int
	failure             string
	file                *event.File
	child               string
}

// begin and end of a tool call; between them other agents may work.
func (s *script) begin(agent string, c call) (end func()) {
	s.tools++
	id := fmt.Sprintf("tool_%s_%d", s.ext[:8], s.tools)
	t := event.Tool{Name: c.name, Kind: c.kind, InputSummary: c.summary}
	if c.command != "" {
		t.InputSummary = c.command
		t.Command = &event.Command{Command: c.command, Cwd: root}
	}
	s.add(agent, event.ToolStarted, "tool:"+id+":start", c.name+": "+t.InputSummary, t).External.ToolCall = id
	began := s.at
	return func() {
		s.pause(c.seconds)
		typ := event.ToolCompleted
		t.DurationMS, t.OutputExcerpt, t.ChildAgent = ptr(s.at.Sub(began).Milliseconds()), c.output, c.child
		if t.Command != nil {
			t.Command.ExitCode = c.exit
		}
		if c.failure != "" {
			typ, t.Status, t.Error = event.ToolFailed, event.StatusFailed, c.failure
		}
		s.add(agent, typ, "tool:"+id+":end", c.name+": "+t.InputSummary, t).External.ToolCall = id
		if c.file != nil {
			ft := event.FileModified
			if c.file.Change == "read" {
				ft = event.FileRead
			}
			s.add(agent, ft, "file:"+id, c.file.Change+" "+c.file.Path, *c.file).External.ToolCall = id
		}
	}
}

func (s *script) tool(agent string, c call) { s.begin(agent, c)() }

func (s *script) spawn(parent, id, kind, name, assignment string) {
	s.tool(parent, call{name: "Agent", kind: "agent", summary: name, seconds: 0.2, child: id})
	e := s.add(id, event.AgentStarted, "agent:"+id+":start", "Agent started: "+name,
		event.Agent{Name: name, AgentType: kind, Description: assignment, Model: "mock-1", Status: event.StatusRunning})
	e.ParentAgentID = event.Ptr(event.AgentID(*e.SessionID, parent))
}

func (s *script) finish(id, result, failure string) {
	if failure != "" {
		s.add(id, event.AgentFailed, "agent:"+id+":end", "Agent failed", event.Agent{Status: event.StatusFailed, Error: failure}).Severity = event.Error
		return
	}
	s.add(id, event.AgentCompleted, "agent:"+id+":end", "Agent completed", event.Agent{Status: event.StatusCompleted, Result: result})
}

const root = "/demo/webshop"

// Scenario returns one session: nested agents three deep, two agents in parallel, a
// failing command, an agent that fails, an approval, file changes and token usage.
// The same arguments give the same events.
func Scenario(env contracts.Env, seed int64, start time.Time, speed float64) []event.Event {
	if speed <= 0 {
		speed = 1
	}
	s := &script{env: env, at: start, speed: speed, ext: uuid.NewSHA1(uuid.NameSpaceOID, fmt.Appendf(nil, "mock-session-%d", seed)).String()}
	repo := &event.Repository{Kind: "git", Root: root, Name: "webshop", Branch: "feature/discounts"}
	n := func(id string) string { return id + "-" + s.ext[:4] }
	lead, build, test, review := n("lead"), n("builder"), n("tester"), n("reviewer")

	s.add("", event.SessionStarted, "session:start", "Session started", event.Session{Status: event.SessionIdle, Title: "Add discount codes",
		Cwd: root, Repository: repo, Model: "mock-1", PermissionMode: "manual", Entrypoint: "mock", StartReason: "startup"})
	s.add("", event.AgentStarted, "agent:main:start", "Main agent", event.Agent{IsMain: true, Role: "main", Model: "mock-1", Status: event.StatusIdle})
	s.pause(1)
	prompt := "Add discount codes to the checkout, with tests, and have the change reviewed."
	s.add("", event.MessageUser, "prompt:1", prompt, event.Message{Text: prompt})
	s.add("", event.SessionUpdated, "session:active:1", "", event.Session{Status: event.SessionActive})
	s.add("", event.AgentUpdated, "agent:main:running:1", "", event.Agent{Status: event.StatusRunning, IsMain: true})
	s.pause(1)
	s.tool("", call{name: "Read", kind: "file_read", summary: root + "/checkout.go", seconds: 0.5, file: &event.File{Path: root + "/checkout.go", Change: "read"}})
	s.usage("", 1200, 180)
	s.say("", "I will have one agent lead the implementation and another one review the current pricing code at the same time.")

	parent := event.SessionTaskID(event.SessionID(ID, env.MachineID, s.ext))
	task := func(id, title string, t event.Type, verb string) {
		e := s.add("", t, "task:"+id+":"+verb, "Task "+verb+": "+title, event.Task{Title: title, ParentTaskID: &parent})
		e.TaskID, e.External.Task = event.Ptr(event.ProviderTaskID(*e.SessionID, id)), id
	}
	task("1", "Implement discount codes", event.TaskCreated, "created")
	task("2", "Review pricing", event.TaskCreated, "created")
	s.spawn("", lead, "general-purpose", "Implementation lead", "Implement discount codes in the checkout and make sure that the tests pass.")
	s.spawn("", review, "reviewer", "Pricing review", "Review the pricing code for rounding errors.")
	s.pause(1)
	grep := s.begin(review, call{name: "Grep", kind: "search", summary: "Round(", seconds: 1, output: "pricing.go\ncheckout.go"})
	s.spawn(lead, build, "general-purpose", "Builder", "Write the discount code logic.")
	grep()
	s.usage(review, 2100, 90)
	s.tool(build, call{name: "Write", kind: "file_write", summary: root + "/discount.go", seconds: 2, file: &event.File{
		Path: root + "/discount.go", Change: "created", Added: ptr(3), Removed: ptr(0),
		Patch: "@@ -0,0 +1,3 @@\n+package shop\n+\n+func Discount(total, percent int) int { return total * percent / 100 }\n"}})
	s.usage(build, 3400, 620)
	s.spawn(build, test, "general-purpose", "Tester", "Write and run the tests of the discount code logic.")
	s.pause(1)
	s.tool(test, call{name: "Bash", kind: "command", command: "go test ./...", seconds: 3, exit: ptr(1), failure: "Exit code 1\n--- FAIL: TestDiscount (0.00s)\n    discount_test.go:9: got 0, want 5"})
	s.usage(test, 1500, 210)
	s.tool(test, call{name: "Edit", kind: "file_write", summary: root + "/discount.go", seconds: 1, file: &event.File{
		Path: root + "/discount.go", Change: "modified", Added: ptr(1), Removed: ptr(1),
		Patch: "@@ -3,1 +3,1 @@\n-func Discount(total, percent int) int { return total * percent / 100 }\n+func Discount(total, percent int) int { return (total*percent + 50) / 100 }\n"}})
	s.tool(test, call{name: "Bash", kind: "command", command: "go test ./...", seconds: 3, exit: ptr(0), output: "ok  \twebshop\t0.412s"})
	s.finish(test, "All tests pass after a rounding fix.", "")
	s.tool(review, call{name: "WebFetch", kind: "web", summary: "https://example.com/rounding", seconds: 2, failure: "The page could not be loaded"})
	s.finish(review, "", "The reference page could not be loaded")
	s.finish(build, "The discount code logic is ready.", "")

	push := "git push origin feature/discounts"
	id := event.ID(event.SessionID(ID, env.MachineID, s.ext), "approval:1")
	end := s.begin(lead, call{name: "Bash", kind: "command", command: push, seconds: 1, exit: ptr(0), output: "To example.com:demo/webshop.git"})
	s.add(lead, event.ApprovalRequested, "approval:1:requested", "Approval requested: Bash: "+push, event.ApprovalRequest{ApprovalID: id,
		ToolName: "Bash", Action: "Bash: " + push, Input: map[string]any{"command": push}, Risk: risk.Assess("command", push, "", root)}).Severity = event.Warn
	s.add("", event.SessionUpdated, "session:waiting:1", "", event.Session{Status: event.SessionWaiting, WaitingFor: "permission for Bash"})
	s.pause(6)
	resolved := s.add(lead, event.ApprovalResolved, "approval:1:resolved", "Answered in the provider: Bash",
		event.ApprovalResolution{ApprovalID: id, Status: event.ApprovalExternal})
	resolved.Basis = event.Inferred
	s.add("", event.SessionUpdated, "session:active:2", "", event.Session{Status: event.SessionActive})
	end()
	s.usage(lead, 5200, 340)
	s.finish(lead, "Discount codes are implemented and pushed.", "")
	task("1", "Implement discount codes", event.TaskCompleted, "completed")
	s.pause(1)
	s.usage("", 2600, 260)
	s.say("", "Discount codes are in place and tested. The review did not finish: its reference page could not be loaded.")
	s.add("", event.SessionUpdated, "session:idle:1", "", event.Session{Status: event.SessionIdle})
	s.add("", event.AgentUpdated, "agent:main:idle:1", "", event.Agent{Status: event.StatusIdle, IsMain: true})
	s.pause(5)
	s.add("", event.SessionEnded, "session:end", "Session ended", event.Session{Status: event.SessionEndedSt, EndReason: "exit"})
	return s.out
}

// firstWords is used for titles.
func firstWords(s string, n int) string {
	f := strings.Fields(s)
	return strings.Join(f[:min(n, len(f))], " ")
}
