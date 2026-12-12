// Uji asap runtime: impor dist ESM + CJS dan lakukan permintaan nyata ke server HTTP lokal. Dijalankan di Node 18 pada CI.
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const esm = await import(new URL("../dist/index.js", import.meta.url).href);
const cjs = createRequire(import.meta.url)(fileURLToPath(new URL("../dist/index.cjs", import.meta.url)));

let sseClosed;
const sseSeen = [];
const srv = createServer((req, res) => {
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
  }
  if (sseSeen.length !== 2 || !sseSeen.every((x) => x.url === "/api/realtime?topics=posts")) throw new Error(`permintaan SSE tak terduga: ${JSON.stringify(sseSeen)}`);
} finally {
  srv.close();
}
