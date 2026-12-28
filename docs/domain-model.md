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
| Power request | `power_requests` | A request to sleep, shut down or restart one machine: who asked, through which way, what ran there, and its state (`REQUESTED` to `DONE`, `FAILED`, `UNKNOWN`, `CANCELLED`, `EXPIRED`). At most one open per machine |
| Agent role, Workflow | `agent_roles`, `workflows` | A role can name its tools and skills. A workflow is a list of stages; each names a role and the stages it waits for |
| Project settings | `projects` | Folder, knowledge, rules and models. Knowledge is shared by the projects of one workspace and by nobody else |
| Conversation, Message | `conversations`, `task_messages` | Written by a person or by the assistant, with target, way and delivery state. See [v2/message-routing.md](v2/message-routing.md) |
| Attachment | `attachments`, `attachment_links`, `attachment_deliveries` | A file, where it is used, and what each run got of it. See [v2/attachment-architecture.md](v2/attachment-architecture.md) |
| Revision | `task_revisions` | Title, description and criteria before each change |
| Put aside | `inbox_dismissed` | The inbox itself is computed, not stored |
| Permission change | `permission_changes` | One change of a task's permission mode: who asked, via which way, from and to which mode, and its status (`PENDING`, `APPLIED`, `NEXT_RUN`, `FAILED`). At most one pending per run. Also the yes of a person that an assistant change rests on |
| Event, dead letter | `events`, `dead_letters` | |
| Knowledge source | `workspaces.knowledge`, `projects.knowledge` | A list of `{path, about}`. Optional `title`, `group`, `first` (migration 0010). A list with only `path` and `about` works as before |
| Knowledge check | `knowledge_checks` | The last look of a machine at a source: status, documents, bytes, index, outline. Kept 30 days |
| Knowledge file | `knowledge_files` | An upload or an export zip in the data folder. Gone a day after the work on it ended |
| Knowledge change | `knowledge_changes` | One import, upload or tidy applied on a machine, with the list of sources before and after, and undo state (`APPLYING`, `APPLIED`, `UNDONE`, `FAILED`) |
| Knowledge tidy | `knowledge_tidies` | An AI proposal for one source. Its document texts and change are emptied once used or after a day (`DISCARDED`) |
| Profile origin | `profile_origins` | What an import made here, by its ID in the file, so that the next import finds it again, also under another name |
| Hidden task | `tasks.hidden` | A task that Mission Control needs for itself (a tidy run). Always an assistant task, kept out of the lists |

## Files that move between machines

| File | Format | Notes |
| --- | --- | --- |
| Setup profile | JSON: `format` `agent-mission-control-profile`, `version` 1 | Optional keys: `project.workspace_name`, `item.saved_as`, `permission.detail`. Settings have the id `settings`. Older files with only roles and workflows are accepted |
| Knowledge zip | `manifest.json` (format `agent-mission-control-knowledge`, version 1) and `files/<key>/<path>` | Manifest lists the sources and the left-out files. No limit of size; at most 1,000,000 files |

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

A task without a workflow is done by one run. `exec_config.team` says how: `lead` (a main agent splits the work among workers, which are sub-agents that run at the same time, and has the result checked), `solo` (one agent), or `auto`, the default. For `auto` the server decides when it queues the run: `solo` only for one short question (one line of fewer than 200 characters that ends with a question mark, with fewer than 3 acceptance criteria), else `lead`. The main agent may still do a single change in one place alone, and is told to say so. The config of the execution holds the result, with `team_auto` if the server decided, and a continuation keeps it. A continuation of a conversation with nothing recorded, such as one begun in a terminal, is `solo` unless a person chose `lead`. A provider without the capability `subagent_observation` is always `solo`. Stages of a workflow and the assistant have no `team`. It is an instruction to the agent, not a guarantee: the recorded agents show what really happened.

## Which model does the work

- Main agent: the model chosen for the task, else that of the project. A `lead` run with neither uses the provider's `@strong` model; `solo` uses the provider's default.
- Worker, first that is set: `subagent_model` of the task, `exec_config.role_models` of the task, `subagent_model` of the project, the model of the role, the provider's default. The provider puts one sub-agent model over every worker, so when `role_models` applies to a sub-agent of the run, the run sends none and the project's is written into each other role; an agent that the project defines itself then keeps its own.
- Stage of a workflow: its agent gets the model of the stage (also from `stage_models`), else `role_models`, else the role, the task, the project. Its sub-agents follow the rule for workers.
- A continuation keeps the model of the last attempt of the conversation that started and did not fail, unless the message names one. Without such an attempt the model is chosen as for a new run.

The config of the execution of a `lead` run lists the planned `workers` with the model that was fixed for each. It is what the main agent was told, not what ran.

## Progress

Computed only from evidence, in this order: explicit report (MCP), acceptance criteria checked, completed child tasks. The API returns `value`, `source`, `confidence`; with no evidence it returns null and the UI shows no progress bar.
