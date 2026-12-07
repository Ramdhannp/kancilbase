import { useState } from "react";
import { AlertTriangle, CheckCircle2, Eye, FileStack, Menu, Search } from "lucide-react";
import type { Collection } from "@/data/types";
import { MigrationPreview } from "@/components/MigrationPreview";
import { MigrationStatusBadge } from "@/components/MigrationStatus";
import { SchemaModeSettings } from "@/components/SchemaModeSettings";
import { SnapshotPanel } from "@/components/SnapshotPanel";
import type { SchemaSettings } from "@/lib/schemaMode";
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
  collections: Collection[];
  settings: SchemaSettings;
  onSettingsChange: (s: SchemaSettings) => void;
  view: "files" | "settings" | "snapshot";
  items: Migration[];
  onItemsChange: (items: Migration[]) => void;
  baseline: Collection[];
  onBaselineChange: (c: Collection[]) => void;
  onOpenMenu: () => void;
}

export function MigrationsPage({ collections, settings, onSettingsChange, view, items, onItemsChange, baseline, onBaselineChange, onOpenMenu }: MigrationsPageProps) {
  const env = settings.env;
  const [preview, setPreview] = useState<Migration[] | null>(null);
  const [done, setDone] = useState<string | null>(null);

  function run(files: string[], opts: { force: boolean }) {
    const at = new Date().toISOString();
    onItemsChange(items.map((m) => (files.includes(m.file) ? { ...m, status: "applied", appliedAt: at, appliedChecksum: m.checksum } : m)));
    setPreview(null);
    setDone(`${files.length} migrasi dijalankan${opts.force ? " (--force)" : ""}.`);
  }
  const [filter, setFilter] = useState<MigrationStatus | "all">("all");
  const [query, setQuery] = useState("");

  const count = (s: MigrationStatus) => items.filter((m) => m.status === s).length;
  const q = query.trim().toLowerCase();
  const visible = items
    .filter((m) => filter === "all" || m.status === filter)
    .filter((m) => !q || m.file.toLowerCase().includes(q) || m.summary.toLowerCase().includes(q) || m.collections.some((c) => c.includes(q)));
  const problems = count("drift") + count("missing");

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
                { file, status: "applied", checksum, appliedChecksum: checksum, appliedAt: at, summary: "Snapshot metadata", collections: touched, destructive: false, sql },
              ]);
              onBaselineChange(collections);
            }}
          />
        </div>
      ) : view === "settings" ? (
        <div className="min-h-0 flex-1 overflow-auto p-4">
          <SchemaModeSettings settings={settings} onChange={onSettingsChange} />
        </div>
      ) : (
      <div className="min-h-0 flex-1 space-y-4 overflow-auto p-4">
        <p className="max-w-3xl text-[13px] text-fg-muted">
          {env === "dev"
            ? "Setiap perubahan skema dari admin UI ditulis sebagai file migrasi (DDL + diff metadata _collections). Commit foldernya, lalu jalankan kancil migrate up saat deploy."
            : "Perubahan skema dari UI dimatikan di production. Jalankan migrasi lewat CLI; advisory lock memastikan hanya satu instance yang menjalankannya."}
        </p>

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
            <span className="font-mono text-xs text-fg-muted">{visible.length}</span>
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
            <Button
              size="sm"
              variant={count("pending") ? "primary" : "outline"}
              className="ml-auto"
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
                    <td className="px-4 py-2.5 font-mono text-xs whitespace-nowrap text-fg-muted" title={m.checksum ?? undefined}>
                      {m.checksum ? m.checksum.slice(0, 12) : "—"}
                      {m.status === "drift" && m.appliedChecksum && (
                        <span className="block text-danger" title={`tercatat: ${m.appliedChecksum}`}>
                          db: {m.appliedChecksum.slice(0, 12)}
                        </span>
                      )}
                    </td>
                  </tr>
                ))}
                {visible.length === 0 && (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-xs text-fg-muted">
                      Tidak ada migrasi yang cocok.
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
