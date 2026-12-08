import { useMemo, useState } from "react";
import { ArrowDown, ArrowUp, ChevronLeft, ChevronRight, Clock, Database, File as FileIcon, FileText, Film, Globe, HardDrive, Image as ImageIcon, KeyRound, Menu, Paperclip, Search, Sparkles, Trash2, UploadCloud, X, type LucideIcon } from "lucide-react";
import { MOCK_NOW, type FileStatus, type StoredFile } from "@/data/files";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { DRIVER_LABEL, KIND_LABEL, STATUS_LABEL, cleanupPlan, filterFiles, fileKind, fileStats, formatSize, paginate, sortFiles, statusHint, type FileFilter, type FileKind, type SortDir, type SortKey } from "@/lib/files";
import { UploadDialog } from "@/components/UploadDialog";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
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
  const [sort, setSort] = useState<{ key: SortKey; dir: SortDir }>({ key: "uploadedAt", dir: "desc" });
  const [page, setPage] = useState(1);
  const [cleaning, setCleaning] = useState(false);
  const pendingMine = files.filter((f) => f.status === "pending" && f.uploadedBy === uploader).length;

  const stats = useMemo(() => fileStats(files), [files]);
  const collections = useMemo(() => [...new Set(files.map((f) => f.collection))].sort(), [files]);
  const rows = useMemo(() => sortFiles(filterFiles(files, filter), sort.key, sort.dir), [files, filter, sort]);
  const paged = paginate(rows, page);
  const plan = useMemo(() => cleanupPlan(files, MOCK_NOW), [files]);
  const cleanable = plan.pendingDelete.length + plan.expired.length;
  const open = files.find((f) => f.id === openId) ?? null;
  const active = filter.q !== "" || filter.status !== "all" || filter.kind !== "all" || filter.collection !== "all";
  const set = (patch: Partial<FileFilter>) => {
    setFilter((f) => ({ ...f, ...patch }));
    setPage(1);
  };
  const sortBy = (key: SortKey) => {
    setSort((s) => (s.key === key ? { key, dir: s.dir === "asc" ? "desc" : "asc" } : { key, dir: key === "name" ? "asc" : "desc" }));
    setPage(1);
  };
  function runCleanup() {
    const gone = new Set([...plan.pendingDelete, ...plan.expired].map((f) => f.id));
    onFilesChange(files.filter((f) => !gone.has(f.id)));
    if (openId && gone.has(openId)) setOpenId(null);
    setCleaning(false);
    setNotice(`Pembersihan selesai: ${plan.pendingDelete.length} berkas dihapus permanen, ${plan.expired.length} berkas kedaluwarsa dibersihkan.`);
    setPage(1);
  }

  const sortHeader = (key: SortKey, label: string, align = "") => (
    <th scope="col" aria-sort={sort.key === key ? (sort.dir === "asc" ? "ascending" : "descending") : "none"} className={cn("px-3 py-2 font-medium", align)}>
      <button type="button" onClick={() => sortBy(key)} className={cn("inline-flex items-center gap-1 hover:text-fg", sort.key === key && "text-fg", align && "flex-row-reverse")}>
        {label}
        {sort.key === key && (sort.dir === "asc" ? <ArrowUp className="size-3" aria-hidden="true" /> : <ArrowDown className="size-3" aria-hidden="true" />)}
      </button>
    </th>
  );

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
        <Button className="ml-auto" disabled={cleanable === 0} onClick={() => setCleaning(true)} title={cleanable === 0 ? "Tidak ada berkas yang perlu dibersihkan" : undefined}>
          <Sparkles /> Pembersihan{cleanable > 0 ? ` (${cleanable})` : ""}
        </Button>
        <Button variant="primary" onClick={() => setUploading(true)}>
          <UploadCloud /> Unggah berkas
        </Button>
      </header>
      <Dialog open={cleaning} onClose={() => setCleaning(false)} labelledBy="cleanup-title">
        <DialogHeader id="cleanup-title" title="Jalankan pembersihan?" description="Meniru job pembersihan terjadwal. Berkas yang dihapus tidak bisa dipulihkan." onClose={() => setCleaning(false)} />
        <DialogBody>
          <ul className="space-y-2 text-[13px]">
            <li>
              <span className="font-mono font-semibold">{plan.pendingDelete.length}</span> berkas menunggu dihapus: objek fisiknya dihapus dari storage.
            </li>
            <li>
              <span className="font-mono font-semibold">{plan.expired.length}</span> berkas belum dipasang yang melewati 24 jam: dibersihkan sebagai unggahan yatim.
            </li>
          </ul>
          {[...plan.pendingDelete, ...plan.expired].length > 0 && (
            <ul aria-label="Berkas yang dibersihkan" className="max-h-40 overflow-auto rounded-md bg-surface-muted p-2 font-mono text-xs">
              {[...plan.pendingDelete, ...plan.expired].map((f) => (
                <li key={f.id} className="truncate">
                  {f.name}
                </li>
              ))}
            </ul>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" onClick={() => setCleaning(false)}>
            Batal
          </Button>
          <Button variant="danger" onClick={runCleanup}>
            Bersihkan {cleanable} berkas
          </Button>
        </DialogFooter>
      </Dialog>
      <UploadDialog
        open={uploading}
        onClose={() => setUploading(false)}
        pendingCount={pendingMine}
        uploader={uploader}
        onUploaded={(added) => {
          if (added.length === 0) return;
          onFilesChange([...added, ...files]);
          setFilter({ q: "", status: "all", kind: "all", collection: "all" });
          setPage(1);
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
                <Button variant="ghost" onClick={() => { setFilter({ q: "", status: "all", kind: "all", collection: "all" }); setPage(1); }}>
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
                <table className="w-full min-w-200 text-left text-[13px]">
                  <caption className="sr-only">Daftar berkas</caption>
                  <thead className="border-b border-border bg-surface-muted text-xs text-fg-muted">
                    <tr>
                      {sortHeader("name", "Nama")}
                      <th scope="col" className="px-3 py-2 font-medium">Collection.field</th>
                      {sortHeader("size", "Ukuran", "text-right")}
                      <th scope="col" className="px-3 py-2 font-medium">Status</th>
                      <th scope="col" className="px-3 py-2 font-medium">Akses</th>
                      {sortHeader("uploadedAt", "Diunggah")}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border">
                    {paged.items.map((f) => {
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
                            {statusHint(f, MOCK_NOW) && <p className={cn("mt-0.5 text-[11px]", f.status === "attached" ? "font-mono text-fg-muted" : "text-fg-muted")}>{statusHint(f, MOCK_NOW)}</p>}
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
            {rows.length > 0 && (
              <nav aria-label="Halaman daftar berkas" className="flex items-center justify-between gap-2 text-[13px]">
                <p className="text-xs text-fg-muted" aria-live="polite">
                  Menampilkan <span className="font-mono text-fg">{paged.from}–{paged.to}</span> dari {rows.length}
                </p>
                <div className="flex items-center gap-1">
                  <Button size="sm" disabled={paged.page <= 1} onClick={() => setPage(paged.page - 1)} aria-label="Halaman sebelumnya">
                    <ChevronLeft /> Sebelumnya
                  </Button>
                  <span className="px-2 text-xs text-fg-muted">
                    {paged.page} / {paged.pages}
                  </span>
                  <Button size="sm" disabled={paged.page >= paged.pages} onClick={() => setPage(paged.page + 1)} aria-label="Halaman berikutnya">
                    Berikutnya <ChevronRight />
                  </Button>
                </div>
              </nav>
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
