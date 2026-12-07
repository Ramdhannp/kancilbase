import { useState } from "react";
import { Copy, History, RotateCcw, Shuffle, Trash2, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { recordPreview, type FeedLogEntry, type FeedOutcome, type FeedState } from "@/lib/realtime";
import { cn } from "@/lib/utils";

const OUTCOME_META: Record<FeedOutcome, { label: string; tone: "primary" | "neutral" | "accent" }> = {
  applied: { label: "diterapkan", tone: "primary" },
  duplicate: { label: "duplikat, dilewati", tone: "neutral" },
  stale: { label: "lebih lama, dilewati", tone: "accent" },
};

const SOURCE_LABEL: Record<FeedLogEntry["source"], string> = {
  live: "",
  replay: "kirim ulang",
  late: "terlambat",
  polling: "lewat polling",
};

const ACTION_TONE = { create: "primary", update: "info", delete: "danger" } as const;

function fmtTime(iso: string) {
  return new Date(iso).toISOString().slice(11, 19);
}

interface LiveFeedProps {
  connectedId: string | null;
  feed: FeedState;
  onReplay: () => void;
  onLate: () => void;
  onReset: () => void;
  onDismiss: (key?: string) => void;
}

export function LiveFeed({ connectedId, feed, onReplay, onLate, onReset, onDismiss }: LiveFeedProps) {
  const freshKey = feed.log.find((l) => l.outcome === "applied")?.key;
  const [showDeleted, setShowDeleted] = useState(true);
  const live = feed.items.filter((i) => !i.deleted);
  const deleted = feed.items.length - live.length;
  const items = showDeleted ? feed.items : live;

  return (
    <section aria-labelledby="rt-feed-title" className="rounded-lg border border-border bg-surface">
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2.5">
        <h2 id="rt-feed-title" className="text-sm font-semibold">
          Feed klien
        </h2>
        <span className="text-xs text-fg-muted">
          {connectedId ? (
            <>
              Data seperti yang dilihat aplikasi di koneksi <span className="font-mono">{connectedId}</span>
            </>
          ) : (
            "Hubungkan koneksi uji di panel langganan untuk melihat feed."
          )}
        </span>
        <span className="ml-auto font-mono text-xs text-fg-muted" title="Dikirim sebagai header Last-Event-ID saat EventSource menyambung ulang">
          Last-Event-ID: {feed.lastEventId || "—"}
        </span>
      </div>

      <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2 text-xs">
        <Badge tone="primary">{feed.counts.applied} diterapkan</Badge>
        <Badge tone="neutral">
          <Copy className="size-3" aria-hidden="true" />
          {feed.counts.duplicate} duplikat dilewati
        </Badge>
        <Badge tone="accent">
          <History className="size-3" aria-hidden="true" />
          {feed.counts.stale} usang dilewati
        </Badge>
        <div className="ml-auto flex flex-wrap gap-1.5">
          <Button size="sm" onClick={onReplay} disabled={!connectedId || feed.received.length === 0} title="Server mengirim ulang event setelah Last-Event-ID yang belum di-ack; sebagian sudah diterima">
            <RotateCcw aria-hidden="true" />
            Simulasi reconnect
          </Button>
          <Button size="sm" onClick={onLate} disabled={!connectedId || feed.items.length === 0} title="Event lama dari instance lain tiba setelah event yang lebih baru">
            <Shuffle aria-hidden="true" />
            Event terlambat
          </Button>
          <Button size="sm" variant="ghost" onClick={onReset} disabled={feed.log.length === 0}>
            <Trash2 aria-hidden="true" />
            Kosongkan
          </Button>
        </div>
      </div>

      <div className="grid lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] lg:divide-x lg:divide-border">
        <div className="min-w-0">
          <div className="flex items-center gap-2 px-3 pt-2.5">
            <p className="text-[11px] font-semibold tracking-wide text-fg-muted uppercase">
              State record ({live.length}
              {deleted > 0 && ` + ${deleted} dihapus`})
            </p>
            {deleted > 0 && (
              <>
                <label className="ml-auto flex items-center gap-1 text-xs text-fg-muted">
                  <input type="checkbox" checked={showDeleted} onChange={(e) => setShowDeleted(e.target.checked)} className="accent-primary" />
                  Tampilkan yang dihapus
                </label>
                <button type="button" onClick={() => onDismiss()} className="text-xs text-fg-muted underline-offset-2 hover:text-fg hover:underline">
                  Tutup semua
                </button>
              </>
            )}
          </div>
          {items.length === 0 ? (
            <p className="px-3 py-8 text-center text-xs text-fg-muted">
              {connectedId ? "Menunggu event… Record muncul di sini saat dibuat atau diubah; record yang dihapus tetap tampil dengan data terakhirnya." : "Belum tersambung."}
            </p>
          ) : (
            <ul className="max-h-80 overflow-auto">
              {items.map((it) => (
                <li
                  key={it.key}
                  className={cn(
                    "border-b border-border px-3 py-2 text-xs last:border-b-0",
                    it.deleted ? "bg-danger-soft/40" : it.key === freshKey && "bg-primary-soft/40",
                  )}
                >
                  <div className="flex items-center gap-2">
                    <span className={cn("min-w-0 flex-1 truncate font-mono font-medium", it.deleted && "text-fg-muted line-through")}>{it.key}</span>
                    {it.deleted ? (
                      <Badge tone="danger">dihapus {fmtTime(it.at)}</Badge>
                    ) : (
                      <Badge tone={ACTION_TONE[it.action]} className="font-mono">
                        {it.action}
                      </Badge>
                    )}
                    <span className="font-mono text-fg-muted" title="Outbox id versi ini">
                      v{it.version}
                    </span>
                    {it.deleted && (
                      <button type="button" onClick={() => onDismiss(it.key)} className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg" aria-label={`Tutup ${it.key}`}>
                        <X className="size-3.5" />
                      </button>
                    )}
                  </div>
                  {it.deleted && <p className="text-[11px] text-danger">Data terakhir (snapshot outbox sebelum DELETE):</p>}
                  <p className="truncate text-fg-muted">{recordPreview(it.data)}</p>
                </li>
              ))}
            </ul>
          )}
        </div>
        <div className="min-w-0 border-t border-border lg:border-t-0">
          <p className="px-3 pt-2.5 text-[11px] font-semibold tracking-wide text-fg-muted uppercase">Event masuk</p>
          {feed.log.length === 0 ? (
            <p className="px-3 py-8 text-center text-xs text-fg-muted">Belum ada event.</p>
          ) : (
            <ol className="max-h-80 overflow-auto" aria-live="polite">
              {feed.log.map((l, i) => {
                const m = OUTCOME_META[l.outcome];
                return (
                  <li key={`${l.outboxId}-${i}-${feed.log.length}`} className={cn("flex items-center gap-2 border-b border-border px-3 py-1.5 text-xs last:border-b-0", l.outcome !== "applied" && "text-fg-muted")}>
                    <span className="w-16 shrink-0 font-mono">{fmtTime(l.at)}</span>
                    <span className="w-12 shrink-0 font-mono">#{l.outboxId}</span>
                    <span className="min-w-0 flex-1 truncate font-mono">
                      {l.action} {l.key}
                    </span>
                    {SOURCE_LABEL[l.source] && <span className="shrink-0 text-[11px] italic">{SOURCE_LABEL[l.source]}</span>}
                    <Badge tone={m.tone}>{m.label}</Badge>
                  </li>
                );
              })}
            </ol>
          )}
        </div>
      </div>
      <p className="border-t border-border px-3 py-2 text-xs text-fg-muted">
        Klien menyimpan outbox id yang sudah diproses dan versi terakhir tiap record. Event dengan id yang sama dilewati, dan event yang lebih lama dari versi
        record tidak menimpa data baru. Record yang dihapus tetap ditampilkan dengan data terakhirnya, dan event lama tidak bisa menghidupkannya lagi.
      </p>
    </section>
  );
}
