# Provider capabilities

Levels: **full** (documented interface, tested), **partial** (documented, with a stated gap), **experimental** (works, but relies on an undocumented or unstable format), **unsupported**.

Evidence: *measured* means seen with the installed CLI, version 2.1.358 on macOS, 2026-12-25. *docs* means read on code.claude.com/docs the same day.

## Claude Code

| Capability | Level | Mechanism | Evidence and gap |
| --- | --- | --- | --- |
| `session_discovery` | full | `SessionStart` hook; `claude agents --json` | measured, docs. `-p` sessions are not in the listing |
| `task_discovery` | partial | `TaskCreated`, `TaskCompleted` hooks | docs. Not every session uses the provider's task list |
| `agent_lifecycle` | full | `SubagentStart`, `SubagentStop`, `Stop` | measured |
| `subagent_observation` | full | `agent_id` on hook input | measured. The docs do not state it for ordinary tool events |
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
| `approval_observation` | full | `PermissionRequest` hook | measured. No `tool_use_id` in the input |
| `approval_handling` | partial | `PermissionRequest` hook output in managed runs | measured: allow and deny both work in `-p` mode |
| `history_import` | experimental | `~/.claude/projects/**/*.jsonl` | docs: "The entry format is internal to Claude Code and changes between versions" |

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
| `SubagentStart`, `SubagentStop` | `agent.started`, `agent.completed` |
| `TaskCreated`, `TaskCompleted` | `task.created`, `task.completed` (reported) |
| `Stop`, `StopFailure` | `message.assistant`, `session.updated` (idle), or `agent.failed` |
| `SessionEnd` | `session.ended` |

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

Codex, Gemini CLI, OpenCode, Cursor, Aider. They do not appear as integrations. See `docs/adapter-guide.md` for how to add one.
