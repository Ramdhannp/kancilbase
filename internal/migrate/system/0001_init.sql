-- Tabel sistem KancilBase. Kompatibel PostgreSQL 14+:
-- gen_random_uuid() bawaan, tanpa CREATE EXTENSION, tanpa citext.

CREATE TABLE IF NOT EXISTS _collections (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name        text NOT NULL UNIQUE,
  type        text NOT NULL DEFAULT 'base' CHECK (type IN ('base', 'auth', 'view')),
  fields      jsonb NOT NULL DEFAULT '[]'::jsonb,
  rules       jsonb NOT NULL DEFAULT '{"list":null,"view":null,"create":null,"update":null,"delete":null}'::jsonb,
  indexes     jsonb NOT NULL DEFAULT '[]'::jsonb,
  is_system   boolean NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS _superusers (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email          text NOT NULL,
  password_hash  text NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS _superusers_email_lower_idx ON _superusers (lower(email));

-- Sesi & token memakai pasangan collection + record_id (tanpa FK),
-- supaya bisa dipakai banyak collection auth dan superuser.
CREATE TABLE IF NOT EXISTS _sessions (
  id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  collection          text NOT NULL,
  record_id           uuid NOT NULL,
  refresh_token_hash  text NOT NULL UNIQUE,
  user_agent          text NOT NULL DEFAULT '',
  ip                  text NOT NULL DEFAULT '',
  expires_at          timestamptz NOT NULL,
  revoked             boolean NOT NULL DEFAULT false,
  created_at          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS _sessions_owner_idx ON _sessions (collection, record_id);

CREATE TABLE IF NOT EXISTS _auth_tokens (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  collection  text NOT NULL,
  record_id   uuid NOT NULL,
  type        text NOT NULL CHECK (type IN ('verification', 'password_reset', 'otp')),
  token_hash  text NOT NULL UNIQUE,
  expires_at  timestamptz NOT NULL,
  used_at     timestamptz
);
CREATE INDEX IF NOT EXISTS _auth_tokens_owner_idx ON _auth_tokens (collection, record_id);

CREATE TABLE IF NOT EXISTS _oauth_states (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  provider       text NOT NULL,
  state          text NOT NULL UNIQUE,
  code_verifier  text NOT NULL,
  redirect_to    text NOT NULL DEFAULT '',
  expires_at     timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS _settings (
  key         text PRIMARY KEY,
  value       jsonb NOT NULL,
  updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS _logs (
  id                bigserial PRIMARY KEY,
  level             text NOT NULL DEFAULT 'info' CHECK (level IN ('info', 'warn', 'error')),
  message           text NOT NULL,
  collection        text,
  record_id         uuid,
  actor_collection  text,
  actor_id          uuid,
  method            text,
  path              text,
  status            int,
  latency_ms        int,
  ip                text,
  data              jsonb,
  created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS _logs_created_at_idx ON _logs (created_at);

-- Collection auth bawaan: users.
CREATE TABLE IF NOT EXISTS users (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email          text NOT NULL,
  password_hash  text NOT NULL,
  verified       boolean NOT NULL DEFAULT false,
  name           text,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_idx ON users (lower(email));

INSERT INTO _collections (name, type, fields, rules, is_system)
VALUES (
  'users',
  'auth',
  '[
    {"name":"id","type":"text","system":true,"required":true},
    {"name":"email","type":"text","system":true,"required":true},
    {"name":"password_hash","type":"text","system":true,"required":true,"hidden":true},
    {"name":"verified","type":"bool","system":true},
    {"name":"name","type":"text"},
    {"name":"created_at","type":"date","system":true},
    {"name":"updated_at","type":"date","system":true}
  ]'::jsonb,
  '{"list":null,"view":null,"create":null,"update":null,"delete":null}'::jsonb,
  false
)
ON CONFLICT (name) DO NOTHING;
