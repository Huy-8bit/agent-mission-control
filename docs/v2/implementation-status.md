# V2 implementation status

Updated 2026-12-26. V2 runs on the user's machine. Nothing of it is committed; commit and push only when the user asks.

| Phase | State |
| --- | --- |
| 0 Audit, capabilities, contracts, migration | Done. Capabilities were measured with the real client |
| 1 Navigation, overview, inbox, tasks | Done |
| 2 Files, assistant, task from a conversation | Done |
| 3 Conversations, routing, message states, revisions | Done |
| 4 Agent monitor, activity, timeline | Done |
| 5 Agent library, workflow builder, knowledge | Done |
| 6 Security, performance, tests, documents | Done, except the open checks below |

## Required flows

*Real* means the installed Claude Code with its subscription login. *Simulated* means real server, collector and processes with a stand-in for the provider.

| Flow | Proven with | Not proven |
| --- | --- | --- |
| A Session started elsewhere | Real: a session that was open during the work, with 7 agents, in the live installation | |
| B Task from a screenshot | Real, in parts: the assistant creates a task after approval; a run reads an attached picture. Simulated and automated: the assistant passes files on, the form takes words and files | The whole way in one go with real Claude |
| C Task from a document | Same as B, with a PDF that real Claude read | Same as B. Word, Excel and PowerPoint only with automated tests |
| D Write to a working agent | Real: a message sent during a run was taken at the next step and used in the answer. Simulated: stop and send, sub-agent through the main agent | Passing on to a sub-agent with real Claude |
| E Agent needs an answer | Real: approval through the assistant. Simulated: approve, reject, reply, continue | Reject with real Claude |
| F Several projects | Automated: files, knowledge and conversations stay in their workspace. Live: two workspaces | |

## Change after the last full run: supervisor, models, navigation, Today

Built in the working tree, not committed. `make check` passes (Go with the race detector and PostgreSQL, end to end with the simulated provider, 218 web tests). Not used with real Claude.

| Part | State |
| --- | --- |
| A task without a workflow is done by a supervisor (main agent) that splits it among workers. Only one short question goes to one agent by default | Done, automated tests |
| Model order for workers: one model for all in the task, then per role in the task, then one for all in the project, then the role | Done, automated tests |
| The supervisor uses the strongest model unless the task or the project chose one | Done, automated tests |
| Roles *Senior implementer*, *Designer*, *Quick editor* (`migrations/0007_worker_roles.sql`, additive) | Done, automated tests |
| Task page: supervisor and worker cards; create dialog: *Who does it*, crew preview, *Adjust models* with presets | Done, automated tests |
| *Agents and models* (was *Agent library*) with the model changed on the card; new sidebar groups and phone bar | Done, automated tests |
| Today: a box to hand over work, counters, cards that show the crew | Done, automated tests |

Seen in Chrome with sample data only, in Vietnamese, at 1440 and 390 px, in light and dark, not every page in every combination.

## Last full run, 2026-12-26, before the change above

| Check | Result |
| --- | --- |
| `gofmt`, `go vet`, type check, lint | clean |
| Go tests, race detector, real PostgreSQL | pass |
| End to end with real processes, simulated provider | pass, 12 s |
| Real Claude: assistant; picture, PDF and a message during the run | pass, 13 s and 21 s. Not repeated after the last corrections of the display |
| Web | 181 tests pass |
| `npm audit --omit=dev` | 0 known vulnerabilities |
| Collector and CLI for Linux and Windows | compile |
| Migration on a copy of the live data, then on the live data | 182 tasks and about 173,500 events before and after |

## Seen in the browser

With a copy of the live data and then live: overview, inbox, tasks, task detail, agent monitor, activity, sessions, timeline, workflows, agent library, knowledge, integrations, analytics, workspaces, assistant. Vietnamese at 1440 px, most of them also in dark. Overview, tasks, task detail, inbox and agent monitor at 800 px. English on the overview and the assistant. No console errors. The other pages and combinations were seen with sample data only.

The simpler interface (three lists on the overview, four main states, one frame for all pages) was seen on simulated data: overview, inbox, tasks as list and board, task detail, session, monitor, timeline, repositories, statistics and activity, in Vietnamese at 1440 px; the overview also in dark; overview and tasks at 390 px.

Found there and corrected:

| Fault | Cause |
| --- | --- |
| 25 agents at work, although it was one | An imported old step woke agents of sessions that were over. A regular check now closes them |
| "You wrote" above notices of the client | The activity feed did not leave out what the client writes by itself |
| A message shown twice | Its run had waited an hour for the machine, so the recorded words were not recognized |
| Steps in the wrong place | The server sent local time on machines that do not run in UTC. The container was not affected |

## Open checks

1. The flows B and C as a whole, and *Reject*, *Continue* and passing on to a sub-agent, with real Claude.
2. Firefox, Safari, phones, screen readers.
3. The graph with hundreds of agents at work at once. All 183 sessions of the live data open without an error, but most groups are folded.
4. The MCP server in the Claude app; collectors on Linux and Windows.
5. A supervisor really splitting a task among workers with real Claude, and the model each worker got. Not tried after the change above.
6. The new pages with the real server and its data, and on a real phone.

Limits: [../limitations.md](../limitations.md). Next: [../roadmap.md](../roadmap.md).
