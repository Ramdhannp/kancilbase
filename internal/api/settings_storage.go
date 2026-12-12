package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// storageCheckTimeout batas uji koneksi S3 saat memilih driver s3.
const storageCheckTimeout = 10 * time.Second

func (s *Server) storageRuntime() *files.Runtime {
	if s.Files == nil {
		return nil
	}
	return s.Files.Runtime
}

type storageWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Collection dan Field diisi untuk field_exceeds_limit.
	Collection string `json:"collection,omitempty"`
	Field      string `json:"field,omitempty"`
}

// GET /api/admin/settings/storage
// Pengaturan penyimpanan berkas, driver yang tersedia, dan peringatan. Kredensial S3 tidak pernah
// dikembalikan (hanya apakah sudah ada di environment).
func (s *Server) getStorageSettings(w http.ResponseWriter, r *http.Request) {
	rt := s.storageRuntime()
	if rt == nil {
		writeError(w, http.StatusServiceUnavailable, "Penyimpanan berkas belum diatur di server ini.", map[string]any{"code": "storage_unavailable"})
		return
	}
	// Baca langsung dari database: admin harus melihat nilai terbaru, bukan snapshot ber-TTL.
	rt.Invalidate()
	snap, err := rt.Current(r.Context())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.writeStorageSettings(w, r, rt, snap)
}

func (s *Server) writeStorageSettings(w http.ResponseWriter, r *http.Request, rt *files.Runtime, snap *files.Snapshot) {
	st := snap.Settings
	warnings, err := s.storageWarnings(r.Context(), rt, snap)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"driver": st.Driver, "maxSizeMB": st.MaxSizeMB, "postgresMaxSizeMB": st.PostgresMaxSizeMB,
		"s3": map[string]any{
			"endpoint": st.S3.Endpoint, "region": st.S3.Region, "bucket": st.S3.Bucket, "prefix": st.S3.Prefix,
			"pathStyle": st.S3.PathStyle, "credentialsConfigured": rt.HasS3Credentials(),
		},
		"available":   snap.Manager.Names(),
		"effectiveMB": st.CapMB(st.Driver),
		"warnings":    warnings,
	})
}

func (s *Server) storageWarnings(ctx context.Context, rt *files.Runtime, snap *files.Snapshot) ([]storageWarning, error) {
	st := snap.Settings
	out := []storageWarning{}
	if st.Driver == storage.DriverPostgres {
		out = append(out, storageWarning{Code: "postgres_driver", Message: fmt.Sprintf(
			"Driver Postgres menyimpan isi berkas di database: ukuran database, backup, dan waktu restore ikut membesar. Hanya cocok untuk berkas kecil (maksimal %d MB per berkas); untuk berkas besar pakai local atau s3.", st.PostgresMaxSizeMB)})
	}
	if snap.DefaultErr != nil {
		out = append(out, storageWarning{Code: "driver_unavailable", Message: "Driver " + st.Driver + " tidak tersedia, jadi upload ditolak (503): " + snap.DefaultErr.Error()})
	} else if snap.S3Err != nil {
		out = append(out, storageWarning{Code: "s3_unavailable", Message: "S3 tidak bisa dipakai: " + snap.S3Err.Error()})
	}
	if st.S3.Complete() && !rt.HasS3Credentials() && snap.S3Err == nil {
		out = append(out, storageWarning{Code: "s3_credentials_missing", Message: "Kredensial S3 belum ada di environment."})
	}

	// Berkas yang drivernya tidak tersedia tidak bisa dibaca atau dibersihkan.
	rows, err := s.Pool.Query(ctx, `SELECT storage_driver, count(*) FROM _files WHERE status <> 'deleted' GROUP BY 1 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, n := range snap.Manager.Names() {
		have[n] = true
	}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			rows.Close()
			return nil, err
		}
		if !have[d] {
			out = append(out, storageWarning{Code: "files_driver_unavailable", Message: fmt.Sprintf("%d berkas tersimpan di driver %s yang tidak tersedia; berkas itu tidak bisa dibuka sampai driver dikonfigurasi lagi.", n, d)})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Field yang batasnya melebihi batas efektif: upload ke field itu akan ditolak di batas yang lebih kecil.
	cap := st.CapMB(st.Driver)
	colls, err := s.Collections.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range colls {
		for _, f := range c.Fields {
			if f.Type == schema.FieldFile && int(f.MaxSizeMB) > cap {
				out = append(out, storageWarning{Code: "field_exceeds_limit", Collection: c.Name, Field: f.Name, Message: fmt.Sprintf(
					"Field %s.%s mengizinkan %g MB, tetapi batas penyimpanan saat ini %d MB; upload di atas %d MB akan ditolak.", c.Name, f.Name, f.MaxSizeMB, cap, cap)})
			}
		}
	}
	return out, nil
}

// PATCH /api/admin/settings/storage
// { driver, maxSizeMB, postgresMaxSizeMB, s3: { endpoint, region, bucket, prefix, pathStyle } }
// Semua bidang opsional; yang tidak dikirim tetap. Kredensial S3 tidak diterima di sini (hanya environment).
// Memilih driver s3 menguji koneksi dan bucket lebih dulu. Upload berikutnya memakai setelan baru; berkas
// lama tetap dilayani driver yang tercatat di barisnya.
func (s *Server) updateStorageSettings(w http.ResponseWriter, r *http.Request) {
	rt := s.storageRuntime()
	if rt == nil {
		writeError(w, http.StatusServiceUnavailable, "Penyimpanan berkas belum diatur di server ini.", map[string]any{"code": "storage_unavailable"})
		return
	}
	var body struct {
		Driver            *string `json:"driver"`
		MaxSizeMB         *int    `json:"maxSizeMB"`
		PostgresMaxSizeMB *int    `json:"postgresMaxSizeMB"`
		S3                *struct {
			Endpoint  *string `json:"endpoint"`
			Region    *string `json:"region"`
			Bucket    *string `json:"bucket"`
			Prefix    *string `json:"prefix"`
			PathStyle *bool   `json:"pathStyle"`
		} `json:"s3"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		s.handleError(w, r, err)
		return
	}
	err := pgx.BeginFunc(r.Context(), s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext('kancil_storage_settings'))`); err != nil {
			return err
		}
		st, err := files.LoadStorageSettings(r.Context(), tx)
		if err != nil {
			return err
		}
		if body.Driver != nil {
			st.Driver = *body.Driver
		}
		if body.MaxSizeMB != nil {
			st.MaxSizeMB = *body.MaxSizeMB
		}
		if body.PostgresMaxSizeMB != nil {
			st.PostgresMaxSizeMB = *body.PostgresMaxSizeMB
		}
		if p := body.S3; p != nil {
			set := func(dst *string, v *string) {
				if v != nil {
					*dst = strings.TrimSpace(*v)
				}
			}
			set(&st.S3.Endpoint, p.Endpoint)
			set(&st.S3.Region, p.Region)
			set(&st.S3.Bucket, p.Bucket)
			set(&st.S3.Prefix, p.Prefix)
			if p.PathStyle != nil {
				st.S3.PathStyle = *p.PathStyle
			}
		}
		if err := st.Validate(); err != nil {
			return settingsToValidation(err)
		}
		if st.Driver == storage.DriverS3 {
			if err := s.checkS3(r.Context(), rt, st); err != nil {
				return err
			}
		}
		return files.SaveStorageSettings(r.Context(), tx, st)
	})
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	rt.Invalidate()
	snap, err := rt.Current(r.Context())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	s.writeStorageSettings(w, r, rt, snap)
}

// checkS3 memastikan S3 bisa dipakai sebelum dijadikan driver bawaan: kredensial ada, klien terbentuk,
// bucket terjangkau.
func (s *Server) checkS3(ctx context.Context, rt *files.Runtime, st files.StorageSettings) error {
	bad := func(msg string) error { return &schema.ValidationError{Field: "driver", Message: msg} }
	snap, err := rt.Build(st)
	if err != nil {
		return err
	}
	if snap.S3Err != nil {
		return bad("S3 tidak bisa dipakai: " + snap.S3Err.Error() + ".")
	}
	d, err := snap.Manager.For(storage.DriverS3)
	if err != nil {
		return bad("Endpoint dan bucket S3 wajib diisi sebelum memilih driver s3.")
	}
	c, ok := d.(interface{ Check(context.Context) error })
	if !ok {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, storageCheckTimeout)
	defer cancel()
	if err := c.Check(cctx); err != nil {
		return bad("Koneksi ke S3 gagal: " + err.Error())
	}
	return nil
}

func settingsToValidation(err error) error {
	if se, ok := err.(*files.SettingsError); ok {
		return &schema.ValidationError{Field: se.Field, Message: se.Message}
	}
	return err
}
