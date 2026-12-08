import { useState } from "react";
import { EyeOff, KeyRound, Lock, Pencil, Plus, Trash2 } from "lucide-react";
import type { Collection, CollectionRecord, Field } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { FieldTypeIcon } from "@/components/FieldTypeIcon";
import { FieldFormDialog, type FieldFormMode } from "@/components/FieldFormDialog";
import { DeleteFieldDialog } from "@/components/DeleteFieldDialog";
import { convertValue } from "@/lib/fieldType";

interface FieldsViewProps {
  collection: Collection;
  collections: Collection[];
  onChange: (updated: Collection) => void;
  onNotice: (message: string) => void;
  /** Perubahan skema dimatikan (production tanpa izin eksplisit). */
  schemaLocked?: boolean;
}

function renameKey(record: CollectionRecord, from: string, to: string): CollectionRecord {
  if (from === to) return record;
  const { [from]: value, ...rest } = record;
  return { ...rest, [to]: value, id: record.id };
}

function FieldOptions({ field }: { field: Field }) {
  if (field.relationTo) return <>→ {field.relationTo}</>;
  if (field.options) return <>{field.options.join(" | ")}</>;
  if (field.type === "file") {
    return (
      <>
        ≤ {field.maxSizeMB ?? 5} MB{field.mimeTypes?.length ? ` · ${field.mimeTypes.join(", ")}` : " · semua tipe"}
      </>
    );
  }
  return <>—</>;
}

export function FieldsView({ collection, collections, onChange, onNotice, schemaLocked }: FieldsViewProps) {
  const [formMode, setFormMode] = useState<FieldFormMode | null>(null);
  const [deleting, setDeleting] = useState<Field | null>(null);
  const readOnly = collection.isSystem || !!schemaLocked;

  function handleSubmit(field: Field, before: Field | null) {
    if (!before) {
      // Field baru masuk sebelum created_at/updated_at.
      const idx = collection.fields.findIndex((f) => f.name === "created_at");
      const fields = [...collection.fields];
      fields.splice(idx === -1 ? fields.length : idx, 0, field);
      onChange({
        ...collection,
        fields,
        records: collection.records.map((r) => ({ ...r, [field.name]: field.type === "bool" ? false : null })),
      });
      onNotice(`Field ${field.name} ditambahkan.`);
    } else {
      onChange({
        ...collection,
        fields: collection.fields.map((f) => (f.name === before.name ? field : f)),
        records: collection.records.map((r) => {
          const renamed = renameKey(r, before.name, field.name);
          if (before.type === field.type) return renamed;
          // Tipe berubah: nilai dikonversi seperti USING di ALTER COLUMN (form sudah memblokir nilai yang gagal).
          const c = convertValue(renamed[field.name], before.type, field.type, field.options);
          return { ...renamed, [field.name]: c.ok ? c.value : null };
        }),
      });
      onNotice(before.type !== field.type ? `Field ${field.name} diubah ke tipe ${field.type}.` : `Field ${field.name} diperbarui.`);
    }
    setFormMode(null);
  }

  function handleDelete(field: Field) {
    onChange({
      ...collection,
      fields: collection.fields.filter((f) => f.name !== field.name),
      records: collection.records.map((r) => {
        const { [field.name]: _removed, ...rest } = r;
        return { ...rest, id: r.id };
      }),
    });
    onNotice(`Field ${field.name} dihapus.`);
    setDeleting(null);
  }

  return (
    <div className="min-h-0 flex-1 overflow-auto p-4">
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <p className="text-xs text-fg-muted">
          <span className="font-mono text-fg">{collection.fields.length}</span> field · urutan sesuai kolom tabel
        </p>
        {readOnly ? (
          <Badge tone="accent" className="ml-auto">
            <Lock className="size-3" aria-hidden="true" />
            {collection.isSystem ? "Collection sistem — hanya baca" : "Skema terkunci di production"}
          </Badge>
        ) : (
          <Button variant="primary" className="ml-auto" onClick={() => setFormMode({ kind: "create" })}>
            <Plus aria-hidden="true" />
            Field baru
          </Button>
        )}
      </div>

      <div className="overflow-x-auto rounded-lg border border-border bg-surface">
        <table className="w-full text-[13px]">
          <thead className="bg-surface-muted text-left text-xs text-fg-muted">
            <tr>
              <th scope="col" className="px-4 py-2 font-medium">Nama</th>
              <th scope="col" className="px-4 py-2 font-medium">Tipe</th>
              <th scope="col" className="px-4 py-2 font-medium">Opsi</th>
              <th scope="col" className="px-4 py-2 font-medium">Atribut</th>
              <th scope="col" className="w-24 px-4 py-2 text-right font-medium">
                <span className="sr-only">Aksi</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {collection.fields.map((f) => (
              <tr key={f.name} className="border-t border-border hover:bg-surface-muted/60">
                <td className="px-4 py-2.5">
                  <span className="inline-flex items-center gap-1.5 font-mono text-xs font-semibold">
                    {f.name === "id" && <KeyRound className="size-3.5 text-accent" aria-label="Primary key" />}
                    {f.name}
                  </span>
                </td>
                <td className="px-4 py-2.5">
                  <span className="inline-flex items-center gap-1.5 font-mono text-xs text-fg-muted">
                    <FieldTypeIcon type={f.type} />
                    {f.name === "id" ? "uuid" : f.type}
                  </span>
                </td>
                <td className="px-4 py-2.5 font-mono text-xs text-fg-muted">
                  <FieldOptions field={f} />
                </td>
                <td className="px-4 py-2.5">
                  <div className="flex flex-wrap gap-1">
                    {f.system && <Badge>sistem</Badge>}
                    {f.required && !f.system && <Badge tone="danger">wajib</Badge>}
                    {f.hidden && (
                      <Badge tone="accent">
                        <EyeOff className="size-3" aria-hidden="true" />
                        hidden
                      </Badge>
                    )}
                  </div>
                </td>
                <td className="px-4 py-1.5 text-right whitespace-nowrap">
                  {f.system || readOnly ? (
                    <Lock className="ml-auto size-3.5 text-fg-muted/60" aria-label="Field sistem tidak bisa diubah" />
                  ) : (
                    <div className="flex justify-end gap-0.5">
                      <Button size="icon" variant="ghost" onClick={() => setFormMode({ kind: "edit", field: f })} aria-label={`Ubah field ${f.name}`}>
                        <Pencil aria-hidden="true" />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="hover:bg-danger-soft hover:text-danger"
                        onClick={() => setDeleting(f)}
                        aria-label={`Hapus field ${f.name}`}
                      >
                        <Trash2 aria-hidden="true" />
                      </Button>
                    </div>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {collection.fields.some((f) => f.hidden) && (
        <p className="mt-3 text-xs text-fg-muted">
          Field <span className="font-semibold">hidden</span> tidak pernah dikirim lewat REST maupun realtime, termasuk ke superuser.
        </p>
      )}

      <FieldFormDialog mode={formMode} collection={collection} collections={collections} onClose={() => setFormMode(null)} onSubmit={handleSubmit} />
      <DeleteFieldDialog field={deleting} collection={collection} onClose={() => setDeleting(null)} onConfirm={handleDelete} />
    </div>
  );
}
