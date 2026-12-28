package event

import (
	"time"

	"github.com/google/uuid"
)

// Payload types. Empty fields mean "not known" and must not overwrite known values.

// Session status values.
const (
	SessionActive  = "ACTIVE"
	SessionIdle    = "IDLE"
	SessionWaiting = "WAITING_FOR_APPROVAL"
	SessionEndedSt = "ENDED"
	SessionStale   = "STALE"
	SessionUnknown = "UNKNOWN"
)

// Agent, tool call and execution status values.
const (
	StatusRunning   = "RUNNING"
	StatusCompleted = "COMPLETED"
	StatusFailed    = "FAILED"
	StatusCancelled = "CANCELLED"
	StatusUnknown   = "UNKNOWN"
	StatusDenied    = "DENIED"
	StatusIdle      = "IDLE"

	// Execution only.
	ExecQueued      = "QUEUED"
	ExecDispatched  = "DISPATCHED"
	ExecInterrupted = "INTERRUPTED"
	ExecTimedOut    = "TIMED_OUT"
)

type Repository struct {
	Kind         string `json:"kind"` // git or directory
	Root         string `json:"root"`
	Name         string `json:"name"`
	Remote       string `json:"remote,omitempty"` // without credentials
	Branch       string `json:"branch,omitempty"`
	Commit       string `json:"commit,omitempty"`
	IsWorktree   bool   `json:"is_worktree,omitempty"`
	MainWorktree string `json:"main_worktree,omitempty"`
}

// Session is the payload of session.*.
type Session struct {
	Status         string      `json:"status,omitempty"`
	Title          string      `json:"title,omitempty"`
	Cwd            string      `json:"cwd,omitempty"`
	Repository     *Repository `json:"repository,omitempty"`
	Model          string      `json:"model,omitempty"`
	PermissionMode string      `json:"permission_mode,omitempty"`
	Entrypoint     string      `json:"entrypoint,omitempty"`
	ClientVersion  string      `json:"client_version,omitempty"`
	StartReason    string      `json:"start_reason,omitempty"`
	EndReason      string      `json:"end_reason,omitempty"`
	WaitingFor     string      `json:"waiting_for,omitempty"`
	PID            int         `json:"pid,omitempty"`
}

// Message is visible text only. Model reasoning is never put here.
type Message struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Synthetic bool   `json:"synthetic,omitempty"` // produced by the provider, not typed by a person
}

// Agent is the payload of agent.*.
type Agent struct {
	Name        string `json:"name,omitempty"`
	AgentType   string `json:"agent_type,omitempty"`
	Role        string `json:"role,omitempty"`
	Description string `json:"description,omitempty"` // the assignment
	Model       string `json:"model,omitempty"`       // the one that runs, never the one that was asked for
	Status      string `json:"status,omitempty"`
	Activity    string `json:"activity,omitempty"`
	Result      string `json:"result,omitempty"`
	Error       string `json:"error,omitempty"`
	IsMain      bool   `json:"is_main,omitempty"`
}

type Command struct {
	Command  string `json:"command"`
	Cwd      string `json:"cwd,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

// Tool is the payload of tool.* and command.*.
type Tool struct {
	Name          string         `json:"name"`
	Kind          string         `json:"kind"` // command, file_read, file_write, search, agent, mcp, web, other
	InputSummary  string         `json:"input_summary,omitempty"`
	Input         map[string]any `json:"input,omitempty"`
	OutputExcerpt string         `json:"output_excerpt,omitempty"`
	Truncated     bool           `json:"truncated,omitempty"`
	Error         string         `json:"error,omitempty"`
	Status        string         `json:"status,omitempty"` // for tool.failed: FAILED, DENIED or CANCELLED
	DurationMS    *int64         `json:"duration_ms,omitempty"`
	Command       *Command       `json:"command,omitempty"`
	ChildAgent    string         `json:"child_agent,omitempty"` // external ID of the agent this call started
}

// File is the payload of file.*.
type File struct {
	Path    string `json:"path"`
	Change  string `json:"change"` // read, created, modified, deleted
	Added   *int   `json:"added,omitempty"`
	Removed *int   `json:"removed,omitempty"`
	Patch   string `json:"patch,omitempty"`
}

type Risk struct {
	Level   string   `json:"level"` // low, medium, high; computed by rules, not by the provider
	Reasons []string `json:"reasons,omitempty"`
}

// ApprovalRequest is the payload of approval.requested.
type ApprovalRequest struct {
	ApprovalID uuid.UUID      `json:"approval_id"`
	ToolName   string         `json:"tool_name"`
	Action     string         `json:"action"`
	Input      map[string]any `json:"input,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Risk       *Risk          `json:"risk,omitempty"`
	// Decidable is true only when this collector is holding the provider's
	// permission hook open and will pass on a decision.
	Decidable bool       `json:"decidable"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Approval status values.
const (
	ApprovalPending  = "PENDING"
	ApprovalApproved = "APPROVED"
	ApprovalRejected = "REJECTED"
	ApprovalExpired  = "EXPIRED"
	ApprovalExternal = "RESOLVED_EXTERNALLY"
	// ApprovalWithdrawn: the permission mode changed while the request waited. Nobody
	// decided it; the agent asks again if the new mode wants that.
	ApprovalWithdrawn = "WITHDRAWN"
)

type ApprovalResolution struct {
	ApprovalID uuid.UUID `json:"approval_id"`
	Status     string    `json:"status"`
	By         string    `json:"by,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

// States of a change of the permission mode.
const (
	PermissionPending = "PENDING"
	PermissionApplied = "APPLIED"  // the provider confirmed it
	PermissionNextRun = "NEXT_RUN" // it counts from the next run
	PermissionFailed  = "FAILED"
)

// Permission is the payload of permission.changed.
type Permission struct {
	ChangeID  uuid.UUID `json:"change_id"`
	From      string    `json:"from,omitempty"`
	To        string    `json:"to"`
	By        string    `json:"by,omitempty"`
	Via       string    `json:"via,omitempty"`
	Status    string    `json:"status"` // APPLIED, NEXT_RUN or FAILED
	Error     string    `json:"error,omitempty"`
	Withdrawn int       `json:"withdrawn,omitempty"` // requests that were taken back
}

type Artifact struct {
	ArtifactID uuid.UUID `json:"artifact_id"`
	Kind       string    `json:"kind"` // diff, summary, report, test_result, build_result, document, link, other
	Title      string    `json:"title"`
	Mime       string    `json:"mime,omitempty"`
	Content    string    `json:"content,omitempty"`
	URI        string    `json:"uri,omitempty"`
	Truncated  bool      `json:"truncated,omitempty"`
}

// Usage is the payload of usage.updated: the running total of one provider message
// or run, identified by Key. A later event with the same key replaces the values if
// they are larger.
type Usage struct {
	Key                 string   `json:"key"`
	Scope               string   `json:"scope"` // message or run
	Model               string   `json:"model,omitempty"`
	InputTokens         int64    `json:"input_tokens"`
	OutputTokens        int64    `json:"output_tokens"`
	CacheReadTokens     int64    `json:"cache_read_tokens"`
	CacheCreationTokens int64    `json:"cache_creation_tokens"`
	EstimatedCostUSD    *float64 `json:"estimated_cost_usd,omitempty"`
}

// Task is the payload of task.*.
type Task struct {
	Title        string     `json:"title,omitempty"`
	Description  string     `json:"description,omitempty"`
	Status       string     `json:"status,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	ParentTaskID *uuid.UUID `json:"parent_task_id,omitempty"`
	Progress     *float64   `json:"progress,omitempty"` // 0..1, explicit reports only
	ProgressNote string     `json:"progress_note,omitempty"`
	Result       string     `json:"result,omitempty"`
	Error        string     `json:"error,omitempty"`
}

// Execution is the payload of execution.updated.
type Execution struct {
	Status           string   `json:"status"`
	Reason           string   `json:"reason,omitempty"`
	ExitCode         *int     `json:"exit_code,omitempty"`
	ProviderOutcome  string   `json:"provider_outcome,omitempty"` // success, error or empty
	Result           string   `json:"result,omitempty"`
	Error            string   `json:"error,omitempty"`
	EstimatedCostUSD *float64 `json:"estimated_cost_usd,omitempty"`
	Cwd              string   `json:"cwd,omitempty"`
}

// Notification is the payload of notification.raised.
type Notification struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

// States of a delivery.
const (
	DeliveryDelivered    = "DELIVERED"    // written to the provider
	DeliveryAcknowledged = "ACKNOWLEDGED" // the provider confirmed it
	DeliveryFailed       = "FAILED"
	DeliveryUnsupported  = "UNSUPPORTED" // the provider cannot take this file
	DeliveryReturned     = "RETURNED"    // the run ended before the agent took the message
)

// Delivery is the payload of delivery.updated.
type Delivery struct {
	MessageID *uuid.UUID     `json:"message_id,omitempty"` // nil: the prompt that started the run
	Status    string         `json:"status,omitempty"`     // of the message; empty when only files changed
	Error     string         `json:"error,omitempty"`
	Files     []FileDelivery `json:"files,omitempty"`
}

type FileDelivery struct {
	AttachmentID uuid.UUID `json:"attachment_id"`
	Status       string    `json:"status"`
	Mechanism    string    `json:"mechanism,omitempty"`
	Error        string    `json:"error,omitempty"`
}
