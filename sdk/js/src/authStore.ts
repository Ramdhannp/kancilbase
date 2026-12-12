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
