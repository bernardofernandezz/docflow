// Command docflow runs the HTTP API, the background worker, or the account commands; see usage.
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

	switch os.Args[1] {
	case "api":
		exitOnError(withDeps(ctx, runAPI))
	case "worker":
		exitOnError(withDeps(ctx, runWorker))
	case "user":
		if err := userCommand(ctx, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "erro:", err)
			os.Exit(1)
		}
	default:
		usage()
	}
}

func exitOnError(err error) {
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
	ingester := &ingest.Ingester{Store: s, Storage: st, Queue: q}
	return &deps{
		cfg: cfg, store: s, storage: st, queue: q, secrets: box, ingester: ingester,
		poller: &mail.Poller{Store: s, Ingester: ingester, Queue: q, Secrets: box, MaxBytes: cfg.MaxAttachmentMB << 20},
	}, pool.Close, nil
}

const (
	dependencyAttempts = 30
	dependencyWait     = 2 * time.Second
	shutdownTimeout    = 10 * time.Second
)

// retry waits for a dependency that may still be starting, as happens under docker compose.
func retry[T any](ctx context.Context, name string, connect func() (T, error)) (T, error) {
	var zero T
	var err error
	for range dependencyAttempts {
		var v T
		if v, err = connect(); err == nil {
			return v, nil
		}
		slog.Warn("waiting for dependency", "name", name, "err", err)
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(dependencyWait):
		}
	}
	return zero, fmt.Errorf("%s unavailable: %w", name, err)
}

func withDeps(ctx context.Context, run func(context.Context, *deps) error) error {
	d, closeDB, err := setup(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	return run(ctx, d)
}

func runAPI(ctx context.Context, d *deps) error {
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
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		hs.Shutdown(shutdownCtx)
	}()
	slog.Info("api listening", "addr", d.cfg.HTTPAddr)
	if err := hs.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runWorker(ctx context.Context, d *deps) error {
	p := &pipeline.Pipeline{
		Store: d.store, Storage: d.storage, Queue: d.queue,
		Extractor: extractor.New(d.cfg.ExtractorURL), NameTemplate: d.cfg.NameTemplate,
	}
	requeuePending(ctx, d)

	var wg sync.WaitGroup
	for range max(1, d.cfg.WorkerConcurrency) {
		wg.Go(func() { d.queue.Consume(ctx, p.Handle) })
	}
	wg.Go(func() { d.poller.Run(ctx, d.cfg.MailPollInterval) })
	slog.Info("worker started", "concurrency", d.cfg.WorkerConcurrency, "poll", d.cfg.MailPollInterval.String())
	wg.Wait()
	return nil
}

// requeuePending queues again the documents left pending by a crash or a lost Redis.
func requeuePending(ctx context.Context, d *deps) {
	ids, err := d.store.PendingIDs(ctx, time.Minute)
	if err != nil {
		return
	}
	for _, id := range ids {
		_ = d.queue.Enqueue(ctx, queue.Job{DocumentID: id})
	}
	if len(ids) > 0 {
		slog.Info("re-enqueued pending documents", "count", len(ids))
	}
}
