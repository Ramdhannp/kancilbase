# Di belakang reverse proxy: `KANCIL_TRUSTED_PROXIES`

Di belakang load balancer atau reverse proxy, koneksi langsung ke KancilBase selalu datang dari alamat proxy.
Tanpa konfigurasi, semua klien tampak satu alamat: rate limit login, upload, dan batas realtime anonim per alamat
menyatukan semua orang, dan URL yang dibangun server memakai skema yang salah (`http` padahal klien memakai `https`).

KancilBase **tidak** memercayai `X-Forwarded-For` / `X-Forwarded-Proto` secara bawaan, karena header itu bisa diisi klien mana pun
(mengganti-ganti nilainya akan melewati semua pembatas laju). Daftarkan proxy Anda agar header dari sana dipercaya:

| | |
|---|---|
| Environment | `KANCIL_TRUSTED_PROXIES` |
| Flag | `--trusted-proxies` |
| Isi | daftar CIDR dipisah koma, mis. `10.0.0.0/8,127.0.0.1/32,fd00::/8`; satu alamat tanpa `/n` dianggap `/32` atau `/128` |
| Bawaan | kosong (tidak ada proxy tepercaya) |

Nilai yang bukan CIDR/IP menghentikan `kancil serve` dengan pesan yang menyebut nilainya.

## Aturannya

- **Koneksi langsung bukan dari CIDR tepercaya** (atau setelan kosong): perilaku lama. Alamat klien = alamat koneksi
  langsung, skema = `https` bila koneksinya TLS, selain itu `http`. Header proxy diabaikan.
- **Koneksi langsung dari CIDR tepercaya**:
  - **Alamat klien** = entri **paling kanan** di `X-Forwarded-For` yang bukan proxy tepercaya. Entri di sebelah kirinya bisa
    dipalsukan klien, jadi tidak dipakai selama masih ada entri non-proxy di kanannya. Beberapa baris header digabung
    berurutan. Rantai proxy berlapis (`klien, lb1, lb2`) bekerja bila semua lapis ada di daftar. Bila semua entri adalah proxy
    tepercaya, entri paling kiri dipakai. Entri yang bukan alamat IP menghentikan penelusuran (hasilnya alamat sah terakhir).
    Tanpa `X-Forwarded-For`, alamat koneksi langsung.
  - **Skema** = entri paling kanan `X-Forwarded-Proto` (`http` atau `https`; nilai lain diabaikan).
- IPv4, IPv6, `ip:port`, dan `[ip6]:port` dikenali; hasilnya selalu ditulis dalam bentuk kanonik.
- `Host` tidak diambil dari `X-Forwarded-Host`: isi `KANCIL_PUBLIC_URL` bila domain publik berbeda dari yang dilihat server.

Satu fungsi pusat (`internal/clientip`) menentukan alamat dan skema sekali per request; hasilnya dipakai semua pembatas laju
(login, upload, email, realtime anonim), `_logs`, `_sessions`, audit perubahan skema, dan pembangun URL (contoh API,
redirect URI OAuth2).

## Peringatan startup

Bila `KANCIL_ENV=production` dan `KANCIL_PUBLIC_URL` berskema `https` tetapi `KANCIL_TRUSTED_PROXIES` kosong, server mencatat
peringatan saat start: hampir pasti ada proxy yang mengakhiri TLS di depannya.

## Contoh

```bash
KANCIL_ENV=production \
KANCIL_PUBLIC_URL=https://api.contoh.id \
KANCIL_TRUSTED_PROXIES=10.0.0.0/8 \
DATABASE_URL=postgres://… kancil serve
```

Pastikan proxy **menimpa atau menambahkan** `X-Forwarded-For` (bukan meneruskan header klien apa adanya) dan hanya proxy yang
benar-benar ada di jalur yang masuk daftar; jangan memasukkan rentang yang juga bisa dipakai klien (mis. `0.0.0.0/0`).

## Contoh blok nginx

KancilBase melayani HTTP polos, jadi TLS berakhir di proxy. Blok ini diturunkan dari yang dipakai
uji multi-instance otomatis (`deploy/multi/nginx.conf`), dengan HTTPS ditambahkan:

```nginx
server {
  listen 443 ssl;
  server_name api.contoh.id;
  # ssl_certificate / ssl_certificate_key …

  location / {
    proxy_pass http://kancil;                       # blok upstream berisi instance-mu
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-For $remote_addr;  # timpa, jangan menambah header klien
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;                            # SSE (/api/realtime) tidak boleh di-buffer
    proxy_cache off;
    proxy_read_timeout 1h;                          # koneksi SSE panjang
    client_max_body_size 20m;                       # minimal sebesar batas field berkas terbesar
  }
}
```
