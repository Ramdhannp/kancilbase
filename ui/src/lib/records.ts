import type { Collection, CollectionRecord, Field, RecordValue } from "@/data/types";

const LABEL_FIELDS = ["name", "title", "email", "slug", "body"];

/** Teks yang mewakili record, mis. untuk pilihan relation. */
export function recordLabel(record: CollectionRecord): string {
  for (const key of LABEL_FIELDS) {
    const v = record[key];
    if (typeof v === "string" && v) return v;
  }
  return record.id;
}

export function isEmpty(v: RecordValue | undefined): boolean {
  return v === null || v === undefined || v === "";
}

/** Record lain yang merujuk record ini lewat relation (foreign key RESTRICT). */
export function findReferences(collections: Collection[], target: Collection, ids: Set<string>) {
  const refs: { collection: string; field: string; count: number }[] = [];
  for (const c of collections) {
    for (const f of c.fields) {
      if (f.type !== "relation" || f.relationTo !== target.name) continue;
      const count = c.records.filter((r) => typeof r[f.name] === "string" && ids.has(r[f.name] as string)).length;
      if (count > 0) refs.push({ collection: c.name, field: f.name, count });
    }
  }
  return refs;
}

/** Nilai form (semua string/boolean) → nilai record. */
export type FormValues = Record<string, string | boolean>;

export function toFormValue(field: Field, value: RecordValue | undefined): string | boolean {
  if (field.type === "bool") return value === true;
  if (isEmpty(value)) return "";
  if (field.type === "json") return JSON.stringify(value, null, 2);
  if (field.type === "date") return String(value).slice(0, 16); // untuk <input type="datetime-local">
  return String(value);
}

export function fromFormValue(field: Field, value: string | boolean): RecordValue {
  if (field.type === "bool") return value === true;
  const s = String(value).trim();
  if (s === "") return null;
  switch (field.type) {
    case "number":
      return Number(s);
    case "json":
      return JSON.parse(s) as RecordValue;
    case "date":
      return new Date(`${s}:00Z`).toISOString();
    default:
      return s;
  }
}

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export function validateValue(field: Field, value: string | boolean): string | null {
  if (field.type === "bool") return null;
  const s = String(value).trim();
  if (s === "") return field.required ? "Wajib diisi." : null;
  switch (field.type) {
    case "number":
      return Number.isFinite(Number(s)) ? null : "Harus berupa angka.";
    case "json":
      try {
        JSON.parse(s);
        return null;
      } catch {
        return "JSON tidak valid.";
      }
    case "select":
      return field.options?.includes(s) ? null : "Pilih salah satu opsi.";
    case "date":
      return Number.isNaN(new Date(`${s}:00Z`).getTime()) ? "Tanggal tidak valid." : null;
    default:
      if (field.name === "email" && !EMAIL_PATTERN.test(s)) return "Format email tidak valid.";
      return null;
  }
}
