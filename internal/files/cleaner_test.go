package files_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func markDelete(t *testing.T, pool *pgxpool.Pool, ids ...string) {
	t.Helper()
	exec(t, pool, `UPDATE _files SET status = 'pending_delete', delete_requested_at = now() WHERE id = ANY($1::uuid[])`, ids)
}

func has(t *testing.T, svc *files.Service, id string) bool {
	t.Helper()
	f, err := svc.Lookup(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := svc.Open(context.Background(), f)
	if errors.Is(err, storage.ErrNotFound) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
	return true
}

func sweep(t *testing.T, c *files.Cleaner) files.Report {
	t.Helper()
	r, err := c.Sweep(context.Background())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	return r
}

func rowStatus(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var s string
	err := pool.QueryRow(context.Background(), `SELECT status FROM _files WHERE id = $1`, id).Scan(&s)
	if err != nil {
		return "(hilang)"
	}
	return s
}

func TestSweepDeletesObjectsOfPendingDelete(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}
	local := uploadN(t, svc, user, 2)

	// Satu berkas lagi di driver Postgres (isi di _file_chunks).
	pg, _ := svc.Storage.For(storage.DriverPostgres)
	pgMgr, _ := storage.NewManager(storage.DriverPostgres, pg)
	pgSvc := &files.Service{Pool: pool, Storage: pgMgr, PendingQuota: -1}
	f, err := pgSvc.Upload(ctx, params(user), bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	keep := uploadN(t, svc, user, 1)[0] // tetap pending: tidak boleh tersentuh

	markDelete(t, pool, local[0], local[1], f.ID)
	for _, id := range []string{local[0], local[1], f.ID, keep} {
		if !has(t, svc, id) {
			t.Fatalf("%s: isi harus ada sebelum pembersihan", id)
		}
	}

	c := &files.Cleaner{Service: svc}
	rep := sweep(t, c)
	if rep.ObjectsDeleted != 3 || rep.ObjectsFailed != 0 || rep.Skipped {
		t.Fatalf("laporan: %+v", rep)
	}
	for _, id := range []string{local[0], local[1], f.ID} {
		if rowStatus(t, pool, id) != "deleted" || has(t, svc, id) {
			t.Fatalf("%s: status=%s isi ada=%v", id, rowStatus(t, pool, id), has(t, svc, id))
		}
		var del bool
		_ = pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL AND delete_requested_at IS NOT NULL FROM _files WHERE id = $1`, id).Scan(&del)
		if !del {
			t.Fatalf("%s: kolom waktu", id)
		}
	}
	var chunks int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _file_chunks`).Scan(&chunks)
	if chunks != 0 {
		t.Fatalf("potongan tersisa: %d", chunks)
	}
	if rowStatus(t, pool, keep) != "pending" || !has(t, svc, keep) {
		t.Fatal("berkas pending tidak boleh tersentuh")
	}

	// Idempoten: putaran kedua tidak mengubah apa pun dan tidak menambah log.
	var logs int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _logs WHERE data ->> 'action' = 'file.cleanup'`).Scan(&logs)
	rep = sweep(t, c)
	var logs2 int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _logs WHERE data ->> 'action' = 'file.cleanup'`).Scan(&logs2)
	if rep.ObjectsDeleted != 0 || logs != 1 || logs2 != 1 {
		t.Fatalf("putaran kedua: %+v log %d→%d", rep, logs, logs2)
	}
}

// Isi sudah hilang duluan (mis. dihapus manual atau putaran sebelumnya mati di tengah): tetap ditandai deleted.
func TestSweepToleratesAlreadyMissingObject(t *testing.T) {
	svc, pool := newService(t, -1)
	id := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 1)[0]
	f, _ := svc.Lookup(context.Background(), id)
	d, _ := svc.Driver(context.Background(), f)
	if err := d.Delete(context.Background(), storage.Object{ID: id, Key: f.StorageKey}); err != nil {
		t.Fatal(err)
	}
	markDelete(t, pool, id)
	if rep := sweep(t, &files.Cleaner{Service: svc}); rep.ObjectsDeleted != 1 || rowStatus(t, pool, id) != "deleted" {
		t.Fatalf("%+v %s", rep, rowStatus(t, pool, id))
	}
}

func TestSweepExpiresOrphanUploads(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}
	ids := uploadN(t, svc, user, 4) // old, fresh, attached-old, 2h-old
	exec(t, pool, `UPDATE _files SET created_at = now() - interval '25 hours' WHERE id = $1`, ids[0])
	exec(t, pool, `UPDATE _files SET created_at = now() - interval '30 minutes' WHERE id = $1`, ids[1])
	exec(t, pool, `UPDATE _files SET created_at = now() - interval '48 hours', status = 'attached', attached_at = now() WHERE id = $1`, ids[2])
	exec(t, pool, `UPDATE _files SET created_at = now() - interval '2 hours' WHERE id = $1`, ids[3])

	c := &files.Cleaner{Service: svc}
	rep := sweep(t, c)
	if rep.ExpiredPending != 1 || rep.ObjectsDeleted != 1 {
		t.Fatalf("laporan: %+v", rep)
	}
	if rowStatus(t, pool, ids[0]) != "deleted" || has(t, svc, ids[0]) {
		t.Fatal("upload yatim harus terhapus (ditandai dan dibersihkan di putaran yang sama)")
	}
	for _, id := range ids[1:] {
		if !has(t, svc, id) {
			t.Fatalf("%s tidak boleh dihapus", id)
		}
	}
	if rowStatus(t, pool, ids[2]) != "attached" {
		t.Fatal("berkas terpasang tidak boleh kedaluwarsa")
	}

	// files.orphan_ttl_hours = 1 dari _settings: berkas 2 jam ikut kedaluwarsa, dan Service memakainya
	// juga untuk kuota dan pemasangan (berkas itu tidak lagi dihitung/bisa dipasang).
	exec(t, pool, `INSERT INTO _settings (key, value) VALUES ('files.orphan_ttl_hours', '1')`)
	rep = sweep(t, c)
	if rep.ExpiredPending != 1 || rowStatus(t, pool, ids[3]) != "deleted" {
		t.Fatalf("setelan 1 jam: %+v status=%s", rep, rowStatus(t, pool, ids[3]))
	}
	if rowStatus(t, pool, ids[1]) != "pending" {
		t.Fatalf("berkas 30 menit (di dalam TTL 1 jam) harus masih hidup: %s", rowStatus(t, pool, ids[1]))
	}
	exec(t, pool, `UPDATE _files SET created_at = now() - interval '90 minutes' WHERE id = $1`, ids[1])
	if n, _ := svc.PendingCount(ctx, user); n != 0 {
		t.Fatalf("berkas lewat TTL setelan tidak boleh dihitung ke kuota: %d", n)
	}
	// Dihapus kembali: kembali ke bawaan 24 jam.
	exec(t, pool, `DELETE FROM _settings WHERE key = 'files.orphan_ttl_hours'`)
	if _, err := svc.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := svc.PendingCount(ctx, user); n != 1 {
		t.Fatalf("setelah setelan dihapus: %d", n)
	}
}

func TestLoadSettingsIgnoresInvalidValues(t *testing.T) {
	svc, pool := newService(t, -1)
	for _, v := range []string{`0`, `-5`, `"abc"`, `1e9`, `null`, `true`} {
		exec(t, pool, `INSERT INTO _settings (key, value) VALUES ('files.orphan_ttl_hours', $1::jsonb), ('files.purge_after_hours', $1::jsonb)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, v)
		set, err := svc.LoadSettings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if set.OrphanTTL != files.DefaultPendingTTL || set.PurgeAfter != files.DefaultPurgeAfter {
			t.Errorf("%s: %+v", v, set)
		}
	}
	exec(t, pool, `UPDATE _settings SET value = '36' WHERE key = 'files.orphan_ttl_hours'`)
	exec(t, pool, `UPDATE _settings SET value = '0.5' WHERE key = 'files.purge_after_hours'`)
	set, _ := svc.LoadSettings(context.Background())
	if set.OrphanTTL != 36*time.Hour || set.PurgeAfter != 30*time.Minute {
		t.Fatalf("%+v", set)
	}
}

func TestSweepRemovesOrphanRecordLinks(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	user := files.Uploader{Collection: "users", ID: uid1}
	exec(t, pool, `CREATE TABLE products (id uuid PRIMARY KEY DEFAULT gen_random_uuid())`)
	const live, gone = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	exec(t, pool, `INSERT INTO products (id) VALUES ($1), ($2)`, live, gone)

	ids := uploadN(t, svc, user, 3)
	for rec, fs := range map[string][]string{live: ids[:1], gone: ids[1:]} {
		l := files.Link{Collection: "products", Field: "foto", RecordID: rec, Max: 5, Actor: user}
		if err := inTx(t, pool, func(tx pgx.Tx) error { return svc.Sync(ctx, tx, l, nil, fs) }); err != nil {
			t.Fatal(err)
		}
	}
	// Record dihapus tanpa melewati layanan record (mis. SQL langsung): baris tautan jadi yatim.
	exec(t, pool, `DELETE FROM products WHERE id = $1`, gone)

	rep := sweep(t, &files.Cleaner{Service: svc})
	if rep.OrphanLinks != 2 || rep.ObjectsDeleted != 2 {
		t.Fatalf("laporan: %+v", rep)
	}
	if rowStatus(t, pool, ids[0]) != "attached" || !has(t, svc, ids[0]) {
		t.Fatal("berkas record yang masih ada tidak boleh tersentuh")
	}
	for _, id := range ids[1:] {
		if rowStatus(t, pool, id) != "deleted" {
			t.Fatalf("%s: %s", id, rowStatus(t, pool, id))
		}
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _record_files`).Scan(&n)
	if n != 1 {
		t.Fatalf("_record_files: %d", n)
	}

	// Collection-nya sendiri sudah hilang: semua tautannya yatim.
	exec(t, pool, `DROP TABLE products`)
	rep = sweep(t, &files.Cleaner{Service: svc})
	if rep.OrphanLinks != 1 || rowStatus(t, pool, ids[0]) != "deleted" {
		t.Fatalf("tabel hilang: %+v %s", rep, rowStatus(t, pool, ids[0]))
	}
}

func TestSweepPurgesOldDeletedRows(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	ids := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 3)
	for i, age := range []string{"8 days", "6 days", "2 hours"} {
		exec(t, pool, `UPDATE _files SET status = 'deleted', delete_requested_at = now() - interval '9 days', deleted_at = now() - $2::interval WHERE id = $1`, ids[i], age)
	}
	c := &files.Cleaner{Service: svc}
	if rep := sweep(t, c); rep.Purged != 1 || rowStatus(t, pool, ids[0]) != "(hilang)" || rowStatus(t, pool, ids[1]) != "deleted" {
		t.Fatalf("bawaan 7 hari: %+v %s %s", rep, rowStatus(t, pool, ids[0]), rowStatus(t, pool, ids[1]))
	}
	exec(t, pool, `INSERT INTO _settings (key, value) VALUES ('files.purge_after_hours', '1')`)
	if rep := sweep(t, c); rep.Purged != 2 {
		t.Fatalf("setelan 1 jam: %+v", rep)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM _files`).Scan(&n)
	if n != 0 {
		t.Fatalf("sisa baris: %d", n)
	}
}

// Baris deleted yang masih dirujuk _record_files tidak boleh membuat purge gagal atau terhapus.
func TestPurgeSkipsStillReferencedRows(t *testing.T) {
	svc, pool := newService(t, -1)
	ids := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 2)
	exec(t, pool, `UPDATE _files SET status = 'deleted', delete_requested_at = now() - interval '9 days', deleted_at = now() - interval '8 days'`)
	exec(t, pool, `INSERT INTO _record_files (collection, record_id, field, file_id, position) VALUES ('products', $1, 'foto', $2, 0)`, uid1, ids[0])
	exec(t, pool, `CREATE TABLE products (id uuid PRIMARY KEY)`)
	exec(t, pool, `INSERT INTO products (id) VALUES ($1)`, uid1) // record ada: tautan bukan yatim
	rep := sweep(t, &files.Cleaner{Service: svc})
	if rep.Purged != 1 || rowStatus(t, pool, ids[0]) != "deleted" || rowStatus(t, pool, ids[1]) != "(hilang)" {
		t.Fatalf("%+v %s %s", rep, rowStatus(t, pool, ids[0]), rowStatus(t, pool, ids[1]))
	}
}

func TestSweepSkipsWhenAnotherInstanceHoldsLock(t *testing.T) {
	svc, pool := newService(t, -1)
	id := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 1)[0]
	markDelete(t, pool, id)

	other, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err := other.QueryRow(context.Background(), `SELECT pg_try_advisory_lock(hashtextextended('kancil_files_cleanup', 0))`).Scan(&ok); err != nil || !ok {
		t.Fatalf("kunci: %v %v", ok, err)
	}
	c := &files.Cleaner{Service: svc}
	if rep := sweep(t, c); !rep.Skipped || rowStatus(t, pool, id) != "pending_delete" {
		t.Fatalf("dengan kunci terpegang: %+v %s", rep, rowStatus(t, pool, id))
	}
	if _, err := other.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended('kancil_files_cleanup', 0))`); err != nil {
		t.Fatal(err)
	}
	other.Release()
	if rep := sweep(t, c); rep.Skipped || rep.ObjectsDeleted != 1 {
		t.Fatalf("setelah kunci dilepas: %+v", rep)
	}
	// Kunci dilepas setelah putaran: putaran berikutnya tidak dilewati.
	if rep := sweep(t, c); rep.Skipped {
		t.Fatal("kunci bocor setelah putaran")
	}
}

// Dua instance berjalan bersamaan: tidak ada penghapusan ganda atau error, dan hasil akhirnya konsisten.
func TestSweepConcurrentInstances(t *testing.T) {
	svc, pool := newService(t, -1)
	ids := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 6)
	markDelete(t, pool, ids...)
	var wg sync.WaitGroup
	var mu sync.Mutex
	deleted := 0
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rep, err := (&files.Cleaner{Service: svc, Batch: 2}).Sweep(context.Background())
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			deleted += rep.ObjectsDeleted
			mu.Unlock()
		}()
	}
	wg.Wait()
	if deleted != 6 {
		t.Fatalf("total terhapus %d, mau 6 (tidak boleh ganda)", deleted)
	}
}

type failingDriver struct {
	storage.Driver
	failID string
}

func (f *failingDriver) Delete(ctx context.Context, o storage.Object) error {
	if o.ID == f.failID {
		return errors.New("bucket sedang gangguan")
	}
	return f.Driver.Delete(ctx, o)
}

func TestSweepDriverFailureAndUnavailableDriver(t *testing.T) {
	svc, pool := newService(t, -1)
	ids := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 3)
	// Berkas ber-driver s3 padahal instance ini tidak mengonfigurasi S3.
	exec(t, pool, `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes, status, delete_requested_at)
		VALUES ('s3', 'ab/x.png', 'x.png', 'x.png', 'image/png', 1, 'pending_delete', now() - interval '1 hour')`)
	markDelete(t, pool, ids...)

	local, _ := svc.Storage.For(storage.DriverLocal)
	pg, _ := svc.Storage.For(storage.DriverPostgres)
	flaky := &failingDriver{Driver: local, failID: ids[1]}
	mgr, _ := storage.NewManager(storage.DriverLocal, flaky, pg)
	fsvc := &files.Service{Pool: pool, Storage: mgr, PendingQuota: -1}

	rep := sweep(t, &files.Cleaner{Service: fsvc})
	if rep.ObjectsDeleted != 2 || rep.ObjectsFailed != 1 {
		t.Fatalf("laporan: %+v", rep)
	}
	if rowStatus(t, pool, ids[1]) != "pending_delete" || !has(t, svc, ids[1]) {
		t.Fatal("yang gagal harus tetap menunggu dengan isinya utuh")
	}
	var s3 string
	_ = pool.QueryRow(context.Background(), `SELECT status FROM _files WHERE storage_driver = 's3'`).Scan(&s3)
	if s3 != "pending_delete" {
		t.Fatalf("berkas s3 tidak boleh disentuh: %s", s3)
	}
	var warn int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM _logs WHERE data ->> 'action' = 'file.cleanup' AND level = 'warn'`).Scan(&warn)
	if warn != 1 {
		t.Fatalf("log peringatan: %d", warn)
	}

	// Driver pulih: putaran berikutnya menyelesaikannya.
	rep = sweep(t, &files.Cleaner{Service: svc})
	if rep.ObjectsDeleted != 1 || rowStatus(t, pool, ids[1]) != "deleted" {
		t.Fatalf("setelah pulih: %+v", rep)
	}
}

func TestSweepRespectsBatchAndWorkLimit(t *testing.T) {
	svc, pool := newService(t, -1)
	ids := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 12)
	markDelete(t, pool, ids...)
	c := &files.Cleaner{Service: svc, Batch: 2, MaxPerSweep: 5}
	rep := sweep(t, c)
	if rep.ObjectsDeleted != 6 { // 3 batch × 2: batas dicek per batch
		t.Fatalf("putaran 1: %+v", rep)
	}
	if rep = sweep(t, c); rep.ObjectsDeleted != 6 {
		t.Fatalf("putaran 2: %+v", rep)
	}
	if rep = sweep(t, c); rep.ObjectsDeleted != 0 {
		t.Fatalf("putaran 3: %+v", rep)
	}
}

func TestCleanerRunLoopStopsOnCancel(t *testing.T) {
	svc, pool := newService(t, -1)
	id := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 1)[0]
	markDelete(t, pool, id)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		(&files.Cleaner{Service: svc, StartDelay: time.Millisecond, Interval: 10 * time.Millisecond}).Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for rowStatus(t, pool, id) != "deleted" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if rowStatus(t, pool, id) != "deleted" {
		t.Fatal("Run tidak membersihkan")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run tidak berhenti setelah dibatalkan")
	}
}

// Berkas yang drivernya tidak tersedia di instance ini (antrean lama, S3 belum diatur) tidak boleh
// menghabiskan jatah kerja putaran dan membuat berkas lain tidak pernah dibersihkan.
func TestUnavailableDriverDoesNotStarveOthers(t *testing.T) {
	svc, pool := newService(t, -1)
	for i := range 6 {
		exec(t, pool, `INSERT INTO _files (storage_driver, storage_key, original_name, stored_name, mime_type, size_bytes, status, delete_requested_at)
			VALUES ('s3', $1, 'x.png', $1, 'image/png', 1, 'pending_delete', now() - interval '1 day')`, "ab/"+string(rune('a'+i))+".png")
	}
	ids := uploadN(t, svc, files.Uploader{Collection: "users", ID: uid1}, 2)
	markDelete(t, pool, ids...)

	rep := sweep(t, &files.Cleaner{Service: svc, Batch: 2, MaxPerSweep: 3})
	if rep.ObjectsDeleted != 2 || rep.ObjectsSkipped != 0 {
		t.Fatalf("laporan: %+v", rep)
	}
	var left int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM _files WHERE storage_driver = 's3' AND status = 'pending_delete'`).Scan(&left)
	if left != 6 {
		t.Fatalf("berkas s3 tidak boleh disentuh: %d", left)
	}
}
