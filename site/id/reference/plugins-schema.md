# Skema plugin dan migrasinya

Migrasi sistem `internal/migrate/system/0014_plugins.sql`. Bentuk tabel dikunci oleh
`TestPluginsSchemaShape` dan tes lain di `internal/migrate/plugins_test.go`: mengubah kolom atau
constraint berarti memperbarui tes itu, dokumen ini, dan PRD 6.1.

## `_plugins` — registri plugin terpasang

Satu baris per plugin terpasang. Kode plugin ada di binary; tabel ini hanya mencatat versi,
konfigurasi, dan status aktif.

| Kolom | Tipe | Catatan |
| --- | --- | --- |
| `id` | `uuid` PK | `gen_random_uuid()`. |
| `name` | `text` unik | Juga segmen URL `/api/plugins/<name>/…`. Huruf kecil, angka, dan tanda hubung; diawali huruf; tanpa hubung di ujung atau berurutan; maksimal 40 karakter (`_plugins_name_format`). Mis. `midtrans`, `otp-whatsapp`. |
| `version` | `text` | Semver: `1.2.3`, `1.2.3-rc.1`, `1.2.3+build.5` (`_plugins_version_format`). |
| `config` | `jsonb` | Selalu objek JSON, default `{}` (`_plugins_config_object`). Tidak pernah NULL. |
| `enabled` | `boolean` | Default **`false`**: plugin yang baru terdaftar tidak membuka endpoint atau menjalankan hook sampai admin mengaktifkannya. |
| `created_at` | `timestamptz` | Waktu terdaftar. |
| `updated_at` | `timestamptz` | Dikelola aplikasi (seperti tabel sistem lain, tanpa trigger); tidak ada di PRD 6.1. |

Tidak ada foreign key: tabel lain merujuk plugin lewat `name` bila perlu.

## Batas dan keputusan

- `_plugins` **bukan collection**. Ia tidak terdaftar di `_collections`, tidak bisa dibaca atau
  ditulis lewat `/api/collections/_plugins/…`, dan collection dengan nama itu ditolak
  (`TestPluginsTableIsNotACollection`). Pengelolaan lewat API admin (`/api/admin/plugins`, lihat [plugin-hooks.md](plugin-hooks.md)).
- Migrasi memakai `CREATE TABLE IF NOT EXISTS`, jadi instalasi lama naik hanya dengan
  menjalankan file ini, dan menjalankannya ulang tidak menghapus baris
  (`TestPluginsMigrationUpgradesExistingInstall`). Riwayatnya tercatat `applied_via = system`.
- **Rahasia hanya dari environment variable** (keputusan Fase 3, PRD 6.1). `config` hanya menyimpan
  pengaturan non-rahasia. Kunci yang dideklarasikan `Secret` oleh plugin tidak dibaca dari kolom ini,
  ditolak oleh `PATCH /api/admin/plugins/{name}/config`, dan dihapus saat server start bila instalasi
  lama masih menyimpannya (`Registry.PurgeSecrets`, dengan peringatan log tanpa nilai).

## Tabel log: `_otp_logs` dan `_payment_transactions`

Migrasi sistem `internal/migrate/system/0015_plugin_logs.sql`, dikunci oleh
`internal/migrate/plugin_logs_test.go`. Keduanya tabel sistem (bukan collection; ditolak sebagai
nama collection, `TestPluginsTableIsNotACollection`) dan ditulis oleh plugin, bukan lewat API record.
Tidak ada foreign key ke `_plugins`: log tetap ada walau plugin dicopot.

### `_otp_logs` — satu baris per permintaan OTP

| Kolom | Catatan |
| --- | --- |
| `plugin` | Default `otp-whatsapp`; format nama sama dengan `_plugins.name`. |
| `provider` | Format nama, bukan daftar tertutup (provider baru tanpa migrasi). |
| `phone_masked` | Hanya bentuk tersamar, mis. `+62857****2681`: kode negara, `***`, 2–4 digit akhir (CHECK). Nomor lengkap **ditolak database**. |
| `phone_hash` | HMAC-SHA256 hex 64 karakter (CHECK), untuk pembatasan laju per nomor tanpa menyimpan nomor. |
| `purpose` | `login`, `register`, `reset`. |
| `status` | Default `sent`; `sent`, `verified`, `expired`, `failed`, `rate_limited`, `send_failed`. |
| `attempts` | ≥ 0; `verified` butuh ≥ 1. |
| `message` | Alasan singkat, maksimal 500 karakter; wajib untuk `rate_limited` dan `send_failed`. Aplikasi wajib menjaganya bebas dari kode OTP dan nomor. |
| `created_at`, `expires_at`, `finished_at` | `finished_at` terisi **jika dan hanya jika** status bukan `sent`. |

Tidak ada kolom untuk kode OTP, kunci API, atau tanda tangan: tidak ada tempat menyimpannya.
Indeks: waktu, `(phone_hash, created_at)` untuk hitung laju, `(status, created_at)`.

### `_payment_transactions` — satu baris per pesanan pembayaran

| Kolom | Catatan |
| --- | --- |
| `plugin`, `order_id` | Plugin pemroses dan ID pesanan (tidak kosong, ≤ 100). |
| `amount`, `currency` | `bigint` > 0 (rupiah utuh, tanpa pecahan); default `IDR`, tiga huruf kapital. |
| `method`, `status` | `status`: default `pending`; `pending`, `paid`, `expired`, `failed`, `refunded`. |
| `callback_check` | Default `none`; `verified`, `invalid_signature`. Hanya hasil callback **terakhir** (tidak ada tabel event). |
| `provider_ref` | Opsional; unik per `(plugin, provider_ref)` bila terisi (callback ganda tidak membuat baris ganda). |
| `paid_at` | Terisi **jika dan hanya jika** status `paid` atau `refunded`; status itu juga mewajibkan `callback_check = verified`. |

### Catatan

- Nilai `purpose` di database adalah `register`, sedangkan data mock UI memakai `daftar`; pemetaan
  dilakukan saat API log dibuat.
- PRD tidak mendefinisikan kedua tabel; bentuknya mengikuti kebutuhan halaman log di UI.
- Penghapusan log lama (retensi) adalah task terpisah.
