# Known limitations

**Provider**
- Claude app chats cannot be observed; only what the app reports through MCP is visible.
- Token usage, titles and history come from Claude Code's session log. Its format is internal and can change; hooks do not depend on it.
- The limits of the plan (session, week, reset) are read by the collector every five minutes with Claude Code's own `/usage`. They need a subscription login and version 2.1.273 or later; otherwise they are shown as unknown, with the reason. The tokens next to them are an estimate from the logs of one machine and do not say what is left.
- Parent of a sub-agent: known only after the call that started it returns.
- Files changed by shell commands appear only in the Git diff of a managed run.
- A denied tool call has no end event, so it can stay *unknown*.
- There is no pause, because the provider has none.
- Cloud sessions of Claude Code are not visible.
- Knowledge and rules are instructions to the agent, not a guarantee that it reads or follows them. They are fixed when a conversation begins.
- That a main agent splits the work, has it checked and picks a fitting role is an instruction too. The recorded agents show what really happened.
- The model of an agent that a project defines itself is not known to Mission Control. The planned crew shows none for it, unless one model is set for all sub-agents. A model that a task chooses for its role does not reach it as a sub-agent, only in a workflow stage that it runs.
- A task that chooses models for single roles sends no model for all sub-agents. The project's sub-agent model then reaches only the roles of Mission Control, not the project's own agents or a worker without a role.
- *Does not edit files* takes the editing tools away. A shell command can still change files if the permission mode or the person allows it.
- A message reaches a working agent at its next step, not at once, and only in runs that Mission Control started. A sub-agent gets it only if the main agent passes it on.
- Mission Control cannot write to a session that is open in a terminal or in the desktop app.
- Of Word, Excel and PowerPoint files the agent gets the text only, without pictures and layout. A scanned PDF is given as it is.
- The assistant needs the collector and a provider with an approval hook. At most two conversations run at a time on a machine, beside the tasks. It knows only what Mission Control stored.

**System**
- Stages of a workflow share one folder, without a Git worktree, also when they run side by side. Let only one of them edit files.
- Workers of a main agent share its folder. They are told to keep to separate files, but nothing enforces it.
- While workers still run after the main agent ended its turn, a new message to it waits until the run is over.
- One server process; a second one refuses to start. No high availability.
- People share the roles admin and viewer. There are no personal accounts and no rights per workspace for people.
- Files that people attach are not scanned for malware, and are not redacted.
- Redaction finds known patterns only. The database is not encrypted by the application.
- Retention removes events for good. A replay then needs `--allow-partial` and rebuilds only what is left.
- A run on a machine that was silent for 15 minutes is shown as interrupted, although it may still run there. A later report corrects it.
- Windows: the collector compiles, but was never run there.
- Not connected: Codex, Gemini CLI, OpenCode, Cursor, Aider.
