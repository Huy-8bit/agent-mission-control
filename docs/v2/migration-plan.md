# Migration from V1

| Step | What happens | Way back |
| --- | --- | --- |
| Backup | `docker compose exec -T db sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > backups/before-v2.dump` | |
| `0005_collaboration.sql` | Runs at the start of the server, in one transaction. Adds tables and columns; deletes nothing. Message state `SENT` becomes `DELIVERED` | Restore the backup and start the old version |
| Volume for files | `files`, new and empty | Can stay |
| Server and collector | Update together: the collector must know files and live messages. An older collector still works, without them | Old binaries |
| Browser | Old addresses redirect. Filters in links keep working | |

Tasks guessed from sessions stay in the database and move out of the default view. Nothing is archived or confirmed automatically.

Tried on a copy of a real installation on 2026-12-26 (about 172,000 events, 49,000 tool calls, 180 tasks): the migration took 0.3 s and all rows were kept.

Done on the live installation the same day. The backup is `backups/before-v2-20261226.dump`, the old server image is `amc-server:before-v2`.
