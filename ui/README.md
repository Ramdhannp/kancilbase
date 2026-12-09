# KancilBase Admin UI

React + Vite + TypeScript + Tailwind CSS, di-embed ke binary Go via `go:embed` (paket `internal/webui`, disajikan di `/_/`).
Anggaran build: maksimal 1,5 MB gzip.

```bash
npm install
npm run dev      # http://localhost:5173/_/
npm run build    # hasil di dist/
npm run build:embed  # build + salin ke internal/webui/dist untuk go build
npm run check:size   # anggaran gzip ≤ 1,5 MB (jalankan setelah build)
npm run check:embed  # internal/webui/dist sama dengan hasil build (setelah build:embed)
```

Lapisan data masih memakai data tiruan (`src/data/*`, `src/lib/*`); belum tersambung ke API server (lihat `docs/quickstart-audit.md`). Token desain: `docs/design/tokens.json`.
