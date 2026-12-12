import { useEffect, useId, useMemo, useRef, useState, type DragEvent } from "react";
import { AlertCircle, CheckCircle2, Globe, KeyRound, Loader2, RotateCcw, UploadCloud, X } from "lucide-react";
import type { UploadTarget } from "@/data/files";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogHeader } from "@/components/ui/dialog";
import { formatSize } from "@/lib/files";
import { uploadErrorMessage, uploadFile } from "@/lib/filesApi";
import { validateSelection } from "@/lib/upload";
import { cn } from "@/lib/utils";

type Phase = "idle" | "uploading" | "done" | "failed";

interface Item {
  key: string;
  file: File;
  /** 0–100 selama mengunggah. */
  progress: number;
  state: "queued" | "uploading" | "done" | "failed";
  error?: string;
}

interface UploadDialogProps {
  open: boolean;
  onClose: () => void;
  /** Field bertipe file yang bisa dituju (dari skema collection). */
  targets: UploadTarget[];
  /** Dipanggil saat dialog ditutup dengan jumlah berkas yang berhasil diunggah. */
  onUploaded: (count: number) => void;
}

const targetKey = (t: UploadTarget) => `${t.collection}.${t.field}`;
const uid = () => Math.random().toString(36).slice(2, 10);

export function UploadDialog({ open, onClose, targets, onUploaded }: UploadDialogProps) {
  const titleId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const [targetId, setTargetId] = useState(targets[0] ? targetKey(targets[0]) : "");
  const [items, setItems] = useState<Item[]>([]);
  const [phase, setPhase] = useState<Phase>("idle");
  const [dragging, setDragging] = useState(false);
  const abort = useRef<AbortController | null>(null);

  const target = targets.find((t) => targetKey(t) === targetId) ?? targets[0];
  const checks = useMemo(() => (target ? validateSelection(items.map((i) => ({ name: i.file.name, size: i.file.size, type: i.file.type })), target) : []), [items, target]);
  const valid = items.filter((_, i) => !checks[i]?.problem && items[i].state !== "done");
  const invalidCount = items.filter((_, i) => checks[i]?.problem).length;

  useEffect(() => {
    if (!open) {
      abort.current?.abort();
      setItems([]);
      setPhase("idle");
    } else if (!targets.some((t) => targetKey(t) === targetId) && targets[0]) setTargetId(targetKey(targets[0]));
  }, [open, targets, targetId]);
  useEffect(() => () => abort.current?.abort(), []);

  if (!target) return null;

  function add(list: FileList | File[]) {
    const incoming = [...list].map((file) => ({ key: uid(), file, progress: 0, state: "queued" as const }));
    // Field satu berkas: pilihan baru menggantikan yang lama.
    setItems((cur) => (target.maxFiles === 1 ? incoming.slice(0, 1) : [...cur, ...incoming]));
    setPhase("idle");
  }
  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setDragging(false);
    if (phase !== "uploading") add(e.dataTransfer.files);
  };

  const patchItem = (key: string, patch: Partial<Item>) => setItems((cur) => cur.map((i) => (i.key === key ? { ...i, ...patch } : i)));

  /** Unggah berurutan (satu per satu) supaya batas laju dan kuota server dihormati. */
  async function start(only?: string[]) {
    const keys = new Set(only ?? valid.map((i) => i.key));
    const queue = items.filter((i) => keys.has(i.key));
    const ctrl = new AbortController();
    abort.current = ctrl;
    setPhase("uploading");
    setItems((cur) => cur.map((i) => (keys.has(i.key) ? { ...i, state: "queued", progress: 0, error: undefined } : i)));
    let anyFailed = false;
    for (const it of queue) {
      if (ctrl.signal.aborted) return;
      patchItem(it.key, { state: "uploading", progress: 0 });
      try {
        await uploadFile(target.collection, target.field, it.file, (pct) => patchItem(it.key, { progress: pct }), ctrl.signal);
        patchItem(it.key, { state: "done", progress: 100 });
      } catch (e) {
        if (e instanceof DOMException && e.name === "AbortError") return;
        anyFailed = true;
        patchItem(it.key, { state: "failed", error: uploadErrorMessage(e) });
      }
    }
    setPhase(anyFailed ? "failed" : "done");
  }

  function cancel() {
    abort.current?.abort();
    setItems((cur) => cur.map((i) => (i.state === "uploading" ? { ...i, state: "queued", progress: 0 } : i)));
    setPhase("idle");
  }

  function finish() {
    onUploaded(items.filter((i) => i.state === "done").length);
    onClose();
  }

  const busy = phase === "uploading";
  const doneCount = items.filter((i) => i.state === "done").length;
  const failed = items.filter((i) => i.state === "failed");

  return (
    <Dialog open={open} onClose={busy ? () => cancel() : finish} onCancel={(e) => busy && e.preventDefault()} labelledBy={titleId}>
      <DialogHeader id={titleId} title="Unggah berkas" description="Berkas berstatus “belum dipasang” sampai record yang memuatnya disimpan." onClose={busy ? cancel : finish} />
      <div className="max-h-[70dvh] space-y-4 overflow-auto px-5 py-4">
        <div>
          <label htmlFor="upload-target" className="mb-1 block text-xs font-medium text-fg-muted">
            Field tujuan
          </label>
          <select
            id="upload-target"
            value={targetId}
            disabled={busy}
            onChange={(e) => {
              setTargetId(e.target.value);
              setItems([]);
              setPhase("idle");
            }}
            className="h-9 w-full rounded-md border border-border bg-surface px-2 font-mono text-[13px] disabled:opacity-50"
          >
            {targets.map((t) => (
              <option key={targetKey(t)} value={targetKey(t)}>
                {targetKey(t)}
              </option>
            ))}
          </select>
          <p className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-muted">
            <span>Maks. {target.maxSizeMB} MB</span>
            <span>· {target.maxFiles === 1 ? "satu berkas" : `sampai ${target.maxFiles} berkas`}</span>
            <span>· {target.mimeTypes.length ? target.mimeTypes.join(", ") : "semua tipe"}</span>
            <Badge tone={target.public ? "primary" : "neutral"}>
              {target.public ? <Globe className="size-3" aria-hidden="true" /> : <KeyRound className="size-3" aria-hidden="true" />}
              {target.public ? "publik" : "bertanda tangan"}
            </Badge>
          </p>
        </div>

        <div
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={onDrop}
          className={cn("rounded-lg border-2 border-dashed p-5 text-center transition-colors", dragging ? "border-primary bg-primary-soft/40" : "border-border", busy && "opacity-50")}
        >
          <UploadCloud className="mx-auto size-7 text-fg-muted" aria-hidden="true" />
          <p className="mt-1 text-[13px]">Seret berkas ke sini, atau</p>
          <Button className="mt-2" disabled={busy} onClick={() => inputRef.current?.click()}>
            Pilih berkas
          </Button>
          <input
            ref={inputRef}
            type="file"
            multiple={target.maxFiles > 1}
            accept={target.mimeTypes.join(",")}
            aria-label="Pilih berkas untuk diunggah"
            className="sr-only"
            onChange={(e) => {
              if (e.target.files) add(e.target.files);
              e.target.value = "";
            }}
          />
        </div>

        {items.length > 0 && (
          <ul aria-label="Berkas dipilih" className="divide-y divide-border rounded-lg border border-border">
            {items.map((i, idx) => {
              const problem = checks[idx].problem;
              return (
                <li key={i.key} className="px-3 py-2 text-[13px]">
                  <div className="flex items-center gap-2">
                    {i.state === "done" ? (
                      <CheckCircle2 className="size-4 shrink-0 text-primary" aria-hidden="true" />
                    ) : i.state === "uploading" ? (
                      <Loader2 className="size-4 shrink-0 animate-spin text-fg-muted" aria-hidden="true" />
                    ) : problem || i.state === "failed" ? (
                      <AlertCircle className="size-4 shrink-0 text-danger" aria-hidden="true" />
                    ) : null}
                    <span className="min-w-0 flex-1 truncate font-medium">{i.file.name}</span>
                    <span className="shrink-0 font-mono text-xs text-fg-muted">{formatSize(i.file.size)}</span>
                    {!busy && i.state !== "done" && (
                      <button type="button" onClick={() => setItems((cur) => cur.filter((x) => x.key !== i.key))} className="rounded p-1 text-fg-muted hover:bg-surface-muted hover:text-fg" aria-label={`Buang ${i.file.name}`}>
                        <X className="size-3.5" aria-hidden="true" />
                      </button>
                    )}
                  </div>
                  {(i.state === "uploading" || i.state === "failed") && (
                    <div role="progressbar" aria-label={`Unggah ${i.file.name}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(i.progress)} className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-surface-muted">
                      <div className={cn("h-full transition-[width]", i.state === "failed" ? "bg-danger" : "bg-primary")} style={{ width: `${i.progress}%` }} />
                    </div>
                  )}
                  {(problem || i.error) && (
                    <p role="alert" className="mt-1 text-xs text-danger">
                      {i.error ?? problem}
                    </p>
                  )}
                </li>
              );
            })}
          </ul>
        )}

        <p className="text-[11px] text-fg-muted">Tipe dicek ulang di server dari isi berkas, bukan dari ekstensi. Nama berkas diacak saat disimpan.</p>
      </div>

      <footer className="flex flex-wrap items-center gap-2 border-t border-border px-5 py-3">
        <p className="min-w-0 flex-1 text-xs text-fg-muted" aria-live="polite">
          {phase === "done"
            ? `${doneCount} berkas terunggah.`
            : phase === "failed"
              ? `${failed.length} gagal, ${doneCount} terunggah.`
              : items.length === 0
                ? "Belum ada berkas dipilih."
                : `${valid.length} siap diunggah${invalidCount ? `, ${invalidCount} perlu diperbaiki` : ""}.`}
        </p>
        {busy ? (
          <Button onClick={cancel}>Batalkan</Button>
        ) : phase === "done" ? (
          <Button variant="primary" onClick={finish}>
            Selesai
          </Button>
        ) : phase === "failed" ? (
          <>
            <Button onClick={finish} disabled={doneCount === 0}>
              Simpan yang berhasil
            </Button>
            <Button variant="primary" onClick={() => start(failed.map((i) => i.key))}>
              <RotateCcw /> Ulangi yang gagal
            </Button>
          </>
        ) : (
          <>
            <Button variant="ghost" onClick={finish}>
              Tutup
            </Button>
            <Button variant="primary" disabled={valid.length === 0} onClick={() => start()}>
              Unggah{valid.length > 0 ? ` ${valid.length} berkas` : ""}
            </Button>
          </>
        )}
      </footer>
    </Dialog>
  );
}
