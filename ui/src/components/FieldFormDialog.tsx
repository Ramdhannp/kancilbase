import { useId, useState, type FormEvent } from "react";
import { lockedSuffix } from "@/lib/lock";
import { AlertTriangle, ArrowRight, EyeOff, Info, Lock } from "lucide-react";
import type { Collection, Field, FieldType } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogBody, DialogFooter, DialogHeader, SqlPreview } from "@/components/ui/dialog";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";
import { addColumnSql, alterColumnSql, NAME_MAX, validateFieldName } from "@/lib/collection";
import { canConvert, conversionImpact } from "@/lib/fieldType";
import { cn } from "@/lib/utils";

export type FieldFormMode = { kind: "create" } | { kind: "edit"; field: Field };

interface FieldFormDialogProps {
  mode: FieldFormMode | null;
  collection: Collection;
  collections: Collection[];
  onClose: () => void;
  onSubmit: (field: Field, before: Field | null) => void;
}

const fieldTypes: { type: FieldType; label: string; hint: string }[] = [
  { type: "text", label: "Text", hint: "Teks bebas" },
  { type: "number", label: "Number", hint: "Angka desimal" },
  { type: "bool", label: "Bool", hint: "true / false" },
  { type: "date", label: "Date", hint: "Tanggal & jam" },
  { type: "select", label: "Select", hint: "Pilih dari daftar" },
  { type: "relation", label: "Relation", hint: "Foreign key" },
  { type: "file", label: "File", hint: "Unggahan" },
  { type: "json", label: "JSON", hint: "Data terstruktur" },
];

export function FieldFormDialog({ mode, collection, collections, onClose, onSubmit }: FieldFormDialogProps) {
  return (
    <Dialog open={!!mode} onClose={onClose} labelledBy="field-form-title">
      {mode && (
        <FieldForm
          key={mode.kind === "edit" ? mode.field.name : "create"}
          mode={mode}
          collection={collection}
          collections={collections}
          onCancel={onClose}
          onSubmit={onSubmit}
        />
      )}
    </Dialog>
  );
}

/** Bentuk pembanding yang tidak bergantung urutan key / flag false. */
function canonical(f: Field): string {
  const { system: _system, ...rest } = f;
  const entries = Object.entries(rest).filter(([, v]) => v !== undefined && v !== false);
  return JSON.stringify(entries.sort(([a], [b]) => a.localeCompare(b)));
}

const splitList = (s: string) =>
  s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

interface FieldFormProps {
  mode: FieldFormMode;
  collection: Collection;
  collections: Collection[];
  onCancel: () => void;
  onSubmit: (field: Field, before: Field | null) => void;
}

function FieldForm({ mode, collection, collections, onCancel, onSubmit }: FieldFormProps) {
  const before = mode.kind === "edit" ? mode.field : null;
  const isEdit = !!before;

  const [name, setName] = useState(before?.name ?? "");
  const [type, setType] = useState<FieldType>(before?.type ?? "text");
  const [required, setRequired] = useState(!!before?.required);
  const [hidden, setHidden] = useState(!!before?.hidden);
  const [relationTo, setRelationTo] = useState(before?.relationTo ?? "");
  const [options, setOptions] = useState(before?.options?.join(", ") ?? "");
  const [maxSizeMB, setMaxSizeMB] = useState(String(before?.maxSizeMB ?? 5));
  const [mimeTypes, setMimeTypes] = useState(before?.mimeTypes?.join(", ") ?? "image/png, image/jpeg");
  const [submitted, setSubmitted] = useState(false);

  const ids = { name: useId(), nameErr: useId(), rel: useId(), opts: useId(), size: useId(), mime: useId() };

  const trimmed = name.trim();
  const recordCount = collection.records.length;
  const emptyCount = before ? collection.records.filter((r) => r[before.name] === null || r[before.name] === undefined || r[before.name] === "").length : 0;
  const relationTargets = collections.filter((c) => !c.isSystem);
  const canChangeType = isEdit && fieldTypes.some((t) => t.type !== before.type && canConvert(before.type, t.type));

  function changeType(next: FieldType) {
    setType(next);
    // text → select: isi pilihan dari nilai unik yang sudah ada supaya data lama tetap valid.
    if (isEdit && next === "select" && splitList(options).length === 0) {
      const distinct = [...new Set(collection.records.map((r) => r[before.name]).filter((v) => v !== null && v !== undefined && v !== "").map(String))];
      setOptions(distinct.slice(0, 50).join(", "));
    }
  }

  // ---- Validasi ----
  const errors: Partial<Record<"name" | "type" | "relation" | "options" | "size" | "mime" | "required", string>> = {};
  // Ubah tipe field lama: cek apakah semua nilai di data bisa dikonversi (kalau tidak, ALTER di Postgres gagal).
  const typeChanged = isEdit && type !== before.type;
  const impact = typeChanged ? conversionImpact(collection.records, before.name, before.type, type, splitList(options)) : null;
  if (impact && impact.failed > 0) {
    errors.type = `${impact.failed} record punya nilai yang tidak bisa dikonversi ke ${type}${type === "select" ? " (tidak ada di daftar pilihan)" : ""}. Perbaiki datanya dulu atau pilih tipe lain.`;
  }
  const nameError = validateFieldName(trimmed, collection.fields, before?.name);
  if (nameError) errors.name = nameError;
  if (type === "relation" && !relationTo) errors.relation = "Pilih collection tujuan.";
  if (type === "select") {
    const list = splitList(options);
    if (list.length === 0) errors.options = "Isi minimal satu pilihan.";
    else if (new Set(list).size !== list.length) errors.options = "Ada pilihan yang dobel.";
  }
  if (type === "file") {
    const n = Number(maxSizeMB);
    if (!Number.isFinite(n) || n <= 0 || n > 100) errors.size = "Isi angka 0–100 MB.";
    if (splitList(mimeTypes).some((m) => !/^[a-z]+\/[a-z0-9.+*-]+$/i.test(m))) errors.mime = "Format MIME tidak valid, mis. image/png.";
  }
  if (required && type !== "bool") {
    if (!isEdit && recordCount > 0) {
      errors.required = `Collection ini sudah punya ${recordCount} record. Simpan field sebagai opsional dulu, isi datanya, lalu jadikan wajib.`;
    } else if (isEdit && !before.required && emptyCount > 0) {
      errors.required = `${emptyCount} record masih kosong di field ini. Isi dulu sebelum menjadikannya wajib.`;
    }
  }
  const hasErrors = Object.keys(errors).length > 0;
  const show = (key: keyof typeof errors) => (submitted || key !== "name" || trimmed !== "" ? errors[key] : undefined);

  function buildField(): Field {
    const f: Field = { name: trimmed || "nama_field", type };
    if (required && type !== "bool") f.required = true;
    if (hidden) f.hidden = true;
    if (type === "relation") f.relationTo = relationTo || "…";
    if (type === "select") f.options = splitList(options);
    if (type === "file") {
      f.maxSizeMB = Number(maxSizeMB);
      f.mimeTypes = splitList(mimeTypes);
    }
    return f;
  }

  const draft = buildField();
  const sql = isEdit ? alterColumnSql(collection.name, before, draft) : addColumnSql(collection.name, draft);
  const unchanged = isEdit && canonical(before) === canonical(draft);

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (hasErrors || unchanged) return;
    onSubmit(buildField(), before);
  }

  return (
    <form onSubmit={handleSubmit} noValidate>
      <DialogHeader
        id="field-form-title"
        title={isEdit ? `Ubah field ${before.name}` : "Field baru"}
        description={
          <>
            Di collection <span className="font-mono text-fg">{collection.name}</span>
            {isEdit && (canChangeType ? " · tipe hanya bisa diubah ke tipe yang kompatibel" : ` · tipe ${before.type} tidak bisa diubah setelah dibuat`)}
          </>
        }
        onClose={onCancel}
      />

      <DialogBody>
        {/* Tipe */}
        <fieldset>
          <legend className="mb-1.5 text-[13px] font-medium">Tipe</legend>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {fieldTypes.map((t) => {
              const active = type === t.type;
              const locked = isEdit && !active && !canConvert(before.type, t.type);
              return (
                <label
                  key={t.type}
                  className={cn(
                    "flex flex-col gap-0.5 rounded-md border px-3 py-2 transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-primary",
                    active ? "border-primary bg-primary-soft/50" : "border-border",
                    locked ? "cursor-not-allowed opacity-40" : !active && "cursor-pointer hover:bg-surface-muted",
                  )}
                >
                  <input
                    type="radio"
                    name="field-type"
                    value={t.type}
                    checked={active}
                    disabled={locked}
                    onChange={() => changeType(t.type)}
                    className="sr-only"
                  />
                  <span className="flex items-center gap-1.5 text-[13px] font-medium">
                    <FieldTypeIcon type={t.type} className={active ? "text-primary" : "text-fg-muted"} />
                    {t.label}
                  </span>
                  <span className="text-[11px] text-fg-muted">{t.hint}</span>
                </label>
              );
            })}
          </div>
        </fieldset>

        {impact && (
          <div
            role={impact.failed > 0 ? "alert" : "status"}
            className={cn(
              "flex gap-2 rounded-md px-3 py-2 text-xs",
              impact.failed > 0 ? "bg-danger-soft text-danger" : "bg-info-soft text-info",
            )}
          >
            {impact.failed > 0 ? <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" /> : <Info className="mt-px size-3.5 shrink-0" aria-hidden="true" />}
            <div className="min-w-0 space-y-1">
              <p className="flex flex-wrap items-center gap-1 font-medium">
                Ubah tipe <span className="font-mono">{before!.type}</span>
                <ArrowRight className="size-3" aria-hidden="true" />
                <span className="font-mono">{type}</span>
              </p>
              {impact.failed > 0 ? (
                <>
                  <p>{errors.type}</p>
                  <p>
                    Contoh nilai:{" "}
                    {impact.failedSamples.map((v, i) => (
                      <span key={v}>
                        {i > 0 && ", "}
                        <span className="font-mono break-all">{v.length > 40 ? `${v.slice(0, 40)}…` : v}</span>
                      </span>
                    ))}
                  </p>
                </>
              ) : (
                <p>
                  Semua <span className="font-mono">{impact.ok}</span> record bisa dikonversi
                  {type === "bool" ? "; nilai kosong menjadi false" : ""}. Client yang membaca field ini perlu menyesuaikan tipe datanya.
                </p>
              )}
            </div>
          </div>
        )}

        {/* Nama */}
        <div className="space-y-1.5">
          <label htmlFor={ids.name} className="text-[13px] font-medium">
            Nama
          </label>
          <Input
            id={ids.name}
            value={name}
            onChange={(e) => setName(e.target.value.toLowerCase().replace(/\s+/g, "_"))}
            placeholder="mis. title"
            maxLength={NAME_MAX + 10}
            autoFocus
            autoComplete="off"
            spellCheck={false}
            aria-invalid={!!show("name") || undefined}
            aria-describedby={ids.nameErr}
            className={cn("h-9 font-mono", show("name") && "border-danger")}
          />
          <p id={ids.nameErr} className={cn("text-xs", show("name") ? "text-danger" : "text-fg-muted")}>
            {show("name") ??
              (isEdit && trimmed !== before.name
                ? "Mengganti nama kolom. Client & rule yang memakai nama lama perlu diperbarui."
                : "Huruf kecil, angka, dan “_”.")}
          </p>
        </div>

        {/* Opsi per tipe */}
        {type === "relation" && (
          <div className="space-y-1.5">
            <label htmlFor={ids.rel} className="text-[13px] font-medium">
              Collection tujuan
            </label>
            <select
              id={ids.rel}
              value={relationTo}
              onChange={(e) => setRelationTo(e.target.value)}
              disabled={isEdit}
              aria-invalid={!!show("relation") || undefined}
              className={cn("h-9 w-full rounded-md border border-border bg-surface px-2 font-mono text-[13px] disabled:opacity-60", submitted && errors.relation && "border-danger")}
            >
              <option value="">— pilih —</option>
              {relationTargets.map((c) => (
                <option key={c.id} value={c.name}>
                  {c.name}
                  {lockedSuffix(c, "view")}
                </option>
              ))}
            </select>
            <p className={cn("text-xs", submitted && errors.relation ? "text-danger" : "text-fg-muted")}>
              {submitted && errors.relation ? errors.relation : "Disimpan sebagai uuid dengan foreign key Postgres asli."}
            </p>
            {relationTo && collections.find((c) => c.name === relationTo)?.rules.view === null && (
              <p className="flex gap-1.5 rounded-sm bg-accent-soft px-2 py-1 text-xs text-accent">
                <Lock className="mt-px size-3 shrink-0" aria-hidden="true" />
                <span>
                  Rule view <span className="font-mono">{relationTo}</span> masih kosong, jadi <span className="font-mono">expand</span> relasi ini hanya terisi untuk
                  superuser. Untuk pemanggil lain relasinya dilewati diam-diam.
                </span>
              </p>
            )}
          </div>
        )}

        {type === "select" && (
          <div className="space-y-1.5">
            <label htmlFor={ids.opts} className="text-[13px] font-medium">
              Pilihan
            </label>
            <Input
              id={ids.opts}
              value={options}
              onChange={(e) => setOptions(e.target.value)}
              placeholder="draft, published, archived"
              className={cn("h-9 font-mono", submitted && errors.options && "border-danger")}
            />
            <p className={cn("text-xs", submitted && errors.options ? "text-danger" : "text-fg-muted")}>
              {submitted && errors.options ? errors.options : "Pisahkan dengan koma."}
            </p>
          </div>
        )}

        {type === "file" && (
          <div className="grid gap-4 sm:grid-cols-[8rem_1fr]">
            <div className="space-y-1.5">
              <label htmlFor={ids.size} className="text-[13px] font-medium">
                Maks. ukuran
              </label>
              <div className="relative">
                <Input
                  id={ids.size}
                  type="number"
                  min={1}
                  max={100}
                  value={maxSizeMB}
                  onChange={(e) => setMaxSizeMB(e.target.value)}
                  className={cn("h-9 pr-10 font-mono", errors.size && "border-danger")}
                />
                <span className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 text-xs text-fg-muted">MB</span>
              </div>
              {errors.size && <p className="text-xs text-danger">{errors.size}</p>}
            </div>
            <div className="space-y-1.5">
              <label htmlFor={ids.mime} className="text-[13px] font-medium">
                Tipe MIME yang diizinkan
              </label>
              <Input
                id={ids.mime}
                value={mimeTypes}
                onChange={(e) => setMimeTypes(e.target.value)}
                placeholder="image/png, application/pdf"
                className={cn("h-9 font-mono", errors.mime && "border-danger")}
              />
              <p className={cn("text-xs", errors.mime ? "text-danger" : "text-fg-muted")}>{errors.mime ?? "Kosongkan untuk mengizinkan semua tipe."}</p>
            </div>
          </div>
        )}

        {/* Atribut */}
        <div className="space-y-2">
          {type !== "bool" && (
            <label className="flex cursor-pointer items-start gap-2.5">
              <input type="checkbox" checked={required} onChange={(e) => setRequired(e.target.checked)} className="mt-0.5 size-4 accent-primary" />
              <span>
                <span className="block text-[13px] font-medium">Wajib diisi</span>
                <span className="block text-xs text-fg-muted">Kolom dibuat NOT NULL.</span>
              </span>
            </label>
          )}
          <label className="flex cursor-pointer items-start gap-2.5">
            <input type="checkbox" checked={hidden} onChange={(e) => setHidden(e.target.checked)} className="mt-0.5 size-4 accent-primary" />
            <span>
              <span className="flex items-center gap-1 text-[13px] font-medium">
                <EyeOff className="size-3.5 text-accent" aria-hidden="true" />
                Hidden
              </span>
              <span className="block text-xs text-fg-muted">Tidak pernah dikirim lewat REST maupun realtime — termasuk ke superuser.</span>
            </span>
          </label>
          {errors.required && (
            <p className="flex gap-2 rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
              <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
              {errors.required}
            </p>
          )}
        </div>

        {(type === "select" || type === "file") && (
          <p className="flex gap-2 text-xs text-fg-muted">
            <Info className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            {type === "select" ? "Daftar pilihan" : "Batas ukuran & MIME"} divalidasi di API dan disimpan di metadata <span className="font-mono">_collections</span>.
          </p>
        )}

        <SqlPreview sql={sql} />
      </DialogBody>

      <DialogFooter>
        <Button onClick={onCancel}>Batal</Button>
        <Button type="submit" variant="primary" disabled={unchanged || (submitted && hasErrors) || !!errors.type}>
          {isEdit ? "Simpan perubahan" : "Tambah field"}
        </Button>
      </DialogFooter>
    </form>
  );
}
