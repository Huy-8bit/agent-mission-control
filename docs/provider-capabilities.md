# Provider capabilities

Levels: **full** (documented interface, tested), **partial** (documented, with a stated gap), **experimental** (works, but relies on an undocumented or unstable format), **unsupported**.

Evidence: *measured* means seen with the installed CLI, version 2.1.358 on macOS, 2026-12-25. *docs* means read on code.claude.com/docs the same day. For Codex, *measured* means codex-cli 0.180.0-alpha.5.1 on macOS, 2026-12-26 (see the Codex section).

## Claude Code

| Capability | Level | Mechanism | Evidence and gap |
| --- | --- | --- | --- |
| `session_discovery` | full | `SessionStart` hook; `claude agents --json` | measured, docs. `-p` sessions are not in the listing |
| `task_discovery` | partial | `TaskCreated`, `TaskCompleted` hooks | docs. Not every session uses the provider's task list |
| `agent_lifecycle` | full | `SubagentStart`, `SubagentStop`, `Stop` | measured |
| `subagent_observation` | full | `agent_id` on hook input | measured. The docs do not state it for ordinary tool events |
| Background sub-agents of a managed run | full | `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0` in its environment | documented. Without it `-p` stops them ten minutes after the last turn of the main agent and reports success. A sub-agent that is stopped while the main agent waits makes the run `INTERRUPTED` |
| Parent of a sub-agent | partial | `PostToolUse` of `Agent`: caller `agent_id` + `tool_response.agentId` | measured. `SubagentStart` has no parent field; the parent is unknown until that event |
| `tool_observation` | full | `PreToolUse`, `PostToolUse`, `PostToolUseFailure` | measured. A denied call has no end event |
| `command_observation` | partial | `Bash` tool events | measured. The exit code is only in the error text of a failure |
| `file_observation` | partial | `Read`, `Write`, `Edit` tool events | measured. Files changed by shell commands are not seen, except in the Git diff of a managed run |
| `usage_reporting` | experimental | Session log; `result` message for managed runs | measured. Hooks carry no token usage |
| `cost_reporting` | partial | `total_cost_usd` of managed runs | docs: a client-side estimate, not a bill |
| `plan_usage` | experimental | `claude -p /usage --output-format stream-json`, field `usage_report.rate_limits` | measured: answers in 2 s, without a model and without tokens. docs (Agent SDK, `SDKUsageReport`): "its shape may change". The login stays inside `claude`; AMC reads no credential |
| `task_execution` | full | `claude -p --output-format stream-json --verbose` | measured with a subscription login |
| `session_cancel` | partial | `SIGINT`, then `SIGTERM`; managed runs only | measured: ends in 1 s, exit code 0, `result.subtype = error_during_execution` |
| `session_resume` | partial | `claude -p --resume <id>` | measured, same session ID. AMC offers it only when the session is not running |
| `session_pause` | unsupported | none | No control is shown |
| `live_permission_mode` | partial | `control_request` `set_permission_mode` on the stream-json input of managed runs | measured. The answer comes at once, and the mode applies to the running agent and its sub-agents. Waiting permission requests are not checked again: they are taken back, and the agent repeats the action under the new mode. Gap: the manual mode is named `default` by Claude Code (AMC maps it to `manual`); sessions in a terminal or the desktop app cannot be changed |
| `approval_observation` | full | `PermissionRequest` hook | measured. No `tool_use_id` in the input |
| `approval_handling` | partial | `PermissionRequest` hook output in managed runs | measured: allow and deny both work in `-p` mode |
| `history_import` | experimental | `~/.claude/projects/**/*.jsonl` | docs: "The entry format is internal to Claude Code and changes between versions" |
| `worktrees` | full | run options of the CLI | code (the adapter declares it). Not measured in this table |
| `agent_definitions` | full | run options of the CLI: `Agents`, `Agent`, `SubagentModel` | code (the adapter declares it). Not measured in this table |
| `run_tools` | full | `--mcp-config` without `--strict-mcp-config`, and `--allowedTools` for tools that need no question; used for [plugins](plugins.md) (as `amc-plugin-<key>`) and knowledge search | measured on macOS with the sample `hello`. Other tools follow the permission mode |
| `network_guard` | partial (unsupported on Windows) | `sandbox` in the file of `--settings`: file rules off, network on, `failIfUnavailable`, `deniedDomains` with the hosts of the connections; plus deny rules for the web tool and for container commands that name such a host | measured on macOS with 2.1.358: raw TCP to other computers refused, HTTPS and `git` through the proxy work, a denied host is refused also with `*` allowed. Not tried on Linux. [Gaps](security.md#databases-only-through-plugins) |

Surfaces: the docs say hooks run in the terminal, the IDE extensions and the desktop app's Code tab. AMC was measured with the CLI only. Cloud sessions do not read local settings and are not observed.

`--bare` skips hooks and does not use the subscription login, so AMC never uses it.

### Mapping

| Provider | Normalized |
| --- | --- |
| `SessionStart` | `session.started` |
| `UserPromptSubmit` | `message.user`, `session.updated` (active) |
| `PreToolUse` | `tool.started` |
| `PostToolUse`, `PostToolUseFailure` | `tool.completed`, `tool.failed`, plus `file.read`, `file.modified`; for `Agent`, `agent.updated` with the parent |
| `PermissionRequest` | `approval.requested` |
| Answer to `set_permission_mode` (`control_response`) | `permission.changed` (APPLIED, or FAILED with the reason) |
| `SubagentStart`, `SubagentStop` | `agent.started`, `agent.completed` |
| `TaskCreated`, `TaskCompleted` | `task.created`, `task.completed` (reported) |
| `Stop`, `StopFailure` | `message.assistant`, `session.updated` (idle), or `agent.failed` |
| `SessionEnd` | `session.ended` |

## Codex

Two sources. Managed runs read the structured output of `codex exec --json` (prompt on stdin). Other sessions come from the session log `~/.codex/sessions/**/rollout-*.jsonl`, whose format is internal to Codex and was seen in versions 0.177 to 0.180. Codex has no hooks.

Measured with codex-cli 0.180.0-alpha.5.1 on macOS, 2026-12-26, from ChatGPT.app and also in the VS Code extension. Not tested: Linux, Windows, older versions.

| Capability | Level | Mechanism | Evidence and gap |
| --- | --- | --- | --- |
| `session_discovery` | experimental | session log | measured. The end of a session is not recorded |
| `task_discovery` | unsupported | none | The plan of Codex has no IDs that could be followed |
| `agent_lifecycle` | partial | `codex exec --json` for managed runs; session log for others | measured |
| `subagent_observation` | experimental | session log | measured. Codex starts its sub-agents itself; the format is internal |
| `tool_observation` | partial | `item` events of the stream; log | measured. For some tools only the name is reported |
| `command_observation` | full | `command_execution` items | measured |
| `file_observation` | partial | `file_change` items (patch tool) | measured. Changes by shell commands are seen only in the Git diff of a managed run |
| `usage_reporting` | partial | `turn.completed` of a managed run; log | measured. A stopped or failed run reports no usage |
| `cost_reporting` | unsupported | none | Codex reports tokens, no cost |
| `task_execution` | partial | `codex exec --json`, sandbox `read-only` or `workspace-write` | measured. Nothing is asked during a run; network is off |
| `session_cancel` | partial | `SIGINT` | measured: ends in about 1 s, exit code 1, the session can be resumed. Managed runs only |
| `session_resume` | partial | `codex exec resume <thread>` | measured. Offered only when the session is not running |
| `session_pause` | unsupported | none | No control is shown |
| `approval_observation` | unsupported | none | A managed run cannot ask; the sandbox refuses instead |
| `approval_handling` | unsupported | none | Same. Approvals are forced to `never` |
| `history_import` | experimental | session log | measured. Format internal |
| `run_tools` | partial | `-c mcp_servers.amc-plugin-<key>...` (the same prefix as with Claude Code; Codex would merge servers of the same name) with `enabled_tools` and `default_tools_approval_mode="approve"`; used for [plugins](plugins.md) | code and automated tests of the arguments. Only tools that run without a question; the server runs outside the sandbox and is required, so one that does not start ends the run. Measured with codex-cli, a home of its own and a simulated model; not with a real model |
| `network_guard` | partial | Nothing to set: the sandbox gives commands no network | documentation of Codex. Tool servers of the person are not covered |
| `live_messages` | unsupported | none | Codex reads its input once. A message starts the next run |
| `live_permission_mode` | unsupported | none | Measured with codex-cli 0.180.0-alpha.5.1: `codex exec` reads its settings once. The app server takes approval and sandbox policy only for later turns ("subsequent turns"), and `turn/settings/update` has no such field. A new mode counts from the next run |
| `subagent_messages` | unsupported | none | Only the main agent takes messages |
| `image_input` | full | `--image` | PNG, JPEG, GIF, WebP. Other images are given as a file |
| `document_input` | partial | path in the prompt | The agent reads the document and its text with commands |
| `file_input` | full | private copy on the machine | measured |
| `transcript_access` | partial | stream and log | Hidden reasoning is never read |
| `artifact_access` | partial | final answer and Git diff of managed runs | measured |
| `tool_servers` | partial | the person's own servers | They act outside the sandbox, also in read-only mode. A call that needs approval is refused |
| `plan_usage` | experimental | `codex app-server`, method `account/rateLimits/read` | measured: answers in about 1.25 s, without a model. The app server is itself experimental |
| `worktrees` | unsupported | none | Codex picks the place and name of its worktrees itself, outside the allowed folders |
| `agent_definitions` | unsupported | none | Codex starts its own sub-agents but does not enforce the limits of a role, such as read-only |

Sandbox: the folder, `/tmp` and `$TMPDIR` are writable; `.git`, `.codex`, `.agents` and `.aws` in the folder are read-only, so Codex cannot commit. Administrator settings (`/etc/codex`, macOS managed profile) that touch approvals or the sandbox make the run refuse. After each turn the settings in the log are compared; a weakened run is marked failed. This detects, but does not prevent.

Threads: Codex chooses the ID of its thread. The mapping is kept in `codex-threads.json` (mode 0600) in the state directory. So the page shows `codex resume` only for sessions that Mission Control did not start. A turn that a person continues with `codex exec resume` on a thread that Mission Control started is not reported.

### Mapping

| Provider | Normalized |
| --- | --- |
| `thread.started` | `session.started` |
| `turn.started` | `session.updated` (active), `agent.updated` (running) |
| `turn.completed` | `session.updated` (idle), `agent.updated` (idle), `usage.updated` |
| `turn.failed` | `agent.failed` |
| `item.started`, `item.completed` (command, file change, MCP, web search, agent) | `tool.started`, `tool.completed` or `tool.failed`; `file.modified`; `agent.updated` for a spawned agent |
| `item.completed` of an agent message | `message.assistant` |
| `error` | `notification.raised` (warning) |
| Session log: `session_meta`, `task_started`, `item_completed`, `turn_aborted`, `token_usage_record` | session, agent, tool, usage events of the same kinds, for sessions that are not managed runs |

Reasoning items are dropped.

## Claude app (chat)

| Capability | Level |
| --- | --- |
| Passive observation of chats | unsupported: no documented mechanism |
| Explicit reporting through the AMC MCP server | full |

## Mock

All capabilities, all **simulated**. Sessions, tasks and events carry `simulated = true` and the UI labels them.

## Custom agents

Any program can send normalized events with `amc emit` or `POST /api/v1/collector/events`. Observation only.

## Not implemented

Gemini CLI, OpenCode, Cursor, Aider. They do not appear as integrations. See `docs/adapter-guide.md` for how to add one.
