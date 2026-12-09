package records

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// HookAction operasi data yang memicu hook record.
type HookAction string

const (
	HookCreate HookAction = "Create"
	HookUpdate HookAction = "Update"
	HookDelete HookAction = "Delete"
)

// BeforeEvent nama event hook before* untuk aksi ini, mis. onRecordBeforeCreate.
func (a HookAction) BeforeEvent() string { return "onRecordBefore" + string(a) }

// AfterEvent nama event hook after* untuk aksi ini, mis. onRecordAfterCreate.
func (a HookAction) AfterEvent() string { return "onRecordAfter" + string(a) }

// DB koneksi yang dipakai $app.db() di hook: transaksi request untuk before*, pool untuk after*.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// HookEvent data yang diterima hook.
type HookEvent struct {
	Collection *schema.Collection
	Action     HookAction
	// Before create/update: field yang akan disimpan (boleh diubah hook). Before delete dan semua
	// after*: record lengkap (tanpa field tersembunyi).
	Record map[string]any
	// Original baris sebelum operasi (update/delete), bila tersedia.
	Original Record
	// Auth record pengguna yang login (nil = anonim/superuser).
	Auth map[string]any
	// System true bila perubahan dilakukan server sendiri atas permintaan yang terverifikasi di luar
	// rule pengguna (mis. konfirmasi verifikasi email), lewat Service.UpdateSystem. Rule update
	// pengguna tidak dinilai dan Auth kosong; hook tidak boleh mengandalkan Auth untuk
	// memutuskan siapa pelakunya. Di hook JS tersedia sebagai e.system.
	System bool
	DB     DB
}

// HookRunner menjalankan hook record (implementasi: runtime goja di paket hooks).
type HookRunner interface {
	HasHooks(event, collection string) bool
	// RunBefore dijalankan di dalam transaksi; error membatalkan operasi (ROLLBACK).
	RunBefore(ctx context.Context, ev *HookEvent) error
	// RunAfter dijalankan setelah COMMIT; error hanya dicatat, respons tidak berubah.
	RunAfter(ctx context.Context, ev *HookEvent)
}

// HookError kegagalan hook yang diteruskan ke klien sebagai status HTTP.
type HookError struct {
	Status  int
	Message string
	Data    map[string]any
	// File & Line lokasi di kb_hooks/ (untuk log; tidak dikirim ke klien bila Status 500).
	File  string
	Line  int
	Cause string
}

func (e *HookError) Error() string {
	if e.File != "" {
		return fmt.Sprintf("hook %s:%d: %s", e.File, e.Line, e.Message)
	}
	return "hook: " + e.Message
}

type ctxAuthKey struct{}

// WithAuth menyimpan record pengguna yang login di context agar ikut ke hook (e.auth).
func WithAuth(ctx context.Context, auth map[string]any) context.Context {
	return context.WithValue(ctx, ctxAuthKey{}, auth)
}

type ctxSystemKey struct{}

// WithSystem menandai context sebagai perubahan sistem (lihat HookEvent.System).
func WithSystem(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxSystemKey{}, true)
}

func systemFrom(ctx context.Context) bool { v, _ := ctx.Value(ctxSystemKey{}).(bool); return v }

type ctxSessionKey struct{}

// WithSession menyimpan id sesi pemanggil. Saat password record auth diganti, semua sesi akun itu
// dicabut kecuali yang ini, supaya orang yang mengganti password tidak ikut keluar.
func WithSession(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxSessionKey{}, id)
}

func sessionFrom(ctx context.Context) string {
	id, _ := ctx.Value(ctxSessionKey{}).(string)
	return id
}

func authFrom(ctx context.Context) map[string]any {
	a, _ := ctx.Value(ctxAuthKey{}).(map[string]any)
	return a
}

func (s *Service) hasHook(event string, c *schema.Collection) bool {
	return s.Hooks != nil && s.Hooks.HasHooks(event, c.Name)
}

// runAfter menjalankan hook after* setelah COMMIT memakai pool (bukan transaksi yang sudah selesai).
func (s *Service) runAfter(ctx context.Context, c *schema.Collection, a HookAction, rec, original Record) {
	if !s.hasHook(a.AfterEvent(), c) {
		return
	}
	s.Hooks.RunAfter(context.WithoutCancel(ctx), &HookEvent{Collection: c, Action: a, Record: maps.Clone(rec), Original: original, Auth: authFrom(ctx), System: systemFrom(ctx), DB: s.Pool})
}

// lockRow membaca baris yang lolos rule dan menguncinya sampai transaksi selesai (untuk hook).
func lockRow(ctx context.Context, tx pgx.Tx, c *schema.Collection, id string, check Cond) (Record, error) {
	rows, err := tx.Query(ctx,
		`SELECT `+selectList(c)+` FROM `+schema.Ident(c.Name)+` `+Alias+` WHERE `+Alias+`.id = `+check.param(1)+` AND `+check.sql()+` FOR UPDATE OF `+Alias,
		append(append([]any{}, check.Args...), id)...)
	if err != nil {
		return nil, err
	}
	items, err := scanRecords(rows)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	return items[0], nil
}

// changedFields isi yang perlu ditulis setelah hook update: field dari body ditambah field yang
// diubah hook (berbeda dari baris lama). Field sistem tidak pernah ikut.
func changedFields(body, original, record map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range record {
		switch k {
		case "id", "created_at", "updated_at", "collectionName":
			continue
		}
		if _, inBody := body[k]; inBody || !reflect.DeepEqual(v, original[k]) {
			out[k] = v
		}
	}
	return out
}
