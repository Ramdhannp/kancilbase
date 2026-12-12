# Running several KancilBase instances

KancilBase keeps no state in the process: sessions, tokens, OAuth2 state, the realtime outbox, cron
claims, and settings are in Postgres, so several instances can serve the same database behind a load
balancer. Two instances + nginx + Postgres + an S3 server (adobe/s3mock) are tested automatically by
`deploy/multi/` (the **Multi-instance** workflow: nightly, manual, and PRs that touch its test files).
To run it locally: `deploy/multi/run.sh` (Docker) or `deploy/multi/local.sh <binary>` (two
processes, no Docker; the LB and S3 are skipped).

## What is guaranteed (and tested)

| Behaviour | Mechanism |
|---|---|
| Simultaneous `kancil migrate up` | An advisory lock: one process applies the files, the others wait and then have nothing to do. Each file is recorded once. |
| Log in on one instance, refresh/use on another | Sessions and refresh tokens are in `_sessions`; refresh rotates, and an old token is refused everywhere; logout/revocation applies on every instance. |
| Consistent rules and errors | Rules and the schema are read from the database; A, B, and the LB answer the same status and message. |
| Realtime across instances | Outbox + `NOTIFY`: a write on A reaches an SSE subscriber on B. |
| Files across instances | The S3 or Postgres driver is shared; a file uploaded on A is fetched on B. The `local` driver (the process's disk) is **not** suitable for several instances. |
| Cron hooks | A `_cron_runs (job, scheduled_at)` row is claimed with `INSERT … ON CONFLICT DO NOTHING`: one schedule = one execution, on whichever instance. |
| OAuth2 | The state and login code are stored in `_oauth_states`/the code table: login starts on A, the callback lands on B, the code is exchanged on A. |

## Rate limits: per instance, not global

The rate limiters for login/sign-up (`auth.LoginLimiter`), file upload (30/minute per user), and
anonymous realtime connections (`KANCIL_REALTIME_ANON_MAX`, `…_PER_IP`) are kept **in each
instance's memory**. With N instances the effective limit can reach N times the written limit
(a round-robin load balancer spreads the attempts). The `ratelimit` test shows it: after A answers
429 for one identity, B still serves the same identity. A global Postgres-backed rate limit is out
of scope for plan 3. When you need a strict limit, put a rate limit on the load balancer (for
example `limit_req` in nginx).

## Configuration that must match

- The same `DATABASE_URL`; project migrations run once on deploy (`kancil migrate up`).
- `KANCIL_PUBLIC_URL` = the address clients see (the load balancer).
- `KANCIL_TRUSTED_PROXIES` containing the load balancer's CIDRs, so the real client address is
  used by the rate limiters and the anonymous limit ([proxy.md](proxy.md)).
- The same `KANCIL_FILE_SECRET` (the signed file URL key) and the same S3 credentials (`KANCIL_S3_*`)
  when using S3.
- The same `kb_hooks` folder (cron hooks run only once per schedule, but every instance must load the same jobs).
- The load balancer: turn off buffering for `/api/realtime` (SSE) and raise the read timeout (see `deploy/multi/nginx.conf`).
