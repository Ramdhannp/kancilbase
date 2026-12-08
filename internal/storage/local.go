package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Local menyimpan berkas di folder disk. Cocok untuk satu instance atau volume bersama.
type Local struct {
	root string
}

// NewLocal memakai root sebagai folder dasar. Folder dibuat saat pertama kali ditulis (atau oleh
// Check), bukan saat startup, supaya server yang tidak memakai berkas tidak meninggalkan folder kosong.
func NewLocal(root string) (*Local, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("storage: folder penyimpanan lokal kosong")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return &Local{root: abs}, nil
}

func (l *Local) Name() string { return DriverLocal }

// Root adalah folder dasar absolut.
func (l *Local) Root() string { return l.root }

// path mengubah key menjadi path di dalam root. ValidKey sudah menolak "..", jadi pemeriksaan awalan
// di sini hanya jaring pengaman kedua.
func (l *Local) path(key string) (string, error) {
	if err := ValidKey(key); err != nil {
		return "", err
	}
	p := filepath.Join(l.root, filepath.FromSlash(key))
	if !strings.HasPrefix(p, l.root+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: keluar dari folder penyimpanan", ErrBadKey)
	}
	return p, nil
}

// Put menulis ke berkas sementara di folder tujuan lalu me-rename, jadi pembaca tidak pernah melihat
// berkas setengah jadi dan kegagalan tidak meninggalkan sisa.
func (l *Local) Put(ctx context.Context, obj Object, r io.Reader, opts PutOptions) (res PutResult, err error) {
	final, err := l.path(obj.Key)
	if err != nil {
		return PutResult{}, err
	}
	if _, err := os.Lstat(final); err == nil {
		return PutResult{}, ErrExists
	}
	dir := filepath.Dir(final)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return PutResult{}, err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return PutResult{}, err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	m := newMeter(&ctxReader{ctx: ctx, r: r}, opts.MaxBytes)
	if _, err = io.Copy(tmp, m); err != nil {
		return PutResult{}, err
	}
	if err = tmp.Sync(); err != nil {
		return PutResult{}, err
	}
	if err = tmp.Close(); err != nil {
		return PutResult{}, err
	}
	if err = os.Chmod(tmp.Name(), 0o640); err != nil {
		return PutResult{}, err
	}
	if _, serr := os.Lstat(final); serr == nil {
		err = ErrExists
		return PutResult{}, err
	}
	if err = os.Rename(tmp.Name(), final); err != nil {
		return PutResult{}, err
	}
	return m.result(), nil
}

func (l *Local) Open(_ context.Context, obj Object) (ReadSeekCloser, error) {
	p, err := l.path(obj.Key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

func (l *Local) Delete(_ context.Context, obj Object) error {
	p, err := l.path(obj.Key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Check menulis dan menghapus berkas uji kecil di root: membuktikan folder ada dan bisa ditulis.
func (l *Local) Check(_ context.Context) error {
	if err := os.MkdirAll(l.root, 0o750); err != nil {
		return err
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	p := filepath.Join(l.root, ".kancil-check-"+hex.EncodeToString(b[:]))
	if err := os.WriteFile(p, []byte("ok"), 0o600); err != nil {
		return fmt.Errorf("storage: folder %s tidak bisa ditulis: %w", l.root, err)
	}
	return os.Remove(p)
}

// ctxReader menghentikan penyalinan begitu context dibatalkan (klien memutus upload).
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
