// Bentuk data mengikuti tabel `_files` (PRD Plan 2, v0.2). Data tiruan untuk halaman Berkas & Media.

export type StorageDriver = "local" | "s3" | "postgres";

/** pending = diunggah tapi belum dipasang ke record; pending_delete = menunggu job pembersihan. */
export type FileStatus = "pending" | "attached" | "pending_delete";

export interface StoredFile {
  id: string;
  /** Nama asli dari pengunggah (nama objek di storage diacak). */
  name: string;
  mime: string;
  size: number;
  driver: StorageDriver;
  status: FileStatus;
  /** Collection & field tempat berkas dipasang (atau yang dituju saat upload). */
  collection: string;
  field: string;
  /** Record pemilik; kosong selama masih pending. */
  recordId?: string;
  /** Berkas `public` boleh diakses tanpa token. */
  public: boolean;
  uploadedBy: string;
  uploadedAt: string;
}

export const initialFiles: StoredFile[] = [
  { id: "f_01", name: "hero-banner.jpg", mime: "image/jpeg", size: 1_840_000, driver: "s3", status: "attached", collection: "posts", field: "cover", recordId: "rec_0007", public: true, uploadedBy: "rani@kancil.id", uploadedAt: "2026-12-07T09:12:00Z" },
  { id: "f_02", name: "logo-toko.svg", mime: "image/svg+xml", size: 14_200, driver: "postgres", status: "attached", collection: "products", field: "logo", recordId: "rec_0003", public: true, uploadedBy: "rani@kancil.id", uploadedAt: "2026-12-06T14:40:00Z" },
  { id: "f_03", name: "katalog-desember.pdf", mime: "application/pdf", size: 4_920_000, driver: "s3", status: "attached", collection: "products", field: "brosur", recordId: "rec_0011", public: false, uploadedBy: "marco@kancil.id", uploadedAt: "2026-12-05T08:05:00Z" },
  { id: "f_04", name: "foto-produk-1.png", mime: "image/png", size: 960_000, driver: "local", status: "attached", collection: "products", field: "photos", recordId: "rec_0011", public: true, uploadedBy: "marco@kancil.id", uploadedAt: "2026-12-05T08:07:00Z" },
  { id: "f_05", name: "foto-produk-2.png", mime: "image/png", size: 1_120_000, driver: "local", status: "attached", collection: "products", field: "photos", recordId: "rec_0011", public: true, uploadedBy: "marco@kancil.id", uploadedAt: "2026-12-05T08:07:00Z" },
  { id: "f_06", name: "avatar-bayu.webp", mime: "image/webp", size: 38_500, driver: "postgres", status: "attached", collection: "users", field: "avatar", recordId: "rec_0002", public: false, uploadedBy: "bayu@kancil.id", uploadedAt: "2026-12-04T19:22:00Z" },
  { id: "f_07", name: "kontrak-vendor.docx", mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", size: 212_000, driver: "local", status: "attached", collection: "contracts", field: "dokumen", recordId: "rec_0001", public: false, uploadedBy: "rani@kancil.id", uploadedAt: "2026-12-03T11:30:00Z" },
  { id: "f_08", name: "rekap-penjualan.csv", mime: "text/csv", size: 76_300, driver: "local", status: "attached", collection: "reports", field: "lampiran", recordId: "rec_0005", public: false, uploadedBy: "marco@kancil.id", uploadedAt: "2026-12-02T16:10:00Z" },
  { id: "f_09", name: "draft-banner-promo.png", mime: "image/png", size: 2_310_000, driver: "s3", status: "pending", collection: "posts", field: "cover", public: true, uploadedBy: "rani@kancil.id", uploadedAt: "2026-12-08T03:55:00Z" },
  { id: "f_10", name: "video-demo.mp4", mime: "video/mp4", size: 18_700_000, driver: "s3", status: "pending", collection: "posts", field: "media", public: false, uploadedBy: "marco@kancil.id", uploadedAt: "2026-12-08T02:18:00Z" },
  { id: "f_11", name: "foto-lama.jpg", mime: "image/jpeg", size: 890_000, driver: "local", status: "pending_delete", collection: "products", field: "photos", recordId: "rec_0009", public: true, uploadedBy: "marco@kancil.id", uploadedAt: "2026-11-20T10:00:00Z" },
  { id: "f_12", name: "notulen-rapat.pdf", mime: "application/pdf", size: 305_000, driver: "postgres", status: "attached", collection: "reports", field: "lampiran", recordId: "rec_0006", public: false, uploadedBy: "rani@kancil.id", uploadedAt: "2026-11-28T13:45:00Z" },
];
