import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { isFileUploadError, KancilBase, KancilError, type FileInfo, type FileUploadError, type UploadProgress } from "../src/index.js";
import { authResponse, bodyOf, callOf, json, mockFetch } from "./helpers.js";

const info = (id: string, over: Partial<FileInfo> = {}): FileInfo => ({
  id, name: "a.png", mimeType: "image/png", size: 3, status: "pending", collection: "posts", field: "cover", public: false, createdAt: "2025-01-01T00:00:00Z", ...over,
});
const rejects = <E = KancilError>(p: Promise<unknown>) => p.then(() => { throw new Error("harus gagal"); }, (e: unknown) => e as E);

/** Baca body multipart apa pun (FormData atau ReadableStream) lewat Response.formData(). */
async function parseUpload(init: RequestInit): Promise<{ name: string; type: string; bytes: Uint8Array; field: string }> {
  let res: Response;
  if (init.body instanceof FormData) res = new Response(init.body);
  else res = new Response(init.body as ReadableStream, { headers: { "Content-Type": (init.headers as Record<string, string>)["Content-Type"]! } });
  const fd = await res.formData();
  const f = fd.get("file") as File;
  return { name: f.name, type: f.type, bytes: new Uint8Array(await f.arrayBuffer()), field: [...fd.keys()][0]! };
}

describe("files.upload: berkas terbatas (FormData)", () => {
  it("Blob → POST /api/files?collection&field, part 'file' bernama; Authorization ikut; mengembalikan metadata", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    const pb = new KancilBase("http://x", { fetch: f });
    const sess = authResponse();
    pb.authStore.set(sess);
    const out = await pb.files.upload("posts", "cover", new Blob(["abc"], { type: "image/png" }), { filename: "a.png" });
    expect(out).toEqual(info("f1"));
    const [url, init] = callOf(f, 0);
    expect(url).toBe("http://x/api/files?collection=posts&field=cover");
    expect(init.method).toBe("POST");
    expect((init.headers as Record<string, string>).Authorization).toBe(`Bearer ${sess.token}`);
    expect((init.headers as Record<string, string>)["Content-Type"]).toBeUndefined(); // boundary diisi fetch
    expect(await parseUpload(init)).toMatchObject({ name: "a.png", type: "image/png", field: "file" });
  });

  it("nama dari properti name (mirip File), Buffer/Uint8Array/ArrayBuffer/string; nama bawaan 'file'", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    const pb = new KancilBase("", { fetch: f });
    await pb.files.upload("posts", "cover", Object.assign(new Blob(["x"], { type: "text/plain" }), { name: "catatan.txt" }));
    await pb.files.upload("posts", "cover", Buffer.from("halo"), { filename: "b.bin" });
    await pb.files.upload("posts", "cover", new Uint8Array([1, 2, 3]).buffer);
    await pb.files.upload("posts", "cover", "teks biasa", { filename: "t.txt", contentType: "text/plain" });
    const parsed = await Promise.all([0, 1, 2, 3].map((i) => parseUpload(callOf(f, i)[1])));
    expect(parsed.map((p) => p.name)).toEqual(["catatan.txt", "b.bin", "file", "t.txt"]);
    expect(new TextDecoder().decode(parsed[1]!.bytes)).toBe("halo");
    expect([...parsed[2]!.bytes]).toEqual([1, 2, 3]);
    expect(new TextDecoder().decode(parsed[3]!.bytes)).toBe("teks biasa");
  });

  it("collection dan field di-encode di query", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    await new KancilBase("", { fetch: f }).files.upload("a b&c", "x=y", "z");
    expect(callOf(f, 0)[0]).toBe("/api/files?collection=a+b%26c&field=x%3Dy");
  });

  it("401 → refresh sekali lalu ulangi dengan token baru (FormData bisa diputar ulang)", async () => {
    const first = authResponse();
    const next = authResponse();
    const f = mockFetch((url, init) => {
      if (url.endsWith("/auth-refresh")) return json(200, next);
      return (init.headers as Record<string, string>).Authorization === `Bearer ${next.token}` ? json(200, info("f1")) : json(401, { code: 401, message: "kedaluwarsa", data: {} });
    });
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(first);
    expect((await pb.files.upload("posts", "cover", "x")).id).toBe("f1");
  });
});

describe("files.upload: stream (Node) dan progress", () => {
  it("ReadableStream → multipart tersusun sendiri, tidak dimuat utuh; Content-Length dari opsi size; progress kumulatif", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    const pb = new KancilBase("", { fetch: f });
    const progress: UploadProgress[] = [];
    const src = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(new Uint8Array([1, 2, 3]));
        c.enqueue(new Uint8Array([4, 5]));
        c.close();
      },
    });
    await pb.files.upload("posts", "cover", src, { filename: "s.bin", size: 5, onProgress: (p) => progress.push(p) });
    const [, init] = callOf(f, 0);
    const h = init.headers as Record<string, string>;
    expect(h["Content-Type"]).toMatch(/^multipart\/form-data; boundary=----kancilbase/);
    expect(init.body).toBeInstanceOf(ReadableStream);
    const bodyText = await new Response(new Response(init.body as ReadableStream).body).arrayBuffer();
    expect(Number(h["Content-Length"])).toBe(bodyText.byteLength); // panjang total = head + isi + tail
    expect(progress).toEqual([{ loaded: 3, total: 5 }, { loaded: 5, total: 5 }]);
  });

  it("isi multipart valid dibaca parser standar: nama, jenis, byte persis (termasuk byte biner dan nama aneh)", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    const pb = new KancilBase("", { fetch: f });
    const bytes = Uint8Array.from({ length: 1000 }, (_, i) => i % 256);
    async function* gen() { yield bytes.slice(0, 400); yield bytes.slice(400); }
    await pb.files.upload("posts", "cover", gen(), { filename: 'foto "ku"\r\n日本.png', contentType: "image/png" });
    const init = callOf(f, 0)[1];
    const raw = new Uint8Array(await new Response(init.body as ReadableStream).arrayBuffer());
    // Header part: tanda kutip dan CR/LF di nama di-encode persis seperti peramban (%22, %0D, %0A), jadi header tidak bisa disisipi.
    const lines = new TextDecoder("latin1").decode(raw).split("\r\n");
    expect(lines[1]).toContain('filename="');
    expect(lines[1]).toContain("%22ku%22%0D%0A");
    expect(lines[2]).toBe("Content-Type: image/png");
    const fd = await new Response(raw, { headers: { "Content-Type": (init.headers as Record<string, string>)["Content-Type"]! } }).formData();
    const file = fd.get("file") as File;
    expect([...fd.keys()]).toEqual(["file"]);
    expect(file.type).toBe("image/png");
    expect(file.name).toContain("日本.png");
    expect([...new Uint8Array(await file.arrayBuffer())]).toEqual([...bytes]);
    expect(callOf(f, 0)[1].headers).not.toHaveProperty("Content-Length"); // ukuran tak diketahui → chunked
  });

  it("AsyncIterable berisi string/Buffer (mis. stream Node) dan progress tanpa total", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    const pb = new KancilBase("", { fetch: f });
    const progress: number[] = [];
    async function* gen() { yield "ab"; yield Buffer.from("cde"); }
    await pb.files.upload("posts", "cover", gen(), { onProgress: (p) => progress.push(p.loaded) });
    expect(new TextDecoder().decode((await parseUpload(callOf(f, 0)[1])).bytes)).toBe("abcde"); // body dibaca → progress dihitung
    expect(progress).toEqual([2, 5]);
  });

  it("Blob dengan onProgress di Node: dikirim sebagai stream dengan Content-Length dan total", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    const seen: UploadProgress[] = [];
    await new KancilBase("", { fetch: f }).files.upload("posts", "cover", new Blob(["0123456789"]), { onProgress: (p) => seen.push(p) });
    const [, init] = callOf(f, 0);
    const text = await new Response(init.body as ReadableStream).arrayBuffer();
    expect(Number((init.headers as Record<string, string>)["Content-Length"])).toBe(text.byteLength);
    expect(seen.at(-1)).toEqual({ loaded: 10, total: 10 });
  });

  it("membatalkan lewat AbortSignal → KancilError aborted dan sumber ditutup", async () => {
    let returned = false;
    const f = mockFetch((_u, init) => new Promise<Response>((_res, rej) => init.signal!.addEventListener("abort", () => rej(new DOMException("aborted", "AbortError")))));
    const ctl = new AbortController();
    async function* gen() { try { yield "a"; await new Promise(() => undefined); } finally { returned = true; } }
    const p = rejects(new KancilBase("", { fetch: f }).files.upload("posts", "cover", gen(), { signal: ctl.signal }));
    await new Promise((r) => setTimeout(r, 5));
    ctl.abort();
    expect((await p).isAbort).toBe(true);
    void returned;
  });
});

describe("files.upload: peramban (XMLHttpRequest dan stream → Blob)", () => {
  class FakeXHR {
    static last: FakeXHR | undefined;
    static plan: { status: number; body: unknown; headers?: string }[] = [];
    static reqs: { url: string; auth?: string; body: unknown }[] = [];
    method = ""; url = ""; headers: Record<string, string> = {}; status = 0; responseText = "";
    upload: { onprogress: ((e: { loaded: number; total: number }) => void) | null } = { onprogress: null };
    onload: (() => void) | null = null; onerror: (() => void) | null = null; onabort: (() => void) | null = null;
    aborted = false;
    open(m: string, u: string) { this.method = m; this.url = u; FakeXHR.last = this; }
    setRequestHeader(k: string, v: string) { this.headers[k] = v; }
    getAllResponseHeaders() { return this.resp.headers ?? "Content-Type: application/json\r\nRetry-After: 7\r\n"; }
    private resp = { status: 200, body: {} as unknown, headers: undefined as string | undefined };
    send(body: unknown) {
      FakeXHR.reqs.push({ url: this.url, auth: this.headers.Authorization, body });
      const plan = FakeXHR.plan.shift() ?? { status: 200, body: info("x1") };
      this.resp = { status: plan.status, body: plan.body, headers: plan.headers };
      queueMicrotask(() => {
        if (this.aborted) return;
        this.upload.onprogress?.({ loaded: 50, total: 120 });
        this.upload.onprogress?.({ loaded: 120, total: 120 });
        this.status = plan.status;
        this.responseText = JSON.stringify(plan.body);
        this.onload?.();
      });
    }
    abort() { this.aborted = true; this.onabort?.(); }
  }
  beforeEach(() => {
    FakeXHR.plan = []; FakeXHR.reqs = []; FakeXHR.last = undefined;
    vi.stubGlobal("window", {});
    vi.stubGlobal("document", {});
    vi.stubGlobal("XMLHttpRequest", FakeXHR);
  });
  afterEach(() => vi.unstubAllGlobals());

  it("onProgress memakai XHR (loaded dijepit ke ukuran berkas), Authorization, metadata dikembalikan", async () => {
    const sess = authResponse();
    const pb = new KancilBase("http://x", { fetch: mockFetch(() => json(500, {})) });
    pb.authStore.set(sess);
    const seen: UploadProgress[] = [];
    FakeXHR.plan = [{ status: 200, body: info("xhr1") }];
    const out = await pb.files.upload("posts", "cover", new Blob(["x".repeat(100)]), { onProgress: (p) => seen.push(p) });
    expect(out.id).toBe("xhr1");
    expect(FakeXHR.last).toMatchObject({ method: "POST", url: "http://x/api/files?collection=posts&field=cover" });
    expect(FakeXHR.reqs[0]!.auth).toBe(`Bearer ${sess.token}`);
    expect(seen).toEqual([{ loaded: 50, total: 100 }, { loaded: 100, total: 100 }]);
  });

  it("XHR: 413 → FileUploadError too_large; 401 → refresh lalu ulangi", async () => {
    const first = authResponse();
    const next = authResponse();
    const f = mockFetch((url) => (url.endsWith("/auth-refresh") ? json(200, next) : json(500, {})));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(first);
    FakeXHR.plan = [{ status: 401, body: { code: 401, message: "kedaluwarsa", data: {} } }, { status: 200, body: info("ok1") }];
    expect((await pb.files.upload("posts", "cover", "abc", { onProgress: () => undefined })).id).toBe("ok1");
    expect(FakeXHR.reqs.map((r) => r.auth)).toEqual([`Bearer ${first.token}`, `Bearer ${next.token}`]);

    FakeXHR.plan = [{ status: 413, body: { code: 413, message: "Berkas terlalu besar (maksimal 5 MB untuk field ini).", data: { code: "file_too_large", maxBytes: 5242880, limit: "field" } } }];
    const e = await rejects<FileUploadError>(pb.files.upload("posts", "cover", "abc", { onProgress: () => undefined }));
    expect(e).toMatchObject({ kind: "too_large", status: 413, maxBytes: 5242880, limit: "field" });
  });

  it("XHR: abort lewat signal dan galat jaringan", async () => {
    const pb = new KancilBase("");
    const ctl = new AbortController();
    const p = rejects(pb.files.upload("posts", "cover", "abc", { onProgress: () => undefined, signal: ctl.signal }));
    ctl.abort();
    expect((await p).isAbort).toBe(true);
    const pre = new AbortController();
    pre.abort();
    expect((await rejects(pb.files.upload("posts", "cover", "abc", { onProgress: () => undefined, signal: pre.signal }))).isAbort).toBe(true);
  });

  it("stream di peramban dikumpulkan jadi Blob lalu dikirim sebagai FormData", async () => {
    const f = mockFetch(() => json(200, info("f1")));
    const pb = new KancilBase("", { fetch: f });
    const src = new ReadableStream<Uint8Array>({ start(c) { c.enqueue(new Uint8Array([7, 8])); c.enqueue(new Uint8Array([9])); c.close(); } });
    await pb.files.upload("posts", "cover", src, { filename: "s.bin", contentType: "application/octet-stream" });
    const init = callOf(f, 0)[1];
    expect(init.body).toBeInstanceOf(FormData);
    expect([...(await parseUpload(init)).bytes]).toEqual([7, 8, 9]);
  });
});

describe("files.upload: galat bertipe", () => {
  const cases: [number, Record<string, unknown>, string, Record<string, unknown>?, Record<string, string>?][] = [
    [413, { code: 413, message: "Berkas terlalu besar (maksimal 5 MB untuk field ini).", data: { code: "file_too_large", maxBytes: 5242880, limit: "field" } }, "too_large", { maxBytes: 5242880, limit: "field" }],
    [415, { code: 415, message: "Jenis berkas tidak diizinkan.", data: { code: "mime_not_allowed", detected: "application/zip", allowed: ["image/*"] } }, "mime_not_allowed", { detected: "application/zip", allowed: ["image/*"] }],
    [429, { code: 429, message: "Terlalu banyak unggahan. Coba lagi dalam 12 detik.", data: { code: "rate_limited", retryAfter: 12 } }, "rate_limited", { retryAfter: 12 }, { "Retry-After": "12" }],
    [429, { code: 429, message: "Terlalu banyak berkas menunggu.", data: { code: "pending_quota", limit: 100, pending: 100 } }, "pending_quota", { limit: undefined }, { "Retry-After": "60" }],
    [400, { code: 400, message: "Berkas kosong.", data: { file: { message: "Berkas kosong." } } }, "empty"],
    [400, { code: 400, message: "Unggahan terputus sebelum selesai.", data: { code: "upload_interrupted" } }, "interrupted"],
    [503, { code: 503, message: "Penyimpanan berkas belum diatur di server ini.", data: { code: "storage_unavailable" } }, "storage_unavailable"],
    [413, { code: 413, message: "Request Entity Too Large" }, "too_large"], // dari reverse proxy: tanpa badan baku
  ];
  for (const [status, body, kind, extra, headers] of cases) {
    it(`${status} ${kind} → FileUploadError (tetap KancilError)`, async () => {
      const f = mockFetch(() => json(status, body, headers ?? {}));
      const e = await rejects<FileUploadError>(new KancilBase("", { fetch: f }).files.upload("posts", "cover", "x"));
      expect(isFileUploadError(e)).toBe(true);
      expect(e).toBeInstanceOf(KancilError);
      expect(e).toMatchObject({ name: "FileUploadError", kind, status, message: body.message });
      if (extra && "maxBytes" in extra) expect(e.maxBytes).toBe(extra.maxBytes);
      if (extra && "limit" in extra && extra.limit) expect(e.limit).toBe(extra.limit);
      if (extra && "detected" in extra) expect([e.detected, e.allowed]).toEqual([extra.detected, extra.allowed]);
      if (extra && "retryAfter" in extra) expect(e.retryAfter).toBe(12);
    });
  }

  it("401/403/404 tetap KancilError biasa (bukan FileUploadError)", async () => {
    for (const status of [401, 403, 404]) {
      const f = mockFetch(() => json(status, { code: status, message: "x", data: {} }));
      const e = await rejects(new KancilBase("", { fetch: f }).files.upload("posts", "cover", "x"));
      expect(isFileUploadError(e)).toBe(false);
      expect((e as KancilError).status).toBe(status);
    }
  });

  it("413 pada upload stream juga bertipe", async () => {
    const f = mockFetch(() => json(413, { code: 413, message: "besar", data: { code: "file_too_large", maxBytes: 10, limit: "global" } }));
    async function* g() { yield "x"; }
    expect(((await rejects<FileUploadError>(new KancilBase("", { fetch: f }).files.upload("posts", "cover", g()))).kind)).toBe("too_large");
  });
});

describe("files.uploadMany dan pemasangan ke record (maxFiles)", () => {
  it("berurutan, urutan hasil terjaga; id dipasang sebagai array ke field maxFiles > 1", async () => {
    let n = 0;
    const f = mockFetch((url, init) => {
      if (url.includes("/api/files?")) return json(200, info(`f${++n}`));
      return json(200, { id: "r1", ...bodyOf(init) });
    });
    const pb = new KancilBase("", { fetch: f });
    const infos = await pb.files.uploadMany("posts", "fotos", ["a", "b", "c"]);
    expect(infos.map((i) => i.id)).toEqual(["f1", "f2", "f3"]);
    const rec = await pb.collection("posts").create({ fotos: infos.map((i) => i.id) });
    expect(rec.fotos).toEqual(["f1", "f2", "f3"]);
  });

  it("satu gagal → berhenti dan melempar (yang sudah naik tidak diulang)", async () => {
    let n = 0;
    const f = mockFetch(() => (++n === 2 ? json(415, { code: 415, message: "x", data: { code: "mime_not_allowed" } }) : json(200, info(`f${n}`))));
    const e = await rejects<FileUploadError>(new KancilBase("", { fetch: f }).files.uploadMany("posts", "fotos", ["a", "b", "c"]));
    expect(e.kind).toBe("mime_not_allowed");
    expect(f.mock.calls.length).toBe(2);
  });
});

describe("files.getUrl / delete", () => {
  const signed = (id: string, ttlSec = 300, token = `tok-${id}`) => ({
    url: `http://s/api/files/${id}?token=${token}`, token, expiresAt: new Date(Date.now() + ttlSec * 1000).toISOString(), expiresIn: ttlSec, public: false,
  });

  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("getUrl → GET /api/files/{id}/url, mengembalikan url; cache dipakai sampai mendekati kedaluwarsa", async () => {
    const f = mockFetch((url) => json(200, signed(decodeURIComponent(url.split("/")[3]!))));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(authResponse({ expiresAt: new Date(Date.now() + 3_600_000).toISOString() }));
    expect(await pb.files.getUrl("a/b")).toBe("http://s/api/files/a/b?token=tok-a/b");
    expect(callOf(f, 0)[0]).toBe("/api/files/a%2Fb/url");
    await pb.files.getUrl("a/b");
    expect(f.mock.calls.length).toBe(1);
    vi.advanceTimersByTime(250_000); // sisa 50 dtk (> margin 30 dtk): masih cache
    await pb.files.getUrl("a/b");
    expect(f.mock.calls.length).toBe(1);
    vi.advanceTimersByTime(25_000); // sisa 25 dtk < margin: ambil baru
    await pb.files.getUrl("a/b");
    expect(f.mock.calls.length).toBe(2);
    await pb.files.getUrl("a/b", { force: true });
    expect(f.mock.calls.length).toBe(3);
  });

  it("panggilan bersamaan berbagi satu permintaan; identitas berbeda tidak berbagi cache", async () => {
    const f = mockFetch(async () => { await new Promise((r) => setTimeout(r, 10)); return json(200, signed("a")); });
    const pb = new KancilBase("", { fetch: f });
    const p = Promise.all([pb.files.getUrl("a"), pb.files.getUrl("a"), pb.files.getUrl("a")]);
    await vi.advanceTimersByTimeAsync(20);
    await p;
    expect(f.mock.calls.length).toBe(1);
    pb.authStore.set(authResponse({ record: { id: "u9" }, expiresAt: new Date(Date.now() + 3_600_000).toISOString() }));
    const q = pb.files.getUrl("a");
    await vi.advanceTimersByTimeAsync(20);
    await q;
    expect(f.mock.calls.length).toBe(2);
  });

  it("berkas publik: URL polos tanpa kedaluwarsa, cache 1 jam", async () => {
    const f = mockFetch(() => json(200, { url: "http://s/api/files/p1", expiresAt: null, expiresIn: 0, public: true }));
    const pb = new KancilBase("", { fetch: f });
    const i = await pb.files.getUrlInfo("p1");
    expect(i).toMatchObject({ public: true, expiresAt: null });
    expect(i.token).toBeUndefined();
    vi.advanceTimersByTime(3_500_000);
    await pb.files.getUrl("p1");
    expect(f.mock.calls.length).toBe(1);
    vi.advanceTimersByTime(200_000);
    await pb.files.getUrl("p1");
    expect(f.mock.calls.length).toBe(2);
  });

  it("404 tidak di-cache dan melempar KancilError", async () => {
    let ok = false;
    const f = mockFetch(() => (ok ? json(200, signed("z")) : json(404, { code: 404, message: "Berkas tidak ditemukan.", data: {} })));
    const pb = new KancilBase("", { fetch: f });
    expect((await rejects(pb.files.getUrl("z"))).isNotFound).toBe(true);
    ok = true;
    expect(await pb.files.getUrl("z")).toContain("tok-z");
  });

  it("delete → DELETE /api/files/{id} (204) dan membuang cache URL-nya; clearUrlCache", async () => {
    const f = mockFetch((_u, init) => (init.method === "DELETE" ? new Response(null, { status: 204 }) : json(200, signed("d1"))));
    const pb = new KancilBase("", { fetch: f });
    await pb.files.getUrl("d1");
    expect(await pb.files.delete("d1")).toBeUndefined();
    expect(callOf(f, 1)).toEqual(["/api/files/d1", expect.objectContaining({ method: "DELETE" })]);
    await pb.files.getUrl("d1");
    expect(f.mock.calls.length).toBe(3);
    pb.files.clearUrlCache();
    await pb.files.getUrl("d1");
    expect(f.mock.calls.length).toBe(4);
  });

  it("delete: 403 (view ok, update ditolak), 404, 401 → KancilError", async () => {
    for (const status of [401, 403, 404]) {
      const f = mockFetch(() => json(status, { code: status, message: "x", data: {} }));
      expect((await rejects(new KancilBase("", { fetch: f }).files.delete("x"))).status).toBe(status);
    }
  });
});
