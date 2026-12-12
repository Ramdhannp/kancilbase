// Package api berisi HTTP handler KancilBase (net/http + pola route Go 1.22).
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ramdhannp/kancilbase/internal/auth"
	"github.com/Ramdhannp/kancilbase/internal/clientip"
	"github.com/Ramdhannp/kancilbase/internal/collections"
	"github.com/Ramdhannp/kancilbase/internal/config"
	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/hooks"
	"github.com/Ramdhannp/kancilbase/internal/housekeeping"
	"github.com/Ramdhannp/kancilbase/internal/mailer"
	"github.com/Ramdhannp/kancilbase/internal/migrate"
	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/realtime"
	"github.com/Ramdhannp/kancilbase/internal/records"
	"github.com/Ramdhannp/kancilbase/internal/rules"
	"github.com/Ramdhannp/kancilbase/internal/schema"
	"github.com/Ramdhannp/kancilbase/internal/webui"
)

// Server menyusun semua route.
type Server struct {
	Pool        *pgxpool.Pool
	Collections *collections.Service
	Records     *records.Service
	Logger      *slog.Logger
	// IsSuperuser dan AuthRecord menggantikan pembacaan identitas bawaan (untuk test/embedding).
	// Bila KEDUANYA nil (mode normal), identitas dibaca dari access token
	// "Authorization: Bearer <jwt>" hasil auth-with-password: token _superusers = superuser,
	// token collection auth = pengguna; sesinya diperiksa di _sessions setiap request.
	//
	// IsSuperuser memeriksa apakah request membawa sesi superuser yang sah.
	IsSuperuser func(*http.Request) bool
	// AuthRecord mengembalikan record pengguna yang login (nil, nil = anonim); nilainya menjadi
	// @request.auth.* saat rule dievaluasi. Error berarti token ada tetapi tidak valid atau
	// kedaluwarsa: request dibalas 401.
	AuthRecord func(*http.Request) (map[string]any, error)
	// Actor mengembalikan identitas superuser untuk audit perubahan (nil = "superuser").
	Actor func(*http.Request) collections.Actor
	// Rules mengompilasi access rule (nil = engine bawaan).
	Rules     *rules.Engine
	rulesOnce sync.Once
	// MigrationsDir adalah folder file migrasi (default "migrations"). Diabaikan bila
	// Config diisi.
	MigrationsDir string
	// Config adalah konfigurasi hasil config.Load (mode lingkungan, folder migrasi).
	Config    *config.Config
	startupMu sync.RWMutex
	startup   *collections.StartupReport
	// PublicURL dipakai sebagai base URL di contoh API (kosong = dari host request).
	PublicURL string
	// TrustedProxies daftar proxy yang boleh menentukan alamat dan skema klien lewat X-Forwarded-For/-Proto
	// (nil = tidak ada: alamat koneksi langsung). Dipakai semua pembatas laju, log, realtime, dan pembangun URL.
	TrustedProxies *clientip.Resolver
	// CORS kebijakan lintas-origin dari KANCIL_CORS_ORIGINS (nil = nonaktif, tanpa header CORS). Tidak berlaku
	// untuk /api/admin/* dan /_/.
	CORS *CORS
	// RequestLog mencatat request penting (tulis ke collections/berkas/admin, login, OAuth, 5xx) ke _logs lewat
	// antrean asinkron (nil = tidak mencatat). Jalankan RequestLog.Run di goroutine.
	RequestLog *RequestLogger
	// Housekeeping (opsional) menampung hasil putaran housekeeping untuk /api/metrics; berbagi
	// penunjuk yang sama dengan housekeeping.Housekeeper.Stats (nil = metrik bernilai 0).
	Housekeeping *housekeeping.Stats
	// Hooks memegang registry JS hooks dari folder kb_hooks/ (nil = hooks tidak aktif).
	Hooks *hooks.Store
	// Plugins memegang endpoint milik plugin di /api/plugins/<plugin>/… (nil = tidak ada plugin).
	Plugins *plugins.Registry
	// HookTimeout batas waktu handler endpoint kustom (0 = hooks.DefaultTimeout).
	HookTimeout time.Duration
	// Realtime broker SSE (nil = /api/realtime tidak aktif). Buat dengan NewRealtimeBroker.
	Realtime *realtime.Broker
	// JWTSecret penandatangan access token (≥ 32 byte). Kosong = secret bersama di _settings,
	// dibuat otomatis sekali dan dipakai semua instance.
	JWTSecret []byte
	secretMu  sync.Mutex
	secret    []byte
	// LoginLimiter pembatas login gagal (nil = bawaan: 5 kali per 60 detik per IP + email).
	LoginLimiter *auth.LoginLimiter
	// IPLimiter pembatas login gagal per IP untuk semua email (nil = bawaan: 20 kali per
	// 5 menit), menahan percobaan massal dengan banyak email dari satu alamat.
	IPLimiter   *auth.LoginLimiter
	limiterOnce sync.Once
	// Files layanan berkas (nil = POST /api/files dibalas 503).
	Files *files.Service
	// UploadLimiter pembatas laju upload per pengguna (nil = bawaan 30 per menit, per instance).
	UploadLimiter     *auth.LoginLimiter
	uploadLimiterOnce sync.Once
	// Mailer pengirim email (nil = SMTP dengan SMTPCredentials). Setelan SMTP dibaca dari _settings.
	Mailer mailer.Sender
	// SMTPCredentials dari environment (KANCIL_SMTP_USERNAME/PASSWORD); tidak pernah dikirim ke klien.
	SMTPCredentials mailer.Credentials
	// MailLimiter dan MailIPLimiter pembatas permintaan email per alamat dan per IP (nil = bawaan:
	// 3 dan 10 per 15 menit, per instance).
	MailLimiter, MailIPLimiter *auth.LoginLimiter
	mailLimiterOnce            sync.Once
	mailWG                     sync.WaitGroup
	// TestMailLimiter pembatas tombol "kirim email tes" (nil = 1 per 10 detik per IP).
	TestMailLimiter *auth.LoginLimiter
	testLimiterOnce sync.Once
	// Version versi build yang ditampilkan di overview admin (kosong = "dev").
	Version string
	// StartedAt waktu server mulai (nol = saat pertama dibutuhkan).
	StartedAt   time.Time
	startedOnce sync.Once
	// SetupToken (KANCIL_SETUP_TOKEN): bila diisi, POST /api/admin/setup wajib membawanya di header
	// X-Kancil-Setup-Token (atau field setupToken di body). Kosong = setup terbuka selama belum
	// ada superuser. Tidak pernah dikirim ke klien; GET /api/admin/setup hanya melaporkan apakah wajib.
	SetupToken string
	// MetricsToken mengaktifkan GET /api/metrics (format Prometheus) dan melindunginya dengan
	// "Authorization: Bearer <token>". Kosong = metrik mati dan endpoint tidak ada (404).
	MetricsToken   string
	metricsOnce    sync.Once
	mtr            *serverMetrics
	metricsLimOnce sync.Once
	metricsLim     *auth.LoginLimiter
	// HTTPClient untuk memanggil provider OAuth2 (nil = klien bawaan, timeout 10 detik).
	HTTPClient *http.Client
}

// NewRealtimeBroker broker SSE yang memakai rule view collection (lewat compiler SQL) untuk
// memutuskan siapa menerima event. Jalankan Run(ctx) di goroutine lalu isi Server.Realtime.
func (s *Server) NewRealtimeBroker() *realtime.Broker {
	return &realtime.Broker{
		Pool: s.Pool, Authorize: s.RealtimeAuthorizer, Logger: s.logger(),
		CollectionExists: func(ctx context.Context, name string) bool {
			_, err := s.Collections.Lookup(ctx, name)
			return err == nil
		},
	}
}

func (s *Server) superuser(r *http.Request) bool {
	if s.jwtMode() {
		return s.identity(r).superuser != nil
	}
	return s.IsSuperuser != nil && s.IsSuperuser(r)
}

type authKey struct{}

// withAuth membaca identitas pemanggil sekali per request dan menyimpannya di context.
func (s *Server) withAuth(r *http.Request) (*http.Request, error) {
	var rec map[string]any
	switch {
	case s.jwtMode():
		id := s.identity(r)
		if id.err != nil {
			return r, errUnauthorized
		}
		rec = id.record
	case s.AuthRecord != nil:
		var err error
		if rec, err = s.AuthRecord(r); err != nil {
			return r, errUnauthorized
		}
	default:
		return r, nil
	}
	return r.WithContext(context.WithValue(r.Context(), authKey{}, rec)), nil
}

func (s *Server) authRecord(r *http.Request) map[string]any {
	rec, _ := r.Context().Value(authKey{}).(map[string]any)
	return rec
}

// anonymous: tidak login sebagai pengguna maupun superuser.
func (s *Server) anonymous(r *http.Request) bool {
	return s.authRecord(r) == nil && !s.superuser(r)
}

// Handler mengembalikan http.Handler untuk seluruh API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/health/ready", s.ready)
	if s.metricsOn() {
		mux.HandleFunc("GET "+MetricsPath, s.metricsHandler)
	}
	mux.HandleFunc("GET /api/realtime", s.realtimeStream)

	admin := http.NewServeMux()
	admin.HandleFunc("GET /api/admin/collections", s.listCollections)
	admin.HandleFunc("GET /api/admin/registry", s.registry)
	admin.HandleFunc("POST /api/admin/collections", s.createCollection)
	admin.HandleFunc("GET /api/admin/collections/{id}", s.getCollection)
	admin.HandleFunc("PATCH /api/admin/collections/{id}", s.updateCollection)
	admin.HandleFunc("DELETE /api/admin/collections/{id}", s.deleteCollection)
	admin.HandleFunc("GET /api/admin/collections/{id}/api-preview", s.apiPreview)
	admin.HandleFunc("POST /api/admin/collections/{id}/rules/validate", s.validateRules)
	admin.HandleFunc("PATCH /api/admin/collections/{id}/rules", s.updateRules)
	admin.HandleFunc("GET /api/admin/collections/{id}/rules/history", s.ruleHistory)
	admin.HandleFunc("GET /api/admin/rules/history", s.ruleAudit)
	admin.HandleFunc("POST /api/admin/collections/{id}/rules/simulate", s.simulateAccess)
	admin.HandleFunc("GET /api/admin/migrations", s.listMigrations)
	admin.HandleFunc("GET /api/admin/migrations/preview", s.previewMigrations)
	admin.HandleFunc("POST /api/admin/migrations/run", s.runMigrations)
	admin.HandleFunc("GET /api/admin/settings/schema", s.getSchemaSettings)
	admin.HandleFunc("GET /api/admin/settings/oauth2", s.getOAuthSettings)
	admin.HandleFunc("PATCH /api/admin/settings/oauth2", s.updateOAuthSettings)
	admin.HandleFunc("GET /api/admin/settings/storage", s.getStorageSettings)
	admin.HandleFunc("PATCH /api/admin/settings/storage", s.updateStorageSettings)
	admin.HandleFunc("GET /api/admin/logs", s.listLogs)
	admin.HandleFunc("GET /api/admin/settings/logs", s.getLogSettings)
	admin.HandleFunc("PATCH /api/admin/settings/logs", s.updateLogSettings)
	admin.HandleFunc("PATCH /api/admin/settings/schema", s.updateSchemaSettings)
	admin.HandleFunc("GET /api/admin/migrations/lock", s.migrationLock)
	admin.HandleFunc("POST /api/admin/migrations/snapshot", s.snapshotMigration)
	admin.HandleFunc("POST /api/admin/migrations/export", s.exportMigration)
	admin.HandleFunc("GET /api/admin/settings/schema/export", s.exportSchemaSettings)
	admin.HandleFunc("GET /api/admin/migrations/rule-drift", s.ruleDrift)
	admin.HandleFunc("GET /api/admin/migrations/startup-report", s.startupReport)
	admin.HandleFunc("POST /api/admin/collections/{id}/fields", s.addField)
	admin.HandleFunc("PATCH /api/admin/collections/{id}/fields/{field}", s.updateField)
	admin.HandleFunc("DELETE /api/admin/collections/{id}/fields/{field}", s.deleteField)
	admin.HandleFunc("GET /api/admin/collections/{id}/fields/{field}/options", s.fieldOptions)
	admin.HandleFunc("GET /api/admin/settings/email", s.getEmailSettings)
	admin.HandleFunc("PATCH /api/admin/settings/email", s.updateEmailSettings)
	admin.HandleFunc("POST /api/admin/settings/email/test", s.sendTestEmail)
	admin.HandleFunc("PATCH /api/admin/me", s.updateMe)
	admin.HandleFunc("GET /api/admin/superusers", s.listSuperusers)
	admin.HandleFunc("POST /api/admin/superusers", s.createSuperuser)
	admin.HandleFunc("DELETE /api/admin/superusers/{id}", s.deleteSuperuser)
	admin.HandleFunc("GET /api/admin/sessions", s.adminListSessions)
	admin.HandleFunc("DELETE /api/admin/sessions/{id}", s.adminRevokeSession)
	admin.HandleFunc("GET /api/admin/files", s.adminListFiles)
	admin.HandleFunc("GET /api/admin/overview", s.overview)
	admin.HandleFunc("GET /api/admin/hooks", s.listHooks)
	admin.HandleFunc("GET /api/admin/plugins", s.listPlugins)
	admin.HandleFunc("PATCH /api/admin/plugins/{name}", s.updatePlugin)
	admin.HandleFunc("GET /api/admin/plugins/logs/payments", s.paymentLogs)
	admin.HandleFunc("GET /api/admin/plugins/logs/otp", s.otpLogs)
	admin.HandleFunc("PATCH /api/admin/plugins/{name}/config", s.updatePluginConfig)
	admin.HandleFunc("POST /api/admin/hooks/reload", s.reloadHooks)
	admin.HandleFunc("GET /api/admin/hooks/logs", s.hookLogs)
	admin.HandleFunc("GET /api/admin/hooks/cron/{name}/runs", s.cronRuns)
	admin.HandleFunc("POST /api/admin/hooks/cron/{name}/run", s.runCronNow)
	mux.Handle("/api/admin/", s.adminGuard(withConfirmation(withJSONFallback(admin))))
	// Setup superuser pertama: terbuka tanpa sesi, hanya selama belum ada superuser.
	mux.HandleFunc("GET /api/admin/setup", s.setupStatus)
	mux.HandleFunc("POST /api/admin/setup", s.setupSuperuser)

	s.registerCollectionRoutes(mux)
	s.registerFileRoutes(mux)
	mux.HandleFunc("POST "+collectionPrefix+"/auth-with-password", s.authWithPassword)
	mux.HandleFunc("POST "+collectionPrefix+"/auth-refresh", s.authRefresh)
	mux.HandleFunc("POST "+collectionPrefix+"/auth-logout", s.authLogout)
	mux.HandleFunc("GET "+collectionPrefix+"/auth-methods", s.authMethods)
	mux.HandleFunc("POST "+collectionPrefix+"/request-verification", s.requestVerification)
	mux.HandleFunc("POST "+collectionPrefix+"/confirm-verification", s.confirmVerification)
	mux.HandleFunc("POST "+collectionPrefix+"/request-password-reset", s.requestPasswordReset)
	mux.HandleFunc("POST "+collectionPrefix+"/confirm-password-reset", s.confirmPasswordReset)
	mux.HandleFunc("POST "+collectionPrefix+"/inspect-token", s.inspectToken)
	mux.HandleFunc("GET "+collectionPrefix+"/sessions", s.listOwnSessions)
	mux.HandleFunc("DELETE "+collectionPrefix+"/sessions", s.revokeOtherSessions)
	mux.HandleFunc("DELETE "+collectionPrefix+"/sessions/{id}", s.revokeOwnSession)
	mux.HandleFunc("GET "+collectionPrefix+"/auth-with-oauth2/{provider}", s.oauthStart)
	mux.HandleFunc("POST "+collectionPrefix+"/auth-with-oauth2-code", s.oauthExchangeCode)
	mux.HandleFunc("GET "+oauthCallbackPath, s.oauthCallback)

	// Endpoint kustom (routerAdd) mengisi semua path yang tidak dipakai route bawaan.
	ui := webui.Handler()
	mux.Handle(webui.Prefix, ui)
	mux.HandleFunc("GET /_", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, webui.Prefix, http.StatusMovedPermanently)
	})
	// Namespace plugin: bukan milik route kustom JS (prefix ini dicadangkan di hooks.ReservedPrefixes).
	mux.HandleFunc("/api/plugins", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "Endpoint tidak ditemukan.", nil)
	})
	mux.HandleFunc(plugins.PathPrefix, s.pluginRoutes)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.customRoutes(w, r, mux) })
	chain := func(inner http.Handler) http.Handler {
		return withSecurityHeaders(withRequestID(s.CORS.Middleware(s.TrustedProxies.Middleware(s.withRecover(withIdentityCache(s.requestLog(inner)))))))
	}
	if m := s.appMetrics(); m != nil {
		return s.withMetrics(m, chain(recordRoute(mux)))
	}
	return chain(mux)
}

type requestIDKey struct{}

// withRequestID memakai header X-Request-Id dari klien (bila wajar) atau membuat yang baru,
// mengirimnya balik di respons, dan menyimpannya di context untuk log.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if len(id) == 0 || len(id) > 64 || strings.ContainsAny(id, " \t\r\n") {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

func requestID(r *http.Request) string {
	id, _ := r.Context().Value(requestIDKey{}).(string)
	return id
}

// adminGuard: semua /api/admin/* hanya untuk sesi superuser. Tanpa token atau token tidak
// berlaku → 401 (data.reason menjelaskan: expired/revoked/invalid); token pengguna biasa yang
// sah → 403.
func (s *Server) adminGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.superuser(r) {
			next.ServeHTTP(w, r)
			return
		}
		if s.jwtMode() {
			id := s.identity(r)
			if id.record != nil {
				writeError(w, http.StatusForbidden, "Area admin hanya untuk superuser.", map[string]any{"code": "not_superuser"})
				return
			}
			writeUnauthorized(w, "Butuh sesi superuser.", id.reason)
			return
		}
		writeError(w, http.StatusUnauthorized, "Butuh sesi superuser.", nil)
	})
}

func (s *Server) version() string {
	if s.Version == "" {
		return "dev"
	}
	return s.Version
}

// env mode lingkungan server ("dev" bila tidak diketahui).
func (s *Server) env() string {
	if s.Config != nil && s.Config.Env != "" {
		return s.Config.Env
	}
	if s.Collections != nil {
		return s.Collections.Mode()
	}
	return "dev"
}

func (s *Server) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("ready") != "" && r.URL.Query().Get("ready") != "0" {
		s.ready(w, r)
		return
	}
	if err := s.Pool.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "Database tidak bisa dihubungi.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": 200, "message": "OK"})
}

// ---- helper respons ----

// ErrorBody adalah format error baku: { code, message, data }.
type ErrorBody struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	writeJSON(w, status, ErrorBody{Code: status, Message: message, Data: data})
}

// handleError memetakan error domain ke status HTTP. Error tak terduga dicatat
// dan dibalas 500 tanpa membocorkan detailnya.
func (s *Server) handleError(w http.ResponseWriter, r *http.Request, err error) {
	var verr *schema.ValidationError
	var conflict *collections.ConflictError
	var ferrs records.FieldErrors
	var needConfirm *collections.ConfirmationRequiredError
	var needMigConfirm *migrate.ConfirmationRequired
	var unlockConfirm *collections.UnlockConfirmationError
	var locked *migrate.LockedError
	var hookErr *records.HookError
	var rate *records.RateLimitedError
	switch {
	case errors.As(err, &hookErr):
		if hookErr.Status >= 500 || hookErr.Status < 400 {
			// Detail error kode hook hanya masuk log server, tidak ke klien.
			s.logger().Error("hook gagal", "method", r.Method, "path", r.URL.Path, "file", hookErr.File, "line", hookErr.Line, "err", hookErr.Message, "cause", hookErr.Cause)
			writeError(w, http.StatusInternalServerError, "Terjadi kesalahan di hook server.", nil)
			return
		}
		data, _ := scrubSecrets(hookErr.Data).(map[string]any)
		writeError(w, hookErr.Status, hookErr.Message, data)
	case errors.As(err, &locked):
		// Sementara: klien boleh mencoba lagi setelah migrasi yang memegang lock selesai.
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusConflict, locked.Error(), map[string]any{"code": "migration_locked", "holder": locked.Holder})
	case errors.As(err, &needConfirm):
		res := needConfirm.Result
		writeError(w, http.StatusConflict, needConfirm.Error(), map[string]any{
			"code": "confirmation_required", "confirmWord": res.ConfirmWord, "impacts": res.Impacts, "sql": res.SQL,
		})
	case errors.As(err, &needMigConfirm):
		writeError(w, http.StatusConflict, "Ada migrasi destruktif atau konflik metadata yang belum dikonfirmasi. Tidak ada migrasi yang dijalankan.", map[string]any{
			"code": "confirmation_required", "files": needMigConfirm.Files,
		})
	case errors.Is(err, migrate.ErrChecksumMismatch), errors.Is(err, migrate.ErrWouldFail):
		writeError(w, http.StatusConflict, err.Error(), nil)
	case errors.As(err, &rate):
		w.Header().Set("Retry-After", strconv.Itoa(rate.RetryAfter))
		writeError(w, http.StatusTooManyRequests, rate.Error(), map[string]any{"retryAfter": rate.RetryAfter})
	case errors.As(err, &ferrs):
		data := map[string]any{}
		for k, msg := range ferrs {
			data[k] = map[string]string{"message": msg}
		}
		writeError(w, http.StatusBadRequest, "Data tidak valid: "+ferrs.Error(), data)
	case errors.As(err, &verr):
		detail := map[string]any{"message": verr.Message}
		for k, v := range verr.Detail {
			detail[k] = v
		}
		writeError(w, http.StatusBadRequest, verr.Message, map[string]any{verr.Field: detail})
	case errors.As(err, &conflict):
		writeError(w, http.StatusConflict, conflict.Message, nil)
	case errors.Is(err, collections.ErrNotFound), errors.Is(err, collections.ErrFieldNotFound), errors.Is(err, records.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error(), nil)
	case errors.Is(err, records.ErrReferenced):
		writeError(w, http.StatusConflict, err.Error(), nil)
	case errors.Is(err, errUnauthorized):
		reason := ""
		if s.jwtMode() {
			reason = s.identity(r).reason
		}
		writeUnauthorized(w, err.Error(), reason)
	case errors.Is(err, errBodyTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, err.Error(), map[string]any{"maxBytes": maxBodyBytes})
	case errors.Is(err, errRuleDenied):
		writeError(w, http.StatusForbidden, err.Error(), nil)
	case errors.As(err, &unlockConfirm):
		writeError(w, http.StatusConflict, unlockConfirm.Error(), map[string]any{"code": "confirmation_required", "warnings": unlockConfirm.Warnings})
	case errors.Is(err, collections.ErrSchemaLocked):
		writeError(w, http.StatusForbidden, err.Error(), map[string]any{"code": "schema_locked"})
	case errors.Is(err, collections.ErrMigrationFilesDisabled):
		writeError(w, http.StatusForbidden, err.Error(), map[string]any{"code": "migration_files_disabled"})
	default:
		s.logger().Error("request gagal", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "Terjadi kesalahan di server.", nil)
	}
}

const maxBodyBytes = 1 << 20

var (
	errBodyTooLarge = errors.New("Body terlalu besar (maksimal 1 MB).")
	errTrailingJSON = errors.New("body berisi lebih dari satu nilai JSON")
)

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(dst)
	if err == nil {
		// Satu body = satu nilai JSON; sisa data setelahnya (mis. dua objek berurutan) ditolak.
		if _, extra := dec.Token(); extra != io.EOF {
			err = errTrailingJSON
		}
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return errBodyTooLarge
		}
		return &schema.ValidationError{Field: "body", Message: "Body harus JSON yang valid."}
	}
	return nil
}

// withConfirmation meneruskan ?confirm=<nama collection> (atau header X-Kancil-Confirm)
// sebagai konfirmasi perubahan skema destruktif.
func withConfirmation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		word := r.URL.Query().Get("confirm")
		if word == "" {
			word = r.Header.Get("X-Kancil-Confirm")
		}
		if word != "" {
			r = r.WithContext(collections.WithConfirmation(r.Context(), word))
		}
		next.ServeHTTP(w, r)
	})
}

func isDryRun(r *http.Request) bool {
	v, _ := strconv.ParseBool(r.URL.Query().Get("dryRun"))
	return v
}
