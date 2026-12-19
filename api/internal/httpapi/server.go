// Package httpapi exposes the REST API used by the dashboard.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"docflow/internal/ingest"
	"docflow/internal/mail"
	"docflow/internal/queue"
	"docflow/internal/secrets"
	"docflow/internal/storage"
	"docflow/internal/store"
)

type Server struct {
	Store      *store.Store
	Storage    storage.Storage
	Queue      *queue.Queue
	Ingester   *ingest.Ingester
	Poller     *mail.Poller
	Secrets    *secrets.Box
	MaxBytes   int
	CORSOrigin string

	// TrustProxy honours X-Real-IP and X-Forwarded-Proto from a reverse proxy.
	TrustProxy bool
	// CookieSecure is "auto" (Secure when served over HTTPS), "true" or "false".
	CookieSecure string
	// Sessions replaces Store for session lookups in tests.
	Sessions SessionStore

	dummyOnce sync.Once
	dummy     string
}

func (s *Server) Handler() http.Handler {
	member := func(h http.HandlerFunc) http.HandlerFunc { return s.require(store.RoleMember, h) }
	admin := func(h http.HandlerFunc) http.HandlerFunc { return s.require(store.RoleAdmin, h) }

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)

	mux.HandleFunc("GET /api/auth/setup", s.setupStatus)
	mux.HandleFunc("POST /api/auth/setup", s.setup)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/logout", member(s.logout))
	mux.HandleFunc("GET /api/auth/me", member(s.me))
	mux.HandleFunc("POST /api/auth/password", member(s.changePassword))

	mux.HandleFunc("GET /api/users", admin(s.listUsers))
	mux.HandleFunc("POST /api/users", admin(s.createUser))
	mux.HandleFunc("PATCH /api/users/{id}", admin(s.updateUser))

	mux.HandleFunc("GET /api/stats", member(s.stats))

	mux.HandleFunc("GET /api/documents", member(s.listDocuments))
	mux.HandleFunc("POST /api/documents", member(s.upload))
	mux.HandleFunc("GET /api/documents/{id}", member(s.getDocument))
	mux.HandleFunc("GET /api/documents/{id}/file", member(s.downloadDocument))
	mux.HandleFunc("POST /api/documents/{id}/reprocess", member(s.reprocess))
	mux.HandleFunc("GET /api/export.xlsx", member(s.exportXLSX))

	mux.HandleFunc("GET /api/audit", member(s.listAudit))

	mux.HandleFunc("GET /api/mailboxes", member(s.listMailboxes))
	mux.HandleFunc("POST /api/mailboxes", admin(s.createMailbox))
	mux.HandleFunc("PATCH /api/mailboxes/{id}", admin(s.updateMailbox))
	mux.HandleFunc("DELETE /api/mailboxes/{id}", admin(s.deleteMailbox))
	mux.HandleFunc("POST /api/mailboxes/{id}/sync", member(s.syncMailbox))

	return s.cors(logRequests(s.checkOrigin(mux)))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.CORSOrigin != "" && r.Header.Get("Origin") == s.CORSOrigin {
			w.Header().Set("Access-Control-Allow-Origin", s.CORSOrigin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) { r.status = code; r.ResponseWriter.WriteHeader(code) }

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBytes)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "JSON inválido.")
		return false
	}
	return true
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "não encontrado")
		return
	}
	slog.Error("request failed", "err", err)
	writeError(w, http.StatusInternalServerError, "erro interno")
}

func actor(r *http.Request) string {
	if p := current(r); p != nil {
		return p.User.Email
	}
	return "anônimo"
}

func (s *Server) audit(r *http.Request, a store.Audit) {
	if a.Actor == "" {
		a.Actor = actor(r)
	}
	_ = s.Store.Record(r.Context(), a)
}
