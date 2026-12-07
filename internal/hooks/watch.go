package hooks

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// WatchOptions pengaturan watcher hot reload.
type WatchOptions struct {
	// Interval jarak antar pemeriksaan folder (default 300 ms).
	Interval time.Duration
	// Debounce perubahan dianggap selesai bila folder tidak berubah selama ini (default 300 ms),
	// supaya editor yang menyimpan beberapa kali berturut-turut hanya memicu satu muat ulang.
	Debounce time.Duration
	// OnReload dipanggil setelah setiap muat ulang dari watcher (opsional).
	OnReload func(ReloadEvent)
}

type fileStamp struct {
	size int64
	mod  time.Time
}

// snapshot sidik jari folder hooks: path → ukuran + waktu ubah (file yang ikut dimuat saja).
func (s *Store) snapshot() map[string]fileStamp {
	dir := s.opts.Dir
	if dir == "" {
		dir = DefaultDir
	}
	paths, err := listFiles(dir)
	if err != nil {
		return nil
	}
	out := make(map[string]fileStamp, len(paths))
	for _, p := range paths {
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			out[p] = fileStamp{info.Size(), info.ModTime()}
		}
	}
	return out
}

func diffStamps(a, b map[string]fileStamp) []string {
	var out []string
	for p, sa := range a {
		if sb, ok := b[p]; !ok || sb != sa {
			out = append(out, p)
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Watch memantau folder hooks (polling, juga jalan di volume Docker/WSL yang tidak mengirim
// event inotify) dan memuat ulang saat ada file .js/.ts ditambah, diubah, atau dihapus. Hanya
// untuk mode development. Berhenti saat ctx dibatalkan.
func (s *Store) Watch(ctx context.Context, opts WatchOptions) {
	if opts.Interval <= 0 {
		opts.Interval = 300 * time.Millisecond
	}
	if opts.Debounce <= 0 {
		opts.Debounce = 300 * time.Millisecond
	}
	s.watching.Store(true)
	defer s.watching.Store(false)

	last := s.snapshot()
	var pending []string // file berubah yang belum dimuat ulang
	var settleAt time.Time
	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		now := s.snapshot()
		if changed := diffStamps(last, now); len(changed) > 0 {
			pending = mergeSorted(pending, changed)
			last = now
			settleAt = time.Now().Add(opts.Debounce)
			continue
		}
		if len(pending) > 0 && !time.Now().Before(settleAt) {
			_, _ = s.ReloadWith(TriggerWatcher, pending)
			if opts.OnReload != nil {
				if evs := s.Events(); len(evs) > 0 {
					opts.OnReload(evs[0])
				}
			}
			pending = nil
		}
	}
}

func mergeSorted(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, xs := range [][]string{a, b} {
		for _, x := range xs {
			if !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
	}
	sort.Strings(out)
	return out
}
