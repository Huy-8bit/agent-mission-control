# tafj-logs

Reads COMO files and TAFJ logs through the TAFJEE web console. It presses only the View and Close buttons and never changes a log level.

## Tools

- `list_como`: COMO files of service agents.
- `view_como`: one COMO file, or the lines that hold a text.
- `list_loggers`: the names of the TAFJ logs.
- `view_logger`: one TAFJ log, or the lines that hold a text.
- `runtime_errors`: the errors of the runtime log, grouped by cause.

## Settings

- **TAFJEE URL** (required): such as `https://host.example/TAFJEE`. Plain `http` only for this machine.
- **Console user** (required): the user for the console (HTTP Basic).
- **CA certificate (PEM)**: for a server with a self-signed certificate or one of a private authority.
- **Time limit (seconds)**: 5 to 600. Default 300, because a large log needs minutes.

## Secrets

- **Console password** (required): You enter it on the plugin page. It is kept on this machine, apart from the plugin, and is not shown again. The plugin hides it, and its usual encodings, in everything it answers or logs. It is sent only to the address above.

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: only the address that you enter, and only two of its pages. The console shows a log after a POST, so the plugin sends POST for View and Close, and refuses every other button
- Files: reads the CA certificate, when you choose one
- Other programs: none

## Limits

- It reads the HTML of the console, so another version of the console can need a change in the plugin.
- Passwords and tokens in the logs are hidden where their form is known. Other personal data is not hidden.
- One answer holds at most 40,000 characters. A longer one says that it was cut, and the next part can be read with `offset`. A log above 128 MB is refused.
