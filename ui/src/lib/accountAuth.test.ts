import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { authRouteFromHash, confirmPasswordReset, inspectToken, requestPasswordReset, signUp } from "@/lib/accountAuth";

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => {
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

const lastBody = () => JSON.parse(fetchMock.mock.calls.at(-1)![1]!.body as string);

describe("authRouteFromHash", () => {
  // Format yang dibuat server: internal/api/account_mail.go link() → /_/#/auth/<verify|reset>?token=…&collection=…
  it("mengurai tautan email reset dan verifikasi dari server", () => {
    expect(authRouteFromHash("#/auth/reset?token=abc%2B1&collection=_superusers")).toEqual({ view: "reset", token: "abc+1", email: "", collection: "_superusers" });
    expect(authRouteFromHash("#/auth/verify?token=xyz&collection=users")).toEqual({ view: "verify", token: "xyz", email: "", collection: "users" });
  });
  it("collection bawaan users; bukan rute auth → null", () => {
    expect(authRouteFromHash("#/auth/forgot")?.collection).toBe("users");
    expect(authRouteFromHash("#/collections")).toBeNull();
  });
});

describe("panggilan API akun", () => {
  it("request-password-reset memakai collection dari URL dan tanpa Authorization", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    expect(await requestPasswordReset("_superusers", " admin@contoh.id ")).toEqual({ ok: true });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/collections/_superusers/request-password-reset");
    expect(lastBody()).toEqual({ email: "admin@contoh.id" });
    expect((fetchMock.mock.calls[0][1]!.headers as Record<string, string>).Authorization).toBeUndefined();
  });

  it("503 smtp_not_configured dan 429 dipetakan ke MailError", async () => {
    fetchMock.mockResolvedValueOnce(json(503, { code: 503, message: "Email belum diatur.", data: { code: "smtp_not_configured" } }));
    expect(await requestPasswordReset("users", "a@b.id")).toMatchObject({ ok: false, error: { status: 503, code: "smtp_not_configured" } });
    fetchMock.mockResolvedValueOnce(json(429, { code: 429, message: "Terlalu banyak", data: { retryAfter: 30 } }, { "Retry-After": "30" }));
    expect(await requestPasswordReset("users", "a@b.id")).toMatchObject({ ok: false, error: { status: 429, retryAfter: 30 } });
  });

  it("inspect-token memetakan state server", async () => {
    fetchMock.mockResolvedValueOnce(json(200, { state: "valid", email: "a@b.id", expiresAt: "2030-01-01T00:00:00Z" }));
    expect(await inspectToken("users", "password_reset", "t")).toMatchObject({ state: "valid", email: "a@b.id" });
    fetchMock.mockResolvedValueOnce(json(200, { state: "unknown" }));
    expect(await inspectToken("users", "password_reset", "t")).toEqual({ state: "invalid" });
    expect(lastBody()).toEqual({ type: "password_reset", token: "t" });
  });

  it("confirm-password-reset: token mati vs galat field", async () => {
    fetchMock.mockResolvedValueOnce(json(400, { code: 400, message: "Tautan reset tidak berlaku lagi.", data: { code: "invalid_token" } }));
    expect(await confirmPasswordReset("users", "t", "Kancil-2026-ok", "Kancil-2026-ok")).toMatchObject({ ok: false, error: { code: "invalid_token" } });
    fetchMock.mockResolvedValueOnce(json(400, { code: 400, message: "Periksa kembali isian form.", data: { code: "validation", password: { message: "Password terlalu umum. Pilih yang lebih unik." } } }));
    expect(await confirmPasswordReset("users", "t", "Kancil-2026-ok", "Kancil-2026-ok")).toMatchObject({ ok: false, error: { code: "validation", fields: { password: "Password terlalu umum. Pilih yang lebih unik." } } });
  });

  it("signUp: 403 → signup_closed; galat field dari server dipetakan", async () => {
    const v = { name: "Rani", email: "rani@contoh.id", password: "Kancil-2026-ok", confirm: "Kancil-2026-ok" };
    fetchMock.mockResolvedValueOnce(json(403, { code: 403, message: "Forbidden", data: {} }));
    expect(await signUp("users", v, true)).toMatchObject({ ok: false, error: { code: "signup_closed" } });
    fetchMock.mockResolvedValueOnce(json(400, { code: 400, message: "Periksa kembali isian form.", data: { email: { message: "Email sudah terdaftar." } } }));
    expect(await signUp("users", v, true)).toMatchObject({ ok: false, error: { fields: { email: "Email sudah terdaftar." } } });
    fetchMock.mockResolvedValueOnce(json(201, { id: "1", name: "Rani", email: "rani@contoh.id" }));
    expect(await signUp("users", v, false)).toMatchObject({ ok: true, verification: "unavailable" });
    expect(lastBody()).toMatchObject({ passwordConfirm: v.confirm, name: "Rani" });
  });
});
