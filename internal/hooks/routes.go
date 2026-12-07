package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/records"
)

// MatchRoute mencari endpoint kustom untuk method + path. methodAllowed=false berarti path cocok
// tapi method-nya tidak (→ 405). Parameter :id / {id} diisi ke params.
func (r *Registry) MatchRoute(method, path string) (route Registration, params map[string]string, found, methodAllowed bool) {
	if r == nil {
		return Registration{}, nil, false, false
	}
	for _, reg := range r.Routes() {
		p, ok := matchPath(reg.Path, path)
		if !ok {
			continue
		}
		found = true
		if reg.Method == method || (method == http.MethodHead && reg.Method == http.MethodGet) {
			return reg, p, true, true
		}
	}
	return Registration{}, nil, found, false
}

func matchPath(pattern, path string) (map[string]string, bool) {
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	xs := strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) != len(xs) {
		return nil, false
	}
	params := map[string]string{}
	for i, seg := range ps {
		name := ""
		switch {
		case strings.HasPrefix(seg, ":"):
			name = seg[1:]
		case strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}"):
			name = seg[1 : len(seg)-1]
		}
		if name != "" {
			v, err := url.PathUnescape(xs[i])
			if err != nil || v == "" {
				return nil, false
			}
			params[name] = v
			continue
		}
		if seg != xs[i] {
			return nil, false
		}
	}
	return params, true
}

// RouteRequest data request yang diteruskan ke handler routerAdd.
type RouteRequest struct {
	Route     Registration
	Params    map[string]string
	Method    string
	Path      string
	Query     url.Values
	Header    http.Header
	Body      []byte
	Auth      map[string]any // nil = anonim
	Superuser bool
	// DB dipakai $app.db(); handler dijalankan dalam satu transaksi (COMMIT bila sukses).
	DB records.DB
}

// RouteResponse jawaban handler: Body berupa JSON (dari e.json/return) atau teks (e.string).
type RouteResponse struct {
	Status  int
	Header  http.Header
	JSON    any
	Text    *string
	HasBody bool
}

// ServeRoute menjalankan handler endpoint kustom di dalam transaksi pada pool. Exception JS
// memakai aturan yang sama dengan hook record (ApiError → status-nya, lainnya → 500).
func (rt *Runtime) ServeRoute(ctx context.Context, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}, req RouteRequest) (*RouteResponse, error) {
	var resp *RouteResponse
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		req.DB = tx
		r, err := rt.runRoute(ctx, req)
		resp = r
		return err
	})
	return resp, err
}

func (rt *Runtime) runRoute(ctx context.Context, req RouteRequest) (*RouteResponse, error) {
	reg := rt.Store.Current()
	h := req.Route
	ex, err := rt.newExecution(ctx, reg, []string{h.File}, req.DB)
	if err != nil {
		return nil, rt.toHookError(h, err)
	}
	fns := ex.handlers[h.File]
	if h.Index >= len(fns) {
		return nil, rt.toHookError(h, fmt.Errorf("handler %s#%d tidak ditemukan", h.File, h.Index))
	}
	vm := ex.vm
	stop := rt.guard(ctx, vm)
	defer stop()

	resp := &RouteResponse{Status: http.StatusOK, Header: http.Header{}}
	written := false
	mark := func(status int) {
		if written {
			panic(vm.NewTypeError("respons sudah dikirim"))
		}
		if status < 100 || status > 599 {
			panic(vm.NewTypeError(fmt.Sprintf("status HTTP tidak valid: %d", status)))
		}
		written = true
		resp.Status = status
	}

	e := vm.NewObject()
	request := vm.NewObject()
	_ = request.Set("method", req.Method)
	_ = request.Set("path", req.Path)
	query := map[string]any{}
	for k, v := range req.Query {
		if len(v) > 0 {
			query[k] = v[0]
		}
	}
	_ = request.Set("query", query)
	_ = request.Set("header", func(name string) string { return req.Header.Get(name) })
	_ = request.Set("body", func() goja.Value {
		if len(strings.TrimSpace(string(req.Body))) == 0 {
			return goja.Null()
		}
		var v any
		if err := json.Unmarshal(req.Body, &v); err != nil {
			panic(badRequest(vm, "Body harus JSON yang valid."))
		}
		return vm.ToValue(v)
	})
	_ = request.Set("text", func() string { return string(req.Body) })
	_ = e.Set("request", request)
	_ = e.Set("params", req.Params)
	_ = e.Set("pathParam", func(name string) string { return req.Params[name] })
	if req.Auth != nil {
		_ = e.Set("auth", recordObject(vm, req.Auth))
	} else {
		_ = e.Set("auth", goja.Null())
	}
	_ = e.Set("isSuperuser", req.Superuser)
	_ = e.Set("setHeader", func(name, value string) {
		switch strings.ToLower(name) {
		case "content-length", "transfer-encoding", "connection":
			panic(vm.NewTypeError("header " + name + " diatur server"))
		}
		resp.Header.Set(name, value)
	})
	_ = e.Set("json", func(status int, data goja.Value) {
		mark(status)
		// JSON.stringify (bukan Export): toJSON() objek record dipakai, fungsi dibuang, dan
		// hasilnya sama dengan yang dilihat pengembang di JS.
		raw, err := stringify(vm, data)
		if err != nil {
			panic(vm.NewTypeError("e.json: data tidak bisa diubah menjadi JSON: " + err.Error()))
		}
		resp.JSON, resp.HasBody = json.RawMessage(raw), true
	})
	_ = e.Set("string", func(status int, text string) {
		mark(status)
		resp.Text, resp.HasBody = &text, true
	})
	_ = e.Set("noContent", func(call goja.FunctionCall) goja.Value {
		status := http.StatusNoContent
		if len(call.Arguments) > 0 {
			status = int(call.Argument(0).ToInteger())
		}
		mark(status)
		return goja.Undefined()
	})

	actor := "anon"
	switch {
	case req.Superuser:
		actor = "superuser"
	case req.Auth != nil:
		actor = authActor(req.Auth)
	}
	var ret goja.Value
	err = rt.track(ctx, ex, h, Execution{Target: h.Method + " " + h.Path, Actor: actor}, func() error {
		var err error
		ret, err = fns[h.Index](goja.Undefined(), e)
		return err
	}, true)
	if err != nil {
		return nil, rt.toHookError(h, err)
	}
	if !written {
		if ret == nil || goja.IsUndefined(ret) || goja.IsNull(ret) {
			resp.Status = http.StatusNoContent
		} else {
			raw, err := stringify(ex.vm, ret)
			if err != nil {
				return nil, rt.toHookError(h, err)
			}
			resp.JSON, resp.HasBody = json.RawMessage(raw), true
		}
	}
	return resp, nil
}

func badRequest(vm *goja.Runtime, msg string) *goja.Object {
	ctor, _ := goja.AssertConstructor(vm.Get("BadRequestError"))
	obj, err := ctor(nil, vm.ToValue(msg))
	if err != nil {
		return vm.NewTypeError(msg)
	}
	return obj
}

// RunCron menjalankan handler cronAdd satu kali. e berisi name dan scheduledAt (ISO, UTC).
func (rt *Runtime) RunCron(ctx context.Context, job Registration, scheduledAt time.Time, db records.DB) ([]string, error) {
	reg := rt.Store.Current()
	ex, err := rt.newExecution(ctx, reg, []string{job.File}, db)
	if err != nil {
		return nil, rt.toHookError(job, err)
	}
	fns := ex.handlers[job.File]
	if job.Index >= len(fns) {
		return nil, rt.toHookError(job, fmt.Errorf("handler %s#%d tidak ditemukan", job.File, job.Index))
	}
	stop := rt.guard(ctx, ex.vm)
	defer stop()
	e := ex.vm.NewObject()
	_ = e.Set("name", job.Name)
	_ = e.Set("scheduledAt", scheduledAt.UTC().Format(time.RFC3339))
	actor := metaFrom(ctx).Actor // "superuser" bila dipicu "Jalankan sekarang"
	if actor == "" {
		actor = "cron"
	}
	err = rt.track(ctx, ex, job, Execution{Target: "cron " + job.Name, Actor: actor}, func() error {
		_, err := fns[job.Index](goja.Undefined(), e)
		return err
	}, true)
	if err != nil {
		return ex.output, rt.toHookError(job, err)
	}
	return ex.output, nil
}

// authActor "koleksi:id" pelaku yang login, mis. "users:3f2a…".
func authActor(auth map[string]any) string {
	col, _ := auth["collectionName"].(string)
	if col == "" {
		col = "users"
	}
	id, _ := auth["id"].(string)
	return col + ":" + id
}

// stringify memanggil JSON.stringify milik VM. undefined → null.
func stringify(vm *goja.Runtime, v goja.Value) (string, error) {
	fn, ok := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	if !ok {
		return "", errors.New("JSON.stringify tidak tersedia")
	}
	out, err := fn(goja.Undefined(), v)
	if err != nil {
		return "", err
	}
	if goja.IsUndefined(out) {
		return "null", nil
	}
	return out.String(), nil
}
