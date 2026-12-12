# Realtime

Realtime memakai **Server-Sent Events (SSE)**: satu koneksi HTTP satu arah yang tetap terbuka dan
mengirim perubahan record begitu terjadi. Tidak ada WebSocket dan tidak ada layanan tambahan:
perubahan ditulis ke tabel outbox di Postgres dalam transaksi yang sama dengan perubahan datanya,
lalu disiarkan lewat `LISTEN/NOTIFY`. Karena outbox ada di database, event tetap bisa diputar ulang
setelah server restart atau pindah instance.

## Berlangganan

```bash
curl -N "http://localhost:8090/api/realtime?topics=posts" -H "Authorization: Bearer $USER_TOKEN"
```

```text
retry: 2191
event: connect
data: {"clientId":"rt_6c63134c0db539aa4f892f0e","heartbeatMs":25000,"topics":["posts"]}

id: 4
event: posts
data: {"action":"create","collection":"posts","record":{"created_at":"…","id":"4ff89c52-…","owner":"4a8d147c-…","status":"published","title":"Realtime","updated_at":"…","views":null}}
```

- **Topik**: `<collection>` (semua perubahan collection itu) atau `<collection>/<id>` (satu record),
  dipisah koma di `?topics=`. Maksimal 25 topik per koneksi. Collection internal (`_…`) dan yang
  tak dikenal ditolak.
- **Event**: nama event = nama collection, `data` berisi `action` (`create`, `update`, atau `delete`),
  `collection`, dan `record`. `id:` di baris SSE adalah id outbox, dipakai untuk melanjutkan stream.
  `delete` membawa isi terakhir record. Event lain: `connect` (pertama), `reset`, `disconnect`, dan
  komentar `: ping` sebagai heartbeat.
- **Auth**: pakai header `Authorization: Bearer …`. `EventSource` di peramban tidak bisa mengirim
  header, jadi di sana token dikirim lewat `?token=…` (log request KancilBase hanya mencatat path;
  periksa log proxy-mu, lihat [Catatan keamanan Auth](/id/guide/auth#catatan-keamanan)). Tanpa token,
  koneksi anonim diizinkan dan hanya menerima event yang lolos rule anonim.

## Siapa menerima apa

Sebuah event hanya dikirim ke klien yang **lolos rule `view`** collection-nya (dinilai terhadap
data record pada event itu). Superuser menerima semuanya. Field `hidden` dan `password_hash`
**tidak pernah** ada di event, dan field berkas hanya membawa id berkas, bukan URL.

Subscribe ke `<collection>/<id>` mengikuti aturan `view` juga: record yang tidak boleh dilihat
dijawab `404` saat menyambung. Collection yang rule-nya membaca field `hidden` hanya bisa
disiarkan ke superuser (langganan lain ditolak `403` `realtime_hidden_rule`).

## Terputus dan tersambung kembali

- Server mengirim `retry:` (1,5–4,5 detik acak) supaya ribuan klien yang putus bersamaan tidak
  kembali serentak.
- Saat menyambung lagi dengan `Last-Event-ID` (dikirim `EventSource` otomatis, atau
  `?lastEventId=`), server memutar ulang event yang terlewat dari outbox (bertanda
  `"replay": true`), lalu lanjut live.
- Jendela replay adalah **TTL outbox: 5 menit** secara bawaan (`KANCIL_REALTIME_OUTBOX_TTL`). Bila
  klien terputus lebih lama atau yang terlewat lebih dari 1000 event, server mengirim event
  `reset`: **muat ulang datamu lewat REST**.
- Stream terikat ke sesi login: ditutup dengan `disconnect` (`token_expired`) tepat saat access
  token habis (15 menit) dan (`session_revoked`) bila sesinya dicabut. Klien harus me-refresh
  token lalu membuka koneksi baru. SDK melakukannya otomatis.
- Respons selain `200` saat menyambung (401, 403, 429) mengakhiri `EventSource` bawaan peramban
  untuk selamanya; klien harus membuka koneksi baru sendiri.

## Batas

| Batas | Bawaan | Pengaturan |
| --- | --- | --- |
| Topik per koneksi | 25 | `--realtime-max-topics` / `KANCIL_REALTIME_MAX_TOPICS` |
| Koneksi anonim per instance | 1000 | `--realtime-anon-max` / `KANCIL_REALTIME_ANON_MAX` |
| Koneksi anonim per alamat IP | 20 | `--realtime-anon-per-ip` / `KANCIL_REALTIME_ANON_PER_IP` |
| Umur event di outbox (jendela replay) | 5 menit | `--realtime-outbox-ttl` / `KANCIL_REALTIME_OUTBOX_TTL` |

Batas anonim dihitung per instance. Di belakang proxy, daftarkan `KANCIL_TRUSTED_PROXIES` supaya
batas per IP memakai alamat klien yang benar.

## Dari JavaScript

Dengan [JS SDK](/id/guide/sdk), sambung ulang, `Last-Event-ID`, refresh token, dan `reset` diurus
otomatis:

```ts
const off = pb.collection("posts").subscribe("*", (e) => {
  console.log(e.action, e.record.id, e.replay ? "(dikirim ulang)" : "");
}, { onReset: () => reloadPosts() });
```

## Biaya performa

Outbox berarti setiap `create`/`update`/`delete` menulis satu baris tambahan (dan satu `NOTIFY`) di
transaksi yang sama. Pada uji beban sintetis (create kecil tanpa pekerjaan lain), outbox menurunkan
throughput tulis sekitar **22,5%** dibanding tanpa outbox, lebih besar dari target 10% di rencana.
Optimasi ringan yang dicoba (NOTIFY per statement, tinjauan indeks) belum memenuhi target tanpa
mengubah semantik replay, sehingga trade-off ini tetap berlaku. Pada beban nyata persentasenya
cenderung lebih kecil karena tulis hanya sebagian dari pekerjaan sebuah request. Angka dan analisis
lengkap ada di [`bench/RESULTS.md`](https://github.com/Ramdhannp/kancilbase/blob/develop/bench/RESULTS.md#analisis-overhead-outbox-247)
(issue #247).

## Referensi lengkap

- [Kanal realtime SSE](/id/reference/realtime-sse): semua event, retensi outbox dan watermark,
  field sensitif, batas koneksi.
- [Skema outbox realtime](/id/reference/realtime-schema): tabel `_realtime_outbox` dan
  `_realtime_connections`.
