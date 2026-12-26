# Implementation status

Updated 2026-12-26. **V2 has its own status: [v2/implementation-status.md](v2/implementation-status.md).** This page keeps the history of V1 and what was refused.

The user decided on 2026-12-25 to keep the code in a private GitHub repository. Commit and push only when the user asks.

| Phase | State |
| --- | --- |
| 0 Research and documents | Done |
| 1 Observability MVP | Done. Proven with real Claude Code sessions |
| 2 Workspaces, tasks, dependencies, timelines | Done |
| 3 Execution, cancel, resume, approvals, artifacts | Built, and proven end to end with the **simulated** provider. One run with real Claude through Mission Control completed (started by the user, 14 steps). Approve and resume are proven with real Claude through the assistant, reject and cancel not yet |
| 4 MCP, Claude app reporting, more adapters, several machines | MCP and several machines done, tested with a test client and simulated machines. The Claude app itself was not connected. No second real provider |
| 5 Hardening, retention, replay, benchmarks, packaging | Done, except the open checks below |
| 6 Factory: chat, assignments, roles and models, knowledge, workflows | Built, and proven end to end with the **simulated** provider. The new options of the Claude CLI were tried alone, see below |
| 7 Assistant, and continuing a run that stopped | Built. The assistant is proven with **real Claude** in a throwaway instance; the continue button only with sample data |

## What was checked

| Check | Result |
| --- | --- |
| Go tests with the race detector and a real PostgreSQL | see *Last full run* |
| Every API answer in the server tests against `api/openapi.yaml` | pass |
| Replay gives the same state; shuffled event order gives the same state | pass |
| End to end with real processes: run, dependency, approve, reject, cancel, resume, failure, custom agent, server restart, MCP over stdio | pass, simulated provider |
| Two machines: same external session ID, commands, foreign reports | pass, simulated machines |
| Collector of `make setup`, all sessions of one real machine | pass: 5,177 events, 15 sessions in 30 s, no dead letters |
| Observation of a real Claude Code 2.1.358 session: hooks, log, sub-agent, tokens, history import | pass, on macOS |
| Claude CLI alone: subscription login, allow and deny through the hook, SIGINT, `--resume` | pass, measured in phase 0 |
| Claude CLI alone with `--agents`, `--append-system-prompt-file`, `--effort`, `--disallowedTools`, `--add-dir`, `CLAUDE_CODE_SUBAGENT_MODEL` and `--resume` | pass, one small run in an empty folder: the role was used as sub-agent, editing tools were gone, the conversation went on |
| Chat, folder scan, workflow with send-back, with real processes | pass, simulated provider |
| Assistant with real Claude Code 2.1.358 (`AMC_TEST_CLAUDE=1 go test -run Claude -v ./tests/e2e`) | pass in 13 s: asked before it created the task, created it only after the approval, remembered it in the next message, had no other tool |
| Assistant: rights of the server route, limits on the machine, own conversations out of reach, tools stop with the conversation | pass, automated |
| Tests of this project inside a managed run, with a stand-in for the real collector | pass: nothing reaches it. Before 2026-12-25 21:30 such a test stopped the collector of the person twice and left a session *s1* in the database |
| Docker image | builds, 13.4 MB |
| `make setup` on macOS, first run (run by the user) | pass: both containers healthy, page served, API refuses requests without login, collector configuration has mode 0600 |
| No login (`AMC_LOGIN=off`): which callers are accepted, and which addresses the server refuses | pass, as unit tests of the functions. A test over HTTP was refused by the guard, see *Blocked* |
| Choosing a folder: one window at a time, only the asked machine can answer, refusals change nothing, a choice is saved and used at once | pass, automated, with a replaced window. The macOS window itself opened with the real script; a choice in it was not made |
| `amc start --build`, `amc status`, `amc logs` on macOS | pass; the collector runs on without the terminal. `amc stop` was not run |
| Steps and formatted result in the browser, with the data of the real run and of a running session | pass, no console errors |
| Vietnamese: every text of the interface has a translation, placeholders match | pass, automated |
| Web app with sample data in a browser | every page at 1440 px, dark and light, under the content policy: no errors, no automated WCAG A/AA finding |
| Benchmark | [benchmarks.md](benchmarks.md) |

## Open checks

1. A workflow, a chat message and project knowledge with real Claude **through Mission Control**.
2. Reject and cancel **with real Claude** through Mission Control, and the continue button.
3. A second run of `scripts/setup.sh`, which must keep the password and the machine ID. The first run passed.
4. The web app against the real server in a browser, with the live stream and the login cookie. Every page was seen with sample data, in dark and light, and the API contract is tested on both sides. Firefox, Safari, phones and screen readers were not tried.
5. Hooks in a real user configuration, IDE extensions and the desktop app.
6. The MCP server in the Claude app.
7. Linux and Windows collectors: they compile, nothing more.

## Blocked

The development session ran in the folder of another project, whose guard protects that project's systems.

| Refused | Reason given |
| --- | --- |
| `git commit` | Needs that project's approval workflow |
| A script that sends run, approve, cancel and resume to `127.0.0.1:7410` | "local-api-write": a local service could write to that project's systems |
| A command with a new HTTP test of the no-login mode and a trial of the collector on `localhost:1` | "local-api-write". Replaced by unit tests that send no request; the HTTP path with a foreign `Origin` is not tested |
| `scripts/setup.sh` on port 17410 | The guard timed out twice and then blocks by default. The user ran `make setup` instead |

None of these was worked around. Open the next session in this repository's own folder.

## Decisions

See [adr](adr). Later ones:

- A cancelled run makes the task `INTERRUPTED`, not `CANCELLED`: the work was stopped, the task was not given up.
- In managed runs, assistant text comes from hooks and the session log only. The copy in the output stream has another ID and would show twice.
- `make setup` runs without a login, because the user wants no password or token on their own machine. The binary's default stays `on`.
- The interface is written in English in the code; `apps/web/src/lib/vi.ts` maps each text to Vietnamese, and a test finds missing ones.
- Choosing in the system's folder window is the permission. A setting in the web app would let any program on the machine widen it, because there is no login.
- `amc` alone starts everything, because the user wants one command.
- Stages are child tasks, not a second engine: queue, dependencies, approvals and history work for them without new rules.
- The assistant is a normal run of the installed CLI without tools, plus one tool server. So it needs no API key, and its changes pass the same approval hook as every other agent.
- Knowledge is a list of places with a note, not copied text: the agent reads what it needs, and nothing private is stored in the database.
- A user's own observation hooks stay silent in managed runs; the run has its own.

Limits: [limitations.md](limitations.md). Next: [roadmap.md](roadmap.md).

## Last full run of V1

2026-12-25, without cache:

| Part | Result |
| --- | --- |
| `gofmt`, `go vet` | clean |
| Go tests, race detector, real PostgreSQL, including end to end | pass |
| Web, 107 tests, type check, lint | pass, 10 s |
| `npm audit --omit=dev` | 0 known vulnerabilities |
| Cross-compile collector and CLI for Linux and Windows | pass |
| `govulncheck` | not run, not installed |
