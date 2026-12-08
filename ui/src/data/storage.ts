import type { StorageDriver } from "@/data/files";

/** Pengaturan penyimpanan (PRD v0.2: `_settings`; kredensial hanya lewat environment, tidak di sini). */
export interface StorageSettings {
  /** Driver untuk unggahan baru. Berkas lama tetap di driver asalnya. */
  defaultDriver: StorageDriver;
  local: { path: string };
  s3: { endpoint: string; region: string; bucket: string; prefix: string; pathStyle: boolean; presignedRedirect: boolean };
  postgres: { maxSizeMB: number };
  /** Batas umum unggahan. */
  limits: { pendingQuota: number; pendingTtlHours: number };
}

export const initialStorage: StorageSettings = {
  defaultDriver: "local",
  local: { path: "./kb_storage" },
  s3: { endpoint: "https://s3.ap-southeast-1.amazonaws.com", region: "ap-southeast-1", bucket: "kancil-media", prefix: "uploads/", pathStyle: false, presignedRedirect: true },
  postgres: { maxSizeMB: 5 },
  limits: { pendingQuota: 10, pendingTtlHours: 24 },
};

/** Kredensial S3 dibaca dari environment server; UI hanya melihat apakah sudah terisi. */
export const S3_ENV = { accessKey: "KANCIL_S3_ACCESS_KEY", secretKey: "KANCIL_S3_SECRET_KEY", configured: true };
