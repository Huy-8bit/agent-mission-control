# 0001: Modular monolith with PostgreSQL only

Status: accepted

## Context

The product must run on one laptop and stay easy to operate.

## Decision

One Go server process, PostgreSQL as the only dependency, no broker. Ingestion has one writer goroutine behind a bounded queue.

## Consequences

Simple ordering and transactions. No horizontal scaling; an advisory lock enforces this.
