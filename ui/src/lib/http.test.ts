import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, buildUrl, request, resetHttpForTests, restoreSession } from "@/lib/http";
import { REFRESH_KEY, clearSession, getAccessToken, onLogout, readPersisted, resetSessionStoreForTests, setSession, type AuthResponse } from "@/lib/sessionStore";

class MemoryStorage {
  private m = new Map<string, string>();
  getItem(k: string) {
    return this.m.get(k) ?? null;
  }
  setItem(k: string, v: string) {
    this.m.set(k, v);
  }
  removeItem(k: string) {
    this.m.delete(k);
  }
}

function auth(token: string, refresh: string): AuthResponse {
  return {
    token,
    refreshToken: refresh,
    collection: "_superusers",
    record: { id: "su1", email: "a@b.id" },
    expiresAt: "2030-01-01T00:00:00Z",
    refreshExpiresAt: "2030-02-01T00:00:00Z",
  };
}

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

/** Tunggu promise ditolak dan kembalikan ApiError-nya. */
const rejection = (p: Promise<unknown>) =>
  p.then(
    () => {
      throw new Error("seharusnya ditolak");
    },
    (e: unknown) => e as ApiError,
  );

const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  vi.stubGlobal("localStorage", new MemoryStorage());
  vi.stubGlobal("fetch", fetchMock);
  fetchMock.mockReset();
  resetSessionStoreForTests();
  resetHttpForTests();
});
afterEach(() => vi.unstubAllGlobals());

const authHeader = (i: number) => (fetchMock.mock.calls[i][1]?.headers as Record<string, string>).Authorization;

describe("buildUrl", () => {
  it("melewati nilai kosong dan mengulang array", () => {
    expect(buildUrl("/api/x", { a: 1, b: "", c: undefined, d: ["x", "y"] })).toBe("/api/x?a=1&d=x&d=y");
    expect(buildUrl("/api/x?z=1", { a: 2 })).toBe("/api/x?z=1&a=2");
  });
});

describe("parsing error baku", () => {
  it("menjadi ApiError dengan code, message, data, dan fieldErrors", async () => {
    fetchMock.mockResolvedValueOnce(json(400, { code: 400, message: "Periksa kembali isian form.", data: { email: { message: "Wajib." } } }));
    const err = await rejection(request("POST", "/api/x", { body: {}, auth: false }));
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 400, code: 400, message: "Periksa kembali isian form." });
    expect(err.fieldErrors).toEqual({ email: "Wajib." });
  });

  it("membaca Retry-After pada 429", async () => {
    fetchMock.mockResolvedValueOnce(json(429, { code: 429, message: "Terlalu banyak", data: { retryAfter: 9 } }, { "Retry-After": "12" }));
    const err = await rejection(request("POST", "/api/x", { auth: false }));
    expect(err.retryAfter).toBe(12);
  });

  it("badan non-JSON (502 proxy) tetap jadi ApiError", async () => {
    fetchMock.mockResolvedValueOnce(new Response("<html>bad gateway</html>", { status: 502 }));
    const err = await rejection(request("GET", "/api/x", { auth: false }));
    expect(err).toMatchObject({ status: 502, message: "Permintaan gagal (502)." });
  });

  it("jaringan putus → status 0", async () => {
    fetchMock.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const err = await rejection(request("GET", "/api/x", { auth: false }));
    expect(err.isNetwork).toBe(true);
  });

  it("204 mengembalikan undefined", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    expect(await request("DELETE", "/api/x", { auth: false })).toBeUndefined();
  });
});

describe("token & refresh berotasi", () => {
  it("memasang Authorization dari sesi dan menyimpan refresh token terpisah dari access token", async () => {
    setSession(auth("access-1", "refresh-1"));
    expect(localStorage.getItem(REFRESH_KEY)).not.toContain("access-1");
    expect(readPersisted()?.refreshToken).toBe("refresh-1");
    fetchMock.mockResolvedValueOnce(json(200, { ok: 1 }));
    await request("GET", "/api/admin/overview");
    expect(authHeader(0)).toBe("Bearer access-1");
  });

  it("401 → refresh sekali → ulangi dengan token baru", async () => {
    setSession(auth("old", "r1"));
    fetchMock
      .mockResolvedValueOnce(json(401, { code: 401, message: "x", data: {} }))
      .mockResolvedValueOnce(json(200, auth("new", "r2")))
      .mockResolvedValueOnce(json(200, { ok: true }));
    expect(await request("GET", "/api/admin/overview")).toEqual({ ok: true });
    expect(fetchMock.mock.calls[1][0]).toBe("/api/collections/_superusers/auth-refresh");
    expect(JSON.parse(fetchMock.mock.calls[1][1]?.body as string)).toEqual({ refreshToken: "r1" });
    expect(authHeader(2)).toBe("Bearer new");
    expect(readPersisted()?.refreshToken).toBe("r2"); // rotasi tersimpan
  });

  it("antrean: banyak 401 bersamaan hanya satu auth-refresh", async () => {
    setSession(auth("old", "r1"));
    let refreshes = 0;
    fetchMock.mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith("/auth-refresh")) {
        refreshes++;
        await new Promise((r) => setTimeout(r, 5));
        return json(200, auth("new", "r2"));
      }
      const bearer = (init?.headers as Record<string, string>).Authorization;
      return bearer === "Bearer new" ? json(200, { ok: true }) : json(401, { code: 401, message: "x", data: {} });
    });
    const results = await Promise.all([request("GET", "/api/a"), request("GET", "/api/b"), request("GET", "/api/c")]);
    expect(results).toHaveLength(3);
    expect(refreshes).toBe(1);
  });

  it("refresh ditolak (401) → logout global dengan alasan dari server, sesi dibersihkan", async () => {
    setSession(auth("old", "r1"));
    const reasons: string[] = [];
    onLogout((r) => reasons.push(r));
    fetchMock
      .mockResolvedValueOnce(json(401, { code: 401, message: "x", data: {} }))
      .mockResolvedValueOnce(json(401, { code: 401, message: "Sesi sudah berakhir.", data: { reason: "expired" } }));
    const err = await rejection(request("GET", "/api/admin/overview"));
    expect(err).toMatchObject({ status: 401 });
    expect(reasons).toEqual(["expired"]);
    expect(getAccessToken()).toBeNull();
    expect(readPersisted()).toBeNull();
  });

  it("refresh gagal karena jaringan/5xx tidak mengeluarkan pengguna", async () => {
    setSession(auth("old", "r1"));
    const reasons: string[] = [];
    onLogout((r) => reasons.push(r));
    fetchMock.mockResolvedValueOnce(json(401, { code: 401, message: "x", data: {} })).mockResolvedValueOnce(json(500, { code: 500, message: "boom", data: {} }));
    await expect(request("GET", "/api/admin/overview")).rejects.toMatchObject({ status: 500 });
    expect(reasons).toEqual([]);
    expect(readPersisted()?.refreshToken).toBe("r1");
  });

  it("401 setelah refresh berhasil tidak diulang lagi (tidak loop)", async () => {
    setSession(auth("old", "r1"));
    fetchMock
      .mockResolvedValueOnce(json(401, { code: 401, message: "x", data: {} }))
      .mockResolvedValueOnce(json(200, auth("new", "r2")))
      .mockResolvedValueOnce(json(401, { code: 401, message: "tetap 401", data: {} }));
    await expect(request("GET", "/api/admin/overview")).rejects.toMatchObject({ status: 401 });
    expect(fetchMock).toHaveBeenCalledTimes(3);
  });

  it("auth:false tidak mengirim token dan tidak me-refresh", async () => {
    setSession(auth("old", "r1"));
    fetchMock.mockResolvedValueOnce(json(401, { code: 401, message: "x", data: {} }));
    await expect(request("POST", "/api/collections/_superusers/auth-with-password", { auth: false, body: {} })).rejects.toMatchObject({ status: 401 });
    expect(authHeader(0)).toBeUndefined();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("restoreSession menukar refresh token tersimpan jadi access token", async () => {
    localStorage.setItem(REFRESH_KEY, JSON.stringify({ refreshToken: "r9", collection: "_superusers", record: { id: "x", email: "a@b.id" }, expiresAt: "", refreshExpiresAt: "" }));
    fetchMock.mockResolvedValueOnce(json(200, auth("fresh", "r10")));
    expect(await restoreSession()).toBe(true);
    expect(getAccessToken()).toBe("fresh");
  });

  it("clearSession(logout) memancarkan event dan menghapus refresh token", () => {
    setSession(auth("a", "r"));
    const reasons: string[] = [];
    onLogout((r) => reasons.push(r));
    clearSession("logout");
    expect(reasons).toEqual(["logout"]);
    expect(localStorage.getItem(REFRESH_KEY)).toBeNull();
  });
});

describe("403 not_superuser", () => {
  it("memancarkan event untuk halaman 403", async () => {
    const { onNotSuperuser } = await import("@/lib/http");
    setSession(auth("a", "r"));
    const seen = vi.fn();
    onNotSuperuser(seen);
    fetchMock.mockResolvedValueOnce(json(403, { code: 403, message: "Area admin hanya untuk superuser.", data: { code: "not_superuser" } }));
    await rejection(request("GET", "/api/admin/overview"));
    expect(seen).toHaveBeenCalledTimes(1);
  });
});
