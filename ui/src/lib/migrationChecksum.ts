// Indikator checksum migrasi: isi file di folder dibandingkan dengan yang tercatat di `_migrations`.
import type { Migration } from "@/data/migrations";

export type ChecksumVerdict = "match" | "mismatch" | "unrecorded" | "file-missing";

export interface ChecksumInfo {
  verdict: ChecksumVerdict;
  label: string;
  /** Apa artinya dan apa yang harus dilakukan. */
  hint: string;
}

export function checksumInfo(m: Pick<Migration, "status" | "checksum" | "appliedChecksum">): ChecksumInfo {
  if (m.status === "missing" || !m.checksum) {
    return { verdict: "file-missing", label: "File hilang", hint: "Checksum tercatat di _migrations tetapi file tidak ada di folder. Pulihkan file dari git atau backup; instance lain bisa gagal menjalankan migrasi berikutnya tanpa file ini." };
  }
  if (!m.appliedChecksum) {
    return { verdict: "unrecorded", label: "Belum dicatat", hint: "Belum dijalankan, jadi belum ada checksum di _migrations. Checksum dicatat saat kancil migrate up berhasil." };
  }
  if (m.checksum !== m.appliedChecksum) {
    return { verdict: "mismatch", label: "Beda", hint: "Isi file berubah setelah dijalankan. Jangan ubah migrasi lama: kembalikan isinya dari git, lalu buat file migrasi baru untuk perubahan tambahan." };
  }
  return { verdict: "match", label: "Cocok", hint: "Isi file sama dengan yang dijalankan." };
}
