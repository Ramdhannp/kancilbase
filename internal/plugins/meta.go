package plugins

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Batas panjang metadata: ditampilkan apa adanya di admin UI.
const (
	maxTitleLen       = 80
	maxDescriptionLen = 500
	maxAuthorLen      = 80
)

// Meta keterangan plugin untuk admin UI. Ditulis kode plugin saat mendaftar; tidak disimpan di
// _plugins (kode ada di binary, jadi keterangannya ikut versi binary).
type Meta struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Author      string `json:"author"`
	// Official plugin bawaan Kancil, bukan komunitas.
	Official bool `json:"official"`
}

func (m Meta) validate() error {
	for _, f := range []struct {
		name, val string
		max       int
	}{{"title", m.Title, maxTitleLen}, {"description", m.Description, maxDescriptionLen}, {"author", m.Author, maxAuthorLen}} {
		if utf8.RuneCountInString(f.val) > f.max {
			return fmt.Errorf("%s maksimal %d karakter", f.name, f.max)
		}
		if strings.ContainsFunc(f.val, func(r rune) bool { return r < 0x20 && r != '\n' || r == 0x7f }) {
			return fmt.Errorf("%s tidak boleh memuat karakter kontrol", f.name)
		}
	}
	if strings.TrimSpace(m.Title) == "" {
		return fmt.Errorf("title wajib diisi")
	}
	return nil
}

// Describe memasang keterangan plugin yang sudah terdaftar (lewat Register, RegisterRoutes, atau
// RegisterJobs). Plugin tak dikenal atau keterangan tidak valid ditolak tanpa mengubah apa pun.
func (r *Registry) Describe(name string, m Meta) error {
	if err := m.validate(); err != nil {
		return fmt.Errorf("plugin %s: %w", name, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.plugins[name]
	if p == nil {
		return fmt.Errorf("plugin %q belum terdaftar", name)
	}
	p.meta = m
	return nil
}

// Meta keterangan plugin; ok=false bila plugin tidak terdaftar.
func (r *Registry) Meta(name string) (Meta, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p := r.plugins[name]
	if p == nil {
		return Meta{}, false
	}
	return p.meta, true
}
