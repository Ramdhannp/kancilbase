// Peringatan selisih migrasi dari laporan startup server (GET /api/admin/migrations/startup-report):
// file migrasi vs tabel `_migrations`, dan rule di database vs file migrasi terakhir.
import type { StartupReport } from "@/lib/migrationsApi";

export interface MigrationWarning {
  id: "mismatch" | "pending" | "rules";
  tone: "danger" | "warn";
  count: number;
  title: string;
  detail: string;
  action: { label: string; href: string };
}

export function warningsFromReport(report: StartupReport | undefined, migrationsDir: string): MigrationWarning[] {
  const out: MigrationWarning[] = [];
  if (!report) return out;
  const prod = report.env === "production";
  const drift = report.drifted.length;
  const missing = report.missing.length;
  const pending = report.pending.length;

  if (drift + missing > 0) {
    const parts = [drift ? `${drift} checksum berbeda` : "", missing ? `${missing} file hilang` : ""].filter(Boolean).join(", ");
    out.push({
      id: "mismatch",
      tone: "danger",
      count: drift + missing,
      title: `${drift + missing} migrasi tidak cocok dengan _migrations`,
      detail: `${parts}. Instance lain mungkin men-deploy folder ${migrationsDir} yang berbeda; selesaikan sebelum menjalankan migrate up.`,
      action: { label: "Lihat migrasi", href: "#/migrations" },
    });
  }
  if (pending > 0) {
    out.push({
      id: "pending",
      tone: "warn",
      count: pending,
      title: `${pending} migrasi belum dijalankan`,
      detail: prod ? "Aplikasi berjalan dengan skema lama. Jalankan kancil migrate up lewat CLI." : "Jalankan kancil migrate up, atau pratinjau dampaknya dulu.",
      action: { label: "Pratinjau migrate up", href: "#/migrations" },
    });
  }
  const rules = report.ruleDrift.length;
  if (report.ruleDriftChecked && rules > 0) {
    out.push({
      id: "rules",
      tone: "warn",
      count: rules,
      title: `${rules} rule di database berbeda dari file migrasi terakhir`,
      detail: "Perbedaan dilaporkan sebagai peringatan, bukan error. Ekspor snapshot lalu commit supaya instance lain sama.",
      action: { label: "Buka snapshot", href: "#/migrations/snapshot" },
    });
  }
  return out;
}

/** Tanda untuk mengingat banner yang sudah ditutup: berubah bila jenis atau jumlah peringatan berubah. */
export function warningsSignature(w: MigrationWarning[]): string {
  return w.map((x) => `${x.id}:${x.count}`).join("|");
}
