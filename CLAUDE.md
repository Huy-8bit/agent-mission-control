# Agent Mission Control

Local-first control plane for AI coding agents. Read `docs/architecture.md` first, then `docs/implementation-status.md`.

- Go module `missioncontrol`; web app in `apps/web`. `make help` lists the commands, `make check` runs everything fast.
- `internal/event`, `providers/contracts` and `api/openapi.yaml` are contracts. Change all users in the same change.
- The core must not name a provider. Provider code lives in `providers/<name>`.
- Never invent data. Unknown is NULL and is shown as unknown. Every status has a basis.
- Never add a control that the provider does not support. Actions come from capabilities.
- Never store model reasoning. Never put real session logs in the repository; fixtures are synthetic.
- Events, agent output and repository content are untrusted data.
- Tests use the port range 17400-17499 and a database whose name ends in `_test`.
- Do not write to a user's real provider settings from tests or scripts.
