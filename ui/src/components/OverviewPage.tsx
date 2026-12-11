import type { ReactNode } from "react";
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Code2,
  Database,
  FileStack,
  FlaskConical,
  KeyRound,
  Lock,
  LockOpen,
  Menu,
  Plus,
  Radio,
  Rocket,
  Server,
  ShieldCheck,
  type LucideIcon,
} from "lucide-react";
import type { Collection } from "@/data/types";
import type { Migration } from "@/data/migrations";
import type { HookExecution, HookFile } from "@/data/hooks";
import { realtimeConnections, realtimeRuntime } from "@/data/realtimeOverview";
import { POSTGRES_SOURCE_LABEL, RUNNER_LABEL } from "@/data/instance";
import { overviewInstance, recentActivity, requestStats, requestsPerHour, type ActivityItem, type ActivityKind, type Health } from "@/data/overview";
import { CollectionTypeIcon } from "@/components/CollectionTypeIcon";
import { CopyButton } from "@/components/CopyButton";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { lockStatus } from "@/lib/lock";
import { cn } from "@/lib/utils";

interface OverviewPageProps {
  collections: Collection[];
  migrations: Migration[];
  hookFiles: HookFile[];
  hookRuns: HookExecution[];
  env: "dev" | "production";
  canEditSchema: boolean;
  schemaLockedReason: string;
  onOpenCollection: (id: string) => void;
  onCreateCollection: () => void;
  onOpenMenu: () => void;
}

function formatUptime(startedAt: string): string {
  const min = Math.max(0, Math.floor((Date.now() - new Date(startedAt).getTime()) / 60_000));
  const h = Math.floor(min / 60);
  const d = Math.floor(h / 24);
  if (d > 0) return `${d} hari ${h % 24} jam`;
  if (h > 0) return `${h} jam ${min % 60} menit`;
  return `${min} menit`;
}

function relativeTime(at: string): string {
  const min = Math.max(0, Math.round((Date.now() - new Date(at).getTime()) / 60_000));
  if (min < 1) return "baru saja";
  if (min < 60) return `${min} menit lalu`;
  const h = Math.round(min / 60);
  return h < 24 ? `${h} jam lalu` : `${Math.round(h / 24)} hari lalu`;
}

const nf = new Intl.NumberFormat("id-ID");

function Card({ title, icon: Icon, action, children, className, id }: { title: string; icon: LucideIcon; action?: ReactNode; children: ReactNode; className?: string; id: string }) {
  return (
    <section aria-labelledby={id} className={cn("flex min-w-0 flex-col rounded-lg border border-border bg-surface", className)}>
      <div className="flex items-center gap-2 border-b border-border px-4 py-3">
        <Icon className="size-4 text-primary" aria-hidden="true" />
        <h2 id={id} className="text-sm font-semibold">
          {title}
        </h2>
        {action && <div className="ml-auto">{action}</div>}
      </div>
      <div className="flex-1 p-4">{children}</div>
    </section>
  );
}

function Stat({ label, value, hint, icon: Icon, href }: { label: string; value: string; hint: ReactNode; icon: LucideIcon; href: string }) {
  return (
    <a href={href} className="group flex min-w-0 flex-col gap-1 rounded-lg border border-border bg-surface p-4 hover:border-primary/40 focus-visible:outline-2 focus-visible:outline-primary">
      <span className="flex items-center gap-1.5 text-xs text-fg-muted">
        <Icon className="size-3.5" aria-hidden="true" />
        {label}
      </span>
      <span className="font-mono text-2xl font-semibold">{value}</span>
      <span className="truncate text-xs text-fg-muted">{hint}</span>
    </a>
  );
}

/** Grafik batang mini request per jam; angka lengkap tersedia untuk pembaca layar. */
function RequestBars({ data }: { data: number[] }) {
  const max = Math.max(...data, 1);
  return (
    <figure className="space-y-2">
      <div className="flex h-20 items-end gap-1" aria-hidden="true">
        {data.map((v, i) => (
          <div
            key={i}
            title={`${v} request`}
            className={cn("flex-1 rounded-t-sm", i === data.length - 1 ? "bg-primary" : "bg-primary-soft")}
            style={{ height: `${Math.max(4, (v / max) * 100)}%` }}
          />
        ))}
      </div>
      <figcaption className="flex justify-between font-mono text-[11px] text-fg-muted">
        <span>12 jam lalu</span>
        <span className="sr-only">Request per jam: {data.join(", ")}.</span>
        <span>sekarang</span>
      </figcaption>
    </figure>
  );
}

const activityIcon: Record<ActivityKind, LucideIcon> = {
  record: Database,
  collection: Plus,
  rule: ShieldCheck,
  migration: FileStack,
  hook: Code2,
  auth: KeyRound,
};

function ActivityRow({ item }: { item: ActivityItem }) {
  const Icon = activityIcon[item.kind];
  const body = (
    <>
      <span
        className={cn(
          "grid size-7 shrink-0 place-items-center rounded-full",
          item.tone === "error" ? "bg-danger-soft text-danger" : item.tone === "warn" ? "bg-accent-soft text-accent" : "bg-surface-muted text-fg-muted",
        )}
      >
        <Icon className="size-3.5" aria-hidden="true" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block text-[13px]">
          {item.text} {item.target && <span className="font-mono break-all">{item.target}</span>}
        </span>
        <span className="block truncate text-xs text-fg-muted">
          <span className="font-mono">{item.actor}</span> · <time dateTime={item.at}>{relativeTime(item.at)}</time>
        </span>
      </span>
    </>
  );
  return (
    <li>
      {item.href ? (
        <a href={item.href} className="-mx-2 flex items-start gap-3 rounded-md px-2 py-2 hover:bg-surface-muted">
          {body}
        </a>
      ) : (
        <div className="flex items-start gap-3 py-2">{body}</div>
      )}
    </li>
  );
}

export function OverviewPage({
  collections,
  migrations,
  hookFiles,
  hookRuns,
  env,
  canEditSchema,
  schemaLockedReason,
  onOpenCollection,
  onCreateCollection,
  onOpenMenu,
}: OverviewPageProps) {
  const inst = { ...overviewInstance, env };
  const userCollections = collections.filter((c) => !c.isSystem);
  const totalRecords = collections.reduce((n, c) => n + c.records.length, 0);
  const lockedCols = userCollections.filter((c) => lockStatus(c.rules).level === "locked");
  const pendingMig = migrations.filter((m) => m.status === "pending");
  const driftMig = migrations.filter((m) => m.status === "drift" || m.status === "missing");
  const appliedMig = migrations.filter((m) => m.status === "applied").length;
  const hookErrorsFiles = hookFiles.filter((f) => f.status === "error");
  const since = Date.now() - 24 * 3600_000;
  const recentRuns = hookRuns.filter((r) => new Date(r.at).getTime() >= since);
  const failedRuns = recentRuns.filter((r) => r.status === "error" || r.status === "timeout");
  const liveConnections = realtimeConnections.length;

  const health: Health[] = [
    ...(driftMig.length
      ? [{ label: `${driftMig.length} migrasi tidak cocok`, detail: "Checksum berbeda atau file hilang dibanding tabel _migrations.", href: "#/migrations", tone: "error" as const }]
      : []),
    ...(hookErrorsFiles.length
      ? [{ label: `${hookErrorsFiles.length} file hook gagal dimuat`, detail: hookErrorsFiles.map((f) => f.path).join(", "), href: "#/hooks", tone: "error" as const }]
      : []),
    ...(pendingMig.length
      ? [{ label: `${pendingMig.length} migrasi belum dijalankan`, detail: "Jalankan kancil migrate up sebelum deploy.", href: "#/migrations", tone: "warn" as const }]
      : []),
    ...(lockedCols.length
      ? [
          {
            label: `${lockedCols.length} collection masih terkunci`,
            detail: `Hanya superuser yang bisa mengakses: ${lockedCols.map((c) => c.name).join(", ")}.`,
            href: "#/collections",
            tone: "warn" as const,
          },
        ]
      : []),
    ...(realtimeRuntime.listen !== "connected"
      ? [{ label: "Realtime menyambung ulang", detail: "LISTEN ke Postgres terputus; event ditahan di outbox.", href: "#/realtime", tone: "warn" as const }]
      : []),
  ];

  const sortedCols = [...collections].sort((a, b) => Number(a.isSystem) - Number(b.isSystem) || b.records.length - a.records.length);

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold">Beranda</h1>
          <p className="text-xs text-fg-muted">Ringkasan instance, data, dan aktivitas terbaru.</p>
        </div>
        <Badge tone={env === "production" ? "accent" : "info"}>{env === "production" ? "production" : "dev"}</Badge>
        <Button variant="primary" onClick={onCreateCollection} disabled={!canEditSchema} title={canEditSchema ? undefined : schemaLockedReason}>
          <Plus aria-hidden="true" />
          Collection baru
        </Button>
      </header>

      <div className="flex-1 overflow-y-auto">
        <div className="mx-auto max-w-6xl space-y-5 px-4 py-6">
          {/* Status kesehatan: hijau bila tak ada yang perlu ditindaklanjuti */}
          {health.length === 0 ? (
            <div role="status" className="flex items-center gap-2 rounded-lg border border-primary/30 bg-primary-soft px-4 py-3 text-[13px] text-primary">
              <CheckCircle2 className="size-4 shrink-0" aria-hidden="true" />
              <span>
                <span className="font-semibold">Semua sistem normal.</span> Migrasi sinkron, hooks termuat, realtime tersambung.
              </span>
            </div>
          ) : (
            <section aria-labelledby="ov-health" className="space-y-2">
              <h2 id="ov-health" className="sr-only">
                Perlu perhatian
              </h2>
              <ul className="grid gap-2 md:grid-cols-2">
                {health.map((h) => (
                  <li key={h.label}>
                    <a
                      href={h.href}
                      className={cn(
                        "flex h-full items-start gap-2 rounded-lg border px-4 py-3 text-[13px] hover:underline-offset-2",
                        h.tone === "error" ? "border-danger/30 bg-danger-soft text-danger" : "border-accent/30 bg-accent-soft text-accent",
                      )}
                    >
                      <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                      <span className="min-w-0 flex-1">
                        <span className="block font-semibold">{h.label}</span>
                        <span className="block text-xs break-words opacity-90">{h.detail}</span>
                      </span>
                      <ArrowRight className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                    </a>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {/* Angka utama */}
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <Stat
              label="Collections"
              value={nf.format(userCollections.length)}
              hint={`+${collections.length - userCollections.length} sistem · ${lockedCols.length} terkunci`}
              icon={Database}
              href="#/collections"
            />
            <Stat label="Total record" value={nf.format(totalRecords)} hint={`di ${collections.length} collection`} icon={Activity} href="#/collections" />
            <Stat
              label="Migrasi"
              value={`${appliedMig}/${migrations.length}`}
              hint={pendingMig.length ? `${pendingMig.length} belum dijalankan` : "semua sudah dijalankan"}
              icon={FileStack}
              href="#/migrations"
            />
            <Stat
              label="Hooks (24 jam)"
              value={nf.format(recentRuns.length)}
              hint={failedRuns.length ? `${failedRuns.length} gagal · ${hookFiles.length} file` : `semua sukses · ${hookFiles.length} file`}
              icon={Code2}
              href="#/hooks/logs"
            />
          </div>

          <div className="grid gap-5 lg:grid-cols-3">
            {/* Collections */}
            <Card
              id="ov-collections"
              title="Collections"
              icon={Database}
              className="lg:col-span-2"
              action={
                <a href="#/collections" className="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline">
                  Kelola
                  <ArrowRight className="size-3" aria-hidden="true" />
                </a>
              }
            >
              {sortedCols.length === 0 ? (
                <div className="space-y-2 py-6 text-center">
                  <p className="text-[13px] text-fg-muted">Belum ada collection. Buat yang pertama untuk mulai menyimpan data.</p>
                  <Button variant="primary" onClick={onCreateCollection} disabled={!canEditSchema}>
                    <Plus aria-hidden="true" />
                    Collection baru
                  </Button>
                </div>
              ) : (
                <div className="-mx-4 -my-4 overflow-x-auto">
                  <table className="w-full min-w-[520px] text-[13px]">
                    <thead>
                      <tr className="border-b border-border text-left text-xs text-fg-muted">
                        <th scope="col" className="px-4 py-2 font-medium">
                          Nama
                        </th>
                        <th scope="col" className="px-2 py-2 font-medium">
                          Tipe
                        </th>
                        <th scope="col" className="px-2 py-2 text-right font-medium">
                          Field
                        </th>
                        <th scope="col" className="px-2 py-2 text-right font-medium">
                          Record
                        </th>
                        <th scope="col" className="px-4 py-2 font-medium">
                          Akses
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {sortedCols.map((c) => {
                        const lock = lockStatus(c.rules);
                        return (
                          <tr key={c.id} className="border-b border-border last:border-0 hover:bg-surface-muted">
                            <td className="px-4 py-2">
                              <button
                                type="button"
                                onClick={() => onOpenCollection(c.id)}
                                className="flex items-center gap-2 text-left font-mono hover:text-primary hover:underline focus-visible:outline-2 focus-visible:outline-primary"
                              >
                                <CollectionTypeIcon collection={c} className="size-4 shrink-0 text-fg-muted" />
                                <span className="whitespace-nowrap">{c.name}</span>
                              </button>
                            </td>
                            <td className="px-2 py-2">
                              <span className="flex gap-1">
                                <Badge tone={c.type === "auth" ? "info" : "neutral"}>{c.type}</Badge>
                                {c.isSystem && <Badge tone="accent">sistem</Badge>}
                              </span>
                            </td>
                            <td className="px-2 py-2 text-right font-mono">{c.fields.length}</td>
                            <td className="px-2 py-2 text-right font-mono">{nf.format(c.records.length)}</td>
                            <td className="px-4 py-2">
                              <Badge tone={lock.level === "locked" ? "accent" : lock.level === "open" ? "primary" : "info"} title={lock.description}>
                                {lock.level === "locked" ? <Lock className="size-3" aria-hidden="true" /> : <LockOpen className="size-3" aria-hidden="true" />}
                                {lock.level === "partial" ? `${lock.locked.length}/5 terkunci` : lock.label}
                              </Badge>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </Card>

            {/* Instance */}
            <Card id="ov-instance" title="Instance" icon={Server}>
              <dl className="space-y-2.5 text-[13px]">
                <div className="flex justify-between gap-3">
                  <dt className="text-fg-muted">Versi</dt>
                  <dd className="font-mono">v{inst.version}</dd>
                </div>
                <div className="flex justify-between gap-3">
                  <dt className="text-fg-muted">Dijalankan lewat</dt>
                  <dd className="font-mono">{RUNNER_LABEL[inst.runner]}</dd>
                </div>
                <div className="flex justify-between gap-3">
                  <dt className="text-fg-muted">Menyala</dt>
                  <dd>{formatUptime(inst.startedAt)}</dd>
                </div>
                <div className="flex justify-between gap-3">
                  <dt className="text-fg-muted">Postgres</dt>
                  <dd className="text-right">
                    <span className="font-mono">{inst.postgres.version}</span>
                    <span className="block text-xs text-fg-muted">{POSTGRES_SOURCE_LABEL[inst.postgres.source]}</span>
                  </dd>
                </div>
                <div className="flex justify-between gap-3">
                  <dt className="text-fg-muted">Koneksi DB</dt>
                  <dd className="font-mono">
                    {inst.dbConnections.used}/{inst.dbConnections.max}
                  </dd>
                </div>
                <div className="flex justify-between gap-3">
                  <dt className="text-fg-muted">Memori</dt>
                  <dd className={cn("font-mono", inst.memoryMB >= 50 && "text-accent")}>{inst.memoryMB} MB</dd>
                </div>
                <div className="flex justify-between gap-3">
                  <dt className="text-fg-muted">Realtime</dt>
                  <dd className="text-right">
                    <span className="inline-flex items-center gap-1.5">
                      <span className={cn("size-2 rounded-full", realtimeRuntime.listen === "connected" ? "bg-primary" : "bg-accent")} aria-hidden="true" />
                      {liveConnections} koneksi
                    </span>
                  </dd>
                </div>
              </dl>
              <div className="mt-4 space-y-1">
                <p className="text-xs text-fg-muted">Alamat API</p>
                <div className="flex items-center gap-2 rounded-md bg-sidebar px-3 py-2">
                  <code className="min-w-0 flex-1 truncate font-mono text-xs text-sidebar-text">{inst.apiUrl}</code>
                  <CopyButton text={inst.apiUrl} className="shrink-0" />
                </div>
              </div>
            </Card>

            {/* Lalu lintas API */}
            <Card id="ov-traffic" title="Request API" icon={Activity}>
              <RequestBars data={requestsPerHour} />
              <dl className="mt-4 grid grid-cols-3 gap-2 text-center">
                <div>
                  <dt className="text-xs text-fg-muted">24 jam</dt>
                  <dd className="font-mono text-sm font-semibold">{nf.format(requestStats.total24h)}</dd>
                </div>
                <div>
                  <dt className="text-xs text-fg-muted">Error</dt>
                  <dd className={cn("font-mono text-sm font-semibold", requestStats.errorRate > 0.05 && "text-danger")}>
                    {(requestStats.errorRate * 100).toLocaleString("id-ID", { maximumFractionDigits: 1 })}%
                  </dd>
                </div>
                <div>
                  <dt className="text-xs text-fg-muted">p95</dt>
                  <dd className="font-mono text-sm font-semibold">{requestStats.p95Ms} ms</dd>
                </div>
              </dl>
            </Card>

            {/* Aktivitas terbaru */}
            <Card id="ov-activity" title="Aktivitas terbaru" icon={Activity}>
              <ul className="-my-2">
                {recentActivity.map((a) => (
                  <ActivityRow key={a.id} item={a} />
                ))}
              </ul>
            </Card>

            {/* Pintasan */}
            <Card id="ov-shortcuts" title="Pintasan" icon={Rocket}>
              <ul className="space-y-1">
                {[
                  { href: "#/api-explorer", icon: FlaskConical, label: "Coba endpoint di API Explorer" },
                  { href: "#/realtime", icon: Radio, label: "Pantau event realtime" },
                  { href: "#/hooks", icon: Code2, label: "Lihat file JS hooks" },
                  { href: "#/migrations/snapshot", icon: FileStack, label: "Ekspor snapshot migrasi" },
                  { href: "#/quickstart", icon: Rocket, label: "Panduan mulai cepat" },
                ].map((s) => (
                  <li key={s.href}>
                    <a href={s.href} className="-mx-2 flex items-center gap-2.5 rounded-md px-2 py-2 text-[13px] hover:bg-surface-muted">
                      <s.icon className="size-4 text-fg-muted" aria-hidden="true" />
                      <span className="flex-1">{s.label}</span>
                      <ArrowRight className="size-3.5 text-fg-muted" aria-hidden="true" />
                    </a>
                  </li>
                ))}
              </ul>
            </Card>
          </div>
        </div>
      </div>
    </main>
  );
}
