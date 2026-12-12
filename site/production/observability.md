# Observability: health, readiness, metrics

Three endpoints, none with an external dependency (metrics are written by hand in `internal/metrics`).

| Endpoint | Access | Contents |
| --- | --- | --- |
| `GET /api/health` | public | **Liveness**: only a database ping. 200 `{"code":200,"message":"OK"}`, 503 when the database is unreachable. Used by the Docker `HEALTHCHECK`. |
| `GET /api/health?ready=1` or `GET /api/health/ready` | public | **Readiness**: the database, system migrations, and the realtime listener. |
| `GET /api/metrics` | `Authorization: Bearer <token>`, opt-in | Metrics in the Prometheus 0.0.4 text format. |

## Readiness

The same as liveness when `ready` is empty or `0`. With `ready=1` (or `true`) it checks:

| Check | `ok` | `fail` / other |
| --- | --- | --- |
| `database` | the ping succeeds (3 second limit) | `fail` |
| `migrations` | every system migration (`migrate.System()`) is recorded in `_migrations` | `fail` (one is not applied, or the table cannot be read); `unknown` when the database is down |
| `realtime` | the broker is ready and the `LISTEN` connection is up | `starting` (no first `LISTEN` yet), `fail` (`LISTEN` dropped, reconnecting), `disabled` (no broker; does not cause a 503) |

All good: 200 `{"code":200,"message":"OK","checks":{...}}`. Any failure: **503** with
`{"code":503,"message":"Belum siap melayani trafik.","data":{"checks":{...}}}` (the message means
"Not ready to serve traffic"). Only the check names and their statuses are sent, with no error
messages or connection details, because this endpoint is public. Use readiness for a
`readinessProbe`/load balancer and liveness for a `livenessProbe`: a database that is briefly slow
should take an instance out of rotation, not get it restarted.

## Metrics

Enabled **only when `KANCIL_METRICS_TOKEN` is set** (at least 16 characters, for example
`openssl rand -hex 24`; shorter is refused at start). Without a token the endpoint is not registered
at all (404, the same as a path that does not exist) and no recording middleware is installed, so
there is no runtime cost.

```bash
export KANCIL_METRICS_TOKEN=$(openssl rand -hex 24)
curl -H "Authorization: Bearer $KANCIL_METRICS_TOKEN" http://localhost:8090/api/metrics
```

```yaml
# prometheus.yml
scrape_configs:
  - job_name: kancil
    metrics_path: /api/metrics
    authorization: { type: Bearer, credentials_file: /etc/prometheus/kancil.token }
    static_configs: [{ targets: ["kancil:8090"] }]
```

- The token is compared in constant time. No header, a scheme other than `Bearer`, or a wrong token:
  **401** with `WWW-Authenticate: Bearer`. A superuser session is **not** a substitute for this token.
- Wrong guesses are limited per IP: 10 per minute, then **429** `Retry-After` (also for the correct
  token until the window passes); a legitimate scrape resets the count. The token never enters a log, a
  response, or an error message; the startup banner only names the variable.
- The response is `text/plain; version=0.0.4; charset=utf-8` with `Cache-Control: no-store`.

### Metric list

| Metric | Type | Labels | Contents |
| --- | --- | --- | --- |
| `kancil_http_requests_total` | counter | `method`, `route`, `status` | Requests per method, **mux route pattern** (for example `/api/collections/{collection}/records/{id}`), and status. |
| `kancil_http_request_duration_seconds` | histogram | `method`, `route` | Duration; buckets 5 ms … 10 s. An SSE stream is recorded when the connection drops. |
| `kancil_http_requests_in_flight` | gauge | | Requests currently running. |
| `kancil_realtime_clients` | gauge | | Active SSE connections on this instance. |
| `kancil_realtime_listener_up` | gauge | | 1 when `LISTEN` is connected. |
| `kancil_realtime_events_total`, `_delivered_total`, `_filtered_total` | counter | | Events processed, sent to clients, and filtered out. |
| `kancil_request_log_queue_length`, `_queue_capacity` | gauge | | Request log entries (P3-B9) waiting to be written to `_logs`, and the queue capacity. A length that keeps approaching the capacity means `_logs` writes are not keeping up. |
| `kancil_request_log_dropped_total` | counter | | Request log entries dropped because the queue was full since the process started (monotonic; unlike the count in the log, which resets on every report). |
| `kancil_housekeeping_runs_total` | counter | `result` (`ok`, `error`, `skipped`) | Housekeeping rounds on this instance; `skipped` = another instance is working. |
| `kancil_housekeeping_rows_total` | counter | `step` | Rows deleted or changed per step (`sessions`, `auth_tokens`, `oauth_states`, `orphan_sessions`, `orphan_tokens`, `realtime_outbox`, `cron_runs`, `logs`). |
| `kancil_housekeeping_last_run_timestamp_seconds`, `_last_run_duration_seconds`, `_last_run_failed` | gauge | | The time (unix; 0 = none yet), duration, and failure status of the latest round that actually did work. Alert when the timestamp is older than several times `KANCIL_HOUSEKEEPING_INTERVAL`. |
| `kancil_db_pool_connections` | gauge | `state` (`acquired`, `idle`, `constructing`) | pgx pool connections. |
| `kancil_db_pool_max_connections` | gauge | | The pool limit. |
| `kancil_db_pool_acquire_total`, `_wait_total`, `_canceled_total`, `_seconds_total` | counter | | Connection acquisitions, those that had to wait (pool full), those cancelled, and the total wait time. |
| `kancil_file_uploads_total` | counter | `result` (`ok`, `failed`) | `POST /api/files` uploads that reached storage. |
| `kancil_file_upload_bytes_total` | counter | | Bytes of successful uploads. |
| `kancil_build_info` | gauge | `version` | Always 1. |
| `kancil_process_start_time_seconds` | gauge | | The process start time (unix). |
| `go_goroutines`, `go_memstats_bytes{kind}`, `go_gc_cycles_total` | gauge/counter | | The Go runtime. |
| `kancil_metrics_dropped_series_total` | counter | | New series dropped for exceeding the limit of 2000 series per metric. |

**Cardinality is controlled**: the `route` label is the matching mux pattern, not the URL, so ids
and queries do not become series. The catch-all pattern `/` (JS custom endpoints and unknown
paths) and requests with no route are merged as `route="other"`; methods other than
GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS become `OTHER`. Metrics are per instance (in memory);
aggregate them in Prometheus.

## Binary size impact

Measured with `scripts/build.sh` (linux/amd64, UI embedded), the commit before vs after this change:
27,189,432 → 27,275,448 bytes, **+86,016 bytes (+0.32%)**. The CI gate (`size-gate.sh`) uses the
runner's numbers and still applies (limit 30 MB, growth ≤ 10%).
