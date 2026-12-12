import { describe, expect, it } from "vitest";
import { client, KancilError, newUser, uniq, type AuthState } from "./helpers.js";

const rejects = (p: Promise<unknown>) => p.then(() => { throw new Error("harus gagal"); }, (e: unknown) => e as KancilError);

describe("auth (server sungguhan)", () => {
  it("daftar, login, sesi tersimpan; record login tidak membocorkan password", async () => {
    const { pb, email } = await newUser();
    const s = pb.authStore.get()!;
    expect(s.collection).toBe("users");
    expect(s.record.email).toBe(email);
    expect(s.record).not.toHaveProperty("password_hash");
    expect(s.token).toBeTruthy();
    expect(s.refreshToken).toBeTruthy();
    expect(Date.parse(s.expiresAt)).toBeGreaterThan(Date.now());
    expect(Date.parse(s.refreshExpiresAt)).toBeGreaterThan(Date.parse(s.expiresAt));
  });

  it("password salah → 400 dengan remainingAttempts; akun tak dikenal → pesan sama", async () => {
    const { email } = await newUser();
    const pb = client();
    const e1 = await rejects(pb.collection("users").authWithPassword(email, "salah-total-999"));
    expect(e1.status).toBe(400);
    expect(typeof e1.data.remainingAttempts).toBe("number");
    const e2 = await rejects(pb.collection("users").authWithPassword(`${uniq("nobody")}@contoh.id`, "salah-total-999"));
    expect(e2.message).toBe(e1.message);
    expect(pb.authStore.get()).toBeNull();
  });

  it("validasi: email kosong → fieldErrors.email", async () => {
    const e = await rejects(client().collection("users").authWithPassword("", ""));
    expect(e.status).toBe(400);
    expect(Object.keys(e.fieldErrors)).toEqual(expect.arrayContaining(["email", "password"]));
  });

  it("listAuthMethods: password, provider OAuth2 belum dikonfigurasi, email nonaktif, pendaftaran terbuka", async () => {
    const m = await client().collection("users").listAuthMethods();
    expect(m.password).toBe(true);
    expect(m.emailEnabled).toBe(false);
    expect(m.signupOpen).toBe(true);
    expect(m.oauth2.map((p) => p.name)).toEqual(expect.arrayContaining(["google", "github"]));
    expect(m.oauth2.every((p) => !p.configured)).toBe(true);
  });

  it("authRefresh merotasi refresh token; token lama tidak bisa dipakai lagi (bukan lewat SDK)", async () => {
    const { pb } = await newUser();
    const before = pb.authStore.get()!;
    const after = await pb.collection("users").authRefresh();
    expect(after.refreshToken).not.toBe(before.refreshToken);
    expect(after.token).not.toBe(before.token);
    expect(pb.authStore.get()).toEqual(after);
    expect(after.refreshExpiresAt).toBe(before.refreshExpiresAt); // masa sesi tidak bergeser

    // Pakai refresh token lama langsung ke server: ditolak (dan dianggap pencurian → sesi dicabut).
    const raw = await fetch(`${pb.baseUrl}/api/collections/users/auth-refresh`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ refreshToken: before.refreshToken }) });
    expect(raw.status).toBe(401);
  });

  it("refresh bersamaan: banyak panggilan → satu rotasi, sesi tetap sah sesudahnya", async () => {
    const { pb } = await newUser();
    const first = pb.authStore.get()!;
    const results = await Promise.all(Array.from({ length: 8 }, () => pb.collection("users").authRefresh()));
    expect(new Set(results.map((r) => r.refreshToken)).size).toBe(1); // semua berbagi satu hasil
    expect(results[0]!.refreshToken).not.toBe(first.refreshToken);
    // Bila SDK mengirim refresh token lama dua kali, sesi sudah dicabut oleh server; ini membuktikan tidak terjadi.
    await pb.collection("users").authRefresh();
    expect((await pb.collection("users").getList(1, 1)).page).toBe(1);
  });

  it("token akses rusak/kedaluwarsa → 401 → SDK refresh otomatis sekali dan permintaan berhasil", async () => {
    const { pb } = await newUser();
    const s = pb.authStore.get()!;
    let refreshes = 0;
    const seen: AuthState[] = [];
    pb.authStore.onChange((st) => { if (st) seen.push(st); });
    pb.authStore.set({ ...s, token: "bukan.jwt.valid" });
    refreshes -= 1; // set manual di atas memicu onChange sekali
    // Tiga permintaan serentak dengan token rusak → satu refresh.
    const res = await Promise.all([1, 2, 3].map(() => pb.collection("notes").getList(1, 1)));
    expect(res.every((r) => r.page === 1)).toBe(true);
    refreshes += seen.length;
    expect(refreshes).toBe(1);
    expect(pb.authStore.get()!.token).not.toBe("bukan.jwt.valid");
    expect(pb.authStore.get()!.refreshToken).not.toBe(s.refreshToken);
  });

  it("logout mencabut sesi di server: token lama → 401 dan refresh token tak berlaku", async () => {
    const { pb } = await newUser();
    const s = pb.authStore.get()!;
    await pb.collection("users").logout();
    expect(pb.authStore.get()).toBeNull();
    const raw = await fetch(`${pb.baseUrl}/api/collections/notes/records`, { headers: { Authorization: `Bearer ${s.token}` } });
    expect(raw.status).toBe(401);
    const ref = await fetch(`${pb.baseUrl}/api/collections/users/auth-refresh`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ refreshToken: s.refreshToken }) });
    expect(ref.status).toBe(401);
    await pb.collection("users").logout(); // tanpa sesi: aman
  });

  it("logout({all}) mencabut semua perangkat", async () => {
    const { pb, email, password } = await newUser();
    const other = client();
    await other.collection("users").authWithPassword(email, password);
    await pb.collection("users").logout({ all: true });
    expect((await rejects(other.collection("notes").getList(1, 1))).status).toBe(401);
    expect(other.authStore.get()).toBeNull(); // refresh ditolak → sesi lokal dihapus
  });

  it("sesi kedaluwarsa/dicabut saat refresh → authStore dikosongkan dan error 401 sampai ke pemanggil", async () => {
    const { pb } = await newUser();
    pb.authStore.set({ ...pb.authStore.get()!, token: "rusak", refreshToken: "refresh-yang-tidak-ada" });
    const e = await rejects(pb.collection("notes").getList(1, 1));
    expect(e.status).toBe(401);
    expect(pb.authStore.get()).toBeNull();
  });

  it("OAuth2: URL awal menunjuk server; kode palsu → 400 state_mismatch; error dari redirect → KancilError", async () => {
    const pb = client();
    const url = pb.collection("users").oauth2Url("google", { redirect: "/masuk" });
    expect(url).toBe(`${pb.baseUrl}/api/collections/users/auth-with-oauth2/google?redirect=%2Fmasuk`);
    // Provider belum dikonfigurasi: server mengalihkan kembali ke redirect dengan ?error=
    const res = await fetch(url, { redirect: "manual" });
    expect(res.status).toBe(302);
    const loc = new URL(res.headers.get("location")!, pb.baseUrl);
    expect(loc.pathname).toBe("/masuk");
    expect(loc.searchParams.get("error")).toBeTruthy();
    const e = await rejects(pb.collection("users").completeOAuth2(loc.search));
    expect(e.status).toBe(400);
    expect(e.reason).toBe(loc.searchParams.get("error"));
    const bad = await rejects(pb.collection("users").authWithOAuth2Code("kode-palsu"));
    expect(bad.status).toBe(400);
    expect(bad.reason).toBe("state_mismatch");
  });

  it("verifikasi & reset: token palsu → 400 invalid_token; permintaan email tanpa SMTP → galat server yang jelas", async () => {
    const u = client().collection("users");
    expect((await rejects(u.confirmVerification("token-palsu"))).reason).toBe("invalid_token");
    const reset = await rejects(u.confirmPasswordReset("token-palsu", "Rahasia-baru-12345", "Rahasia-baru-12345"));
    expect(reset.status).toBe(400);
    expect(reset.reason).toBe("invalid_token");
    const req = await rejects(u.requestPasswordReset("siapa@contoh.id"));
    expect(req).toBeInstanceOf(KancilError);
    expect(req.status).toBeGreaterThanOrEqual(400);
    const bad = await rejects(u.requestPasswordReset("bukan-email"));
    expect(bad.status).toBe(400);
    expect(bad.fieldErrors.email).toBeTruthy();
  });

  it("collection bukan auth → 404 KancilError", async () => {
    const e = await rejects(client().collection("posts").authWithPassword("a@b.id", "x"));
    expect(e.status).toBe(404);
  });
});
