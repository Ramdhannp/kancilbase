package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/rules"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

const (
	// uploadFormField nama part multipart yang berisi berkas.
	uploadFormField = "file"
	// uploadOverhead tambahan di atas batas ukuran field untuk batas total body: framing multipart,
	// header part, dan part kecil lain. Batas ukuran berkas sendiri ditegakkan tepat oleh driver.
	uploadOverhead = 64 << 10
	// uploadRatePerMinute batas upload per pengguna per menit (memori, per instance).
	uploadRatePerMinute = 30
)

// uploadPartLimits: part non-berkas yang boleh dilewati sebelum part "file".
const (
	maxSkippedParts = 8
	maxSkippedBytes = 4 << 10
)

// uploadLimiter pembatas laju upload per pengguna; nil = bawaan 30 per menit.
func (s *Server) uploadLimiter() *auth.LoginLimiter {
	s.uploadLimiterOnce.Do(func() {
		if s.UploadLimiter == nil {
			s.UploadLimiter = &auth.LoginLimiter{Max: uploadRatePerMinute, Window: time.Minute}
		}
	})
	return s.UploadLimiter
}

func (s *Server) registerFileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/files", s.authenticated(s.uploadFile))
	mux.HandleFunc("/api/files", methodNotAllowed("POST"))
	mux.HandleFunc("GET /api/files/{id}", s.authenticated(s.serveFile))
	mux.HandleFunc("DELETE /api/files/{id}", s.authenticated(s.deleteFile))
	mux.HandleFunc("/api/files/{id}", methodNotAllowed("GET", "HEAD", "DELETE"))
	mux.HandleFunc("GET /api/files/{id}/url", s.authenticated(s.fileURL))
	mux.HandleFunc("/api/files/{id}/url", methodNotAllowed("GET", "HEAD"))
}

// uploader mengubah identitas request menjadi pengunggah. Superuser dari token memiliki id sesi
// _superusers; pengguna biasa memakai record auth-nya.
func (s *Server) uploader(r *http.Request) files.Uploader {
	if s.superuser(r) {
		up := files.Uploader{Superuser: true}
		if s.jwtMode() {
			if sess := s.identity(r).superuser; sess != nil {
				up.Collection, up.ID = auth.SuperusersCollection, sess.RecordID
			}
		}
		return up
	}
	rec := s.authRecord(r)
	id, _ := rec["id"].(string)
	coll, _ := rec["collectionName"].(string)
	if coll == "" {
		coll = "users"
	}
	return files.Uploader{Collection: coll, ID: id}
}

// uploadPreCheck memeriksa bagian rule create/update yang tidak bergantung data record, sebelum body
// dibaca (PRD 2.3). Lolos bila salah satunya tidak pasti ditolak. Rule yang memakai @request.body
// tidak bisa dinilai tanpa body record, jadi dianggap lolos; rule penuh dinilai saat berkas dipasang.
func (s *Server) uploadPreCheck(r *http.Request, c *schema.Collection) error {
	needsLogin := false
	for _, rule := range []*string{c.Rules.Create, c.Rules.Update} {
		if rule != nil && strings.Contains(*rule, "@request.body") {
			return nil
		}
		var args filter.Args
		switch s.rule(r, c, rule, nil, &args).Verdict {
		case rules.Allow, rules.Conditional:
			return nil
		case rules.NeedsLogin:
			needsLogin = true
		}
	}
	if needsLogin {
		return errUnauthorized
	}
	return errRuleDenied
}

// writeUploadError memetakan error upload ke respons baku; error lain diteruskan ke handleError.
func (s *Server) writeUploadError(w http.ResponseWriter, r *http.Request, err error, lim files.Limit) {
	var tooLarge *storage.TooLargeError
	var tooBig *http.MaxBytesError
	var mimeErr *files.MimeError
	var quota *files.QuotaError
	switch {
	case errors.As(err, &tooLarge), errors.As(err, &tooBig):
		limit, src := lim.Bytes, lim.Source
		if tooLarge != nil && tooLarge.Limit > 0 && tooLarge.Limit != limit {
			limit, src = tooLarge.Limit, ""
		}
		writeError(w, http.StatusRequestEntityTooLarge, tooLargeMessage(limit, src),
			map[string]any{"code": "file_too_large", "maxBytes": limit, "limit": string(src)})
	case errors.As(err, &mimeErr):
		writeError(w, http.StatusUnsupportedMediaType, mimeErr.Error(),
			map[string]any{"code": "mime_not_allowed", "detected": mimeErr.Detected, "allowed": mimeErr.Allowed})
	case errors.As(err, &quota):
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, quota.Error(),
			map[string]any{"code": "pending_quota", "limit": quota.Limit, "pending": quota.Pending})
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, context.Canceled):
		// Klien memutus atau body terpotong: bukan kesalahan server, jadi tidak dicatat sebagai error.
		writeError(w, http.StatusBadRequest, "Unggahan terputus sebelum selesai.", map[string]any{"code": "upload_interrupted"})
	case errors.Is(err, files.ErrEmpty):
		writeError(w, http.StatusBadRequest, "Berkas kosong.", map[string]any{uploadFormField: map[string]any{"message": "Berkas kosong."}})
	case errors.Is(err, files.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, "Penyimpanan berkas belum diatur di server ini.", map[string]any{"code": "storage_unavailable"})
	case errors.Is(err, storage.ErrUnavailable):
		s.logger().Error("driver penyimpanan tidak tersedia", "err", err)
		writeError(w, http.StatusServiceUnavailable, "Penyimpanan berkas sedang tidak tersedia.", map[string]any{"code": "storage_unavailable"})
	default:
		s.handleError(w, r, err)
	}
}

// tooLargeMessage menjelaskan batas mana yang terlampaui supaya pengguna tahu apa yang harus diubah.
func tooLargeMessage(limit int64, src files.SizeSource) string {
	msg := fmt.Sprintf("Berkas terlalu besar (maksimal %s", humanSize(limit))
	switch src {
	case files.SizeField:
		return msg + " untuk field ini)."
	case files.SizeGlobal:
		return msg + ", batas ukuran upload di server ini)."
	case files.SizePostgres:
		return msg + " untuk driver penyimpanan Postgres; admin dapat memakai driver local atau s3 untuk berkas lebih besar)."
	}
	return msg + ")."
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return strconv.FormatInt(n>>20, 10) + " MB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.FormatInt(n>>10, 10) + " KB"
	}
	return strconv.FormatInt(n, 10) + " byte"
}

// POST /api/files?collection=&field=
// Unggah satu berkas (multipart/form-data, part "file") secara streaming. Urutan pemeriksaan, semuanya
// sebelum body dibaca: berkas aktif (503) → login (401) → laju (429) → collection dan field (404/400)
// → pre-check rule (401/403) → ukuran dari Content-Length (413) → kuota pending (429). Selagi body
// mengalir: batas ukuran field (413), jenis dari magic bytes terhadap whitelist field (415).
// Berkas berstatus pending sampai dipasang ke record.
func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request) {
	if s.Files == nil {
		s.writeUploadError(w, r, files.ErrNotConfigured, files.Limit{})
		return
	}
	if s.anonymous(r) {
		s.handleError(w, r, errUnauthorized)
		return
	}
	up := s.uploader(r)
	rateKey := up.Collection + ":" + up.ID
	if up.ID == "" {
		rateKey = "ip:" + clientIP(r)
	}
	now := time.Now()
	lim := s.uploadLimiter()
	if ok, retry := lim.Allow(rateKey, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "Terlalu banyak unggahan. Coba lagi dalam "+strconv.Itoa(retry)+" detik.",
			map[string]any{"code": "rate_limited", "retryAfter": retry})
		return
	}
	lim.Fail(rateKey, now) // mencatat satu percobaan, berhasil atau tidak

	q := r.URL.Query()
	collName, fieldName := q.Get("collection"), q.Get("field")
	if collName == "" || fieldName == "" {
		field := "collection"
		if collName != "" {
			field = "field"
		}
		s.handleError(w, r, &schema.ValidationError{Field: field, Message: "Parameter collection dan field wajib diisi."})
		return
	}
	c, err := s.Collections.Lookup(r.Context(), collName)
	if err == nil && !uploadable(c) {
		err = collections.ErrNotFound // view dan collection internal tampak tidak ada
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	f, ok := c.Field(fieldName)
	if !ok || f.Type != schema.FieldFile {
		s.handleError(w, r, &schema.ValidationError{Field: "field", Message: "Field “" + fieldName + "” bukan field berkas di collection " + c.Name + "."})
		return
	}
	if err := s.uploadPreCheck(r, c); err != nil {
		s.handleError(w, r, err)
		return
	}

	fieldBytes := int64(f.MaxSizeMB * (1 << 20))
	if fieldBytes <= 0 {
		fieldBytes = int64(schema.DefaultFileSizeMB) << 20
	}
	// Batas efektif: field, batas global server, dan batas driver Postgres; yang terkecil menang.
	// Driver bawaan yang tidak tersedia ditolak di sini (503), sebelum body dibaca.
	sizeLim, err := s.Files.UploadLimit(r.Context(), fieldBytes)
	if err != nil {
		s.writeUploadError(w, r, err, files.Limit{})
		return
	}
	maxBytes := sizeLim.Bytes
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		writeError(w, http.StatusUnsupportedMediaType, "Kirim berkas sebagai multipart/form-data dengan part “file”.", map[string]any{"code": "multipart_required"})
		return
	}
	if r.ContentLength > maxBytes+uploadOverhead {
		s.writeUploadError(w, r, &storage.TooLargeError{Limit: maxBytes}, sizeLim)
		return
	}
	if n, err := s.Files.PendingCount(r.Context(), up); err != nil {
		s.handleError(w, r, err)
		return
	} else if quota := s.Files.EffectiveQuota(); quota > 0 && n >= quota {
		s.writeUploadError(w, r, &files.QuotaError{Limit: quota, Pending: n}, sizeLim)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+uploadOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		s.handleError(w, r, &schema.ValidationError{Field: uploadFormField, Message: "Body multipart tidak valid."})
		return
	}
	part, err := nextFilePart(mr)
	if err != nil {
		if isBodyReadError(err) {
			s.writeUploadError(w, r, err, sizeLim)
			return
		}
		s.handleError(w, r, &schema.ValidationError{Field: uploadFormField, Message: "Sertakan berkas pada part “file”."})
		return
	}

	file, err := s.Files.Upload(r.Context(), files.UploadParams{
		Collection: c.Name, Field: f.Name, Uploader: up, OriginalName: part.FileName(),
		AllowedMime: f.MimeTypes, MaxBytes: maxBytes, Public: f.Public,
	}, part)
	if err != nil {
		s.appMetrics().observeUpload("failed", 0)
		s.logFile(r, "warn", "file.upload_failed", c.Name, map[string]any{"field": f.Name, "reason": uploadFailReason(err)})
		s.writeUploadError(w, r, err, sizeLim)
		return
	}
	s.appMetrics().observeUpload("ok", file.Size)
	s.logFile(r, "info", "file.upload", c.Name, map[string]any{
		"fileId": file.ID, "field": f.Name, "driver": file.Driver, "size": file.Size, "mime": file.MimeType,
	})
	writeJSON(w, http.StatusOK, file)
}

// uploadable: berkas hanya bisa dituju ke collection yang bisa ditulis lewat REST publik.
func uploadable(c *schema.Collection) bool {
	return c.Type != schema.TypeView && collections.IsRoutable(c)
}

// nextFilePart maju ke part bernama "file" yang membawa nama berkas; part kecil lain dilewati.
func nextFilePart(mr *multipart.Reader) (*multipart.Part, error) {
	for range maxSkippedParts {
		p, err := mr.NextPart()
		if err != nil {
			return nil, err
		}
		if p.FormName() == uploadFormField && p.FileName() != "" {
			return p, nil
		}
		if _, err := io.Copy(io.Discard, io.LimitReader(p, maxSkippedBytes)); err != nil {
			return nil, err
		}
	}
	return nil, io.EOF
}

func isBodyReadError(err error) bool {
	var tooBig *http.MaxBytesError
	return errors.As(err, &tooBig)
}

func uploadFailReason(err error) string {
	var tooLarge *storage.TooLargeError
	var mimeErr *files.MimeError
	var quota *files.QuotaError
	switch {
	case errors.As(err, &tooLarge):
		return "too_large"
	case errors.As(err, &mimeErr):
		return "mime_not_allowed"
	case errors.As(err, &quota):
		return "pending_quota"
	case errors.Is(err, files.ErrEmpty):
		return "empty"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, context.Canceled):
		return "interrupted"
	}
	return "error"
}

// logFile mencatat aksi berkas di _logs (data.kind = "file"). Kegagalan mencatat tidak menggagalkan request.
func (s *Server) logFile(r *http.Request, level, action, collection string, meta map[string]any) {
	up := s.uploader(r)
	var actorID any
	if up.ID != "" {
		actorID = up.ID
	}
	meta["kind"], meta["action"] = "file", action
	data, _ := json.Marshal(meta)
	// Context tanpa pembatalan: upload yang diputus klien tetap dicatat.
	_, err := s.Pool.Exec(context.WithoutCancel(r.Context()), `INSERT INTO _logs (level, message, collection, actor_collection, actor_id, method, path, ip, data)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5::uuid, $6, $7, $8, $9)`,
		level, action, collection, up.Collection, actorID, r.Method, r.URL.Path, clientIP(r), data)
	if err != nil {
		s.logger().Warn("gagal mencatat log berkas", "action", action, "err", err)
	}
}
