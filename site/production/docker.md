# KancilBase with Docker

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
`POSTGRES_PASSWORD` (default `kancil-dev`), `KANCIL_ENV`, `KANCIL_PUBLIC_URL`.

The container runs as uid 1000. On Linux, the `./migrations` and `./kb_hooks` folders must be
writable by that uid (usually they already are, as they belong to the first user on the machine).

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

## Building the base image

```bash
docker build -t kancilbase --build-arg VERSION=v0.1.0 .
```

Three stages: build the admin UI (Node 22), a static Go binary (`CGO_ENABLED=0`), then an Alpine
runtime with CA certificates and a healthcheck against `/api/health` (liveness). For
orchestrators, `GET /api/health?ready=1` is readiness (database, migrations, realtime) and
`GET /api/metrics` serves Prometheus metrics, enabled only when `KANCIL_METRICS_TOKEN` is set; see
[observability.md](https://github.com/Ramdhannp/kancilbase/blob/develop/docs/observability.md).
