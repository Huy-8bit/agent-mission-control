# Roadmap

In order of value:

1. A second real provider, to prove the adapter contract outside Claude Code and the mock.
2. Desktop or chat notifications for approvals, through a small outbound hook.
3. Personal accounts through an identity proxy, then rights per workspace.
4. Signed release binaries and an installer that sets up the login service.
5. A Git worktree of its own for each stage that runs side by side, and a planner stage that creates them within limits set by a person.
6. OpenTelemetry export of traces.

Not planned: message brokers, Kubernetes, microservices. The measured load is far below what one process handles.
