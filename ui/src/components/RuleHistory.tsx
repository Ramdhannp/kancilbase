import { useMemo, useState } from "react";
import { AlertTriangle, ArrowRight, Download, History, RotateCcw, Search, X } from "lucide-react";
import type { Collection, RuleLogEntry, RuleOperation } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { ruleAccess, type Access } from "@/lib/api";
import { cn } from "@/lib/utils";

const OPS: RuleOperation[] = ["list", "view", "create", "update", "delete"];
const PERIODS = [
  { id: "all", label: "Semua", days: 0 },
  { id: "7", label: "7 hari", days: 7 },
  { id: "30", label: "30 hari", days: 30 },
  { id: "90", label: "90 hari", days: 90 },
] as const;

const KIND_LABEL: Record<Access["kind"], string> = { locked: "Terkunci", login: "Harus login", conditional: "Bersyarat", public: "Publik" };
const KIND_TONE: Record<Access["kind"], string> = {
  locked: "bg-accent-soft text-accent",
  login: "bg-info-soft text-info",
  conditional: "bg-info-soft text-info",
  public: "bg-primary-soft text-primary",
};
/** Urutan keterbukaan untuk menilai arah perubahan. */
const OPENNESS: Record<Access["kind"], number> = { locked: 0, conditional: 1, login: 2, public: 3 };

/**
 * Perubahan yang perlu perhatian: operasi tulis menjadi @public. `create` publik di collection
 * auth adalah pendaftaran akun (sama dengan publicAccess di lib/lock), jadi tidak ditandai.
 */
function isRisky(e: RuleLogEntry, c: Collection | undefined): boolean {
  if (c?.type === "auth" && e.op === "create") return false;
  return (e.op === "create" || e.op === "update" || e.op === "delete") && ruleAccess(e.after).kind === "public" && ruleAccess(e.before).kind !== "public";
}

function direction(e: RuleLogEntry): "lebih terbuka" | "lebih ketat" | "diubah" {
  const a = OPENNESS[ruleAccess(e.before).kind];
  const b = OPENNESS[ruleAccess(e.after).kind];
  return b > a ? "lebih terbuka" : b < a ? "lebih ketat" : "diubah";
}

const csvCell = (v: string) => `"${v.replace(/"/g, '""')}"`;

interface RuleHistoryProps {
  collections: Collection[];
  logs: RuleLogEntry[];
  /** Nama collection dari tautan `#/rules/riwayat/<nama>`. */
  initialCollection?: string;
  /** Kembalikan rule satu operasi ke nilai `before` sebuah entri (dicatat sebagai perubahan baru). */
  onRestore: (entry: RuleLogEntry) => void;
}

export function RuleHistory({ collections, logs, initialCollection, onRestore }: RuleHistoryProps) {
  const byId = useMemo(() => new Map(collections.map((c) => [c.id, c])), [collections]);
  const [colId, setColId] = useState(() => collections.find((c) => c.name === initialCollection)?.id ?? "all");
  const [ops, setOps] = useState<RuleOperation[]>([]);
  const [actor, setActor] = useState("all");
  const [period, setPeriod] = useState<(typeof PERIODS)[number]["id"]>("all");
  const [q, setQ] = useState("");
  const [onlyRisky, setOnlyRisky] = useState(false);
  const [restoring, setRestoring] = useState<RuleLogEntry | null>(null);

  const actors = [...new Set(logs.map((l) => l.actor))].sort();
  const days = PERIODS.find((p) => p.id === period)!.days;
  const since = days ? Date.now() - days * 864e5 : 0;
  const needle = q.trim().toLowerCase();

  const filtered = [...logs]
    .sort((a, b) => b.at.localeCompare(a.at))
    .filter(
      (l) =>
        (colId === "all" || l.collectionId === colId) &&
        (ops.length === 0 || ops.includes(l.op)) &&
        (actor === "all" || l.actor === actor) &&
        (!since || new Date(l.at).getTime() >= since) &&
        (!onlyRisky || isRisky(l, byId.get(l.collectionId))) &&
        (!needle || `${l.before ?? ""} ${l.after ?? ""} ${byId.get(l.collectionId)?.name ?? ""}`.toLowerCase().includes(needle)),
    );
  const active = colId !== "all" || ops.length > 0 || actor !== "all" || period !== "all" || needle !== "" || onlyRisky;

  // Kelompokkan per hari (zona waktu browser).
  const groups: { day: string; items: RuleLogEntry[] }[] = [];
  for (const l of filtered) {
    const day = new Date(l.at).toLocaleDateString("id-ID", { weekday: "long", day: "numeric", month: "long", year: "numeric" });
    const g = groups[groups.length - 1];
    if (g?.day === day) g.items.push(l);
    else groups.push({ day, items: [l] });
  }

  function reset() {
    setColId("all");
    setOps([]);
    setActor("all");
    setPeriod("all");
    setQ("");
    setOnlyRisky(false);
  }

  function downloadCsv() {
    const rows = [["waktu", "collection", "operasi", "sebelum", "sesudah", "oleh"]].concat(
      filtered.map((l) => [l.at, byId.get(l.collectionId)?.name ?? l.collectionId, l.op, l.before ?? "", l.after ?? "", l.actor]),
    );
    const blob = new Blob([rows.map((r) => r.map(csvCell).join(",")).join("\n")], { type: "text/csv" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = "riwayat-rule.csv";
    a.click();
    URL.revokeObjectURL(a.href);
  }

  const restoreTarget = restoring ? byId.get(restoring.collectionId) : undefined;
  const restoreIsNoop = restoring && restoreTarget ? (restoreTarget.rules[restoring.op] ?? null) === (restoring.before ?? null) : false;
  const selectClass = "h-8 rounded-md border border-border bg-surface px-2 text-[13px]";

  return (
    <div className="space-y-4">
      {/* Saringan */}
      <section aria-label="Saring riwayat" className="space-y-3 rounded-lg border border-border bg-surface p-3">
        <div className="flex flex-wrap items-end gap-3">
          <label className="space-y-1 text-xs text-fg-muted">
            <span className="block">Collection</span>
            <select value={colId} onChange={(e) => setColId(e.target.value)} className={cn(selectClass, "font-mono")}>
              <option value="all">semua</option>
              {collections.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </label>
          <label className="space-y-1 text-xs text-fg-muted">
            <span className="block">Oleh</span>
            <select value={actor} onChange={(e) => setActor(e.target.value)} className={selectClass}>
              <option value="all">semua</option>
              {actors.map((a) => (
                <option key={a}>{a}</option>
              ))}
            </select>
          </label>
          <div className="space-y-1 text-xs text-fg-muted">
            <span className="block" id="period-label">
              Periode
            </span>
            <div className="inline-flex rounded-md border border-border p-0.5" role="group" aria-labelledby="period-label">
              {PERIODS.map((p) => (
                <button
                  key={p.id}
                  type="button"
                  aria-pressed={period === p.id}
                  onClick={() => setPeriod(p.id)}
                  className={cn("rounded-sm px-2 py-1", period === p.id ? "bg-sidebar text-white" : "hover:text-fg")}
                >
                  {p.label}
                </button>
              ))}
            </div>
          </div>
          <div className="relative min-w-48 flex-1">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Cari isi rule…" aria-label="Cari isi rule" className="pl-8 font-mono" />
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-fg-muted" id="ops-label">
            Operasi
          </span>
          <div className="flex flex-wrap gap-1" role="group" aria-labelledby="ops-label">
            {OPS.map((op) => {
              const on = ops.includes(op);
              return (
                <button
                  key={op}
                  type="button"
                  aria-pressed={on}
                  onClick={() => setOps(on ? ops.filter((o) => o !== op) : [...ops, op])}
                  className={cn("rounded-full border px-2.5 py-0.5 font-mono text-xs", on ? "border-primary bg-primary-soft text-primary" : "border-border text-fg-muted hover:text-fg")}
                >
                  {op}
                </button>
              );
            })}
          </div>
          <label className="ml-2 flex items-center gap-1.5 text-xs text-fg-muted">
            <input type="checkbox" checked={onlyRisky} onChange={(e) => setOnlyRisky(e.target.checked)} className="size-3.5 accent-primary" />
            Hanya yang membuka tulis publik
          </label>
          <div className="ml-auto flex items-center gap-2">
            <span className="text-xs text-fg-muted" aria-live="polite">
              <span className="font-mono text-fg">{filtered.length}</span> dari {logs.length} perubahan
            </span>
            {active && (
              <Button variant="ghost" onClick={reset}>
                <X aria-hidden="true" />
                Reset
              </Button>
            )}
            <Button onClick={downloadCsv} disabled={filtered.length === 0}>
              <Download aria-hidden="true" />
              CSV
            </Button>
          </div>
        </div>
      </section>

      {/* Linimasa */}
      {groups.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border-strong px-4 py-12 text-center">
          <History className="mx-auto size-6 text-fg-muted" aria-hidden="true" />
          <p className="mt-2 text-sm font-medium">{logs.length === 0 ? "Belum ada perubahan rule" : "Tidak ada perubahan yang cocok"}</p>
          <p className="text-xs text-fg-muted">
            {logs.length === 0 ? "Setiap rule yang disimpan dari tab Rules dicatat di sini (_logs)." : "Longgarkan saringan di atas untuk melihat lebih banyak."}
          </p>
          {active && (
            <Button className="mt-3" onClick={reset}>
              Reset saringan
            </Button>
          )}
        </div>
      ) : (
        <ol className="space-y-4">
          {groups.map((g) => (
            <li key={g.day}>
              <h3 className="mb-1.5 text-xs font-semibold text-fg-muted">{g.day}</h3>
              <ul className="divide-y divide-border rounded-lg border border-border bg-surface">
                {g.items.map((l) => {
                  const c = byId.get(l.collectionId);
                  const from = ruleAccess(l.before).kind;
                  const to = ruleAccess(l.after).kind;
                  const risky = isRisky(l, c);
                  const dir = direction(l);
                  return (
                    <li key={l.id} className={cn("grid gap-2 px-3 py-2.5 text-xs sm:grid-cols-[9rem_1fr_auto]", risky && "shadow-[inset_3px_0_0_var(--color-danger)]")}>
                      <div>
                        <p>
                          <span className="font-mono font-medium text-fg">{c?.name ?? "(dihapus)"}</span>
                          <span className="text-fg-muted"> · </span>
                          <span className="font-mono">{l.op}</span>
                        </p>
                        <p className="text-[11px] text-fg-muted">
                          <time dateTime={l.at}>{new Date(l.at).toLocaleTimeString("id-ID", { hour: "2-digit", minute: "2-digit" })}</time> · {l.actor}
                        </p>
                        {l.reason && (
                          <p className="text-[11px] text-fg-muted" title="Alasan perubahan">
                            “{l.reason}”
                          </p>
                        )}
                      </div>
                      <div className="min-w-0 space-y-1">
                        <p className="flex flex-wrap items-center gap-1.5">
                          <span className={cn("rounded-sm px-1.5 py-0.5 text-[11px]", KIND_TONE[from])}>{KIND_LABEL[from]}</span>
                          <ArrowRight className="size-3 text-fg-muted" aria-label="menjadi" />
                          <span className={cn("rounded-sm px-1.5 py-0.5 text-[11px]", KIND_TONE[to])}>{KIND_LABEL[to]}</span>
                          <span className={cn("text-[11px]", dir === "lebih terbuka" ? "text-accent" : dir === "lebih ketat" ? "text-primary" : "text-fg-muted")}>{dir}</span>
                          {risky && (
                            <span className="inline-flex items-center gap-1 text-[11px] font-medium text-danger">
                              <AlertTriangle className="size-3" aria-hidden="true" />
                              tulis publik
                            </span>
                          )}
                        </p>
                        <p className="font-mono break-all">
                          <del className="text-danger decoration-danger/50">{l.before ?? "kosong"}</del>
                          <span className="text-fg-muted"> → </span>
                          <ins className="text-primary no-underline">{l.after ?? "kosong"}</ins>
                        </p>
                      </div>
                      <div className="flex items-start gap-1 sm:justify-end">
                        {c && (
                          <>
                            <Button size="sm" variant="ghost" onClick={() => setRestoring(l)} title="Kembalikan rule ke nilai sebelum perubahan ini">
                              <RotateCcw aria-hidden="true" />
                              Pulihkan
                            </Button>
                            <a href={`#/collections/${encodeURIComponent(c.name)}/rules`} className="inline-flex h-8 items-center px-2 text-xs font-medium whitespace-nowrap text-primary hover:underline">
                              Editor
                            </a>
                          </>
                        )}
                      </div>
                    </li>
                  );
                })}
              </ul>
            </li>
          ))}
        </ol>
      )}

      <Dialog open={restoring !== null} onClose={() => setRestoring(null)} labelledBy="restore-rule-title" className="max-w-lg">
        {restoring && restoreTarget && (
          <>
            <DialogHeader
              id="restore-rule-title"
              title={`Pulihkan rule ${restoring.op}?`}
              description={
                <>
                  Rule <span className="font-mono">{restoring.op}</span> di <span className="font-mono">{restoreTarget.name}</span> dikembalikan ke nilai sebelum perubahan
                  ini dan langsung berlaku.
                </>
              }
              onClose={() => setRestoring(null)}
            />
            <DialogBody>
              <p className="text-xs font-semibold">Sekarang</p>
              <code className="mt-1 block rounded-sm bg-danger-soft px-2 py-1 font-mono text-xs break-all text-danger">{restoreTarget.rules[restoring.op] ?? "kosong — hanya superuser"}</code>
              <p className="mt-3 text-xs font-semibold">Menjadi</p>
              <code className="mt-1 block rounded-sm bg-primary-soft px-2 py-1 font-mono text-xs break-all text-primary">{restoring.before ?? "kosong — hanya superuser"}</code>
              {restoreIsNoop && <p className="mt-3 text-xs text-fg-muted">Rule sekarang sudah sama dengan nilai ini; tidak ada yang berubah.</p>}
              <p className="mt-3 text-xs text-fg-muted">Pemulihan dicatat sebagai perubahan baru di riwayat.</p>
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setRestoring(null)}>Batal</Button>
              <Button
                variant="primary"
                disabled={restoreIsNoop}
                onClick={() => {
                  onRestore(restoring);
                  setRestoring(null);
                }}
              >
                <RotateCcw aria-hidden="true" />
                Pulihkan
              </Button>
            </DialogFooter>
          </>
        )}
      </Dialog>
    </div>
  );
}
