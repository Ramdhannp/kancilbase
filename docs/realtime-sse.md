# Kanal realtime SSE

`GET /api/realtime?topics=posts,posts/<uuid>` membuka stream `text/event-stream`. Topik adalah
`<collection>` (semua perubahan) atau `<collection>/<uuid>` (satu record); maksimal sejumlah topik per
koneksi (400 bila lebih), collection internal (`_*`) dan collection tak dikenal ditolak. Peramban tidak
bisa mengirim header pada `EventSource`, jadi token boleh lewat `?token=` (tidak dicatat di `_logs`).

## Event

| Event | Isi |
| --- | --- |
| `connect` | Pertama; `clientId`, `topics`, `heartbeatMs`. Didahului `retry:` (jeda sambung ulang). |
| `<collection>` | Perubahan record; `id` = id `_realtime_outbox`. Hanya dikirim ke klien yang lolos rule `view`. |
| `reset` | Setelah sambung ulang dengan `Last-Event-ID`: sebagian event sudah dibersihkan, muat ulang datanya. |
| `disconnect` | Server mengakhiri stream; `reason` di bawah. |
| `: ping` | Komentar heartbeat tiap interval. |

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
