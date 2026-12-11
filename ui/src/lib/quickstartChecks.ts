import type { Overview, QuickstartStepId } from "@/data/overview";
import { formatUptime, versionLabel } from "@/lib/overviewApi";

export type CheckState = "ok" | "todo" | "problem";

export interface StatusCheck {
  id: "server" | "database" | "migrations" | QuickstartStepId;
  label: string;
  state: CheckState;
  detail: string;
  action?: { label: string; href: string };
}

const STEP: Record<QuickstartStepId, { label: string; todo: string; done: string; action: { label: string; href: string } }> = {
  superuser: { label: "Superuser dibuat", todo: "Belum ada superuser: buka halaman setup atau jalankan kancil superuser create.", done: "Ada superuser yang terdaftar.", action: { label: "Kelola akses", href: "#/admins" } },
  collection: { label: "Collection pertama dibuat", todo: "Belum ada collection. Buat satu: tabel Postgres asli dan file migrasinya langsung dibuat.", done: "Sudah ada collection buatanmu.", action: { label: "Buka Collections", href: "#/collections" } },
  rules: { label: "Aturan akses diatur", todo: "Semua collection masih terkunci. Atur rule per operasi supaya aplikasi klien bisa mengaksesnya.", done: "Ada collection dengan rule akses.", action: { label: "Atur rule", href: "#/collections" } },
  record: { label: "Record pertama dibuat", todo: "Belum ada record. Tambah lewat tab Records atau API.", done: "Sudah ada record.", action: { label: "Coba API", href: "#/api-explorer" } },
  email: { label: "Email (SMTP) dikonfigurasi", todo: "Belum diatur: verifikasi email dan reset password tidak bisa terkirim.", done: "SMTP terkonfigurasi.", action: { label: "Pengaturan", href: "#/settings" } },
  file: { label: "Berkas pertama diunggah", todo: "Belum ada berkas. Tambah field bertipe file lalu unggah.", done: "Sudah ada berkas.", action: { label: "Buka Berkas & Media", href: "#/files" } },
};

/** Daftar pemeriksaan dari ringkasan server: server, database, migrasi, lalu langkah quickstart. */
export function buildChecks(ov: Overview): StatusCheck[] {
  const bad = ov.warnings.filter((w) => w.code === "migrations_changed" || w.code === "migrations_missing");
  const pending = ov.warnings.find((w) => w.code === "migrations_pending");
  const checks: StatusCheck[] = [
    { id: "server", label: "Server berjalan", state: "ok", detail: `KancilBase ${versionLabel(ov.version)} · KANCIL_ENV=${ov.env} · menyala ${formatUptime(ov.uptimeSeconds)}` },
    { id: "database", label: "Database terhubung", state: "ok", detail: `PostgreSQL ${ov.postgres.version}` },
  ];
  if (bad.length > 0) {
    checks.push({ id: "migrations", label: "Migrasi sudah jalan", state: "problem", detail: bad.map((w) => w.message).join(" "), action: { label: "Lihat migrasi", href: "#/migrations" } });
  } else if (pending) {
    checks.push({ id: "migrations", label: "Migrasi sudah jalan", state: "todo", detail: `${pending.message} Jalankan kancil migrate up.`, action: { label: "Pratinjau migrasi", href: "#/migrations" } });
  } else {
    checks.push({ id: "migrations", label: "Migrasi sudah jalan", state: "ok", detail: "Semua file migrasi sudah dijalankan." });
  }
  for (const s of ov.quickstart.steps) {
    const m = STEP[s.id];
    if (!m) continue;
    checks.push({ id: s.id, label: m.label, state: s.done ? "ok" : "todo", detail: s.done ? m.done : m.todo, action: m.action });
  }
  return checks;
}
