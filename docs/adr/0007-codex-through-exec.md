# 0007: Codex through codex exec, observed from its session log

Status: accepted

## Context

Codex has no hooks, and cannot ask for approval during a run. Users have a login from the installed program, and AMC must not need an API key or bypass the sandbox. Its session log is an internal format.

## Decision

Managed runs start `codex exec --json` with the prompt on stdin, in the mode *Read only* or *Edit in the folder*. Approvals are forced to `never`, network is off, and the user's rules are ignored, because an allow rule can take a command out of the sandbox. Other sessions come from `~/.codex/sessions`, as an experimental source. Codex chooses its thread ID, so AMC keeps the mapping in a private file. Plan limits come from `codex app-server`.

## Consequences

Codex is controlled only in managed runs: nothing can be answered during a run, messages wait for the next run, and an administrator setting that weakens the sandbox makes the run refuse. Its log format can change without notice; the adapter skips what it does not know. The session end is not recorded. Tested with codex-cli 0.180.0-alpha.5.1 on macOS only.
