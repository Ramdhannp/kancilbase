package hooks

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Pemicu muat ulang.
const (
	TriggerStartup = "startup"
	TriggerManual  = "manual"
	TriggerWatcher = "watcher"
)

// MaxReloadEvents jumlah riwayat muat ulang yang disimpan di memori.
const MaxReloadEvents = 20

// ReloadEvent satu siklus muat ulang (bentuknya sama dengan ReloadEvent di admin UI).
type ReloadEvent struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	Trigger    string    `json:"trigger"`
	Changed    []string  `json:"changed"`
	Status     string    `json:"status"` // ok | partial | error
	DurationMs int64     `json:"durationMs"`
	Loaded     int       `json:"loaded"`
	Failed     []string  `json:"failed"`
	// Error folder tidak bisa dibaca; registry lama tetap dipakai.
	Error string `json:"error,omitempty"`
}

// Store memegang Registry aktif. Reload membangun Registry baru di samping yang lama lalu
// menukarnya sekaligus, sehingga request yang sedang berjalan tetap memakai versi lama.
type Store struct {
	opts     Options
	current  atomic.Pointer[Registry]
	mu       sync.Mutex // satu reload pada satu waktu
	events   []ReloadEvent
	seq      int
	watching atomic.Bool
	execs    ExecLog
}

// Executions log eksekusi hook milik Store ini (nil-safe).
func (s *Store) Executions() *ExecLog {
	if s == nil {
		return nil
	}
	return &s.execs
}

// NewStore membuat Store dan langsung memuat folder hooks.
func NewStore(opts Options) (*Store, error) {
	s := &Store{opts: opts}
	if _, err := s.ReloadWith(TriggerStartup, nil); err != nil {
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

// Reload memuat ulang seluruh folder atas permintaan manual (tombol di admin UI).
func (s *Store) Reload() (*Registry, error) {
	return s.ReloadWith(TriggerManual, nil)
}

// ReloadWith memuat ulang seluruh folder dan mencatat siklusnya. Bila folder tidak bisa dibaca,
// Registry lama dipertahankan.
func (s *Store) ReloadWith(trigger string, changed []string) (*Registry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := time.Now()
	r, err := Load(s.opts)
	s.seq++
	ev := ReloadEvent{
		ID: fmt.Sprintf("rl_%d", s.seq), At: start.UTC(), Trigger: trigger,
		Changed: nonNil(changed), Failed: []string{}, DurationMs: time.Since(start).Milliseconds(),
	}
	if err != nil {
		ev.Status, ev.Error = "error", err.Error()
		s.record(ev)
		return s.current.Load(), err
	}
	for _, f := range r.Files {
		if f.Status == "loaded" {
			ev.Loaded++
		} else {
			ev.Failed = append(ev.Failed, f.Path)
		}
	}
	switch {
	case len(ev.Failed) == 0:
		ev.Status = "ok"
	case ev.Loaded == 0:
		ev.Status = "error"
	default:
		ev.Status = "partial"
	}
	s.record(ev)
	s.current.Store(r)
	return r, nil
}

func (s *Store) record(ev ReloadEvent) {
	s.events = append(s.events, ev)
	if len(s.events) > MaxReloadEvents {
		s.events = s.events[len(s.events)-MaxReloadEvents:]
	}
}

// Events riwayat muat ulang, terbaru dulu.
func (s *Store) Events() []ReloadEvent {
	if s == nil {
		return []ReloadEvent{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ReloadEvent, len(s.events))
	for i, ev := range s.events {
		out[len(s.events)-1-i] = ev
	}
	return out
}

// Watching apakah watcher hot reload sedang aktif.
func (s *Store) Watching() bool { return s != nil && s.watching.Load() }

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}
