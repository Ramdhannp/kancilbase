import { useEffect, useState } from "react";
import { AlertTriangle, Download, Loader2, RefreshCw, Search, ServerCrash, Settings2, ShieldCheck, FileStack, type LucideIcon } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { auditLoaded, auditToCsv, fetchAuditStatus, KIND_LABEL, type AuditEvent, type AuditKind, type AuditLoad } from "@/lib/auditLog";
import { cn } from "@/lib/utils";

const ICON: Record<AuditKind, LucideIcon> = { rule: ShieldCheck, migration: FileStack, settings: Settings2 };
const fmt = new Intl.DateTimeFormat("id-ID", { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" });

export function AuditLogPanel({ events }: { events: AuditEvent[] }) {
  const [load, setLoad] = useState<"loading" | AuditLoad>(() => (auditLoaded() ? { ok: true } : "loading"));
  const [attempt, setAttempt] = useState(0);
  const [kind, setKind] = useState<AuditKind | "all">("all");
  const [query, setQuery] = useState("");

  useEffect(() => {
    if (auditLoaded() && attempt === 0) return;
    let alive = true;
    setLoad("loading");
    fetchAuditStatus()
      .catch((): AuditLoad => ({ ok: false, message: "Server tidak terjangkau.", detail: "Log audit tidak bisa dimuat. Periksa koneksimu, lalu coba lagi." }))
      .then((r) => alive && setLoad(r));
    return () => {
      alive = false;
    };
  }, [attempt]);

  if (load === "loading") {
    return (
      <div role="status" aria-busy="true" aria-label="Memuat log audit" className="max-w-4xl space-y-2">
        {[0, 1, 2, 3, 4].map((i) => (
          <div key={i} className="h-14 animate-pulse rounded-lg border border-border bg-surface" />
        ))}
        <p className="flex items-center justify-center gap-2 pt-2 text-xs text-fg-muted">
          <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
          Memuat log audit…
        </p>
      </div>
    );
  }
  if (!load.ok) {
    return (
      <div role="alert" className="mx-auto mt-8 max-w-md space-y-3 rounded-lg border border-danger/30 bg-danger-soft p-5 text-center">
        <ServerCrash className="mx-auto size-6 text-danger" aria-hidden="true" />
        <p className="text-sm font-semibold text-danger">{load.message}</p>
        <p className="text-xs text-danger">{load.detail}</p>
        <Button variant="outline" onClick={() => setAttempt((n) => n + 1)}>
          <RefreshCw aria-hidden="true" />
          Coba lagi
        </Button>
      </div>
    );
  }

  const q = query.trim().toLowerCase();
  const visible = events.filter((e) => (kind === "all" || e.kind === kind) && (!q || `${e.title} ${e.detail} ${e.actor}`.toLowerCase().includes(q)));
  const count = (k: AuditKind) => events.filter((e) => e.kind === k).length;

  function download() {
    const url = URL.createObjectURL(new Blob([auditToCsv(visible)], { type: "text/csv" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = "kancil-audit.csv";
    a.click();
    URL.revokeObjectURL(url);
  }

  return (
    <div className="max-w-4xl space-y-4">
      <p className="text-xs text-fg-muted">
        Siapa mengubah apa, lewat mana: perubahan rule (<span className="font-mono">_logs</span>), migrasi yang dijalankan (<span className="font-mono">_migrations</span>), dan pengaturan skema (
        <span className="font-mono">_settings</span>). Terbaru di atas, waktu UTC.
      </p>
      <section aria-labelledby="audit-title" className="rounded-lg border border-border bg-surface">
        <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
          <h2 id="audit-title" className="text-sm font-semibold">
            Log audit
          </h2>
          <span className="font-mono text-xs text-fg-muted" role="status" aria-label={`${visible.length} kejadian ditampilkan`}>
            {visible.length}
          </span>
          <div className="flex flex-wrap gap-1" role="group" aria-label="Saring jenis">
            {([["all", "Semua"], ["rule", `Rule ${count("rule")}`], ["migration", `Migrasi ${count("migration")}`], ["settings", `Pengaturan ${count("settings")}`]] as const).map(([id, label]) => (
              <button
                key={id}
                type="button"
                aria-pressed={kind === id}
                onClick={() => setKind(id)}
                className={cn("rounded-md px-2 py-1 text-xs", kind === id ? "bg-sidebar text-white" : "text-fg-muted hover:bg-surface-muted hover:text-fg")}
              >
                {label}
              </button>
            ))}
          </div>
          <Button size="sm" className="ml-auto" onClick={download} disabled={visible.length === 0}>
            <Download aria-hidden="true" />
            Unduh CSV
          </Button>
          <div className="relative w-full sm:w-56">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari kejadian atau pelaku…" className="pl-8" aria-label="Cari log audit" />
          </div>
        </div>

        {visible.length === 0 ? (
          <p className="px-4 py-8 text-center text-xs text-fg-muted">
            {events.length === 0 ? (
              "Belum ada kejadian yang tercatat."
            ) : (
              <>
                Tidak ada kejadian yang cocok.{" "}
                <button
                  type="button"
                  className="font-medium text-primary underline underline-offset-2"
                  onClick={() => {
                    setKind("all");
                    setQuery("");
                  }}
                >
                  Hapus penyaring
                </button>
              </>
            )}
          </p>
        ) : (
          <ol className="divide-y divide-border">
            {visible.map((e) => {
              const Icon = ICON[e.kind];
              return (
                <li key={e.id} className="flex gap-3 px-4 py-3" data-kind={e.kind}>
                  <Icon className="mt-0.5 size-4 shrink-0 text-fg-muted" aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <p className="flex flex-wrap items-center gap-2 text-[13px] font-medium">
                      <span className="break-all">{e.title}</span>
                      <Badge tone={e.kind === "settings" ? "accent" : "neutral"}>{KIND_LABEL[e.kind]}</Badge>
                    </p>
                    <p className="text-xs break-words text-fg-muted">{e.detail}</p>
                    {e.kind === "rule" && (
                      <p className="mt-1 space-y-0.5 font-mono text-xs break-all">
                        <span className="block text-danger line-through decoration-danger/40">{e.before ?? "kosong"}</span>
                        <span className="block text-primary">{e.after ?? "kosong"}</span>
                      </p>
                    )}
                    <p className="mt-1 text-xs text-fg-muted">
                      oleh <span className="font-mono text-fg">{e.actor}</span> · lewat {e.source} · <time dateTime={e.at}>{fmt.format(new Date(e.at))} UTC</time>
                    </p>
                  </div>
                </li>
              );
            })}
          </ol>
        )}
      </section>
      {events.some((e) => e.kind === "settings") && (
        <p className="flex gap-2 text-xs text-accent">
          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          Perubahan skema dari UI di production sedang dibuka; matikan lagi setelah selesai.
        </p>
      )}
    </div>
  );
}
