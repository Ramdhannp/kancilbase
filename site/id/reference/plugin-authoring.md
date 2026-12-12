# Menulis plugin Go

Panduan membuat plugin KancilBase dari nol, dengan satu contoh utuh: **`slug-artikel`**, plugin
kecil yang mengisi kolom `slug` dari `judul` sebelum record `artikel` disimpan. Kodenya ada di
[`internal/plugins/examples/slugartikel`](https://github.com/Ramdhannp/kancilbase/blob/develop/internal/plugins/examples/slugartikel/slugartikel.go)
dan diuji penuh (`slugartikel_test.go`), jadi potongan kode di bawah ini diambil dari kode yang
dikompilasi (bagian yang diringkas ditandai `…`). Plugin contoh **tidak dimuat** oleh `serve`; plugin resmi (Midtrans, Xendit, OTP
WhatsApp) memakai pola yang sama.

Referensi per bagian: [hook](plugin-hooks.md) · [endpoint](plugin-hooks.md#endpoint-plugin) ·
[job](plugin-hooks.md#job-terjadwal-plugin) · [muat dan toggle](plugin-hooks.md#memuat-plugin-dan-menyelaraskan-dengan-_plugins) ·
[skema `_plugins`](plugins-schema.md).

## Apa itu plugin

Plugin adalah kode Go yang **dikompilasi ke binary**. Tidak ada pemuatan dinamis atau sandbox:
plugin berjalan dengan hak penuh proses server, jadi hanya masukkan kode yang Anda percaya. Satu
plugin boleh menyumbang tiga hal, semuanya opsional:

| Kontribusi | Didaftarkan lewat | Muncul sebagai |
| --- | --- | --- |
| Hook record (`onRecordBefore*`, `onRecordAfter*`) | `Registry.Register` | Berjalan pada CRUD collection |
| Endpoint | `Registry.RegisterRoutes` | `/api/plugins/<nama>/<path>` |
| Job terjadwal | `Registry.RegisterJobs` | `plugin:<nama>/<job>` di riwayat job |

Plugin **mulai nonaktif**. Hook, endpoint, dan job baru bekerja setelah admin mengaktifkannya
(`PATCH /api/admin/plugins/<nama> {"enabled": true}`); endpoint plugin nonaktif menjawab 404.

## 1. Kerangka: `Manifest` dan `Register`

Plugin hanya perlu dua method (`plugins.Plugin`):

```go
const (
	Name    = "slug-artikel" // segmen URL dan kunci di _plugins
	Version = "0.1.0"
)

func New(o Options) plugins.Plugin { /* … */ }

func (p *plug) Manifest() plugins.Manifest {
	return plugins.Manifest{
		Name: Name, Version: Version,
		Meta: plugins.Meta{Title: "Slug Artikel", Description: "…", Author: "Contoh"},
	}
}

func (p *plug) Register(r *plugins.Registry) error {
	if err := r.Register(Name,
		plugins.Hook{Event: "onRecordBeforeCreate", Collection: p.col, Run: p.fill},
		plugins.Hook{Event: "onRecordBeforeUpdate", Collection: p.col, Run: p.check},
	); err != nil {
		return err
	}
	if err := r.RegisterRoutes(Name,
		plugins.Route{Method: http.MethodGet, Path: "preview", Auth: plugins.AuthPublic, Run: p.preview},
	); err != nil {
		return err
	}
	return r.RegisterJobs(Name,
		plugins.Job{Name: "laporan", Schedule: "@daily", Run: p.report},
	)
}
```

Aturan manifest (dicek oleh `Registry.Load`):

- `Name`: huruf kecil, angka, dan `-` (mis. `otp-whatsapp`), maksimal 40 karakter, **unik**; dipakai di URL.
- `Version`: semver (`0.1.0`). Menaikkan versi di kode otomatis menaikkan versi di `_plugins` saat start (tidak pernah menurun).
- `Meta.Title` wajib (≤ 80 karakter); `Description` ≤ 500, `Author` ≤ 80. Tampil di admin UI.

`Load` bersifat **semua-atau-tidak**: bila `Register` mengembalikan error atau panic, tidak ada
kontribusi yang tersisa dan plugin lain tetap dimuat.

## 2. Hook: logika saat data disimpan

```go
func (p *plug) fill(ctx context.Context, ev *records.HookEvent) error {
	if s, _ := ev.Record["slug"].(string); strings.TrimSpace(s) != "" {
		return p.check(ctx, ev) // slug dari klien: hanya diperiksa
	}
	judul, _ := ev.Record["judul"].(string)
	if strings.TrimSpace(judul) == "" {
		return reject(http.StatusUnprocessableEntity, "judul", "judul wajib diisi untuk membuat slug")
	}
	max, err := maxLength(ctx, ev.DB)
	if err != nil {
		return err
	}
	ev.Record["slug"] = Slugify(judul, max) // before*: ev.Record boleh diubah
	return nil
}
```

Yang perlu diingat:

- **`before*`** berjalan di dalam transaksi request, sebelum record disimpan. Ubah `ev.Record` untuk
  mengubah data yang disimpan; **kembalikan error untuk membatalkan** (ROLLBACK). `ev.DB` adalah
  transaksi itu, jadi query Anda ikut dibatalkan.
- **`after*`** berjalan setelah COMMIT dengan `ev.DB` = pool; error hanya dicatat dan respons tidak
  berubah. Taruh efek samping ke luar (kirim pesan, panggil API) di sini, bukan di `before*`.
- Menolak dengan pesan untuk klien: kembalikan `*records.HookError` (status 4xx, `Message`, `Data`).
  Error lain, panic, dan melewati batas waktu 5 detik menjadi 500 generik `hook plugin <nama> gagal`;
  detailnya hanya di log.
- `Collection` bisa `"*"` (`plugins.AllCollections`) untuk semua collection. `Order` mengatur urutan antar
  hook (kecil lebih dulu). Hook plugin berjalan sebelum hook JS.
- Hook **tidak** dipanggil untuk SQL langsung, `ON DELETE CASCADE`, atau data yang ditolak validasi
  (tabel lengkap di [plugin-hooks.md](plugin-hooks.md#cakupan-crud)).
- Contoh memilih **tidak** membuat ulang slug saat judul berubah supaya URL lama tetap berlaku:
  keputusan perilaku seperti ini layak ditulis di dokumentasi plugin Anda.

## 3. Pengaturan

```go
func maxLength(ctx context.Context, db records.DB) (int, error) {
	v, ok, err := plugins.Setting(ctx, db, Name, "max_length")
	// … kosong = bawaan; bukan angka 10–200 = error biasa
}
```

`plugins.Setting` membaca **variabel lingkungan dulu** (`KANCIL_PLUGIN_SLUG_ARTIKEL_MAX_LENGTH`;
`plugins.EnvName` membentuk namanya), lalu `_plugins.config`. Tiga aturan:

1. **Kredensial hanya di variabel lingkungan**: deklarasikan `Secret: true` pada skema (di bawah) dan
   `plugins.Setting` tidak akan pernah membacanya dari `_plugins.config`.
2. Validasi nilai setiap dipakai. Salah konfigurasi adalah salah *operator*, bukan salah klien:
   kembalikan error biasa (klien menerima 500 generik) atau, bila pesan memang aman dibaca klien,
   `&plugins.Error{Status: 503, Message: "…", Expose: true}` seperti plugin pembayaran/OTP.
3. Pengaturan dibaca per permintaan, jadi mengubahnya berlaku tanpa restart.

### Skema pengaturan (`Manifest.Settings`)

Plugin yang punya pengaturan mendeklarasikannya di manifest, supaya admin UI dan API tahu apa yang
ada, mana yang rahasia, dan bagaimana memvalidasinya:

```go
Settings: []plugins.SettingSpec{
    {Key: "server_key", Label: "Server key", Type: plugins.TypeString, Required: true, Secret: true},
    {Key: "production", Label: "Mode production", Type: plugins.TypeBool, Default: "false"},
}
```

- `Type`: `string`, `number`, `bool`, `enum` (butuh `Options`), `url` (http/https, tanpa kredensial, query, fragment).
  `Validate` opsional untuk aturan tambahan. `Load` menolak skema yang salah (kunci tidak huruf kecil/angka/`_`,
  duplikat, enum tanpa opsi, rahasia non-string, tanpa label).
- **Rahasia (`Secret: true`) hanya dari environment** (`KANCIL_PLUGIN_<NAMA>_<KUNCI>`). Nilainya tidak pernah
  dibaca dari database, tidak pernah dikirim API, dan saat server start sisa nilai rahasia di `_plugins.config`
  dihapus (peringatan log memuat nama plugin, kunci, dan variabel env yang harus diisi, tanpa nilainya).
- `GET /api/admin/plugins` memuat `settings[]` per plugin: `key`, `label`, `type`, `required`, `secret`,
  `envName`, `setInEnv`, `setInDb`, dan `value` hanya untuk non-rahasia yang tersimpan di database.
- `PATCH /api/admin/plugins/{name}/config` (superuser) dengan `{"config": {"<kunci>": nilai | null}}` mengubah
  setelan **non-rahasia**; hanya kunci yang dikirim yang berubah, `null` menghapus. Semua isian divalidasi
  terhadap skema dan galat dikembalikan sekaligus (`data.<kunci>.message`, `data.code = validation`).
  Kunci rahasia ditolak 400 dengan `data.code = secret_must_be_env` dan `data.<kunci>.env` berisi nama
  variabelnya; kunci tak dikenal ditolak; permintaan ditolak seluruhnya bila ada satu galat. Respons:
  `{"plugin": {…}, "changed": ["kunci", …]}`. Perubahan tercatat di `_logs` (`plugin.config`, nama kunci saja).
  Plugin yang kodenya tidak ada di binary menjawab 409 `plugin_not_loaded`; yang tidak terpasang 404 `plugin_not_found`.

## 4. Endpoint

```go
plugins.Route{Method: http.MethodGet, Path: "preview", Auth: plugins.AuthPublic, Run: p.preview}
```

```go
func (p *plug) preview(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	judul := req.Query.Get("judul")
	if strings.TrimSpace(judul) == "" || utf8.RuneCountInString(judul) > maxJudul {
		return nil, &plugins.Error{Status: http.StatusBadRequest, Message: "…"}
	}
	// …
	return plugins.JSONResponse(http.StatusOK, map[string]any{"slug": slug, "max_length": max}), nil
}
```

- `Auth` **wajib diisi**: `AuthPublic` (siapa saja, mis. callback penyedia), `AuthUser` (harus login),
  atau `AuthSuperuser`. Pilih yang paling ketat yang masih masuk akal.
- Path relatif terhadap `/api/plugins/<nama>/`; parameter ditulis `orders/:id` atau `orders/{id}` dan
  dibaca dari `req.Params`.
- Body mentah di `req.Body` (maks. 1 MiB), cocok untuk memverifikasi tanda tangan callback.
  Selalu pakai decoder ketat (tolak field asing) dan batasi panjang setiap field.
- Kesalahan klien = `*plugins.Error` dengan status 4xx. Hal lain menjadi 500 generik.
- Endpoint publik yang memicu biaya atau efek samping (kirim pesan, tulis data) **wajib membatasi
  laju sendiri**; belum ada pembatasan laju bawaan. Lihat `internal/plugins/otpwhatsapp` untuk
  contoh (batas per nomor, jeda, dan global berbasis jam database).

## 5. Job terjadwal

```go
plugins.Job{Name: "laporan", Schedule: "@daily", Run: p.report}

func (p *plug) report(ctx context.Context, job *plugins.JobContext) error {
	// job.DB = transaksi: COMMIT bila nil, ROLLBACK bila error atau panic
	job.Log("…", "kunci", job.Key()) // tampil di riwayat job admin (tersamarkan)
	return nil
}
```

- `Schedule`: cron 5 kolom **UTC** atau makro (`@hourly`, `@daily`, …); divalidasi saat `Register`.
- Beberapa instance server aman: tiap menit terjadwal hanya dijalankan satu instance
  ([tiga lapis anti-dobel](plugin-hooks.md#anti-dobel-tiga-lapis)). Untuk efek ke luar database gunakan
  `job.Key()` sebagai idempotency key, karena eksekusi yang di-ROLLBACK bisa diulang.
- Batas waktu bawaan 1 menit; teruskan `ctx` ke semua query dan panggilan HTTP.
- Dari kode, `Scheduler.RunNow` menjalankan job di luar jadwal (admin UI belum punya tombol "Jalankan sekarang" untuk job plugin).

## 6. Transaksi dan kunci

- `plugins.Scope(ctx, db, func(db records.DB) error { … })` menjalankan beberapa perintah sebagai satu
  kelompok yang bisa dibatalkan sendiri. Pada pool (handler endpoint, `after*`) ia membuka transaksi
  baru yang di-COMMIT bila fungsi sukses; pada `before*` (`ev.DB`) ia memakai SAVEPOINT, jadi error
  hanya membatalkan pekerjaan di dalam fungsi dan hook boleh lanjut (hasil yang sukses tetap ikut
  ROLLBACK bila request akhirnya ditolak). Karena error = ROLLBACK, hasil gagal yang **harus tetap
  tersimpan** (mis. penghitung percobaan) dikembalikan lewat variabel dengan fungsi mengembalikan
  `nil` (pola di `otpwhatsapp`).
- `plugins.Lock` / `plugins.TryLock` mengambil kunci advisory berskala transaksi yang sama untuk semua
  instance. Hanya bermakna di dalam transaksi (`ev.DB` pada `before*`, `JobContext.DB`, atau `Scope`);
  di pool akan ditolak. Awali nama kunci dengan nama plugin. Pada `before*` pakai `TryLock`
  supaya tidak menahan transaksi request.
- Query yang membaca-lalu-menulis baris yang sama harus memakai `SELECT … FOR UPDATE`.

## 7. Mendaftarkan plugin

Tambahkan ke `builtinPlugins()` di `internal/cli/plugins.go`:

```go
return []plugins.Plugin{
	midtrans.New(midtrans.Options{}),
	xendit.New(xendit.Options{}),
	otpwhatsapp.New(otpwhatsapp.Options{}),
	slugartikel.New(slugartikel.Options{}), // ← plugin Anda
}
```

Saat `serve` start, `Loader` memuat semua plugin, membuat baris `_plugins` (nonaktif) untuk plugin baru,
menaikkan versi bila kode lebih baru, lalu menerapkan flag `enabled` dari database (disegarkan
tiap 15 detik, jadi toggle di satu instance sampai ke instance lain). Plugin yang gagal dimuat
dilewati dan dicatat; plugin lain tetap jalan. Tes `TestBuiltinPluginsLoadTogetherDisabled`
memastikan semua plugin bawaan bisa dimuat bersama (nama tidak bentrok) dan mulai nonaktif.

## 8. Menguji

Tes plugin tidak perlu server HTTP; panggil registri langsung. Pola dari `slugartikel_test.go`:

```go
pool, _ := testutil.NewDB(t)                       // butuh KANCIL_TEST_DATABASE_URL
migrate.Up(ctx, pool, migrate.System())            // tabel sistem (_plugins, _cron_runs, …)
reg := plugins.NewRegistry()
reg.Load(slugartikel.New(slugartikel.Options{}))
reg.SetEnabled(slugartikel.Name, true)             // plugin baru nonaktif

// hook
ev := &records.HookEvent{Collection: &schema.Collection{Name: "artikel"}, Action: records.HookCreate,
	Record: map[string]any{"judul": "Halo Dunia"}, DB: pool}
err := reg.RunBefore(ctx, ev)                      // ev.Record["slug"] == "halo-dunia"

// endpoint
rt, params, found, allowed, _ := reg.Match("GET", Name, "preview")
resp, err := reg.Serve(ctx, Name, rt, &plugins.Request{Method: "GET", Query: q, Params: params, DB: pool})

// job
(&plugins.Scheduler{Registry: reg, Pool: pool}).RunNow(ctx, Name, "laporan")
```

Yang layak diuji: keadaan nonaktif (tidak ada efek, rute 404), setiap penolakan 4xx beserta statusnya,
pengaturan dari env dan dari `_plugins.config` (env menang) dan nilai salah, collection lain tidak
tersentuh, serta kebocoran (kunci/data sensitif tidak ada di respons maupun log). Tanpa
`KANCIL_TEST_DATABASE_URL` tes database di-skip, bukan gagal: pastikan Anda benar-benar menjalankannya.

## Daftar periksa sebelum merilis

- [ ] Nama, versi semver, dan `Meta` terisi; plugin tidak bergantung pada urutan pemuatan.
- [ ] Setiap input klien divalidasi ketat (JSON tanpa field asing, panjang, format); `Auth` setiap endpoint sengaja dipilih.
- [ ] Tidak ada kunci/rahasia di `_plugins.config` kecuali terpaksa, di pesan error, di log, atau di respons.
- [ ] `ctx` diteruskan ke semua query dan panggilan jaringan; panggilan keluar punya batas waktu dan tidak mengikuti redirect bila membawa kredensial.
- [ ] Efek samping ke luar ada di `after*` atau job (bukan `before*`), dan idempoten.
- [ ] Tes menutup jalur gagal; mutasi sederhana (mengubah `>=` jadi `>`, menghapus `FOR UPDATE`) membuat tes gagal.
- [ ] Halaman `plugin-<nama>.md` di `site/id/reference/` (dan terjemahan Inggrisnya di `site/reference/`): pengaturan, endpoint, kode galat, dan **batas saat ini** (hal yang belum diuji atau belum didukung).

## Batas saat ini

- Hanya plugin Go yang dikompilasi ke binary; tidak ada pemuatan saat runtime, isolasi, atau pembatasan hak.
- Plugin tidak bisa menambah collection, field, atau menu admin; hanya hook, endpoint, dan job. Tabel milik
  plugin perlu migrasi sistem sendiri (seperti `_otp_logs`).
- Rahasia plugin hanya lewat variabel lingkungan; admin UI menampilkan statusnya ("terisi dari env") tanpa kolom isian.
  Pengaturan non-rahasia diubah lewat `PATCH /api/admin/plugins/{name}/config`.
- Plugin contoh `slug-artikel` tidak menjamin slug unik; pasang indeks unik pada collection Anda.
