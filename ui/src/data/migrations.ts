// Data tiruan halaman Migrasi. Nanti diganti GET /api/admin/migrations
// (isi folder migrations/ dibandingkan dengan tabel _migrations).

export type MigrationStatus = "applied" | "pending" | "drift" | "missing";

export interface Migration {
  /** Nama file di folder migrations/, mis. 1733000000_create_posts.sql */
  file: string;
  status: MigrationStatus;
  /** sha256 isi file saat ini (null bila file hilang). */
  checksum: string | null;
  /** checksum yang tercatat di _migrations saat dijalankan (null bila belum). */
  appliedChecksum: string | null;
  appliedAt: string | null;
  /** Dijalankan lewat CLI (`kancil migrate up`) atau tombol di admin UI; null bila belum jalan. */
  appliedVia?: "cli" | "ui" | null;
  /** Lama eksekusi (ms) yang tercatat di `_migrations`. */
  durationMs?: number | null;
  /** Ringkasan isi: DDL + diff metadata _collections. */
  summary: string;
  collections: string[];
  destructive: boolean;
  /** Isi file (DDL + metadata) untuk pratinjau. */
  sql: string;
}

export const MIGRATIONS_DIR = "./migrations";

export const migrations: Migration[] = [
  {
    file: "1767225600_init_system.sql",
    status: "applied",
    checksum: "9f2c1e7a4b0d63f8a1c5e2d9b7f4a6c3e8d1b0a9f7c6e5d4b3a2f1e0d9c8b7a6",
    appliedChecksum: "9f2c1e7a4b0d63f8a1c5e2d9b7f4a6c3e8d1b0a9f7c6e5d4b3a2f1e0d9c8b7a6",
    appliedAt: "2026-07-01T08:00:00.000Z",
    appliedVia: "cli",
    durationMs: 212,
    summary: "Tabel sistem + collection users",
    collections: ["users"],
    destructive: false,
    sql: `CREATE TABLE "users" (\n  "id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),\n  "email" text NOT NULL,\n  "password_hash" text NOT NULL,\n  "name" text,\n  "verified" boolean NOT NULL DEFAULT false,\n  "created_at" timestamptz NOT NULL DEFAULT now(),\n  "updated_at" timestamptz NOT NULL DEFAULT now()\n);\nCREATE UNIQUE INDEX "users_email_key" ON "users" (lower("email"));\n\n-- kancil:metadata\n-- {"collection":"users","set":{"type":"auth","rules":{"list":null,"view":null,"create":null,"update":null,"delete":null}}}`,
  },
  {
    file: "1767312000_create_posts.sql",
    status: "applied",
    checksum: "1a7b3c9d5e0f2a4b6c8d0e1f3a5b7c9d1e3f5a7b9c1d3e5f7a9b1c3d5e7f9a1b",
    appliedChecksum: "1a7b3c9d5e0f2a4b6c8d0e1f3a5b7c9d1e3f5a7b9c1d3e5f7a9b1c3d5e7f9a1b",
    appliedAt: "2026-07-02T10:24:00.000Z",
    appliedVia: "ui",
    durationMs: 87,
    summary: "Collection posts dan categories",
    collections: ["posts", "categories"],
    destructive: false,
    sql: `CREATE TABLE "categories" (\n  "id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),\n  "name" text NOT NULL,\n  "slug" text,\n  "created_at" timestamptz NOT NULL DEFAULT now(),\n  "updated_at" timestamptz NOT NULL DEFAULT now()\n);\nCREATE TABLE "posts" (\n  "id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),\n  "title" text NOT NULL,\n  "status" text,\n  "owner" uuid NOT NULL REFERENCES "users" ("id") ON DELETE RESTRICT,\n  "category" uuid REFERENCES "categories" ("id") ON DELETE RESTRICT,\n  "created_at" timestamptz NOT NULL DEFAULT now(),\n  "updated_at" timestamptz NOT NULL DEFAULT now()\n);`,
  },
  {
    file: "1767916800_posts_rules.sql",
    status: "applied",
    checksum: "c4d2e8f1a3b5c7d9e0f2a4b6c8d0e2f4a6b8c0d2e4f6a8b0c2d4e6f8a0b2c4d6",
    appliedChecksum: "c4d2e8f1a3b5c7d9e0f2a4b6c8d0e2f4a6b8c0d2e4f6a8b0c2d4e6f8a0b2c4d6",
    appliedAt: "2026-07-09T14:02:00.000Z",
    appliedVia: "ui",
    durationMs: 41,
    summary: "Rule posts: baca publik, tulis pemilik",
    collections: ["posts"],
    destructive: false,
    sql: `-- kancil:metadata\n-- {"collection":"posts","rules":{"list":{"before":null,"after":"@public"},"view":{"before":null,"after":"@public"},"update":{"before":null,"after":"@request.auth.id = owner"}}}`,
  },
  {
    file: "1768521600_add_views_featured.sql",
    status: "drift",
    checksum: "e7f9a1b3c5d7e9f1a3b5c7d9e1f3a5b7c9d1e3f5a7b9c1d3e5f7a9b1c3d5e7f9",
    appliedChecksum: "0b8d6f4a2c0e8b6d4f2a0c8e6b4d2f0a8c6e4b2d0f8a6c4e2b0d8f6a4c2e0b8d",
    appliedAt: "2026-07-16T09:30:00.000Z",
    appliedVia: "cli",
    durationMs: 63,
    summary: "Tambah field views & featured di posts",
    collections: ["posts"],
    destructive: false,
    sql: `ALTER TABLE "posts" ADD COLUMN "views" double precision;\nALTER TABLE "posts" ADD COLUMN "featured" boolean NOT NULL DEFAULT false;`,
  },
  {
    file: "1769126400_create_comments.sql",
    status: "applied",
    checksum: "5d3b1f9e7c5a3d1b9f7e5c3a1d9b7f5e3c1a9d7b5f3e1c9a7d5b3f1e9c7a5d3b",
    appliedChecksum: "5d3b1f9e7c5a3d1b9f7e5c3a1d9b7f5e3c1a9d7b5f3e1c9a7d5b3f1e9c7a5d3b",
    appliedAt: "2026-07-23T11:45:00.000Z",
    appliedVia: "ui",
    durationMs: 74,
    summary: "Collection comments",
    collections: ["comments"],
    destructive: false,
    sql: `CREATE TABLE "comments" (\n  "id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),\n  "post" uuid NOT NULL REFERENCES "posts" ("id") ON DELETE RESTRICT,\n  "author" uuid NOT NULL REFERENCES "users" ("id") ON DELETE RESTRICT,\n  "body" text NOT NULL,\n  "created_at" timestamptz NOT NULL DEFAULT now(),\n  "updated_at" timestamptz NOT NULL DEFAULT now()\n);`,
  },
  {
    file: "1769731200_drop_posts_slug.sql",
    status: "missing",
    checksum: null,
    appliedChecksum: "8a6c4e2b0d8f6a4c2e0b8d6f4a2c0e8b6d4f2a0c8e6b4d2f0a8c6e4b2d0f8a6c",
    appliedAt: "2026-07-30T16:10:00.000Z",
    appliedVia: "cli",
    durationMs: 58,
    summary: "Hapus field slug di posts",
    collections: ["posts"],
    destructive: true,
    sql: "",
  },
  {
    file: "1770336000_create_orders.sql",
    status: "pending",
    checksum: "3f1d9b7e5c3a1f9d7b5e3c1a9f7d5b3e1c9a7f5d3b1e9c7a5f3d1b9e7c5a3f1d",
    appliedChecksum: null,
    appliedAt: null,
    summary: "Collection orders",
    collections: ["orders"],
    destructive: false,
    sql: `CREATE TABLE "orders" (\n  "id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),\n  "customer" uuid NOT NULL REFERENCES "users" ("id") ON DELETE RESTRICT,\n  "total" double precision NOT NULL,\n  "status" text,\n  "metadata" jsonb,\n  "created_at" timestamptz NOT NULL DEFAULT now(),\n  "updated_at" timestamptz NOT NULL DEFAULT now()\n);`,
  },
  {
    file: "1770940800_comments_drop_legacy.sql",
    status: "pending",
    checksum: "7b5d3f1a9c7e5b3d1f9a7c5e3b1d9f7a5c3e1b9d7f5a3c1e9b7d5f3a1c9e7b5d",
    appliedChecksum: null,
    appliedAt: null,
    summary: "Hapus kolom legacy_id di comments",
    collections: ["comments"],
    destructive: true,
    sql: `ALTER TABLE "comments" DROP COLUMN "legacy_id";`,
  },
  {
    file: "1771545600_comments_rules.sql",
    status: "pending",
    checksum: "2e0c8a6f4d2b0e8c6a4f2d0b8e6c4a2f0d8b6e4c2a0f8d6b4e2c0a8f6d4b2e0c",
    appliedChecksum: null,
    appliedAt: null,
    summary: "Rule comments: baca harus login",
    collections: ["comments"],
    destructive: false,
    sql: `-- kancil:metadata\n-- {"collection":"comments","rules":{"list":{"before":null,"after":"@request.auth.id != \\"\\""}}}`,
  },
];
