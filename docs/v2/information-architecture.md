# Information architecture

"New task" stands at the top of the sidebar.

| Heading | Sidebar | Pages in it |
| --- | --- | --- |
| Work | Today (with the number of things that wait) | `/overview`; from there `/inbox` with *Needs you*, *Aside* and *Old notifications*, and `/approvals` |
| | Tasks (with the number that runs) | `/tasks` |
| | Projects | `/projects`, Repositories `/repositories`, Knowledge `/knowledge`, Files `/files` |
| AI team | Agents and models | `/library` |
| | Workflows | `/workflows` |
| (at the bottom) | Monitoring | Monitor `/agents`, `/activity`, `/sessions`; under *More*: `/timeline`, `/changes`, `/analytics`, `/live` (raw events) |
| (at the bottom) | Settings | `/settings`, Integrations `/integrations`, Workspaces |

The sidebar narrows to icons on small windows or by choice. On a phone a bar at the bottom takes its place: Today, Tasks, New task, AI team (`/library`), and *Menu* with Projects, Workflows, Monitoring and Settings.

A task shows *Progress* (what waits for you, the result, the main agent and its workers, the latest steps), *Brief* and *Changes*, with the conversation beside it; a workflow also *Stages*. All other tabs are in the menu *Details*, under the same `?tab=` as before.

The workspace is chosen once, in the top bar. It is in the address (`?workspace=<id>` or `all`), applies to every page and number, and is remembered.

Old addresses redirect: `/factory/roles` → `/library`, `/factory/workflows` → `/workflows`, `/settings/integrations` → `/integrations`.

## Tasks that are shown

| View | Rule |
| --- | --- |
| `tracked` (default, *All*) | Made or confirmed by a person, or running or in need of the person now |
| `focus` | Working, needs attention, finished lately, or not started |
| `attention`, `running`, `recent` | *Needs you*, *Running*, *Just done*. A task is in one of them at most |
| `discovered` | Reported by a provider's own task list |
| `inferred` | Guessed from a session. Not a task until a person confirms it |
| `history`, `unknown`, `archived` | Older, without a known state, put away |

A list shows one state, that of the work, in the words of `lib/status.ts`. "Needs you" is decided by the inbox and not by the state alone, so the two cannot disagree. The states of runs and agents are in the details. A lost connection to a machine changes none of them; it is shown as a lost connection.
