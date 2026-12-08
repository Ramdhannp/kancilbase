package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

func randBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// target membungkus satu driver beserta cara membuat Object baru (postgres butuh baris _files).
type target struct {
	name string
	d    Driver
	// newObj menyiapkan Object baru; size dipakai untuk Open (postgres).
	newObj func(t *testing.T) Object
	// bigSize ukuran yang melewati batas internal driver (banyak potongan / banyak bagian multipart).
	bigSize int
	// leftover menghitung sisa objek di penyimpanan (harus 0 setelah Put gagal / Delete).
	leftover func(t *testing.T) int
}

// runConformance menjalankan perilaku yang harus sama di semua driver.
func runConformance(t *testing.T, tg target) {
	ctx := context.Background()
	reopen := func(t *testing.T, obj Object, data []byte) []byte {
		t.Helper()
		obj.Size = int64(len(data))
		rc, err := tg.d.Open(ctx, obj)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer rc.Close()
		got, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		return got
	}

	t.Run("put dan baca kembali", func(t *testing.T) {
		for _, size := range []int{1, 1000, ChunkSize - 1, ChunkSize, ChunkSize + 1, 3*ChunkSize + 17} {
			data := randBytes(t, size)
			obj := tg.newObj(t)
			res, err := tg.d.Put(ctx, obj, bytes.NewReader(data), PutOptions{ContentType: "image/png"})
			if err != nil {
				t.Fatalf("put %d: %v", size, err)
			}
			if res.Size != int64(size) || res.SHA256 != sum(data) {
				t.Fatalf("put %d: hasil %+v", size, res)
			}
			if got := reopen(t, obj, data); !bytes.Equal(got, data) {
				t.Fatalf("isi berbeda untuk ukuran %d", size)
			}
		}
	})

	t.Run("berkas kosong", func(t *testing.T) {
		obj := tg.newObj(t)
		res, err := tg.d.Put(ctx, obj, bytes.NewReader(nil), PutOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Size != 0 || res.SHA256 != sum(nil) {
			t.Fatalf("hasil: %+v", res)
		}
		if tg.name != DriverPostgres { // postgres: nol potongan, Open tidak bisa membedakan "ada" dari "hilang"
			if got := reopen(t, obj, nil); len(got) != 0 {
				t.Fatalf("isi: %q", got)
			}
		}
	})

	t.Run("seek dan rentang", func(t *testing.T) {
		data := randBytes(t, 2*ChunkSize+500)
		obj := tg.newObj(t)
		if _, err := tg.d.Put(ctx, obj, bytes.NewReader(data), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		obj.Size = int64(len(data))
		rc, err := tg.d.Open(ctx, obj)
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		for _, c := range []struct{ off, n int }{{0, 10}, {ChunkSize - 5, 10}, {ChunkSize, 20}, {2*ChunkSize - 1, 3}, {len(data) - 7, 7}} {
			if _, err := rc.Seek(int64(c.off), io.SeekStart); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, c.n)
			if _, err := io.ReadFull(rc, buf); err != nil {
				t.Fatalf("baca di %d: %v", c.off, err)
			}
			if !bytes.Equal(buf, data[c.off:c.off+c.n]) {
				t.Fatalf("rentang %d+%d salah", c.off, c.n)
			}
		}
		end, err := rc.Seek(0, io.SeekEnd)
		if err != nil || end != int64(len(data)) {
			t.Fatalf("seek end: %d %v", end, err)
		}
		if n, err := rc.Read(make([]byte, 4)); n != 0 || err != io.EOF {
			t.Fatalf("baca di akhir: %d %v", n, err)
		}
		if _, err := rc.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if err := iotest.TestReader(rc, data); err != nil {
			t.Fatalf("kontrak io.Reader/Seeker: %v", err)
		}
	})

	t.Run("sumber yang mengembalikan potongan kecil", func(t *testing.T) {
		data := randBytes(t, ChunkSize+4096)
		obj := tg.newObj(t)
		if _, err := tg.d.Put(ctx, obj, iotest.OneByteReader(bytes.NewReader(data)), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		if got := reopen(t, obj, data); !bytes.Equal(got, data) {
			t.Fatal("isi berbeda")
		}
	})

	t.Run("batas ukuran", func(t *testing.T) {
		data := randBytes(t, 5000)
		// Tepat di batas: lolos.
		okObj := tg.newObj(t)
		if _, err := tg.d.Put(ctx, okObj, bytes.NewReader(data), PutOptions{MaxBytes: 5000}); err != nil {
			t.Fatalf("tepat di batas: %v", err)
		}
		// Satu byte di atas: ditolak, tidak ada sisa.
		before := tg.leftover(t)
		obj := tg.newObj(t)
		_, err := tg.d.Put(ctx, obj, bytes.NewReader(data), PutOptions{MaxBytes: 4999})
		var tl *TooLargeError
		if !errors.Is(err, ErrTooLarge) || !errors.As(err, &tl) || tl.Limit != 4999 {
			t.Fatalf("seharusnya TooLargeError{4999}: %v", err)
		}
		if got := tg.leftover(t); got != before {
			t.Fatalf("sisa setelah gagal: %d (sebelumnya %d)", got, before)
		}
		obj.Size = 5000
		if _, err := tg.d.Open(ctx, obj); !errors.Is(err, ErrNotFound) {
			t.Fatalf("open setelah gagal: %v", err)
		}
	})

	t.Run("batas ukuran pada berkas besar", func(t *testing.T) {
		before := tg.leftover(t)
		obj := tg.newObj(t)
		data := randBytes(t, tg.bigSize)
		_, err := tg.d.Put(ctx, obj, bytes.NewReader(data), PutOptions{MaxBytes: int64(tg.bigSize - 10)})
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("seharusnya ErrTooLarge: %v", err)
		}
		if got := tg.leftover(t); got != before {
			t.Fatalf("sisa setelah gagal: %d (sebelumnya %d)", got, before)
		}
	})

	t.Run("sumber error di tengah", func(t *testing.T) {
		before := tg.leftover(t)
		obj := tg.newObj(t)
		boom := errors.New("koneksi klien putus")
		r := io.MultiReader(bytes.NewReader(randBytes(t, ChunkSize+100)), iotest.ErrReader(boom))
		if _, err := tg.d.Put(ctx, obj, r, PutOptions{}); !errors.Is(err, boom) {
			t.Fatalf("seharusnya meneruskan error sumber: %v", err)
		}
		if got := tg.leftover(t); got != before {
			t.Fatalf("sisa setelah gagal: %d (sebelumnya %d)", got, before)
		}
	})

	t.Run("context dibatalkan", func(t *testing.T) {
		before := tg.leftover(t)
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := tg.d.Put(cctx, tg.newObj(t), bytes.NewReader(randBytes(t, 100)), PutOptions{}); err == nil {
			t.Fatal("seharusnya gagal")
		}
		if got := tg.leftover(t); got != before {
			t.Fatalf("sisa setelah batal: %d (sebelumnya %d)", got, before)
		}
	})

	t.Run("berkas besar", func(t *testing.T) {
		data := randBytes(t, tg.bigSize)
		obj := tg.newObj(t)
		res, err := tg.d.Put(ctx, obj, bytes.NewReader(data), PutOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Size != int64(len(data)) || res.SHA256 != sum(data) {
			t.Fatalf("hasil: %+v", res)
		}
		if got := reopen(t, obj, data); !bytes.Equal(got, data) {
			t.Fatal("isi berbeda")
		}
	})

	t.Run("hapus idempoten", func(t *testing.T) {
		data := randBytes(t, 3000)
		obj := tg.newObj(t)
		if _, err := tg.d.Put(ctx, obj, bytes.NewReader(data), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		before := tg.leftover(t)
		if err := tg.d.Delete(ctx, obj); err != nil {
			t.Fatal(err)
		}
		if got := tg.leftover(t); got != before-1 {
			t.Fatalf("setelah hapus: %d, seharusnya %d", got, before-1)
		}
		obj.Size = int64(len(data))
		if _, err := tg.d.Open(ctx, obj); !errors.Is(err, ErrNotFound) {
			t.Fatalf("open setelah hapus: %v", err)
		}
		if err := tg.d.Delete(ctx, obj); err != nil {
			t.Fatalf("hapus kedua kali: %v", err)
		}
	})

	t.Run("check", func(t *testing.T) {
		if err := tg.d.Check(ctx); err != nil {
			t.Fatal(err)
		}
	})
}

func TestValidKey(t *testing.T) {
	good := []string{"a", "ab/cd.jpg", "2026/12/abc-123_x.png", strings.Repeat("a", 512)}
	bad := []string{"", "/abs", "a/", "a//b", "../x", "a/../b", "a/./b", ".", "..", "a\\b", "a\x00b", "a\nb", "a\x7fb", strings.Repeat("a", 513)}
	for _, k := range good {
		if err := ValidKey(k); err != nil {
			t.Errorf("%q seharusnya valid: %v", k, err)
		}
	}
	for _, k := range bad {
		if err := ValidKey(k); !errors.Is(err, ErrBadKey) {
			t.Errorf("%q seharusnya ErrBadKey: %v", k, err)
		}
	}
}

func TestMeter(t *testing.T) {
	data := []byte("halo dunia")
	m := newMeter(bytes.NewReader(data), 0)
	if _, err := io.Copy(io.Discard, m); err != nil {
		t.Fatal(err)
	}
	if r := m.result(); r.Size != 10 || r.SHA256 != sum(data) {
		t.Fatalf("hasil: %+v", r)
	}
	// Tepat di batas lolos; satu lebih ditolak dan tidak ada byte lebih yang diteruskan.
	if _, err := io.Copy(io.Discard, newMeter(bytes.NewReader(data), 10)); err != nil {
		t.Fatalf("tepat di batas: %v", err)
	}
	var sink bytes.Buffer
	_, err := io.Copy(&sink, newMeter(bytes.NewReader(data), 9))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("di atas batas: %v", err)
	}
	if sink.Len() > 9 {
		t.Fatalf("meneruskan %d byte melewati batas 9", sink.Len())
	}
}

func TestMinPositive(t *testing.T) {
	for _, c := range []struct{ a, b, want int64 }{{0, 0, 0}, {5, 0, 5}, {0, 7, 7}, {5, 7, 5}, {9, 7, 7}, {-1, 7, 7}, {-1, -1, 0}} {
		if got := minPositive(c.a, c.b); got != c.want {
			t.Errorf("minPositive(%d,%d)=%d, seharusnya %d", c.a, c.b, got, c.want)
		}
	}
}

func TestManager(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	pg := NewPostgres(nil, 0)
	m, err := NewManager(DriverLocal, l, pg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Default().Name() != DriverLocal {
		t.Fatalf("bawaan: %s", m.Default().Name())
	}
	if d, err := m.For(DriverPostgres); err != nil || d.Name() != DriverPostgres {
		t.Fatalf("for postgres: %v %v", d, err)
	}
	if _, err := m.For(DriverS3); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("for s3 (tidak terkonfigurasi): %v", err)
	}
	if got := strings.Join(m.Names(), ","); got != "local,postgres" {
		t.Fatalf("names: %s", got)
	}
	if _, err := NewManager(DriverS3, l); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("bawaan tidak terdaftar: %v", err)
	}
	if _, err := NewManager(DriverLocal, l, l); err == nil {
		t.Fatal("driver ganda seharusnya ditolak")
	}
}

func TestLocalDriver(t *testing.T) {
	root := t.TempDir()
	d, err := NewLocal(filepath.Join(root, "belum", "ada"))
	if err != nil {
		t.Fatal(err)
	}
	counter := 0
	runConformance(t, target{
		name: DriverLocal,
		d:    d,
		newObj: func(t *testing.T) Object {
			counter++
			return Object{Key: "ab/" + strings.Repeat("x", 3) + string(rune('a'+counter%26)) + string(rune('a'+counter/26)) + ".bin"}
		},
		bigSize:  3*ChunkSize + 123,
		leftover: func(t *testing.T) int { return countFiles(t, d.Root()) },
	})

	ctx := context.Background()
	t.Run("key berbahaya ditolak di semua operasi", func(t *testing.T) {
		for _, k := range []string{"", "../luar", "/etc/passwd", "a/../../b", "a\\b"} {
			if _, err := d.Put(ctx, Object{Key: k}, strings.NewReader("x"), PutOptions{}); !errors.Is(err, ErrBadKey) {
				t.Errorf("put %q: %v", k, err)
			}
			if _, err := d.Open(ctx, Object{Key: k}); !errors.Is(err, ErrBadKey) {
				t.Errorf("open %q: %v", k, err)
			}
			if err := d.Delete(ctx, Object{Key: k}); !errors.Is(err, ErrBadKey) {
				t.Errorf("delete %q: %v", k, err)
			}
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(d.Root()), "luar")); err == nil {
			t.Error("berkas tertulis di luar root")
		}
	})

	t.Run("tidak menimpa objek yang ada", func(t *testing.T) {
		obj := Object{Key: "dup/satu.bin"}
		if _, err := d.Put(ctx, obj, strings.NewReader("pertama"), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Put(ctx, obj, strings.NewReader("kedua"), PutOptions{}); !errors.Is(err, ErrExists) {
			t.Fatalf("seharusnya ErrExists: %v", err)
		}
		rc, _ := d.Open(ctx, obj)
		got, _ := io.ReadAll(rc)
		rc.Close()
		if string(got) != "pertama" {
			t.Fatalf("isi tertimpa: %q", got)
		}
	})

	t.Run("tanpa berkas sementara dan izin tertutup", func(t *testing.T) {
		obj := Object{Key: "izin/a.bin"}
		if _, err := d.Put(ctx, obj, strings.NewReader("x"), PutOptions{}); err != nil {
			t.Fatal(err)
		}
		_ = filepath.WalkDir(d.Root(), func(p string, e os.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(e.Name(), ".tmp-") {
				t.Errorf("berkas sementara tersisa: %s", p)
			}
			return nil
		})
		st, err := os.Stat(filepath.Join(d.Root(), "izin", "a.bin"))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm()&0o007 != 0 {
			t.Errorf("izin terbuka untuk 'other': %v", st.Mode())
		}
	})

	t.Run("folder bukan berkas biasa tidak dibuka", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(d.Root(), "folder"), 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Open(ctx, Object{Key: "folder"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("seharusnya ErrNotFound: %v", err)
		}
	})

	t.Run("root kosong ditolak", func(t *testing.T) {
		if _, err := NewLocal("  "); err == nil {
			t.Fatal("seharusnya error")
		}
	})
}

// countFiles menghitung berkas biasa (di luar .kancil-check) di bawah root.
func countFiles(t *testing.T, root string) int {
	t.Helper()
	n := 0
	_ = filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			n++
		}
		return nil
	})
	return n
}

// zeroReader menghasilkan n byte nol tanpa menampung apa pun di memori.
type zeroReader struct{ left int64 }

func (z *zeroReader) Read(p []byte) (int, error) {
	if z.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > z.left {
		p = p[:z.left]
	}
	clear(p)
	z.left -= int64(len(p))
	return len(p), nil
}

// peakHeapGrowth menjalankan fn sambil mencuplik heap yang masih hidup (GC dipaksa tiap cuplikan,
// supaya sampah yang belum disapu tidak dihitung sebagai memori yang ditahan); hasilnya selisih
// puncak dari baseline.
func peakHeapGrowth(t *testing.T, fn func()) uint64 {
	t.Helper()
	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc
	var peak atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			for {
				cur := peak.Load()
				if m.HeapAlloc <= cur || peak.CompareAndSwap(cur, m.HeapAlloc) {
					break
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	fn()
	close(stop)
	<-done
	if p := peak.Load(); p > base {
		return p - base
	}
	return 0
}

// RAM tidak boleh ikut membesar mengikuti ukuran berkas (PRD: upload streaming per potongan).
func TestPutMemoryIsBounded(t *testing.T) {
	ctx := context.Background()
	const limit = 12 << 20 // jauh di bawah ukuran berkas yang ditulis

	t.Run("local 96 MiB", func(t *testing.T) {
		d, err := NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		const size = 96 << 20
		var res PutResult
		growth := peakHeapGrowth(t, func() {
			res, err = d.Put(ctx, Object{Key: "besar/nol.bin"}, &zeroReader{left: size}, PutOptions{})
		})
		if err != nil || res.Size != size {
			t.Fatalf("put: %+v %v", res, err)
		}
		if growth > limit {
			t.Fatalf("heap naik %d MiB untuk berkas %d MiB", growth>>20, size>>20)
		}
	})

	t.Run("postgres 4 MiB", func(t *testing.T) {
		pool, _ := pgSetup(t)
		d := NewPostgres(pool, 0)
		obj := Object{ID: newPGFile(t, pool, DriverPostgres)}
		const size = 4 << 20
		var res PutResult
		var err error
		growth := peakHeapGrowth(t, func() {
			res, err = d.Put(ctx, obj, &zeroReader{left: size}, PutOptions{})
		})
		if err != nil || res.Size != size {
			t.Fatalf("put: %+v %v", res, err)
		}
		// Satu potongan (256 KiB) plus overhead protokol; jauh di bawah 4 MiB isi berkas.
		if growth > 3<<20 {
			t.Fatalf("heap naik %d KiB untuk berkas %d MiB", growth>>10, size>>20)
		}
	})
}
