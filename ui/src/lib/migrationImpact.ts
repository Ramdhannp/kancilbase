// Bentuk satu dampak migrasi, sama dengan `migrate.Impact` dari server (dry-run terhadap data saat ini).
export type ImpactKind = "create_table" | "drop_table" | "add_column" | "drop_column" | "alter_column" | "index" | "rule" | "other";

export interface Impact {
  kind: ImpactKind;
  table: string;
  column?: string;
  title: string;
  detail: string;
  /** Jumlah baris yang tersentuh, bila bisa dihitung dari data saat ini. */
  rows?: number;
  severity: "safe" | "warn" | "danger";
}
