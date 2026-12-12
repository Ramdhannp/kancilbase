// Penyimpanan sesi superuser untuk klien HTTP.
//
// - Access token (JWT pendek) hanya di memori: hilang saat tab ditutup, tidak pernah ke storage.
// - Refresh token (berotasi) di localStorage dengan kunci terpisah, supaya tab lain dan muat ulang
//   halaman bisa melanjutkan sesi. Token tidak pernah dicetak ke konsol.
// - Perubahan sesi dikabarkan lewat langganan (`subscribeSession`) dan event logout global.

export interface SessionRecord {
  id: string;
  email: string;
  [key: string]: unknown;
}

/** Bentuk respons auth-with-password / auth-refresh / setup (lihat internal/api/auth.go). */
export interface AuthResponse {
  token: string;
  refreshToken: string;
  collection: string;
  record: SessionRecord;
  expiresAt: string;
  refreshExpiresAt: string;
  refreshedAt?: string;
}

/** Sesi yang dipakai UI: sama dengan respons server, `token` hanya hidup di memori. */
export interface StoredSession extends AuthResponse {
  /** Waktu (ms epoch) sesi ini diterima klien; membantu menghitung sisa waktu tanpa jam server. */
  receivedAt: number;
}

export type LogoutReason = "expired" | "revoked" | "logout" | "other_tab" | "forbidden";

export const REFRESH_KEY = "kb_admin_refresh";

/** Bagian sesi yang aman disimpan di localStorage: refresh token + metadata non-rahasia. */
interface PersistedSession {
  refreshToken: string;
  collection: string;
  record: SessionRecord;
  expiresAt: string;
  refreshExpiresAt: string;
  refreshedAt?: string;
}

let current: StoredSession | null = null;
const sessionListeners = new Set<(s: StoredSession | null) => void>();
const logoutListeners = new Set<(reason: LogoutReason) => void>();

function storage(): Storage | null {
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

function persist(s: StoredSession | null) {
  const st = storage();
  if (!st) return;
  try {
    if (!s) {
      st.removeItem(REFRESH_KEY);
      return;
    }
    const p: PersistedSession = {
      refreshToken: s.refreshToken,
      collection: s.collection,
      record: s.record,
      expiresAt: s.expiresAt,
      refreshExpiresAt: s.refreshExpiresAt,
      refreshedAt: s.refreshedAt,
    };
    st.setItem(REFRESH_KEY, JSON.stringify(p));
  } catch {
    // Penyimpanan penuh/diblokir: sesi tetap hidup di memori selama tab terbuka.
  }
}

/** Refresh token terbaru dari storage (tab lain mungkin sudah merotasinya). */
export function readPersisted(): PersistedSession | null {
  const st = storage();
  if (!st) return null;
  try {
    const raw = st.getItem(REFRESH_KEY);
    if (!raw) return null;
    const p = JSON.parse(raw) as PersistedSession;
    return typeof p.refreshToken === "string" && p.refreshToken ? p : null;
  } catch {
    return null;
  }
}

export function getSession(): StoredSession | null {
  return current;
}

export function getAccessToken(): string | null {
  return current?.token ?? null;
}

/** Ada refresh token tersimpan (sesi bisa dipulihkan lewat auth-refresh) atau access token aktif. */
export function hasSession(): boolean {
  return current !== null || readPersisted() !== null;
}

/** Simpan sesi baru dari respons server (login, setup, atau refresh). */
export function setSession(res: AuthResponse, now = Date.now()): StoredSession {
  const s: StoredSession = { ...res, receivedAt: now };
  current = s;
  persist(s);
  for (const fn of sessionListeners) fn(s);
  return s;
}

/** Hapus sesi dan beri tahu pendengar logout. `silent` hanya membersihkan tanpa event. */
export function clearSession(reason: LogoutReason, opts: { silent?: boolean } = {}) {
  const had = current !== null || readPersisted() !== null;
  current = null;
  persist(null);
  for (const fn of sessionListeners) fn(null);
  if (had && !opts.silent) for (const fn of logoutListeners) fn(reason);
}

export function subscribeSession(fn: (s: StoredSession | null) => void): () => void {
  sessionListeners.add(fn);
  return () => sessionListeners.delete(fn);
}

/** Event logout global: refresh gagal (kedaluwarsa/dicabut) atau keluar dari tab lain. */
export function onLogout(fn: (reason: LogoutReason) => void): () => void {
  logoutListeners.add(fn);
  return () => logoutListeners.delete(fn);
}

/** Dengarkan perubahan refresh token dari tab lain (event `storage`). */
export function watchOtherTabs(): () => void {
  if (typeof window === "undefined") return () => {};
  const onStorage = (e: StorageEvent) => {
    if (e.key !== REFRESH_KEY && e.key !== null) return;
    if (readPersisted()) return; // tab lain merotasi/masuk; token memori kita diperbarui saat refresh berikutnya
    if (current) {
      current = null;
      for (const fn of sessionListeners) fn(null);
      for (const fn of logoutListeners) fn("other_tab");
    }
  };
  window.addEventListener("storage", onStorage);
  return () => window.removeEventListener("storage", onStorage);
}

/** Hanya untuk tes: kosongkan keadaan modul. */
export function resetSessionStoreForTests() {
  current = null;
  sessionListeners.clear();
  logoutListeners.clear();
}
