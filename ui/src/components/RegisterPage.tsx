import { useRef, useState, type FocusEvent, type FormEvent, type ReactElement } from "react";
import { Eye, EyeOff, Loader2, Lock, MailCheck, UserPlus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthShell, Notice } from "@/components/AuthShell";
import { PasswordMeter } from "@/components/PasswordMeter";
import { fetchAccountMethods, goToLogin, NAME_MAX, signUp, validateSignup, type SignupField, type SignupFields, type SignupResult } from "@/lib/accountAuth";
import { useQuery } from "@/lib/useApi";
import { checkPassword } from "@/lib/auth";
import { cn } from "@/lib/utils";

const ORDER: SignupField[] = ["name", "email", "password", "confirm"];

type Done = Extract<SignupResult, { ok: true }>;

/** Formulir daftar akun `users`: validasi saat blur dan saat kirim, galat dari server per field, status pendaftaran ditutup. */
export function RegisterPage({ collection }: { collection: string }) {
  const methods = useQuery((signal) => fetchAccountMethods(collection, signal), [collection]);
  const [v, setV] = useState({ name: "", email: "", password: "", confirm: "" });
  const [touched, setTouched] = useState<Partial<Record<SignupField, boolean>>>({});
  const [server, setServer] = useState<SignupFields>({});
  const [formError, setFormError] = useState<{ message: string; retryAfter?: number } | null>(null);
  const [closed, setClosed] = useState(false);
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<Done | null>(null);
  const refs = {
    name: useRef<HTMLInputElement>(null),
    email: useRef<HTMLInputElement>(null),
    password: useRef<HTMLInputElement>(null),
    confirm: useRef<HTMLInputElement>(null),
  };

  const local = validateSignup(v);
  const shown = (f: SignupField) => server[f] ?? (touched[f] ? local[f] : undefined);
  const check = checkPassword(v.password, v.email);

  function set(f: SignupField, value: string) {
    setV((cur) => ({ ...cur, [f]: value }));
    // Galat dari server hilang begitu field-nya diubah.
    if (server[f]) setServer((cur) => ({ ...cur, [f]: undefined }));
    // Mengubah password mengubah arti konfirmasi.
    if (f === "password" && server.confirm) setServer((cur) => ({ ...cur, confirm: undefined }));
  }

  const blur = (f: SignupField) => (_: FocusEvent) => setTouched((t) => ({ ...t, [f]: true }));

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setTouched({ name: true, email: true, password: true, confirm: true });
    setFormError(null);
    const first = ORDER.find((f) => local[f]);
    if (first) {
      refs[first].current?.focus();
      return;
    }
    setBusy(true);
    const res: SignupResult = await signUp(collection, v, methods.data?.emailEnabled ?? false);
    setBusy(false);
    if (res.ok) {
      setDone(res);
      return;
    }
    if (res.error.code === "signup_closed") {
      setClosed(true);
      return;
    }
    if (res.error.fields) {
      setServer(res.error.fields);
      const bad = ORDER.find((f) => res.error.fields?.[f]);
      if (bad) refs[bad].current?.focus();
    } else setFormError({ message: res.error.message, retryAfter: res.error.retryAfter });
  }

  function field(f: SignupField, label: string, input: ReactElement, help?: string) {
    const err = shown(f);
    return (
      <div className="space-y-1.5">
        <label htmlFor={`reg-${f}`} className="text-[13px] font-medium">
          {label}
        </label>
        {input}
        {err ? (
          <p id={`reg-${f}-err`} className="text-xs text-danger">
            {err}
          </p>
        ) : (
          help && <p className="text-xs text-fg-muted">{help}</p>
        )}
      </div>
    );
  }

  const inputProps = (f: SignupField) => ({
    id: `reg-${f}`,
    ref: refs[f],
    value: v[f],
    onChange: (e: { target: { value: string } }) => set(f, e.target.value),
    onBlur: blur(f),
    "aria-invalid": !!shown(f),
    "aria-describedby": shown(f) ? `reg-${f}-err` : undefined,
    className: cn("h-9", shown(f) && "border-danger"),
  });

  const footer = (
    <>
      <p>
        Sudah punya akun?{" "}
        <a href="#/login" onClick={(e) => { e.preventDefault(); goToLogin(); }} className="font-medium text-primary underline underline-offset-2">
          Masuk
        </a>
      </p>
    </>
  );

  let body;
  if (done) {
    body = (
      <div className="space-y-3">
        <Notice tone="success" title={`Akun dibuat, ${done.user.name}`}>
          <p>
            <span className="font-mono">{done.user.email}</span> sudah terdaftar.
          </p>
        </Notice>
        {done.verification === "sent" ? (
          <Notice tone="info" title="Verifikasi email kamu">
            <p className="flex items-start gap-1.5">
              <MailCheck className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              Tautan verifikasi sudah dikirim dan berlaku 24 jam. Akun bisa dipakai setelah email terverifikasi.
            </p>
          </Notice>
        ) : (
          <Notice tone="danger" title="Email verifikasi tidak terkirim">
            <p>Email belum diatur di server ini, jadi akun belum bisa diverifikasi lewat tautan. Hubungi admin server.</p>
          </Notice>
        )}
        <p className="text-xs text-fg-muted">Area admin hanya untuk superuser; akun ini dipakai oleh aplikasi yang memakai KancilBase.</p>
        <Button variant="primary" size="md" className="w-full" onClick={goToLogin}>
          Ke halaman masuk
        </Button>
      </div>
    );
  } else if (methods.loading && !methods.data) {
    body = (
      <p className="flex items-center justify-center gap-2 py-6 text-[13px] text-fg-muted" role="status">
        <Loader2 className="size-4 animate-spin" aria-hidden="true" />
        Memeriksa pendaftaran…
      </p>
    );
  } else if (closed || methods.data?.signupOpen === false) {
    body = (
      <div className="space-y-3">
        <Notice tone="info" title="Pendaftaran ditutup">
          <p className="flex items-start gap-1.5">
            <Lock className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            Rule create collection <span className="font-mono">{collection}</span> tidak publik, jadi akun baru hanya dibuat oleh admin.
          </p>
        </Notice>
        <Button variant="outline" size="md" className="w-full" onClick={goToLogin}>
          Kembali ke halaman masuk
        </Button>
      </div>
    );
  } else {
    body = (
      <form onSubmit={submit} noValidate className="space-y-4">
        {formError && (
          <Notice tone="danger" title={formError.message}>
            {formError.retryAfter && <p>Coba lagi dalam {formError.retryAfter} detik.</p>}
          </Notice>
        )}
        {field("name", "Nama", <Input {...inputProps("name")} type="text" autoComplete="name" maxLength={NAME_MAX + 20} placeholder="Rani Putri" />)}
        {field("email", "Email", <Input {...inputProps("email")} type="email" autoComplete="email" inputMode="email" placeholder="rani@contoh.id" />, "Dipakai untuk masuk dan verifikasi.")}
        <div className="space-y-1.5">
          <label htmlFor="reg-password" className="text-[13px] font-medium">
            Password
          </label>
          <div className="relative">
            <Input {...inputProps("password")} type={show ? "text" : "password"} autoComplete="new-password" className={cn("h-9 pr-9", shown("password") && "border-danger")} aria-describedby="reg-password-help" />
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
          <PasswordMeter id="reg-password-help" password={v.password} check={check} error={shown("password")} />
        </div>
        {field("confirm", "Ulangi password", <Input {...inputProps("confirm")} type={show ? "text" : "password"} autoComplete="new-password" />)}
        <Button type="submit" variant="primary" size="md" className="w-full" disabled={busy}>
          {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <UserPlus aria-hidden="true" />}
          {busy ? "Mendaftar…" : "Daftar"}
        </Button>
      </form>
    );
  }

  return (
    <AuthShell title="Buat akun" subtitle="Daftar untuk memakai aplikasi ini." footer={footer}>
      <div className="rounded-lg border border-border bg-surface p-5 shadow-sm">{body}</div>
    </AuthShell>
  );
}
