# Implementation plan

Each phase ends with something that runs. Status is in `implementation-status.md`.

| Phase | Deliverable | Check |
| --- | --- | --- |
| 0 | Capability research, documents, contracts, schema | Probe of the installed CLI |
| 1 | Server, PostgreSQL, ingest, projector, SSE; collector with Claude Code hooks and logs; Overview, Sessions, Agent Graph, Live Activity | A real session appears live |
| 2 | Workspaces, repositories, tasks, hierarchy, dependencies, timeline, history | API and state tests |
| 3 | Runner, queue, cancel, resume, approvals, artifacts | A task created in the UI runs through the CLI |
| 4 | MCP server, custom events, multi-machine tokens | MCP client test, two collectors |
| 5 | Retention, replay, benchmarks, end-to-end tests, packaging, guides | Benchmarks measured, `make check` passes |

## File ownership for parallel work

| Area | Owner |
| --- | --- |
| `internal/event`, `providers/contracts`, `api/`, `migrations/`, `internal/{store,server,task,...}`, `cmd/server` | control plane |
| `providers/{claudecode,mock}`, `internal/collector`, `cmd/collector`, `cmd/cli` hook, emit and integrate commands | collector |
| `apps/web` | web |
| `integrations/mcp` | MCP |

`internal/event`, `providers/contracts` and `api/openapi.yaml` are the contracts between them. Only the control plane owner changes them.
