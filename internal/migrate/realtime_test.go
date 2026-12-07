package migrate_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

// NOTIFY kancil_events hanya terkirim bila transaksi outbox COMMIT, dan payload-nya id outbox.
func TestRealtimeOutboxNotify(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	listener, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Release()
	if _, err := listener.Exec(ctx, `LISTEN kancil_events`); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO _realtime_outbox (collection, record_id, action, data)
		VALUES ('posts', gen_random_uuid(), 'delete', '{"title":"halo"}') RETURNING id`

	// ROLLBACK → tidak ada notifikasi.
	tx, _ := pool.Begin(ctx)
	if _, err := tx.Exec(ctx, insert); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	if n, err := listener.Conn().WaitForNotification(short); err == nil {
		t.Fatalf("notifikasi dari transaksi yang di-rollback: %+v", n)
	}
	cancel()

	// COMMIT → satu notifikasi berisi id outbox.
	var id int64
	if err := pool.QueryRow(ctx, insert).Scan(&id); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n, err := listener.Conn().WaitForNotification(wait)
	if err != nil {
		t.Fatal(err)
	}
	if n.Channel != "kancil_events" || n.Payload != strconv.FormatInt(id, 10) {
		t.Fatalf("notifikasi: %+v (id %d)", n, id)
	}

	// Constraint: action dan bentuk data dijaga database.
	for _, bad := range []string{
		`INSERT INTO _realtime_outbox (collection, record_id, action, data) VALUES ('posts', gen_random_uuid(), 'upsert', '{}')`,
		`INSERT INTO _realtime_outbox (collection, record_id, action, data) VALUES ('posts', gen_random_uuid(), 'create', '[1]')`,
		`INSERT INTO _realtime_connections (id, instance, auth_id) VALUES ('c1', 'a', gen_random_uuid())`,
	} {
		if _, err := pool.Exec(ctx, bad); err == nil {
			t.Fatalf("harus ditolak: %s", bad)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _realtime_connections (id, instance, auth_collection, auth_id, topics)
		VALUES ('c1', 'a', 'users', gen_random_uuid(), '{posts,posts/abc}')`); err != nil {
		t.Fatal(err)
	}
}
