package collections_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestDestructiveChangesNeedConfirmation(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	svc := &collections.Service{Pool: pool, AllowSchemaChanges: true}
	if _, err := svc.Create(ctx, "posts", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "title", Type: "text"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddField(ctx, "posts", schema.Field{Name: "empty", Type: "text"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO posts (title) VALUES ('a'), ('b')`); err != nil {
		t.Fatal(err)
	}

	// Kolom yang tidak pernah diisi boleh dihapus tanpa konfirmasi (peringatan saja).
	res, err := svc.DeleteField(ctx, "posts", "empty", false)
	if err != nil || res.Destructive || len(res.Impacts) != 1 || res.Impacts[0].Severity != migrate.SeverityWarn {
		t.Fatalf("empty column: %+v %v", res, err)
	}

	// Dry run melaporkan dampak tanpa meminta konfirmasi.
	res, err = svc.DeleteField(ctx, "posts", "title", true)
	if err != nil || !res.Destructive || res.ConfirmWord != "posts" || res.Impacts[0].Rows == nil || *res.Impacts[0].Rows != 2 {
		t.Fatalf("dry run: %+v %v", res, err)
	}

	var need *collections.ConfirmationRequiredError
	for _, word := range []string{"", "users"} {
		c := ctx
		if word != "" {
			c = collections.WithConfirmation(ctx, word)
		}
		if _, err := svc.DeleteField(c, "posts", "title", false); !errors.As(err, &need) {
			t.Fatalf("confirm %q: %v", word, err)
		}
	}
	if len(need.Result.Impacts) != 1 || need.Result.Impacts[0].Kind != "drop_column" {
		t.Errorf("impacts: %+v", need.Result.Impacts)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(title) FROM posts`).Scan(&n)
	if n != 2 {
		t.Fatal("rejected change must be rolled back")
	}
	if _, err := svc.DeleteField(collections.WithConfirmation(ctx, "Posts"), "posts", "title", false); err != nil {
		t.Fatalf("confirmed: %v", err)
	}

	// Hapus collection berisi data juga butuh konfirmasi.
	if _, err := svc.Delete(ctx, "posts", false); !errors.As(err, &need) || need.Result.Impacts[0].Kind != "drop_table" {
		t.Fatalf("delete collection: %v", err)
	}
	if _, err := svc.Delete(collections.WithConfirmation(ctx, "posts"), "posts", false); err != nil {
		t.Fatalf("delete confirmed: %v", err)
	}
	// Collection kosong boleh langsung dihapus.
	if _, err := svc.Create(ctx, "drafts", "base", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Delete(ctx, "drafts", false); err != nil {
		t.Fatalf("delete empty: %v", err)
	}
}
