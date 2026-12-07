# Desain: Database Table Editor (KancilBase BaaS)

Status: usulan, belum dibuat di kanvas BikinPakeAI (butuh paket Desain).
Token desain: [`tokens.json`](./tokens.json), dalam format untuk
`npx @bikinpakeai/cli design call create_tokens --latest --input @docs/design/tokens.json`.

## Gaya umum

Tampilan konsol developer: rapi, padat informasi, kontras jelas.

- **Warna**: latar `--color-bg` (abu-abu muda), kartu/panel `--color-surface` (putih),
  sidebar navigasi gelap (`--color-sidebar`). Aksen utama hijau `--color-primary` (#15803d)
  untuk tombol utama, item aktif, dan fokus. Status: kuning `--color-accent` (peringatan),
  biru `--color-info`, merah `--color-danger` (hapus/error).
- **Huruf**: Inter (`--font-sans`) untuk UI; JetBrains Mono (`--font-mono`) untuk isi sel,
  nama tipe kolom, dan nilai teknis (uuid, timestamp).
- **Ukuran**: teks 12–20px, dasar 14px; sudut 4–10px (`--radius-*`); jarak kelipatan 4px (`--space-*`).
- Semua nilai lewat token `var(--…)`, tidak ada warna/ukuran hardcode.

## Struktur halaman (route `/database/tables`)

1. **Sidebar navigasi (kiri, gelap)**: logo + nama proyek, menu Database (aktif), Auth,
   Storage, Realtime, Functions, Settings. Item aktif ditandai aksen hijau.
2. **Panel daftar tabel (kolom kedua)**: pemilih schema (`public`), kotak cari tabel,
   tombol "+ Tabel baru", daftar tabel dengan jumlah baris; tabel terpilih di-highlight.
3. **Area utama**:
   - **Header**: nama tabel (mis. `users`), badge jumlah baris, tab *Data* / *Struktur* / *Policies*.
   - **Toolbar**: Filter, Urutkan, kolom tersembunyi, tombol "+ Baris" (utama, hijau),
     "+ Kolom", Refresh, Export CSV; tombol "Hapus" (merah) muncul bila ada baris terpilih.
   - **Grid data** mirip spreadsheet: checkbox per baris, header kolom berisi nama +
     tipe data (`uuid`, `text`, `boolean`, `timestamptz`) dengan ikon kunci untuk primary key,
     nilai `NULL` tampil redup/miring, sel boolean sebagai badge, header lengket saat scroll,
     scroll horizontal di dalam grid (bukan halaman).
   - **Footer grid**: info "Menampilkan 1–25 dari N baris", pilihan baris per halaman, pagination.
4. **Panel edit baris (drawer kanan)**: terbuka saat baris diklik atau "+ Baris";
   form per kolom sesuai tipe, tombol Simpan / Batal.

## Perilaku

- Pilih tabel di panel kiri → grid, header, dan jumlah baris berganti.
- Cari tabel memfilter daftar; filter/urutkan memengaruhi grid.
- Centang baris → tombol hapus aktif dengan jumlah terpilih; konfirmasi via dialog.
- Layar sempit: panel daftar tabel jadi dropdown, sidebar jadi menu yang bisa dibuka.

## Data contoh

Tabel `users`, `projects`, `api_keys`, `storage_objects`, `audit_logs`.
Kolom `users`: `id uuid (PK)`, `email text`, `full_name text`, `email_verified boolean`,
`role text`, `created_at timestamptz`.
