# Environment reference

Every `KANCIL_*` environment variable KancilBase reads, plus `DATABASE_URL`. This page is
**checked automatically in CI** against the code (`go run ./scripts/envdocs`): a new variable in
the code that is not written here fails the site build.

Precedence for a setting that has a flag: **flag** → **environment variable** → the `kancil.json`
file (only `env`, `migrationsDir`, `writeMigrationFiles`, `warnRuleDrift`) → default. Variables
marked 🔒 hold secrets: supply them through your platform's secret mechanism (Docker/Kubernetes
secrets, a secret manager), never commit them, and never pass them as flags.

## Database

| Variable | Default | Description |
| --- | --- | --- |
| `DATABASE_URL` 🔒 | — | The PostgreSQL 14+ connection, for example `postgres://user:pass@host:5432/db?sslmode=require`. Required for `serve`, `migrate`, and `superuser`; optional for `dev` (empty = an automatic local Postgres). Deliberately **not a flag** so the password stays out of shell history. |

## Server core

| Variable | Flag | Default | Description |
| --- | --- | --- | --- |
| `KANCIL_ENV` | `--env` | `dev` | `dev` or `production` (`prod` is accepted). In `production`, schema changes through the admin UI/API are locked, migration files are not written automatically, and the startup security warnings are active. **The Docker image does not set it**, so without `-e KANCIL_ENV=production` the server runs as `dev`. |
| `KANCIL_HTTP` | `--http` | `:8090` | The HTTP listen address. KancilBase does not terminate TLS: put a reverse proxy in front. |
| `KANCIL_PUBLIC_URL` | `--public-url` | empty | The server's public URL (what clients see), for example `https://api.example.com`. Used for the OAuth2 redirect URI, the API examples in the admin UI, and the startup banner. Never taken from the `Host` or `X-Forwarded-Host` headers. |
| `KANCIL_CONFIG` | `--config` | `./kancil.json` | The path of the configuration file. Unknown keys in it are refused. |
| `KANCIL_MIGRATIONS_DIR` | `--migrations-dir` | `./migrations` | The project's migration files folder. Docker image: `/app/migrations`. |
| `KANCIL_WRITE_MIGRATIONS` | — | `true` | Write schema changes from the admin UI/API as migration files. Only applies in `dev`; always off in `production`. |
| `KANCIL_WARN_RULE_DRIFT` | — | `true` | Warn at startup when rules in the database differ from what the migration files produce (for example a rule changed directly in production). |
| `KANCIL_HOOKS_DIR` | `--hooks-dir` | `./kb_hooks` | The [JS hooks](/guide/hooks) folder; it must exist at start. Docker image: `/app/kb_hooks`. |

## Network and proxy

| Variable | Flag | Default | Description |
| --- | --- | --- | --- |
| `KANCIL_TRUSTED_PROXIES` | `--trusted-proxies` | empty | A comma-separated list of trusted proxy/load balancer CIDRs. `X-Forwarded-For` and `X-Forwarded-Proto` are trusted only from there. See [Reverse proxy](/production/proxy). |
| `KANCIL_CORS_ORIGINS` | `--cors-origins` | empty (no CORS) | Origins allowed to call the API from a browser: a comma-separated list of `scheme://host[:port]`, or `*`. `/api/admin/*` and `/_/` never take part in CORS. See [CORS](/production/cors). |

## Maintenance and realtime

| Variable | Flag | Default | Description |
| --- | --- | --- | --- |
| `KANCIL_HOUSEKEEPING_INTERVAL` | `--housekeeping-interval` | `10m` | The interval of the cleanup rounds for sessions, tokens, the outbox, and other system tables (a Go duration: `90s`, `10m`). See [Housekeeping](/production/housekeeping). |
| `KANCIL_REALTIME_OUTBOX_TTL` | `--realtime-outbox-ttl` | `5m` | The age of events in the outbox = the `Last-Event-ID` replay window. |
| `KANCIL_REALTIME_MAX_TOPICS` | `--realtime-max-topics` | `25` | Topics per realtime connection (`0` = default, negative = unlimited). |
| `KANCIL_REALTIME_ANON_MAX` | `--realtime-anon-max` | `1000` | Anonymous realtime connections per instance (`0` = default, negative = unlimited). |
| `KANCIL_REALTIME_ANON_PER_IP` | `--realtime-anon-per-ip` | `20` | Anonymous realtime connections per IP address (`0` = default, negative = unlimited). |

## Files and storage

| Variable | Flag | Default | Description |
| --- | --- | --- | --- |
| `KANCIL_STORAGE_DIR` | `--storage-dir` | `./kb_storage` | The file folder for the `local` driver. It must be a persistent volume and, with several instances, shared (or use `s3`). |
| `KANCIL_FILE_SECRET` 🔒 | — | derived from the JWT secret | The HMAC key for signed file URLs, at least 32 bytes (for example `openssl rand -hex 32`). Set it identically on every instance. |
| `KANCIL_S3_ACCESS_KEY` 🔒 | — | empty | The access key for the `s3` driver. The endpoint, region, and bucket are set in the database (Settings → Storage). |
| `KANCIL_S3_SECRET_KEY` 🔒 | — | empty | The secret key for the `s3` driver. |

## Email

| Variable | Default | Description |
| --- | --- | --- |
| `KANCIL_SMTP_USERNAME` 🔒 | empty | The SMTP username. The server, port, TLS mode, sender, and `app.url` are set in the database (Settings → Email). |
| `KANCIL_SMTP_PASSWORD` 🔒 | empty | The SMTP password. |

## Operational tokens

| Variable | Default | Description |
| --- | --- | --- |
| `KANCIL_SETUP_TOKEN` 🔒 | empty | When set (at least 16 characters, for example `openssl rand -hex 24`), `POST /api/admin/setup` must carry it in the `X-Kancil-Setup-Token` header or the `setupToken` field. It applies until the first superuser exists. In production with no superuser **and** no token, startup prints a warning. |
| `KANCIL_METRICS_TOKEN` 🔒 | empty | When set (at least 16 characters), it enables `GET /api/metrics` with `Authorization: Bearer <token>`. Empty = the endpoint does not exist (404). See [Observability](/production/observability). |

## Plugins

Plugin settings are read from `KANCIL_PLUGIN_<NAME>_<KEY>` (uppercase; `-` and `.` become `_`).
Those marked 🔒 may **only** come from the environment; the rest can also be set through the admin
UI/API. Per-plugin details: [Midtrans](/reference/plugin-midtrans), [Xendit](/reference/plugin-xendit),
[WhatsApp OTP](/reference/plugin-otp-whatsapp).

| Variable | Description |
| --- | --- |
| `KANCIL_PLUGIN_MIDTRANS_SERVER_KEY` 🔒 | The Midtrans server key (required) |
| `KANCIL_PLUGIN_MIDTRANS_CLIENT_KEY` | The Midtrans client key for Snap.js |
| `KANCIL_PLUGIN_MIDTRANS_PRODUCTION` | `true` = `app.midtrans.com`, default sandbox |
| `KANCIL_PLUGIN_MIDTRANS_AMOUNT_SOURCE` | `collection` (safe) or `client` (`dev` only) |
| `KANCIL_PLUGIN_MIDTRANS_ORDER_COLLECTION` | The orders collection |
| `KANCIL_PLUGIN_MIDTRANS_ORDER_AMOUNT_FIELD` | The amount field in the orders collection |
| `KANCIL_PLUGIN_MIDTRANS_ORDER_STATUS_FIELD` | The order status field updated after the callback |
| `KANCIL_PLUGIN_XENDIT_SECRET_KEY` 🔒 | The Xendit secret API key (required) |
| `KANCIL_PLUGIN_XENDIT_CALLBACK_TOKEN` 🔒 | The callback verification token (required) |
| `KANCIL_PLUGIN_XENDIT_AMOUNT_SOURCE` | `collection` or `client` (`dev` only) |
| `KANCIL_PLUGIN_XENDIT_ORDER_COLLECTION` | The orders collection |
| `KANCIL_PLUGIN_XENDIT_ORDER_AMOUNT_FIELD` | The amount field |
| `KANCIL_PLUGIN_XENDIT_ORDER_STATUS_FIELD` | The order status field |
| `KANCIL_PLUGIN_OTP_WHATSAPP_PROVIDER` | `fonnte`, `wablas`, or `twilio` |
| `KANCIL_PLUGIN_OTP_WHATSAPP_API_KEY` 🔒 | The provider API key (Twilio: `AccountSID:AuthToken`) |
| `KANCIL_PLUGIN_OTP_WHATSAPP_SENDER` | The sender number (Twilio) |
| `KANCIL_PLUGIN_OTP_WHATSAPP_PROVIDER_URL` | The provider's base address (Wablas) |
| `KANCIL_PLUGIN_OTP_WHATSAPP_OTP_TTL_MINUTES` | Code lifetime, 1–10 minutes |
| `KANCIL_PLUGIN_OTP_WHATSAPP_TEMPLATE` | The message text, which must contain <code v-pre>{{code}}</code> |

A plugin you write yourself uses the same pattern for each of its settings
([Writing Go plugins](/reference/plugin-authoring)).

## Development and CI

| Variable | Description |
| --- | --- |
| `KANCIL_TEST_DATABASE_URL` | The URL of a PostgreSQL server for the Go tests, for example `postgres://postgres@localhost:5432/postgres`. Each test creates a temporary `kancil_test_…` database and deletes it afterwards, so it needs the `CREATEDB` privilege. Without it, database tests are skipped. Never point it at a production server. |

## A minimal production example

```bash
DATABASE_URL='postgres://kancil:…@db.internal:5432/kancil?sslmode=require' \
KANCIL_ENV=production \
KANCIL_PUBLIC_URL=https://api.example.com \
KANCIL_TRUSTED_PROXIES=10.0.0.0/8 \
KANCIL_SETUP_TOKEN="$(openssl rand -hex 24)" \
KANCIL_FILE_SECRET="$(openssl rand -hex 32)" \
KANCIL_METRICS_TOKEN="$(openssl rand -hex 24)" \
kancil serve
```
