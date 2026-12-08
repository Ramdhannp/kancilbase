package api_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
)

// pluginReq mengirim request dengan body mentah (byte persis) dan header bebas.
func (e *testEnv) pluginReq(method, path string, body []byte, headers map[string]string) (int, http.Header, string) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, r)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func newPluginEnv(t *testing.T) (*testEnv, *plugins.Registry) {
	t.Helper()
	e := newEnv(t)
	reg := plugins.NewRegistry()
	e.api.Plugins = reg
	return e, reg
}

func TestPluginRoutesLifecycleAndAccess(t *testing.T) {
	e, reg := newPluginEnv(t)
	if _, err := e.pool.Exec(context.Background(), `CREATE TABLE plugin_orders (order_id text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	err := reg.RegisterRoutes("midtrans",
		plugins.Route{Method: "GET", Path: "info", Auth: plugins.AuthPublic, Run: func(ctx context.Context, r *plugins.Request) (*plugins.Response, error) {
			return plugins.JSONResponse(200, map[string]any{"login": r.Auth != nil, "superuser": r.Superuser, "path": r.Path, "actor": hooks.MetaFrom(ctx).Actor}), nil
		}},
		plugins.Route{Method: "POST", Path: "checkout", Auth: plugins.AuthUser, Run: func(ctx context.Context, r *plugins.Request) (*plugins.Response, error) {
			if _, err := r.DB.Exec(ctx, `INSERT INTO plugin_orders VALUES ($1)`, string(r.Body)); err != nil {
				return nil, err
			}
			return plugins.JSONResponse(201, map[string]any{"user": r.Auth["id"]}), nil
		}},
		plugins.Route{Method: "GET", Path: "laporan", Auth: plugins.AuthSuperuser, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return plugins.JSONResponse(0, map[string]any{"rahasia": true}), nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}

	// Nonaktif = tidak ada: 404 yang sama persis dengan plugin yang tidak terpasang.
	code, _, off := e.pluginReq("GET", "/api/plugins/midtrans/info", nil, nil)
	code2, _, none := e.pluginReq("GET", "/api/plugins/tidak-ada/info", nil, nil)
	code3, _, nopath := e.pluginReq("GET", "/api/plugins/midtrans/tidak-ada", nil, nil)
	if code != 404 || code2 != 404 || code3 != 404 || off != none || off != nopath {
		t.Fatalf("404 harus identik: %d %q / %d %q / %d %q", code, off, code2, none, code3, nopath)
	}
	reg.SetEnabled("midtrans", true)

	// Publik: anonim, login, dan superuser; token tidak sah tetap 401.
	if code, out := e.anon("GET", "/api/plugins/midtrans/info", nil); code != 200 || out["login"] != false || out["actor"] != "anon" || out["path"] != "info" {
		t.Fatalf("publik anonim: %d %v", code, out)
	}
	if code, out := e.as("u-1", "GET", "/api/plugins/midtrans/info", nil); code != 200 || out["login"] != true {
		t.Fatalf("publik login: %d %v", code, out)
	}
	if code, out := e.do("GET", "/api/plugins/midtrans/info", nil); code != 200 || out["superuser"] != true || out["actor"] != "superuser" {
		t.Fatalf("publik superuser: %d %v", code, out)
	}
	if code, _ := e.as("expired", "GET", "/api/plugins/midtrans/info", nil); code != 401 {
		t.Fatalf("token kedaluwarsa di endpoint publik: %d", code)
	}

	// Login: anonim 401; pengguna 201 dengan DB dan body mentah.
	if code, _ := e.anon("POST", "/api/plugins/midtrans/checkout", map[string]any{}); code != 401 {
		t.Fatalf("checkout anon: %d", code)
	}
	code, _, raw := e.pluginReq("POST", "/api/plugins/midtrans/checkout", []byte("INV-77"), map[string]string{userHeader: "u-1"})
	if code != 201 || !strings.Contains(raw, `"user":"u-1"`) {
		t.Fatalf("checkout: %d %s", code, raw)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM plugin_orders WHERE order_id = 'INV-77'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("handler memakai DB aplikasi: %d %v", n, err)
	}

	// Superuser: anonim 401, pengguna biasa 403, superuser 200 (status 0 = 200).
	if code, _ := e.anon("GET", "/api/plugins/midtrans/laporan", nil); code != 401 {
		t.Fatalf("laporan anon: %d", code)
	}
	if code, _ := e.as("u-1", "GET", "/api/plugins/midtrans/laporan", nil); code != 403 {
		t.Fatalf("laporan user: %d", code)
	}
	if code, out := e.do("GET", "/api/plugins/midtrans/laporan", nil); code != 200 || out["rahasia"] != true {
		t.Fatalf("laporan superuser: %d %v", code, out)
	}

	// Method salah: 405 JSON dengan Allow.
	code, hdr, raw := e.pluginReq("DELETE", "/api/plugins/midtrans/info", nil, nil)
	if code != 405 || hdr.Get("Allow") != "GET" || !strings.Contains(raw, `"allow"`) {
		t.Fatalf("405: %d %v %s", code, hdr, raw)
	}
	// 405 tidak membocorkan plugin nonaktif.
	reg.SetEnabled("midtrans", false)
	if code, _, _ := e.pluginReq("DELETE", "/api/plugins/midtrans/info", nil, nil); code != 404 {
		t.Fatalf("plugin nonaktif: %d", code)
	}
	reg.SetEnabled("midtrans", true)

	// Namespace: /api/plugins dan /api/plugins/ → 404 JSON; path aneh tidak menemukan apa pun.
	for _, p := range []string{"/api/plugins", "/api/plugins/", "/api/plugins/midtrans", "/api/plugins/midtrans/", "/api/plugins//info", "/api/plugins/midtrans/info/", "/api/plugins/midtrans/%2e%2e/info", "/api/plugins/MIDTRANS/info"} {
		if code, hdr, raw := e.pluginReq("GET", p, nil, nil); code != 404 && code != 301 && code != 307 {
			t.Errorf("%s: %d %s", p, code, raw)
		} else if code == 404 && !strings.Contains(hdr.Get("Content-Type"), "json") {
			t.Errorf("%s: 404 harus JSON: %v", p, hdr)
		}
	}
	// Plugin dicopot: endpoint hilang.
	reg.Unregister("midtrans")
	if code, _, _ := e.pluginReq("GET", "/api/plugins/midtrans/info", nil, nil); code != 404 {
		t.Fatalf("setelah Unregister: %d", code)
	}
}

func TestPluginRoutesRequestAndResponseHandling(t *testing.T) {
	e, reg := newPluginEnv(t)
	secret := []byte("server-key")
	err := reg.RegisterRoutes("midtrans",
		// Callback bertanda tangan: HMAC dihitung dari byte asli body + header.
		plugins.Route{Method: "POST", Path: "callback", Auth: plugins.AuthPublic, Run: func(_ context.Context, r *plugins.Request) (*plugins.Response, error) {
			mac := hmac.New(sha256.New, secret)
			mac.Write(r.Body)
			if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(r.Header.Get("X-Signature"))) {
				return nil, &plugins.Error{Status: 403, Message: "Tanda tangan tidak valid.", Data: map[string]any{"password_hash": "x", "code": "bad_signature"}}
			}
			return plugins.JSONResponse(200, map[string]any{"bytes": len(r.Body)}), nil
		}},
		plugins.Route{Method: "GET", Path: "orders/:id/items/:item", Auth: plugins.AuthPublic, Run: func(_ context.Context, r *plugins.Request) (*plugins.Response, error) {
			return plugins.JSONResponse(200, map[string]any{"params": r.Params, "q": r.Query.Get("q"), "path": r.Path}), nil
		}},
		plugins.Route{Method: "GET", Path: "bocor", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return plugins.JSONResponse(200, map[string]any{"user": map[string]any{"email": "a@b.id", "password_hash": "$argon2id$x"}, "ok": true}), nil
		}},
		plugins.Route{Method: "GET", Path: "teks", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			resp := plugins.TextResponse(200, "pong")
			resp.Header.Set("X-Kancil", "1")
			resp.Header.Set("Content-Length", "999")
			resp.Header.Set("Connection", "close")
			return resp, nil
		}},
		plugins.Route{Method: "GET", Path: "biner", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return &plugins.Response{Raw: []byte{0, 1, 2}}, nil
		}},
		plugins.Route{Method: "DELETE", Path: "kosong", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return nil, nil
		}},
		plugins.Route{Method: "DELETE", Path: "tanpa-isi", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return &plugins.Response{}, nil
		}},
		plugins.Route{Method: "POST", Path: "ditolak", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return nil, &plugins.Error{Status: 422, Message: "Order tidak valid.", Data: map[string]any{"order": "kosong"}}
		}},
		plugins.Route{Method: "GET", Path: "meledak", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return nil, errors.New("dial 10.0.0.9: api_key=KUNCI-RAHASIA")
		}},
		plugins.Route{Method: "GET", Path: "panik", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			panic("plugin rusak")
		}},
		plugins.Route{Method: "GET", Path: "tak-bisa-json", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
			return plugins.JSONResponse(200, map[string]any{"c": make(chan int)}), nil
		}},
		plugins.Route{Method: "GET", Path: "lambat", Auth: plugins.AuthPublic, Run: func(ctx context.Context, _ *plugins.Request) (*plugins.Response, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
		plugins.Route{Method: "POST", Path: "besar", Auth: plugins.AuthPublic, Run: func(_ context.Context, r *plugins.Request) (*plugins.Response, error) {
			return plugins.JSONResponse(200, len(r.Body)), nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	reg.SetEnabled("midtrans", true)
	reg.Timeout = 80 * time.Millisecond
	base := "/api/plugins/midtrans/"

	// Callback: byte asli body sampai ke handler (tanda tangan cocok), salah → 403 dengan data tersaring.
	payload := []byte(`{"order_id":"INV-1",  "status":"settlement"}`) // spasi ganda: re-encode JSON akan merusak tanda tangan
	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	sig := hex.EncodeToString(mac.Sum(nil))
	if code, _, raw := e.pluginReq("POST", base+"callback", payload, map[string]string{"X-Signature": sig}); code != 200 || !strings.Contains(raw, `"bytes":`+strconv.Itoa(len(payload))) {
		t.Fatalf("callback sah: %d %s", code, raw)
	}
	code, _, raw := e.pluginReq("POST", base+"callback", payload, map[string]string{"X-Signature": "salah"})
	if code != 403 || !strings.Contains(raw, "Tanda tangan tidak valid.") || !strings.Contains(raw, "bad_signature") || strings.Contains(raw, "password_hash") {
		t.Fatalf("callback palsu: %d %s", code, raw)
	}

	// Parameter, query, path (escape tetap utuh di dalam satu parameter).
	code, _, raw = e.pluginReq("GET", base+"orders/A%2FB/items/c%20d?q=cari", nil, nil)
	if code != 200 || !strings.Contains(raw, `"id":"A/B"`) || !strings.Contains(raw, `"item":"c d"`) || !strings.Contains(raw, `"q":"cari"`) {
		t.Fatalf("param: %d %s", code, raw)
	}

	// Respons JSON disaring dari kolom internal.
	code, _, raw = e.pluginReq("GET", base+"bocor", nil, nil)
	if code != 200 || strings.Contains(raw, "password_hash") || strings.Contains(raw, "argon2") || !strings.Contains(raw, `"ok":true`) {
		t.Fatalf("scrub: %d %s", code, raw)
	}

	// Teks dengan header kustom; header yang diatur server diabaikan.
	code, hdr, raw := e.pluginReq("GET", base+"teks", nil, nil)
	if code != 200 || raw != "pong" || hdr.Get("X-Kancil") != "1" || !strings.HasPrefix(hdr.Get("Content-Type"), "text/plain") || hdr.Get("Content-Length") != "4" {
		t.Fatalf("teks: %d %q %v", code, raw, hdr)
	}
	if code, hdr, raw := e.pluginReq("GET", base+"biner", nil, nil); code != 200 || raw != "\x00\x01\x02" || hdr.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("biner: %d %q %v", code, raw, hdr)
	}
	// Tanpa isi → 204; HEAD dilayani route GET tanpa body.
	for _, p := range []string{"kosong", "tanpa-isi"} {
		if code, _, raw := e.pluginReq("DELETE", base+p, nil, nil); code != 204 || raw != "" {
			t.Fatalf("%s: %d %q", p, code, raw)
		}
	}
	if code, _, raw := e.pluginReq("HEAD", base+"teks", nil, nil); code != 200 || raw != "" {
		t.Fatalf("HEAD: %d %q", code, raw)
	}

	// Error: 4xx diteruskan; error biasa, panic, JSON rusak, dan timeout menjadi 500 generik.
	code, _, raw = e.pluginReq("POST", base+"ditolak", []byte("{}"), nil)
	if code != 422 || !strings.Contains(raw, "Order tidak valid.") || !strings.Contains(raw, `"order"`) {
		t.Fatalf("ditolak: %d %s", code, raw)
	}
	for _, p := range []string{"meledak", "panik", "tak-bisa-json", "lambat"} {
		start := time.Now()
		code, _, raw := e.pluginReq("GET", base+p, nil, nil)
		if code != 500 || time.Since(start) > 3*time.Second {
			t.Errorf("%s: %d %s (%v)", p, code, raw, time.Since(start))
		}
		for _, leak := range []string{"KUNCI", "10.0.0.9", "plugin rusak", "chan", "deadline"} {
			if strings.Contains(raw, leak) {
				t.Errorf("%s: detail bocor %q: %s", p, leak, raw)
			}
		}
	}

	// Body > 1 MiB ditolak 413 sebelum handler.
	if code, _, _ := e.pluginReq("POST", base+"besar", bytes.Repeat([]byte("x"), 1<<20+10), nil); code != 413 {
		t.Fatalf("besar: %d", code)
	}
	if code, _, raw := e.pluginReq("POST", base+"besar", bytes.Repeat([]byte("x"), 1<<20), nil); code != 200 || strings.TrimSpace(raw) != "1048576" {
		t.Fatalf("1 MiB pas: %d %s", code, raw)
	}
}

// Namespace /api/plugins dicadangkan: route JS tidak bisa menimpanya, tetapi prefix mirip tetap bebas.
func TestPluginNamespaceIsReservedFromJSRoutes(t *testing.T) {
	e, reg := newPluginEnv(t)
	_ = reg.RegisterRoutes("midtrans", plugins.Route{Method: "GET", Path: "ping", Auth: plugins.AuthPublic, Run: func(context.Context, *plugins.Request) (*plugins.Response, error) {
		return plugins.JSONResponse(200, "dari-plugin"), nil
	}})
	reg.SetEnabled("midtrans", true)
	withHooks(e, map[string]string{"routes.js": `
routerAdd("GET", "/api/plugins/midtrans/ping", (e) => e.json(200, "dari-js"));
routerAdd("GET", "/api/plugins/lain/js", (e) => e.json(200, "dari-js"));
routerAdd("GET", "/api/plugins-lain", (e) => e.json(200, "js-bebas"));
`})
	if code, _, raw := e.pluginReq("GET", "/api/plugins/midtrans/ping", nil, nil); code != 200 || !strings.Contains(raw, "dari-plugin") {
		t.Fatalf("plugin menang: %d %s", code, raw)
	}
	if code, _, _ := e.pluginReq("GET", "/api/plugins/lain/js", nil, nil); code != 404 {
		t.Fatalf("route JS di namespace plugin tidak boleh aktif: %d", code)
	}
	if code, _, raw := e.pluginReq("GET", "/api/plugins-lain", nil, nil); code != 200 || !strings.Contains(raw, "js-bebas") {
		t.Fatalf("prefix mirip tetap bebas: %d %s", code, raw)
	}
	// Konflik tercatat di registri hooks (muncul di admin UI sebagai reserved_route).
	reserved := 0
	for _, c := range e.api.Hooks.Current().Conflicts {
		if c.Kind == "reserved_route" {
			reserved++
		}
	}
	if reserved != 2 {
		t.Errorf("reserved_route = %d, harus 2: %+v", reserved, e.api.Hooks.Current().Conflicts)
	}
}

// Tanpa registri plugin (Server.Plugins nil) namespace tetap 404 JSON, tidak panik.
func TestPluginRoutesWithoutRegistry(t *testing.T) {
	e := newEnv(t)
	if code, hdr, _ := e.pluginReq("GET", "/api/plugins/midtrans/ping", nil, nil); code != 404 || !strings.Contains(hdr.Get("Content-Type"), "json") {
		t.Fatalf("%d %v", code, hdr)
	}
	_ = http.StatusOK
}
