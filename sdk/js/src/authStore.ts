/** Sesi yang dikembalikan server pada login/refresh (`authResponse` di internal/api/auth.go). */
export interface AuthState {
  token: string;
  refreshToken: string;
  collection: string;
  record: Record<string, unknown>;
  /** RFC 3339: kedaluwarsa access token. */
  expiresAt: string;
  /** RFC 3339: kedaluwarsa refresh token. */
  refreshExpiresAt: string;
}

export type AuthChangeListener = (state: AuthState | null) => void;

/** Penyimpanan sesi. Implementasi lain (mis. cookie, AsyncStorage) cukup memenuhi antarmuka ini. */
export interface AuthStore {
  get(): AuthState | null;
  set(state: AuthState | null): void;
  /** Dipanggil setiap sesi berubah (login, refresh, logout). Mengembalikan fungsi berhenti. */
  onChange(listener: AuthChangeListener): () => void;
}

/** Penyimpanan di memori: hilang saat proses/halaman dimuat ulang. Bawaan di Node. */
export class MemoryAuthStore implements AuthStore {
  private state: AuthState | null = null;
  private listeners = new Set<AuthChangeListener>();

  get(): AuthState | null {
    return this.state;
  }

  set(state: AuthState | null): void {
    this.state = state;
    for (const fn of [...this.listeners]) fn(state);
  }

  onChange(listener: AuthChangeListener): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }
}

/** Kunci bawaan penyimpanan sesi di `localStorage`. */
export const DEFAULT_STORAGE_KEY = "kancilbase_auth";

/**
 * Penyimpanan sesi di `localStorage` (peramban). Sesi bertahan setelah muat ulang dan disinkronkan antartab lewat
 * event `storage`. Bila `localStorage` tidak ada atau diblokir (mode privat, Node), sesi jatuh ke memori tanpa error.
 */
export class LocalStorageAuthStore implements AuthStore {
  private memory: AuthState | null = null;
  private listeners = new Set<AuthChangeListener>();
  private cache: { raw: string; state: AuthState | null } | null = null;

  constructor(private readonly key: string = DEFAULT_STORAGE_KEY) {
    const w = (globalThis as { addEventListener?: (t: string, fn: (e: { key: string | null }) => void) => void }).addEventListener;
    // Tab lain mengganti sesi (login, refresh, logout) → beri tahu pendengar di tab ini.
    w?.call(globalThis, "storage", (e) => {
      if (e.key === null || e.key === this.key) this.emit(this.get());
    });
  }

  private storage(): Storage | null {
    try {
      return globalThis.localStorage ?? null;
    } catch {
      return null;
    }
  }

  get(): AuthState | null {
    const ls = this.storage();
    if (!ls) return this.memory;
    let raw: string | null;
    try {
      raw = ls.getItem(this.key);
    } catch {
      return this.memory;
    }
    if (!raw) return null;
    if (this.cache?.raw === raw) return this.cache.state;
    let state: AuthState | null = null;
    try {
      const v = JSON.parse(raw) as Partial<AuthState> | null;
      if (v && typeof v.token === "string" && typeof v.refreshToken === "string" && typeof v.collection === "string") state = v as AuthState;
    } catch {
      // rusak → anggap tidak ada sesi
    }
    this.cache = { raw, state };
    return state;
  }

  set(state: AuthState | null): void {
    const ls = this.storage();
    this.memory = state;
    if (ls) {
      try {
        if (state) ls.setItem(this.key, JSON.stringify(state));
        else ls.removeItem(this.key);
      } catch {
        // kuota penuh/diblokir: sesi tetap ada di memori
      }
    }
    this.emit(state);
  }

  onChange(listener: AuthChangeListener): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  private emit(state: AuthState | null): void {
    for (const fn of [...this.listeners]) fn(state);
  }
}
