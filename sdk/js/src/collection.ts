import type { AuthState } from "./authStore.js";
import type { KancilBase } from "./client.js";
import { KancilError } from "./errors.js";
import type { RealtimeEvent, SubscribeOptions, Unsubscribe } from "./realtime.js";

/** Respons `auth-methods` (internal/api/oauth.go). Client ID/secret tidak pernah dikirim server. */
export interface AuthMethods {
  password: boolean;
  oauth2: { name: string; label: string; configured: boolean }[];
  /** Email verifikasi/reset bisa dikirim (SMTP sudah diatur). */
  emailEnabled: boolean;
  /** Hanya untuk collection auth (bukan `_superusers`): pengunjung anonim boleh mendaftar. */
  signupOpen?: boolean;
}

export interface OAuth2Options {
  /** Path di server ini tempat provider mengembalikan pengguna (`?oauth_code=…` atau `?error=…`). Server menolak URL penuh. */
  redirect?: string;
}

export interface OAuth2PopupOptions extends OAuth2Options {
  /** Batas tunggu popup (ms), bawaan 5 menit. */
  timeout?: number;
  /** Fitur `window.open`, bawaan jendela 500×650. */
  features?: string;
}

/** Kolom sistem pada setiap record; `expand` terisi bila diminta lewat opsi `expand`. */
export interface BaseRecord {
  id: string;
  created_at?: string;
  updated_at?: string;
  expand?: Record<string, unknown>;
}

/** Record bertipe: field koleksimu (`T`) + kolom sistem. */
export type RecordOf<T> = T & BaseRecord;

/**
 * Isi update record collection auth yang menyentuh kredensial (`password` atau `email`).
 * Pemanggil non-superuser WAJIB mengirim `oldPassword` (password akun saat ini); tanpa itu atau bila
 * salah server menjawab 400 dengan `fieldErrors.oldPassword`, dan percobaan salah dibatasi laju (429).
 * Superuser tidak butuh `oldPassword`. Mengirim email yang sama (beda huruf besar-kecil saja) juga tidak.
 * `oldPassword` tidak pernah disimpan atau dikembalikan.
 */
export interface AuthCredentialUpdate {
  /** Password akun saat ini; bukti kepemilikan untuk mengganti `password` atau `email`. */
  oldPassword?: string;
  /** Password baru. */
  password?: string;
  passwordConfirm?: string;
  /** Email baru; email yang berubah juga menurunkan `verified` ke false. */
  email?: string;
}

/** Respons list server: `{ page, perPage, totalItems, totalPages, items }`; `skipTotal` membuat total bernilai -1. */
export interface ListResult<R> {
  page: number;
  perPage: number;
  totalItems: number;
  totalPages: number;
  items: R[];
}

type Csv = string | readonly string[];

export interface RecordOptions {
  /** Relasi yang diperluas, mis. `"author,comments.user"` atau `["author", "comments.user"]`. */
  expand?: Csv;
  /** Batasi field yang dikembalikan. */
  fields?: Csv;
  signal?: AbortSignal;
}

export interface ListOptions extends RecordOptions {
  /** Ekspresi filter. Nilai dari pengguna harus lewat `pb.filter("a = {:x}", { x })`, jangan digabung manual. */
  filter?: string;
  /** Mis. `"-created_at,title"`; `"@random"` mengacak. */
  sort?: string;
  /** true: lewati hitung total (lebih cepat untuk tabel besar); `totalItems`/`totalPages` = -1. */
  skipTotal?: boolean;
}

export interface FullListOptions extends ListOptions {
  /** Ukuran halaman saat mengambil semua (bawaan 200, maksimum server 500). */
  batch?: number;
}

const MAX_PER_PAGE = 500;
const csv = (v: Csv | undefined): string | undefined => (v === undefined ? undefined : typeof v === "string" ? v : v.join(","));

const OAUTH_PARAMS = ["oauth_code", "error", "provider"];

type Win = {
  location: { origin: string; pathname: string; search: string; href: string; assign(u: string): void };
  history?: { replaceState(s: unknown, t: string, u: string): void };
  open?(url: string, name?: string, features?: string): PopupWin | null;
};
type PopupWin = { closed: boolean; close(): void; location: { search: string } };

function win(): Win | undefined {
  return (globalThis as { window?: Win }).window;
}

/** Layanan satu collection: CRUD record dan auth. `T` = bentuk field collection (kolom sistem ditambahkan otomatis). */
export class RecordService<T = Record<string, unknown>> {
  constructor(
    protected readonly client: KancilBase,
    readonly name: string,
  ) {}

  protected get base(): string {
    return `/api/collections/${encodeURIComponent(this.name)}`;
  }

  // ---- records --------------------------------------------------------------------------------

  /** Satu halaman record (`page` mulai 1, `perPage` 1–500, bawaan server 30). Selalu 200; record yang tak lolos rule list tersaring diam-diam. */
  getList(page = 1, perPage = 30, o: ListOptions = {}): Promise<ListResult<RecordOf<T>>> {
    return this.client.send(`${this.base}/records`, {
      query: { page, perPage, filter: o.filter, sort: o.sort, expand: csv(o.expand), fields: csv(o.fields), skipTotal: o.skipTotal },
      signal: o.signal,
    });
  }

  /**
   * Semua record yang cocok, halaman demi halaman (`batch` per permintaan, tanpa hitung total).
   * Hati-hati pada collection besar; gunakan `filter` atau `getList`.
   */
  async getFullList(o: FullListOptions = {}): Promise<RecordOf<T>[]> {
    const batch = Math.min(Math.max(Math.floor(o.batch ?? 200), 1), MAX_PER_PAGE);
    const all: RecordOf<T>[] = [];
    for (let page = 1; ; page++) {
      const res = await this.getList(page, batch, { ...o, skipTotal: true });
      all.push(...res.items);
      if (res.items.length < batch) return all;
    }
  }

  /** Record pertama yang cocok dengan `filter`; tidak ada → `KancilError` 404. */
  async getFirstListItem(filter: string, o: Omit<ListOptions, "filter" | "skipTotal"> = {}): Promise<RecordOf<T>> {
    const res = await this.getList(1, 1, { ...o, filter, skipTotal: true });
    const first = res.items[0];
    if (!first) throw new KancilError({ status: 404, message: "Record tidak ditemukan.", data: { filter } });
    return first;
  }

  /** Satu record; 404 bila tidak ada atau tidak lolos rule view. */
  getOne(id: string, o: RecordOptions = {}): Promise<RecordOf<T>> {
    return this.client.send(this.recordPath(id), { query: { expand: csv(o.expand), fields: csv(o.fields) }, signal: o.signal });
  }

  /** Buat record. `body` objek (JSON) atau `FormData` (untuk berkas; lihat modul berkas). Mengembalikan record yang dibuat. */
  create(body: Partial<T> | Record<string, unknown> | FormData, o: RecordOptions = {}): Promise<RecordOf<T>> {
    return this.client.send(`${this.base}/records`, { method: "POST", body, query: { expand: csv(o.expand), fields: csv(o.fields) }, signal: o.signal });
  }

  /**
   * Ubah sebagian field (PATCH). Mengembalikan record terbaru.
   *
   * Collection auth: mengganti `password` atau `email` oleh pengguna biasa wajib menyertakan
   * `oldPassword` (lihat {@link AuthCredentialUpdate}); salah/tidak ada → KancilError 400 dengan
   * `fieldErrors.oldPassword`, terlalu banyak percobaan salah → 429. Mengganti password mencabut sesi
   * lain akun itu; sesi yang dipakai tetap berlaku.
   */
  update(id: string, body: Partial<T> | AuthCredentialUpdate | Record<string, unknown> | FormData, o: RecordOptions = {}): Promise<RecordOf<T>> {
    return this.client.send(this.recordPath(id), { method: "PATCH", body, query: { expand: csv(o.expand), fields: csv(o.fields) }, signal: o.signal });
  }

  /** Hapus record (204). Record yang masih dirujuk record lain → 409. */
  async delete(id: string, o: { signal?: AbortSignal } = {}): Promise<void> {
    await this.client.send(this.recordPath(id), { method: "DELETE", signal: o.signal });
  }

  // ---- realtime -------------------------------------------------------------------------------

  /**
   * Langganan perubahan collection ini: `subscribe("*", cb)` untuk semua record, atau `subscribe(id, cb)` untuk satu record.
   * Mengembalikan fungsi berhenti. Lihat `pb.realtime` untuk status dan opsi (`onError`, `onReset`).
   */
  subscribe(topic: string, cb: (e: RealtimeEvent<T>) => void, o?: SubscribeOptions): Unsubscribe {
    return this.client.realtime.subscribe<T>(topic === "*" ? this.name : `${this.name}/${topic}`, cb, o);
  }

  private recordPath(id: string): string {
    return `${this.base}/records/${encodeURIComponent(id)}`;
  }

  // ---- auth -----------------------------------------------------------------------------------

  /** Login email/password; sesi disimpan ke `authStore`. `identity` = email. */
  async authWithPassword(identity: string, password: string, o: { signal?: AbortSignal } = {}): Promise<AuthState> {
    return this.save(await this.client.send<AuthState>(`${this.base}/auth-with-password`, { method: "POST", body: { identity, password }, auth: false, signal: o.signal }));
  }

  /**
   * Perbarui sesi dengan refresh token (rotasi). Panggilan bersamaan berbagi satu permintaan.
   * Tanpa sesi melempar `KancilError` 401; sesi yang ditolak server dihapus dari `authStore`.
   */
  authRefresh(): Promise<AuthState> {
    return this.client.refresh();
  }

  /**
   * Keluar: cabut sesi di server (`all: true` = semua perangkat) lalu hapus dari `authStore`. Sesi lokal selalu dihapus;
   * 401 (sudah dicabut/kedaluwarsa) diabaikan, galat lain dilempar setelah sesi lokal dihapus.
   */
  async logout(o: { all?: boolean } = {}): Promise<void> {
    const st = this.client.authStore.get();
    if (!st) return;
    try {
      // Tanpa auto-refresh: server menerima access token kedaluwarsa, dan refreshToken di body jadi cadangan.
      await this.client.send(`/api/collections/${encodeURIComponent(st.collection)}/auth-logout`, {
        method: "POST", body: { refreshToken: st.refreshToken, all: o.all === true }, auth: false, headers: { Authorization: `Bearer ${st.token}` },
      });
    } catch (e) {
      if (!(e instanceof KancilError && e.status === 401)) throw e;
    } finally {
      this.client.authStore.set(null);
    }
  }

  /** Cara login yang tersedia untuk collection ini (password, provider OAuth2, email, pendaftaran). */
  listAuthMethods(): Promise<AuthMethods> {
    return this.client.send<AuthMethods>(`${this.base}/auth-methods`, { auth: false });
  }

  // ---- OAuth2 ---------------------------------------------------------------------------------

  /**
   * URL awal alur OAuth2 untuk `provider`. Server mengalihkan ke provider, lalu kembali ke `redirect` (path di server ini)
   * dengan `?oauth_code=…&provider=…`, atau `?error=<kode>`. Tukar kode dengan `completeOAuth2()` / `authWithOAuth2Code()`.
   * `redirect` bawaan: halaman saat ini (hanya bila satu origin dengan server), selain itu `/`.
   */
  oauth2Url(provider: string, o: OAuth2Options = {}): string {
    let redirect = o.redirect;
    if (redirect === undefined) {
      const w = win();
      const sameOrigin = !!w && (this.client.baseUrl === "" || this.client.baseUrl === w.location.origin);
      redirect = sameOrigin ? w.location.pathname + w.location.search : "/";
    }
    return this.client.url(`${this.base}/auth-with-oauth2/${encodeURIComponent(provider)}`, { redirect });
  }

  /** Mulai OAuth2 dengan mengalihkan peramban (alur utama). Setelah kembali, panggil `completeOAuth2()`. */
  authWithOAuth2(provider: string, o: OAuth2Options = {}): void {
    const w = win();
    if (!w) throw new KancilError({ status: 0, message: "authWithOAuth2 butuh peramban; di Node pakai oauth2Url() dan authWithOAuth2Code()." });
    w.location.assign(this.oauth2Url(provider, o));
  }

  /**
   * OAuth2 lewat popup: mengembalikan sesi setelah pengguna selesai. Popup harus bisa dibaca skrip ini, jadi `redirect`
   * wajib mendarat di origin yang sama dengan halaman (server dan aplikasi satu origin, mis. lewat reverse proxy).
   * Panggil langsung dari event klik supaya tidak diblokir peramban.
   */
  authWithOAuth2Popup(provider: string, o: OAuth2PopupOptions = {}): Promise<AuthState> {
    const w = win();
    const popup = w?.open?.(this.oauth2Url(provider, o), "kancilbase-oauth", o.features ?? "width=500,height=650");
    if (!w || !popup) return Promise.reject(new KancilError({ status: 0, message: "Popup tidak bisa dibuka (diblokir peramban?)." }));
    const deadline = Date.now() + (o.timeout ?? 300_000);
    return new Promise<AuthState>((resolve, reject) => {
      const timer = setInterval(() => {
        let search = "";
        try {
          search = popup.location.search; // lintas-origin melempar SecurityError: tunggu sampai kembali ke origin kita
        } catch {
          // belum kembali
        }
        const q = new URLSearchParams(search);
        const done = q.has("oauth_code") || q.has("error");
        if (!done && !popup.closed && Date.now() < deadline) return;
        clearInterval(timer);
        if (!popup.closed) popup.close();
        if (!done) return reject(new KancilError({ status: 0, message: popup.closed ? "Login OAuth2 dibatalkan." : "Login OAuth2 melewati batas waktu.", data: { aborted: true } }));
        this.finishOAuth2(q).then((s) => resolve(s!), reject);
      }, 250);
    });
  }

  /** Tukar `oauth_code` sekali pakai (±60 detik) dengan sesi; sesi disimpan ke `authStore`. */
  async authWithOAuth2Code(code: string): Promise<AuthState> {
    return this.save(await this.client.send<AuthState>(`${this.base}/auth-with-oauth2-code`, { method: "POST", body: { code }, auth: false }));
  }

  /**
   * Selesaikan OAuth2 setelah peramban kembali ke aplikasi: baca `?oauth_code`/`?error` dari `search`
   * (bawaan `location.search`), tukar jadi sesi, dan bersihkan parameter dari URL.
   * Mengembalikan `null` bila URL tidak membawa hasil OAuth2; `?error=…` melempar `KancilError` (400, `reason` = kode galat server).
   */
  async completeOAuth2(search?: string): Promise<AuthState | null> {
    const w = win();
    const q = new URLSearchParams(search ?? w?.location.search ?? "");
    if (search === undefined && w?.history && (q.has("oauth_code") || q.has("error"))) {
      const clean = new URLSearchParams(q);
      OAUTH_PARAMS.forEach((k) => clean.delete(k));
      const qs = clean.toString();
      w.history.replaceState(null, "", w.location.pathname + (qs ? `?${qs}` : ""));
    }
    return this.finishOAuth2(q);
  }

  private async finishOAuth2(q: URLSearchParams): Promise<AuthState | null> {
    const err = q.get("error");
    if (err) {
      throw new KancilError({ status: 400, message: `Login OAuth2 gagal (${err}).`, data: { code: err, provider: q.get("provider") ?? undefined } });
    }
    const code = q.get("oauth_code");
    return code ? this.authWithOAuth2Code(code) : null;
  }

  // ---- verifikasi email & reset password -------------------------------------------------------

  /** Kirim ulang email verifikasi (selalu 204 untuk alamat valid; ada/tidaknya akun tidak dibocorkan). */
  async requestVerification(email: string): Promise<void> {
    await this.client.send(`${this.base}/request-verification`, { method: "POST", body: { email }, auth: false });
  }

  /** Konfirmasi token dari email verifikasi. */
  confirmVerification(token: string): Promise<{ email: string; verified: boolean }> {
    return this.client.send(`${this.base}/confirm-verification`, { method: "POST", body: { token }, auth: false });
  }

  /** Kirim email reset password (selalu 204 untuk alamat valid). Juga untuk `_superusers`. */
  async requestPasswordReset(email: string): Promise<void> {
    await this.client.send(`${this.base}/request-password-reset`, { method: "POST", body: { email }, auth: false });
  }

  /** Setel password baru dengan token dari email. Semua sesi akun itu dicabut server. */
  confirmPasswordReset(token: string, password: string, passwordConfirm: string): Promise<{ email: string }> {
    return this.client.send(`${this.base}/confirm-password-reset`, { method: "POST", body: { token, password, passwordConfirm }, auth: false });
  }

  private save(state: AuthState): AuthState {
    this.client.authStore.set(state);
    return state;
  }
}
