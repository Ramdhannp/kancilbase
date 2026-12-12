# Writing Go plugins

A guide to building a KancilBase plugin from scratch, with one complete example: **`slug-artikel`**,
a small plugin that fills the `slug` column from `judul` before an `artikel` record is stored. The
code is in
[`internal/plugins/examples/slugartikel`](https://github.com/Ramdhannp/kancilbase/blob/develop/internal/plugins/examples/slugartikel/slugartikel.go)
and is fully tested (`slugartikel_test.go`), so the snippets below are taken from compiled code
(abridged parts are marked `…`). The example plugin is **not loaded** by `serve`; the official
plugins (Midtrans, Xendit, WhatsApp OTP) use the same pattern.

Reference by topic: [hooks](plugin-hooks.md) · [endpoints](plugin-hooks.md#plugin-endpoints) ·
[jobs](plugin-hooks.md#scheduled-plugin-jobs) · [loading and toggling](plugin-hooks.md#loading-plugins-and-syncing-with-plugins) ·
[the `_plugins` schema](plugins-schema.md).

## What a plugin is

A plugin is Go code that is **compiled into the binary**. There is no dynamic loading or sandbox:
a plugin runs with the full rights of the server process, so only include code you trust. One
plugin may contribute three things, all optional:

| Contribution | Registered through | Appears as |
| --- | --- | --- |
| Record hooks (`onRecordBefore*`, `onRecordAfter*`) | `Registry.Register` | Runs on collection CRUD |
| Endpoints | `Registry.RegisterRoutes` | `/api/plugins/<name>/<path>` |
| Scheduled jobs | `Registry.RegisterJobs` | `plugin:<name>/<job>` in the job history |

A plugin **starts disabled**. Hooks, endpoints, and jobs only work once an admin enables it
(`PATCH /api/admin/plugins/<name> {"enabled": true}`); a disabled plugin's endpoints answer 404.

## 1. The skeleton: `Manifest` and `Register`

A plugin needs only two methods (`plugins.Plugin`):

```go
const (
	Name    = "slug-artikel" // the URL segment and the key in _plugins
	Version = "0.1.0"
)

func New(o Options) plugins.Plugin { /* … */ }

func (p *plug) Manifest() plugins.Manifest {
	return plugins.Manifest{
		Name: Name, Version: Version,
		Meta: plugins.Meta{Title: "Slug Artikel", Description: "…", Author: "Example"},
	}
}

func (p *plug) Register(r *plugins.Registry) error {
	if err := r.Register(Name,
		plugins.Hook{Event: "onRecordBeforeCreate", Collection: p.col, Run: p.fill},
		plugins.Hook{Event: "onRecordBeforeUpdate", Collection: p.col, Run: p.check},
	); err != nil {
		return err
	}
	if err := r.RegisterRoutes(Name,
		plugins.Route{Method: http.MethodGet, Path: "preview", Auth: plugins.AuthPublic, Run: p.preview},
	); err != nil {
		return err
	}
	return r.RegisterJobs(Name,
		plugins.Job{Name: "laporan", Schedule: "@daily", Run: p.report},
	)
}
```

Manifest rules (checked by `Registry.Load`):

- `Name`: lowercase letters, digits, and `-` (for example `otp-whatsapp`), at most 40 characters, **unique**; it is used in URLs.
- `Version`: semver (`0.1.0`). Raising the version in code automatically raises it in `_plugins` at start (it never goes down).
- `Meta.Title` is required (≤ 80 characters); `Description` ≤ 500, `Author` ≤ 80. They appear in the admin UI.

`Load` is **all-or-nothing**: if `Register` returns an error or panics, no contribution is left and
other plugins are still loaded.

## 2. Hooks: logic when data is stored

```go
func (p *plug) fill(ctx context.Context, ev *records.HookEvent) error {
	if s, _ := ev.Record["slug"].(string); strings.TrimSpace(s) != "" {
		return p.check(ctx, ev) // a slug from the client: only checked
	}
	judul, _ := ev.Record["judul"].(string)
	if strings.TrimSpace(judul) == "" {
		return reject(http.StatusUnprocessableEntity, "judul", "judul wajib diisi untuk membuat slug")
	}
	max, err := maxLength(ctx, ev.DB)
	if err != nil {
		return err
	}
	ev.Record["slug"] = Slugify(judul, max) // before*: ev.Record may be changed
	return nil
}
```

Things to remember:

- **`before*`** runs inside the request transaction, before the record is stored. Change `ev.Record`
  to change the stored data; **return an error to cancel** (ROLLBACK). `ev.DB` is that transaction,
  so your queries are rolled back too.
- **`after*`** runs after COMMIT with `ev.DB` = the pool; an error is only logged and the response
  does not change. Put outward side effects (sending a message, calling an API) here, not in `before*`.
- To refuse with a message for the client, return a `*records.HookError` (a 4xx status, `Message`,
  `Data`). Other errors, panics, and exceeding the 5 second limit become a generic 500
  `hook plugin <name> gagal`; the details are only in the log.
- `Collection` may be `"*"` (`plugins.AllCollections`) for every collection. `Order` sets the order
  among hooks (lower first). Plugin hooks run before JS hooks.
- Hooks are **not** called for raw SQL, `ON DELETE CASCADE`, or data refused by validation (the full
  table is in [plugin-hooks.md](plugin-hooks.md#crud-coverage)).
- The example chooses **not** to regenerate the slug when the title changes so old URLs keep
  working: a behavioural decision like this deserves a place in your plugin's documentation.

## 3. Settings

```go
func maxLength(ctx context.Context, db records.DB) (int, error) {
	v, ok, err := plugins.Setting(ctx, db, Name, "max_length")
	// … empty = default; not a number 10–200 = an ordinary error
}
```

`plugins.Setting` reads **the environment variable first** (`KANCIL_PLUGIN_SLUG_ARTIKEL_MAX_LENGTH`;
`plugins.EnvName` builds the name), then `_plugins.config`. Three rules:

1. **Credentials only in environment variables**: declare `Secret: true` in the schema (below) and
   `plugins.Setting` will never read it from `_plugins.config`.
2. Validate the value every time it is used. A wrong configuration is the *operator's* mistake, not
   the client's: return an ordinary error (the client receives a generic 500) or, when the message
   is safe for the client to read, `&plugins.Error{Status: 503, Message: "…", Expose: true}` as the
   payment/OTP plugins do.
3. Settings are read per request, so changing them takes effect without a restart.

### The settings schema (`Manifest.Settings`)

A plugin that has settings declares them in its manifest so the admin UI and API know what exists,
which are secret, and how to validate them:

```go
Settings: []plugins.SettingSpec{
    {Key: "server_key", Label: "Server key", Type: plugins.TypeString, Required: true, Secret: true},
    {Key: "production", Label: "Production mode", Type: plugins.TypeBool, Default: "false"},
}
```

- `Type`: `string`, `number`, `bool`, `enum` (needs `Options`), `url` (http/https, no credentials, query, or fragment).
  `Validate` is optional for extra rules. `Load` rejects a bad schema (a key that is not lowercase
  letters/digits/`_`, duplicates, an enum without options, a non-string secret, no label).
- **Secrets (`Secret: true`) come only from the environment** (`KANCIL_PLUGIN_<NAME>_<KEY>`). Their value
  is never read from the database, never sent by the API, and at server start leftover secret values in
  `_plugins.config` are deleted (the log warning contains the plugin name, the key, and the env variable
  to set, without the value).
- `GET /api/admin/plugins` includes `settings[]` per plugin: `key`, `label`, `type`, `required`, `secret`,
  `envName`, `setInEnv`, `setInDb`, and `value` only for non-secret values stored in the database.
- `PATCH /api/admin/plugins/{name}/config` (superuser) with `{"config": {"<key>": value | null}}` changes
  **non-secret** settings; only the keys sent change, `null` removes one. Every entry is validated
  against the schema and the errors are returned together (`data.<key>.message`, `data.code = validation`).
  A secret key is refused with 400 and `data.code = secret_must_be_env`, with `data.<key>.env` holding
  the variable name; an unknown key is refused; the whole request is refused when there is a single
  error. Response: `{"plugin": {…}, "changed": ["key", …]}`. The change is recorded in `_logs`
  (`plugin.config`, key names only). A plugin whose code is not in the binary answers 409
  `plugin_not_loaded`; one that is not installed answers 404 `plugin_not_found`.

## 4. Endpoints

```go
plugins.Route{Method: http.MethodGet, Path: "preview", Auth: plugins.AuthPublic, Run: p.preview}
```

```go
func (p *plug) preview(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	judul := req.Query.Get("judul")
	if strings.TrimSpace(judul) == "" || utf8.RuneCountInString(judul) > maxJudul {
		return nil, &plugins.Error{Status: http.StatusBadRequest, Message: "…"}
	}
	// …
	return plugins.JSONResponse(http.StatusOK, map[string]any{"slug": slug, "max_length": max}), nil
}
```

- `Auth` is **required**: `AuthPublic` (anyone, for example a provider callback), `AuthUser` (must be
  logged in), or `AuthSuperuser`. Choose the strictest that still makes sense.
- The path is relative to `/api/plugins/<name>/`; parameters are written `orders/:id` or `orders/{id}` and
  read from `req.Params`.
- The raw body is in `req.Body` (at most 1 MiB), suitable for verifying callback signatures. Always use a
  strict decoder (reject unknown fields) and limit the length of every field.
- A client error = a `*plugins.Error` with a 4xx status. Anything else becomes a generic 500.
- A public endpoint that triggers cost or side effects (sending messages, writing data) **must rate
  limit itself**; there is no built-in rate limiting yet. See `internal/plugins/otpwhatsapp` for an
  example (per-number, delay, and global limits based on the database clock).

## 5. Scheduled jobs

```go
plugins.Job{Name: "laporan", Schedule: "@daily", Run: p.report}

func (p *plug) report(ctx context.Context, job *plugins.JobContext) error {
	// job.DB = a transaction: COMMIT if nil, ROLLBACK on an error or panic
	job.Log("…", "key", job.Key()) // shown in the admin job history (masked)
	return nil
}
```

- `Schedule`: a 5-field **UTC** cron or a macro (`@hourly`, `@daily`, …); validated at `Register`.
- Several server instances are safe: each scheduled minute runs on only one instance
  ([three layers against duplicates](plugin-hooks.md#anti-duplication-three-layers)). For effects
  outside the database use `job.Key()` as an idempotency key, because a ROLLBACKed run can be repeated.
- The default timeout is 1 minute; pass `ctx` to every query and HTTP call.
- From code, `Scheduler.RunNow` runs a job outside its schedule (the admin UI has no "Run now" button for plugin jobs yet).

## 6. Transactions and locks

- `plugins.Scope(ctx, db, func(db records.DB) error { … })` runs several statements as a group that can
  be cancelled on its own. On the pool (endpoint handlers, `after*`) it opens a new transaction that
  is COMMITted when the function succeeds; in `before*` (`ev.DB`) it uses a SAVEPOINT, so an error only
  cancels the work inside the function and the hook may continue (a successful result is still
  ROLLBACKed if the request is finally refused). Because an error = ROLLBACK, a failed outcome that
  **must still be saved** (for example an attempt counter) is returned through a variable while the
  function returns `nil` (the pattern in `otpwhatsapp`).
- `plugins.Lock` / `plugins.TryLock` take a transaction-scoped advisory lock shared by all instances.
  They are only meaningful inside a transaction (`ev.DB` in `before*`, `JobContext.DB`, or `Scope`);
  on the pool they are refused. Prefix the lock name with the plugin name. In `before*` use `TryLock`
  so the request transaction is not held up.
- Queries that read-then-write the same row must use `SELECT … FOR UPDATE`.

## 7. Registering the plugin

Add it to `builtinPlugins()` in `internal/cli/plugins.go`:

```go
return []plugins.Plugin{
	midtrans.New(midtrans.Options{}),
	xendit.New(xendit.Options{}),
	otpwhatsapp.New(otpwhatsapp.Options{}),
	slugartikel.New(slugartikel.Options{}), // ← your plugin
}
```

When `serve` starts, the `Loader` loads all plugins, creates `_plugins` rows (disabled) for new
plugins, raises the version when the code is newer, and then applies the `enabled` flag from the
database (refreshed every 15 seconds, so a toggle on one instance reaches the others). A plugin that
fails to load is skipped and logged; other plugins keep running. The test
`TestBuiltinPluginsLoadTogetherDisabled` ensures all built-in plugins can be loaded together (names do
not clash) and start disabled.

## 8. Testing

Plugin tests do not need an HTTP server; call the registry directly. The pattern from `slugartikel_test.go`:

```go
pool, _ := testutil.NewDB(t)                       // needs KANCIL_TEST_DATABASE_URL
migrate.Up(ctx, pool, migrate.System())            // system tables (_plugins, _cron_runs, …)
reg := plugins.NewRegistry()
reg.Load(slugartikel.New(slugartikel.Options{}))
reg.SetEnabled(slugartikel.Name, true)             // a new plugin is disabled

// hook
ev := &records.HookEvent{Collection: &schema.Collection{Name: "artikel"}, Action: records.HookCreate,
	Record: map[string]any{"judul": "Halo Dunia"}, DB: pool}
err := reg.RunBefore(ctx, ev)                      // ev.Record["slug"] == "halo-dunia"

// endpoint
rt, params, found, allowed, _ := reg.Match("GET", Name, "preview")
resp, err := reg.Serve(ctx, Name, rt, &plugins.Request{Method: "GET", Query: q, Params: params, DB: pool})

// job
(&plugins.Scheduler{Registry: reg, Pool: pool}).RunNow(ctx, Name, "laporan")
```

Worth testing: the disabled state (no effect, routes 404), every 4xx refusal with its status, settings
from env and from `_plugins.config` (env wins) and bad values, other collections left untouched, and
leaks (no keys/sensitive data in responses or logs). Without `KANCIL_TEST_DATABASE_URL`, database tests
are skipped, not failed: make sure you really run them.

## Checklist before releasing

- [ ] The name, semver version, and `Meta` are filled in; the plugin does not depend on load order.
- [ ] Every client input is strictly validated (JSON without unknown fields, length, format); each endpoint's `Auth` is a deliberate choice.
- [ ] No keys/secrets in `_plugins.config` unless unavoidable, in error messages, in logs, or in responses.
- [ ] `ctx` is passed to every query and network call; outgoing calls have a timeout and do not follow redirects when they carry credentials.
- [ ] Outward side effects are in `after*` or a job (not `before*`), and idempotent.
- [ ] Tests cover the failure paths; simple mutations (changing `>=` to `>`, removing `FOR UPDATE`) make the tests fail.
- [ ] A `plugin-<name>.md` page in `site/id/reference/` (and its English translation in `site/reference/`): settings, endpoints, error codes, and **current limitations** (what is untested or unsupported).

## Current limitations

- Only Go plugins compiled into the binary; there is no runtime loading, isolation, or rights restriction.
- A plugin cannot add collections, fields, or admin menus; only hooks, endpoints, and jobs. Tables a
  plugin owns need their own system migration (like `_otp_logs`).
- Plugin secrets only come through environment variables; the admin UI shows their status ("set from env")
  without an input field. Non-secret settings are changed through `PATCH /api/admin/plugins/{name}/config`.
- The example plugin `slug-artikel` does not guarantee unique slugs; add a unique index on your collection.
