import { useId, useState, type FormEvent } from "react";
import { AlertTriangle } from "lucide-react";
import type { Collection, Field, RuleOperation } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogBody, DialogFooter, DialogHeader, SqlPreview } from "@/components/ui/dialog";
import { dropColumnSql } from "@/lib/collection";

interface DeleteFieldDialogProps {
  field: Field | null;
  collection: Collection;
  onClose: () => void;
  onConfirm: (field: Field) => void;
}

export function DeleteFieldDialog({ field, collection, onClose, onConfirm }: DeleteFieldDialogProps) {
  return (
    <Dialog open={!!field} onClose={onClose} labelledBy="delete-field-title" className="max-w-lg">
      {field && <DeleteFieldForm key={field.name} field={field} collection={collection} onCancel={onClose} onConfirm={onConfirm} />}
    </Dialog>
  );
}

function DeleteFieldForm({ field, collection, onCancel, onConfirm }: { field: Field; collection: Collection; onCancel: () => void; onConfirm: (field: Field) => void }) {
  const [confirmText, setConfirmText] = useState("");
  const inputId = useId();

  const filled = collection.records.filter((r) => r[field.name] !== null && r[field.name] !== undefined && r[field.name] !== "").length;
  // Rule yang menyebut field ini akan error setelah field dihapus.
  const fieldPattern = new RegExp(`(^|[^\\w.@])${field.name}(\\b|\\.)`);
  const rulesUsing = (Object.entries(collection.rules) as [RuleOperation, string | null][])
    .filter(([, rule]) => rule && fieldPattern.test(rule))
    .map(([op]) => op);

  const canDelete = confirmText === field.name;

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (canDelete) onConfirm(field);
  }

  return (
    <form onSubmit={handleSubmit}>
      <DialogHeader
        id="delete-field-title"
        title={
          <>
            Hapus field <span className="font-mono">{field.name}</span>?
          </>
        }
        description={
          <>
            Dari collection <span className="font-mono text-fg">{collection.name}</span>
          </>
        }
        onClose={onCancel}
      />
      <DialogBody>
        <div className="flex gap-2.5 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
          <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
          <div className="space-y-1">
            <p className="font-semibold">Data yang terhapus tidak bisa dipulihkan.</p>
            <p>
              {filled > 0 ? (
                <>
                  Nilai field ini di <span className="font-mono">{filled}</span> record akan hilang.
                </>
              ) : (
                "Field ini belum berisi data."
              )}{" "}
              Struktur kolom bisa dikembalikan dengan <span className="font-mono">kancil migrate down</span>, tetapi datanya tidak. Backup dulu bila perlu.
            </p>
            {rulesUsing.length > 0 && (
              <p>
                Rule <span className="font-mono">{rulesUsing.join(", ")}</span> masih memakai field ini dan perlu diperbarui.
              </p>
            )}
          </div>
        </div>

        <SqlPreview sql={dropColumnSql(collection.name, field.name)} />

        <div className="space-y-1.5">
          <label htmlFor={inputId} className="text-[13px]">
            Ketik <span className="font-mono font-semibold">{field.name}</span> untuk konfirmasi
          </label>
          <Input id={inputId} value={confirmText} onChange={(e) => setConfirmText(e.target.value)} autoFocus autoComplete="off" spellCheck={false} className="h-9 font-mono" />
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel}>Batal</Button>
        <Button type="submit" variant="danger" disabled={!canDelete}>
          Hapus field
        </Button>
      </DialogFooter>
    </form>
  );
}
