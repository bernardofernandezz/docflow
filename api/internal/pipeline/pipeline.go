// Package pipeline processes one queued document: extract, classify, rename, file it.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"runtime/debug"
	"time"

	"docflow/internal/extractor"
	"docflow/internal/naming"
	"docflow/internal/queue"
	"docflow/internal/storage"
	"docflow/internal/store"
)

const maxAttempts = 3

type Pipeline struct {
	Store        *store.Store
	Storage      storage.Storage
	Queue        *queue.Queue
	Extractor    *extractor.Client
	NameTemplate string
}

// Handle is the queue callback. Failures are retried with backoff up to
// maxAttempts, then the document is marked failed.
func (p *Pipeline) Handle(ctx context.Context, job queue.Job) {
	log := slog.With("doc", job.DocumentID, "attempt", job.Attempt)
	err := p.safeProcess(ctx, job.DocumentID)
	if err == nil || errors.Is(err, errSkip) {
		return
	}
	log.Error("processing failed", "err", err)

	final := job.Attempt+1 >= maxAttempts
	bg := context.Background()
	_ = p.Store.MarkFailed(bg, job.DocumentID, err.Error(), final)
	if final {
		_ = p.Store.Record(bg, store.Audit{DocumentID: job.DocumentID, Event: store.EventFailed,
			Details: map[string]any{"error": err.Error(), "attempts": job.Attempt + 1}})
		return
	}
	delay := time.Duration(1<<job.Attempt) * 10 * time.Second
	_ = p.Store.Record(bg, store.Audit{DocumentID: job.DocumentID, Event: store.EventRetryScheduled,
		Details: map[string]any{"error": err.Error(), "attempt": job.Attempt + 1, "delay_seconds": delay.Seconds()}})
	go func() {
		select {
		case <-time.After(delay):
			if err := p.Queue.Enqueue(bg, queue.Job{DocumentID: job.DocumentID, Attempt: job.Attempt + 1}); err != nil {
				log.Error("re-enqueue failed", "err", err)
			}
		case <-ctx.Done():
			// Left pending; the startup sweep picks it up again.
		}
	}()
}

var errSkip = errors.New("skip")

// safeProcess turns a panic while handling one document into an ordinary
// failure, so a single bad file cannot take the whole worker down.
func (p *Pipeline) safeProcess(ctx context.Context, id string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic while processing", "doc", id, "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("erro interno ao processar: %v", r)
		}
	}()
	return p.process(ctx, id)
}

func (p *Pipeline) process(ctx context.Context, id string) error {
	doc, err := p.Store.GetDocument(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return errSkip
	}
	if err != nil {
		return err
	}
	if doc.Status == store.StatusProcessed {
		return errSkip
	}
	if err := p.Store.MarkProcessing(ctx, id); err != nil {
		return err
	}
	_ = p.Store.Record(ctx, store.Audit{DocumentID: id, Event: store.EventProcessingStart})
	started := time.Now()

	file, err := p.Storage.Get(ctx, doc.StorageKey)
	if err != nil {
		return fmt.Errorf("open file %s: %w", doc.StorageKey, err)
	}
	res, err := p.Extractor.Extract(ctx, doc.OriginalName, doc.MimeType, file)
	file.Close()
	if err != nil {
		return err
	}
	_ = p.Store.Record(ctx, store.Audit{DocumentID: id, Event: store.EventExtracted, Details: map[string]any{
		"pages": res.PageCount, "ocr": res.OCRUsed, "chars": len(res.TextExcerpt),
	}})
	_ = p.Store.Record(ctx, store.Audit{DocumentID: id, Event: store.EventClassified, Details: map[string]any{
		"doc_type": res.DocType, "label": res.Label, "confidence": res.Confidence, "scores": res.Scores,
	}})

	key := naming.Build(p.NameTemplate, naming.Input{
		DocType: res.DocType, Fields: res.Fields, OriginalName: doc.OriginalName,
		MimeType: doc.MimeType, ReceivedAt: doc.ReceivedAt,
	})
	key = "documentos/" + key
	if key != doc.StorageKey {
		key, err = p.uniqueKey(ctx, key)
		if err != nil {
			return err
		}
		if err := p.Storage.Move(ctx, doc.StorageKey, key); err != nil {
			return fmt.Errorf("move file: %w", err)
		}
		_ = p.Store.Record(ctx, store.Audit{DocumentID: id, Event: store.EventRenamed, Details: map[string]any{
			"from": doc.StorageKey, "to": key,
		}})
	}

	if err := p.Store.MarkProcessed(ctx, id, store.ProcessResult{
		DocType: res.DocType, Confidence: res.Confidence, Fields: res.Fields, TextExcerpt: res.TextExcerpt,
		PageCount: res.PageCount, OCRUsed: res.OCRUsed, StorageKey: key, StoredName: path.Base(key),
	}); err != nil {
		return err
	}
	_ = p.Store.Record(ctx, store.Audit{DocumentID: id, Event: store.EventProcessed, Details: map[string]any{
		"duration_ms": time.Since(started).Milliseconds(), "stored_name": path.Base(key),
	}})
	slog.Info("document processed", "doc", id, "type", res.DocType, "key", key)
	return nil
}

func (p *Pipeline) uniqueKey(ctx context.Context, key string) (string, error) {
	candidate := key
	for n := 2; n < 1000; n++ {
		exists, err := p.Storage.Exists(ctx, candidate)
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
		candidate = naming.WithSuffix(key, n)
	}
	return "", fmt.Errorf("no free name for %s", key)
}
