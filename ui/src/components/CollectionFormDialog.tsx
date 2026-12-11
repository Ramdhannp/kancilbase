import { useId, useMemo, useState, type FormEvent } from "react";
import { AlertTriangle, Folder, KeyRound, Lock } from "lucide-react";
import type { Collection, CollectionType } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogBody, DialogFooter, DialogHeader, SqlPreview } from "@/components/ui/dialog";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";
import { defaultFields, validateCollectionName, NAME_MAX } from "@/lib/collection";
import { schemaApi, schemaErrorMessage, sqlText, type SchemaResult } from "@/lib/schemaApi";
import { useDryRun } from "@/lib/useDryRun";
import { cn } from "@/lib/utils";

export type CollectionFormMode = { kind: "create" } | { kind: "rename"; collection: Collection };

/** Hasil yang sudah dijalankan server: collection baru/ganti nama, SQL, dan file migrasi bila ada. */
export type CollectionFormResult = { kind: "create" | "rename"; name: string; result: SchemaResult };

interface CollectionFormDialogProps {
  /** null = dialog tertutup */
  mode: CollectionFormMode | null;
  collections: Collection[];
  env: "dev" | "production";
  onClose: () => void;
  /** Dipanggil setelah server berhasil menjalankan perubahan. */
  onDone: (result: CollectionFormResult) => void;
}

const typeOptions: { value: CollectionType; label: string; description: string; icon: typeof Folder }[] = [
  { value: "base", label: "Base", description: "Tabel data biasa, mis. posts atau orders.", icon: Folder },
  { value: "auth", label: "Auth", description: "Pengguna yang bisa login dengan email & password.", icon: KeyRound },
];

export function CollectionFormDialog({ mode, collections, env, onClose, onDone }: CollectionFormDialogProps) {
  return (
    <Dialog open={!!mode} onClose={onClose} labelledBy="collection-form-title">
      {/* key: form baru setiap kali dialog dibuka, supaya state lama tidak terbawa */}
      {mode && (
        <CollectionForm
          key={mode.kind === "rename" ? mode.collection.id : "create"}
          mode={mode}
          collections={collections}
          env={env}
          onCancel={onClose}
          onDone={onDone}
        />
      )}
    </Dialog>
  );
}

interface CollectionFormProps {
  mode: CollectionFormMode;
  collections: Collection[];
  env: "dev" | "production";
  onCancel: () => void;
  onDone: (result: CollectionFormResult) => void;
}

function CollectionForm({ mode, collections, env, onCancel, onDone }: CollectionFormProps) {
  const isRename = mode.kind === "rename";
  const original = isRename ? mode.collection : null;

  const [name, setName] = useState(original?.name ?? "");
  const [type, setType] = useState<CollectionType>("base");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [serverError, setServerError] = useState<string | null>(null);
  const nameId = useId();
  const errorId = useId();

  const trimmed = name.trim();
  const error = validateCollectionName(trimmed, collections, original?.id);
  const unchanged = isRename && trimmed === original?.name;
  const showError = touched && !!error && !unchanged;

  const fields = useMemo(() => (isRename ? [] : defaultFields(type)), [isRename, type]);

  /** Collection lain yang punya relation ke collection ini — ikut diperbarui saat rename. */
  const referencedBy = useMemo(
    () =>
      original
        ? collections.filter((c) => c.id !== original.id && c.fields.some((f) => f.relationTo === original.name)).map((c) => c.name)
        : [],
    [collections, original],
  );

  const previewName = trimmed && !error ? trimmed : isRename ? "nama_baru" : "nama_collection";

  // Pratinjau SQL dari server (dry-run) begitu nama valid.
  const preview = useDryRun(
    (signal) => (isRename ? schemaApi.renameCollection(original!.id, trimmed, { dryRun: true, signal }) : schemaApi.createCollection(trimmed, type, { dryRun: true, signal })),
    `${isRename ? "r" : "c"}|${trimmed}|${type}`,
    !error && !unchanged && trimmed !== "",
  );
  const previewMsg = preview.error ? schemaErrorMessage(preview.error) : null;

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (error || unchanged || busy) return;
    setBusy(true);
    setServerError(null);
    try {
      const result = isRename ? await schemaApi.renameCollection(original!.id, trimmed) : await schemaApi.createCollection(trimmed, type);
      onDone({ kind: isRename ? "rename" : "create", name: trimmed, result });
    } catch (err) {
      setServerError(schemaErrorMessage(err));
      setBusy(false);
    }
  }

  return (
    <form onSubmit={handleSubmit} noValidate>
      <DialogHeader
        id="collection-form-title"
        title={isRename ? "Ubah nama collection" : "Collection baru"}
        description={
          isRename ? (
            <>
              Mengganti nama tabel <span className="font-mono text-fg">{original!.name}</span> beserta endpoint API-nya.
            </>
          ) : (
            "Dibuat sebagai tabel Postgres asli. Field bisa ditambah setelah collection jadi."
          )
        }
        onClose={onCancel}
      />

      <DialogBody>
        {/* Nama */}
        <div className="space-y-1.5">
          <label htmlFor={nameId} className="text-[13px] font-medium">
            Nama
          </label>
          <Input
            id={nameId}
            value={name}
            onChange={(e) => {
              setName(e.target.value.toLowerCase().replace(/\s+/g, "_"));
              setTouched(true);
            }}
            onBlur={() => setTouched(true)}
            placeholder="mis. posts"
            maxLength={NAME_MAX + 10}
            autoFocus
            autoComplete="off"
            spellCheck={false}
            aria-invalid={showError || undefined}
            aria-describedby={errorId}
            className={cn("h-9 font-mono", showError && "border-danger focus-visible:border-danger focus-visible:outline-danger-soft")}
          />
          <p id={errorId} className={cn("text-xs", showError ? "text-danger" : "text-fg-muted")}>
            {showError ? (
              error
            ) : (
              <>
                Endpoint: <span className="font-mono">/api/collections/{previewName}/records</span>
              </>
            )}
          </p>
        </div>

        {/* Tipe — hanya saat membuat; tipe tidak bisa diubah setelah dibuat */}
        {!isRename && (
          <fieldset className="space-y-1.5">
            <legend className="mb-1.5 text-[13px] font-medium">Tipe</legend>
            <div className="grid gap-2 sm:grid-cols-2">
              {typeOptions.map((opt) => (
                <label
                  key={opt.value}
                  className={cn(
                    "flex cursor-pointer gap-3 rounded-md border p-3 transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-primary",
                    type === opt.value ? "border-primary bg-primary-soft/50" : "border-border hover:bg-surface-muted",
                  )}
                >
                  <input
                    type="radio"
                    name="collection-type"
                    value={opt.value}
                    checked={type === opt.value}
                    onChange={() => setType(opt.value)}
                    className="sr-only"
                  />
                  <opt.icon className={cn("mt-0.5 size-4 shrink-0", type === opt.value ? "text-primary" : "text-fg-muted")} aria-hidden="true" />
                  <span>
                    <span className="block text-[13px] font-medium">{opt.label}</span>
                    <span className="block text-xs text-fg-muted">{opt.description}</span>
                  </span>
                </label>
              ))}
            </div>
          </fieldset>
        )}

        {/* Field bawaan */}
        {!isRename && (
          <div className="space-y-1.5">
            <p className="text-[13px] font-medium">Field bawaan</p>
            <div className="flex flex-wrap gap-1.5">
              {fields.map((f) => (
                <span key={f.name} className="inline-flex items-center gap-1 rounded-md border border-border bg-surface-muted px-2 py-1 font-mono text-xs">
                  <FieldTypeIcon type={f.type} className="text-fg-muted" />
                  {f.name}
                  {f.hidden && <span className="text-accent">· hidden</span>}
                </span>
              ))}
            </div>
          </div>
        )}

        {/* Pemberitahuan */}
        {isRename ? (
          <div className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
            <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <p>
                Client yang masih memanggil <span className="font-mono">/api/collections/{original!.name}/…</span> akan menerima 404.
              </p>
              {referencedBy.length > 0 && (
                <p>
                  Relation di <span className="font-mono">{referencedBy.join(", ")}</span> ikut diperbarui otomatis (foreign key tetap utuh).
                </p>
              )}
            </div>
          </div>
        ) : (
          <div className="flex gap-2.5 rounded-md border border-border bg-surface-muted px-3 py-2.5 text-xs text-fg-muted">
            <Lock className="mt-px size-4 shrink-0 text-accent" aria-hidden="true" />
            <p>
              Aman secara default: semua rule kosong, jadi hanya superuser yang bisa mengakses sampai rule diatur di tab{" "}
              <span className="font-medium text-fg">Rules</span>.
            </p>
          </div>
        )}

        {/* Pratinjau DDL dari server — wajib tampil sebelum eksekusi */}
        {(previewMsg || serverError) && (
          <p role="alert" className="flex gap-2 rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            {serverError ?? previewMsg}
          </p>
        )}
        {preview.result?.warnings?.map((w) => (
          <p key={w} className="rounded-md bg-accent-soft px-3 py-2 text-xs text-accent">
            {w}
          </p>
        ))}
        <SqlPreview sql={sqlText(preview.result ?? undefined)} env={env} loading={preview.loading} empty="-- isi nama yang valid untuk melihat SQL dari server" />
      </DialogBody>

      <DialogFooter>
        <Button onClick={onCancel}>Batal</Button>
        <Button type="submit" variant="primary" disabled={unchanged || busy || (touched && !!error)}>
          {busy ? "Menyimpan…" : isRename ? "Simpan nama" : "Buat collection"}
        </Button>
      </DialogFooter>
    </form>
  );
}
