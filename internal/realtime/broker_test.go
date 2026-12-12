package realtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestParseTopics(t *testing.T) {
	b := &Broker{MaxTopics: 3, CollectionExists: func(_ context.Context, n string) bool { return n == "posts" || n == "users" }}
	got, err := b.ParseTopics(context.Background(), " posts, posts/0b9f3f86-5a52-4a63-9c43-2a7f3b0e9a11,posts ")
	if err != nil || strings.Join(got, "|") != "posts|posts/0b9f3f86-5a52-4a63-9c43-2a7f3b0e9a11" {
		t.Fatalf("%v %v", got, err)
	}
	for raw, want := range map[string]string{
		"":          "Minimal satu topik",
		"posts/123": "tidak valid",
		"_sessions": "tidak valid",
		"posts/a/b": "tidak valid",
		"orders":    "tidak ditemukan",
		"posts,users,users/0b9f3f86-5a52-4a63-9c43-2a7f3b0e9a11,posts/0b9f3f86-5a52-4a63-9c43-2a7f3b0e9a12": "Maksimal 3 topik",
	} {
		if _, err := b.ParseTopics(context.Background(), raw); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q got %v", raw, want, err)
		}
	}
}

// Fan-out: kandidat dari topik collection & record, rule dievaluasi sekali per kelompok auth,
// klien yang antreannya penuh diputus (tidak memblokir klien lain).
func TestDispatchGroupsAndSlowClients(t *testing.T) {
	calls := 0
	b := &Broker{Buffer: 1, Authorize: func(_ context.Context, _ *Event, groups map[string]Auth) (map[string]bool, error) {
		calls++
		if len(groups) != 3 {
			t.Fatalf("kelompok: %v", groups)
		}
		return map[string]bool{"users:u1": true, "superuser": true}, nil
	}}
	ctx := context.Background()
	rid := "0b9f3f86-5a52-4a63-9c43-2a7f3b0e9a11"
	u1a := sub(t, b, ctx, Auth{Collection: "users", Record: map[string]any{"id": "u1"}}, []string{"posts"})
	u1b := sub(t, b, ctx, Auth{Collection: "users", Record: map[string]any{"id": "u1"}}, []string{"posts/" + rid})
	anon := sub(t, b, ctx, Auth{}, []string{"posts"})
	su := sub(t, b, ctx, Auth{Superuser: true}, []string{"posts", "posts/" + rid})
	other := sub(t, b, ctx, Auth{Superuser: true}, []string{"users"})

	b.Dispatch(ctx, &Event{ID: 7, Collection: "posts", RecordID: rid, Action: "create", Data: map[string]any{"id": rid}})
	if calls != 1 {
		t.Fatalf("authorize dipanggil %d kali", calls)
	}
	for name, c := range map[string]*Client{"u1a": u1a, "u1b": u1b, "su": su} {
		select {
		case m := <-c.Messages():
			if m.ID != 7 || m.Event != "posts" || !strings.Contains(string(m.Data), `"action":"create"`) {
				t.Fatalf("%s: %+v", name, m)
			}
		default:
			t.Fatalf("%s tidak menerima event", name)
		}
	}
	if len(anon.Messages()) != 0 || len(other.Messages()) != 0 {
		t.Fatal("anon/other tidak boleh menerima")
	}
	if _, delivered, filtered := b.Stats(); delivered != 3 || filtered != 1 {
		t.Fatalf("stats: %d %d", delivered, filtered)
	}

	// Buffer 1: event kedua mengisi antrean u1a, event ketiga membuat u1a diputus.
	b.Dispatch(ctx, &Event{ID: 8, Collection: "posts", RecordID: rid, Action: "update"})
	b.Dispatch(ctx, &Event{ID: 9, Collection: "posts", RecordID: rid, Action: "update"})
	select {
	case <-u1a.Done():
		if u1a.DropReason() != "slow" {
			t.Fatalf("alasan: %q", u1a.DropReason())
		}
	default:
		t.Fatal("klien lambat harus diputus")
	}
	b.Unsubscribe(u1a)
	if len(b.Clients()) != 4 {
		t.Fatalf("clients: %d", len(b.Clients()))
	}
}

func TestSuperuserOnlyDefault(t *testing.T) {
	got, _ := SuperuserOnly(context.Background(), nil, map[string]Auth{"anon": {}, "superuser": {Superuser: true}})
	if len(got) != 1 || !got["superuser"] {
		t.Fatalf("%v", got)
	}
}

func TestDeleteEndsRecordTopic(t *testing.T) {
	b := &Broker{Authorize: func(_ context.Context, _ *Event, g map[string]Auth) (map[string]bool, error) {
		out := map[string]bool{}
		for k := range g {
			out[k] = true
		}
		return out, nil
	}}
	ctx := context.Background()
	rid := "0b9f3f86-5a52-4a63-9c43-2a7f3b0e9a11"
	only := sub(t, b, ctx, Auth{}, []string{"posts/" + rid})
	mixed := sub(t, b, ctx, Auth{}, []string{"posts/" + rid, "users"})
	whole := sub(t, b, ctx, Auth{}, []string{"posts"})

	b.Dispatch(ctx, &Event{ID: 1, Collection: "posts", RecordID: rid, Action: "delete"})
	for name, c := range map[string]*Client{"only": only, "mixed": mixed, "whole": whole} {
		if m := <-c.Messages(); m.ID != 1 {
			t.Fatalf("%s: event delete harus tetap terkirim dulu", name)
		}
	}
	select {
	case <-only.Done():
		if only.DropReason() != "record_deleted" {
			t.Fatalf("alasan: %q", only.DropReason())
		}
	default:
		t.Fatal("klien yang hanya berlangganan record itu harus diakhiri")
	}
	select {
	case <-mixed.Done():
		t.Fatal("klien dengan topik lain tidak boleh diputus")
	case <-whole.Done():
		t.Fatal("langganan collection tidak terpengaruh")
	default:
	}
	if strings.Join(mixed.Topics, ",") != "users" {
		t.Fatalf("topik mixed: %v", mixed.Topics)
	}
	// Event record itu berikutnya (mis. id dipakai ulang) tidak lagi sampai ke mixed.
	b.Dispatch(ctx, &Event{ID: 2, Collection: "posts", RecordID: rid, Action: "create"})
	if len(mixed.Messages()) != 0 || len(whole.Messages()) != 1 {
		t.Fatal("topik record harus sudah dilepas")
	}
}

func sub(t *testing.T, b *Broker, ctx context.Context, a Auth, topics []string) *Client {
	t.Helper()
	c, err := b.Subscribe(ctx, a, topics, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func subIP(b *Broker, a Auth, ip string) (*Client, error) {
	return b.Subscribe(context.Background(), a, []string{"posts"}, ip, "")
}

func wantLimit(t *testing.T, err error, perIP bool, limit int) {
	t.Helper()
	var lim *ErrAnonLimit
	if !errors.As(err, &lim) || lim.PerIP != perIP || lim.Limit != limit {
		t.Fatalf("err = %v, mau ErrAnonLimit{PerIP:%v, Limit:%d}", err, perIP, limit)
	}
}

// Koneksi anonim dibatasi per alamat dan per instance; pengguna login dan superuser tidak dihitung.
func TestAnonymousConnectionLimits(t *testing.T) {
	b := &Broker{AnonMaxPerIP: 2, AnonMax: 3}
	a1, err := subIP(b, Auth{}, "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := subIP(b, Auth{}, "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	_, err = subIP(b, Auth{}, "10.0.0.1")
	wantLimit(t, err, true, 2)
	if _, err := subIP(b, Auth{}, "10.0.0.2"); err != nil { // alamat lain: masih ada tempat
		t.Fatal(err)
	}
	_, err = subIP(b, Auth{}, "10.0.0.3") // total 3 tercapai
	wantLimit(t, err, false, 3)

	// Login dan superuser tidak dihitung dan tidak dibatasi, bahkan dari alamat yang penuh.
	for range 10 {
		if _, err := subIP(b, Auth{Collection: "users", Record: map[string]any{"id": "u1"}}, "10.0.0.1"); err != nil {
			t.Fatalf("pengguna login: %v", err)
		}
		if _, err := subIP(b, Auth{Superuser: true}, "10.0.0.1"); err != nil {
			t.Fatalf("superuser: %v", err)
		}
	}

	// Menutup satu koneksi membebaskan tempat; Unsubscribe ganda tidak membebaskan dua kali.
	b.Unsubscribe(a1)
	b.Unsubscribe(a1)
	if _, err := subIP(b, Auth{}, "10.0.0.1"); err != nil {
		t.Fatalf("setelah bebas: %v", err)
	}
	// Tempat tersisa tepat nol lagi (total 3): bila Unsubscribe ganda membebaskan dua kali, ini lolos.
	_, err = subIP(b, Auth{}, "10.0.0.1")
	wantLimit(t, err, false, 3)
}

func TestAnonymousLimitDefaultsAndUnlimited(t *testing.T) {
	b := &Broker{} // bawaan
	for range DefaultAnonMaxPerIP {
		if _, err := subIP(b, Auth{}, "10.0.0.9"); err != nil {
			t.Fatal(err)
		}
	}
	_, err := subIP(b, Auth{}, "10.0.0.9")
	wantLimit(t, err, true, DefaultAnonMaxPerIP)

	free := &Broker{AnonMax: -1, AnonMaxPerIP: -1} // negatif = tanpa batas
	for range DefaultAnonMax + 50 {
		if _, err := subIP(free, Auth{}, "10.0.0.9"); err != nil {
			t.Fatal(err)
		}
	}
	// Tanpa alamat (mis. uji), batas per alamat tidak berlaku, batas total tetap.
	noIP := &Broker{AnonMax: 2}
	for range 2 {
		if _, err := subIP(noIP, Auth{}, ""); err != nil {
			t.Fatal(err)
		}
	}
	_, err = subIP(noIP, Auth{}, "")
	wantLimit(t, err, false, 2)
}

// Batas topik per koneksi: tepat di batas masih diterima, melebihi ditolak dengan Limit/Got,
// duplikat dihitung sekali, penghitungan berhenti begitu batas terlewati (daftar panjang tidak
// diperiksa satu per satu), 0 = bawaan 25, negatif = tanpa batas, dan Subscribe memagari sendiri.
func TestTopicLimitPerConnection(t *testing.T) {
	ctx := context.Background()
	checked := 0
	exists := func(_ context.Context, n string) bool { checked++; return true }
	uuid := func(i int) string { return fmt.Sprintf("0b9f3f86-5a52-4a63-9c43-%012d", i) }
	list := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = "posts/" + uuid(i)
		}
		return strings.Join(parts, ",")
	}

	b := &Broker{MaxTopics: 3, CollectionExists: exists}
	if got, err := b.ParseTopics(ctx, list(3)); err != nil || len(got) != 3 {
		t.Fatalf("tepat di batas: %v %v", got, err)
	}
	// Duplikat tidak menambah hitungan.
	if got, err := b.ParseTopics(ctx, list(3)+","+list(3)); err != nil || len(got) != 3 {
		t.Fatalf("duplikat: %v %v", got, err)
	}
	_, err := b.ParseTopics(ctx, list(4))
	var te *TopicError
	if !errors.As(err, &te) || te.Limit != 3 || te.Got != 4 || !strings.Contains(te.Error(), "Maksimal 3 topik") {
		t.Fatalf("melebihi batas: %#v", err)
	}
	// Penghitungan berhenti di batas+1; sisa daftar tidak diperiksa.
	checked = 0
	if _, err := b.ParseTopics(ctx, list(5000)); err == nil || checked > 4 {
		t.Fatalf("daftar panjang: err=%v diperiksa=%d", err, checked)
	}
	// Topik tidak valid bukan pelanggaran batas.
	if _, err := b.ParseTopics(ctx, "_x"); !errors.As(err, &te) || te.Limit != 0 {
		t.Fatalf("topik tidak valid: %#v", err)
	}

	// Bawaan 25 dan tanpa batas.
	def := &Broker{CollectionExists: exists}
	if _, err := def.ParseTopics(ctx, list(25)); err != nil {
		t.Fatalf("bawaan 25: %v", err)
	}
	if _, err := def.ParseTopics(ctx, list(26)); err == nil {
		t.Fatal("26 harus ditolak")
	}
	unl := &Broker{MaxTopics: -1, CollectionExists: exists}
	if got, err := unl.ParseTopics(ctx, list(100)); err != nil || len(got) != 100 {
		t.Fatalf("tanpa batas: %d %v", len(got), err)
	}

	// Subscribe memagari pemanggil yang melewati ParseTopics; yang ditolak tidak terdaftar.
	c, err := b.Subscribe(ctx, Auth{Superuser: true}, strings.Split(list(4), ","), "", "")
	if !errors.As(err, &te) || te.Limit != 3 || c != nil {
		t.Fatalf("subscribe melebihi batas: %v %v", c, err)
	}
	if len(b.clients) != 0 || len(b.byTopic) != 0 {
		t.Fatalf("klien tertolak terdaftar: %d %d", len(b.clients), len(b.byTopic))
	}
	if c, err := b.Subscribe(ctx, Auth{Superuser: true}, strings.Split(list(3), ","), "", ""); err != nil || c == nil {
		t.Fatalf("subscribe di batas: %v", err)
	}
}
