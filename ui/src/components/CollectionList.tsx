import { useMemo, useState } from "react";
import { Lock, LockOpen, Plus, Search } from "lucide-react";
import type { Collection } from "@/data/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { CollectionTypeIcon } from "@/components/CollectionTypeIcon";
import { lockStatus } from "@/lib/lock";
import { PublicIcon } from "@/components/PublicMarker";
import { cn } from "@/lib/utils";

interface CollectionListProps {
  collections: Collection[];
  selectedId: string;
  onSelect: (id: string) => void;
  onCreate: () => void;
  /** Alasan tombol buat collection dimatikan, bila ada. */
  createDisabledReason?: string;
}

export function CollectionList({ collections, selectedId, onSelect, onCreate, createDisabledReason }: CollectionListProps) {
  const [query, setQuery] = useState("");
  const [showSystem, setShowSystem] = useState(false);

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return collections.filter((c) => (showSystem || !c.isSystem) && c.name.toLowerCase().includes(q));
  }, [collections, query, showSystem]);

  return (
    <section className="flex h-full flex-col border-r border-border bg-surface" aria-label="Daftar collection">
      <div className="space-y-3 border-b border-border p-3">
        <div className="flex items-center justify-between">
          <h2 className="text-xs font-semibold tracking-wide text-fg-muted uppercase">Collections</h2>
          <span className="font-mono text-xs text-fg-muted">{visible.length}</span>
        </div>
        <div className="relative">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Cari collection…"
            aria-label="Cari collection"
            className="pl-8"
          />
        </div>
        <Button variant="primary" className="w-full" onClick={onCreate} disabled={!!createDisabledReason} title={createDisabledReason}>
          <Plus aria-hidden="true" />
          Collection baru
        </Button>
      </div>

      <ul className="flex-1 overflow-y-auto p-2">
        {visible.map((c) => {
          const active = c.id === selectedId;
          return (
            <li key={c.id}>
              <button
                type="button"
                onClick={() => onSelect(c.id)}
                aria-current={active ? "true" : undefined}
                className={cn(
                  "flex w-full items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-[13px] transition-colors",
                  active ? "bg-primary-soft font-medium text-primary" : "text-fg hover:bg-surface-muted",
                )}
              >
                <CollectionTypeIcon collection={c} className={active ? "text-primary" : "text-fg-muted"} />
                <span className="min-w-0 flex-1 truncate font-mono">{c.name}</span>
                <PublicIcon collection={c} />
                <LockIcon collection={c} />
                <span className={cn("w-6 text-right font-mono text-xs", active ? "text-primary" : "text-fg-muted")}>{c.recordCount ?? c.records.length}</span>
              </button>
            </li>
          );
        })}
        {visible.length === 0 && (
          <li className="px-3 py-8 text-center text-xs text-fg-muted">Tidak ada collection yang cocok dengan “{query}”.</li>
        )}
      </ul>

      <label className="flex cursor-pointer items-center gap-2 border-t border-border px-4 py-3 text-xs text-fg-muted">
        <input
          type="checkbox"
          checked={showSystem}
          onChange={(e) => setShowSystem(e.target.checked)}
          className="size-3.5 accent-primary"
        />
        Tampilkan collection sistem
      </label>
    </section>
  );
}

/** Ikon kecil status kunci: gembok = semua rule kosong, gembok terbuka = sebagian. */
function LockIcon({ collection }: { collection: Collection }) {
  const s = lockStatus(collection.rules);
  if (s.level === "open") return <span className="sr-only">Rule terbuka</span>;
  const Icon = s.level === "locked" ? Lock : LockOpen;
  return (
    <span title={`${s.label} — ${s.description}`}>
      <Icon className={cn("size-3.5", s.level === "locked" ? "text-accent" : "text-fg-muted/70")} aria-hidden="true" />
      <span className="sr-only">{s.label}</span>
    </span>
  );
}
