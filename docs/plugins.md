# Plugins

A plugin gives your agents more tools. It is a folder, or a zip of it, in the layout of a Claude Code plugin with exactly one MCP server on stdin and stdout. Somebody writes it (a person or an AI), you import it, and it runs only after you approve it on the machine. Why this layout: [adr 0008](adr/0008-plugins-claude-layout-plus-mcp.md). The risks: [security](security.md#plugins).

Samples are in [plugins/](../plugins/README.md). `plugins/hello` is the smallest one.

## Folder layout

```
my-plugin/
  .claude-plugin/plugin.json   what it is, its settings, tools and permissions
  .mcp.json                    how to start the one tool server
  server.py                    your program, with any other files it needs
```

One folder around the plugin is accepted, as many programs pack it that way. `.git`, `.DS_Store`, `__MACOSX` and `__pycache__` are left out, and the import lists them.

A plugin must work alone: everything it needs is in the folder, apart from `python3`, `node` or a program that the person chooses.

## plugin.json

An example that passes the check:

<!-- example: .claude-plugin/plugin.json -->
```json
{
  "name": "weather",
  "version": "1.0.0",
  "description": "Reads the weather of a city from one server.",
  "author": { "name": "Your name" },
  "license": "MIT",
  "network": { "hosts": ["api.example.com"] },
  "userConfig": {
    "base_url": {
      "type": "string",
      "title": "Address of the service",
      "description": "Such as https://api.example.com.",
      "required": true
    },
    "days": {
      "type": "number",
      "title": "Days",
      "description": "How many days a forecast covers.",
      "default": 3,
      "min": 1,
      "max": 7
    },
    "api_token": {
      "type": "string",
      "title": "API token",
      "description": "A token that may only read.",
      "required": true,
      "sensitive": true
    }
  },
  "metadata": {
    "missionControl": {
      "schema": 1,
      "tools": [
        { "name": "forecast", "description": "Shows the forecast of one city.", "read_only": true }
      ],
      "permissions": {
        "files": "none",
        "commands": false,
        "reason": "Sends GET requests to the address in the settings."
      }
    }
  }
}
```

| Field | Rule |
| --- | --- |
| `name` | Required. 1 to 40 lower-case letters, digits and hyphens, beginning with a letter or digit. Names that begin with `amc`, and `knowledge` and `mission-control`, belong to Mission Control and are refused, also as a tool server name |
| `version` | Required. Up to 64 letters, digits, `.`, `+`, `-`, beginning with a letter or digit, such as `1.0.0` |
| `description` | Required. Up to 2000 bytes; line breaks are allowed |
| `displayName`, `license` | Optional, one line of up to 200 bytes |
| `author` | Optional object with `name` |
| `homepage` | Optional `http://` or `https://` address |
| `network.hosts` | Optional. If `network` is there, `hosts` is a list of up to 100 host names, without `https://` or a path: `api.example.com`, `*.example.com`, a name with `:port`, or `*` when the person chooses the host. An empty list says that it reaches none. Without `network`, the person reads that you do not say |
| `userConfig` | Optional object, up to 50 settings |
| `metadata.missionControl` | Required. Only `schema`, `tools` and `permissions`. Other keys of `metadata` are not read |

No text may hold control or invisible characters. A name that is twice in one object, or JSON nested more than 32 deep, is refused. Fields of Claude Code that only inform (`$schema`, `repository`, `keywords`, `icon` and the like) are accepted without a word; other unknown fields are left out and listed.

### Settings (`userConfig`)

Each key is the name of a setting: letters, digits and `_`, not beginning with a digit, up to 64.

| Key | Rule |
| --- | --- |
| `type` | Required: `string`, `number`, `boolean`, `directory` or `file` |
| `title`, `description` | Required |
| `required` | `true` or `false`. A plugin with a required setting without a value cannot be approved |
| `default` | Must fit the type. Not allowed for a sensitive setting |
| `options` | 1 to 100 texts (each up to 64 bytes) to choose from; only a `string` that is not sensitive |
| `min`, `max` | Only for `number` |
| `sensitive` | `true` makes it a secret; the type must be `string` |
| `multiple` | Lists are not supported: `true` is refused |

Any other key is refused. A value has at most 4000 bytes, without line breaks; `file` and `directory` take a full path. A `string` setting without `options` whose name says it is a secret (`password`, `token`, `api_key`, `secret`, `credentials`, `mat_khau` and the like, also at the end of a longer name such as `dbPassword`) must be sensitive.

### Tools and `read_only`

`tools` lists 1 to 100 tools, each with `name` (letters, digits, `_`, `-`, up to 64), `description` and `read_only`. No tool twice. An agent sees the full name `mcp__amc-plugin-NAME__TOOL`, which may have at most 64 characters, so the plugin name and the tool name together have at most 46; a longer one is refused at import and when you rename. The *Test* button compares this list with what your server offers.

`read_only` is your word. Nobody checks it. It has one effect: only a read-only tool can be ticked to run without a question. Declare `false` for every tool that changes something, also a file on the machine.

### Permissions

```
"permissions": { "files": "none" | "read" | "write", "commands": true | false, "reason": "..." }
```

`files` and `commands` are required. `reason` is required when `files` is `read` or `write`, or `commands` is `true`.

**Permissions and hosts are information for the person, not a sandbox.** Nothing stops a plugin from doing more than it declares. It runs with the rights of the user of the machine.

## .mcp.json

<!-- example: .mcp.json -->
```json
{
  "mcpServers": {
    "weather": {
      "command": "python3",
      "args": ["${CLAUDE_PLUGIN_ROOT}/server.py"],
      "env": {
        "WEATHER_URL": "${user_config.base_url}",
        "WEATHER_DAYS": "${user_config.days}",
        "WEATHER_TOKEN": "${user_config.api_token}"
      }
    }
  }
}
```

There is exactly one server. It may have `type` (only `stdio`), `command`, `args` (up to 50) and `env` (up to 100). `url` and any other key are refused. The name of the server in this file is not the name the agent sees; see [Where it runs](#where-it-runs).

`command` is one of:

1. `python3` or `node`. The first argument that is not an option must be a file of the plugin, written `${CLAUDE_PLUGIN_ROOT}/server.py`. Before it only these options are allowed: `python3`: `-u -B -E -s -S -I -O -OO`; `node`: `--no-warnings --no-deprecation --enable-source-maps`.
2. A file of the plugin, `${CLAUDE_PLUGIN_ROOT}/bin-name`, with the execute bit (`chmod +x`). Do not put it in a top folder called `bin`; that folder is refused.
3. `${user_config.NAME}` of a setting with type `file`, `required: true` and no default: a program that the person chooses, such as the `python` of a virtual environment with a database driver. The person is told that it runs a program outside the plugin, which can change without a new question. A shell or a program that starts or fetches others is refused as its value.

Every file named with `${CLAUDE_PLUGIN_ROOT}/...` must exist.

**Variables.** A name has letters, digits and `_`. The value is a text. You cannot set `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `TMPDIR`, `LANG`, `LC_*`, `CLAUDE_*`, `AMC_*`, `LD_*`, `DYLD_*`, `NODE_OPTIONS`, the start-up variables of Python, Bash, Perl, Ruby and Java, and `ENV` or `IFS`. `PYTHONPATH` and `NODE_PATH` may only be one folder of the plugin. A variable whose name says it is a secret must take its value from a sensitive setting.

### Placeholders

| Placeholder | Becomes |
| --- | --- |
| `${CLAUDE_PLUGIN_ROOT}` | The folder of the installed files. Read-only |
| `${CLAUDE_PLUGIN_DATA}` | A folder of this plugin that it may write. It is also the working directory |
| `${user_config.NAME}` | The value of the setting, or its default, or an empty text. A boolean is `true` or `false` |

No other `${...}` form is accepted, also not `${VAR:-x}`. A value is put in once and is not read again for placeholders.

### Secrets

- A sensitive setting may appear only in `env`, never in `command` or `args`: every program on the machine can read arguments.
- A secret is typed in the web app (or sent to the API), kept on the machine in a file with mode 0600, apart from the plugin, and never shown again. An update drops secrets that the new version no longer asks for.
- Do not put a secret in the plugin. The check refuses it (see `secret_file` and `secret_not_sensitive` below), but it cannot find every one.
- Do not print a secret, and do not return it in a tool answer. Mission Control hides known secret values (4 characters or more) in what it records, but the model sees what your tool returns. The samples hide their secrets themselves with `server.secret()`.

### What the server gets

Only `PATH`, `HOME`, `USER`, `LANG`, `LC_*`, `TMPDIR`, your `env`, `CLAUDE_PLUGIN_ROOT`, `CLAUDE_PLUGIN_DATA` and `PYTHONDONTWRITEBYTECODE=1`. `PATH` is that of the collector plus `/opt/homebrew/bin`, `/usr/local/bin`, `/usr/bin` and `/bin`, so `python3` and `node` are looked up there. Do not write into your own folder: a changed file turns the plugin off.

## What is refused

The whole import is refused if there is any issue. All issues are listed (up to 100), each with a code, the file or field, and what to do.

This version takes only a tool server. These parts of a Claude Code plugin are refused, as fields of `plugin.json` and as top-level files or folders: skills (also `SKILL.md`), commands, agents, hooks, `bin/`, language servers (`lspServers`, `.lsp.json`), monitors, workflows, output styles, themes, `channels`, `dependencies`, `types`, `experimental`, and `mcpServers` inside `plugin.json`. They can act without a tool call that you see (a hook runs commands, a skill can allow tools by itself), so the approval could not say what they do. Not accepted at all: servers over `http` or `sse`, and `npx`, `uvx`, `docker` or a shell as the command, because the digest would not cover what runs.

| Code | Cause | Fix |
| --- | --- | --- |
| `not_a_zip` | Not a readable zip, a very large archive format (ZIP64), an unusual compression, or a damaged entry | Pack the folder again as a normal zip |
| `too_large` | Zip over 32 MB, or over 100 MB unpacked | Leave out what it does not need |
| `too_many_files` | More than 2000 files (or 4000 entries with folders) | Choose the folder of one plugin, not a bigger one |
| `zip_bomb` | An entry unpacks to far more than its size in the zip (over 200 times, above 1 MB), or more than the zip says | Leave the file out |
| `encrypted` | A zip with a password | Pack without one |
| `unsafe_path` | A path that leaves the folder, is absolute, has `\` or `:`, or is not a plain name on every system | Rename the file, or point inside the plugin |
| `link` | A symbolic link or a special file, or the chosen folder is a link | Put the real file into the plugin |
| `duplicate_name` | The same name twice, or names that differ only in case, or a file and a folder of one name | Keep one |
| `secret_file` | A file or folder name that says it holds a secret (`.env...`, `*.env`, `*.key`, `*.p12`, `id_rsa`, `.ssh`, `.aws`, `credentials.json`, `token.txt` and the like), or a private key inside a file | Remove it and ask for the value with a sensitive setting; rename if it holds none |
| `manifest_missing` | No `.claude-plugin/plugin.json` | Add it, or choose the folder that holds it |
| `manifest_invalid` | Bad JSON, or a wrong or missing `name`, `version`, `description`, `author`, `network`, `metadata.missionControl` or `permissions` | Follow the rules above; the message names the field |
| `field_invalid` | A setting is declared wrongly; on saving, a value that does not fit, or a wrong tool server name | Correct the setting or the value |
| `tool_invalid` | No tool, a bad or double name, a full name of more than 64 characters, or an allowed tool that is not `read_only` | Declare the tools correctly |
| `server_invalid` | `.mcp.json` is missing or wrong, a named file is missing or not executable, a reserved variable, an unknown placeholder | Follow the rules of `.mcp.json` |
| `command_not_allowed` | A command that is not one of the three forms, an option before the file, or a chosen program that starts other programs | Use `python3`, `node`, a file of the plugin, or a chosen `file` setting |
| `secret_in_args` | A sensitive setting in `command` or `args` | Pass it in `env` |
| `secret_not_sensitive` | A secret by its name, but not from a sensitive setting | Add `"sensitive": true`, or ask for it with one |
| `unknown_config_key` | `${user_config.X}` or a saved value for a setting that is not declared | Declare it in `userConfig` |
| `unsupported_component` | A part from the list above | Remove it, or rename a folder that only happens to have that name |

## Limits

| What | Limit |
| --- | --- |
| Zip | 32 MB |
| Unpacked | 100 MB |
| Files | 2000 |
| Settings, tools, arguments | 50, 100, 50 |
| Plugins on one machine | 200 |
| Test of a server | 30 seconds |
| Secret | 64 KB |

## Make a zip

```bash
cd plugins
zip -r ../hello.zip hello -x '*/__pycache__/*' '*/.DS_Store'
```

A program that keeps the execute bit is needed only if `command` is a file of the plugin. You can also import the folder itself, without a zip.

## Install and approve

1. **Add.** *Plugins* in the web app (key `u`), *Add plugin*, pick the machine. Upload a zip, or *Choose a folder on the machine*, which opens the folder window there. Importing from a zip needs `AMC_DATA_DIR` on the server.
2. **Set up.** Fill in the settings and secrets, and save. Tick the read-only tools that may run without a question; the default is none.
3. **Approve.** *Approve* opens a window **on that machine** with the name, version, a fingerprint, what changed since your last approval (with the old and new value of every changed setting), the program with its arguments, the declared permissions and hosts, the tools, the settings (first yours, then the defaults of the author), and the names of the secrets. Nothing is left out: if it is too long for one window, up to five windows follow each other, and **each one needs a yes**. More than that is refused, and you approve in the terminal. A value of more than 600 characters keeps its start, its end and its host, and is marked as shortened. *No* is the default button; after three minutes without an answer, for all windows together, nothing is approved. The page alone approves nothing. Linux needs `zenity`; without a window, run in a terminal on that machine:

   ```bash
   amc-collector plugin list
   amc-collector plugin approve NAME            # NAME is the tool server name
   amc-collector plugin approve --allow get_a,get_b NAME
   ```

   `--allow -` means no tool without a question. It prints the same text in one piece. Type the name to confirm. `amc-collector plugin remove NAME` removes a plugin. Then press *Check again* on the page.
4. **Switch on.** *Where it is on*: everywhere, in a workspace or in a project.
5. **Test.** *Test* starts the server once, lists its tools and compares them with the declared ones. It calls no tool, but it does run the plugin's code. It needs an approved plugin.

### States

```
import or update ──> NEEDS_CONFIG ──(values filled in)──> PENDING ──(yes in the window)──> APPROVED
                                                             ^                                │
                                                             └──(update, changed setting or tool choice)
files on disk differ from the installed ones ──> CHANGED (import it again)
```

| State | Meaning |
| --- | --- |
| `NEEDS_CONFIG` | A required value is missing |
| `PENDING` | Waits for your approval |
| `APPROVED` | Runs where it is switched on |
| `CHANGED` | The files are not the installed ones; it does not run |

An approval holds for exactly these files, these non-secret settings and this choice of tools. The settings count because a changed address would send a saved secret somewhere else. Changing only a secret or the tool server name keeps the approval. The check of the files is made again before each start.

### Versions and updates

*Update* imports a new version over the installed one. The `name` must be the same, otherwise it is refused; the version number is not compared, so an older one can be installed. The update is never approved, even if the files are the same. Saved values that still fit stay, and so do the places where it is switched on: after you approve it, it runs there again. While a run uses the old version, its files are kept.

To have two copies with other settings (two databases), rename the tool server name of the first one (*Maintain*), then add the plugin again.

*Remove* deletes the files, settings, secrets and the data folder. It is refused while a run uses the plugin.

### Scopes

Switch on or off in the web app; approved plugins also with [`/plugins` in Telegram](telegram.md#plugins) (everywhere or a workspace) and by asking the assistant, which changes it only after your yes to that exact call. Neither can import, set up, approve or remove.

A project goes before its workspace, a workspace before everywhere; with no setting it is off. So switching off *everywhere* does not reach a workspace or project that has an *on* of its own: the web page, Telegram and the assistant name those places, and Telegram offers to switch it off in all of them. A change counts from the next start of an agent. A run that already started keeps its tool servers.

## Where it runs

The agent sees each tool as `mcp__amc-plugin-<tool server name>__<tool>`, with Claude Code and with Codex. The tool server name is the plugin name, unless you renamed it. The prefix keeps a plugin apart from a server of your own with the same name, whose permission rules or settings it would get otherwise. Use this full name in the tool list of a role and in permission rules.

| | Claude Code | Codex |
| --- | --- | --- |
| Tools ticked to run without a question | Run without a question | Run without a question |
| Other tools | Follow the permission mode of the run; a question goes to the Inbox | Not available. With none ticked, the plugin is left out and the run says so |
| A server that does not start | The plugin is missing; the run goes on | The run ends with an error that names it |
| Sandbox | None | The tool server runs outside the Codex sandbox |

A plugin that is not approved or not usable when a run starts is left out, and the run gets a warning. A role with a tool list of its own gets the tools of a plugin only if the list names them; the knowledge search it always gets. Plugins reach only runs that Mission Control starts; your own sessions in a terminal are not changed, and your own tool servers stay. **The assistant gets no plugins**: it can list and switch them, not use their tools. The real Codex program was tried with the sample `hello` and a simulated model; real runs with Claude Code and a plugin have not been tried yet. Windows is not supported.

Because a plugin is also a normal Claude Code plugin folder, Claude Code itself should be able to load it; this was not tested.

## Tutorial: from hello to your own

1. Copy the folder: `cp -R plugins/hello my-plugin`.
2. In `.claude-plugin/plugin.json` change `name`, `description` and `userConfig`, and list your tools under `metadata.missionControl.tools`.
3. In `.mcp.json` rename the server and set the variables that your program reads.
4. In `server.py` replace the two tools. `mcp_stdio.py` (copy it unchanged) speaks MCP, checks arguments, hides secrets and limits answers:

   ```python
   @server.tool("add", "Adds two numbers.",
                {"a": {"type": "number"}, "b": {"type": "number"}}, required=("a", "b"))
   def add(a: float, b: float) -> str:
       return str(a + b)
   ```

   Pass `read_only=False` for a tool that changes something. Read a setting with `setting("NAME", "default")` and a secret with `server.secret("NAME", "Title")`. The samples need Python 3.10 or newer; you may use any library that is in the folder, or another language through `node` or your own executable.
5. Try it by hand, in the plugin folder:

   ```bash
   printf '%s\n' \
     '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"me","version":"1"}}}' \
     '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
     '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"say_hello","arguments":{"name":"Ana"}}}' \
   | HELLO_GREETING=Hi PYTHONDONTWRITEBYTECODE=1 python3 server.py
   ```

   The answer to call 2 holds `Hi, Ana!`. The tests of the samples (`plugins/tests`) start a plugin the same way with fake services; copy them for your own. Never test against a real system that you must not change.
6. Make a zip or keep the folder, import it, approve it, press *Test*, switch it on in one project and ask an agent to use it.

## Checklist for an AI that writes a plugin

- [ ] Only `.claude-plugin/plugin.json`, `.mcp.json`, program files and data. No skills, hooks, commands, agents or `bin/`.
- [ ] `name`, `version`, `description`, `metadata.missionControl` with `schema: 1`, `tools` and `permissions`.
- [ ] Every tool of the server is declared; `read_only` is true only if it changes nothing anywhere.
- [ ] Every secret is a `sensitive` setting and reaches the program only through `env`. No secret, token, host of a company or account in any file, also not in tests.
- [ ] `command` is `python3`, `node`, a file of the plugin, or a chosen `file` setting. No shell, no `npx`, `uvx` or `docker`.
- [ ] All code and libraries are in the folder; nothing is downloaded at start; nothing is written into the plugin folder (use `CLAUDE_PLUGIN_DATA`).
- [ ] Stdout carries only the protocol; messages go to stderr.
- [ ] Answers are short and paged; errors say what the person has to do, without secrets.
- [ ] Declare hosts and permissions truthfully, with the reason.
- [ ] You cannot install, approve or switch on the plugin. Tell the person how.
