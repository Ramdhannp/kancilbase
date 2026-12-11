import { useState } from "react";
import { AlertTriangle, Ban, Loader2 } from "lucide-react";
import type { Collection, CollectionRecord } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { recordLabel } from "@/lib/records";
import { deleteRecord } from "@/lib/recordsApi";
import { ApiError } from "@/lib/http";

interface DeleteRecordsDialogProps {
  records: CollectionRecord[] | null;
  collection: Collection;
  onClose: () => void;
  /** Dipanggil setelah penghapusan selesai: id yang terhapus dan jumlah yang gagal. */
  onDone: (deleted: string[], failed: number) => void;
}

export function DeleteRecordsDialog({ records, collection, onClose, onDone }: DeleteRecordsDialogProps) {
  const open = !!records && records.length > 0;
  return (
    <Dialog open={open} onClose={onClose} labelledBy="delete-records-title" className="max-w-md">
      {open && <DeleteRecordsBody key={records.map((r) => r.id).join(",")} records={records} collection={collection} onClose={onClose} onDone={onDone} />}
    </Dialog>
  );
}

interface Failure {
  id: string;
  message: string;
}

function DeleteRecordsBody({ records, collection, onClose, onDone }: DeleteRecordsDialogProps & { records: CollectionRecord[] }) {
  const [busy, setBusy] = useState(false);
  const [failures, setFailures] = useState<Failure[]>([]);
  const [removed, setRemoved] = useState<string[]>([]);
  const n = records.length;
  const finished = failures.length > 0;

  /** Hapus satu per satu (DELETE per record); yang gagal (mis. 409 masih dirujuk) dirangkum di dialog. */
  async function run(targets: CollectionRecord[]) {
    setBusy(true);
    const ok: string[] = [];
    const bad: Failure[] = [];
    for (const r of targets) {
      try {
        await deleteRecord(collection.name, r.id);
        ok.push(r.id);
      } catch (e) {
        bad.push({ id: r.id, message: e instanceof ApiError ? e.message : "Gagal menghapus." });
      }
    }
    setBusy(false);
    const all = [...removed, ...ok];
    setRemoved(all);
    setFailures(bad);
    if (bad.length === 0) {
      onDone(all, 0);
      onClose();
    } else {
      onDone(ok, bad.length);
    }
  }

  const remaining = records.filter((r) => !removed.includes(r.id));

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

        {finished ? (
          <div role="alert" className="flex gap-2.5 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
            <Ban className="mt-px size-4 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <p className="font-semibold">
                {removed.length > 0 ? `${removed.length} record terhapus, ${failures.length} gagal.` : "Tidak bisa dihapus."}
              </p>
              <ul className="list-disc pl-4">
                {failures.slice(0, 5).map((f) => (
                  <li key={f.id}>
                    <span className="font-mono">{f.id.slice(0, 8)}</span>: {f.message}
                  </li>
                ))}
              </ul>
            </div>
          </div>
        ) : (
          <p className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
            <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
            Record yang dihapus tidak bisa dipulihkan. Record yang masih dirujuk record lain ditolak server.
          </p>
        )}
      </DialogBody>
      <DialogFooter>
        <Button onClick={onClose}>{finished ? "Tutup" : "Batal"}</Button>
        {remaining.length > 0 && (
          <Button variant="danger" disabled={busy} onClick={() => run(remaining)}>
            {busy && <Loader2 className="animate-spin" aria-hidden="true" />}
            {finished ? "Coba lagi" : `Hapus ${remaining.length === 1 ? "record" : `${remaining.length} record`}`}
          </Button>
        )}
      </DialogFooter>
    </>
  );
}
