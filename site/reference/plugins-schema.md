# Plugin schema and its migration

System migration `internal/migrate/system/0014_plugins.sql`. The table shape is locked by
`TestPluginsSchemaShape` and other tests in `internal/migrate/plugins_test.go`: changing a column or
a constraint means updating those tests, this document, and PRD 6.1.

## `_plugins` — registry of installed plugins

One row per installed plugin. The plugin code lives in the binary; this table only records the
version, the configuration, and the enabled state.

| Column | Type | Notes |
| --- | --- | --- |
| `id` | `uuid` PK | `gen_random_uuid()`. |
| `name` | `text` unique | Also the URL segment `/api/plugins/<name>/…`. Lowercase letters, digits, and hyphens; starts with a letter; no hyphen at the ends or twice in a row; at most 40 characters (`_plugins_name_format`). For example `midtrans`, `otp-whatsapp`. |
| `version` | `text` | Semver: `1.2.3`, `1.2.3-rc.1`, `1.2.3+build.5` (`_plugins_version_format`). |
| `config` | `jsonb` | Always a JSON object, default `{}` (`_plugins_config_object`). Never NULL. |
| `enabled` | `boolean` | Default **`false`**: a newly registered plugin opens no endpoint and runs no hook until an admin enables it. |
| `created_at` | `timestamptz` | When it was registered. |
| `updated_at` | `timestamptz` | Maintained by the application (like other system tables, with no trigger); not in PRD 6.1. |

There is no foreign key: other tables refer to a plugin by `name` when needed.

## Limits and decisions

- `_plugins` is **not a collection**. It is not registered in `_collections`, cannot be read or
  written through `/api/collections/_plugins/…`, and a collection with that name is refused
  (`TestPluginsTableIsNotACollection`). It is managed through the admin API (`/api/admin/plugins`,
  see [plugin-hooks.md](plugin-hooks.md)).
- The migration uses `CREATE TABLE IF NOT EXISTS`, so an older installation upgrades just by
  running this file, and running it again does not delete rows
  (`TestPluginsMigrationUpgradesExistingInstall`). Its history is recorded as `applied_via = system`.
- **Secrets come only from environment variables** (a phase 3 decision, PRD 6.1). `config` only
  stores non-secret settings. A key a plugin declares `Secret` is not read from this column, is
  refused by `PATCH /api/admin/plugins/{name}/config`, and is deleted at server start if an older
  installation still stores it (`Registry.PurgeSecrets`, with a log warning that omits the value).

## Log tables: `_otp_logs` and `_payment_transactions`

System migration `internal/migrate/system/0015_plugin_logs.sql`, locked by
`internal/migrate/plugin_logs_test.go`. Both are system tables (not collections; refused as
collection names, `TestPluginsTableIsNotACollection`) and are written by plugins, not through the
records API. There is no foreign key to `_plugins`: logs remain even if a plugin is removed.

### `_otp_logs` — one row per OTP request

| Column | Notes |
| --- | --- |
| `plugin` | Default `otp-whatsapp`; the name format is the same as `_plugins.name`. |
| `provider` | A name format, not a closed list (new providers need no migration). |
| `phone_masked` | Only the masked form, for example `+62857****2681`: country code, `***`, the last 2–4 digits (CHECK). A full number is **rejected by the database**. |
| `phone_hash` | A 64-character hex HMAC-SHA256 (CHECK), for per-number rate limiting without storing the number. |
| `purpose` | `login`, `register`, `reset`. |
| `status` | Default `sent`; `sent`, `verified`, `expired`, `failed`, `rate_limited`, `send_failed`. |
| `attempts` | ≥ 0; `verified` needs ≥ 1. |
| `message` | A short reason, at most 500 characters; required for `rate_limited` and `send_failed`. The application must keep it free of OTP codes and phone numbers. |
| `created_at`, `expires_at`, `finished_at` | `finished_at` is set **if and only if** the status is not `sent`. |

There is no column for the OTP code, the API key, or a signature: there is nowhere to store them.
Indexes: time, `(phone_hash, created_at)` for rate counting, `(status, created_at)`.

### `_payment_transactions` — one row per payment order

| Column | Notes |
| --- | --- |
| `plugin`, `order_id` | The processing plugin and the order ID (not empty, ≤ 100). |
| `amount`, `currency` | `bigint` > 0 (whole rupiah, no fractions); default `IDR`, three capital letters. |
| `method`, `status` | `status`: default `pending`; `pending`, `paid`, `expired`, `failed`, `refunded`. |
| `callback_check` | Default `none`; `verified`, `invalid_signature`. Only the result of the **latest** callback (there is no event table). |
| `provider_ref` | Optional; unique per `(plugin, provider_ref)` when set (a duplicate callback does not create a duplicate row). |
| `paid_at` | Set **if and only if** the status is `paid` or `refunded`; those statuses also require `callback_check = verified`. |

### Notes

- The `purpose` value in the database is `register`, while the UI mock data used `daftar`; the
  mapping happens when the log API is built.
- The PRD does not define these two tables; their shape follows the needs of the UI log pages.
- Deleting old logs (retention) is a separate task.
