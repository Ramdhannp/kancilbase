// Package housekeeping menjalankan pembersihan berkala tabel sistem (PRD FR-19, 6.3): sesi dan token
// auth yang sudah tidak berguna, state OAuth2 kedaluwarsa, dan (task berikutnya) outbox realtime,
// riwayat cron, dan _logs. Aman dijalankan di banyak instance: satu putaran hanya berjalan di satu
// instance (kunci advisory sesi), dan setiap langkah idempoten serta menghapus per batch supaya
// tabel besar tidak terkunci lama.
package housekeeping

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/realtime"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

const (
	// DefaultInterval jarak antar putaran (bawaan 10 menit).
	DefaultInterval = 10 * time.Minute
	// DefaultBatch jumlah baris per DELETE.
	DefaultBatch = 1000
	// DefaultMaxBatches batas jumlah batch per langkah dalam satu putaran; sisanya dikerjakan putaran
	// berikutnya. Dengan batch 1.000 ini berarti 100.000 baris per langkah per putaran.
	DefaultMaxBatches = 100
	// DefaultSessionRetention masa simpan sesi setelah kedaluwarsa atau dicabut. Baris yang baru
	// kedaluwarsa masih dipakai untuk membedakan "kedaluwarsa" dari "tidak dikenal" di klien.
	DefaultSessionRetention = 7 * 24 * time.Hour
	// DefaultTokenRetention masa simpan token auth setelah kedaluwarsa; selama itu halaman verifikasi
	// atau reset masih bisa menjelaskan "tautan kedaluwarsa", bukan sekadar "tidak valid".
	DefaultTokenRetention = 24 * time.Hour

	// DefaultOutboxTTL umur baris _realtime_outbox sebelum dibersihkan; selama itu klien yang terputus
	// masih bisa menyambung ulang dengan Last-Event-ID dan menerima event yang terlewat.
	DefaultOutboxTTL = 5 * time.Minute

	defaultStartDelay = 15 * time.Second
	lockName          = "kancil_housekeeping"
)

// Nama langkah: kunci di Report.Counts dan log.
const (
	StepSessions       = "sessions"        // sesi kedaluwarsa atau dicabut lewat masa simpan
	StepTokens         = "auth_tokens"     // token kedaluwarsa lewat masa simpan
	StepOAuthStates    = "oauth_states"    // state OAuth2 kedaluwarsa
	StepOrphanSessions = "orphan_sessions" // sesi milik record yang sudah tidak ada
	StepOrphanTokens   = "orphan_tokens"   // token milik record yang sudah tidak ada
	StepOutbox         = "realtime_outbox" // baris _realtime_outbox lebih tua dari TTL
	StepCronRuns       = "cron_runs"       // baris _cron_runs running yang yatim ditandai gagal
	StepLogs           = "logs"            // baris _logs lebih tua dari logs.retention_days
)

// Housekeeper menjalankan pembersihan berkala.
type Housekeeper struct {
	Pool *pgxpool.Pool
	// Interval antar putaran (0 = DefaultInterval).
	Interval time.Duration
	// StartDelay jeda sebelum putaran pertama (0 = 15 detik, memberi waktu migrasi dan startup selesai).
	StartDelay time.Duration
	// Batch baris per DELETE (0 = DefaultBatch); MaxBatches batas batch per langkah per putaran
	// (0 = DefaultMaxBatches).
	Batch, MaxBatches int
	// SessionRetention dan TokenRetention masa simpan setelah kedaluwarsa/dicabut (0 = bawaan).
	SessionRetention, TokenRetention time.Duration
	// OutboxTTL umur baris _realtime_outbox (0 = DefaultOutboxTTL).
	OutboxTTL time.Duration
	// CronStaleAfter umur baris _cron_runs running tanpa pemegang kunci sebelum ditandai gagal: batas
	// waktu job (bawaan 1 menit) ditambah tenggang (0 = hooks.DefaultStaleAfter, 5 menit).
	CronStaleAfter time.Duration
	Logger         *slog.Logger
	// Stats (opsional) menampung hasil tiap putaran untuk metrik (/api/metrics); nil = tidak dicatat.
	Stats *Stats
}

// Report ringkasan satu putaran.
type Report struct {
	// Skipped: instance lain sedang bekerja (kunci advisory dipegang).
	Skipped bool
	// Counts jumlah baris yang dihapus/diubah per langkah (hanya langkah yang berjalan).
	Counts map[string]int
	// Batches jumlah DELETE yang dijalankan semua langkah (≥ 1 per langkah yang punya pekerjaan).
	Batches int
}

// Total jumlah baris yang ditangani semua langkah.
func (r Report) Total() int {
	n := 0
	for _, c := range r.Counts {
		n += c
	}
	return n
}

// step satu langkah pembersihan; fn mengembalikan jumlah baris yang ditangani.
type step struct {
	name string
	fn   func(ctx context.Context, r *Report) (int, error)
}

func (h *Housekeeper) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}

func (h *Housekeeper) batch() int {
	if h.Batch > 0 {
		return h.Batch
	}
	return DefaultBatch
}

func (h *Housekeeper) maxBatches() int {
	if h.MaxBatches > 0 {
		return h.MaxBatches
	}
	return DefaultMaxBatches
}

func (h *Housekeeper) sessionRetention() time.Duration {
	if h.SessionRetention > 0 {
		return h.SessionRetention
	}
	return DefaultSessionRetention
}

func (h *Housekeeper) tokenRetention() time.Duration {
	if h.TokenRetention > 0 {
		return h.TokenRetention
	}
	return DefaultTokenRetention
}

func (h *Housekeeper) outboxTTL() time.Duration {
	if h.OutboxTTL > 0 {
		return h.OutboxTTL
	}
	return DefaultOutboxTTL
}

func (h *Housekeeper) cronStaleAfter() time.Duration {
	if h.CronStaleAfter > 0 {
		return h.CronStaleAfter
	}
	return hooks.DefaultStaleAfter
}

func (h *Housekeeper) steps() []step {
	return []step{
		{StepSessions, h.expiredSessions},
		{StepTokens, h.expiredTokens},
		{StepOAuthStates, h.expiredOAuthStates},
		{StepOrphanSessions, func(ctx context.Context, r *Report) (int, error) { return h.orphans(ctx, r, "_sessions") }},
		{StepOrphanTokens, func(ctx context.Context, r *Report) (int, error) { return h.orphans(ctx, r, "_auth_tokens") }},
		{StepOutbox, h.expiredOutbox},
		{StepCronRuns, h.abandonedCronRuns},
		{StepLogs, h.expiredLogs},
	}
}

// Run membersihkan setelah StartDelay, lalu setiap Interval, sampai ctx dibatalkan. Run baru kembali
// setelah putaran yang sedang berjalan berhenti (pembatalan ctx menghentikan DELETE yang berjalan),
// jadi pemanggil bisa menunggunya sebelum menutup pool.
func (h *Housekeeper) Run(ctx context.Context) {
	iv := h.Interval
	if iv <= 0 {
		iv = DefaultInterval
	}
	delay := h.StartDelay
	if delay <= 0 {
		delay = defaultStartDelay
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := h.Sweep(ctx); err != nil && ctx.Err() == nil {
			h.logger().Error("housekeeping gagal", "err", err)
		}
		t.Reset(iv)
	}
}

// Sweep menjalankan satu putaran. Langkah yang gagal tidak menghentikan langkah lain; semua error
// dikembalikan digabung bersama laporan.
func (h *Housekeeper) Sweep(ctx context.Context) (Report, error) {
	start := time.Now()
	rep, err := h.sweep(ctx)
	h.Stats.record(rep, time.Since(start), err)
	return rep, err
}

func (h *Housekeeper) sweep(ctx context.Context) (Report, error) {
	rep := Report{Counts: map[string]int{}}
	// Kunci advisory sesi dipegang koneksi tersendiri (bukan dari pool) supaya pool kecil tidak
	// kehabisan koneksi selama putaran. Menutup koneksi ini melepas kunci, juga bila proses mati.
	conn, err := pgx.ConnectConfig(ctx, h.Pool.Config().ConnConfig)
	if err != nil {
		return rep, fmt.Errorf("koneksi kunci housekeeping: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1, 0))`, lockName).Scan(&locked); err != nil {
		return rep, err
	}
	if !locked {
		rep.Skipped = true
		return rep, nil
	}

	var errs []error
	for _, st := range h.steps() {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		n, err := st.fn(ctx, &rep)
		if n > 0 {
			rep.Counts[st.name] = n
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", st.name, err))
		}
	}
	if rep.Total() > 0 || len(errs) > 0 {
		h.record(ctx, rep, errs)
	}
	return rep, errors.Join(errs...)
}

// deleteBatches menjalankan stmt (DELETE/UPDATE ... LIMIT $n dengan argumen args lalu batch di
// akhir) berulang sampai tidak ada lagi baris atau batas batch per putaran tercapai.
func (h *Housekeeper) deleteBatches(ctx context.Context, r *Report, sql string, args ...any) (int, error) {
	total := 0
	args = append(args, h.batch())
	for i := 0; i < h.maxBatches(); i++ {
		tag, err := h.Pool.Exec(ctx, sql, args...)
		if err != nil {
			return total, err
		}
		n := int(tag.RowsAffected())
		if n > 0 {
			r.Batches++
		}
		total += n
		if n < h.batch() {
			break
		}
	}
	return total, nil
}

func seconds(d time.Duration) float64 { return d.Seconds() }

// expiredSessions: sesi yang kedaluwarsa atau dicabut lebih dari masa simpan.
func (h *Housekeeper) expiredSessions(ctx context.Context, r *Report) (int, error) {
	return h.deleteBatches(ctx, r, `DELETE FROM _sessions WHERE id IN (
			SELECT id FROM _sessions
			WHERE expires_at < now() - make_interval(secs => $1)
			   OR revoked_at < now() - make_interval(secs => $1)
			LIMIT $2)`, seconds(h.sessionRetention()))
}

// expiredTokens: token verifikasi/reset/otp/oauth_code yang kedaluwarsa lebih dari masa simpan.
func (h *Housekeeper) expiredTokens(ctx context.Context, r *Report) (int, error) {
	return h.deleteBatches(ctx, r, `DELETE FROM _auth_tokens WHERE id IN (
			SELECT id FROM _auth_tokens WHERE expires_at < now() - make_interval(secs => $1) LIMIT $2)`, seconds(h.tokenRetention()))
}

// expiredOAuthStates: state OAuth2 yang tidak pernah dipakai callback dan sudah kedaluwarsa.
func (h *Housekeeper) expiredOAuthStates(ctx context.Context, r *Report) (int, error) {
	return h.deleteBatches(ctx, r, `DELETE FROM _oauth_states WHERE id IN (
			SELECT id FROM _oauth_states WHERE expires_at < now() LIMIT $1)`)
}

// record mencatat putaran yang mengubah sesuatu (atau gagal) di _logs dan slog.
func (h *Housekeeper) record(ctx context.Context, r Report, errs []error) {
	level := "info"
	if len(errs) > 0 {
		level = "warn"
	}
	data := map[string]any{"kind": "housekeeping", "action": "housekeeping.sweep", "batches": r.Batches}
	counts := map[string]int{}
	attrs := []any{}
	names := make([]string, 0, len(r.Counts))
	for name := range r.Counts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		counts[name] = r.Counts[name]
		attrs = append(attrs, name, r.Counts[name])
	}
	data["counts"] = counts
	if len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Error()
		}
		data["errors"] = msgs
		attrs = append(attrs, "errors", len(errs))
	}
	raw, _ := json.Marshal(data)
	if _, err := h.Pool.Exec(context.WithoutCancel(ctx), `INSERT INTO _logs (level, message, data) VALUES ($1, 'housekeeping.sweep', $2)`, level, raw); err != nil {
		h.logger().Warn("gagal mencatat housekeeping", "err", err)
	}
	h.logger().Log(ctx, slog.LevelInfo, "housekeeping", attrs...)
}

// orphans menghapus baris table (_sessions atau _auth_tokens) yang pemiliknya (collection +
// record_id, termasuk _superusers) sudah tidak ada: recordnya dihapus, atau collection-nya sudah
// dihapus sehingga tabelnya tidak ada lagi. Per collection supaya satu collection yang rusak tidak
// menghentikan yang lain.
func (h *Housekeeper) orphans(ctx context.Context, r *Report, table string) (int, error) {
	rows, err := h.Pool.Query(ctx, `SELECT DISTINCT collection FROM `+table)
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
	var errs []error
	for _, name := range colls {
		var exists bool
		if err := h.Pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, schema.Ident(name)).Scan(&exists); err != nil {
			errs = append(errs, err)
			continue
		}
		q := `DELETE FROM ` + table + ` WHERE id IN (SELECT id FROM ` + table + ` WHERE collection = $1 LIMIT $2)`
		if exists {
			q = `DELETE FROM ` + table + ` WHERE id IN (SELECT o.id FROM ` + table + ` o WHERE o.collection = $1
				AND NOT EXISTS (SELECT 1 FROM ` + schema.Ident(name) + ` t WHERE t.id = o.record_id) LIMIT $2)`
		}
		n, err := h.deleteBatches(ctx, r, q, name)
		total += n
		if err != nil {
			errs = append(errs, fmt.Errorf("collection %q: %w", name, err))
		}
	}
	return total, errors.Join(errs...)
}

// expiredOutbox menghapus baris _realtime_outbox yang lebih tua dari OutboxTTL, per batch menurut id
// naik. Setiap batch menaikkan watermark (realtime.SettingOutboxWatermark) di transaksi yang sama,
// supaya broker tahu klien dengan Last-Event-ID di bawahnya harus menerima "reset", dan klien yang
// id-nya tepat di watermark atau lebih baru tetap bisa di-replay penuh.
func (h *Housekeeper) expiredOutbox(ctx context.Context, r *Report) (int, error) {
	total := 0
	for i := 0; i < h.maxBatches(); i++ {
		n := 0
		err := pgx.BeginFunc(ctx, h.Pool, func(tx pgx.Tx) error {
			var maxID *int64
			if err := tx.QueryRow(ctx, `WITH del AS (
					DELETE FROM _realtime_outbox WHERE id IN (
						SELECT id FROM _realtime_outbox WHERE created_at < now() - make_interval(secs => $1)
						ORDER BY id LIMIT $2)
					RETURNING id)
				SELECT count(*), max(id) FROM del`, seconds(h.outboxTTL()), h.batch()).Scan(&n, &maxID); err != nil {
				return err
			}
			if maxID == nil {
				return nil
			}
			_, err := tx.Exec(ctx, `INSERT INTO _settings (key, value) VALUES ($1, to_jsonb($2::bigint))
				ON CONFLICT (key) DO UPDATE SET updated_at = now(),
					value = to_jsonb(GREATEST((_settings.value #>> '{}')::bigint, $2::bigint))`,
				realtime.SettingOutboxWatermark, *maxID)
			return err
		})
		if err != nil {
			return total, err
		}
		if n > 0 {
			r.Batches++
		}
		total += n
		if n < h.batch() {
			break
		}
	}
	return total, nil
}

// abandonedCronRuns menandai baris _cron_runs running yang yatim (prosesnya mati) sebagai error
// dengan alasan "abandoned". Baris job yang masih berjalan tidak disentuh: ia memegang kunci advisory
// jobnya, dan baris yang belum melewati CronStaleAfter dibiarkan.
func (h *Housekeeper) abandonedCronRuns(ctx context.Context, r *Report) (int, error) {
	n, err := hooks.ReapStaleRuns(ctx, h.Pool, time.Now().Add(-h.cronStaleAfter()))
	if n > 0 {
		r.Batches++
	}
	return n, err
}
