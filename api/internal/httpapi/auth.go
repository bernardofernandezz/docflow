package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"docflow/internal/auth"
	"docflow/internal/store"
)

const (
	maxAuthBody     = 16 << 10
	wrongLoginMsg   = "E-mail ou senha incorretos."
	tooManyTriesMsg = "Muitas tentativas. Aguarde alguns minutos e tente de novo."
)

func passwordLengthMsg(subject string) string {
	return fmt.Sprintf("%s precisa ter entre %d e %d caracteres.", subject, auth.MinPasswordLen, auth.MaxPasswordLen)
}

func validEmail(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254
}

type credentials struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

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

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !decodeJSON(w, r, maxAuthBody, &in) {
		return
	}
	in.Email = store.NormalizeEmail(in.Email)
	if strings.TrimSpace(in.Name) == "" || !validEmail(in.Email) {
		writeError(w, http.StatusBadRequest, "Informe nome e um e-mail válido.")
		return
	}
	if auth.ValidatePassword(in.Password) != nil {
		writeError(w, http.StatusBadRequest, passwordLengthMsg("A senha"))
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
	s.audit(r, store.Audit{Event: store.EventSetupCompleted, Actor: u.Email, Details: map[string]any{"ip": s.clientIP(r)}})
	slog.Info("first administrator created", "email", u.Email)
	writeJSON(w, http.StatusCreated, mePayload{User: u, PrevLoginAt: sess.PrevLoginAt})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !decodeJSON(w, r, maxAuthBody, &in) {
		return
	}
	in.Email = store.NormalizeEmail(in.Email)
	if in.Email == "" || in.Password == "" || len(in.Password) > auth.MaxPasswordLen*4 {
		writeError(w, http.StatusBadRequest, "Informe e-mail e senha.")
		return
	}
	ip := s.clientIP(r)
	if !s.loginAllowed(r.Context(), ip, in.Email) {
		writeError(w, http.StatusTooManyRequests, tooManyTriesMsg)
		return
	}

	u, err := s.Store.GetUserByEmail(r.Context(), in.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if !s.passwordMatches(u, in.Password) || !u.Active {
		s.loginFailed(r.Context(), ip, in.Email)
		s.audit(r, store.Audit{Event: store.EventLoginFailed, Actor: in.Email, Details: map[string]any{"ip": ip}})
		writeError(w, http.StatusUnauthorized, wrongLoginMsg)
		return
	}

	s.loginSucceeded(r.Context(), ip, in.Email)
	sess, err := s.startSession(w, r, u)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, store.Audit{Event: store.EventLogin, Actor: u.Email, Details: map[string]any{"ip": ip}})
	writeJSON(w, http.StatusOK, mePayload{User: u, PrevLoginAt: sess.PrevLoginAt})
}

// passwordMatches checks the password even when the user does not exist, hashing
// against a dummy value so the response time does not reveal which e-mails exist.
func (s *Server) passwordMatches(u store.User, password string) bool {
	hash := u.PasswordHash
	if u.ID == "" {
		hash = s.dummyHash()
	}
	ok, _ := auth.VerifyPassword(password, hash)
	return ok && u.ID != ""
}

func (s *Server) dummyHash() string {
	s.dummyOnce.Do(func() {
		randomPassword, _, _ := auth.NewSessionToken()
		s.dummy, _ = auth.HashPassword(randomPassword)
	})
	return s.dummy
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	p := current(r)
	_ = s.sessions().DeleteSession(r.Context(), p.Session.ID)
	s.clearCookie(w, r)
	s.audit(r, store.Audit{Event: store.EventLogout})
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
	if !decodeJSON(w, r, maxAuthBody, &in) {
		return
	}
	ip := s.clientIP(r)
	if !s.loginAllowed(r.Context(), ip, p.User.Email) {
		writeError(w, http.StatusTooManyRequests, tooManyTriesMsg)
		return
	}
	if ok, _ := auth.VerifyPassword(in.Current, p.User.PasswordHash); !ok {
		s.loginFailed(r.Context(), ip, p.User.Email)
		writeError(w, http.StatusBadRequest, "A senha atual não confere.")
		return
	}
	if auth.ValidatePassword(in.New) != nil {
		writeError(w, http.StatusBadRequest, passwordLengthMsg("A nova senha"))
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
	s.audit(r, store.Audit{Event: store.EventPasswordChanged, Details: map[string]any{"ip": ip}})
	w.WriteHeader(http.StatusNoContent)
}
