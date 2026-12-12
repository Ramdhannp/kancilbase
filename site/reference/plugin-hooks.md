# Plugin hook, endpoint, and job registry

The `internal/plugins` package (`hooks.go`) is the registry where plugins register `before*` and
`after*` record hooks. Plugin hooks are Go code inside the binary; the JS hooks in `kb_hooks/` are
unchanged. Both satisfy `records.HookRunner`, so the record service does not know the difference.

## Registering

```go
reg := plugins.NewRegistry()
err := reg.Register("midtrans",
    plugins.Hook{Event: "onRecordBeforeCreate", Collection: "orders", Run: func(ctx context.Context, ev *records.HookEvent) error {
        ev.Record["status"] = "pending"      // before*: may change the data
        return nil
    }},
    plugins.Hook{Event: "onRecordAfterUpdate", Collection: plugins.AllCollections, Order: 10, Run: notify},
)
reg.SetEnabled("midtrans", true)             // a new plugin is DISABLED
```

- `Event` is one of `plugins.Events` (the same six events as JS hooks).
- `Collection` is a collection name or `"*"` (all). Required.
- `Order`: lower first; equal = registration order. The order of plugin names has no effect.
- `Register` is all-or-nothing: one invalid hook (an unknown event, an empty collection, a nil handler,
  a plugin name outside `^[a-z][a-z0-9]*(-[a-z0-9]+)*$` / 40 characters) cancels everything.
- `Unregister(name)` removes a plugin and all its hooks; registering it again makes it disabled again.

## Behaviour

| | `before*` | `after*` |
| --- | --- | --- |
| When | Inside the request transaction, after the rule pre-check | After COMMIT, using the pool |
| `ev.Record` | May be changed (re-validated as trusted server code) | A copy, changes are ignored |
| Error | Stops the chain and cancels the operation (ROLLBACK) | Only logged; later hooks still run |
| Panic | Caught, becomes a 500 error | Caught, logged |

- Only **enabled** plugins run. `SetEnabled` takes effect for the next execution.
- Return a `*records.HookError` (it may be wrapped with `fmt.Errorf("%w")`) to refuse with your own
  status and message (4xx, with `Data`); that message reaches the client. Other errors and panics
  become a 500 with the generic message `hook plugin <name> gagal`; the details are only in the server log.
- Error text that enters the log (and `HookError.Cause`) is masked by `hooks.RedactText`
  (Bearer, JWT, `password|secret|token|api_key = value`). A plugin should still not put credentials
  in error messages.
- Plugin hooks run **before** JS hooks (`plugins.Chain(registry, js)` in `serve`). A plugin
  refusal stops the chain, so JS hooks do not run. For `after*`, every runner is executed.
- The registry is safe for concurrent use (RWMutex); `List()` returns a summary of the hooks (plugin,
  event, collection, order, enabled) in execution order for the admin UI.

## System context

Some record changes are made by the server itself after proving the right outside the user rules.
Currently the only one: `POST /api/collections/{auth}/confirm-verification` changes `verified` to
`true` through `records.Service.UpdateSystem`. It follows the same path as a record `PATCH`, so the
`onRecordBeforeUpdate`/`onRecordAfterUpdate` hooks (plugin and JS) run, files are synchronised, and an
update event enters `_realtime_outbox` (a snapshot without hidden fields, like any other change).

The difference for hooks:

- `ev.System` is `true` (in JS hooks: `e.system`), and `ev.Auth` is empty (`e.auth === null`).
  Do not use `Auth` to decide who the actor is; check `System`.
- The user's `update` rule is not evaluated. System fields such as `verified` may be set.
- The verification token is consumed in the same transaction, **before** the `before*` hooks. A token
  that is not valid never triggers hooks. A `before*` hook that refuses (4xx) cancels the whole
  transaction: `verified` stays `false` and the token is not used up.
- A change through an ordinary `PATCH` always has `System == false`.

## Rollback and access checks

The order of one request (the same as JS hooks, PRD 5.2): login pre-check → the transaction is opened
→ `before*` → INSERT/UPDATE/DELETE with the rule → COMMIT → `after*`.

- **Pre-check.** A rule that requires login refuses anonymous callers with 401 (403 for other
  pre-checks) before the body is read; no hooks run. Update/delete: the row is locked only when it
  passes the rule, so `before*` does not run for a caller without rights. Create: the rule is evaluated
  against the new row, so `before*` may run and then ROLLBACK.
- **The rule judges the final data**, including hook changes. A hook that changes `owner` to someone
  else makes the create rule fail (403) and everything is cancelled.
- **Hook changes are re-validated** as trusted server code: hidden fields may be set, unknown fields
  or invalid values give 400 (`id`, `created_at`, `updated_at` are ignored). A hook's writes are
  cancelled together with the operation.
- **Everything that fails after `before*` cancels the writes of `ev.DB`**: re-validation, the rule,
  uniqueness (for example a duplicate email), foreign keys (deleting a record that is still referenced,
  409), panics, and the error of a later hook. `after*` does not run for a failed operation.
- **`after*` cancels nothing.** The operation is already COMMITted; an error or panic is only logged.
  `after*` writes through `ev.DB` (the pool) are committed per statement, not as one transaction.
- **One failed SQL statement in `before*` aborts the whole transaction** (PostgreSQL behaviour), unlike
  `$app.db()` in JS, which uses a SAVEPOINT per statement. To try something that may fail, wrap it in
  `plugins.Scope`:

```go
err := plugins.Scope(ctx, ev.DB, func(db records.DB) error {
    _, err := db.Exec(ctx, `INSERT INTO audit ...`)
    return err
})
// err != nil: only the contents of Scope are cancelled; the hook may continue.
```

  `Scope` uses a SAVEPOINT on the request transaction (`before*`) and opens its own transaction on
  the pool (`after*`). A panic inside `fn` is rolled back and then re-raised.

## Timeout

Every handler runs with a context deadline of `Registry.Timeout` (default `plugins.DefaultTimeout`
= 5 seconds, the same as JS hooks; `0` = default, negative = unlimited). A handler must pass `ctx` to
queries and HTTP calls so it really stops. A handler that ignores `ctx` and finishes after the
timeout is still counted as failed (before*: the operation is cancelled). This matters because
`after*` runs synchronously inside the request: a handler that hangs without a limit holds up the
response, and `before*` holds the transaction and the row lock while it runs.

## Context received by handlers

- `ev.Auth`: the logged-in user's record (nil = anonymous/superuser). `ev.Original`: the row before the
  operation (update/delete). `ev.DB`: the request transaction in `before*`, the pool in `after*`.
- `hooks.MetaFrom(ctx)`: `RequestID` and `Actor` (`superuser`, `<collection>:<id>`, `anon`) to tag notes
  or logs with the request that triggered the hook.

## CRUD coverage

Plugin hooks are called by `records.Service` on the same paths as JS hooks:

| Path | Hooks called |
| --- | --- |
| `POST/PATCH/DELETE /api/collections/<c>/records…` (user, anonymous, superuser) | Yes, all six events |
| Registration through OAuth2 (creating an auth record) | Yes (`Create`) |
| Rule simulation (`…/rules/simulate`) | **No** (side effects outside the database) |
| Invalid data (`400`) | **No** (refused before hooks) |
| The update/delete rule refuses (or the rule is `null`) | **No** (the row is locked only when it passes the rule) |
| The create rule refuses | `before*` **may have run** (the rule is evaluated against the new row in the same transaction), then ROLLBACK; `after*` does not run |
| Cascading deletes through foreign keys (`ON DELETE CASCADE`) | **No** (child rows do not go through `Service`) |
| Internal account updates: email verification, password hash reset/upgrade, marking OAuth as verified | **No** (raw SQL; the same as JS hooks) |
| Raw SQL (`$app.db()`, migrations) | **No** |

## Current limitations

- The registry lives only in memory; the enabled state from `_plugins` is applied by the `Loader` (see "Loading plugins"). Built-in plugins: Midtrans, Xendit, WhatsApp OTP (all disabled until enabled); the guide to writing your own is [plugin-authoring.md](plugin-authoring.md).
- The hook list appears in `GET /api/admin/plugins`.
- This section covers only record hooks; endpoints and jobs are in the next sections, and settings through `plugins.Setting` (see [plugin-authoring.md](plugin-authoring.md)).
- Plugin hooks are not recorded in the JS hook execution log (`_logs`).

# Plugin endpoints

`Registry.RegisterRoutes(name, routes...)` registers endpoints at
`/api/plugins/<plugin-name>/<path>` (PRD 4.6, for example `/api/plugins/midtrans/checkout`). They are
served by `api.Server.Plugins` (in `serve`, the same registry as the hooks).

```go
reg.RegisterRoutes("midtrans",
    plugins.Route{Method: "POST", Path: "checkout", Auth: plugins.AuthUser, Run: checkout},
    plugins.Route{Method: "POST", Path: "callback", Auth: plugins.AuthPublic, Run: callback},
    plugins.Route{Method: "GET", Path: "orders/:id", Auth: plugins.AuthSuperuser, Run: order},
)

func callback(ctx context.Context, r *plugins.Request) (*plugins.Response, error) {
    // r.Body = the original bytes (verify the signature against this, not a re-decoded result)
    if !validSignature(r.Body, r.Header.Get("X-Signature")) {
        return nil, &plugins.Error{Status: 403, Message: "Tanda tangan tidak valid."}
    }
    return plugins.JSONResponse(200, map[string]any{"ok": true}), nil
}
```

## Registration

- `Method`: GET, POST, PUT, PATCH, DELETE (uppercase). `Auth` is **required** and explicit:
  `AuthPublic` (anyone, for example a payment provider's callback), `AuthUser` (must be logged in),
  `AuthSuperuser`. There is no default so no endpoint is open by accident.
- `Path` is relative, with no trailing `/`, at most 200 characters; literal segments
  `[A-Za-z0-9][A-Za-z0-9._~-]*` (no `.`/`..`, spaces, `%`, `?`); parameters `:id` or `{id}` (name
  `[A-Za-z][A-Za-z0-9_]*`, unique within one path).
- All-or-nothing. The same method + path (parameters are treated as equal: `o/:id` = `o/{name}`) in
  the same plugin is refused, including across calls. Different plugins may use the same path.
- A new plugin is disabled. `Unregister` removes its hooks and endpoints. `Routes()` returns the
  list for the admin UI (plugin, method, full path, auth, enabled).

## Matching

- A literal segment wins over a parameter (`orders/export` beats `orders/:id`); equal strength =
  registration order. `HEAD` is served by the GET route.
- Parameters are taken from the escaped path, so `%2F` stays inside a single parameter
  (`orders/A%2FB` → `id = "A/B"`).
- **A plugin that does not exist, is disabled, or whose path does not match → exactly the same 404**,
  so outsiders cannot learn which plugins are installed. A matching path with the wrong method → a
  JSON 405 with an `Allow` header (only for an enabled plugin).
- `/api/plugins`, `/api/plugins/`, and `/api/plugins/<name>` without a path → a JSON 404.

## Access and the request

- The session is read once: an invalid/expired token is always 401, also on public endpoints.
  `AuthUser`: anonymous 401. `AuthSuperuser`: anonymous 401, a regular user 403. The logic is the
  same as JS routes (`requireRouteAuth`).
- `Request`: `Method`, `Path` (relative, decoded), `Params`, `Query`, `Header`, `Body` (raw, at most
  1 MiB, more → 413 before the handler), `Auth`, `Superuser`, `DB` (the application pool), `RemoteIP`
  (the connection's peer address, the key for rate limiters), `Env` (`dev` or `production`), and
  `Records` (`plugins.RecordAccess`: `View` reads a record as the caller under its view rule,
  `SetFields` changes a record through the system update path so hooks and realtime run).
  `plugins.Error` has `RetryAfter` for the `Retry-After` header on 429/503.
  `hooks.MetaFrom(ctx)` gives the request id and the actor.

## Responses and errors

- `JSONResponse(status, v)`, `TextResponse(status, s)`, or `&Response{Raw: …}` (default
  `application/octet-stream`). Status 0 = 200, or 204 when there is no content (`nil` is also 204).
- JSON responses are filtered of internal columns (`password_hash`, `*_token_hash`, `code_verifier`),
  the same as JS routes. The headers `Content-Length`, `Transfer-Encoding`, `Connection`, `Upgrade`
  from a plugin are ignored.
- A `*plugins.Error{Status 4xx, Message, Data}` (it may be wrapped) reaches the client (data is
  filtered). Other errors, 5xx statuses, panics, and exceeding the timeout (`Registry.Timeout`,
  default 5 seconds; handlers must respect `ctx`) become a generic 500 `Terjadi kesalahan di plugin <name>.`;
  the details are only in the log, masked by `hooks.RedactText`.

## Reserved namespace

`/api/plugins` is added to `hooks.ReservedPrefixes`: a JS `routerAdd` under that prefix is ignored and
shows up as a `reserved_route` conflict in the admin UI (other prefixes such as `/api/plugins-other`
stay free).

## Current limitations

- The registry lives only in memory; the enabled state from `_plugins` is applied by the `Loader`. The
  built-in payment and OTP plugins register endpoints (see [Midtrans](plugin-midtrans.md), [Xendit](plugin-xendit.md), [WhatsApp OTP](plugin-otp-whatsapp.md)).
- The endpoint list appears in `GET /api/admin/plugins`; there is no per-request log in `_logs` yet.
- There is no rate limiting yet; public handlers (for example OTP) must limit themselves.

# Scheduled plugin jobs

`Registry.RegisterJobs(name, jobs...)` registers a plugin's cron jobs, and `plugins.Scheduler`
runs them every minute.

```go
reg.RegisterJobs("midtrans",
    plugins.Job{Name: "cek-pembayaran", Schedule: "*/5 * * * *", Run: func(ctx context.Context, j *plugins.JobContext) error {
        j.Log("checking pending payments")
        _, err := j.DB.Exec(ctx, `UPDATE _payment_transactions SET status = 'expired' WHERE status = 'pending' AND created_at < now() - interval '1 day'`)
        return err
    }},
)
// serve: go (&plugins.Scheduler{Registry: reg, Pool: pool, Logger: log}).Run(ctx)
```

## Registration

- `Name`: lowercase letters, digits, hyphens (`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`, at most 60), unique per
  plugin. The name in the history and the admin UI: **`plugin:<plugin>/<job>`** (`plugins.JobName`).
- `Schedule`: a 5-field cron (minute hour day-of-month month day-of-week, **UTC**) or a macro
  `@hourly`, `@daily`, … The syntax is the same as JS `cronAdd` (`hooks.ParseCron`). A schedule that
  cannot be parsed refuses the registration (wrong Go code is caught at start, not silently skipped).
- All-or-nothing, including duplicates across calls. A new plugin is disabled; `Unregister` removes
  its hooks, endpoints, and jobs. `Jobs()` returns the list for the admin UI.
- A JS job whose name starts with `plugin:` is reserved: it is ignored and shows up as a
  `reserved_cron` conflict, so it cannot clash with plugin job history or locks.

## Execution

It uses the same engine as JS jobs (`hooks.Scheduler.RunExternal`), so the behaviour is the same:

- Only **enabled** plugins are scheduled; a disabled one leaves no trace in the history.
- **Safe with many instances**: one schedule (job + minute) is claimed through a `_cron_runs` row; other
  instances get `claimed` and do not run it.
- **No overlap**: an advisory lock per job; the next schedule while the job is still running is recorded
  as `skipped`, also for "Run now".
- The handler runs in **one transaction** (`JobContext.DB`): COMMIT on success, ROLLBACK on an error or
  panic. Calls to outside services should be idempotent because the transaction can be cancelled.
- A timeout of `Scheduler.Timeout` (default 60 seconds) as the context deadline; a handler that ignores
  ctx and finishes late is still counted as failed (ROLLBACK). A job whose duration approaches the
  interval between schedules gets a warning in the history.
- Errors and output (`JobContext.Log`) are masked by `hooks.RedactText` before entering the history/log.
- The `_cron_runs` history is cleaned every hour (default 7 days), the same as JS jobs; it appears in
  the admin hooks list (`cronRuns`) under its full name.
- `Scheduler.RunNow(ctx, plugin, job)` for "Run now": `ErrJobNotFound`, `ErrPluginDisabled` (a
  disabled plugin cannot be run manually), and the result is recorded as `manual`.
- `Scheduler` is always started by `serve` (it does not depend on the `kb_hooks` folder).

## Anti-duplication: three layers

A job must never run twice, whether across instances, across schedules, or after a crash:

1. **A claim per schedule.** One schedule (job name + minute) is claimed with `INSERT … ON CONFLICT DO NOTHING`
   in `_cron_runs (job, scheduled_at)`. Many instances ticking in the same minute: one runs it, the rest
   get `claimed`. A restart in the same minute does not repeat a schedule that was already claimed. A
   failed job is not retried automatically in that minute (the next schedule runs normally).
2. **An advisory lock per job** (class `0x6b63`, `hashtext(job name)`) held by the job's transaction: a
   slow job does not overlap with the next schedule (`skipped`), also for "Run now". The lock is released
   automatically with the transaction, so a dead process leaves no lock behind.
3. **Orphan row cleanup.** A process that dies in the middle of a job leaves a `running` row in the
   history. Every 5 minutes (`hooks.ReapEvery`) the scheduler marks as `error` the `running` rows older
   than `StaleAfter` (default 5 minutes) **and** no longer held by anyone (their lock can be taken). A job
   that is still running holds the lock so it is not touched. This applies to JS and plugin jobs. An
   orphan row never blocks the next schedule; this only tidies the history.

### For plugin code

- **`JobContext.Key()`**: the idempotency key of one execution (`plugin:<plugin>/<job>@<UTC minute>`).
  The same for all instances and retries of the same schedule; unique for every "Run now". Use it as an
  `Idempotency-Key` towards outside services: the job transaction can be ROLLBACKed (error, timeout)
  while the outside call has already happened.
- **`plugins.TryLock(ctx, db, name)` / `plugins.Lock(ctx, db, name)`**: a named advisory lock across
  instances (class `0x6b70`, separate from the cron lock) to prevent the same work from being processed
  twice from different paths, for example a reconciliation job and a payment callback for the same order:

  ```go
  ok, err := plugins.TryLock(ctx, j.DB, "midtrans:order:"+orderID)
  if err != nil || !ok {
      return err // being processed by another path; skip
  }
  ```

  The lock is held until the transaction ends (there is no `Unlock`), so it is only valid on `ev.DB`
  (`before*`), `JobContext.DB`, or inside `plugins.Scope`. On the pool (`after*`) it returns
  `ErrLockNeedsTransaction`, because the lock is released at the end of the statement. Use `TryLock` in
  `before*` hooks (waiting holds up the request transaction); `Lock` waits until the lock is released or
  `ctx` runs out. Prefix the lock name with the plugin name.
- Effects outside the database are not ROLLBACKed, and the schedule claim does not protect against a job
  that is ROLLBACKed and then run again manually: make outside effects idempotent.

## Admin API: list and toggle

Superusers only (under `/api/admin/`; no session gives 401, a regular user 401/403).

`GET /api/admin/plugins` → `{ "items": [...] }` sorted by name. One item merges the `_plugins` row with
the code registered in this binary:

| Field | Contents |
| --- | --- |
| `name`, `version`, `installedAt`, `updatedAt` | From `_plugins` (`version` empty and the times `null` when there is no row yet). |
| `title`, `description`, `author`, `official` | From `Registry.Describe(name, plugins.Meta{…})`; `title` falls back to `name` when not described. |
| `installed` / `loaded` | A row exists in `_plugins` / its code is registered in this binary. |
| `enabled` / `active` | The state stored in the database / the state on this instance. They differ briefly when another instance changed it. |
| `config` | `{ "setting_name": true\|false }` = set or not yet. **The value is never sent.** Empty/blank text and `null` = not set; `false` and `0` = set. |
| `settings` | The plugin's settings schema and their status (`key`, `label`, `type`, `required`, `secret`, `envName`, `setInEnv`, `setInDb`, `value` only for non-secret values in the database); an empty array when the plugin has no schema. Secrets are never sent, from the environment or the database. |
| `routes`, `hooks`, `jobs` | The plugin's contributions (method/path/auth, event/collection/order, name/schedule), including those of a disabled plugin; always arrays. |

`PATCH /api/admin/plugins/{name}` with `{ "enabled": true | false }` (only that field; others 400).
The response = the item above + `changed` (the stored state changed) + `impact` (the `routes`,
`hooks`, `jobs` that start or stop applying on this instance; 0 when nothing changes).

`PATCH /api/admin/plugins/{name}/config` changes non-secret settings; secrets only from the environment
(400 `secret_must_be_env`). The details are in [plugin-authoring.md](plugin-authoring.md) ("The settings schema").

- No row in `_plugins` → 404 `plugin_not_found` (registered code does not mean installed).
- Enabling a plugin whose code is not in the binary → 409 `plugin_not_loaded`. Disabling it is allowed.
- The `_plugins` row is locked (`FOR UPDATE`) from reading until COMMIT and the in-memory registry is
  changed while the lock is held, so simultaneous requests are sequenced in both. If the COMMIT fails
  the registry is restored.
- Repeating the same request does not change `updated_at`, but it does bring this instance's registry
  in line with the database if it was behind.
- A change only takes effect on the instance that received it; other instances use the database state
  after the `Loader` checks the database (≤ 15 seconds; see the section on loading plugins).

## Loading plugins and syncing with `_plugins`

A plugin is Go code compiled into the binary (not a file loaded at runtime). A plugin implements
`plugins.Plugin`:

```go
type Plugin interface {
    Manifest() plugins.Manifest        // Name, Version (semver), Meta{Title, Description, Author, Official}
    Register(r *plugins.Registry) error // Register / RegisterRoutes / RegisterJobs
}
```

Built-in plugins are registered in `builtinPlugins()` (`internal/cli/plugins.go`) and loaded when
`serve` starts through `Registry.Load`:

- The manifest is checked (the name = the `_plugins.name` format, a semver version, a required title),
  then `Register` is called. **All-or-nothing**: if anything fails, including a panic in `Register`, no
  hook, endpoint, or job is left. A name that is already loaded is refused without touching the existing
  plugin (the name is reserved atomically, so with simultaneous `Load` calls for the same name only one succeeds).
- A plugin that fails to load is logged and skipped; other plugins keep running and the server still starts.

`plugins.Loader` syncs the in-memory registry with the `_plugins` table:

| Situation | Treatment |
| --- | --- |
| A plugin is loaded, no row yet | A **disabled** row is created (`INSERT … ON CONFLICT DO NOTHING`, safe when several instances start together). |
| A row exists | The enabled state from the database is applied to this instance's registry. `config` is not touched. |
| The code version is newer than the recorded version | The version is raised (`updated_at` too). An older code version (an old instance during a rolling deploy) does **not** lower it. Comparison: the `major.minor.patch` core as numbers, a release is newer than a prerelease, `+…` builds are ignored. |
| A row with no code in this binary | Left as it is and logged as a warning; the admin shows `loaded:false` and it can be disabled. |
| A plugin registered directly through `Register*` without `Load` | Not managed by the Loader (no version): not installed in `_plugins`. |

- One `Sync` round = one transaction with the rows locked (`FOR UPDATE`), so it cannot overwrite a
  `PATCH /api/admin/plugins/{name}` in progress; the registry is only changed after COMMIT.
- At start, `serve` runs `Sync` once (a 10 second limit) before serving requests, then `Loader.Run`
  checks the database every 15 seconds so changes from other instances take effect here (enabling/
  disabling through any instance reaches every instance within ≤ 15 seconds).
- If the database is unreachable at start, the server keeps running and plugins stay **disabled** (the
  safe default) until the next round succeeds. A failure midway does not change the in-memory state.

## Current limitations

- Built-in plugins: Midtrans, Xendit, and WhatsApp OTP (`builtinPlugins()`). There is no admin endpoint
  yet for "Run now" of plugin jobs (the endpoint `POST /api/admin/hooks/cron/{name}/run` is only for JS jobs).
- Schedules are always UTC with one-minute resolution; jobs missed while every instance was down are not caught up.
