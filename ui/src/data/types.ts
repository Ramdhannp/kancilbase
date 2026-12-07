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
}
