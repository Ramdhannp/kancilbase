# Backup and restore

Almost all of KancilBase's state is in PostgreSQL, so a good backup means a regular PostgreSQL
backup **that you have actually tried restoring**. What to cover:

| What to back up | Contents | How |
| --- | --- | --- |
| **The PostgreSQL database** | collection data, `_collections` (schema and rules), accounts and sessions, settings (`_settings`), logs, migration history, and, when the driver is `postgres`, **the file contents** (`_file_chunks`) | `pg_dump`, or the backups/PITR of a managed Postgres service |
| **The file folder** `KANCIL_STORAGE_DIR` | file contents when the driver is `local` | copy/snapshot the volume, **together with** the database dump |
| **The S3 bucket** | file contents when the driver is `s3` | versioning/replication on the provider's side |
| **The project repository** | `migrations/`, `kb_hooks/`, `kancil.json`, code | git |
| **Secrets** | `DATABASE_URL`, `KANCIL_FILE_SECRET`, tokens, S3/SMTP credentials, plugin keys | a secret manager; do not put them in a database backup |

Two things to know about the database contents:

- **The JWT signing secret and OAuth2 client secrets are in the database** (`_settings`). A database
  backup therefore also stores those secrets; treat the dump file as sensitive data (encrypted,
  restricted access). Conversely, restoring the database brings back the same JWT secret, so tokens
  that are still valid remain valid.
- SMTP credentials, S3 credentials, and plugin keys are **not** in the database; keep them elsewhere.

## Backing up with `pg_dump`

The custom format (`-Fc`) is compressed and allows a selective restore:

```bash
pg_dump -Fc "$DATABASE_URL" -f kancil-$(date +%F).dump
```

With the repository's Docker Compose:

```bash
docker compose exec db pg_dump -U kancil -Fc kancil > kancil-$(date +%F).dump
```

Schedule it daily (cron/CronJob), keep it somewhere separate from the database server, and decide
the retention. For an RPO shorter than a day, use WAL archiving / point-in-time recovery
(automatic on most managed Postgres services).

## Restoring

```bash
createdb -h HOST -U USER kancil_new
pg_restore --no-owner -d "postgres://USER@HOST/kancil_new" kancil-2026-12-12.dump

DATABASE_URL=postgres://USER@HOST/kancil_new KANCIL_ENV=production kancil serve
```

Tested for this guide on a database with collections, users, and records: after `pg_restore` into
a new database, `kancil serve` started straight away with `GET /api/health?ready=1` → `200`
(database, migrations, and realtime `ok`), a superuser token issued **before** the backup was still
accepted, a user could log in, and the records appeared. System migrations newer than the dump run
automatically at start; run `kancil migrate up` for new project migrations.

### What changes after a restore

- **Sessions and refresh tokens** return to their state at backup time. A user who logged in or
  refreshed a token afterwards may be refused (`401`); they just log in again. A refresh token that
  was rotated and then reused can revoke its session.
- **Realtime**: the outbox ids are restored from the backup, so a client that reconnects with a
  `Last-Event-ID` higher than any ever issued receives a `reset` event and reloads its data (the
  correct behaviour).
- **Payment/OTP plugins**: transaction states in `_payment_transactions` may lag the provider.
  Reconcile with the provider's dashboard for transactions around the backup time.
- **Files**: database rows that point at files missing from storage cannot be served; objects in
  storage that the database no longer references are left alone. So the database and file backups
  (the `local` folder or the S3 bucket) must be taken close together in time.

## The impact of the Postgres file driver

The `postgres` driver stores file contents in the `_file_chunks` table, so:

- **The dump size and the restore time grow** with the size of all files; 10,000 files of 5 MB ≈ 50 GB
  in the database and in every dump.
- Backup and restore of files are **covered automatically and consistently** with the database rows
  (one dump, one point in time). That is its biggest advantage for a small installation.
- Excluding data with `--exclude-table-data=_file_chunks` speeds up the backup, but every file in
  this driver is lost on restore: do not do it unless you have another copy.
- For large or many files, move to the `s3` driver (or `local` with volume snapshots); existing files
  are **not** moved automatically when the driver is changed.

Compare it with the other drivers in [Files and storage](/guide/files#storage-drivers).

## A restore drill

A backup that has never been restored cannot be trusted. Schedule a periodic drill: restore the
latest dump into a temporary database, run `kancil serve` with that `DATABASE_URL` on another port,
check `/api/health?ready=1`, log in, and read some records and files.

## Before a destructive migration

Always take a fresh dump before running `kancil migrate up --confirm …` or `--yes` for a destructive
file ([Migrations on deploy](/production/migrations)): `kancil migrate down` does not bring back
deleted data.
