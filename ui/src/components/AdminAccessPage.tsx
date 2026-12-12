import { useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, ChevronDown, KeyRound, Loader2, LogOut, Menu, Monitor, Plus, RefreshCw, ShieldAlert, Smartphone, Trash2, UserCog } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { PasswordMeter } from "@/components/PasswordMeter";
import { addAdmin, describeDevice, listAdmins, listSessions, relativeTime, removeAdmin, revokeSessions, updateMe, type AdminAccount, type AdminFields } from "@/lib/adminAccess";
import { checkPassword, type AdminSession } from "@/lib/auth";
import { isApiError } from "@/lib/http";
import { getSession, setSession } from "@/lib/sessionStore";
import { useQuery } from "@/lib/useApi";

interface AdminAccessPageProps {
  session: AdminSession;
  env: "dev" | "production";
  onOpenMenu: () => void;
  onNotice: (message: string) => void;
  /** Superuser yang sedang masuk menghapus akunnya sendiri: sesi berakhir. */
  onSelfRemoved: () => void;
}

const fmtDate = (iso: string) => new Date(iso).toLocaleDateString("id-ID", { day: "numeric", month: "short", year: "numeric" });

export function AdminAccessPage({ session, env, onOpenMenu, onNotice, onSelfRemoved }: AdminAccessPageProps) {
  const adminsQ = useQuery((signal) => listAdmins(signal), []);
  const [openId, setOpenId] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<AdminAccount | null>(null);
  const [editingMe, setEditingMe] = useState(false);

  const admins = adminsQ.data ?? [];
  const onlyOne = admins.length <= 1;
  const me = admins.find((a) => a.current);

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold">Akses Admin</h1>
          <p className="text-xs text-fg-muted">Superuser yang boleh membuka Admin UI dan sesi aktif mereka.</p>
        </div>
        <Button variant="primary" size="md" onClick={() => setAdding(true)} aria-label="Tambah superuser">
          <Plus aria-hidden="true" />
          <span className="hidden sm:inline">Tambah superuser</span>
        </Button>
      </header>

      <div className="flex-1 overflow-y-auto">
        <div className="mx-auto max-w-4xl space-y-4 px-4 py-6">
          <p className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
            <ShieldAlert className="mt-px size-4 shrink-0" aria-hidden="true" />
            <span>
              Superuser melewati semua aturan akses collection dan bisa mengubah skema. Tambahkan hanya orang yang memang mengelola server ini. Dari terminal:{" "}
              <code className="rounded-sm bg-surface px-1 py-0.5 font-mono text-fg">kancil superuser create email@contoh.id</code>
            </span>
          </p>

          <section aria-labelledby="me-title" className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-surface px-4 py-3">
            <div className="min-w-0 flex-1 basis-56">
              <h2 id="me-title" className="text-sm font-semibold">
                Akun saya
              </h2>
              <p className="break-all text-xs text-fg-muted">{session.record.email}</p>
            </div>
            <Button onClick={() => setEditingMe(true)}>
              <KeyRound aria-hidden="true" />
              Ubah email atau password
            </Button>
          </section>

          {adminsQ.error && !adminsQ.data ? (
            <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
              <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="flex-1">Daftar superuser tidak bisa dimuat: {adminsQ.error.message}</span>
              <Button size="sm" onClick={adminsQ.reload}>
                <RefreshCw aria-hidden="true" />
                Coba lagi
              </Button>
            </div>
          ) : (
            <section aria-labelledby="admins-title" className="rounded-lg border border-border bg-surface">
              <h2 id="admins-title" className="flex items-center gap-2 border-b border-border px-4 py-3 text-sm font-semibold">
                <UserCog className="size-4 text-primary" aria-hidden="true" />
                Superuser <span className="font-mono text-xs font-normal text-fg-muted">{adminsQ.data ? admins.length : "…"}</span>
              </h2>
              {!adminsQ.data ? (
                <p className="flex items-center gap-2 px-4 py-4 text-xs text-fg-muted" role="status">
                  <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                  Memuat superuser…
                </p>
              ) : (
                <ul className="divide-y divide-border">
                  {admins.map((a) => (
                    <AdminRow key={a.id} account={a} open={openId === a.id} onToggle={() => setOpenId(openId === a.id ? null : a.id)} onRemove={() => setRemoving(a)} onNotice={onNotice} />
                  ))}
                </ul>
              )}
            </section>
          )}
          {env === "production" && <p className="text-xs text-fg-muted">Setiap perubahan di sini tercatat di log audit server.</p>}
        </div>
      </div>

      <AddAdminDialog
        open={adding}
        onClose={() => setAdding(false)}
        onAdded={(email) => {
          setAdding(false);
          adminsQ.reload();
          onNotice(`${email} sekarang superuser.`);
        }}
      />
      <RemoveAdminDialog
        account={removing}
        self={!!removing?.current}
        onlyOne={onlyOne}
        onClose={() => setRemoving(null)}
        onRemoved={(email, self) => {
          setRemoving(null);
          if (self) onSelfRemoved();
          else {
            adminsQ.reload();
            onNotice(`${email} dihapus dari superuser.`);
          }
        }}
      />
      <AccountDialog
        open={editingMe}
        currentEmail={me?.email ?? session.record.email}
        onClose={() => setEditingMe(false)}
        onDone={(msg) => {
          setEditingMe(false);
          adminsQ.reload();
          onNotice(msg);
        }}
      />
    </main>
  );
}

function AdminRow({ account, open, onToggle, onRemove, onNotice }: { account: AdminAccount; open: boolean; onToggle: () => void; onRemove: () => void; onNotice: (m: string) => void }) {
  const panelId = useId();
  const self = account.current;
  const sessionsQ = useQuery((signal) => listSessions(account.id, signal), [account.id], { enabled: open });
  const sessions = sessionsQ.data ?? [];
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const revocable = sessions.filter((s) => !s.current);

  async function revoke(ids: string[]) {
    if (busy || ids.length === 0) return;
    setBusy(true);
    setFailure("");
    try {
      const n = await revokeSessions(ids);
      onNotice(n === 1 ? "1 sesi dikeluarkan." : `${n} sesi dikeluarkan.`);
    } catch (e) {
      setFailure(e instanceof Error ? e.message : "Sesi tidak bisa dikeluarkan.");
    } finally {
      setBusy(false);
      sessionsQ.reload();
    }
  }

  return (
    <li>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
        <div className="min-w-0 flex-1 basis-56">
          <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
            <span className="break-all">{account.email}</span>
            {self && <Badge tone="primary">Kamu</Badge>}
          </p>
          <p className="text-xs text-fg-muted">
            <span className="font-mono">{account.id}</span> · dibuat {fmtDate(account.createdAt)}
          </p>
        </div>
        <Button variant="ghost" onClick={onToggle} aria-expanded={open} aria-controls={panelId}>
          {open && sessionsQ.data ? `${sessions.length} sesi aktif` : "Sesi aktif"}
          <ChevronDown className={open ? "rotate-180 transition-transform" : "transition-transform"} aria-hidden="true" />
        </Button>
        <Button size="icon" variant="ghost" onClick={onRemove} aria-label={`Hapus superuser ${account.email}`} title="Hapus superuser" className="hover:text-danger">
          <Trash2 aria-hidden="true" />
        </Button>
      </div>
      {open && (
        <div id={panelId} className="space-y-2 border-t border-border bg-surface-muted/50 px-4 py-3">
          {sessionsQ.error && !sessionsQ.data ? (
            <p className="flex flex-wrap items-center gap-2 text-xs text-danger" role="alert">
              Sesi tidak bisa dimuat: {sessionsQ.error.message}
              <Button size="sm" onClick={sessionsQ.reload}>
                Coba lagi
              </Button>
            </p>
          ) : !sessionsQ.data ? (
            <p className="flex items-center gap-2 text-xs text-fg-muted" role="status">
              <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
              Memuat sesi…
            </p>
          ) : sessions.length === 0 ? (
            <p className="text-xs text-fg-muted">Tidak ada sesi aktif.</p>
          ) : (
            <ul className="space-y-1.5">
              {sessions.map((s) => {
                const device = describeDevice(s.userAgent);
                const Icon = /iOS|Android/.test(device) ? Smartphone : Monitor;
                return (
                  <li key={s.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-border bg-surface px-3 py-2">
                    <Icon className="size-4 shrink-0 text-fg-muted" aria-hidden="true" />
                    <div className="min-w-0 flex-1 basis-40">
                      <p className="flex flex-wrap items-center gap-2 text-[13px] font-medium">
                        {device}
                        {s.current && <Badge tone="info">Perangkat ini</Badge>}
                      </p>
                      <p className="text-xs text-fg-muted">
                        <span className="font-mono">{s.ip || "—"}</span> · aktif {relativeTime(s.lastActiveAt)} · masuk {relativeTime(s.createdAt)}
                      </p>
                    </div>
                    {!s.current && (
                      <Button size="sm" onClick={() => void revoke([s.id])} disabled={busy} aria-label={`Keluarkan sesi ${device} milik ${account.email}`}>
                        <LogOut aria-hidden="true" />
                        Keluarkan
                      </Button>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
          {failure && (
            <p className="text-xs text-danger" role="alert">
              {failure}
            </p>
          )}
          {revocable.length > 1 || (revocable.length === 1 && !self) ? (
            <Button size="sm" variant="outline" onClick={() => void revoke(revocable.map((s) => s.id))} disabled={busy}>
              <LogOut aria-hidden="true" />
              {self ? "Keluarkan semua sesi lain" : "Keluarkan semua sesi"}
            </Button>
          ) : null}
        </div>
      )}
    </li>
  );
}

function AddAdminDialog({ open, onClose, onAdded }: { open: boolean; onClose: () => void; onAdded: (email: string) => void }) {
  return (
    <Dialog open={open} onClose={onClose} labelledBy="add-admin-title" className="max-w-md">
      {open && <AddAdminForm onCancel={onClose} onAdded={onAdded} />}
    </Dialog>
  );
}

function AddAdminForm({ onCancel, onAdded }: { onCancel: () => void; onAdded: (email: string) => void }) {
  const id = useId();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [fields, setFields] = useState<AdminFields>({});
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState("");
  const refs = { email: useRef<HTMLInputElement>(null), password: useRef<HTMLInputElement>(null), confirm: useRef<HTMLInputElement>(null) };
  const check = checkPassword(password, email);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setFormError("");
    setFields({});
    let res;
    try {
      res = await addAdmin(email, password, confirm);
    } catch {
      setBusy(false);
      setFormError("Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi.");
      return;
    }
    setBusy(false);
    if (res.ok) return onAdded(res.account.email);
    if (res.error.fields) {
      setFields(res.error.fields);
      const bad = (["email", "password", "confirm"] as const).find((f) => res.error.fields?.[f]);
      if (bad) refs[bad].current?.focus();
    } else setFormError(res.error.message);
  }

  const err = (f: keyof AdminFields) =>
    fields[f] ? (
      <p id={`${id}-${f}-err`} className="text-xs text-danger">
        {fields[f]}
      </p>
    ) : null;

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader id="add-admin-title" title="Tambah superuser" description="Akun ini bisa masuk ke Admin UI dengan email dan password di bawah." onClose={onCancel} />
      <DialogBody>
        {formError && (
          <div role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <p>{formError}</p>
          </div>
        )}
        <div className="space-y-1.5">
          <label htmlFor={`${id}-email`} className="text-[13px] font-medium">
            Email
          </label>
          <Input ref={refs.email} id={`${id}-email`} type="email" autoFocus autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} aria-invalid={!!fields.email} aria-describedby={fields.email ? `${id}-email-err` : undefined} className="h-9" />
          {err("email")}
        </div>
        <div className="space-y-1.5">
          <label htmlFor={`${id}-password`} className="text-[13px] font-medium">
            Password
          </label>
          <Input ref={refs.password} id={`${id}-password`} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} aria-invalid={!!fields.password} aria-describedby={`${id}-pw-help`} className="h-9" />
          <PasswordMeter id={`${id}-pw-help`} password={password} check={check} error={fields.password} />
        </div>
        <div className="space-y-1.5">
          <label htmlFor={`${id}-confirm`} className="text-[13px] font-medium">
            Ulangi password
          </label>
          <Input ref={refs.confirm} id={`${id}-confirm`} type="password" autoComplete="new-password" value={confirm} onChange={(e) => setConfirm(e.target.value)} aria-invalid={!!fields.confirm} aria-describedby={fields.confirm ? `${id}-confirm-err` : undefined} className="h-9" />
          {err("confirm")}
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel} disabled={busy}>
          Batal
        </Button>
        <Button type="submit" variant="primary" disabled={busy}>
          {busy && <Loader2 className="animate-spin" aria-hidden="true" />}
          {busy ? "Menambahkan…" : "Tambah superuser"}
        </Button>
      </DialogFooter>
    </form>
  );
}

function RemoveAdminDialog({
  account,
  self,
  onlyOne,
  onClose,
  onRemoved,
}: {
  account: AdminAccount | null;
  self: boolean;
  onlyOne: boolean;
  onClose: () => void;
  onRemoved: (email: string, self: boolean) => void;
}) {
  return (
    <Dialog open={!!account} onClose={onClose} labelledBy="remove-admin-title" className="max-w-md">
      {account && <RemoveAdminForm key={account.id} account={account} self={self} onlyOne={onlyOne} onCancel={onClose} onRemoved={onRemoved} />}
    </Dialog>
  );
}

function RemoveAdminForm({ account, self, onlyOne, onCancel, onRemoved }: { account: AdminAccount; self: boolean; onlyOne: boolean; onCancel: () => void; onRemoved: (email: string, self: boolean) => void }) {
  const inputId = useId();
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const canDelete = !onlyOne && text === account.email && !busy;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!canDelete) return;
    setBusy(true);
    setError("");
    try {
      const res = await removeAdmin(account.id);
      if (res.ok) onRemoved(account.email, self);
      else setError(res.error.message);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Superuser tidak bisa dihapus.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit}>
      <DialogHeader id="remove-admin-title" title={<>Hapus superuser <span className="break-all font-mono text-sm">{account.email}</span>?</>} description="Semua sesi akun ini ikut dikeluarkan." onClose={onCancel} />
      <DialogBody>
        {onlyOne ? (
          <div role="alert" className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
            <ShieldAlert className="mt-px size-4 shrink-0" aria-hidden="true" />
            <p>Ini superuser terakhir. Menghapusnya membuat instance tanpa admin; tambahkan superuser lain lebih dulu.</p>
          </div>
        ) : (
          <div className="flex gap-2.5 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
            <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
            <p>{self ? "Ini akunmu sendiri: kamu langsung keluar dari Admin UI dan tidak bisa masuk lagi dengan akun ini." : "Akun ini tidak bisa lagi masuk ke Admin UI. Data collection tidak terpengaruh."}</p>
          </div>
        )}
        {error && (
          <p role="alert" className="text-xs text-danger">
            {error}
          </p>
        )}
        <div className="space-y-1.5">
          <label htmlFor={inputId} className="text-[13px]">
            Ketik <span className="font-mono font-semibold">{account.email}</span> untuk konfirmasi
          </label>
          <Input id={inputId} value={text} onChange={(e) => setText(e.target.value)} disabled={onlyOne} autoFocus autoComplete="off" spellCheck={false} className="h-9 font-mono" />
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel} disabled={busy}>
          Batal
        </Button>
        <Button type="submit" variant="danger" disabled={!canDelete}>
          {busy && <Loader2 className="animate-spin" aria-hidden="true" />}
          {busy ? "Menghapus…" : "Hapus superuser"}
        </Button>
      </DialogFooter>
    </form>
  );
}

function AccountDialog({ open, currentEmail, onClose, onDone }: { open: boolean; currentEmail: string; onClose: () => void; onDone: (message: string) => void }) {
  return (
    <Dialog open={open} onClose={onClose} labelledBy="account-title" className="max-w-md">
      {open && <AccountForm currentEmail={currentEmail} onCancel={onClose} onDone={onDone} />}
    </Dialog>
  );
}

type MeFields = Partial<Record<"currentPassword" | "email" | "newPassword" | "newPasswordConfirm", string>>;

function AccountForm({ currentEmail, onCancel, onDone }: { currentEmail: string; onCancel: () => void; onDone: (message: string) => void }) {
  const id = useId();
  const [current, setCurrent] = useState("");
  const [email, setEmail] = useState(currentEmail);
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [fields, setFields] = useState<MeFields>({});
  const [formError, setFormError] = useState("");
  const [busy, setBusy] = useState(false);
  const check = checkPassword(password, email);
  const emailChanged = email.trim().toLowerCase() !== currentEmail;
  const dirty = emailChanged || password !== "";

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || !dirty) return;
    const local: MeFields = {};
    if (!current) local.currentPassword = "Password saat ini wajib diisi.";
    if (password && check.issues.length) local.newPassword = check.issues[0];
    if (password && password !== confirm) local.newPasswordConfirm = "Konfirmasi password tidak sama.";
    if (Object.keys(local).length) {
      setFields(local);
      return;
    }
    setBusy(true);
    setFields({});
    setFormError("");
    try {
      const res = await updateMe({ currentPassword: current, ...(emailChanged ? { email } : {}), ...(password ? { newPassword: password, newPasswordConfirm: confirm } : {}) });
      // Email baru ikut ke sesi tersimpan supaya menu akun langsung menampilkannya.
      const cur = getSession();
      if (res.changed.includes("email") && cur) setSession({ ...cur, record: { ...cur.record, email: res.record.email } }, cur.receivedAt);
      onDone(
        res.changed.length === 0
          ? "Tidak ada yang berubah."
          : `${res.changed.includes("email") && res.changed.includes("password") ? "Email dan password" : res.changed.includes("email") ? "Email" : "Password"} diperbarui${res.sessionsRevoked > 0 ? `; ${res.sessionsRevoked} sesi lain dikeluarkan` : ""}.`,
      );
    } catch (err) {
      setBusy(false);
      if (isApiError(err)) {
        const fe = err.fieldErrors as MeFields;
        if (Object.keys(fe).length) setFields(fe);
        else setFormError(err.message);
      } else setFormError("Tidak bisa menghubungi server. Periksa koneksi lalu coba lagi.");
    }
  }

  const err = (f: keyof MeFields) =>
    fields[f] ? (
      <p id={`${id}-${f}-err`} role="alert" className="text-xs text-danger">
        {fields[f]}
      </p>
    ) : null;

  return (
    <form onSubmit={submit} noValidate>
      <DialogHeader id="account-title" title="Ubah akun saya" description="Password saat ini wajib untuk setiap perubahan. Ganti password mengeluarkan sesi di perangkat lain." onClose={onCancel} />
      <DialogBody>
        {formError && (
          <div role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <p>{formError}</p>
          </div>
        )}
        <div className="space-y-1.5">
          <label htmlFor={`${id}-email`} className="text-[13px] font-medium">
            Email
          </label>
          <Input id={`${id}-email`} type="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} aria-invalid={!!fields.email} className="h-9" />
          {err("email")}
        </div>
        <div className="space-y-1.5">
          <label htmlFor={`${id}-new`} className="text-[13px] font-medium">
            Password baru <span className="text-xs font-normal text-fg-muted">(kosongkan bila tidak diganti)</span>
          </label>
          <Input id={`${id}-new`} type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} aria-invalid={!!fields.newPassword} aria-describedby={`${id}-pw-help`} className="h-9" />
          {password ? <PasswordMeter id={`${id}-pw-help`} password={password} check={check} error={fields.newPassword} /> : err("newPassword")}
        </div>
        {password && (
          <div className="space-y-1.5">
            <label htmlFor={`${id}-confirm`} className="text-[13px] font-medium">
              Ulangi password baru
            </label>
            <Input id={`${id}-confirm`} type="password" autoComplete="new-password" value={confirm} onChange={(e) => setConfirm(e.target.value)} aria-invalid={!!fields.newPasswordConfirm} className="h-9" />
            {err("newPasswordConfirm")}
          </div>
        )}
        <div className="space-y-1.5">
          <label htmlFor={`${id}-current`} className="text-[13px] font-medium">
            Password saat ini
          </label>
          <Input id={`${id}-current`} type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} aria-invalid={!!fields.currentPassword} className="h-9" />
          {err("currentPassword")}
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel} disabled={busy}>
          Batal
        </Button>
        <Button type="submit" variant="primary" disabled={busy || !dirty}>
          {busy && <Loader2 className="animate-spin" aria-hidden="true" />}
          {busy ? "Menyimpan…" : "Simpan"}
        </Button>
      </DialogFooter>
    </form>
  );
}
