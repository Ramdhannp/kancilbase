// Package plugins memuat registri plugin di dalam binary. Plugin mendaftarkan kontribusinya
// (hook record, nanti route dan pengaturan) lewat Registry; kode plugin berjalan di proses yang
// sama, sedangkan status aktif dan konfigurasinya disimpan di tabel _plugins.
package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// AllCollections adalah nilai Hook.Collection yang berarti semua collection.
const AllCollections = "*"

// Events adalah event hook record yang dikenal, sama dengan hook JS di kb_hooks/.
var Events = []string{
	"onRecordBeforeCreate",
	"onRecordAfterCreate",
	"onRecordBeforeUpdate",
	"onRecordAfterUpdate",
	"onRecordBeforeDelete",
	"onRecordAfterDelete",
}

var nameFormat = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// DefaultTimeout batas waktu satu handler hook plugin, sama dengan hook JS.
const DefaultTimeout = 5 * time.Second

// Handler adalah isi sebuah hook. Pada event before*, ev.Record boleh diubah dan ev.DB adalah
// transaksi request; error membatalkan operasi. Pada event after*, error hanya dicatat.
type Handler func(ctx context.Context, ev *records.HookEvent) error

// Hook satu kontribusi hook milik sebuah plugin.
type Hook struct {
	// Event salah satu dari Events.
	Event string
	// Collection nama collection, atau AllCollections.
	Collection string
	// Order menentukan urutan di dalam rantai: lebih kecil lebih dulu; sama = urutan pendaftaran.
	Order int
	Run   Handler
}

// Before apakah hook ini berjalan sebelum operasi (di dalam transaksi).
func (h Hook) Before() bool { return strings.HasPrefix(h.Event, "onRecordBefore") }

type entry struct {
	Hook
	plugin string
	seq    uint64
}

type plugin struct {
	enabled bool
	meta    Meta
	// version diisi Load; kosong = didaftarkan langsung dan tidak dikelola Loader.
	version string
	// settings skema pengaturan dari Manifest.Settings.
	settings []SettingSpec
}

// Registry mencatat plugin dan hook yang mereka daftarkan. Aman dipakai bersamaan. Memenuhi
// records.HookRunner: hook hanya berjalan untuk plugin yang aktif.
type Registry struct {
	Logger *slog.Logger
	// Timeout batas waktu satu handler (0 = DefaultTimeout; negatif = tanpa batas). Dipasang sebagai
	// deadline context: handler wajib meneruskan ctx ke query/HTTP supaya benar-benar berhenti.
	Timeout time.Duration

	mu      sync.RWMutex
	plugins map[string]*plugin
	hooks   []entry
	routes  []routeEntry
	jobs    []jobEntry
	seq     uint64
}

var _ records.HookRunner = (*Registry)(nil)

// NewRegistry membuat registri kosong.
func NewRegistry() *Registry {
	return &Registry{plugins: map[string]*plugin{}}
}

func (r *Registry) timeout() time.Duration {
	if r.Timeout == 0 {
		return DefaultTimeout
	}
	return r.Timeout
}

func (r *Registry) logger() *slog.Logger {
	if r.Logger != nil {
		return r.Logger
	}
	return slog.Default()
}

func validEvent(event string) bool {
	for _, e := range Events {
		if e == event {
			return true
		}
	}
	return false
}

// Register mendaftarkan hook sebuah plugin. Plugin baru dicatat dalam keadaan nonaktif (sama
// dengan default _plugins.enabled); memanggil Register lagi untuk plugin yang sama menambah hook
// tanpa mengubah status aktifnya. Bila satu hook tidak valid, tidak ada hook yang terdaftar.
func (r *Registry) Register(name string, hooks ...Hook) error {
	if !nameFormat.MatchString(name) || len(name) > 40 {
		return fmt.Errorf("nama plugin %q tidak valid", name)
	}
	for i, h := range hooks {
		if !validEvent(h.Event) {
			return fmt.Errorf("plugin %s hook #%d: event %q tidak dikenal", name, i, h.Event)
		}
		if h.Collection == "" {
			return fmt.Errorf("plugin %s hook #%d (%s): collection wajib diisi (atau %q)", name, i, h.Event, AllCollections)
		}
		if h.Run == nil {
			return fmt.Errorf("plugin %s hook #%d (%s): handler kosong", name, i, h.Event)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.plugins == nil {
		r.plugins = map[string]*plugin{}
	}
	if r.plugins[name] == nil {
		r.plugins[name] = &plugin{}
	}
	for _, h := range hooks {
		r.seq++
		r.hooks = append(r.hooks, entry{Hook: h, plugin: name, seq: r.seq})
	}
	return nil
}

// Unregister mencopot plugin beserta semua hook, endpoint, dan job-nya. Tidak ada plugin dengan nama itu = no-op.
func (r *Registry) Unregister(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.plugins, name)
	kept := r.hooks[:0]
	for _, e := range r.hooks {
		if e.plugin != name {
			kept = append(kept, e)
		}
	}
	r.hooks = kept
	keptRoutes := r.routes[:0]
	for _, e := range r.routes {
		if e.plugin != name {
			keptRoutes = append(keptRoutes, e)
		}
	}
	r.routes = keptRoutes
	keptJobs := r.jobs[:0]
	for _, e := range r.jobs {
		if e.plugin != name {
			keptJobs = append(keptJobs, e)
		}
	}
	r.jobs = keptJobs
}

// SetEnabled mengaktifkan atau menonaktifkan plugin terdaftar; false bila plugin tidak dikenal.
// Berlaku untuk eksekusi berikutnya; hook yang sedang berjalan tidak dihentikan.
func (r *Registry) SetEnabled(name string, enabled bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.plugins[name]
	if p == nil {
		return false
	}
	p.enabled = enabled
	return true
}

// Enabled apakah plugin terdaftar dan aktif.
func (r *Registry) Enabled(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p := r.plugins[name]
	return p != nil && p.enabled
}

// Names nama plugin terdaftar, terurut.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.plugins))
	for n := range r.plugins {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Info ringkasan satu kontribusi hook untuk admin UI.
type Info struct {
	Plugin     string `json:"plugin"`
	Event      string `json:"event"`
	Collection string `json:"collection"`
	Order      int    `json:"order"`
	Enabled    bool   `json:"enabled"`
}

// List semua hook terdaftar (termasuk milik plugin nonaktif), dalam urutan eksekusi per event.
func (r *Registry) List() []Info {
	r.mu.RLock()
	defer r.mu.RUnlock()
	es := append([]entry(nil), r.hooks...)
	sortEntries(es)
	out := make([]Info, 0, len(es))
	for _, e := range es {
		out = append(out, Info{Plugin: e.plugin, Event: e.Event, Collection: e.Collection, Order: e.Order, Enabled: r.plugins[e.plugin].enabled})
	}
	return out
}

func sortEntries(es []entry) {
	rank := map[string]int{}
	for i, e := range Events {
		rank[e] = i
	}
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i], es[j]
		if rank[a.Event] != rank[b.Event] {
			return rank[a.Event] < rank[b.Event]
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.seq < b.seq
	})
}

// chain hook aktif untuk satu event + collection, terurut (Order, lalu urutan pendaftaran).
func (r *Registry) chain(event, collection string) []entry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []entry
	for _, e := range r.hooks {
		if e.Event == event && (e.Collection == collection || e.Collection == AllCollections) && r.plugins[e.plugin].enabled {
			out = append(out, e)
		}
	}
	sortEntries(out)
	return out
}

// HasHooks apakah ada hook aktif untuk event + collection.
func (r *Registry) HasHooks(event, collection string) bool {
	if r == nil {
		return false
	}
	return len(r.chain(event, collection)) > 0
}

// call menjalankan satu handler; panic diubah menjadi error supaya satu plugin rusak tidak
// menjatuhkan server.
func (r *Registry) call(ctx context.Context, e entry, ev *records.HookEvent) (err error) {
	if d := r.timeout(); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
		if err == nil && ctx.Err() == context.DeadlineExceeded {
			// Handler yang mengabaikan ctx dan selesai terlambat tetap dianggap gagal untuk before*:
			// hasilnya tidak boleh dipakai bila batas waktu sudah lewat.
			err = fmt.Errorf("melebihi batas waktu %s", r.timeout())
		}
	}()
	return e.Run(ctx, ev)
}

// RunBefore menjalankan hook before* berurutan; error pertama menghentikan rantai dan
// membatalkan operasi. *records.HookError diteruskan apa adanya (status dan pesan untuk klien);
// error lain dan panic menjadi 500 tanpa detail untuk klien.
func (r *Registry) RunBefore(ctx context.Context, ev *records.HookEvent) error {
	if r == nil {
		return nil
	}
	event := ev.Action.BeforeEvent()
	for _, e := range r.chain(event, ev.Collection.Name) {
		err := r.call(ctx, e, ev)
		if err == nil {
			continue
		}
		var he *records.HookError
		if errors.As(err, &he) {
			if he.File == "" {
				he.File = "plugin:" + e.plugin
			}
			return he
		}
		// Error plugin sering memuat respons penyedia; token/kunci disamarkan sebelum masuk log.
		cause := hooks.RedactText(err.Error())
		r.logger().Error("hook plugin gagal", "plugin", e.plugin, "event", event, "collection", ev.Collection.Name, "err", cause)
		return &records.HookError{Status: 500, Message: "hook plugin " + e.plugin + " gagal", File: "plugin:" + e.plugin, Cause: cause}
	}
	return nil
}

// RunAfter menjalankan hook after* berurutan. Satu hook yang gagal atau panik hanya dicatat;
// hook berikutnya tetap berjalan.
func (r *Registry) RunAfter(ctx context.Context, ev *records.HookEvent) {
	if r == nil {
		return
	}
	event := ev.Action.AfterEvent()
	for _, e := range r.chain(event, ev.Collection.Name) {
		if err := r.call(ctx, e, ev); err != nil {
			r.logger().Error("hook plugin after gagal", "plugin", e.plugin, "event", event, "collection", ev.Collection.Name, "err", hooks.RedactText(err.Error()))
		}
	}
}

// Chain menggabungkan beberapa HookRunner (mis. plugin lalu JS hooks) menjadi satu. Runner nil
// dilewati. before* berjalan berurutan dan berhenti di error pertama; after* semuanya dijalankan.
func Chain(runners ...records.HookRunner) records.HookRunner {
	var rs []records.HookRunner
	for _, r := range runners {
		if r != nil {
			rs = append(rs, r)
		}
	}
	if len(rs) == 1 {
		return rs[0]
	}
	return chained(rs)
}

type chained []records.HookRunner

func (c chained) HasHooks(event, collection string) bool {
	for _, r := range c {
		if r.HasHooks(event, collection) {
			return true
		}
	}
	return false
}

func (c chained) RunBefore(ctx context.Context, ev *records.HookEvent) error {
	event := ev.Action.BeforeEvent()
	for _, r := range c {
		if !r.HasHooks(event, ev.Collection.Name) {
			continue
		}
		if err := r.RunBefore(ctx, ev); err != nil {
			return err
		}
	}
	return nil
}

func (c chained) RunAfter(ctx context.Context, ev *records.HookEvent) {
	event := ev.Action.AfterEvent()
	for _, r := range c {
		if r.HasHooks(event, ev.Collection.Name) {
			r.RunAfter(ctx, ev)
		}
	}
}
