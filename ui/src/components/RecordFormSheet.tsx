import { useEffect, useId, useRef, useState, type ChangeEvent, type FormEvent, type ReactNode } from "react";
import { AlertTriangle, EyeOff, KeyRound, Loader2, Paperclip, Trash2, X } from "lucide-react";
import type { Collection, CollectionRecord, Field } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog } from "@/components/ui/dialog";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";
import { RecordCell } from "@/components/RecordCell";
import { fromFormValue, recordLabel, toFormValue, validateValue, type FormValues } from "@/lib/records";
import { ApiError } from "@/lib/http";
import { fileUrl, uploadFile } from "@/lib/recordsApi";
import { RelationPicker } from "@/components/RelationPicker";
import { cn } from "@/lib/utils";

export type RecordFormMode = { kind: "create" } | { kind: "edit"; record: CollectionRecord };

interface RecordFormSheetProps {
  mode: RecordFormMode | null;
  collection: Collection;
  onClose: () => void;
  onSubmit: (values: Record<string, unknown>, before: CollectionRecord | null) => Promise<void>;
  onDelete: (record: CollectionRecord) => void;
}

export function RecordFormSheet(props: RecordFormSheetProps) {
  const { mode, onClose } = props;
  // Isian yang berubah tidak boleh hilang diam-diam: tutup (Batal, Escape, klik latar, ×) minta konfirmasi dulu.
  const dirtyRef = useRef(false);
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  const formKey = mode ? (mode.kind === "edit" ? mode.record.id : "create") : null;

  useEffect(() => {
    dirtyRef.current = false;
    setConfirmDiscard(false);
  }, [formKey]);

  function requestClose() {
    if (mode && dirtyRef.current) setConfirmDiscard(true);
    else onClose();
  }

  return (
    <Dialog
      open={!!mode}
      onClose={requestClose}
      onCancel={(e) => {
        e.preventDefault();
        requestClose();
      }}
      labelledBy="record-form-title"
      variant="sheet"
    >
      {mode && (
        <RecordForm
          key={formKey}
          {...props}
          mode={mode}
          onClose={requestClose}
          onSubmit={async (values, before) => {
            // Form ditutup induk begitu berhasil; tanda "belum disimpan" dilepas dulu agar tidak muncul konfirmasi buang.
            dirtyRef.current = false;
            try {
              await props.onSubmit(values, before);
            } catch (e) {
              dirtyRef.current = true;
              throw e;
            }
          }}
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
        />
      )}
    </Dialog>
  );
}

interface RecordFormExtraProps {
  mode: RecordFormMode;
  onDirtyChange: (dirty: boolean) => void;
  confirmDiscard: boolean;
  onKeepEditing: () => void;
  onDiscard: () => void;
}

const inputClass = "h-9 w-full rounded-md border border-border bg-surface px-3 text-[13px] text-fg focus-visible:border-primary focus-visible:outline-2 focus-visible:outline-primary-soft";

function RecordForm({
  mode,
  collection,
  onClose,
  onSubmit,
  onDelete,
  onDirtyChange,
  confirmDiscard,
  onKeepEditing,
  onDiscard,
}: RecordFormSheetProps & RecordFormExtraProps) {
  const before = mode.kind === "edit" ? mode.record : null;
  const isAuth = collection.type === "auth";
  // Field yang bisa diisi: bukan sistem otomatis (id, timestamp) dan bukan hidden.
  const editable = collection.fields.filter((f) => !["id", "created_at", "updated_at"].includes(f.name) && !f.hidden);
  const writeOnly = collection.fields.filter((f) => f.hidden && f.name !== "password_hash");

  const [values, setValues] = useState<FormValues>(() =>
    Object.fromEntries([...editable, ...writeOnly].map((f) => [f.name, f.hidden ? "" : toFormValue(f, before?.[f.name])])),
  );
  const [password, setPassword] = useState("");
  const [passwordConfirm, setPasswordConfirm] = useState("");
  const [submitted, setSubmitted] = useState(false);
  const [fileErrors, setFileErrors] = useState<Record<string, string>>({});
  // Galat dari server (per field + pesan umum), dibersihkan saat isian diubah.
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [uploading, setUploading] = useState<string | null>(null);
  // Nama berkas yang baru diunggah di form ini (id → nama), untuk label.
  const [fileNames, setFileNames] = useState<Record<string, string>>({});
  const [initialValues] = useState(values);
  const formRef = useRef<HTMLFormElement>(null);
  const [submitCount, setSubmitCount] = useState(0);

  const dirty = password !== "" || passwordConfirm !== "" || Object.keys(values).some((k) => values[k] !== initialValues[k]);
  useEffect(() => {
    onDirtyChange(dirty);
  }, [dirty, onDirtyChange]);

  // Setelah submit gagal, fokus ke field pertama yang error supaya langsung terlihat.
  useEffect(() => {
    if (submitCount === 0) return;
    formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [submitCount]);

  // ---- Validasi ----
  const errors: Record<string, string> = { ...fileErrors, ...serverErrors };
  for (const f of editable) {
    const err = validateValue(f, values[f.name]);
    if (err) errors[f.name] = err;
  }
  if (isAuth && (!before || password)) {
    if (password.length < 8) errors.password = before ? "Minimal 8 karakter." : "Password wajib, minimal 8 karakter.";
    else if (password !== passwordConfirm) errors.passwordConfirm = "Konfirmasi password tidak sama.";
  }
  const hasErrors = Object.keys(errors).length > 0;
  const err = (name: string) => (submitted ? errors[name] : undefined);

  function set(name: string, value: string | boolean) {
    setValues((v) => ({ ...v, [name]: value }));
    if (serverErrors[name]) setServerErrors(({ [name]: _gone, ...rest }) => rest);
  }

  /** Unggah berkas ke server (POST /api/files); id-nya menjadi nilai field (daftar id untuk maxFiles > 1). */
  async function handleFile(field: Field, e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    let problem = "";
    if (field.maxSizeMB && file.size > field.maxSizeMB * 1024 * 1024) problem = `Ukuran melebihi ${field.maxSizeMB} MB.`;
    else if (field.mimeTypes?.length && !field.mimeTypes.some((m) => (m.endsWith("/*") ? file.type.startsWith(m.slice(0, -1)) : m === file.type))) {
      problem = `Tipe ${file.type || "tidak dikenal"} tidak diizinkan.`;
    }
    if (!problem) {
      setUploading(field.name);
      try {
        const up = await uploadFile(collection.name, field.name, file);
        setFileNames((n) => ({ ...n, [up.id]: up.name }));
        const multi = (field.maxFiles ?? 0) > 1;
        const current = String(values[field.name] ?? "");
        set(field.name, multi && current ? `${current},${up.id}` : up.id);
      } catch (err) {
        problem = err instanceof ApiError ? err.message : "Unggah gagal.";
      } finally {
        setUploading(null);
      }
    }
    setFileErrors(({ [field.name]: _old, ...rest }) => (problem ? { ...rest, [field.name]: problem } : rest));
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (hasErrors) {
      setSubmitCount((n) => n + 1);
      return;
    }
    if (busy) return;
    const out: Record<string, unknown> = {};
    for (const f of editable) out[f.name] = fromFormValue(f, values[f.name]);
    // Field write-only hanya dikirim bila diisi; nilainya tidak pernah ditampilkan lagi.
    for (const f of writeOnly) if (values[f.name]) out[f.name] = fromFormValue(f, values[f.name]);
    if (isAuth && password) {
      out.password = password;
      out.passwordConfirm = passwordConfirm;
    }
    setBusy(true);
    setFormError(null);
    try {
      await onSubmit(out, before);
    } catch (err) {
      setBusy(false);
      if (err instanceof ApiError) {
        const fe = { ...err.fieldErrors };
        setServerErrors(fe);
        setFormError(Object.keys(fe).length ? null : err.message);
      } else setFormError("Terjadi kesalahan tak terduga.");
      setSubmitCount((n) => n + 1);
    }
  }

  return (
    <form ref={formRef} onSubmit={handleSubmit} noValidate className="flex min-h-0 flex-1 flex-col">
      <header className="flex items-start gap-3 border-b border-border px-5 py-4">
        <div className="min-w-0 flex-1">
          <h2 id="record-form-title" className="text-base font-semibold">
            {before ? "Ubah record" : "Record baru"}
          </h2>
          <p className="mt-0.5 truncate text-xs text-fg-muted">
            <span className="font-mono text-fg">{collection.name}</span>
            {before && <> · {recordLabel(before)}</>}
          </p>
        </div>
        <Button size="icon" variant="ghost" onClick={onClose} aria-label="Tutup">
          <X aria-hidden="true" />
        </Button>
      </header>

      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4">
        {formError && (
          <p role="alert" className="flex gap-2 rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            {formError}
          </p>
        )}
        {/* Field sistem: hanya baca */}
        {before && (
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 rounded-md bg-surface-muted px-3 py-2.5 text-xs">
            <dt className="flex items-center gap-1 text-fg-muted">
              <KeyRound className="size-3 text-accent" aria-hidden="true" />
              id
            </dt>
            <dd className="font-mono break-all">{before.id}</dd>
            {(["created_at", "updated_at"] as const).map((k) => (
              <div key={k} className="contents">
                <dt className="text-fg-muted">{k}</dt>
                <dd>
                  <RecordCell field={{ name: k, type: "date" }} value={before[k]} />
                </dd>
              </div>
            ))}
          </dl>
        )}

        {editable.map((f) => (
          <FieldInput
            key={f.name}
            field={f}
            value={values[f.name]}
            error={err(f.name)}
            collectionId={collection.id}
            uploading={uploading === f.name}
            fileNames={fileNames}
            onChange={(v) => set(f.name, v)}
            onFile={(e) => handleFile(f, e)}
          />
        ))}

        {isAuth && (
          <fieldset className="space-y-3 rounded-md border border-border p-3">
            <legend className="px-1 text-[13px] font-medium">{before ? "Ganti password (opsional)" : "Password"}</legend>
            <PlainInput label="Password" type="password" value={password} onChange={setPassword} error={err("password")} autoComplete="new-password" />
            <PlainInput label="Konfirmasi password" type="password" value={passwordConfirm} onChange={setPasswordConfirm} error={err("passwordConfirm")} autoComplete="new-password" />
            <p className="text-xs text-fg-muted">Disimpan sebagai hash argon2id dan tidak pernah dikirim balik oleh API.</p>
          </fieldset>
        )}

        {writeOnly.map((f) => (
          <PlainInput
            key={f.name}
            label={
              <span className="inline-flex items-center gap-1">
                <EyeOff className="size-3.5 text-accent" aria-hidden="true" />
                <span className="font-mono">{f.name}</span>
              </span>
            }
            value={String(values[f.name] ?? "")}
            onChange={(v) => set(f.name, v)}
            hint={before ? "Field hidden: kosongkan untuk mempertahankan nilai lama." : "Field hidden: nilainya tidak akan ditampilkan lagi."}
          />
        ))}
      </div>

      {confirmDiscard ? (
        <footer role="alertdialog" aria-labelledby="discard-title" className="flex flex-wrap items-center gap-2 border-t border-accent/30 bg-accent-soft px-5 py-3">
          <AlertTriangle className="size-4 shrink-0 text-accent" aria-hidden="true" />
          <p id="discard-title" className="min-w-0 flex-1 text-[13px] text-accent">
            <span className="font-semibold">Perubahan belum disimpan.</span> Buang dan tutup form?
          </p>
          <Button onClick={onKeepEditing} autoFocus>
            Lanjut mengisi
          </Button>
          <Button variant="danger" onClick={onDiscard}>
            Buang perubahan
          </Button>
        </footer>
      ) : (
      <footer className="flex items-center gap-2 border-t border-border px-5 py-3">
        {before && (
          <Button variant="ghost" className="text-danger hover:bg-danger-soft hover:text-danger" onClick={() => onDelete(before)}>
            <Trash2 aria-hidden="true" />
            Hapus
          </Button>
        )}
        <div className="ml-auto flex gap-2">
          <Button onClick={onClose}>Batal</Button>
          <Button type="submit" variant="primary" disabled={busy || !!uploading || (submitted && hasErrors)}>
            {busy ? "Menyimpan…" : before ? "Simpan" : "Buat record"}
          </Button>
        </div>
      </footer>
      )}
    </form>
  );
}

function FieldLabel({ field, htmlFor }: { field: Field; htmlFor?: string }) {
  return (
    <label htmlFor={htmlFor} className="flex items-center gap-1.5 text-[13px] font-medium">
      <FieldTypeIcon type={field.type} className="text-fg-muted" />
      <span className="font-mono">{field.name}</span>
      {field.required && field.type !== "bool" && (
        <span className="text-danger" aria-label="wajib">
          *
        </span>
      )}
      <span className="ml-auto font-mono text-[11px] font-normal text-fg-muted">{field.type}</span>
    </label>
  );
}

function Hint({ id, error, children }: { id: string; error?: string; children?: ReactNode }) {
  if (!error && !children) return null;
  return (
    <p id={id} className={cn("text-xs", error ? "text-danger" : "text-fg-muted")}>
      {error ?? children}
    </p>
  );
}

interface FieldInputProps {
  field: Field;
  value: string | boolean;
  error?: string;
  collectionId: string;
  uploading?: boolean;
  fileNames: Record<string, string>;
  onChange: (v: string | boolean) => void;
  onFile: (e: ChangeEvent<HTMLInputElement>) => void;
}

function FieldInput({ field, value, error, collectionId, uploading, fileNames, onChange, onFile }: FieldInputProps) {
  const id = useId();
  const hintId = `${id}-hint`;
  const common = { id, "aria-invalid": !!error || undefined, "aria-describedby": hintId };
  const errClass = error && "border-danger";

  if (field.type === "bool") {
    return (
      <label className="flex cursor-pointer items-center justify-between gap-3 rounded-md border border-border px-3 py-2.5">
        <span className="flex items-center gap-1.5 text-[13px] font-medium">
          <FieldTypeIcon type="bool" className="text-fg-muted" />
          <span className="font-mono">{field.name}</span>
        </span>
        <input type="checkbox" role="switch" checked={value === true} onChange={(e) => onChange(e.target.checked)} className="size-4 accent-primary" />
      </label>
    );
  }

  let control;
  let hint: string | undefined;
  switch (field.type) {
    case "number":
      control = <Input {...common} type="number" step="any" value={String(value)} onChange={(e) => onChange(e.target.value)} className={cn("h-9 font-mono", errClass)} />;
      break;
    case "date":
      control = <Input {...common} type="datetime-local" value={String(value)} onChange={(e) => onChange(e.target.value)} className={cn("h-9 font-mono", errClass)} />;
      hint = "Waktu dalam UTC.";
      break;
    case "select":
      control = (
        <select {...common} value={String(value)} onChange={(e) => onChange(e.target.value)} className={cn(inputClass, "font-mono", errClass)}>
          <option value="">— kosong —</option>
          {field.options?.map((o) => (
            <option key={o} value={o}>
              {o}
            </option>
          ))}
        </select>
      );
      break;
    case "relation": {
      control = (
        <RelationPicker
          collectionId={collectionId}
          field={field}
          value={String(value ?? "")}
          onChange={onChange}
          id={id}
          invalid={!!error}
          describedBy={hintId}
        />
      );
      hint = `Merujuk ke ${field.relationTo}.`;
      break;
    }
    case "json":
      control = (
        <textarea
          {...common}
          value={String(value)}
          onChange={(e) => onChange(e.target.value)}
          rows={5}
          spellCheck={false}
          placeholder='{ "kunci": "nilai" }'
          className={cn(inputClass, "h-auto py-2 font-mono text-xs", errClass)}
        />
      );
      break;
    case "file": {
      const multi = (field.maxFiles ?? 0) > 1;
      const ids = String(value ?? "").split(",").filter(Boolean);
      const full = ids.length >= (multi ? (field.maxFiles ?? 1) : 1);
      control = (
        <div className="space-y-2">
          {ids.length === 0 && (
            <span className={cn("flex h-9 min-w-0 items-center gap-1.5 rounded-md border border-border bg-surface-muted px-3 text-[13px] text-fg-muted", errClass)}>
              <Paperclip className="size-3.5 shrink-0" aria-hidden="true" />
              Belum ada file
            </span>
          )}
          {ids.map((fid) => (
            <div key={fid} className="flex items-center gap-2">
              <FilePreview id={fid} label={fileNames[fid] ?? `${fid.slice(0, 8)}…`} />
              <Button size="icon" variant="ghost" onClick={() => onChange(ids.filter((x) => x !== fid).join(","))} aria-label={`Lepas file ${fileNames[fid] ?? fid}`}>
                <X aria-hidden="true" />
              </Button>
            </div>
          ))}
          {!full && (
            <label className="inline-flex h-9 cursor-pointer items-center gap-1.5 rounded-md border border-border bg-surface px-3 text-[13px] font-medium hover:bg-surface-muted has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-primary">
              {uploading && <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />}
              {uploading ? "Mengunggah…" : multi && ids.length > 0 ? "Tambah…" : "Pilih…"}
              <input {...common} type="file" accept={field.mimeTypes?.join(",")} disabled={uploading} onChange={onFile} className="sr-only" />
            </label>
          )}
        </div>
      );
      hint = `Maks. ${field.maxSizeMB ?? 5} MB${field.mimeTypes?.length ? ` · ${field.mimeTypes.join(", ")}` : ""}${multi ? ` · hingga ${field.maxFiles} berkas` : ""}`;
      break;
    }
    default:
      control = (
        <Input
          {...common}
          type={field.name === "email" ? "email" : "text"}
          value={String(value)}
          onChange={(e) => onChange(e.target.value)}
          className={cn("h-9", errClass)}
        />
      );
  }

  return (
    <div className="space-y-1.5">
      <FieldLabel field={field} htmlFor={id} />
      {control}
      <Hint id={hintId} error={error}>
        {hint}
      </Hint>
    </div>
  );
}

/** Tautan + pratinjau kecil berkas (GET /api/files/{id}/url); pratinjau disembunyikan bila bukan gambar. */
function FilePreview({ id, label }: { id: string; label: string }) {
  const [url, setUrl] = useState<string | null>(null);
  const [broken, setBroken] = useState(false);
  useEffect(() => {
    let live = true;
    fileUrl(id)
      .then((r) => live && setUrl(r.url))
      .catch(() => live && setBroken(true));
    return () => {
      live = false;
    };
  }, [id]);
  return (
    <span className="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-md border border-border bg-surface-muted px-2 text-[13px]">
      {url && !broken ? <img src={url} alt="" className="size-6 shrink-0 rounded-sm object-cover" onError={() => setBroken(true)} /> : <Paperclip className="size-3.5 shrink-0 text-fg-muted" aria-hidden="true" />}
      {url ? (
        <a href={url} target="_blank" rel="noreferrer" className="truncate text-primary underline underline-offset-2">
          {label}
        </a>
      ) : (
        <span className="truncate">{label}</span>
      )}
    </span>
  );
}

interface PlainInputProps {
  label: ReactNode;
  value: string;
  onChange: (v: string) => void;
  type?: string;
  error?: string;
  hint?: string;
  autoComplete?: string;
}

function PlainInput({ label, value, onChange, type = "text", error, hint, autoComplete }: PlainInputProps) {
  const id = useId();
  return (
    <div className="space-y-1.5">
      <label htmlFor={id} className="text-[13px] font-medium">
        {label}
      </label>
      <Input
        id={id}
        type={type}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoComplete={autoComplete}
        aria-invalid={!!error || undefined}
        aria-describedby={`${id}-hint`}
        className={cn("h-9", error && "border-danger")}
      />
      <Hint id={`${id}-hint`} error={error}>
        {hint}
      </Hint>
    </div>
  );
}
