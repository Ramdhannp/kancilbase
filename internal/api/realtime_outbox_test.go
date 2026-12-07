package api_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

type outboxRow struct {
	ID       int64
	RecordID string
	Action   string
	Data     map[string]any
}

func (e *testEnv) outbox(collection string) []outboxRow {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT id, record_id::text, action, data FROM _realtime_outbox WHERE collection = $1 ORDER BY id`, collection)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxRow
	for rows.Next() {
		var r outboxRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.RecordID, &r.Action, &raw); err != nil {
			e.t.Fatal(err)
		}
		_ = json.Unmarshal(raw, &r.Data)
		out = append(out, r)
	}
	return out
}

// Setiap create/update/delete yang COMMIT menulis satu baris outbox (snapshot tanpa field
// hidden) dan memicu NOTIFY berisi id-nya. Tulisan yang ditolak/di-rollback tidak meninggalkan jejak.
func TestRecordChangesWriteOutbox(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e) // 2 user + 3 post sudah membuat event create
	ctx := context.Background()

	listener, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Release()
	if _, err := listener.Exec(ctx, `LISTEN kancil_events`); err != nil {
		t.Fatal(err)
	}

	users := e.outbox("users")
	if len(users) != 2 || users[0].Action != "create" {
		t.Fatalf("users outbox: %+v", users)
	}
	for _, u := range users {
		if _, ok := u.Data["password_hash"]; ok || u.Data["email"] == nil {
			t.Fatalf("password_hash bocor ke outbox: %v", u.Data)
		}
	}
	posts := e.outbox("posts")
	if len(posts) != 3 {
		t.Fatalf("posts outbox: %+v", posts)
	}
	for _, p := range posts {
		if _, ok := p.Data["secret"]; ok {
			t.Fatalf("field hidden bocor ke outbox: %v", p.Data)
		}
	}

	path := "/api/collections/posts/records/" + posts[0].RecordID
	if code, b := e.do("PATCH", path, map[string]any{"title": "baru", "secret": "s2"}); code != 200 {
		t.Fatalf("update: %d %v", code, b)
	}
	if code, _ := e.do("DELETE", path, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	posts = e.outbox("posts")
	upd, del := posts[3], posts[4]
	if upd.Action != "update" || upd.Data["title"] != "baru" || del.Action != "delete" || del.Data["title"] != "baru" || del.RecordID != posts[0].RecordID {
		t.Fatalf("update/delete: %+v %+v", upd, del)
	}
	if _, ok := del.Data["secret"]; ok || del.Data["owner"] != alice {
		t.Fatalf("snapshot delete: %v", del.Data)
	}

	// NOTIFY untuk update dan delete, berurutan, payload = id outbox.
	for _, want := range []int64{upd.ID, del.ID} {
		wait, cancel := context.WithTimeout(ctx, 2*time.Second)
		n, err := listener.Conn().WaitForNotification(wait)
		cancel()
		if err != nil || n.Payload != strconv.FormatInt(want, 10) {
			t.Fatalf("notify: %+v %v (mau %d)", n, err, want)
		}
	}

	// Ditolak rule / validasi gagal / tidak ada → tidak ada baris outbox baru.
	e.setRule("posts", "create", `owner = @request.auth.id`)
	e.as(alice, "POST", "/api/collections/posts/records", map[string]any{"title": "nyamar", "owner": "00000000-0000-0000-0000-000000000000"})
	e.do("POST", "/api/collections/posts/records", map[string]any{"status": "draft"}) // title wajib
	e.do("DELETE", path, nil)
	if n := len(e.outbox("posts")); n != 5 {
		t.Fatalf("baris outbox dari tulisan gagal: %d", n)
	}
	short, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if n, err := listener.Conn().WaitForNotification(short); err == nil {
		t.Fatalf("notifikasi tak terduga: %+v", n)
	}
	if strings.Contains(e.outboxDump(), "s1") || strings.Contains(e.outboxDump(), "s2") {
		t.Fatal("nilai field hidden muncul di outbox")
	}
}

func (e *testEnv) outboxDump() string {
	var s string
	_ = e.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(data::text, ' '), '') FROM _realtime_outbox`).Scan(&s)
	return s
}

func TestOutboxFollowsCollectionRenameAndDelete(t *testing.T) {
	e := newEnv(t)
	setupPosts(e)
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "a"})
	_, col := e.do("GET", "/api/admin/collections/posts", nil)
	if code, b := e.do("PATCH", "/api/admin/collections/"+col["id"].(string), map[string]any{"name": "artikel"}); code != 200 {
		t.Fatalf("rename: %d %v", code, b)
	}
	if len(e.outbox("posts")) != 0 || len(e.outbox("artikel")) != 1 {
		t.Fatal("outbox tidak ikut rename")
	}
	if code, b := e.do("DELETE", "/api/admin/collections/"+col["id"].(string)+"?confirm=artikel", nil); code != 204 && code != 200 {
		t.Fatalf("delete: %d %v", code, b)
	}
	if len(e.outbox("artikel")) != 0 {
		t.Fatal("outbox collection terhapus masih ada")
	}
}
