package plugins_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestScopeSavepointKeepsOuterTransactionAlive(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `CREATE TABLE scope_log (msg text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	count := func(q string, args ...any) int {
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var db records.DB = tx
	if _, err := db.Exec(ctx, `INSERT INTO scope_log VALUES ('luar-1')`); err != nil {
		t.Fatal(err)
	}

	// Perintah gagal di dalam Scope (pelanggaran unik): hanya isi Scope yang batal.
	sentinel := errors.New("gagal")
	err = plugins.Scope(ctx, db, func(d records.DB) error {
		if _, err := d.Exec(ctx, `INSERT INTO scope_log VALUES ('dalam-1')`); err != nil {
			return err
		}
		_, err := d.Exec(ctx, `INSERT INTO scope_log VALUES ('luar-1')`) // duplikat
		return err
	})
	if err == nil {
		t.Fatal("pelanggaran unik harus menjadi error")
	}
	// Transaksi luar tetap hidup dan 'dalam-1' tidak ada.
	if _, err := db.Exec(ctx, `INSERT INTO scope_log VALUES ('luar-2')`); err != nil {
		t.Fatalf("transaksi luar tidak boleh abort: %v", err)
	}
	var inTx int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM scope_log WHERE msg = 'dalam-1'`).Scan(&inTx); err != nil || inTx != 0 {
		t.Fatalf("dalam-1 harus dibatalkan: %d %v", inTx, err)
	}

	// Error dari fn dikembalikan apa adanya dan pekerjaannya batal.
	err = plugins.Scope(ctx, db, func(d records.DB) error {
		_, _ = d.Exec(ctx, `INSERT INTO scope_log VALUES ('dalam-2')`)
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v", err)
	}

	// Sukses: tetap di transaksi luar (belum commit, tidak terlihat dari luar).
	if err := plugins.Scope(ctx, db, func(d records.DB) error {
		_, err := d.Exec(ctx, `INSERT INTO scope_log VALUES ('dalam-3')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM scope_log`); n != 0 {
		t.Fatalf("belum commit, tidak terlihat dari luar: %d", n)
	}

	// Panic di dalam Scope: dibatalkan, panic diteruskan, transaksi luar tetap hidup.
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic harus diteruskan")
			}
		}()
		_ = plugins.Scope(ctx, db, func(d records.DB) error {
			_, _ = d.Exec(ctx, `INSERT INTO scope_log VALUES ('dalam-4')`)
			panic("boom")
		})
	}()
	if _, err := db.Exec(ctx, `INSERT INTO scope_log VALUES ('luar-3')`); err != nil {
		t.Fatalf("setelah panic transaksi luar tetap hidup: %v", err)
	}

	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := count(`SELECT count(*) FROM scope_log WHERE msg IN ('luar-1','luar-2','luar-3','dalam-3')`); got != 4 {
		t.Errorf("yang bertahan: %d, harus 4", got)
	}
	if got := count(`SELECT count(*) FROM scope_log WHERE msg IN ('dalam-1','dalam-2','dalam-4')`); got != 0 {
		t.Errorf("yang dibatalkan: %d, harus 0", got)
	}

	// Rollback transaksi luar membatalkan juga Scope yang sukses.
	tx2, _ := pool.Begin(ctx)
	_ = plugins.Scope(ctx, tx2, func(d records.DB) error {
		_, err := d.Exec(ctx, `INSERT INTO scope_log VALUES ('akan-batal')`)
		return err
	})
	_ = tx2.Rollback(ctx)
	if n := count(`SELECT count(*) FROM scope_log WHERE msg = 'akan-batal'`); n != 0 {
		t.Errorf("Scope sukses ikut ROLLBACK transaksi luar: %d", n)
	}
}

// Pada pool (hook after*) Scope membuka transaksi sendiri: atomik, COMMIT bila sukses.
func TestScopeOnPoolIsAtomic(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `CREATE TABLE scope_pool (msg text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	n := func() (c int) {
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM scope_pool`).Scan(&c)
		return
	}
	err := plugins.Scope(ctx, pool, func(d records.DB) error {
		_, _ = d.Exec(ctx, `INSERT INTO scope_pool VALUES ('a')`)
		_, err := d.Exec(ctx, `INSERT INTO scope_pool VALUES ('a')`)
		return err
	})
	if err == nil || n() != 0 {
		t.Fatalf("gagal = batal total: %v %d", err, n())
	}
	if err := plugins.Scope(ctx, pool, func(d records.DB) error {
		_, err := d.Exec(ctx, `INSERT INTO scope_pool VALUES ('b')`)
		return err
	}); err != nil || n() != 1 {
		t.Fatalf("sukses = commit: %v %d", err, n())
	}
	// Context yang sudah dibatalkan saat fn gagal tidak membuat rollback macet.
	cctx, cancel := context.WithCancel(ctx)
	err = plugins.Scope(cctx, pool, func(records.DB) error {
		cancel()
		return errors.New("batal")
	})
	if err == nil || err.Error() != "batal" || n() != 1 {
		t.Errorf("rollback setelah ctx batal harus berhasil dan hanya mengembalikan error fn: %v %d", err, n())
	}
}

type noBegin struct{ records.DB }

func TestScopeRequiresSavepointCapableConnection(t *testing.T) {
	if err := plugins.Scope(context.Background(), noBegin{}, func(records.DB) error { return nil }); !errors.Is(err, plugins.ErrNoSavepoint) {
		t.Errorf("err = %v", err)
	}
}
