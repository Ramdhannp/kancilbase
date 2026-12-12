// Uji asap runtime: impor dist ESM + CJS dan lakukan permintaan nyata ke server HTTP lokal. Dijalankan di Node 18 pada CI.
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const esm = await import(new URL("../dist/index.js", import.meta.url).href);
const cjs = createRequire(import.meta.url)(fileURLToPath(new URL("../dist/index.cjs", import.meta.url)));

let sseClosed;
const sseSeen = [];
const uploads = [];
const srv = createServer((req, res) => {
  if (req.method === "POST" && req.url?.startsWith("/api/files?")) {
    const parts = [];
    req.on("data", (c) => parts.push(c));
    req.on("end", () => {
      const body = Buffer.concat(parts);
      uploads.push({ url: req.url, contentLength: req.headers["content-length"], transferEncoding: req.headers["transfer-encoding"], ctype: req.headers["content-type"], body });
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ id: `f${uploads.length}`, name: "n", mimeType: "x/y", size: body.length, status: "pending", collection: "posts", field: "cover", public: false, createdAt: new Date().toISOString() }));
    });
    return;
  }
  if (req.url?.startsWith("/api/realtime")) {
    sseSeen.push({ url: req.url, auth: req.headers.authorization, lastEventId: req.headers["last-event-id"] });
    res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" });
    res.write('retry: 500\nevent: connect\ndata: {"clientId":"c1","heartbeatMs":30000}\n\n');
    res.write('id: 7\nevent: posts\ndata: {"action":"create","collection":"posts","record":{"id":"p1","title":"halo"}}\n\n');
    req.on("close", () => sseClosed?.());
    return;
  }
  res.setHeader("Content-Type", "application/json");
  if (req.url === "/api/health") return void res.end(JSON.stringify({ status: "ok", auth: req.headers.authorization ?? null }));
  res.statusCode = 404;
  res.end(JSON.stringify({ code: 404, message: "Endpoint tidak ditemukan.", data: {} }));
});
await new Promise((r) => srv.listen(0, "127.0.0.1", r));
const base = `http://127.0.0.1:${srv.address().port}`;
try {
  for (const [name, m] of [["esm", esm], ["cjs", cjs]]) {
    const pb = new m.KancilBase(base);
    const h = await pb.send("/api/health");
    if (h.status !== "ok") throw new Error(`${name}: health salah`);
    const err = await pb.send("/nope").catch((e) => e);
    if (!(err instanceof m.KancilError) || err.status !== 404 || err.code !== 404) throw new Error(`${name}: error tidak baku: ${err}`);
    console.log(`${name} OK (node ${process.version})`);

    // Realtime: fetch stream sungguhan (tanpa EventSource di Node), event diterima, unsubscribe menutup koneksi di server.
    const closed = new Promise((r) => (sseClosed = r));
    const got = await new Promise((resolve, reject) => {
      const t = setTimeout(() => reject(new Error(`${name}: realtime timeout`)), 5000);
      const off = pb.collection("posts").subscribe("*", (e) => {
        clearTimeout(t);
        off();
        resolve(e);
      }, { onError: reject });
    });
    if (got.id !== 7 || got.action !== "create" || got.record.title !== "halo") throw new Error(`${name}: event realtime salah: ${JSON.stringify(got)}`);
    await Promise.race([closed, new Promise((_, rej) => setTimeout(() => rej(new Error(`${name}: koneksi SSE tidak ditutup`)), 5000))]);
    console.log(`${name} realtime OK`);

    // Berkas: Blob (FormData), stream dengan ukuran diketahui (Content-Length), dan stream tanpa ukuran (chunked) + progress.
    uploads.length = 0;
    const payload = Buffer.alloc(300_000, 7);
    const seen = [];
    await pb.files.upload("posts", "cover", new Blob([payload]), { filename: "a.bin" });
    async function* gen() { for (let i = 0; i < payload.length; i += 100_000) yield payload.subarray(i, i + 100_000); }
    const withSize = await pb.files.upload("posts", "cover", gen(), { filename: "b.bin", size: payload.length, onProgress: (p) => seen.push(p.loaded) });
    await pb.files.upload("posts", "cover", gen(), { filename: "c.bin" });
    if (uploads.length !== 3 || withSize.id !== "f2") throw new Error(`${name}: jumlah upload ${uploads.length}`);
    for (const [i, u] of uploads.entries()) {
      if (u.url !== "/api/files?collection=posts&field=cover") throw new Error(`${name}: url upload ${u.url}`);
      const text = u.body.toString("latin1");
      if (!text.includes(`name="file"; filename="${["a", "b", "c"][i]}.bin"`)) throw new Error(`${name}: part file tidak ada di upload ${i}`);
      const first = u.body.indexOf("\r\n\r\n") + 4;
      const last = u.body.lastIndexOf("\r\n--");
      if (!u.body.subarray(first, last).equals(payload)) throw new Error(`${name}: isi upload ${i} tidak sama (${last - first} byte)`);
    }
    if (uploads[1].contentLength !== String(uploads[1].body.length)) throw new Error(`${name}: Content-Length ${uploads[1].contentLength} != ${uploads[1].body.length}`);
    if (uploads[2].transferEncoding !== "chunked") throw new Error(`${name}: stream tanpa ukuran harus chunked`);
    if (seen.at(-1) !== payload.length || seen.length < 3) throw new Error(`${name}: progress ${seen}`);
    console.log(`${name} upload OK (progress ${seen.join(",")})`);
  }
  if (sseSeen.length !== 2 || !sseSeen.every((x) => x.url === "/api/realtime?topics=posts")) throw new Error(`permintaan SSE tak terduga: ${JSON.stringify(sseSeen)}`);
} finally {
  srv.close();
}
