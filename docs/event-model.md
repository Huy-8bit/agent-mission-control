# Event model

Go type: `internal/event`. Schema version: 1.

```json
{
  "event_id": "uuid",            "schema_version": 1,
  "event_type": "tool.completed", "timestamp": "2026-01-01T10:00:00.123Z",
  "provider": "claude-code",      "machine_id": "uuid",
  "session_id": "uuid",           "task_id": "uuid?",
  "agent_id": "uuid?",            "parent_agent_id": "uuid?",
  "execution_id": "uuid?",        "correlation_id": "string?", "causation_id": "uuid?",
  "external": {"session": "provider id", "agent": "provider id", "tool_call": "provider id"},
  "source": "hook", "basis": "reported", "severity": "info", "simulated": false,
  "summary": "one line for people", "payload": {}, "raw": null
}
```

`workspace_id` is resolved by the server from the repository and is never trusted from a collector. `source` is one of `hook`, `log`, `stream`, `process`, `runner`, `mcp`, `api`, `server`, `mock`, `custom` (`amc emit`).

## Types

`session.started|updated|ended`, `message.user|assistant`, `task.created|started|updated|completed|failed`, `agent.started|updated|completed|failed`, `tool.started|completed|failed`, `command.started|completed`, `file.read|modified`, `approval.requested|resolved`, `permission.changed`, `artifact.created`, `usage.updated`, `execution.updated`, `notification.raised`.

`permission.changed` is one step of a change of a task's permission mode. Its payload has `change_id`, `from`, `to`, `by`, `via`, `status` (`APPLIED`, `NEXT_RUN`, `FAILED`), `error` and `withdrawn`, the number of waiting approvals that the change took back. The collector emits `APPLIED` or `FAILED` when the provider answers, and the server writes `NEXT_RUN` or the outcome of a run that ended, with the same change ID. A waiting approval that a change takes back is `approval.resolved` with the status `WITHDRAWN`, and nobody decided it.

These are internal names. The mapping from provider names is in the adapter and in `provider-capabilities.md`. When a command runs through a tool, the adapter emits `tool.*` with a `command` block; `command.*` is for providers that expose commands without a tool.

## Identity and deduplication

`event_id = UUIDv5(namespace, session_id | natural key)`. Examples of natural keys: `tool:<tool_use_id>:end`, `usage:<message_id>:<output_tokens>`. The same tool completion seen by a hook and in the session log has one ID; the first copy wins, `events.event_id` is unique, and inserts use `ON CONFLICT DO NOTHING`. Only events that were really inserted are projected.

## Ordering

Delivery order is not trusted. Projections are written so that order does not matter:

- start times use the minimum, activity times the maximum;
- a finished tool call or agent is never set back to running by a late start event;
- a session status changes only if the event is not older than the one that set it;
- an event for an unknown session or agent creates a stub that later events fill in.

`tests/replay_test.go` shuffles a recorded stream and compares the result with the ordered one.

## Failure handling

Schema, size (256 KiB per event) or ownership errors go to `dead_letters` with a reason. If a batch fails while projecting, it is retried event by event inside savepoints, and only the failing event is dead-lettered. Dead letters can be retried from Settings.

## Replay

`amc-server replay` empties derived tables and applies all stored events in `(occurred_at, seq)` order. Events deleted by retention cannot be replayed, so replay refuses to run after retention has removed rows unless `--allow-partial` is given.

## Streaming

`GET /api/v1/stream` (SSE). `id:` is `seq`. On reconnect the server sends what was missed, up to 1000 events; beyond that, or when a client is too slow, it sends `event: reset` and the client refetches.
