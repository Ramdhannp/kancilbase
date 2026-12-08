package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// trySSE membuka stream dan mengembalikan status, header, dan (bila 200) koneksinya.
func (e *testEnv) trySSE(topics string, headers map[string]string) (int, http.Header, map[string]any, *sseConn) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/realtime?topics="+topics, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	if resp.StatusCode == 200 {
		resp.Body.Close()
		return 200, resp.Header, nil, nil
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, resp.Header, out, nil
}

// Koneksi anonim dibatasi per alamat dan per instance; pengguna login dan superuser tidak terdampak;
// penolakan tidak memakan tempat dan menutup koneksi membebaskannya.
func TestRealtimeAnonymousConnectionLimit(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e)
	e.setRule("posts", "view", "@public")
	b := startRealtime(e)
	b.AnonMaxPerIP, b.AnonMax = 2, -1

	a1 := e.sse("posts", nil)
	_ = e.sse("posts", nil)
	// Penolakan berulang tidak memakan tempat.
	for range 3 {
		code, hdr, out, _ := e.trySSE("posts", nil)
		d := errData(out)
		if code != 429 || hdr.Get("Retry-After") != "30" || d["code"] != "realtime_anon_limit" || d["perIp"] != true || d["limit"] != float64(2) {
			t.Fatalf("anonim ke-3: %d %v %v", code, hdr, out)
		}
	}
	// Login dan superuser dari alamat yang sama tetap diterima.
	_ = e.sse("posts", map[string]string{userHeader: alice})
	_ = e.sse("posts", map[string]string{superuserHeader: "1"})

	// Permintaan yang gagal sebelum berlangganan (topik salah, rule menolak) tidak memakan tempat.
	for range 3 {
		if code, _, _, _ := e.trySSE("tidakada", nil); code != 400 {
			t.Fatalf("topik salah: %d", code)
		}
	}

	// Menutup satu koneksi membebaskan tepat satu tempat.
	a1.resp.Body.Close()
	var freed bool
	for i := 0; i < 100 && !freed; i++ {
		code, _, _, _ := e.trySSE("posts", nil)
		freed = code == 200
		if !freed {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !freed {
		t.Fatal("tempat tidak dibebaskan setelah koneksi ditutup")
	}
	// Tempat yang dibebaskan sudah dipakai koneksi barusan (200 tadi ditutup segera oleh trySSE; tunggu bebas lagi).
	b.AnonMaxPerIP = 1
	if code, _, out, _ := e.trySSE("posts", nil); code != 429 || errData(out)["limit"] != float64(1) {
		t.Fatalf("batas diturunkan: %d %v", code, out)
	}

	// Batas total per instance.
	b.AnonMaxPerIP, b.AnonMax = -1, 1
	if code, _, out, _ := e.trySSE("posts", nil); code != 429 || errData(out)["perIp"] != false || errData(out)["limit"] != float64(1) {
		t.Fatalf("batas total: %d %v", code, out)
	}
	if code, _, _, _ := e.trySSE("posts", map[string]string{userHeader: alice}); code != 200 {
		t.Fatalf("pengguna login saat anonim penuh: %d", code)
	}
}
