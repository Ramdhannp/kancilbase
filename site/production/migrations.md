# Migrations on deploy

The principle: **the production schema only changes through reviewed migration files**. You
change the schema in `dev`, KancilBase writes migration files, you commit and review those files
like code, and `kancil migrate up` applies them in production as a step of your deploy.

## The flow

1. **On a dev machine** (`KANCIL_ENV=dev`): change collections, fields, or rules through the admin
   UI or API. Files are written to `./migrations` (for example `1797057650_create_posts.sql`).
2. **Commit and review.** Read the SQL. A `-- destructive: true` line marks a change that deletes
   or alters data (dropping a column/table, changing a type).
3. **Build the image or artefact** that carries the `migrations/` folder together with your code
   ([Docker and deployment](/production/docker)).
4. **Back up the database** when any file is destructive ([Backup and restore](/production/backup)).
5. **Run the migrations as a separate step**, before new instances take traffic:

   ```bash
   kancil migrate status      # what is pending?
   kancil migrate up          # apply
   ```

6. **Roll out the new instances** (a rolling deploy) and check `GET /api/health?ready=1`.

`kancil serve` does **not** run project migrations. When files are pending it only logs a warning
at start:

```text
level=WARN msg="1 file migrasi belum dijalankan. Jalankan `kancil migrate up` …" files=[1797099999_drop_views.sql]
```

(The warning mentions `kancil migrate preview`, a command the CLI does not have yet; ignore that
part and use `kancil migrate status`, or `GET /api/admin/migrations/preview`.) **System**
migrations (KancilBase's own `_*` tables) run automatically when `serve` starts, and the readiness
check only looks at system migrations, so a pending project migration does not make `?ready=1` fail.

## Running it on your platform

**Docker Compose** (already in the repository's `docker-compose.yml`): the `migrate` service runs
once before `kancil` starts.

```bash
docker compose run --rm migrate up
```

**`docker run`** with your project image:

```bash
docker run --rm -e DATABASE_URL="$DATABASE_URL" my-project migrate up
```

**Kubernetes**: run it as a `Job` (or a Helm pre-upgrade hook) that completes before the new
`Deployment` is released, using the same image and `DATABASE_URL`:

```yaml
containers:
  - name: migrate
    image: registry.example.com/my-project:v1.4.0
    args: ["migrate", "up"]
    envFrom: [{ secretRef: { name: kancil-env } }]
```

`migrate up` takes a PostgreSQL advisory lock, so running it from several places at once is safe:
one process works and the others wait and then have nothing to do. Each file is recorded once in
`_migrations` with a checksum; a file whose content changed after it ran is flagged as changed in
`migrate status`.

## Destructive migrations

`migrate up` **stops** when a destructive file has not been confirmed, and runs nothing:

```text
Tidak ada migrasi yang dijalankan. File berikut butuh konfirmasi:
  - 1797099999_drop_views.sql (destruktif)
kancil migrate: ulangi dengan --confirm <file> atau --yes; bila metadata berbeda, periksa lalu pakai --force
```

(In English: no migrations were run; these files need confirmation; repeat with `--confirm <file>`
or `--yes`; if the metadata differs, inspect it and then use `--force`.) Confirm specific files with
`--confirm 1797099999_drop_views.sql`, or all of them with `--yes` (for CI you already trust).
Before that:

- **Back up first.** Getting deleted data back is only possible from a backup.
- **Split the change over two releases** (expand/contract) when old instances are still running
  during a rolling deploy: the first release adds the new column and makes the code read both; the
  next release, once every instance is new, drops the old column. During a rolling deploy old and
  new instances share one database, so the schema must work for both.
- A destructive change made through the admin UI/API in `dev` also asks for written confirmation
  (the collection name) before the file is created.

## Rolling back

```bash
kancil migrate down          # the plan: SQL and impact (dry run)
kancil migrate down --yes    # run it, for the latest migration only
```

`down` runs the `-- kancil:down` section of that file and reverses the metadata in one
transaction. Files KancilBase generated get a `down` section automatically when the DDL can be
reversed (a new table, column, or index); other files need a hand-written `down`. **Data that was
already deleted does not come back**: the `down` of a `DROP COLUMN` only adds the column again,
empty. To recover data, restore a backup.

## Rules changed directly in production

Rules may be changed in production through the admin UI/API even while the schema is locked, and
the change is recorded in the audit (`GET …/rules/history`). Such a change is **not** automatically
in the migration files, so `kancil serve` warns at start:

```text
level=WARN msg="rule di database berbeda dari file migrasi; buat snapshot agar tercatat" collection=posts op=list …
```

Bring the change into the repository with a snapshot, on a machine connected to that database:

```bash
kancil migrate snapshot --dry-run   # see the file that would be written
kancil migrate snapshot             # write it, then commit
```

Until the difference is snapshotted, the next `migrate up` whose "before" metadata differs from the
database stops (use `--force` only after inspecting it). The startup warning can be turned off with
`KANCIL_WARN_RULE_DRIFT=false`, but you should not.

## Unlocking the production schema

In `production`, `POST /api/admin/collections` and similar calls are answered `403`
`schema_locked`. In an emergency a superuser can unlock it temporarily, with an explicit
acknowledgement of the warnings:

```bash
curl -s -X PATCH $B/api/admin/settings/schema -H "$H1" -H "$H2" \
  -d '{"allowSchemaChangesInProduction": true, "confirm": true, "reason": "fix for incident #123"}'
```

Changes then alter production tables directly without a reviewed migration file, the schema can
differ between instances and from the repository, and deleting a field/collection deletes data
permanently. Lock it again with `"allowSchemaChangesInProduction": false` and run
`kancil migrate snapshot` afterwards. The permission change is recorded in `_logs`
(`schema.lock.change`).
