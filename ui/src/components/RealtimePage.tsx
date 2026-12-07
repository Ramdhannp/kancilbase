import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronRight, CloudOff, EyeOff, Filter, Lock, Layers, Menu, Pause, Play, Radio, Server, Users, Zap, type LucideIcon } from "lucide-react";
import {
  realtimeConnections,
  realtimeEvents,
  realtimeRuntime,
  simulatedEvents,
  type AuthContext,
  type RealtimeAction,
  type RealtimeConnection,
  type RealtimeEvent,
  type RealtimeRuntime,
} from "@/data/realtime";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { authLabel, durationSince, eventsPerMinute, groupByAuth, applyFeedEvent, authKey, dismissDeleted, emptyFeed, eventAccess, groupDecisions, hiddenFields, recordPreview, sanitizeSnapshot, subscriberFromAuth, type AccessDecision, matchesTopic, receivesEvent, type FeedState, subscriberAuth, type Subscriber, initialSse, retryOutcome, backoffMs, POLL_MS, type NetworkSim, type SseState } from "@/lib/realtime";
import { SseStatusIndicator } from "@/components/SseStatusIndicator";
import { SubscriptionPanel } from "@/components/SubscriptionPanel";
import { LiveFeed } from "@/components/LiveFeed";
import type { Collection } from "@/data/types";
import { cn } from "@/lib/utils";

/** Jam tiruan agar waktu relatif cocok dengan data mock; maju bersama aliran event. */
const MOCK_NOW = "2026-12-07T05:04:50.000Z";
const TICK_MS = 3000;
const MAX_EVENTS = 50;

export const ACTION_META: Record<RealtimeAction, { label: string; tone: "primary" | "info" | "danger" }> = {
  create: { label: "create", tone: "primary" },
  update: { label: "update", tone: "info" },
  delete: { label: "delete", tone: "danger" },
};

const RULE_MODE_LABEL: Record<RealtimeEvent["ruleMode"], string> = {
  public: "tanpa rule (@public)",
  memory: "rule dihitung di memori",
  query: "rule lewat query",
};

function fmtTime(iso: string) {
  return new Date(iso).toISOString().slice(11, 19);
}

function StatCard({ label, value, hint, icon: Icon, tone = "text-fg" }: { label: string; value: string | number; hint?: string; icon: LucideIcon; tone?: string }) {
  return (
    <div className="rounded-lg border border-border bg-surface px-4 py-3">
      <p className="flex items-center gap-1.5 text-xs text-fg-muted">
        <Icon className="size-3.5" aria-hidden="true" />
        {label}
      </p>
      <p className={cn("font-mono text-2xl font-semibold", tone)}>{value}</p>
      {hint && <p className="text-[11px] text-fg-muted">{hint}</p>}
    </div>
  );
}

export function AuthBadge({ auth }: { auth: AuthContext }) {
  const tone = auth.kind === "anon" ? "neutral" : auth.kind === "superuser" ? "accent" : "info";
  return (
    <Badge tone={tone} className="font-mono">
      {authLabel(auth)}
    </Badge>
  );
}

interface EventRowProps {
  ev: RealtimeEvent;
  open: boolean;
  onToggle: () => void;
  fresh: boolean;
  collections: Collection[];
  connections: RealtimeConnection[];
  /** Keputusan akses untuk identitas "Lihat sebagai" (tidak ada = tampilan admin). */
  access?: AccessDecision;
}

function EventRow({ ev, open, onToggle, fresh, collections, connections, access }: EventRowProps) {
  const meta = ACTION_META[ev.action];
  const blocked = access && !access.ok;
  const hidden = hiddenFields(collections, ev.collection);
  const decisions = open ? groupDecisions(collections, ev, connections) : [];
  return (
    <li className={cn("border-b border-border last:border-b-0", fresh && !blocked && "bg-primary-soft/40", blocked && "bg-surface-muted/60 text-fg-muted")}>
      <button type="button" onClick={onToggle} aria-expanded={open} className="flex w-full items-center gap-2 px-3 py-2 text-left text-xs hover:bg-surface-muted">
        <ChevronRight className={cn("size-3.5 shrink-0 text-fg-muted transition-transform", open && "rotate-90")} aria-hidden="true" />
        <span className="w-16 shrink-0 font-mono text-fg-muted">{fmtTime(ev.at)}</span>
        <Badge tone={meta.tone} className="w-14 justify-center font-mono">
          {meta.label}
        </Badge>
        <span className="min-w-0 flex-1 truncate">
          <span className="font-mono">
            {ev.collection}/<span className="text-fg-muted">{ev.recordId}</span>
          </span>
          {blocked ? (
            <span className="ml-2 inline-flex items-center gap-1 text-danger">
              <Lock className="size-3" aria-hidden="true" />
              disaring: isi tidak dikirim
            </span>
          ) : (
            ev.action === "delete" && <span className="ml-2 text-fg-muted">data terakhir: {recordPreview(ev.data, 2)}</span>
          )}
        </span>
        {ev.via && (
          <span className="shrink-0 text-[11px] text-fg-muted italic" title="Diterima setelah koneksi pulih">
            {ev.via === "replay" ? "dikirim ulang" : "lewat polling"}
          </span>
        )}
        <span className="shrink-0 font-mono text-fg-muted" title="Terkirim / disaring rule view">
          → {ev.delivered}
          {ev.filtered > 0 && <span className="text-danger"> · ✕{ev.filtered}</span>}
        </span>
      </button>
      {open && (
        <div className="space-y-2 px-3 pb-3 pl-9 text-xs">
          <dl className="grid grid-cols-[8rem_1fr] gap-x-3 gap-y-1">
            <dt className="text-fg-muted">Outbox id</dt>
            <dd className="font-mono">#{ev.outboxId}</dd>
            <dt className="text-fg-muted">Kelompok auth</dt>
            <dd>
              {ev.groups} kelompok · {RULE_MODE_LABEL[ev.ruleMode]}
            </dd>
            <dt className="text-fg-muted">Terkirim</dt>
            <dd>
              {ev.delivered} koneksi{ev.filtered > 0 && <span className="text-danger"> · {ev.filtered} disaring rule view</span>}
            </dd>
          </dl>
          {access && (
            <p className={cn("flex items-center gap-1.5 rounded-md px-2.5 py-1.5", access.ok ? "bg-primary-soft text-primary" : "bg-danger-soft text-danger")}>
              {access.ok ? <Filter className="size-3.5" aria-hidden="true" /> : <Lock className="size-3.5" aria-hidden="true" />}
              {access.ok ? "Diterima" : "Tidak diterima"}: {access.reason}
            </p>
          )}
          {decisions.length > 0 && (
            <div>
              <p className="mb-1 font-medium">Keputusan per kelompok auth (koneksi aktif sekarang)</p>
              <ul className="divide-y divide-border rounded-md border border-border">
                {decisions.map((d) => (
                  <li key={d.key} className="flex items-center gap-2 px-2.5 py-1.5">
                    <AuthBadge auth={d.auth} />
                    <span className="text-fg-muted">{d.connections} koneksi</span>
                    <span className={cn("ml-auto text-right", d.ok ? "text-primary" : "text-danger")}>
                      {d.ok ? "dikirim" : "disaring"} · <span className="text-fg-muted">{d.reason}</span>
                    </span>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {blocked ? (
            <p className="rounded-md border border-dashed border-border px-2.5 py-3 text-center">Isi record tidak ditampilkan karena identitas ini tidak berhak melihatnya.</p>
          ) : (
          <>
          {ev.action === "delete" && (
            <p className="font-medium text-danger">Snapshot terakhir sebelum DELETE, dibaca dari _realtime_outbox #{ev.outboxId}:</p>
          )}
          <pre className="overflow-auto rounded-md bg-sidebar p-2.5 font-mono text-[11px] leading-relaxed text-sidebar-text">
            {JSON.stringify({ action: ev.action, record: sanitizeSnapshot(collections, ev.collection, ev.data) }, null, 2)}
          </pre>
          {hidden.length > 0 && (
            <p className="flex items-center gap-1 text-fg-muted">
              <EyeOff className="size-3.5" aria-hidden="true" />
              Field hidden tidak pernah ikut, termasuk untuk superuser: <span className="font-mono">{hidden.join(", ")}</span>
            </p>
          )}
          {ev.action === "delete" && (
            <p className="text-fg-muted">
              Snapshot dicatat di transaksi yang sama sebelum baris dihapus, jadi subscriber tetap menerima data lengkap walau barisnya sudah hilang. Rule view
              dievaluasi pada snapshot ini; baris outbox dibersihkan setelah TTL.
            </p>
          )}
          </>
          )}
        </div>
      )}
    </li>
  );
}

function ConnectionRow({ conn, runtime, now, mine }: { conn: RealtimeConnection; runtime: RealtimeRuntime; now: Date; mine?: boolean }) {
  const sinceBeat = (now.getTime() - new Date(conn.lastHeartbeatAt).getTime()) / 1000;
  const stale = sinceBeat > runtime.heartbeatSeconds * 2;
  return (
    <li className={cn("space-y-1.5 border-b border-border px-3 py-2.5 text-xs last:border-b-0", mine && "bg-primary-soft/30")}>
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-mono font-medium">{conn.id}</span>
        <AuthBadge auth={conn.auth} />
        {mine && <Badge tone="primary">koneksi uji</Badge>}
        <span className="ml-auto font-mono text-fg-muted">{conn.eventsSent} event</span>
      </div>
      <div className="flex flex-wrap gap-1">
        {conn.topics.map((t) => (
          <span key={t} className="rounded-sm border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[11px]">
            {t}
          </span>
        ))}
        <span className="px-1 py-0.5 text-[11px] text-fg-muted">
          {conn.topics.length}/{runtime.maxTopicsPerConnection} topik
        </span>
      </div>
      <p className="flex flex-wrap gap-x-3 text-fg-muted">
        <span>{conn.userAgent}</span>
        <span className="font-mono">{conn.ip}</span>
        <span>terhubung {durationSince(conn.connectedAt, now)}</span>
        <span className={cn(stale && "text-danger")}>heartbeat {durationSince(conn.lastHeartbeatAt, now)} lalu</span>
      </p>
    </li>
  );
}

export function RealtimePage({ collections: allCollections, onOpenMenu }: { collections: Collection[]; onOpenMenu: () => void }) {
  const runtime = realtimeRuntime;
  const [now, setNow] = useState(() => new Date(MOCK_NOW));
  const [events, setEvents] = useState<RealtimeEvent[]>(realtimeEvents);
  const [connections, setConnections] = useState<RealtimeConnection[]>(realtimeConnections);
  const [paused, setPaused] = useState(false);
  const [openId, setOpenId] = useState<number | null>(null);
  const [freshId, setFreshId] = useState<number | null>(null);
  const [collection, setCollection] = useState("all");
  const [viewAs, setViewAs] = useState("admin");
  const [showFiltered, setShowFiltered] = useState(true);

  const [test, setTest] = useState<{ id: string; subscriber: Subscriber } | null>(null);
  const [feed, setFeed] = useState<FeedState>(emptyFeed);
  const testRef = useRef(test);
  testRef.current = test;
  const connectionsRef = useRef(connections);
  connectionsRef.current = connections;
  const collectionsRef = useRef(allCollections);
  collectionsRef.current = allCollections;
  // Koneksi SSE admin UI sendiri: putus, sambung ulang dengan backoff, lalu fallback polling.
  const [sse, setSse] = useState<SseState>(initialSse);
  const sseRef = useRef(sse);
  sseRef.current = sse;
  const [clockMs, setClockMs] = useState(() => Date.now());
  const [lastEventId, setLastEventId] = useState(realtimeEvents[0]?.outboxId ?? 0);
  const bufferRef = useRef<{ ev: RealtimeEvent; mineGets: boolean }[]>([]);
  const [buffered, setBuffered] = useState(0);

  /** Tampilkan event di UI (urutan kronologis masuk), termasuk feed koneksi uji. */
  function deliver(items: { ev: RealtimeEvent; mineGets: boolean }[], via?: RealtimeEvent["via"]) {
    if (items.length === 0) return;
    const evs = items.map((i) => (via ? { ...i.ev, via } : i.ev));
    setFreshId(evs[evs.length - 1].outboxId);
    setLastEventId((id) => Math.max(id, ...evs.map((e) => e.outboxId)));
    setEvents((prev) => [...[...evs].reverse(), ...prev].slice(0, MAX_EVENTS));
    const mineEvs = evs.filter((_, i) => items[i].mineGets);
    if (mineEvs.length) setFeed((f) => mineEvs.reduce((acc, e) => applyFeedEvent(acc, e, via ?? "live"), f));
  }
  const deliverRef = useRef(deliver);
  deliverRef.current = deliver;

  function flush(via: "replay" | "polling") {
    const items = bufferRef.current;
    bufferRef.current = [];
    setBuffered(0);
    deliverRef.current(items, via);
  }
  const flushRef = useRef(flush);
  flushRef.current = flush;

  const clock = useRef({ now: new Date(MOCK_NOW).getTime(), next: 0, outboxId: realtimeEvents[0]?.outboxId ?? 0 });

  // Tiruan aliran SSE: nanti EventSource ke /api/admin/realtime/stream.
  useEffect(() => {
    if (paused) return;
    const t = window.setInterval(() => {
      const c = clock.current;
      c.now += TICK_MS;
      c.outboxId += 1;
      const tpl = simulatedEvents[c.next++ % simulatedEvents.length];
      const ev: RealtimeEvent = { ...tpl, outboxId: c.outboxId, at: new Date(c.now).toISOString() };
      // Koneksi uji ikut fan-out: rule view dievaluasi pada snapshot event untuk konteks auth-nya.
      const mine = testRef.current;
      const mineConn = mine && connectionsRef.current.find((x) => x.id === mine.id);
      const mineMatches = !!mineConn && mineConn.topics.some((tp) => matchesTopic(tp, ev));
      const mineGets = mineMatches && !!mine && receivesEvent(collectionsRef.current, ev, mine.subscriber);
      if (mineMatches) {
        if (mineGets) ev.delivered += 1;
        else ev.filtered += 1;
      }
      if (mineGets) setFeed((f) => applyFeedEvent(f, ev));
      setConnections((cs) =>
        cs.map((cn) =>
          cn.topics.some((tp) => matchesTopic(tp, ev)) && (cn.id !== mine?.id || mineGets)
            ? { ...cn, eventsSent: cn.eventsSent + 1, lastEventAt: ev.at, lastHeartbeatAt: ev.at }
            : cn,
        ),
      );
      setNow(new Date(c.now));
      if (sseRef.current.status === "connected") deliverRef.current([{ ev, mineGets }]);
      else {
        // Browser tidak menerima apa-apa; event menunggu di outbox sampai koneksi pulih.
        bufferRef.current.push({ ev, mineGets });
        setBuffered(bufferRef.current.length);
      }
    }, TICK_MS);
    return () => window.clearInterval(t);
  }, [paused]);

  // Percobaan sambung ulang terjadwal (backoff), lalu kirim ulang event lewat Last-Event-ID.
  useEffect(() => {
    if (sse.retryAt === null) return;
    const t = window.setTimeout(() => {
      const next = retryOutcome(sseRef.current, Date.now());
      if (next.status === "connected") flushRef.current("replay");
      setSse(next);
    }, Math.max(0, sse.retryAt - Date.now()));
    return () => window.clearTimeout(t);
  }, [sse.retryAt]);

  // Fallback polling REST selama SSE gagal; ikut gagal bila jaringan benar-benar putus.
  useEffect(() => {
    if (sse.status !== "polling") return;
    const t = window.setInterval(() => {
      if (sseRef.current.network !== "down") flushRef.current("polling");
    }, POLL_MS);
    return () => window.clearInterval(t);
  }, [sse.status]);

  // Jam untuk hitung mundur percobaan berikutnya.
  useEffect(() => {
    if (sse.status === "connected") return;
    const t = window.setInterval(() => setClockMs(Date.now()), 500);
    return () => window.clearInterval(t);
  }, [sse.status]);

  function changeNetwork(network: NetworkSim) {
    setClockMs(Date.now());
    setSse((s) => {
      if (network === "up") {
        // Event "online" dari browser: langsung coba sambung, tanpa menunggu jeda backoff.
        return s.status === "connected" ? { ...s, network } : { ...s, network, retryAt: Date.now() };
      }
      if (s.status !== "connected") return { ...s, network };
      return { status: "reconnecting", network, attempt: 0, downSince: new Date(clock.current.now).toISOString(), retryAt: Date.now() + backoffMs(1) };
    });
  }

  const groups = useMemo(() => groupByAuth(connections), [connections]);
  const topicCount = connections.reduce((n, c) => n + c.topics.length, 0);
  const rate = eventsPerMinute(events, now);
  const collections = [...new Set(events.map((e) => e.collection))].sort();
  // Identitas untuk "Lihat sebagai": kelompok auth koneksi aktif, ditambah anonim & superuser.
  const viewers = useMemo(() => {
    const list: AuthContext[] = [{ kind: "anon" }, ...groups.map((g) => g.auth).filter((a) => a.kind === "record"), { kind: "superuser", email: "admin@contoh.id" }];
    return list.filter((a, i) => list.findIndex((b) => authKey(b) === authKey(a)) === i);
  }, [groups]);
  const viewer = viewers.find((a) => authKey(a) === viewAs);
  const viewerSub = viewer ? subscriberFromAuth(viewer, allCollections) : null;
  const rows = (collection === "all" ? events : events.filter((e) => e.collection === collection)).map((ev) => ({
    ev,
    access: viewerSub ? eventAccess(allCollections, ev, viewerSub) : undefined,
  }));
  const hiddenCount = rows.filter((r) => r.access && !r.access.ok).length;
  const visible = showFiltered ? rows : rows.filter((r) => !r.access || r.access.ok);
  const delivered = events.reduce((n, e) => n + e.delivered, 0);
  const filtered = events.reduce((n, e) => n + e.filtered, 0);

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <Radio className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Realtime</h1>
        <Badge tone={runtime.listen === "connected" ? "primary" : "danger"}>
          <span className={cn("size-1.5 rounded-full", runtime.listen === "connected" ? "bg-primary" : "bg-danger")} aria-hidden="true" />
          {runtime.listen === "connected" ? `LISTEN ${runtime.channel}` : "LISTEN terputus, menyambung ulang…"}
        </Badge>
        <SseStatusIndicator
          sse={sse}
          clockMs={clockMs}
          lastEventId={lastEventId}
          buffered={buffered}
          onNetworkChange={changeNetwork}
          onRetryNow={() => {
            setClockMs(Date.now());
            setSse((s) => ({ ...s, retryAt: Date.now() }));
          }}
        />
        <span className="ml-auto flex items-center gap-1 text-xs text-fg-muted">
          <Server className="size-3.5" aria-hidden="true" />
          Instance <span className="font-mono text-fg">{runtime.instance}</span> dari {runtime.instances.length}
        </span>
        <Button size="sm" onClick={() => setPaused((p) => !p)} aria-pressed={paused}>
          {paused ? <Play aria-hidden="true" /> : <Pause aria-hidden="true" />}
          {paused ? "Lanjutkan aliran" : "Jeda aliran"}
        </Button>
      </header>

      <div className="min-h-0 flex-1 space-y-4 overflow-auto p-4">
        <p className="max-w-3xl text-[13px] text-fg-muted">
          Klien berlangganan lewat <span className="font-mono">GET /api/realtime?topics=posts,posts/&lt;id&gt;</span> (SSE). Setiap perubahan data dicatat ke{" "}
          <span className="font-mono">_realtime_outbox</span> di transaksi yang sama, lalu <span className="font-mono">NOTIFY</span> membawa id outbox saat COMMIT.
          Angka di halaman ini hanya untuk instance <span className="font-mono">{runtime.instance}</span>; setiap instance punya koneksi LISTEN dan fan-out sendiri.
        </p>

        <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
          <StatCard label="Koneksi SSE" value={connections.length} icon={Radio} tone="text-primary" hint={`heartbeat tiap ${runtime.heartbeatSeconds} dtk`} />
          <StatCard label="Kelompok auth" value={groups.length} icon={Users} tone="text-info" hint="rule view dievaluasi sekali per kelompok" />
          <StatCard label="Topik terpasang" value={topicCount} icon={Layers} hint={`maks ${runtime.maxTopicsPerConnection} per koneksi`} />
          <StatCard label="Event / menit" value={rate} icon={Zap} tone="text-accent" hint="rata-rata 5 menit terakhir" />
          <StatCard label="Disaring rule view" value={filtered} icon={Filter} tone={filtered ? "text-danger" : "text-fg"} hint={`dari ${delivered + filtered} pengiriman`} />
        </div>

        <SubscriptionPanel
          collections={allCollections}
          maxTopics={runtime.maxTopicsPerConnection}
          connectedId={test?.id ?? null}
          received={connections.find((c) => c.id === test?.id)?.eventsSent ?? 0}
          onConnect={(subscriber, topics) => {
            const id = `sse_uji${String(clock.current.outboxId).slice(-2)}`;
            const at = new Date(clock.current.now).toISOString();
            const conn: RealtimeConnection = {
              id,
              instance: runtime.instance,
              auth: subscriberAuth(subscriber, "admin@contoh.id"),
              topics,
              ip: "127.0.0.1",
              userAgent: "Panel langganan (admin UI)",
              connectedAt: at,
              lastHeartbeatAt: at,
              eventsSent: 0,
            };
            setConnections((cs) => [conn, ...cs.filter((c) => c.id !== test?.id)]);
            setTest({ id, subscriber });
            setFeed(emptyFeed);
          }}
          onDisconnect={() => {
            setConnections((cs) => cs.filter((c) => c.id !== test?.id));
            setTest(null);
            setFeed(emptyFeed);
          }}
        />

        <LiveFeed
          connectedId={test?.id ?? null}
          feed={feed}
          onReplay={() =>
            // Server mengirim ulang event setelah Last-Event-ID yang belum di-ack: semuanya sudah diterima.
            setFeed((f) => f.received.slice(0, 3).reverse().reduce((acc, ev) => applyFeedEvent(acc, ev, "replay"), f))
          }
          onLate={() =>
            setFeed((f) => {
              const item = f.items[0];
              if (!item) return f;
              let id = item.version - 1;
              while (f.seen.includes(id)) id--;
              const late: RealtimeEvent = {
                outboxId: id,
                at: new Date(clock.current.now).toISOString(),
                collection: item.collection,
                recordId: item.recordId,
                action: "update",
                groups: 1,
                delivered: 1,
                filtered: 0,
                ruleMode: "public",
                data: { ...item.data, catatan: "snapshot lama" },
              };
              return applyFeedEvent(f, late, "late");
            })
          }
          onReset={() => setFeed(emptyFeed)}
          onDismiss={(key) => setFeed((f) => dismissDeleted(f, key))}
        />

        <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_minmax(0,26rem)]">
          <section aria-labelledby="rt-events-title" className="rounded-lg border border-border bg-surface">
            <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2.5">
              <h2 id="rt-events-title" className="text-sm font-semibold">
                Aliran event
              </h2>
              <span className={cn("flex items-center gap-1 text-xs", sse.status !== "connected" ? "text-accent" : paused ? "text-fg-muted" : "text-primary")} role="status">
                <span
                  className={cn("size-1.5 rounded-full", sse.status !== "connected" ? "bg-accent" : paused ? "bg-fg-muted" : "animate-pulse bg-primary")}
                  aria-hidden="true"
                />
                {sse.status === "reconnecting" ? "terputus" : sse.status === "polling" ? "polling" : paused ? "dijeda" : "live"}
              </span>
              <label className="ml-auto flex items-center gap-1.5 text-xs text-fg-muted">
                Lihat sebagai
                <select value={viewAs} onChange={(e) => setViewAs(e.target.value)} className="h-7 max-w-44 rounded-md border border-border bg-surface px-1.5 font-mono text-xs text-fg">
                  <option value="admin">semua event (admin)</option>
                  {viewers.map((a) => (
                    <option key={authKey(a)} value={authKey(a)}>
                      {authLabel(a)}
                    </option>
                  ))}
                </select>
              </label>
              <label className="flex items-center gap-1.5 text-xs text-fg-muted">
                Collection
                <select value={collection} onChange={(e) => setCollection(e.target.value)} className="h-7 rounded-md border border-border bg-surface px-1.5 font-mono text-xs text-fg">
                  <option value="all">semua</option>
                  {collections.map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            {sse.status !== "connected" && (
              <div role="alert" className={cn("flex items-start gap-2 border-b border-border px-3 py-2 text-xs", sse.status === "polling" ? "bg-danger-soft text-danger" : "bg-accent-soft text-accent")}>
                <CloudOff className="mt-px size-3.5 shrink-0" aria-hidden="true" />
                <p>
                  {sse.status === "reconnecting" ? (
                    <>
                      Koneksi realtime terputus sejak {sse.downSince?.slice(11, 19)} UTC. Menyambung ulang
                      {sse.retryAt !== null && <> dalam {Math.max(0, Math.ceil((sse.retryAt - clockMs) / 1000))} dtk</>} (percobaan {sse.attempt + 1}). {buffered}{" "}
                      event baru akan dikirim ulang setelah Last-Event-ID {lastEventId}.
                    </>
                  ) : (
                    <>
                      SSE belum bisa tersambung; data diambil lewat polling tiap {POLL_MS / 1000} dtk
                      {sse.network === "down" ? ", tapi jaringan juga putus sehingga polling ikut gagal" : ""}. {buffered} event menunggu.
                    </>
                  )}
                </p>
              </div>
            )}
            {viewer && (
              <div className="flex flex-wrap items-center gap-2 border-b border-border bg-info-soft/50 px-3 py-1.5 text-xs">
                <span>
                  Menampilkan event seperti yang diterima <span className="font-mono font-medium">{authLabel(viewer)}</span>:{" "}
                  {rows.length - hiddenCount} diterima, {hiddenCount} disaring rule view.
                </span>
                <label className="ml-auto flex items-center gap-1 text-fg-muted">
                  <input type="checkbox" checked={showFiltered} onChange={(e) => setShowFiltered(e.target.checked)} className="accent-primary" />
                  Tampilkan yang disaring
                </label>
              </div>
            )}
            {visible.length === 0 ? (
              <p className="px-3 py-8 text-center text-xs text-fg-muted">
                {rows.length === 0 ? "Belum ada event untuk collection ini." : "Semua event disaring untuk identitas ini."}
              </p>
            ) : (
              <ol aria-live={paused ? "off" : "polite"} className="max-h-[32rem] overflow-auto">
                {visible.map(({ ev, access }) => (
                  <EventRow
                    key={ev.outboxId}
                    ev={ev}
                    access={access}
                    collections={allCollections}
                    connections={connections}
                    fresh={ev.outboxId === freshId}
                    open={openId === ev.outboxId}
                    onToggle={() => setOpenId((o) => (o === ev.outboxId ? null : ev.outboxId))}
                  />
                ))}
              </ol>
            )}
          </section>

          <section aria-labelledby="rt-conn-title" className="rounded-lg border border-border bg-surface">
            <div className="flex items-center gap-2 border-b border-border px-3 py-2.5">
              <h2 id="rt-conn-title" className="text-sm font-semibold">
                Koneksi aktif
              </h2>
              <span className="text-xs text-fg-muted">{connections.length}</span>
            </div>
            <ul className="max-h-[32rem] overflow-auto">
              {connections.map((c) => (
                <ConnectionRow key={c.id} conn={c} runtime={runtime} now={now} mine={c.id === test?.id} />
              ))}
            </ul>
          </section>
        </div>

        <section aria-labelledby="rt-flow-title" className="rounded-lg border border-border bg-surface p-4">
          <h2 id="rt-flow-title" className="text-sm font-semibold">
            Alur satu event
          </h2>
          <ol className="mt-2 grid gap-2 text-xs sm:grid-cols-2 lg:grid-cols-5">
            {[
              ["COMMIT", "Snapshot record ditulis ke _realtime_outbox, field hidden sudah disaring."],
              ["NOTIFY", `Payload hanya id outbox di channel ${runtime.channel} (aman dari batas 8 KB).`],
              ["Ambil sekali", "Instance membaca snapshot satu kali untuk semua subscriber."],
              ["Per kelompok", "Rule view dievaluasi sekali per konteks auth; rule sederhana di memori."],
              ["Kirim SSE", `Hanya yang lolos menerima event. Outbox dibersihkan setelah ${runtime.outboxTtlSeconds / 60} menit.`],
            ].map(([title, text], i) => (
              <li key={title} className="flex gap-2 rounded-md bg-surface-muted p-2.5">
                <span className="grid size-5 shrink-0 place-items-center rounded-full bg-surface font-mono text-[11px] font-semibold">{i + 1}</span>
                <span>
                  <span className="font-medium">{title}</span>
                  <span className="block text-fg-muted">{text}</span>
                </span>
              </li>
            ))}
          </ol>
          <p className="mt-3 text-xs text-fg-muted">
            Baris outbox saat ini: <span className="font-mono text-fg">{runtime.outboxRows}</span> · TTL {runtime.outboxTtlSeconds} dtk
          </p>
        </section>
      </div>
    </main>
  );
}
