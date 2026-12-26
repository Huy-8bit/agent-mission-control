# Agent Mission Control

See and control the work of AI coding agents on your own machines: sessions, agents and sub-agents, tool calls, file changes, tasks, approvals. Claude Code is supported first; the core knows no provider by name.

- **A software factory.** Agent roles with their own model, workflows with stages that you approve, knowledge and rules for each project folder, and a chat in every task.
- **An assistant in the app.** Ask what runs and what waits, or tell it to create, run, stop or correct a task. It asks before each change.
- **Local first.** PostgreSQL and one Go server in Docker, one small native collector per machine. Nothing leaves your network.
- **Not invasive.** Agents keep running if Mission Control is down. Observation hooks print nothing and never block.
- **Honest.** Unknown stays unknown. Every status says whether it was reported, measured or inferred. Estimates and simulated data are labelled.
- **Uses your Claude subscription.** Runs go through the installed `claude` CLI. No API key.

## Start

You need Docker, Go 1.26 and, for Claude Code, its CLI or the desktop app.

```bash
make setup    # once: server, tools, this machine enrolled, the command amc installed
amc           # from now on: starts everything and opens the browser
```

| Command | What it does |
| --- | --- |
| `amc` | Starts Docker, the server and the collector if they do not run, then opens http://localhost:7410. The terminal can be closed |
| `amc status` | What runs, and the folders that tasks may work in |
| `amc stop` | Stops both. The data stays |
| `amc logs` | The end of the collector's log |
| `amc start --build` | Builds again after a change of the source, then starts |

There is no user name, password or token on your own machine, and the interface is in Vietnamese or English (switch at the top right). You allow a folder once, in the folder window that *Choose folder…* opens when you create a task.

Then follow [docs/setup.md](docs/setup.md) to add the Claude Code hooks or connect the Claude app.

## Documents

| For | Read |
| --- | --- |
| Installing and operating | [setup](docs/setup.md), [security](docs/security.md), [limitations](docs/limitations.md) |
| Using it | [user guide](docs/user-guide.md), [provider capabilities](docs/provider-capabilities.md) |
| Changing it | [architecture](docs/architecture.md), [domain model](docs/domain-model.md), [event model](docs/event-model.md), [adapter guide](docs/adapter-guide.md), [API](api/openapi.yaml), [decisions](docs/adr) |
| Status | [implementation status](docs/implementation-status.md), [benchmarks](docs/benchmarks.md), [roadmap](docs/roadmap.md) |

## Development

```bash
make check     # lint, Go tests with a real PostgreSQL, web tests
make web       # build the web app into the server
make bench     # measure ingestion and queries
make help
```

## Telegram and self-update

Chat with Mission Control and give tasks from Telegram, and let it change itself after your approval: [docs/telegram.md](docs/telegram.md).
