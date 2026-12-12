package collections_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

// TestRuleChangesTable: riwayat rule disimpan permanen di _rule_changes (0010). Riwayat lama di
// _logs dipindahkan dengan id yang sama, setiap perubahan baru tercatat di keduanya, dan riwayat
// tetap utuh walau baris _logs dibersihkan atau collection dihapus.
func TestRuleChangesTable(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	all := migrate.System()
	upTo := 0
	for i, m := range all {
		if strings.Contains(m.Name, "/0010_") {
			upTo = i
		}
	}
	if upTo == 0 {
		t.Fatal("migrasi 0010 tidak ditemukan")
	}
	// Database lama: berhenti sebelum 0010, dengan riwayat di _logs.
	if _, err := migrate.Up(ctx, pool, all[:upTo]); err != nil {
		t.Fatal(err)
	}
	const cid = "00000000-0000-4000-8000-0000000000aa"
	var legacyID int64
	if err := pool.QueryRow(ctx, `INSERT INTO _logs (message, actor_collection, ip, data, created_at) VALUES
		('lama', '_superusers', '10.0.0.1', jsonb_build_object('kind','rule_change','collectionId',$1::text,'collection','notes',
		 'op','list','before',NULL,'after','@public','actor','lama@contoh.id','env','production','reason','darurat',
		 'recordedIn','','userAgent','curl'), now() - interval '40 days') RETURNING id`, cid).Scan(&legacyID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _logs (message, data) VALUES ('lain', '{"kind":"lain"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Up(ctx, pool, all); err != nil {
		t.Fatal(err)
	}

	// Rule boleh diubah di production; skema (buat/hapus collection) lewat instance dev.
	svc := &collections.Service{Pool: pool, Env: collections.EnvProduction}
	dev := &collections.Service{Pool: pool, Env: collections.EnvDev, AllowSchemaChanges: true}
	audit, err := svc.RuleAudit(ctx, collections.RuleAuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) != 1 {
		t.Fatalf("riwayat lama: %+v", audit)
	}
	old := audit[0]
	if old.ID != strconv.FormatInt(legacyID, 10) || old.CollectionID != cid || old.Collection != "notes" || old.Op != "list" ||
		old.Before != nil || old.After == nil || *old.After != "@public" || old.Actor != "lama@contoh.id" ||
		old.Env != "production" || old.Reason != "darurat" || old.IP != "10.0.0.1" {
		t.Fatalf("riwayat lama tidak terpindah utuh: %+v", old)
	}

	// Perubahan baru: tercatat di _rule_changes dan _logs, terhubung lewat log_id.
	if _, err := dev.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	_, changes, err := svc.UpdateRules(ctx, "posts", schema.Rules{List: str("@public"), View: str("@public")},
		collections.Actor{Collection: "_superusers", Display: "admin@contoh.id", Reason: "buka baca", IP: "10.0.0.2"}, false)
	if err != nil || len(changes) != 2 {
		t.Fatalf("update rules: %v %+v", err, changes)
	}
	var n, linked int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(l.id) FROM _rule_changes r LEFT JOIN _logs l ON l.id = r.log_id
		WHERE r.id::text = ANY($1)`, []string{changes[0].ID, changes[1].ID}).Scan(&n, &linked); err != nil || n != 2 || linked != 2 {
		t.Fatalf("baris baru: %d, terhubung ke _logs: %d (%v)", n, linked, err)
	}
	if id, _ := strconv.ParseInt(changes[0].ID, 10, 64); id <= legacyID {
		t.Errorf("id baru %s tidak lebih besar dari id lama %d", changes[0].ID, legacyID)
	}
	hist, err := svc.RuleHistory(ctx, "posts", 0)
	if err != nil || len(hist) != 2 || hist[0].Reason != "buka baca" || hist[0].Env != "production" {
		t.Fatalf("riwayat posts: %v %+v", err, hist)
	}

	// Retensi _logs dan hapus collection tidak menghapus riwayat.
	if _, err := pool.Exec(ctx, `DELETE FROM _logs WHERE data ->> 'kind' = 'rule_change'`); err != nil {
		t.Fatal(err)
	}
	if _, err := dev.Delete(collections.WithConfirmation(ctx, "posts"), "posts", false); err != nil {
		t.Fatalf("hapus posts: %v", err)
	}
	var left, orphaned int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE log_id IS NULL) FROM _rule_changes`).Scan(&left, &orphaned); err != nil || left != 3 || orphaned != 3 {
		t.Fatalf("riwayat setelah retensi & hapus: %d baris, %d tanpa log (%v)", left, orphaned, err)
	}

	// Bentuk dijaga database.
	for name, q := range map[string]string{
		"op tak dikenal":  `INSERT INTO _rule_changes (collection_id, collection, op, after) VALUES ($1, 'x', 'read', 'a')`,
		"tidak berubah":   `INSERT INTO _rule_changes (collection_id, collection, op, before, after) VALUES ($1, 'x', 'list', 'a', 'a')`,
		"env tak dikenal": `INSERT INTO _rule_changes (collection_id, collection, op, after, env) VALUES ($1, 'x', 'list', 'a', 'staging')`,
		"alasan > 500":    `INSERT INTO _rule_changes (collection_id, collection, op, after, reason) VALUES ($1, 'x', 'list', 'a', repeat('x', 501))`,
	} {
		if _, err := pool.Exec(ctx, q, cid); err == nil || !strings.Contains(err.Error(), "violates check constraint") {
			t.Errorf("%s: diterima (%v)", name, err)
		}
	}
}
