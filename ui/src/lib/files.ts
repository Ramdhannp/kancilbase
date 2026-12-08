import type { FileStatus, StorageDriver, StoredFile } from "@/data/files";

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
  return files
    .filter(
      (x) =>
        (f.status === "all" || x.status === f.status) &&
        (f.kind === "all" || fileKind(x.mime) === f.kind) &&
        (f.collection === "all" || x.collection === f.collection) &&
        (needle === "" || x.name.toLowerCase().includes(needle) || x.uploadedBy.toLowerCase().includes(needle) || `${x.collection}.${x.field}`.includes(needle)),
    )
    .sort((a, b) => b.uploadedAt.localeCompare(a.uploadedAt));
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
