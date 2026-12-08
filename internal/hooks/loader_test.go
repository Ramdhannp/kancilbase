package hooks

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeHooks(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func fileByPath(t *testing.T, r *Registry, path string) FileStatus {
	t.Helper()
	for _, f := range r.Files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("file %s tidak ada di registry", path)
	return FileStatus{}
}

func TestLoadMissingDirIsEmpty(t *testing.T) {
	r, err := Load(Options{Dir: filepath.Join(t.TempDir(), "tidak-ada")})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Files) != 0 || len(r.Conflicts) != 0 {
		t.Fatalf("registry harus kosong: %+v", r)
	}
}

func TestLoadCollectsRegistrationsWithLines(t *testing.T) {
	dir := writeHooks(t, map[string]string{
		"posts.js": `// slug otomatis
onRecordBeforeCreate("posts", (e) => {
  e.next()
})

onRecordAfterUpdate("posts", (e) => e.next())
onRecordAfterCreate((e) => e.next())
`,
		"routes/health.js": `routerAdd("get", "/api/health-check", (c) => c.json(200, {}))
routerAdd("POST", "/api/contact", (c) => c.json(200, {}), $apis.requireAuth())
routerAdd("GET", "/api/stats/:collection", (c) => c.json(200, {}), $apis.requireAuth(), $apis.requireSuperuser())
`,
		"jobs.js":    `cronAdd("cleanup", "0 3 * * *", () => {})`,
		"README.md":  "bukan hook",
		".hidden.js": `throw new Error("tidak boleh dimuat")`,
		"types.d.ts": `declare const x: number`,
	})
	r, err := Load(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range r.Files {
		paths = append(paths, f.Path)
	}
	if got := strings.Join(paths, ","); got != "jobs.js,posts.js,routes/health.js" {
		t.Fatalf("urutan/isi file salah: %s", got)
	}

	posts := fileByPath(t, r, "posts.js")
	if posts.Status != "loaded" || len(posts.Registrations) != 3 {
		t.Fatalf("posts.js: %+v", posts)
	}
	want := []struct {
		event, col string
		line       int
	}{{"onRecordBeforeCreate", "posts", 2}, {"onRecordAfterUpdate", "posts", 6}, {"onRecordAfterCreate", "*", 7}}
	for i, w := range want {
		g := posts.Registrations[i]
		if g.Kind != KindRecord || g.Event != w.event || g.Collection != w.col || g.Line != w.line || g.Index != i {
			t.Errorf("registrasi %d = %+v, mau %+v", i, g, w)
		}
	}

	routes := fileByPath(t, r, "routes/health.js").Registrations
	if len(routes) != 3 || routes[0].Method != "GET" || routes[0].Auth != RouteAuthPublic || routes[1].Auth != RouteAuthUser || routes[2].Auth != RouteAuthSuperuser {
		t.Fatalf("routes: %+v", routes)
	}
	if routes[2].Line != 3 {
		t.Errorf("baris route ketiga = %d", routes[2].Line)
	}
	if jobs := r.CronJobs(); len(jobs) != 1 || jobs[0].Name != "cleanup" || jobs[0].Schedule != "0 3 * * *" {
		t.Fatalf("cron: %+v", jobs)
	}
	if r.Program("posts.js") == nil {
		t.Error("program posts.js harus tersimpan untuk runtime")
	}
}

func TestBrokenFileDoesNotStopOthers(t *testing.T) {
	dir := writeHooks(t, map[string]string{
		"a.js": `onRecordAfterCreate("posts", (e) => e.next())`,
		"b.js": `
onRecordBeforeCreate("orders", (e) => {
  const items = e.record.get("items" {
})`,
		"c.js": `
undefinedFunction()`,
		"d.js": `onRecordBeforeCreate("posts", "bukan fungsi")`,
		"e.js": `$app.db()`,
	})
	r, err := Load(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if f := fileByPath(t, r, "a.js"); f.Status != "loaded" {
		t.Fatalf("a.js harus tetap dimuat: %+v", f)
	}
	b := fileByPath(t, r, "b.js")
	if b.Status != "error" || b.Error == nil || !strings.HasPrefix(b.Error.Message, "SyntaxError") || b.Error.Line != 3 {
		t.Fatalf("b.js: %+v %+v", b, b.Error)
	}
	if len(b.Registrations) != 0 {
		t.Error("file gagal tidak boleh punya registrasi aktif")
	}
	c := fileByPath(t, r, "c.js")
	if c.Status != "error" || !strings.Contains(c.Error.Message, "undefinedFunction") || c.Error.Line != 2 {
		t.Fatalf("c.js: %+v", c.Error)
	}
	if d := fileByPath(t, r, "d.js"); d.Error == nil || !strings.Contains(d.Error.Message, "handler harus fungsi") {
		t.Fatalf("d.js: %+v", d.Error)
	}
	if e := fileByPath(t, r, "e.js"); e.Error == nil || !strings.Contains(e.Error.Message, "di dalam handler") {
		t.Fatalf("e.js: %+v", e.Error)
	}
	if got := r.LoadedFiles(); len(got) != 1 || got[0] != "a.js" {
		t.Fatalf("LoadedFiles = %v", got)
	}
	if r.Program("b.js") != nil {
		t.Error("program file gagal tidak boleh disimpan")
	}
}

func TestInfiniteLoopAtTopLevelTimesOut(t *testing.T) {
	dir := writeHooks(t, map[string]string{"loop.js": `while (true) {}`})
	start := time.Now()
	r, err := Load(Options{Dir: dir, LoadTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("loop tidak dihentikan")
	}
	if f := fileByPath(t, r, "loop.js"); f.Status != "error" || !strings.Contains(f.Error.Message, "loop") {
		t.Fatalf("loop.js: %+v", f.Error)
	}
}

func TestRecordHookChainOrder(t *testing.T) {
	dir := writeHooks(t, map[string]string{
		"b.js":      `onRecordBeforeCreate("posts", (e) => e.next()); onRecordBeforeCreate("posts", (e) => e.next())`,
		"a.js":      `onRecordBeforeCreate((e) => e.next())`,
		"z/c.js":    `onRecordBeforeCreate("comments", (e) => e.next())`,
		"broken.js": `onRecordBeforeCreate("posts", (e) => e.next()); throw new Error("x")`,
	})
	r, _ := Load(Options{Dir: dir})
	chain := r.RecordHooks("onRecordBeforeCreate", "posts")
	var got []string
	for _, h := range chain {
		got = append(got, h.File+"#"+string(rune('0'+h.Index)))
	}
	if strings.Join(got, ",") != "a.js#0,b.js#0,b.js#1" {
		t.Fatalf("rantai = %v (file gagal tidak boleh ikut)", got)
	}
}

func TestConflicts(t *testing.T) {
	dir := writeHooks(t, map[string]string{
		"routes/health.js": `routerAdd("GET", "/api/health-check", (c) => {}); routerAdd("GET", "/api/items/:id", (c) => {})`,
		"routes/legacy.js": `routerAdd("GET", "/api/health-check", (c) => {}); routerAdd("GET", "/api/items/{id}", (c) => {}); routerAdd("GET", "/api/collections/posts/records", (c) => {})`,
		"jobs.js":          `cronAdd("cleanup", "0 3 * * *", () => {})`,
		"jobs2.js":         `cronAdd("cleanup", "0 4 * * *", () => {})`,
	})
	r, _ := Load(Options{Dir: dir})
	kinds := map[string]int{}
	for _, c := range r.Conflicts {
		kinds[c.Kind]++
	}
	if kinds["duplicate_route"] != 2 || kinds["reserved_route"] != 1 || kinds["duplicate_cron"] != 1 {
		t.Fatalf("konflik = %+v", r.Conflicts)
	}
	routes := r.Routes()
	if len(routes) != 2 {
		t.Fatalf("route aktif = %+v", routes)
	}
	for _, rt := range routes {
		if rt.File != "routes/health.js" {
			t.Errorf("file yang dimuat lebih dulu harus menang: %+v", rt)
		}
	}
	if jobs := r.CronJobs(); len(jobs) != 1 || jobs[0].File != "jobs.js" {
		t.Fatalf("cron aktif = %+v", jobs)
	}
}

type posErr struct{ line, col int }

func (e posErr) Error() string        { return "Expected \")\" but found \"{\"" }
func (e posErr) Position() (int, int) { return e.line, e.col }

func TestTypeScriptTranspiler(t *testing.T) {
	dir := writeHooks(t, map[string]string{"orders.ts": `onRecordBeforeCreate("orders", (e: any) => e.next())`})
	strip := func(_, src string) (string, error) { return strings.ReplaceAll(src, ": any", ""), nil }
	r, _ := Load(Options{Dir: dir, Transpile: strip})
	if f := fileByPath(t, r, "orders.ts"); f.Status != "loaded" || f.Language != "ts" || len(f.Registrations) != 1 {
		t.Fatalf("dengan transpiler: %+v", f)
	}

	fail := func(_, _ string) (string, error) { return "", posErr{4, 33} }
	r, _ = Load(Options{Dir: dir, Transpile: fail})
	if f := fileByPath(t, r, "orders.ts"); f.Error == nil || f.Error.Line != 4 || f.Error.Column != 33 {
		t.Fatalf("error transpiler harus membawa posisi: %+v", f.Error)
	}
	var pe PositionedError
	if !errors.As(error(posErr{1, 1}), &pe) {
		t.Fatal("posErr harus memenuhi PositionedError")
	}
}

func TestFileTooLarge(t *testing.T) {
	dir := writeHooks(t, map[string]string{"big.js": strings.Repeat("// x\n", 100)})
	r, _ := Load(Options{Dir: dir, MaxFileBytes: 64})
	if f := fileByPath(t, r, "big.js"); f.Status != "error" || !strings.Contains(f.Error.Message, "terlalu besar") {
		t.Fatalf("big.js: %+v", f.Error)
	}
}

func TestRecordHookCollectionForms(t *testing.T) {
	dir := writeHooks(t, map[string]string{"a.js": `
onRecordAfterCreate("posts", (e) => {});
onRecordAfterCreate((e) => {}, "posts", "comments");
onRecordAfterCreate((e) => {});
`, "b.js": `onRecordAfterCreate((e) => {}, 42);`})
	r, _ := Load(Options{Dir: dir})
	var cols []string
	for _, reg := range fileByPath(t, r, "a.js").Registrations {
		cols = append(cols, reg.Collection)
	}
	if strings.Join(cols, ",") != "posts,posts,comments,*" {
		t.Fatalf("collections: %v", cols)
	}
	if n := len(r.RecordHooks("onRecordAfterCreate", "comments")); n != 2 {
		t.Fatalf("comments chain: %d", n)
	}
	if f := fileByPath(t, r, "b.js"); f.Status != "error" || !strings.Contains(f.Error.Message, "harus string") {
		t.Fatalf("b.js: %+v", f.Error)
	}
}

// Nama job JS berawalan "plugin:" dicadangkan untuk job plugin: diabaikan dan dilaporkan.
func TestReservedPluginCronNames(t *testing.T) {
	dir := writeHooks(t, map[string]string{
		"jobs.js": `cronAdd("plugin:midtrans/cek", "* * * * *", () => {}); cronAdd("pluginku", "* * * * *", () => {}); cronAdd("plugin:", "* * * * *", () => {})`,
	})
	r, _ := Load(Options{Dir: dir})
	var reserved []string
	for _, c := range r.Conflicts {
		if c.Kind == "reserved_cron" {
			reserved = append(reserved, c.Key)
			if len(c.Files) != 1 || c.Files[0] != "jobs.js" || !strings.Contains(c.Message, "dicadangkan") {
				t.Errorf("konflik: %+v", c)
			}
		}
	}
	if strings.Join(reserved, ",") != "plugin:midtrans/cek,plugin:" {
		t.Errorf("reserved_cron = %v", reserved)
	}
	jobs := r.CronJobs()
	if len(jobs) != 1 || jobs[0].Name != "pluginku" {
		t.Errorf("hanya job biasa yang aktif: %+v", jobs)
	}
	if PluginJobPrefix != "plugin:" {
		t.Errorf("PluginJobPrefix = %q", PluginJobPrefix)
	}
}
