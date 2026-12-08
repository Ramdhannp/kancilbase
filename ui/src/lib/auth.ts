import { mockInstance, type InstanceInfo } from "@/data/instance";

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
  /** Collection auth pemilik token; area admin hanya untuk _superusers. */
  collection: "_superusers" | "users";
  record: AdminRecord;
  issuedAt: string;
  /** Access token kedaluwarsa (pendek); diperbarui otomatis lewat refresh token. */
  expiresAt: string;
  /** Refresh token kedaluwarsa; setelah ini harus login ulang. */
  refreshExpiresAt?: string;
  /** Terakhir diperbarui lewat auth-refresh. */
  refreshedAt?: string;
}

export interface AuthError {
  /** 0 = request tidak sampai ke server (jaringan). */
  status: 0 | 400 | 401 | 403 | 429 | 500;
  message: string;
  /** Penjelasan tambahan di bawah pesan utama. */
  detail?: string;
  /** Untuk 429: detik sampai boleh mencoba lagi (header Retry-After). */
  retryAfter?: number;
  /** Error per field untuk validasi (400). */
  fields?: Partial<Record<"email" | "password", string>>;
}

export type AuthResult = { ok: true; session: AdminSession } | { ok: false; error: AuthError };

/** Akun collection `users` tiruan (bukan superuser); di server: record `users` dengan password_hash argon2id. */
export interface MockUser {
  id: string;
  name: string;
  email: string;
  password: string;
  createdAt: string;
}

export const USERS_KEY = "kb_mock_users";
const SEED_USERS: MockUser[] = [
  { id: "usr_rani", name: "Rani Putri", email: "rani@contoh.id", password: "passwordRani1", createdAt: "2026-11-02T08:00:00.000Z" },
  { id: "usr_marco", name: "Marco Santoso", email: "marco@contoh.id", password: "passwordMarco1", createdAt: "2026-11-05T08:00:00.000Z" },
];

export function readUsers(): MockUser[] {
  try {
    const raw = localStorage.getItem(USERS_KEY);
    return raw ? (JSON.parse(raw) as MockUser[]) : SEED_USERS;
  } catch {
    return SEED_USERS;
  }
}

export interface MockSuperuser {
  id: string;
  email: string;
  password: string;
  createdAt?: string;
}

const DEFAULT_SUPERUSER: MockSuperuser = { id: "su_01", email: "admin@contoh.id", password: "kancil123", createdAt: "2026-01-12T08:30:00.000Z" };
export const SUPERUSERS_KEY = "kb_mock_superusers";

/** Superuser tiruan (disimpan di localStorage agar instalasi baru bisa disimulasikan); di server password berupa hash argon2id. */
export function readSuperusers(): MockSuperuser[] {
  try {
    const raw = localStorage.getItem(SUPERUSERS_KEY);
    return raw ? (JSON.parse(raw) as MockSuperuser[]) : [DEFAULT_SUPERUSER];
  } catch {
    return [DEFAULT_SUPERUSER];
  }
}

export function writeSuperusers(list: MockSuperuser[]) {
  try {
    localStorage.setItem(SUPERUSERS_KEY, JSON.stringify(list));
  } catch {
    // diabaikan: data tiruan
  }
}

/** Email superuser yang terdaftar (untuk alur reset password tiruan). */
export function superuserEmails(): string[] {
  return readSuperusers().map((u) => u.email);
}

/** Ganti password superuser tiruan setelah reset; di server: hash argon2id baru + semua sesi dicabut. */
export function setSuperuserPassword(email: string, password: string): boolean {
  const list = readSuperusers();
  const user = list.find((u) => u.email === email.trim().toLowerCase());
  if (!user) return false;
  user.password = password;
  writeSuperusers(list);
  return true;
}

export const DEMO_CREDENTIALS = { email: DEFAULT_SUPERUSER.email, password: DEFAULT_SUPERUSER.password };

/** Rate limit login: per instance (memori), 5 percobaan gagal per 60 detik per IP + email. */
export const LOGIN_MAX_FAILS = 5;
export const LOGIN_WINDOW_S = 60;

export const ACCESS_TTL_MS = 15 * 60 * 1000;
export const SESSION_KEY = "kb_admin_session";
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
  // Demo galat sisi server: ?server=down (tak terjangkau) atau ?server=error (500).
  const server = new URLSearchParams(window.location.search).get("server");
  if (server === "down") throw new Error("network");
  if (server === "error") {
    return { ok: false, error: { status: 500, message: "Server sedang bermasalah.", detail: "Bukan salah email atau passwordmu. Coba lagi sebentar; jika berulang, periksa log server." } };
  }
  const fields = validateLogin(email, password);
  if (fields) return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields } };

  while (failures.length && failures[0] <= now - LOGIN_WINDOW_S * 1000) failures.shift();
  if (failures.length >= LOGIN_MAX_FAILS) {
    const retryAfter = Math.ceil((failures[0] + LOGIN_WINDOW_S * 1000 - now) / 1000);
    return { ok: false, error: { status: 429, message: "Terlalu banyak percobaan masuk.", retryAfter } };
  }

  const user = readSuperusers().find((u) => u.email === email.trim().toLowerCase());
  // Password benar tetapi akun `users`, bukan superuser: pesan khusus (tidak dihitung percobaan gagal).
  // Hanya pemilik password yang melihat pesan ini, jadi keberadaan akun tidak bisa ditebak.
  if (!user && readUsers().some((u) => u.email === email.trim().toLowerCase() && u.password === password)) {
    return {
      ok: false,
      error: { status: 403, message: "Akun ini bukan superuser.", detail: "Area admin hanya untuk superuser. Akun pengguna dipakai oleh aplikasi yang memakai KancilBase." },
    };
  }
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
    refreshExpiresAt: new Date(now + REFRESH_TTL_MS).toISOString(),
  };
  return { ok: true, session };
}

/** Sisa percobaan sebelum dibatasi (untuk peringatan di form). */
export function remainingAttempts(now = Date.now()): number {
  const recent = failures.filter((t) => t > now - LOGIN_WINDOW_S * 1000).length;
  return Math.max(0, LOGIN_MAX_FAILS - recent);
}

function isValidSession(x: unknown): x is AdminSession {
  if (!x || typeof x !== "object") return false;
  const s = x as Partial<AdminSession>;
  const date = (v: unknown) => typeof v === "string" && !Number.isNaN(new Date(v).getTime());
  return (
    typeof s.token === "string" &&
    s.token.length > 0 &&
    typeof s.refreshToken === "string" &&
    (s.collection === "_superusers" || s.collection === "users") &&
    !!s.record &&
    typeof s.record.email === "string" &&
    date(s.issuedAt) &&
    date(s.expiresAt) &&
    (s.refreshExpiresAt === undefined || date(s.refreshExpiresAt))
  );
}

/** Sesi tersimpan; isi yang rusak atau bentuknya salah dibuang supaya panel tidak pernah dirender dari data tak sah. */
export function loadSession(): AdminSession | null {
  try {
    const raw = localStorage.getItem(SESSION_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    if (isValidSession(parsed)) return parsed;
  } catch {
    // JSON rusak: dibuang di bawah
  }
  saveSession(null);
  return null;
}

/**
 * Sesi saat halaman dibuka. Refresh token yang sudah habis tidak perlu menunggu permintaan perpanjangan:
 * panel tidak dirender sama sekali dan login menampilkan alasannya.
 */
export function restoreSession(now = Date.now()): { session: AdminSession | null; reason?: "expired" } {
  const s = loadSession();
  if (!s) return { session: null };
  const refreshExp = new Date(s.refreshExpiresAt ?? new Date(new Date(s.issuedAt).getTime() + REFRESH_TTL_MS)).getTime();
  // Tanpa efek samping (React dev memanggil inisialisasi state dua kali); pemanggil membuang sesinya.
  if (now >= refreshExp) return { session: null, reason: "expired" };
  return { session: s };
}

export function saveSession(s: AdminSession | null) {
  try {
    if (s) localStorage.setItem(SESSION_KEY, JSON.stringify(s));
    else localStorage.removeItem(SESSION_KEY);
  } catch {
    // Penyimpanan diblokir (mode privat): sesi hanya bertahan sampai tab ditutup.
  }
}

// ---- Setup superuser pertama ----

export const MIN_PASSWORD = 10;

/** GET /api/admin/setup: true bila belum ada superuser sama sekali (halaman setup aktif). */
export function needsSetup(): boolean {
  return readSuperusers().length === 0;
}

export interface SetupStatus {
  needsSetup: boolean;
  /** Hanya dikirim selama setup belum selesai (halaman setup publik). */
  instance?: InstanceInfo;
}

/** GET /api/admin/setup (tiruan). */
export async function fetchSetupStatus(): Promise<SetupStatus> {
  await new Promise((r) => setTimeout(r, 250));
  const needs = needsSetup();
  return needs ? { needsSetup: true, instance: mockInstance() } : { needsSetup: false };
}

/** Hanya untuk demo: kosongkan superuser tiruan agar halaman setup muncul. */
export function simulateFreshInstall() {
  writeSuperusers([]);
  saveSession(null);
}

export interface PasswordCheck {
  score: 0 | 1 | 2 | 3 | 4;
  label: string;
  issues: string[];
}

/** Penilaian kekuatan sederhana (server tetap memvalidasi panjang minimum). */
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

export type SetupResult = { ok: true; session: AdminSession } | { ok: false; error: { status: 400 | 403; message: string; fields?: Partial<Record<"email" | "password" | "confirm", string>> } };

/**
 * POST /api/admin/setup: membuat superuser pertama lalu langsung login.
 * Ditolak 403 bila superuser sudah ada (mis. dibuat lewat CLI di saat yang sama) — halaman setup mati.
 */
export async function createFirstSuperuser(email: string, password: string, confirm: string, now = Date.now()): Promise<SetupResult> {
  await new Promise((r) => setTimeout(r, 600));
  if (!needsSetup()) return { ok: false, error: { status: 403, message: "Setup sudah selesai: superuser pertama sudah ada. Silakan masuk." } };
  const fields: Partial<Record<"email" | "password" | "confirm", string>> = {};
  const v = validateLogin(email, password);
  if (v?.email) fields.email = v.email;
  const check = checkPassword(password, email);
  if (check.issues.length) fields.password = check.issues[0];
  if (!fields.password && password !== confirm) fields.confirm = "Konfirmasi password tidak sama.";
  if (Object.keys(fields).length) return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields } };
  const user: MockSuperuser = { id: `su_${Math.random().toString(36).slice(2, 8)}`, email: email.trim().toLowerCase(), password, createdAt: new Date(now).toISOString() };
  writeSuperusers([user]);
  const session: AdminSession = {
    token: randomToken("eyJhbGciOiJIUzI1NiJ9"),
    refreshToken: randomToken("rt"),
    collection: "_superusers",
    record: { id: user.id, email: user.email },
    issuedAt: new Date(now).toISOString(),
    expiresAt: new Date(now + ACCESS_TTL_MS).toISOString(),
    refreshExpiresAt: new Date(now + REFRESH_TTL_MS).toISOString(),
  };
  return { ok: true, session };
}

// ---- Status sesi & perpanjangan ----

export const REFRESH_TTL_MS = 7 * 24 * 60 * 60 * 1000;
/** Perpanjang access token sekian ms sebelum kedaluwarsa. */
export const REFRESH_AHEAD_MS = 60 * 1000;
const REVOKED_KEY = "kb_mock_revoked";

export type RefreshResult = { ok: true; session: AdminSession } | { ok: false; status: 401; reason: "revoked" | "expired" | "removed" };

/** Hanya demo: tandai sesi dicabut (mis. superuser lain menekan "keluarkan semua sesi"). */
export function simulateRevoke(on = true) {
  try {
    if (on) localStorage.setItem(REVOKED_KEY, "1");
    else localStorage.removeItem(REVOKED_KEY);
  } catch {
    // diabaikan
  }
}

function isRevoked() {
  try {
    return localStorage.getItem(REVOKED_KEY) === "1";
  } catch {
    return false;
  }
}

/** POST /api/collections/_superusers/auth-refresh: token baru bila refresh token masih sah di _sessions. */
export async function refreshSession(s: AdminSession, now = Date.now()): Promise<RefreshResult> {
  await new Promise((r) => setTimeout(r, 300));
  if (isRevoked()) {
    simulateRevoke(false);
    return { ok: false, status: 401, reason: "revoked" };
  }
  // Akun superuser sudah dihapus (mis. dari tab/perangkat lain): refresh token tidak berlaku lagi.
  if (s.collection === "_superusers" && !superuserEmails().includes(s.record.email)) return { ok: false, status: 401, reason: "removed" };
  const refreshExp = new Date(s.refreshExpiresAt ?? new Date(new Date(s.issuedAt).getTime() + REFRESH_TTL_MS)).getTime();
  if (now >= refreshExp) return { ok: false, status: 401, reason: "expired" };
  return {
    ok: true,
    session: { ...s, token: randomToken("eyJhbGciOiJIUzI1NiJ9"), expiresAt: new Date(now + ACCESS_TTL_MS).toISOString(), refreshedAt: new Date(now).toISOString() },
  };
}

export const SESSION_END_MESSAGE: Record<"revoked" | "expired" | "logout" | "other_tab" | "removed", string> = {
  revoked: "Sesi kamu dicabut dari perangkat lain. Masuk lagi untuk melanjutkan; halaman yang tadi dibuka akan tampil kembali.",
  expired: "Sesi kamu sudah berakhir (lebih dari 7 hari). Masuk lagi untuk melanjutkan; halaman yang tadi dibuka akan tampil kembali.",
  logout: "Kamu sudah keluar.",
  removed: "Akun superuser kamu sudah dihapus, jadi sesi ini diakhiri. Masuk dengan akun superuser lain.",
  other_tab: "Kamu keluar dari tab lain. Masuk lagi untuk melanjutkan; halaman yang tadi dibuka akan tampil kembali.",
};

/** POST /api/collections/_superusers/auth-logout: hapus refresh token dari _sessions. */
export async function logout(): Promise<void> {
  await new Promise((r) => setTimeout(r, 200));
  saveSession(null);
}

// ---- Cek peran area admin ----

/** Semua route admin UI dan /api/admin/* hanya untuk token dari collection _superusers. */
export function isSuperuser(s: AdminSession | null): boolean {
  return s?.collection === "_superusers";
}
