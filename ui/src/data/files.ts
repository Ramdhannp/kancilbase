// Tipe halaman Berkas & Media; bentuknya mengikuti GET /api/admin/files (tabel `_files`).

export type StorageDriver = "local" | "s3" | "postgres";

/** pending = diunggah tapi belum dipasang ke record; pending_delete = menunggu job pembersihan; deleted = sudah dihapus fisik. */
export type FileStatus = "pending" | "attached" | "pending_delete" | "deleted";

export const FILE_STATUSES: FileStatus[] = ["attached", "pending", "pending_delete", "deleted"];
export const STORAGE_DRIVERS: StorageDriver[] = ["local", "s3", "postgres"];

/** Record pemilik berkas yang terpasang. */
export interface FileOwner {
  collection: string;
  id: string;
  field: string;
}

export interface StoredFile {
  id: string;
  /** Nama asli dari pengunggah (nama objek di storage diacak). */
  name: string;
  mime: string;
  size: number;
  driver: StorageDriver;
  status: FileStatus;
  /** Collection & field tujuan unggahan; kosong bila collection/field-nya sudah dihapus. */
  collection: string;
  field: string;
  /** Record pemilik; kosong selama masih pending. */
  owner?: FileOwner;
  /** Berkas `public` boleh diakses tanpa token. */
  public: boolean;
  /** `<collection>:<id>` pengunggah; kosong bila tidak diketahui. */
  uploadedBy: string;
  uploadedAt: string;
  deleteRequestedAt?: string;
  deletedAt?: string;
}

/** Field bertipe `file` yang bisa dituju unggahan (diambil dari skema collection). */
export interface UploadTarget {
  collection: string;
  field: string;
  maxSizeMB: number;
  /** Kosong = semua tipe. Mendukung wildcard seperti `image/*`. */
  mimeTypes: string[];
  maxFiles: number;
  public: boolean;
}

export interface CountBytes {
  count: number;
  bytes: number;
}

/** Ringkasan server: semua saringan kecuali status. */
export interface FileSummary {
  total: CountBytes;
  byStatus: Record<FileStatus, CountBytes>;
  byDriver: Record<StorageDriver, CountBytes>;
}
