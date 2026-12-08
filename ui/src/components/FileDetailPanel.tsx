import { useEffect, useState } from "react";
import { Clock, FileText, Film, Globe, KeyRound, Link2, ShieldAlert, X } from "lucide-react";
import type { StoredFile } from "@/data/files";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/CopyButton";
import { DRIVER_LABEL, KIND_LABEL, STATUS_LABEL, fileKind, formatSize } from "@/lib/files";
import { LINK_TTLS, formatRemaining, placeholderImage, previewKind, publicUrl, signedLink, type SignedLink } from "@/lib/signedLink";
import { cn } from "@/lib/utils";

const dateFmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });
const copyClass = "border border-border bg-surface text-fg hover:bg-surface-muted hover:text-fg";

function Preview({ file }: { file: StoredFile }) {
  const kind = previewKind(file.mime);
  const frame = "grid aspect-video w-full place-items-center overflow-hidden rounded-md border border-border bg-surface-muted text-center";
  if (kind === "image") {
    return (
      <figure className={frame}>
        <img src={placeholderImage(file.name)} alt={`Pratinjau tiruan ${file.name}`} className="size-full object-cover" />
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

function LinkSection({ file }: { file: StoredFile }) {
  const [ttl, setTtl] = useState<number>(LINK_TTLS[1].seconds);
  const [link, setLink] = useState<SignedLink | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const remaining = link ? link.expiresAt - now : 0;
  const expired = link !== null && remaining <= 0;

  useEffect(() => {
    if (!link || expired) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [link, expired]);

  const origin = typeof window === "undefined" ? "" : window.location.origin;

  if (file.status === "pending_delete") {
    return <p className="rounded-md bg-surface-muted p-2 text-xs text-fg-muted">Berkas sudah ditandai untuk dihapus, jadi tautan baru tidak dibuat.</p>;
  }
  if (file.public) {
    const url = origin + publicUrl(file);
    return (
      <div className="space-y-2">
        <p className="flex items-center gap-1.5 text-xs font-medium text-primary">
          <Globe className="size-3.5" aria-hidden="true" /> Tautan publik
        </p>
        <code className="block rounded-md bg-surface-muted px-2 py-1.5 font-mono text-xs break-all">{url}</code>
        <CopyButton text={url} label="Salin tautan" className={copyClass} checkClass="text-primary" />
        <p className="text-[11px] text-fg-muted">Berkas publik bisa dibuka siapa pun tanpa token dan di-cache (ETag). Jangan tandai publik untuk data pribadi.</p>
      </div>
    );
  }
  return (
    <div className="space-y-2">
      <p className="flex items-center gap-1.5 text-xs font-medium">
        <KeyRound className="size-3.5" aria-hidden="true" /> Tautan bertanda tangan
      </p>
      <div className="flex items-center gap-2">
        <label htmlFor="link-ttl" className="sr-only">
          Umur tautan
        </label>
        <select id="link-ttl" value={ttl} onChange={(e) => setTtl(Number(e.target.value))} className="h-8 rounded-md border border-border bg-surface px-2 text-[13px]">
          {LINK_TTLS.map((t) => (
            <option key={t.seconds} value={t.seconds}>
              Berlaku {t.label}
            </option>
          ))}
        </select>
        <Button
          variant={link && !expired ? "outline" : "primary"}
          onClick={() => {
            const n = Date.now();
            setNow(n);
            setLink(signedLink(file, ttl, n));
          }}
        >
          <Link2 /> {link ? "Buat ulang" : "Buat tautan"}
        </Button>
      </div>
      {link && (
        <>
          <code className={cn("block rounded-md bg-surface-muted px-2 py-1.5 font-mono text-xs break-all", expired && "text-fg-muted line-through")}>{origin + link.url}</code>
          <div className="flex items-center gap-2">
            {expired ? (
              <Badge tone="danger">Kedaluwarsa</Badge>
            ) : (
              <>
                <Badge tone="primary">
                  <Clock className="size-3" aria-hidden="true" />
                  <span role="timer" aria-label="Sisa waktu tautan">
                    {formatRemaining(remaining)}
                  </span>
                </Badge>
                <CopyButton text={origin + link.url} label="Salin tautan" className={copyClass} checkClass="text-primary" />
              </>
            )}
          </div>
        </>
      )}
      <p className="text-[11px] text-fg-muted">
        Tautan berumur pendek dan hanya bisa dibuat oleh yang boleh melihat record pemiliknya (rule <span className="font-mono">view</span>).
        {file.status === "pending" && " Berkas yang belum dipasang hanya bisa dibuka pengunggahnya."}
      </p>
    </div>
  );
}

export function FileDetailPanel({ file, onClose }: { file: StoredFile; onClose: () => void }) {
  return (
    <aside aria-label={`Detail ${file.name}`} className="w-80 shrink-0 overflow-auto border-l border-border bg-surface p-4 max-lg:fixed max-lg:inset-y-0 max-lg:right-0 max-lg:z-30 max-lg:w-full max-lg:max-w-sm max-lg:shadow-xl">
      <div className="flex items-start gap-2">
        <h2 className="min-w-0 flex-1 text-sm font-semibold break-words">{file.name}</h2>
        <Button variant="ghost" size="icon" onClick={onClose} aria-label="Tutup detail">
          <X />
        </Button>
      </div>
      <Badge tone={file.status === "attached" ? "primary" : file.status === "pending" ? "accent" : "danger"} className="mt-2">
        {STATUS_LABEL[file.status]}
      </Badge>

      <div className="mt-3">
        <Preview file={file} />
      </div>
      <div className="mt-4" key={file.id}>
        <LinkSection file={file} />
      </div>

      <dl className="mt-4 space-y-3 border-t border-border pt-4 text-[13px]">
        {[
          ["Jenis", `${KIND_LABEL[fileKind(file.mime)]} · ${file.mime}`],
          ["Ukuran", `${formatSize(file.size)} (${file.size.toLocaleString("id-ID")} byte)`],
          ["Penyimpanan", DRIVER_LABEL[file.driver]],
          ["Field", `${file.collection}.${file.field}`],
          ["Record", file.recordId ?? "belum dipasang"],
          ["Diunggah oleh", file.uploadedBy],
          ["Waktu unggah", dateFmt.format(new Date(file.uploadedAt))],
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
    </aside>
  );
}
