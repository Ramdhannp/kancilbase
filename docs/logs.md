# Log request dan `GET /api/admin/logs`

KancilBase mencatat request penting ke tabel `_logs` (satu tabel untuk semua log sistem) dan menyediakan endpoint baca untuk superuser.
Retensi `_logs` diatur di `PATCH /api/admin/settings/logs` (`retentionDays`, bawaan 30 hari); lihat juga pembersihan berkala di
`site/id/reference/realtime-sse.md` (housekeeping).

## Apa yang dicatat

Entri `data.kind = "http"` untuk:

| Request | `data.action` |
|---|---|
| `POST`/`PATCH`/`DELETE` ke `/api/collections/*`, `/api/files`, `/api/files/*`, `/api/admin/*` | `http.write` |
| `POST …/auth-with-password` dan `…/auth-with-oauth2-code` (berhasil maupun gagal) | `auth.login` (`data.outcome` = `success` / `failure`) |
| Callback OAuth2 (`/api/oauth2-redirect`, metode apa pun) | `auth.oauth_callback` |
| Respons `5xx` di path dan metode mana pun | `http.error` (bila bukan salah satu di atas) |

`GET` biasa tidak dicatat. Kolom yang diisi: `level` (`info` < 400, `warn` 4xx, `error` 5xx), `actor_collection` + `actor_id`, `method`, `path`,
`status`, `latency_ms`, `ip`, `collection` dan `record_id` (dari path `/api/collections/{c}/records/{id}`), serta `data.requestId` (sama dengan
header `X-Request-Id`). Aktor: superuser = `_superusers`, pengguna = nama collection auth-nya, anonim = kosong; pada login berhasil aktornya akun
yang baru masuk.

**Tidak pernah tersimpan**: body, header apa pun (termasuk `Authorization`), query string (`?token=`, `?code=` OAuth, dsb.), password, token, atau
refresh token. Middleware tidak membaca satu pun dari itu; `path` hanya path. Email yang dipakai login tidak dicatat.

## Penulisan asinkron

Request tidak menunggu database: entri masuk antrean terbatas (2048) dan ditulis worker dalam batch (satu `INSERT … unnest` per batch). Bila antrean
penuh, entri **dibuang** (request tetap dilayani) dan jumlahnya dilaporkan di log `slog` (`log request dibuang karena antrean penuh`, field `dibuang`).
Saat shutdown, sisa antrean ditulis sebelum koneksi database ditutup. Log request bergantung pada [alamat klien](proxy.md): isi
`KANCIL_TRUSTED_PROXIES` di belakang proxy agar kolom `ip` benar.

Overhead di jalur request (benchmark `go test ./internal/api -run '^$' -bench RequestLog -benchmem`, tanpa penulisan database, pembanding sudah
memakai `httptest`): request tulis yang dicatat ≈ +4 µs dan +20 alokasi per request; request `GET` yang tidak dicatat ≈ +0,7 µs dan +5 alokasi.

## Bentuk `data.kind` / `data.action`

Setiap entri `_logs` yang punya `data` membawa `data.kind` (kelompok) dan `data.action` (aksi). Penulis lama hanya ditambah `action`; nilai `kind`
yang sudah ada tidak berubah.

| `kind` | `action` | Penulis |
|---|---|---|
| `http` | `http.write`, `http.error`, `auth.login`, `auth.oauth_callback` | middleware request |
| `admin` | `superuser.create`, `settings.logs.update`, … | aksi pengelolaan admin |
| `email` | `email.test`, `password.reset`, … | pengiriman email |
| `file` | `file.delete`, `file.cleanup`, `file.attach_override`, … | berkas |
| `housekeeping` | `housekeeping.sweep` | pembersihan berkala |
| `rule_change` | `rule.change` | perubahan rule (admin dan migrasi) |
| `rule_overwritten` | `rule.overwrite` | migrasi menimpa rule |
| `schema_lock_change` | `schema.lock.change` | izin skema di production |
| `hook_exec` | `hook.exec` | eksekusi hook yang gagal |

Entri lama (ditulis sebelum `action` diseragamkan) dipetakan saat dibaca: endpoint mengisi `action` dari `kind`-nya untuk empat jenis terakhir.

## `GET /api/admin/logs`

Hanya superuser (`401` tanpa sesi, `403` untuk pengguna biasa). Terbaru dulu (`created_at DESC, id DESC`), paginasi di server.

| Parameter | Arti |
|---|---|
| `level` | `info`, `warn`, `error`; boleh beberapa dipisah koma |
| `kind` | nilai `data.kind`, boleh beberapa (`http,admin`) |
| `actor` | id pelaku (uuid), nama collection pelaku (`_superusers`, `users`), atau `collection:id` |
| `status` | kode (`404`) atau kelas (`5xx`); boleh beberapa (`5xx,404`) |
| `from`, `to` | RFC 3339 atau `YYYY-MM-DD`; `to` berbentuk tanggal mencakup seluruh hari itu; `to` tidak boleh sebelum `from` |
| `q` | cari tanpa membedakan huruf besar/kecil di pesan, path, IP, collection, aksi, dan id request (maks. 200 karakter; `%` dan `_` dicari apa adanya) |
| `page`, `perPage` | bawaan 1 dan 50; `perPage` dibatasi 200 |

Respons: `{page, perPage, totalItems, totalPages, items: [{id, createdAt, level, message, kind, action, collection, recordId, actorCollection, actorId, method, path, status, latencyMs, ip, requestId, data}]}`.
Nilai saringan yang tidak valid dijawab `400` dengan nama field di `data`.
