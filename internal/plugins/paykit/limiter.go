package paykit

import (
	"net/http"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
)

// Batas bawaan callback per IP, per instance (memori).
const (
	// CallbackMax / CallbackWindow semua callback dari satu IP. Penyedia mengirim dari beberapa IP
	// saja; angkanya longgar untuk lonjakan notifikasi, tetapi memotong banjir.
	CallbackMax    = 300
	CallbackWindow = time.Minute
	// InvalidMax / InvalidWindow callback yang ditolak (tanda tangan/token salah) dari satu IP.
	InvalidMax    = 20
	InvalidWindow = 5 * time.Minute
)

// Limits batas laju callback; nilai nol berarti bawaan.
type Limits struct {
	Max, InvalidMax int
	Window, Invalid time.Duration
}

// Limiter pembatas laju callback per IP: satu untuk semua callback, satu lebih ketat untuk yang
// ditolak karena tanda tangan/token palsu.
type Limiter struct {
	all, bad *auth.LoginLimiter
	now      func() time.Time
}

// NewLimiter membuat pembatas dengan batas l (nol = bawaan).
func NewLimiter(l Limits) *Limiter {
	def := func(v, d int) int {
		if v > 0 {
			return v
		}
		return d
	}
	defd := func(v, d time.Duration) time.Duration {
		if v > 0 {
			return v
		}
		return d
	}
	return &Limiter{
		all: &auth.LoginLimiter{Max: def(l.Max, CallbackMax), Window: defd(l.Window, CallbackWindow)},
		bad: &auth.LoginLimiter{Max: def(l.InvalidMax, InvalidMax), Window: defd(l.Invalid, InvalidWindow)},
		now: time.Now,
	}
}

// Allow menghitung satu callback dari ip dan mengembalikan *plugins.Error 429 (Retry-After) bila
// IP itu sudah melewati batas, baik total maupun callback palsunya. ip kosong tidak dibatasi.
func (l *Limiter) Allow(ip string) error {
	if l == nil || ip == "" {
		return nil
	}
	now := l.now()
	if ok, retry := l.bad.Allow(ip, now); !ok {
		return tooMany(retry)
	}
	if ok, retry := l.all.Allow(ip, now); !ok {
		return tooMany(retry)
	}
	l.all.Fail(ip, now) // Fail = mencatat satu kejadian di jendela geser
	return nil
}

// Invalid mencatat satu callback palsu dari ip.
func (l *Limiter) Invalid(ip string) {
	if l == nil || ip == "" {
		return
	}
	l.bad.Fail(ip, l.now())
}

func tooMany(retry int) error {
	if retry < 1 {
		retry = 1
	}
	return &plugins.Error{Status: http.StatusTooManyRequests, Message: "Terlalu banyak callback dari alamat ini. Coba lagi nanti.",
		Data: map[string]any{"code": "rate_limited", "retryAfter": retry}, RetryAfter: retry}
}
