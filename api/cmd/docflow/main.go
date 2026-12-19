// Command docflow runs the HTTP API ("docflow api"), the background worker
// that polls mailboxes and processes documents ("docflow worker"), and a few
// account maintenance commands ("docflow user ...").
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"docflow/internal/config"
	"docflow/internal/db"
	"docflow/internal/extractor"
	"docflow/internal/httpapi"
	"docflow/internal/ingest"
	"docflow/internal/mail"
	"docflow/internal/pipeline"
	"docflow/internal/queue"
	"docflow/internal/secrets"
	"docflow/internal/storage"
	"docflow/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if len(os.Args) < 2 {
		usage()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "api", "worker":
		err = run(ctx, os.Args[1])
	case "user":
		if err := userCommand(ctx, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "erro:", err)
			os.Exit(1)
		}
	default:
		usage()
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  docflow api                       serve the HTTP API
  docflow worker                    process documents and poll mailboxes
  docflow user create -email E -name N [-role admin|member]
  docflow user reset-password -email E
  docflow user list`)
	os.Exit(2)
}

type deps struct {
	cfg      config.Config
	store    *store.Store
	storage  storage.Storage
	queue    *queue.Queue
	secrets  *secrets.Box
	ingester *ingest.Ingester
	poller   *mail.Poller
}

func setup(ctx context.Context) (*deps, func(), error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	box, err := secrets.New(cfg.SecretKey)
	if err != nil {
		return nil, nil, err
	}
	pool, err := retry(ctx, "postgres", func() (*pgxpool.Pool, error) { return db.Open(ctx, cfg.DatabaseURL) })
	if err != nil {
		return nil, nil, err
	}
	if err := db.Migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("migrate: %w", err)
	}
	q, err := retry(ctx, "redis", func() (*queue.Queue, error) { return queue.New(ctx, cfg.RedisURL) })
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	st, err := storage.New(ctx, cfg)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	s := store.New(pool)
	d := &deps{cfg: cfg, store: s, storage: st, queue: q, secrets: box}
	d.ingester = &ingest.Ingester{Store: s, Storage: st, Queue: d.queue}
	d.poller = &mail.Poller{Store: s, Ingester: d.ingester, Queue: d.queue, Secrets: box, MaxBytes: cfg.MaxAttachmentMB << 20}
	return d, pool.Close, nil
}

// retry waits for a dependency that may still be starting (docker compose).
func retry[T any](ctx context.Context, name string, fn func() (T, error)) (T, error) {
	var zero T
	var err error
	for i := 0; i < 30; i++ {
		var v T
		if v, err = fn(); err == nil {
			return v, nil
		}
		slog.Warn("waiting for dependency", "name", name, "err", err)
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return zero, fmt.Errorf("%s unavailable: %w", name, err)
}

func run(ctx context.Context, mode string) error {
	d, closeDB, err := setup(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	if mode == "api" {
		srv := &httpapi.Server{
			Store: d.store, Storage: d.storage, Queue: d.queue, Ingester: d.ingester, Poller: d.poller,
			Secrets: d.secrets, MaxBytes: d.cfg.MaxAttachmentMB << 20, CORSOrigin: d.cfg.CORSOrigin,
			TrustProxy: d.cfg.TrustProxy, CookieSecure: d.cfg.CookieSecure,
		}
		if n, err := d.store.CountUsers(ctx); err == nil && n == 0 {
			slog.Warn("no users yet: open the dashboard to create the first administrator, or run `docflow user create`")
		}
		hs := &http.Server{Addr: d.cfg.HTTPAddr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			<-ctx.Done()
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hs.Shutdown(shutdown)
		}()
		slog.Info("api listening", "addr", d.cfg.HTTPAddr)
		if err := hs.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}

	p := &pipeline.Pipeline{
		Store: d.store, Storage: d.storage, Queue: d.queue,
		Extractor: extractor.New(d.cfg.ExtractorURL), NameTemplate: d.cfg.NameTemplate,
	}

	// Re-enqueue work left behind by a crash or a lost Redis.
	if ids, err := d.store.PendingIDs(ctx, time.Minute); err == nil {
		for _, id := range ids {
			_ = d.queue.Enqueue(ctx, queue.Job{DocumentID: id})
		}
		if len(ids) > 0 {
			slog.Info("re-enqueued pending documents", "count", len(ids))
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < max(1, d.cfg.WorkerConcurrency); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d.queue.Consume(ctx, p.Handle)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		d.poller.Run(ctx, d.cfg.MailPollInterval)
	}()
	slog.Info("worker started", "concurrency", d.cfg.WorkerConcurrency, "poll", d.cfg.MailPollInterval.String())
	wg.Wait()
	return nil
}
