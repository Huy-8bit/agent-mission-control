# User guide

## Where to look

| Question | Page |
| --- | --- |
| What waits for me, what runs, what is finished? | **Today** |
| What is there to do, and what was done? | **Tasks** |
| What do the main agent and the workers of a task do now? | The task, tab **Progress** |
| What happens in detail, over all tasks? | **Technical monitoring** at the bottom of the sidebar: agents, library, workflows, and activity, sessions, timeline, changes, statistics and raw events under *More* |

**Today** has three lists: *Needs you*, *Running* and *Just done* (last 7 days). A task is in one of them only. A machine is mentioned only while something is wrong with it. Sessions whose agent has answered and that nobody has to decide about are folded into one line.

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

Write a title and what the agent should do, then *Create and run*. The machine, the folder and the most careful permission mode are chosen already if there is only one machine that can run tasks. *Choose folder…* opens the folder window of the system; you allow a folder once. You can add files, choose which knowledge the agent hears about, and choose a workflow. A task with open dependencies waits and starts by itself.

**Main agent and workers.** A large task without a workflow (several criteria or list items, or a long request) is led by a main agent: it splits the work into parts, starts workers for them at the same time and checks the result. A small one is done by one agent. You can choose either way yourself, also in Telegram (**Đổi người làm**). The task page shows what the main agent and each worker do. A provider without sub-agents always works with one agent.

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
| Starts a new run | Nobody works on it now. The same conversation goes on. You can choose model, effort and permission mode |
| Cannot be sent | With the reason, for example a session that is open in your terminal |

Below a sent message you see its state, up to *Received by the agent*. *Stop and send* ends the present work first. If you change the request of a running task, you can tell the agent in the same step; earlier versions are kept.

## The assistant

*Assistant* in the top bar, or the key `i`, opens a chat window on every page. Drag its edges to change the size. It can also stand at the side or fill the page. The chip above the box says what "this" means; change or remove it.

- Ask what runs, what failed and why, or say what to do: create a task, run it, stop it, write to its agent, change the knowledge of a project, create a workspace. It can pass on the files that you gave it.
- It looks things up without asking. Each change appears as a card with everything it will do; nothing happens before you press *Approve*.
- It runs on your machine with your Claude plan, so the collector must run. It sees the data of Mission Control and what you attach: no other files, no shell, no web. For work on files it creates a task.
- It cannot answer the requests of other agents, and it changes no settings of the app.

## A run that stopped

If an agent was interrupted, failed or was stopped, its task offers *Continue* (same conversation, from where it stopped) and *Start over* (a new conversation). If an attempt does not start because its machine is not connected, the page says so.

## Workspaces and projects

A **workspace** keeps things together that belong together: projects, repositories, tasks, files. Knowledge is shared by the projects of one workspace and never leaves it. New repositories arrive in *Not sorted yet*, unless you gave that workspace another name; move them in Workspaces or Repositories, and their sessions and tasks move along.

A **project** has a folder, knowledge sources, rules, a usual workflow and models. Several projects can use one folder.

**Knowledge and context.** Tick the sources, for example `docs`, and write what each one holds. The agent gets the list, not the contents, and is told to look there first. A task can use another choice of projects. Each run keeps which sources it was told about. Changes count for new conversations.

## Agents and workflows

**Agent library.** A role says when to use an agent, how it works, its model, tools and skills, whether it may edit files, and whether every run may use it as a sub-agent. Clone, export and import them as files.

**Workflows.** Stages are boxes; a line means *waits for*. Stages without a line between them run at the same time, in the same folder, so let only one of them edit files. Each stage is an agent with a conversation of its own that gets the request and the results of the stages before it. A stage can wait for your approval, or go on only if its agent ends with `VERDICT: PASS`. *Send back* gives a result to an earlier stage; what depends on it runs again.

**Models.** The most specific choice wins: the message, then the stage, the role, the task, the project, and last the provider's default. *Strongest*, *Balanced* and *Fast and cheap* stand for the provider's model of that kind.

## More

**Permission requests.** Only runs started here can be answered here; others show where to answer. A request expires after 10 minutes (Settings) and the provider then applies its own rule, which for a run is to refuse. The risk level is a hint from simple rules, not a judgement.

**Agent graph** shows who started whom. Where the parent is not known, the page says so.

**Costs** are estimates by the provider's client for managed runs. With a subscription they are not what you pay.

**Display.** Vietnamese or English, light or dark, comfortable or compact: at the top right and in Settings. What agents, commands and repositories say is shown as it is.

**Keys.** `Cmd K` or `Ctrl K` to search and jump, `?` for all others.
