package plugins

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var semverFormat = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// Manifest identitas plugin yang dimuat: nama (segmen URL), versi semver, dan keterangan admin UI.
type Manifest struct {
	Name    string
	Version string
	Meta
	// Settings skema pengaturan plugin (nama, tipe, wajib, rahasia, validasi). Pengaturan Secret
	// hanya dibaca dari environment; lihat SettingSpec.
	Settings []SettingSpec
}

// Plugin adalah satu plugin Go yang dikompilasi ke binary. Register memasang kontribusinya (hook,
// endpoint, job) lewat r; semuanya tetap nonaktif sampai admin mengaktifkannya.
type Plugin interface {
	Manifest() Manifest
	Register(r *Registry) error
}

// Load memuat satu plugin: memeriksa manifest, memanggil Register, lalu memasang keterangan dan
// versi. Semua-atau-tidak: bila apa pun gagal (termasuk panic di Register) tidak ada kontribusi
// yang tersisa. Nama yang sudah dimuat ditolak tanpa mengubah plugin yang ada.
func (r *Registry) Load(p Plugin) (err error) {
	m := p.Manifest()
	if !nameFormat.MatchString(m.Name) || len(m.Name) > 40 {
		return fmt.Errorf("nama plugin %q tidak valid", m.Name)
	}
	if !semverFormat.MatchString(m.Version) {
		return fmt.Errorf("plugin %s: versi %q bukan semver (mis. 1.2.0)", m.Name, m.Version)
	}
	if err := m.Meta.validate(); err != nil {
		return fmt.Errorf("plugin %s: %w", m.Name, err)
	}
	if err := validateSettingSpecs(m.Settings); err != nil {
		return fmt.Errorf("plugin %s: %w", m.Name, err)
	}
	// Nama dipesan lebih dulu (atomik) supaya dua Load bersamaan untuk nama yang sama tidak lolos.
	r.mu.Lock()
	if r.plugins == nil {
		r.plugins = map[string]*plugin{}
	}
	if r.plugins[m.Name] != nil {
		r.mu.Unlock()
		return fmt.Errorf("plugin %s sudah dimuat", m.Name)
	}
	r.plugins[m.Name] = &plugin{}
	r.mu.Unlock()
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("plugin %s: panic saat Register: %v", m.Name, rec)
		}
		if err != nil {
			r.Unregister(m.Name)
		}
	}()
	if err := p.Register(r); err != nil {
		return fmt.Errorf("plugin %s: %w", m.Name, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// Plugin tanpa kontribusi tetap tercatat (sudah dipesan di atas) supaya muncul di admin.
	pl := r.plugins[m.Name]
	pl.meta, pl.version = m.Meta, m.Version
	pl.settings = append([]SettingSpec(nil), m.Settings...)
	markSecrets(m.Name, m.Settings)
	return nil
}

// Version versi kode yang dimuat lewat Load; ok=false bila plugin tidak dikenal atau didaftarkan langsung.
func (r *Registry) Version(name string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p := r.plugins[name]
	if p == nil || p.version == "" {
		return "", false
	}
	return p.version, true
}

// managed plugin yang dimuat lewat Load beserta versinya.
func (r *Registry) managed() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]string{}
	for n, p := range r.plugins {
		if p.version != "" {
			out[n] = p.version
		}
	}
	return out
}

// newerVersion apakah a lebih baru dari b. Inti major.minor.patch dibandingkan sebagai angka;
// bila sama, rilis (tanpa prerelease) lebih baru dari prerelease, dan dua prerelease dibandingkan
// sebagai teks. Metadata build (+…) diabaikan.
func newerVersion(a, b string) bool {
	ma, mb := semverFormat.FindStringSubmatch(a), semverFormat.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, errX := strconv.ParseUint(ma[i], 10, 64)
		y, errY := strconv.ParseUint(mb[i], 10, 64)
		if errX != nil || errY != nil {
			// Angka di luar jangkauan: bandingkan sebagai teks setelah menyamakan panjang.
			if len(ma[i]) != len(mb[i]) {
				return len(ma[i]) > len(mb[i])
			}
			if ma[i] != mb[i] {
				return ma[i] > mb[i]
			}
			continue
		}
		if x != y {
			return x > y
		}
	}
	pa, pb := strings.TrimPrefix(ma[4], "-"), strings.TrimPrefix(mb[4], "-")
	switch {
	case pa == pb:
		return false
	case pa == "":
		return true
	case pb == "":
		return false
	}
	return pa > pb
}

// DefaultSyncInterval jeda Loader.Run memeriksa perubahan dari instance lain.
const DefaultSyncInterval = 15 * time.Second

// Loader menyelaraskan registri di memori dengan tabel _plugins: memasang baris untuk plugin yang
// baru dimuat (nonaktif), menaikkan versi tercatat saat binary lebih baru, dan menerapkan status
// aktif dari database, termasuk perubahan yang dibuat instance lain.
type Loader struct {
	Registry *Registry
	Pool     *pgxpool.Pool
	Logger   *slog.Logger
	// Interval jeda pemeriksaan di Run (0 = DefaultSyncInterval).
	Interval time.Duration
}

// SyncReport hasil satu Sync.
type SyncReport struct {
	Installed []string // baris baru (nonaktif)
	Upgraded  []string // versi tercatat dinaikkan
	Enabled   []string // registri instance ini diaktifkan mengikuti database
	Disabled  []string // registri instance ini dinonaktifkan mengikuti database
	// Orphans baris _plugins yang kodenya tidak ada di binary ini; dibiarkan apa adanya.
	Orphans []string
}

// Changed apakah ada yang berubah.
func (r SyncReport) Changed() bool {
	return len(r.Installed)+len(r.Upgraded)+len(r.Enabled)+len(r.Disabled) > 0
}

func (l *Loader) logger() *slog.Logger {
	if l.Logger != nil {
		return l.Logger
	}
	return slog.Default()
}

// Sync satu putaran. Seluruhnya satu transaksi dengan baris dikunci (FOR UPDATE), jadi tidak
// bisa menimpa PATCH admin yang sedang berjalan: salah satu menunggu yang lain selesai.
// Registri hanya diubah setelah COMMIT.
func (l *Loader) Sync(ctx context.Context) (SyncReport, error) {
	var rep SyncReport
	managed := l.Registry.managed()
	tx, err := l.Pool.Begin(ctx)
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	for _, name := range sortedKeys(managed) {
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO _plugins (name, version) VALUES ($1, $2)
			ON CONFLICT (name) DO NOTHING RETURNING true`, name, managed[name]).Scan(&inserted)
		if err == nil {
			rep.Installed = append(rep.Installed, name)
		} else if err != pgx.ErrNoRows {
			return rep, fmt.Errorf("pasang plugin %s: %w", name, err)
		}
	}
	rows, err := tx.Query(ctx, `SELECT name, version, enabled FROM _plugins ORDER BY name FOR UPDATE`)
	if err != nil {
		return rep, err
	}
	type row struct {
		name, version string
		enabled       bool
	}
	var all []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.name, &x.version, &x.enabled); err != nil {
			rows.Close()
			return rep, err
		}
		all = append(all, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}
	type setting struct {
		name    string
		enabled bool
	}
	var apply []setting
	for _, x := range all {
		code, ok := managed[x.name]
		if !ok {
			rep.Orphans = append(rep.Orphans, x.name)
			continue
		}
		if newerVersion(code, x.version) {
			if _, err := tx.Exec(ctx, `UPDATE _plugins SET version = $2, updated_at = now() WHERE name = $1`, x.name, code); err != nil {
				return rep, fmt.Errorf("naikkan versi plugin %s: %w", x.name, err)
			}
			rep.Upgraded = append(rep.Upgraded, x.name)
		}
		apply = append(apply, setting{x.name, x.enabled})
	}
	if err := tx.Commit(ctx); err != nil {
		return SyncReport{}, err
	}
	for _, a := range apply {
		was := l.Registry.Enabled(a.name)
		if was == a.enabled || !l.Registry.SetEnabled(a.name, a.enabled) {
			continue
		}
		if a.enabled {
			rep.Enabled = append(rep.Enabled, a.name)
		} else {
			rep.Disabled = append(rep.Disabled, a.name)
		}
	}
	return rep, nil
}

// Run memeriksa database tiap Interval sampai ctx selesai, supaya perubahan dari instance lain
// berlaku di sini. Gagal satu putaran hanya dicatat; status di memori tidak berubah.
func (l *Loader) Run(ctx context.Context) {
	iv := l.Interval
	if iv <= 0 {
		iv = DefaultSyncInterval
	}
	t := time.NewTicker(iv)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rep, err := l.Sync(ctx)
			if err != nil {
				if ctx.Err() == nil {
					l.logger().Warn("plugin: gagal menyelaraskan dengan _plugins", "err", err)
				}
				continue
			}
			l.report(rep)
		}
	}
}

// Report mencatat hasil Sync ke log (hanya bila ada yang berubah atau ada baris yatim).
func (l *Loader) report(rep SyncReport) {
	if rep.Changed() {
		l.logger().Info("plugin diselaraskan", "dipasang", rep.Installed, "versi_naik", rep.Upgraded, "diaktifkan", rep.Enabled, "dinonaktifkan", rep.Disabled)
	}
}

// Start menyelaraskan sekali sekarang (dipakai saat startup, sebelum melayani request) dan
// mencatat baris yatim, lalu mengembalikan hasilnya.
func (l *Loader) Start(ctx context.Context) (SyncReport, error) {
	rep, err := l.Sync(ctx)
	if err != nil {
		return rep, err
	}
	l.report(rep)
	if len(rep.Orphans) > 0 {
		l.logger().Warn("plugin: ada baris _plugins tanpa kode di binary ini; dibiarkan", "plugin", rep.Orphans)
	}
	return rep, nil
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
