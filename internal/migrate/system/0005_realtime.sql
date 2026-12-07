-- Realtime (SSE) lewat Postgres, tanpa state lokal yang wajib.
--
-- _realtime_outbox: satu baris per perubahan record (create/update/delete), ditulis di dalam
-- transaksi yang sama dengan perubahan itu. data = snapshot record yang SUDAH disaring
-- serializer (tanpa password_hash, token, dan field hidden). id bertambah monoton dan dipakai
-- sebagai id event SSE, sehingga klien yang tersambung ulang bisa minta replay lewat
-- Last-Event-ID selama barisnya belum dibersihkan (TTL ±5 menit).
CREATE TABLE IF NOT EXISTS _realtime_outbox (
  id          bigserial   PRIMARY KEY,
  collection  text        NOT NULL,
  record_id   uuid        NOT NULL,
  action      text        NOT NULL CHECK (action IN ('create', 'update', 'delete')),
  data        jsonb       NOT NULL CHECK (jsonb_typeof(data) = 'object'),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS _realtime_outbox_created_idx ON _realtime_outbox (created_at);
CREATE INDEX IF NOT EXISTS _realtime_outbox_record_idx ON _realtime_outbox (collection, record_id, id);

-- NOTIFY dikirim oleh trigger di transaksi yang sama: hanya terkirim bila COMMIT berhasil, dan
-- payload-nya cuma id outbox (jauh di bawah batas ~8 KB NOTIFY).
CREATE OR REPLACE FUNCTION _realtime_outbox_notify() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('kancil_events', NEW.id::text);
  RETURN NULL;
END;
$$;
DROP TRIGGER IF EXISTS _realtime_outbox_notify ON _realtime_outbox;
CREATE TRIGGER _realtime_outbox_notify AFTER INSERT ON _realtime_outbox
  FOR EACH ROW EXECUTE FUNCTION _realtime_outbox_notify();

-- _realtime_connections: daftar koneksi SSE aktif dari semua instance, untuk admin UI.
-- Fan-out tetap in-memory per instance; tabel ini hanya cermin yang diperbarui saat connect,
-- ganti topik, dan heartbeat. Baris yang last_heartbeat_at-nya basi (instance mati) dibersihkan.
CREATE TABLE IF NOT EXISTS _realtime_connections (
  id                 text        PRIMARY KEY,
  instance           text        NOT NULL,
  auth_collection    text,
  auth_id            uuid,
  superuser          boolean     NOT NULL DEFAULT false,
  topics             text[]      NOT NULL DEFAULT '{}',
  ip                 text,
  user_agent         text,
  connected_at       timestamptz NOT NULL DEFAULT now(),
  last_event_at      timestamptz,
  last_heartbeat_at  timestamptz NOT NULL DEFAULT now(),
  events_sent        bigint      NOT NULL DEFAULT 0,
  CHECK (auth_id IS NULL OR auth_collection IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS _realtime_connections_instance_idx ON _realtime_connections (instance);
CREATE INDEX IF NOT EXISTS _realtime_connections_heartbeat_idx ON _realtime_connections (last_heartbeat_at);
