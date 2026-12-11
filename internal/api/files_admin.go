package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

var validFileStatus = []string{"pending", "attached", "pending_delete", "deleted"}
var validFileDriver = []string{storage.DriverLocal, storage.DriverS3, storage.DriverPostgres}

// adminFileItem satu berkas di GET /api/admin/files. Hanya metadata: storage key, nama tersimpan,
// dan URL bertanda tangan tidak pernah masuk daftar (URL dibuat lewat GET /api/files/{id}/url).
type adminFileItem struct {
	ID               string     `json:"id"`
	OriginalName     string     `json:"originalName"`
	MimeType         string     `json:"mimeType"`
	SizeBytes        int64      `json:"sizeBytes"`
	Driver           string     `json:"driver"`
	Status           string     `json:"status"`
	IsPublic         bool       `json:"isPublic"`
	TargetCollection *string    `json:"targetCollection"`
	TargetField      *string    `json:"targetField"`
	UploadedBy       *fileActor `json:"uploadedBy"`
	// Record pemilik; hanya untuk berkas attached yang pemiliknya ditemukan.
	Record     *fileOwner `json:"record"`
	CreatedAt  time.Time  `json:"createdAt"`
	AttachedAt *time.Time `json:"attachedAt"`
	// DeleteRequestedAt/DeletedAt terisi untuk pending_delete dan deleted.
	DeleteRequestedAt *time.Time `json:"deleteRequestedAt"`
	DeletedAt         *time.Time `json:"deletedAt"`
}

type fileActor struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
}

type fileOwner struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Field      string `json:"field"`
}

type countBytes struct {
	Count int64 `json:"count"`
	Bytes int64 `json:"bytes"`
}

// GET /api/admin/files?status=&collection=&field=&driver=&uploader=&q=&page=&perPage=
//
// Daftar metadata berkas untuk superuser, terbaru dulu. uploader = id pengunggah (UUID) atau
// "<collection>:<id>". q mencari nama asli berkas. summary memakai semua saringan kecuali status:
// total, jumlah dan ukuran per status, dan per driver. Hapus berkas lewat DELETE /api/files/{id}.
func (s *Server) adminListFiles(w http.ResponseWriter, r *http.Request) {
	page, perPage, err := pageParams(r)
	var status, driver string
	if err == nil {
		status, err = enumParam(r, "status", validFileStatus)
	}
	if err == nil {
		driver, err = enumParam(r, "driver", validFileDriver)
	}
	q := r.URL.Query()
	var upCollection, upID string
	if err == nil {
		if v := q.Get("uploader"); v != "" {
			upCollection, upID = "", v
			if i := strings.Index(v, ":"); i >= 0 {
				upCollection, upID = v[:i], v[i+1:]
			}
			if id, ok := files.ParseID(upID); !ok || (strings.Contains(v, ":") && upCollection == "") {
				err = &schema.ValidationError{Field: "uploader", Message: "uploader harus berupa UUID atau <collection>:<UUID>."}
			} else {
				upID = id
			}
		}
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}

	base := &whereBuilder{}
	if v := q.Get("collection"); v != "" {
		base.add("target_collection = ?", v)
	}
	if v := q.Get("field"); v != "" {
		base.add("target_field = ?", v)
	}
	if driver != "" {
		base.add("storage_driver = ?", driver)
	}
	if upID != "" {
		base.add("uploaded_by_id = ?::uuid", upID)
		if upCollection != "" {
			base.add("uploaded_by_collection = ?", upCollection)
		}
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		base.add("original_name ILIKE ?", likePattern(v))
	}

	summary, matched, err := s.fileSummary(r.Context(), base, status)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	list := base.clone()
	if status != "" {
		list.add("status = ?", status)
	}
	args := append(list.args, perPage, (page-1)*perPage)
	rows, err := s.Pool.Query(r.Context(), `SELECT id::text, original_name, mime_type, size_bytes, storage_driver, status, is_public,
		target_collection, target_field, uploaded_by_collection, uploaded_by_id::text,
		created_at, attached_at, delete_requested_at, deleted_at
		FROM _files`+list.sql()+` ORDER BY created_at DESC, id DESC LIMIT $`+strconv.Itoa(len(list.args)+1)+` OFFSET $`+strconv.Itoa(len(list.args)+2), args...)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	defer rows.Close()
	items := []adminFileItem{}
	for rows.Next() {
		var it adminFileItem
		var upCol, upID *string
		if err := rows.Scan(&it.ID, &it.OriginalName, &it.MimeType, &it.SizeBytes, &it.Driver, &it.Status, &it.IsPublic,
			&it.TargetCollection, &it.TargetField, &upCol, &upID, &it.CreatedAt, &it.AttachedAt, &it.DeleteRequestedAt, &it.DeletedAt); err != nil {
			s.handleError(w, r, err)
			return
		}
		if upCol != nil && upID != nil {
			it.UploadedBy = &fileActor{Collection: *upCol, ID: *upID}
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		s.handleError(w, r, err)
		return
	}
	rows.Close()
	if err := s.attachFileOwners(r.Context(), items); err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"page": page, "perPage": perPage, "totalItems": matched, "totalPages": totalPages(matched, perPage),
		"items": items, "summary": summary,
	})
}

// fileSummary menghitung jumlah dan ukuran berkas per status dan per driver (dengan saringan selain
// status). matched = jumlah baris yang cocok semua saringan, termasuk status.
func (s *Server) fileSummary(ctx context.Context, base *whereBuilder, status string) (map[string]any, int64, error) {
	rows, err := s.Pool.Query(ctx, `SELECT status, storage_driver, count(*), COALESCE(sum(size_bytes), 0)::bigint
		FROM _files`+base.sql()+` GROUP BY 1, 2`, base.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	byStatus := map[string]*countBytes{}
	for _, st := range validFileStatus {
		byStatus[st] = &countBytes{}
	}
	byDriver := map[string]*countBytes{}
	for _, d := range validFileDriver {
		byDriver[d] = &countBytes{}
	}
	var total countBytes
	var matched int64
	for rows.Next() {
		var st, d string
		var n, b int64
		if err := rows.Scan(&st, &d, &n, &b); err != nil {
			return nil, 0, err
		}
		byStatus[st].Count, byStatus[st].Bytes = byStatus[st].Count+n, byStatus[st].Bytes+b
		byDriver[d].Count, byDriver[d].Bytes = byDriver[d].Count+n, byDriver[d].Bytes+b
		total.Count, total.Bytes = total.Count+n, total.Bytes+b
		if status == "" || status == st {
			matched += n
		}
	}
	return map[string]any{"total": total, "byStatus": byStatus, "byDriver": byDriver}, matched, rows.Err()
}

// attachFileOwners mengisi Record untuk berkas attached: field dengan maxFiles > 1 lewat
// _record_files, field tunggal lewat kolom uuid di tabel record (satu query per collection+field).
func (s *Server) attachFileOwners(ctx context.Context, items []adminFileItem) error {
	byID := map[string]*adminFileItem{}
	var ids []string
	for i := range items {
		if items[i].Status == "attached" {
			byID[items[i].ID] = &items[i]
			ids = append(ids, items[i].ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT file_id::text, collection, record_id::text, field FROM _record_files WHERE file_id = ANY($1::uuid[])`, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var fid string
		var o fileOwner
		if err := rows.Scan(&fid, &o.Collection, &o.ID, &o.Field); err != nil {
			rows.Close()
			return err
		}
		if it := byID[fid]; it != nil && it.Record == nil {
			it.Record = &o
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	type target struct{ collection, field string }
	groups := map[target][]string{}
	for _, id := range ids {
		it := byID[id]
		if it.Record == nil && it.TargetCollection != nil && it.TargetField != nil {
			t := target{*it.TargetCollection, *it.TargetField}
			groups[t] = append(groups[t], id)
		}
	}
	for t, fids := range groups {
		c, err := s.Collections.Lookup(ctx, t.collection)
		if err != nil {
			continue // collection sudah dihapus: pemilik tidak bisa dicari
		}
		// Field multi-berkas (maxFiles > 1) tidak punya kolom di tabel record: pemiliknya hanya ada di
		// _record_files, yang sudah dibaca di atas.
		if f, ok := c.Field(t.field); !ok || f.Type != schema.FieldFile || !f.HasColumn() {
			continue
		}
		rs, err := s.Pool.Query(ctx, `SELECT id::text, `+schema.Ident(t.field)+`::text FROM `+schema.Ident(c.Name)+
			` WHERE `+schema.Ident(t.field)+`::text = ANY($1)`, fids)
		if err != nil {
			return err
		}
		for rs.Next() {
			var rid, fid string
			if err := rs.Scan(&rid, &fid); err != nil {
				rs.Close()
				return err
			}
			if it := byID[fid]; it != nil && it.Record == nil {
				it.Record = &fileOwner{Collection: c.Name, ID: rid, Field: t.field}
			}
		}
		rs.Close()
		if err := rs.Err(); err != nil {
			return err
		}
	}
	return nil
}
