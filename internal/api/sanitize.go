package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
)

// secretKeys nama kolom internal yang tidak boleh keluar di respons mana pun, walau pengembang
// mengembalikannya sendiri (mis. baris mentah $app.db().query() atau e.auth di endpoint kustom).
var secretKeys = map[string]bool{
	"password_hash":       true,
	"refresh_token_hash":  true,
	"previous_token_hash": true,
	"token_hash":          true,
	"code_verifier":       true,
}

// scrubSecrets membuang secretKeys secara rekursif dari nilai JSON hasil decode.
func scrubSecrets(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if secretKeys[strings.ToLower(k)] {
				delete(x, k)
				continue
			}
			x[k] = scrubSecrets(e)
		}
	case []any:
		for i, e := range x {
			x[i] = scrubSecrets(e)
		}
	}
	return v
}

// scrubRaw seperti scrubSecrets untuk JSON mentah; JSON yang tidak bisa dibaca dibiarkan.
func scrubRaw(raw json.RawMessage) any {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // angka besar tidak berubah presisi
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw
	}
	return scrubSecrets(v)
}

// withSecurityHeaders header aman untuk semua respons API: tidak ada sniffing tipe konten, tidak
// ada referrer (kode OAuth2 di URL tidak ikut terkirim ke situs lain).
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// writeAuthJSON respons berisi token: tidak boleh disimpan cache mana pun.
func writeAuthJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, status, v)
}
