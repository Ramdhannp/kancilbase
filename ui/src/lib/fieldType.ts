// Ubah tipe field yang sudah ada: hanya konversi yang aman di Postgres (ALTER COLUMN ... TYPE ... USING).
// Nilai yang tidak bisa dikonversi membuat migrasi gagal di Postgres, jadi UI memblokirnya dan menampilkan contohnya.
import type { FieldType, RecordValue } from "@/data/types";
import { isEmpty } from "@/lib/records";

/** Tipe tujuan yang boleh dari setiap tipe asal. relation & file tidak bisa diubah. */
export const TYPE_CONVERSIONS: Record<FieldType, FieldType[]> = {
  text: ["number", "bool", "date", "json", "select"],
  number: ["text", "json"],
  bool: ["text", "number"],
  date: ["text"],
  select: ["text"],
  json: ["text"],
  relation: [],
  file: [],
};

export function canConvert(from: FieldType, to: FieldType): boolean {
  return from === to || TYPE_CONVERSIONS[from].includes(to);
}

const BOOL_TEXT: Record<string, boolean> = { true: true, false: false, t: true, f: false, "1": true, "0": false, yes: true, no: false };

type Converted = { ok: true; value: RecordValue } | { ok: false };

/** Konversi satu nilai; nilai kosong selalu tetap null. */
export function convertValue(value: RecordValue | undefined, from: FieldType, to: FieldType, options: string[] = []): Converted {
  if (isEmpty(value)) return { ok: true, value: to === "bool" ? false : null };
  if (from === to) return { ok: true, value: value ?? null };
  if (to === "text") return { ok: true, value: typeof value === "object" ? JSON.stringify(value) : String(value) };
  const s = String(value).trim();
  switch (to) {
    case "number": {
      if (typeof value === "boolean") return { ok: true, value: value ? 1 : 0 };
      const n = Number(s);
      return s !== "" && Number.isFinite(n) ? { ok: true, value: n } : { ok: false };
    }
    case "bool": {
      const b = BOOL_TEXT[s.toLowerCase()];
      return b === undefined ? { ok: false } : { ok: true, value: b };
    }
    case "date": {
      const d = new Date(s);
      return Number.isNaN(d.getTime()) ? { ok: false } : { ok: true, value: d.toISOString() };
    }
    case "json":
      if (typeof value === "number") return { ok: true, value };
      try {
        return { ok: true, value: JSON.parse(s) as RecordValue };
      } catch {
        return { ok: false };
      }
    case "select": {
      // Dibandingkan apa adanya (tanpa trim), sama dengan cek backend: nilai " draft " tidak cocok dengan "draft".
      const raw = String(value);
      return options.includes(raw) ? { ok: true, value: raw } : { ok: false };
    }
    default:
      return { ok: false };
  }
}

export interface ConversionImpact {
  /** Jumlah record yang nilainya bisa dikonversi (termasuk yang kosong). */
  ok: number;
  /** Nilai unik yang gagal dikonversi (maks. 5 untuk ditampilkan). */
  failedSamples: string[];
  failed: number;
}

export function conversionImpact(records: Record<string, RecordValue>[], field: string, from: FieldType, to: FieldType, options: string[] = []): ConversionImpact {
  let ok = 0;
  let failed = 0;
  const samples = new Set<string>();
  for (const r of records) {
    if (convertValue(r[field], from, to, options).ok) ok++;
    else {
      failed++;
      if (samples.size < 5) samples.add(String(r[field]));
    }
  }
  return { ok, failed, failedSamples: [...samples] };
}

const SQL_TYPES: Record<FieldType, string> = {
  text: "text",
  number: "double precision",
  bool: "boolean",
  date: "timestamptz",
  json: "jsonb",
  relation: "uuid",
  file: "text",
  select: "text",
};

/** Klausa USING untuk ALTER COLUMN ... TYPE. */
function usingExpr(col: string, from: FieldType, to: FieldType): string {
  if (to === "text") return `${col}::text`;
  if (from === "bool" && to === "number") return `CASE WHEN ${col} THEN 1 ELSE 0 END`;
  if (to === "json") return from === "number" ? `to_jsonb(${col})` : `NULLIF(${col}, '')::jsonb`;
  return `NULLIF(trim(${col}), '')::${SQL_TYPES[to]}`;
}

/** Baris SQL ubah tipe kolom; kosong bila tipe database tidak berubah. */
export function alterTypeSql(table: string, column: string, from: FieldType, to: FieldType): string[] {
  const qi = (s: string) => `"${s.replace(/"/g, '""')}"`;
  const lines: string[] = [];
  if (SQL_TYPES[from] !== SQL_TYPES[to]) {
    lines.push(`ALTER TABLE ${qi(table)} ALTER COLUMN ${qi(column)} TYPE ${SQL_TYPES[to]} USING ${usingExpr(qi(column), from, to)};`);
  }
  // bool selalu NOT NULL DEFAULT false (lihat columnSql); keluar dari bool melepas keduanya.
  if (to === "bool") {
    lines.push(
      `UPDATE ${qi(table)} SET ${qi(column)} = false WHERE ${qi(column)} IS NULL;`,
      `ALTER TABLE ${qi(table)} ALTER COLUMN ${qi(column)} SET DEFAULT false, ALTER COLUMN ${qi(column)} SET NOT NULL;`,
    );
  }
  if (from === "bool") lines.push(`ALTER TABLE ${qi(table)} ALTER COLUMN ${qi(column)} DROP DEFAULT, ALTER COLUMN ${qi(column)} DROP NOT NULL;`);
  if (to === "select" && SQL_TYPES[from] === SQL_TYPES[to]) lines.push(`-- Kolom tetap text; daftar pilihan divalidasi API dari metadata _collections.`);
  return lines;
}
