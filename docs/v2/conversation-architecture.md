# Conversations

There is one kind of conversation: messages of a person and an agent about a task. The assistant is a task with `assistant = true` that stays out of the lists of work.

| View | Shows |
| --- | --- |
| Assistant | Its conversations. Floating window, side panel or full page, the same content |
| Task | Everything that was said in the runs of the task, plus messages on their way |
| Agent | The same, reduced to one agent. Writing to a sub-agent goes through the main agent |

What a person sent is `task_messages` (state, files, target). What was really said in the session are the events `message.user` and `message.assistant`. The thread shows both once: a message that already appears in the session is matched with its record.

## Scope

A message to the assistant carries what it is about: workspace, project, task, session or agent. The person sees it as a chip and can change or remove it. The server checks the IDs and adds their names in a block `<mission-control-context>` below the text. The block is hidden in the thread and can be opened.

## Assistant

- It has only the tools of Mission Control. Reading needs no question; each change asks the person for approval.
- It sees attached pictures and documents, and can pass them on to a task (`list_files`, then `attachment_ids`). Only files of its own conversation.
- A task that it creates knows its conversation (`conversation_id`).
