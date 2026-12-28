package rollout

import (
	"encoding/json"
	"strings"
	"time"
)

const maxTurns = 5000

// line is one entry of a log.
type line struct {
	Timestamp time.Time       `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// sessionMeta is the first line. Its base instructions are never decoded.
type sessionMeta struct {
	ID           string          `json:"id"`
	SessionID    string          `json:"session_id"` // the root thread of a sub-agent
	ParentID     string          `json:"parent_thread_id"`
	Timestamp    time.Time       `json:"timestamp"`
	Cwd          string          `json:"cwd"`
	Originator   string          `json:"originator"`
	Version      string          `json:"cli_version"`
	Source       json.RawMessage `json:"source"` // a name, or the description of a sub-agent
	ThreadSource string          `json:"thread_source"`
	HistoryMode  string          `json:"history_mode"`
	Nickname     string          `json:"agent_nickname"`
	AgentPath    string          `json:"agent_path"`
}

type subagentSource struct {
	Subagent *struct {
		Other string `json:"other"`
		Spawn *struct {
			ParentID string `json:"parent_thread_id"`
			Path     string `json:"agent_path"`
			Nickname string `json:"agent_nickname"`
			Role     string `json:"agent_role"`
		} `json:"thread_spawn"`
	} `json:"subagent"`
}

// thread is what is known about the thread of one log, from its lines so far.
type thread struct {
	id, root   string
	sub        bool
	internal   bool   // a thread that Codex runs for itself, such as the approval reviewer
	parent     string // thread of the parent agent; empty for the main agent
	name, kind string // of a sub-agent

	originator, version, cwd string
	created                  time.Time
	legacy                   bool // no item_completed lines; messages are plain events

	turn     string            // the current turn
	triggers map[string]string // what started each turn
	items    bool              // item_completed gives the messages
	started  bool              // the start of the sub-agent is reported
	facts    string            // the session facts of the last turn context
}

func newThread(l line) *thread {
	var m sessionMeta
	if json.Unmarshal(l.Payload, &m) != nil || m.ID == "" {
		return nil
	}
	t := &thread{id: m.ID, root: m.ID, originator: m.Originator, version: m.Version, cwd: m.Cwd, created: m.Timestamp,
		legacy: m.HistoryMode != "paginated", triggers: map[string]string{}}
	if t.created.IsZero() {
		t.created = l.Timestamp
	}
	var src subagentSource
	_ = json.Unmarshal(m.Source, &src) // most sources are only a name
	t.sub = src.Subagent != nil || m.ThreadSource == "subagent" || m.ThreadSource == "guardian_review"
	if !t.sub {
		return t
	}
	parent, path, nick := m.ParentID, m.AgentPath, m.Nickname
	if s := src.Subagent; s != nil {
		if s.Spawn != nil {
			parent = first(s.Spawn.ParentID, parent)
			path, nick, t.kind = first(s.Spawn.Path, path), first(s.Spawn.Nickname, nick), s.Spawn.Role
		}
		if s.Other != "" {
			t.internal, t.kind = true, s.Other
		}
	}
	t.internal = t.internal || m.ThreadSource == "guardian_review"
	t.root = first(m.SessionID, parent, m.ID)
	if t.root == t.id {
		t.root = first(parent, t.id)
	}
	if parent != t.root && parent != t.id {
		t.parent = parent
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		path = path[i+1:]
	}
	t.name = first(nick, path, t.kind)
	return t
}

func first(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// eventMsg is the payload of an event_msg line, of any type.
type eventMsg struct {
	Type        string `json:"type"`
	TurnID      string `json:"turn_id"`
	ThreadID    string `json:"thread_id"`
	Attribution struct {
		Trigger string `json:"turn_trigger"`
	} `json:"turn_attribution"`
	LastMessage string `json:"last_agent_message"`
	Error       *struct {
		Message string `json:"message"`
	} `json:"error"`
	Reason      string `json:"reason"`
	Message     string `json:"message"` // user_message and agent_message
	StartedMS   int64  `json:"started_at_ms"`
	CompletedMS int64  `json:"completed_at_ms"`
	Item        *item  `json:"item"`
}

// item is a finished step of a turn. Reasoning items have no field here on purpose.
type item struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`

	// CommandExecution
	Command []string `json:"command"`
	Cwd     string   `json:"cwd"`
	Parsed  []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	} `json:"parsed_cmd"`
	Status   string    `json:"status"`
	Output   string    `json:"aggregated_output"`
	ExitCode *int      `json:"exit_code"`
	Duration *duration `json:"duration"`

	// FileChange
	Changes map[string]change `json:"changes"`

	// McpToolCall
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Result    *struct {
		Content json.RawMessage `json:"content"`
		IsError bool            `json:"isError"`
	} `json:"result"`

	// WebSearch
	Query string `json:"query"`
}

func (i *item) text() string {
	var out []string
	for _, c := range i.Content {
		if (c.Type == "text" || c.Type == "Text") && c.Text != "" {
			out = append(out, c.Text)
		}
	}
	return strings.Join(out, "\n")
}

type duration struct {
	Secs  int64 `json:"secs"`
	Nanos int64 `json:"nanos"`
}

type change struct {
	Type    string `json:"type"` // add, update or delete
	Content string `json:"content"`
	Diff    string `json:"unified_diff"`
	Move    string `json:"move_path"`
}

type turnContext struct {
	TurnID   string `json:"turn_id"`
	Cwd      string `json:"cwd"`
	Model    string `json:"model"`
	Approval string `json:"approval_policy"`
}

// usageRecord is the usage of one response of the model.
type usageRecord struct {
	ThreadID   string `json:"thread_id"`
	TurnID     string `json:"turn_id"`
	ResponseID string `json:"response_id"`
	Model      string `json:"model"`
	Usage      struct {
		Input      int64 `json:"input_tokens"` // includes the two cache counts
		Cached     int64 `json:"cached_input_tokens"`
		CacheWrite int64 `json:"cache_write_input_tokens"`
		Output     int64 `json:"output_tokens"` // includes reasoning
	} `json:"usage"`
}
