# V2 implementation plan

The request is in [product-specification.md](product-specification.md). V2 grows out of the existing product: same server, same database, same collector, same adapters. State: [implementation-status.md](implementation-status.md).

## Phases

| Phase | Content | Depends on |
| --- | --- | --- |
| 0 | Audit, provider capabilities measured with the real client, contracts, migration `0005_collaboration.sql` | |
| 1 | Navigation, design tokens, density, overview, inbox, task list with separate views | 0 |
| 2 | Composer with files, attachment storage and delivery, assistant V2, task from a conversation | 0 |
| 3 | Conversations with tasks and agents, routing, message states, revisions of a request | 2 |
| 4 | Agent monitor, activity feed, timeline | 0 |
| 5 | Agent library, workflow builder, knowledge and context | 0 |
| 6 | Security review, performance, tests, documents | 1 to 5 |

## Audit of V1

| Found | Answer in V2 |
| --- | --- |
| 17 pages in the menu, by technical object | Four groups with 13 pages; the rest became contextual views |
| 166 of 180 tasks were guesses without a known state, on the same board as real work | Views with rules on the server; the default shows real work |
| Overview of counters and tables | Cards of the active work, what needs the person, readable activity |
| Assistant and composer took only text | Files with a tracked delivery |
| A message to a working agent waited for the end of the run | Delivered at the next step |
| Nobody could see where a message went | Way shown before sending, state after |
| Stages of a workflow only one after another | Stages with several predecessors, in parallel |
| Commands and raw events as history | Aggregated steps in words; raw events one click away |

## Areas of the web app

Three areas are built at the same time. Each file has one owner. An owner may read everything and changes only the files of the area.

| Area | Files |
| --- | --- |
| Command | `features/shell/*`, `features/overview/*`, `features/inbox/*`, `pages/{overview,inbox,tasks,approvals,workspaces,repositories,settings,analytics,login}.tsx`, `lib/vi/command.ts`, `test/ui/command.test.tsx`, `test/ui/pages.test.tsx`, `test/ui/components.test.tsx` |
| Chat | `features/tasks/*`, `features/assistant/*`, `features/chat/*`, `features/panels/{steps,assignments,approvals,artifacts,changes,diff-view,tool-calls}.tsx`, `pages/{task,assistant,files}.tsx`, `lib/vi/chat.ts`, `test/ui/{chat,assistant,factory,steps}.test.tsx` |
| Monitor | `features/activity/*`, `features/monitor/*`, `features/graph/*`, `features/trace/*`, `features/factory/*`, `features/library/*`, `features/workflow/*`, `features/panels/{agent-detail,scoped,events}.tsx`, `pages/{agents,activity,live,timeline,sessions,session,changes,projects,roles,workflows,knowledge,integrations}.tsx`, `lib/{graph,trace}.ts`, `lib/vi/monitor.ts`, `test/ui/{monitor,library}.test.tsx` |
| Shared, changed only by the lead | `api/*`, `app.tsx`, `lib/{nav,status,i18n,vi,hooks,format}.ts`, `lib/vi/{shared,server}.ts`, `components/*`, `stores/ui.ts`, `styles.css`, `test/{fixtures,handlers,render,setup}.ts`, everything outside `apps/web/src` |

## Rules for the web app

- Data comes from `api/queries.ts`, types from `api/types.ts`. Nothing else talks to the server.
- Every text is `tx("English text")` with a plain string literal, and has its Vietnamese translation in the dictionary of the area. A key that exists in `lib/vi.ts` or `lib/vi/shared.ts` is not repeated. Texts of the server go through `tr()`. Placeholders are `{0}`, `{1}`. Vietnamese texts are short, natural and use the words that exist already: task, agent, phiên (session), lượt chạy (run), không gian làm việc (workspace), dự án, bước, công cụ AI (provider), máy.
- Colours only from the tokens: `run` blue, `ok` green, `warn` amber (waiting, attention), `err` red, `ink-3` grey (unknown, inactive). A colour never stands alone: use `Status`, `StatusIcon`.
- Unknown values are shown as unknown (`Val`, `Unknown`), never as 0 or empty. No percentage without a `progress` of the server.
- No control without a function behind it. What the provider cannot do is not offered, or it is disabled with the reason.
- The states loading, empty, error, disconnected and read-only (`useIsAdmin()` is false) are part of each view. Use `Gate`, `RowSkeleton`, `Empty`, `ErrorState`.
- Links inside the app go through `useTo()`, so the chosen workspace is kept. Filters live in the URL (`useFilters`). A refetch never closes a panel, moves the scroll position or drops what was typed.
- Buttons with only an icon have an `aria-label`; everything works with the keyboard; long names are cut with the full text at hand.
- Code stays small: one component for one purpose, no new package, no copy of something that exists.
