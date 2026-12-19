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

const (
	maxAttempts      = 3
	firstRetryDelay  = 10 * time.Second
	processedFolder  = "documentos/"
	maxNameCollision = 1000
)

type Pipeline struct {
	Store        *store.Store
	Storage      storage.Storage
	Queue        *queue.Queue
	Extractor    *extractor.Client
	NameTemplate string
}

// errNothingToDo means the job is stale: the document is gone or already processed.
var errNothingToDo = errors.New("nothing to do")

func (p *Pipeline) Handle(ctx context.Context, job queue.Job) {
	err := p.processSafely(ctx, job.DocumentID)
	if err == nil || errors.Is(err, errNothingToDo) {
		return
	}
	slog.Error("processing failed", "doc", job.DocumentID, "attempt", job.Attempt, "err", err)

	// The job context may already be cancelled; the failure must be saved anyway.
	bg := context.Background()
	attempts := job.Attempt + 1
	final := attempts >= maxAttempts
	_ = p.Store.MarkFailed(bg, job.DocumentID, err.Error(), final)
	if final {
		_ = p.Store.Record(bg, store.Audit{DocumentID: job.DocumentID, Event: store.EventFailed,
			Details: map[string]any{"error": err.Error(), "attempts": attempts}})
		return
	}
	p.retryLater(ctx, job, err)
}

func (p *Pipeline) retryLater(ctx context.Context, job queue.Job, cause error) {
	delay := firstRetryDelay << job.Attempt
	next := queue.Job{DocumentID: job.DocumentID, Attempt: job.Attempt + 1}
	_ = p.Store.Record(context.Background(), store.Audit{DocumentID: job.DocumentID, Event: store.EventRetryScheduled,
		Details: map[string]any{"error": cause.Error(), "attempt": next.Attempt, "delay_seconds": delay.Seconds()}})
	go func() {
		select {
		case <-time.After(delay):
			if err := p.Queue.Enqueue(context.Background(), next); err != nil {
				slog.Error("re-enqueue failed", "doc", job.DocumentID, "err", err)
			}
		case <-ctx.Done():
			// The document stays pending and is picked up when the worker restarts.
		}
	}()
}

// processSafely turns a panic into an ordinary error, so one bad file cannot
// take the whole worker down.
func (p *Pipeline) processSafely(ctx context.Context, id string) (err error) {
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
	if errors.Is(err, store.ErrNotFound) || doc.Status == store.StatusProcessed {
		return errNothingToDo
	}
	if err != nil {
		return err
	}
	if err := p.Store.MarkProcessing(ctx, id); err != nil {
		return err
	}
	p.record(ctx, id, store.EventProcessingStart, nil)
	started := time.Now()

	res, err := p.extract(ctx, doc)
	if err != nil {
		return err
	}
	p.record(ctx, id, store.EventExtracted, map[string]any{
		"pages": res.PageCount, "ocr": res.OCRUsed, "chars": len(res.TextExcerpt),
	})
	p.record(ctx, id, store.EventClassified, map[string]any{
		"doc_type": res.DocType, "label": res.Label, "confidence": res.Confidence, "scores": res.Scores,
	})

	key, err := p.moveToFinalName(ctx, doc, res)
	if err != nil {
		return err
	}

	if err := p.Store.MarkProcessed(ctx, id, store.ProcessResult{
		DocType: res.DocType, Confidence: res.Confidence, Fields: res.Fields, TextExcerpt: res.TextExcerpt,
		PageCount: res.PageCount, OCRUsed: res.OCRUsed, StorageKey: key, StoredName: path.Base(key),
	}); err != nil {
		return err
	}
	p.record(ctx, id, store.EventProcessed, map[string]any{
		"duration_ms": time.Since(started).Milliseconds(), "stored_name": path.Base(key),
	})
	slog.Info("document processed", "doc", id, "type", res.DocType, "key", key)
	return nil
}

func (p *Pipeline) extract(ctx context.Context, doc store.Document) (extractor.Result, error) {
	file, err := p.Storage.Get(ctx, doc.StorageKey)
	if err != nil {
		return extractor.Result{}, fmt.Errorf("open file %s: %w", doc.StorageKey, err)
	}
	defer file.Close()
	return p.Extractor.Extract(ctx, doc.OriginalName, doc.MimeType, file)
}

func (p *Pipeline) moveToFinalName(ctx context.Context, doc store.Document, res extractor.Result) (string, error) {
	key := processedFolder + naming.Build(p.NameTemplate, naming.Input{
		DocType: res.DocType, Fields: res.Fields, OriginalName: doc.OriginalName,
		MimeType: doc.MimeType, ReceivedAt: doc.ReceivedAt,
	})
	if key == doc.StorageKey {
		return key, nil
	}
	key, err := p.freeKey(ctx, key)
	if err != nil {
		return "", err
	}
	if err := p.Storage.Move(ctx, doc.StorageKey, key); err != nil {
		return "", fmt.Errorf("move file: %w", err)
	}
	p.record(ctx, doc.ID, store.EventRenamed, map[string]any{"from": doc.StorageKey, "to": key})
	return key, nil
}

// freeKey returns key, or key with a "-2", "-3"... suffix when that name is taken.
func (p *Pipeline) freeKey(ctx context.Context, key string) (string, error) {
	candidate := key
	for n := 2; n < maxNameCollision; n++ {
		taken, err := p.Storage.Exists(ctx, candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
		candidate = naming.WithSuffix(key, n)
	}
	return "", fmt.Errorf("no free name for %s", key)
}

func (p *Pipeline) record(ctx context.Context, docID, event string, details map[string]any) {
	_ = p.Store.Record(ctx, store.Audit{DocumentID: docID, Event: event, Details: details})
}
