# Security

## Assets and threats

AMC stores prompts, commands, output excerpts and paths, and can start a coding agent. The main threats are: a web page or another local user driving the API; secrets ending up in the database; hostile text in agent output; a collector token used beyond its machine; command or path injection through task fields.

## Controls

| Area | Control |
| --- | --- |
| Network | Listens on `127.0.0.1` by default. `Host` and `Origin` are checked against `AMC_PUBLIC_URL`, against DNS rebinding and cross-site requests |
| No login on one machine | `AMC_LOGIN=off` (the Compose default) makes every local caller the admin. The server refuses to start this way with any address that is not a loopback name. A browser request is accepted only from the page itself (`Sec-Fetch-Site`, `Origin`, `Host`); pages of other sites and other local ports get 401 or 403 |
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
| Assistant | Runs without tools of its own; it gets only the tool server `amc mcp --assistant`. The collector, not the server, fixes the empty working folder, the most careful permission mode and the tools that need no question (reading only). Each change needs the approval of a person through the provider's permission hook. The server accepts its calls only from the machine that runs the conversation and only while it runs. It has no tool for approvals, settings, tokens or deleting. What it changes is in `audit_log` as *Assistant* |
| Credentials | AMC never reads provider credentials. Runs strip `ANTHROPIC_API_KEY` by default so that the subscription login is used |
| Audit | Every state-changing request writes `audit_log` |

Files, live messages and imported settings: [v2/security.md](v2/security.md).

## Limits

- With `AMC_LOGIN=off`, **any program and any user account on this machine** can read everything and start, approve or stop runs in the allowed directories. Set `AMC_LOGIN=on` in `.env` if you share the machine or run programs that you do not trust. Collectors still need their own token.
- Redaction is pattern based and will miss secrets with no recognizable form. Exclude sensitive directories with `exclude_paths`.
- The assistant reads titles, results and messages that other agents wrote. It is told to treat them as data, but a model can be misled: read the card before you approve.
- The database is not encrypted by AMC; use disk encryption.
- Any process running as the same OS user can read the collector's config and token.
- There is one level of human access (admin or viewer), not per-user accounts.
- An agent started by AMC has the same file access as the user, limited by the provider's permission system only.
