// Bungkus dengan `npm pack`, pasang di folder sementara, lalu import dari ESM dan CJS (kriteria terima P3-E1).
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync, readdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("..", import.meta.url));
const tmp = mkdtempSync(join(tmpdir(), "kb-sdk-pack-"));
const run = (cmd, args, cwd) => execFileSync(cmd, args, { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"] });
try {
  run("npm", ["run", "build", "--silent"], root); // dist segar; `prepack` dimatikan di bawah supaya stdout JSON bersih
  const packed = JSON.parse(run("npm", ["pack", "--json", "--ignore-scripts", "--pack-destination", tmp], root))[0];
  const files = packed.files.map((f) => f.path);
  for (const must of ["package.json", "README.md", "LICENSE", "dist/index.js", "dist/index.cjs", "dist/index.d.ts", "dist/index.d.cts"]) {
    if (!files.includes(must)) throw new Error(`paket tidak memuat ${must}; isi: ${files.join(", ")}`);
  }
  const leaked = files.filter((f) => !/^(package\.json|README\.md|LICENSE|dist\/)/.test(f));
  if (leaked.length) throw new Error(`paket memuat berkas tak terduga: ${leaked.join(", ")}`);

  const app = join(tmp, "app");
  run("mkdir", ["-p", app], tmp);
  writeFileSync(join(app, "package.json"), JSON.stringify({ name: "consumer", private: true }));
  run("npm", ["install", "--no-audit", "--no-fund", "--ignore-scripts", join(tmp, readdirSync(tmp).find((f) => f.endsWith(".tgz")))], app);

  const probe = `const m = X; if (typeof m.KancilBase !== "function" || typeof m.KancilError !== "function") throw new Error("ekspor hilang");
const pb = new m.KancilBase("http://x"); if (pb.baseUrl !== "http://x") throw new Error("baseUrl");
console.log(String(m.VERSION));`;
  writeFileSync(join(app, "esm.mjs"), `import * as X from "kancilbase";\n${probe}`);
  writeFileSync(join(app, "cjs.cjs"), `const X = require("kancilbase");\n${probe}`);
  console.log("ESM:", run("node", ["esm.mjs"], app).trim());
  console.log("CJS:", run("node", ["cjs.cjs"], app).trim());
  console.log("check:pack OK");
} finally {
  rmSync(tmp, { recursive: true, force: true });
}
