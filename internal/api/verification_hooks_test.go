package api_test

import (
	"context"
	"strings"
	"testing"
)

// confirm-verification melewati jalur update record yang sama: hook before/after berjalan dalam
// konteks sistem dan subscriber realtime menerima event update tanpa field tersembunyi.
func TestConfirmVerificationRunsHooksAndRealtime(t *testing.T) {
	e, fm, su := mailEnv(t, true)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `CREATE TABLE hook_log (msg text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	withHooks(e, map[string]string{"users.js": `
onRecordBeforeUpdate((e) => {
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "before:" + e.record.get("verified") + ":system=" + e.system + ":auth=" + (e.auth === null));
  e.next();
}, "users");
onRecordAfterUpdate((e) => {
  $app.db().exec("INSERT INTO hook_log (msg) VALUES ($1)", "after:" + e.record.get("verified") + ":system=" + e.system + ":auth=" + (e.auth === null) + ":hash=" + (e.record.get("password_hash") === undefined || e.record.get("password_hash") === null));
}, "users");
`})
	startRealtime(e)
	if code, out := e.send("PATCH", "/api/admin/collections/users/rules", map[string]any{"rules": map[string]any{"create": "@public"}}, bearer(su)); code != 200 {
		t.Fatalf("buka pendaftaran: %d %v", code, out)
	}
	if code, out := e.anon("POST", usersRecords, signupBody("rani@contoh.id", "rahasia123")); code != 200 && code != 201 {
		t.Fatalf("daftar: %d %v", code, out)
	}
	e.api.WaitMail()
	tok := tokenIn(t, fm.messages()[0])

	conn := e.sse("users", bearer(su))
	logRows := func() []string {
		rows, err := e.pool.Query(ctx, `SELECT msg FROM hook_log`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var m string
			_ = rows.Scan(&m)
			out = append(out, m)
		}
		return out
	}
	if n := len(logRows()); n != 0 {
		t.Fatalf("hook update jalan sebelum konfirmasi: %v", logRows())
	}

	// Token tidak berlaku: hook tidak boleh berjalan dan tidak ada event.
	if code, _ := e.mailPost("users", "confirm-verification", map[string]any{"token": "salah"}); code != 400 {
		t.Fatalf("token salah: %d", code)
	}
	if n := len(logRows()); n != 0 {
		t.Fatalf("hook jalan untuk token tidak valid: %v", logRows())
	}

	if code, out := e.mailPost("users", "confirm-verification", map[string]any{"token": tok}); code != 200 || out["verified"] != true || out["email"] != "rani@contoh.id" {
		t.Fatalf("konfirmasi: %d %v", code, out)
	}
	got := strings.Join(logRows(), "|")
	for _, want := range []string{"before:true:system=true:auth=true", "after:true:system=true:auth=true:hash=true"} {
		if !strings.Contains(got, want) {
			t.Errorf("hook_log %q tidak memuat %q", got, want)
		}
	}

	ev := conn.next()
	rec, _ := ev.Data["record"].(map[string]any)
	if ev.Data["action"] != "update" || rec["verified"] != true || rec["email"] != "rani@contoh.id" {
		t.Fatalf("event update: %+v", ev)
	}
	for _, hidden := range []string{"password_hash", "password"} {
		if _, ok := rec[hidden]; ok {
			t.Errorf("field tersembunyi %s bocor ke subscriber: %v", hidden, rec)
		}
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM _realtime_outbox WHERE collection = 'users' AND action = 'update'`).Scan(&n)
	if n != 1 {
		t.Errorf("outbox update: %d", n)
	}

	// Hook before yang menolak (4xx) membatalkan verifikasi dan token tetap bisa dipakai lagi.
	if code, out := e.anon("POST", usersRecords, signupBody("budi@contoh.id", "rahasia123")); code != 200 && code != 201 {
		t.Fatalf("daftar budi: %d %v", code, out)
	}
	e.api.WaitMail()
	msgs := fm.messages()
	tok2 := tokenIn(t, msgs[len(msgs)-1])
	withHooks(e, map[string]string{"block.js": `onRecordBeforeUpdate((e) => { throw new BadRequestError("verifikasi diblokir", {}); }, "users");`})
	if code, _ := e.mailPost("users", "confirm-verification", map[string]any{"token": tok2}); code != 400 {
		t.Fatalf("hook menolak: %d", code)
	}
	var verified bool
	_ = e.pool.QueryRow(ctx, `SELECT verified FROM users WHERE email = 'budi@contoh.id'`).Scan(&verified)
	var used bool
	_ = e.pool.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM _auth_tokens WHERE type = 'verification' ORDER BY expires_at DESC LIMIT 1`).Scan(&used)
	if verified || used {
		t.Errorf("hook menolak tetapi verified=%v tokenTerpakai=%v (harus rollback)", verified, used)
	}
}
