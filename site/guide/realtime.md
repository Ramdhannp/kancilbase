# Realtime

Realtime uses **Server-Sent Events (SSE)**: a one-way HTTP connection that stays open and pushes
record changes as they happen. There are no WebSockets and no extra services: a change is written
to an outbox table in Postgres in the same transaction as the data change, then broadcast through
`LISTEN/NOTIFY`. Because the outbox lives in the database, events can still be replayed after a
server restart or when a client moves to another instance.

## Subscribing

```bash
curl -N "http://localhost:8090/api/realtime?topics=posts" -H "Authorization: Bearer $USER_TOKEN"
```

```text
retry: 2191
event: connect
data: {"clientId":"rt_6c63134c0db539aa4f892f0e","heartbeatMs":25000,"topics":["posts"]}

id: 4
event: posts
data: {"action":"create","collection":"posts","record":{"created_at":"…","id":"4ff89c52-…","owner":"4a8d147c-…","status":"published","title":"Realtime","updated_at":"…","views":null}}
```

- **Topics**: `<collection>` (every change in that collection) or `<collection>/<id>` (one record),
  comma-separated in `?topics=`. At most 25 topics per connection. Internal collections (`_…`)
  and unknown ones are refused.
- **Events**: the event name is the collection name, and `data` holds `action` (`create`,
  `update`, or `delete`), `collection`, and `record`. The SSE `id:` line is the outbox id, used to
  resume a stream. `delete` carries the record's last content. Other events: `connect` (first),
  `reset`, `disconnect`, and the comment `: ping` as a heartbeat.
- **Auth**: use the `Authorization: Bearer …` header. A browser `EventSource` cannot send headers,
  so there the token goes in `?token=…` (KancilBase's request log only records the path; check your
  proxy's logs, see [Auth security notes](/guide/auth#security-notes)). Without a token the
  connection is anonymous and only receives events that pass the anonymous rules.

## Who receives what

An event is only sent to clients that **pass the collection's `view` rule** (evaluated against the
record data in that event). Superusers receive everything. `hidden` fields and `password_hash` are
**never** in an event, and file fields carry only the file id, not a URL.

Subscribing to `<collection>/<id>` follows `view` as well: a record the caller may not see is
answered `404` on connect. A collection whose rule reads a `hidden` field can only be broadcast to
superusers (other subscriptions are refused with `403` `realtime_hidden_rule`).

## Disconnects and reconnecting

- The server sends `retry:` (a random 1.5–4.5 seconds) so thousands of clients that drop together
  do not all return at once.
- When reconnecting with `Last-Event-ID` (sent by `EventSource` automatically, or
  `?lastEventId=`), the server replays the missed events from the outbox (marked
  `"replay": true`) and then continues live.
- The replay window is the **outbox TTL: 5 minutes** by default (`KANCIL_REALTIME_OUTBOX_TTL`). If
  the client was away longer, or missed more than 1000 events, the server sends a `reset` event:
  **reload your data over REST**.
- The stream is tied to the login session: it is closed with `disconnect` (`token_expired`)
  exactly when the access token expires (15 minutes) and (`session_revoked`) when the session is
  revoked. The client must refresh the token and open a new connection. The SDK does this
  automatically.
- A non-`200` response when connecting (401, 403, 429) ends the browser's built-in `EventSource`
  for good; the client has to open a new connection itself.

## Limits

| Limit | Default | Setting |
| --- | --- | --- |
| Topics per connection | 25 | `--realtime-max-topics` / `KANCIL_REALTIME_MAX_TOPICS` |
| Anonymous connections per instance | 1000 | `--realtime-anon-max` / `KANCIL_REALTIME_ANON_MAX` |
| Anonymous connections per IP address | 20 | `--realtime-anon-per-ip` / `KANCIL_REALTIME_ANON_PER_IP` |
| Event age in the outbox (replay window) | 5 minutes | `--realtime-outbox-ttl` / `KANCIL_REALTIME_OUTBOX_TTL` |

Anonymous limits are counted per instance. Behind a proxy, set `KANCIL_TRUSTED_PROXIES` so the
per-IP limit uses the real client address.

## From JavaScript

With the [JS SDK](/guide/sdk), reconnecting, `Last-Event-ID`, token refresh, and `reset` are
handled for you:

```ts
const off = pb.collection("posts").subscribe("*", (e) => {
  console.log(e.action, e.record.id, e.replay ? "(replayed)" : "");
}, { onReset: () => reloadPosts() });
```

## Performance cost

The outbox means every `create`/`update`/`delete` writes one extra row (and one `NOTIFY`) in the
same transaction. In the synthetic load test (small creates with no other work), the outbox
lowered write throughput by about **22.5%** compared with no outbox, above the 10% target in the
plan. The light optimisations tried (a `NOTIFY` per statement, an index review) did not reach the
target without changing replay semantics, so this trade-off stands. On real workloads the
percentage is likely smaller because writes are only part of a request's work. The numbers and the
full analysis are in
[`bench/RESULTS.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/RESULTS.md#analisis-overhead-outbox-247)
(issue #247; the document is in Indonesian).

## Full reference

- [Realtime SSE channel](/reference/realtime-sse): every event, outbox retention and the
  watermark, sensitive fields, connection limits.
- [Realtime outbox schema](/reference/realtime-schema): the `_realtime_outbox` and
  `_realtime_connections` tables.
