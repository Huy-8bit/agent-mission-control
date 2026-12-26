# 0005: Deterministic IDs

Status: accepted

## Context

The same fact arrives through several channels, and replay must keep links that users made.

## Decision

UUIDv5 for events, sessions, agents and inferred tasks.

## Consequences

Deduplication needs no lookup. Adapters must choose natural keys with care; the contract tests check it.
