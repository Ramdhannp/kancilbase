import { checkPassword, setSuperuserPassword, superuserEmails } from "@/lib/auth";

// Alur akun lewat email (FR-20) tiruan: lupa password, reset password, verifikasi email.
// Nanti diganti endpoint auth-request-password-reset / auth-confirm-password-reset /
// request-verification / confirm-verification; token tersimpan di _auth_tokens (hash, bukan nilai asli).

export type TokenType = "verification" | "password_reset";

export const TOKEN_TTL_MS: Record<TokenType, number> = {
  password_reset: 60 * 60 * 1000,
  verification: 24 * 60 * 60 * 1000,
};

/** Rate limit permintaan email: per alamat email dan per IP, per instance (memori). */
export const MAIL_WINDOW_S = 15 * 60;
export const MAIL_MAX_PER_EMAIL = 3;
export const MAIL_MAX_PER_IP = 10;

/** Akun collection `users` tiruan (selain superuser di lib/auth); di server: record `users` dengan password_hash argon2id. */
export interface MockUser {
  id: string;
  name: string;
  email: string;
  password: string;
  createdAt: string;
}

const USERS_KEY = "kb_mock_users";
const SEED_USERS: MockUser[] = [
  { id: "usr_rani", name: "Rani Putri", email: "rani@contoh.id", password: "passwordRani1", createdAt: "2026-11-02T08:00:00.000Z" },
  { id: "usr_marco", name: "Marco Santoso", email: "marco@contoh.id", password: "passwordMarco1", createdAt: "2026-11-05T08:00:00.000Z" },
];

export function readUsers(): MockUser[] {
  return read<MockUser[]>(USERS_KEY, SEED_USERS);
}

interface StoredToken {
  token: string;
  type: TokenType;
  email: string;
  createdAt: string;
  expiresAt: string;
  usedAt?: string;
}

export interface MockMail {
  id: string;
  to: string;
  subject: string;
  type: TokenType;
  /** Tautan di dalam email (dibangun dari app.url). */
  link: string;
  at: string;
}

const TOKENS_KEY = "kb_mock_auth_tokens";
const MAILBOX_KEY = "kb_mock_mailbox";
const VERIFIED_KEY = "kb_mock_verified";
const SMTP_KEY = "kb_mock_smtp";
export const MAILBOX_EVENT = "kb-mailbox";

function read<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : fallback;
  } catch {
    return fallback;
  }
}

function write(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // diabaikan: data tiruan
  }
  window.dispatchEvent(new Event(MAILBOX_EVENT));
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

// ---- Status SMTP ----

/** GET status email: tanpa SMTP terkonfigurasi, alur lewat email mati dengan pesan jelas. Demo: ?smtp=off. */
export function smtpConfigured(): boolean {
  if (new URLSearchParams(window.location.search).get("smtp") === "off") return false;
  return read<string>(SMTP_KEY, "on") !== "off";
}

export function setSmtpConfigured(on: boolean) {
  write(SMTP_KEY, on ? "on" : "off");
}

// ---- Kotak surat demo & penyimpanan token ----

export function readMailbox(): MockMail[] {
  return read<MockMail[]>(MAILBOX_KEY, []);
}

export function clearMailbox() {
  write(MAILBOX_KEY, []);
}

function randomToken() {
  return Array.from({ length: 4 }, () => Math.random().toString(36).slice(2, 8)).join("");
}

function accountExists(email: string): boolean {
  return superuserEmails().includes(email) || readUsers().some((u) => u.email === email);
}

const hits = new Map<string, number[]>();

/** Catat satu permintaan; kembalikan detik tunggu bila melewati batas (hitung semua permintaan, ada atau tidaknya akun). */
function throttle(email: string, now: number): number | null {
  const windowMs = MAIL_WINDOW_S * 1000;
  const check = (key: string, max: number) => {
    const list = (hits.get(key) ?? []).filter((t) => t > now - windowMs);
    hits.set(key, list);
    return list.length >= max ? Math.ceil((list[0] + windowMs - now) / 1000) : null;
  };
  const retry = check(`email:${email}`, MAIL_MAX_PER_EMAIL) ?? check("ip", MAIL_MAX_PER_IP);
  if (retry !== null) return retry;
  for (const key of [`email:${email}`, "ip"]) hits.set(key, [...(hits.get(key) ?? []), now]);
  return null;
}

/** Hanya demo: kosongkan penghitung rate limit. */
export function resetMailThrottle() {
  hits.clear();
}

export interface MailError {
  status: 400 | 429 | 503;
  code?: "smtp_not_configured";
  message: string;
  retryAfter?: number;
  field?: string;
}

export type MailRequestResult = { ok: true } | { ok: false; error: MailError };

/** Buat token + email di kotak surat demo (di server: simpan hash token di _auth_tokens, kirim lewat SMTP). */
function issueMail(type: TokenType, address: string, now: number) {
  const token = randomToken();
  const tokens = read<StoredToken[]>(TOKENS_KEY, []);
  tokens.push({ token, type, email: address, createdAt: new Date(now).toISOString(), expiresAt: new Date(now + TOKEN_TTL_MS[type]).toISOString() });
  write(TOKENS_KEY, tokens);
  const route = type === "password_reset" ? "reset" : "verify";
  const mail: MockMail = {
    id: `mail_${token}`,
    to: address,
    type,
    subject: type === "password_reset" ? "Reset password KancilBase" : "Verifikasi email KancilBase",
    link: `#/auth/${route}?token=${token}`,
    at: new Date(now).toISOString(),
  };
  write(MAILBOX_KEY, [mail, ...readMailbox()].slice(0, 10));
}

async function requestMail(type: TokenType, email: string, now: number): Promise<MailRequestResult> {
  await wait(600);
  const address = email.trim().toLowerCase();
  if (!address) return { ok: false, error: { status: 400, message: "Email wajib diisi.", field: "email" } };
  if (!EMAIL_RE.test(address)) return { ok: false, error: { status: 400, message: "Format email tidak valid.", field: "email" } };
  if (!smtpConfigured()) {
    return { ok: false, error: { status: 503, code: "smtp_not_configured", message: "Email belum diatur di server ini, jadi tautan tidak bisa dikirim." } };
  }
  const retryAfter = throttle(address, now);
  if (retryAfter !== null) {
    return { ok: false, error: { status: 429, message: "Terlalu banyak permintaan. Coba lagi nanti.", retryAfter } };
  }
  // Respons sama untuk akun yang ada maupun tidak: keberadaan akun tidak bisa ditebak.
  if (accountExists(address)) issueMail(type, address, now);
  return { ok: true };
}

/** POST .../request-password-reset (tiruan). */
export function requestPasswordReset(email: string, now = Date.now()) {
  return requestMail("password_reset", email, now);
}

/** POST .../request-verification (tiruan): kirim ulang email verifikasi. */
export function requestVerification(email: string, now = Date.now()) {
  return requestMail("verification", email, now);
}

// ---- Pendaftaran ----

const SIGNUP_KEY = "kb_mock_signup";
export const NAME_MIN = 2;
export const NAME_MAX = 80;

/** Pendaftaran terbuka bila rule create collection `users` publik (@public); demo: ?signup=off. */
export function signupOpen(): boolean {
  if (new URLSearchParams(window.location.search).get("signup") === "off") return false;
  return read<string>(SIGNUP_KEY, "on") !== "off";
}

export function setSignupOpen(on: boolean) {
  write(SIGNUP_KEY, on ? "on" : "off");
}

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
  | { ok: true; user: Pick<MockUser, "id" | "name" | "email">; verification: "sent" | "unavailable" }
  | { ok: false; error: { status: 400 | 403 | 429; code?: "signup_closed"; message: string; fields?: SignupFields; retryAfter?: number } };

/** POST /api/collections/users/records (tiruan): daftar akun baru, lalu kirim email verifikasi bila SMTP aktif. */
export async function signUp(v: { name: string; email: string; password: string; confirm: string }, now = Date.now()): Promise<SignupResult> {
  await wait(700);
  if (!signupOpen()) {
    return { ok: false, error: { status: 403, code: "signup_closed", message: "Pendaftaran ditutup. Minta admin membuatkan akun." } };
  }
  const fields = validateSignup(v);
  const address = v.email.trim().toLowerCase();
  // Duplikat dilaporkan terang-terangan pada pendaftaran (unique index pada email); jalur reset tetap seragam.
  if (!fields.email && accountExists(address)) fields.email = "Email ini sudah terdaftar. Masuk, atau reset password bila lupa.";
  if (Object.keys(fields).length) return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields } };
  const retryAfter = throttle(`signup:${address}`, now);
  if (retryAfter !== null) return { ok: false, error: { status: 429, message: "Terlalu banyak percobaan daftar. Coba lagi nanti.", retryAfter } };
  const user: MockUser = { id: `usr_${Math.random().toString(36).slice(2, 8)}`, name: v.name.trim(), email: address, password: v.password, createdAt: new Date(now).toISOString() };
  write(USERS_KEY, [...readUsers(), user]);
  let verification: "sent" | "unavailable" = "unavailable";
  if (smtpConfigured()) {
    issueMail("verification", address, now);
    verification = "sent";
  }
  return { ok: true, user: { id: user.id, name: user.name, email: user.email }, verification };
}

// ---- Token ----

export type TokenState =
  | { state: "valid"; email: string; expiresAt: string }
  | { state: "expired" | "used" | "invalid" };

/** Periksa token sebelum form ditampilkan, supaya tautan rusak langsung diketahui. */
export async function inspectToken(type: TokenType, token: string, now = Date.now()): Promise<TokenState> {
  await wait(350);
  const found = read<StoredToken[]>(TOKENS_KEY, []).find((t) => t.type === type && t.token === token);
  if (!found) return { state: "invalid" };
  if (found.usedAt) return { state: "used" };
  if (new Date(found.expiresAt).getTime() <= now) return { state: "expired" };
  return { state: "valid", email: found.email, expiresAt: found.expiresAt };
}

function consume(type: TokenType, token: string, now: number): StoredToken | null {
  const tokens = read<StoredToken[]>(TOKENS_KEY, []);
  const found = tokens.find((t) => t.type === type && t.token === token);
  if (!found || found.usedAt || new Date(found.expiresAt).getTime() <= now) return null;
  const at = new Date(now).toISOString();
  found.usedAt = at;
  // Token lain dengan tujuan yang sama untuk email ini tidak berlaku lagi.
  for (const t of tokens) if (t.type === type && t.email === found.email && !t.usedAt) t.usedAt = at;
  write(TOKENS_KEY, tokens);
  return found;
}

export type ConfirmResetResult =
  | { ok: true; email: string }
  | { ok: false; error: { status: 400; code: "invalid_token" | "validation"; message: string; fields?: Partial<Record<"password" | "confirm", string>> } };

/** POST .../confirm-password-reset (tiruan). Di server semua sesi akun itu ikut dicabut. */
export async function confirmPasswordReset(token: string, password: string, confirm: string, now = Date.now()): Promise<ConfirmResetResult> {
  await wait(600);
  const peek = read<StoredToken[]>(TOKENS_KEY, []).find((t) => t.type === "password_reset" && t.token === token);
  const fields: Partial<Record<"password" | "confirm", string>> = {};
  const check = checkPassword(password, peek?.email ?? "");
  if (check.issues.length) fields.password = check.issues[0];
  else if (password !== confirm) fields.confirm = "Konfirmasi password tidak sama.";
  if (Object.keys(fields).length) return { ok: false, error: { status: 400, code: "validation", message: "Periksa kembali isian form.", fields } };
  const used = consume("password_reset", token, now);
  if (!used) return { ok: false, error: { status: 400, code: "invalid_token", message: "Tautan reset tidak berlaku lagi. Minta tautan baru." } };
  setSuperuserPassword(used.email, password);
  return { ok: true, email: used.email };
}

export type ConfirmVerifyResult = { ok: true; email: string } | { ok: false; error: { status: 400; message: string } };

/** POST .../confirm-verification (tiruan). */
export async function confirmVerification(token: string, now = Date.now()): Promise<ConfirmVerifyResult> {
  await wait(500);
  const used = consume("verification", token, now);
  if (!used) return { ok: false, error: { status: 400, message: "Tautan verifikasi tidak berlaku lagi. Minta tautan baru." } };
  write(VERIFIED_KEY, [...new Set([...read<string[]>(VERIFIED_KEY, []), used.email])]);
  return { ok: true, email: used.email };
}

export function isVerified(email: string): boolean {
  return read<string[]>(VERIFIED_KEY, []).includes(email.trim().toLowerCase());
}

// ---- Rute hash ----

export type AuthRoute = { view: "forgot" | "reset" | "verify" | "register"; token: string; email: string };

/** `#/auth/forgot`, `#/auth/reset?token=…`, `#/auth/verify?token=…`; bukan rute auth → null. */
export function authRouteFromHash(hash: string): AuthRoute | null {
  const m = /^#\/auth\/(forgot|reset|verify|register)(?:\?(.*))?$/.exec(hash);
  if (!m) return null;
  const q = new URLSearchParams(m[2] ?? "");
  return { view: m[1] as AuthRoute["view"], token: q.get("token") ?? "", email: q.get("email") ?? "" };
}

export function goToLogin() {
  window.location.hash = "#/login";
}
