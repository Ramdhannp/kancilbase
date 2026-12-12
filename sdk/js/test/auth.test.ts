import { afterEach, describe, expect, it, vi } from "vitest";
import { KancilBase, LocalStorageAuthStore, MemoryAuthStore, type AuthState, type KancilError } from "../src/index.js";
import { authedHeader, authResponse, bodyOf, callOf, json, mockFetch } from "./helpers.js";

const rejects = (p: Promise<unknown>) => p.then(() => { throw new Error("harus gagal"); }, (e: unknown) => e as KancilError);

afterEach(() => vi.useRealTimers());

describe("auth: password, logout, metode", () => {
  it("authWithPassword → POST {identity,password} tanpa Authorization, sesi disimpan, onChange menyala", async () => {
    const sess = authResponse();
    const f = mockFetch(() => json(200, sess));
    const pb = new KancilBase("http://x", { fetch: f });
    const seen: (AuthState | null)[] = [];
    pb.authStore.onChange((s) => seen.push(s));
    const out = await pb.collection("users").authWithPassword("a@b.id", "rahasia123");
    expect(out).toEqual(sess);
    expect(pb.authStore.get()).toEqual(sess);
    expect(seen).toEqual([sess]);
    const [url, init] = callOf(f, 0);
    expect(url).toBe("http://x/api/collections/users/auth-with-password");
    expect(init.method).toBe("POST");
    expect(bodyOf(init)).toEqual({ identity: "a@b.id", password: "rahasia123" });
    expect(authedHeader(init)).toBeUndefined();
  });

  it("login gagal 400 membawa remainingAttempts; 429 membawa Retry-After; sesi lama tidak tertimpa", async () => {
    let n = 0;
    const f = mockFetch(() =>
      n++ === 0 ? json(400, { code: 400, message: "Email atau password salah.", data: { remainingAttempts: 4 } })
        : json(429, { code: 429, message: "Terlalu banyak percobaan masuk.", data: { retryAfter: 30 } }, { "Retry-After": "30" }));
    const pb = new KancilBase("", { fetch: f });
    const e1 = await rejects(pb.collection("users").authWithPassword("a@b.id", "x"));
    expect(e1.status).toBe(400);
    expect(e1.data.remainingAttempts).toBe(4);
    const e2 = await rejects(pb.collection("users").authWithPassword("a@b.id", "x"));
    expect(e2.retryAfter).toBe(30);
    expect(pb.authStore.get()).toBeNull();
  });

  it("nama collection di-encode di path (_superusers dipakai apa adanya)", async () => {
    const f = mockFetch(() => json(200, authResponse({ collection: "_superusers" })));
    const pb = new KancilBase("", { fetch: f });
    await pb.collection("_superusers").authWithPassword("a@b.id", "x");
    await pb.collection("a b/c").listAuthMethods().catch(() => undefined);
    expect(callOf(f, 0)[0]).toBe("/api/collections/_superusers/auth-with-password");
    expect(callOf(f, 1)[0]).toBe("/api/collections/a%20b%2Fc/auth-methods");
  });

  it("logout: kirim refreshToken + Bearer, hapus sesi lokal; 401 diabaikan; galat lain dilempar tapi sesi tetap dihapus", async () => {
    const sess = authResponse();
    let mode: "ok" | "401" | "500" = "ok";
    const f = mockFetch(() => (mode === "ok" ? new Response(null, { status: 204 }) : mode === "401" ? json(401, { code: 401, message: "x", data: {} }) : json(500, { code: 500, message: "Terjadi kesalahan di server.", data: {} })));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(sess);
    await pb.collection("users").logout({ all: true });
    const [url, init] = callOf(f, 0);
    expect(url).toBe("/api/collections/users/auth-logout");
    expect(bodyOf(init)).toEqual({ refreshToken: sess.refreshToken, all: true });
    expect(authedHeader(init)).toBe(`Bearer ${sess.token}`);
    expect(pb.authStore.get()).toBeNull();

    mode = "401";
    pb.authStore.set(authResponse());
    await pb.collection("users").logout();
    expect(pb.authStore.get()).toBeNull();

    mode = "500";
    pb.authStore.set(authResponse());
    expect((await rejects(pb.collection("users").logout())).status).toBe(500);
    expect(pb.authStore.get()).toBeNull();
    const n = f.mock.calls.length;
    await pb.collection("users").logout(); // tanpa sesi: tidak ada permintaan
    expect(f.mock.calls.length).toBe(n);
  });

  it("logout dengan access token kedaluwarsa tidak memicu refresh otomatis", async () => {
    const f = mockFetch(() => new Response(null, { status: 204 }));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(authResponse({ expiresAt: new Date(Date.now() - 1000).toISOString() }));
    await pb.collection("users").logout();
    expect(f.mock.calls.length).toBe(1);
    expect(callOf(f, 0)[0]).toBe("/api/collections/users/auth-logout");
  });

  it("listAuthMethods → GET auth-methods tanpa Authorization", async () => {
    const methods = { password: true, oauth2: [{ name: "google", label: "Google", configured: true }], emailEnabled: false, signupOpen: true };
    const f = mockFetch(() => json(200, methods));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(authResponse());
    expect(await pb.collection("users").listAuthMethods()).toEqual(methods);
    expect(authedHeader(callOf(f, 0)[1])).toBeUndefined();
  });
});

describe("auth: refresh berotasi", () => {
  it("authRefresh memakai refreshToken tersimpan dan menyimpan pasangan token baru (rotasi)", async () => {
    const first = authResponse();
    const next = authResponse({ record: { id: "u1", email: "baru@b.id" } });
    const f = mockFetch(() => json(200, next));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(first);
    expect(await pb.collection("users").authRefresh()).toEqual(next);
    expect(bodyOf(callOf(f, 0)[1])).toEqual({ refreshToken: first.refreshToken });
    expect(callOf(f, 0)[0]).toBe("/api/collections/users/auth-refresh");
    expect(pb.authStore.get()?.refreshToken).toBe(next.refreshToken);
    expect(pb.authStore.get()?.refreshToken).not.toBe(first.refreshToken);
  });

  it("authRefresh tanpa sesi → KancilError 401 tanpa permintaan jaringan", async () => {
    const f = mockFetch(() => json(200, {}));
    const e = await rejects(new KancilBase("", { fetch: f }).collection("users").authRefresh());
    expect(e.status).toBe(401);
    expect(f).not.toHaveBeenCalled();
  });

  it("refresh bersamaan (manual + permintaan otomatis) hanya satu permintaan refresh; token lama tidak dipakai dua kali", async () => {
    const first = authResponse({ expiresAt: new Date(Date.now() - 1000).toISOString() });
    const next = authResponse();
    let refreshCalls = 0;
    const used: string[] = [];
    const f = mockFetch(async (url, init) => {
      if (url.endsWith("/auth-refresh")) {
        refreshCalls++;
        used.push(String(bodyOf(init).refreshToken));
        await new Promise((r) => setTimeout(r, 20));
        return json(200, next);
      }
      return json(200, { items: [], auth: authedHeader(init) });
    });
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(first);
    const results = await Promise.all([
      pb.send<{ auth: string }>("/api/a"), pb.send<{ auth: string }>("/api/b"), pb.send<{ auth: string }>("/api/c"),
      pb.collection("users").authRefresh(),
    ]);
    expect(refreshCalls).toBe(1);
    expect(used).toEqual([first.refreshToken]);
    expect((results.slice(0, 3) as { auth: string }[]).map((r) => r.auth)).toEqual(Array(3).fill(`Bearer ${next.token}`));
    expect(pb.authStore.get()).toEqual(next);
  });

  it("401 pada permintaan berotorisasi → refresh sekali → ulangi dengan token baru; banyak 401 serentak = satu refresh", async () => {
    const first = authResponse();
    const next = authResponse();
    let refreshCalls = 0;
    const f = mockFetch(async (url, init) => {
      if (url.endsWith("/auth-refresh")) {
        refreshCalls++;
        await new Promise((r) => setTimeout(r, 10));
        return json(200, next);
      }
      return authedHeader(init) === `Bearer ${next.token}` ? json(200, { ok: true }) : json(401, { code: 401, message: "Token kedaluwarsa.", data: { reason: "expired" } });
    });
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(first);
    const out = await Promise.all([pb.send("/api/a"), pb.send("/api/b"), pb.send("/api/c")]);
    expect(out).toEqual([{ ok: true }, { ok: true }, { ok: true }]);
    expect(refreshCalls).toBe(1);
  });

  it("refresh ditolak (401) → sesi dihapus, error 401 asli dilempar, tidak mengulang tanpa henti", async () => {
    const f = mockFetch((url) =>
      url.endsWith("/auth-refresh") ? json(401, { code: 401, message: "Sesi sudah dicabut. Silakan login ulang.", data: { reason: "revoked" } })
        : json(401, { code: 401, message: "Token kedaluwarsa.", data: { reason: "expired" } }));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(authResponse());
    const e = await rejects(pb.send("/api/a"));
    expect(e.status).toBe(401);
    expect(e.message).toBe("Token kedaluwarsa.");
    expect(pb.authStore.get()).toBeNull();
    expect(f.mock.calls.filter(([u]) => u.endsWith("/auth-refresh")).length).toBe(1);
  });

  it("galat sementara saat refresh (503/429/jaringan) mempertahankan sesi", async () => {
    const sess = authResponse();
    for (const res of [() => json(503, { code: 503, message: "x", data: {} }), () => json(429, { code: 429, message: "x", data: {} }, { "Retry-After": "3" }), () => Promise.reject(new TypeError("fetch failed"))]) {
      const f = mockFetch((url) => (url.endsWith("/auth-refresh") ? res() : json(401, { code: 401, message: "kedaluwarsa", data: {} })));
      const pb = new KancilBase("", { fetch: f });
      pb.authStore.set(sess);
      const e = await rejects(pb.collection("users").authRefresh());
      expect(e.status === 0 || e.status >= 429).toBe(true);
      expect(pb.authStore.get()).toEqual(sess);
    }
  });

  it("token hampir kedaluwarsa di-refresh sebelum permintaan; jaringan gagal saat itu tidak menghalangi permintaan", async () => {
    const soon = authResponse({ expiresAt: new Date(Date.now() + 5000).toISOString() }); // < refreshSkew 30 dtk
    const next = authResponse();
    const f = mockFetch((url, init) => (url.endsWith("/auth-refresh") ? json(200, next) : json(200, { auth: authedHeader(init) })));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(soon);
    expect(await pb.send("/api/a")).toEqual({ auth: `Bearer ${next.token}` });
    expect(callOf(f, 0)[0]).toBe("/api/collections/users/auth-refresh");

    const g = mockFetch((url, init) => (url.endsWith("/auth-refresh") ? Promise.reject(new TypeError("offline")) : json(200, { auth: authedHeader(init) })));
    const pb2 = new KancilBase("", { fetch: g });
    pb2.authStore.set(soon);
    expect(await pb2.send("/api/a")).toEqual({ auth: `Bearer ${soon.token}` });
    expect(pb2.authStore.get()).toEqual(soon);
  });

  it("refreshSkew bisa diatur; token jauh dari kedaluwarsa tidak di-refresh", async () => {
    const sess = authResponse({ expiresAt: new Date(Date.now() + 120_000).toISOString() });
    const f = mockFetch((url) => (url.endsWith("/auth-refresh") ? json(200, authResponse()) : json(200, {})));
    const a = new KancilBase("", { fetch: f });
    a.authStore.set(sess);
    await a.send("/api/a");
    expect(f.mock.calls.length).toBe(1);
    const b = new KancilBase("", { fetch: f, refreshSkew: 300 });
    b.authStore.set(sess);
    await b.send("/api/a");
    expect(f.mock.calls.map(([u]) => u)).toContain("/api/collections/users/auth-refresh");
  });

  it("bila tab lain sudah merotasi token (store berubah), refresh 401 memakai sesi baru tanpa refresh kedua", async () => {
    const stale = authResponse();
    const rotated = authResponse();
    const store = new MemoryAuthStore();
    store.set(stale);
    const f = mockFetch(async (url, init) => {
      if (url.endsWith("/auth-refresh")) throw new Error("tidak boleh refresh");
      if (authedHeader(init) === `Bearer ${stale.token}`) {
        store.set(rotated); // tab lain menyelesaikan rotasi saat permintaan ini berjalan
        return json(401, { code: 401, message: "kedaluwarsa", data: {} });
      }
      return json(200, { auth: authedHeader(init) });
    });
    const pb = new KancilBase("", { fetch: f, authStore: store });
    expect(await pb.send("/api/a")).toEqual({ auth: `Bearer ${rotated.token}` });
  });

  it("body stream tidak diulang setelah 401 (tidak bisa diputar ulang)", async () => {
    const f = mockFetch(() => json(401, { code: 401, message: "kedaluwarsa", data: {} }));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(authResponse());
    const e = await rejects(pb.send("/api/files", { method: "POST", body: new ReadableStream() }));
    expect(e.status).toBe(401);
    expect(f.mock.calls.length).toBe(1);
  });
});

describe("auth: OAuth2", () => {
  it("oauth2Url: path server + provider ter-encode + redirect; tanpa window → '/'", () => {
    const pb = new KancilBase("https://api.x.id");
    expect(pb.collection("users").oauth2Url("google")).toBe("https://api.x.id/api/collections/users/auth-with-oauth2/google?redirect=%2F");
    expect(pb.collection("users").oauth2Url("github", { redirect: "/app/login?a=1" })).toBe("https://api.x.id/api/collections/users/auth-with-oauth2/github?redirect=%2Fapp%2Flogin%3Fa%3D1");
  });

  it("oauth2Url memakai halaman saat ini bila satu origin dengan server", () => {
    vi.stubGlobal("window", { location: { origin: "https://app.x.id", pathname: "/masuk", search: "?next=1", assign: vi.fn() } });
    try {
      expect(new KancilBase("").collection("users").oauth2Url("google")).toContain("redirect=%2Fmasuk%3Fnext%3D1");
      expect(new KancilBase("https://app.x.id").collection("users").oauth2Url("google")).toContain("redirect=%2Fmasuk%3Fnext%3D1");
      expect(new KancilBase("https://api.lain.id").collection("users").oauth2Url("google")).toContain("redirect=%2F&".replace("&", "")); // beda origin → "/"
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("authWithOAuth2 mengalihkan peramban; di Node melempar petunjuk", () => {
    const assign = vi.fn();
    const pb = new KancilBase("", { fetch: mockFetch(() => json(200, {})) });
    expect(() => pb.collection("users").authWithOAuth2("google")).toThrow(/peramban/);
    vi.stubGlobal("window", { location: { origin: "http://h", pathname: "/", search: "", assign } });
    try {
      pb.collection("users").authWithOAuth2("google", { redirect: "/cb" });
      expect(assign).toHaveBeenCalledWith("/api/collections/users/auth-with-oauth2/google?redirect=%2Fcb");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("authWithOAuth2Code menukar kode jadi sesi", async () => {
    const sess = authResponse();
    const f = mockFetch(() => json(200, sess));
    const pb = new KancilBase("", { fetch: f });
    expect(await pb.collection("users").authWithOAuth2Code("kode-1")).toEqual(sess);
    expect(callOf(f, 0)[0]).toBe("/api/collections/users/auth-with-oauth2-code");
    expect(bodyOf(callOf(f, 0)[1])).toEqual({ code: "kode-1" });
    expect(pb.authStore.get()).toEqual(sess);
  });

  it("kode kedaluwarsa → 400 dengan data.code oauth_state_mismatch", async () => {
    const f = mockFetch(() => json(400, { code: 400, message: "Kode login OAuth2 tidak valid atau sudah kedaluwarsa. Silakan ulangi.", data: { code: "oauth_state_mismatch" } }));
    const e = await rejects(new KancilBase("", { fetch: f }).collection("users").authWithOAuth2Code("x"));
    expect(e.reason).toBe("oauth_state_mismatch");
  });

  it("completeOAuth2: null tanpa parameter; ?oauth_code ditukar; ?error melempar dengan reason; URL dibersihkan", async () => {
    const sess = authResponse();
    const f = mockFetch(() => json(200, sess));
    const pb = new KancilBase("", { fetch: f });
    const users = pb.collection("users");
    expect(await users.completeOAuth2("?foo=1")).toBeNull();
    expect(f).not.toHaveBeenCalled();
    expect(await users.completeOAuth2("?oauth_code=abc&provider=google")).toEqual(sess);
    expect(bodyOf(callOf(f, 0)[1])).toEqual({ code: "abc" });

    const e = await rejects(users.completeOAuth2("?error=access_denied&provider=google"));
    expect(e).toMatchObject({ status: 400 });
    expect(e.reason).toBe("access_denied");

    const replaceState = vi.fn();
    vi.stubGlobal("window", { location: { origin: "http://h", pathname: "/masuk", search: "?oauth_code=zzz&provider=google&tab=2", assign: vi.fn() }, history: { replaceState } });
    try {
      await users.completeOAuth2();
      expect(replaceState).toHaveBeenCalledWith(null, "", "/masuk?tab=2");
      expect(bodyOf(callOf(f, 1)[1])).toEqual({ code: "zzz" });
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("popup: membaca ?oauth_code dari popup satu origin lalu menutupnya; ditutup pengguna → dibatalkan", async () => {
    vi.useFakeTimers();
    const sess = authResponse();
    const f = mockFetch(() => json(200, sess));
    const pb = new KancilBase("", { fetch: f });
    const popup = { closed: false, close: vi.fn(() => { popup.closed = true; }), location: { search: "" } };
    const open = vi.fn(() => popup);
    vi.stubGlobal("window", { location: { origin: "http://h", pathname: "/", search: "", assign: vi.fn() }, open });
    try {
      const p = pb.collection("users").authWithOAuth2Popup("google", { redirect: "/cb" });
      expect(open).toHaveBeenCalledWith("/api/collections/users/auth-with-oauth2/google?redirect=%2Fcb", "kancilbase-oauth", "width=500,height=650");
      await vi.advanceTimersByTimeAsync(500); // masih di domain provider (lintas-origin)
      popup.location = { get search(): string { throw new DOMException("lintas origin", "SecurityError"); } };
      await vi.advanceTimersByTimeAsync(500);
      popup.location = { search: "?oauth_code=pop&provider=google" };
      await vi.advanceTimersByTimeAsync(300);
      expect(await p).toEqual(sess);
      expect(popup.close).toHaveBeenCalled();

      const popup2 = { closed: false, close: vi.fn(), location: { search: "" } };
      open.mockReturnValueOnce(popup2 as never);
      const p2 = rejects(pb.collection("users").authWithOAuth2Popup("google"));
      popup2.closed = true;
      await vi.advanceTimersByTimeAsync(300);
      const e = await p2;
      expect(e.isAbort).toBe(true);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("popup diblokir → error", async () => {
    vi.stubGlobal("window", { location: { origin: "http://h", pathname: "/", search: "", assign: vi.fn() }, open: () => null });
    try {
      const e = await rejects(new KancilBase("").collection("users").authWithOAuth2Popup("google"));
      expect(e.message).toMatch(/Popup/);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("auth: verifikasi email & reset password", () => {
  it("request/confirm memakai path dan body sesuai server, tanpa Authorization", async () => {
    const f = mockFetch((url) => {
      if (url.endsWith("/confirm-verification")) return json(200, { email: "a@b.id", verified: true });
      if (url.endsWith("/confirm-password-reset")) return json(200, { email: "a@b.id" });
      return new Response(null, { status: 204 });
    });
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(authResponse());
    const u = pb.collection("users");
    expect(await u.requestVerification("a@b.id")).toBeUndefined();
    expect(await u.confirmVerification("tok")).toEqual({ email: "a@b.id", verified: true });
    expect(await u.requestPasswordReset("a@b.id")).toBeUndefined();
    expect(await u.confirmPasswordReset("tok", "Passw0rd!!x", "Passw0rd!!x")).toEqual({ email: "a@b.id" });
    const calls = f.mock.calls.map((_, i) => callOf(f, i));
    expect(calls.map(([url, i]) => `${i.method} ${url}`)).toEqual([
      "POST /api/collections/users/request-verification",
      "POST /api/collections/users/confirm-verification",
      "POST /api/collections/users/request-password-reset",
      "POST /api/collections/users/confirm-password-reset",
    ]);
    expect(bodyOf(calls[0]![1])).toEqual({ email: "a@b.id" });
    expect(bodyOf(calls[1]![1])).toEqual({ token: "tok" });
    expect(bodyOf(calls[3]![1])).toEqual({ token: "tok", password: "Passw0rd!!x", passwordConfirm: "Passw0rd!!x" });
    expect(calls.every(([, i]) => authedHeader(i) === undefined)).toBe(true);
  });

  it("token tidak berlaku → 400 reason invalid_token; password lemah → fieldErrors.password", async () => {
    const f = mockFetch((url) =>
      url.endsWith("/confirm-verification")
        ? json(400, { code: 400, message: "Tautan verifikasi tidak berlaku lagi. Minta tautan baru.", data: { code: "invalid_token" } })
        : json(400, { code: 400, message: "Periksa kembali isian form.", data: { password: { message: "Password minimal 10 karakter." }, code: "validation" } }));
    const u = new KancilBase("", { fetch: f }).collection("users");
    expect((await rejects(u.confirmVerification("x"))).reason).toBe("invalid_token");
    expect((await rejects(u.confirmPasswordReset("x", "a", "a"))).fieldErrors).toEqual({ password: "Password minimal 10 karakter." });
  });
});

describe("LocalStorageAuthStore", () => {
  function fakeStorage() {
    const m = new Map<string, string>();
    return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k), m } as unknown as Storage & { m: Map<string, string> };
  }

  it("menyimpan, membaca ulang, menghapus, dan memberi tahu pendengar", () => {
    const ls = fakeStorage();
    vi.stubGlobal("localStorage", ls);
    try {
      const a = new LocalStorageAuthStore("k");
      const b = new LocalStorageAuthStore("k"); // "tab" lain berbagi storage
      const seen: (string | null)[] = [];
      a.onChange((s) => seen.push(s?.token ?? null));
      const sess = authResponse();
      a.set(sess);
      expect(JSON.parse(ls.m.get("k")!)).toEqual(sess);
      expect(b.get()).toEqual(sess);
      a.set(null);
      expect(ls.m.has("k")).toBe(false);
      expect(b.get()).toBeNull();
      expect(seen).toEqual([sess.token, null]);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("data rusak diperlakukan sebagai tanpa sesi; localStorage hilang/melempar → jatuh ke memori", () => {
    const ls = fakeStorage();
    ls.m.set("k", "{bukan json");
    vi.stubGlobal("localStorage", ls);
    try {
      expect(new LocalStorageAuthStore("k").get()).toBeNull();
      ls.m.set("k", JSON.stringify({ foo: 1 }));
      expect(new LocalStorageAuthStore("k").get()).toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
    const sess = authResponse();
    const mem = new LocalStorageAuthStore("k"); // Node: tidak ada localStorage
    mem.set(sess);
    expect(mem.get()).toEqual(sess);
    vi.stubGlobal("localStorage", { getItem: () => { throw new Error("diblokir"); }, setItem: () => { throw new Error("diblokir"); }, removeItem: () => undefined });
    try {
      const blocked = new LocalStorageAuthStore("k");
      blocked.set(sess);
      expect(blocked.get()).toEqual(sess);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("event storage dari tab lain memicu onChange", () => {
    const ls = fakeStorage();
    const handlers: ((e: { key: string | null }) => void)[] = [];
    vi.stubGlobal("localStorage", ls);
    vi.stubGlobal("addEventListener", (_t: string, fn: (e: { key: string | null }) => void) => handlers.push(fn));
    try {
      const s = new LocalStorageAuthStore("k");
      const seen: (string | null)[] = [];
      s.onChange((st) => seen.push(st?.token ?? null));
      const sess = authResponse();
      ls.m.set("k", JSON.stringify(sess));
      handlers[0]!({ key: "k" });
      handlers[0]!({ key: "lain" });
      ls.m.delete("k");
      handlers[0]!({ key: null });
      expect(seen).toEqual([sess.token, null]);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
