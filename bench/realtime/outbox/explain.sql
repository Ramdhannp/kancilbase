-- Bukti EXPLAIN untuk tinjauan indeks _realtime_outbox (#247), dari query nyata di internal/realtime/broker.go dan
-- internal/housekeeping/housekeeping.go. Jalankan di database KOSONG yang sudah dimigrasi (`kancil migrate up --yes`):
--
--   psql "$MICRO_DATABASE_URL" -f bench/realtime/outbox/explain.sql
--
-- Mengisi 600.000 baris (300.000 pertama berumur 10 menit), lalu EXPLAIN (ANALYZE, BUFFERS). DROP INDEX hanya di dalam
-- transaksi yang di-rollback. Menghapus semua baris _realtime_outbox di database itu.
\set ON_ERROR_STOP on
TRUNCATE _realtime_outbox RESTART IDENTITY;
INSERT INTO _realtime_outbox (collection, record_id, action, data, created_at)
SELECT 'rt_items', gen_random_uuid(), CASE WHEN g % 50 = 0 THEN 'delete' ELSE 'create' END,
       jsonb_build_object('title', 'w', 'seq', g),
       CASE WHEN g <= 300000 THEN now() - interval '10 minutes' ELSE now() END
FROM generate_series(1, 600000) g;
ANALYZE _realtime_outbox;

\echo '=== Q1 replay Last-Event-ID (broker.go): WHERE id > $1 AND (collection = ANY ...) ORDER BY id LIMIT 1001'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT id, collection, record_id::text, action, data, created_at FROM _realtime_outbox
WHERE id > 599000 AND (collection = ANY('{rt_items}') OR collection || '/' || record_id::text = ANY('{}')) ORDER BY id LIMIT 1001;

\echo '=== Q2 DeleteSince (broker.go): collection + record_id + action = delete + id > lastID, ORDER BY id DESC LIMIT 1'
SELECT record_id AS rid FROM _realtime_outbox WHERE action = 'delete' AND id > 590000 LIMIT 1 \gset
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT id, collection, record_id::text, action, data, created_at FROM _realtime_outbox
WHERE collection = 'rt_items' AND record_id = :'rid'::uuid AND action = 'delete' AND id > 580000 ORDER BY id DESC LIMIT 1;

\echo '=== Q4 dispatchID (broker.go): WHERE id = $1'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT id, collection, record_id::text, action, data, created_at FROM _realtime_outbox WHERE id = 599500;

\echo '=== A. purge (housekeeping.go) saat 300.000 baris kedaluwarsa (batch penuh)'
\echo '--- A1 dengan indeks created_at'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
\echo '--- A2 TANPA indeks created_at'
BEGIN;
DROP INDEX _realtime_outbox_created_idx;
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
ROLLBACK;

DELETE FROM _realtime_outbox WHERE id <= 299500;
ANALYZE _realtime_outbox;
\echo '=== B. langkah terakhir purge: tersisa 500 baris kedaluwarsa, 300.000 baris baru di belakangnya'
\echo '--- B1 dengan indeks created_at'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
\echo '--- B2 TANPA indeks created_at'
BEGIN;
DROP INDEX _realtime_outbox_created_idx;
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
ROLLBACK;
