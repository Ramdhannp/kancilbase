package api_test

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// newMultiEnv: collection "album" dengan field "fotos" (maxFiles = 3) dan "judul"; semua rule untuk pengguna login.
func newMultiEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := newServeEnv(t)
	e.addCollection("album", map[string]any{"name": "fotos", "type": "file", "maxFiles": 3, "mimeTypes": []string{"image/*"}}, `@request.auth.id != ""`)
	if code, out := e.do("POST", "/api/admin/collections/album/fields", map[string]any{"name": "judul", "type": "text"}); code != 201 {
		t.Fatalf("field judul: %d %v", code, out)
	}
	for _, op := range []string{"view", "list", "delete"} {
		e.setRule("album", op, `@request.auth.id != ""`)
	}
	return e
}

func (e *filesEnv) uploadAlbum(who string) string {
	e.t.Helper()
	code, _, out := e.post(upload{query: "collection=album&field=fotos", content: pngBytes}, asUser(who))
	if code != 200 {
		e.t.Fatalf("upload album: %d %v", code, out)
	}
	return out["id"].(string)
}

func (e *filesEnv) uploadAlbumN(who string, n int) []string {
	e.t.Helper()
	out := make([]string, n)
	for i := range out {
		out[i] = e.uploadAlbum(who)
	}
	return out
}

// fotos membaca nilai field fotos dari respons record sebagai []string.
func fotosOf(t *testing.T, rec map[string]any) []string {
	t.Helper()
	raw, ok := rec["fotos"].([]any)
	if !ok {
		t.Fatalf("fotos bukan array: %#v", rec["fotos"])
	}
	out := make([]string, len(raw))
	for i, v := range raw {
		out[i] = v.(string)
	}
	return out
}

func (e *filesEnv) createAlbum(who string, body map[string]any) (int, map[string]any) {
	e.t.Helper()
	return e.as(who, "POST", "/api/collections/album/records", body)
}

func ids(list ...string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

// Create → get → list → update: respons memuat array id berurutan sesuai input, kolom tabel record
// tidak ada, dan berkas baru attached.
func TestMultiFileCRUDAndOrder(t *testing.T) {
	e := newMultiEnv(t)
	f := e.uploadAlbumN(userA, 3)

	// Urutan sengaja bukan urutan unggah.
	code, rec := e.createAlbum(userA, map[string]any{"judul": "liburan", "fotos": ids(f[2], f[0], f[1])})
	if code != 200 {
		t.Fatalf("create: %d %v", code, rec)
	}
	want := []string{f[2], f[0], f[1]}
	if got := fotosOf(t, rec); !reflect.DeepEqual(got, want) {
		t.Fatalf("create fotos = %v, mau %v", got, want)
	}
	id := rec["id"].(string)
	for _, fid := range f {
		e.wantState(fid, "attached")
	}

	// Tidak ada kolom "fotos" di tabelnya.
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.columns WHERE table_name = 'album' AND column_name = 'fotos'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("kolom fotos: n=%d err=%v", n, err)
	}

	code, got := e.as(userA, "GET", "/api/collections/album/records/"+id, nil)
	if code != 200 || !reflect.DeepEqual(fotosOf(t, got), want) {
		t.Fatalf("get: %d %v", code, got)
	}
	code, list := e.as(userA, "GET", "/api/collections/album/records", nil)
	items, _ := list["items"].([]any)
	if code != 200 || len(items) != 1 || !reflect.DeepEqual(fotosOf(t, items[0].(map[string]any)), want) {
		t.Fatalf("list: %d %v", code, list)
	}
	// ?fields= memilih field berkas banyak.
	code, got = e.as(userA, "GET", "/api/collections/album/records/"+id+"?fields=fotos", nil)
	if code != 200 || len(got) != 1 || !reflect.DeepEqual(fotosOf(t, got), want) {
		t.Fatalf("fields: %d %v", code, got)
	}

	// Update tanpa menyebut fotos: daftar tidak berubah.
	code, got = e.as(userA, "PATCH", "/api/collections/album/records/"+id, map[string]any{"judul": "baru"})
	if code != 200 || !reflect.DeepEqual(fotosOf(t, got), want) {
		t.Fatalf("patch judul: %d %v", code, got)
	}

	// Ubah urutan dan buang satu: berkas yang hilang jadi pending_delete, sisanya tetap attached.
	code, got = e.as(userA, "PATCH", "/api/collections/album/records/"+id, map[string]any{"fotos": ids(f[1], f[2])})
	if code != 200 || !reflect.DeepEqual(fotosOf(t, got), []string{f[1], f[2]}) {
		t.Fatalf("patch urutan: %d %v", code, got)
	}
	e.wantState(f[0], "pending_delete")
	e.wantState(f[1], "attached")
	e.wantState(f[2], "attached")

	// Tambah berkas baru di akhir.
	nf := e.uploadAlbum(userA)
	code, got = e.as(userA, "PATCH", "/api/collections/album/records/"+id, map[string]any{"fotos": ids(f[1], f[2], nf)})
	if code != 200 || !reflect.DeepEqual(fotosOf(t, got), []string{f[1], f[2], nf}) {
		t.Fatalf("patch tambah: %d %v", code, got)
	}
	e.wantState(nf, "attached")

	// Kosongkan: [] dan null sama-sama menghasilkan daftar kosong.
	code, got = e.as(userA, "PATCH", "/api/collections/album/records/"+id, map[string]any{"fotos": nil})
	if code != 200 || len(fotosOf(t, got)) != 0 {
		t.Fatalf("patch kosong: %d %v", code, got)
	}
	for _, fid := range []string{f[1], f[2], nf} {
		e.wantState(fid, "pending_delete")
	}
	// Record tanpa berkas: array kosong, bukan null.
	code, rec = e.createAlbum(userA, map[string]any{"judul": "kosong"})
	if code != 200 || len(fotosOf(t, rec)) != 0 {
		t.Fatalf("create tanpa fotos: %d %v", code, rec)
	}
}

func TestMultiFileValidation(t *testing.T) {
	e := newMultiEnv(t)
	f := e.uploadAlbumN(userA, 4)

	cases := []struct {
		name string
		body map[string]any
		sub  string
	}{
		{"melebihi batas", map[string]any{"fotos": ids(f...)}, "Maksimal 3"},
		{"bukan array", map[string]any{"fotos": f[0]}, "array"},
		{"isi bukan string", map[string]any{"fotos": []any{1}}, "id berkas"},
		{"id tidak valid", map[string]any{"fotos": ids("bukan-uuid")}, "tidak valid"},
		{"duplikat", map[string]any{"fotos": ids(f[0], f[0])}, "lebih dari sekali"},
	}
	for _, tc := range cases {
		code, out := e.createAlbum(userA, tc.body)
		if code != 400 || !strings.Contains(strings.ToLower(jsonOf(out)), strings.ToLower(tc.sub)) {
			t.Errorf("%s: %d %v", tc.name, code, out)
		}
	}
	// Tidak ada yang terpasang dan tidak ada record tersimpan.
	for _, fid := range f {
		e.wantState(fid, "pending")
	}
	if n := e.recordCount("album"); n != 0 {
		t.Fatalf("record tersimpan: %d", n)
	}

	// Berkas milik orang lain dan berkas yang sudah terpasang ditolak dan membatalkan seluruh record.
	other := e.uploadAlbum(userB)
	if code, out := e.createAlbum(userA, map[string]any{"fotos": ids(f[0], other)}); code != 400 {
		t.Fatalf("berkas orang lain: %d %v", code, out)
	}
	e.wantState(f[0], "pending")
	if code, _ := e.createAlbum(userA, map[string]any{"fotos": ids(f[0])}); code != 200 {
		t.Fatal("create sah gagal")
	}
	if code, out := e.createAlbum(userA, map[string]any{"fotos": ids(f[0])}); code != 400 {
		t.Fatalf("berkas sudah terpasang: %d %v", code, out)
	}
	// Berkas untuk field lain (products.foto) ditolak.
	wrong := e.uploadAs(asUser(userA))
	if code, out := e.createAlbum(userA, map[string]any{"fotos": ids(wrong)}); code != 400 {
		t.Fatalf("berkas field lain: %d %v", code, out)
	}
}

// Menghapus record menandai semua berkasnya pending_delete; pembersih lalu menghapus isinya.
func TestMultiFileRecordDeleteMarksAll(t *testing.T) {
	e := newMultiEnv(t)
	f := e.uploadAlbumN(userA, 3)
	_, rec := e.createAlbum(userA, map[string]any{"fotos": ids(f...)})
	id := rec["id"].(string)
	if code, _ := e.as(userA, "DELETE", "/api/collections/album/records/"+id, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	for _, fid := range f {
		e.wantState(fid, "pending_delete")
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _record_files WHERE record_id = $1`, id).Scan(&n)
	if n != 0 {
		t.Fatalf("_record_files tersisa: %d", n)
	}
	e.sweep()
	for _, fid := range f {
		e.wantDeleted(fid)
	}
}

// Field wajib: array kosong ditolak.
func TestMultiFileRequired(t *testing.T) {
	e := newServeEnv(t)
	e.addCollection("wajib", map[string]any{"name": "fotos", "type": "file", "maxFiles": 2, "required": true}, `@request.auth.id != ""`)
	if code, out := e.as(userA, "POST", "/api/collections/wajib/records", map[string]any{}); code != 400 {
		t.Fatalf("tanpa fotos: %d %v", code, out)
	}
	if code, out := e.as(userA, "POST", "/api/collections/wajib/records", map[string]any{"fotos": []any{}}); code != 400 {
		t.Fatalf("fotos kosong: %d %v", code, out)
	}
}

// DELETE /api/files/{id} pada berkas di field berkas banyak melepasnya dari daftar; berkas lain tetap.
func TestMultiFileDeleteSingleFile(t *testing.T) {
	e := newMultiEnv(t)
	f := e.uploadAlbumN(userA, 3)
	_, rec := e.createAlbum(userA, map[string]any{"judul": "x", "fotos": ids(f...)})
	id := rec["id"].(string)

	code, cur := e.as(userA, "GET", "/api/collections/album/records/"+id, nil)
	if code != 200 {
		t.Fatalf("get: %d", code)
	}
	list := fotosOf(t, cur)
	victim := list[0]
	rest := list[1:]
	if code := e.deleteFile(victim, nil); code != 401 {
		t.Fatalf("anonim: %d", code)
	}
	if code := e.deleteFile(victim, asUser(userA)); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	e.wantState(victim, "pending_delete")
	_, cur = e.as(userA, "GET", "/api/collections/album/records/"+id, nil)
	if got := fotosOf(t, cur); !reflect.DeepEqual(got, rest) {
		t.Fatalf("sisa = %v, mau %v", got, rest)
	}
	for _, fid := range rest {
		e.wantState(fid, "attached")
	}
	// Ulangi: sudah tidak ada.
	if code := e.deleteFile(victim, asUser(userA)); code != 404 {
		t.Fatalf("ulang: %d", code)
	}
}

// Field wajib: berkas terakhir tidak boleh dilepas lewat DELETE (400); berkas bukan terakhir boleh.
func TestMultiFileDeleteLastOfRequired(t *testing.T) {
	e := newServeEnv(t)
	e.addCollection("wajib", map[string]any{"name": "fotos", "type": "file", "maxFiles": 2, "required": true}, `@request.auth.id != ""`)
	e.setRule("wajib", "view", `@request.auth.id != ""`)
	var f []string
	for i := 0; i < 2; i++ {
		code, _, out := e.post(upload{query: "collection=wajib&field=fotos", content: pngBytes}, asUser(userA))
		if code != 200 {
			t.Fatalf("upload: %d %v", code, out)
		}
		f = append(f, out["id"].(string))
	}
	if code, out := e.as(userA, "POST", "/api/collections/wajib/records", map[string]any{"fotos": ids(f...)}); code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	if code := e.deleteFile(f[0], asUser(userA)); code != 204 {
		t.Fatalf("delete pertama: %d", code)
	}
	if code := e.deleteFile(f[1], asUser(userA)); code != 400 {
		t.Fatalf("delete terakhir: %d", code)
	}
	e.wantState(f[1], "attached")
}

// Perubahan field berkas banyak memunculkan event realtime update dengan array id berkas.
func TestMultiFileRealtimeSnapshotCarriesIDArray(t *testing.T) {
	e := newMultiEnv(t)
	f := e.uploadAlbumN(userA, 2)
	_, rec := e.createAlbum(userA, map[string]any{"fotos": ids(f...)})
	var data []byte
	if err := e.pool.QueryRow(context.Background(),
		`SELECT data::text::bytea FROM _realtime_outbox WHERE collection = 'album' AND record_id = $1 ORDER BY id DESC LIMIT 1`, rec["id"]).Scan(&data); err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if !strings.Contains(s, f[0]) || !strings.Contains(s, f[1]) || !strings.Contains(s, `"fotos": [`) {
		t.Fatalf("snapshot outbox: %s", s)
	}
}

// Field berkas banyak tidak bisa dipakai di filter atau sort (bukan kolom): ditolak dengan pesan jelas.
func TestMultiFileNotFilterable(t *testing.T) {
	e := newMultiEnv(t)
	if code, out := e.as(userA, "GET", "/api/collections/album/records?filter="+urlQ(`fotos = "x"`), nil); code != 400 {
		t.Fatalf("filter: %d %v", code, out)
	}
	if code, out := e.as(userA, "GET", "/api/collections/album/records?sort=fotos", nil); code != 400 {
		t.Fatalf("sort: %d %v", code, out)
	}
	if code, out := e.as(userA, "GET", "/api/collections/album/records?sort=-created_at&filter="+urlQ(`judul != ""`), nil); code != 200 {
		t.Fatalf("filter sah: %d %v", code, out)
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func urlQ(s string) string { return url.QueryEscape(s) }
