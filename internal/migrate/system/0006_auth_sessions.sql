-- Sesi login (users, collection auth lain, dan _superusers memakai tabel yang sama).
--
-- Refresh token dirotasi setiap auth-refresh: baris sesi tetap satu per login, refresh_token_hash
-- diganti, dan hash sebelumnya disimpan di previous_token_hash. Token lama yang dipakai lagi
-- (di luar jeda singkat untuk dua tab yang refresh bersamaan) dianggap dicuri: sesi dicabut.
-- expires_at tidak bergeser saat refresh, jadi setelah masa berlakunya habis harus login ulang.
--
-- revoked tetap ada (dipakai job pembersihan dan kode lama); revoked_at + revoked_reason
-- membedakan "dicabut" dari "kedaluwarsa" untuk pesan di klien.
ALTER TABLE _sessions
  ADD COLUMN IF NOT EXISTS previous_token_hash text,
  ADD COLUMN IF NOT EXISTS last_refreshed_at  timestamptz,
  ADD COLUMN IF NOT EXISTS revoked_at         timestamptz,
  ADD COLUMN IF NOT EXISTS revoked_reason     text;

UPDATE _sessions SET revoked_at = created_at, revoked_reason = 'revoked'
  WHERE revoked AND revoked_at IS NULL;

ALTER TABLE _sessions DROP CONSTRAINT IF EXISTS _sessions_revoked_check;
ALTER TABLE _sessions ADD CONSTRAINT _sessions_revoked_check CHECK (
  revoked = (revoked_at IS NOT NULL)
  AND (revoked_reason IS NULL) = (revoked_at IS NULL)
  AND (revoked_reason IS NULL OR revoked_reason IN ('logout', 'revoked', 'password_changed', 'token_reused'))
);

CREATE UNIQUE INDEX IF NOT EXISTS _sessions_previous_token_idx
  ON _sessions (previous_token_hash) WHERE previous_token_hash IS NOT NULL;
-- Untuk job pembersihan (expires_at lewat / sudah dicabut).
CREATE INDEX IF NOT EXISTS _sessions_expires_idx ON _sessions (expires_at);
CREATE INDEX IF NOT EXISTS _auth_tokens_expires_idx ON _auth_tokens (expires_at);

-- Email login tidak boleh kosong / berspasi di tepi (keunikan sudah lewat index lower(email)).
ALTER TABLE _superusers DROP CONSTRAINT IF EXISTS _superusers_email_check;
ALTER TABLE _superusers ADD CONSTRAINT _superusers_email_check CHECK (email <> '' AND email = btrim(email)) NOT VALID;
