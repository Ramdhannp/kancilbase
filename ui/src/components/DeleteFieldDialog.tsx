import { useId, useState, type FormEvent } from "react";
import { AlertTriangle } from "lucide-react";
import type { Collection, Field } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogBody, DialogFooter, DialogHeader, SqlPreview } from "@/components/ui/dialog";
import { schemaApi, schemaErrorMessage, sqlText, type SchemaResult } from "@/lib/schemaApi";
import { useDryRun } from "@/lib/useDryRun";

interface DeleteFieldDialogProps {
  field: Field | null;
  collection: Collection;
  env: "dev" | "production";
  onClose: () => void;
  /** Dipanggil setelah server berhasil menghapus field. */
  onDone: (field: Field, result: SchemaResult) => void;
}

export function DeleteFieldDialog({ field, collection, env, onClose, onDone }: DeleteFieldDialogProps) {
  return (
    <Dialog open={!!field} onClose={onClose} labelledBy="delete-field-title" className="max-w-lg">
      {field && <DeleteFieldForm key={field.name} field={field} collection={collection} env={env} onCancel={onClose} onDone={onDone} />}
    </Dialog>
  );
}

function DeleteFieldForm({ field, collection, env, onCancel, onDone }: { field: Field; collection: Collection; env: "dev" | "production"; onCancel: () => void; onDone: (field: Field, result: SchemaResult) => void }) {
  const [confirmText, setConfirmText] = useState("");
  const [busy, setBusy] = useState(false);
  const [serverError, setServerError] = useState<string | null>(null);
  const inputId = useId();

  // Dampak (jumlah baris terdampak), SQL, dan kata konfirmasi dihitung server lewat dry-run.
  const preview = useDryRun((signal) => schemaApi.deleteField(collection.id, field.name, { dryRun: true, signal }), `${collection.id}|${field.name}`, true, 0);
  const res = preview.result;
  const word = res ? (res.confirmWord ?? field.name) : null;
  const canDelete = !!res && !busy && confirmText === word;
  const rows = res?.impacts?.find((i) => i.rows !== undefined)?.rows;

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!canDelete || !word) return;
    setBusy(true);
    setServerError(null);
    try {
      const done = await schemaApi.deleteField(collection.id, field.name, res?.confirmWord ? { confirm: res.confirmWord } : {});
      onDone(field, done);
    } catch (err) {
      setServerError(schemaErrorMessage(err));
      setBusy(false);
    }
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
              {preview.loading && !res ? (
                "Menghitung dampak…"
              ) : rows !== undefined && rows > 0 ? (
                <>
                  Nilai field ini di <span className="font-mono">{rows}</span> record akan hilang.
                </>
              ) : res ? (
                "Field ini belum berisi data."
              ) : null}{" "}
              Struktur kolom bisa dikembalikan dengan <span className="font-mono">kancil migrate down</span>, tetapi datanya tidak. Backup dulu bila perlu.
            </p>
            {res?.warnings?.filter((w) => !/record hilang/.test(w)).map((w) => <p key={w}>{w}</p>)}
          </div>
        </div>

        {(preview.error || serverError) && (
          <p role="alert" className="rounded-md bg-danger-soft px-3 py-2 text-xs text-danger">
            {serverError ?? schemaErrorMessage(preview.error)}
          </p>
        )}

        <SqlPreview sql={sqlText(res ?? undefined)} env={env} loading={preview.loading} empty="-- menunggu server" />

        <div className="space-y-1.5">
          <label htmlFor={inputId} className="text-[13px]">
            Ketik <span className="font-mono font-semibold">{word ?? field.name}</span> untuk konfirmasi
          </label>
          <Input id={inputId} value={confirmText} onChange={(e) => setConfirmText(e.target.value)} autoFocus autoComplete="off" spellCheck={false} className="h-9 font-mono" />
        </div>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onCancel}>Batal</Button>
        <Button type="submit" variant="danger" disabled={!canDelete}>
          {busy ? "Menghapus…" : "Hapus field"}
        </Button>
      </DialogFooter>
    </form>
  );
}
