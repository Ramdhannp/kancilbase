import { useEffect, type ReactNode } from "react";
import { Activity, AlertTriangle, ArrowRight, CheckCircle2, Code2, Database, FileStack, FlaskConical, HardDrive, Loader2, Lock, LockOpen, Menu, Plus, Puzzle, Radio, RefreshCw, Rocket, Server, Users, type LucideIcon } from "lucide-react";
import type { Collection } from "@/data/types";
import type { OverviewWarning } from "@/data/overview";
import { CollectionTypeIcon } from "@/components/CollectionTypeIcon";
import { CopyButton } from "@/components/CopyButton";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { lockStatus } from "@/lib/lock";
import { fetchOverview, formatUptime, versionLabel, warningHref, warningTone } from "@/lib/overviewApi";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

interface OverviewPageProps {
  collections: Collection[];
  env: "dev" | "production";
  canEditSchema: boolean;
  schemaLockedReason: string;
  onOpenCollection: (id: string) => void;
  onCreateCollection: () => void;
  onOpenMenu: () => void;
}

/** Muat ulang ringkasan tiap 30 detik selama tab terlihat. */
const REFRESH_MS = 30_000;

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

function WarningItem({ w }: { w: OverviewWarning }) {
  const tone = warningTone(w);
  const items = w.items ?? [];
  return (
    <li>
      <a
        href={warningHref(w.code)}
        className={cn("flex h-full items-start gap-2 rounded-lg border px-4 py-3 text-[13px] hover:underline-offset-2", tone === "error" ? "border-danger/30 bg-danger-soft text-danger" : "border-accent/30 bg-accent-soft text-accent")}
      >
        <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
        <span className="min-w-0 flex-1">
          <span className="block font-semibold">{w.message}</span>
          {items.length > 0 && (
            <span className="block text-xs break-words opacity-90">
              {items.slice(0, 4).join(", ")}
              {items.length > 4 ? ` dan ${items.length - 4} lainnya` : ""}
            </span>
          )}
        </span>
        <ArrowRight className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      </a>
    </li>
  );
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex justify-between gap-3">
      <dt className="text-fg-muted">{label}</dt>
      <dd className="text-right">{children}</dd>
    </div>
  );
}

export function OverviewPage({ collections, env, canEditSchema, schemaLockedReason, onOpenCollection, onCreateCollection, onOpenMenu }: OverviewPageProps) {
  const q = useQuery((signal) => fetchOverview(signal), []);
  const ov = q.data;
  const { reload } = q;
  useEffect(() => {
    const t = window.setInterval(() => {
      if (document.visibilityState === "visible") reload();
    }, REFRESH_MS);
    return () => window.clearInterval(t);
  }, [reload]);

  const userCollections = collections.filter((c) => !c.isSystem);
  const lockedCols = userCollections.filter((c) => lockStatus(c.rules).level === "locked");
  const sortedCols = [...collections].sort((a, b) => Number(a.isSystem) - Number(b.isSystem) || (b.recordCount ?? 0) - (a.recordCount ?? 0));
  const apiUrl = `${window.location.origin}/api`;
  const warnings = ov?.warnings ?? [];

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold">Beranda</h1>
          <p className="text-xs text-fg-muted">Ringkasan instance dan data.</p>
        </div>
        <Badge tone={env === "production" ? "accent" : "info"}>{env === "production" ? "production" : "dev"}</Badge>
        <Button size="md" onClick={reload} disabled={q.loading} aria-label="Muat ulang ringkasan">
          <RefreshCw className={cn(q.loading && "animate-spin")} aria-hidden="true" />
        </Button>
        <Button variant="primary" onClick={onCreateCollection} disabled={!canEditSchema} title={canEditSchema ? undefined : schemaLockedReason}>
          <Plus aria-hidden="true" />
          Collection baru
        </Button>
      </header>

      <div className="flex-1 overflow-y-auto">
        <div className="mx-auto max-w-6xl space-y-5 px-4 py-6">
          {q.error && (
            <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
              <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="flex-1">Ringkasan instance tidak bisa dimuat: {q.error.message}</span>
              <Button size="sm" onClick={reload}>
                <RefreshCw aria-hidden="true" />
                Coba lagi
              </Button>
            </div>
          )}

          {!ov && q.loading && (
            <p className="flex items-center gap-2 text-xs text-fg-muted" role="status">
              <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
              Memuat ringkasan…
            </p>
          )}

          {ov &&
            (warnings.length === 0 ? (
              <div role="status" className="flex items-center gap-2 rounded-lg border border-primary/30 bg-primary-soft px-4 py-3 text-[13px] text-primary">
                <CheckCircle2 className="size-4 shrink-0" aria-hidden="true" />
                <span>
                  <span className="font-semibold">Semua sistem normal.</span> Migrasi sinkron dan tidak ada peringatan startup.
                </span>
              </div>
            ) : (
              <section aria-labelledby="ov-health" className="space-y-2">
                <h2 id="ov-health" className="sr-only">
                  Perlu perhatian
                </h2>
                <ul className="grid gap-2 md:grid-cols-2">
                  {warnings.map((w) => (
                    <WarningItem key={w.code} w={w} />
                  ))}
                </ul>
              </section>
            ))}

          {ov && ov.hooks.errors > 0 && (
            <a href="#/hooks" className="flex items-start gap-2 rounded-lg border border-danger/30 bg-danger-soft px-4 py-3 text-[13px] text-danger">
              <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <span className="flex-1 font-semibold">{ov.hooks.errors} file hook gagal dimuat</span>
              <ArrowRight className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            </a>
          )}

          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <Stat label="Collections" value={ov ? nf.format(ov.counts.collections) : "—"} hint={ov ? `+${ov.counts.systemCollections} sistem · ${lockedCols.length} terkunci` : " "} icon={Database} href="#/collections" />
            <Stat label="Total record" value={ov ? `${ov.counts.recordsApproximate ? "≈" : ""}${nf.format(ov.counts.records)}` : "—"} hint={ov?.counts.recordsApproximate ? "perkiraan statistik Postgres" : " "} icon={Activity} href="#/collections" />
            <Stat label="Pengguna" value={ov ? nf.format(ov.counts.users) : "—"} hint="di collection auth" icon={Users} href="#/collections" />
            <Stat label="Berkas" value={ov ? nf.format(ov.counts.files) : "—"} hint={ov?.storage.driver ? `driver ${ov.storage.driver}` : "belum ada driver"} icon={HardDrive} href="#/files" />
          </div>

          <div className="grid gap-5 lg:grid-cols-3">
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
                            <td className="px-2 py-2 text-right font-mono">{nf.format(c.recordCount ?? 0)}</td>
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

            <Card id="ov-instance" title="Instance" icon={Server}>
              {ov ? (
                <dl className="space-y-2.5 text-[13px]">
                  <Row label="Versi">
                    <span className="font-mono">{versionLabel(ov.version)}</span>
                  </Row>
                  <Row label="Mode">
                    <span className="font-mono">{ov.env}</span>
                  </Row>
                  <Row label="Menyala">{formatUptime(ov.uptimeSeconds)}</Row>
                  <Row label="Postgres">
                    <span className="font-mono">{ov.postgres.version}</span>
                  </Row>
                  <Row label="Realtime">
                    {ov.realtime.enabled ? (
                      <span className="inline-flex items-center gap-1.5">
                        <span className="size-2 rounded-full bg-primary" aria-hidden="true" />
                        {ov.realtime.clients} koneksi
                      </span>
                    ) : (
                      <span className="text-fg-muted">nonaktif</span>
                    )}
                  </Row>
                  <Row label="Hooks">{ov.hooks.enabled ? `${ov.hooks.files} file · ${ov.hooks.recordHooks} hook · ${ov.hooks.routes} route · ${ov.hooks.crons} cron` : <span className="text-fg-muted">nonaktif</span>}</Row>
                  <Row label="Plugin">{ov.plugins.loaded > 0 ? `${ov.plugins.active.length}/${ov.plugins.loaded} aktif` : <span className="text-fg-muted">tidak ada</span>}</Row>
                  <Row label="Email (SMTP)">{ov.smtp.configured ? "terkonfigurasi" : <span className="text-fg-muted">belum diatur</span>}</Row>
                  <Row label="OAuth2">{ov.oauth.enabled.length > 0 ? ov.oauth.enabled.join(", ") : <span className="text-fg-muted">tidak ada</span>}</Row>
                </dl>
              ) : (
                <p className="text-xs text-fg-muted">{q.loading ? "Memuat…" : "Tidak tersedia."}</p>
              )}
              <div className="mt-4 space-y-1">
                <p className="text-xs text-fg-muted">Alamat API</p>
                <div className="flex items-center gap-2 rounded-md bg-sidebar px-3 py-2">
                  <code className="min-w-0 flex-1 truncate font-mono text-xs text-sidebar-text">{apiUrl}</code>
                  <CopyButton text={apiUrl} className="shrink-0" />
                </div>
              </div>
            </Card>

            <Card id="ov-shortcuts" title="Pintasan" icon={Rocket} className="lg:col-span-3">
              <ul className="grid gap-x-6 gap-y-1 sm:grid-cols-2 lg:grid-cols-3">
                {[
                  { href: "#/api-explorer", icon: FlaskConical, label: "Coba endpoint di API Explorer" },
                  { href: "#/realtime", icon: Radio, label: "Pantau event realtime" },
                  { href: "#/hooks", icon: Code2, label: "Lihat file JS hooks" },
                  { href: "#/plugins", icon: Puzzle, label: "Kelola plugin" },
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
