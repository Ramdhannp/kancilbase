import { createReadStream, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Readable } from "node:stream";
import { afterAll, describe, expect, it } from "vitest";
import { baseUrl, client, isFileUploadError, KancilError, newUser, PNG, uniq, type FileUploadError } from "./helpers.js";

const rejects = <E = KancilError>(p: Promise<unknown>) => p.then(() => { throw new Error("harus gagal"); }, (e: unknown) => e as E);
const dir = mkdtempSync(join(tmpdir(), "kb-sdk-files-"));
afterAll(() => rmSync(dir, { recursive: true, force: true }));
const bytesOf = async (url: string, init?: RequestInit) => new Uint8Array(await (await fetch(url, init)).arrayBuffer());

interface Post { title: string; cover?: string; fotos?: string[]; banner?: string }

describe("berkas (server sungguhan)", () => {
  it("unggah Buffer → pending; pasang ke record; getUrl bertanda tangan mengunduh byte yang sama; berkas privat butuh token", async () => {
    const { pb, id } = await newUser();
    const info = await pb.files.upload("posts", "cover", PNG, { filename: "titik.png", contentType: "image/png" });
    expect(info).toMatchObject({ name: "titik.png", mimeType: "image/png", size: PNG.length, status: "pending", collection: "posts", field: "cover", public: false });
    expect(info.id).toBeTruthy();

    const rec = await pb.collection<Post>("posts").create({ title: uniq("f"), cover: info.id, owner: id } as never);
    expect(rec.cover).toBe(info.id);
    const url = await pb.files.getUrl(info.id);
    expect(url).toContain("token=");
    expect(Buffer.from(await bytesOf(url)).equals(PNG)).toBe(true);
    expect((await fetch(`${baseUrl()}/api/files/${info.id}`)).status).toBeGreaterThanOrEqual(401); // tanpa token/auth: ditolak
    const viaHeader = await bytesOf(`${baseUrl()}/api/files/${info.id}`, { headers: pb.authHeaders() });
    expect(Buffer.from(viaHeader).equals(PNG)).toBe(true);

    const meta = await pb.files.getUrlInfo(info.id);
    expect(meta).toMatchObject({ public: false });
    expect(meta.expiresIn).toBeGreaterThan(0);
    expect(await pb.files.getUrlInfo(info.id)).toBe(meta); // cache
    expect(await pb.files.getUrlInfo(info.id, { force: true })).not.toBe(meta);
  });

  it("berkas publik: URL polos tanpa token, bisa diunduh anonim setelah dipasang", async () => {
    const { pb, id } = await newUser();
    const info = await pb.files.upload("posts", "banner", PNG, { filename: "b.png" });
    expect(info.public).toBe(true);
    await pb.collection<Post>("posts").create({ title: uniq("pub"), banner: info.id, owner: id } as never);
    const meta = await pb.files.getUrlInfo(info.id);
    expect(meta).toMatchObject({ public: true, expiresAt: null });
    expect(meta.url).not.toContain("token=");
    expect(Buffer.from(await bytesOf(meta.url)).equals(PNG)).toBe(true);
    const anon = client();
    expect(await anon.files.getUrl(info.id)).toBe(meta.url);
  });

  it("stream Node: fs.createReadStream dengan size (Content-Length) dan tanpa size (chunked), progress naik sampai ukuran berkas", async () => {
    const { pb } = await newUser();
    // PNG besar valid: PNG kecil dengan chunk teks tambahan di akhir (tetap terdeteksi image/png).
    const big = Buffer.concat([PNG, Buffer.alloc(300_000, 0)]);
    const file = join(dir, "besar.png");
    writeFileSync(file, big);

    const seen: number[] = [];
    const a = await pb.files.upload("posts", "cover", createReadStream(file), { filename: "besar.png", size: big.length, onProgress: (p) => { seen.push(p.loaded); expect(p.total).toBe(big.length); } });
    expect(a.size).toBe(big.length);
    expect(seen.at(-1)).toBe(big.length);
    expect(seen.length).toBeGreaterThan(1);
    expect(seen).toEqual([...seen].sort((x, y) => x - y));

    const b = await pb.files.upload("posts", "cover", Readable.from([PNG.subarray(0, 20), PNG.subarray(20)]), { filename: "chunk.png" });
    expect(b.size).toBe(PNG.length);
    expect(Buffer.from(await bytesOf(await pb.files.getUrl(b.id))).equals(PNG)).toBe(true);

    const c = await pb.files.upload("posts", "cover", new Blob([PNG], { type: "image/png" }), { filename: "blob.png", onProgress: () => undefined });
    expect(c.size).toBe(PNG.length);
    const d = await pb.files.upload("posts", "cover", new ReadableStream({ start(ctl) { ctl.enqueue(new Uint8Array(PNG)); ctl.close(); } }), { filename: "web.png", size: PNG.length });
    expect(d.size).toBe(PNG.length);
  });

  it("field maxFiles = 3: uploadMany + array id berurutan; lebih dari batas → 400", async () => {
    const { pb, id } = await newUser();
    const infos = await pb.files.uploadMany("posts", "fotos", [PNG, PNG, PNG]);
    expect(infos.map((i) => i.field)).toEqual(["fotos", "fotos", "fotos"]);
    const ids = infos.map((i) => i.id);
    const rec = await pb.collection<Post>("posts").create({ title: uniq("album"), fotos: ids, owner: id } as never);
    expect(rec.fotos).toEqual(ids);
    expect((await pb.collection<Post>("posts").getOne(rec.id)).fotos).toEqual(ids);
    // Ubah urutan dan buang satu.
    const upd = await pb.collection<Post>("posts").update(rec.id, { fotos: [ids[2]!, ids[0]!] });
    expect(upd.fotos).toEqual([ids[2], ids[0]]);

    const more = await pb.files.uploadMany("posts", "fotos", [PNG, PNG, PNG]);
    const e = await rejects(pb.collection("posts").update(rec.id, { fotos: [...ids, ...more.map((m) => m.id)] }));
    expect(e.status).toBe(400);
    expect(e.fieldErrors.fotos).toBeTruthy();
  });

  it("galat bertipe: 415 jenis salah, 413 terlalu besar, kosong, tanpa login 401, field/collection salah", async () => {
    const { pb } = await newUser();
    const mime = await rejects<FileUploadError>(pb.files.upload("posts", "cover", "ini teks biasa, bukan gambar", { filename: "x.png", contentType: "image/png" }));
    expect(isFileUploadError(mime)).toBe(true);
    expect(mime).toMatchObject({ kind: "mime_not_allowed", status: 415 });
    expect(mime.detected).toMatch(/^text\/plain/);
    expect(mime.allowed).toEqual(["image/*"]);

    const huge = Buffer.concat([PNG, Buffer.alloc(1_300_000)]);
    const big = await rejects<FileUploadError>(pb.files.upload("posts", "cover", huge, { filename: "h.png" }));
    expect(big).toMatchObject({ kind: "too_large", status: 413, maxBytes: 1048576, limit: "field" });
    // Stream dengan size diketahui: ditolak lebih awal (sebelum body dibaca) dengan galat yang sama.
    const bigStream = await rejects<FileUploadError>(pb.files.upload("posts", "cover", Readable.from([huge]), { filename: "h.png", size: huge.length }));
    expect(bigStream).toMatchObject({ kind: "too_large", status: 413 });
    // Stream tanpa size: terpotong di batas, galat sama.
    const bigChunked = await rejects<FileUploadError>(pb.files.upload("posts", "cover", Readable.from([huge]), { filename: "h.png" }));
    expect(bigChunked.kind).toBe("too_large");

    const empty = await rejects<FileUploadError>(pb.files.upload("posts", "cover", new Uint8Array(0), { filename: "kosong.png" }));
    expect(empty.kind).toBe("empty");

    const anon = await rejects(client().files.upload("posts", "cover", PNG, { filename: "a.png" }));
    expect(anon).toBeInstanceOf(KancilError);
    expect(isFileUploadError(anon)).toBe(false);
    expect(anon.status).toBe(401);

    expect((await rejects(pb.files.upload("posts", "title", PNG, { filename: "a.png" }))).status).toBe(400); // bukan field berkas
    expect((await rejects(pb.files.upload("tidak_ada", "cover", PNG, { filename: "a.png" }))).status).toBe(404);
  });

  it("hapus: berkas pending oleh pengunggah; berkas terpasang mengosongkan field record; hapus ulang → 404; orang lain ditolak", async () => {
    const { pb, id } = await newUser();
    const pending = await pb.files.upload("posts", "cover", PNG, { filename: "p.png" });
    await pb.files.delete(pending.id);
    expect((await rejects(pb.files.delete(pending.id))).status).toBe(404);
    expect((await rejects(pb.files.getUrl(pending.id, { force: true }))).isNotFound).toBe(true);

    const info = await pb.files.upload("posts", "cover", PNG, { filename: "a.png" });
    const rec = await pb.collection<Post>("posts").create({ title: uniq("del"), cover: info.id, owner: id } as never);
    const url = await pb.files.getUrl(info.id); // di-cache
    const other = await newUser();
    const denied = await rejects(other.pb.files.delete(info.id));
    expect([403, 404]).toContain(denied.status);
    await pb.files.delete(info.id);
    const after = await pb.collection<Post>("posts").getOne(rec.id);
    expect(after.cover ?? null).toBeNull();
    expect((await rejects(pb.files.getUrl(info.id))).isNotFound).toBe(true); // cache dibuang saat delete
    expect((await fetch(url)).status).toBe(404);
  });

  it("kuota berkas pending: terlalu banyak yang belum dipasang → 429 pending_quota (dengan limit dan pending)", async () => {
    const { pb } = await newUser("pq");
    let quota: FileUploadError | undefined;
    for (let i = 0; i < 29 && !quota; i++) {
      try {
        await pb.files.upload("posts", "cover", PNG, { filename: `q${i}.png` });
      } catch (e) {
        if (!isFileUploadError(e)) throw e;
        quota = e;
      }
    }
    expect(quota, "harus kena kuota pending").toBeDefined();
    expect(quota).toMatchObject({ kind: "pending_quota", status: 429 });
    expect(quota!.data.limit).toBeGreaterThan(0);
    expect(quota!.data.pending).toBeGreaterThanOrEqual(quota!.data.limit as number);
    expect(quota!.retryAfter).toBeGreaterThan(0);
  });

  it("batas laju unggah: lewat 30/menit → 429 rate_limited dengan retryAfter", async () => {
    const { pb } = await newUser("rl");
    let limited: FileUploadError | undefined;
    for (let i = 0; i < 40 && !limited; i++) {
      try {
        const f = await pb.files.upload("posts", "cover", PNG, { filename: `r${i}.png` });
        await pb.files.delete(f.id); // jaga agar kuota pending tidak tercapai lebih dulu
      } catch (e) {
        if (!isFileUploadError(e)) throw e;
        limited = e;
      }
    }
    expect(limited, "harus kena batas laju").toBeDefined();
    expect(limited).toMatchObject({ kind: "rate_limited", status: 429 });
    expect(limited!.retryAfter).toBeGreaterThan(0);
  });
});
