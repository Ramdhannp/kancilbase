package api_test

import (
	"strings"
	"testing"
	"time"
)

// Rule view yang membaca field hidden tidak bisa dinilai dari snapshot (field hidden tidak pernah ada
// di outbox). Sebelumnya hasilnya menyimpang dari REST: `secret != "x"` mengirim event record yang REST
// sembunyikan. Kini selain superuser tidak menerima apa pun: langganan ditolak 403 dengan alasan jelas.
func TestRealtimeViewRuleOnHiddenFieldIsSuperuserOnly(t *testing.T) {
	e := newEnv(t)
	alice, _ := seedRead(e)
	startRealtime(e)

	for _, rule := range []string{`secret != "x"`, `secret = "y"`, `status = "published" && secret != "x"`, `secret ~ "y" || status = "published"`} {
		e.setRule("posts", "view", rule)
		e.setRule("posts", "list", rule)

		code, out := e.anon("GET", "/api/realtime?topics=posts", nil)
		d := errData(out)
		if code != 403 || d["code"] != "realtime_hidden_rule" || !strings.Contains(out["message"].(string), "secret") {
			t.Fatalf("rule %q anonim: %d %v", rule, code, out)
		}
		if code, _ := e.as(alice, "GET", "/api/realtime?topics=posts", nil); code != 403 {
			t.Fatalf("rule %q pengguna: %d", rule, code)
		}

		// Superuser tetap menerima semuanya.
		su := e.sse("posts", map[string]string{superuserHeader: "1"})
		for _, sec := range []string{"x", "y"} {
			e.do("POST", "/api/collections/posts/records", map[string]any{"title": "S-" + sec, "status": "published", "owner": alice, "secret": sec})
		}
		got := map[string]bool{}
		for range 2 {
			ev := su.next()
			got[ev.Data["record"].(map[string]any)["title"].(string)] = true
			if _, ok := ev.Data["record"].(map[string]any)["secret"]; ok {
				t.Fatalf("field hidden bocor ke superuser: %v", ev.Data)
			}
		}
		if !got["S-x"] || !got["S-y"] {
			t.Fatalf("rule %q superuser: %v", rule, got)
		}
		su.resp.Body.Close()
	}

	// Rule yang tidak menyentuh field hidden tetap bekerja untuk anonim.
	e.setRule("posts", "view", `status = "published"`)
	anon := e.sse("posts", nil)
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "Publik", "status": "published", "owner": alice, "secret": "z"})
	if ev := anon.next(); ev.Data["record"].(map[string]any)["title"] != "Publik" {
		t.Fatalf("rule biasa: %+v", ev)
	}
	anon.resp.Body.Close()

	// Stream yang sudah terbuka sebelum rule diganti ke rule field hidden berhenti menerima event.
	live := e.sse("posts", nil)
	e.setRule("posts", "view", `secret != "x"`)
	e.do("POST", "/api/collections/posts/records", map[string]any{"title": "Setelah ganti rule", "status": "published", "owner": alice, "secret": "x"})
	select {
	case ev := <-live.events:
		t.Fatalf("event tak terduga setelah rule diganti: %+v", ev)
	case <-time.After(400 * time.Millisecond):
	}
}
