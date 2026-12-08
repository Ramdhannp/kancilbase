// Data tiruan untuk frontend fase 1. Nanti diganti panggilan ke /api/admin/*.
import type { Collection, CollectionRecord, Field, RuleLogEntry } from "./types";

const systemFields: Field[] = [
  { name: "id", type: "text", system: true, required: true },
  { name: "created_at", type: "date", system: true },
  { name: "updated_at", type: "date", system: true },
];

/** UUID deterministik supaya tampilan stabil di setiap reload. */
function fakeUuid(seed: number): string {
  let h = (seed * 2654435761) >>> 0;
  let out = "";
  for (let i = 0; i < 32; i++) {
    h = (h * 1103515245 + 12345) >>> 0;
    out += (h >>> 28).toString(16);
  }
  return `${out.slice(0, 8)}-${out.slice(8, 12)}-4${out.slice(13, 16)}-a${out.slice(17, 20)}-${out.slice(20, 32)}`;
}

function fakeDate(seed: number): string {
  const base = Date.UTC(2026, 6, 1, 8, 0, 0);
  return new Date(base + seed * 37 * 60 * 60 * 1000 + (seed % 7) * 913_000).toISOString();
}

function timestamps(i: number) {
  return { created_at: fakeDate(i), updated_at: fakeDate(i + (i % 3)) };
}

const firstNames = ["Rani", "Marco", "Bayu", "Sari", "Dimas", "Ayu", "Kevin", "Putri", "Fajar", "Nadia", "Rizky", "Laras"];
const lastNames = ["Wijaya", "Santoso", "Pratama", "Lestari", "Hidayat", "Rossi", "Kusuma", "Saputra"];

const users: CollectionRecord[] = Array.from({ length: 18 }, (_, i) => {
  const first = firstNames[i % firstNames.length];
  const last = lastNames[(i * 3) % lastNames.length];
  return {
    id: fakeUuid(100 + i),
    email: `${first.toLowerCase()}.${last.toLowerCase()}${i > 11 ? i : ""}@contoh.id`,
    name: `${first} ${last}`,
    verified: i % 4 !== 0,
    ...timestamps(i),
  };
});

const categories: CollectionRecord[] = ["Teknologi", "Bisnis", "Tutorial", "Komunitas", "Rilis"].map((name, i) => ({
  id: fakeUuid(200 + i),
  name,
  slug: name.toLowerCase(),
  ...timestamps(i + 2),
}));

const postTitles = [
  "Mengenal KancilBase dalam 5 menit",
  "Rule akses ala PocketBase di Postgres",
  "Deploy dua instance tanpa sesi lengket",
  "Realtime dengan LISTEN/NOTIFY",
  "Menulis hook TypeScript tanpa build pipeline",
  "Migrasi skema yang aman di production",
  "Benchmark jujur: RAM idle di bawah 50 MB",
  "Integrasi Midtrans untuk UMKM",
  "Field relation jadi foreign key asli",
  "Tips backup sebelum migrate down",
  "Full-text search di Postgres",
  "Kenapa tidak memakai RLS?",
];
const statuses = ["draft", "published", "archived"];

const posts: CollectionRecord[] = Array.from({ length: 42 }, (_, i) => ({
  id: fakeUuid(300 + i),
  title: postTitles[i % postTitles.length] + (i >= postTitles.length ? ` (bagian ${Math.floor(i / postTitles.length) + 1})` : ""),
  status: statuses[(i * 7) % 3],
  owner: users[(i * 5) % users.length].id,
  category: i % 6 === 5 ? null : categories[i % categories.length].id,
  views: (i * 137) % 2400,
  featured: i % 5 === 0,
  ...timestamps(i + 4),
}));

const comments: CollectionRecord[] = Array.from({ length: 27 }, (_, i) => ({
  id: fakeUuid(400 + i),
  post: posts[(i * 3) % posts.length].id,
  author: users[(i * 7) % users.length].id,
  body: ["Mantap, langsung jalan!", "Bagaimana kalau Postgres 13?", "Terima kasih, sangat membantu.", "Ditunggu plugin Xendit-nya.", "Sudah dicoba di VPS $5, lancar."][i % 5],
  ...timestamps(i + 9),
}));

const orders: CollectionRecord[] = Array.from({ length: 9 }, (_, i) => ({
  id: fakeUuid(500 + i),
  customer: users[(i * 2) % users.length].id,
  total: 25000 + ((i * 48500) % 900000),
  status: ["pending", "paid", "expired"][i % 3],
  metadata: { channel: i % 2 ? "midtrans" : "xendit", items: (i % 4) + 1 },
  ...timestamps(i + 12),
}));

export const initialCollections: Collection[] = [
  {
    id: "col_users",
    name: "users",
    type: "auth",
    isSystem: false,
    fields: [
      systemFields[0],
      { name: "email", type: "text", required: true },
      { name: "password_hash", type: "text", hidden: true, required: true },
      { name: "name", type: "text" },
      { name: "verified", type: "bool" },
      systemFields[1],
      systemFields[2],
    ],
    rules: {
      list: "@request.auth.id = id",
      view: "@request.auth.id = id",
      create: "@public",
      update: "@request.auth.id = id",
      delete: null,
    },
    records: users,
  },
  {
    id: "col_posts",
    name: "posts",
    type: "base",
    isSystem: false,
    fields: [
      systemFields[0],
      { name: "title", type: "text", required: true },
      { name: "status", type: "select", options: statuses },
      { name: "owner", type: "relation", relationTo: "users", required: true },
      { name: "category", type: "relation", relationTo: "categories" },
      { name: "views", type: "number" },
      { name: "featured", type: "bool" },
      systemFields[1],
      systemFields[2],
    ],
    rules: {
      list: "@public",
      view: "@public",
      create: '@request.auth.id != ""',
      update: "@request.auth.id = owner",
      delete: "@request.auth.id = owner",
    },
    records: posts,
  },
  {
    id: "col_comments",
    name: "comments",
    type: "base",
    isSystem: false,
    fields: [
      systemFields[0],
      { name: "post", type: "relation", relationTo: "posts", required: true },
      { name: "author", type: "relation", relationTo: "users", required: true },
      { name: "body", type: "text", required: true },
      systemFields[1],
      systemFields[2],
    ],
    rules: {
      list: "@public",
      view: "@public",
      create: '@request.auth.id != ""',
      update: "@request.auth.id = author",
      delete: "@request.auth.id = author",
    },
    records: comments,
  },
  {
    id: "col_categories",
    name: "categories",
    type: "base",
    isSystem: false,
    fields: [systemFields[0], { name: "name", type: "text", required: true }, { name: "slug", type: "text" }, systemFields[1], systemFields[2]],
    rules: { list: "@public", view: "@public", create: null, update: null, delete: null },
    records: categories,
  },
  {
    id: "col_orders",
    name: "orders",
    type: "base",
    isSystem: false,
    fields: [
      systemFields[0],
      { name: "customer", type: "relation", relationTo: "users", required: true },
      { name: "total", type: "number", required: true },
      { name: "status", type: "select", options: ["pending", "paid", "expired"] },
      { name: "metadata", type: "json" },
      systemFields[1],
      systemFields[2],
    ],
    // Collection baru: terkunci secara default (semua rule kosong).
    rules: { list: null, view: null, create: null, update: null, delete: null },
    records: orders,
  },
  {
    id: "col__superusers",
    name: "_superusers",
    type: "auth",
    isSystem: true,
    fields: [systemFields[0], { name: "email", type: "text", required: true }, { name: "password_hash", type: "text", hidden: true }, systemFields[1], systemFields[2]],
    rules: { list: null, view: null, create: null, update: null, delete: null },
    records: [{ id: fakeUuid(900), email: "admin@contoh.id", ...timestamps(0) }],
  },
];

/** Riwayat perubahan rule contoh, terbaru dulu. */
export const initialRuleLogs: RuleLogEntry[] = [
  { id: "log_5", collectionId: "col_posts", op: "delete", before: null, after: "@request.auth.id = owner", actor: "admin@contoh.id", at: "2026-11-28T03:12:00.000Z" },
  { id: "log_4", collectionId: "col_posts", op: "update", before: null, after: "@request.auth.id = owner", actor: "admin@contoh.id", at: "2026-11-28T03:11:00.000Z" },
  { id: "log_12", collectionId: "col_comments", op: "delete", before: "@public", after: "@request.auth.id = author", actor: "admin@contoh.id", at: "2026-11-26T08:20:00.000Z" },
  { id: "log_11", collectionId: "col_comments", op: "update", before: null, after: "@request.auth.id = author", actor: "rani@contoh.id", at: "2026-11-25T10:02:00.000Z" },
  { id: "log_10", collectionId: "col_orders", op: "list", before: '@request.auth.id != ""', after: null, actor: "admin@contoh.id", at: "2026-11-22T13:45:00.000Z" },
  { id: "log_3", collectionId: "col_posts", op: "create", before: null, after: '@request.auth.id != ""', actor: "admin@contoh.id", at: "2026-11-20T09:40:00.000Z" },
  { id: "log_2", collectionId: "col_posts", op: "view", before: '@request.auth.id != ""', after: "@public", actor: "marco@contoh.id", at: "2026-11-14T15:05:00.000Z" },
  { id: "log_1", collectionId: "col_posts", op: "list", before: '@request.auth.id != ""', after: "@public", actor: "marco@contoh.id", at: "2026-11-14T15:05:00.000Z" },
  { id: "log_9", collectionId: "col_comments", op: "delete", before: null, after: "@public", actor: "marco@contoh.id", at: "2026-11-10T16:30:00.000Z" },
  { id: "log_8", collectionId: "col_categories", op: "view", before: null, after: "@public", actor: "admin@contoh.id", at: "2026-11-05T07:15:00.000Z" },
  { id: "log_7", collectionId: "col_categories", op: "list", before: null, after: "@public", actor: "admin@contoh.id", at: "2026-11-05T07:15:00.000Z" },
  { id: "log_6", collectionId: "col_users", op: "create", before: null, after: "@public", actor: "admin@contoh.id", at: "2026-11-01T02:00:00.000Z" },
];
