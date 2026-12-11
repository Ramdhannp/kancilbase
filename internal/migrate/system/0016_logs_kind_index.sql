-- Penyaringan GET /api/admin/logs per jenis entri (data.kind) tanpa memindai seluruh _logs, terbaru dulu.
-- Urutan sama dengan endpoint (created_at DESC, id DESC); indeks created_at dari 0001 melayani saringan waktu saja.
CREATE INDEX IF NOT EXISTS _logs_kind_recent_idx
  ON _logs ((data ->> 'kind'), created_at DESC, id DESC);
