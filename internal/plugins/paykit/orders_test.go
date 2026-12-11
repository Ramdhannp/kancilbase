package paykit_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/paykit"
)

type fakeRecords struct {
	rec     map[string]map[string]any // id → record
	viewErr error
	setErr  error
	sets    []map[string]any
	viewed  []string
}

func (f *fakeRecords) View(_ context.Context, coll, id string, fields []string) (map[string]any, error) {
	f.viewed = append(f.viewed, coll+"/"+id)
	if f.viewErr != nil {
		return nil, f.viewErr
	}
	r, ok := f.rec[id]
	if !ok {
		return nil, plugins.ErrRecordNotFound
	}
	out := map[string]any{}
	for _, k := range fields {
		out[k] = r[k]
	}
	return out, nil
}

func (f *fakeRecords) SetFields(_ context.Context, _, id string, v map[string]any) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.sets = append(f.sets, map[string]any{"id": id, "v": v})
	return nil
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func amt(n int64) *int64 { return &n }

func code(t *testing.T, err error) (int, string) {
	t.Helper()
	var pe *plugins.Error
	if !errors.As(err, &pe) {
		t.Fatalf("bukan *plugins.Error: %v", err)
	}
	c, _ := pe.Data["code"].(string)
	return pe.Status, c
}

func TestOrdersAmount(t *testing.T) {
	ctx := context.Background()
	coll := paykit.Orders{Source: "collection", Collection: "orders", AmountField: "total", StatusField: "status"}
	recs := &fakeRecords{rec: map[string]map[string]any{
		"o1": {"total": float64(25000), "status": "unpaid"},
		"o2": {"total": float64(25000), "status": "paid"},
		"o3": {"total": 12.5},
		"o4": {"total": float64(0)},
		"o5": {"total": "25000"},
	}}
	req := &plugins.Request{Env: "production", Records: recs}

	// Nominal dari klien diabaikan: yang ditagih nominal record.
	if n, err := coll.Amount(ctx, req, &paykit.Checkout{OrderID: "o1", Amount: amt(1)}, 1e9, quiet); err != nil || n != 25000 {
		t.Fatalf("collection: %d %v", n, err)
	}
	if n, err := coll.Amount(ctx, req, &paykit.Checkout{OrderID: "o1"}, 1e9, quiet); err != nil || n != 25000 {
		t.Fatalf("tanpa amount klien: %d %v", n, err)
	}
	for id, want := range map[string]struct {
		st   int
		code string
	}{
		"o2":    {409, "order_already_paid"},
		"o3":    {422, "order_amount_invalid"},
		"o4":    {422, "order_amount_invalid"},
		"o5":    {422, "order_amount_invalid"},
		"tidak": {404, "order_not_found"},
	} {
		_, err := coll.Amount(ctx, req, &paykit.Checkout{OrderID: id}, 1e9, quiet)
		if st, c := code(t, err); st != want.st || c != want.code {
			t.Errorf("%s: %d %s", id, st, c)
		}
	}
	// Di atas batas penyedia.
	if _, err := coll.Amount(ctx, req, &paykit.Checkout{OrderID: "o1"}, 100, quiet); err == nil {
		t.Error("nominal di atas batas penyedia harus ditolak")
	}
	// Collection/field salah → 503 payment_not_configured.
	recs.viewErr = plugins.ErrBadCollection
	_, err := coll.Amount(ctx, req, &paykit.Checkout{OrderID: "o1"}, 1e9, quiet)
	if st, c := code(t, err); st != 503 || c != "payment_not_configured" {
		t.Errorf("bad collection: %d %s", st, c)
	}
	recs.viewErr = nil

	// Mode client: ditolak di luar dev, diterima di dev (hanya bila klien mengirim amount).
	client := paykit.Orders{Source: "client"}
	_, err = client.Amount(ctx, &plugins.Request{Env: "production"}, &paykit.Checkout{OrderID: "x", Amount: amt(5000)}, 1e9, quiet)
	if st, c := code(t, err); st != 503 || c != "payment_not_configured" {
		t.Errorf("client di production: %d %s", st, c)
	}
	_, err = client.Amount(ctx, &plugins.Request{}, &paykit.Checkout{OrderID: "x", Amount: amt(5000)}, 1e9, quiet)
	if st, _ := code(t, err); st != 503 {
		t.Errorf("Env kosong harus diperlakukan production: %d", st)
	}
	if n, err := client.Amount(ctx, &plugins.Request{Env: "dev"}, &paykit.Checkout{OrderID: "x", Amount: amt(5000)}, 1e9, quiet); err != nil || n != 5000 {
		t.Errorf("client di dev: %d %v", n, err)
	}
	if _, err := client.Amount(ctx, &plugins.Request{Env: "dev"}, &paykit.Checkout{OrderID: "x"}, 1e9, quiet); err == nil {
		t.Error("mode client tanpa amount harus ditolak")
	}

	// Tidak dikonfigurasi / tidak lengkap / tidak dikenal → 503 dengan alasan.
	for name, o := range map[string]paykit.Orders{
		"kosong":      {},
		"asing":       {Source: "random"},
		"tanpa field": {Source: "collection", Collection: "orders"},
		"tanpa coll":  {Source: "collection", AmountField: "total"},
	} {
		_, err := o.Amount(ctx, &plugins.Request{Env: "dev", Records: recs}, &paykit.Checkout{OrderID: "o1", Amount: amt(1)}, 1e9, quiet)
		if st, c := code(t, err); st != 503 || c != "payment_not_configured" {
			t.Errorf("%s: %d %s", name, st, c)
		}
	}
	// Tanpa RecordAccess di server.
	_, err = coll.Amount(ctx, &plugins.Request{Env: "dev"}, &paykit.Checkout{OrderID: "o1"}, 1e9, quiet)
	if st, _ := code(t, err); st != 503 {
		t.Errorf("tanpa Records: %d", st)
	}
}

func TestOrdersSync(t *testing.T) {
	ctx := context.Background()
	o := paykit.Orders{Source: "collection", Collection: "orders", AmountField: "total", StatusField: "status"}
	recs := &fakeRecords{}
	for _, st := range []string{"pending", "bogus"} {
		if err := o.Sync(ctx, recs, quiet, "o1", st); err != nil {
			t.Fatal(err)
		}
	}
	if len(recs.sets) != 0 {
		t.Fatalf("pending/tak dikenal tidak boleh menulis: %v", recs.sets)
	}
	if err := o.Sync(ctx, recs, quiet, "o1", "paid"); err != nil || len(recs.sets) != 1 {
		t.Fatalf("paid: %v %v", err, recs.sets)
	}
	if v := recs.sets[0]["v"].(map[string]any); v["status"] != "paid" {
		t.Fatalf("nilai = %v", v)
	}
	// Tanpa field status atau mode client: tidak menulis.
	if err := (paykit.Orders{Source: "collection", Collection: "orders", AmountField: "total"}).Sync(ctx, recs, quiet, "o1", "paid"); err != nil || len(recs.sets) != 1 {
		t.Fatal("tanpa order_status_field tidak boleh menulis")
	}
	if err := (paykit.Orders{Source: "client", StatusField: "status", Collection: "orders"}).Sync(ctx, recs, quiet, "o1", "paid"); err != nil || len(recs.sets) != 1 {
		t.Fatal("mode client tidak boleh menulis")
	}
	if err := o.Sync(ctx, nil, quiet, "o1", "paid"); err != nil {
		t.Fatal("tanpa RecordAccess tidak boleh error")
	}
	// Pesanan hilang / konfigurasi salah / nilai ditolak: hanya log; galat lain naik.
	for _, e := range []error{plugins.ErrRecordNotFound, plugins.ErrBadCollection, plugins.ErrInvalidValue} {
		recs.setErr = e
		if err := o.Sync(ctx, recs, quiet, "o1", "paid"); err != nil {
			t.Fatalf("%v harus ditelan: %v", e, err)
		}
	}
	recs.setErr = errors.New("db mati")
	if err := o.Sync(ctx, recs, quiet, "o1", "paid"); err == nil {
		t.Fatal("galat tak terduga harus naik supaya callback diulang")
	}
}

func TestSettingSpecsValidate(t *testing.T) {
	specs := map[string]plugins.SettingSpec{}
	for _, s := range paykit.SettingSpecs() {
		specs[s.Key] = s
	}
	if len(specs) != 4 {
		t.Fatalf("specs = %v", specs)
	}
	if _, err := specs["order_collection"].Normalize("orders"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Orders", "1abc", "a-b", "a b", "users;drop"} {
		if _, err := specs["order_collection"].Normalize(bad); err == nil {
			t.Errorf("%q harus ditolak", bad)
		}
	}
	if _, err := specs["amount_source"].Normalize("collection"); err != nil {
		t.Fatal(err)
	}
	if _, err := specs["amount_source"].Normalize("bebas"); err == nil {
		t.Fatal("amount_source asing harus ditolak")
	}
	for _, s := range specs {
		if s.Secret {
			t.Errorf("%s tidak boleh rahasia", s.Key)
		}
	}
}

func TestLimiter(t *testing.T) {
	l := paykit.NewLimiter(paykit.Limits{Max: 3, Window: time.Minute, InvalidMax: 2, Invalid: time.Minute})
	for i := 0; i < 3; i++ {
		if err := l.Allow("1.2.3.4"); err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
	}
	err := l.Allow("1.2.3.4")
	var pe *plugins.Error
	if !errors.As(err, &pe) || pe.Status != 429 || pe.RetryAfter < 1 || pe.Data["code"] != "rate_limited" {
		t.Fatalf("setelah batas: %v", err)
	}
	if err := l.Allow("5.6.7.8"); err != nil {
		t.Fatalf("IP lain tidak boleh terkena: %v", err)
	}
	// Callback palsu memicu batas yang lebih ketat.
	l.Invalid("9.9.9.9")
	l.Invalid("9.9.9.9")
	if err := l.Allow("9.9.9.9"); err == nil {
		t.Fatal("IP dengan callback palsu berulang harus dibatasi")
	}
	// IP kosong dan pembatas nil tidak membatasi.
	for i := 0; i < 10; i++ {
		if err := l.Allow(""); err != nil {
			t.Fatal(err)
		}
	}
	var nilL *paykit.Limiter
	if err := nilL.Allow("x"); err != nil {
		t.Fatal(err)
	}
	nilL.Invalid("x")
}
