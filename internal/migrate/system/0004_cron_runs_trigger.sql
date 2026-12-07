-- Pemicu dan peringatan riwayat job cron.
-- trigger: schedule (jadwal) | manual (tombol "Jalankan sekarang" di admin).
-- warning: mis. durasi mendekati jarak antar jadwal, sehingga jadwal berikutnya bisa terlewat.
ALTER TABLE _cron_runs ADD COLUMN IF NOT EXISTS trigger text NOT NULL DEFAULT 'schedule';
ALTER TABLE _cron_runs DROP CONSTRAINT IF EXISTS _cron_runs_trigger_check;
ALTER TABLE _cron_runs ADD CONSTRAINT _cron_runs_trigger_check CHECK (trigger IN ('schedule', 'manual'));
ALTER TABLE _cron_runs ADD COLUMN IF NOT EXISTS warning text;
CREATE INDEX IF NOT EXISTS _cron_runs_job_idx ON _cron_runs (job, scheduled_at DESC);
