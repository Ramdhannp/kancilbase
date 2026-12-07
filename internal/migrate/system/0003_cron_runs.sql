-- Riwayat dan kunci job cronAdd. Satu baris per (job, menit terjadwal): PRIMARY KEY memastikan
-- hanya satu instance yang mengklaim tiap jadwal, walau banyak instance berjalan bersamaan.
-- status: running | ok | error | skipped (job yang sama masih berjalan dari jadwal sebelumnya).
CREATE TABLE IF NOT EXISTS _cron_runs (
  job          text        NOT NULL,
  scheduled_at timestamptz NOT NULL,
  instance     text        NOT NULL,
  status       text        NOT NULL DEFAULT 'running'
                           CHECK (status IN ('running', 'ok', 'error', 'skipped')),
  started_at   timestamptz NOT NULL DEFAULT now(),
  finished_at  timestamptz,
  duration_ms  integer,
  error        text,
  PRIMARY KEY (job, scheduled_at)
);

CREATE INDEX IF NOT EXISTS _cron_runs_started_idx ON _cron_runs (started_at DESC);
