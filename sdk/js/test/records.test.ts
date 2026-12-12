import { describe, expect, it } from "vitest";
import { KancilBase, type KancilError, type ListResult, type RecordOf } from "../src/index.js";
import { authedHeader, authResponse, bodyOf, callOf, json, mockFetch } from "./helpers.js";

interface Post { title: string; views?: number }
const rejects = (p: Promise<unknown>) => p.then(() => { throw new Error("harus gagal"); }, (e: unknown) => e as KancilError);
const rec = (id: string, extra: Record<string, unknown> = {}) => ({ id, title: `t-${id}`, created_at: "2025-01-01T00:00:00Z", updated_at: "2025-01-01T00:00:00Z", ...extra });
const list = (items: unknown[], over: Record<string, unknown> = {}) => ({ page: 1, perPage: 30, totalItems: items.length, totalPages: 1, items, ...over });
const q = (url: string) => new URL(url, "http://x").searchParams;

describe("records: baca", () => {
  it("getList → GET /records dengan page, perPage, filter, sort, expand, fields; array di-join dengan koma", async () => {
    const f = mockFetch(() => json(200, list([rec("a")])));
    const pb = new KancilBase("", { fetch: f });
    const res: ListResult<RecordOf<Post>> = await pb.collection<Post>("posts").getList(2, 10, {
      filter: pb.filter("title ~ {:q}", { q: "x" }), sort: "-created_at,title", expand: ["author", "comments.user"], fields: "id,title", skipTotal: true,
    });
    expect(res.items[0]?.title).toBe("t-a");
    const [url, init] = callOf(f, 0);
    expect(init.method).toBe("GET");
    expect(url.startsWith("/api/collections/posts/records?")).toBe(true);
    expect(Object.fromEntries(q(url))).toEqual({ page: "2", perPage: "10", filter: "title ~ 'x'", sort: "-created_at,title", expand: "author,comments.user", fields: "id,title", skipTotal: "true" });
  });

  it("default page 1 / perPage 30; opsi kosong tidak dikirim; Authorization ikut", async () => {
    const f = mockFetch(() => json(200, list([])));
    const pb = new KancilBase("", { fetch: f });
    pb.authStore.set(authResponse());
    await pb.collection("posts").getList();
    expect(Object.fromEntries(q(callOf(f, 0)[0]))).toEqual({ page: "1", perPage: "30" });
    expect(authedHeader(callOf(f, 0)[1])).toMatch(/^Bearer /);
  });

  it("getFullList mengiterasi halaman sampai habis (batch dijepit 1–500, skipTotal)", async () => {
    const all = Array.from({ length: 450 }, (_, i) => rec(`r${i}`));
    const f = mockFetch((url) => {
      const p = q(url);
      const page = Number(p.get("page")), per = Number(p.get("perPage"));
      return json(200, list(all.slice((page - 1) * per, page * per), { page, perPage: per, totalItems: -1, totalPages: -1 }));
    });
    const pb = new KancilBase("", { fetch: f });
    const out = await pb.collection<Post>("posts").getFullList({ filter: "views > 1", sort: "id" });
    expect(out.map((r) => r.id)).toEqual(all.map((r) => r.id));
    expect(f.mock.calls.length).toBe(3); // 200 + 200 + 50
    expect(q(callOf(f, 0)[0]).get("skipTotal")).toBe("true");
    expect(q(callOf(f, 2)[0]).get("filter")).toBe("views > 1");

    const g = mockFetch((url) => json(200, list([], { perPage: Number(q(url).get("perPage")) })));
    const pb2 = new KancilBase("", { fetch: g });
    expect(await pb2.collection("posts").getFullList({ batch: 9999 })).toEqual([]);
    expect(q(callOf(g, 0)[0]).get("perPage")).toBe("500");
    await pb2.collection("posts").getFullList({ batch: 0 });
    expect(q(callOf(g, 1)[0]).get("perPage")).toBe("1");
  });

  it("getFullList: jumlah pas kelipatan batch → satu permintaan tambahan kosong", async () => {
    const f = mockFetch((url) => json(200, list(Number(q(url).get("page")) === 1 ? [rec("a"), rec("b")] : [])));
    const out = await new KancilBase("", { fetch: f }).collection("posts").getFullList({ batch: 2 });
    expect(out.length).toBe(2);
    expect(f.mock.calls.length).toBe(2);
  });

  it("getFirstListItem: perPage 1 dengan filter; kosong → 404", async () => {
    const f = mockFetch((url) => json(200, list(q(url).get("filter") === "slug = 'ada'" ? [rec("a")] : [])));
    const pb = new KancilBase("", { fetch: f });
    const posts = pb.collection<Post>("posts");
    expect((await posts.getFirstListItem(pb.filter("slug = {:s}", { s: "ada" }), { expand: "author" })).id).toBe("a");
    expect(Object.fromEntries(q(callOf(f, 0)[0]))).toMatchObject({ page: "1", perPage: "1", skipTotal: "true", expand: "author" });
    const e = await rejects(posts.getFirstListItem("slug = 'nope'"));
    expect(e).toMatchObject({ status: 404, code: 404 });
    expect(e.isNotFound).toBe(true);
  });

  it("getOne meng-encode id, membawa expand/fields; 404 → KancilError", async () => {
    const f = mockFetch((url) => (url.includes("hilang") ? json(404, { code: 404, message: "Record tidak ditemukan.", data: {} }) : json(200, rec("a/b"))));
    const pb = new KancilBase("", { fetch: f });
    await pb.collection("posts").getOne("a/b", { expand: "author", fields: ["id", "title"] });
    expect(callOf(f, 0)[0]).toBe("/api/collections/posts/records/a%2Fb?expand=author&fields=id%2Ctitle");
    const e = await rejects(pb.collection("posts").getOne("hilang"));
    expect(e.isNotFound).toBe(true);
  });
});

describe("records: tulis", () => {
  it("create → POST JSON, mengembalikan record; update → PATCH; delete → DELETE 204", async () => {
    const f = mockFetch((_url, init) => {
      if (init.method === "DELETE") return new Response(null, { status: 204 });
      return json(200, rec("n1", bodyOf(init)));
    });
    const pb = new KancilBase("", { fetch: f });
    const posts = pb.collection<Post>("posts");
    const created = await posts.create({ title: "Halo" }, { expand: "author" });
    expect(created).toMatchObject({ id: "n1", title: "Halo" });
    const updated = await posts.update("n1", { views: 3 }, { fields: "id,views" });
    expect(updated.views).toBe(3);
    expect(await posts.delete("n1")).toBeUndefined();
    const calls = f.mock.calls.map((_, i) => callOf(f, i));
    expect(calls.map(([u, i]) => `${i.method} ${u}`)).toEqual([
      "POST /api/collections/posts/records?expand=author",
      "PATCH /api/collections/posts/records/n1?fields=id%2Cviews",
      "DELETE /api/collections/posts/records/n1",
    ]);
    expect((calls[0]![1].headers as Record<string, string>)["Content-Type"]).toBe("application/json");
  });

  it("FormData dikirim apa adanya (tanpa Content-Type manual)", async () => {
    const f = mockFetch(() => json(200, rec("n1")));
    const fd = new FormData();
    fd.set("title", "x");
    await new KancilBase("", { fetch: f }).collection("posts").create(fd);
    expect(callOf(f, 0)[1].body).toBe(fd);
    expect((callOf(f, 0)[1].headers as Record<string, string>)["Content-Type"]).toBeUndefined();
  });
});

describe("records: error bertipe", () => {
  const cases: [number, Record<string, unknown>, (e: KancilError) => boolean][] = [
    [401, { code: 401, message: "Perlu login.", data: {} }, (e) => e.isUnauthorized],
    [403, { code: 403, message: "Tidak diizinkan.", data: {} }, (e) => e.isForbidden],
    [404, { code: 404, message: "Record tidak ditemukan.", data: {} }, (e) => e.isNotFound],
    [400, { code: 400, message: "Data tidak valid: title: wajib diisi", data: { title: { message: "wajib diisi" }, views: { message: "harus angka", code: "invalid_number" } } }, (e) => e.isBadRequest],
  ];
  for (const [status, body, is] of cases) {
    it(`${status} → KancilError dengan pembantu bertipe`, async () => {
      const f = mockFetch(() => json(status, body));
      const e = await rejects(new KancilBase("", { fetch: f }).collection("posts").create({ title: "" }));
      expect(e).toMatchObject({ name: "KancilError", status, code: status, message: body.message });
      expect(is(e)).toBe(true);
    });
  }

  it("400 per field: fieldErrors dan fieldDetails (sub-kode)", async () => {
    const f = mockFetch(() => json(400, { code: 400, message: "Data tidak valid", data: { title: { message: "wajib diisi" }, views: { message: "harus angka", code: "invalid_number" }, code: "x" } }));
    const e = await rejects(new KancilBase("", { fetch: f }).collection("posts").create({}));
    expect(e.fieldErrors).toEqual({ title: "wajib diisi", views: "harus angka" });
    expect(e.fieldDetails.views).toEqual({ message: "harus angka", code: "invalid_number" });
  });

  it("filter/sort ditolak server: data.filter {code, message, pos}", async () => {
    const f = mockFetch(() => json(400, { code: 400, message: "Field “nope” tidak ada di posts", data: { filter: { code: "invalid_filter", message: "Field “nope” tidak ada di posts", pos: 0 } } }));
    const e = await rejects(new KancilBase("", { fetch: f }).collection("posts").getList(1, 10, { filter: "nope = 1" }));
    expect(e.fieldDetails.filter).toMatchObject({ code: "invalid_filter", pos: 0 });
  });

  it("409 (dirujuk record lain) dan 413 tetap KancilError dengan statusnya", async () => {
    const f = mockFetch(() => json(409, { code: 409, message: "Record masih dirujuk.", data: {} }));
    expect((await rejects(new KancilBase("", { fetch: f }).collection("posts").delete("a"))).status).toBe(409);
  });
});
