import { api, isApiError } from "@/lib/http";

// Kelola akses admin: superuser (`/api/admin/superusers`), sesi aktif mereka (`/api/admin/sessions`),
// dan akun sendiri (`PATCH /api/admin/me`).

export interface AdminAccount {
  id: string;
  email: string;
  createdAt: string;
  /** Akun yang sedang dipakai di sesi ini. */
  current: boolean;
}

export interface AdminSessionInfo {
  id: string;
  userAgent: string;
  ip: string;
  createdAt: string;
  lastActiveAt: string;
  expiresAt: string;
  /** Sesi yang dipakai request ini. */
  current: boolean;
}

export async function listAdmins(signal?: AbortSignal): Promise<AdminAccount[]> {
  const res = await api.get<{ items: AdminAccount[] }>("/api/admin/superusers", { signal });
  return res.items;
}

export async function listSessions(userId: string, signal?: AbortSignal): Promise<AdminSessionInfo[]> {
  const res = await api.get<{ items: AdminSessionInfo[] }>("/api/admin/sessions", { query: { collection: "_superusers", recordId: userId }, signal });
  return res.items;
}

/** Cabut satu sesi; 404 (sudah tidak aktif) dianggap berhasil. */
export async function revokeSession(id: string): Promise<void> {
  try {
    await api.del(`/api/admin/sessions/${encodeURIComponent(id)}`);
  } catch (e) {
    if (isApiError(e) && e.status === 404) return;
    throw e;
  }
}

/** Cabut beberapa sesi berurutan; mengembalikan jumlah yang dicabut. */
export async function revokeSessions(ids: string[]): Promise<number> {
  let n = 0;
  for (const id of ids) {
    await revokeSession(id);
    n++;
  }
  return n;
}

export type AdminFields = Partial<Record<"email" | "password" | "confirm", string>>;
export type AddAdminResult = { ok: true; account: { id: string; email: string; createdAt: string } } | { ok: false; error: { status: number; message: string; fields?: AdminFields } };

/** POST /api/admin/superusers; galat validasi dikembalikan per field. */
export async function addAdmin(email: string, password: string, confirm: string): Promise<AddAdminResult> {
  try {
    const account = await api.post<{ id: string; email: string; createdAt: string }>("/api/admin/superusers", { email, password, confirm });
    return { ok: true, account };
  } catch (e) {
    if (!isApiError(e)) throw e;
    const fe = e.fieldErrors;
    return { ok: false, error: { status: e.status, message: e.message, fields: Object.keys(fe).length ? (fe as AdminFields) : undefined } };
  }
}

export type RemoveAdminResult = { ok: true } | { ok: false; error: { status: number; message: string; code?: string } };

/** DELETE /api/admin/superusers/{id}; superuser terakhir ditolak server (409 last_superuser). */
export async function removeAdmin(id: string): Promise<RemoveAdminResult> {
  try {
    await api.del(`/api/admin/superusers/${encodeURIComponent(id)}`);
    return { ok: true };
  } catch (e) {
    if (!isApiError(e)) throw e;
    return { ok: false, error: { status: e.status, message: e.message, code: typeof e.data.code === "string" ? e.data.code : undefined } };
  }
}

export interface UpdateMeInput {
  currentPassword: string;
  email?: string;
  newPassword?: string;
  newPasswordConfirm?: string;
}

export interface UpdateMeResult {
  record: { id: string; email: string };
  changed: string[];
  sessionsRevoked: number;
}

/** PATCH /api/admin/me: ganti email dan/atau password sendiri (password saat ini wajib). */
export async function updateMe(input: UpdateMeInput): Promise<UpdateMeResult> {
  const res = await api.patch<{ id: string; email: string; changed?: string[]; sessionsRevoked?: number }>("/api/admin/me", input);
  return { record: { id: res.id, email: res.email }, changed: res.changed ?? [], sessionsRevoked: res.sessionsRevoked ?? 0 };
}

/** "Mozilla/5.0 (Macintosh; …) Chrome/120" → "Chrome di macOS". */
export function describeDevice(userAgent: string | null | undefined): string {
  const ua = userAgent ?? "";
  if (!ua) return "Perangkat tidak dikenal";
  const browser = /Edg\//.test(ua) ? "Edge" : /OPR\/|Opera/.test(ua) ? "Opera" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\/|CriOS\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : /^curl\//i.test(ua) ? "curl" : null;
  const os = /iPhone|iPad/.test(ua) ? "iOS" : /Android/.test(ua) ? "Android" : /Windows/.test(ua) ? "Windows" : /Mac OS X|Macintosh/.test(ua) ? "macOS" : /Linux|X11/.test(ua) ? "Linux" : null;
  if (browser && os) return `${browser} di ${os}`;
  return browser ?? os ?? ua.slice(0, 40);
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
