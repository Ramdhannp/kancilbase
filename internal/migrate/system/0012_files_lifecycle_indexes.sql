-- Indeks untuk siklus hidup berkas: penandaan saat field/collection dihapus atau diganti nama
-- (cari berkas per tujuan) dan purge baris `deleted` yang sudah melewati masa simpan.
CREATE INDEX IF NOT EXISTS _files_target_idx ON _files (target_collection, target_field)
  WHERE status IN ('pending', 'attached');
CREATE INDEX IF NOT EXISTS _files_deleted_at_idx ON _files (deleted_at)
  WHERE status = 'deleted';
