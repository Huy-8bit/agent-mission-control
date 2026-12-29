# Agent Mission Control

See and control the work of AI coding agents on your own machines: sessions, agents and sub-agents, tool calls, file changes, tasks, approvals. Claude Code is supported first, OpenAI Codex second; the core knows no provider by name.

- **A software factory.** Agent roles with their own model, workflows with stages that you approve, knowledge and rules for each project folder, and a chat in every task.
- **Plugins.** Give agents more tools, written by you, others or an AI: copy its folder into `plugins/`, fill in the connection, approve it on the machine, switch it on per workspace or project. Skills are found on skills.sh and SkillsMP, installed from GitHub, a text or a folder and approved the same way, and agents reach databases only through plugins. See [plugins](docs/plugins.md) and the [samples](plugins/README.md).
- **Move the setup.** Export roles, workflows, workspaces and projects as a file, and the documents of a workspace or project as a zip, then import them on another machine after a preview. Documents can be read, added, checked and tidied by AI with an undo.
- **An assistant in the app.** Ask what runs and what waits, or tell it to create, run, stop or correct a task. It asks before each change.
- **Machine control.** Put a machine to sleep, restart it or shut it down from the app, Telegram or the assistant. Each needs a confirmation and can be cancelled for 30 seconds. macOS only for now.
- **Local first.** PostgreSQL and one Go server in Docker, one small native collector per machine. Nothing leaves your network.
- **Not invasive.** Agents keep running if Mission Control is down. Observation hooks print nothing and never block.
- **Honest.** Unknown stays unknown. Every status says whether it was reported, measured or inferred. Estimates and simulated data are labelled.
- **Uses your own login.** Runs go through the installed `claude` or `codex` program, with the login it already has. No API key.

## Start

You need Docker, Go 1.26 and, for Claude Code, its CLI or the desktop app. For Codex, the program from ChatGPT.app or the VS Code extension is found by itself; nothing is installed for it.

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

Then follow [docs/setup.md](docs/setup.md) to add the Claude Code hooks or connect the Claude app. Codex needs no step; its switch is in the same file.

## Documents

| For | Read |
| --- | --- |
| Installing and operating | [setup](docs/setup.md), [security](docs/security.md), [limitations](docs/limitations.md) |
| Using it | [user guide](docs/user-guide.md), [plugins](docs/plugins.md), [provider capabilities](docs/provider-capabilities.md) |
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
