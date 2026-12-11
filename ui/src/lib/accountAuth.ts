import { api, ApiError } from "@/lib/http";
import { checkPassword } from "@/lib/auth";

// Alur akun lewat email (FR-20): lupa password, reset password, verifikasi email, pendaftaran.
// Memakai endpoint nyata di internal/api/account_mail.go dan records.go; collection berasal dari
// parameter URL (`#/auth/reset?token=…&collection=users`), bawaan `users`.

export type TokenType = "verification" | "password_reset";

/** Masa berlaku tautan di email (internal/auth: PasswordResetTTL 1 jam, VerificationTTL 24 jam). */
export const TOKEN_TTL_MS: Record<TokenType, number> = {
  password_reset: 60 * 60 * 1000,
  verification: 24 * 60 * 60 * 1000,
};

export const DEFAULT_COLLECTION = "users";
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

const path = (collection: string, action: string) => `/api/collections/${encodeURIComponent(collection)}/${action}`;

// ---- Kemampuan collection (auth-methods) ----

export interface AccountMethods {
  /** SMTP, pengirim, dan app.url sudah diisi: tautan verifikasi/reset bisa dikirim. */
  emailEnabled: boolean;
  /** Pengunjung anonim boleh mendaftar (rule create mengizinkan); hanya untuk collection auth. */
  signupOpen: boolean;
}

export async function fetchAccountMethods(collection: string, signal?: AbortSignal): Promise<AccountMethods> {
  const r = await api.get<{ emailEnabled?: boolean; signupOpen?: boolean }>(path(collection, "auth-methods"), { auth: false, signal });
  return { emailEnabled: !!r.emailEnabled, signupOpen: !!r.signupOpen };
}

// ---- Permintaan email ----

export interface MailError {
  status: number;
  code?: "smtp_not_configured";
  message: string;
  retryAfter?: number;
  field?: string;
}

export type MailRequestResult = { ok: true } | { ok: false; error: MailError };

function mailError(e: unknown): MailError {
  if (!(e instanceof ApiError)) return { status: 0, message: "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi." };
  if (e.status === 0) return { status: 0, message: e.message };
  const code = e.data.code === "smtp_not_configured" ? "smtp_not_configured" : undefined;
  const fe = e.fieldErrors;
  const field = fe.email ? "email" : undefined;
  return { status: e.status, code, message: fe.email ?? e.message, retryAfter: e.retryAfter, field };
}

async function requestMail(action: "request-password-reset" | "request-verification", collection: string, email: string): Promise<MailRequestResult> {
  const address = email.trim();
  if (!address) return { ok: false, error: { status: 400, message: "Email wajib diisi.", field: "email" } };
  if (!EMAIL_RE.test(address)) return { ok: false, error: { status: 400, message: "Format email tidak valid.", field: "email" } };
  try {
    // 204 untuk alamat yang valid, ada atau tidaknya akun: keberadaan akun tidak bisa ditebak.
    await api.post(path(collection, action), { email: address }, { auth: false });
    return { ok: true };
  } catch (e) {
    return { ok: false, error: mailError(e) };
  }
}

/** POST …/request-password-reset (juga untuk `_superusers`). */
export function requestPasswordReset(collection: string, email: string) {
  return requestMail("request-password-reset", collection, email);
}

/** POST …/request-verification: kirim ulang email verifikasi. */
export function requestVerification(collection: string, email: string) {
  return requestMail("request-verification", collection, email);
}

// ---- Pendaftaran ----

export const NAME_MIN = 2;
export const NAME_MAX = 80;

export type SignupField = "name" | "email" | "password" | "confirm";
export type SignupFields = Partial<Record<SignupField, string>>;

/** Validasi sisi klien (server memvalidasi ulang): dipakai saat blur dan saat kirim. */
export function validateSignup(v: { name: string; email: string; password: string; confirm: string }): SignupFields {
  const f: SignupFields = {};
  const name = v.name.trim();
  if (!name) f.name = "Nama wajib diisi.";
  else if (name.length < NAME_MIN) f.name = `Nama minimal ${NAME_MIN} karakter.`;
  else if (name.length > NAME_MAX) f.name = `Nama maksimal ${NAME_MAX} karakter.`;
  const email = v.email.trim();
  if (!email) f.email = "Email wajib diisi.";
  else if (!EMAIL_RE.test(email)) f.email = "Format email tidak valid.";
  const check = checkPassword(v.password, email);
  if (!v.password) f.password = "Password wajib diisi.";
  else if (check.issues.length) f.password = check.issues[0];
  if (!f.password && v.password !== v.confirm) f.confirm = "Konfirmasi password tidak sama.";
  return f;
}

export type SignupResult =
  | { ok: true; user: { id: string; name: string; email: string }; verification: "sent" | "unavailable" }
  | { ok: false; error: { status: number; code?: "signup_closed"; message: string; fields?: SignupFields; retryAfter?: number } };

/**
 * POST /api/collections/{collection}/records: pendaftaran = create record auth; rule create yang
 * menentukan. Email verifikasi dikirim server di latar belakang bila `emailEnabled`.
 */
export async function signUp(collection: string, v: { name: string; email: string; password: string; confirm: string }, emailEnabled: boolean): Promise<SignupResult> {
  const fields = validateSignup(v);
  if (Object.keys(fields).length) return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields } };
  try {
    const rec = await api.post<{ id: string; name?: string; email: string }>(
      path(collection, "records"),
      { name: v.name.trim(), email: v.email.trim(), password: v.password, passwordConfirm: v.confirm },
      { auth: false },
    );
    return { ok: true, user: { id: rec.id, name: rec.name ?? v.name.trim(), email: rec.email }, verification: emailEnabled ? "sent" : "unavailable" };
  } catch (e) {
    if (!(e instanceof ApiError)) return { ok: false, error: { status: 0, message: "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi." } };
    if (e.status === 403 || e.status === 401) {
      return { ok: false, error: { status: 403, code: "signup_closed", message: "Pendaftaran ditutup. Minta admin membuatkan akun." } };
    }
    const fe = e.fieldErrors;
    const server: SignupFields = { name: fe.name, email: fe.email, password: fe.password, confirm: fe.passwordConfirm };
    const has = Object.values(server).some(Boolean);
    return { ok: false, error: { status: e.status, message: e.message, fields: has ? server : undefined, retryAfter: e.retryAfter } };
  }
}

// ---- Token ----

export type TokenState = { state: "valid"; email: string; expiresAt: string } | { state: "expired" | "used" | "invalid" };

/** POST …/inspect-token: periksa token sebelum form ditampilkan, supaya tautan rusak langsung diketahui. */
export async function inspectToken(collection: string, type: TokenType, token: string, signal?: AbortSignal): Promise<TokenState> {
  if (!token) return { state: "invalid" };
  const r = await api.post<{ state: string; email?: string; expiresAt?: string }>(path(collection, "inspect-token"), { type, token }, { auth: false, signal });
  if (r.state === "valid") return { state: "valid", email: r.email ?? "", expiresAt: r.expiresAt ?? "" };
  if (r.state === "expired" || r.state === "used") return { state: r.state };
  return { state: "invalid" };
}

export type ConfirmResetResult =
  | { ok: true; email: string }
  | { ok: false; error: { status: number; code: "invalid_token" | "validation" | "other"; message: string; fields?: Partial<Record<"password" | "confirm", string>> } };

/** POST …/confirm-password-reset. Di server semua sesi akun itu ikut dicabut. */
export async function confirmPasswordReset(collection: string, token: string, password: string, confirm: string): Promise<ConfirmResetResult> {
  const check = checkPassword(password);
  if (check.issues.length) return { ok: false, error: { status: 400, code: "validation", message: "Periksa kembali isian form.", fields: { password: check.issues[0] } } };
  if (password !== confirm) return { ok: false, error: { status: 400, code: "validation", message: "Periksa kembali isian form.", fields: { confirm: "Konfirmasi password tidak sama." } } };
  try {
    const r = await api.post<{ email: string }>(path(collection, "confirm-password-reset"), { token, password, passwordConfirm: confirm }, { auth: false });
    return { ok: true, email: r.email };
  } catch (e) {
    if (!(e instanceof ApiError)) return { ok: false, error: { status: 0, code: "other", message: "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi." } };
    if (e.data.code === "invalid_token") return { ok: false, error: { status: e.status, code: "invalid_token", message: e.message } };
    const fe = e.fieldErrors;
    const fields = { password: fe.password, confirm: fe.passwordConfirm ?? fe.confirm };
    const has = !!(fields.password || fields.confirm);
    return { ok: false, error: { status: e.status, code: has ? "validation" : "other", message: e.message, fields: has ? fields : undefined } };
  }
}

export type ConfirmVerifyResult = { ok: true; email: string } | { ok: false; error: { status: number; message: string } };

/** POST …/confirm-verification. */
export async function confirmVerification(collection: string, token: string): Promise<ConfirmVerifyResult> {
  try {
    const r = await api.post<{ email: string }>(path(collection, "confirm-verification"), { token }, { auth: false });
    return { ok: true, email: r.email };
  } catch (e) {
    return { ok: false, error: { status: e instanceof ApiError ? e.status : 0, message: e instanceof ApiError ? e.message : "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi." } };
  }
}

// ---- Rute hash ----

export type AuthRoute = { view: "forgot" | "reset" | "verify" | "register"; token: string; email: string; collection: string };

/** `#/auth/forgot`, `#/auth/reset?token=…&collection=…`, `#/auth/verify?token=…`; bukan rute auth → null. */
export function authRouteFromHash(hash: string): AuthRoute | null {
  const m = /^#\/auth\/(forgot|reset|verify|register)(?:\?(.*))?$/.exec(hash);
  if (!m) return null;
  const q = new URLSearchParams(m[2] ?? "");
  return { view: m[1] as AuthRoute["view"], token: q.get("token") ?? "", email: q.get("email") ?? "", collection: q.get("collection") || DEFAULT_COLLECTION };
}

export function goToLogin() {
  window.location.hash = "#/login";
}
