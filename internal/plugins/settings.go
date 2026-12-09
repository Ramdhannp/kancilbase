package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SettingType tipe nilai pengaturan plugin.
type SettingType string

const (
	TypeString SettingType = "string"
	TypeNumber SettingType = "number"
	TypeBool   SettingType = "boolean"
	// TypeURL alamat http(s) tanpa kredensial; plugin menentukan skema yang boleh lewat Validate.
	TypeURL SettingType = "url"
	// TypeEnum salah satu dari SettingSpec.Options.
	TypeEnum SettingType = "enum"
)

// MaxSettingLen batas panjang nilai pengaturan teks (karakter).
const MaxSettingLen = 2000

var settingKeyFormat = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// SettingSpec mendeklarasikan satu pengaturan plugin: dasar validasi PATCH
// /api/admin/plugins/{name}/config dan status "terisi dari env/database" di admin UI.
//
// Pengaturan Secret (kunci API, token) HANYA dibaca dari environment (EnvName); API admin menolak
// menyimpannya dan Setting tidak pernah membacanya dari database. Pengaturan lain boleh dari
// environment (diutamakan) atau _plugins.config.
type SettingSpec struct {
	// Key nama pengaturan (huruf kecil, angka, garis bawah), mis. "server_key".
	Key   string
	Label string
	Hint  string
	Type  SettingType
	// Required plugin tidak berfungsi tanpa pengaturan ini (dari env atau database).
	Required bool
	Secret   bool
	// Options nilai yang boleh untuk TypeEnum.
	Options []string
	// Default hanya keterangan untuk admin UI; plugin yang menerapkannya.
	Default string
	// Validate (opsional) memeriksa nilai non-kosong dalam bentuk teks setelah pemeriksaan tipe.
	// Pesannya dibaca admin, jadi jangan memuat nilai rahasia.
	Validate func(value string) error
}

// EnvName nama variabel lingkungan pengaturan ini untuk plugin tertentu.
func (s SettingSpec) EnvName(plugin string) string { return EnvName(plugin, s.Key) }

func (s SettingSpec) validateSpec() error {
	if !settingKeyFormat.MatchString(s.Key) {
		return fmt.Errorf("kunci pengaturan %q tidak valid (huruf kecil, angka, _; maksimal 40)", s.Key)
	}
	switch s.Type {
	case TypeString, TypeNumber, TypeBool, TypeURL:
	case TypeEnum:
		if len(s.Options) == 0 {
			return fmt.Errorf("pengaturan %s: tipe enum butuh Options", s.Key)
		}
	default:
		return fmt.Errorf("pengaturan %s: tipe %q tidak dikenal", s.Key, s.Type)
	}
	if s.Secret && s.Type != TypeString {
		return fmt.Errorf("pengaturan %s: rahasia harus bertipe string", s.Key)
	}
	if strings.TrimSpace(s.Label) == "" {
		return fmt.Errorf("pengaturan %s: Label wajib diisi", s.Key)
	}
	return nil
}

// Normalize memeriksa nilai JSON (hasil decode: string, float64, bool) terhadap tipe dan Validate
// lalu mengembalikan nilai yang disimpan di _plugins.config (string, angka, atau boolean). nil
// berarti menghapus pengaturan. Galat berisi pesan untuk admin.
func (s SettingSpec) Normalize(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	var text string
	var stored any
	switch s.Type {
	case TypeBool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("harus true atau false")
		}
		text, stored = strconv.FormatBool(b), b
	case TypeNumber:
		n, ok := v.(float64)
		if !ok {
			return nil, fmt.Errorf("harus berupa angka")
		}
		if n != n || n > 1e15 || n < -1e15 {
			return nil, fmt.Errorf("angka di luar jangkauan")
		}
		text, stored = strconv.FormatFloat(n, 'f', -1, 64), n
	default:
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("harus berupa teks")
		}
		str = strings.TrimSpace(str)
		if str == "" {
			if s.Required {
				return nil, fmt.Errorf("wajib diisi")
			}
			return nil, nil
		}
		if utf8.RuneCountInString(str) > MaxSettingLen {
			return nil, fmt.Errorf("maksimal %d karakter", MaxSettingLen)
		}
		if strings.ContainsFunc(str, func(r rune) bool { return r < 0x20 && r != '\n' || r == 0x7f }) {
			return nil, fmt.Errorf("tidak boleh memuat karakter kontrol")
		}
		switch s.Type {
		case TypeEnum:
			found := false
			for _, o := range s.Options {
				if o == str {
					found = true
				}
			}
			if !found {
				return nil, fmt.Errorf("harus salah satu dari: %s", strings.Join(s.Options, ", "))
			}
		case TypeURL:
			u, err := url.Parse(str)
			if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
				return nil, fmt.Errorf("harus alamat http(s) yang valid tanpa kredensial, query, atau fragment")
			}
		}
		text, stored = str, str
	}
	if s.Validate != nil {
		if err := s.Validate(text); err != nil {
			return nil, err
		}
	}
	return stored, nil
}

// SettingStatus keadaan satu pengaturan di instance ini; tidak pernah memuat nilai rahasia.
type SettingStatus struct {
	SettingSpec
	EnvName  string
	SetInEnv bool
	SetInDB  bool
	// Value nilai di database untuk pengaturan non-rahasia (nil bila kosong atau rahasia).
	Value any
}

// secretKeys pengaturan yang dideklarasikan rahasia oleh plugin yang pernah dimuat ("plugin\x00key").
// Setting memakainya agar plugin mana pun tidak bisa membaca rahasia dari database.
var secretKeys sync.Map

func secretKey(plugin, key string) string { return plugin + "\x00" + key }

func markSecrets(plugin string, specs []SettingSpec) {
	for _, s := range specs {
		if s.Secret {
			secretKeys.Store(secretKey(plugin, s.Key), true)
		}
	}
}

func isSecretSetting(plugin, key string) bool {
	_, ok := secretKeys.Load(secretKey(plugin, key))
	return ok
}

// EnvSetting membaca pengaturan HANYA dari environment (KANCIL_PLUGIN_<NAMA>_<KUNCI>).
func EnvSetting(plugin, key string) (string, bool) {
	v := strings.TrimSpace(os.Getenv(EnvName(plugin, key)))
	return v, v != ""
}

// Settings skema pengaturan plugin yang dimuat lewat Load (urut sesuai deklarasi); nil bila tidak ada.
func (r *Registry) Settings(name string) []SettingSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p := r.plugins[name]
	if p == nil {
		return nil
	}
	return append([]SettingSpec(nil), p.settings...)
}

// SettingSpec spesifikasi satu pengaturan; ok=false bila tidak dideklarasikan.
func (r *Registry) SettingSpec(name, key string) (SettingSpec, bool) {
	for _, s := range r.Settings(name) {
		if s.Key == key {
			return s, true
		}
	}
	return SettingSpec{}, false
}

func validateSettingSpecs(specs []SettingSpec) error {
	seen := map[string]bool{}
	for _, s := range specs {
		if err := s.validateSpec(); err != nil {
			return err
		}
		if seen[s.Key] {
			return fmt.Errorf("pengaturan %s dideklarasikan dua kali", s.Key)
		}
		seen[s.Key] = true
	}
	return nil
}

// PurgedSecret satu rahasia yang dihapus dari _plugins.config.
type PurgedSecret struct {
	Plugin, Key, EnvName string
}

// PurgeSecrets menghapus nilai pengaturan rahasia (yang dideklarasikan Secret oleh plugin yang
// dimuat) dari _plugins.config. Rahasia plugin hanya boleh dari environment; instalasi lama bisa
// masih menyimpannya di database tanpa enkripsi. Idempoten dan aman dijalankan dari beberapa
// instance (satu UPDATE per plugin dengan RETURNING). Hasilnya dipakai untuk peringatan startup.
func (r *Registry) PurgeSecrets(ctx context.Context, pool *pgxpool.Pool) ([]PurgedSecret, error) {
	var out []PurgedSecret
	for _, name := range sortedKeys(r.managed()) {
		var keys []string
		for _, s := range r.Settings(name) {
			if s.Secret {
				keys = append(keys, s.Key)
			}
		}
		if len(keys) == 0 {
			continue
		}
		// Hanya kunci yang benar-benar ada di config yang dihapus dan dilaporkan.
		var removed []string
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var raw []byte
			if err := tx.QueryRow(ctx, `SELECT config FROM _plugins WHERE name = $1 FOR UPDATE`, name).Scan(&raw); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				return err
			}
			var cfg map[string]json.RawMessage
			if err := json.Unmarshal(raw, &cfg); err != nil {
				return err
			}
			for _, k := range keys {
				if _, ok := cfg[k]; ok {
					removed = append(removed, k)
				}
			}
			if len(removed) == 0 {
				return nil
			}
			_, err := tx.Exec(ctx, `UPDATE _plugins SET config = config - $2::text[], updated_at = now() WHERE name = $1`, name, removed)
			return err
		})
		if err != nil {
			return out, fmt.Errorf("bersihkan rahasia plugin %s: %w", name, err)
		}
		sort.Strings(removed)
		for _, k := range removed {
			out = append(out, PurgedSecret{Plugin: name, Key: k, EnvName: EnvName(name, k)})
		}
	}
	return out, nil
}
