package migrate_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/migrate"
)

const goodHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// Kontrak bentuk tabel log plugin: API admin log dan halaman Log OTP & pembayaran bergantung padanya.
func TestPluginLogTablesShape(t *testing.T) {
	ctx, pool := filesDB(t)
	ts := "timestamp with time zone"
	want := map[string]map[string]colInfo{
		"_otp_logs": {
			"id": {"uuid", false, true}, "plugin": {"text", false, true}, "provider": {"text", false, false},
			"phone_masked": {"text", false, false}, "phone_hash": {"text", false, false}, "purpose": {"text", false, false},
			"status": {"text", false, true}, "attempts": {"integer", false, true}, "request_id": {"text", true, false},
			"message": {"text", true, false}, "created_at": {ts, false, true}, "expires_at": {ts, true, false}, "finished_at": {ts, true, false},
		},
		"_payment_transactions": {
			"id": {"uuid", false, true}, "plugin": {"text", false, false}, "order_id": {"text", false, false},
			"amount": {"bigint", false, false}, "currency": {"text", false, true}, "method": {"text", false, false},
			"status": {"text", false, true}, "callback_check": {"text", false, true}, "provider_ref": {"text", true, false},
			"request_id": {"text", true, false}, "message": {"text", true, false},
			"created_at": {ts, false, true}, "updated_at": {ts, false, true}, "paid_at": {ts, true, false},
		},
	}
	for table, cols := range want {
		got := columns(t, ctx, pool, table)
		for name, w := range cols {
			if g, ok := got[name]; !ok || g != w {
				t.Errorf("%s.%s: ada %+v, harus %+v (ada=%v)", table, name, g, w, ok)
			}
		}
		for name := range got {
			if _, ok := cols[name]; !ok {
				t.Errorf("%s punya kolom tak terdaftar %q: perbarui kontrak, site/id/reference/plugins-schema.md, dan UI", table, name)
			}
		}
	}
	for idx, def := range map[string]string{
		"_otp_logs_created_idx":                  "(created_at DESC)",
		"_otp_logs_phone_idx":                    "(phone_hash, created_at DESC)",
		"_otp_logs_status_idx":                   "(status, created_at DESC)",
		"_payment_transactions_created_idx":      "(created_at DESC)",
		"_payment_transactions_status_idx":       "(status, created_at DESC)",
		"_payment_transactions_plugin_idx":       "(plugin, created_at DESC)",
		"_payment_transactions_order_idx":        "(order_id)",
		"_payment_transactions_invalid_idx":      "WHERE (callback_check = 'invalid_signature'::text)",
		"_payment_transactions_provider_ref_idx": "UNIQUE INDEX",
	} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = $1`, idx).Scan(&got); err != nil {
			t.Errorf("indeks %s tidak ada: %v", idx, err)
			continue
		}
		if !strings.Contains(got, def) {
			t.Errorf("indeks %s: %s (harus memuat %s)", idx, got, def)
		}
	}
}

func TestOtpLogsDefaultsAndLifecycle(t *testing.T) {
	ctx, pool := filesDB(t)
	var id, plugin, status string
	var attempts int
	var created time.Time
	var finished *time.Time
	if err := pool.QueryRow(ctx, `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose) VALUES ('fonnte', '+62857****2681', $1, 'login')
		RETURNING id, plugin, status, attempts, created_at, finished_at`, goodHash).Scan(&id, &plugin, &status, &attempts, &created, &finished); err != nil {
		t.Fatal(err)
	}
	if plugin != "otp-whatsapp" || status != "sent" || attempts != 0 || finished != nil || time.Since(created) > time.Minute {
		t.Fatalf("default: %q %q %d %v %v", plugin, status, attempts, finished, created)
	}
	// Siklus normal: sent → verified (butuh waktu selesai dan minimal satu percobaan).
	if _, err := pool.Exec(ctx, `UPDATE _otp_logs SET status = 'verified', attempts = 1 WHERE id = $1`, id); err == nil {
		t.Error("status akhir tanpa finished_at harus ditolak")
	}
	if _, err := pool.Exec(ctx, `UPDATE _otp_logs SET status = 'verified', attempts = 0, finished_at = now() WHERE id = $1`, id); err == nil {
		t.Error("verified tanpa percobaan harus ditolak")
	}
	if _, err := pool.Exec(ctx, `UPDATE _otp_logs SET status = 'verified', attempts = 1, finished_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	// Kembali ke sent dengan finished_at terisi tidak sah.
	if _, err := pool.Exec(ctx, `UPDATE _otp_logs SET status = 'sent' WHERE id = $1`, id); err == nil {
		t.Error("sent dengan finished_at harus ditolak")
	}
	// Dibatasi dan gagal kirim wajib punya alasan.
	for _, st := range []string{"rate_limited", "send_failed"} {
		base := `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose, status, finished_at, message) VALUES ('fonnte', '+62857****2681', $1, 'login', '` + st + `', now(), `
		for _, msg := range []string{"NULL", "''"} {
			if _, err := pool.Exec(ctx, base+msg+`)`, goodHash); err == nil {
				t.Errorf("%s dengan alasan %s harus ditolak", st, msg)
			}
		}
		if _, err := pool.Exec(ctx, base+`'Dibatasi: 3 permintaan per 10 menit.')`, goodHash); err != nil {
			t.Errorf("%s dengan alasan harus sah: %v", st, err)
		}
	}
	// expired/failed tanpa pesan tetap sah.
	for _, st := range []string{"expired", "failed"} {
		if _, err := pool.Exec(ctx, `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose, status, finished_at, attempts) VALUES ('fonnte', '+62857****2681', $1, 'reset', $2, now(), 3)`, goodHash, st); err != nil {
			t.Errorf("%s: %v", st, err)
		}
	}
}

// Nomor lengkap, kode, dan hash yang bukan HMAC tidak boleh masuk log.
func TestOtpLogsNeverHoldFullPhoneNumber(t *testing.T) {
	ctx, pool := filesDB(t)
	ins := func(phone, hash string) error {
		_, err := pool.Exec(ctx, `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose) VALUES ('fonnte', $1, $2, 'login')`, phone, hash)
		return err
	}
	for _, p := range []string{"+62857****2681", "+6281***9876", "+1202****1234", "+62812****89", "+62812********1234"} {
		if err := ins(p, goodHash); err != nil {
			t.Errorf("nomor tersamarkan %q harus sah: %v", p, err)
		}
	}
	for _, p := range []string{
		"", "+628571234567", "628571234567", "08571234567", "+62857****", "****2681", "+62857**2681", "+62857****268100",
		"+62857****2681 ", "+62857*2*681", "+62857xxxx2681", "+62857123****2681", "+6****2681", "+62857****2681\n", "0857****2681",
	} {
		if err := ins(p, goodHash); err == nil {
			t.Errorf("nomor %q harus ditolak", p)
		}
	}
	for _, h := range []string{"", "abc", strings.ToUpper(goodHash), goodHash + "0", goodHash[:63], strings.Repeat("g", 64), "+628571234567"} {
		if err := ins("+62857****2681", h); err == nil {
			t.Errorf("hash %q harus ditolak", h)
		}
	}
	for _, bad := range []struct{ col, val string }{
		{"purpose", "daftar"}, {"purpose", "LOGIN"}, {"status", "pending"}, {"provider", "Fonnte"}, {"provider", ""}, {"plugin", "OTP"}, {"attempts", "-1"},
		{"message", "'" + strings.Repeat("x", 501) + "'"},
	} {
		sql := `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose, ` + bad.col + `) VALUES ('fonnte', '+62857****2681', '` + goodHash + `', 'login', ` + quoteIfNeeded(bad.val) + `)`
		if bad.col == "purpose" || bad.col == "provider" {
			sql = strings.Replace(`INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose) VALUES (PROV, '+62857****2681', '`+goodHash+`', PURP)`,
				"PROV", map[bool]string{true: quoteIfNeeded(bad.val), false: "'fonnte'"}[bad.col == "provider"], 1)
			sql = strings.Replace(sql, "PURP", map[bool]string{true: quoteIfNeeded(bad.val), false: "'login'"}[bad.col == "purpose"], 1)
		}
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Errorf("%s=%s harus ditolak", bad.col, bad.val)
		}
	}
}

func quoteIfNeeded(v string) string {
	if strings.HasPrefix(v, "'") || v == "-1" {
		return v
	}
	return "'" + v + "'"
}

// Rate limit per nomor memakai indeks (phone_hash, created_at): hitung permintaan dalam jendela waktu.
func TestOtpLogsRateLimitQuery(t *testing.T) {
	ctx, pool := filesDB(t)
	other := strings.Repeat("a", 64)
	for i, ago := range []string{"1 minute", "5 minutes", "9 minutes", "30 minutes"} {
		if _, err := pool.Exec(ctx, `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose, created_at) VALUES ('fonnte', '+62857****2681', $1, 'login', now() - $2::interval)`, goodHash, ago); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose) VALUES ('fonnte', '+62812****0001', $1, 'login')`, other); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _otp_logs WHERE phone_hash = $1 AND created_at > now() - interval '10 minutes'`, goodHash).Scan(&n); err != nil || n != 3 {
		t.Fatalf("jendela 10 menit: %d %v", n, err)
	}
}

func TestPaymentTransactionsDefaultsAndLifecycle(t *testing.T) {
	ctx, pool := filesDB(t)
	var id, status, check, currency string
	var paidAt *time.Time
	var created, updated time.Time
	if err := pool.QueryRow(ctx, `INSERT INTO _payment_transactions (plugin, order_id, amount, method) VALUES ('midtrans', 'INV-1', 120000, 'QRIS')
		RETURNING id, status, callback_check, currency, paid_at, created_at, updated_at`).Scan(&id, &status, &check, &currency, &paidAt, &created, &updated); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || check != "none" || currency != "IDR" || paidAt != nil || time.Since(created) > time.Minute || time.Since(updated) > time.Minute {
		t.Fatalf("default: %q %q %q %v", status, check, currency, paidAt)
	}
	// paid wajib verified dan punya paid_at; kebalikannya juga ditolak.
	for _, bad := range []string{
		`UPDATE _payment_transactions SET status = 'paid', paid_at = now() WHERE id = $1`,                                       // belum verified
		`UPDATE _payment_transactions SET status = 'paid', callback_check = 'invalid_signature', paid_at = now() WHERE id = $1`, // tanda tangan salah
		`UPDATE _payment_transactions SET status = 'paid', callback_check = 'verified' WHERE id = $1`,                           // tanpa paid_at
		`UPDATE _payment_transactions SET status = 'refunded', callback_check = 'verified' WHERE id = $1`,                       // tanpa paid_at
		`UPDATE _payment_transactions SET status = 'failed', paid_at = now() WHERE id = $1`,                                     // paid_at pada status tak dibayar
		`UPDATE _payment_transactions SET paid_at = now() WHERE id = $1`,                                                        // pending dengan paid_at
	} {
		if _, err := pool.Exec(ctx, bad, id); err == nil {
			t.Errorf("harus ditolak: %s", bad)
		}
	}
	for _, ok := range []string{
		`UPDATE _payment_transactions SET status = 'paid', callback_check = 'verified', paid_at = now(), provider_ref = 'abc-1' WHERE id = $1`,
		`UPDATE _payment_transactions SET status = 'refunded' WHERE id = $1`, // refund mempertahankan paid_at
	} {
		if _, err := pool.Exec(ctx, ok, id); err != nil {
			t.Errorf("harus sah: %s: %v", ok, err)
		}
	}
	// Callback palsu pada transaksi pending: ditolak, status tetap pending.
	if _, err := pool.Exec(ctx, `INSERT INTO _payment_transactions (plugin, order_id, amount, method, callback_check, message)
		VALUES ('xendit', 'INV-2', 50000, 'VA BCA', 'invalid_signature', 'Tanda tangan callback tidak cocok.')`); err != nil {
		t.Errorf("pending dengan callback ditolak harus sah: %v", err)
	}
	// expired/failed tanpa callback (mis. kedaluwarsa dari pengecekan jadwal) sah.
	for _, st := range []string{"expired", "failed"} {
		if _, err := pool.Exec(ctx, `INSERT INTO _payment_transactions (plugin, order_id, amount, method, status) VALUES ('midtrans', 'INV-3', 1000, 'GoPay', $1)`, st); err != nil {
			t.Errorf("%s: %v", st, err)
		}
	}
}

func TestPaymentTransactionsConstraints(t *testing.T) {
	ctx, pool := filesDB(t)
	ins := func(set string, args ...any) error {
		cols := "plugin, order_id, amount, method"
		vals := "'midtrans', 'INV-9', 25000, 'OVO'"
		over := map[string]string{}
		for _, kv := range strings.Split(set, ";") {
			if kv == "" {
				continue
			}
			p := strings.SplitN(kv, "=", 2)
			over[p[0]] = p[1]
		}
		for k, v := range over {
			switch k {
			case "plugin":
				vals = strings.Replace(vals, "'midtrans'", v, 1)
			case "order_id":
				vals = strings.Replace(vals, "'INV-9'", v, 1)
			case "amount":
				vals = strings.Replace(vals, "25000", v, 1)
			case "method":
				vals = strings.Replace(vals, "'OVO'", v, 1)
			default:
				cols += ", " + k
				vals += ", " + v
			}
		}
		_, err := pool.Exec(ctx, `INSERT INTO _payment_transactions (`+cols+`) VALUES (`+vals+`)`, args...)
		return err
	}
	for _, bad := range []string{
		"amount=0", "amount=-1", "amount=NULL", "order_id=''", "order_id=NULL", "order_id='" + strings.Repeat("a", 101) + "'",
		"method=''", "plugin='Midtrans'", "plugin=''", "plugin='mid trans'", "currency='idr'", "currency='RP'", "currency='IDRR'",
		"status='cancelled'", "status='PAID'", "callback_check='ok'", "provider_ref=''", "message='" + strings.Repeat("x", 501) + "'",
	} {
		if err := ins(bad); err == nil {
			t.Errorf("%s harus ditolak", bad)
		}
	}
	for _, good := range []string{"amount=1", "amount=9000000000", "order_id='" + strings.Repeat("a", 100) + "'", "currency='USD'", "plugin='xendit'", "plugin='my-pay'"} {
		if err := ins(good); err != nil {
			t.Errorf("%s harus sah: %v", good, err)
		}
	}
	// Id penyedia unik per plugin (callback ganda tidak membuat baris ganda), tetapi boleh sama di plugin lain.
	if err := ins("provider_ref='ref-1'"); err != nil {
		t.Fatal(err)
	}
	if err := ins("provider_ref='ref-1'"); err == nil {
		t.Error("provider_ref ganda pada plugin yang sama harus ditolak")
	}
	if err := ins("plugin='xendit';provider_ref='ref-1'"); err != nil {
		t.Errorf("provider_ref sama di plugin lain harus sah: %v", err)
	}
	// NULL boleh berulang (belum dibalas penyedia); satu pesanan boleh punya banyak transaksi.
	for i := 0; i < 3; i++ {
		if err := ins("order_id='INV-77'"); err != nil {
			t.Errorf("transaksi ke-%d untuk pesanan yang sama: %v", i+1, err)
		}
	}
	// Besar jumlah memakai bigint: nilai di atas int32 tersimpan utuh.
	var amt int64
	if err := pool.QueryRow(ctx, `SELECT amount FROM _payment_transactions WHERE amount = 9000000000`).Scan(&amt); err != nil || amt != 9000000000 {
		t.Errorf("bigint: %d %v", amt, err)
	}
}

// Instalasi lama tanpa tabel log naik hanya dengan menjalankan 0015; data lain utuh dan file
// bisa dijalankan ulang tanpa menghapus baris.
func TestPluginLogsMigrationUpgradesExistingInstall(t *testing.T) {
	ctx, pool := filesDB(t)
	all := migrate.System()
	var file migrate.Migration
	for _, m := range all {
		if strings.HasSuffix(m.Name, "_plugin_logs.sql") {
			file = m
		}
	}
	if file.Name == "" {
		t.Fatal("0015_plugin_logs.sql tidak ada di migrate.System()")
	}
	for _, sql := range []string{`DROP TABLE _otp_logs`, `DROP TABLE _payment_transactions`} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM _migrations WHERE file = $1`, file.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _plugins (name, version) VALUES ('midtrans', '0.5.0')`); err != nil {
		t.Fatal(err)
	}
	ran, err := migrate.Up(ctx, pool, all)
	if err != nil || len(ran) != 1 || ran[0] != file.Name {
		t.Fatalf("hanya file log yang berjalan: %v %v", ran, err)
	}
	var plugins int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM _plugins`).Scan(&plugins); err != nil || plugins != 1 {
		t.Errorf("data lain harus utuh: %d %v", plugins, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _payment_transactions (plugin, order_id, amount, method) VALUES ('midtrans', 'INV-1', 1000, 'QRIS')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO _otp_logs (provider, phone_masked, phone_hash, purpose) VALUES ('fonnte', '+62857****2681', $1, 'login')`, goodHash); err != nil {
		t.Fatal(err)
	}
	if ran, err := migrate.Up(ctx, pool, all); err != nil || len(ran) != 0 {
		t.Errorf("up kedua idempoten: %v %v", ran, err)
	}
	// Menjalankan isi file lagi (mis. dari salinan manual) tidak gagal dan tidak menghapus baris.
	if _, err := pool.Exec(ctx, file.SQL); err != nil {
		t.Fatalf("file bisa dijalankan ulang: %v", err)
	}
	for _, table := range []string{"_payment_transactions", "_otp_logs"} {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: baris tetap ada: %d %v", table, n, err)
		}
	}
}
