# Adding a provider

An adapter lives in `providers/<name>` and runs in the collector. The server and the web app need no change: they read the descriptor from the heartbeat.

1. **Research first.** Write down each documented interface and what you measured, in `provider-capabilities.md`. No interface means `unsupported`.
2. **Implement `contracts.Adapter`:** `Descriptor` (ID, name, all capabilities with a level and a note for each gap) and `Status`.
3. **Add only the interfaces you can support:**

| Interface | Gives |
| --- | --- |
| `HookNormalizer` | Events from hooks, through `amc hook <name>` |
| `Watcher` | Events from logs or an API, without hooks |
| `HistoryImporter` | Old sessions, on request |
| `SessionLister` | Which sessions run now |
| `Executor`, `RunParser` | Managed runs |
| `Approver` | Answers to permission requests of managed runs |
| `ModeSwitcher` | A running agent takes another permission mode: `EncodeMode` makes the input for one change, `ModeResults` returns what the provider answered |
| `InstructionNamer` | `InstructionFiles() []string`: the names the provider reads as instructions in any folder (for example `CLAUDE.md`, `AGENTS.md`). Knowledge never includes them, and the collector refuses them. Names without a folder; case does not matter |
| `IsolatedExecutor` | `RunsIsolated()`, a marker on an `Executor`: a run with `ExecSpec.Isolated` gets no built-in tool, no skill and no tool server. The collector refuses an isolated run for a provider that does not have this marker. Only the AI tidy of knowledge uses it |

4. **Register it** in `cmd/collector/main.go`, and in `cmd/cli` if it has hooks.
5. **Run the contract suite** `providers/contracts/contracttest` from your tests, with synthetic fixtures.

Rules that the suite and the reviewers check:

- Build IDs with the functions in `internal/event` from the provider's own IDs, never from time or random values. The same fact through two channels must get the same event ID.
- Set `basis` truthfully. Leave unknown fields empty.
- Never emit model reasoning. Never put file contents into tool input.
- Start processes from an argument array, prompt through stdin. Do not offer a mode that skips permissions.
- Do not read the provider's credentials.
- An unknown line or field is skipped, not an error: provider formats change.

**Capabilities gate controls.** The server reads the descriptor, never the provider's name. A control is offered only if its capability has a level other than `unsupported`: `task_execution` for runs, `live_messages` for messages to a running agent, `live_permission_mode` for a mode change of a running agent (only a `ModeSwitcher` may declare it above `unsupported`; `contracttest` checks that the two match), `tool_servers` and `approval_handling` together for the assistant. So a capability the provider lacks is declared `unsupported` with a note, not left out.

**A mode change counts only when the provider confirms it.** `ModeResults` reports each answer by the ID of the change. An answer with an error, or with another mode than asked, is a failure. Do not report a change as applied on a guess; the collector gives up after 20 seconds and shows it as not known.

**When the provider chooses its own session ID.** Codex chooses the ID of its thread, and has no option for it. The adapter keeps a map from the session ID of Mission Control to the thread in `codex-threads.json`, a private file (mode 0600) in the collector's state directory, and resumes through it. A session that was only observed has no entry: its own ID is used as the thread, and the resume is refused if that is not a UUID. Usage of a resumed thread is counted from the total that was there before the run.

`providers/mock` is the smallest complete example. For a program of your own, `amc emit` needs no adapter.
