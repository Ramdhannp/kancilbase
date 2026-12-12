// Uji asap runtime: impor dist ESM + CJS dan lakukan permintaan nyata ke server HTTP lokal. Dijalankan di Node 18 pada CI.
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const esm = await import(new URL("../dist/index.js", import.meta.url).href);
const cjs = createRequire(import.meta.url)(fileURLToPath(new URL("../dist/index.cjs", import.meta.url)));

const srv = createServer((req, res) => {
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
  }
} finally {
  srv.close();
}
