import { Fragment, useMemo, useState } from "react";
import { AlertTriangle, CalendarClock, ChevronDown, ChevronRight, Code2, Play } from "lucide-react";
import type { HookExecution, HookFile } from "@/data/hooks";
import { ExecStatusBadge } from "@/components/HooksPage";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cronTable, relativeIn, type CronEntry } from "@/lib/hooks";
import { fetchCronRuns } from "@/lib/hooksApi";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

const fmt = new Intl.DateTimeFormat("id-ID", { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", timeZone: "UTC" });

interface CronViewProps {
  files: HookFile[];
  executions: HookExecution[];
  /** Waktu acuan untuk menghitung jadwal berikutnya. */
  now: Date;
  onRunNow: (job: CronEntry) => Promise<void>;
  onOpen: (file: string, line: number) => void;
}

/** Daftar job terjadwal (cronAdd) beserta jadwal berikutnya dan riwayat jalannya. */
export function CronView({ files, executions, now, onRunNow, onOpen }: CronViewProps) {
  const jobs = useMemo(() => cronTable(files, executions, now), [files, executions, now]);
  const [open, setOpen] = useState<string | null>(null);
  const [running, setRunning] = useState<string | null>(null);
  const [runsTick, setRunsTick] = useState(0);
  const key = (j: CronEntry) => `${j.file}:${j.line}`;
  const problems = jobs.filter((j) => !j.active);

  return (
    <div className="space-y-4">
      <p className="max-w-3xl text-[13px] text-fg-muted">
        Job dari <span className="font-mono">cronAdd(nama, jadwal, handler)</span>. Jadwal memakai format cron 5 kolom dalam <span className="font-mono">UTC</span>. Di
        deployment multi-instance, setiap job hanya dijalankan satu instance per jadwal (advisory lock).
      </p>

      {problems.length > 0 && (
        <div className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="status">
          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          <div>
            <p className="font-semibold">{problems.length} job tidak terjadwal.</p>
            <ul className="mt-1 space-y-0.5">
              {problems.map((j) => (
                <li key={key(j)}>
                  <span className="font-mono">{j.name}</span> ({j.file}:{j.line}) —{" "}
                  {j.error ? `jadwal "${j.schedule}" ditolak: ${j.error}.` : `nama sudah dipakai di ${j.duplicateOf?.file}:${j.duplicateOf?.line}.`}
                </li>
              ))}
            </ul>
          </div>
        </div>
      )}

      <section aria-labelledby="cron-title" className="rounded-lg border border-border bg-surface">
        <div className="flex items-center gap-2 border-b border-border px-4 py-2.5">
          <h2 id="cron-title" className="text-sm font-semibold">
            Job terjadwal
          </h2>
          <span className="font-mono text-xs text-fg-muted">{jobs.length}</span>
          <span className="ml-auto text-xs text-fg-muted">Sekarang {fmt.format(now)} UTC</span>
        </div>
        {jobs.length === 0 ? (
          <p className="px-4 py-8 text-center text-xs text-fg-muted">
            Belum ada job. Tambahkan <span className="font-mono">cronAdd("cleanup", "0 3 * * *", () =&gt; {"{ … }"})</span> di folder hooks.
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[52rem] text-xs">
              <thead>
                <tr className="border-b border-border text-left text-fg-muted">
                  <th scope="col" className="w-8 py-2 pl-4" aria-label="Detail" />
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Job
                  </th>
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Jadwal
                  </th>
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Berikutnya
                  </th>
                  <th scope="col" className="py-2 pr-3 font-medium">
                    Terakhir
                  </th>
                  <th scope="col" className="py-2 pr-4 text-right font-medium">
                    <span className="sr-only">Aksi</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {jobs.map((j) => {
                  const expanded = open === key(j);
                  const last = j.runs[0];
                  return (
                    <Fragment key={key(j)}>
                      <tr className={cn(!j.active && "bg-danger-soft/30")}>
                        <td className="py-2.5 pl-4 align-top">
                          <button
                            type="button"
                            onClick={() => setOpen(expanded ? null : key(j))}
                            aria-expanded={expanded}
                            aria-label={`Detail job ${j.name}`}
                            className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg"
                          >
                            {expanded ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                          </button>
                        </td>
                        <td className="py-2.5 pr-3 align-top">
                          <p className={cn("font-mono text-[13px] font-medium", !j.active && "text-fg-muted line-through decoration-danger/60")}>{j.name}</p>
                          <button
                            type="button"
                            onClick={() => onOpen(j.file, j.line)}
                            className="mt-0.5 flex items-center gap-1 font-mono text-[11px] text-fg-muted hover:text-fg hover:underline"
                            title="Buka kode di tab File"
                          >
                            <Code2 className="size-3" aria-hidden="true" />
                            {j.file}:{j.line}
                          </button>
                        </td>
                        <td className="py-2.5 pr-3 align-top">
                          <code className={cn("rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono", j.error && "text-danger")}>{j.schedule}</code>
                          <p className="mt-1 text-fg-muted">{j.error ? j.error : j.description}</p>
                        </td>
                        <td className="py-2.5 pr-3 align-top">
                          {j.next[0] ? (
                            <>
                              <p>{fmt.format(j.next[0])}</p>
                              <p className="text-fg-muted">{relativeIn(j.next[0], now)}</p>
                            </>
                          ) : (
                            <Badge tone="danger">tidak terjadwal</Badge>
                          )}
                        </td>
                        <td className="py-2.5 pr-3 align-top">
                          {last ? (
                            <span className="flex flex-col items-start gap-1">
                              <ExecStatusBadge status={last.status} />
                              <span className="text-fg-muted">
                                {fmt.format(new Date(last.at))} · {last.durationMs} ms
                              </span>
                            </span>
                          ) : (
                            <span className="text-fg-muted">Belum pernah jalan</span>
                          )}
                        </td>
                        <td className="py-2.5 pr-4 text-right align-top">
                          <Button
                            size="sm"
                            disabled={!j.active || running !== null}
                            onClick={async () => {
                              setRunning(j.name);
                              try {
                                await onRunNow(j);
                              } finally {
                                setRunning(null);
                                setRunsTick((n) => n + 1);
                              }
                            }} title={j.active ? "Jalankan handler sekarang, di luar jadwal" : "Job tidak aktif"}>
                            <Play aria-hidden="true" />
                            Jalankan sekarang
                          </Button>
                        </td>
                      </tr>
                      {expanded && (
                        <tr>
                          <td />
                          <td colSpan={5} className="pr-4 pb-3">
                            <div className="grid gap-3 md:grid-cols-2">
                              <div className="rounded-md border border-border p-3">
                                <h3 className="flex items-center gap-1.5 text-[13px] font-medium">
                                  <CalendarClock className="size-3.5 text-fg-muted" aria-hidden="true" />
                                  {j.next.length} jadwal berikutnya
                                </h3>
                                {j.next.length ? (
                                  <ol className="mt-1.5 space-y-0.5 font-mono">
                                    {j.next.map((d) => (
                                      <li key={d.toISOString()}>{fmt.format(d)} UTC</li>
                                    ))}
                                  </ol>
                                ) : (
                                  <p className="mt-1.5 text-fg-muted">Tidak ada: job tidak aktif.</p>
                                )}
                              </div>
                              <CronRunHistory name={j.name} tick={runsTick} />
                            </div>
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
      </section>
    </div>
  );
}

/** Riwayat jalan job dari `_cron_runs` (semua instance), terbaru dulu, dengan statistik durasi. */
function CronRunHistory({ name, tick }: { name: string; tick: number }) {
  const runs = useQuery((signal) => fetchCronRuns(name, signal), [name, tick]);
  const st = runs.data?.stats;
  return (
    <div className="rounded-md border border-border p-3">
      <h3 className="text-[13px] font-medium">Riwayat jalan</h3>
      {runs.error ? (
        <p role="alert" className="mt-1.5 text-danger">
          Riwayat tidak bisa dimuat: {runs.error.message}
        </p>
      ) : !runs.data ? (
        <p className="mt-1.5 text-fg-muted">Memuat…</p>
      ) : runs.data.items.length === 0 ? (
        <p className="mt-1.5 text-fg-muted">Belum ada riwayat.</p>
      ) : (
        <>
          {st && st.total > 0 && (
            <p className="mt-1 text-fg-muted">
              {st.total} jalan · {st.ok} ok · {st.error} error · {st.skipped} dilewati{st.avgMs != null ? ` · rata-rata ${st.avgMs} ms` : ""}
              {st.p95Ms != null ? ` · p95 ${st.p95Ms} ms` : ""}
            </p>
          )}
          <ul className="mt-1.5 space-y-1.5">
            {runs.data.items.slice(0, 5).map((r) => (
              <li key={`${r.scheduledAt}:${r.instance}`} className="flex flex-wrap items-center gap-2">
                <ExecStatusBadge status={(["ok", "error", "timeout", "skipped"].includes(r.status) ? r.status : "error") as "ok" | "error" | "timeout" | "skipped"} />
                <span className="text-fg-muted">
                  {fmt.format(new Date(r.scheduledAt))} · {r.durationMs ?? "—"} ms · {r.trigger}
                </span>
                {r.error && <span className="w-full break-words text-danger">{r.error}</span>}
                {r.warning && <span className="w-full break-words text-accent">{r.warning}</span>}
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}
