package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"missioncontrol/internal/event"
	"missioncontrol/providers/codex/internal/shell"
	"missioncontrol/providers/contracts"
)

// maxText bounds text before redaction. The pipeline applies the real limits.
const maxText = 64 << 10

// parser reads the output of one "codex exec --json".
type parser struct {
	a            *Adapter
	env          contracts.Env
	spec         contracts.ExecSpec
	mode         string // of the sandbox
	instructions string // a hash

	thread  string
	begun   bool
	unsaved bool // the record of the thread
	turns   int
	base    *tokens // what the thread had used before; nil: not known
	total   tokens  // as Codex counts it
	warned  map[string]bool
	notes   []string // what the person must know from the start
	said    string   // the last message, which is the answer when the turn ends
	fault   string   // the last error of the stream
	out     contracts.Outcome
}

// streamLine is one line of output. Reasoning items have no field here on purpose.
type streamLine struct {
	Type     string  `json:"type"`
	ThreadID string  `json:"thread_id"`
	Usage    *tokens `json:"usage"`
	Message  string  `json:"message"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
	Item json.RawMessage `json:"item"`
}

type itemHead struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type item struct {
	Text  string `json:"text"`
	Phase string `json:"phase"`

	Message string `json:"message"` // error

	Status   string `json:"status"`
	Command  string `json:"command"`
	Output   string `json:"aggregated_output"`
	ExitCode *int   `json:"exit_code"`

	Changes []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"`

	Server    string         `json:"server"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	Result    *struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`

	Query string `json:"query"`

	Receivers []string `json:"receiver_thread_ids"`
	Prompt    string   `json:"prompt"`
}

func (p *parser) event(t event.Type, key, summary string, payload any) event.Event {
	s := event.SessionID(ID, p.env.MachineID, p.spec.ExternalSessionID)
	e := event.Event{
		EventID: event.ID(s, key), SchemaVersion: event.SchemaVersion, Type: t, Timestamp: time.Now().UTC(),
		Provider: ID, MachineID: p.env.MachineID, SessionID: event.Ptr(s), AgentID: event.Ptr(event.AgentID(s, "")),
		External: event.External{Session: p.spec.ExternalSessionID},
		Source:   event.SourceStream, Basis: event.Reported, Severity: event.Info, Summary: summary,
	}
	e.SetPayload(payload)
	return e
}

// run is the part of a key that belongs to this run. Codex counts its items from 0 in
// every run, also of the same thread.
func (p *parser) run() string { return p.spec.ExecutionID.String() }

func (p *parser) ParseLine(ctx context.Context, raw []byte) ([]event.Event, error) {
	var l streamLine
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("stream line: %w", err)
	}
	switch l.Type {
	case "thread.started":
		return p.started(ctx, l.ThreadID)
	case "turn.started":
		p.turns++
		p.said, p.out, p.unsaved = "", contracts.Outcome{}, true
		return p.status(event.SessionActive, event.StatusRunning), p.save()
	case "turn.completed":
		return p.completed(l.Usage)
	case "turn.failed":
		p.out = contracts.Outcome{Reported: true, Error: first(l.Error.Message, p.fault, "The turn failed")}
		e := p.event(event.AgentFailed, "agent:main:failure:"+p.turn(), "The turn failed: "+oneLine(p.out.Error),
			event.Agent{Status: event.StatusFailed, Error: clip(p.out.Error), IsMain: true})
		e.Severity = event.Error
		return append([]event.Event{e}, p.status(event.SessionIdle, "")...), p.save()
	case "error": // also while Codex connects again, so it decides nothing
		p.fault = l.Message
		return p.warning(l.Message), nil
	case "item.started", "item.completed":
		return p.item(l.Item, l.Type == "item.completed")
	}
	return nil, nil
}

func (p *parser) turn() string { return p.run() + ":" + strconv.Itoa(p.turns) }

func (p *parser) started(ctx context.Context, thread string) ([]event.Event, error) {
	if !isUUID(thread) {
		return nil, fmt.Errorf("the thread ID %q is not a UUID", clip(thread))
	}
	if p.begun {
		return nil, nil
	}
	p.begun, p.thread, p.unsaved = true, thread, true
	s := event.Session{Cwd: p.spec.Cwd, Model: p.spec.Model, PermissionMode: p.mode}
	if p.env.Repository != nil {
		s.Repository = p.env.Repository(ctx, p.spec.Cwd)
	}
	var out []event.Event
	if !p.spec.Resume {
		out = append(out, p.event(event.SessionStarted, "session:start", "Session started", s),
			p.event(event.AgentStarted, "agent:main:start", "Main agent", event.Agent{IsMain: true, Role: "main", Model: p.spec.Model, Status: event.StatusIdle}))
	}
	out = append(out, p.event(event.SessionUpdated, "session:init:"+p.run(), "", s),
		p.event(event.MessageUser, "prompt:"+p.run(), oneLine(p.spec.Prompt), event.Message{Text: clip(p.spec.Prompt), Truncated: len(p.spec.Prompt) > maxText}))
	for _, n := range p.notes {
		out = append(out, p.warning(n)...)
	}
	return out, p.save()
}

// save stores the thread of the session. A failure is tried again at the end of a turn.
func (p *parser) save() error {
	if !p.unsaved {
		return nil
	}
	err := p.a.threads.put(p.spec.ExternalSessionID, func(r *threadRecord) {
		if r.Thread != p.thread {
			*r = threadRecord{Thread: p.thread}
		}
		if p.instructions != "" && p.turns > 0 { // a run that did not get so far told the agent nothing
			r.Instructions = p.instructions
		}
		if p.total != (tokens{}) {
			t := p.total
			r.Usage = &t
		}
	})
	if err != nil {
		return fmt.Errorf("cannot store the thread of the session: %w", err)
	}
	p.unsaved = false
	return nil
}

func (p *parser) status(session, agent string) []event.Event {
	key := strings.ToLower(session) + ":" + p.turn()
	out := []event.Event{p.event(event.SessionUpdated, "session:"+key, "", event.Session{Status: session})}
	if agent != "" {
		out = append(out, p.event(event.AgentUpdated, "agent:main:"+key, "", event.Agent{Status: agent, IsMain: true}))
	}
	return out
}

func (p *parser) completed(u *tokens) ([]event.Event, error) {
	p.out = contracts.Outcome{Reported: true, Success: true, Result: p.said}
	out := p.status(event.SessionIdle, event.StatusIdle)
	if u != nil && !u.negative() {
		// The first turn of a run gives the total of the thread, a later one only its own part.
		p.total, p.unsaved = p.total.plus(*u), true
		if p.base != nil {
			// The total begins again when Codex shortens a thread. Then the part is not known.
			if n := p.total.minus(*p.base); !n.negative() {
				key := "run:" + p.run()
				out = append(out, p.event(event.UsageUpdated, "usage:"+p.turn(), "", event.Usage{Key: key, Scope: "run", Model: p.spec.Model,
					InputTokens: max(0, n.Input-n.Cached-n.CacheWrite), OutputTokens: n.Output, CacheReadTokens: n.Cached, CacheCreationTokens: n.CacheWrite}))
			}
		}
	}
	// Requirements of an administrator that no file here shows can still change the settings.
	if s := p.a.readLog(p.thread).settings; s != nil {
		if why := s.breaks(p.mode); why != "" {
			p.out = contracts.Outcome{Reported: true, Error: "Codex did not keep to the limits of this run: " + why + ". Look at what it changed, and at the settings of the administrator."}
			e := p.event(event.NotificationRaised, "limits:"+p.turn(), p.out.Error, event.Notification{Title: "Codex", Body: p.out.Error, Kind: "error"})
			e.Severity = event.Error
			out = append(out, e)
		}
	}
	return out, p.save()
}

func (p *parser) warning(text string) []event.Event {
	k := hash(text)
	// The old name of one setting in the person's own configuration has no effect on a run.
	if text == "" || p.warned[k] || strings.HasPrefix(text, "`[features].multi_agent` is deprecated") {
		return nil
	}
	p.warned[k] = true
	e := p.event(event.NotificationRaised, "warning:"+p.run()+":"+k, oneLine(text), event.Notification{Title: "Codex", Body: clip(text), Kind: "warning"})
	e.Severity = event.Warn
	return []event.Event{e}
}

func (p *parser) item(raw json.RawMessage, done bool) ([]event.Event, error) {
	var h itemHead
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("stream item: %w", err)
	}
	switch h.Type {
	case "agent_message", "error", "command_execution", "file_change", "mcp_tool_call", "web_search", "collab_tool_call", "tool_call":
	default:
		return nil, nil // reasoning, and what is not known here
	}
	var i item
	if err := json.Unmarshal(raw, &i); err != nil {
		return nil, fmt.Errorf("stream item: %w", err)
	}
	id := p.run() + ":" + h.ID
	switch h.Type {
	case "agent_message":
		text := strings.TrimSpace(i.Text)
		if !done || text == "" {
			return nil, nil
		}
		p.said = text
		return []event.Event{p.event(event.MessageAssistant, "say:"+id, oneLine(text), event.Message{Text: clip(text), Truncated: len(text) > maxText})}, nil
	case "error": // Codex uses it for warnings; a failure is turn.failed
		return p.warning(i.Message), nil
	case "tool_call":
		if i.Tool == "exec" || i.Tool == "" {
			return nil, nil // around commands and edits, which have their own items
		}
	}

	t := event.Tool{Name: i.Tool, Kind: "other"}
	switch h.Type {
	case "command_execution":
		cmd := shell.Unwrap(i.Command)
		t = event.Tool{Name: "exec_command", Kind: "command", InputSummary: oneLine(cmd), Input: map[string]any{"command": clip(cmd)},
			Command: &event.Command{Command: clip(cmd), Cwd: p.spec.Cwd}}
	case "file_change":
		paths := []string{}
		for _, c := range i.Changes {
			paths = append(paths, p.file(c.Path))
		}
		slices.Sort(paths)
		t = event.Tool{Name: "apply_patch", Kind: "file_write", InputSummary: oneLine(strings.Join(paths, " ")), Input: map[string]any{"files": paths}}
	case "mcp_tool_call":
		t = event.Tool{Name: "mcp__" + i.Server + "__" + i.Tool, Kind: "mcp", Input: i.Arguments}
	case "web_search":
		t = event.Tool{Name: "web_search", Kind: "web", InputSummary: oneLine(i.Query)}
		if i.Query != "" {
			t.Input = map[string]any{"query": clip(i.Query)}
		}
	case "collab_tool_call":
		t = event.Tool{Name: i.Tool, Kind: "agent", InputSummary: oneLine(i.Prompt)}
		if i.Prompt != "" {
			t.Input = map[string]any{"prompt": clip(i.Prompt)}
		}
		if i.Tool == "spawn_agent" && len(i.Receivers) == 1 {
			t.ChildAgent = i.Receivers[0]
		}
	}
	sum := t.Name
	if t.InputSummary != "" {
		sum += ": " + t.InputSummary
	}
	if !done {
		e := p.event(event.ToolStarted, "tool:"+id+":start", sum, t)
		e.External.ToolCall = id
		return []event.Event{e}, nil
	}
	return p.toolEnd(id, sum, t, i), nil
}

func (p *parser) toolEnd(id, sum string, t event.Tool, i item) []event.Event {
	typ := event.ToolCompleted
	switch i.Status {
	case "failed":
		typ, t.Status = event.ToolFailed, event.StatusFailed
	case "declined":
		typ, t.Status = event.ToolFailed, event.StatusDenied
	case "interrupted":
		typ, t.Status = event.ToolFailed, event.StatusCancelled
	}
	if t.Command != nil {
		t.Command.ExitCode = i.ExitCode
	}
	output := i.Output
	if i.Result != nil {
		var parts []string
		for _, b := range i.Result.Content {
			if b.Type == "text" && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		output = strings.Join(parts, "\n")
	}
	if t.Command == nil || !shell.Reads(shell.Unwrap(i.Command)) { // the contents of files are not captured
		t.OutputExcerpt, t.Truncated = clip(output), len(output) > maxText
	}
	if i.Error != nil {
		t.Error = clip(i.Error.Message)
	}
	e := p.event(typ, "tool:"+id+":end", sum, t)
	e.External.ToolCall = id
	if typ == event.ToolFailed {
		e.Severity = event.Warn
		e.Summary += " (" + strings.ToLower(t.Status) + ")"
		return []event.Event{e}
	}
	out := []event.Event{e}
	if t.ChildAgent != "" {
		c := p.event(event.AgentUpdated, "agent:"+t.ChildAgent+":parent", "Started by the main agent", event.Agent{Description: clip(i.Prompt)})
		c.ParentAgentID, c.AgentID = c.AgentID, event.Ptr(event.AgentID(*c.SessionID, t.ChildAgent))
		c.External.Agent = t.ChildAgent
		out = append(out, c)
	}
	for _, c := range i.Changes {
		how := map[string]string{"add": "created", "delete": "deleted", "update": "modified"}[c.Kind]
		if how == "" || c.Path == "" {
			continue
		}
		f := p.event(event.FileModified, "file:"+id+":"+c.Path, how+" "+c.Path, event.File{Path: p.file(c.Path), Change: how})
		f.External.ToolCall = id
		out = append(out, f)
	}
	return out
}

func (p *parser) file(path string) string {
	if path != "" && !filepath.IsAbs(path) {
		return filepath.Join(p.spec.Cwd, path)
	}
	return path
}

func (p *parser) Outcome() contracts.Outcome {
	o := p.out
	if !o.Success && o.Error == "" {
		o.Error = p.fault
	}
	return o
}

func clip(s string) string {
	if len(s) > maxText {
		s = strings.ToValidUTF8(s[:maxText], "")
	}
	return s
}

// oneLine makes a short text for a summary.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(clip(s)), " ")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:159]) + "…"
	}
	return s
}
