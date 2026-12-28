# Provider capabilities in V2

Capabilities are data: each adapter reports a level (`full`, `partial`, `experimental`, `unsupported`) and a note per capability, per machine. The interface offers only what the level allows. The whole list with sources is in [../provider-capabilities.md](../provider-capabilities.md); the page *Integrations* shows what the connected machines report.

## Measured for V2

Measured with Claude Code 2.1.358 on macOS, signed in with a subscription, no API key. `tests/e2e/claude_test.go` repeats the measurements marked with *.

| Question | Result |
| --- | --- |
| Can a picture go to the agent as a picture? * | Yes, as an image block in the input stream (PNG, JPEG, GIF, WebP) |
| Can a PDF go to the agent as a document? * | Yes, as a document block |
| Can a person write to an agent that works? * | Yes, for runs that Mission Control started. The agent gets it at its next step, in the same turn; the run is not stopped |
| Is there a confirmation? * | Yes. The client repeats the message with the same ID when the agent takes it. Only then the state is *Received by the agent* |
| Can a person write to a sub-agent? | No. Only the main agent takes input. Mission Control asks it to pass the message on and says so |
| Can Mission Control write to a session that is open in a terminal or in the desktop app? | No. There is no supported way. When the session has ended, it can be continued |
| Can a run be paused? | No |
| Can the permission mode of a running agent change? * | Yes for Claude Code, for runs that Mission Control started, and its sub-agents follow. The provider answers at once with the mode it applied. Codex: no, the new mode counts from the next run |
| Can the original session be opened? | `claude --resume <id>` in its folder |

## Matrix

| Capability | Claude Code | Codex | Simulated agent (tests) |
| --- | --- | --- | --- |
| `live_messages` | partial: managed runs only | unsupported: the next run takes the message | full |
| `live_permission_mode` | partial: managed runs and their sub-agents, only when the run is not closing | unsupported: the next run takes the mode | full |
| `subagent_messages` | unsupported: through the main agent | unsupported | unsupported |
| `image_input` | full: up to 3.7 MB, larger ones as a file | full: PNG, JPEG, GIF, WebP; others as a file | unsupported: given as a file |
| `document_input` | full: PDF; together up to 20 MB per message, more as files | partial: the agent reads the path with commands | unsupported: given as a file |
| `file_input` | full: a private copy on the machine | full | full |
| `transcript_access` | partial: hooks and session log, never hidden reasoning | partial: stream and session log, never reasoning | full |
| `artifact_access` | partial: final answer and Git diff of managed runs | partial: final answer and Git diff of managed runs | full |
| `session_resume` | partial: only when the session is not running | partial: only when the session is not running | full |
| `session_cancel`, `approval_handling` | partial: managed runs only | cancel partial, managed runs only; approval handling unsupported | full |
| `session_pause` | unsupported | unsupported | unsupported |

Other providers have no adapter yet. They are not shown as available. Codex is measured on its own in [../provider-capabilities.md](../provider-capabilities.md).
