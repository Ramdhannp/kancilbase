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
	loadedAt time.Time
}

func (s *Service) ttl() time.Duration {
	if s.CacheTTL > 0 {
		return s.CacheTTL
	}
	return DefaultCacheTTL
}

// Lookup mencari collection (nama atau id) dari cache di memori; dipakai di jalur request REST
// supaya tidak membaca _collections di setiap request. Cache dimuat ulang bila kedaluwarsa
// atau setelah Invalidate.
func (s *Service) Lookup(ctx context.Context, idOrName string) (*schema.Collection, error) {
	s.cache.mu.RLock()
	fresh := s.cache.byName != nil && time.Since(s.cache.loadedAt) < s.ttl()
	c := s.cache.byName[idOrName]
	if c == nil {
		c = s.cache.byID[idOrName]
	}
	s.cache.mu.RUnlock()
	if fresh {
		if c == nil {
			return nil, ErrNotFound
		}
		return c, nil
	}
	if err := s.reload(ctx); err != nil {
		return nil, err
	}
	return s.Lookup(ctx, idOrName)
}

func (s *Service) reload(ctx context.Context) error {
	all, err := list(ctx, s.Pool)
	if err != nil {
		return err
	}
	byName := make(map[string]*schema.Collection, len(all))
	byID := make(map[string]*schema.Collection, len(all))
	for _, c := range all {
		byName[c.Name] = c
		byID[c.ID] = c
	}
	s.cache.mu.Lock()
	s.cache.byName, s.cache.byID, s.cache.loadedAt = byName, byID, time.Now()
	s.cache.mu.Unlock()
	return nil
}

// Invalidate membuang cache; Lookup berikutnya membaca ulang _collections.
func (s *Service) Invalidate() {
	s.cache.mu.Lock()
	s.cache.byName, s.cache.byID = nil, nil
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
