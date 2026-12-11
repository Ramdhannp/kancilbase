import { api } from "@/lib/http";
import type { AdminSessionInfo } from "@/lib/adminAccess";

// Kelola pengguna collection auth: record lewat records API (superuser), sesi lewat
// /api/admin/sessions, dan email lewat request-verification / request-password-reset.

const enc = encodeURIComponent;

/** GET /api/admin/sessions?collection=&recordId=: sesi aktif satu pengguna. */
export async function listUserSessions(collection: string, userId: string, signal?: AbortSignal): Promise<AdminSessionInfo[]> {
  const res = await api.get<{ items: AdminSessionInfo[] }>("/api/admin/sessions", { query: { collection, recordId: userId }, signal });
  return res.items;
}

/** POST …/request-verification: kirim ulang email verifikasi (204 untuk alamat valid; 503 bila SMTP belum diatur). */
export function sendVerification(collection: string, email: string): Promise<void> {
  return api.post<void>(`/api/collections/${enc(collection)}/request-verification`, { email }, { auth: false });
}

/** POST …/request-password-reset: kirim tautan reset password. */
export function sendPasswordReset(collection: string, email: string): Promise<void> {
  return api.post<void>(`/api/collections/${enc(collection)}/request-password-reset`, { email }, { auth: false });
}
