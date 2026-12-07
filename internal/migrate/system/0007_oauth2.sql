-- OAuth2 (Google/GitHub) tanpa state di memori instance.
--
-- _oauth_states: satu baris per login yang sedang berjalan (state + PKCE code_verifier), dihapus
-- begitu callback memakainya, jadi callback boleh mendarat di instance mana pun.
ALTER TABLE _oauth_states ADD COLUMN IF NOT EXISTS collection text NOT NULL DEFAULT '_superusers';
ALTER TABLE _oauth_states ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX IF NOT EXISTS _oauth_states_expires_idx ON _oauth_states (expires_at);

-- oauth_code: kode sekali pakai (±60 detik) yang dibawa redirect kembali ke aplikasi; aplikasi
-- menukarnya dengan access & refresh token, sehingga token tidak pernah muncul di URL.
ALTER TABLE _auth_tokens DROP CONSTRAINT IF EXISTS _auth_tokens_type_check;
ALTER TABLE _auth_tokens ADD CONSTRAINT _auth_tokens_type_check
  CHECK (type IN ('verification', 'password_reset', 'otp', 'oauth_code'));
