# Realtime SSE channel

`GET /api/realtime?topics=posts,posts/<uuid>` opens a `text/event-stream`. A topic is
`<collection>` (all changes) or `<collection>/<uuid>` (one record); at most 25 topics per
connection (see "Topic limit per connection"). Internal collections (`_*`) and unknown collections
are refused. Browsers cannot send headers on `EventSource`, so the token may go in `?token=` (it is
not recorded in `_logs`).

## Events

| Event | Contents |
| --- | --- |
| `connect` | First; `clientId`, `topics`, `heartbeatMs`. Preceded by `retry:` (the reconnect delay). |
| `<collection>` | A record change; `id` = the `_realtime_outbox` id. Sent only to clients that pass the `view` rule. |
| `reset` | After reconnecting with `Last-Event-ID`: some events were purged, reload the data. |
| `disconnect` | The server ends the stream; `reason` below. |
| `: ping` | A heartbeat comment every interval. |

### The delete event

`action: "delete"` carries the record's **last content**: the row returned by `DELETE ... RETURNING`
in the same transaction (so changes made by `before*` hooks are included and `after*` hooks receive
the same data), filtered like any other event (no hidden fields, `password_hash` is never present,
file fields carry only `file_id`). Its shape equals the last REST response before the record was
deleted. A delete that fails (still referenced by another record, refused by a rule or a `before`
hook) rolls the transaction back so no event is produced. The `view` rule is evaluated against that
last content. A delete done with raw SQL inside a hook (`$app.db().exec`) does not go through the
record path, so it produces no event.

`disconnect.reason`: `record_deleted` (every topic was a deleted record), `slow` (the queue is
full), `token_expired`, `session_revoked`.

## A stream is tied to a session

The identity is taken when connecting. So that an old connection does not keep receiving data with
rights that have been revoked, a stream opened with an access token ends with `disconnect`:

- `token_expired`: exactly when the access token expires (15 minutes). The client refreshes the
  token and opens a new stream; `EventSource` cannot do this by itself because its URL stays the
  same, so the SDK has to recreate the connection. Carry `Last-Event-ID`/`?lastEventId=` so missed
  events are replayed.
- `session_revoked`: the session was revoked (logout, "sign out of all devices"), expired, or the
  account was deleted. It is checked on every heartbeat (30 seconds by default), so at most one
  interval after the event.

Anonymous streams are not tied to anything. A transient database error while checking the session
does not drop the stream.

## Single-record topics (`posts/<uuid>`)

- On connect the record must exist and pass the caller's `view` rule; otherwise → 404 (the same as
  a record `GET`, so the existence of a record the caller may not see does not leak).
- Every change to that record is sent when it passes the `view` rule against the event snapshot.
  The delete event carries the record's last content.
- After a delete event the topic is released. A connection with no other topic is closed with
  `disconnect` `record_deleted`; a connection with other topics (for example its collection) keeps going.
- A record deleted **while the client was disconnected**: reconnecting with `Last-Event-ID` (or
  `?lastEventId=`) is not answered 404. While its delete event is still in the outbox, newer than
  `Last-Event-ID`, and its snapshot passes that client's `view` rule, the connection is accepted,
  the delete event is replayed (`replay: true`), and then the stream is closed with `record_deleted`.
  Without `Last-Event-ID`, or if the client already received its delete, or the snapshot may not be
  seen by the client → 404.

## Access filter on broadcasts

An event is sent to a client only when the collection's `view` rule lets it through, evaluated
against the event snapshot (for delete too) once per auth-context group. Simple rules are
evaluated in memory, the rest (relations, json) through a query with the same SQL compiler as
REST. Superusers receive every event; an anonymous caller never matches a rule that compares
`@request.auth.*`. A failure to evaluate means not sent.

**A rule that reads a hidden field** (for example `secret != "x"`) cannot be evaluated because hidden
fields are never in the snapshot (PRD 2.2). Evaluating it against the snapshot gives a different
answer than REST and, for a negation, would expose events of records REST hides. So a collection
with such a rule can only be broadcast to superusers: other users' subscriptions are refused `403`
(`code: realtime_hidden_rule`, `fields` holds the field names), and a stream that is already open
receives nothing after the rule changes. A hidden field used through a relation (`owner.secret`) is
evaluated from the database, not the snapshot, so it is unaffected.

## Reconnecting and recovering subscriptions

The server does not store subscriptions: the topics are in the URL (`?topics=`), so reconnecting to
the same URL restores the subscription with no extra step. What makes it smooth:

- **`retry:`** at the start of the stream tells `EventSource` how long to wait. The value is random
  1.5–4.5 s per connection (centred on 3 s) so thousands of clients that drop at once (a server
  restart) do not come back simultaneously.
- **`Last-Event-ID`** is sent automatically by `EventSource` (or `?lastEventId=`). The server replays
  missed events from `_realtime_outbox`, ordered by id, only those that match the topics and pass the
  `view` rule **now** (not when the event happened), marked `"replay": true`, then continues live
  without duplicates. The outbox is in Postgres, so replay still works after a server restart or a
  move to another instance.
- **`reset`** (`reason: replay_incomplete`) when replay cannot be complete: `Last-Event-ID` is older
  than the **purge watermark** (later events were already purged, see below), its id was never issued
  by the server (for example the outbox was restored from a backup), or more than 1000 events were
  missed (the replay limit; the first 1000 are still sent). The client reloads its data. Events that
  still exist are sent before `reset`. After the limit is passed, reconnecting again from the last id
  received delivers the rest.
- **`disconnect`** gives a reason before the stream closes (`shutdown` when the server stops, `slow`,
  `token_expired`, `session_revoked`, `record_deleted`).

What the client must handle:

- `EventSource` only reconnects automatically when the connection drops. A **non-200** response (401
  expired token, 403, 429 anonymous connection limit) ends the `EventSource` for good: the client has
  to open a new connection itself, with a new token and a delay that uses `Retry-After`. The same
  applies after a `disconnect` with `token_expired` or `session_revoked`.
- `Last-Event-ID` only advances when the client receives an event. A quiet subscription (or one whose
  events are mostly filtered out by rules) may reconnect with an id whose row has been purged: the
  result is `reset`, not silent data loss.
- An event that COMMITs late with an id lower than one the client already received, right when the
  connection drops, is not replayed (replay uses `id > Last-Event-ID`); this window is narrow and
  `reset` does not cover it. An application that must not miss a single event should reload its data
  after every reconnect.

## Outbox retention and the watermark

`_realtime_outbox` rows are purged by the housekeeping job (it runs in `kancil serve`/`dev`, one
instance per round through an advisory lock) when older than the **5 minute TTL**, in batches of
1,000 rows. That is also the replay window: a client disconnected for longer than the TTL receives `reset`.

| Setting | Default | Description |
|---|---|---|
| `--realtime-outbox-ttl` / `KANCIL_REALTIME_OUTBOX_TTL` | `5m` | Age of an outbox row (a Go duration: `90s`, `10m`). Raise it if clients are often disconnected for long. |
| `--housekeeping-interval` / `KANCIL_HOUSEKEEPING_INTERVAL` | `10m` | Interval between housekeeping rounds. The real replay window = the TTL up to the TTL + interval. |

Every purge batch raises the **watermark** (`_settings`, key `realtime.outbox_purged_through`, the
highest outbox id ever deleted) in the same transaction as the deletion. Replay is complete when
`Last-Event-ID` ≥ the watermark (every later event still exists) and ≤ the highest id the outbox
sequence ever issued. So a client whose last id is exactly at the watermark, or newer, is still
replayed in full even though its own row has been purged, while a client with an id before the
watermark receives `reset`.

## Topic limit per connection

One connection may subscribe to at most **25 topics** (the default). The same topic written twice
counts once; superusers are not exempt. Exceeding it is answered `400` before the stream opens and
before anything is recorded in `_realtime_connections`:

```json
{ "message": "Maksimal 25 topik per koneksi (minta 26 atau lebih).",
  "data": { "code": "realtime_topic_limit", "limit": 25, "topics": "…" } }
```

(The `message` text is Indonesian: "At most 25 topics per connection (requested 26 or more).")

The "requested" number stops at the limit + 1: a very long list is not examined in full. A client that
needs more should open several connections (anonymous connections have their own limit, see below)
or subscribe to collection topics instead of one record at a time. Set it with
`--realtime-max-topics` / `KANCIL_REALTIME_MAX_TOPICS` (0 = default, negative = unlimited;
unlimited lets one connection cost as many rights checks as it has topics, so be careful on a
public server).

## Sensitive fields are never broadcast

Three layers, earliest first:

1. **When the event is written.** `records.Snapshot` only carries fields that are not hidden, and the
   row read for the event does not include hidden columns (`password_hash` on auth collections,
   user-created fields with `hidden: true`). Those values never enter `_realtime_outbox.data`.
2. **When the schema changes.** Old outbox rows were written with the schema of that time, so when a
   field is later hidden, deleted, or renamed, its value is removed from every row of that collection
   (in the same transaction as the schema change; `PATCH`/`DELETE .../fields/{field}` and migration
   files). A renamed field follows the new name; a collection renamed or deleted by a migration file
   carries/drops its rows just like through the API. Adding a field with the same name again does not
   revive old values. A dry run changes nothing.
3. **When sending.** A client only receives an event when it passes the `view` rule, and a collection
   whose rule uses a hidden field can only be broadcast to superusers (the section above).

A field that changes from hidden to visible does not backfill old rows: old events stay without that
field, new events carry it.

## Anonymous connection limit

A connection without login has no identity that can be revoked, yet it uses a goroutine, a queue,
and heartbeat writes to `_realtime_connections` like any other connection. So it is limited per
instance (default 1000) and per address (default 20). Exceeding it is answered `429`
(`Retry-After: 30`, `data.code = realtime_anon_limit`, `data.perIp`, `data.limit`) before anything
is recorded; closing a connection frees its slot. Logged-in users and superusers are not counted and
not limited.

Set them with `--realtime-anon-max` / `KANCIL_REALTIME_ANON_MAX` and `--realtime-anon-per-ip` /
`KANCIL_REALTIME_ANON_PER_IP` (0 = default, negative = unlimited). The address used is the direct
connection address; `X-Forwarded-For` is only trusted from proxies registered in
`KANCIL_TRUSTED_PROXIES` (see [proxy.md](https://github.com/Ramdhannp/kancilbase/blob/develop/docs/proxy.md)),
because that header can be filled in by the client. **Behind a proxy/load balancer that is not yet
registered, all clients appear as one address: register the proxy, or raise the per-address limit
(or use `-1`) and rely on the total limit.** Limits are counted per instance, not globally. The V03-10
load test (1,000 connections from one machine) needs both raised.
