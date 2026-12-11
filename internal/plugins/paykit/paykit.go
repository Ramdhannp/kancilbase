// Package paykit berisi bagian yang sama di semua plugin pembayaran (Midtrans, Xendit): validasi
// permintaan checkout, dan akses ke tabel _payment_transactions (buat, kunci, tandai notifikasi palsu).
package paykit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// MaxOrderID panjang maksimal nomor pesanan (sama dengan CHECK di _payment_transactions.order_id).
const MaxOrderID = 100

var uuidFormat = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsUUID apakah s berbentuk UUID huruf kecil (id transaksi yang kita buat sendiri).
func IsUUID(s string) bool { return uuidFormat.MatchString(s) }

// HasControl apakah s memuat karakter kontrol.
func HasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// BadRequest galat 400 dengan nama field yang bermasalah.
func BadRequest(msg, field string) error {
	return &plugins.Error{Status: http.StatusBadRequest, Message: msg, Data: map[string]any{"code": "invalid_request", "field": field}}
}

// DecodeStrict menolak field yang tidak dikenal dan lebih dari satu nilai JSON.
func DecodeStrict(body []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("lebih dari satu nilai JSON")
	}
	return nil
}

// Customer data pembeli opsional di permintaan checkout.
type Customer struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
}

// Checkout isi permintaan checkout semua plugin pembayaran.
type Checkout struct {
	OrderID  string    `json:"order_id"`
	Amount   *int64    `json:"amount"`
	Customer *Customer `json:"customer"`
}

// ParseCheckout membaca dan memvalidasi body checkout; maxAmount batas nominal penyedia (rupiah).
// amount opsional di sini: dipakai hanya bila amount_source=client (Orders.Amount yang mewajibkannya);
// pada amount_source=collection nilainya diabaikan karena nominal berasal dari server. Bila ada, tetap
// harus bilangan bulat rupiah yang masuk akal.
func ParseCheckout(body []byte, maxAmount int64) (*Checkout, error) {
	var c Checkout
	if err := DecodeStrict(body, &c); err != nil {
		return nil, BadRequest("Body harus JSON yang valid: {order_id, amount, customer?}.", "body")
	}
	if c.OrderID == "" || utf8.RuneCountInString(c.OrderID) > MaxOrderID || HasControl(c.OrderID) || strings.TrimSpace(c.OrderID) != c.OrderID {
		return nil, BadRequest("order_id wajib diisi (maksimal 100 karakter, tanpa karakter kontrol).", "order_id")
	}
	if c.Amount != nil && (*c.Amount <= 0 || *c.Amount > maxAmount) {
		return nil, BadRequest("amount harus bilangan bulat rupiah lebih dari 0 dan tidak melebihi batas penyedia.", "amount")
	}
	if cu := c.Customer; cu != nil {
		if utf8.RuneCountInString(cu.Name) > 100 || HasControl(cu.Name) {
			return nil, BadRequest("customer.name maksimal 100 karakter.", "customer.name")
		}
		if cu.Email != "" {
			if a, err := mail.ParseAddress(cu.Email); err != nil || a.Address != cu.Email || len(cu.Email) > 254 {
				return nil, BadRequest("customer.email tidak valid.", "customer.email")
			}
		}
		if len(cu.Phone) > 19 || HasControl(cu.Phone) {
			return nil, BadRequest("customer.phone tidak valid.", "customer.phone")
		}
	}
	return &c, nil
}

// InsertTransaction membuat baris transaksi pending dan mengembalikan id-nya. providerRef boleh
// kosong (diisi nanti); method nilai awal sebelum pembeli memilih metode.
func InsertTransaction(ctx context.Context, db records.DB, plugin, orderID string, amount int64, method string) (string, error) {
	rows, err := db.Query(ctx, `INSERT INTO _payment_transactions (plugin, order_id, amount, method)
		VALUES ($1, $2, $3, $4) RETURNING id::text`, plugin, orderID, amount, method)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var id string
	if rows.Next() {
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
	}
	return id, rows.Err()
}

// Locked baris transaksi yang sedang dikunci.
type Locked struct {
	Status      string
	Amount      int64
	OrderID     string
	ProviderRef *string
}

// LockTransaction membaca dan mengunci (FOR UPDATE) baris milik plugin; notifikasi untuk satu
// transaksi jadi berurutan. found=false bila id tidak ada atau milik plugin lain.
func LockTransaction(ctx context.Context, db records.DB, plugin, id string) (l Locked, found bool, err error) {
	rows, err := db.Query(ctx, `SELECT status, amount, order_id, provider_ref FROM _payment_transactions
		WHERE id = $1::uuid AND plugin = $2 FOR UPDATE`, id, plugin)
	if err != nil {
		return l, false, err
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.Scan(&l.Status, &l.Amount, &l.OrderID, &l.ProviderRef); err != nil {
			return l, false, err
		}
		found = true
	}
	return l, found, rows.Err()
}

// FlagInvalid menandai transaksi yang masih pending bahwa ada notifikasi bertanda tangan/token
// palsu. Transaksi paid/refunded tidak disentuh (schema mewajibkan callback_check=verified untuk
// keduanya) dan yang sudah berakhir juga tidak. Mengembalikan error database, bukan hasil tanda.
func FlagInvalid(ctx context.Context, db records.DB, plugin, id string) error {
	if !IsUUID(id) {
		return nil
	}
	_, err := db.Exec(ctx, `UPDATE _payment_transactions SET callback_check = 'invalid_signature',
			message = 'notifikasi dengan tanda tangan atau token tidak valid ditolak', updated_at = now()
		WHERE id = $1::uuid AND plugin = $2 AND status = 'pending'`, id, plugin)
	return err
}

// Allowed apakah transisi from → to diizinkan untuk transaksi yang BUKAN pending: paid hanya bisa
// menjadi refunded; failed, expired, refunded adalah akhir. Transaksi pending boleh menerima
// notifikasi apa pun (juga pending lagi, untuk mencatat metode/id penyedia).
func Allowed(from, to string) bool {
	return from == "paid" && to == "refunded"
}

// Settled apakah notifikasi tidak boleh mengubah baris: bukan pending dan transisinya tidak diizinkan
// atau tidak berubah.
func Settled(cur, next string) bool {
	return cur != "pending" && (next == cur || !Allowed(cur, next))
}
