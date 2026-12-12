# Benchmarks vs PocketBase and Supabase

A small, reproducible comparison of KancilBase with PocketBase and Supabase. This page summarizes it; the full tables,
exact versions, machine specs, and every methodological limit are in
[`bench/COMPARE.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/COMPARE.md), and the scripts to run it
yourself are in [`bench/compare/`](https://github.com/Ramdhannp/kancilbase/tree/develop/bench/compare).

::: warning Read this before quoting a number
- On this workload **KancilBase is slower than PocketBase for list and create**. We publish that as measured.
- It is one small scenario (1,000 records, 4 fields, one user) on a 4-core cloud VM where the load generator, the server,
  and PostgreSQL share the CPU. It is not a ranking.
- The architectures differ (KancilBase: Go + PostgreSQL; PocketBase: Go + embedded SQLite), so speed cannot be separated
  from the database choice.
:::

## What is measured

The same scenarios for every product, against one `items` collection/table with an access rule "signed-in users only":

- **list**: `GET` 30 records. **create**: `POST` one record. 300 sequential requests, then 32 concurrent connections for 10 s.
- **auth**: email + password login (the password hash dominates; see below).
- **realtime**: 50 SSE subscribers, 100 records written at 20/s; latency = receive time − send time.

## KancilBase vs PocketBase: 3 runs, one machine

KancilBase `058c2f8` against PocketBase v0.40.6 (built from source), medians of 3 runs.

| | KancilBase | PocketBase |
|---|---|---|
| list, 32 connections (req/s) | 1,449 | 2,244 |
| list, p50 with 1 connection (ms) | 2.31 | 1.01 |
| list, p95 with 32 connections (ms) | 28.0 | 34.1 |
| create, 32 connections (req/s) | 1,928 | 2,828 |
| login (logins/s, 4 connections) | 110 | 60 |
| realtime p50 / p99 / max (ms) | 4.49 / 12.03 / 20.08 | 4.02 / 9.31 / 12.25 |
| realtime delivered | 5,000 / 5,000 | 5,000 / 5,000 |

PocketBase wins list and create throughput. KancilBase has the tighter p95 under 32 concurrent connections. The login gap
reflects hash parameters (argon2id in KancilBase, bcrypt in PocketBase), not code speed. After the load, the `kancil`
process held 34–195 MB (timing-dependent) plus about 80 MB for PostgreSQL, so KancilBase plus its database is not smaller
than PocketBase in this test.

## All three products: 1 run on a GitHub runner

One run on a shared GitHub Actions runner (noisy). Supabase here is the minimal self-host stack (PostgreSQL + GoTrue +
PostgREST, pinned to the official compose versions) **without the API gateway**, and its **realtime is not measured**.

| | KancilBase | PocketBase | Supabase |
|---|---|---|---|
| list, 32 connections (req/s) | 1,552 | 2,889 | 1,993 |
| create, 32 connections (req/s) | 1,717 | 3,335 | 3,180 |
| login (logins/s, 4 connections) | 119 | 61 | 55 |

Supabase's GoTrue ran with its per-IP token rate limit relaxed (the default would block a benchmark). See the
[full write-up](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/COMPARE.md) for the biases that favor and
penalize each product.

## Run it yourself

```bash
PG_ADMIN_URL='postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable' \
  bench/compare/run.sh kancilbase pocketbase
```

The GitHub workflow **Benchmark pembanding** (manual, 3 runs) runs all three products. For KancilBase's own metrics
(binary size, startup, idle memory), see the [Docker and deployment guide](/production/docker) and `bench/RESULTS.md`.
