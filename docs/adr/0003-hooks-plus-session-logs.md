# 0003: Hooks and session logs together

Status: accepted

## Context

Hooks are the documented interface but need configuration. Session logs need none, but their format is internal to the provider.

## Decision

Hooks are the primary source. The log reader is a tolerant, separately switchable source for discovery, backfill and usage. Both give the same event IDs.

## Consequences

Observation works before any setup and survives collector downtime. The log reader is marked experimental and may lose fields after a provider update.
