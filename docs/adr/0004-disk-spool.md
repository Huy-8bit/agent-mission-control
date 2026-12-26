# 0004: Append-only file spool in the collector

Status: accepted

## Context

Events must survive a server outage and a collector crash.

## Decision

JSON-lines segments with a persisted cursor and a size limit, instead of an embedded database.

## Consequences

No native dependency and small memory use. At-least-once delivery, made idempotent by event IDs. When full, the oldest segment is dropped and the loss is counted and shown.
