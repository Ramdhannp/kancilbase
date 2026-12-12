# KancilBase Admin UI

React + Vite + TypeScript + Tailwind CSS, di-embed ke binary Go via `go:embed` (paket `internal/webui`, disajikan di `/_/`).
Anggaran build: maksimal 1,5 MB gzip.

```bash
npm install
npm run dev      # http://localhost:5173/_/ (proxy /api → http://localhost:8090, ganti lewat KANCIL_DEV_API)
npm run build    # hasil di dist/
npm run build:embed  # build + salin ke internal/webui/dist untuk go build
npm run check:size   # anggaran gzip ≤ 1,5 MB (jalankan setelah build)
npm test             # tes unit (vitest)
npm run check:embed  # internal/webui/dist sama dengan hasil build (setelah build:embed)
npm run check:nomock # bundle tidak memuat sisa data tiruan (setelah build)
npm run e2e          # tes e2e Playwright terhadap binary kancil nyata + Postgres (lihat di bawah)
```

Semua halaman memakai API server (`/api/admin/*`, `/api/collections/*`, `/api/files`, `/api/realtime`); tidak ada lapisan data tiruan. Token desain: `docs/design/tokens.json`.

## Tes e2e

`e2e/` berisi alur utama (setup superuser, buat collection + field + rule, CRUD record, unggah berkas, realtime, logout) yang dijalankan terhadap binary dan Postgres sungguhan. Konfigurasinya di `playwright.config.ts` menyalakan server sendiri dengan folder migrasi sementara:

```bash
npm run build:embed && (cd .. && go build -o ui/kancil-e2e ./cmd/kancil)
createdb kb_e2e   # database KOSONG; tes membuat superuser dan collection di dalamnya
E2E_BIN=./kancil-e2e E2E_DATABASE_URL='postgres://postgres:…@localhost:5432/kb_e2e?sslmode=disable' npm run e2e
```

Pertama kali: `npx playwright install chromium`. Variabel lain: `E2E_PORT` (bawaan 8099) dan `E2E_CHROMIUM` (path Chromium bila bukan bawaan Playwright). Di CI, job `e2e` pada workflow UI menjalankannya dengan Postgres layanan.
