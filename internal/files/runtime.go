package files

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// DefaultRuntimeTTL: berapa lama snapshot setelan dipakai sebelum dibaca ulang dari _settings.
// Perubahan lewat API di instance ini berlaku seketika (Invalidate); instance lain menyusul dalam TTL.
const DefaultRuntimeTTL = 5 * time.Second

// Snapshot adalah keadaan penyimpanan pada satu waktu: setelan, kumpulan driver, dan driver untuk upload baru.
type Snapshot struct {
	Settings StorageSettings
	// Manager memuat semua driver yang tersedia; berkas lama dilayani driver yang tercatat di barisnya.
	Manager *storage.Manager
	// Default driver upload baru; nil bila driver terpilih tidak tersedia (lihat DefaultErr).
	Default    storage.Driver
	DefaultErr error
	// S3Err alasan S3 tidak tersedia (kosong = tersedia atau belum dikonfigurasi).
	S3Err error
}

// Runtime membangun driver dari _settings dan kredensial environment, dan menyegarkannya saat setelan berubah.
// Kredensial S3 hanya dari environment (PRD 2.2); tidak pernah dibaca dari atau ditulis ke database.
type Runtime struct {
	Pool *pgxpool.Pool
	// Local selalu tersedia.
	Local storage.Driver
	// S3AccessKey dan S3SecretKey dari environment; kosong = S3 tidak tersedia.
	S3AccessKey, S3SecretKey string
	// TTL 0 = DefaultRuntimeTTL.
	TTL time.Duration

	mu   sync.Mutex
	snap *Snapshot
	at   time.Time
	gen  uint64
}

// HasS3Credentials: kredensial S3 ada di environment (nilainya tidak pernah dikembalikan).
func (r *Runtime) HasS3Credentials() bool { return r.S3AccessKey != "" && r.S3SecretKey != "" }

// Invalidate membuang snapshot supaya pemanggilan berikutnya membaca ulang setelan.
func (r *Runtime) Invalidate() {
	r.mu.Lock()
	r.snap, r.gen = nil, r.gen+1
	r.mu.Unlock()
}

// Current mengembalikan snapshot terbaru. Bila pembacaan _settings gagal, snapshot lama (jika ada)
// tetap dipakai supaya gangguan sesaat database tidak mematikan pelayanan berkas.
func (r *Runtime) Current(ctx context.Context) (*Snapshot, error) {
	ttl := r.TTL
	if ttl <= 0 {
		ttl = DefaultRuntimeTTL
	}
	r.mu.Lock()
	snap, at, gen := r.snap, r.at, r.gen
	r.mu.Unlock()
	if snap != nil && time.Since(at) < ttl {
		return snap, nil
	}
	settings, err := LoadStorageSettings(ctx, r.Pool)
	if err != nil {
		if snap != nil {
			return snap, nil
		}
		return nil, err
	}
	fresh, err := r.Build(settings)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.gen == gen { // tidak ada Invalidate selama membaca
		r.snap, r.at = fresh, time.Now()
	}
	r.mu.Unlock()
	return fresh, nil
}

// Build menyusun snapshot dari setelan. Local dan Postgres selalu ada; S3 hanya bila setelan lengkap,
// kredensial ada, dan klien dapat dibuat (tanpa koneksi jaringan).
func (r *Runtime) Build(st StorageSettings) (*Snapshot, error) {
	drivers := []storage.Driver{r.Local, storage.NewPostgres(r.Pool, int64(st.PostgresMaxSizeMB)<<20)}
	snap := &Snapshot{Settings: st}
	if s3, err := r.buildS3(st.S3); err != nil {
		snap.S3Err = err
	} else if s3 != nil {
		drivers = append(drivers, s3)
	}
	m, err := storage.NewManager(storage.DriverLocal, drivers...)
	if err != nil {
		return nil, err
	}
	snap.Manager = m
	if d, err := m.For(st.Driver); err != nil {
		snap.DefaultErr = err
		if st.Driver == storage.DriverS3 && snap.S3Err != nil {
			snap.DefaultErr = fmt.Errorf("%w: s3: %v", storage.ErrUnavailable, snap.S3Err)
		}
	} else {
		snap.Default = d
	}
	return snap, nil
}

// buildS3 mengembalikan (nil, nil) bila S3 belum dikonfigurasi sama sekali.
func (r *Runtime) buildS3(c S3Settings) (storage.Driver, error) {
	if !c.Complete() {
		return nil, nil
	}
	if !r.HasS3Credentials() {
		return nil, errors.New("kredensial S3 belum diatur di environment (KANCIL_S3_ACCESS_KEY dan KANCIL_S3_SECRET_KEY)")
	}
	s3, err := storage.NewS3(storage.S3Config{
		Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, Prefix: c.Prefix, PathStyle: c.PathStyle,
		AccessKey: r.S3AccessKey, SecretKey: r.S3SecretKey,
	})
	if err != nil {
		return nil, err
	}
	return s3, nil
}

// view adalah tampilan penyimpanan yang dipakai satu operasi Service.
type view struct {
	Manager    *storage.Manager
	Default    storage.Driver
	DefaultErr error
	Settings   StorageSettings
}

// view memilih Runtime bila ada; selain itu Manager statis (tes dan embedding sederhana).
func (s *Service) view(ctx context.Context) (view, error) {
	if s.Runtime != nil {
		snap, err := s.Runtime.Current(ctx)
		if err != nil {
			return view{}, err
		}
		return view{Manager: snap.Manager, Default: snap.Default, DefaultErr: snap.DefaultErr, Settings: snap.Settings}, nil
	}
	if s.Storage == nil {
		return view{}, ErrNotConfigured
	}
	st := DefaultStorageSettings()
	d := s.Storage.Default()
	st.Driver = d.Name()
	return view{Manager: s.Storage, Default: d, Settings: st}, nil
}

// SizeSource menyebut batas mana yang berlaku.
type SizeSource string

const (
	SizeField    SizeSource = "field"
	SizeGlobal   SizeSource = "global"
	SizePostgres SizeSource = "postgres"
)

// Limit adalah batas ukuran efektif satu upload dan asalnya.
type Limit struct {
	Bytes  int64
	Source SizeSource
}

// UploadLimit menghitung batas efektif: yang terkecil dari batas field, batas global instance, dan
// (bila driver bawaan Postgres) batas driver Postgres. Seri dimenangkan batas yang lebih spesifik
// (field, lalu global), supaya pesan menunjuk yang bisa diubah pengguna field.
func (s *Service) UploadLimit(ctx context.Context, fieldBytes int64) (Limit, error) {
	v, err := s.view(ctx)
	if err != nil {
		return Limit{}, err
	}
	if v.Default == nil {
		return Limit{}, v.DefaultErr
	}
	return v.limit(fieldBytes), nil
}

func (v view) limit(fieldBytes int64) Limit {
	lim := Limit{Bytes: fieldBytes, Source: SizeField}
	if g := int64(v.Settings.MaxSizeMB) << 20; g > 0 && g < lim.Bytes {
		lim = Limit{Bytes: g, Source: SizeGlobal}
	}
	if v.Default != nil && v.Default.Name() == storage.DriverPostgres {
		if p := int64(v.Settings.PostgresMaxSizeMB) << 20; p > 0 && p < lim.Bytes {
			lim = Limit{Bytes: p, Source: SizePostgres}
		}
	}
	return lim
}
