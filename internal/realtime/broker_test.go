package realtime

import (
	"context"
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
	u1a := b.Subscribe(ctx, Auth{Collection: "users", Record: map[string]any{"id": "u1"}}, []string{"posts"}, "", "")
	u1b := b.Subscribe(ctx, Auth{Collection: "users", Record: map[string]any{"id": "u1"}}, []string{"posts/" + rid}, "", "")
	anon := b.Subscribe(ctx, Auth{}, []string{"posts"}, "", "")
	su := b.Subscribe(ctx, Auth{Superuser: true}, []string{"posts", "posts/" + rid}, "", "")
	other := b.Subscribe(ctx, Auth{Superuser: true}, []string{"users"}, "", "")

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
	only := b.Subscribe(ctx, Auth{}, []string{"posts/" + rid}, "", "")
	mixed := b.Subscribe(ctx, Auth{}, []string{"posts/" + rid, "users"}, "", "")
	whole := b.Subscribe(ctx, Auth{}, []string{"posts"}, "", "")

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
