# Kebijakan keamanan / Security policy

## Versi yang didukung / Supported versions

`v0.5.0` adalah rilis pertama KancilBase. Perbaikan keamanan diberikan untuk:

| Versi | Didukung |
| --- | --- |
| cabang `develop` (rilis `v0.5.x` bila sudah terbit) | ✅ |
| rilis dan cabang lain | ❌ |

*`v0.5.0` is the first KancilBase release. Security fixes target `develop` and the latest
`v0.5.x` release.*

## Melaporkan kerentanan / Reporting a vulnerability

**Jangan membuka issue publik, diskusi, atau PR untuk kerentanan.**
*Do not open a public issue, discussion, or PR for a vulnerability.*

Laporkan secara privat lewat **GitHub Security Advisories**:

1. Buka tab [Security](https://github.com/Ramdhannp/kancilbase/security) di repositori.
2. Pilih **Report a vulnerability**:
   <https://github.com/Ramdhannp/kancilbase/security/advisories/new>.
3. Jelaskan: komponen terdampak, langkah mereproduksi, dampak, dan versi atau commit yang diuji.
   Bukti konsep (PoC) minimal sangat membantu. Jangan sertakan data pribadi atau rahasia nyata.

Bahasa Indonesia atau Inggris keduanya diterima.

### Yang bisa Anda harapkan

- Konfirmasi penerimaan laporan dalam **7 hari**.
- Kabar penilaian awal (valid atau tidak, tingkat keparahan) dalam **14 hari**.
- Perbaikan dikerjakan secara privat, dirilis bersama advisory, dan Anda dicantumkan sebagai
  pelapor bila Anda mau.
- Kami meminta Anda tidak mengumumkan temuan sebelum perbaikan dirilis (pengungkapan
  terkoordinasi).

## Cakupan / Scope

Termasuk: server KancilBase (REST, SSE, auth, berkas, migrasi, hooks, plugin), admin UI, dan
berkas Docker di repositori ini.

Di luar cakupan: kerentanan di dependensi pihak ketiga yang belum ditangani proyek aslinya
(laporkan ke mereka), konfigurasi yang tidak aman oleh operator (mis. menjalankan production
tanpa TLS), dan serangan yang butuh akses fisik atau akses superuser yang sah.
