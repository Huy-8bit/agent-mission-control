# Known limitations

**Documents and setup files**
- Secrets are found by pattern only. A password or key of letters only (in a sentence, a table or as `API_KEY=abcdefghijkl`) can be missed, as can `pass: 123456`; harmless text that looks like a secret is hidden.
- PDFs and images are not searched for secrets; they are marked as not searched. In Office files all text is searched, also deleted text of tracked changes, hidden sheets, comments, headers, footers, notes, styles, attributes, data connections and what pivot tables keep; a file with pictures, embedded parts or packed data (base64) is marked. A search that cannot be finished refuses the file.
- Word, Excel and PowerPoint files reach the AI as text only, without pictures and layout.
- AI tidy works only with Claude Code. Codex cannot tidy, because its shell cannot be removed.
- AI tidy sees text files only; INDEX.md does not list PDF or Office files. Each line of text must still exist after the change, so a proposal that cuts a code block or uses a document twice is refused as a whole.
- The texts of a tidy stay in the database while it runs, and a database backup made then keeps them.
- One tidy runs at a time on a machine. It does not load the person's own Claude Code settings, so a login or proxy that exists only in that settings file does not work for it (not tested).
- Uploads, imports and exports have no limit of size. What limits them is the disk: 1 GB always stays free, else the work is refused before it begins or stops without a trace. An upload needs its size about twice on the server for a short time; a replaced file is kept once more on the machine for the undo.
- One knowledge zip holds at most 1,000,000 entries, and folders at most 40 deep; deeper ones are listed as left out. The manifest names up to 1,000,000 left-out files (256 MB); of more it has only the number.
- An entry of a zip that is packed more than 200:1 refuses the whole zip, also a harmless one such as a text of one repeated line.
- One unsafe name in a zip (`a:b.md`, `aux.md`, `draft~1.md`) refuses the whole zip. In a dropped or chosen folder only that file is left out, with the reason. A path that leads out of the folder refuses the whole upload in both cases.
- A check of a source looks at up to 20,000 entries. Documents over 4 MB are searched for secrets in the background. Until that is done, and for files that cannot be searched, the source and its folder say so; the server looks again after about five minutes. Packing, reading and search check each file that they give out.
- A file that changes or is deleted while an export is packed is left out of it, with the reason. The export needs free space for the largest packed file once more on the machine.
- Search and tables of contents do not look inside PDF files and images. A new or changed file is found after it is indexed, and one that holds a secret or could not be checked is not shown.
- AI tidy takes documents of up to 1 MB each, 900 KB of text in one go.
- Large uploads and exports are searched for secrets one after the other, at about 40 to 400 MB each second. A document that cannot be searched for secrets to its end is left out. Writing on macOS takes about 8 ms for each file, because each one is forced to the disk.
- The copies for the undo have no total limit within 90 days.
- Between the hash check and the rename of a change, an edit by another program can be lost. A failed apply can leave a change open when a file was edited meanwhile; the page names the file.
- Setup import: any change between preview and import, also an unrelated one, including a new allowed folder, gives *changed* and a new preview. The import locks the setup tables while it runs; other saves wait.
- Setup file: folder paths and machine names are in it. Links are resolved only by the collector. A permission mode that no provider here knows is shown, not refused.
- Setup import: with *Replace mine*, leaving a folder out also removes the folder that the project has here. An import can move repositories from *Not sorted yet* into a workspace.
- Some text from the server is still English, such as the line of a left-out secret and errors of the operating system.

**Provider**
- Claude app chats cannot be observed; only what the app reports through MCP is visible.
- Token usage, titles and history come from Claude Code's session log. Its format is internal and can change; hooks do not depend on it.
- The limits of the plan (session, week, reset) are read by the collector every five minutes with Claude Code's own `/usage`. They need a subscription login and version 2.1.273 or later; otherwise they are shown as unknown, with the reason. The tokens next to them are an estimate from the logs of one machine and do not say what is left.
- Parent of a sub-agent: known only after the call that started it returns.
- A permission mode changes a running agent only in Claude Code managed runs and their sub-agents. Claude Code names the manual mode `default`; AMC shows it as manual. A change that the provider does not confirm within 20 seconds is shown as not known, and may still take effect later. A waiting request is taken back by a change, not answered.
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
- Codex: a managed run cannot ask. A command that needs approval is refused by the sandbox, and there is no answer to give.
- Codex: a permission mode change counts from the next run, not for the running agent.
- Codex: no messages to a running agent, no pause, no cost, no Git worktree of its own, and no definitions of its sub-agents. Codex starts its sub-agents itself; they are seen from its log.
- Codex: its session log is an internal format, seen in versions 0.177 to 0.180 only. Old logs give messages and usage, but no commands. No end of a session is recorded.
- Codex: a stopped or failed managed run reports no usage.
- Codex: a person's own tool servers act outside the sandbox, also in read-only mode. The sandbox does not stop them.
- Codex: a turn that a person continues with `codex exec resume` on a thread that Mission Control started is not reported.
- Codex: its usage is the total of the thread. Sub-agents are counted from the log, separately.
- Codex: Linux, Windows and older versions were not tested.
- The assistant needs the collector and a provider with an approval hook. At most two conversations run at a time on a machine, beside the tasks. It knows only what Mission Control stored.

**System**
- Power actions (sleep, shutdown, restart) work on macOS only. Nothing else is tried.
- Mission Control cannot wake a machine or switch it on again. After sleep or shutdown somebody must do that at the machine; after a restart it may need a sign-in and the collector started.
- A system command that gives no clear answer is shown as unknown, not failed.
- An update of Mission Control and a power action on one machine exclude each other.
- No screen lock. macOS has no supported command for it any more; the alternatives need Accessibility permission or private interfaces.
- Sleep pauses running tasks, and they can fail. Shutdown and restart interrupt them. An app with unsaved work can stop a shutdown; AMC never forces it.
- The yes of the assistant to a power action counts for one minute, and the countdown is 30 seconds. Automated tests use a fake system command, so the real actions need the steps in [setup](setup.md).
- Stages of a workflow share one folder, without a Git worktree, also when they run side by side. Let only one of them edit files.
- Workers of a main agent share its folder. They are told to keep to separate files, but nothing enforces it.
- While workers still run after the main agent ended its turn, a new message to it waits until the run is over. The run waits for them without an end of its own (Claude Code would drop them after ten minutes); a worker that hangs holds it until a person stops it or the time limit of the task is reached.
- The assistant can file, start, stop and change tasks, workspaces and projects, but not yet merge tasks, set what a task waits for, send a stage back, archive a workspace or delete a file. A person does that in the web app.
- One server process; a second one refuses to start. No high availability.
- People share the roles admin and viewer. There are no personal accounts and no rights per workspace for people.
- Files that people attach are not scanned for malware, and are not redacted.
- Redaction finds known patterns only. The database is not encrypted by the application.
- Retention removes events for good. A replay then needs `--allow-partial` and rebuilds only what is left.
- A run on a machine that was silent for 15 minutes is shown as interrupted, although it may still run there. A later report corrects it.
- Windows: the collector compiles, but was never run there.
- Not connected: Gemini CLI, OpenCode, Cursor, Aider.

**Plugins**
- Declared permissions and hosts are not enforced. A plugin runs with your rights.
- Only one MCP server on stdio, and skills. Hooks, commands, agents and `bin/` are refused.
- *Databases only through plugins* does not cover this computer, containers, your own tool servers or a deliberate way around. On Windows it is only an instruction. See [security](security.md#databases-only-through-plugins). While it is on, the sandbox of Claude Code also stops some harmless things: `open` and AppleScript on macOS, and scripts of yours that call a host of a connection.
- A change in the plugin folder is seen at the start of the collector or with *Look again*, not at once.
- Skills are installed only from public repositories on GitHub, not from private ones or other hosts, and nobody looks for new versions by itself. GitHub answers 60 questions an hour without a login; an install needs two, or none after a look at the same repository.
- The search uses the open search of skills.sh, which its documentation does not describe and which can change, and that of SkillsMP, which allows 50 searches a day. Installs and stars are the numbers of the directory, not a check of the skill.
- Zip up to 32 MB, 100 MB unpacked, 2000 files.
- Plugins reach runs that Mission Control starts, not the assistant and not your own sessions. Codex gets only the tools that run without a question, and a plugin server that does not start ends a Codex run.
- Switching off counts from the next start; a running tool server lives until its run ends.
- The window for the approval needs macOS or Linux with `zenity`; a terminal works without it. Windows is not supported.
- A program that the person chooses to run a plugin can change without a new approval.
- Tried with real Claude Code on macOS only with the sample `hello` and one skill. Of the sample plugins, `oracle-reader` (one `SELECT 1`), `amazonmq-reader` (`list_queues`) and `kafka-reader` (`list_topics`) were tried against real systems, one call each; their other tools and the other samples were not. No run of Codex with a real model has been tried.
