package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

func ev(action records.HookAction, collection string) *records.HookEvent {
	return &records.HookEvent{Collection: &schema.Collection{Name: collection}, Action: action, Record: map[string]any{}}
}

// trace mencatat urutan handler yang berjalan.
type trace struct {
	mu  sync.Mutex
	log []string
}

func (t *trace) h(label string, err error) Handler {
	return func(ctx context.Context, e *records.HookEvent) error {
		t.mu.Lock()
		t.log = append(t.log, label)
		t.mu.Unlock()
		return err
	}
}

func TestRegisterValidatesEverythingOrNothing(t *testing.T) {
	r := NewRegistry()
	ok := Hook{Event: "onRecordBeforeCreate", Collection: "posts", Run: func(context.Context, *records.HookEvent) error { return nil }}
	cases := []struct {
		name  string
		plug  string
		hooks []Hook
		want  string
	}{
		{"nama kosong", "", []Hook{ok}, "nama plugin"},
		{"nama huruf besar", "Midtrans", []Hook{ok}, "nama plugin"},
		{"nama diawali angka", "1abc", []Hook{ok}, "nama plugin"},
		{"nama hubung di ujung", "midtrans-", []Hook{ok}, "nama plugin"},
		{"nama terlalu panjang", strings.Repeat("a", 41), []Hook{ok}, "nama plugin"},
		{"event tidak dikenal", "midtrans", []Hook{ok, {Event: "onRecordBeforeFoo", Collection: "x", Run: ok.Run}}, "event"},
		{"event JS saja", "midtrans", []Hook{{Event: "onRecordBeforeCreate ", Collection: "x", Run: ok.Run}}, "event"},
		{"collection kosong", "midtrans", []Hook{ok, {Event: "onRecordAfterCreate", Run: ok.Run}}, "collection wajib"},
		{"handler kosong", "midtrans", []Hook{{Event: "onRecordAfterCreate", Collection: "x"}}, "handler kosong"},
	}
	for _, c := range cases {
		err := r.Register(c.plug, c.hooks...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, harus memuat %q", c.name, err, c.want)
		}
	}
	// Satu hook tidak valid membatalkan seluruh pendaftaran, termasuk plugin-nya.
	if names := r.Names(); len(names) != 0 || len(r.List()) != 0 {
		t.Errorf("tidak boleh ada yang terdaftar: %v %v", names, r.List())
	}
	if err := r.Register("midtrans"); err != nil {
		t.Errorf("plugin tanpa hook sah: %v", err)
	}
	if err := r.Register("otp-whatsapp", ok); err != nil {
		t.Error(err)
	}
}

func TestPluginsAreDisabledUntilEnabled(t *testing.T) {
	r := NewRegistry()
	tr := &trace{}
	_ = r.Register("midtrans", Hook{Event: "onRecordBeforeCreate", Collection: "orders", Run: tr.h("a", nil)})
	if r.Enabled("midtrans") || r.HasHooks("onRecordBeforeCreate", "orders") {
		t.Fatal("plugin baru harus nonaktif")
	}
	if err := r.RunBefore(context.Background(), ev(records.HookCreate, "orders")); err != nil || len(tr.log) != 0 {
		t.Fatalf("hook plugin nonaktif tidak boleh jalan: %v %v", err, tr.log)
	}
	if !r.SetEnabled("midtrans", true) || !r.Enabled("midtrans") || !r.HasHooks("onRecordBeforeCreate", "orders") {
		t.Fatal("plugin harus aktif")
	}
	_ = r.RunBefore(context.Background(), ev(records.HookCreate, "orders"))
	if !reflect.DeepEqual(tr.log, []string{"a"}) {
		t.Fatalf("log = %v", tr.log)
	}
	r.SetEnabled("midtrans", false)
	_ = r.RunBefore(context.Background(), ev(records.HookCreate, "orders"))
	if len(tr.log) != 1 {
		t.Fatalf("setelah nonaktif tidak boleh jalan lagi: %v", tr.log)
	}
	if r.SetEnabled("tidak-ada", true) || r.Enabled("tidak-ada") {
		t.Error("plugin tak dikenal")
	}
	// Mendaftarkan hook tambahan tidak mengubah status aktif.
	r.SetEnabled("midtrans", true)
	_ = r.Register("midtrans", Hook{Event: "onRecordAfterCreate", Collection: "orders", Run: tr.h("b", nil)})
	if !r.Enabled("midtrans") {
		t.Error("Register ulang tidak boleh menonaktifkan plugin")
	}
	_ = r.Register("baru")
	if r.Enabled("baru") {
		t.Error("plugin baru nonaktif")
	}
}

func TestChainSelectionAndOrder(t *testing.T) {
	r := NewRegistry()
	tr := &trace{}
	create := "onRecordBeforeCreate"
	_ = r.Register("b-plugin",
		Hook{Event: create, Collection: "orders", Run: tr.h("b1", nil)},
		Hook{Event: create, Collection: AllCollections, Order: -5, Run: tr.h("b-star-first", nil)},
	)
	_ = r.Register("a-plugin",
		Hook{Event: create, Collection: "orders", Run: tr.h("a1", nil)},
		Hook{Event: create, Collection: "orders", Order: 10, Run: tr.h("a-late", nil)},
		Hook{Event: create, Collection: "posts", Run: tr.h("a-posts", nil)},
		Hook{Event: "onRecordBeforeUpdate", Collection: "orders", Run: tr.h("a-update", nil)},
		Hook{Event: "onRecordAfterCreate", Collection: "orders", Run: tr.h("a-after", nil)},
	)
	r.SetEnabled("a-plugin", true)
	r.SetEnabled("b-plugin", true)
	if err := r.RunBefore(context.Background(), ev(records.HookCreate, "orders")); err != nil {
		t.Fatal(err)
	}
	// Order dulu, lalu urutan pendaftaran (bukan nama plugin); event/collection lain tidak ikut.
	want := []string{"b-star-first", "b1", "a1", "a-late"}
	if !reflect.DeepEqual(tr.log, want) {
		t.Errorf("urutan = %v, harus %v", tr.log, want)
	}
	if r.HasHooks("onRecordBeforeDelete", "orders") || r.HasHooks(create, "tags") == false {
		t.Error("HasHooks: '*' berlaku untuk semua collection, event lain tidak")
	}

	got := r.List()
	if len(got) != 7 || got[0].Event != "onRecordBeforeCreate" || got[len(got)-1].Event != "onRecordBeforeUpdate" || got[5].Event != "onRecordAfterCreate" {
		t.Errorf("List terurut per event: %+v", got)
	}
	if got[0].Plugin != "b-plugin" || got[0].Order != -5 || !got[0].Enabled {
		t.Errorf("List[0] = %+v", got[0])
	}
	if names := r.Names(); !reflect.DeepEqual(names, []string{"a-plugin", "b-plugin"}) {
		t.Errorf("Names = %v", names)
	}
}

func TestBeforeStopsAtFirstErrorAndKeepsStatus(t *testing.T) {
	r := NewRegistry()
	tr := &trace{}
	denied := &records.HookError{Status: 402, Message: "Saldo kurang.", Data: map[string]any{"code": "payment_required"}}
	_ = r.Register("midtrans",
		Hook{Event: "onRecordBeforeCreate", Collection: "orders", Run: tr.h("1", nil)},
		Hook{Event: "onRecordBeforeCreate", Collection: "orders", Run: tr.h("2", fmt.Errorf("dibungkus: %w", denied))},
		Hook{Event: "onRecordBeforeCreate", Collection: "orders", Run: tr.h("3", nil)},
	)
	r.SetEnabled("midtrans", true)
	err := r.RunBefore(context.Background(), ev(records.HookCreate, "orders"))
	var he *records.HookError
	if !errors.As(err, &he) || he.Status != 402 || he.Message != "Saldo kurang." || he.Data["code"] != "payment_required" {
		t.Fatalf("status dan pesan harus diteruskan: %v", err)
	}
	if he.File != "plugin:midtrans" {
		t.Errorf("File = %q, harus menunjuk plugin", he.File)
	}
	if !reflect.DeepEqual(tr.log, []string{"1", "2"}) {
		t.Errorf("rantai harus berhenti di error pertama: %v", tr.log)
	}
}

func TestBeforeUnexpectedErrorAndPanicBecome500WithoutLeak(t *testing.T) {
	var buf bytes.Buffer
	r := NewRegistry()
	r.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	_ = r.Register("xendit",
		Hook{Event: "onRecordBeforeCreate", Collection: "a", Run: func(context.Context, *records.HookEvent) error {
			return errors.New("dial tcp 10.0.0.5: api_key=SECRET-123")
		}},
		Hook{Event: "onRecordBeforeCreate", Collection: "b", Run: func(context.Context, *records.HookEvent) error {
			var m map[string]int
			m["x"] = 1
			return nil
		}},
	)
	r.SetEnabled("xendit", true)
	for _, c := range []string{"a", "b"} {
		err := r.RunBefore(context.Background(), ev(records.HookCreate, c))
		var he *records.HookError
		if !errors.As(err, &he) || he.Status != 500 {
			t.Fatalf("%s: harus HookError 500: %v", c, err)
		}
		if strings.Contains(he.Message, "SECRET") || strings.Contains(he.Message, "10.0.0.5") || !strings.Contains(he.Message, "xendit") {
			t.Errorf("%s: pesan untuk klien bocor/salah: %q", c, he.Message)
		}
		if he.Cause == "" || strings.Contains(he.Cause, "SECRET-123") {
			t.Errorf("%s: Cause harus ada tapi tanpa kunci: %q", c, he.Cause)
		}
	}
	if !strings.Contains(buf.String(), "xendit") || strings.Contains(buf.String(), "SECRET-123") {
		t.Errorf("kegagalan dicatat tanpa kunci: %s", buf.String())
	}
}

func TestBeforeCanChangeRecordAndSeesAction(t *testing.T) {
	r := NewRegistry()
	_ = r.Register("midtrans",
		Hook{Event: "onRecordBeforeUpdate", Collection: "orders", Order: 1, Run: func(_ context.Context, e *records.HookEvent) error {
			e.Record["status"] = "paid"
			return nil
		}},
		Hook{Event: "onRecordBeforeUpdate", Collection: "orders", Order: 2, Run: func(_ context.Context, e *records.HookEvent) error {
			if e.Record["status"] != "paid" || e.Action != records.HookUpdate {
				return errors.New("hook kedua harus melihat perubahan hook pertama")
			}
			return nil
		}},
	)
	r.SetEnabled("midtrans", true)
	e := ev(records.HookUpdate, "orders")
	if err := r.RunBefore(context.Background(), e); err != nil || e.Record["status"] != "paid" {
		t.Fatalf("%v %v", err, e.Record)
	}
}

func TestAfterRunsAllAndNeverFails(t *testing.T) {
	var buf bytes.Buffer
	r := NewRegistry()
	r.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	tr := &trace{}
	_ = r.Register("slack-notify",
		Hook{Event: "onRecordAfterDelete", Collection: "orders", Run: tr.h("1", errors.New("webhook 500 token=TOK-999"))},
		Hook{Event: "onRecordAfterDelete", Collection: "orders", Run: func(context.Context, *records.HookEvent) error { panic("boom") }},
		Hook{Event: "onRecordAfterDelete", Collection: "orders", Run: tr.h("3", nil)},
	)
	r.SetEnabled("slack-notify", true)
	r.RunAfter(context.Background(), ev(records.HookDelete, "orders"))
	if !reflect.DeepEqual(tr.log, []string{"1", "3"}) {
		t.Errorf("hook after harus lanjut walau satu gagal atau panik: %v", tr.log)
	}
	if !strings.Contains(buf.String(), "webhook 500") || !strings.Contains(buf.String(), "boom") {
		t.Errorf("kegagalan harus tercatat: %s", buf.String())
	}
	if strings.Contains(buf.String(), "TOK-999") {
		t.Errorf("token di log harus disamarkan: %s", buf.String())
	}
	// Event before tidak memicu hook after dan sebaliknya.
	tr.log = nil
	_ = r.RunBefore(context.Background(), ev(records.HookDelete, "orders"))
	if len(tr.log) != 0 {
		t.Errorf("RunBefore tidak boleh menjalankan hook after: %v", tr.log)
	}
}

func TestUnregisterRemovesPluginAndHooks(t *testing.T) {
	r := NewRegistry()
	tr := &trace{}
	_ = r.Register("a", Hook{Event: "onRecordBeforeCreate", Collection: "x", Run: tr.h("a", nil)})
	_ = r.Register("b", Hook{Event: "onRecordBeforeCreate", Collection: "x", Run: tr.h("b", nil)})
	r.SetEnabled("a", true)
	r.SetEnabled("b", true)
	r.Unregister("a")
	r.Unregister("tidak-ada")
	_ = r.RunBefore(context.Background(), ev(records.HookCreate, "x"))
	if !reflect.DeepEqual(tr.log, []string{"b"}) || !reflect.DeepEqual(r.Names(), []string{"b"}) || len(r.List()) != 1 {
		t.Errorf("log=%v names=%v list=%v", tr.log, r.Names(), r.List())
	}
	// Daftar ulang setelah dicopot: plugin kembali nonaktif.
	_ = r.Register("a", Hook{Event: "onRecordBeforeCreate", Collection: "x", Run: tr.h("a2", nil)})
	if r.Enabled("a") {
		t.Error("plugin yang didaftarkan ulang harus nonaktif")
	}
}

func TestNilRegistryIsInert(t *testing.T) {
	var r *Registry
	if r.HasHooks("onRecordBeforeCreate", "x") {
		t.Error("nil registry tidak punya hook")
	}
	if err := r.RunBefore(context.Background(), ev(records.HookCreate, "x")); err != nil {
		t.Error(err)
	}
	r.RunAfter(context.Background(), ev(records.HookCreate, "x"))
	var zero Registry
	if err := zero.Register("a", Hook{Event: "onRecordBeforeCreate", Collection: "x", Run: func(context.Context, *records.HookEvent) error { return nil }}); err != nil {
		t.Errorf("zero value harus bisa dipakai: %v", err)
	}
}

func TestRegistryConcurrentUse(t *testing.T) {
	r := NewRegistry()
	_ = r.Register("a", Hook{Event: "onRecordBeforeCreate", Collection: "x", Run: func(context.Context, *records.HookEvent) error { return nil }})
	r.SetEnabled("a", true)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				switch i % 4 {
				case 0:
					_ = r.RunBefore(context.Background(), ev(records.HookCreate, "x"))
				case 1:
					r.SetEnabled("a", j%2 == 0)
				case 2:
					_ = r.List()
				default:
					_ = r.Register(fmt.Sprintf("p%d", i), Hook{Event: "onRecordAfterCreate", Collection: "x", Run: func(context.Context, *records.HookEvent) error { return nil }})
				}
			}
		}(i)
	}
	wg.Wait()
}

// fakeRunner HookRunner tiruan untuk menguji Chain.
type fakeRunner struct {
	name   string
	has    bool
	err    error
	called *[]string
}

func (f fakeRunner) HasHooks(string, string) bool { return f.has }
func (f fakeRunner) RunBefore(context.Context, *records.HookEvent) error {
	*f.called = append(*f.called, f.name+":before")
	return f.err
}
func (f fakeRunner) RunAfter(context.Context, *records.HookEvent) {
	*f.called = append(*f.called, f.name+":after")
}

func TestChain(t *testing.T) {
	var called []string
	a := fakeRunner{name: "a", has: true, called: &called}
	b := fakeRunner{name: "b", has: true, called: &called}
	idle := fakeRunner{name: "idle", has: false, called: &called}

	if Chain() == nil || Chain(nil, nil).HasHooks("e", "c") {
		t.Error("chain kosong tidak punya hook")
	}
	if got := Chain(nil, a); got != records.HookRunner(a) {
		t.Errorf("satu runner dikembalikan apa adanya: %T", got)
	}
	c := Chain(a, idle, nil, b)
	if !c.HasHooks("e", "x") || Chain(idle, idle).HasHooks("e", "x") {
		t.Error("HasHooks = salah satu punya")
	}
	if err := c.RunBefore(context.Background(), ev(records.HookCreate, "x")); err != nil {
		t.Fatal(err)
	}
	c.RunAfter(context.Background(), ev(records.HookCreate, "x"))
	if want := []string{"a:before", "b:before", "a:after", "b:after"}; !reflect.DeepEqual(called, want) {
		t.Errorf("urutan = %v, harus %v (runner tanpa hook dilewati)", called, want)
	}

	called = nil
	boom := errors.New("ditolak")
	c = Chain(fakeRunner{name: "a", has: true, err: boom, called: &called}, b)
	if err := c.RunBefore(context.Background(), ev(records.HookCreate, "x")); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	if !reflect.DeepEqual(called, []string{"a:before"}) {
		t.Errorf("error before harus menghentikan runner berikutnya: %v", called)
	}
}

func TestHandlerTimeout(t *testing.T) {
	var buf bytes.Buffer
	r := NewRegistry()
	r.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	r.Timeout = 30 * time.Millisecond
	waitCtx := func(ctx context.Context, _ *records.HookEvent) error {
		<-ctx.Done()
		return ctx.Err()
	}
	ignoreCtx := func(context.Context, *records.HookEvent) error {
		time.Sleep(80 * time.Millisecond)
		return nil
	}
	_ = r.Register("midtrans",
		Hook{Event: "onRecordBeforeCreate", Collection: "a", Run: waitCtx},
		Hook{Event: "onRecordBeforeCreate", Collection: "b", Run: ignoreCtx},
		Hook{Event: "onRecordAfterCreate", Collection: "a", Run: waitCtx},
	)
	r.SetEnabled("midtrans", true)

	for _, c := range []string{"a", "b"} {
		start := time.Now()
		err := r.RunBefore(context.Background(), ev(records.HookCreate, c))
		var he *records.HookError
		if !errors.As(err, &he) || he.Status != 500 {
			t.Fatalf("%s: before yang melewati batas waktu harus 500: %v", c, err)
		}
		if time.Since(start) > 2*time.Second {
			t.Errorf("%s: terlalu lama: %v", c, time.Since(start))
		}
		if c == "b" && !strings.Contains(he.Cause, "batas waktu") {
			t.Errorf("handler yang mengabaikan ctx tetap gagal: %q", he.Cause)
		}
	}
	// after*: tidak menggantung request; hanya dicatat.
	start := time.Now()
	r.RunAfter(context.Background(), ev(records.HookCreate, "a"))
	if time.Since(start) > 2*time.Second || !strings.Contains(buf.String(), "deadline") {
		t.Errorf("after harus berhenti di batas waktu dan dicatat: %v %s", time.Since(start), buf.String())
	}

	// Tanpa batas (negatif): ctx tidak punya deadline. Default (0): deadline 5 detik.
	var hasDeadline bool
	probe := func(ctx context.Context, _ *records.HookEvent) error {
		_, hasDeadline = ctx.Deadline()
		return nil
	}
	p := NewRegistry()
	_ = p.Register("probe", Hook{Event: "onRecordBeforeCreate", Collection: "x", Run: probe})
	p.SetEnabled("probe", true)
	_ = p.RunBefore(context.Background(), ev(records.HookCreate, "x"))
	if !hasDeadline {
		t.Error("default harus punya deadline")
	}
	p.Timeout = -1
	_ = p.RunBefore(context.Background(), ev(records.HookCreate, "x"))
	if hasDeadline {
		t.Error("Timeout negatif = tanpa deadline")
	}
	if DefaultTimeout != 5*time.Second {
		t.Errorf("DefaultTimeout = %v", DefaultTimeout)
	}
}
