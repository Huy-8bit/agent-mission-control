# Architecture

Agent Mission Control (AMC) is a local-first control plane for AI coding agents. It observes agent sessions, keeps a task system next to them, and can start provider CLIs when the user asks. It knows nothing about any particular project.

## Components

```
 Claude Code (CLI / IDE / desktop Code tab)      MCP clients (Claude app, ...)
   | hooks (amc hook)     | local session logs        | stdio (amc mcp)
   v                      v                           |
 +--------------- amc-collector (native, per machine) |
 | adapters -> normalize -> redact -> disk spool      |
 | -> batched sender            runner (opt-in)       |
 +-----------------|------------------^---------------+
     HTTPS / HTTP  | events, heartbeat | commands, approval decisions (long poll)
                   v                   |               v
 +--------------------- amc-server (Go modular monolith) -----------------+
 | auth | ingest (single writer) -> projector | tasks | execution         |
 | approvals | artifacts | analytics | retention | SSE hub | embedded web |
 +--------------------------------|---------------------------------------+
                                  v
                             PostgreSQL                 Browser (REST + SSE)
```

| Binary | Role |
| --- | --- |
| `amc-server` | REST, SSE, ingestion, projections, background workers, serves the web app |
| `amc-collector` | Per-machine daemon: adapters, buffering, delivery, optional execution |
| `amc` | CLI: hook entry point, MCP stdio server, custom events, integration setup. Tokens and the login link are commands of `amc-server` |

## Data flow

1. A provider emits something: a hook call, a line in a session log, a line of structured CLI output.
2. The provider adapter in the collector turns it into normalized events. Event IDs are derived from what happened (`session + tool_use_id + phase`), so the same fact seen through two channels becomes one event.
3. The collector redacts and truncates, then appends to a disk spool. The sender posts batches and advances the cursor only after the server confirms.
4. The server queues batches in a bounded queue. One writer inserts events and updates projections in the same transaction. Invalid events go to `dead_letters`; they never block a batch.
5. After commit, events go to the SSE hub. A slow subscriber is dropped with a `reset` message and refetches.

## Key properties

- **One writer.** Commit order equals `seq` order, so an SSE client can resume from `Last-Event-ID` without missing events. The server holds a PostgreSQL advisory lock; a second instance refuses to start.
- **Projections are derived.** Session, agent, tool, file, usage and approval rows come from events and can be rebuilt with `amc-server replay`. Things the user decided (tasks they created, renames, links, merges, workspace assignment) live in separate columns or tables and survive.
- **Deterministic internal IDs.** Internal IDs are UUIDv5 of provider + machine + external ID. External IDs are stored separately.
- **Observation and control are separate.** Hooks used for observation return nothing and always exit 0. Execution needs `execution.enabled` in the collector's own config file, which the server cannot change. A person at the machine can, with `amc-collector allow` or in the folder window that the web app asks for.
- **The collector dials out.** The server never connects to a machine, so remote machines need no open port.

## Module boundaries

`internal/event` imports nothing else from this repository, and `providers/contracts` imports only `internal/event`. `internal/store` owns the connection and migrations, `internal/ingest` writes the projections, `internal/server` owns HTTP and the read queries. `internal/task` alone decides task states. Provider packages are imported only by the collector and the CLI, never by the server: the server learns capabilities from collector heartbeats.

## Deployment

Single machine: `docker compose up -d` (PostgreSQL + server on `127.0.0.1:7410`) and a native collector. Central server: put a TLS proxy in front, set `AMC_PUBLIC_URL`, and enroll each machine with its own token.

## Scale limits

One server process; vertical scaling only. The ingest interface is the seam if ingestion ever has to be split out. See `docs/benchmarks.md` for measured numbers.
