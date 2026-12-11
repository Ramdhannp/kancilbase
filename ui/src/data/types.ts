// Bentuk data mengikuti tabel sistem `_collections` di PRD (bagian 6.1).

export type FieldType = "text" | "number" | "bool" | "date" | "json" | "relation" | "file" | "select";

export type CollectionType = "base" | "auth" | "view";

export type RuleOperation = "list" | "view" | "create" | "update" | "delete";

export interface Field {
  name: string;
  type: FieldType;
  required?: boolean;
  /** Field hidden tidak pernah dikirim lewat REST/SSE, jadi tidak tampil di grid. */
  hidden?: boolean;
  /** Field bawaan sistem (id, created_at, ...) — tidak bisa dihapus. */
  system?: boolean;
  /** Untuk tipe `relation`: nama collection tujuan. */
  relationTo?: string;
  /** Untuk tipe `select`: pilihan nilai. */
  options?: string[];
  /** Untuk tipe `file`: batas ukuran (MB) dan whitelist MIME. */
  maxSizeMB?: number;
  mimeTypes?: string[];
  /** Untuk tipe `file`: berkas boleh diunduh tanpa token (GET /api/files/{id}). */
  public?: boolean;
  /** Untuk tipe `file`: jumlah berkas maksimum (0/1 = satu berkas, 2–99 = daftar). */
  maxFiles?: number;
}

/** `null` = rule kosong (terkunci, hanya superuser). `"@public"` = terbuka. */
export type Rules = Record<RuleOperation, string | null>;

export type RecordValue = string | number | boolean | null | Record<string, unknown>;

export interface CollectionRecord {
  id: string;
  [field: string]: RecordValue;
}

export interface Collection {
  id: string;
  name: string;
  type: CollectionType;
  fields: Field[];
  rules: Rules;
  isSystem: boolean;
  records: CollectionRecord[];
  /** Jumlah record menurut server (`recordCount`); `records` baru dimuat halaman Records. */
  recordCount?: number;
}

/** Satu baris perubahan rule di `_logs` (PRD FR-07: setiap perubahan rule dicatat). */
export interface RuleLogEntry {
  id: string;
  /** id collection (stabil walau collection di-rename). */
  collectionId: string;
  op: RuleOperation;
  before: string | null;
  after: string | null;
  actor: string;
  at: string;
  /** Alasan perubahan (dicatat server; wajib di production). */
  reason?: string;
  /** Mode server saat rule diubah. */
  env?: string;
  /** File migrasi yang memuat perubahan ini; kosong = belum ada di file. */
  recordedIn?: string;
}
