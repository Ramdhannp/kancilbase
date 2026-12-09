package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/records"
)

// DefaultTimeout batas waktu satu eksekusi rantai hook.
const DefaultTimeout = 5 * time.Second

// Runtime menjalankan hook record dari Registry aktif. Memenuhi records.HookRunner.
type Runtime struct {
	Store   *Store
	Timeout time.Duration
	Logger  *slog.Logger
}

var _ records.HookRunner = (*Runtime)(nil)

func (rt *Runtime) timeout() time.Duration {
	if rt.Timeout > 0 {
		return rt.Timeout
	}
	return DefaultTimeout
}

func (rt *Runtime) logger() *slog.Logger {
	if rt.Logger != nil {
		return rt.Logger
	}
	return slog.Default()
}

// HasHooks apakah ada hook untuk event + collection (termasuk hook "*").
func (rt *Runtime) HasHooks(event, collection string) bool {
	reg := rt.Store.Current()
	return reg != nil && len(reg.RecordHooks(event, collection)) > 0
}

// RunBefore menjalankan rantai hook before*. Hook wajib memanggil e.next() agar operasi berlanjut.
func (rt *Runtime) RunBefore(ctx context.Context, ev *records.HookEvent) error {
	return rt.runRecord(ctx, ev.Action.BeforeEvent(), ev, true)
}

// RunAfter menjalankan rantai hook after*; error hanya dicatat.
func (rt *Runtime) RunAfter(ctx context.Context, ev *records.HookEvent) {
	if err := rt.runRecord(ctx, ev.Action.AfterEvent(), ev, false); err != nil {
		var he *records.HookError
		if errors.As(err, &he) {
			rt.logger().Error("hook after gagal", "event", ev.Action.AfterEvent(), "collection", ev.Collection.Name, "file", he.File, "line", he.Line, "err", he.Message, "cause", he.Cause)
			return
		}
		rt.logger().Error("hook after gagal", "event", ev.Action.AfterEvent(), "collection", ev.Collection.Name, "err", err)
	}
}

// execution satu VM yang menjalankan file-file yang dibutuhkan rantai hook.
type execution struct {
	vm       *goja.Runtime
	handlers map[string][]goja.Callable
	output   []string
	// active keluaran handler yang sedang berjalan (bertumpuk saat e.next() memanggil hook berikutnya).
	active *[]string
}

// newExecution menyiapkan VM baru: file yang memuat hook di rantai dijalankan ulang untuk
// mendapatkan handler-nya. Registry tidak berubah selama eksekusi (hot reload menukar pointer).
func (rt *Runtime) newExecution(ctx context.Context, reg *Registry, files []string, db records.DB) (*execution, error) {
	ex := &execution{vm: goja.New(), handlers: map[string][]goja.Callable{}}
	env := &vmEnv{
		add: func(r Registration, fn goja.Callable) { ex.handlers[r.File] = append(ex.handlers[r.File], fn) },
		log: func(level, file string, args []goja.Value) {
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = a.String()
			}
			msg := strings.Join(parts, " ")
			ex.output = append(ex.output, msg)
			if ex.active != nil {
				*ex.active = append(*ex.active, msg)
			}
			rt.logger().Log(ctx, slogLevel(level), msg, "hook", file)
		},
	}
	if db != nil {
		env.db = func() goja.Value { return dbObject(ctx, ex.vm, db) }
	}
	installGlobals(ex.vm, env)
	for _, f := range files {
		prog := reg.Program(f)
		if prog == nil {
			return nil, fmt.Errorf("program %s tidak tersedia", f)
		}
		env.file = f
		if _, err := ex.vm.RunProgram(prog); err != nil {
			return nil, err
		}
	}
	return ex, nil
}

func (rt *Runtime) runRecord(ctx context.Context, event string, ev *records.HookEvent, mustProceed bool) error {
	reg := rt.Store.Current()
	if reg == nil {
		return nil
	}
	chain := reg.RecordHooks(event, ev.Collection.Name)
	if len(chain) == 0 {
		return nil
	}
	var files []string
	seen := map[string]bool{}
	for _, h := range chain {
		if !seen[h.File] {
			seen[h.File] = true
			files = append(files, h.File)
		}
	}

	ex, err := rt.newExecution(ctx, reg, files, ev.DB)
	if err != nil {
		return rt.toHookError(chain[0], err)
	}
	vm := ex.vm
	stop := rt.guard(ctx, vm)
	defer stop()

	e := vm.NewObject()
	_ = e.Set("record", recordObject(vm, ev.Record))
	if ev.Original != nil {
		_ = e.Set("original", recordObject(vm, ev.Original))
	} else {
		_ = e.Set("original", goja.Null())
	}
	if ev.Auth != nil {
		_ = e.Set("auth", recordObject(vm, ev.Auth))
	} else {
		_ = e.Set("auth", goja.Null())
	}
	_ = e.Set("system", ev.System)
	col := vm.NewObject()
	_ = col.Set("name", ev.Collection.Name)
	_ = col.Set("type", string(ev.Collection.Type))
	_ = e.Set("collection", col)
	_ = e.Set("action", strings.ToLower(string(ev.Action)))

	proceeded := false
	current := chain[0]
	var run func(i int) error
	run = func(i int) error {
		if i == len(chain) {
			proceeded = true
			return nil
		}
		h := chain[i]
		fns := ex.handlers[h.File]
		if h.Index >= len(fns) {
			return fmt.Errorf("handler %s#%d tidak ditemukan", h.File, h.Index)
		}
		called := false
		_ = e.Set("next", func(goja.FunctionCall) goja.Value {
			if called {
				panic(vm.NewTypeError("e.next() dipanggil lebih dari sekali"))
			}
			called = true
			if err := run(i + 1); err != nil {
				// Lempar ulang ke JS agar try/catch di hook sebelumnya bisa menangkapnya.
				var jsErr *goja.Exception
				if errors.As(err, &jsErr) {
					panic(jsErr)
				}
				panic(vm.NewGoError(err))
			}
			return goja.Undefined()
		})
		return rt.track(ctx, ex, h, Execution{Target: h.Event + " " + ev.Collection.Name, RecordID: recordID(ev)}, func() error {
			current = h
			_, err := fns[h.Index](goja.Undefined(), e)
			if err == nil && mustProceed && !called {
				return errNoNext
			}
			return err
		}, mustProceed)
	}
	err = run(0)
	if errors.Is(err, errNoNext) || (err == nil && mustProceed && !proceeded) {
		return noNextError(current)
	}
	if err != nil {
		return rt.toHookError(current, err)
	}
	return nil
}

// errNoNext hook before* selesai tanpa memanggil e.next().
var errNoNext = errors.New("hook tidak memanggil e.next()")

func noNextError(h Registration) *records.HookError {
	return &records.HookError{
		Status: 500, File: h.File, Line: h.Line,
		Message: fmt.Sprintf("Hook %s di %s:%d tidak memanggil e.next(); operasi dibatalkan.", h.Event, h.File, h.Line),
	}
}

func recordID(ev *records.HookEvent) string {
	for _, m := range []map[string]any{ev.Record, ev.Original} {
		if id, ok := m["id"].(string); ok {
			return id
		}
	}
	return ""
}

// track menjalankan satu handler dan mencatat eksekusinya (durasi, status, pesan, stack, output).
// rollback=true untuk handler yang kegagalannya membatalkan transaksi (before*, route, cron).
func (rt *Runtime) track(ctx context.Context, ex *execution, h Registration, rec Execution, call func() error, rollback bool) error {
	var own []string
	prev := ex.active
	ex.active = &own
	start := time.Now()
	err := call()
	ex.active = prev

	meta := metaFrom(ctx)
	rec.At, rec.File, rec.Line, rec.Kind = start.UTC(), h.File, h.Line, h.Kind
	rec.DurationMs = time.Since(start).Milliseconds()
	rec.RequestID, rec.Output = meta.RequestID, own
	if rec.Actor == "" {
		rec.Actor = meta.Actor
	}
	rec.Status = ExecOK
	if err != nil {
		rec.Status, rec.RolledBack = ExecError, rollback
		var ie *goja.InterruptedError
		var jsErr *goja.Exception
		switch {
		case errors.As(err, &ie):
			rec.Status = ExecTimeout
			rec.Message = rt.toHookError(h, err).(*records.HookError).Message
		case errors.Is(err, errNoNext):
			rec.Message = noNextError(h).Message
		default:
			if he, ok := rt.toHookError(h, err).(*records.HookError); ok {
				rec.Message = he.Message
			} else {
				rec.Message = err.Error()
			}
			if errors.As(err, &jsErr) {
				rec.Stack = jsErr.String()
			}
		}
	}
	rt.Store.Executions().Add(ctx, rec)
	return err
}

// guard menghentikan VM bila melewati batas waktu atau context request dibatalkan.
func (rt *Runtime) guard(ctx context.Context, vm *goja.Runtime) func() {
	timer := time.AfterFunc(rt.timeout(), func() { vm.Interrupt(errTimeout) })
	stopCtx := context.AfterFunc(ctx, func() { vm.Interrupt(context.Canceled) })
	return func() {
		timer.Stop()
		stopCtx()
	}
}

var errTimeout = errors.New("timeout")

// toHookError mengubah exception JS menjadi HookError: ApiError (BadRequestError, dst.) menjadi
// status HTTP-nya; error lain menjadi 500 dan detailnya hanya untuk log.
func (rt *Runtime) toHookError(h Registration, err error) error {
	he := &records.HookError{Status: 500, File: h.File, Line: h.Line}
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		if ie.Value() == errTimeout {
			he.Message = fmt.Sprintf("Hook di %s melebihi batas waktu %s.", h.File, rt.timeout())
		} else {
			he.Message = "Request dibatalkan saat hook berjalan."
		}
		return he
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		for _, f := range ex.Stack() {
			if f.SrcName() != "" && f.SrcName() != "<native>" && f.Position().Line > 0 {
				he.File, he.Line = f.SrcName(), f.Position().Line
				break
			}
		}
		if obj, ok := ex.Value().(*goja.Object); ok {
			if st := obj.Get("status"); st != nil && !goja.IsUndefined(st) {
				if code := int(st.ToInteger()); code >= 400 && code < 600 {
					he.Status = code
					he.Message = obj.Get("message").String()
					if d, ok := obj.Get("data").Export().(map[string]any); ok && len(d) > 0 {
						he.Data = d
					}
					return he
				}
			}
		}
		he.Message = ex.Value().String()
		he.Cause = ex.String()
		return he
	}
	var fe records.FieldErrors
	if errors.As(err, &fe) {
		return err
	}
	he.Message = err.Error()
	return he
}

func slogLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

// recordObject membungkus map record untuk JS: get(name), set(name, value), id, toJSON().
// set() mengubah map asli, sehingga perubahan di hook before* ikut tersimpan.
func recordObject(vm *goja.Runtime, m map[string]any) *goja.Object {
	o := vm.NewObject()
	_ = o.Set("get", func(name string) goja.Value {
		v, ok := m[name]
		if !ok {
			return goja.Null()
		}
		return vm.ToValue(v)
	})
	_ = o.Set("set", func(name string, v goja.Value) {
		if strings.TrimSpace(name) == "" {
			panic(vm.NewTypeError("record.set: nama field kosong"))
		}
		m[name] = v.Export()
	})
	_ = o.Set("has", func(name string) bool { _, ok := m[name]; return ok })
	// toJSON: salinan berbentuk JSON murni (waktu → string RFC 3339, dst.), supaya
	// JSON.stringify(record) sama dengan respons API.
	_ = o.Set("toJSON", func() any {
		raw, err := json.Marshal(m)
		if err != nil {
			return m
		}
		var out any
		_ = json.Unmarshal(raw, &out)
		return out
	})
	if id, ok := m["id"]; ok {
		_ = o.Set("id", id)
	}
	return o
}

// dbObject isi $app.db(): query(sql, ...args) → array baris, exec(sql, ...args) → jumlah baris.
// Parameter selalu memakai placeholder $1, $2 (bukan string yang digabung).
func dbObject(ctx context.Context, vm *goja.Runtime, db records.DB) goja.Value {
	o := vm.NewObject()
	_ = o.Set("query", func(call goja.FunctionCall) goja.Value {
		sql, args := sqlArgs(call)
		var list []map[string]any
		err := savepoint(ctx, db, func(d records.DB) error {
			rows, err := d.Query(ctx, sql, args...)
			if err != nil {
				return err
			}
			list, err = pgx.CollectRows(rows, pgx.RowToMap)
			return err
		})
		if err != nil {
			panic(vm.NewGoError(err))
		}
		out := make([]any, len(list))
		for i, row := range list {
			for k, v := range row {
				row[k] = jsValue(v)
			}
			out[i] = row
		}
		return vm.ToValue(out)
	})
	_ = o.Set("exec", func(call goja.FunctionCall) goja.Value {
		sql, args := sqlArgs(call)
		var n int64
		err := savepoint(ctx, db, func(d records.DB) error {
			tag, err := d.Exec(ctx, sql, args...)
			n = tag.RowsAffected()
			return err
		})
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(n)
	})
	return o
}

// savepoint menjalankan satu perintah $app.db() di dalam SAVEPOINT bila db adalah transaksi
// operasi utama. Error SQL yang ditangkap hook (try/catch) hanya membatalkan perintah itu, bukan
// seluruh transaksi; error yang tidak ditangkap tetap membuat seluruh operasi di-ROLLBACK.
func savepoint(ctx context.Context, db records.DB, fn func(records.DB) error) error {
	tx, ok := db.(pgx.Tx)
	if !ok {
		return fn(db)
	}
	return pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error { return fn(sp) })
}

func sqlArgs(call goja.FunctionCall) (string, []any) {
	sql := call.Argument(0).String()
	args := make([]any, 0, len(call.Arguments))
	for _, a := range call.Arguments[1:] {
		args = append(args, a.Export())
	}
	return sql, args
}

// jsValue menyederhanakan nilai dari pgx agar enak dipakai di JS (uuid & waktu jadi string).
func jsValue(v any) any {
	switch x := v.(type) {
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", x[0:4], x[4:6], x[6:8], x[8:10], x[10:16])
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	}
	return v
}
