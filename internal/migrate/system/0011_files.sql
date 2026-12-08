-- Berkas & media (PRD 6.1: _files, _file_chunks, _record_files).
--
-- _files hanya menyimpan METADATA berkas. Isinya ada di driver penyimpanan: disk lokal atau S3
-- (storage_key), atau tabel _file_chunks untuk driver postgres. Setiap berkas mencatat driver-nya
-- sendiri, jadi mengganti driver aktif hanya memengaruhi upload baru.
--
-- Siklus status: pending (diunggah, belum dipasang ke record) → attached (dipasang) →
-- pending_delete (diminta dihapus; isi dibersihkan job) → deleted (isi sudah hilang, baris
-- metadata tetap sebagai jejak). pending yang tidak dipasang sampai files.orphan_ttl_hours dibersihkan
-- job yang sama. Kolom waktu mengikuti status; constraint di bawah menjaganya di database.
CREATE TABLE IF NOT EXISTS _files (
  id                     uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
  storage_driver         text        NOT NULL CHECK (storage_driver IN ('local', 's3', 'postgres')),
  -- Path/key objek untuk local dan s3; NULL untuk postgres (isinya ada di _file_chunks).
  storage_key            text        CHECK (storage_key IS NULL OR storage_key <> ''),
  original_name          text        NOT NULL CHECK (original_name <> '' AND char_length(original_name) <= 255),
  -- Nama acak yang dipakai saat disimpan; nama asli tidak pernah menjadi path di disk.
  stored_name            text        NOT NULL CHECK (stored_name <> '' AND char_length(stored_name) <= 255),
  -- MIME hasil deteksi magic bytes, bukan header kiriman klien.
  mime_type              text        NOT NULL CHECK (mime_type <> ''),
  size_bytes             bigint      NOT NULL CHECK (size_bytes >= 0),
  -- Opsional, heksadesimal huruf kecil (SHA-256 = 64 karakter).
  checksum_sha256        text        CHECK (checksum_sha256 IS NULL OR checksum_sha256 ~ '^[0-9a-f]{64}$'),
  -- Tujuan yang dideklarasikan saat upload (dipakai memvalidasi saat berkas dipasang).
  target_collection      text,
  target_field           text,
  -- Pengunggah; tanpa foreign key karena bisa dari users, collection auth lain, atau _superusers.
  uploaded_by_collection text,
  uploaded_by_id         uuid,
  is_public              boolean     NOT NULL DEFAULT false,
  status                 text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'attached', 'pending_delete', 'deleted')),
  created_at             timestamptz NOT NULL DEFAULT now(),
  attached_at            timestamptz,
  delete_requested_at    timestamptz,
  deleted_at             timestamptz,

  -- postgres ⇔ tanpa storage_key; local/s3 wajib punya.
  CONSTRAINT _files_key_driver CHECK ((storage_driver = 'postgres') = (storage_key IS NULL)),
  -- Tujuan dan pengunggah selalu utuh: kedua kolomnya terisi, atau keduanya kosong.
  CONSTRAINT _files_target_pair CHECK ((target_collection IS NULL) = (target_field IS NULL)),
  CONSTRAINT _files_uploader_pair CHECK ((uploaded_by_collection IS NULL) = (uploaded_by_id IS NULL)),
  -- Kolom waktu mengikuti status.
  CONSTRAINT _files_status_times CHECK (
    CASE status
      WHEN 'pending'        THEN attached_at IS NULL AND delete_requested_at IS NULL AND deleted_at IS NULL
      WHEN 'attached'       THEN attached_at IS NOT NULL AND delete_requested_at IS NULL AND deleted_at IS NULL
      WHEN 'pending_delete' THEN delete_requested_at IS NOT NULL AND deleted_at IS NULL
      WHEN 'deleted'        THEN delete_requested_at IS NOT NULL AND deleted_at IS NOT NULL
    END
  )
);

-- Job pembersihan: pending yang kedaluwarsa dan pending_delete yang siap dibersihkan.
CREATE INDEX IF NOT EXISTS _files_status_created_idx ON _files (status, created_at);
CREATE INDEX IF NOT EXISTS _files_status_delete_idx ON _files (status, delete_requested_at);
CREATE INDEX IF NOT EXISTS _files_uploaded_by_idx ON _files (uploaded_by_id);
-- Satu objek di driver hanya boleh dimiliki satu baris metadata.
CREATE UNIQUE INDEX IF NOT EXISTS _files_storage_key_idx ON _files (storage_driver, storage_key) WHERE storage_key IS NOT NULL;

-- Isi berkas untuk driver postgres, dipotong agar upload tetap streaming tanpa menampung berkas
-- di memori. Terhapus otomatis bersama baris _files.
CREATE TABLE IF NOT EXISTS _file_chunks (
  file_id     uuid    NOT NULL REFERENCES _files (id) ON DELETE CASCADE,
  chunk_index integer NOT NULL CHECK (chunk_index >= 0),
  data        bytea   NOT NULL CHECK (octet_length(data) > 0),
  PRIMARY KEY (file_id, chunk_index)
);

-- Potongan hanya boleh milik berkas ber-driver postgres; berkas local/s3 yang punya potongan
-- berarti ada bug di penulisnya dan isinya tidak akan pernah dibaca atau dibersihkan.
CREATE OR REPLACE FUNCTION _file_chunks_check_driver() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  d text;
BEGIN
  SELECT storage_driver INTO d FROM _files WHERE id = NEW.file_id;
  IF d IS DISTINCT FROM 'postgres' THEN
    RAISE EXCEPTION '_file_chunks: berkas % memakai driver %, bukan postgres', NEW.file_id, d
      USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS _file_chunks_check_driver ON _file_chunks;
CREATE TRIGGER _file_chunks_check_driver BEFORE INSERT OR UPDATE OF file_id ON _file_chunks
  FOR EACH ROW EXECUTE FUNCTION _file_chunks_check_driver();

-- Daftar berkas untuk field berkas dengan maxFiles > 1 (maxFiles = 1 memakai kolom uuid di tabel
-- record). Tidak ada foreign key ke tabel record dinamis, jadi integritas dijaga di transaksi
-- aplikasi: record dihapus → baris di sini dihapus di transaksi yang sama dan berkasnya ditandai
-- pending_delete. Job pembersihan juga menghapus baris yatim sebelum purge _files.
CREATE TABLE IF NOT EXISTS _record_files (
  collection text        NOT NULL CHECK (collection <> ''),
  record_id  uuid        NOT NULL,
  field      text        NOT NULL CHECK (field <> ''),
  file_id    uuid        NOT NULL REFERENCES _files (id) ON DELETE RESTRICT,
  position   integer     NOT NULL CHECK (position >= 0),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (collection, record_id, field, file_id),
  CONSTRAINT _record_files_position_key UNIQUE (collection, record_id, field, position)
);

-- Cari semua penautan satu berkas (cek "masih dipakai?" sebelum dihapus).
CREATE INDEX IF NOT EXISTS _record_files_file_idx ON _record_files (file_id);
