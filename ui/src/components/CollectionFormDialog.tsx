import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, Folder, KeyRound, Lock, X } from "lucide-react";
import type { Collection, CollectionType } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";
import { createTableSql, defaultFields, renameTableSql, validateCollectionName, NAME_MAX } from "@/lib/collection";
import { cn } from "@/lib/utils";

export type CollectionFormMode = { kind: "create" } | { kind: "rename"; collection: Collection };

export type CollectionFormResult =
  | { kind: "create"; name: string; type: CollectionType }
  | { kind: "rename"; id: string; name: string };

interface CollectionFormDialogProps {
  /** null = dialog tertutup */
  mode: CollectionFormMode | null;
  collections: Collection[];
  onClose: () => void;
  onSubmit: (result: CollectionFormResult) => void;
}

const typeOptions: { value: CollectionType; label: string; description: string; icon: typeof Folder }[] = [
  { value: "base", label: "Base", description: "Tabel data biasa, mis. posts atau orders.", icon: Folder },
  { value: "auth", label: "Auth", description: "Pengguna yang bisa login dengan email & password.", icon: KeyRound },
];

export function CollectionFormDialog({ mode, collections, onClose, onSubmit }: CollectionFormDialogProps) {
  const ref = useRef<HTMLDialogElement>(null);

  // Sinkronkan prop `mode` dengan dialog native.
  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    if (mode && !dialog.open) dialog.showModal();
    if (!mode && dialog.open) dialog.close();
  }, [mode]);

  return (
    <dialog
      ref={ref}
      onClose={onClose}
      onClick={(e) => e.target === ref.current && onClose()}
      aria-labelledby="collection-form-title"
      className="m-auto w-[calc(100%-2rem)] max-w-xl rounded-lg border border-border bg-surface p-0 text-fg shadow-xl backdrop:bg-fg/50"
    >
      {/* key: form baru setiap kali dialog dibuka, supaya state lama tidak terbawa */}
      {mode && (
        <CollectionForm
          key={mode.kind === "rename" ? mode.collection.id : "create"}
          mode={mode}
          collections={collections}
          onCancel={onClose}
          onSubmit={onSubmit}
        />
      )}
    </dialog>
  );
}

interface CollectionFormProps {
  mode: CollectionFormMode;
  collections: Collection[];
  onCancel: () => void;
  onSubmit: (result: CollectionFormResult) => void;
}

function CollectionForm({ mode, collections, onCancel, onSubmit }: CollectionFormProps) {
  const isRename = mode.kind === "rename";
  const original = isRename ? mode.collection : null;

  const [name, setName] = useState(original?.name ?? "");
  const [type, setType] = useState<CollectionType>("base");
  const [touched, setTouched] = useState(false);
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
  const ddl = isRename ? renameTableSql(original!.name, previewName) : createTableSql(previewName, fields);

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (error || unchanged) return;
    onSubmit(isRename ? { kind: "rename", id: original!.id, name: trimmed } : { kind: "create", name: trimmed, type });
  }

  return (
    <form onSubmit={handleSubmit} noValidate>
      <header className="flex items-start gap-3 border-b border-border px-5 py-4">
        <div className="min-w-0 flex-1">
          <h2 id="collection-form-title" className="text-base font-semibold">
            {isRename ? "Ubah nama collection" : "Collection baru"}
          </h2>
          <p className="mt-0.5 text-xs text-fg-muted">
            {isRename ? (
              <>
                Mengganti nama tabel <span className="font-mono text-fg">{original!.name}</span> beserta endpoint API-nya.
              </>
            ) : (
              "Dibuat sebagai tabel Postgres asli. Field bisa ditambah setelah collection jadi."
            )}
          </p>
        </div>
        <Button size="icon" variant="ghost" onClick={onCancel} aria-label="Tutup">
          <X aria-hidden="true" />
        </Button>
      </header>

      <div className="max-h-[65vh] space-y-5 overflow-y-auto px-5 py-4">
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

        {/* Pratinjau DDL — wajib tampil sebelum eksekusi */}
        <div className="space-y-1.5">
          <div className="flex items-center gap-2">
            <p className="text-[13px] font-medium">Pratinjau SQL</p>
            <Badge tone="accent">mode dev</Badge>
          </div>
          <pre className="overflow-x-auto rounded-md bg-sidebar px-3 py-2.5 font-mono text-xs leading-relaxed text-sidebar-text">
            <code>{ddl}</code>
          </pre>
          <p className="text-xs text-fg-muted">
            Disimpan juga sebagai file migrasi di <span className="font-mono">migrations/</span> untuk di-commit.
          </p>
        </div>
      </div>

      <footer className="flex justify-end gap-2 border-t border-border px-5 py-3">
        <Button onClick={onCancel}>Batal</Button>
        <Button type="submit" variant="primary" disabled={unchanged || (touched && !!error)}>
          {isRename ? "Simpan nama" : "Buat collection"}
        </Button>
      </footer>
    </form>
  );
}
