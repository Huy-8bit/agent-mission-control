# Architecture

Agent Mission Control (AMC) is a local-first control plane for AI coding agents. It observes agent sessions, keeps a task system next to them, and can start provider CLIs when the user asks. It knows nothing about any particular project.

## Components

```
 Claude Code (CLI / IDE / desktop Code tab)      MCP clients (Claude app, ...)
   | hooks (amc hook)     | local session logs        | stdio (amc mcp)
 Codex (CLI / ChatGPT app / VS Code)
   | session logs, codex exec --json
   v                      v                           |
 +--------------- amc-collector (native, per machine) |
 | adapters -> normalize -> redact -> disk spool      |
 | -> batched sender            runner (opt-in)       |
 +-----------------|------------------^---------------+
     HTTPS / HTTP  | events, heartbeat | commands (runs, permission mode changes, power actions), approval decisions (long poll)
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

1. A provider emits something: a hook call, a line in a session log, a line of structured CLI output (`claude -p` stream, `codex exec --json`).
2. The provider adapter in the collector turns it into normalized events. Event IDs are derived from what happened (`session + tool_use_id + phase`), so the same fact seen through two channels becomes one event.
3. The collector redacts and truncates, then appends to a disk spool. The sender posts batches and advances the cursor only after the server confirms.
4. The server queues batches in a bounded queue. One writer inserts events and updates projections in the same transaction. Invalid events go to `dead_letters`; they never block a batch.
5. After commit, events go to the SSE hub. A slow subscriber is dropped with a `reset` message and refetches.

## Key properties

- **One writer.** Commit order equals `seq` order, so an SSE client can resume from `Last-Event-ID` without missing events. The server holds a PostgreSQL advisory lock; a second instance refuses to start.
- **Projections are derived.** Session, agent, tool, file, usage and approval rows come from events and can be rebuilt with `amc-server replay`. Things the user decided (tasks they created, renames, links, merges, workspace assignment) live in separate columns or tables and survive.
- **Deterministic internal IDs.** Internal IDs are UUIDv5 of provider + machine + external ID. External IDs are stored separately.
- **Observation and control are separate.** Hooks used for observation return nothing and always exit 0. Execution needs `execution.enabled` in the collector's own config file, which the server cannot change. A person at the machine can, with `amc-collector allow` or in the folder window that the web app asks for.
- **Power actions are requests, not commands.** A row in `power_requests` goes through a countdown. The machine gets it at most once, and runs it only after the server says yes at the right time (`begin`). Its own config can switch them off. See [setup.md](setup.md#power-actions).
- **The collector dials out.** The server never connects to a machine, so remote machines need no open port.
- **The collector does all file work.** The server cannot see a machine's files. Knowledge is sent as `knowledge` commands: `check`, `list`, `read`, `toc`, `search`, `collect`, `stat`, `apply`, `undo`. For `toc`, `search` and reading by lines it keeps a catalogue of each source in its state folder (`knowledge-index/`, `internal/knowindex`): names, headings and places to start reading, and only the text of Office and UTF-16 files. A search streams through the files, so a source of any size needs little memory. An agent in a run gets the same three as tools (`amc mcp --knowledge`), over the socket of the collector, limited to the sources of its workspace or project. Zips go as raw bodies on `/collector/knowledge/{command_id}/bundle`, only to the machine that was asked and only while its command is open. They are read and written as streams, so their size does not matter for memory. During long work the collector reports every 10 seconds on `/progress`; without that the server gives the command up. An upload or an export that takes longer than 20 seconds answers 202 and goes on; its record says how far it is, and its files come in pages of `/files`. The collector checks every path, link, secret and type again, keeps a journal and the old text of each changed file under its state folder (`knowledge/<change-id>/`), and rolls back all of a change if one step fails.
- **Plugins belong to the machine.** The collector checks (`internal/plugin`), stores, approves and starts them; secrets stay in its state folder (`plugins/`). It takes plugins and skills from the plugin folder (`internal/collector/plugin_folder.go`) at the start and on request, and reports the folder in its heartbeat. Each installed copy is one connection; the page groups them by name. The server sends `plugin` commands, keeps a copy of the list that comes with each answer, and the places where each is on (`plugins`, `plugin_scopes`, migration 0013). An uploaded zip waits in the data folder until the machine fetches it. A skill from GitHub or from a text becomes such a zip on the server (`internal/server/skills.go`); `plugins.source` keeps where it came from (migration 0015). When a run is given out, the server puts the plugins that are approved and switched on into its spec; a provider with `run_tools` gets each as a tool server `amc plugin-run`, which asks the collector again over its socket and then becomes the plugin's program. The collector also writes the guides and skills into the folder of the run and names them in the instructions of the agent and its sub-agents (`plugin_guide.go`). With the setting `data_through_plugins` it gives the adapter the hosts of all connections as `RunHooks.Guard`; a provider with `network_guard` enforces it. See [plugins.md](plugins.md).
- **Setup profiles are server data.** Roles, workflows, workspaces, projects and settings are written as a file by the server. An import is a plan first (preview), then the same plan is applied, and a digest proves that the person saw that plan.

## Module boundaries

`internal/event` imports nothing else from this repository, and `providers/contracts` imports only `internal/event`. `internal/knowledge` has no database and no HTTP: the secret guard, the zip format, reversible changes and the tidy engine. The tidy engine only plans; the AI has no tools and the text is moved by the code. `internal/plugin` only reads, checks and unpacks plugins: it starts and approves nothing. `internal/store` owns the connection and migrations, `internal/ingest` writes the projections, `internal/server` owns HTTP and the read queries, the knowledge and profile routes, and the profile import. `internal/task` alone decides task states. Provider packages are imported only by the collector and the CLI, never by the server: the server learns capabilities from collector heartbeats.

## A tool with which the assistant changes something

The card for the person and the effect come from one function, so they cannot differ. For a new tool:

1. Add its name, description and parameters to `Tools` in `internal/assistant`. Nested values have the type `object` or `objects` with `Fields`; `Null` allows null. Unknown and missing arguments are refused from this list.
2. Write `plan(x *assist, p *proposal) error` and add it to `changeTools` in `internal/server/assistant_change.go`. It only reads. It decodes the arguments with `x.input`, names the target (`p.aim`), and fills `p.UsedBy` (`x.users`), `p.Rows` (`p.row`) and `p.Notes` (`p.note`). An `apiError` that it returns is shown as the problem and refuses the call.
3. `p.do` calls the handler of the web with `x.s.act(ctx, ...)`, with the context that it gets. `p.lock` locks the row in the transaction and compares it with what was read (`sameVersion`).
4. If the handler writes with `Server.write`, or calls `joinWrite` first in its own transaction, set `joined`: the lock, the yes and the change are then one transaction. Otherwise lock and yes come just before the handler, and a refusal of the handler uses the yes up.
5. Add new field names and sentences to `internal/server/telegram_change.go` and to the web app, and a case to `TestAssistantChangeNeedsYes`.

## Deployment

Single machine: `docker compose up -d` (PostgreSQL + server on `127.0.0.1:7410`) and a native collector. Central server: put a TLS proxy in front, set `AMC_PUBLIC_URL`, and enroll each machine with its own token.

## Scale limits

One server process; vertical scaling only. The ingest interface is the seam if ingestion ever has to be split out. See `docs/benchmarks.md` for measured numbers.
