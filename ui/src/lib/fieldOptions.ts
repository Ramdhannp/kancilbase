// Klien tiruan untuk GET /api/admin/collections/{id}/fields/{field}/options?q=&ids=&limit=
// (internal/api/field_options.go). Bentuk response & aturan pencarian sama dengan backend,
// sehingga saat backend tersambung cukup ganti isi fungsi ini dengan fetch.
import type { Collection, Field } from "@/data/types";

export const LABEL_FIELDS = ["name", "title", "email", "slug", "body"];
export const DEFAULT_OPTIONS_LIMIT = 20;
export const MAX_OPTIONS_LIMIT = 100;

export interface FieldOption {
  value: string;
  label: string;
}

export interface FieldOptionsResult {
  field: string;
  type: string;
  collection?: string;
  labelField?: string;
  items: FieldOption[];
  /** Ada opsi lain di luar limit: persempit dengan q. */
  hasMore: boolean;
}

export interface FieldOptionsQuery {
  q?: string;
  ids?: string[];
  limit?: number;
}

/** Field label collection: field pertama di LABEL_FIELDS yang ada dan tidak hidden (sama dengan backend). */
export function labelFieldOf(c: Collection): string {
  return LABEL_FIELDS.find((n) => c.fields.some((f) => f.name === n && !f.hidden)) ?? "id";
}

export async function fetchFieldOptions(collections: Collection[], field: Field, query: FieldOptionsQuery = {}): Promise<FieldOptionsResult> {
  await new Promise((r) => setTimeout(r, 120)); // latensi tiruan
  let limit = query.limit && query.limit > 0 ? query.limit : DEFAULT_OPTIONS_LIMIT;
  limit = Math.min(limit, MAX_OPTIONS_LIMIT);
  const needle = (query.q ?? "").trim();

  if (field.type === "select") {
    const opts = (field.options ?? []).filter((o) => !needle || o.toLowerCase().includes(needle.toLowerCase()));
    return { field: field.name, type: field.type, items: opts.slice(0, limit).map((o) => ({ value: o, label: o })), hasMore: opts.length > limit };
  }
  if (field.type !== "relation") throw new Error("Opsi hanya tersedia untuk field select dan relation.");
  const target = collections.find((c) => c.name === field.relationTo);
  if (!target) throw new Error("Collection tujuan relation tidak ditemukan.");

  const labelField = labelFieldOf(target);
  const labelOf = (r: Record<string, unknown>) => {
    const v = r[labelField];
    return v == null || v === "" ? String(r.id) : String(v);
  };
  let rows = target.records;
  if (query.ids?.length) {
    rows = rows.filter((r) => query.ids!.includes(r.id));
    limit = query.ids.length;
  } else if (needle) {
    const n = needle.toLowerCase();
    rows = rows.filter((r) => labelOf(r).toLowerCase().includes(n) || r.id.startsWith(n));
  }
  const sorted = [...rows].sort((a, b) => labelOf(a).localeCompare(labelOf(b)) || a.id.localeCompare(b.id));
  return {
    field: field.name,
    type: field.type,
    collection: target.name,
    labelField,
    items: sorted.slice(0, limit).map((r) => ({ value: r.id, label: labelOf(r) })),
    hasMore: sorted.length > limit,
  };
}
