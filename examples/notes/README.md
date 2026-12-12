# Contoh: Catatan (`examples/notes`)

Aplikasi Vite + TypeScript kecil yang memakai SDK [`kancilbase`](../../sdk/js/README.md):
daftar/masuk, catatan **milik sendiri**, pembaruan **realtime** antartab, dan **lampiran berkas**.
Tanpa framework UI: seluruh logika ada di [`src/main.ts`](src/main.ts) (± 250 baris).

![Demo](../../docs/assets/notes-demo.gif)

| Yang diperagakan | Di mana |
| --- | --- |
| Rule `owner = @request.auth.id` (list/view/update/delete) dan `create` yang memaksa `owner` = akun yang login | [`migrations/`](migrations/) |
| Daftar + masuk, sesi bertahan di `localStorage`, refresh token otomatis | `LocalStorageAuthStore`, `users.authWithPassword` |
| CRUD catatan | `pb.collection("notes")` |
| Realtime SSE (`create`/`update`/`delete`, muat ulang saat `reset`) | `notes.subscribe("*", …)` |
| Lampiran: unggah → pasang id ke field `attachment` → URL bertanda tangan | `pb.files.upload`, `pb.files.getUrl` |

## Menjalankan

Kebutuhan: Go 1.27+ dan Node.js 22+ (SDK belum terbit di npm, jadi contoh ini memakai SDK dari
repo lewat path lokal `file:../../sdk/js` dan SDK-nya dibangun dulu). Jalankan dari akar repo:

```bash
# 1) Server: bangun UI tertanam + binary, lalu jalankan dengan migrasi contoh ini.
(cd ui && npm ci && npm run build:embed)
go build -o kancil ./cmd/kancil
./kancil dev --migrations-dir examples/notes/migrations     # API di http://localhost:8090

# 2) Aplikasi (terminal lain)
cd examples/notes
npm run setup:sdk        # npm ci + build SDK di sdk/js (sekali saja)
npm install
npm run dev              # http://localhost:5173
```

`kancil dev` mengunduh PostgreSQL 16 lokal sekali dan tidak bisa dijalankan sebagai root
(lihat [README utama](../../README.md#quickstart)). Untuk server yang sudah
berjalan (mis. `docker compose up` atau `kancil serve`), terapkan migrasinya dengan
`kancil migrate up --migrations-dir examples/notes/migrations` atau salin file `migrations/` ke folder migrasi proyekmu.

Buka <http://localhost:5173>, klik **Daftar** (akun contoh sudah terisi), lalu tambah catatan.
Buka tab kedua di alamat yang sama: catatan yang dibuat di satu tab muncul di tab lain tanpa memuat ulang.
Pengguna lain tidak akan melihat catatanmu.

Dev server Vite meneruskan `/api` ke `http://localhost:8090`, sehingga aplikasi dan API satu origin
(tanpa CORS). Ubah tujuan dengan `KANCIL_URL=http://host:port npm run dev`. Untuk API di origin lain,
isi `VITE_KANCIL_URL` dan jalankan server dengan `--cors-origins http://localhost:5173`.

## Migrasi contoh

[`migrations/`](migrations/) dihasilkan server sendiri saat collection dibuat lewat admin API
(`kancil dev` menulisnya setiap kali skema berubah), tanpa suntingan tangan:

- `notes`: `title` (wajib), `body`, `owner` (relasi ke `users`, wajib), `attachment` (berkas ≤ 2 MB: gambar, PDF, teks).
- Rule `notes`: `list`/`view`/`update`/`delete` = `owner = @request.auth.id`;
  `create` = `@request.auth.id != "" && @request.body.owner = @request.auth.id`.
- `users`: `create` = `@public` supaya pendaftaran dari peramban jalan.

Catatan: rule `update` hanya memeriksa pemilik lama, jadi pemilik boleh memindahkan catatannya ke
akun lain (`owner` diubah). Aplikasi ini tidak melakukannya; tambahkan `&& @request.body.owner = @request.auth.id`
bila kamu ingin melarangnya. Pemeriksa rule admin menampilkan peringatan "tidak pernah lolos" untuk rule `create`
karena memakai body kosong; rule itu berfungsi (diuji di `e2e/smoke.mjs`).

## Uji dan build

```bash
npm run typecheck && npm run build     # tsc + vite build
npm run e2e                            # butuh server + `npm run dev` berjalan, lihat di bawah
```

`e2e/smoke.mjs` menjalankan alur lengkap di Chromium (daftar, catatan, lampiran, realtime antartab,
isolasi antarpengguna, keluar). Di CI: workflow [`examples.yml`](../../.github/workflows/examples.yml).
Pasang peramban sekali dengan `npx playwright install chromium` (atau `CHROMIUM_PATH=/path/chromium`).

## Merekam ulang GIF demo

```bash
OUT=../../docs/assets/notes-demo.gif npm run demo:gif   # butuh ffmpeg, server, dan dev server berjalan
```

Bagian terminal pada GIF adalah cuplikan keluaran nyata `kancil dev` dan Vite yang dirender ulang
sebagai halaman HTML; bagian peramban adalah aplikasi sungguhan.
