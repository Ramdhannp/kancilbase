import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, Info, Menu, Radio } from "lucide-react";
import type { Collection } from "@/data/types";
import { LiveFeed } from "@/components/LiveFeed";
import { SseStatusIndicator } from "@/components/SseStatusIndicator";
import { MAX_TOPICS, SubscriptionPanel } from "@/components/SubscriptionPanel";
import { StatusBadge } from "@/components/ApiParts";
import { previewTopicAccess, useRealtimeStream, type ViewPreview } from "@/lib/realtimeClient";
import { topicCollection } from "@/lib/realtime";

/** Pratinjau rule view per topik: siapa yang akan menerima event (simulasi server, data asli). */
function TopicAccessPreview({ topics, collections }: { topics: string[]; collections: Collection[] }) {
  const [rows, setRows] = useState<{ topic: string; anon?: ViewPreview; error?: string }[]>([]);
  const key = topics.join(",");
  useEffect(() => {
    const ctrl = new AbortController();
    (async () => {
      const out: typeof rows = [];
      for (const topic of topics) {
        const c = collections.find((x) => x.name === topicCollection(topic));
        if (!c) {
          out.push({ topic, error: "Collection tidak dikenal." });
          continue;
        }
        try {
          out.push({ topic, anon: await previewTopicAccess(c.id, topic, { kind: "anon" }, ctrl.signal) });
        } catch (e) {
          if (ctrl.signal.aborted) return;
          out.push({ topic, error: e instanceof Error ? e.message : "Simulasi gagal." });
        }
      }
      if (!ctrl.signal.aborted) setRows(out);
    })();
    return () => ctrl.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, collections]);
  if (topics.length === 0) return null;
  return (
    <section aria-labelledby="rt-access-title" className="rounded-lg border border-border bg-surface">
      <div className="border-b border-border px-3 py-2.5">
        <h2 id="rt-access-title" className="text-sm font-semibold">
          Siapa menerima event?
        </h2>
        <p className="text-xs text-fg-muted">Superuser (koneksi ini) menerima semua event. Untuk pengunjung anonim, rule view/list tiap topik dinilai server:</p>
      </div>
      <ul className="divide-y divide-border">
        {rows.map((r) => (
          <li key={r.topic} className="flex flex-wrap items-center gap-2 px-3 py-2 text-xs">
            <span className="font-mono font-medium">{r.topic}</span>
            {r.anon ? (
              <>
                <StatusBadge code={r.anon.status} />
                <span className="text-fg-muted">{r.anon.summary}</span>
              </>
            ) : (
              <span className="text-danger">{r.error}</span>
            )}
          </li>
        ))}
        {rows.length === 0 && <li className="px-3 py-2 text-xs text-fg-muted">Menghitung…</li>}
      </ul>
    </section>
  );
}

export function RealtimePage({ collections, onOpenMenu }: { collections: Collection[]; onOpenMenu: () => void }) {
  const [topics, setTopics] = useState<string[] | null>(null);
  const rt = useRealtimeStream(topics);
  const [clockMs, setClockMs] = useState(() => Date.now());
  useEffect(() => {
    const t = window.setInterval(() => setClockMs(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, []);
  const connecting = topics !== null && rt.sse.status === "connecting";
  const received = useMemo(() => rt.feed.counts.applied, [rt.feed.counts.applied]);

  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <Radio className="size-5 text-fg-muted" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Realtime</h1>
        <SseStatusIndicator sse={rt.sse} clockMs={clockMs} lastEventId={rt.feed.lastEventId} onRetryNow={rt.retryNow} />
        <p className="ml-auto text-xs text-fg-muted">
          {topics ? (
            <>
              {topics.length} topik · <span className="font-mono">{received}</span> event diterapkan
            </>
          ) : (
            "Tidak tersambung"
          )}
        </p>
      </header>

      <div className="min-h-0 flex-1 space-y-4 overflow-auto p-4">
        <p className="max-w-3xl text-[13px] text-fg-muted">
          Uji aliran realtime dengan koneksi SSE nyata ke <span className="font-mono">/api/realtime</span>. Buat, ubah, atau hapus record dari tab lain atau lewat API dan lihat event masuk ke feed. Putus
          lalu sambung ulang memakai <span className="font-mono">Last-Event-ID</span> sehingga event yang terlewat dikirim ulang.
        </p>

        {rt.error && (
          <div role="alert" className="flex gap-2 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger">
            <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <p className="font-semibold">{rt.error.message}</p>
              {rt.error.code === "realtime_topic_limit" && <p>Server membatasi {rt.error.limit ?? MAX_TOPICS} topik per koneksi. Kurangi topik, atau pakai topik collection yang mencakup record-nya.</p>}
              {rt.error.code === "realtime_hidden_rule" && <p>Rule collection ini membaca field hidden, jadi hanya bisa disiarkan ke superuser.</p>}
            </div>
          </div>
        )}
        {rt.notice && (
          <p role="status" className="flex gap-2 rounded-md border border-border bg-surface-muted px-3 py-2 text-xs text-fg-muted">
            <Info className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            {rt.notice}
          </p>
        )}

        <SubscriptionPanel
          collections={collections}
          active={topics}
          busy={connecting}
          onConnect={(t) => {
            rt.clear();
            setTopics(t);
          }}
          onDisconnect={() => setTopics(null)}
        />

        {topics && <TopicAccessPreview topics={topics} collections={collections} />}

        <LiveFeed connectedId={topics ? (rt.clientId ?? "…") : null} feed={rt.feed} onReset={rt.clear} onDismiss={rt.dismiss} />
      </div>
    </main>
  );
}
