import { MemoryAuthStore, type AuthStore } from "./authStore.js";
import { errorFromResponse, KancilError } from "./errors.js";

export type Fetch = (input: string, init?: RequestInit) => Promise<Response>;

export type QueryValue = string | number | boolean | null | undefined;
export type Query = Record<string, QueryValue | QueryValue[]>;

export interface KancilBaseOptions {
  /** Penyimpanan sesi. Bawaan: `MemoryAuthStore`. */
  authStore?: AuthStore;
  /** Implementasi fetch (Node 18+ dan peramban sudah punya `fetch` global). */
  fetch?: Fetch;
  /** Header yang ditambahkan ke setiap permintaan. */
  headers?: Record<string, string>;
  /** Batas waktu per permintaan (ms); 0 = tanpa batas. */
  timeout?: number;
}

export interface SendOptions {
  method?: string;
  query?: Query;
  /** Objek/array → JSON. `FormData`, `Blob`, `ArrayBuffer`, `URLSearchParams`, string, dan stream dikirim apa adanya. */
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  /** false: jangan kirim Authorization (login, endpoint publik). */
  auth?: boolean;
  /** true: kembalikan `Response` mentah (berkas, stream) alih-alih mem-parse badan. */
  raw?: boolean;
  /** Menimpa batas waktu bawaan klien (ms). */
  timeout?: number;
}

const PASSTHROUGH_BODY = [
  (b: unknown) => typeof b === "string",
  (b: unknown) => typeof FormData !== "undefined" && b instanceof FormData,
  (b: unknown) => typeof Blob !== "undefined" && b instanceof Blob,
  (b: unknown) => typeof URLSearchParams !== "undefined" && b instanceof URLSearchParams,
  (b: unknown) => b instanceof ArrayBuffer || ArrayBuffer.isView(b),
  (b: unknown) => typeof ReadableStream !== "undefined" && b instanceof ReadableStream,
];

export function buildQuery(query?: Query): string {
  if (!query) return "";
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    for (const x of Array.isArray(v) ? v : [v]) {
      if (x === undefined || x === null || x === "") continue;
      p.append(k, String(x));
    }
  }
  const qs = p.toString();
  return qs ? `?${qs}` : "";
}

/** Klien KancilBase: transport fetch, header auth, dan error baku. Modul (auth, records, realtime, berkas) bertumpu di sini. */
export class KancilBase {
  readonly baseUrl: string;
  readonly authStore: AuthStore;
  private readonly fetchImpl: Fetch;
  private readonly defaultHeaders: Record<string, string>;
  private readonly defaultTimeout: number;

  /**
   * @param baseUrl alamat server, mis. `https://api.contoh.id`. Kosong = relatif ke origin halaman (SPA yang disajikan server yang sama).
   */
  constructor(baseUrl = "", options: KancilBaseOptions = {}) {
    this.baseUrl = baseUrl.replace(/\/+$/, "");
    this.authStore = options.authStore ?? new MemoryAuthStore();
    // Dibungkus agar `fetch` global dibaca saat dipakai (tes, polyfill yang dipasang belakangan).
    this.fetchImpl = options.fetch ?? ((input, init) => globalThis.fetch(input, init));
    this.defaultHeaders = options.headers ?? {};
    this.defaultTimeout = options.timeout ?? 0;
  }

  /** URL lengkap untuk path API (mis. `/api/health`) dengan query opsional. */
  url(path: string, query?: Query): string {
    return this.baseUrl + path + buildQuery(query);
  }

  /** Access token saat ini ("" bila belum login). */
  get token(): string {
    return this.authStore.get()?.token ?? "";
  }

  /** Header Authorization untuk sesi saat ini (kosong bila belum login). */
  authHeaders(): Record<string, string> {
    const t = this.token;
    return t ? { Authorization: `Bearer ${t}` } : {};
  }

  /** Permintaan JSON. 2xx → badan ter-parse (204 → `undefined`); selain itu melempar `KancilError`. */
  async send<T = unknown>(path: string, o: SendOptions = {}): Promise<T> {
    const res = await this.sendRaw(path, o);
    if (o.raw) return res as T;
    if (res.status === 204 || res.headers.get("Content-Length") === "0") return undefined as T;
    if ((res.headers.get("Content-Type") ?? "").includes("json")) return (await res.json()) as T;
    return (await res.text()) as T;
  }

  /** Seperti `send` tetapi selalu mengembalikan `Response` (non-2xx tetap melempar `KancilError`). */
  async sendRaw(path: string, o: SendOptions = {}): Promise<Response> {
    const headers: Record<string, string> = { Accept: "application/json", ...this.defaultHeaders, ...o.headers };
    let body: BodyInit | undefined;
    if (o.body !== undefined) {
      if (PASSTHROUGH_BODY.some((is) => is(o.body))) body = o.body as BodyInit;
      else {
        body = JSON.stringify(o.body);
        headers["Content-Type"] = "application/json";
      }
    }
    if (o.auth !== false && !headers.Authorization) Object.assign(headers, this.authHeaders());

    const timeout = o.timeout ?? this.defaultTimeout;
    const ctl = new AbortController();
    let timedOut = false;
    const timer = timeout > 0 ? setTimeout(() => ((timedOut = true), ctl.abort()), timeout) : undefined;
    const onAbort = () => ctl.abort();
    if (o.signal) {
      if (o.signal.aborted) ctl.abort();
      else o.signal.addEventListener("abort", onAbort, { once: true });
    }

    const init: RequestInit & { duplex?: "half" } = { method: o.method ?? "GET", headers, body, signal: ctl.signal };
    if (typeof ReadableStream !== "undefined" && body instanceof ReadableStream) init.duplex = "half"; // wajib di Node/undici untuk badan stream
    try {
      const res = await this.fetchImpl(this.url(path, o.query), init);
      if (!res.ok) throw await errorFromResponse(res);
      return res;
    } catch (e) {
      if (e instanceof KancilError) throw e;
      if (timedOut) throw new KancilError({ status: 0, message: `Permintaan melewati batas waktu (${timeout} ms).`, data: { timeout: true }, cause: e });
      if (o.signal?.aborted) throw new KancilError({ status: 0, message: "Permintaan dibatalkan.", data: { aborted: true }, cause: e });
      throw new KancilError({ status: 0, message: "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi.", cause: e });
    } finally {
      if (timer) clearTimeout(timer);
      o.signal?.removeEventListener("abort", onAbort);
    }
  }
}
