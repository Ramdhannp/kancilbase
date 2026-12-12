import type { StorageDriver } from "@/data/files";

/** Peringatan dari server (GET /api/admin/settings/storage). */
export interface StorageWarning {
  code: string;
  message: string;
  collection?: string;
  field?: string;
}

/** Pengaturan penyimpanan dari server. Kredensial S3 tidak pernah dikirim, hanya apakah sudah ada di environment. */
export interface StorageSettings {
  /** Driver untuk unggahan baru. Berkas lama tetap di driver asalnya. */
  driver: StorageDriver;
  /** Batas ukuran per berkas untuk semua field (MB). */
  maxSizeMB: number;
  /** Batas ukuran per berkas untuk driver Postgres (MB). */
  postgresMaxSizeMB: number;
  s3: { endpoint: string; region: string; bucket: string; prefix: string; pathStyle: boolean; credentialsConfigured: boolean };
  /** Driver yang bisa dipakai di instance ini sekarang. */
  available: StorageDriver[];
  /** Batas efektif (MB) untuk driver bawaan. */
  effectiveMB: number;
  warnings: StorageWarning[];
}

/** Variabel lingkungan kredensial S3 (tidak ada di respons server; tetap dari dokumentasi). */
export const S3_ENV = { accessKey: "KANCIL_S3_ACCESS_KEY", secretKey: "KANCIL_S3_SECRET_KEY" };
