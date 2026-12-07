// Parser jadwal cron 5 kolom (menit jam tanggal bulan hari-minggu), semua dalam UTC, sama
// dengan yang diterima cronAdd. Mendukung *, angka, daftar (1,15), rentang (8-17), langkah
// (*/15, 0-30/10), serta makro @hourly, @daily, @weekly, @monthly, @yearly.

export interface CronFields {
  minute: Set<number>;
  hour: Set<number>;
  dom: Set<number>;
  month: Set<number>;
  dow: Set<number>;
  /** Kolom tanggal/hari-minggu bernilai "*": dipakai untuk aturan OR standar cron. */
  domAny: boolean;
  dowAny: boolean;
}

export type CronParse = { ok: true; fields: CronFields } | { ok: false; error: string };

const MACROS: Record<string, string> = {
  "@yearly": "0 0 1 1 *",
  "@annually": "0 0 1 1 *",
  "@monthly": "0 0 1 * *",
  "@weekly": "0 0 * * 0",
  "@daily": "0 0 * * *",
  "@midnight": "0 0 * * *",
  "@hourly": "0 * * * *",
};

const SPECS = [
  { name: "menit", min: 0, max: 59 },
  { name: "jam", min: 0, max: 23 },
  { name: "tanggal", min: 1, max: 31 },
  { name: "bulan", min: 1, max: 12 },
  { name: "hari", min: 0, max: 7 },
] as const;

function parseField(src: string, spec: (typeof SPECS)[number]): Set<number> | string {
  const out = new Set<number>();
  for (const part of src.split(",")) {
    const m = /^(\*|\d+)(?:-(\d+))?(?:\/(\d+))?$/.exec(part);
    if (!m) return `kolom ${spec.name} "${part}" tidak dikenali`;
    let lo: number;
    let hi: number;
    if (m[1] === "*") {
      if (m[2] !== undefined) return `kolom ${spec.name} "${part}" tidak dikenali`;
      lo = spec.min;
      hi = spec.max;
    } else {
      lo = Number(m[1]);
      hi = m[2] !== undefined ? Number(m[2]) : m[3] !== undefined ? spec.max : lo;
    }
    const step = m[3] !== undefined ? Number(m[3]) : 1;
    if (lo < spec.min || hi > spec.max) return `${spec.name} harus ${spec.min}–${spec.max} (dapat "${part}")`;
    if (lo > hi) return `rentang ${spec.name} "${part}" terbalik`;
    if (step < 1) return `langkah ${spec.name} "${part}" harus minimal 1`;
    for (let v = lo; v <= hi; v += step) out.add(spec.name === "hari" && v === 7 ? 0 : v);
  }
  return out;
}

export function parseCron(expr: string): CronParse {
  const src = MACROS[expr.trim().toLowerCase()] ?? expr.trim();
  const parts = src.split(/\s+/);
  if (parts.length !== 5) return { ok: false, error: `jadwal harus 5 kolom (menit jam tanggal bulan hari), dapat ${parts.length}` };
  const sets: Set<number>[] = [];
  for (let i = 0; i < 5; i++) {
    const r = parseField(parts[i], SPECS[i]);
    if (typeof r === "string") return { ok: false, error: r };
    sets.push(r);
  }
  return {
    ok: true,
    fields: { minute: sets[0], hour: sets[1], dom: sets[2], month: sets[3], dow: sets[4], domAny: parts[2] === "*", dowAny: parts[4] === "*" },
  };
}

function matchesDay(f: CronFields, d: Date): boolean {
  const dom = f.dom.has(d.getUTCDate());
  const dow = f.dow.has(d.getUTCDay());
  // Aturan cron standar: bila tanggal dan hari-minggu sama-sama dibatasi, cukup salah satu.
  if (!f.domAny && !f.dowAny) return dom || dow;
  return dom && dow;
}

/** n waktu jalan berikutnya setelah `from` (UTC). Kosong bila jadwal tidak valid/tidak pernah jalan. */
export function nextRuns(expr: string, from: Date, n = 3): Date[] {
  const p = parseCron(expr);
  if (!p.ok) return [];
  const f = p.fields;
  const out: Date[] = [];
  const t = new Date(from.getTime());
  t.setUTCSeconds(0, 0);
  t.setUTCMinutes(t.getUTCMinutes() + 1);
  // Batas pencarian 4 tahun supaya jadwal mustahil (mis. 31 Februari) tidak berputar selamanya.
  const limit = from.getTime() + 4 * 366 * 24 * 3600 * 1000;
  while (out.length < n && t.getTime() <= limit) {
    if (!f.month.has(t.getUTCMonth() + 1)) {
      t.setUTCMonth(t.getUTCMonth() + 1, 1);
      t.setUTCHours(0, 0);
      continue;
    }
    if (!matchesDay(f, t)) {
      t.setUTCDate(t.getUTCDate() + 1);
      t.setUTCHours(0, 0);
      continue;
    }
    if (!f.hour.has(t.getUTCHours())) {
      t.setUTCHours(t.getUTCHours() + 1, 0);
      continue;
    }
    if (!f.minute.has(t.getUTCMinutes())) {
      t.setUTCMinutes(t.getUTCMinutes() + 1);
      continue;
    }
    out.push(new Date(t.getTime()));
    t.setUTCMinutes(t.getUTCMinutes() + 1);
  }
  return out;
}

const DAYS = ["Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"];
const pad = (n: number) => String(n).padStart(2, "0");

/** Penjelasan jadwal dalam bahasa sehari-hari untuk pola umum; selain itu ringkasan per kolom. */
export function describeCron(expr: string): string {
  const p = parseCron(expr);
  if (!p.ok) return "Jadwal tidak valid";
  const src = (MACROS[expr.trim().toLowerCase()] ?? expr.trim()).split(/\s+/);
  const [mi, ho, dom, mo, dow] = src;
  const at = (h: string, m: string) => `pukul ${pad(Number(h))}.${pad(Number(m))}`;
  const isNum = (s: string) => /^\d+$/.test(s);
  const dayPart =
    dow === "*" ? "" : dow === "1-5" ? " pada Senin–Jumat" : /^\d$/.test(dow) ? ` setiap ${DAYS[Number(dow) % 7]}` : ` pada hari ${dow}`;

  if (mi === "*" && ho === "*" && dom === "*" && mo === "*" && dow === "*") return "Setiap menit";
  const step = /^\*\/(\d+)$/.exec(mi);
  if (step && dom === "*" && mo === "*") {
    const hours = ho === "*" ? "" : /^\d+-\d+$/.test(ho) ? `, jam ${ho.replace("-", "–")}` : isNum(ho) ? `, jam ${pad(Number(ho))}` : `, jam ${ho}`;
    return `Setiap ${step[1]} menit${hours}${dayPart}`;
  }
  if (isNum(mi) && ho === "*" && dom === "*" && mo === "*") return `Setiap jam di menit ke-${Number(mi)}${dayPart}`;
  if (isNum(mi) && isNum(ho) && mo === "*") {
    if (dom === "*" && dow === "*") return `Setiap hari ${at(ho, mi)}`;
    if (dom === "*") return `${at(ho, mi)}${dayPart}`.replace(/^p/, "P");
    if (isNum(dom) && dow === "*") return `Tanggal ${Number(dom)} setiap bulan ${at(ho, mi)}`;
  }
  return `menit ${mi}, jam ${ho}, tanggal ${dom}, bulan ${mo}, hari ${dow}`;
}
