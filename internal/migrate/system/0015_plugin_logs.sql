-- Log OTP dan transaksi pembayaran milik plugin Indonesia (OTP WhatsApp, Midtrans, Xendit).
-- Dibaca halaman Log OTP & pembayaran di admin UI. Dua tabel terpisah karena bentuk dan siklus
-- hidupnya berbeda; keduanya tanpa foreign key ke _plugins supaya riwayat tetap ada bila plugin
-- dicabut. Pembersihan berdasarkan umur (retensi) dikerjakan job terpisah.

-- Satu baris per permintaan kode OTP. Dibuat saat kode dikirim (status sent) lalu diperbarui sampai
-- selesai. Tidak menyimpan kode OTP, hash kode, maupun nomor telepon lengkap: nomor hanya dalam
-- bentuk tersamarkan untuk ditampilkan, dan phone_hash (HMAC dengan kunci server) untuk membatasi
-- permintaan per nomor tanpa bisa membaca nomornya.
CREATE TABLE IF NOT EXISTS _otp_logs (
  id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
  -- Nama plugin pengirim (format sama dengan _plugins.name).
  plugin       text        NOT NULL DEFAULT 'otp-whatsapp'
                           CONSTRAINT _otp_logs_plugin_format CHECK (char_length(plugin) <= 40 AND plugin ~ '^[a-z][a-z0-9]*(-[a-z0-9]+)*$'),
  -- Adapter provider yang dipakai, mis. fonnte, wablas, twilio (huruf kecil).
  provider     text        NOT NULL
                           CONSTRAINT _otp_logs_provider_format CHECK (char_length(provider) <= 40 AND provider ~ '^[a-z][a-z0-9]*(-[a-z0-9]+)*$'),
  -- Nomor tersamarkan, mis. +62857****2681: kode negara dan awalan, tanda bintang, lalu 2-4 digit akhir.
  -- Nomor lengkap ditolak database.
  phone_masked text        NOT NULL
                           CONSTRAINT _otp_logs_phone_masked CHECK (phone_masked ~ '^\+[0-9]{2,7}\*{3,8}[0-9]{2,4}$'),
  -- HMAC-SHA256 nomor (heksadesimal huruf kecil, 64 karakter) untuk rate limit per nomor.
  phone_hash   text        NOT NULL
                           CONSTRAINT _otp_logs_phone_hash CHECK (phone_hash ~ '^[0-9a-f]{64}$'),
  purpose      text        NOT NULL CHECK (purpose IN ('login', 'register', 'reset')),
  -- sent = kode terkirim, menunggu verifikasi; sisanya status akhir.
  status       text        NOT NULL DEFAULT 'sent'
                           CHECK (status IN ('sent', 'verified', 'expired', 'failed', 'rate_limited', 'send_failed')),
  -- Percobaan verifikasi untuk kode ini.
  attempts     integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  request_id   text,
  -- Alasan (mis. "Kode salah 3 kali"); tidak boleh memuat kode atau nomor lengkap.
  message      text        CHECK (message IS NULL OR char_length(message) <= 500),
  created_at   timestamptz NOT NULL DEFAULT now(),
  -- Kode kedaluwarsa pada waktu ini; NULL untuk permintaan yang tidak pernah mengirim kode.
  expires_at   timestamptz,
  finished_at  timestamptz,

  -- Selama sent belum ada waktu selesai; status akhir wajib punya.
  CONSTRAINT _otp_logs_finished CHECK ((status = 'sent') = (finished_at IS NULL)),
  -- Terverifikasi berarti sudah ada minimal satu percobaan.
  CONSTRAINT _otp_logs_verified_attempts CHECK (status <> 'verified' OR attempts >= 1),
  -- Dibatasi dan gagal kirim wajib menjelaskan sebabnya.
  CONSTRAINT _otp_logs_reason CHECK (status NOT IN ('rate_limited', 'send_failed') OR (message IS NOT NULL AND message <> ''))
);

CREATE INDEX IF NOT EXISTS _otp_logs_created_idx ON _otp_logs (created_at DESC);
-- Rate limit: hitung permintaan satu nomor dalam jendela waktu.
CREATE INDEX IF NOT EXISTS _otp_logs_phone_idx ON _otp_logs (phone_hash, created_at DESC);
CREATE INDEX IF NOT EXISTS _otp_logs_status_idx ON _otp_logs (status, created_at DESC);

-- Satu baris per transaksi pembayaran. Status mengikuti callback/pengecekan dari penyedia;
-- kunci API, tanda tangan mentah, dan payload kartu tidak disimpan.
CREATE TABLE IF NOT EXISTS _payment_transactions (
  id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
  -- Plugin pembayaran, mis. midtrans atau xendit (format sama dengan _plugins.name).
  plugin        text        NOT NULL
                            CONSTRAINT _payment_transactions_plugin_format CHECK (char_length(plugin) <= 40 AND plugin ~ '^[a-z][a-z0-9]*(-[a-z0-9]+)*$'),
  -- Nomor pesanan di aplikasi. Satu pesanan boleh punya beberapa transaksi (mis. percobaan ulang
  -- setelah kedaluwarsa), jadi tidak unik.
  order_id      text        NOT NULL CHECK (order_id <> '' AND char_length(order_id) <= 100),
  -- Satuan terkecil mata uang (rupiah tidak punya pecahan), selalu positif.
  amount        bigint      NOT NULL CHECK (amount > 0),
  currency      text        NOT NULL DEFAULT 'IDR' CHECK (currency ~ '^[A-Z]{3}$'),
  -- Metode bayar menurut penyedia, mis. QRIS, VA BCA, GoPay.
  method        text        NOT NULL CHECK (method <> '' AND char_length(method) <= 60),
  status        text        NOT NULL DEFAULT 'pending'
                            CHECK (status IN ('pending', 'paid', 'expired', 'failed', 'refunded')),
  -- Hasil verifikasi callback terakhir: none = belum ada; verified = tanda tangan (atau pengecekan
  -- status langsung ke penyedia) cocok; invalid_signature = callback ditolak dan status tidak diubah.
  callback_check text       NOT NULL DEFAULT 'none' CHECK (callback_check IN ('none', 'verified', 'invalid_signature')),
  -- Id transaksi di sisi penyedia; NULL sampai penyedia membalas.
  provider_ref  text        CHECK (provider_ref IS NULL OR (provider_ref <> '' AND char_length(provider_ref) <= 100)),
  request_id    text,
  message       text        CHECK (message IS NULL OR char_length(message) <= 500),
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  paid_at       timestamptz,

  -- Waktu bayar hanya ada untuk transaksi yang pernah dibayar (paid, refunded).
  CONSTRAINT _payment_transactions_paid_at CHECK ((status IN ('paid', 'refunded')) = (paid_at IS NOT NULL)),
  -- Status dibayar atau dikembalikan hanya boleh dari callback/pengecekan yang terverifikasi.
  CONSTRAINT _payment_transactions_paid_verified CHECK (status NOT IN ('paid', 'refunded') OR callback_check = 'verified')
);

CREATE INDEX IF NOT EXISTS _payment_transactions_created_idx ON _payment_transactions (created_at DESC);
CREATE INDEX IF NOT EXISTS _payment_transactions_status_idx ON _payment_transactions (status, created_at DESC);
CREATE INDEX IF NOT EXISTS _payment_transactions_plugin_idx ON _payment_transactions (plugin, created_at DESC);
CREATE INDEX IF NOT EXISTS _payment_transactions_order_idx ON _payment_transactions (order_id);
-- Callback ditolak dicari cepat untuk peringatan keamanan.
CREATE INDEX IF NOT EXISTS _payment_transactions_invalid_idx ON _payment_transactions (created_at DESC) WHERE callback_check = 'invalid_signature';
-- Idempoten: satu id penyedia hanya milik satu transaksi per plugin, jadi callback ganda tidak membuat baris ganda.
CREATE UNIQUE INDEX IF NOT EXISTS _payment_transactions_provider_ref_idx ON _payment_transactions (plugin, provider_ref) WHERE provider_ref IS NOT NULL;
