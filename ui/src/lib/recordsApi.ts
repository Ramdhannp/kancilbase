import type { CollectionRecord, Field } from "@/data/types";
import { api } from "@/lib/http";

// Record collection lewat /api/collections/{c}/records (internal/api/records.go) dan unggah berkas
// lewat POST /api/files (files.go). Pencarian, filter, urutan, dan paginasi dikerjakan server.

export interface RecordsPage {
  page: number;
  perPage: number;
  totalItems: number;
  totalPages: number;
  items: CollectionRecord[];
}

export interface ListParams {
  page: number;
  perPage: number;
  /** Mis. "-created_at" (turun) atau "title" (naik). */
  sort?: string;
  filter?: string;
  expand?: string;
}

const base = (collection: string) => `/api/collections/${encodeURIComponent(collection)}/records`;

export function listRecords(collection: string, p: ListParams, signal?: AbortSignal): Promise<RecordsPage> {
  return api.get<RecordsPage>(base(collection), { query: { page: p.page, perPage: p.perPage, sort: p.sort, filter: p.filter, expand: p.expand }, signal });
}

export const createRecord = (collection: string, body: Record<string, unknown>) => api.post<CollectionRecord>(base(collection), body);
export const updateRecord = (collection: string, id: string, body: Record<string, unknown>) => api.patch<CollectionRecord>(`${base(collection)}/${encodeURIComponent(id)}`, body);
export const deleteRecord = (collection: string, id: string) => api.del<void>(`${base(collection)}/${encodeURIComponent(id)}`);

/** Kutip nilai string untuk sintaks filter (escape \ dan '). */
export const quoteFilter = (s: string) => `'${s.replace(/\\/g, "\\\\").replace(/'/g, "\\'")}'`;

/** Pencarian sederhana → filter server: nilai muncul di salah satu field teks/pilihan yang terlihat. */
export function searchFilter(fields: Field[], q: string): string {
  const term = q.trim();
  if (!term) return "";
  // `id` bertipe uuid di Postgres: operator ~ tidak berlaku, jadi tidak ikut dicari.
  const cols = fields.filter((f) => !f.hidden && f.name !== "id" && (f.type === "text" || f.type === "select"));
  if (cols.length === 0) return "";
  return `(${cols.map((f) => `${f.name} ~ ${quoteFilter(term)}`).join(" || ")})`;
}

/** Gabungkan beberapa filter dengan AND, melewati yang kosong. */
export function andFilters(...parts: string[]): string {
  const p = parts.map((x) => x.trim()).filter(Boolean);
  if (p.length <= 1) return p[0] ?? "";
  return p.map((x) => `(${x})`).join(" && ");
}

export interface UploadedFile {
  id: string;
  name: string;
  mimeType: string;
  size: number;
  status: string;
  public: boolean;
}

/** POST /api/files?collection=&field=: unggah satu berkas (pending sampai dipasang ke record). */
export function uploadFile(collection: string, field: string, file: File, signal?: AbortSignal): Promise<UploadedFile> {
  const form = new FormData();
  form.append("file", file);
  return api.post<UploadedFile>("/api/files", form, { query: { collection, field }, signal });
}

/** GET /api/files/{id}/url: URL (bertanda tangan bila privat) untuk pratinjau/unduhan. */
export function fileUrl(id: string, signal?: AbortSignal): Promise<{ url: string; public?: boolean; expiresAt?: string | null }> {
  return api.get(`/api/files/${encodeURIComponent(id)}/url`, { signal });
}
