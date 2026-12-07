import { useId, useState, type FormEvent } from "react";
import { AlertTriangle, Link2 } from "lucide-react";
import type { Collection } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogBody, DialogFooter, DialogHeader, SqlPreview } from "@/components/ui/dialog";
import { dropTableSql, incomingRelations } from "@/lib/collection";

interface DeleteCollectionDialogProps {
  collection: Collection | null;
  collections: Collection[];
  env: "dev" | "production";
  onClose: () => void;
  onConfirm: (collection: Collection) => void;
}

export function DeleteCollectionDialog({ collection, collections, env, onClose, onConfirm }: DeleteCollectionDialogProps) {
  return (
    <Dialog open={!!collection} onClose={onClose} labelledBy="delete-collection-title" className="max-w-lg">
      {collection && <DeleteCollectionForm key={collection.id} collection={collection} collections={collections} env={env} onCancel={onClose} onConfirm={onConfirm} />}
    </Dialog>
  );
}

function DeleteCollectionForm({
  collection,
  collections,
  env,
  onCancel,
  onConfirm,
}: {
  collection: Collection;
  collections: Collection[];
  env: "dev" | "production";
  onCancel: () => void;
  onConfirm: (collection: Collection) => void;
}) {
  const [confirmText, setConfirmText] = useState("");
  const inputId = useId();
  // Relation dari collection lain = foreign key; DROP TABLE akan ditolak Postgres, jadi hapus diblokir.
  const blockers = incomingRelations(collection.name, collections);
  const records = collection.records.length;
  const canDelete = blockers.length === 0 && confirmText === collection.name;

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (canDelete) onConfirm(collection);
  }

  return (
    <form onSubmit={handleSubmit}>
      <DialogHeader
        id="delete-collection-title"
        title={
          <>
            Hapus collection <span className="font-mono">{collection.name}</span>?
          </>
        }
        description={
          <>
            Tabel, semua record, dan metadata di <span className="font-mono">_collections</span> ikut terhapus.
          </>
        }
        onClose={onCancel}
      />
      <DialogBody>
        {blockers.length > 0 ? (
          <div role="alert" className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
            <Link2 className="mt-px size-4 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <p className="font-semibold">Masih dipakai field relation lain.</p>
              <p>Hapus atau ubah field berikut lebih dulu, lalu coba lagi:</p>
              <ul className="list-inside list-disc font-mono">
                {blockers.map((b) => (
                  <li key={`${b.collection}.${b.field}`}>
                    {b.collection}.{b.field}
                  </li>
                ))}
              </ul>
            </div>
          </div>
        ) : (
          <div className="flex gap-2.5 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
            <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <p className="font-semibold">Data yang terhapus tidak bisa dipulihkan.</p>
              <p>
                {records > 0 ? (
                  <>
                    <span className="font-mono">{records}</span> record akan hilang.
                  </>
                ) : (
                  "Collection ini belum berisi record."
                )}{" "}
                Struktur tabel bisa dikembalikan dengan <span className="font-mono">kancil migrate down</span>, tetapi datanya tidak. Backup dulu bila perlu.
              </p>
              {env === "dev" && <p>File migrasi baru akan dibuat di folder migrations/ untuk di-commit.</p>}
            </div>
          </div>
        )}

        <SqlPreview sql={dropTableSql(collection.name)} />

        <div className="space-y-1.5">
          <label htmlFor={inputId} className="text-[13px]">
            Ketik <span className="font-mono font-semibold">{collection.name}</span> untuk konfirmasi
          </label>
          <Input
            id={inputId}
            value={confirmText}
            onChange={(e) => setConfirmText(e.target.value)}
            disabled={blockers.length > 0}
            autoFocus
            autoComplete="off"
            spellCheck={false}
            className="h-9 font-mono"
          />
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel}>Batal</Button>
        <Button type="submit" variant="danger" disabled={!canDelete}>
          Hapus collection
        </Button>
      </DialogFooter>
    </form>
  );
}
