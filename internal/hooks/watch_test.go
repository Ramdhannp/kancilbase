package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout menunggu %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWatchHotReload(t *testing.T) {
	dir := writeHooks(t, map[string]string{"a.js": `routerAdd("GET", "/a", (e) => 1);`})
	store, err := NewStore(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	reloads := make(chan ReloadEvent, 10)
	go func() {
		store.Watch(ctx, WatchOptions{Interval: 15 * time.Millisecond, Debounce: 150 * time.Millisecond, OnReload: func(ev ReloadEvent) { reloads <- ev }})
		close(stopped)
	}()
	waitFor(t, "watcher aktif", store.Watching)

	// Tulis atomik (berkas sementara non-.js lalu rename): os.WriteFile memotong berkas dulu baru mengisi,
	// sehingga watcher yang memindai di antaranya bisa memuat berkas kosong (0 route). Rename menjamin
	// watcher hanya pernah melihat isi lama atau isi baru yang utuh.
	write := func(name, src string) {
		tmp := filepath.Join(dir, name+".tmp")
		if err := os.WriteFile(tmp, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	next := func() ReloadEvent {
		select {
		case ev := <-reloads:
			return ev
		case <-time.After(3 * time.Second):
			t.Fatal("tidak ada muat ulang")
			return ReloadEvent{}
		}
	}

	// Simpan berkali-kali dengan cepat (seperti editor) → satu muat ulang saja.
	// Dua simpan beruntun tanpa jeda buatan: tidak ada ketergantungan pada ketepatan timer.
	write("a.js", `routerAdd("GET", "/a", (e) => 2);`)
	write("a.js", `routerAdd("GET", "/a", (e) => 3); routerAdd("GET", "/a2", (e) => 3);`)
	ev := next()
	if ev.Trigger != TriggerWatcher || strings.Join(ev.Changed, ",") != "a.js" || ev.Status != "ok" || ev.Loaded != 1 {
		t.Fatalf("event: %+v", ev)
	}
	if n := len(store.Current().Routes()); n != 2 {
		t.Fatalf("registry belum terbarui: %d route", n)
	}
	select {
	case extra := <-reloads:
		t.Fatalf("debounce gagal, muat ulang ganda: %+v", extra)
	case <-time.After(400 * time.Millisecond): // > debounce + interval: tidak ada muat ulang susulan
	}

	// File baru yang rusak → partial; file lain tetap terlayani.
	write("b.ts", `const x: number = ;`)
	ev = next()
	if ev.Status != "partial" || strings.Join(ev.Changed, ",") != "b.ts" || strings.Join(ev.Failed, ",") != "b.ts" {
		t.Fatalf("partial: %+v", ev)
	}
	if n := len(store.Current().Routes()); n != 2 {
		t.Fatalf("file sehat ikut hilang: %d", n)
	}

	// Hapus file → muat ulang, file tidak lagi terdaftar. File lain (bukan .js/.ts) diabaikan.
	write("catatan.md", "abaikan")
	if err := os.Remove(filepath.Join(dir, "b.ts")); err != nil {
		t.Fatal(err)
	}
	ev = next()
	if strings.Join(ev.Changed, ",") != "b.ts" || ev.Status != "ok" || len(store.Current().Files) != 1 {
		t.Fatalf("hapus: %+v", ev)
	}

	cancel()
	<-stopped
	if store.Watching() {
		t.Fatal("Watching harus false setelah berhenti")
	}
	evs := store.Events()
	if len(evs) != 4 || evs[0].Trigger != TriggerWatcher || evs[3].Trigger != TriggerStartup {
		t.Fatalf("riwayat: %+v", evs)
	}
}

func TestReloadHistoryBounded(t *testing.T) {
	store, err := NewStore(Options{Dir: writeHooks(t, map[string]string{"a.js": "1"})})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxReloadEvents+5; i++ {
		if _, err := store.Reload(); err != nil {
			t.Fatal(err)
		}
	}
	evs := store.Events()
	if len(evs) != MaxReloadEvents || evs[0].Trigger != TriggerManual || evs[0].ID != "rl_26" {
		t.Fatalf("%d %+v", len(evs), evs[0])
	}
}
