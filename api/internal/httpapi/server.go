// Package httpapi exposes the REST API used by the dashboard.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"docflow/internal/export"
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
	// Sessions overrides Store for session lookups (tests).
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
		rec := &statusRecorder{ResponseWriter: w, status: 200}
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

func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, storage.ErrNotFound):
		writeError(w, http.StatusNotFound, "não encontrado")
	default:
		slog.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "erro interno")
	}
}

// actor names who is behind a request in the audit trail.
func actor(r *http.Request) string {
	if p := current(r); p != nil {
		return p.User.Email
	}
	return "anônimo"
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.Stats(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func intParam(q url.Values, k string, def int) int {
	if v, err := strconv.Atoi(q.Get(k)); err == nil && v >= 0 {
		return v
	}
	return def
}

func documentFilter(q url.Values) (store.DocumentFilter, error) {
	f := store.DocumentFilter{
		Status: q.Get("status"), Type: q.Get("type"), Query: strings.TrimSpace(q.Get("q")),
		Limit: intParam(q, "limit", 50), Offset: intParam(q, "offset", 0),
	}
	if v := q.Get("from"); v != "" {
		t, err := time.ParseInLocation("2006-01-02", v, time.Local)
		if err != nil {
			return f, fmt.Errorf("from: use AAAA-MM-DD")
		}
		f.From = &t
	}
	if v := q.Get("to"); v != "" {
		t, err := time.ParseInLocation("2006-01-02", v, time.Local)
		if err != nil {
			return f, fmt.Errorf("to: use AAAA-MM-DD")
		}
		t = t.AddDate(0, 0, 1) // inclusive end date
		f.To = &t
	}
	return f, nil
}

func (s *Server) listDocuments(w http.ResponseWriter, r *http.Request) {
	f, err := documentFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	docs, total, err := s.Store.ListDocuments(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": docs, "total": total})
}

func (s *Server) getDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := s.Store.GetDocument(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	events, _, err := s.Store.ListAudit(r.Context(), store.AuditFilter{DocumentID: id, Limit: 200})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc, "events": events})
}

func (s *Server) downloadDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := s.Store.GetDocument(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	f, err := s.Storage.Get(r.Context(), doc.StorageKey)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer f.Close()
	name := doc.StoredName
	if name == "" {
		name = doc.OriginalName
	}
	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", doc.MimeType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = s.Store.Record(r.Context(), store.Audit{DocumentID: id, Event: store.EventDownloaded, Actor: actor(r),
		Details: map[string]any{"name": name}})
	_, _ = io.Copy(w, f)
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, int64(s.MaxBytes)*20+1<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "envie os arquivos como multipart/form-data no campo \"file\"")
		return
	}
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "nenhum arquivo enviado")
		return
	}
	type result struct {
		Name      string          `json:"name"`
		Document  *store.Document `json:"document,omitempty"`
		Duplicate bool            `json:"duplicate,omitempty"`
		Error     string          `json:"error,omitempty"`
	}
	results := make([]result, 0, len(files))
	for _, fh := range files {
		res := result{Name: fh.Filename}
		if fh.Size > int64(s.MaxBytes) {
			res.Error = fmt.Sprintf("arquivo maior que %d MB", s.MaxBytes>>20)
			results = append(results, res)
			continue
		}
		f, err := fh.Open()
		if err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			res.Error = err.Error()
			results = append(results, res)
			continue
		}
		out, err := s.Ingester.Ingest(r.Context(), ingest.File{
			Name: fh.Filename, Data: data, DeclaredType: fh.Header.Get("Content-Type"),
			Source: "upload", ReceivedAt: time.Now(), Actor: actor(r),
		})
		switch {
		case errors.Is(err, ingest.ErrUnsupported):
			res.Error = "tipo de arquivo não suportado (use PDF, PNG, JPG ou TIFF)"
		case err != nil && out.Document.ID == "":
			slog.Error("ingest upload", "err", err)
			res.Error = "falha ao receber o arquivo"
		default:
			d := out.Document
			res.Document, res.Duplicate = &d, out.Duplicate
		}
		results = append(results, res)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"results": results})
}

func (s *Server) reprocess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.ResetForReprocess(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusConflict, "documento inexistente ou em processamento")
			return
		}
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{DocumentID: id, Event: store.EventReprocessReq, Actor: actor(r)})
	if err := s.Queue.Enqueue(r.Context(), queue.Job{DocumentID: id}); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "pending"})
}

func (s *Server) exportXLSX(w http.ResponseWriter, r *http.Request) {
	f, err := documentFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var all []store.Document
	f.Limit, f.Offset = 1000, 0
	for {
		docs, total, err := s.Store.ListDocuments(r.Context(), f)
		if err != nil {
			s.fail(w, err)
			return
		}
		all = append(all, docs...)
		f.Offset += len(docs)
		if len(docs) == 0 || f.Offset >= total || f.Offset >= 50_000 {
			break
		}
	}
	name := fmt.Sprintf("docflow-%s.xlsx", time.Now().Format("2006-01-02-1504"))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if err := export.WriteXLSX(w, all); err != nil {
		slog.Error("export", "err", err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventExported, Actor: actor(r),
		Details: map[string]any{"rows": len(all), "filters": r.URL.RawQuery}})
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	events, total, err := s.Store.ListAudit(r.Context(), store.AuditFilter{
		DocumentID: q.Get("document_id"), Event: q.Get("event"),
		Limit: intParam(q, "limit", 100), Offset: intParam(q, "offset", 0),
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": events, "total": total})
}

func (s *Server) listMailboxes(w http.ResponseWriter, r *http.Request) {
	boxes, err := s.Store.ListMailboxes(r.Context(), false)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": boxes})
}

type mailboxInput struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	AuthType string `json:"auth_type"`
	Folder   string `json:"folder"`
	mail.Credentials
}

func (s *Server) createMailbox(w http.ResponseWriter, r *http.Request) {
	var in mailboxInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	def, ok := mail.Providers[in.Provider]
	if !ok {
		writeError(w, http.StatusBadRequest, "provider deve ser gmail, outlook ou imap")
		return
	}
	if in.Host == "" {
		in.Host = def.Host
	}
	if in.Port == 0 {
		in.Port = def.Port
	}
	if in.Folder == "" {
		in.Folder = "INBOX"
	}
	if in.AuthType == "" {
		in.AuthType = "password"
	}
	if in.Name == "" {
		in.Name = in.Username
	}
	switch {
	case in.Host == "" || in.Username == "":
		writeError(w, http.StatusBadRequest, "host e username são obrigatórios")
		return
	case in.AuthType == "password" && in.Password == "":
		writeError(w, http.StatusBadRequest, "informe a senha (ou senha de app)")
		return
	case in.AuthType == "oauth2" && (in.ClientID == "" || in.RefreshToken == ""):
		writeError(w, http.StatusBadRequest, "oauth2 exige client_id e refresh_token")
		return
	case in.AuthType != "password" && in.AuthType != "oauth2":
		writeError(w, http.StatusBadRequest, "auth_type deve ser password ou oauth2")
		return
	}
	raw, _ := json.Marshal(in.Credentials)
	sealed, err := s.Secrets.Seal(raw)
	if err != nil {
		s.fail(w, err)
		return
	}
	mb, err := s.Store.CreateMailbox(r.Context(), store.Mailbox{
		Name: in.Name, Provider: in.Provider, Host: in.Host, Port: in.Port, Username: in.Username,
		AuthType: in.AuthType, Credentials: sealed, Folder: in.Folder, Enabled: true,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{MailboxID: mb.ID, Event: store.EventMailboxCreated, Actor: actor(r),
		Details: map[string]any{"mailbox": mb.Name, "provider": mb.Provider, "username": mb.Username}})
	writeJSON(w, http.StatusCreated, mb)
}

func (s *Server) updateMailbox(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil || in.Enabled == nil {
		writeError(w, http.StatusBadRequest, `envie {"enabled": true|false}`)
		return
	}
	if err := s.Store.SetMailboxEnabled(r.Context(), r.PathValue("id"), *in.Enabled); err != nil {
		s.fail(w, err)
		return
	}
	mb, err := s.Store.GetMailbox(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{MailboxID: mb.ID, Event: store.EventMailboxUpdated, Actor: actor(r),
		Details: map[string]any{"mailbox": mb.Name, "ativa": mb.Enabled}})
	writeJSON(w, http.StatusOK, mb)
}

func (s *Server) deleteMailbox(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	mb, err := s.Store.GetMailbox(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Store.DeleteMailbox(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventMailboxDeleted, Actor: actor(r),
		Details: map[string]any{"mailbox": mb.Name, "username": mb.Username}})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) syncMailbox(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	res, err := s.Poller.Sync(ctx, r.PathValue("id"))
	switch {
	case errors.Is(err, mail.ErrBusy):
		writeError(w, http.StatusConflict, "sincronização já em andamento")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "caixa de e-mail não encontrada")
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "result": res})
	default:
		writeJSON(w, http.StatusOK, res)
	}
}
