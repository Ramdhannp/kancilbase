import { useEffect, useRef, useState, type FormEvent } from "react";
import { ArrowLeft, Loader2, Mail } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthShell, Notice } from "@/components/AuthShell";
import { DevMailbox } from "@/components/DevMailbox";
import { goToLogin, requestPasswordReset, smtpConfigured, TOKEN_TTL_MS, type MailError } from "@/lib/accountAuth";
import { superuserCommand } from "@/data/instance";
import { cn } from "@/lib/utils";

const RESEND_AFTER_S = 60;

/** Minta tautan reset password. Respons sama untuk email yang terdaftar maupun tidak. */
export function ForgotPasswordPage({ env, initialEmail = "" }: { env: "dev" | "production"; initialEmail?: string }) {
  const [email, setEmail] = useState(initialEmail);
  const [busy, setBusy] = useState(false);
  const [sentTo, setSentTo] = useState<string | null>(null);
  const [error, setError] = useState<MailError | null>(null);
  // Kunci kirim: setelah berhasil hanya berlaku untuk alamat yang sama (email: alamatnya); setelah 429 berlaku untuk semua (email: null).
  const [lock, setLock] = useState<{ until: number; email: string | null } | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const emailRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    emailRef.current?.focus();
  }, []);

  useEffect(() => {
    if (!lock) return;
    const t = window.setInterval(() => setNowMs(Date.now()), 500);
    return () => window.clearInterval(t);
  }, [lock]);

  const typed = email.trim().toLowerCase();
  const left = lock && (lock.email === null || lock.email === typed) ? Math.max(0, Math.ceil((lock.until - nowMs) / 1000)) : 0;

  async function submit(e?: FormEvent) {
    e?.preventDefault();
    if (busy || left > 0) return;
    setBusy(true);
    setError(null);
    let res: Awaited<ReturnType<typeof requestPasswordReset>>;
    try {
      res = await requestPasswordReset(email);
    } catch {
      res = { ok: false, error: { status: 503, message: "Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi." } };
    }
    setBusy(false);
    const now = Date.now();
    if (res.ok) {
      setSentTo(typed);
      setNowMs(now);
      setLock({ until: now + RESEND_AFTER_S * 1000, email: typed });
      return;
    }
    setError(res.error);
    if (res.error.status === 429 && res.error.retryAfter) {
      setNowMs(now);
      setLock({ until: now + res.error.retryAfter * 1000, email: null });
    }
    if (res.error.field === "email") emailRef.current?.focus();
  }

  const smtpOff = !smtpConfigured() || error?.code === "smtp_not_configured";
  const fieldError = error?.field === "email" ? error.message : null;
  const minutes = TOKEN_TTL_MS.password_reset / 60000;

  return (
    <AuthShell
      env={env}
      title="Lupa password"
      subtitle="Kami kirim tautan untuk membuat password baru."
      footer={
        <>
          <a href="#/login" onClick={(e) => { e.preventDefault(); goToLogin(); }} className="inline-flex items-center gap-1 underline underline-offset-2 hover:text-fg">
            <ArrowLeft className="size-3" aria-hidden="true" />
            Kembali ke halaman masuk
          </a>
          {env === "dev" && <DevMailbox />}
        </>
      }
    >
      <div className="space-y-4 rounded-lg border border-border bg-surface p-5 shadow-sm">
        {smtpOff ? (
          <div className="space-y-3">
            <Notice tone="danger" title="Email belum diatur di server ini">
              <p>Tautan reset tidak bisa dikirim. Atur SMTP di environment server, lalu coba lagi.</p>
            </Notice>
            <div className="space-y-1.5 text-xs">
              <p className="font-medium">Sementara itu, buat ulang password lewat CLI di server:</p>
              <code className="block break-all rounded-md bg-sidebar px-3 py-2 font-mono text-sidebar-text">{superuserCommand("serve")}</code>
            </div>
          </div>
        ) : sentTo ? (
          <div className="space-y-3">
            <Notice tone="success" title="Cek email kamu">
              <p>
                Jika <span className="font-mono">{sentTo}</span> terdaftar, tautan reset sudah dikirim dan berlaku {minutes} menit. Periksa juga folder spam.
              </p>
            </Notice>
            {error && <Notice tone="danger" title={error.message}>{error.status === 429 && <p>{left > 0 ? `Coba lagi dalam ${left} detik.` : "Silakan coba lagi."}</p>}</Notice>}
            <Button variant="outline" size="md" className="w-full" disabled={busy || left > 0} onClick={() => submit()}>
              {busy && <Loader2 className="animate-spin" aria-hidden="true" />}
              {left > 0 ? `Kirim ulang dalam ${left} dtk` : "Kirim ulang"}
            </Button>
            <button type="button" onClick={() => { setSentTo(null); setError(null); }} className="block w-full text-center text-xs text-fg-muted underline underline-offset-2 hover:text-fg">
              Pakai email lain
            </button>
          </div>
        ) : (
          <form onSubmit={submit} noValidate className="space-y-4" aria-describedby={error && !fieldError ? "forgot-error" : undefined}>
            {error && !fieldError && (
              <div id="forgot-error">
                <Notice tone="danger" title={error.message}>
                  {error.status === 429 && <p>{left > 0 ? `Coba lagi dalam ${left} detik.` : "Silakan coba lagi."}</p>}
                </Notice>
              </div>
            )}
            <div className="space-y-1.5">
              <label htmlFor="forgot-email" className="text-[13px] font-medium">
                Email akun
              </label>
              <Input
                ref={emailRef}
                id="forgot-email"
                type="email"
                autoComplete="email"
                inputMode="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                aria-invalid={!!fieldError}
                aria-describedby={fieldError ? "forgot-email-err" : "forgot-email-help"}
                className={cn("h-9", fieldError && "border-danger")}
                placeholder="admin@contoh.id"
              />
              {fieldError ? (
                <p id="forgot-email-err" className="text-xs text-danger">
                  {fieldError}
                </p>
              ) : (
                <p id="forgot-email-help" className="text-xs text-fg-muted">
                  Pesan yang sama tampil untuk email yang terdaftar maupun tidak.
                </p>
              )}
            </div>
            <Button type="submit" variant="primary" size="md" className="w-full" disabled={busy || left > 0}>
              {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Mail aria-hidden="true" />}
              {busy ? "Mengirim…" : left > 0 ? `Tunggu ${left} dtk` : "Kirim tautan reset"}
            </Button>
          </form>
        )}
      </div>
    </AuthShell>
  );
}
