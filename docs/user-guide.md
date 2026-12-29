# User guide

## Where to look

| Question | Page |
| --- | --- |
| What waits for me, what runs, what is finished? | **Today** |
| What is there to do, and what was done? | **Tasks** |
| What do the main agent and the workers of a task do now? | The task, tab **Progress** |
| Who does the work, and on which model? | **Agents and models** in the sidebar, and the team of each task |
| Where are the documents that agents read? | **Documents** in the sidebar (`k`) |
| How do I move the setup or the documents to another machine? | **Export and import** under Settings (`g m`) |
| What happens in detail, over all tasks? | **Monitoring** at the bottom of the sidebar: agents, and activity, sessions, timeline, changes, statistics and raw events under *More* |

**Today** has a box at the top, *What should be done?*, for admins: *Hand over* opens the task dialog with your words filled in. Below it are the counters and three lists: *Needs you*, *Running* and *Just done* (last 7 days). Running cards show the supervisor and the workers. A task is in one of them only. A machine is mentioned only while something is wrong with it. Sessions whose agent has answered and that nobody has to decide about are folded into one line.

**The inbox** opens from *Needs you* on Today, or with `g i`. It collects requests for permission, questions, results to review, failures, blocked work, files and messages that did not arrive, and machines that are away. Answer there, open the task, or put the item aside. A request for permission can only be answered. An item goes away by itself when its reason is gone. Old notifications are a view of their own.

## The words for a state

| You see | Colour | It covers |
| --- | --- | --- |
| Needs you | yellow | An open item in the inbox: a permission, a question, a result to approve, work that is blocked and needs a decision |
| Running | blue | Queued, planning, running, waiting for an agent, trying again |
| Error | red | Failed, interrupted |
| Done | green | Completed |
| Not started, Aside, Cancelled, Unclear | grey | Drafts and tasks that can start or wait for another task; put aside by you; cancelled; nobody knows |

The exact state, how it is known and the reason are in the tooltip, which the keyboard reaches too. The state of a run is on the tab *Runs* of a task.

What the numbers count:

- *Needs you* is the same number in the sidebar, on Today, the inbox and the task list: tasks and requests with an open item, once per task. Machines and finished work are not in it.
- An *error* is a step that failed. A step that somebody or a rule refused is counted apart. The number at an agent is that agent alone; the number of a session is all its agents, and the session page shows both.
- The shares on the statistics page count completed, failed and interrupted tasks. Tasks whose end nobody knows are left out, and the page says how many.

**Tasks** has four lists, *Needs you*, *Running*, *Just done* and *All*, as a list or as a board. *More* holds the filters, the other lists (guessed from sessions, unclear, archived and so on) and the other views (tree, dependencies, workflow, timeline). Work that Mission Control only guessed from a session is in a list of its own there. *This is real work* moves it to the others; *Archive* puts it away and deletes nothing.

Tasks come from four places: *created* here, *discovered* in the provider's task list, *mcp* reported by an app, *inferred* from a session. The tooltip of a state says where it comes from:

| Basis | It means |
| --- | --- |
| Reported | The provider or the agent said so |
| Measured | Mission Control saw it, such as a process exit |
| Inferred | Concluded from other events. May be wrong |
| User | A person decided it |

Commands, full paths, IDs and raw errors are hidden at first; a click shows them. **Repositories** lists the folders in use; *Show all* adds temporary and unused ones.

A run that ends does not complete the task. It waits for you: read the result and the changes, then approve it. For a routine task, turn on *Complete automatically when the provider reports success*. Progress is shown only if there is evidence: checked criteria, finished child tasks, or an explicit report. If a session belongs to your task, merge its guessed task into yours.

## Creating a task

Write a title and what the agent should do, then *Create and run*. The machine, the folder and the most careful permission mode are chosen already if there is only one machine that can run tasks. Under *Who does it* you choose *Supervisor + workers* or *One agent*; a preview shows the team that will do the work. *Adjust models* changes the model of the supervisor and of each worker for this task only. The presets are *Recommended* (the default), *Economy* (one tier lower) and *Best quality* (the strongest everywhere). *Choose folder…* opens the folder window of the system; you allow a folder once. You can add files, choose which knowledge the agent hears about, and choose a workflow. A task with open dependencies waits and starts by itself.

**Supervisor and workers.** A task without a workflow is done by a supervisor (the main agent). It splits the work into parts, gives each part to a worker, which work at the same time, and has the result checked by another worker. Only one short question, such as a single line that ends with `?`, goes to one agent. You can choose either way yourself, also in Telegram (**Đổi người làm**). The task page shows the supervisor and each worker in *Progress*. A provider without sub-agents always works with one agent. With Codex, Mission Control sends no sub-agent definitions or models; Codex starts its own sub-agents, and they appear from its log.

Each worker has the model of its role, unless the task or the project chooses one model for all workers. The supervisor uses the strongest model unless a choice says otherwise. Workers that are not offered as sub-agents (see *Agents and models*) are not in the team.

From a conversation with the assistant, *Make a task from this* fills the form with the words and the files. Check it before you start.

## Files

Paste a screenshot, drop files on the box, or use the paper clip. Pictures, PDF, Word, Excel, PowerPoint, source code and other text up to 25 MB each. *Uploaded* means that Mission Control has the file. *Given* means that the running agent got it, and says how: as a picture, as a document, as text, or as a file that it can open. Files that nothing uses are removed after 30 days (Settings).

## Writing to a task or an agent

The line at the box says what will happen before you send:

| Line | Meaning |
| --- | --- |
| Goes to the running agent | It gets the message at its next step. Its work goes on |
| Goes through the main agent | You chose a sub-agent. Only the main agent can take messages, so it is asked to pass this on |
| Waits for the end of the run | This provider takes no message while it works |
| Starts a new run | Nobody works on it now. The same conversation goes on. You can choose model, effort and permission mode. With Codex, a message to a running agent waits for the end of the run |
| Cannot be sent | With the reason, for example a session that is open in your terminal |

Below a sent message you see its state, up to *Received by the agent*. *Stop and send* ends the present work first. If you change the request of a running task, you can tell the agent in the same step; earlier versions are kept.

## The assistant

*Assistant* in the top bar, or the key `i`, opens a chat window on every page. Drag its edges to change the size. It can also stand at the side or fill the page. The chip above the box says what "this" means; change or remove it.

- Ask what runs, what failed and why, or say what to do: create a task, run it, stop it, write to its agent, change the knowledge of a project, create a workspace. It can pass on the files that you gave it.
- It looks things up without asking. Each change appears as a card with everything it will do; nothing happens before you press *Approve*.
- It runs on your machine with your Claude plan, so the collector must run. It sees the data of Mission Control and what you attach: no other files, no shell, no web. For work on files it creates a task.
- It creates, copies, changes and deletes workflows and agent roles, and changes the settings of the app (retention, limits, notifications). The card shows each value before and after, what uses the thing, and why a call would be refused. Only what you asked for changes. If somebody changed the thing meanwhile, nothing happens and the assistant reads it again. Built in workflows and roles, and roles that a workflow uses, cannot be deleted.
- It cannot answer requests for approval, change its own permissions, add or approve plugins, handle passwords or tokens, or allow more folders. It can change the permission mode of a task, but only after you approved that exact change. It can put a machine to sleep, restart or shut it down, only after you approved that exact call; you can still cancel within 30 seconds.

## A run that stopped

If an agent was interrupted, failed or was stopped, its task offers *Continue* (same conversation, from where it stopped) and *Start over* (a new conversation). If an attempt does not start because its machine is not connected, the page says so.

## Workspaces and projects

A **workspace** keeps things together that belong together: projects, repositories, tasks, files. Knowledge is shared by the projects of one workspace and never leaves it. New repositories arrive in *Not sorted yet*, unless you gave that workspace another name; move them in Workspaces or Repositories, and their sessions and tasks move along.

A **project** has a folder, knowledge sources, rules, a usual workflow and models. Several projects can use one folder.

**Knowledge and context.** Tick the sources, for example `docs`, and write what each one holds. The agent gets the list, not the contents, and is told to look there first. A task can use another choice of projects. Each run keeps which sources it was told about. Changes count for new conversations.

## Agents and workflows

**Agents and models.** A role says when to use an agent, how it works, its model, tools and skills, whether it may edit files, and whether every run may use it as a sub-agent. Change the model on the card. Clone, export and import roles as files. The built-in roles include *Senior implementer* (difficult or risky changes), *Designer* (interface work) and *Quick editor* (small mechanical edits, on a fast model).

**Workflows.** Stages are boxes; a line means *waits for*. Stages without a line between them run at the same time, in the same folder, so let only one of them edit files. Each stage is an agent with a conversation of its own that gets the request and the results of the stages before it. A stage can wait for your approval, or go on only if its agent ends with `VERDICT: PASS`. *Send back* gives a result to an earlier stage; what depends on it runs again.

**Models.** For the workers of a task the first choice that is set wins: one model for all workers in the task, then the model of each role in the task, then one model for all workers of the project, then the model of the role. The supervisor takes the model of the task, else of the project, else the strongest. A stage of a workflow takes the model of the stage first. *Strongest*, *Balanced* and *Fast and cheap* stand for the provider's model of that kind.

## Changing the permission mode of a task

Admins change it on the task page with *Change mode*, in Telegram with **Đổi quyền** (Permissions), or by asking the assistant. The choice lists the modes of the provider, the most careful one first, and says whether the change counts now or from the next run. There is no mode that skips permissions.

- **Now.** A running Claude Code agent takes the new mode at once, and so do its sub-agents. Mission Control shows the change as on its way until the provider confirms it. Until then no other change can be chosen. The web app and Telegram show it as applied only after the confirmation.
- **From the next run.** A queued run gets the new mode before it starts. Without a run, or with a running Codex agent, the mode counts from the next run, and the page says why.
- **Requests that wait.** A change does not answer a request for permission that waits. When the agent takes the new mode, the waiting requests of that run are taken back and the agent asks again, under the new mode, if it still needs the action.
- **Failures.** A refused change shows as failed with the provider's reason, and the mode stays. If the provider does not confirm within 20 seconds, the change shows as not known; it may still take effect later, and then it shows as applied.
- **History.** The task keeps each change: who asked, from where (web, assistant, Telegram or API), the mode before, the mode after and the outcome. The event log has the same entries.
- A conversation with the assistant keeps its mode. The assistant changes the mode of a task only after you approved that exact change in its chat.

## Sleep, restart or shut down a machine

Settings, *Machines*, shows each machine with *Sleep*, *Restart* and *Shut down*. The same actions are in Telegram (`/may`) and in the assistant. A button is missing when it cannot work now: the machine is offline, its collector is too old, its owner switched power actions off, or its system is not macOS. The page says why.

- The confirmation names the machine and every task and session that runs there. Shutdown and restart interrupt them; sleep pauses them and they can fail.
- The action runs 30 seconds after you confirm. Until then, *Cancel* in the banner at the top of any page, or in Telegram, stops it. Nothing has happened before that.
- If the running tasks change while the confirmation is open, it is refused and shows the new list. Confirm again.
- Only a person can start it. A task's agent cannot. The assistant asks only after you approved that exact call in its chat.
- Sleep is never forced. For shutdown and restart, an app with unsaved work can still stop the system from shutting down. Save first.
- **Mission Control cannot wake the machine or switch it on again.** After sleep or shutdown somebody must do that at the machine. Its collector goes offline meanwhile. If Mission Control runs on that machine, the web app and the bot stop too.
- After a restart, somebody may have to sign in and start the collector.
- There is no screen lock.
- If macOS gives no clear answer to the command, the result is *Unknown*, not *Failed*. Look at the machine itself.
- An update of Mission Control and a power action on the same machine exclude each other: while an update runs, no power action can be asked for there.

Each request is kept with who asked, through which way (web, assistant, Telegram or API) and when. The list shows the last ten. The outcomes:

| Outcome | Meaning |
| --- | --- |
| Waiting for the machine | Asked; the machine has not taken it yet |
| Counting down | The machine accepted it; the 30 seconds run |
| Being carried out | The machine has started it |
| The system accepted it | macOS took the command. That does not prove the machine is off. For shutdown and restart an app can still stop it |
| Failed: {reason} | The system refused, or the machine could not do it. The reason is shown |
| Cancelled, nothing was done | You cancelled in time |
| Expired, nothing was done | The machine was offline or too late. It is never run later, even when the machine comes back |
| Unknown | The machine did not report within 2 minutes. Look at the machine itself |

## Move the setup to another machine

Only an admin can export or import. Both are on **Export and import** (`g m`). Each machine keeps its own folders, so a setup file never holds a folder that is valid only here; you say where each folder is on the new machine.

**Export.** Choose the workspaces, then the parts: roles, workflows, workspaces, projects and settings. *Save to a file* makes a JSON file with a format name and a version number. It never holds tokens, the Telegram setup, sign-in data, sessions or the retention days. Text that looks like a secret is hidden in the file, and the page says which ones. The documents are not in this file; they move as a zip (see *Documents*).

**Import.** *Load a file* checks the file and writes nothing yet. Then the steps, in order:

1. **What to bring in.** Each role, workflow, workspace and project is *new*, *the same* or *different*. Choices: *Add* (new), *Add as a copy*, *Replace mine* (different only) and *Leave as it is*. Nothing is replaced unless you choose it. An item that is the same offers only *Leave as it is*.
2. **Folders.** Pick the machine that has the folder, then the folder; or type the full path; or *Leave this folder out*. Folders that an earlier import mapped are suggested. A machine that is not connected cannot be checked, so type the path. With *Replace mine*, leaving a folder out also removes the folder that the project has here.
3. **Rules and permissions.** The rules and instructions that agents will get are shown, marked *This text comes from the file. Read it: agents will follow it.* If the import brings a permission, tick the box before you go on. A folder outside the folders that the collector allows is marked; allow it on that machine before agents use it.
4. **Results.** What was added, replaced and left out.

*Import* writes only what you chose in the preview. If the setup changed after the preview, nothing is imported and the page shows a new preview to check.

**Import twice.** Importing the same file again creates no copies: the items show *Already the same*. A changed file shows the difference as *different*. An import can move repositories from *Not sorted yet* into a workspace, as saving a project does.

## Documents

**Documents** (`k`) shows the knowledge of each workspace and project: the sources that agents read. A source is a folder or a file on one machine, with a path, a note on what it holds and when to read it, a title, a group, and a *Read first* mark for the files that agents open first. A workspace's sources go to all its projects; a project's sources go to its own runs. The agent gets the list and the notes, not the text, and opens a document when it needs it.

**Problems.** Each source is checked on its machine: *ok*, *missing*, *outside* (not in an allowed folder), *empty*, *secret* (its name or its text holds a secret) or *unreadable*. *Check again* looks once more; online machines are also looked at once a day. The page lists the problems first.

**Reading.** Open a source to see its files, its table of contents (an `INDEX.md` in the folder, if there is one), and the text of a document. Files with secrets are never shown; excluded files say why. A PDF or an image shows *Not searched for secrets*: look at it yourself before you pass it on.

**Notes and groups.** Change the path, note, title, group or *Read first* of a source. *Remove* takes the source off the list; it deletes no file.

**Add by path.** Give the full path of a folder or file that is inside an allowed folder of that machine.

**Add by upload.** *Upload files* takes files, a folder or a zip. Choose the folder on the machine that will hold them. The page shows the preview first, then *Apply*. A file with the same name can be replaced, added as a copy, or left as it is. The upload is kept on the server for a day.

**Export.** *Export documents* makes a zip with a manifest for another machine. The page first shows *What goes into the zip* and *Left out*, with the reason for each file. Then *Download the zip*. On the other machine, import it like an upload: preview, then apply. A zip that is refused (a path that leaves its folder, a link, a zip bomb, a damaged manifest) is refused as a whole.

**AI tidy.** *Tidy with AI* on a source lets an AI propose how to merge, split, rename and describe its documents. Steps: *Show what would be sent* (the texts that go to the AI), an optional note and language, *Send to the AI*, then the proposal: a summary, the operations (move, merge, split) and the new list of contents. Nothing changes before *Apply*. Each line of text must still exist after the change, so the AI cannot drop text. *Discard* drops the proposal. A proposal that nobody uses within a day is discarded, and its copies of the texts are deleted. The AI runs on the machine with Claude Code, through the login it already has. Codex cannot tidy.

**Undo.** Each applied upload, import or tidy is in *History of changes*. *Undo* puts the old files back, from the backup that the collector kept. It refuses if a file changed since, and names the file. The backups are kept for the last 50 changes or 90 days, whichever keeps more (see [setup](setup.md#backups-of-changed-files)).

**Never exported or sent to an AI.** Files named like secrets (`.env`, tokens, keys, password and credential files, login information, bot settings, cluster access files, `secrets` files), files whose text holds a secret, hidden folders, links, files that are not text or documents, the instruction files that providers read by themselves (`CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`), and package, compose and task files. Each one is listed with its reason. See [security](security.md) for how.

## Plugins, skills and Config

*Plugins & skills* (`u`) adds tools and skills to your agents, for example reading Jira or a database.

1. Copy the folder of the plugin or skill into the plugin folder. The page shows its path.
2. Restart the tool, or press *Look again*.
3. *Config* (`d`), a page of its own: open the connection, fill in address and login, and save. A stored secret is never shown again. *Add connection* is for another environment, such as uat.
4. *Approve*, and answer the window on that machine. Nothing runs before that. Changed files or settings need a new approval.
5. Switch it on: everywhere, for a workspace or for a project. A project goes before its workspace. A change counts from the next start of an agent.

*Guide* shows how to use a plugin. Agents get the same text by themselves, and the assistant can read it, so you can ask it.

**Skills** are texts that agents follow. *Install a skill* searches skills.sh and SkillsMP, or takes one from a public repository on GitHub, a text that you write, or a folder on the machine. Read it before you approve it. The tab *Skills* shows where each one comes from and switches it on or off; open one to edit, update or remove it.

Agents reach databases and similar systems only through plugins, unless you switch that off in *Settings*, *Execution*. Declared permissions are what the author says, not a sandbox. The assistant and Telegram (`/plugins`) can list plugins and, after your yes, switch approved ones on or off; the assistant does not use their tools. Details and writing your own: [plugins.md](plugins.md).

## More

**Permission requests.** Only runs started here can be answered here; others show where to answer. A request expires after 10 minutes (Settings) and the provider then applies its own rule, which for a run is to refuse. The risk level is a hint from simple rules, not a judgement. Codex asks nothing during a run: an action that needs approval is refused by its sandbox.

**Agent graph** shows who started whom. Where the parent is not known, the page says so.

**Costs** are estimates by the provider's client for managed runs. With a subscription they are not what you pay. Codex reports tokens but no cost.

**Assistant and Codex.** The assistant runs only with Claude Code. A provider without approval hooks, such as Codex, cannot run it.

**Display.** Vietnamese or English, light or dark, comfortable or compact: at the top right and in Settings. What agents, commands and repositories say is shown as it is.

**Keys.** `Cmd K` or `Ctrl K` to search and jump, `n` for a new task, `?` for all others.
