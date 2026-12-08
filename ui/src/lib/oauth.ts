// OAuth2 tiruan untuk login admin. Nanti: GET /api/collections/_superusers/auth-methods (provider aktif),
// lalu redirect ke provider dengan `state` yang disimpan di tabel _oauth_states (agar stateless di multi-instance).
import { ACCESS_TTL_MS, superuserEmails, type AdminSession } from "@/lib/auth";

export type OAuthProviderId = "google" | "github";

export interface OAuthProvider {
  id: OAuthProviderId;
  label: string;
  /** Client ID & secret sudah diisi di Settings → Auth providers. */
  configured: boolean;
}

const PROVIDERS_KEY = "kb_mock_oauth";
const PROVIDER_LABEL: Record<OAuthProviderId, string> = { google: "Google", github: "GitHub" };
export const OAUTH_EVENT = "kb-oauth-change";

/** Provider yang diisi client ID & secret-nya (menyusul GET auth-methods). Tersimpan per browser untuk demo. */
export function readProviders(): OAuthProvider[] {
  let off: Partial<Record<OAuthProviderId, boolean>> = {};
  try {
    off = JSON.parse(localStorage.getItem(PROVIDERS_KEY) ?? "{}");
  } catch {
    // dianggap semua aktif
  }
  return (Object.keys(PROVIDER_LABEL) as OAuthProviderId[]).map((id) => ({ id, label: PROVIDER_LABEL[id], configured: off[id] !== false }));
}

export function setProviderConfigured(id: OAuthProviderId, configured: boolean) {
  const off: Partial<Record<OAuthProviderId, boolean>> = {};
  for (const p of readProviders()) if (!p.configured) off[p.id] = false;
  if (configured) delete off[id];
  else off[id] = false;
  try {
    localStorage.setItem(PROVIDERS_KEY, JSON.stringify(off));
  } catch {
    // diabaikan
  }
  window.dispatchEvent(new Event(OAUTH_EVENT));
}

export interface OAuthError {
  code: "not_linked" | "access_denied" | "state_mismatch" | "not_configured" | "unverified" | "server" | "network";
  message: string;
}

export type OAuthResult = { ok: true; session: AdminSession } | { ok: false; error: OAuthError };

/** Email terverifikasi yang dikembalikan provider tiruan. */
const PROVIDER_EMAIL: Record<OAuthProviderId, string> = {
  google: "admin@contoh.id",
  github: "rani.dev@contoh.id",
};

/**
 * Seluruh alur: buat state → redirect → callback → tukar code. Superuser tidak pernah dibuat otomatis
 * dari OAuth; email terverifikasi dari provider harus sama dengan superuser yang sudah ada.
 */
export async function signInWithProvider(provider: OAuthProvider, now = Date.now()): Promise<OAuthResult> {
  if (!provider.configured) {
    return { ok: false, error: { code: "not_configured", message: `${provider.label} belum dikonfigurasi. Isi client ID & secret di Settings.` } };
  }
  await new Promise((r) => setTimeout(r, 900));
  // Demo: ?server=down|error (server bermasalah), ?oauth=denied|state|unverified (hasil callback provider).
  const q = new URLSearchParams(window.location.search);
  const server = q.get("server");
  if (server === "down") return { ok: false, error: { code: "network", message: "Server tidak terjangkau. Periksa koneksimu lalu coba lagi." } };
  if (server === "error") return { ok: false, error: { code: "server", message: "Server sedang bermasalah saat memproses login. Coba lagi sebentar; jika berulang, periksa log server." } };
  const demo = q.get("oauth");
  if (demo === "denied") return { ok: false, error: callbackErrorMessage("access_denied")! };
  if (demo === "state") return { ok: false, error: callbackErrorMessage("state_mismatch")! };
  const email = PROVIDER_EMAIL[provider.id];
  if (demo === "unverified") {
    return { ok: false, error: { code: "unverified", message: `Email ${provider.label} (${email}) belum diverifikasi di ${provider.label}. Verifikasi dulu di sana, lalu coba lagi.` } };
  }
  if (!superuserEmails().includes(email)) {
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
