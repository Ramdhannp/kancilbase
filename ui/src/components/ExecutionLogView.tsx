import { Fragment, useMemo, useState } from "react";
import { ChevronDown, ChevronRight, Code2, RotateCcw, Search } from "lucide-react";
import type { ExecutionStatus, HookExecution, HookFile, HookKind } from "@/data/hooks";
import { CopyButton } from "@/components/CopyButton";
import { EXEC_META, ExecStatusBadge } from "@/components/HooksPage";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { redactText } from "@/lib/errors";

const fmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC" });

const PAGE = 25;

const KINDS: { id: HookKind | "all"; label: string }[] = [
  { id: "all", label: "Semua jenis" },
  { id: "record", label: "Hook data" },
  { id: "route", label: "Endpoint" },
  { id: "cron", label: "Cron" },
];

const RANGES = [
  { id: "1h", label: "1 jam", ms: 3600_000 },
  { id: "24h", label: "24 jam", ms: 24 * 3600_000 },
  { id: "all", label: "Semua", ms: Infinity },
] as const;

type RangeId = (typeof RANGES)[number]["id"];

/** Persentil ke-p (0–100) dari daftar angka. */
export function percentile(values: number[], p: number): number | null {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const idx = Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1));
  return sorted[idx];
}

/** Lokasi kode yang paling relevan: baris error di stack, atau baris pendaftaran hook-nya. */
export function sourceLocation(e: HookExecution, files: HookFile[]): { file: string; line: number } | null {
  const m = /\(([^():\s]+):(\d+):\d+\)/.exec(e.stack ?? e.message ?? "");
  if (m && files.some((f) => f.path === m[1])) return { file: m[1], line: Number(m[2]) };
  const f = files.find((x) => x.path === e.file);
  if (!f) return null;
  const reg = f.registrations.find((r) => {
    if (r.kind === "record") return e.target === `${r.event} ${r.collection}`;
    if (r.kind === "route") return e.target === `${r.method} ${r.path}`;
    return e.target === `cron ${r.name}`;
  });
  return { file: f.path, line: reg?.line ?? 1 };
}

interface ExecutionLogViewProps {
  files: HookFile[];
  executions: HookExecution[];
  now: Date;
  timeoutMs: number;
  onOpen: (file: string, line: number) => void;
}

/** Log eksekusi hook, endpoint, dan cron: siapa memanggil, berapa lama, dan kenapa gagal. */
export function ExecutionLogView({ files, executions, now, timeoutMs, onOpen }: ExecutionLogViewProps) {
  const [status, setStatus] = useState<ExecutionStatus | "all">("all");
  const [kind, setKind] = useState<HookKind | "all">("all");
  const [file, setFile] = useState("all");
  const [range, setRange] = useState<RangeId>("24h");
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(PAGE);
  const [open, setOpen] = useState<string | null>(null);

  const sorted = useMemo(() => [...executions].sort((a, b) => (a.at < b.at ? 1 : a.at > b.at ? -1 : 0)), [executions]);
  const windowMs = RANGES.find((r) => r.id === range)!.ms;
  const inRange = sorted.filter((e) => now.getTime() - new Date(e.at).getTime() <= windowMs);
  const q = query.trim().toLowerCase();
  const filtered = inRange.filter(
    (e) =>
      (status === "all" || e.status === status) &&
      (kind === "all" || e.kind === kind) &&
      (file === "all" || e.file === file) &&
      (!q || [e.target, e.message, e.requestId, e.recordId, e.actor].some((v) => v?.toLowerCase().includes(q))),
  );
  const shown = filtered.slice(0, limit);

  const failures = inRange.filter((e) => e.status === "error" || e.status === "timeout").length;
  const ran = inRange.filter((e) => e.status !== "skipped");
  const p95 = percentile(
    ran.map((e) => e.durationMs),
    95,
  );
  const filesInLog = [...new Set(sorted.map((e) => e.file))].sort();
  const anyFilter = status !== "all" || kind !== "all" || file !== "all" || q !== "";

  function reset() {
    setStatus("all");
    setKind("all");
    setFile("all");
    setQuery("");
    setLimit(PAGE);
  }

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <div className="rounded-lg border border-border bg-surface px-4 py-3">
          <p className="text-xs text-fg-muted">Eksekusi</p>
          <p className="font-mono text-2xl font-semibold">{inRange.length}</p>
        </div>
        <div className="rounded-lg border border-border bg-surface px-4 py-3">
          <p className="text-xs text-fg-muted">Gagal (error + timeout)</p>
          <p className={cn("font-mono text-2xl font-semibold", failures && "text-danger")}>
            {failures}
            <span className="ml-1 text-sm font-normal text-fg-muted">{ran.length ? `${Math.round((failures / ran.length) * 100)}%` : ""}</span>
          </p>
        </div>
        <div className="rounded-lg border border-border bg-surface px-4 py-3">
          <p className="text-xs text-fg-muted">Dilewati (pre-check rule)</p>
          <p className="font-mono text-2xl font-semibold">{inRange.filter((e) => e.status === "skipped").length}</p>
        </div>
        <div className="rounded-lg border border-border bg-surface px-4 py-3">
          <p className="text-xs text-fg-muted">Durasi p95</p>
          <p className={cn("font-mono text-2xl font-semibold", p95 !== null && p95 >= timeoutMs && "text-accent")}>{p95 === null ? "—" : `${p95} ms`}</p>
        </div>
      </div>

      <section aria-labelledby="log-title" className="rounded-lg border border-border bg-surface">
        <div className="space-y-2 border-b border-border px-4 py-2.5">
          <div className="flex flex-wrap items-center gap-2">
            <h2 id="log-title" className="text-sm font-semibold">
              Log eksekusi
            </h2>
            <span className="font-mono text-xs text-fg-muted">{filtered.length}</span>
            <div className="ml-auto flex gap-1" role="group" aria-label="Rentang waktu">
              {RANGES.map((r) => (
                <button
                  key={r.id}
                  type="button"
                  aria-pressed={range === r.id}
                  onClick={() => setRange(r.id)}
                  className={cn("rounded-md px-2 py-1 text-xs", range === r.id ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}
                >
                  {r.label}
                </button>
              ))}
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex flex-wrap gap-1" role="group" aria-label="Saring status">
              {(["all", "ok", "error", "timeout", "skipped"] as const).map((s) => (
                <button
                  key={s}
                  type="button"
                  aria-pressed={status === s}
                  onClick={() => setStatus(s)}
                  className={cn("rounded-md px-2 py-1 text-xs", status === s ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}
                >
                  {s === "all" ? "Semua status" : EXEC_META[s].label}
                </button>
              ))}
            </div>
            <select
              value={kind}
              onChange={(e) => setKind(e.target.value as HookKind | "all")}
              aria-label="Saring jenis"
              className="h-8 rounded-md border border-border bg-surface px-2 text-xs"
            >
              {KINDS.map((k) => (
                <option key={k.id} value={k.id}>
                  {k.label}
                </option>
              ))}
            </select>
            <select value={file} onChange={(e) => setFile(e.target.value)} aria-label="Saring file" className="h-8 rounded-md border border-border bg-surface px-2 font-mono text-xs">
              <option value="all">Semua file</option>
              {filesInLog.map((f) => (
                <option key={f} value={f}>
                  {f}
                </option>
              ))}
            </select>
            <div className="relative w-full sm:ml-auto sm:w-60">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
              <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari pesan, request id, record…" className="pl-8" aria-label="Cari log" />
            </div>
          </div>
        </div>

        {shown.length === 0 ? (
          <div className="px-4 py-8 text-center text-xs text-fg-muted">
            <p>{inRange.length === 0 ? "Belum ada eksekusi di rentang waktu ini." : "Tidak ada log yang cocok dengan saringan."}</p>
            {anyFilter && (
              <Button size="sm" className="mt-2" onClick={reset}>
                <RotateCcw aria-hidden="true" />
                Hapus saringan
              </Button>
            )}
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[48rem] text-xs">
              <thead>
                <tr className="border-b border-border text-left text-fg-muted">
                  <th scope="col" className="w-8 py-2 pl-4" aria-label="Detail" />
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Waktu (UTC)
                  </th>
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Status
                  </th>
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Target
                  </th>
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Pemanggil
                  </th>
                  <th scope="col" className="py-2 pr-4 text-right font-medium">
                    Durasi
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {shown.map((e) => {
                  const expanded = open === e.id;
                  const loc = sourceLocation(e, files);
                  const pct = Math.min(100, (e.durationMs / timeoutMs) * 100);
                  return (
                    <Fragment key={e.id}>
                      <tr className={cn("align-top", (e.status === "error" || e.status === "timeout") && "bg-danger-soft/25")}>
                        <td className="py-2 pl-4">
                          <button
                            type="button"
                            onClick={() => setOpen(expanded ? null : e.id)}
                            aria-expanded={expanded}
                            aria-label={`Detail eksekusi ${e.target} ${fmt.format(new Date(e.at))}`}
                            className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg"
                          >
                            {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                          </button>
                        </td>
                        <td className="py-2 pr-3 font-mono whitespace-nowrap text-fg-muted">{fmt.format(new Date(e.at))}</td>
                        <td className="py-2 pr-3">
                          <ExecStatusBadge status={e.status} />
                        </td>
                        <td className="max-w-[28rem] py-2 pr-3">
                          <p className="truncate font-mono">{e.target}</p>
                          {e.message && <p className={cn("truncate", e.status === "error" || e.status === "timeout" ? "text-danger" : "text-fg-muted")}>{e.message}</p>}
                        </td>
                        <td className="py-2 pr-3 font-mono text-fg-muted">{e.actor ?? "—"}</td>
                        <td className="py-2 pr-4 text-right font-mono whitespace-nowrap">{e.durationMs} ms</td>
                      </tr>
                      {expanded && (
                        <tr>
                          <td />
                          <td colSpan={5} className="space-y-3 pr-4 pb-3">
                            <dl className="grid grid-cols-[7rem_1fr] gap-x-3 gap-y-1">
                              <dt className="text-fg-muted">File</dt>
                              <dd>
                                {loc ? (
                                  <button type="button" onClick={() => onOpen(loc.file, loc.line)} className="inline-flex items-center gap-1 font-mono hover:underline">
                                    <Code2 className="size-3" aria-hidden="true" />
                                    {loc.file}:{loc.line}
                                  </button>
                                ) : (
                                  <span className="font-mono">{e.file}</span>
                                )}
                              </dd>
                              {e.requestId && (
                                <>
                                  <dt className="text-fg-muted">Request id</dt>
                                  <dd className="font-mono">{e.requestId}</dd>
                                </>
                              )}
                              {e.recordId && (
                                <>
                                  <dt className="text-fg-muted">Record</dt>
                                  <dd className="font-mono">{e.recordId}</dd>
                                </>
                              )}
                              <dt className="text-fg-muted">Durasi</dt>
                              <dd className="flex items-center gap-2">
                                <span className="h-1.5 w-40 overflow-hidden rounded-full bg-surface-muted" aria-hidden="true">
                                  <span className={cn("block h-full rounded-full", pct >= 100 ? "bg-danger" : pct > 50 ? "bg-accent" : "bg-primary")} style={{ width: `${pct}%` }} />
                                </span>
                                <span className="font-mono">
                                  {e.durationMs} / {timeoutMs} ms
                                </span>
                              </dd>
                            </dl>
                            {e.rolledBack && (
                              <p className="rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-danger">
                                Transaksi request di-ROLLBACK: record tidak tersimpan dan perubahan lewat $app.db() ikut batal.
                              </p>
                            )}
                            {e.output && e.output.length > 0 && (
                              <div className="overflow-hidden rounded-md bg-sidebar">
                                <p className="border-b border-sidebar-muted px-3 py-1 font-mono text-[11px] text-sidebar-text-muted">console</p>
                                <pre className="overflow-x-auto px-3 py-2 font-mono text-sidebar-text">{e.output.map((l) => redactText(l)).join("\n")}</pre>
                              </div>
                            )}
                            {e.stack && (
                              <div className="overflow-hidden rounded-md bg-sidebar">
                                <div className="flex items-center border-b border-sidebar-muted px-3 py-1">
                                  <span className="font-mono text-[11px] text-sidebar-text-muted">stack</span>
                                  <CopyButton text={redactText(e.stack)} className="ml-auto" />
                                </div>
                                <pre className="overflow-x-auto px-3 py-2 font-mono text-danger-soft">{redactText(e.stack)}</pre>
                              </div>
                            )}
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {filtered.length > shown.length && (
          <div className="border-t border-border px-4 py-2.5 text-center">
            <Button size="sm" onClick={() => setLimit((n) => n + PAGE)}>
              Muat {Math.min(PAGE, filtered.length - shown.length)} lagi
            </Button>
          </div>
        )}
      </section>
      <p className="text-xs text-fg-muted">
        Log disimpan di <span className="font-mono">_logs</span> dan ikut dibersihkan sesuai retensi log. Hook yang dilewati karena pre-check rule gagal tetap
        dicatat supaya penolakan akses mudah dilacak.
      </p>
    </div>
  );
}
