# Message routing

`GET /channel` says how a message would travel now. The composer shows it before sending, and sends the answer back as `mechanism`. If the way changed in between, the server refuses with `channel_changed` and nothing is sent.

| Mechanism | When | Starts a run |
| --- | --- | --- |
| `direct` | The task has a running run and the provider takes live messages | No |
| `parent_agent` | The same, but the message is for a sub-agent. The main agent gets it with the request to pass it on | No |
| `queued` | A run works and the provider takes no live messages. The message waits and then starts a run | Yes, later |
| `resume` | No run is active and the conversation can be continued | Yes, now |
| `none` | Workflow parent (write to a stage), session open in its own client, folder unknown, provider cannot resume | |

A message never stops a run. *Stop and send* is a separate choice of the person.

## States

`QUEUED` → `SENDING` (given to the machine) → `DELIVERED` (written to the provider) → `ACKNOWLEDGED` (the provider repeated it: the agent has it). Also `FAILED` with the reason and `CANCELLED` (only while queued). Drafts exist only in the browser.

- The browser makes the message ID. Sending the same ID again changes nothing.
- If a run ends before it took a message, the message goes back to `QUEUED` and starts the next run, so nothing is lost.
- Each message, its sender, its target and its way are kept and are in the audit log.

## Changed requests

An edit of title, description or criteria keeps the earlier version (`task_revisions`). With `tell_agent` the change is also sent to the running agent as a message; without it, the running agent does not know about it, and the page says so.
