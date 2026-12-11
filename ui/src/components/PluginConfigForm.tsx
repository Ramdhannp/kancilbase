import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Check, Copy, KeyRound, Loader2 } from "lucide-react";
import type { Plugin, PluginSetting } from "@/data/plugins";
import { buildPatch, checkConfig, editableSettings, initialDraft, isDirty, type ConfigDraft } from "@/lib/pluginConfig";
import { settingFilled } from "@/lib/plugins";
import { isApiError } from "@/lib/http";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

interface PluginConfigSheetProps {
  /** Plugin yang diatur; null = tertutup. */
  plugin: Plugin | null;
  onClose: () => void;
  /** PATCH /api/admin/plugins/{name}/config; galat 400 membawa pesan per field (ApiError.fieldErrors). */
  onSave: (name: string, patch: Record<string, string | number | boolean | null>) => Promise<void>;
}

export function PluginConfigSheet({ plugin, onClose, onSave }: PluginConfigSheetProps) {
  const dirtyRef = useRef(false);
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  useEffect(() => {
    dirtyRef.current = false;
    setConfirmDiscard(false);
  }, [plugin?.name]);

  function requestClose() {
    if (plugin && dirtyRef.current) setConfirmDiscard(true);
    else onClose();
  }

  return (
    <Dialog
      open={!!plugin}
      onClose={requestClose}
      onCancel={(e) => {
        e.preventDefault();
        requestClose();
      }}
      labelledBy="plugin-config-title"
      variant="sheet"
    >
      {plugin && (
        <ConfigForm
          key={plugin.name}
          plugin={plugin}
          onClose={requestClose}
          onDirtyChange={(d) => {
            dirtyRef.current = d;
          }}
          confirmDiscard={confirmDiscard}
          onKeepEditing={() => setConfirmDiscard(false)}
          onDiscard={() => {
            dirtyRef.current = false;
            setConfirmDiscard(false);
            onClose();
          }}
          onSave={async (patch) => {
            await onSave(plugin.name, patch);
            dirtyRef.current = false;
            onClose();
          }}
        />
      )}
    </Dialog>
  );
}

interface ConfigFormProps {
  plugin: Plugin;
  onClose: () => void;
  onDirtyChange: (dirty: boolean) => void;
  confirmDiscard: boolean;
  onKeepEditing: () => void;
  onDiscard: () => void;
  onSave: (patch: Record<string, string | number | boolean | null>) => Promise<void>;
}

function ConfigForm({ plugin, onClose, onDirtyChange, confirmDiscard, onKeepEditing, onDiscard, onSave }: ConfigFormProps) {
  const [draft, setDraft] = useState<ConfigDraft>(() => initialDraft(plugin));
  const [submitted, setSubmitted] = useState(false);
  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set());
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  // Galat per field dari server; hilang begitu field-nya diubah.
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const formRef = useRef<HTMLFormElement>(null);
  const [attempt, setAttempt] = useState(0);

  const dirty = isDirty(plugin, draft);
  useEffect(() => {
    onDirtyChange(dirty);
  }, [dirty, onDirtyChange]);

  const clientErrors = checkConfig(plugin, draft);
  const errors = { ...clientErrors, ...serverErrors };
  const visibleError = (k: string) => serverErrors[k] ?? (submitted || touched.has(k) ? clientErrors[k] : undefined);

  useEffect(() => {
    if (attempt === 0) return;
    formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [attempt]);

  const set = (k: string, v: string) => {
    setDraft((d) => ({ ...d, [k]: v }));
    setServerErrors(({ [k]: _drop, ...rest }) => rest);
    setFailure(null);
  };

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    setSubmitted(true);
    if (Object.keys(clientErrors).length > 0) {
      setAttempt((n) => n + 1);
      return;
    }
    setSaving(true);
    setFailure(null);
    setServerErrors({});
    try {
      await onSave(buildPatch(plugin, draft));
    } catch (err) {
      const fe = isApiError(err) ? err.fieldErrors : {};
      const known = Object.fromEntries(Object.entries(fe).filter(([k]) => plugin.settings.some((s) => s.key === k)));
      setServerErrors(known);
      if (Object.keys(known).length > 0) setAttempt((n) => n + 1);
      setFailure(
        Object.keys(known).length > 0
          ? `Server menolak ${Object.keys(known).length} isian. Perbaiki lalu simpan lagi.`
          : `Konfigurasi belum tersimpan: ${err instanceof Error ? err.message : "kesalahan tidak diketahui"} Isianmu masih ada; coba simpan lagi.`,
      );
      setSaving(false);
    }
  }

  const errorCount = Object.keys(errors).length;
  const editable = editableSettings(plugin);
  const secrets = plugin.settings.filter((s) => s.secret);

  return (
    <form ref={formRef} onSubmit={submit} noValidate className="flex min-h-0 flex-1 flex-col">
      <DialogHeader
        id="plugin-config-title"
        title={<>Atur plugin {plugin.title}</>}
        description={
          <>
            <span className="font-mono">{plugin.name}</span> · v{plugin.version}
          </>
        }
        onClose={onClose}
      />
      <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-5 py-4">
        {!plugin.enabled && (
          <p className="rounded-md border border-border bg-surface-muted px-3 py-2 text-xs text-fg-muted" role="note">
            Plugin ini nonaktif. Konfigurasi tetap tersimpan dan berlaku setelah plugin diaktifkan.
          </p>
        )}
        {editable.length === 0 && <p className="text-xs text-fg-muted">Plugin ini tidak punya pengaturan yang bisa diubah dari admin UI.</p>}
        {editable.map((s) => (
          <SettingField key={s.key} setting={s} value={draft[s.key] ?? ""} error={visibleError(s.key)} disabled={saving} onChange={(v) => set(s.key, v)} onBlur={() => setTouched((t) => new Set(t).add(s.key))} />
        ))}
        {secrets.length > 0 && (
          <section aria-labelledby="secret-settings-title" className="space-y-2 rounded-md border border-border bg-surface-muted px-3 py-3">
            <h3 id="secret-settings-title" className="flex items-center gap-1.5 text-[13px] font-semibold">
              <KeyRound className="size-3.5" aria-hidden="true" />
              Rahasia (dari environment)
            </h3>
            <p className="text-xs text-fg-muted">Kunci API dan token tidak bisa disimpan lewat admin UI. Isi variabel lingkungan di server (mis. file .env atau secret manager), lalu mulai ulang proses.</p>
            <ul className="space-y-2">
              {secrets.map((s) => (
                <SecretRow key={s.key} setting={s} />
              ))}
            </ul>
          </section>
        )}
      </div>
      {failure && (
        <p className="mx-5 mb-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger" role="alert">
          {failure}
        </p>
      )}
      {confirmDiscard && (
        <div className="mx-5 mb-3 flex flex-wrap items-center gap-2 rounded-md border border-accent/30 bg-accent-soft px-3 py-2 text-xs text-accent" role="alertdialog" aria-label="Buang perubahan?">
          <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
          <span className="flex-1">Ada perubahan yang belum disimpan. Buang?</span>
          <Button size="sm" onClick={onKeepEditing}>
            Lanjut mengisi
          </Button>
          <Button size="sm" variant="danger" onClick={onDiscard}>
            Buang
          </Button>
        </div>
      )}
      <DialogFooter>
        {(submitted || Object.keys(serverErrors).length > 0) && errorCount > 0 && (
          <p className="mr-auto self-center text-xs text-danger" role="status">
            {errorCount} isian perlu diperbaiki.
          </p>
        )}
        <Button onClick={onClose} disabled={saving}>
          Batal
        </Button>
        <Button type="submit" variant="primary" disabled={saving || !dirty}>
          {saving && <Loader2 className="animate-spin" aria-hidden="true" />}
          {saving ? "Menyimpan…" : "Simpan"}
        </Button>
      </DialogFooter>
    </form>
  );
}

function SecretRow({ setting: s }: { setting: PluginSetting }) {
  const [copied, setCopied] = useState(false);
  const filled = settingFilled(s);
  async function copy() {
    try {
      await navigator.clipboard.writeText(s.envName);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      /* clipboard tidak tersedia: nama tetap terlihat dan bisa disalin manual */
    }
  }
  return (
    <li className="space-y-1">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-[13px] font-medium">{s.label}</span>
        {s.required && <span className="text-xs text-fg-muted">wajib</span>}
        <Badge tone={filled ? "primary" : s.required ? "danger" : "neutral"} className="ml-auto">
          {filled ? "Terisi dari env" : "Belum diisi"}
        </Badge>
      </div>
      <div className="flex items-center gap-2">
        <code className="min-w-0 flex-1 truncate rounded-md border border-border bg-surface px-2 py-1 font-mono text-xs" title={s.envName}>
          {s.envName}
        </code>
        <Button size="sm" onClick={copy} aria-label={`Salin nama variabel ${s.envName}`}>
          {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
          {copied ? "Tersalin" : "Salin"}
        </Button>
      </div>
      {s.hint && <p className="text-xs text-fg-muted">{s.hint}</p>}
    </li>
  );
}

interface SettingFieldProps {
  setting: PluginSetting;
  value: string;
  error?: string;
  disabled: boolean;
  onChange: (v: string) => void;
  onBlur: () => void;
}

const control = "w-full rounded-md border border-border bg-surface px-3 text-[13px] text-fg placeholder:text-fg-muted focus-visible:border-primary focus-visible:outline-2 focus-visible:outline-primary-soft";

function SettingField({ setting: s, value, error, disabled, onChange, onBlur }: SettingFieldProps) {
  const id = useId();
  const describedBy = [s.hint ? `${id}-hint` : "", s.setInEnv ? `${id}-env` : "", error ? `${id}-err` : ""].filter(Boolean).join(" ") || undefined;
  const invalid = error ? true : undefined;
  const def = s.default ? `bawaan: ${s.default}` : undefined;

  let input;
  if (s.type === "boolean" || s.type === "enum") {
    const options = s.type === "boolean" ? [{ v: "true", l: "Nyala" }, { v: "false", l: "Mati" }] : (s.options ?? []).map((o) => ({ v: o, l: o }));
    input = (
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)} onBlur={onBlur} disabled={disabled} aria-invalid={invalid} aria-describedby={describedBy} className={cn(control, "h-9", error && "border-danger")}>
        <option value="">{s.required && s.type === "enum" ? "— pilih —" : def ? `— ${def} —` : "— belum diisi —"}</option>
        {options.map((o) => (
          <option key={o.v} value={o.v}>
            {o.l}
          </option>
        ))}
      </select>
    );
  } else {
    input = (
      <Input
        id={id}
        type={s.type === "number" ? "number" : s.type === "url" ? "url" : "text"}
        inputMode={s.type === "number" ? "decimal" : undefined}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onBlur={onBlur}
        placeholder={def}
        autoComplete="off"
        spellCheck={false}
        disabled={disabled}
        aria-invalid={invalid}
        aria-describedby={describedBy}
        className={cn("h-9", s.type !== "number" && "font-mono", error && "border-danger")}
      />
    );
  }

  return (
    <div className="space-y-1.5">
      <label htmlFor={id} className="flex items-center gap-2 text-[13px] font-medium">
        {s.label}
        <span className="text-xs font-normal text-fg-muted">{s.required ? "wajib" : "opsional"}</span>
      </label>
      {input}
      {s.hint && (
        <p id={`${id}-hint`} className="text-xs text-fg-muted">
          {s.hint}
        </p>
      )}
      {s.setInEnv && (
        <p id={`${id}-env`} className="flex gap-1.5 text-xs text-accent" role="note">
          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          <span>
            Variabel lingkungan <span className="font-mono">{s.envName}</span> terisi dan diutamakan; nilai di sini baru dipakai bila variabel itu dikosongkan.
          </span>
        </p>
      )}
      {error && (
        <p id={`${id}-err`} className="text-xs text-danger" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
