// Kelola akses admin (tiruan): daftar superuser di `_superusers` dan sesi aktifnya (`_sessions`).
// Nanti: GET/POST/DELETE /api/collections/_superusers/records dan DELETE /api/admin/sessions/:id.
import { checkPassword, validateLogin, type AdminSession } from "@/lib/auth";
import { readSuperusers, superuserEmails, writeSuperusers } from "@/lib/mockAuth";

export const ADMINS_EVENT = "kb-admins-change";
const SESSIONS_KEY = "kb_mock_admin_sessions";

export interface AdminAccount {
  id: string;
  email: string;
  createdAt: string;
}

export interface AdminSessionInfo {
  id: string;
  device: string;
  ip: string;
  createdAt: string;
  lastActiveAt: string;
}

const HOUR = 3600_000;
const iso = (ago: number) => new Date(Date.now() - ago).toISOString();

function seedSessions(): Record<string, AdminSessionInfo[]> {
  return {
    "admin@contoh.id": [
      { id: "ses_mac", device: "Chrome di macOS", ip: "203.0.113.24", createdAt: iso(26 * HOUR), lastActiveAt: iso(2 * HOUR) },
      { id: "ses_ios", device: "Safari di iPhone", ip: "198.51.100.7", createdAt: iso(70 * HOUR), lastActiveAt: iso(31 * HOUR) },
    ],
  };
}

function readSessions(): Record<string, AdminSessionInfo[]> {
  try {
    const raw = localStorage.getItem(SESSIONS_KEY);
    return raw ? (JSON.parse(raw) as Record<string, AdminSessionInfo[]>) : seedSessions();
  } catch {
    return seedSessions();
  }
}

function writeSessions(map: Record<string, AdminSessionInfo[]>) {
  try {
    localStorage.setItem(SESSIONS_KEY, JSON.stringify(map));
  } catch {
    // diabaikan: data tiruan
  }
  window.dispatchEvent(new Event(ADMINS_EVENT));
}

export function listAdmins(): AdminAccount[] {
  return readSuperusers().map((u) => ({ id: u.id, email: u.email, createdAt: u.createdAt ?? "2026-01-12T08:30:00.000Z" }));
}

/** Sesi aktif milik satu superuser; sesi browser ini ikut tercatat (id = refresh token). */
export function listSessions(email: string): AdminSessionInfo[] {
  return readSessions()[email] ?? [];
}

/** Catat sesi browser ini; entri lama "Browser ini" dari login sebelumnya dibuang. */
export function ensureCurrentSession(session: AdminSession) {
  if (session.collection !== "_superusers") return;
  const map = readSessions();
  const current = map[session.record.email] ?? [];
  const mine = current.filter((s) => s.device !== "Browser ini" || s.id === session.refreshToken);
  const missing = !mine.some((s) => s.id === session.refreshToken);
  if (missing) mine.unshift({ id: session.refreshToken, device: "Browser ini", ip: "127.0.0.1", createdAt: new Date(session.receivedAt).toISOString(), lastActiveAt: new Date().toISOString() });
  if (!missing && mine.length === current.length) return; // tidak ada perubahan: jangan menulis ulang
  map[session.record.email] = mine;
  writeSessions(map);
}

export type AdminFields = Partial<Record<"email" | "password" | "confirm", string>>;
export type AddAdminResult = { ok: true; account: AdminAccount } | { ok: false; error: { status: 400 | 409; message: string; fields?: AdminFields } };

/** POST /api/collections/_superusers/records (tiruan). */
export async function addAdmin(email: string, password: string, confirm: string): Promise<AddAdminResult> {
  await new Promise((r) => setTimeout(r, 450));
  const fields: AdminFields = {};
  const v = validateLogin(email, password);
  if (v?.email) fields.email = v.email;
  const check = checkPassword(password, email);
  if (check.issues.length) fields.password = check.issues[0];
  if (!fields.password && password !== confirm) fields.confirm = "Konfirmasi password tidak sama.";
  if (Object.keys(fields).length) return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields } };
  const clean = email.trim().toLowerCase();
  if (superuserEmails().includes(clean)) {
    return { ok: false, error: { status: 400, message: "Periksa kembali isian form.", fields: { email: "Email ini sudah menjadi superuser." } } };
  }
  const user = { id: `su_${Math.random().toString(36).slice(2, 8)}`, email: clean, password, createdAt: new Date().toISOString() };
  writeSuperusers([...readSuperusers(), user]);
  window.dispatchEvent(new Event(ADMINS_EVENT));
  return { ok: true, account: { id: user.id, email: user.email, createdAt: user.createdAt } };
}

export type RemoveAdminResult = { ok: true; email: string } | { ok: false; error: { status: 404 | 409; message: string } };

/** DELETE /api/collections/_superusers/records/:id (tiruan): superuser terakhir tidak boleh dihapus. */
export async function removeAdmin(id: string): Promise<RemoveAdminResult> {
  await new Promise((r) => setTimeout(r, 350));
  const list = readSuperusers();
  const target = list.find((u) => u.id === id);
  if (!target) return { ok: false, error: { status: 404, message: "Superuser ini sudah tidak ada (mungkin dihapus dari tab atau CLI lain)." } };
  if (list.length <= 1) {
    return { ok: false, error: { status: 409, message: "Ini superuser terakhir. Menghapusnya membuat instance tanpa admin; tambahkan superuser lain lebih dulu." } };
  }
  writeSuperusers(list.filter((u) => u.id !== id));
  const map = readSessions();
  delete map[target.email];
  writeSessions(map);
  return { ok: true, email: target.email };
}

/** Keluarkan satu sesi, atau semua sesi kecuali `keepId`. Mengembalikan jumlah sesi yang dicabut. */
export function revokeSessions(email: string, opts: { id?: string; keepId?: string }): number {
  const map = readSessions();
  const before = map[email] ?? [];
  const after = before.filter((s) => (opts.id ? s.id !== opts.id : s.id === opts.keepId));
  map[email] = after;
  writeSessions(map);
  return before.length - after.length;
}

export function relativeTime(isoDate: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - new Date(isoDate).getTime()) / 1000));
  if (s < 60) return "baru saja";
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} menit lalu`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h} jam lalu`;
  return `${Math.floor(h / 24)} hari lalu`;
}
