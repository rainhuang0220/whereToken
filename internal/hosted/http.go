package hosted

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"
)

type MuxOptions struct {
	Version  string
	Store    *Store
	Config   Config
	Now      func() time.Time
	GitHub   GitHubEndpoints
	Log      *log.Logger
	Contents ContentsClient
}

func NewMux(opts MuxOptions) http.Handler {
	h, _ := newMux(opts)
	return h
}

// HandlerWithMaintenance serves the API and retries a failed README write
// without a new client PUT. Production wheretoken.plainlist.space does not
// pick this up until the hosted binary is deployed.
func HandlerWithMaintenance(opts MuxOptions, every time.Duration) http.Handler {
	h, s := newMux(opts)
	if every <= 0 {
		every = 15 * time.Minute
	}
	go s.maintainReadmes(every)
	return h
}

func (s *server) maintainReadmes(every time.Duration) {
	s.retryFailedReadmes(context.Background())
	t := time.NewTicker(every)
	defer t.Stop()
	for range t.C {
		s.retryFailedReadmes(context.Background())
	}
}

func newMux(opts MuxOptions) (http.Handler, *server) {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Log == nil {
		opts.Log = log.New(os.Stderr, "", log.LstdFlags)
	}
	s := &server{opts: opts, limiter: map[string][]time.Time{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.getHealth)
	mux.HandleFunc("/api/v1/auth/github", s.startGitHub)
	mux.HandleFunc("/api/v1/auth/github/callback", s.callbackGitHub)
	mux.HandleFunc("/api/v1/auth/logout", s.logout)
	mux.HandleFunc("/api/v1/session", s.getSession)
	mux.HandleFunc("/api/v1/pair/start", s.pairStart)
	mux.HandleFunc("/api/v1/pair/status", s.pairStatus)
	mux.HandleFunc("/api/v1/pair/confirm", s.pairConfirm)
	mux.HandleFunc("/api/v1/pair/challenge", s.getPairChallenge)
	mux.HandleFunc("/api/v1/devices/self/usage-source", s.bindUsageSource)
	mux.HandleFunc("/api/v1/devices/self/revoke", s.revokeSelf)
	mux.HandleFunc("/api/v1/devices/", s.deviceRoutes)
	mux.HandleFunc("/api/v1/sync/batch", s.putSyncBatch)
	mux.HandleFunc("/api/v1/sync/reconcile", s.reconcileUsage)
	mux.HandleFunc("/api/v1/sync/inventory", s.syncInventory)
	mux.HandleFunc("/api/v1/sync/advance", s.syncAdvance)
	mux.HandleFunc("/api/v1/sync/public-profile", s.putPublicProjection)
	mux.HandleFunc("/api/v1/public-profile/", s.publicProfile)
	mux.HandleFunc("/api/v1/dashboard/summary", s.getDashboard)
	mux.HandleFunc("/api/v1/account/usage", s.deleteUsage)
	mux.HandleFunc("/api/v1/account/commit-author", s.commitAuthorRoute)
	mux.HandleFunc("/api/v1/account", s.deleteAccount)
	return withSecurityHeaders(mux), s
}

type server struct {
	opts      MuxOptions
	limiter   map[string][]time.Time
	limMu     sync.Mutex
	publishMu sync.Mutex
}

func (s *server) logf(format string, args ...any) {
	if s.opts.Log == nil {
		return
	}
	s.opts.Log.Printf(format, args...)
}

func withSecurityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https://avatars.githubusercontent.com; style-src 'self' 'unsafe-inline'; script-src 'self'")
		h.ServeHTTP(w, r)
	})
}

func (s *server) getHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"version": s.opts.Version,
	})
}
