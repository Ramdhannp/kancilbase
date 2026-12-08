import { useState } from "react";
import { AlertTriangle, Plug, Search, Unplug, X } from "lucide-react";
import type { RealtimeConnection, RealtimeRuntime } from "@/data/realtime";
import { AuthBadge } from "@/components/AuthBadge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { durationSince } from "@/lib/realtime";
import { KIND_LABEL, collectionsOf, filterConnections, isStale, sortConnections, topicScope, type AuthKind, type ConnFilter, type ConnSort } from "@/lib/subscriptions";
import { cn } from "@/lib/utils";

const selectClass = "h-8 rounded-md border border-border bg-surface px-2 text-[13px] text-fg focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary";

interface Props {
  connections: RealtimeConnection[];
  runtime: RealtimeRuntime;
  now: Date;
  /** Id koneksi uji milik panel langganan (tidak diputus dari sini). */
  testId?: string;
  onDisconnect: (id: string) => void;
}

function Row({ conn, runtime, now, mine, confirming, onAsk, onCancel, onConfirm }: { conn: RealtimeConnection; runtime: RealtimeRuntime; now: Date; mine: boolean; confirming: boolean; onAsk: () => void; onCancel: () => void; onConfirm: () => void }) {
  const stale = isStale(conn, now, runtime);
  return (
    <li className={cn("space-y-1.5 border-b border-border px-3 py-2.5 text-xs last:border-b-0", mine && "bg-primary-soft/30", stale && "bg-danger-soft/40")}>
      <div className="flex flex-wrap items-center gap-2">
        <span className={cn("size-2 shrink-0 rounded-full", stale ? "bg-danger" : "bg-primary")} aria-hidden="true" />
        <span className="font-mono font-medium">{conn.id}</span>
        <AuthBadge auth={conn.auth} />
        {mine && <Badge tone="primary">koneksi uji</Badge>}
        {stale && (
          <Badge tone="danger">
            <AlertTriangle className="size-3" aria-hidden="true" />
            heartbeat terlambat
          </Badge>
        )}
        <span className="ml-auto font-mono text-fg-muted">{conn.eventsSent} event</span>
      </div>
      <div className="flex flex-wrap items-center gap-1">
        {conn.topics.map((t) => {
          const s = topicScope(t);
          return (
            <span key={t} title={s.recordId ? `Satu record di ${s.collection}` : `Seluruh collection ${s.collection}`} className={cn("rounded-sm border px-1.5 py-0.5 font-mono text-[11px]", s.recordId ? "border-info/30 bg-info-soft text-info" : "border-border bg-surface-muted")}>
              {t}
            </span>
          );
        })}
        <span className="px-1 py-0.5 text-[11px] text-fg-muted">
          {conn.topics.length}/{runtime.maxTopicsPerConnection} topik
        </span>
      </div>
      <p className="flex flex-wrap gap-x-3 text-fg-muted">
        <span>{conn.userAgent}</span>
        <span className="font-mono">{conn.ip}</span>
        <span>terhubung {durationSince(conn.connectedAt, now)}</span>
        <span className={cn(stale && "font-medium text-danger")}>heartbeat {durationSince(conn.lastHeartbeatAt, now)} lalu</span>
        {conn.lastEventAt && <span>event terakhir {durationSince(conn.lastEventAt, now)} lalu</span>}
      </p>
      {!mine && (
        <div className="flex items-center gap-2 pt-0.5">
          {confirming ? (
            <>
              <span className="text-danger">Putuskan {conn.id}? Klien akan menyambung ulang otomatis.</span>
              <Button variant="danger" onClick={onConfirm}>
                <Unplug /> Ya, putuskan
              </Button>
              <Button variant="ghost" onClick={onCancel}>
                Batal
              </Button>
            </>
          ) : (
            <Button variant="outline" onClick={onAsk} aria-label={`Putuskan koneksi ${conn.id}`}>
              <Unplug /> Putuskan
            </Button>
          )}
        </div>
      )}
    </li>
  );
}

export function ActiveSubscriptions({ connections, runtime, now, testId, onDisconnect }: Props) {
  const [filter, setFilter] = useState<ConnFilter>({ q: "", kind: "all", collection: "all" });
  const [sort, setSort] = useState<ConnSort>("connected");
  const [confirmId, setConfirmId] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const rows = sortConnections(filterConnections(connections, filter), sort);
  const staleCount = connections.filter((c) => isStale(c, now, runtime)).length;
  const kinds = (Object.keys(KIND_LABEL) as AuthKind[]).map((k) => ({ k, n: connections.filter((c) => c.auth.kind === k).length }));
  const active = filter.q !== "" || filter.kind !== "all" || filter.collection !== "all";
  const set = (p: Partial<ConnFilter>) => setFilter((f) => ({ ...f, ...p }));

  return (
    <section aria-labelledby="rt-conn-title" className="rounded-lg border border-border bg-surface">
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2.5">
        <h2 id="rt-conn-title" className="text-sm font-semibold">
          Koneksi aktif
        </h2>
        <span className="text-xs text-fg-muted">{connections.length}</span>
        {staleCount > 0 && (
          <Badge tone="danger" className="ml-auto">
            {staleCount} terlambat
          </Badge>
        )}
      </div>

      <div className="space-y-2 border-b border-border px-3 py-2.5">
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="Saring menurut jenis pelanggan">
          {kinds.map(({ k, n }) => (
            <button
              key={k}
              type="button"
              aria-pressed={filter.kind === k}
              onClick={() => set({ kind: filter.kind === k ? "all" : k })}
              className={cn("rounded-full border px-2.5 py-0.5 text-xs", filter.kind === k ? "border-primary bg-primary-soft text-primary" : "border-border bg-surface text-fg-muted hover:text-fg")}
            >
              {KIND_LABEL[k]} <span className="font-mono">{n}</span>
            </button>
          ))}
        </div>
        <div role="search" className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-40 flex-1">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
            <Input value={filter.q} onChange={(e) => set({ q: e.target.value })} placeholder="Cari id, topik, IP, perangkat" aria-label="Cari koneksi" className="pl-8" />
          </div>
          <select aria-label="Collection" value={filter.collection} onChange={(e) => set({ collection: e.target.value })} className={selectClass}>
            <option value="all">Semua collection</option>
            {collectionsOf(connections).map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
          <select aria-label="Urutkan" value={sort} onChange={(e) => setSort(e.target.value as ConnSort)} className={selectClass}>
            <option value="connected">Terbaru terhubung</option>
            <option value="events">Event terbanyak</option>
            <option value="heartbeat">Heartbeat terlama</option>
          </select>
          {active && (
            <Button variant="ghost" onClick={() => setFilter({ q: "", kind: "all", collection: "all" })}>
              <X /> Reset
            </Button>
          )}
        </div>
        <p className="text-xs text-fg-muted" aria-live="polite">
          <span className="font-mono text-fg">{rows.length}</span> dari {connections.length} koneksi
        </p>
        {notice && (
          <p role="status" className="flex items-center gap-2 rounded-md bg-surface-muted px-2 py-1.5 text-xs">
            {notice}
            <button type="button" onClick={() => setNotice(null)} className="ml-auto rounded p-0.5 hover:bg-border" aria-label="Tutup pemberitahuan">
              <X className="size-3" aria-hidden="true" />
            </button>
          </p>
        )}
      </div>

      {rows.length === 0 ? (
        <div className="px-4 py-8 text-center">
          <Plug className="mx-auto size-6 text-fg-muted" aria-hidden="true" />
          <p className="mt-2 text-sm font-medium">{connections.length === 0 ? "Tidak ada koneksi aktif" : "Tidak ada koneksi yang cocok"}</p>
          <p className="mt-1 text-xs text-fg-muted">{connections.length === 0 ? "Klien yang berlangganan lewat SSE akan muncul di sini." : "Ubah kata kunci atau saringan."}</p>
        </div>
      ) : (
        <ul className="max-h-[32rem] overflow-auto" aria-label="Daftar koneksi aktif">
          {rows.map((c) => (
            <Row
              key={c.id}
              conn={c}
              runtime={runtime}
              now={now}
              mine={c.id === testId}
              confirming={confirmId === c.id}
              onAsk={() => setConfirmId(c.id)}
              onCancel={() => setConfirmId(null)}
              onConfirm={() => {
                onDisconnect(c.id);
                setConfirmId(null);
                setNotice(`Koneksi ${c.id} diputus. Klien akan menyambung ulang dengan backoff.`);
              }}
            />
          ))}
        </ul>
      )}
    </section>
  );
}
