import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { AlertTriangle, Eye, EyeOff, Info, Loader2, LogIn } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { authWithPassword, type AdminSession, type AuthError, type OAuthError } from "@/lib/auth";
import { cn } from "@/lib/utils";
import { OAuthButtons } from "@/components/OAuthButtons";
import { fetchAccountMethods } from "@/lib/accountAuth";
import { useQuery } from "@/lib/useApi";

interface LoginPageProps {
  onLogin: (session: AdminSession) => void;
  /** Pesan dari luar, mis. sesi kedaluwarsa. */
  reason?: string;
  /** Nama halaman yang dituju sebelum login; dibuka setelah masuk. */
  returnTo?: string | null;
  /** Galat dari callback OAuth2 (?error=…), sudah dibaca App dari URL. */
  oauthError?: OAuthError | null;
}

export function LoginPage({ onLogin, reason, returnTo, oauthError: initialOauthError }: LoginPageProps) {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<AuthError | null>(null);
  const [oauthError, setOauthError] = useState<OAuthError | null>(initialOauthError ?? null);
  const [capsLock, setCapsLock] = useState(false);
  const [lockedUntil, setLockedUntil] = useState<number | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());
  // Tautan daftar hanya muncul bila rule create collection `users` mengizinkan pendaftaran publik.
  const methods = useQuery((signal) => fetchAccountMethods("users", signal), []);
  const emailRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);

  const lockLeft = lockedUntil ? Math.max(0, Math.ceil((lockedUntil - nowMs) / 1000)) : 0;
  const locked = lockLeft > 0;

  useEffect(() => {
    emailRef.current?.focus();
  }, []);

  useEffect(() => {
    if (!lockedUntil) return;
    const t = window.setInterval(() => {
      const n = Date.now();
      setNowMs(n);
      if (n >= lockedUntil) {
        setLockedUntil(null);
        setError(null);
      }
    }, 500);
    return () => window.clearInterval(t);
  }, [lockedUntil]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || locked) return;
    setBusy(true);
    setError(null);
    setOauthError(null);
    const res = await authWithPassword(email, password);
    setBusy(false);
    if (res.ok) {
      onLogin(res.session);
      return;
    }
    setError(res.error);
    if (res.error.status === 429 && res.error.retryAfter) {
      setNowMs(Date.now());
      setLockedUntil(Date.now() + res.error.retryAfter * 1000);
    }
    if (res.error.fields?.email) emailRef.current?.focus();
    else if (res.error.status === 0 || res.error.status >= 500) {
      // Bukan salah isian: password dipertahankan supaya tinggal coba lagi.
      passwordRef.current?.focus();
    } else {
      // Password dikosongkan setelah ditolak, email dipertahankan.
      setPassword("");
      passwordRef.current?.focus();
    }
  }

  function onKey(e: KeyboardEvent<HTMLInputElement>) {
    setCapsLock(e.getModifierState("CapsLock"));
  }

  const fieldErr = error?.fields;

  return (
    <main className="grid min-h-full place-items-center bg-bg px-4 py-10">
      <div className="w-full max-w-sm space-y-5">
        <div className="flex flex-col items-center gap-2 text-center">
          <div className="grid size-11 place-items-center rounded-lg bg-primary font-mono text-lg font-bold text-on-primary">K</div>
          <h1 className="text-xl font-semibold">Masuk ke KancilBase</h1>
          <p className="text-[13px] text-fg-muted">Admin UI untuk superuser.</p>
          {returnTo && (
            <p className="rounded-md bg-surface-muted px-2.5 py-1 text-xs text-fg-muted">
              Setelah masuk, kamu kembali ke <span className="font-medium text-fg">{returnTo}</span>.
            </p>
          )}
        </div>

        <form onSubmit={submit} noValidate className="space-y-4 rounded-lg border border-border bg-surface p-5 shadow-sm" aria-describedby={error ? "login-error" : undefined}>
          {oauthError && !error && (
            <div role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger">
              <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              <p>{oauthError.message}</p>
            </div>
          )}
          {reason && !error && !oauthError && (
            <p className="flex gap-2 rounded-md bg-info-soft px-3 py-2 text-xs text-info">
              <Info className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              {reason}
            </p>
          )}
          {error && !error.fields && (
            <div id="login-error" role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger">
              <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              <div>
                <p className="font-semibold">{error.message}</p>
                {error.detail && <p>{error.detail}</p>}
                {error.status === 403 ? (
                  <p>
                    Butuh akses admin? Buat superuser lewat CLI di server: <code className="font-mono">kancil superuser create</code>
                  </p>
                ) : error.status === 0 || error.status >= 500 ? (
                  <p>Isian kamu tidak diubah; tekan Masuk untuk mencoba lagi.</p>
                ) : error.status === 429 ? (
                  locked ? null : <p>Silakan coba lagi.</p>
                ) : (
                  error.remainingAttempts !== undefined && error.remainingAttempts > 0 && <p>Sisa {error.remainingAttempts} percobaan sebelum dibatasi sementara.</p>
                )}
              </div>
            </div>
          )}

          <div className="space-y-1.5">
            <label htmlFor="login-email" className="text-[13px] font-medium">
              Email
            </label>
            <Input
              ref={emailRef}
              id="login-email"
              type="email"
              autoComplete="username"
              inputMode="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              aria-invalid={!!fieldErr?.email}
              aria-describedby={fieldErr?.email ? "login-email-err" : undefined}
              className={cn("h-9", fieldErr?.email && "border-danger")}
              placeholder="admin@contoh.id"
            />
            {fieldErr?.email && (
              <p id="login-email-err" className="text-xs text-danger">
                {fieldErr.email}
              </p>
            )}
          </div>

          <div className="space-y-1.5">
            <label htmlFor="login-password" className="text-[13px] font-medium">
              Password
            </label>
            <div className="relative">
              <Input
                ref={passwordRef}
                id="login-password"
                type={show ? "text" : "password"}
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                onKeyUp={onKey}
                onKeyDown={onKey}
                aria-invalid={!!fieldErr?.password}
                aria-describedby={fieldErr?.password ? "login-password-err" : capsLock ? "login-caps" : undefined}
                className={cn("h-9 pr-9", fieldErr?.password && "border-danger")}
              />
              <button
                type="button"
                onClick={() => setShow((s) => !s)}
                className="absolute inset-y-0 right-0 grid w-9 place-items-center text-fg-muted hover:text-fg"
                aria-label={show ? "Sembunyikan password" : "Tampilkan password"}
                aria-pressed={show}
              >
                {show ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
              </button>
            </div>
            {fieldErr?.password && (
              <p id="login-password-err" className="text-xs text-danger">
                {fieldErr.password}
              </p>
            )}
            {capsLock && (
              <p id="login-caps" className="text-xs text-accent">
                Caps Lock menyala.
              </p>
            )}
          </div>

          <Button type="submit" variant="primary" size="md" className="w-full" disabled={busy || locked}>
            {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <LogIn aria-hidden="true" />}
            {busy ? "Memeriksa…" : locked ? `Tunggu ${lockLeft} dtk` : "Masuk"}
          </Button>

          <OAuthButtons disabled={busy} />
        </form>

        <div className="space-y-2 text-center text-xs text-fg-muted">
          <p>
            <a href="#/auth/forgot?collection=_superusers" className="font-medium text-primary underline underline-offset-2">
              Lupa password?
            </a>{" "}
            Atau buat ulang lewat CLI di server: <code className="rounded-sm bg-surface-muted px-1 py-0.5 font-mono text-fg">kancil superuser create</code>
          </p>
          {methods.data?.signupOpen && (
            <p>
              Pengguna aplikasi?{" "}
              <a href="#/auth/register" className="font-medium text-primary underline underline-offset-2">
                Daftar akun
              </a>
            </p>
          )}
        </div>
      </div>
    </main>
  );
}
