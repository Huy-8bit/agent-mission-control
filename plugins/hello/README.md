# hello

A minimal template: one setting, one optional secret, two tools. Copy the folder to start a plugin of your own, and change `name` in `plugin.json`. The rules are in `docs/plugins.md` of Agent Mission Control.

## Tools

- `say_hello`: greets a name.
- `secret_status`: tells whether the sample secret is set, never its value.

## Settings

- **Greeting**: the word before the name. Default `Hello`.

## Secrets

- **Sample secret**: optional. You enter it on the plugin page. It is kept on this machine, apart from the plugin, and is not shown again. The plugin hides it, and its usual encodings, in everything it answers or logs. It only shows how a secret is declared and used; do not enter a real one.

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: none
- Files: none
- Other programs: none

## Limits

- Needs Python 3.10 or newer as `python3`. No package is needed.
- `mcp_stdio.py` is a small MCP server for the standard library. Keep it, and put your tools into `server.py`.
