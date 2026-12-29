package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

const maxOpenCalls = 5000

// line is one entry of a session log or of the output stream. Both have the same
// messages; the stream uses snake_case around them.
type line struct {
	Type        string    `json:"type"`
	Subtype     string    `json:"subtype"`
	UUID        string    `json:"uuid"`
	ParentUUID  *string   `json:"parentUuid"`
	SessionID   string    `json:"sessionId"`
	SessionID2  string    `json:"session_id"`
	AgentID     string    `json:"agentId"`
	AgentID2    string    `json:"agent_id"`
	Timestamp   time.Time `json:"timestamp"`
	WrittenAt   time.Time `json:"written_at"`
	PromptID    string    `json:"promptId"`
	Cwd         string    `json:"cwd"`
	Version     string    `json:"version"`
	GitBranch   string    `json:"gitBranch"`
	Entrypoint  string    `json:"entrypoint"`
	Mode        string    `json:"permissionMode"`
	IsMeta      bool      `json:"isMeta"`
	IsSidechain bool      `json:"isSidechain"`
	IsCompact   bool      `json:"isCompactSummary"`
	Origin      struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	PromptSource string `json:"promptSource"`
	ParentTool   string `json:"parent_tool_use_id"` // only in the stream, for a sub-agent

	Message *message `json:"message"`

	ToolUseResult  json.RawMessage `json:"toolUseResult"`
	ToolUseResult2 json.RawMessage `json:"tool_use_result"`
	WriteKind      string          `json:"toolResultWriteKind"`
	callEnd
	ResultMeta []struct {
		ID string `json:"id"`
		callEnd
	} `json:"tool_result_meta"`

	CustomTitle string `json:"customTitle"`
	AITitle     string `json:"aiTitle"`
}

type message struct {
	ID         string          `json:"id"`
	Model      string          `json:"model"`
	StopReason string          `json:"stop_reason"`
	Content    json.RawMessage `json:"content"`
	Usage      *usage          `json:"usage"`
}

// UnmarshalJSON accepts a line whose message is only a text; it has no content for us.
func (m *message) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '{' {
		return nil
	}
	type plain message
	return json.Unmarshal(b, (*plain)(m))
}

type decision struct {
	Decision string `json:"decision"`
}

// callEnd says why a call has no real result.
type callEnd struct {
	Ended      string   `json:"call_ended"`
	Ended2     string   `json:"callEnded"`
	Permission decision `json:"permission_decision"`
	Perm2      decision `json:"permissionDecision"`
}

func (c callEnd) status() string {
	switch {
	case c.Ended+c.Ended2 != "":
		return event.StatusCancelled
	case c.Permission.Decision == "reject" || c.Perm2.Decision == "reject":
		return event.StatusDenied
	}
	return ""
}

func (l *line) session() string {
	if l.SessionID != "" {
		return l.SessionID
	}
	return l.SessionID2
}

func (l *line) agent() string {
	if l.AgentID != "" {
		return l.AgentID
	}
	return l.AgentID2
}

func (l *line) at() time.Time {
	if !l.Timestamp.IsZero() {
		return l.Timestamp
	}
	return l.WrittenAt
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// blocks decodes message content, which is a string or a list.
func blocks(raw json.RawMessage) []block {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []block{{Type: "text", Text: s}}
	}
	var b []block
	_ = json.Unmarshal(raw, &b)
	return b
}

// convo follows one session through a log or a stream.
type convo struct {
	a       *Adapter
	env     contracts.Env
	source  string
	cwd     string
	calls   map[string]toolCall // open calls
	callers map[string]string   // agent that made an Agent call, by call ID
	prompts map[string]string   // prompt ID by agent; logs only
	used    map[string]int64    // output tokens reported by message ID
	models  map[string]string   // model of the last message by sub-agent
	recent  func(time.Time) bool
}

func (a *Adapter) convo(env contracts.Env, source string) *convo {
	return &convo{a: a, env: env, source: source, calls: map[string]toolCall{}, callers: map[string]string{},
		prompts: map[string]string{}, used: map[string]int64{}, models: map[string]string{}, recent: func(time.Time) bool { return false }}
}

func (c *convo) remember(t toolCall) {
	if len(c.calls) >= maxOpenCalls {
		clear(c.calls)
	}
	if len(c.callers) >= maxOpenCalls {
		clear(c.callers)
	}
	t.Input = bytes.Clone(t.Input)
	c.calls[t.ID] = t
	if toolKind(t.Name) == "agent" {
		c.callers[t.ID] = t.Agent
	}
}

func (c *convo) scope(l *line) scope {
	return c.a.scope(c.env, l.session(), l.agent(), c.source, l.at())
}

// assistant handles a message of the model. Reasoning blocks are ignored.
func (c *convo) assistant(l *line) (out []event.Event) {
	if l.Message == nil {
		return nil
	}
	s, m := c.scope(l), l.Message
	// The first message of a sub-agent shows its model, long before the agent ends. The model
	// of the main agent is a fact of the session. The ID names the message, so that a log that
	// is read again, or the output stream, gives the same event.
	if s.agent != "" && m.ID != "" && real(m.Model) && c.models[s.agent] != m.Model {
		if len(c.models) >= maxOpenCalls {
			clear(c.models)
		}
		c.models[s.agent] = m.Model
		out = append(out, s.agentModel(s.agent, m.ID+":"+m.Model, m.Model))
	}
	for _, b := range blocks(m.Content) {
		switch b.Type {
		case "text":
			out = append(out, s.assistantMessage(c.prompts[s.agent], b.Text)...)
		case "tool_use":
			if b.ID == "" {
				continue
			}
			t := toolCall{ID: b.ID, Name: b.Name, Input: b.Input, Agent: s.agent}
			c.remember(t)
			out = append(out, s.toolStart(t, c.cwd))
		}
	}
	if u := m.Usage; u != nil && m.ID != "" && m.Model != "<synthetic>" {
		if n, ok := c.used[m.ID]; !ok || u.Output > n {
			if len(c.used) > maxOpenCalls {
				clear(c.used)
			}
			c.used[m.ID] = u.Output
			out = append(out, s.usage(m.ID, m.Model, *u))
		}
	}
	return out
}

// results handles the tool results in a user message.
func (c *convo) results(l *line, list []block) (out []event.Event) {
	s := c.scope(l)
	response := l.ToolUseResult
	if len(response) == 0 {
		response = l.ToolUseResult2
	}
	for _, b := range list {
		if b.Type != "tool_result" || b.ToolUseID == "" {
			continue
		}
		call, ok := c.calls[b.ToolUseID]
		if !ok {
			call = toolCall{ID: b.ToolUseID, Agent: s.agent}
		}
		delete(c.calls, b.ToolUseID)
		r := toolResult{Status: event.StatusCompleted, Text: blockText(b.Content), WriteCreate: l.WriteKind == "create"}
		if len(response) > 0 && response[0] == '{' {
			r.Response = response
		}
		end := l.callEnd.status()
		for _, m := range l.ResultMeta {
			if m.ID == b.ToolUseID {
				end = m.status()
			}
		}
		if b.IsError {
			r.Status, r.Error = event.StatusFailed, r.Text
			if end != "" {
				r.Status = end
			}
			if end == event.StatusCancelled { // the text only tells the model to stop
				r.Text, r.Error = "", "Interrupted"
			}
		}
		out = append(out, s.toolEnd(call, r, c.cwd)...)
	}
	return out
}

var (
	noticeTask   = regexp.MustCompile(`<task-id>([A-Za-z0-9_-]{1,128})</task-id>`)
	noticeCall   = regexp.MustCompile(`<tool-use-id>([A-Za-z0-9_-]{1,128})</tool-use-id>`)
	noticeStatus = regexp.MustCompile(`<status>([a-z_]{1,32})</status>`)
	noticeResult = regexp.MustCompile(`(?s)<result>(.*?)</result>`)
)

// notice reads the end of a background agent from a notification of the provider.
func (c *convo) notice(s scope, text string) []event.Event {
	id, st := noticeTask.FindStringSubmatch(text), noticeStatus.FindStringSubmatch(text)
	if id == nil || st == nil {
		return nil
	}
	known := false
	c.a.sessions.with(s.ext, func(x *session) { known = x.children[id[1]] })
	if call := noticeCall.FindStringSubmatch(text); call != nil && !known {
		_, known = c.callers[call[1]]
	}
	if !known {
		return nil // a background command, or an agent that has ended already
	}
	s.agent = id[1]
	result := ""
	if m := noticeResult.FindStringSubmatch(text); m != nil {
		result = strings.TrimSpace(m[1])
	}
	return endOf(s, st[1], result)
}

func endOf(s scope, status, result string) []event.Event {
	switch status {
	case "completed":
		return []event.Event{s.agentEnd(event.StatusCompleted, result, "")}
	case "failed":
		return []event.Event{s.agentEnd(event.StatusFailed, "", result)}
	case "killed", "stopped", "cancelled":
		return []event.Event{s.agentEnd(event.StatusCancelled, "", result)}
	}
	return nil
}

// logLine turns one line of a session log into events.
func (c *convo) logLine(ctx context.Context, raw []byte) []event.Event {
	if !relevant(raw) {
		return nil
	}
	var l line
	if json.Unmarshal(raw, &l) != nil || l.session() == "" {
		return nil
	}
	if l.Type == "custom-title" || l.Type == "ai-title" {
		title := l.CustomTitle + l.AITitle
		if title == "" {
			return nil
		}
		if l.at().IsZero() { // these lines have no time; the last activity is a safe one
			c.a.sessions.with(l.session(), func(x *session) { l.Timestamp = x.metaAt })
			if l.at().IsZero() {
				return nil
			}
		}
		s := c.scope(&l)
		return []event.Event{s.event(event.SessionUpdated, "session:title:"+hash([]byte(title)), "", event.Session{Title: clip(title, 500)})}
	}
	if l.at().IsZero() || l.Type != "user" && l.Type != "assistant" {
		return nil
	}
	if l.Cwd != "" {
		c.cwd = l.Cwd
	}
	s := c.scope(&l)
	m := meta{cwd: l.Cwd, branch: l.GitBranch, version: l.Version, entrypoint: l.Entrypoint, mode: l.Mode}
	if l.Type == "assistant" && l.Message != nil && real(l.Message.Model) {
		m.model = l.Message.Model
	}
	out := s.facts(ctx, m)
	if l.Type == "assistant" {
		out = append(out, c.assistant(&l)...)
		if s.agent == "" && l.Message != nil && l.Message.StopReason == "end_turn" && c.recent(l.at()) {
			busy := false
			c.a.sessions.with(s.ext, func(x *session) { busy = x.busy() })
			if !busy {
				out = append(out, s.status(event.SessionIdle, l.Message.ID, ""))
			}
			out = append(out, s.mainStatus(event.StatusIdle, l.Message.ID))
		}
		return out
	}
	if l.PromptID != "" {
		c.prompts[s.agent] = l.PromptID
	}
	if l.Message == nil {
		return out
	}
	list := blocks(l.Message.Content)
	if ends := c.results(&l, list); len(ends) > 0 {
		return append(out, ends...)
	}
	text := blockText(l.Message.Content)
	if text == "" || l.IsMeta {
		return out
	}
	if s.agent != "" || l.IsSidechain {
		if s.agent != "" && l.ParentUUID == nil { // the first message is the assignment
			out = append(out, s.agentStart(event.Agent{Description: clip(text, maxText)}),
				s.event(event.AgentUpdated, "agent:"+s.agent+":assignment", "", event.Agent{Description: clip(text, maxText)}))
		}
		return out
	}
	key := l.PromptID
	if key == "" {
		key = l.UUID
	}
	generated := l.IsCompact || l.Origin.Kind == "task-notification" || l.PromptSource == "system"
	out = append(out, s.userMessage(key, text, generated))
	if generated {
		out = append(out, c.notice(s, text)...)
	}
	if c.recent(l.at()) {
		if strings.HasPrefix(text, "[Request interrupted by user") {
			out = append(out, s.status(event.SessionIdle, l.UUID, ""), s.mainStatus(event.StatusIdle, l.UUID))
		} else if !l.IsCompact {
			out = append(out, s.status(event.SessionActive, key, ""), s.mainStatus(event.StatusRunning, key))
		}
	}
	return out
}

var kinds = [][]byte{[]byte(`"type":"user"`), []byte(`"type":"assistant"`), []byte(`"type":"custom-title"`), []byte(`"type":"ai-title"`)}

// relevant avoids decoding the large lines that are never used.
func relevant(raw []byte) bool {
	for _, k := range kinds {
		if bytes.Contains(raw, k) {
			return true
		}
	}
	return false
}
