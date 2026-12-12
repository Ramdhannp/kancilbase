# Quickstart

From zero to your first record over the API in a few minutes. Every command on this page was run
against a binary built from the current code.

::: warning Pre-release
Release binaries and images ship with `v0.5.0`. Until then, run from source (Path B) or build
the image yourself with `docker compose up` (Path A).
:::

## Path A: Docker Compose

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
docker compose up
```

Compose starts PostgreSQL 16, runs `kancil migrate up`, and serves KancilBase at
<http://localhost:8090>. The services and production settings are described in
[Docker and deployment](/production/docker).

## Path B: `kancil dev`

You need Go 1.25+ and Node.js 22+ to build from source.

```bash
git clone https://github.com/Ramdhannp/kancilbase.git
cd kancilbase
(cd ui && npm ci && npm run build:embed)   # the admin UI is embedded in the binary
go run ./cmd/kancil dev
```

When `DATABASE_URL` is empty, `kancil dev` downloads a local PostgreSQL 16 once into
`~/.kancilbase/postgres/` (internet required on first run), keeps project data in `./kb_data`,
applies pending migrations, and prints the server addresses:

```text
  Admin UI   http://localhost:8090/_/
  REST API   http://localhost:8090/api/
  Health     http://localhost:8090/api/health (ready: http://localhost:8090/api/health?ready=1)

  No superuser yet. Open http://localhost:8090/_/ to create one,
  or run: kancil superuser create --email admin@example.com
```

(The banner is printed in Indonesian; the text above is translated.)

Cannot use `kancil dev` (unsupported platform, no internet, or running as root)? Set
`DATABASE_URL` to your own PostgreSQL 14+ or use Path A.

Two habits of `dev` mode are worth knowing:

- Every schema change (collection, field, rule) is also written as a **migration file** in
  `./migrations`. You commit those files and run them in production
  (see [Collections](/guide/collections#from-dev-to-production)).
- Files in `./kb_hooks` reload automatically when they change ([JS hooks](/guide/hooks)).

## 1. Create the first superuser

Pick one. Each works **once**: after a superuser exists the setup endpoint answers `403`.

**In the admin UI.** Open `http://localhost:8090/_/` and fill in the setup page. If the server
uses `KANCIL_SETUP_TOKEN`, the page also asks for that token.

**From the terminal** (needs `DATABASE_URL`; the password is prompted, or read from stdin):

```bash
echo 'choose-a-strong-password' | kancil superuser create --email admin@example.com --password-stdin
# ✓ Superuser admin@example.com created (id …). The setup page is now disabled.
```

**Over the API.** The response contains a token you can use right away:

```bash
curl -s -X POST http://localhost:8090/api/admin/setup \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.com","password":"choose-a-strong-password"}'
```

Passwords must be at least 10 characters, must not contain part of the email, must not be on the
common-password list, and must not be one repeated character. Keep the `token` from the response:

```bash
export TOKEN='eyJhbGciOi…'   # the "token" value from the response above
```

An access token is valid for 15 minutes. For longer sessions, log in again or use the refresh
token (see [Auth](/guide/auth)).

## 2. Create a collection and a field

A new collection is **always locked**: all rules are empty, so only superusers can read and write.
That is deliberate; you open access explicitly with rules.

```bash
B=http://localhost:8090
H1="Authorization: Bearer $TOKEN"; H2='Content-Type: application/json'

curl -s -X POST $B/api/admin/collections -H "$H1" -H "$H2" -d '{"name":"posts"}'
curl -s -X POST $B/api/admin/collections/posts/fields -H "$H1" -H "$H2" \
  -d '{"name":"title","type":"text","required":true}'
```

Each call returns the updated collection, the `sql` that ran, and the migration file it wrote
(in `dev` mode), for example `./migrations/1797057650_create_posts.sql`. Add `?dryRun=true` to see
the SQL without changing anything.

## 3. Open access with rules

```bash
curl -s -X PATCH $B/api/admin/collections/posts/rules -H "$H1" -H "$H2" \
  -d '{"rules":{"list":"@public","view":"@public"}}'
```

Anyone can now read `posts`, while writing stays superuser-only. The full rule syntax is in
[Access rules](/guide/rules).

## 4. Write and read records

```bash
# A superuser creates a record
curl -s -X POST $B/api/collections/posts/records -H "$H1" -H "$H2" -d '{"title":"Hello KancilBase"}'
# {"created_at":"…","id":"528086a8-…","title":"Hello KancilBase","updated_at":"…"}

# An anonymous caller lists records
curl -s $B/api/collections/posts/records
# {"page":1,"perPage":30,"totalItems":1,"totalPages":1,"items":[{…,"title":"Hello KancilBase",…}]}

# An anonymous caller tries to write: refused by the rule
curl -s -X POST $B/api/collections/posts/records -H "$H2" -d '{"title":"x"}'
# 403 {"code":403,"message":"Rule menolak akses.","data":{}}
```

::: info Error messages are in Indonesian
The `message` text of API errors is currently Indonesian. Rely on `code` (the HTTP status) and the
machine-readable fields in `data`, such as `data.code`, in your application.
:::

## 5. Next steps

- The full data model: [Collections and fields](/guide/collections)
- Who may do what: [Access rules](/guide/rules)
- Sign-up and login for your app's users: [Auth](/guide/auth)
- From a web app: [JS SDK](/guide/sdk)
- Every `kancil` command: [CLI reference](/guide/cli)
- Going live: [Docker and deployment](/production/docker).
