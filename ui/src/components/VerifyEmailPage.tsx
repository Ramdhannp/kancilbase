import { useEffect, useState, type FormEvent } from "react";
import { CheckCircle2, Loader2, MailCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthShell, Notice } from "@/components/AuthShell";
import { confirmVerification, fetchAccountMethods, goToLogin, requestVerification, type MailError } from "@/lib/accountAuth";
import { useQuery } from "@/lib/useApi";

type View = { kind: "checking" } | { kind: "verified"; email: string } | { kind: "failed"; message: string } | { kind: "no-token" };

/** Tujuan tautan verifikasi di email. Tanpa token atau token mati → tawarkan kirim ulang. */
export function VerifyEmailPage({ collection, token, initialEmail = "" }: { collection: string; token: string; initialEmail?: string }) {
  const methods = useQuery((signal) => fetchAccountMethods(collection, signal), [collection]);
  const [view, setView] = useState<View>(token ? { kind: "checking" } : { kind: "no-token" });
  const [email, setEmail] = useState(initialEmail);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [error, setError] = useState<MailError | null>(null);

  useEffect(() => {
    if (!token) {
      setView({ kind: "no-token" });
      return;
    }
    let alive = true;
    setView({ kind: "checking" });
    confirmVerification(collection, token).then((res) => {
      if (alive) setView(res.ok ? { kind: "verified", email: res.email } : { kind: "failed", message: res.error.message });
    });
    return () => {
      alive = false;
    };
  }, [collection, token]);

  async function resend(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(null);
    const res = await requestVerification(collection, email);
    setBusy(false);
    if (res.ok) setSent(true);
    else setError(res.error);
  }

  const smtpOff = methods.data?.emailEnabled === false || error?.code === "smtp_not_configured";

  const resendForm = (
    <form onSubmit={resend} noValidate className="space-y-3">
      {smtpOff ? (
        <Notice tone="danger" title="Email belum diatur di server ini">
          <p>Tautan verifikasi tidak bisa dikirim. Hubungi admin server.</p>
        </Notice>
      ) : sent ? (
        <Notice tone="success" title="Cek email kamu">
          <p>
            Jika <span className="font-mono">{email.trim().toLowerCase()}</span> terdaftar dan belum terverifikasi, tautan baru sudah dikirim (berlaku 24 jam).
          </p>
        </Notice>
      ) : (
        <>
          {error && (
            <Notice tone="danger" title={error.message}>
              {error.status === 429 && error.retryAfter && <p>Coba lagi dalam {error.retryAfter} detik.</p>}
            </Notice>
          )}
          <div className="space-y-1.5">
            <label htmlFor="verify-email" className="text-[13px] font-medium">
              Email akun
            </label>
            <Input id="verify-email" type="email" autoComplete="email" inputMode="email" value={email} onChange={(e) => setEmail(e.target.value)} className="h-9" placeholder="rani@contoh.id" aria-invalid={error?.field === "email"} />
          </div>
          <Button type="submit" variant="primary" size="md" className="w-full" disabled={busy}>
            {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <MailCheck aria-hidden="true" />}
            {busy ? "Mengirim…" : "Kirim ulang tautan verifikasi"}
          </Button>
        </>
      )}
    </form>
  );

  let body;
  if (view.kind === "checking") {
    body = (
      <p className="flex items-center justify-center gap-2 py-6 text-[13px] text-fg-muted" role="status">
        <Loader2 className="size-4 animate-spin" aria-hidden="true" />
        Memverifikasi email…
      </p>
    );
  } else if (view.kind === "verified") {
    body = (
      <div className="space-y-3">
        <Notice tone="success" title="Email terverifikasi">
          <p>
            <span className="font-mono">{view.email}</span> sudah terverifikasi. Kamu bisa menutup halaman ini atau masuk.
          </p>
        </Notice>
        <Button variant="primary" size="md" className="w-full" onClick={goToLogin}>
          <CheckCircle2 aria-hidden="true" />
          Ke halaman masuk
        </Button>
      </div>
    );
  } else {
    body = (
      <div className="space-y-4">
        <Notice tone={view.kind === "failed" ? "danger" : "info"} title={view.kind === "failed" ? view.message : "Tautan verifikasi tidak lengkap"}>
          {view.kind === "no-token" && <p>Buka tautan dari email verifikasi, atau minta tautan baru di bawah.</p>}
        </Notice>
        {resendForm}
      </div>
    );
  }

  return (
    <AuthShell title="Verifikasi email">
      <div className="rounded-lg border border-border bg-surface p-5 shadow-sm">{body}</div>
    </AuthShell>
  );
}
