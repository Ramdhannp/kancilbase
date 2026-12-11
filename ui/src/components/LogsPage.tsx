import { Fragment, useEffect, useMemo, useState } from "react";
import { AlertTriangle, ChevronDown, ChevronRight, FileText, Info, Loader2, Menu, RefreshCw, RotateCcw, Search, XCircle, type LucideIcon } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/CopyButton";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { KIND_LABEL, KNOWN_KINDS, LOG_LEVEL_LABEL, LOG_RANGES, actorLabel, fetchLogs, rangeFrom, type LogEntry, type LogLevel, type LogRangeId } from "@/lib/logsApi";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

const PER_PAGE = 50;
const AUTO_MS = 10_000;
const fmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC" });
const selectClass = "h-8 rounded-md border border-border bg-surface px-2 text-xs text-fg focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary";

const LEVEL_META: Record<LogLevel, { icon: LucideIcon; tone: "info" | "accent" | "danger" }> = {
  info: { icon: Info, tone: "info" },
  warn: { icon: AlertTriangle, tone: "accent" },
  error: { icon: XCircle, tone: "danger" },
};

const STATUS_OPTIONS = [
  { id: "", label: "Semua status" },
  { id: "2xx", label: "2xx sukses" },
  { id: "3xx", label: "3xx alihan" },
  { id: "4xx", label: "4xx galat klien" },
  { id: "5xx", label: "5xx galat server" },
];

function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return v;
}

function statusTone(status: number): "primary" | "accent" | "danger" | "neutral" {
  if (status >= 500) return "danger";
  if (status >= 400) return "accent";
  if (status >= 200 && status < 300) return "primary";
  return "neutral";
}

export function LogsPage({ onOpenMenu }: { onOpenMenu: () => void }) {
  const [levels, setLevels] = useState<LogLevel[]>([]);
  const [kind, setKind] = useState("");
  const [status, setStatus] = useState("");
  const [actor, setActor] = useState("");
  const [range, setRange] = useState<LogRangeId>("24h");
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(1);
  const [auto, setAuto] = useState(false);
  const [open, setOpen] = useState<number | null>(null);
  const [stamp, setStamp] = useState(0);
  const dq = useDebounced(query.trim());
  const dActor = useDebounced(actor.trim());
  // Batas waktu dihitung ulang saat rentang diganti atau tiap muat ulang, bukan tiap render.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const from = useMemo(() => rangeFrom(range), [range, stamp]);

  const q = useQuery(
    (signal) => fetchLogs({ level: levels, kind: kind || undefined, status: status || undefined, actor: dActor || undefined, from, q: dq || undefined, page, perPage: PER_PAGE }, signal),
    [levels.join(","), kind, status, dActor, from, dq, page],
  );
  const { reload } = q;
  useEffect(() => {
    if (!auto) return;
    const t = window.setInterval(() => {
      if (document.visibilityState === "visible") setStamp((n) => n + 1);
    }, AUTO_MS);
    return () => window.clearInterval(t);
  }, [auto]);
  // `from` ikut bergeser tiap `stamp`, jadi query dimuat ulang dengan sendirinya; rentang "Semua" tanpa batas waktu perlu reload.
  useEffect(() => {
    if (range === "all" && stamp > 0) reload();
  }, [range, stamp, reload]);

  const data = q.data;
  const anyFilter = levels.length > 0 || kind !== "" || status !== "" || actor.trim() !== "" || query.trim() !== "";
  const first = <T,>(setter: (v: T) => void) => (v: T) => {
    setter(v);
    setPage(1);
    setOpen(null);
  };
  const toggleLevel = (l: LogLevel) => {
    setLevels((cur) => (cur.includes(l) ? cur.filter((x) => x !== l) : [...cur, l]));
    setPage(1);
    setOpen(null);
  };
  const reset = () => {
    setLevels([]);
    setKind("");
    setStatus("");
    setActor("");
    setQuery("");
    setPage(1);
  };

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <FileText className="size-5 text-fg-muted" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold">Logs</h1>
          <p className="text-xs text-fg-muted">Request, aksi admin, berkas, email, dan peristiwa server lainnya. Data sensitif sudah disaring server.</p>
        </div>
        <label className="flex items-center gap-2 text-xs text-fg-muted">
          <Switch checked={auto} onCheckedChange={setAuto} aria-label="Muat otomatis tiap 10 detik" />
          Muat otomatis
        </label>
        <Button size="md" onClick={() => setStamp((n) => n + 1)} disabled={q.loading} aria-label="Muat ulang log">
          <RefreshCw className={cn(q.loading && "animate-spin")} aria-hidden="true" />
        </Button>
      </header>

      <div className="min-h-0 flex-1 overflow-auto p-4">
        <div className="mx-auto max-w-6xl space-y-3">
          <div role="search" className="space-y-2 rounded-lg border border-border bg-surface px-4 py-3">
            <div className="flex flex-wrap items-center gap-2">
              <div className="flex gap-1" role="group" aria-label="Saring level">
                {(Object.keys(LOG_LEVEL_LABEL) as LogLevel[]).map((l) => (
                  <button key={l} type="button" aria-pressed={levels.includes(l)} onClick={() => toggleLevel(l)} className={cn("rounded-md px-2 py-1 text-xs", levels.includes(l) ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}>
                    {LOG_LEVEL_LABEL[l]}
                  </button>
                ))}
              </div>
              <select value={kind} onChange={(e) => first(setKind)(e.target.value)} aria-label="Jenis log" className={selectClass}>
                <option value="">Semua jenis</option>
                {KNOWN_KINDS.map((k) => (
                  <option key={k} value={k}>
                    {KIND_LABEL[k]}
                  </option>
                ))}
              </select>
              <select value={status} onChange={(e) => first(setStatus)(e.target.value)} aria-label="Status HTTP" className={selectClass}>
                {STATUS_OPTIONS.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.label}
                  </option>
                ))}
              </select>
              <div className="ml-auto flex gap-1" role="group" aria-label="Rentang waktu">
                {LOG_RANGES.map((r) => (
                  <button key={r.id} type="button" aria-pressed={range === r.id} onClick={() => first(setRange)(r.id)} className={cn("rounded-md px-2 py-1 text-xs", range === r.id ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}>
                    {r.label}
                  </button>
                ))}
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative min-w-56 flex-1">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                <Input value={query} onChange={(e) => first(setQuery)(e.target.value)} placeholder="Cari pesan, path, IP, collection, aksi, atau request id" aria-label="Cari log" className="pl-8" />
              </div>
              <Input value={actor} onChange={(e) => first(setActor)(e.target.value)} placeholder="Pelaku: _superusers, users, atau id" aria-label="Saring pelaku" className="w-64 font-mono" />
              {anyFilter && (
                <Button variant="ghost" onClick={reset}>
                  <RotateCcw aria-hidden="true" />
                  Reset
                </Button>
              )}
            </div>
          </div>

          {q.error && (
            <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
              <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="flex-1">Log tidak bisa dimuat: {q.error.message}</span>
              <Button size="sm" onClick={reload}>
                <RefreshCw aria-hidden="true" />
                Coba lagi
              </Button>
            </div>
          )}

          <section aria-label="Daftar log" className="rounded-lg border border-border bg-surface">
            <div className="flex items-center gap-2 border-b border-border px-4 py-2.5 text-xs text-fg-muted">
              <span aria-live="polite">
                <span className="font-mono text-fg">{data ? data.totalItems.toLocaleString("id-ID") : "…"}</span> entri
              </span>
              {q.loading && <Loader2 className="size-3.5 animate-spin" aria-label="Memuat" />}
              {auto && <Badge tone="info">otomatis 10 dtk</Badge>}
            </div>
            {!data && q.loading ? (
              <p className="px-4 py-6 text-xs text-fg-muted" role="status">
                Memuat log…
              </p>
            ) : data && data.items.length === 0 ? (
              <div className="px-4 py-10 text-center text-xs text-fg-muted">
                <p>{anyFilter ? "Tidak ada log yang cocok dengan saringan." : "Belum ada log di rentang waktu ini."}</p>
                {anyFilter && (
                  <Button size="sm" className="mt-2" onClick={reset}>
                    <RotateCcw aria-hidden="true" />
                    Hapus saringan
                  </Button>
                )}
              </div>
            ) : data ? (
              <div className={cn("overflow-x-auto", q.loading && "opacity-60")}>
                <table className="w-full min-w-[56rem] text-xs">
                  <thead>
                    <tr className="border-b border-border text-left text-fg-muted">
                      <th scope="col" className="w-8 py-2 pl-4" aria-label="Detail" />
                      <th scope="col" className="py-2 pr-3 font-medium">Waktu (UTC)</th>
                      <th scope="col" className="py-2 pr-3 font-medium">Level</th>
                      <th scope="col" className="py-2 pr-3 font-medium">Jenis</th>
                      <th scope="col" className="py-2 pr-3 font-medium">Pesan</th>
                      <th scope="col" className="py-2 pr-3 font-medium">Pelaku</th>
                      <th scope="col" className="py-2 pr-4 text-right font-medium">Status</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border">
                    {data.items.map((e) => (
                      <LogRow key={e.id} entry={e} expanded={open === e.id} onToggle={() => setOpen(open === e.id ? null : e.id)} />
                    ))}
                  </tbody>
                </table>
              </div>
            ) : null}
            {data && data.totalPages > 1 && (
              <nav aria-label="Halaman log" className="flex flex-wrap items-center gap-2 border-t border-border px-4 py-2.5 text-xs text-fg-muted">
                <span className="font-mono">
                  {(data.page - 1) * data.perPage + 1}–{Math.min(data.page * data.perPage, data.totalItems)} dari {data.totalItems.toLocaleString("id-ID")}
                </span>
                <div className="ml-auto flex items-center gap-2">
                  <Button size="sm" disabled={data.page <= 1 || q.loading} onClick={() => { setPage(data.page - 1); setOpen(null); }}>
                    Sebelumnya
                  </Button>
                  <span className="font-mono">
                    {data.page}/{data.totalPages}
                  </span>
                  <Button size="sm" disabled={data.page >= data.totalPages || q.loading} onClick={() => { setPage(data.page + 1); setOpen(null); }}>
                    Berikutnya
                  </Button>
                </div>
              </nav>
            )}
          </section>
        </div>
      </div>
    </main>
  );
}

function LogRow({ entry: e, expanded, onToggle }: { entry: LogEntry; expanded: boolean; onToggle: () => void }) {
  const m = LEVEL_META[e.level] ?? LEVEL_META.info;
  const summary = e.method && e.path ? `${e.method} ${e.path}` : e.message;
  const json = JSON.stringify(e.data, null, 2);
  return (
    <Fragment>
      <tr className={cn("align-top", e.level === "error" && "bg-danger-soft/25")}>
        <td className="py-2 pl-4">
          <button type="button" onClick={onToggle} aria-expanded={expanded} aria-label={`Detail log ${e.id}`} className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg">
            {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
          </button>
        </td>
        <td className="py-2 pr-3 font-mono whitespace-nowrap text-fg-muted">{fmt.format(new Date(e.createdAt))}</td>
        <td className="py-2 pr-3">
          <Badge tone={m.tone}>
            <m.icon className="size-3" aria-hidden="true" />
            {LOG_LEVEL_LABEL[e.level] ?? e.level}
          </Badge>
        </td>
        <td className="py-2 pr-3 whitespace-nowrap">{e.kind ? (KIND_LABEL[e.kind] ?? e.kind) : "—"}</td>
        <td className="max-w-md py-2 pr-3">
          <span className="block truncate font-mono" title={summary}>
            {summary}
          </span>
          {e.action && <span className="block truncate text-fg-muted">{e.action}{e.method && e.path ? ` · ${e.message}` : ""}</span>}
        </td>
        <td className="py-2 pr-3 font-mono whitespace-nowrap text-fg-muted">{actorLabel(e)}</td>
        <td className="py-2 pr-4 text-right whitespace-nowrap">
          {e.status ? (
            <span className="inline-flex items-center gap-1.5">
              <Badge tone={statusTone(e.status)}>{e.status}</Badge>
              {e.latencyMs !== null && <span className="font-mono text-fg-muted">{e.latencyMs} ms</span>}
            </span>
          ) : (
            "—"
          )}
        </td>
      </tr>
      {expanded && (
        <tr>
          <td />
          <td colSpan={6} className="space-y-2 pr-4 pb-3">
            <dl className="grid grid-cols-[8rem_1fr] gap-x-3 gap-y-1">
              <dt className="text-fg-muted">Pesan</dt>
              <dd className="break-words">{e.message}</dd>
              {e.requestId && (
                <>
                  <dt className="text-fg-muted">Request id</dt>
                  <dd className="font-mono break-all">{e.requestId}</dd>
                </>
              )}
              {e.ip && (
                <>
                  <dt className="text-fg-muted">IP</dt>
                  <dd className="font-mono">{e.ip}</dd>
                </>
              )}
              {e.collection && (
                <>
                  <dt className="text-fg-muted">Collection</dt>
                  <dd className="font-mono">
                    {e.collection}
                    {e.recordId ? `/${e.recordId}` : ""}
                  </dd>
                </>
              )}
              {e.actorId && (
                <>
                  <dt className="text-fg-muted">Pelaku</dt>
                  <dd className="font-mono break-all">
                    {e.actorCollection}:{e.actorId}
                  </dd>
                </>
              )}
              <dt className="text-fg-muted">ID log</dt>
              <dd className="font-mono">{e.id}</dd>
            </dl>
            {e.data !== null && e.data !== undefined && (
              <div className="relative">
                <pre className="max-h-72 overflow-auto rounded-md bg-sidebar px-3 py-2 font-mono text-[11px] text-sidebar-text">{json}</pre>
                <CopyButton text={json} className="absolute top-1.5 right-1.5" />
              </div>
            )}
          </td>
        </tr>
      )}
    </Fragment>
  );
}
