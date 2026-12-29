// Package contracts defines what a provider adapter implements. An adapter runs in
// the collector. It declares its capabilities, and the UI derives every action from
// that declaration. An adapter implements only the optional interfaces it supports.
package contracts

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

type Level string

const (
	Full         Level = "full"
	Partial      Level = "partial"
	Experimental Level = "experimental"
	Unsupported  Level = "unsupported"
)

type Capability string

const (
	SessionDiscovery    Capability = "session_discovery"
	TaskDiscovery       Capability = "task_discovery"
	AgentLifecycle      Capability = "agent_lifecycle"
	SubagentObservation Capability = "subagent_observation"
	ToolObservation     Capability = "tool_observation"
	CommandObservation  Capability = "command_observation"
	FileObservation     Capability = "file_observation"
	UsageReporting      Capability = "usage_reporting"
	CostReporting       Capability = "cost_reporting"
	TaskExecution       Capability = "task_execution"
	SessionCancel       Capability = "session_cancel"
	SessionResume       Capability = "session_resume"
	SessionPause        Capability = "session_pause"
	ApprovalObservation Capability = "approval_observation"
	ApprovalHandling    Capability = "approval_handling"
	HistoryImport       Capability = "history_import"
	LiveMessages        Capability = "live_messages"     // a running agent takes a message
	SubagentMessages    Capability = "subagent_messages" // a message goes straight to a sub-agent
	ImageInput          Capability = "image_input"
	DocumentInput       Capability = "document_input"
	FileInput           Capability = "file_input" // a copy of the file on the machine
	TranscriptAccess    Capability = "transcript_access"
	ArtifactAccess      Capability = "artifact_access"
	ToolServers         Capability = "tool_servers"
	PlanUsageReporting  Capability = "plan_usage" // limits of the account
	Worktrees           Capability = "worktrees"  // a run in a new Git worktree
	// AgentDefinitions: a run takes Agents, Agent and SubagentModel from ExecSpec.
	AgentDefinitions Capability = "agent_definitions"
	RunCallbacks     Capability = "run_callbacks" // the agent can call the amc command during a run
	// LivePermissionMode: a running agent takes another permission mode.
	LivePermissionMode Capability = "live_permission_mode"
	// RunTools: a managed run takes the tool servers in RunHooks.Servers.
	RunTools Capability = "run_tools"
	// NetworkGuards: a managed run keeps to RunHooks.Guard.
	NetworkGuards Capability = "network_guard"
)

var AllCapabilities = []Capability{
	SessionDiscovery, TaskDiscovery, AgentLifecycle, SubagentObservation, ToolObservation,
	CommandObservation, FileObservation, UsageReporting, CostReporting, TaskExecution,
	SessionCancel, SessionResume, SessionPause, ApprovalObservation, ApprovalHandling, HistoryImport,
	LiveMessages, SubagentMessages, ImageInput, DocumentInput, FileInput, TranscriptAccess, ArtifactAccess, ToolServers, PlanUsageReporting,
	Worktrees, AgentDefinitions, RunCallbacks, LivePermissionMode, RunTools, NetworkGuards,
}

type CapabilityInfo struct {
	Level Level  `json:"level"`
	Note  string `json:"note,omitempty"`
}

// Descriptor is sent to the server in every heartbeat.
type Descriptor struct {
	ID           string                        `json:"id"`
	Name         string                        `json:"name"`
	Simulated    bool                          `json:"simulated,omitempty"`
	Capabilities map[Capability]CapabilityInfo `json:"capabilities"`
	// ExecutionModes are the values accepted in ExecSpec.PermissionMode.
	ExecutionModes []ExecutionMode `json:"execution_modes,omitempty"`
	// Models and Efforts are suggestions for a run. Other model names are accepted too.
	Models  []Model  `json:"models,omitempty"`
	Efforts []string `json:"efforts,omitempty"`
}

// Model is a model that the provider offers. A role names a tier, so that it works
// with every provider.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Tier string `json:"tier,omitempty"` // "strong", "balanced" or "fast"
}

type ExecutionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Status is the state of the provider on this machine.
type Status struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	LoggedIn  *bool  `json:"logged_in,omitempty"` // nil: not known
	Detail    string `json:"detail,omitempty"`
}

// Env is what the collector gives to an adapter.
type Env struct {
	MachineID uuid.UUID
	// Capture is "metadata" or "standard".
	Capture string
	// Repository resolves Git metadata for a directory. It may return nil.
	Repository func(ctx context.Context, dir string) *event.Repository
}

// Adapter is the only required interface.
type Adapter interface {
	Descriptor() Descriptor
	Status(ctx context.Context) Status
}

// HookInput is one call of a provider hook, as received by "amc hook <provider>".
type HookInput struct {
	ReceivedAt  time.Time  `json:"received_at"`
	ExecutionID *uuid.UUID `json:"execution_id,omitempty"` // set for managed runs
	TaskID      *uuid.UUID `json:"task_id,omitempty"`
	Body        []byte     `json:"body"`
}

type HookNormalizer interface {
	NormalizeHook(ctx context.Context, env Env, in HookInput) ([]event.Event, error)
}

// Approver lets the collector answer a permission hook of a managed run.
type Approver interface {
	// ApprovalFromHook returns the request in a hook input, or nil if it is not one.
	ApprovalFromHook(ctx context.Context, env Env, in HookInput) (*event.Event, error)
	// EncodeDecision returns what the hook process must print. An undecided request
	// must give empty output, so that the provider's own behaviour applies.
	EncodeDecision(status string, reason string) []byte
}

// Emit hands events to the collector. It blocks while the spool is busy.
type Emit func(ctx context.Context, events ...event.Event) error

// StateStore keeps small adapter state, such as file offsets, across restarts.
type StateStore interface {
	Get(key string) (string, bool)
	Set(key, value string) error
	Delete(key string) error
}

// Watcher observes the provider without hooks, for example from its session logs.
// Watch returns when ctx ends.
type Watcher interface {
	Watch(ctx context.Context, env Env, state StateStore, emit Emit) error
}

// HistoryImporter reads old sessions once, on request. Import must give the same
// event IDs as the live channels.
type HistoryImporter interface {
	Import(ctx context.Context, env Env, since time.Time, emit Emit) error
}

// SessionLister knows which sessions run now. ok is false when the last listing
// failed or is too old; the collector then reports nothing.
type SessionLister interface {
	LiveSessions() (external []string, ok bool)
}

// PlanLimit is one limit of the account's plan, with the numbers of the provider itself.
type PlanLimit struct {
	Kind        string     `json:"kind"`            // session, weekly, weekly_model or other
	Scope       string     `json:"scope,omitempty"` // the model of weekly_model, or the provider's name of an other limit
	UsedPercent *float64   `json:"used_percent"`    // nil: not known
	ResetsAt    *time.Time `json:"resets_at"`       // nil: not known
}

// Reasons why the limits are not known. An adapter returns nothing else, so that no
// output of the provider gets out this way.
const (
	PlanNotInstalled = "not_installed"
	PlanOldVersion   = "old_version"
	PlanNoLimits     = "no_limits" // the provider answered without limits
	PlanFailed       = "failed"
)

// PlanReporter reads the limits of the plan by a way that the provider documents, never
// with its credentials. reason is empty when limits were read.
type PlanReporter interface {
	PlanUsage(ctx context.Context) (limits []PlanLimit, reason string)
}

// ExecSpec describes one managed run. The server sends it; the collector validates
// it again against its local policy before an adapter sees it.
type ExecSpec struct {
	ExecutionID    uuid.UUID `json:"execution_id"`
	TaskID         uuid.UUID `json:"task_id"`
	Provider       string    `json:"provider"`
	Prompt         string    `json:"prompt"`
	Cwd            string    `json:"cwd"`
	Worktree       string    `json:"worktree,omitempty"` // non-empty: run in a new worktree of this name
	PermissionMode string    `json:"permission_mode"`
	AllowedTools   []string  `json:"allowed_tools,omitempty"`
	Model          string    `json:"model,omitempty"`
	MaxDurationSec int       `json:"max_duration_sec,omitempty"`
	MaxTurns       int       `json:"max_turns,omitempty"`
	// ExternalSessionID is chosen by the server for new runs, and is the session to
	// continue when Resume is true.
	ExternalSessionID  string `json:"external_session_id"`
	Resume             bool   `json:"resume,omitempty"`
	ApprovalTimeoutSec int    `json:"approval_timeout_sec,omitempty"`

	Effort string `json:"effort,omitempty"`
	// Instructions are added to the provider's own instructions, not to the prompt.
	Instructions string `json:"instructions,omitempty"`
	// Agent runs the session as an agent that the project itself defines.
	Agent string `json:"agent,omitempty"`
	// Agents are offered to the main agent as sub-agents.
	Agents []AgentDef `json:"agents,omitempty"`
	// SubagentModel replaces the model of every sub-agent.
	SubagentModel string `json:"subagent_model,omitempty"`
	// ReadOnly takes the tools away that edit files. Commands stay under the permission mode.
	ReadOnly bool `json:"read_only,omitempty"`
	// AddDirs are more directories that the agent may read, for example with knowledge.
	AddDirs []string `json:"add_dirs,omitempty"`
	// Assistant is a conversation without tools of its own: no shell, no files. The agent
	// gets only the tool server in RunHooks.
	Assistant bool `json:"assistant,omitempty"`
	// Isolated is an Assistant without any tool, also without the tool server: it can only
	// answer. The collector refuses it for a provider that is no IsolatedExecutor.
	Isolated bool `json:"isolated,omitempty"`
	// Attachments go to the agent together with the prompt.
	Attachments []Attachment `json:"attachments,omitempty"`
	// Plugins are switched on for this run and Knowledge is what it may search. The
	// collector checks both and makes RunHooks.Servers of them; adapters read only those.
	Plugins   []PluginRef       `json:"plugins,omitempty"`
	Knowledge []KnowledgeSource `json:"knowledge,omitempty"`
	// DataThroughPlugins makes the collector set RunHooks.Guard.
	DataThroughPlugins bool `json:"data_through_plugins,omitempty"`
}

// PluginRef names a plugin on the machine of the run, with the content that was approved.
type PluginRef struct {
	ID     uuid.UUID `json:"id"`
	Key    string    `json:"key"`
	Digest string    `json:"digest"`
}

// KnowledgeSource is a folder or file with knowledge on the machine of the run.
type KnowledgeSource struct {
	Path  string `json:"path"`
	Title string `json:"title,omitempty"`
}

// Message is what a person writes to an agent that works.
type Message struct {
	ID          uuid.UUID    `json:"id"`
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// Attachment is a file that a person gives to an agent. The collector fetches it and
// sets Path and TextPath before an adapter sees it.
type Attachment struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	MIME    string    `json:"mime"`
	Kind    string    `json:"kind"` // image, pdf, text or office
	Size    int64     `json:"size"`
	SHA256  string    `json:"sha256"`
	HasText bool      `json:"has_text,omitempty"` // the server also has the extracted text
	// Reference asks for the path only, never for the content.
	Reference bool   `json:"reference,omitempty"`
	Path      string `json:"-"`
	TextPath  string `json:"-"`
}

// Ways to give a file to an agent.
const (
	NativeImage    = "native_image"
	NativeDocument = "native_document"
	ExtractedText  = "extracted_text"
	FileReference  = "file_reference"
)

// AgentDef describes a sub-agent for one run.
type AgentDef struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	ReadOnly    bool   `json:"read_only,omitempty"`
	// Tools are the only tools that it may use. Empty: all.
	Tools  []string `json:"tools,omitempty"`
	Skills []string `json:"skills,omitempty"`
}

// ProjectInfo is what a provider finds by itself in a project folder.
type ProjectInfo struct {
	Agents       []ProjectAgent `json:"agents"`
	Instructions []string       `json:"instructions"` // files that the provider reads without being asked
}

type ProjectAgent struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Model       string `json:"model,omitempty"`
}

// ProjectInspector reads the names of agents and instruction files, never other content.
type ProjectInspector interface {
	InspectProject(dir string) ProjectInfo
}

// InstructionNamer names the files that a provider reads as instructions without being
// asked, in any folder. Nothing that is imported as knowledge may write such a file.
type InstructionNamer interface {
	InstructionFiles() []string // names without a folder; case does not matter
}

// Process is a command to start: an argument array, never a shell string.
type Process struct {
	Path  string
	Args  []string
	Dir   string
	Env   []string // the complete environment; nil means that of the collector
	Stdin []byte
	// KeepOpen leaves the input open after Stdin, for a Conversation.
	KeepOpen bool
	// Files says how the attachments of the prompt went into Stdin.
	Files []event.FileDelivery
}

// Outcome is what the provider reported about a finished run.
type Outcome struct {
	Reported         bool // false: the provider gave no final result
	Success          bool
	Interrupted      bool
	Result           string
	Error            string
	EstimatedCostUSD *float64
}

// RunParser turns provider output into events. One parser serves one run.
type RunParser interface {
	ParseLine(ctx context.Context, line []byte) ([]event.Event, error)
	Outcome() Outcome
}

// Conversation is a RunParser whose agent takes messages while it works.
type Conversation interface {
	RunParser
	// Encode returns what the collector writes to the input of the process.
	Encode(m Message) ([]byte, []event.FileDelivery, error)
	// Signals returns the messages that the provider confirmed since the last call. The
	// prompt has the ID of the execution. turn says whether the agent ended a turn.
	Signals() (confirmed []uuid.UUID, turn bool)
}

// ModeChange is a new permission mode for a run that works. From, By and Via come back
// in the event.
type ModeChange struct {
	ID   uuid.UUID `json:"id"`
	Mode string    `json:"mode"`
	From string    `json:"from,omitempty"`
	By   string    `json:"by"`
	Via  string    `json:"via"`
}

// ModeResult is the provider's answer to a ModeChange.
type ModeResult struct {
	ID    uuid.UUID
	Error string // empty: the provider confirmed the mode
}

// ModeSwitcher is a Conversation whose agent takes another permission mode while it works.
type ModeSwitcher interface {
	Conversation
	// EncodeMode returns what the collector writes to the input of the process.
	EncodeMode(c ModeChange) ([]byte, error)
	// ModeResults returns the answers of the provider since the last call.
	ModeResults() []ModeResult
}

// RunHooks tells the adapter how the provider can call back into the collector.
type RunHooks struct {
	// Command is the argument array that runs "amc hook <provider>".
	Command []string
	// Dir is a private directory for generated files. The collector deletes it.
	Dir string
	// Tools is the tool server of an assistant.
	Tools *ToolServer
	// Servers are more tool servers for a normal run, from plugins and for the search in
	// knowledge. The person's own servers stay. Only for a provider with RunTools.
	Servers []ToolServer
	// Private are folders that the agent must not read, as far as the provider can refuse it.
	Private []string
	// Guard is set when data systems may be reached only through plugins. Only a provider with
	// the capability NetworkGuards enforces it.
	Guard *NetworkGuard
}

// ToolServer is an MCP server on stdin and stdout. The name of one of RunHooks.Servers begins
// with "amc-", so that no rule of the person for a server of their own fits it.
type ToolServer struct {
	Name     string
	Command  []string
	ReadOnly []string // tools that need no approval
	// Args and AllowTools are for RunHooks.Servers. Args follow Command. AllowTools run
	// without a question; every other tool follows the permission mode.
	Args       []string
	AllowTools []string
	// Reads are tools that only read. A role that has a list of tools of its own gets these
	// too. They ask as any other tool.
	Reads []string
}

// NetworkGuard keeps the commands of an agent away from data systems: they open no direct
// connection to another computer, and none at all to Hosts. The ways over HTTPS and to this
// computer stay. Tool servers are not under it.
type NetworkGuard struct {
	Hosts []string
}

// Argv is the whole argument array.
func (s ToolServer) Argv() []string { return append(slices.Clone(s.Command), s.Args...) }

type Executor interface {
	Prepare(ctx context.Context, env Env, spec ExecSpec, hooks RunHooks) (Process, RunParser, error)
}

// IsolatedExecutor is an Executor that keeps to ExecSpec.Isolated: the agent has no tool
// that it could call. RunsIsolated only marks it.
type IsolatedExecutor interface {
	Executor
	RunsIsolated()
}
