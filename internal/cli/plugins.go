package cli

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/midtrans"
	"github.com/Ramdhannp/kancilbase/internal/plugins/otpwhatsapp"
	"github.com/Ramdhannp/kancilbase/internal/plugins/xendit"
)

// builtinPlugins plugin yang dikompilasi ke binary. Plugin resmi ditambahkan di sini; semuanya
// nonaktif sampai admin mengaktifkannya (plugin pembayaran juga butuh kunci API; lihat docs/plugin-midtrans.md, docs/plugin-xendit.md, dan docs/plugin-otp-whatsapp.md).
func builtinPlugins() []plugins.Plugin {
	return []plugins.Plugin{midtrans.New(midtrans.Options{}), xendit.New(xendit.Options{}), otpwhatsapp.New(otpwhatsapp.Options{})}
}

// startPlugins memuat plugin ke registri, menyelaraskannya dengan _plugins (baris baru nonaktif,
// status aktif dari database) lalu terus memeriksa perubahan dari instance lain. Plugin yang gagal
// dimuat dilewati dan dicatat; kegagalan database saat startup tidak menahan server: plugin tetap
// nonaktif dan putaran berikutnya mencoba lagi.
func startPlugins(ctx context.Context, reg *plugins.Registry, pool *pgxpool.Pool, list []plugins.Plugin, log *slog.Logger) {
	for _, p := range list {
		if err := reg.Load(p); err != nil {
			log.Error("plugin gagal dimuat; dilewati", "err", err)
		}
	}
	l := &plugins.Loader{Registry: reg, Pool: pool, Logger: log}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := l.Start(sctx); err != nil {
		log.Warn("plugin: penyelarasan awal dengan _plugins gagal; plugin tetap nonaktif sampai berhasil", "err", err)
	}
	go l.Run(ctx)
}
