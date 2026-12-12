# Realtime (SSE) schema and its migration

System migration `internal/migrate/system/0005_realtime.sql`. The table shape is locked by
`TestRealtimeSchemaShape` (`internal/migrate/realtime_test.go`): changing a column or an index
means updating that test, this document, and PRD 6.1.

## `_realtime_outbox` — event snapshots

| Column | Type | Notes |
| --- | --- | --- |
| `id` | `bigserial` PK | Increases monotonically; used as the SSE event id and `Last-Event-ID`. The `NOTIFY` payload contains only this id. |
| `collection` | `text` | Source collection; follows a collection rename and is deleted when the collection is deleted. |
| `record_id` | `uuid` | A logical reference (no FK) so a `delete` event stays valid after its row is gone. |
| `action` | `text` | `create` / `update` / `delete` (CHECK). |
| `data` | `jsonb` | An object (CHECK). The snapshot is already filtered by the serializer: no `password_hash`, tokens, or hidden fields. A `file` field contains only the file id, never a URL/token (`TestRealtimeSnapshotCarriesOnlyFileID`). |
| `created_at` | `timestamptz` | The basis of the cleanup job's TTL (about 5 minutes). |

Written in the same transaction as the record change (for `delete`: before the row is removed).
The `_realtime_outbox_notify` trigger sends `pg_notify('kancil_events', id)` in that transaction,
so the `NOTIFY` is only delivered when the `COMMIT` succeeds. Indexes: `created_at` (TTL cleanup)
and `(collection, record_id, id)` (per-record replay and the end of a record topic).

## `_realtime_connections` — a mirror of active SSE connections

Fan-out stays in memory per instance; this table is only a mirror for the admin UI across
instances. It is updated on connect, on a topic change, and on every heartbeat; rows whose
`last_heartbeat_at` is stale (a dead instance) are cleaned up.

| Column | Type | Notes |
| --- | --- | --- |
| `id` | `text` PK | The connection id. |
| `instance` | `text` | The instance that owns the connection. |
| `auth_collection`, `auth_id` | `text`, `uuid` | The subscriber's auth context; NULL = anonymous. `auth_id` requires `auth_collection`. |
| `superuser` | `boolean` | Superusers have no auth record. |
| `topics` | `text[]` | `posts` or `posts/<id>`; the count limit is enforced by the broker, not the database. |
| `ip`, `user_agent` | `text` | Connection information. |
| `connected_at`, `last_event_at`, `last_heartbeat_at` | `timestamptz` | |
| `events_sent` | `bigint` | |

Indexes: `instance` and `last_heartbeat_at` (cleanup of stale connections).

## Differences from the PRD

- `_realtime_outbox.id` is a `bigserial`, not a `uuid` as in PRD 6.1: SSE event ids must be ordered so
  `Last-Event-ID` and replay (`id > $1`) are correct, and random uuids are not ordered.
- `_realtime_connections` is not in the PRD; it was added for the admin Realtime page (the list of
  active subscriptions, heartbeat status) without relying on the memory of one instance.
- Per-event statistics (group count, sent, filtered) are not stored; they are in-memory counts per
  instance (`Broker.Stats`).
