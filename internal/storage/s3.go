package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Config mengatur driver S3-compatible (AWS S3, MinIO, R2, dan sejenisnya).
// Kredensial berasal dari environment (lihat S3CredentialsFromEnv), tidak pernah dari _settings.
type S3Config struct {
	// Endpoint berupa URL ("https://s3.ap-southeast-1.amazonaws.com", "http://minio:9000") atau host[:port].
	// Tanpa skema dianggap HTTPS.
	Endpoint string
	Region   string
	Bucket   string
	// Prefix ditaruh di depan setiap key ("uploads/"); boleh kosong.
	Prefix string
	// PathStyle memakai host/bucket/key (MinIO, sebagian S3-compatible) alih-alih bucket.host/key.
	PathStyle bool
	AccessKey string
	SecretKey string
	// PartSize ukuran bagian multipart dalam byte untuk upload tanpa ukuran pasti. Memori puncak per
	// upload sekitar satu bagian. Minimum 5 MiB (batas S3); 0 = 8 MiB.
	PartSize uint64
	// Transport opsional untuk CA khusus atau proxy; nil memakai bawaan Go.
	Transport http.RoundTripper
}

// DefaultS3PartSize ukuran bagian multipart bawaan.
const DefaultS3PartSize = 8 << 20

// Nama variabel lingkungan kredensial S3.
const (
	EnvS3AccessKey = "KANCIL_S3_ACCESS_KEY"
	EnvS3SecretKey = "KANCIL_S3_SECRET_KEY"
)

// S3 menyimpan berkas sebagai objek di bucket.
type S3 struct {
	client   *minio.Client
	bucket   string
	prefix   string
	partSize uint64
}

// NewS3 membuat klien. Tidak ada request jaringan di sini; pakai Check untuk menguji koneksi.
func NewS3(cfg S3Config) (*S3, error) {
	host, secure, err := parseEndpoint(cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, errors.New("storage: bucket S3 kosong")
	}
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("storage: kredensial S3 belum diatur (%s dan %s)", EnvS3AccessKey, EnvS3SecretKey)
	}
	if cfg.PartSize != 0 && cfg.PartSize < 5<<20 {
		return nil, errors.New("storage: PartSize S3 minimal 5 MiB")
	}
	lookup := minio.BucketLookupAuto
	if cfg.PathStyle {
		lookup = minio.BucketLookupPath
	}
	client, err := minio.New(host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       secure,
		Region:       cfg.Region,
		BucketLookup: lookup,
		Transport:    cfg.Transport,
	})
	if err != nil {
		return nil, fmt.Errorf("storage: klien S3: %w", err)
	}
	prefix := strings.TrimLeft(cfg.Prefix, "/")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	part := cfg.PartSize
	if part == 0 {
		part = DefaultS3PartSize
	}
	return &S3{client: client, bucket: cfg.Bucket, prefix: prefix, partSize: part}, nil
}

func parseEndpoint(endpoint string) (host string, secure bool, err error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", false, errors.New("storage: endpoint S3 kosong")
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", false, fmt.Errorf("storage: endpoint S3 tidak valid: %q", endpoint)
	}
	if u.Path != "" && u.Path != "/" {
		return "", false, fmt.Errorf("storage: endpoint S3 tidak boleh memuat path: %q", endpoint)
	}
	switch u.Scheme {
	case "https":
		return u.Host, true, nil
	case "http":
		return u.Host, false, nil
	}
	return "", false, fmt.Errorf("storage: skema endpoint S3 harus http atau https: %q", endpoint)
}

func (s *S3) Name() string { return DriverS3 }

func (s *S3) name(key string) (string, error) {
	if err := ValidKey(key); err != nil {
		return "", err
	}
	return s.prefix + key, nil
}

// smallObject: berkas selebar ini atau lebih kecil dikirim dengan satu PUT (klien minio selalu memakai
// multipart bila ukuran tidak diketahui, yaitu tiga request untuk berkas 3 byte).
const smallObject = 1 << 20

// Put mengalirkan r ke bucket. Berkas kecil memakai satu PUT; yang lebih besar memakai multipart dengan
// satu bagian di memori pada satu waktu (NumThreads = 1), jadi memori tidak bergantung pada ukuran berkas.
// Gagal di tengah membatalkan multipart upload, dan objek dihapus sebagai jaring pengaman.
func (s *S3) Put(ctx context.Context, obj Object, r io.Reader, opts PutOptions) (PutResult, error) {
	name, err := s.name(obj.Key)
	if err != nil {
		return PutResult{}, err
	}
	m := newMeter(&ctxReader{ctx: ctx, r: r}, opts.MaxBytes)
	head := make([]byte, smallObject)
	n, rerr := io.ReadFull(m, head)
	switch {
	case rerr == io.EOF || rerr == io.ErrUnexpectedEOF:
		// Seluruh isi sudah terbaca: satu PUT dengan ukuran pasti.
		_, err = s.client.PutObject(ctx, s.bucket, name, bytes.NewReader(head[:n]), int64(n), minio.PutObjectOptions{ContentType: opts.ContentType})
	case rerr != nil:
		return PutResult{}, rerr
	default:
		_, err = s.client.PutObject(ctx, s.bucket, name, io.MultiReader(bytes.NewReader(head), m), -1, minio.PutObjectOptions{
			ContentType: opts.ContentType,
			PartSize:    s.partSize,
			NumThreads:  1,
		})
	}
	if err != nil {
		s.removeQuiet(name)
		var tl *TooLargeError
		if errors.As(err, &tl) {
			return PutResult{}, tl
		}
		if cerr := ctx.Err(); cerr != nil {
			return PutResult{}, cerr
		}
		return PutResult{}, fmt.Errorf("storage: upload S3: %w", err)
	}
	return m.result(), nil
}

// removeQuiet menghapus objek sisa dengan context baru (context request mungkin sudah batal).
func (s *S3) removeQuiet(name string) {
	_ = s.client.RemoveObject(context.Background(), s.bucket, name, minio.RemoveObjectOptions{})
}

// Open memastikan objek ada (satu HEAD) lalu mengembalikan pembaca yang bisa di-seek (HTTP Range).
func (s *S3) Open(ctx context.Context, obj Object) (ReadSeekCloser, error) {
	name, err := s.name(obj.Key)
	if err != nil {
		return nil, err
	}
	o, err := s.client.GetObject(ctx, s.bucket, name, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("storage: ambil objek S3: %w", err)
	}
	info, err := o.Stat()
	if err != nil {
		_ = o.Close()
		if isNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: stat objek S3: %w", err)
	}
	return &s3Reader{o: o, size: info.Size}, nil
}

// s3Reader membungkus *minio.Object: membaca di ujung berkas mengembalikan io.EOF tanpa request
// (S3 menjawab 416 untuk Range di luar ukuran, yang oleh klien bisa muncul sebagai error lain).
//
// Sengaja tidak menyematkan *minio.Object: ReadAt bawaannya tidak boleh bercampur dengan Read/Seek pada
// objek yang sama (permintaan bisa menggantung), dan penyaji HTTP hanya butuh Read, Seek, dan Close.
type s3Reader struct {
	o    *minio.Object
	size int64
	pos  int64
}

func (r *s3Reader) Close() error { return r.o.Close() }

func (r *s3Reader) Read(p []byte) (int, error) {
	if r.pos >= r.size {
		return 0, io.EOF
	}
	n, err := r.o.Read(p)
	r.pos += int64(n)
	return n, err
}

// Seek menghitung posisi absolut sendiri (dari pos dan ukuran) lalu meneruskannya sebagai SeekStart;
// klien minio menolak SeekCurrent negatif setelah pembacaan mencapai ujung berkas.
func (r *s3Reader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = r.pos + offset
	case io.SeekEnd:
		abs = r.size + offset
	default:
		return 0, errors.New("storage: whence tidak valid")
	}
	if abs < 0 {
		return 0, errors.New("storage: posisi negatif")
	}
	if abs > r.size {
		abs = r.size
	}
	if _, err := r.o.Seek(abs, io.SeekStart); err != nil {
		return 0, err
	}
	r.pos = abs
	return abs, nil
}

func (s *S3) Delete(ctx context.Context, obj Object) error {
	name, err := s.name(obj.Key)
	if err != nil {
		return err
	}
	err = s.client.RemoveObject(ctx, s.bucket, name, minio.RemoveObjectOptions{})
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("storage: hapus objek S3: %w", err)
	}
	return nil
}

// Check membuktikan bucket ada dan kredensial boleh menulis serta menghapus: menulis objek uji kecil.
func (s *S3) Check(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("storage: tidak bisa menjangkau S3: %w", err)
	}
	if !ok {
		return fmt.Errorf("storage: bucket %q tidak ada", s.bucket)
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	name := s.prefix + ".kancil-check-" + hex.EncodeToString(b[:])
	payload := strings.NewReader("ok")
	if _, err := s.client.PutObject(ctx, s.bucket, name, payload, int64(payload.Len()), minio.PutObjectOptions{}); err != nil {
		return fmt.Errorf("storage: kredensial tidak boleh menulis ke bucket %q: %w", s.bucket, err)
	}
	if err := s.client.RemoveObject(ctx, s.bucket, name, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("storage: kredensial tidak boleh menghapus di bucket %q: %w", s.bucket, err)
	}
	return nil
}

// PresignGet membuat URL unduhan langsung ke S3 berumur opts.TTL. Pemanggil wajib sudah memeriksa
// rule view; URL ini tidak mengecek apa pun selain tanda tangan dan masa berlakunya.
func (s *S3) PresignGet(ctx context.Context, obj Object, opts PresignOptions) (string, error) {
	name, err := s.name(obj.Key)
	if err != nil {
		return "", err
	}
	if opts.TTL <= 0 {
		return "", errors.New("storage: TTL URL bertanda tangan harus positif")
	}
	q := url.Values{}
	if opts.Filename != "" || opts.Attachment {
		disp := "inline"
		if opts.Attachment {
			disp = "attachment"
		}
		var params map[string]string
		if opts.Filename != "" {
			params = map[string]string{"filename": opts.Filename}
		}
		if v := mime.FormatMediaType(disp, params); v != "" {
			q.Set("response-content-disposition", v)
		}
	}
	if opts.ContentType != "" {
		q.Set("response-content-type", opts.ContentType)
	}
	u, err := s.client.PresignedGetObject(ctx, s.bucket, name, opts.TTL, q)
	if err != nil {
		return "", fmt.Errorf("storage: presign S3: %w", err)
	}
	return u.String(), nil
}

func isNotFound(err error) bool {
	return minio.ToErrorResponse(err).Code == "NoSuchKey" || minio.ToErrorResponse(err).StatusCode == 404
}

// S3CredentialsFromEnv membaca kredensial S3 dari environment; kosong bila belum diatur.
func S3CredentialsFromEnv(getenv func(string) string) (access, secret string) {
	return getenv(EnvS3AccessKey), getenv(EnvS3SecretKey)
}
