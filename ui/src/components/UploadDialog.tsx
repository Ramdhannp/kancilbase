import { useEffect, useId, useMemo, useRef, useState, type DragEvent } from "react";
import { AlertCircle, CheckCircle2, Globe, KeyRound, Loader2, RotateCcw, UploadCloud, X } from "lucide-react";
import { uploadTargets, type StoredFile, type UploadTarget } from "@/data/files";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogHeader } from "@/components/ui/dialog";
import { formatSize } from "@/lib/files";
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
  /** Berkas pending milik pengguna ini; dihitung ke kuota. */
  pendingCount: number;
  /** Kuota berkas belum dipasang per pengguna (pengaturan penyimpanan). */
  pendingQuota: number;
  uploader: string;
  onUploaded: (files: StoredFile[]) => void;
}

const targetKey = (t: UploadTarget) => `${t.collection}.${t.field}`;
const uid = () => Math.random().toString(36).slice(2, 10);

/** Simulasi unggahan: nama berkas yang memuat "gagal" putus sekali (untuk mencoba tombol ulangi). */
const FAIL_ONCE = /gagal/i;

export function UploadDialog({ open, onClose, pendingCount, pendingQuota, uploader, onUploaded }: UploadDialogProps) {
  const titleId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const [targetId, setTargetId] = useState(targetKey(uploadTargets[0]));
  const [items, setItems] = useState<Item[]>([]);
  const [phase, setPhase] = useState<Phase>("idle");
  const [dragging, setDragging] = useState(false);
  const failedOnce = useRef(new Set<string>());
  const timer = useRef<number | undefined>(undefined);

  const target = uploadTargets.find((t) => targetKey(t) === targetId) ?? uploadTargets[0];
  const checks = useMemo(() => validateSelection(items.map((i) => ({ name: i.file.name, size: i.file.size, type: i.file.type })), target, pendingCount, pendingQuota), [items, target, pendingCount, pendingQuota]);
  const valid = items.filter((_, i) => !checks[i].problem);
  const invalidCount = items.length - valid.length;

  useEffect(() => {
    if (!open) {
      window.clearInterval(timer.current);
      setItems([]);
      setPhase("idle");
      failedOnce.current.clear();
    }
  }, [open]);
  useEffect(() => () => window.clearInterval(timer.current), []);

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

  function start(only?: string[]) {
    const keys = new Set(only ?? valid.map((i) => i.key));
    setPhase("uploading");
    setItems((cur) => cur.map((i) => (keys.has(i.key) ? { ...i, state: "uploading", progress: 0, error: undefined } : i)));
    window.clearInterval(timer.current);
    timer.current = window.setInterval(() => {
      setItems((cur) => {
        const next = cur.map((i) => {
          if (i.state !== "uploading") return i;
          const progress = Math.min(100, i.progress + 100 * Math.max(0.08, 250_000 / Math.max(i.file.size, 1)) * 0.5);
          if (FAIL_ONCE.test(i.file.name) && !failedOnce.current.has(i.key) && progress >= 50) {
            failedOnce.current.add(i.key);
            return { ...i, state: "failed" as const, progress, error: "Koneksi terputus saat mengunggah." };
          }
          return progress >= 100 ? { ...i, state: "done" as const, progress: 100 } : { ...i, progress };
        });
        if (!next.some((i) => i.state === "uploading")) {
          window.clearInterval(timer.current);
          setPhase(next.some((i) => i.state === "failed") ? "failed" : "done");
        }
        return next;
      });
    }, 120);
  }

  function cancel() {
    window.clearInterval(timer.current);
    setItems((cur) => cur.map((i) => (i.state === "uploading" ? { ...i, state: "queued", progress: 0 } : i)));
    setPhase("idle");
  }

  function finish() {
    const done = items.filter((i) => i.state === "done");
    onUploaded(
      done.map((i) => ({
        id: `f_${uid()}`,
        name: i.file.name,
        mime: i.file.type || "application/octet-stream",
        size: i.file.size,
        driver: "local",
        status: "pending",
        collection: target.collection,
        field: target.field,
        public: target.public,
        uploadedBy: uploader,
        uploadedAt: new Date().toISOString(),
      })),
    );
    onClose();
  }

  const busy = phase === "uploading";
  const doneCount = items.filter((i) => i.state === "done").length;
  const failed = items.filter((i) => i.state === "failed");

  return (
    <Dialog open={open} onClose={busy ? () => cancel() : onClose} onCancel={(e) => busy && e.preventDefault()} labelledBy={titleId}>
      <DialogHeader id={titleId} title="Unggah berkas" description="Berkas berstatus “belum dipasang” sampai record yang memuatnya disimpan." onClose={onClose} />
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
            {uploadTargets.map((t) => (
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
            <Button variant="ghost" onClick={onClose}>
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
