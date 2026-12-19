package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"docflow/internal/auth"
	"docflow/internal/store"
)

const (
	cookieName  = "docflow_session"
	sessionTTL  = 7 * 24 * time.Hour
	idleTimeout = 12 * time.Hour
	touchEvery  = time.Minute
)

type SessionStore interface {
	GetSession(ctx context.Context, id string) (store.Session, store.User, error)
	TouchSession(ctx context.Context, id string) error
	DeleteSession(ctx context.Context, id string) error
}

type principal struct {
	Session store.Session
	User    store.User
}

type principalKey struct{}

func current(r *http.Request) *principal {
	p, _ := r.Context().Value(principalKey{}).(*principal)
	return p
}

func (s *Server) sessions() SessionStore {
	if s.Sessions != nil {
		return s.Sessions
	}
	return s.Store
}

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
		if idle > touchEvery {
			_ = s.sessions().TouchSession(r.Context(), id)
		}

		if role == store.RoleAdmin && user.Role != store.RoleAdmin {
			writeError(w, http.StatusForbidden, "Apenas administradores podem fazer isso.")
			return
		}
		ctx := context.WithValue(r.Context(), principalKey{}, &principal{Session: sess, User: user})
		h(w, r.WithContext(ctx))
	}
}

// checkOrigin rejects state-changing requests sent by another site. SameSite
// cookies already block most of these; this is a second layer of defence.
func (s *Server) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSafeMethod(r.Method) || s.sameOrigin(r) {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusForbidden, "Origem da requisição não permitida.")
	})
}

func isSafeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func (s *Server) sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" || origin == s.CORSOrigin {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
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
