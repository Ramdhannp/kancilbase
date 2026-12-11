import type { FileStatus, StorageDriver } from "@/data/files";

export type FileKind = "image" | "video" | "document" | "other";

export const KIND_LABEL: Record<FileKind, string> = { image: "Gambar", video: "Video", document: "Dokumen", other: "Lainnya" };
export const STATUS_LABEL: Record<FileStatus, string> = { attached: "Terpasang", pending: "Belum dipasang", pending_delete: "Menunggu dihapus", deleted: "Sudah dihapus" };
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

export const PAGE_SIZE = 20;

/** Keterangan singkat kelanjutan nasib berkas, ditampilkan di bawah lencana status. */
export function statusHint(f: { status: FileStatus; owner?: { collection: string; id: string } }): string {
  switch (f.status) {
    case "pending_delete":
      return "Dihapus fisik di pembersihan berikutnya";
    case "deleted":
      return "Isi fisik sudah dihapus";
    case "attached":
      return f.owner ? `${f.owner.collection}/${f.owner.id.slice(0, 8)}` : "";
    default:
      return "Dibersihkan otomatis bila tidak dipasang";
  }
}

/** `<collection>:<uuid>` → "collection · 1a2b3c4d". */
export function shortActor(by: string): string {
  const i = by.indexOf(":");
  return i < 0 ? by : `${by.slice(0, i)} · ${by.slice(i + 1, i + 9)}`;
}
