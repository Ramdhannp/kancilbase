package plugins

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// PathPrefix adalah awalan URL semua endpoint plugin: /api/plugins/<nama-plugin>/<path route>.
const PathPrefix = "/api/plugins/"

// Akses sebuah endpoint plugin. Nilainya sama dengan route kustom JS.
const (
	AuthPublic    = hooks.RouteAuthPublic    // siapa saja, termasuk callback dari penyedia pembayaran
	AuthUser      = hooks.RouteAuthUser      // harus login (pengguna atau superuser)
	AuthSuperuser = hooks.RouteAuthSuperuser // hanya superuser
)

var routeMethods = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true,
}

var (
	literalSeg = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]*$`)
	paramName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
)

const maxRoutePath = 200

// Request satu request ke endpoint plugin.
type Request struct {
	Method string
	// Path relatif terhadap /api/plugins/<plugin>/ (tanpa garis miring di ujung).
	Path   string
	Params map[string]string
	Query  url.Values
	Header http.Header
	// Body mentah (maks. 1 MiB): callback bertanda tangan diverifikasi terhadap byte aslinya.
	Body []byte
	// Auth record pengguna yang login (nil = anonim atau superuser); Superuser pemanggil superuser.
	Auth      map[string]any
	Superuser bool
	// DB adalah pool database aplikasi.
	DB records.DB
	// RemoteIP alamat IP klien dari clientip.From (X-Forwarded-For hanya dipercaya dari proxy tepercaya,
	// KANCIL_TRUSTED_PROXIES); kunci pembatas laju.
	RemoteIP string
	// Env mode server: "dev" atau "production". Kosong (mis. tes) diperlakukan seperti production.
	Env string
	// Records akses ke record aplikasi (rule view pemanggil, update sistem); nil bila tidak tersedia.
	Records RecordAccess
}

// Response balasan sebuah endpoint plugin. Status 0 berarti 200 (204 bila tanpa isi). Isi:
// JSON bila JSON != nil, selain itu Raw bila ada, selain itu kosong.
type Response struct {
	Status int
	Header http.Header
	JSON   any
	Raw    []byte
}

// JSONResponse membalas dengan JSON.
func JSONResponse(status int, v any) *Response { return &Response{Status: status, JSON: v} }

// TextResponse membalas dengan teks biasa.
func TextResponse(status int, s string) *Response {
	return &Response{Status: status, Header: http.Header{"Content-Type": {"text/plain; charset=utf-8"}}, Raw: []byte(s)}
}

// Error dikembalikan handler untuk menolak dengan status dan pesan yang aman dikirim ke klien
// (4xx). Error biasa, panic, dan status 5xx menjadi 500 generik; detailnya hanya di log.
type Error struct {
	Status  int
	Message string
	Data    map[string]any
	// RetryAfter (detik, > 0) dikirim sebagai header Retry-After; untuk 429/503.
	RetryAfter int
	// Expose meneruskan juga status 5xx apa adanya (mis. 503 "belum dikonfigurasi"). Hanya untuk
	// pesan yang sengaja ditulis aman untuk klien; tanpa ini 5xx selalu menjadi 500 generik.
	Expose bool
}

func (e *Error) Error() string { return fmt.Sprintf("plugin: %d %s", e.Status, e.Message) }

// RouteHandler isi sebuah endpoint.
type RouteHandler func(ctx context.Context, req *Request) (*Response, error)

// Route satu endpoint milik plugin.
type Route struct {
	// Method salah satu GET, POST, PUT, PATCH, DELETE.
	Method string
	// Path relatif, mis. "checkout", "orders/:id", "callback". Segmen literal huruf, angka, titik,
	// garis bawah, tilde, hubung; parameter ditulis :nama atau {nama}.
	Path string
	// Auth wajib diisi eksplisit (AuthPublic, AuthUser, AuthSuperuser).
	Auth hooks.RouteAuth
	Run  RouteHandler
}

type routeEntry struct {
	Route
	plugin string
	segs   []string // dinormalisasi: literal apa adanya, parameter ":"+nama
	params int
	seq    uint64
}

func (e routeEntry) key() string { return e.Method + " " + e.plugin + "/" + normalized(e.segs) }

func normalized(segs []string) string {
	out := make([]string, len(segs))
	for i, s := range segs {
		if strings.HasPrefix(s, ":") {
			out[i] = ":"
		} else {
			out[i] = s
		}
	}
	return strings.Join(out, "/")
}

func parseRoutePath(p string) ([]string, error) {
	if p == "" || len(p) > maxRoutePath || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return nil, fmt.Errorf("path %q harus relatif, tidak kosong, tanpa garis miring di ujung, maks. %d karakter", p, maxRoutePath)
	}
	segs := strings.Split(p, "/")
	seen := map[string]bool{}
	for i, s := range segs {
		name := ""
		switch {
		case strings.HasPrefix(s, ":"):
			name = s[1:]
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"):
			name = s[1 : len(s)-1]
		}
		if strings.HasPrefix(s, ":") || strings.HasPrefix(s, "{") || strings.HasSuffix(s, "}") {
			if !paramName.MatchString(name) {
				return nil, fmt.Errorf("path %q: nama parameter %q tidak valid", p, s)
			}
			if seen[name] {
				return nil, fmt.Errorf("path %q: parameter %q dipakai dua kali", p, name)
			}
			seen[name] = true
			segs[i] = ":" + name
			continue
		}
		if !literalSeg.MatchString(s) || s == "." || s == ".." {
			return nil, fmt.Errorf("path %q: segmen %q tidak valid", p, s)
		}
	}
	return segs, nil
}

// RegisterRoutes mendaftarkan endpoint plugin di /api/plugins/<name>/<path>. Semua-atau-tidak:
// satu route tidak valid, atau method+path yang sama (parameter dianggap setara, juga antar
// pemanggilan), membatalkan semuanya. Plugin yang belum dikenal dibuat nonaktif; endpoint plugin
// nonaktif dijawab 404, sama seperti plugin yang tidak ada.
func (r *Registry) RegisterRoutes(name string, routes ...Route) error {
	if !nameFormat.MatchString(name) || len(name) > 40 {
		return fmt.Errorf("nama plugin %q tidak valid", name)
	}
	entries := make([]routeEntry, 0, len(routes))
	batch := map[string]bool{}
	for i, rt := range routes {
		if !routeMethods[rt.Method] {
			return fmt.Errorf("plugin %s route #%d: method %q tidak didukung", name, i, rt.Method)
		}
		switch rt.Auth {
		case AuthPublic, AuthUser, AuthSuperuser:
		default:
			return fmt.Errorf("plugin %s route #%d (%s %s): auth wajib diisi (public, auth, atau superuser)", name, i, rt.Method, rt.Path)
		}
		if rt.Run == nil {
			return fmt.Errorf("plugin %s route #%d (%s %s): handler kosong", name, i, rt.Method, rt.Path)
		}
		segs, err := parseRoutePath(rt.Path)
		if err != nil {
			return fmt.Errorf("plugin %s route #%d: %w", name, i, err)
		}
		e := routeEntry{Route: rt, plugin: name, segs: segs}
		for _, s := range segs {
			if strings.HasPrefix(s, ":") {
				e.params++
			}
		}
		if batch[e.key()] {
			return fmt.Errorf("plugin %s: %s %s didaftarkan dua kali", name, rt.Method, rt.Path)
		}
		batch[e.key()] = true
		entries = append(entries, e)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range entries {
		for _, old := range r.routes {
			if old.key() == e.key() {
				return fmt.Errorf("plugin %s: %s %s sudah terdaftar", name, e.Method, e.Path)
			}
		}
	}
	if r.plugins == nil {
		r.plugins = map[string]*plugin{}
	}
	if r.plugins[name] == nil {
		r.plugins[name] = &plugin{}
	}
	for _, e := range entries {
		r.seq++
		e.seq = r.seq
		r.routes = append(r.routes, e)
	}
	return nil
}

// RouteInfo ringkasan satu endpoint untuk admin UI.
type RouteInfo struct {
	Plugin  string          `json:"plugin"`
	Method  string          `json:"method"`
	Path    string          `json:"path"` // lengkap: /api/plugins/<plugin>/<path>
	Auth    hooks.RouteAuth `json:"auth"`
	Enabled bool            `json:"enabled"`
}

// Routes semua endpoint terdaftar (termasuk milik plugin nonaktif), terurut plugin, path, method.
func (r *Registry) Routes() []RouteInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]RouteInfo, 0, len(r.routes))
	for _, e := range r.routes {
		out = append(out, RouteInfo{
			Plugin: e.plugin, Method: e.Method, Path: PathPrefix + e.plugin + "/" + strings.Join(e.segs, "/"),
			Auth: e.Auth, Enabled: r.plugins[e.plugin].enabled,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Plugin != out[j].Plugin {
			return out[i].Plugin < out[j].Plugin
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// Match mencari endpoint plugin aktif untuk method dan path sisa (setelah /api/plugins/<plugin>/).
// found=false: plugin tidak ada, nonaktif, atau tidak ada path yang cocok (semuanya 404 agar
// plugin terpasang tidak bocor). found=true, allowed=false: path cocok tapi method tidak (405);
// allow berisi method yang didukung path itu. Segmen literal lebih diutamakan daripada parameter;
// sama kuat = urutan pendaftaran. HEAD dilayani route GET. rawPath adalah path ter-escape
// (url.URL.EscapedPath) supaya %2F tetap berada di dalam satu parameter.
func (r *Registry) Match(method, pluginName, rawPath string) (route Route, params map[string]string, found, allowed bool, allow []string) {
	if r == nil {
		return Route{}, nil, false, false, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if p := r.plugins[pluginName]; p == nil || !p.enabled {
		return Route{}, nil, false, false, nil
	}
	rawSegs := strings.Split(rawPath, "/")
	if rawPath == "" {
		return Route{}, nil, false, false, nil
	}
	var cands []routeEntry
	for _, e := range r.routes {
		if e.plugin == pluginName && len(e.segs) == len(rawSegs) {
			cands = append(cands, e)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].params != cands[j].params {
			return cands[i].params < cands[j].params
		}
		return cands[i].seq < cands[j].seq
	})
	allowSet := map[string]bool{}
	for _, e := range cands {
		p, ok := matchSegs(e.segs, rawSegs)
		if !ok {
			continue
		}
		found = true
		allowSet[e.Method] = true
		if e.Method == method || (method == http.MethodHead && e.Method == http.MethodGet) {
			if !allowed {
				route, params, allowed = e.Route, p, true
			}
		}
	}
	if found && !allowed {
		for m := range allowSet {
			allow = append(allow, m)
		}
		sort.Strings(allow)
	}
	return route, params, found, allowed, allow
}

func matchSegs(pattern, raw []string) (map[string]string, bool) {
	params := map[string]string{}
	for i, seg := range pattern {
		if strings.HasPrefix(seg, ":") {
			v, err := url.PathUnescape(raw[i])
			if err != nil || v == "" {
				return nil, false
			}
			params[seg[1:]] = v
			continue
		}
		if v, err := url.PathUnescape(raw[i]); err != nil || v != seg {
			return nil, false
		}
	}
	return params, true
}

// Serve menjalankan handler sebuah route dengan batas waktu registri dan perlindungan panic.
// Error bertipe *Error diteruskan apa adanya; error lain dan panic menjadi *Error 500 generik
// dengan detail (tersamarkan) hanya di log.
func (r *Registry) Serve(ctx context.Context, name string, rt Route, req *Request) (resp *Response, err error) {
	if d := r.timeout(); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	fail := func(cause string) (*Response, error) {
		cause = hooks.RedactText(cause)
		r.logger().Error("endpoint plugin gagal", "plugin", name, "method", req.Method, "path", req.Path, "err", cause)
		return nil, &Error{Status: http.StatusInternalServerError, Message: "Terjadi kesalahan di plugin " + name + "."}
	}
	defer func() {
		if p := recover(); p != nil {
			resp, err = fail(fmt.Sprintf("panic: %v\n%s", p, debug.Stack()))
		}
	}()
	resp, err = rt.Run(ctx, req)
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) && (pe.Status >= 400 && pe.Status < 500 || pe.Expose && pe.Status >= 500 && pe.Status < 600) {
			return nil, pe
		}
		return fail(err.Error())
	}
	if ctx.Err() == context.DeadlineExceeded {
		return fail("melebihi batas waktu " + r.timeout().String())
	}
	return resp, nil
}
