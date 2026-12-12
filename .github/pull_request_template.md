## Ringkasan

<!-- Apa yang berubah dan mengapa, dalam beberapa kalimat. -->

## As built

<!-- Apa yang benar-benar dibuat: endpoint, setelan, migrasi, berkas penting. -->

## Deviations from spec

<!-- Semua beda dari issue atau plan beserta alasannya. Tulis "Tidak ada" bila tidak ada. -->

## Verifikasi

<!-- Perintah yang dijalankan dan hasilnya, mis. gofmt -l ., go vet ./..., go test ./..., npm run typecheck && npm run build. -->

- [ ] `gofmt -l .` kosong, `go vet ./...` dan `go test ./...` lulus (dengan `KANCIL_TEST_DATABASE_URL`)
- [ ] UI berubah: `npm run typecheck && npm run build`, `npm run build:embed`, dan ukuran ≤ 1,5 MB gzip
- [ ] Perubahan perilaku disertai tes yang gagal tanpa perubahan ini
- [ ] Tidak ada rahasia, token, atau isi `.env*` di kode, log, atau deskripsi PR
- [ ] PR ini ditujukan ke `develop`

Refs #
