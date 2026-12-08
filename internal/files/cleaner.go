package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// Kunci _settings untuk pembersihan berkas (PRD 6.1, 6.3).
const (
	SettingOrphanTTLHours  = "files.orphan_ttl_hours"
	SettingPurgeAfterHours = "files.purge_after_hours"
)

const (
	// DefaultPurgeAfter masa simpan baris metadata `deleted` sebelum dibuang (files.purge_after_hours = 168).
	DefaultPurgeAfter = 7 * 24 * time.Hour
	// maxSettingHours batas atas setelan jam: sepuluh tahun sudah berarti "praktis tidak pernah".
	maxSettingHours = 24 * 365 * 10

	defaultCleanInterval = 5 * time.Minute
	defaultCleanBatch    = 200
	defaultCleanMax      = 5000
)

// Settings adalah setelan pembersihan yang berlaku (nilai _settings atau bawaan).
type Settings struct {
	OrphanTTL  time.Duration
	PurgeAfter time.Duration
}

// LoadSettings membaca files.orphan_ttl_hours dan files.purge_after_hours dari _settings dan
// menerapkan TTL berkas pending ke Service (dipakai upload, kuota, dan pemasangan). Nilai yang tidak
// berupa angka positif diabaikan (bawaan dipakai), supaya setelan salah tidak mematikan pembersihan.
func (s *Service) LoadSettings(ctx context.Context) (Settings, error) {
	out := Settings{OrphanTTL: s.basePendingTTL(), PurgeAfter: DefaultPurgeAfter}
	rows, err := s.Pool.Query(ctx, `SELECT key, value #>> '{}' FROM _settings WHERE key = ANY($1)`,
		[]string{SettingOrphanTTLHours, SettingPurgeAfterHours})
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw *string
		if err := rows.Scan(&key, &raw); err != nil {
			return out, err
		}
		if raw == nil {
			continue
		}
		h, err := strconv.ParseFloat(*raw, 64)
		if err != nil || h <= 0 || h > maxSettingHours {
			continue
		}
		d := time.Duration(h * float64(time.Hour))
		switch key {
		case SettingOrphanTTLHours:
			out.OrphanTTL = d
		case SettingPurgeAfterHours:
			out.PurgeAfter = d
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if out.OrphanTTL == s.basePendingTTL() {
		s.ttlOverride.Store(0)
	} else {
		s.ttlOverride.Store(int64(out.OrphanTTL))
	}
	return out, nil
}

func (s *Service) basePendingTTL() time.Duration {
	if s.PendingTTL <= 0 {
		return DefaultPendingTTL
	}
	return s.PendingTTL
}

// Report ringkasan satu putaran pembersihan.
type Report struct {
	// Skipped: instance lain sedang membersihkan (kunci advisory dipegang).
	Skipped bool
	// OrphanLinks baris _record_files yatim yang dibuang (record-nya sudah tidak ada).
	OrphanLinks int
	// ExpiredPending upload yang tidak pernah dipasang sampai TTL, kini ditandai pending_delete.
	ExpiredPending int
	// ObjectsDeleted isi berkas yang dihapus dari driver (status menjadi deleted).
	ObjectsDeleted int
	// ObjectsFailed isi yang gagal dihapus (driver error); dicoba lagi di putaran berikutnya.
	ObjectsFailed int
	// ObjectsSkipped isi yang drivernya tidak tersedia di instance ini (mis. S3 belum diatur).
	ObjectsSkipped int
	// Purged baris metadata `deleted` yang melewati masa simpan dan dibuang.
	Purged int
}

func (r Report) changed() bool {
	return r.OrphanLinks+r.ExpiredPending+r.ObjectsDeleted+r.ObjectsFailed+r.Purged > 0
}

// Cleaner menjalankan pembersihan berkas berkala (PRD 6.3). Aman dijalankan di banyak instance sekaligus:
// satu putaran hanya berjalan di satu instance (kunci advisory sesi), dan setiap langkah idempoten.
type Cleaner struct {
	Service *Service
	// Interval antar putaran (0 = 5 menit).
	Interval time.Duration
	// StartDelay jeda sebelum putaran pertama (0 = 5 detik, memberi waktu migrasi dan startup selesai).
	StartDelay time.Duration
	// Batch jumlah berkas per kueri (0 = 200); MaxPerSweep batas pekerjaan per putaran (0 = 5000).
	Batch, MaxPerSweep int
	Logger             *slog.Logger
}

func (c *Cleaner) logger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}

func (c *Cleaner) batch() int {
	if c.Batch > 0 {
		return c.Batch
	}
	return defaultCleanBatch
}

func (c *Cleaner) maxWork() int {
	if c.MaxPerSweep > 0 {
		return c.MaxPerSweep
	}
	return defaultCleanMax
}

// Run membersihkan segera setelah dimulai, lalu setiap Interval sampai ctx dibatalkan.
func (c *Cleaner) Run(ctx context.Context) {
	iv := c.Interval
	if iv <= 0 {
		iv = defaultCleanInterval
	}
	delay := c.StartDelay
	if delay <= 0 {
		delay = 5 * time.Second
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := c.Sweep(ctx); err != nil && ctx.Err() == nil {
			c.logger().Error("pembersihan berkas gagal", "err", err)
		}
		t.Reset(iv)
	}
}

// cleanupLock kunci advisory sesi satu putaran pembersihan berkas.
const cleanupLock = "kancil_files_cleanup"

// Sweep menjalankan satu putaran: yatim _record_files → upload pending kedaluwarsa → hapus isi di driver
// → purge baris lama. Urutan ini disengaja: yatim dibersihkan sebelum purge supaya tidak memblokir
// foreign key, dan penandaan selalu di-COMMIT sebelum isi fisik dihapus.
func (c *Cleaner) Sweep(ctx context.Context) (Report, error) {
	var rep Report
	s := c.Service
	// Kunci advisory sesi dipegang koneksi tersendiri (bukan dari pool): pekerjaan putaran memakai pool,
	// dan koneksi pool yang tertahan sepanjang putaran bisa membuat pool kecil kehabisan koneksi. Menutup
	// koneksi ini otomatis melepas kunci, juga bila proses mati di tengah putaran.
	conn, err := pgx.ConnectConfig(ctx, s.Pool.Config().ConnConfig)
	if err != nil {
		return rep, fmt.Errorf("koneksi kunci pembersihan: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1, 0))`, cleanupLock).Scan(&locked); err != nil {
		return rep, err
	}
	if !locked {
		rep.Skipped = true
		return rep, nil
	}

	set, err := s.LoadSettings(ctx)
	if err != nil {
		return rep, fmt.Errorf("baca setelan berkas: %w", err)
	}
	if rep.OrphanLinks, err = c.orphanLinks(ctx); err != nil {
		return rep, fmt.Errorf("yatim _record_files: %w", err)
	}
	if rep.ExpiredPending, err = c.expirePending(ctx, set.OrphanTTL); err != nil {
		return rep, fmt.Errorf("upload yatim: %w", err)
	}
	if err := c.deleteObjects(ctx, &rep); err != nil {
		return rep, fmt.Errorf("hapus isi berkas: %w", err)
	}
	if rep.Purged, err = c.purge(ctx, set.PurgeAfter); err != nil {
		return rep, fmt.Errorf("purge baris berkas: %w", err)
	}
	if rep.changed() {
		c.record(ctx, rep)
	}
	return rep, nil
}

// orphanLinks membuang baris _record_files yang record-nya sudah tidak ada (atau collection-nya sudah
// dihapus) dan menandai berkasnya pending_delete, per collection di transaksi sendiri.
func (c *Cleaner) orphanLinks(ctx context.Context) (int, error) {
	s := c.Service
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT collection FROM _record_files`)
	if err != nil {
		return 0, err
	}
	var colls []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return 0, err
		}
		colls = append(colls, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	total := 0
	for _, name := range colls {
		n := 0
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, schema.Ident(name)).Scan(&exists); err != nil {
				return err
			}
			q := `DELETE FROM _record_files WHERE collection = $1 RETURNING file_id::text`
			if exists {
				q = `DELETE FROM _record_files rf WHERE rf.collection = $1
					AND NOT EXISTS (SELECT 1 FROM ` + schema.Ident(name) + ` t WHERE t.id = rf.record_id) RETURNING rf.file_id::text`
			}
			links, err := tx.Query(ctx, q, name)
			if err != nil {
				return err
			}
			var ids []string
			for links.Next() {
				var id string
				if err := links.Scan(&id); err != nil {
					links.Close()
					return err
				}
				ids = append(ids, id)
			}
			links.Close()
			if err := links.Err(); err != nil {
				return err
			}
			n = len(ids)
			if n == 0 {
				return nil
			}
			return release(ctx, tx, ids)
		})
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// expirePending menandai upload yang tidak pernah dipasang sampai TTL sebagai pending_delete. Pemasangan
// yang berlangsung bersamaan aman: claim mengunci barisnya dan memeriksa ulang status setelah menunggu.
func (c *Cleaner) expirePending(ctx context.Context, ttl time.Duration) (int, error) {
	tag, err := c.Service.Pool.Exec(ctx, `UPDATE _files SET status = 'pending_delete', delete_requested_at = now()
		WHERE status = 'pending' AND attached_at IS NULL AND created_at < now() - make_interval(secs => $1)`, ttl.Seconds())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// deleteObjects menghapus isi berkas pending_delete dari driver yang tercatat, lalu menandainya deleted.
// Berkas yang drivernya tidak tersedia di instance ini dilewati (instance lain atau konfigurasi nanti
// yang membersihkannya); kegagalan satu berkas tidak menghentikan yang lain.
func (c *Cleaner) deleteObjects(ctx context.Context, rep *Report) error {
	s := c.Service
	v, err := s.view(ctx)
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			return nil
		}
		return err
	}
	drivers := v.Manager.Names()
	cursorAt, cursorID := "-infinity", "00000000-0000-0000-0000-000000000000"
	handled := 0
	var firstErr error
	for handled < c.maxWork() {
		rows, err := s.Pool.Query(ctx, `SELECT id::text, storage_driver, storage_key, size_bytes, delete_requested_at::text
			FROM _files WHERE status = 'pending_delete' AND storage_driver = ANY($1)
			  AND (delete_requested_at, id) > ($2::timestamptz, $3::uuid)
			ORDER BY delete_requested_at, id LIMIT $4`, drivers, cursorAt, cursorID, c.batch())
		if err != nil {
			return err
		}
		type item struct {
			id, driver, requested string
			key                   *string
			size                  int64
		}
		var batch []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.id, &it.driver, &it.key, &it.size, &it.requested); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		for _, it := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			cursorAt, cursorID = it.requested, it.id
			handled++
			d, err := v.Manager.For(it.driver)
			if err != nil {
				rep.ObjectsSkipped++
				continue
			}
			obj := storage.Object{ID: it.id, Size: it.size}
			if it.key != nil {
				obj.Key = *it.key
			}
			if err := d.Delete(ctx, obj); err != nil {
				rep.ObjectsFailed++
				if firstErr == nil {
					firstErr = fmt.Errorf("berkas %s (%s): %w", it.id, it.driver, err)
				}
				continue
			}
			if _, err := s.Pool.Exec(ctx, `UPDATE _files SET status = 'deleted', deleted_at = now() WHERE id = $1 AND status = 'pending_delete'`, it.id); err != nil {
				return err
			}
			rep.ObjectsDeleted++
		}
	}
	if firstErr != nil {
		c.logger().Warn("sebagian isi berkas gagal dihapus; dicoba lagi di putaran berikutnya",
			"gagal", rep.ObjectsFailed, "contoh", firstErr.Error())
	}
	return nil
}

// purge membuang baris metadata `deleted` yang melewati masa simpan. Baris yang masih dirujuk
// _record_files tidak disentuh (foreign key RESTRICT); itu tanda ada yang salah, bukan alasan gagal.
func (c *Cleaner) purge(ctx context.Context, after time.Duration) (int, error) {
	total := 0
	for total < c.maxWork() {
		tag, err := c.Service.Pool.Exec(ctx, `DELETE FROM _files WHERE id IN (
				SELECT f.id FROM _files f WHERE f.status = 'deleted' AND f.deleted_at < now() - make_interval(secs => $1)
				  AND NOT EXISTS (SELECT 1 FROM _record_files rf WHERE rf.file_id = f.id)
				ORDER BY f.deleted_at LIMIT $2)`, after.Seconds(), c.batch())
		if err != nil {
			return total, err
		}
		n := int(tag.RowsAffected())
		total += n
		if n < c.batch() {
			break
		}
	}
	return total, nil
}

// record mencatat putaran yang mengubah sesuatu di _logs (data.kind = "file", data.action = "file.cleanup").
func (c *Cleaner) record(ctx context.Context, r Report) {
	level := "info"
	if r.ObjectsFailed > 0 {
		level = "warn"
	}
	data, _ := json.Marshal(map[string]any{
		"kind": "file", "action": "file.cleanup",
		"orphanLinks": r.OrphanLinks, "expiredPending": r.ExpiredPending, "objectsDeleted": r.ObjectsDeleted,
		"objectsFailed": r.ObjectsFailed, "objectsSkipped": r.ObjectsSkipped, "purged": r.Purged,
	})
	if _, err := c.Service.Pool.Exec(context.WithoutCancel(ctx), `INSERT INTO _logs (level, message, data) VALUES ($1, 'file.cleanup', $2)`, level, data); err != nil {
		c.logger().Warn("gagal mencatat pembersihan berkas", "err", err)
	}
	c.logger().Info("pembersihan berkas", "yatim", r.OrphanLinks, "kedaluwarsa", r.ExpiredPending,
		"dihapus", r.ObjectsDeleted, "gagal", r.ObjectsFailed, "dilewati", r.ObjectsSkipped, "purge", r.Purged)
}
