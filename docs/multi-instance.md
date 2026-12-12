# Beberapa instance KancilBase

KancilBase tidak menyimpan state di proses: sesi, token, state OAuth2, outbox realtime, klaim cron, dan setelan ada di
Postgres, sehingga beberapa instance bisa melayani database yang sama di belakang load balancer. Dua instance + nginx +
Postgres + server S3 (adobe/s3mock) diuji otomatis oleh `deploy/multi/` (workflow **Multi-instance**: nightly, manual, dan PR yang menyentuh
berkas ujinya). Cara menjalankan lokal: `deploy/multi/run.sh` (Docker) atau `deploy/multi/local.sh <binary>` (dua proses,
tanpa Docker; LB dan S3 dilewati).

## Yang dijamin (dan diuji)

| Perilaku | Mekanisme |
|---|---|
| `kancil migrate up` bersamaan | Advisory lock: satu proses menjalankan file, yang lain menunggu lalu tidak punya pekerjaan. File dicatat sekali. |
| Login di satu instance, refresh/pakai di instance lain | Sesi dan refresh token di `_sessions`; refresh berotasi, token lama ditolak di mana pun; logout/pencabutan berlaku di semua instance. |
| Rule dan galat konsisten | Rule dan skema dibaca dari database; A, B, dan LB menjawab status dan pesan yang sama. |
| Realtime lintas instance | Outbox + `NOTIFY`: tulis di A sampai ke subscriber SSE di B. |
| Berkas lintas instance | Driver S3 atau Postgres dipakai bersama; berkas yang diunggah di A diambil di B. Driver `local` (disk proses) **tidak** cocok untuk beberapa instance. |
| Cron hooks | Baris `_cron_runs (job, scheduled_at)` diklaim `INSERT … ON CONFLICT DO NOTHING`: satu jadwal = satu eksekusi, di instance mana pun. |
| OAuth2 | State dan kode login disimpan di `_oauth_states`/tabel kode: login dimulai di A, callback di B, kode ditukar di A. |

## Rate limit: per instance, bukan global

Pembatas laju login/pendaftaran (`auth.LoginLimiter`), unggah berkas (30/menit per pengguna), dan batas koneksi realtime
anonim (`KANCIL_REALTIME_ANON_MAX`, `…_PER_IP`) disimpan **di memori tiap instance**. Dengan N instance, batas efektif
bisa mencapai N kali batas yang tertulis (load balancer round-robin menyebar percobaan). Uji `ratelimit` memperlihatkan:
setelah A membalas 429 untuk satu identitas, B masih melayani identitas yang sama. Rate limit global berbasis Postgres
di luar lingkup plan 3. Bila perlu batas ketat, pasang rate limit di load balancer (mis. `limit_req` di nginx).

## Konfigurasi yang harus sama

- `DATABASE_URL` yang sama; migrasi proyek dijalankan sekali saat deploy (`kancil migrate up`).
- `KANCIL_PUBLIC_URL` = alamat yang dilihat klien (load balancer).
- `KANCIL_TRUSTED_PROXIES` berisi CIDR load balancer, supaya alamat klien asli dipakai pembatas laju dan batas anonim
  ([proxy.md](proxy.md)).
- `KANCIL_FILE_SECRET` sama (kunci URL berkas bertanda tangan) dan kredensial S3 (`KANCIL_S3_*`) sama bila memakai S3.
- Folder `kb_hooks` sama (cron hooks hanya dieksekusi sekali per jadwal, tetapi semua instance harus memuat job yang sama).
- Load balancer: matikan buffering untuk `/api/realtime` (SSE) dan naikkan timeout baca (lihat `deploy/multi/nginx.conf`).
