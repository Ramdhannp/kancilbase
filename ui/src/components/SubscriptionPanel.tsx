import { useMemo, useState } from "react";
import { lockedSuffix } from "@/lib/lock";
import { AlertTriangle, CheckCircle2, CircleSlash, Lock, Plus, Plug, PlugZap, X } from "lucide-react";
import type { Collection } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/CopyButton";
import { BASE_URL } from "@/lib/api";
import { recordLabel } from "@/lib/records";
import { subscribeSnippet, topicAccess, type Subscriber, type TopicAccess } from "@/lib/realtime";
import { cn } from "@/lib/utils";

const ACCESS_ICON: Record<TopicAccess["kind"], { icon: typeof CheckCircle2; className: string }> = {
  all: { icon: CheckCircle2, className: "text-primary" },
  some: { icon: AlertTriangle, className: "text-accent" },
  none: { icon: CircleSlash, className: "text-danger" },
  locked: { icon: Lock, className: "text-danger" },
  invalid: { icon: AlertTriangle, className: "text-danger" },
};

interface SubscriptionPanelProps {
  collections: Collection[];
  maxTopics: number;
  /** Koneksi uji yang sedang tersambung (null bila belum). */
  connectedId: string | null;
  received: number;
  onConnect: (subscriber: Subscriber, topics: string[]) => void;
  onDisconnect: () => void;
}

export function SubscriptionPanel({ collections, maxTopics, connectedId, received, onConnect, onDisconnect }: SubscriptionPanelProps) {
  // Collection view tidak menghasilkan event (tidak ada INSERT/UPDATE/DELETE langsung).
  const targets = collections.filter((c) => c.type !== "view" && !c.name.startsWith("_"));
  const users = collections.find((c) => c.name === "users")?.records ?? [];

  const [who, setWho] = useState("anon");
  const [colName, setColName] = useState(targets.find((c) => c.name === "posts")?.name ?? targets[0]?.name ?? "");
  const [scope, setScope] = useState<"collection" | "record">("collection");
  const [recordId, setRecordId] = useState("");
  const [topics, setTopics] = useState<string[]>(["posts"]);
  const [snippet, setSnippet] = useState<"curl" | "sdk">("sdk");

  const subscriber: Subscriber = useMemo(() => {
    if (who === "anon") return { kind: "anon" };
    if (who === "superuser") return { kind: "superuser" };
    const record = users.find((u) => u.id === who);
    return record ? { kind: "user", record } : { kind: "anon" };
  }, [who, users]);

  const col = targets.find((c) => c.name === colName);
  const records = col?.records ?? [];
  const candidate = scope === "collection" ? colName : recordId ? `${colName}/${recordId}` : "";
  const full = topics.length >= maxTopics;
  const duplicate = candidate !== "" && topics.includes(candidate);
  const covered = scope === "record" && topics.includes(colName);
  const addError = !candidate
    ? scope === "record"
      ? "Pilih record dulu."
      : null
    : duplicate
      ? "Topik ini sudah ada."
      : full
        ? `Batas ${maxTopics} topik per koneksi tercapai; server menolak topik berikutnya.`
        : null;

  function add() {
    if (addError || !candidate) return;
    // Topik collection mencakup semua record-nya: topik record yang sama jadi berlebihan.
    setTopics((ts) => (scope === "collection" ? [...ts.filter((t) => t.split("/")[0] !== colName), candidate] : [...ts, candidate]));
  }

  const connected = connectedId !== null;
  const code = subscribeSnippet(topics.length ? topics : ["posts"], subscriber, BASE_URL);

  return (
    <section aria-labelledby="rt-sub-title" className="rounded-lg border border-border bg-surface">
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2.5">
        <h2 id="rt-sub-title" className="text-sm font-semibold">
          Panel langganan
        </h2>
        <span className="text-xs text-fg-muted">Coba berlangganan collection atau satu record sebagai pengguna tertentu.</span>
        {connected && (
          <Badge tone="primary" className="ml-auto font-mono">
            {connectedId} · {received} event diterima
          </Badge>
        )}
      </div>

      <div className="grid gap-4 p-3 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <div className="space-y-3 text-xs">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1">
              <span className="font-medium">Berlangganan sebagai</span>
              <select
                value={who}
                onChange={(e) => setWho(e.target.value)}
                disabled={connected}
                className="h-8 w-full rounded-md border border-border bg-surface px-2 text-[13px] disabled:opacity-60"
              >
                <option value="anon">Anonim (tanpa token)</option>
                <optgroup label="users">
                  {users.slice(0, 8).map((u) => (
                    <option key={u.id} value={u.id}>
                      {recordLabel(u)}
                    </option>
                  ))}
                </optgroup>
                <option value="superuser">Superuser</option>
              </select>
            </label>
            <label className="space-y-1">
              <span className="font-medium">Collection</span>
              <select
                value={colName}
                onChange={(e) => {
                  setColName(e.target.value);
                  setRecordId("");
                }}
                className="h-8 w-full rounded-md border border-border bg-surface px-2 font-mono text-[13px]"
              >
                {targets.map((c) => (
                  <option key={c.id} value={c.name}>
                    {c.name}
                    {lockedSuffix(c, "view")}
                  </option>
                ))}
              </select>
            </label>
          </div>

          <fieldset className="space-y-1.5">
            <legend className="font-medium">Cakupan</legend>
            <div className="flex flex-wrap gap-3">
              {(
                [
                  ["collection", "Semua record", `topik “${colName}”`],
                  ["record", "Satu record", `topik “${colName}/<id>”`],
                ] as const
              ).map(([value, label, hint]) => (
                <label key={value} className="flex items-center gap-1.5">
                  <input type="radio" name="rt-scope" value={value} checked={scope === value} onChange={() => setScope(value)} className="accent-primary" />
                  {label} <span className="font-mono text-fg-muted">{hint}</span>
                </label>
              ))}
            </div>
            {scope === "record" && (
              <select
                value={recordId}
                onChange={(e) => setRecordId(e.target.value)}
                aria-label="Record"
                className="h-8 w-full rounded-md border border-border bg-surface px-2 text-[13px]"
              >
                <option value="">Pilih record…</option>
                {records.slice(0, 30).map((r) => (
                  <option key={r.id} value={r.id}>
                    {recordLabel(r)} — {r.id.slice(0, 8)}
                  </option>
                ))}
              </select>
            )}
            {covered && <p className="text-fg-muted">Topik “{colName}” sudah mencakup record ini; topik record tidak menambah event.</p>}
          </fieldset>

          <div className="flex items-center gap-2">
            <Button size="sm" onClick={add} disabled={!!addError || !candidate}>
              <Plus aria-hidden="true" />
              Tambah topik
            </Button>
            {addError && candidate && <span className="text-danger">{addError}</span>}
            <span className={cn("ml-auto font-mono", full ? "text-danger" : "text-fg-muted")}>
              {topics.length}/{maxTopics} topik
            </span>
          </div>

          <ul className="divide-y divide-border rounded-md border border-border" aria-label="Topik langganan">
            {topics.length === 0 && <li className="px-3 py-4 text-center text-fg-muted">Belum ada topik.</li>}
            {topics.map((t) => {
              const access = topicAccess(collections, t, subscriber);
              const { icon: Icon, className } = ACCESS_ICON[access.kind];
              return (
                <li key={t} className="flex items-start gap-2 px-3 py-2">
                  <Icon className={cn("mt-px size-3.5 shrink-0", className)} aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-mono font-medium">{t}</p>
                    <p className="text-fg-muted">{access.text}</p>
                  </div>
                  <button
                    type="button"
                    onClick={() => setTopics((ts) => ts.filter((x) => x !== t))}
                    className="rounded p-0.5 text-fg-muted hover:bg-surface-muted hover:text-fg"
                    aria-label={`Hapus topik ${t}`}
                  >
                    <X className="size-3.5" />
                  </button>
                </li>
              );
            })}
          </ul>

          {connected ? (
            <Button size="sm" variant="outline" onClick={onDisconnect}>
              <Plug aria-hidden="true" />
              Putuskan koneksi uji
            </Button>
          ) : (
            <Button size="sm" variant="primary" onClick={() => onConnect(subscriber, topics)} disabled={topics.length === 0}>
              <PlugZap aria-hidden="true" />
              Hubungkan koneksi uji
            </Button>
          )}
          {connected && <p className="text-fg-muted">Ubah topik lalu hubungkan ulang: topik dikirim sekali saat koneksi SSE dibuka.</p>}
        </div>

        <div className="min-w-0 space-y-2">
          <div className="flex items-center gap-1" role="tablist" aria-label="Contoh kode">
            {(
              [
                ["sdk", "JS SDK"],
                ["curl", "curl"],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                role="tab"
                aria-selected={snippet === id}
                onClick={() => setSnippet(id)}
                className={cn("rounded-md px-2.5 py-1 text-xs font-medium", snippet === id ? "bg-fg text-surface" : "text-fg-muted hover:bg-surface-muted")}
              >
                {label}
              </button>
            ))}
            <CopyButton text={code[snippet]} className="ml-auto" />
          </div>
          <pre className="max-h-80 overflow-auto rounded-md bg-sidebar p-3 font-mono text-[12px] leading-relaxed text-sidebar-text">{code[snippet]}</pre>
          <p className="text-xs text-fg-muted">
            Event berbentuk <span className="font-mono">{"{ action, record }"}</span>; field hidden seperti <span className="font-mono">password_hash</span> tidak pernah ikut.
            EventSource menyambung ulang sendiri bila koneksi putus, dan heartbeat menjaga koneksi tetap hidup di balik proxy.
          </p>
        </div>
      </div>
    </section>
  );
}
