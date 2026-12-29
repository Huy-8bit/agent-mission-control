# Security

## Assets and threats

AMC stores prompts, commands, output excerpts and paths, can start a coding agent, and runs [plugins](#plugins), which are programs of other people. The main threats are: a web page or another local user driving the API; secrets ending up in the database; hostile text in agent output; a collector token used beyond its machine; command or path injection through task fields.

## Controls

| Area | Control |
| --- | --- |
| Network | Listens on `127.0.0.1` by default. `Host` and `Origin` are checked against `AMC_PUBLIC_URL`, against DNS rebinding and cross-site requests |
| No login on one machine | `AMC_LOGIN=off` (the Compose default) makes every local caller the admin. The server refuses to start this way with any address that is not a loopback name. A browser request is accepted only from the page itself (`Sec-Fetch-Site`, `Origin`, `Host`); pages of other sites and other local ports get 401 or 403. Permission modes, approvals, new tokens and login codes need `Sec-Fetch-Site: same-origin` or an admin token; see Limits |
| Browser login | With `AMC_LOGIN=on`: one-time link from `amc-server login-link` (5 minutes, single use) or an admin token, exchanged for an HttpOnly, SameSite=Strict cookie. No default password |
| Tokens | 256-bit random, only the SHA-256 is stored. Roles: `admin`, `viewer`, `collector` (bound to one machine), `mcp` (bound to one workspace) |
| Collector | May write events only for its own machine and sessions it owns. Config file mode 0600, socket mode 0600 |
| Workspace isolation | `mcp` tokens can read and write only their workspace; other IDs are refused as not existing |
| Stopping the collector | Refused while tasks run, unless a person uses `amc stop --force`. A task cannot use `amc stop` on the collector that runs it |
| Execution | Off by default. Enabled only in the collector's local file with `allowed_roots`. The server cannot turn it on or widen it. It can ask the collector to open the folder window of the system; only a person who chooses there widens it. The text of that window is fixed in the collector, one window at a time, closed after three minutes |
| Looking into a folder | *Look for documents* works only inside `allowed_roots`. The collector returns names and counts, plus name, description and model from the header of the project's agent files. It opens no document, follows no link and skips hidden folders |
| Factory settings | Only the role `admin` changes them. Effort, agent names and extra folders of a run are checked again by the collector; a knowledge folder outside `allowed_roots` makes it refuse the run |
| Command injection | Provider processes start from an argument array, never a shell. The prompt goes through stdin. Permission modes come from an allow-list that excludes bypass |
| Path traversal | Working directories are cleaned, symlinks resolved, and checked against `allowed_roots` on the machine |
| Approvals | Answered through the provider's own permission hook. No answer means the provider's native behaviour. AMC never adds an allow rule on its own |
| Redaction | In the collector, before anything is written to the spool: key patterns, private key blocks, bearer tokens, URL credentials, `NAME=value` for secret-like names, user patterns |
| Capture level | `metadata` (no content), `standard` (redacted, truncated; default). File contents read by the agent are not captured |
| Model reasoning | Thinking blocks are dropped in the adapter and never stored |
| Untrusted text | Rendered as text; no HTML or Markdown execution. AMC never acts on instructions found in events |
| Git | Only read commands, with `core.fsmonitor` and hooks disabled, because a repository's config is untrusted |
| Assistant | Runs without tools of its own; it gets only the tool server `amc mcp --assistant`. The collector, not the server, fixes the empty working folder, the most careful permission mode and the tools that need no question (reading only). Each change needs the approval of a person through the provider's permission hook. The server accepts its calls only from the machine that runs the conversation and only while it runs. It has no tool for approvals, tokens, secrets, allowed folders or adding plugins. For tasks, workflows, roles and settings the server checks the yes itself: it is to exactly these arguments, from the last 10 minutes, and used once. For workflows, roles and settings that is one transaction with the change, with a check that nobody changed the thing meanwhile. For tasks on a machine with capture `metadata`, where nobody stores the arguments, the yes is proven for the tool only. Arguments that look like a secret are refused. What it changes is in `audit_log` as *Assistant* |
| Credentials | AMC never reads provider credentials. Runs strip `ANTHROPIC_API_KEY` by default so that the subscription login is used. Codex runs strip `OPENAI_*` and `CODEX_*` variables, except the two that belong to the installation; `keep_api_key_env` keeps the key variables |
| Codex sandbox | Managed runs use `read-only` or `workspace-write`, approvals `never`, network off, and the person's rules are ignored (`--ignore-rules`), because an allow rule lets a command leave the sandbox. `.git`, `.codex`, `.agents` and `.aws` in the folder are read-only |
| Codex administrator settings | Settings in `/etc/codex` or the macOS managed profile that touch approvals or the sandbox make the run refuse. After each turn the settings in the log are compared; a weakened run fails |
| Permission mode of a running task | Changed by an admin in the web app or in Telegram, or by the admin token of the API. The assistant only with a yes of a person to exactly this call, which the server checks itself (tool, task, mode, not used before, resolved in the last 10 minutes). MCP tokens and collector tokens cannot change it, and no agent can raise its own mode. Only modes that the provider offers; no bypass mode. A change never approves a request that waits; a conversation with the assistant keeps its mode |
| Power actions (sleep, shutdown, restart) | Only a person asks: the web app, Telegram in a linked chat, the assistant after a yes to that exact call, or an admin token. Agents of tasks and `amc mcp` get no such tool. Two steps: the confirmation names the machine and the running tasks (a run that is active when the request arrives and was not shown there makes the server refuse, `power_runs_changed`; one that ended meanwhile does not), then a 30 second countdown with cancel. One request is open per machine. The machine gets the command at most once, and only while the countdown runs. At the end of the countdown it asks the server again (`begin`), also before sleep, which says yes only in a short window around the time. Its own clock must agree too. A request that is late, or whose answer was lost, expires and does nothing. A restart of the server or of the collector ends only REQUESTED and COUNTDOWN requests (they expire). A RUNNING one becomes UNKNOWN after 2 minutes without a result; a late result still corrects it. No run is started on a machine with an open request or for 60 seconds after a shutdown or restart. The owner can switch it off in the local `collector.json` (`"power": {"disabled": true}`); the server cannot. No sudo, no system setting changed. Every request, cancel and result is in `audit_log` (*machine.power*, *machine.power_cancel*, *machine.power_result*) with who, through which way and which runs |
| Setup file | Export holds no tokens, Telegram setup, sign-in data, sessions or retention days. Text that looks like a secret is hidden and named in the export result. Import checks every item with the same rules as the app's own saves; an unknown item or choice is refused. Nothing is written unless the digest of the preview the person saw still matches. Only admins export or import |
| Secrets in knowledge | Left out by file name (in any folder segment, accents ignored), by content (key patterns, private key blocks, `NAME=value` for secret-like names, the user's own patterns), hidden folders, links, types that are not text or documents, and the instruction files of the providers. Each one is listed with its reason and the pattern, never the value. The same guard applies to export, upload, reading and tidy |
| Knowledge zip import | Refused as a whole: absolute, `..`, backslash, drive or NUL paths; symlinks and other non-file entries; duplicate or case-colliding names; encrypted entries; a manifest whose hashes do not match; unknown format or newer version; zip bombs (declared and really read size, ratio, files that share bytes, a list of files that is too large). There is no limit of size; the free space of the disk is checked instead |
| Knowledge on a machine | Every read, write and undo is inside `allowed_roots`, checked after links are resolved. A write names the hash it expects; an apply that finds another hash stops. Each apply keeps the old text and a journal before the first change, and a failure rolls the whole change back. The collector checks everything again on apply and trusts neither the server nor the zip |
| AI tidy | The AI gets only the texts shown in *Show what would be sent*, through the Claude login of that machine. The run is isolated: no built-in tool, no skill, no tool server, no instruction files. The collector enforces it, and only a provider that declares it runs. The answer is read by a program, must put each line of text in exactly one place, and changes no file by itself |
| Yes of a person | Apply of an import, apply of a tidy and undo need an admin. Apply of a tidy and of an import need the digest of the preview or proposal the person saw; a change since then is refused and a new preview is needed. The assistant's `add_knowledge` changes files only after the person approved that exact call |
| Audit | Every state-changing request writes `audit_log` |

Files, live messages and imported settings: [v2/security.md](v2/security.md).

## Plugins

A plugin is a program that somebody else wrote. After you approve it, it runs on your machine with your rights: it can read and change your files and use the network. **The permissions and hosts that it declares are information, not a sandbox.** Approve only code whose author you trust, and read it if you can. How they work: [plugins.md](plugins.md).

| Threat | Control |
| --- | --- |
| A plugin that runs without your knowledge | New and updated plugins are never approved. The approval is a window on the machine (or a terminal there) that the collector builds from its own files; it leaves no changed or set value, host or tool without a question out, and takes a yes in each window if there are several; *No* is the default, three minutes. No route of the server approves by itself. What appears in the plugin folder is only installed, never approved, as any program of yours can write there. Assistant and Telegram have no way to configure or approve. They switch a plugin only after a yes of a person that counts once (a second press in Telegram, an approval of that exact call for the assistant) |
| A change after approval | The approval holds for the digest of all files, the non-secret settings and the tools without a question. It is checked again at each start |
| A changed address that sends a saved secret elsewhere | A change of a non-secret setting takes the approval away |
| Zip tricks | Refused: paths that leave the folder, links and special files, duplicate or case-colliding names, encryption, bombs, sizes (32 MB, 100 MB unpacked, 2000 files) |
| Hidden behaviour | Hooks, commands, agents and `bin/` are refused (in a plugin with only skills: left out), and so are shells, `npx`, `uvx`, `docker` and HTTP servers as the command. With a program that the person chooses (`file` setting), that program and its arguments are not checked, and the digest does not cover the program |
| Secrets | Files with mode 0600 on the machine, apart from the plugin; only in the environment of the tool server, never in arguments, the database, answers or the audit log (names only). They pass through the memory of the server on the way to the machine. Known values are hidden in recorded events; a plugin can still return its secret to the model |
| Files of the plugin store | A Claude Code run gets rules that refuse its file tools there. Shell commands are not covered for certain, and Codex gets no such rule |
| A skill that orders something bad | It is text that an agent follows. It needs your approval, and a change of any file of it needs a new one. Fields that allow tools or run commands have no effect. The permission mode of the run counts as before. Read it before you approve |
| Installing a skill from the internet | Only when an administrator asks for it in the app. A search sends its words to `skills.sh` or `skillsmp.com` and gives only names and addresses. The files come from `api.github.com` and `raw.githubusercontent.com`, all from one commit, at most 2000 files and 32 MB. The server uses no other host, follows no redirect to one and sends no login. It runs nothing; the machine checks the skill as any zip. A place in a directory says nothing about safety: read the skill before you approve it |
| A guide that gives orders | The assistant is told that a guide is data. An agent of a run gets a guide only from an approved plugin |
| A plugin named like a server of your own | In a run its tool server is called `amc-plugin-<name>`, so no permission rule or setting of yours for a server of that name counts for it |
| `read_only` | The author's claim. It only decides which tools may be ticked to run without a question; *Test* compares names, not behaviour |

A secret file, the approval list and the socket of the collector belong to your user. So **an agent with a shell that runs as the same user can read the secret files, edit the list of approvals, run the terminal approval or perhaps click the window.** The window is a barrier against a web page or an API call, not against that agent. During its own run such an agent can also start `amc plugin-run` itself, with the execution ID and the plugin ID of the run that it sees in its tool configuration or in the list of processes, and speak to the tool server directly. So it can call **every** tool of a plugin that is on for this run, also those that you did not tick, **without the question** and without a record of the tool call; only the shell command is recorded. This does not reach a plugin that is not approved or not on for the run. If a tool must never run without your yes, do not switch its plugin on for agents that have a shell, or give the account behind it read rights only. A real barrier is another OS user for the agents.

### Databases only through plugins

This setting (*Settings*, *Execution*) is on from the start. Agents get the rule in their instructions. That alone is a request, not a barrier. What enforces it:

| Provider | What is blocked |
| --- | --- |
| Claude Code on macOS and Linux | Commands run in the sandbox of Claude Code with rules for the network only. Measured on macOS with 2.1.358: a direct TCP connection to another computer is refused by the system; web requests, `git` and package downloads work through its proxy; the hosts in the settings of your connections are refused there, too, and for the web tool. If the sandbox cannot start, the run ends with an error. Linux needs `bubblewrap` and `socat` (not tried) |
| Codex | Commands have no network at all |
| Claude Code on Windows | Nothing. Agents are only told |

What it does **not** cover:

- **This computer.** `localhost` stays open for the tests of projects. A tunnel or a database on this machine can be reached.
- **Containers.** `docker`, `podman` and `kubectl` commands that name a host of a connection are refused by a rule on the text of the command; a host hidden in a file is not seen.
- **Your own tool servers** in the settings of the provider. They run outside the sandbox.
- **A deliberate way around.** The proxy lets a program that speaks its protocol reach a host that is in no connection. An agent that has the password of an unknown database and means to get there can do it.
- **Files.** The sandbox does not limit reading, so a password in a file that you can read can be read.
- Your own `excludedCommands` in the settings of Claude Code run outside the sandbox.

So the barrier that counts is the account behind the connection: give it read rights only, and keep other passwords off the machine. Only a person can switch the setting off: a plain local call gets 403, and the assistant has no field for it.

### With `AMC_LOGIN=off`

Every program on the machine can read the list of plugins with their non-secret settings. A program that sends `Sec-Fetch-Site: same-origin`, which any program can, can also:

- add a plugin (it stays off), look at the plugin folder again or open the folder window,
- switch *Databases only through plugins* off,
- read the guides of the plugins,
- overwrite or remove a secret (the approval stays, so a tool may then use another account),
- rename or delete a plugin,
- switch an **already approved** plugin on or off, or start its test,
- change settings, which takes the approval away, and ask for an approval, which opens the window.

It cannot answer that window through the API. Advice: set `AMC_LOGIN=on`, and run agents and programs that you do not trust as a separate OS user.

## Kept, and for how long

| Where | What | How long |
| --- | --- | --- |
| Database, sources | The list of sources of a workspace or project (path, note, title, group) | Until removed |
| Database, checks | The last look of a machine at each source | 30 days |
| Database, uploads and exports | The zip of an upload or export, in `AMC_DATA_DIR/knowledge` | A day; then the row and the file are deleted |
| Database, tidies | The proposal, and the texts and new files of a run while it is needed | The texts are deleted when the run ends or the proposal is applied or discarded. An unused proposal is discarded after a day. Database backups made meanwhile keep the texts |
| Database, changes and profile origins | The record of each applied change, and which item of a setup file came from which ID | Kept |
| Machine, backups | The old text of each changed file and the journal, in the state folder of the collector, `knowledge/<change-id>/` | The last 50 changes or those younger than 90 days, whichever keeps more. Nothing caps the total within 90 days |
| Nowhere | Tokens, Telegram state, sign-in data and sessions. The setup file itself is not stored; only the items it made are | Not stored |

## Limits

- Plugins with `AMC_LOGIN=off`: see [Plugins](#with-amc_loginoff).
- *Databases only through plugins* has gaps: see [above](#databases-only-through-plugins).
- With `AMC_LOGIN=off`, these need the header `Sec-Fetch-Site: same-origin`, which browsers send, or an admin token; a plain call from an agent's shell gets 403: a change of the permission mode of a task (also through its settings after it has run, a message or a resume), a decision about an approval, a new token, a new login code, and a change of the default permission mode of a workspace. This is no real barrier: a program that runs as the same user can send the header itself, or use `amc-server token create` if it can reach the server's program or container. Still open to a plain local call: creating a task or a workspace with a freer mode, changing `allowed_tools` of a task, and the other admin routes. Set `AMC_LOGIN=on` if you need a real barrier.
- Permission modes: a collector with capture `metadata` stores no input of approvals, so the assistant cannot change a mode, a workflow, a role or the settings there; change them on their page instead.
- With `AMC_LOGIN=off`, **any program and any user account on this machine** can read everything and start, approve or stop runs in the allowed directories. Set `AMC_LOGIN=on` in `.env` if you share the machine or run programs that you do not trust. Collectors still need their own token.
- Power actions with `AMC_LOGIN=off`: the same limit as above applies. The browser sends `Sec-Fetch-Site` only on localhost or over HTTPS; over plain HTTP from a LAN address the power buttons get 403 and do nothing. A program of the same user that sends `Sec-Fetch-Site: same-origin` can ask for a shutdown or sleep, and it could run the same system command itself anyway. What is new is the reach: a request can go to any machine that the server knows, not only to this one. The countdown, the banner and the Telegram notice are the safety net: a person can cancel for 30 seconds. `AMC_LOGIN=on` is the real barrier for the API. The local switch (`power.disabled`) is per machine.
- Redaction is pattern based and will miss secrets with no recognizable form. Exclude sensitive directories with `exclude_paths`.
- The assistant reads titles, results and messages that other agents wrote. It is told to treat them as data, but a model can be misled: read the card before you approve.
- Knowledge and setup files: secrets are found by pattern. A password made of plain words inside a sentence is missed, and harmless text that looks like a secret is hidden. PDFs and images are not searched for secrets; they are marked *Not searched for secrets*. In Word, Excel and PowerPoint files the text is searched, also deleted text of tracked changes, hidden sheets, comments, headers, footers, notes and links; pictures and embedded files are not, and such a file is marked. A file whose search could not be finished is refused.
- Knowledge: an edit by another program in the short moment between the hash check and the rename can be lost. A failed apply can leave a change open when a file was edited meanwhile; the page says which file.
- With `AMC_LOGIN=off`, starting and applying a tidy need the same-origin header of a browser, as the other admin actions. Import, export, upload and undo follow the rule of projects, so a program on this machine can call them.
- The texts of a tidy are sent to Claude through the login of that machine. Read *Show what would be sent* before you send.
- The database is not encrypted by AMC; use disk encryption.
- Any process running as the same OS user can read the collector's config and token.
- There is one level of human access (admin or viewer), not per-user accounts.
- An agent started by AMC has the same file access as the user, limited by the provider's permission system only.
- Codex: the administrator check of settings is a detection after each turn, not a prevention. Tool servers of the person and of plugins run outside the Codex sandbox.
