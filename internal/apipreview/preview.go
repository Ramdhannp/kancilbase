// Package apipreview menyusun contoh pemakaian REST API per collection
// (endpoint, curl, contoh response, status code) untuk tab "API Preview" di admin UI.
package apipreview

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Access merangkum siapa yang boleh memanggil endpoint menurut rule-nya.
type Access struct {
	// Kind: locked | public | login | conditional
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// Status adalah satu kemungkinan status code.
type Status struct {
	Code int    `json:"code"`
	Text string `json:"text"`
}

// Endpoint adalah contoh satu endpoint.
type Endpoint struct {
	ID             string   `json:"id"`
	Method         string   `json:"method"`
	Path           string   `json:"path"`
	Title          string   `json:"title"`
	Op             string   `json:"op,omitempty"`
	Rule           *string  `json:"rule"`
	Access         *Access  `json:"access,omitempty"`
	Description    string   `json:"description"`
	Curl           string   `json:"curl"`
	Fetch          string   `json:"fetch"`
	SDK            string   `json:"sdk"`
	ResponseStatus string   `json:"responseStatus"`
	Response       any      `json:"response"`
	Statuses       []Status `json:"statuses"`
}

// Param adalah parameter query untuk list.
type Param struct {
	Name    string `json:"name"`
	Example string `json:"example"`
	Text    string `json:"text"`
}

// Preview adalah seluruh isi tab API Preview untuk satu collection.
type Preview struct {
	BaseURL    string     `json:"baseUrl"`
	Collection string     `json:"collection"`
	Endpoints  []Endpoint `json:"endpoints"`
	ListParams []Param    `json:"listParams"`
	ErrorShape any        `json:"errorShape"`
}

var loginRule = regexp.MustCompile(`^@request\.auth\.id\s*!=\s*""$`)

// RuleAccess mengelompokkan rule untuk ditampilkan.
func RuleAccess(rule *string) Access {
	if rule == nil {
		return Access{Kind: "locked", Label: "Hanya superuser"}
	}
	r := strings.TrimSpace(*rule)
	switch {
	case r == "@public":
		return Access{Kind: "public", Label: "Publik"}
	case loginRule.MatchString(r):
		return Access{Kind: "login", Label: "Harus login"}
	}
	return Access{Kind: "conditional", Label: "Bersyarat"}
}

const sampleID = "3f9a7c2e-1d4b-4e8a-b6c5-7d2e9f0a1b3c"

func sampleValue(f schema.Field) any {
	switch f.Type {
	case schema.FieldNumber:
		return 42
	case schema.FieldBool:
		return true
	case schema.FieldDate:
		return "2026-12-01T09:00:00.000Z"
	case schema.FieldJSON:
		return map[string]any{"kunci": "nilai"}
	case schema.FieldRelation:
		return "8c1f2d3e-4b5a-4c6d-9e7f-0a1b2c3d4e5f"
	case schema.FieldSelect:
		if len(f.Options) > 0 {
			return f.Options[0]
		}
		return nil
	case schema.FieldFile:
		if f.Multi() {
			return []any{"dokumen_a1b2c3.png"}
		}
		return "dokumen_a1b2c3.png"
	}
	if f.Name == "email" {
		return "rani@contoh.id"
	}
	return "contoh " + f.Name
}

// orderedRecord menjaga urutan kolom sesuai urutan field saat di-encode ke JSON.
type orderedRecord struct {
	keys   []string
	values map[string]any
}

func (o orderedRecord) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteString("{")
	for i, k := range o.keys {
		if i > 0 {
			b.WriteString(",")
		}
		kb, _ := json.Marshal(k)
		vb, err := json.Marshal(o.values[k])
		if err != nil {
			return nil, err
		}
		b.Write(kb)
		b.WriteString(":")
		b.Write(vb)
	}
	b.WriteString("}")
	return []byte(b.String()), nil
}

func (o orderedRecord) with(extra map[string]any) orderedRecord {
	values := map[string]any{}
	for k, v := range o.values {
		values[k] = v
	}
	for k, v := range extra {
		values[k] = v
	}
	return orderedRecord{keys: o.keys, values: values}
}

// sampleRecord memakai record asli bila ada (tanpa field hidden), selain itu nilai contoh.
func sampleRecord(c *schema.Collection, first map[string]any) orderedRecord {
	rec := orderedRecord{values: map[string]any{}}
	for _, f := range c.Fields {
		if f.Hidden {
			continue
		}
		rec.keys = append(rec.keys, f.Name)
		switch {
		case first != nil:
			rec.values[f.Name] = first[f.Name]
		case f.Name == "id":
			rec.values[f.Name] = sampleID
		default:
			rec.values[f.Name] = sampleValue(f)
		}
	}
	return rec
}

func sampleBody(c *schema.Collection) orderedRecord {
	body := orderedRecord{values: map[string]any{}}
	add := func(k string, v any) {
		if _, ok := body.values[k]; !ok {
			body.keys = append(body.keys, k)
		}
		body.values[k] = v
	}
	for _, f := range c.Fields {
		if f.System || f.Hidden {
			continue
		}
		add(f.Name, sampleValue(f))
	}
	if c.Type == schema.TypeAuth {
		add("email", "rani@contoh.id")
		add("password", "rahasia123")
		add("passwordConfirm", "rahasia123")
	}
	return body
}

// shellQuote membungkus s dengan kutip tunggal yang aman untuk shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func curl(method, url string, auth bool, body any) string {
	lines := []string{"curl " + shellQuote(url)}
	if method != "GET" {
		lines[0] = "curl -X " + method + " " + shellQuote(url)
	}
	if auth {
		lines = append(lines, `  -H "Authorization: Bearer $TOKEN"`)
	}
	if body != nil {
		b, _ := json.Marshal(body)
		lines = append(lines, `  -H "Content-Type: application/json"`, "  -d "+shellQuote(string(b)))
	}
	return strings.Join(lines, " \\\n")
}

// fetchSnippet: contoh fetch bawaan browser/Node (format sama dengan ui/src/lib/api.ts).
func fetchSnippet(method, url string, auth bool, body any) string {
	var headers, init []string
	if auth {
		headers = append(headers, "Authorization: `Bearer ${token}`")
	}
	if body != nil {
		headers = append(headers, `"Content-Type": "application/json"`)
	}
	if method != "GET" {
		init = append(init, `  method: "`+method+`",`)
	}
	if len(headers) > 0 {
		init = append(init, "  headers: { "+strings.Join(headers, ", ")+" },")
	}
	if body != nil {
		b, _ := json.MarshalIndent(body, "  ", "  ")
		init = append(init, "  body: JSON.stringify("+string(b)+"),")
	}
	call := `await fetch("` + url + `")`
	if len(init) > 0 {
		call = `await fetch("` + url + "\", {\n" + strings.Join(init, "\n") + "\n})"
	}
	out := "const res = " + call + "\nif (!res.ok) throw await res.json() // { code, message, data }"
	if method != "DELETE" {
		out += "\nconst data = await res.json()"
	}
	return out
}

// sdkLogin: "" (publik), "superuser" (rule kosong), atau nama collection auth untuk login.
func sdkSnippet(baseURL, lines, login string) string {
	var b strings.Builder
	b.WriteString("import KancilBase from \"kancilbase\"\n\nconst kb = new KancilBase(\"" + baseURL + "\")\n\n")
	switch login {
	case "":
	case "superuser":
		b.WriteString("// Rule kosong: hanya superuser yang boleh.\nawait kb.admins.authWithPassword(email, password)\n\n")
	default:
		b.WriteString("// Login dulu; token disimpan & diperbarui otomatis oleh SDK.\nawait kb.collection(\"" + login + "\").authWithPassword(email, password)\n\n")
	}
	b.WriteString(lines)
	return b.String()
}

func jsJSON(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

var unauthorized = Status{401, "Belum login, token tidak valid, atau kedaluwarsa"}

func ruleFor(c *schema.Collection, op string) *string {
	switch op {
	case "list":
		return c.Rules.List
	case "view":
		return c.Rules.View
	case "create":
		return c.Rules.Create
	case "update":
		return c.Rules.Update
	case "delete":
		return c.Rules.Delete
	}
	return nil
}

// Build menyusun pratinjau API. first = record pertama (tanpa field hidden) atau nil;
// total = jumlah record untuk contoh response list.
func Build(baseURL string, c *schema.Collection, first map[string]any, total int64) Preview {
	base := "/api/collections/" + c.Name + "/records"
	record := sampleRecord(c, first)
	id := fmt.Sprint(record.values["id"])
	needsAuth := func(op string) bool { return RuleAccess(ruleFor(c, op)).Kind != "public" }
	// Login yang dibutuhkan contoh SDK, sama dengan UI: superuser bila rule kosong.
	sdkLogin := func(op string) string {
		switch {
		case ruleFor(c, op) == nil:
			return "superuser"
		case !needsAuth(op):
			return ""
		case c.Type == schema.TypeAuth:
			return c.Name
		default:
			return "users"
		}
	}
	col := `kb.collection("` + c.Name + `")`

	var patch map[string]any
	for _, f := range c.Fields {
		if !f.System && !f.Hidden {
			patch = map[string]any{f.Name: sampleValue(f)}
			break
		}
	}
	if patch == nil {
		patch = map[string]any{}
	}

	op := func(e Endpoint) Endpoint {
		e.Rule = ruleFor(c, e.Op)
		a := RuleAccess(e.Rule)
		e.Access = &a
		return e
	}

	createLogin := sdkLogin("create")
	if c.Type == schema.TypeAuth && c.Rules.Create != nil {
		createLogin = "" // pendaftaran pengguna baru tidak perlu login
	}

	updateDesc := "Mengubah sebagian field. Rule update dinilai terhadap data SEBELUM diubah; nilai baru divalidasi lewat @request.body.*."
	updateStatuses := []Status{
		{200, "Record diperbarui"}, {400, "Validasi field gagal"}, unauthorized,
		{403, "Boleh dilihat, tapi rule update menolak"}, {404, "Tidak ada, atau tidak lolos rule view"},
	}
	if c.Type == schema.TypeAuth {
		updateDesc += " Mengganti password, atau email ke alamat lain, oleh non-superuser wajib menyertakan oldPassword (password akun saat ini); salah atau kosong menjawab 400 pada field oldPassword."
		updateStatuses = append(updateStatuses, Status{429, "Terlalu banyak oldPassword salah (batas laju seperti login)"})
	}
	createDesc := "Membuat record baru. Bila rule create tidak lolos, transaksi di-rollback dan tidak ada baris tersimpan."
	if c.Type == schema.TypeAuth {
		createDesc = "Mendaftarkan pengguna baru. Password disimpan sebagai hash argon2id dan tidak pernah dikirim balik."
	}

	endpoints := []Endpoint{
		op(Endpoint{
			ID: "list", Method: "GET", Path: base, Title: "List record", Op: "list",
			Description:    "Daftar record dengan filter, sort, pagination, expand relasi, dan pilihan kolom. Baris yang tidak lolos rule tersaring diam-diam.",
			Curl:           curl("GET", baseURL+base+"?page=1&perPage=30&sort=-created_at", needsAuth("list"), nil),
			Fetch:          fetchSnippet("GET", baseURL+base+"?page=1&perPage=30&sort=-created_at", needsAuth("list"), nil),
			SDK:            sdkSnippet(baseURL, "const list = await "+col+`.getList(1, 30, { sort: "-created_at" })`, sdkLogin("list")),
			ResponseStatus: "200 OK",
			Response: map[string]any{
				"page": 1, "perPage": 30, "totalItems": total,
				"totalPages": int(math.Max(1, math.Ceil(float64(total)/30))), "items": []any{record},
			},
			Statuses: []Status{{200, "Selalu 200; record yang tidak boleh dilihat tidak ikut"}, unauthorized},
		}),
		op(Endpoint{
			ID: "view", Method: "GET", Path: base + "/{id}", Title: "Lihat record", Op: "view",
			Description:    "Satu record berdasarkan id. Bila rule view tidak lolos, dibalas 404 supaya keberadaan record tidak bocor.",
			Curl:           curl("GET", baseURL+base+"/"+id, needsAuth("view"), nil),
			Fetch:          fetchSnippet("GET", baseURL+base+"/"+id, needsAuth("view"), nil),
			SDK:            sdkSnippet(baseURL, "const record = await "+col+`.getOne("`+id+`")`, sdkLogin("view")),
			ResponseStatus: "200 OK",
			Response:       record,
			Statuses:       []Status{{200, "Record ditemukan"}, unauthorized, {404, "Tidak ada, atau tidak lolos rule view"}},
		}),
		op(Endpoint{
			ID: "create", Method: "POST", Path: base, Title: "Buat record", Op: "create",
			Description:    createDesc,
			Curl:           curl("POST", baseURL+base, needsAuth("create"), sampleBody(c)),
			Fetch:          fetchSnippet("POST", baseURL+base, needsAuth("create"), sampleBody(c)),
			SDK:            sdkSnippet(baseURL, "const record = await "+col+".create("+jsJSON(sampleBody(c))+")", createLogin),
			ResponseStatus: "200 OK",
			Response:       record,
			Statuses:       []Status{{200, "Record dibuat"}, {400, "Validasi field gagal"}, unauthorized, {403, "Rule create menolak (rollback)"}},
		}),
		op(Endpoint{
			ID: "update", Method: "PATCH", Path: base + "/{id}", Title: "Ubah record", Op: "update",
			Description:    updateDesc,
			Curl:           curl("PATCH", baseURL+base+"/"+id, needsAuth("update"), patch),
			Fetch:          fetchSnippet("PATCH", baseURL+base+"/"+id, needsAuth("update"), patch),
			SDK:            sdkSnippet(baseURL, "const record = await "+col+`.update("`+id+`", `+jsJSON(patch)+")", sdkLogin("update")),
			ResponseStatus: "200 OK",
			Response:       record.with(patch),
			Statuses:       updateStatuses,
		}),
		op(Endpoint{
			ID: "delete", Method: "DELETE", Path: base + "/{id}", Title: "Hapus record", Op: "delete",
			Description:    "Menghapus record. Gagal bila record masih dirujuk record lain lewat relation.",
			Curl:           curl("DELETE", baseURL+base+"/"+id, needsAuth("delete"), nil),
			Fetch:          fetchSnippet("DELETE", baseURL+base+"/"+id, needsAuth("delete"), nil),
			SDK:            sdkSnippet(baseURL, "await "+col+`.delete("`+id+`")`, sdkLogin("delete")),
			ResponseStatus: "204 No Content",
			Response:       nil,
			Statuses: []Status{
				{204, "Record dihapus"}, unauthorized, {403, "Boleh dilihat, tapi rule delete menolak"},
				{404, "Tidak ada, atau tidak lolos rule view"}, {409, "Masih dirujuk record lain"},
			},
		}),
	}

	if c.Type == schema.TypeAuth {
		authBase := "/api/collections/" + c.Name
		tokens := func(refresh string) map[string]any {
			return map[string]any{"token": "eyJhbGciOiJIUzI1NiIs…", "refreshToken": refresh, "record": record}
		}
		endpoints = append(endpoints,
			Endpoint{
				ID: "auth-with-password", Method: "POST", Path: authBase + "/auth-with-password", Title: "Login email & password",
				Description:    "Mengembalikan access token (JWT, berumur pendek) dan refresh token. Dibatasi rate limit per instance.",
				Curl:           curl("POST", baseURL+authBase+"/auth-with-password", false, map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"}),
				Fetch:          fetchSnippet("POST", baseURL+authBase+"/auth-with-password", false, map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"}),
				SDK:            sdkSnippet(baseURL, "const { token, record } = await "+col+`.authWithPassword("rani@contoh.id", "rahasia123")`, ""),
				ResponseStatus: "200 OK",
				Response:       tokens("rt_9f8e7d6c…"),
				Statuses:       []Status{{200, "Login berhasil"}, {400, "Email atau password salah"}, {429, "Terlalu banyak percobaan"}},
			},
			Endpoint{
				ID: "auth-refresh", Method: "POST", Path: authBase + "/auth-refresh", Title: "Perbarui token",
				Description:    "Menukar refresh token dengan access token baru. Refresh token lama dicabut.",
				Curl:           curl("POST", baseURL+authBase+"/auth-refresh", false, map[string]any{"refreshToken": "rt_9f8e7d6c…"}),
				Fetch:          fetchSnippet("POST", baseURL+authBase+"/auth-refresh", false, map[string]any{"refreshToken": "rt_9f8e7d6c…"}),
				SDK:            sdkSnippet(baseURL, "// SDK memperbarui token sendiri sebelum kedaluwarsa; panggil manual bila perlu.\nawait "+col+".authRefresh()", ""),
				ResponseStatus: "200 OK",
				Response:       tokens("rt_1a2b3c4d…"),
				Statuses:       []Status{{200, "Token baru"}, unauthorized},
			},
			Endpoint{
				ID: "auth-logout", Method: "POST", Path: authBase + "/auth-logout", Title: "Logout",
				Description:    "Mencabut sesi yang sedang dipakai.",
				Curl:           curl("POST", baseURL+authBase+"/auth-logout", true, nil),
				Fetch:          fetchSnippet("POST", baseURL+authBase+"/auth-logout", true, nil),
				SDK:            sdkSnippet(baseURL, "await "+col+".logout()", ""),
				ResponseStatus: "204 No Content",
				Statuses:       []Status{{204, "Sesi dicabut"}, unauthorized},
			},
		)
	}

	return Preview{
		BaseURL:    baseURL,
		Collection: c.Name,
		Endpoints:  endpoints,
		ListParams: []Param{
			{"page", "1", "Halaman, mulai dari 1"},
			{"perPage", "30", "Jumlah record per halaman (maks. 500)"},
			{"filter", "(status='published' && created_at>='2026-01-01')", "Kondisi dengan sintaks rule"},
			{"sort", "-created_at,title", "Urutan; awalan - untuk menurun"},
			{"expand", "owner", "Ikut ambil record relasi"},
			{"fields", "id,title", "Pilih kolom yang dikirim"},
		},
		ErrorShape: map[string]any{"code": 403, "message": "Rule menolak akses.", "data": map[string]any{}},
	}
}
