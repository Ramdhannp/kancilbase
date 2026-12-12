import { MemoryAuthStore, type AuthState, type AuthStore } from "./authStore.js";
import { RecordService } from "./collection.js";
import { FileService } from "./files.js";
import { filter, type FilterParams } from "./filter.js";
import { RealtimeService, type RealtimeOptions } from "./realtime.js";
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
  /** Pengaturan realtime (transport SSE). */
  realtime?: RealtimeOptions;
  /** Refresh token lebih awal sekian detik sebelum access token kedaluwarsa (bawaan 30). */
  refreshSkew?: number;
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

/** Jalankan fn dengan kunci lintas tab (Web Locks) bila ada, supaya rotasi refresh token tidak saling menimpa. */
async function withTabLock<T>(fn: () => Promise<T>): Promise<T> {
  const locks = (globalThis as { navigator?: { locks?: { request<R>(name: string, cb: () => Promise<R>): Promise<R> } } }).navigator?.locks;
  return locks?.request ? locks.request("kancilbase-refresh", fn) : fn();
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
  private readonly refreshSkewMs: number;
  private refreshing: Promise<AuthState> | null = null;
  /** Langganan realtime (SSE). */
  readonly realtime: RealtimeService;
  /** Berkas: unggah, URL, hapus. */
  readonly files: FileService;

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
    this.refreshSkewMs = (options.refreshSkew ?? 30) * 1000;
    this.realtime = new RealtimeService(this, options.realtime);
    this.files = new FileService(this);
  }

  /** Sesi saat ini dengan access token yang masih berlaku (di-refresh dulu bila hampir kedaluwarsa); `null` bila belum login. */
  async freshAuth(): Promise<AuthState | null> {
    const state = this.authStore.get();
    if (!state || !this.expiresSoon(state)) return state;
    // Gagal sementara (mis. jaringan) tidak menghalangi: pakai token yang ada.
    return this.refresh(state.token).catch(() => this.authStore.get());
  }

  /** Layanan per collection: auth (dan record CRUD). */
  collection<T = Record<string, unknown>>(name: string): RecordService<T> {
    return new RecordService<T>(this, name);
  }

  /** Pembangun filter aman: `pb.filter("title ~ {:q} && owner = {:id}", { q, id })` meng-escape setiap nilai. */
  filter(expr: string, params?: FilterParams): string {
    return filter(expr, params);
  }

  /**
   * Tukar refresh token dengan sesi baru (rotasi). Panggilan bersamaan berbagi satu permintaan, dan antartab dikunci
   * (Web Locks) supaya refresh token berputar tidak dipakai dua kali.
   *
   * Sesi yang ditolak server (401/400: kedaluwarsa, dicabut, token dipakai ulang) dihapus dari `authStore`;
   * galat sementara (jaringan, 429, 5xx) mempertahankan sesi dan dilempar apa adanya.
   * @param staleToken access token yang gagal dipakai; bila tab lain sudah memperbaruinya, sesi baru itu dipakai tanpa refresh lagi.
   */
  refresh(staleToken?: string): Promise<AuthState> {
    this.refreshing ??= withTabLock(() => this.runRefresh(staleToken)).finally(() => {
      this.refreshing = null;
    });
    return this.refreshing;
  }

  private async runRefresh(staleToken?: string): Promise<AuthState> {
    const cur = this.authStore.get(); // dibaca ulang di dalam kunci: tab lain mungkin sudah merotasi
    if (!cur) throw new KancilError({ status: 401, message: "Belum login.", data: { reason: "no_session" } });
    if (staleToken && cur.token !== staleToken && !this.expiresSoon(cur)) return cur;
    try {
      const next = await this.send<AuthState>(`/api/collections/${encodeURIComponent(cur.collection)}/auth-refresh`, {
        method: "POST", body: { refreshToken: cur.refreshToken }, auth: false,
      });
      this.authStore.set(next);
      return next;
    } catch (e) {
      if (e instanceof KancilError && (e.status === 401 || e.status === 400)) this.authStore.set(null);
      throw e;
    }
  }

  private expiresSoon(s: AuthState): boolean {
    const exp = Date.parse(s.expiresAt);
    return Number.isFinite(exp) && exp - Date.now() <= this.refreshSkewMs;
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

  /**
   * Seperti `send` tetapi selalu mengembalikan `Response` (non-2xx tetap melempar `KancilError`).
   * Dengan auth: refresh lebih dulu bila access token hampir kedaluwarsa, dan bila server menjawab 401
   * refresh sekali lalu ulangi (kecuali badan berupa stream yang tak bisa diputar ulang).
   */
  async sendRaw(path: string, o: SendOptions = {}): Promise<Response> {
    const useAuth = o.auth !== false && !o.headers?.Authorization;
    const state = useAuth ? await this.freshAuth() : null;
    try {
      return await this.attempt(path, o, state?.token);
    } catch (e) {
      const replayable = !(typeof ReadableStream !== "undefined" && o.body instanceof ReadableStream);
      if (!(e instanceof KancilError) || e.status !== 401 || !state || !replayable) throw e;
      const fresh = await this.refresh(state.token).catch(() => null);
      if (!fresh) throw e;
      return this.attempt(path, o, fresh.token);
    }
  }

  private async attempt(path: string, o: SendOptions, token: string | undefined): Promise<Response> {
    const headers: Record<string, string> = { Accept: "application/json", ...this.defaultHeaders, ...o.headers };
    let body: BodyInit | undefined;
    if (o.body !== undefined) {
      if (PASSTHROUGH_BODY.some((is) => is(o.body))) body = o.body as BodyInit;
      else {
        body = JSON.stringify(o.body);
        headers["Content-Type"] = "application/json";
      }
    }
    if (token && !headers.Authorization) headers.Authorization = `Bearer ${token}`;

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
      if (ctl.signal.aborted) throw new DOMException("aborted", "AbortError"); // sudah dibatalkan sebelum sempat dikirim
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
