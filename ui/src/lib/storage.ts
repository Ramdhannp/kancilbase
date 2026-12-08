import type { StorageDriver } from "@/data/files";
import type { StorageSettings } from "@/data/storage";

export interface StorageIssues {
  /** Kunci seperti "s3.bucket", "local.path", "postgres.maxSizeMB", "limits.pendingQuota". */
  errors: Record<string, string>;
  warnings: Record<string, string>;
}

const BUCKET = /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/;

function isLocalHost(host: string) {
  return host === "localhost" || host === "127.0.0.1" || host === "::1" || host.endsWith(".local");
}

export function validateStorage(s: StorageSettings): StorageIssues {
  const errors: Record<string, string> = {};
  const warnings: Record<string, string> = {};

  const path = s.local.path.trim();
  if (!path) errors["local.path"] = "Folder penyimpanan wajib diisi.";
  else if (path.length > 200) errors["local.path"] = "Maksimal 200 karakter.";
  else if (path.split(/[\\/]/).includes("..")) errors["local.path"] = "Tidak boleh memuat “..”.";

  const bucket = s.s3.bucket.trim();
  if (!bucket) errors["s3.bucket"] = "Nama bucket wajib diisi.";
  else if (!BUCKET.test(bucket) || bucket.includes("..")) errors["s3.bucket"] = "3–63 karakter: huruf kecil, angka, titik, atau strip; diawali dan diakhiri huruf/angka.";

  try {
    const u = new URL(s.s3.endpoint.trim());
    if (u.protocol !== "https:" && u.protocol !== "http:") errors["s3.endpoint"] = "Gunakan alamat https:// (atau http:// untuk MinIO lokal).";
    else if (u.protocol === "http:" && !isLocalHost(u.hostname)) warnings["s3.endpoint"] = "http:// mengirim data tanpa enkripsi; gunakan https:// di luar jaringan lokal.";
    else if (u.pathname !== "/" || u.search) errors["s3.endpoint"] = "Isi alamat server saja, tanpa path atau query.";
  } catch {
    errors["s3.endpoint"] = "Alamat endpoint tidak valid, mis. https://s3.amazonaws.com.";
  }
  if (!s.s3.region.trim()) errors["s3.region"] = "Region wajib diisi (mis. us-east-1).";
  if (s.s3.prefix.startsWith("/")) errors["s3.prefix"] = "Prefix tidak boleh diawali “/”.";

  const mb = s.postgres.maxSizeMB;
  if (!Number.isInteger(mb) || mb < 1 || mb > 100) errors["postgres.maxSizeMB"] = "Bilangan bulat 1–100 MB.";
  else if (mb > 20) warnings["postgres.maxSizeMB"] = "Berkas besar di Postgres membuat database dan backup membengkak; pertimbangkan S3.";

  if (!Number.isInteger(s.limits.pendingQuota) || s.limits.pendingQuota < 1 || s.limits.pendingQuota > 1000) errors["limits.pendingQuota"] = "Bilangan bulat 1–1000.";
  if (!Number.isInteger(s.limits.pendingTtlHours) || s.limits.pendingTtlHours < 1 || s.limits.pendingTtlHours > 168) errors["limits.pendingTtlHours"] = "Bilangan bulat 1–168 jam.";

  return { errors, warnings };
}

/** Kunci error yang membuat driver tertentu tidak bisa dipakai sebagai bawaan. */
export function driverBlocked(driver: StorageDriver, issues: StorageIssues): boolean {
  const prefix = driver === "s3" ? "s3." : driver === "local" ? "local." : "postgres.";
  return Object.keys(issues.errors).some((k) => k.startsWith(prefix));
}

export function sameSettings(a: StorageSettings, b: StorageSettings): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

export type ConnectionResult = { ok: true; message: string } | { ok: false; message: string };

/** Uji koneksi tiruan: bucket yang memuat "gagal" ditolak, kredensial kosong ditolak. */
export function simulateConnectionTest(s: StorageSettings, credentialsSet: boolean): ConnectionResult {
  if (!credentialsSet) return { ok: false, message: "Kredensial belum diatur di environment server." };
  if (/gagal/i.test(s.s3.bucket)) return { ok: false, message: `Bucket “${s.s3.bucket}” tidak ditemukan atau akses ditolak (403).` };
  return { ok: true, message: `Terhubung ke ${new URL(s.s3.endpoint).host}; bucket “${s.s3.bucket}” bisa dibaca dan ditulis.` };
}
