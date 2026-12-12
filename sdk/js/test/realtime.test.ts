import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { KancilBase, MemoryAuthStore, type EventSourceLike, type KancilError, type RealtimeEvent } from "../src/index.js";
import { authResponse, json, sse, sseServer } from "./helpers.js";

const flush = (ms = 0) => vi.advanceTimersByTimeAsync(ms);
const post = (id: string, extra: Record<string, unknown> = {}) => ({ id, title: `t-${id}`, ...extra });

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(Math, "random").mockReturnValue(0.5); // jitter = 1.0
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function setup(opts: Parameters<typeof sseServer>[0] = {}, store?: MemoryAuthStore) {
  const srv = sseServer(opts);
  const pb = new KancilBase("http://x", { fetch: srv.f, authStore: store, realtime: { transport: "fetch" } });
  return { ...srv, pb };
}

describe("realtime: koneksi dan event", () => {
  it("satu koneksi untuk beberapa topik dalam satu tick; topik terurut; header Accept SSE; event dibagi per topik", async () => {
    const { pb, conns } = setup();
    const all: RealtimeEvent[] = [];
    const one: RealtimeEvent[] = [];
    const other: RealtimeEvent[] = [];
    pb.realtime.subscribe("posts", (e) => all.push(e));
    pb.realtime.subscribe("posts/p1", (e) => one.push(e));
    pb.collection("comments").subscribe("*", (e) => other.push(e));
    expect(pb.realtime.status).toBe("idle");
    await flush();
    expect(conns.length).toBe(1);
    const c = conns[0]!;
    expect(c.topics).toBe("comments,posts,posts/p1");
    expect(c.headers.Accept).toBe("text/event-stream");
    expect(pb.realtime.status).toBe("connecting");
    c.connect();
    await flush();
    expect(pb.realtime.status).toBe("connected");
    c.push(sse.event(10, "posts", "create", post("p1")) + sse.event(11, "posts", "update", post("p2")) + sse.event(12, "comments", "create", { id: "c1" }));
    await flush();
    expect(all.map((e) => [e.id, e.action, e.record.id])).toEqual([[10, "create", "p1"], [11, "update", "p2"]]);
    expect(one.map((e) => e.record.id)).toEqual(["p1"]);
    expect(other.map((e) => [e.id, e.collection])).toEqual([[12, "comments"]]);
    expect(all[0]).toMatchObject({ collection: "posts", replay: false, record: { title: "t-p1" } });
  });

  it("id event diambil dari baris id: SSE, bukan dari data; Authorization dari sesi", async () => {
    const store = new MemoryAuthStore();
    store.set(authResponse());
    const { pb, conns } = setup({}, store);
    const got: RealtimeEvent[] = [];
    pb.realtime.subscribe("posts", (e) => got.push(e));
    await flush();
    expect(conns[0]!.headers.Authorization).toBe(`Bearer ${store.get()!.token}`);
    conns[0]!.connect();
    conns[0]!.push('id: 77\nevent: posts\ndata: {"action":"update","collection":"posts","record":{"id":"p1"}}\n\n');
    await flush();
    expect(got[0]?.id).toBe(77);
  });

  it("event rusak/asing diabaikan; error di callback tidak mematikan langganan lain", async () => {
    const { pb, conns } = setup();
    const errors: unknown[] = [];
    vi.stubGlobal("reportError", (e: unknown) => errors.push(e));
    const got: string[] = [];
    pb.realtime.subscribe("posts", () => { throw new Error("bug pemakai"); });
    pb.realtime.subscribe("posts", (e) => got.push(e.record.id));
    await flush();
    const c = conns[0]!;
    c.connect();
    c.push("event: posts\ndata: {bukan json\n\n" + 'event: posts\ndata: {"action":"aneh","collection":"posts","record":{"id":"x"}}\n\n' + sse.event(1, "posts", "create", post("ok")));
    await flush();
    expect(got).toEqual(["ok"]);
    expect((errors[0] as Error).message).toBe("bug pemakai");
    vi.unstubAllGlobals();
  });

  it("topik tidak valid melempar TypeError saat subscribe", () => {
    const { pb } = setup();
    for (const t of ["", "a/b/c", "a b", "a,b", "/x"]) expect(() => pb.realtime.subscribe(t, () => undefined), t).toThrow(TypeError);
  });
});

describe("realtime: perubahan daftar topik", () => {
  it("tambah/hapus topik → sambung ulang dengan topik baru + Last-Event-ID; hapus semua → tutup koneksi dan lupakan id", async () => {
    const { pb, conns } = setup();
    const a: RealtimeEvent[] = [];
    pb.realtime.subscribe("posts", (e) => a.push(e));
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.event(5, "posts", "create", post("p1")));
    await flush();

    const offB = pb.realtime.subscribe("comments", () => undefined);
    await flush();
    expect(conns.length).toBe(2);
    expect(conns[0]!.cancelled).toBe(true);
    expect(conns[1]!.topics).toBe("comments,posts");
    expect(conns[1]!.lastEventId).toBe("5");

    offB();
    await flush();
    expect(conns.length).toBe(3);
    expect(conns[2]!.topics).toBe("posts");
    expect(conns[2]!.lastEventId).toBe("5");

    pb.realtime.unsubscribeAll();
    await flush();
    expect(conns[2]!.cancelled).toBe(true);
    expect(pb.realtime.status).toBe("idle");
    pb.realtime.subscribe("posts", () => undefined);
    await flush();
    expect(conns[3]!.lastEventId).toBeUndefined(); // sesi baru: tanpa replay
  });

  it("subscribe+unsubscribe dalam satu tick tidak membuka koneksi; topik sama dua kali dihitung sekali; unsubscribe ganda aman", async () => {
    const { pb, conns } = setup();
    pb.realtime.subscribe("posts", () => undefined)();
    await flush();
    expect(conns.length).toBe(0);
    const off1 = pb.realtime.subscribe("posts", () => undefined);
    const off2 = pb.realtime.subscribe("posts", () => undefined);
    await flush();
    expect(conns.length).toBe(1);
    expect(conns[0]!.topics).toBe("posts");
    off1();
    off1();
    await flush();
    expect(conns.length).toBe(1); // masih ada satu pelanggan "posts": topik tidak berubah
    off2();
    await flush();
    expect(conns[0]!.cancelled).toBe(true);
  });

  it("langganan baru tidak menerima event replay lama; langganan lama tetap menerimanya", async () => {
    const { pb, conns } = setup();
    const old: RealtimeEvent[] = [];
    const fresh: RealtimeEvent[] = [];
    pb.realtime.subscribe("posts", (e) => old.push(e));
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.event(1, "posts", "create", post("p1")));
    await flush();
    pb.realtime.subscribe("posts/p1", (e) => fresh.push(e)); // topik baru → koneksi dibuka ulang dengan Last-Event-ID
    const joinedLive: number[] = [];
    pb.realtime.subscribe("posts", (e) => joinedLive.push(e.id)); // topik yang sudah ada di koneksi hidup: tidak ada yang terlewat
    await flush();
    const c = conns[1]!;
    c.connect();
    c.push(sse.event(2, "posts", "update", post("p1"), true) + sse.event(3, "posts", "update", post("p1")));
    await flush();
    expect(old.map((e) => [e.id, e.replay])).toEqual([[1, false], [2, true], [3, false]]);
    expect(fresh.map((e) => [e.id, e.replay])).toEqual([[3, false]]);
    expect(joinedLive).toEqual([2, 3]); // ikut koneksi hidup: replay di sambung ulang berikutnya sah untuknya
    // sambung ulang berikutnya: langganan baru kini menerima replay juga
    c.end();
    await flush(1000);
    conns[2]!.connect();
    conns[2]!.push(sse.event(4, "posts", "update", post("p1"), true));
    await flush();
    expect(fresh.map((e) => e.id)).toEqual([3, 4]);
  });
});

describe("realtime: sambung ulang, replay, reset", () => {
  it("putus tanpa disconnect → sambung ulang dengan Last-Event-ID dan jeda retry server; replay diterima; backoff naik, reset saat connect", async () => {
    const { pb, conns } = setup();
    const got: RealtimeEvent[] = [];
    const statuses: string[] = [];
    pb.realtime.onStatus((s) => statuses.push(s));
    pb.realtime.subscribe("posts", (e) => got.push(e));
    await flush();
    conns[0]!.connect(); // retry: 1000
    conns[0]!.push(sse.event(9, "posts", "create", post("a")));
    await flush();
    conns[0]!.end();
    await flush(999);
    expect(conns.length).toBe(1);
    await flush(1);
    expect(conns.length).toBe(2);
    expect(conns[1]!.lastEventId).toBe("9");
    expect(pb.realtime.status).toBe("reconnecting");

    conns[1]!.fail(new TypeError("network error")); // gagal sebelum connect → backoff ×2
    await flush(1999);
    expect(conns.length).toBe(2);
    await flush(1);
    expect(conns.length).toBe(3);
    conns[2]!.connect();
    conns[2]!.push(sse.event(10, "posts", "update", post("a"), true));
    await flush();
    expect(got.map((e) => [e.id, e.replay])).toEqual([[9, false], [10, true]]);
    expect(pb.realtime.status).toBe("connected");

    conns[2]!.end(); // sukses sebelumnya → backoff kembali ke dasar
    await flush(1000);
    expect(conns.length).toBe(4);
    expect(statuses).toContain("reconnecting");
  });

  it("reset: onReset dipanggil (kecuali langganan baru), id dilupakan sehingga sambung ulang berikutnya tidak reset lagi", async () => {
    const { pb, conns } = setup();
    const resets: string[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onReset: () => resets.push("lama") });
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.event(3, "posts", "create", post("a")));
    await flush();
    pb.realtime.subscribe("comments", () => undefined, { onReset: () => resets.push("baru") });
    await flush();
    conns[1]!.connect();
    conns[1]!.push(sse.event(4, "posts", "update", post("a"), true) + sse.reset());
    await flush();
    expect(resets).toEqual(["lama"]);
    conns[1]!.end();
    await flush(1000);
    expect(conns[2]!.lastEventId).toBeUndefined();
  });

  it("id terbesar yang dipakai (id tidak selalu berurutan)", async () => {
    const { pb, conns } = setup();
    pb.realtime.subscribe("posts", () => undefined);
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.event(12, "posts", "create", post("a")) + sse.event(11, "posts", "create", post("b")));
    await flush();
    conns[0]!.end();
    await flush(1000);
    expect(conns[1]!.lastEventId).toBe("12");
  });

  it("disconnect token_expired → sambung ulang segera dengan token baru dari refresh + Last-Event-ID", async () => {
    const store = new MemoryAuthStore();
    const first = authResponse({ expiresAt: new Date(Date.now() + 5 * 60_000).toISOString() });
    const next = authResponse();
    store.set(first);
    const { pb, conns } = setup({ other: (url) => (url.endsWith("/auth-refresh") ? json(200, next) : json(404, {})) }, store);
    pb.realtime.subscribe("posts", () => undefined);
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.event(8, "posts", "create", post("a")));
    await flush();
    vi.setSystemTime(Date.now() + 5 * 60_000 + 1000); // access token habis
    conns[0]!.push(sse.disconnect("token_expired"));
    await flush();
    expect(conns.length).toBe(2);
    expect(conns[1]!.headers.Authorization).toBe(`Bearer ${next.token}`);
    expect(conns[1]!.lastEventId).toBe("8");
  });

  it.each(["slow", "shutdown"])("disconnect %s → sambung ulang dengan jeda (bukan segera)", async (reason) => {
    const { pb, conns } = setup();
    pb.realtime.subscribe("posts", () => undefined);
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.disconnect(reason));
    await flush(500);
    expect(conns.length).toBe(1);
    await flush(600);
    expect(conns.length).toBe(2);
  });

  it("429 dengan Retry-After → menunggu sesuai Retry-After sebelum mencoba lagi", async () => {
    const { pb, conns } = setup({ respond: (_c, n) => (n === 1 ? json(429, { code: 429, message: "batas anonim", data: { code: "realtime_anon_limit" } }, { "Retry-After": "30" }) : undefined) });
    const errs: KancilError[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onError: (e) => errs.push(e) });
    await flush();
    expect(conns.length).toBe(1);
    await flush(30_000);
    expect(conns.length).toBe(1); // Retry-After 30 dtk + jitter 0–25% (random=0.5 → 33,75 dtk)
    await flush(4_000);
    expect(conns.length).toBe(2);
    expect(errs).toEqual([]); // 429 sementara, bukan galat fatal
  });

  it("5xx → terus mencoba dengan backoff eksponensial yang dibatasi 30 dtk, lalu tersambung dan backoff kembali", async () => {
    const { pb, conns } = setup({ respond: (_c, n) => (n < 9 ? json(503, { code: 503, message: "x", data: {} }) : undefined) });
    pb.realtime.subscribe("posts", () => undefined);
    await flush();
    const at: number[] = [Date.now()];
    let seen = conns.length;
    for (let t = 0; t < 400_000 && conns.length < 9; t += 500) {
      await flush(500);
      if (conns.length > seen) { seen = conns.length; at.push(Date.now()); }
    }
    expect(conns.length).toBe(9);
    const gaps = at.slice(1).map((v, i) => Math.round((v - at[i]!) / 1000));
    expect(gaps.slice(0, 5)).toEqual([3, 6, 12, 24, 30]); // dasar 3 dtk (tanpa retry hint) ×2, dibatasi 30
    expect(Math.max(...gaps)).toBeLessThanOrEqual(30);
    conns[8]!.connect();
    await flush();
    expect(pb.realtime.status).toBe("connected");
  });

  it("watchdog: tanpa byte sama sekali > 2,5× heartbeat → dianggap mati dan disambung ulang; ping menunda watchdog", async () => {
    const { pb, conns } = setup();
    pb.realtime.subscribe("posts", () => undefined);
    await flush();
    conns[0]!.connect(20_000); // watchdog 50 dtk
    await flush(40_000);
    conns[0]!.push(": ping\n\n");
    await flush(40_000);
    expect(conns.length).toBe(1); // ping di detik 40 → masih hidup di detik 80
    await flush(11_000);
    expect(conns[0]!.cancelled).toBe(true);
    await flush(1000);
    expect(conns.length).toBe(2);
  });
});

describe("realtime: galat fatal", () => {
  async function fatal(status: number, data: Record<string, unknown>, message = "galat") {
    const { pb, conns } = setup({ respond: () => json(status, { code: status, message, data }) });
    const errs: KancilError[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onError: (e) => errs.push(e) });
    const statuses: string[] = [];
    pb.realtime.onStatus((s) => statuses.push(s));
    await flush();
    await flush(120_000);
    return { pb, conns, errs, statuses };
  }

  it.each([
    [400, { code: "realtime_topic_limit", limit: 25 }],
    [403, { code: "realtime_hidden_rule", fields: ["secret"] }],
    [404, {}],
    [401, {}],
  ])("%i → onError sekali, status error, tidak menyambung ulang", async (status, data) => {
    const { conns, errs, pb, statuses } = await fatal(status, data);
    expect(conns.length).toBe(1);
    expect(errs.length).toBe(1);
    expect(errs[0]).toMatchObject({ status, data });
    expect(pb.realtime.status).toBe("error");
    expect(statuses).toEqual(["connecting", "error"]);
  });

  it("401 dengan sesi: sendRaw me-refresh sekali; refresh ditolak → sesi dihapus dan onError 401", async () => {
    const store = new MemoryAuthStore();
    store.set(authResponse());
    const { pb, conns } = setup({
      respond: () => json(401, { code: 401, message: "Token kedaluwarsa.", data: { reason: "expired" } }),
      other: (url) => (url.endsWith("/auth-refresh") ? json(401, { code: 401, message: "revoked", data: { reason: "revoked" } }) : json(404, {})),
    }, store);
    const errs: KancilError[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onError: (e) => errs.push(e) });
    await flush(60_000);
    expect(errs.length).toBe(1);
    expect(errs[0]!.status).toBe(401);
    expect(store.get()).toBeNull();
    // Sesi hilang = identitas berubah → satu percobaan lagi sebagai anonim (juga 401 → fatal); tidak ada loop.
    expect(conns.length).toBe(2);
    expect(conns[1]!.headers.Authorization).toBeUndefined();
  });

  it("401 lalu refresh berhasil → koneksi berikutnya memakai token baru dan tersambung", async () => {
    const store = new MemoryAuthStore();
    const stale = authResponse();
    const next = authResponse();
    store.set(stale);
    const { pb, conns } = setup({
      respond: (c) => (c.headers.Authorization === `Bearer ${stale.token}` ? json(401, { code: 401, message: "kedaluwarsa", data: {} }) : undefined),
      other: (url) => (url.endsWith("/auth-refresh") ? json(200, next) : json(404, {})),
    }, store);
    pb.realtime.subscribe("posts", () => undefined);
    await flush();
    expect(conns.length).toBe(2);
    conns[1]!.connect();
    await flush();
    expect(pb.realtime.status).toBe("connected");
    expect(conns[1]!.headers.Authorization).toBe(`Bearer ${next.token}`);
  });

  it("setelah galat fatal: login (identitas berubah) / langganan baru / reconnect() mencoba lagi", async () => {
    const store = new MemoryAuthStore();
    const { pb, conns } = setup({ respond: (_c, n) => (n === 1 ? json(401, { code: 401, message: "Topik “posts” butuh login.", data: {} }) : undefined) }, store);
    const errs: KancilError[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onError: (e) => errs.push(e) });
    await flush(10_000);
    expect(conns.length).toBe(1);
    expect(errs.length).toBe(1);
    store.set(authResponse()); // login
    await flush();
    expect(conns.length).toBe(2);
    expect(conns[1]!.headers.Authorization).toMatch(/^Bearer /);
    conns[1]!.connect();
    await flush();
    expect(pb.realtime.status).toBe("connected");

    store.set({ ...store.get()!, token: "token-baru", refreshToken: "r2" }); // refresh: identitas sama → tidak menyambung ulang
    await flush();
    expect(conns.length).toBe(2);

    store.set(authResponse({ record: { id: "u2" } })); // ganti akun → sambung ulang, id replay dilupakan
    conns[1]!.push(sse.event(5, "posts", "create", post("a")));
    await flush();
    expect(conns.length).toBe(3);
    expect(conns[2]!.lastEventId).toBeUndefined();

    store.set(null); // logout → sambung ulang sebagai anonim
    await flush();
    expect(conns.length).toBe(4);
    expect(conns[3]!.headers.Authorization).toBeUndefined();
  });

  it("disconnect session_revoked → onError reason session_revoked, tidak menyambung ulang", async () => {
    const { pb, conns } = setup();
    const errs: KancilError[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onError: (e) => errs.push(e) });
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.disconnect("session_revoked"));
    await flush(60_000);
    expect(conns.length).toBe(1);
    expect(errs[0]).toMatchObject({ status: 401 });
    expect(errs[0]!.reason).toBe("session_revoked");
    expect(pb.realtime.status).toBe("error");
  });

  it("topik record dihapus: event delete diterima, langganan record dilepas, koneksi ditutup server (record_deleted) tanpa sambung ulang", async () => {
    const { pb, conns } = setup();
    const got: RealtimeEvent[] = [];
    pb.collection("posts").subscribe("p1", (e) => got.push(e));
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.event(20, "posts", "delete", post("p1")) + sse.disconnect("record_deleted"));
    await flush(60_000);
    expect(got.map((e) => e.action)).toEqual(["delete"]);
    expect(conns.length).toBe(1);
    expect(pb.realtime.status).toBe("idle");
  });

  it("record dihapus tapi masih ada topik lain: koneksi tetap, sambung ulang berikutnya tanpa topik yang sudah dilepas", async () => {
    const { pb, conns } = setup();
    const got: string[] = [];
    pb.collection("posts").subscribe("p1", (e) => got.push(`p1:${e.action}`));
    pb.collection("comments").subscribe("*", (e) => got.push(`c:${e.action}`));
    await flush();
    conns[0]!.connect();
    conns[0]!.push(sse.event(1, "posts", "delete", post("p1")) + sse.event(2, "comments", "create", { id: "c1" }));
    await flush();
    expect(got).toEqual(["p1:delete", "c:create"]);
    expect(conns.length).toBe(1);
    conns[0]!.end();
    await flush(1000);
    expect(conns[1]!.topics).toBe("comments");
  });
});

// ---- transport EventSource ---------------------------------------------------------------------

class FakeES implements EventSourceLike {
  static all: FakeES[] = [];
  onerror: ((e: unknown) => void) | null = null;
  closed = false;
  private l = new Map<string, ((e: { data: string; lastEventId: string }) => void)[]>();
  constructor(readonly url: string) { FakeES.all.push(this); }
  addEventListener(t: string, fn: (e: { data: string; lastEventId: string }) => void) { this.l.set(t, [...(this.l.get(t) ?? []), fn]); }
  close() { this.closed = true; }
  emit(type: string, data: unknown, id = "") { for (const fn of this.l.get(type) ?? []) fn({ data: JSON.stringify(data), lastEventId: id }); }
  get q() { return new URL(this.url, "http://x").searchParams; }
}

describe("realtime: transport EventSource", () => {
  beforeEach(() => { FakeES.all = []; });

  it("token dan lastEventId lewat query; event bernama collection; reset dan disconnect dikenali", async () => {
    const store = new MemoryAuthStore();
    const sess = authResponse();
    store.set(sess);
    const srv = sseServer();
    const pb = new KancilBase("http://x", { fetch: srv.f, authStore: store, realtime: { transport: "eventsource", EventSource: FakeES } });
    const got: RealtimeEvent[] = [];
    const resets: number[] = [];
    pb.collection("posts").subscribe("*", (e) => got.push(e), { onReset: () => resets.push(1) });
    await flush();
    const es = FakeES.all[0]!;
    expect(es.q.get("topics")).toBe("posts");
    expect(es.q.get("token")).toBe(sess.token);
    expect(es.q.get("lastEventId")).toBeNull();
    es.emit("connect", { clientId: "c", heartbeatMs: 30000 });
    es.emit("posts", { action: "create", collection: "posts", record: { id: "p1" } }, "31");
    expect(got.map((e) => [e.id, e.record.id])).toEqual([[31, "p1"]]);
    es.emit("posts", { action: "update", collection: "posts", record: { id: "p1" } }, "32");
    es.emit("disconnect", { reason: "slow" });
    await flush(3000);
    expect(FakeES.all.length).toBe(2);
    expect(es.closed).toBe(true);
    const es2 = FakeES.all[1]!;
    expect(es2.q.get("lastEventId")).toBe("32");
    es2.emit("connect", { clientId: "c", heartbeatMs: 30000 });
    es2.emit("posts", { action: "update", collection: "posts", record: { id: "p1" } }, "33");
    es2.emit("reset", { reason: "replay_incomplete" });
    expect(resets).toEqual([1]);
  });

  it("onerror: probe fetch membedakan putus biasa (200 → sambung ulang) dari 403/401 (fatal)", async () => {
    let probeStatus = 200;
    const srv = sseServer({ respond: () => (probeStatus === 200 ? undefined : json(probeStatus, { code: probeStatus, message: "ditolak", data: { code: "realtime_hidden_rule" } })) });
    const pb = new KancilBase("http://x", { fetch: srv.f, realtime: { transport: "eventsource", EventSource: FakeES } });
    const errs: KancilError[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onError: (e) => errs.push(e) });
    await flush();
    FakeES.all[0]!.onerror?.({});
    await flush(3000);
    expect(FakeES.all.length).toBe(2);
    expect(srv.conns[0]!.cancelled).toBe(true); // probe dibatalkan

    probeStatus = 403;
    FakeES.all[1]!.onerror?.({});
    await flush(60_000);
    expect(FakeES.all.length).toBe(2);
    expect(errs[0]).toMatchObject({ status: 403 });
    expect(errs[0]!.reason).toBe("realtime_hidden_rule");
  });

  it("auto: EventSource global dipakai bila ada, selain itu fetch", async () => {
    const srv = sseServer();
    vi.stubGlobal("EventSource", FakeES);
    try {
      const pb = new KancilBase("http://x", { fetch: srv.f });
      pb.realtime.subscribe("posts", () => undefined);
      await flush();
      expect(FakeES.all.length).toBe(1);
      expect(srv.conns.length).toBe(0);
    } finally {
      vi.unstubAllGlobals();
    }
    const pb2 = new KancilBase("http://x", { fetch: srv.f });
    pb2.realtime.subscribe("posts", () => undefined);
    await flush();
    expect(srv.conns.length).toBe(1);
  });

  it("transport eventsource tanpa EventSource → galat fatal yang jelas", async () => {
    const pb = new KancilBase("http://x", { fetch: sseServer().f, realtime: { transport: "eventsource" } });
    const errs: KancilError[] = [];
    pb.realtime.subscribe("posts", () => undefined, { onError: (e) => errs.push(e) });
    await flush();
    expect(errs[0]?.message).toMatch(/EventSource/);
  });
});

