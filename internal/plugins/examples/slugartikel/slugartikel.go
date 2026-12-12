// Package slugartikel adalah plugin contoh untuk panduan site/id/reference/plugin-authoring.md. Ia sengaja
// kecil dan tidak memakai tabel sendiri, tetapi memperlihatkan semua bagian plugin: manifest,
// hook before*, endpoint, job terjadwal, dan pengaturan. Tidak dimuat oleh `serve`
// (lihat builtinPlugins()); dipakai sebagai bahan belajar dan dikunci oleh tesnya.
package slugartikel

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

const (
	// Name segmen URL (/api/plugins/slug-artikel/…) dan nama di _plugins.
	Name    = "slug-artikel"
	Version = "0.1.0"

	DefaultMaxLength = 60
	maxJudul         = 500
)

// Options pengaturan yang ditetapkan kode (bukan admin).
type Options struct {
	// Collection yang diberi slug otomatis; bawaan "artikel".
	Collection string
}

type plug struct{ col string }

// New membuat plugin. Semua plugin mengikuti bentuk yang sama: konstruktor yang mengembalikan
// plugins.Plugin, yaitu Manifest() dan Register().
func New(o Options) plugins.Plugin {
	if o.Collection == "" {
		o.Collection = "artikel"
	}
	return &plug{col: o.Collection}
}

// Manifest identitas plugin. Nama harus huruf kecil dan hubung, versi semver; Meta tampil di admin UI.
func (p *plug) Manifest() plugins.Manifest {
	return plugins.Manifest{
		Name:    Name,
		Version: Version,
		Meta: plugins.Meta{
			Title:       "Slug Artikel",
			Description: "Mengisi kolom slug dari judul sebelum record artikel disimpan.",
			Author:      "Contoh",
		},
	}
}

// Register memasang semua kontribusi. Dipanggil sekali saat plugin dimuat; semuanya tetap
// nonaktif sampai admin mengaktifkan plugin. Satu kegagalan membatalkan seluruh pemuatan.
func (p *plug) Register(r *plugins.Registry) error {
	if err := r.Register(Name,
		plugins.Hook{Event: "onRecordBeforeCreate", Collection: p.col, Run: p.fill},
		plugins.Hook{Event: "onRecordBeforeUpdate", Collection: p.col, Run: p.check},
	); err != nil {
		return err
	}
	if err := r.RegisterRoutes(Name,
		plugins.Route{Method: http.MethodGet, Path: "preview", Auth: plugins.AuthPublic, Run: p.preview},
	); err != nil {
		return err
	}
	return r.RegisterJobs(Name,
		plugins.Job{Name: "laporan", Schedule: "@daily", Run: p.report},
	)
}

// ---- pengaturan ----

// maxLength membaca pengaturan max_length: env KANCIL_PLUGIN_SLUG_ARTIKEL_MAX_LENGTH dulu, lalu
// _plugins.config. Kosong = bawaan. Nilai salah adalah salah konfigurasi, bukan salah klien:
// dikembalikan sebagai error biasa (klien menerima 500 generik, detail hanya di log).
func maxLength(ctx context.Context, db records.DB) (int, error) {
	v, ok, err := plugins.Setting(ctx, db, Name, "max_length")
	if err != nil {
		return 0, err
	}
	if !ok {
		return DefaultMaxLength, nil
	}
	n, perr := strconv.Atoi(v)
	if perr != nil || n < 10 || n > 200 {
		return 0, fmt.Errorf("%s: max_length harus angka 10–200", Name)
	}
	return n, nil
}

// ---- logika murni ----

var (
	nonAlnum   = regexp.MustCompile(`[^a-z0-9]+`)
	slugFormat = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// Slugify mengubah judul menjadi slug: huruf kecil, angka, dipisah satu "-", paling banyak max
// karakter. Hasil kosong (mis. judul "???") dikembalikan apa adanya; pemanggil yang menolaknya.
func Slugify(judul string, max int) string {
	s := strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(judul), "-"), "-")
	if len(s) > max {
		s = strings.Trim(s[:max], "-")
	}
	return s
}

// ---- hook ----

// reject menolak dengan status dan pesan yang aman dikirim ke klien. Hanya *records.HookError yang
// sampai ke klien apa adanya; error lain menjadi 500 generik.
func reject(status int, field, msg string) error {
	return &records.HookError{Status: status, Message: msg, Data: map[string]any{"field": field}}
}

// fill (onRecordBeforeCreate): bila slug kosong, isi dari judul. ev.Record boleh diubah; ev.DB
// adalah transaksi request, jadi kegagalan di sini membatalkan penyimpanan record.
func (p *plug) fill(ctx context.Context, ev *records.HookEvent) error {
	if s, _ := ev.Record["slug"].(string); strings.TrimSpace(s) != "" {
		return p.check(ctx, ev) // slug dari klien: hanya diperiksa
	}
	judul, _ := ev.Record["judul"].(string)
	if strings.TrimSpace(judul) == "" {
		return reject(http.StatusUnprocessableEntity, "judul", "judul wajib diisi untuk membuat slug")
	}
	max, err := maxLength(ctx, ev.DB)
	if err != nil {
		return err
	}
	slug := Slugify(judul, max)
	if slug == "" {
		return reject(http.StatusUnprocessableEntity, "judul", "judul harus memuat huruf atau angka")
	}
	ev.Record["slug"] = slug
	return nil
}

// check (onRecordBeforeUpdate): slug tidak dibuat ulang saat judul berubah (URL lama tetap
// berlaku); bila klien mengirim slug, bentuknya diperiksa.
func (p *plug) check(ctx context.Context, ev *records.HookEvent) error {
	s, ok := ev.Record["slug"].(string)
	if !ok {
		return nil
	}
	max, err := maxLength(ctx, ev.DB)
	if err != nil {
		return err
	}
	if !slugFormat.MatchString(s) || len(s) > max {
		return reject(http.StatusUnprocessableEntity, "slug", fmt.Sprintf("slug harus huruf kecil/angka dipisah '-', maksimal %d karakter", max))
	}
	return nil
}

// ---- endpoint ----

// preview (GET /api/plugins/slug-artikel/preview?judul=…): contoh endpoint publik. Kesalahan
// klien dikembalikan sebagai *plugins.Error (4xx); error biasa menjadi 500 generik.
func (p *plug) preview(ctx context.Context, req *plugins.Request) (*plugins.Response, error) {
	judul := req.Query.Get("judul")
	if strings.TrimSpace(judul) == "" || utf8.RuneCountInString(judul) > maxJudul {
		return nil, &plugins.Error{Status: http.StatusBadRequest, Message: fmt.Sprintf("judul wajib diisi, maksimal %d karakter", maxJudul)}
	}
	max, err := maxLength(ctx, req.DB)
	if err != nil {
		return nil, err
	}
	slug := Slugify(judul, max)
	if slug == "" {
		return nil, &plugins.Error{Status: http.StatusUnprocessableEntity, Message: "judul harus memuat huruf atau angka"}
	}
	return plugins.JSONResponse(http.StatusOK, map[string]any{"slug": slug, "max_length": max}), nil
}

// ---- job ----

// report (job "laporan", tiap hari 00:00 UTC): contoh job. job.DB adalah transaksi yang
// di-COMMIT bila handler sukses; job.Log tampil di riwayat job admin; job.Key() dipakai sebagai
// kunci idempotensi bila memanggil layanan luar.
func (p *plug) report(ctx context.Context, job *plugins.JobContext) error {
	max, err := maxLength(ctx, job.DB)
	if err != nil {
		return err
	}
	job.Log("slug-artikel aktif untuk collection", p.col, "dengan max_length", max, "kunci", job.Key())
	return nil
}
