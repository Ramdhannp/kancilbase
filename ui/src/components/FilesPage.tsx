import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, ChevronLeft, ChevronRight, Clock, Database, File as FileIcon, FileText, Film, Globe, HardDrive, Image as ImageIcon, KeyRound, Loader2, Menu, Paperclip, RefreshCw, Search, Trash2, UploadCloud, X, type LucideIcon } from "lucide-react";
import { FILE_STATUSES, STORAGE_DRIVERS, type FileStatus, type StorageDriver, type UploadTarget } from "@/data/files";
import type { Collection } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { DRIVER_LABEL, PAGE_SIZE, STATUS_LABEL, fileKind, formatSize, shortActor, statusHint, type FileKind } from "@/lib/files";
import { fetchFiles } from "@/lib/filesApi";
import { useQuery } from "@/lib/useApi";
import { StorageSettings } from "@/components/StorageSettings";
import { FileDetailPanel } from "@/components/FileDetailPanel";
import { UploadDialog } from "@/components/UploadDialog";
import { cn } from "@/lib/utils";

const KIND_ICON: Record<FileKind, LucideIcon> = { image: ImageIcon, video: Film, document: FileText, other: FileIcon };
const STATUS_TONE: Record<FileStatus, "primary" | "accent" | "danger" | "neutral"> = { attached: "primary", pending: "accent", pending_delete: "danger", deleted: "neutral" };
const STATUS_ICON: Record<FileStatus, LucideIcon> = { attached: Paperclip, pending: Clock, pending_delete: Trash2, deleted: Trash2 };

const selectClass = "h-8 rounded-md border border-border bg-surface px-2 text-[13px] text-fg focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary";

const dateFmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });

export type FilesView = "files" | "storage";

/** `#/files` → daftar berkas, `#/files/penyimpanan` → pengaturan penyimpanan. */
export const filesViewFromHash = (hash: string): FilesView => (hash.startsWith("#/files/penyimpanan") ? "storage" : "files");

interface FilesPageProps {
  view: FilesView;
  /** Skema collection: sumber saringan collection dan field tujuan unggahan. */
  collections: Collection[];
  onNotice: (message: string) => void;
  onOpenMenu: () => void;
}

/** Field bertipe `file` di semua collection, sebagai tujuan unggahan. */
export function uploadTargets(collections: Collection[]): UploadTarget[] {
  return collections.flatMap((c) =>
    c.fields
      .filter((f) => f.type === "file")
      .map((f) => ({ collection: c.name, field: f.name, maxSizeMB: f.maxSizeMB ?? 0, mimeTypes: f.mimeTypes ?? [], maxFiles: f.maxFiles && f.maxFiles > 1 ? f.maxFiles : 1, public: !!f.public })),
  );
}

interface Filter {
  q: string;
  status: FileStatus | "all";
  driver: StorageDriver | "all";
  /** `collection` atau `collection.field`; "all" = semua. */
  target: string;
}

const NO_FILTER: Filter = { q: "", status: "all", driver: "all", target: "all" };

function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return v;
}

export function FilesPage({ view, collections, onNotice, onOpenMenu }: FilesPageProps) {
  const [filter, setFilter] = useState<Filter>(NO_FILTER);
  const [openId, setOpenId] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const [page, setPage] = useState(1);
  const dq = useDebounced(filter.q.trim());
  const targets = useMemo(() => uploadTargets(collections), [collections]);
  const [targetCollection, targetField] = filter.target === "all" ? [undefined, undefined] : filter.target.split(".");

  const q = useQuery(
    (signal) =>
      fetchFiles(
        { status: filter.status === "all" ? undefined : filter.status, driver: filter.driver === "all" ? undefined : filter.driver, collection: targetCollection, field: targetField, q: dq || undefined, page, perPage: PAGE_SIZE },
        signal,
      ),
    [filter.status, filter.driver, filter.target, dq, page],
  );
  const data = q.data;
  const rows = data?.items ?? [];
  const summary = data?.summary;
  const open = rows.find((f) => f.id === openId) ?? null;
  const active = filter.q !== "" || filter.status !== "all" || filter.driver !== "all" || filter.target !== "all";
  const set = (patch: Partial<Filter>) => {
    setFilter((f) => ({ ...f, ...patch }));
    setPage(1);
  };

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <HardDrive className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Berkas &amp; Media</h1>
        {view === "files" && (
          <Button variant="primary" className="ml-auto" onClick={() => setUploading(true)} disabled={targets.length === 0} title={targets.length === 0 ? "Belum ada field bertipe file di collection mana pun" : undefined}>
            <UploadCloud /> Unggah berkas
          </Button>
        )}
      </header>
      <nav aria-label="Bagian Berkas & Media" className="flex gap-1 border-b border-border bg-surface px-4">
        {(
          [
            { id: "files", label: summary ? `Berkas (${summary.total.count})` : "Berkas", href: "#/files" },
            { id: "storage", label: "Penyimpanan", href: "#/files/penyimpanan" },
          ] as const
        ).map((t) => (
          <a
            key={t.id}
            href={t.href}
            aria-current={view === t.id ? "page" : undefined}
            className={cn("border-b-2 px-3 py-2 text-[13px] font-medium", view === t.id ? "border-primary text-primary" : "border-transparent text-fg-muted hover:text-fg")}
          >
            {t.label}
          </a>
        ))}
      </nav>
      <UploadDialog
        open={uploading}
        onClose={() => setUploading(false)}
        targets={targets}
        onUploaded={(count) => {
          if (count === 0) return;
          setFilter(NO_FILTER);
          setPage(1);
          q.reload();
          onNotice(`${count} berkas diunggah dan menunggu dipasang ke record.`);
        }}
      />

      {view === "storage" ? (
        <div className="min-h-0 flex-1 overflow-auto px-4 pt-4">
          <StorageSettings summary={summary} onSaved={() => q.reload()} onNotice={onNotice} />
        </div>
      ) : (
        <div className="flex min-h-0 flex-1">
          <div className="min-w-0 flex-1 overflow-auto p-4">
            <div className="mx-auto max-w-6xl space-y-4">
              <p className="max-w-3xl text-[13px] text-fg-muted">
                Semua berkas yang diunggah lewat field <span className="font-mono">file</span>. Berkas baru berstatus <em>belum dipasang</em> sampai record yang memuatnya disimpan; berkas yang tidak
                pernah dipasang dibersihkan otomatis.
              </p>

              {q.error && (
                <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
                  <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
                  <span className="flex-1">Daftar berkas tidak bisa dimuat: {q.error.message}</span>
                  <Button size="sm" onClick={q.reload}>
                    <RefreshCw aria-hidden="true" />
                    Coba lagi
                  </Button>
                </div>
              )}

              <section aria-label="Ringkasan berkas" className="grid grid-cols-2 gap-3 md:grid-cols-5">
                <div className="rounded-lg border border-border bg-surface p-3">
                  <p className="text-xs font-medium text-fg-muted">Total berkas</p>
                  <p className="mt-1 font-mono text-2xl font-semibold">{summary ? summary.total.count : "—"}</p>
                  <p className="text-[11px] text-fg-muted">{summary ? formatSize(summary.total.bytes) : " "}</p>
                </div>
                {FILE_STATUSES.map((st) => {
                  const Icon = STATUS_ICON[st];
                  return (
                    <button
                      key={st}
                      type="button"
                      aria-pressed={filter.status === st}
                      onClick={() => set({ status: filter.status === st ? "all" : st })}
                      className={cn("rounded-lg border bg-surface p-3 text-left transition-colors hover:border-border-strong", filter.status === st ? "border-primary ring-2 ring-primary/20" : "border-border")}
                    >
                      <p className="flex items-center gap-1.5 text-xs font-medium text-fg-muted">
                        <Icon className="size-3.5" aria-hidden="true" />
                        {STATUS_LABEL[st]}
                      </p>
                      <p className="mt-1 font-mono text-2xl font-semibold">{summary ? summary.byStatus[st].count : "—"}</p>
                      <p className="text-[11px] text-fg-muted">{summary ? formatSize(summary.byStatus[st].bytes) : " "}</p>
                    </button>
                  );
                })}
              </section>

              <section aria-label="Penyimpanan per driver" className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg border border-border bg-surface px-3 py-2 text-[13px]">
                <span className="flex items-center gap-1.5 font-medium text-fg-muted">
                  <Database className="size-3.5" aria-hidden="true" />
                  Driver
                </span>
                {STORAGE_DRIVERS.map((d) => (
                  <button key={d} type="button" aria-pressed={filter.driver === d} onClick={() => set({ driver: filter.driver === d ? "all" : d })} className={cn("rounded px-1.5 py-0.5 hover:bg-surface-muted", filter.driver === d && "bg-primary-soft text-primary")}>
                    {DRIVER_LABEL[d]}: <span className="font-mono">{summary ? summary.byDriver[d].count : "—"}</span> <span className="text-fg-muted">({summary ? formatSize(summary.byDriver[d].bytes) : "…"})</span>
                  </button>
                ))}
              </section>

              <div role="search" className="flex flex-wrap items-center gap-2">
                <div className="relative min-w-48 flex-1">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                  <Input value={filter.q} onChange={(e) => set({ q: e.target.value })} placeholder="Cari nama berkas" aria-label="Cari berkas" className="h-8 pl-8 text-[13px]" />
                </div>
                <select aria-label="Collection atau field tujuan" value={filter.target} onChange={(e) => set({ target: e.target.value })} className={selectClass}>
                  <option value="all">Semua collection</option>
                  {[...new Set(targets.map((t) => t.collection))].map((c) => (
                    <optgroup key={c} label={c}>
                      <option value={c}>{c} (semua field)</option>
                      {targets.filter((t) => t.collection === c).map((t) => (
                        <option key={`${c}.${t.field}`} value={`${c}.${t.field}`}>
                          {c}.{t.field}
                        </option>
                      ))}
                    </optgroup>
                  ))}
                </select>
                {active && (
                  <Button variant="ghost" onClick={() => { setFilter(NO_FILTER); setPage(1); }}>
                    <X /> Reset
                  </Button>
                )}
                <Button size="sm" onClick={q.reload} disabled={q.loading} aria-label="Muat ulang daftar berkas">
                  <RefreshCw className={cn(q.loading && "animate-spin")} aria-hidden="true" />
                </Button>
                <p className="ml-auto text-xs text-fg-muted" aria-live="polite">
                  <span className="font-mono text-fg">{data ? data.totalItems : "…"}</span> berkas
                </p>
              </div>

              {!data && q.loading ? (
                <p className="flex items-center gap-2 py-6 text-xs text-fg-muted" role="status">
                  <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                  Memuat berkas…
                </p>
              ) : data && rows.length === 0 ? (
                <div className="rounded-lg border border-dashed border-border bg-surface p-8 text-center">
                  <FileIcon className="mx-auto size-8 text-fg-muted" aria-hidden="true" />
                  <p className="mt-2 text-sm font-medium">{active ? "Tidak ada berkas yang cocok" : "Belum ada berkas"}</p>
                  <p className="mt-1 text-[13px] text-fg-muted">{active ? "Ubah kata kunci atau saringan." : "Tambahkan field bertipe file ke sebuah collection, lalu unggah dari form record atau tombol Unggah berkas."}</p>
                </div>
              ) : data ? (
                <div className={cn("overflow-x-auto rounded-lg border border-border bg-surface", q.loading && "opacity-60")}>
                  <table className="w-full min-w-200 text-left text-[13px]">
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
                        const hint = statusHint(f);
                        return (
                          <tr key={f.id} className={cn("hover:bg-surface-muted", openId === f.id && "bg-primary-soft/40")}>
                            <td className="px-3 py-2">
                              <button type="button" onClick={() => setOpenId(openId === f.id ? null : f.id)} aria-expanded={openId === f.id} className="flex max-w-64 items-center gap-2 text-left font-medium hover:text-primary">
                                <Icon className="size-4 shrink-0 text-fg-muted" aria-hidden="true" />
                                <span className="truncate">{f.name}</span>
                              </button>
                            </td>
                            <td className="px-3 py-2 font-mono text-xs">{f.collection ? `${f.collection}.${f.field}` : "—"}</td>
                            <td className="px-3 py-2 text-right font-mono text-xs whitespace-nowrap">{formatSize(f.size)}</td>
                            <td className="px-3 py-2">
                              <Badge tone={STATUS_TONE[f.status]}>
                                <StatusIcon className="size-3" aria-hidden="true" />
                                {STATUS_LABEL[f.status]}
                              </Badge>
                              {hint && <p className={cn("mt-0.5 text-[11px] text-fg-muted", f.status === "attached" && "font-mono")}>{hint}</p>}
                            </td>
                            <td className="px-3 py-2 whitespace-nowrap">
                              <span className={cn("inline-flex items-center gap-1 text-xs", f.public ? "text-primary" : "text-fg-muted")}>
                                {f.public ? <Globe className="size-3.5" aria-hidden="true" /> : <KeyRound className="size-3.5" aria-hidden="true" />}
                                {f.public ? "Publik" : "Bertanda tangan"}
                              </span>
                            </td>
                            <td className="px-3 py-2 text-xs whitespace-nowrap text-fg-muted">
                              <time dateTime={f.uploadedAt}>{dateFmt.format(new Date(f.uploadedAt))}</time>
                              {f.uploadedBy && <p className="font-mono text-[11px]">{shortActor(f.uploadedBy)}</p>}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              ) : null}
              {data && data.totalPages > 1 && (
                <nav aria-label="Halaman daftar berkas" className="flex items-center justify-between gap-2 text-[13px]">
                  <p className="text-xs text-fg-muted" aria-live="polite">
                    Menampilkan{" "}
                    <span className="font-mono text-fg">
                      {(data.page - 1) * data.perPage + 1}–{Math.min(data.page * data.perPage, data.totalItems)}
                    </span>{" "}
                    dari {data.totalItems}
                  </p>
                  <div className="flex items-center gap-1">
                    <Button size="sm" disabled={data.page <= 1 || q.loading} onClick={() => setPage(data.page - 1)} aria-label="Halaman sebelumnya">
                      <ChevronLeft /> Sebelumnya
                    </Button>
                    <span className="px-2 text-xs text-fg-muted">
                      {data.page} / {data.totalPages}
                    </span>
                    <Button size="sm" disabled={data.page >= data.totalPages || q.loading} onClick={() => setPage(data.page + 1)} aria-label="Halaman berikutnya">
                      Berikutnya <ChevronRight />
                    </Button>
                  </div>
                </nav>
              )}
            </div>
          </div>

          {open && (
            <FileDetailPanel
              key={open.id}
              file={open}
              onClose={() => setOpenId(null)}
              onDeleted={(name) => {
                setOpenId(null);
                q.reload();
                onNotice(`Berkas ${name} dihapus; isi fisiknya dibersihkan oleh job pembersihan.`);
              }}
            />
          )}
        </div>
      )}
    </main>
  );
}
