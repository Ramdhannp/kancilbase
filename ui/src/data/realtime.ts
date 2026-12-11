// Bentuk event realtime di klien (dipetakan dari event SSE /api/realtime).

export type RealtimeAction = "create" | "update" | "delete";

export interface RealtimeEvent {
  /** Id baris _realtime_outbox (id event SSE). */
  outboxId: number;
  at: string;
  collection: string;
  recordId: string;
  action: RealtimeAction;
  /** Snapshot dari outbox (field hidden sudah disaring server); untuk delete: isi terakhir sebelum dihapus. */
  data: Record<string, unknown>;
  /** Diterima setelah koneksi pulih: dikirim ulang lewat Last-Event-ID, atau diambil lewat polling. */
  via?: "replay" | "polling";
}
