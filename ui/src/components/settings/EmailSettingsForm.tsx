import { useEffect, useMemo, useState } from "react";
import { CheckCircle2, KeyRound, Loader2, Send, XCircle } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, LoadFailed, LoadingBlock, Panel, SaveBar, selectClass } from "@/components/settings/shared";
import { isApiError } from "@/lib/http";
import { fetchEmailSettings, saveEmailSettings, sendTestEmail, type EmailPatch, type EmailSettings, type SmtpTls } from "@/lib/settingsApi";
import { useQuery } from "@/lib/useApi";

interface Props {
  /** `app` = hanya alamat aplikasi; `email` = SMTP, pengirim, template, dan email tes. */
  section: "app" | "email";
  onNotice: (message: string) => void;
}

interface Draft {
  appUrl: string;
  host: string;
  port: string;
  tls: SmtpTls;
  from: string;
  fromName: string;
  verificationSubject: string;
  verificationBody: string;
  resetSubject: string;
  resetBody: string;
}

const toDraft = (s: EmailSettings): Draft => ({
  appUrl: s.appUrl,
  host: s.host,
  port: String(s.port),
  tls: s.tls,
  from: s.from,
  fromName: s.fromName,
  ...s.templates,
});

const TEMPLATE_KEYS = ["verificationSubject", "verificationBody", "resetSubject", "resetBody"] as const;

function toPatch(d: Draft, base: Draft, section: Props["section"]): EmailPatch {
  const p: EmailPatch = {};
  if (section === "app") {
    if (d.appUrl !== base.appUrl) p.appUrl = d.appUrl;
    return p;
  }
  if (d.host !== base.host) p.host = d.host;
  if (d.port !== base.port) p.port = Number(d.port);
  if (d.tls !== base.tls) p.tls = d.tls;
  if (d.from !== base.from) p.from = d.from;
  if (d.fromName !== base.fromName) p.fromName = d.fromName;
  const t: Partial<Record<(typeof TEMPLATE_KEYS)[number], string>> = {};
  for (const k of TEMPLATE_KEYS) if (d[k] !== base[k]) t[k] = d[k];
  if (Object.keys(t).length > 0) p.templates = t;
  return p;
}

export function EmailSettingsForm({ section, onNotice }: Props) {
  const q = useQuery((signal) => fetchEmailSettings(signal), []);
  if (!q.data) return q.error ? <LoadFailed what="Pengaturan email" error={q.error} onRetry={q.reload} /> : <LoadingBlock label="Memuat pengaturan email…" />;
  return (
    <Form
      key={section}
      section={section}
      saved={q.data}
      onSaved={(s) => {
        q.setData(s);
        onNotice(section === "app" ? "Alamat aplikasi disimpan." : "Pengaturan email disimpan.");
      }}
    />
  );
}

function Form({ section, saved, onSaved }: { section: Props["section"]; saved: EmailSettings; onSaved: (s: EmailSettings) => void }) {
  const base = useMemo(() => toDraft(saved), [saved]);
  const [d, setD] = useState<Draft>(base);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [failure, setFailure] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  useEffect(() => setD(base), [base]);

  const patch = toPatch(d, base, section);
  const dirty = Object.keys(patch).length > 0;
  const set = <K extends keyof Draft>(k: K, v: Draft[K]) => {
    setD((cur) => ({ ...cur, [k]: v }));
    setErrors(({ [k]: _drop, ...rest }) => rest);
    setFailure(null);
    setJustSaved(false);
  };

  async function save() {
    if (saving || !dirty) return;
    if (section === "email" && !/^\d+$/.test(d.port.trim())) {
      setErrors({ port: "Port harus berupa angka." });
      return;
    }
    setSaving(true);
    setErrors({});
    setFailure(null);
    try {
      const next = await saveEmailSettings(patch);
      setJustSaved(true);
      onSaved(next);
    } catch (e) {
      if (isApiError(e) && Object.keys(e.fieldErrors).length > 0) {
        setErrors(e.fieldErrors);
        setFailure("Server menolak isian. Perbaiki field yang ditandai.");
      } else setFailure(e instanceof Error ? e.message : "Pengaturan belum tersimpan.");
    } finally {
      setSaving(false);
    }
  }

  const inputProps = (k: keyof Draft, id: string, describedBy?: string) => ({
    id,
    "aria-describedby": describedBy,
    "aria-invalid": errors[k] ? (true as const) : undefined,
    value: d[k],
    onChange: (e: { target: { value: string } }) => set(k, e.target.value as never),
    disabled: saving,
  });

  if (section === "app") {
    return (
      <div className="space-y-4">
        <Panel id="set-app" title="Aplikasi" description="Alamat publik aplikasi klienmu. Dipakai sebagai dasar tautan di email verifikasi dan reset password.">
          <Field label="Alamat aplikasi (app.url)" error={errors.appUrl} hint="Contoh: https://app.contoh.id. Tanpa path akhir, query, atau kredensial." optional>
            {(id, db) => <Input {...inputProps("appUrl", id, db)} className="font-mono" inputMode="url" placeholder="https://app.contoh.id" />}
          </Field>
          <SaveBar dirty={dirty} saving={saving} failure={failure} savedAt={justSaved} onSave={() => void save()} onReset={() => { setD(base); setErrors({}); setFailure(null); }} />
        </Panel>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <Panel id="set-smtp" title="Server SMTP" description="Dipakai untuk email verifikasi dan reset password.">
        <div className="flex flex-wrap items-center gap-2 text-xs">
          {saved.configured ? (
            <Badge tone="primary">
              <CheckCircle2 className="size-3" aria-hidden="true" />
              Siap mengirim
            </Badge>
          ) : (
            <Badge tone="accent">
              <XCircle className="size-3" aria-hidden="true" />
              Belum lengkap{saved.missing.length > 0 ? `: ${saved.missing.join(", ")}` : ""}
            </Badge>
          )}
          <Badge tone={saved.credentialsConfigured ? "primary" : "neutral"}>
            <KeyRound className="size-3" aria-hidden="true" />
            Kredensial {saved.credentialsConfigured ? "terbaca dari env" : "belum diatur (opsional untuk SMTP tanpa login)"}
          </Badge>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Host" error={errors.host} hint="Nama server saja, tanpa skema atau port.">
            {(id, db) => <Input {...inputProps("host", id, db)} className="font-mono" placeholder="smtp.contoh.id" />}
          </Field>
          <Field label="Port" error={errors.port}>
            {(id, db) => <Input {...inputProps("port", id, db)} inputMode="numeric" className="max-w-32 font-mono" />}
          </Field>
          <Field label="Enkripsi" error={errors.tls} hint="STARTTLS (587), TLS sejak awal (465), atau tanpa enkripsi (hanya untuk dev).">
            {(id, db) => (
              <select id={id} aria-describedby={db} aria-invalid={errors.tls ? true : undefined} value={d.tls} onChange={(e) => set("tls", e.target.value as SmtpTls)} disabled={saving} className={selectClass}>
                <option value="starttls">STARTTLS</option>
                <option value="tls">TLS (implisit)</option>
                <option value="none">Tanpa enkripsi</option>
              </select>
            )}
          </Field>
          <Field label="Alamat pengirim" error={errors.from} hint="Satu alamat email, mis. no-reply@contoh.id.">
            {(id, db) => <Input {...inputProps("from", id, db)} className="font-mono" inputMode="email" />}
          </Field>
          <Field label="Nama pengirim" error={errors.fromName} optional>
            {(id, db) => <Input {...inputProps("fromName", id, db)} />}
          </Field>
        </div>
        <p className="rounded-md bg-surface-muted px-3 py-2 text-xs text-fg-muted">
          Username dan password SMTP tidak disimpan di sini. Atur <span className="font-mono">KANCIL_SMTP_USERNAME</span> dan <span className="font-mono">KANCIL_SMTP_PASSWORD</span> di environment server.
        </p>
      </Panel>

      <Panel id="set-tpl" title="Template email" description={<>Variabel: {saved.variables.map((v) => <code key={v} className="mr-1 font-mono">{v}</code>)}. Kosongkan untuk memakai template bawaan.</>}>
        {([
          ["verificationSubject", "Judul verifikasi email", false],
          ["verificationBody", "Isi verifikasi email", true],
          ["resetSubject", "Judul reset password", false],
          ["resetBody", "Isi reset password", true],
        ] as const).map(([k, label, long]) => (
          <Field key={k} label={label} error={errors[k]} hint={d[k] === "" ? `Memakai bawaan: ${saved.defaults[k].split("\n")[0]}…` : undefined} optional>
            {(id, db) =>
              long ? (
                <textarea id={id} aria-describedby={db} aria-invalid={errors[k] ? true : undefined} value={d[k]} onChange={(e) => set(k, e.target.value)} rows={5} disabled={saving} className="w-full rounded-md border border-border bg-surface px-3 py-2 font-mono text-xs focus-visible:border-primary focus-visible:outline-2 focus-visible:outline-primary-soft" />
              ) : (
                <Input {...inputProps(k, id, db)} />
              )
            }
          </Field>
        ))}
        <SaveBar dirty={dirty} saving={saving} failure={failure} savedAt={justSaved} onSave={() => void save()} onReset={() => { setD(base); setErrors({}); setFailure(null); }} />
      </Panel>

      <TestEmail configured={saved.configured} dirty={dirty} />
    </div>
  );
}

const STAGE_LABEL: Record<string, string> = { connect: "koneksi ke server", tls: "enkripsi TLS", auth: "login SMTP", send: "pengiriman" };

function TestEmail({ configured, dirty }: { configured: boolean; dirty: boolean }) {
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);

  async function send() {
    if (busy || !to.trim()) return;
    setBusy(true);
    setResult(null);
    try {
      await sendTestEmail(to.trim());
      setResult({ ok: true, text: `Email tes terkirim ke ${to.trim()}. Periksa kotak masuknya.` });
    } catch (e) {
      if (isApiError(e)) {
        const stage = typeof e.data.stage === "string" ? e.data.stage : "";
        const fe = e.fieldErrors.to;
        setResult({ ok: false, text: fe ?? `${e.message}${stage ? ` (tahap: ${STAGE_LABEL[stage] ?? stage})` : ""}${e.retryAfter ? ` Coba lagi dalam ${e.retryAfter} detik.` : ""}` });
      } else setResult({ ok: false, text: e instanceof Error ? e.message : "Email tes gagal dikirim." });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Panel id="set-test" title="Kirim email tes" description="Memakai setelan yang sudah tersimpan dan menampilkan hasilnya apa adanya, termasuk tahap yang gagal.">
      {!configured && <p className="text-xs text-accent">Lengkapi dan simpan pengaturan SMTP dulu.</p>}
      {dirty && <p className="text-xs text-accent">Ada perubahan yang belum disimpan; email tes memakai setelan tersimpan.</p>}
      <div className="flex flex-wrap items-end gap-2">
        <div className="min-w-56 flex-1">
          <Field label="Kirim ke">{(id) => <Input id={id} type="email" value={to} onChange={(e) => setTo(e.target.value)} placeholder="kamu@contoh.id" autoComplete="off" />}</Field>
        </div>
        <Button onClick={() => void send()} disabled={busy || !configured || !to.trim()}>
          {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Send aria-hidden="true" />}
          Kirim email tes
        </Button>
      </div>
      {result && (
        <p role="status" className={result.ok ? "flex items-start gap-1.5 text-xs text-primary" : "flex items-start gap-1.5 text-xs text-danger"}>
          {result.ok ? <CheckCircle2 className="mt-px size-3.5 shrink-0" aria-hidden="true" /> : <XCircle className="mt-px size-3.5 shrink-0" aria-hidden="true" />}
          {result.text}
        </p>
      )}
    </Panel>
  );
}
