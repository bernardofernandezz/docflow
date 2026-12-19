package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"docflow/internal/auth"
	"docflow/internal/store"
)

type fakeSessions struct {
	sessions map[string]store.Session
	users    map[string]store.User
	touched  []string
	deleted  []string
}

func (f *fakeSessions) GetSession(_ context.Context, id string) (store.Session, store.User, error) {
	s, ok := f.sessions[id]
	if !ok {
		return s, store.User{}, store.ErrNotFound
	}
	return s, f.users[s.UserID], nil
}

func (f *fakeSessions) TouchSession(_ context.Context, id string) error {
	f.touched = append(f.touched, id)
	return nil
}

func (f *fakeSessions) DeleteSession(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	delete(f.sessions, id)
	return nil
}

// newFixture returns a server with one admin and one member signed in.
func newFixture(t *testing.T) (*Server, *fakeSessions, map[string]string) {
	t.Helper()
	fake := &fakeSessions{sessions: map[string]store.Session{}, users: map[string]store.User{
		"u-admin":  {ID: "u-admin", Email: "ana@escritorio.com.br", Role: store.RoleAdmin, Active: true},
		"u-member": {ID: "u-member", Email: "rui@escritorio.com.br", Role: store.RoleMember, Active: true},
	}}
	tokens := map[string]string{}
	for _, uid := range []string{"u-admin", "u-member"} {
		token, id, err := auth.NewSessionToken()
		if err != nil {
			t.Fatal(err)
		}
		fake.sessions[id] = store.Session{ID: id, UserID: uid, LastSeenAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
		tokens[uid] = token
	}
	return &Server{Sessions: fake, CORSOrigin: "http://localhost:5173"}, fake, tokens
}

func serve(s *Server, h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.checkOrigin(h).ServeHTTP(rec, req)
	return rec
}

func withCookie(req *http.Request, token string) *http.Request {
	req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	return req
}

func ok(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"actor": actor(r)})
}

func TestRequireRejectsAnonymous(t *testing.T) {
	s, _, _ := newFixture(t)
	rec := serve(s, s.require(store.RoleMember, ok), httptest.NewRequest("GET", "/api/stats", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestRequireRejectsUnknownToken(t *testing.T) {
	s, _, _ := newFixture(t)
	req := withCookie(httptest.NewRequest("GET", "/api/stats", nil), "forged-token")
	rec := serve(s, s.require(store.RoleMember, ok), req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("stale cookie should be cleared, got %q", rec.Header().Get("Set-Cookie"))
	}
}

func TestRequirePutsUserInContext(t *testing.T) {
	s, _, tokens := newFixture(t)
	req := withCookie(httptest.NewRequest("GET", "/api/stats", nil), tokens["u-member"])
	rec := serve(s, s.require(store.RoleMember, ok), req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "rui@escritorio.com.br") {
		t.Errorf("actor should be the signed-in user, got %s", rec.Body)
	}
}

func TestAdminRoutesForbidMembers(t *testing.T) {
	s, _, tokens := newFixture(t)
	h := s.require(store.RoleAdmin, ok)

	req := withCookie(httptest.NewRequest("GET", "/api/users", nil), tokens["u-member"])
	if rec := serve(s, h, req); rec.Code != http.StatusForbidden {
		t.Fatalf("member: status = %d, want 403", rec.Code)
	}
	req = withCookie(httptest.NewRequest("GET", "/api/users", nil), tokens["u-admin"])
	if rec := serve(s, h, req); rec.Code != http.StatusOK {
		t.Fatalf("admin: status = %d, want 200", rec.Code)
	}
}

func TestIdleSessionExpires(t *testing.T) {
	s, fake, tokens := newFixture(t)
	id := auth.SessionID(tokens["u-member"])
	sess := fake.sessions[id]
	sess.LastSeenAt = time.Now().Add(-idleTimeout - time.Minute)
	fake.sessions[id] = sess

	req := withCookie(httptest.NewRequest("GET", "/api/stats", nil), tokens["u-member"])
	if rec := serve(s, s.require(store.RoleMember, ok), req); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if len(fake.deleted) != 1 || fake.deleted[0] != id {
		t.Errorf("idle session should be deleted, deleted = %v", fake.deleted)
	}
}

func TestSessionTouchedAfterAMinute(t *testing.T) {
	s, fake, tokens := newFixture(t)
	id := auth.SessionID(tokens["u-member"])
	h := s.require(store.RoleMember, ok)

	serve(s, h, withCookie(httptest.NewRequest("GET", "/", nil), tokens["u-member"]))
	if len(fake.touched) != 0 {
		t.Fatalf("fresh session should not be touched on every request")
	}
	sess := fake.sessions[id]
	sess.LastSeenAt = time.Now().Add(-5 * time.Minute)
	fake.sessions[id] = sess
	serve(s, h, withCookie(httptest.NewRequest("GET", "/", nil), tokens["u-member"]))
	if len(fake.touched) != 1 {
		t.Fatalf("touched = %v, want one touch", fake.touched)
	}
}

func TestCrossSitePostsAreRejected(t *testing.T) {
	s, _, tokens := newFixture(t)
	h := s.require(store.RoleMember, ok)

	cases := []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"same host", map[string]string{"Origin": "http://example.com"}, http.StatusOK},
		{"dev server origin", map[string]string{"Origin": "http://localhost:5173"}, http.StatusOK},
		{"no origin (curl)", nil, http.StatusOK},
		{"other site", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"fetch metadata", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := withCookie(httptest.NewRequest("POST", "http://example.com/api/documents", nil), tokens["u-member"])
			for k, v := range tc.header {
				req.Header.Set(k, v)
			}
			if rec := serve(s, h, req); rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestCookieSecureFlag(t *testing.T) {
	cases := []struct {
		mode, proto string
		trust       bool
		want        bool
	}{
		{"auto", "", false, false},
		{"auto", "https", true, true},
		{"auto", "https", false, false}, // header ignored without a trusted proxy
		{"true", "", false, true},
		{"false", "https", true, false},
	}
	for _, tc := range cases {
		s := &Server{CookieSecure: tc.mode, TrustProxy: tc.trust}
		req := httptest.NewRequest("POST", "/api/auth/login", nil)
		if tc.proto != "" {
			req.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		if got := s.secureCookie(req); got != tc.want {
			t.Errorf("mode=%s proto=%q trust=%v: secure = %v, want %v", tc.mode, tc.proto, tc.trust, got, tc.want)
		}
	}
}

func TestClientIPHonoursProxyOnlyWhenTrusted(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.5:4321"
	req.Header.Set("X-Real-IP", "203.0.113.9")
	if got := (&Server{}).clientIP(req); got != "10.0.0.5" {
		t.Errorf("untrusted: ip = %s", got)
	}
	if got := (&Server{TrustProxy: true}).clientIP(req); got != "203.0.113.9" {
		t.Errorf("trusted: ip = %s", got)
	}
}
