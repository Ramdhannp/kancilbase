// Package rules mengubah access rule collection menjadi kondisi SQL berparameter dan
// keputusan akses (PRD 2.3). Rule tidak pernah dievaluasi dengan RLS: hasilnya potongan
// WHERE yang digabung ke query CRUD, dengan semua nilai masuk sebagai parameter.
package rules

import (
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Verdict adalah keputusan yang sudah bisa diambil sebelum menyentuh data.
type Verdict int

const (
	// Conditional: lolos atau tidaknya bergantung pada data baris (SQL harus dijalankan).
	Conditional Verdict = iota
	// Allow: selalu lolos (superuser, @public, atau kondisi yang selalu benar).
	Allow
	// Deny: selalu ditolak, dan login pun tidak mengubahnya (mis. rule kosong).
	Deny
	// NeedsLogin: ditolak hanya karena pemanggil belum login → HTTP 401.
	NeedsLogin
)

func (v Verdict) String() string {
	return [...]string{"conditional", "allow", "deny", "needs_login"}[v]
}

// Request adalah identitas dan input pemanggil yang menjadi nilai @request.*.
type Request struct {
	Superuser bool
	Auth      map[string]any // nil = anonim
	Body      map[string]any
	Query     map[string]string
	Ctx       filter.Context // Now (opsional) diambil dari sini
}

// Result adalah hasil kompilasi satu rule.
type Result struct {
	Verdict Verdict
	// SQL adalah kondisi WHERE untuk alias tabel yang diminta: "TRUE", "FALSE", atau ekspresi
	// berparameter yang argumennya sudah ditambahkan ke Args.
	SQL string
}

// MaxCache membatasi jumlah AST rule yang disimpan.
const MaxCache = 1024

// Engine mengompilasi rule. Parsing (bagian yang mahal) di-cache per teks rule; kompilasi
// ke SQL selalu dilakukan per request karena bergantung pada identitas pemanggil.
type Engine struct {
	Logger *slog.Logger

	mu    sync.RWMutex
	cache map[string]parsed
}

type parsed struct {
	node     filter.Node
	err      error
	usesAuth bool
}

func (e *Engine) logger() *slog.Logger {
	if e.Logger != nil {
		return e.Logger
	}
	return slog.Default()
}

func (e *Engine) parse(src string) parsed {
	e.mu.RLock()
	p, ok := e.cache[src]
	e.mu.RUnlock()
	if ok {
		return p
	}
	n, err := filter.Parse(src)
	p = parsed{node: n, err: err}
	if err == nil {
		filter.Walk(n, func(c filter.Compare) {
			for _, o := range []filter.Operand{c.Left, c.Right} {
				if v, ok := o.(filter.Var); ok && strings.HasPrefix(v.Name, "request.auth.") {
					p.usesAuth = true
				}
			}
		})
	}
	e.mu.Lock()
	if e.cache == nil || len(e.cache) >= MaxCache {
		e.cache = map[string]parsed{} // sederhana: kosongkan saat penuh
	}
	e.cache[src] = p
	e.mu.Unlock()
	return p
}

// Compile mengubah rule (nil = hanya superuser) untuk collection c menjadi kondisi pada
// alias tabel. Argumen ditambahkan ke args; bila hasilnya konstan, args tidak berubah.
// Rule yang tidak valid (mis. merujuk field yang sudah dihapus) selalu menolak.
func (e *Engine) Compile(c *schema.Collection, rule *string, alias string, resolve filter.Resolver, req Request, args *filter.Args) Result {
	if req.Superuser {
		return Result{Verdict: Allow, SQL: "TRUE"}
	}
	if rule == nil {
		return Result{Verdict: Deny, SQL: "FALSE"}
	}
	p := e.parse(*rule)
	if p.err == nil && p.node == nil {
		return Result{Verdict: Deny, SQL: "FALSE"} // hanya spasi = rule kosong
	}
	if p.err != nil {
		e.logger().Warn("rule tidak valid, akses ditolak", "collection", c.Name, "rule", *rule, "err", p.err)
		return Result{Verdict: Deny, SQL: "FALSE"}
	}
	ctx := req.Ctx
	ctx.Auth, ctx.Body, ctx.Query = req.Auth, req.Body, req.Query
	mark := len(args.Values)
	sql, err := filter.Compile(p.node, c, alias, resolve, ctx, filter.Options{AllowHidden: true}, args)
	if err != nil {
		args.Values = args.Values[:mark]
		e.logger().Warn("rule tidak valid, akses ditolak", "collection", c.Name, "rule", *rule, "err", err)
		return Result{Verdict: Deny, SQL: "FALSE"}
	}
	switch sql {
	case "TRUE":
		return Result{Verdict: Allow, SQL: sql}
	case "FALSE":
		// Pre-check gagal. Bila pemanggil anonim dan rule bergantung pada @request.auth,
		// login bisa mengubah hasilnya → 401, bukan 403/404.
		if req.Auth == nil && p.usesAuth {
			return Result{Verdict: NeedsLogin, SQL: sql}
		}
		return Result{Verdict: Deny, SQL: sql}
	}
	return Result{Verdict: Conditional, SQL: sql}
}

// Eval menilai rule terhadap snapshot record di memori (dipakai fan-out realtime). ok=false
// berarti rule di luar cakupan evaluator memori (relasi, json, field hidden, ...) sehingga
// pemanggil harus memakai Compile + query. Hasilnya identik dengan Compile (differential test).
func (e *Engine) Eval(c *schema.Collection, rule *string, req Request, rec map[string]any) (allowed, ok bool) {
	if req.Superuser {
		return true, true
	}
	if rule == nil {
		return false, true
	}
	p := e.parse(*rule)
	if p.err != nil || p.node == nil {
		return false, true // rule rusak/kosong selalu menolak, sama dengan Compile
	}
	ctx := req.Ctx
	ctx.Auth, ctx.Body, ctx.Query = req.Auth, req.Body, req.Query
	res, err := filter.Eval(p.node, c, rec, ctx)
	if err != nil {
		return false, false
	}
	return res, true
}

// HiddenFields nama field hidden milik c yang dibaca langsung oleh rule (bukan lewat relasi), terurut.
// Realtime tidak bisa menilai rule seperti ini: snapshot event tidak pernah memuat field hidden.
func (e *Engine) HiddenFields(c *schema.Collection, rule *string) []string {
	if rule == nil {
		return nil
	}
	p := e.parse(*rule)
	if p.err != nil || p.node == nil {
		return nil
	}
	seen := map[string]bool{}
	filter.Walk(p.node, func(cmp filter.Compare) {
		for _, o := range []filter.Operand{cmp.Left, cmp.Right} {
			f, ok := o.(filter.Field)
			if !ok || len(f.Path) == 0 {
				continue
			}
			if def, ok := c.Field(f.Path[0]); ok && def.Hidden {
				seen[def.Name] = true
			}
		}
	})
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Forget mengosongkan cache AST (mis. setelah banyak rule berubah). Tidak wajib: cache
// dikunci oleh teks rule, jadi rule yang berubah otomatis memakai entri baru.
func (e *Engine) Forget() {
	e.mu.Lock()
	e.cache = nil
	e.mu.Unlock()
}
