import { useCallback, useEffect, useRef, useState } from "react";
import type { CollectionRecord } from "@/data/types";
import { api, buildUrl, refreshAccessToken } from "@/lib/http";
import { getAccessToken, getSession } from "@/lib/sessionStore";
import { applyFeedEvent, BACKGROUND_RETRY_MS, backoffMs, dismissDeleted, emptyFeed, initialSse, POLL_MS, RETRY_LIMIT, topicCollection, type FeedState, type RealtimeEvent, type SseState } from "@/lib/realtime";

// Klien SSE admin UI: EventSource ke GET /api/realtime?topics=… dengan token admin di query
// (internal/api/realtime.go, site/id/reference/realtime-sse.md). Sambung ulang dengan Last-Event-ID + jitter,
// fallback polling REST setelah beberapa kali gagal, dan penanganan event reset/disconnect.

export interface RtError {
  message: string;
  /** Kode server: realtime_topic_limit, realtime_hidden_rule, realtime_anon_limit, … */
  code?: string;
  limit?: number;
}

export interface RealtimeStream {
  sse: SseState;
  feed: FeedState;
  /** Galat yang tidak bisa dipulihkan dengan sambung ulang (topik salah, batas, 403/404). */
  error: RtError | null;
  /** Pemberitahuan tidak fatal: reset, disconnect dengan alasan. */
  notice: string | null;
  /** Id klien dari event `connect`. */
  clientId: string | null;
  retryNow: () => void;
  clear: () => void;
  dismiss: (key?: string) => void;
}

const jitter = (ms: number) => Math.round(ms * (0.75 + Math.random() * 0.5));

/** Token masih berlaku ≥ 30 dtk? Bila tidak, tukar lewat refresh sebelum membuka stream baru. */
async function freshToken(): Promise<string | null> {
  const s = getSession();
  if (!s) return getAccessToken();
  if (new Date(s.expiresAt).getTime() - Date.now() < 30_000) return refreshAccessToken();
  return getAccessToken();
}

/** Alasan non-200 untuk EventSource (yang tidak membuka statusnya): satu fetch pendek lalu dibatalkan. */
async function probe(url: string): Promise<{ status: number; error?: RtError; retryAfter?: number } | null> {
  const ctrl = new AbortController();
  try {
    const res = await fetch(url, { signal: ctrl.signal, headers: { Accept: "text/event-stream" } });
    if (res.ok) {
      ctrl.abort();
      return { status: res.status };
    }
    let body: { message?: string; data?: { code?: string; limit?: number } } = {};
    try {
      body = await res.json();
    } catch {
      // bukan JSON
    }
    const ra = Number(res.headers.get("Retry-After"));
    return { status: res.status, retryAfter: Number.isFinite(ra) && ra > 0 ? ra : undefined, error: { message: body.message ?? `Server menolak langganan (${res.status}).`, code: body.data?.code, limit: body.data?.limit } };
  } catch {
    return null;
  }
}

/** Isi `data:` frame SSE; id event ada di baris `id:` (MessageEvent.lastEventId), bukan di isi. */
interface WireEvent {
  action: "create" | "update" | "delete";
  collection: string;
  record: Record<string, unknown>;
  /** Tidak dikirim server saat ini; dipakai bila ada. */
  at?: string;
  recordId?: string;
  replay?: boolean;
}

function toEvent(w: WireEvent, lastEventId: string): RealtimeEvent {
  const id = Number(lastEventId);
  const rec = w.record ?? {};
  return {
    outboxId: Number.isFinite(id) && lastEventId !== "" ? id : Date.now(),
    at: w.at && !Number.isNaN(Date.parse(w.at)) ? w.at : new Date().toISOString(),
    collection: w.collection,
    recordId: w.recordId ?? (typeof rec.id === "string" ? rec.id : ""),
    action: w.action,
    data: rec,
    via: w.replay ? "replay" : undefined,
  };
}

/**
 * Berlangganan `topics` (null/kosong = tidak tersambung). Feed memakai dedup berdasarkan id event
 * dan versi record, jadi replay setelah sambung ulang tidak menggandakan data.
 */
export function useRealtimeStream(topics: string[] | null): RealtimeStream {
  const [sse, setSse] = useState<SseState>(initialSse);
  const [feed, setFeed] = useState<FeedState>(emptyFeed);
  const [error, setError] = useState<RtError | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [clientId, setClientId] = useState<string | null>(null);
  const [nonce, setNonce] = useState(0);
  const lastId = useRef(0);
  const topicsKey = topics && topics.length ? topics.join(",") : "";

  useEffect(() => {
    if (!topicsKey) {
      setSse(initialSse);
      setClientId(null);
      return;
    }
    let stopped = false;
    let es: EventSource | null = null;
    let timer: number | undefined;
    let pollTimer: number | undefined;
    let attempt = 0;
    const names = [...new Set(topicsKey.split(",").map(topicCollection))];

    setError(null);
    setNotice(null);
    setSse({ status: "connecting", attempt: 0, retryAt: null, downSince: null });

    const clearTimers = () => {
      window.clearTimeout(timer);
      window.clearInterval(pollTimer);
    };

    const apply = (ev: RealtimeEvent, source: "live" | "replay" | "polling") => {
      lastId.current = Math.max(lastId.current, ev.outboxId);
      setFeed((f) => applyFeedEvent(f, ev, source));
    };

    /** Polling REST: record terbaru tiap collection (tidak mendeteksi hapus; itu hanya lewat SSE). */
    const poll = async () => {
      for (const name of names) {
        try {
          const r = await api.get<{ items: CollectionRecord[] }>(`/api/collections/${encodeURIComponent(name)}/records`, { query: { perPage: 20, sort: "-updated_at" } });
          for (const rec of [...r.items].reverse()) {
            const t = Date.parse(String(rec.updated_at ?? rec.created_at ?? ""));
            apply({ outboxId: Number.isFinite(t) ? t : Date.now(), at: new Date().toISOString(), collection: name, recordId: rec.id, action: "update", data: rec, via: "polling" }, "polling");
          }
        } catch {
          // dicoba lagi pada putaran berikutnya
        }
      }
    };

    const scheduleReconnect = (hintMs?: number) => {
      if (stopped) return;
      attempt += 1;
      const down = new Date().toISOString();
      const polling = attempt >= RETRY_LIMIT;
      const wait = hintMs ?? (polling ? BACKGROUND_RETRY_MS : jitter(backoffMs(attempt)));
      setSse((s) => ({ status: polling ? "polling" : "reconnecting", attempt, retryAt: Date.now() + wait, downSince: s.downSince ?? down }));
      if (polling && !pollTimer) {
        void poll();
        pollTimer = window.setInterval(poll, POLL_MS);
      }
      window.clearTimeout(timer);
      timer = window.setTimeout(open, wait);
    };

    async function open() {
      if (stopped) return;
      es?.close();
      const token = await freshToken().catch(() => null);
      if (stopped) return;
      const url = buildUrl("/api/realtime", { topics: topicsKey, token: token ?? undefined, lastEventId: lastId.current || undefined });
      es = new EventSource(url);
      es.addEventListener("connect", (m) => {
        attempt = 0;
        window.clearInterval(pollTimer);
        pollTimer = undefined;
        try {
          setClientId((JSON.parse((m as MessageEvent).data) as { clientId?: string }).clientId ?? null);
        } catch {
          setClientId(null);
        }
        setSse({ status: "connected", attempt: 0, retryAt: null, downSince: null });
      });
      for (const name of names) {
        es.addEventListener(name, (m) => {
          try {
            const w = JSON.parse((m as MessageEvent).data) as WireEvent;
            apply(toEvent(w, (m as MessageEvent).lastEventId), w.replay ? "replay" : "live");
          } catch {
            // event rusak diabaikan
          }
        });
      }
      es.addEventListener("reset", () => {
        setNotice("Sebagian event sudah dibersihkan server (reset): data yang ditampilkan mungkin tidak lengkap, muat ulang datanya.");
      });
      es.addEventListener("disconnect", (m) => {
        let reason = "";
        try {
          reason = (JSON.parse((m as MessageEvent).data) as { reason?: string }).reason ?? "";
        } catch {
          // tanpa alasan
        }
        es?.close();
        if (reason === "session_revoked") {
          setSse({ status: "idle", attempt: 0, retryAt: null, downSince: null });
          setError({ message: "Sesi admin dicabut, jadi stream dihentikan.", code: "session_revoked" });
          return;
        }
        if (reason === "record_deleted") {
          setSse({ status: "idle", attempt: 0, retryAt: null, downSince: null });
          setNotice("Record yang dilanggan sudah dihapus; stream ditutup server.");
          return;
        }
        // token_expired: ambil token baru lalu sambung dengan Last-Event-ID; slow/shutdown: sambung ulang dengan jeda.
        setNotice(reason ? `Server memutus stream (${reason}); menyambung ulang…` : null);
        scheduleReconnect(reason === "token_expired" ? 0 : undefined);
      });
      es.onerror = () => {
        es?.close();
        if (stopped) return;
        void (async () => {
          const p = await probe(url);
          if (stopped) return;
          if (p && p.status === 401) {
            // Token habis: tukar lewat refresh lalu coba lagi; gagal berulang = sesi berakhir.
            if (attempt === 0) await refreshAccessToken().catch(() => null);
            return scheduleReconnect(0);
          }
          if (p && !p.error && p.status === 200) return scheduleReconnect();
          if (p?.error && p.status !== 429 && p.status < 500) {
            setSse({ status: "idle", attempt: 0, retryAt: null, downSince: null });
            setError(p.error);
            return;
          }
          scheduleReconnect(p?.retryAfter ? p.retryAfter * 1000 : undefined);
        })();
      };
    }

    void open();
    return () => {
      stopped = true;
      es?.close();
      clearTimers();
    };
  }, [topicsKey, nonce]);

  const retryNow = useCallback(() => setNonce((n) => n + 1), []);
  const clear = useCallback(() => {
    lastId.current = 0;
    setFeed(emptyFeed);
  }, []);
  const dismiss = useCallback((key?: string) => setFeed((f) => dismissDeleted(f, key)), []);
  return { sse, feed, error, notice, clientId, retryNow, clear, dismiss };
}

/** Pratinjau rule view per topik: apakah pemanggil menerima event record/collection ini (rules/simulate). */
export interface ViewPreview {
  status: number;
  summary: string;
}

export function previewTopicAccess(collectionId: string, topic: string, caller: { kind: "anon" | "superuser" }, signal?: AbortSignal): Promise<ViewPreview> {
  const [, recordId] = topic.split("/");
  return api.post<ViewPreview>(`/api/admin/collections/${encodeURIComponent(collectionId)}/rules/simulate`, { op: recordId ? "view" : "list", caller, recordId: recordId || undefined }, { signal });
}
