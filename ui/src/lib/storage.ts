import type { StorageDriver } from "@/data/files";

/** Isian form (teks) supaya angka kosong/sementara tidak hilang saat mengetik. */
export interface StorageDraft {
  driver: StorageDriver;
  maxSizeMB: string;
  postgresMaxSizeMB: string;
  endpoint: string;
  region: string;
  bucket: string;
  prefix: string;
  pathStyle: boolean;
}

export interface StorageIssues {
  errors: Record<string, string>;
  warnings: Record<string, string>;
}

export const MAX_FILE_SIZE_MB = 100;

const BUCKET = /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/;

function isLocalHost(host: string) {
  return host === "localhost" || host === "127.0.0.1" || host === "::1" || host.endsWith(".local");
}

function intIn(v: string, min: number, max: number): boolean {
  return /^\d+$/.test(v.trim()) && Number(v) >= min && Number(v) <= max;
}

/** Pemeriksaan ringan di klien; server memvalidasi ulang dan menguji koneksi S3. */
export function validateStorage(d: StorageDraft): StorageIssues {
  const errors: Record<string, string> = {};
  const warnings: Record<string, string> = {};
  if (!intIn(d.maxSizeMB, 1, MAX_FILE_SIZE_MB)) errors.maxSizeMB = `Bilangan bulat 1–${MAX_FILE_SIZE_MB} MB.`;
  if (!intIn(d.postgresMaxSizeMB, 1, MAX_FILE_SIZE_MB)) errors.postgresMaxSizeMB = `Bilangan bulat 1–${MAX_FILE_SIZE_MB} MB.`;
  else if (Number(d.postgresMaxSizeMB) > 20) warnings.postgresMaxSizeMB = "Berkas besar di Postgres membuat database dan backup membengkak; pertimbangkan S3.";

  const endpoint = d.endpoint.trim();
  const bucket = d.bucket.trim();
  const s3Needed = d.driver === "s3";
  if (endpoint) {
    try {
      const u = new URL(endpoint);
      if (u.protocol !== "https:" && u.protocol !== "http:") errors.endpoint = "Gunakan alamat https:// (atau http:// untuk MinIO lokal).";
      else if (u.protocol === "http:" && !isLocalHost(u.hostname)) warnings.endpoint = "http:// mengirim data tanpa enkripsi; gunakan https:// di luar jaringan lokal.";
    } catch {
      errors.endpoint = "Alamat endpoint tidak valid, mis. https://s3.amazonaws.com.";
    }
  } else if (s3Needed) errors.endpoint = "Endpoint wajib diisi untuk driver S3.";
  if (bucket) {
    if (!BUCKET.test(bucket) || bucket.includes("..")) errors.bucket = "3–63 karakter: huruf kecil, angka, titik, atau strip; diawali dan diakhiri huruf/angka.";
  } else if (s3Needed) errors.bucket = "Nama bucket wajib diisi untuk driver S3.";
  if (s3Needed && !d.region.trim()) errors.region = "Region wajib diisi (mis. us-east-1).";
  if (d.prefix.startsWith("/")) errors.prefix = "Prefix tidak boleh diawali “/”.";
  return { errors, warnings };
}
