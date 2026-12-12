import { api, ApiError, SUPERUSERS } from "@/lib/http";
import { clearSession, getSession, readPersisted, setSession, type AuthResponse, type LogoutReason, type StoredSession } from "@/lib/sessionStore";

// Alur masuk admin: setup pertama, login superuser, OAuth2, sesi sendiri, logout.
// Semuanya memakai API nyata (lihat internal/api/auth.go, oauth.go, sessions.go).

/** Sesi admin yang sedang aktif (access token hanya di memori; lihat sessionStore). */
export type AdminSession = StoredSession;

export interface AuthError {
  /** 0 = request tidak sampai ke server (jaringan). */
  status: number;
  message: string;
  /** Penjelasan tambahan di bawah pesan utama. */
  detail?: string;
  /** Untuk 429: detik sampai boleh mencoba lagi (header Retry-After). */
  retryAfter?: number;
  /** Error per field untuk validasi (400). */
  fields?: Partial<Record<"email" | "password" | "confirm" | "setupToken", string>>;
  /** Kode mesin dari server (`data.code`), mis. setup_token_required, setup_done. */
  code?: string;
  /** Sisa percobaan login sebelum dibatasi (`data.remainingAttempts`). */
  remainingAttempts?: number;
}

export type AuthResult = { ok: true; session: AdminSession } | { ok: false; error: AuthError };

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export function validateLogin(email: string, password: string): AuthError["fields"] | null {
  const fields: NonNullable<AuthError["fields"]> = {};
  if (!email.trim()) fields.email = "Email wajib diisi.";
  else if (!EMAIL_RE.test(email.trim())) fields.email = "Format email tidak valid.";
  if (!password) fields.password = "Password wajib diisi.";
  return Object.keys(fields).length ? fields : null;
}

/** ApiError → AuthError yang dipakai form login/setup. */
export function toAuthError(e: unknown): AuthError {
  if (!(e instanceof ApiError)) return { status: 0, message: "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi." };
  const fe = e.fieldErrors;
  const fields = Object.keys(fe).length ? (fe as AuthError["fields"]) : undefined;
  const code = typeof e.data.code === "string" ? e.data.code : undefined;
  const remaining = typeof e.data.remainingAttempts === "number" ? e.data.remainingAttempts : undefined;
  if (e.status === 0) return { status: 0, message: e.message };
  if (e.status >= 500) {
    return { status: e.status, message: "Server sedang bermasalah.", detail: "Bukan salah email atau passwordmu. Coba lagi sebentar; jika berulang, periksa log server." };
  }
  return { status: e.status, message: e.message, fields, code, retryAfter: e.retryAfter, remainingAttempts: remaining };
}

async function authCall(fn: () => Promise<AuthResponse>): Promise<AuthResult> {
  try {
    const res = await fn();
    if (res.collection !== SUPERUSERS) {
      return { ok: false, error: { status: 403, message: "Akun ini bukan superuser.", detail: "Area admin hanya untuk superuser." } };
    }
    return { ok: true, session: setSession(res) };
  } catch (e) {
    return { ok: false, error: toAuthError(e) };
  }
}

/**
 * Login superuser lewat endpoint nyata. Pesan gagal dari server sengaja sama untuk email tidak
 * terdaftar dan password salah. 429 membawa `retryAfter` (header Retry-After).
 */
export async function authWithPassword(email: string, password: string): Promise<AuthResult> {
  const fields = validateLogin(email, password);
  if (fields) return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields } };
  return authCall(() => api.post<AuthResponse>(`/api/collections/${SUPERUSERS}/auth-with-password`, { identity: email.trim(), password }, { auth: false }));
}

// ---- Setup superuser pertama ----

export const MIN_PASSWORD = 10;

export interface SetupStatus {
  needsSetup: boolean;
  /** Server memakai KANCIL_SETUP_TOKEN: form wajib mengirim token setup. */
  setupTokenRequired: boolean;
}

/** GET /api/admin/setup: true bila belum ada superuser (halaman setup aktif). Terbuka tanpa sesi. */
export async function fetchSetupStatus(signal?: AbortSignal): Promise<SetupStatus> {
  const r = await api.get<{ needsSetup: boolean; setupTokenRequired?: boolean }>("/api/admin/setup", { auth: false, signal });
  return { needsSetup: r.needsSetup, setupTokenRequired: !!r.setupTokenRequired };
}

export interface PasswordCheck {
  score: 0 | 1 | 2 | 3 | 4;
  label: string;
  issues: string[];
}

/** Penilaian kekuatan sederhana (server tetap memvalidasi kebijakan lengkap: panjang, email, daftar umum). */
export function checkPassword(pw: string, email = ""): PasswordCheck {
  const issues: string[] = [];
  if (pw.length < MIN_PASSWORD) issues.push(`Minimal ${MIN_PASSWORD} karakter.`);
  const local = email.split("@")[0]?.toLowerCase();
  if (local && local.length >= 3 && pw.toLowerCase().includes(local)) issues.push("Jangan memakai bagian dari email.");
  if (/^(.)\1+$/.test(pw)) issues.push("Jangan satu karakter berulang.");
  const variety = [/[a-z]/, /[A-Z]/, /\d/, /[^A-Za-z0-9]/].filter((re) => re.test(pw)).length;
  let score = (Math.min(2, Math.floor(pw.length / 8)) + Math.max(0, variety - 1)) as number;
  if (issues.length) score = Math.min(score, 1);
  score = Math.max(0, Math.min(4, score));
  const label = ["Sangat lemah", "Lemah", "Cukup", "Kuat", "Sangat kuat"][score];
  return { score: score as PasswordCheck["score"], label, issues };
}

/** Header token setup (KANCIL_SETUP_TOKEN); nilainya tidak pernah disimpan atau dicetak. */
export const SETUP_TOKEN_HEADER = "X-Kancil-Setup-Token";

/**
 * POST /api/admin/setup: membuat superuser pertama lalu langsung login. 403 `setup_done` bila
 * superuser sudah ada; 403 `setup_token_required`/`setup_token_invalid` bila token setup kurang/salah.
 */
export async function createFirstSuperuser(email: string, password: string, confirm: string, setupToken = ""): Promise<AuthResult> {
  const headers: Record<string, string> = {};
  if (setupToken.trim()) headers[SETUP_TOKEN_HEADER] = setupToken.trim();
  return authCall(() => api.post<AuthResponse>("/api/admin/setup", { email: email.trim(), password, confirm }, { auth: false, headers }));
}

// ---- OAuth2 ----

export interface AuthMethods {
  password: boolean;
  oauth2: { name: string; label: string; configured: boolean }[];
  emailEnabled: boolean;
}

/** GET /api/collections/_superusers/auth-methods: provider OAuth2 yang aktif + status email. */
export function fetchAuthMethods(signal?: AbortSignal): Promise<AuthMethods> {
  return api.get<AuthMethods>(`/api/collections/${SUPERUSERS}/auth-methods`, { auth: false, signal });
}

/** URL awal alur OAuth2: browser diarahkan ke server, lalu kembali ke /_/?oauth_code=… atau ?error=…. */
export function oauthStartUrl(provider: string, base = "/_/"): string {
  return `/api/collections/${SUPERUSERS}/auth-with-oauth2/${encodeURIComponent(provider)}?redirect=${encodeURIComponent(base)}`;
}

export interface OAuthError {
  code: string;
  message: string;
}

const OAUTH_ERRORS: Record<string, string> = {
  access_denied: "Login dibatalkan di halaman provider.",
  state_mismatch: "Sesi login kedaluwarsa atau tidak cocok (state). Silakan ulangi dari halaman ini.",
  not_configured: "Provider ini belum dikonfigurasi. Isi client ID & secret di Settings.",
  not_linked: "Akun provider ini bukan superuser. Masuk dengan email & password, atau minta superuser lain menambahkan email ini.",
  email_unverified: "Email akun provider belum diverifikasi di provider. Verifikasi dulu di sana, lalu coba lagi.",
  signup_closed: "Pendaftaran akun baru ditutup.",
  provider_error: "Provider tidak bisa memproses login. Coba lagi sebentar; jika berulang, periksa log server.",
};

/** Pesan untuk error yang datang lewat URL callback (?error=…). */
export function oauthCallbackError(code: string | null, provider?: string | null): OAuthError | null {
  if (!code) return null;
  const msg = OAUTH_ERRORS[code] ?? "Login dengan provider gagal.";
  return { code, message: provider ? `${msg} (${provider})` : msg };
}

/** Baca & bersihkan ?oauth_code / ?error dari URL setelah kembali dari provider. */
export function takeOAuthCallback(loc: Location = window.location, hist: History = window.history): { code?: string; error?: OAuthError } {
  const q = new URLSearchParams(loc.search);
  const code = q.get("oauth_code");
  const err = q.get("error");
  if (!code && !err) return {};
  const out = { code: code ?? undefined, error: oauthCallbackError(err, q.get("provider")) ?? undefined };
  for (const k of ["oauth_code", "error", "provider"]) q.delete(k);
  const rest = q.toString();
  hist.replaceState(null, "", `${loc.pathname}${rest ? `?${rest}` : ""}${loc.hash}`);
  return out;
}

/** POST …/auth-with-oauth2-code: tukar kode sekali pakai dengan sesi. */
export function exchangeOAuthCode(code: string): Promise<AuthResult> {
  return authCall(() => api.post<AuthResponse>(`/api/collections/${SUPERUSERS}/auth-with-oauth2-code`, { code }, { auth: false }));
}

// ---- Sesi sendiri ----

export interface OwnSession {
  id: string;
  userAgent: string;
  ip: string;
  createdAt: string;
  lastActiveAt: string;
  expiresAt: string;
  current: boolean;
}

export async function listOwnSessions(signal?: AbortSignal): Promise<OwnSession[]> {
  const r = await api.get<{ items: OwnSession[] }>(`/api/collections/${SUPERUSERS}/sessions`, { signal });
  return r.items;
}

/** Cabut satu sesi milik sendiri. */
export function revokeOwnSession(id: string): Promise<void> {
  return api.del(`/api/collections/${SUPERUSERS}/sessions/${encodeURIComponent(id)}`);
}

/** Cabut semua sesi lain ("keluarkan perangkat lain"); mengembalikan jumlah yang dicabut. */
export async function revokeOtherSessions(): Promise<number> {
  const r = await api.del<{ revoked: number }>(`/api/collections/${SUPERUSERS}/sessions`);
  return r.revoked;
}

/** POST auth-logout: cabut sesi ini di server, lalu bersihkan sesi lokal. Galat jaringan tidak menahan keluar. */
export async function logout(): Promise<void> {
  const refreshToken = getSession()?.refreshToken ?? readPersisted()?.refreshToken;
  try {
    await api.post(`/api/collections/${SUPERUSERS}/auth-logout`, refreshToken ? { refreshToken } : undefined);
  } catch {
    // Server tak terjangkau / token sudah mati: tetap keluar di sisi klien.
  }
  clearSession("logout");
}

// ---- Status sesi ----

/** Perpanjang access token sekian ms sebelum kedaluwarsa. */
export const REFRESH_AHEAD_MS = 60 * 1000;

export const SESSION_END_MESSAGE: Record<LogoutReason, string> = {
  revoked: "Sesi kamu dicabut dari perangkat lain. Masuk lagi untuk melanjutkan; halaman yang tadi dibuka akan tampil kembali.",
  expired: "Sesi kamu sudah berakhir. Masuk lagi untuk melanjutkan; halaman yang tadi dibuka akan tampil kembali.",
  logout: "Kamu sudah keluar.",
  other_tab: "Kamu keluar dari tab lain. Masuk lagi untuk melanjutkan; halaman yang tadi dibuka akan tampil kembali.",
  forbidden: "Akun ini bukan superuser, jadi tidak bisa membuka admin UI.",
};

// ---- Cek peran area admin ----

/** Semua route admin UI dan /api/admin/* hanya untuk token dari collection _superusers. */
export function isSuperuser(s: AdminSession | null): boolean {
  return s?.collection === SUPERUSERS;
}
