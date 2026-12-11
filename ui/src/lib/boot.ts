import { exchangeOAuthCode, fetchSetupStatus, takeOAuthCallback, type AdminSession, type AuthError, type OAuthError } from "@/lib/auth";
import { restoreSession } from "@/lib/http";
import { getSession, hasSession } from "@/lib/sessionStore";

export type BootState = { status: "loading" } | { status: "ready" } | { status: "error"; error: AuthError };

export interface BootResult {
  session: AdminSession | null;
  setupNeeded: boolean;
  setupTokenRequired: boolean;
  oauthError?: OAuthError;
}

let pending: Promise<BootResult> | null = null;

/**
 * Keputusan saat UI dibuka (sekali per muat halaman; aman dipanggil dua kali oleh StrictMode):
 * 1. kode OAuth2 di URL (?oauth_code) → tukar jadi sesi;
 * 2. refresh token tersimpan → auth-refresh memulihkan sesi;
 * 3. tanpa sesi → GET /api/admin/setup memutuskan halaman setup atau login.
 * Galat jaringan dilempar (layar "tidak bisa menghubungi server" dengan tombol coba lagi).
 */
export function startBoot(): Promise<BootResult> {
  pending ??= run();
  return pending;
}

export function resetBoot() {
  pending = null;
}

async function run(): Promise<BootResult> {
  const cb = takeOAuthCallback();
  let oauthError = cb.error;
  if (cb.code) {
    const res = await exchangeOAuthCode(cb.code);
    if (res.ok) return { session: res.session, setupNeeded: false, setupTokenRequired: false };
    oauthError = { code: res.error.code ?? "exchange_failed", message: res.error.message };
  }
  if (hasSession() && (await restoreSession())) {
    return { session: getSession(), setupNeeded: false, setupTokenRequired: false, oauthError };
  }
  const st = await fetchSetupStatus();
  return { session: null, setupNeeded: st.needsSetup, setupTokenRequired: st.setupTokenRequired, oauthError };
}
