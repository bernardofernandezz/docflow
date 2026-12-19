package httpapi

import (
	"context"
	"time"

	"docflow/internal/store"
)

const (
	loginWindow      = 15 * time.Minute
	maxFailsPerEmail = 8
	maxFailsPerIP    = 30
)

// Failed logins are counted in Redis per IP and per e-mail. Without a queue
// (tests) there is nothing to count with, so every attempt is allowed.

func throttleKeys(ip, email string) (ipKey, emailKey string) {
	return "docflow:login:ip:" + ip, "docflow:login:email:" + store.NormalizeEmail(email)
}

func (s *Server) loginAllowed(ctx context.Context, ip, email string) bool {
	if s.Queue == nil {
		return true
	}
	ipKey, emailKey := throttleKeys(ip, email)
	rdb := s.Queue.Redis()
	failsFromIP, _ := rdb.Get(ctx, ipKey).Int()
	failsForEmail, _ := rdb.Get(ctx, emailKey).Int()
	return failsFromIP < maxFailsPerIP && failsForEmail < maxFailsPerEmail
}

func (s *Server) loginFailed(ctx context.Context, ip, email string) {
	if s.Queue == nil {
		return
	}
	rdb := s.Queue.Redis()
	ipKey, emailKey := throttleKeys(ip, email)
	for _, key := range []string{ipKey, emailKey} {
		rdb.Incr(ctx, key)
		rdb.ExpireNX(ctx, key, loginWindow)
	}
}

func (s *Server) loginSucceeded(ctx context.Context, ip, email string) {
	if s.Queue == nil {
		return
	}
	_, emailKey := throttleKeys(ip, email)
	s.Queue.Redis().Del(ctx, emailKey)
}
