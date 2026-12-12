package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// DELETE /api/files/{id} — 204 bila berhasil.
//
//   - Berkas pending (belum dipasang): hanya pengunggahnya atau superuser; pemanggil lain mendapat 404
//     (sama dengan berkas yang tidak ada, id tidak bisa ditebak).
//   - Berkas attached: mengikuti akses record pemiliknya. Tanpa akses view → 404; view lolos tetapi rule
//     update menolak → 403. Berkas dilepas dari record (kolomnya NULL atau barisnya hilang dari
//     _record_files) dan ditandai pending_delete di satu transaksi dengan update record, yang juga
//     menjalankan hook update dan mengirim event realtime update; isi fisiknya dihapus pembersih
//     setelah COMMIT. Field yang wajib diisi tidak bisa dikosongkan (400): ganti berkasnya lewat
//     update record.
//   - Berkas attached yang kehilangan record pemiliknya (collection atau field sudah dihapus): hanya
//     pengunggah atau superuser.
//   - Belum login → 401. Berkas yang sudah dihapus atau sedang dihapus → 404.
func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	if s.Files == nil {
		s.writeUploadError(w, r, files.ErrNotConfigured, files.Limit{})
		return
	}
	if s.anonymous(r) {
		s.handleError(w, r, errUnauthorized)
		return
	}
	f, ok := s.lookupFile(w, r)
	if !ok {
		return
	}
	up := s.uploader(r)
	owner := s.superuser(r) || (up.ID != "" && strings.EqualFold(f.UploadedByID, up.ID) && f.UploadedByCollection == up.Collection)

	if f.Status == files.StatusPending {
		if !owner {
			writeFileNotFound(w)
			return
		}
		s.discardFile(w, r, f, files.StatusPending, "")
		return
	}

	coll, recordID, hasOwner, err := s.Files.Owner(r.Context(), f)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var c *schema.Collection
	if hasOwner {
		if c, err = s.Collections.Lookup(r.Context(), coll); errors.Is(err, collections.ErrNotFound) {
			hasOwner = false
		} else if err != nil {
			s.handleError(w, r, err)
			return
		}
	}
	if !hasOwner {
		if !owner {
			writeFileNotFound(w)
			return
		}
		s.discardFile(w, r, f, files.StatusAttached, "")
		return
	}

	if allowed, err := s.canViewFile(r, f); err != nil {
		s.handleError(w, r, err)
		return
	} else if !allowed {
		writeFileNotFound(w)
		return
	}
	fld, found := c.Field(f.Field)
	if !found {
		writeFileNotFound(w)
		return
	}
	if fld.Multi() {
		// Berkas banyak: berkas dikeluarkan dari daftar, berkas lain tetap. Daftar sisa dihitung di
		// transaksi update (records.Service.RemoveFile), yang juga memastikan berkas ini masih di daftar.
		body := map[string]any{fld.Name: []any{}}
		var args filter.Args
		res := s.rule(r, c, c.Rules.Update, body, &args)
		if res.SQL == "FALSE" {
			s.handleError(w, r, errRuleDenied)
			return
		}
		check := records.Cond{SQL: res.SQL, Args: args.Values}
		_, err = s.Records.RemoveFile(s.hookCtx(r), c, recordID, fld.Name, f.ID, s.superuser(r), check)
	} else {
		body := map[string]any{fld.Name: nil}
		var args filter.Args
		res := s.rule(r, c, c.Rules.Update, body, &args)
		if res.SQL == "FALSE" {
			s.handleError(w, r, errRuleDenied)
			return
		}
		// Hanya berlaku bila berkas ini masih berkas yang terpasang di kolom: update lain yang menggantinya
		// di sela pemeriksaan ini tidak boleh ikut terhapus.
		check := records.Cond{SQL: "(" + res.SQL + ") AND " + records.Alias + "." + schema.Ident(fld.Name) + "::text = $" + strconv.Itoa(len(args.Values)+1),
			Args: append(append([]any{}, args.Values...), f.ID)}
		_, err = s.Records.Update(s.hookCtx(r), c, recordID, body, s.superuser(r), check)
	}
	switch {
	case errors.Is(err, records.ErrNotFound):
		// Rule update menolak, atau berkas berpindah/terhapus sementara itu.
		if cur, lerr := s.Files.Lookup(r.Context(), f.ID); lerr != nil || cur.Status != files.StatusAttached {
			writeFileNotFound(w)
			return
		}
		s.handleError(w, r, errRuleDenied)
		return
	case err != nil:
		s.handleError(w, r, err)
		return
	}
	s.logFile(r, "info", "file.delete", c.Name, map[string]any{
		"fileId": f.ID, "field": fld.Name, "recordId": recordID, "status": files.StatusAttached,
	})
	w.WriteHeader(http.StatusNoContent)
}

// discardFile menandai berkas yang tidak terpasang di record sebagai pending_delete.
func (s *Server) discardFile(w http.ResponseWriter, r *http.Request, f *files.File, from, recordID string) {
	ok, err := s.Files.Discard(r.Context(), f.ID, from)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	if !ok {
		// Status berubah di sela pemeriksaan (mis. berkas pending baru saja dipasang atau dihapus).
		writeError(w, http.StatusConflict, "Status berkas baru saja berubah. Coba lagi.", map[string]any{"code": "file_state_changed"})
		return
	}
	meta := map[string]any{"fileId": f.ID, "field": f.Field, "status": from}
	if recordID != "" {
		meta["recordId"] = recordID
	}
	s.logFile(r, "info", "file.delete", f.Collection, meta)
	w.WriteHeader(http.StatusNoContent)
}
