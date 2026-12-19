// Package config loads runtime settings from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPAddr     string
	DatabaseURL  string
	RedisURL     string
	ExtractorURL string

	StorageDriver string // "local" or "s3"
	StorageDir    string
	S3Endpoint    string
	S3Bucket      string
	S3AccessKey   string
	S3SecretKey   string
	S3Region      string
	S3UseSSL      bool

	// SecretKey is a base64-encoded 32-byte key used to encrypt mailbox credentials.
	SecretKey string

	// NameTemplate controls where processed files land; see package naming.
	NameTemplate string

	MailPollInterval  time.Duration
	WorkerConcurrency int
	MaxAttachmentMB   int
	CORSOrigin        string

	// TrustProxy makes the API read the client address and scheme from the
	// reverse proxy headers (X-Real-IP, X-Forwarded-Proto).
	TrustProxy bool
	// CookieSecure is auto, true or false.
	CookieSecure string
}

func Load() (Config, error) {
	c := Config{
		HTTPAddr:          env("DOCFLOW_HTTP_ADDR", ":8080"),
		DatabaseURL:       env("DATABASE_URL", "postgres://docflow:docflow@localhost:5432/docflow?sslmode=disable"),
		RedisURL:          env("REDIS_URL", "redis://localhost:6379/0"),
		ExtractorURL:      env("EXTRACTOR_URL", "http://localhost:8000"),
		StorageDriver:     env("STORAGE_DRIVER", "local"),
		StorageDir:        env("STORAGE_DIR", "./data"),
		S3Endpoint:        env("S3_ENDPOINT", ""),
		S3Bucket:          env("S3_BUCKET", "docflow"),
		S3AccessKey:       env("S3_ACCESS_KEY", ""),
		S3SecretKey:       env("S3_SECRET_KEY", ""),
		S3Region:          env("S3_REGION", "us-east-1"),
		S3UseSSL:          envBool("S3_USE_SSL", true),
		SecretKey:         env("DOCFLOW_SECRET_KEY", ""),
		NameTemplate:      env("DOCFLOW_NAME_TEMPLATE", "{tipo}/{ano}/{mes}/{data}_{tipo}_{emissor}_{valor}"),
		MailPollInterval:  envDuration("MAIL_POLL_INTERVAL", 2*time.Minute),
		WorkerConcurrency: envInt("WORKER_CONCURRENCY", 4),
		MaxAttachmentMB:   envInt("MAX_ATTACHMENT_MB", 25),
		CORSOrigin:        env("CORS_ORIGIN", "http://localhost:5173"),
		TrustProxy:        envBool("DOCFLOW_TRUST_PROXY", false),
		CookieSecure:      env("DOCFLOW_COOKIE_SECURE", "auto"),
	}
	if c.SecretKey == "" {
		return c, fmt.Errorf("DOCFLOW_SECRET_KEY is required (generate one with: openssl rand -base64 32)")
	}
	if c.CookieSecure != "auto" && c.CookieSecure != "true" && c.CookieSecure != "false" {
		return c, fmt.Errorf("DOCFLOW_COOKIE_SECURE must be auto, true or false, got %q", c.CookieSecure)
	}
	if c.StorageDriver != "local" && c.StorageDriver != "s3" {
		return c, fmt.Errorf("STORAGE_DRIVER must be local or s3, got %q", c.StorageDriver)
	}
	return c, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(key)); err == nil {
		return v
	}
	return def
}
