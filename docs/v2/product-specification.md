# Mission Control V2 — Product, UI/UX and Agent Interaction Redesign

> The request of the user, 2026-12-26, word for word.
## 1. Role and Objective
Act as a Principal Software Architect, Senior Product Designer, Senior Frontend Engineer, Senior Backend Engineer, AI Agent Integration Engineer, and Quality Assurance Engineer.
Your mission is to comprehensively upgrade the existing AI Agent Mission Control platform into a modern, intuitive, task-centric, real-time AI Agent management and collaboration platform.
This is an evolution of the existing product, not a greenfield implementation.
Inspect the entire existing codebase, architecture, database schema, APIs, frontend components, Claude Code integration, MCP server, collector, workflows, agent roles, and execution engine before making architectural changes.
Preserve all working integrations and existing functionalities.
The platform must remain completely project-agnostic, workspace-agnostic, repository-agnostic, and provider-agnostic.
## 2. Current Product Problems
The current implementation has significant usability and information architecture problems:

* The application looks like an administrative observability dashboard rather than an AI Agent control center.
* Too many top-level navigation items.
* Excessive raw data tables.
* Excessive exposure of raw commands and technical events.
* Weak visual hierarchy.
* Inconsistent information density.
* Important task information is scattered across multiple pages.
* Agent topology does not clearly communicate what agents are doing.
* Timeline becomes difficult to understand for long-running sessions.
* Task boards contain excessive unknown or inferred tasks.
* Project, workspace, session, and task relationships are difficult to understand.
* Users cannot easily determine which tasks require their attention.
* The existing AI Assistant primarily supports text conversations.
* Users cannot conveniently attach images or documents to assistant conversations and tasks.
* Users cannot conveniently communicate with task owners, task agents, or running agents from a unified interface.

Solve these problems through improvements to product architecture, UX, frontend implementation, backend capabilities, and supported provider integrations.
Do not limit this work to changing colors, typography, or CSS.
## 3. Product Vision
Transform Mission Control into a unified AI engineering workspace where users can:

* Monitor all AI activities across multiple projects.
* Assign tasks from anywhere.
* Create tasks using text, screenshots, documents, and source files.
* Communicate with the central AI Assistant.
* Communicate with individual tasks.
* Communicate with main agents and sub-agents where supported.
* Provide additional instructions during execution where supported.
* Review execution results.
* Respond to permission requests and agent questions.
* Manage knowledge and attachments.
* Configure agent capabilities and workflows.
* Observe Claude Code sessions without replacing the user's existing development workflow.

The product should feel like an AI engineering command center, not a log viewer.
## 4. Core Product Principles
Follow these principles:

1. Task-first experience.
2. Action-oriented dashboard.
3. Progressive disclosure of technical details.
4. Real-time observability.
5. Multi-project and multi-workspace support.
6. Provider capability awareness.
7. Local-first security and privacy.
8. Evidence-based progress tracking.
9. Unified conversation experience.
10. Multimodal task input.
11. Backward compatibility.
12. Reliable execution and event correlation.

Use observable execution information rather than fabricated agent activity or hidden model reasoning.
Do not require users to replace their existing Claude Code CLI, Claude App, or IDE workflow.
## 5. Redesign Information Architecture
Replace the existing fragmented navigation with a clearer structure.
Command Center

* Overview
* Inbox
* Tasks
* Agent Monitor

Workspaces

* All Workspaces
* Recently Accessed Workspaces
* Projects
* Repositories

Automation

* Agent Library
* Workflows
* Knowledge and Context

System

* Analytics
* Integrations
* Settings

Move existing low-level monitoring pages into contextual views where appropriate.
For example:

* Session information becomes a tab within Task Detail and Agent Monitor.
* Live Activity becomes a contextual activity feed.
* Timeline becomes a task and session investigation view.
* Raw Events becomes an advanced debugging view.
* Changes becomes part of Task Detail and workspace views.
* Approvals becomes part of the unified Inbox.

Do not remove existing functionality simply because its position in the navigation changes.
Preserve existing routes or provide compatible redirects where feasible.
## 6. Visual Design System
Create a dedicated, consistent design system.
The visual direction should be a modern developer-focused AI control plane.
Use products such as Linear, Datadog, Langfuse, and n8n as functional design references only. Do not create a visually identical copy of any existing proprietary product.
Support:

* Dark mode.
* Light mode.
* Compact and comfortable density.
* Accessible semantic colors.
* Clear typography hierarchy.
* Contextual detail panels.
* Resizable split panels.
* Collapsible sidebar.
* Command palette.
* Search.
* Keyboard shortcuts.
* Responsive layouts.
* Skeleton loading.
* Empty states.
* Error states.
* Disconnected states.
* Stale data indicators.
* Purposeful motion.

Use semantic status colors consistently:

* Blue: Running.
* Green: Successfully completed.
* Amber: Waiting or requires attention.
* Red: Failed.
* Purple: Queued.
* Gray: Unknown, inactive, or unavailable.

Status indicators must include accessible text or icons and must not rely on color alone.
Use design tokens for color, spacing, typography, borders, shadows, elevation, and animation.
Avoid excessive gradients, decorative cards, oversized banners, and unnecessary explanatory text.
Optimize the interface for desktop developer workflows.
## 7. Mission Control Overview
Completely redesign the Overview page.
The first screen must answer:

1. What is currently running?
2. Which agents are working?
3. Which tasks need my attention?
4. Which tasks have completed?
5. Are there problems with any workspace, provider, or machine?

Required Sections

* Active tasks.
* Active agents.
* Needs attention.
* Completed tasks.
* Failed or interrupted executions.
* Workspace activity.
* Connected machine health.
* Provider integration health.
* Recent meaningful activity.

Active tasks must be the primary visual focus.
Each task card should include:

* Task title.
* Workspace and project.
* Repository and branch.
* Source provider.
* Task status.
* Current activity.
* Current execution stage.
* Active agent count.
* Completed milestones when available.
* Elapsed execution time.
* Last update.
* Blockers.
* Pending user actions.

Show progress only when supported by actual milestones, child tasks, workflow steps, or explicit agent reports.
Do not show arbitrary progress percentages.
Move detailed statistical charts and tool-call volume charts below operationally important content or into Analytics.
## 8. Task Management Redesign
Make tasks the central product entity.
Support:

* Task list.
* Kanban board.
* Hierarchical task tree.
* Dependency graph.
* Workflow view.
* Task timeline.

Default views should prioritize:

* Running tasks.
* Tasks requiring attention.
* Recently completed tasks.
* User-confirmed tasks.

Provide separate views for:

* Discovered tasks.
* Inferred tasks.
* Historical tasks.
* Archived tasks.
* Unknown-state tasks.

Do not flood the default task board with imported historical sessions or inferred tasks.
Provide safe actions for classification, archiving, linking, and merging.
Separate task business state from execution state and agent state.
For example:
A task may be awaiting review while its execution is completed and all agents have stopped.
A collector disconnect must not automatically imply that the task failed.
## 9. Unified Task Detail Workspace
Redesign Task Detail into a complete collaboration and investigation workspace.
Use an adaptable split-panel layout:

* Left: Task context, execution plan, milestones, and related entities.
* Center: Selected task content, agent activity, workflow, or artifacts.
* Right: Contextual agent details or task conversation.

Provide tabs or equivalent contextual navigation:

* Overview.
* Conversation.
* Execution Plan.
* Agents.
* Timeline.
* Changes.
* Files and Attachments.
* Artifacts.
* Approvals.
* Logs.
* Execution History.

The user must be able to understand and manage a task without navigating across unrelated top-level pages.
Task Detail must include:

* Original user request.
* Task description.
* Acceptance criteria.
* Attached files.
* Attached screenshots.
* Execution status.
* Agent assignments.
* Subtasks.
* Dependencies.
* Current activity.
* Execution history.
* Results.
* User-agent conversations.
* Relevant Git changes.
* Available execution controls.

Provide supported shortcuts to open the original Claude Code session or provider interface.
## 10. Unified Inbox
Replace the narrow Approval Center experience with a unified actionable Inbox.
The Inbox should collect:

* Tool permission requests.
* Agent questions.
* Clarification requests.
* Tasks awaiting review.
* Completed results.
* Failed executions.
* Interrupted executions.
* Unresolved blockers.
* Workflow approval gates.
* Provider connection issues.
* Tasks requiring human intervention.

Each inbox item must include:

* Associated workspace.
* Associated task.
* Requesting agent.
* Event type.
* Human-readable summary.
* Timestamp.
* Current state.
* Available actions.

Examples of actions:

* Reply.
* Review result.
* Open task.
* Approve.
* Reject.
* Acknowledge.
* Retry where supported.
* Resolve blocker.
* Dismiss or archive.

Keep approval handling consistent with the provider's native permission boundaries.
Never bypass provider authorization mechanisms.
## 11. AI Assistant V2
Completely redesign the existing AI Assistant.
The assistant must become an intelligent interface to Mission Control rather than a basic text-only chatbot.
Support three presentation modes:

1. Floating AI Assistant.
2. Resizable side-panel assistant.
3. Full-page AI Assistant workspace.

The assistant must support contextual access to authorized platform data, including:

* Workspaces.
* Projects.
* Repositories.
* Tasks.
* Sessions.
* Agents.
* Execution events.
* Workflows.
* Knowledge.
* Attachments.
* Artifacts.
* Approval requests.

The assistant should automatically understand the currently selected workspace, project, task, or agent while clearly displaying its active scope.
Allow the user to change the context explicitly.
Example user requests:

* Show me all running tasks.
* What is the backend agent currently doing?
* Which tasks are blocked?
* Create a new task based on this screenshot.
* Assign this document to an agent for analysis.
* Explain why the current execution failed.
* Ask the testing agent to verify an additional scenario.
* Compare the results from two tasks.
* Summarize today's completed work.
* Show all changes made by this agent.
* Create a task from this conversation.
* Continue working on the selected task.

The assistant must use actual registered tools and backend APIs to perform supported actions.
Do not simulate successful operations through natural-language responses.
Every action must return a genuine execution, task, message, or operation identifier where applicable.
## 12. Multimodal Chat Composer
Replace the existing text-only chat input with a rich multimodal composer.
The composer must support:

* Text messages.
* Image uploads.
* Document uploads.
* Source-code uploads.
* Drag and drop.
* Clipboard image paste.
* Multiple attachments in one message.
* Attachment preview.
* Attachment removal before sending.
* Upload progress.
* Upload cancellation where supported.
* Failed-upload retry.
* Markdown input.
* Multiline messages.

Common supported formats should include:
Images

* PNG
* JPEG
* WebP
* GIF, where supported

Documents

* PDF
* Markdown
* TXT
* DOCX
* XLSX
* CSV
* JSON
* YAML
* XML
* Log files

Development Files

* Go
* Python
* Java
* JavaScript
* TypeScript
* SQL
* Shell scripts
* Configuration files
* Other authorized text-based source files

Inspect the existing application's capabilities before declaring support for any format.
For unsupported formats, provide a clear explanation.
Do not silently discard attachments.
Do not claim that a provider has received or analyzed a file unless the integration has successfully delivered the file or its converted representation.
## 13. File and Attachment Management
Implement centralized attachment management.
An attachment may be associated with:

* An assistant conversation.
* A conversation message.
* A workspace.
* A project.
* A task.
* A subtask.
* An agent execution.
* A workflow execution.
* An artifact.

Implement an attachment data model containing:

* Attachment ID.
* Original filename.
* MIME type.
* File size.
* Content hash.
* Upload timestamp.
* Storage identifier.
* Processing status.
* Owner and authorization scope.
* Related conversation IDs.
* Related task IDs.
* Extraction metadata.
* Preview availability.

Use persistent local-first storage.
Do not store large binary files directly in PostgreSQL unless there is a justified architectural reason.
Support:

* Local filesystem storage.
* Configurable storage location.
* Future object storage abstraction.
* Duplicate detection.
* File size limits.
* Configurable retention.
* Secure download.
* Safe preview.
* Deletion and reference management.
* Text extraction where necessary.
* Image metadata handling.
* Processing status.

Validate MIME type and file content rather than trusting file extensions.
Attachments must never become executable commands automatically.
Treat file content as untrusted input.
Protect against path traversal, malicious archives, unauthorized references, sensitive information exposure, and unsafe document processing.
## 14. Attachment-to-Agent Context Delivery
Design a provider-aware attachment delivery system.
Support the following possible strategies where technically available:

* Delivering native image input.
* Delivering native document input.
* Extracting text and delivering structured content.
* Delivering a safe local file reference.
* Mounting authorized files into an execution workspace.
* Providing attachment access through MCP resources or tools.

The adapter must declare which strategies it supports.
For Claude Code, prioritize supported mechanisms that work with the user's authenticated local CLI environment.
Do not require Anthropic API credentials for the primary workflow.
If direct attachment injection into an existing Claude conversation is not officially supported, provide an explicit supported fallback.
For example:

* Save the attachment in an authorized local directory.
* Associate it with the task.
* Make it available to the next supported execution or agent message.
* Ask the user to resume or continue the session when required.

Never pretend that sending a file to the Mission Control backend means the running agent has received that file.
Track attachment delivery state separately:

* Uploaded.
* Processing.
* Available.
* Linked to task.
* Pending agent delivery.
* Delivered.
* Delivery failed.
* Unsupported.

## 15. Create Task from Conversation and Attachments
Users must be able to transform any assistant conversation into an executable task.
Examples:

* Upload a UI screenshot and ask an agent to redesign it.
* Upload a PDF requirement document and create an implementation task.
* Upload an Excel file and request data processing.
* Upload application logs and request root-cause analysis.
* Upload an architecture diagram and request a technical review.
* Attach source files and request refactoring.

Implement a task creation preview containing:

* Generated task title.
* Task description.
* Selected workspace.
* Selected project.
* Selected repository.
* Target branch or worktree.
* Requested agent or provider.
* Workflow selection.
* Acceptance criteria.
* Attached files.
* Referenced conversations.
* Execution permissions.

Allow users to edit these fields before dispatch.
After successful dispatch, show the real task identifier and provide direct navigation to Task Detail.
The task must preserve its original conversation context and attachments.
## 16. Unified Task Conversations
Introduce a dedicated conversation system for tasks.
Every task should have an associated conversation workspace.
The user must be able to:

* Ask questions about the task.
* Provide clarification.
* Upload additional files.
* Add new acceptance criteria.
* Ask the assistant to summarize execution.
* Request another verification step.
* Ask about blockers.
* Review agent responses.
* Reference previous task messages.
* Review message delivery status.
* Continue a supported existing execution session.

Task conversations must persist independently from individual provider sessions.
A task may have multiple conversations and execution attempts.
Design a clear distinction between:
Assistant Conversation
Conversation with the central Mission Control assistant.
Task Conversation
Conversation associated with a particular task.
Agent Conversation
Conversation or message channel associated with a particular agent or agent execution, when supported.
Provider Transcript
The observed conversation transcript from an external provider, when available and authorized.
Do not mix central assistant responses with actual agent responses without labeling their source.
## 17. Chat Directly with Agents
Implement provider-aware communication with main agents and sub-agents.
Users should be able to select a particular agent and open an Agent Conversation panel.
Display:

* Agent identity.
* Associated task.
* Associated session.
* Provider.
* Current execution status.
* Last observed activity.
* Communication capabilities.
* Conversation history.
* Pending messages.

Users should be able to send instructions such as:

* Check another edge case.
* Review this attached screenshot.
* Verify this file.
* Explain the current blocker.
* Consider this additional requirement.
* Continue the previous investigation.

However, not every provider supports direct messaging to an existing running agent.
Do not expose fake interactive controls.
Implement capability-aware behavior:
Direct Delivery
If the provider supports direct messages to a running agent, deliver the message through its supported channel and record acknowledgement.
Queued Delivery
If the agent can receive instructions only at a safe execution boundary, queue the message and display its pending state.
Parent-Agent Delivery
If a sub-agent cannot receive direct messages but the parent agent can, allow an explicitly labeled message to the parent agent requesting delegation.
Resume Session
If the provider supports resuming an existing session, allow the user to continue the session with additional context.
Follow-up Task
If no direct communication mechanism exists, create a linked follow-up task for the relevant agent or execution context.
Clearly explain the delivery method in the UI.
Do not silently convert direct messages into new tasks.
Require explicit user confirmation when a message would create a new execution or materially change the current execution.
## 18. Conversation Routing Architecture
Introduce a unified message routing abstraction.
Messages may target:

* Central Assistant.
* Task.
* Main Agent.
* Sub-agent.
* Provider Session.
* Workflow Execution.

Each message should contain:

* Message ID.
* Conversation ID.
* Sender type.
* Sender ID.
* Target type.
* Target ID.
* Workspace scope.
* Task ID.
* Execution ID.
* Provider ID.
* Text content.
* Attachments.
* Created timestamp.
* Delivery timestamp.
* Delivery state.
* Correlation ID.
* Delivery mechanism.
* Error information.

Support message states:

* Draft.
* Sending.
* Queued.
* Delivered.
* Acknowledged.
* Failed.
* Cancelled.
* Unsupported.

Distinguish message persistence from actual delivery to a provider.
Support retries without creating duplicate messages.
Provide a clear audit trail.
## 19. In-Execution Task Updates
Support supported task modifications during execution.
Users should be able to request:

* Additional requirements.
* Clarification.
* Updated acceptance criteria.
* Additional files.
* Additional validation steps.
* Follow-up work.

Maintain task requirement revisions.
Do not silently rewrite the original task request.
Record:

* Original request.
* Updated request.
* User who submitted the update.
* Timestamp.
* Affected execution.
* Delivery status.
* Agent acknowledgement when available.

For incompatible changes, provide safe alternatives such as:

* Queue the change.
* Create a follow-up task.
* Resume after the current execution completes.
* Request explicit cancellation and restart.

Never automatically terminate a running execution merely because a new message was submitted.
## 20. Agent Monitor Redesign
Redesign the existing Agent Graph into a Live Agent Monitor.
Support multiple complementary views:

* Topology graph.
* Agent cards.
* Compact table.
* Workspace-grouped view.
* Task-grouped view.
* Status-grouped view.

The topology graph should visualize:

* Parent agents.
* Sub-agents.
* Task assignments.
* Reported dependencies.
* Parallel execution.
* Waiting relationships.
* Execution status.
* Current observable activity.

Each node should show:

* Agent name.
* Agent role.
* Current task.
* Current activity.
* Status.
* Execution duration.
* Last activity.

Clicking a node must open a contextual inspector.
The inspector should include:

* Agent overview.
* Current activity.
* Task.
* Parent agent.
* Child agents.
* Recent events.
* Tool calls.
* Attachments.
* Artifacts.
* Conversation access when supported.

Default to active agents.
Collapse completed and historical agents.
Use stable graph layouts so the graph does not jump whenever a new event arrives.
Handle large graphs through aggregation, progressive expansion, filtering, and efficient rendering.
Never invent parent-child or dependency relationships.
## 21. Human-Readable Activity Feed
Redesign Live Activity.
Provide two modes:
Activity Feed
A human-readable stream of meaningful actions.
Examples:

* Backend Agent modified three source files.
* Testing Agent started integration tests.
* Main Agent created a subtask.
* Review Agent reported two findings.
* Database Agent encountered a migration error.
* Research Agent completed repository analysis.

Raw Events
A technical event explorer containing original provider payloads and normalized events.
Implement deterministic event aggregation using:

* Tool call IDs.
* Correlation IDs.
* Session IDs.
* Agent execution IDs.
* Task IDs.
* Event categories.
* Time windows.

Group tool start and completion events into meaningful activity records.
Group repetitive file reads where appropriate.
Allow users to expand aggregated activity and inspect underlying events.
Do not require an additional LLM call for every event.
Clearly label any AI-generated summary.
## 22. Execution Timeline Redesign
Implement a hierarchical, distributed-tracing-style execution timeline.
Default to major execution spans:

* Task.
* Execution attempt.
* Workflow stage.
* Agent.
* Sub-agent.

Collapse individual tool calls by default.
Support:

* Expand and collapse.
* Zoom and pan.
* Follow live.
* Fit execution.
* Jump to current activity.
* Jump to error.
* Highlight parallel execution.
* Filter by agent.
* Filter by event category.
* Time range selection.
* Duration analysis.
* Tool call drill-down.

Distinguish:

* Active execution.
* Waiting.
* Idle.
* Completed.
* Failed.
* Unknown activity.

Do not classify unobserved time as active processing time without evidence.
## 23. Agent Library
Redesign Agent Roles into an Agent Library.
Each reusable agent profile should support:

* Name.
* Description.
* Role.
* Instructions.
* Model preference.
* Provider compatibility.
* Available tools.
* Skills.
* MCP capabilities.
* File access scope.
* Read/write permissions.
* Execution permissions.
* Workspace overrides.
* Project overrides.

Clearly distinguish reusable agent configuration from a running agent execution.
Allow creating, editing, cloning, importing, exporting, and safely testing agent profiles.
Review the current provider capabilities before synchronizing or applying agent configurations.
## 24. Workflow Builder
Redesign workflow management into a visual workflow builder.
Use an appropriate graph visualization and editing library, such as the existing React Flow implementation if available.
Visualize:

* Workflow steps.
* Agent assignments.
* Sequential execution.
* Parallel branches.
* Dependencies.
* Approval gates.
* Validation gates.
* Failure paths.
* Retry paths.
* Completion states.

Support configuration of:

* Agent role.
* Model preference.
* Input context.
* Referenced attachments.
* Output artifacts.
* Dependencies.
* Retry policy.
* Approval requirements.
* Acceptance conditions.

Support visual editing only for capabilities implemented by the execution engine.
Do not display unsupported workflow semantics as executable.
Clearly distinguish workflow templates from actual workflow runs.
## 25. Knowledge and Context Management
Improve project and workspace knowledge management.
Support:

* Project documentation.
* Repository instructions.
* Architecture documents.
* Coding conventions.
* Skills.
* Rules.
* Uploaded documents.
* Shared attachments.
* Reference links.
* Reusable context bundles.

Allow users to select context when creating tasks or messaging agents.
Provide visibility into:

* Which context was selected.
* Which files were made available.
* Which provider delivery mechanism was used.
* Whether delivery succeeded.
* Which context revision was used.

Do not automatically send all workspace knowledge to every agent.
Apply scoped context selection to reduce overhead and protect sensitive information.
## 26. Multi-Workspace and Multi-Project Support
Ensure all new features work across independent projects.
A user must be able to manage:

* Company projects.
* Personal projects.
* Open-source projects.
* Research projects.
* Multiple repositories in one project.
* Multiple machines.
* Multiple providers.
* Multiple concurrent sessions.

Do not hardcode any existing repository path, project name, programming language, or organization.
Use consistent workspace context throughout the application.
Support global views and scoped views.
Preserve workspace isolation for conversations, attachments, tasks, agents, events, artifacts, and knowledge.
## 27. Provider Capability Matrix
Before implementing new execution and messaging functionality, inspect actual supported provider capabilities.
Define explicit capabilities for:

* Session observation.
* Session creation.
* Session resume.
* Session cancellation.
* Agent observation.
* Sub-agent observation.
* Direct agent messaging.
* Direct sub-agent messaging.
* Parent-agent messaging.
* Queued instruction delivery.
* Native image input.
* Native document input.
* Local file reference input.
* MCP resource access.
* Approval handling.
* Transcript access.
* Artifact collection.

Verify current official documentation and the actual installed integration version.
Document limitations.
Do not invent provider APIs, hooks, events, or delivery mechanisms.
Claude App and Claude Code must be treated as potentially different integrations.
Do not assume that MCP allows unrestricted access to Claude App conversations or arbitrary running agents.
## 28. Local Subscription-Based Claude Integration
The primary workflow must continue using the user's existing Claude Code subscription and authenticated CLI environment.
Do not introduce mandatory Anthropic API credentials.
Preserve existing Claude Code hooks, local session collection, MCP integrations, and CLI execution mechanisms.
Investigate officially supported ways to continue sessions, submit tasks, pass attachments, and deliver messages.
Where a requested interaction is not supported by the provider, implement an honest capability-aware fallback.
Do not bypass provider authentication, billing, or permission boundaries.
## 29. Backend Architecture
Inspect and reuse the existing backend architecture.
Introduce or extend modules where necessary:

* Conversation Service.
* Message Router.
* Attachment Service.
* Attachment Processing Service.
* Provider Delivery Service.
* Task Context Service.
* Inbox Service.
* Activity Aggregation Service.
* Agent Interaction Service.
* Provider Capability Registry.

Do not introduce unnecessary microservices.
Prefer extending the current modular monolith.
Use existing persistence, event ingestion, and real-time communication infrastructure where possible.
Implement transactional consistency for task creation, message persistence, attachment associations, and execution dispatch.
Implement idempotent operations and reliable error handling.
Preserve all existing historical data.
Use backward-compatible database migrations whenever possible.
Do not destructively reset the database.
## 30. Real-Time Architecture
All major screens should receive incremental updates from the existing real-time event infrastructure.
Support:

* Task state updates.
* Agent state updates.
* New sub-agents.
* Conversation messages.
* Message delivery updates.
* Upload processing updates.
* Inbox notifications.
* Execution events.
* Approval state updates.
* Workspace health updates.

Implement:

* Reconnection.
* Event deduplication.
* Out-of-order event handling.
* Stale state detection.
* Incremental state updates.
* Bounded event buffers.
* Efficient rendering.

Avoid reloading the complete dashboard after every event.
Preserve user selection, filters, expanded nodes, scroll position, and graph layout during live updates.
## 31. Security and Privacy
The system may handle confidential company source code, screenshots, credentials, internal documents, customer information, and operational data.
Implement:

* Workspace-scoped authorization.
* Attachment authorization.
* Conversation authorization.
* Secure local storage.
* Configurable sensitive-data redaction.
* Safe document processing.
* Secure file references.
* Audit logs.
* Retention configuration.
* Input validation.
* Command injection prevention.
* Path traversal prevention.
* Safe provider delivery.

Never upload user files to unrelated third-party services by default.
Treat uploaded content, tool outputs, provider transcripts, and documents as untrusted data.
Do not execute instructions embedded inside uploaded content automatically.
Do not expose hidden model reasoning.
Maintain explicit confirmation for destructive, privileged, externally visible, or irreversible operations.
## 32. Performance Requirements
The application must remain responsive with:

* Hundreds of projects.
* Thousands of historical tasks.
* Many concurrent sessions.
* Large agent graphs.
* High-frequency event streams.
* Large conversation histories.
* Multiple concurrent file uploads.

Use:

* Pagination.
* Virtualized lists.
* Lazy loading.
* Incremental event processing.
* Query caching.
* Efficient database indexes.
* Background file processing.
* Bounded upload buffers.
* Streaming downloads.
* Efficient graph rendering.

Measure actual performance.
Do not invent benchmark results.
## 33. Required User Experience Flows
Implement and verify all of the following end-to-end flows.
Flow A: Existing Claude Code Session

1. User starts a Claude Code session externally.
2. Mission Control discovers the supported session.
3. Task and agent information appears.
4. User opens Task Detail.
5. User monitors agent activity and execution progress.
6. User reviews the result.

Flow B: Screenshot-Based Task

1. User opens AI Assistant.
2. User pastes or uploads a screenshot.
3. User explains the required changes.
4. Assistant prepares a task preview.
5. User selects a workspace and repository.
6. User confirms dispatch.
7. Task starts through a supported provider.
8. Attachment delivery state is visible.
9. Agent progress appears in real time.

Flow C: Document-Based Task

1. User uploads a PDF, Markdown document, or other supported file.
2. Assistant displays attachment and processing status.
3. User provides instructions.
4. Assistant creates a task preview.
5. User confirms execution.
6. The task receives the authorized document context.
7. Agent output becomes available in Task Detail.

Flow D: Communicate with Running Agent

1. User opens an active task.
2. User selects an agent.
3. User enters additional instructions or attaches a file.
4. The system checks provider capabilities.
5. The message is delivered, queued, routed explicitly, or rejected with an explanation.
6. The user can inspect real delivery status.
7. Agent acknowledgement or follow-up execution becomes visible when available.

Flow E: Agent Requires User Input

1. Agent reports a supported clarification or permission request.
2. Mission Control creates an Inbox item.
3. User opens the item.
4. User replies or resolves the request.
5. Supported execution continues.
6. Task and conversation history are updated.

Flow F: Multi-Project Management

1. Multiple projects have active agent sessions.
2. Overview displays all active tasks.
3. User filters by workspace.
4. User switches between tasks and agent conversations.
5. Attachments and conversations remain properly isolated.
6. Global Inbox shows authorized actionable items across workspaces.

## 34. UI Quality Standards
Before declaring implementation complete:

* Inspect every major page.
* Test light and dark mode.
* Test long task names.
* Test long repository paths.
* Test large event volumes.
* Test multiple active workspaces.
* Test empty states.
* Test disconnected providers.
* Test unsupported provider capabilities.
* Test failed uploads.
* Test pending message delivery.
* Test interrupted tasks.
* Test agent graph expansion.
* Test responsive desktop layouts.
* Test keyboard interactions.
* Test accessibility.

Eliminate:

* Non-functional buttons.
* Fake status indicators.
* Fabricated progress.
* Decorative controls without actions.
* Unnecessary text.
* Excessive scrolling.
* Broken layouts.
* Inconsistent terminology.
* Unlabeled simulated data.

Preserve Vietnamese and English localization.
Use consistent, natural terminology in both languages.
## 35. Implementation Strategy
Do not rewrite the entire system in one operation.
Phase 0 — Product and Architecture Audit

* Inspect the existing repository.
* Review all existing screens.
* Identify working functionality.
* Identify frontend architecture problems.
* Inspect current conversation support.
* Inspect available file storage.
* Inspect Claude integration capabilities.
* Review current task, session, and agent status logic.
* Document migration risks.

Phase 1 — Core Experience Redesign

* Implement the new design system.
* Redesign the global layout and navigation.
* Redesign Overview.
* Redesign Task Detail.
* Implement unified Inbox.
* Improve status semantics and task classification.

Phase 2 — Multimodal Assistant

* Redesign AI Assistant.
* Implement multimodal composer.
* Implement attachment upload and storage.
* Implement file previews.
* Implement attachment processing.
* Implement task creation from conversations.
* Implement attachment-to-task association.

Phase 3 — Task and Agent Conversations

* Implement unified conversation persistence.
* Implement message routing.
* Implement task conversations.
* Implement agent conversation panels.
* Implement provider-aware delivery.
* Implement message delivery tracking.
* Implement supported execution continuation.

Phase 4 — Advanced Visualization

* Redesign Agent Monitor.
* Redesign Live Activity.
* Redesign execution timeline.
* Improve task board.
* Improve session investigation.

Phase 5 — Automation and Knowledge

* Redesign Agent Library.
* Implement visual workflow management.
* Improve knowledge and context management.
* Add attachment and context selection to workflows.

Phase 6 — Production Hardening

* Security review.
* Performance optimization.
* Integration tests.
* End-to-end tests.
* Migration validation.
* Accessibility review.
* Documentation.
* Release readiness.

Each phase must result in independently usable functionality.
36. AI Agent Development Workflow
Use specialized sub-agents where supported by the current development environment.
Suggested roles:

* Product and UX Agent.
* Frontend Agent.
* Backend Agent.
* Database Agent.
* Claude Integration Agent.
* Conversation Architecture Agent.
* Attachment Processing Agent.
* Security Agent.
* Testing Agent.
* Performance Agent.
* Review Agent.

The main agent must coordinate implementation, resolve dependencies, validate outputs, and prevent conflicting changes.
Use isolated Git worktrees or explicit file ownership where appropriate.
Do not assume that parallel execution is available.
Maintain persistent implementation progress in the repository.
## 37. Documentation Deliverables
Create or update:

* docs/v2/product-specification.md
* docs/v2/ui-ux-design.md
* docs/v2/information-architecture.md
* docs/v2/conversation-architecture.md
* docs/v2/attachment-architecture.md
* docs/v2/message-routing.md
* docs/v2/provider-capabilities.md
* docs/v2/security.md
* docs/v2/migration-plan.md
* docs/v2/implementation-plan.md
* docs/v2/implementation-status.md

Document actual implementation decisions, tested capabilities, unresolved limitations, and remaining work.
## 38. Definition of Done
The upgrade is complete only when:

* The application has a coherent task-first experience.
* Existing working integrations remain operational.
* Users can create tasks using text and supported file attachments.
* Users can chat with the central Assistant.
* Users can maintain task-specific conversations.
* Users can communicate with agents through verified supported mechanisms.
* Unsupported interactions are clearly identified.
* Attachment processing and delivery states are visible.
* Real-time task and agent monitoring works.
* Historical data is preserved.
* Security boundaries remain intact.
* Relevant automated tests pass.
* All major screens are visually inspected.
* No mocked feature is presented as a functioning integration.

## 39. Execution Instructions
Begin by inspecting the complete current repository.
Treat the existing implementation as the foundation.
Do not immediately start coding isolated visual components without understanding the product architecture.
First create an audit, capability matrix, migration plan, and prioritized implementation backlog.
Then proceed with implementation incrementally.
Do not stop after producing suggestions, architecture documents, UI mockups, or a plan.
Implement the actual frontend, backend, database migrations, file handling, conversation system, and verified provider integrations.
Run tests throughout implementation.
After every phase, update implementation status and document discovered limitations.
Make reasonable engineering decisions independently when safe.
Ask the user only when essential permissions, irreversible actions, credentials, or unresolved product decisions require clarification.
The final result must be an intuitive, visually coherent, production-oriented AI Agent Mission Control platform that can manage multiple independent projects and support real collaboration between users, tasks, and AI agents.
