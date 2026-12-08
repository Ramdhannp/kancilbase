// Membaca isi file migrasi (DDL + metadata) menjadi daftar dampak yang mudah dibaca,
// dihitung terhadap data saat ini. Versi tiruan dari dry-run `kancil migrate up`.
import type { Collection, RuleOperation, Rules } from "@/data/types";
import { incomingRelations } from "@/lib/collection";

export type ImpactKind = "create_table" | "drop_table" | "add_column" | "drop_column" | "alter_column" | "index" | "rule" | "other";

export interface Impact {
  kind: ImpactKind;
  table: string;
  column?: string;
  title: string;
  detail: string;
  /** Jumlah baris yang tersentuh, bila bisa dihitung dari data saat ini. */
  rows?: number;
  severity: "safe" | "warn" | "danger";
}

const ident = (s: string) => s.replace(/^"|"$/g, "");

export function analyzeMigration(sql: string, collections: Collection[]): Impact[] {
  const out: Impact[] = [];
  const rowsOf = (t: string) => collections.find((c) => c.name === t)?.records.length;

  // Metadata rule: -- {"collection":"posts","rules":{"list":{"before":null,"after":"@public"}}}
  for (const line of sql.split("\n")) {
    const m = line.match(/^--\s*(\{.*\})\s*$/);
    if (!m) continue;
    try {
      const meta = JSON.parse(m[1]) as { collection: string; rules?: Record<string, { before: string | null; after: string | null }> };
      const current = collections.find((c) => c.name === meta.collection)?.rules as Rules | undefined;
      for (const [op, change] of Object.entries(meta.rules ?? {})) {
        if (!change || typeof change !== "object" || !("after" in change)) continue;
        const now = current?.[op as RuleOperation] ?? null;
        const conflict = current !== undefined && now !== change.before && now !== change.after;
        out.push({
          kind: "rule",
          table: meta.collection,
          column: op,
          title: `Rule ${op}`,
          detail: conflict
            ? `Nilai di database (${now ?? "kosong"}) berbeda dari nilai "sebelum" di file (${change.before ?? "kosong"}). migrate up akan meminta konfirmasi, atau lewati dengan --force.`
            : `${change.before ?? "kosong"} → ${change.after ?? "kosong"}`,
          severity: conflict ? "warn" : "safe",
        });
      }
    } catch {
      /* baris komentar biasa */
    }
  }

  const statements = sql
    .split("\n")
    .filter((l) => !l.trim().startsWith("--"))
    .join("\n")
    .split(";")
    .map((s) => s.trim())
    .filter(Boolean);

  for (const st of statements) {
    let m: RegExpMatchArray | null;
    if ((m = st.match(/^CREATE TABLE ("?[\w]+"?)/i))) {
      const t = ident(m[1]);
      const cols = (st.match(/\n\s+"[\w]+"/g) ?? []).length;
      out.push({ kind: "create_table", table: t, title: `Buat tabel ${t}`, detail: `${cols} kolom. Tidak menyentuh data yang ada.`, severity: "safe" });
    } else if ((m = st.match(/^DROP TABLE (?:IF EXISTS )?("?[\w]+"?)/i))) {
      const t = ident(m[1]);
      const rows = rowsOf(t);
      const deps = incomingRelations(t, collections);
      out.push({
        kind: "drop_table",
        table: t,
        title: `Hapus tabel ${t}`,
        detail: deps.length
          ? `Semua baris hilang permanen. Masih direferensikan relation ${deps.map((d) => `${d.collection}.${d.field}`).join(", ")}: migrasi gagal bila relation itu belum dihapus lebih dulu.`
          : "Semua baris hilang permanen.",
        rows,
        severity: "danger",
      });
    } else if ((m = st.match(/^ALTER TABLE ("?[\w]+"?) ADD COLUMN ("?[\w]+"?)(.*)$/is))) {
      const t = ident(m[1]);
      const c = ident(m[2]);
      const notNull = /NOT NULL/i.test(m[3]) && !/DEFAULT/i.test(m[3]);
      const rows = rowsOf(t);
      out.push({
        kind: "add_column",
        table: t,
        column: c,
        title: `Tambah kolom ${t}.${c}`,
        detail: notNull ? "NOT NULL tanpa DEFAULT: gagal bila tabel sudah berisi." : /DEFAULT/i.test(m[3]) ? "Baris lama diisi nilai DEFAULT." : "Baris lama bernilai NULL.",
        rows,
        severity: notNull && rows ? "danger" : "safe",
      });
    } else if ((m = st.match(/^ALTER TABLE ("?[\w]+"?) DROP COLUMN (?:IF EXISTS )?("?[\w]+"?)/i))) {
      const t = ident(m[1]);
      const c = ident(m[2]);
      const col = collections.find((x) => x.name === t);
      const filled = col?.records.filter((r) => r[c] !== undefined && r[c] !== null && r[c] !== "").length;
      out.push({
        kind: "drop_column",
        table: t,
        column: c,
        title: `Hapus kolom ${t}.${c}`,
        detail: "Struktur bisa dikembalikan dengan migrasi baru, tapi isi kolom yang terhapus tidak.",
        rows: filled ?? rowsOf(t),
        severity: "danger",
      });
    } else if ((m = st.match(/^ALTER TABLE ("?[\w]+"?) (?:ALTER|RENAME) (?:COLUMN )?("?[\w]+"?)/i))) {
      const t = ident(m[1]);
      out.push({ kind: "alter_column", table: t, column: ident(m[2]), title: `Ubah kolom ${t}.${ident(m[2])}`, detail: st.replace(/\s+/g, " "), rows: rowsOf(t), severity: "warn" });
    } else if ((m = st.match(/^CREATE (?:UNIQUE )?INDEX ("?[\w]+"?) ON ("?[\w]+"?)/i))) {
      const t = ident(m[2]);
      out.push({ kind: "index", table: t, title: `Index ${ident(m[1])}`, detail: /UNIQUE/i.test(st) ? "Unik: gagal bila ada nilai ganda." : "Mempercepat query.", rows: rowsOf(t), severity: /UNIQUE/i.test(st) ? "warn" : "safe" });
    } else {
      out.push({ kind: "other", table: "—", title: "Perintah lain", detail: st.replace(/\s+/g, " ").slice(0, 120), severity: "warn" });
    }
  }
  return out;
}
