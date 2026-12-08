import { useEffect, useState } from "react";
import { AlertTriangle, ArrowDownUp, CheckCircle2, CircleDashed, Eye, FileQuestion, FileStack, Loader2, Menu, RefreshCw, Search, ServerCrash, ShieldAlert, ShieldCheck, type LucideIcon } from "lucide-react";
import type { Collection, RuleLogEntry } from "@/data/types";
import { MigrationPreview } from "@/components/MigrationPreview";
import { MigrationStatusBadge } from "@/components/MigrationStatus";
import { SchemaModeSettings } from "@/components/SchemaModeSettings";
import { SnapshotPanel } from "@/components/SnapshotPanel";
import { AuditLogPanel } from "@/components/AuditLogPanel";
import { buildAuditLog } from "@/lib/auditLog";
import type { SchemaSettings } from "@/lib/schemaMode";
import { checksumInfo, type ChecksumVerdict } from "@/lib/migrationChecksum";
import { fetchMigrationsStatus, migrationsLoaded, type MigrationsLoad } from "@/lib/migrationsApi";
import { Button } from "@/components/ui/button";
import { MIGRATIONS_DIR, type Migration, type MigrationStatus } from "@/data/migrations";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

const fmt = new Intl.DateTimeFormat("id-ID", { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" });

const FILTERS: { id: MigrationStatus | "all"; label: string }[] = [
  { id: "all", label: "Semua" },
  { id: "applied", label: "Sudah jalan" },
  { id: "pending", label: "Belum jalan" },
  { id: "drift", label: "Checksum beda" },
  { id: "missing", label: "File hilang" },
];

const CHECKSUM_UI: Record<ChecksumVerdict, { icon: LucideIcon; tone: string }> = {
  match: { icon: ShieldCheck, tone: "text-primary" },
  mismatch: { icon: ShieldAlert, tone: "text-danger" },
  unrecorded: { icon: CircleDashed, tone: "text-fg-muted" },
  "file-missing": { icon: FileQuestion, tone: "text-accent" },
};

function SummaryCard({ label, value, tone, onClick, active }: { label: string; value: number; tone: string; onClick: () => void; active: boolean }) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={cn(
        "rounded-lg border bg-surface px-4 py-3 text-left transition-colors focus-visible:outline-2 focus-visible:outline-primary",
        active ? "border-primary ring-1 ring-primary" : "border-border hover:border-border-strong",
      )}
    >
      <p className="text-xs text-fg-muted">{label}</p>
      <p className={cn("font-mono text-2xl font-semibold", tone)}>{value}</p>
    </button>
  );
}

interface MigrationsPageProps {
  /** Email superuser yang sedang masuk (jejak audit pengaturan). */
  actor: string;
  collections: Collection[];
  settings: SchemaSettings;
  onSettingsChange: (s: SchemaSettings) => void;
  view: "files" | "settings" | "snapshot" | "audit";
  ruleLogs: RuleLogEntry[];
  items: Migration[];
  onItemsChange: (items: Migration[]) => void;
  baseline: Collection[];
  onBaselineChange: (c: Collection[]) => void;
  onOpenMenu: () => void;
}

export function MigrationsPage({ actor, collections, settings, onSettingsChange, view, ruleLogs, items, onItemsChange, baseline, onBaselineChange, onOpenMenu }: MigrationsPageProps) {
  const env = settings.env;
  const [preview, setPreview] = useState<Migration[] | null>(null);
  const [done, setDone] = useState<string | null>(null);
  // Muat daftar: kerangka saat pertama dibuka, galat dengan tombol coba lagi.
  const [load, setLoad] = useState<"loading" | MigrationsLoad>(() => (migrationsLoaded() ? { ok: true } : "loading"));
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (migrationsLoaded() && attempt === 0) return;
    let alive = true;
    setLoad("loading");
    fetchMigrationsStatus()
      .catch((): MigrationsLoad => ({ ok: false, message: "Server tidak terjangkau.", detail: "Daftar migrasi tidak bisa dimuat. Periksa koneksimu, lalu coba lagi." }))
      .then((r) => alive && setLoad(r));
    return () => {
      alive = false;
    };
  }, [attempt]);

  function run(files: string[], opts: { force: boolean }) {
    const at = new Date().toISOString();
    onItemsChange(items.map((m) => (files.includes(m.file) ? { ...m, status: "applied", appliedAt: at, appliedChecksum: m.checksum, appliedVia: "ui", durationMs: 40 + (m.sql.length % 90) } : m)));
    setPreview(null);
    setDone(`${files.length} migrasi dijalankan${opts.force ? " (--force)" : ""}.`);
  }
  const [filter, setFilter] = useState<MigrationStatus | "all">("all");
  const [query, setQuery] = useState("");
  // Riwayat: urutan menurut nama file (awalan timestamp = urutan eksekusi).
  const [newestFirst, setNewestFirst] = useState(false);

  const count = (s: MigrationStatus) => items.filter((m) => m.status === s).length;
  const q = query.trim().toLowerCase();
  const visible = [...items]
    .sort((a, b) => (newestFirst ? b.file.localeCompare(a.file) : a.file.localeCompare(b.file)))
    .filter((m) => filter === "all" || m.status === filter)
    .filter((m) => !q || m.file.toLowerCase().includes(q) || m.summary.toLowerCase().includes(q) || m.collections.some((c) => c.includes(q)));
  const problems = count("drift") + count("missing");
  const lastApplied = items
    .filter((m) => m.status === "applied" || m.status === "drift")
    .filter((m) => m.appliedAt)
    .sort((a, b) => (b.appliedAt ?? "").localeCompare(a.appliedAt ?? ""))[0];

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <FileStack className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Migrasi</h1>
        <Badge tone={env === "production" ? "danger" : "accent"} className="font-mono">
          KANCIL_ENV={env}
        </Badge>
        <p className="ml-auto font-mono text-xs text-fg-muted">--migrations-dir {MIGRATIONS_DIR}</p>
        <nav aria-label="Bagian migrasi" className="-mb-3 flex w-full gap-1">
          {(
            [
              ["files", "File migrasi", "#/migrations"],
              ["snapshot", "Snapshot", "#/migrations/snapshot"],
              ["audit", "Log audit", "#/migrations/audit"],
              ["settings", "Pengaturan mode", "#/migrations/settings"],
            ] as const
          ).map(([id, label, href]) => (
            <a
              key={id}
              href={href}
              aria-current={view === id ? "page" : undefined}
              className={cn(
                "border-b-2 px-3 py-2 text-[13px] font-medium whitespace-nowrap",
                view === id ? "border-primary text-primary" : "border-transparent text-fg-muted hover:text-fg",
              )}
            >
              {label}
            </a>
          ))}
        </nav>
      </header>

      {view === "snapshot" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <SnapshotPanel
            baseline={baseline}
            collections={collections}
            settings={settings}
            onSave={(file, sql, touched) => {
              const at = new Date().toISOString();
              const checksum = Array.from({ length: 64 }, (_, i) => ((file.charCodeAt(i % file.length) + i * 7) % 16).toString(16)).join("");
              onItemsChange([
                ...items,
                { file, status: "applied", checksum, appliedChecksum: checksum, appliedAt: at, appliedVia: "ui", durationMs: 12, summary: "Snapshot metadata", collections: touched, destructive: false, sql },
              ]);
              onBaselineChange(collections);
            }}
          />
        </div>
      ) : view === "audit" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <AuditLogPanel events={buildAuditLog({ ruleLogs, migrations: items, collections, settings })} />
        </div>
      ) : view === "settings" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <SchemaModeSettings settings={settings} onChange={onSettingsChange} actor={actor} />
        </div>
      ) : load === "loading" ? (
        <div className="min-h-0 flex-1 space-y-4 overflow-auto p-4" role="status" aria-label="Memuat daftar migrasi" aria-busy="true">
          <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
            {[0, 1, 2, 3].map((i) => (
              <div key={i} className="h-[74px] animate-pulse rounded-lg border border-border bg-surface" />
            ))}
          </div>
          <div className="space-y-px overflow-hidden rounded-lg border border-border bg-surface">
            {[0, 1, 2, 3, 4].map((i) => (
              <div key={i} className="flex items-center gap-4 px-4 py-3.5">
                <div className="h-3.5 w-56 animate-pulse rounded bg-surface-muted" />
                <div className="ml-auto h-3.5 w-20 animate-pulse rounded bg-surface-muted" />
              </div>
            ))}
          </div>
          <p className="flex items-center justify-center gap-2 text-xs text-fg-muted">
            <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
            Memuat daftar migrasi…
          </p>
        </div>
      ) : !load.ok ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <div role="alert" className="mx-auto mt-8 max-w-md space-y-3 rounded-lg border border-danger/30 bg-danger-soft p-5 text-center">
            <ServerCrash className="mx-auto size-6 text-danger" aria-hidden="true" />
            <p className="text-sm font-semibold text-danger">{load.message}</p>
            <p className="text-xs text-danger">{load.detail}</p>
            <Button variant="outline" onClick={() => setAttempt((n) => n + 1)}>
              <RefreshCw aria-hidden="true" />
              Coba lagi
            </Button>
          </div>
        </div>
      ) : (
      <div className="min-h-0 flex-1 space-y-4 overflow-auto p-4">
        <p className="max-w-3xl text-[13px] text-fg-muted">
          {env === "dev"
            ? "Setiap perubahan skema dari admin UI ditulis sebagai file migrasi (DDL + diff metadata _collections). Commit foldernya, lalu jalankan kancil migrate up saat deploy."
            : "Perubahan skema dari UI dimatikan di production. Jalankan migrasi lewat CLI; advisory lock memastikan hanya satu instance yang menjalankannya."}
        </p>

        {lastApplied && (
          <p className="text-xs text-fg-muted">
            Skema terakhir diubah oleh <span className="font-mono text-fg">{lastApplied.file}</span> pada <time dateTime={lastApplied.appliedAt ?? undefined}>{fmt.format(new Date(lastApplied.appliedAt!))}</time> UTC · total{" "}
            <span className="font-mono text-fg">{items.length}</span> file
          </p>
        )}

        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <SummaryCard label="Sudah jalan" value={count("applied")} tone="text-primary" active={filter === "applied"} onClick={() => setFilter(filter === "applied" ? "all" : "applied")} />
          <SummaryCard label="Belum jalan" value={count("pending")} tone="text-fg" active={filter === "pending"} onClick={() => setFilter(filter === "pending" ? "all" : "pending")} />
          <SummaryCard label="Checksum beda" value={count("drift")} tone="text-danger" active={filter === "drift"} onClick={() => setFilter(filter === "drift" ? "all" : "drift")} />
          <SummaryCard label="File hilang" value={count("missing")} tone="text-accent" active={filter === "missing"} onClick={() => setFilter(filter === "missing" ? "all" : "missing")} />
        </div>

        {done && (
          <p className="flex items-center gap-2 rounded-md border border-primary/30 bg-primary-soft px-3 py-2.5 text-xs text-primary" role="status">
            <CheckCircle2 className="size-3.5 shrink-0" aria-hidden="true" />
            {done}
            <button type="button" onClick={() => setDone(null)} className="ml-auto underline underline-offset-2">
              Tutup
            </button>
          </p>
        )}

        {problems > 0 && (
          <p className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="status">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <span>
              <span className="font-semibold">Ada {problems} migrasi yang tidak cocok</span> antara folder <span className="font-mono">{MIGRATIONS_DIR}</span> dan tabel{" "}
              <span className="font-mono">_migrations</span>. Instance lain mungkin men-deploy folder yang berbeda.
            </span>
          </p>
        )}

        <section aria-labelledby="migrations-title" className="rounded-lg border border-border bg-surface">
          <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
            <h2 id="migrations-title" className="text-sm font-semibold">
              File migrasi
            </h2>
            <span className="font-mono text-xs text-fg-muted" role="status" aria-label={`${visible.length} migrasi ditampilkan`}>
              {visible.length}
            </span>
            <div className="flex flex-wrap gap-1" role="group" aria-label="Saring status">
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
            <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setNewestFirst((v) => !v)} aria-pressed={newestFirst} title="Ubah urutan riwayat">
              <ArrowDownUp aria-hidden="true" />
              {newestFirst ? "Terbaru dulu" : "Terlama dulu"}
            </Button>
            <Button
              size="sm"
              variant={count("pending") ? "primary" : "outline"}
              disabled={!count("pending")}
              onClick={() => setPreview(items.filter((m) => m.status === "pending"))}
            >
              <Eye aria-hidden="true" />
              Pratinjau migrate up ({count("pending")})
            </Button>
            <div className="relative w-full sm:w-56">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
              <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari file atau collection…" className="pl-8" aria-label="Cari migrasi" />
            </div>
          </div>

          <div className="overflow-x-auto">
            <table className="w-full text-[13px]">
              <thead>
                <tr className="border-b border-border text-left text-xs text-fg-muted">
                  <th scope="col" className="px-4 py-2 font-medium">
                    File
                  </th>
                  <th scope="col" className="px-4 py-2 font-medium">
                    Status
                  </th>
                  <th scope="col" className="px-4 py-2 font-medium">
                    Collection
                  </th>
                  <th scope="col" className="px-4 py-2 font-medium">
                    Dijalankan
                  </th>
                  <th scope="col" className="px-4 py-2 font-medium">
                    Checksum
                  </th>
                </tr>
              </thead>
              <tbody>
                {visible.map((m) => (
                  <tr key={m.file} className={cn("border-b border-border last:border-b-0", m.status === "drift" && "bg-danger-soft/30")}>
                    <td className="max-w-md px-4 py-2.5">
                      <button
                        type="button"
                        onClick={() => setPreview([m])}
                        className="text-left font-mono text-[13px] break-all text-fg hover:text-primary hover:underline focus-visible:outline-2 focus-visible:outline-primary"
                      >
                        {m.file}
                      </button>
                      <p className="flex items-center gap-1.5 text-xs text-fg-muted">
                        {m.summary}
                        {m.destructive && (
                          <Badge tone="danger" title="Struktur bisa dikembalikan, data yang terhapus tidak">
                            destruktif
                          </Badge>
                        )}
                      </p>
                    </td>
                    <td className="px-4 py-2.5 whitespace-nowrap">
                      <MigrationStatusBadge status={m.status} />
                    </td>
                    <td className="px-4 py-2.5">
                      <div className="flex flex-wrap gap-1">
                        {m.collections.map((c) => (
                          <code key={c} className="rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-xs">
                            {c}
                          </code>
                        ))}
                      </div>
                    </td>
                    <td className="px-4 py-2.5 text-xs whitespace-nowrap text-fg-muted">
                      {m.appliedAt ? <time dateTime={m.appliedAt}>{fmt.format(new Date(m.appliedAt))}</time> : "—"}
                    </td>
                    <td className="px-4 py-2.5 text-xs whitespace-nowrap" title={m.checksum ?? undefined}>
                      {(() => {
                        const info = checksumInfo(m);
                        const ui = CHECKSUM_UI[info.verdict];
                        return (
                          <>
                            <span className={cn("flex items-center gap-1 font-medium", ui.tone)} data-checksum={info.verdict}>
                              <ui.icon className="size-3.5" aria-hidden="true" />
                              {info.label}
                            </span>
                            <span className="block font-mono text-fg-muted">{m.checksum ? m.checksum.slice(0, 12) : "—"}</span>
                            {info.verdict === "mismatch" && m.appliedChecksum && (
                              <span className="block font-mono text-danger" title={`tercatat: ${m.appliedChecksum}`}>
                                db: {m.appliedChecksum.slice(0, 12)}
                              </span>
                            )}
                            {info.verdict === "file-missing" && m.appliedChecksum && (
                              <span className="block font-mono text-accent" title={`tercatat: ${m.appliedChecksum}`}>
                                db: {m.appliedChecksum.slice(0, 12)}
                              </span>
                            )}
                          </>
                        );
                      })()}
                    </td>
                  </tr>
                ))}
                {visible.length === 0 && (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-xs text-fg-muted">
                      {items.length === 0 ? (
                        <>
                          Belum ada file migrasi di <span className="font-mono">{MIGRATIONS_DIR}</span>.{" "}
                          {env === "dev" ? "File pertama dibuat otomatis saat kamu membuat collection dari admin UI." : "Jalankan kancil migrate up setelah folder migrations/ ikut ter-deploy."}
                        </>
                      ) : (
                        <>
                          Tidak ada migrasi yang cocok.{" "}
                          <button
                            type="button"
                            className="font-medium text-primary underline underline-offset-2"
                            onClick={() => {
                              setFilter("all");
                              setQuery("");
                            }}
                          >
                            Hapus penyaring
                          </button>
                        </>
                      )}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      </div>
      )}
      <MigrationPreview migrations={preview} collections={collections} onClose={() => setPreview(null)} onRun={run} />
    </main>
  );
}
