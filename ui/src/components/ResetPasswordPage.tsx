import { useEffect, useRef, useState, type FormEvent } from "react";
import { Eye, EyeOff, KeyRound, Loader2, ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthShell, Notice } from "@/components/AuthShell";
import { DevMailbox } from "@/components/DevMailbox";
import { confirmPasswordReset, goToLogin, inspectToken, type TokenState } from "@/lib/accountAuth";
import { checkPassword, MIN_PASSWORD } from "@/lib/auth";
import { cn } from "@/lib/utils";

const BAR_TONE = ["bg-danger", "bg-danger", "bg-accent", "bg-primary", "bg-primary"];

const DEAD_LINK: Record<"expired" | "used" | "invalid", { title: string; body: string }> = {
  expired: { title: "Tautan sudah kedaluwarsa", body: "Tautan reset hanya berlaku 60 menit. Minta tautan baru." },
  used: { title: "Tautan sudah dipakai", body: "Setiap tautan hanya bisa dipakai sekali. Jika bukan kamu yang memakainya, minta tautan baru dan periksa akunmu." },
  invalid: { title: "Tautan tidak valid", body: "Tautan tidak lengkap atau salah salin. Buka lagi dari email, atau minta tautan baru." },
};

/** Buat password baru dari tautan di email. Token diperiksa dulu supaya tautan rusak langsung ketahuan. */
export function ResetPasswordPage({ env, token }: { env: "dev" | "production"; token: string }) {
  const [state, setState] = useState<TokenState | "checking">("checking");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [fields, setFields] = useState<Partial<Record<"password" | "confirm", string>>>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);
  const passwordRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    let alive = true;
    setState("checking");
    inspectToken("password_reset", token).then((s) => alive && setState(s));
    return () => {
      alive = false;
    };
  }, [token]);

  useEffect(() => {
    if (state !== "checking" && state.state === "valid") passwordRef.current?.focus();
  }, [state]);

  const email = state !== "checking" && state.state === "valid" ? state.email : "";
  const check = checkPassword(password, email);
  const mismatch = confirm.length > 0 && password !== confirm;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setFields({});
    setFormError(null);
    const res = await confirmPasswordReset(token, password, confirm);
    setBusy(false);
    if (res.ok) {
      setDone(res.email);
      return;
    }
    if (res.error.code === "invalid_token") {
      setState({ state: "expired" });
      return;
    }
    setFields(res.error.fields ?? {});
    setFormError(res.error.fields ? null : res.error.message);
    passwordRef.current?.focus();
  }

  let body;
  if (done) {
    body = (
      <div className="space-y-3">
        <Notice tone="success" title="Password berhasil diganti">
          <p>
            Password untuk <span className="font-mono">{done}</span> sudah diperbarui. Demi keamanan, semua sesi yang masih aktif di akun ini dikeluarkan.
          </p>
        </Notice>
        <Button variant="primary" size="md" className="w-full" onClick={goToLogin}>
          Masuk dengan password baru
        </Button>
      </div>
    );
  } else if (state === "checking") {
    body = (
      <p className="flex items-center justify-center gap-2 py-6 text-[13px] text-fg-muted" role="status">
        <Loader2 className="size-4 animate-spin" aria-hidden="true" />
        Memeriksa tautan…
      </p>
    );
  } else if (state.state !== "valid") {
    const dead = DEAD_LINK[state.state];
    body = (
      <div className="space-y-3">
        <Notice tone="danger" title={dead.title}>
          <p>{dead.body}</p>
        </Notice>
        <Button variant="primary" size="md" className="w-full" onClick={() => (window.location.hash = "#/auth/forgot")}>
          Minta tautan baru
        </Button>
      </div>
    );
  } else {
    body = (
      <form onSubmit={submit} noValidate className="space-y-4">
        <p className="rounded-md bg-surface-muted px-3 py-2 text-xs text-fg-muted">
          Akun: <span className="font-mono text-fg">{state.email}</span>
        </p>
        {formError && <Notice tone="danger" title={formError} />}
        <div className="space-y-1.5">
          <label htmlFor="reset-password" className="text-[13px] font-medium">
            Password baru
          </label>
          <div className="relative">
            <Input
              ref={passwordRef}
              id="reset-password"
              type={show ? "text" : "password"}
              autoComplete="new-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              aria-invalid={!!fields.password}
              aria-describedby="reset-password-help"
              className={cn("h-9 pr-9", fields.password && "border-danger")}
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
          <div id="reset-password-help" className="space-y-1">
            {password && (
              <div className="flex items-center gap-2">
                <div className="flex flex-1 gap-1" aria-hidden="true">
                  {[0, 1, 2, 3].map((i) => (
                    <span key={i} className={cn("h-1 flex-1 rounded-full", i < check.score ? BAR_TONE[check.score] : "bg-surface-muted")} />
                  ))}
                </div>
                <span className="w-20 text-right text-[11px] text-fg-muted">{check.label}</span>
              </div>
            )}
            {fields.password ? (
              <p className="text-xs text-danger">{fields.password}</p>
            ) : (
              <p className="text-xs text-fg-muted">{password && check.issues.length ? check.issues[0] : `Minimal ${MIN_PASSWORD} karakter.`}</p>
            )}
          </div>
        </div>
        <div className="space-y-1.5">
          <label htmlFor="reset-confirm" className="text-[13px] font-medium">
            Ulangi password
          </label>
          <Input
            id="reset-confirm"
            type={show ? "text" : "password"}
            autoComplete="new-password"
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
            aria-invalid={!!fields.confirm || mismatch}
            aria-describedby={fields.confirm || mismatch ? "reset-confirm-err" : undefined}
            className={cn("h-9", (fields.confirm || mismatch) && "border-danger")}
          />
          {(fields.confirm || mismatch) && (
            <p id="reset-confirm-err" className="text-xs text-danger">
              {fields.confirm ?? "Belum sama dengan password."}
            </p>
          )}
        </div>
        <Button type="submit" variant="primary" size="md" className="w-full" disabled={busy}>
          {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <ShieldCheck aria-hidden="true" />}
          {busy ? "Menyimpan…" : "Simpan password baru"}
        </Button>
        <p className="text-center text-xs text-fg-muted">Semua sesi aktif akun ini akan dikeluarkan setelah password diganti.</p>
      </form>
    );
  }

  return (
    <AuthShell env={env} title="Buat password baru" subtitle={<KeyRound className="mx-auto size-4" aria-hidden="true" />} footer={env === "dev" ? <DevMailbox /> : undefined}>
      <div className="rounded-lg border border-border bg-surface p-5 shadow-sm">{body}</div>
    </AuthShell>
  );
}
