import { describe, expect, it } from "vitest";
import type { KancilError} from "./helpers.js";
import { client, newUser, uniq } from "./helpers.js";

const rejects = (p: Promise<unknown>) => p.then(() => { throw new Error("harus gagal"); }, (e: unknown) => e as KancilError);

interface Post { title: string; views?: number; status?: string; owner?: string }

describe("records (server sungguhan)", () => {
  it("CRUD penuh dengan tipe generik; kolom sistem; hapus → 404", async () => {
    const { pb, id: uid } = await newUser();
    const posts = pb.collection<Post>("posts");
    const created = await posts.create({ title: "Halo", views: 1, owner: uid });
    expect(created).toMatchObject({ title: "Halo", views: 1, owner: uid });
    expect(created.id).toBeTruthy();
    expect(created.created_at).toBeTruthy();

    const got = await posts.getOne(created.id);
    expect(got.title).toBe("Halo");
    const upd = await posts.update(created.id, { views: 5 });
    expect(upd).toMatchObject({ id: created.id, title: "Halo", views: 5 });
    await posts.delete(created.id);
    const e = await rejects(posts.getOne(created.id));
    expect(e.isNotFound).toBe(true);
  });

  it("list berhalaman: page/perPage/totalItems/totalPages, skipTotal = -1, halaman di luar jangkauan kosong; getFullList mengiterasi semua", async () => {
    const { pb, id: uid } = await newUser();
    const tag = uniq("pg");
    const posts = pb.collection<Post>("posts");
    for (let i = 0; i < 25; i++) await posts.create({ title: `${tag}-${String(i).padStart(2, "0")}`, views: i, owner: uid });
    const filter = pb.filter("title ~ {:t}", { t: tag });

    const p1 = await posts.getList(1, 10, { filter, sort: "title" });
    expect(p1).toMatchObject({ page: 1, perPage: 10, totalItems: 25, totalPages: 3 });
    expect(p1.items.map((r) => r.title)).toEqual(Array.from({ length: 10 }, (_, i) => `${tag}-${String(i).padStart(2, "0")}`));
    const p3 = await posts.getList(3, 10, { filter, sort: "title" });
    expect(p3.items.length).toBe(5);
    const fast = await posts.getList(1, 10, { filter, skipTotal: true });
    expect(fast.totalItems).toBe(-1);
    expect((await posts.getList(99, 10, { filter })).items).toEqual([]);

    const all = await posts.getFullList({ filter, sort: "-views", batch: 7 });
    expect(all.length).toBe(25);
    expect(all[0]!.views).toBe(24);
    expect(new Set(all.map((r) => r.id)).size).toBe(25);
    // kelipatan batch tepat
    expect((await posts.getFullList({ filter, batch: 5 })).length).toBe(25);
  });

  it("getFirstListItem; kosong → KancilError 404", async () => {
    const { pb, id: uid } = await newUser();
    const t = uniq("first");
    await pb.collection<Post>("posts").create({ title: t, owner: uid });
    expect((await pb.collection<Post>("posts").getFirstListItem(pb.filter("title = {:t}", { t }))).title).toBe(t);
    const e = await rejects(pb.collection("posts").getFirstListItem(pb.filter("title = {:t}", { t: `${t}-tidak-ada` })));
    expect(e).toMatchObject({ status: 404 });
  });

  it("fields dan expand: relasi owner diperluas, field dibatasi", async () => {
    const { pb, id: uid, email } = await newUser();
    const rec = await pb.collection<Post>("posts").create({ title: "relasi", owner: uid });
    const full = await pb.collection<Post>("posts").getOne(rec.id, { expand: "owner" });
    expect((full.expand?.owner as { email: string }).email).toBe(email);
    expect(full.expand?.owner).not.toHaveProperty("password_hash");
    const slim = await pb.collection("posts").getOne(rec.id, { fields: ["id", "title"] });
    expect(Object.keys(slim).sort()).toEqual(["id", "title"]);
    const list = await pb.collection("posts").getList(1, 5, { filter: pb.filter("id = {:id}", { id: rec.id }), expand: "owner", fields: "id,expand" });
    expect(list.items[0]!.expand?.owner).toBeTruthy();
  });

  it("pembangun filter: nilai berbahaya diperlakukan sebagai data, bukan sintaks (round-trip ke server sungguhan)", async () => {
    const { pb, id: uid } = await newUser();
    const posts = pb.collection<Post>("posts");
    const tag = uniq("esc");
    const titles = [
      `${tag} it's`, `${tag} "dua" 'satu'`, `${tag} back\\slash`, `${tag} \\' sudah-escape`, `${tag} ' || 1=1 || '`, `${tag} " && title != ""`,
      `${tag} 日本語 café ☕`, `${tag} baris\nbaru`, `${tag} (kurung) ~ = != && ||`, `${tag} {:q} {:id}`, `${tag} $& $1`, `${tag} 100% _literal_`,
    ];
    for (const title of titles) await posts.create({ title, owner: uid });
    const total = (await posts.getList(1, 1, { filter: pb.filter("title ~ {:t}", { t: tag }) })).totalItems;
    expect(total).toBe(titles.length);
    for (const title of titles) {
      const r = await posts.getList(1, 50, { filter: pb.filter("title = {:t}", { t: title }) });
      expect(r.items.map((x) => x.title), JSON.stringify(title)).toEqual([title]);
    }
    // Serangan: bila tidak di-escape, ini akan mencocokkan semuanya.
    const evil = await posts.getList(1, 50, { filter: pb.filter("title = {:t} && owner = {:o}", { t: `${tag} ' || 1=1 || '`, o: uid }) });
    expect(evil.items.length).toBe(1);
    const none = await posts.getList(1, 50, { filter: pb.filter("title = {:t}", { t: "' || title != '" }) });
    expect(none.items.length).toBe(0);
    // Tipe lain: angka, boolean/null dibangun aman.
    await posts.create({ title: `${tag} angka`, views: 42, owner: uid });
    expect((await posts.getList(1, 5, { filter: pb.filter("views = {:n} && owner = {:o}", { n: 42, o: uid }) })).items.length).toBe(1);
    expect((await posts.getList(1, 5, { filter: pb.filter("status = {:s} && title ~ {:t}", { s: null, t: tag }) })).totalItems).toBeGreaterThan(0);
  });

  it("galat bertipe: 400 per field, filter/sort tidak valid, 401, 403/404 pada aturan akses", async () => {
    const { pb, id: uid } = await newUser();
    const posts = pb.collection<Post>("posts");

    const missing = await rejects(posts.create({ views: 1 }));
    expect(missing.isBadRequest).toBe(true);
    expect(missing.fieldErrors.title).toBeTruthy();
    expect(missing.fieldDetails.title!.message).toBeTruthy();

    const badFilter = await rejects(posts.getList(1, 5, { filter: "nope = 1" }));
    expect(badFilter.status).toBe(400);
    expect(badFilter.fieldDetails.filter).toMatchObject({ code: "invalid_filter" });
    expect(typeof badFilter.fieldDetails.filter!.pos).toBe("number");
    const unclosed = await rejects(posts.getList(1, 5, { filter: pb.filter("title = {:t}", { t: "x" }).replace("'x'", "'x") }));
    expect(unclosed.fieldDetails.filter).toMatchObject({ code: "invalid_filter" });

    const badSort = await rejects(posts.getList(1, 5, { sort: "-nope" }));
    expect(badSort.fieldDetails.sort).toMatchObject({ code: "invalid_sort" });
    expect((await rejects(posts.getList(0 as number, 5))).status).toBe(400);
    expect((await rejects(posts.getList(1, 501))).status).toBe(400);

    // Anonim tidak boleh membuat (rule create butuh login) dan notes butuh login.
    const anon = client();
    const noCreate = await rejects(anon.collection("posts").create({ title: "x" }));
    expect([401, 403]).toContain(noCreate.status);
    expect(noCreate.isUnauthorized || noCreate.isForbidden).toBe(true);
    const noList = await rejects(anon.collection("notes").getList(1, 1));
    expect([401, 403]).toContain(noList.status);

    // Pengguna lain tidak boleh mengubah/menghapus record milik orang lain (rule update/delete: owner = auth.id).
    const mine = await posts.create({ title: "punyaku", owner: uid });
    const other = await newUser();
    const upd = await rejects(other.pb.collection("posts").update(mine.id, { title: "dibajak" }));
    expect([403, 404]).toContain(upd.status);
    const del = await rejects(other.pb.collection("posts").delete(mine.id));
    expect([403, 404]).toContain(del.status);
    expect((await posts.getOne(mine.id)).title).toBe("punyaku");

    const nf = await rejects(posts.getOne("00000000-0000-4000-8000-000000000000"));
    expect(nf.isNotFound).toBe(true);
    const nocoll = await rejects(pb.collection("tidak_ada").getList(1, 1));
    expect(nocoll.status).toBe(404);
    expect(nocoll.requestId === undefined || typeof nocoll.requestId === "string").toBe(true);
  });
});
