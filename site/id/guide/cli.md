# CLI reference

Halaman ini disusun dari keluaran `kancil --help` dan `kancil <perintah> --help` pada kode
terkini. Teks bantuan di terminal berbahasa Indonesia. Daftar lengkap variabel lingkungan
(termasuk yang tidak punya flag) ada di panduan production.

```text
kancil <perintah> [flag]

  dev        Server untuk development: Postgres lokal otomatis bila DATABASE_URL kosong.
  migrate    Migrasi skema: up, down, status, snapshot.
  serve      Menjalankan server (production). Butuh DATABASE_URL.
  superuser  Kelola superuser: create.
  version    Menampilkan versi binary.
```

Bantuan per perintah: `kancil <perintah> --help`.

## Koneksi database

Koneksi dibaca dari `DATABASE_URL` (PostgreSQL 14+), **tidak lewat flag**, supaya password tidak
tersimpan di riwayat shell. Wajib untuk `serve`, `migrate`, dan `superuser`; opsional untuk `dev`.

## Prioritas konfigurasi

Untuk setiap pengaturan yang punya flag: **flag** → **variabel lingkungan** → berkas `kancil.json`
(untuk `env`, `migrationsDir`, `writeMigrationFiles`, `warnRuleDrift`) → bawaan. Path relatif di
flag/env dihitung dari folder kerja; di `kancil.json` dihitung dari folder berkas itu. Berkasnya
dicari di `./kancil.json` atau lewat `--config` / `KANCIL_CONFIG`:

```json
{ "env": "production", "migrationsDir": "./migrations" }
```

## `kancil dev`

Server untuk development (`KANCIL_ENV=dev`): perubahan skema dari admin UI/API ditulis sebagai
file migrasi, dan JS hooks dimuat ulang otomatis saat file berubah.

Bila `DATABASE_URL` kosong, Postgres 16 lokal dijalankan otomatis: binary-nya diunduh sekali ke
`~/.kancilbase/postgres/` (butuh internet pada pemakaian pertama), data proyek disimpan di
`--data-dir` dan dipakai ulang. Folder data ditambahkan ke `.gitignore` bila berkas itu ada.
Postgres berhenti bersama `kancil dev`. Platform: Linux, macOS (amd64, arm64), dan Windows amd64;
tidak bisa dijalankan sebagai root.

```bash
kancil dev
kancil dev --data-dir ./kb_data --http :8091
DATABASE_URL=postgres://localhost/app kancil dev
```

## `kancil serve`

Menjalankan server (production). Migrasi **sistem** dijalankan otomatis; migrasi **proyek** di
`--migrations-dir` dijalankan dengan `kancil migrate up` saat deploy.

```bash
DATABASE_URL=postgres://… KANCIL_ENV=production kancil serve --http :8090
kancil serve --public-url https://api.contoh.id --hooks-dir ./kb_hooks
```

### Flag `dev` dan `serve`

| Flag | Environment | Bawaan | Keterangan |
| --- | --- | --- | --- |
| `--config` | `KANCIL_CONFIG` | `./kancil.json` | Path berkas konfigurasi |
| `--env` | `KANCIL_ENV` | `dev` | `dev` atau `production` |
| `--http` | `KANCIL_HTTP` | `:8090` | Alamat HTTP |
| `--public-url` | `KANCIL_PUBLIC_URL` | kosong | URL publik server, untuk callback OAuth2 dan contoh API |
| `--migrations-dir` | `KANCIL_MIGRATIONS_DIR` | `./migrations` | Folder file migrasi |
| `--hooks-dir` | `KANCIL_HOOKS_DIR` | `./kb_hooks` | Folder JS hooks |
| `--storage-dir` | `KANCIL_STORAGE_DIR` | `./kb_storage` | Folder berkas untuk driver `local` |
| `--cors-origins` | `KANCIL_CORS_ORIGINS` | kosong (tanpa CORS) | Origin yang boleh memanggil API dari peramban, dipisah koma, atau `*`. `/api/admin` dan `/_/` tidak pernah |
| `--trusted-proxies` | `KANCIL_TRUSTED_PROXIES` | kosong | CIDR proxy tepercaya, dipisah koma; dari sana `X-Forwarded-For` dan `X-Forwarded-Proto` dipercaya |
| `--housekeeping-interval` | `KANCIL_HOUSEKEEPING_INTERVAL` | `10m` | Jarak pembersihan berkala sesi, token, dan tabel sistem lain |
| `--realtime-anon-max` | `KANCIL_REALTIME_ANON_MAX` | `1000` | Koneksi realtime anonim per instance (negatif = tanpa batas) |
| `--realtime-anon-per-ip` | `KANCIL_REALTIME_ANON_PER_IP` | `20` | Koneksi realtime anonim per alamat (negatif = tanpa batas) |
| `--realtime-max-topics` | `KANCIL_REALTIME_MAX_TOPICS` | `25` | Topik langganan per koneksi (negatif = tanpa batas) |
| `--realtime-outbox-ttl` | `KANCIL_REALTIME_OUTBOX_TTL` | `5m` | Umur event outbox = jendela replay `Last-Event-ID` |

Hanya `dev`: `--data-dir` (folder data Postgres lokal, bawaan `kb_data`) dan `--pg-port`
(bawaan 54329, atau port bebas bila terpakai).

## `kancil migrate`

```text
kancil migrate <up|down|status|snapshot> [flag]
```

| Subperintah | Fungsi |
| --- | --- |
| `up` | Menjalankan file migrasi yang belum tercatat di `_migrations` (advisory lock, checksum). |
| `down` | Memundurkan **satu** migrasi proyek terakhir (bagian `-- kancil:down`); tanpa `--yes` hanya dry-run. |
| `status` | Daftar file: sudah dijalankan, tertunda, atau isinya berubah. |
| `snapshot` | Menulis selisih database dan hasil semua file migrasi (DDL dan metadata, termasuk rule yang diubah di production) sebagai file migrasi baru untuk di-commit. |

Flag bersama: `--config`, `--env`, `--migrations-dir`.

| Flag | Berlaku di | Keterangan |
| --- | --- | --- |
| `--yes` | `up`, `down` | `up`: konfirmasi semua file destruktif (untuk CI). `down`: jalankan sungguhan (termasuk SQL yang menghapus data) |
| `--confirm <file,…>` | `up` | Daftar file destruktif yang dikonfirmasi, dipisah koma |
| `--force` | `up`, `down` | Jalankan walau metadata "sebelum" berbeda dengan database (mis. rule diubah di production) |
| `--dry-run` | `snapshot` | Tampilkan isi file tanpa menulisnya |

File destruktif (`DROP`, mengubah tipe, dsb.) butuh konfirmasi. Contoh alur deploy:

```bash
kancil migrate status                       # apa yang tertunda?
kancil migrate up                           # jalankan; berhenti bila ada file destruktif
kancil migrate up --confirm 1797057650_drop_old.sql
kancil migrate down                         # lihat rencana mundur satu migrasi
kancil migrate down --yes                   # jalankan
kancil migrate snapshot --dry-run           # lihat selisih database vs file
```

## `kancil superuser create`

```text
kancil superuser create --email <email> [--password-stdin]
```

Membuat superuser. Password diminta secara interaktif (tidak tampil dan tidak tersimpan di
riwayat shell); untuk skrip, kirim lewat stdin dengan `--password-stdin` (baris pertama).
Kebijakan password sama dengan admin UI (minimal 10 karakter, dsb.). Tidak butuh
`KANCIL_SETUP_TOKEN`.

```bash
echo 'ganti-dengan-password-kuat' | kancil superuser create --email admin@contoh.id --password-stdin
# ✓ Superuser admin@contoh.id dibuat (id …). Halaman setup sekarang nonaktif.
```

## `kancil version`

Menampilkan versi, commit, dan tanggal build binary dalam satu baris:

```text
kancil v0.5.0 (commit 3600f8a1b754, dibangun 2026-12-12T07:20:20Z)
```

Binary dan image rilis membawa ketiganya. Build tanpa `VERSION` menampilkan `dev`, sedangkan commit
dan tanggalnya diambil dari info VCS yang ditanam Go (atau `tidak diketahui` bila tidak ada).
