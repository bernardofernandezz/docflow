package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"docflow/internal/auth"
	"docflow/internal/store"
)

const (
	cookieName  = "docflow_session"
	sessionTTL  = 7 * 24 * time.Hour // absolute lifetime
	idleTimeout = 12 * time.Hour     // ends sessions left untouched overnight

	loginWindow     = 15 * time.Minute
	maxPerEmail     = 8
	maxPerIP        = 30
	genericLoginErr = "E-mail ou senha incorretos."
)

// SessionStore is the slice of the store the auth middleware needs.
type SessionStore interface {
	GetSession(ctx context.Context, id string) (store.Session, store.User, error)
	TouchSession(ctx context.Context, id string) error
	DeleteSession(ctx context.Context, id string) error
}

type principal struct {
	Session store.Session
	User    store.User
}

type ctxKey struct{}

func current(r *http.Request) *principal {
	p, _ := r.Context().Value(ctxKey{}).(*principal)
	return p
}

func (s *Server) sessions() SessionStore {
	if s.Sessions != nil {
		return s.Sessions
	}
	return s.Store
}

// require wraps a handler so it runs only for a signed-in user, and only for
// administrators when role is store.RoleAdmin.
func (s *Server) require(role string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		c, err := r.Cookie(cookieName)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, "Faça login para continuar.")
			return
		}
		id := auth.SessionID(c.Value)
		sess, user, err := s.sessions().GetSession(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			s.clearCookie(w, r)
			writeError(w, http.StatusUnauthorized, "Sua sessão terminou. Entre novamente.")
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		idle := time.Since(sess.LastSeenAt)
		if idle > idleTimeout {
			_ = s.sessions().DeleteSession(r.Context(), id)
			s.clearCookie(w, r)
			writeError(w, http.StatusUnauthorized, "Sua sessão expirou por inatividade. Entre novamente.")
			return
		}
		if idle > time.Minute {
			_ = s.sessions().TouchSession(r.Context(), id)
		}
		if role == store.RoleAdmin && user.Role != store.RoleAdmin {
			writeError(w, http.StatusForbidden, "Apenas administradores podem fazer isso.")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, &principal{Session: sess, User: user})
		h(w, r.WithContext(ctx))
	}
}

// checkOrigin rejects state-changing requests sent by another site. SameSite
// cookies already block most of these; this is the second lock on the door.
func (s *Server) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			writeError(w, http.StatusForbidden, "Origem da requisição não permitida.")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != s.CORSOrigin {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host {
				writeError(w, http.StatusForbidden, "Origem da requisição não permitida.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) clientIP(r *http.Request) string {
	if s.TrustProxy {
		if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) secureCookie(r *http.Request) bool {
	switch s.CookieSecure {
	case "true":
		return true
	case "false":
		return false
	}
	return r.TLS != nil || (s.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https")
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.secureCookie(r), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secureCookie(r), SameSite: http.SameSiteLaxMode,
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "JSON inválido.")
		return false
	}
	return true
}

// Login throttling -------------------------------------------------------------

func throttleKeys(ip, email string) (ipKey, emailKey string) {
	return "docflow:login:ip:" + ip, "docflow:login:email:" + store.NormalizeEmail(email)
}

func (s *Server) loginAllowed(ctx context.Context, ip, email string) bool {
	if s.Queue == nil {
		return true
	}
	ipKey, emailKey := throttleKeys(ip, email)
	rdb := s.Queue.Redis()
	nIP, _ := rdb.Get(ctx, ipKey).Int()
	nEmail, _ := rdb.Get(ctx, emailKey).Int()
	return nIP < maxPerIP && nEmail < maxPerEmail
}

func (s *Server) loginFailed(ctx context.Context, ip, email string) {
	if s.Queue == nil {
		return
	}
	rdb := s.Queue.Redis()
	ipKey, emailKey := throttleKeys(ip, email)
	for _, k := range []string{ipKey, emailKey} {
		rdb.Incr(ctx, k)
		rdb.ExpireNX(ctx, k, loginWindow)
	}
}

func (s *Server) loginSucceeded(ctx context.Context, ip, email string) {
	if s.Queue == nil {
		return
	}
	_, emailKey := throttleKeys(ip, email)
	s.Queue.Redis().Del(ctx, emailKey)
}

// Handlers -----------------------------------------------------------------------

type mePayload struct {
	User        store.User `json:"user"`
	PrevLoginAt *time.Time `json:"prev_login_at,omitempty"`
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User) (store.Session, error) {
	token, id, err := auth.NewSessionToken()
	if err != nil {
		return store.Session{}, err
	}
	sess, err := s.Store.StartSession(r.Context(), id, u.ID, sessionTTL, s.clientIP(r), r.UserAgent())
	if err != nil {
		return sess, err
	}
	s.setCookie(w, r, token, sess.ExpiresAt)
	return sess, nil
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.CountUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needed": n == 0})
}

type credentials struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

func validEmail(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Email = store.NormalizeEmail(in.Email)
	if strings.TrimSpace(in.Name) == "" || !validEmail(in.Email) {
		writeError(w, http.StatusBadRequest, "Informe nome e um e-mail válido.")
		return
	}
	if err := auth.ValidatePassword(in.Password); err != nil {
		writeError(w, http.StatusBadRequest, "A senha precisa ter entre 10 e 128 caracteres.")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		s.fail(w, err)
		return
	}
	u, err := s.Store.CreateFirstAdmin(r.Context(), store.NewUser{Email: in.Email, Name: in.Name, PasswordHash: hash})
	if errors.Is(err, store.ErrSetupDone) {
		writeError(w, http.StatusConflict, "O DocFlow já foi configurado. Entre com sua conta.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	sess, err := s.startSession(w, r, u)
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventSetupCompleted, Actor: u.Email,
		Details: map[string]any{"ip": s.clientIP(r)}})
	slog.Info("first administrator created", "email", u.Email)
	writeJSON(w, http.StatusCreated, mePayload{User: u, PrevLoginAt: sess.PrevLoginAt})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Email = store.NormalizeEmail(in.Email)
	if in.Email == "" || in.Password == "" || len(in.Password) > auth.MaxPasswordLen*4 {
		writeError(w, http.StatusBadRequest, "Informe e-mail e senha.")
		return
	}
	ip := s.clientIP(r)
	if !s.loginAllowed(r.Context(), ip, in.Email) {
		writeError(w, http.StatusTooManyRequests, "Muitas tentativas. Aguarde alguns minutos e tente de novo.")
		return
	}

	u, err := s.Store.GetUserByEmail(r.Context(), in.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	hash := u.PasswordHash
	if hash == "" {
		hash = s.dummyHash() // same work for unknown e-mails, so timing reveals nothing
	}
	ok, _ := auth.VerifyPassword(in.Password, hash)
	if !ok || u.ID == "" || !u.Active {
		s.loginFailed(r.Context(), ip, in.Email)
		_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventLoginFailed, Actor: in.Email,
			Details: map[string]any{"ip": ip}})
		writeError(w, http.StatusUnauthorized, genericLoginErr)
		return
	}
	s.loginSucceeded(r.Context(), ip, in.Email)
	sess, err := s.startSession(w, r, u)
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventLogin, Actor: u.Email,
		Details: map[string]any{"ip": ip}})
	writeJSON(w, http.StatusOK, mePayload{User: u, PrevLoginAt: sess.PrevLoginAt})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	p := current(r)
	_ = s.sessions().DeleteSession(r.Context(), p.Session.ID)
	s.clearCookie(w, r)
	_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventLogout, Actor: p.User.Email})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p := current(r)
	writeJSON(w, http.StatusOK, mePayload{User: p.User, PrevLoginAt: p.Session.PrevLoginAt})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	p := current(r)
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	ip := s.clientIP(r)
	if !s.loginAllowed(r.Context(), ip, p.User.Email) {
		writeError(w, http.StatusTooManyRequests, "Muitas tentativas. Aguarde alguns minutos e tente de novo.")
		return
	}
	if ok, _ := auth.VerifyPassword(in.Current, p.User.PasswordHash); !ok {
		s.loginFailed(r.Context(), ip, p.User.Email)
		writeError(w, http.StatusBadRequest, "A senha atual não confere.")
		return
	}
	if err := auth.ValidatePassword(in.New); err != nil {
		writeError(w, http.StatusBadRequest, "A nova senha precisa ter entre 10 e 128 caracteres.")
		return
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Store.SetPassword(r.Context(), p.User.ID, hash, p.Session.ID); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventPasswordChanged, Actor: p.User.Email,
		Details: map[string]any{"ip": ip}})
	w.WriteHeader(http.StatusNoContent)
}

// User management (administrators) -------------------------------------------------

func validRole(r string) bool { return r == store.RoleAdmin || r == store.RoleMember }

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		credentials
		Role string `json:"role"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Email = store.NormalizeEmail(in.Email)
	switch {
	case strings.TrimSpace(in.Name) == "" || !validEmail(in.Email):
		writeError(w, http.StatusBadRequest, "Informe nome e um e-mail válido.")
		return
	case !validRole(in.Role):
		writeError(w, http.StatusBadRequest, "Perfil deve ser admin ou member.")
		return
	case auth.ValidatePassword(in.Password) != nil:
		writeError(w, http.StatusBadRequest, "A senha inicial precisa ter entre 10 e 128 caracteres.")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		s.fail(w, err)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), store.NewUser{Email: in.Email, Name: in.Name, Role: in.Role, PasswordHash: hash})
	if errors.Is(err, store.ErrDuplicate) {
		writeError(w, http.StatusConflict, "Já existe um usuário com este e-mail.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventUserCreated, Actor: actor(r),
		Details: map[string]any{"email": u.Email, "perfil": u.Role}})
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Name     *string `json:"name"`
		Role     *string `json:"role"`
		Active   *bool   `json:"active"`
		Password *string `json:"password"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Role != nil && !validRole(*in.Role) {
		writeError(w, http.StatusBadRequest, "Perfil deve ser admin ou member.")
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		writeError(w, http.StatusBadRequest, "O nome não pode ficar vazio.")
		return
	}
	if in.Password != nil && auth.ValidatePassword(*in.Password) != nil {
		writeError(w, http.StatusBadRequest, "A senha precisa ter entre 10 e 128 caracteres.")
		return
	}

	if p := current(r); p != nil && p.User.ID == id &&
		((in.Active != nil && !*in.Active) || (in.Role != nil && *in.Role != store.RoleAdmin)) {
		writeError(w, http.StatusConflict, "Você não pode remover o próprio acesso de administrador. Peça a outro administrador.")
		return
	}
	u, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if in.Name != nil || in.Role != nil || in.Active != nil {
		u, err = s.Store.UpdateUser(r.Context(), id, store.UserUpdate{Name: in.Name, Role: in.Role, Active: in.Active})
		if errors.Is(err, store.ErrLastAdmin) {
			writeError(w, http.StatusConflict, "O DocFlow precisa de pelo menos um administrador ativo.")
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		changes := map[string]any{"email": u.Email}
		if in.Name != nil {
			changes["nome"] = u.Name
		}
		if in.Role != nil {
			changes["perfil"] = u.Role
		}
		if in.Active != nil {
			changes["ativo"] = u.Active
		}
		_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventUserUpdated, Actor: actor(r), Details: changes})
	}
	if in.Password != nil {
		hash, err := auth.HashPassword(*in.Password)
		if err != nil {
			s.fail(w, err)
			return
		}
		// An admin reset signs the user out everywhere, including the admin's
		// own other sessions when resetting themselves.
		keep := ""
		if p := current(r); p != nil && p.User.ID == id {
			keep = p.Session.ID
		}
		if err := s.Store.SetPassword(r.Context(), id, hash, keep); err != nil {
			s.fail(w, err)
			return
		}
		_ = s.Store.Record(r.Context(), store.Audit{Event: store.EventPasswordReset, Actor: actor(r),
			Details: map[string]any{"email": u.Email}})
	}
	writeJSON(w, http.StatusOK, u)
}

// dummyHash is a valid hash of a random password, computed once.
func (s *Server) dummyHash() string {
	s.dummyOnce.Do(func() {
		token, _, _ := auth.NewSessionToken()
		s.dummy, _ = auth.HashPassword(token)
	})
	return s.dummy
}
