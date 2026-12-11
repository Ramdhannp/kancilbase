import { clearSession, getAccessToken, readPersisted, setSession, type AuthResponse, type LogoutReason } from "@/lib/sessionStore";

// Klien HTTP admin UI: same-origin, header Authorization dari penyimpanan sesi, error baku
// `{code, message, data}` menjadi ApiError, dan refresh berotasi otomatis (sekali) saat 401.

export const SUPERUSERS = "_superusers";

/** Error baku server: `{ code, message, data }` (PRD 2.3). status 0 = tidak sampai ke server. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: number;
  readonly data: Record<string, unknown>;
  /** Detik tunggu dari header Retry-After / data.retryAfter (429). */
  readonly retryAfter?: number;

  constructor(status: number, message: string, data: Record<string, unknown> = {}, retryAfter?: number, code = status) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.data = data;
    this.retryAfter = retryAfter;
  }

  /** Pesan galat per field (`data.<field>.message`) untuk validasi 400. */
  get fieldErrors(): Record<string, string> {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(this.data)) {
      if (v && typeof v === "object" && typeof (v as { message?: unknown }).message === "string") out[k] = (v as { message: string }).message;
    }
    return out;
  }

  get isNetwork(): boolean {
    return this.status === 0;
  }
}

export function isApiError(e: unknown): e is ApiError {
  return e instanceof ApiError;
}

export type Query = Record<string, string | number | boolean | null | undefined | (string | number)[]>;

export interface RequestOptions {
  query?: Query;
  /** Objek → JSON; FormData dikirim apa adanya; string dikirim sebagai teks. */
  body?: unknown;
  signal?: AbortSignal;
  headers?: Record<string, string>;
  /** false: jangan kirim Authorization dan jangan coba refresh (login, setup, endpoint publik). */
  auth?: boolean;
}

export function buildUrl(path: string, query?: Query): string {
  if (!query) return path;
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (v === undefined || v === null || v === "") continue;
    if (Array.isArray(v)) v.forEach((x) => p.append(k, String(x)));
    else p.set(k, String(v));
  }
  const qs = p.toString();
  return qs ? `${path}${path.includes("?") ? "&" : "?"}${qs}` : path;
}

function parseRetryAfter(res: Response, data: Record<string, unknown>): number | undefined {
  const h = Number(res.headers.get("Retry-After"));
  if (Number.isFinite(h) && h > 0) return h;
  const d = Number(data.retryAfter);
  return Number.isFinite(d) && d > 0 ? d : undefined;
}

/** Ubah respons non-2xx jadi ApiError; badan non-JSON (proxy, 502) dapat pesan generik. */
export async function toApiError(res: Response): Promise<ApiError> {
  let body: unknown = null;
  try {
    body = await res.json();
  } catch {
    // bukan JSON
  }
  const b = (body && typeof body === "object" ? body : {}) as { code?: unknown; message?: unknown; data?: unknown };
  const data = b.data && typeof b.data === "object" ? (b.data as Record<string, unknown>) : {};
  const message = typeof b.message === "string" && b.message ? b.message : `Permintaan gagal (${res.status}).`;
  const code = typeof b.code === "number" ? b.code : res.status;
  return new ApiError(res.status, message, data, parseRetryAfter(res, data), code);
}

async function send(method: string, path: string, o: RequestOptions, token: string | null): Promise<Response> {
  const headers: Record<string, string> = { Accept: "application/json", ...o.headers };
  let body: BodyInit | undefined;
  if (o.body instanceof FormData || typeof o.body === "string") body = o.body;
  else if (o.body !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(o.body);
  }
  if (token) headers.Authorization = `Bearer ${token}`;
  try {
    return await fetch(buildUrl(path, o.query), { method, headers, body, signal: o.signal, credentials: "same-origin" });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError(0, "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi.");
  }
}

// ---- refresh berotasi -------------------------------------------------------------------------

let inflight: Promise<string | null> | null = null;

/** Jalankan fn dengan kunci lintas tab (Web Locks) bila ada, supaya rotasi tidak saling menimpa. */
async function withTabLock<T>(fn: () => Promise<T>): Promise<T> {
  const locks = (globalThis.navigator as Navigator | undefined)?.locks;
  if (locks?.request) return locks.request("kb-admin-refresh", fn) as Promise<T>;
  return fn();
}

async function doRefresh(): Promise<string | null> {
  return withTabLock(async () => {
    // Baca ulang di dalam kunci: tab lain mungkin sudah merotasi token ini.
    const persisted = readPersisted();
    if (!persisted) {
      clearSession("expired");
      return null;
    }
    // Galat jaringan sengaja dilempar tanpa logout: sesi masih mungkin valid.
    const res = await send("POST", `/api/collections/${SUPERUSERS}/auth-refresh`, { body: { refreshToken: persisted.refreshToken } }, null);
    if (res.ok) {
      const next = (await res.json()) as AuthResponse;
      setSession(next);
      return next.token;
    }
    const err = await toApiError(res);
    if (err.status === 401 || err.status === 400) {
      const reason: LogoutReason = err.data.reason === "expired" ? "expired" : "revoked";
      clearSession(reason);
      return null;
    }
    throw err; // 5xx/429 sementara: sesi dipertahankan
  });
}

/**
 * Tukar refresh token → access token baru. Panggilan bersamaan berbagi satu permintaan (antrean),
 * jadi tidak pernah ada dua refresh paralel dari tab ini. Mengembalikan null bila sesi berakhir
 * (event logout global sudah dipancarkan).
 */
export function refreshAccessToken(): Promise<string | null> {
  inflight ??= doRefresh().finally(() => {
    inflight = null;
  });
  return inflight;
}

/** Pulihkan sesi saat aplikasi dibuka: ada refresh token tersimpan → tukar jadi access token. */
export async function restoreSession(): Promise<boolean> {
  if (getAccessToken()) return true;
  if (!readPersisted()) return false;
  return (await refreshAccessToken()) !== null;
}

const forbiddenListeners = new Set<() => void>();

/** Dipanggil saat /api/admin/* menjawab 403 `not_superuser`. */
export function onNotSuperuser(fn: () => void): () => void {
  forbiddenListeners.add(fn);
  return () => forbiddenListeners.delete(fn);
}

// ---- request ----------------------------------------------------------------------------------

/**
 * Panggil API. Hasil 2xx di-parse sebagai JSON (204 → undefined); selain itu lempar ApiError.
 * 401 pada panggilan berotorisasi → refresh sekali lalu ulangi; refresh gagal → logout global.
 */
export async function request<T = unknown>(method: string, path: string, o: RequestOptions = {}): Promise<T> {
  const useAuth = o.auth !== false;
  let token = useAuth ? getAccessToken() : null;
  if (useAuth && !token && readPersisted()) token = await refreshAccessToken();

  let res = await send(method, path, o, token);
  if (res.status === 401 && useAuth && (token || readPersisted())) {
    const fresh = await refreshAccessToken();
    if (fresh) res = await send(method, path, o, fresh);
  }
  if (!res.ok) {
    const err = await toApiError(res);
    // Token sah tetapi bukan superuser (mis. akun `users`): beri tahu UI supaya menampilkan halaman 403.
    if (err.status === 403 && err.data.code === "not_superuser") for (const fn of forbiddenListeners) fn();
    throw err;
  }
  if (res.status === 204 || res.headers.get("Content-Length") === "0") return undefined as T;
  const ct = res.headers.get("Content-Type") ?? "";
  if (!ct.includes("json")) return (await res.text()) as T;
  return (await res.json()) as T;
}

export const api = {
  get: <T = unknown>(path: string, o?: RequestOptions) => request<T>("GET", path, o),
  post: <T = unknown>(path: string, body?: unknown, o?: RequestOptions) => request<T>("POST", path, { ...o, body }),
  patch: <T = unknown>(path: string, body?: unknown, o?: RequestOptions) => request<T>("PATCH", path, { ...o, body }),
  put: <T = unknown>(path: string, body?: unknown, o?: RequestOptions) => request<T>("PUT", path, { ...o, body }),
  del: <T = unknown>(path: string, o?: RequestOptions) => request<T>("DELETE", path, o),
};

/** Hanya untuk tes: lepaskan antrean refresh yang menggantung. */
export function resetHttpForTests() {
  inflight = null;
}
