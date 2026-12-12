// Package schema berisi model collection/field, validasinya, dan generator DDL.
// Bentuk JSON-nya sama dengan yang dipakai admin UI.
package schema

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Tipe collection.
const (
	TypeBase = "base"
	TypeAuth = "auth"
	TypeView = "view"
)

// Tipe field.
const (
	FieldText     = "text"
	FieldNumber   = "number"
	FieldBool     = "bool"
	FieldDate     = "date"
	FieldJSON     = "json"
	FieldRelation = "relation"
	FieldFile     = "file"
	FieldSelect   = "select"
)

// Field adalah definisi satu kolom; disimpan di _collections.fields.
type Field struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Required   bool     `json:"required,omitempty"`
	Hidden     bool     `json:"hidden,omitempty"`
	System     bool     `json:"system,omitempty"`
	RelationTo string   `json:"relationTo,omitempty"`
	Options    []string `json:"options,omitempty"`
	MaxSizeMB  float64  `json:"maxSizeMB,omitempty"`
	MimeTypes  []string `json:"mimeTypes,omitempty"`
	// Public (hanya field file): berkas yang sudah terpasang boleh diunduh tanpa token (GET /api/files/{id}),
	// dengan ETag dan Cache-Control publik. Berkas privat tetap mengikuti rule view record pemilik.
	Public bool `json:"public,omitempty"`
	// MaxFiles (hanya field file): jumlah berkas maksimum. 0 atau 1 = satu berkas, id-nya di kolom record;
	// 2–MaxFilesLimit = daftar berurutan di _record_files dan field ini tidak punya kolom di tabel record.
	MaxFiles int `json:"maxFiles,omitempty"`
}

// MaxFilesLimit adalah batas atas Field.MaxFiles.
const MaxFilesLimit = 99

// Multi melaporkan field file yang menyimpan banyak berkas (maxFiles > 1).
func (f Field) Multi() bool { return f.Type == FieldFile && f.MaxFiles > 1 }

// HasColumn melaporkan apakah field punya kolom di tabel record. Field berkas banyak tidak punya:
// nilainya (array id berkas berurutan) dibaca dari _record_files.
func (f Field) HasColumn() bool { return !f.Multi() }

// FileLimit adalah jumlah berkas maksimum sebuah field file (minimal 1).
func (f Field) FileLimit() int {
	if f.MaxFiles > 1 {
		return f.MaxFiles
	}
	return 1
}

// Rules per operasi. nil = rule kosong (hanya superuser), "@public" = terbuka.
type Rules struct {
	List   *string `json:"list"`
	View   *string `json:"view"`
	Create *string `json:"create"`
	Update *string `json:"update"`
	Delete *string `json:"delete"`
}

// Collection adalah satu baris _collections.
type Collection struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Fields    []Field   `json:"fields"`
	Rules     Rules     `json:"rules"`
	Indexes   []string  `json:"indexes"`
	IsSystem  bool      `json:"isSystem"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Field mencari field berdasarkan nama.
func (c *Collection) Field(name string) (Field, bool) {
	for _, f := range c.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return Field{}, false
}

// LabelFields adalah field yang dipakai sebagai label record (urutan prioritas), sama dengan
// LABEL_FIELDS di ui/src/lib/records.ts. Bila tidak ada, label = id.
var LabelFields = []string{"name", "title", "email", "slug", "body"}

// LabelField memilih field label collection: field pertama di LabelFields yang ada dan tidak hidden.
func LabelField(c *Collection) string {
	for _, name := range LabelFields {
		if f, ok := c.Field(name); ok && !f.Hidden {
			return name
		}
	}
	return "id"
}

// MaxNameLen adalah batas panjang identifier Postgres.
const MaxNameLen = 63

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ValidationError adalah kesalahan input yang aman ditampilkan ke pengguna (HTTP 400).
type ValidationError struct {
	Field   string
	Message string
	// Detail (opsional) ikut dikirim di data.<Field> respons error, mis. posisi kesalahan
	// filter, supaya klien bisa menandai bagian yang salah.
	Detail map[string]any
}

func (e *ValidationError) Error() string { return e.Message }

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// ValidateCollectionName memeriksa format nama collection (tanpa cek keunikan).
func ValidateCollectionName(name string) error {
	switch {
	case name == "":
		return invalid("name", "Nama wajib diisi.")
	case strings.HasPrefix(name, "_"):
		return invalid("name", "Awalan “_” dipakai untuk collection sistem.")
	case !namePattern.MatchString(name):
		return invalid("name", "Gunakan huruf kecil, angka, dan “_”, diawali huruf.")
	case len(name) > MaxNameLen:
		return invalid("name", "Maksimal %d karakter.", MaxNameLen)
	}
	return nil
}

// ValidateType memeriksa tipe collection yang bisa dibuat.
func ValidateType(t string) error {
	if t != TypeBase && t != TypeAuth {
		return invalid("type", "Tipe harus “base” atau “auth”.")
	}
	return nil
}

// DefaultFields adalah field bawaan collection baru sesuai tipenya.
func DefaultFields(collectionType string) []Field {
	id := Field{Name: "id", Type: FieldText, System: true, Required: true}
	stamps := []Field{
		{Name: "created_at", Type: FieldDate, System: true},
		{Name: "updated_at", Type: FieldDate, System: true},
	}
	if collectionType == TypeAuth {
		return append([]Field{
			id,
			{Name: "email", Type: FieldText, System: true, Required: true},
			{Name: "password_hash", Type: FieldText, System: true, Required: true, Hidden: true},
			{Name: "verified", Type: FieldBool, System: true},
			{Name: "name", Type: FieldText},
		}, stamps...)
	}
	return append([]Field{id}, stamps...)
}
