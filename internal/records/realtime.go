package records

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Aksi event realtime (kolom _realtime_outbox.action).
const (
	EventCreate = "create"
	EventUpdate = "update"
	EventDelete = "delete"
)

// Snapshot isi record yang boleh keluar proses (REST, SSE, _realtime_outbox.data): hanya field
// yang terlihat. Field hidden (termasuk password_hash) tidak pernah ikut, walau map masukan
// memuatnya — ini lapisan pengaman kedua setelah SELECT yang memang tidak membacanya.
func Snapshot(c *schema.Collection, rec Record) map[string]any {
	out := make(map[string]any, len(rec))
	for _, f := range visibleFields(c) {
		if v, ok := rec[f.Name]; ok {
			out[f.Name] = v
		}
	}
	return out
}

// emit menulis event ke _realtime_outbox di transaksi perubahan record. Trigger di tabel itu
// mengirim NOTIFY kancil_events berisi id outbox, yang hanya terkirim bila transaksi COMMIT.
func emit(ctx context.Context, tx pgx.Tx, c *schema.Collection, action string, rec Record) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO _realtime_outbox (collection, record_id, action, data) VALUES ($1, $2, $3, $4)`,
		c.Name, rec["id"], action, Snapshot(c, rec))
	return err
}
