import { useState } from "react";
import { Loader2, Plug, PlugZap, Plus, Trash2, X } from "lucide-react";
import type { Collection } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { limitLevel, planAddMany, planAddTopic } from "@/lib/realtime";
import { cn } from "@/lib/utils";

/** Batas topik per koneksi di server (site/id/reference/realtime-sse.md); server tetap yang memutuskan lewat galat `realtime_topic_limit`. */
export const MAX_TOPICS = 25;

interface SubscriptionPanelProps {
  collections: Collection[];
  /** Topik yang sedang dilanggan (null = tidak tersambung). */
  active: string[] | null;
  busy: boolean;
  onConnect: (topics: string[]) => void;
  onDisconnect: () => void;
}

/** Pilih topik (collection atau satu record) lalu sambungkan EventSource sungguhan dengan sesi admin. */
export function SubscriptionPanel({ collections, active, busy, onConnect, onDisconnect }: SubscriptionPanelProps) {
  // Collection view tidak menghasilkan event (tidak ada INSERT/UPDATE/DELETE langsung); collection internal ditolak server.
  const targets = collections.filter((c) => c.type !== "view" && !c.name.startsWith("_"));
  const [colName, setColName] = useState(targets.find((c) => !c.isSystem)?.name ?? targets[0]?.name ?? "");
  const [scope, setScope] = useState<"collection" | "record">("collection");
  const [recordId, setRecordId] = useState("");
  const [topics, setTopics] = useState<string[]>(() => (targets[0] ? [targets.find((c) => !c.isSystem)?.name ?? targets[0].name] : []));
  const [notice, setNotice] = useState<string | null>(null);

  const candidate = scope === "collection" ? colName : recordId.trim() ? `${colName}/${recordId.trim()}` : "";
  const plan = planAddTopic(topics, candidate, MAX_TOPICS);
  const addError = !candidate ? (scope === "record" ? "Isi id record dulu." : null) : (plan.error ?? null);
  const level = limitLevel(topics.length, MAX_TOPICS);
  const connected = active !== null;
  const dirty = connected && active.join(",") !== topics.join(",");

  function add() {
    if (addError || !candidate) return;
    setTopics(plan.next);
    setNotice(plan.replaced.length ? `Topik “${candidate}” menggantikan ${plan.replaced.length} topik record karena sudah mencakupnya.` : null);
    setRecordId("");
  }

  function addAll() {
    const res = planAddMany(topics, targets.map((c) => c.name), MAX_TOPICS);
    setTopics(res.next);
    setNotice(res.skipped.length ? `${res.added.length} collection ditambahkan; ${res.skipped.length} tidak muat di batas ${MAX_TOPICS} topik.` : res.added.length ? `${res.added.length} collection ditambahkan.` : null);
  }

  return (
    <section aria-labelledby="rt-sub-title" className="rounded-lg border border-border bg-surface">
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2.5">
        <h2 id="rt-sub-title" className="text-sm font-semibold">
          Langganan
        </h2>
        <span className="text-xs text-fg-muted">Koneksi SSE nyata dengan sesi admin (superuser menerima semua event).</span>
        <Badge tone={level === "full" ? "danger" : level === "near" ? "accent" : "neutral"} className="ml-auto font-mono">
          {topics.length}/{MAX_TOPICS} topik
        </Badge>
      </div>

      <div className="space-y-3 p-3">
        <div className="grid gap-2 sm:grid-cols-[1fr_auto_1fr_auto]">
          <div>
            <label htmlFor="rt-col" className="mb-1 block text-xs font-medium text-fg-muted">
              Collection
            </label>
            <select id="rt-col" value={colName} onChange={(e) => setColName(e.target.value)} className="h-8 w-full rounded-md border border-border bg-surface px-2 font-mono text-[13px]">
              {targets.map((c) => (
                <option key={c.id} value={c.name}>
                  {c.name}
                </option>
              ))}
            </select>
          </div>
          <div>
            <span className="mb-1 block text-xs font-medium text-fg-muted">Cakupan</span>
            <div className="inline-flex rounded-md border border-border p-0.5 text-xs" role="group" aria-label="Cakupan topik">
              {(["collection", "record"] as const).map((v) => (
                <button key={v} type="button" aria-pressed={scope === v} onClick={() => setScope(v)} className={cn("rounded-sm px-2.5 py-1", scope === v ? "bg-sidebar text-white" : "text-fg-muted hover:text-fg")}>
                  {v === "collection" ? "Semua record" : "Satu record"}
                </button>
              ))}
            </div>
          </div>
          <div>
            <label htmlFor="rt-rec" className="mb-1 block text-xs font-medium text-fg-muted">
              Id record
            </label>
            <Input id="rt-rec" value={recordId} onChange={(e) => setRecordId(e.target.value)} disabled={scope !== "record"} placeholder="uuid" className="h-8 font-mono" />
          </div>
          <div className="flex items-end gap-1.5">
            <Button onClick={add} disabled={!!addError || !candidate}>
              <Plus aria-hidden="true" />
              Tambah
            </Button>
          </div>
        </div>
        {addError && <p className="text-xs text-danger">{addError}</p>}
        {notice && (
          <p role="status" className="rounded-md bg-surface-muted px-2.5 py-1.5 text-xs text-fg-muted">
            {notice}
          </p>
        )}

        <div className="flex flex-wrap items-center gap-1.5">
          {topics.length === 0 ? <span className="text-xs text-fg-muted">Belum ada topik.</span> : null}
          {topics.map((t) => (
            <span key={t} className="inline-flex items-center gap-1 rounded-md border border-border bg-surface-muted px-2 py-1 font-mono text-xs">
              {t}
              <button type="button" onClick={() => setTopics(topics.filter((x) => x !== t))} className="rounded-sm text-fg-muted hover:text-danger" aria-label={`Hapus topik ${t}`}>
                <X className="size-3" aria-hidden="true" />
              </button>
            </span>
          ))}
          <button type="button" onClick={addAll} className="text-xs text-primary underline underline-offset-2">
            + semua collection
          </button>
          {topics.length > 0 && (
            <button type="button" onClick={() => setTopics([])} className="ml-auto inline-flex items-center gap-1 text-xs text-fg-muted hover:text-fg">
              <Trash2 className="size-3" aria-hidden="true" />
              Kosongkan
            </button>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {connected ? (
            <>
              <Button variant="danger" onClick={onDisconnect}>
                <Plug aria-hidden="true" />
                Putuskan
              </Button>
              {dirty && (
                <Button variant="primary" onClick={() => onConnect(topics)} disabled={topics.length === 0}>
                  <PlugZap aria-hidden="true" />
                  Terapkan topik baru
                </Button>
              )}
            </>
          ) : (
            <Button variant="primary" onClick={() => onConnect(topics)} disabled={topics.length === 0 || busy}>
              {busy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <PlugZap aria-hidden="true" />}
              Hubungkan
            </Button>
          )}
          <p className="text-xs text-fg-muted">Topik “posts” mencakup semua record; “posts/&lt;id&gt;” hanya satu record dan dilepas setelah record dihapus.</p>
        </div>
      </div>
    </section>
  );
}
