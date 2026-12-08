-- Registri plugin terpasang (PRD 6.1: _plugins).
--
-- Satu baris per plugin yang terpasang di instance ini. Kode plugin ada di binary; baris ini hanya
-- mencatat versi terpasang, konfigurasi, dan apakah plugin diaktifkan. Plugin yang baru terdaftar
-- NONAKTIF sampai admin menyalakannya (setelah konfigurasinya lengkap), jadi memasang plugin tidak
-- langsung membuka endpoint /api/plugins/<name>/… atau menjalankan hook-nya.
CREATE TABLE IF NOT EXISTS _plugins (
  id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
  -- Nama unik; juga segmen URL /api/plugins/<name>/…, jadi huruf kecil, angka, dan tanda hubung
  -- (tidak diawali angka/hubung, tidak berakhir atau berurutan dengan hubung), maksimal 40 karakter.
  name       text        NOT NULL UNIQUE
                         CONSTRAINT _plugins_name_format CHECK (char_length(name) <= 40 AND name ~ '^[a-z][a-z0-9]*(-[a-z0-9]+)*$'),
  -- Versi semver: 1.2.3, 1.2.3-rc.1, 1.2.3+build.5.
  version    text        NOT NULL
                         CONSTRAINT _plugins_version_format CHECK (version ~ '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$'),
  -- Pengaturan plugin: selalu objek JSON (kunci = nama pengaturan).
  config     jsonb       NOT NULL DEFAULT '{}'::jsonb
                         CONSTRAINT _plugins_config_object CHECK (jsonb_typeof(config) = 'object'),
  enabled    boolean     NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
