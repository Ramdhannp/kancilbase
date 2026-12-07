package hooks

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// Transpiler mengubah sumber TypeScript menjadi JavaScript (esbuild yang di-embed).
// Error yang memenuhi interface positioned dipakai untuk menunjuk baris & kolom.
type Transpiler func(path, src string) (string, error)

// PositionedError error dengan posisi di file sumber (mis. dari transpiler).
type PositionedError interface {
	error
	Position() (line, column int)
}

// Options pengaturan pemuat.
type Options struct {
	// Dir folder hooks; kosong = DefaultDir.
	Dir string
	// Transpile untuk file .ts; nil = Esbuild (esbuild yang di-embed).
	Transpile Transpiler
	// LoadTimeout batas waktu menjalankan kode tingkat atas satu file (default 2 detik).
	LoadTimeout time.Duration
	// MaxFileBytes ukuran maksimum satu file (default 1 MiB).
	MaxFileBytes int64
	Now          func() time.Time
}

func (o Options) withDefaults() Options {
	if o.Dir == "" {
		o.Dir = DefaultDir
	}
	if o.LoadTimeout <= 0 {
		o.LoadTimeout = 2 * time.Second
	}
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = 1 << 20
	}
	if o.Transpile == nil {
		o.Transpile = Esbuild
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// Load membaca semua file .js/.ts di folder hooks (rekursif, urut path) dan mencatat pendaftarannya.
// Folder yang tidak ada menghasilkan Registry kosong. File yang gagal hanya menandai dirinya sendiri.
func Load(opts Options) (*Registry, error) {
	opts = opts.withDefaults()
	reg := &Registry{Dir: opts.Dir, LoadedAt: opts.Now(), Files: []FileStatus{}, Conflicts: []Conflict{}, programs: map[string]*goja.Program{}}

	paths, err := listFiles(opts.Dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return reg, nil
		}
		return nil, fmt.Errorf("baca folder hooks: %w", err)
	}
	for _, rel := range paths {
		st, prog := loadFile(opts, rel)
		reg.Files = append(reg.Files, st)
		if prog != nil {
			reg.programs[rel] = prog
		}
	}
	reg.Conflicts = detectConflicts(reg.Files)
	return reg, nil
}

// listFiles path relatif (garis miring "/") file hook, terurut alfabet. File/folder tersembunyi,
// node_modules dan deklarasi .d.ts dilewati.
func listFiles(dir string) ([]string, error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, err
	}
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if p != dir && (strings.HasPrefix(name, ".") || name == "node_modules") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || strings.HasSuffix(name, ".d.ts") {
			return nil
		}
		if ext := filepath.Ext(name); ext != ".js" && ext != ".ts" {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out, err
}

func loadFile(opts Options, rel string) (FileStatus, *goja.Program) {
	st := FileStatus{Path: rel, Language: strings.TrimPrefix(filepath.Ext(rel), "."), Status: "error", LoadedAt: opts.Now(), Registrations: []Registration{}}
	full := filepath.Join(opts.Dir, filepath.FromSlash(rel))
	info, err := os.Stat(full)
	if err != nil {
		st.Error = &LoadError{Message: "Tidak bisa membaca file: " + err.Error()}
		return st, nil
	}
	st.SizeBytes = int(info.Size())
	if info.Size() > opts.MaxFileBytes {
		st.Error = &LoadError{Message: fmt.Sprintf("File terlalu besar (%d byte, maksimal %d).", info.Size(), opts.MaxFileBytes)}
		return st, nil
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		st.Error = &LoadError{Message: "Tidak bisa membaca file: " + err.Error()}
		return st, nil
	}
	src := string(raw)
	if st.Language == "ts" {
		js, err := opts.Transpile(rel, src)
		if err != nil {
			st.Error = &LoadError{Message: err.Error()}
			var pe PositionedError
			if errors.As(err, &pe) {
				st.Error.Line, st.Error.Column = pe.Position()
			}
			return st, nil
		}
		src = js
	}

	prog, err := goja.Compile(rel, src, false)
	if err != nil {
		st.Error = compileError(err)
		return st, nil
	}
	regs, lerr := collect(opts, rel, prog)
	if lerr != nil {
		st.Error = lerr
		return st, nil
	}
	st.Status = "loaded"
	st.Registrations = regs
	return st, prog
}

func compileError(err error) *LoadError {
	var se *goja.CompilerSyntaxError
	if errors.As(err, &se) {
		le := &LoadError{Message: "SyntaxError: " + se.Message}
		if se.File != nil {
			pos := se.File.Position(se.Offset)
			le.Line, le.Column = pos.Line, pos.Column
		} else if m := parserPos.FindStringSubmatch(se.Message); m != nil {
			// Error parser goja berbentuk "file.js: Line 3:38 Unexpected token {".
			le.Line, _ = strconv.Atoi(m[1])
			le.Column, _ = strconv.Atoi(m[2])
			le.Message = "SyntaxError: " + m[3]
		}
		return le
	}
	return &LoadError{Message: err.Error()}
}

var parserPos = regexp.MustCompile(`Line (\d+):(\d+) (.*?)(?: \(and \d+ more errors\))?$`)

// collect menjalankan kode tingkat atas file di VM tersendiri dengan fungsi pendaftaran yang
// mencatat panggilan beserta barisnya. Handler belum dijalankan di tahap ini.
func collect(opts Options, rel string, prog *goja.Program) ([]Registration, *LoadError) {
	vm := goja.New()
	regs := []Registration{}
	env := &vmEnv{file: rel, add: func(r Registration, _ goja.Callable) { regs = append(regs, r) }}
	installGlobals(vm, env)

	timer := time.AfterFunc(opts.LoadTimeout, func() { vm.Interrupt("timeout") })
	defer timer.Stop()
	if _, err := vm.RunProgram(prog); err != nil {
		return nil, runError(rel, err, opts.LoadTimeout)
	}
	return regs, nil
}

// vmEnv menghubungkan fungsi global di VM dengan pemanggilnya: saat memuat (mencatat registrasi)
// atau saat runtime (menyimpan handler, $app.db() ke transaksi request).
type vmEnv struct {
	// file sedang dijalankan; diganti sebelum tiap RunProgram bila satu VM menjalankan banyak file.
	file  string
	count map[string]int
	add   func(Registration, goja.Callable)
	// db mengembalikan objek $app.db(); nil = ditolak (saat file dimuat).
	db func() goja.Value
	// log menerima $app.logger().<level>() dan console.*; nil = diam.
	log func(level, file string, args []goja.Value)
}

// installGlobals memasang onRecord*, routerAdd, cronAdd, $apis, $app, console dan kelas error HTTP.
func installGlobals(vm *goja.Runtime, env *vmEnv) {
	vm.SetFieldNameMapper(goja.UncapFieldNameMapper())
	if env.count == nil {
		env.count = map[string]int{}
	}
	line := func() int {
		for _, f := range vm.CaptureCallStack(0, nil) {
			if f.SrcName() == env.file {
				return f.Position().Line
			}
		}
		return 0
	}
	add := func(r Registration, fn goja.Callable) {
		r.File, r.Line, r.Index = env.file, line(), env.count[env.file]
		env.count[env.file]++
		env.add(r, fn)
	}
	throw := func(format string, args ...any) {
		panic(vm.NewTypeError(fmt.Sprintf(format, args...)))
	}

	for _, ev := range RecordEvents {
		ev := ev
		_ = vm.Set(ev, func(call goja.FunctionCall) goja.Value {
			// onRecordX("posts", fn), onRecordX(fn, "posts", "comments"), atau onRecordX(fn)
			// untuk semua collection.
			var cols []string
			fnv := call.Argument(0)
			if s, ok := call.Argument(0).Export().(string); ok {
				cols, fnv = []string{s}, call.Argument(1)
			} else {
				for _, a := range call.Arguments[1:] {
					s, ok := a.Export().(string)
					if !ok {
						throw("%s: nama collection harus string", ev)
					}
					cols = append(cols, s)
				}
			}
			if len(cols) == 0 {
				cols = []string{"*"}
			}
			fn, ok := goja.AssertFunction(fnv)
			if !ok {
				throw("%s: argumen handler harus fungsi", ev)
			}
			for _, col := range cols {
				if col = strings.TrimSpace(col); col == "" {
					throw("%s: nama collection tidak boleh kosong", ev)
				}
			}
			for _, col := range cols {
				add(Registration{Kind: KindRecord, Event: ev, Collection: strings.TrimSpace(col)}, fn)
			}
			return goja.Undefined()
		})
	}

	_ = vm.Set("routerAdd", func(call goja.FunctionCall) goja.Value {
		method := strings.ToUpper(call.Argument(0).String())
		path := call.Argument(1).String()
		switch method {
		case "GET", "POST", "PUT", "PATCH", "DELETE":
		default:
			throw("routerAdd: method %q tidak didukung (GET, POST, PUT, PATCH, DELETE)", method)
		}
		if !strings.HasPrefix(path, "/") {
			throw("routerAdd: path harus diawali \"/\", dapat %q", path)
		}
		fn, ok := goja.AssertFunction(call.Argument(2))
		if !ok {
			throw("routerAdd: argumen handler harus fungsi")
		}
		auth := RouteAuthPublic
		for _, m := range call.Arguments[3:] {
			if obj, ok := m.Export().(map[string]any); ok {
				switch obj["__kbMiddleware"] {
				case "auth":
					if auth == RouteAuthPublic {
						auth = RouteAuthUser
					}
				case "superuser":
					auth = RouteAuthSuperuser
				}
			}
		}
		add(Registration{Kind: KindRoute, Method: method, Path: path, Auth: auth}, fn)
		return goja.Undefined()
	})

	_ = vm.Set("cronAdd", func(call goja.FunctionCall) goja.Value {
		if goja.IsUndefined(call.Argument(0)) || strings.TrimSpace(call.Argument(0).String()) == "" {
			throw("cronAdd: nama job tidak boleh kosong")
		}
		if goja.IsUndefined(call.Argument(1)) || strings.TrimSpace(call.Argument(1).String()) == "" {
			throw("cronAdd: jadwal tidak boleh kosong")
		}
		fn, ok := goja.AssertFunction(call.Argument(2))
		if !ok {
			throw("cronAdd: argumen handler harus fungsi")
		}
		reg := Registration{Kind: KindCron, Name: strings.TrimSpace(call.Argument(0).String()), Schedule: strings.TrimSpace(call.Argument(1).String())}
		if _, err := ParseCron(reg.Schedule); err != nil {
			reg.ScheduleError = err.Error()
		}
		add(reg, fn)
		return goja.Undefined()
	})

	apis := vm.NewObject()
	_ = apis.Set("requireAuth", func() map[string]any { return map[string]any{"__kbMiddleware": "auth"} })
	_ = apis.Set("requireSuperuser", func() map[string]any { return map[string]any{"__kbMiddleware": "superuser"} })
	_ = vm.Set("$apis", apis)

	logFn := func(level string) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			if env.log != nil {
				env.log(level, env.file, call.Arguments)
			}
			return goja.Undefined()
		}
	}
	logger := vm.NewObject()
	for _, m := range []string{"debug", "info", "warn", "error"} {
		_ = logger.Set(m, logFn(m))
	}
	app := vm.NewObject()
	_ = app.Set("logger", func() *goja.Object { return logger })
	_ = app.Set("db", func() goja.Value {
		if env.db == nil {
			panic(vm.NewGoError(errors.New("$app.db() hanya bisa dipakai di dalam handler, bukan saat file dimuat")))
		}
		return env.db()
	})
	_ = vm.Set("$app", app)
	console := vm.NewObject()
	for _, m := range []string{"log", "info", "warn", "error", "debug"} {
		level := m
		if level == "log" {
			level = "info"
		}
		_ = console.Set(m, logFn(level))
	}
	_ = vm.Set("console", console)

	// Error dengan status HTTP: throw new BadRequestError("pesan", { field: "alasan" }).
	if _, err := vm.RunString(errorClasses); err != nil {
		panic(err)
	}
}

const errorClasses = `
class ApiError extends Error {
  constructor(status, message, data) { super(message); this.name = "ApiError"; this.status = status; this.data = data || {}; }
}
class BadRequestError extends ApiError { constructor(m, d) { super(400, m || "Permintaan tidak valid.", d); this.name = "BadRequestError"; } }
class UnauthorizedError extends ApiError { constructor(m, d) { super(401, m || "Perlu login.", d); this.name = "UnauthorizedError"; } }
class ForbiddenError extends ApiError { constructor(m, d) { super(403, m || "Tidak diizinkan.", d); this.name = "ForbiddenError"; } }
class NotFoundError extends ApiError { constructor(m, d) { super(404, m || "Tidak ditemukan.", d); this.name = "NotFoundError"; } }
`

func runError(rel string, err error, timeout time.Duration) *LoadError {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return &LoadError{Message: fmt.Sprintf("Kode tingkat atas berjalan lebih dari %s (loop tanpa akhir?).", timeout)}
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		le := &LoadError{Message: ex.Value().String()}
		for _, f := range ex.Stack() {
			if f.SrcName() == rel {
				pos := f.Position()
				le.Line, le.Column = pos.Line, pos.Column
				break
			}
		}
		return le
	}
	return &LoadError{Message: err.Error()}
}
