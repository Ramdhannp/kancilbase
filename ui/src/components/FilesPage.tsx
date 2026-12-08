import { useMemo, useState } from "react";
import { Clock, Database, File as FileIcon, FileText, Film, Globe, HardDrive, Image as ImageIcon, KeyRound, Menu, Paperclip, Search, Trash2, UploadCloud, X, type LucideIcon } from "lucide-react";
import type { FileStatus, StoredFile } from "@/data/files";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { DRIVER_LABEL, KIND_LABEL, STATUS_LABEL, filterFiles, fileKind, fileStats, formatSize, type FileFilter, type FileKind } from "@/lib/files";
import { UploadDialog } from "@/components/UploadDialog";
import { cn } from "@/lib/utils";

const KIND_ICON: Record<FileKind, LucideIcon> = { image: ImageIcon, video: Film, document: FileText, other: FileIcon };
const STATUS_TONE: Record<FileStatus, "primary" | "accent" | "danger"> = { attached: "primary", pending: "accent", pending_delete: "danger" };
const STATUS_ICON: Record<FileStatus, LucideIcon> = { attached: Paperclip, pending: Clock, pending_delete: Trash2 };

const selectClass = "h-8 rounded-md border border-border bg-surface px-2 text-[13px] text-fg focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary";

const dateFmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });

interface FilesPageProps {
  files: StoredFile[];
  onFilesChange: (files: StoredFile[]) => void;
  uploader: string;
  onOpenMenu: () => void;
}

export function FilesPage({ files, onFilesChange, uploader, onOpenMenu }: FilesPageProps) {
  const [filter, setFilter] = useState<FileFilter>({ q: "", status: "all", kind: "all", collection: "all" });
  const [openId, setOpenId] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const pendingMine = files.filter((f) => f.status === "pending" && f.uploadedBy === uploader).length;

  const stats = useMemo(() => fileStats(files), [files]);
  const collections = useMemo(() => [...new Set(files.map((f) => f.collection))].sort(), [files]);
  const rows = useMemo(() => filterFiles(files, filter), [files, filter]);
  const open = files.find((f) => f.id === openId) ?? null;
  const active = filter.q !== "" || filter.status !== "all" || filter.kind !== "all" || filter.collection !== "all";
  const set = (patch: Partial<FileFilter>) => setFilter((f) => ({ ...f, ...patch }));

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <HardDrive className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Berkas &amp; Media</h1>
        <Badge tone="accent" className="ml-1">
          data tiruan
        </Badge>
        <Button variant="primary" className="ml-auto" onClick={() => setUploading(true)}>
          <UploadCloud /> Unggah berkas
        </Button>
      </header>
      <UploadDialog
        open={uploading}
        onClose={() => setUploading(false)}
        pendingCount={pendingMine}
        uploader={uploader}
        onUploaded={(added) => {
          if (added.length === 0) return;
          onFilesChange([...added, ...files]);
          setFilter({ q: "", status: "all", kind: "all", collection: "all" });
          setNotice(`${added.length} berkas diunggah dan menunggu dipasang ke record.`);
        }}
      />

      <div className="flex min-h-0 flex-1">
        <div className="min-w-0 flex-1 overflow-auto p-4">
          <div className="mx-auto max-w-6xl space-y-4">
            <p className="max-w-3xl text-[13px] text-fg-muted">
              Semua berkas yang diunggah lewat field <span className="font-mono">file</span>. Berkas baru berstatus <em>belum dipasang</em> sampai record yang memuatnya disimpan; berkas yang tidak
              pernah dipasang dibersihkan otomatis.
            </p>

            {notice && (
              <p role="status" className="flex items-center gap-2 rounded-lg border border-primary/30 bg-primary-soft px-3 py-2 text-[13px] text-primary">
                {notice}
                <button type="button" onClick={() => setNotice(null)} className="ml-auto rounded p-0.5 hover:bg-primary/10" aria-label="Tutup pemberitahuan">
                  <X className="size-3.5" aria-hidden="true" />
                </button>
              </p>
            )}

            <section aria-label="Ringkasan berkas" className="grid grid-cols-2 gap-3 md:grid-cols-4">
              <div className="rounded-lg border border-border bg-surface p-3">
                <p className="text-xs font-medium text-fg-muted">Total berkas</p>
                <p className="mt-1 font-mono text-2xl font-semibold">{stats.count}</p>
                <p className="text-[11px] text-fg-muted">{formatSize(stats.bytes)}</p>
              </div>
              {(["attached", "pending", "pending_delete"] as const).map((s) => {
                const Icon = STATUS_ICON[s];
                return (
                  <button
                    key={s}
                    type="button"
                    aria-pressed={filter.status === s}
                    onClick={() => set({ status: filter.status === s ? "all" : s })}
                    className={cn("rounded-lg border bg-surface p-3 text-left transition-colors hover:border-border-strong", filter.status === s ? "border-primary ring-2 ring-primary/20" : "border-border")}
                  >
                    <p className="flex items-center gap-1.5 text-xs font-medium text-fg-muted">
                      <Icon className="size-3.5" aria-hidden="true" />
                      {STATUS_LABEL[s]}
                    </p>
                    <p className="mt-1 font-mono text-2xl font-semibold">{stats.byStatus[s]}</p>
                    <p className="text-[11px] text-fg-muted">berkas</p>
                  </button>
                );
              })}
            </section>

            <section aria-label="Penyimpanan per driver" className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg border border-border bg-surface px-3 py-2 text-[13px]">
              <span className="flex items-center gap-1.5 font-medium text-fg-muted">
                <Database className="size-3.5" aria-hidden="true" />
                Driver
              </span>
              {(Object.keys(DRIVER_LABEL) as (keyof typeof DRIVER_LABEL)[]).map((d) => (
                <span key={d}>
                  {DRIVER_LABEL[d]}: <span className="font-mono">{stats.byDriver[d].count}</span> <span className="text-fg-muted">({formatSize(stats.byDriver[d].bytes)})</span>
                </span>
              ))}
            </section>

            <div role="search" className="flex flex-wrap items-center gap-2">
              <div className="relative min-w-48 flex-1">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                <Input value={filter.q} onChange={(e) => set({ q: e.target.value })} placeholder="Cari nama berkas, pengunggah, atau collection.field" aria-label="Cari berkas" className="h-8 pl-8 text-[13px]" />
              </div>
              <select aria-label="Jenis berkas" value={filter.kind} onChange={(e) => set({ kind: e.target.value as FileFilter["kind"] })} className={selectClass}>
                <option value="all">Semua jenis</option>
                {(Object.keys(KIND_LABEL) as FileKind[]).map((k) => (
                  <option key={k} value={k}>
                    {KIND_LABEL[k]}
                  </option>
                ))}
              </select>
              <select aria-label="Collection" value={filter.collection} onChange={(e) => set({ collection: e.target.value })} className={selectClass}>
                <option value="all">Semua collection</option>
                {collections.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </select>
              {active && (
                <Button variant="ghost" onClick={() => setFilter({ q: "", status: "all", kind: "all", collection: "all" })}>
                  <X /> Reset
                </Button>
              )}
              <p className="ml-auto text-xs text-fg-muted" aria-live="polite">
                <span className="font-mono text-fg">{rows.length}</span> dari {files.length} berkas
              </p>
            </div>

            {rows.length === 0 ? (
              <div className="rounded-lg border border-dashed border-border bg-surface p-8 text-center">
                <FileIcon className="mx-auto size-8 text-fg-muted" aria-hidden="true" />
                <p className="mt-2 text-sm font-medium">{files.length === 0 ? "Belum ada berkas" : "Tidak ada berkas yang cocok"}</p>
                <p className="mt-1 text-[13px] text-fg-muted">
                  {files.length === 0 ? "Tambahkan field bertipe file ke sebuah collection, lalu unggah dari form record." : "Ubah kata kunci atau saringan."}
                </p>
              </div>
            ) : (
              <div className="overflow-x-auto rounded-lg border border-border bg-surface">
                <table className="w-full min-w-180 text-left text-[13px]">
                  <caption className="sr-only">Daftar berkas</caption>
                  <thead className="border-b border-border bg-surface-muted text-xs text-fg-muted">
                    <tr>
                      <th scope="col" className="px-3 py-2 font-medium">Nama</th>
                      <th scope="col" className="px-3 py-2 font-medium">Collection.field</th>
                      <th scope="col" className="px-3 py-2 text-right font-medium">Ukuran</th>
                      <th scope="col" className="px-3 py-2 font-medium">Status</th>
                      <th scope="col" className="px-3 py-2 font-medium">Akses</th>
                      <th scope="col" className="px-3 py-2 font-medium">Diunggah</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border">
                    {rows.map((f) => {
                      const Icon = KIND_ICON[fileKind(f.mime)];
                      const StatusIcon = STATUS_ICON[f.status];
                      return (
                        <tr key={f.id} className={cn("hover:bg-surface-muted", openId === f.id && "bg-primary-soft/40")}>
                          <td className="px-3 py-2">
                            <button type="button" onClick={() => setOpenId(openId === f.id ? null : f.id)} aria-expanded={openId === f.id} className="flex max-w-64 items-center gap-2 text-left font-medium hover:text-primary">
                              <Icon className="size-4 shrink-0 text-fg-muted" aria-hidden="true" />
                              <span className="truncate">{f.name}</span>
                            </button>
                          </td>
                          <td className="px-3 py-2 font-mono text-xs">{f.collection}.{f.field}</td>
                          <td className="px-3 py-2 text-right font-mono text-xs whitespace-nowrap">{formatSize(f.size)}</td>
                          <td className="px-3 py-2">
                            <Badge tone={STATUS_TONE[f.status]}>
                              <StatusIcon className="size-3" aria-hidden="true" />
                              {STATUS_LABEL[f.status]}
                            </Badge>
                          </td>
                          <td className="px-3 py-2 whitespace-nowrap">
                            <span className={cn("inline-flex items-center gap-1 text-xs", f.public ? "text-primary" : "text-fg-muted")}>
                              {f.public ? <Globe className="size-3.5" aria-hidden="true" /> : <KeyRound className="size-3.5" aria-hidden="true" />}
                              {f.public ? "Publik" : "Bertanda tangan"}
                            </span>
                          </td>
                          <td className="px-3 py-2 text-xs whitespace-nowrap text-fg-muted">
                            <time dateTime={f.uploadedAt}>{dateFmt.format(new Date(f.uploadedAt))}</time>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>

        {open && (
          <aside aria-label={`Detail ${open.name}`} className="w-80 shrink-0 overflow-auto border-l border-border bg-surface p-4 max-lg:fixed max-lg:inset-y-0 max-lg:right-0 max-lg:z-30 max-lg:w-full max-lg:max-w-sm max-lg:shadow-xl">
            <div className="flex items-start gap-2">
              <h2 className="min-w-0 flex-1 text-sm font-semibold break-words">{open.name}</h2>
              <Button variant="ghost" size="icon" onClick={() => setOpenId(null)} aria-label="Tutup detail">
                <X />
              </Button>
            </div>
            <Badge tone={STATUS_TONE[open.status]} className="mt-2">
              {STATUS_LABEL[open.status]}
            </Badge>
            <dl className="mt-4 space-y-3 text-[13px]">
              {[
                ["Jenis", `${KIND_LABEL[fileKind(open.mime)]} · ${open.mime}`],
                ["Ukuran", `${formatSize(open.size)} (${open.size.toLocaleString("id-ID")} byte)`],
                ["Penyimpanan", DRIVER_LABEL[open.driver]],
                ["Field", `${open.collection}.${open.field}`],
                ["Record", open.recordId ?? "belum dipasang"],
                ["Akses", open.public ? "Publik: bisa dibuka tanpa token" : "URL bertanda tangan, mengikuti rule view record"],
                ["Diunggah oleh", open.uploadedBy],
                ["Waktu unggah", dateFmt.format(new Date(open.uploadedAt))],
                ["ID", open.id],
              ].map(([k, v]) => (
                <div key={k}>
                  <dt className="text-xs text-fg-muted">{k}</dt>
                  <dd className={cn("break-words", k === "ID" || k === "Record" ? "font-mono text-xs" : "")}>{v}</dd>
                </div>
              ))}
            </dl>
            {open.status === "pending_delete" && <p className="mt-4 rounded-md bg-danger-soft p-2 text-xs text-danger">Berkas ini sudah ditandai dan akan dihapus fisik oleh job pembersihan berikutnya.</p>}
            {open.status === "pending" && <p className="mt-4 rounded-md bg-accent-soft p-2 text-xs text-accent">Belum dipasang ke record mana pun. Jika tidak dipasang, berkas ini dibersihkan otomatis.</p>}
          </aside>
        )}
      </div>
    </main>
  );
}
