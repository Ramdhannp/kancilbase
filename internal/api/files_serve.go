package api

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

// presignTTL umur URL S3 hasil pengalihan: cukup untuk mulai mengunduh, bukan untuk dibagikan.
const presignTTL = time.Minute

// fileSigner kunci token URL berkas: Files.Signer bila diisi (KANCIL_FILE_SECRET), selain itu
// diturunkan dari secret JWT bersama sehingga semua instance memakai kunci yang sama.
func (s *Server) fileSigner(ctx context.Context) (*files.Signer, error) {
	if s.Files.Signer != nil {
		return s.Files.Signer, nil
	}
	secret, err := s.jwtSecret(ctx)
	if err != nil {
		return nil, err
	}
	return files.DeriveSigner(secret), nil
}

func writeFileNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "Berkas tidak ditemukan.", nil)
}

// servable: hanya berkas attached (dan pending bagi pengunggahnya) yang punya isi untuk disajikan.
func servable(f *files.File) bool {
	return f.Status == files.StatusAttached || f.Status == files.StatusPending
}

// canViewFile memutuskan apakah pemanggil (dari header auth) boleh melihat berkas:
//   - superuser: ya;
//   - berkas pending: hanya pengunggahnya (belum ada record yang bisa jadi acuan rule);
//   - berkas terpasang: rule view collection pemilik, dinilai terhadap record pemiliknya. Field
//     hidden tidak pernah disajikan kepada non-superuser. Berkas yang kehilangan record pemiliknya
//     (collection/field sudah dihapus) hanya terlihat oleh pengunggahnya.
func (s *Server) canViewFile(r *http.Request, f *files.File) (bool, error) {
	if !servable(f) {
		return false, nil
	}
	if s.superuser(r) {
		return true, nil
	}
	up := s.uploader(r)
	uploader := up.ID != "" && strings.EqualFold(f.UploadedByID, up.ID) && f.UploadedByCollection == up.Collection
	if f.Status == files.StatusPending {
		return uploader, nil
	}
	ctx := r.Context()
	coll, recordID, ok, err := s.Files.Owner(ctx, f)
	if err != nil {
		return false, err
	}
	if !ok {
		return uploader, nil
	}
	c, err := s.Collections.Lookup(ctx, coll)
	if errors.Is(err, collections.ErrNotFound) {
		return uploader, nil
	}
	if err != nil {
		return false, err
	}
	if fld, found := c.Field(f.Field); found && fld.Hidden {
		return false, nil
	}
	where, err := s.readCond(r, c, c.Rules.View, "")
	if err != nil {
		return false, err
	}
	return s.Records.Matches(ctx, c, recordID, where)
}

// authorizeFile menjalankan urutan akses GET /api/files/{id}: berkas publik tanpa token, lalu token
// bertanda tangan (?token=), lalu header auth. Mengembalikan false setelah menulis respons.
func (s *Server) authorizeFile(w http.ResponseWriter, r *http.Request, f *files.File, allowToken bool) (viaToken, ok bool) {
	if f.Public && f.Status == files.StatusAttached {
		return false, true
	}
	if tok := r.URL.Query().Get("token"); tok != "" && allowToken {
		signer, err := s.fileSigner(r.Context())
		if err != nil {
			s.handleError(w, r, err)
			return false, false
		}
		switch err := signer.Verify(f.ID, tok, time.Now()); {
		case err == nil:
			return true, true
		case errors.Is(err, files.ErrTokenExpired):
			writeError(w, http.StatusUnauthorized, "Tautan berkas sudah kedaluwarsa. Minta tautan baru.", map[string]any{"code": "token_expired"})
		default:
			writeError(w, http.StatusUnauthorized, "Tautan berkas tidak valid.", map[string]any{"code": "invalid_token"})
		}
		return false, false
	}
	if s.anonymous(r) {
		s.handleError(w, r, errUnauthorized)
		return false, false
	}
	allowed, err := s.canViewFile(r, f)
	if err != nil {
		s.handleError(w, r, err)
		return false, false
	}
	if !allowed {
		writeFileNotFound(w) // sama dengan berkas yang tidak ada: id tidak bisa ditebak
		return false, false
	}
	return false, true
}

// lookupFile memuat berkas dari path; menulis 404/503 dan mengembalikan false bila tidak bisa dilayani.
func (s *Server) lookupFile(w http.ResponseWriter, r *http.Request) (*files.File, bool) {
	if s.Files == nil {
		s.writeUploadError(w, r, files.ErrNotConfigured, files.Limit{})
		return nil, false
	}
	f, err := s.Files.Lookup(r.Context(), r.PathValue("id"))
	if errors.Is(err, files.ErrNotFound) || (err == nil && !servable(f)) {
		writeFileNotFound(w)
		return nil, false
	}
	if err != nil {
		s.handleError(w, r, err)
		return nil, false
	}
	return f, true
}

// inlineSafe: jenis yang aman ditampilkan langsung oleh browser. Selain ini (HTML, SVG, XML, skrip,
// dokumen aktif, jenis tak dikenal) selalu diunduh, supaya berkas unggahan tidak bisa menjalankan
// skrip di origin API.
func inlineSafe(mimeType string) bool {
	mt, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return false
	}
	switch mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/bmp", "image/x-icon", "image/vnd.microsoft.icon",
		"application/pdf", "text/plain":
		return true
	}
	return strings.HasPrefix(mt, "audio/") || strings.HasPrefix(mt, "video/")
}

func dispositionFor(f *files.File, forceDownload bool) (value string, attachment bool) {
	attachment = forceDownload || !inlineSafe(f.MimeType)
	kind := "inline"
	if attachment {
		kind = "attachment"
	}
	name := f.Name
	if name == "" {
		name = f.StoredName
	}
	if v := mime.FormatMediaType(kind, map[string]string{"filename": name}); v != "" {
		return v, attachment
	}
	return kind, attachment // nama yang tak bisa diformat tetap tidak boleh membatalkan unduhan
}

// GET /api/files/{id}[?token=&download=1]
// Satu-satunya endpoint penyajian berkas. Akses: berkas publik tanpa token; token bertanda tangan dari
// GET /api/files/{id}/url; atau header auth, yang menilai rule view record pemilik. Berkas tanpa akses
// dibalas sama dengan berkas yang tidak ada (404). Driver S3: dialihkan (302) ke URL S3 berumur pendek;
// driver lain: isi dialirkan dengan dukungan Range dan ETag.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.lookupFile(w, r)
	if !ok {
		return
	}
	viaToken, ok := s.authorizeFile(w, r, f, true)
	if !ok {
		return
	}
	public := f.Public && f.Status == files.StatusAttached
	disposition, attachment := dispositionFor(f, r.URL.Query().Get("download") != "")

	h := w.Header()
	// nosniff dan Referrer-Policy sudah dipasang withSecurityHeaders untuk semua respons API.
	switch {
	case public:
		h.Set("Cache-Control", "public, max-age=3600")
	case viaToken:
		h.Set("Cache-Control", "private, max-age=60")
	default:
		h.Set("Cache-Control", "private, no-cache") // rule bisa berubah: selalu validasi ulang
	}

	// Driver S3: server hanya memutuskan akses; byte-nya diambil klien langsung dari bucket.
	url, presigned, err := s.Files.Presign(r.Context(), f, storage.PresignOptions{TTL: presignTTL, Filename: f.Name, Attachment: attachment, ContentType: f.MimeType})
	if err != nil {
		s.writeFileStorageError(w, r, err)
		return
	}
	if presigned {
		h.Set("Cache-Control", "no-store")
		http.Redirect(w, r, url, http.StatusFound)
		return
	}

	rs, err := s.Files.Open(r.Context(), f)
	if err != nil {
		s.writeFileStorageError(w, r, err)
		return
	}
	defer rs.Close()
	h.Set("Content-Type", f.MimeType)
	h.Set("Content-Disposition", disposition)
	// Berkas yang tetap dianggap dokumen oleh browser (PDF, gambar) tidak boleh menjalankan apa pun.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if f.SHA256 != "" {
		h.Set("ETag", `"`+f.SHA256+`"`) // berkas tidak pernah berubah isinya: id baru untuk isi baru
	}
	mod := f.CreatedAt
	if f.AttachedAt != nil {
		mod = *f.AttachedAt
	}
	http.ServeContent(w, r, "", mod, rs)
}

// writeFileStorageError: isi tidak bisa dibaca dari driver. Isi yang hilang dibalas 404 dan dicatat
// sebagai peringatan (metadata ada, isi tidak: perlu perhatian operator).
func (s *Server) writeFileStorageError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		s.logger().Warn("isi berkas hilang di penyimpanan", "path", r.URL.Path)
		writeFileNotFound(w)
	case errors.Is(err, storage.ErrUnavailable), errors.Is(err, files.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, "Penyimpanan berkas sedang tidak tersedia.", map[string]any{"code": "storage_unavailable"})
	default:
		s.handleError(w, r, err)
	}
}

// GET /api/files/{id}/url
// Membuat URL bertanda tangan berumur pendek untuk berkas yang boleh dilihat pemanggil (rule view dinilai
// sekarang), supaya <img src> dan unduhan tanpa header auth tetap bisa dipakai. Token tidak bisa
// dipakai untuk meminta token baru. Berkas publik dikembalikan tanpa token.
func (s *Server) fileURL(w http.ResponseWriter, r *http.Request) {
	f, ok := s.lookupFile(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeFile(w, r, f, false); !ok {
		return
	}
	base := s.baseURL(r) + "/api/files/" + f.ID
	w.Header().Set("Cache-Control", "no-store")
	if f.Public && f.Status == files.StatusAttached {
		writeJSON(w, http.StatusOK, map[string]any{"url": base, "expiresAt": nil, "expiresIn": 0, "public": true})
		return
	}
	signer, err := s.fileSigner(r.Context())
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	ttl := s.Files.SignedURLTTL()
	exp := time.Now().Add(ttl)
	token := signer.Sign(f.ID, exp)
	writeJSON(w, http.StatusOK, map[string]any{
		"url": base + "?token=" + url.QueryEscape(token), "token": token,
		"expiresAt": exp.UTC().Format(time.RFC3339), "expiresIn": int(ttl / time.Second), "public": false,
	})
}

func methodNotAllowed(allow ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", strings.Join(allow, ", "))
		writeError(w, http.StatusMethodNotAllowed, "Method "+r.Method+" tidak didukung di endpoint ini.", map[string]any{"allow": allow})
	}
}
