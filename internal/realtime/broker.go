// Package realtime menyalurkan perubahan record ke klien SSE. Sumber event adalah tabel
// _realtime_outbox (ditulis di transaksi perubahan record) dan NOTIFY kancil_events yang
// dikirim trigger-nya saat COMMIT. Satu koneksi LISTEN per instance; fan-out di memori.
package realtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Channel kanal NOTIFY yang dikirim trigger _realtime_outbox.
const Channel = "kancil_events"

// Default batas dan interval.
const (
	DefaultMaxTopics = 25
	DefaultHeartbeat = 25 * time.Second
	// DefaultBuffer event yang boleh antre per klien; klien yang lebih lambat diputus.
	DefaultBuffer = 64
	// DefaultAnonMax koneksi anonim (tanpa login) bersamaan per instance, dan DefaultAnonMaxPerIP per alamat.
	// Koneksi anonim tidak punya identitas yang bisa dicabut, jadi tanpa batas satu sumber bisa menghabiskan
	// goroutine, antrean, dan tulisan heartbeat ke _realtime_connections. Pengguna login dan superuser
	// tidak dihitung.
	DefaultAnonMax      = 1000
	DefaultAnonMaxPerIP = 20
)

// ErrAnonLimit batas koneksi anonim terlampaui (→ HTTP 429).
type ErrAnonLimit struct {
	// PerIP true bila batas per alamat yang terlampaui, false bila batas total instance.
	PerIP bool
	Limit int
}

func (e *ErrAnonLimit) Error() string {
	if e.PerIP {
		return fmt.Sprintf("Terlalu banyak koneksi realtime tanpa login dari alamat ini (maksimal %d). Login, atau tutup koneksi yang tidak dipakai.", e.Limit)
	}
	return fmt.Sprintf("Server sedang penuh untuk koneksi realtime tanpa login (maksimal %d). Coba lagi nanti atau login.", e.Limit)
}

// anonymous: koneksi tanpa login (bukan superuser dan tanpa record auth).
func (a Auth) anonymous() bool { return !a.Superuser && a.Record == nil }

// Event satu baris _realtime_outbox.
type Event struct {
	ID         int64          `json:"id"`
	Collection string         `json:"collection"`
	RecordID   string         `json:"recordId"`
	Action     string         `json:"action"`
	Data       map[string]any `json:"record"`
	At         time.Time      `json:"at"`
}

// Auth identitas klien saat tersambung.
type Auth struct {
	Superuser  bool
	Collection string         // collection auth, mis. "users" ("" = anonim)
	Record     map[string]any // record auth (nil = anonim)
}

// Key kunci kelompok konteks auth: klien dengan kunci sama selalu mendapat keputusan rule yang sama.
func (a Auth) Key() string {
	switch {
	case a.Superuser:
		return "superuser"
	case a.Record != nil:
		id, _ := a.Record["id"].(string)
		return a.Collection + ":" + id
	}
	return "anon"
}

// Authorizer memutuskan kelompok auth mana yang boleh menerima event (rule view collection).
// Dipanggil sekali per event dengan satu wakil per kelompok; mengembalikan kunci yang lolos.
// Authorizer juga boleh menyaring ev.Data (mis. field yang kini hidden) sebelum payload dibuat.
type Authorizer func(ctx context.Context, ev *Event, groups map[string]Auth) (map[string]bool, error)

// SuperuserOnly Authorizer bawaan yang aman: hanya superuser yang menerima event.
func SuperuserOnly(_ context.Context, _ *Event, groups map[string]Auth) (map[string]bool, error) {
	out := map[string]bool{}
	for k, a := range groups {
		if a.Superuser {
			out[k] = true
		}
	}
	return out, nil
}

// Message satu pesan SSE ke klien.
type Message struct {
	ID    int64 // 0 = tanpa id (mis. pesan connect)
	Event string
	Data  []byte
}

// Client satu koneksi SSE.
type Client struct {
	ID          string
	Auth        Auth
	Topics      []string
	IP          string
	UserAgent   string
	ConnectedAt time.Time

	anon       bool // dihitung ke batas koneksi anonim
	ch         chan Message
	done       chan struct{}
	closeOnce  sync.Once
	eventsSent atomic.Int64
	lastEvent  atomic.Int64 // unix nano
	dropReason atomic.Value
}

// Messages kanal pesan untuk ditulis ke respons SSE.
func (c *Client) Messages() <-chan Message { return c.ch }

// Done tertutup saat broker memutus klien (lambat, broker berhenti).
func (c *Client) Done() <-chan struct{} { return c.done }

// DropReason alasan broker memutus klien ("" bila belum diputus broker).
func (c *Client) DropReason() string {
	s, _ := c.dropReason.Load().(string)
	return s
}

func (c *Client) drop(reason string) {
	c.closeOnce.Do(func() {
		c.dropReason.Store(reason)
		close(c.done)
	})
}

// Broker registry langganan + pendengar NOTIFY + fan-out.
type Broker struct {
	Pool             *pgxpool.Pool
	Authorize        Authorizer
	Instance         string
	MaxTopics        int
	MaxReplay        int // event maksimum per sambung ulang; 0 = DefaultMaxReplay
	Heartbeat        time.Duration
	Buffer           int
	Logger           *slog.Logger
	CollectionExists func(ctx context.Context, name string) bool
	// StaleAfter: baris _realtime_connections (instance mana pun) yang heartbeat-nya lebih tua dari
	// ini dianggap milik instance mati dan dihapus. Default max(4×Heartbeat, 2 menit).
	StaleAfter time.Duration
	// AnonMax dan AnonMaxPerIP membatasi koneksi anonim bersamaan per instance dan per alamat
	// (0 = bawaan, negatif = tanpa batas). Batas per alamat memakai alamat koneksi langsung; di belakang
	// proxy yang tidak meneruskan alamat klien, semua klien tampak satu alamat, jadi naikkan batas itu.
	AnonMax      int
	AnonMaxPerIP int

	mu         sync.RWMutex
	anonTotal  int
	anonByIP   map[string]int
	clients    map[string]*Client
	byTopic    map[string]map[string]*Client // topik → id klien → klien
	lastSeen   atomic.Int64
	recentMu   sync.Mutex
	recent     map[int64]struct{}
	recentRing []int64
	readyOnce  sync.Once
	ready      chan struct{}
	listenPID  atomic.Uint32
	stats      struct{ delivered, filtered, events atomic.Int64 }
}

// TopicError topik tidak valid atau melebihi batas (→ HTTP 400). Limit > 0 berarti penyebabnya
// batas topik per koneksi (Got = jumlah yang diminta, bisa lebih kecil dari yang sebenarnya dikirim
// karena penghitungan berhenti begitu batas terlewati).
type TopicError struct {
	Message    string
	Limit, Got int
}

func (e *TopicError) Error() string { return e.Message }

func (b *Broker) logger() *slog.Logger {
	if b.Logger != nil {
		return b.Logger
	}
	return slog.Default()
}

func limitOf(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return 0 // tanpa batas
	}
	return v
}

// maxTopics batas topik per koneksi; 0 = tanpa batas (MaxTopics negatif).
func (b *Broker) maxTopics() int { return limitOf(b.MaxTopics, DefaultMaxTopics) }

// HeartbeatInterval jarak heartbeat yang dipakai.
func (b *Broker) HeartbeatInterval() time.Duration {
	if b.Heartbeat > 0 {
		return b.Heartbeat
	}
	return DefaultHeartbeat
}

func (b *Broker) instance() string {
	if b.Instance != "" {
		return b.Instance
	}
	host, _ := os.Hostname()
	return fmt.Sprintf("%s:%d", host, os.Getpid())
}

// ParseTopics memvalidasi daftar topik "collection" atau "collection/<uuid>" (dipisah koma).
func (b *Broker) ParseTopics(ctx context.Context, raw string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, t := range strings.Split(raw, ",") {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		col, id, hasID := strings.Cut(t, "/")
		if col == "" || strings.HasPrefix(col, "_") || (hasID && !isUUID(id)) || strings.Contains(id, "/") {
			return nil, &TopicError{Message: fmt.Sprintf("Topik %q tidak valid: pakai \"collection\" atau \"collection/<id>\".", t)}
		}
		if b.CollectionExists != nil && !b.CollectionExists(ctx, col) {
			return nil, &TopicError{Message: fmt.Sprintf("Collection %q tidak ditemukan.", col)}
		}
		seen[t] = true
		out = append(out, t)
		// Berhenti begitu batas terlewati: daftar sangat panjang tidak perlu diperiksa satu per satu.
		if max := b.maxTopics(); max > 0 && len(out) > max {
			return nil, topicLimit(max, len(out))
		}
	}
	if len(out) == 0 {
		return nil, &TopicError{Message: "Minimal satu topik, mis. ?topics=posts atau ?topics=posts/<id>."}
	}
	return out, nil
}

func topicLimit(max, got int) *TopicError {
	return &TopicError{Message: fmt.Sprintf("Maksimal %d topik per koneksi (minta %d atau lebih).", max, got), Limit: max, Got: got}
}

// Subscribe mendaftarkan klien baru. Panggil Unsubscribe saat koneksi ditutup.
// Koneksi anonim yang melampaui batas ditolak dengan *ErrAnonLimit.
func (b *Broker) Subscribe(ctx context.Context, auth Auth, topics []string, ip, userAgent string) (*Client, error) {
	buf := b.Buffer
	if buf <= 0 {
		buf = DefaultBuffer
	}
	// ParseTopics sudah membatasi; ini pagar kedua bila ada pemanggil yang melewatinya.
	if max := b.maxTopics(); max > 0 && len(topics) > max {
		return nil, topicLimit(max, len(topics))
	}
	c := &Client{
		ID: newClientID(), Auth: auth, Topics: topics,
		IP: ip, UserAgent: userAgent, ConnectedAt: time.Now().UTC(),
		ch: make(chan Message, buf), done: make(chan struct{}),
	}
	b.mu.Lock()
	if b.clients == nil {
		b.clients = map[string]*Client{}
		b.byTopic = map[string]map[string]*Client{}
	}
	if auth.anonymous() {
		if max := limitOf(b.AnonMax, DefaultAnonMax); max > 0 && b.anonTotal >= max {
			b.mu.Unlock()
			return nil, &ErrAnonLimit{Limit: max}
		}
		if max := limitOf(b.AnonMaxPerIP, DefaultAnonMaxPerIP); max > 0 && ip != "" && b.anonByIP[ip] >= max {
			b.mu.Unlock()
			return nil, &ErrAnonLimit{PerIP: true, Limit: max}
		}
		if b.anonByIP == nil {
			b.anonByIP = map[string]int{}
		}
		b.anonTotal++
		b.anonByIP[ip]++
		c.anon = true
	}
	b.clients[c.ID] = c
	for _, t := range topics {
		if b.byTopic[t] == nil {
			b.byTopic[t] = map[string]*Client{}
		}
		b.byTopic[t][c.ID] = c
	}
	topicsCopy := append([]string(nil), topics...)
	b.mu.Unlock()
	b.mirrorConnect(ctx, c, topicsCopy)
	return c, nil
}

// newClientID id koneksi yang unik di semua instance (baris _realtime_connections dipakai bersama).
func newClientID() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return "rt_" + hex.EncodeToString(raw[:])
}

// Unsubscribe melepas klien dari registry.
func (b *Broker) Unsubscribe(c *Client) {
	b.mu.Lock()
	if _, ok := b.clients[c.ID]; ok && c.anon {
		b.anonTotal--
		if b.anonByIP[c.IP]--; b.anonByIP[c.IP] <= 0 {
			delete(b.anonByIP, c.IP)
		}
	}
	delete(b.clients, c.ID)
	for _, t := range c.Topics {
		delete(b.byTopic[t], c.ID)
		if len(b.byTopic[t]) == 0 {
			delete(b.byTopic, t)
		}
	}
	b.mu.Unlock()
	c.drop("")
	if b.Pool != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = b.Pool.Exec(ctx, `DELETE FROM _realtime_connections WHERE id = $1`, c.ID)
	}
}

// Clients salinan daftar klien yang tersambung ke instance ini.
func (b *Broker) Clients() []*Client {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]*Client, 0, len(b.clients))
	for _, c := range b.clients {
		out = append(out, c)
	}
	return out
}

// candidates klien yang berlangganan collection event atau record-nya.
func (b *Broker) candidates(ev *Event) []*Client {
	b.mu.RLock()
	defer b.mu.RUnlock()
	seen := map[string]bool{}
	var out []*Client
	for _, t := range []string{ev.Collection, ev.Collection + "/" + ev.RecordID} {
		for id, c := range b.byTopic[t] {
			if !seen[id] {
				seen[id] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// Dispatch menyalurkan satu event ke pelanggan yang lolos rule (dievaluasi sekali per kelompok).
func (b *Broker) Dispatch(ctx context.Context, ev *Event) {
	b.stats.events.Add(1)
	cands := b.candidates(ev)
	if len(cands) == 0 {
		return
	}
	groups := map[string]Auth{}
	for _, c := range cands {
		groups[c.Auth.Key()] = c.Auth
	}
	authorize := b.Authorize
	if authorize == nil {
		authorize = SuperuserOnly
	}
	allowed, err := authorize(ctx, ev, groups)
	if err != nil {
		// Gagal mengevaluasi rule: jangan kirim apa pun (deny by default).
		b.logger().Error("realtime: evaluasi rule gagal", "collection", ev.Collection, "outbox", ev.ID, "err", err)
		allowed = nil
	}
	msg := eventMessage(ev, false)
	now := time.Now().UnixNano()
	for _, c := range cands {
		if !allowed[c.Auth.Key()] {
			b.stats.filtered.Add(1)
			continue
		}
		select {
		case c.ch <- msg:
			c.eventsSent.Add(1)
			c.lastEvent.Store(now)
			b.stats.delivered.Add(1)
		default:
			b.logger().Warn("realtime: klien terlalu lambat, koneksi diputus", "client", c.ID)
			c.drop("slow")
		}
	}
	if ev.Action == "delete" {
		b.endRecordTopic(ctx, ev.Collection+"/"+ev.RecordID)
	}
}

// eventMessage pesan SSE untuk satu event. replay=true menandai event yang dikirim ulang saat
// klien tersambung kembali (Last-Event-ID).
func eventMessage(ev *Event, replay bool) Message {
	payload, _ := json.Marshal(struct {
		Action     string         `json:"action"`
		Collection string         `json:"collection"`
		Record     map[string]any `json:"record"`
		Replay     bool           `json:"replay,omitempty"`
	}{ev.Action, ev.Collection, ev.Data, replay})
	return Message{ID: ev.ID, Event: ev.Collection, Data: payload}
}

// DefaultMaxReplay jumlah event maksimum yang dikirim ulang bila Broker.MaxReplay kosong; lebih dari
// itu klien diminta reset.
const DefaultMaxReplay = 1000

func (b *Broker) maxReplay() int {
	if b.MaxReplay > 0 {
		return b.MaxReplay
	}
	return DefaultMaxReplay
}

// SettingOutboxWatermark kunci _settings berisi id outbox tertinggi yang pernah dibersihkan (TTL).
// Housekeeping memperbaruinya di transaksi yang sama dengan penghapusan baris.
const SettingOutboxWatermark = "realtime.outbox_purged_through"

// outboxState watermark pembersihan (0 bila belum pernah ada yang dibersihkan) dan id tertinggi yang
// pernah diberikan sequence outbox (0 bila belum pernah dipakai).
func (b *Broker) outboxState(ctx context.Context) (watermark, latest int64, err error) {
	err = b.Pool.QueryRow(ctx, `SELECT
		coalesce((SELECT (value #>> '{}')::bigint FROM _settings WHERE key = $1), 0),
		coalesce(pg_sequence_last_value(pg_get_serial_sequence('_realtime_outbox', 'id')::regclass), 0)`,
		SettingOutboxWatermark).Scan(&watermark, &latest)
	return
}

// Replay event outbox setelah lastID yang cocok dengan topik klien dan lolos rule untuk konteks
// auth-nya, terurut. complete=false bila sebagian mungkin sudah hilang — lastID lebih lama dari
// watermark pembersihan (event setelahnya sudah dibersihkan karena TTL), lastID belum pernah
// diberikan server (mis. outbox dipulihkan dari cadangan), atau lebih dari maxReplay event — klien
// sebaiknya memuat ulang data.
// Panggil setelah Subscribe agar event live yang datang selama replay tidak terlewat; buang
// event live dengan id <= id replay terakhir untuk menghindari duplikat.
func (b *Broker) Replay(ctx context.Context, c *Client, lastID int64) (msgs []Message, complete bool, err error) {
	var cols, recs []string
	b.mu.RLock()
	for _, t := range c.Topics {
		if strings.Contains(t, "/") {
			recs = append(recs, t)
		} else {
			cols = append(cols, t)
		}
	}
	b.mu.RUnlock()
	rows, err := b.Pool.Query(ctx, `SELECT `+outboxCols+` FROM _realtime_outbox
		WHERE id > $1 AND (collection = ANY($2) OR collection || '/' || record_id::text = ANY($3))
		ORDER BY id LIMIT $4`, lastID, cols, recs, b.maxReplay()+1)
	if err != nil {
		return nil, false, err
	}
	var evs []*Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return nil, false, err
		}
		evs = append(evs, ev)
	}
	rows.Close()
	// Status outbox dibaca SETELAH event: pembersihan meng-COMMIT watermark bersama penghapusannya, jadi
	// penghapusan yang terjadi sebelum kueri event pasti sudah terlihat di watermark.
	watermark, latest, err := b.outboxState(ctx)
	if err != nil {
		return nil, false, err
	}
	complete = lastID >= watermark && lastID <= latest
	if max := b.maxReplay(); len(evs) > max {
		evs, complete = evs[:max], false
	}
	authorize := b.Authorize
	if authorize == nil {
		authorize = SuperuserOnly
	}
	group := map[string]Auth{c.Auth.Key(): c.Auth}
	ended := map[string]bool{}
	for _, ev := range evs {
		allowed, err := authorize(ctx, ev, group)
		if err != nil {
			return nil, false, err
		}
		if allowed[c.Auth.Key()] {
			msgs = append(msgs, eventMessage(ev, true))
		}
		if topic := ev.Collection + "/" + ev.RecordID; ev.Action == "delete" && slices.Contains(recs, topic) {
			ended[topic] = true
		}
	}
	// Record yang dihapus selagi klien terputus: lepas topiknya seperti pada delete live (klien tanpa
	// topik lain diputus "record_deleted" setelah pesan replay terkirim), supaya tidak menunggu selamanya.
	for topic := range ended {
		b.endRecordTopic(ctx, topic)
	}
	return msgs, complete, nil
}

// DeleteSince event delete terbaru untuk record itu dengan id outbox > lastID, atau nil bila tidak
// ada (atau sudah dibersihkan). Dipakai saat klien menyambung ulang ke topik record yang dihapus
// selagi ia terputus: tanpa ini ia hanya mendapat 404 dan tidak pernah tahu record-nya dihapus.
func (b *Broker) DeleteSince(ctx context.Context, collection, recordID string, lastID int64) (*Event, error) {
	ev, err := scanEvent(b.Pool.QueryRow(ctx, `SELECT `+outboxCols+` FROM _realtime_outbox
		WHERE collection = $1 AND record_id = $2::uuid AND action = 'delete' AND id > $3 ORDER BY id DESC LIMIT 1`,
		collection, recordID, lastID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return ev, err
}

// endRecordTopic melepas langganan ke record yang sudah dihapus (setelah event delete-nya
// diantrekan). Klien yang tidak punya topik lain diputus dengan alasan "record_deleted".
func (b *Broker) endRecordTopic(ctx context.Context, topic string) {
	b.mu.Lock()
	subs := b.byTopic[topic]
	delete(b.byTopic, topic)
	var changed, ended []*Client
	for _, c := range subs {
		kept := c.Topics[:0:0]
		for _, t := range c.Topics {
			if t != topic {
				kept = append(kept, t)
			}
		}
		c.Topics = kept
		if len(kept) == 0 {
			ended = append(ended, c)
		} else {
			changed = append(changed, c)
		}
	}
	b.mu.Unlock()
	for _, c := range ended {
		c.drop("record_deleted")
	}
	if b.Pool != nil {
		for _, c := range changed {
			_, _ = b.Pool.Exec(ctx, `UPDATE _realtime_connections SET topics = $2 WHERE id = $1`, c.ID, c.Topics)
		}
	}
}

func (b *Broker) readyChan() chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ready == nil {
		b.ready = make(chan struct{})
	}
	return b.ready
}

// Ready tertutup setelah LISTEN pertama aktif; event sejak saat itu pasti tersalurkan.
func (b *Broker) Ready() <-chan struct{} { return b.readyChan() }

// Run mendengarkan NOTIFY sampai ctx dibatalkan; tersambung ulang otomatis bila koneksi putus,
// lalu mengejar event yang terlewat dari outbox (id > id terakhir yang diproses).
func (b *Broker) Run(ctx context.Context) error {
	if err := b.init(ctx); err != nil {
		return err
	}
	backoff := 100 * time.Millisecond
	for ctx.Err() == nil {
		err := b.listen(ctx)
		if ctx.Err() != nil {
			break
		}
		b.logger().Warn("realtime: koneksi LISTEN terputus, mencoba lagi", "err", err, "backoff", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff < 5*time.Second {
			backoff *= 2
		}
	}
	b.mu.RLock()
	for _, c := range b.clients {
		c.drop("shutdown")
	}
	b.mu.RUnlock()
	return nil
}

// init mencatat posisi awal outbox dan membersihkan cermin koneksi milik instance ini.
func (b *Broker) init(ctx context.Context) error {
	var last int64
	if err := b.Pool.QueryRow(ctx, `SELECT coalesce(max(id), 0) FROM _realtime_outbox`).Scan(&last); err != nil {
		return fmt.Errorf("realtime: tidak bisa membaca outbox: %w", err)
	}
	b.lastSeen.Store(last)
	// Event yang sudah COMMIT sebelum broker hidup tidak dikirim (belum ada pelanggan); tandai agar
	// catch-up pertama tidak mengirimnya. Baris yang belum COMMIT tetap akan tersalurkan.
	rows, err := b.Pool.Query(ctx, `SELECT id FROM _realtime_outbox WHERE id > $1`, last-CatchUpSlack)
	if err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				b.markDispatched(id)
			}
		}
		rows.Close()
	}
	_, _ = b.Pool.Exec(ctx, `DELETE FROM _realtime_connections WHERE instance = $1`, b.instance())
	return nil
}

func (b *Broker) listen(ctx context.Context) error {
	conn, err := b.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	// Koneksi LISTEN tidak dikembalikan ke pool dalam keadaan LISTEN.
	defer func() {
		_, _ = conn.Exec(context.Background(), `UNLISTEN *`)
		conn.Release()
	}()
	if _, err := conn.Exec(ctx, `LISTEN `+Channel); err != nil {
		return err
	}
	b.listenPID.Store(conn.Conn().PgConn().PID())
	defer b.listenPID.Store(0)
	b.readyOnce.Do(func() { close(b.readyChan()) })
	// Kejar event yang mungkin terlewat selama koneksi putus (atau sebelum LISTEN aktif).
	b.catchUp(ctx)
	heartbeat := time.NewTicker(b.HeartbeatInterval())
	defer heartbeat.Stop()
	for {
		wait, cancel := context.WithTimeout(ctx, b.HeartbeatInterval())
		n, err := conn.Conn().WaitForNotification(wait)
		cancel()
		select {
		case <-heartbeat.C:
			b.mirrorHeartbeat(ctx)
		default:
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, context.DeadlineExceeded) {
				continue // tidak ada event selama interval heartbeat
			}
			return err
		}
		id, perr := strconv.ParseInt(n.Payload, 10, 64)
		if perr != nil {
			continue
		}
		b.dispatchID(ctx, id)
	}
}

// CatchUpSlack seberapa jauh di bawah id tertinggi yang sudah diproses catch-up melihat ke
// belakang. Id outbox berasal dari sequence: transaksi yang mengambil id lebih kecil bisa COMMIT
// belakangan, jadi "id > terakhir" saja bisa melewatkannya.
const CatchUpSlack = 1000

// recentCap jumlah id yang diingat untuk mencegah event terkirim dua kali.
const recentCap = 50000

func (b *Broker) markDispatched(id int64) bool {
	b.recentMu.Lock()
	defer b.recentMu.Unlock()
	if b.recent == nil {
		b.recent = make(map[int64]struct{}, recentCap)
	}
	if _, ok := b.recent[id]; ok {
		return false
	}
	b.recent[id] = struct{}{}
	b.recentRing = append(b.recentRing, id)
	if len(b.recentRing) > recentCap {
		delete(b.recent, b.recentRing[0])
		b.recentRing = b.recentRing[1:]
	}
	for {
		cur := b.lastSeen.Load()
		if id <= cur || b.lastSeen.CompareAndSwap(cur, id) {
			break
		}
	}
	return true
}

const outboxCols = `id, collection, record_id::text, action, data, created_at`

func scanEvent(row interface{ Scan(...any) error }) (*Event, error) {
	ev := &Event{}
	var raw []byte
	if err := row.Scan(&ev.ID, &ev.Collection, &ev.RecordID, &ev.Action, &raw, &ev.At); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(raw, &ev.Data)
	return ev, nil
}

// dispatchID mengambil satu event (sekali untuk semua pelanggan) lalu menyalurkannya. NOTIFY
// hanya terkirim setelah COMMIT, jadi barisnya pasti terlihat.
func (b *Broker) dispatchID(ctx context.Context, id int64) {
	if !b.markDispatched(id) {
		return
	}
	ev, err := scanEvent(b.Pool.QueryRow(ctx, `SELECT `+outboxCols+` FROM _realtime_outbox WHERE id = $1`, id))
	if err != nil {
		// Sudah dibersihkan/collection dihapus, atau broker sedang berhenti: abaikan.
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			b.logger().Error("realtime: gagal membaca outbox", "id", id, "err", err)
		}
		return
	}
	b.Dispatch(ctx, ev)
}

// catchUp menyalurkan baris outbox yang belum pernah dikirim, mulai sedikit di bawah id tertinggi
// yang sudah diproses (lihat CatchUpSlack), terurut id.
func (b *Broker) catchUp(ctx context.Context) {
	from := b.lastSeen.Load() - CatchUpSlack
	for {
		rows, err := b.Pool.Query(ctx, `SELECT `+outboxCols+` FROM _realtime_outbox WHERE id > $1 ORDER BY id LIMIT 1000`, from)
		if err != nil {
			b.logger().Error("realtime: gagal membaca outbox", "err", err)
			return
		}
		var evs []*Event
		for rows.Next() {
			ev, err := scanEvent(rows)
			if err != nil {
				b.logger().Error("realtime: baris outbox rusak", "err", err)
				continue
			}
			evs = append(evs, ev)
		}
		rows.Close()
		for _, ev := range evs {
			if b.markDispatched(ev.ID) {
				b.Dispatch(ctx, ev)
			}
			from = ev.ID
		}
		if len(evs) < 1000 {
			return
		}
	}
}

func (b *Broker) mirrorConnect(ctx context.Context, c *Client, topics []string) {
	if b.Pool == nil {
		return
	}
	var authID any
	if c.Auth.Record != nil && !c.Auth.Superuser {
		if id, ok := c.Auth.Record["id"].(string); ok && isUUID(id) {
			authID = id
		}
	}
	col := c.Auth.Collection
	if authID == nil {
		col = ""
	}
	if _, err := b.Pool.Exec(ctx, `INSERT INTO _realtime_connections
		(id, instance, auth_collection, auth_id, superuser, topics, ip, user_agent, connected_at)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9)
		ON CONFLICT (id) DO UPDATE SET last_heartbeat_at = now(), topics = EXCLUDED.topics`,
		c.ID, b.instance(), col, authID, c.Auth.Superuser, topics, c.IP, c.UserAgent, c.ConnectedAt); err != nil {
		b.logger().Warn("realtime: gagal mencatat koneksi", "err", err)
	}
}

// ListenPID pid backend Postgres koneksi LISTEN yang sedang aktif (0 = tidak tersambung).
func (b *Broker) ListenPID() uint32 { return b.listenPID.Load() }

func (b *Broker) staleAfter() time.Duration {
	if b.StaleAfter > 0 {
		return b.StaleAfter
	}
	return max(4*b.HeartbeatInterval(), 2*time.Minute)
}

// mirrorHeartbeat memperbarui last_heartbeat_at, jumlah event terkirim, dan event terakhir, lalu
// menghapus baris basi milik instance yang sudah mati. Baris milik klien yang masih hidup tetapi
// sempat terhapus (mis. heartbeat instance ini tertunda) dicatat ulang.
func (b *Broker) mirrorHeartbeat(ctx context.Context) {
	for _, c := range b.Clients() {
		var last *time.Time
		if n := c.lastEvent.Load(); n > 0 {
			t := time.Unix(0, n).UTC()
			last = &t
		}
		tag, err := b.Pool.Exec(ctx, `UPDATE _realtime_connections SET last_heartbeat_at = now(), events_sent = $2, last_event_at = $3 WHERE id = $1`,
			c.ID, c.eventsSent.Load(), last)
		if err == nil && tag.RowsAffected() == 0 {
			select {
			case <-c.done: // sudah Unsubscribe: jangan dicatat ulang
				continue
			default:
			}
			b.mu.RLock()
			topics := append([]string(nil), c.Topics...)
			b.mu.RUnlock()
			b.mirrorConnect(ctx, c, topics)
		}
	}
	_, _ = b.Pool.Exec(ctx, `DELETE FROM _realtime_connections WHERE last_heartbeat_at < now() - make_interval(secs => $1)`,
		b.staleAfter().Seconds())
}

// Stats ringkasan untuk admin/uji beban.
func (b *Broker) Stats() (events, delivered, filtered int64) {
	return b.stats.events.Load(), b.stats.delivered.Load(), b.stats.filtered.Load()
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}
