import type { CollectionRecord, RuleOperation, Rules } from "@/data/types";
import { api, ApiError } from "@/lib/http";
import type { Access, Endpoint, HttpMethod } from "@/lib/api";

// Cuplikan API (api-preview), simulasi akses (rules/simulate), dan "Coba" di API Explorer.

interface ServerEndpoint {
  id: string;
  method: HttpMethod;
  path: string;
  title: string;
  op?: RuleOperation;
  rule: string | null;
  access?: Access;
  description: string;
  curl: string;
  fetch: string;
  sdk: string;
  responseStatus: string;
  response: unknown;
  statuses: { code: number; text: string }[];
}

export interface ListParam {
  name: string;
  example: string;
  text: string;
}

export interface ApiPreviewData {
  baseUrl: string;
  collection: string;
  endpoints: Endpoint[];
  listParams: ListParam[];
}

/** GET /api/admin/collections/{id}/api-preview: contoh endpoint, curl/fetch/SDK, response, dan status dari server. */
export async function fetchApiPreview(collectionId: string, signal?: AbortSignal): Promise<ApiPreviewData> {
  const r = await api.get<{ baseUrl: string; collection: string; endpoints: ServerEndpoint[]; listParams: ListParam[] }>(`/api/admin/collections/${encodeURIComponent(collectionId)}/api-preview`, { signal });
  return {
    baseUrl: r.baseUrl,
    collection: r.collection,
    listParams: r.listParams ?? [],
    endpoints: r.endpoints.map((e) => ({
      id: e.id,
      method: e.method,
      path: e.path,
      title: e.title,
      op: e.op,
      description: e.description,
      curl: e.curl,
      fetch: e.fetch,
      sdk: e.sdk,
      responseStatus: e.responseStatus,
      response: e.response == null ? null : typeof e.response === "string" ? e.response : JSON.stringify(e.response, null, 2),
      statuses: e.statuses ?? [],
    })),
  };
}

// ---- Uji akses ----

export interface SimStep {
  label: string;
  ok: boolean;
  detail?: string;
}

export interface SimVerdict {
  status: number;
  summary: string;
  steps: SimStep[];
  visible?: number;
  total?: number;
}

export type SimCaller = { kind: "anon" } | { kind: "superuser" } | { kind: "user"; id: string; collection: string };

/** POST …/rules/simulate: status yang akan diterima request sungguhan beserta langkahnya (create di-ROLLBACK). */
export function simulateAccess(
  collectionId: string,
  input: { op: RuleOperation; caller: SimCaller; recordId?: string; body?: Record<string, unknown>; rules?: Partial<Rules> },
  signal?: AbortSignal,
): Promise<SimVerdict> {
  return api.post<SimVerdict>(`/api/admin/collections/${encodeURIComponent(collectionId)}/rules/simulate`, input, { signal });
}

// ---- API Explorer: "Coba" ----

export interface TryResponse {
  status: number;
  body: unknown;
  durationMs: number;
}

/** Jalankan satu request GET sungguhan; `anon` tanpa token, selain itu dengan sesi superuser admin. Galat tetap dikembalikan sebagai respons. */
export async function tryRequest(path: string, anon: boolean): Promise<TryResponse> {
  const t0 = performance.now();
  try {
    const body = await api.get<unknown>(path, { auth: !anon });
    return { status: body === undefined ? 204 : 200, body: body ?? null, durationMs: Math.round(performance.now() - t0) };
  } catch (e) {
    const ms = Math.round(performance.now() - t0);
    if (e instanceof ApiError) return { status: e.status, body: { code: e.code, message: e.message, data: e.data }, durationMs: ms };
    return { status: 0, body: { message: "Request gagal." }, durationMs: ms };
  }
}

/** Record contoh (id + label) untuk memilih {id} atau record uji: GET /api/collections/{c}/records?perPage=…, dengan sesi admin. */
export async function listSampleRecords(collection: string, perPage = 30, signal?: AbortSignal): Promise<CollectionRecord[]> {
  const r = await api.get<{ items: CollectionRecord[] }>(`/api/collections/${encodeURIComponent(collection)}/records`, { query: { page: 1, perPage }, signal });
  return r.items;
}
