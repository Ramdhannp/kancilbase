import { PENDING_TTL_HOURS, type FileStatus, type StorageDriver, type StoredFile } from "@/data/files";

export type FileKind = "image" | "video" | "document" | "other";

export const KIND_LABEL: Record<FileKind, string> = { image: "Gambar", video: "Video", document: "Dokumen", other: "Lainnya" };
export const STATUS_LABEL: Record<FileStatus, string> = { attached: "Terpasang", pending: "Belum dipasang", pending_delete: "Menunggu dihapus" };
export const DRIVER_LABEL: Record<StorageDriver, string> = { local: "Lokal", s3: "S3", postgres: "Postgres" };

export function fileKind(mime: string): FileKind {
  if (mime.startsWith("image/")) return "image";
  if (mime.startsWith("video/")) return "video";
  if (mime === "application/pdf" || mime.startsWith("text/") || mime.includes("word") || mime.includes("sheet") || mime.includes("presentation")) return "document";
  return "other";
}

/** 1.840.000 → "1,8 MB" (basis 1000, sama dengan batas ukuran di field file). */
export function formatSize(bytes: number): string {
  if (bytes < 1000) return `${bytes} B`;
  const units = ["KB", "MB", "GB"];
  let v = bytes / 1000;
  let i = 0;
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000;
    i++;
  }
  return `${v.toLocaleString("id-ID", { maximumFractionDigits: v < 10 ? 1 : 0 })} ${units[i]}`;
}

export interface FileFilter {
  q: string;
  status: FileStatus | "all";
  kind: FileKind | "all";
  collection: string | "all";
}

export function filterFiles(files: StoredFile[], f: FileFilter): StoredFile[] {
  const needle = f.q.trim().toLowerCase();
  return files.filter(
    (x) =>
      (f.status === "all" || x.status === f.status) &&
      (f.kind === "all" || fileKind(x.mime) === f.kind) &&
      (f.collection === "all" || x.collection === f.collection) &&
      (needle === "" || x.name.toLowerCase().includes(needle) || x.uploadedBy.toLowerCase().includes(needle) || `${x.collection}.${x.field}`.includes(needle)),
  );
}

export interface FileStats {
  count: number;
  bytes: number;
  byStatus: Record<FileStatus, number>;
  byDriver: Record<StorageDriver, { count: number; bytes: number }>;
}

export function fileStats(files: StoredFile[]): FileStats {
  const s: FileStats = {
    count: files.length,
    bytes: 0,
    byStatus: { attached: 0, pending: 0, pending_delete: 0 },
    byDriver: { local: { count: 0, bytes: 0 }, s3: { count: 0, bytes: 0 }, postgres: { count: 0, bytes: 0 } },
  };
  for (const x of files) {
    s.bytes += x.size;
    s.byStatus[x.status]++;
    s.byDriver[x.driver].count++;
    s.byDriver[x.driver].bytes += x.size;
  }
  return s;
}

export type SortKey = "name" | "size" | "uploadedAt";
export type SortDir = "asc" | "desc";

export function sortFiles(files: StoredFile[], key: SortKey, dir: SortDir): StoredFile[] {
  const sign = dir === "asc" ? 1 : -1;
  return [...files].sort((a, b) => {
    const c = key === "size" ? a.size - b.size : key === "name" ? a.name.localeCompare(b.name, "id") : a.uploadedAt.localeCompare(b.uploadedAt);
    return c === 0 ? a.id.localeCompare(b.id) : c * sign;
  });
}

export const PAGE_SIZE = 10;

export function paginate<T>(rows: T[], page: number, size = PAGE_SIZE): { items: T[]; page: number; pages: number; from: number; to: number } {
  const pages = Math.max(1, Math.ceil(rows.length / size));
  const p = Math.min(Math.max(1, page), pages);
  const start = (p - 1) * size;
  const items = rows.slice(start, start + size);
  return { items, page: p, pages, from: items.length ? start + 1 : 0, to: start + items.length };
}

/** Sisa jam sebelum berkas pending dibersihkan; <= 0 berarti sudah kedaluwarsa. */
export function pendingHoursLeft(f: StoredFile, now: string, ttlHours = PENDING_TTL_HOURS): number {
  return ttlHours - (new Date(now).getTime() - new Date(f.uploadedAt).getTime()) / 3_600_000;
}

/** Keterangan singkat kelanjutan nasib berkas, ditampilkan di bawah lencana status. */
export function statusHint(f: StoredFile, now: string, ttlHours = PENDING_TTL_HOURS): string {
  if (f.status === "pending_delete") return "Dihapus fisik di pembersihan berikutnya";
  if (f.status === "attached") return f.recordId ? `Record ${f.recordId}` : "";
  const left = pendingHoursLeft(f, now, ttlHours);
  if (left <= 0) return "Kedaluwarsa, dibersihkan di pembersihan berikutnya";
  return left < 1 ? "Dibersihkan kurang dari 1 jam lagi" : `Dibersihkan ±${Math.floor(left)} jam lagi`;
}

/** Yang akan dihapus job pembersihan: berkas menunggu dihapus dan pending yang kedaluwarsa. */
export function cleanupPlan(files: StoredFile[], now: string, ttlHours = PENDING_TTL_HOURS): { pendingDelete: StoredFile[]; expired: StoredFile[] } {
  return {
    pendingDelete: files.filter((f) => f.status === "pending_delete"),
    expired: files.filter((f) => f.status === "pending" && pendingHoursLeft(f, now, ttlHours) <= 0),
  };
}
