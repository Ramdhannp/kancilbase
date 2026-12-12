-- Skema riwayat aturan akses (PRD 6.1 `_logs`, 2.3).
--
-- Riwayat perubahan rule tetap disimpan di _logs (lihat 0002), satu baris per operasi yang
-- berubah. Migrasi ini menambah dua jaminan untuk halaman Aturan Akses (riwayat semua
-- collection, pulihkan versi lama):

-- 1. Bentuk baris rule_change dijaga database, seperti rules (0002) dan fields (0008):
--    riwayat yang rusak tidak bisa tersimpan, jadi "pulihkan" tidak pernah memasang rule dari
--    data yang tidak sah. Baris _logs jenis lain tidak terpengaruh.
--    NOT VALID: hanya berlaku untuk baris baru; riwayat lama tidak diperiksa ulang sehingga
--    migrasi tidak gagal di database yang sudah berjalan.
CREATE OR REPLACE FUNCTION _kb_rule_change_valid(data jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
  SELECT data IS NULL
    OR data ->> 'kind' IS DISTINCT FROM 'rule_change'
    -- COALESCE: kunci yang hilang menghasilkan NULL, dan CHECK menganggap NULL lolos.
    OR COALESCE((
      (data ->> 'collectionId') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
      AND jsonb_typeof(data -> 'collection') = 'string'
      AND (data ->> 'op') IN ('list', 'view', 'create', 'update', 'delete')
      AND jsonb_typeof(data -> 'before') IN ('null', 'string')
      AND jsonb_typeof(data -> 'after') IN ('null', 'string')
      AND (data -> 'before') IS DISTINCT FROM (data -> 'after')
      AND jsonb_typeof(data -> 'actor') = 'string'
      AND (NOT data ? 'reason' OR jsonb_typeof(data -> 'reason') IN ('null', 'string'))
      AND (NOT data ? 'recordedIn' OR jsonb_typeof(data -> 'recordedIn') IN ('null', 'string'))
    ), false);
$$;

ALTER TABLE _logs DROP CONSTRAINT IF EXISTS _logs_rule_change_shape;
ALTER TABLE _logs ADD CONSTRAINT _logs_rule_change_shape CHECK (_kb_rule_change_valid(data)) NOT VALID;

-- 2. Riwayat lintas collection (GET /api/admin/rules/history) diurutkan terbaru dulu tanpa
--    memindai seluruh _logs. Index per collection dari 0002 tetap dipakai riwayat satu collection.
CREATE INDEX IF NOT EXISTS _logs_rule_changes_recent_idx
  ON _logs (created_at DESC, id DESC)
  WHERE data ->> 'kind' = 'rule_change';
