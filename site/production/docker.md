# Docker and deployment

## Development: `docker compose up`

From the repository folder:

```bash
docker compose up
```

Compose runs three services:

| Service   | Contents |
| --------- | --- |
| `db`      | Postgres 16 (data in the `pgdata` volume, kept across restarts). |
| `migrate` | Runs once: `kancil migrate up` for files in `./migrations` that are not yet recorded. Destructive files are not applied automatically. |
| `kancil`  | The server at http://localhost:8090, started only after `db` is healthy and `migrate` has finished. |

The default mode `KANCIL_ENV=dev`: schema changes made in the admin UI are written as files to
`./migrations` (commit them to the repo) and JS hooks in `./kb_hooks` reload automatically.

Commands you will use often:

```bash
docker compose exec kancil kancil superuser create --email admin@example.com
```

```bash
docker compose run --rm migrate status
```

```bash
docker compose run --rm migrate up --yes
```

Variables you can change through a `.env` file next to `docker-compose.yml`:
`POSTGRES_PASSWORD` (default `kancil-dev`), `KANCIL_ENV`, `KANCIL_PUBLIC_URL`, `KANCIL_UID` and
`KANCIL_GID` (default 1000, see below).

The container runs as uid 1000. On Linux, the `./migrations` and `./kb_hooks` folders must be
writable by that uid (usually they already are, as they belong to the first user on the machine).
If your user has another uid, the server logs `permission denied` when it writes a migration file,
so run it as your own uid: `KANCIL_UID=$(id -u) KANCIL_GID=$(id -g) docker compose up`.

The service also has a readiness healthcheck (`/api/health?ready=1`): `docker compose ps` shows
`healthy` and `docker compose up --wait` returns once it is.

## Production

The base image does not carry a project's migrations. Build a project image that copies the
`migrations/` folder so it is deployed with the image:

```dockerfile
FROM kancilbase
COPY --chown=kancil:kancil migrations/ /app/migrations/
COPY --chown=kancil:kancil kb_hooks/ /app/kb_hooks/
```

Run it against an external Postgres 14+:

```bash
docker run -e DATABASE_URL=postgres://user:pass@host:5432/db -e KANCIL_ENV=production -p 8090:8090 my-project
```

### Released images

Every `v*` release publishes a multi-arch image (linux/amd64 and linux/arm64) to GitHub Container
Registry, tagged with the version and, for stable releases, `latest`:

```bash
docker pull ghcr.io/ramdhannp/kancilbase:v0.5.0
docker run --rm ghcr.io/ramdhannp/kancilbase:v0.5.0 version
```

Use it as the `FROM` of the project image above (`FROM ghcr.io/ramdhannp/kancilbase:v0.5.0`).

### Facts about the image

- **A non-root user** (`kancil`, uid 1000). The folders this process must be able to write:
  `KANCIL_STORAGE_DIR` when using the `local` driver (mount a persistent volume writable by uid
  1000) and the migrations folder in dev mode.
- **The default command** is `kancil serve` (`ENTRYPOINT ["kancil"]`), so arguments such as
  `migrate up` or `superuser create …` go straight to the binary as in the examples above.
- **Default variables**: `KANCIL_HTTP=:8090`, `KANCIL_MIGRATIONS_DIR=/app/migrations`,
  `KANCIL_HOOKS_DIR=/app/kb_hooks`. **`KANCIL_ENV` is not set**, so without `-e KANCIL_ENV=production`
  the server runs as `dev`.
- **A healthcheck** against `/api/health` (liveness) every 10 seconds. For orchestrators use
  `/api/health?ready=1` as readiness ([Observability](/production/observability)).
- **A clean shutdown**: `SIGTERM`/`SIGINT` give running connections up to 10 seconds to finish. Set
  `stop_grace_period` / `terminationGracePeriodSeconds` to ≥ 15 seconds.
- **No TLS**: put a reverse proxy in front ([Reverse proxy](/production/proxy)).

### A Compose example for production

This example uses a managed Postgres (`DATABASE_URL` from an uncommitted `.env`), your project image,
one migration step before the server, and a volume for files when using the `local` driver. This
shape is not run automatically in this project's CI (what is tested automatically is the dev
`docker-compose.yml` and `deploy/multi/`), so adapt it and test it in your environment.

```yaml
services:
  migrate:
    image: my-project:${TAG}
    command: ["migrate", "up"]
    env_file: .env            # DATABASE_URL, KANCIL_ENV=production, …
  kancil:
    image: my-project:${TAG}
    env_file: .env
    ports: ["127.0.0.1:8090:8090"]   # only the proxy on the host can reach it
    volumes:
      - kb_storage:/app/kb_storage   # only for the `local` driver (the default KANCIL_STORAGE_DIR=./kb_storage in /app)
    depends_on:
      migrate: { condition: service_completed_successfully }
    restart: unless-stopped
    stop_grace_period: 20s
volumes:
  kb_storage:
```

A new volume is usually owned by root while the process runs as uid 1000: make sure the volume is
writable by uid 1000 (for example `chown 1000:1000` on the volume's contents, or use a bind mount to
a folder owned by uid 1000) before uploading files.

The contents of `.env` (not committed; see the [Environment reference](/production/env) for all of them):

```bash
DATABASE_URL=postgres://kancil:…@db.internal:5432/kancil?sslmode=require
KANCIL_ENV=production
KANCIL_PUBLIC_URL=https://api.example.com
KANCIL_TRUSTED_PROXIES=172.16.0.0/12
KANCIL_SETUP_TOKEN=…
KANCIL_FILE_SECRET=…
```

### S3 file storage

For several instances or large files, use the `s3` driver with any common S3 service (AWS S3,
Cloudflare R2, and so on). Credentials come only from the environment; the rest is set in the admin
UI (Settings → Storage) or the API ([Files and storage](/guide/files#storage-drivers)):

```bash
KANCIL_S3_ACCESS_KEY=…
KANCIL_S3_SECRET_KEY=…
```

### Securing the first superuser setup

Until a superuser exists, anyone who opens the admin UI first can create one. In production choose
one of these before the instance is reachable from the network:

```bash
docker run --rm -e DATABASE_URL=... my-project superuser create --email admin@example.com
```

or set `KANCIL_SETUP_TOKEN` (at least 16 random characters, for example `openssl rand -hex 24`).
With a token, `POST /api/admin/setup` must carry it in the `X-Kancil-Setup-Token` header (or the
`setupToken` field) and the setup page asks for it; a wrong token is rate limited per IP. The token
stops applying once the first superuser exists. Without either, startup with
`KANCIL_ENV=production` prints a loud warning. `kancil superuser create` needs no token.

The password policy is the same for users and superusers: at least 10 characters, not equal to or
containing the email (or its local part), and not on the common-password list embedded in the
binary. A superuser changes their own password or email through `PATCH /api/admin/me` (it needs
`currentPassword`; changing the password revokes other sessions).

On deploy, run migrations once before the new instance takes traffic (an advisory lock prevents
clashes if several instances run them at the same time):

```bash
docker run --rm -e DATABASE_URL=postgres://user:pass@host:5432/db my-project migrate up
```

The full flow, including destructive migrations and rollback: [Migrations on deploy](/production/migrations).
The checklist before going live: [Security checklist](/production/security).

## Building the base image

```bash
docker build -t kancilbase --build-arg VERSION=v0.1.0 .
```

Three stages: build the admin UI (Node 22), a static Go binary (`CGO_ENABLED=0`), then an Alpine
runtime with CA certificates and a healthcheck against `/api/health` (liveness). For
orchestrators, `GET /api/health?ready=1` is readiness (database, migrations, realtime) and
`GET /api/metrics` serves Prometheus metrics, enabled only when `KANCIL_METRICS_TOKEN` is set; see
[Observability](/production/observability). `--build-arg MINIMAL=1` builds without esbuild (`.ts`
files in `kb_hooks/` are refused; smaller).
