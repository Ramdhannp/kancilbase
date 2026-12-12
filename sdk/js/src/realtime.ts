import type { RecordOf } from "./collection.js";
import type { KancilBase } from "./client.js";
import { KancilError } from "./errors.js";
import { SSEParser, type SSEMessage } from "./sse.js";

export type RealtimeAction = "create" | "update" | "delete";

/** Satu perubahan record. `id` = id event (baris `id:` SSE, id outbox server); `replay: true` = dikirim ulang setelah sambung ulang. */
export interface RealtimeEvent<T = Record<string, unknown>> {
  id: number;
  action: RealtimeAction;
  collection: string;
  record: RecordOf<T>;
  replay: boolean;
}

export type RealtimeStatus = "idle" | "connecting" | "connected" | "reconnecting" | "error";
export type Unsubscribe = () => void;

export interface SubscribeOptions {
  /**
   * Galat yang tidak bisa dipulihkan dengan menyambung ulang: 400 (topik salah / `realtime_topic_limit`), 401, 403
   * (`realtime_hidden_rule`), 404, atau sesi dicabut (`reason === "session_revoked"`). Koneksi berhenti sampai ada
   * langganan baru, login/logout, atau `pb.realtime.reconnect()`.
   */
  onError?(error: KancilError): void;
  /**
   * Server tidak bisa memutar ulang semua event yang terlewat (sudah dibersihkan dari outbox): muat ulang datamu.
   * Tidak dipanggil untuk langganan yang baru dibuat pada koneksi itu.
   */
  onReset?(): void;
}

export interface RealtimeOptions {
  /** `"auto"` (bawaan): `EventSource` bila ada (peramban), selain itu fetch stream (Node, Deno, Bun, React Native). */
  transport?: "auto" | "eventsource" | "fetch";
  /** Implementasi `EventSource` (mis. paket `eventsource` di Node). Bawaan: `globalThis.EventSource`. */
  EventSource?: new (url: string) => EventSourceLike;
}

/** Subset `EventSource` yang dipakai SDK. */
export interface EventSourceLike {
  addEventListener(type: string, listener: (e: { data: string; lastEventId: string }) => void): void;
  onerror: ((e: unknown) => void) | null;
  close(): void;
}

interface Sub {
  topic: string;
  cb: (e: RealtimeEvent<never>) => void;
  o: SubscribeOptions;
  /** Event `replay` diabaikan selama nomor koneksi ≤ nilai ini: langganan baru tidak boleh menerima event lama. */
  skipReplayUntil: number;
}

interface Conn {
  close(): void;
}

const RESERVED = new Set(["connect", "reset", "disconnect"]);
const DEFAULT_RETRY_MS = 3000;
const MAX_BACKOFF_MS = 30_000;
const DEFAULT_HEARTBEAT_MS = 30_000;

const identityOf = (s: { collection: string; record: Record<string, unknown> } | null): string => (s ? `${s.collection}/${String(s.record.id)}` : "");
const jitter = (ms: number) => Math.round(ms * (0.75 + Math.random() * 0.5));

function reportUncaught(e: unknown): void {
  const g = globalThis as { reportError?: (e: unknown) => void };
  if (g.reportError) g.reportError(e);
  else setTimeout(() => { throw e; }, 0);
}

/**
 * Realtime lewat SSE (`GET /api/realtime`, site/id/reference/realtime-sse.md). Satu koneksi melayani semua topik
 * (`<collection>` atau `<collection>/<id>`); koneksi dibuka ulang saat daftar topik berubah.
 */
export class RealtimeService {
  private subs = new Map<number, Sub>();
  private nextId = 0;
  private statusValue: RealtimeStatus = "idle";
  private statusListeners = new Set<(s: RealtimeStatus, e?: KancilError) => void>();

  private conn: Conn | null = null;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private syncQueued = false;
  private generation = 0;
  private connectedTopics = "";
  private connectSeq = 0;
  private lastEventId = 0;
  private attempt = 0;
  private retryHint = DEFAULT_RETRY_MS;
  private heartbeatMs = DEFAULT_HEARTBEAT_MS;
  private identity = "";
  private fatal: KancilError | null = null;
  private authListening = false;

  constructor(
    private readonly client: KancilBase,
    private readonly opts: RealtimeOptions = {},
  ) {}

  get status(): RealtimeStatus {
    return this.statusValue;
  }

  /** Pantau status koneksi. `error` menyertai status `"error"`. Mengembalikan fungsi berhenti. */
  onStatus(fn: (status: RealtimeStatus, error?: KancilError) => void): Unsubscribe {
    this.statusListeners.add(fn);
    return () => this.statusListeners.delete(fn);
  }

  /**
   * Berlangganan `topic`: nama collection (semua perubahan) atau `collection/<id>` (satu record). Mengembalikan fungsi
   * berhenti. Koneksi dibuka secara asinkron; beberapa `subscribe` dalam satu tick berbagi satu koneksi.
   */
  subscribe<T = Record<string, unknown>>(topic: string, cb: (e: RealtimeEvent<T>) => void, o: SubscribeOptions = {}): Unsubscribe {
    if (typeof topic !== "string" || !/^[^/\s,]+(\/[^/\s,]+)?$/.test(topic)) {
      throw new TypeError(`Topik tidak valid: ${JSON.stringify(topic)}. Pakai "collection" atau "collection/<id>".`);
    }
    const id = ++this.nextId;
    // Sudah ikut koneksi yang hidup: tidak ada yang terlewat. Selain itu koneksi berikutnya yang memuatnya akan memutar ulang
    // event lama dari id terakhir, dan langganan baru tidak boleh menerimanya.
    const joinsLive = this.statusValue === "connected" && !!this.conn && this.connectedTopics.split(",").includes(topic);
    this.subs.set(id, { topic, cb: cb as Sub["cb"], o, skipReplayUntil: joinsLive ? 0 : this.connectSeq + 1 });
    this.listenAuth();
    this.queueSync();
    return () => {
      if (this.subs.delete(id)) this.queueSync();
    };
  }

  /** Hapus semua langganan dan tutup koneksi. */
  unsubscribeAll(): void {
    this.subs.clear();
    this.queueSync();
  }

  /** Buka ulang koneksi sekarang (mis. setelah galat fatal yang sudah kamu perbaiki). Tanpa langganan tidak berbuat apa-apa. */
  reconnect(): void {
    this.fatal = null;
    if (this.subs.size) this.open(0);
  }

  // ---- siklus koneksi -------------------------------------------------------------------------

  private topicKey(): string {
    return [...new Set([...this.subs.values()].map((s) => s.topic))].sort().join(",");
  }

  private queueSync(): void {
    if (this.syncQueued) return;
    this.syncQueued = true;
    void Promise.resolve().then(() => {
      this.syncQueued = false;
      const key = this.topicKey();
      if (!key) return this.stop();
      if (key === this.connectedTopics && (this.conn || this.timer || this.fatal)) return;
      this.fatal = null; // topik berubah: beri kesempatan baru
      this.open(0);
    });
  }

  private stop(): void {
    this.generation++;
    this.closeConn();
    clearTimeout(this.timer);
    this.timer = undefined;
    this.connectedTopics = "";
    this.lastEventId = 0;
    this.attempt = 0;
    this.fatal = null;
    this.setStatus("idle");
  }

  private closeConn(): void {
    const c = this.conn;
    this.conn = null;
    c?.close();
  }

  private setStatus(s: RealtimeStatus, e?: KancilError): void {
    this.statusValue = s;
    for (const fn of [...this.statusListeners]) fn(s, e);
  }

  private listenAuth(): void {
    if (this.authListening) return;
    this.authListening = true;
    this.client.authStore.onChange((st) => {
      // Refresh token (identitas sama) tidak perlu menyambung ulang; login/logout/ganti akun perlu: hak akses berubah.
      const next = identityOf(st);
      if (next === this.identity || !this.subs.size) return;
      this.identity = next;
      this.lastEventId = 0;
      this.fatal = null;
      this.open(0);
    });
  }

  private open(delay: number): void {
    const gen = ++this.generation;
    this.closeConn();
    clearTimeout(this.timer);
    this.connectedTopics = this.topicKey();
    this.setStatus(this.attempt > 0 ? "reconnecting" : "connecting");
    if (delay > 0) this.timer = setTimeout(() => ((this.timer = undefined), void this.connect(gen)), delay);
    else {
      this.timer = undefined;
      void this.connect(gen);
    }
  }

  private async connect(gen: number): Promise<void> {
    const topics = this.connectedTopics;
    const auth = await this.client.freshAuth();
    if (gen !== this.generation) return;
    this.identity = identityOf(auth);
    const h: Handlers = {
      alive: () => gen === this.generation,
      connect: (d) => this.onConnect(d),
      retry: (ms) => (this.retryHint = Math.min(Math.max(ms, 500), 60_000)),
      end: (err) => this.onEnd(gen, err),
    };
    const ES = this.opts.EventSource ?? (globalThis as { EventSource?: RealtimeOptions["EventSource"] }).EventSource;
    const useES = this.opts.transport === "eventsource" || (this.opts.transport !== "fetch" && !!ES);
    if (useES && !ES) return this.fail(gen, new KancilError({ status: 0, message: "EventSource tidak tersedia; pakai transport fetch atau berikan opsi realtime.EventSource." }), true);
    this.conn = useES ? this.openEventSource(ES!, topics, auth?.token, h) : this.openFetch(topics, h);
  }

  // ---- transport: fetch stream ----------------------------------------------------------------

  private openFetch(topics: string, h: Handlers): Conn {
    const ctl = new AbortController();
    let reader: ReadableStreamDefaultReader<Uint8Array> | undefined;
    let watchdog: ReturnType<typeof setTimeout> | undefined;
    let closed = false;
    const close = () => {
      closed = true;
      clearTimeout(watchdog);
      ctl.abort();
      void reader?.cancel().catch(() => undefined);
    };
    const arm = () => {
      clearTimeout(watchdog);
      // Server mengirim ": ping" tiap heartbeat; sunyi jauh lebih lama = koneksi mati tanpa diberi tahu.
      watchdog = setTimeout(() => {
        if (closed) return;
        close();
        if (h.alive()) h.end(new KancilError({ status: 0, message: "Koneksi realtime tidak aktif (tanpa heartbeat)." }));
      }, Math.max(this.heartbeatMs * 2.5, 15_000));
    };
    const headers: Record<string, string> = { Accept: "text/event-stream" };
    if (this.lastEventId > 0) headers["Last-Event-ID"] = String(this.lastEventId);
    void (async () => {
      try {
        const res = await this.client.sendRaw("/api/realtime", { query: { topics }, headers, signal: ctl.signal });
        if (closed || !res.body) return closed ? undefined : h.end(new KancilError({ status: 0, message: "Server tidak mengirim stream." }));
        reader = res.body.getReader();
        arm();
        const dec = new TextDecoder();
        const p = new SSEParser({ onMessage: (m) => closed || !h.alive() || this.route(m, h), onRetry: h.retry });
        for (;;) {
          const { value, done } = await reader.read();
          if (done || closed) break;
          arm();
          p.push(dec.decode(value, { stream: true }));
        }
        if (!closed) {
          close();
          h.end(null); // stream selesai tanpa `disconnect`: putus
        }
      } catch (e) {
        if (closed) return;
        close();
        h.end(e instanceof KancilError ? e : new KancilError({ status: 0, message: "Koneksi realtime terputus.", cause: e }));
      }
    })();
    return { close };
  }

  // ---- transport: EventSource -----------------------------------------------------------------

  private openEventSource(ES: NonNullable<RealtimeOptions["EventSource"]>, topics: string, token: string | undefined, h: Handlers): Conn {
    // EventSource tidak bisa mengirim header: token dan Last-Event-ID lewat query (server menerima keduanya).
    const url = this.client.url("/api/realtime", { topics, token, lastEventId: this.lastEventId || undefined });
    const es = new ES(url);
    let closed = false;
    const close = () => {
      closed = true;
      es.close();
    };
    const feed = (event: string) => (e: { data: string; lastEventId: string }) => {
      if (!closed && h.alive()) this.route({ event, data: e.data, id: e.lastEventId || undefined }, h);
    };
    for (const name of new Set(topics.split(",").map((t) => t.split("/")[0]!))) if (!RESERVED.has(name)) es.addEventListener(name, feed(name));
    for (const name of RESERVED) es.addEventListener(name, feed(name));
    es.onerror = () => {
      if (closed) return;
      close();
      // EventSource menyembunyikan status HTTP: periksa dengan satu fetch pendek untuk membedakan 401/403/404 dari putus biasa.
      void this.client
        .sendRaw("/api/realtime", { query: { topics }, headers: { Accept: "text/event-stream" } })
        .then((res) => {
          void res.body?.cancel().catch(() => undefined);
          if (h.alive()) h.end(null);
        })
        .catch((e: unknown) => h.alive() && h.end(e instanceof KancilError ? e : null));
    };
    return { close };
  }

  // ---- pesan ----------------------------------------------------------------------------------

  private route(m: SSEMessage, h: Handlers): void {
    switch (m.event) {
      case "connect":
        return h.connect(m.data);
      case "reset":
        return this.onReset();
      case "disconnect":
        return this.onDisconnect(m.data);
      default:
        return this.onRecord(m);
    }
  }

  private onConnect(data: string): void {
    this.connectSeq++;
    this.attempt = 0;
    try {
      const hb = Number((JSON.parse(data) as { heartbeatMs?: unknown }).heartbeatMs);
      if (Number.isFinite(hb) && hb > 0) this.heartbeatMs = hb;
    } catch {
      // abaikan
    }
    this.setStatus("connected");
  }

  private onReset(): void {
    // Klien diminta memuat ulang datanya; sambung ulang berikutnya tidak perlu memutar ulang dari id lama (akan reset lagi).
    this.lastEventId = 0;
    for (const s of [...this.subs.values()]) if (this.connectSeq > s.skipReplayUntil) this.call(() => s.o.onReset?.());
  }

  private onRecord(m: SSEMessage): void {
    let d: { action?: unknown; collection?: unknown; record?: unknown; replay?: unknown };
    try {
      d = JSON.parse(m.data) as typeof d;
    } catch {
      return;
    }
    const rec = d.record as Record<string, unknown> | undefined;
    if ((d.action !== "create" && d.action !== "update" && d.action !== "delete") || typeof d.collection !== "string" || !rec || typeof rec !== "object") return;
    // Id event ada di baris `id:` SSE, bukan di `data:`.
    const id = m.id !== undefined && /^\d+$/.test(m.id) ? Number(m.id) : 0;
    if (id > this.lastEventId) this.lastEventId = id;
    const ev: RealtimeEvent = { id, action: d.action, collection: d.collection, record: rec as RecordOf<Record<string, unknown>>, replay: d.replay === true };
    const recordTopic = `${ev.collection}/${String(rec.id)}`;
    for (const s of [...this.subs.values()]) {
      if (s.topic !== ev.collection && s.topic !== recordTopic) continue;
      if (ev.replay && this.connectSeq <= s.skipReplayUntil) continue;
      this.call(() => s.cb(ev as RealtimeEvent<never>));
    }
    if (ev.action === "delete") {
      // Server melepas topik record yang dihapus: samakan, supaya sambung ulang tidak meminta topik yang sudah tidak ada (404).
      for (const [k, s] of this.subs) if (s.topic === recordTopic) this.subs.delete(k);
      if (!this.subs.size) this.queueSync();
    }
  }

  private onDisconnect(data: string): void {
    let reason = "";
    try {
      reason = String((JSON.parse(data) as { reason?: unknown }).reason ?? "");
    } catch {
      // tanpa alasan
    }
    const gen = this.generation;
    this.closeConn();
    switch (reason) {
      case "token_expired":
        // Token berakhir tepat saat stream ditutup: ambil token baru (freshAuth di connect) dan lanjut dari id terakhir.
        return this.open(0);
      case "session_revoked":
        return this.fail(gen, new KancilError({ status: 401, message: "Sesi dicabut, stream realtime dihentikan.", data: { reason: "session_revoked", code: "session_revoked" } }), true);
      case "record_deleted":
        this.attempt = 0;
        if (!this.subs.size) return this.stop();
        return this.open(0);
      default:
        return this.backoff(gen); // slow, shutdown, atau alasan lain
    }
  }

  private onEnd(gen: number, err: KancilError | null): void {
    if (gen !== this.generation) return;
    this.closeConn();
    if (err && err.status >= 400 && err.status < 500 && err.status !== 408 && err.status !== 429) return this.fail(gen, err, true);
    this.backoff(gen, err?.retryAfter);
  }

  private backoff(gen: number, retryAfter?: number): void {
    if (gen !== this.generation) return;
    this.attempt++;
    const exp = Math.min(this.retryHint * 2 ** Math.min(this.attempt - 1, 5), MAX_BACKOFF_MS);
    const wait = retryAfter ? Math.round(retryAfter * 1000 * (1 + Math.random() * 0.25)) : jitter(exp);
    this.open(wait);
  }

  /** Galat yang tidak pulih sendiri: hentikan koneksi dan beri tahu semua langganan. */
  private fail(gen: number, err: KancilError, fatal: boolean): void {
    if (gen !== this.generation) return;
    this.generation++;
    this.closeConn();
    clearTimeout(this.timer);
    this.timer = undefined;
    if (fatal) this.fatal = err;
    this.setStatus("error", err);
    for (const s of [...this.subs.values()]) this.call(() => s.o.onError?.(err));
  }

  private call(fn: () => void): void {
    try {
      fn();
    } catch (e) {
      reportUncaught(e); // callback pemakai yang melempar tidak boleh mematikan stream atau langganan lain
    }
  }
}

interface Handlers {
  alive(): boolean;
  connect(data: string): void;
  retry(ms: number): void;
  /** Koneksi berakhir: `null` = putus biasa; `KancilError` = respons non-2xx atau galat jaringan. */
  end(err: KancilError | null): void;
}
