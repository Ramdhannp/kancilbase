// Data tiruan koneksi realtime untuk kartu "Realtime" di Beranda. Dihapus di C14 (Beranda dari /api/admin/overview).

/** Konteks auth pelanggan; subscriber dikelompokkan per konteks ini saat fan-out. */
export type AuthContext =
  | { kind: "anon" }
  | { kind: "record"; collection: string; recordId: string }
  | { kind: "superuser"; email: string };

/** Topik: "posts" (seluruh collection) atau "posts/<id>" (satu record). */
export interface RealtimeConnection {
  id: string;
  instance: string;
  auth: AuthContext;
  topics: string[];
  ip: string;
  userAgent: string;
  connectedAt: string;
  lastEventAt?: string;
  lastHeartbeatAt: string;
  eventsSent: number;
}

export interface RealtimeRuntime {
  instance: string;
  instances: string[];
  listen: "connected" | "reconnecting";
  channel: string;
  maxTopicsPerConnection: number;
  heartbeatSeconds: number;
  outboxTtlSeconds: number;
  outboxRows: number;
}

export const realtimeRuntime: RealtimeRuntime = {
  instance: "kb-1",
  instances: ["kb-1", "kb-2"],
  listen: "connected",
  channel: "kb_realtime",
  maxTopicsPerConnection: 25,
  heartbeatSeconds: 30,
  outboxTtlSeconds: 300,
  outboxRows: 37,
};

export const realtimeConnections: RealtimeConnection[] = [
  {
    id: "sse_9f21",
    instance: "kb-1",
    auth: { kind: "anon" },
    topics: ["posts"],
    ip: "103.28.12.4",
    userAgent: "Chrome 131 · Android",
    connectedAt: "2026-12-07T04:41:10.000Z",
    lastEventAt: "2026-12-07T05:03:58.000Z",
    lastHeartbeatAt: "2026-12-07T05:04:40.000Z",
    eventsSent: 18,
  },
  {
    id: "sse_a07c",
    instance: "kb-1",
    auth: { kind: "anon" },
    topics: ["posts", "comments"],
    ip: "36.71.204.90",
    userAgent: "Safari 18 · iOS",
    connectedAt: "2026-12-07T04:58:02.000Z",
    lastEventAt: "2026-12-07T05:03:58.000Z",
    lastHeartbeatAt: "2026-12-07T05:04:32.000Z",
    eventsSent: 9,
  },
  {
    // Heartbeat berhenti >2 interval: koneksi diduga mati di balik proxy dan menunggu dibersihkan.
    id: "sse_dd91",
    instance: "kb-1",
    auth: { kind: "anon" },
    topics: ["products"],
    ip: "36.71.4.208",
    userAgent: "Safari 18 · iOS",
    connectedAt: "2026-12-07T02:40:10.000Z",
    lastEventAt: "2026-12-07T04:51:12.000Z",
    lastHeartbeatAt: "2026-12-07T05:03:20.000Z",
    eventsSent: 9,
  },
  {
    id: "sse_3b6e",
    instance: "kb-1",
    auth: { kind: "record", collection: "users", recordId: "7b1e…c2" },
    topics: ["posts", "comments", "users/7b1e…c2"],
    ip: "182.253.90.17",
    userAgent: "kancilbase-js 0.4 · Node 22",
    connectedAt: "2026-12-07T03:12:45.000Z",
    lastEventAt: "2026-12-07T05:03:58.000Z",
    lastHeartbeatAt: "2026-12-07T05:04:45.000Z",
    eventsSent: 64,
  },
  {
    id: "sse_c4d0",
    instance: "kb-1",
    auth: { kind: "record", collection: "users", recordId: "9d40…a1" },
    topics: ["comments", "users/9d40…a1"],
    ip: "114.124.8.201",
    userAgent: "Firefox 133 · Linux",
    connectedAt: "2026-12-07T04:20:33.000Z",
    lastEventAt: "2026-12-07T05:02:11.000Z",
    lastHeartbeatAt: "2026-12-07T05:04:21.000Z",
    eventsSent: 12,
  },
  {
    id: "sse_e81a",
    instance: "kb-1",
    auth: { kind: "superuser", email: "admin@contoh.id" },
    topics: ["orders"],
    ip: "10.0.0.12",
    userAgent: "KancilBase Admin UI",
    connectedAt: "2026-12-07T05:00:00.000Z",
    lastEventAt: "2026-12-07T05:01:40.000Z",
    lastHeartbeatAt: "2026-12-07T05:04:30.000Z",
    eventsSent: 3,
  },
  {
    id: "sse_17f5",
    instance: "kb-1",
    auth: { kind: "anon" },
    topics: ["orders"],
    ip: "45.118.33.7",
    userAgent: "curl/8.5",
    connectedAt: "2026-12-07T05:01:15.000Z",
    lastHeartbeatAt: "2026-12-07T05:04:15.000Z",
    eventsSent: 0,
  },
];

/** Terbaru dulu. */
