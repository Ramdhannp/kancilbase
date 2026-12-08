package collections

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// SchemaChannel adalah kanal NOTIFY yang dikirim setiap kali metadata _collections berubah,
// supaya instance lain membuang cache collection-nya.
const SchemaChannel = "kancil_schema"

// DefaultCacheTTL membatasi umur cache bila notifikasi antar-instance terlewat.
const DefaultCacheTTL = 2 * time.Second

type cache struct {
	mu       sync.RWMutex
	byName   map[string]*schema.Collection
	byID     map[string]*schema.Collection
	meta     map[string]*CollectionMeta
	loadedAt time.Time
	// generation naik setiap kali cache dibangun ulang dari _collections.
	generation uint64
	// epoch naik setiap Invalidate; hasil muat yang dimulai sebelum Invalidate dibuang
	// supaya metadata lama tidak tersimpan sebagai "segar" (balapan reload vs perubahan skema).
	epoch uint64
	// loadMu memastikan hanya satu pembacaan _collections berjalan; request lain menunggu hasilnya.
	loadMu sync.Mutex
	// afterList (khusus test) dipanggil setelah _collections dibaca, sebelum disimpan.
	afterList func()
}

func (s *Service) ttl() time.Duration {
	if s.CacheTTL > 0 {
		return s.CacheTTL
	}
	return DefaultCacheTTL
}

func (c *cache) freshLocked(ttl time.Duration) bool {
	return c.byName != nil && time.Since(c.loadedAt) < ttl
}

// maxReloadAttempts membatasi pengulangan bila Invalidate terus terjadi selama memuat.
const maxReloadAttempts = 3

// ensureFresh memuat ulang cache bila kosong atau kedaluwarsa. Pemanggil bersamaan berbagi
// satu pembacaan _collections.
func (s *Service) ensureFresh(ctx context.Context) error {
	s.cache.mu.RLock()
	fresh := s.cache.freshLocked(s.ttl())
	s.cache.mu.RUnlock()
	if fresh {
		return nil
	}
	s.cache.loadMu.Lock()
	defer s.cache.loadMu.Unlock()
	for attempt := 0; ; attempt++ {
		s.cache.mu.RLock()
		fresh, epoch := s.cache.freshLocked(s.ttl()), s.cache.epoch
		s.cache.mu.RUnlock()
		if fresh {
			return nil // dimuat oleh pemanggil lain selagi menunggu loadMu
		}
		all, err := list(ctx, s.Pool)
		if err != nil {
			return err
		}
		if s.cache.afterList != nil {
			s.cache.afterList()
		}
		s.cache.mu.Lock()
		if s.cache.epoch != epoch && attempt+1 < maxReloadAttempts {
			s.cache.mu.Unlock()
			continue // skema berubah selama memuat: baca ulang
		}
		s.storeLocked(all)
		s.cache.mu.Unlock()
		return nil
	}
}

func (s *Service) storeLocked(all []*schema.Collection) {
	byName := make(map[string]*schema.Collection, len(all))
	byID := make(map[string]*schema.Collection, len(all))
	for _, c := range all {
		byName[c.Name] = c
		byID[c.ID] = c
	}
	s.cache.byName, s.cache.byID, s.cache.meta = byName, byID, buildMeta(all)
	s.cache.loadedAt = time.Now()
	s.cache.generation++
}

func (c *cache) findLocked(idOrName string) *schema.Collection {
	if col := c.byName[idOrName]; col != nil {
		return col
	}
	return c.byID[idOrName]
}

// Lookup mencari collection (nama atau id) dari cache di memori; dipakai di jalur request REST
// supaya tidak membaca _collections di setiap request. Cache dimuat ulang bila kedaluwarsa
// atau setelah Invalidate.
func (s *Service) Lookup(ctx context.Context, idOrName string) (*schema.Collection, error) {
	if err := s.ensureFresh(ctx); err != nil {
		return nil, err
	}
	s.cache.mu.RLock()
	c := s.cache.findLocked(idOrName)
	s.cache.mu.RUnlock()
	if c == nil {
		return nil, ErrNotFound
	}
	return c, nil
}

// Invalidate membuang cache; Lookup berikutnya membaca ulang _collections.
func (s *Service) Invalidate() {
	s.cache.mu.Lock()
	s.cache.byName, s.cache.byID, s.cache.meta = nil, nil, nil
	s.cache.epoch++
	s.cache.mu.Unlock()
}

// Listen mendengarkan NOTIFY kancil_schema dari instance lain dan membuang cache setiap kali
// ada perubahan. Berjalan sampai ctx selesai; koneksi yang putus dicoba lagi.
func (s *Service) Listen(ctx context.Context) error {
	for {
		err := s.listenOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Selama tidak tersambung, cache tetap dibatasi TTL.
		s.Invalidate()
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
}

func (s *Service) listenOnce(ctx context.Context) error {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+SchemaChannel); err != nil {
		return err
	}
	// Tersambung kembali: perubahan selama terputus mungkin terlewat.
	s.Invalidate()
	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			return err
		}
		s.Invalidate()
	}
}

// IsRoutable: collection yang boleh diakses lewat REST publik. Collection internal
// (nama berawalan "_") tidak pernah dilayani di /api/collections.
func IsRoutable(c *schema.Collection) bool {
	return c != nil && !strings.HasPrefix(c.Name, "_")
}
