-- Migrasi proyek untuk uji multi-instance (deploy/multi/): tabel penanda eksekusi job cron.
-- Dijalankan bersamaan oleh dua instance lewat `kancil migrate up` (advisory lock: satu menang, satu menunggu).
CREATE TABLE IF NOT EXISTS mi_ticks (
  id           bigserial PRIMARY KEY,
  job          text        NOT NULL,
  scheduled_at text        NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now()
);
