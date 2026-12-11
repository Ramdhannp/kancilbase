import { useState } from "react";
import { ChevronDown, History, Undo2 } from "lucide-react";
import type { RuleLogEntry, RuleOperation } from "@/data/types";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

const fmt = new Intl.DateTimeFormat("id-ID", { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" });

function RuleText({ rule, tone }: { rule: string | null; tone: "old" | "new" }) {
  return (
    <code
      className={cn(
        "block rounded-sm px-2 py-1 font-mono text-xs break-all",
        tone === "old" ? "bg-danger-soft/70 text-danger line-through decoration-danger/40" : "bg-primary-soft/70 text-primary",
      )}
    >
      {rule ?? "kosong — hanya superuser"}
    </code>
  );
}

const INITIAL = 5;

interface RuleLogProps {
  entries: RuleLogEntry[];
  onRestore: (op: RuleOperation, rule: string | null) => void;
  /** Tautan ke halaman riwayat lengkap (Aturan Akses → Riwayat). */
  historyHref?: string;
}

/** Riwayat perubahan rule collection ini (dari `_logs`), terbaru dulu. */
export function RuleLog({ entries, onRestore, historyHref }: RuleLogProps) {
  const [opFilter, setOpFilter] = useState<RuleOperation | "all">("all");
  const [showAll, setShowAll] = useState(false);
  const filtered = entries.filter((e) => opFilter === "all" || e.op === opFilter);
  const shown = showAll ? filtered : filtered.slice(0, INITIAL);

  return (
    <section aria-labelledby="rule-log-title" className="rounded-lg border border-border bg-surface">
      <header className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3">
        <History className="size-4 text-fg-muted" aria-hidden="true" />
        <h3 id="rule-log-title" className="text-sm font-semibold">
          Riwayat perubahan
        </h3>
        <span className="text-xs text-fg-muted">
          tercatat di <span className="font-mono">_logs</span>
        </span>
        {historyHref && (
          <a href={historyHref} className="text-xs font-medium text-primary hover:underline">
            Lihat semua
          </a>
        )}
        <label htmlFor="rule-log-op" className="sr-only">
          Saring operasi
        </label>
        <select
          id="rule-log-op"
          value={opFilter}
          onChange={(e) => setOpFilter(e.target.value as RuleOperation | "all")}
          className="ml-auto h-7 rounded-md border border-border bg-surface px-2 font-mono text-xs"
        >
          <option value="all">semua operasi</option>
          {(["list", "view", "create", "update", "delete"] as const).map((o) => (
            <option key={o}>{o}</option>
          ))}
        </select>
      </header>

      {filtered.length === 0 ? (
        <p className="px-4 py-6 text-center text-xs text-fg-muted">Belum ada perubahan rule{opFilter !== "all" && ` untuk ${opFilter}`}.</p>
      ) : (
        <ol className="divide-y divide-border">
          {shown.map((e) => (
            <li key={e.id} className="grid gap-2 px-4 py-3 sm:grid-cols-[9rem_1fr_auto]">
              <div className="text-xs">
                <p className="font-mono font-semibold">{e.op}</p>
                <p className="text-fg-muted">
                  <time dateTime={e.at}>{fmt.format(new Date(e.at))}</time>
                </p>
                <p className="truncate text-fg-muted" title={e.actor}>
                  {e.actor}
                </p>
                {e.reason && (
                  <p className="text-fg-muted" title="Alasan perubahan">
                    “{e.reason}”
                  </p>
                )}
              </div>
              <div className="min-w-0 space-y-1">
                <RuleText rule={e.before} tone="old" />
                <RuleText rule={e.after} tone="new" />
              </div>
              <div className="sm:self-center">
                <Button size="sm" variant="ghost" onClick={() => onRestore(e.op, e.before)} title="Isi draf dengan rule sebelum perubahan ini">
                  <Undo2 aria-hidden="true" />
                  Kembalikan
                </Button>
              </div>
            </li>
          ))}
        </ol>
      )}

      {filtered.length > INITIAL && (
        <button
          type="button"
          onClick={() => setShowAll((v) => !v)}
          className="flex w-full items-center justify-center gap-1 border-t border-border py-2 text-xs text-fg-muted hover:bg-surface-muted hover:text-fg"
          aria-expanded={showAll}
        >
          <ChevronDown className={cn("size-3.5 transition-transform", showAll && "rotate-180")} aria-hidden="true" />
          {showAll ? "Tampilkan lebih sedikit" : `Tampilkan ${filtered.length - INITIAL} lagi`}
        </button>
      )}
    </section>
  );
}
