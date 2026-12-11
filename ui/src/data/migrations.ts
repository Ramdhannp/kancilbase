// Bentuk data halaman Migrasi (dibangun dari GET /api/admin/migrations + /migrations/preview).
import type { Impact } from "@/lib/migrationImpact";

export type MigrationStatus = "applied" | "pending" | "drift" | "missing";

export interface MigrationConflict {
  collection: string;
  key: string;
  message?: string;
  severity: string;
}

export interface Migration {
  /** Nama file di folder migrations/, mis. 1733000000_create_posts.sql */
  file: string;
  status: MigrationStatus;
  /** sha256 isi file saat ini (null bila file hilang). */
  checksum: string | null;
  /** checksum yang tercatat di _migrations saat dijalankan (null bila belum). */
  appliedChecksum: string | null;
  appliedAt: string | null;
  /** Dijalankan lewat CLI (`kancil migrate up`) atau tombol di admin UI; null bila belum jalan. */
  appliedVia?: "cli" | "ui" | null;
  /** Lama eksekusi (ms) yang tercatat di `_migrations`. */
  durationMs?: number | null;
  /** Ringkasan isi, bila server menghitungnya (pratinjau file yang belum jalan / berubah). */
  summary: string;
  collections: string[];
  destructive: boolean;
  /** Dampak dari dry-run server (hanya untuk file yang belum jalan atau berubah). */
  impacts?: Impact[];
  conflicts?: MigrationConflict[];
  /** Hasil dry-run file ini: ok, failed, skipped, not_run. */
  dryRun?: string;
  /** Galat dry-run bila gagal. */
  error?: string;
}
