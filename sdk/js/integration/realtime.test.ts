import { createConnection, createServer, type Server, type Socket } from "node:net";
import { afterEach, describe, expect, it } from "vitest";
import { baseUrl, KancilBase, newUser, uniq, waitFor, sleep, type KancilError, type RealtimeEvent } from "./helpers.js";

interface Post { title: string; views?: number }

/** Proxy TCP ke server uji: menghitung koneksi SSE dan bisa memutus semua koneksi (simulasi jaringan putus). */
async function proxy() {
  const target = new URL(baseUrl());
  const sockets = new Set<Socket>();
  let sseConns = 0;
  const srv: Server = createServer((c) => {
    const up = createConnection({ host: target.hostname, port: Number(target.port) });
    sockets.add(c).add(up);
    c.on("data", (d: Buffer) => {
      // Satu soket keep-alive bisa membawa banyak permintaan: hitung setiap permintaan SSE, bukan setiap soket.
      if (/^GET \/api\/realtime/.test(d.toString("latin1", 0, 40))) sseConns++;
      up.write(d);
    });
    up.on("data", (d: Buffer) => c.write(d));
    for (const s of [c, up]) { s.on("error", () => undefined); s.on("close", () => { sockets.delete(c); sockets.delete(up); c.destroy(); up.destroy(); }); }
  });
  await new Promise<void>((r) => srv.listen(0, "127.0.0.1", r));
  const port = (srv.address() as { port: number }).port;
  return {
    url: `http://127.0.0.1:${port}`,
    get sseConns() { return sseConns; },
    drop() { for (const s of sockets) s.destroy(); },
    close: () => new Promise<void>((r) => { for (const s of sockets) s.destroy(); srv.close(() => r()); }),
  };
}

const cleanups: (() => void | Promise<void>)[] = [];
afterEach(async () => { for (const c of cleanups.splice(0).reverse()) await c(); });

const connected = (pb: KancilBase) => waitFor(() => pb.realtime.status === "connected", 10_000, "status connected");

describe("realtime (server sungguhan)", () => {
  it("create/update/delete diterima dengan id naik, record lengkap tanpa field rahasia; unsubscribe menutup koneksi", async () => {
    const watcher = await newUser("w");
    const actor = await newUser("a");
    const events: RealtimeEvent<Post>[] = [];
    const off = watcher.pb.collection<Post>("posts").subscribe("*", (e) => events.push(e));
    cleanups.push(off);
    await connected(watcher.pb);

    const rec = await actor.pb.collection<Post>("posts").create({ title: uniq("rt"), views: 1, owner: actor.id } as never);
    await actor.pb.collection<Post>("posts").update(rec.id, { views: 2 });
    await actor.pb.collection<Post>("posts").delete(rec.id);
    await waitFor(() => events.length >= 3, 10_000, "3 event");

    expect(events.map((e) => e.action)).toEqual(["create", "update", "delete"]);
    expect(events.every((e) => e.collection === "posts" && e.record.id === rec.id && !e.replay)).toBe(true);
    expect(events.map((e) => e.record.views)).toEqual([1, 2, 2]);
    expect(events[2]!.record.title).toBe(rec.title); // event delete membawa isi terakhir
    const ids = events.map((e) => e.id);
    expect(ids.every((i) => Number.isInteger(i) && i > 0)).toBe(true);
    expect(ids).toEqual([...ids].sort((a, b) => a - b));
    expect(new Set(ids).size).toBe(3);

    off();
    await waitFor(() => watcher.pb.realtime.status === "idle", 5000, "idle");
    await actor.pb.collection<Post>("posts").create({ title: uniq("late"), owner: actor.id } as never);
    await sleep(300);
    expect(events.length).toBe(3);
  });

  it("topik satu record: hanya record itu; setelah delete langganan dilepas dan koneksi ditutup server", async () => {
    const { pb, id } = await newUser("w");
    const posts = pb.collection<Post>("posts");
    const a = await posts.create({ title: uniq("a"), owner: id } as never);
    const b = await posts.create({ title: uniq("b"), owner: id } as never);
    const got: RealtimeEvent<Post>[] = [];
    posts.subscribe(a.id, (e) => got.push(e));
    await connected(pb);
    await posts.update(b.id, { views: 9 });
    await posts.update(a.id, { views: 1 });
    await waitFor(() => got.length >= 1, 10_000, "event a");
    expect(got.map((e) => [e.action, e.record.id])).toEqual([["update", a.id]]);
    await posts.delete(a.id);
    await waitFor(() => got.length >= 2, 10_000, "delete a");
    expect(got[1]!.action).toBe("delete");
    await waitFor(() => pb.realtime.status === "idle", 10_000, "koneksi ditutup (record_deleted)");
  });

  it("satu koneksi untuk banyak topik; menambah topik membuka ulang tanpa kehilangan atau menggandakan event", async () => {
    const px = await proxy();
    cleanups.push(() => px.close());
    const { pb: actor, id } = await newUser("a");
    const watcher = new KancilBase(px.url);
    await watcher.collection("users").authWithPassword((await newUser("w")).email, "rahasia-panjang-123");
    const posts: RealtimeEvent<Post>[] = [];
    const notes: RealtimeEvent<{ body: string }>[] = [];
    cleanups.push(watcher.collection<Post>("posts").subscribe("*", (e) => posts.push(e)));
    cleanups.push(watcher.collection<{ body: string }>("notes").subscribe("*", (e) => notes.push(e)));
    await connected(watcher);
    expect(px.sseConns).toBe(1);

    const p1 = await actor.collection<Post>("posts").create({ title: uniq("m"), owner: id } as never);
    await waitFor(() => posts.length === 1, 10_000, "event p1");

    // Topik baru → koneksi dibuka ulang dengan Last-Event-ID; event p1 tidak boleh muncul lagi.
    const extra: RealtimeEvent<Post>[] = [];
    cleanups.push(watcher.collection<Post>("posts").subscribe(p1.id, (e) => extra.push(e)));
    await waitFor(() => px.sseConns === 2 && watcher.realtime.status === "connected", 10_000, "koneksi kedua");
    await actor.collection<Post>("posts").update(p1.id, { views: 3 });
    await waitFor(() => posts.length === 2 && extra.length === 1, 10_000, "event update");
    await sleep(300);
    expect(posts.map((e) => e.action)).toEqual(["create", "update"]);
    expect(posts.every((e) => !e.replay)).toBe(true);
    expect(extra.map((e) => e.action)).toEqual(["update"]);
    expect(extra[0]!.replay).toBe(false); // langganan baru tidak menerima event lama sebagai replay
    expect(notes).toEqual([]);
  });

  it("jaringan putus: sambung ulang otomatis dan event yang terlewat dikirim ulang (replay) tanpa duplikat", async () => {
    const px = await proxy();
    cleanups.push(() => px.close());
    const { pb: actor, id } = await newUser("a");
    const watcher = new KancilBase(px.url);
    const events: RealtimeEvent<Post>[] = [];
    const statuses: string[] = [];
    watcher.realtime.onStatus((s) => statuses.push(s));
    cleanups.push(watcher.collection<Post>("posts").subscribe("*", (e) => events.push(e)));
    await connected(watcher);

    const before = await actor.collection<Post>("posts").create({ title: uniq("before"), owner: id } as never);
    await waitFor(() => events.length === 1, 10_000, "event sebelum putus");

    px.drop(); // putus
    await waitFor(() => watcher.realtime.status !== "connected", 5000, "terdeteksi putus");
    // Selama putus, dua record dibuat langsung ke server.
    const missed1 = await actor.collection<Post>("posts").create({ title: uniq("missed"), owner: id } as never);
    await actor.collection<Post>("posts").update(before.id, { views: 7 });
    await waitFor(() => events.length >= 3, 20_000, "replay setelah sambung ulang");
    await sleep(300);

    expect(statuses).toContain("reconnecting");
    expect(events.length).toBe(3);
    const replayed = events.slice(1);
    expect(replayed.every((e) => e.replay)).toBe(true);
    expect(replayed.map((e) => [e.action, e.record.id]).sort()).toEqual([["create", missed1.id], ["update", before.id]].sort());
    expect(new Set(events.map((e) => e.id)).size).toBe(3);
    expect(px.sseConns).toBe(2);
    expect(watcher.realtime.status).toBe("connected");

    // Setelah pulih, event live berikutnya normal.
    await actor.collection<Post>("posts").create({ title: uniq("live"), owner: id } as never);
    await waitFor(() => events.length === 4, 10_000, "event live");
    expect(events[3]!.replay).toBe(false);
  }, 40_000);

  it("anonim ke collection yang butuh login → 401 fatal (tanpa sambung ulang); setelah login tersambung sendiri", async () => {
    const px = await proxy();
    cleanups.push(() => px.close());
    const pb = new KancilBase(px.url);
    const errors: KancilError[] = [];
    const got: RealtimeEvent<{ body: string }>[] = [];
    cleanups.push(pb.collection<{ body: string }>("notes").subscribe("*", (e) => got.push(e), { onError: (e) => errors.push(e) }));
    await waitFor(() => errors.length === 1, 10_000, "onError");
    expect(errors[0]).toMatchObject({ status: 401 });
    expect(pb.realtime.status).toBe("error");
    await sleep(1500);
    expect(px.sseConns).toBe(1); // tidak menyambung ulang terus-menerus
    expect(errors.length).toBe(1);

    const u = await newUser("n");
    await pb.collection("users").authWithPassword(u.email, u.password); // identitas berubah → coba lagi
    await connected(pb);
    expect(px.sseConns).toBe(2);
  });

  it("galat fatal lain: koleksi tak ada (400), record tak ada (404), terlalu banyak topik (400 realtime_topic_limit)", async () => {
    const { pb } = await newUser("e");
    const fail = async (topic: string[]) => {
      const c = new KancilBase(baseUrl(), { authStore: pb.authStore });
      const errs: KancilError[] = [];
      const offs = topic.map((t) => c.realtime.subscribe(t, () => undefined, { onError: (e) => errs.push(e) }));
      await waitFor(() => errs.length > 0, 10_000, `onError ${topic[0]}`);
      offs.forEach((o) => o());
      return errs[0]!;
    };
    expect(await fail(["tidak_ada"])).toMatchObject({ status: 400 });
    expect(await fail(["posts/00000000-0000-4000-8000-000000000000"])).toMatchObject({ status: 404 });
    const limit = await fail(Array.from({ length: 26 }, () => `posts/${crypto.randomUUID()}`));
    expect(limit.status).toBe(400);
    expect(limit.reason).toBe("realtime_topic_limit");
    expect(limit.data.limit).toBe(25);
  });

  it("event pengguna tidak membocorkan password_hash; id tidak ada di data tetapi tetap terisi dari baris id: SSE", async () => {
    const watcher = await newUser("w");
    const got: RealtimeEvent<{ email: string }>[] = [];
    cleanups.push(watcher.pb.collection<{ email: string }>("users").subscribe("*", (e) => got.push(e)));
    await connected(watcher.pb);
    const created = await newUser("signup");
    await waitFor(() => got.some((e) => e.record.id === created.id), 10_000, "event signup");
    const ev = got.find((e) => e.record.id === created.id)!;
    expect(ev.action).toBe("create");
    expect(ev.id).toBeGreaterThan(0);
    expect(JSON.stringify(ev)).not.toMatch(/password/i);
  });
});
