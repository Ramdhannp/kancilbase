package api_test

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/midtrans"
	"github.com/Ramdhannp/kancilbase/internal/plugins/otpwhatsapp"
	"github.com/Ramdhannp/kancilbase/internal/plugins/xendit"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

func (e *testEnv) installPlugin(name, version, config string, enabled bool) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO _plugins (name, version, config, enabled) VALUES ($1, $2, $3::jsonb, $4)`, name, version, config, enabled); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) dbEnabled(name string) bool {
	e.t.Helper()
	var v bool
	if err := e.pool.QueryRow(context.Background(), `SELECT enabled FROM _plugins WHERE name=$1`, name).Scan(&v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func registerDemo(t *testing.T, reg *plugins.Registry) {
	t.Helper()
	noop := func(context.Context, *records.HookEvent) error { return nil }
	run := func(context.Context, *plugins.Request) (*plugins.Response, error) {
		return plugins.JSONResponse(200, map[string]any{}), nil
	}
	if err := reg.Register("midtrans", plugins.Hook{Event: "onRecordAfterCreate", Collection: "orders", Run: noop}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterRoutes("midtrans",
		plugins.Route{Method: "POST", Path: "webhook", Auth: plugins.AuthPublic, Run: run},
		plugins.Route{Method: "GET", Path: "status/{id}", Auth: plugins.AuthUser, Run: run}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterJobs("midtrans", plugins.Job{Name: "rekonsiliasi", Schedule: "*/5 * * * *", Run: func(context.Context, *plugins.JobContext) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Describe("midtrans", plugins.Meta{Title: "Midtrans", Description: "Pembayaran", Author: "Kancil", Official: true}); err != nil {
		t.Fatal(err)
	}
}

func TestAdminPluginsListMergesRowsAndRegistry(t *testing.T) {
	e, reg := newPluginEnv(t)
	registerDemo(t, reg)
	e.installPlugin("midtrans", "1.2.0", `{"server_key":"SB-Mid-RAHASIA","merchant":"","region":null,"retries":0}`, false)
	e.installPlugin("lama", "0.1.0", `{}`, true) // kode sudah tidak ada di binary
	if err := reg.Register("belum-dipasang"); err != nil {
		t.Fatal(err)
	}

	st, body := e.do("GET", "/api/admin/plugins", nil)
	if st != 200 {
		t.Fatalf("status %d: %v", st, body)
	}
	items := body["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("items = %v", items)
	}
	names := []string{}
	for _, it := range items {
		names = append(names, it.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "belum-dipasang,lama,midtrans" {
		t.Fatalf("urutan: %v", names)
	}
	m := items[2].(map[string]any)
	if m["title"] != "Midtrans" || m["official"] != true || m["version"] != "1.2.0" || m["installed"] != true || m["loaded"] != true || m["enabled"] != false || m["active"] != false {
		t.Fatalf("midtrans: %v", m)
	}
	cfg := m["config"].(map[string]any)
	if cfg["server_key"] != true || cfg["merchant"] != false || cfg["region"] != false || cfg["retries"] != true {
		t.Fatalf("config filled: %v", cfg)
	}
	if len(m["routes"].([]any)) != 2 || len(m["hooks"].([]any)) != 1 || len(m["jobs"].([]any)) != 1 {
		t.Fatalf("kontribusi: %v", m)
	}
	if m["installedAt"] == nil || m["updatedAt"] == nil {
		t.Fatalf("waktu: %v", m)
	}
	// Baris tanpa kode: tampil, tidak loaded, enabled tersimpan.
	l := items[1].(map[string]any)
	if l["loaded"] != false || l["enabled"] != true || l["active"] != false || l["title"] != "lama" {
		t.Fatalf("lama: %v", l)
	}
	// Kode tanpa baris: belum terpasang.
	b := items[0].(map[string]any)
	if b["installed"] != false || b["installedAt"] != nil || b["version"] != "" {
		t.Fatalf("belum-dipasang: %v", b)
	}
	// Nilai pengaturan tidak boleh bocor, dalam bentuk apa pun.
	raw := e.rawBody("GET", "/api/admin/plugins")
	if strings.Contains(raw, "RAHASIA") || strings.Contains(raw, "SB-Mid") {
		t.Fatalf("nilai pengaturan bocor: %s", raw)
	}
}

func (e *testEnv) rawBody(method, path string) string {
	e.t.Helper()
	_, _, b := e.rawReq(method, path, nil, map[string]string{superuserHeader: "1"})
	return b
}

func TestAdminPluginsAreSuperuserOnly(t *testing.T) {
	e, reg := newPluginEnv(t)
	registerDemo(t, reg)
	e.installPlugin("midtrans", "1.0.0", `{}`, false)
	if st, _ := e.anon("GET", "/api/admin/plugins", nil); st != 401 {
		t.Fatalf("anon list = %d", st)
	}
	if st, _ := e.anon("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": true}); st != 401 {
		t.Fatalf("anon patch = %d", st)
	}
	if st, _ := e.as("u1", "GET", "/api/admin/plugins", nil); st != 401 && st != 403 {
		t.Fatalf("user list = %d", st)
	}
	if st, _ := e.as("u1", "PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": true}); st != 401 && st != 403 {
		t.Fatalf("user patch = %d", st)
	}
	if e.dbEnabled("midtrans") || reg.Enabled("midtrans") {
		t.Fatal("non-superuser mengubah status plugin")
	}
}

func TestAdminPluginToggleSyncsDatabaseAndRegistry(t *testing.T) {
	e, reg := newPluginEnv(t)
	registerDemo(t, reg)
	e.installPlugin("midtrans", "1.0.0", `{}`, false)

	st, body := e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": true})
	if st != 200 {
		t.Fatalf("status %d: %v", st, body)
	}
	if body["enabled"] != true || body["active"] != true || body["changed"] != true {
		t.Fatalf("aktifkan: %v", body)
	}
	imp := body["impact"].(map[string]any)
	if imp["routes"] != float64(2) || imp["hooks"] != float64(1) || imp["jobs"] != float64(1) {
		t.Fatalf("impact: %v", imp)
	}
	if !e.dbEnabled("midtrans") || !reg.Enabled("midtrans") {
		t.Fatal("db/registri belum aktif")
	}
	var updated1 string
	_ = e.pool.QueryRow(context.Background(), `SELECT updated_at::text FROM _plugins WHERE name='midtrans'`).Scan(&updated1)

	// Endpoint plugin benar-benar hidup, lalu mati lagi.
	if st, _, _ := e.pluginReq("POST", "/api/plugins/midtrans/webhook", []byte("{}"), nil); st != 200 {
		t.Fatalf("webhook setelah aktif = %d", st)
	}

	// Mengulang permintaan yang sama: tidak mengubah apa pun dan tidak menggeser updated_at.
	st, body = e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": true})
	if st != 200 || body["changed"] != false {
		t.Fatalf("ulang: %d %v", st, body)
	}
	if imp := body["impact"].(map[string]any); imp["routes"] != float64(0) || imp["hooks"] != float64(0) || imp["jobs"] != float64(0) {
		t.Fatalf("impact ulang: %v", imp)
	}
	var updated2 string
	_ = e.pool.QueryRow(context.Background(), `SELECT updated_at::text FROM _plugins WHERE name='midtrans'`).Scan(&updated2)
	if updated1 != updated2 {
		t.Fatal("updated_at bergeser padahal tidak ada perubahan")
	}

	st, body = e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": false})
	if st != 200 || body["enabled"] != false || body["active"] != false || body["changed"] != true {
		t.Fatalf("nonaktifkan: %d %v", st, body)
	}
	if imp := body["impact"].(map[string]any); imp["routes"] != float64(2) {
		t.Fatalf("impact nonaktif: %v", imp)
	}
	if e.dbEnabled("midtrans") || reg.Enabled("midtrans") {
		t.Fatal("masih aktif")
	}
	var updated3 string
	_ = e.pool.QueryRow(context.Background(), `SELECT updated_at::text FROM _plugins WHERE name='midtrans'`).Scan(&updated3)
	if updated3 == updated2 {
		t.Fatal("updated_at harus bergeser saat status berubah")
	}
	if st, _, _ := e.pluginReq("POST", "/api/plugins/midtrans/webhook", []byte("{}"), nil); st != 404 {
		t.Fatalf("webhook setelah nonaktif = %d", st)
	}
}

func TestAdminPluginToggleRepairsLaggingRegistry(t *testing.T) {
	e, reg := newPluginEnv(t)
	registerDemo(t, reg)
	// DB sudah aktif (diubah instance lain) tapi registri instance ini belum.
	e.installPlugin("midtrans", "1.0.0", `{}`, true)
	_, body := e.do("GET", "/api/admin/plugins", nil)
	m := body["items"].([]any)[0].(map[string]any)
	if m["enabled"] != true || m["active"] != false {
		t.Fatalf("harus kelihatan tertinggal: %v", m)
	}
	st, body := e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": true})
	if st != 200 || body["changed"] != false || body["active"] != true || !reg.Enabled("midtrans") {
		t.Fatalf("registri harus disamakan: %d %v", st, body)
	}
	if imp := body["impact"].(map[string]any); imp["routes"] != float64(2) {
		t.Fatalf("impact harus dihitung dari perubahan registri: %v", imp)
	}
}

func TestAdminPluginToggleErrors(t *testing.T) {
	e, reg := newPluginEnv(t)
	registerDemo(t, reg)
	e.installPlugin("midtrans", "1.0.0", `{}`, false)
	e.installPlugin("lama", "0.1.0", `{}`, true)
	if err := reg.Register("belum-dipasang"); err != nil {
		t.Fatal(err)
	}

	// Tidak ada baris = 404, termasuk plugin yang kodenya ada tapi belum terpasang.
	for _, n := range []string{"tidak-ada", "belum-dipasang", "..", "A%20B"} {
		st, body := e.do("PATCH", "/api/admin/plugins/"+n, map[string]any{"enabled": true})
		if st != 404 {
			t.Fatalf("%s = %d %v", n, st, body)
		}
	}
	if reg.Enabled("belum-dipasang") {
		t.Fatal("plugin tanpa baris teraktifkan")
	}
	// Kode tidak ada di binary: tidak bisa diaktifkan (sudah aktif di DB pun), tapi bisa dinonaktifkan.
	st, body := e.do("PATCH", "/api/admin/plugins/lama", map[string]any{"enabled": true})
	data, _ := body["data"].(map[string]any)
	if st != 409 || data["code"] != "plugin_not_loaded" {
		t.Fatalf("aktifkan tanpa kode: %d %v", st, body)
	}
	if st, body := e.do("PATCH", "/api/admin/plugins/lama", map[string]any{"enabled": false}); st != 200 || body["enabled"] != false || body["loaded"] != false {
		t.Fatalf("nonaktifkan tanpa kode: %d %v", st, body)
	}
	if e.dbEnabled("lama") {
		t.Fatal("harus nonaktif di DB")
	}

	// Body tidak valid.
	for name, b := range map[string]any{
		"kosong":     map[string]any{},
		"bukan bool": map[string]any{"enabled": "ya"},
		"null":       map[string]any{"enabled": nil},
		"field lain": map[string]any{"enabled": true, "config": map[string]any{"a": 1}},
		"versi":      map[string]any{"version": "9.9.9"},
	} {
		if st, body := e.do("PATCH", "/api/admin/plugins/midtrans", b); st != 400 {
			t.Fatalf("%s = %d %v", name, st, body)
		}
	}
	if e.dbEnabled("midtrans") || reg.Enabled("midtrans") {
		t.Fatal("body invalid mengubah status")
	}
	st, _, _ = e.rawReq("PATCH", "/api/admin/plugins/midtrans", nil, map[string]string{superuserHeader: "1"})
	if st != 400 {
		t.Fatalf("tanpa body = %d", st)
	}
}

func TestAdminPluginWithoutRegistry(t *testing.T) {
	e := newEnv(t) // Plugins nil
	e.installPlugin("lama", "0.1.0", `{"k":"v"}`, true)
	st, body := e.do("GET", "/api/admin/plugins", nil)
	if st != 200 || len(body["items"].([]any)) != 1 {
		t.Fatalf("%d %v", st, body)
	}
	if st, _ := e.do("PATCH", "/api/admin/plugins/lama", map[string]any{"enabled": true}); st != 409 {
		t.Fatalf("aktifkan tanpa registri = %d", st)
	}
	if st, _ := e.do("PATCH", "/api/admin/plugins/lama", map[string]any{"enabled": false}); st != 200 || e.dbEnabled("lama") {
		t.Fatalf("nonaktifkan = %d", st)
	}
	_, body = e.do("GET", "/api/admin/plugins", nil)
	if _, ok := body["items"].([]any)[0].(map[string]any)["routes"].([]any); !ok {
		t.Fatal("routes harus [] bukan null")
	}
}

func TestAdminPluginListEmptyIsArray(t *testing.T) {
	e, _ := newPluginEnv(t)
	st, body := e.do("GET", "/api/admin/plugins", nil)
	if items, ok := body["items"].([]any); st != 200 || !ok || len(items) != 0 {
		t.Fatalf("%d %v", st, body)
	}
}

// Dua permintaan berlawanan bersamaan: DB dan registri harus berakhir sama.
func TestAdminPluginConcurrentTogglesStayConsistent(t *testing.T) {
	e, reg := newPluginEnv(t)
	registerDemo(t, reg)
	e.installPlugin("midtrans", "1.0.0", `{}`, false)
	for round := 0; round < 15; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(on bool) {
				defer wg.Done()
				if st, _ := e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": on}); st != 200 {
					t.Errorf("status %d", st)
				}
			}(i%2 == 0)
		}
		wg.Wait()
		if e.dbEnabled("midtrans") != reg.Enabled("midtrans") {
			t.Fatalf("putaran %d: db=%v registri=%v", round, e.dbEnabled("midtrans"), reg.Enabled("midtrans"))
		}
	}
}

func TestPluginDescribe(t *testing.T) {
	reg := plugins.NewRegistry()
	if err := reg.Describe("x", plugins.Meta{Title: "X"}); err == nil {
		t.Fatal("plugin belum terdaftar harus ditolak")
	}
	_ = reg.Register("x")
	for name, m := range map[string]plugins.Meta{
		"tanpa judul":   {Title: "  "},
		"judul panjang": {Title: strings.Repeat("a", 81)},
		"deskripsi":     {Title: "X", Description: strings.Repeat("a", 501)},
		"penulis":       {Title: "X", Author: strings.Repeat("a", 81)},
		"kontrol":       {Title: "X\x00"},
	} {
		if err := reg.Describe("x", m); err == nil {
			t.Fatalf("%s harus ditolak", name)
		}
	}
	if m, _ := reg.Meta("x"); m.Title != "" {
		t.Fatalf("meta berubah oleh panggilan gagal: %v", m)
	}
	if err := reg.Describe("x", plugins.Meta{Title: "X", Description: "d\nbaris", Author: "a", Official: true}); err != nil {
		t.Fatal(err)
	}
	if m, ok := reg.Meta("x"); !ok || !m.Official || m.Title != "X" {
		t.Fatalf("%v %v", m, ok)
	}
	if _, ok := reg.Meta("y"); ok {
		t.Fatal("meta plugin tak dikenal")
	}
}

type apiPlugin struct{}

func (apiPlugin) Manifest() plugins.Manifest {
	return plugins.Manifest{Name: "baru", Version: "2.1.0", Meta: plugins.Meta{Title: "Baru"}}
}
func (apiPlugin) Register(*plugins.Registry) error { return nil }

// Plugin yang dimuat lewat Load tapi belum punya baris menampilkan versi kodenya.
func TestAdminPluginListShowsCodeVersionBeforeInstall(t *testing.T) {
	e, reg := newPluginEnv(t)
	if err := reg.Load(apiPlugin{}); err != nil {
		t.Fatal(err)
	}
	_, body := e.do("GET", "/api/admin/plugins", nil)
	m := body["items"].([]any)[0].(map[string]any)
	if m["version"] != "2.1.0" || m["installed"] != false {
		t.Fatalf("%v", m)
	}
}

// Midtrans lewat HTTP penuh: login untuk checkout, callback publik, dan 404 identik saat nonaktif.
func TestMidtransEndpointsOverHTTP(t *testing.T) {
	e, reg := newPluginEnv(t)
	snap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"token":"tok-http","redirect_url":"https://contoh.id/bayar"}`))
	}))
	defer snap.Close()
	if err := reg.Load(midtrans.New(midtrans.Options{SnapURL: snap.URL})); err != nil {
		t.Fatal(err)
	}
	const key = "SB-Mid-server-HTTPkey1"
	t.Setenv(plugins.EnvName("midtrans", "server_key"), key)
	t.Setenv(plugins.EnvName("midtrans", "amount_source"), "client") // env dev: nominal klien diizinkan
	body := []byte(`{"order_id":"INV-7","amount":25000}`)

	// Nonaktif: dua endpoint 404 dengan isi yang sama persis dengan plugin yang tidak ada.
	st1, _, b1 := e.pluginReq("POST", "/api/plugins/midtrans/checkout", body, map[string]string{userHeader: "u1"})
	st2, _, b2 := e.pluginReq("POST", "/api/plugins/tidak-ada/checkout", body, map[string]string{userHeader: "u1"})
	if st1 != 404 || st2 != 404 || b1 != b2 {
		t.Fatalf("nonaktif: %d %d\n%s\n%s", st1, st2, b1, b2)
	}
	if st, _, _ := e.pluginReq("POST", "/api/plugins/midtrans/callback", []byte(`{}`), nil); st != 404 {
		t.Fatalf("callback nonaktif = %d", st)
	}

	// Aktifkan lewat API admin.
	e.installPlugin("midtrans", midtrans.Version, `{}`, false)
	if st, out := e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": true}); st != 200 || out["active"] != true {
		t.Fatalf("aktifkan: %d %v", st, out)
	}

	if st, _, _ := e.pluginReq("POST", "/api/plugins/midtrans/checkout", body, nil); st != 401 {
		t.Fatalf("checkout anonim = %d", st)
	}
	st, _, out := e.pluginReq("POST", "/api/plugins/midtrans/checkout", body, map[string]string{userHeader: "u1"})
	if st != 201 || !strings.Contains(out, `"token":"tok-http"`) || strings.Contains(out, key) {
		t.Fatalf("checkout = %d %s", st, out)
	}
	var id string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM _payment_transactions WHERE order_id='INV-7'`).Scan(&id); err != nil {
		t.Fatal(err)
	}

	sum := sha512.Sum512([]byte(id + "200" + "25000.00" + key))
	n := fmt.Sprintf(`{"order_id":%q,"status_code":"200","gross_amount":"25000.00","transaction_status":"settlement","payment_type":"qris","transaction_id":"tx-http","signature_key":%q}`, id, hex.EncodeToString(sum[:]))
	// Tanda tangan salah: 401 dan status tetap pending, tanpa perlu login.
	bad := strings.Replace(n, `"signature_key":"`, `"signature_key":"00`, 1)
	if st, _, _ := e.pluginReq("POST", "/api/plugins/midtrans/callback", []byte(bad), nil); st != 401 {
		t.Fatalf("callback palsu = %d", st)
	}
	var status string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM _payment_transactions WHERE id=$1::uuid`, id).Scan(&status)
	if status != "pending" {
		t.Fatalf("status = %s", status)
	}
	if st, _, o := e.pluginReq("POST", "/api/plugins/midtrans/callback", []byte(n), nil); st != 200 || !strings.Contains(o, `"status":"paid"`) {
		t.Fatalf("callback = %d %s", st, o)
	}
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM _payment_transactions WHERE id=$1::uuid`, id).Scan(&status)
	if status != "paid" {
		t.Fatalf("status = %s", status)
	}
	// Nonaktifkan lagi: callback ikut 404 (tidak ada jalur masuk tersisa).
	e.do("PATCH", "/api/admin/plugins/midtrans", map[string]any{"enabled": false})
	if st, _, _ := e.pluginReq("POST", "/api/plugins/midtrans/callback", []byte(n), nil); st != 404 {
		t.Fatalf("callback setelah nonaktif = %d", st)
	}
	// Daftar admin menampilkan kontribusi dan tidak membocorkan kunci.
	raw := e.rawBody("GET", "/api/admin/plugins")
	if !strings.Contains(raw, "/api/plugins/midtrans/checkout") || strings.Contains(raw, key) {
		t.Fatalf("daftar: %s", raw)
	}
}

// Xendit lewat HTTP penuh: header X-Callback-Token sampai ke plugin, login untuk invoice.
func TestXenditEndpointsOverHTTP(t *testing.T) {
	e, reg := newPluginEnv(t)
	var xenExternal atomic.Value // external_id yang dikirim saat invoice dibuat, untuk konfirmasi GET
	xen := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet { // konfirmasi ulang callback ke API Xendit
			ext, _ := xenExternal.Load().(string)
			_, _ = fmt.Fprintf(w, `{"id":"inv-http","external_id":%q,"status":"PAID","amount":50000}`, ext)
			return
		}
		var in struct {
			ExternalID string `json:"external_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		xenExternal.Store(in.ExternalID)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"id":"inv-http","invoice_url":"https://checkout.xendit.co/web/inv-http","expiry_date":"2026-12-09T00:00:00Z"}`))
	}))
	defer xen.Close()
	if err := reg.Load(xendit.New(xendit.Options{InvoiceURL: xen.URL})); err != nil {
		t.Fatal(err)
	}
	const secret, token = "xnd_development_HTTPkey1", "token-callback-http"
	t.Setenv(plugins.EnvName("xendit", "secret_key"), secret)
	t.Setenv(plugins.EnvName("xendit", "callback_token"), token)
	t.Setenv(plugins.EnvName("xendit", "amount_source"), "client") // env dev: nominal klien diizinkan
	e.installPlugin("xendit", xendit.Version, `{}`, false)
	if st, out := e.do("PATCH", "/api/admin/plugins/xendit", map[string]any{"enabled": true}); st != 200 {
		t.Fatalf("aktifkan: %d %v", st, out)
	}
	body := []byte(`{"order_id":"INV-8","amount":50000}`)
	if st, _, _ := e.pluginReq("POST", "/api/plugins/xendit/invoice", body, nil); st != 401 {
		t.Fatalf("invoice anonim = %d", st)
	}
	st, _, out := e.pluginReq("POST", "/api/plugins/xendit/invoice", body, map[string]string{userHeader: "u1"})
	if st != 201 || !strings.Contains(out, `"invoice_url":"https://checkout.xendit.co/web/inv-http"`) || strings.Contains(out, secret) {
		t.Fatalf("invoice = %d %s", st, out)
	}
	var id string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM _payment_transactions WHERE order_id='INV-8'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	cb := []byte(fmt.Sprintf(`{"id":"inv-http","external_id":%q,"status":"PAID","amount":50000,"paid_amount":50000,"payment_method":"QR_CODE"}`, id))
	if st, _, _ := e.pluginReq("POST", "/api/plugins/xendit/callback", cb, map[string]string{"X-Callback-Token": "salah-salah"}); st != 401 {
		t.Fatalf("token salah = %d", st)
	}
	if st, _, _ := e.pluginReq("POST", "/api/plugins/xendit/callback", cb, nil); st != 401 {
		t.Fatalf("tanpa token = %d", st)
	}
	// Header ditulis dengan huruf kecil oleh pengirim: tetap sampai ke plugin (kanonikalisasi Go).
	if st, _, o := e.pluginReq("POST", "/api/plugins/xendit/callback", cb, map[string]string{"x-callback-token": token}); st != 200 || !strings.Contains(o, `"status":"paid"`) {
		t.Fatalf("callback = %d %s", st, o)
	}
	var status string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM _payment_transactions WHERE id=$1::uuid`, id).Scan(&status)
	if status != "paid" {
		t.Fatalf("status = %s", status)
	}
}

func TestOTPWhatsAppEndpointsOverHTTP(t *testing.T) {
	e, reg := newPluginEnv(t)
	var gotAuth, gotMsg string
	wa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotAuth, gotMsg = r.Header.Get("Authorization"), r.PostForm.Get("message")
		_, _ = w.Write([]byte(`{"status":true}`))
	}))
	defer wa.Close()
	if err := reg.Load(otpwhatsapp.New(otpwhatsapp.Options{
		Key:       []byte("0123456789abcdef0123456789abcdef"),
		Providers: map[string]otpwhatsapp.Provider{"fonnte": otpwhatsapp.Fonnte{BaseURL: wa.URL}},
	})); err != nil {
		t.Fatal(err)
	}
	const apiKey = "fonnte-key-HTTP-1"
	t.Setenv(plugins.EnvName("otp-whatsapp", "provider"), "fonnte")
	t.Setenv(plugins.EnvName("otp-whatsapp", "api_key"), apiKey)
	e.installPlugin("otp-whatsapp", otpwhatsapp.Version, `{}`, false)

	send := []byte(`{"phone":"0812-3456-7890","purpose":"login"}`)
	// Plugin baru nonaktif: rute tidak ada.
	if st, _, _ := e.pluginReq("POST", "/api/plugins/otp-whatsapp/send", send, nil); st != 404 {
		t.Fatalf("nonaktif = %d", st)
	}
	if st, out := e.do("PATCH", "/api/admin/plugins/otp-whatsapp", map[string]any{"enabled": true}); st != 200 {
		t.Fatalf("aktifkan: %d %v", st, out)
	}
	// Rute publik: tanpa login. Pesan sampai ke penyedia, kode tidak ada di respons.
	st, _, out := e.pluginReq("POST", "/api/plugins/otp-whatsapp/send", send, nil)
	if st != 201 || !strings.Contains(out, `"phone":"+62812****7890"`) || strings.Contains(out, apiKey) {
		t.Fatalf("send = %d %s", st, out)
	}
	code := regexp.MustCompile(`\b\d{6}\b`).FindString(gotMsg)
	if gotAuth != apiKey || code == "" || strings.Contains(out, code) {
		t.Fatalf("pesan penyedia: auth=%q msg=%q resp=%s", gotAuth, gotMsg, out)
	}
	var id string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM _otp_logs`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// Jeda 30 detik: permintaan kedua langsung ditolak dengan 429.
	if st, _, o := e.pluginReq("POST", "/api/plugins/otp-whatsapp/send", send, nil); st != 429 || !strings.Contains(o, "retry_after_seconds") {
		t.Fatalf("jeda = %d %s", st, o)
	}
	bad := "000000"
	if code == bad {
		bad = "111111"
	}
	vb := func(c string) []byte {
		return []byte(fmt.Sprintf(`{"request_id":%q,"phone":"081234567890","code":%q}`, id, c))
	}
	if st, _, o := e.pluginReq("POST", "/api/plugins/otp-whatsapp/verify", vb(bad), nil); st != 400 || !strings.Contains(o, `"attempts_left":4`) {
		t.Fatalf("kode salah = %d %s", st, o)
	}
	if st, _, o := e.pluginReq("POST", "/api/plugins/otp-whatsapp/verify", vb(code), nil); st != 200 || !strings.Contains(o, `"verified":true`) {
		t.Fatalf("verify = %d %s", st, o)
	}
	var status string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM _otp_logs WHERE id=$1::uuid`, id).Scan(&status)
	if status != "verified" {
		t.Fatalf("status = %s", status)
	}
}
