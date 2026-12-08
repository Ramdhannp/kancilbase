# Skema realtime (SSE) dan migrasinya

Migrasi sistem `internal/migrate/system/0005_realtime.sql`. Bentuk tabel dikunci oleh
`TestRealtimeSchemaShape` (`internal/migrate/realtime_test.go`): mengubah kolom atau indeks berarti
memperbarui tes ini, dokumen ini, dan PRD 6.1.

## `_realtime_outbox` — snapshot event

| Kolom | Tipe | Catatan |
| --- | --- | --- |
| `id` | `bigserial` PK | Naik monoton; dipakai sebagai id event SSE dan `Last-Event-ID`. Payload `NOTIFY` hanya berisi id ini. |
| `collection` | `text` | Collection asal; ikut berganti saat collection di-rename dan dihapus saat collection dihapus. |
| `record_id` | `uuid` | Rujukan logis (tanpa FK) supaya event `delete` tetap sah setelah barisnya hilang. |
| `action` | `text` | `create` / `update` / `delete` (CHECK). |
| `data` | `jsonb` | Objek (CHECK). Snapshot sudah disaring serializer: tanpa `password_hash`, token, dan field hidden. Field `file` hanya berisi id berkas, tidak pernah URL/token (`TestRealtimeSnapshotCarriesOnlyFileID`). |
| `created_at` | `timestamptz` | Dasar TTL (±5 menit) job pembersihan. |

Ditulis di transaksi yang sama dengan perubahan record (untuk `delete`: sebelum baris dihapus).
Trigger `_realtime_outbox_notify` mengirim `pg_notify('kancil_events', id)` di transaksi itu, jadi
`NOTIFY` hanya terkirim bila `COMMIT` berhasil. Indeks: `created_at` (pembersihan TTL) dan
`(collection, record_id, id)` (replay per record dan akhir topik record).

## `_realtime_connections` — cermin koneksi SSE aktif

Fan-out tetap in-memory per instance; tabel ini hanya cermin untuk admin UI lintas instance.
Diperbarui saat sambung, ganti topik, dan setiap heartbeat; baris yang `last_heartbeat_at`-nya basi
(instance mati) dibersihkan.

| Kolom | Tipe | Catatan |
| --- | --- | --- |
| `id` | `text` PK | Id koneksi. |
| `instance` | `text` | Instance pemilik koneksi. |
| `auth_collection`, `auth_id` | `text`, `uuid` | Konteks auth pelanggan; NULL = anonim. `auth_id` mensyaratkan `auth_collection`. |
| `superuser` | `boolean` | Superuser tidak punya record auth. |
| `topics` | `text[]` | `posts` atau `posts/<id>`; batas jumlah ditegakkan broker, bukan database. |
| `ip`, `user_agent` | `text` | Informasi koneksi. |
| `connected_at`, `last_event_at`, `last_heartbeat_at` | `timestamptz` | |
| `events_sent` | `bigint` | |

Indeks: `instance` dan `last_heartbeat_at` (pembersihan koneksi basi).

## Beda dengan PRD

- `_realtime_outbox.id` adalah `bigserial`, bukan `uuid` seperti di PRD 6.1: id event SSE harus
  terurut agar `Last-Event-ID` dan replay (`id > $1`) benar, dan uuid acak tidak terurut.
- `_realtime_connections` tidak ada di PRD; ditambahkan untuk halaman Realtime admin (daftar
  langganan aktif, status heartbeat) tanpa mengandalkan memori satu instance.
- Statistik per event (jumlah kelompok, terkirim, tersaring) tidak disimpan; itu hitungan memori
  per instance (`Broker.Stats`).
