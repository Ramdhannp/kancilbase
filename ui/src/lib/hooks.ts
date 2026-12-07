import { RECORD_EVENTS, type HookFile, type RecordEvent } from "@/data/hooks";

/** Satu hook data dalam rantai eksekusi sebuah event. */
export interface ChainItem {
  file: string;
  line: number;
  language: HookFile["language"];
}

export type ChainKey = `${string}|${RecordEvent}`;

export function chainKey(collection: string, event: RecordEvent): ChainKey {
  return `${collection}|${event}`;
}

/**
 * Menyusun rantai hook data per (collection, event) persis seperti runtime menjalankannya:
 * file dimuat berurutan menurut path (alfabet), lalu urutan pendaftaran di dalam file.
 * File yang gagal dimuat tidak punya registrasi aktif sehingga tidak masuk rantai.
 */
export function recordHookChains(files: HookFile[]): Map<ChainKey, ChainItem[]> {
  const chains = new Map<ChainKey, ChainItem[]>();
  const ordered = [...files].filter((f) => f.status === "loaded").sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  for (const f of ordered) {
    const regs = f.registrations.filter((r) => r.kind === "record").sort((a, b) => a.line - b.line);
    for (const r of regs) {
      if (r.kind !== "record") continue;
      const key = chainKey(r.collection, r.event);
      const list = chains.get(key) ?? [];
      list.push({ file: f.path, line: r.line, language: f.language });
      chains.set(key, list);
    }
  }
  return chains;
}

/** Nama collection yang disebut hook data, terurut. */
export function hookedCollections(files: HookFile[]): string[] {
  const names = new Set<string>();
  for (const f of files) for (const r of f.registrations) if (r.kind === "record") names.add(r.collection);
  return [...names].sort();
}

/** Kolom matriks: operasi × fase, urut sesuai RECORD_EVENTS. */
export const EVENT_COLUMNS: { event: RecordEvent; op: "Create" | "Update" | "Delete"; phase: "before" | "after" }[] = RECORD_EVENTS.map((event) => {
  const m = /^onRecord(Before|After)(Create|Update|Delete)$/.exec(event)!;
  return { event, phase: m[1].toLowerCase() as "before" | "after", op: m[2] as "Create" | "Update" | "Delete" };
});
