import { useMemo, useState } from "react";
import { AlertTriangle, CheckCircle2, CircleSlash, Clock, Code2, FileCode2, Globe, Menu, RefreshCw, Search, Timer, Webhook, XCircle, type LucideIcon } from "lucide-react";
import {
  HOOKS_DIR,
  type ExecutionStatus,
  type HookConflict,
  type HookExecution,
  type HookFile,
  type HookKind,
  type HookRegistration,
  type HooksRuntime,
  type ReloadEvent,
} from "@/data/hooks";
import { HotReloadIndicator } from "@/components/HotReloadIndicator";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RecordHooksView } from "@/components/RecordHooksView";
import { EndpointsView } from "@/components/EndpointsView";
import { CronView } from "@/components/CronView";
import { ExecutionLogView } from "@/components/ExecutionLogView";
import type { CronEntry } from "@/lib/hooks";
import { cn } from "@/lib/utils";

export type HooksView = "files" | "records" | "routes" | "cron" | "logs";

const VIEWS: { id: HooksView; label: string; href: string }[] = [
  { id: "files", label: "File", href: "#/hooks" },
  { id: "records", label: "Hook data", href: "#/hooks/records" },
  { id: "routes", label: "Endpoint", href: "#/hooks/routes" },
  { id: "cron", label: "Cron", href: "#/hooks/cron" },
  { id: "logs", label: "Log eksekusi", href: "#/hooks/logs" },
];

const fmt = new Intl.DateTimeFormat("id-ID", { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" });
const fmtTime = new Intl.DateTimeFormat("id-ID", { hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC" });

const KIND_META: Record<HookKind, { label: string; icon: LucideIcon; tone: "info" | "primary" | "accent" }> = {
  record: { label: "Record hook", icon: Webhook, tone: "info" },
  route: { label: "Endpoint", icon: Globe, tone: "primary" },
  cron: { label: "Cron", icon: Clock, tone: "accent" },
};

const FILTERS: { id: HookKind | "all"; label: string }[] = [
  { id: "all", label: "Semua" },
  { id: "record", label: "Record hooks" },
  { id: "route", label: "Endpoint" },
  { id: "cron", label: "Cron" },
];

export const EXEC_META: Record<ExecutionStatus, { label: string; icon: LucideIcon; tone: "primary" | "danger" | "accent" | "neutral" }> = {
  ok: { label: "OK", icon: CheckCircle2, tone: "primary" },
  error: { label: "Error", icon: XCircle, tone: "danger" },
  timeout: { label: "Timeout", icon: Timer, tone: "accent" },
  skipped: { label: "Dilewati", icon: CircleSlash, tone: "neutral" },
};

/** Teks satu registrasi, mis. `onRecordBeforeCreate("posts")`. */
export function registrationLabel(r: HookRegistration): string {
  switch (r.kind) {
    case "record":
      return `${r.event}("${r.collection}")`;
    case "route":
      return `${r.method} ${r.path}`;
    case "cron":
      return `${r.name} · ${r.schedule}`;
  }
}

function SummaryCard({ label, value, tone, icon: Icon }: { label: string; value: number; tone: string; icon: LucideIcon }) {
  return (
    <div className="rounded-lg border border-border bg-surface px-4 py-3">
      <p className="flex items-center gap-1.5 text-xs text-fg-muted">
        <Icon className="size-3.5" aria-hidden="true" />
        {label}
      </p>
      <p className={cn("font-mono text-2xl font-semibold", tone)}>{value}</p>
    </div>
  );
}

function KindBadge({ kind }: { kind: HookKind }) {
  const m = KIND_META[kind];
  return (
    <Badge tone={m.tone}>
      <m.icon className="size-3" aria-hidden="true" />
      {m.label}
    </Badge>
  );
}

export function ExecStatusBadge({ status }: { status: ExecutionStatus }) {
  const m = EXEC_META[status];
  return (
    <Badge tone={m.tone}>
      <m.icon className="size-3" aria-hidden="true" />
      {m.label}
    </Badge>
  );
}

/** Kode sumber read-only dengan nomor baris; baris registrasi dan baris error ditandai. */
function SourceView({ file, highlight }: { file: HookFile; highlight: number | null }) {
  // API admin hanya mengirim metadata muat (bukan isi file): tampilkan registrasi dan galat muat.
  if (file.source === undefined) {
    return (
      <div className="overflow-hidden rounded-lg border border-border bg-surface">
        <div className="flex items-center gap-2 border-b border-border px-3 py-1.5">
          <FileCode2 className="size-3.5 text-fg-muted" aria-hidden="true" />
          <p className="font-mono text-xs">
            {HOOKS_DIR}/{file.path}
          </p>
          <span className="ml-auto font-mono text-[11px] text-fg-muted">{file.sizeBytes} B</span>
        </div>
        <div className="space-y-2 p-3 text-xs">
          {file.error && (
            <p role="alert" className="rounded-md bg-danger-soft px-3 py-2 font-mono text-danger">
              {file.path}:{file.error.line}:{file.error.column} — {file.error.message}
            </p>
          )}
          {file.registrations.length === 0 ? (
            <p className="text-fg-muted">{file.status === "error" ? "Tidak ada registrasi: file gagal dimuat." : "File ini tidak mendaftarkan hook, endpoint, atau cron."}</p>
          ) : (
            <ul className="divide-y divide-border rounded-md border border-border">
              {file.registrations.map((r, i) => (
                <li key={i} className={cn("flex items-center gap-2 px-3 py-1.5", highlight === r.line && "bg-primary-soft/40")}>
                  <span className="w-12 shrink-0 font-mono text-fg-muted">:{r.line}</span>
                  <span className="min-w-0 break-words font-mono">{registrationLabel(r)}</span>
                </li>
              ))}
            </ul>
          )}
          <p className="text-fg-muted">Isi file ada di folder hooks di server; admin UI hanya menampilkan hasil muatnya.</p>
        </div>
      </div>
    );
  }
  const lines = file.source.replace(/\n$/, "").split("\n");
  const regLines = new Set(file.registrations.map((r) => r.line));
  return (
    <div className="overflow-hidden rounded-lg bg-sidebar">
      <div className="flex items-center gap-2 border-b border-sidebar-muted px-3 py-1.5">
        <FileCode2 className="size-3.5 text-sidebar-text-muted" aria-hidden="true" />
        <p className="font-mono text-xs text-sidebar-text">
          {HOOKS_DIR}/{file.path}
        </p>
        <span className="ml-auto font-mono text-[11px] text-sidebar-text-muted">{file.sizeBytes} B</span>
      </div>
      <pre className="max-h-[28rem] overflow-auto py-2 font-mono text-xs leading-relaxed text-sidebar-text" aria-label={`Isi ${file.path}`}>
        <code>
          {lines.map((text, i) => {
            const n = i + 1;
            const isError = file.error?.line === n;
            return (
              <span
                key={n}
                className={cn(
                  "flex",
                  regLines.has(n) && "bg-primary/15",
                  highlight === n && "bg-primary/30",
                  isError && "bg-danger/30",
                )}
              >
                <span className="w-10 shrink-0 pr-3 text-right text-sidebar-text-muted select-none" aria-hidden="true">
                  {n}
                </span>
                <span className="pr-3 whitespace-pre">{text || " "}</span>
              </span>
            );
          })}
        </code>
      </pre>
    </div>
  );
}

interface HooksPageProps {
  view: HooksView;
  files: HookFile[];
  collections: { name: string; isSystem: boolean }[];
  executions: HookExecution[];
  runtime: HooksRuntime;
  reloadEvents: ReloadEvent[];
  conflicts: HookConflict[];
  /** false: server berjalan tanpa folder hooks. */
  enabled: boolean;
  dir?: string;
  loading: boolean;
  error: { message: string } | null;
  onRetry: () => void;
  /** Muat ulang log eksekusi. */
  onRefreshLogs: () => void;
  /** POST /api/admin/hooks/reload; selesai (berhasil atau gagal) saat promise selesai. */
  onReload: () => Promise<void>;
  onRunJob: (job: CronEntry) => Promise<void>;
  onOpenMenu: () => void;
}

export function HooksPage({ view, files, collections, executions, runtime, reloadEvents, conflicts, enabled, dir, loading, error, onRetry, onRefreshLogs, onReload, onRunJob, onOpenMenu }: HooksPageProps) {
  const [now, setNow] = useState(() => new Date());
  const [reloading, setReloading] = useState(false);

  /** POST /api/admin/hooks/reload: status "Memuat ulang…" selama server menyiapkan VM baru. */
  async function reload() {
    if (reloading) return;
    setReloading(true);
    try {
      await onReload();
      setNow(new Date());
    } finally {
      setReloading(false);
    }
  }
  const [filter, setFilter] = useState<HookKind | "all">("all");
  const [query, setQuery] = useState("");
  const [selectedPath, setSelectedPath] = useState(files[0]?.path ?? "");
  const [highlight, setHighlight] = useState<number | null>(null);

  /** Buka file di tab File dan tandai barisnya. */
  function openSource(file: string, line: number) {
    setSelectedPath(file);
    setHighlight(line);
    window.location.hash = "#/hooks";
  }

  const regs = files.flatMap((f) => f.registrations);
  const count = (k: HookKind) => regs.filter((r) => r.kind === k).length;
  const broken = files.filter((f) => f.status === "error");
  const failed = executions.filter((e) => e.status === "error" || e.status === "timeout").length;

  const q = query.trim().toLowerCase();
  const visible = useMemo(
    () =>
      files
        .filter((f) => filter === "all" || f.registrations.some((r) => r.kind === filter))
        .filter((f) => !q || f.path.toLowerCase().includes(q) || f.registrations.some((r) => registrationLabel(r).toLowerCase().includes(q))),
    [files, filter, q],
  );
  const selected = files.find((f) => f.path === selectedPath) ?? visible[0] ?? files[0];
  const fileExecutions = selected ? executions.filter((e) => e.file === selected.path) : [];

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <Code2 className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">JS Hooks</h1>
        <HotReloadIndicator
          runtime={runtime}
          files={files}
          events={reloadEvents}
          reloading={reloading}
          now={now}
          onReload={reload}
          onOpenFile={(path) => {
            setSelectedPath(path);
            setHighlight(files.find((f) => f.path === path)?.error?.line ?? null);
            window.location.hash = "#/hooks";
          }}
        />
        <p className="ml-auto font-mono text-xs text-fg-muted">{dir ?? HOOKS_DIR}/</p>
        <Button size="sm" onClick={reload} disabled={reloading} title="Muat ulang semua file di folder hooks">
          <RefreshCw aria-hidden="true" className={cn(reloading && "animate-spin")} />
          Muat ulang
        </Button>
        <nav aria-label="Bagian JS Hooks" className="-mb-3 flex w-full gap-1">
          {VIEWS.map((v) => (
            <a
              key={v.id}
              href={v.href}
              aria-current={view === v.id ? "page" : undefined}
              className={cn(
                "border-b-2 px-3 py-2 text-[13px] font-medium whitespace-nowrap",
                view === v.id ? "border-primary text-primary" : "border-transparent text-fg-muted hover:text-fg",
              )}
            >
              {v.label}
            </a>
          ))}
        </nav>
      </header>

      {error && (
        <div role="alert" className="flex flex-wrap items-center gap-3 border-b border-danger/30 bg-danger-soft px-4 py-2 text-xs text-danger">
          <span className="font-semibold">Data hooks tidak bisa dimuat.</span>
          <span className="min-w-0 flex-1">{error.message}</span>
          <Button size="sm" onClick={onRetry}>
            Coba lagi
          </Button>
        </div>
      )}
      {!error && loading && (
        <p role="status" className="border-b border-border bg-surface-muted px-4 py-2 text-xs text-fg-muted">
          Memuat hooks…
        </p>
      )}
      {!error && !loading && !enabled && (
        <p role="status" className="border-b border-border bg-surface-muted px-4 py-2 text-xs text-fg-muted">
          JS hooks tidak aktif di server ini (folder <span className="font-mono">kb_hooks/</span> tidak dimuat).
        </p>
      )}
      {conflicts.length > 0 && (
        <div role="alert" className="border-b border-accent/30 bg-accent-soft px-4 py-2 text-xs text-accent">
          <p className="font-semibold">{conflicts.length} konflik antar file:</p>
          <ul className="mt-1 list-inside list-disc space-y-0.5">
            {conflicts.map((c) => (
              <li key={`${c.kind}:${c.key}`}>
                {c.message} <span className="font-mono">({c.files.join(", ")})</span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {view === "records" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <RecordHooksView files={files} collections={collections} onOpen={openSource} />
        </div>
      ) : view === "routes" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <EndpointsView files={files} executions={executions} onOpen={openSource} />
        </div>
      ) : view === "logs" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <div className="mb-3 flex items-center gap-2 text-xs text-fg-muted">
            <span>Eksekusi terbaru dari memori server (maks. 200); error dan timeout juga tersimpan di _logs.</span>
            <Button size="sm" className="ml-auto" onClick={onRefreshLogs}>
              <RefreshCw aria-hidden="true" />
              Muat ulang log
            </Button>
          </div>
          <ExecutionLogView files={files} executions={executions} now={now} timeoutMs={runtime.timeoutMs} onOpen={openSource} />
        </div>
      ) : view === "cron" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <CronView files={files} executions={executions} now={now} onRunNow={onRunJob} onOpen={openSource} />
        </div>
      ) : (
      <div className="min-h-0 flex-1 space-y-4 overflow-auto p-4">
        <p className="max-w-3xl text-[13px] text-fg-muted">
          File <span className="font-mono">.js</span> dan <span className="font-mono">.ts</span> di <span className="font-mono">{HOOKS_DIR}/</span> dimuat ke VM goja. Hook{" "}
          <span className="font-mono">before*</span> berjalan di transaksi yang sama dengan perubahan data; efek samping eksternal sebaiknya di{" "}
          <span className="font-mono">after*</span>.{" "}
          {runtime.env === "dev" ? "Simpan file untuk memuat ulang otomatis." : "Di production, perubahan file butuh restart server."}
        </p>

        <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
          <SummaryCard label="File" value={files.length} tone="text-fg" icon={FileCode2} />
          <SummaryCard label="Record hooks" value={count("record")} tone="text-info" icon={Webhook} />
          <SummaryCard label="Endpoint" value={count("route")} tone="text-primary" icon={Globe} />
          <SummaryCard label="Cron" value={count("cron")} tone="text-accent" icon={Clock} />
          <SummaryCard label="Gagal (terbaru)" value={failed} tone={failed ? "text-danger" : "text-fg"} icon={AlertTriangle} />
        </div>

        {broken.length > 0 && (
          <div className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <p className="font-semibold">
                {broken.length} file gagal dimuat. Hook di file lain tetap berjalan; hook di file ini tidak aktif sampai diperbaiki.
              </p>
              {broken.map((f) => (
                <button
                  key={f.path}
                  type="button"
                  onClick={() => {
                    setSelectedPath(f.path);
                    setHighlight(f.error?.line ?? null);
                  }}
                  className="block text-left font-mono underline-offset-2 hover:underline"
                >
                  {f.path}:{f.error?.line}:{f.error?.column} — {f.error?.message}
                </button>
              ))}
            </div>
          </div>
        )}

        <div className="grid gap-4 lg:grid-cols-[20rem_1fr]">
          {/* Daftar file */}
          <section aria-labelledby="hook-files-title" className="self-start rounded-lg border border-border bg-surface">
            <div className="space-y-2 border-b border-border px-3 py-2.5">
              <div className="flex items-center gap-2">
                <h2 id="hook-files-title" className="text-sm font-semibold">
                  File hooks
                </h2>
                <span className="font-mono text-xs text-fg-muted">{visible.length}</span>
              </div>
              <div className="flex flex-wrap gap-1" role="group" aria-label="Saring jenis hook">
                {FILTERS.map((f) => (
                  <button
                    key={f.id}
                    type="button"
                    aria-pressed={filter === f.id}
                    onClick={() => setFilter(f.id)}
                    className={cn("rounded-md px-2 py-1 text-xs", filter === f.id ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}
                  >
                    {f.label}
                  </button>
                ))}
              </div>
              <div className="relative">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari file, collection, path…" className="pl-8" aria-label="Cari hook" />
              </div>
            </div>
            {visible.length === 0 ? (
              <p className="px-3 py-6 text-center text-xs text-fg-muted">Tidak ada file yang cocok.</p>
            ) : (
              <ul className="divide-y divide-border" role="listbox" aria-label="File hooks">
                {visible.map((f) => {
                  const active = f.path === selected?.path;
                  return (
                    <li key={f.path} role="option" aria-selected={active}>
                      <button
                        type="button"
                        onClick={() => {
                          setSelectedPath(f.path);
                          setHighlight(null);
                        }}
                        className={cn("w-full px-3 py-2.5 text-left hover:bg-surface-muted", active && "bg-primary-soft/50 shadow-[inset_3px_0_0_var(--color-primary)]")}
                      >
                        <span className="flex items-center gap-2">
                          {f.status === "error" ? (
                            <XCircle className="size-3.5 shrink-0 text-danger" aria-label="Gagal dimuat" />
                          ) : (
                            <CheckCircle2 className="size-3.5 shrink-0 text-primary" aria-label="Dimuat" />
                          )}
                          <span className="min-w-0 flex-1 truncate font-mono text-[13px]">{f.path}</span>
                          <span className="rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-[10px] text-fg-muted uppercase">{f.language}</span>
                        </span>
                        <span className="mt-1 flex flex-wrap gap-1 pl-5.5">
                          {f.status === "error" ? (
                            <span className="text-xs text-danger">Error baris {f.error?.line}</span>
                          ) : (
                            (["record", "route", "cron"] as const).map((k) => {
                              const n = f.registrations.filter((r) => r.kind === k).length;
                              return n ? (
                                <span key={k} className="text-xs text-fg-muted">
                                  {n} {KIND_META[k].label.toLowerCase()}
                                </span>
                              ) : null;
                            })
                          )}
                        </span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          {/* Detail file */}
          {selected && (
            <section aria-labelledby="hook-detail-title" className="min-w-0 space-y-4">
              <div className="rounded-lg border border-border bg-surface p-4">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 id="hook-detail-title" className="font-mono text-sm font-semibold">
                    {selected.path}
                  </h2>
                  {selected.status === "error" ? <Badge tone="danger">Gagal dimuat</Badge> : <Badge tone="primary">Dimuat</Badge>}
                  <span className="ml-auto text-xs text-fg-muted">Dimuat {fmt.format(new Date(selected.loadedAt))} UTC</span>
                </div>
                {selected.error && (
                  <p className="mt-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 font-mono text-xs text-danger">
                    {selected.path}:{selected.error.line}:{selected.error.column} — {selected.error.message}
                  </p>
                )}
                <h3 className="mt-4 text-[13px] font-medium">Registrasi</h3>
                {selected.registrations.length === 0 ? (
                  <p className="mt-1 text-xs text-fg-muted">
                    {selected.status === "error" ? "Belum ada registrasi karena file gagal dimuat." : "File ini tidak mendaftarkan hook apa pun."}
                  </p>
                ) : (
                  <ul className="mt-2 divide-y divide-border rounded-md border border-border">
                    {selected.registrations.map((r) => (
                      <li key={`${r.kind}-${r.line}`}>
                        <button
                          type="button"
                          onClick={() => setHighlight(r.line)}
                          className="flex w-full flex-wrap items-center gap-2 px-3 py-2 text-left hover:bg-surface-muted"
                          title="Tandai baris di kode"
                        >
                          <KindBadge kind={r.kind} />
                          <span className="min-w-0 flex-1 truncate font-mono text-xs">{registrationLabel(r)}</span>
                          <span className="font-mono text-[11px] text-fg-muted">baris {r.line}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
              </div>

              <SourceView file={selected} highlight={highlight} />

              <div className="rounded-lg border border-border bg-surface">
                <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
                  <h3 className="text-[13px] font-semibold">Eksekusi terbaru</h3>
                  <span className="font-mono text-xs text-fg-muted">{fileExecutions.length}</span>
                </div>
                {fileExecutions.length === 0 ? (
                  <p className="px-4 py-5 text-xs text-fg-muted">Belum ada eksekusi tercatat untuk file ini.</p>
                ) : (
                  <ul className="divide-y divide-border">
                    {fileExecutions.map((e) => (
                      <li key={e.id} className="grid gap-1 px-4 py-2.5 sm:grid-cols-[6rem_6.5rem_1fr_4.5rem] sm:items-center">
                        <span className="font-mono text-xs text-fg-muted">{fmtTime.format(new Date(e.at))}</span>
                        <span>
                          <ExecStatusBadge status={e.status} />
                        </span>
                        <span className="min-w-0">
                          <span className="block truncate font-mono text-xs">{e.target}</span>
                          {e.message && <span className="block text-xs break-words text-fg-muted">{e.message}</span>}
                          {e.rolledBack && <span className="block text-xs text-danger">Transaksi di-ROLLBACK: perubahan data dan $app.db() batal.</span>}
                        </span>
                        <span className="font-mono text-xs text-fg-muted sm:text-right">{e.durationMs} ms</span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </section>
          )}
        </div>

        <div className="grid gap-4 md:grid-cols-2">
          <section aria-labelledby="hook-order-title" className="rounded-lg border border-border bg-surface p-4">
            <h2 id="hook-order-title" className="text-sm font-semibold">
              Urutan satu request
            </h2>
            <ol className="mt-2 space-y-1.5 text-xs">
              {[
                ["Pre-check rule", "Pemanggil tanpa akses ditolak; hook before* tidak dijalankan."],
                ["Hook before*", "Boleh mengubah record; $app.db() memakai transaksi request."],
                ["Tulis + cek rule", "Rule gagal → seluruh transaksi di-ROLLBACK."],
                ["COMMIT", "Data tersimpan."],
                ["Hook after*", "Tempat efek samping: email, webhook, HTTP."],
              ].map(([title, text], i) => (
                <li key={title} className="flex gap-2">
                  <span className="grid size-5 shrink-0 place-items-center rounded-full bg-surface-muted font-mono text-[11px] font-semibold">{i + 1}</span>
                  <span>
                    <span className="font-medium">{title}</span> <span className="text-fg-muted">— {text}</span>
                  </span>
                </li>
              ))}
            </ol>
          </section>
          <section aria-labelledby="hook-runtime-title" className="rounded-lg border border-border bg-surface p-4">
            <h2 id="hook-runtime-title" className="text-sm font-semibold">
              Runtime
            </h2>
            <dl className="mt-2 grid grid-cols-[9rem_1fr] gap-x-3 gap-y-1.5 text-xs">
              <dt className="text-fg-muted">Timeout per eksekusi</dt>
              <dd className="font-mono">{runtime.timeoutMs} ms</dd>
              <dt className="text-fg-muted">TypeScript</dt>
              <dd className="font-mono">esbuild {runtime.esbuild}</dd>
              <dt className="text-fg-muted">Muat ulang</dt>
              <dd>{runtime.hotReload ? "Otomatis saat file disimpan" : "Restart server"}</dd>
            </dl>
          </section>
        </div>
      </div>
      )}
    </main>
  );
}
