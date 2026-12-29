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
| `AMC_DATA_DIR` | none; Compose sets `/data`, the volume `files` | Folder for attached files, knowledge uploads, knowledge zips and AI proposals. Without it, files cannot be attached, and knowledge import, export and tidy are refused. Setup files need no folder |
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
**Upgrade:** `amc self-update` backs up the database to `backups/update-*.dump` (three are kept), builds, starts the new version on a copy of the data, then replaces the server and the collector. If the trial fails, nothing changes. Installing needs a person, in Telegram or in Settings, System health (see [telegram](telegram.md#self-update)). By hand: back up, then `make up` and `make tools`, then restart the collector. Migrations only go forward; 0010 (knowledge) and 0011 (setup origins) run when the server starts.
**Retention:** Settings in the web app. Defaults: events, tool calls, file changes and artifacts are kept until you set a limit, raw provider input 7 days, attached files that nothing uses 30 days. Knowledge uploads and export zips: a day. AI tidy proposals that nobody uses: a day. Sessions, tasks and usage totals stay.
**Knowledge zips** in `AMC_DATA_DIR` are removed a day after they were finished, so they need no backup. Large Office files are unpacked in `AMC_DATA_DIR/tmp` (the collector uses `tmp` in its state folder), not in the temporary folder of the system. It is emptied at each start.

## Collector

One per machine, running as you (not root). `amc-collector init` writes `collector.json` (mode 0600) and prints its path: `~/Library/Application Support/agent-mission-control/` on macOS, `~/.config/agent-mission-control/` on Linux.

```json
{
  "server_url": "http://localhost:7410",
  "capture": "standard",
  "include_paths": [],
  "exclude_paths": ["/Users/me/private"],
  "redact_patterns": ["INTERNAL-[0-9]+"],
  "providers": { "claude-code": { "enabled": true }, "codex": { "enabled": true }, "mock": { "enabled": false } },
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

### Backups of changed files

Before an upload, an import or an AI tidy changes files on this machine, the collector keeps the old text of each file and a journal in `state/knowledge/<change-id>/`, under the folder of `collector.json`. *Undo* in the web app restores from there. The last 50 changes and those younger than 90 days are kept; they take as much space as the files that were replaced. Undo is the way back; do not delete that folder by hand while a change may still be undone.

### Power actions

Sleep, restart and shut down work on macOS only. Other systems show *not supported*. Nothing needs sudo, and AMC never changes system settings.

- Sleep runs `pmset sleepnow` and needs no permission.
- Shut down and restart run `osascript` with System Events. macOS asks once for *Automation > System Events* for the program that started the collector. That is usually the terminal app from which you ran `amc`. This is not verified for every way of starting it. Until it is allowed, the action fails with: "macOS did not allow it." Allow it in System Settings > Privacy & Security > Automation, then try again.
- To switch the actions off on one machine, set `"power": {"disabled": true}` in its `collector.json`, then restart the collector (`amc stop`, then `amc`). The collector reads it at start; the server cannot change it.
- The server, the web app and the collector must all be updated together. The power buttons need a local browser or HTTPS: with `AMC_LOGIN=off`, a LAN address over plain HTTP gets 403 (see [security](security.md)). Migration `0009_power_requests.sql` runs when the server starts.

### Try it for real

Tests never sleep, shut down or restart a machine; they use a fake. These steps are for the person, on the Mac, in this order. Save all work first, and make sure no task you need runs there.

1. **Start and cancel.** On the machine's page choose *Sleep*, confirm, then press *Cancel* within 30 seconds. Expect *Cancelled, nothing was done*, and the machine stays awake.
2. **Sleep and wake by hand.** Choose *Sleep*, confirm, and wake the machine yourself (key or lid). Expect *The system accepted it*. The collector is offline while it sleeps and connects again after you wake it. Running tasks may have paused or failed.
3. **Shut down, answer the question, cancel.** Choose *Shut down*, confirm. Within the countdown macOS may ask for the Automation permission: answer *OK*. Then press *Cancel* in time. Expect *Cancelled, nothing was done*.
4. **Then really shut down or restart.** Only when you are ready: choose *Restart* or *Shut down*, confirm, let the countdown end. Expect *The system accepted it*, the machine goes down, and its collector goes offline. Start the machine yourself. After a restart you may need to sign in and run `amc`. If Mission Control runs on this machine, the web app and the bot stop too.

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

## Plugins

To apply the version with plugins, update the server and the collector together: `amc self-update`, or back up the database, `make up`, `make tools`, then `amc stop` and `amc`. The server runs the migrations when it starts, among them `0013_plugins.sql` and `0014_knowledge_large.sql`; they only go forward. An older collector answers that it does not know plugins, and the page says to update it.

On the machine of the collector:

- Plugins and skills are taken from the plugin folder: `plugins/` in this repository, or the full path in `"plugin_folder"` of `collector.json`. It is read when the collector starts and with *Look again*.
- What was taken is stored under `plugins/` in the state folder of the collector, secrets in `plugins/secrets/` (mode 0600). Back that folder up as you would other secrets.
- The sample plugins need `python3` 3.10 or newer on the `PATH` of the collector (or in `/opt/homebrew/bin`, `/usr/local/bin`).
- Approval needs a window (macOS, or Linux with `zenity`); else `amc-collector plugin approve NAME` in a terminal.
- Importing a zip over the API needs `AMC_DATA_DIR` on the server.
- Claude Code on Linux needs `bubblewrap` and `socat` for *Databases only through plugins*; without them a run ends with an error. Install them, or switch that setting off under *Settings*, *Execution*.

How to use them: [plugins.md](plugins.md).

## Codex

Nothing to install. The collector finds `codex` on `PATH`, in `~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, in ChatGPT.app, or in the VS Code extension (its newest version). Runs use the login that Codex already has. Execution is on or off with the same folder permission as Claude Code (see above); the modes are *Read only* and *Edit in the folder*.

The settings are in `providers.codex` of `collector.json`. All keys are optional:

```json
"providers": { "codex": { "enabled": true, "codex_path": "/usr/local/bin/codex", "config_dir": "/Users/me/.codex",
  "watch_logs": true, "backfill_hours": 24, "keep_api_key_env": false } }
```

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `true`; a missing entry means enabled | `false` switches the provider off |
| `codex_path` | search (above) | Absolute path of the program. Used instead of the search |
| `config_dir` | `$CODEX_HOME`, else `~/.codex` | Absolute. The session logs are read from `sessions` in it |
| `watch_logs` | `true` | `false`: no session logs. Managed runs still work |
| `backfill_hours` | `24` | How far back the session logs are read |
| `keep_api_key_env` | `false` | Keeps `OPENAI_API_KEY`, `CODEX_API_KEY`, `OPENAI_BASE_URL`, `OPENAI_ORGANIZATION` and `OPENAI_PROJECT` in the environment of runs. By default they are removed, like the other `OPENAI_*` and `CODEX_*` variables |

To switch Codex off, set `"codex": { "enabled": false }`, then restart the collector: `amc stop`, then `amc`. After an update of the source, run `amc start --build`.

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
| Plugin test says that `python3` was not found, or needs 3.10 | Install a newer Python where the collector looks (see [Plugins](#plugins)) |
| Knowledge import, export or tidy refused | Set `AMC_DATA_DIR` for the server (see above), then restart it |
