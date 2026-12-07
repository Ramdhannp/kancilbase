import type { AuthContext, RealtimeConnection, RealtimeEvent } from "@/data/realtime";

/** Kunci kelompok fan-out: koneksi dengan kunci sama berbagi satu evaluasi rule view. */
export function authKey(a: AuthContext): string {
  if (a.kind === "anon") return "anon";
  if (a.kind === "superuser") return "superuser";
  return `${a.collection}:${a.recordId}`;
}

export function authLabel(a: AuthContext): string {
  if (a.kind === "anon") return "anonim";
  if (a.kind === "superuser") return `superuser (${a.email})`;
  return `${a.collection}:${a.recordId}`;
}

/** Collection dari topik "posts" atau "posts/<id>". */
export function topicCollection(topic: string): string {
  return topic.split("/")[0];
}

export function matchesTopic(topic: string, ev: Pick<RealtimeEvent, "collection" | "recordId">): boolean {
  const [col, id] = topic.split("/");
  return col === ev.collection && (!id || id === ev.recordId);
}

export interface AuthGroup {
  key: string;
  auth: AuthContext;
  connections: RealtimeConnection[];
}

export function groupByAuth(conns: RealtimeConnection[]): AuthGroup[] {
  const map = new Map<string, AuthGroup>();
  for (const c of conns) {
    const key = authKey(c.auth);
    const g = map.get(key) ?? { key, auth: c.auth, connections: [] };
    g.connections.push(c);
    map.set(key, g);
  }
  return [...map.values()];
}

/** Event per menit dalam jendela `minutes` terakhir. */
export function eventsPerMinute(events: RealtimeEvent[], now: Date, minutes = 5): number {
  const from = now.getTime() - minutes * 60_000;
  const n = events.filter((e) => new Date(e.at).getTime() >= from).length;
  return Math.round((n / minutes) * 10) / 10;
}

/** "23 mnt", "1 jam 52 mnt" — lama sejak `iso`. */
export function durationSince(iso: string, now: Date): string {
  const s = Math.max(0, Math.round((now.getTime() - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s} dtk`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} mnt`;
  return `${Math.floor(m / 60)} jam ${m % 60} mnt`;
}
