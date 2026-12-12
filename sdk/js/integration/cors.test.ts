import { describe, expect, it } from "vitest";
import { baseUrl, client, KancilError, newUser } from "./helpers.js";

const ORIGIN = "http://app.test";
const get = (path: string, headers: Record<string, string> = {}, method = "GET") => fetch(baseUrl() + path, { method, headers });

describe("CORS dan header yang dipakai SDK (server dengan KANCIL_CORS_ORIGINS)", () => {
  it("origin terdaftar: dipantulkan dengan kredensial; header yang dibaca SDK diekspos", async () => {
    const res = await get("/api/collections/posts/records", { Origin: ORIGIN });
    expect(res.status).toBe(200);
    expect(res.headers.get("access-control-allow-origin")).toBe(ORIGIN);
    expect(res.headers.get("access-control-allow-credentials")).toBe("true");
    const expose = (res.headers.get("access-control-expose-headers") ?? "").toLowerCase();
    for (const h of ["x-request-id", "retry-after", "etag", "content-disposition"]) expect(expose).toContain(h);
  });

  it("preflight: Authorization, Content-Type, Last-Event-ID diizinkan; origin asing ditolak 403 cors_origin_denied", async () => {
    const ok = await get("/api/realtime", { Origin: ORIGIN, "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "authorization,last-event-id" }, "OPTIONS");
    expect(ok.status).toBe(204);
    const allow = (ok.headers.get("access-control-allow-headers") ?? "").toLowerCase();
    for (const h of ["authorization", "content-type", "last-event-id"]) expect(allow).toContain(h);
    expect(ok.headers.get("access-control-allow-methods")).toContain("PATCH");

    const bad = await get("/api/collections/posts/records", { Origin: "http://jahat.test", "Access-Control-Request-Method": "POST" }, "OPTIONS");
    expect(bad.status).toBe(403);
    expect(bad.headers.get("access-control-allow-origin")).toBeNull();
    expect(((await bad.json()) as { data: { code: string } }).data.code).toBe("cors_origin_denied");
  });

  it("endpoint admin dan setup tidak pernah diberi header CORS; SSE dan berkas ya", async () => {
    expect((await get("/api/admin/setup", { Origin: ORIGIN })).headers.get("access-control-allow-origin")).toBeNull();
    expect((await get("/api/collections/users/auth-methods", { Origin: ORIGIN })).headers.get("access-control-allow-origin")).toBe(ORIGIN);
    const sse = await fetch(`${baseUrl()}/api/realtime?topics=posts`, { headers: { Origin: ORIGIN } });
    expect(sse.headers.get("access-control-allow-origin")).toBe(ORIGIN);
    await sse.body?.cancel();
  });

  it("KancilError.requestId berasal dari header X-Request-Id; format error baku {code, message, data}", async () => {
    const e = await client({ headers: { Origin: ORIGIN } }).collection("tidak_ada").getList(1, 1).then(() => null, (x: unknown) => x as KancilError);
    expect(e).toBeInstanceOf(KancilError);
    expect(e).toMatchObject({ status: 404, code: 404 });
    expect(e!.requestId).toMatch(/\S+/);
    expect(typeof e!.message).toBe("string");
    expect(e!.data).toEqual({});
  });

  it("Retry-After dibaca dari 429 login (pembatas percobaan masuk)", async () => {
    const { email } = await newUser("rl");
    const pb = client();
    let err: KancilError | undefined;
    for (let i = 0; i < 20 && !err; i++) {
      err = await pb.collection("users").authWithPassword(email, `salah-${i}-xxxxxx`).then(() => undefined, (x: unknown) => (x as KancilError).status === 429 ? (x as KancilError) : undefined);
    }
    expect(err, "harus kena batas percobaan masuk").toBeDefined();
    expect(err!.isRateLimited).toBe(true);
    expect(err!.retryAfter).toBeGreaterThan(0);
  });
});
