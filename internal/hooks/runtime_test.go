package hooks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

func runtimeFor(t *testing.T, src string) *Runtime {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "h.js"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return &Runtime{Store: store, Timeout: 100 * time.Millisecond}
}

func event(rec map[string]any) *records.HookEvent {
	return &records.HookEvent{Collection: &schema.Collection{Name: "posts"}, Action: records.HookCreate, Record: rec}
}

func hookErr(t *testing.T, err error) *records.HookError {
	t.Helper()
	var he *records.HookError
	if !errors.As(err, &he) {
		t.Fatalf("want HookError, got %v", err)
	}
	return he
}

func TestRuntimeChainAndRecord(t *testing.T) {
	rt := runtimeFor(t, `
onRecordBeforeCreate((e) => { e.record.set("slug", e.record.get("title").toLowerCase()); e.next(); e.record.set("after", true); }, "posts");
onRecordBeforeCreate((e) => { e.record.set("second", e.record.get("slug") + "!"); e.next(); });
onRecordBeforeCreate((e) => { e.next(); }, "other");
`)
	if !rt.HasHooks("onRecordBeforeCreate", "posts") || rt.HasHooks("onRecordAfterCreate", "posts") {
		t.Fatal("HasHooks")
	}
	rec := map[string]any{"title": "Halo"}
	if err := rt.RunBefore(context.Background(), event(rec)); err != nil {
		t.Fatal(err)
	}
	if rec["slug"] != "halo" || rec["second"] != "halo!" || rec["after"] != true {
		t.Fatalf("record: %v", rec)
	}
}

func TestRuntimeErrors(t *testing.T) {
	cases := map[string]struct {
		src, want string
		status    int
	}{
		"twice":   {`onRecordBeforeCreate((e) => { e.next(); e.next(); });`, "lebih dari sekali", 500},
		"timeout": {`onRecordBeforeCreate((e) => { for(;;){} });`, "batas waktu", 500},
		"api":     {`onRecordBeforeCreate((e) => { throw new NotFoundError("tidak ada"); });`, "tidak ada", 404},
		// Error dari hook berikutnya bisa ditangkap hook sebelumnya.
		"caught": {`onRecordBeforeCreate((e) => { try { e.next(); } catch (err) { throw new BadRequestError("ditangkap: " + err.message); } });
onRecordBeforeCreate((e) => { throw new Error("asli"); });`, "ditangkap: asli", 400},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			he := hookErr(t, runtimeFor(t, c.src).RunBefore(context.Background(), event(map[string]any{})))
			if he.Status != c.status || !strings.Contains(he.Message, c.want) || he.File != "h.js" {
				t.Fatalf("%+v", he)
			}
		})
	}
}

func TestRuntimeExecutionLog(t *testing.T) {
	rt := runtimeFor(t, `
onRecordBeforeCreate((e) => {
  console.log("luar sebelum", "Authorization: Bearer abcdefghijklmnop");
  try { e.next(); } finally { console.log("luar sesudah"); }
});
onRecordBeforeCreate((e) => {
  console.log("dalam token=rahasia123");
  if (e.record.get("mode") === "lambat") { for (;;) {} }
  if (e.record.get("mode") === "gagal") { throw new Error("rusak password=hunter2"); }
  e.next();
});
`)
	ctx := WithMeta(context.Background(), RequestMeta{RequestID: "req-1", Actor: "users:u1"})
	if err := rt.RunBefore(ctx, event(map[string]any{"id": "r1"})); err != nil {
		t.Fatal(err)
	}
	log := rt.Store.Executions()
	items := log.List("", "", 0)
	if len(items) != 2 {
		t.Fatalf("items: %+v", items)
	}
	inner, outer := items[1], items[0] // dalam selesai lebih dulu → dicatat lebih dulu
	if inner.Line != 6 || outer.Line != 2 || inner.Status != ExecOK || outer.Target != "onRecordBeforeCreate posts" {
		t.Fatalf("baris/status: %+v %+v", inner, outer)
	}
	if strings.Join(inner.Output, "|") != "dalam token="+Mask {
		t.Fatalf("output dalam: %v", inner.Output)
	}
	if strings.Join(outer.Output, "|") != "luar sebelum Authorization: Bearer "+Mask+"|luar sesudah" {
		t.Fatalf("output luar (tanpa keluaran hook dalam, tersamar): %v", outer.Output)
	}
	if outer.RequestID != "req-1" || outer.Actor != "users:u1" || outer.RecordID != "r1" {
		t.Fatalf("meta: %+v", outer)
	}

	_ = rt.RunBefore(ctx, event(map[string]any{"mode": "gagal"}))
	failed := log.List(ExecError, "", 1)[0]
	if !failed.RolledBack || !strings.Contains(failed.Message, "password="+Mask) || !strings.Contains(failed.Stack, "h.js:9") || strings.Contains(failed.Stack, "hunter2") {
		t.Fatalf("error: %+v", failed)
	}

	start := time.Now()
	he := hookErr(t, rt.RunBefore(ctx, event(map[string]any{"mode": "lambat"})))
	if time.Since(start) > 2*time.Second || he.Status != 500 || !strings.Contains(he.Message, "batas waktu") {
		t.Fatalf("timeout: %+v", he)
	}
	to := log.List(ExecTimeout, "", 1)
	if len(to) != 1 || !to[0].RolledBack || to[0].DurationMs < 90 {
		t.Fatalf("timeout log: %+v", to)
	}

	// Hook yang lupa e.next() tercatat sebagai error.
	rt2 := runtimeFor(t, `onRecordBeforeCreate((e) => {});`)
	_ = rt2.RunBefore(ctx, event(map[string]any{}))
	if l := rt2.Store.Executions().List(ExecError, "", 1); len(l) != 1 || !strings.Contains(l[0].Message, "tidak memanggil e.next()") {
		t.Fatalf("no next: %+v", l)
	}
}

func TestRedactText(t *testing.T) {
	in := "Bearer abc.def.ghi-123 eyJhbGciOi.eyJzdWIiOi.c2lnbmF0dXJl api_key: k-123 secret=s, biasa"
	want := "Bearer " + Mask + " " + Mask + " api_key: " + Mask + " secret=" + Mask + ", biasa"
	if got := RedactText(in); got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
}
