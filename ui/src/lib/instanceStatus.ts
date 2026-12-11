// Status instance untuk layar Mulai cepat (tiruan). Nanti: GET /api/admin/status
// (versi, koneksi Postgres, isi _migrations) ditambah hitungan superuser/collection dari tabel sistem.
import { mockInstance, type InstanceInfo } from "@/data/instance";
import type { Collection } from "@/data/types";
import type { Migration } from "@/data/migrations";

export type CheckState = "ok" | "todo" | "problem";

export interface StatusCheck {
  id: "server" | "database" | "migrations" | "superuser" | "collection" | "api";
  label: string;
  state: CheckState;
  detail: string;
  action?: { label: string; href: string };
}

export interface InstanceStatus {
  instance: InstanceInfo;
  checks: StatusCheck[];
  checkedAt: string;
}

export type StatusResult = { ok: true; status: InstanceStatus } | { ok: false; message: string; detail: string };

const API_TRIED_KEY = "kb_mock_api_tried";

/** Dipanggil API Explorer setelah request pertama terkirim. */
export function markApiTried() {
  try {
    localStorage.setItem(API_TRIED_KEY, "1");
  } catch {
    // diabaikan
  }
}

function apiTried(): boolean {
  try {
    return localStorage.getItem(API_TRIED_KEY) === "1";
  } catch {
    return false;
  }
}

function uptime(startedAt: string): string {
  const s = Math.max(1, Math.round((Date.now() - new Date(startedAt).getTime()) / 1000));
  if (s < 60) return `${s} dtk`;
  const m = Math.floor(s / 60);
  return m < 60 ? `${m} mnt` : `${Math.floor(m / 60)} jam`;
}

/** Demo: ?server=down|error (status tak bisa dimuat), ?db=down (Postgres tak terjangkau). */
export async function fetchInstanceStatus(input: { collections: Collection[]; migrations: Migration[] }): Promise<StatusResult> {
  await new Promise((r) => setTimeout(r, 500));
  const q = new URLSearchParams(window.location.search);
  const server = q.get("server");
  if (server === "down") return { ok: false, message: "Server tidak terjangkau.", detail: "Status instance tidak bisa dimuat. Pastikan proses kancil serve (atau container) masih berjalan, lalu periksa ulang." };
  if (server === "error") return { ok: false, message: "Server gagal menyusun status.", detail: "Periksa log server (kancil serve --log-level debug), lalu periksa ulang." };

  const instance = mockInstance();
  const dbDown = q.get("db") === "down";
  const pending = input.migrations.filter((m) => m.status === "pending").length;
  const broken = input.migrations.filter((m) => m.status === "drift" || m.status === "missing").length;
  // Tiruan sampai C14: ada yang sedang masuk, jadi minimal satu superuser.
  const su = 1;
  const own = input.collections.filter((c) => !c.isSystem && c.type !== "auth").length;

  const checks: StatusCheck[] = [
    { id: "server", label: "Server berjalan", state: "ok", detail: `KancilBase v${instance.version} · KANCIL_ENV=${instance.env} · menyala ${uptime(instance.startedAt)}` },
    dbDown
      ? { id: "database", label: "Database terhubung", state: "problem", detail: "Tidak bisa terhubung ke PostgreSQL. Periksa DATABASE_URL dan pastikan container/proses Postgres hidup." }
      : { id: "database", label: "Database terhubung", state: "ok", detail: `PostgreSQL ${instance.postgres.version} (${instance.postgres.source}) · latensi 4 ms` },
  ];
  if (dbDown) {
    checks.push({ id: "migrations", label: "Migrasi sudah jalan", state: "todo", detail: "Menunggu database terhubung." });
  } else if (broken > 0) {
    checks.push({ id: "migrations", label: "Migrasi sudah jalan", state: "problem", detail: `${broken} migrasi tidak cocok antara folder ${instance.migrationsDir} dan _migrations.`, action: { label: "Lihat migrasi", href: "#/migrations" } });
  } else if (pending > 0) {
    checks.push({ id: "migrations", label: "Migrasi sudah jalan", state: "todo", detail: `${pending} migrasi belum dijalankan (kancil migrate up).`, action: { label: "Pratinjau migrasi", href: "#/migrations" } });
  } else {
    checks.push({ id: "migrations", label: "Migrasi sudah jalan", state: "ok", detail: `Semua ${input.migrations.length} file migrasi sudah dijalankan.` });
  }
  checks.push(
    su > 0
      ? { id: "superuser", label: "Superuser dibuat", state: "ok", detail: `${su} superuser terdaftar.`, action: { label: "Kelola akses", href: "#/admins" } }
      : { id: "superuser", label: "Superuser dibuat", state: "todo", detail: "Belum ada superuser: buka halaman setup atau jalankan kancil superuser create." },
    own > 0
      ? { id: "collection", label: "Collection pertama dibuat", state: "ok", detail: `${own} collection buatanmu.`, action: { label: "Buka Collections", href: "#/collections" } }
      : { id: "collection", label: "Collection pertama dibuat", state: "todo", detail: "Belum ada collection. Buat satu: tabel Postgres asli dan file migrasinya langsung dibuat.", action: { label: "Buat collection", href: "#/collections" } },
    apiTried()
      ? { id: "api", label: "Request API pertama", state: "ok", detail: "Sudah mencoba endpoint dari API Explorer.", action: { label: "Buka API Explorer", href: "#/api-explorer" } }
      : { id: "api", label: "Request API pertama", state: "todo", detail: "Coba GET list collection kamu langsung dari API Explorer.", action: { label: "Coba API", href: "#/api-explorer" } },
  );
  return { ok: true, status: { instance, checks, checkedAt: new Date().toISOString() } };
}
