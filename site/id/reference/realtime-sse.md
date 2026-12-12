# Kanal realtime SSE

`GET /api/realtime?topics=posts,posts/<uuid>` membuka stream `text/event-stream`. Topik adalah
`<collection>` (semua perubahan) atau `<collection>/<uuid>` (satu record); maksimal 25 topik per
koneksi (lihat "Batas topik per koneksi"), collection internal (`_*`) dan collection tak dikenal ditolak. Peramban tidak
bisa mengirim header pada `EventSource`, jadi token boleh lewat `?token=` (tidak dicatat di `_logs`).

## Event

| Event | Isi |
| --- | --- |
| `connect` | Pertama; `clientId`, `topics`, `heartbeatMs`. Didahului `retry:` (jeda sambung ulang). |
| `<collection>` | Perubahan record; `id` = id `_realtime_outbox`. Hanya dikirim ke klien yang lolos rule `view`. |
| `reset` | Setelah sambung ulang dengan `Last-Event-ID`: sebagian event sudah dibersihkan, muat ulang datanya. |
| `disconnect` | Server mengakhiri stream; `reason` di bawah. |
| `: ping` | Komentar heartbeat tiap interval. |

### Event delete

`action: "delete"` membawa **isi terakhir** record: baris yang dikembalikan `DELETE ... RETURNING`
di transaksi yang sama (jadi perubahan hook `before*` ikut dan hook `after*` menerima data yang
sama), disaring seperti event lain (tanpa field hidden, `password_hash` tidak pernah ada, field
berkas hanya `file_id`). Bentuknya sama dengan respons REST terakhir sebelum record dihapus. Hapus yang
gagal (masih dirujuk record lain, ditolak rule atau hook `before`) membatalkan transaksi sehingga tidak
ada event. Rule `view` dinilai terhadap isi terakhir itu. Hapus lewat SQL langsung di hook
(`$app.db().exec`) tidak melewati jalur record, jadi tidak menghasilkan event.

`disconnect.reason`: `record_deleted` (semua topik adalah record yang dihapus), `slow`
(antrean penuh), `token_expired`, `session_revoked`.

## Stream terikat ke sesi

Identitas diambil saat sambung. Agar koneksi lama tidak terus menerima data dengan hak yang sudah
dicabut, stream yang dibuka dengan access token berakhir dengan `disconnect`:

- `token_expired`: tepat saat access token habis (15 menit). Klien memperbarui token lalu membuka
  stream baru; `EventSource` tidak bisa melakukannya sendiri karena URL-nya tetap, jadi SDK harus
  membuat ulang koneksinya. Bawa `Last-Event-ID`/`?lastEventId=` agar event yang terlewat dikirim ulang.
- `session_revoked`: sesi dicabut (logout, "keluar dari semua perangkat"), kedaluwarsa, atau akunnya
  dihapus. Diperiksa setiap heartbeat (bawaan 30 dtk), jadi paling lambat satu interval setelah kejadian.

Stream anonim tidak terikat. Galat database sesaat saat memeriksa sesi tidak memutus stream.

## Topik satu record (`posts/<uuid>`)

- Saat sambung, record harus ada dan lolos rule `view` pemanggil; bila tidak → 404 (sama dengan
  `GET` record, jadi keberadaan record yang tak boleh dilihat tidak bocor).
- Setiap perubahan record itu dikirim bila lolos rule `view` terhadap snapshot event. Event
  delete membawa isi terakhir record.
- Setelah event delete, topik dilepas. Koneksi tanpa topik lain ditutup dengan
  `disconnect` `record_deleted`; koneksi dengan topik lain (mis. collection-nya) tetap jalan.
- Record yang dihapus **selagi klien terputus**: sambung ulang dengan `Last-Event-ID` (atau
  `?lastEventId=`) tidak dijawab 404. Selama event delete-nya masih ada di outbox, lebih baru dari
  `Last-Event-ID`, dan snapshot-nya lolos rule `view` klien itu, koneksi diterima, event delete
  dikirim ulang (`replay: true`), lalu stream ditutup `record_deleted`. Tanpa `Last-Event-ID`, atau bila
  klien sudah menerima delete-nya, atau snapshot-nya tidak boleh dilihat klien → 404.

## Filter akses pada siaran

Event dikirim ke klien hanya bila rule `view` collection meloloskannya, dinilai terhadap snapshot
event (juga untuk delete) sekali per kelompok konteks auth. Rule sederhana dinilai di memori, sisanya
(relasi, json) lewat query dengan compiler SQL yang sama dengan REST. Superuser menerima semua event;
anonim tidak pernah cocok dengan rule yang membandingkan `@request.auth.*`. Gagal menilai = tidak
dikirim.

**Rule yang membaca field hidden** (mis. `secret != "x"`) tidak bisa dinilai karena field hidden tidak
pernah ada di snapshot (PRD 2.2). Menilainya terhadap snapshot menghasilkan jawaban yang berbeda dari
REST dan, untuk negasi, membuka event record yang REST sembunyikan. Karena itu collection dengan rule
semacam itu hanya bisa disiarkan ke superuser: langganan pengguna lain ditolak `403`
(`code: realtime_hidden_rule`, `fields` berisi nama field), dan stream yang sudah terbuka tidak menerima
apa pun setelah rule diganti. Field hidden yang dipakai lewat relasi (`owner.secret`) dinilai dari
database, bukan snapshot, jadi tidak terpengaruh.

## Sambung ulang dan pemulihan langganan

Server tidak menyimpan langganan: topik ada di URL (`?topics=`), jadi menyambung ulang ke URL yang
sama memulihkan langganan tanpa langkah tambahan. Yang membuatnya mulus:

- **`retry:`** di awal stream memberi tahu `EventSource` berapa lama menunggu. Nilainya acak 1,5–4,5 dtk
  per koneksi (tengah 3 dtk) supaya ribuan klien yang putus bersamaan (server restart) tidak kembali
  serentak.
- **`Last-Event-ID`** dikirim `EventSource` otomatis (atau `?lastEventId=`). Server memutar ulang event
  yang terlewat dari `_realtime_outbox`, urut id, hanya yang cocok dengan topik dan lolos rule `view`
  **saat ini** (bukan saat event terjadi), bertanda `"replay": true`, lalu lanjut live tanpa duplikat.
  Outbox ada di Postgres, jadi replay tetap bekerja setelah server restart atau pindah instance.
- **`reset`** (`reason: replay_incomplete`) bila replay tidak bisa lengkap: `Last-Event-ID` lebih lama
  dari **watermark pembersihan** (event setelahnya sudah dibersihkan, lihat di bawah), id-nya belum
  pernah diberikan server (mis. outbox dipulihkan dari cadangan), atau yang terlewat lebih dari 1000
  event (batas replay; 1000 pertama tetap dikirim). Klien memuat ulang datanya. Event yang masih ada
  tetap dikirim sebelum `reset`. Setelah batas terlewati, menyambung lagi dari id terakhir yang
  diterima mengantar sisanya.
- **`disconnect`** memberi alasan sebelum stream ditutup (`shutdown` saat server berhenti, `slow`,
  `token_expired`, `session_revoked`, `record_deleted`).

Hal yang harus diurus klien:

- `EventSource` hanya menyambung ulang otomatis bila koneksi terputus. Respons **bukan 200** (401 token
  habis, 403, 429 batas koneksi anonim) mengakhiri `EventSource` untuk selamanya: klien harus membuka
  koneksi baru sendiri, dengan token baru dan jeda yang memakai `Retry-After`. Hal yang sama berlaku
  setelah `disconnect` dengan `token_expired` atau `session_revoked`.
- `Last-Event-ID` hanya maju saat klien menerima event. Langganan sepi (atau yang eventnya banyak
  tersaring rule) bisa menyambung ulang dengan id yang barisnya sudah dibersihkan: hasilnya `reset`,
  bukan kehilangan data diam-diam.
- Event yang COMMIT terlambat dengan id lebih kecil dari yang sudah diterima klien dan terjadi tepat
  saat koneksi putus tidak ikut di-replay (replay memakai `id > Last-Event-ID`); jendela ini sempit dan
  `reset` tidak mencakupnya. Aplikasi yang tidak boleh melewatkan satu event pun sebaiknya memuat ulang
  datanya setelah tiap sambung ulang.

## Retensi outbox dan watermark

Baris `_realtime_outbox` dibersihkan oleh job housekeeping (berjalan di `kancil serve`/`dev`, satu
instance per putaran lewat kunci advisory) bila lebih tua dari **TTL 5 menit**, per batch 1.000 baris.
Itu juga jendela replay: klien yang terputus lebih lama dari TTL menerima `reset`.

| Setelan | Bawaan | Keterangan |
|---|---|---|
| `--realtime-outbox-ttl` / `KANCIL_REALTIME_OUTBOX_TTL` | `5m` | Umur baris outbox (durasi Go: `90s`, `10m`). Naikkan bila klien sering terputus lama. |
| `--housekeeping-interval` / `KANCIL_HOUSEKEEPING_INTERVAL` | `10m` | Jarak antar putaran housekeeping. Jendela replay sebenarnya = TTL sampai TTL + interval. |

Setiap batch pembersihan menaikkan **watermark** (`_settings`, kunci `realtime.outbox_purged_through`,
id outbox tertinggi yang pernah dihapus) di transaksi yang sama dengan penghapusannya. Replay
dinyatakan lengkap bila `Last-Event-ID` ≥ watermark (semua event setelahnya masih ada) dan ≤ id
tertinggi yang pernah dikeluarkan sequence outbox. Karena itu klien yang id terakhirnya tepat di
watermark, atau lebih baru, tetap di-replay penuh walau barisnya sendiri sudah dibersihkan, sedangkan
klien dengan id sebelum watermark menerima `reset`.

## Batas topik per koneksi

Satu koneksi boleh berlangganan paling banyak **25 topik** (bawaan). Topik yang sama ditulis dua kali
dihitung sekali; superuser tidak dikecualikan. Melebihinya dijawab `400` sebelum stream dibuka dan
sebelum apa pun dicatat di `_realtime_connections`:

```json
{ "message": "Maksimal 25 topik per koneksi (minta 26 atau lebih).",
  "data": { "code": "realtime_topic_limit", "limit": 25, "topics": "…" } }
```

Angka "minta" berhenti di batas + 1: daftar sangat panjang tidak diperiksa seluruhnya. Klien yang butuh
lebih banyak sebaiknya membuka beberapa koneksi (koneksi anonim punya batasnya sendiri, lihat di bawah)
atau berlangganan topik collection, bukan satu per satu record. Atur dengan `--realtime-max-topics` /
`KANCIL_REALTIME_MAX_TOPICS` (0 = bawaan, negatif = tanpa batas; tanpa batas membuat satu koneksi bisa
memakai pemeriksaan hak sebanyak topiknya, jadi hati-hati di server publik).

## Field sensitif tidak pernah disiarkan

Tiga lapis, dari yang paling awal:

1. **Saat event ditulis.** `records.Snapshot` hanya membawa field yang tidak hidden, dan baris yang
   dibaca untuk event tidak memuat kolom hidden (`password_hash` pada collection auth, field
   `hidden: true` buatan pengguna). Nilai itu tidak pernah masuk `_realtime_outbox.data`.
2. **Saat skema berubah.** Baris outbox lama ditulis dengan skema saat itu, jadi bila field kemudian
   di-hidden, dihapus, atau di-rename, nilainya dibuang dari semua baris collection itu (di transaksi
   yang sama dengan perubahan skema; `PATCH`/`DELETE .../fields/{field}` dan migrasi file). Field yang
   di-rename ikut nama baru; collection yang di-rename atau dihapus lewat migrasi file membawa/membuang
   barisnya seperti lewat API. Menambah kembali field bernama sama tidak menghidupkan nilai lama.
   Dry-run tidak mengubah apa pun.
3. **Saat dikirim.** Klien hanya menerima event bila lolos rule `view`, dan collection yang rule-nya
   memakai field hidden hanya bisa disiarkan ke superuser (bagian di atas).

Field yang berubah dari hidden menjadi terlihat tidak mengisi balik baris lama: event lama tetap tanpa
field itu, event baru membawanya.

## Batas koneksi anonim

Koneksi tanpa login tidak punya identitas yang bisa dicabut, tetapi memakai goroutine, antrean, dan
tulisan heartbeat ke `_realtime_connections` seperti koneksi lain. Karena itu dibatasi per instance
(bawaan 1000) dan per alamat (bawaan 20). Melebihinya dijawab `429` (`Retry-After: 30`,
`data.code = realtime_anon_limit`, `data.perIp`, `data.limit`) sebelum apa pun dicatat; menutup
koneksi membebaskan tempatnya. Pengguna login dan superuser tidak dihitung dan tidak dibatasi.

Atur dengan `--realtime-anon-max` / `KANCIL_REALTIME_ANON_MAX` dan `--realtime-anon-per-ip` /
`KANCIL_REALTIME_ANON_PER_IP` (0 = bawaan, negatif = tanpa batas). Alamat yang dipakai adalah alamat
koneksi langsung; `X-Forwarded-For` hanya dipercaya dari proxy yang didaftarkan di `KANCIL_TRUSTED_PROXIES`
(lihat [proxy.md](https://github.com/Ramdhannp/kancilbase/blob/develop/docs/proxy.md)), karena header itu bisa diisi klien. **Di belakang proxy/load balancer yang belum
didaftarkan, semua klien tampak satu alamat: daftarkan proxy-nya, atau naikkan batas per alamat (atau `-1`) dan
andalkan batas total.** Batas dihitung per instance, bukan global. Uji beban V03-10
(1.000 koneksi dari satu mesin) perlu menaikkan keduanya.
