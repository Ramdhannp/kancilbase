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
