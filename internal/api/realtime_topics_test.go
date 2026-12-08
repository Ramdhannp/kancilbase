package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Batas topik per koneksi (MaxTopics 3 di startRealtime): tepat di batas tersambung, melebihinya
// 400 dengan code realtime_topic_limit + limit (sebelum header SSE, tanpa mendaftarkan koneksi),
// duplikat dihitung sekali, dan topik tidak valid tidak memakai code batas. Superuser tidak
// dikecualikan: batas ini melindungi server, bukan pembatas hak.
func TestRealtimeTopicLimit(t *testing.T) {
	e := newEnv(t)
	seedRead(e)
	e.setRule("posts", "view", "@public")
	e.setRule("users", "view", "@public")
	startRealtime(e)
	rec := func(i int) string { return fmt.Sprintf("posts/00000000-0000-0000-0000-%012d", i) }

	over := "posts,users," + rec(1) + "," + rec(2)
	for name, call := range map[string]func() (int, map[string]any){
		"anonim":    func() (int, map[string]any) { return e.anon("GET", "/api/realtime?topics="+over, nil) },
		"superuser": func() (int, map[string]any) { return e.do("GET", "/api/realtime?topics="+over, nil) },
	} {
		code, body := call()
		data, _ := body["data"].(map[string]any)
		if code != 400 || data["code"] != "realtime_topic_limit" || data["limit"] != float64(3) || !strings.Contains(fmt.Sprint(body["message"]), "Maksimal 3 topik") {
			t.Fatalf("%s: %d %v", name, code, body)
		}
	}
	if n := connRows(e, 0); n != 0 {
		t.Fatalf("koneksi tertolak tercatat: %d", n)
	}

	// Tepat di batas, dengan duplikat di antaranya: tersambung dan topik terdaftar apa adanya.
	_, list := e.do("GET", listPath(`title = "Halo Go"`), nil)
	real := "posts/" + list["items"].([]any)[0].(map[string]any)["id"].(string)
	c := e.sse("posts,users,posts,"+real+",users", nil)
	defer c.resp.Body.Close()
	if n := connRows(e, 1); n != 1 {
		t.Fatalf("koneksi di batas: %d", n)
	}

	// Topik tidak valid: 400 tanpa code batas.
	code, body := e.anon("GET", "/api/realtime?topics=posts/123", nil)
	if data, _ := body["data"].(map[string]any); code != 400 || data["code"] != nil || data["limit"] != nil {
		t.Fatalf("topik tidak valid: %d %v", code, body)
	}
}

// connRows jumlah baris _realtime_connections instance uji; menunggu sampai sama dengan want
// (pencatatan koneksi tidak serentak dengan respons) atau 1 detik.
func connRows(e *testEnv, want int) int {
	var n int
	deadline := time.Now().Add(time.Second)
	for {
		_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM _realtime_connections WHERE instance = 'test-1'`).Scan(&n)
		if n == want || time.Now().After(deadline) {
			return n
		}
		time.Sleep(20 * time.Millisecond)
	}
}
