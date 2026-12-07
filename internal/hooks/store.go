package hooks

import (
	"sync"
	"sync/atomic"
)

// Store memegang Registry aktif. Reload membangun Registry baru di samping yang lama lalu
// menukarnya sekaligus, sehingga request yang sedang berjalan tetap memakai versi lama.
type Store struct {
	opts    Options
	current atomic.Pointer[Registry]
	mu      sync.Mutex // satu reload pada satu waktu
}

// NewStore membuat Store dan langsung memuat folder hooks.
func NewStore(opts Options) (*Store, error) {
	s := &Store{opts: opts}
	if _, err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Current Registry aktif (tidak pernah nil setelah NewStore berhasil).
func (s *Store) Current() *Registry {
	if s == nil {
		return nil
	}
	return s.current.Load()
}

// Reload memuat ulang seluruh folder. Bila folder tidak bisa dibaca, Registry lama dipertahankan.
func (s *Store) Reload() (*Registry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := Load(s.opts)
	if err != nil {
		return s.current.Load(), err
	}
	s.current.Store(r)
	return r, nil
}
