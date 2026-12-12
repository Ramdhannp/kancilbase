package hooks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Status eksekusi (sama dengan ExecutionStatus di admin UI).
const (
	ExecOK      = "ok"
	ExecError   = "error"
	ExecTimeout = "timeout"
	ExecSkipped = "skipped"
)

// Execution satu pemanggilan handler hook, endpoint kustom, atau job cron.
type Execution struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	File       string    `json:"file"`
	Line       int       `json:"line,omitempty"`
	Target     string    `json:"target"` // "onRecordBeforeCreate posts", "GET /api/x", "cron cleanup"
	Kind       Kind      `json:"kind"`
	Status     string    `json:"status"`
	DurationMs int64     `json:"durationMs"`
	Message    string    `json:"message,omitempty"`
	RolledBack bool      `json:"rolledBack,omitempty"`
	RequestID  string    `json:"requestId,omitempty"`
	RecordID   string    `json:"recordId,omitempty"`
	Actor      string    `json:"actor,omitempty"` // anon | users:<id> | superuser | cron
	Stack      string    `json:"stack,omitempty"`
	Output     []string  `json:"output,omitempty"`
}

// MaxExecutions jumlah eksekusi terakhir yang disimpan di memori.
const MaxExecutions = 200

// ExecLog menyimpan eksekusi terakhir (ring buffer) dan meneruskannya ke Sink (mis. _logs).
type ExecLog struct {
	mu    sync.Mutex
	items []Execution
	sink  func(context.Context, Execution)
}

// SetSink memasang tujuan tambahan untuk setiap eksekusi (dipanggil sinkron, setelah redaksi).
func (l *ExecLog) SetSink(fn func(context.Context, Execution)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sink = fn
}

// Add mencatat eksekusi. Teks bebas (pesan, stack, output) disamarkan dulu.
func (l *ExecLog) Add(ctx context.Context, ex Execution) {
	if l == nil {
		return
	}
	if ex.ID == "" {
		ex.ID = "ex_" + randomID()
	}
	ex.Message = RedactText(ex.Message)
	ex.Stack = RedactText(ex.Stack)
	for i, o := range ex.Output {
		ex.Output[i] = RedactText(o)
	}
	l.mu.Lock()
	l.items = append(l.items, ex)
	if len(l.items) > MaxExecutions {
		l.items = l.items[len(l.items)-MaxExecutions:]
	}
	sink := l.sink
	l.mu.Unlock()
	if sink != nil {
		sink(ctx, ex)
	}
}

// List eksekusi terbaru dulu, opsional disaring status dan/atau file.
func (l *ExecLog) List(status, file string, limit int) []Execution {
	out := []Execution{}
	if l == nil {
		return out
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.items) - 1; i >= 0; i-- {
		ex := l.items[i]
		if (status != "" && ex.Status != status) || (file != "" && ex.File != file) {
			continue
		}
		out = append(out, ex)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out
}

// HookExecKind penanda baris _logs berisi eksekusi hook yang gagal.
const HookExecKind = "hook_exec"

// LogsSink menulis eksekusi yang gagal (error/timeout; skipped sebagai warn) ke _logs memakai pool, bukan transaksi
// operasi, sehingga catatannya tetap ada walau operasinya di-ROLLBACK. Eksekusi sukses hanya
// disimpan di memori supaya tidak menambah tulisan di setiap request.
func LogsSink(pool *pgxpool.Pool, logger *slog.Logger) func(context.Context, Execution) {
	if logger == nil {
		logger = slog.Default()
	}
	return func(ctx context.Context, ex Execution) {
		if ex.Status == ExecOK {
			return
		}
		data, _ := json.Marshal(struct {
			Kind   string `json:"kind"`
			Action string `json:"action"`
			Execution
		}{HookExecKind, "hook.exec", ex})
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		level := "error"
		if ex.Status == ExecSkipped {
			level = "warn"
		}
		if _, err := pool.Exec(c, `INSERT INTO _logs (level, message, latency_ms, data) VALUES ($1, $2, $3, $4)`,
			level, "hook "+ex.Status+": "+ex.Target, ex.DurationMs, data); err != nil {
			logger.Error("gagal menulis log hook", "err", err)
		}
	}
}

func randomID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Mask pengganti nilai rahasia (sama dengan admin UI).
const Mask = "••••••"

var (
	reBearer = regexp.MustCompile(`(Bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	reJWT    = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\b`)
	reKV     = regexp.MustCompile(`(?i)\b(password|secret|token|api[_-]?key)(\s*[=:]\s*)([^\s,;&"']+)`)
)

// RedactText menyamarkan Bearer token, JWT, dan pasangan password/secret/token/apikey=nilai
// di teks bebas (aturan sama dengan redactText di admin UI).
func RedactText(s string) string {
	if s == "" {
		return s
	}
	s = reBearer.ReplaceAllString(s, "${1}"+Mask)
	s = reJWT.ReplaceAllString(s, Mask)
	return reKV.ReplaceAllString(s, "${1}${2}"+Mask)
}

type metaKey struct{}

// RequestMeta identitas request untuk catatan eksekusi.
type RequestMeta struct {
	RequestID string
	Actor     string
}

// WithMeta menyertakan id request dan pelaku ke context eksekusi hook.
func WithMeta(ctx context.Context, m RequestMeta) context.Context {
	return context.WithValue(ctx, metaKey{}, m)
}

// MetaFrom id request dan pelaku yang dipasang WithMeta di context (kosong bila tidak ada). Dipakai
// kode plugin untuk menandai catatan/log dengan request yang memicu hook.
func MetaFrom(ctx context.Context) RequestMeta { return metaFrom(ctx) }

func metaFrom(ctx context.Context) RequestMeta {
	m, _ := ctx.Value(metaKey{}).(RequestMeta)
	return m
}
