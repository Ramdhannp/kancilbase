// Logika klien Realtime: batas topik, feed tanpa duplikat, dan status koneksi SSE admin UI.
export type RealtimeAction = "create" | "update" | "delete";

export interface RealtimeEvent {
  /** Id baris _realtime_outbox (id event SSE). */
  outboxId: number;
  at: string;
  collection: string;
  recordId: string;
  action: RealtimeAction;
  /** Snapshot dari outbox (field hidden sudah disaring server); untuk delete: isi terakhir sebelum dihapus. */
  data: Record<string, unknown>;
  /** Diterima setelah koneksi pulih: dikirim ulang lewat Last-Event-ID, atau diambil lewat polling. */
  via?: "replay" | "polling";
}


/** Collection dari topik "posts" atau "posts/<id>". */
export function topicCollection(topic: string): string {
  return topic.split("/")[0];
}

// ---- Panel langganan ----

export type LimitLevel = "ok" | "near" | "full";

/** Mendekati batas mulai 80% dari batas topik per koneksi. */
export function limitLevel(count: number, max: number): LimitLevel {
  if (count >= max) return "full";
  return count >= Math.ceil(max * 0.8) ? "near" : "ok";
}

export interface AddPlan {
  next: string[];
  /** Topik record yang digantikan oleh topik collection yang ditambahkan. */
  replaced: string[];
  error?: string;
}

/**
 * Menambah satu topik. Topik collection ("posts") sudah mencakup semua topik recordnya
 * ("posts/<id>"), jadi yang terakhir digantikan: ini membebaskan slot, sehingga penambahan
 * tetap boleh walau jumlah topik sudah di batas selama hasil akhirnya muat.
 */
export function planAddTopic(topics: string[], candidate: string, max: number): AddPlan {
  if (!candidate) return { next: topics, replaced: [] };
  if (topics.includes(candidate)) return { next: topics, replaced: [], error: "Topik ini sudah ada." };
  const replaced = candidate.includes("/") ? [] : topics.filter((t) => t.startsWith(`${candidate}/`));
  const next = [...topics.filter((t) => !replaced.includes(t)), candidate];
  if (next.length > max) return { next: topics, replaced: [], error: `Batas ${max} topik per koneksi tercapai; server menolak topik berikutnya.` };
  return { next, replaced };
}

/** Menambah banyak collection sekaligus; yang tidak muat dilaporkan, bukan dibuang diam-diam. */
export function planAddMany(topics: string[], candidates: string[], max: number): { next: string[]; added: string[]; skipped: string[] } {
  let cur = topics;
  const added: string[] = [];
  const skipped: string[] = [];
  for (const c of candidates) {
    if (cur.includes(c)) continue;
    const plan = planAddTopic(cur, c, max);
    if (plan.error) skipped.push(c);
    else {
      cur = plan.next;
      added.push(c);
    }
  }
  return { next: cur, added, skipped };
}


export function shortId(id: string): string {
  return id.length > 10 ? `${id.slice(0, 4)}…${id.slice(-2)}` : id;
}

// ---- Feed klien tanpa duplikat ----

export type FeedOutcome = "applied" | "duplicate" | "stale";

export interface FeedItem {
  key: string;
  collection: string;
  recordId: string;
  data: Record<string, unknown>;
  /** Outbox id event terakhir yang diterapkan ke record ini. */
  version: number;
  action: RealtimeAction;
  at: string;
  /** Record sudah dihapus; `data` adalah snapshot terakhir dari outbox (diambil sebelum DELETE). */
  deleted?: boolean;
}

export interface FeedLogEntry {
  outboxId: number;
  at: string;
  key: string;
  action: RealtimeAction;
  outcome: FeedOutcome;
  /** Dikirim ulang (reconnect dengan Last-Event-ID) atau datang terlambat dari instance lain. */
  source: "live" | "replay" | "late" | "polling";
}

export interface FeedState {
  items: FeedItem[];
  /** Outbox id yang sudah diproses; dibatasi agar memori klien tetap kecil. */
  seen: number[];
  /** Versi terakhir per record, termasuk record yang sudah dihapus (supaya tidak "hidup lagi"). */
  versions: Record<string, number>;
  lastEventId: number;
  counts: Record<FeedOutcome, number>;
  log: FeedLogEntry[];
  received: RealtimeEvent[];
}

const SEEN_LIMIT = 500;
const LOG_LIMIT = 40;

export const emptyFeed: FeedState = {
  items: [],
  seen: [],
  versions: {},
  lastEventId: 0,
  counts: { applied: 0, duplicate: 0, stale: 0 },
  log: [],
  received: [],
};

/**
 * Terapkan satu event SSE ke state klien. Event dengan outbox id yang sudah pernah dilihat
 * dilewati (duplikat dari reconnect atau dua instance); event yang lebih lama dari versi record
 * saat ini dilewati (datang tidak berurutan), sehingga update lama tidak menimpa data baru.
 */
export function applyFeedEvent(state: FeedState, ev: RealtimeEvent, source: FeedLogEntry["source"] = "live"): FeedState {
  const key = `${ev.collection}/${ev.recordId}`;
  const current = state.versions[key];
  const outcome: FeedOutcome = state.seen.includes(ev.outboxId) ? "duplicate" : current !== undefined && current > ev.outboxId ? "stale" : "applied";
  const entry: FeedLogEntry = { outboxId: ev.outboxId, at: ev.at, key, action: ev.action, outcome, source };
  const next: FeedState = {
    ...state,
    counts: { ...state.counts, [outcome]: state.counts[outcome] + 1 },
    log: [entry, ...state.log].slice(0, LOG_LIMIT),
  };
  if (outcome === "duplicate") return next;
  next.seen = [...state.seen, ev.outboxId].slice(-SEEN_LIMIT);
  next.lastEventId = Math.max(state.lastEventId, ev.outboxId);
  if (outcome === "stale") return next;
  next.versions = { ...state.versions, [key]: ev.outboxId };
  next.received = [ev, ...state.received].slice(0, 20);
  const rest = state.items.filter((i) => i.key !== key);
  // Record yang dihapus tetap tampil dengan data terakhirnya sampai pengguna menutupnya.
  next.items = [
    { key, collection: ev.collection, recordId: ev.recordId, data: ev.data, version: ev.outboxId, action: ev.action, at: ev.at, deleted: ev.action === "delete" || undefined },
    ...rest,
  ];
  return next;
}

/** Tutup record yang sudah dihapus dari feed (versinya tetap diingat agar event lama tidak menghidupkannya). */
export function dismissDeleted(state: FeedState, key?: string): FeedState {
  return { ...state, items: state.items.filter((i) => !i.deleted || (key !== undefined && i.key !== key)) };
}

/** Ringkasan isi record satu baris, tanpa id. */
export function recordPreview(data: Record<string, unknown>, max = 3): string {
  return Object.entries(data)
    .filter(([k]) => k !== "id")
    .slice(0, max)
    .map(([k, v]) => `${k}: ${typeof v === "string" ? v : JSON.stringify(v)}`)
    .join(" · ");
}

// ---- Penyaringan tampilan sesuai akses ----

// ---- Status koneksi SSE admin UI (putus & sambung ulang) ----

export type SseStatus = "idle" | "connecting" | "connected" | "reconnecting" | "polling";

export interface SseState {
  status: SseStatus;
  /** Percobaan sambung ulang yang sudah gagal berturut-turut. */
  attempt: number;
  /** Waktu (jam browser, ms) percobaan berikutnya; null bila tersambung atau tidak aktif. */
  retryAt: number | null;
  /** ISO waktu koneksi terputus; null bila tersambung. */
  downSince: string | null;
}

/** Setelah sekian kali gagal, klien beralih ke polling REST sambil tetap mencoba SSE di latar. */
export const RETRY_LIMIT = 5;
export const POLL_MS = 10_000;
export const BACKGROUND_RETRY_MS = 30_000;

export const initialSse: SseState = { status: "idle", attempt: 0, retryAt: null, downSince: null };

/** Backoff eksponensial: 1, 2, 4, 8, 16 dtk, maksimal 30 dtk (ditambah jitter oleh pemanggil). */
export function backoffMs(attempt: number): number {
  return Math.min(30_000, 1000 * 2 ** Math.max(0, attempt - 1));
}
