# Request logs and `GET /api/admin/logs`

KancilBase records important requests in the `_logs` table (one table for every system log) and
provides a read endpoint for superusers. `_logs` retention is set with
`PATCH /api/admin/settings/logs` (`retentionDays`, 30 days by default); see also
[Housekeeping](housekeeping.md).

## What is recorded

An entry with `data.kind = "http"` for:

| Request | `data.action` |
|---|---|
| `POST`/`PATCH`/`DELETE` to `/api/collections/*`, `/api/files`, `/api/files/*`, `/api/admin/*` | `http.write` |
| `POST …/auth-with-password` and `…/auth-with-oauth2-code` (successful or not) | `auth.login` (`data.outcome` = `success` / `failure`) |
| The OAuth2 callback (`/api/oauth2-redirect`, any method) | `auth.oauth_callback` |
| A `5xx` response on any path and method | `http.error` (when it is none of the above) |

A plain `GET` is not recorded. The columns filled: `level` (`info` < 400, `warn` 4xx, `error` 5xx),
`actor_collection` + `actor_id`, `method`, `path`, `status`, `latency_ms`, `ip`, `collection` and
`record_id` (from the path `/api/collections/{c}/records/{id}`), and `data.requestId` (the same as
the `X-Request-Id` header). The actor: a superuser = `_superusers`, a user = the name of their auth
collection, anonymous = empty; on a successful login the actor is the account that just signed in.

**Never stored**: the body, any header (including `Authorization`), the query string (`?token=`,
an OAuth `?code=`, and so on), passwords, tokens, or refresh tokens. The middleware reads none of
them; `path` is the path only. The email used to log in is not recorded.

## Asynchronous writing

Requests do not wait for the database: an entry goes into a bounded queue (2048) and a worker writes
it in batches (one `INSERT … unnest` per batch). When the queue is full, entries are **dropped** (the
request is still served) and the count is reported in the `slog` log (`log request dibuang karena
antrean penuh`, field `dibuang`). At shutdown the rest of the queue is written before the database
connection closes. Request logs depend on the [client address](proxy.md): set
`KANCIL_TRUSTED_PROXIES` behind a proxy so the `ip` column is correct.

Overhead on the request path (the benchmark `go test ./internal/api -run '^$' -bench RequestLog -benchmem`,
without database writes, the baseline already using `httptest`): a recorded write request ≈ +4 µs
and +20 allocations per request; an unrecorded `GET` request ≈ +0.7 µs and +5 allocations.

## The shape of `data.kind` / `data.action`

Every `_logs` entry that has `data` carries `data.kind` (the group) and `data.action` (the action).
Older writers only gained `action`; existing `kind` values did not change.

| `kind` | `action` | Writer |
|---|---|---|
| `http` | `http.write`, `http.error`, `auth.login`, `auth.oauth_callback` | the request middleware |
| `admin` | `superuser.create`, `settings.logs.update`, … | admin management actions |
| `email` | `email.test`, `password.reset`, … | sending email |
| `file` | `file.delete`, `file.cleanup`, `file.attach_override`, … | files |
| `housekeeping` | `housekeeping.sweep` | periodic cleanup |
| `rule_change` | `rule.change` | rule changes (admin and migrations) |
| `rule_overwritten` | `rule.overwrite` | a migration overwrites a rule |
| `schema_lock_change` | `schema.lock.change` | the production schema permission |
| `hook_exec` | `hook.exec` | the execution of a failed hook |

Old entries (written before `action` was standardised) are mapped when read: the endpoint fills
`action` from their `kind` for the last four kinds.

## `GET /api/admin/logs`

Superusers only (`401` without a session, `403` for a regular user). Newest first
(`created_at DESC, id DESC`), paginated on the server.

| Parameter | Meaning |
|---|---|
| `level` | `info`, `warn`, `error`; several may be comma-separated |
| `kind` | the `data.kind` value, several allowed (`http,admin`) |
| `actor` | the actor's id (uuid), the actor's collection name (`_superusers`, `users`), or `collection:id` |
| `status` | a code (`404`) or a class (`5xx`); several allowed (`5xx,404`) |
| `from`, `to` | RFC 3339 or `YYYY-MM-DD`; a date-form `to` covers that whole day; `to` must not be before `from` |
| `q` | a case-insensitive search in the message, path, IP, collection, action, and request id (at most 200 characters; `%` and `_` are searched literally) |
| `page`, `perPage` | defaults 1 and 50; `perPage` is capped at 200 |

Response: `{page, perPage, totalItems, totalPages, items: [{id, createdAt, level, message, kind, action, collection, recordId, actorCollection, actorId, method, path, status, latencyMs, ip, requestId, data}]}`.
An invalid filter value is answered `400` with the field name in `data`.
