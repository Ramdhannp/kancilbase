package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
)

// newRealtimeJWTEnv: server berbasis token (bukan callback uji) dengan broker, collection posts yang bisa
// dilihat siapa pun yang login, satu superuser, dan satu pengguna.
func newRealtimeJWTEnv(t *testing.T) (e *testEnv, suToken, userToken, userID string) {
	t.Helper()
	return newRealtimeJWTEnvHeartbeat(t, 150*time.Millisecond)
}

// newRealtimeJWTEnvHeartbeat seperti newRealtimeJWTEnv dengan heartbeat broker tertentu.
func newRealtimeJWTEnvHeartbeat(t *testing.T, heartbeat time.Duration) (e *testEnv, suToken, userToken, userID string) {
	t.Helper()
	e = newJWTEnv(t)
	seedSuperuser(e, "admin@contoh.id", "kancil12345")
	su := login(e, "admin@contoh.id", "kancil12345")
	suToken = su["token"].(string)
	h := bearer(suToken)
	if code, out := e.send("POST", "/api/admin/collections", map[string]any{"name": "posts"}, h); code != 201 {
		t.Fatalf("buat collection: %d %v", code, out)
	}
	if code, out := e.send("POST", "/api/admin/collections/posts/fields", map[string]any{"name": "title", "type": "text"}, h); code != 201 {
		t.Fatalf("buat field: %d %v", code, out)
	}
	e.setRule("posts", "view", `@request.auth.id != ""`)
	hash, _ := auth.HashPassword("rahasia123")
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO users (email, password_hash) VALUES ('rani@contoh.id', $1) RETURNING id::text`, hash).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	code, _, out := e.postRaw("/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"})
	if code != 200 {
		t.Fatalf("login pengguna: %d %v", code, out)
	}
	userToken = out["token"].(string)
	startRealtimeHeartbeat(e, "test-1", heartbeat)
	return e, suToken, userToken, userID
}

func (e *testEnv) addPost(suToken, title string) {
	e.t.Helper()
	if code, out := e.send("POST", "/api/collections/posts/records", map[string]any{"title": title}, bearer(suToken)); code != 200 {
		e.t.Fatalf("buat post: %d %v", code, out)
	}
}

// nextDisconnect membaca sampai event disconnect dan memastikan stream lalu ditutup server.
func (c *sseConn) wantDisconnect(reason string) {
	c.t.Helper()
	deadline := time.After(4 * time.Second)
	for {
		select {
		case ev, ok := <-c.events:
			if !ok {
				c.t.Fatalf("stream tertutup tanpa event disconnect %q", reason)
			}
			if ev.Event != "disconnect" {
				continue
			}
			if ev.Data["reason"] != reason {
				c.t.Fatalf("alasan disconnect: %v, mau %q", ev.Data["reason"], reason)
			}
			select {
			case _, ok := <-c.events:
				if ok {
					c.t.Fatal("ada event setelah disconnect")
				}
			case <-time.After(2 * time.Second):
				c.t.Fatal("stream tidak ditutup setelah disconnect")
			}
			return
		case <-deadline:
			c.t.Fatalf("tidak ada disconnect %q", reason)
		}
	}
}

// Stream berakhir tepat saat access token pemanggilnya habis; klien membuka ulang dengan token baru.
func TestRealtimeEndsWhenAccessTokenExpires(t *testing.T) {
	// Heartbeat panjang: hanya pewaktu kedaluwarsa yang bisa mengakhiri stream tepat waktu.
	e, suToken, _, _ := newRealtimeJWTEnvHeartbeat(t, time.Minute)
	secret, _ := auth.LoadOrCreateSecret(context.Background(), e.pool)
	claims, _ := auth.ParseToken(secret, suToken, time.Now())
	claims.ExpiresAt = time.Now().Add(2 * time.Second).Unix()
	short, _ := auth.SignToken(secret, *claims)

	c := e.sse("posts", bearer(short))
	e.addPost(suToken, "sebelum habis")
	if ev := c.next(); ev.Event != "posts" || ev.Data["action"] != "create" {
		t.Fatalf("event sebelum habis: %+v", ev)
	}
	start := time.Now()
	c.wantDisconnect("token_expired")
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("berakhir terlalu lambat: %v", d)
	}
	// Token lama tidak bisa dipakai membuka ulang; token baru bisa.
	if code, _ := e.send("GET", "/api/realtime?topics=posts", nil, bearer(short)); code != 401 {
		t.Fatalf("token habis: %d", code)
	}
	c2 := e.sse("posts", bearer(suToken))
	e.addPost(suToken, "sesudah")
	if ev := c2.next(); ev.Data["action"] != "create" {
		t.Fatalf("token baru: %+v", ev)
	}
}

// Logout, pencabutan sesi, atau penghapusan akun memutus stream tanpa menunggu token habis; stream
// sesi lain tidak terganggu.
func TestRealtimeEndsWhenSessionRevoked(t *testing.T) {
	e, suToken, userToken, userID := newRealtimeJWTEnv(t)

	su := e.sse("posts", bearer(suToken))
	user := e.sse("posts", bearer(userToken))
	// Beberapa heartbeat berlalu (150 ms di uji): sesi yang sah tidak pernah diputus.
	time.Sleep(600 * time.Millisecond)
	e.addPost(suToken, "satu")
	for name, c := range map[string]*sseConn{"superuser": su, "pengguna": user} {
		if ev := c.next(); ev.Event != "posts" || ev.Data["action"] != "create" {
			t.Fatalf("%s: %+v", name, ev)
		}
	}

	// Logout pengguna: hanya streamnya yang berakhir.
	if code, out := e.send("POST", "/api/collections/users/auth-logout", nil, bearer(userToken)); code != 204 {
		t.Fatalf("logout: %d %v", code, out)
	}
	user.wantDisconnect("session_revoked")
	e.addPost(suToken, "dua")
	if ev := su.next(); ev.Data["action"] != "create" {
		t.Fatalf("superuser setelah logout pengguna: %+v", ev)
	}

	// Penghapusan akun menghapus sesinya: stream pengguna itu berakhir.
	code, _, out := e.postRaw("/api/collections/users/auth-with-password", map[string]any{"identity": "rani@contoh.id", "password": "rahasia123"})
	if code != 200 {
		t.Fatalf("login ulang: %d %v", code, out)
	}
	again := e.sse("posts", bearer(out["token"].(string)))
	if code, out := e.send("DELETE", "/api/collections/users/records/"+userID, nil, bearer(suToken)); code != 204 && code != 200 {
		t.Fatalf("hapus akun: %d %v", code, out)
	}
	again.wantDisconnect("session_revoked")

	// Sesi superuser lain yang dicabut.
	second := login(e, "admin@contoh.id", "kancil12345")["token"].(string)
	su2 := e.sse("posts", bearer(second))
	if code := e.logout(second, nil); code != 204 {
		t.Fatalf("logout superuser: %d", code)
	}
	su2.wantDisconnect("session_revoked")
	// Sesi pertama superuser masih hidup.
	e.addPost(suToken, "tiga")
	if ev := su.next(); ev.Data["action"] != "create" {
		t.Fatalf("superuser pertama: %+v", ev)
	}
}
