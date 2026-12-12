# CLI reference

This page is derived from the output of `kancil --help` and `kancil <command> --help` on the
current code. The help text in the terminal is in Indonesian. The complete list of environment
variables (including those without a flag) is in the production guide.

```text
kancil <command> [flags]

  dev        Development server: starts a local Postgres automatically when DATABASE_URL is empty.
  migrate    Schema migrations: up, down, status, snapshot.
  serve      Run the server (production). Needs DATABASE_URL.
  superuser  Manage superusers: create.
  version    Print the binary version.
```

Per-command help: `kancil <command> --help`.

## Database connection

The connection is read from `DATABASE_URL` (PostgreSQL 14+), **never from a flag**, so the
password does not end up in your shell history. Required for `serve`, `migrate`, and `superuser`;
optional for `dev`.

## Configuration precedence

For every setting that has a flag: **flag** → **environment variable** → the `kancil.json` file
(for `env`, `migrationsDir`, `writeMigrationFiles`, `warnRuleDrift`) → default. Relative paths in
flags/env are resolved from the working directory; in `kancil.json` they are resolved from the
folder of that file. The file is looked up at `./kancil.json`, or through `--config` / `KANCIL_CONFIG`:

```json
{ "env": "production", "migrationsDir": "./migrations" }
```

## `kancil dev`

The development server (`KANCIL_ENV=dev`): schema changes from the admin UI/API are written as
migration files, and JS hooks reload automatically when files change.

When `DATABASE_URL` is empty, a local Postgres 16 is started automatically: its binary is
downloaded once to `~/.kancilbase/postgres/` (internet required on first use), and project data
is kept in `--data-dir` and reused. The data folder is added to `.gitignore` when that file
exists. Postgres stops together with `kancil dev`. Platforms: Linux, macOS (amd64, arm64), and
Windows amd64; it cannot run as root.

```bash
kancil dev
kancil dev --data-dir ./kb_data --http :8091
DATABASE_URL=postgres://localhost/app kancil dev
```

## `kancil serve`

Runs the server (production). **System** migrations run automatically; **project** migrations in
`--migrations-dir` are run with `kancil migrate up` at deploy time.

```bash
DATABASE_URL=postgres://… KANCIL_ENV=production kancil serve --http :8090
kancil serve --public-url https://api.example.com --hooks-dir ./kb_hooks
```

### `dev` and `serve` flags

| Flag | Environment | Default | Description |
| --- | --- | --- | --- |
| `--config` | `KANCIL_CONFIG` | `./kancil.json` | Path of the configuration file |
| `--env` | `KANCIL_ENV` | `dev` | `dev` or `production` |
| `--http` | `KANCIL_HTTP` | `:8090` | HTTP address |
| `--public-url` | `KANCIL_PUBLIC_URL` | empty | The server's public URL, for OAuth2 callbacks and API examples |
| `--migrations-dir` | `KANCIL_MIGRATIONS_DIR` | `./migrations` | Migration files folder |
| `--hooks-dir` | `KANCIL_HOOKS_DIR` | `./kb_hooks` | JS hooks folder |
| `--storage-dir` | `KANCIL_STORAGE_DIR` | `./kb_storage` | File folder for the `local` driver |
| `--cors-origins` | `KANCIL_CORS_ORIGINS` | empty (no CORS) | Origins allowed to call the API from a browser, comma-separated, or `*`. `/api/admin` and `/_/` never |
| `--trusted-proxies` | `KANCIL_TRUSTED_PROXIES` | empty | Trusted proxy CIDRs, comma-separated; `X-Forwarded-For` and `X-Forwarded-Proto` are trusted only from there |
| `--housekeeping-interval` | `KANCIL_HOUSEKEEPING_INTERVAL` | `10m` | Interval of the periodic cleanup of sessions, tokens, and other system tables |
| `--realtime-anon-max` | `KANCIL_REALTIME_ANON_MAX` | `1000` | Anonymous realtime connections per instance (negative = unlimited) |
| `--realtime-anon-per-ip` | `KANCIL_REALTIME_ANON_PER_IP` | `20` | Anonymous realtime connections per address (negative = unlimited) |
| `--realtime-max-topics` | `KANCIL_REALTIME_MAX_TOPICS` | `25` | Subscription topics per connection (negative = unlimited) |
| `--realtime-outbox-ttl` | `KANCIL_REALTIME_OUTBOX_TTL` | `5m` | Age of outbox events = the `Last-Event-ID` replay window |

`dev` only: `--data-dir` (the local Postgres data folder, default `kb_data`) and `--pg-port`
(default 54329, or a free port when that one is taken).

## `kancil migrate`

```text
kancil migrate <up|down|status|snapshot> [flags]
```

| Subcommand | What it does |
| --- | --- |
| `up` | Runs migration files not yet recorded in `_migrations` (advisory lock, checksums). |
| `down` | Rolls back **one** — the latest — project migration (its `-- kancil:down` section); without `--yes` it is only a dry run. |
| `status` | Lists the files: applied, pending, or changed. |
| `snapshot` | Writes the difference between the database and the result of all migration files (DDL and metadata, including rules changed in production) as a new migration file to commit. |

Shared flags: `--config`, `--env`, `--migrations-dir`.

| Flag | Applies to | Description |
| --- | --- | --- |
| `--yes` | `up`, `down` | `up`: confirm every destructive file (for CI). `down`: really run (including SQL that deletes data) |
| `--confirm <file,…>` | `up` | Comma-separated list of confirmed destructive files |
| `--force` | `up`, `down` | Run even when the "before" metadata differs from the database (for example a rule changed in production) |
| `--dry-run` | `snapshot` | Print the file's content without writing it |

Destructive files (`DROP`, type changes, and so on) need confirmation. An example deploy flow:

```bash
kancil migrate status                       # what is pending?
kancil migrate up                           # run; stops at any destructive file
kancil migrate up --confirm 1797057650_drop_old.sql
kancil migrate down                         # show the plan to roll back one migration
kancil migrate down --yes                   # run it
kancil migrate snapshot --dry-run           # see the database vs files difference
```

## `kancil superuser create`

```text
kancil superuser create --email <email> [--password-stdin]
```

Creates a superuser. The password is prompted interactively (not echoed and not stored in shell
history); for scripts, send it on stdin with `--password-stdin` (the first line). The password
policy is the same as the admin UI (at least 10 characters, and so on). It does not need
`KANCIL_SETUP_TOKEN`.

```bash
echo 'choose-a-strong-password' | kancil superuser create --email admin@example.com --password-stdin
# ✓ Superuser admin@example.com created (id …). The setup page is now disabled.
```

## `kancil version`

Prints the version, commit and build date of the binary on one line:

```text
kancil v0.5.0 (commit 3600f8a1b754, built 2026-12-12T07:20:20Z)
```

Release binaries and images carry all three. A build without `VERSION` prints `dev`, and the commit
and date then come from the VCS information Go embeds (or `unknown` when there is none).
