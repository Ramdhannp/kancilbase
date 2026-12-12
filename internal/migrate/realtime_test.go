package migrate_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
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

type colInfo struct {
	typ      string
	nullable bool
	hasDef   bool
}

func columns(t *testing.T, ctx context.Context, pool *pgxpool.Pool, table string) map[string]colInfo {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT column_name, data_type, is_nullable = 'YES', column_default IS NOT NULL
		FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]colInfo{}
	for rows.Next() {
		var name string
		var c colInfo
		if err := rows.Scan(&name, &c.typ, &c.nullable, &c.hasDef); err != nil {
			t.Fatal(err)
		}
		out[name] = c
	}
	return out
}

// Kontrak bentuk tabel realtime: backend (broker, API admin, job pembersihan) dan UI bergantung padanya.
func TestRealtimeSchemaShape(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]colInfo{
		"_realtime_outbox": {
			"id": {"bigint", false, true}, "collection": {"text", false, false}, "record_id": {"uuid", false, false},
			"action": {"text", false, false}, "data": {"jsonb", false, false}, "created_at": {"timestamp with time zone", false, true},
		},
		"_realtime_connections": {
			"id": {"text", false, false}, "instance": {"text", false, false}, "auth_collection": {"text", true, false},
			"auth_id": {"uuid", true, false}, "superuser": {"boolean", false, true}, "topics": {"ARRAY", false, true},
			"ip": {"text", true, false}, "user_agent": {"text", true, false},
			"connected_at": {"timestamp with time zone", false, true}, "last_event_at": {"timestamp with time zone", true, false},
			"last_heartbeat_at": {"timestamp with time zone", false, true}, "events_sent": {"bigint", false, true},
		},
	}
	for table, cols := range want {
		got := columns(t, ctx, pool, table)
		for name, w := range cols {
			if g, ok := got[name]; !ok || g != w {
				t.Errorf("%s.%s: ada %+v, harus %+v (ada=%v)", table, name, g, w, ok)
			}
		}
		for name := range got {
			if _, ok := cols[name]; !ok {
				t.Errorf("%s punya kolom tak terdaftar %q: perbarui kontrak dan PRD", table, name)
			}
		}
	}

	// Indeks yang dipakai job pembersihan TTL (created_at), replay per record, dan pembersihan koneksi basi.
	for idx, cols := range map[string][]string{
		"_realtime_outbox_created_idx":        {"created_at"},
		"_realtime_outbox_record_idx":         {"collection", "record_id", "id"},
		"_realtime_connections_instance_idx":  {"instance"},
		"_realtime_connections_heartbeat_idx": {"last_heartbeat_at"},
	} {
		var def string
		if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = $1`, idx).Scan(&def); err != nil {
			t.Errorf("indeks %s tidak ada: %v", idx, err)
			continue
		}
		if !strings.Contains(def, "("+strings.Join(cols, ", ")+")") {
			t.Errorf("indeks %s: %s", idx, def)
		}
	}

	// Default: topics kosong, bukan superuser, belum ada event, heartbeat = waktu sambung.
	if _, err := pool.Exec(ctx, `INSERT INTO _realtime_connections (id, instance) VALUES ('d1', 'kb-1')`); err != nil {
		t.Fatal(err)
	}
	var topics []string
	var su bool
	var sent int64
	var hb time.Time
	if err := pool.QueryRow(ctx, `SELECT topics, superuser, events_sent, last_heartbeat_at FROM _realtime_connections WHERE id = 'd1'`).Scan(&topics, &su, &sent, &hb); err != nil {
		t.Fatal(err)
	}
	if len(topics) != 0 || su || sent != 0 || time.Since(hb) > time.Minute {
		t.Fatalf("default: %v %v %d %v", topics, su, sent, hb)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _realtime_connections (id, instance) VALUES ('d1', 'kb-2')`); err == nil {
		t.Fatal("id koneksi harus unik")
	}

	// id outbox naik monoton (dipakai sebagai id event SSE dan Last-Event-ID), juga lintas collection.
	var prev int64
	for i, coll := range []string{"posts", "comments", "posts"} {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO _realtime_outbox (collection, record_id, action, data)
			VALUES ($1, gen_random_uuid(), 'create', '{}') RETURNING id`, coll).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if i > 0 && id <= prev {
			t.Fatalf("id tidak monoton: %d setelah %d", id, prev)
		}
		prev = id
	}
	// Kolom wajib terisi.
	for _, bad := range []string{
		`INSERT INTO _realtime_outbox (collection, record_id, action) VALUES ('posts', gen_random_uuid(), 'create')`,
		`INSERT INTO _realtime_outbox (record_id, action, data) VALUES (gen_random_uuid(), 'create', '{}')`,
		`INSERT INTO _realtime_outbox (collection, action, data) VALUES ('posts', 'create', '{}')`,
		`INSERT INTO _realtime_connections (id) VALUES ('d2')`,
	} {
		if _, err := pool.Exec(ctx, bad); err == nil {
			t.Errorf("harus ditolak: %s", bad)
		}
	}
}

// Migrasi berbasis file menimpa _collections.fields tanpa lewat service collections: nilai field
// yang menjadi hidden atau hilang tetap harus dibuang dari event realtime lama, dan outbox ikut
// rename/hapus collection.
func TestApplyMetadataScrubsOutbox(t *testing.T) {
	ctx := context.Background()
	pool, _ := testutil.NewDB(t)
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO _collections (name, type, fields) VALUES ('posts', 'base', $1)`,
		`[{"name":"title","type":"text"},{"name":"note","type":"text"},{"name":"views","type":"number"}]`)
	exec(`INSERT INTO _realtime_outbox (collection, record_id, action, data)
		VALUES ('posts', gen_random_uuid(), 'create', '{"title":"rahasia","note":"n","views":1}'),
		       ('lain',  gen_random_uuid(), 'create', '{"title":"aman","note":"n"}')`)
	data := func(collection string) string {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, `SELECT data::text FROM _realtime_outbox WHERE collection = $1`, collection).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	apply := func(m migrate.MetaChange) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := migrate.ApplyMetadata(ctx, tx, []migrate.MetaChange{m}); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// title menjadi hidden, note dihapus, views tetap.
	apply(migrate.MetaChange{Collection: "posts", Op: migrate.OpUpdate, After: &migrate.CollectionState{Fields: []schema.Field{
		{Name: "title", Type: "text", Hidden: true}, {Name: "views", Type: "number"},
	}}})
	got := data("posts")
	if strings.Contains(got, "rahasia") || strings.Contains(got, "note") || !strings.Contains(got, "views") {
		t.Fatalf("setelah update: %s", got)
	}
	if !strings.Contains(data("lain"), "aman") {
		t.Fatal("collection lain ikut tersentuh")
	}

	// Rename collection: outbox ikut; field yang tidak berubah dibiarkan.
	apply(migrate.MetaChange{Collection: "posts", Op: migrate.OpUpdate, After: &migrate.CollectionState{Name: "artikel", Fields: []schema.Field{
		{Name: "title", Type: "text", Hidden: true}, {Name: "views", Type: "number"},
	}}})
	if !strings.Contains(data("artikel"), "views") {
		t.Fatal("outbox tidak ikut rename")
	}

	// Rename dan hidden dalam satu migrasi: nilai dibuang dari baris yang sudah memakai nama baru.
	apply(migrate.MetaChange{Collection: "artikel", Op: migrate.OpUpdate, After: &migrate.CollectionState{Name: "tulisan", Fields: []schema.Field{
		{Name: "title", Type: "text", Hidden: true}, {Name: "views", Type: "number", Hidden: true},
	}}})
	if got := data("tulisan"); strings.Contains(got, "views") {
		t.Fatalf("rename + hidden: %s", got)
	}

	// Hapus collection: outbox ikut terhapus.
	apply(migrate.MetaChange{Collection: "tulisan", Op: migrate.OpDelete})
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _realtime_outbox WHERE collection = 'tulisan'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("outbox collection terhapus: %d %v", n, err)
	}
}
