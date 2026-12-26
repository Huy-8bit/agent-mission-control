# Benchmarks

One run of `make bench` on 2026-12-25. It is a measurement, not a guarantee.

**Conditions:** Apple silicon laptop, 8 CPUs, 16 GB, used for other work at the same time (load average about 5). Go 1.26.4. PostgreSQL 17 in Docker on tmpfs **without fsync**, so a real disk will be slower. Server and load generator in one process. Synthetic events.

| Ingestion | Result |
| --- | --- |
| Load | 100,000 events, 4 collectors, batches of 200 |
| Throughput | 7,395 events/s |
| Batch request | p50 94 ms, p95 182 ms, p99 419 ms |
| Refused as busy | 0 |
| Send to stream client | p50 95 ms, p95 182 ms |
| Replay of all events | 14.3 s |
| Memory, server and load generator | 218 MB |

An earlier run with 40,000 events gave 8,673 events/s, p95 102 ms.

| Query, with 100,000 events stored | p50 | p95 |
| --- | --- | --- |
| `GET /overview` | 39 ms | 103 ms |
| `GET /analytics` | 110 ms | 151 ms |
| `GET /sessions` | 45 ms | 290 ms |
| `GET /tasks` | 4 ms | 13 ms |
| `GET /graph?session_id` | 2.4 ms | 4 ms |
| `GET /tool-calls?session_id` | 1.9 ms | 2.1 ms |
| `GET /timeline?session_id` | 2.6 ms | 5.2 ms |
| `GET /events` | 3.2 ms | 6.3 ms |

One real Claude Code session, observed through hooks on the same machine: 43 events, 8 to 230 ms from the event to its storage. The same session through the log only: 1 to 6.6 s.

**Not measured:** a disk with fsync, a remote server, millions of stored events, many browsers, long running time.
