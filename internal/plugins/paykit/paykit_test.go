package paykit_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/plugins/paykit"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestSettledAndAllowedMatrix(t *testing.T) {
	statuses := []string{"pending", "paid", "failed", "expired", "refunded"}
	for _, cur := range statuses {
		for _, next := range statuses {
			want := cur != "pending" && (next == cur || !(cur == "paid" && next == "refunded"))
			if got := paykit.Settled(cur, next); got != want {
				t.Errorf("Settled(%s,%s) = %v, want %v", cur, next, got, want)
			}
		}
	}
	if !paykit.Allowed("paid", "refunded") || paykit.Allowed("paid", "failed") || paykit.Allowed("refunded", "paid") || paykit.Allowed("failed", "paid") || paykit.Allowed("expired", "paid") {
		t.Fatal("Allowed")
	}
}

func TestParseCheckoutBoundaries(t *testing.T) {
	ok := func(body string, max int64) {
		t.Helper()
		if c, err := paykit.ParseCheckout([]byte(body), max); err != nil || c == nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	bad := func(body string, max int64, field string) {
		t.Helper()
		_, err := paykit.ParseCheckout([]byte(body), max)
		var pe *plugins.Error
		if !errors.As(err, &pe) || pe.Status != http.StatusBadRequest || pe.Data["field"] != field {
			t.Fatalf("%s: %v", body, err)
		}
	}
	ok(`{"order_id":"A","amount":1}`, 1000)
	ok(`{"order_id":"A","amount":1000}`, 1000)
	bad(`{"order_id":"A","amount":1001}`, 1000, "amount")
	bad(`{"order_id":"A","amount":0}`, 1000, "amount")
	ok(`{"order_id":"`+strings.Repeat("é", 100)+`","amount":1}`, 1000) // 100 karakter, bukan 100 byte
	bad(`{"order_id":"`+strings.Repeat("é", 101)+`","amount":1}`, 1000, "order_id")
	bad(`{"order_id":"A ","amount":1}`, 1000, "order_id")
	bad(`{"order_id":"A","amount":1,"x":1}`, 1000, "body")
	bad(`{"order_id":"A","amount":1,"customer":{"name":"`+strings.Repeat("n", 101)+`"}}`, 1000, "customer.name")
	ok(`{"order_id":"A","amount":1,"customer":{"name":"`+strings.Repeat("n", 100)+`","phone":"`+strings.Repeat("1", 19)+`"}}`, 1000)
	bad(`{"order_id":"A","amount":1,"customer":{"phone":"`+strings.Repeat("1", 20)+`"}}`, 1000, "customer.phone")
	bad(`{"order_id":"A","amount":1,"customer":{"email":"`+strings.Repeat("a", 250)+`@b.id"}}`, 1000, "customer.email")
}

func TestIsUUIDAndHasControl(t *testing.T) {
	for s, want := range map[string]bool{
		"11111111-1111-4111-8111-111111111111":  true,
		"11111111-1111-4111-8111-11111111111":   false,
		"11111111-1111-4111-8111-1111111111111": false,
		"AAAAAAAA-1111-4111-8111-111111111111":  false, // huruf besar: bukan id buatan kita
		"11111111-1111-4111-8111-11111111111g":  false,
		"":                                      false,
	} {
		if paykit.IsUUID(s) != want {
			t.Errorf("IsUUID(%q) != %v", s, want)
		}
	}
	for s, want := range map[string]bool{"a b": false, "a\tb": true, "a\x7fb": true, "é": false, "a\x1fb": true, "": false} {
		if paykit.HasControl(s) != want {
			t.Errorf("HasControl(%q) != %v", s, want)
		}
	}
}

// FlagInvalid tidak boleh menjadikan id yang bukan UUID sebagai galat database (id berasal dari
// body yang belum terpercaya).
func TestFlagInvalidIgnoresNonUUID(t *testing.T) {
	pool, _ := testutil.NewDB(t)
	ctx := context.Background()
	if _, err := migrate.Up(ctx, pool, migrate.System()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bukan-uuid", "", "'; DROP TABLE _payment_transactions;--"} {
		if err := paykit.FlagInvalid(ctx, pool, "midtrans", id); err != nil {
			t.Errorf("%q: %v", id, err)
		}
	}
}
