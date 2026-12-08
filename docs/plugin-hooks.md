# Registri hook plugin

Paket `internal/plugins` (`hooks.go`) adalah registri tempat plugin mendaftarkan hook record
`before*` dan `after*`. Hook plugin adalah kode Go di dalam binary; hook JS di `kb_hooks/` tidak
berubah. Keduanya memenuhi `records.HookRunner`, jadi layanan record tidak tahu bedanya.

## Mendaftar

```go
reg := plugins.NewRegistry()
err := reg.Register("midtrans",
    plugins.Hook{Event: "onRecordBeforeCreate", Collection: "orders", Run: func(ctx context.Context, ev *records.HookEvent) error {
        ev.Record["status"] = "pending"      // before*: boleh mengubah data
        return nil
    }},
    plugins.Hook{Event: "onRecordAfterUpdate", Collection: plugins.AllCollections, Order: 10, Run: notify},
)
reg.SetEnabled("midtrans", true)             // plugin baru NONAKTIF
```

- `Event` salah satu dari `plugins.Events` (enam event yang sama dengan hook JS).
- `Collection` nama collection atau `"*"` (semua). Wajib diisi.
- `Order`: lebih kecil lebih dulu; sama = urutan pendaftaran. Urutan nama plugin tidak berpengaruh.
- `Register` bersifat semua-atau-tidak: satu hook tidak valid (event tak dikenal, collection kosong,
  handler nil, nama plugin di luar `^[a-z][a-z0-9]*(-[a-z0-9]+)*$` / 40 karakter) membatalkan semuanya.
- `Unregister(name)` mencopot plugin dan semua hook-nya; mendaftar ulang membuatnya nonaktif lagi.

## Perilaku

| | `before*` | `after*` |
| --- | --- | --- |
| Kapan | Di dalam transaksi request, setelah pre-check rule | Setelah COMMIT, memakai pool |
| `ev.Record` | Boleh diubah (divalidasi ulang sebagai kode server tepercaya) | Salinan, perubahan diabaikan |
| Error | Menghentikan rantai dan membatalkan operasi (ROLLBACK) | Hanya dicatat; hook berikutnya tetap jalan |
| Panic | Ditangkap, jadi error 500 | Ditangkap, dicatat |

- Hanya plugin **aktif** yang berjalan. `SetEnabled` berlaku untuk eksekusi berikutnya.
- Return `*records.HookError` (boleh dibungkus `fmt.Errorf("%w")`) untuk menolak dengan status dan
  pesan sendiri (4xx, dengan `Data`); pesan itu sampai ke klien. Error lain dan panic menjadi 500
  dengan pesan generik `hook plugin <nama> gagal`; detailnya hanya di log server.
- Teks error yang masuk log (dan `HookError.Cause`) disamarkan lewat `hooks.RedactText`
  (Bearer, JWT, `password|secret|token|api_key = nilai`). Plugin tetap sebaiknya tidak menaruh
  kredensial di pesan error.
- Hook plugin berjalan **sebelum** hook JS (`plugins.Chain(registry, js)` di `serve`). Penolakan
  plugin menghentikan rantai, jadi hook JS tidak berjalan. Untuk `after*`, semua runner dijalankan.
- Registri aman dipakai bersamaan (RWMutex); `List()` mengembalikan ringkasan hook (plugin, event,
  collection, order, aktif) dalam urutan eksekusi untuk admin UI.

## Batas waktu

Setiap handler berjalan dengan deadline context `Registry.Timeout` (default `plugins.DefaultTimeout`
= 5 detik, sama dengan hook JS; `0` = default, negatif = tanpa batas). Handler wajib meneruskan
`ctx` ke query dan panggilan HTTP supaya benar-benar berhenti. Handler yang mengabaikan `ctx` dan
selesai setelah batas waktu tetap dianggap gagal (before*: operasi dibatalkan). Penting karena
`after*` berjalan sinkron di dalam request: handler yang menggantung tanpa batas akan menahan respons
dan `before*` memegang transaksi serta kunci baris selama ia berjalan.

## Konteks yang diterima handler

- `ev.Auth`: record pengguna yang login (nil = anonim/superuser). `ev.Original`: baris sebelum
  operasi (update/delete). `ev.DB`: transaksi request pada `before*`, pool pada `after*`.
- `hooks.MetaFrom(ctx)`: `RequestID` dan `Actor` (`superuser`, `<collection>:<id>`, `anon`) untuk
  menandai catatan atau log dengan request yang memicu hook.

## Cakupan CRUD

Hook plugin dipanggil oleh `records.Service` pada jalur yang sama dengan hook JS:

| Jalur | Hook dipanggil |
| --- | --- |
| `POST/PATCH/DELETE /api/collections/<c>/records…` (user, anonim, superuser) | Ya, enam event |
| Registrasi lewat OAuth2 (membuat record auth) | Ya (`Create`) |
| Simulasi rule (`…/rules/simulate`) | **Tidak** (efek samping di luar database) |
| Data tidak valid (`400`) | **Tidak** (ditolak sebelum hook) |
| Rule update/delete menolak (atau rule `null`) | **Tidak** (baris dikunci hanya bila lolos rule) |
| Rule create menolak | `before*` **sempat berjalan** (rule dinilai terhadap baris baru di transaksi yang sama), lalu ROLLBACK; `after*` tidak jalan |
| Penghapusan berantai lewat foreign key (`ON DELETE CASCADE`) | **Tidak** (baris turunan tidak lewat `Service`) |
| Pembaruan internal akun: verifikasi email, reset/upgrade hash password, tandai OAuth terverifikasi | **Tidak** (SQL langsung; sama seperti hook JS) |
| SQL langsung (`$app.db()`, migrasi) | **Tidak** |

## Batas saat ini

- Registri hanya di memori. Status aktif dan konfigurasi (`_plugins`) dimuat ke registri oleh task
  lifecycle plugin; belum ada plugin bawaan yang mendaftar, jadi registri `serve` kosong.
- Belum ada API admin yang menampilkan `List()`.
- Hook record saja; kontribusi route dan pengaturan menyusul.
- Hook plugin tidak ikut tercatat di log eksekusi hook JS (`_logs`).
