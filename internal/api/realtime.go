package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/clientip"
	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/realtime"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/rules"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// GET /api/realtime?topics=posts,posts/<id> — stream SSE. Event pertama "connect" berisi id klien;
// setiap perubahan record dikirim dengan id = id outbox dan nama event = nama collection, hanya
// ke klien yang lolos rule view collection itu. Komentar ": ping" dikirim tiap heartbeat.
func (s *Server) realtimeStream(w http.ResponseWriter, r *http.Request) {
	if s.Realtime == nil {
		writeError(w, http.StatusNotFound, "Realtime tidak aktif di server ini.", nil)
		return
	}
	// EventSource di browser tidak bisa mengirim header: token boleh lewat ?token=.
	if tok := r.URL.Query().Get("token"); tok != "" && r.Header.Get("Authorization") == "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	r, err := s.withAuth(r)
	if err != nil {
		s.handleError(w, r, err)
		return
	}
	topics, err := s.Realtime.ParseTopics(r.Context(), r.URL.Query().Get("topics"))
	if err != nil {
		writeTopicError(w, err)
		return
	}
	auth := realtime.Auth{Superuser: s.superuser(r)}
	if rec := s.authRecord(r); rec != nil {
		auth.Record = rec
		auth.Collection, _ = rec["collectionName"].(string)
		if auth.Collection == "" {
			auth.Collection = "users"
		}
	}
	// Last-Event-ID dari EventSource (header otomatis saat sambung ulang) atau ?lastEventId=.
	raw := firstNonEmpty(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("lastEventId"))
	lastID, _ := strconv.ParseInt(raw, 10, 64)
	if !s.precheckTopics(w, r, topics, s.deletedWhileAway(r, auth, lastID)) {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{}) // stream panjang: lepas batas waktu tulis server

	// Stream terikat ke sesi pemanggilnya: berakhir saat access token habis atau sesi dicabut.
	bound := s.bindStream(r)
	client, err := s.Realtime.Subscribe(r.Context(), auth, topics, clientIP(r), r.UserAgent())
	if err != nil {
		var topicErr *realtime.TopicError
		if errors.As(err, &topicErr) {
			writeTopicError(w, err)
			return
		}
		var lim *realtime.ErrAnonLimit
		if errors.As(err, &lim) {
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusTooManyRequests, lim.Error(), map[string]any{"code": "realtime_anon_limit", "perIp": lim.PerIP, "limit": lim.Limit})
			return
		}
		s.handleError(w, r, err)
		return
	}
	defer s.Realtime.Unsubscribe(client)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // matikan buffering proxy (nginx)
	w.WriteHeader(http.StatusOK)

	hello, _ := json.Marshal(map[string]any{"clientId": client.ID, "topics": topics, "heartbeatMs": s.Realtime.HeartbeatInterval().Milliseconds()})
	// retry: jeda sambung ulang otomatis EventSource bila koneksi putus.
	if _, err := fmt.Fprintf(w, "retry: %d\n", retryHint().Milliseconds()); err != nil {
		return
	}
	if writeSSE(w, realtime.Message{Event: "connect", Data: hello}) != nil || rc.Flush() != nil {
		return
	}
	// Sambung ulang: kirim event yang terlewat sejak Last-Event-ID (header otomatis dari
	// EventSource, atau ?lastEventId=), lalu lanjut live tanpa duplikat.
	replayed := map[int64]bool{} // id yang sudah terkirim lewat replay
	if lastID > 0 {
		msgs, complete, err := s.Realtime.Replay(r.Context(), client, lastID)
		if err != nil {
			s.logger().Error("realtime: replay gagal", "err", err)
			complete = false
		}
		for _, m := range msgs {
			if writeSSE(w, m) != nil {
				return
			}
			replayed[m.ID] = true
		}
		if !complete {
			// Sebagian event mungkin sudah dibersihkan: klien perlu memuat ulang datanya.
			reset, _ := json.Marshal(map[string]any{"reason": "replay_incomplete", "lastEventId": lastID})
			if writeSSE(w, realtime.Message{Event: "reset", Data: reset}) != nil {
				return
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
	// Dedupe dengan himpunan id, bukan "id <= terakhir": id outbox tidak selalu berurutan sesuai
	// COMMIT, jadi event live ber-id lebih kecil yang baru COMMIT tetap harus terkirim.
	send := func(m realtime.Message) error {
		if replayed[m.ID] {
			delete(replayed, m.ID)
			return nil
		}
		return writeSSE(w, m)
	}
	ticker := time.NewTicker(s.Realtime.HeartbeatInterval())
	defer ticker.Stop()
	var expiry <-chan time.Time // nil (tidak pernah menyala) untuk stream anonim
	if bound != nil {
		timer := time.NewTimer(time.Until(bound.expires))
		defer timer.Stop()
		expiry = timer.C
	}
	end := func(reason string) {
		data, _ := json.Marshal(map[string]string{"reason": reason})
		_ = writeSSE(w, realtime.Message{Event: "disconnect", Data: data})
		_ = rc.Flush()
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-expiry:
			end("token_expired")
			return
		case <-client.Done():
			// Kirim dulu event yang sudah antre (mis. event delete sebelum langganan berakhir).
			for drained := false; !drained; {
				select {
				case m := <-client.Messages():
					if send(m) != nil {
						return
					}
				default:
					drained = true
				}
			}
			reason, _ := json.Marshal(map[string]string{"reason": client.DropReason()})
			_ = writeSSE(w, realtime.Message{Event: "disconnect", Data: reason})
			_ = rc.Flush()
			return
		case msg := <-client.Messages():
			if send(msg) != nil {
				return
			}
			// Kirim yang sudah antre sekaligus sebelum flush.
			for drained := false; !drained; {
				select {
				case m := <-client.Messages():
					if send(m) != nil {
						return
					}
				default:
					drained = true
				}
			}
			if rc.Flush() != nil {
				return
			}
		case <-ticker.C:
			if bound != nil {
				if reason := s.streamEnded(r.Context(), bound, time.Now()); reason != "" {
					end(reason)
					return
				}
			}
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

// streamBinding mengikat stream SSE ke access token dan sesi pemanggil. Tanpanya, koneksi yang sudah
// terbuka tetap menerima event dengan identitas saat sambung walau pengguna logout, sesinya dicabut,
// akunnya dihapus, atau token-nya habis.
type streamBinding struct {
	sessionID string
	expires   time.Time
}

// bindStream nil untuk stream anonim, atau bila identitas tidak berasal dari access token (mode callback).
func (s *Server) bindStream(r *http.Request) *streamBinding {
	if !s.jwtMode() || r.Header.Get("Authorization") == "" {
		return nil
	}
	claims, err := s.bearerClaims(r)
	if err != nil {
		return nil
	}
	return &streamBinding{sessionID: claims.SessionID, expires: time.Unix(claims.ExpiresAt, 0)}
}

// streamEnded alasan stream harus diakhiri ("" = masih berlaku): "token_expired" bila access token
// habis, "session_revoked" bila sesinya dicabut, kedaluwarsa, atau hilang (akun dihapus). Galat
// database sesaat tidak memutus stream.
func (s *Server) streamEnded(ctx context.Context, b *streamBinding, now time.Time) string {
	if !now.Before(b.expires) {
		return "token_expired"
	}
	_, err := auth.GetSession(ctx, s.Pool, b.sessionID, now)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, auth.ErrSessionNotFound), errors.Is(err, auth.ErrSessionRevoked), errors.Is(err, auth.ErrSessionExpired):
		return "session_revoked"
	}
	if ctx.Err() == nil {
		s.logger().Warn("realtime: gagal memeriksa sesi stream", "err", err)
	}
	return ""
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// reconnectDelay jeda sambung ulang yang disarankan ke EventSource (nilai tengah).
const reconnectDelay = 3 * time.Second

// retryHint jeda sambung ulang untuk satu koneksi: reconnectDelay ±50% acak. Setelah server
// restart ribuan klien putus bersamaan; jeda yang sama membuat mereka kembali bersamaan juga
// (dan bisa menabrak batas koneksi anonim). Sebaran acak meratakan lonjakan itu.
func retryHint() time.Duration {
	return reconnectDelay/2 + time.Duration(rand.Int64N(int64(reconnectDelay)))
}

// precheckTopics menolak langganan yang pasti tidak pernah menerima event: rule view collection
// menolak tanpa syarat data (rule kosong → 403) atau butuh login (→ 401). Rule bersyarat
// (mis. owner = @request.auth.id) tetap boleh; penyaringan per event dilakukan broker.
// Topik per record ("posts/<id>") juga mensyaratkan record itu ada dan terlihat oleh pemanggil
// saat berlangganan; bila tidak → 404, sama dengan GET record (keberadaan tidak bocor).
//
// deletedAway (boleh nil) memberi tahu bahwa record topik sudah dihapus selagi klien terputus dan
// klien ini boleh melihat event delete-nya: topik itu tetap diterima supaya replay mengantar event
// delete (dan stream ditutup "record_deleted") alih-alih 404 yang membuat klien tidak pernah tahu.
func (s *Server) precheckTopics(w http.ResponseWriter, r *http.Request, topics []string, deletedAway func(collection, id string) bool) bool {
	checked := map[string]bool{}
	for _, t := range topics {
		name, id, isRecord := strings.Cut(t, "/")
		if isRecord && !s.recordVisible(w, r, name, id, deletedAway) {
			return false
		}
		if checked[name] {
			continue
		}
		checked[name] = true
		c, err := s.Collections.Lookup(r.Context(), name)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Collection %q tidak ditemukan.", name), nil)
			return false
		}
		if hidden := s.rules().HiddenFields(c, c.Rules.View); len(hidden) > 0 && !s.superuser(r) {
			writeError(w, http.StatusForbidden, fmt.Sprintf(
				"Rule view collection %q membaca field hidden (%s), jadi realtime hanya untuk superuser. Ubah rule agar tidak memakainya, atau ambil data lewat REST.",
				name, strings.Join(hidden, ", ")), map[string]any{"code": "realtime_hidden_rule", "fields": hidden})
			return false
		}
		var args filter.Args
		switch s.rule(r, c, c.Rules.View, nil, &args).Verdict {
		case rules.NeedsLogin:
			writeError(w, http.StatusUnauthorized, fmt.Sprintf("Topik %q butuh login.", t), nil)
			return false
		case rules.Deny:
			writeError(w, http.StatusForbidden, fmt.Sprintf("Tidak punya akses ke topik %q.", t), nil)
			return false
		}
	}
	return true
}

// recordVisible memeriksa record topik lewat jalur yang sama dengan GET record (rule view).
func (s *Server) recordVisible(w http.ResponseWriter, r *http.Request, collection, id string, deletedAway func(collection, id string) bool) bool {
	c, err := s.Collections.Lookup(r.Context(), collection)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Collection %q tidak ditemukan.", collection), nil)
		return false
	}
	where, err := s.readCond(r, c, c.Rules.View, "")
	if err == nil {
		_, err = s.Records.Get(r.Context(), c, id, where, records.ViewQuery{Fields: []string{"id"}}, s.expander(r))
	}
	if err != nil {
		if errors.Is(err, errUnauthorized) {
			s.handleError(w, r, err)
			return false
		}
		if deletedAway != nil && deletedAway(collection, id) {
			return true
		}
		writeError(w, http.StatusNotFound, fmt.Sprintf("Record untuk topik %s/%s tidak ditemukan.", collection, id), nil)
		return false
	}
	return true
}

// deletedWhileAway nil bila klien tidak menyambung ulang (tanpa Last-Event-ID). Selain itu: true bila
// record dihapus setelah event terakhir yang diterima klien DAN event delete-nya (snapshot) lolos rule
// view untuk klien ini, sehingga keberadaan record yang tidak boleh dilihat klien tetap tidak bocor.
func (s *Server) deletedWhileAway(r *http.Request, a realtime.Auth, lastID int64) func(collection, id string) bool {
	if lastID <= 0 {
		return nil
	}
	return func(collection, id string) bool {
		ev, err := s.Realtime.DeleteSince(r.Context(), collection, id, lastID)
		if err != nil || ev == nil {
			if err != nil {
				s.logger().Error("realtime: cek delete gagal", "err", err)
			}
			return false
		}
		allowed, err := s.RealtimeAuthorizer(r.Context(), ev, map[string]realtime.Auth{a.Key(): a})
		return err == nil && allowed[a.Key()]
	}
}

func writeSSE(w http.ResponseWriter, m realtime.Message) error {
	var b strings.Builder
	if m.ID > 0 {
		fmt.Fprintf(&b, "id: %d\n", m.ID)
	}
	if m.Event != "" {
		fmt.Fprintf(&b, "event: %s\n", m.Event)
	}
	// JSON satu baris, tapi tetap amankan bila ada baris baru.
	for _, line := range strings.Split(string(m.Data), "\n") {
		fmt.Fprintf(&b, "data: %s\n", line)
	}
	b.WriteString("\n")
	_, err := w.Write([]byte(b.String()))
	return err
}

// clientIP alamat klien menurut clientip (proxy tepercaya diperhitungkan, lihat Server.TrustedProxies).
func clientIP(r *http.Request) string { return clientip.From(r).IP }

// RealtimeAuthorizer menyaring field lalu mengevaluasi rule view collection terhadap snapshot
// event, sekali per kelompok konteks auth:
//
//  1. Snapshot disaring ulang dengan skema SAAT INI: field yang baru ditandai hidden setelah event
//     ditulis (atau field yang sudah dihapus) tidak ikut terkirim.
//  2. Rule sederhana (field langsung vs @request.auth.*/literal) dinilai di memori lewat
//     rules.Engine.Eval — hasilnya dijaga identik dengan compiler SQL oleh differential test.
//  3. Rule di luar cakupan memori (menelusuri relasi, json, field hidden) dinilai lewat query:
//     snapshot dijadikan baris tabel dengan jsonb_populate_record, sehingga tetap memakai compiler
//     SQL yang sama dengan REST — juga untuk event delete, saat barisnya sudah tidak ada. Field
//     hidden tidak ada di snapshot → NULL, sehingga rule yang bergantung padanya cenderung menolak.
func (s *Server) RealtimeAuthorizer(ctx context.Context, ev *realtime.Event, groups map[string]realtime.Auth) (map[string]bool, error) {
	out := map[string]bool{}
	c, err := s.Collections.Lookup(ctx, ev.Collection)
	if err != nil {
		return out, nil // collection sudah dihapus: tidak ada yang menerima
	}
	ev.Data = records.Snapshot(c, ev.Data)
	// Rule view yang membaca field hidden tidak bisa dinilai dari snapshot (field hidden tidak pernah
	// ditulis ke outbox): hasilnya akan menyimpang dari REST, bahkan membuka event yang REST sembunyikan
	// (mis. secret != "x"). Tolak untuk selain superuser.
	hiddenRule := len(s.rules().HiddenFields(c, c.Rules.View)) > 0
	var snapshot []byte
	for key, a := range groups {
		if a.Superuser {
			out[key] = true
			continue
		}
		if hiddenRule {
			continue
		}
		req := rules.Request{Auth: a.Record, Ctx: filter.Context{Auth: a.Record, Now: time.Now()}}
		if ok, inMemory := s.rules().Eval(c, c.Rules.View, req, ev.Data); inMemory {
			out[key] = ok
			continue
		}
		if snapshot == nil {
			if snapshot, err = json.Marshal(ev.Data); err != nil {
				return nil, err
			}
		}
		args := filter.Args{Values: []any{snapshot}}
		res := s.rules().Compile(c, c.Rules.View, records.Alias, s.resolver(ctx), req, &args)
		switch res.Verdict {
		case rules.Allow:
			out[key] = true
			continue
		case rules.Deny, rules.NeedsLogin:
			continue
		}
		var ok bool
		err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM jsonb_populate_record(NULL::`+schema.Ident(c.Name)+`, $1::jsonb) AS `+
			records.Alias+` WHERE `+res.SQL+`)`, args.Values...).Scan(&ok)
		if err != nil {
			return nil, err
		}
		out[key] = ok
	}
	return out, nil
}

// writeTopicError menjawab 400 untuk topik tidak valid atau melebihi batas per koneksi. Pelanggaran
// batas membawa code "realtime_topic_limit" dan "limit" supaya klien bisa memecah langganannya.
func writeTopicError(w http.ResponseWriter, err error) {
	data := map[string]any{"topics": err.Error()}
	var te *realtime.TopicError
	if errors.As(err, &te) && te.Limit > 0 {
		data["code"], data["limit"] = "realtime_topic_limit", te.Limit
	}
	writeError(w, http.StatusBadRequest, err.Error(), data)
}
