import type { AuthContext, RealtimeConnection, RealtimeRuntime } from "@/data/realtimeOverview";
import { topicCollection } from "@/lib/realtime";

export type AuthKind = AuthContext["kind"];
export type ConnSort = "connected" | "events" | "heartbeat";

export interface ConnFilter {
  q: string;
  kind: AuthKind | "all";
  collection: string | "all";
}

export const KIND_LABEL: Record<AuthKind, string> = { anon: "Anonim", record: "Pengguna", superuser: "Superuser" };

/** Heartbeat terlambat lebih dari dua kali interval = koneksi diduga mati (menunggu dibersihkan). */
export function isStale(c: RealtimeConnection, now: Date, runtime: Pick<RealtimeRuntime, "heartbeatSeconds">): boolean {
  return (now.getTime() - new Date(c.lastHeartbeatAt).getTime()) / 1000 > runtime.heartbeatSeconds * 2;
}

export function topicScope(topic: string): { collection: string; recordId?: string } {
  const [collection, recordId] = topic.split("/");
  return { collection, recordId };
}

export function collectionsOf(conns: RealtimeConnection[]): string[] {
  return [...new Set(conns.flatMap((c) => c.topics.map(topicCollection)))].sort();
}

export function filterConnections(conns: RealtimeConnection[], f: ConnFilter): RealtimeConnection[] {
  const needle = f.q.trim().toLowerCase();
  return conns.filter(
    (c) =>
      (f.kind === "all" || c.auth.kind === f.kind) &&
      (f.collection === "all" || c.topics.some((t) => topicCollection(t) === f.collection)) &&
      (needle === "" || [c.id, c.userAgent, c.ip, c.instance, ...c.topics].some((s) => s.toLowerCase().includes(needle))),
  );
}

export function sortConnections(conns: RealtimeConnection[], sort: ConnSort): RealtimeConnection[] {
  const by: Record<ConnSort, (a: RealtimeConnection, b: RealtimeConnection) => number> = {
    connected: (a, b) => b.connectedAt.localeCompare(a.connectedAt),
    events: (a, b) => b.eventsSent - a.eventsSent,
    // Heartbeat paling lama (paling mencurigakan) di atas.
    heartbeat: (a, b) => a.lastHeartbeatAt.localeCompare(b.lastHeartbeatAt),
  };
  return [...conns].sort((a, b) => by[sort](a, b) || a.id.localeCompare(b.id));
}
