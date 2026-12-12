# CORS: `KANCIL_CORS_ORIGINS`

Aplikasi web di origin lain (mis. SPA di `https://app.contoh.id` yang memanggil API di `https://api.contoh.id`) hanya bisa
memanggil KancilBase bila server mengirim header CORS. Secara bawaan **tidak ada header CORS sama sekali**.

| | |
|---|---|
| Environment | `KANCIL_CORS_ORIGINS` |
| Flag | `--cors-origins` |
| Isi | `*`, atau daftar origin persis dipisah koma: `skema://host[:port]` tanpa path, mis. `https://app.contoh.id,http://localhost:5173` |
| Bawaan | kosong (nonaktif) |

Nilai yang tidak valid (tanpa skema, ada path, wildcard subdomain, `*` dicampur origin lain) menghentikan `kancil serve` dengan pesan
yang menyebut nilainya. Setelan aktif tercantum di pesan startup (`CORS  …`).

## Perilaku

- **Origin persis**: `Origin` yang ada di daftar dipantulkan di `Access-Control-Allow-Origin`, dengan `Vary: Origin` dan
  `Access-Control-Allow-Credentials: true`. Pencocokan harus persis (skema, host, dan port; huruf besar/kecil diabaikan).
  Origin lain tidak diberi header CORS apa pun: permintaannya tetap diproses server, tetapi peramban menolak membaca hasilnya.
- **`*`**: `Access-Control-Allow-Origin: *`, **tidak pernah** bersama `Access-Control-Allow-Credentials`. Token `Authorization`
  tetap bisa dikirim (bukan mode credentials peramban); cookie tidak.
- **Preflight** (`OPTIONS` dengan `Origin` dan `Access-Control-Request-Method`) dari origin yang diizinkan dijawab `204` dengan
  `Access-Control-Allow-Methods: GET, HEAD, POST, PUT, PATCH, DELETE`,
  `Access-Control-Allow-Headers: Authorization, Content-Type, Last-Event-ID`, dan `Access-Control-Max-Age: 600`. Dari origin yang
  tidak diizinkan: `403` (`data.code = cors_origin_denied`) tanpa header CORS.
- **Respons biasa** dari origin yang diizinkan membawa `Access-Control-Expose-Headers: X-Request-Id, Retry-After, ETag, Content-Disposition`
  supaya SDK bisa membaca id request, waktu tunggu `429`, dan metadata berkas.
- **Tidak pernah diberi header CORS**: `/api/admin/*` (termasuk `/api/admin/setup`) dan admin UI `/_/`. Keduanya hanya untuk origin
  server sendiri; preflight ke sana diperlakukan seperti request biasa.
- **Semua path lain ikut aturan yang sama**: REST `/api/collections/*`, SSE `/api/realtime` (header `Last-Event-ID` diizinkan),
  `GET /api/files/{id}` (termasuk berkas publik dan `/url`), endpoint plugin `/api/plugins/*`, dan endpoint `routerAdd` di path mana pun.

## Contoh

```bash
# Produksi: hanya aplikasi web resmi
KANCIL_CORS_ORIGINS=https://app.contoh.id kancil serve

# Development lokal: Vite di :5173
kancil dev --cors-origins http://localhost:5173
```

`*` cocok untuk API publik tanpa login (mis. berkas publik atau data terbuka). Untuk aplikasi dengan login, daftarkan origin persis.
