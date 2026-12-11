package api

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// Batas paginasi untuk endpoint daftar admin (log plugin, berkas).
const (
	defaultAdminPerPage = 20
	maxAdminPerPage     = 100
)

// pageParams membaca ?page= dan ?perPage= dengan batas baku untuk endpoint daftar admin.
func pageParams(r *http.Request) (page, perPage int, err error) {
	page, perPage = 1, defaultAdminPerPage
	q := r.URL.Query()
	if v := q.Get("page"); v != "" {
		if page, err = strconv.Atoi(v); err != nil || page < 1 {
			return 0, 0, &schema.ValidationError{Field: "page", Message: "page harus bilangan bulat ≥ 1."}
		}
	}
	if v := q.Get("perPage"); v != "" {
		if perPage, err = strconv.Atoi(v); err != nil || perPage < 1 || perPage > maxAdminPerPage {
			return 0, 0, &schema.ValidationError{Field: "perPage", Message: fmt.Sprintf("perPage harus 1–%d.", maxAdminPerPage)}
		}
	}
	return page, perPage, nil
}

// timeRange membaca ?from= dan ?to= (RFC 3339 atau YYYY-MM-DD). "to" berupa tanggal berlaku
// sampai akhir hari itu. Hasilnya batas [from, to) dalam UTC; nil = tidak dibatasi.
func timeRange(r *http.Request) (from, to *time.Time, err error) {
	parse := func(field string, endOfDay bool) (*time.Time, error) {
		v := r.URL.Query().Get(field)
		if v == "" {
			return nil, nil
		}
		if t, e := time.Parse(time.RFC3339, v); e == nil {
			t = t.UTC()
			if endOfDay {
				t = t.Add(time.Microsecond) // batas atas eksklusif (presisi timestamptz)
			}
			return &t, nil
		}
		if t, e := time.Parse("2006-01-02", v); e == nil {
			if endOfDay {
				t = t.AddDate(0, 0, 1)
			}
			return &t, nil
		}
		return nil, &schema.ValidationError{Field: field, Message: field + " harus berformat RFC 3339 atau YYYY-MM-DD."}
	}
	if from, err = parse("from", false); err != nil {
		return
	}
	to, err = parse("to", true)
	return
}

// likePattern membuat pola ILIKE "mengandung" dengan wildcard milik pengguna di-escape.
func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// whereBuilder menyusun klausa WHERE berparameter.
type whereBuilder struct {
	conds []string
	args  []any
}

func (b *whereBuilder) add(cond string, arg any) {
	b.args = append(b.args, arg)
	b.conds = append(b.conds, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(b.args))))
}

func (b *whereBuilder) sql() string {
	if len(b.conds) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(b.conds, " AND ")
}

func (b *whereBuilder) clone() *whereBuilder {
	return &whereBuilder{conds: append([]string(nil), b.conds...), args: append([]any(nil), b.args...)}
}

var (
	validPaymentStatus = []string{"pending", "paid", "expired", "failed", "refunded"}
	validOTPStatus     = []string{"sent", "verified", "expired", "failed", "rate_limited", "send_failed"}
	validPurpose       = []string{"login", "register", "reset"}
	providerName       = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
)

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

// enumParam membaca satu nilai saringan yang harus salah satu dari set (kosong = tidak disaring).
func enumParam(r *http.Request, field string, set []string) (string, error) {
	v := r.URL.Query().Get(field)
	if v != "" && !oneOf(v, set) {
		return "", &schema.ValidationError{Field: field, Message: field + " harus salah satu dari: " + strings.Join(set, ", ") + "."}
	}
	return v, nil
}

func providerParam(r *http.Request) (string, error) {
	v := r.URL.Query().Get("provider")
	if v != "" && (len(v) > 40 || !providerName.MatchString(v)) {
		return "", &schema.ValidationError{Field: "provider", Message: "provider tidak valid."}
	}
	return v, nil
}

// maskedPhone / phoneDigits: nomor telepon tidak pernah keluar utuh. Database sudah menolak nomor
// lengkap (CHECK _otp_logs_phone_masked); lapisan ini menjaga bila ada baris lama atau kolom
// terisi lewat jalur lain.
var maskedPhone = regexp.MustCompile(`^\+[0-9]{2,7}\*{3,8}[0-9]{2,4}$`)

func maskPhone(s string) string {
	if maskedPhone.MatchString(s) {
		return s
	}
	d := make([]rune, 0, len(s))
	for _, c := range s {
		if c >= '0' && c <= '9' {
			d = append(d, c)
		}
	}
	if len(d) < 6 {
		return "****"
	}
	return "+" + string(d[:3]) + "****" + string(d[len(d)-2:])
}

var longDigits = regexp.MustCompile(`[0-9]{6,}`)

// scrubMessage menyembunyikan deretan angka panjang (kode OTP atau nomor) yang terselip di teks.
func scrubMessage(s *string) *string {
	if s == nil {
		return nil
	}
	out := longDigits.ReplaceAllString(*s, "***")
	return &out
}

type paymentLogItem struct {
	ID            string `json:"id"`
	Provider      string `json:"provider"`
	OrderID       string `json:"orderId"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
	Method        string `json:"method"`
	Status        string `json:"status"`
	CallbackCheck string `json:"callbackCheck"`
	// Rejected: callback terakhir ditolak (tanda tangan tidak cocok); status tidak diubah olehnya.
	Rejected    bool       `json:"rejected"`
	ProviderRef *string    `json:"providerRef"`
	RequestID   *string    `json:"requestId"`
	Message     *string    `json:"message"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	PaidAt      *time.Time `json:"paidAt"`
}

type otpLogItem struct {
	ID          string     `json:"id"`
	Plugin      string     `json:"plugin"`
	Provider    string     `json:"provider"`
	PhoneMasked string     `json:"phoneMasked"`
	Purpose     string     `json:"purpose"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	RequestID   *string    `json:"requestId"`
	Message     *string    `json:"message"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
}

func totalPages(total int64, perPage int) int {
	if total == 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}

// summarize menghitung baris per status (dengan semua saringan KECUALI status, supaya chip
// status di UI tetap menunjukkan jumlah status lain) dan mengisi nol untuk status tanpa baris.
func (s *Server) summarize(ctx context.Context, table, statusCol string, statuses []string, w *whereBuilder) (map[string]int64, int64, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+statusCol+", count(*) FROM "+table+w.sql()+" GROUP BY 1", w.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make(map[string]int64, len(statuses))
	for _, st := range statuses {
		out[st] = 0
	}
	var total int64
	for rows.Next() {
		var st string
		var n int64
		if err := rows.Scan(&st, &n); err != nil {
			return nil, 0, err
		}
		out[st], total = n, total+n
	}
	return out, total, rows.Err()
}

// GET /api/admin/plugins/logs/payments?provider=&status=&from=&to=&q=&page=&perPage=
//
// Transaksi pembayaran (_payment_transactions), terbaru dulu. provider = nama plugin (midtrans,
// xendit). q mencari nomor pesanan atau id penyedia. summary.byStatus memakai semua saringan kecuali
// status; summary.rejectedCallbacks menghitung callback yang ditolak pada saringan yang sama.
// Kunci API dan tanda tangan mentah tidak ada di tabelnya, dan tidak ikut dikirim.
func (s *Server) paymentLogs(w http.ResponseWriter, r *http.Request) {
	page, perPage, err := pageParams(r)
	var provider, status, q string
	var from, to *time.Time
	if err == nil {
		provider, err = providerParam(r)
	}
	if err == nil {
		status, err = enumParam(r, "status", validPaymentStatus)
	}
	if err == nil {
		from, to, err = timeRange(r)
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	q = strings.TrimSpace(r.URL.Query().Get("q"))

	base := &whereBuilder{}
	if provider != "" {
		base.add("plugin = ?", provider)
	}
	if from != nil {
		base.add("created_at >= ?", *from)
	}
	if to != nil {
		base.add("created_at < ?", *to)
	}
	if q != "" {
		p := likePattern(q)
		base.args = append(base.args, p)
		n := strconv.Itoa(len(base.args))
		base.conds = append(base.conds, "(order_id ILIKE $"+n+" OR provider_ref ILIKE $"+n+")")
	}
	byStatus, total, err := s.summarize(r.Context(), "_payment_transactions", "status", validPaymentStatus, base)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	var rejected int64
	rw := base.clone()
	rw.conds = append(rw.conds, "callback_check = 'invalid_signature'")
	if err := s.Pool.QueryRow(r.Context(), "SELECT count(*) FROM _payment_transactions"+rw.sql(), rw.args...).Scan(&rejected); err != nil {
		s.handleError(w, r, err)
		return
	}

	list := base.clone()
	matched := total
	if status != "" {
		list.add("status = ?", status)
		matched = byStatus[status]
	}
	args := append(list.args, perPage, (page-1)*perPage)
	rows, err := s.Pool.Query(r.Context(), `SELECT id::text, plugin, order_id, amount, currency, method, status, callback_check,
		provider_ref, request_id, message, created_at, updated_at, paid_at
		FROM _payment_transactions`+list.sql()+` ORDER BY created_at DESC, id DESC LIMIT $`+strconv.Itoa(len(list.args)+1)+` OFFSET $`+strconv.Itoa(len(list.args)+2), args...)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	defer rows.Close()
	items := []paymentLogItem{}
	for rows.Next() {
		var it paymentLogItem
		if err := rows.Scan(&it.ID, &it.Provider, &it.OrderID, &it.Amount, &it.Currency, &it.Method, &it.Status, &it.CallbackCheck,
			&it.ProviderRef, &it.RequestID, &it.Message, &it.CreatedAt, &it.UpdatedAt, &it.PaidAt); err != nil {
			s.handleError(w, r, err)
			return
		}
		it.Rejected = it.CallbackCheck == "invalid_signature"
		it.Message = scrubMessage(it.Message)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"page": page, "perPage": perPage, "totalItems": matched, "totalPages": totalPages(matched, perPage), "items": items,
		"summary": map[string]any{"total": total, "byStatus": byStatus, "rejectedCallbacks": rejected},
	})
}

// GET /api/admin/plugins/logs/otp?provider=&status=&purpose=&from=&to=&q=&page=&perPage=
//
// Permintaan OTP (_otp_logs), terbaru dulu. provider = adapter pengirim (fonnte, wablas, twilio).
// q mencari nomor tersamar atau request id. Nomor telepon selalu tersamar (+62857****2681); kode OTP,
// hash kode, dan hash nomor tidak pernah dikirim.
func (s *Server) otpLogs(w http.ResponseWriter, r *http.Request) {
	page, perPage, err := pageParams(r)
	var provider, status, purpose string
	var from, to *time.Time
	if err == nil {
		provider, err = providerParam(r)
	}
	if err == nil {
		status, err = enumParam(r, "status", validOTPStatus)
	}
	if err == nil {
		purpose, err = enumParam(r, "purpose", validPurpose)
	}
	if err == nil {
		from, to, err = timeRange(r)
	}
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	base := &whereBuilder{}
	if provider != "" {
		base.add("provider = ?", provider)
	}
	if purpose != "" {
		base.add("purpose = ?", purpose)
	}
	if from != nil {
		base.add("created_at >= ?", *from)
	}
	if to != nil {
		base.add("created_at < ?", *to)
	}
	if q != "" {
		p := likePattern(q)
		base.args = append(base.args, p)
		n := strconv.Itoa(len(base.args))
		base.conds = append(base.conds, "(phone_masked ILIKE $"+n+" OR request_id ILIKE $"+n+")")
	}
	byStatus, total, err := s.summarize(r.Context(), "_otp_logs", "status", validOTPStatus, base)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	list := base.clone()
	matched := total
	if status != "" {
		list.add("status = ?", status)
		matched = byStatus[status]
	}
	args := append(list.args, perPage, (page-1)*perPage)
	rows, err := s.Pool.Query(r.Context(), `SELECT id::text, plugin, provider, phone_masked, purpose, status, attempts,
		request_id, message, created_at, expires_at, finished_at
		FROM _otp_logs`+list.sql()+` ORDER BY created_at DESC, id DESC LIMIT $`+strconv.Itoa(len(list.args)+1)+` OFFSET $`+strconv.Itoa(len(list.args)+2), args...)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	defer rows.Close()
	items := []otpLogItem{}
	for rows.Next() {
		var it otpLogItem
		if err := rows.Scan(&it.ID, &it.Plugin, &it.Provider, &it.PhoneMasked, &it.Purpose, &it.Status, &it.Attempts,
			&it.RequestID, &it.Message, &it.CreatedAt, &it.ExpiresAt, &it.FinishedAt); err != nil {
			s.handleError(w, r, err)
			return
		}
		it.PhoneMasked = maskPhone(it.PhoneMasked)
		it.Message = scrubMessage(it.Message)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		s.handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"page": page, "perPage": perPage, "totalItems": matched, "totalPages": totalPages(matched, perPage), "items": items,
		"summary": map[string]any{"total": total, "byStatus": byStatus},
	})
}
