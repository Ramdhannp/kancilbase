// OAuth2 tiruan untuk login admin. Nanti: GET /api/collections/_superusers/auth-methods (provider aktif),
// lalu redirect ke provider dengan `state` yang disimpan di tabel _oauth_states (agar stateless di multi-instance).
import { ACCESS_TTL_MS, type AdminSession } from "@/lib/auth";

export type OAuthProviderId = "google" | "github";

export interface OAuthProvider {
  id: OAuthProviderId;
  label: string;
  /** Client ID & secret sudah diisi di Settings → Auth providers. */
  configured: boolean;
}

export const oauthProviders: OAuthProvider[] = [
  { id: "google", label: "Google", configured: true },
  { id: "github", label: "GitHub", configured: true },
];

export interface OAuthError {
  code: "not_linked" | "access_denied" | "state_mismatch" | "not_configured";
  message: string;
}

export type OAuthResult = { ok: true; session: AdminSession } | { ok: false; error: OAuthError };

/** Email terverifikasi yang dikembalikan provider tiruan. */
const PROVIDER_EMAIL: Record<OAuthProviderId, string> = {
  google: "admin@contoh.id",
  github: "rani.dev@contoh.id",
};

const SUPERUSER_EMAILS = ["admin@contoh.id"];

/**
 * Seluruh alur: buat state → redirect → callback → tukar code. Superuser tidak pernah dibuat otomatis
 * dari OAuth; email terverifikasi dari provider harus sama dengan superuser yang sudah ada.
 */
export async function signInWithProvider(provider: OAuthProvider, now = Date.now()): Promise<OAuthResult> {
  if (!provider.configured) {
    return { ok: false, error: { code: "not_configured", message: `${provider.label} belum dikonfigurasi. Isi client ID & secret di Settings.` } };
  }
  await new Promise((r) => setTimeout(r, 900));
  const email = PROVIDER_EMAIL[provider.id];
  if (!SUPERUSER_EMAILS.includes(email)) {
    return {
      ok: false,
      error: {
        code: "not_linked",
        message: `Akun ${provider.label} (${email}) bukan superuser. Masuk dengan email & password, atau minta superuser lain menambahkan email ini.`,
      },
    };
  }
  return {
    ok: true,
    session: {
      token: `oauth.${Math.random().toString(36).slice(2)}`,
      refreshToken: `rt.${Math.random().toString(36).slice(2)}`,
      collection: "_superusers",
      record: { id: "su_01", email },
      issuedAt: new Date(now).toISOString(),
      expiresAt: new Date(now + ACCESS_TTL_MS).toISOString(),
    },
  };
}

/** Pesan untuk error yang datang lewat URL callback (?error=...). */
export function callbackErrorMessage(code: string | null): OAuthError | null {
  if (code === "access_denied") return { code, message: "Login dibatalkan di halaman provider." };
  if (code === "state_mismatch") return { code, message: "Sesi login kedaluwarsa atau tidak cocok (state). Silakan ulangi dari halaman ini." };
  return null;
}
