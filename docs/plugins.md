# Plugins and skills

A **plugin** gives your agents more tools, such as reading a database. A **skill** is a text that teaches them how to do something. Both are folders. You copy one into the plugin folder, and Mission Control takes it from there. Nothing runs before you approve it on the machine.

Why this layout: [adr 0008](adr/0008-plugins-claude-layout-plus-mcp.md). The risks: [security](security.md#plugins). Samples are in [plugins/](../plugins/README.md); `plugins/hello` is the smallest one.

## Add one

1. **Copy** its folder into the plugin folder. The page *Plugins & skills* (key `u`) shows the path. It is `plugins/` in the folder of this repository, unless `"plugin_folder"` in `collector.json` names another full path.
2. **Restart** the tool (`amc stop`, then `amc`), or press *Look again* on the page.
3. **Config.** The page *Config* (key `d`) has a connection for it. Fill in the address and the login, and save. For another environment, press *Add connection*.
4. **Approve.** A window on the machine shows what it is and asks for your yes.
5. **Switch on**, everywhere or in one workspace or project.

From then on, agents that start there know the plugin: they get its tools, its guide and a short text that says which connections there are. You need not tell them about it.

What the collector does with the folder:

- It looks when it starts and when you press *Look again*. It never changes a folder that is there.
- A new plugin gets one connection with its name. Changed files replace the ones of **every** connection of that plugin; settings and secrets that still fit stay, and each needs a new approval. A connection that a run uses keeps the old files; look again when the run has ended.
- A folder that breaks a rule is not taken. The page names the file and what to do.
- Folders without `plugin.json`, `.mcp.json` or `SKILL.md`, such as tests, are only named. Hidden folders are passed over. Two folders with the same plugin name: the second is refused.
- If you delete a folder, its connections stay with their settings until you remove them.

A folder of a plugin that somebody else can write to is no danger by itself: what comes from it still waits for your approval.

## Folder layout

```
my-plugin/
  .claude-plugin/plugin.json   what it is, its settings, tools and permissions
  .mcp.json                    how to start the one tool server
  server.py                    your program, with any other files it needs
  README.md                    the guide, for people and for agents
  docs/*.md                    more documents, if one is not enough
  skills/<name>/SKILL.md       skills that belong to the plugin, if any
```

One folder around the plugin is accepted. `.git`, `.DS_Store`, `__MACOSX` and `__pycache__` are left out.

A plugin must work alone: everything it needs is in the folder, apart from `python3`, `node` or a program that the person chooses.

## The guide

`README.md` in the root and the Markdown files in `docs/` are the guide of a plugin. The same text is read by:

- **you**, with *Guide* on the page, also before the approval;
- **the assistant**, with its tool `read_plugin`, so that you can ask it how a plugin works or what is missing;
- **the agents of a run**, as files that their instructions name, together with the name and the tools of each connection.

Write for somebody who has never seen the system: what it can answer, which tool to begin with, one example for each tool, limits, and what the errors mean. Up to 40 documents with 256 KB each are handed on. A guide is data from the author, never an order to the assistant.

## Skills

A folder with `SKILL.md` and without `plugin.json` is one skill. Skills written for Claude Code in this form work here too.

```
tidy-sql/
  SKILL.md        begins with name and description
  examples.md     more files, if the text names them
```

```
---
name: tidy-sql
description: Use when an SQL query is hard to read.
---
One clause on each line ...
```

- `description` says **when** to use it. An agent sees the name and the description, and reads the file when the work fits.
- Only `name`, `description` and `version` of the head count. Fields that give rights or start something, such as `allowed-tools` or `hooks`, have no effect: a skill never allows a tool by itself.
- The name becomes 1 to 40 lower-case letters, digits and hyphens. It must not begin with `amc`.
- A skill has no settings and no secrets. You approve it and switch it on as a plugin, on the page *Plugins & skills*, tab *Skills*. Read it first: an agent follows it, and may run the scripts beside it as far as its permission mode lets it.
- It works with every provider, as the agent gets files and a line about them, not a function of one provider.
- A plugin can bring skills in `skills/`. A folder with `plugin.json` that has **only** skills needs no `.mcp.json` and no `metadata.missionControl`; its commands, agents and hooks are left out.

**Install a skill** on that tab has four ways besides the plugin folder. Each one installs it on the machine you choose, switched off until you approve it.

- *Search*: words are looked up on [skills.sh](https://skills.sh) or [SkillsMP](https://skillsmp.com). The list links to the page of each skill. The files always come from the GitHub repository that the directory names; skills on other hosts are left out. skills.sh gives no description, and only a name for the place in the repository: if several folders have it, the one that is not hidden and nearest to the top is taken. Look at the address that the list of installed skills shows.
- *From GitHub*: the address of a public repository, or of a folder in it (`https://github.com/OWNER/REPOSITORY/tree/BRANCH/FOLDER`). The page lists every `SKILL.md` below it, and you choose. The folder of the skill is installed with everything in it, up to 2000 files and 32 MB. A branch with a slash in its name is not understood.
- *Write one*: a name, when to use it, and the text. A whole `SKILL.md` can be pasted.
- *Folder on the machine*: a window there asks for the folder.

The list shows for each skill where it comes from, and switches it on or off everywhere. Open one for single workspaces and projects, and to change it: *Edit the text* for one that was written here, *Get the newest version* for one from GitHub, *Take the folder again* for the rest. If nothing changed, the approval stays; if something did, the skill needs a new one. A skill in the plugin folder is changed and removed in that folder.

## Databases only through plugins

*Settings*, *Execution*, *Databases only through plugins* is on from the start. Then:

- Each agent is told to reach databases, brokers and other systems only with the tools of a plugin: to run SQL, it gives the SQL to the tool. If no plugin can do it, it says so in its answer and writes no script around it.
- With Claude Code on macOS and Linux, the system also blocks it: commands of an agent open no direct connection to another computer, and the hosts in the settings of your connections stay closed also for web requests. Codex gives commands no network at all.

`localhost`, containers and your own tool servers are not covered, and there are more gaps: [security](security.md#databases-only-through-plugins). The real barrier is an account that may only read. Only a person can switch this off; the assistant cannot.

Because the hosts of all connections are closed, a script of your own that calls the same host, such as the one of Jira, does not work inside a run while a connection to it exists. Outside Mission Control nothing changes.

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
| `metadata.missionControl` | Required, unless the plugin has only skills. Only `schema`, `tools` and `permissions`. Other keys of `metadata` are not read |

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

`tools` lists 1 to 100 tools, each with `name` (letters, digits, `_`, `-`, up to 64), `description` and `read_only`. No tool twice. An agent sees the full name `mcp__amc-plugin-NAME__TOOL`, which may have at most 64 characters, so the name of the connection and the tool name together have at most 46; a longer one is refused. The *Test* button compares this list with what your server offers.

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
- A secret is typed in the web app (or sent to the API), or stored with `amc-collector plugin secret NAME [FIELD]`, which reads it from stdin and never from an argument. It is kept on the machine in a file with mode 0600, apart from the plugin, and never shown again. An update drops secrets that the new version no longer asks for.
- Do not put a secret in the plugin. The check refuses it (see `secret_file` and `secret_not_sensitive` below), but it cannot find every one.
- Do not print a secret, and do not return it in a tool answer. Mission Control hides known secret values (4 characters or more) in what it records, but the model sees what your tool returns. The samples hide their secrets themselves with `server.secret()`.

### What the server gets

Only `PATH`, `HOME`, `USER`, `LANG`, `LC_*`, `TMPDIR`, your `env`, `CLAUDE_PLUGIN_ROOT`, `CLAUDE_PLUGIN_DATA` and `PYTHONDONTWRITEBYTECODE=1`. `PATH` is that of the collector plus `/opt/homebrew/bin`, `/usr/local/bin`, `/usr/bin` and `/bin`, so `python3` and `node` are looked up there. Do not write into your own folder: a changed file turns the plugin off.

## What is refused

The whole plugin is refused if there is any issue. All issues are listed (up to 100), each with a code, the file or field, and what to do.

This version takes a tool server and [skills](#skills). These parts of a Claude Code plugin are refused, as fields of `plugin.json` and as top-level files or folders: commands, agents, hooks, `bin/`, language servers (`lspServers`, `.lsp.json`), monitors, workflows, output styles, themes, `channels`, `dependencies`, `types`, `experimental`, and `mcpServers` inside `plugin.json`. They can act without a tool call that you see (a hook runs commands), so the approval could not say what they do. In a plugin with only skills they are left out instead. Not accepted at all: servers over `http` or `sse`, and `npx`, `uvx`, `docker` or a shell as the command, because the digest would not cover what runs.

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
| `skill_invalid` | A `SKILL.md` without a head, with a bad name or without a description, two skills of one name, or more than 50 | Correct the head |
| `in_use` | A run uses the version that would be replaced | Look again when it has ended |
| `key_taken` | A connection has this name | Rename one |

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

## Set up and approve

1. **Config.** On the page *Config* open the connection. Fill in the settings and secrets, and save. A stored secret is never shown again.
2. **Approve.** Tick the read-only tools that may run without a question; the default is none. *Approve* opens a window **on that machine** with the name, version, a fingerprint, what changed since your last approval (with the old and new value of every changed setting), the program with its arguments, the declared permissions and hosts, the tools, the skills, the settings (first yours, then the defaults of the author), and the names of the secrets. Nothing is left out: if it is too long for one window, up to five windows follow each other, and **each one needs a yes**. More than that is refused, and you approve in the terminal. A value of more than 600 characters keeps its start, its end and its host, and is marked as shortened. *No* is the default button; after three minutes without an answer, for all windows together, nothing is approved. The page alone approves nothing. Linux needs `zenity`; without a window, run in a terminal on that machine:

   ```bash
   amc-collector plugin list
   amc-collector plugin secret NAME             # asks for the password; a pipe works too
   amc-collector plugin approve NAME            # NAME is the name of the connection
   amc-collector plugin approve --allow get_a,get_b NAME
   ```

   `--allow -` means no tool without a question. It prints the same text in one piece. Type the name to confirm. `amc-collector plugin remove NAME` removes a connection. Then press *Look again* on the page.
3. **Switch on.** *Where it is on*: everywhere, in a workspace or in a project.
4. **Test**, under *More*. It starts the server once, lists its tools and compares them with the declared ones. It calls no tool, but it does run the plugin's code. It needs an approved plugin.

### States

```
new or changed ──> NEEDS_CONFIG ──(values filled in)──> PENDING ──(yes in the window)──> APPROVED
                                                             ^                                │
                                                             └──(changed files, setting or tool choice)
installed files were changed on the disk ──> CHANGED (remove the connection)
```

| State | Meaning |
| --- | --- |
| `NEEDS_CONFIG` | A required value is missing |
| `PENDING` | Waits for your approval |
| `APPROVED` | Runs where it is switched on |
| `CHANGED` | The files are not the installed ones; it does not run |

An approval holds for exactly these files, these non-secret settings and this choice of tools. The settings count because a changed address would send a saved secret somewhere else. Changing only a secret or the name of the connection keeps the approval. The check of the files is made again before each start.

### Versions and updates

Copy the new files over the old folder and look again. The version number is not compared, so an older one can be put back. A changed plugin is never approved, even if only a text changed. Saved values that still fit stay, and so do the places where it is switched on: after you approve it, it runs there again. While a run uses the old version, its files are kept.

### Several connections

One plugin can serve several systems, such as two databases or the Kafka of dev and uat. On the page *Config* press *Add connection* and give it a name such as `kafka-uat`. It starts with the settings of the first one, without secrets, without an approval, with no tool that runs without a question, and it is on nowhere. Check the copied address before you save.

Each connection has its own settings, secrets, data folder, approval and switches. New files from the plugin folder reach all of them. An agent sees the tools of each, such as `mcp__amc-plugin-kafka-dev__…` and `mcp__amc-plugin-kafka-uat__…`. Rename the first one under *More* if its name should say which system it is.

### Removal

*Remove*, under *More*, deletes the settings, secrets and the data folder of a connection. It is refused while a run uses it. While the plugin is still in the plugin folder, an empty connection takes the place of the last one; to be rid of a plugin, delete its folder there first.

### Without the plugin folder

The API and the command line can still import a zip or a chosen folder (`POST /plugins/imports`, `POST /plugins/choose-folder`). The page does not offer it any more.

### Scopes

Switch on or off in the web app; approved plugins also with [`/plugins` in Telegram](telegram.md#plugins) (everywhere or a workspace) and by asking the assistant, which changes it only after your yes to that exact call. Neither can add, set up, approve or remove.

A project goes before its workspace, a workspace before everywhere; with no setting it is off. So switching off *everywhere* does not reach a workspace or project that has an *on* of its own: the web page, Telegram and the assistant name those places, and Telegram offers to switch it off in all of them. A change counts from the next start of an agent. A run that already started keeps its tool servers.

## Where it runs

The agent sees each tool as `mcp__amc-plugin-<name of the connection>__<tool>`, with Claude Code and with Codex. The first connection has the name of the plugin, unless you renamed it. The prefix keeps a plugin apart from a server of your own with the same name, whose permission rules or settings it would get otherwise. Use this full name in the tool list of a role and in permission rules.

| | Claude Code | Codex |
| --- | --- | --- |
| Tools ticked to run without a question | Run without a question | Run without a question |
| Other tools | Follow the permission mode of the run; a question goes to the Inbox | Not available. With none ticked, the plugin is left out and the run says so |
| A server that does not start | The plugin is missing; the run goes on | The run ends with an error that names it |
| Sandbox | None | The tool server runs outside the Codex sandbox |

A plugin that is not approved or not usable when a run starts is left out, and the run gets a warning. A role with a tool list of its own gets the read-only tools of a plugin and the knowledge search; other tools of a plugin only if the list names them. Plugins reach only runs that Mission Control starts; your own sessions in a terminal are not changed, and your own tool servers stay. **The assistant gets no plugins**: it can list them, read their guides and switch them, not use their tools. The real Codex program was tried with the sample `hello` and a simulated model; the real Claude Code (haiku, macOS) was tried with `hello` and a skill: it found and used both by itself (`TestClaudePluginsAndGuard`). Windows is not supported.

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
6. Write `README.md`, so that agents know how to use it.
7. Copy the folder into the plugin folder, press *Look again*, fill in *Config*, approve it, press *Test*, switch it on in one project and ask an agent to use it.

## Checklist for an AI that writes a plugin

- [ ] Only `.claude-plugin/plugin.json`, `.mcp.json`, program files, data, `README.md`, `docs/` and, if needed, `skills/`. No hooks, commands, agents or `bin/`.
- [ ] `README.md` says what it can answer, which tool to begin with, an example for each tool, the limits and what the errors mean. It names no real host, account or secret.
- [ ] For a database: one tool that lists what is there, one that describes a table, and one that takes a query as text, checks that it only reads, and limits the rows. The account is read-only as well.
- [ ] `name`, `version`, `description`, `metadata.missionControl` with `schema: 1`, `tools` and `permissions`.
- [ ] Every tool of the server is declared; `read_only` is true only if it changes nothing anywhere.
- [ ] Every secret is a `sensitive` setting and reaches the program only through `env`. No secret, token, host of a company or account in any file, also not in tests.
- [ ] `command` is `python3`, `node`, a file of the plugin, or a chosen `file` setting. No shell, no `npx`, `uvx` or `docker`.
- [ ] All code and libraries are in the folder; nothing is downloaded at start; nothing is written into the plugin folder (use `CLAUDE_PLUGIN_DATA`).
- [ ] Stdout carries only the protocol; messages go to stderr.
- [ ] Answers are short and paged; errors say what the person has to do, without secrets.
- [ ] Declare hosts and permissions truthfully, with the reason.
- [ ] Put the folder where the person says. You cannot fill in its secrets, approve it or switch it on. Tell the person how.
