# KancilBase

[![Go CI](https://github.com/Ramdhannp/kancilbase/actions/workflows/go.yml/badge.svg)](https://github.com/Ramdhannp/kancilbase/actions/workflows/go.yml)
[![UI CI](https://github.com/Ramdhannp/kancilbase/actions/workflows/ui.yml/badge.svg)](https://github.com/Ramdhannp/kancilbase/actions/workflows/ui.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**The lightest open-source BaaS built on PostgreSQL.** *"Cilik, irit, lincah"* — small, frugal, nimble.

> 🇮🇩 Versi Indonesia: [README.id.md](README.id.md)

*Kancil* is the mouse-deer of Javanese folklore: tiny, but it outsmarts everyone. KancilBase
follows that spirit: one static Go binary (no CGO), an embedded admin UI, and PostgreSQL as the
only dependency. No extra services to run.

> **Status:** `v0.5.0` is the first release and is production-ready. What it contains and what
> changed (including breaking changes) is in [CHANGELOG.md](CHANGELOG.md); the security review is in
> [`docs/security-audit-v0.5.md`](docs/security-audit-v0.5.md).
>
> The admin UI at `/_/` is connected to the real API: a fresh install shows the setup page, and
> every change reaches the database.

<p align="center">
  <img src="docs/assets/notes-demo.gif" alt="Demo: kancil dev with the example migrations, then the notes app (sign up, own notes, file attachment, realtime across tabs)" width="720">
  <br><em>From <code>kancil dev</code> to a running app: <a href="examples/notes">examples/notes</a> (SDK, owner rules, realtime, attachments).</em>
</p>

## Features

| Area | What you get |
| --- | --- |
| Collections | Collections and typed fields, REST CRUD with filter, sort, `expand`, and `fields`. |
| Access rules | Per-operation rules written in a small expression language, compiled to parameterised SQL. |
| Auth | Email/password, JWT with rotating refresh tokens, OAuth2 (Google, GitHub) with PKCE, email verification and password reset over SMTP. |
| Migrations | DDL + metadata migrations with checksums, drift detection, advisory locks, `migrate up/down/status/snapshot`, and a schema lock in production. |
| Files & media | Local, PostgreSQL, and S3-compatible storage drivers, signed URLs, size limits, quotas, background cleanup. |
| JS hooks | `kb_hooks/` with before/after record hooks, `routerAdd`, `cronAdd`; TypeScript via embedded esbuild, hot reload in dev. |
| Realtime | Server-Sent Events with an outbox, `LISTEN/NOTIFY`, replay with `Last-Event-ID`, and rule-checked fan-out. Hidden fields never leave the server. |
| Plugins | Compiled-in Go plugins (hooks, routes, jobs) with official Midtrans, Xendit, and WhatsApp OTP plugins. |
| Admin UI | React admin panel embedded in the binary and served at `/_/` (setup page, collections, rules, records, files, logs, and more). |

Features by release are listed in [CHANGELOG.md](CHANGELOG.md).

## Quickstart

You need PostgreSQL 14 or newer for production. For trying things out you do not need to install
it: both paths below start one for you.

### Path A: Docker Compose

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
docker compose up
```

This starts PostgreSQL, applies migrations, and serves KancilBase at <http://localhost:8090>.
Create the first superuser from the terminal, or open the admin UI at <http://localhost:8090/_/>
and use its setup page:

```bash
docker compose exec kancil kancil superuser create --email admin@example.com
```

To run the released image instead of building it, use `ghcr.io/ramdhannp/kancilbase:v0.5.0`
(multi-arch: amd64 and arm64). Details: [site/production/docker.md](site/production/docker.md).

### Path B: `kancil dev`

Prebuilt binaries for Linux and macOS (amd64, arm64) and Windows (amd64) are attached to each
[GitHub Release](https://github.com/Ramdhannp/kancilbase/releases) as `kancil_<version>_<os>_<arch>`
archives with `checksums.txt` and an SBOM. Unpack one and run `./kancil dev`.

To build from source you need Go 1.27+ and Node.js 22+:

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
(cd ui && npm ci && npm run build:embed)
go run ./cmd/kancil dev
```

With `DATABASE_URL` empty, `kancil dev` downloads a local PostgreSQL 16 once into
`~/.kancilbase/` (internet required on first run), keeps project data in `./kb_data`, applies
pending migrations, and prints the admin UI and API addresses.

Create the first superuser while the server is running. The local PostgreSQL's connection URL is
not printed, so use the one-time setup endpoint (it answers `403` once a superuser exists):

```bash
curl -X POST http://localhost:8090/api/admin/setup \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.com","password":"choose-a-strong-password"}'
```

The response contains a token to use as `Authorization: Bearer <token>` on `/api/admin/*`.
(If you run `kancil dev` with your own `DATABASE_URL`, `kancil superuser create --email …` works too.)

In dev mode, schema changes made through the admin API (`/api/admin/collections`) are written
as files to `./migrations` (also when you make the change in the admin UI), and JS hooks in
`./kb_hooks` reload automatically.

Run `kancil --help` or `kancil <command> --help` for all commands and flags.

## Documentation

The documentation (English and Indonesian, VitePress sources in [`site/`](site)) is not hosted
anywhere: the `site/` folder is the documentation. Read it as Markdown in the [`site/`](site) folder of this repository, or run it locally
with `cd site && npm ci && npm run dev`. The main pages:

- Guides: [Quickstart](site/guide/quickstart.md), [Collections](site/guide/collections.md), [Access rules](site/guide/rules.md), [Auth](site/guide/auth.md), [Files](site/guide/files.md), [JS hooks](site/guide/hooks.md), [Realtime](site/guide/realtime.md), [Plugins](site/guide/plugins.md), [JS SDK](site/guide/sdk.md), [CLI reference](site/guide/cli.md)
- Production: [Docker and deployment](site/production/docker.md), [environment reference](site/production/env.md), [migrations on deploy](site/production/migrations.md), [reverse proxy](site/production/proxy.md), [CORS](site/production/cors.md), [multiple instances](site/production/multi-instance.md), [observability](site/production/observability.md), [request logs](site/production/logs.md), [housekeeping](site/production/housekeeping.md), [backup and restore](site/production/backup.md), [security checklist](site/production/security.md)
- Reference: [Realtime SSE](site/reference/realtime-sse.md), [writing Go plugins](site/reference/plugin-authoring.md), [plugin hooks](site/reference/plugin-hooks.md), [`_plugins` schema](site/reference/plugins-schema.md), [Midtrans](site/reference/plugin-midtrans.md), [Xendit](site/reference/plugin-xendit.md), [WhatsApp OTP](site/reference/plugin-otp-whatsapp.md)
- [Quickstart audit](docs/quickstart-audit.md) (internal)
- [Admin UI](ui/README.md)

## Contributing and security

- Contributions are welcome: read [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).
- Found a vulnerability? Do **not** open a public issue. Follow [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
