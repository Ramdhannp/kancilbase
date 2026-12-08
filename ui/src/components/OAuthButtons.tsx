import { useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { AdminSession } from "@/lib/auth";
import { OAUTH_EVENT, readProviders, setProviderConfigured, signInWithProvider, type OAuthError, type OAuthProviderId } from "@/lib/oauth";

function GoogleMark() {
  return (
    <svg viewBox="0 0 48 48" aria-hidden="true">
      <path fill="#EA4335" d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z" />
      <path fill="#4285F4" d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z" />
      <path fill="#FBBC05" d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z" />
      <path fill="#34A853" d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z" />
    </svg>
  );
}

function GitHubMark() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" fill="currentColor">
      <path d="M12 .5C5.65.5.5 5.65.5 12c0 5.08 3.29 9.39 7.86 10.91.58.1.79-.25.79-.56v-2c-3.2.7-3.87-1.37-3.87-1.37-.52-1.33-1.28-1.69-1.28-1.69-1.05-.72.08-.7.08-.7 1.16.08 1.77 1.19 1.77 1.19 1.03 1.77 2.7 1.26 3.36.96.1-.75.4-1.26.73-1.55-2.55-.29-5.24-1.28-5.24-5.69 0-1.26.45-2.29 1.19-3.1-.12-.29-.52-1.46.11-3.05 0 0 .97-.31 3.18 1.18a11 11 0 0 1 5.79 0c2.21-1.49 3.18-1.18 3.18-1.18.63 1.59.23 2.76.11 3.05.74.81 1.19 1.84 1.19 3.1 0 4.42-2.69 5.39-5.25 5.68.41.36.78 1.06.78 2.14v3.17c0 .31.21.67.8.56A11.5 11.5 0 0 0 23.5 12C23.5 5.65 18.35.5 12 .5Z" />
    </svg>
  );
}

const MARK: Record<OAuthProviderId, () => React.JSX.Element> = { google: GoogleMark, github: GitHubMark };

interface OAuthButtonsProps {
  env?: "dev" | "production";
  disabled?: boolean;
  onLogin: (session: AdminSession) => void;
  onError: (error: OAuthError | null) => void;
}

export function OAuthButtons({ env, disabled, onLogin, onError }: OAuthButtonsProps) {
  const [pending, setPending] = useState<OAuthProviderId | null>(null);
  const [providers, setProviders] = useState(readProviders);

  useEffect(() => {
    const sync = () => setProviders(readProviders());
    window.addEventListener(OAUTH_EVENT, sync);
    window.addEventListener("storage", sync);
    return () => {
      window.removeEventListener(OAUTH_EVENT, sync);
      window.removeEventListener("storage", sync);
    };
  }, []);

  async function start(id: OAuthProviderId) {
    const provider = providers.find((p) => p.id === id)!;
    setPending(id);
    onError(null);
    const res = await signInWithProvider(provider);
    setPending(null);
    if (res.ok) onLogin(res.session);
    else onError(res.error);
  }

  // Seperti auth-methods: hanya provider yang aktif ditampilkan.
  const active = providers.filter((p) => p.configured);
  const devToggle =
    env === "dev" ? (
      <p className="text-center text-[11px] text-fg-muted">
        Data tiruan:{" "}
        {providers.map((p, i) => (
          <span key={p.id}>
            {i > 0 && " · "}
            <button type="button" onClick={() => setProviderConfigured(p.id, !p.configured)} className="underline underline-offset-2 hover:text-fg">
              {p.configured ? `matikan ${p.label}` : `aktifkan ${p.label}`}
            </button>
          </span>
        ))}
        {" · "}
        <a href="?oauth=denied#/login" className="underline underline-offset-2 hover:text-fg">
          dibatalkan
        </a>
        {" · "}
        <a href="?oauth=unverified#/login" className="underline underline-offset-2 hover:text-fg">
          email belum terverifikasi
        </a>
      </p>
    ) : null;

  if (active.length === 0) {
    return (
      <div className="space-y-2">
        <p className="rounded-md bg-surface-muted px-3 py-2 text-center text-[11px] text-fg-muted">
          Masuk dengan Google atau GitHub belum diaktifkan. Superuser bisa mengisi client ID &amp; secret di Settings → Auth providers.
        </p>
        {devToggle}
      </div>
    );
  }

  return (
    <div className="space-y-2">
      <div className="flex items-center gap-3 text-[11px] text-fg-muted" aria-hidden="true">
        <span className="h-px flex-1 bg-border" />
        atau
        <span className="h-px flex-1 bg-border" />
      </div>
      <div className={active.length > 1 ? "grid grid-cols-2 gap-2" : "grid grid-cols-1 gap-2"}>
        {active.map((p) => {
          const Mark = MARK[p.id];
          return (
            <Button key={p.id} size="md" onClick={() => start(p.id)} disabled={disabled || pending !== null} aria-busy={pending === p.id} title={`Masuk dengan ${p.label}`}>
              {pending === p.id ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Mark />}
              {pending === p.id ? "Mengalihkan…" : p.label}
            </Button>
          );
        })}
      </div>
      <p role="status" className="sr-only">
        {pending ? `Mengalihkan ke ${providers.find((p) => p.id === pending)?.label}` : ""}
      </p>
      <p className="text-center text-[11px] text-fg-muted">Email terverifikasi dari provider harus sama dengan email superuser.</p>
      {devToggle}
    </div>
  );
}
