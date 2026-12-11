package paykit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// Nilai pengaturan amount_source.
const (
	SourceCollection = "collection"
	SourceClient     = "client"
)

// Status yang ditulis ke field status pesanan, sama dengan status _payment_transactions.
var orderStatuses = map[string]bool{"paid": true, "failed": true, "expired": true, "refunded": true}

var identFormat = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func identCheck(what string) func(string) error {
	return func(v string) error {
		if !identFormat.MatchString(v) {
			return fmt.Errorf("%s harus huruf kecil, angka, atau _ dan diawali huruf (maksimal 63)", what)
		}
		return nil
	}
}

// SettingSpecs pengaturan non-rahasia sumber nominal, dipakai bersama oleh plugin pembayaran.
func SettingSpecs() []plugins.SettingSpec {
	return []plugins.SettingSpec{
		{Key: "amount_source", Label: "Sumber nominal", Type: plugins.TypeEnum, Options: []string{SourceCollection, SourceClient},
			Hint: "collection = server membaca nominal dari record pesanan (aman). client = nominal dari permintaan klien, hanya diizinkan saat KANCIL_ENV=dev. Kosong = checkout ditolak (503)."},
		{Key: "order_collection", Label: "Collection pesanan", Type: plugins.TypeString, Validate: identCheck("collection"),
			Hint: "Dipakai bila sumber nominal = collection. order_id di checkout adalah id record di collection ini, dan harus bisa dilihat pemanggil (rule view)."},
		{Key: "order_amount_field", Label: "Field nominal", Type: plugins.TypeString, Validate: identCheck("field"),
			Hint: "Field number di collection pesanan berisi nominal rupiah (bilangan bulat)."},
		{Key: "order_status_field", Label: "Field status (opsional)", Type: plugins.TypeString, Validate: identCheck("field"),
			Hint: "Bila diisi, diperbarui setelah callback terverifikasi dengan paid, failed, expired, atau refunded (lewat jalur update record sehingga hook dan realtime berjalan). Pesanan yang sudah paid tidak bisa dibayar lagi."},
	}
}

// Orders setelan sumber nominal yang sedang berlaku.
type Orders struct {
	Source, Collection, AmountField, StatusField string
}

// LoadOrders membaca pengaturan sumber nominal plugin (env dulu, lalu _plugins.config).
func LoadOrders(ctx context.Context, db records.DB, plugin string) (Orders, error) {
	var o Orders
	for _, f := range []struct {
		key string
		dst *string
	}{{"amount_source", &o.Source}, {"order_collection", &o.Collection}, {"order_amount_field", &o.AmountField}, {"order_status_field", &o.StatusField}} {
		v, _, err := plugins.Setting(ctx, db, plugin, f.key)
		if err != nil {
			return o, err
		}
		*f.dst = v
	}
	return o, nil
}

// NotConfigured 503 payment_not_configured dengan alasan yang jelas bagi operator. Pesan memuat
// nama pengaturan saja, tidak pernah nilai.
func NotConfigured(reason string) error {
	return &plugins.Error{Status: http.StatusServiceUnavailable, Expose: true,
		Message: "Pembayaran belum dikonfigurasi: " + reason,
		Data:    map[string]any{"code": "payment_not_configured"}}
}

func (o Orders) fromCollection() bool { return o.Source == SourceCollection }

// Amount menentukan nominal yang ditagih. amount_source=collection: nominal dibaca server dari
// record pesanan yang boleh dilihat pemanggil; nominal dari klien diabaikan. amount_source=client:
// nominal klien, hanya saat req.Env == "dev". Selain itu 503 payment_not_configured.
func (o Orders) Amount(ctx context.Context, req *plugins.Request, in *Checkout, maxAmount int64, log *slog.Logger) (int64, error) {
	switch o.Source {
	case SourceClient:
		if req.Env != "dev" {
			return 0, NotConfigured("amount_source=client hanya diizinkan saat KANCIL_ENV=dev; pakai amount_source=collection di production.")
		}
		if in.Amount == nil {
			return 0, BadRequest("amount wajib berupa bilangan bulat rupiah lebih dari 0 dan tidak melebihi batas penyedia.", "amount")
		}
		log.Warn("pembayaran: nominal dipercaya dari klien (amount_source=client, hanya untuk dev)")
		return *in.Amount, nil
	case SourceCollection:
	case "":
		return 0, NotConfigured("isi pengaturan amount_source (collection, atau client khusus dev).")
	default:
		return 0, NotConfigured("amount_source harus collection atau client.")
	}
	if o.Collection == "" || o.AmountField == "" {
		return 0, NotConfigured("amount_source=collection butuh order_collection dan order_amount_field.")
	}
	if req.Records == nil {
		return 0, NotConfigured("akses record tidak tersedia di server ini.")
	}
	fields := []string{o.AmountField}
	if o.StatusField != "" && o.StatusField != o.AmountField {
		fields = append(fields, o.StatusField)
	}
	rec, err := req.Records.View(ctx, o.Collection, in.OrderID, fields)
	switch {
	case errors.Is(err, plugins.ErrRecordNotFound):
		return 0, &plugins.Error{Status: http.StatusNotFound, Message: "Pesanan tidak ditemukan.", Data: map[string]any{"code": "order_not_found"}}
	case errors.Is(err, plugins.ErrBadCollection):
		return 0, NotConfigured("order_collection atau field-nya tidak ada.")
	case err != nil:
		return 0, err
	}
	if o.StatusField != "" {
		if s, _ := rec[o.StatusField].(string); s == "paid" {
			return 0, &plugins.Error{Status: http.StatusConflict, Message: "Pesanan ini sudah dibayar.", Data: map[string]any{"code": "order_already_paid"}}
		}
	}
	n, ok := rupiahOf(rec[o.AmountField])
	if !ok || n <= 0 || n > maxAmount {
		log.Error("pembayaran: nominal pada record pesanan tidak valid", "collection", o.Collection, "field", o.AmountField)
		return 0, &plugins.Error{Status: http.StatusUnprocessableEntity, Message: "Nominal pesanan tidak valid.", Data: map[string]any{"code": "order_amount_invalid"}}
	}
	return n, nil
}

// Sync menulis status transaksi ke field status pesanan (bila dikonfigurasi) lewat jalur update
// record. pending tidak mengubah apa pun. Pesanan yang sudah dihapus atau konfigurasi/nilai yang
// ditolak hanya dicatat di log: callback penyedia tidak boleh gagal terus karena itu. Galat lain
// dikembalikan agar transaksi callback dibatalkan dan penyedia mencoba lagi.
func (o Orders) Sync(ctx context.Context, rec plugins.RecordAccess, log *slog.Logger, orderID, txStatus string) error {
	if !o.fromCollection() || o.StatusField == "" || o.Collection == "" || rec == nil || !orderStatuses[txStatus] {
		return nil
	}
	err := rec.SetFields(ctx, o.Collection, orderID, map[string]any{o.StatusField: txStatus})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, plugins.ErrRecordNotFound):
		log.Warn("pembayaran: pesanan tidak ditemukan saat memperbarui status", "collection", o.Collection)
		return nil
	case errors.Is(err, plugins.ErrBadCollection), errors.Is(err, plugins.ErrInvalidValue):
		log.Error("pembayaran: status pesanan tidak bisa ditulis; periksa order_status_field", "collection", o.Collection, "field", o.StatusField, "err", err)
		return nil
	}
	return err
}

func rupiahOf(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case int:
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x != math.Trunc(x) || x > 1e15 || x < -1e15 {
			return 0, false
		}
		return int64(x), true
	case json.Number:
		n, err := strconv.ParseInt(string(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}
