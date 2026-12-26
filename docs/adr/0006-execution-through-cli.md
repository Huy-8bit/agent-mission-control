# 0006: Execution through the provider CLI with hook approvals

Status: accepted

## Context

Users have a subscription login, and AMC must not need an API key or bypass permissions.

## Decision

The collector starts `claude -p` with structured output, adds its hooks with `--settings` for that run only, and answers `PermissionRequest` with the user's decision.

## Consequences

The user's global settings are not touched. Interactive sessions started elsewhere can be observed but not controlled.
