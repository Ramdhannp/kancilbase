import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Eye, EyeOff, KeyRound, Loader2 } from "lucide-react";
import type { Plugin, PluginSetting } from "@/data/plugins";
import { buildPatch, checkConfig, initialDraft, isDirty, type ConfigDraft } from "@/lib/pluginConfig";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Dialog, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

interface PluginConfigSheetProps {
  /** Plugin yang diatur; null = tertutup. */
  plugin: Plugin | null;
  env: "dev" | "production";
  onClose: () => void;
  /** Menyimpan perubahan (nanti PATCH /api/admin/plugins/{name}/config); ditolak bila server gagal. */
  onSave: (name: string, patch: Record<string, string>) => Promise<void>;
}

export function PluginConfigSheet({ plugin, env, onClose, onSave }: PluginConfigSheetProps) {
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
          env={env}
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
  env: "dev" | "production";
  onClose: () => void;
  onDirtyChange: (dirty: boolean) => void;
  confirmDiscard: boolean;
  onKeepEditing: () => void;
  onDiscard: () => void;
  onSave: (patch: Record<string, string>) => Promise<void>;
}

function ConfigForm({ plugin, env, onClose, onDirtyChange, confirmDiscard, onKeepEditing, onDiscard, onSave }: ConfigFormProps) {
  const [draft, setDraft] = useState<ConfigDraft>(() => initialDraft(plugin));
  // Secret yang sudah terisi: kolom baru muncul setelah "Ganti" ditekan.
  const [replacing, setReplacing] = useState<ReadonlySet<string>>(new Set());
  const [shown, setShown] = useState<ReadonlySet<string>>(new Set());
  const [submitted, setSubmitted] = useState(false);
  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set());
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const [attempt, setAttempt] = useState(0);

  const dirty = isDirty(plugin, draft);
  useEffect(() => {
    onDirtyChange(dirty);
  }, [dirty, onDirtyChange]);

  const { errors, warnings } = checkConfig(plugin, draft, env);
  const visibleError = (k: string) => (submitted || touched.has(k) ? errors[k] : undefined);

  useEffect(() => {
    if (attempt === 0) return;
    formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [attempt]);

  const set = (k: string, v: string) => {
    setDraft((d) => ({ ...d, [k]: v }));
    setFailure(null);
  };
  const toggleIn = (setter: typeof setReplacing, k: string, on: boolean) =>
    setter((cur) => {
      const next = new Set(cur);
      if (on) next.add(k);
      else next.delete(k);
      return next;
    });

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (saving) return;
    setSubmitted(true);
    if (Object.keys(errors).length > 0) {
      setAttempt((n) => n + 1);
      return;
    }
    setSaving(true);
    setFailure(null);
    try {
      await onSave(buildPatch(plugin, draft));
    } catch (err) {
      setFailure(`Konfigurasi belum tersimpan: ${err instanceof Error ? err.message : "kesalahan tidak diketahui"} Isianmu masih ada; coba simpan lagi.`);
      setSaving(false);
    }
  }

  const errorCount = Object.keys(errors).length;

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
      {/* Isi mengisi ruang yang ada dan bergulir sendiri: footer tetap di dasar panel walau pesan galat muncul, sehingga tombol Simpan tidak bergeser saat diklik. */}
      <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-5 py-4">
        {!plugin.enabled && (
          <p className="rounded-md border border-border bg-surface-muted px-3 py-2 text-xs text-fg-muted" role="note">
            Plugin ini nonaktif. Konfigurasi tetap tersimpan dan berlaku setelah plugin diaktifkan.
          </p>
        )}
        {plugin.settings.map((s) => (
          <SettingField
            key={s.key}
            setting={s}
            value={draft[s.key] ?? ""}
            error={visibleError(s.key)}
            warning={warnings[s.key]}
            replacing={replacing.has(s.key)}
            shown={shown.has(s.key)}
            disabled={saving}
            onChange={(v) => set(s.key, v)}
            onBlur={() => toggleIn(setTouched, s.key, true)}
            onReplace={(on) => {
              toggleIn(setReplacing, s.key, on);
              if (!on) set(s.key, "");
            }}
            onShow={(on) => toggleIn(setShown, s.key, on)}
          />
        ))}
        <p className="flex gap-1.5 text-xs text-fg-muted">
          <KeyRound className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          Nilai rahasia hanya bisa ditulis, tidak pernah ditampilkan kembali. Kosongkan kolom ganti untuk tetap memakai nilai yang tersimpan.
        </p>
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
        {submitted && errorCount > 0 && (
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

interface SettingFieldProps {
  setting: PluginSetting;
  value: string;
  error?: string;
  warning?: string;
  replacing: boolean;
  shown: boolean;
  disabled: boolean;
  onChange: (v: string) => void;
  onBlur: () => void;
  onReplace: (on: boolean) => void;
  onShow: (on: boolean) => void;
}

const control = "w-full rounded-md border border-border bg-surface px-3 text-[13px] text-fg placeholder:text-fg-muted focus-visible:border-primary focus-visible:outline-2 focus-visible:outline-primary-soft";

function SettingField({ setting: s, value, error, warning, replacing, shown, disabled, onChange, onBlur, onReplace, onShow }: SettingFieldProps) {
  const id = useId();
  const describedBy = [s.hint ? `${id}-hint` : "", error ? `${id}-err` : "", warning ? `${id}-warn` : ""].filter(Boolean).join(" ") || undefined;
  const invalid = error ? true : undefined;
  const label = (
    <label htmlFor={id} className="flex items-center gap-2 text-[13px] font-medium">
      {s.label}
      {s.required ? <span className="text-xs font-normal text-fg-muted">wajib</span> : <span className="text-xs font-normal text-fg-muted">opsional</span>}
    </label>
  );

  let input;
  if (s.type === "boolean") {
    input = (
      <div className="flex items-center gap-2">
        <Switch id={id} checked={value === "true"} onCheckedChange={(on) => onChange(on ? "true" : "false")} disabled={disabled} aria-describedby={describedBy} />
        <span className="text-xs text-fg-muted">{value === "true" ? "Nyala" : "Mati"}</span>
      </div>
    );
  } else if (s.type === "select") {
    input = (
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)} onBlur={onBlur} disabled={disabled} aria-invalid={invalid} aria-describedby={describedBy} className={cn(control, "h-9", error && "border-danger")}>
        {!s.required || !value ? <option value="">— pilih —</option> : null}
        {s.options?.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    );
  } else if (s.type === "textarea") {
    input = (
      <>
        <textarea id={id} value={value} onChange={(e) => onChange(e.target.value)} onBlur={onBlur} rows={4} disabled={disabled} aria-invalid={invalid} aria-describedby={describedBy} className={cn(control, "py-2", error && "border-danger")} />
        {s.maxLength !== undefined && (
          <p className={cn("text-right font-mono text-[11px]", value.length > s.maxLength ? "text-danger" : "text-fg-muted")}>
            {value.length}/{s.maxLength}
          </p>
        )}
      </>
    );
  } else if (s.type === "secret") {
    input =
      s.filled && !replacing ? (
        <div className="flex items-center gap-2">
          <span id={id} className="flex h-9 flex-1 items-center rounded-md border border-border bg-surface-muted px-3 font-mono text-[13px] text-fg-muted">
            ••••••••••••
          </span>
          <Button onClick={() => onReplace(true)} disabled={disabled} aria-label={`Ganti ${s.label}`}>
            Ganti
          </Button>
        </div>
      ) : (
        <div className="flex items-center gap-2">
          <div className="relative flex-1">
            <Input
              id={id}
              type={shown ? "text" : "password"}
              value={value}
              onChange={(e) => onChange(e.target.value)}
              onBlur={onBlur}
              placeholder={s.placeholder}
              autoComplete="off"
              spellCheck={false}
              disabled={disabled}
              aria-invalid={invalid}
              aria-describedby={describedBy}
              className={cn("h-9 pr-9 font-mono", error && "border-danger")}
            />
            <button type="button" onClick={() => onShow(!shown)} className="absolute inset-y-0 right-0 grid w-9 place-items-center text-fg-muted hover:text-fg" aria-label={shown ? `Sembunyikan ${s.label}` : `Tampilkan ${s.label}`} aria-pressed={shown}>
              {shown ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
            </button>
          </div>
          {s.filled && (
            <Button onClick={() => onReplace(false)} disabled={disabled}>
              Batal ganti
            </Button>
          )}
        </div>
      );
  } else {
    input = (
      <Input
        id={id}
        type={s.type === "number" ? "number" : "text"}
        inputMode={s.type === "number" ? "numeric" : undefined}
        min={s.min}
        max={s.max}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onBlur={onBlur}
        placeholder={s.placeholder}
        autoComplete="off"
        spellCheck={false}
        disabled={disabled}
        aria-invalid={invalid}
        aria-describedby={describedBy}
        className={cn("h-9", s.type === "text" && "font-mono", error && "border-danger")}
      />
    );
  }

  return (
    <div className="space-y-1.5">
      {label}
      {input}
      {s.hint && (
        <p id={`${id}-hint`} className="text-xs text-fg-muted">
          {s.hint}
        </p>
      )}
      {warning && (
        <p id={`${id}-warn`} className="flex gap-1.5 text-xs text-accent" role="status">
          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          {warning}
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
