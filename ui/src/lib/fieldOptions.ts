import type { Collection, Field } from "@/data/types";
import { api } from "@/lib/http";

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

/**
 * GET /api/admin/collections/{id}/fields/{field}/options?q=&ids=&limit= (internal/api/field_options.go):
 * pilihan field select, atau record collection tujuan relation beserta labelnya.
 */
export function fetchFieldOptions(collectionId: string, field: Field, query: FieldOptionsQuery = {}, signal?: AbortSignal): Promise<FieldOptionsResult> {
  return api.get<FieldOptionsResult>(`/api/admin/collections/${encodeURIComponent(collectionId)}/fields/${encodeURIComponent(field.name)}/options`, {
    query: { q: query.q?.trim(), ids: query.ids?.length ? query.ids.join(",") : undefined, limit: query.limit },
    signal,
  });
}
