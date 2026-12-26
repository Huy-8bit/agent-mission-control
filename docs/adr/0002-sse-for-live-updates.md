# 0002: Server-Sent Events for live updates

Status: accepted

## Context

The UI needs a server-to-client stream; commands already use REST.

## Decision

Use SSE with `seq` as the event ID.

## Consequences

Automatic reconnect and resume in browsers, plain HTTP proxies work. No client-to-server channel, which is not needed.
