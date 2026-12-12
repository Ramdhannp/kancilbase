\echo '=== A. Tabel 600.000 baris, 300.000 kedaluwarsa (batch purge penuh) ==='
\echo '--- A1 dengan indeks created_at'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
\echo '--- A2 TANPA indeks created_at (DROP INDEX di transaksi yang di-rollback)'
BEGIN; DROP INDEX _realtime_outbox_created_idx;
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
ROLLBACK;
DELETE FROM _realtime_outbox WHERE id <= 299500;
ANALYZE _realtime_outbox;
\echo '=== B. Langkah terakhir purge: tersisa 500 baris kedaluwarsa, 300.000 baris baru di belakangnya ==='
\echo '--- B1 dengan indeks created_at'
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
\echo '--- B2 TANPA indeks created_at'
BEGIN; DROP INDEX _realtime_outbox_created_idx;
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => 300) ORDER BY id LIMIT 1000;
ROLLBACK;
