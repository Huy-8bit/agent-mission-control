// Package event defines the normalized, provider-independent event envelope.
// It must not import any other package of this module.
package event

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const (
	SchemaVersion = 1
	// MaxSize is the largest accepted JSON encoding of one event.
	MaxSize = 256 << 10
	// MaxFuture is the tolerated clock skew of a collector.
	MaxFuture = 24 * time.Hour
)

type Type string

const (
	SessionStarted     Type = "session.started"
	SessionUpdated     Type = "session.updated"
	SessionEnded       Type = "session.ended"
	MessageUser        Type = "message.user"
	MessageAssistant   Type = "message.assistant"
	TaskCreated        Type = "task.created"
	TaskStarted        Type = "task.started"
	TaskUpdated        Type = "task.updated"
	TaskCompleted      Type = "task.completed"
	TaskFailed         Type = "task.failed"
	AgentStarted       Type = "agent.started"
	AgentUpdated       Type = "agent.updated"
	AgentCompleted     Type = "agent.completed"
	AgentFailed        Type = "agent.failed"
	ToolStarted        Type = "tool.started"
	ToolCompleted      Type = "tool.completed"
	ToolFailed         Type = "tool.failed"
	CommandStarted     Type = "command.started"
	CommandCompleted   Type = "command.completed"
	FileRead           Type = "file.read"
	FileModified       Type = "file.modified"
	ApprovalRequested  Type = "approval.requested"
	ApprovalResolved   Type = "approval.resolved"
	ArtifactCreated    Type = "artifact.created"
	UsageUpdated       Type = "usage.updated"
	ExecutionUpdated   Type = "execution.updated"
	NotificationRaised Type = "notification.raised"
	// DeliveryUpdated says what became of a message or a file that a person sent to a run.
	DeliveryUpdated Type = "delivery.updated"
	// PermissionChanged says what became of a new permission mode for a task.
	PermissionChanged Type = "permission.changed"
)

// Types lists every valid type in a stable order.
var Types = []Type{
	SessionStarted, SessionUpdated, SessionEnded, MessageUser, MessageAssistant,
	TaskCreated, TaskStarted, TaskUpdated, TaskCompleted, TaskFailed,
	AgentStarted, AgentUpdated, AgentCompleted, AgentFailed,
	ToolStarted, ToolCompleted, ToolFailed, CommandStarted, CommandCompleted,
	FileRead, FileModified, ApprovalRequested, ApprovalResolved, ArtifactCreated,
	UsageUpdated, ExecutionUpdated, NotificationRaised, DeliveryUpdated, PermissionChanged,
}

var validTypes = func() map[Type]bool {
	m := make(map[Type]bool, len(Types))
	for _, t := range Types {
		m[t] = true
	}
	return m
}()

// Basis says how a fact is known.
type Basis string

const (
	Reported Basis = "reported" // the provider said it
	Measured Basis = "measured" // observed directly, such as a process exit
	Inferred Basis = "inferred" // derived from other observations
	User     Basis = "user"     // decided by a person in Mission Control
)

type Severity string

const (
	Info  Severity = "info"
	Warn  Severity = "warn"
	Error Severity = "error"
)

// Sources of events.
const (
	SourceHook    = "hook"
	SourceLog     = "log"
	SourceStream  = "stream"
	SourceProcess = "process"
	SourceRunner  = "runner"
	SourceMCP     = "mcp"
	SourceAPI     = "api"
	SourceServer  = "server"
	SourceMock    = "mock"
	SourceCustom  = "custom" // "amc emit", for agents without an adapter
)

// External holds the identifiers of the provider, never used as internal keys.
type External struct {
	Session  string `json:"session,omitempty"`
	Agent    string `json:"agent,omitempty"`
	ToolCall string `json:"tool_call,omitempty"`
	Task     string `json:"task,omitempty"`
}

type Event struct {
	EventID       uuid.UUID       `json:"event_id"`
	SchemaVersion int             `json:"schema_version"`
	Type          Type            `json:"event_type"`
	Timestamp     time.Time       `json:"timestamp"`
	Provider      string          `json:"provider"`
	MachineID     uuid.UUID       `json:"machine_id"`
	SessionID     *uuid.UUID      `json:"session_id,omitempty"`
	TaskID        *uuid.UUID      `json:"task_id,omitempty"`
	AgentID       *uuid.UUID      `json:"agent_id,omitempty"`
	ParentAgentID *uuid.UUID      `json:"parent_agent_id,omitempty"`
	ExecutionID   *uuid.UUID      `json:"execution_id,omitempty"`
	CorrelationID string          `json:"correlation_id,omitempty"`
	CausationID   *uuid.UUID      `json:"causation_id,omitempty"`
	External      External        `json:"external"`
	Source        string          `json:"source"`
	Basis         Basis           `json:"basis"`
	Severity      Severity        `json:"severity"`
	Simulated     bool            `json:"simulated,omitempty"`
	Summary       string          `json:"summary,omitempty"`
	Payload       json.RawMessage `json:"payload,omitempty"`
	Raw           json.RawMessage `json:"raw,omitempty"`
}

// Validate checks everything that does not need the database.
func (e *Event) Validate(now time.Time) error {
	switch {
	case e.EventID == uuid.Nil:
		return errors.New("event_id is required")
	case e.SchemaVersion != SchemaVersion:
		return fmt.Errorf("unsupported schema_version %d", e.SchemaVersion)
	case !validTypes[e.Type]:
		return fmt.Errorf("unknown event_type %q", e.Type)
	case e.Timestamp.IsZero():
		return errors.New("timestamp is required")
	case e.Timestamp.After(now.Add(MaxFuture)):
		return errors.New("timestamp is in the future")
	case e.Provider == "" || len(e.Provider) > 64:
		return errors.New("provider is required (at most 64 characters)")
	case e.Source == "":
		return errors.New("source is required")
	case len(e.External.Session) > 256 || len(e.External.Agent) > 256 || len(e.External.ToolCall) > 256 || len(e.External.Task) > 256:
		return errors.New("external identifier is too long")
	}
	switch e.Basis {
	case Reported, Measured, Inferred, User:
	default:
		return fmt.Errorf("unknown basis %q", e.Basis)
	}
	switch e.Severity {
	case Info, Warn, Error:
	default:
		return fmt.Errorf("unknown severity %q", e.Severity)
	}
	if needsSession(e.Type) && e.SessionID == nil {
		return fmt.Errorf("%s needs session_id", e.Type)
	}
	if len(e.Payload) > 0 && !json.Valid(e.Payload) {
		return errors.New("payload is not valid JSON")
	}
	return nil
}

func needsSession(t Type) bool {
	switch t {
	case TaskCreated, TaskStarted, TaskUpdated, TaskCompleted, TaskFailed,
		ArtifactCreated, ExecutionUpdated, NotificationRaised, ApprovalResolved,
		PermissionChanged: // a change for the next run has no session
		return false
	}
	return true
}

// SetPayload encodes v as the payload. Payload types in this package always encode.
func (e *Event) SetPayload(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("event payload: %v", err))
	}
	e.Payload = b
}

func (e *Event) DecodePayload(v any) error {
	if len(e.Payload) == 0 {
		return nil
	}
	if err := json.Unmarshal(e.Payload, v); err != nil {
		return fmt.Errorf("payload of %s: %w", e.Type, err)
	}
	return nil
}
