package storage

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ChunkSize adalah ukuran potongan di _file_chunks. Semua potongan kecuali yang terakhir berukuran
// persis ChunkSize; Open memakai ini untuk menghitung potongan dari posisi (Range/Seek) tanpa tabel
// indeks. Jangan diubah untuk data yang sudah ada tanpa migrasi data.
const ChunkSize = 256 << 10

// DefaultPostgresMaxSize batas bawaan driver Postgres (storage.postgres.max_size_mb = 5).
const DefaultPostgresMaxSize = 5 << 20

// Postgres menyimpan isi berkas sebagai potongan bytea di _file_chunks: multi-instance berjalan tanpa
// layanan tambahan, dengan harga ukuran database dan backup.
type Postgres struct {
	pool *pgxpool.Pool
	max  int64
}

// NewPostgres membatasi isi per berkas ke maxSize byte (<= 0 memakai DefaultPostgresMaxSize).
func NewPostgres(pool *pgxpool.Pool, maxSize int64) *Postgres {
	if maxSize <= 0 {
		maxSize = DefaultPostgresMaxSize
	}
	return &Postgres{pool: pool, max: maxSize}
}

func (p *Postgres) Name() string { return DriverPostgres }

// MaxSize batas ukuran berkas untuk driver ini.
func (p *Postgres) MaxSize() int64 { return p.max }

// Put menulis semua potongan di satu transaksi: gagal di tengah (termasuk melebihi batas) berarti
// ROLLBACK dan tidak ada potongan tersisa. Baris _files harus sudah ada dan ber-driver postgres
// (foreign key dan trigger di migrasi 0011 menolak selain itu).
func (p *Postgres) Put(ctx context.Context, obj Object, r io.Reader, opts PutOptions) (PutResult, error) {
	if obj.ID == "" {
		return PutResult{}, errors.New("storage: id berkas kosong")
	}
	m := newMeter(&ctxReader{ctx: ctx, r: r}, minPositive(opts.MaxBytes, p.max))
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return PutResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op setelah Commit

	buf := make([]byte, ChunkSize)
	for idx := 0; ; idx++ {
		n, rerr := io.ReadFull(m, buf)
		if n > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO _file_chunks (file_id, chunk_index, data) VALUES ($1, $2, $3)`, obj.ID, idx, buf[:n]); err != nil {
				return PutResult{}, chunkError(obj.ID, err)
			}
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			return PutResult{}, rerr
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return PutResult{}, err
	}
	return m.result(), nil
}

// chunkError menerjemahkan pelanggaran constraint menjadi pesan yang jelas bagi pemanggil.
func chunkError(id string, err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23503": // foreign_key_violation
			return fmt.Errorf("storage: baris _files %s belum ada: %w", id, err)
		case "23505": // unique_violation
			return fmt.Errorf("%w: berkas %s sudah punya isi", ErrExists, id)
		case "23514": // check_violation (trigger driver)
			return fmt.Errorf("storage: berkas %s bukan ber-driver postgres: %w", id, err)
		}
	}
	return err
}

// Open membaca potongan satu per satu sesuai kebutuhan; memori tetap satu potongan.
func (p *Postgres) Open(ctx context.Context, obj Object) (ReadSeekCloser, error) {
	if obj.ID == "" {
		return nil, errors.New("storage: id berkas kosong")
	}
	if obj.Size < 0 {
		return nil, fmt.Errorf("%w: ukuran negatif", ErrCorrupt)
	}
	if obj.Size > 0 {
		// Potongan pertama harus ada; jika tidak, berkas dianggap hilang (bukan rusak di tengah baca).
		var one int
		err := p.pool.QueryRow(ctx, `SELECT 1 FROM _file_chunks WHERE file_id = $1 AND chunk_index = 0`, obj.ID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
	}
	return &chunkReader{ctx: ctx, pool: p.pool, id: obj.ID, size: obj.Size, cur: -1}, nil
}

func (p *Postgres) Delete(ctx context.Context, obj Object) error {
	if obj.ID == "" {
		return errors.New("storage: id berkas kosong")
	}
	_, err := p.pool.Exec(ctx, `DELETE FROM _file_chunks WHERE file_id = $1`, obj.ID)
	return err
}

func (p *Postgres) Check(ctx context.Context) error {
	var ok bool
	if err := p.pool.QueryRow(ctx, `SELECT to_regclass('_file_chunks') IS NOT NULL`).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("storage: tabel _file_chunks belum ada (jalankan migrasi)")
	}
	return nil
}

// chunkReader membaca isi berkas dari _file_chunks sebagai ReadSeeker.
type chunkReader struct {
	ctx  context.Context
	pool *pgxpool.Pool
	id   string
	size int64

	pos    int64
	cur    int    // indeks potongan di buf; -1 = belum ada
	buf    []byte // isi potongan cur
	closed bool
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if c.closed {
		return 0, errors.New("storage: pembaca sudah ditutup")
	}
	if c.pos >= c.size {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	idx := int(c.pos / ChunkSize)
	if idx != c.cur {
		if err := c.load(idx); err != nil {
			return 0, err
		}
	}
	off := int(c.pos - int64(idx)*ChunkSize)
	n := copy(p, c.buf[off:])
	if n == 0 {
		// Seharusnya mustahil karena load memeriksa panjang; jangan sampai pembaca berputar tanpa maju.
		return 0, fmt.Errorf("%w: potongan %d kosong di posisi %d", ErrCorrupt, idx, c.pos)
	}
	c.pos += int64(n)
	return n, nil
}

// load mengambil potongan idx dan memastikan panjangnya sesuai ukuran berkas.
func (c *chunkReader) load(idx int) error {
	var data []byte
	err := c.pool.QueryRow(c.ctx, `SELECT data FROM _file_chunks WHERE file_id = $1 AND chunk_index = $2`, c.id, idx).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: potongan %d hilang", ErrCorrupt, idx)
	}
	if err != nil {
		return err
	}
	want := c.size - int64(idx)*ChunkSize
	if want > ChunkSize {
		want = ChunkSize
	}
	if int64(len(data)) != want {
		return fmt.Errorf("%w: potongan %d berukuran %d, seharusnya %d", ErrCorrupt, idx, len(data), want)
	}
	c.cur, c.buf = idx, data
	return nil
}

func (c *chunkReader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = c.pos + offset
	case io.SeekEnd:
		abs = c.size + offset
	default:
		return 0, errors.New("storage: whence tidak valid")
	}
	if abs < 0 {
		return 0, errors.New("storage: posisi negatif")
	}
	c.pos = abs
	return abs, nil
}

func (c *chunkReader) Close() error {
	c.closed = true
	c.buf = nil
	return nil
}
