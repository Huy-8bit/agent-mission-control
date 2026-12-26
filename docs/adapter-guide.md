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

4. **Register it** in `cmd/collector/main.go`, and in `cmd/cli` if it has hooks.
5. **Run the contract suite** `providers/contracts/contracttest` from your tests, with synthetic fixtures.

Rules that the suite and the reviewers check:

- Build IDs with the functions in `internal/event` from the provider's own IDs, never from time or random values. The same fact through two channels must get the same event ID.
- Set `basis` truthfully. Leave unknown fields empty.
- Never emit model reasoning. Never put file contents into tool input.
- Start processes from an argument array, prompt through stdin. Do not offer a mode that skips permissions.
- Do not read the provider's credentials.
- An unknown line or field is skipped, not an error: provider formats change.

`providers/mock` is the smallest complete example. For a program of your own, `amc emit` needs no adapter.
