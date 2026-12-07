import { AlertTriangle, Ban } from "lucide-react";
import type { Collection, CollectionRecord } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { findReferences, recordLabel } from "@/lib/records";

interface DeleteRecordsDialogProps {
  records: CollectionRecord[] | null;
  collection: Collection;
  collections: Collection[];
  onClose: () => void;
  onConfirm: (ids: Set<string>) => void;
}

export function DeleteRecordsDialog({ records, collection, collections, onClose, onConfirm }: DeleteRecordsDialogProps) {
  const open = !!records && records.length > 0;
  return (
    <Dialog open={open} onClose={onClose} labelledBy="delete-records-title" className="max-w-md">
      {open && <DeleteRecordsBody records={records} collection={collection} collections={collections} onClose={onClose} onConfirm={onConfirm} />}
    </Dialog>
  );
}

function DeleteRecordsBody({ records, collection, collections, onClose, onConfirm }: DeleteRecordsDialogProps & { records: CollectionRecord[] }) {
  const ids = new Set(records.map((r) => r.id));
  // Foreign key RESTRICT: record yang masih dirujuk tidak bisa dihapus.
  const refs = findReferences(collections, collection, ids);
  const blocked = refs.length > 0;
  const n = records.length;

  return (
    <>
      <DialogHeader
        id="delete-records-title"
        title={n === 1 ? "Hapus record ini?" : `Hapus ${n} record?`}
        description={
          <>
            Dari collection <span className="font-mono text-fg">{collection.name}</span>
          </>
        }
        onClose={onClose}
      />
      <DialogBody>
        <ul className="max-h-32 space-y-1 overflow-y-auto text-[13px]">
          {records.slice(0, 5).map((r) => (
            <li key={r.id} className="flex gap-2">
              <span className="font-mono text-xs text-fg-muted">{r.id.slice(0, 8)}</span>
              <span className="truncate">{recordLabel(r)}</span>
            </li>
          ))}
          {n > 5 && <li className="text-xs text-fg-muted">…dan {n - 5} lainnya</li>}
        </ul>

        {blocked ? (
          <div className="flex gap-2.5 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
            <Ban className="mt-px size-4 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <p className="font-semibold">Tidak bisa dihapus: masih dirujuk record lain.</p>
              <ul className="list-disc pl-4">
                {refs.map((ref) => (
                  <li key={`${ref.collection}.${ref.field}`}>
                    <span className="font-mono">{ref.count}</span> record di <span className="font-mono">{ref.collection}.{ref.field}</span>
                  </li>
                ))}
              </ul>
              <p>Hapus atau ubah record yang merujuk terlebih dahulu.</p>
            </div>
          </div>
        ) : (
          <p className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
            <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
            Record yang dihapus tidak bisa dipulihkan.
          </p>
        )}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onClose}>{blocked ? "Tutup" : "Batal"}</Button>
        {!blocked && (
          <Button variant="danger" onClick={() => onConfirm(ids)}>
            Hapus {n === 1 ? "record" : `${n} record`}
          </Button>
        )}
      </DialogFooter>
    </>
  );
}
