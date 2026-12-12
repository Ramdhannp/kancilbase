import { useEffect, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Check, Eye, EyeOff, KeyRound, Loader2, ShieldCheck, Terminal } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { CopyButton } from "@/components/CopyButton";
import { checkPassword, createFirstSuperuser, MIN_PASSWORD, type AdminSession } from "@/lib/auth";
import { superuserCommand } from "@/data/instance";
import { cn } from "@/lib/utils";

const BAR_TONE = ["bg-danger", "bg-danger", "bg-accent", "bg-primary", "bg-primary"];

/** Langkah quickstart (PRD 4.1): target < 5 menit dari server menyala sampai data pertama. */
const STEPS = ["Server berjalan", "Buat superuser", "Buat collection", "Coba API"];
const TARGET_MIN = 5;

function QuickstartSteps() {
  return (
    <nav aria-label="Langkah mulai cepat" className="space-y-2">
      <ol className="flex items-center gap-1.5">
        {STEPS.map((step, i) => {
          const done = i === 0;
          const current = i === 1;
          return (
            <li key={step} className="flex flex-1 items-center gap-1.5" aria-current={current ? "step" : undefined}>
              <span
                className={cn(
                  "grid size-5 shrink-0 place-items-center rounded-full text-[10px] font-semibold",
                  done ? "bg-primary text-on-primary" : current ? "border-2 border-primary text-primary" : "bg-surface-muted text-fg-muted",
                )}
              >
                {done ? <Check className="size-3" aria-hidden="true" /> : i + 1}
              </span>
              <span className={cn("truncate text-[11px]", current ? "font-medium text-fg" : "text-fg-muted")}>{step}</span>
              {i < STEPS.length - 1 && <span className="h-px min-w-2 flex-1 bg-border" aria-hidden="true" />}
            </li>
          );
        })}
      </ol>
      <p className="text-center text-[11px] text-fg-muted">Target sampai data pertama &lt; {TARGET_MIN} menit</p>
    </nav>
  );
}

type Fields = Partial<Record<"email" | "password" | "confirm" | "setupToken", string>>;

interface SetupPageProps {
  /** Server memakai KANCIL_SETUP_TOKEN: token setup wajib diisi (GET /api/admin/setup). */
  tokenRequired: boolean;
  onDone: (session: AdminSession) => void;
  /** Setup sudah diselesaikan pihak lain (403 setup_done): kembali ke login. */
  onAlreadySetUp: (message: string) => void;
}

export function SetupPage({ tokenRequired, onDone, onAlreadySetUp }: SetupPageProps) {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [setupToken, setSetupToken] = useState("");
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [fields, setFields] = useState<Fields>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [touched, setTouched] = useState(false);
  const emailRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    emailRef.current?.focus();
  }, []);

  const cli = superuserCommand("serve");
  const check = checkPassword(password, email);
  const mismatch = confirm !== "" && confirm !== password;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setTouched(true);
    setFormError(null);
    setBusy(true);
    const res = await createFirstSuperuser(email, password, confirm, setupToken);
    setBusy(false);
    if (res.ok) return onDone(res.session);
    const err = res.error;
    if (err.code === "setup_done") return onAlreadySetUp(err.message);
    if (err.code === "setup_token_required" || err.code === "setup_token_invalid") {
      setFields({ setupToken: err.message });
      return;
    }
    setFields(err.fields ?? {});
    if (!err.fields) setFormError(err.message);
  }

  return (
    <main className="grid min-h-full place-items-center bg-bg px-4 py-10">
      <div className="w-full max-w-md space-y-5">
        <div className="flex flex-col items-center gap-2 text-center">
          <div className="grid size-11 place-items-center rounded-lg bg-primary font-mono text-lg font-bold text-on-primary">K</div>
          <h1 className="text-xl font-semibold">Selamat datang di KancilBase</h1>
          <p className="max-w-xs text-[13px] text-fg-muted">Belum ada superuser. Buat akun admin pertama untuk mulai mengelola collection.</p>
        </div>

        <QuickstartSteps />

        {!tokenRequired && (
          <div role="note" className="flex gap-2 rounded-md border border-accent/30 bg-accent-soft px-3 py-2 text-xs text-accent">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <p>
              Siapa pun yang membuka halaman ini lebih dulu bisa menjadi superuser. Bila server sudah bisa diakses publik, isi <code className="font-mono">KANCIL_SETUP_TOKEN</code> di
              server atau buat superuser lewat CLI di bawah.
            </p>
          </div>
        )}

        <form onSubmit={submit} noValidate className="space-y-4 rounded-lg border border-border bg-surface p-5 shadow-sm">
          {formError && (
            <div role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger">
              <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              <p>{formError}</p>
            </div>
          )}
          {tokenRequired && (
            <div className="space-y-1.5">
              <label htmlFor="setup-token" className="flex items-center gap-1.5 text-[13px] font-medium">
                <KeyRound className="size-3.5" aria-hidden="true" />
                Token setup
              </label>
              <Input
                id="setup-token"
                type="password"
                autoComplete="off"
                value={setupToken}
                onChange={(e) => setSetupToken(e.target.value)}
                aria-invalid={!!fields.setupToken}
                aria-describedby="setup-token-help"
                className={cn("h-9 font-mono", fields.setupToken && "border-danger")}
              />
              <p id="setup-token-help" className={cn("text-xs", fields.setupToken ? "text-danger" : "text-fg-muted")}>
                {fields.setupToken ?? "Server ini meminta token setup: nilai KANCIL_SETUP_TOKEN di environment server."}
              </p>
            </div>
          )}
          <div className="space-y-1.5">
            <label htmlFor="setup-email" className="text-[13px] font-medium">
              Email superuser
            </label>
            <Input
              ref={emailRef}
              id="setup-email"
              type="email"
              autoComplete="username"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              aria-invalid={!!fields.email}
              aria-describedby={fields.email ? "setup-email-err" : undefined}
              className={cn("h-9", fields.email && "border-danger")}
              placeholder="kamu@perusahaan.id"
            />
            {fields.email && (
              <p id="setup-email-err" className="text-xs text-danger">
                {fields.email}
              </p>
            )}
          </div>

          <div className="space-y-1.5">
            <label htmlFor="setup-password" className="text-[13px] font-medium">
              Password
            </label>
            <div className="relative">
              <Input
                id="setup-password"
                type={show ? "text" : "password"}
                autoComplete="new-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                aria-invalid={!!fields.password}
                aria-describedby="setup-password-help"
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
            <div id="setup-password-help" className="space-y-1">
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
                <p className="text-xs text-fg-muted">
                  {password && check.issues.length ? check.issues[0] : `Minimal ${MIN_PASSWORD} karakter. Disimpan sebagai hash argon2id.`}
                </p>
              )}
            </div>
          </div>

          <div className="space-y-1.5">
            <label htmlFor="setup-confirm" className="text-[13px] font-medium">
              Ulangi password
            </label>
            <Input
              id="setup-confirm"
              type={show ? "text" : "password"}
              autoComplete="new-password"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
              aria-invalid={!!fields.confirm || mismatch}
              aria-describedby={fields.confirm || mismatch ? "setup-confirm-err" : undefined}
              className={cn("h-9", (fields.confirm || (touched && mismatch)) && "border-danger")}
            />
            {(fields.confirm || mismatch) && (
              <p id="setup-confirm-err" className="text-xs text-danger">
                {fields.confirm ?? "Belum sama dengan password."}
              </p>
            )}
          </div>

          <Button type="submit" variant="primary" size="md" className="w-full" disabled={busy}>
            {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <ShieldCheck aria-hidden="true" />}
            {busy ? "Membuat superuser…" : "Buat superuser & masuk"}
          </Button>
          <p className="text-center text-xs text-fg-muted">Halaman ini otomatis nonaktif setelah superuser pertama dibuat.</p>
        </form>

        <div className="space-y-1.5 rounded-lg border border-border bg-surface p-4 text-xs">
          <p className="flex items-center gap-1.5 font-medium">
            <Terminal className="size-3.5" aria-hidden="true" />
            Atau lewat CLI di server
          </p>
          <div className="flex items-center gap-2 rounded-md bg-sidebar px-3 py-2">
            <code className="min-w-0 flex-1 break-all font-mono text-sidebar-text">
              {cli}
            </code>
            <CopyButton text={cli} className="text-sidebar-text" />
          </div>
          <p className="text-fg-muted">
            Password diminta secara interaktif, jadi tidak tersimpan di riwayat shell. Muat ulang
            halaman ini setelahnya.
          </p>
        </div>
      </div>
    </main>
  );
}
