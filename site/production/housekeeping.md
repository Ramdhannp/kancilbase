# Housekeeping

System tables keep growing unless they are tended. KancilBase cleans them itself through
background jobs that run in `kancil serve` and `kancil dev`:

1. **Housekeeping** (sessions, tokens, the realtime outbox, `_logs`, and so on) runs every
   `KANCIL_HOUSEKEEPING_INTERVAL` (default 10 minutes; the first round 15 seconds after start).
   It is safe with many instances: one round is handled by only one instance (a PostgreSQL advisory
   lock), and deletion happens in batches of 1,000 rows (at most 100 batches per step per round) so a
   large table is not locked for long.
2. The **file cleaner** (every 5 minutes) and the **cron scheduler** (job history).

## What is cleaned and how long it is kept

| Data | Retention | How to change it |
| --- | --- | --- |
| Login sessions (`_sessions`) that expired or were revoked | 7 days afterwards | fixed |
| Verification/reset tokens (`_auth_tokens`) that expired | 24 hours afterwards | fixed |
| OAuth2 states (`_oauth_states`) that expired | immediately | fixed |
| Sessions and tokens of records that have been deleted | immediately | fixed |
| The realtime outbox (`_realtime_outbox`) | **5 minutes** (the `Last-Event-ID` replay window) | `KANCIL_REALTIME_OUTBOX_TTL` |
| Stale realtime connections (`_realtime_connections`, a dead instance) | once the heartbeat stops | fixed |
| Logs (`_logs`) | **30 days** | `PATCH /api/admin/settings/logs` `{ "retentionDays": n }` (1–3650; `0` = keep forever) or Settings → Logs |
| Cron history (`_cron_runs`) | 7 days (cleaned hourly); an orphaned `running` row is marked failed after 5 minutes | fixed |
| `pending` files that were never attached | **24 hours**, then cleaned | `files.orphan_ttl_hours` (see below) |
| The content of `pending_delete` files | removed by the cleaner shortly after the database change is COMMITted | — |
| File metadata rows that are `deleted` | 168 hours (7 days) | `files.purge_after_hours` (see below) |

`files.orphan_ttl_hours` and `files.purge_after_hours` are keys in the `_settings` table. There is
no endpoint or admin page to change them yet; change them with SQL (the value is a positive number of
hours, up to 87,600), for example:

```sql
INSERT INTO _settings (key, value) VALUES ('files.orphan_ttl_hours', '48')
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();
```

An invalid value is ignored and the default is used, so a wrong setting does not switch cleanup off.

### What is not cleaned

These tables have no automatic retention and grow as long as they are used. Watch their size and
prune them with SQL when needed:

- `_otp_logs` and `_payment_transactions` (the OTP and payment plugin logs; `_payment_transactions`
  is also a record of transactions you may need to keep for accounting).
- `_migrations` and the rule/schema change history (small, and best kept).
- Your own application data.

## Monitoring

The `kancil_housekeeping_*` metrics ([Observability](/production/observability)) show the rounds
that ran, the rows cleaned per step (`sessions`, `auth_tokens`, `oauth_states`, `orphan_sessions`,
`orphan_tokens`, `realtime_outbox`, `cron_runs`, `logs`), and the time of the latest round. Alert
when `kancil_housekeeping_last_run_timestamp_seconds` is older than several intervals, or
`kancil_housekeeping_last_run_failed` is 1. The result of every round that did work is also
recorded in `_logs` as `housekeeping.sweep`.

Shortening `KANCIL_HOUSEKEEPING_INTERVAL` makes cleanup more frequent but does not shorten the
retention above; the real realtime replay window = the outbox TTL up to the TTL plus the interval.
