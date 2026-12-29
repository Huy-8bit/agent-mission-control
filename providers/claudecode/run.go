package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/assistant"
	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

const defaultApprovalTimeout = 300

// waitForAgents is the longest time in milliseconds that a run waits for its background agents
// after the main agent ended its turn; 0 is without an end. The default of Claude Code is ten
// minutes. It then drops their work and ends with success. A person can stop a run, and a task
// can have a time limit.
const waitForAgents = "CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS"

// Prepare builds the command line of one managed run. The hooks go into a private
// settings file for this run; the user's settings are not touched.
func (a *Adapter) Prepare(_ context.Context, env contracts.Env, spec contracts.ExecSpec, hooks contracts.RunHooks) (contracts.Process, contracts.RunParser, error) {
	fail := func(err error) (contracts.Process, contracts.RunParser, error) { return contracts.Process{}, nil, err }
	if !slices.ContainsFunc(a.Descriptor().ExecutionModes, func(m contracts.ExecutionMode) bool { return m.ID == spec.PermissionMode }) {
		return fail(fmt.Errorf("permission mode %q is not offered", spec.PermissionMode))
	}
	if spec.ExternalSessionID == "" {
		return fail(errors.New("the session ID is missing"))
	}
	path, err := a.find()
	if err != nil {
		return fail(err)
	}
	wait := spec.ApprovalTimeoutSec
	if wait <= 0 {
		wait = defaultApprovalTimeout
	}
	own := map[string]any{"hooks": managedHooks(ShellCommand(hooks.Command), wait+30)}
	if !spec.Assistant && !spec.Isolated {
		deny := denyFolders(hooks.Private)
		if hooks.Guard != nil && guards {
			own["sandbox"] = guardSettings(hooks.Guard)
			deny = append(deny, denyHosts(hooks.Guard.Hosts)...)
		}
		if len(deny) > 0 {
			own["permissions"] = map[string]any{"deny": deny}
		}
	}
	b, err := json.MarshalIndent(own, "", "  ")
	if err != nil {
		return fail(err)
	}
	settings := filepath.Join(hooks.Dir, "settings.json")
	if err := os.WriteFile(settings, b, 0o600); err != nil {
		return fail(err)
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--replay-user-messages"}
	file := func(name, content string) (string, error) {
		p := filepath.Join(hooks.Dir, name)
		return p, os.WriteFile(p, []byte(content), 0o600)
	}
	if spec.Resume {
		args = append(args, "--resume", spec.ExternalSessionID)
	} else {
		args = append(args, "--session-id", spec.ExternalSessionID)
	}
	args = append(args, "--permission-mode", spec.PermissionMode, "--settings", settings)
	if spec.MaxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(spec.MaxTurns))
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Isolated {
		if !spec.Assistant || spec.Resume || hooks.Tools != nil {
			return fail(errors.New("a run without tools is a new conversation with the assistant"))
		}
		p, err := file("tools.json", `{"mcpServers":{}}`)
		if err != nil {
			return fail(err)
		}
		// The settings, hooks and memory of the person stay out. The hooks of this run come
		// with --settings, which is not one of these sources.
		args = append(args, "--setting-sources", "", "--tools", "", "--disable-slash-commands", "--strict-mcp-config", "--mcp-config", p)
		spec.AllowedTools, spec.AddDirs, spec.Agents, spec.Agent = nil, nil, nil, ""
	} else if spec.Assistant {
		if hooks.Tools == nil {
			return fail(errors.New("the tools of the assistant are missing"))
		}
		t := hooks.Tools
		b, err := toolConfig(*t)
		if err != nil {
			return fail(err)
		}
		p, err := file("tools.json", string(b))
		if err != nil {
			return fail(err)
		}
		// None of the built-in tools, skills or other tool servers of the person.
		args = append(args, "--tools", "", "--disable-slash-commands", "--strict-mcp-config", "--mcp-config", p)
		spec.AllowedTools = nil
		for _, n := range t.ReadOnly {
			spec.AllowedTools = append(spec.AllowedTools, "mcp__"+t.Name+"__"+n)
		}
	} else if len(hooks.Servers) > 0 {
		b, err := toolConfig(hooks.Servers...)
		if err != nil {
			return fail(err)
		}
		p, err := file("tools.json", string(b))
		if err != nil {
			return fail(err)
		}
		// Without --strict-mcp-config, so that the person's own servers stay.
		args = append(args, "--mcp-config", p)
		spec.AllowedTools = slices.Clone(spec.AllowedTools)
		for _, t := range hooks.Servers {
			for _, n := range t.AllowTools {
				spec.AllowedTools = append(spec.AllowedTools, "mcp__"+t.Name+"__"+n)
			}
		}
	}
	if len(spec.AllowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(spec.AllowedTools, ","))
	}
	if spec.Worktree != "" {
		args = append(args, "--worktree", spec.Worktree)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	if spec.Agent != "" {
		args = append(args, "--agent", spec.Agent)
	}
	if spec.ReadOnly {
		args = append(args, "--disallowedTools", strings.Join(editTools, ","))
	}
	if spec.Instructions != "" {
		p, err := file("instructions.md", spec.Instructions)
		if err != nil {
			return fail(err)
		}
		args = append(args, "--append-system-prompt-file", p)
	}
	if len(spec.Agents) > 0 {
		b, err := json.Marshal(agentDefs(spec.Agents, sharedTools(hooks.Servers)))
		if err != nil {
			return fail(err)
		}
		p, err := file("agents.json", string(b))
		if err != nil {
			return fail(err)
		}
		args = append(args, "--agents", p)
	}
	for _, d := range spec.AddDirs {
		args = append(args, "--add-dir", d)
	}
	environ := append(a.environ(), waitForAgents+"=0")
	if spec.SubagentModel != "" {
		environ = append(environ, "CLAUDE_CODE_SUBAGENT_MODEL="+spec.SubagentModel)
	}
	p := &parser{c: a.convo(env, event.SourceStream), spec: spec}
	in, files, err := p.Encode(contracts.Message{ID: spec.ExecutionID, Text: spec.Prompt, Attachments: spec.Attachments})
	if err != nil {
		return fail(err)
	}
	return contracts.Process{Path: path, Args: args, Dir: spec.Cwd, Env: environ, Stdin: in, KeepOpen: true, Files: files}, p, nil
}

// toolConfig is the content of a file for --mcp-config.
func toolConfig(servers ...contracts.ToolServer) ([]byte, error) {
	all := map[string]any{}
	for _, t := range servers {
		v := t.Argv()
		if len(v) == 0 || all[t.Name] != nil {
			return nil, fmt.Errorf("the tool server %q has no command or is there twice", t.Name)
		}
		all[t.Name] = map[string]any{"command": v[0], "args": v[1:]}
	}
	return json.Marshal(map[string]any{"mcpServers": all})
}

// denyFolders are permission rules that refuse the file tools below these folders. In a
// rule, // begins a path from the root of the disk.
func denyFolders(dirs []string) (out []string) {
	for _, d := range dirs {
		all := []string{d}
		if real, err := filepath.EvalSymlinks(d); err == nil && real != d {
			all = append(all, real)
		}
		for _, p := range all {
			p = "/" + strings.TrimSuffix(filepath.ToSlash(p), "/") + "/**"
			out = append(out, "Read("+p+")", "Edit("+p+")")
		}
	}
	return out
}

// guards says whether the provider has a sandbox for commands on this system.
var guards = runtime.GOOS == "darwin" || runtime.GOOS == "linux"

// guardSettings puts the commands of the agent and its sub-agents under the sandbox of the
// provider, only for the network: the system refuses every direct connection to another
// computer, and a proxy lets the rest through except to the hosts of the plugins. Files stay
// under the permission mode as before. Tool servers and hooks run outside the sandbox.
func guardSettings(g *contracts.NetworkGuard) map[string]any {
	return map[string]any{
		"enabled": true, "failIfUnavailable": true, // never without it in silence
		"allowUnsandboxedCommands": false, "autoAllowBashIfSandboxed": false,
		"enableWeakerNetworkIsolation": true, // else programs in Go cannot check certificates on macOS
		"filesystem":                   map[string]any{"disabled": true},
		"credentials":                  map[string]any{"preset": "none"},
		"network": map[string]any{"allowedDomains": []string{"*"}, "deniedDomains": append([]string{}, g.Hosts...),
			"allowLocalBinding": true, "allowAllUnixSockets": true},
	}
}

// denyHosts refuses what the sandbox does not see: the web tool of the provider, and
// containers, whose network is not that of the command.
func denyHosts(hosts []string) (out []string) {
	for _, h := range hosts {
		out = append(out, "WebFetch(domain:"+h+")")
		for _, c := range []string{"docker", "podman", "kubectl"} {
			out = append(out, "Bash(*"+c+"*"+h+"*)")
		}
	}
	return out
}

// RunsIsolated: a run with Isolated gets no built-in tool, no skill and no tool server.
func (a *Adapter) RunsIsolated() {}

// editTools are the tools that change files directly.
var editTools = []string{"Edit", "Write", "NotebookEdit"}

type agentDef struct {
	Description     string   `json:"description"`
	Prompt          string   `json:"prompt"`
	Model           string   `json:"model,omitempty"`
	Effort          string   `json:"effort,omitempty"`
	DisallowedTools []string `json:"disallowedTools,omitempty"`
	Tools           []string `json:"tools,omitempty"`
	Skills          []string `json:"skills,omitempty"`
}

// sharedTools are the full names of the tools that every role has: those that search the
// knowledge of the run, and those of plugins that only read.
func sharedTools(servers []contracts.ToolServer) (out []string) {
	for _, t := range servers {
		names := t.Reads
		if t.Name == assistant.KnowledgeServer {
			names = t.AllowTools
		}
		for _, n := range names {
			out = append(out, "mcp__"+t.Name+"__"+n)
		}
	}
	return out
}

// agentDefs writes the roles of a run. A role with a list of its own has nothing else, so
// it gets the tools in always too. A plugin tool that can write it has only if the list names it.
func agentDefs(in []contracts.AgentDef, always []string) map[string]agentDef {
	out := map[string]agentDef{}
	for _, x := range in {
		d := agentDef{Description: x.Description, Prompt: x.Prompt, Model: x.Model, Effort: x.Effort, Tools: x.Tools, Skills: x.Skills}
		if len(x.Tools) > 0 { // an empty list means all tools
			for _, n := range always {
				if !slices.Contains(d.Tools, n) {
					d.Tools = append(slices.Clone(d.Tools), n)
				}
			}
		}
		if x.ReadOnly {
			d.DisallowedTools = editTools
		}
		out[x.Key] = d
	}
	return out
}

// parser reads the structured output of one run.
type parser struct {
	c       *convo
	spec    contracts.ExecSpec
	inits   int
	results int
	cost    float64
	hasCost bool
	out     contracts.Outcome

	confirmed []uuid.UUID
	turn      bool
	modes     modes

	idle bool // the main agent ended its turn
	cut  int  // agents that were stopped since then
}

type streamExtra struct {
	Model   string `json:"model"`
	Version string `json:"claude_code_version"`

	TaskID       string `json:"task_id"`
	ToolUseID    string `json:"tool_use_id"`
	TaskType     string `json:"task_type"`
	Description  string `json:"description"`
	SubagentType string `json:"subagent_type"`
	Prompt       string `json:"prompt"`
	Status       string `json:"status"`
	Summary      string `json:"summary"`

	IsError        bool     `json:"is_error"`
	Result         string   `json:"result"`
	Errors         []string `json:"errors"`
	TerminalReason string   `json:"terminal_reason"`
	TotalCost      *float64 `json:"total_cost_usd"`
	SinceLast      map[string]struct {
		Cost float64 `json:"costUSD"`
	} `json:"model_usage_since_last_result"`
	Denials []struct {
		ToolName  string          `json:"tool_name"`
		ToolUseID string          `json:"tool_use_id"`
		ToolInput json.RawMessage `json:"tool_input"`
	} `json:"permission_denials"`
}

func (p *parser) ParseLine(ctx context.Context, raw []byte) ([]event.Event, error) {
	var l line
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("stream line: %w", err)
	}
	if l.Type == "control_response" { // has no session
		return nil, p.controlResponse(raw)
	}
	if l.session() == "" {
		return nil, nil
	}
	if l.at().IsZero() {
		l.Timestamp = time.Now()
	}
	switch l.Type {
	case "assistant":
		if l.ParentTool == "" {
			p.idle, p.cut = false, 0
		}
		// The text also comes from the hooks and the session log. Only those carry the ID of
		// the prompt that the event ID needs, so the copy in the stream would be a duplicate.
		return slices.DeleteFunc(p.c.assistant(&l), func(e event.Event) bool { return e.Type == event.MessageAssistant }), nil
	case "user":
		if l.Message == nil {
			return nil, nil
		}
		var r struct {
			UUID     uuid.UUID `json:"uuid"`
			IsReplay bool      `json:"isReplay"`
		}
		if json.Unmarshal(raw, &r) == nil && r.IsReplay { // the hooks report the text
			p.confirmed = append(p.confirmed, r.UUID)
			return nil, nil
		}
		return p.c.results(&l, blocks(l.Message.Content)), nil
	case "system", "result":
	default:
		return nil, nil
	}
	var x streamExtra
	if err := json.Unmarshal(raw, &x); err != nil {
		return nil, fmt.Errorf("stream line: %w", err)
	}
	if l.Type == "result" {
		return p.result(&l, x), nil
	}
	return p.system(ctx, &l, x), nil
}

func (p *parser) system(ctx context.Context, l *line, x streamExtra) []event.Event {
	s := p.c.scope(l)
	switch l.Subtype {
	case "init":
		p.inits++
		p.c.cwd = l.Cwd
		if p.inits > 1 {
			return nil // each turn starts with one
		}
		m := meta{cwd: l.Cwd, model: x.Model, mode: l.Mode, version: x.Version}
		var out []event.Event
		if p.spec.Resume {
			p.c.a.sessions.with(s.ext, func(t *session) { m, _ = t.update(m, s.at) })
		} else {
			out = s.started(ctx, m, event.Session{Status: event.SessionActive})
		}
		return append(out, s.event(event.SessionUpdated, "session:init:"+p.spec.ExecutionID.String(), "", s.payload(ctx, m)))
	case "task_started":
		if x.TaskType != "local_agent" || x.TaskID == "" {
			return nil // a background command
		}
		caller := s
		caller.agent = p.c.callers[x.ToolUseID]
		in := toolInput{SubagentType: x.SubagentType, Description: x.Description, Prompt: x.Prompt}
		s.agent = x.TaskID
		return []event.Event{
			s.agentStart(event.Agent{Name: x.Description, AgentType: x.SubagentType, Description: clip(x.Prompt, maxText)}),
			caller.child(x.TaskID, in),
		}
	case "task_notification":
		known := false
		p.c.a.sessions.with(s.ext, func(t *session) { _, known = t.children[x.TaskID] })
		if !known {
			return nil
		}
		s.agent = x.TaskID
		if p.idle && (x.Status == "stopped" || x.Status == "killed" || x.Status == "cancelled") {
			p.cut++
		}
		return endOf(s, x.Status, x.Summary)
	}
	return nil
}

// result reads a final result. A run has more than one if a background agent wakes
// the main agent again; the last one counts.
func (p *parser) result(l *line, x streamExtra) (out []event.Event) {
	p.results++
	p.turn = true
	p.idle, p.cut = true, 0
	o := &p.out
	o.Reported = true
	o.Success = l.Subtype == "success" && !x.IsError
	o.Interrupted = strings.HasPrefix(x.TerminalReason, "aborted")
	if x.Result != "" {
		o.Result = x.Result
	}
	o.Error = ""
	if !o.Success {
		o.Error = strings.TrimSpace(strings.Join(append([]string{l.Subtype}, x.Errors...), "\n"))
		if l.Subtype == "success" {
			o.Error = x.Result
		}
	}
	// The total includes earlier runs of a resumed session, so the parts are summed.
	switch {
	case x.SinceLast != nil:
		for _, m := range x.SinceLast {
			p.cost += m.Cost
		}
		p.hasCost = true
	case x.TotalCost != nil && !p.spec.Resume:
		p.cost, p.hasCost = *x.TotalCost, true
	}
	s := p.c.scope(l)
	for _, d := range x.Denials {
		if d.ToolUseID == "" {
			continue
		}
		c := toolCall{ID: d.ToolUseID, Name: d.ToolName, Input: d.ToolInput}
		out = append(out, s.toolEnd(c, toolResult{Status: event.StatusDenied, Error: "Permission denied"}, p.c.cwd)...)
	}
	if p.hasCost {
		cost := p.cost
		o.EstimatedCostUSD = &cost
		run := "run:" + p.spec.ExecutionID.String()
		out = append(out, s.event(event.UsageUpdated, "usage:"+run+":"+strconv.Itoa(p.results), "",
			event.Usage{Key: run, Scope: "run", EstimatedCostUSD: &cost}))
	}
	return out
}

// Outcome is not a success if agents were stopped after the last turn of the main agent: it never
// got their work, although the provider reports success.
func (p *parser) Outcome() contracts.Outcome {
	o := p.out
	if o.Success && p.cut > 0 {
		o.Success, o.Interrupted = false, true
		o.Error = fmt.Sprintf("%d sub-agents were stopped before they were done, so the work is not complete. Continue the task to finish it.", p.cut)
	}
	return o
}
