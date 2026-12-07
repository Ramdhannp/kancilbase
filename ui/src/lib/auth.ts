// Auth admin tiruan. Nanti diganti POST /api/collections/_superusers/auth-with-password,
// yang memakai mekanisme sesi yang sama dengan users (sesi per collection + record_id).

export interface AdminRecord {
  id: string;
  email: string;
}

export interface AdminSession {
  /** JWT access token (tiruan). */
  token: string;
  /** Refresh token disimpan server di _sessions; di sini hanya penanda. */
  refreshToken: string;
  collection: "_superusers";
  record: AdminRecord;
  issuedAt: string;
  expiresAt: string;
}

export interface AuthError {
  status: 400 | 401 | 429;
  message: string;
  /** Untuk 429: detik sampai boleh mencoba lagi (header Retry-After). */
  retryAfter?: number;
  /** Error per field untuk validasi (400). */
  fields?: Partial<Record<"email" | "password", string>>;
}

export type AuthResult = { ok: true; session: AdminSession } | { ok: false; error: AuthError };

/** Superuser tiruan; password di server disimpan sebagai hash argon2id. */
const SUPERUSERS = [{ id: "su_01", email: "admin@contoh.id", password: "kancil123" }];

export const DEMO_CREDENTIALS = { email: SUPERUSERS[0].email, password: SUPERUSERS[0].password };

/** Rate limit login: per instance (memori), 5 percobaan gagal per 60 detik per IP + email. */
export const LOGIN_MAX_FAILS = 5;
export const LOGIN_WINDOW_S = 60;

const ACCESS_TTL_MS = 15 * 60 * 1000;
const SESSION_KEY = "kb_admin_session";
const failures: number[] = [];

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export function validateLogin(email: string, password: string): AuthError["fields"] | null {
  const fields: NonNullable<AuthError["fields"]> = {};
  if (!email.trim()) fields.email = "Email wajib diisi.";
  else if (!EMAIL_RE.test(email.trim())) fields.email = "Format email tidak valid.";
  if (!password) fields.password = "Password wajib diisi.";
  return Object.keys(fields).length ? fields : null;
}

function randomToken(prefix: string) {
  return `${prefix}.${Math.random().toString(36).slice(2)}${Math.random().toString(36).slice(2)}`;
}

/**
 * Login superuser. Pesan gagal sengaja sama untuk email tidak terdaftar dan password salah,
 * supaya keberadaan akun tidak bisa ditebak.
 */
export async function authWithPassword(email: string, password: string, now = Date.now()): Promise<AuthResult> {
  await new Promise((r) => setTimeout(r, 500));
  const fields = validateLogin(email, password);
  if (fields) return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields } };

  while (failures.length && failures[0] <= now - LOGIN_WINDOW_S * 1000) failures.shift();
  if (failures.length >= LOGIN_MAX_FAILS) {
    const retryAfter = Math.ceil((failures[0] + LOGIN_WINDOW_S * 1000 - now) / 1000);
    return { ok: false, error: { status: 429, message: "Terlalu banyak percobaan masuk.", retryAfter } };
  }

  const user = SUPERUSERS.find((u) => u.email === email.trim().toLowerCase());
  if (!user || user.password !== password) {
    failures.push(now);
    return { ok: false, error: { status: 400, message: "Email atau password salah." } };
  }
  failures.length = 0;
  const session: AdminSession = {
    token: randomToken("eyJhbGciOiJIUzI1NiJ9"),
    refreshToken: randomToken("rt"),
    collection: "_superusers",
    record: { id: user.id, email: user.email },
    issuedAt: new Date(now).toISOString(),
    expiresAt: new Date(now + ACCESS_TTL_MS).toISOString(),
  };
  return { ok: true, session };
}

/** Sisa percobaan sebelum dibatasi (untuk peringatan di form). */
export function remainingAttempts(now = Date.now()): number {
  const recent = failures.filter((t) => t > now - LOGIN_WINDOW_S * 1000).length;
  return Math.max(0, LOGIN_MAX_FAILS - recent);
}

export function loadSession(): AdminSession | null {
  try {
    const raw = localStorage.getItem(SESSION_KEY);
    return raw ? (JSON.parse(raw) as AdminSession) : null;
  } catch {
    return null;
  }
}

export function saveSession(s: AdminSession | null) {
  try {
    if (s) localStorage.setItem(SESSION_KEY, JSON.stringify(s));
    else localStorage.removeItem(SESSION_KEY);
  } catch {
    // Penyimpanan diblokir (mode privat): sesi hanya bertahan sampai tab ditutup.
  }
}
