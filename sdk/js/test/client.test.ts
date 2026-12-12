import { describe, expect, it, vi } from "vitest";
import { KancilBase, MemoryAuthStore, buildQuery, isKancilError, type AuthState, type KancilError } from "../src/index.js";

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json; charset=utf-8", ...headers } });

function mockFetch(handler: (url: string, init: RequestInit) => Response | Promise<Response>) {
  return vi.fn(async (url: string, init?: RequestInit) => handler(url, init ?? {}));
}

const callOf = (f: ReturnType<typeof mockFetch>, i: number): [string, RequestInit] => {
  const c = f.mock.calls[i]!;
  return [c[0], c[1] ?? {}];
};

const state = (token: string): AuthState => ({
  token, refreshToken: "r", collection: "users", record: { id: "u1" },
  expiresAt: "2099-01-01T00:00:00Z", refreshExpiresAt: "2099-02-01T00:00:00Z",
});

describe("KancilBase transport", () => {
  it("menormalkan baseUrl dan menyusun URL + query (nilai kosong dibuang, array berulang)", () => {
    const pb = new KancilBase("https://api.contoh.id///");
    expect(pb.baseUrl).toBe("https://api.contoh.id");
    expect(pb.url("/api/x", { a: 1, b: "", c: undefined, d: null, e: ["x", "y"], f: false })).toBe("https://api.contoh.id/api/x?a=1&e=x&e=y&f=false");
    expect(buildQuery({ q: "a b&c" })).toBe("?q=a+b%26c");
    expect(new KancilBase().url("/api/health")).toBe("/api/health");
  });

  it("mengirim JSON dan mem-parse respons; Authorization dari authStore", async () => {
    const f = mockFetch(() => json(200, { ok: true }));
    const store = new MemoryAuthStore();
    store.set(state("tok123"));
    const pb = new KancilBase("http://x", { fetch: f, authStore: store, headers: { "X-App": "1" } });
    const out = await pb.send<{ ok: boolean }>("/api/ping", { method: "POST", body: { a: 1 } });
    expect(out).toEqual({ ok: true });
    const [url, init] = callOf(f, 0);
    expect(url).toBe("http://x/api/ping");
    expect(init.method).toBe("POST");
    expect(init.body).toBe('{"a":1}');
    expect(init.headers).toMatchObject({ Authorization: "Bearer tok123", "Content-Type": "application/json", "X-App": "1", Accept: "application/json" });
  });

  it("auth:false tidak mengirim Authorization; body FormData/string dikirim apa adanya", async () => {
    const f = mockFetch(() => json(200, {}));
    const store = new MemoryAuthStore();
    store.set(state("tok"));
    const pb = new KancilBase("", { fetch: f, authStore: store });
    const fd = new FormData();
    fd.set("a", "b");
    await pb.send("/a", { method: "POST", body: fd, auth: false });
    await pb.send("/b", { method: "POST", body: "teks" });
    const [, i1] = callOf(f, 0);
    const [, i2] = callOf(f, 1);
    expect(i1.body).toBe(fd);
    expect((i1.headers as Record<string, string>).Authorization).toBeUndefined();
    expect((i1.headers as Record<string, string>)["Content-Type"]).toBeUndefined(); // biar fetch memberi boundary
    expect(i2.body).toBe("teks");
  });

  it("204 → undefined; non-JSON → teks; raw → Response", async () => {
    const f = mockFetch((u) => (u.endsWith("/204") ? new Response(null, { status: 204 }) : new Response("halo", { status: 200, headers: { "Content-Type": "text/plain" } })));
    const pb = new KancilBase("", { fetch: f });
    expect(await pb.send("/204", { method: "DELETE" })).toBeUndefined();
    expect(await pb.send("/t")).toBe("halo");
    const res = await pb.send<Response>("/t", { raw: true });
    expect(res).toBeInstanceOf(Response);
  });

  it("error baku server → KancilError {status, code, message, data} + requestId + retryAfter", async () => {
    const f = mockFetch(() =>
      json(400, { code: 400, message: "Data tidak valid: title: wajib diisi", data: { title: { message: "wajib diisi" }, code: "x_reason" } }, { "X-Request-Id": "req-1" }),
    );
    const pb = new KancilBase("", { fetch: f });
    const err = await pb.send("/a").catch((e: unknown) => e);
    expect(isKancilError(err)).toBe(true);
    const e = err as KancilError;
    expect(e).toBeInstanceOf(Error);
    expect(e).toMatchObject({ name: "KancilError", status: 400, code: 400, message: "Data tidak valid: title: wajib diisi", requestId: "req-1" });
    expect(e.fieldErrors).toEqual({ title: "wajib diisi" });
    expect(e.reason).toBe("x_reason");
    expect(e.isBadRequest).toBe(true);
    expect(e.isNetwork).toBe(false);
  });

  it("429 membawa Retry-After; badan non-JSON (502) dapat pesan generik", async () => {
    let n = 0;
    const f = mockFetch(() => (n++ === 0 ? json(429, { code: 429, message: "Terlalu sering", data: {} }, { "Retry-After": "7" }) : new Response("<html>bad gateway</html>", { status: 502 })));
    const pb = new KancilBase("", { fetch: f });
    const e1 = (await pb.send("/a").catch((e: unknown) => e)) as KancilError;
    expect(e1.isRateLimited).toBe(true);
    expect(e1.retryAfter).toBe(7);
    const e2 = (await pb.send("/a").catch((e: unknown) => e)) as KancilError;
    expect(e2).toMatchObject({ status: 502, code: 502, message: "Permintaan gagal (502)." });
    expect(e2.data).toEqual({});
  });

  it("galat jaringan → status 0 dengan cause; abort dan timeout dibedakan", async () => {
    const boom = new TypeError("fetch failed");
    const pb1 = new KancilBase("", { fetch: mockFetch(() => Promise.reject(boom)) });
    const e1 = (await pb1.send("/a").catch((e: unknown) => e)) as KancilError;
    expect(e1.isNetwork).toBe(true);
    expect(e1.isAbort).toBe(false);
    expect(e1.cause).toBe(boom);

    const hang = (_u: string, init?: RequestInit) => new Promise<Response>((_res, rej) => init!.signal!.addEventListener("abort", () => rej(new DOMException("aborted", "AbortError"))));
    const pb2 = new KancilBase("", { fetch: hang, timeout: 20 });
    const e2 = (await pb2.send("/a").catch((e: unknown) => e)) as KancilError;
    expect(e2.status).toBe(0);
    expect(e2.data.timeout).toBe(true);
    expect(e2.isAbort).toBe(false);

    const ctl = new AbortController();
    const p = new KancilBase("", { fetch: hang }).send("/a", { signal: ctl.signal }).catch((e: unknown) => e);
    ctl.abort();
    expect(((await p) as KancilError).isAbort).toBe(true);
  });

  it("memakai fetch global saat tidak diganti", async () => {
    const spy = vi.spyOn(globalThis, "fetch").mockResolvedValue(json(200, { hi: 1 }));
    try {
      expect(await new KancilBase("http://z").send("/api/health")).toEqual({ hi: 1 });
      expect(spy).toHaveBeenCalledWith("http://z/api/health", expect.any(Object));
    } finally {
      spy.mockRestore();
    }
  });
});

describe("MemoryAuthStore", () => {
  it("memberi tahu pendengar dan bisa berhenti", () => {
    const s = new MemoryAuthStore();
    const seen: (string | null)[] = [];
    const off = s.onChange((st) => seen.push(st?.token ?? null));
    s.set(state("a"));
    s.set(null);
    off();
    s.set(state("b"));
    expect(seen).toEqual(["a", null]);
    expect(s.get()?.token).toBe("b");
  });
});
