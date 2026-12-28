package rollout

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/codex/internal/shell"
	"missioncontrol/providers/contracts"
)

// maxText bounds text before redaction. The pipeline applies the real limits.
const maxText = 64 << 10

// conversion turns the lines of one log into events.
type conversion struct {
	env     contracts.Env
	t       *thread
	ext     string // session ID under which the thread is reported
	session uuid.UUID
	managed bool
}

// agent is the external agent ID of this log; empty for the main agent.
func (c *conversion) agent() string {
	if c.t.sub {
		return c.t.id
	}
	return ""
}

func (c *conversion) event(at time.Time, typ event.Type, key, summary string, payload any) event.Event {
	agent := c.agent()
	e := event.Event{
		EventID: event.ID(c.session, key), SchemaVersion: event.SchemaVersion, Type: typ, Timestamp: at.UTC(),
		Provider: ID, MachineID: c.env.MachineID, SessionID: event.Ptr(c.session),
		AgentID:  event.Ptr(event.AgentID(c.session, agent)),
		External: event.External{Session: c.ext, Agent: agent},
		Source:   event.SourceLog, Basis: event.Reported, Severity: event.Info, Summary: summary,
	}
	e.SetPayload(payload)
	return e
}

// skip reports whether another channel reports this turn.
func (c *conversion) skip(turn string) bool {
	return c.managed && !c.t.sub && c.t.triggers[turn] == "exec"
}

// line turns one line into events. Unknown lines give none. The raw model items
// (response_item), which hold reasoning and instructions, are never decoded.
func (c *conversion) line(ctx context.Context, b []byte) []event.Event {
	var l line
	if json.Unmarshal(b, &l) != nil || l.Timestamp.IsZero() {
		return nil
	}
	switch l.Type {
	case "session_meta":
		return c.sessionStart(ctx, l)
	case "turn_context":
		var tc turnContext
		if json.Unmarshal(l.Payload, &tc) == nil {
			return c.context(ctx, l.Timestamp, tc)
		}
	case "token_usage_record":
		var u usageRecord
		if json.Unmarshal(l.Payload, &u) == nil {
			return c.usage(l.Timestamp, u)
		}
	case "event_msg":
		var m eventMsg
		if json.Unmarshal(l.Payload, &m) == nil {
			return c.message(l.Timestamp, m)
		}
	}
	return nil
}

func (c *conversion) repository(ctx context.Context, cwd string, at time.Time) *event.Repository {
	if c.env.Repository == nil || cwd == "" {
		return nil
	}
	r := c.env.Repository(ctx, cwd)
	if r != nil && r.Kind == "git" && time.Since(at) > 10*time.Minute {
		r.Branch, r.Commit = "", "" // the current ones say nothing about the past
	}
	return r
}

func (c *conversion) sessionStart(ctx context.Context, l line) []event.Event {
	// A sub-agent is no session, and the channel of a managed one reports its start.
	if c.t.sub || c.managed {
		return nil
	}
	at := c.t.created
	p := event.Session{Cwd: c.t.cwd, Repository: c.repository(ctx, c.t.cwd, at), ClientVersion: c.t.version, Entrypoint: c.t.originator}
	return []event.Event{
		c.event(at, event.SessionStarted, "session:start", "Session started", p),
		c.event(at, event.AgentStarted, "agent:main:start", "Main agent", event.Agent{IsMain: true, Role: "main", Status: event.StatusIdle}),
	}
}

func (c *conversion) context(ctx context.Context, at time.Time, tc turnContext) []event.Event {
	if c.skip(tc.TurnID) {
		return nil
	}
	if tc.Cwd != "" {
		c.t.cwd = tc.Cwd
	}
	key := tc.TurnID + ":" + hash(fmt.Append(nil, tc.Cwd, "\x1f", tc.Model, "\x1f", tc.Approval))
	if key == c.t.facts {
		return nil
	}
	c.t.facts = key
	if c.t.sub {
		if tc.Model == "" {
			return nil
		}
		return []event.Event{c.event(at, event.AgentUpdated, "agent:"+c.t.id+":model:"+key, "", event.Agent{Model: tc.Model})}
	}
	return []event.Event{c.event(at, event.SessionUpdated, "session:facts:"+key, "", event.Session{
		Cwd: tc.Cwd, Repository: c.repository(ctx, tc.Cwd, at), Model: tc.Model, PermissionMode: tc.Approval,
		ClientVersion: c.t.version, Entrypoint: c.t.originator})}
}

func (c *conversion) usage(at time.Time, u usageRecord) []event.Event {
	if u.ResponseID == "" || u.ThreadID != "" && u.ThreadID != c.t.id || c.skip(u.TurnID) {
		return nil
	}
	n := u.Usage
	return []event.Event{c.event(at, event.UsageUpdated, fmt.Sprintf("usage:%s:%d", u.ResponseID, n.Output), "", event.Usage{
		Key: u.ResponseID, Scope: "message", Model: u.Model, InputTokens: max(0, n.Input-n.Cached-n.CacheWrite),
		OutputTokens: n.Output, CacheReadTokens: n.Cached, CacheCreationTokens: n.CacheWrite})}
}

func (c *conversion) message(at time.Time, m eventMsg) []event.Event {
	if m.Type == "task_started" {
		if m.TurnID == "" {
			return nil
		}
		if len(c.t.triggers) >= maxTurns {
			clear(c.t.triggers)
		}
		c.t.turn, c.t.triggers[m.TurnID] = m.TurnID, m.Attribution.Trigger
	}
	turn := first(m.TurnID, c.t.turn)
	if c.skip(turn) || m.ThreadID != "" && m.ThreadID != c.t.id { // or a copy of another thread
		return nil
	}
	switch m.Type {
	case "task_started":
		return c.turnStart(at, turn)
	case "task_complete":
		if m.Error != nil {
			return c.turnEnd(at, turn, event.StatusFailed, "", m.Error.Message)
		}
		return c.turnEnd(at, turn, event.StatusCompleted, m.LastMessage, "")
	case "turn_aborted":
		return c.turnEnd(at, turn, event.StatusCancelled, "", m.Reason)
	case "item_completed":
		if m.Item != nil && m.Item.ID != "" {
			return c.item(at, turn, m)
		}
	case "user_message", "agent_message":
		if !c.t.legacy || c.t.items || m.Message == "" {
			return nil // repeats an item
		}
		id := hash([]byte(m.Message))
		if m.Type == "user_message" {
			return c.userMessage(at, turn, id, m.Message)
		}
		return c.assistantMessage(at, turn, id, m.Message)
	}
	return nil
}

func (c *conversion) turnStart(at time.Time, turn string) []event.Event {
	if !c.t.sub {
		return []event.Event{
			c.event(at, event.SessionUpdated, "session:active:"+turn, "", event.Session{Status: event.SessionActive}),
			c.event(at, event.AgentUpdated, "agent:main:running:"+turn, "", event.Agent{Status: event.StatusRunning, IsMain: true}),
		}
	}
	if c.t.started {
		return []event.Event{c.event(at, event.AgentUpdated, "agent:"+c.t.id+":running:"+turn, "", event.Agent{Status: event.StatusRunning})}
	}
	c.t.started = true
	e := c.event(at, event.AgentStarted, "agent:"+c.t.id+":start", "Agent started: "+oneLine(c.t.name), event.Agent{
		Name: c.t.name, AgentType: c.t.kind, Status: event.StatusRunning})
	e.ParentAgentID = event.Ptr(event.AgentID(c.session, c.t.parent))
	return []event.Event{e}
}

// turnEnd makes the session idle. There is no record of the end of a session.
func (c *conversion) turnEnd(at time.Time, turn, status, result, errText string) []event.Event {
	if turn == "" {
		return nil
	}
	if !c.t.sub {
		return []event.Event{
			c.event(at, event.SessionUpdated, "session:idle:"+turn, "", event.Session{Status: event.SessionIdle}),
			c.event(at, event.AgentUpdated, "agent:main:idle:"+turn, "", event.Agent{Status: event.StatusIdle, IsMain: true}),
		}
	}
	typ, sum := event.AgentCompleted, "Agent completed"
	if status != event.StatusCompleted {
		typ, sum = event.AgentFailed, "Agent "+strings.ToLower(status)
	}
	if c.t.internal {
		result = "" // a verdict for Codex, not an answer to anyone
	}
	e := c.event(at, typ, "agent:"+c.t.id+":end:"+turn, sum, event.Agent{Status: status, Result: clip(result, maxText), Error: clip(errText, maxText)})
	if typ == event.AgentFailed {
		e.Severity = event.Error
	}
	return []event.Event{e}
}

func (c *conversion) userMessage(at time.Time, turn, id, text string) []event.Event {
	if c.t.sub || strings.TrimSpace(text) == "" { // nobody writes to a sub-agent through its own log
		return nil
	}
	return []event.Event{c.event(at, event.MessageUser, "prompt:"+c.t.id+":"+turn+":"+id, oneLine(text),
		event.Message{Text: clip(text, maxText), Truncated: len(text) > maxText})}
}

func (c *conversion) assistantMessage(at time.Time, turn, id, text string) []event.Event {
	text = strings.TrimSpace(text)
	if c.t.internal || text == "" {
		return nil
	}
	return []event.Event{c.event(at, event.MessageAssistant, "say:"+c.t.id+":"+turn+":"+id, oneLine(text),
		event.Message{Text: clip(text, maxText), Truncated: len(text) > maxText})}
}

func (c *conversion) item(at time.Time, turn string, m eventMsg) []event.Event {
	i := m.Item
	end := at
	if m.CompletedMS > 0 {
		end = time.UnixMilli(m.CompletedMS)
	}
	start := time.Time{}
	if m.StartedMS > 0 {
		start = time.UnixMilli(m.StartedMS)
	}
	switch i.Type {
	case "UserMessage":
		c.t.items = true
		return c.userMessage(end, turn, i.ID, i.text())
	case "AgentMessage":
		c.t.items = true
		return c.assistantMessage(end, turn, i.ID, i.text())
	case "CommandExecution":
		return c.command(start, end, i)
	case "FileChange":
		return c.fileChange(start, end, i)
	case "McpToolCall":
		t := event.Tool{Name: "mcp__" + i.Server + "__" + i.Tool, Kind: "mcp", Input: inputMap(i.Arguments), DurationMS: i.Duration.ms()}
		if i.Result != nil {
			t.OutputExcerpt, t.Truncated = excerpt(blockText(i.Result.Content))
		}
		return c.tool(start, end, i.ID, t, i.Status, i.Result != nil && i.Result.IsError)
	case "WebSearch":
		t := event.Tool{Name: "web_search", Kind: "web", InputSummary: oneLine(i.Query)}
		if i.Query != "" {
			t.Input = map[string]any{"query": clip(i.Query, maxText)}
		}
		return c.tool(start, end, i.ID, t, i.Status, false)
	}
	return nil
}

// tool reports a call that Codex logs when it is over: its start, if the time of the
// start is known, and its end.
func (c *conversion) tool(start, end time.Time, id string, t event.Tool, status string, failed bool) []event.Event {
	sum := t.Name
	if t.InputSummary != "" {
		sum += ": " + t.InputSummary
	}
	var out []event.Event
	if !start.IsZero() {
		s := event.Tool{Name: t.Name, Kind: t.Kind, InputSummary: t.InputSummary, Input: t.Input}
		if t.Command != nil {
			s.Command = &event.Command{Command: t.Command.Command, Cwd: t.Command.Cwd}
		}
		e := c.event(start, event.ToolStarted, "tool:"+id+":start", sum, s)
		e.External.ToolCall = id
		out = append(out, e)
	}
	typ := event.ToolCompleted
	switch {
	case status == "declined":
		typ, t.Status = event.ToolFailed, event.StatusDenied
	case status == "failed" || failed:
		typ, t.Status = event.ToolFailed, event.StatusFailed
	}
	e := c.event(end, typ, "tool:"+id+":end", sum, t)
	e.External.ToolCall = id
	if typ == event.ToolFailed {
		e.Severity = event.Warn
		e.Summary += " (" + strings.ToLower(t.Status) + ")"
	}
	return append(out, e)
}

// script returns what a command runs, without the shell around it.
func script(argv []string) string {
	if len(argv) == 3 && (argv[1] == "-lc" || argv[1] == "-c") {
		switch filepath.Base(argv[0]) {
		case "sh", "bash", "zsh":
			return argv[2]
		}
	}
	return strings.Join(argv, " ")
}

// reads reports whether the output is what is in files. Codex gives its own view of the
// command, but calls much unknown.
func (i *item) reads(script string) bool {
	for _, p := range i.Parsed {
		if p.Type == "read" || p.Type == "search" {
			return true
		}
	}
	return shell.Reads(script)
}

func path(s string) string {
	if strings.HasPrefix(s, "file:") {
		if u, err := url.Parse(s); err == nil {
			return u.Path
		}
	}
	return s
}

func (d *duration) ms() *int64 {
	if d == nil {
		return nil
	}
	n := d.Secs*1000 + d.Nanos/1e6
	return &n
}

func (c *conversion) command(start, end time.Time, i *item) []event.Event {
	cmd, cwd := script(i.Command), path(i.Cwd)
	t := event.Tool{Name: "exec_command", Kind: "command", InputSummary: oneLine(cmd), DurationMS: i.Duration.ms(),
		Input:   map[string]any{"command": clip(cmd, maxText)},
		Command: &event.Command{Command: clip(cmd, maxText), Cwd: cwd, ExitCode: i.ExitCode}}
	if !i.reads(cmd) { // the contents of files are not captured
		t.OutputExcerpt, t.Truncated = excerpt(i.Output)
	}
	out := c.tool(start, end, i.ID, t, i.Status, false)
	if i.Status != "completed" {
		return out
	}
	// Codex works out from the command which files it read, so this is an inference.
	seen := map[string]bool{}
	for _, p := range i.Parsed {
		file := path(p.Path)
		if p.Type != "read" || file == "" {
			continue
		}
		if !filepath.IsAbs(file) && cwd != "" {
			file = filepath.Join(cwd, file)
		}
		if seen[file] {
			continue
		}
		seen[file] = true
		e := c.event(end, event.FileRead, "file:"+i.ID+":"+file, "read "+file, event.File{Path: file, Change: "read"})
		e.External.ToolCall, e.Basis = i.ID, event.Inferred
		out = append(out, e)
	}
	return out
}

func (c *conversion) fileChange(start, end time.Time, i *item) []event.Event {
	paths := make([]string, 0, len(i.Changes))
	for p := range i.Changes {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	t := event.Tool{Name: "apply_patch", Kind: "file_write", InputSummary: oneLine(strings.Join(paths, " ")),
		Input: map[string]any{"files": paths}}
	out := c.tool(start, end, i.ID, t, i.Status, false)
	if i.Status != "completed" {
		return out
	}
	add := func(file string, f event.File) {
		f.Path = file
		e := c.event(end, event.FileModified, "file:"+i.ID+":"+file, f.Change+" "+file, f)
		e.External.ToolCall = i.ID
		out = append(out, e)
	}
	for _, p := range paths {
		ch, file := i.Changes[p], path(p)
		switch ch.Type {
		case "add":
			lines := split(ch.Content)
			added, removed := len(lines), 0
			f := event.File{Change: "created", Added: &added, Removed: &removed}
			if added > 0 {
				f.Patch = clip(fmt.Sprintf("@@ -0,0 +1,%d @@\n+%s\n", added, strings.Join(lines, "\n+")), maxText)
			}
			add(file, f)
		case "delete":
			add(file, event.File{Change: "deleted"})
		case "update":
			f := event.File{Change: "modified"}
			if ch.Diff != "" {
				added, removed, hunk := 0, 0, false
				for _, l := range split(ch.Diff) {
					switch {
					case strings.HasPrefix(l, "@@"):
						hunk = true
					case hunk && strings.HasPrefix(l, "+"):
						added++
					case hunk && strings.HasPrefix(l, "-"):
						removed++
					}
				}
				f.Added, f.Removed, f.Patch = &added, &removed, clip(ch.Diff, maxText)
			}
			if to := path(ch.Move); to != "" && to != file {
				add(file, event.File{Change: "deleted"})
				file, f.Change = to, "created"
			}
			add(file, f)
		}
	}
	return out
}

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func inputMap(raw json.RawMessage) map[string]any {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	for k, v := range m {
		if s, ok := v.(string); ok {
			m[k] = clip(s, maxText)
		}
	}
	return m
}

func blockText(raw json.RawMessage) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var out []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			out = append(out, b.Text)
		}
	}
	return strings.Join(out, "\n")
}

func excerpt(s string) (string, bool) { return clip(s, maxText), len(s) > maxText }

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

func clip(s string, n int) string {
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// oneLine makes a short text for a summary.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(clip(s, 2000)), " ")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:159]) + "…"
	}
	return s
}
