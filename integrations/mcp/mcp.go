// Package mcp is the stdio MCP server of "amc mcp". It only forwards tool calls to the
// control plane, which checks the token, the workspace and all values.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/internal/assistant"
	"missioncontrol/internal/version"
)

const instructions = `Mission Control shows people what AI agents are working on. Use these tools to report your work when the user asks for it.
Start with register_session, then create_task for the goal and create_subtask for the parts. Use report_progress only for progress you can prove, such as finished parts out of a known number. Use report_blocker when you need something. End each task with complete_task or fail_task.`

type prop struct {
	name, typ, desc string
	required        bool
	enum            []string
}

type tool struct {
	name, desc string
	readOnly   bool
	props      []prop
}

func id(name, desc string, required bool) prop {
	return prop{name: name, typ: "uuid", desc: desc, required: required}
}
func str(name, desc string, required bool) prop {
	return prop{name: name, typ: "string", desc: desc, required: required}
}

var tools = []tool{
	{"register_session", "Registers this conversation. Call it once, first. Returns session_id.", false, []prop{str("title", "What the conversation is about", true), str("client", "Name of the app, for example claude-app", false)}},
	{"register_agent", "Registers a helper agent of this session. Returns agent_id.", false, []prop{id("session_id", "From register_session", true), str("name", "Name of the agent", true), str("role", "What it does", false), id("task_id", "The task it works on", false), id("parent_agent_id", "The agent that started it, if that is not the main agent", false)}},
	{"create_task", "Creates a task. Returns task_id.", false, []prop{str("title", "Short goal", true), str("description", "Details", false), id("session_id", "From register_session", false), {name: "acceptance_criteria", typ: "strings", desc: "Checks that show the task is done. A person confirms them."}, {name: "tags", typ: "strings", desc: "Labels"}, {name: "status", typ: "string", desc: "Default READY", enum: []string{"READY", "PLANNING", "RUNNING"}}}},
	{"create_subtask", "Creates a task below another task. Returns task_id.", false, []prop{id("parent_task_id", "The task above", true), str("title", "Short goal", true), str("description", "Details", false), id("session_id", "From register_session", false), {name: "acceptance_criteria", typ: "strings", desc: "Checks that show the task is done"}, {name: "status", typ: "string", desc: "Default READY", enum: []string{"READY", "PLANNING", "RUNNING"}}}},
	{"update_task", "Changes the status, the plan, the title or the description of a task.", false, []prop{id("task_id", "The task", true), {name: "status", typ: "string", desc: "New status", enum: []string{"READY", "PLANNING", "RUNNING", "BLOCKED", "WAITING_FOR_USER", "WAITING_FOR_AGENT"}}, str("reason", "Why the status changes", false), str("plan", "The plan, as Markdown", false), str("title", "New title", false), str("description", "New description", false)}},
	{"report_progress", "Reports measured progress of a task.", false, []prop{id("task_id", "The task", true), {name: "progress", typ: "fraction", desc: "From 0 to 1", required: true}, str("note", "What the number is based on, for example: 3 of 5 files", true)}},
	{"report_activity", "Says what an agent is doing now.", false, []prop{id("session_id", "From register_session", true), str("activity", "One short line", true), id("agent_id", "Default: the main agent", false), {name: "status", typ: "string", desc: "Status of the agent. Default RUNNING", enum: []string{"RUNNING", "IDLE", "COMPLETED", "FAILED"}}}},
	{"report_blocker", "Marks a task as blocked and says why.", false, []prop{id("task_id", "The task", true), str("reason", "What is missing", true), {name: "needs_user", typ: "boolean", desc: "True if a person must act"}}},
	{"attach_artifact", "Attaches a text or a link to a task.", false, []prop{id("task_id", "The task", true), str("title", "Name", true), str("kind", "For example document, report, diff or link", false), str("content", "The text. Give content or uri.", false), str("uri", "The link", false), str("mime", "Media type of the content", false)}},
	{"complete_task", "Reports that a task is done. Tasks with open acceptance criteria then wait for a person.", false, []prop{id("task_id", "The task", true), str("result", "Short summary of the result", false)}},
	{"fail_task", "Reports that a task failed.", false, []prop{id("task_id", "The task", true), str("error", "What went wrong", true)}},
	{"get_task", "Reads one task with its children, dependencies and sessions.", true, []prop{id("task_id", "The task", true)}},
	{"list_tasks", "Lists the newest tasks of the workspace.", true, []prop{str("status", "Comma-separated statuses, for example RUNNING,BLOCKED", false), {name: "limit", typ: "integer", desc: "1 to 100, default 30"}}},
	{"get_workspace_context", "Reads the workspace: projects, repositories and open tasks.", true, nil},
}

func schema(t tool) map[string]any {
	props, required := map[string]any{}, []string{}
	for _, p := range t.props {
		s := map[string]any{"description": p.desc, "type": p.typ}
		switch p.typ {
		case "uuid":
			s["type"], s["format"] = "string", "uuid"
		case "strings":
			s["type"], s["items"] = "array", map[string]any{"type": "string"}
		case "fraction":
			s["type"], s["minimum"], s["maximum"] = "number", 0, 1
		}
		if p.enum != nil {
			s["enum"] = p.enum
		}
		props[p.name] = s
		if p.required {
			required = append(required, p.name)
		}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

// New builds the server. base is the address of the control plane.
func New(base, token string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "mission-control", Version: version.Version}, &sdk.ServerOptions{Instructions: instructions})
	c := newClient(base, token, "/mcp/call")
	for _, t := range tools {
		c.add(s, t.name, t.desc, t.readOnly, schema(t))
	}
	return s
}

// NewAssistant builds the server for a conversation with the assistant. token is that of
// the collector, which may act only for its own running conversations.
func NewAssistant(base, token, execution string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: assistant.Server, Version: version.Version}, nil)
	c := newClient(base, token, "/assistant/call")
	c.execution = execution
	for i := range assistant.Tools {
		t := &assistant.Tools[i]
		c.add(s, t.Name, t.About, t.ReadOnly, t.Schema())
	}
	return s
}

func newClient(base, token, path string) *client {
	return &client{base: strings.TrimSuffix(base, "/"), path: path, token: token, http: &http.Client{Timeout: 30 * time.Second}}
}

// Call carries out one tool call.
type Call func(ctx context.Context, tool string, arguments json.RawMessage) (json.RawMessage, error)

// NewKnowledge builds the server with which a run looks into its knowledge.
func NewKnowledge(call Call) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: assistant.KnowledgeServer, Version: version.Version}, nil)
	for i := range assistant.KnowledgeTools {
		t := &assistant.KnowledgeTools[i]
		add(s, call, t.Name, t.About, t.ReadOnly, t.Schema())
	}
	return s
}

func (c *client) add(s *sdk.Server, name, about string, readOnly bool, schema map[string]any) {
	add(s, c.call, name, about, readOnly, schema)
}

func add(s *sdk.Server, call Call, name, about string, readOnly bool, schema map[string]any) {
	no := false
	s.AddTool(&sdk.Tool{Name: name, Description: about, InputSchema: schema, Annotations: &sdk.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: &no}},
		func(ctx context.Context, r *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			b, err := call(ctx, name, r.Params.Arguments)
			if err != nil { // the model can read and correct it
				return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: err.Error()}}}, nil
			}
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(b)}}}, nil
		})
}

// Run serves stdin and stdout until the client closes them.
func Run(ctx context.Context, s *sdk.Server) error {
	err := s.Run(ctx, &sdk.StdioTransport{})
	if errors.Is(err, io.EOF) || ctx.Err() != nil {
		return nil
	}
	return err
}

type client struct {
	base, path, token string
	execution         string // of an assistant
	http              *http.Client
}

func (c *client) call(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	in := map[string]any{"tool": name, "arguments": args}
	if c.execution != "" {
		in["execution_id"] = c.execution
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/v1"+c.path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Mission Control is not reachable at %s", c.base)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var out struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string            `json:"message"`
			Fields  map[string]string `json:"fields"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("Mission Control answered %s", res.Status)
	}
	if out.Error != nil {
		msg := out.Error.Message
		for f, m := range out.Error.Fields {
			if m != msg {
				msg += " " + f + ": " + m + "."
			}
		}
		return nil, errors.New(msg)
	}
	return out.Result, nil
}
