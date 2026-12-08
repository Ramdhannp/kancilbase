// Data tiruan halaman Realtime. Nanti diganti GET /api/admin/realtime (koneksi SSE aktif di
// instance ini + status LISTEN) dan GET /api/admin/realtime/events (event terbaru dari outbox).

export type RealtimeAction = "create" | "update" | "delete";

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

export interface RealtimeEvent {
  /** Id baris _realtime_outbox; hanya id ini yang dibawa payload NOTIFY. */
  outboxId: number;
  at: string;
  collection: string;
  recordId: string;
  action: RealtimeAction;
  /** Jumlah kelompok konteks auth yang dievaluasi rule view-nya (sekali per kelompok). */
  groups: number;
  delivered: number;
  filtered: number;
  /** memory = rule sederhana dihitung di memori; query = rule menelusuri relasi; public = tanpa rule. */
  ruleMode: "memory" | "query" | "public";
  /** Snapshot dari outbox (field hidden sudah disaring serializer). */
  data: Record<string, unknown>;
  /** Diterima setelah koneksi pulih: dikirim ulang lewat Last-Event-ID, atau diambil lewat polling. */
  via?: "replay" | "polling";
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
export const realtimeEvents: RealtimeEvent[] = [
  {
    outboxId: 4821,
    at: "2026-12-07T05:03:58.000Z",
    collection: "posts",
    recordId: "a91f…03",
    action: "create",
    groups: 2,
    delivered: 3,
    filtered: 0,
    ruleMode: "public",
    data: { id: "a91f…03", title: "Halo dunia", status: "draft", owner: "7b1e…c2", views: 0 },
  },
  {
    outboxId: 4820,
    at: "2026-12-07T05:02:11.000Z",
    collection: "comments",
    recordId: "c0e2…5b",
    action: "update",
    groups: 3,
    delivered: 3,
    filtered: 0,
    ruleMode: "public",
    data: { id: "c0e2…5b", post: "5d02…9e", author: "9d40…a1", body: "Mantap, sudah dicoba!" },
  },
  {
    outboxId: 4819,
    at: "2026-12-07T05:01:40.000Z",
    collection: "orders",
    recordId: "o771…e4",
    action: "create",
    groups: 2,
    delivered: 1,
    filtered: 1,
    ruleMode: "memory",
    data: { id: "o771…e4", customer: "Rani", total: 125000, status: "baru" },
  },
  {
    outboxId: 4818,
    at: "2026-12-07T04:59:20.000Z",
    collection: "users",
    recordId: "9d40…a1",
    action: "update",
    groups: 1,
    delivered: 1,
    filtered: 0,
    ruleMode: "memory",
    data: { id: "9d40…a1", email: "bayu@contoh.id", name: "Bayu", verified: true },
  },
  {
    outboxId: 4817,
    at: "2026-12-07T04:52:07.000Z",
    collection: "posts",
    recordId: "11c8…70",
    action: "delete",
    groups: 2,
    delivered: 2,
    filtered: 0,
    ruleMode: "public",
    data: { id: "11c8…70", title: "Draft lama", status: "draft", owner: "7b1e…c2", views: 2 },
  },
];

/** Event tiruan berikutnya untuk aliran "live" (berputar). */
export const simulatedEvents: Omit<RealtimeEvent, "outboxId" | "at">[] = [
  { collection: "posts", recordId: "5d02…9e", action: "update", groups: 2, delivered: 3, filtered: 0, ruleMode: "public", data: { id: "5d02…9e", title: "Tips Postgres", status: "published", views: 412 } },
  { collection: "comments", recordId: "d81a…2f", action: "create", groups: 3, delivered: 3, filtered: 0, ruleMode: "public", data: { id: "d81a…2f", post: "5d02…9e", author: "7b1e…c2", body: "Terima kasih infonya." } },
  { collection: "orders", recordId: "o772…19", action: "update", groups: 2, delivered: 1, filtered: 1, ruleMode: "memory", data: { id: "o772…19", customer: "Marco", total: 89000, status: "dibayar" } },
  { collection: "posts", recordId: "a91f…03", action: "update", groups: 2, delivered: 3, filtered: 0, ruleMode: "public", data: { id: "a91f…03", title: "Halo dunia", status: "published", views: 3 } },
  { collection: "comments", recordId: "c0e2…5b", action: "delete", groups: 3, delivered: 3, filtered: 0, ruleMode: "public", data: { id: "c0e2…5b", post: "5d02…9e", author: "9d40…a1", body: "Mantap, sudah dicoba!" } },
  // Hapus pada collection dengan rule terbatas: hanya pemilik/superuser yang menerima isinya.
  { collection: "orders", recordId: "o655…07", action: "delete", groups: 2, delivered: 1, filtered: 1, ruleMode: "memory", data: { id: "o655…07", customer: "Sinta", total: 45000, status: "batal" } },
  // Hapus akun: field hidden (password_hash) tidak pernah masuk snapshot outbox.
  { collection: "users", recordId: "4c7e…d8", action: "delete", groups: 1, delivered: 1, filtered: 0, ruleMode: "memory", data: { id: "4c7e…d8", email: "tamu@contoh.id", name: "Tamu", verified: false } },
];
