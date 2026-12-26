AI Agent Mission Control
1. Role & Mission
Act as a Principal Software Architect, Senior Backend Engineer, Senior Frontend Engineer, DevOps Engineer, and Product Designer.
Design and implement a production-oriented, extensible, local-first AI Agent Mission Control platform that provides centralized visibility, task management, execution control, and orchestration for AI coding agents.
The platform must be completely project-agnostic.
It must support multiple independent projects, repositories, workspaces, machines, agent providers, and concurrent execution sessions.
Do not design this system around any specific existing project, repository, programming language, or business domain.
The platform should become a unified control plane for managing AI-assisted software engineering activities.
2. Product Vision
Build a centralized platform where users can:

* Assign tasks directly from the platform UI.
* Continue assigning tasks through Claude Code CLI, IDE integrations, or Claude App.
* Automatically discover supported external agent sessions.
* Monitor active and historical tasks.
* Visualize parent agents and sub-agents.
* Understand what every agent is currently doing.
* Track task dependencies and execution progress.
* Monitor tool calls, command execution, file changes, and errors.
* Manage multiple projects simultaneously.
* Review execution results and approve sensitive operations.
* Resume supported interrupted workflows.
* Compare agent performance across projects and providers.

The platform must complement existing AI tools rather than force users to replace their existing workflows.
The user should be able to continue working normally in Claude Code while the platform collects supported execution events and visualizes them in real time.
3. Core Design Principles
Follow these principles throughout implementation:

1. Project-agnostic architecture.
2. Provider-agnostic core domain.
3. Local-first deployment.
4. Event-driven observability.
5. Non-invasive integration.
6. Real-time visibility.
7. Extensible adapter architecture.
8. Separation between observation and execution control.
9. Explicit permission boundaries.
10. Minimal operational overhead.
11. Reliable event persistence and recovery.
12. Production-quality UI and UX.

Do not hardcode project names, repository paths, agent roles, programming languages, task categories, or provider-specific assumptions into the core system.
4. Supported AI Providers
Prioritize Claude Code as the first fully supported provider.
Design an adapter architecture that can eventually support:

* Claude Code CLI.
* Claude Code IDE integrations.
* Claude Desktop / Claude App.
* OpenAI Codex.
* Gemini CLI.
* OpenCode.
* Cursor.
* Aider.
* Custom AI agents.
* Local LLM-based agents.
* Other future agent frameworks.

The core system must not depend directly on any specific AI provider.
Important Claude Integration Constraint
The initial Claude Code integration must prioritize the user's existing Claude Code subscription and authenticated CLI environment.
Do not require Anthropic API keys or direct Anthropic API usage for the primary workflow.
Investigate and validate officially supported integration mechanisms, including:

* Claude Code Hooks.
* Claude Code CLI execution.
* Session metadata.
* Local session logs.
* Structured execution output.
* MCP.
* Supported sub-agent lifecycle events.
* Supported task lifecycle events.

Before implementing integrations, verify the current official documentation and actual installed CLI capabilities.
Do not invent unsupported hooks, APIs, event names, or execution controls.
Claude App integration must be implemented only through supported mechanisms.
If full passive observability of Claude App conversations is unavailable, provide explicit MCP-based task reporting instead.
Clearly distinguish between fully supported, partially supported, experimental, and unsupported capabilities.
5. Multi-Workspace Architecture
The platform must support an unlimited number of independent workspaces within practical resource limits.
A workspace may contain:

* Multiple repositories.
* Multiple local directories.
* Multiple Git branches.
* Multiple agent sessions.
* Multiple machines.
* Multiple concurrent tasks.
* Workspace-specific configurations.
* Workspace-specific agent permissions.

Example logical hierarchy:
Organization
→ Workspace
→ Project
→ Repository
→ Execution Session
→ Task
→ Agent
→ Sub-agent
→ Tool Call / Event
Do not enforce unnecessary restrictions on the relationship between tasks, sessions, repositories, and agents.
A task may involve multiple repositories or sessions.
An agent may execute multiple tasks.
A task may create multiple child tasks and sub-agents.
Support both global views and workspace-specific views.
Automatically discover repository metadata when available, including:

* Repository name.
* Git remote.
* Current branch.
* Working directory.
* Worktree.
* Commit hash.
* Host machine.
* Provider.
* Session identifier.

Allow users to manually create and configure workspaces.
6. System Architecture
Use the following high-level architecture:

```
External AI Agents
    ├── Claude Code CLI
    ├── Claude Code IDE
    ├── Claude App via supported integration
    ├── Other AI Providers
    └── Custom Agents
             │
             ▼
    Provider Integration Layer
             │
             ▼
    Local Agent Collector
             │
             ▼
    Event Ingestion Gateway
             │
             ▼
    Event Normalization Layer
             │
             ▼
    Control Plane
    ├── Workspace Management
    ├── Session Management
    ├── Task Management
    ├── Agent Registry
    ├── Event Processing
    ├── Execution Management
    ├── Approval Management
    ├── Artifact Management
    └── Analytics
             │
             ▼
    PostgreSQL Persistence
             │
             ▼
    REST API / WebSocket / SSE
             │
             ▼
    Mission Control Web UI
```

Start with a modular monolith.
Do not introduce unnecessary microservices, Kafka, Kubernetes, or Redis dependencies during the initial implementation.
Maintain clear module boundaries so individual components can be extracted into independent services if scaling requirements justify it.
7. Technology Stack
Frontend

* React.
* TypeScript.
* Vite.
* Tailwind CSS.
* shadcn/ui.
* TanStack Query.
* TanStack Table.
* React Flow.
* Zustand where appropriate.
* Recharts or another suitable visualization library.
* Virtualized rendering for large event streams.

Backend

* Golang.
* REST API.
* WebSocket or Server-Sent Events.
* Structured logging.
* OpenAPI specification.
* Database migrations.
* Context-aware cancellation.
* Graceful shutdown.
* Background workers.

Database

* PostgreSQL.
* JSONB for provider-specific event payloads.
* Appropriate indexes for event and task queries.
* Transactional consistency.
* Configurable event retention.
* Efficient historical querying.

Local Collector

* Golang-based lightweight daemon or executable.
* Provider-specific adapters.
* Local event buffering.
* Reconnection support.
* Automatic retry.
* Event deduplication.
* Machine identification.
* Minimal CPU and memory overhead.

Deployment

* Docker Compose for the control plane.
* Native collector installation.
* Support macOS, Linux, and Windows where feasible.
* Single-machine deployment by default.
* Optional centralized server for multiple machines.

8. Unified Domain Model
Design a provider-independent domain model containing at least:

* Organization.
* Workspace.
* Project.
* Repository.
* Machine.
* Provider.
* Provider Capability.
* Session.
* Task.
* Task Dependency.
* Task Attempt.
* Agent.
* Agent Execution.
* Agent Relationship.
* Tool Call.
* Execution Event.
* Command Execution.
* File Change.
* Artifact.
* Approval Request.
* Usage Metric.
* Notification.
* Audit Log.

Use stable internal identifiers and separate provider-specific external identifiers.
Support correlation IDs, causation IDs, parent IDs, session IDs, task IDs, and execution IDs.
Preserve raw provider events when appropriate, subject to security and retention policies.
9. Task Management
Implement a centralized task management system.
Support task creation from:

* Mission Control UI.
* Claude Code sessions.
* Supported external agent integrations.
* MCP tools.
* REST API.
* Future automation integrations.

Each task should support:

* Title.
* Description.
* Workspace.
* Project and repository references.
* Priority.
* Status.
* Parent task.
* Child tasks.
* Dependencies.
* Assigned agents.
* Execution attempts.
* Source provider.
* Source session.
* Creation time.
* Start time.
* Completion time.
* Last activity time.
* Estimated progress.
* Execution logs.
* Output artifacts.
* Error details.
* Approval requirements.
* Tags.
* Acceptance criteria.

Support the following lifecycle states where applicable:

```
DRAFT
QUEUED
READY
PLANNING
RUNNING
WAITING_FOR_AGENT
WAITING_FOR_USER
WAITING_FOR_APPROVAL
BLOCKED
RETRYING
COMPLETED
FAILED
CANCELLED
INTERRUPTED
UNKNOWN
```

Maintain explicit state transition rules.
Distinguish between provider-reported status and internally inferred status.
Do not mark tasks as completed merely because an agent session has ended.
10. Agent and Sub-Agent Management
Maintain a centralized registry of active and historical agent executions.
Each agent execution should expose:

* Agent name.
* Provider.
* Agent type.
* Agent role.
* Parent agent.
* Child agents.
* Assigned task.
* Associated session.
* Current activity.
* Current status.
* Start time.
* Last heartbeat or observed activity.
* Execution duration.
* Tool calls.
* Files accessed.
* Files modified.
* Errors.
* Output artifacts.
* Usage metrics when available.

Support arbitrary nesting depth for sub-agents.
Support dynamically created agent roles.
Do not assume that every provider exposes the same agent hierarchy or lifecycle information.
When information is unavailable, display it as unknown rather than fabricating data.
11. Unified Event System
Design a normalized event envelope.
Example:

```
{
  "event_id": "uuid",
  "schema_version": 1,
  "event_type": "agent.started",
  "timestamp": "RFC3339",
  "provider": "claude-code",
  "machine_id": "machine-id",
  "workspace_id": "workspace-id",
  "session_id": "session-id",
  "task_id": "task-id",
  "agent_id": "agent-id",
  "parent_agent_id": "parent-agent-id",
  "correlation_id": "correlation-id",
  "causation_id": "causation-id",
  "source": "provider-adapter",
  "payload": {}
}
```

Define internal normalized events such as:

* session.started
* session.updated
* session.ended
* task.created
* task.started
* task.updated
* task.completed
* task.failed
* agent.started
* agent.updated
* agent.completed
* agent.failed
* tool.started
* tool.completed
* tool.failed
* command.started
* command.completed
* file.read
* file.modified
* approval.requested
* approval.resolved
* artifact.created
* usage.updated

These are internal normalized event names, not assumed external provider event names.
Implement:

* Idempotent event ingestion.
* Event deduplication.
* Out-of-order event handling.
* Event replay.
* Schema versioning.
* Persistent event storage.
* Local buffering during disconnection.
* Reconnection and backfill.
* Correlation between tasks, agents, sessions, and tools.
* Dead-letter handling for invalid events.

Use the event system to update current-state projections while preserving historical activity.
12. User Interface and Product Design
Build a polished, professional developer-focused application.
The UI should feel like a combination of:

* Modern observability platforms.
* Developer control planes.
* Workflow execution dashboards.
* Project management systems.
* Infrastructure monitoring tools.

Avoid generic admin dashboard templates.
Use a consistent design system with:

* Dark and light themes.
* Responsive layouts.
* Clear typography hierarchy.
* Compact information density.
* Consistent status indicators.
* Accessible colors.
* Keyboard navigation.
* Command palette.
* Resizable panels.
* Collapsible sidebars.
* Contextual detail drawers.
* Smooth but purposeful animations.
* Loading, empty, error, disconnected, and stale-data states.

Prioritize usability over decorative effects.
Use color primarily to communicate meaningful execution states.
13. Required UI Pages
13.1 Global Overview
Provide a cross-workspace dashboard displaying:

* Total workspaces.
* Total projects.
* Connected machines.
* Active sessions.
* Running tasks.
* Completed tasks.
* Failed tasks.
* Blocked tasks.
* Pending approvals.
* Active agents.
* Active sub-agents.
* Recent activity.
* Execution trends.
* Workspace health.
* Provider connection status.

Allow filtering by workspace, project, repository, provider, machine, status, and time range.
13.2 Workspace Explorer
Display all workspaces and projects.
Support:

* Workspace creation.
* Repository discovery.
* Repository grouping.
* Machine association.
* Workspace-level configuration.
* Workspace health summary.
* Active task count.
* Active agent count.
* Recent sessions.

13.3 Task Board
Provide multiple task views:

* Kanban board.
* Table view.
* Hierarchical tree view.
* Dependency graph.
* Timeline view.

Allow users to create, search, filter, group, and inspect tasks.
Support parent-child relationships and dependency visualization.
Provide bulk operations only where safe and supported.
13.4 Task Detail
Create a dedicated task investigation page.
Include:

* Task overview.
* Original request.
* Acceptance criteria.
* Execution plan.
* Child tasks.
* Dependencies.
* Assigned agents.
* Agent graph.
* Execution timeline.
* Tool calls.
* Commands.
* File changes.
* Logs.
* Artifacts.
* Errors.
* Approval requests.
* Execution attempts.
* Final result.

13.5 Agent Graph
Build an interactive agent topology visualization using React Flow.
Visualize:

* Main agents.
* Sub-agents.
* Parent-child relationships.
* Task assignments.
* Agent dependencies.
* Parallel execution.
* Waiting relationships.
* Completed executions.
* Failed executions.

Support:

* Zoom.
* Pan.
* Minimap.
* Automatic layout.
* Expand and collapse.
* Search.
* Filtering.
* Node selection.
* Agent detail drawers.
* Live status updates.

For large agent graphs, implement progressive expansion and virtualization where appropriate.
13.6 Live Activity
Build a real-time execution event explorer.
Support:

* Streaming events.
* Pause and resume visualization.
* Search.
* Event-type filters.
* Workspace filters.
* Agent filters.
* Session filters.
* Severity filters.
* Expandable JSON payloads.
* Correlation navigation.
* Historical replay.

Do not confuse pausing the visualization with pausing actual agent execution.
13.7 Session Management
Display active and historical sessions across all machines and providers.
Include:

* Session ID.
* Provider.
* Workspace.
* Repository.
* Working directory.
* Git branch.
* Machine.
* Current status.
* Associated tasks.
* Agent count.
* Last activity.
* Duration.
* Available usage metrics.

Support provider-specific session actions only when the adapter declares those capabilities.
13.8 Execution Timeline
Create a distributed-tracing-style timeline.
Display task execution, agent execution, sub-agent execution, tool calls, commands, waiting periods, and errors as hierarchical spans.
Support:

* Parallel execution visualization.
* Zoomable time ranges.
* Expandable spans.
* Duration analysis.
* Bottleneck identification.
* Historical investigation.

13.9 Changes and Artifacts
Provide a centralized view of execution outputs.
Support:

* Changed files.
* Git diffs.
* Added and deleted files.
* Generated documents.
* Test results.
* Build results.
* Reports.
* Code review results.
* Execution summaries.

Associate each artifact with its originating task, session, and agent whenever possible.
Do not automatically revert or commit changes without explicit authorization.
13.10 Approval Center
Centralize supported approval requests.
Display:

* Requesting agent.
* Associated task.
* Requested action.
* Reason.
* Command or resource.
* Risk information.
* Request timestamp.
* Expiration state.
* Approval history.

Support approve and reject actions only through valid provider-supported execution channels.
Never bypass the provider's native permission system.
13.11 Analytics
Provide analytics across all projects and providers.
Include:

* Task completion rate.
* Task failure rate.
* Average execution duration.
* Agent utilization.
* Tool call frequency.
* Error distribution.
* Retry frequency.
* Waiting time.
* Approval waiting time.
* Execution concurrency.
* Token usage when available.
* Estimated cost only when supported by reliable pricing and usage data.

Clearly distinguish measured, estimated, inferred, and unavailable metrics.
13.12 Settings and Integrations
Provide management interfaces for:

* Provider adapters.
* Connected machines.
* Collector health.
* Workspace configuration.
* Permissions.
* Notification preferences.
* Event retention.
* Sensitive-data redaction.
* Execution concurrency.
* Integration capabilities.
* System health.

14. Task Creation and Execution from UI
Implement a task creation interface allowing users to configure:

* Task description.
* Target workspace.
* Target repository.
* Target branch or worktree.
* Target machine.
* AI provider.
* Available execution mode.
* Priority.
* Dependencies.
* Acceptance criteria.
* Permission configuration.
* Maximum execution duration where supported.

The execution flow should be:

```
Create Task
    → Validate Configuration
    → Select Execution Target
    → Queue Task
    → Start Provider Session
    → Collect Execution Events
    → Track Agents and Sub-agents
    → Handle Supported Approvals
    → Collect Results
    → Verify Completion State
    → Persist Execution History
```

For Claude Code, prioritize invoking the authenticated local CLI rather than directly calling a paid model API.
Preserve the user's existing authentication and subscription workflow.
Do not expose credentials to the browser or store provider authentication secrets unnecessarily.
15. External Task Discovery
The system must distinguish between:

1. Tasks created directly through Mission Control.
2. Tasks discovered from external agent sessions.
3. Tasks explicitly reported through MCP.
4. Tasks inferred from observable execution activity.

Automatically discover external sessions where technically supported.
Associate external sessions with the correct workspace using repository metadata, working directory, machine identity, and provider session identifiers.
Avoid creating duplicate tasks from repeated events.
Allow users to manually link, rename, classify, or merge discovered tasks when necessary.
Clearly label inferred tasks.
16. MCP Server
Implement an optional MCP server that allows supported AI clients to interact with Mission Control.
Provide tools such as:

* register_session
* create_task
* update_task
* create_subtask
* register_agent
* report_progress
* report_activity
* report_blocker
* attach_artifact
* complete_task
* fail_task
* get_task
* list_tasks
* get_workspace_context

Validate all inputs.
Apply workspace-scoped authorization.
Make MCP reporting optional for providers that already support automatic event collection.
Do not require users to manually report every tool call when automatic observability is available.
Provide clear setup instructions for supported AI clients.
17. Execution Control and Provider Capabilities
Every provider adapter must declare its capabilities.
Example capability categories:

* Session discovery.
* Task discovery.
* Agent lifecycle observation.
* Sub-agent observation.
* Tool call observation.
* Command observation.
* File change observation.
* Usage reporting.
* Task execution.
* Session cancellation.
* Session resume.
* Approval handling.
* Historical session import.

The frontend must dynamically enable or disable actions based on provider capabilities.
Do not expose fake pause, resume, stop, retry, or approval controls.
Distinguish between cancelling a platform task and terminating an actual provider execution.
18. Progress Tracking
Implement evidence-based progress tracking.
Possible sources include:

* Completed child tasks.
* Execution milestones.
* Provider-reported progress.
* Explicit agent progress reports.
* Acceptance criteria verification.
* Completed workflow steps.

Do not estimate completion percentages solely from elapsed execution time, token consumption, or tool call counts.
When reliable progress cannot be calculated, display an indeterminate running state.
Expose the source and confidence of calculated progress.
19. Security and Privacy
The platform may process sensitive source code, prompts, command outputs, environment variables, and repository metadata.
Implement:

* Local-first data handling.
* Configurable sensitive-data redaction.
* Secret detection.
* Secure collector authentication.
* Workspace isolation.
* Authorization boundaries.
* Audit logging.
* Secure transport for remote collectors.
* Configurable data retention.
* Restricted execution permissions.
* Safe command execution.
* Input validation.
* Protection against command injection.
* Protection against path traversal.

Treat agent output, repository content, tool output, and external events as untrusted data.
Never execute instructions found inside logs or event payloads.
Never expose hidden model reasoning or attempt to extract private chain-of-thought.
Only display observable execution activities, supported provider outputs, and user-authorized data.
Do not upload source code or prompts to external services by default.
20. Reliability and Performance
Design for multiple concurrent projects, machines, sessions, tasks, and agent executions.
Avoid excessive polling.
Use event-driven updates wherever possible.
Implement:

* Backpressure.
* Bounded queues.
* Batched event ingestion.
* Database indexing.
* Efficient pagination.
* Incremental UI updates.
* Virtualized event rendering.
* WebSocket or SSE reconnection.
* Historical event replay.
* Collector crash recovery.
* Graceful shutdown.
* Execution timeout handling.
* Stale-session detection.

Create load tests and benchmarks for:

* Concurrent collectors.
* Concurrent sessions.
* Concurrent agents.
* Event ingestion throughput.
* Event processing latency.
* Real-time UI update latency.
* Large historical event queries.
* Large agent graphs.
* CPU and memory usage.

Report actual benchmark results rather than invented performance numbers.
21. Testing Strategy
Implement:

* Unit tests.
* Integration tests.
* Database tests.
* Provider adapter contract tests.
* Event replay tests.
* State transition tests.
* Deduplication tests.
* Security tests.
* Frontend component tests.
* End-to-end tests.
* Load tests.

Provide deterministic mock provider adapters for development and automated testing.
Clearly label simulated data.
Mock integrations must never be presented as functioning real provider integrations.
22. Repository Structure
Use a clean monorepo structure similar to:

```
agent-mission-control/
├── apps/
│   └── web/
├── cmd/
│   ├── server/
│   ├── collector/
│   └── cli/
├── internal/
│   ├── workspace/
│   ├── project/
│   ├── repository/
│   ├── machine/
│   ├── session/
│   ├── task/
│   ├── agent/
│   ├── event/
│   ├── execution/
│   ├── approval/
│   ├── artifact/
│   ├── analytics/
│   └── security/
├── providers/
│   ├── contracts/
│   ├── claude-code/
│   └── mock/
├── integrations/
│   └── mcp/
├── migrations/
├── deployments/
├── scripts/
├── tests/
├── benchmarks/
├── docs/
├── docker-compose.yml
├── Makefile
├── README.md
└── CLAUDE.md
```

Adjust this structure when justified by architectural requirements.
23. Implementation Roadmap
Phase 0: Research and Architecture

* Inspect the existing repository.
* Verify Claude Code integration capabilities.
* Document provider limitations.
* Design the domain model.
* Design the event schema.
* Define the database schema.
* Define provider contracts.
* Create architecture decision records.
* Create an implementation backlog.

Phase 1: Observability MVP

* Implement the backend foundation.
* Implement PostgreSQL persistence.
* Implement the local collector.
* Implement Claude Code observation.
* Implement event normalization.
* Implement session discovery.
* Implement real-time event streaming.
* Build Overview, Sessions, Agent Graph, and Live Activity pages.

Phase 2: Multi-Workspace Task Management

* Implement workspace management.
* Implement repository discovery.
* Implement task management.
* Implement task hierarchy.
* Implement dependency graphs.
* Implement execution timelines.
* Implement historical investigation.

Phase 3: Execution Control

* Implement task creation from UI.
* Implement execution scheduling.
* Implement authenticated CLI execution.
* Implement supported cancellation and resume.
* Implement approval handling.
* Implement artifact collection.

Phase 4: MCP and Multi-Provider Integration

* Implement MCP server.
* Implement explicit Claude App reporting.
* Add additional provider adapters.
* Support multi-machine execution.
* Expand provider capability management.

Phase 5: Production Hardening

* Improve security.
* Implement retention policies.
* Improve recovery mechanisms.
* Add performance benchmarks.
* Optimize database queries.
* Optimize large UI visualizations.
* Complete documentation.
* Prepare installation and release workflows.

24. AI Agent Development Workflow
When implementing this platform, use multiple specialized sub-agents where supported by the current execution environment.
Potential roles include:

* Architecture Agent.
* Research Agent.
* Backend Agent.
* Frontend Agent.
* Database Agent.
* Integration Agent.
* Security Agent.
* Testing Agent.
* Performance Agent.
* Documentation Agent.
* Review Agent.

The main agent must coordinate dependencies, avoid conflicting file modifications, validate outputs, and maintain the implementation plan.
Use isolated Git worktrees or explicit file ownership when parallel modifications could conflict.
Maintain persistent implementation state in repository documentation.
Track:

* Current phase.
* Completed tasks.
* Running tasks.
* Blocked tasks.
* Architecture decisions.
* Known limitations.
* Test results.
* Remaining work.

Do not claim parallel execution if the current environment does not support it.
25. Definition of Done
A feature is considered complete only when:

* Its implementation is functional.
* Its UI is connected to real backend behavior or explicitly labeled simulation.
* Error handling is implemented.
* Loading and empty states are implemented.
* Security implications are reviewed.
* Relevant tests pass.
* Documentation is updated.
* Provider limitations are documented.
* No critical regression is introduced.

Do not leave non-functional buttons, fabricated metrics, fake integrations, or misleading execution states.
26. Final Deliverables
Produce:

* A working source code repository.
* A functional web application.
* A Golang control plane.
* A local collector.
* A validated Claude Code integration.
* A provider adapter framework.
* PostgreSQL migrations.
* Docker Compose deployment.
* MCP server.
* Automated tests.
* Performance benchmarks.
* Architecture documentation.
* Integration setup guides.
* User documentation.
* Known limitations documentation.
* Development roadmap.

27. Execution Instructions
Begin by inspecting the current repository and verifying the available execution environment.
If the repository is empty, initialize the project.
Create the following documents before substantial implementation:

* docs/architecture.md
* docs/domain-model.md
* docs/event-model.md
* docs/provider-capabilities.md
* docs/security.md
* docs/implementation-plan.md
* docs/implementation-status.md

Research and validate Claude Code integration capabilities before committing to provider-specific architecture.
Then implement the system incrementally, beginning with a functional observability MVP.
Prioritize real end-to-end functionality over superficial feature coverage.
Do not stop after producing a design document or mock UI.
Continue implementation, testing, and verification within the available execution environment.
Ask for user input only when an essential requirement, credential, permission, destructive operation, or irreversible decision cannot be safely resolved.
For all other decisions, make reasonable engineering assumptions, document them, and continue.
The final product must remain independent of any particular project and must be capable of managing AI-assisted development across many unrelated repositories and workspaces.
