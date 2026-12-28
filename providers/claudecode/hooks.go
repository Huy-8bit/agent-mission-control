package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"missioncontrol/internal/collector/risk"
	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// hookInput holds the fields that are used. Everything else is ignored.
type hookInput struct {
	SessionID      string          `json:"session_id"`
	Cwd            string          `json:"cwd"`
	Event          string          `json:"hook_event_name"`
	PermissionMode string          `json:"permission_mode"`
	Model          json.RawMessage `json:"model"`
	PromptID       string          `json:"prompt_id"`
	AgentID        string          `json:"agent_id"`
	AgentType      string          `json:"agent_type"`

	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolUseID    string          `json:"tool_use_id"`
	ToolResponse json.RawMessage `json:"tool_response"`
	DurationMS   *int64          `json:"duration_ms"`
	Error        json.RawMessage `json:"error"`
	IsInterrupt  bool            `json:"is_interrupt"`
	Reason       string          `json:"reason"`

	Source               string `json:"source"`
	Prompt               string `json:"prompt"`
	LastAssistantMessage string `json:"last_assistant_message"`
	ErrorDetails         string `json:"error_details"`

	TaskID          string `json:"task_id"`
	TaskSubject     string `json:"task_subject"`
	TaskDescription string `json:"task_description"`

	BackgroundTasks []struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	} `json:"background_tasks"`

	Title            string `json:"title"`
	Message          string `json:"message"`
	NotificationType string `json:"notification_type"`
}

// background reports whether sub-agents are still at work.
func (h hookInput) background() bool {
	for _, t := range h.BackgroundTasks {
		if t.Type == "subagent" && t.Status == "running" {
			return true
		}
	}
	return false
}

// text reads a field that is a string, or an object with a usual text field.
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		ID      string `json:"id"`
		Message string `json:"message"`
		Type    string `json:"type"`
	}
	_ = json.Unmarshal(raw, &o)
	for _, s := range []string{o.ID, o.Message, o.Type} {
		if s != "" {
			return s
		}
	}
	return ""
}

func decodeHook(in contracts.HookInput) (hookInput, error) {
	var h hookInput
	if err := json.Unmarshal(in.Body, &h); err != nil {
		return h, fmt.Errorf("hook input: %w", err)
	}
	if h.SessionID == "" || len(h.SessionID) > 256 || h.Event == "" {
		return h, errors.New("hook input has no session_id or hook_event_name")
	}
	return h, nil
}

// NormalizeHook turns one hook call into events.
func (a *Adapter) NormalizeHook(ctx context.Context, env contracts.Env, in contracts.HookInput) ([]event.Event, error) {
	h, err := decodeHook(in)
	if err != nil {
		return nil, err
	}
	s := a.scope(env, h.SessionID, h.AgentID, event.SourceHook, in.ReceivedAt)
	facts := meta{cwd: h.Cwd, model: text(h.Model), mode: h.PermissionMode}
	key := h.PromptID
	if key == "" {
		key = s.stamp()
	}
	if h.Event != "SessionStart" {
		a.sessions.with(h.SessionID, func(x *session) { x.setPrompt(h.AgentID, h.PromptID); x.ended = false })
	}

	var out []event.Event
	if h.Event != "SessionStart" || h.Source == "resume" || h.Source == "compact" {
		out = s.facts(ctx, facts)
	}
	add := func(e ...event.Event) { out = append(out, e...) }
	call := toolCall{ID: h.ToolUseID, Name: h.ToolName, Input: h.ToolInput, Agent: h.AgentID}

	switch h.Event {
	case "SessionStart":
		switch h.Source {
		case "resume":
			e := s.event(event.SessionStarted, "session:start:resume:"+s.stamp(), "Session resumed", event.Session{Cwd: h.Cwd, Status: event.SessionIdle, StartReason: h.Source})
			add(e, s.mainStatus(event.StatusIdle, s.stamp()))
		case "compact": // in the middle of a turn; nothing starts
		default:
			add(s.started(ctx, facts, event.Session{Status: event.SessionIdle, StartReason: h.Source})...)
		}
	case "UserPromptSubmit":
		// A message that arrives while the agent works has the prompt ID of the turn.
		same := false
		a.sessions.with(h.SessionID, func(x *session) { same = x.sameTurn(h.PromptID, hash([]byte(h.Prompt))) })
		if same {
			add(s.userMessage(key+":"+hash([]byte(h.Prompt)), h.Prompt, false))
			break
		}
		add(s.settle("", false)...)
		add(s.userMessage(key, h.Prompt, false), s.status(event.SessionActive, key, ""), s.mainStatus(event.StatusRunning, key))
	case "PreToolUse":
		if h.ToolUseID != "" {
			add(s.toolStart(call, h.Cwd))
		}
	case "PostToolUse", "PostToolUseFailure", "PermissionDenied":
		add(s.settleTool(h.ToolName, h.ToolInput)...)
		if h.ToolUseID == "" {
			break
		}
		r := toolResult{Status: event.StatusCompleted, Response: h.ToolResponse, DurationMS: h.DurationMS}
		switch {
		case h.Event == "PermissionDenied":
			r = toolResult{Status: event.StatusDenied, Error: h.Reason}
		case h.IsInterrupt:
			r.Status, r.Error = event.StatusCancelled, text(h.Error)
		case h.Event == "PostToolUseFailure":
			r.Status, r.Error = event.StatusFailed, text(h.Error)
		}
		add(s.toolEnd(call, r, h.Cwd)...)
	case "PostToolBatch": // every call of the batch has its answer
		add(s.settle(h.AgentID, true)...)
	case "PermissionRequest":
		add(s.approval(ctx, h, in), s.waiting(h.ToolName))
	case "SubagentStart":
		if h.AgentID != "" {
			add(s.agentStart(event.Agent{AgentType: h.AgentType}))
		}
	case "SubagentStop":
		add(s.settle(h.AgentID, true)...)
		if h.AgentID != "" {
			add(s.assistantMessage(h.PromptID, h.LastAssistantMessage)...)
			add(s.agentEnd(event.StatusCompleted, h.LastAssistantMessage, ""))
		}
	case "Stop":
		add(s.settle(h.AgentID, false)...)
		add(s.assistantMessage(h.PromptID, h.LastAssistantMessage)...)
		if h.background() { // the session goes on in its sub-agents
			add(s.status(event.SessionActive, s.stamp(), ""))
		} else {
			add(s.status(event.SessionIdle, s.stamp(), ""))
		}
		add(s.mainStatus(event.StatusIdle, s.stamp()))
	case "StopFailure":
		add(s.settle(h.AgentID, false)...)
		msg := strings.TrimSpace(text(h.Error) + " " + h.ErrorDetails)
		e := s.event(event.AgentFailed, "agent:"+h.AgentID+":failure:"+s.stamp(), "The turn failed: "+oneLine(msg),
			event.Agent{Status: event.StatusFailed, Error: clip(msg, maxText), IsMain: h.AgentID == ""})
		e.Severity = event.Error
		add(e)
		if h.AgentID == "" {
			add(s.status(event.SessionIdle, s.stamp(), ""))
		}
	case "SessionEnd":
		add(s.settle("", false)...)
		a.sessions.with(h.SessionID, func(x *session) { x.ended = true })
		add(s.mainStatus(event.StatusIdle, s.stamp()),
			s.event(event.SessionEnded, "session:end:"+s.stamp(), "Session ended", event.Session{Status: event.SessionEndedSt, EndReason: h.Reason}))
	case "TaskCreated", "TaskCompleted":
		if h.TaskID == "" {
			break
		}
		t, verb := event.TaskCreated, "created"
		if h.Event == "TaskCompleted" {
			t, verb = event.TaskCompleted, "completed"
		}
		parent := event.SessionTaskID(s.session)
		if in.TaskID != nil {
			parent = *in.TaskID // a managed session belongs to the task that started it
		}
		e := s.event(t, "task:"+h.TaskID+":"+verb, "Task "+verb+": "+oneLine(h.TaskSubject),
			event.Task{Title: h.TaskSubject, Description: clip(h.TaskDescription, maxText), ParentTaskID: &parent})
		e.TaskID = event.Ptr(event.ProviderTaskID(s.session, h.TaskID))
		e.External.Task = h.TaskID
		add(e)
	case "Notification":
		add(s.event(event.NotificationRaised, "notification:"+s.stamp(), oneLine(h.Message),
			event.Notification{Title: h.Title, Body: clip(h.Message, maxText), Kind: h.NotificationType}))
	}
	return out, nil
}

// approval builds the request. The provider gives it no ID, so the ID comes from the
// tool, its input and the time of the hook call.
func (s scope) approval(ctx context.Context, h hookInput, in contracts.HookInput) event.Event {
	owner := s.session
	if in.ExecutionID != nil {
		owner = *in.ExecutionID
	}
	input := hash(h.ToolInput)
	id := event.ID(owner, "approval:"+h.ToolName+":"+input+":"+s.stamp())
	kind := toolKind(h.ToolName)
	p := parseInput(h.ToolInput)
	root := h.Cwd
	if r := s.repository(ctx, h.Cwd, ""); r != nil && r.Root != "" {
		root = r.Root
	}
	action := h.ToolName
	if t := inputSummary(kind, p); t != "" {
		action += ": " + t
	}
	path := p.file()
	if path == "" {
		path = p.Path
	}
	e := s.event(event.ApprovalRequested, "approval:"+id.String()+":requested", "Approval requested: "+action, event.ApprovalRequest{
		ApprovalID: id, ToolName: h.ToolName, Action: action, Input: inputMap(h.ToolInput, kind), Reason: p.Description,
		Risk: risk.Assess(kind, p.Command, path, root)})
	e.Severity = event.Warn
	s.a.sessions.with(s.ext, func(x *session) {
		for _, q := range x.pending {
			if q.id == id {
				return
			}
		}
		if len(x.pending) >= maxPending {
			x.pending = x.pending[1:]
		}
		x.pending = append(x.pending, pendingApproval{id: id, agent: s.agent, tool: h.ToolName, input: input})
	})
	return e
}

func (s scope) waiting(tool string) event.Event {
	s.a.sessions.with(s.ext, func(x *session) { x.waiting = true })
	return s.status(event.SessionWaiting, s.stamp(), "permission for "+tool)
}

// settleTool closes the open request that belongs to a finished call.
func (s scope) settleTool(tool string, input json.RawMessage) []event.Event {
	h := hash(input)
	done := false
	return s.resolve(true, func(p pendingApproval) bool {
		if done || p.agent != s.agent || p.tool != tool || p.input != h {
			return false
		}
		done = true
		return true
	})
}

// settle closes all open requests of an agent, which has gone on. active says that the
// session is then at work again; otherwise the caller reports its new status.
func (s scope) settle(agent string, active bool) []event.Event {
	return s.resolve(active, func(p pendingApproval) bool { return p.agent == agent })
}

func (s scope) resolve(active bool, match func(pendingApproval) bool) []event.Event {
	var closed []pendingApproval
	resumed := false
	s.a.sessions.with(s.ext, func(x *session) {
		kept := x.pending[:0]
		for _, p := range x.pending {
			if match(p) {
				closed = append(closed, p)
			} else {
				kept = append(kept, p)
			}
		}
		x.pending = kept
		if x.waiting && len(kept) == 0 {
			x.waiting, resumed = false, true
		}
	})
	var out []event.Event
	for _, p := range closed {
		if p.managed {
			continue // the server knows the decision
		}
		c := s
		c.agent = p.agent
		e := c.event(event.ApprovalResolved, "approval:"+p.id.String()+":resolved", "Answered in the provider: "+p.tool,
			event.ApprovalResolution{ApprovalID: p.id, Status: event.ApprovalExternal, Reason: "The agent went on"})
		e.Basis = event.Inferred
		out = append(out, e)
	}
	if resumed && active {
		e := s.status(event.SessionActive, "resumed:"+s.stamp(), "")
		e.Basis = event.Inferred
		out = append(out, e)
	}
	return out
}

// ApprovalFromHook returns the request of a permission hook.
func (a *Adapter) ApprovalFromHook(ctx context.Context, env contracts.Env, in contracts.HookInput) (*event.Event, error) {
	h, err := decodeHook(in)
	if err != nil {
		return nil, err
	}
	if h.Event != "PermissionRequest" {
		return nil, nil
	}
	s := a.scope(env, h.SessionID, h.AgentID, event.SourceHook, in.ReceivedAt)
	e := s.approval(ctx, h, in)
	var p event.ApprovalRequest
	if err := e.DecodePayload(&p); err != nil {
		return nil, err
	}
	a.sessions.with(h.SessionID, func(x *session) {
		for i := range x.pending {
			if x.pending[i].id == p.ApprovalID {
				x.pending[i].managed = true
			}
		}
	})
	return &e, nil
}

// EncodeDecision is the documented answer of a PermissionRequest hook.
func (a *Adapter) EncodeDecision(status, reason string) []byte {
	d := map[string]any{}
	switch status {
	case event.ApprovalApproved:
		d["behavior"] = "allow"
	case event.ApprovalRejected:
		d["behavior"] = "deny"
		d["message"] = "Rejected in Mission Control"
		if reason != "" {
			d["message"] = "Rejected in Mission Control: " + clip(reason, 2000)
		}
	case event.ApprovalWithdrawn:
		// The provider does not look at a waiting request again, so the agent has to.
		d["behavior"] = "deny"
		d["message"] = "The person changed the permission mode while this waited for an answer. Nobody refused the action. " +
			"If you still need it, do it again now: the new mode decides."
	default:
		return nil
	}
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": d}})
	if err != nil {
		return nil
	}
	return b
}
