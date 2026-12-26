# Setup and operation

## Server

`make setup` creates `.env` with a random database password, starts `compose.yaml` (PostgreSQL 17 and the server) and enrolls this machine. The server is published on `127.0.0.1:7410` only.

| Variable | Default | Meaning |
| --- | --- | --- |
| `AMC_DATABASE_URL` | required | PostgreSQL URL (set by Compose) |
| `AMC_ADDR` | `127.0.0.1:7410` | Listen address |
| `AMC_PUBLIC_URL` | `http://localhost:7410` | Address that people open. `https` makes the login cookie secure-only |
| `AMC_ALLOWED_HOSTS` | | More accepted `Host` values, comma separated |
| `AMC_LOGIN` | `on`; Compose sets `off` | `off`: nobody signs in, and every program on this machine can use Mission Control. Accepted only while `AMC_PUBLIC_URL` and `AMC_ALLOWED_HOSTS` are names of this machine |
| `AMC_DATA_DIR` | none; Compose sets `/data`, the volume `files` | Folder for attached files. Without it, files cannot be attached |
| `AMC_MAX_UPLOAD_MB` | 25 | Largest attached file, 1 to 200 |
| `AMC_DB_MAX_CONNS` | 16 | Connections |
| `AMC_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

Run without Docker: `make build`, set `AMC_DATABASE_URL`, then `./bin/amc-server serve`. Migrations run at start.

Commands inside the container: `docker compose exec server /amc-server <command>`.

| Command | Use |
| --- | --- |
| `login-link` | One-time link that signs a browser in as admin. Only needed with `AMC_LOGIN=on` |
| `token create -name N -role R` | Token for `admin`, `viewer`, `collector` or `mcp` (needs `-workspace ID`). Shown once |
| `replay` | Rebuild sessions, agents, tools and inferred tasks from the stored events. Stop the server first: `docker compose stop server && docker compose run --rm server replay` |

**Backup:** `docker compose exec db pg_dump -U amc -Fc amc > amc.dump`. Restore into an empty database with `pg_restore`. Attached files are in the volume `files`: `docker compose cp server:/data ./amc-files`.
**Upgrade:** back up, then `make up` and `make tools`, then restart the collector. Migrations only go forward.
**Retention:** Settings in the web app. Defaults: events, tool calls, file changes and artifacts are kept until you set a limit, raw provider input 7 days, attached files that nothing uses 30 days. Sessions, tasks and usage totals stay.

## Collector

One per machine, running as you (not root). `amc-collector init` writes `collector.json` (mode 0600) and prints its path: `~/Library/Application Support/agent-mission-control/` on macOS, `~/.config/agent-mission-control/` on Linux.

```json
{
  "server_url": "http://localhost:7410",
  "capture": "standard",
  "include_paths": [],
  "exclude_paths": ["/Users/me/private"],
  "redact_patterns": ["INTERNAL-[0-9]+"],
  "providers": { "claude-code": { "enabled": true }, "mock": { "enabled": false } },
  "execution": { "enabled": false, "allowed_roots": [], "max_concurrent": 1 }
}
```

- `capture: metadata` sends no prompts, commands, outputs or patches.
- With `include_paths`, only sessions below these directories are sent. `exclude_paths` always wins.
- `import --hours 48` reads older sessions from the local logs once.
- While the server is away, events wait on disk (256 MB by default) and are sent later without duplicates.

`amc` starts the collector in the background, with its log in the state folder. Restart it after a change of this file: `amc stop`, then `amc`. To start it at login on macOS, save this as `~/Library/LaunchAgents/local.amc.collector.plist` with your path, then `launchctl load` it:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>local.amc.collector</string>
  <key>ProgramArguments</key><array><string>/PATH/bin/amc-collector</string><string>run</string></array>
  <key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
</dict></plist>
```

On Linux use a systemd user unit with `ExecStart=/PATH/bin/amc-collector run` and `Restart=on-failure`.

## Claude Code

Sessions are visible from their logs without any change. Hooks make them appear at once and add approvals:

```bash
./bin/amc integrate claude-code                                                    # only prints the hooks
./bin/amc integrate claude-code --settings-file ~/.claude/settings.json --write     # adds them, keeps a backup
./bin/amc integrate claude-code --settings-file ~/.claude/settings.json --remove
```

Your other hooks stay. Use a project's `.claude/settings.local.json` instead to observe one project only. New sessions read the hooks; running ones do not. The hooks contain the path of `amc`, so run the command again if you move it.

### Execution

Off by default. *Choose folder…* in the task dialog, or *Settings, Machines*, opens the folder window of the system on that machine. The choice there is the permission: it includes the folders inside, is remembered, and works at once. Choose a parent folder, such as `~/work`, to allow all projects in it together. The home folder itself and `/` are refused.

Without a window (Windows, or Linux without `zenity`), name the folder and restart the collector:

```bash
./bin/amc-collector allow /Users/me/work/project    # --off switches running tasks off
```

Both write `collector.json` on that machine:

```json
"execution": { "enabled": true, "allowed_roots": ["/Users/me/work"], "max_concurrent": 2 }
```

The server cannot change this by itself; it can only ask for the window. Runs use your Claude login; `ANTHROPIC_API_KEY` is not passed on. In mode *Ask*, every action that needs permission waits in Approvals. Bypass modes are not offered.

## Claude app and other MCP clients

The Claude app has no interface for observing chats. It can report its work through MCP. In the Claude app open Settings, Developer, Edit config:

```json
{ "mcpServers": { "mission-control": {
  "command": "/PATH/bin/amc", "args": ["mcp"],
  "env": { "AMC_SERVER_URL": "http://localhost:7410" } } } }
```

Without a login its tasks go to *Inbox*. To use another workspace, or with `AMC_LOGIN=on`, create a token for that workspace (Settings, Tokens, role MCP) and add it as `AMC_MCP_TOKEN`.

Restart the app and ask it to report its work to Mission Control. MCP clients can report and read tasks of that workspace only. They cannot start runs or answer approvals. Claude Code does not need this.

## Custom agents

```bash
amc emit --provider my-agent --type session.started --session run-1 --payload '{"title":"Nightly job"}'
amc emit --provider my-agent < events.jsonl
```

Types and payloads: [event-model.md](event-model.md).

## More machines

1. Put a TLS proxy in front of the server and set `AMC_PUBLIC_URL=https://...` and `AMC_LOGIN=on`. Tokens must not travel over plain HTTP.
2. Create one collector token for each machine and run `amc-collector init --server https://... --token -` there. A token binds to the first machine that uses it.

The collector connects out; the machines need no open port.

## Problems

| Sign | Check |
| --- | --- |
| Machine offline | `amc-collector status`, then its log |
| No sessions | `include_paths`, `exclude_paths`, provider enabled |
| `bad_host` | Open the address in `AMC_PUBLIC_URL` or add the host to `AMC_ALLOWED_HOSTS` |
| Run button is off | The reason is next to it: execution disabled, machine offline, or directory not allowed |
| Dead letters in Settings | Events that the server refused, with the reason. Retry after an upgrade |
