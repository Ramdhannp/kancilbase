package migrate_test

import (
	"context"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

const auditColID = "6f1c2a3e-0000-4000-8000-0000000000aa"

func sp(s string) *string { return &s }

func rulesFile(name string, meta ...migrate.MetaChange) migrate.Migration {
	return migrate.Migration{Name: name, SQL: migrate.NewFile(nil, meta).Render()}
}

type auditRow struct {
	op, actor, env, reason, recordedIn string
	before, after                      *string
	actorColl, actorID                 *string
}

// Perubahan rule lewat file migrasi mengubah akses data live seperti lewat admin UI, jadi tiap
// perubahan dicatat di _rule_changes dan _logs bersama file sumbernya, di transaksi file itu.
func TestMigrationRuleChangesAreAudited(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	rows := func() []auditRow {
		t.Helper()
		rs, err := pool.Query(ctx, `SELECT op, before, after, actor, env, reason, recorded_in, actor_collection, actor_id::text
			FROM _rule_changes WHERE collection = 'posts' ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		var out []auditRow
		for rs.Next() {
			var r auditRow
			if err := rs.Scan(&r.op, &r.before, &r.after, &r.actor, &r.env, &r.reason, &r.recordedIn, &r.actorColl, &r.actorID); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}

	// 1) Collection baru: hanya rule yang terisi tercatat (null → null bukan perubahan).
	create := migrate.Migration{Name: "0001_posts.sql", SQL: migrate.NewFile(schema.CreateTableSQL("posts", schema.DefaultFields("base")), []migrate.MetaChange{{
		Collection: "posts", ID: auditColID, Op: migrate.OpCreate,
		After: &migrate.CollectionState{Name: "posts", Type: "base", Fields: schema.DefaultFields("base"), Rules: &schema.Rules{List: sp("@public"), View: sp("  @public  ")}},
	}}).Render()}
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{create}, migrate.UpOptions{Env: "production"}); err != nil {
		t.Fatal(err)
	}
	got := rows()
	if len(got) != 2 || got[0].op != "list" || got[0].before != nil || got[0].after == nil || *got[0].after != "@public" ||
		got[1].op != "view" || got[1].after == nil || *got[1].after != "@public" {
		t.Fatalf("create: %+v", got)
	}
	if g := got[0]; g.actor != "migrasi 0001_posts.sql" || g.env != "production" || g.recordedIn != "0001_posts.sql" || g.reason == "" || g.actorColl != nil {
		t.Errorf("create metadata: %+v", g)
	}
	var level, kind, source string
	if err := pool.QueryRow(ctx, `SELECT l.level, l.data->>'kind', l.data->>'source' FROM _rule_changes r JOIN _logs l ON l.id = r.log_id WHERE r.op = 'list'`).Scan(&level, &kind, &source); err != nil ||
		level != "warn" || kind != "rule_change" || source != "migration" {
		t.Errorf("log: %v %s %s %s", err, level, kind, source)
	}

	// 2) Update: hanya operasi yang benar-benar berubah; before diambil dari database.
	update := rulesFile("0002_rules.sql", migrate.MetaChange{
		Collection: "posts", ID: auditColID, Op: migrate.OpUpdate,
		Before: &migrate.CollectionState{Rules: &schema.Rules{List: sp("@public"), View: sp("  @public  ")}},
		After:  &migrate.CollectionState{Rules: &schema.Rules{List: sp("@request.auth.id != \"\""), View: sp("@public"), Delete: sp("@request.auth.id != \"\"")}},
	})
	actor := migrate.Actor{Collection: "_superusers", ID: "6f1c2a3e-0000-4000-8000-0000000000bb"}
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{create, update}, migrate.UpOptions{Env: "production", Via: migrate.ViaUI, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	got = rows()[2:]
	if len(got) != 2 || got[0].op != "list" || *got[0].before != "@public" || *got[0].after != "@request.auth.id != \"\"" ||
		got[1].op != "delete" || got[1].before != nil || got[1].after == nil {
		t.Fatalf("update: %+v", got)
	}
	if g := got[0]; g.recordedIn != "0002_rules.sql" || g.actorColl == nil || *g.actorColl != "_superusers" || g.actorID == nil || *g.actorID != actor.ID {
		t.Errorf("update actor: %+v", g)
	}

	// 3) Idempoten: menjalankan ulang tidak menambah catatan; file tanpa perubahan rule tidak mencatat apa pun.
	noop := rulesFile("0003_noop.sql", migrate.MetaChange{
		Collection: "posts", ID: auditColID, Op: migrate.OpUpdate,
		Before: &migrate.CollectionState{Rules: &schema.Rules{List: sp("@request.auth.id != \"\""), View: sp("@public"), Delete: sp("@request.auth.id != \"\"")}},
		After:  &migrate.CollectionState{Rules: &schema.Rules{List: sp("@request.auth.id != \"\""), View: sp("@public"), Delete: sp("@request.auth.id != \"\"")}},
	})
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{create, update, noop}, migrate.UpOptions{}); err != nil {
		t.Fatal(err)
	}
	if n := len(rows()); n != 4 {
		t.Fatalf("rows after no-op = %d, want 4", n)
	}
	// Env tidak diketahui (kosong) tetap tercatat, dengan level info.
	tighten := rulesFile("0004_tighten.sql", migrate.MetaChange{
		Collection: "posts", ID: auditColID, Op: migrate.OpUpdate,
		Before: &migrate.CollectionState{Rules: &schema.Rules{List: sp("@request.auth.id != \"\""), View: sp("@public"), Delete: sp("@request.auth.id != \"\"")}},
		After:  &migrate.CollectionState{Rules: &schema.Rules{List: sp("@request.auth.id != \"\""), View: nil, Delete: sp("@request.auth.id != \"\"")}},
	})
	if _, err := migrate.UpChecked(ctx, pool, []migrate.Migration{create, update, noop, tighten}, migrate.UpOptions{}); err != nil {
		t.Fatal(err)
	}
	last := rows()[4:]
	if len(last) != 1 || last[0].op != "view" || last[0].after != nil || last[0].env != "" {
		t.Fatalf("tighten: %+v", last)
	}
}

// Catatan audit ikut batal bersama file yang gagal: tidak ada jejak untuk perubahan yang tidak terjadi.
func TestMigrationRuleAuditRollsBackWithFailedFile(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	bad := migrate.Migration{Name: "0001_bad.sql", SQL: migrate.NewFile([]string{"SELECT * FROM tidak_ada"}, []migrate.MetaChange{{
		Collection: "posts", ID: auditColID, Op: migrate.OpCreate,
		After: &migrate.CollectionState{Name: "posts", Type: "base", Fields: schema.DefaultFields("base"), Rules: &schema.Rules{List: sp("@public")}},
	}}).Render()}
	if _, err := migrate.Up(ctx, pool, []migrate.Migration{bad}); err == nil {
		t.Fatal("expected failure")
	}
	var n, logs int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _rule_changes`).Scan(&n)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _logs WHERE data->>'kind' = 'rule_change'`).Scan(&logs)
	if n != 0 || logs != 0 {
		t.Errorf("audit rows left after rollback: rule_changes=%d logs=%d", n, logs)
	}
}
