# Skema plugin dan migrasinya

Migrasi sistem `internal/migrate/system/0014_plugins.sql`. Bentuk tabel dikunci oleh
`TestPluginsSchemaShape` dan tes lain di `internal/migrate/plugins_test.go`: mengubah kolom atau
constraint berarti memperbarui tes itu, dokumen ini, dan PRD 6.1.

## `_plugins` — registri plugin terpasang

Satu baris per plugin terpasang. Kode plugin ada di binary; tabel ini hanya mencatat versi,
konfigurasi, dan status aktif.

| Kolom | Tipe | Catatan |
| --- | --- | --- |
| `id` | `uuid` PK | `gen_random_uuid()`. |
| `name` | `text` unik | Juga segmen URL `/api/plugins/<name>/…`. Huruf kecil, angka, dan tanda hubung; diawali huruf; tanpa hubung di ujung atau berurutan; maksimal 40 karakter (`_plugins_name_format`). Mis. `midtrans`, `otp-whatsapp`. |
| `version` | `text` | Semver: `1.2.3`, `1.2.3-rc.1`, `1.2.3+build.5` (`_plugins_version_format`). |
| `config` | `jsonb` | Selalu objek JSON, default `{}` (`_plugins_config_object`). Tidak pernah NULL. |
| `enabled` | `boolean` | Default **`false`**: plugin yang baru terdaftar tidak membuka endpoint atau menjalankan hook sampai admin mengaktifkannya. |
| `created_at` | `timestamptz` | Waktu terdaftar. |
| `updated_at` | `timestamptz` | Dikelola aplikasi (seperti tabel sistem lain, tanpa trigger); tidak ada di PRD 6.1. |

Tidak ada foreign key: tabel lain merujuk plugin lewat `name` bila perlu.

## Batas dan keputusan

- `_plugins` **bukan collection**. Ia tidak terdaftar di `_collections`, tidak bisa dibaca atau
  ditulis lewat `/api/collections/_plugins/…`, dan collection dengan nama itu ditolak
  (`TestPluginsTableIsNotACollection`). Pengelolaan lewat API admin plugin (task berikutnya).
- Migrasi memakai `CREATE TABLE IF NOT EXISTS`, jadi instalasi lama naik hanya dengan
  menjalankan file ini, dan menjalankannya ulang tidak menghapus baris
  (`TestPluginsMigrationUpgradesExistingInstall`). Riwayatnya tercatat `applied_via = system`.
- **Penyimpanan nilai rahasia belum diputuskan.** PRD 6.1 menyebut kredensial sensitif hanya dari
  environment variable, sedangkan alur 4.6 dan form admin UI mengisinya di halaman pengaturan.
  `config` sebaiknya hanya memuat pengaturan non-rahasia sampai keputusan itu dibuat; tabel ini
  tidak menyimpan rahasia secara khusus (tanpa enkripsi).
