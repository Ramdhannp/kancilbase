# Production security checklist

Tick everything before the instance is reachable from the internet. The section
[Trade-offs you should know about](#trade-offs-you-should-know-about) below explains design limits
that configuration cannot remove.

## Before going live

**Network and TLS**

- [ ] **TLS terminates at the reverse proxy.** KancilBase only speaks HTTP; put a proxy with a valid
  certificate in front, redirect HTTP to HTTPS, and enable HSTS on the proxy.
- [ ] **Extra security headers are set on the proxy.** KancilBase sends `X-Content-Type-Options:
  nosniff` and `Referrer-Policy: no-referrer` on API responses, a CSP `sandbox` for files, and
  `X-Frame-Options: DENY` plus `frame-ancestors 'none'` on the admin UI. HSTS and a full CSP for the
  admin UI are not sent by the server; add them on the proxy and test your admin UI.
- [ ] **`KANCIL_TRUSTED_PROXIES`** lists only the CIDRs of proxies/load balancers that are really on
  the path, and the proxy **overwrites** `X-Forwarded-For` ([Reverse proxy](/production/proxy)).
  Without it every client looks like one address and every rate limiter is wrong.
- [ ] **`KANCIL_PUBLIC_URL`** is set to the public `https` URL.
- [ ] **Restrict access to `/_/` and `/api/admin/*`** on the proxy (VPN, an IP allowlist, or an SSO
  proxy) when admins do not need to reach it from the internet. Neither takes part in CORS, but
  both can still be opened directly from any browser.
- [ ] **`/api/metrics` is not exposed publicly** and, when used, `KANCIL_METRICS_TOKEN` is random
  (`openssl rand -hex 24`). Restrict it on the proxy too.
- [ ] **CORS** only for the origins really in use (`KANCIL_CORS_ORIGINS=https://app.example.com`).
  Avoid `*` for an app with login ([CORS](/production/cors)).
- [ ] The proxy's body size limit (`client_max_body_size`) ≥ the largest file field limit.

**Secrets and accounts**

- [ ] **`KANCIL_ENV=production`** is set. The Docker image does not set it, and the default is `dev`.
- [ ] **The first superuser is protected**: create it with `kancil superuser create`, or set
  `KANCIL_SETUP_TOKEN` (≥ 16 random characters) before the instance becomes reachable. Without
  either, whoever opens the admin UI first becomes the superuser.
- [ ] **All secrets come from the environment or a secret manager**, not from the image, the
  repository, or a committed compose file: `DATABASE_URL`, `KANCIL_FILE_SECRET`, `KANCIL_S3_*`,
  `KANCIL_SMTP_*`, `KANCIL_METRICS_TOKEN`, plugin keys. Never through command-line flags (visible in
  the process list).
- [ ] **`KANCIL_FILE_SECRET`** (≥ 32 bytes) is the same on every instance.
- [ ] **Strong, unique superuser passwords**; create superuser accounts per person, not shared.
- [ ] **Rotate leaked secrets**: the setup/metrics token, S3/SMTP keys, plugin keys, and the OAuth2
  client secret at the provider's dashboard, then update them in KancilBase.

**Database**

- [ ] **PostgreSQL is not exposed to the internet**; only KancilBase (and operators) can reach it.
- [ ] **The database connection is encrypted** when it crosses an untrusted network
  (`sslmode=require` or `verify-full` in `DATABASE_URL`).
- [ ] **A dedicated database and role for KancilBase.** The role needs DDL rights (system migrations
  run at start and `migrate up` changes the schema); do not use the Postgres superuser.
- [ ] **Regular backups whose restore you have practised** ([Backup and restore](/production/backup)).
  A backup contains the JWT secret and OAuth2 client secrets: encrypt it and restrict access.

**Application**

- [ ] **Every collection has a deliberate rule.** A new collection is locked; open only what is
  needed, test with the **Access Tester**, and avoid `@public` for `create`/`update`/`delete`
  ([Access rules](/guide/rules)).
- [ ] **Open sign-up only when you want it** (the auth collection's `create` rule), and consider
  requiring `@request.auth.verified = true` for sensitive actions.
- [ ] **File fields**: strict `mimeTypes` and `maxSizeMB`; `public` only for files that are really public.
- [ ] **The production schema stays locked** (the default). Change the schema through reviewed
  migrations ([Migrations on deploy](/production/migrations)).
- [ ] **Payment plugins** use `amount_source=collection` and an orders `view` rule that limits who may
  bill an order; provider callbacks are registered with an `https` URL.
- [ ] **JS hooks are reviewed like server code**: a hook runs with full database rights
  (`$app.db()`), and a public custom endpoint must validate its own input.
- [ ] **Proxy logs do not record the query string** for `/api/realtime` (see below).
- [ ] **Extra rate limits** on the load balancer when running several instances
  ([Multiple instances](/production/multi-instance)).
- [ ] **Monitor** `/api/health?ready=1` and the metrics ([Observability](/production/observability)).
- [ ] **Follow security updates.** Report vulnerabilities privately through GitHub Security Advisories
  ([SECURITY.md](https://github.com/Ramdhannp/kancilbase/blob/develop/SECURITY.md)).

## Trade-offs you should know about

Some limits are known design decisions, not configuration mistakes.
The full pre-release review is in [`docs/security-audit-v0.5.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/docs/security-audit-v0.5.md).

- **Refresh tokens are kept in `localStorage`.** The admin UI keeps the superuser's refresh token in
  `localStorage`, and the JS SDK's `LocalStorageAuthStore` does the same for app users. A script that
  is successfully injected into the same origin (XSS) can read it and use it until the session ends
  (7 days) or is revoked. Mitigations: a strict Content Security Policy on the proxy, no untrusted
  third-party scripts, the SDK's default `MemoryAuthStore` when persistence is not needed, and
  revoking sessions through the session endpoints. A stolen access token alone cannot turn into a
  permanent takeover: changing a user's `password` or `email` needs the current password
  (`oldPassword`, with the login rate limit), and a password change revokes the other sessions
  ([Auth guide](/guide/auth#changing-your-password-or-email)).
- **The admin token is in the `/api/realtime` query string.** `EventSource` cannot send headers, so
  browsers send the access token as `?token=`. KancilBase's request log records only the **path**
  (no query), but **the logs of a proxy, load balancer, or CDN in front of it may record the full
  URL**. Turn off query-string logging for `/api/realtime` there. Access tokens live 15 minutes and
  the stream closes when the token expires, so a token that leaks into a log goes stale quickly.
- **The OAuth2 client secret is stored in the database.** It is saved through
  `PATCH /api/admin/settings/oauth2`, is not encrypted in the database (encrypting secrets in the
  database is out of scope for plan 3), and is never returned through the API. By contrast, plugin
  secrets and SMTP credentials come **only** from the environment. The JWT signing secret is also
  in the database. As a result anyone who can read the database (or its backup) can forge tokens:
  protect both as secrets.
- **Rate limits are per instance.** The login, upload, and anonymous realtime limiters live in each
  instance's memory; with N instances the effective limit can be N times larger. Put limiters on the
  load balancer for strict limits.
- **The realtime performance cost.** The outbox makes every write write one extra row; in the
  synthetic load test this lowers write throughput by about 22.5%. The explanation and numbers:
  [Realtime](/guide/realtime#performance-cost) and
  [`bench/RESULTS.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/RESULTS.md#analisis-overhead-outbox-247)
  (issue #247).
- **No TLS and no full set of security headers in the server.** See the list above.
- **Pre-release status.** Until `v0.5.0` ships, do not run critical production workloads.
