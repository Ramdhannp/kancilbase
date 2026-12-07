import { AlertTriangle, CheckCircle2, CircleDashed, FileQuestion, type LucideIcon } from "lucide-react";
import type { MigrationStatus } from "@/data/migrations";
import { Badge } from "@/components/ui/badge";

export const STATUS_META: Record<MigrationStatus, { label: string; icon: LucideIcon; tone: "primary" | "neutral" | "danger" | "accent"; text: string }> = {
  applied: { label: "Sudah jalan", icon: CheckCircle2, tone: "primary", text: "Tercatat di _migrations dengan checksum yang sama." },
  pending: { label: "Belum jalan", icon: CircleDashed, tone: "neutral", text: "Ada di folder, belum dijalankan. Jalankan kancil migrate up." },
  drift: { label: "Checksum beda", icon: AlertTriangle, tone: "danger", text: "Isi file berubah setelah dijalankan. Jangan ubah migrasi lama; buat file baru." },
  missing: { label: "File hilang", icon: FileQuestion, tone: "accent", text: "Tercatat di _migrations tapi tidak ada di folder. Pastikan folder migrations/ ikut ter-deploy." },
};

export function MigrationStatusBadge({ status }: { status: MigrationStatus }) {
  const m = STATUS_META[status];
  return (
    <Badge tone={m.tone} title={m.text}>
      <m.icon className="size-3" aria-hidden="true" />
      {m.label}
    </Badge>
  );
}

