// Package hooks memuat file JavaScript/TypeScript di folder kb_hooks/ dan mencatat semua hook
// yang didaftarkan: hook record (onRecordBefore*/After*), endpoint kustom (routerAdd) dan job
// terjadwal (cronAdd). File yang gagal dimuat tidak menghentikan file lain.
package hooks

import (
	"sort"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// DefaultDir adalah folder hooks relatif terhadap direktori kerja server.
const DefaultDir = "kb_hooks"

// Kind jenis pendaftaran hook.
type Kind string

const (
	KindRecord Kind = "record"
	KindRoute  Kind = "route"
	KindCron   Kind = "cron"
)

// RecordEvents adalah event hook record yang dikenal, dalam urutan siklus request.
var RecordEvents = []string{
	"onRecordBeforeCreate",
	"onRecordAfterCreate",
	"onRecordBeforeUpdate",
	"onRecordAfterUpdate",
	"onRecordBeforeDelete",
	"onRecordAfterDelete",
}

// RouteAuth middleware akses sebuah endpoint kustom.
type RouteAuth string

const (
	RouteAuthPublic    RouteAuth = "public"
	RouteAuthUser      RouteAuth = "auth"
	RouteAuthSuperuser RouteAuth = "superuser"
)

// Registration satu pemanggilan onRecord*/routerAdd/cronAdd di sebuah file.
type Registration struct {
	Kind       Kind      `json:"kind"`
	Event      string    `json:"event,omitempty"`
	Collection string    `json:"collection,omitempty"`
	Method     string    `json:"method,omitempty"`
	Path       string    `json:"path,omitempty"`
	Auth       RouteAuth `json:"auth,omitempty"`
	Name       string    `json:"name,omitempty"`
	Schedule   string    `json:"schedule,omitempty"`
	// ScheduleError jadwal cron tidak valid: job tidak pernah dijalankan, file tetap dimuat.
	ScheduleError string `json:"scheduleError,omitempty"`
	File          string `json:"file"`
	Line          int    `json:"line"`
	// Index urutan pendaftaran di file (0, 1, ...); dipakai runtime untuk menemukan handler-nya.
	Index int `json:"-"`
}

// LoadError posisi kesalahan kompilasi/eksekusi saat file dimuat.
type LoadError struct {
	Message string `json:"message"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
}

// FileStatus hasil memuat satu file.
type FileStatus struct {
	Path          string         `json:"path"`
	Language      string         `json:"language"`
	Status        string         `json:"status"` // loaded | error
	Error         *LoadError     `json:"error,omitempty"`
	LoadedAt      time.Time      `json:"loadedAt"`
	SizeBytes     int            `json:"sizeBytes"`
	Registrations []Registration `json:"registrations"`
}

// Conflict masalah lintas file yang tidak membuat file gagal dimuat, tapi perlu terlihat di admin UI.
type Conflict struct {
	Kind    string   `json:"kind"` // duplicate_route | reserved_route | duplicate_cron | reserved_cron
	Message string   `json:"message"`
	Files   []string `json:"files"`
	Key     string   `json:"key"`
}

// Registry hasil memuat seluruh folder hooks. Nilainya tidak berubah setelah dibuat; hot reload
// membuat Registry baru lalu menukarnya secara atomik.
type Registry struct {
	Dir       string       `json:"dir"`
	LoadedAt  time.Time    `json:"loadedAt"`
	Files     []FileStatus `json:"files"`
	Conflicts []Conflict   `json:"conflicts"`

	programs map[string]*goja.Program
}

// Program mengembalikan program terkompilasi sebuah file yang berhasil dimuat (untuk pool VM runtime).
func (r *Registry) Program(path string) *goja.Program {
	if r == nil {
		return nil
	}
	return r.programs[path]
}

// LoadedFiles path file yang berhasil dimuat, terurut sesuai urutan muat.
func (r *Registry) LoadedFiles() []string {
	var out []string
	for _, f := range r.Files {
		if f.Status == "loaded" {
			out = append(out, f.Path)
		}
	}
	return out
}

// all mengembalikan semua pendaftaran dari file yang berhasil dimuat, dalam urutan muat.
func (r *Registry) all() []Registration {
	var out []Registration
	for _, f := range r.Files {
		if f.Status == "loaded" {
			out = append(out, f.Registrations...)
		}
	}
	return out
}

// RecordHooks rantai hook untuk satu event + collection: urut path file, lalu urutan di dalam file.
// Collection "*" berarti semua collection.
func (r *Registry) RecordHooks(event, collection string) []Registration {
	var out []Registration
	for _, reg := range r.all() {
		if reg.Kind == KindRecord && reg.Event == event && (reg.Collection == collection || reg.Collection == "*") {
			out = append(out, reg)
		}
	}
	return out
}

// Routes endpoint kustom yang aktif. Bila dua file mendaftarkan method+path yang sama, yang dimuat
// lebih dulu menang dan sisanya dilaporkan sebagai konflik.
func (r *Registry) Routes() []Registration {
	seen := map[string]bool{}
	var out []Registration
	for _, reg := range r.all() {
		if reg.Kind != KindRoute || isReserved(reg.Path) {
			continue
		}
		key := reg.Method + " " + normalizePath(reg.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, reg)
	}
	return out
}

// PluginJobPrefix awalan nama job cron milik plugin ("plugin:<plugin>/<job>"). Nama job JS dengan
// awalan ini dicadangkan: job diabaikan dan dilaporkan sebagai konflik reserved_cron, supaya riwayat
// dan kunci _cron_runs tidak bisa bentrok dengan job plugin.
const PluginJobPrefix = "plugin:"

// CronJobs job terjadwal yang aktif (nama unik; pendaftaran pertama menang).
func (r *Registry) CronJobs() []Registration {
	seen := map[string]bool{}
	var out []Registration
	for _, reg := range r.all() {
		if reg.Kind != KindCron || seen[reg.Name] || strings.HasPrefix(reg.Name, PluginJobPrefix) {
			continue
		}
		seen[reg.Name] = true
		out = append(out, reg)
	}
	return out
}

// ReservedPrefixes path bawaan yang tidak boleh ditimpa endpoint kustom.
var ReservedPrefixes = []string{"/api/collections", "/api/admin", "/api/realtime", "/api/files", "/api/health", "/api/metrics", "/api/plugins", "/_/"}

func isReserved(path string) bool {
	p := normalizePath(path)
	for _, pre := range ReservedPrefixes {
		pre = strings.TrimSuffix(pre, "/")
		if p == pre || strings.HasPrefix(p, pre+"/") {
			return true
		}
	}
	return false
}

// normalizePath menyamakan bentuk path untuk deteksi duplikat: parameter :id dan {id} dianggap sama.
func normalizePath(p string) string {
	p = "/" + strings.Trim(p, "/")
	parts := strings.Split(p, "/")
	for i, s := range parts {
		if strings.HasPrefix(s, ":") || (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) {
			parts[i] = ":param"
		}
	}
	return strings.Join(parts, "/")
}

func detectConflicts(files []FileStatus) []Conflict {
	var out []Conflict
	routes := map[string][]string{}
	var routeOrder []string
	crons := map[string][]string{}
	var cronOrder []string
	for _, f := range files {
		if f.Status != "loaded" {
			continue
		}
		for _, reg := range f.Registrations {
			switch reg.Kind {
			case KindRoute:
				if isReserved(reg.Path) {
					out = append(out, Conflict{
						Kind:    "reserved_route",
						Key:     reg.Method + " " + reg.Path,
						Files:   []string{f.Path},
						Message: reg.Method + " " + reg.Path + " memakai path bawaan KancilBase; endpoint ini diabaikan.",
					})
					continue
				}
				key := reg.Method + " " + normalizePath(reg.Path)
				if _, ok := routes[key]; !ok {
					routeOrder = append(routeOrder, key)
				}
				routes[key] = append(routes[key], f.Path)
			case KindCron:
				if strings.HasPrefix(reg.Name, PluginJobPrefix) {
					out = append(out, Conflict{
						Kind: "reserved_cron", Key: reg.Name, Files: []string{f.Path},
						Message: "Nama job cron " + reg.Name + " memakai awalan " + PluginJobPrefix + " yang dicadangkan untuk plugin; job ini diabaikan.",
					})
					continue
				}
				if _, ok := crons[reg.Name]; !ok {
					cronOrder = append(cronOrder, reg.Name)
				}
				crons[reg.Name] = append(crons[reg.Name], f.Path)
			}
		}
	}
	for _, key := range routeOrder {
		if fs := routes[key]; len(fs) > 1 {
			out = append(out, Conflict{Kind: "duplicate_route", Key: key, Files: fs, Message: key + " didaftarkan lebih dari sekali; yang dipakai dari " + fs[0] + "."})
		}
	}
	for _, name := range cronOrder {
		if fs := crons[name]; len(fs) > 1 {
			out = append(out, Conflict{Kind: "duplicate_cron", Key: name, Files: fs, Message: "Job cron " + name + " didaftarkan lebih dari sekali; yang dipakai dari " + fs[0] + "."})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}
