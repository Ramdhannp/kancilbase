-- Tabel log perubahan aturan akses.
--
-- Sebelumnya riwayat rule hanya ada di _logs (0002, 0009). _logs adalah log umum yang punya masa
-- retensi (PRD 6.3, default 30 hari), padahal riwayat rule adalah jejak audit dan sumber
-- "pulihkan" di halaman Aturan Akses. _rule_changes menyimpannya permanen dengan kolom bertipe.
-- Setiap perubahan tetap juga dicatat sebagai satu baris di _logs (PRD: "dicatat di _logs");
-- log_id menunjuk baris itu dan menjadi NULL bila baris _logs dibersihkan.
CREATE TABLE IF NOT EXISTS _rule_changes (
  id               bigserial PRIMARY KEY,
  -- Tanpa foreign key: riwayat tetap ada walau collection dihapus. collection menyimpan nama
  -- saat perubahan terjadi (id tetap sama saat di-rename).
  collection_id    uuid NOT NULL,
  collection       text NOT NULL,
  op               text NOT NULL CHECK (op IN ('list', 'view', 'create', 'update', 'delete')),
  before           text,
  after            text,
  actor            text NOT NULL DEFAULT '',
  actor_collection text,
  actor_id         uuid,
  env              text NOT NULL DEFAULT '' CHECK (env IN ('', 'dev', 'production')),
  reason           text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 500),
  -- File migrasi yang memuat perubahan ini; '' = belum ada di file (snapshot menyusulkannya).
  recorded_in      text NOT NULL DEFAULT '',
  ip               text,
  user_agent       text,
  log_id           bigint REFERENCES _logs (id) ON DELETE SET NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT _rule_changes_changed CHECK (before IS DISTINCT FROM after),
  CONSTRAINT _rule_changes_rule_length CHECK (char_length(before) <= 4096 AND char_length(after) <= 4096)
);

-- Riwayat satu collection, riwayat semua collection, dan perubahan yang belum masuk file migrasi.
CREATE INDEX IF NOT EXISTS _rule_changes_collection_idx ON _rule_changes (collection_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS _rule_changes_recent_idx ON _rule_changes (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS _rule_changes_unrecorded_idx ON _rule_changes (created_at DESC) WHERE recorded_in = '';
CREATE INDEX IF NOT EXISTS _rule_changes_log_idx ON _rule_changes (log_id);

-- Pindahkan riwayat yang sudah ada di _logs. id dipertahankan supaya rujukan lama (mis. id
-- entri riwayat yang ditampilkan admin UI) tetap menunjuk entri yang sama.
INSERT INTO _rule_changes (id, collection_id, collection, op, before, after, actor, actor_collection,
                           actor_id, env, reason, recorded_in, ip, user_agent, log_id, created_at)
SELECT l.id, (l.data ->> 'collectionId')::uuid, COALESCE(l.data ->> 'collection', l.collection, ''),
       l.data ->> 'op', l.data ->> 'before', l.data ->> 'after', COALESCE(l.data ->> 'actor', ''),
       l.actor_collection, l.actor_id,
       CASE WHEN l.data ->> 'env' IN ('dev', 'production') THEN l.data ->> 'env' ELSE '' END,
       left(COALESCE(l.data ->> 'reason', ''), 500), COALESCE(l.data ->> 'recordedIn', ''),
       l.ip, l.data ->> 'userAgent', l.id, l.created_at
FROM _logs l
WHERE l.data ->> 'kind' = 'rule_change'
  AND (l.data ->> 'collectionId') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
  AND (l.data ->> 'op') IN ('list', 'view', 'create', 'update', 'delete')
  AND (l.data -> 'before') IS DISTINCT FROM (l.data -> 'after')
ON CONFLICT (id) DO NOTHING;

SELECT setval(pg_get_serial_sequence('_rule_changes', 'id'),
              GREATEST((SELECT COALESCE(max(id), 0) FROM _rule_changes), (SELECT COALESCE(max(id), 0) FROM _logs), 1));

-- Riwayat kini dibaca dari _rule_changes; index rule_change di _logs tidak dipakai lagi.
DROP INDEX IF EXISTS _logs_rule_changes_idx;
DROP INDEX IF EXISTS _logs_rule_changes_recent_idx;
