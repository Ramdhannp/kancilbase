# Situs dokumentasi KancilBase

VitePress dengan dua bahasa: Inggris (`en`, di akar) dan Indonesia (`id`, di `/id/`).
Hasil build diterbitkan ke GitHub Pages oleh `.github/workflows/site.yml`.

```bash
cd site
npm ci
npm run dev        # pratinjau di http://localhost:5173/kancilbase/
npm run build      # build produksi; gagal bila ada tautan rusak
SITE_BASE=/ npm run build   # build dengan base '/' (mis. untuk pratinjau lokal)
```

## Struktur

| Path | Isi |
| --- | --- |
| `index.md`, `guide/`, `production/`, `reference/` | Halaman bahasa Inggris |
| `id/…` | Terjemahan Indonesia dengan struktur yang sama persis |
| `.vitepress/config.mts` | Konfigurasi, navigasi, pencarian lokal |
| `.vitepress/theme/` | Tema (token dari `docs/design/tokens.json`) |

Aturan: setiap halaman `en` punya pasangan `id` di path yang sama (dan sebaliknya).
`docs/` hanya untuk dokumen internal (plans, design, audit).
