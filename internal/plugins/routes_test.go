package plugins

import (
	"bytes"
	"context"
	"errors"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func ok(label string) RouteHandler {
	return func(context.Context, *Request) (*Response, error) { return JSONResponse(200, label), nil }
}

func TestRegisterRoutesValidatesEverythingOrNothing(t *testing.T) {
	r := NewRegistry()
	good := Route{Method: "POST", Path: "checkout", Auth: AuthPublic, Run: ok("x")}
	cases := []struct {
		name   string
		plugin string
		routes []Route
		want   string
	}{
		{"nama plugin salah", "Midtrans", []Route{good}, "nama plugin"},
		{"method tidak didukung", "midtrans", []Route{good, {Method: "OPTIONS", Path: "a", Auth: AuthPublic, Run: ok("")}}, "method"},
		{"method huruf kecil", "midtrans", []Route{{Method: "post", Path: "a", Auth: AuthPublic, Run: ok("")}}, "method"},
		{"auth kosong", "midtrans", []Route{{Method: "GET", Path: "a", Run: ok("")}}, "auth wajib"},
		{"auth tidak dikenal", "midtrans", []Route{{Method: "GET", Path: "a", Auth: "admin", Run: ok("")}}, "auth wajib"},
		{"handler nil", "midtrans", []Route{{Method: "GET", Path: "a", Auth: AuthPublic}}, "handler kosong"},
		{"path kosong", "midtrans", []Route{{Method: "GET", Path: "", Auth: AuthPublic, Run: ok("")}}, "path"},
		{"path absolut", "midtrans", []Route{{Method: "GET", Path: "/a", Auth: AuthPublic, Run: ok("")}}, "path"},
		{"path garis miring ujung", "midtrans", []Route{{Method: "GET", Path: "a/", Auth: AuthPublic, Run: ok("")}}, "path"},
		{"segmen kosong", "midtrans", []Route{{Method: "GET", Path: "a//b", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"segmen titik-titik", "midtrans", []Route{{Method: "GET", Path: "a/../b", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"segmen titik", "midtrans", []Route{{Method: "GET", Path: "a/./b", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"segmen diawali titik", "midtrans", []Route{{Method: "GET", Path: "a/.env", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"segmen diawali hubung", "midtrans", []Route{{Method: "GET", Path: "a/-x", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"karakter terlarang", "midtrans", []Route{{Method: "GET", Path: "a b", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"query di path", "midtrans", []Route{{Method: "GET", Path: "a?x=1", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"persen di path", "midtrans", []Route{{Method: "GET", Path: "a%2Fb", Auth: AuthPublic, Run: ok("")}}, "segmen"},
		{"param kosong", "midtrans", []Route{{Method: "GET", Path: "a/:", Auth: AuthPublic, Run: ok("")}}, "parameter"},
		{"param tanda kurung salah", "midtrans", []Route{{Method: "GET", Path: "a/{id", Auth: AuthPublic, Run: ok("")}}, "parameter"},
		{"param diawali angka", "midtrans", []Route{{Method: "GET", Path: "a/:1id", Auth: AuthPublic, Run: ok("")}}, "parameter"},
		{"param ganda", "midtrans", []Route{{Method: "GET", Path: "a/:id/b/{id}", Auth: AuthPublic, Run: ok("")}}, "dua kali"},
		{"path terlalu panjang", "midtrans", []Route{{Method: "GET", Path: strings.Repeat("a", 201), Auth: AuthPublic, Run: ok("")}}, "path"},
		{"duplikat dalam satu batch", "midtrans", []Route{good, good}, "dua kali"},
		{"duplikat param setara", "midtrans", []Route{
			{Method: "GET", Path: "o/:id", Auth: AuthPublic, Run: ok("")},
			{Method: "GET", Path: "o/{nama}", Auth: AuthPublic, Run: ok("")},
		}, "dua kali"},
	}
	for _, c := range cases {
		err := r.RegisterRoutes(c.plugin, c.routes...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, harus memuat %q", c.name, err, c.want)
		}
	}
	if len(r.Routes()) != 0 || len(r.Names()) != 0 {
		t.Fatalf("tidak boleh ada yang terdaftar: %v %v", r.Routes(), r.Names())
	}

	// Sah: method sama path beda, method beda path sama, literal dan param bersaudara.
	if err := r.RegisterRoutes("midtrans",
		good,
		Route{Method: "GET", Path: "checkout", Auth: AuthUser, Run: ok("")},
		Route{Method: "GET", Path: "orders/export", Auth: AuthSuperuser, Run: ok("")},
		Route{Method: "GET", Path: "orders/:id", Auth: AuthUser, Run: ok("")},
		Route{Method: "POST", Path: "callback.v2", Auth: AuthPublic, Run: ok("")},
	); err != nil {
		t.Fatal(err)
	}
	// Duplikat terhadap pendaftaran sebelumnya ditolak dan tidak menambah apa pun.
	n := len(r.Routes())
	err := r.RegisterRoutes("midtrans", Route{Method: "POST", Path: "baru", Auth: AuthPublic, Run: ok("")}, Route{Method: "GET", Path: "orders/{x}", Auth: AuthPublic, Run: ok("")})
	if err == nil || !strings.Contains(err.Error(), "sudah terdaftar") || len(r.Routes()) != n {
		t.Fatalf("duplikat lintas pemanggilan: %v (%d -> %d)", err, n, len(r.Routes()))
	}
	// Path yang sama di plugin lain tidak bentrok.
	if err := r.RegisterRoutes("xendit", good); err != nil {
		t.Fatal(err)
	}
}

func TestRoutesStartDisabledAndDoNotChangeEnabledState(t *testing.T) {
	r := NewRegistry()
	_ = r.RegisterRoutes("midtrans", Route{Method: "POST", Path: "checkout", Auth: AuthPublic, Run: ok("")})
	if r.Enabled("midtrans") {
		t.Fatal("plugin baru nonaktif")
	}
	if _, _, found, _, _ := r.Match("POST", "midtrans", "checkout"); found {
		t.Fatal("endpoint plugin nonaktif tidak boleh ditemukan")
	}
	r.SetEnabled("midtrans", true)
	if _, _, found, allowed, _ := r.Match("POST", "midtrans", "checkout"); !found || !allowed {
		t.Fatal("plugin aktif")
	}
	// Mendaftarkan hook atau route lagi tidak mengubah status aktif.
	_ = r.Register("midtrans", Hook{Event: "onRecordBeforeCreate", Collection: "x", Run: func(context.Context, *records.HookEvent) error { return nil }})
	_ = r.RegisterRoutes("midtrans", Route{Method: "GET", Path: "status", Auth: AuthUser, Run: ok("")})
	if !r.Enabled("midtrans") {
		t.Error("status aktif harus tetap")
	}
	info := r.Routes()
	if len(info) != 2 || !info[0].Enabled || info[0].Path != "/api/plugins/midtrans/checkout" || info[1].Path != "/api/plugins/midtrans/status" {
		t.Errorf("Routes = %+v", info)
	}
	r.SetEnabled("midtrans", false)
	if r.Routes()[0].Enabled {
		t.Error("Routes harus mencerminkan status nonaktif")
	}
	r.Unregister("midtrans")
	if len(r.Routes()) != 0 {
		t.Error("Unregister mencopot endpoint")
	}
}

func TestMatch(t *testing.T) {
	r := NewRegistry()
	_ = r.RegisterRoutes("midtrans",
		Route{Method: "GET", Path: "orders/:id", Auth: AuthUser, Run: ok("param")},
		Route{Method: "GET", Path: "orders/export", Auth: AuthSuperuser, Run: ok("literal")},
		Route{Method: "POST", Path: "orders/:id/cancel", Auth: AuthUser, Run: ok("cancel")},
		Route{Method: "PUT", Path: "orders/:id", Auth: AuthUser, Run: ok("put")},
		Route{Method: "GET", Path: "files/:a/:b", Auth: AuthPublic, Run: ok("dua")},
		Route{Method: "GET", Path: "ping", Auth: AuthPublic, Run: ok("ping")},
	)
	r.SetEnabled("midtrans", true)

	label := func(method, name, path string) (string, map[string]string, bool, bool, []string) {
		rt, p, found, allowed, allow := r.Match(method, name, path)
		l := ""
		if allowed {
			resp, _ := rt.Run(context.Background(), &Request{})
			l = resp.JSON.(string)
		}
		return l, p, found, allowed, allow
	}

	if l, p, f, a, _ := label("GET", "midtrans", "orders/42"); l != "param" || p["id"] != "42" || !f || !a {
		t.Errorf("param: %v %v", l, p)
	}
	// Literal lebih diutamakan daripada parameter, apa pun urutan daftarnya.
	if l, _, _, _, _ := label("GET", "midtrans", "orders/export"); l != "literal" {
		t.Errorf("literal harus menang: %q", l)
	}
	if l, p, _, _, _ := label("POST", "midtrans", "orders/7/cancel"); l != "cancel" || p["id"] != "7" {
		t.Errorf("cancel: %q %v", l, p)
	}
	if l, p, _, _, _ := label("GET", "midtrans", "files/a%2Fb/c%20d"); l != "dua" || p["a"] != "a/b" || p["b"] != "c d" {
		t.Errorf("%%2F tetap di dalam satu parameter: %q %v", l, p)
	}
	if l, _, _, a, _ := label("HEAD", "midtrans", "ping"); l != "ping" || !a {
		t.Errorf("HEAD dilayani route GET: %q", l)
	}
	if _, _, f, a, allow := label("DELETE", "midtrans", "orders/42"); !f || a || !reflect.DeepEqual(allow, []string{"GET", "PUT"}) {
		t.Errorf("405 dengan Allow: found=%v allowed=%v allow=%v", f, a, allow)
	}
	// 405 untuk literal yang hanya punya GET tetap menyertakan method milik pola param yang cocok.
	if _, _, f, a, allow := label("POST", "midtrans", "orders/export"); !f || a || !reflect.DeepEqual(allow, []string{"GET", "PUT"}) {
		t.Errorf("allow gabungan: %v %v %v", f, a, allow)
	}
	for _, c := range []struct{ plugin, path string }{
		{"midtrans", "tidak-ada"}, {"midtrans", "orders"}, {"midtrans", "orders/1/2/3"}, {"midtrans", "ping/"},
		{"midtrans", ""}, {"midtrans", "orders/%zz"}, {"midtrans", "orders/"}, {"xendit", "ping"}, {"", "ping"},
	} {
		if _, _, f, _, _ := r.Match("GET", c.plugin, c.path); f {
			t.Errorf("%q %q tidak boleh ditemukan", c.plugin, c.path)
		}
	}
	// Segmen literal ter-encode tetap cocok dengan literalnya (sama seperti mux).
	if _, _, f, a, _ := r.Match("GET", "midtrans", "pin%67"); !f || !a {
		t.Error("%67 = g")
	}
	var nilReg *Registry
	if _, _, f, _, _ := nilReg.Match("GET", "midtrans", "ping"); f {
		t.Error("registri nil")
	}
}

func TestServe(t *testing.T) {
	var buf bytes.Buffer
	r := NewRegistry()
	r.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	r.Timeout = 40 * time.Millisecond
	rt := func(run RouteHandler) Route { return Route{Method: "GET", Path: "x", Auth: AuthPublic, Run: run} }
	req := &Request{Method: "GET", Path: "x"}

	// Sukses meneruskan respons.
	resp, err := r.Serve(context.Background(), "midtrans", rt(ok("hai")), req)
	if err != nil || resp.JSON != "hai" {
		t.Fatalf("%v %v", resp, err)
	}
	// 4xx *Error diteruskan, juga bila dibungkus.
	deny := &Error{Status: 422, Message: "Order tidak valid.", Data: map[string]any{"order": "kosong"}}
	_, err = r.Serve(context.Background(), "midtrans", rt(func(context.Context, *Request) (*Response, error) {
		return nil, errors.Join(errors.New("konteks"), deny)
	}), req)
	var pe *Error
	if !errors.As(err, &pe) || pe.Status != 422 || pe.Data["order"] != "kosong" {
		t.Fatalf("4xx diteruskan: %v", err)
	}
	// Error biasa, 5xx, status aneh, dan panic menjadi 500 generik tanpa detail; log tersamarkan.
	for name, run := range map[string]RouteHandler{
		"error biasa": func(context.Context, *Request) (*Response, error) {
			return nil, errors.New("gagal api_key=KUNCI-RAHASIA ke 10.0.0.9")
		},
		"5xx": func(context.Context, *Request) (*Response, error) {
			return nil, &Error{Status: 503, Message: "internal: token=TOK-1"}
		},
		"status 200 sebagai error": func(context.Context, *Request) (*Response, error) {
			return nil, &Error{Status: 200, Message: "aneh"}
		},
		"panic": func(context.Context, *Request) (*Response, error) {
			var m map[string]int
			m["x"] = 1
			return nil, nil
		},
	} {
		_, err := r.Serve(context.Background(), "midtrans", rt(run), req)
		if !errors.As(err, &pe) || pe.Status != 500 || !strings.Contains(pe.Message, "midtrans") ||
			strings.Contains(pe.Message, "KUNCI") || strings.Contains(pe.Message, "10.0.0.9") || strings.Contains(pe.Message, "TOK-1") {
			t.Errorf("%s: harus 500 generik: %v", name, err)
		}
	}
	if strings.Contains(buf.String(), "KUNCI-RAHASIA") || strings.Contains(buf.String(), "TOK-1") || !strings.Contains(buf.String(), "10.0.0.9") {
		t.Errorf("log: kunci disamarkan, konteks lain tetap: %s", buf.String())
	}
	// Expose: 5xx yang sengaja dibuat aman diteruskan apa adanya; hanya untuk rentang 5xx.
	_, err = r.Serve(context.Background(), "midtrans", rt(func(context.Context, *Request) (*Response, error) {
		return nil, &Error{Status: 503, Message: "Belum dikonfigurasi.", Expose: true, Data: map[string]any{"code": "x"}}
	}), req)
	if !errors.As(err, &pe) || pe.Status != 503 || pe.Message != "Belum dikonfigurasi." {
		t.Errorf("Expose 503: %v", err)
	}
	_, err = r.Serve(context.Background(), "midtrans", rt(func(context.Context, *Request) (*Response, error) {
		return nil, &Error{Status: 302, Message: "alihkan", Expose: true}
	}), req)
	if !errors.As(err, &pe) || pe.Status != 500 {
		t.Errorf("Expose hanya untuk 5xx: %v", err)
	}
	// Batas waktu: handler yang menunggu ctx dan handler yang mengabaikan ctx sama-sama gagal 500.
	for name, run := range map[string]RouteHandler{
		"menunggu ctx": func(ctx context.Context, _ *Request) (*Response, error) { <-ctx.Done(); return nil, ctx.Err() },
		"abaikan ctx": func(context.Context, *Request) (*Response, error) {
			time.Sleep(90 * time.Millisecond)
			return JSONResponse(200, "terlambat"), nil
		},
	} {
		start := time.Now()
		resp, err := r.Serve(context.Background(), "midtrans", rt(run), req)
		if resp != nil || !errors.As(err, &pe) || pe.Status != 500 || time.Since(start) > 3*time.Second {
			t.Errorf("%s: %v %v", name, resp, err)
		}
	}
	// Tanpa batas (negatif).
	r.Timeout = -1
	if resp, err := r.Serve(context.Background(), "midtrans", rt(func(ctx context.Context, _ *Request) (*Response, error) {
		if _, has := ctx.Deadline(); has {
			return nil, errors.New("tidak boleh ada deadline")
		}
		return JSONResponse(200, "ok"), nil
	}), req); err != nil || resp == nil {
		t.Errorf("timeout negatif: %v", err)
	}
}

func TestResponseHelpers(t *testing.T) {
	if r := JSONResponse(201, map[string]int{"a": 1}); r.Status != 201 || r.JSON == nil {
		t.Errorf("%+v", r)
	}
	r := TextResponse(200, "pong")
	if string(r.Raw) != "pong" || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("%+v", r)
	}
	_ = http.StatusOK
}
