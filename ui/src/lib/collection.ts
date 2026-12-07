// Aturan & helper collection yang dipakai form (validasi nama, field bawaan, pratinjau DDL).
import type { Collection, CollectionType, Field, FieldType, Rules } from "@/data/types";

export const NAME_PATTERN = /^[a-z][a-z0-9_]*$/;
export const NAME_MAX = 63; // batas identifier Postgres

/** Collection baru selalu terkunci: rule kosong = hanya superuser. */
export const LOCKED_RULES: Rules = { list: null, view: null, create: null, update: null, delete: null };

/** Kembalikan pesan error, atau null bila nama valid. */
export function validateCollectionName(name: string, collections: Collection[], ignoreId?: string): string | null {
  if (!name) return "Nama wajib diisi.";
  if (name.startsWith("_")) return "Awalan “_” dipakai untuk collection sistem.";
  if (!NAME_PATTERN.test(name)) return "Gunakan huruf kecil, angka, dan “_”, diawali huruf.";
  if (name.length > NAME_MAX) return `Maksimal ${NAME_MAX} karakter.`;
  const taken = collections.some((c) => c.id !== ignoreId && c.name.toLowerCase() === name.toLowerCase());
  if (taken) return `Collection “${name}” sudah ada.`;
  return null;
}

export function defaultFields(type: CollectionType): Field[] {
  const id: Field = { name: "id", type: "text", system: true, required: true };
  const stamps: Field[] = [
    { name: "created_at", type: "date", system: true },
    { name: "updated_at", type: "date", system: true },
  ];
  if (type === "auth") {
    return [
      id,
      { name: "email", type: "text", required: true, system: true },
      { name: "password_hash", type: "text", hidden: true, required: true, system: true },
      { name: "name", type: "text" },
      { name: "verified", type: "bool", system: true },
      ...stamps,
    ];
  }
  return [id, ...stamps];
}

const sqlTypes: Record<FieldType, string> = {
  text: "text",
  number: "double precision",
  bool: "boolean",
  date: "timestamptz",
  json: "jsonb",
  relation: "uuid",
  file: "text",
  select: "text",
};

const q = (ident: string) => `"${ident.replace(/"/g, '""')}"`;

function columnSql(f: Field): string {
  if (f.name === "id") return `  ${q("id")} uuid PRIMARY KEY DEFAULT gen_random_uuid()`;
  if (f.name === "created_at" || f.name === "updated_at") return `  ${q(f.name)} timestamptz NOT NULL DEFAULT now()`;
  let sql = `  ${q(f.name)} ${sqlTypes[f.type]}`;
  if (f.required) sql += " NOT NULL";
  if (f.type === "bool" && !f.required) sql += " NOT NULL DEFAULT false";
  if (f.type === "relation" && f.relationTo) sql += ` REFERENCES ${q(f.relationTo)} (${q("id")})`;
  return sql;
}

export function createTableSql(name: string, fields: Field[]): string {
  const lines = [`CREATE TABLE ${q(name)} (`, fields.map(columnSql).join(",\n"), ");"];
  if (fields.some((f) => f.name === "email")) {
    lines.push(`CREATE UNIQUE INDEX ${q(`${name}_email_lower_idx`)} ON ${q(name)} (lower(${q("email")}));`);
  }
  return lines.join("\n");
}

export function renameTableSql(from: string, to: string): string {
  return `ALTER TABLE ${q(from)} RENAME TO ${q(to)};`;
}
