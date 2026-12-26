# Domain model

```
Organization 1-n Workspace 1-n Project 1-n Repository n-n Machine (repository_locations)
Session  -> Machine, Repository?, Workspace        Session n-n Task (task_sessions)
Task     -> Workspace, Project?, Repository?, parent Task?, depends on n Tasks
Execution (attempt) -> Task, Machine, Session?
Agent    -> Session, parent Agent?, Task?          any depth
ToolCall -> Session, Agent      FileChange -> Session, Agent, ToolCall?
Artifact -> Task? Session? Agent? Execution?       Approval -> Session, Agent?, Execution?
```

| Entity | Table | Notes |
| --- | --- | --- |
| Organization | `organizations` | One default row; present so multi-tenant use needs no key change |
| Workspace, Project | `workspaces`, `projects` | `Inbox` receives everything not yet assigned |
| Repository | `repositories`, `repository_locations` | Git repository or plain directory. Identity: normalized remote, else machine + path |
| Machine | `machines` | One per collector |
| Provider, Capability | `machine_providers` | Declared by the adapter in each heartbeat |
| Session | `sessions` | |
| Task, Dependency | `tasks`, `task_dependencies`, `task_sessions` | |
| Task attempt, Execution | `executions` | One row is one attempt |
| Agent, Agent execution, Relationship | `agents` | One row is one execution of an agent in a session; `parent_agent_id` is the relationship |
| Tool call, Command | `tool_calls` | A command is a tool call with `kind = command`, `command`, `exit_code` |
| File change | `file_changes` | `read`, `created`, `modified`, `deleted` |
| Artifact, Approval, Usage, Notification, Audit log | same names | |
| Agent role, Workflow | `agent_roles`, `workflows` | A role can name its tools and skills. A workflow is a list of stages; each names a role and the stages it waits for |
| Project settings | `projects` | Folder, knowledge, rules and models. Knowledge is shared by the projects of one workspace and by nobody else |
| Conversation, Message | `conversations`, `task_messages` | Written by a person or by the assistant, with target, way and delivery state. See [v2/message-routing.md](v2/message-routing.md) |
| Attachment | `attachments`, `attachment_links`, `attachment_deliveries` | A file, where it is used, and what each run got of it. See [v2/attachment-architecture.md](v2/attachment-architecture.md) |
| Revision | `task_revisions` | Title, description and criteria before each change |
| Put aside | `inbox_dismissed` | The inbox itself is computed, not stored |
| Event, dead letter | `events`, `dead_letters` | |

## Provenance

Every status carries a **basis**: `reported` (the provider said it), `measured` (AMC observed it directly, such as a process exit), `inferred` (derived, such as "idle for 30 minutes"), `user`. Missing values are NULL and are shown as unknown.

## Task origin

| Origin | Meaning |
| --- | --- |
| `created` | Made in AMC (UI or REST) |
| `discovered` | The provider's own task list reported it |
| `mcp` | Reported by an MCP client |
| `inferred` | AMC made it to represent an external session. Always labelled |

One inferred task per external top-level session, with a deterministic ID, so repeated events cannot duplicate it. Merging sets `merged_into`; later events follow the pointer.

## Task states

`internal/task/state.go` holds the table and is the only place that decides.

| From | Allowed to |
| --- | --- |
| DRAFT | QUEUED READY PLANNING RUNNING BLOCKED COMPLETED CANCELLED |
| QUEUED | READY PLANNING RUNNING BLOCKED FAILED CANCELLED DRAFT INTERRUPTED |
| READY | QUEUED PLANNING RUNNING BLOCKED COMPLETED CANCELLED DRAFT |
| PLANNING, RUNNING, WAITING_* | each other, BLOCKED RETRYING COMPLETED FAILED CANCELLED INTERRUPTED UNKNOWN |
| BLOCKED | any non-terminal state, COMPLETED FAILED CANCELLED |
| RETRYING | QUEUED PLANNING RUNNING FAILED CANCELLED INTERRUPTED |
| FAILED, INTERRUPTED, CANCELLED | QUEUED RETRYING RUNNING DRAFT; FAILED and INTERRUPTED also COMPLETED |
| COMPLETED | RUNNING QUEUED (reopen); BLOCKED RETRYING (a stage runs again) |
| UNKNOWN | any |

Rules:

- A session ending never completes a task. An inferred task becomes `INTERRUPTED` if a turn was running, otherwise `UNKNOWN`.
- A managed run that ends with a provider success moves the task to `WAITING_FOR_USER` (review). `COMPLETED` needs the user, an explicit MCP `complete_task`, the provider's own task list, or the per-task policy `accept_provider_result`.
- Once a user sets a terminal state, only the user or a new attempt changes it.

## Workflows

A conversation with the assistant is a task too (`tasks.assistant`), so messages, resume, approvals and history work for it without new rules. Lists and counts leave it out.

A task with a workflow does no work itself. Its stages are child tasks (`tasks.stage`), each depending on the stages in its `after` (without it: the one before), so stages without a common dependency run side by side, and the normal queue and dependencies drive them. Lists and counts leave stages out.

- The stage's prompt is made when a machine takes it, with the results of the earlier stages.
- A stage without a gate completes when the provider reports success. With a gate a person completes it. A stage with a verdict completes only if its result has the line `VERDICT: PASS`.
- The status of the task follows its stages that are not completed; one that needs the person comes first. When all are completed, it is `COMPLETED` if the last stage had a gate, else it waits for the person.

## Who does the work

A task without a workflow is done by one run. `exec_config.team` says how: `lead` (a main agent splits the work among workers, which are sub-agents that run at the same time, and checks the result), `solo` (one agent), or `auto`, the default. For `auto` the server decides when it queues the run: `lead` with 3 or more acceptance criteria, 3 or more list items in the request, or a request of 600 or more characters; else `solo`. The config of the execution holds the result, with `team_auto` if the server decided, and a continuation keeps it. A provider without the capability `subagent_observation` is always `solo`. Stages of a workflow and the assistant have no `team`. It is an instruction to the agent, not a guarantee: the recorded agents show what really happened.

## Progress

Computed only from evidence, in this order: explicit report (MCP), acceptance criteria checked, completed child tasks. The API returns `value`, `source`, `confidence`; with no evidence it returns null and the UI shows no progress bar.
