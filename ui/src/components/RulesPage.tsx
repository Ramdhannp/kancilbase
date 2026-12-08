import { useMemo, useState } from "react";
import { AlertTriangle, ArrowRight, Globe, History, Lock, LogIn, Menu, Search, ShieldCheck, type LucideIcon } from "lucide-react";
import type { Collection, RuleLogEntry, RuleOperation } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { ruleAccess, type Access } from "@/lib/api";
import { lockStatus, publicAccess } from "@/lib/lock";
import { cn } from "@/lib/utils";
import { RuleHistory } from "@/components/RuleHistory";

const OPS: { id: RuleOperation; label: string; write: boolean }[] = [
  { id: "list", label: "list", write: false },
  { id: "view", label: "view", write: false },
  { id: "create", label: "create", write: true },
  { id: "update", label: "update", write: true },
  { id: "delete", label: "delete", write: true },
];

type Kind = Access["kind"];

const KIND: Record<Kind, { label: string; icon: LucideIcon; cell: string; chip: string }> = {
  locked: { label: "Hanya superuser", icon: Lock, cell: "bg-accent-soft text-accent", chip: "text-accent" },
  login: { label: "Harus login", icon: LogIn, cell: "bg-info-soft text-info", chip: "text-info" },
  conditional: { label: "Bersyarat", icon: ShieldCheck, cell: "bg-info-soft text-info", chip: "text-info" },
  public: { label: "Publik", icon: Globe, cell: "bg-primary-soft text-primary", chip: "text-primary" },
};

/** Tautan ke tab Rules milik collection (lihat parse di App). */
export const rulesHref = (collection: string) => `#/collections/${encodeURIComponent(collection)}/rules`;

/** Operasi tulis yang @public (tanpa pendaftaran akun di collection auth). */
const riskyOps = (c: Collection): RuleOperation[] => publicAccess(c).write;

export type RulesView = "summary" | "history";

/** `#/rules` → ringkasan, `#/rules/riwayat[/<collection>]` → riwayat perubahan. */
export function rulesViewFromHash(hash: string): { view: RulesView; collection?: string } {
  const m = /^#\/rules\/riwayat(?:\/([^/?]+))?/.exec(hash);
  if (!m) return { view: "summary" };
  try {
    return { view: "history", collection: m[1] ? decodeURIComponent(m[1]) : undefined };
  } catch {
    return { view: "history" };
  }
}

interface RulesPageProps {
  collections: Collection[];
  logs: RuleLogEntry[];
  view: RulesView;
  historyCollection?: string;
  onRestore: (entry: RuleLogEntry) => void;
  onOpenMenu: () => void;
}

export function RulesPage({ collections, logs, view, historyCollection, onRestore, onOpenMenu }: RulesPageProps) {
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState<Kind | "risky" | null>(null);
  const [showSystem, setShowSystem] = useState(false);

  const scope = collections.filter((c) => showSystem || !c.isSystem);
  const counts = useMemo(() => {
    const n: Record<Kind, number> = { locked: 0, login: 0, conditional: 0, public: 0 };
    for (const c of scope) for (const o of OPS) n[ruleAccess(c.rules[o.id]).kind]++;
    return n;
  }, [scope]);
  const risky = scope.filter((c) => riskyOps(c).length > 0);

  const rows = scope.filter((c) => {
    if (!c.name.toLowerCase().includes(query.trim().toLowerCase())) return false;
    if (kind === "risky") return riskyOps(c).length > 0;
    if (kind) return OPS.some((o) => ruleAccess(c.rules[o.id]).kind === kind);
    return true;
  });

  const byId = new Map(collections.map((c) => [c.id, c]));
  const recent = [...logs].sort((a, b) => b.at.localeCompare(a.at)).slice(0, 6);

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <ShieldCheck className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Aturan Akses</h1>
        <Badge tone="accent" className="ml-1">
          data tiruan
        </Badge>
      </header>
      <nav aria-label="Bagian Aturan Akses" className="flex gap-1 border-b border-border bg-surface px-4">
        {(
          [
            { id: "summary", label: "Ringkasan", href: "#/rules" },
            { id: "history", label: `Riwayat perubahan (${logs.length})`, href: "#/rules/riwayat" },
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

      <div className="min-h-0 flex-1 overflow-auto p-4">
        {view === "history" ? (
          <div className="mx-auto max-w-5xl">
            <RuleHistory key={historyCollection ?? "all"} collections={collections} logs={logs} initialCollection={historyCollection} onRestore={onRestore} />
          </div>
        ) : (
        <div className="mx-auto max-w-7xl space-y-4">
          <p className="max-w-3xl text-[13px] text-fg-muted">
            Setiap collection punya lima rule: <span className="font-mono">list</span>, <span className="font-mono">view</span>, <span className="font-mono">create</span>,{" "}
            <span className="font-mono">update</span>, <span className="font-mono">delete</span>. Rule kosong berarti hanya superuser (aman secara bawaan),{" "}
            <span className="font-mono">@public</span> berarti siapa pun.
          </p>

          {/* Ringkasan per jenis akses; klik untuk menyaring tabel */}
          <section aria-label="Ringkasan akses" className="grid grid-cols-2 gap-3 md:grid-cols-5">
            {(Object.keys(KIND) as Kind[]).map((k) => {
              const K = KIND[k];
              return (
                <button
                  key={k}
                  type="button"
                  aria-pressed={kind === k}
                  onClick={() => setKind(kind === k ? null : k)}
                  className={cn("rounded-lg border bg-surface p-3 text-left transition-colors hover:border-border-strong", kind === k ? "border-primary ring-2 ring-primary/20" : "border-border")}
                >
                  <p className={cn("flex items-center gap-1.5 text-xs font-medium", K.chip)}>
                    <K.icon className="size-3.5" aria-hidden="true" />
                    {K.label}
                  </p>
                  <p className="mt-1 font-mono text-2xl font-semibold">{counts[k]}</p>
                  <p className="text-[11px] text-fg-muted">operasi</p>
                </button>
              );
            })}
            <button
              type="button"
              aria-pressed={kind === "risky"}
              onClick={() => setKind(kind === "risky" ? null : "risky")}
              className={cn(
                "col-span-2 rounded-lg border p-3 text-left transition-colors md:col-span-1",
                risky.length ? "border-danger/30 bg-danger-soft" : "border-border bg-surface",
                kind === "risky" && "ring-2 ring-danger/30",
              )}
            >
              <p className={cn("flex items-center gap-1.5 text-xs font-medium", risky.length ? "text-danger" : "text-fg-muted")}>
                <AlertTriangle className="size-3.5" aria-hidden="true" />
                Tulis publik
              </p>
              <p className="mt-1 font-mono text-2xl font-semibold">{risky.length}</p>
              <p className="text-[11px] text-fg-muted">collection perlu dicek</p>
            </button>
          </section>

          <div className="grid gap-4 2xl:grid-cols-[1fr_18rem]">
            {/* Matriks collection × operasi */}
            <section aria-labelledby="matrix-heading" className="min-w-0 rounded-lg border border-border bg-surface">
              <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2.5">
                <h2 id="matrix-heading" className="text-sm font-semibold">
                  Rule per collection
                </h2>
                {kind && (
                  <button type="button" onClick={() => setKind(null)} className="text-xs text-primary hover:underline">
                    Hapus saringan
                  </button>
                )}
                <div className="relative ml-auto w-full sm:w-56">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                  <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Cari collection…" aria-label="Cari collection" className="pl-8" />
                </div>
                <label className="flex items-center gap-1.5 text-xs text-fg-muted">
                  <input type="checkbox" checked={showSystem} onChange={(e) => setShowSystem(e.target.checked)} className="size-3.5 accent-primary" />
                  Collection sistem
                </label>
              </div>
              <div className="overflow-x-auto">
                <table className="w-full min-w-[720px] text-[13px]">
                  <thead>
                    <tr className="border-b border-border text-left text-xs text-fg-muted">
                      <th scope="col" className="px-3 py-2 font-medium">
                        Collection
                      </th>
                      {OPS.map((o) => (
                        <th key={o.id} scope="col" className="px-2 py-2 font-mono font-medium">
                          {o.label}
                        </th>
                      ))}
                      <th scope="col" className="px-3 py-2">
                        <span className="sr-only">Aksi</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((c) => {
                      const lock = lockStatus(c.rules);
                      const risk = riskyOps(c);
                      return (
                        <tr key={c.id} className="border-b border-border last:border-0">
                          <th scope="row" className="px-3 py-2 text-left font-normal">
                            <span className="font-mono font-medium">{c.name}</span>
                            <span className="ml-2 text-[11px] text-fg-muted">{lock.label}</span>
                            {risk.length > 0 && (
                              <span className="mt-0.5 flex items-center gap-1 text-[11px] text-danger">
                                <AlertTriangle className="size-3" aria-hidden="true" />
                                {risk.join(", ")} publik
                              </span>
                            )}
                          </th>
                          {OPS.map((o) => {
                            const rule = c.rules[o.id];
                            const a = ruleAccess(rule);
                            const K = KIND[a.kind];
                            const dim = kind && kind !== "risky" && kind !== a.kind;
                            return (
                              <td key={o.id} className="px-2 py-2 align-top">
                                <span
                                  className={cn("inline-flex max-w-36 items-center gap-1 rounded-md px-1.5 py-0.5 text-xs", K.cell, dim && "opacity-35")}
                                  title={rule ?? "Rule kosong — hanya superuser"}
                                >
                                  <K.icon className="size-3 shrink-0" aria-hidden="true" />
                                  <span className="truncate">{a.kind === "conditional" ? <span className="font-mono">{rule}</span> : K.label}</span>
                                </span>
                              </td>
                            );
                          })}
                          <td className="px-3 py-2 text-right">
                            <a href={rulesHref(c.name)} className="inline-flex items-center gap-1 text-xs font-medium whitespace-nowrap text-primary hover:underline">
                              Ubah rule
                              <ArrowRight className="size-3" aria-hidden="true" />
                            </a>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
                {rows.length === 0 && (
                  <p className="px-3 py-10 text-center text-xs text-fg-muted">
                    Tidak ada collection yang cocok.{" "}
                    <button
                      type="button"
                      onClick={() => {
                        setQuery("");
                        setKind(null);
                      }}
                      className="text-primary hover:underline"
                    >
                      Tampilkan semua
                    </button>
                  </p>
                )}
              </div>
            </section>

            {/* Perubahan rule terbaru (_logs) */}
            <section aria-labelledby="rule-log-heading" className="self-start rounded-lg border border-border bg-surface">
              <h2 id="rule-log-heading" className="flex items-center gap-1.5 border-b border-border px-3 py-2.5 text-sm font-semibold">
                <History className="size-4 text-fg-muted" aria-hidden="true" />
                Perubahan terbaru
                <a href="#/rules/riwayat" className="ml-auto text-xs font-medium text-primary hover:underline">
                  Semua
                </a>
              </h2>
              {recent.length === 0 ? (
                <p className="px-3 py-6 text-center text-xs text-fg-muted">Belum ada perubahan rule.</p>
              ) : (
                <ul className="divide-y divide-border">
                  {recent.map((l) => {
                    const c = byId.get(l.collectionId);
                    return (
                      <li key={l.id} className="space-y-0.5 px-3 py-2 text-xs">
                        <p>
                          <span className="font-mono font-medium">{c?.name ?? "(dihapus)"}</span>
                          <span className="text-fg-muted"> · </span>
                          <span className="font-mono">{l.op}</span>
                        </p>
                        <p className="truncate font-mono text-[11px] text-fg-muted" title={`${l.before ?? "kosong"} → ${l.after ?? "kosong"}`}>
                          {l.before ?? "kosong"} → <span className="text-fg">{l.after ?? "kosong"}</span>
                        </p>
                        <p className="text-[11px] text-fg-muted">
                          {l.actor} · {new Date(l.at).toLocaleString("id-ID", { dateStyle: "medium", timeStyle: "short" })}
                        </p>
                      </li>
                    );
                  })}
                </ul>
              )}
            </section>
          </div>
        </div>
        )}
      </div>
    </main>
  );
}
