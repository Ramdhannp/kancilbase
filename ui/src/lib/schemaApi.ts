import type { Collection, CollectionType, Field, Rules } from "@/data/types";
import { api, ApiError } from "@/lib/http";

// Skema collection & field lewat /api/admin/collections* (internal/api/collections.go, fields.go).
// Perubahan selalu bisa di-dry-run (`?dryRun=true`): SQL, peringatan, dan dampak ke data dihitung
// server tanpa menjalankannya. Perubahan destruktif butuh `?confirm=<confirmWord>`.

/** Satu dampak perubahan terhadap data (migrate.Impact). */
export interface SchemaImpact {
  kind: string;
  table: string;
  column?: string;
  title: string;
  detail: string;
  rows?: number;
  severity: string;
}

/** Hasil perubahan skema (collections.Result). */
export interface SchemaResult {
  collection?: ApiCollection;
  sql: string[];
  dryRun: boolean;
  warnings?: string[];
  /** Path file migrasi yang ditulis otomatis (mode dev), bila ada. */
  migration?: string;
  impacts?: SchemaImpact[];
  destructive: boolean;
  confirmWord?: string;
}

export interface ApiCollection {
  id: string;
  name: string;
  type: CollectionType;
  fields: Field[];
  rules: Rules;
  isSystem: boolean;
  recordCount?: number;
}

export function toCollection(c: ApiCollection): Collection {
  return { id: c.id, name: c.name, type: c.type, fields: c.fields ?? [], rules: c.rules, isSystem: c.isSystem, records: [], recordCount: c.recordCount ?? 0 };
}

export async function listCollections(signal?: AbortSignal): Promise<Collection[]> {
  const r = await api.get<{ items: ApiCollection[] }>("/api/admin/collections", { signal });
  return r.items.map(toCollection);
}

/** Pengaturan kunci skema (GET /api/admin/settings/schema). */
export interface SchemaSettingsInfo {
  env: "dev" | "production";
  /** Perubahan skema dari UI diizinkan saat ini (dev, atau production yang sudah dibuka). */
  allowSchemaChanges: boolean;
  allowSchemaChangesInProduction: boolean;
  writeMigrationFiles: boolean;
  migrationsDir: string;
}

export async function fetchSchemaSettings(signal?: AbortSignal): Promise<SchemaSettingsInfo> {
  const r = await api.get<SchemaSettingsInfo & { env: string }>("/api/admin/settings/schema", { signal });
  return { ...r, env: r.env === "production" ? "production" : "dev" };
}

type Opts = { dryRun?: boolean; confirm?: string; signal?: AbortSignal };

const q = (o: Opts) => ({ dryRun: o.dryRun ? "true" : undefined, confirm: o.confirm });
const enc = encodeURIComponent;

export const schemaApi = {
  createCollection: (name: string, type: CollectionType, o: Opts = {}) => api.post<SchemaResult>("/api/admin/collections", { name, type }, { query: q(o), signal: o.signal }),
  renameCollection: (id: string, name: string, o: Opts = {}) => api.patch<SchemaResult>(`/api/admin/collections/${enc(id)}`, { name }, { query: q(o), signal: o.signal }),
  deleteCollection: (id: string, o: Opts = {}) => api.del<SchemaResult>(`/api/admin/collections/${enc(id)}`, { query: q(o), signal: o.signal }),
  addField: (id: string, field: Field, o: Opts = {}) => api.post<SchemaResult>(`/api/admin/collections/${enc(id)}/fields`, field, { query: q(o), signal: o.signal }),
  updateField: (id: string, current: string, field: Field, o: Opts = {}) =>
    api.patch<SchemaResult>(`/api/admin/collections/${enc(id)}/fields/${enc(current)}`, field, { query: q(o), signal: o.signal }),
  deleteField: (id: string, current: string, o: Opts = {}) => api.del<SchemaResult>(`/api/admin/collections/${enc(id)}/fields/${enc(current)}`, { query: q(o), signal: o.signal }),
};

/** Kode mesin galat server (`data.code`), mis. schema_locked, confirmation_required. */
export function errorCode(e: unknown): string | undefined {
  return e instanceof ApiError && typeof e.data.code === "string" ? e.data.code : undefined;
}

/** Pesan galat untuk ditampilkan; `schema_locked` dijelaskan bahwa kunci production aktif. */
export function schemaErrorMessage(e: unknown): string {
  if (!(e instanceof ApiError)) return "Terjadi kesalahan tak terduga.";
  if (errorCode(e) === "schema_locked") return e.message;
  if (e.status === 0) return e.message;
  // Galat validasi per field: `data.<field>.message`; pakai pesan field pertama bila ada.
  const first = Object.values(e.fieldErrors)[0];
  return first ?? e.message;
}

/** Ringkasan satu baris untuk notifikasi sesudah sukses, termasuk file migrasi yang ditulis. */
export function withMigration(message: string, res: SchemaResult): string {
  return res.migration ? `${message} File migrasi: ${res.migration}.` : message;
}

export const sqlText = (res: SchemaResult | undefined) => (res?.sql?.length ? res.sql.join("\n") : "");
