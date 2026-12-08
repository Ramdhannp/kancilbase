import type { Collection, CollectionRecord } from "@/data/types";
import { evalRule, parseRule } from "@/lib/ruleEval";
import type { AuthContext, RealtimeAction, RealtimeConnection, RealtimeEvent } from "@/data/realtime";

/** Kunci kelompok fan-out: koneksi dengan kunci sama berbagi satu evaluasi rule view. */
export function authKey(a: AuthContext): string {
  if (a.kind === "anon") return "anon";
  if (a.kind === "superuser") return "superuser";
  return `${a.collection}:${a.recordId}`;
}

export function authLabel(a: AuthContext): string {
  if (a.kind === "anon") return "anonim";
  if (a.kind === "superuser") return `superuser (${a.email})`;
  return `${a.collection}:${a.recordId}`;
}

/** Collection dari topik "posts" atau "posts/<id>". */
export function topicCollection(topic: string): string {
  return topic.split("/")[0];
}

export function matchesTopic(topic: string, ev: Pick<RealtimeEvent, "collection" | "recordId">): boolean {
  const [col, id] = topic.split("/");
  return col === ev.collection && (!id || id === ev.recordId);
}

export interface AuthGroup {
  key: string;
  auth: AuthContext;
  connections: RealtimeConnection[];
}

export function groupByAuth(conns: RealtimeConnection[]): AuthGroup[] {
  const map = new Map<string, AuthGroup>();
  for (const c of conns) {
    const key = authKey(c.auth);
    const g = map.get(key) ?? { key, auth: c.auth, connections: [] };
    g.connections.push(c);
    map.set(key, g);
  }
  return [...map.values()];
}

/** Event per menit dalam jendela `minutes` terakhir. */
export function eventsPerMinute(events: RealtimeEvent[], now: Date, minutes = 5): number {
  const from = now.getTime() - minutes * 60_000;
  const n = events.filter((e) => new Date(e.at).getTime() >= from).length;
  return Math.round((n / minutes) * 10) / 10;
}

/** "23 mnt", "1 jam 52 mnt" — lama sejak `iso`. */
export function durationSince(iso: string, now: Date): string {
  const s = Math.max(0, Math.round((now.getTime() - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s} dtk`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} mnt`;
  return `${Math.floor(m / 60)} jam ${m % 60} mnt`;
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


export type Subscriber = { kind: "anon" } | { kind: "user"; record: CollectionRecord } | { kind: "superuser" };

export function shortId(id: string): string {
  return id.length > 10 ? `${id.slice(0, 4)}…${id.slice(-2)}` : id;
}

export function subscriberAuth(s: Subscriber, superuserEmail: string): AuthContext {
  if (s.kind === "anon") return { kind: "anon" };
  if (s.kind === "superuser") return { kind: "superuser", email: superuserEmail };
  return { kind: "record", collection: "users", recordId: shortId(s.record.id) };
}

export interface TopicAccess {
  /** all = semua event lolos; some = sebagian record; none = tidak ada; locked = rule view null. */
  kind: "all" | "some" | "none" | "locked" | "invalid";
  passing: number;
  total: number;
  text: string;
}

/**
 * Perkiraan event yang akan diterima: rule view dievaluasi terhadap record yang ada sekarang,
 * sama seperti fan-out mengevaluasinya per kelompok konteks auth.
 */
export function topicAccess(collections: Collection[], topic: string, s: Subscriber): TopicAccess {
  const [name, id] = topic.split("/");
  const col = collections.find((c) => c.name === name);
  if (!col) return { kind: "invalid", passing: 0, total: 0, text: `Collection ${name} tidak ada; server menolak topik ini (400).` };
  const records = id ? col.records.filter((r) => r.id === id) : col.records;
  if (id && records.length === 0) return { kind: "invalid", passing: 0, total: 0, text: "Record tidak ditemukan; topik tetap sah tapi tidak akan pernah menerima event." };
  if (s.kind === "superuser") return { kind: "all", passing: records.length, total: records.length, text: "Superuser menerima semua event tanpa evaluasi rule." };
  const rule = col.rules.view;
  if (rule === null) return { kind: "locked", passing: 0, total: records.length, text: "Rule view terkunci (hanya superuser): event tidak dikirim ke koneksi ini." };
  let ast;
  try {
    ast = parseRule(rule);
  } catch {
    return { kind: "invalid", passing: 0, total: records.length, text: "Rule view tidak valid; event ditahan sampai rule diperbaiki." };
  }
  const auth = s.kind === "user" ? s.record : null;
  const passing = records.filter((r) => {
    try {
      return evalRule(ast, { collections, collection: col, record: r, auth });
    } catch {
      return false;
    }
  }).length;
  const kind = passing === records.length ? "all" : passing === 0 ? "none" : "some";
  const text =
    kind === "all"
      ? `Rule view ${rule === "@public" ? "publik" : "lolos"}: semua event ${id ? "record ini" : "collection ini"} diterima.`
      : kind === "none"
        ? `Rule view “${rule}” tidak lolos${auth ? "" : " tanpa login"}: event disaring.`
        : `Rule view “${rule}”: hanya ${passing} dari ${records.length} record lolos, event record lain disaring.`;
  return { kind, passing, total: records.length, text };
}

/** Apakah event dikirim ke subscriber ini (rule view dievaluasi pada snapshot event). */
export function receivesEvent(collections: Collection[], ev: Pick<RealtimeEvent, "collection" | "data">, s: Subscriber): boolean {
  if (s.kind === "superuser") return true;
  const col = collections.find((c) => c.name === ev.collection);
  if (!col || col.rules.view === null) return false;
  try {
    return evalRule(parseRule(col.rules.view), { collections, collection: col, record: ev.data as CollectionRecord, auth: s.kind === "user" ? s.record : null });
  } catch {
    return false;
  }
}

export function subscribeSnippet(topics: string[], s: Subscriber, baseUrl: string): { curl: string; sdk: string } {
  const q = encodeURIComponent(topics.join(",")).replace(/%2C/g, ",").replace(/%2F/g, "/");
  const auth = s.kind === "anon" ? "" : ' \\\n  -H "Authorization: Bearer $TOKEN"';
  const curl = `curl -N "${baseUrl}/api/realtime?topics=${q}"${auth}`;
  const lines = topics.map((t) => {
    const [col, id] = t.split("/");
    return `kb.collection("${col}").subscribe("${id ?? "*"}", (e) => {\n  console.log(e.action, e.record)\n})`;
  });
  const login = s.kind === "user" ? `await kb.collection("users").authWithPassword(email, password)\n\n` : s.kind === "superuser" ? `await kb.admins.authWithPassword(email, password)\n\n` : "";
  return { curl, sdk: `${login}${lines.join("\n\n")}` };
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

/** Konteks auth koneksi → subscriber untuk evaluasi rule (record auth tiruan cukup berisi id). */
export function subscriberFromAuth(a: AuthContext, collections: Collection[]): Subscriber {
  if (a.kind === "anon") return { kind: "anon" };
  if (a.kind === "superuser") return { kind: "superuser" };
  const col = collections.find((c) => c.name === a.collection);
  const record = col?.records.find((r) => shortId(r.id) === a.recordId) ?? { id: a.recordId };
  return { kind: "user", record };
}

export interface AccessDecision {
  ok: boolean;
  reason: string;
}

/** Apakah pemilik konteks auth ini boleh melihat event (rule view pada snapshot), plus alasannya. */
export function eventAccess(collections: Collection[], ev: Pick<RealtimeEvent, "collection" | "data">, s: Subscriber): AccessDecision {
  if (s.kind === "superuser") return { ok: true, reason: "Superuser melewati rule." };
  const col = collections.find((c) => c.name === ev.collection);
  if (!col) return { ok: false, reason: `Collection ${ev.collection} tidak dikenal.` };
  const rule = col.rules.view;
  if (rule === null) return { ok: false, reason: "Rule view terkunci: hanya superuser." };
  if (rule.trim() === "@public") return { ok: true, reason: "Rule view publik." };
  const ok = receivesEvent(collections, ev, s);
  const who = s.kind === "anon" ? "tanpa login" : "untuk pengguna ini";
  return { ok, reason: ok ? `Rule view “${rule}” lolos ${who}.` : `Rule view “${rule}” tidak lolos ${who}.` };
}

export interface GroupDecision extends AccessDecision {
  key: string;
  auth: AuthContext;
  connections: number;
}

/** Keputusan fan-out per kelompok konteks auth untuk koneksi yang berlangganan topik event ini. */
export function groupDecisions(collections: Collection[], ev: RealtimeEvent, conns: RealtimeConnection[]): GroupDecision[] {
  const subscribed = conns.filter((c) => c.topics.some((t) => matchesTopic(t, ev)));
  return groupByAuth(subscribed).map((g) => ({
    key: g.key,
    auth: g.auth,
    connections: g.connections.length,
    ...eventAccess(collections, ev, subscriberFromAuth(g.auth, collections)),
  }));
}

/** Field hidden collection ini; serializer membuangnya sebelum snapshot masuk outbox. */
export function hiddenFields(collections: Collection[], collection: string): string[] {
  return collections.find((c) => c.name === collection)?.fields.filter((f) => f.hidden).map((f) => f.name) ?? [];
}

export function sanitizeSnapshot(collections: Collection[], collection: string, data: Record<string, unknown>): Record<string, unknown> {
  const hidden = new Set(hiddenFields(collections, collection));
  return Object.fromEntries(Object.entries(data).filter(([k]) => !hidden.has(k)));
}

// ---- Status koneksi SSE admin UI (putus & sambung ulang) ----

export type SseStatus = "connected" | "reconnecting" | "polling";
/** Kondisi jaringan tiruan: down = semua request gagal; sse-blocked = HTTP biasa jalan, stream SSE diputus proxy. */
export type NetworkSim = "up" | "down" | "sse-blocked";

export interface SseState {
  status: SseStatus;
  /** Percobaan sambung ulang yang sudah gagal berturut-turut. */
  attempt: number;
  /** Waktu (jam browser, ms) percobaan berikutnya; null bila tersambung. */
  retryAt: number | null;
  /** Waktu (jam mock) koneksi terputus. */
  downSince: string | null;
  network: NetworkSim;
}

/** Setelah sekian kali gagal, klien beralih ke polling REST sambil tetap mencoba SSE di latar. */
export const RETRY_LIMIT = 5;
export const POLL_MS = 10_000;
export const BACKGROUND_RETRY_MS = 30_000;

export const initialSse: SseState = { status: "connected", attempt: 0, retryAt: null, downSince: null, network: "up" };

/** Backoff eksponensial: 1, 2, 4, 8, 16 dtk, maksimal 30 dtk. */
export function backoffMs(attempt: number): number {
  return Math.min(30_000, 1000 * 2 ** Math.max(0, attempt - 1));
}

/** Hasil satu percobaan sambung ulang pada jam browser `at`. */
export function retryOutcome(s: SseState, at: number): SseState {
  if (s.network === "up") return { ...s, status: "connected", attempt: 0, retryAt: null, downSince: null };
  const attempt = s.attempt + 1;
  if (attempt >= RETRY_LIMIT) return { ...s, status: "polling", attempt, retryAt: at + BACKGROUND_RETRY_MS };
  return { ...s, status: s.status === "polling" ? "polling" : "reconnecting", attempt, retryAt: at + backoffMs(attempt + 1) };
}
