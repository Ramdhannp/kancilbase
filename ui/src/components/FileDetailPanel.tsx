import { useCallback, useEffect, useState } from "react";
import { AlertTriangle, Clock, FileText, Film, Globe, KeyRound, Link2, Loader2, ShieldAlert, Trash2, X } from "lucide-react";
import type { StoredFile } from "@/data/files";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/CopyButton";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { DRIVER_LABEL, KIND_LABEL, STATUS_LABEL, fileKind, formatSize, shortActor } from "@/lib/files";
import { deleteFile, fetchFileLink, type FileLink } from "@/lib/filesApi";
import { formatRemaining, previewKind } from "@/lib/signedLink";
import { cn } from "@/lib/utils";

const dateFmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });
const copyClass = "border border-border bg-surface text-fg hover:bg-surface-muted hover:text-fg";

/** URL berkas dari server (publik, atau bertanda tangan berumur pendek). `auto` memuat saat dipasang. */
function useFileLink(file: StoredFile, auto: boolean) {
  const [link, setLink] = useState<FileLink | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setLink(await fetchFileLink(file.id));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Tautan tidak bisa dibuat.");
    } finally {
      setLoading(false);
    }
  }, [file.id]);
  useEffect(() => {
    if (auto) void load();
  }, [auto, load]);
  return { link, loading, error, load };
}

function Preview({ file, link, loading }: { file: StoredFile; link: FileLink | null; loading: boolean }) {
  const kind = previewKind(file.mime);
  const frame = "grid aspect-video w-full place-items-center overflow-hidden rounded-md border border-border bg-surface-muted text-center";
  if (kind === "image") {
    return (
      <figure className={frame}>
        {link ? <img src={link.url} alt={`Pratinjau ${file.name}`} className="size-full object-contain" /> : loading ? <Loader2 className="size-5 animate-spin text-fg-muted" aria-label="Memuat pratinjau" /> : <p className="text-xs text-fg-muted">Pratinjau tidak tersedia.</p>}
      </figure>
    );
  }
  if (kind === "download-only") {
    return (
      <div className={cn(frame, "p-3")}>
        <div>
          <ShieldAlert className="mx-auto size-6 text-accent" aria-hidden="true" />
          <p className="mt-1 text-xs font-medium">Tidak ditampilkan di sini</p>
          <p className="mt-0.5 text-[11px] text-fg-muted">
            {file.mime === "image/svg+xml" ? "SVG" : "HTML"} bisa memuat skrip, jadi server selalu memaksanya diunduh, bukan dibuka di halaman.
          </p>
        </div>
      </div>
    );
  }
  const Icon = kind === "video" ? Film : FileText;
  return (
    <div className={frame}>
      <div>
        <Icon className="mx-auto size-7 text-fg-muted" aria-hidden="true" />
        <p className="mt-1 text-xs text-fg-muted">{kind === "video" ? "Video: diputar di tab baru lewat tautan" : kind === "pdf" ? "PDF: dibuka di tab baru lewat tautan" : `Tidak ada pratinjau untuk ${KIND_LABEL[fileKind(file.mime)].toLowerCase()}`}</p>
      </div>
    </div>
  );
}

function LinkSection({ file, link, loading, error, load }: { file: StoredFile; link: FileLink | null; loading: boolean; error: string | null; load: () => Promise<void> }) {
  const [now, setNow] = useState(() => Date.now());
  const remaining = link?.expiresAt ? link.expiresAt - now : 0;
  const expired = link !== null && link.expiresAt !== null && remaining <= 0;

  useEffect(() => {
    if (!link?.expiresAt || expired) return;
    setNow(Date.now());
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [link, expired]);

  if (file.status === "pending_delete" || file.status === "deleted") {
    return <p className="rounded-md bg-surface-muted p-2 text-xs text-fg-muted">Berkas sudah ditandai untuk dihapus, jadi tautan tidak dibuat.</p>;
  }
  if (file.public && file.status === "attached") {
    return (
      <div className="space-y-2">
        <p className="flex items-center gap-1.5 text-xs font-medium text-primary">
          <Globe className="size-3.5" aria-hidden="true" /> Tautan publik
        </p>
        {link ? (
          <>
            <code className="block rounded-md bg-surface-muted px-2 py-1.5 font-mono text-xs break-all">{link.url}</code>
            <CopyButton text={link.url} label="Salin tautan" className={copyClass} checkClass="text-primary" />
          </>
        ) : loading ? (
          <Loader2 className="size-4 animate-spin text-fg-muted" aria-label="Memuat tautan" />
        ) : null}
        {error && <p className="text-xs text-danger" role="alert">{error}</p>}
        <p className="text-[11px] text-fg-muted">Berkas publik bisa dibuka siapa pun tanpa token dan di-cache (ETag). Jangan tandai publik untuk data pribadi.</p>
      </div>
    );
  }
  return (
    <div className="space-y-2">
      <p className="flex items-center gap-1.5 text-xs font-medium">
        <KeyRound className="size-3.5" aria-hidden="true" /> Tautan bertanda tangan
      </p>
      <Button variant={link && !expired ? "outline" : "primary"} onClick={() => void load()} disabled={loading}>
        {loading ? <Loader2 className="animate-spin" /> : <Link2 />} {link ? "Buat ulang" : "Buat tautan"}
      </Button>
      {error && <p className="text-xs text-danger" role="alert">{error}</p>}
      {link && (
        <>
          <code className={cn("block rounded-md bg-surface-muted px-2 py-1.5 font-mono text-xs break-all", expired && "text-fg-muted line-through")}>{link.url}</code>
          <div className="flex items-center gap-2">
            {expired ? (
              <Badge tone="danger">Kedaluwarsa</Badge>
            ) : (
              <>
                {link.expiresAt && (
                  <Badge tone="primary">
                    <Clock className="size-3" aria-hidden="true" />
                    <span role="timer" aria-label="Sisa waktu tautan">
                      {formatRemaining(remaining)}
                    </span>
                  </Badge>
                )}
                <CopyButton text={link.url} label="Salin tautan" className={copyClass} checkClass="text-primary" />
              </>
            )}
          </div>
        </>
      )}
      <p className="text-[11px] text-fg-muted">
        Tautan berumur pendek (umurnya ditentukan server) dan hanya bisa dibuat oleh yang boleh melihat record pemiliknya (rule <span className="font-mono">view</span>).
        {file.status === "pending" && " Berkas yang belum dipasang hanya bisa dibuka pengunggahnya."}
      </p>
    </div>
  );
}

function DeleteDialog({ file, onClose, onDeleted }: { file: StoredFile | null; onClose: () => void; onDeleted: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    setBusy(false);
    setError(null);
  }, [file?.id]);
  async function run() {
    if (!file || busy) return;
    setBusy(true);
    setError(null);
    try {
      await deleteFile(file.id);
      onDeleted();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Berkas tidak bisa dihapus.");
      setBusy(false);
    }
  }
  return (
    <Dialog open={!!file} onClose={busy ? () => {} : onClose} labelledBy="delete-file-title">
      {file && (
        <>
          <DialogHeader id="delete-file-title" title={<>Hapus berkas {file.name}?</>} description="Penghapusan tidak bisa dibatalkan." onClose={onClose} />
          <DialogBody>
            <div className="flex gap-2.5 rounded-md border border-accent/30 bg-accent-soft px-3 py-2.5 text-xs text-accent">
              <AlertTriangle className="mt-px size-4 shrink-0" aria-hidden="true" />
              <p>
                {file.status === "attached" && file.owner
                  ? `Berkas dilepas dari record ${file.owner.collection}/${file.owner.id} (field ${file.owner.field}) dan record itu diperbarui, termasuk hook update dan event realtime. Isi fisiknya dihapus oleh job pembersihan.`
                  : "Berkas ditandai untuk dihapus; isi fisiknya dihapus oleh job pembersihan."}
              </p>
            </div>
            {error && (
              <p className="text-xs text-danger" role="alert">
                {error}
              </p>
            )}
          </DialogBody>
          <DialogFooter>
            <Button onClick={onClose} disabled={busy}>
              Batal
            </Button>
            <Button variant="danger" onClick={() => void run()} disabled={busy}>
              {busy ? <Loader2 className="animate-spin" /> : <Trash2 />} Hapus berkas
            </Button>
          </DialogFooter>
        </>
      )}
    </Dialog>
  );
}

export function FileDetailPanel({ file, onClose, onDeleted }: { file: StoredFile; onClose: () => void; onDeleted: (name: string) => void }) {
  const live = file.status === "pending" || file.status === "attached";
  const { link, loading, error, load } = useFileLink(file, live && (previewKind(file.mime) === "image" || (file.public && file.status === "attached")));
  const [deleting, setDeleting] = useState(false);
  return (
    <aside aria-label={`Detail ${file.name}`} className="w-80 shrink-0 overflow-auto border-l border-border bg-surface p-4 max-lg:fixed max-lg:inset-y-0 max-lg:right-0 max-lg:z-30 max-lg:w-full max-lg:max-w-sm max-lg:shadow-xl">
      <div className="flex items-start gap-2">
        <h2 className="min-w-0 flex-1 text-sm font-semibold break-words">{file.name}</h2>
        <Button variant="ghost" size="icon" onClick={onClose} aria-label="Tutup detail">
          <X />
        </Button>
      </div>
      <Badge tone={file.status === "attached" ? "primary" : file.status === "pending" ? "accent" : file.status === "deleted" ? "neutral" : "danger"} className="mt-2">
        {STATUS_LABEL[file.status]}
      </Badge>

      {live && (
        <div className="mt-3">
          <Preview file={file} link={link} loading={loading} />
        </div>
      )}
      <div className="mt-4" key={file.id}>
        <LinkSection file={file} link={link} loading={loading} error={error} load={load} />
      </div>
      {live && (
        <Button variant="danger" className="mt-3" onClick={() => setDeleting(true)}>
          <Trash2 /> Hapus berkas
        </Button>
      )}

      <dl className="mt-4 space-y-3 border-t border-border pt-4 text-[13px]">
        {[
          ["Jenis", `${KIND_LABEL[fileKind(file.mime)]} · ${file.mime}`],
          ["Ukuran", `${formatSize(file.size)} (${file.size.toLocaleString("id-ID")} byte)`],
          ["Penyimpanan", DRIVER_LABEL[file.driver]],
          ["Field", file.collection ? `${file.collection}.${file.field}` : "collection/field sudah dihapus"],
          ["Record", file.owner ? `${file.owner.collection}/${file.owner.id}` : "belum dipasang"],
          ["Diunggah oleh", file.uploadedBy ? shortActor(file.uploadedBy) : "tidak diketahui"],
          ["Waktu unggah", dateFmt.format(new Date(file.uploadedAt))],
          ...(file.deleteRequestedAt ? [["Diminta dihapus", dateFmt.format(new Date(file.deleteRequestedAt))]] : []),
          ...(file.deletedAt ? [["Dihapus fisik", dateFmt.format(new Date(file.deletedAt))]] : []),
          ["ID", file.id],
        ].map(([k, v]) => (
          <div key={k}>
            <dt className="text-xs text-fg-muted">{k}</dt>
            <dd className={cn("break-words", k === "ID" || k === "Record" ? "font-mono text-xs" : "")}>{v}</dd>
          </div>
        ))}
      </dl>
      {file.status === "pending_delete" && <p className="mt-4 rounded-md bg-danger-soft p-2 text-xs text-danger">Berkas ini sudah ditandai dan akan dihapus fisik oleh job pembersihan berikutnya.</p>}
      {file.status === "pending" && <p className="mt-4 rounded-md bg-accent-soft p-2 text-xs text-accent">Belum dipasang ke record mana pun. Jika tidak dipasang, berkas ini dibersihkan otomatis.</p>}
      <DeleteDialog file={deleting ? file : null} onClose={() => setDeleting(false)} onDeleted={() => onDeleted(file.name)} />
    </aside>
  );
}
