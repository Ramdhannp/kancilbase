package auth

import (
	"math"
	"sync"
	"time"
)

// Batas login gagal: per instance (memori), per kunci (IP + collection + email).
const (
	LoginMaxFails = 5
	LoginWindow   = 60 * time.Second
	// IPMaxFails / IPWindow batas per IP untuk semua email sekaligus.
	IPMaxFails = 20
	IPWindow   = 5 * time.Minute
)

// LoginLimiter menghitung login gagal dalam jendela geser. Aman dipakai bersamaan.
type LoginLimiter struct {
	Max    int
	Window time.Duration

	mu    sync.Mutex
	fails map[string][]time.Time
	sweep time.Time
}

func (l *LoginLimiter) limits() (int, time.Duration) {
	limit, win := l.Max, l.Window
	if limit <= 0 {
		limit = LoginMaxFails
	}
	if win <= 0 {
		win = LoginWindow
	}
	return limit, win
}

// Allow false bila kunci sedang dibatasi; retryAfter = detik sampai boleh mencoba lagi.
func (l *LoginLimiter) Allow(key string, now time.Time) (ok bool, retryAfter int) {
	limit, win := l.limits()
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.prune(key, now, win)
	if len(recent) < limit {
		return true, 0
	}
	wait := recent[0].Add(win).Sub(now)
	return false, int(math.Ceil(wait.Seconds()))
}

// Fail mencatat satu login gagal; mengembalikan sisa percobaan.
func (l *LoginLimiter) Fail(key string, now time.Time) int {
	limit, win := l.limits()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil {
		l.fails = map[string][]time.Time{}
	}
	recent := append(l.prune(key, now, win), now)
	l.fails[key] = recent
	if now.Sub(l.sweep) > win { // buang kunci basi sesekali agar memori tidak tumbuh
		l.sweep = now
		for k := range l.fails {
			l.prune(k, now, win)
		}
	}
	return max(0, limit-len(recent))
}

// Reset menghapus catatan gagal (setelah login berhasil).
func (l *LoginLimiter) Reset(key string) {
	l.mu.Lock()
	delete(l.fails, key)
	l.mu.Unlock()
}

func (l *LoginLimiter) prune(key string, now time.Time, win time.Duration) []time.Time {
	list := l.fails[key]
	i := 0
	for i < len(list) && !list[i].After(now.Add(-win)) {
		i++
	}
	list = list[i:]
	if len(list) == 0 {
		delete(l.fails, key)
		return nil
	}
	l.fails[key] = list
	return list
}
